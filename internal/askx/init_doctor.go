package askx

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type initDeps struct {
	lookPath    func(string) (string, error)
	probeModels func(ctx context.Context, baseURL string) ([]string, error)
	ollamaURL   string // Ollama's OpenAI-compatible endpoint
	localURL    string // llama.cpp, vLLM and the like
	// hosts puts the skill and the agents into the coding agents on the machine; nil does not
	hosts func(IO) (done, gone []string, code int, err error)
}

func defaultInitDeps() initDeps {
	return initDeps{
		lookPath:    exec.LookPath,
		probeModels: probeOpenAIModels,
		ollamaURL:   "http://127.0.0.1:11434/v1",
		localURL:    "http://127.0.0.1:8080/v1",
		hosts:       installHosts,
	}
}

func probeOpenAIModels(ctx context.Context, baseURL string) ([]string, error) {
	c := &http.Client{Timeout: 1500 * time.Millisecond}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/models", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	var ids []string
	for _, m := range body.Data {
		if m.ID != "" {
			ids = append(ids, m.ID)
		}
	}
	return ids, nil
}

type cliProbe struct {
	bin     string
	name    string
	profile *Profile
}

// defaultCLIProbes lists the agent CLIs init can find on the machine, as profiles of a text
// provider each.
func defaultCLIProbes() []cliProbe {
	text := func(provider, description string, fallback ...string) *Profile {
		return &Profile{Does: DoesText, Provider: provider, Description: description, Fallback: fallback}
	}
	devin := text("devin", "Devin native wire; askx owns the tools. Falls back to devin-acp.", "devin-acp")
	devin.Model = "swe-2-1-medium"
	return []cliProbe{
		{"devin", "devin", devin},
		{"devin", "devin-acp", text("devin-acp", "Devin CLI over ACP; askx keeps MCP, skills and policy.")},
		{"devin", "devin-cli", text("devin-cli", "Devin CLI one-shot; devin runs its own tools. Falls back to devin-acp.", "devin-acp")},
		{"freehand", "freehand-acp", text("freehand-acp", "Freehand over ACP.")},
		{"opencode", "opencode-acp", text("opencode-acp", "OpenCode over ACP.")},
		{"claude", "claude-cli", text("claude-cli", "Claude CLI one-shot.")},
		{"copilot", "copilot-cli", text("copilot-cli", "Copilot CLI one-shot.")},
		{"gemini", "gemini-cli", text("gemini-cli", "Gemini CLI one-shot.")},
		{"codex", "codex-cli", text("codex-cli", "Codex CLI one-shot (codex exec, read-only sandbox).")},
		{"grok", "grok-acp", text("grok-acp", "Grok over ACP.")},
	}
}

// initCmd is askx init: write the first config by finding what is on the machine, and give the
// coding agents found there the askx skill, as askx install does.
func initCmd(args []string, o IO) int {
	if len(args) > 0 {
		return fail(o, ExitUsage, "askx init takes no arguments")
	}
	return runInit(o, defaultInitDeps())
}

func runInit(o IO, deps initDeps) int {
	h := home(o.Env)
	cfg := &Config{Profiles: map[string]*Profile{}}
	if _, err := os.Stat(configPath(h)); err == nil {
		c, err := loadConfig(h)
		if err != nil {
			return fail(o, ExitConfig, "%v", err)
		}
		cfg = c
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lookup := envLookup(o.Env, loadEnvFiles(o.Env))

	type candidate struct {
		name    string
		profile *Profile
	}
	var found []candidate

	// 1. local OpenAI-compatible servers (Ollama; llama.cpp, vLLM)
	for _, l := range []struct{ name, url, note string }{
		{"ollama", deps.ollamaURL, "Ollama on this machine"},
		{"local", deps.localURL, "a local OpenAI-compatible server"},
	} {
		if models, err := deps.probeModels(ctx, l.url); err == nil && len(models) > 0 {
			found = append(found, candidate{l.name, &Profile{Does: DoesText, Provider: "openai", URL: l.url, Model: models[0], Description: l.note}})
		}
	}
	// 2. agent CLIs on the PATH (exec.LookPath covers .exe and .cmd on Windows)
	for _, cp := range defaultCLIProbes() {
		if _, err := deps.lookPath(cp.bin); err == nil {
			p := *cp.profile
			found = append(found, candidate{cp.name, &p})
		}
	}
	// 3. the usual API key variables: only the variable's name is stored
	if lookup("OPENAI_API_KEY") != "" {
		found = append(found, candidate{"openai", &Profile{Does: DoesText, Provider: "openai", URL: "https://api.openai.com/v1",
			Model: "gpt-4o-mini", KeyEnv: "OPENAI_API_KEY", Description: "OpenAI, from OPENAI_API_KEY"}})
	}
	if lookup("ANTHROPIC_API_KEY") != "" {
		found = append(found, candidate{"anthropic", &Profile{Does: DoesText, Provider: "anthropic",
			Model: "claude-haiku-4-5", KeyEnv: "ANTHROPIC_API_KEY", Description: "Anthropic, from ANTHROPIC_API_KEY"}})
	}
	if len(found) == 0 && len(cfg.Profiles) == 0 {
		found = append(found, candidate{"local", &Profile{Does: DoesText, Provider: "openai", URL: "http://127.0.0.1:8080/v1",
			Model: "local", Description: "starter profile for a local server; edit it with askx config set profiles.local.url URL"}})
	}

	added, kept := []string{}, []string{}
	err := editConfig(h, func(root *yaml.Node) error {
		ps, err := ensureMap(root, "profiles")
		if err != nil {
			return err
		}
		for _, c := range found {
			if _, exists := cfg.Profiles[c.name]; exists {
				kept = append(kept, c.name)
				continue
			}
			n, err := profileNode(c.profile)
			if err != nil {
				return err
			}
			mapSet(ps, c.name, n)
			added = append(added, c.name)
		}
		if cfg.Defaults.Text == "" && len(found) > 0 {
			ds, err := ensureMap(root, "defaults")
			if err != nil {
				return err
			}
			mapSet(ds, "text", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: found[0].name})
		}
		return nil
	})
	if err != nil {
		return failEdit(o, err)
	}
	after, err := loadConfig(h)
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	res := map[string]any{
		"status": "ok", "config": configPath(h), "defaults": after.Defaults,
		"added": added, "kept": kept, "total": len(after.Profiles),
	}
	if deps.hosts != nil && lookup(noHostsEnv) == "" {
		done, _, _, err := deps.hosts(o)
		res["installed"] = done
		if err != nil { // the config is written and works; askx install says the same and exits non-zero
			res["install_error"] = err.Error()
		}
	}
	return out(o, res)
}

type doctorCheck struct {
	Profile  string   `json:"profile"`
	Does     string   `json:"does"`
	Provider string   `json:"provider"`
	OK       bool     `json:"ok"`
	Problems []string `json:"problems,omitempty"`
	Fix      string   `json:"fix,omitempty"`
}

// mediaBinaries are the commands the CLI media providers run.
var mediaBinaries = map[string]string{"grok-cli": "grok", "codex-cli": "codex", "agy-cli": "agy"}

// presetBinary is the command a preset adapter runs when the profile names none.
var presetBinary = map[string]string{
	"devin": "devin", "opencode": "opencode", "claude": "claude", "copilot": "copilot",
	"gemini": "gemini", "freehand": "freehand", "codex": "codex",
}

// checkProfile looks at one profile without calling the provider: the binary or credential it
// needs, the endpoint when it is local, the MCP file and the skills directories.
func checkProfile(ctx context.Context, name string, p *Profile, lookup func(string) string, deps initDeps) doctorCheck {
	dc := doctorCheck{Profile: name, Does: p.Does, Provider: p.Provider, OK: true}
	problem := func(msg, fix string) {
		dc.OK = false
		dc.Problems = append(dc.Problems, msg)
		if dc.Fix == "" {
			dc.Fix = fix
		}
	}
	missingKey := func() {
		if p.KeyEnv != "" && lookup(p.KeyEnv) == "" {
			problem(fmt.Sprintf("env var %s is not set", p.KeyEnv),
				fmt.Sprintf("export %s=... or run under: sec run %s -- askx ...", p.KeyEnv, p.KeyEnv))
		}
	}
	binary := func(bin string) {
		if bin == "" {
			return
		}
		if filepath.IsAbs(bin) {
			if _, err := os.Stat(bin); err != nil {
				problem(fmt.Sprintf("command %q not found: %v", bin, err), "check command in askx.yaml")
			}
		} else if _, err := deps.lookPath(bin); err != nil {
			problem(fmt.Sprintf("binary %q not found on PATH", bin), fmt.Sprintf("install %s or give its full path as command", bin))
		}
	}

	switch p.Does {
	case DoesText:
		b := backendOf(p, lookup)
		switch b.Style {
		case "devin":
			key, _, keyErr := loadDevinCredentials()
			if keyErr != nil && key == "" && lookup("WINDSURF_API_KEY") == "" && (p.KeyEnv == "" || lookup(p.KeyEnv) == "") {
				problem("no Devin credential found", `run "devin /login" once, or set WINDSURF_API_KEY`)
			}
		case "cli", "acp":
			binary(firstNonEmpty(b.Command, presetBinary[b.Preset]))
		default:
			if u, err := url.Parse(b.BaseURL); err != nil || u.Scheme == "" || u.Host == "" {
				problem(fmt.Sprintf("invalid url %q", b.BaseURL), fmt.Sprintf("askx config set profiles.%s.url https://...", name))
			} else if isLocalHost(u.Hostname()) {
				if _, err := deps.probeModels(ctx, b.BaseURL); err != nil {
					problem(fmt.Sprintf("local endpoint %s unreachable: %v", b.BaseURL, err), "start the local server (e.g. ollama serve) or update url")
				}
			}
			missingKey()
		}
		if p.MCP != "" {
			if _, err := os.Stat(expandPath(p.MCP, lookup)); err != nil {
				problem(fmt.Sprintf("mcp %q not found", p.MCP), fmt.Sprintf("create %s or update mcp", p.MCP))
			}
		}
		for _, sd := range p.Skills {
			if st, err := os.Stat(expandPath(sd, lookup)); err != nil || !st.IsDir() {
				problem(fmt.Sprintf("skills directory %q not found", sd), fmt.Sprintf("create %s or update skills", sd))
			}
		}
	case DoesDecision:
		// A classifier reads its key from the process environment, as ToolNexus does, so a key
		// that is only in an .env file is not found by a call: doctor must not say it is.
		if key := decisionKeyEnv(p); key != "" && os.Getenv(key) == "" {
			problem(fmt.Sprintf("env var %s is not set in the process environment", key),
				fmt.Sprintf("export %s=... or run under: sec run %s -- askx ...", key, key))
		}
	default:
		// an image or a video: the CLI it runs, or the key its client reads, which is the variable
		// the client names when the profile names none (media.go)
		if bin := mediaBinaries[p.Provider]; bin != "" {
			binary(bin)
		} else if env := mediaKeyEnvOf(p); env != "" && lookup(env) == "" {
			problem(fmt.Sprintf("env var %s is not set", env),
				fmt.Sprintf("export %s=... or run under: sec run %s -- askx ...", env, env))
		}
	}
	return dc
}

// expandPath expands ${VAR} and a leading ~ in a config path.
func expandPath(s string, lookup func(string) string) string {
	return expandConfigPath(s, lookup)
}

// doctorCmd is askx doctor: check every profile without calling a hosted provider (a local
// endpoint is asked whether it answers).
func doctorCmd(args []string, o IO) int {
	if len(args) > 0 {
		return fail(o, ExitUsage, "askx doctor takes no arguments; askx profile test NAME makes a live call")
	}
	return runDoctor(o, defaultInitDeps())
}

func runDoctor(o IO, deps initDeps) int {
	h := home(o.Env)
	cfg, err := loadConfig(h)
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	if len(cfg.Profiles) == 0 {
		return fail(o, ExitConfig, "no profiles in %s; run: askx init", configPath(h))
	}
	lookup := envLookup(o.Env, loadEnvFiles(o.Env))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	checks := make([]doctorCheck, 0, len(cfg.Profiles))
	allOK := true
	for _, name := range cfg.names() {
		dc := checkProfile(ctx, name, cfg.Profiles[name], lookup, deps)
		allOK = allOK && dc.OK
		checks = append(checks, dc)
	}
	status, code := "ok", ExitOK
	if !allOK {
		status, code = "error", ExitConfig
	}
	return out2(o, map[string]any{
		"status": status, "healthy": allOK, "config": configPath(h), "checks": checks,
	}, code)
}

func isLocalHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}
