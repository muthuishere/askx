package askx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
	"gopkg.in/yaml.v3"
)

// ioFor is an IO that captures output and reads variables from a map.
func ioFor(vars map[string]string) (IO, *bytes.Buffer, *bytes.Buffer) {
	var so, se bytes.Buffer
	return IO{Stdin: strings.NewReader(""), Stdout: &so, Stderr: &se, Env: func(k string) string { return vars[k] }}, &so, &se
}

func TestS16_0_Init_FindsWhatIsOnTheMachineAndNeverStoresASecret(t *testing.T) {
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			fmt.Fprint(w, `{"object":"list","data":[{"id":"qwen3.5:4b"}]}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ollama.Close()

	home := t.TempDir()
	vars := map[string]string{"ASKX_HOME": home, "OPENAI_API_KEY": "sk-super-secret-value-never-write"}
	deps := initDeps{
		lookPath: func(bin string) (string, error) {
			if bin == "claude" || bin == "devin" {
				return "/usr/local/bin/" + bin, nil
			}
			return "", fmt.Errorf("not found")
		},
		probeModels: probeOpenAIModels,
		ollamaURL:   ollama.URL + "/v1",
		localURL:    "http://127.0.0.1:1/v1",
	}
	o, so, se := ioFor(vars)
	if code := runInit(o, deps); code != ExitOK {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, so, se)
	}

	raw, err := os.ReadFile(configPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sk-super-secret-value-never-write") || !strings.Contains(string(raw), "key_env: OPENAI_API_KEY") {
		t.Fatalf("only the variable's name is stored:\n%s", raw)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(configPath(home)); st.Mode().Perm() != 0o600 {
			t.Fatalf("askx.yaml mode = %v, want 0600", st.Mode().Perm())
		}
	}
	cfg, err := loadConfig(home)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Defaults.Text != "ollama" {
		t.Fatalf("the first thing found is the default text profile, got %q", cfg.Defaults.Text)
	}
	for _, want := range []string{"ollama", "devin", "devin-acp", "devin-cli", "claude-cli", "openai"} {
		if cfg.Profiles[want] == nil {
			t.Fatalf("profile %q was not found: have %v", want, cfg.names())
		}
	}
	if p := cfg.Profiles["ollama"]; p.Provider != "openai" || p.URL != ollama.URL+"/v1" || p.Model != "qwen3.5:4b" {
		t.Fatalf("ollama = %+v", p)
	}

	// init is additive: a second run never overwrites what the user changed
	if err := editConfig(home, func(root *yaml.Node) error {
		ps, _ := ensureMap(root, "profiles")
		ol := mapGet(ps, "ollama")
		mapSet(ol, "model", yamlValue("custom-model"))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	o2, _, _ := ioFor(vars)
	if code := runInit(o2, deps); code != ExitOK {
		t.Fatalf("second init: %d", code)
	}
	cfg2, _ := loadConfig(home)
	if cfg2.Profiles["ollama"].Model != "custom-model" {
		t.Fatalf("init overwrote a profile: %q", cfg2.Profiles["ollama"].Model)
	}
}

func TestS16_0_Init_WithNothingFoundWritesOneStarterProfile(t *testing.T) {
	home := t.TempDir()
	deps := initDeps{
		lookPath:    func(string) (string, error) { return "", fmt.Errorf("not found") },
		probeModels: func(context.Context, string) ([]string, error) { return nil, fmt.Errorf("refused") },
		ollamaURL:   "http://127.0.0.1:1/v1", localURL: "http://127.0.0.1:1/v1",
	}
	o, so, _ := ioFor(map[string]string{"ASKX_HOME": home})
	if code := runInit(o, deps); code != ExitOK {
		t.Fatalf("%d %s", code, so)
	}
	cfg, err := loadConfig(home)
	if err != nil || len(cfg.Profiles) != 1 || cfg.Defaults.Text != "local" {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestS16_1_Init_WritesAskxYamlAndLeavesAnOldProfilesYamlAlone(t *testing.T) {
	home := t.TempDir()
	old := filepath.Join(home, "profiles.yaml")
	os.WriteFile(old, []byte("profiles: {}\n"), 0o600)
	deps := initDeps{
		lookPath:    func(string) (string, error) { return "", fmt.Errorf("not found") },
		probeModels: func(context.Context, string) ([]string, error) { return nil, fmt.Errorf("refused") },
	}
	o, so, _ := ioFor(map[string]string{"ASKX_HOME": home})
	if code := runInit(o, deps); code != ExitOK {
		t.Fatalf("%d %s", code, so)
	}
	if b, _ := os.ReadFile(old); string(b) != "profiles: {}\n" {
		t.Fatalf("profiles.yaml is not migrated or edited: %q", b)
	}
	if _, err := os.Stat(configPath(home)); err != nil {
		t.Fatal("askx.yaml was not written")
	}
}

func TestS16_0_Init_TakesNoArguments(t *testing.T) {
	e := newEnv(t)
	if o := e.run("", "init", "--force"); o.code != ExitUsage {
		t.Fatalf("%+v", o)
	}
}

func TestS16_0_Doctor_ChecksEveryProfileWithoutCallingAProvider(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"object":"list","data":[{"id":"local-m"}]}`)
	}))
	defer srv.Close()

	home := t.TempDir()
	mcp := filepath.Join(home, "mcp.json")
	os.WriteFile(mcp, []byte(`{"mcpServers":{}}`), 0o600)
	skills := filepath.Join(home, "skills")
	os.MkdirAll(skills, 0o755)
	cfg := fmt.Sprintf(`defaults: {text: local}
profiles:
  local: {does: text, provider: openai, url: %s/v1, model: local-m, mcp: %q, skills: [%q]}
  claude-cli: {does: text, provider: claude-cli}
  openai: {does: text, provider: openai, url: https://api.openai.com/v1, model: gpt-4o-mini, key_env: OPENAI_API_KEY}
`, srv.URL, mcp, skills)
	os.WriteFile(configPath(home), []byte(cfg), 0o600)

	healthy := initDeps{
		lookPath: func(bin string) (string, error) {
			if bin == "claude" {
				return "/usr/local/bin/claude", nil
			}
			return "", fmt.Errorf("missing")
		},
		probeModels: probeOpenAIModels,
	}
	o, so, se := ioFor(map[string]string{"ASKX_HOME": home, "OPENAI_API_KEY": "set"})
	if code := runDoctor(o, healthy, false); code != ExitOK {
		t.Fatalf("a healthy setup is exit 0: %d %s %s", code, so, se)
	}

	bad := fmt.Sprintf(`defaults: {text: bad-local}
profiles:
  bad-local: {does: text, provider: openai, url: "http://127.0.0.1:1/v1", model: m}
  bad-acp: {does: text, provider: devin-acp}
  bad-hosted: {does: text, provider: openai, url: https://api.openai.com/v1, model: gpt-4o-mini, key_env: UNSET_KEY_XYZ, mcp: %q}
`, filepath.Join(home, "nope.json"))
	os.WriteFile(configPath(home), []byte(bad), 0o600)
	failing := initDeps{
		lookPath:    func(string) (string, error) { return "", fmt.Errorf("not found") },
		probeModels: func(context.Context, string) ([]string, error) { return nil, fmt.Errorf("connection refused") },
	}
	o2, so2, _ := ioFor(map[string]string{"ASKX_HOME": home})
	if code := runDoctor(o2, failing, false); code != ExitConfig {
		t.Fatalf("a problem is exit 3: %d %s", code, so2)
	}
	var rep struct {
		Healthy bool          `json:"healthy"`
		Checks  []doctorCheck `json:"checks"`
	}
	if err := json.Unmarshal(so2.Bytes(), &rep); err != nil || rep.Healthy || len(rep.Checks) != 3 {
		t.Fatalf("%v %+v", err, rep)
	}
	for _, c := range rep.Checks {
		if c.OK || len(c.Problems) == 0 || c.Fix == "" {
			t.Fatalf("each failed check names the problem and a fix: %+v", c)
		}
	}
}

// A call refuses an MCP file it cannot read, so doctor must not call its profile healthy.
func TestS16_0_Doctor_AnMcpFileACallWouldRefuseIsAProblem(t *testing.T) {
	for _, c := range []struct {
		name, file string
		healthy    bool
	}{
		{"servers", `{"mcpServers":{"demo":{"command":"no-such-server","args":["x"]},"web":{"url":"http://127.0.0.1:1/mcp"}}}`, true},
		{"not JSON", `{"mcpServers": {`, false},
		{"a command that is not one", `{"mcpServers":{"demo":{"command":["node", 7]}}}`, false},
	} {
		e := newEnv(t)
		e.mock("m", testkit.OpenAI, say("never"))
		e.writeFile("mcp.json", c.file)
		if o := e.run("", "config", "set", "profiles.m.mcp", e.path("mcp.json")); o.code != ExitOK {
			t.Fatalf("%+v", o)
		}
		o := e.run("", "doctor")
		if strings.Contains(o.stdout, "mcp config") == c.healthy || !c.healthy && o.code != ExitConfig {
			t.Errorf("%s: %+v", c.name, o)
		}
		if c.healthy {
			continue
		}
		if o := e.run("", "-p", "m", "hi"); o.code != ExitConfig {
			t.Errorf("%s: a call refuses the same file: %+v", c.name, o)
		}
	}
}

func TestS16_0_Doctor_NoProfilesIsExit3AndSaysAskxInit(t *testing.T) {
	e := newEnv(t)
	o := e.run("", "doctor")
	if o.code != ExitConfig || !strings.Contains(o.stdout+o.stderr, "askx init") {
		t.Fatalf("%+v", o)
	}
	if o := e.run("", "doctor", "extra"); o.code != ExitUsage {
		t.Fatalf("%+v", o)
	}
}

// A profile the person has under a name of their own is not added a second time, nor tried.
func TestS16_0_Init_KnowsAProfileUnderAnotherName(t *testing.T) {
	home := t.TempDir()
	const mine = `profiles:
  g: {does: decision, provider: gemini, timeout: 9s}
  jev: {does: decision, provider: typesafe}
  work: {does: text, provider: openai, url: "https://api.openai.com/v1/", model: gpt-4o-mini, key_env: OPENAI_API_KEY}
  fast: {does: text, provider: claude-cli, model: haiku}
`
	if err := os.WriteFile(configPath(home), []byte(mine), 0o600); err != nil {
		t.Fatal(err)
	}
	var tried []string
	deps := initDeps{
		lookPath: func(bin string) (string, error) {
			if bin == "claude" {
				return bin, nil
			}
			return "", fmt.Errorf("not found")
		},
		probeModels: func(context.Context, string) ([]string, error) { return nil, fmt.Errorf("none") },
		try: func(_ IO, ps map[string]*Profile, _ []string) (map[string]liveResult, error) {
			for n := range ps {
				tried = append(tried, n)
			}
			return map[string]liveResult{"claude-cli": {OK: true}}, nil
		},
	}
	o, so, se := ioFor(map[string]string{"ASKX_HOME": home, "ASKX_NO_HOSTS": "1", "OPENAI_API_KEY": "k", "GEMINI_API_KEY": "k"})
	if code := runInit(o, deps); code != ExitOK {
		t.Fatalf("code=%d %q %q", code, so, se)
	}
	cfg, err := loadConfig(home)
	if err != nil {
		t.Fatal(err)
	}
	// another model of the same program is another profile
	if got := strings.Join(cfg.names(), " "); got != "claude-cli fast g jev work" {
		t.Errorf("profiles: %s", got)
	}
	if strings.Join(tried, " ") != "claude-cli" {
		t.Errorf("tried: %v", tried)
	}
	if p := cfg.Profiles["g"]; p.Timeout != "9s" || p.Model != "" || p.Description != "" {
		t.Errorf("it was changed: %+v", p)
	}
	if cfg.Defaults.Decision != "g" {
		t.Errorf("the default for decisions is %q", cfg.Defaults.Decision)
	}
}
