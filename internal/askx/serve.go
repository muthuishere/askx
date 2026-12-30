package askx

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	machine "github.com/muthuishere/aos/events"
	"github.com/muthuishere/aos/show"
)

// askx serve (spec section 11 and 16.12): the same Ask call as the CLI over HTTP, every agent as
// an MCP tool, and the warm ACP and CLI sessions of the calls that have a session. It runs in the
// foreground, on a loopback address unless told otherwise, and answers only to its bearer token.

const (
	defaultServeAddr = "127.0.0.1:7711"
	defaultTokenEnv  = "ASKX_SERVE_TOKEN"
	maxRequestBody   = 1 << 20 // a request is a prompt and the names of files, not their contents
)

// shutdownGrace is how long a stop waits for the calls that are running before it cancels them.
var shutdownGrace = 10 * time.Second

var envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// serveContext is what stops the server: an interrupt or a terminate signal. Tests replace it.
var serveContext = func() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

type serveOptions struct {
	addr     string
	tokenEnv string
	chat     bool       // the chat page (chat.go)
	origins  originList // addresses besides a loopback one that a browser may use it from
	signIn   bool       // the chat page asks a browser on this machine to sign in too
}

func parseServeArgs(args []string) (serveOptions, error) {
	opts := serveOptions{addr: defaultServeAddr, tokenEnv: defaultTokenEnv}
	fs := flag.NewFlagSet("askx serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.addr, "addr", defaultServeAddr, "address to listen on")
	fs.StringVar(&opts.tokenEnv, "token-env", defaultTokenEnv, "variable that holds the bearer token")
	fs.BoolVar(&opts.chat, "chat", false, "serve the chat page at /chat/")
	fs.BoolVar(&opts.signIn, "sign-in", false, "the chat page asks for the token on this machine too")
	var origins multi
	fs.Var(&origins, "origin", "https address the chat page is opened at (repeatable)")
	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	if fs.NArg() > 0 {
		return opts, fmt.Errorf("askx serve takes no argument, got %q", fs.Arg(0))
	}
	if !envNameRe.MatchString(opts.tokenEnv) {
		return opts, fmt.Errorf("--token-env %q is not the name of a variable", opts.tokenEnv)
	}
	if _, _, err := net.SplitHostPort(opts.addr); err != nil {
		return opts, fmt.Errorf("--addr %q: %v (use HOST:PORT)", opts.addr, err)
	}
	for _, s := range origins {
		o, err := parseOrigin(s)
		if err != nil {
			return opts, err
		}
		opts.origins = append(opts.origins, o)
	}
	if !opts.chat && len(origins) > 0 {
		return opts, errors.New("--origin is for the chat page: add --chat")
	}
	if !opts.chat && opts.signIn {
		return opts, errors.New("--sign-in is for the chat page: add --chat")
	}
	return opts, nil
}

// isLoopbackAddr says whether an address is reachable only from this machine. A port alone
// (":7711") listens on every interface, so it is not.
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// serveCmd is askx serve [--addr A] [--token-env NAME] [--chat [--origin URL]...].
func serveCmd(args []string, o IO) int {
	opts, err := parseServeArgs(args)
	if err != nil {
		return fail(o, ExitUsage, "%v (askx help serve)", err)
	}
	token := strings.TrimSpace(o.Env(opts.tokenEnv))
	// Without a token the chat page is for this machine alone, and the rest of the server for nobody.
	if token == "" && (!opts.chat || opts.signIn || len(opts.origins) > 0 || !isLoopbackAddr(opts.addr)) {
		return fail(o, ExitConfig, "askx serve needs a bearer token: set %s to a secret of your own (for example %s=$(openssl rand -hex 24) askx serve), or name another variable with --token-env", opts.tokenEnv, opts.tokenEnv)
	}
	if opts.chat && token != "" && len(token) < minChatToken {
		return fail(o, ExitConfig, "--chat needs a token of at least %d characters in %s, because the page can run agents: %s=$(openssl rand -hex 24)", minChatToken, opts.tokenEnv, opts.tokenEnv)
	}
	h := home(o.Env)
	cfg, err := loadConfig(h)
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	if opts.chat && !cfg.chatEnabled() {
		return fail(o, ExitConfig, "the chat page is off: it is new and has to be turned on first, with: askx config set chat.enabled true")
	}
	ln, err := net.Listen("tcp", opts.addr)
	if err != nil {
		return fail(o, ExitIO, "cannot listen on %s: %v", opts.addr, err)
	}
	// What the server starts must not inherit the token: a model that can run a command could
	// otherwise read it with env.
	os.Unsetenv(opts.tokenEnv)

	pool := newWarmPool(h, 0)
	s := newServer(h, o.Env, token, pool, o.Stderr)
	if opts.chat {
		if s.chat, err = newChat(s, opts.origins); err != nil {
			ln.Close()
			pool.close()
			return fail(o, ExitIO, "chat: %v", err)
		}
		s.chat.ask, s.chat.lan = opts.signIn, !isLoopbackAddr(opts.addr)
	}
	base, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()
	srv := &http.Server{
		Handler:           s.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return base },
	}
	ctx, stop := serveContext()
	defer stop()

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	where := "http://" + ln.Addr().String()
	if token == "" {
		fmt.Fprintf(o.Stderr, "askx serve: listening on %s (the chat page only: /v1 and /mcp need a token in $%s)\n", where, opts.tokenEnv)
	} else {
		fmt.Fprintf(o.Stderr, "askx serve: listening on %s (bearer token from $%s; POST /v1/ask, POST /v1/decide, GET /v1/agents, POST /mcp)\n", where, opts.tokenEnv)
	}
	if opts.chat {
		s.chat.banner(o.Stderr, ln.Addr().String())
		page := pageURL(ln.Addr().String())
		var last atomic.Value // a computer that cannot show any says so once, not after every answer
		s.chat.tell = func(title, body, id string) error {
			url := page
			if id != "" {
				url += "#" + id
			}
			err := notifyOpen(h, title, body, url)
			if err != nil && last.Swap(err.Error()) != any(err.Error()) {
				fmt.Fprintln(o.Stderr, "askx: chat: the notification has a problem:", err)
			}
			return err
		}
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" { // where aos has a card
			s.chat.desk = &desk{show: show.Ask, open: func(id string) error { return openPage(page + "#" + id) }, locked: machine.Locked}
		}
		go s.chat.runEvents()
	}
	if !isLoopbackAddr(opts.addr) {
		fmt.Fprintf(o.Stderr, "askx serve: %s is not a loopback address and this is plain HTTP: the token is the only protection, so put TLS in front of it\n", opts.addr)
	}

	code := ExitOK
	select {
	case <-ctx.Done():
	case err := <-served:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(o.Stderr, "askx: serve:", err)
			code = ExitIO
		}
	}
	if s.chat != nil {
		s.chat.close() // its event streams never end by themselves, and its runs use the pool
	}
	shut, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	if err := srv.Shutdown(shut); err != nil { // calls still running after the grace are cancelled
		cancelBase()
		srv.Close()
	}
	pool.close()
	return code
}

// server is the HTTP side of askx serve.
type server struct {
	home     string
	env      func(string) string
	tokenSum [sha256.Size]byte
	hasToken bool   // without one nothing but the chat page on this machine answers
	jwtKey   []byte // signs the sign-ins of the chat page
	pool     *warmPool
	stderr   io.Writer
	chat     *chatServer // nil without --chat
}

func newServer(home string, env func(string) string, token string, pool *warmPool, stderr io.Writer) *server {
	if stderr == nil {
		stderr = io.Discard
	}
	return &server{home: home, env: env, tokenSum: sha256.Sum256([]byte(token)), hasToken: token != "", jwtKey: chatJWTKey(token), pool: pool, stderr: stderr}
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/ask", s.handleAsk)
	mux.HandleFunc("POST /v1/decide", s.handleDecide)
	mux.HandleFunc("GET /v1/agents", s.handleAgents)
	mux.HandleFunc("POST /mcp", s.handleMCP)
	if s.chat == nil {
		return s.auth(mux)
	}
	rest, chat := s.auth(mux), s.chat.handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/chat" || strings.HasPrefix(r.URL.Path, "/chat/") { // it has a sign-in of its own
			chat.ServeHTTP(w, r)
			return
		}
		rest.ServeHTTP(w, r)
	})
}

// auth lets a request through only with the bearer token, whatever it asks for.
func (s *server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, got, _ := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
		sum := sha256.Sum256([]byte(strings.TrimSpace(got)))
		if !s.hasToken || !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare(sum[:], s.tokenSum[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="askx"`)
			writeError(w, http.StatusUnauthorized, "unauthorized: send the server's token as Authorization: Bearer TOKEN")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, format string, a ...any) {
	writeJSON(w, status, map[string]any{"status": "error", "error": fmt.Sprintf(format, a...)})
}

// readBody reads a request body of at most maxRequestBody bytes.
func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "the request is larger than %d bytes: name files, do not send them", maxRequestBody)
		} else {
			writeError(w, http.StatusBadRequest, "cannot read the request: %v", err)
		}
		return nil, false
	}
	return b, true
}

// decodeStrict reads one JSON object into v and refuses a field it does not know: a misspelt
// budget must not turn into a call with none.
func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("the request body is empty: send a JSON object")
		}
		return fmt.Errorf("the request is not the JSON this endpoint takes: %v", err)
	}
	if dec.More() {
		return errors.New("the request has more than one JSON value")
	}
	return nil
}

// askRequest is the body of POST /v1/ask (16.12).
type askRequest struct {
	Prompt  string          `json:"prompt"`
	Agent   string          `json:"agent"`
	Profile string          `json:"profile"`
	Files   []string        `json:"files"`
	Schema  json.RawMessage `json:"schema"`
	Tools   string          `json:"tools"`
	Budget  json.RawMessage `json:"budget"`
	Session string          `json:"session"`
	Stream  bool            `json:"stream"`

	// set by the chat page; not part of the body
	allow, attachDir string
	left             *BudgetLimits // what a scheduled run may still spend
	attached         []string      // files that go into the message; they are of the conversation, not of the working directory
}

// decideRequest is the body of POST /v1/decide (16.12).
type decideRequest struct {
	Prompt string   `json:"prompt"`
	Files  []string `json:"files"`
	Pick   []string `json:"pick"`
	Rank   []string `json:"rank"`
	Filter bool     `json:"filter"`

	agent string // set by an MCP tool call, which names the decision agent; not part of the body
}

func (s *server) handleAsk(w http.ResponseWriter, r *http.Request) {
	b, ok := readBody(w, r)
	if !ok {
		return
	}
	var req askRequest
	if err := decodeStrict(b, &req); err != nil {
		writeError(w, http.StatusBadRequest, "%v", err)
		return
	}
	s.respond(w, r, req.Stream, func(onEvent func(StreamEvent)) *Result {
		return s.ask(r.Context(), req, onEvent)
	})
}

func (s *server) handleDecide(w http.ResponseWriter, r *http.Request) {
	b, ok := readBody(w, r)
	if !ok {
		return
	}
	var req decideRequest
	if err := decodeStrict(b, &req); err != nil {
		writeError(w, http.StatusBadRequest, "%v", err)
		return
	}
	s.respond(w, r, false, func(func(StreamEvent)) *Result { return s.decide(r.Context(), req) })
}

// respond runs a call and answers with its object, whatever its exit code: the status of the
// HTTP answer says the request was understood, the object says how the call ended. A streamed
// call sends its events as NDJSON, ending with the done or error line.
func (s *server) respond(w http.ResponseWriter, r *http.Request, stream bool, call func(func(StreamEvent)) *Result) {
	if !stream {
		writeJSON(w, http.StatusOK, call(nil))
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	flusher, _ := w.(http.Flusher)
	var mu sync.Mutex
	ended := false
	send := func(ev StreamEvent) {
		mu.Lock()
		defer mu.Unlock()
		ended = ended || ev.Type == "done" || ev.Type == "error"
		emitStreamEvent(w, ev)
		if flusher != nil {
			flusher.Flush()
		}
	}
	res := call(send)
	mu.Lock()
	over := ended
	mu.Unlock()
	if !over { // the call never started, so nothing else will end the stream
		c := res.ExitCode
		send(StreamEvent{Type: "error", Error: res.Error, ExitCode: &c, Result: res})
	}
}

// earlyResult is the object of a request that was refused before a call started.
func earlyResult(typ string, code int, format string, a ...any) *Result {
	res := &Result{Type: typ, ExitCode: code, Status: statusFor(code), Error: fmt.Sprintf(format, a...), RunID: newID(), CallID: newID()}
	res.normalize()
	return res
}

// callOptsFor is what a request asks for as the options of a call. It refuses a path outside the
// working directory, the one thing a request must not be able to read that the file tools of a
// call may not either.
func (s *server) callOptsFor(typ string, files, items []string, onEvent func(StreamEvent)) (callOpts, *Result) {
	o := callOpts{home: s.home, env: s.env, stderr: s.stderr, request: true, warm: s.pool, onEvent: onEvent}
	cwd, _ := os.Getwd()
	for _, f := range files {
		if f == "" || f == "-" || strings.ContainsRune(f, 0) || strings.Contains(f, "$") {
			return o, earlyResult(typ, ExitUsage, "files: %q is not a path inside the server's working directory", f)
		}
	}
	work := realPath(cwd)
	for _, f := range files {
		if !insideReal(work, cwd, f) {
			return o, s.refuse(typ, fmt.Sprintf("file %s is outside the working directory: askx serve reads only files inside it", f))
		}
	}
	for _, it := range items { // an item that is a file stands for its text, so it is read as a file is
		if st, err := os.Stat(it); err == nil && st.Mode().IsRegular() && !insideReal(work, cwd, it) {
			return o, s.refuse(typ, fmt.Sprintf("item %s is a file outside the working directory: askx serve reads only files inside it", it))
		}
	}
	o.files = append([]string(nil), files...)
	return o, nil
}

// refuse is a call the policy denied before it ran: an object of exit 6, and a record in the
// audit log like any call that was denied.
func (s *server) refuse(typ, msg string) *Result {
	res := earlyResult(typ, ExitDenied, "policy denied: %s", msg)
	keep, approve := 0, ApproveDeny
	if cfg, err := loadConfig(s.home); err == nil {
		keep, approve = cfg.auditKeepDays(), cfg.approveMode()
	}
	rec := Record{TS: time.Now().UTC().Format(time.RFC3339), RunID: res.RunID, CallID: res.CallID, Type: typ, Status: res.Status,
		Exit: res.ExitCode, Error: res.Error, Approve: approve, USDSource: SourceNone}
	if err := writeAudit(s.home, keep, rec); err != nil {
		fmt.Fprintln(s.stderr, "askx: audit write failed:", err)
	}
	return res
}

func (s *server) ask(ctx context.Context, req askRequest, onEvent func(StreamEvent)) *Result {
	o, early := s.callOptsFor(DoesText, req.Files, nil, onEvent)
	if early != nil {
		return early
	}
	o.prompt, o.agent, o.profile, o.tools, o.session = req.Prompt, req.Agent, req.Profile, req.Tools, req.Session
	o.allow, o.left, o.attachDir, o.files = req.allow, req.left, req.attachDir, append(o.files, req.attached...)
	if len(req.Schema) > 0 && string(bytes.TrimSpace(req.Schema)) != "null" {
		spec, err := schemaText(req.Schema)
		if err != nil {
			return earlyResult(DoesText, ExitUsage, "%v", err)
		}
		o.schema = spec
	}
	var err error
	if o.budgetTokens, o.budgetUSD, err = requestBudget(req.Budget); err != nil {
		return earlyResult(DoesText, ExitUsage, "%v", err)
	}
	return s.run(ctx, &o)
}

func (s *server) decide(ctx context.Context, req decideRequest) *Result {
	o, early := s.callOptsFor(DoesDecision, req.Files, append(append([]string(nil), req.Pick...), req.Rank...), nil)
	if early != nil {
		return early
	}
	o.prompt, o.agent, o.decide, o.pick, o.rank, o.filter = req.Prompt, req.agent, true, req.Pick, req.Rank, req.Filter
	return s.run(ctx, &o)
}

// run makes the call. The config is read for each one, so a change made while the server runs
// (a profile, an agent, a budget) is what the next call has.
func (s *server) run(ctx context.Context, o *callOpts) *Result {
	cfg, err := loadConfig(s.home)
	if err != nil {
		typ := DoesText
		if o.decide {
			typ = DoesDecision
		}
		return earlyResult(typ, ExitConfig, "%v", err)
	}
	o.stdinPiped, o.stdin = false, nil // a request has no stdin
	return (&Client{base: *o, cfg: cfg}).ask(ctx, o)
}

// schemaText is the JSON Schema of a request: an object, or a string holding one. A path would
// make the server read a file for whoever asks, so it is not taken.
func schemaText(raw json.RawMessage) (string, error) {
	t := bytes.TrimSpace(raw)
	if len(t) > 0 && t[0] == '"' {
		var s string
		if err := json.Unmarshal(t, &s); err != nil {
			return "", fmt.Errorf("schema: %v", err)
		}
		t = []byte(strings.TrimSpace(s))
	}
	if len(t) == 0 || t[0] != '{' {
		return "", errors.New("schema: give the JSON Schema itself, as an object; the server does not read a schema from a path")
	}
	return string(t), nil
}

// requestBudget reads the budget of a request: a number of tokens, or a string as --budget takes
// it (200k, 1m, $1, none).
func requestBudget(raw json.RawMessage) (tokens, usd limit, err error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || string(t) == "null" {
		return limit{}, limit{}, nil
	}
	if t[0] == '"' {
		var s string
		if err := json.Unmarshal(t, &s); err != nil {
			return limit{}, limit{}, fmt.Errorf("budget: %v", err)
		}
		tokens, usd, err = parseBudgetFlag(s)
		if err != nil {
			err = errors.New(strings.Replace(err.Error(), "--budget", "budget", 1))
		}
		return tokens, usd, err
	}
	var n float64
	if err := json.Unmarshal(t, &n); err != nil || n < 1 || n != math.Trunc(n) || n > 1e15 {
		return limit{}, limit{}, errors.New(`budget: give a whole number of tokens, or a string such as "200k", "$1" or "none"`)
	}
	return limit{set: true, n: n}, limit{}, nil
}

// serverAgent is an agent the server can be asked to call.
type serverAgent struct {
	Name        string `json:"name"`
	Does        string `json:"does"`
	Description string `json:"description"`
}

// agents are the agents a request can name: the valid ones visible from the working directory,
// that make text or a decision. The server makes no direct image or video call, which writes a
// file to a path the caller names.
func (s *server) agents() []serverAgent {
	cfg, err := loadConfig(s.home)
	if err != nil {
		return nil
	}
	cwd, _ := os.Getwd()
	out := []serverAgent{}
	for _, e := range discoverAgents(s.home, cwd, s.env) {
		if !e.Active || e.problem(cfg) != nil {
			continue
		}
		if e.Agent.Does == DoesImage || e.Agent.Does == DoesVideo {
			continue
		}
		out = append(out, serverAgent{Name: e.Name, Does: e.Agent.Does, Description: e.Agent.Description})
	}
	return out
}

func (s *server) handleAgents(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "agents": s.agents()})
}
