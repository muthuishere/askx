package askx

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	toml "github.com/pelletier/go-toml/v2"
)

// Import reads MCP servers and skill directories from another agent's config.
// It NEVER imports model, provider or account settings, and never copies a
// credential value: secret-looking env entries are dropped (the server inherits
// them from askx's environment, e.g. under sec run) and secret-looking header
// values become ${VAR} references that ToolNexus expands at connect time.

type importServer struct {
	Type        string            `json:"type,omitempty"`
	Command     string            `json:"command,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Cwd         string            `json:"cwd,omitempty"`
	URL         string            `json:"url,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Description string            `json:"description,omitempty"`
}

type importReport struct {
	Status     string   `json:"status"`
	Profile    string   `json:"profile"`
	From       string   `json:"from"`
	Source     string   `json:"source"`
	McpConfig  string   `json:"mcp_config,omitempty"`
	Servers    []string `json:"servers"`
	SkillsDirs []string `json:"skills_dirs"`
	Dropped    []string `json:"dropped,omitempty"`    // server.env.NAME removed (secret-looking)
	EnvNeeded  []string `json:"env_needed,omitempty"` // set these in askx's env for those servers
	Skipped    []string `json:"skipped,omitempty"`    // servers askx could not express
	DryRun     bool     `json:"dry_run,omitempty"`
}

var secretName = regexp.MustCompile(`(?i)(KEY|TOKEN|SECRET|PASSWORD|PASSWD|_PW$|AUTH|CREDENTIAL|COOKIE|SESSION)`)
var envRef = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*\}`)

func sourceDefaults(from, userHome string) (cfg string, skills []string, err error) {
	switch from {
	case "claude":
		return filepath.Join(userHome, ".claude.json"), []string{filepath.Join(userHome, ".claude", "skills")}, nil
	case "codex":
		return filepath.Join(userHome, ".codex", "config.toml"), []string{filepath.Join(userHome, ".codex", "skills")}, nil
	case "devin":
		return filepath.Join(userHome, ".config", "devin", "config.json"), []string{filepath.Join(userHome, ".config", "devin", "skills")}, nil
	case "mcp":
		return "", nil, nil
	}
	return "", nil, fmt.Errorf("--from must be claude, codex, devin or mcp (a plain mcp.json via --path)")
}

// readServers returns the raw server map of a config file: JSON (mcpServers) or Codex TOML (mcp_servers).
func readServers(path string) (map[string]map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if strings.HasSuffix(path, ".toml") {
		err = toml.Unmarshal(b, &doc)
	} else {
		err = json.Unmarshal(b, &doc)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	var raw map[string]any
	for _, k := range []string{"mcpServers", "mcp_servers", "servers"} {
		if m, ok := doc[k].(map[string]any); ok {
			raw = m
			break
		}
	}
	out := map[string]map[string]any{}
	for name, v := range raw {
		if m, ok := v.(map[string]any); ok {
			out[name] = m
		}
	}
	return out, nil
}

func strMap(v any) map[string]string {
	m, _ := v.(map[string]any)
	if len(m) == 0 {
		return nil
	}
	out := map[string]string{}
	for k, x := range m {
		out[k] = fmt.Sprint(x)
	}
	return out
}

func strSlice(v any) []string {
	l, _ := v.([]any)
	var out []string
	for _, x := range l {
		out = append(out, fmt.Sprint(x))
	}
	return out
}

func envName(parts ...string) string {
	s := strings.ToUpper(strings.Join(parts, "_"))
	return regexp.MustCompile(`[^A-Z0-9_]+`).ReplaceAllString(s, "_")
}

// sanitize converts one raw server into askx's mcp.json entry, stripping secrets.
func sanitize(name string, raw map[string]any, rep *importReport) (importServer, bool) {
	if d, ok := raw["disabled"].(bool); ok && d {
		rep.Skipped = append(rep.Skipped, name+" (disabled)")
		return importServer{}, false
	}
	if e, ok := raw["enabled"].(bool); ok && !e {
		rep.Skipped = append(rep.Skipped, name+" (disabled)")
		return importServer{}, false
	}
	s := importServer{Description: fmt.Sprint(orEmpty(raw["description"]))}
	switch c := raw["command"].(type) {
	case string:
		s.Command = c
		s.Args = strSlice(raw["args"])
	case []any:
		l := strSlice(c)
		if len(l) > 0 {
			s.Command, s.Args = l[0], l[1:]
		}
	}
	s.URL, _ = raw["url"].(string)
	if s.URL == "" {
		s.URL, _ = raw["serverUrl"].(string)
	}
	if t, _ := raw["type"].(string); t == "http" || t == "sse" || t == "streamable-http" || t == "remote" {
		s.Type = "remote"
	}
	s.Cwd, _ = raw["cwd"].(string)
	if s.Command == "" && s.URL == "" {
		rep.Skipped = append(rep.Skipped, name+" (no command or url)")
		return importServer{}, false
	}
	env := strMap(raw["env"])
	if env == nil {
		env = strMap(raw["environment"])
	}
	for k, v := range env {
		if secretName.MatchString(k) && !envRef.MatchString(v) {
			delete(env, k)
			rep.Dropped = append(rep.Dropped, name+".env."+k)
			rep.EnvNeeded = append(rep.EnvNeeded, k)
		}
	}
	if len(env) > 0 {
		s.Env = env
	}
	hdr := strMap(raw["headers"])
	if hdr == nil {
		hdr = strMap(raw["http_headers"])
	}
	for k, v := range hdr {
		if envRef.MatchString(v) {
			continue
		}
		if secretName.MatchString(k) || strings.EqualFold(k, "Authorization") || looksLikeTokenValue(v) {
			ref := envName("ASKX_MCP", name, k)
			hdr[k] = "${" + ref + "}"
			if strings.EqualFold(k, "Authorization") && strings.HasPrefix(strings.ToLower(v), "bearer ") {
				hdr[k] = "Bearer ${" + ref + "}"
			}
			rep.Dropped = append(rep.Dropped, name+".headers."+k)
			rep.EnvNeeded = append(rep.EnvNeeded, ref)
		}
	}
	// codex: bearer_token_env_var names an env var, which is safe to keep as a reference
	if ev, ok := raw["bearer_token_env_var"].(string); ok && ev != "" {
		if hdr == nil {
			hdr = map[string]string{}
		}
		hdr["Authorization"] = "Bearer ${" + ev + "}"
		rep.EnvNeeded = append(rep.EnvNeeded, ev)
	}
	if len(hdr) > 0 {
		s.Headers = hdr
	}
	if s.URL != "" && s.Type == "" {
		s.Type = "remote"
	}
	return s, true
}

func looksLikeTokenValue(v string) bool {
	v = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(v, "Bearer "), "bearer "))
	return len(v) >= 20 && !strings.ContainsAny(v, " /")
}

func orEmpty(v any) any {
	if v == nil {
		return ""
	}
	return v
}

// importCmd: askx profile import NAME --from claude|codex|devin|mcp [--path FILE] [--skills=false] [--dry-run]
func importCmd(cfg *Config, h, name string, args []string, o IO) int {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	fs.SetOutput(o.Stderr)
	from := fs.String("from", "", "claude | codex | devin | mcp")
	path := fs.String("path", "", "config file (default: the agent's standard location)")
	skills := fs.Bool("skills", true, "also add the agent's skills directory")
	dry := fs.Bool("dry-run", false, "report only; change nothing")
	userHome := fs.String("home", "", "user home to read agent configs from (default: $HOME)")
	if err := fs.Parse(args); err != nil {
		return fail(o, ExitUsage, "%v", err)
	}
	if name == "" || *from == "" {
		return fail(o, ExitUsage, "usage: askx profile import NAME --from claude|codex|devin|mcp [--path FILE] [--dry-run]")
	}
	uh := *userHome
	if uh == "" {
		uh = o.Env("HOME")
	}
	if uh == "" {
		uh, _ = os.UserHomeDir()
	}
	defCfg, defSkills, err := sourceDefaults(*from, uh)
	if err != nil {
		return fail(o, ExitUsage, "%v", err)
	}
	src := firstNonEmpty(*path, defCfg)
	if src == "" {
		return fail(o, ExitUsage, "--from mcp needs --path FILE")
	}
	rep := importReport{Status: "ok", Profile: name, From: *from, Source: src, Servers: []string{}, SkillsDirs: []string{}, DryRun: *dry}
	servers := map[string]importServer{}
	raw, err := readServers(src)
	if err != nil && !os.IsNotExist(err) {
		return fail(o, ExitConfig, "%v", err)
	}
	for n, r := range raw {
		if s, ok := sanitize(n, r, &rep); ok {
			servers[n] = s
			rep.Servers = append(rep.Servers, n)
		}
	}
	sort.Strings(rep.Servers)
	sort.Strings(rep.Dropped)
	sort.Strings(rep.Skipped)
	rep.EnvNeeded = uniqSorted(rep.EnvNeeded)
	if *skills {
		for _, d := range defSkills {
			if st, err := os.Stat(d); err == nil && st.IsDir() {
				rep.SkillsDirs = append(rep.SkillsDirs, d)
			}
		}
	}
	if *dry {
		return out(o, rep)
	}
	p, ok := cfg.Profiles[name]
	if !ok {
		base := cfg.Profiles[cfg.DefaultProfile]
		p = &Profile{Style: "openai", Note: "imported from " + *from + "; endpoint copied from the default profile"}
		if base != nil { // endpoint and model only; never the source agent's model or auth
			p.BaseURL, p.Model, p.Style, p.KeyEnv = base.BaseURL, base.Model, base.Style, base.KeyEnv
		}
		cfg.Profiles[name] = p
	}
	if len(servers) > 0 {
		dir := filepath.Join(h, "mcp")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fail(o, ExitIO, "%v", err)
		}
		mp := filepath.Join(dir, name+".json")
		b, _ := json.MarshalIndent(map[string]any{"mcpServers": servers}, "", "  ")
		if err := os.WriteFile(mp, append(b, '\n'), 0o600); err != nil {
			return fail(o, ExitIO, "%v", err)
		}
		p.McpConfig, rep.McpConfig = mp, mp
	}
	for _, d := range rep.SkillsDirs {
		if !contains(p.SkillsDirs, d) {
			p.SkillsDirs = append(p.SkillsDirs, d)
		}
	}
	if err := saveConfig(h, cfg); err != nil {
		return fail(o, ExitIO, "%v", err)
	}
	return out(o, rep)
}

func uniqSorted(l []string) []string {
	m := map[string]bool{}
	var out []string
	for _, s := range l {
		if !m[s] {
			m[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
