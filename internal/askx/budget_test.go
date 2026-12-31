package askx

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// The Budget group (spec sections 8, 16.6 and 16.7): the token limit, the ledger it is read
// from, and the estimates that stop an unmetered backend from slipping under it.

var bashEcho = testkit.Call{Name: "bash", Args: map[string]any{"command": "echo hi"}}

// jsonBytes is the length of v as JSON with no HTML escaping, as a request body is sent.
func jsonBytes(t *testing.T, v any) int64 {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return int64(b.Len() - 1)
}

// estimateOf is the estimate of spec section 16.7 for a number of bytes.
func estimateOf(bytes int) int64 { return int64((bytes + 3) / 4) }

// A turn that ends exactly at the limit is not over it, and the next turn then has no room: it
// is not asked.
func TestS8_Budget_ATurnThatEndsExactlyAtTheLimitIsNotOverItButLeavesNoRoomForAnother(t *testing.T) {
	exact := &testkit.Usage{In: 60, Out: 40}
	forEachWire(t, []testkit.Turn{{Text: "fits", Usage: exact}}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r, o := e.ask("", "--budget", "100", "go")
		if o.code != 0 || r.Answer != "fits" || r.Usage.Total != 100 {
			t.Fatalf("a turn that ends at the limit is not over it: %+v %+v", r, o)
		}
	})
	forEachWire(t, []testkit.Turn{{Calls: []testkit.Call{bashEcho}, Usage: exact}, {Text: "never", Usage: exact}}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r, o := e.ask("", "--budget", "100", "go")
		if o.code != ExitIncomplete || llm.Hits() != 1 || r.Usage.Total != 100 || r.Turns != 1 {
			t.Fatalf("with the whole budget spent, the next turn is not asked: %+v %+v hits %d", r, o, llm.Hits())
		}
		if len(r.ToolCalls) != 1 || !strings.Contains(r.Error, "budget") {
			t.Fatalf("the tool of the turn that fit has run, and the reason is the budget: %+v", r)
		}
	})
}

func TestS8_Budget_AStoppedRunKeepsItsPartialUsageInTheLedgerAndTheAuditRecord(t *testing.T) {
	big := &testkit.Usage{In: 60, Out: 50}
	forEachWire(t, []testkit.Turn{{Calls: []testkit.Call{bashEcho}, Usage: big}, {Text: "never", Usage: big}}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r, o := e.ask("", "--budget", "100", "go")
		if o.code != ExitIncomplete || r.Usage.Total != 110 {
			t.Fatalf("%+v %+v", r, o)
		}
		var sum int64
		for _, l := range e.ledgerLines(r.RunID)[1:] {
			var en struct{ Tokens int64 }
			if err := json.Unmarshal([]byte(l), &en); err != nil {
				t.Fatal(err)
			}
			sum += en.Tokens
		}
		if sum != 110 {
			t.Fatalf("the ledger holds what the run spent: %d", sum)
		}
		if a := e.lastAudit(); a.Usage.Total != 110 || a.Exit != ExitIncomplete {
			t.Fatalf("the audit record holds it too: %+v", a)
		}
		if !strings.Contains(r.Error, "token budget 100 used up") {
			t.Fatalf("the reason names the limit: %q", r.Error)
		}
	})
}

// A one-shot CLI reports no usage, so its reply is counted after the run. When the budget stops the
// run on that very turn, the reply was still paid for: it is counted before the run stops.
func TestS8_Estimate_AnUnmeteredReplyThatPassesTheLimitIsStillCounted(t *testing.T) {
	const answer = "a long reply the provider was paid to write, and which the budget then stopped"
	forEachWire(t, []testkit.Turn{{Text: answer, NoUsage: true}}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r, o := e.ask("", "--tools", "none", "--budget", "5", "go")
		if o.code != ExitIncomplete || !r.Usage.Estimated {
			t.Fatalf("%+v %+v", r, o)
		}
		if want := estimateOf(len(answer)); r.Usage.Out != want || r.Usage.Total != r.Usage.In+want {
			t.Fatalf("the stopped reply is counted: out %d, want %d (%+v)", r.Usage.Out, want, r.Usage)
		}
		var sum int64
		for _, l := range e.ledgerLines(r.RunID)[1:] {
			var en struct{ Tokens int64 }
			_ = json.Unmarshal([]byte(l), &en)
			sum += en.Tokens
		}
		if sum != r.Usage.Total {
			t.Fatalf("the ledger holds it too: %d against %+v", sum, r.Usage)
		}
		if !strings.Contains(r.Error, strconv.FormatInt(r.Usage.Total, 10)+" tokens spent") {
			t.Fatalf("the reason names what was spent: %q against %+v", r.Error, r.Usage)
		}
	})
}

// --- estimates --------------------------------------------------------------------------------

func TestS8_Estimate_AnUnmeteredReplyIsEstimatedFromTheBytesSentAndReceivedAndMarkedSo(t *testing.T) {
	const answer = "a reply of some length"
	for _, w := range testkit.Wires {
		t.Run(string(w), func(t *testing.T) {
			e := newEnv(t)
			llm := e.mock("m", w, testkit.Turn{Text: answer, NoUsage: true})
			r, o := e.ask("", "--tools", "none", "what is the capital of France?")
			if o.code != 0 || r.Answer != answer || r.Turns != 1 {
				t.Fatalf("%+v %+v", r, o)
			}
			body := llm.Last().Body
			sent := jsonBytes(t, body["messages"])
			if w == testkit.Anthropic { // the system prompt travels outside the messages there
				sent += int64(len(body["system"].(string)))
			}
			want := Usage{In: (sent + 3) / 4, Out: estimateOf(len(answer)), Estimated: true}
			want.Total = want.In + want.Out
			if r.Usage != want {
				t.Fatalf("ceil(bytes/4) of what was sent and of what came back, marked estimated:\n got %+v\nwant %+v", r.Usage, want)
			}
			if a := e.lastAudit(); a.Usage != want {
				t.Fatalf("the audit record says so too: %+v", a.Usage)
			}
			if lines := e.ledgerLines(r.RunID); len(lines) != 3 || !strings.Contains(lines[1]+lines[2], `"estimated":true`) {
				t.Fatalf("the ledger marks the lines estimated: %v", lines)
			}
		})
	}
}

func TestS8_Estimate_AMeteredReplyIsNeverMarkedEstimated(t *testing.T) {
	forEachWire(t, []testkit.Turn{{Text: "ok", Usage: &testkit.Usage{In: 12, Out: 3}}}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r, _ := e.ask("", "go")
		if r.Usage.Estimated || r.Usage.In != 12 || r.Usage.Out != 3 {
			t.Fatalf("what the provider reports is used as it is: %+v", r.Usage)
		}
	})
}

// A turn that asks for a tool is charged for what it asked for when the next turn shows it, and
// the last turn for its final text, so nothing a model says is free.
func TestS8_Estimate_ATurnThatCallsAToolIsChargedForTheCallAndTheNextForItsText(t *testing.T) {
	forEachWire(t, []testkit.Turn{{Calls: []testkit.Call{bashEcho}, NoUsage: true}, {Text: "done", NoUsage: true}}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r, o := e.ask("", "go")
		if o.code != 0 || r.Turns != 2 || !r.Usage.Estimated {
			t.Fatalf("%+v %+v", r, o)
		}
		// the call is its name and its arguments, `bash` and `{"command":"echo hi"}`; the reply is "done"
		args, _ := json.Marshal(bashEcho.Args)
		if want := estimateOf(len(bashEcho.Name)+len(args)) + estimateOf(len("done")); r.Usage.Out != want {
			t.Fatalf("out is %d, want %d", r.Usage.Out, want)
		}
		reqs := llm.Requests()
		if r.Usage.In <= 0 || len(reqs) != 2 || r.Usage.Total != r.Usage.In+r.Usage.Out {
			t.Fatalf("%+v", r.Usage)
		}
		// what each turn sent, then what came back; the second turn sends the transcript again,
		// so it sends more than the first
		var per []int64
		for _, l := range e.ledgerLines(r.RunID)[1:] {
			var en struct{ Tokens int64 }
			_ = json.Unmarshal([]byte(l), &en)
			per = append(per, en.Tokens)
		}
		if len(per) != 4 || per[2] <= per[0] || per[1]+per[3] != r.Usage.Out || per[0]+per[2] != r.Usage.In {
			t.Fatalf("lines %v against %+v", per, r.Usage)
		}
	})
}

func TestS8_Estimate_AStreamedUnmeteredReplyThatPassesTheLimitIsStillCounted(t *testing.T) {
	const answer = "a long streamed reply the provider was paid to write, and which the budget stopped"
	forEachWire(t, []testkit.Turn{{Text: answer, NoUsage: true}}, func(t *testing.T, e *env, llm *testkit.LLM) {
		o := e.run("", "--stream", "--tools", "none", "--budget", "5", "go")
		evs := events(t, o.stdout)
		res, _ := evs[len(evs)-1]["result"].(map[string]any)
		usage, _ := res["usage"].(map[string]any)
		if o.code != ExitIncomplete || usage["estimated"] != true || usage["out"] != float64(estimateOf(len(answer))) {
			t.Fatalf("the stopped streamed reply is counted: %+v %v", o, evs[len(evs)-1])
		}
	})
}

func TestS8_Estimate_AStreamedUnmeteredReplyIsEstimatedToo(t *testing.T) {
	forEachWire(t, []testkit.Turn{{Text: "a streamed reply", NoUsage: true}}, func(t *testing.T, e *env, llm *testkit.LLM) {
		o := e.run("", "--stream", "--tools", "none", "go")
		evs := events(t, o.stdout)
		last := evs[len(evs)-1]
		res, _ := last["result"].(map[string]any)
		usage, _ := res["usage"].(map[string]any)
		if o.code != 0 || last["type"] != "done" || usage["estimated"] != true || usage["out"] != float64(estimateOf(len("a streamed reply"))) {
			t.Fatalf("%+v %v", o, last)
		}
	})
}

// The old budget skipped its check when a backend reported zero tokens, so a backend that reports
// none could never be stopped. An estimate is counted against the limit like any other count.
func TestS8_Estimate_AnEstimatedRunIsStoppedAtTheLimitLikeAMeteredOne(t *testing.T) {
	forEachWire(t, []testkit.Turn{{Calls: []testkit.Call{bashEcho}, NoUsage: true}, {Text: "never", NoUsage: true}}, func(t *testing.T, e *env, llm *testkit.LLM) {
		long := strings.Repeat("word ", 100) // 500 bytes: about 125 tokens before the system prompt
		r, o := e.ask("", "--budget", "60", long)
		if o.code != ExitIncomplete || llm.Hits() != 1 || !r.Usage.Estimated || r.Usage.Total < 125 {
			t.Fatalf("an unmetered run stops at the limit too: %+v %+v hits %d", r, o, llm.Hits())
		}
		if len(r.ToolCalls) != 0 {
			t.Fatalf("the tools of the turn that passed the limit do not run: %+v", r.ToolCalls)
		}
	})
}

func TestS8_Estimate_AnAgentCliAndAnAcpAgentAreEstimated(t *testing.T) {
	e := newEnv(t)
	e.cliProfile("tool", testkit.CLIScript{Runs: []testkit.CLIReply{{Stdout: reply("from the cli") + "\n"}}})
	r, o := e.ask("", "-p", "tool", "hello")
	if o.code != 0 || !r.Usage.Estimated || r.Usage.In <= 0 || r.Usage.Out != estimateOf(len("from the cli")) {
		t.Fatalf("a one-shot CLI reports no usage, so it is estimated: %+v %+v", r, o)
	}

	e2 := newEnv(t)
	e2.acpProfile("agent", testkit.ACPScript{Turns: []testkit.ACPReply{{Chunks: []string{reply("from the agent")}}}})
	r, o = e2.ask("", "-p", "agent", "hello")
	if o.code != 0 || !r.Usage.Estimated || r.Usage.In <= 0 || r.Usage.Out != estimateOf(len("from the agent")) {
		t.Fatalf("an ACP agent reports no usage, so it is estimated: %+v %+v", r, o)
	}
}

// What the estimate does not see: the framing an adapter wraps around the request, and the
// tool turns an external CLI runs for itself. The count is a floor, not a measurement, and the
// spec says so (section 8, known gap), so the number must still never be zero.
func TestS8_Estimate_ASilentBackendIsNeverCountedAsZero(t *testing.T) {
	e := newEnv(t)
	e.cliProfile("tool", testkit.CLIScript{Runs: []testkit.CLIReply{{Stdout: reply("x") + "\n"}}})
	r, _ := e.ask("", "-p", "tool", "hello")
	if r.Usage.Total == 0 || !r.Usage.Estimated {
		t.Fatalf("%+v", r.Usage)
	}
}

// Media is charged in tokens like text, so one limit holds both (section 16.7).
func TestS8_Media_IsChargedTheProfilesCostPerUnitWhenTheProviderReportsNone(t *testing.T) {
	for _, c := range []struct {
		reported, cost int64
		units          float64
		want           int64
		warn           bool
	}{
		{reported: 900, cost: 500, units: 1, want: 900}, // what the provider reported wins
		{cost: 500, units: 1, want: 500},                // one image
		{cost: 500, units: 4.5, want: 2250},             // seconds of video
		{cost: 3, units: 0.4, want: 2},                  // a fraction of a unit rounds up
		{units: 1, want: 0, warn: true},                 // nothing to charge by: charged 0, and said so
		{cost: 500, units: 0, want: 0, warn: true},
	} {
		got, warn := mediaTokens(c.reported, c.cost, c.units)
		if got != c.want || (warn != "") != c.warn {
			t.Errorf("mediaTokens(%d, %d, %v) = %d, %q; want %d (warning %v)", c.reported, c.cost, c.units, got, warn, c.want, c.warn)
		}
	}
}

func TestS8_Budget_AStreamedRunIsStoppedByTheLimitToo(t *testing.T) {
	big := &testkit.Usage{In: 60, Out: 50}
	forEachWire(t, []testkit.Turn{{Calls: []testkit.Call{bashEcho}, Usage: big}, {Text: "never", Usage: big}}, func(t *testing.T, e *env, llm *testkit.LLM) {
		o := e.run("", "--stream", "--budget", "100", "go")
		evs := events(t, o.stdout)
		last := evs[len(evs)-1]
		res, _ := last["result"].(map[string]any)
		if o.code != ExitIncomplete || last["type"] != "done" || res["status"] != StatusIncomplete || llm.Hits() != 1 {
			t.Fatalf("%+v %v hits %d", o, last, llm.Hits())
		}
		if usage, _ := res["usage"].(map[string]any); usage["total"] != float64(110) {
			t.Fatalf("a stopped stream keeps what it spent: %v", usage)
		}
	})
}

// What a stored conversation already holds is not charged again as the model's output: only
// what the model says in this run is.
func TestS8_Estimate_ASessionHistoryIsNotChargedAgainAsOutput(t *testing.T) {
	forEachWire(t, []testkit.Turn{{Text: "first reply of some length", NoUsage: true}, {Text: "second", NoUsage: true}}, func(t *testing.T, e *env, llm *testkit.LLM) {
		if r, o := e.ask("", "--session", "s1", "--tools", "none", "one"); o.code != 0 || r.Usage.Out != estimateOf(len("first reply of some length")) {
			t.Fatalf("%+v %+v", r, o)
		}
		r, o := e.ask("", "--session", "s1", "--tools", "none", "two")
		if o.code != 0 || r.Answer != "second" || r.Usage.Out != estimateOf(len("second")) || !r.Usage.Estimated {
			t.Fatalf("only this run's reply is output: %+v %+v", r, o)
		}
		if r.Usage.In <= estimateOf(len("first reply of some length")) {
			t.Fatalf("the history is sent again, so it is input: %+v", r.Usage)
		}
	})
}

// A run that has tools sends the list of skills with its system prompt. On the Anthropic wire
// the system prompt is counted apart from the messages, so the count must hold the whole of it.
func TestS8_Estimate_TheSkillListIsPartOfTheSystemPromptTheEstimateCounts(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.Anthropic, testkit.Turn{Text: "ok", NoUsage: true})
	r, o := e.ask("", "what is the capital of France?")
	if o.code != 0 {
		t.Fatalf("%+v %+v", r, o)
	}
	body := llm.Last().Body
	system := body["system"].(string)
	if !strings.Contains(system, "- **askx**: ") {
		t.Fatalf("the run has tools, so the system prompt ends with the skill list: %q", system)
	}
	sent := jsonBytes(t, body["messages"]) + jsonBytes(t, body["tools"]) + int64(len(system))
	if want := (sent + 3) / 4; r.Usage.In != want {
		t.Fatalf("ceil(bytes/4) of messages, tools and the whole system prompt: got %d, want %d", r.Usage.In, want)
	}
}

// What was said between two steps, or in answer to an earlier message, is not the answer of a run that
// reached the turn limit.
func TestS12_ExitCodes_AtTheTurnLimitNoOtherTextIsTheAnswer(t *testing.T) {
	for _, style := range []testkit.Wire{testkit.OpenAI, testkit.Anthropic} {
		e := newEnv(t)
		n := 0
		e.mockFunc("m", style, func(testkit.Request) testkit.Turn {
			if n++; n == 1 {
				return testkit.Turn{Text: "OLD ANSWER"}
			}
			turn := testkit.Turn{Calls: []testkit.Call{bashEcho}}
			if n > 11 { // the third call
				turn.Text = "I will look."
			}
			return turn
		})
		if r, o := e.ask("", "first", "--session", "s"); o.code != ExitOK || r.Answer != "OLD ANSWER" {
			t.Fatalf("%+v %+v", r, o)
		}
		for _, args := range [][]string{{"second", "--session", "s"}, {"third"}} {
			if r, o := e.ask("", args...); o.code != ExitIncomplete || r.Answer != "" || !strings.Contains(r.Error, "maxTurns") {
				t.Errorf("%v %v: exit %d, answer %q, error %q", style, args, o.code, r.Answer, r.Error)
			}
		}
	}
}

// The turn limit is ToolNexus's own, 10 turns, and askx sets none for a call: a model that never stops
// calling tools is stopped there, as a limit, with the calls it made kept (section 12).
func TestS12_ExitCodes_AModelThatNeverStopsCallingToolsIsStoppedAtTheTurnLimit(t *testing.T) {
	e := newEnv(t)
	llm := e.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn { return testkit.Turn{Calls: []testkit.Call{bashEcho}} })
	r, o := e.ask("", "go")
	if o.code != ExitIncomplete || r.Status != StatusIncomplete || r.ExitCode != ExitIncomplete {
		t.Fatalf("a run that never answers is a limit: %+v %+v", r, o)
	}
	if !strings.Contains(r.Error, "maxTurns") {
		t.Fatalf("the reason names the limit: %q", r.Error)
	}
	if llm.Hits() != 10 || r.Turns != 10 || len(r.ToolCalls) == 0 {
		t.Fatalf("ten turns, and the calls made are kept: hits %d, turns %d, calls %d", llm.Hits(), r.Turns, len(r.ToolCalls))
	}
	if a := e.lastAudit(); a.Exit != ExitIncomplete || a.Status != StatusIncomplete {
		t.Fatalf("the audit record says so too: %+v", a)
	}
}
