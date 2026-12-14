package askx

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const museStream = `muse: workspace root: /x
{"payload_type":"run.usage","payload":{"models":[{"input_tokens":100,"cached_tokens":40,"output_tokens":5}]}}
{"payload_type":"run.terminal.completed","payload":{"text":"found one"}}`

func TestUnwrapMuseJSON(t *testing.T) {
	text, u, cached, err := unwrapMuseJSON(museStream)
	if err != nil || text != "found one" || u.PromptTokens != 100 || u.TotalTokens != 105 || cached != 40 {
		t.Errorf("got %q %+v %d %v", text, u, cached, err)
	}
	_, _, _, err = unwrapMuseJSON(`{"payload_type":"run.terminal.failed","payload":{"reason":"no access to model"}}`)
	if err == nil || !strings.Contains(err.Error(), "no access to model") {
		t.Errorf("failed run: %v", err)
	}
	if _, _, _, err = unwrapMuseJSON("plain words"); err == nil {
		t.Error("a stream with no final event must be an error")
	}
}

func TestMuseSkillsOff(t *testing.T) {
	old := museSkills
	t.Cleanup(func() { museSkills = old })
	museSkills = func(string) ([]byte, error) {
		return []byte(`{"skills":[{"id":"a","path":"$HOME/a/SKILL.md","scope":"user","activation":"on"},
			{"id":"bundled:git","path":"bundled://git","scope":"bundled","activation":"on"},
			{"id":"bundled:x","path":"bundled://x","scope":"bundled","activation":"off"}]}`), nil
	}
	if got, want := museSkillsOff("muse"), `skills.activation={"bundled":{"bundled:git":"off"},"user":{"$HOME/a/SKILL.md":"off"}}`; got != want {
		t.Errorf("got %s", got)
	}
	museSkills = func(string) ([]byte, error) { return nil, errors.New("gone") }
	if got := museSkillsOff("muse"); got != "" {
		t.Errorf("unreadable list: %q", got)
	}
}

func TestNativePrompt(t *testing.T) {
	got, err := nativePrompt(map[string]any{"messages": []any{
		map[string]any{"role": "system", "content": "SOUL"},
		map[string]any{"role": "user", "content": "one"},
		map[string]any{"role": "assistant", "content": "two"},
		map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "three"}}},
	}})
	if want := "SOUL\n\nEarlier in this conversation:\nuser: one\nassistant: two\n\nthree"; err != nil || got != want {
		t.Errorf("got %q %v", got, err)
	}
}

// A profile name is a command, its soul reaches the CLI as plain text, and its commands are
// offered in a throwaway trusted folder instead of the caller's.
func TestMuseProfileAsCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh script")
	}
	e := newEnv(t)
	bin := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1\" = skills ]; then echo '{\"skills\":[]}'; exit 0; fi\n" +
		"printf '%s\\n' \"$@\" > " + bin + "/argv\npwd > " + bin + "/cwd\n" +
		"while [ $# -gt 0 ]; do [ \"$1\" = --prompt-file ] && cp \"$2\" " + bin + "/prompt; shift; done\n" +
		"cat <<'EOF'\n" + museStream + "\nEOF\n"
	for _, n := range []string{"muse", "askx"} {
		if err := os.WriteFile(filepath.Join(bin, n), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	os.MkdirAll(filepath.Join(e.home, "souls"), 0o755)
	os.WriteFile(filepath.Join(e.home, "souls", "s.md"), []byte("SEARCH SOUL"), 0o600)
	cfg, err := loadConfig(e.home)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Profiles["muse-search"] = &Profile{Style: "muse-cli", Model: "small", Soul: "souls/s.md", CoreTools: "native",
		Commands: []ToolCommand{{Name: "facebook_search", Run: [][]string{{"true"}}}}}
	if err := saveConfig(e.home, cfg); err != nil {
		t.Fatal(err)
	}
	var so, se bytes.Buffer
	code := Main([]string{"muse-search", "--json", "--no-session", "any calls?"}, IO{Stdin: strings.NewReader(""), Stdout: &so, Stderr: &se, Env: func(k string) string { return e.vars[k] }})
	var r response
	if json.Unmarshal(so.Bytes(), &r); code != 0 || r.Answer == nil || *r.Answer != "found one" || r.Tokens == nil || r.Tokens.Input != 100 || r.Tokens.Cached != 40 {
		t.Fatalf("code %d out %s err %s", code, so.String(), se.String())
	}
	read := func(n string) string { b, _ := os.ReadFile(filepath.Join(bin, n)); return strings.TrimSpace(string(b)) }
	if p := read("prompt"); p != "SEARCH SOUL\n\nany calls?" {
		t.Errorf("prompt %q", p)
	}
	argv := read("argv")
	for _, want := range []string{"--model\nsmall", "--trust-workspace", "mcpServers.askx=", "tool-server"} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv lacks %q: %s", want, argv)
		}
	}
	if cwd := read("cwd"); !strings.Contains(cwd, "askx-tools-") {
		t.Errorf("a trusted run must not use the caller's folder: %s", cwd)
	}
	if _, err := os.Stat(read("cwd")); !os.IsNotExist(err) {
		t.Error("temporary folder left behind")
	}
}

func TestProfileCommandName(t *testing.T) {
	e := newEnv(t)
	o := IO{Env: func(k string) string { return e.vars[k] }}
	cfg, _ := loadConfig(e.home)
	cfg.Profiles["finder"] = &Profile{}
	if err := saveConfig(e.home, cfg); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{"finder x": "-p finder x", "default x": "default x", "unknown x": "unknown x"} {
		named, err := nameCommand(strings.Fields(in), o)
		if got := strings.Join(named, " "); err != nil || got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestValidateCommands(t *testing.T) {
	ok := ToolCommand{Name: "a", Run: [][]string{{"echo", "{{query}}"}}}
	muse := Profile{Style: "cli", Preset: "muse", CoreTools: "native", Commands: []ToolCommand{ok}}
	if err := validateCommands("p", muse); err != nil {
		t.Error(err)
	}
	for n, p := range map[string]Profile{
		"not native":    {Style: "cli", Preset: "muse", Commands: []ToolCommand{ok}},
		"not muse":      {Style: "cli", Preset: "claude", CoreTools: "native", Commands: []ToolCommand{ok}},
		"duplicate":     {Style: "cli", Preset: "muse", CoreTools: "native", Commands: []ToolCommand{ok, ok}},
		"model program": {Style: "cli", Preset: "muse", CoreTools: "native", Commands: []ToolCommand{{Name: "a", Run: [][]string{{"{{query}}"}}}}},
	} {
		if validateCommands("p", p) == nil {
			t.Errorf("%s: want an error", n)
		}
	}
}

func TestServeTools(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("echo is a shell builtin")
	}
	in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"find","arguments":{"query":"a b; rm -rf $HOME"}}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"other","arguments":{"query":"x"}}}
`
	var out bytes.Buffer
	cmds := []ToolCommand{{Name: "find", Description: "d", Run: [][]string{{"true"}, {"echo", "{{query}}", "{{query_url}}"}}}}
	if err := serveTools(cmds, strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("want 4 replies, got %d: %s", len(lines), out.String())
	}
	// The query is one argument, never shell text.
	if !strings.Contains(lines[2], "a b; rm -rf $HOME a+b%3B+rm+-rf+%24HOME") || !strings.Contains(lines[2], `"isError":false`) {
		t.Errorf("call: %s", lines[2])
	}
	if !strings.Contains(lines[3], `"isError":true`) {
		t.Errorf("unknown tool: %s", lines[3])
	}
}
