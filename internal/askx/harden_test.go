package askx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestHardlinkWriteDenied(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("not checked on windows")
	}
	outside := filepath.Join(t.TempDir(), "victim.txt")
	os.WriteFile(outside, []byte("old"), 0o644)
	e := newEnv(t, toolCall("write", map[string]any{"path": "hl.txt", "content": "new"}), text("done"))
	if err := os.Link(outside, filepath.Join(e.work, "hl.txt")); err != nil {
		t.Skip(err)
	}
	m, code := e.run("", "write")
	if code != ExitDenied || !strings.Contains(m["error"].(string), "hardlinked") {
		t.Fatalf("%v %d", m, code)
	}
	if b, _ := os.ReadFile(outside); string(b) != "old" {
		t.Fatal("write changed a hardlinked file")
	}
	// a normal file is still writable
	e2 := newEnv(t, toolCall("write", map[string]any{"path": "plain.txt", "content": "x"}), text(""))
	os.WriteFile(filepath.Join(e2.work, "plain.txt"), []byte("y"), 0o644)
	if m, code := e2.run("", "write"); code != 0 {
		t.Fatalf("plain file denied: %v", m)
	}
}

func TestImportScrubsColonSecrets(t *testing.T) {
	e := newEnv(t, text("x"))
	uh := t.TempDir()
	claude := map[string]any{"mcpServers": map[string]any{
		"s": map[string]any{"command": "s-mcp", "args": []any{"--opts", "mode:ro token:colonTok123"},
			"env":     map[string]any{"EXTRA": "password: colonPw456", "LEVEL": "info"},
			"headers": map[string]any{"X-Meta": "api_key:colonKey789"}},
	}}
	b, _ := json.Marshal(claude)
	os.WriteFile(filepath.Join(uh, ".claude.json"), b, 0o600)
	if m, code := e.run("", "profile", "import", "c", "--from", "claude", "--home", uh); code != 0 {
		t.Fatalf("%v", m)
	}
	mcp, _ := os.ReadFile(filepath.Join(e.home, "mcp", "c.json"))
	for _, v := range []string{"colonTok123", "colonPw456", "colonKey789"} {
		if strings.Contains(string(mcp), v) {
			t.Errorf("colon-form secret %q copied:\n%s", v, mcp)
		}
	}
	if !strings.Contains(string(mcp), "info") {
		t.Error("non-secret lost")
	}
}
