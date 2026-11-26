package askx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Re-review of f9e0772: these fail on that commit.

func TestDanglingSymlinkDenied(t *testing.T) {
	// pre-existing dangling link
	outside := filepath.Join(t.TempDir(), "g.txt")
	e := newEnv(t, toolCall("write", map[string]any{"path": "g.txt", "content": "x"}), text("done"))
	if err := os.Symlink(outside, filepath.Join(e.work, "g.txt")); err != nil {
		t.Skip(err)
	}
	m, code := e.run("", "write g.txt")
	if code != ExitDenied || m["status"] != "error" {
		t.Fatalf("pre-existing dangling link: %v %d", m, code)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("write created the file outside the workdir through a dangling link")
	}

	// dangling link created by bash in the same run, then written through
	outside2 := filepath.Join(t.TempDir(), "h.txt")
	e2 := newEnv(t,
		toolCall("bash", map[string]any{"command": "ln -s " + outside2 + " h.txt"}),
		toolCall("write", map[string]any{"path": "h.txt", "content": "x"}),
		text("done"))
	m, code = e2.run("", "link and write")
	if code != ExitDenied {
		t.Fatalf("bash-created dangling link: %v %d", m, code)
	}
	if _, err := os.Lstat(filepath.Join(e2.work, "h.txt")); err != nil {
		t.Fatal("bash did not create the link; test is not exercising the case")
	}
	if _, err := os.Stat(outside2); err == nil {
		t.Fatal("write followed a bash-created dangling link out of the workdir")
	}

	// dangling link to a directory, written below it
	outDir := filepath.Join(t.TempDir(), "missing-dir")
	e3 := newEnv(t, toolCall("write", map[string]any{"path": "d/x.txt", "content": "x"}), text("done"))
	os.Symlink(outDir, filepath.Join(e3.work, "d"))
	if _, code := e3.run("", "write"); code != ExitDenied {
		t.Fatalf("dangling dir link: exit %d", code)
	}

	// a link loop is denied, not followed forever
	e4 := newEnv(t, toolCall("write", map[string]any{"path": "a", "content": "x"}), text("done"))
	os.Symlink("b", filepath.Join(e4.work, "a"))
	os.Symlink("a", filepath.Join(e4.work, "b"))
	if _, code := e4.run("", "write"); code != ExitDenied {
		t.Fatalf("link loop: exit %d", code)
	}

	// an in-workdir dangling link is still allowed
	e5 := newEnv(t, toolCall("write", map[string]any{"path": "ok.txt", "content": "x"}), text(""))
	os.Symlink("real/ok.txt", filepath.Join(e5.work, "ok.txt"))
	os.MkdirAll(filepath.Join(e5.work, "real"), 0o755)
	if m, code := e5.run("", "write"); code != 0 {
		t.Fatalf("in-workdir link denied: %v %d", m, code)
	}
}

func TestImportScrubsEmbeddedKeyValueSecrets(t *testing.T) {
	e := newEnv(t, text("x"))
	uh := t.TempDir()
	vals := []string{"Hunter2pw", "sekritPwd9", "tok3nValue", "k3yVal"}
	claude := map[string]any{"mcpServers": map[string]any{
		"sql": map[string]any{"command": "sql-mcp",
			"args": []any{"--conn", "Server=db;User Id=sa;Password=" + vals[0] + ";"},
			"env":  map[string]any{"CONN_STR": "host=h user=u pwd=" + vals[1], "OPTIONS": "mode=ro,token=" + vals[2], "LEVEL": "debug"}},
		"api": map[string]any{"type": "http", "url": "https://a.example.com/mcp", "headers": map[string]any{"X-Opts": "region=eu; api_key=" + vals[3]}},
	}}
	b, _ := json.Marshal(claude)
	os.WriteFile(filepath.Join(uh, ".claude.json"), b, 0o600)
	m, code := e.run("", "profile", "import", "k", "--from", "claude", "--home", uh)
	if code != 0 {
		t.Fatalf("%v", m)
	}
	mcp, _ := os.ReadFile(filepath.Join(e.home, "mcp", "k.json"))
	for _, v := range vals {
		if strings.Contains(string(mcp), v) {
			t.Errorf("embedded secret %q copied:\n%s", v, mcp)
		}
	}
	if !strings.Contains(string(mcp), "debug") {
		t.Errorf("non-secret value lost:\n%s", mcp)
	}
}
