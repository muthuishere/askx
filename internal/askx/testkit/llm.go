package testkit

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Wire names a provider wire format a mock LLM speaks.
type Wire string

const (
	// OpenAI is POST {base}/chat/completions.
	OpenAI Wire = "openai"
	// Anthropic is POST {base}/messages.
	Anthropic Wire = "anthropic"
)

// Wires lists every wire, for tests that must hold on both.
var Wires = []Wire{OpenAI, Anthropic}

// Call is one scripted tool call.
type Call struct {
	// ID is the provider's tool-call id. Empty: call_<request>_<index>.
	ID   string
	Name string
	// Args are sent as the call's JSON arguments. Nil: {}.
	Args map[string]any
}

// Usage is the token usage a turn reports. In counts every prompt token,
// cached ones included; the mock splits them the way each provider does
// (OpenAI prompt_tokens includes the cached part, Anthropic input_tokens
// excludes it and cache_read_input_tokens carries it).
type Usage struct{ In, Out, Cached int }

// DefaultUsage is what a turn reports when it does not say.
var DefaultUsage = Usage{In: 10, Out: 5}

// Turn is one scripted model reply.
type Turn struct {
	Text  string
	Calls []Call

	// Usage is reported with the reply. Nil: DefaultUsage.
	Usage *Usage
	// NoUsage reports no usage at all, like an unmetered endpoint.
	NoUsage bool
	// Cost is the USD cost the provider reports for the call, as usage.cost on the
	// OpenAI wire (the shape OpenRouter uses). Zero reports none; the Anthropic wire
	// has no such field and ignores it.
	Cost float64

	// Status, when non-zero, answers with that HTTP status and a
	// provider-shaped error body carrying Error (default "mock upstream failure").
	Status int
	Error  string

	// Delay is slept before the reply is written.
	Delay time.Duration
	// Header is added to the response (for example Retry-After).
	Header http.Header
}

// Request is one request the mock received.
type Request struct {
	// N is 1-based, in arrival order.
	N      int
	Path   string
	Header http.Header
	Body   map[string]any
}

// Model is the model the request asked for.
func (r Request) Model() string { s, _ := r.Body["model"].(string); return s }

// Stream reports whether the request asked for an SSE reply.
func (r Request) Stream() bool { b, _ := r.Body["stream"].(bool); return b }

// Messages is the request's message list.
func (r Request) Messages() []any { m, _ := r.Body["messages"].([]any); return m }

// ToolNames are the names of the tools the request offered, in order.
func (r Request) ToolNames() []string {
	var out []string
	tools, _ := r.Body["tools"].([]any)
	for _, x := range tools {
		m, _ := x.(map[string]any)
		if fn, ok := m["function"].(map[string]any); ok { // OpenAI
			m = fn
		}
		if n, ok := m["name"].(string); ok {
			out = append(out, n)
		}
	}
	return out
}

// System is the system prompt the request carried, whichever wire it came on.
func (r Request) System() string {
	if s, ok := r.Body["system"]; ok { // Anthropic
		return textOf(s)
	}
	for _, x := range r.Messages() { // OpenAI
		if m, _ := x.(map[string]any); m["role"] == "system" {
			return textOf(m["content"])
		}
	}
	return ""
}

// LastUserText is the text of the last user message that is not a tool result.
func (r Request) LastUserText() string {
	msgs := r.Messages()
	for i := len(msgs) - 1; i >= 0; i-- {
		m, _ := msgs[i].(map[string]any)
		if m["role"] != "user" {
			continue
		}
		if blocks, ok := m["content"].([]any); ok && hasToolResult(blocks) {
			continue
		}
		return textOf(m["content"])
	}
	return ""
}

// ToolResults are the tool results the model was shown after its last
// assistant message in this request.
func (r Request) ToolResults() []ToolResult { return ToolResults(r.Messages()) }

// ToolResult is one tool result in a transcript.
type ToolResult struct {
	ID      string
	Content string
	// IsError is known on the Anthropic wire only; OpenAI has no such flag.
	IsError bool
}

// ToolResults returns the tool results after the last assistant message of a
// transcript, in order, for either wire. It reads a provider request body's
// messages and a ToolNexus RunResult.Messages alike.
func ToolResults(messages []any) []ToolResult {
	start := 0
	for i := len(messages) - 1; i >= 0; i-- {
		if m, ok := messages[i].(map[string]any); ok && m["role"] == "assistant" {
			start = i + 1
			break
		}
	}
	var out []ToolResult
	for _, x := range messages[start:] {
		m, _ := x.(map[string]any)
		switch m["role"] {
		case "tool": // OpenAI
			id, _ := m["tool_call_id"].(string)
			out = append(out, ToolResult{ID: id, Content: textOf(m["content"])})
		case "user": // Anthropic
			blocks, _ := m["content"].([]any)
			for _, b := range blocks {
				bb, _ := b.(map[string]any)
				if bb["type"] != "tool_result" {
					continue
				}
				id, _ := bb["tool_use_id"].(string)
				isErr, _ := bb["is_error"].(bool)
				out = append(out, ToolResult{ID: id, Content: textOf(bb["content"]), IsError: isErr})
			}
		}
	}
	return out
}

func hasToolResult(blocks []any) bool {
	for _, b := range blocks {
		if bb, _ := b.(map[string]any); bb["type"] == "tool_result" {
			return true
		}
	}
	return false
}

// textOf flattens a message content: a string, or a list of text blocks.
func textOf(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var sb strings.Builder
		for _, b := range x {
			if bb, ok := b.(map[string]any); ok {
				if s, ok := bb["text"].(string); ok {
					sb.WriteString(s)
				}
			}
		}
		return sb.String()
	}
	return ""
}

// LLM is a local HTTP server that speaks one provider wire format and replays
// a script of turns. Every request is kept for assertions.
type LLM struct {
	wire  Wire
	srv   *httptest.Server
	reply func(Request) Turn

	mu   sync.Mutex
	reqs []Request
}

// NewLLM starts a mock LLM that answers request n with turns[n-1]. When the
// script runs out the last turn repeats, so a test asserts Hits() to catch a
// loop that asks more often than it should.
func NewLLM(t testing.TB, wire Wire, turns ...Turn) *LLM {
	t.Helper()
	if len(turns) == 0 {
		t.Fatal("testkit: NewLLM needs at least one turn")
	}
	return NewLLMFunc(t, wire, func(r Request) Turn {
		i := r.N - 1
		if i >= len(turns) {
			i = len(turns) - 1
		}
		return turns[i]
	})
}

// NewLLMFunc starts a mock LLM whose reply is computed from the request, for
// scripts that depend on what the client sent.
func NewLLMFunc(t testing.TB, wire Wire, reply func(Request) Turn) *LLM {
	t.Helper()
	if wire != OpenAI && wire != Anthropic {
		t.Fatalf("testkit: unknown wire %q", wire)
	}
	l := &LLM{wire: wire, reply: reply}
	l.srv = httptest.NewServer(l)
	t.Cleanup(l.srv.Close)
	return l
}

// URL is the base URL to hand to a client. It ends in /v1.
func (l *LLM) URL() string { return l.srv.URL + "/v1" }

// Wire is the wire format this mock speaks.
func (l *LLM) Wire() Wire { return l.wire }

// Hits is how many requests the mock has answered.
func (l *LLM) Hits() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.reqs)
}

// Requests returns every request received so far, in order.
func (l *LLM) Requests() []Request {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Request(nil), l.reqs...)
}

// Last returns the most recent request. It fails the caller's test through a
// panic-free zero value when none arrived: check Hits first.
func (l *LLM) Last() Request {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.reqs) == 0 {
		return Request{}
	}
	return l.reqs[len(l.reqs)-1]
}

func (l *LLM) routeOK(path string) bool {
	if l.wire == OpenAI {
		return strings.HasSuffix(path, "/chat/completions")
	}
	return path == "/v1/messages" || path == "/messages"
}

// ServeHTTP implements http.Handler.
func (l *LLM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && l.wire == OpenAI && strings.HasSuffix(r.URL.Path, "/models") {
		// what a local server answers when asked which models it has
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"mock-small"}]}`)
		return
	}
	if !l.routeOK(r.URL.Path) {
		http.NotFound(w, r)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)

	l.mu.Lock()
	req := Request{N: len(l.reqs) + 1, Path: r.URL.Path, Header: r.Header.Clone(), Body: body}
	l.reqs = append(l.reqs, req)
	l.mu.Unlock()

	turn := l.reply(req)
	if turn.Delay > 0 {
		time.Sleep(turn.Delay)
	}
	for k, v := range turn.Header {
		w.Header()[k] = v
	}
	if turn.Status != 0 {
		l.writeError(w, turn)
		return
	}
	model := req.Model()
	if model == "" {
		model = "mock-model"
	}
	switch {
	case l.wire == OpenAI && req.Stream():
		l.streamOpenAI(w, req, turn, model)
	case l.wire == OpenAI:
		l.jsonOpenAI(w, req, turn, model)
	case req.Stream():
		l.streamAnthropic(w, req, turn, model)
	default:
		l.jsonAnthropic(w, req, turn, model)
	}
}

func (l *LLM) usageOf(turn Turn) (Usage, bool) {
	switch {
	case turn.NoUsage:
		return Usage{}, false
	case turn.Usage != nil:
		return *turn.Usage, true
	}
	return DefaultUsage, true
}

func callID(req Request, i int, c Call) string {
	if c.ID != "" {
		return c.ID
	}
	return fmt.Sprintf("call_%d_%d", req.N, i+1)
}

func argsJSON(c Call) string {
	if c.Args == nil {
		return "{}"
	}
	b, _ := json.Marshal(c.Args)
	return string(b)
}

func (l *LLM) writeError(w http.ResponseWriter, turn Turn) {
	msg := turn.Error
	if msg == "" {
		msg = "mock upstream failure"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(turn.Status)
	if l.wire == Anthropic {
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]any{"type": "api_error", "message": msg}})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": msg, "type": "mock_error"}})
}

// ---- OpenAI ----

func openAIUsage(u Usage) map[string]any {
	m := map[string]any{"prompt_tokens": u.In, "completion_tokens": u.Out, "total_tokens": u.In + u.Out}
	if u.Cached > 0 {
		m["prompt_tokens_details"] = map[string]any{"cached_tokens": u.Cached}
	}
	return m
}

// openAIUsageOf is the usage object of a turn on the OpenAI wire, or nil when it reports none.
func (l *LLM) openAIUsageOf(turn Turn) map[string]any {
	var usage map[string]any
	if u, ok := l.usageOf(turn); ok {
		usage = openAIUsage(u)
	}
	if turn.Cost > 0 {
		if usage == nil {
			usage = map[string]any{}
		}
		usage["cost"] = turn.Cost
	}
	return usage
}

func (l *LLM) jsonOpenAI(w http.ResponseWriter, req Request, turn Turn, model string) {
	msg := map[string]any{"role": "assistant", "content": turn.Text}
	finish := "stop"
	if len(turn.Calls) > 0 {
		finish = "tool_calls"
		calls := make([]any, len(turn.Calls))
		for i, c := range turn.Calls {
			calls[i] = map[string]any{"id": callID(req, i, c), "type": "function",
				"function": map[string]any{"name": c.Name, "arguments": argsJSON(c)}}
		}
		msg["tool_calls"] = calls
		if turn.Text == "" {
			msg["content"] = nil
		}
	}
	out := map[string]any{
		"id": "chatcmpl-mock", "object": "chat.completion", "model": model,
		"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": finish}},
	}
	if usage := l.openAIUsageOf(turn); usage != nil {
		out["usage"] = usage
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (l *LLM) streamOpenAI(w http.ResponseWriter, req Request, turn Turn, model string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	fl, _ := w.(http.Flusher)
	chunk := func(delta map[string]any, finish any, usage map[string]any) {
		c := map[string]any{"id": "chatcmpl-mock", "object": "chat.completion.chunk", "model": model,
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}}
		if usage != nil {
			c["usage"] = usage
		}
		raw, _ := json.Marshal(c)
		fmt.Fprintf(w, "data: %s\n\n", raw)
		if fl != nil {
			fl.Flush()
		}
	}
	for _, part := range halves(turn.Text) {
		chunk(map[string]any{"role": "assistant", "content": part}, nil, nil)
	}
	for i, c := range turn.Calls {
		args := argsJSON(c)
		mid := middle(args)
		chunk(map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{
			"index": i, "id": callID(req, i, c), "type": "function",
			"function": map[string]any{"name": c.Name, "arguments": args[:mid]}}}}, nil, nil)
		if mid < len(args) {
			chunk(map[string]any{"tool_calls": []any{map[string]any{
				"index": i, "function": map[string]any{"arguments": args[mid:]}}}}, nil, nil)
		}
	}
	finish := "stop"
	if len(turn.Calls) > 0 {
		finish = "tool_calls"
	}
	chunk(map[string]any{}, finish, l.openAIUsageOf(turn))
	fmt.Fprint(w, "data: [DONE]\n\n")
	if fl != nil {
		fl.Flush()
	}
}

// ---- Anthropic ----

func anthropicUsage(u Usage, withInput bool) map[string]any {
	m := map[string]any{"output_tokens": u.Out}
	if withInput {
		m["input_tokens"] = u.In - u.Cached
		if u.Cached > 0 {
			m["cache_read_input_tokens"] = u.Cached
		}
	}
	return m
}

func (l *LLM) jsonAnthropic(w http.ResponseWriter, req Request, turn Turn, model string) {
	content := []any{}
	if turn.Text != "" {
		content = append(content, map[string]any{"type": "text", "text": turn.Text})
	}
	stop := "end_turn"
	for i, c := range turn.Calls {
		stop = "tool_use"
		in := c.Args
		if in == nil {
			in = map[string]any{}
		}
		content = append(content, map[string]any{"type": "tool_use", "id": callID(req, i, c), "name": c.Name, "input": in})
	}
	out := map[string]any{
		"id": "msg_mock", "type": "message", "role": "assistant", "model": model,
		"content": content, "stop_reason": stop, "stop_sequence": nil,
	}
	if u, ok := l.usageOf(turn); ok {
		out["usage"] = anthropicUsage(u, true)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (l *LLM) streamAnthropic(w http.ResponseWriter, req Request, turn Turn, model string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	fl, _ := w.(http.Flusher)
	event := func(name string, data map[string]any) {
		raw, _ := json.Marshal(data)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, raw)
		if fl != nil {
			fl.Flush()
		}
	}
	u, hasUsage := l.usageOf(turn)
	msg := map[string]any{"id": "msg_mock", "type": "message", "role": "assistant", "model": model,
		"content": []any{}, "stop_reason": nil}
	if hasUsage {
		start := anthropicUsage(u, true)
		start["output_tokens"] = 0
		msg["usage"] = start
	}
	event("message_start", map[string]any{"type": "message_start", "message": msg})

	idx := 0
	if turn.Text != "" {
		event("content_block_start", map[string]any{"type": "content_block_start", "index": idx,
			"content_block": map[string]any{"type": "text", "text": ""}})
		for _, part := range halves(turn.Text) {
			event("content_block_delta", map[string]any{"type": "content_block_delta", "index": idx,
				"delta": map[string]any{"type": "text_delta", "text": part}})
		}
		event("content_block_stop", map[string]any{"type": "content_block_stop", "index": idx})
		idx++
	}
	stop := "end_turn"
	for i, c := range turn.Calls {
		stop = "tool_use"
		event("content_block_start", map[string]any{"type": "content_block_start", "index": idx,
			"content_block": map[string]any{"type": "tool_use", "id": callID(req, i, c), "name": c.Name, "input": map[string]any{}}})
		args := argsJSON(c)
		mid := middle(args)
		for _, part := range []string{args[:mid], args[mid:]} {
			if part == "" {
				continue
			}
			event("content_block_delta", map[string]any{"type": "content_block_delta", "index": idx,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": part}})
		}
		event("content_block_stop", map[string]any{"type": "content_block_stop", "index": idx})
		idx++
	}
	delta := map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stop, "stop_sequence": nil}}
	if hasUsage {
		delta["usage"] = anthropicUsage(u, false)
	}
	event("message_delta", delta)
	event("message_stop", map[string]any{"type": "message_stop"})
}

// halves splits s into at most two non-empty pieces, on a rune boundary, so a
// streaming client has to assemble a reply from more than one delta.
func halves(s string) []string {
	r := []rune(s)
	switch len(r) {
	case 0:
		return nil
	case 1:
		return []string{s}
	}
	mid := len(r) / 2
	return []string{string(r[:mid]), string(r[mid:])}
}

// middle is where a text is cut in two for streaming, never inside a character.
func middle(s string) int {
	i := len(s) / 2
	for i > 0 && i < len(s) && s[i]&0xC0 == 0x80 {
		i--
	}
	return i
}
