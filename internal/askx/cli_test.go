package askx

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// mockLLM is a scripted OpenAI-compatible /chat/completions endpoint.
type mockLLM struct {
	mu      sync.Mutex
	replies []map[string]any // assistant messages, served in order; the last repeats
	reqs    []map[string]any
	headers []http.Header
	status  int
}

func (m *mockLLM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
		http.NotFound(w, r)
		return
	}
	var body map[string]any
	b, _ := io.ReadAll(r.Body)
	json.Unmarshal(b, &body)
	m.reqs = append(m.reqs, body)
	m.headers = append(m.headers, r.Header.Clone())
	if m.status != 0 {
		w.WriteHeader(m.status)
		w.Write([]byte(`{"error":{"message":"bad request from mock"}}`))
		return
	}
	i := len(m.reqs) - 1
	if i >= len(m.replies) {
		i = len(m.replies) - 1
	}
	msg := m.replies[i]
	finish := "stop"
	if _, ok := msg["tool_calls"]; ok {
		finish = "tool_calls"
	}
	json.NewEncoder(w).Encode(map[string]any{
		"id": "x", "object": "chat.completion", "model": "mock",
		"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": finish}},
		"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
	})
}

func text(s string) map[string]any { return map[string]any{"role": "assistant", "content": s} }

func toolCall(name string, args map[string]any) map[string]any {
	a, _ := json.Marshal(args)
	return map[string]any{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{
		"id": "call_" + name, "type": "function", "function": map[string]any{"name": name, "arguments": string(a)}}}}
}

type env struct {
	t    *testing.T
	home string
	work string
	vars map[string]string
	llm  *mockLLM
	srv  *httptest.Server
}

func newEnv(t *testing.T, replies ...map[string]any) *env {
	t.Helper()
	e := &env{t: t, home: t.TempDir(), work: t.TempDir(), llm: &mockLLM{replies: replies}}
	e.srv = httptest.NewServer(e.llm)
	t.Cleanup(e.srv.Close)
	e.vars = map[string]string{"ASKX_HOME": e.home}
	old, _ := os.Getwd()
	os.Chdir(e.work)
	t.Cleanup(func() { os.Chdir(old) })
	if _, code := e.run("", "profile", "edit", "default", "--base-url", e.srv.URL+"/v1", "--model", "mock-small"); code != 0 {
		t.Fatalf("setup profile failed")
	}
	return e
}

// askPath reports whether args hit the ask command (the default), which needs
// --json prepended in tests: the harness parses one JSON line.
func askPath(args []string) bool {
	switch len(args) {
	case 0:
		return true
	}
	switch args[0] {
	case "ask":
		return true
	case "profile", "profiles", "audit", "session", "template", "templates", "help", "-h", "--help",
		"install", "uninstall", "skill", "version", "--version":
		return false
	}
	return true
}

func (e *env) run(stdin string, args ...string) (map[string]any, int) {
	e.t.Helper()
	if askPath(args) {
		args = append([]string{"--json"}, args...)
	}
	var so, se bytes.Buffer
	code := Main(args, IO{Stdin: strings.NewReader(stdin), StdinPiped: stdin != "", Stdout: &so, Stderr: &se,
		Env: func(k string) string { return e.vars[k] }})
	lines := strings.Split(strings.TrimSpace(so.String()), "\n")
	if len(lines) != 1 {
		e.t.Fatalf("stdout must be exactly one JSON line, got %q (stderr %q)", so.String(), se.String())
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &m); err != nil {
		e.t.Fatalf("stdout not JSON: %q", so.String())
	}
	return m, code
}

func lastUserText(req map[string]any) string {
	msgs, _ := req["messages"].([]any)
	var s string
	for _, x := range msgs {
		m := x.(map[string]any)
		if m["role"] == "user" {
			b, _ := json.Marshal(m["content"])
			s = string(b)
		}
	}
	return s
}

func TestPlainAnswerToolsOnByDefault(t *testing.T) {
	e := newEnv(t, text("Paris."))
	m, code := e.run("", "capital of France?")
	if code != 0 || m["status"] != "ok" || m["answer"] != "Paris." {
		t.Fatalf("got %v code %d", m, code)
	}
	// {status, answer} plus the folder session and the token counts.
	if len(m) != 4 || m["session"] == nil || m["tokens"] == nil {
		t.Fatalf("response must be {status, answer, session, tokens}: %v", m)
	}
	if tk := m["tokens"].(map[string]any); tk["input"] != 10.0 || tk["output"] != 5.0 {
		t.Fatalf("tokens: %v", tk)
	}
	tools, _ := e.llm.reqs[0]["tools"].([]any)
	names := map[string]bool{}
	for _, x := range tools {
		names[x.(map[string]any)["function"].(map[string]any)["name"].(string)] = true
	}
	for _, want := range []string{"read", "write", "edit", "bash", "grep", "glob"} {
		if !names[want] {
			t.Errorf("fundamental tool %q not offered by default (have %v)", want, names)
		}
	}
	if len(e.llm.reqs) != 1 {
		t.Errorf("plain question should be one completion, got %d", len(e.llm.reqs))
	}
	if e.llm.reqs[0]["model"] != "mock-small" {
		t.Errorf("model = %v", e.llm.reqs[0]["model"])
	}
}

func TestNoTools(t *testing.T) {
	e := newEnv(t, text("ok"))
	e.run("", "--no-tools", "hi")
	if _, has := e.llm.reqs[0]["tools"]; has {
		if l, _ := e.llm.reqs[0]["tools"].([]any); len(l) > 0 {
			t.Fatalf("--no-tools still sent %d tools", len(l))
		}
	}
}

func TestStdinAndFileInput(t *testing.T) {
	e := newEnv(t, text("summary"))
	os.WriteFile("notes.txt", []byte("FILE-BODY-123"), 0o644)
	m, code := e.run("STDIN-BODY-456", "summarize", "-f", "notes.txt")
	if code != 0 || m["answer"] != "summary" {
		t.Fatalf("%v %d", m, code)
	}
	u := lastUserText(e.llm.reqs[0])
	for _, want := range []string{"summarize", "FILE-BODY-123", "STDIN-BODY-456"} {
		if !strings.Contains(u, want) {
			t.Errorf("prompt missing %q: %s", want, u)
		}
	}
}

func TestStdinOnly(t *testing.T) {
	e := newEnv(t, text("x"))
	if _, code := e.run("just stdin"); code != 0 {
		t.Fatal(code)
	}
	if !strings.Contains(lastUserText(e.llm.reqs[0]), "just stdin") {
		t.Fatal("stdin not sent")
	}
}

func TestOutFile(t *testing.T) {
	e := newEnv(t, text("# Title\nbody"))
	m, code := e.run("", "write a doc", "-o", "out/doc.md")
	if code != 0 || m["status"] != "ok" {
		t.Fatalf("%v %d", m, code)
	}
	if _, has := m["answer"]; has {
		t.Fatalf("content must not be echoed: %v", m)
	}
	if f := m["files"].([]any); len(f) != 1 || f[0] != "out/doc.md" {
		t.Fatalf("files = %v", m["files"])
	}
	b, _ := os.ReadFile(filepath.Join(e.work, "out/doc.md"))
	if string(b) != "# Title\nbody\n" {
		t.Fatalf("file = %q", b)
	}
}

func TestToolWritesFile(t *testing.T) {
	e := newEnv(t, toolCall("write", map[string]any{"path": "src/a.txt", "content": "hello"}), text(""))
	m, code := e.run("", "create src/a.txt saying hello")
	if code != 0 {
		t.Fatalf("%v %d", m, code)
	}
	b, err := os.ReadFile(filepath.Join(e.work, "src/a.txt"))
	if err != nil || string(b) != "hello" {
		t.Fatalf("tool did not write: %q %v", b, err)
	}
	if f, _ := m["files"].([]any); len(f) != 1 || f[0] != "src/a.txt" {
		t.Fatalf("files = %v (%v)", m["files"], m)
	}
	recs, _ := readAudit(e.home)
	r := recs[len(recs)-1]
	if len(r.ToolCalls) != 1 || r.ToolCalls[0].Name != "write" || !r.ToolCalls[0].OK || r.Files[0] != "src/a.txt" {
		t.Fatalf("audit = %+v", r)
	}
}

func TestWriteOutsideCwdDenied(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "evil.txt")
	e := newEnv(t, toolCall("write", map[string]any{"path": outside, "content": "x"}), text("could not"))
	m, code := e.run("", "write it")
	if code != ExitDenied || m["status"] != "error" || !strings.HasPrefix(m["error"].(string), "policy denied: outside working directory") {
		t.Fatalf("%v %d", m, code)
	}
	if _, has := m["answer"]; has {
		t.Fatal("answer present on a denial")
	}
	if d := m["denied"].([]any); len(d) != 1 || d[0].(map[string]any)["tool"] != "write" {
		t.Fatalf("denied = %v", m["denied"])
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("write outside cwd was not denied")
	}
	recs, _ := readAudit(e.home)
	r := recs[len(recs)-1]
	if len(r.ToolCalls) == 0 || r.ToolCalls[0].Decision != "deny" || r.Exit != ExitDenied {
		t.Fatalf("policy decision not audited: %+v", r)
	}
}

func TestMaxTurnsIncomplete(t *testing.T) {
	e := newEnv(t, toolCall("glob", map[string]any{"pattern": "*"}))
	m, code := e.run("", "loop forever", "--max-turns", "2")
	if code != ExitIncomplete || m["status"] != "error" {
		t.Fatalf("%v %d", m, code)
	}
}

func TestEndpointError(t *testing.T) {
	e := newEnv(t, text("x"))
	e.llm.status = 400
	m, code := e.run("", "hi")
	if code != ExitError || m["status"] != "error" || m["error"] == "" {
		t.Fatalf("%v %d", m, code)
	}
}

func TestUsageAndConfigErrors(t *testing.T) {
	e := newEnv(t, text("x"))
	if m, code := e.run("", "-p", "nope", "hi"); code != ExitConfig || m["status"] != "error" {
		t.Fatalf("missing profile: %v %d", m, code)
	}
	if _, code := e.run(""); code != ExitUsage {
		t.Fatalf("no input: %d", code)
	}
	if _, code := e.run("", "--bogus-flag"); code != ExitUsage {
		t.Fatalf("bad flag: %d", code)
	}
	if _, code := e.run("", "-f", "missing.txt", "hi"); code != ExitIO {
		t.Fatalf("missing file: %d", code)
	}
	e.run("", "profile", "edit", "default", "--key-env", "ASKX_TEST_KEY")
	if m, code := e.run("", "hi"); code != ExitConfig || !strings.Contains(m["error"].(string), "ASKX_TEST_KEY") {
		t.Fatalf("unset key env: %v %d", m, code)
	}
}

func TestKeyFromEnvNameNeverStored(t *testing.T) {
	e := newEnv(t, text("x"))
	e.run("", "profile", "edit", "default", "--key-env", "ASKX_TEST_KEY")
	secret := "test-secret-value-xyz"
	e.vars["ASKX_TEST_KEY"] = secret
	t.Setenv("ASKX_TEST_KEY", secret) // toolnexus reads APIKeyEnv from the process env
	if _, code := e.run("", "hi"); code != 0 {
		t.Fatal(code)
	}
	if got := e.llm.headers[0].Get("Authorization"); got != "Bearer "+secret {
		t.Fatalf("auth header = %q", got)
	}
	for _, p := range []string{"config.json"} {
		b, _ := os.ReadFile(filepath.Join(e.home, p))
		if strings.Contains(string(b), secret) {
			t.Fatal("secret value written to config")
		}
	}
	files, _ := filepath.Glob(filepath.Join(e.home, "audit", "*"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		if strings.Contains(string(b), secret) || strings.Contains(string(b), "hi") && strings.Contains(string(b), "\"prompt\"") {
			t.Fatal("audit leaked secret or content")
		}
	}
	if m, code := e.run("", "profile", "edit", "default", "--key-env", "sk-live-abc"); code != ExitConfig {
		t.Fatalf("key value accepted as key-env: %v", m)
	}
}

func TestProfileLifecycle(t *testing.T) {
	e := newEnv(t, text("from-p2"))
	if m, code := e.run("", "profile", "create", "p2", "--base-url", e.srv.URL+"/v1", "--model", "m2", "--max-turns", "3"); code != 0 {
		t.Fatalf("create %v", m)
	}
	if _, code := e.run("", "profile", "create", "p2"); code != ExitConfig {
		t.Fatal("duplicate create allowed")
	}
	m, _ := e.run("", "profile", "list")
	if len(m["profiles"].([]any)) != 5 { // default, devin-cli-grpc, devin-cli-acp, devin-cli, p2
		t.Fatalf("list %v", m)
	}
	e.run("", "profile", "edit", "p2", "--model", "m3")
	m, _ = e.run("", "profile", "show", "p2")
	if m["profile"].(map[string]any)["model"] != "m3" {
		t.Fatalf("show %v", m)
	}
	e.run("", "-p", "p2", "hi")
	if e.llm.reqs[len(e.llm.reqs)-1]["model"] != "m3" {
		t.Fatal("--profile not applied")
	}
	e.run("", "--model", "override", "hi")
	if e.llm.reqs[len(e.llm.reqs)-1]["model"] != "override" {
		t.Fatal("--model flag must beat profile")
	}
	e.run("", "profile", "use", "p2")
	m, _ = e.run("", "profile", "show")
	if m["name"] != "p2" {
		t.Fatalf("use did not persist: %v", m)
	}
	if _, code := e.run("", "profile", "remove", "p2"); code != ExitConfig {
		t.Fatal("removed the default profile")
	}
	e.run("", "profile", "use", "default")
	if _, code := e.run("", "profile", "remove", "p2"); code != 0 {
		t.Fatal("remove failed")
	}
}

func TestSessionResume(t *testing.T) {
	e := newEnv(t, text("first"), text("second"))
	e.run("", "--session", "s1", "remember FOO-42")
	m, _ := e.run("", "--session", "s1", "what did I say?")
	if m["session"] != "s1" {
		t.Fatalf("%v", m)
	}
	b, _ := json.Marshal(e.llm.reqs[1]["messages"])
	if !strings.Contains(string(b), "FOO-42") || !strings.Contains(string(b), "first") {
		t.Fatalf("history not resumed: %s", b)
	}
}

func TestSessionCLI(t *testing.T) {
	e := newEnv(t, text("first"), text("second"), text("third"))
	e.run("", "--session", "s1", "one")
	e.run("", "--session", "s2", "two")
	e.run("", "--no-session", "three") // stateless
	m, _ := e.run("", "session", "list")
	list := m["sessions"].([]any)
	if len(list) != 2 {
		t.Fatalf("expected 2 sessions, got %v", m)
	}
	s := list[0].(map[string]any)
	if s["id"] != "s1" && s["id"] != "s2" {
		t.Fatalf("bad id: %v", s)
	}
	if _, ok := s["updated_at"]; !ok {
		t.Fatalf("missing updated_at: %v", s)
	}
	m, _ = e.run("", "session", "list", "--long")
	for _, it := range m["sessions"].([]any) {
		s := it.(map[string]any)
		if s["messages"].(float64) < 2 { // at least the user prompt + assistant reply
			t.Fatalf("expected 2 messages in %v", s)
		}
	}
	if _, code := e.run("", "session", "delete", "s1"); code != ExitOK {
		t.Fatal("delete s1 failed")
	}
	m, _ = e.run("", "session", "list")
	if n := len(m["sessions"].([]any)); n != 1 {
		t.Fatalf("expected 1 session after delete, got %d", n)
	}
	if _, code := e.run("", "session", "delete", "s1"); code != ExitOK {
		t.Fatal("deleting a missing session must not error (idempotent)")
	}
	if _, code := e.run("", "session", "delete"); code != ExitUsage {
		t.Fatal("delete without an id must be usage")
	}
	if _, code := e.run("", "session", "bogus"); code != ExitUsage {
		t.Fatal("unknown subcommand must be usage")
	}
	m, _ = e.run("", "session", "path")
	if !strings.Contains(m["dir"].(string), "sessions") {
		t.Fatalf("%v", m)
	}
}

func TestAuditCLI(t *testing.T) {
	e := newEnv(t, text("x"))
	e.run("", "hi")
	m, _ := e.run("", "audit", "list", "-n", "1")
	recs := m["records"].([]any)
	if len(recs) != 1 {
		t.Fatalf("%v", m)
	}
	r := recs[0].(map[string]any)
	for _, k := range []string{"request_id", "profile", "model", "endpoint", "duration_ms", "status"} {
		if _, ok := r[k]; !ok {
			t.Errorf("audit record missing %s", k)
		}
	}
	if _, ok := r["prompt"]; ok {
		t.Error("content logged without opt-in")
	}
	id := r["request_id"].(string)
	if m, code := e.run("", "audit", "show", id); code != 0 || m["record"] == nil {
		t.Fatalf("show %v", m)
	}
}

func TestAuditContentOptIn(t *testing.T) {
	e := newEnv(t, text("the-answer"))
	e.run("", "profile", "edit", "default", "--audit-content", "true")
	e.run("", "the-question")
	recs, _ := readAudit(e.home)
	r := recs[len(recs)-1]
	if r.Prompt != "the-question" || r.Answer != "the-answer" {
		t.Fatalf("%+v", r)
	}
}

func TestTextDefaultAndJSON(t *testing.T) {
	e := newEnv(t, text("Paris."))
	// default: the bare answer on stdout, one line
	var so, se bytes.Buffer
	code := Main([]string{"hi"}, IO{Stdin: strings.NewReader(""), Stdout: &so, Stderr: &se,
		Env: func(k string) string { return e.vars[k] }})
	if code != 0 || so.String() != "Paris.\n" || !strings.HasPrefix(se.String(), "askx: session=auto-") || !strings.Contains(se.String(), "in=10 out=5 cached=0") {
		t.Fatalf("text default: code=%d stdout=%q stderr=%q", code, so.String(), se.String())
	}
	// --json: the old contract, one JSON line
	so.Reset()
	se.Reset()
	code = Main([]string{"--json", "hi"}, IO{Stdin: strings.NewReader(""), Stdout: &so, Stderr: &se,
		Env: func(k string) string { return e.vars[k] }})
	if code != 0 || !strings.Contains(so.String(), `"answer":"Paris."`) {
		t.Fatalf("json: code=%d %q", code, so.String())
	}
	// text errors go to stderr, not stdout
	e2 := newEnv(t, text("x"))
	so.Reset()
	code = Main([]string{"-p", "nope", "hi"}, IO{Stdin: strings.NewReader(""), Stdout: &so, Stderr: &se,
		Env: func(k string) string { return e2.vars[k] }})
	if code != ExitConfig || so.String() != "" || !strings.Contains(se.String(), "no profile") {
		t.Fatalf("text error: code=%d stdout=%q stderr=%q", code, so.String(), se.String())
	}
}

func TestFullJSONDetail(t *testing.T) {
	e := newEnv(t, toolCall("read", map[string]any{"path": "a.txt"}), text("done"))
	os.WriteFile(filepath.Join(e.work, "a.txt"), []byte("hello"), 0o644)
	m, code := e.run("", "--full", "use the read tool on a.txt")
	if code != 0 || m["status"] != "ok" {
		t.Fatalf("%v %d", m, code)
	}
	for _, k := range []string{"usage", "duration_ms", "tool_calls"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("no %s in --full: %v", k, m)
		}
	}
	// plain --json must NOT carry the full detail
	m2, _ := e.run("", "--json", "use the read tool on a.txt")
	for _, k := range []string{"usage", "tool_calls", "duration_ms"} {
		if _, ok := m2[k]; ok {
			t.Fatalf("--json leaked %s: %v", k, m2)
		}
	}
}

func TestProfilesYAML(t *testing.T) {
	e := newEnv(t, text("hi"))
	y := `default_profile: mine
profiles:
  mine:
    endpoint: ` + e.srv.URL + `/v1
    style: openai
    model: yaml-model
`
	if err := os.WriteFile(filepath.Join(e.home, "profiles.yaml"), []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	_, code := e.run("", "hi")
	if code != 0 {
		t.Fatal("ask with yaml profile failed")
	}
	if e.llm.reqs[0]["model"] != "yaml-model" {
		t.Fatalf("yaml profile not used: %v", e.llm.reqs[0]["model"])
	}
	// a save flips the store of record: config.json migrates, profiles.yaml persists
	os.WriteFile(filepath.Join(e.home, "config.json"), []byte(`{"default_profile":"mine","profiles":{}}`), 0o600)
	e.run("", "profile", "use", "mine")
	if _, err := os.Stat(filepath.Join(e.home, "config.json")); !os.IsNotExist(err) {
		t.Fatal("config.json should be retired after a yaml save")
	}
	if _, err := os.Stat(filepath.Join(e.home, "config.json.migrated")); err != nil {
		t.Fatal("config.json.migrated missing")
	}
}

func TestTokenFromVarAndDotenv(t *testing.T) {
	e := newEnv(t, text("x"), text("x"))
	y := `default_profile: default
profiles:
  default:
    endpoint: ` + e.srv.URL + `/v1
    model: mock
    token: ${TEST_TOK}
`
	os.WriteFile(filepath.Join(e.home, "profiles.yaml"), []byte(y), 0o600)
	e.vars["TEST_TOK"] = "raw-secret-value"
	if _, code := e.run("", "hi"); code != 0 {
		t.Fatal("token from env failed")
	}
	if got := e.llm.headers[0].Get("Authorization"); got != "Bearer raw-secret-value" {
		t.Fatalf("auth header: %q", got)
	}
	// token from ~/.env when the process env does not have it
	delete(e.vars, "TEST_TOK")
	e.vars["HOME"] = e.home
	old, _ := os.ReadFile(filepath.Join(e.home, ".env"))
	os.WriteFile(filepath.Join(e.home, ".env"), []byte("TEST_TOK=dotenv-token\n"), 0o600)
	t.Cleanup(func() { os.WriteFile(filepath.Join(e.home, ".env"), old, 0o600) })
	if _, code := e.run("", "hi"); code != 0 {
		t.Fatal("token from ~/.env failed")
	}
	if got := e.llm.headers[len(e.llm.headers)-1].Get("Authorization"); got != "Bearer dotenv-token" {
		t.Fatalf("dotenv auth header: %q", got)
	}
}

func TestProfileShowRedactsToken(t *testing.T) {
	e := newEnv(t, text("x"))
	e.vars["TOKVAR"] = "dontprint"
	e.run("", "profile", "edit", "default", "--token", "${TOKVAR}")
	m, _ := e.run("", "profile", "show", "default")
	tok := m["profile"].(map[string]any)["token"].(string)
	if tok != "${TOKVAR}" {
		t.Fatalf("ref should stay visible: %q", tok)
	}
	e.run("", "profile", "edit", "default", "--token", "rawvalue123")
	m, _ = e.run("", "profile", "show", "default")
	tok = m["profile"].(map[string]any)["token"].(string)
	if tok != "[set, hidden]" {
		t.Fatalf("raw token must be redacted: %q", tok)
	}
	b, _ := os.ReadFile(filepath.Join(e.home, "profiles.yaml"))
	if !strings.Contains(string(b), "rawvalue123") {
		t.Fatal("raw token must be persisted to profiles.yaml")
	}
}
