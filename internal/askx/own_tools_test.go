package askx

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

func (e *env) ownProfile(name, log string, runs ...testkit.CLIReply) {
	e.t.Helper()
	e.profile(name, fmt.Sprintf("{does: text, provider: cli, tools: own, %s}", procFlow(testkit.CLIScript{Log: log, Runs: runs}.Proc(e.t))))
}

func TestOwn_TheProgramIsAskedInPlainWordsAndItsPlainAnswerIsTheAnswer(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "cli.log")
	e.ownProfile("tool", log, testkit.CLIReply{Stdout: "fox.png\n"}, testkit.CLIReply{Stdout: "{\"it\": \"was a fox\"}\n"})
	r, o := e.ask("", "--session", "s", "--system", "You draw.", "draw a fox")
	if o.code != 0 || r.Answer != "fox.png" {
		t.Fatalf("%+v %+v", r, o)
	}
	if r, o = e.ask("", "--session", "s", "--system", "You draw.", "what was it"); o.code != 0 || r.Answer != "{\"it\": \"was a fox\"}" {
		t.Fatalf("%+v %+v", r, o)
	}
	ps := prompts(t, log)
	if len(ps) != 2 {
		t.Fatalf("each call runs the program once: %q", ps)
	}
	for _, p := range ps {
		if !strings.HasPrefix(p, "You draw.") || strings.Contains(p, "openai_") || strings.Contains(p, "tools of your own") {
			t.Errorf("not plain words: %q", p)
		}
	}
	if !strings.HasSuffix(ps[0], "draw a fox") || !strings.Contains(ps[1], "Person: draw a fox\n\nYou: fox.png") || !strings.HasSuffix(ps[1], "what was it") {
		t.Errorf("the task, or what was said before it, is missing: %q", ps)
	}
}

func TestOwn_ATaskIsNeverDoneTwice(t *testing.T) {
	e := newEnv(t)
	for name, run := range map[string]testkit.CLIReply{"empty": {Stdout: "\n"}, "schema": {Stdout: "not json\n"}} {
		log := filepath.Join(t.TempDir(), "cli.log")
		e.ownProfile(name, log, run)
		args := []string{"-p", name, "draw a fox"}
		if name == "schema" {
			args = append([]string{"--schema", "{\"type\":\"object\"}"}, args...)
		}
		if _, o := e.ask("", args...); o.code != ExitError {
			t.Errorf("%s: %+v", name, o)
		}
		if n := len(prompts(t, log)); n != 1 {
			t.Errorf("%s: the program ran %d times", name, n)
		}
	}
}

func TestOwn_IsOnlyForACliProfile(t *testing.T) {
	e := newEnv(t)
	e.mock("api", testkit.OpenAI, say("x"))
	if _, o := e.ask("", "-p", "api", "--tools", "own", "hi"); o.code != ExitConfig || !strings.Contains(o.stdout+o.stderr, "provider: cli") {
		t.Errorf("%+v", o)
	}
	if err := (&Config{Tools: ToolsOwn}).validate(); err == nil {
		t.Error("own was taken for every call")
	}
}

func TestOwn_ARequestCannotTurnItIntoAnotherSetOfTools(t *testing.T) {
	for _, c := range []struct {
		mode, base string
		raises     bool
	}{
		{ToolsNone, ToolsOwn, false}, {ToolsOwn, ToolsOwn, false},
		{ToolsStandard, ToolsOwn, true}, {ToolsFreehand, ToolsOwn, true}, {ToolsCode, ToolsOwn, true},
		{ToolsOwn, ToolsNone, true}, {ToolsOwn, ToolsCode, true},
		{ToolsStandard, ToolsCode, false}, {ToolsCode, ToolsStandard, true},
	} {
		if got := raisesTools(c.mode, c.base); got != c.raises {
			t.Errorf("%s from %s: %v", c.mode, c.base, got)
		}
	}
}
