package testkit_test

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// Layer 1, suspension (docs/SPEC-NEXT.md sections 9 and 15). Each test pins one
// claim about how ToolNexus v0.32.0 halts and resumes a run, and every one of
// them runs on the OpenAI and on the Anthropic wire.

// A before-tool hook that returns a pending request halts the run with status
// pending, the request and the transcript, when no resolver is set.
func TestS15_Suspend_HookHaltsWithoutResolver(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, []string{"deploy"},
			turnCalls(call("c1", "deploy")), turnText("done"))
		res := h.halted()

		if res.Pending.ID != "req-c1" || res.Pending.Kind != "approval" {
			t.Fatalf("pending = %+v", res.Pending)
		}
		if res.Pending.Data["tool"] != "deploy" {
			t.Fatalf("the hook's own request data must come back: %+v", res.Pending.Data)
		}
		// The tool has not run, and the model was asked once.
		if n := h.exec("deploy"); n != 0 {
			t.Fatalf("the halted tool ran %d times", n)
		}
		if n := h.llm.Hits(); n != 1 {
			t.Fatalf("the model was asked %d times", n)
		}
		// The transcript holds the halted turn: the model's call and a
		// placeholder result for it.
		rs := testkit.ToolResults(res.Messages)
		if len(rs) != 1 || rs[0].ID != "c1" {
			t.Fatalf("transcript results = %+v", rs)
		}
		// res.Text is the request's prompt, never an answer: askx must not
		// print it as one.
		if res.Text != "Approve the call to deploy?" {
			t.Fatalf("res.Text = %q", res.Text)
		}
	})
}

// With a resolver and a yes, the tool runs exactly once and the hook is not
// consulted again.
func TestS15_Suspend_ResolverYesRunsToolOnce(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, []string{"deploy"},
			turnCalls(call("c1", "deploy")), turnText("done"))
		var asked []tn.Request
		res, err := h.client(func(r tn.Request) (tn.Answer, error) {
			asked = append(asked, r)
			return tn.Answer{ID: r.ID, Ok: true}, nil
		}).Run(bg(), "ship it", h.tk)
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != tn.RunStatusDone || res.Text != "done" {
			t.Fatalf("status %q text %q", res.Status, res.Text)
		}
		if len(asked) != 1 || asked[0].ID != "req-c1" {
			t.Fatalf("resolver asked %+v", asked)
		}
		if n := h.exec("deploy"); n != 1 {
			t.Fatalf("the tool ran %d times, want 1", n)
		}
		if !h.answered["deploy"] {
			t.Fatal("the one run must be the post-answer run, with ToolContext.Answer set")
		}
		if n := h.hookRuns("c1"); n != 1 {
			t.Fatalf("the before-tool hook ran %d times for the call, want 1", n)
		}
		if got := h.results()["c1"].Content; got != outDeploy {
			t.Fatalf("the model saw %q", got)
		}
		// The after-tool hook sees the resolved result, not the placeholder.
		if got, _ := h.after("c1"); got != outDeploy {
			t.Fatalf("after-tool hook saw %q", got)
		}
	})
}

// With a resolver and a no, the model receives a declined result and the run
// continues.
func TestS15_Suspend_ResolverNoDeclines(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, []string{"deploy"},
			turnCalls(call("c1", "deploy")), turnText("done"))
		res, err := h.client(func(r tn.Request) (tn.Answer, error) {
			return tn.AnswerDeclined(r.ID, "not now"), nil
		}).Run(bg(), "ship it", h.tk)
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != tn.RunStatusDone || res.Text != "done" {
			t.Fatalf("status %q text %q", res.Status, res.Text)
		}
		if n := h.exec("deploy"); n != 0 {
			t.Fatalf("a declined tool ran %d times", n)
		}
		got := h.results()["c1"]
		// The reason a human gave does not reach the model on this path.
		if got.Content != "declined/expired: Approve the call to deploy?" {
			t.Fatalf("the model saw %q", got.Content)
		}
		if wire == testkit.Anthropic && !got.IsError {
			t.Fatal("a declined result must be flagged as an error")
		}
	})
}

// RunWithAnswer refuses an answer whose id does not match the request.
func TestS15_Suspend_RunWithAnswerRefusesMismatchedID(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, []string{"deploy"},
			turnCalls(call("c1", "deploy")), turnText("done"))
		res := h.halted()
		_, err := h.client(nil).RunWithAnswer(bg(), h.tk, res.Messages, *res.Pending,
			tn.AnswerOutput("req-other", "x"))
		if err == nil || !strings.Contains(err.Error(), "does not echo the pending request id") {
			t.Fatalf("err = %v", err)
		}
		// Refused before anything ran or was sent.
		if h.llm.Hits() != 1 || h.exec("deploy") != 0 {
			t.Fatalf("hits %d, runs %d", h.llm.Hits(), h.exec("deploy"))
		}
	})
}

// RunWithAnswer does not run the tool, and a yes with no output is an error.
func TestS15_Suspend_RunWithAnswerDoesNotRunTheTool(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, []string{"deploy"},
			turnCalls(call("c1", "deploy")), turnText("done"))
		res := h.halted()
		id := res.Pending.ID

		for name, ans := range map[string]tn.Answer{
			"yes with no data":             {ID: id, Ok: true},
			"yes with an empty result set": tn.RelayAnswer(id, nil),
			"yes with a non-string output": {ID: id, Ok: true, Data: map[string]any{"output": 42}},
		} {
			if _, err := h.client(nil).RunWithAnswer(bg(), h.tk, res.Messages, *res.Pending, ans); err == nil {
				t.Fatalf("%s: want an error", name)
			}
		}
		if h.llm.Hits() != 1 {
			t.Fatalf("a refused resume still reached the model (%d hits)", h.llm.Hits())
		}

		// A yes that carries the host's output continues the run. ToolNexus
		// does not run the tool; the host already did.
		after, err := h.client(nil).RunWithAnswer(bg(), h.tk, res.Messages, *res.Pending,
			tn.AnswerOutput(id, "HOST-RAN-IT"))
		if err != nil {
			t.Fatal(err)
		}
		if after.Status != tn.RunStatusDone || after.Text != "done" {
			t.Fatalf("status %q text %q", after.Status, after.Text)
		}
		if n := h.exec("deploy"); n != 0 {
			t.Fatalf("RunWithAnswer ran the tool %d times", n)
		}
		if n := h.hookRuns("c1"); n != 1 {
			t.Fatalf("the hook ran %d times for the call; a resume must not consult it", n)
		}
		if got := h.results()["c1"].Content; got != "HOST-RAN-IT" {
			t.Fatalf("the model saw %q", got)
		}
		// A resume continues from the transcript: no new user message.
		if got := h.llm.Last().LastUserText(); got != "ship it" {
			t.Fatalf("last user text on resume = %q", got)
		}
	})
}

// A single output lands on the first call of the turn, not the halted one.
func TestS15_Suspend_SingleOutputLandsOnFirstCall(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, []string{"deploy"},
			turnCalls(call("a", "lookup"), call("b", "deploy")), turnText("done"))
		res := h.halted()
		if res.Pending.ID != "req-b" {
			t.Fatalf("the halted call is b, got %s", res.Pending.ID)
		}
		if _, err := h.client(nil).RunWithAnswer(bg(), h.tk, res.Messages, *res.Pending,
			tn.AnswerOutput("req-b", "X")); err != nil {
			t.Fatal(err)
		}
		got := h.results()
		if got["a"].Content != "X" {
			t.Fatalf("the single output must land on the first call (a), got %q", got["a"].Content)
		}
		if !strings.HasPrefix(got["b"].Content, "no result supplied on resume") {
			t.Fatalf("the halted call (b) got %q", got["b"].Content)
		}
	})
}

// Results supplied per call id land on the right calls; a missing one becomes
// an error result.
func TestS15_Suspend_PerCallResults(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, []string{"deploy"},
			turnCalls(call("a", "lookup"), call("b", "deploy")), turnText("done"))
		res := h.halted()

		resume := func(rs ...tn.RelayResult) map[string]testkit.ToolResult {
			t.Helper()
			if _, err := h.client(nil).RunWithAnswer(bg(), h.tk, res.Messages, *res.Pending,
				tn.RelayAnswer("req-b", rs)); err != nil {
				t.Fatal(err)
			}
			return h.results()
		}

		// Both supplied, in the opposite order to the calls.
		got := resume(tn.RelayResult{ID: "b", Output: "B-OUT"}, tn.RelayResult{ID: "a", Output: "A-OUT", IsError: true})
		if got["a"].Content != "A-OUT" || got["b"].Content != "B-OUT" {
			t.Fatalf("results landed on the wrong calls: %+v", got)
		}
		if wire == testkit.Anthropic && (!got["a"].IsError || got["b"].IsError) {
			t.Fatalf("isError must travel with its own result: %+v", got)
		}

		// Only the halted call supplied: the other becomes an error result,
		// so the model's turn stays balanced and it would likely repeat it.
		got = resume(tn.RelayResult{ID: "b", Output: "B-OUT"})
		if !strings.HasPrefix(got["a"].Content, "no result supplied on resume") {
			t.Fatalf("a missing result must become an error result, got %q", got["a"].Content)
		}
		if wire == testkit.Anthropic && !got["a"].IsError {
			t.Fatal("a missing result must be flagged as an error")
		}
		if got["b"].Content != "B-OUT" {
			t.Fatalf("b = %q", got["b"].Content)
		}
	})
}

// Sibling calls in the halted turn have already run by the time the run halts,
// the ones after the halted call included, and the after-tool hook saw their
// results. Only the transcript loses them.
func TestS15_Suspend_SiblingsRanBeforeHalt(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, []string{"deploy"},
			turnCalls(call("a", "lookup"), call("b", "deploy"), call("c", "notify")), turnText("done"))
		res := h.halted()

		if h.exec("lookup") != 1 || h.exec("notify") != 1 || h.exec("deploy") != 0 {
			t.Fatalf("runs: lookup %d, notify %d, deploy %d (want 1, 1, 0)",
				h.exec("lookup"), h.exec("notify"), h.exec("deploy"))
		}
		// The after-tool hook is where askx captures sibling results: it saw
		// both, by call id, and never the halted call.
		if got, _ := h.after("a"); got != outLookup {
			t.Fatalf("after-tool saw %q for a", got)
		}
		if got, _ := h.after("c"); got != outNotify {
			t.Fatalf("after-tool saw %q for c", got)
		}
		if _, saw := h.after("b"); saw {
			t.Fatal("the after-tool hook must not run for the halted call")
		}
		// The transcript keeps the results up to and including the halted
		// call. The later sibling's result is already gone from it.
		var ids []string
		for _, r := range testkit.ToolResults(res.Messages) {
			ids = append(ids, r.ID)
		}
		if strings.Join(ids, ",") != "a,b" {
			t.Fatalf("transcript results = %v, want a,b", ids)
		}
	})
}

// A plain decline marks every call of the turn as declined, including siblings
// that succeeded.
func TestS15_Suspend_PlainDeclineMarksEveryCall(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, []string{"deploy"},
			turnCalls(call("a", "lookup"), call("b", "deploy"), call("c", "notify")), turnText("done"))
		res := h.halted()
		if _, err := h.client(nil).RunWithAnswer(bg(), h.tk, res.Messages, *res.Pending,
			tn.AnswerDeclined("req-b", "no thanks")); err != nil {
			t.Fatal(err)
		}
		got := h.results()
		for _, id := range []string{"a", "b", "c"} {
			if want := "relay declined for " + id + ": no thanks"; got[id].Content != want {
				t.Fatalf("%s = %q, want %q", id, got[id].Content, want)
			}
			if wire == testkit.Anthropic && !got[id].IsError {
				t.Fatalf("%s must be flagged as an error", id)
			}
		}
	})
}

// Two approval-needing calls in one turn halt one at a time. The second halts
// only after the model repeats the call, and then as a new request.
func TestS15_Suspend_TwoApprovalsHaltOneAtATime(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, []string{"deploy", "deploy2"},
			turnCalls(call("d1", "deploy"), call("d2", "deploy2")),
			turnCalls(call("d2b", "deploy2")), // the model repeats the call it was not given a result for
			turnText("done"))
		first := h.halted()

		if first.Pending.ID != "req-d1" {
			t.Fatalf("the first halt must be the first call, got %s", first.Pending.ID)
		}
		// Both calls went through the hook, but only the first one's
		// placeholder is in the transcript.
		if h.hookRuns("d1") != 1 || h.hookRuns("d2") != 1 {
			t.Fatalf("hook runs: d1 %d, d2 %d", h.hookRuns("d1"), h.hookRuns("d2"))
		}
		if rs := testkit.ToolResults(first.Messages); len(rs) != 1 || rs[0].ID != "d1" {
			t.Fatalf("transcript results = %+v", rs)
		}

		// The host answers the first. The second has no result, so the model
		// is told so and asks again.
		second, err := h.client(nil).RunWithAnswer(bg(), h.tk, first.Messages, *first.Pending,
			tn.RelayAnswer("req-d1", []tn.RelayResult{{ID: "d1", Output: "D1-OUT"}}))
		if err != nil {
			t.Fatal(err)
		}
		seen := h.llm.Requests()[1].ToolResults()
		if len(seen) != 2 || seen[0].Content != "D1-OUT" || !strings.HasPrefix(seen[1].Content, "no result supplied on resume") {
			t.Fatalf("the model saw %+v", seen)
		}
		if second.Status != tn.RunStatusPending || second.Pending == nil {
			t.Fatalf("the second approval must halt the run again, got %q", second.Status)
		}
		// A new call, so a new request: the first approval cannot be reused.
		if second.Pending.ID != "req-d2b" || second.Pending.Data["tool"] != "deploy2" {
			t.Fatalf("second request = %+v", second.Pending)
		}
		_, err = h.client(nil).RunWithAnswer(bg(), h.tk, second.Messages, *second.Pending,
			tn.AnswerOutput("req-d1", "stale"))
		if err == nil {
			t.Fatal("a stale approval must be refused")
		}
		if n := h.exec("deploy") + h.exec("deploy2"); n != 0 {
			t.Fatalf("ToolNexus ran %d gated tools", n)
		}
	})
}

// Streaming: the pending event is emitted before the resolver is asked, and
// without a resolver the done event carries the pending request.
func TestS15_Suspend_StreamPendingBeforeWaitFor(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		drain := func(ch <-chan tn.StreamEvent, onPending func()) (kinds []string, done *tn.RunResult) {
			for ev := range ch {
				kinds = append(kinds, ev.Type)
				switch ev.Type {
				case "pending":
					if ev.Request == nil || ev.Request.ID != "req-c1" {
						t.Fatalf("pending event = %+v", ev.Request)
					}
					onPending()
				case "done":
					done = ev.Result
				case "error":
					t.Fatalf("stream error: %v", ev.Err)
				}
			}
			return kinds, done
		}

		t.Run("with a resolver", func(t *testing.T) {
			h := newHarness(t, wire, []string{"deploy"}, turnCalls(call("c1", "deploy")), turnText("done"))
			seen := make(chan struct{})
			var once sync.Once
			waitFor := func(r tn.Request) (tn.Answer, error) {
				select {
				case <-seen:
				case <-time.After(5 * time.Second):
					return tn.Answer{}, errors.New("the resolver ran before the pending event was emitted")
				}
				return tn.Answer{ID: r.ID, Ok: true}, nil
			}
			ch, err := h.client(waitFor).Stream(bg(), "ship it", h.tk)
			if err != nil {
				t.Fatal(err)
			}
			kinds, done := drain(ch, func() { once.Do(func() { close(seen) }) })
			if done == nil || done.Status != tn.RunStatusDone || h.exec("deploy") != 1 {
				t.Fatalf("done %+v, runs %d, events %v", done, h.exec("deploy"), kinds)
			}
			if idx(kinds, "pending") > idx(kinds, "tool_result") {
				t.Fatalf("pending must come before the tool result: %v", kinds)
			}
		})

		t.Run("without a resolver", func(t *testing.T) {
			h := newHarness(t, wire, []string{"deploy"}, turnCalls(call("c1", "deploy")), turnText("done"))
			ch, err := h.client(nil).Stream(bg(), "ship it", h.tk)
			if err != nil {
				t.Fatal(err)
			}
			kinds, done := drain(ch, func() {})
			if idx(kinds, "pending") < 0 {
				t.Fatalf("no pending event: %v", kinds)
			}
			if done == nil || done.Status != tn.RunStatusPending || done.Pending == nil || done.Pending.ID != "req-c1" {
				t.Fatalf("done = %+v", done)
			}
			if h.exec("deploy") != 0 {
				t.Fatal("a halted tool ran")
			}
		})
	})
}

func idx(xs []string, want string) int {
	for i, x := range xs {
		if x == want {
			return i
		}
	}
	return -1
}

// AskWithAnswer resumes a conversation kept in the ToolNexus file store: the
// halted transcript is saved, the placeholder result is replaced (not
// appended beside), and the finished transcript is saved back.
func TestS15_Suspend_AskWithAnswerStoredConversation(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		store, err := tn.NewFileConversationStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		h := newHarness(t, wire, []string{"deploy"}, turnCalls(call("c1", "deploy")), turnText("done"))
		c := h.client(nil, func(o *tn.ClientOptions) { o.Store = store })

		res, err := c.Ask(bg(), "ship it", h.tk, "build")
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != tn.RunStatusPending {
			t.Fatalf("status %q", res.Status)
		}
		saved, err := store.Get("build")
		if err != nil {
			t.Fatal(err)
		}
		if rs := testkit.ToolResults(saved); len(rs) != 1 || rs[0].ID != "c1" {
			t.Fatalf("the halted transcript was not stored: %+v", rs)
		}

		// A second process would load the request from its own file; here the
		// request comes straight off the result.
		done, err := c.AskWithAnswer(bg(), h.tk, "build", *res.Pending,
			tn.RelayAnswer(res.Pending.ID, []tn.RelayResult{{ID: "c1", Output: "HOST-DEPLOYED"}}))
		if err != nil {
			t.Fatal(err)
		}
		if done.Status != tn.RunStatusDone || done.Text != "done" {
			t.Fatalf("status %q text %q", done.Status, done.Text)
		}
		saved, err = store.Get("build")
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(saved)
		if !strings.Contains(string(raw), "HOST-DEPLOYED") || strings.Contains(string(raw), "Approve the call to deploy?") {
			t.Fatalf("the placeholder must be replaced by the host's result: %s", raw)
		}
		if h.exec("deploy") != 0 {
			t.Fatal("ToolNexus ran the tool on a stored-transcript resume")
		}
	})
}

// A request raised from inside a tool, rather than from the before-tool hook,
// is answered inline by running the tool again with the answer in its context.
// So the tool runs twice. askx raises every approval from the hook, which is
// why its tools run once; this test is the reason that choice matters.
func TestS15_Suspend_ToolRaisedRequestRunsTheToolTwice(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		var mu sync.Mutex
		var runs, answered int
		tool := tn.Tool{
			Name: "pay", Description: "pay", Source: tn.SourceCustom, InputSchema: tn.JSONSchema{"type": "object"},
			Execute: func(_ map[string]any, tc *tn.ToolContext) (tn.ToolResult, error) {
				mu.Lock()
				defer mu.Unlock()
				runs++
				if tc != nil && tc.Answer != nil {
					answered++
					return tn.ToolResult{Output: "PAID"}, nil
				}
				return tn.Pending(tn.Request{ID: "pay-1", Kind: "approval", Prompt: "Approve the payment?"}), nil
			},
		}
		tk, err := tn.CreateToolkit(bg(), tn.Options{Builtins: false, ExtraTools: []tn.Tool{tool}})
		if err != nil {
			t.Fatal(err)
		}
		defer tk.Close()
		llm := testkit.NewLLM(t, wire, turnCalls(call("p1", "pay")), turnText("done"))
		yes := func(r tn.Request) (tn.Answer, error) { return tn.Answer{ID: r.ID, Ok: true}, nil }
		res, err := tn.CreateClient(tn.ClientOptions{
			BaseURL: llm.URL(), Style: tn.ClientStyle(wire), Model: "m", APIKey: "k", WaitFor: yes, MaxTurns: 4, RetryBaseMs: 1,
		}).Run(bg(), "pay it", tk)
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != tn.RunStatusDone || res.ToolCalls[0].Output != "PAID" {
			t.Fatalf("status %q, output %q", res.Status, res.ToolCalls[0].Output)
		}
		if runs != 2 || answered != 1 {
			t.Fatalf("the tool ran %d times (%d with the answer), want 2 and 1", runs, answered)
		}
	})
}
