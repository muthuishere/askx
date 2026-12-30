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
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type initDeps struct {
	lookPath    func(string) (string, error)
	probeModels func(ctx context.Context, baseURL string) ([]string, error)
	ollamaURL   string // Ollama's OpenAI-compatible endpoint
	localURL    string // llama.cpp, vLLM and the like
	// secNames lists the names of the keys sec holds, never a value; nil when sec is not used
	secNames func(IO) map[string]bool
	// hosts puts the skill and the agents into the coding agents on the machine; nil does not
	hosts func(IO) (hostsDone, error)
	// try makes one small call with each profile; nil adds what is found without one
	try func(o IO, profiles map[string]*Profile, env []string) (map[string]liveResult, error)
}

func defaultInitDeps() initDeps {
	return initDeps{
		lookPath:    exec.LookPath,
		probeModels: probeOpenAIModels,
		ollamaURL:   "http://127.0.0.1:11434/v1",
		localURL:    "http://127.0.0.1:8080/v1",
		secNames:    secNames,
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
// coding agents found there the askx skill and the agents.
func initCmd(args []string, o IO) int {
	deps := defaultInitDeps()
	if o.Self != "" {
		deps.try = tryProfiles
	}
	switch {
	case len(args) == 1 && args[0] == "--no-test":
		deps.try = nil
	case len(args) == 1 && (args[0] == "-h" || args[0] == "--help"):
		fmt.Fprintln(o.Stdout, "askx init [--no-test | --hosts]\n  Finds local servers, agent CLIs and keys, tries each with one small call and adds what answers\n  to askx.yaml. --no-test makes no calls. Then adds the askx skill and your agents to the\n  coding agents it finds, unless ASKX_NO_HOSTS is set. --hosts does only that.")
		return ExitOK
	case len(args) == 1 && args[0] == "--hosts": // the first install: askx.yaml is left for askx init
		done, err := installHosts(o)
		if err != nil {
			return fail(o, ExitIO, "%v", err)
		}
		m := map[string]any{"status": "ok"}
		done.report(m, nil)
		return out(o, m)
	case len(args) > 0:
		return fail(o, ExitUsage, "usage: askx init [--no-test | --hosts]")
	}
	return runInit(o, deps)
}

// starterProfile is what init writes when it finds nothing, so there is a profile to edit.
func starterProfile() *Profile {
	return &Profile{Does: DoesText, Provider: "openai", URL: "http://127.0.0.1:8080/v1",
		Model: "local", Description: "starter profile for a local server; edit it with askx config set profiles.local.url URL"}
}

// sameProfile reports whether two profiles would be written the same way.
func sameProfile(a, b *Profile) bool {
	x, errx := yaml.Marshal(a)
	y, erry := yaml.Marshal(b)
	return errx == nil && erry == nil && string(x) == string(y)
}

// sameCall reports whether two profiles do the same with the same model, endpoint and key. The name,
// the description and settings such as a timeout do not matter.
func sameCall(a, b *Profile) bool {
	model := func(p *Profile) string {
		if p.Model == "" && p.Provider == providerGemini {
			return geminiModel
		}
		return p.Model
	}
	url := func(p *Profile) string {
		if p.URL == "" && p.Provider == providerGemini {
			return geminiBaseURL
		}
		return strings.TrimRight(p.URL, "/")
	}
	return a.Does == b.Does && a.Provider == b.Provider && model(a) == model(b) && url(a) == url(b) && profileKeyEnv(a) == profileKeyEnv(b)
}

// runInit can be run any number of times. It adds what is new on the machine, puts right what it can
// (fixed says what) and never changes a profile the person wrote or edited. With nothing new, it
// changes no file.
func runInit(o IO, deps initDeps) int {
	h := home(o.Env)
	fixed := []string{}
	cfg := &Config{Profiles: map[string]*Profile{}}
	if _, err := os.Stat(configPath(h)); err == nil {
		c, err := loadConfig(h)
		if err != nil { // a name that leads nowhere is put right; anything else is for the person
			var dropped []string
			if ferr := editConfig(h, func(root *yaml.Node) error { dropped = dropDangling(root); return nil }); ferr != nil || len(dropped) == 0 {
				return fail(o, ExitConfig, "%v", err)
			}
			fixed = append(fixed, dropped...)
			if c, err = loadConfig(h); err != nil {
				return fail(o, ExitConfig, "%v", err)
			}
		}
		cfg = c
	}

	// the starter, as init wrote it, is a place holder and not a choice
	starter := cfg.Profiles["local"] != nil && sameProfile(cfg.Profiles["local"], starterProfile())
	// mine is the profile the person has under that name
	mine := func(name string) *Profile {
		if name == "local" && starter {
			return nil
		}
		return cfg.Profiles[name]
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
	// 3. the usual API key variables, set or held by sec: only the variable's name is stored
	var held map[string]bool
	if deps.secNames != nil {
		held = deps.secNames(o)
	}
	has := func(env string) bool { return lookup(env) != "" || held[env] }
	if has("OPENAI_API_KEY") {
		found = append(found, candidate{"openai", &Profile{Does: DoesText, Provider: "openai", URL: "https://api.openai.com/v1",
			Model: "gpt-4o-mini", KeyEnv: "OPENAI_API_KEY", Description: "OpenAI, from OPENAI_API_KEY"}})
	}
	if has("ANTHROPIC_API_KEY") {
		found = append(found, candidate{"anthropic", &Profile{Does: DoesText, Provider: "anthropic",
			Model: "claude-haiku-4-5", KeyEnv: "ANTHROPIC_API_KEY", Description: "Anthropic, from ANTHROPIC_API_KEY"}})
	}
	if has(geminiKeyEnv) {
		found = append(found, candidate{"gemini-decision", &Profile{Does: DoesDecision, Provider: providerGemini,
			Model: geminiModel, KeyEnv: geminiKeyEnv, Description: "Gemini Decision 2: yes or no about text, images, audio, video and PDFs"}})
	}
	// what the person has under a name of their own is not new
	for i, c := range found {
		if mine(c.name) != nil {
			continue
		}
		for _, n := range cfg.names() {
			if p := mine(n); p != nil && sameCall(p, c.profile) {
				found[i] = candidate{n, &Profile{Does: p.Does}} // kept as it is
				break
			}
		}
	}
	// 4. one small call to each new one: only what answers is added
	failed := map[string]string{}
	if deps.try != nil {
		fresh, env := map[string]*Profile{}, []string{}
		for _, c := range found {
			if mine(c.name) != nil {
				continue
			}
			fresh[c.name] = c.profile
			if k := profileKeyEnv(c.profile); k != "" && os.Getenv(k) == "" && lookup(k) != "" {
				env = append(env, k+"="+lookup(k)) // from an .env file the scratch home does not have
			}
		}
		if len(fresh) > 0 {
			if o.Stderr != nil {
				fmt.Fprintf(o.Stderr, "askx: testing %d profiles with one small call each; this can take a minute (askx init --no-test skips it)\n", len(fresh))
			}
			results, err := deps.try(o, fresh, env)
			if err != nil {
				return fail(o, ExitIO, "%v", err)
			}
			works := found[:0]
			for _, c := range found {
				if r, tested := results[c.name]; tested && !r.OK {
					failed[c.name] = r.Error
					continue
				}
				works = append(works, c)
			}
			found = works
		}
	}
	// what each name does once this run is over: the person's profile wins over one that was found
	does := map[string]string{}
	for _, c := range found {
		does[c.name] = c.profile.Does
	}
	for name, p := range cfg.Profiles {
		if name != "local" || !starter || does[name] == "" {
			does[name] = p.Does
		}
	}
	// a fallback that is not there, did not answer or does something else is not one
	usable := func(p *Profile, there func(string) bool) *Profile {
		cp := *p
		cp.Fallback = nil
		for _, n := range p.Fallback {
			if there(n) {
				cp.Fallback = append(cp.Fallback, n)
			}
		}
		return &cp
	}
	if len(found) == 0 && len(cfg.Profiles) == 0 {
		found = append(found, candidate{"local", starterProfile()})
		does["local"] = DoesText
	}

	added, kept := []string{}, []string{}
	err := editConfig(h, func(root *yaml.Node) error {
		ps, err := ensureMap(root, "profiles")
		if err != nil {
			return err
		}
		for _, c := range found {
			now := usable(c.profile, func(n string) bool { return does[n] == c.profile.Does })
			had := mine(c.name)
			if had == nil && mapGet(ps, c.name) != nil && !(c.name == "local" && starter) {
				had = now // another askx added it since this one read the config
			}
			if had != nil {
				kept = append(kept, c.name)
				// init left out a fallback that did not work then and does now
				then := usable(c.profile, func(n string) bool { return cfg.Profiles[n] != nil && cfg.Profiles[n].Does == c.profile.Does })
				if had == now || len(now.Fallback) == len(then.Fallback) || !sameProfile(had, then) {
					continue
				}
				fixed = append(fixed, fmt.Sprintf("profiles.%s has its fallback %s again", c.name, strings.Join(now.Fallback, ", ")))
			} else {
				added = append(added, c.name)
			}
			n, err := profileNode(now)
			if err != nil {
				return err
			}
			mapSet(ps, c.name, n)
		}
		for _, d := range []string{DoesText, DoesDecision} {
			name := ""
			for _, c := range found {
				if c.profile.Does == d && does[c.name] == d {
					name = c.name
					break
				}
			}
			if name == "" { // nothing found: the only one the person has, if there is one
				var have []string
				for _, n := range cfg.names() {
					if cfg.Profiles[n].Does == d {
						have = append(have, n)
					}
				}
				if len(have) == 1 {
					name = have[0]
				}
			}
			was := cfg.defaultFor(d)
			placeholder := d == DoesText && was == "local" && starter && !slices.Contains(added, "local")
			if name == "" || name == was || was != "" && !placeholder {
				continue
			}
			ds, err := ensureMap(root, "defaults")
			if err != nil {
				return err
			}
			if v := mapGet(ds, d); v != nil && v.Value != was { // set by another askx meanwhile
				continue
			}
			mapSet(ds, d, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name})
			if placeholder {
				fixed = append(fixed, fmt.Sprintf("defaults.%s is %s; it was the starter profile, which nothing answered", d, name))
			}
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
	if len(fixed) > 0 {
		res["fixed"] = fixed
	}
	if len(failed) > 0 { // found on the machine, but the test call did not work
		res["not_added"] = failed
	}
	if deps.hosts != nil && lookup(noHostsEnv) == "" {
		if added, err := addOps(h); err != nil {
			fmt.Fprintln(o.Stderr, "askx: init: the agent "+opsAgent+" could not be added:", err)
		} else if added {
			res["agent_added"] = opsAgent
		}
		done, err := deps.hosts(o)
		done.report(res, err) // the config is written and works either way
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
	// Live is the test call of askx doctor --live
	Live *liveResult `json:"live,omitempty"`
	Key  string      `json:"key,omitempty"` // sec, when the key is not set here and sec holds it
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
func checkProfile(ctx context.Context, name string, p *Profile, lookup func(string) string, held map[string]bool, deps initDeps) doctorCheck {
	dc := doctorCheck{Profile: name, Does: p.Does, Provider: p.Provider, OK: true}
	problem := func(msg, fix string) {
		dc.OK = false
		dc.Problems = append(dc.Problems, msg)
		if dc.Fix == "" {
			dc.Fix = fix
		}
	}
	// key checks the variable a call reads the key from: here, or in sec, where the call gets it
	key := func(env string, set bool) {
		if env == "" || set {
			return
		}
		for _, k := range keysFor(lookup, p) {
			if k.env == env && held[k.secret] {
				dc.Key = "sec"
				return
			}
		}
		fix := fmt.Sprintf("export %s=... or store it: sec set %s", env, env)
		if p.secRef != "" {
			fix = "check the name with: sec ls"
		}
		problem(noKey(p, name, env), fix)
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
			key(p.KeyEnv, lookup(p.KeyEnv) != "")
		}
		if p.MCP != "" {
			path := expandPath(p.MCP, lookup)
			if _, err := os.Stat(path); err != nil {
				problem(fmt.Sprintf("mcp %q not found", p.MCP), fmt.Sprintf("create %s or update mcp", p.MCP))
			} else if err := checkMcpFile(path); err != nil { // a call with this profile is refused too
				problem(err.Error(), fmt.Sprintf("correct %s", p.MCP))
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
		env := decisionKeyEnv(p)
		key(env, os.Getenv(env) != "")
	default:
		// an image or a video: the CLI it runs, or the key its client reads, which is the variable
		// the client names when the profile names none (media.go)
		if bin := mediaBinaries[p.Provider]; bin != "" {
			binary(bin)
		} else {
			env := mediaKeyEnvOf(p)
			key(env, lookup(env) != "")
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
	live := len(args) == 1 && args[0] == "--live"
	if len(args) > 0 && !live {
		return fail(o, ExitUsage, "usage: askx doctor [--live]; --live makes one small call with each profile")
	}
	return runDoctor(o, defaultInitDeps(), live)
}

func runDoctor(o IO, deps initDeps, live bool) int {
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

	var held map[string]bool
	if deps.secNames != nil {
		held = deps.secNames(o)
	}
	checks := make([]doctorCheck, 0, len(cfg.Profiles))
	allOK := true
	for _, name := range cfg.names() {
		dc := checkProfile(ctx, name, cfg.Profiles[name], lookup, held, deps)
		allOK = allOK && dc.OK
		checks = append(checks, dc)
	}
	if live && o.Self != "" {
		var names []string
		for _, dc := range checks { // an image or a video is paid for, so none is made to test one
			if dc.OK && (dc.Does == DoesText || dc.Does == DoesDecision) {
				names = append(names, dc.Profile)
			}
		}
		fmt.Fprintf(o.Stderr, "askx: testing %d profiles with one small call each; this can take a minute\n", len(names))
		results := testLive(o, h, names)
		for i, dc := range checks {
			r, tested := results[dc.Profile]
			if !tested {
				continue
			}
			checks[i].Live = &r
			if !r.OK {
				checks[i].OK, allOK = false, false
				checks[i].Problems = append(checks[i].Problems, "the test call failed: "+r.Error)
			}
		}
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
