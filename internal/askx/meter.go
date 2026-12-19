package askx

import (
	"errors"
	"fmt"
	"sync"

	tn "github.com/muthuishere/toolnexus/golang"
)

// errBudgetExceeded aborts the ToolNexus run from Hooks.AfterLLM once the token budget of the
// run is spent.
var errBudgetExceeded = errors.New("budget exceeded")

// meter counts the tokens of one call from the ToolNexus metric events, so a run that is
// stopped part way keeps what it already spent. It also enforces the token limit.
//
// The count follows spec section 16.7: In counts the cached part on both wires. ToolNexus
// leaves the cache out of PromptTokens under Anthropic, so it is added back there.
type meter struct {
	mu        sync.Mutex
	anthropic bool  // the wire leaves cache tokens out of PromptTokens
	limit     int64 // tokens; 0 means no limit
	turns     int
	in        int64
	out       int64
	cached    int64
	stopped   string // why the limit stopped the run, empty while it has not
}

func newMeter(style string, limit int64) *meter {
	return &meter{anthropic: style == "anthropic", limit: limit}
}

// setWire tells the meter which wire the next attempt speaks; a fallback chain may cross wires
// while the count carries on.
func (m *meter) setWire(style string) {
	m.mu.Lock()
	m.anthropic = style == "anthropic"
	m.mu.Unlock()
}

func (m *meter) onMetric(ev tn.MetricEvent) {
	if ev.Event != "llm" || ev.Status != "ok" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.turns++
	in := int64(ev.PromptTokens)
	if m.anthropic {
		in += int64(ev.CacheReadTokens + ev.CacheWriteTokens)
	}
	m.in += in
	m.out += int64(ev.CompletionTokens)
	m.cached += int64(ev.CacheReadTokens)
}

// afterLLM is the AfterLLM hook: it stops the run once the tokens used pass the limit.
func (m *meter) afterLLM() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.limit > 0 && m.in+m.out > m.limit {
		m.stopped = fmt.Sprintf("token budget %s used up: %d tokens spent over %d turn(s)",
			formatSize(m.limit), m.in+m.out, m.turns)
		return errBudgetExceeded
	}
	return nil
}

func (m *meter) stoppedReason() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stopped
}

// snapshot returns the turns and usage counted so far.
func (m *meter) snapshot() (int, Usage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.turns, Usage{In: m.in, Out: m.out, Cached: m.cached, Total: m.in + m.out}
}

// settle returns the turns and usage of a finished run. The metric events are what was spent,
// aborted turns included; the run result only fills in when no event arrived.
func (m *meter) settle(res tn.RunResult) (int, Usage) {
	turns, u := m.snapshot()
	if turns == 0 {
		turns = res.Turns
	}
	if u.Total == 0 && res.Usage != (tn.Usage{}) {
		in := int64(res.Usage.PromptTokens)
		if m.anthropic {
			in += int64(res.Usage.CacheReadTokens + res.Usage.CacheWriteTokens)
		}
		u = Usage{In: in, Out: int64(res.Usage.CompletionTokens), Cached: int64(res.Usage.CacheReadTokens)}
		u.Total = u.In + u.Out
	}
	return turns, u
}
