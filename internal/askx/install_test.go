package askx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestS16_0_Install_WritesTheSkillIntoDetectedHostsAndUninstallRemovesIt(t *testing.T) {
	e := newEnv(t)
	skills := filepath.Join(e.home, ".claude", "skills")
	if err := os.MkdirAll(filepath.Dir(skills), 0o755); err != nil { // the agent is installed when its directory exists
		t.Fatal(err)
	}
	m, o := e.cmd("init", "--hosts")
	if o.code != 0 || m["status"] != "ok" {
		t.Fatalf("%v %+v", m, o)
	}
	b, err := os.ReadFile(filepath.Join(skills, "askx", "SKILL.md"))
	if err != nil || !strings.HasPrefix(string(b), "---\nname: askx") {
		t.Fatalf("%v %q", err, b)
	}
	if _, err := os.Stat(filepath.Join(e.home, ".codex", "skills", "askx")); err == nil {
		t.Fatal("installed into a host that is not there")
	}
	e.run("", "uninstall")
	if _, err := os.Stat(filepath.Join(skills, "askx")); err == nil {
		t.Fatal("uninstall left the skill")
	}
}

func TestInstall_SomeoneWithOnlyOpenCodeGetsTheSkill(t *testing.T) {
	e := newEnv(t)
	e.hostHome(".config/opencode")
	e.cmd("init", "--hosts")
	if _, err := os.Stat(filepath.Join(e.home, ".config", "opencode", "skills", "askx", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
}

func TestInstall_IsGoneAndIsNotAPrompt(t *testing.T) {
	e := newEnv(t)
	if o := e.run("", "install"); o.code != ExitUsage || !strings.Contains(o.stdout+o.stderr, "askx init") {
		t.Fatalf("%+v", o)
	}
}

func TestAgentAdd_ReachesTheCodingAgentsThatHaveTheSkill(t *testing.T) {
	e := newEnv(t)
	e.hostHome(".claude", ".codex")
	exported := filepath.Join(e.home, ".claude", "agents", "askx-plan.md")
	there := func(p string) bool { _, err := os.Stat(p); return err == nil }

	e.cmd("agent", "add", "plan")
	if there(exported) {
		t.Fatal("written into a host that was not set up")
	}
	e.cmd("agent", "remove", "plan")
	e.cmd("init", "--hosts")
	if m, o := e.cmd("agent", "add", "plan"); o.code != ExitOK || !there(exported) || len(m["hosts"].([]any)) != 2 {
		t.Fatalf("%v %+v", m, o)
	}
	if e.cmd("agent", "remove", "plan"); there(exported) {
		t.Fatal("a removed agent stayed in the host")
	}
	e.cmd("uninstall")
	if e.cmd("agent", "add", "plan"); there(exported) {
		t.Fatal("askx uninstall was undone by agent add")
	}
}

func TestInit_HelpIsHelpAndChangesNothing(t *testing.T) {
	e := newEnv(t)
	if o := e.run("", "init", "--help"); o.code != ExitOK || !strings.HasPrefix(o.stdout, "askx init") {
		t.Fatalf("%+v", o)
	}
	if _, err := os.Stat(configPath(e.home)); err == nil {
		t.Fatal("init --help wrote a config")
	}
}

// The first install sets up the coding agents: askx init does it, so nobody has
// to know a second command.
func TestS16_0_Init_GivesTheHostsTheSkillAndTheAgentsUnlessToldNotTo(t *testing.T) {
	initWith := func(e *env) (map[string]any, int) {
		o, so, _ := ioFor(e.vars)
		deps := initDeps{lookPath: func(string) (string, error) { return "", os.ErrNotExist }, probeModels: probeOpenAIModels,
			ollamaURL: "http://127.0.0.1:1/v1", localURL: "http://127.0.0.1:1/v1", hosts: installHosts}
		code := runInit(o, deps)
		var m map[string]any
		if err := json.Unmarshal(so.Bytes(), &m); err != nil {
			t.Fatalf("one object: %q %v", so, err)
		}
		return m, code
	}
	host := func(t *testing.T) (*env, string, string) {
		e := newEnv(t)
		if err := os.MkdirAll(filepath.Join(e.home, ".claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		return e, filepath.Join(e.home, ".claude", "skills", "askx", "SKILL.md"), filepath.Join(e.home, ".claude", "agents", "askx-reviewer.md")
	}

	e, skill, agent := host(t)
	e.globalAgent("reviewer", "---\ndoes: text\ndescription: Review a diff\n---\nReview it.\n")
	m, code := initWith(e)
	if code != ExitOK || len(m["installed"].([]any)) != 2 {
		t.Fatalf("%d %v", code, m)
	}
	for _, p := range []string{skill, agent} {
		if _, err := os.Stat(p); err != nil {
			t.Error(err)
		}
	}

	e, skill, _ = host(t)
	e.vars[noHostsEnv] = "1"
	if m, code := initWith(e); code != ExitOK || m["installed"] != nil {
		t.Fatalf("%d %v", code, m)
	}
	if _, err := os.Stat(skill); err == nil {
		t.Error("told not to, and it wrote the skill")
	}

	// a broken agent does not undo the config that init wrote
	e, _, _ = host(t)
	e.globalAgent("bad", "---\ndoes: nothing\n---\n")
	if m, code := initWith(e); code != ExitOK || m["agents_skipped"] == nil || m["config"] == nil {
		t.Fatalf("%d %v", code, m)
	}
}

// Each command the skill teaches for agents and profiles works as written.
func TestS7_Skill_TeachesHowToMakeAgentsAndProfilesAndTheCommandsWork(t *testing.T) {
	for _, want := range []string{"askx agent add", "askx agent show", "askx agent remove", "askx profile list", "askx profile add",
		"askx profile show", "askx profile test", "askx profile remove", "askx config set profiles.", "askx config set defaults.text", ".askx/agents/"} {
		if !strings.Contains(skillText, want) {
			t.Errorf("the skill must teach %q", want)
		}
	}
	e := newEnv(t)
	for _, args := range [][]string{
		{"profile", "add", "claude", "--does", "text", "--provider", "anthropic", "--model", "m1", "--key-env", "ANTHROPIC_API_KEY"},
		{"profile", "add", "local", "--does", "text", "--provider", "openai", "--url", "http://127.0.0.1:11434/v1", "--model", "qwen3:4b"},
		{"config", "set", "profiles.local.model", "m2"},
		{"config", "set", "defaults.text", "local"},
		{"profile", "list"},
		{"profile", "show", "local"},
		{"agent", "add", "sql-check", "--does", "text", "--description", "Check a SQL migration", "--tools", "none", "--body", "Check it."},
		{"agent", "show", "sql-check"},
		{"agent", "list"},
		{"agent", "remove", "sql-check"},
		{"profile", "remove", "claude"},
	} {
		if o := e.run("", args...); o.code != ExitOK {
			t.Errorf("askx %s: exit %d %s%s", strings.Join(args, " "), o.code, o.stdout, o.stderr)
		}
	}
	cfg, err := loadConfig(e.home)
	if err != nil || cfg.Profiles["local"].Model != "m2" || cfg.Defaults.Text != "local" || cfg.Profiles["claude"] != nil {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestS16_0_Install_TakesNoFlags(t *testing.T) {
	e := newEnv(t)
	if o := e.run("", "uninstall", "--dir", t.TempDir()); o.code != ExitUsage {
		t.Fatalf("exit %d", o.code)
	}
}

func TestS17_Skill_CopiesMatch(t *testing.T) {
	b, err := os.ReadFile("../../skills/askx/SKILL.md")
	if err != nil {
		t.Skip(err)
	}
	if string(b) != skillText {
		t.Fatal("skills/askx/SKILL.md differs from internal/askx/assets/SKILL.md: run task skill:sync")
	}
}

func TestS16_0_Help_TopicsExist(t *testing.T) {
	for _, tp := range []string{"output", "tools", "permissions", "profiles", "agents", "composition", "decide", "media", "budget", "config", "audit", "serve", "exit"} {
		if s, ok := helpTopic(tp); !ok || len(s) < 20 {
			t.Errorf("help %s missing", tp)
		}
	}
	if _, ok := helpTopic("nonsense"); ok {
		t.Error("unknown topic accepted")
	}
}

// The embedded help is read by people and by models, so it names no flag, command or file that was
// removed (the check of milestone M9 in section 18, with the removed surface of section 2).
func TestS18_M9_HelpMentionsNothingThatWasRemoved(t *testing.T) {
	help := strings.ToLower(helpText)
	for _, gone := range removedNames {
		if strings.Contains(help, gone) {
			t.Errorf("the help still mentions %q", gone)
		}
	}
}
