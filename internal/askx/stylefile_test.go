package askx

import (
	"os"
	"path/filepath"
	"testing"
)

func writeStyle(t *testing.T, home, name, body string) {
	t.Helper()
	os.MkdirAll(filepath.Join(home, "styles"), 0o755)
	if err := os.WriteFile(filepath.Join(home, "styles", name+".yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStyleFileExpandsToCLI(t *testing.T) {
	h := t.TempDir()
	t.Setenv("MYTOOL_KEY", "k")
	writeStyle(t, h, "mytool", "name: mytool\ncommand: mytool\nargs: [\"-p\", \"{{prompt}}\", \"--model\", \"{{model}}\"]\ntools: contract\nenv: [MYTOOL_KEY]\ntimeout_ms: 5000\n")
	p := Profile{Style: "mytool", Model: "m1"}
	if err := resolveProfileExt(h, "x", &p); err != nil {
		t.Fatal(err)
	}
	if p.Style != "cli" || p.Command != "mytool" || p.Args[3] != "m1" || p.TimeoutMs != 5000 || p.Env["MYTOOL_KEY"] != "k" {
		t.Fatalf("%+v", p)
	}
	if err := validateAdapterProfile("x", p); err != nil {
		t.Fatal(err)
	}
}

func TestStyleFileRules(t *testing.T) {
	h := t.TempDir()
	writeStyle(t, h, "devin-cli", "command: x\n")
	if _, err := LoadStyleFile(h, "devin-cli"); err == nil {
		t.Error("built-in name must be rejected")
	}
	writeStyle(t, h, "noop", "command: x\ntools: none\n")
	p := Profile{Style: "noop", CoreTools: "freehand"}
	if err := resolveProfileExt(h, "x", &p); err == nil {
		t.Error("tools none + freehand must error")
	}
	q := Profile{Style: "noop"}
	if err := resolveProfileExt(h, "x", &q); err != nil || q.CoreTools != CoreRaw {
		t.Errorf("tools none defaults to raw: %v %q", err, q.CoreTools)
	}
	writeStyle(t, h, "bad", "command: x\noutput: xml\n")
	if _, err := LoadStyleFile(h, "bad"); err == nil {
		t.Error("bad output must error")
	}
	if sf, err := LoadStyleFile(h, "missing"); sf != nil || err != nil {
		t.Error("missing style is not an error")
	}
}
