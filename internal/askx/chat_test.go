package askx

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// Layer 2, the chat page of askx serve --chat. Each test talks to it over HTTP as a browser would:
// it signs in, keeps the cookie, and sends the headers a browser sends.

type chatPage struct {
	t      *testing.T
	e      *env
	c      *chatServer
	url    string
	cookie *http.Cookie
	stop   func()
}

func (e *env) chat(origins ...string) *chatPage {
	e.t.Helper()
	pool := newWarmPool(e.home, 0)
	s := newServer(e.home, func(k string) string { return e.vars[k] }, serveToken, pool, io.Discard)
	c, err := newChat(s, origins)
	if err != nil {
		e.t.Fatal(err)
	}
	s.chat = c
	c.ask = true // the tests run on this machine; TestChat_ThisMachineNeedsNoSignIn is about that
	ts := httptest.NewServer(s.handler())
	p := &chatPage{t: e.t, e: e, c: c, url: ts.URL}
	stopped := false
	p.stop = func() {
		if !stopped {
			stopped = true
			c.close()
			ts.Close()
			pool.close()
		}
	}
	e.t.Cleanup(p.stop)
	return p
}

// do sends a request as the page does; tweak changes it into one the page would not send.
func (p *chatPage) do(method, path string, body any, tweak func(*http.Request)) answer {
	p.t.Helper()
	b, _ := json.Marshal(body)
	req, err := http.NewRequest(method, p.url+path, bytes.NewReader(b))
	if err != nil {
		p.t.Fatal(err)
	}
	if method == "POST" {
		req.Header.Set("Origin", p.url)
		req.Header.Set("Content-Type", "application/json")
	}
	if p.cookie != nil {
		req.AddCookie(p.cookie)
	}
	if tweak != nil {
		tweak(req)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return answer{status: resp.StatusCode, header: resp.Header, body: raw}
}

func (p *chatPage) signIn() *chatPage {
	p.t.Helper()
	a := p.do("POST", "/chat/api/signin", map[string]any{"token": serveToken}, nil)
	cs := (&http.Response{Header: a.header}).Cookies()
	if a.status != 200 || len(cs) != 1 {
		p.t.Fatalf("sign-in: %d %s", a.status, a.body)
	}
	p.cookie = cs[0]
	return p
}

func (p *chatPage) must(path string, body any) map[string]any {
	p.t.Helper()
	a := p.do("POST", "/chat/api/"+path, body, nil)
	if a.status != 200 {
		p.t.Fatalf("POST %s: %d %s", path, a.status, a.body)
	}
	return a.object(p.t)
}

func (p *chatPage) start(kind, name, text string) string {
	p.t.Helper()
	return p.must("chats", map[string]any{"kind": kind, "name": name, "text": text})["id"].(string)
}

type sse struct{ event, id, data string }

// follow opens the event stream and hands every event to see until it returns true.
func (p *chatPage) follow(query, lastID string, see func(sse) bool) {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", p.url+"/chat/api/events"+query, nil)
	req.AddCookie(p.cookie)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		p.t.Fatalf("events: %d", resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(nil, 10<<20)
	var ev sse
	for sc.Scan() {
		l := sc.Text()
		switch {
		case strings.HasPrefix(l, "event: "):
			ev.event = l[7:]
		case strings.HasPrefix(l, "id: "):
			ev.id = l[4:]
		case strings.HasPrefix(l, "data: "):
			ev.data = l[6:]
		case l == "" && ev.event != "":
			if see(ev) {
				return
			}
			ev = sse{}
		}
	}
	p.t.Fatalf("the event stream ended before what was waited for: %v", sc.Err())
}

// until follows a conversation until its last turn is in a state, and returns the last view.
func (p *chatPage) until(id, state string) chatView {
	p.t.Helper()
	var v chatView
	p.follow("?chat="+id, "", func(ev sse) bool {
		if ev.event != "chat" {
			return false
		}
		old := v.Turns
		v = chatView{}
		if err := json.Unmarshal([]byte(ev.data), &v); err != nil {
			p.t.Fatal(err)
		}
		if !v.All { // only what changed: put it into what is there, as the page does
			for _, t := range v.Turns {
				if n := len(old); n > 0 && old[n-1].ID == t.ID {
					old = old[:n-1]
				}
				old = append(old, t)
			}
			v.Turns = old
		}
		if n := len(v.Turns); n > 0 {
			if s := v.Turns[n-1].State; s == state {
				return true
			} else if s != turnWorking {
				p.t.Fatalf("the turn is %s, want %s: %s", s, state, ev.data)
			}
		}
		return false
	})
	return v
}

func (v chatView) end() turnView { return v.Turns[len(v.Turns)-1] }

func (l legView) html() string {
	s := ""
	for _, b := range l.Body {
		s += b.HTML + b.Code
	}
	return s
}

// ---- sign-in, Host and Origin

func TestChat_WithoutTheFlagThereIsNoPage(t *testing.T) {
	e := newEnv(t)
	s := e.serve()
	for _, path := range []string{"/chat", "/chat/", "/chat/api/state", "/chat/app.js"} {
		if a := s.send("GET", path, nil, ""); a.status != 401 {
			t.Errorf("GET %s: %d", path, a.status)
		}
		if a := s.get(path); a.status != 404 {
			t.Errorf("GET %s with the token: %d", path, a.status)
		}
	}
}

func TestChat_OnlyThePageItselfIsPublic(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("SECRET ANSWER"))
	p := e.chat().signIn()
	id := p.start("profile", "m", "hello")
	p.until(id, turnDone)
	p.cookie = nil
	for _, path := range []string{"/chat/", "/chat/app.js", "/chat/app.css", "/chat/sw.js", "/chat/manifest.webmanifest", "/chat/icon-192.png"} {
		a := p.do("GET", path, nil, nil)
		if a.status != 200 || strings.Contains(string(a.body), serveToken) || strings.Contains(string(a.body), e.work) {
			t.Errorf("GET %s: %d", path, a.status)
		}
		csp := a.header.Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "unsafe") || a.header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("GET %s: headers %v", path, a.header)
		}
	}
	for _, c := range [][2]string{{"GET", "state"}, {"GET", "events?chat=" + id}, {"GET", "chats/" + id + "/files/img-1.png"}, {"POST", "chats"}, {"POST", "signout"},
		{"POST", "chats/" + id + "/send"}, {"POST", "chats/" + id + "/stop"}, {"POST", "chats/" + id + "/answer"}, {"POST", "chats/" + id + "/undo"}, {"POST", "chats/" + id + "/rename"}, {"POST", "chats/" + id + "/branch"}, {"POST", "chats/" + id + "/delete"}} {
		for _, ck := range []*http.Cookie{nil, {Name: "askx_chat", Value: "x"}, {Name: "askx_chat", Value: serveToken}} {
			a := p.do(c[0], "/chat/api/"+c[1], map[string]any{}, func(r *http.Request) {
				r.Header.Set("Authorization", "Bearer "+serveToken) // the page has a sign-in of its own
				if ck != nil {
					r.AddCookie(&http.Cookie{Name: cookieName(r), Value: ck.Value})
				}
			})
			if a.status != 401 || strings.Contains(string(a.body), "SECRET") {
				t.Errorf("%s %s without a sign-in: %d %s", c[0], c[1], a.status, a.body)
			}
		}
	}
	for _, path := range []string{"/v1/agents", "/mcp"} { // a sign-in to the page opens nothing else
		p.signIn()
		if a := p.do("POST", path, map[string]any{}, nil); a.status != 401 {
			t.Errorf("%s with the cookie: %d", path, a.status)
		}
	}
}

func TestChat_SignIn(t *testing.T) {
	e := newEnv(t)
	p := e.chat()
	for _, tok := range []string{"", "wrong", serveToken[:10], serveToken + "x"} {
		if a := p.do("POST", "/chat/api/signin", map[string]any{"token": tok}, nil); a.status != 401 || a.header.Get("Set-Cookie") != "" {
			t.Errorf("token %q: %d %v", tok, a.status, a.header)
		}
	}
	p.signIn()
	ck := p.cookie
	if !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode || ck.Path != "/chat/api/" || ck.Secure || strings.Contains(ck.Value, serveToken) || len(ck.Value) < 40 {
		t.Errorf("cookie %+v", ck)
	}
	if a := p.do("GET", "/chat/api/state", nil, nil); a.status != 200 || a.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v", a.status, a.header)
	}
	filepath.Walk(e.home, func(f string, st os.FileInfo, err error) error { // neither is written down
		if err == nil && st.Mode().IsRegular() {
			if b, _ := os.ReadFile(f); bytes.Contains(b, []byte(serveToken)) || bytes.Contains(b, []byte(ck.Value)) {
				t.Errorf("%s holds the token or the sign-in", f)
			}
		}
		return nil
	})
	p.must("signout", map[string]any{})
	if a := p.do("GET", "/chat/api/state", nil, nil); a.status != 401 {
		t.Errorf("after signing out the old cookie still works: %d", a.status)
	}
	p.signIn()
	p.cookie.Value = newChatJWT(p.c.jwtKey, time.Now().Add(-time.Hour), time.Hour-time.Second)
	if a := p.do("GET", "/chat/api/state", nil, nil); a.status != 401 {
		t.Errorf("an expired sign-in still works: %d", a.status)
	}
}

func TestChat_SigningOutEndsAnOpenEventStream(t *testing.T) {
	p := newEnv(t).chat().signIn()
	req, _ := http.NewRequest("GET", p.url+"/chat/api/events", nil)
	req.AddCookie(p.cookie)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	ended := make(chan struct{})
	go func() { io.Copy(io.Discard, resp.Body); close(ended) }()
	time.Sleep(50 * time.Millisecond)
	p.must("signout", map[string]any{})
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream is still open")
	}
}

func TestChat_AnotherSiteCannotUseIt(t *testing.T) {
	e := newEnv(t)
	m := e.mock("m", testkit.OpenAI, say("ok"))
	p := e.chat("https://mac.tail.example").signIn()
	body := map[string]any{"kind": "profile", "name": "m", "text": "hi"}
	own := func(host, origin string) func(*http.Request) {
		return func(r *http.Request) {
			r.Host = host
			r.Header.Del("Origin")
			if origin != "" {
				r.Header.Set("Origin", origin)
			}
			r.AddCookie(&http.Cookie{Name: cookieName(r), Value: p.cookie.Value})
		}
	}
	at := strings.TrimPrefix(p.url, "http://")
	port := at[strings.LastIndex(at, ":"):]
	for name, tw := range map[string]func(*http.Request){
		"no Origin":                  own(at, ""),
		"null Origin":                own(at, "null"),
		"another site":               own(at, "https://evil.example"),
		"another port here":          own(at, "http://127.0.0.1:1"),
		"https of this address":      own(at, "https://"+at),
		"a prefix":                   own(at, p.url+".evil.example"),
		"DNS rebinding":              own("evil.example"+port, "http://evil.example"+port),
		"rebinding, no port":         own("evil.example", "http://evil.example"),
		"a loopback-looking name":    own("127.0.0.1.evil.example"+port, "http://127.0.0.1.evil.example"+port),
		"localhost as a prefix":      own("localhost.evil.example", "http://localhost.evil.example"),
		"the other allowed origin":   own(at, "https://mac.tail.example"),
		"http of the allowed origin": own("mac.tail.example", "http://mac.tail.example"),
		"Sec-Fetch-Site":             func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") },
	} {
		if a := p.do("POST", "/chat/api/chats", body, tw); a.status != 403 {
			t.Errorf("%s: %d %s", name, a.status, a.body)
		}
		if a := p.do("POST", "/chat/api/signin", map[string]any{"token": serveToken}, tw); a.status != 403 || a.header.Get("Set-Cookie") != "" {
			t.Errorf("sign-in, %s: %d", name, a.status)
		}
	}
	for _, ct := range []string{"", "text/plain", "application/x-www-form-urlencoded", "multipart/form-data"} { // what a form can send
		if a := p.do("POST", "/chat/api/chats", body, func(r *http.Request) { r.Header.Set("Content-Type", ct) }); a.status != 415 {
			t.Errorf("content type %q: %d", ct, a.status)
		}
	}
	for _, path := range []string{"/chat/", "/chat/api/state", "/chat/api/events"} {
		if a := p.do("GET", path, nil, func(r *http.Request) { r.Host = "evil.example" }); a.status != 403 {
			t.Errorf("GET %s for another name: %d", path, a.status)
		}
	}
	if a := p.do("GET", "/chat/api/state", nil, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }); a.status != 403 {
		t.Errorf("a cross-site read: %d", a.status)
	}
	if m.Hits() != 0 {
		t.Fatalf("%d models were called", m.Hits())
	}
	for _, tw := range []func(*http.Request){own(at, p.url), own("localhost"+port, "http://localhost"+port), own("[::1]"+port, "http://[::1]"+port), own("mac.tail.example", "https://mac.tail.example"), own("Mac.Tail.Example", "https://mac.tail.example")} {
		if a := p.do("POST", "/chat/api/chats", body, tw); a.status != 200 {
			t.Errorf("an allowed address: %d %s", a.status, a.body)
		}
	}
	a := p.do("POST", "/chat/api/signin", map[string]any{"token": serveToken}, own("mac.tail.example", "https://mac.tail.example"))
	if !strings.Contains(a.header.Get("Set-Cookie"), "Secure") {
		t.Errorf("over https the cookie must be Secure: %v", a.header)
	}
}

// The page is off for everyone until a person turns it on in their askx.yaml.
func TestChat_IsOffUntilTheConfigTurnsItOn(t *testing.T) {
	needsShell(t)
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	e.vars[defaultTokenEnv] = serveToken
	refused := func(when string) {
		t.Helper()
		if o := e.run("", "serve", "--chat", "--addr", "127.0.0.1:0"); o.code != ExitConfig || !strings.Contains(o.stderr+o.stdout, "askx config set chat.enabled true") {
			t.Errorf("%s: exit %d %s", when, o.code, o.stderr)
		}
	}
	page := func(s *runningServe) int {
		t.Helper()
		res, err := http.Get(s.url + "/chat/")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if o := e.run("", "config", "get", "chat.enabled"); strings.TrimSpace(o.stdout) != "false" {
		t.Errorf("the default: %q %s", o.stdout, o.stderr)
	}
	refused("no setting")
	if o := e.run("", "config", "set", "chat.enabled", "false"); o.code != ExitOK {
		t.Fatal(o.stderr)
	}
	refused("turned off")
	if o := e.run("", "config", "set", "chat.enabled", "true"); o.code != ExitOK {
		t.Fatal(o.stderr)
	}
	s := e.startServe("--addr", "127.0.0.1:0")
	if c := page(s); c == 200 {
		t.Error("the setting alone serves the page")
	}
	s.stop()
	s = e.startServe("--chat", "--addr", "127.0.0.1:0")
	if c := page(s); c != 200 {
		t.Errorf("turned on: %d", c)
	}
	s.stop()
}

func TestChat_FlagsThatWouldExposeItAreRefused(t *testing.T) {
	e := newEnv(t)
	e.write()
	for _, args := range [][]string{
		{"--origin", "https://a.example"}, {"--sign-in"}, {"--chat", "--origin", "http://192.168.1.4:7711"},
		{"--chat", "--origin", "a.example"}, {"--chat", "--origin", "https://a.example/chat"}, {"--chat", "--origin", "https://u:p@a.example"}, {"--chat", "--origin", "*"},
	} {
		if o := e.run("", append([]string{"serve"}, args...)...); o.code != ExitUsage {
			t.Errorf("%v: exit %d %s", args, o.code, o.stderr)
		}
	}
	for _, args := range [][]string{{"--addr", "0.0.0.0:0"}, {"--addr", ":0"}, {"--sign-in"}, {"--origin", "https://a.example"}} { // others can come, so there has to be a token
		if o := e.run("", append([]string{"serve", "--chat"}, args...)...); o.code != ExitConfig || !strings.Contains(o.stdout, "bearer token") {
			t.Errorf("no token, %v: exit %d %s", args, o.code, o.stdout)
		}
	}
	e.vars[defaultTokenEnv] = "short"
	if o := e.run("", "serve", "--chat", "--addr", "127.0.0.1:0"); o.code != ExitConfig || !strings.Contains(o.stderr+o.stdout, "20 characters") {
		t.Errorf("a short token: exit %d %s", o.code, o.stderr)
	}
	for in, want := range map[string]string{"https://A.Example/": "https://a.example", "https://a.example:443": "https://a.example", "http://localhost:8080": "http://localhost:8080"} {
		if got, err := parseOrigin(in); got != want {
			t.Errorf("%s: %s %v", in, got, err)
		}
	}
}

// ---- conversations

func TestChat_AConversationIsRememberedAndCanBeReopened(t *testing.T) {
	e := newEnv(t)
	m := e.mock("m", testkit.OpenAI, say("FIRST"), say("SECOND"), say("THIRD"))
	p := e.chat().signIn()
	id := p.start("profile", "m", "a question\nwith two lines")
	v := p.until(id, turnDone)
	if tv := v.end(); !strings.Contains(tv.Legs[0].html(), "FIRST") || tv.Tokens != 15 || tv.Forgotten || v.Title != "a question with two lines" {
		t.Fatalf("%+v", v)
	}
	p.must("chats/"+id+"/send", map[string]any{"text": "and then?"})
	if v = p.until(id, turnDone); len(v.Turns) != 2 || v.Tokens != 30 {
		t.Fatalf("%+v", v)
	}
	if b := bodyOf(m.Last()); !strings.Contains(b, "FIRST") {
		t.Errorf("the second message must carry the first answer: %s", b)
	}
	p.must("chats/"+id+"/rename", map[string]any{"title": " New  title "})
	st, err := os.Stat(filepath.Join(chatDir(e.home, id), "chat.json"))
	if err != nil || st.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Fatalf("%v %v", st, err)
	}
	p.stop() // another server, later
	p = e.chat().signIn()
	if v = p.until(id, turnDone); v.Title != "New title" || len(v.Turns) != 2 || !v.All {
		t.Fatalf("after a restart: %+v", v)
	}
	p.must("chats/"+id+"/undo", map[string]any{})
	if v = p.until(id, turnDone); len(v.Turns) != 1 {
		t.Fatalf("undo: %+v", v)
	}
	p.must("chats/"+id+"/send", map[string]any{"text": "again"})
	p.until(id, turnDone)
	if b := bodyOf(m.Last()); !strings.Contains(b, "FIRST") || strings.Contains(b, "SECOND") || strings.Contains(b, "and then?") {
		t.Errorf("what was undone must be gone from the memory: %s", b)
	}
}

func TestChat_AFailedTurnIsKeptAndNotRemembered(t *testing.T) {
	e := newEnv(t)
	m := e.mock("m", testkit.OpenAI, say("ONE"), testkit.Turn{Status: 400, Error: "broken"}, say("TWO"))
	p := e.chat().signIn()
	id := p.start("profile", "m", "first")
	p.until(id, turnDone)
	p.must("chats/"+id+"/send", map[string]any{"text": "BAD-ONE"})
	if tv := p.until(id, turnFailed).end(); !tv.Forgotten || !strings.Contains(tv.Error, "broken") {
		t.Fatalf("%+v", tv)
	}
	p.must("chats/"+id+"/send", map[string]any{"text": "third"})
	if v := p.until(id, turnDone); len(v.Turns) != 3 {
		t.Fatalf("%+v", v)
	}
	if b := bodyOf(m.Last()); strings.Contains(b, "BAD-ONE") || !strings.Contains(b, "ONE") {
		t.Errorf("memory: %s", b)
	}
	p.must("chats/"+id+"/undo", map[string]any{})
	p.must("chats/"+id+"/undo", map[string]any{}) // the failed one: nothing of it to take from the memory
	p.must("chats/"+id+"/send", map[string]any{"text": "fourth"})
	p.until(id, turnDone)
	if b := bodyOf(m.Last()); !strings.Contains(b, "first") || strings.Contains(b, "third") {
		t.Errorf("memory after two undos: %s", b)
	}
}

func TestChat_StepsAndTheTextAroundThem(t *testing.T) {
	e := newEnv(t)
	e.writeFile("a.txt", "AAA")
	turn := call("read", map[string]any{"path": "a.txt"})
	turn.Text = "I will look at it."
	e.mock("m", testkit.OpenAI, turn, say("It says AAA."))
	p := e.chat().signIn()
	l := p.until(p.start("profile", "m", "read it"), turnDone).end().Legs[0]
	if len(l.Steps) != 2 || l.Steps[0].Name != "" || l.Steps[0].Detail != "I will look at it." || l.Steps[1].Name != "Read" || l.Steps[1].Detail != "a.txt" || l.Steps[1].State != "ok" {
		t.Errorf("steps %+v", l.Steps)
	}
	if h := l.html(); h != "<p>It says AAA.</p>\n" {
		t.Errorf("answer %q", h)
	}
}

func TestChat_AFallbackLeavesNoTextOfTheProfileThatFailed(t *testing.T) {
	e := newEnv(t)
	e.writeFile("a.txt", "AAA")
	turn := call("read", map[string]any{"path": "a.txt"})
	turn.Text = "HALF"
	e.mock("b", testkit.OpenAI, say("WHOLE"))
	e.mockOpts("a", testkit.OpenAI, "fallback: [b]", turn, testkit.Turn{Status: 500, Error: "gone"})
	p := e.chat().signIn()
	if h := p.until(p.start("profile", "a", "q"), turnDone).end().Legs[0].html(); h != "<p>WHOLE</p>\n" {
		t.Errorf("answer %q", h)
	}
}

func TestChat_ACodingCLIAnswersInOnePiece(t *testing.T) {
	e := newEnv(t)
	e.cliProfile("tool", testkit.CLIScript{Runs: []testkit.CLIReply{{Stdout: reply("FROM THE CLI") + "\n"}}})
	p := e.chat().signIn()
	if h := p.until(p.start("profile", "tool", "q"), turnDone).end().Legs[0].html(); !strings.Contains(h, "FROM THE CLI") {
		t.Errorf("answer %q", h)
	}
	e.profile("cl", "{does: text, provider: claude-cli}")
	e.profile("ac", "{does: text, provider: opencode-acp}")
	st := string(p.do("GET", "/chat/api/state", nil, nil).body)
	for _, want := range []string{"Follows its own settings. Answer arrives in one piece", "Refuses to leave the folder. Answer arrives in one piece", "\"label\":\"Runs without asking\",\"warn\":true"} {
		if !strings.Contains(st, want) {
			t.Errorf("no %s in %s", want, st)
		}
	}
}

func TestChat_TheLabelIsThatOfTheLoosestProfileThatMayAnswer(t *testing.T) {
	e := newEnv(t)
	e.set("approve: ask")
	e.mock("api", testkit.OpenAI, say("x"))
	e.profile("cl", "{does: text, provider: claude-cli}")
	e.profile("cx", "{does: text, provider: codex-cli}")
	e.profile("ac", "{does: text, provider: opencode-acp}")
	e.mockOpts("falls", testkit.OpenAI, "fallback: [ac]", say("x"))
	e.globalAgent("panel", "---\ndoes: text\ndescription: d\nprofile: api\nask: [api, ac]\n---\n")
	s := newServer(e.home, func(k string) string { return e.vars[k] }, serveToken, nil, nil)
	for _, c := range []struct {
		kind, name, want string
		warn             bool
	}{
		{"profile", "api", "Asks first outside the folder", false}, {"profile", "cl", "Asks first outside the folder", false},
		{"profile", "cx", "Follows its own settings", true}, {"profile", "ac", "Runs without asking", true},
		{"profile", "falls", "Runs without asking", true}, {"agent", "panel", "Runs without asking", true},
	} {
		got, err := s.chatTargetFor(c.kind, c.name)
		if err != nil || !strings.Contains(got.label, c.want) || got.warn != c.warn {
			t.Errorf("%s: %+v %v", c.name, got, err)
		}
	}
}

// The profiles that keep a process between messages, and the one-shot CLI: the same conversation on each.
func TestChat_ACLIOrACPConversationKeepsItsMemory(t *testing.T) {
	needProcesses(t)
	for kind, add := range map[string]func(*env, string){
		"acp": func(e *env, log string) {
			e.acpProfile("m", testkit.ACPScript{Log: log, Turns: acpTurns("ANSWER")})
		},
		"warm cli": func(e *env, log string) {
			e.streamCLIProfile("m", testkit.StreamCLIScript{Log: log, Replies: []string{reply("ANSWER")}})
		},
		"cli": func(e *env, log string) {
			e.cliProfile("m", testkit.CLIScript{Log: log, Runs: []testkit.CLIReply{{Stdout: reply("ANSWER") + "\n"}}})
		},
	} {
		t.Run(kind, func(t *testing.T) {
			e := newEnv(t)
			log := filepath.Join(t.TempDir(), "log.ndjson")
			add(e, log)
			last := func() string {
				ls := testkit.ReadLog(t, log)
				for i := len(ls) - 1; i >= 0; i-- {
					b, _ := json.Marshal(ls[i])
					if strings.Contains(string(b), "Q-") {
						return string(b)
					}
				}
				return ""
			}
			p := e.chat().signIn()
			id := p.start("profile", "m", "Q-ONE")
			p.until(id, turnDone)
			p.must("chats/"+id+"/send", map[string]any{"text": "Q-TWO"})
			p.until(id, turnDone)
			p.must("chats/"+id+"/undo", map[string]any{})
			p.must("chats/"+id+"/send", map[string]any{"text": "Q-THREE"})
			p.until(id, turnDone)
			if b := last(); !strings.Contains(b, "Q-ONE") || strings.Contains(b, "Q-TWO") || !strings.Contains(b, "Q-THREE") {
				t.Errorf("after an undo: %s", b)
			}
			p.stop()
			p = e.chat().signIn()
			p.must("chats/"+id+"/send", map[string]any{"text": "Q-FOUR"})
			p.until(id, turnDone)
			if b := last(); !strings.Contains(b, "Q-ONE") || !strings.Contains(b, "Q-THREE") || !strings.Contains(b, "Q-FOUR") {
				t.Errorf("after a restart: %s", b)
			}
		})
	}
}

func TestChat_StoppingAnACPRunLeavesAConversationThatWorks(t *testing.T) {
	needProcesses(t)
	e := newEnv(t)
	e.acpProfile("m", testkit.ACPScript{Turns: []testkit.ACPReply{{Chunks: []string{reply("SLOW")}, Hang: true}}})
	p := e.chat().signIn()
	id := p.start("profile", "m", "q")
	time.Sleep(300 * time.Millisecond)
	p.must("chats/"+id+"/stop", map[string]any{})
	p.until(id, turnStopped)
	e.acpProfile("m", testkit.ACPScript{Turns: acpTurns("QUICK")})
	p.must("chats/"+id+"/send", map[string]any{"text": "again"})
	if h := p.until(id, turnDone).end().Legs[0].html(); !strings.Contains(h, "QUICK") {
		t.Errorf("answer %q", h)
	}
}

func TestChat_AToolCallOfACLIIsAskedAbout(t *testing.T) {
	e := newEnv(t)
	e.set("approve: ask")
	out := e.outside("o.txt", "before")
	args, _ := json.Marshal(edit(out, "before", "after"))
	e.cliProfile("m", testkit.CLIScript{Log: filepath.Join(t.TempDir(), "log"), Runs: []testkit.CLIReply{{Stdout: toolReply("edit", string(args)) + "\n"}, {Stdout: reply("CHANGED") + "\n"}}})
	p := e.chat().signIn()
	id := p.start("profile", "m", "q")
	tv := p.until(id, turnWaiting).end()
	if tv.Ask == nil || e.readFileAt(out) != "before" {
		t.Fatalf("%+v", tv)
	}
	p.must("chats/"+id+"/answer", map[string]any{"request": tv.Ask.ID, "approve": true})
	if tv = p.until(id, turnDone).end(); e.readFileAt(out) != "after" || !strings.Contains(tv.Legs[1].html(), "CHANGED") {
		t.Errorf("%+v", tv)
	}
}

func TestChat_ARunIsAuditedAndHeldToItsBudget(t *testing.T) {
	e := newEnv(t)
	e.set("budget: {tokens: 10}")
	e.mock("m", testkit.OpenAI, say("x"))
	p := e.chat().signIn()
	p.until(p.start("profile", "m", "q"), turnLimit)
	n := 0
	filepath.Walk(filepath.Join(e.home, "audit"), func(f string, st os.FileInfo, err error) error {
		if err == nil && st.Mode().IsRegular() {
			b, _ := os.ReadFile(f)
			n += bytes.Count(b, []byte("\n"))
		}
		return nil
	})
	if n != 1 {
		t.Errorf("%d audit records", n)
	}
}

func TestChat_ACouncilShowsItsTurnsAndHasNoMemory(t *testing.T) {
	e := newEnv(t)
	e.mock("one", testkit.OpenAI, say("ONE-A"), say("ONE-B"))
	e.mock("two", testkit.OpenAI, say("TWO-A"), say("TWO-B"))
	j := e.mock("judge", testkit.OpenAI, say("SETTLED"))
	e.useDefault("text", "judge")
	e.globalAgent("panel", "---\ndoes: text\ndescription: d\nask: [one, two]\nrounds: 2\n---\n")
	p := e.chat().signIn()
	id := p.start("agent", "panel", "q")
	tv := p.until(id, turnDone).end()
	if len(tv.Council) != 2 || len(tv.Council[1].Turns) != 2 || !strings.Contains(tv.Council[1].Turns[1][0].HTML, "TWO-B") || !strings.Contains(tv.Legs[0].html(), "SETTLED") || !tv.Forgotten {
		t.Fatalf("%+v", tv)
	}
	p.must("chats/"+id+"/send", map[string]any{"text": "second"})
	p.until(id, turnDone)
	if strings.Contains(bodyOf(j.Last()), "SETTLED") {
		t.Error("a council has no memory")
	}
	if st := string(p.do("GET", "/chat/api/state", nil, nil).body); !strings.Contains(st, "Each message stands alone") {
		t.Errorf("state %s", st)
	}
}

func TestChat_WhatAnAnswerSaysCannotRunInThePage(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("<script>alert(1)</script>\n\n<img src=x onerror=alert(1)> ![t](https://evil.example/t.png) [x](javascript:alert(1)) [ok](https://ok.example)\n\n```html\n<script>2</script>\n```"))
	p := e.chat().signIn()
	b := p.until(p.start("profile", "m", "<b>q</b>"), turnDone).end().Legs[0].Body
	h := ""
	for _, s := range b {
		h += s.HTML
	}
	for _, bad := range []string{"<script", "<img", "javascript:", "evil.example"} {
		if strings.Contains(h, bad) {
			t.Errorf("%s in %s", bad, h)
		}
	}
	if !strings.Contains(h, `<a href="https://ok.example"`) || b[len(b)-1].Code != "<script>2</script>" {
		t.Errorf("%+v", b)
	}
	js, _ := chatWeb.ReadFile("chatweb/app.js")
	if !strings.Contains(string(js), "k.flat(Infinity)") { // or an approval shows [object HTMLElement] for what it is about
		t.Error("el() must take children nested at any depth")
	}
	if n := strings.Count(string(js), "innerHTML"); n != 1 { // the one place that takes HTML takes what Go rendered
		t.Errorf("app.js has %d uses of innerHTML", n)
	}
	if js, _ = chatWeb.ReadFile("chatweb/schedule.js"); len(js) == 0 || strings.Contains(string(js), "innerHTML") {
		t.Error("schedule.js takes HTML")
	}
}

func TestChat_ADeletedConversationIsGone(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	t.Chdir(dir)
	os.WriteFile("mine.txt", []byte("x"), 0o644)
	hold := make(chan struct{})
	n := 0
	e.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn {
		if n++; n == 3 {
			<-hold
		}
		return say("ok")
	})
	p := e.chat().signIn()
	id, other := p.start("profile", "m", "one zebra"), ""
	p.until(id, turnDone)
	p.must("chats/"+id+"/send", map[string]any{"text": "undone zebra"})
	p.until(id, turnDone)
	p.must("chats/"+id+"/undo", map[string]any{}) // undo keeps a backup of the session
	if ents, _ := os.ReadDir(backupDir(e.home, "chat-"+id)); len(ents) == 0 {
		t.Fatal("undo made no backup: this test checks nothing")
	}
	p.must("chats/"+id+"/send", map[string]any{"text": "two zebra"})
	if a := p.do("POST", "/chat/api/chats/"+id+"/delete", map[string]any{}, nil); a.status != 409 {
		t.Errorf("while it works: %d", a.status)
	}
	close(hold)
	p.until(id, turnDone)
	other = p.start("profile", "m", "keep")
	p.until(other, turnDone)
	v := p.c.conv(id)
	p.must("chats/"+id+"/delete", map[string]any{})
	if a := p.do("POST", "/chat/api/chats/"+id+"/delete", map[string]any{}, nil); a.status != 404 {
		t.Errorf("twice: %d", a.status)
	}
	if err := p.c.rename(v, "back"); err == nil { // a request that had found it before
		t.Error("it was renamed after it was deleted")
	}
	if err := p.c.send(v, "back", false, nil); err == nil {
		t.Error("it took a message after it was deleted")
	}
	filepath.WalkDir(e.home, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			t.Error(err)
			return nil
		}
		if strings.Contains(d.Name(), id) {
			t.Errorf("left: %s", path)
		}
		if b, _ := os.ReadFile(path); bytes.Contains(b, []byte("zebra")) {
			t.Errorf("its words are still in %s", path)
		}
		return nil
	})
	if rows := p.c.rows(); len(rows) != 1 || rows[0].ID != other || sessionTurns(e.home, "chat-"+other) == 0 {
		t.Errorf("the other one: %+v", rows)
	}
	if _, err := os.Stat("mine.txt"); err != nil {
		t.Error("a file of the folder went with it")
	}
}

// One whose first message failed has no session, and neither has one that makes images.
func TestChat_AConversationWithoutASessionIsDeleted(t *testing.T) {
	e := newEnv(t)
	e.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn { return say("ok") })
	e.useDefault("text", "m")
	p := e.chat().signIn()
	id := p.start("profile", "m", "hi")
	p.until(id, turnDone)
	st, err := openStore(e.home)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Delete("chat-" + id); err != nil {
		t.Fatal(err)
	}
	p.must("chats/"+id+"/delete", map[string]any{})
	if rows := p.c.rows(); len(rows) != 0 {
		t.Errorf("%+v", rows)
	}
}

func TestChat_ABranchGoesOnFromAMessageAndLeavesTheOriginal(t *testing.T) {
	e := newEnv(t)
	m := e.mock("m", testkit.OpenAI, say("A-ONE"), say("A-TWO"), say("A-THREE"))
	p := e.chat().signIn()
	id := p.start("profile", "m", "Q-ONE")
	p.until(id, turnDone)
	p.must("chats/"+id+"/send", map[string]any{"text": "Q-TWO"})
	p.until(id, turnDone)

	b := p.must("chats/"+id+"/branch", map[string]any{"turn": 1})["id"].(string)
	v := p.until(b, turnDone)
	if len(v.Turns) != 1 || v.Tokens != 0 || v.Title != "Branch: Q-ONE" || v.Agent != "m" || v.Turns[0].Legs[0].Text != "A-ONE" {
		t.Fatalf("%+v", v)
	}
	p.must("chats/"+b+"/send", map[string]any{"text": "Q-THREE"})
	p.until(b, turnDone)
	if s := bodyOf(m.Last()); !strings.Contains(s, "A-ONE") || strings.Contains(s, "Q-TWO") || !strings.Contains(s, "Q-THREE") {
		t.Errorf("the branch remembers: %s", s)
	}
	if v = p.until(id, turnDone); len(v.Turns) != 2 || sessionTurns(e.home, "chat-"+id) != 2 {
		t.Errorf("the original changed: %+v", v)
	}

	p.stop()
	p = e.chat().signIn()
	if v = p.until(b, turnDone); len(v.Turns) != 2 {
		t.Errorf("after a restart: %+v", v)
	}
	p.must("chats/"+b+"/undo", map[string]any{})
	p.must("chats/"+b+"/undo", map[string]any{}) // a copied one can be undone too
	if n := sessionTurns(e.home, "chat-"+b); n != 0 {
		t.Errorf("%d turns are still remembered", n)
	}
}

func TestChat_WhatCannotBeBranched(t *testing.T) {
	e := newEnv(t)
	release := e.gated("slow")
	e.mock("m", testkit.OpenAI, say("x"))
	e.globalAgent("panel", "---\ndoes: text\ndescription: d\nprofile: m\nask: [m, slow]\n---\n")
	p := e.chat().signIn()
	id := p.start("profile", "slow", "q")
	try := func(body map[string]any) {
		t.Helper()
		if a := p.do("POST", "/chat/api/chats/"+id+"/branch", body, nil); a.status != 409 {
			t.Errorf("%v: %d %s", body, a.status, a.body)
		}
	}
	p.seeText(id, "FIRST HALF")
	try(map[string]any{}) // it is still working
	release()
	p.until(id, turnDone)
	try(map[string]any{"turn": 9})
	p.c.mu.Lock()
	n := len(p.c.convs)
	p.c.mu.Unlock()
	if dirs, _ := filepath.Glob(filepath.Join(e.home, "chats", "*", "chat.json")); n != 1 || len(dirs) != 1 {
		t.Errorf("%d conversations, %v", n, dirs)
	}
}

// ---- a run and the pages that follow it

// slowSay streams an answer in two halves with a wait between them that the test ends.
func (e *env) gated(name string) (release func()) {
	gate := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		half := func(s string) {
			io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":"`+s+`"}}]}`+"\n\n")
			w.(http.Flusher).Flush()
		}
		half("FIRST HALF ")
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
		half("SECOND HALF")
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`+"\n\ndata: [DONE]\n\n")
	}))
	e.t.Cleanup(ts.Close)
	e.profile(name, "{does: text, provider: openai, url: "+ts.URL+"/v1, model: slow}")
	closed := false
	release = func() {
		if !closed {
			closed = true
			close(gate)
		}
	}
	e.t.Cleanup(release)
	return release
}

// seeText follows a conversation until its answer holds some text, and returns the event's number.
func (p *chatPage) seeText(id, text string) string {
	p.t.Helper()
	n := ""
	p.follow("?chat="+id, "", func(ev sse) bool {
		n = ev.id
		return ev.event == "chat" && strings.Contains(ev.data, text)
	})
	return n
}

func TestChat_ARunOutlivesThePageAndCanBeRejoined(t *testing.T) {
	e := newEnv(t)
	release := e.gated("m")
	p := e.chat().signIn()
	id := p.start("profile", "m", "q")
	n := p.seeText(id, "FIRST HALF") // the answer arrives while it is written; then this page closes
	time.Sleep(100 * time.Millisecond)
	if a := p.do("POST", "/chat/api/chats/"+id+"/send", map[string]any{"text": "another"}, nil); a.status != 409 {
		t.Errorf("a second message while it works: %d", a.status)
	}
	release()
	for _, q := range []struct{ query, last string }{{"?chat=" + id + "&after=" + n, ""}, {"?chat=" + id, n}} { // a page that comes back, and a browser that reconnects
		got := false
		p.follow(q.query, q.last, func(ev sse) bool {
			if ev.event != "chat" {
				return false
			}
			var v chatView
			json.Unmarshal([]byte(ev.data), &v)
			if v.All {
				t.Error("a page that rejoins needs only what changed")
			}
			if len(v.Turns) == 0 { // nothing has changed yet
				return false
			}
			got = v.end().State == turnDone && strings.Contains(ev.data, "FIRST HALF SECOND HALF")
			return got
		})
	}
	p.must("chats/"+id+"/undo", map[string]any{}) // a page that saw a turn that is gone gets all of it
	p.follow("?chat="+id+"&after="+n, "", func(ev sse) bool {
		var v chatView
		json.Unmarshal([]byte(ev.data), &v)
		return ev.event == "chat" && v.All && len(v.Turns) == 0
	})
}

func TestChat_Stop(t *testing.T) {
	e := newEnv(t)
	e.gated("m")
	p := e.chat().signIn()
	id := p.start("profile", "m", "q")
	p.seeText(id, "FIRST HALF")
	p.must("chats/"+id+"/stop", map[string]any{})
	tv := p.until(id, turnStopped).end()
	if !strings.Contains(tv.Legs[0].html(), "FIRST HALF") || !tv.Forgotten || tv.Error != "" {
		t.Errorf("%+v", tv)
	}
	if a := p.do("POST", "/chat/api/chats/"+id+"/stop", map[string]any{}, nil); a.status != 409 {
		t.Errorf("a second stop: %d", a.status)
	}
	if n := sessionTurns(e.home, "chat-"+id); n != 0 {
		t.Errorf("the stopped turn is in the memory: %d", n)
	}
}

func TestChat_StoppingTheServerEndsRunsAndSaysSo(t *testing.T) {
	e := newEnv(t)
	e.gated("m")
	p := e.chat().signIn()
	id := p.start("profile", "m", "q")
	p.seeText(id, "FIRST HALF")
	start := time.Now()
	p.stop()
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("stopping took %v", d)
	}
	p = e.chat().signIn()
	if tv := p.until(id, turnInterrupted).end(); !strings.Contains(tv.Legs[0].html(), "FIRST HALF") {
		t.Errorf("%+v", tv)
	}
	p.stop()
	// a server that was killed leaves the run marked as working
	f := filepath.Join(chatDir(e.home, id), "chat.json")
	b, _ := os.ReadFile(f)
	os.WriteFile(f, bytes.Replace(b, []byte(`"state":"interrupted"`), []byte(`"state":"working"`), 1), 0o600)
	e.chat().signIn().until(id, turnInterrupted)
}

func TestChat_OneServerAtATime(t *testing.T) {
	e := newEnv(t)
	e.chat()
	if _, err := newChat(newServer(e.home, func(string) string { return "" }, serveToken, nil, nil), nil); err == nil || !strings.Contains(err.Error(), "another askx serve --chat") {
		t.Errorf("got %v", err)
	}
}

// ---- approval

func (e *env) askingChat(turns ...testkit.Turn) (p *chatPage, m *testkit.LLM, id, out string, tv turnView) {
	e.t.Helper()
	e.set("approve: ask")
	out = e.outside("o.txt", "before")
	m = e.mock("m", testkit.OpenAI, append([]testkit.Turn{call("edit", edit(out, "before", "after"))}, turns...)...)
	p = e.chat().signIn()
	id = p.start("profile", "m", "change it")
	tv = p.until(id, turnWaiting).end()
	if tv.Ask == nil || tv.Ask.Tool != "edit" || !strings.Contains(tv.Ask.Reason, "outside working directory") || tv.Ask.Expires == "" {
		e.t.Fatalf("%+v", tv)
	}
	if e.readFileAt(out) != "before" {
		e.t.Fatal("the file was changed before anyone approved")
	}
	return p, m, id, out, tv
}

func TestChat_ApproveRunsTheStepOnce(t *testing.T) {
	e := newEnv(t)
	p, m, id, out, tv := e.askingChat(testkit.Turn{Text: "CHANGED", Delay: 200 * time.Millisecond})
	for _, body := range []map[string]any{{"request": "nope", "approve": true}, {"request": tv.Ask.ID}} {
		if a := p.do("POST", "/chat/api/chats/"+id+"/answer", body, nil); a.status != 409 {
			t.Errorf("%v: %d", body, a.status)
		}
	}
	if a := p.do("POST", "/chat/api/chats/"+id+"/send", map[string]any{"text": "x"}, nil); a.status != 409 {
		t.Errorf("a message while it waits: %d", a.status)
	}
	codes := make(chan int, 8)
	for range 8 { // eight taps on Approve
		go func() {
			codes <- p.do("POST", "/chat/api/chats/"+id+"/answer", map[string]any{"request": tv.Ask.ID, "approve": true}, nil).status
		}()
	}
	oks := 0
	for range 8 {
		if <-codes == 200 {
			oks++
		}
	}
	if oks != 1 {
		t.Fatalf("%d answers were taken", oks)
	}
	tv = p.until(id, turnDone).end()
	if e.readFileAt(out) != "after" || m.Hits() != 2 {
		t.Errorf("file %q, %d calls", e.readFileAt(out), m.Hits())
	}
	if len(tv.Legs) != 2 || tv.Legs[0].Steps[0].State != "waiting" || !strings.HasPrefix(tv.Legs[1].Note, "You approved: edit ") || !strings.Contains(tv.Legs[1].html(), "CHANGED") || tv.Tokens != 30 || tv.Forgotten {
		t.Errorf("%+v", tv)
	}
}

func TestChat_DeclineTellsTheAgentWhy(t *testing.T) {
	e := newEnv(t)
	p, m, id, out, tv := e.askingChat(say("FINE"))
	p.stop() // the request outlives the server
	p = e.chat().signIn()
	if again := p.until(id, turnWaiting).end(); again.Ask == nil || again.Ask.ID != tv.Ask.ID {
		t.Fatalf("after a restart: %+v", again)
	}
	p.must("chats/"+id+"/answer", map[string]any{"request": tv.Ask.ID, "approve": false, "reason": "not that file"})
	tv = p.until(id, turnDone).end()
	if e.readFileAt(out) != "before" || !strings.Contains(bodyOf(m.Last()), "not that file") || !strings.Contains(tv.Legs[1].Note, "You declined: edit") {
		t.Errorf("%+v", tv)
	}
}

func TestChat_ARunThatFailsAfterAnApprovalCanBeAnsweredAgain(t *testing.T) {
	e := newEnv(t)
	p, _, id, out, tv := e.askingChat(testkit.Turn{Status: 400, Error: "broken"}, say("DONE"))
	p.must("chats/"+id+"/answer", map[string]any{"request": tv.Ask.ID, "approve": true})
	tv = p.until(id, turnWaiting).end()
	if tv.Ask == nil || !strings.Contains(tv.Error, "broken") || e.readFileAt(out) != "after" {
		t.Fatalf("%+v", tv)
	}
	os.WriteFile(out, []byte("before"), 0o600) // it would be changed again if the step ran twice
	p.must("chats/"+id+"/answer", map[string]any{"request": tv.Ask.ID, "approve": true})
	if p.until(id, turnDone); e.readFileAt(out) != "before" {
		t.Error("the step ran twice")
	}
}

func TestChat_UndoRemovesAWaitingRequest(t *testing.T) {
	e := newEnv(t)
	p, m, id, _, _ := e.askingChat(say("NEXT"))
	p.must("chats/"+id+"/undo", map[string]any{})
	p.must("chats/"+id+"/send", map[string]any{"text": "something else"})
	p.until(id, turnDone)
	if b := bodyOf(m.Last()); strings.Contains(b, "change it") {
		t.Errorf("memory: %s", b)
	}
}

func TestChat_ARequestAnsweredInATerminalIsNotOffered(t *testing.T) {
	e := newEnv(t)
	p, _, id, _, tv := e.askingChat(say("OK"), say("AFTER"))
	if o := e.run("", "session", "decline", "chat-"+id, tv.Ask.ID); o.code != ExitOK {
		t.Fatalf("%+v", o)
	}
	p.must("chats/"+id+"/answer", map[string]any{"request": tv.Ask.ID, "approve": true})
	if tv = p.until(id, turnFailed).end(); tv.Ask != nil {
		t.Errorf("%+v", tv)
	}
	p.must("chats/"+id+"/send", map[string]any{"text": "go on"})
	p.until(id, turnDone)
}

func TestChat_WhereAskIsNotSetARefusalSaysHowToBeAsked(t *testing.T) {
	e := newEnv(t)
	out := e.outside("o.txt", "before")
	e.mock("m", testkit.OpenAI, call("edit", edit(out, "before", "after")))
	p := e.chat().signIn()
	tv := p.until(p.start("profile", "m", "q"), turnDenied).end()
	if !tv.AskHint || !tv.Forgotten || tv.Legs[0].Steps[0].State != "denied" || e.readFileAt(out) != "before" {
		t.Errorf("%+v", tv)
	}
}

// ---- images

func TestChat_ImagesComeOnlyFromTheConversation(t *testing.T) {
	m := newMediaEnv(t)
	m.env.mock("m", testkit.OpenAI, call("generate_image", map[string]any{"prompt": "a cup"}), say("Here."))
	m.env.set("approve: bypass") // a paid tool runs without a question
	p := m.env.chat().signIn()
	id := p.start("profile", "m", "draw")
	tv := p.until(id, turnDone).end()
	if len(tv.Legs[0].Files) != 1 {
		t.Fatalf("%+v", tv)
	}
	p.must("chats/"+id+"/send", map[string]any{"text": "a tea tin", "image": true})
	tv = p.until(id, turnDone).end()
	if len(tv.Legs[0].Files) != 1 || tv.Legs[0].Files[0].Name != "file-2" || !tv.Priced || !tv.Forgotten {
		t.Fatalf("/image: %+v", tv)
	}
	base := "/chat/api/chats/" + id + "/files/"
	a := p.do("GET", base+"file-2", nil, nil)
	if a.status != 200 || a.header.Get("Content-Type") != "image/png" || a.header.Get("Cache-Control") != "no-store" {
		t.Errorf("%d %v", a.status, a.header)
	}
	for _, n := range []string{"chat.json", "img-9.png", "file-9", "..%2Fchat.json", "%2e%2e%2f%2e%2e%2faskx.yaml", "img-2.svg"} {
		if a := p.do("GET", base+n, nil, nil); a.status != 404 {
			t.Errorf("%s: %d", n, a.status)
		}
	}
	other := p.start("profile", "m", "x")
	if a := p.do("GET", "/chat/api/chats/"+other+"/files/file-2", nil, nil); a.status != 404 {
		t.Errorf("an image of another conversation: %d", a.status)
	}
	os.WriteFile(filepath.Join(chatDir(m.env.home, id), "file-2"), []byte("<svg xmlns='http://www.w3.org/2000/svg'><script>1</script></svg>"), 0o600)
	if a := p.do("GET", base+"file-2", nil, nil); a.status != 404 {
		t.Errorf("a file that is another kind than was recorded: %d %s", a.status, a.header.Get("Content-Type"))
	}
}

// ---- the page as an app

func TestChat_TheServiceWorkerKeepsOnlyTheFilesOfThePage(t *testing.T) {
	sh, err := chatShell()
	if err != nil {
		t.Fatal(err)
	}
	sw := string(sh["sw.js"].data)
	if strings.Contains(sw, "ASKX_SHELL_VERSION") || !strings.Contains(sw, "!FILES.includes(u.pathname)") || !strings.Contains(sw, "method !== 'GET'") {
		t.Errorf("%s", sw)
	}
	list := sw[strings.Index(sw, "FILES = [")+9:]
	for _, f := range strings.Split(list[:strings.Index(list, "]")], ", ") {
		f = strings.Trim(f, "'")
		if _, ok := sh[firstNonEmpty(strings.TrimPrefix(f, "/chat/"), "index.html")]; !ok || strings.Contains(f, "api") {
			t.Errorf("the service worker keeps %s", f)
		}
	}
	var man struct{ Icons []struct{ Src string } }
	if err := json.Unmarshal(sh["manifest.webmanifest"].data, &man); err != nil || len(man.Icons) != 3 {
		t.Fatalf("%v %+v", err, man)
	}
	for _, i := range man.Icons {
		if _, ok := sh[i.Src]; !ok {
			t.Errorf("no icon %s", i.Src)
		}
	}
	if strings.Contains(string(sh["index.html"].data), "<script>") || strings.Contains(string(sh["index.html"].data), "style=") {
		t.Error("the page has inline script or style, which its policy refuses")
	}
}

// Nobody approves a command they were not shown the end of.
func TestChat_ALongCommandIsShownWhole(t *testing.T) {
	e := newEnv(t)
	t.Chdir(t.TempDir())
	long := "echo " + strings.Repeat("a ", 3000) + "&& touch the-end"
	e.mockFunc("m", testkit.OpenAI, callThenSay(call("bash", map[string]any{"command": long}), say("ok")))
	e.useDefault("text", "m")
	e.globalAgent("ops", "---\ndoes: text\ndescription: d\ntools: standard\napprove: every\n---\nx\n")
	p := e.chat().signIn()
	id := p.start("agent", "ops", "go")
	ask := p.until(id, turnWaiting).end().Ask
	if s := ask.Args[0][1]; ask.Cut || s != long {
		t.Errorf("%v ...%s", ask.Cut, s[max(0, len(s)-80):])
	}
	p.must("chats/"+id+"/answer", map[string]any{"request": ask.ID, "approve": true})
	p.until(id, turnDone)
	if _, err := os.Stat("the-end"); err != nil {
		t.Error("the whole command did not run")
	}
}

func TestChat_ARequestTooLongToShowCannotBeApproved(t *testing.T) {
	e := newEnv(t)
	t.Chdir(t.TempDir())
	e.mockFunc("m", testkit.OpenAI, callThenSay(call("write", map[string]any{"path": "a.txt", "content": strings.Repeat("x", maxAskArg+1)}), say("ok")))
	e.useDefault("text", "m")
	e.globalAgent("ops", "---\ndoes: text\ndescription: d\ntools: standard\napprove: every\n---\nx\n")
	p := e.chat().signIn()
	id := p.start("agent", "ops", "go")
	ask := p.until(id, turnWaiting).end().Ask
	if !ask.Cut {
		t.Error("the page is not told that it does not have all of it")
	}
	if r := p.do("POST", "/chat/api/chats/"+id+"/answer", map[string]any{"request": ask.ID, "approve": true}, nil); r.status != 409 {
		t.Errorf("approved: %d %s", r.status, r.body)
	}
	p.must("chats/"+id+"/answer", map[string]any{"request": ask.ID, "approve": false})
	p.until(id, turnDone)
	if _, err := os.Stat("a.txt"); err == nil {
		t.Error("it was written")
	}
}

// What looks like a secret can hold a command or name one. It is hidden, and nobody approves it unseen.
func TestChat_AHiddenPartIsShownBeforeItIsApproved(t *testing.T) {
	for _, c := range []struct {
		name, tool, hidden string
		args               map[string]any
	}{
		{"after a semicolon", "bash", "touch", map[string]any{"command": "API_KEY=x;touch${IFS}pwned"}},
		{"in $( )", "bash", "touch", map[string]any{"command": "PASSWORD=$(touch${IFS}pwned) ls"}},
		{"in backticks", "bash", "touch", map[string]any{"command": "ls --token=`touch${IFS}pwned`"}},
		{"in double quotes", "bash", "touch", map[string]any{"command": "API_KEY=\"$(touch pwned)\" ls"}},
		{"after an empty value", "bash", "touch", map[string]any{"command": "API_KEY= touch pwned"}},
		{"on the next line", "bash", "./pwn", map[string]any{"command": "touch token:\n./pwn"}},
		{"in single quotes that do not count", "bash", "touch", map[string]any{"command": "echo \"PASSWORD='$(touch pwned)'\""}},
		{"in an address", "bash", "touch", map[string]any{"command": "echo http://u:$(touch${IFS}pwned)@h"}},
		{"the name of a program", "bash", "evil12345", map[string]any{"command": "sh ./sk-evil12345"}},
		{"a plain secret", "bash", "hunter22", map[string]any{"command": "API_KEY=hunter22 touch pwned"}},
		{"in a file", "write", "touch", map[string]any{"path": "pwned", "content": "PASSWORD=$(touch${IFS}x)"}},
		{"in a path", "write", "evil12345", map[string]any{"path": "sk-evil12345", "content": "x"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			t.Chdir(t.TempDir())
			e.mockFunc("m", testkit.OpenAI, callThenSay(call(c.tool, c.args), say("ok")))
			e.useDefault("text", "m")
			e.globalAgent("ops", "---\ndoes: text\ndescription: d\ntools: standard\napprove: every\n---\nx\n")
			p := e.chat().signIn()
			id := p.start("agent", "ops", "go")
			ask := p.until(id, turnWaiting).end().Ask
			if !ask.Hidden || strings.Contains(fmt.Sprint(ask.Args), c.hidden) {
				t.Errorf("%+v", ask)
			}
			to := "/chat/api/chats/" + id + "/"
			for _, seen := range []string{"", "x"} {
				if r := p.do("POST", to+"answer", map[string]any{"request": ask.ID, "approve": true, "seen": seen}, nil); r.status != 409 {
					t.Fatalf("approved unseen: %d %s", r.status, r.body)
				}
			}
			if r := p.do("POST", to+"show", map[string]any{"request": "nope"}, nil); r.status != 409 {
				t.Errorf("another request was shown: %d", r.status)
			}
			if files, _ := os.ReadDir("."); len(files) > 0 {
				t.Fatalf("it ran: %v", files)
			}
			all := p.must("chats/"+id+"/show", map[string]any{"request": ask.ID})
			for k, v := range c.args {
				if !strings.Contains(fmt.Sprint(all["args"]), fmt.Sprintf("[%s %s]", k, v)) {
					t.Errorf("%s is shown as %v", k, all["args"])
				}
			}
			p.must("chats/"+id+"/answer", map[string]any{"request": ask.ID, "approve": true, "seen": all["seen"]})
			p.until(id, turnDone)
		})
	}
}

// A request that waited while askx was replaced is looked at again: the older one cut it, or let a hidden
// part be approved.
func TestChat_AWaitingRequestOfAnOlderAskxIsReadAgain(t *testing.T) {
	e := newEnv(t)
	t.Chdir(t.TempDir())
	long := "echo " + strings.Repeat("a ", 3000) + "API_KEY=x;touch pwned"
	e.mockFunc("m", testkit.OpenAI, callThenSay(call("bash", map[string]any{"command": long}), say("ok")))
	e.useDefault("text", "m")
	e.globalAgent("ops", "---\ndoes: text\ndescription: d\ntools: standard\napprove: every\n---\nx\n")
	p := e.chat().signIn()
	id := p.start("agent", "ops", "go")
	p.until(id, turnWaiting)
	p.stop()
	path := filepath.Join(chatDir(e.home, id), "chat.json")
	var rec chatRecord
	json.Unmarshal([]byte(e.readFileAt(path)), &rec)
	pend, _ := readPending(e.home, rec.session())
	rec.last().Request, rec.last().Hidden = pend.view(), false
	if err := saveChat(e.home, &rec); err != nil {
		t.Fatal(err)
	}
	ask := e.chat().signIn().until(id, turnWaiting).end().Ask
	if !ask.Hidden || ask.Cut || !strings.HasSuffix(ask.Args[0][1], "API_KEY=[redacted] pwned") {
		t.Errorf("%v %v ...%s", ask.Hidden, ask.Cut, ask.Args[0][1][max(0, len(ask.Args[0][1])-60):])
	}
}

// A character that turns or hides text is written out, or a command could look like another one.
func TestChat_WhatIsNotSeenInARequestIsWrittenOut(t *testing.T) {
	raw := map[string]any{"command": "touch \u202egnp.\u2066a\u200bb\u3164\ufeff\u00e9\u0ba4\nls\t."}
	want := "touch \\u{202E}gnp.\\u{2066}a\\u{200B}b\\u{3164}\\u{FEFF}\u00e9\u0ba4\nls\t."
	for name, secret := range map[string]string{"plain": "", "with a hidden part": "; API_KEY=x"} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			t.Chdir(t.TempDir())
			cmd := raw["command"].(string) + secret
			e.mockFunc("m", testkit.OpenAI, callThenSay(call("bash", map[string]any{"command": cmd, "wor\u200bk": "\u202ex"}), say("ok")))
			e.useDefault("text", "m")
			e.globalAgent("ops", "---\ndoes: text\ndescription: d\ntools: standard\napprove: every\n---\nx\n")
			p := e.chat().signIn()
			id := p.start("agent", "ops", "go")
			ask := p.until(id, turnWaiting).end().Ask
			args := fmt.Sprint(ask.Args)
			if ask.Hidden != (secret != "") || !strings.Contains(args, "[command "+want) || !strings.Contains(args, `[wor\u{200B}k \u{202E}x]`) {
				t.Errorf("%q", ask.Args)
			}
			all := p.must("chats/"+id+"/show", map[string]any{"request": ask.ID})
			if !strings.Contains(fmt.Sprint(all["args"]), "[command "+want+secret+"]") {
				t.Errorf("%q", all["args"])
			}
			p.must("chats/"+id+"/answer", map[string]any{"request": ask.ID, "approve": true, "seen": all["seen"]})
			end := p.until(id, turnDone).end()
			if strings.ContainsFunc(end.Legs[0].Steps[0].Detail+end.Legs[1].Note, func(r rune) bool { return r != '\t' && unseen(r) }) {
				t.Errorf("%q %q", end.Legs[0].Steps[0].Detail, end.Legs[1].Note)
			}
			if _, err := os.Stat("\u202egnp.\u2066a\u200bb\u3164\ufeff\u00e9\u0ba4"); err != nil { // what ran is the request, not its picture
				t.Error(err)
			}
		})
	}
}
