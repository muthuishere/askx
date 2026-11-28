package askx

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"

	tn "github.com/muthuishere/toolnexus/golang"
)

// StreamEvent is one typed event emitted during a streaming askx run
// (--stream-json on the CLI, or Request.OnEvent / AskStream in Go).
//
// Type is one of:
//   - "text"        : incremental assistant text in Delta
//   - "tool_call"   : tool invocation (ID, Name, Args, optional Via)
//   - "tool_result" : tool outcome (ID, Name, OK, Output, optional IsError, Via)
//   - "denied"      : permission policy refusal (Tool, Reason)
//   - "done"        : terminal success event (Status, ExitCode, Answer/Data/Files, metadata)
//   - "error"       : terminal failure event (Status, ExitCode, Error, optional Denied/Files)
type StreamEvent struct {
	Type       string         `json:"type"`
	Delta      string         `json:"delta,omitempty"`
	ID         string         `json:"id,omitempty"`
	Name       string         `json:"name,omitempty"`
	Via        string         `json:"via,omitempty"`
	Args       map[string]any `json:"args,omitempty"`
	OK         *bool          `json:"ok,omitempty"`
	Output     string         `json:"output,omitempty"`
	IsError    bool           `json:"is_error,omitempty"`
	Tool       string         `json:"tool,omitempty"`
	Reason     string         `json:"reason,omitempty"`
	Status     string         `json:"status,omitempty"`
	Answer     string         `json:"answer,omitempty"`
	Data       any            `json:"data,omitempty"`
	Files      []string       `json:"files,omitempty"`
	Error      string         `json:"error,omitempty"`
	Denied     []Denial       `json:"denied,omitempty"`
	Session    string         `json:"session,omitempty"`
	Profile    string         `json:"profile,omitempty"`
	Model      string         `json:"model,omitempty"`
	Turns      int            `json:"turns,omitempty"`
	DurationMs *int64         `json:"duration_ms,omitempty"`
	Usage      any            `json:"usage,omitempty"`
	ToolCalls  []ToolEvent    `json:"tool_calls,omitempty"`
	ExitCode   *int           `json:"exit_code,omitempty"`
}

func emitStreamJSON(w io.Writer, mu *sync.Mutex, ev StreamEvent) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	if mu != nil {
		mu.Lock()
		defer mu.Unlock()
	}
	fmt.Fprintln(w, string(b))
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

// runClientStream consumes a ToolNexus stream (stateless or stateful by session)
// and forwards incremental text, tool_call, and tool_result events to onEvent.
// Terminal done/error events are NOT emitted here so the caller can perform
// policy, schema, file-output, and audit finalization first.
func runClientStream(ctx context.Context, client *tn.Client, prompt string, tk *tn.Toolkit, session string, onEvent func(StreamEvent)) (tn.RunResult, error) {
	var (
		ch  <-chan tn.StreamEvent
		err error
	)
	if session != "" {
		ch, err = client.StreamWithID(ctx, prompt, tk, session)
	} else {
		ch, err = client.Stream(ctx, prompt, tk)
	}
	if err != nil {
		return tn.RunResult{}, err
	}

	var (
		finalRes tn.RunResult
		finalErr error
		gotDone  bool
	)
	for ev := range ch {
		switch ev.Type {
		case "text":
			if ev.Delta != "" && onEvent != nil {
				onEvent(StreamEvent{
					Type:  "text",
					Delta: ev.Delta,
				})
			}
		case "tool_call":
			if onEvent != nil {
				onEvent(StreamEvent{
					Type: "tool_call",
					ID:   ev.ID,
					Name: ev.Name,
					Via:  ev.Via,
					Args: redactToolArgs(ev.Name, ev.Args),
				})
			}
		case "tool_result":
			if onEvent != nil {
				ok := !ev.IsError
				onEvent(StreamEvent{
					Type:    "tool_result",
					ID:      ev.ID,
					Name:    ev.Name,
					Via:     ev.Via,
					OK:      &ok,
					Output:  ev.Output,
					IsError: ev.IsError,
				})
			}
		case "done":
			gotDone = true
			if ev.Result != nil {
				finalRes = *ev.Result
			}
			if ev.Usage != nil && finalRes.Usage == (tn.Usage{}) {
				finalRes.Usage = *ev.Usage
			}
		case "error":
			finalErr = ev.Err
		}
	}
	if finalErr != nil {
		return finalRes, finalErr
	}
	if !gotDone && ctx.Err() != nil {
		return finalRes, ctx.Err()
	}
	return finalRes, nil
}
