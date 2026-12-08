package askx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeStyleAliases(t *testing.T) {
	cases := map[string][2]string{
		"devin-grpc": {"devin", ""}, "devin-acp": {"acp", "devin"}, "claude-cli": {"cli", "claude"},
		"ACP": {"acp", ""}, "devin": {"devin", ""}, "openai": {"openai", ""},
	}
	for in, want := range cases {
		p := Profile{Style: in}
		normalizeStyle(&p)
		if p.Style != want[0] || p.Preset != want[1] {
			t.Errorf("%s -> %s/%s, want %v", in, p.Style, p.Preset, want)
		}
	}
	p := Profile{Style: "devin-acp", Preset: "opencode"}
	normalizeStyle(&p)
	if p.Preset != "opencode" {
		t.Errorf("explicit preset must win, got %s", p.Preset)
	}
	for _, n := range []string{"devin-acp", "claude-cli", "gemini-cli"} {
		q := Profile{Style: n}
		normalizeStyle(&q)
		if err := validateAdapterProfile("x", q); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
}

func TestSoul(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "souls"), 0o755)
	os.WriteFile(filepath.Join(d, "souls", "e.md"), []byte("---\nname: e\n---\nYou are an engineer.\n"), 0o644)
	p := Profile{Soul: "souls/e.md"}
	if err := resolveSoul(d, &p); err != nil || p.SystemPrompt != "You are an engineer." {
		t.Fatalf("got %q %v", p.SystemPrompt, err)
	}
	both := Profile{Soul: "souls/e.md", SystemPrompt: "x"}
	if err := resolveSoul(d, &both); err == nil {
		t.Fatal("soul + system_prompt must error")
	}
	missing := Profile{Soul: "nope.md"}
	if err := resolveSoul(d, &missing); err == nil {
		t.Fatal("missing soul must error")
	}
}

func TestCoreTools(t *testing.T) {
	if err := validateCoreTools("x", Profile{Style: "openai", CoreTools: "native"}); err == nil {
		t.Error("native on openai must error")
	}
	if err := validateCoreTools("x", Profile{Style: "cli", CoreTools: "native"}); err != nil {
		t.Error(err)
	}
	if err := validateCoreTools("x", Profile{CoreTools: "bogus"}); err == nil {
		t.Error("unknown must error")
	}
	if (Profile{CoreTools: "raw"}).toolsOn() || (Profile{CoreTools: "native"}).toolsOn() {
		t.Error("raw/native must turn askx tools off")
	}
	if !(Profile{}).toolsOn() {
		t.Error("default tools on")
	}
	if h, err := harnessFor(Profile{CoreTools: "codemode"}, nil, true); err != nil && !strings.Contains(err.Error(), "runtime") {
		t.Errorf("codemode: %v", err)
	} else if err == nil && h == nil {
		t.Error("codemode: nil harness")
	}
	if h, err := harnessFor(Profile{}, nil, true); h != nil || err != nil {
		t.Error("default has no harness")
	}
	if h, err := harnessFor(Profile{CoreTools: "freehand"}, nil, true); err != nil || h == nil {
		t.Errorf("freehand: %v", err)
	}
}
