package askx

import (
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// A session is a conversation; each call that joins it brings its own instructions. An agent that
// is asked in a session another one began must work as itself, and know what was said.
func TestS16_0_Session_AnAgentThatJoinsHasItsOwnInstructions(t *testing.T) {
	const painter, reviewer = "You paint. Run genimage and nothing else.", "You review. Never write."
	forEachWire(t, []testkit.Turn{say("hi"), say("painted"), say("reviewed"), say("plain")}, func(t *testing.T, e *env, llm *testkit.LLM) {
		e.globalAgent("painter", "---\ndoes: text\ndescription: d\n---\n"+painter+"\n")
		e.globalAgent("reviewer", "---\ndoes: text\ndescription: d\n---\n"+reviewer+"\n")
		join := func(want string, args ...string) {
			t.Helper()
			if r, o := e.ask("", append(args, "--session", "s")...); o.code != 0 {
				t.Fatalf("%+v %+v", r, o)
			}
			req := llm.Last()
			if got := ownSystem(req.System()); got != want {
				t.Fatalf("system prompt %q, want %q", got, want)
			}
			n := 0
			for _, m := range req.Messages() {
				if msgField(m, "role") == "system" {
					n++
				}
			}
			if n > 1 || !strings.Contains(mustJSON(req.Messages()), "whats your name") {
				t.Fatalf("%d system messages in %s", n, mustJSON(req.Messages()))
			}
		}
		join(defaultSystem, "whats your name")
		before, _ := e.cmd("session", "show", "s")
		join(painter, "@painter", "draw a rabbit")
		join(reviewer, "@reviewer", "look at it")
		join(defaultSystem, "and now without an agent")
		after, _ := e.cmd("session", "show", "s")
		ids := func(m map[string]any) (out []string) {
			for _, x := range m["messages"].([]any) {
				out = append(out, x.(map[string]any)["id"].(string))
			}
			return out
		}
		b, a := ids(before), ids(after)
		if len(a) != len(b)+6 || strings.Join(a[:len(b)], " ") != strings.Join(b, " ") {
			t.Fatalf("the messages keep their IDs when the agent changes: %v, then %v", b, a)
		}
	})
}

// The Anthropic API takes the system prompt beside the messages, the others as the first one.
func TestS16_0_Session_TheSystemPromptCrossesBetweenAPIs(t *testing.T) {
	e := newEnv(t)
	oa := e.mock("oa", testkit.OpenAI, say("one"), say("three"))
	an := e.mock("an", testkit.Anthropic, say("two"))
	for _, c := range []struct {
		profile string
		llm     *testkit.LLM
	}{{"oa", oa}, {"an", an}, {"oa", oa}} {
		sys := "instructions for " + c.profile
		if r, o := e.ask("", "-p", c.profile, "--session", "s", "--system", sys, "go on"); o.code != 0 {
			t.Fatalf("%+v %+v", r, o)
		}
		req := c.llm.Last()
		if got := ownSystem(req.System()); got != sys {
			t.Fatalf("%s: system prompt %q", c.profile, got)
		}
		if c.profile == "an" && strings.Contains(mustJSON(req.Messages()), `"system"`) {
			t.Fatalf("a system message went to the Anthropic API: %s", mustJSON(req.Messages()))
		}
	}
	if !strings.Contains(mustJSON(oa.Last().Messages()), "two") {
		t.Fatal("the answer of the other API is missing")
	}
}

// askx serve keeps the process of a session warm; the instructions of the next agent reach it.
func TestS11_Warm_AnAgentThatJoinsHasItsOwnInstructions(t *testing.T) {
	e := newEnv(t)
	log := e.path("acp.ndjson")
	e.acpProfile("agent", testkit.ACPScript{Log: log, Turns: acpTurns("one", "two")})
	e.globalAgent("painter", "---\ndoes: text\ndescription: d\n---\nYou paint.\n")
	s := e.serve()
	s.ask(map[string]any{"prompt": "first", "session": "w"})
	if r := s.ask(map[string]any{"prompt": "second", "session": "w", "agent": "painter"}); r.ExitCode != 0 {
		t.Fatalf("%+v", r)
	}
	ps := promptsOf(t, log)
	if last := mustJSON(ps[len(ps)-1]); len(ps) != 2 || !strings.Contains(last, "You paint.") || strings.Contains(last, defaultSystem[:40]) {
		t.Fatalf("%s", last)
	}
}
