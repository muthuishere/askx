package askx

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// A profile's mcp and skills paths take a leading ~/ as the person's home, as price_hook does.
func TestS16_2_Profile_McpAndSkillsPathsExpandALeadingTilde(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile(filepath.Join(e.home, "mcp.json"), []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(e.home, "sk", "notes")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: notes\ndescription: Take notes\n---\nWrite notes.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	llm := testkit.NewLLMFunc(t, testkit.OpenAI, func(testkit.Request) testkit.Turn { return say("x") })
	e.profile("m", "{does: text, provider: openai, url: "+llm.URL()+", model: mock-small, mcp: ~/mcp.json, skills: [~/sk]}")
	if r, o := e.ask("", "-p", "m", "hi"); o.code != ExitOK {
		t.Fatalf("~/mcp.json is the file in the home directory: %+v %+v", r, o)
	}
	if names := llm.Last().ToolNames(); !slices.Contains(names, "skill") {
		t.Fatalf("the skill under ~/sk is offered: %v", names)
	}
	home := func(k string) string { return map[string]string{"HOME": "/h"}[k] }
	for in, want := range map[string]string{"~": "/h", "~/a/b": "/h/a/b", "/abs/x": "/abs/x", "rel/~/x": "rel/~/x", "${HOME}/y": "/h/y"} {
		if got := expandConfigPath(in, home); got != want {
			t.Errorf("expandConfigPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// A custom decision profile has no endpoint of its own, so one with no url is a config error.
func TestS16_2_Profile_ACustomDecisionProfileWithNoURLIsRefused(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	o := e.run("", "profile", "add", "gate", "--does", "decision", "--provider", "custom")
	if o.code != ExitConfig || !strings.Contains(o.stdout+o.stderr, "profiles.gate.url") {
		t.Fatalf("profile add refuses it with exit 3 naming url: %+v", o)
	}
	if b, _ := os.ReadFile(configPath(e.home)); strings.Contains(string(b), "gate") {
		t.Fatalf("nothing is written: %s", b)
	}
	e.profile("gate", "{does: decision, provider: custom}")
	if o := e.run("", "hi"); o.code != ExitConfig || !strings.Contains(o.stdout+o.stderr, "profiles.gate.url") {
		t.Fatalf("a config that holds one is exit 3 at load, naming the key: %+v", o)
	}
	if o := e.run("", "doctor"); o.code == ExitOK {
		t.Fatalf("doctor reports it: %+v", o)
	}
}

// typesafe has an endpoint of its own, so its url may be left out.
func TestS16_2_Profile_ATypesafeDecisionProfileNeedsNoURL(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("ok"))
	e.profile("gate", "{does: decision, provider: typesafe}")
	if r, o := e.ask("", "hi"); o.code != ExitOK {
		t.Fatalf("the config loads: %+v %+v", r, o)
	}
}

// audit.keep_days: 0 keeps every audit file; nothing is pruned.
func TestS16_10_Audit_KeepDaysZeroKeepsEverything(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	e.set("audit: {keep_days: 0}")
	old := filepath.Join(e.home, "audit", "2000-01-01.jsonl")
	os.MkdirAll(filepath.Dir(old), 0o700)
	os.WriteFile(old, []byte(`{"ts":"2000-01-01T00:00:00Z"}`+"\n"), 0o600)
	if o := e.run("", "hi"); o.code != ExitOK {
		t.Fatalf("%+v", o)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("keep_days 0 removes nothing: %v", err)
	}
	if o := e.run("", "config", "get", "audit.keep_days"); strings.TrimSpace(o.stdout) != "0" {
		t.Fatalf("0 is kept as 0, not replaced by the default: %+v", o)
	}
}

// session show cuts each message at 200 characters; --whole prints all of it. messages is the
// same command, remove is delete, and path prints the directory.
func TestS16_0_Session_ShowWholeMessagesRemoveAndPath(t *testing.T) {
	e := newEnv(t)
	long := strings.Repeat("word ", 100)
	e.mock("m", testkit.OpenAI, say(long))
	if _, o := e.ask("", "--session", "s1", "hi"); o.code != ExitOK {
		t.Fatalf("%+v", o)
	}
	lens := func(args ...string) int {
		t.Helper()
		m, o := e.cmd(args...)
		if o.code != ExitOK {
			t.Fatalf("%v: %+v", args, o)
		}
		n := 0
		for _, x := range m["messages"].([]any) {
			n = max(n, len(x.(map[string]any)["text"].(string)))
		}
		return n
	}
	if n := lens("session", "show", "s1"); n != 203 {
		t.Fatalf("show cuts at 200 characters and adds ...: %d", n)
	}
	if n := lens("session", "show", "s1", "--whole"); n < 490 {
		t.Fatalf("--whole shows the whole text: %d", n)
	}
	if n := lens("session", "messages", "s1"); n != 203 {
		t.Fatalf("messages is show: %d", n)
	}
	if o := e.run("", "session", "show", "s1", "--"+"full"); o.code != ExitUsage {
		t.Fatalf("the old flag name is gone: %+v", o)
	}
	if m, o := e.cmd("session", "path"); o.code != ExitOK || m["dir"] != sessionDir(e.home) {
		t.Fatalf("path: %v %+v", m, o)
	}
	if m, o := e.cmd("session", "remove", "s1"); o.code != ExitOK || m["deleted"] != "s1" {
		t.Fatalf("remove: %v %+v", m, o)
	}
	if m, _ := e.cmd("session", "list"); len(m["sessions"].([]any)) != 0 {
		t.Fatalf("the session is gone: %v", m)
	}
}
