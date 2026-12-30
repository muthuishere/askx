package askx

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Who may use the chat page. A browser on this machine may, without signing in: whoever sits here can
// run askx anyway. Every other address signs in with the server's token and gets a JWT in a cookie.
// The key of the JWTs is made from the token, so a sign-in outlives a restart with the same token, and
// another token ends every sign-in.

// chatJWTHeader is the only header that is written or accepted: a token cannot choose its algorithm.
var chatJWTHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

const chatJWTAudience = "askx-chat"

type chatClaims struct {
	Audience string `json:"aud"`
	ID       string `json:"jti"`
	Issued   int64  `json:"iat"`
	Expires  int64  `json:"exp"`
}

// chatJWTKey is the key for a server's token, nil without one: then there is nothing to sign in with.
func chatJWTKey(token string) []byte {
	if token == "" {
		return nil
	}
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte("askx chat sign-in v1"))
	return m.Sum(nil)
}

func signChatJWT(key []byte, body string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(body))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func newChatJWT(key []byte, now time.Time, life time.Duration) string {
	id := make([]byte, 16)
	rand.Read(id)
	b, _ := json.Marshal(chatClaims{Audience: chatJWTAudience, ID: hex.EncodeToString(id), Issued: now.Unix(), Expires: now.Add(life).Unix()})
	body := chatJWTHeader + "." + base64.RawURLEncoding.EncodeToString(b)
	return body + "." + signChatJWT(key, body)
}

// readChatJWT gives the claims of a JWT this server signed that has not ended.
func readChatJWT(key []byte, s string, now time.Time) (chatClaims, bool) {
	var c chatClaims
	part := strings.Split(s, ".")
	if len(key) == 0 || len(part) != 3 || part[0] != chatJWTHeader {
		return c, false
	}
	if !hmac.Equal([]byte(part[2]), []byte(signChatJWT(key, part[0]+"."+part[1]))) {
		return c, false
	}
	b, err := base64.RawURLEncoding.DecodeString(part[1])
	if err != nil || json.Unmarshal(b, &c) != nil {
		return c, false
	}
	return c, c.Audience == chatJWTAudience && c.ID != "" && now.Unix() < c.Expires
}

// isLocal says whether a request comes from a browser on this machine: the connection and the name in
// the address are both loopback, and no proxy says it passes the request on for someone else.
func isLocal(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() || !isLoopbackHost(r.Host) {
		return false
	}
	for k := range r.Header {
		if strings.HasPrefix(k, "X-Forwarded-") || strings.HasPrefix(k, "Cf-") || strings.HasPrefix(k, "Tailscale-") || k == "Forwarded" || k == "X-Real-Ip" || k == "Via" {
			return false
		}
	}
	return true
}

// banner says where the page is, and what each address asks for.
func (c *chatServer) banner(w io.Writer, addr string) {
	host, port, _ := net.SplitHostPort(addr)
	if ip := net.ParseIP(host); ip != nil && (ip.IsUnspecified() || ip.IsLoopback()) {
		if ip.IsUnspecified() {
			host = "127.0.0.1"
		}
		how := "no sign-in on this computer"
		if c.ask {
			how = "sign in with the token"
		}
		fmt.Fprintf(w, "askx serve: chat page at http://%s/chat/ (%s)\n", net.JoinHostPort(host, port), how)
	}
	for _, o := range c.origins {
		fmt.Fprintf(w, "askx serve: chat page at %s/chat/ (sign in with the token)\n", o)
	}
	if c.lan {
		for _, a := range privateAddrs(addr) {
			fmt.Fprintf(w, "askx serve: chat page at http://%s/chat/ (sign in with the token; plain HTTP, so only on a network you trust)\n", a)
		}
	}
}

func (c *chatServer) open(r *http.Request) bool { return !c.ask && isLocal(r) }

// cookieName has the port in it: browsers share cookies between the ports of a host, and two servers
// would sign each other out.
func cookieName(r *http.Request) string {
	if _, port, err := net.SplitHostPort(r.Host); err == nil {
		return "askx_chat_" + port
	}
	return "askx_chat"
}

func (c *chatServer) claims(r *http.Request) (chatClaims, bool) {
	ck, err := r.Cookie(cookieName(r))
	if err != nil {
		return chatClaims{}, false
	}
	cl, ok := readChatJWT(c.jwtKey, ck.Value, time.Now())
	if !ok {
		return cl, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, out := c.signedOut[cl.ID]
	return cl, !out
}

func (c *chatServer) signedIn(r *http.Request) bool {
	if c.open(r) {
		return true
	}
	_, ok := c.claims(r)
	return ok
}

const chatTries = 5 // sign-ins an address may try in a minute; one that works starts the count again

type chatTry struct {
	n     int
	since time.Time
}

func (c *chatServer) mayTry(from string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, t := range c.tries {
		if now.Sub(t.since) >= time.Minute {
			delete(c.tries, k)
		}
	}
	t, ok := c.tries[from]
	if !ok {
		t.since = now
	}
	t.n++
	c.tries[from] = t
	return t.n <= chatTries
}

func signedOutFile(home string) string { return filepath.Join(chatsDir(home), ".signed-out.json") }

func loadSignedOut(home string) map[string]int64 {
	out := map[string]int64{}
	if b, err := os.ReadFile(signedOutFile(home)); err == nil {
		json.Unmarshal(b, &out)
	}
	if out == nil {
		out = map[string]int64{}
	}
	return out
}

func (c *chatServer) handleSignIn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if !c.read(w, r, &req) {
		return
	}
	from, _, _ := net.SplitHostPort(r.RemoteAddr)
	if !c.mayTry(from, time.Now()) {
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusTooManyRequests, "Too many wrong tokens. Wait a minute, then try again.")
		return
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(req.Token)))
	if len(c.jwtKey) == 0 {
		writeError(w, http.StatusUnauthorized, "This server was started without a token, so only a browser on its own computer can use it.")
		return
	}
	if subtle.ConstantTimeCompare(sum[:], c.s.tokenSum[:]) != 1 {
		writeError(w, http.StatusUnauthorized, "That is not the token this server was started with.")
		return
	}
	c.mu.Lock()
	delete(c.tries, from)
	c.mu.Unlock()
	c.setCookie(w, r, newChatJWT(c.jwtKey, time.Now(), chatSignInLife), int(chatSignInLife.Seconds()))
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (c *chatServer) handleSignOut(w http.ResponseWriter, r *http.Request) {
	if cl, ok := c.claims(r); ok {
		now := time.Now().Unix()
		c.mu.Lock()
		for id, end := range c.signedOut {
			if now >= end {
				delete(c.signedOut, id)
			}
		}
		c.signedOut[cl.ID] = cl.Expires
		b, _ := json.Marshal(c.signedOut) // a JWT outlives a restart, so its end has to as well
		err := os.WriteFile(signedOutFile(c.s.home), b, 0o600)
		c.mu.Unlock()
		if err != nil {
			fmt.Fprintln(c.s.stderr, "askx: chat: this sign-out is forgotten when the server stops:", err)
		}
	}
	c.setCookie(w, r, "", -1)
	c.notify()
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (c *chatServer) setCookie(w http.ResponseWriter, r *http.Request, v string, age int) {
	own, _ := c.own(r)
	http.SetCookie(w, &http.Cookie{Name: cookieName(r), Value: v, Path: "/chat/api/", MaxAge: age,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: strings.HasPrefix(own, "https://")})
}
