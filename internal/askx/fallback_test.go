package askx

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// A profile's fallback is the list of profiles to try, in order, when its endpoint fails
// (spec section 16.2: same does only).

func TestS16_2_Fallback_AFailedPrimaryFallsToTheNextProfileAndSaysSo(t *testing.T) {
	e := newEnv(t)
	e.mockOpts("primary", testkit.OpenAI, "fallback: [secondary]", testkit.Turn{Status: 400, Error: "primary is down"})
	e.profile("secondary", fmt.Sprintf("{does: text, provider: anthropic, url: %s, model: sec-model}", testkit.NewLLM(t, testkit.Anthropic, say("from secondary")).URL()))
	r, o := e.ask("", "hello")
	if o.code != 0 || r.Answer != "from secondary" || r.Profile != "secondary" || r.Model != "sec-model" {
		t.Fatalf("%+v %+v", r, o)
	}
	// the result names the profile that answered; the audit record also names the ones that failed
	recs := e.auditRecords()
	if len(recs) != 1 || recs[0].Profile != "secondary" || recs[0].Status != "ok" || len(recs[0].FallbackAttempts) != 1 {
		t.Fatalf("one audit record per call: %+v", recs)
	}
	if a := recs[0].FallbackAttempts[0]; a.Profile != "primary" || a.Model != "mock-small" || !strings.Contains(a.Error, "primary is down") {
		t.Fatalf("fallback_attempts = %+v", recs[0].FallbackAttempts)
	}
}

func TestS16_2_Fallback_AnUnreachablePrimaryFallsOver(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL + "/v1"
	dead.Close() // connection refused from here on

	e := newEnv(t)
	e.profile("primary", fmt.Sprintf("{does: text, provider: openai, url: %s, model: m, fallback: [secondary]}", deadURL))
	e.mock("secondary", testkit.OpenAI, say("saved by secondary"))
	r, o := e.ask("", "-p", "primary", "ping")
	if o.code != 0 || r.Answer != "saved by secondary" || r.Profile != "secondary" || len(e.lastAudit().FallbackAttempts) != 1 {
		t.Fatalf("%+v %+v", r, o)
	}
}

func TestS16_2_Fallback_TheChainIsFollowedTransitively(t *testing.T) {
	e := newEnv(t)
	e.mockOpts("a", testkit.OpenAI, "fallback: [b]", testkit.Turn{Status: 401, Error: "bad key"})
	e.mockOpts("b", testkit.OpenAI, "fallback: [c]", testkit.Turn{Status: 404, Error: "no such model"})
	e.mock("c", testkit.OpenAI, say("from c"))
	e.useDefault("text", "a")
	r, o := e.ask("", "hello")
	at := e.lastAudit().FallbackAttempts
	if o.code != 0 || r.Profile != "c" || r.Answer != "from c" || len(at) != 2 || at[0].Profile != "a" || at[1].Profile != "b" {
		t.Fatalf("%+v %+v attempts %+v", r, o, at)
	}
}

func TestS16_2_Fallback_AllFailingIsExit1WithOneSummary(t *testing.T) {
	e := newEnv(t)
	e.mockOpts("a", testkit.OpenAI, "fallback: [b]", testkit.Turn{Status: 400, Error: "a down"})
	e.mock("b", testkit.OpenAI, testkit.Turn{Status: 400, Error: "b down"})
	e.useDefault("text", "a")
	r, o := e.ask("", "hello")
	if o.code != ExitError || r.Status != StatusError || !strings.Contains(r.Error, "all profiles in fallback chain failed") ||
		!strings.Contains(r.Error, "a down") || !strings.Contains(r.Error, "b down") {
		t.Fatalf("%+v %+v", r, o)
	}
	recs := e.auditRecords()
	if len(recs) != 1 || recs[0].Status != "error" || recs[0].Exit != ExitError || len(recs[0].FallbackAttempts) != 2 {
		t.Fatalf("%+v", recs)
	}
}

func TestS16_2_Fallback_AnUnknownOrCircularTargetIsExit3BeforeAnyCall(t *testing.T) {
	cases := map[string]struct {
		profiles map[string]string // name -> fallback list
		ask      string
		want     string
	}{
		"unknown":  {map[string]string{"a": "[nope]"}, "a", "nope"},
		"circular": {map[string]string{"a": "[b]", "b": "[a]"}, "a", "circular"},
		"self":     {map[string]string{"a": "[a]"}, "a", "circular"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			llm := testkit.NewLLM(t, testkit.OpenAI, say("never"))
			for p, fb := range c.profiles {
				e.profile(p, fmt.Sprintf("{does: text, provider: openai, url: %s, model: m, fallback: %s}", llm.URL(), fb))
			}
			r, o := e.ask("", "-p", c.ask, "hello")
			if o.code != ExitConfig || !strings.Contains(strings.ToLower(r.Error), c.want) || llm.Hits() != 0 {
				t.Fatalf("%+v %+v (hits %d)", r, o, llm.Hits())
			}
		})
	}
}

func TestS16_2_Fallback_OnlyAProfileOfTheSameDoesQualifies(t *testing.T) {
	e := newEnv(t)
	e.mockOpts("a", testkit.OpenAI, "fallback: [pics]", say("x"))
	e.profile("pics", "{does: image, provider: openai, model: gpt-image-1, key_env: OPENAI_API_KEY}")
	r, o := e.ask("", "hello")
	if o.code != ExitConfig || !strings.Contains(r.Error, "pics") {
		t.Fatalf("%+v %+v", r, o)
	}
}

func TestS16_2_Fallback_APolicyDenialNeverFallsBack(t *testing.T) {
	e := newEnv(t)
	e.mockOpts("a", testkit.OpenAI, "fallback: [b]", call("bash", map[string]any{"command": "sudo rm -rf /"}))
	second := e.mock("b", testkit.OpenAI, say("b must not be called"))
	e.useDefault("text", "a")
	r, o := e.ask("", "run something dangerous")
	if o.code != ExitDenied || second.Hits() != 0 || r.Profile != "a" || len(e.lastAudit().FallbackAttempts) != 0 {
		t.Fatalf("%+v %+v (second hits %d)", r, o, second.Hits())
	}
}

func TestS16_2_Fallback_AnIOErrorNeverFallsBack(t *testing.T) {
	e := newEnv(t)
	e.mockOpts("a", testkit.OpenAI, "fallback: [b]", say("file content"))
	second := e.mock("b", testkit.OpenAI, say("b must not be called"))
	e.useDefault("text", "a")
	if err := os.MkdirAll(filepath.Join(e.work, "outdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	o := e.run("", "-o", "outdir", "write something") // -o names a directory: writing it fails
	if o.code != ExitIO || second.Hits() != 0 {
		t.Fatalf("%+v (second hits %d)", o, second.Hits())
	}
}
