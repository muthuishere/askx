package askx

import (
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
	m, o := e.cmd("install")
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

func TestS16_0_Install_TakesNoFlags(t *testing.T) {
	e := newEnv(t)
	if o := e.run("", "install", "--dir", t.TempDir()); o.code != ExitUsage {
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
