package askx

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// runMetrics tracks completed LLM turns and token usage via ToolNexus OnMetric
// callbacks so aborted runs (policy denial, endpoint error) preserve partial
// accounting even when RunResult is zeroed on error.
type runMetrics struct {
	mu             sync.Mutex
	turns          int
	usage          tn.Usage
	runTotalTokens int
}

func (m *runMetrics) onMetric(ev tn.MetricEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch ev.Event {
	case "llm":
		if ev.Status == "ok" {
			m.turns++
			m.usage.PromptTokens += ev.PromptTokens
			m.usage.CompletionTokens += ev.CompletionTokens
			m.usage.TotalTokens += ev.PromptTokens + ev.CompletionTokens
		}
	case "run":
		if ev.TotalTokens > m.runTotalTokens {
			m.runTotalTokens = ev.TotalTokens
		}
	}
}

func (m *runMetrics) resolve(res tn.RunResult) (int, tn.Usage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	turns := res.Turns
	if turns == 0 {
		turns = m.turns
	}
	usage := res.Usage
	if usage == (tn.Usage{}) && (m.usage != (tn.Usage{}) || m.runTotalTokens > 0) {
		usage = m.usage
		if m.runTotalTokens > usage.TotalTokens {
			usage.TotalTokens = m.runTotalTokens
		}
	}
	return turns, usage
}

func (m *runMetrics) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.turns = 0
	m.usage = tn.Usage{}
	m.runTotalTokens = 0
}

// ToolEvent is one tool call as the auditor sees it: never the content.
type ToolEvent struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Decision string `json:"decision"` // allow | deny
	Reason   string `json:"reason,omitempty"`
	Path     string `json:"path,omitempty"`
	Command  string `json:"command,omitempty"` // bash only, obvious secrets redacted
	Error    string `json:"error,omitempty"`
}

// Record is one audit line (JSONL), one per askx request.
type Record struct {
	TS               string            `json:"ts"`
	RequestID        string            `json:"request_id"`
	SessionID        string            `json:"session_id,omitempty"`
	Profile          string            `json:"profile"`
	Role             string            `json:"role,omitempty"`
	Model            string            `json:"model"`
	Endpoint         string            `json:"endpoint"` // scheme://host only
	Tools            bool              `json:"tools_enabled"`
	DurationMs       int64             `json:"duration_ms"`
	Status           string            `json:"status"`
	Exit             int               `json:"exit"`
	Reason           string            `json:"reason,omitempty"`
	Turns            int               `json:"turns,omitempty"`
	Usage            any               `json:"usage,omitempty"`
	CostUSD          float64           `json:"cost_usd,omitempty"`
	ToolCalls        []ToolEvent       `json:"tool_calls,omitempty"`
	Files            []string          `json:"files,omitempty"`
	FallbackAttempts []FallbackAttempt `json:"fallback_attempts,omitempty"`
	Error            string            `json:"error,omitempty"`
	Prompt           string            `json:"prompt,omitempty"` // only with audit.log_content
	Answer           string            `json:"answer,omitempty"` // only with audit.log_content
}

func auditDir(h string) string { return filepath.Join(h, "audit") }

func writeAudit(h string, a *Audit, r Record) error {
	if a != nil && a.Disabled {
		return nil
	}
	d := auditDir(h)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	if a != nil && a.RetentionDays > 0 {
		prune(d, a.RetentionDays)
	}
	f, err := os.OpenFile(filepath.Join(d, time.Now().UTC().Format("2006-01-02")+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, _ := json.Marshal(r)
	_, err = f.Write(append(b, '\n'))
	return err
}

func prune(d string, days int) {
	cut := time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02")
	ents, _ := os.ReadDir(d)
	for _, e := range ents {
		n := strings.TrimSuffix(e.Name(), ".jsonl")
		if n != e.Name() && n < cut {
			os.Remove(filepath.Join(d, e.Name()))
		}
	}
}

func readAudit(h string) ([]Record, error) {
	files, _ := filepath.Glob(filepath.Join(auditDir(h), "*.jsonl"))
	var out []Record
	for _, p := range files { // Glob is sorted, date-named
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<26)
		for sc.Scan() {
			var r Record
			if json.Unmarshal(sc.Bytes(), &r) == nil {
				out = append(out, r)
			}
		}
		f.Close()
	}
	return out, nil
}
