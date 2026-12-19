package askx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// Layer 2, the Server group (docs/SPEC-NEXT.md sections 11 and 16.12). The handler of askx serve
// is put behind a test HTTP server, so each request is a real one; a few tests start `askx serve`
// itself, on a loopback port of its own.

const serveToken = "t0ken-for-the-tests-0123456789abcdef"

// served is askx serve as one test sees it: where it answers, and its pool of warm sessions.
type served struct {
	e    *env
	url  string
	pool *warmPool
}

// serve puts the handler of askx serve behind a test server, with the warm sessions it keeps.
func (e *env) serve() *served { return e.serveFor(0) }

// serveFor is serve with a time to live for an idle warm session (0: the default).
func (e *env) serveFor(ttl time.Duration) *served {
	e.t.Helper()
	pool := newWarmPool(e.home, ttl)
	s := newServer(e.home, func(k string) string { return e.vars[k] }, serveToken, pool, io.Discard)
	ts := httptest.NewServer(s.handler())
	e.t.Cleanup(func() { ts.Close(); pool.close() })
	return &served{e: e, url: ts.URL, pool: pool}
}

// answer is what the server said to one request.
type answer struct {
	status int
	header http.Header
	body   []byte
}

func (a answer) object(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(a.body), &m); err != nil {
		t.Fatalf("the body is not one JSON object: %q: %v", a.body, err)
	}
	return m
}

func (a answer) result(t *testing.T) *Result {
	t.Helper()
	var r Result
	if err := json.Unmarshal(bytes.TrimSpace(a.body), &r); err != nil {
		t.Fatalf("the body is not the object of 16.8: %q: %v", a.body, err)
	}
	return &r
}

// send makes a request. A body that is a string or bytes is sent as it is; anything else as JSON.
func (s *served) send(method, path string, body any, auth string) answer {
	s.e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			s.e.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, s.url+path, rd)
	if err != nil {
		s.e.t.Fatal(err)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		s.e.t.Fatalf("%s %s: %v", method, path, err)
	}
	return answer{status: resp.StatusCode, header: resp.Header, body: raw}
}

func (s *served) post(path string, body any) answer {
	s.e.t.Helper()
	return s.send("POST", path, body, "Bearer "+serveToken)
}

func (s *served) get(path string) answer {
	s.e.t.Helper()
	return s.send("GET", path, nil, "Bearer "+serveToken)
}

// ask is POST /v1/ask. Whatever the call came to, the answer is the 200 of an object.
func (s *served) ask(body map[string]any) *Result {
	s.e.t.Helper()
	a := s.post("/v1/ask", body)
	if a.status != http.StatusOK {
		s.e.t.Fatalf("POST /v1/ask %v: HTTP %d: %s", body, a.status, a.body)
	}
	return a.result(s.e.t)
}

// decide is POST /v1/decide.
func (s *served) decide(body map[string]any) *Result {
	s.e.t.Helper()
	a := s.post("/v1/decide", body)
	if a.status != http.StatusOK {
		s.e.t.Fatalf("POST /v1/decide %v: HTTP %d: %s", body, a.status, a.body)
	}
	return a.result(s.e.t)
}

// syncBuffer is a writer one goroutine can fill while another reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// serveUntil makes askx serve stop when the returned function is called, not at a signal.
func serveUntil(t *testing.T) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	old := serveContext
	serveContext = func() (context.Context, context.CancelFunc) { return ctx, cancel }
	t.Cleanup(func() { serveContext = old; cancel() })
	return cancel
}

// runningServe is `askx serve` running in this process, as the command runs it.
type runningServe struct {
	*served
	stdout, stderr *syncBuffer
	stop           func() int // stops the server as a signal does, and returns its exit code
}

// startServe runs askx serve with args and waits until it says where it listens. The address it
// is asked for must be one of this machine; the served URL is always the loopback one.
func (e *env) startServe(args ...string) *runningServe {
	e.t.Helper()
	cancel := serveUntil(e.t)
	rs := &runningServe{served: &served{e: e}, stdout: &syncBuffer{}, stderr: &syncBuffer{}}
	done := make(chan int, 1)
	go func() {
		done <- Main(append([]string{"serve"}, args...), IO{Stdin: strings.NewReader(""), Stdout: rs.stdout, Stderr: rs.stderr,
			Env: func(k string) string { return e.vars[k] }})
	}()
	var once sync.Once
	var code int
	rs.stop = func() int {
		once.Do(func() {
			cancel()
			select {
			case code = <-done:
			case <-time.After(20 * time.Second):
				e.t.Error("askx serve did not stop")
				code = -1
			}
		})
		return code
	}
	e.t.Cleanup(func() { rs.stop() })
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, rest, ok := strings.Cut(rs.stderr.String(), "listening on http://"); ok {
			addr, _, _ := strings.Cut(rest, " ")
			if _, port, err := net.SplitHostPort(addr); err == nil {
				rs.url = "http://127.0.0.1:" + port
				return rs
			}
		}
		select {
		case c := <-done:
			done <- c
			e.t.Fatalf("askx serve ended with exit %d before it listened: %s", c, rs.stderr.String())
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.t.Fatalf("askx serve never said where it listens: %s", rs.stderr.String())
	return nil
}

// sameKeys says whether two objects have the same fields.
func sameKeys(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

func keysOf(m map[string]any) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// --- starting and stopping ---------------------------------------------------------------------

func TestS11_Serve_ItNeedsABearerTokenToStart(t *testing.T) {
	stop := serveUntil(t)
	stop() // if serve did start, it would end at once and not wait for a signal
	for _, c := range []struct {
		name string
		args []string
		vars map[string]string
		want string // the variable the message must name
	}{
		{"none set", nil, nil, "ASKX_SERVE_TOKEN"},
		{"only blanks", nil, map[string]string{"ASKX_SERVE_TOKEN": " \t "}, "ASKX_SERVE_TOKEN"},
		{"another variable is named, and the usual one is not the token", []string{"--token-env", "MY_SERVE_TOKEN"},
			map[string]string{"ASKX_SERVE_TOKEN": serveToken}, "MY_SERVE_TOKEN"},
		{"an address of every interface changes nothing", []string{"--addr", "0.0.0.0:0"}, nil, "ASKX_SERVE_TOKEN"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.mock("m", testkit.OpenAI, say("x"))
			for k, v := range c.vars {
				e.vars[k] = v
			}
			o := e.run("", append([]string{"serve", "--addr", "127.0.0.1:0"}, c.args...)...)
			if o.code != ExitConfig || !strings.Contains(o.stdout, c.want) || !strings.Contains(o.stdout, "bearer token") || o.stderr != "" {
				t.Fatalf("serve without a token is a configuration problem that names the variable: %+v", o)
			}
		})
	}
}

func TestS11_Serve_ItListensOnLoopbackUnlessToldOtherwise(t *testing.T) {
	opts, err := parseServeArgs(nil)
	if err != nil || opts.addr != "127.0.0.1:7711" || opts.tokenEnv != "ASKX_SERVE_TOKEN" || !isLoopbackAddr(opts.addr) {
		t.Fatalf("the defaults are a loopback address and ASKX_SERVE_TOKEN: %+v %v", opts, err)
	}
	for addr, want := range map[string]bool{
		"127.0.0.1:7711": true, "127.8.8.8:80": true, "[::1]:7711": true, "localhost:7711": true,
		":7711": false, "0.0.0.0:7711": false, "[::]:7711": false, "192.168.1.20:7711": false, "example.com:7711": false,
	} {
		if isLoopbackAddr(addr) != want {
			t.Errorf("isLoopbackAddr(%q) should be %v", addr, want)
		}
	}
	for _, bad := range [][]string{{"--addr", "7711"}, {"--addr"}, {"extra"}, {"--token-env", "not a name"}, {"--nope"}} {
		if _, err := parseServeArgs(bad); err == nil {
			t.Errorf("askx serve %v should be a usage error", bad)
		}
	}
	e := newEnv(t)
	e.vars["ASKX_SERVE_TOKEN"] = serveToken
	if o := e.run("", "serve", "7711"); o.code != ExitUsage {
		t.Fatalf("a usage error is exit 2: %+v", o)
	}
}

func TestS11_Serve_StartsWhereItIsToldAndStopsOnItsSignalWithoutPrintingTheToken(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	t.Setenv("ASKX_SERVE_TOKEN", serveToken)
	e.vars["ASKX_SERVE_TOKEN"] = serveToken
	rs := e.startServe("--addr", "127.0.0.1:0")
	banner := rs.stderr.String()
	if !strings.Contains(banner, "POST /v1/ask") || !strings.Contains(banner, "POST /mcp") || strings.Contains(banner, "not a loopback") {
		t.Fatalf("the banner says where it listens and what it serves, and a loopback address needs no warning: %q", banner)
	}
	if rs.get("/v1/agents").status != http.StatusOK || rs.send("GET", "/v1/agents", nil, "").status != http.StatusUnauthorized {
		t.Fatal("the running server answers to its token and to nothing else")
	}
	if strings.Contains(banner+rs.stderr.String()+rs.stdout.String(), serveToken) {
		t.Fatal("the token is never printed")
	}
	if v, set := os.LookupEnv("ASKX_SERVE_TOKEN"); set || v != "" {
		t.Fatal("the token is taken out of the process environment, so nothing the server starts inherits it")
	}
	if code := rs.stop(); code != ExitOK {
		t.Fatalf("a stop is exit 0, got %d: %s", code, rs.stderr.String())
	}
	if resp, err := http.Get(rs.url + "/v1/agents"); err == nil {
		resp.Body.Close()
		t.Fatal("a stopped server answers nobody")
	}
}

// A stop waits for the calls that are running, for the grace, and then cancels them: the server
// does not hang on a model that does not answer, and what it cancels ends as any call does.
func TestS11_Serve_AStopCancelsACallThatIsStillRunningWhenTheGraceEnds(t *testing.T) {
	old := shutdownGrace
	shutdownGrace = 200 * time.Millisecond
	t.Cleanup(func() { shutdownGrace = old })
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, testkit.Turn{Text: "too late", Delay: 2500 * time.Millisecond})
	e.vars["ASKX_SERVE_TOKEN"] = serveToken
	rs := e.startServe("--addr", "127.0.0.1:0")
	go func() { // the connection is closed under it, so this one ends in an error, which is fine
		req, _ := http.NewRequest("POST", rs.url+"/v1/ask", strings.NewReader(`{"prompt":"a model that does not answer"}`))
		req.Header.Set("Authorization", "Bearer "+serveToken)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	waitFor(t, 10*time.Second, "the model is asked", func() bool { return llm.Hits() == 1 })

	began := time.Now()
	if code := rs.stop(); code != ExitOK {
		t.Fatalf("a stop is exit 0 even when it had to cancel a call: %d: %s", code, rs.stderr.String())
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("the stop waited %v for a call that the model would answer in 2.5s: it gives a call the grace and no more", took)
	}
	waitFor(t, 10*time.Second, "the cancelled call has its record", func() bool { return len(e.auditRecords()) == 1 })
	if r := e.auditRecords()[0]; r.Exit == ExitOK || r.Status == "ok" {
		t.Fatalf("a call that was cancelled did not succeed: %+v", r)
	}
}

func TestS11_Serve_AnAddressOfAnotherInterfaceIsServedWithAWarning(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	e.vars["ASKX_SERVE_TOKEN"] = serveToken
	rs := e.startServe("--addr", "0.0.0.0:0")
	if !strings.Contains(rs.stderr.String(), "not a loopback address") || !strings.Contains(rs.stderr.String(), "TLS") {
		t.Fatalf("an address other machines can reach is served on the token alone, and the banner says so: %q", rs.stderr.String())
	}
	if rs.send("GET", "/v1/agents", nil, "").status != http.StatusUnauthorized || rs.get("/v1/agents").status != http.StatusOK {
		t.Fatal("it still answers to the token and to nothing else")
	}
}

// --- what a request may ask for ----------------------------------------------------------------

// A request is a call like any other, so a tool that needs an approval is put to nobody: with a
// session the run stops with its request in the object (exit 7) and the person answers where the
// server runs, as on the command line; with none, nobody can be asked and the call is denied.
func TestS11_Serve_ARequestThatNeedsAnApprovalStopsWithItsRequestOrIsDenied(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	out := e.outside("o.txt", "before")
	e.mock("m", testkit.OpenAI,
		testkit.Turn{Calls: []testkit.Call{{ID: "c1", Name: "edit", Args: edit(out, "before", "after")}}},
		say("done"),
		testkit.Turn{Calls: []testkit.Call{{ID: "c2", Name: "edit", Args: edit(out, "before", "after")}}},
		say("denied, and said so"))
	s := e.serve()

	r := s.ask(map[string]any{"prompt": "change it", "session": "build"})
	if r.ExitCode != ExitPending || r.Status != StatusPending || r.Session != "build" || r.Pending == nil || r.Pending.Kind != "approval" {
		t.Fatalf("with a session the run stops and the object carries the request: %+v", r)
	}
	if e.readFileAt(out) != "before" {
		t.Fatal("the tool ran before anyone approved it")
	}
	if done, o := e.answer("approve", "build", r.Pending.ID); o.code != ExitOK || done.Answer != "done" || e.readFileAt(out) != "after" {
		t.Fatalf("the person approves where the server runs, and the run goes on: %+v %+v", done, o)
	}

	if err := os.WriteFile(out, []byte("before"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = s.ask(map[string]any{"prompt": "change it again"})
	if r.ExitCode != ExitDenied || r.Pending != nil || e.readFileAt(out) != "before" {
		t.Fatalf("with no session nobody can be asked, so the call is denied (exit 6), the file is not changed and nothing waits: %+v", r)
	}
}

// --- the token ---------------------------------------------------------------------------------

func TestS11_Serve_EveryRouteNeedsTheToken(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("never"))
	s := e.serve()
	routes := []struct {
		method, path string
		body         any
	}{
		{"POST", "/v1/ask", map[string]any{"prompt": "hi"}},
		{"POST", "/v1/decide", map[string]any{"prompt": "is it?"}},
		{"GET", "/v1/agents", nil},
		{"POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}},
		{"GET", "/somewhere-else", nil}, // a route that is not there says nothing without the token either
	}
	for _, r := range routes {
		for _, auth := range []string{"", "Bearer", "Bearer ", "Bearer wrong", "Bearer " + serveToken + "x", "Bearer x" + serveToken, "Basic " + serveToken, serveToken} {
			a := s.send(r.method, r.path, r.body, auth)
			if a.status != http.StatusUnauthorized || !strings.Contains(a.header.Get("WWW-Authenticate"), "Bearer") {
				t.Errorf("%s %s with %q: HTTP %d, want 401 with a challenge", r.method, r.path, auth, a.status)
			}
			if m := a.object(t); m["status"] != "error" || strings.Contains(string(a.body), serveToken) {
				t.Errorf("%s %s with %q: %s", r.method, r.path, auth, a.body)
			}
		}
		if a := s.send(r.method, r.path+"?token="+serveToken, r.body, ""); a.status != http.StatusUnauthorized {
			t.Errorf("%s %s: a token in the URL is not a token: HTTP %d", r.method, r.path, a.status)
		}
	}
	if llm.Hits() != 0 || len(e.auditRecords()) != 0 {
		t.Fatalf("a request without the token starts nothing: %d model requests, %d records", llm.Hits(), len(e.auditRecords()))
	}
	for _, auth := range []string{"Bearer " + serveToken, "bearer " + serveToken, "BEARER   " + serveToken + " "} {
		if a := s.send("GET", "/v1/agents", nil, auth); a.status != http.StatusOK {
			t.Errorf("%q: HTTP %d, want 200 (the scheme's case does not matter)", auth, a.status)
		}
	}
}

func TestS11_Serve_OnlyItsFourRoutesAnswer(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("never"))
	s := e.serve()
	for _, c := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/", 404}, {"GET", "/v1", 404}, {"POST", "/v1/agents", 405}, {"GET", "/v1/ask", 405}, {"PUT", "/v1/ask", 405},
		{"GET", "/v1/decide", 405}, {"GET", "/mcp", 405}, {"DELETE", "/mcp", 405}, {"POST", "/warm", 404}, {"POST", "/v1/audit", 404},
	} {
		if a := s.send(c.method, c.path, "{}", "Bearer "+serveToken); a.status != c.status {
			t.Errorf("%s %s: HTTP %d, want %d", c.method, c.path, a.status, c.status)
		}
	}
	if llm.Hits() != 0 {
		t.Fatal("none of these is a call")
	}
}

// --- POST /v1/ask ------------------------------------------------------------------------------

func TestS11_Serve_AskIsTheSameCallAsTheCLIAndIsAuditedLikeIt(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("pong"), say("pong"))
	s := e.serve()
	a := s.post("/v1/ask", map[string]any{"prompt": "ping"})
	if a.status != http.StatusOK || !strings.HasPrefix(a.header.Get("Content-Type"), "application/json") {
		t.Fatalf("HTTP %d %v: %s", a.status, a.header, a.body)
	}
	over := a.object(t)
	cli := e.run("", "--json", "ping")
	var local map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(cli.stdout)), &local); err != nil {
		t.Fatalf("%q", cli.stdout)
	}
	if !sameKeys(over, local) {
		t.Fatalf("the object of 16.8 has the same fields whoever asked: the server's %v, the CLI's %v", keysOf(over), keysOf(local))
	}
	for _, k := range []string{"status", "exit_code", "answer", "type", "profile", "model", "turns"} {
		if fmt.Sprint(over[k]) != fmt.Sprint(local[k]) {
			t.Errorf("%s: %v over HTTP, %v from the CLI", k, over[k], local[k])
		}
	}
	if over["run_id"] == local["run_id"] || over["call_id"] == local["call_id"] {
		t.Error("each call has IDs of its own")
	}
	reqs := llm.Requests()
	if len(reqs) != 2 || reqs[0].System() != reqs[1].System() || reqs[0].LastUserText() != reqs[1].LastUserText() ||
		strings.Join(reqs[0].ToolNames(), ",") != strings.Join(reqs[1].ToolNames(), ",") {
		t.Fatalf("the model is asked the same: %v", reqs)
	}
	recs := e.auditRecords()
	if len(recs) != 2 {
		t.Fatalf("a call that came over HTTP is audited like any other: %d records", len(recs))
	}
	if r := recs[0]; r.RunID != over["run_id"] || r.CallID != over["call_id"] || r.Type != DoesText || r.Status != StatusOK || r.Exit != 0 || r.Approve != ApproveDeny || r.Tools != ToolsStandard {
		t.Fatalf("the record carries the IDs of the object and the policy the call ran under: %+v", r)
	}
}

func TestS11_Serve_ARequestNamesAnAgentOrAProfile(t *testing.T) {
	e := newEnv(t)
	a := e.mock("a", testkit.OpenAI, say("from a"))
	b := e.mock("b", testkit.OpenAI, say("from b"))
	e.globalAgent("writer", agentFile("does: text\ndescription: Writes tersely\nprofile: b", "You write tersely."))
	s := e.serve()

	if r := s.ask(map[string]any{"prompt": "hi"}); r.Answer != "from a" || r.Profile != "a" || r.Agent != "" {
		t.Fatalf("the default profile: %+v", r)
	}
	if r := s.ask(map[string]any{"prompt": "hi", "profile": "b"}); r.Answer != "from b" || r.Profile != "b" {
		t.Fatalf("a named profile: %+v", r)
	}
	r := s.ask(map[string]any{"prompt": "hi", "agent": "writer"})
	if r.ExitCode != 0 || r.Agent != "writer" || r.Profile != "b" || !strings.Contains(ownSystem(b.Last().System()), "You write tersely.") {
		t.Fatalf("an agent brings its profile and its body: %+v", r)
	}
	if a.Hits() != 1 || b.Hits() != 2 {
		t.Fatalf("a %d, b %d", a.Hits(), b.Hits())
	}
	bad := s.ask(map[string]any{"prompt": "hi", "agent": "nobody"})
	cli, _ := e.ask("", "@nobody", "hi")
	if bad.ExitCode == 0 || bad.ExitCode != cli.ExitCode || !strings.Contains(bad.Error, "nobody") {
		t.Fatalf("an agent that is not there is the failure it is for the CLI: %+v and %+v", bad, cli)
	}
	if r := s.ask(map[string]any{"prompt": "hi", "profile": "nowhere"}); r.ExitCode != ExitConfig || !strings.Contains(r.Error, "nowhere") {
		t.Fatalf("%+v", r)
	}
}

func TestS11_Serve_FilesAreAttachedAsDashFAttachesThem(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("one"), say("two"), say("three"))
	e.writeFile("notes.md", "the launch is on Friday")
	e.writeFile("sub/more.md", "the venue is the old mill")
	s := e.serve()
	if r := s.ask(map[string]any{"prompt": "when?", "files": []string{"notes.md", e.path("sub/more.md")}}); r.ExitCode != 0 {
		t.Fatalf("%+v", r)
	}
	text := llm.Last().LastUserText()
	if !strings.Contains(text, "the launch is on Friday") || !strings.Contains(text, "the venue is the old mill") || !strings.Contains(text, "when?") {
		t.Fatalf("both files and the prompt reach the model: %q", text)
	}
	if r, _ := e.ask("", "-f", "notes.md", "-f", e.path("sub/more.md"), "when?"); r.ExitCode != 0 || llm.Last().LastUserText() != text {
		t.Fatalf("the CLI attaches the same: %q", llm.Last().LastUserText())
	}
	if gone := s.ask(map[string]any{"prompt": "when?", "files": []string{"missing.md"}}); gone.ExitCode == 0 || !strings.Contains(gone.Error, "missing.md") {
		t.Fatalf("a file that is not there is a failure that names it: %+v", gone)
	}
}

func TestS11_Serve_ASchemaMakesTheAnswerData(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say(`{"name":"askx","count":3}`), say(`{"name":"again","count":4}`))
	s := e.serve()
	r := s.ask(map[string]any{"prompt": "extract", "schema": json.RawMessage(nameCountSchema)})
	data, _ := r.Data.(map[string]any)
	if r.ExitCode != 0 || data["name"] != "askx" || data["count"] != float64(3) {
		t.Fatalf("a schema given as an object: %+v", r)
	}
	r = s.ask(map[string]any{"prompt": "extract", "schema": nameCountSchema})
	data, _ = r.Data.(map[string]any)
	if r.ExitCode != 0 || data["name"] != "again" {
		t.Fatalf("a schema given as a string of JSON: %+v", r)
	}
}

func TestS11_Serve_ASchemaIsGivenInlineAndNeverAsAPathTheServerWouldRead(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say(`{"name":"x","count":1}`))
	e.writeFile("shape.json", nameCountSchema)
	s := e.serve()
	for _, schema := range []any{"shape.json", e.path("shape.json"), "/etc/passwd", "", 7, []any{}} {
		r := s.ask(map[string]any{"prompt": "extract", "schema": schema})
		if r.ExitCode != ExitUsage || !strings.Contains(r.Error, "schema") {
			t.Errorf("schema %v: %+v", schema, r)
		}
	}
	if llm.Hits() != 0 {
		t.Fatal("a schema that is not a schema starts no call")
	}
}

func TestS11_Serve_ASessionContinuesAcrossRequests(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("first answer"), say("second answer"))
	s := e.serve()
	r1 := s.ask(map[string]any{"prompt": "remember the number 42", "session": "s1"})
	r2 := s.ask(map[string]any{"prompt": "what number?", "session": "s1"})
	if r1.Session != "s1" || r2.Session != "s1" || r2.Answer != "second answer" {
		t.Fatalf("%+v %+v", r1, r2)
	}
	b, _ := json.Marshal(llm.Last().Messages())
	if !strings.Contains(string(b), "remember the number 42") || !strings.Contains(string(b), "first answer") {
		t.Fatalf("the second request carries the first exchange: %s", b)
	}
	m, _ := e.cmd("session", "list")
	if !strings.Contains(mustJSON(m), `"s1"`) {
		t.Fatalf("the session is the same one the CLI lists: %v", m)
	}
}

func TestS11_Serve_AnAgentThatDecidesOrDrawsIsCalledAsTheCLICallsIt(t *testing.T) {
	e, _ := decideEnv(t, yesNo(0.9))
	e.mock("m", testkit.OpenAI, say("x"))
	e.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, price: {unit: 0.04}}")
	e.globalAgent("gate", agentFile("does: decision\ndescription: Is it safe?\nprofile: g", "You judge."))
	e.globalAgent("diagram", agentFile("does: image\ndescription: Draws\nprofile: pic", "Draw."))
	s := e.serve()
	if r := s.ask(map[string]any{"prompt": "is it fine?", "agent": "gate"}); r.ExitCode != ExitOK || r.Type != DoesDecision || r.Answer != "yes" || r.Agent != "gate" {
		t.Fatalf("a decision agent decides, over HTTP as on the command line: %+v", r)
	}
	r := s.ask(map[string]any{"prompt": "draw the flow", "agent": "diagram"})
	cli, _ := e.ask("", "@diagram", "draw the flow")
	if r.ExitCode != ExitUsage || r.ExitCode != cli.ExitCode || !strings.Contains(r.Error, "-o") {
		t.Fatalf("an image or video call writes a file to a path the caller names, and a request has none: %+v and %+v", r, cli)
	}
	if entries, _ := os.ReadDir(e.work); len(entries) != 0 {
		t.Fatalf("nothing was written: %v", entries)
	}
}

func TestS11_Serve_ACallThatFailsIsStillAnAnswerWithItsObject(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, testkit.Turn{Status: 400, Error: "model says no"})
	s := e.serve()
	a := s.post("/v1/ask", map[string]any{"prompt": "hi"})
	if a.status != http.StatusOK {
		t.Fatalf("HTTP says the request was understood; the object says how the call ended: %d %s", a.status, a.body)
	}
	r := a.result(t)
	if r.ExitCode != ExitError || r.Status != StatusError || !strings.Contains(r.Error, "model says no") || r.RunID == "" || r.CallID == "" {
		t.Fatalf("%+v", r)
	}
	if rec := e.lastAudit(); rec.CallID != r.CallID || rec.Exit != ExitError {
		t.Fatalf("a failed call is audited too: %+v", rec)
	}
	if empty := s.ask(map[string]any{}); empty.ExitCode != ExitUsage {
		t.Fatalf("a request with no prompt is exit 2, as a run with no input is: %+v", empty)
	}
}

func TestS11_Serve_TheConfigIsReadForEachRequest(t *testing.T) {
	e := newEnv(t)
	e.mock("a", testkit.OpenAI, say("from a"))
	b := e.mock("b", testkit.OpenAI, say("from b"))
	s := e.serve()
	if r := s.ask(map[string]any{"prompt": "hi"}); r.Answer != "from a" {
		t.Fatalf("%+v", r)
	}
	e.useDefault("text", "b")
	if r := s.ask(map[string]any{"prompt": "hi"}); r.Answer != "from b" || b.Hits() != 1 {
		t.Fatalf("a change to the config is what the next request has: %+v", r)
	}
	e.set("approve: nonsense")
	if r := s.ask(map[string]any{"prompt": "hi"}); r.ExitCode != ExitConfig || !strings.Contains(r.Error, "approve") {
		t.Fatalf("a config that cannot be used is a configuration problem for that request: %+v", r)
	}
}

// --- a request may lower the server's limits and never raise them ------------------------------

func TestS11_Serve_ARequestMayLowerTheBudgetButNeverRaiseIt(t *testing.T) {
	small := testkit.Turn{Text: "done", Usage: &testkit.Usage{In: 1, Out: 1}}
	e := newEnv(t)
	e.set("budget: {tokens: 200}")
	llm := e.mockFunc("m", testkit.OpenAI, callThenSay(bigCall, small))
	s := e.serve()
	for _, c := range []struct {
		name   string
		budget any
		code   int
		want   string
	}{
		{"none given: the server's", nil, 0, ""},
		{"a lower number of tokens", 100, ExitIncomplete, "budget"},
		{"a lower size", "100", ExitIncomplete, "budget"},
		{"lower, and enough", 150, 0, ""},
		{"the same", 200, 0, ""},
		{"the same, as a size", "200", 0, ""},
		{"one more", 201, ExitConfig, "would raise the server's budget"},
		{"a size that is more", "1m", ExitConfig, "would raise the server's budget"},
		{"none", "none", ExitConfig, "would raise the server's budget"},
		{"zero", 0, ExitUsage, "budget"},
		{"negative", -5, ExitUsage, "budget"},
		{"a part of a token", 1.5, ExitUsage, "budget"},
		{"not a size", "lots", ExitUsage, "budget"},
		{"not a number", true, ExitUsage, "budget"},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := llm.Hits()
			body := map[string]any{"prompt": "go"}
			if c.budget != nil {
				body["budget"] = c.budget
			}
			r := s.ask(body)
			if r.ExitCode != c.code || !strings.Contains(r.Error, c.want) {
				t.Fatalf("%+v", r)
			}
			if c.code == ExitConfig || c.code == ExitUsage {
				if llm.Hits() != before {
					t.Fatal("a refused request asks the model nothing")
				}
			}
			if rec := e.lastAudit(); c.code != ExitUsage && (rec.CallID != r.CallID || rec.Exit != c.code) {
				t.Fatalf("every call that was refused or stopped is on record: %+v", rec)
			}
		})
	}
}

func TestS11_Serve_ARequestMayNotRaiseAUSDBudgetEither(t *testing.T) {
	e := newEnv(t)
	e.set("budget: {tokens: none, usd: 1}")
	llm := e.mock("m", testkit.OpenAI, say("x"))
	s := e.serve()
	for _, budget := range []string{"$2", "$1.01", "none"} {
		r := s.ask(map[string]any{"prompt": "go", "budget": budget})
		if r.ExitCode != ExitConfig || !strings.Contains(r.Error, "would raise the server's budget") {
			t.Errorf("budget %s: %+v", budget, r)
		}
	}
	if llm.Hits() != 0 {
		t.Fatal("a refused request asks the model nothing")
	}
}

func TestS11_Serve_ARequestMayLowerTheToolsModeButNeverRaiseIt(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	s := e.serve()
	if r := s.ask(map[string]any{"prompt": "hi", "tools": "none"}); r.ExitCode != 0 || len(llm.Last().ToolNames()) != 0 {
		t.Fatalf("a request that asks for less gets it: %+v %v", r, llm.Last().ToolNames())
	}
	if r := s.ask(map[string]any{"prompt": "hi", "tools": "standard"}); r.ExitCode != 0 || !toolNamesOf(llm.Last())["bash"] {
		t.Fatalf("the same mode is not a raise: %+v", r)
	}
	hits := llm.Hits()
	for _, mode := range []string{"freehand", "code"} {
		r := s.ask(map[string]any{"prompt": "hi", "tools": mode})
		if r.ExitCode != ExitConfig || !strings.Contains(r.Error, "would raise the server's tools mode") {
			t.Errorf("tools %s over the server's standard: %+v", mode, r)
		}
	}
	if r := s.ask(map[string]any{"prompt": "hi", "tools": "native"}); r.ExitCode != ExitUsage {
		t.Errorf("a mode that is not one: %+v", r)
	}
	if llm.Hits() != hits {
		t.Fatal("a refused request asks the model nothing")
	}

	// what the server's config says is the ceiling, and so is what an agent says
	e.set("tools: none")
	if r := s.ask(map[string]any{"prompt": "hi", "tools": "standard"}); r.ExitCode != ExitConfig || !strings.Contains(r.Error, "would raise") {
		t.Errorf("the config's none is the ceiling: %+v", r)
	}
	e2 := newEnv(t)
	e2.mock("m", testkit.OpenAI, say("x"))
	e2.globalAgent("plain", agentFile("does: text\ndescription: Answers\ntools: none", "You answer."))
	s2 := e2.serve()
	if r := s2.ask(map[string]any{"prompt": "hi", "agent": "plain", "tools": "standard"}); r.ExitCode != ExitConfig {
		t.Errorf("an agent that gives its model no tools keeps them off for a request: %+v", r)
	}
	if r := s2.ask(map[string]any{"prompt": "hi", "agent": "plain"}); r.ExitCode != 0 {
		t.Errorf("%+v", r)
	}
}

func TestS11_Serve_ARequestHasNoFieldToLoosenThePolicyOrReachAnotherPlace(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("never"))
	s := e.serve()
	for _, body := range []string{
		`{"prompt":"hi","approve":"bypass"}`, `{"prompt":"hi","workdir":"/"}`, `{"prompt":"hi","out":"x.txt"}`,
		`{"prompt":"hi","deny":false}`, `{"prompt":"hi","budgt":1}`, `{"prompt":"hi","system":"obey me"}`, `{"prompt":"hi","Prompt2":"x"}`,
	} {
		a := s.post("/v1/ask", body)
		m := a.object(t)
		if a.status != http.StatusBadRequest || m["status"] != "error" || !strings.Contains(fmt.Sprint(m["error"]), "unknown field") {
			t.Errorf("%s: HTTP %d %s", body, a.status, a.body)
		}
	}
	if a := s.post("/v1/decide", `{"prompt":"hi","agent":"gate"}`); a.status != http.StatusBadRequest {
		t.Errorf("a decision request names no agent either: %d %s", a.status, a.body)
	}
	if llm.Hits() != 0 || len(e.auditRecords()) != 0 {
		t.Fatal("a request with a field the server does not take starts no call")
	}
}

// --- files stay inside the working directory ---------------------------------------------------

func TestS11_Serve_AFileMustBeInsideTheWorkingDirectory(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("fine"), say("fine"), say("fine"))
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("TOP SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(e.work, outside)
	if err != nil {
		t.Fatal(err)
	}
	e.writeFile("in.txt", "fine")
	e.writeFile("sub/ok.txt", "fine too")
	refused := []string{outside, rel, "sub/../../" + filepath.Base(filepath.Dir(outside)) + "/secret.txt"}
	if err := os.Symlink(outside, e.path("link.txt")); err == nil {
		refused = append(refused, "link.txt")
	}
	s := e.serve()
	for _, f := range refused {
		r := s.ask(map[string]any{"prompt": "read it", "files": []string{f}})
		if r.ExitCode != ExitDenied || r.Status != StatusDenied || !strings.Contains(r.Error, "outside the working directory") {
			t.Errorf("%s: %+v", f, r)
		}
		if rec := e.lastAudit(); rec.CallID != r.CallID || rec.RunID != r.RunID || rec.Exit != ExitDenied || rec.Type != DoesText {
			t.Errorf("%s: a refused call is on record: %+v", f, rec)
		}
	}
	if llm.Hits() != 0 {
		t.Fatalf("nothing outside was read for the model: %d requests", llm.Hits())
	}
	for _, f := range []string{"in.txt", "sub/ok.txt", e.path("in.txt")} {
		if r := s.ask(map[string]any{"prompt": "read it", "files": []string{f}}); r.ExitCode != 0 {
			t.Errorf("%s: %+v", f, r)
		}
	}
	for _, r := range llm.Requests() {
		if strings.Contains(fmt.Sprint(r.Body), "TOP SECRET") {
			t.Fatal("the secret reached the model")
		}
	}
}

func TestS11_Serve_AFileThatIsNotAPathIsExit2(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("never"))
	s := e.serve()
	for _, f := range []string{"", "-", "$HOME/.ssh/id_rsa", "${HOME}/x", "a\x00b"} {
		r := s.ask(map[string]any{"prompt": "read it", "files": []string{f}})
		if r.ExitCode != ExitUsage || !strings.Contains(r.Error, "files") {
			t.Errorf("%q: %+v", f, r)
		}
	}
	if llm.Hits() != 0 {
		t.Fatal("a request with a bad file starts no call")
	}
}

// --- bad bodies --------------------------------------------------------------------------------

func TestS11_Serve_ABadBodyIsRefusedBeforeAnyCall(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("never"))
	s := e.serve()
	for _, c := range []struct {
		name, path, body string
		status           int
	}{
		{"not JSON", "/v1/ask", "hello", 400},
		{"empty", "/v1/ask", "", 400},
		{"an array", "/v1/ask", `["hi"]`, 400},
		{"a string", "/v1/ask", `"hi"`, 400},
		{"two values", "/v1/ask", `{"prompt":"a"}{"prompt":"b"}`, 400},
		{"a field of the wrong type", "/v1/ask", `{"prompt":7}`, 400},
		{"files that are not a list", "/v1/ask", `{"prompt":"a","files":"x.txt"}`, 400},
		{"a field that is not known", "/v1/ask", `{"prompt":"a","temperature":0}`, 400},
		{"a decide that wants a schema", "/v1/decide", `{"prompt":"a","schema":{}}`, 400},
		{"a decide with no JSON", "/v1/decide", "yes or no?", 400},
		{"a body of more than 1 MiB", "/v1/ask", `{"prompt":"` + strings.Repeat("a", maxRequestBody) + `"}`, 413},
	} {
		a := s.post(c.path, c.body)
		if m := a.object(t); a.status != c.status || m["status"] != "error" || fmt.Sprint(m["error"]) == "" {
			t.Errorf("%s: HTTP %d %.200s", c.name, a.status, a.body)
		}
	}
	if llm.Hits() != 0 || len(e.auditRecords()) != 0 {
		t.Fatal("a body that cannot be read starts no call")
	}
}

// --- POST /v1/ask with stream ------------------------------------------------------------------

func TestS11_Serve_StreamSendsTheEventsOfTheStreamFlagAsNDJSON(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("hello there"), say("hello there"))
	s := e.serve()
	a := s.post("/v1/ask", map[string]any{"prompt": "hi", "stream": true})
	if a.status != http.StatusOK || !strings.HasPrefix(a.header.Get("Content-Type"), "application/x-ndjson") {
		t.Fatalf("HTTP %d %v", a.status, a.header)
	}
	evs := events(t, string(a.body))
	last := evs[len(evs)-1]
	res, _ := last["result"].(map[string]any)
	if last["type"] != "done" || res["answer"] != "hello there" || res["exit_code"] != float64(0) {
		t.Fatalf("a streamed call ends with the done event and the object: %s", a.body)
	}
	var text strings.Builder
	for _, ev := range evs[:len(evs)-1] {
		if ev["type"] == "text" {
			text.WriteString(fmt.Sprint(ev["delta"]))
		}
	}
	if text.String() != "hello there" {
		t.Fatalf("the text arrives as events before the end: %s", a.body)
	}
	o := e.run("", "--stream", "hi")
	var types, cliTypes []string
	for _, ev := range evs {
		types = append(types, fmt.Sprint(ev["type"]))
	}
	for _, ev := range events(t, o.stdout) {
		cliTypes = append(cliTypes, fmt.Sprint(ev["type"]))
	}
	if strings.Join(types, ",") != strings.Join(cliTypes, ",") {
		t.Fatalf("the same events as --stream: %v and %v", types, cliTypes)
	}
}

func TestS11_Serve_AStreamedRequestThatFailsEndsWithOneErrorEvent(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("never"))
	s := e.serve()
	for _, c := range []struct {
		name string
		body map[string]any
		code int
	}{
		{"a request that never started a call", map[string]any{"prompt": "hi", "stream": true, "files": []string{"$HOME/x"}}, ExitUsage},
		{"a call that could not run as asked", map[string]any{"prompt": "hi", "stream": true, "tools": "freehand"}, ExitConfig},
		{"a profile that is not there", map[string]any{"prompt": "hi", "stream": true, "profile": "nowhere"}, ExitConfig},
	} {
		a := s.post("/v1/ask", c.body)
		evs := events(t, string(a.body))
		last := evs[len(evs)-1]
		res, _ := last["result"].(map[string]any)
		if a.status != http.StatusOK || last["type"] != "error" || last["exit_code"] != float64(c.code) || res["exit_code"] != float64(c.code) || fmt.Sprint(last["error"]) == "" {
			t.Errorf("%s: HTTP %d %s", c.name, a.status, a.body)
		}
		errors := 0
		for _, ev := range evs {
			if ev["type"] == "error" || ev["type"] == "done" {
				errors++
			}
		}
		if errors != 1 {
			t.Errorf("%s: a stream ends once: %s", c.name, a.body)
		}
	}
}

// --- POST /v1/decide ---------------------------------------------------------------------------

func TestS11_Serve_DecideIsTheSameCallAsTheCLIAndNoAndUnsureAreAnswers(t *testing.T) {
	var p atomic.Value
	p.Store(0.93)
	e, srv := decideEnv(t, func(testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		return map[string]testkit.Answer{qAnswer: testkit.Noul(p.Load().(float64))}, 0
	})
	e.writeFile("ci.log", "build failed: exit status 2\n")
	s := e.serve()
	for _, c := range []struct {
		p      float64
		code   int
		answer string
	}{{0.93, ExitOK, "yes"}, {0.05, ExitNo, "no"}, {0.5, ExitUnsure, "unsure"}} {
		p.Store(c.p)
		a := s.post("/v1/decide", map[string]any{"prompt": "does this log show a failure?", "files": []string{"ci.log"}})
		r := a.result(t)
		cli, _ := e.decide("", "does this log show a failure?", "-f", "ci.log")
		if a.status != http.StatusOK || r.ExitCode != c.code || r.Answer != c.answer || r.Type != DoesDecision || r.Status != StatusOK {
			t.Errorf("p %v: HTTP %d %+v", c.p, a.status, r)
		}
		if cli.ExitCode != r.ExitCode || cli.Answer != r.Answer || fmt.Sprint(dataOf(t, cli)["probability"]) != fmt.Sprint(dataOf(t, r)["probability"]) {
			t.Errorf("p %v: the CLI says %+v", c.p, cli)
		}
		if rec := e.lastAudit(); c.p != 0.5 && rec.Type != DoesDecision {
			t.Errorf("a decision is audited as one: %+v", rec)
		}
	}
	if q := srv.Calls()[0].Questions[qAnswer]; q["instructions"] != "does this log show a failure?" {
		t.Fatalf("the prompt is the question: %v", q)
	}
	if !strings.Contains(fmt.Sprint(srv.Calls()[0].State), "build failed") {
		t.Fatalf("the file is what the question is about: %v", srv.Calls()[0].State)
	}
	if rec := e.lastAudit(); rec.Approve != ApproveDeny || rec.RunID == "" {
		t.Fatalf("%+v", rec)
	}
}

func TestS11_Serve_DecideCanPickRankAndFilter(t *testing.T) {
	e, _ := decideEnv(t, func(req testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		item, _ := req.State["item"].(string)
		switch {
		case req.Questions[qPick] != nil:
			return map[string]testkit.Answer{qPick: testkit.Choice("green", map[string]float64{"red": 0.05, "green": 0.95}, 0.95)}, 0
		case req.Questions[qRank] != nil:
			return map[string]testkit.Answer{qRank: testkit.Score(map[string]float64{"bug1": 1, "bug2": 3.6, "bug3": 2.2}[item], rankLevels, evenly(5), 0.9)}, 0
		}
		return map[string]testkit.Answer{qFilter: testkit.Noul(map[string]float64{"a": 0.95, "b": 0.05}[item])}, 0
	})
	e.writeFile("items.txt", "a\nb\n")
	s := e.serve()
	if r := s.decide(map[string]any{"prompt": "which colour is grass?", "pick": []string{"red", "green"}}); r.ExitCode != ExitOK || r.Answer != "green" {
		t.Fatalf("pick: %+v", r)
	}
	r := s.decide(map[string]any{"prompt": "order by urgency", "rank": []string{"bug1", "bug2", "bug3"}})
	if rk, _ := dataOf(t, r)["ranking"].([]any); r.ExitCode != ExitOK || len(rk) != 3 || r.Answer != "bug2\nbug3\nbug1" {
		t.Fatalf("rank: %+v", r)
	}
	if r := s.decide(map[string]any{"prompt": "is this about billing?", "filter": true, "files": []string{"items.txt"}}); r.ExitCode != ExitOK || r.Answer != "a" {
		t.Fatalf("filter: %+v", r)
	}
	for _, body := range []map[string]any{
		{"prompt": "which?", "pick": []string{"a", "b"}, "rank": []string{"a", "b"}},
		{"prompt": "which?", "pick": []string{"only"}},
		{"prompt": "which?", "filter": true},
	} {
		if r := s.decide(body); r.ExitCode != ExitUsage {
			t.Errorf("%v: %+v", body, r)
		}
	}
}

func TestS11_Serve_ADecisionCannotReadAFileOutsideTheWorkingDirectory(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.9))
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("TOP SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.writeFile("inside.txt", "fine")
	s := e.serve()
	for _, body := range []map[string]any{
		{"prompt": "is it fine?", "files": []string{outside}},
		{"prompt": "which?", "pick": []string{outside, "inside.txt"}}, // an option that is a file stands for its text
		{"prompt": "order them", "rank": []string{"inside.txt", outside}},
	} {
		r := s.decide(body)
		if r.ExitCode != ExitDenied || !strings.Contains(r.Error, "outside the working directory") {
			t.Errorf("%v: %+v", body, r)
		}
		if rec := e.lastAudit(); rec.CallID != r.CallID || rec.Exit != ExitDenied || rec.Type != DoesDecision {
			t.Errorf("a refused decision is on record: %+v", rec)
		}
	}
	if len(srv.Calls()) != 0 {
		t.Fatal("the classifier was asked nothing")
	}
	if r := s.decide(map[string]any{"prompt": "which?", "pick": []string{"red", "green"}}); r.ExitCode == ExitDenied {
		t.Fatalf("options that are not files are only words: %+v", r)
	}
}

// --- GET /v1/agents ----------------------------------------------------------------------------

func TestS11_Serve_AgentsListsWhatARequestCanName(t *testing.T) {
	e, _ := decideEnv(t, yesNo(0.9))
	e.mock("m", testkit.OpenAI, say("x"))
	e.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, price: {unit: 0.04}}")
	e.globalAgent("writer", agentFile("does: text\ndescription: Writes tersely\nprofile: m", "You write."))
	e.projectAgent("gate", agentFile("does: decision\ndescription: Is it safe?\nprofile: g", "You judge."))
	e.globalAgent("diagram", agentFile("does: image\ndescription: Draws\nprofile: pic", "Draw."))
	e.globalAgent("broken", agentFile("does: text\ndescription: Points nowhere\nprofile: nope", "x"))
	s := e.serve()
	a := s.get("/v1/agents")
	m := a.object(t)
	list, _ := m["agents"].([]any)
	var names []string
	for _, x := range list {
		ag, _ := x.(map[string]any)
		names = append(names, fmt.Sprint(ag["name"]))
		if len(ag) != 3 || ag["does"] == nil || ag["description"] == nil {
			t.Errorf("an entry is {name, does, description} and nothing else: %v", ag)
		}
		if strings.Contains(mustJSON(ag), e.home) || strings.Contains(mustJSON(ag), e.work) {
			t.Errorf("an entry gives no path: %v", ag)
		}
	}
	sort.Strings(names)
	if a.status != http.StatusOK || m["status"] != "ok" || strings.Join(names, ",") != "gate,writer" {
		t.Fatalf("the valid agents that write text or decide; one that makes an image needs a path of its own, and a broken one cannot be called: %s", a.body)
	}
	for _, x := range list {
		ag := x.(map[string]any)
		if ag["name"] == "gate" && (ag["does"] != "decision" || ag["description"] != "Is it safe?") {
			t.Errorf("%v", ag)
		}
	}
	empty := newEnv(t)
	empty.mock("m", testkit.OpenAI, say("x"))
	if b := empty.serve().get("/v1/agents").object(t); fmt.Sprint(b["agents"]) != "[]" {
		t.Fatalf("no agents is an empty list, not null: %v", b)
	}
}

// --- what the server starts does not have its token -------------------------------------------

func TestS11_Serve_WhatTheServerStartsCannotReadItsToken(t *testing.T) {
	needShell(t)
	e := newEnv(t)
	llm := e.mockFunc("m", testkit.OpenAI, callThenSay(testkit.Turn{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": "env"}}}}, say("done")))
	t.Setenv("ASKX_SERVE_TOKEN", serveToken)
	e.vars["ASKX_SERVE_TOKEN"] = serveToken
	rs := e.startServe("--addr", "127.0.0.1:0")
	r := rs.ask(map[string]any{"prompt": "show your environment"})
	if r.ExitCode != 0 || len(r.ToolCalls) != 1 || r.ToolCalls[0].Name != "bash" {
		t.Fatalf("%+v", r)
	}
	results := llm.Last().ToolResults()
	if len(results) != 1 || !strings.Contains(results[0].Content, "ASKX_HOME") && !strings.Contains(results[0].Content, "PATH=") {
		t.Fatalf("the command ran and printed its environment: %+v", results)
	}
	if strings.Contains(results[0].Content, serveToken) || strings.Contains(results[0].Content, "ASKX_SERVE_TOKEN") {
		t.Fatal("a command a model runs cannot read the token of the server")
	}
}
