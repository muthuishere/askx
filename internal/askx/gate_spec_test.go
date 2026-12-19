package askx

import (
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// A file tool that reaches outside the workdir is a secure operation, a read as much as a write:
// under deny it ends the run with exit 6 and is never left to the model as a tool error.
func TestS9_Policy_ReadOutsideWorkdirUnderDenyEndsTheRun(t *testing.T) {
	for _, tool := range []string{"read", "grep", "glob"} {
		t.Run(tool, func(t *testing.T) {
			e := newEnv(t) // approve: deny is the default
			out := e.outside("secret.txt", "the secret")
			args := map[string]any{"filePath": out, "path": out}
			if tool != "read" {
				args = map[string]any{"pattern": "secret", "path": out}
			}
			llm := e.mock("m", testkit.OpenAI, call(tool, args), say("done"))
			r, _ := e.ask("", "look outside")
			if r.ExitCode != ExitDenied || r.Status != "denied" {
				t.Fatalf("a %s outside the workdir under deny must end the run as denied: %+v", tool, r)
			}
			if !strings.Contains(r.Error, "outside working directory") {
				t.Fatalf("the refusal names the rule: %q", r.Error)
			}
			if llm.Hits() != 1 {
				t.Fatalf("the run went on after the denial: %d completions", llm.Hits())
			}
		})
	}
}

// A read inside the workdir is allowed in every mode.
func TestS9_Policy_ReadInsideWorkdirUnderDenyIsAllowed(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, call("glob", map[string]any{"pattern": "*"}), say("done"))
	if r, _ := e.ask("", "look here"); r.ExitCode != ExitOK {
		t.Fatalf("%+v", r)
	}
}

// The refusal offers --session only where a session would stop the run: a freehand run never
// stops (section 14), so its refusal does not name it.
func TestS9_Approval_NoAskerHintNamesSessionOnlyWhereTheRunCanStop(t *testing.T) {
	bash := func(e *env) testkit.Turn {
		return call("bash", map[string]any{"command": "true", "workdir": e.outside("d.txt", "x") + "/.."})
	}
	e := newEnv(t).set("approve: ask")
	e.mock("m", testkit.OpenAI, bash(e), say("done"))
	r, _ := e.ask("", "run it")
	if r.ExitCode != ExitDenied || !strings.Contains(r.Error, "needs approval") || !strings.Contains(r.Error, "--session") {
		t.Fatalf("a standard run is told about --session: %+v", r)
	}

	e = newEnv(t).set("approve: ask")
	e.mock("m", testkit.OpenAI, bash(e), say("done"))
	r, _ = e.ask("", "--tools", "freehand", "run it")
	if r.ExitCode == ExitConfig {
		t.Skipf("this machine cannot host the freehand harness: %s", r.Error)
	}
	if r.ExitCode != ExitDenied || !strings.Contains(r.Error, "needs approval") {
		t.Fatalf("freehand with nobody to ask is deny: %+v", r)
	}
	if strings.Contains(r.Error, "--session") {
		t.Fatalf("a freehand run never stops, so --session would not help: %q", r.Error)
	}
}
