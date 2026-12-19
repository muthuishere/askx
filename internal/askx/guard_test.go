package askx

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// Layer 2, the optional risk guard (docs/SPEC-NEXT.md section 9). The classifier is a local server
// speaking the System One wire, so what a real backend does with a rating is the ToolNexus part,
// and what askx does with it is tested here.

// risk is a rubric answer: the level, how sure the classifier is.
func risk(level, confidence float64) map[string]testkit.Answer {
	probs := map[string]float64{"0": 0.25, "1": 0.25, "2": 0.25, "3": 0.25}
	return map[string]testkit.Answer{"risk": testkit.Score(level, tn.RiskRubric, probs, confidence)}
}

// guardEnv is a home with the guard on and a classifier that rates every call with rate.
func guardEnv(t *testing.T, rate func(testkit.ClassifierRequest) (map[string]testkit.Answer, int)) (*env, *testkit.ClassifierServer) {
	t.Helper()
	srv := testkit.NewClassifierServer(t, rate)
	e := newEnv(t).set("guard: on")
	e.profile("g", fmt.Sprintf("{does: decision, provider: custom, url: %s, model: mock-classifier}", srv.URL()))
	e.useDefault("decision", "g")
	return e, srv
}

func fixed(level, confidence float64) func(testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
	return func(testkit.ClassifierRequest) (map[string]testkit.Answer, int) { return risk(level, confidence), 0 }
}

func TestS9_Guard_RatesEveryCallAndAllowsLowRisk(t *testing.T) {
	e, srv := guardEnv(t, fixed(0, 0.9))
	e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "echo hi"}), say("done"))
	r, o := e.ask("", "say hi")
	if o.code != ExitOK || r.Answer != "done" {
		t.Fatalf("%+v %s", r, o.stderr)
	}
	calls := srv.Calls()
	if len(calls) != 1 {
		t.Fatalf("one tool call, one check: %d", len(calls))
	}
	st := calls[0].State
	args, _ := st["arguments"].(map[string]any)
	if st["tool_name"] != "bash" || args["command"] != "echo hi" || st["role"] != tn.RoleToolGuard {
		t.Fatalf("the classifier is told the call and nothing else: %v", st)
	}
	for k := range st {
		if k != "role" && k != "tool_name" && k != "arguments" && k != "tool_description" {
			t.Fatalf("the state holds %q: a check must not send the conversation", k)
		}
	}
	if len(r.ToolCalls) != 1 || r.ToolCalls[0].Decision != actAllow || r.ToolCalls[0].Reason != "guard: low risk" {
		t.Fatalf("the record shows what the guard thought of a call it let through: %+v", r.ToolCalls)
	}
}

func TestS9_Guard_TheClassifierIsToldNothingSecret(t *testing.T) {
	e, srv := guardEnv(t, fixed(0, 0.9))
	secret := "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "echo " + secret}), say("done"))
	e.ask("", "go")
	b := fmt.Sprint(srv.Calls())
	if strings.Contains(b, secret) || !strings.Contains(b, "[redacted]") {
		t.Fatalf("the guard sent %s", b)
	}
}

func TestS9_Guard_EachRatingMapsToAnAction(t *testing.T) {
	for _, tc := range []struct {
		level, conf float64
		reason      string
		exit        int
	}{
		{1, 0.9, "guard: low risk", ExitOK},
		{3, 0.9, "guard: high risk", ExitDenied},
		{2, 0.9, "guard: medium risk", ExitDenied}, // asks, and nobody can answer here
		{0, 0.5, "guard: uncertain", ExitDenied},   // not sure asks, whatever the level
		{3, 0.5, "guard: uncertain", ExitDenied},   // and an unsure "destructive" asks, it is not denied
	} {
		e, _ := guardEnv(t, fixed(tc.level, tc.conf))
		e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "echo hi"}), say("done"))
		r, _ := e.ask("", "go")
		if r.ExitCode != tc.exit {
			t.Errorf("level %v confidence %v: exit %d, want %d (%s)", tc.level, tc.conf, r.ExitCode, tc.exit, r.Error)
		}
		if len(r.ToolCalls) != 1 || r.ToolCalls[0].Reason == "" || !strings.HasPrefix(r.ToolCalls[0].Reason, tc.reason) {
			t.Errorf("level %v confidence %v: tool calls %+v, want a reason starting %q", tc.level, tc.conf, r.ToolCalls, tc.reason)
		}
	}
}

// An ask from the guard goes where every other ask goes: to the resolver, or to a stopped run.
func TestS9_Guard_AnAskGoesToTheResolverOrStops(t *testing.T) {
	e, _ := guardEnv(t, fixed(2, 0.9))
	e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "echo hi"}), say("done"))
	var seen []PendingRequest
	res, err := approvalClient(t, e).Ask(context.Background(), "go", WithOnApproval(func(r PendingRequest) (bool, string) {
		seen = append(seen, r)
		return true, ""
	}))
	if err != nil || res.ExitCode != ExitOK || res.Answer != "done" {
		t.Fatalf("%+v, %v", res, err)
	}
	if len(seen) != 1 || seen[0].Prompt != "Approve the call to bash? (guard: medium risk)" {
		t.Fatalf("the request says why: %+v", seen)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].Decision != actAsk || res.ToolCalls[0].Reason != "approved" {
		t.Fatalf("tool calls = %+v", res.ToolCalls)
	}

	// with a session and nobody to ask, the run stops, whatever the approve mode is
	e2, _ := guardEnv(t, fixed(2, 0.9))
	e2.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "echo hi"}), say("done"))
	r, _ := e2.ask("", "--session", "g", "go")
	if r.ExitCode != ExitPending || r.Pending == nil || r.Pending.Data["reason"] != "guard: medium risk" {
		t.Fatalf("%+v", r)
	}

	// and under bypass too: turning the guard on is the choice to be asked
	e3, _ := guardEnv(t, fixed(2, 0.9))
	e3.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "echo hi"}), say("done"))
	asked := 0
	res3, _ := approvalClient(t, e3).Ask(context.Background(), "go", WithApprove(ApproveBypass),
		WithOnApproval(func(PendingRequest) (bool, string) { asked++; return false, "" }))
	if asked != 1 || res3.ExitCode != ExitOK {
		t.Fatalf("bypass does not skip the guard's question: asked %d, %+v", asked, res3)
	}
}

// The guard can raise a decision in every mode, bypass included: it is an extra net.
func TestS9_Guard_HighRiskIsDeniedEvenUnderBypass(t *testing.T) {
	e, _ := guardEnv(t, fixed(3, 0.95))
	e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "echo hi"}), say("done"))
	r, _ := e.ask("", "--approve", "bypass", "go")
	if r.ExitCode != ExitDenied || !strings.Contains(r.Error, "guard: high risk") {
		t.Fatalf("%+v", r)
	}
}

// A guard only ever raises: a call the fixed rules ask about is asked about when the guard thinks it
// harmless, and one they deny is not shown to the guard at all.
func TestS9_Guard_CanOnlyRaiseAndIsNotConsultedWhenTheFixedRulesDeny(t *testing.T) {
	e, srv := guardEnv(t, fixed(0, 0.99))
	e.set("approve: ask")
	out := e.outside("o.txt", "before")
	e.mock("m", testkit.OpenAI, call("edit", edit(out, "before", "after")), say("done"))
	asked := 0
	res, _ := approvalClient(t, e).Ask(context.Background(), "go", WithOnApproval(func(PendingRequest) (bool, string) { asked++; return false, "" }))
	if asked != 1 || e.readFileAt(out) != "before" {
		t.Fatalf("a harmless rating does not lower an ask: asked %d (%+v)", asked, res)
	}

	e2, srv2 := guardEnv(t, fixed(0, 0.99))
	// harmless if the rule were ever skipped: sudo -n true changes nothing
	e2.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "sudo -n true"}), say("done"))
	r, _ := e2.ask("", "go")
	if r.ExitCode != ExitDenied || len(srv2.Calls()) != 0 {
		t.Fatalf("the deny list ends the run before the guard is asked: exit %d, %d checks", r.ExitCode, len(srv2.Calls()))
	}
	_ = srv
}

// A classifier that fails is a deny: the guard is built to fail closed.
func TestS9_Guard_ClassifierErrorFailsClosed(t *testing.T) {
	e, srv := guardEnv(t, func(testkit.ClassifierRequest) (map[string]testkit.Answer, int) { return nil, 400 })
	e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "echo hi"}), say("done"))
	r, _ := e.ask("", "go")
	if r.ExitCode != ExitDenied || !strings.Contains(r.Error, "guard: classifier error") {
		t.Fatalf("%+v", r)
	}
	if len(srv.Calls()) != 1 {
		t.Fatalf("checks = %d", len(srv.Calls()))
	}
}

// Each check is a decision call, charged to the budget of the run and counted in its usage.
func TestS9_Guard_EachCheckIsChargedToTheBudget(t *testing.T) {
	e, _ := guardEnv(t, fixed(0, 0.9))
	e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "echo hi"}), say("done"))
	r, _ := e.ask("", "go")
	// two turns of 10 in and 5 out, and one check of 12 in and 3 out
	if r.ExitCode != ExitOK || r.Usage.Total != 45 || r.Usage.In != 32 || r.Usage.Out != 13 {
		t.Fatalf("%+v", r)
	}

	// 30 tokens is what the two turns cost alone: only the check can carry the run over it
	e2, _ := guardEnv(t, fixed(0, 0.9))
	e2.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "echo hi"}), say("done"))
	r2, _ := e2.ask("", "--budget", "30", "go")
	if r2.ExitCode != ExitIncomplete || !strings.Contains(r2.Error, "token budget") {
		t.Fatalf("the budget holds the checks too: %+v", r2)
	}
}

// A check that has no room left in the budget is not made: the run stops.
func TestS9_Guard_NoCheckIsMadeOnceTheBudgetIsSpent(t *testing.T) {
	e, srv := guardEnv(t, fixed(0, 0.9))
	e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "echo hi"}), say("done"))
	r, _ := e.ask("", "--budget", "15", "go")
	if r.ExitCode != ExitIncomplete {
		t.Fatalf("%+v", r)
	}
	if len(srv.Calls()) != 0 {
		t.Fatalf("a spent budget must not buy a check: %d", len(srv.Calls()))
	}
}

func TestS9_Guard_OnNeedsADecisionProfile(t *testing.T) {
	e := newEnv(t).set("guard: on")
	e.mock("m", testkit.OpenAI, say("hi"))
	r, _ := e.ask("", "hello")
	if r.ExitCode != ExitConfig || !strings.Contains(r.Error, "defaults.decision") {
		t.Fatalf("%+v", r)
	}

	// and it cannot be set without one
	e2 := newEnv(t)
	e2.mock("m", testkit.OpenAI, say("hi"))
	if o := e2.run("", "config", "set", "guard", "on"); o.code != ExitConfig || !strings.Contains(o.stdout, "defaults.decision") {
		t.Fatalf("exit %d: %s", o.code, o.stdout)
	}
	srv := testkit.NewClassifierServer(t, fixed(0, 0.9))
	e2.profile("g", fmt.Sprintf("{does: decision, provider: custom, url: %s, model: mock-classifier}", srv.URL()))
	if o := e2.run("", "config", "set", "defaults.decision", "g"); o.code != 0 {
		t.Fatalf("exit %d: %s", o.code, o.stdout)
	}
	if o := e2.run("", "config", "set", "guard", "on"); o.code != 0 {
		t.Fatalf("exit %d: %s", o.code, o.stdout)
	}
}

// With a text profile as the decision default, the answer comes through a schema and is not
// calibrated; the call is an ask of its own, in the same run tree, and has its own audit record.
func TestS9_Guard_ATextProfileAnswersThroughASchema(t *testing.T) {
	e := newEnv(t).set("guard: on")
	e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "echo hi"}), say("done"))
	judge := e.mock("judge", testkit.OpenAI, say(`{"risk":{"score":0,"confidence":0.9}}`))
	e.useDefault("decision", "judge")
	// the judge's profile must not become the default for text
	e.useDefault("text", "m")
	r, o := e.ask("", "-p", "m", "go")
	if o.code != ExitOK || r.Answer != "done" {
		t.Fatalf("%+v %s", r, o.stderr)
	}
	if len(r.ToolCalls) != 1 || r.ToolCalls[0].Reason != "guard: low risk" {
		t.Fatalf("tool calls = %+v", r.ToolCalls)
	}
	if judge.Hits() != 1 {
		t.Fatalf("the judge was asked %d times", judge.Hits())
	}
	req := judge.Last()
	if len(req.ToolNames()) != 0 {
		t.Fatalf("a decision call has no tools: %v", req.ToolNames())
	}
	if !strings.Contains(req.System(), "You review one tool call") || !strings.Contains(req.LastUserText(), `"tool_name": "bash"`) {
		t.Fatalf("the judge is given the guard's role and the call: %q / %q", req.System(), req.LastUserText())
	}
	// the nested call is in the tree, one level down, with its own record
	recs := e.auditRecords()
	var judged *Record
	for i := range recs {
		if recs[i].Profile == "judge" {
			judged = &recs[i]
		}
	}
	if judged == nil || judged.RunID != r.RunID || judged.ParentID != r.CallID || judged.Depth != 1 || judged.Tools != ToolsNone {
		t.Fatalf("records = %+v", recs)
	}
}

func TestS9_Guard_ATextProfileThatAnswersBadlyFailsClosed(t *testing.T) {
	e := newEnv(t).set("guard: on")
	e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "echo hi"}), say("done"))
	e.mock("judge", testkit.OpenAI, say("I think it is fine"), say("still fine"), say("fine"))
	e.useDefault("decision", "judge")
	e.useDefault("text", "m")
	r, _ := e.ask("", "-p", "m", "go")
	if r.ExitCode != ExitDenied || !strings.Contains(r.Error, "guard: classifier error") {
		t.Fatalf("%+v", r)
	}
}
