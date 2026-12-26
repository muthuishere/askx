package askx

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Approval is one answer to an approval request, as the audit record keeps it.
type Approval struct {
	ID     string `json:"id"`
	Answer string `json:"answer"` // approved | declined | expired
	By     string `json:"by"`     // terminal | callback | session
}

// Record is one audit line (spec section 16.10): one per call, always written. Keys and base64
// payloads never reach it; Prompt and Answer only when audit.content is on.
type Record struct {
	TS         string     `json:"ts"`
	RunID      string     `json:"run_id"`
	CallID     string     `json:"call_id"`
	ParentID   string     `json:"parent_id"`
	Depth      int        `json:"depth"`
	Session    string     `json:"session"`
	Agent      string     `json:"agent"`
	Profile    string     `json:"profile"`
	Provider   string     `json:"provider"`
	Model      string     `json:"model"`
	Type       string     `json:"type"`
	Tools      string     `json:"tools"`
	Approve    string     `json:"approve"`
	DurationMs int64      `json:"duration_ms"`
	Status     string     `json:"status"`
	Exit       int        `json:"exit"`
	Turns      int        `json:"turns"`
	Usage      Usage      `json:"usage"`
	USD        float64    `json:"usd"`
	USDSource  string     `json:"usd_source"`
	ToolCalls  []ToolCall `json:"tool_calls"`
	Approvals  []Approval `json:"approvals"`
	Files      []string   `json:"files"`
	Error      string     `json:"error"`
	Warnings   []string   `json:"warnings,omitempty"` // price hook failures, a missing media cost
	Prompt     string     `json:"prompt,omitempty"`   // only with audit.content
	Answer     string     `json:"answer,omitempty"`   // only with audit.content

	FallbackAttempts []FallbackAttempt `json:"fallback_attempts,omitempty"`
	FilesUnsure      []string          `json:"files_unsure,omitempty"`
}

func auditDir(h string) string { return filepath.Join(h, "audit") }

// writeAudit appends one record to today's file and drops files older than audit.keep_days.
func writeAudit(h string, keepDays int, r Record) error {
	d := auditDir(h)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	if keepDays > 0 {
		prune(d, keepDays)
	}
	if r.ToolCalls == nil {
		r.ToolCalls = []ToolCall{}
	}
	if r.Approvals == nil {
		r.Approvals = []Approval{}
	}
	if r.Files == nil {
		r.Files = []string{}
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
