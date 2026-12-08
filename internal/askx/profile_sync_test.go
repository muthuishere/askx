package askx

import (
	"errors"
	"testing"
)

func fakeLook(have ...string) func(string) (string, error) {
	m := map[string]bool{}
	for _, h := range have {
		m[h] = true
	}
	return func(b string) (string, error) {
		if m[b] {
			return "/bin/" + b, nil
		}
		return "", errors.New("missing")
	}
}

func TestSyncAddsAndPrunesOnlyManaged(t *testing.T) {
	cfg := &Config{Profiles: map[string]*Profile{
		"codex-cli":  {Style: "cli", Preset: "codex", Managed: "auto"},
		"gemini-cli": {Style: "cli", Preset: "gemini", Managed: "auto"}, // binary gone, managed: pruned
		"claude-cli": {Style: "cli", Preset: "claude", Model: "mine"},   // user wrote it: kept even if gone
	}}
	added, removed := syncProfiles(cfg, fakeLook("codex", "grok"), true)
	if len(added) != 1 || added[0] != "grok-acp" {
		t.Errorf("added %v", added)
	}
	if len(removed) != 1 || removed[0] != "gemini-cli" {
		t.Errorf("removed %v", removed)
	}
	if cfg.Profiles["claude-cli"] == nil || cfg.Profiles["claude-cli"].Model != "mine" {
		t.Error("user profile must survive")
	}
	if cfg.Profiles["grok-acp"].Managed != "auto" {
		t.Error("new profile must be marked managed")
	}
	if a, r := syncProfiles(cfg, fakeLook("codex", "grok"), false); len(a)+len(r) != 0 {
		t.Errorf("second sync should be a no-op: %v %v", a, r)
	}
}

func TestCodexPresetBuildsExec(t *testing.T) {
	p := Profile{Style: "cli", Preset: "codex", Model: "gpt-5"}
	if err := validateAdapterProfile("c", p); err != nil {
		t.Fatal(err)
	}
	ca, _, err := buildCLIAdapter(p, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if ca.bin != "codex" || !ca.stdin || ca.args[0] != "exec" || ca.args[len(ca.args)-1] != "-" {
		t.Errorf("%s %v stdin=%v", ca.bin, ca.args, ca.stdin)
	}
	q := Profile{Style: "codex-cli"}
	normalizeStyle(&q)
	if err := validateAdapterProfile("c", q); err != nil {
		t.Errorf("codex-cli alias: %v", err)
	}
}
