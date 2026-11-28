package askx

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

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
	Model            string            `json:"model"`
	Endpoint         string            `json:"endpoint"` // scheme://host only
	Tools            bool              `json:"tools_enabled"`
	DurationMs       int64             `json:"duration_ms"`
	Status           string            `json:"status"`
	Exit             int               `json:"exit"`
	Turns            int               `json:"turns,omitempty"`
	Usage            any               `json:"usage,omitempty"`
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
