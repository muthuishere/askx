package askx

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// from makes a request to the page from an address, as the network would deliver it.
func (p *chatPage) from(remote, host, method, path, body string, tweak func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr, r.Host = remote, host
	if method == "POST" {
		r.Header.Set("Origin", "http://"+host)
		r.Header.Set("Content-Type", "application/json")
	}
	if tweak != nil {
		tweak(r)
	}
	w := httptest.NewRecorder()
	p.c.s.handler().ServeHTTP(w, r)
	return w
}

func TestChat_ThisMachineNeedsNoSignInAndEveryOtherAddressDoes(t *testing.T) {
	p := newEnv(t).chat("https://mac.tail.example")
	p.c.ask, p.c.lan = false, true
	const state = "/chat/api/state"
	head := func(k, v string) func(*http.Request) { return func(r *http.Request) { r.Header.Set(k, v) } }
	for _, c := range []struct {
		name, remote, host string
		tweak              func(*http.Request)
		want               int
	}{
		{"127.0.0.1", "127.0.0.1:5000", "127.0.0.1:7711", nil, 200},
		{"localhost", "127.0.0.1:5000", "localhost:7711", nil, 200},
		{"IPv6 loopback", "[::1]:5000", "[::1]:7711", nil, 200},
		{"loopback on a socket for both", "[::ffff:127.0.0.1]:5000", "127.0.0.1:7711", nil, 200},
		{"another machine", "192.168.1.9:5000", "192.168.1.5:7711", nil, 401},
		{"another machine that says localhost", "192.168.1.9:5000", "localhost:7711", nil, 401},
		{"this machine by its network address", "192.168.1.5:5000", "192.168.1.5:7711", nil, 401},
		{"a Tailscale address", "100.101.1.2:5000", "100.101.1.5:7711", nil, 401},
		{"a proxy here for a name", "127.0.0.1:5000", "mac.tail.example", nil, 401},
		{"a proxy that changes Host", "127.0.0.1:5000", "127.0.0.1:7711", head("X-Forwarded-For", "203.0.113.9"), 401},
		{"cloudflared that changes Host", "127.0.0.1:5000", "127.0.0.1:7711", head("Cf-Connecting-Ip", "203.0.113.9"), 401},
		{"a public address", "203.0.113.9:5000", "203.0.113.5:7711", nil, 403},
		{"DNS rebinding", "127.0.0.1:5000", "evil.example:7711", nil, 403},
		{"another site", "127.0.0.1:5000", "127.0.0.1:7711", head("Sec-Fetch-Site", "cross-site"), 403},
	} {
		if w := p.from(c.remote, c.host, "GET", state, "", c.tweak); w.Code != c.want {
			t.Errorf("%s: %d, want %d: %s", c.name, w.Code, c.want, w.Body)
		}
	}
	// no sign-in is still not an open door for a page of another site
	if w := p.from("127.0.0.1:5000", "127.0.0.1:7711", "POST", "/chat/api/chats", "{}", head("Origin", "https://evil.example")); w.Code != 403 {
		t.Errorf("a POST of another site: %d", w.Code)
	}
	p.c.ask = true
	if w := p.from("127.0.0.1:5000", "127.0.0.1:7711", "GET", state, "", nil); w.Code != 401 {
		t.Errorf("--sign-in: %d", w.Code)
	}
	p.c.lan = false
	if w := p.from("127.0.0.1:5000", "192.168.1.5:7711", "GET", state, "", nil); w.Code != 403 {
		t.Errorf("a server on loopback answers for a network address: %d", w.Code)
	}
}

func TestChat_AnotherMachineSignsInAndGetsAJWT(t *testing.T) {
	p := newEnv(t).chat()
	p.c.ask, p.c.lan = false, true
	const remote, host = "192.168.1.9:5000", "192.168.1.5:7711"
	if w := p.from(remote, host, "POST", "/chat/api/signin", `{"token":"wrong"}`, nil); w.Code != 401 || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("a wrong token: %d", w.Code)
	}
	w := p.from(remote, host, "POST", "/chat/api/signin", `{"token":"`+serveToken+`"}`, nil)
	cs := w.Result().Cookies()
	if w.Code != 200 || len(cs) != 1 || strings.Count(cs[0].Value, ".") != 2 || strings.Contains(cs[0].Value, serveToken) || !cs[0].HttpOnly {
		t.Fatalf("%d %v", w.Code, cs)
	}
	with := func(v string) int {
		return p.from(remote, host, "GET", "/chat/api/state", "", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: cookieName(r), Value: v}) }).Code
	}
	if c := with(cs[0].Value); c != 200 {
		t.Fatalf("the JWT: %d", c)
	}
	if c := p.from(remote, host, "GET", "/v1/agents", "", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+cs[0].Value) }).Code; c != 401 {
		t.Errorf("the JWT opens the API: %d", c)
	}
	p.from(remote, host, "POST", "/chat/api/signout", "{}", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: cookieName(r), Value: cs[0].Value}) })
	if c := with(cs[0].Value); c != 401 {
		t.Errorf("after signing out: %d", c)
	}
	p.c.signedOut = loadSignedOut(p.e.home) // as after a restart
	if c := with(cs[0].Value); c != 401 {
		t.Errorf("after signing out and a restart: %d", c)
	}
	try := func(remote, token string) int {
		return p.from(remote, host, "POST", "/chat/api/signin", `{"token":"`+token+`"}`, nil).Code
	}
	for i := 0; i < chatTries; i++ {
		if c := try("192.168.1.66:1", "guess"); c != 401 {
			t.Fatalf("guess %d: %d", i, c)
		}
	}
	if c := try("192.168.1.66:2", serveToken); c != 429 {
		t.Errorf("after too many guesses: %d", c)
	}
	if c := try(remote, serveToken); c != 200 {
		t.Errorf("the guesses of one address keep another out: %d", c)
	}
}

func TestChat_OnlyAJWTOfThisTokenIsAccepted(t *testing.T) {
	now := time.Now()
	key := chatJWTKey(serveToken)
	good := newChatJWT(key, now, time.Hour)
	if _, ok := readChatJWT(chatJWTKey(serveToken), good, now); !ok {
		t.Fatal("a restart with the same token ends the sign-in")
	}
	b64 := base64.RawURLEncoding.EncodeToString
	part := strings.Split(good, ".")
	signed := func(h, c string) string {
		b := b64([]byte(h)) + "." + b64([]byte(c))
		return b + "." + signChatJWT(key, b)
	}
	claims := `{"aud":"askx-chat","jti":"x","exp":99999999999}`
	for name, s := range map[string]string{
		"empty": "", "another token": newChatJWT(chatJWTKey(serveToken+"x"), now, time.Hour), "ended": newChatJWT(key, now.Add(-time.Hour), time.Hour),
		"no signature": part[0] + "." + part[1] + ".", "alg none": b64([]byte(`{"alg":"none"}`)) + "." + b64([]byte(claims)) + ".",
		"alg none, signed": signed(`{"alg":"none","typ":"JWT"}`, claims), "other claims": part[0] + "." + b64([]byte(claims)) + "." + part[2],
		"another audience": signed(`{"alg":"HS256","typ":"JWT"}`, `{"aud":"x","jti":"x","exp":99999999999}`), "more parts": good + ".x",
	} {
		if _, ok := readChatJWT(key, s, now); ok {
			t.Errorf("%s is accepted", name)
		}
	}
	none := newChatJWT(chatJWTKey(""), now, time.Hour)
	if _, ok := readChatJWT(chatJWTKey(""), none, now); ok {
		t.Error("a server without a token accepts a JWT")
	}
}

func TestChat_WithoutATokenOnlyThePageOnThisMachineAnswers(t *testing.T) {
	needsShell(t)
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	if o := e.run("", "config", "set", "chat.enabled", "true"); o.code != ExitOK {
		t.Fatal(o.stderr)
	}
	s := e.startServe("--chat", "--addr", "127.0.0.1:0")
	defer s.stop()
	if a := s.send("GET", "/chat/api/state", nil, ""); a.status != 200 || a.object(t)["local"] != true {
		t.Errorf("the page: %d %s", a.status, a.body)
	}
	for _, auth := range []string{"", "Bearer", "Bearer ", "Bearer x"} { // no token is not an empty token
		if a := s.send("GET", "/v1/agents", nil, auth); a.status != 401 {
			t.Errorf("/v1 with %q: %d", auth, a.status)
		}
	}
	if !strings.Contains(s.stderr.String(), "no sign-in on this computer") {
		t.Errorf("the banner: %s", s.stderr)
	}
}
