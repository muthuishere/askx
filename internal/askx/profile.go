package askx

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
)

func out(o IO, v any) int {
	b, _ := json.Marshal(v)
	fmt.Fprintln(o.Stdout, string(b))
	return ExitOK
}

// profileCmd: list | show [NAME] | create NAME [flags] | edit NAME [flags] | remove NAME | use NAME
func profileCmd(args []string, o IO) int {
	h := home(o.Env)
	cfg, err := loadConfig(h)
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	if len(args) == 0 {
		args = []string{"list"}
	}
	verb, rest := args[0], args[1:]
	name := ""
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		name, rest = rest[0], rest[1:]
	}
	switch verb {
	case "sync":
		prune := false
		for _, a := range rest {
			if a == "--prune" {
				prune = true
			}
		}
		added, removed := syncProfiles(cfg, nil, prune)
		if len(added)+len(removed) > 0 {
			if err := saveConfig(h, cfg); err != nil {
				return fail(o, ExitIO, "%v", err)
			}
		}
		return out(o, map[string]any{"status": "ok", "added": added, "removed": removed, "total": len(cfg.Profiles)})
	case "list", "ls":
		type row struct {
			Name        string   `json:"name"`
			Default     bool     `json:"default"`
			Style       string   `json:"style,omitempty"`
			Model       string   `json:"model"`
			BaseURL     string   `json:"base_url"`
			Category    string   `json:"category,omitempty"`
			Description string   `json:"description,omitempty"`
			Fallback    []string `json:"fallback,omitempty"`
		}
		rows := []row{}
		for _, n := range cfg.names() {
			p := cfg.Profiles[n]
			base := p.BaseURL
			if base == "" && isAdapterStyle(p.Style) {
				base = adapterEndpointLabel(*p)
			}
			rows = append(rows, row{n, n == cfg.DefaultProfile, p.Style, p.Model, base, p.Category, p.Description, p.Fallback})
		}
		return out(o, map[string]any{"status": "ok", "profiles": rows})
	case "show", "current":
		if name == "" {
			name = firstNonEmpty(o.Env("ASKX_PROFILE"), cfg.DefaultProfile)
		}
		p, ok := cfg.Profiles[name]
		if !ok {
			return fail(o, ExitConfig, "no profile %q", name)
		}
		return out(o, map[string]any{"status": "ok", "name": name, "default": name == cfg.DefaultProfile, "profile": redactProfile(p), "config": h})
	case "create", "add", "edit", "set":
		if name == "" {
			return fail(o, ExitUsage, "usage: askx profile %s NAME [--base-url U] [--model M] ...", verb)
		}
		p, exists := cfg.Profiles[name]
		creating := verb == "create" || verb == "add"
		if creating && exists {
			return fail(o, ExitConfig, "profile %q exists; use: askx profile edit %s", name, name)
		}
		if !creating && !exists {
			return fail(o, ExitConfig, "no profile %q; use: askx profile create %s", name, name)
		}
		if p == nil {
			p = &Profile{Style: "openai"}
		}
		if code := applyProfileFlags(p, rest, o); code != ExitOK {
			return code
		}
		if p.Type == typeJev {
			if err := validateJevProfile(name, *p); err != nil {
				return fail(o, ExitConfig, "%v", err)
			}
		}
		cfg.Profiles[name] = p
		if len(cfg.Profiles) == 1 || cfg.DefaultProfile == "" {
			cfg.DefaultProfile = name
		}
		if err := saveConfig(h, cfg); err != nil {
			return fail(o, ExitIO, "%v", err)
		}
		return out(o, map[string]any{"status": "ok", "name": name, "profile": redactProfile(p)})
	case "import":
		return importCmd(cfg, h, name, rest, o)
	case "remove", "rm", "delete":
		if _, ok := cfg.Profiles[name]; !ok {
			return fail(o, ExitConfig, "no profile %q", name)
		}
		if name == cfg.DefaultProfile {
			return fail(o, ExitConfig, "%q is the default; askx profile use OTHER first", name)
		}
		delete(cfg.Profiles, name)
		if err := saveConfig(h, cfg); err != nil {
			return fail(o, ExitIO, "%v", err)
		}
		return out(o, map[string]any{"status": "ok", "removed": name})
	case "use", "default":
		if _, ok := cfg.Profiles[name]; !ok {
			return fail(o, ExitConfig, "no profile %q", name)
		}
		cfg.DefaultProfile = name
		if err := saveConfig(h, cfg); err != nil {
			return fail(o, ExitIO, "%v", err)
		}
		return out(o, map[string]any{"status": "ok", "default": name})
	}
	return fail(o, ExitUsage, "unknown: askx profile %s (list|show|create|edit|sync|import|remove|use)", verb)
}

func applyProfileFlags(p *Profile, args []string, o IO) int {
	fs := flag.NewFlagSet("profile", flag.ContinueOnError)
	fs.SetOutput(o.Stderr)
	str := func(n string, dst *string, u string) { fs.Func(n, u, func(s string) error { *dst = s; return nil }) }
	str("base-url", &p.BaseURL, "endpoint, e.g. http://127.0.0.1:8080/v1")
	str("model", &p.Model, "model id")
	str("type", &p.Type, "jev for a judgement endpoint (style then means typesafe | cloudflare)")
	str("style", &p.Style, "openai | anthropic | devin-grpc | devin-acp | devin-cli | claude-acp | claude-cli | copilot-cli | codex-cli | gemini-cli | acp | cli | devin")
	str("preset", &p.Preset, "adapter preset (acp: devin|opencode|freehand; cli: claude|devin|opencode|copilot|gemini|freehand)")
	str("command", &p.Command, "custom adapter executable (acp/cli)")
	str("mode", &p.Mode, "acp session mode (e.g. bypass) or cli permission mode")
	str("key-env", &p.KeyEnv, "NAME of the env var with the key (never the value)")
	str("token", &p.Token, "token: a raw value (stored in profiles.yaml, mode 0600) or a ${VAR} reference")
	str("system", &p.SystemPrompt, "system prompt")
	str("soul", &p.Soul, "path to a markdown system prompt (relative to the askx home)")
	str("coretools", &p.CoreTools, "toolnexus (default) | freehand | codemode | raw | native")
	str("mcp-config", &p.McpConfig, "path to an mcp.json (ToolNexus / agent format)")
	str("description", &p.Description, "one-line description of what this subagent profile does")
	str("when-to-use", &p.WhenToUse, "routing hint explaining when a parent agent or human should invoke this profile")
	str("category", &p.Category, "category (e.g. summarize, vision, review, extract, edit, ops, general)")
	str("note", &p.Note, "free text")
	fs.Func("tag", "subagent tag/keyword (repeatable)", func(s string) error {
		s = strings.TrimSpace(s)
		if s != "" {
			p.Tags = append(p.Tags, s)
		}
		return nil
	})
	fs.Func("clear-tags", "drop all tags (true)", func(string) error { p.Tags = nil; return nil })
	fs.Func("arg", "adapter argument (repeatable; cli supports {{file}} and {{prompt}})", func(s string) error { p.Args = append(p.Args, s); return nil })
	fs.Func("clear-args", "drop all adapter args (true)", func(string) error { p.Args = nil; return nil })
	fs.Func("stdin", "cli adapter: feed prompt on stdin (true | false)", func(s string) error {
		v := s == "true" || s == "on"
		p.Stdin = &v
		return nil
	})
	fs.Func("env", "extra env var K=V for acp/cli child process (repeatable)", func(s string) error {
		k, v, ok := strings.Cut(s, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return fmt.Errorf("--env expects K=V")
		}
		if p.Env == nil {
			p.Env = map[string]string{}
		}
		p.Env[strings.TrimSpace(k)] = v
		return nil
	})
	fs.Func("skills-dir", "skills directory (repeatable)", func(s string) error { p.SkillsDirs = append(p.SkillsDirs, s); return nil })
	fs.Func("clear-skills", "drop all skills dirs (true)", func(string) error { p.SkillsDirs = nil; return nil })
	fs.Func("fallback", "fallback profile name to try on error (repeatable)", func(s string) error {
		s = strings.TrimSpace(s)
		if s == "" {
			return fmt.Errorf("--fallback requires a profile name")
		}
		p.Fallback = append(p.Fallback, s)
		return nil
	})
	fs.BoolFunc("clear-fallback", "drop all fallback profiles", func(s string) error {
		if s == "" || s == "true" || s == "1" {
			p.Fallback = nil
		}
		return nil
	})
	fs.Func("disable-tool", "drop a tool by name (repeatable)", func(s string) error { p.DisableTools = append(p.DisableTools, s); return nil })
	fs.Func("enable-tool", "undo --disable-tool", func(s string) error {
		var k []string
		for _, t := range p.DisableTools {
			if t != s {
				k = append(k, t)
			}
		}
		p.DisableTools = k
		return nil
	})
	intf := func(n string, dst *int) {
		fs.Func(n, n, func(s string) error { v, err := strconv.Atoi(s); *dst = v; return err })
	}
	floatf := func(n string, dst *float64) {
		fs.Func(n, n, func(s string) error {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return err
			}
			if v < 0 {
				return fmt.Errorf("--%s must be >= 0", n)
			}
			*dst = v
			return nil
		})
	}
	intf("max-turns", &p.MaxTurns)
	intf("max-tokens", &p.MaxTokens)
	fs.Func("max-tokens-budget", "cumulative token budget (0 = off)", func(s string) error {
		v, err := strconv.Atoi(s)
		if err != nil {
			return err
		}
		if v < 0 {
			return fmt.Errorf("--max-tokens-budget must be >= 0")
		}
		p.MaxTokensBudget = v
		return nil
	})
	floatf("max-cost", &p.MaxCost)
	floatf("cost-per-1m-in", &p.CostPer1MIn)
	floatf("cost-per-1m-out", &p.CostPer1MOut)
	intf("timeout-ms", &p.TimeoutMs)
	intf("repairs", &p.Repairs)
	fs.Func("tools", "on | off", func(s string) error {
		v := s == "on" || s == "true"
		p.Tools = &v
		return nil
	})
	fs.Func("allow-outside-cwd", "true | false", func(s string) error { p.AllowOutside = s == "true"; return nil })
	aud := func() *Audit {
		if p.Audit == nil {
			p.Audit = &Audit{}
		}
		return p.Audit
	}
	fs.Func("audit", "on | off", func(s string) error { aud().Disabled = s == "off"; return nil })
	fs.Func("audit-content", "true | false: log prompt and answer text", func(s string) error { aud().LogContent = s == "true"; return nil })
	fs.Func("audit-retention-days", "days to keep audit files (0 = forever)", func(s string) error {
		v, err := strconv.Atoi(s)
		aud().RetentionDays = v
		return err
	})
	perm := func() *Permissions {
		if p.Permissions == nil {
			p.Permissions = &Permissions{}
		}
		return p.Permissions
	}
	fs.Func("bash", "allow | deny", func(s string) error {
		if s != "allow" && s != "deny" {
			return fmt.Errorf("--bash takes allow or deny")
		}
		perm().Bash = s
		return nil
	})
	fs.Func("workdir", "directory askx runs in and confines write/edit to (default: cwd)", func(s string) error { perm().Workdir = s; return nil })
	fs.Func("deny-command", "regex of shell commands to refuse (repeatable)", func(s string) error {
		perm().DenyCommands = append(perm().DenyCommands, s)
		return nil
	})
	fs.Func("default-deny", "on | off: the built-in destructive-command list", func(s string) error { perm().NoDefaultDeny = s == "off"; return nil })
	if err := fs.Parse(args); err != nil {
		return fail(o, ExitUsage, "%v", err)
	}
	if p.Permissions != nil {
		if _, err := buildPolicy(*p, ".", false); err != nil {
			return fail(o, ExitConfig, "%v", err)
		}
	}
	if strings.Contains(strings.ToLower(p.KeyEnv), "=") || looksLikeSecret(p.KeyEnv) {
		return fail(o, ExitConfig, "--key-env takes an env var NAME, not a key value")
	}
	if p.McpConfig != "" {
		if _, err := os.Stat(p.McpConfig); err != nil {
			return fail(o, ExitConfig, "mcp config %s: %v", p.McpConfig, err)
		}
	}
	return ExitOK
}

func looksLikeSecret(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return true
		}
	}
	return strings.HasPrefix(s, "sk-") || len(s) > 64
}

// redactProfile hides a raw token and secret-looking raw env values in output;
// ${VAR} references are not secrets and stay visible.
func redactProfile(p *Profile) *Profile {
	cp := *p
	changed := false
	if cp.Token != "" && !strings.Contains(cp.Token, "$") {
		cp.Token = "[set, hidden]"
		changed = true
	}
	if len(cp.Env) > 0 {
		envCopy := make(map[string]string, len(cp.Env))
		for k, v := range cp.Env {
			up := strings.ToUpper(k)
			if v != "" && !strings.Contains(v, "$") && (strings.Contains(up, "KEY") || strings.Contains(up, "TOKEN") || strings.Contains(up, "SECRET") || strings.Contains(up, "PASS")) {
				envCopy[k] = "[set, hidden]"
				changed = true
			} else {
				envCopy[k] = v
			}
		}
		cp.Env = envCopy
	}
	if changed {
		return &cp
	}
	return p
}

// auditCmd: list [-n N] | show REQUEST_ID | path
func auditCmd(args []string, o IO) int {
	h := home(o.Env)
	if len(args) == 0 {
		args = []string{"list"}
	}
	recs, err := readAudit(h)
	if err != nil {
		return fail(o, ExitIO, "%v", err)
	}
	switch args[0] {
	case "path":
		return out(o, map[string]any{"status": "ok", "dir": auditDir(h)})
	case "list", "tail":
		fs := flag.NewFlagSet("audit", flag.ContinueOnError)
		n := fs.Int("n", 20, "last N records")
		if err := fs.Parse(args[1:]); err != nil {
			return fail(o, ExitUsage, "%v", err)
		}
		if len(recs) > *n {
			recs = recs[len(recs)-*n:]
		}
		if recs == nil {
			recs = []Record{}
		}
		return out(o, map[string]any{"status": "ok", "records": recs})
	case "show":
		if len(args) < 2 {
			return fail(o, ExitUsage, "usage: askx audit show REQUEST_ID")
		}
		for _, r := range recs {
			if r.RequestID == args[1] || r.SessionID == args[1] {
				return out(o, map[string]any{"status": "ok", "record": r})
			}
		}
		return fail(o, ExitError, "no audit record %q", args[1])
	}
	return fail(o, ExitUsage, "unknown: askx audit %s (list|show|path)", args[0])
}
