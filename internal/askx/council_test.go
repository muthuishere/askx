package askx

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

func bodyOf(r testkit.Request) string { b, _ := json.Marshal(r.Body); return string(b) }

func TestCouncil_MembersAnswerEachOtherAndTheCallersModelSettlesIt(t *testing.T) {
	e := newEnv(t)
	a := e.mock("one", testkit.OpenAI, say("ONE-FIRST"), say("ONE-SECOND"))
	b := e.mock("two", testkit.Anthropic, say("TWO-FIRST"), say("TWO-SECOND"))
	j := e.mock("judge", testkit.OpenAI, say("USE ONE"))
	res, _ := e.ask("", "-p", "judge", "--ask", "one,two", "--rounds", "2", "Postgres or SQLite?")
	if res.ExitCode != ExitOK || res.Answer != "USE ONE" {
		t.Fatalf("got %+v", res)
	}
	if a.Hits() != 2 || b.Hits() != 2 || j.Hits() != 1 {
		t.Fatalf("hits %d %d %d", a.Hits(), b.Hits(), j.Hits())
	}
	first, second, last := bodyOf(a.Requests()[0]), bodyOf(a.Requests()[1]), bodyOf(j.Last())
	if !strings.Contains(first, "Postgres or SQLite?") || strings.Contains(first, "TWO-FIRST") {
		t.Errorf("the first round must hold the question and no other answer: %s", first)
	}
	if !strings.Contains(second, "TWO-FIRST") || !strings.Contains(second, "ONE-FIRST") {
		t.Errorf("the second round must hold both first answers: %s", second)
	}
	if reply := bodyOf(b.Requests()[1]); !strings.Contains(reply, "ONE-SECOND") || strings.Contains(reply, "ONE-FIRST") {
		t.Errorf("after the first round they take turns, so two replies to the latest of one: %s", reply)
	}
	if !strings.Contains(last, "ONE-SECOND") || !strings.Contains(last, "TWO-SECOND") || strings.Contains(last, "ONE-FIRST") || !strings.Contains(last, "Postgres or SQLite?") {
		t.Errorf("the judge must see the question and the last answers: %s", last)
	}
	for _, r := range append(a.Requests(), j.Requests()...) {
		if n := r.ToolNames(); len(n) != 0 {
			t.Errorf("nobody in a council has tools unless a file asks: %v", n)
		}
	}
	if len(res.Council) != 2 || res.Council[0].Member != "one" || res.Council[0].Answer != "ONE-SECOND" || res.Council[1].Rounds != 2 || strings.Join(res.Council[1].Turns, " ") != "TWO-FIRST TWO-SECOND" {
		t.Errorf("council %+v", res.Council)
	}
	recs := e.auditRecords()
	if len(recs) != 5 {
		t.Fatalf("%d audit records, want 5", len(recs))
	}
	for _, r := range recs {
		if r.RunID != res.RunID || r.CallID != res.CallID && (r.ParentID != res.CallID || r.Depth != 1) {
			t.Errorf("a member must be a child in the run: %+v", r)
		}
	}
}

func TestCouncil_AnAgentWithMembersIsAnAgentLikeAnyOther(t *testing.T) {
	e := newEnv(t)
	e.mock("one", testkit.OpenAI, say("ONE"))
	two := e.mock("two", testkit.OpenAI, say("TWO"))
	j := e.mock("judge", testkit.OpenAI, say("SETTLED"))
	e.useDefault("text", "judge")
	e.globalAgent("critic", "---\ndoes: text\ndescription: d\nprofile: two\n---\nYou are the critic.")
	e.globalAgent("panel", "---\ndoes: text\ndescription: d\nask: [one, '@critic']\n---\nJUDGE BODY")
	res, _ := e.ask("", "@panel", "q")
	if res.Answer != "SETTLED" || !strings.Contains(bodyOf(j.Last()), "JUDGE BODY") || !strings.Contains(bodyOf(two.Last()), "You are the critic.") {
		t.Fatalf("got %+v", res)
	}
	s := e.serve()
	a := s.send("POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "askx_panel", "arguments": map[string]any{"prompt": "q"}}}, "Bearer "+serveToken)
	if !strings.Contains(string(a.body), "SETTLED") {
		t.Errorf("over MCP: %s", a.body)
	}
}

func TestCouncil_FromTheLibrary(t *testing.T) {
	e := newEnv(t)
	e.mock("one", testkit.OpenAI, say("ONE"))
	e.mock("two", testkit.OpenAI, say("TWO"))
	e.mock("judge", testkit.OpenAI, say("OK"))
	c, err := New(WithHome(e.home), WithEnv(func(k string) string { return e.vars[k] }))
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Ask(context.Background(), "q", WithProfile("judge"), WithCouncil(1, "one", "two"))
	if err != nil || res.Answer != "OK" || len(res.Council) != 2 {
		t.Fatalf("%v %+v", err, res)
	}
}

func TestCouncil_ACouncilCanBeAMember(t *testing.T) {
	e := newEnv(t)
	e.mock("one", testkit.OpenAI, say("ONE"))
	e.mock("two", testkit.OpenAI, say("TWO"))
	e.mock("judge", testkit.OpenAI, say("INNER"), say("OUTER"))
	e.useDefault("text", "judge")
	e.globalAgent("inner", "---\ndoes: text\ndescription: d\nask: [one, two]\n---\n")
	res, _ := e.ask("", "--ask", "one,@inner", "q")
	if res.Answer != "OUTER" || res.Council[1].Answer != "INNER" {
		t.Fatalf("got %+v", res)
	}
}

func TestCouncil_AMemberThatFailsIsLeftOutAndNamed(t *testing.T) {
	e := newEnv(t)
	e.mock("one", testkit.OpenAI, say("ONE"))
	e.mock("two", testkit.OpenAI, say("TWO"))
	e.mock("bad", testkit.OpenAI, testkit.Turn{Status: 400, Error: "broken"})
	j := e.mock("judge", testkit.OpenAI, say("OK"))
	res, o := e.ask("", "-p", "judge", "--ask", "one,bad,two", "q")
	if res.ExitCode != ExitOK || res.Council[1].Status != StatusError || !strings.Contains(o.stderr, "bad did not answer") {
		t.Fatalf("got %+v, stderr %q", res, o.stderr)
	}
	res, _ = e.ask("", "-p", "judge", "--ask", "one,bad", "q")
	if res.ExitCode != ExitError || !strings.Contains(res.Error, "1 of 2 members answered") {
		t.Errorf("one answer is not a council: %+v", res)
	}
	if j.Hits() != 1 {
		t.Errorf("the judge was asked %d times, want 1", j.Hits())
	}
}

func TestCouncil_TheBudgetOfTheRunHoldsTheMembers(t *testing.T) {
	e := newEnv(t)
	big := testkit.Turn{Text: "X", Usage: &testkit.Usage{In: 900, Out: 200}}
	a := e.mock("one", testkit.OpenAI, big)
	e.mock("two", testkit.OpenAI, big)
	j := e.mock("judge", testkit.OpenAI, say("NO"))
	res, _ := e.ask("", "-p", "judge", "--ask", "one,two", "--rounds", "3", "--budget", "1000", "q")
	if res.ExitCode != ExitIncomplete || j.Hits() != 0 || a.Hits() > 1 {
		t.Fatalf("got %+v, judge %d, one %d", res, j.Hits(), a.Hits())
	}
}

func TestCouncil_MembersRunSideBySide(t *testing.T) {
	e := newEnv(t)
	slow := testkit.Turn{Text: "X", Delay: 700 * time.Millisecond}
	e.mock("one", testkit.OpenAI, slow)
	e.mock("two", testkit.OpenAI, slow)
	e.mock("three", testkit.OpenAI, slow)
	e.mock("judge", testkit.OpenAI, say("OK"))
	start := time.Now()
	if res, _ := e.ask("", "-p", "judge", "--ask", "one,two,three", "q"); res.ExitCode != ExitOK {
		t.Fatalf("got %+v", res)
	}
	if d := time.Since(start); d > 1900*time.Millisecond {
		t.Errorf("three members of 0.7 s took %v", d)
	}
}

func TestCouncil_WhatIsRefusedSpendsNothing(t *testing.T) {
	e := newEnv(t)
	a := e.mock("one", testkit.OpenAI, say("ONE"))
	e.mock("two", testkit.OpenAI, say("TWO"))
	e.useDefault("text", "one")
	e.globalAgent("self", "---\ndoes: text\ndescription: d\nask: [one, '@self']\n---\n")
	for _, c := range []struct {
		code int
		args []string
	}{
		{ExitUsage, []string{"--ask", "one", "q"}},
		{ExitUsage, []string{"--rounds", "2", "q"}},
		{ExitUsage, []string{"--ask", "one,two", "--rounds", "4", "q"}},
		{ExitUsage, []string{"--ask", "one,two", "--session", "s", "q"}},
		{ExitConfig, []string{"--ask", "one,nope", "q"}},
		{ExitConfig, []string{"--ask", "one,@nope", "q"}},
		{ExitConfig, []string{"@self", "q"}},
	} {
		if res, _ := e.ask("", c.args...); res.ExitCode != c.code {
			t.Errorf("%v: exit %d (%s), want %d", c.args, res.ExitCode, res.Error, c.code)
		}
	}
	if a.Hits() != 0 {
		t.Errorf("a refused council made %d calls", a.Hits())
	}
}

func TestReadyAgents_AreAddedByNameAndCanBeChanged(t *testing.T) {
	e := newEnv(t)
	e.mock("one", testkit.OpenAI, say("ONE"))
	if m, o := e.cmd("agent", "add", "council"); o.code != ExitConfig || !strings.Contains(fmt.Sprint(m["error"]), "two text profiles") {
		t.Fatalf("a council of one: %v", m)
	}
	e.mock("two", testkit.Anthropic, say("TWO"))
	e.useDefault("text", "two")
	for _, n := range readyNames() {
		if m, o := e.cmd("agent", "add", n); o.code != ExitOK {
			t.Fatalf("agent add %s: %v", n, m)
		}
	}
	m, _ := e.cmd("agent", "show", "council")
	if fmt.Sprint(m["ask"]) != "[two one]" || fmt.Sprint(m["rounds"]) != "2" {
		t.Errorf("council %v", m)
	}
	e.cmd("agent", "remove", "council")
	if _, o := e.cmd("agent", "add", "council", "--ask", "one,@review", "--rounds", "1"); o.code != ExitOK {
		t.Fatal(o.stdout)
	}
	if m, _ = e.cmd("agent", "show", "council"); fmt.Sprint(m["ask"]) != "[one @review]" {
		t.Errorf("council %v", m)
	}
}
