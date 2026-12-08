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
	"strings"
	"testing"
)

func TestInitDiscoveryPreservesExistingAndNeverStoresSecrets(t *testing.T) {
	// Mock Ollama /v1/models server
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object":"list","data":[{"id":"qwen3.5:4b"}]}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	homeDir := t.TempDir()
	envMap := map[string]string{
		"ASKX_HOME":      homeDir,
		"OPENAI_API_KEY": "sk-super-secret-value-never-write",
	}
	deps := initDeps{
		lookPath: func(bin string) (string, error) {
			if bin == "claude" || bin == "devin" {
				return "/usr/local/bin/" + bin, nil
			}
			return "", fmt.Errorf("not found")
		},
		probeModels: probeOpenAIModels,
	}

	var outBuf, errBuf bytes.Buffer
	code := runInit([]string{"--ollama-url", srv.URL + "/v1", "--local-url", "http://127.0.0.1:1/v1"}, IO{
		Stdout: &outBuf,
		Stderr: &errBuf,
		Env:    func(k string) string { return envMap[k] },
	}, deps)
	if code != ExitOK {
		t.Fatalf("runInit failed: code=%d stdout=%q stderr=%q", code, outBuf.String(), errBuf.String())
	}

	// Verify profiles.yaml was created and contains NO secret value
	raw, err := os.ReadFile(filepath.Join(homeDir, "profiles.yaml"))
	if err != nil {
		t.Fatalf("read profiles.yaml: %v", err)
	}
	if strings.Contains(string(raw), "sk-super-secret-value-never-write") {
		t.Fatalf("raw API key leaked into profiles.yaml: %s", string(raw))
	}
	if !strings.Contains(string(raw), "key_env: OPENAI_API_KEY") {
		t.Fatalf("expected key_env: OPENAI_API_KEY in profiles.yaml: %s", string(raw))
	}

	cfg, err := loadConfig(homeDir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultProfile != "ollama" {
		t.Fatalf("expected default ollama, got %q", cfg.DefaultProfile)
	}
	for _, want := range []string{"ollama", "devin-cli", "devin-cli-acp", "devin-cli-grpc", "claude-cli", "openai"} {
		if cfg.Profiles[want] == nil {
			t.Fatalf("missing discovered profile %q in %v", want, cfg.names())
		}
	}

	// Customize ollama model and re-run init without --force: must preserve customization
	cfg.Profiles["ollama"].Model = "custom-model"
	if err := saveConfig(homeDir, cfg); err != nil {
		t.Fatal(err)
	}
	outBuf.Reset()
	code = runInit([]string{"--ollama-url", srv.URL + "/v1", "--local-url", "http://127.0.0.1:1/v1"}, IO{
		Stdout: &outBuf,
		Stderr: &errBuf,
		Env:    func(k string) string { return envMap[k] },
	}, deps)
	if code != ExitOK {
		t.Fatalf("re-run init failed: code=%d", code)
	}
	cfg2, err := loadConfig(homeDir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg2.Profiles["ollama"].Model != "custom-model" {
		t.Fatalf("init overwrote existing profile without --force: got %q", cfg2.Profiles["ollama"].Model)
	}
}

func TestDoctorHealthyAndFailingChecks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"object":"list","data":[{"id":"local-m"}]}`)
	}))
	defer srv.Close()

	homeDir := t.TempDir()
	mcpFile := filepath.Join(homeDir, "mcp.json")
	if err := os.WriteFile(mcpFile, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	skillsDir := filepath.Join(homeDir, "skills")
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. All healthy
	cfg := &Config{
		DefaultProfile: "local",
		Profiles: map[string]*Profile{
			"local":      {BaseURL: srv.URL + "/v1", Style: "openai", Model: "local-m", McpConfig: mcpFile, SkillsDirs: []string{skillsDir}},
			"claude-cli": {Style: "cli", Preset: "claude"},
			"openai":     {BaseURL: "https://api.openai.com/v1", Style: "openai", Model: "gpt-4o-mini", KeyEnv: "OPENAI_API_KEY"},
		},
	}
	if err := saveConfig(homeDir, cfg); err != nil {
		t.Fatal(err)
	}
	deps := initDeps{
		lookPath: func(bin string) (string, error) {
			if bin == "claude" {
				return "/usr/local/bin/claude", nil
			}
			return "", fmt.Errorf("missing")
		},
		probeModels: probeOpenAIModels,
	}
	var outBuf, errBuf bytes.Buffer
	code := runDoctor(nil, IO{
		Stdout: &outBuf,
		Stderr: &errBuf,
		Env: func(k string) string {
			if k == "ASKX_HOME" {
				return homeDir
			}
			if k == "OPENAI_API_KEY" {
				return "set"
			}
			return ""
		},
	}, deps)
	if code != ExitOK {
		t.Fatalf("expected healthy doctor ExitOK, got %d stdout=%s", code, outBuf.String())
	}

	// 2. Failing checks: unreachable local server, missing binary, unset key_env, missing mcp_config
	cfgBad := &Config{
		DefaultProfile: "bad-local",
		Profiles: map[string]*Profile{
			"bad-local":  {BaseURL: "http://127.0.0.1:1/v1", Style: "openai", Model: "m"},
			"bad-acp":    {Style: "acp", Preset: "devin"},
			"bad-hosted": {BaseURL: "https://api.openai.com/v1", Style: "openai", Model: "gpt-4o-mini", KeyEnv: "UNSET_KEY_XYZ", McpConfig: filepath.Join(homeDir, "nope.json")},
		},
	}
	if err := saveConfig(homeDir, cfgBad); err != nil {
		t.Fatal(err)
	}
	outBuf.Reset()
	depsFail := initDeps{
		lookPath: func(string) (string, error) { return "", fmt.Errorf("not found") },
		probeModels: func(context.Context, string) ([]string, error) {
			return nil, fmt.Errorf("connection refused")
		},
	}
	code = runDoctor(nil, IO{
		Stdout: &outBuf,
		Stderr: &errBuf,
		Env: func(k string) string {
			if k == "ASKX_HOME" {
				return homeDir
			}
			return ""
		},
	}, depsFail)
	if code != ExitConfig {
		t.Fatalf("expected failing doctor ExitConfig, got %d stdout=%s", code, outBuf.String())
	}
	var rep struct {
		Healthy bool          `json:"healthy"`
		Checks  []doctorCheck `json:"checks"`
	}
	if err := json.Unmarshal(outBuf.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal doctor output: %v (%s)", err, outBuf.String())
	}
	if rep.Healthy || len(rep.Checks) != 3 {
		t.Fatalf("unexpected doctor report: %#v", rep)
	}
	for _, c := range rep.Checks {
		if c.OK || len(c.Problems) == 0 || c.Fix == "" {
			t.Fatalf("expected failed check with problem + fix hint, got %#v", c)
		}
	}
}
