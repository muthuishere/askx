package askx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// No test may look at the machine it runs on.
func init() {
	firstRunDeps = func() initDeps { return fakeMachine(nil, nil) }
}

// fakeMachine has the given binaries; signedIn says what their status commands answer.
func fakeMachine(bins []string, signedIn map[string]bool) initDeps {
	return initDeps{
		lookPath: func(b string) (string, error) {
			for _, x := range bins {
				if x == b {
					return "/bin/" + b, nil
				}
			}
			return "", errors.New("not found")
		},
		probeModels: func(context.Context, string) ([]string, error) { return nil, errors.New("down") },
		signedIn: func(_ context.Context, p string) (bool, bool) {
			ok, known := signedIn[p]
			return ok, known
		},
	}
}

// raw runs askx with args as typed (e.run puts --json first, which hides a leading name).
func (e *env) raw(args ...string) (stdout, stderr string, code int) {
	var so, se bytes.Buffer
	code = Main(args, IO{Stdin: strings.NewReader(""), Stdout: &so, Stderr: &se, Env: func(k string) string { return e.vars[k] }})
	return so.String(), se.String(), code
}

func writeRole(t *testing.T, h, name, text string) {
	t.Helper()
	if err := os.MkdirAll(rolesDir(h), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rolesDir(h), name+".md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// sent returns the system and user text of the last request the mock endpoint got.
func (e *env) sent() (system, user string) {
	e.llm.mu.Lock()
	defer e.llm.mu.Unlock()
	msgs, _ := e.llm.reqs[len(e.llm.reqs)-1]["messages"].([]any)
	for _, x := range msgs {
		m, _ := x.(map[string]any)
		s, _ := m["content"].(string)
		if m["role"] == "system" {
			system += s
		} else {
			user += s
		}
	}
	return
}

func TestRoleIsSystemPrompt(t *testing.T) {
	e := newEnv(t, text("ok"))
	writeRole(t, e.home, "chef", "Cook ZEBRA style.\n")
	for _, args := range [][]string{{"chef", "dinner"}, {"--role", "chef", "dinner"}, {"dinner", "--role", "chef"}, {"ask", "--role", "chef", "dinner"}} {
		if _, errOut, code := e.raw(append(args, "--no-session")...); code != ExitOK {
			t.Fatalf("%v: exit %d %s", args, code, errOut)
		}
		system, user := e.sent()
		if !strings.Contains(system, "Cook ZEBRA style.") || !strings.Contains(system, "Answer briefly") {
			t.Errorf("%v: system prompt must hold askx's and the role's text: %q", args, system)
		}
		if strings.Contains(user, "ZEBRA") || strings.TrimSpace(user) != "dinner" {
			t.Errorf("%v: question changed: %q", args, user)
		}
	}
}

func TestRoleKeepsProfileInstructionsAndSystemFlag(t *testing.T) {
	e := newEnv(t, text("ok"))
	if _, code := e.run("", "profile", "edit", "default", "--system", "SOUL text"); code != ExitOK {
		t.Fatal("profile edit")
	}
	if _, errOut, code := e.raw("tester", "--system", "EXTRA text", "--no-session", "x"); code != ExitOK {
		t.Fatal(errOut)
	}
	system, _ := e.sent()
	a, b, c := strings.Index(system, "SOUL text"), strings.Index(system, "You are a tester."), strings.Index(system, "EXTRA text")
	if a < 0 || b < a || c < b {
		t.Errorf("want profile, role, --system in that order: %q", system)
	}
}

func TestNameOrder(t *testing.T) {
	e := newEnv(t, text("ok"))
	o := IO{Env: func(k string) string { return e.vars[k] }}
	cfg, _ := loadConfig(e.home)
	cfg.Profiles["writer"], cfg.Profiles["both"] = &Profile{}, &Profile{}
	if err := saveConfig(e.home, cfg); err != nil {
		t.Fatal(err)
	}
	writeRole(t, e.home, "chef", "cook")
	writeRole(t, e.home, "both", "x")
	writeRole(t, e.home, "doctor", "x")
	for in, want := range map[string]string{
		"chef x": "--role chef x", "tester x": "--role tester x", "writer x": "-p writer x", "hello tester": "hello tester", "default x": "default x",
	} {
		got, err := nameCommand(strings.Fields(in), o)
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("%q -> %q (%v), want %q", in, got, err, want)
		}
	}
	if got, _ := nameCommand([]string{"tester is a nice word"}, o); len(got) != 1 {
		t.Errorf("a quoted prompt is not a name: %q", got)
	}
	if _, errOut, code := e.raw("both", "x"); code != ExitConfig || !strings.Contains(errOut, "--role both") {
		t.Errorf("clash: exit %d %s", code, errOut)
	}
	if stdout, _, _ := e.raw("doctor"); !strings.Contains(stdout, "healthy") && !strings.Contains(stdout, "checks") {
		t.Errorf("a built-in command must win over a role: %s", stdout)
	}
	if _, errOut, code := e.raw("ask", "tester", "is", "down", "--no-session"); code != ExitOK {
		t.Fatal(errOut)
	}
	if system, user := e.sent(); strings.Contains(system, "You are a tester") || !strings.Contains(user, "tester is down") {
		t.Errorf("askx ask must not read a name: %q / %q", system, user)
	}
}

func TestRoleProfileOrder(t *testing.T) {
	e := newEnv(t, text("ok"))
	for _, n := range []string{"one", "two"} {
		if _, code := e.run("", "profile", "create", n, "--base-url", e.srv.URL+"/v1", "--model", "model-"+n); code != ExitOK {
			t.Fatal("create", n)
		}
	}
	writeRole(t, e.home, "chef", "---\ndescription: cooks\nprofile: one\n---\ncook\n")
	writeRole(t, e.home, "lost", "---\nprofile: nowhere\n---\ncook\n")
	for want, args := range map[string][]string{"model-one": {"chef", "x"}, "model-two": {"chef", "-p", "two", "x"}} {
		if _, errOut, code := e.raw(append(args, "--no-session")...); code != ExitOK {
			t.Fatal(errOut)
		}
		if got := e.llm.reqs[len(e.llm.reqs)-1]["model"]; got != want {
			t.Errorf("%v used %v, want %s", args, got, want)
		}
	}
	if _, errOut, code := e.raw("lost", "x"); code != ExitConfig || !strings.Contains(errOut, "nowhere") {
		t.Errorf("missing profile: exit %d %s", code, errOut)
	}
}

func TestBadRoles(t *testing.T) {
	e := newEnv(t, text("ok"))
	writeRole(t, e.home, "typo", "---\nmodle: x\n---\nhi")
	writeRole(t, e.home, "tools", "---\ntools: [bash]\n---\nhi")
	writeRole(t, e.home, "open", "---\nprofile: x\nhi")
	writeRole(t, e.home, "empty", "---\ndescription: x\n---\n\n")
	for name, want := range map[string]string{
		"typo": "only description and profile", "tools": "only description and profile", "open": "no closing", "empty": "no instructions",
		"../x": "invalid role name", "nobody": "no role",
	} {
		before := len(e.llm.reqs)
		_, errOut, code := e.raw("--role", name, "x")
		if code != ExitConfig || !strings.Contains(errOut, want) || len(e.llm.reqs) != before {
			t.Errorf("%s: exit %d %q, want %q and no model call", name, code, errOut, want)
		}
	}
	stdout, _, code := e.raw("role", "list")
	if code != ExitOK || !strings.Contains(stdout, "problems") || !strings.Contains(stdout, `"reviewer"`) {
		t.Errorf("role list must show good roles and the problems: %s", stdout)
	}
}

func TestReadyRolesLoadAndWindowsLines(t *testing.T) {
	h := t.TempDir()
	for _, n := range []string{"dev", "tester", "reviewer", "writer"} {
		r, err := loadRole(h, n)
		if err != nil || !r.BuiltIn || r.Description == "" || r.Profile != "" {
			t.Errorf("%s: %+v %v", n, r, err)
		}
	}
	writeRole(t, h, "dev", "\xef\xbb\xbf---\r\ndescription: mine\r\n---\r\nmy way\r\n")
	if r, err := loadRole(h, "dev"); err != nil || r.BuiltIn || r.Body != "my way" || r.Description != "mine" {
		t.Errorf("own file must replace a ready-made role: %+v %v", r, err)
	}
}

func TestRoleInAuditAndLibrary(t *testing.T) {
	e := newEnv(t, text("ok"))
	if _, errOut, code := e.raw("tester", "x", "--no-session"); code != ExitOK {
		t.Fatal(errOut)
	}
	files, _ := filepath.Glob(filepath.Join(e.home, "audit", "*.jsonl"))
	if len(files) != 1 {
		t.Fatalf("audit files: %v", files)
	}
	if b, _ := os.ReadFile(files[0]); !strings.Contains(string(b), `"role":"tester"`) {
		t.Errorf("no role in the audit: %s", b)
	}
	get := func(k string) string { return e.vars[k] }
	if _, err := Execute(context.Background(), Request{Prompt: "x", Role: "reviewer", Home: e.home, Env: get}); err != nil {
		t.Fatal(err)
	}
	if system, _ := e.sent(); !strings.Contains(system, "strict, fair reviewer") {
		t.Errorf("library role: %q", system)
	}
	if _, err := Execute(context.Background(), Request{Prompt: "x", Role: "nobody", Home: e.home, Env: get}); !errors.Is(err, ErrConfig) {
		t.Errorf("library, missing role: %v", err)
	}
}

func TestFirstRun(t *testing.T) {
	e := newEnv(t, text("hello"))
	home := t.TempDir()
	e.vars["ASKX_HOME"] = home
	old := firstRunDeps
	t.Cleanup(func() { firstRunDeps = old })

	if _, errOut, code := e.raw("hi"); code != ExitConfig || !strings.Contains(errOut, "found no AI") || hasConfig(home) {
		t.Errorf("nothing installed: exit %d %q, config written %v", code, errOut, hasConfig(home))
	}
	firstRunDeps = func() initDeps { return fakeMachine([]string{"claude"}, map[string]bool{"claude-cli": false}) }
	if _, errOut, code := e.raw("hi"); code != ExitConfig || !strings.Contains(errOut, "signed out") || hasConfig(home) {
		t.Errorf("signed out: exit %d %q", code, errOut)
	}
	// A described connection is the caller's choice: no setup.
	if _, _, _ = e.raw("--base-url", e.srv.URL+"/v1", "--model", "m", "--no-session", "hi"); hasConfig(home) {
		t.Error("--base-url must not set askx up")
	}

	firstRunDeps = func() initDeps {
		d := fakeMachine([]string{"devin"}, nil)
		d.probeModels = func(_ context.Context, u string) ([]string, error) {
			if u == defaultLocalURL {
				return []string{"nomic-embed-text", "chat"}, nil
			}
			return nil, errors.New("down")
		}
		return d
	}
	_, errOut, _ := e.raw("--no-session", "-q", "hi") // the fake server does not answer; only the setup matters
	cfg, err := loadConfig(home)
	if err != nil || cfg.DefaultProfile != "local" || cfg.Profiles["local"].Model != "chat" || !strings.Contains(errOut, "first run: using local") {
		t.Fatalf("setup: %+v %v %q", cfg, err, errOut)
	}
	cfg.Profiles["local"].BaseURL = e.srv.URL + "/v1"
	if err := saveConfig(home, cfg); err != nil {
		t.Fatal(err)
	}
	if stdout, errOut, code := e.raw("--no-session", "hi"); code != ExitOK || strings.Contains(errOut, "first run") || !strings.Contains(stdout, "hello") {
		t.Errorf("second run: %d %q %q", code, stdout, errOut)
	}
}

func TestPickDefault(t *testing.T) {
	ctx := context.Background()
	in := func(names ...string) (c []candidate) {
		for _, n := range names {
			c = append(c, candidate{name: n, profile: &Profile{Preset: strings.Split(n, "-")[0]}})
		}
		return
	}
	for _, c := range []struct {
		found    []candidate
		signedIn map[string]bool
		want     string
	}{
		{in("ollama", "claude-cli"), map[string]bool{"claude-cli": true}, "ollama"},
		{in("devin-cli", "claude-cli", "codex-cli"), map[string]bool{"claude-cli": true, "codex-cli": true}, "claude-cli"},
		{in("devin-cli", "claude-cli", "codex-cli"), map[string]bool{"claude-cli": false, "codex-cli": true}, "codex-cli"},
		{in("claude-cli", "openai"), map[string]bool{"claude-cli": false}, "openai"},
		{in("devin-cli", "devin-cli-grpc", "claude-cli"), map[string]bool{"claude-cli": false}, "devin-cli-grpc"},
		{in("claude-cli", "grok-acp"), map[string]bool{"claude-cli": false}, "grok-acp"},
		{in("claude-cli", "claude-cli-haiku", "claude-cli-opus"), map[string]bool{"claude-cli": false}, ""},
		{nil, nil, ""},
	} {
		if got, _ := pickDefault(ctx, c.found, fakeMachine(nil, c.signedIn)); got != c.want {
			t.Errorf("%v %v -> %q, want %q", c.found, c.signedIn, got, c.want)
		}
	}
}

func TestMissingKeyNamesAReadyProfile(t *testing.T) {
	e := newEnv(t, text("ok"))
	cfg, _ := loadConfig(e.home)
	cfg.Profiles["default"].KeyEnv = "ASKX_TEST_UNSET_KEY"
	cfg.Profiles["claude-cli"] = &Profile{Style: "cli", Preset: "claude"}
	if err := saveConfig(e.home, cfg); err != nil {
		t.Fatal(err)
	}
	old := firstRunDeps
	t.Cleanup(func() { firstRunDeps = old })
	firstRunDeps = func() initDeps { return fakeMachine(nil, map[string]bool{"claude-cli": true}) }
	_, errOut, code := e.raw("hi")
	if code != ExitConfig || !strings.Contains(errOut, "askx profile use claude-cli") {
		t.Errorf("exit %d %q", code, errOut)
	}
	if again, _ := loadConfig(e.home); again.DefaultProfile != "default" {
		t.Error("askx must not switch the default by itself")
	}
}

// Two roles in one conversation: each question gets its own role, and the stored history,
// with its first system message, stays as it was.
func TestRolesShareAConversation(t *testing.T) {
	for _, style := range []string{"freehand", "toolnexus", "raw"} {
		e := newEnv(t, text("ok"))
		ask := func(args ...string) (string, string) {
			t.Helper()
			if _, errOut, code := e.raw(append(args, "--session", "s1", "--coretools", style)...); code != ExitOK {
				t.Fatalf("%s %v: %s", style, args, errOut)
			}
			return e.sent()
		}
		first, _ := ask("tester", "find the bug")
		ids := func() (out []string) {
			m, _, err := SessionMessages(e.home, "s1")
			if err != nil {
				t.Fatal(err)
			}
			for _, x := range m {
				out = append(out, x.ID)
			}
			return
		}
		before := ids()
		second, user := ask("dev", "fix it")
		if strings.Contains(second, "You are a tester") || !strings.Contains(second, "You are a careful developer") {
			t.Errorf("%s: the second role must replace the first: %q", style, second)
		}
		if !strings.Contains(user, "find the bug") || !strings.Contains(user, "fix it") {
			t.Errorf("%s: the conversation was lost: %q", style, user)
		}
		if want := strings.Replace(first, mustRole(t, "tester"), mustRole(t, "dev"), 1); second != want {
			t.Errorf("%s: apart from the role, the prompt must be the same as in a new conversation:\n%q\n%q", style, second, want)
		}
		if third, _ := ask("ask", "and now?"); strings.Contains(third, "Your role for this request") {
			t.Errorf("%s: no role asked for, but one was sent: %q", style, third)
		}
		after := ids()
		if len(after) <= len(before) || strings.Join(after[:len(before)], " ") != strings.Join(before, " ") {
			t.Errorf("%s: stored message IDs moved: %v -> %v", style, before, after)
		}
	}
}

func mustRole(t *testing.T, name string) string {
	t.Helper()
	r, err := loadRole(t.TempDir(), name)
	if err != nil {
		t.Fatal(err)
	}
	return r.Body
}

func TestInitShipsProfilesAndRoles(t *testing.T) {
	h := t.TempDir()
	var so, se bytes.Buffer
	o := IO{Stdout: &so, Stderr: &se, Env: func(k string) string { return map[string]string{"ASKX_HOME": h}[k] }}
	deps := fakeMachine([]string{"claude", "codex", "devin"}, map[string]bool{"claude-cli": true, "codex-cli": true})
	if code := runInit(nil, o, deps); code != ExitOK {
		t.Fatal(so.String(), se.String())
	}
	cfg, _ := loadConfig(h)
	for name, model := range map[string]string{"claude-cli": "", "claude-cli-haiku": "haiku", "claude-cli-sonnet": "sonnet", "claude-cli-opus": "opus", "codex-cli": ""} {
		if p := cfg.Profiles[name]; p == nil || p.Model != model {
			t.Errorf("%s: %+v", name, p)
		}
	}
	if cfg.DefaultProfile != "claude-cli" || !strings.Contains(so.String(), `"roles":["dev","reviewer","tester","writer"]`) {
		t.Errorf("default %q, output %s", cfg.DefaultProfile, so.String())
	}
}

// The library path has its own copy of the session code.
func TestLibraryRolesShareAConversation(t *testing.T) {
	e := newEnv(t, text("ok"))
	get := func(k string) string { return e.vars[k] }
	for _, r := range []string{"tester", "dev"} {
		if _, err := Execute(context.Background(), Request{Prompt: "as " + r, Role: r, Session: "lib", Home: e.home, Env: get}); err != nil {
			t.Fatal(err)
		}
	}
	system, user := e.sent()
	if strings.Contains(system, "You are a tester") || !strings.Contains(system, "You are a careful developer") {
		t.Errorf("second role must replace the first: %q", system)
	}
	if !strings.Contains(user, "as tester") || !strings.Contains(user, "as dev") {
		t.Errorf("conversation lost: %q", user)
	}
}

// On the Anthropic style the prompt travels outside the messages, and history may hold a
// system message another style stored.
func TestRolesShareAConversationAnthropic(t *testing.T) {
	e := newEnv(t, text("ok"))
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = nil
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write([]byte(`{"id":"m","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	t.Cleanup(srv.Close)
	if _, code := e.run("", "profile", "create", "ant", "--style", "anthropic", "--base-url", srv.URL, "--model", "m"); code != ExitOK {
		t.Fatal("create")
	}
	if _, errOut, code := e.raw("tester", "one", "--session", "a", "--no-tools"); code != ExitOK { // OpenAI style first
		t.Fatal(errOut)
	}
	for _, c := range []struct{ args, has, not string }{
		{"dev two", "careful developer", "You are a tester"},
		{"ask three", "Answer briefly", "Your role for this request"},
		{"reviewer four", "fair reviewer", "careful developer"},
	} {
		if _, errOut, code := e.raw(append(strings.Fields(c.args), "-p", "ant", "--session", "a", "--no-tools")...); code != ExitOK {
			t.Fatal(errOut)
		}
		b, _ := json.Marshal(body)
		if s := string(b); !strings.Contains(s, c.has) || strings.Contains(s, c.not) || !strings.Contains(s, "one") {
			t.Errorf("%s: want %q and the history, not %q: %s", c.args, c.has, c.not, s)
		}
	}
	if _, errOut, code := e.raw("writer", "five", "--session", "a", "--no-tools"); code != ExitOK { // and back
		t.Fatal(errOut)
	}
	if system, user := e.sent(); !strings.Contains(system, "clear writer") || strings.Contains(system, "You are a tester") || !strings.Contains(user, "four") {
		t.Errorf("back on the OpenAI style: %q / %q", system, user)
	}
}
