package askx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	tn "github.com/muthuishere/toolnexus/golang"
)

// newUsageMockEnv starts a multi-turn OpenAI mock server where each turn reports
// custom prompt/completion token counts.
func newUsageMockEnv(t *testing.T, promptPerTurn, completionPerTurn int, replies ...map[string]any) (*env, *int) {
	t.Helper()
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		idx := calls
		calls++
		mu.Unlock()
		if idx >= len(replies) {
			idx = len(replies) - 1
		}
		msg := replies[idx]
		finish := "stop"
		if _, ok := msg["tool_calls"]; ok {
			finish = "tool_calls"
		}
		json.NewEncoder(w).Encode(map[string]any{
			"id":      "x",
			"object":  "chat.completion",
			"model":   "mock-budget",
			"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": finish}},
			"usage": map[string]any{
				"prompt_tokens":     promptPerTurn,
				"completion_tokens": completionPerTurn,
				"total_tokens":      promptPerTurn + completionPerTurn,
			},
		})
	}))
	t.Cleanup(srv.Close)

	e := &env{t: t, home: t.TempDir(), work: t.TempDir(), srv: srv}
	e.vars = map[string]string{"ASKX_HOME": e.home}
	old, _ := os.Getwd()
	os.Chdir(e.work)
	t.Cleanup(func() { os.Chdir(old) })
	if _, code := e.run("", "profile", "edit", "default", "--base-url", srv.URL+"/v1", "--model", "mock-budget"); code != 0 {
		t.Fatalf("setup profile failed")
	}
	return e, &calls
}

func TestMaxTokensBudgetStopsMultiTurnAndAudits(t *testing.T) {
	// Each turn uses 100 prompt + 50 completion = 150 tokens.
	// Turn 1: tool call (150 total <= 250) -> continues.
	// Turn 2: tool call (300 total > 250) -> hard-stops before turn 3 with ExitIncomplete (4).
	e, calls := newUsageMockEnv(t, 100, 50,
		toolCall("read", map[string]any{"path": "a.txt"}),
		toolCall("read", map[string]any{"path": "a.txt"}),
		text("should never reach turn 3"),
	)
	if err := os.WriteFile(filepath.Join(e.work, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, code := e.run("", "--full", "--max-tokens-budget", "250", "read a.txt repeatedly")
	if code != ExitIncomplete {
		t.Fatalf("expected ExitIncomplete (%d), got %d (res=%v)", ExitIncomplete, code, res)
	}
	if *calls != 2 {
		t.Fatalf("expected loop to stop after 2 LLM calls, got %d", *calls)
	}
	if res["status"] != "error" {
		t.Fatalf("expected status error, got %v", res["status"])
	}
	if res["reason"] != "budget_exceeded" {
		t.Fatalf("expected reason budget_exceeded in --full, got %v", res["reason"])
	}
	if turns, _ := res["turns"].(float64); int(turns) != 2 {
		t.Fatalf("expected 2 turns in --full, got %v", res["turns"])
	}
	usage, ok := res["usage"].(map[string]any)
	if !ok {
		t.Fatalf("expected usage map in --full, got %T (%v)", res["usage"], res["usage"])
	}
	if total, _ := usage["totalTokens"].(float64); int(total) != 300 {
		t.Fatalf("expected 300 totalTokens in --full, got %v", usage)
	}
	if errStr, _ := res["error"].(string); !strings.Contains(errStr, "budget exceeded") {
		t.Fatalf("expected error to mention budget exceeded, got %q", errStr)
	}

	// Verify audit JSONL recorded partial turns, usage, exit 4, and reason.
	recs, err := readAudit(e.home)
	if err != nil || len(recs) == 0 {
		t.Fatalf("readAudit: err=%v len=%d", err, len(recs))
	}
	last := recs[len(recs)-1]
	if last.Exit != ExitIncomplete || last.Reason != "budget_exceeded" || last.Turns != 2 {
		t.Fatalf("unexpected audit record: %+v", last)
	}
	uMap, _ := last.Usage.(map[string]any)
	if total, _ := uMap["totalTokens"].(float64); int(total) != 300 {
		t.Fatalf("expected 300 totalTokens in audit, got %+v", last.Usage)
	}
}

func TestProfileMaxTokensBudgetStopsWithExitIncomplete(t *testing.T) {
	e, _ := newUsageMockEnv(t, 60, 40,
		toolCall("read", map[string]any{"path": "a.txt"}),
		text("done"),
	)
	if err := os.WriteFile(filepath.Join(e.work, "a.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, code := e.run("", "profile", "edit", "default", "--max-tokens-budget", "150"); code != ExitOK {
		t.Fatalf("profile edit failed: %d", code)
	}
	res, code := e.run("", "--full", "go")
	if code != ExitIncomplete {
		t.Fatalf("expected ExitIncomplete (%d), got %d (res=%v)", ExitIncomplete, code, res)
	}
	if res["reason"] != "budget_exceeded" {
		t.Fatalf("expected reason budget_exceeded, got %v", res["reason"])
	}
}

func TestMaxCostBudgetStopsMultiTurnAndReportsCost(t *testing.T) {
	// 1,000 prompt @ $10/1M = $0.010; 500 completion @ $20/1M = $0.010 -> $0.020 per turn.
	// Budget $0.03: turn 1 ($0.02 <= $0.03) continues; turn 2 ($0.04 > $0.03) stops with ExitIncomplete.
	e, calls := newUsageMockEnv(t, 1000, 500,
		toolCall("read", map[string]any{"path": "a.txt"}),
		toolCall("read", map[string]any{"path": "a.txt"}),
		text("should not run"),
	)
	if err := os.WriteFile(filepath.Join(e.work, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, code := e.run("", "profile", "edit", "default", "--cost-per-1m-in", "10", "--cost-per-1m-out", "20"); code != ExitOK {
		t.Fatalf("profile edit rates failed: %d", code)
	}

	res, code := e.run("", "--full", "--max-cost", "0.03", "check file")
	if code != ExitIncomplete {
		t.Fatalf("expected ExitIncomplete (%d), got %d (res=%v)", ExitIncomplete, code, res)
	}
	if *calls != 2 {
		t.Fatalf("expected stop after 2 turns, got %d", *calls)
	}
	if res["reason"] != "budget_exceeded" {
		t.Fatalf("expected reason budget_exceeded, got %v", res["reason"])
	}
	cost, _ := res["cost_usd"].(float64)
	if cost < 0.039 || cost > 0.041 {
		t.Fatalf("expected cost_usd ~0.04, got %v", res["cost_usd"])
	}

	recs, err := readAudit(e.home)
	if err != nil || len(recs) == 0 {
		t.Fatalf("readAudit: err=%v len=%d", err, len(recs))
	}
	last := recs[len(recs)-1]
	if last.Exit != ExitIncomplete || last.Reason != "budget_exceeded" || last.CostUSD < 0.039 {
		t.Fatalf("unexpected audit record: %+v", last)
	}
}

func TestProfileUnderBudgetCompletesNormally(t *testing.T) {
	// 100 prompt + 50 completion = 150 tokens, cost = (100*1 + 50*2)/1e6 = $0.0002.
	e, _ := newUsageMockEnv(t, 100, 50, text("all good"))
	if _, code := e.run("", "profile", "edit", "default",
		"--max-tokens-budget", "500",
		"--max-cost", "0.05",
		"--cost-per-1m-in", "1",
		"--cost-per-1m-out", "2",
	); code != ExitOK {
		t.Fatalf("profile edit failed: %d", code)
	}

	res, code := e.run("", "--full", "hello")
	if code != ExitOK {
		t.Fatalf("expected ExitOK, got %d (res=%v)", code, res)
	}
	if res["answer"] != "all good" {
		t.Fatalf("unexpected answer: %v", res["answer"])
	}
	if _, hasReason := res["reason"]; hasReason {
		t.Fatalf("did not expect reason on normal completion, got %v", res["reason"])
	}
	cost, _ := res["cost_usd"].(float64)
	if cost <= 0 {
		t.Fatalf("expected positive cost_usd when rates configured, got %v", res["cost_usd"])
	}
}

func TestZeroTokenUsageNeverFalselyTriggersBudget(t *testing.T) {
	// Simulates CLI/ACP honest-zero behavior where token counts are 0.
	e, _ := newUsageMockEnv(t, 0, 0, text("zero-usage-ok"))
	if _, code := e.run("", "profile", "edit", "default",
		"--max-tokens-budget", "10",
		"--max-cost", "0.000001",
		"--cost-per-1m-in", "100",
		"--cost-per-1m-out", "100",
	); code != ExitOK {
		t.Fatalf("profile edit failed: %d", code)
	}
	res, code := e.run("", "--full", "hello")
	if code != ExitOK {
		t.Fatalf("expected ExitOK for zero-token backend, got %d (res=%v)", code, res)
	}
	if res["answer"] != "zero-usage-ok" {
		t.Fatalf("unexpected answer: %v", res["answer"])
	}

	// Also verify budgetTracker directly with zero-usage MetricEvent.
	bt := newBudgetTracker(Profile{MaxTokensBudget: 1, MaxCost: 0.000001, CostPer1MIn: 100, CostPer1MOut: 100})
	bt.onMetric(tn.MetricEvent{Event: "llm", Status: "ok", PromptTokens: 0, CompletionTokens: 0})
	if err := bt.checkAfterLLM(); err != nil {
		t.Fatalf("expected nil error for zero-token usage, got %v", err)
	}
}

func TestNegativeBudgetFlagsRejected(t *testing.T) {
	e, _ := newUsageMockEnv(t, 10, 5, text("ok"))
	if _, code := e.run("", "--max-tokens-budget", "-5", "hi"); code != ExitUsage {
		t.Fatalf("expected ExitUsage for negative --max-tokens-budget, got %d", code)
	}
	if _, code := e.run("", "--max-cost", "-1.0", "hi"); code != ExitUsage {
		t.Fatalf("expected ExitUsage for negative --max-cost, got %d", code)
	}
}
