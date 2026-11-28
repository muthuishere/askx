package askx

import (
	"errors"
	"fmt"
	"sync"

	tn "github.com/muthuishere/toolnexus/golang"
)

// errBudgetExceeded aborts the ToolNexus run from Hooks.AfterLLM once a
// cumulative token or cost budget is exceeded.
var errBudgetExceeded = errors.New("budget exceeded")

type budgetConfig struct {
	MaxTokensBudget int
	MaxCost         float64
	CostPer1MIn     float64
	CostPer1MOut    float64
}

type budgetTracker struct {
	mu       sync.Mutex
	cfg      budgetConfig
	turns    int
	usage    tn.Usage
	costUSD  float64
	exceeded string
}

func newBudgetTracker(p Profile) *budgetTracker {
	return &budgetTracker{
		cfg: budgetConfig{
			MaxTokensBudget: p.MaxTokensBudget,
			MaxCost:         p.MaxCost,
			CostPer1MIn:     p.CostPer1MIn,
			CostPer1MOut:    p.CostPer1MOut,
		},
	}
}

func (b *budgetTracker) onMetric(ev tn.MetricEvent) {
	if ev.Event != "llm" || ev.Status != "ok" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.turns++
	b.usage.PromptTokens += ev.PromptTokens
	b.usage.CompletionTokens += ev.CompletionTokens
	b.usage.TotalTokens += ev.PromptTokens + ev.CompletionTokens
	if b.cfg.CostPer1MIn > 0 || b.cfg.CostPer1MOut > 0 {
		b.costUSD = computeCostUSD(b.usage.PromptTokens, b.usage.CompletionTokens, b.cfg.CostPer1MIn, b.cfg.CostPer1MOut)
	}
}

func (b *budgetTracker) checkAfterLLM() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	// Honest-zero behavior: backends that report zero token usage (e.g. CLI/ACP
	// adapters) never falsely trigger a budget abort.
	if b.usage.TotalTokens == 0 && b.usage.PromptTokens == 0 && b.usage.CompletionTokens == 0 {
		return nil
	}
	if b.cfg.MaxTokensBudget > 0 && b.usage.TotalTokens > b.cfg.MaxTokensBudget {
		b.exceeded = fmt.Sprintf("budget exceeded: %d tokens > max_tokens_budget %d (stopped after %d turn(s))",
			b.usage.TotalTokens, b.cfg.MaxTokensBudget, b.turns)
		return errBudgetExceeded
	}
	if b.cfg.MaxCost > 0 && b.costUSD > b.cfg.MaxCost {
		b.exceeded = fmt.Sprintf("budget exceeded: $%.6f > max_cost $%.6f (stopped after %d turn(s))",
			b.costUSD, b.cfg.MaxCost, b.turns)
		return errBudgetExceeded
	}
	return nil
}

func (b *budgetTracker) exceededReason() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.exceeded
}

func (b *budgetTracker) snapshot() (turns int, usage tn.Usage, costUSD float64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.turns, b.usage, b.costUSD
}

func (b *budgetTracker) cost() float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.costUSD
}

func computeCostUSD(promptTokens, completionTokens int, per1MIn, per1MOut float64) float64 {
	if promptTokens == 0 && completionTokens == 0 {
		return 0
	}
	return (float64(promptTokens)*per1MIn + float64(completionTokens)*per1MOut) / 1_000_000.0
}
