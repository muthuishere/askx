package askx

import (
	"fmt"
	"strings"
)

// FallbackAttempt records one failed profile attempt in a fallback chain.
type FallbackAttempt struct {
	Profile string `json:"profile"`
	Model   string `json:"model,omitempty"`
	Error   string `json:"error"`
}

// resolveFallbackChain resolves the ordered list of profile names to try
// starting at start, detecting unknown targets and circular references.
func resolveFallbackChain(cfg *Config, start string) ([]string, error) {
	if _, ok := cfg.Profiles[start]; !ok {
		return nil, fmt.Errorf("no profile %q", start)
	}
	var chain []string
	visiting := map[string]bool{}
	done := map[string]bool{}
	var stack []string

	var visit func(name, parent string) error
	visit = func(name, parent string) error {
		name = strings.TrimSpace(name)
		if name == "" {
			return fmt.Errorf("profile %q has empty fallback target", parent)
		}
		p, ok := cfg.Profiles[name]
		if !ok || p == nil {
			if parent == "" {
				return fmt.Errorf("no profile %q", name)
			}
			return fmt.Errorf("unknown fallback profile %q (referenced by %q)", name, parent)
		}
		if visiting[name] {
			cycle := append(append([]string{}, stack...), name)
			return fmt.Errorf("circular fallback chain: %s", strings.Join(cycle, " -> "))
		}
		if done[name] {
			return nil
		}
		visiting[name] = true
		stack = append(stack, name)
		chain = append(chain, name)
		for _, fb := range p.Fallback {
			if err := visit(fb, name); err != nil {
				return err
			}
		}
		stack = stack[:len(stack)-1]
		delete(visiting, name)
		done[name] = true
		return nil
	}

	if err := visit(start, ""); err != nil {
		return nil, err
	}
	return chain, nil
}

// formatFallbackSummary formats a concise error summarizing every failed attempt.
func formatFallbackSummary(attempts []FallbackAttempt) string {
	parts := make([]string, 0, len(attempts))
	for _, a := range attempts {
		parts = append(parts, fmt.Sprintf("%s (%s)", a.Profile, a.Error))
	}
	return "all profiles in fallback chain failed: " + strings.Join(parts, "; ")
}

type profileOverrides struct {
	baseURL   string
	model     string
	style     string
	keyEnv    string
	maxTurns  int
	maxTokens int
	timeoutMs int
}

// expandProfile returns a deep-copied Profile with ${VAR} references expanded.
func expandProfile(pp *Profile, lookup func(string) string) Profile {
	p := *pp
	expandVal(&p.BaseURL, lookup)
	expandVal(&p.Model, lookup)
	expandVal(&p.Token, lookup)
	expandVal(&p.Command, lookup)
	if len(p.Args) > 0 {
		argsCopy := make([]string, len(p.Args))
		for i, a := range p.Args {
			expandVal(&a, lookup)
			argsCopy[i] = a
		}
		p.Args = argsCopy
	}
	if len(p.Env) > 0 {
		envExpanded := make(map[string]string, len(p.Env))
		for k, v := range p.Env {
			expandVal(&v, lookup)
			envExpanded[k] = v
		}
		p.Env = envExpanded
	}
	expandVal(&p.SystemPrompt, lookup)
	expandVal(&p.McpConfig, lookup)
	if len(p.SkillsDirs) > 0 {
		sdCopy := make([]string, len(p.SkillsDirs))
		for i, s := range p.SkillsDirs {
			expandVal(&s, lookup)
			sdCopy[i] = s
		}
		p.SkillsDirs = sdCopy
	}
	if len(p.DisableTools) > 0 {
		p.DisableTools = append([]string{}, p.DisableTools...)
	}
	if len(p.Fallback) > 0 {
		p.Fallback = append([]string{}, p.Fallback...)
	}
	if p.Permissions != nil {
		cp := *p.Permissions
		expandVal(&cp.Workdir, lookup)
		if len(cp.DenyCommands) > 0 {
			cp.DenyCommands = append([]string{}, cp.DenyCommands...)
		}
		p.Permissions = &cp
	}
	return p
}

// prepareProfile expands, applies overrides, resolves credentials, and validates
// a profile from cfg. Primary-only endpoint/model/style/key overrides apply only
// when isPrimary is true so fallback profiles keep their own provider settings.
func prepareProfile(cfg *Config, name string, isPrimary bool, ov profileOverrides, env, lookup func(string) string, cliHints bool) (Profile, string, int, string) {
	pp, ok := cfg.Profiles[name]
	if !ok || pp == nil {
		if cliHints {
			return Profile{}, "", ExitConfig, fmt.Sprintf("no profile %q (askx profile list)", name)
		}
		return Profile{}, "", ExitConfig, fmt.Sprintf("no profile %q", name)
	}
	p := expandProfile(pp, lookup)
	token := p.Token
	if token == "" && p.KeyEnv != "" {
		token = lookup(p.KeyEnv)
	}
	if isPrimary {
		p.BaseURL = firstNonEmpty(ov.baseURL, env("ASKX_BASE_URL"), p.BaseURL)
		p.Model = firstNonEmpty(ov.model, env("ASKX_MODEL"), p.Model)
		p.Style = strings.ToLower(firstNonEmpty(ov.style, p.Style, "openai"))
		if err := resolveProfileExt(askxHome(), name, &p); err != nil {
			return Profile{}, "", ExitConfig, err.Error()
		}
		if ov.keyEnv != "" && looksLikeSecret(ov.keyEnv) {
			if cliHints {
				return Profile{}, "", ExitUsage, "--key-env takes an env var NAME, not a key value (value not shown)"
			}
			return Profile{}, "", ExitUsage, "key_env takes an env var NAME, not a key value"
		}
		p.KeyEnv = firstNonEmpty(ov.keyEnv, p.KeyEnv)
		if ov.keyEnv != "" && p.Token == "" {
			token = lookup(p.KeyEnv)
		}
	} else {
		p.Style = strings.ToLower(firstNonEmpty(p.Style, "openai"))
		if err := resolveProfileExt(askxHome(), name, &p); err != nil {
			return Profile{}, "", ExitConfig, err.Error()
		}
	}
	if looksLikeSecret(p.KeyEnv) {
		if cliHints {
			return Profile{}, "", ExitConfig, fmt.Sprintf("profile %q key_env is not an env var NAME (value not shown); fix with askx profile edit %s --key-env NAME", name, name)
		}
		return Profile{}, "", ExitConfig, fmt.Sprintf("profile %q key_env is not an env var NAME", name)
	}
	if ov.maxTurns > 0 {
		p.MaxTurns = ov.maxTurns
	}
	if ov.maxTokens > 0 {
		p.MaxTokens = ov.maxTokens
	}
	if ov.timeoutMs > 0 {
		p.TimeoutMs = ov.timeoutMs
	}
	if isAdapterStyle(p.Style) {
		if err := validateAdapterProfile(name, p); err != nil {
			return Profile{}, "", ExitConfig, err.Error()
		}
	} else {
		if p.BaseURL == "" || p.Model == "" {
			if cliHints {
				return Profile{}, "", ExitConfig, fmt.Sprintf("profile %q needs base_url and model (askx profile edit %s --base-url URL --model M)", name, name)
			}
			return Profile{}, "", ExitConfig, fmt.Sprintf("profile %q needs base_url and model", name)
		}
		if p.KeyEnv != "" && token == "" && env(p.KeyEnv) == "" {
			if cliHints {
				return Profile{}, "", ExitConfig, fmt.Sprintf("env var %s (profile %q key_env) is not set; run under: sec run %s -- askx ...", p.KeyEnv, name, p.KeyEnv)
			}
			return Profile{}, "", ExitConfig, fmt.Sprintf("env var %s (profile %q key_env) is not set", p.KeyEnv, name)
		}
	}
	return p, token, ExitOK, ""
}
