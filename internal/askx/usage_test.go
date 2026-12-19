package askx

import (
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// What a run spent stays counted when the run stops early (spec sections 12 and 16.7).

var fiftyTokens = &testkit.Usage{In: 40, Out: 10}

func TestS16_7_Usage_ADeniedRunKeepsWhatItSpent(t *testing.T) {
	turn := testkit.Turn{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": "sudo rm -rf /"}}}, Usage: fiftyTokens}
	forEachWire(t, []testkit.Turn{turn, say("never reached")}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r, o := e.ask("", "go")
		if o.code != ExitDenied || r.Usage.Total != 50 || r.Usage.In != 40 || r.Usage.Out != 10 || r.Turns != 1 {
			t.Fatalf("%+v %+v", r, o)
		}
		if a := e.lastAudit(); a.Usage != r.Usage || a.Exit != ExitDenied || a.Status != "denied" {
			t.Fatalf("the audit record must say the same: %+v", a)
		}
	})
}

func TestS16_7_Usage_AFailureOnALaterTurnKeepsTheEarlierTurns(t *testing.T) {
	first := testkit.Turn{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": "echo hi"}}}, Usage: fiftyTokens}
	forEachWire(t, []testkit.Turn{first, {Status: 400, Error: "turn two broke"}}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r, o := e.ask("", "go")
		if o.code != ExitError || !strings.Contains(r.Error, "turn two broke") || r.Usage.Total != 50 || r.Turns != 1 {
			t.Fatalf("%+v %+v", r, o)
		}
		if a := e.lastAudit(); a.Usage.Total != 50 || a.Exit != ExitError || len(a.ToolCalls) != 1 {
			t.Fatalf("%+v", a)
		}
	})
}

func TestS12_Exit_ARunawayToolLoopStopsAtTheTurnLimitWithExit4(t *testing.T) {
	loop := testkit.Turn{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": "echo again"}}}, Usage: &testkit.Usage{In: 10, Out: 5}}
	forEachWire(t, []testkit.Turn{loop}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r, o := e.ask("", "go")
		if o.code != ExitIncomplete || r.Status != StatusIncomplete || r.Turns != 10 || r.Usage.Total != 150 || llm.Hits() != 10 {
			t.Fatalf("%+v %+v (hits %d)", r, o, llm.Hits())
		}
		a := e.lastAudit()
		if a.Exit != ExitIncomplete || a.Turns != 10 || a.Usage.Total != 150 || len(a.ToolCalls) != 10 {
			t.Fatalf("the audit record keeps the whole run: %+v", a)
		}
	})
}

func TestS16_3_Anthropic_TheKeyAndVersionGoInTheHeadersAndNeverInTheOutput(t *testing.T) {
	e := newEnv(t)
	e.vars["MY_ANTHROPIC_KEY"] = "sk-ant-secret-value-123"
	llm := testkit.NewLLM(t, testkit.Anthropic, say("pong"))
	e.profile("m", "{does: text, provider: anthropic, url: "+llm.URL()+", model: claude-test, key_env: MY_ANTHROPIC_KEY}")
	o := e.run("", "--json", "ping")
	if o.code != 0 || strings.Contains(o.stdout, "sk-ant-secret-value-123") || strings.Contains(o.stderr, "sk-ant-secret-value-123") {
		t.Fatalf("%+v", o)
	}
	req := llm.Last()
	if req.Header.Get("x-api-key") != "sk-ant-secret-value-123" || req.Header.Get("anthropic-version") == "" || !strings.HasSuffix(req.Path, "/messages") {
		t.Fatalf("path %q header %v", req.Path, req.Header)
	}
	for _, rec := range e.auditRecords() {
		if strings.Contains(rec.Error+rec.Prompt+rec.Answer, "sk-ant-secret-value-123") {
			t.Fatalf("key in the audit: %+v", rec)
		}
	}
}

func TestS16_3_OpenAI_TheKeyGoesInTheBearerHeader(t *testing.T) {
	e := newEnv(t)
	e.vars["MY_OPENAI_KEY"] = "sk-secret-value-456"
	llm := testkit.NewLLM(t, testkit.OpenAI, say("pong"))
	e.profile("m", "{does: text, provider: openai, url: "+llm.URL()+", model: gpt-test, key_env: MY_OPENAI_KEY}")
	o := e.run("", "ping")
	if o.code != 0 || strings.Contains(o.stdout+o.stderr, "sk-secret-value-456") {
		t.Fatalf("%+v", o)
	}
	if got := llm.Last().Header.Get("Authorization"); got != "Bearer sk-secret-value-456" {
		t.Fatalf("Authorization = %q", got)
	}
}

func TestS16_2_Key_ANamedKeyThatIsNotSetIsExit3AndNamesTheVariable(t *testing.T) {
	e := newEnv(t)
	llm := testkit.NewLLM(t, testkit.OpenAI, say("x"))
	e.profile("m", "{does: text, provider: openai, url: "+llm.URL()+", model: m, key_env: ASKX_TEST_UNSET_KEY}")
	o := e.run("", "ping")
	if o.code != ExitConfig || !strings.Contains(o.stderr, "ASKX_TEST_UNSET_KEY") || llm.Hits() != 0 {
		t.Fatalf("%+v hits %d", o, llm.Hits())
	}
}

func TestS16_2_Key_AValueThatLooksLikeAKeyIsRefusedInPlaceOfTheName(t *testing.T) {
	e := newEnv(t)
	llm := testkit.NewLLM(t, testkit.OpenAI, say("x"))
	e.profile("m", "{does: text, provider: openai, url: "+llm.URL()+", model: m, key_env: sk-this-is-a-raw-key-not-a-name-1234567890}")
	o := e.run("", "ping")
	if o.code != ExitConfig || strings.Contains(o.stdout+o.stderr, "sk-this-is-a-raw-key-not-a-name-1234567890") {
		t.Fatalf("a raw key must be refused without echoing it: %+v", o)
	}
}
