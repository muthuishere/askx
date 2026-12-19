package askx

import (
	"context"

	tn "github.com/muthuishere/toolnexus/golang"
)

// runClientStream consumes a ToolNexus stream (stateless or stateful by session) and forwards
// incremental text, tool_call and tool_result events to onEvent. The terminal done or error
// event is not sent here: the caller finishes the schema check, the -o file and the audit record
// first, so the last event carries the final result.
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
				onEvent(StreamEvent{Type: "text", Delta: ev.Delta})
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
					Type:   "tool_result",
					ID:     ev.ID,
					Name:   ev.Name,
					Via:    ev.Via,
					OK:     &ok,
					Output: ev.Output,
				})
			}
		case "pending":
			// the request is sent before anyone is asked; what leaves the process is the redacted view
			if ev.Request != nil && onEvent != nil {
				onEvent(StreamEvent{Type: "pending", Request: requestView(*ev.Request)})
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
