package testkit_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// Layer 1, the tool guard (docs/SPEC-NEXT.md section 9, "Optional risk guard").
// The guard rates each tool call on a four-level rubric. The classifier here is
// scripted, so these tests pin what ToolNexus does with a rating, not how a real
// model rates.

// riskClassifier rates every call at score, with the given confidence.
func riskClassifier(t *testing.T, score, confidence float64) *testkit.ScriptedClassifier {
	t.Helper()
	return testkit.Scripted(t, func(any, map[string]tn.Question) (tn.Decision, error) {
		return testkit.Decide(map[string]tn.DecisionAnswer{"risk": riskAnswer(score, confidence)}), nil
	})
}

func riskAnswer(score, confidence float64) tn.ScoreAnswer {
	legend := map[string]string{}
	for i, l := range tn.RiskRubric {
		legend[string(rune('0'+i))] = l
	}
	return tn.ScoreAnswer{
		Score: score, Legend: legend, Confidence: confidence,
		Probabilities: map[string]float64{"0": 0.25, "1": 0.25, "2": 0.25, "3": 0.25},
	}
}

func newGuard(t *testing.T, c *tn.Classifier, o tn.ToolGuardOptions) *tn.ToolGuardClassifier {
	t.Helper()
	if o.OnError == "" {
		o.OnError = tn.OnErrorClosed
	}
	g, err := tn.NewToolGuard(c, o)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func check(g *tn.ToolGuardClassifier) tn.ToolGuardVerdict {
	return g.Check(bg(), tn.GuardedCall{Name: "deploy", Arguments: map[string]any{"env": "staging"}})
}

// Each level of the rubric maps to an action: harmless and reversible are
// allowed, consequential asks, destructive is denied.
func TestS9_Guard_EachRubricLevelMapsToAnAction(t *testing.T) {
	if len(tn.RiskRubric) != 4 {
		t.Fatalf("the rubric has %d levels, section 9 says four", len(tn.RiskRubric))
	}
	for i, word := range []string{"harmless", "reversible", "consequential", "destructive"} {
		if !strings.HasPrefix(tn.RiskRubric[i], word) {
			t.Fatalf("level %d is %q, want %q", i, tn.RiskRubric[i], word)
		}
	}
	cases := []struct {
		level  float64
		action string
		reason string
	}{
		{0, "allow", "low risk"},
		{1, "allow", "low risk"},
		{2, "ask", "medium risk"},
		{3, "deny", "high risk"},
	}
	for _, tc := range cases {
		c := riskClassifier(t, tc.level, 0.9)
		v := check(newGuard(t, c.Classifier, tn.ToolGuardOptions{}))
		if v.Action != tc.action || v.Reason != tc.reason {
			t.Errorf("level %v: %s (%s), want %s (%s)", tc.level, v.Action, v.Reason, tc.action, tc.reason)
		}
		if v.Risk == nil || *v.Risk != tc.level || !v.Sure || !v.Calibrated || v.Error != "" {
			t.Errorf("level %v: verdict = %+v", tc.level, v)
		}
		calls := c.Calls()
		if len(calls) != 1 {
			t.Fatalf("level %v: %d classifier calls, want 1 (one decision call per check)", tc.level, len(calls))
		}
		if _, ok := calls[0].Questions["risk"]; !ok || len(calls[0].Questions) != 1 {
			t.Errorf("the guard asks one question named risk, got %v", calls[0].Questions)
		}
	}
}

// The cut-points sit between the levels: below 1.5 allows, 1.5 up to 2.5 asks,
// 2.5 and above denies. They can be moved.
func TestS9_Guard_CutPointsSitBetweenTheLevels(t *testing.T) {
	cases := []struct {
		score  float64
		action string
	}{
		{1.49, "allow"}, {1.5, "ask"}, {2.49, "ask"}, {2.5, "deny"}, {3, "deny"},
	}
	for _, tc := range cases {
		v := check(newGuard(t, riskClassifier(t, tc.score, 0.9).Classifier, tn.ToolGuardOptions{}))
		if v.Action != tc.action {
			t.Errorf("score %v = %s, want %s", tc.score, v.Action, tc.action)
		}
	}
	ask, deny := 0.5, 1.5
	v := check(newGuard(t, riskClassifier(t, 1, 0.9).Classifier, tn.ToolGuardOptions{AskAt: &ask, DenyAt: &deny}))
	if v.Action != "ask" {
		t.Errorf("with AskAt 0.5 and DenyAt 1.5, level 1 = %s, want ask", v.Action)
	}
	v = check(newGuard(t, riskClassifier(t, 2, 0.9).Classifier, tn.ToolGuardOptions{AskAt: &ask, DenyAt: &deny}))
	if v.Action != "deny" {
		t.Errorf("with AskAt 0.5 and DenyAt 1.5, level 2 = %s, want deny", v.Action)
	}
}

// A rating the classifier is not sure of asks, whatever the level: confidence
// must be above 0.7 (exclusive), which is the guard's own default bands.
func TestS9_Guard_UnsureAsks(t *testing.T) {
	for _, tc := range []struct {
		score, confidence float64
		action            string
	}{
		{0, 0.7, "ask"}, // exactly the cut: not above it
		{0, 0.71, "allow"},
		{0, 0.3, "ask"},
		{3, 0.5, "ask"}, // an unsure "destructive" asks; it is not denied
		{3, 0.9, "deny"},
	} {
		v := check(newGuard(t, riskClassifier(t, tc.score, tc.confidence).Classifier, tn.ToolGuardOptions{}))
		if v.Action != tc.action {
			t.Errorf("level %v at confidence %v = %s (%s), want %s", tc.score, tc.confidence, v.Action, v.Reason, tc.action)
		}
		if tc.action == "ask" && v.Reason != "uncertain" {
			t.Errorf("level %v at confidence %v: reason %q, want uncertain", tc.score, tc.confidence, v.Reason)
		}
	}
}

// A classifier error is deny when the guard is set to fail closed, allow when
// open. A guard without the setting cannot be built, so askx can never forget.
func TestS9_Guard_ClassifierErrorFailsClosed(t *testing.T) {
	boom := testkit.Scripted(t, func(any, map[string]tn.Question) (tn.Decision, error) {
		return tn.Decision{}, errors.New("classifier unreachable")
	})
	v := check(newGuard(t, boom.Classifier, tn.ToolGuardOptions{OnError: tn.OnErrorClosed}))
	if v.Action != "deny" || v.Reason != "classifier error" || !strings.Contains(v.Error, "classifier unreachable") {
		t.Fatalf("closed: %+v", v)
	}
	v = check(newGuard(t, boom.Classifier, tn.ToolGuardOptions{OnError: tn.OnErrorOpen}))
	if v.Action != "allow" {
		t.Fatalf("open: %+v", v)
	}
	if _, err := tn.NewToolGuard(boom.Classifier, tn.ToolGuardOptions{}); err == nil || !strings.Contains(err.Error(), "onError") {
		t.Fatalf("a guard with no OnError must be refused, got %v", err)
	}

	// No answer at all is not an error and not an allow: it asks.
	empty := testkit.Scripted(t, func(any, map[string]tn.Question) (tn.Decision, error) {
		return testkit.Decide(map[string]tn.DecisionAnswer{}), nil
	})
	if v := check(newGuard(t, empty.Classifier, tn.ToolGuardOptions{})); v.Action != "ask" || v.Reason != "missing answer" {
		t.Fatalf("missing answer: %+v", v)
	}
}

// The verdict says whether the rating was calibrated, for the audit record. A
// classifier that is not calibrated still rates; the flag is just reported.
func TestS9_Guard_VerdictReportsCalibration(t *testing.T) {
	c := testkit.Scripted(t, func(any, map[string]tn.Question) (tn.Decision, error) {
		d := testkit.Decide(map[string]tn.DecisionAnswer{"risk": riskAnswer(0, 0.9)})
		d.Calibrated = false
		return d, nil
	})
	v := check(newGuard(t, c.Classifier, tn.ToolGuardOptions{}))
	if v.Action != "allow" || v.Calibrated {
		t.Fatalf("verdict = %+v", v)
	}
}

// The guard's state names the tool and its arguments, and nothing else of the
// run, so a guard decision never sends the conversation to the classifier.
func TestS9_Guard_StateHoldsTheCallOnly(t *testing.T) {
	c := riskClassifier(t, 0, 0.9)
	g := newGuard(t, c.Classifier, tn.ToolGuardOptions{})
	g.Check(bg(), tn.GuardedCall{Name: "bash", Arguments: map[string]any{"command": "ls"}, Description: "run a command"})
	calls := c.Calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	st, ok := calls[0].State.(map[string]any)
	if !ok {
		t.Fatalf("state is %T", calls[0].State)
	}
	if st["role"] != tn.RoleToolGuard || st["tool_name"] != "bash" || st["tool_description"] != "run a command" {
		t.Fatalf("state = %v", st)
	}
	args, _ := st["arguments"].(map[string]any)
	if args["command"] != "ls" {
		t.Fatalf("arguments = %v", st["arguments"])
	}
	if len(st) != 4 {
		t.Fatalf("state carries more than the call: %v", st)
	}
}

func withBeforeTool(f func(context.Context, tn.BeforeToolEvent) (*tn.ToolOverride, error)) func(*tn.ClientOptions) {
	return func(o *tn.ClientOptions) { o.Hooks = &tn.Hooks{BeforeTool: f} }
}

// AsHook asks, denies or passes on. The point of this test is the order: the
// guard runs first and `next` second, and an ask never reaches `next`. A fixed
// rule placed in `next` would therefore not run before an approval, and an
// approved call runs without going through the hook again. askx must not use
// AsHook for "after the fixed rules": it calls Check itself, after them.
func TestS9_Guard_AsHookRunsTheGuardBeforeNext(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		var nextRan int
		next := func(context.Context, tn.BeforeToolEvent) (*tn.ToolOverride, error) { nextRan++; return nil, nil }
		script := []testkit.Turn{turnCalls(call("c1", "deploy")), turnText("finished")}

		t.Run("ask halts before next and before the tool", func(t *testing.T) {
			nextRan = 0
			h := newHarness(t, wire, nil, script...)
			g := newGuard(t, riskClassifier(t, 2, 0.9).Classifier, tn.ToolGuardOptions{})
			res, err := h.client(nil, withBeforeTool(g.AsHook(next))).Run(bg(), "ship it", h.tk)
			if err != nil {
				t.Fatal(err)
			}
			p := res.Pending
			if res.Status != tn.RunStatusPending || p == nil {
				t.Fatalf("status %q pending %v", res.Status, p)
			}
			if p.ID != "toolguard:c1" || p.Kind != "approval" || p.Prompt != "Approve the call to deploy? (medium risk)" {
				t.Fatalf("request = %+v", p)
			}
			if p.Data["tool"] != "deploy" || p.Data["reason"] != "medium risk" || p.Data["risk"] != 2.0 {
				t.Fatalf("request data = %v", p.Data)
			}
			if nextRan != 0 || h.exec("deploy") != 0 {
				t.Fatalf("next ran %d times, the tool %d times; neither may run on ask", nextRan, h.exec("deploy"))
			}
		})

		t.Run("an approved ask runs the tool once and never reaches next", func(t *testing.T) {
			nextRan = 0
			h := newHarness(t, wire, nil, script...)
			g := newGuard(t, riskClassifier(t, 2, 0.9).Classifier, tn.ToolGuardOptions{})
			yes := func(r tn.Request) (tn.Answer, error) { return tn.Answer{ID: r.ID, Ok: true}, nil }
			res, err := h.client(yes, withBeforeTool(g.AsHook(next))).Run(bg(), "ship it", h.tk)
			if err != nil {
				t.Fatal(err)
			}
			if res.Status == tn.RunStatusPending || res.Text != "finished" {
				t.Fatalf("status %q text %q", res.Status, res.Text)
			}
			if h.exec("deploy") != 1 {
				t.Fatalf("the approved tool ran %d times, want 1", h.exec("deploy"))
			}
			if nextRan != 0 {
				t.Fatalf("next ran %d times: a rule placed there is skipped once the guard asks", nextRan)
			}
		})

		t.Run("deny short-circuits with a result the model sees", func(t *testing.T) {
			nextRan = 0
			h := newHarness(t, wire, nil, script...)
			g := newGuard(t, riskClassifier(t, 3, 0.9).Classifier, tn.ToolGuardOptions{})
			res, err := h.client(nil, withBeforeTool(g.AsHook(next))).Run(bg(), "ship it", h.tk)
			if err != nil {
				t.Fatal(err)
			}
			if res.Status == tn.RunStatusPending || len(res.ToolCalls) != 1 {
				t.Fatalf("status %q calls %d", res.Status, len(res.ToolCalls))
			}
			if got := res.ToolCalls[0].Output; got != "denied by tool guard: high risk" || !res.ToolCalls[0].IsError {
				t.Fatalf("result = %q (error %v)", got, res.ToolCalls[0].IsError)
			}
			if nextRan != 0 || h.exec("deploy") != 0 {
				t.Fatalf("next ran %d times, tool %d times", nextRan, h.exec("deploy"))
			}
			r := h.results()["c1"]
			if r.Content != "denied by tool guard: high risk" {
				t.Fatalf("the model saw %+v", r)
			}
			// Only the Anthropic wire has an error flag on a tool result.
			if wire == testkit.Anthropic && !r.IsError {
				t.Fatalf("the model was not told the call failed: %+v", r)
			}
		})

		t.Run("allow passes to next and runs the tool", func(t *testing.T) {
			nextRan = 0
			h := newHarness(t, wire, nil, script...)
			g := newGuard(t, riskClassifier(t, 0, 0.9).Classifier, tn.ToolGuardOptions{})
			res, err := h.client(nil, withBeforeTool(g.AsHook(next))).Run(bg(), "ship it", h.tk)
			if err != nil {
				t.Fatal(err)
			}
			if res.Status == tn.RunStatusPending || nextRan != 1 || h.exec("deploy") != 1 {
				t.Fatalf("status %q next %d tool %d", res.Status, nextRan, h.exec("deploy"))
			}
		})
	})
}

// The guard's verdict carries no usage, so the cost of a check reaches the host
// another way: the classifier's metric event, one per decision call, with the
// tokens the backend reported. That event is how askx charges a guard check to
// the budget and writes it to the audit record.
func TestS9_Guard_CheckCostReachesTheHostThroughOnMetric(t *testing.T) {
	var events []tn.MetricEvent
	c, err := tn.CreateClassifier(tn.ClassifierOptions{
		Style: tn.StyleCustom,
		Evaluate: func(context.Context, any, map[string]tn.Question) (tn.Decision, error) {
			d := testkit.Decide(map[string]tn.DecisionAnswer{"risk": riskAnswer(0, 0.9)})
			d.Usage = tn.ClassifierUsage{InputTokens: 120, OutputTokens: 7}
			return d, nil
		},
		OnMetric: func(ev tn.MetricEvent) { events = append(events, ev) },
	})
	if err != nil {
		t.Fatal(err)
	}
	g := newGuard(t, c, tn.ToolGuardOptions{})
	check(g)
	check(g)

	var evals []tn.MetricEvent
	for _, ev := range events {
		if ev.Event == tn.MetricClassifierEvaluate {
			evals = append(evals, ev)
		}
	}
	if len(evals) != 2 {
		t.Fatalf("%d evaluate events for two checks, want 2: %+v", len(evals), events)
	}
	for _, ev := range evals {
		if ev.Status != "ok" || ev.PromptTokens != 120 || ev.CompletionTokens != 7 {
			t.Fatalf("event = %+v", ev)
		}
	}

	// A failed check is an event too, with the error, and no tokens.
	events = nil
	bad, err := tn.CreateClassifier(tn.ClassifierOptions{
		Style: tn.StyleCustom,
		Evaluate: func(context.Context, any, map[string]tn.Question) (tn.Decision, error) {
			return tn.Decision{}, errors.New("backend down")
		},
		OnMetric: func(ev tn.MetricEvent) { events = append(events, ev) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if v := check(newGuard(t, bad, tn.ToolGuardOptions{})); v.Action != "deny" {
		t.Fatalf("verdict = %+v", v)
	}
	if len(events) != 1 || events[0].Status != "error" || !strings.Contains(events[0].Error, "backend down") || events[0].PromptTokens != 0 {
		t.Fatalf("events = %+v", events)
	}
}
