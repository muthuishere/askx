package askx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Exit codes (spec section 12). 0 to 6 are as they have always been.
const (
	ExitOK         = 0 // ok; for decide, yes
	ExitError      = 1 // model, endpoint or tool failure
	ExitUsage      = 2 // bad flags or no input
	ExitConfig     = 3 // config or profile problem
	ExitIncomplete = 4 // a limit stopped the run (budget, turns, depth)
	ExitIO         = 5 // reading input or writing output failed
	ExitDenied     = 6 // policy denied a tool call; the run was stopped
	ExitPending    = 7 // needs approval; resume with askx session approve or decline
	ExitNo         = 8 // decide: no
	ExitUnsure     = 9 // decide: unsure
)

// Result statuses (spec section 16.8).
const (
	StatusOK         = "ok"
	StatusError      = "error"
	StatusIncomplete = "incomplete"
	StatusDenied     = "denied"
	StatusPending    = "pending"
)

// Sentinel errors a library call wraps, so errors.Is tells the cases apart.
var (
	ErrConfig     = errors.New("askx: configuration error")
	ErrIncomplete = errors.New("askx: stopped by a limit before an answer")
	ErrDenied     = errors.New("askx: policy denied a tool call")
	ErrPending    = errors.New("askx: waiting for approval")
	ErrIO         = errors.New("askx: I/O error")
	ErrUsage      = errors.New("askx: invalid request")
)

// Usage is the token count of a call (spec section 16.7). In counts the cached part, Cached is
// the cache-read part of it and Total is In plus Out. Estimated is true when the provider
// reported nothing and the count comes from the text.
type Usage struct {
	In        int64 `json:"in"`
	Out       int64 `json:"out"`
	Cached    int64 `json:"cached"`
	Total     int64 `json:"total"`
	Estimated bool  `json:"estimated"`
}

// ToolCall is one tool call as the result and the audit record show it: never its output.
type ToolCall struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Decision string `json:"decision"` // allow | deny | ask
	Reason   string `json:"reason,omitempty"`
	Path     string `json:"path,omitempty"`
	Command  string `json:"command,omitempty"` // bash only, obvious secrets redacted
	Error    string `json:"error,omitempty"`
}

// ToolEvent is the older name of ToolCall, kept for the code that records them.
type ToolEvent = ToolCall

// PendingRequest is what a stopped run waits for (spec section 16.9).
type PendingRequest struct {
	ID     string         `json:"id"`
	Kind   string         `json:"kind"`
	Prompt string         `json:"prompt"`
	Data   map[string]any `json:"data,omitempty"`
	// Partial says that Data leaves out a part of what would run: it is cut, or looks like a secret
	Partial bool `json:"partial,omitempty"`
}

// Result is the object of spec section 16.8. Every field is always present in JSON.
type Result struct {
	Status     string          `json:"status"`
	Answer     string          `json:"answer"`
	Data       any             `json:"data"`
	Files      []string        `json:"files"` // the files the run made or changed
	Type       string          `json:"type"`
	Agent      string          `json:"agent"`
	Profile    string          `json:"profile"`
	Model      string          `json:"model"`
	Session    string          `json:"session"`
	RunID      string          `json:"run_id"`
	CallID     string          `json:"call_id"`
	Turns      int             `json:"turns"`
	DurationMs int64           `json:"duration_ms"`
	Usage      Usage           `json:"usage"`
	USD        float64         `json:"usd"`
	USDSource  string          `json:"usd_source"`
	ToolCalls  []ToolCall      `json:"tool_calls"`
	Pending    *PendingRequest `json:"pending"`
	ExitCode   int             `json:"exit_code"`

	// FilesUnsure is the other files that changed in the working directory during the run. Another
	// run, an editor or a command that did not name them may have made them.
	FilesUnsure []string `json:"files_unsure"`

	Error string `json:"error,omitempty"`

	// Council is what each member of a council answered. Only a council has it.
	Council []CouncilAnswer `json:"council,omitempty"`

	// FallbackAttempts lists the profiles that failed before this one answered, for the audit
	// record. It is not part of the printed object.
	FallbackAttempts []FallbackAttempt `json:"-"`

	runs runsOn // what the profile that answered runs on, for the chat page

	handedOver bool // sec started this command again and that run gave the answer (sec.go)
}

// normalize makes the empty collections non-nil so they print as [] and not null.
func (r *Result) normalize() {
	if r.Files == nil {
		r.Files = []string{}
	}
	if r.FilesUnsure == nil {
		r.FilesUnsure = []string{}
	}
	if r.ToolCalls == nil {
		r.ToolCalls = []ToolCall{}
	}
	if r.USDSource == "" {
		r.USDSource = "none"
	}
}

// err returns the Go error for a result that did not succeed, wrapping the sentinel of its
// exit code. A decision answer (exit 8 or 9) is an answer, not an error.
func (r *Result) err() error {
	switch r.ExitCode {
	case ExitOK, ExitNo, ExitUnsure:
		return nil
	}
	var sentinel error
	switch r.ExitCode {
	case ExitUsage:
		sentinel = ErrUsage
	case ExitConfig:
		sentinel = ErrConfig
	case ExitIncomplete:
		sentinel = ErrIncomplete
	case ExitIO:
		sentinel = ErrIO
	case ExitDenied:
		sentinel = ErrDenied
	case ExitPending:
		sentinel = ErrPending
	}
	msg := r.Error
	if msg == "" {
		msg = r.Status
	}
	if sentinel == nil {
		return errors.New(msg)
	}
	return fmt.Errorf("%w: %s", sentinel, msg)
}

// statusFor maps an exit code to the status word of the result.
func statusFor(code int) string {
	switch code {
	case ExitOK, ExitNo, ExitUnsure:
		return StatusOK
	case ExitIncomplete:
		return StatusIncomplete
	case ExitDenied:
		return StatusDenied
	case ExitPending:
		return StatusPending
	}
	return StatusError
}

// StreamEvent is one line of --stream and what OnEvent receives (spec section 16.8).
// Type is text, tool_call, tool_result, denied, pending, done or error.
type StreamEvent struct {
	Type     string          `json:"type"`
	Delta    string          `json:"delta,omitempty"`     // text
	ID       string          `json:"id,omitempty"`        // tool_call, tool_result
	Name     string          `json:"name,omitempty"`      // tool_call, tool_result
	Via      string          `json:"via,omitempty"`       // tool_call, tool_result: mcp, skill and so on
	Args     map[string]any  `json:"args,omitempty"`      // tool_call
	OK       *bool           `json:"ok,omitempty"`        // tool_result
	Output   string          `json:"output,omitempty"`    // tool_result
	Tool     string          `json:"tool,omitempty"`      // denied
	Reason   string          `json:"reason,omitempty"`    // denied
	Request  *PendingRequest `json:"request,omitempty"`   // pending
	Result   *Result         `json:"result,omitempty"`    // done
	Error    string          `json:"error,omitempty"`     // error
	ExitCode *int            `json:"exit_code,omitempty"` // error
}

func emitStreamEvent(w io.Writer, ev StreamEvent) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	fmt.Fprintln(w, asciiJSON(b))
}

func redactToolArgs(name string, args map[string]any) map[string]any {
	if len(args) == 0 {
		return nil
	}
	if name != "bash" {
		return args
	}
	cp := make(map[string]any, len(args))
	for k, v := range args {
		if k == "command" {
			if s, ok := v.(string); ok {
				cp[k] = redactCommand(s)
				continue
			}
		}
		cp[k] = v
	}
	return cp
}
