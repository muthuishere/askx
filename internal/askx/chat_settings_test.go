package askx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

func (p *chatPage) defaultChoice() string {
	p.t.Helper()
	got := ""
	for _, c := range p.do("GET", "/chat/api/state", nil, nil).object(p.t)["choices"].([]any) {
		if x := c.(map[string]any); x["default"] == true {
			got += x["kind"].(string) + " " + x["name"].(string)
		}
	}
	return got
}

func TestChat_TheDefaultAgentIsChosenInTheSettings(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("OK"))
	e.useDefault("text", "m")
	e.globalAgent("helper", "---\ndoes: text\ndescription: d\nprofile: m\n---\nx\n")
	p := e.chat()
	if a := p.do("POST", "/chat/api/settings/default", map[string]any{"kind": "agent", "name": "helper"}, nil); a.status != 401 {
		t.Fatalf("without a sign-in: %d", a.status)
	}
	p.signIn()
	if d := p.defaultChoice(); d != "profile m" {
		t.Errorf("at first: %q", d)
	}
	p.must("settings/default", map[string]any{"kind": "agent", "name": "helper"})
	if d := p.defaultChoice(); d != "agent helper" {
		t.Errorf("chosen: %q", d)
	}
	if o := e.run("", "config", "get", "chat.agent"); strings.TrimSpace(o.stdout) != "@helper" {
		t.Errorf("%q %s", o.stdout, o.stderr)
	}
	if a := p.do("POST", "/chat/api/settings/default", map[string]any{"kind": "agent", "name": "nobody"}, nil); a.status != 409 {
		t.Errorf("one that is not there: %d", a.status)
	}
	p.must("settings/remove", map[string]any{"name": "helper"})
	if d := p.defaultChoice(); d != "profile m" {
		t.Errorf("after it was removed: %q", d)
	}
}

func TestChat_AnAgentIsMadeChangedAndRemoved(t *testing.T) {
	e := newEnv(t)
	m := e.mock("m", testkit.OpenAI, say("SOUP"))
	e.useDefault("text", "m")
	p := e.chat().signIn()
	file := filepath.Join(e.home, "agents", "recipe-helper.md")
	form := map[string]any{"new": true, "name": " Recipe helper! ", "description": "", "body": "You help me cook.\nOne recipe.", "profile": "", "tools": false}
	if n := p.must("settings/agent", form)["name"]; n != "recipe-helper" {
		t.Fatalf("%v", n)
	}
	b, _ := os.ReadFile(file)
	if s := string(b); !strings.Contains(s, "description: You help me cook.\n") || !strings.Contains(s, "tools: none") {
		t.Errorf("%s", s)
	}
	id := p.start("agent", "recipe-helper", "eggs")
	p.until(id, turnDone)
	if s := bodyOf(m.Last()); !strings.Contains(s, "You help me cook.") {
		t.Errorf("its instructions are not used: %s", s)
	}
	for why, bad := range map[string]map[string]any{
		"twice": form, "no name": {"new": true, "name": " ! ", "body": "x"}, "no instructions": {"new": true, "name": "x", "body": " "},
		"a profile that is not there": {"new": true, "name": "x", "body": "x", "profile": "nope"}, "a path": {"name": "../askx", "body": "x"}, "not there": {"name": "x", "body": "x"},
	} {
		if a := p.do("POST", "/chat/api/settings/agent", bad, nil); a.status != 409 {
			t.Errorf("%s: %d %s", why, a.status, a.body)
		}
	}
	if a := p.do("POST", "/chat/api/settings/agent", map[string]any{"new": true, "name": "x", "body": "x", "tools": "own"}, nil); a.status != 400 {
		t.Errorf("a tools mode by name: %d", a.status)
	}

	// a change keeps what the form does not show
	os.WriteFile(file, []byte("---\ndoes: text\ndescription: d\nprofile: m\nmodel: big\ntools: code\nbudget: {tokens: 5k}\n---\nold\n"), 0o644)
	p.must("settings/agent", map[string]any{"name": "recipe-helper", "description": "Cooks", "body": "new", "profile": "m", "tools": true})
	b, _ = os.ReadFile(file)
	for _, want := range []string{"model: big", "tools: code", "5k", "description: Cooks", "\nnew\n"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%q is not in %s", want, b)
		}
	}
	kept := p.must("settings/remove", map[string]any{"name": "recipe-helper"})["kept"].(string)
	if c, err := os.ReadFile(kept); err != nil || string(c) != string(b) {
		t.Errorf("the file is not kept: %v", err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("it is still there")
	}
	if a := p.do("POST", "/chat/api/settings/remove", map[string]any{"name": "../askx"}, nil); a.status != 409 {
		t.Errorf("a path: %d", a.status)
	}
	if s := string(p.do("GET", "/chat/api/settings", nil, nil).body); strings.Contains(s, "recipe-helper") || !strings.Contains(s, `"label_none"`) {
		t.Errorf("%s", s)
	}
}
