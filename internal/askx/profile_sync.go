package askx

import (
	"os/exec"
	"sort"
)

type cliProbe struct {
	bin     string
	name    string
	profile *Profile
}

// defaultCLIProbes lists the agent CLIs askx can auto-discover (init and profile sync).
func defaultCLIProbes() []cliProbe {
	probes := []cliProbe{
		{"devin", "devin-cli", &Profile{Style: "cli", Preset: "devin", Note: "Devin CLI shell path (devin runs its own tools); pick a model: askx profile edit devin-cli --model <id> (ids: devin models)", Fallback: []string{"devin-cli-acp"}}},
		{"devin", "devin-cli-acp", &Profile{Style: "acp", Preset: "devin", Mode: "bypass", Note: "Devin CLI over ACP; askx keeps MCP/skills/policy. Contract-based, survives Devin updates; pick a model: askx profile edit devin-cli-acp --model <id>"}},
		{"devin", "devin-cli-grpc", &Profile{Style: "devin", Model: "swe-2-1-medium", Fallback: []string{"devin-cli-acp"}, Note: "Devin native wire (Connect RPC, no CLI process); askx owns tools. Undocumented API, falls back to devin-cli-acp; pick a model: askx profile edit devin-cli-grpc --model <id>"}},
		{"freehand", "freehand-acp", &Profile{Style: "acp", Preset: "freehand", Note: "auto-discovered Freehand ACP"}},
		{"opencode", "opencode-acp", &Profile{Style: "acp", Preset: "opencode", Note: "auto-discovered OpenCode ACP"}},
		{"claude", "claude-cli", &Profile{Style: "cli", Preset: "claude", Note: "Claude Code with your login and its own default model"}},
		{"claude", "claude-cli-haiku", &Profile{Style: "cli", Preset: "claude", Model: "haiku", Note: "Claude Haiku through Claude Code: fast and cheap"}},
		{"claude", "claude-cli-sonnet", &Profile{Style: "cli", Preset: "claude", Model: "sonnet", Note: "Claude Sonnet through Claude Code: everyday work"}},
		{"claude", "claude-cli-opus", &Profile{Style: "cli", Preset: "claude", Model: "opus", Note: "Claude Opus through Claude Code: hard problems"}},
		{"copilot", "copilot-cli", &Profile{Style: "cli", Preset: "copilot", Note: "auto-discovered Copilot CLI"}},
		{"gemini", "gemini-cli", &Profile{Style: "cli", Preset: "gemini", Note: "auto-discovered Gemini CLI"}},
		{"codex", "codex-cli", &Profile{Style: "cli", Preset: "codex", Note: "auto-discovered Codex CLI (codex exec, read-only sandbox)"}},
		{"muse", "muse-cli", &Profile{Style: "cli", Preset: "muse", Note: "auto-discovered Muse Code CLI (Meta), run without its skills"}},
		{"grok", "grok-acp", &Profile{Style: "acp", Command: "grok", Args: []string{"agent", "stdio"}, Note: "auto-discovered Grok ACP"}},
	}
	for _, pr := range probes {
		pr.profile.Managed = "auto"
	}
	return probes
}

// syncProfiles adds a profile for every installed agent CLI that has none, and, with prune,
// removes only profiles askx created itself (managed: auto) whose binary is gone.
// It never overwrites or removes a profile the user wrote.
func syncProfiles(cfg *Config, lookPath func(string) (string, error), prune bool) (added, removed []string) {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if cfg.Profiles == nil {
		cfg.Profiles = map[string]*Profile{}
	}
	present := map[string]bool{}
	for _, cp := range defaultCLIProbes() {
		_, err := lookPath(cp.bin)
		if err == nil {
			present[cp.name] = true
			if _, exists := cfg.Profiles[cp.name]; !exists {
				p := *cp.profile
				cfg.Profiles[cp.name] = &p
				added = append(added, cp.name)
			}
		}
	}
	if prune {
		known := map[string]bool{}
		for _, cp := range defaultCLIProbes() {
			known[cp.name] = true
		}
		for n, p := range cfg.Profiles {
			if p != nil && p.Managed == "auto" && known[n] && !present[n] {
				delete(cfg.Profiles, n)
				removed = append(removed, n)
			}
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	return
}
