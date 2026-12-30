package askx

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/muthuishere/askx/internal/askx/chatmd"
)

// The chat page of askx serve --chat: a page at /chat/ and its routes at /chat/api/. The page is
// public and holds nothing; every other route needs a sign-in, except from this machine (chat_signin.go). This page can run agents
// on the person's machine, so a request must also be for an address the server answers for, and one
// that changes something must come from the page itself (chat_origin.go).

const (
	minChatToken   = 20 // characters; the token is all that stands between a stranger and a shell
	chatSignInLife = 30 * 24 * time.Hour
	maxChatText    = 200_000
	chatPing       = 20 * time.Second
	chatEvery      = 120 * time.Millisecond // how often an answer being written is sent, at most
)

//go:embed chatweb
var chatWeb embed.FS

type chatServer struct {
	s       *server
	origins originList
	lan     bool   // it listens on more than this machine: a private IP address is one of its own
	ask     bool   // --sign-in: a browser on this machine signs in too
	jwtKey  []byte // nil without a token
	folder  string
	shell   map[string]shellFile
	ctx     context.Context // ends with the server: every run and event stream is under it
	cancel  context.CancelFunc
	runs    sync.WaitGroup
	lock    *os.File

	sched    *schedule
	settings sync.Mutex                         // one change of the settings at a time
	tell     func(title, body, id string) error // posts a notification that opens a conversation; nil in tests
	desk     *desk                              // where questions are asked with a card; nil where there is none
	cards    cardLine

	mu        sync.Mutex
	closing   bool
	signedOut map[string]int64   // the ID of a JWT that was signed out, and when it would have ended
	tries     map[string]chatTry // sign-ins tried, by address
	convs     map[string]*chatConv
	subs      map[chan struct{}]bool
	front     map[string]bool // the open event streams, by the name the page gave them: is that page in front of the person
}

type shellFile struct {
	data []byte
	mime string
}

// newChat makes the chat page of a server. One server at a time may have the conversations of a home.
func newChat(s *server, origins originList) (*chatServer, error) {
	if err := os.MkdirAll(chatsDir(s.home), 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(chatsDir(s.home), ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	locked := make(chan error, 1)
	go func() { locked <- lockFile(lock) }()
	select {
	case err := <-locked:
		if err != nil {
			lock.Close()
			return nil, err
		}
	case <-time.After(time.Second):
		return nil, fmt.Errorf("another askx serve --chat uses the conversations in %s: stop it, or set ASKX_HOME", chatsDir(s.home))
	}
	c := &chatServer{s: s, origins: origins, lock: lock, jwtKey: s.jwtKey, signedOut: loadSignedOut(s.home), tries: map[string]chatTry{}, convs: map[string]*chatConv{}, subs: map[chan struct{}]bool{}, front: map[string]bool{}}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	c.folder, _ = os.Getwd()
	if h := userHome(s.env); h != "" {
		if r := relTo(h, c.folder); !filepath.IsAbs(r) {
			c.folder = filepath.Join("~", r)
		}
	}
	for id, r := range loadChats(s.home, s.stderr) {
		if r.Runs.Name == "" { // from before askx kept it: what its agent runs on now, for the next message
			if t, err := s.chatTargetFor(r.Kind, r.Agent); err == nil {
				r.Runs = t.runs
			}
		}
		c.convs[id] = &chatConv{rec: r}
	}
	c.sched = loadSchedule(s.home, s.stderr)
	c.settleRuns()
	c.shell, err = chatShell()
	return c, err
}

// chatShell reads the files of the page. The service worker is given the hash of all of them, so a
// new askx replaces what a browser kept from the last one.
func chatShell() (map[string]shellFile, error) {
	ents, err := chatWeb.ReadDir("chatweb")
	if err != nil {
		return nil, err
	}
	types := map[string]string{".html": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8",
		".webmanifest": "application/manifest+json", ".png": "image/png", ".svg": "image/svg+xml"}
	out := map[string]shellFile{}
	sum := sha256.New()
	var logos []string
	for _, e := range ents {
		b, err := chatWeb.ReadFile("chatweb/" + e.Name())
		if err != nil {
			return nil, err
		}
		sum.Write(b)
		out[e.Name()] = shellFile{b, types[filepath.Ext(e.Name())]}
		if strings.HasPrefix(e.Name(), "logo-") {
			logos = append(logos, "/chat/"+e.Name())
		}
	}
	sw := out["sw.js"]
	sw.data = []byte(strings.NewReplacer("ASKX_SHELL_VERSION", hex.EncodeToString(sum.Sum(nil)[:8]), "ASKX_SHELL_LOGOS", strings.Join(logos, "', '")).Replace(string(sw.data)))
	out["sw.js"] = sw
	return out, nil
}

// close ends every event stream and run, and waits for the runs to be recorded.
func (c *chatServer) close() {
	c.mu.Lock()
	c.closing = true
	c.mu.Unlock()
	c.cancel()
	done := make(chan struct{})
	go func() { c.runs.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(shutdownGrace):
	}
	unlockFile(c.lock)
	c.lock.Close()
}

func (c *chatServer) handler() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /chat/api/state", c.handleState)
	api.HandleFunc("GET /chat/api/events", c.handleEvents)
	api.HandleFunc("POST /chat/api/front", c.handleFront)
	api.HandleFunc("GET /chat/api/chats/{id}/files/{name}", c.handleFile)
	api.HandleFunc("POST /chat/api/signout", c.handleSignOut)
	api.HandleFunc("GET /chat/api/settings", c.handleSettings)
	api.HandleFunc("POST /chat/api/settings/{do}", c.handleSettingsDo)
	api.HandleFunc("GET /chat/api/schedule", c.handleSchedule)
	api.HandleFunc("POST /chat/api/schedule/{do}", c.handleScheduleDo)
	api.HandleFunc("POST /chat/api/uploads", c.handleUpload)
	api.HandleFunc("GET /chat/api/uploads/{id}", c.handleUploaded)
	api.HandleFunc("POST /chat/api/rewrite", c.handleRewrite)
	api.HandleFunc("POST /chat/api/chats", c.handleCreate)
	api.HandleFunc("POST /chat/api/chats/{id}/{do}", c.handleDo)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /chat", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/chat/", http.StatusFound) })
	mux.HandleFunc("GET /chat/{$}", c.handleShell)
	mux.HandleFunc("GET /chat/{file}", c.handleShell)
	mux.HandleFunc("POST /chat/api/signin", c.handleSignIn)
	mux.Handle("/chat/api/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !c.signedIn(r) {
			writeError(w, http.StatusUnauthorized, "sign in first")
			return
		}
		api.ServeHTTP(w, r)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; media-src 'self'; connect-src 'self'; manifest-src 'self'; worker-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		if _, ok := c.own(r); !ok {
			writeError(w, http.StatusForbidden, "this address is not one askx serve answers for: start it with --origin https://NAME to use another name")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/chat/api/") {
			if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
				writeError(w, http.StatusForbidden, "this request comes from another site")
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !c.allows(r) {
				writeError(w, http.StatusForbidden, "this request does not come from the askx page")
				return
			}
			// a file is sent as it is; that type, too, is one another site cannot send without being asked first
			want, say := "application/json", "send JSON"
			if r.URL.Path == "/chat/api/uploads" {
				want, say = "application/octet-stream", "send the file as application/octet-stream"
			}
			if t, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); t != want {
				writeError(w, http.StatusUnsupportedMediaType, "%s", say)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func (c *chatServer) handleShell(w http.ResponseWriter, r *http.Request) {
	f, ok := c.shell[firstNonEmpty(r.PathValue("file"), "index.html")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", f.mime)
	w.Header().Set("Cache-Control", "no-cache")
	if strings.HasPrefix(r.PathValue("file"), "logo-") { // the page draws them again and again
		w.Header().Set("Cache-Control", "private, max-age=3600")
	}
	w.Write(f.data)
}

// ---- what the page can choose

type chatChoice struct {
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Does        string `json:"does"` // text | image | video
	Description string `json:"description"`
	Label       string `json:"label"`
	Warn        bool   `json:"warn"`
	Project     bool   `json:"project"`
	Default     bool   `json:"default"`
	Makes       string `json:"makes,omitempty"` // image | video, made directly or by the tool of a text agent

	Runs *runsView `json:"runs,omitempty"`
}

func (c *chatServer) handleState(w http.ResponseWriter, r *http.Request) {
	cfg, err := loadConfig(c.s.home)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "%v", err)
		return
	}
	out := []chatChoice{}
	cwd, _ := os.Getwd()
	for _, e := range discoverAgents(c.s.home, cwd, c.s.env) {
		if !e.Active || e.problem(cfg) != nil || e.Agent.Does == DoesDecision {
			continue
		}
		t := c.s.chatTarget(cfg, e.Agent, "")
		out = append(out, chatChoice{Kind: "agent", Makes: t.result, Name: e.Name, Does: e.Agent.Does, Description: e.Agent.Description, Label: t.label, Warn: t.warn, Project: e.Source == agentProject, Runs: t.runs.view()})
	}
	for _, n := range cfg.names() {
		p := cfg.Profiles[n]
		if p.Does == DoesDecision {
			continue
		}
		t := c.s.chatTarget(cfg, nil, n)
		out = append(out, chatChoice{Kind: "profile", Makes: t.result, Name: n, Does: p.Does, Label: t.label, Warn: t.warn, Runs: t.runs.view(),
			Description: firstNonEmpty(p.Description, strings.Trim(p.Provider+", "+p.Model, ", "))})
	}
	at := func(kind, name string) int {
		return slices.IndexFunc(out, func(x chatChoice) bool { return x.Kind == kind && x.Name == name })
	}
	if i := at(cfg.chatDefault(func(kind, name string) bool { return at(kind, name) >= 0 })); i >= 0 {
		out[i].Default = true
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "folder": c.folder, "version": Version, "choices": out, "image": cfg.Defaults.Image, "local": c.open(r)})
}

// ---- conversations

func (c *chatServer) read(w http.ResponseWriter, r *http.Request, v any) bool {
	b, ok := readBody(w, r)
	if !ok {
		return false
	}
	if err := decodeStrict(b, v); err != nil {
		writeError(w, http.StatusBadRequest, "%v", err)
		return false
	}
	return true
}

func (c *chatServer) conv(id string) *chatConv {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.convs[id]
}

func checkChatText(s string) error {
	switch {
	case strings.TrimSpace(s) == "":
		return errors.New("the message is empty")
	case len(s) > maxChatText:
		return fmt.Errorf("the message is longer than %d bytes: put it in a file in the folder and name the file", maxChatText)
	}
	return nil
}

func (c *chatServer) checkMessage(text string, image bool) error {
	if err := checkChatText(text); err != nil || !image {
		return err
	}
	cfg, err := loadConfig(c.s.home)
	if err == nil && cfg.Defaults.Image == "" {
		err = errors.New(noImageProfile)
	}
	return err
}

func (c *chatServer) handleCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind  string   `json:"kind"`
		Name  string   `json:"name"`
		Text  string   `json:"text"`
		Image bool     `json:"image"`
		Files []string `json:"files"` // uploads
	}
	if !c.read(w, r, &req) {
		return
	}
	err := c.checkMessage(req.Text, req.Image)
	if err == nil {
		_, err = c.s.chatTargetFor(req.Kind, req.Name)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "%v", err)
		return
	}
	id, err := c.create(req.Kind, req.Name, req.Text, req.Image, req.Files)
	if err != nil {
		writeError(w, http.StatusBadRequest, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "id": id})
}

// create begins a conversation with its first message.
func (c *chatServer) create(kind, name, text string, image bool, files []string) (string, error) {
	v := c.newConv(kind, name, text, "")
	return v.rec.ID, c.first(v, text, image, files)
}

// newConv is a conversation without a message yet. event is what began it, when nobody did.
func (c *chatServer) newConv(kind, name, title, event string) *chatConv {
	now := time.Now().UTC()
	return &chatConv{rec: &chatRecord{Version: 1, ID: newID(), Title: chatTitle(title), Kind: kind, Agent: name, Event: event, Created: now, Updated: now}}
}

// first sends the first message of a conversation, which is not there without it.
func (c *chatServer) first(v *chatConv, text string, image bool, files []string) error {
	c.mu.Lock()
	c.convs[v.rec.ID] = v
	c.mu.Unlock()
	err := c.send(v, text, image, files)
	if err != nil {
		os.RemoveAll(chatDir(c.s.home, v.rec.ID))
		c.mu.Lock()
		delete(c.convs, v.rec.ID)
		c.mu.Unlock()
	}
	return err
}

// handleDo is everything that is done to a conversation: send, stop, answer, undo, rename, branch, delete.
func (c *chatServer) handleDo(w http.ResponseWriter, r *http.Request) {
	v := c.conv(r.PathValue("id"))
	if v == nil {
		writeError(w, http.StatusNotFound, "there is no such conversation")
		return
	}
	var err error
	switch r.PathValue("do") {
	case "send":
		var req struct {
			Text  string   `json:"text"`
			Image bool     `json:"image"`
			Files []string `json:"files"` // uploads, or files of an earlier message by name
		}
		if !c.read(w, r, &req) {
			return
		}
		if err = c.checkMessage(req.Text, req.Image); err == nil {
			err = c.send(v, req.Text, req.Image, req.Files)
		}
	case "do": // one of the buttons under the last answer
		var req struct {
			Turn   int `json:"turn"`
			Action int `json:"action"`
		}
		if !c.read(w, r, &req) {
			return
		}
		err = c.press(v, req.Turn, req.Action)
	case "answer":
		var req struct {
			Request string `json:"request"`
			Approve *bool  `json:"approve"`
			Seen    string `json:"seen"` // from show, for a request with a hidden part
			Reason  string `json:"reason"`
		}
		if !c.read(w, r, &req) {
			return
		}
		if req.Approve == nil {
			err = errors.New("say approve: true or false")
		} else {
			err = c.answer(v, req.Request, *req.Approve, req.Seen, firstLine(strings.TrimSpace(req.Reason), 1000))
		}
	case "show":
		var req struct {
			Request string `json:"request"`
		}
		if !c.read(w, r, &req) {
			return
		}
		var args [][2]string
		var seen string
		if args, seen, err = c.showAll(v, req.Request); err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "args": args, "seen": seen})
			return
		}
	case "branch":
		var req struct {
			Turn int `json:"turn"` // the last one to copy; 0 is all of them
		}
		if !c.read(w, r, &req) {
			return
		}
		var id string
		if id, err = c.branch(v, req.Turn); err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "id": id})
			return
		}
	case "rename":
		var req struct {
			Title string `json:"title"`
		}
		if !c.read(w, r, &req) {
			return
		}
		err = c.rename(v, req.Title)
	case "stop", "undo", "delete":
		var req struct{}
		if !c.read(w, r, &req) {
			return
		}
		switch r.PathValue("do") {
		case "stop":
			err = c.stop(v)
		case "undo":
			err = c.undo(v)
		default:
			err = c.remove(v)
		}
	default:
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusConflict, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (c *chatServer) rename(v *chatConv, title string) error {
	title = chatTitle(title)
	if title == "" {
		return errors.New("the title is empty")
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.rec.Title = title
	v.rec.Seq++
	c.notify()
	return saveChat(c.s.home, v.rec)
}

// ---- events

func (c *chatServer) notify() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for ch := range c.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// handleFront is how a page says that it came to the front or left it. A page that is gone says
// nothing, so what it said ends with its event stream.
func (c *chatServer) handleFront(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Stream string `json:"stream"`
		Front  bool   `json:"front"`
	}
	if !c.read(w, r, &req) {
		return
	}
	c.mu.Lock()
	if _, ok := c.front[req.Stream]; ok {
		c.front[req.Stream] = req.Front
	}
	c.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

// watched says whether a page is in front of the person, who then needs no notification.
func (c *chatServer) watched() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, front := range c.front {
		if front {
			return true
		}
	}
	return false
}

// handleEvents is the one stream a page follows (server-sent events): the list of conversations, and
// the conversation it shows. Every change to a conversation has a number, which is the ID of the
// event. A page that comes back says the last number it saw and is sent the turns that changed since.
func (c *chatServer) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "this connection cannot stream")
		return
	}
	v := c.conv(r.URL.Query().Get("chat"))
	after, _ := strconv.ParseInt(firstNonEmpty(r.Header.Get("Last-Event-ID"), r.URL.Query().Get("after")), 10, 64)
	ch := make(chan struct{}, 1)
	stream := r.URL.Query().Get("stream")
	c.mu.Lock()
	c.subs[ch] = true
	if stream != "" {
		c.front[stream] = r.URL.Query().Get("front") == "1"
	}
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.subs, ch)
		delete(c.front, stream)
		c.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, "retry: 1500\n\n")
	send := func(event, id string, data any) (int, error) {
		b, err := json.Marshal(data)
		if err != nil {
			return 0, err
		}
		if id != "" {
			id = "id: " + id + "\n"
		}
		_, err = fmt.Fprintf(w, "event: %s\n%sdata: %s\n\n", event, id, b)
		flusher.Flush()
		return len(b), err
	}
	ping := time.NewTicker(chatPing)
	defer ping.Stop()
	list := ""
	first := true
	for {
		if !c.signedIn(r) {
			return
		}
		rows := c.rows()
		if b, _ := json.Marshal(rows); string(b) != list {
			list = string(b)
			if _, err := send("list", "", rows); err != nil {
				return
			}
		}
		if v != nil {
			if view := v.view(c.s.home, after, first); view != nil {
				n, err := send("chat", strconv.FormatInt(view.Seq, 10), view)
				if err != nil {
					return
				}
				after = view.Seq
				// a long answer is sent whole each time, so it is sent less often
				select {
				case <-time.After(chatEvery + time.Duration(n)*5*time.Microsecond):
				case <-r.Context().Done():
					return
				case <-c.ctx.Done():
					return
				}
			}
		}
		first = false
		select {
		case <-ch:
		case <-ping.C:
			if _, err := send("ping", "", struct{}{}); err != nil {
				return
			}
		case <-r.Context().Done():
			return
		case <-c.ctx.Done():
			return
		}
	}
}

type chatRow struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Agent   string    `json:"agent"`
	Runs    *runsView `json:"runs,omitempty"`
	Updated time.Time `json:"updated"`
	State   string    `json:"state"`
	Event   bool      `json:"event,omitempty"` // it began by itself
	Run     string    `json:"run,omitempty"`   // how the scheduled run it was begun for stands
}

// rows is the list of conversations, the newest first.
func (c *chatServer) rows() []chatRow {
	c.mu.Lock()
	convs := make([]*chatConv, 0, len(c.convs))
	for _, v := range c.convs {
		convs = append(convs, v)
	}
	c.mu.Unlock()
	rows := make([]chatRow, 0, len(convs))
	for _, v := range convs {
		v.mu.Lock()
		row := chatRow{ID: v.rec.ID, Title: v.rec.Title, Agent: v.rec.Agent, Updated: v.rec.Updated, Runs: v.rec.Runs.view(), Event: v.rec.Event != ""}
		if t := v.rec.last(); t != nil {
			row.State = t.State
		}
		if v.rec.Plan != nil {
			row.Run = v.rec.Plan.State
		}
		v.mu.Unlock()
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if !rows[i].Updated.Equal(rows[j].Updated) {
			return rows[i].Updated.After(rows[j].Updated)
		}
		return rows[i].ID < rows[j].ID
	})
	return rows
}

// ---- a conversation as the page draws it

type chatView struct {
	ID        string     `json:"id"`
	Seq       int64      `json:"seq"`
	Title     string     `json:"title"`
	Kind      string     `json:"kind"`
	Agent     string     `json:"agent"`
	Runs      *runsView  `json:"runs,omitempty"`
	Run       *chatPlan  `json:"run,omitempty"` // the scheduled run it was begun for
	All       bool       `json:"all"`           // turns is all of them, not only what changed
	Turns     []turnView `json:"turns"`
	Tokens    int64      `json:"tokens"`
	Estimated bool       `json:"estimated"`
	USD       float64    `json:"usd"`
	Priced    bool       `json:"priced"`
}

type turnView struct {
	ID        int           `json:"id"`
	Step      int           `json:"step,omitempty"` // of its scheduled run
	Text      string        `json:"text"`
	Image     bool          `json:"image"`
	Files     []fileView    `json:"files,omitempty"` // what the person attached
	State     string        `json:"state"`
	Stopping  bool          `json:"stopping"`
	Legs      []legView     `json:"legs"`
	Ask       *askView      `json:"ask,omitempty"`
	Error     string        `json:"error,omitempty"`
	AskHint   bool          `json:"ask_hint"`
	Changed   []string      `json:"changed,omitempty"`
	Council   []councilView `json:"council,omitempty"`
	Profile   string        `json:"profile"`
	Runs      *runsView     `json:"runs,omitempty"`
	By        string        `json:"by"`
	Kind      string        `json:"kind"`
	Alone     bool          `json:"alone"`
	Makes     string        `json:"makes,omitempty"`
	Tokens    int64         `json:"tokens"`
	Estimated bool          `json:"estimated"`
	USD       float64       `json:"usd"`
	Priced    bool          `json:"priced"`
	Ms        int64         `json:"ms"`
	Forgotten bool          `json:"forgotten"` // the model will not remember it
}

type legView struct {
	Note    string           `json:"note,omitempty"`
	Steps   []chatStep       `json:"steps,omitempty"`
	Body    []chatmd.Segment `json:"body,omitempty"`
	Text    string           `json:"text,omitempty"`    // the markdown itself, to copy
	Actions []chatAction     `json:"actions,omitempty"` // the buttons under it
	Files   []fileView       `json:"files,omitempty"`
	More    int              `json:"more,omitempty"`
}

type askView struct {
	ID      string      `json:"id"`
	Tool    string      `json:"tool"`
	Reason  string      `json:"reason"`
	Args    [][2]string `json:"args"`
	Expires string      `json:"expires"`
	Cut     bool        `json:"cut,omitempty"`    // not all of it is shown, so it cannot be approved here
	Hidden  bool        `json:"hidden,omitempty"` // a part looks like a secret: it has to be shown first
	altered bool        // something in Args is written out and not shown as it is
}

type councilView struct {
	Member string             `json:"member"`
	Model  string             `json:"model"`
	Runs   *runsView          `json:"runs,omitempty"`
	Error  string             `json:"error,omitempty"`
	Turns  [][]chatmd.Segment `json:"turns"`
}

// view is what changed after a number, or all of it for a page that has nothing yet or has seen a
// turn that is gone. It is nil when nothing changed.
func (v *chatConv) view(h string, after int64, first bool) *chatView {
	v.mu.Lock()
	defer v.mu.Unlock()
	r := v.rec
	if after == r.Seq && !first {
		return nil
	}
	out := &chatView{ID: r.ID, Seq: r.Seq, Title: r.Title, Kind: r.Kind, Agent: r.Agent, Runs: r.Runs.view(), Turns: []turnView{}}
	if r.Plan != nil {
		p := *r.Plan
		out.Run = &p
	}
	out.All = after <= 0 || after > r.Seq || after < r.Reset
	for _, t := range r.Turns {
		if !t.Branched {
			out.Tokens += t.Usage.Total
			out.USD += t.USD
			out.Estimated = out.Estimated || t.Usage.Estimated
			out.Priced = out.Priced || t.Priced
		}
		if out.All || t.Seq > after {
			out.Turns = append(out.Turns, t.view(h, r.ID))
		}
	}
	return out
}

func (t *chatTurn) view(h, id string) turnView {
	o := turnView{ID: t.ID, Step: t.Step, Text: t.Text, Image: t.Image, State: t.State, Stopping: t.stopping, Error: t.Error, AskHint: t.AskHint,
		Changed: t.Changed, Profile: t.Profile, Runs: t.Runs.view(), By: t.By, Kind: t.Kind, Alone: t.Alone, Makes: t.Makes, Tokens: t.Usage.Total, Estimated: t.Usage.Estimated, USD: t.USD, Priced: t.Priced, Ms: t.Ms,
		Forgotten: !t.Remembered && t.State != turnWorking && t.State != turnWaiting}
	for i := range t.Files {
		o.Files = append(o.Files, t.Files[i].view(h, id))
	}
	for _, l := range t.Legs {
		text, acts := chatActions(l.Text)
		lv := legView{Note: writtenOut(l.Note), Steps: append([]chatStep(nil), l.Steps...), Body: chatmd.Render(text), Text: text, Actions: acts, More: l.More}
		for i := range lv.Steps {
			lv.Steps[i].Detail = writtenOut(lv.Steps[i].Detail)
		}
		for i := range l.Files {
			lv.Files = append(lv.Files, l.Files[i].view(h, id))
		}
		o.Legs = append(o.Legs, lv)
	}
	for i, m := range t.Council {
		cv := councilView{Member: m.Member, Model: m.Model, Error: m.Error}
		if i < len(t.MemberRuns) {
			cv.Runs = t.MemberRuns[i].view()
		}
		for _, s := range m.Turns {
			cv.Turns = append(cv.Turns, chatmd.Render(s))
		}
		o.Council = append(o.Council, cv)
	}
	if t.State == turnWaiting && t.Request != nil {
		o.Ask = askViewOf(t.Request, t.Expires)
		o.Ask.Hidden = t.Hidden
	}
	return o
}

// maxAskArg is how much of an argument the page is sent. A request that is longer can only be declined
// there: nobody approves what they were not shown.
const maxAskArg = 100_000

func askViewOf(p *PendingRequest, expires string) *askView {
	a := &askView{ID: p.ID, Expires: expires, Args: [][2]string{}}
	a.Tool, _ = p.Data["tool"].(string)
	a.Reason, _ = p.Data["reason"].(string)
	a.Tool, a.Reason = line(a.Tool), line(a.Reason)
	args, _ := p.Data["arguments"].(map[string]any)
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		s, ok := args[k].(string)
		if !ok {
			b, _ := json.Marshal(args[k])
			s = string(b)
		}
		kept := strings.HasSuffix(s, cutMark) // by an askx that cut it
		w := writtenOut(s)                    // nothing may look like another command
		a.altered = a.altered || w != s || line(k) != k
		s = w
		if r := []rune(s); len(r) > maxAskArg {
			s = fmt.Sprintf("%s\n… cut here: %d more characters are not shown", string(r[:maxAskArg]), len(r)-maxAskArg)
			a.Cut = true
		}
		a.Cut = a.Cut || kept
		a.Args = append(a.Args, [2]string{line(k), s})
	}
	return a
}
