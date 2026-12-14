package askx

import (
	"sort"

	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	tn "github.com/muthuishere/toolnexus/golang"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type initDeps struct {
	lookPath    func(string) (string, error)
	probeModels func(ctx context.Context, baseURL string) ([]string, error)
	signedIn    func(ctx context.Context, profile string) (ok, known bool)
}

func defaultInitDeps() initDeps {
	return initDeps{
		lookPath:    exec.LookPath,
		probeModels: probeOpenAIModels,
		signedIn:    cliSignedIn,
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

// initCmd: askx init [--force] [--ollama-url URL] [--local-url URL]
func initCmd(args []string, o IO) int {
	return runInit(args, o, defaultInitDeps())
}

func runInit(args []string, o IO, deps initDeps) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(o.Stderr)
	force := fs.Bool("force", false, "overwrite existing discovered profile entries")
	yes := fs.Bool("yes", false, "non-interactive (default; accepted for compatibility)")
	ollamaURL := fs.String("ollama-url", defaultOllamaURL, "Ollama OpenAI-compatible base URL to probe")
	localURL := fs.String("local-url", defaultLocalURL, "local OpenAI-compatible server URL to probe")
	if err := fs.Parse(args); err != nil {
		return fail(o, ExitUsage, "%v", err)
	}
	_ = yes

	h := home(o.Env)
	_, yErr := os.Stat(filepath.Join(h, "profiles.yaml"))
	_, jErr := os.Stat(filepath.Join(h, "config.json"))
	fresh := errors.Is(yErr, os.ErrNotExist) && errors.Is(jErr, os.ErrNotExist)

	var cfg *Config
	if fresh {
		cfg = &Config{Profiles: map[string]*Profile{}}
	} else {
		var err error
		cfg, err = loadConfig(h)
		if err != nil {
			return fail(o, ExitConfig, "%v", err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	lookup := envLookup(o.Env, loadEnvFiles(o.Env))

	found := discover(ctx, lookup, deps, *ollamaURL, *localURL)

	added := []string{}
	kept := []string{}
	for _, c := range found {
		if _, exists := cfg.Profiles[c.name]; exists && !*force {
			kept = append(kept, c.name)
			continue
		}
		cfg.Profiles[c.name] = c.profile
		added = append(added, c.name)
	}

	if len(cfg.Profiles) == 0 {
		// Nothing discovered on this machine — keep a clean default template.
		cfg = seedConfig()
	} else if cfg.DefaultProfile == "" || cfg.Profiles[cfg.DefaultProfile] == nil {
		if name, _ := pickDefault(ctx, found, deps); name != "" {
			cfg.DefaultProfile = name
		} else {
			cfg.DefaultProfile = cfg.names()[0]
		}
	}

	if err := saveConfig(h, cfg); err != nil {
		return fail(o, ExitIO, "%v", err)
	}
	return out(o, map[string]any{
		"status":  "ok",
		"config":  filepath.Join(h, "profiles.yaml"),
		"default": cfg.DefaultProfile,
		"added":   added,
		"kept":    kept,
		"total":   len(cfg.Profiles),
		"roles":   roleNames(h),
	})
}

// discover lists the AIs on this machine: local model servers, agent CLIs and API keys.
func discover(ctx context.Context, lookup func(string) string, deps initDeps, ollamaURL, localURL string) []candidate {
	var found []candidate

	// 1. Local OpenAI-compatible servers (Ollama, llama.cpp/vLLM)
	if models, err := deps.probeModels(ctx, ollamaURL); err == nil && firstChatModel(models) != "" {
		found = append(found, candidate{"ollama", &Profile{
			BaseURL: ollamaURL,
			Style:   "openai",
			Model:   firstChatModel(models),
			Note:    "auto-discovered Ollama endpoint",
		}})
	}
	if models, err := deps.probeModels(ctx, localURL); err == nil && firstChatModel(models) != "" {
		found = append(found, candidate{"local", &Profile{
			BaseURL: localURL,
			Style:   "openai",
			Model:   firstChatModel(models),
			Note:    "auto-discovered local OpenAI-compatible endpoint",
		}})
	}

	// 2. Installed local agent CLIs (works on Windows .exe/.cmd, Linux, macOS via exec.LookPath)
	for _, cp := range defaultCLIProbes() {
		if _, err := deps.lookPath(cp.bin); err == nil {
			p := *cp.profile
			found = append(found, candidate{cp.name, &p})
		}
	}

	// 3. Standard API key env vars (stores key_env NAME only, never raw values)
	if lookup("OPENAI_API_KEY") != "" {
		found = append(found, candidate{"openai", &Profile{
			BaseURL: "https://api.openai.com/v1",
			Style:   "openai",
			Model:   "gpt-4o-mini",
			KeyEnv:  "OPENAI_API_KEY",
			Note:    "auto-discovered from OPENAI_API_KEY",
		}})
	}
	if lookup("ANTHROPIC_API_KEY") != "" {
		found = append(found, candidate{"anthropic", &Profile{
			BaseURL: "https://api.anthropic.com",
			Style:   "anthropic",
			Model:   "claude-haiku-5-5",
			KeyEnv:  "ANTHROPIC_API_KEY",
			Note:    "auto-discovered from ANTHROPIC_API_KEY",
		}})
	}
	return found
}

type doctorCheck struct {
	Profile  string   `json:"profile"`
	Style    string   `json:"style"`
	OK       bool     `json:"ok"`
	Problems []string `json:"problems,omitempty"`
	Fix      string   `json:"fix,omitempty"`
}

// doctorCmd: askx doctor
func doctorCmd(args []string, o IO) int {
	return runDoctor(args, o, defaultInitDeps())
}

func runDoctor(args []string, o IO, deps initDeps) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(o.Stderr)
	liveFlag := fs.Bool("live", false, "run a live probe for style devin (opt-in; uses a little quota)")
	if err := fs.Parse(args); err != nil {
		return fail(o, ExitUsage, "%v", err)
	}
	live := *liveFlag || truthyEnv(o.Env("ASKX_DOCTOR_LIVE"))

	h := home(o.Env)
	cfg, err := loadConfig(h)
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	lookup := envLookup(o.Env, loadEnvFiles(o.Env))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	liveCtx, liveCancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer liveCancel()

	checks := make([]doctorCheck, 0, len(cfg.Profiles))
	allOK := true

	for _, name := range cfg.names() {
		rawP := *cfg.Profiles[name]
		p := rawP
		expandVal(&p.BaseURL, lookup)
		expandVal(&p.Model, lookup)
		expandVal(&p.Token, lookup)
		expandVal(&p.Command, lookup)
		expandVal(&p.McpConfig, lookup)
		for i := range p.SkillsDirs {
			expandVal(&p.SkillsDirs[i], lookup)
		}
		style := strings.ToLower(firstNonEmpty(p.Style, "openai"))
		label := style
		p.Style = style
		normalizeStyle(&p)
		style = p.Style

		dc := doctorCheck{Profile: name, Style: label, OK: true}
		addProb := func(msg, fix string) {
			dc.OK = false
			dc.Problems = append(dc.Problems, msg)
			if dc.Fix == "" && fix != "" {
				dc.Fix = fix
			}
		}

		if p.Type == typeJev {
			if err := validateJevProfile(name, p); err != nil {
				addProb(err.Error(), "askx profile edit "+name+" --style typesafe|cloudflare --base-url URL")
			}
			if p.KeyEnv != "" && lookup(p.KeyEnv) == "" {
				addProb(fmt.Sprintf("env var %s is not set", p.KeyEnv), fmt.Sprintf("export %s=... or run under: sec run %s -- askx jev ...", p.KeyEnv, p.KeyEnv))
			}
			if !dc.OK {
				allOK = false
			}
			checks = append(checks, dc)
			continue
		}
		if isAdapterStyle(style) {
			if err := validateAdapterProfile(name, p); err != nil {
				addProb(err.Error(), fmt.Sprintf("askx profile edit %s --preset <name> or --command <bin>", name))
			} else if style == "devin" {
				key, _, keyErr := loadDevinCredentials()
				if keyErr != nil && key == "" && lookup("WINDSURF_API_KEY") == "" && p.KeyEnv == "" && p.Token == "" {
					addProb("no Devin credential found", `run "devin /login" once, or set WINDSURF_API_KEY`)
				} else if live {
					pp := p
					if pp.Token == "" && pp.KeyEnv != "" {
						if v := lookup(pp.KeyEnv); v != "" {
							pp.Token = v
						}
					}
					if perr := probeDevin(liveCtx, pp); perr != nil {
						addProb("live probe failed: "+perr.Error(), `run "devin auth" once, or set WINDSURF_API_SERVER_URL`)
					}
				}
			} else {
				bin := adapterBinary(p)
				if bin != "" {
					if filepath.IsAbs(bin) {
						if _, err := os.Stat(bin); err != nil {
							addProb(fmt.Sprintf("command %q not found: %v", bin, err), "check command path in profiles.yaml")
						}
					} else if _, err := deps.lookPath(bin); err != nil {
						addProb(fmt.Sprintf("binary %q not found on PATH", bin), fmt.Sprintf("install %s or set --command to its full path", bin))
					}
				}
			}
		} else {
			if p.BaseURL == "" {
				addProb("missing base_url/endpoint", fmt.Sprintf("askx profile edit %s --base-url URL", name))
			} else if u, err := url.Parse(p.BaseURL); err != nil || u.Scheme == "" || u.Host == "" {
				addProb(fmt.Sprintf("invalid base_url %q", p.BaseURL), fmt.Sprintf("askx profile edit %s --base-url https://...", name))
			} else if isLocalHost(u.Hostname()) {
				if _, err := deps.probeModels(ctx, p.BaseURL); err != nil {
					addProb(fmt.Sprintf("local endpoint %s unreachable: %v", p.BaseURL, err), "start the local server (e.g. ollama serve) or update base_url")
				}
			}
			if p.Model == "" {
				addProb("missing model", fmt.Sprintf("askx profile edit %s --model MODEL", name))
			}
			if p.KeyEnv != "" {
				if looksLikeSecret(p.KeyEnv) {
					addProb("key_env looks like a secret value instead of an env var NAME", fmt.Sprintf("askx profile edit %s --key-env ENV_NAME", name))
				} else if lookup(p.KeyEnv) == "" {
					addProb(fmt.Sprintf("env var %s is not set", p.KeyEnv), fmt.Sprintf("export %s=... or run under: sec run %s -- askx ...", p.KeyEnv, p.KeyEnv))
				}
			}
			if rawP.Token != "" && strings.Contains(rawP.Token, "${") && p.Token == "" {
				addProb(fmt.Sprintf("token reference %s resolved empty", rawP.Token), "set the referenced env var or add it to ~/.env")
			}
		}

		if p.McpConfig != "" {
			if _, err := os.Stat(p.McpConfig); err != nil {
				addProb(fmt.Sprintf("mcp_config %q not found", p.McpConfig), fmt.Sprintf("create %s or update --mcp-config", p.McpConfig))
			}
		}
		for _, sd := range p.SkillsDirs {
			if sd == "" {
				continue
			}
			if st, err := os.Stat(sd); err != nil || !st.IsDir() {
				addProb(fmt.Sprintf("skills_dir %q not found", sd), fmt.Sprintf("create directory %s or update skills_dirs", sd))
			}
		}

		if err := validateCoreTools(name, p); err != nil {
			addProb(err.Error(), "set coretools to toolnexus, freehand, codemode, raw or native (cli only)")
		}
		if c := normCore(p); (c == CoreRaw || c == CoreNative) && (p.McpConfig != "" || len(p.SkillsDirs) > 0) {
			addProb("mcp_config and skills_dirs are ignored under coretools "+c, "remove them or use coretools toolnexus|freehand")
		}
		if !dc.OK {
			allOK = false
		}
		checks = append(checks, dc)
	}

	status := "ok"
	code := ExitOK
	if !allOK {
		status = "error"
		code = ExitConfig
	}
	var harnesses, warnings []string
	for _, hi := range tn.Harnesses() {
		harnesses = append(harnesses, hi.Name)
	}
	for n, pr := range cfg.Profiles {
		if pr != nil && normCore(*pr) == CoreNative {
			warnings = append(warnings, "profile "+n+": coretools native, askx policy and audit do not cover the provider's own agent")
		}
	}
	sort.Strings(warnings)
	b, _ := json.Marshal(map[string]any{
		"status":    status,
		"harnesses": harnesses,
		"warnings":  warnings,
		"healthy":   allOK,
		"config":    filepath.Join(h, "profiles.yaml"),
		"checks":    checks,
	})
	fmt.Fprintln(o.Stdout, string(b))
	return code
}

func adapterBinary(p Profile) string {
	if p.Command != "" {
		return p.Command
	}
	switch strings.ToLower(strings.TrimSpace(p.Preset)) {
	case "devin":
		return "devin"
	case "opencode":
		return "opencode"
	case "claude":
		return "claude"
	case "copilot":
		return "copilot"
	case "gemini":
		return "gemini"
	case "freehand":
		return "freehand"
	default:
		return ""
	}
}

func isLocalHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}
