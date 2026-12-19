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
