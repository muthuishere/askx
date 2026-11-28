package askx

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type sseTurn struct {
	deltas    []string
	toolCalls []sseToolCall
	status    int
}

type sseToolCall struct {
	ID   string
	Name string
	Args string
}

type mockSSEServer struct {
	mu    sync.Mutex
	turns []sseTurn
	reqs  []map[string]any
}

func (m *mockSSEServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
		http.NotFound(w, r)
		return
	}
	var body map[string]any
	b, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(b, &body)

	m.mu.Lock()
	m.reqs = append(m.reqs, body)
	idx := len(m.reqs) - 1
	if idx >= len(m.turns) {
		idx = len(m.turns) - 1
	}
	turn := m.turns[idx]
	m.mu.Unlock()

	if turn.status != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(turn.status)
		fmt.Fprint(w, `{"error":{"message":"mock sse upstream failure"}}`)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher, _ := w.(http.Flusher)

	writeChunk := func(v any) {
		raw, _ := json.Marshal(v)
		fmt.Fprintf(w, "data: %s\n\n", raw)
		if flusher != nil {
			flusher.Flush()
		}
	}

	for _, d := range turn.deltas {
		writeChunk(map[string]any{
			"id":     fmt.Sprintf("chatcmpl-%d", idx+1),
			"object": "chat.completion.chunk",
			"model":  "mock-sse",
			"choices": []any{map[string]any{
				"index": 0,
				"delta": map[string]any{"role": "assistant", "content": d},
			}},
		})
	}
	for ti, tc := range turn.toolCalls {
		// Split tool call arguments across two chunks to test SSE assembly.
		mid := len(tc.Args) / 2
		part1, part2 := tc.Args[:mid], tc.Args[mid:]
		writeChunk(map[string]any{
			"id":     fmt.Sprintf("chatcmpl-%d", idx+1),
			"object": "chat.completion.chunk",
			"model":  "mock-sse",
			"choices": []any{map[string]any{
				"index": 0,
				"delta": map[string]any{
					"role": "assistant",
					"tool_calls": []any{map[string]any{
						"index": ti,
						"id":    tc.ID,
						"type":  "function",
						"function": map[string]any{
							"name":      tc.Name,
							"arguments": part1,
						},
					}},
				},
			}},
		})
		if part2 != "" {
			writeChunk(map[string]any{
				"id":     fmt.Sprintf("chatcmpl-%d", idx+1),
				"object": "chat.completion.chunk",
				"model":  "mock-sse",
				"choices": []any{map[string]any{
					"index": 0,
					"delta": map[string]any{
						"tool_calls": []any{map[string]any{
							"index": ti,
							"function": map[string]any{
								"arguments": part2,
							},
						}},
					},
				}},
			})
		}
	}

	finishReason := "stop"
	if len(turn.toolCalls) > 0 {
		finishReason = "tool_calls"
	}
	writeChunk(map[string]any{
		"id":     fmt.Sprintf("chatcmpl-%d", idx+1),
		"object": "chat.completion.chunk",
		"model":  "mock-sse",
		"choices": []any{map[string]any{
			"index":         0,
			"delta":         map[string]any{},
			"finish_reason": finishReason,
		}},
		"usage": map[string]any{
			"prompt_tokens":     12,
			"completion_tokens": 6,
			"total_tokens":      18,
		},
	})
	fmt.Fprint(w, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

type sseEnv struct {
	t    *testing.T
	home string
	work string
	sse  *mockSSEServer
	srv  *httptest.Server
}

func newSSEEnv(t *testing.T, turns ...sseTurn) *sseEnv {
	t.Helper()
	e := &sseEnv{
		t:    t,
		home: t.TempDir(),
		work: t.TempDir(),
		sse:  &mockSSEServer{turns: turns},
	}
	e.srv = httptest.NewServer(e.sse)
	t.Cleanup(e.srv.Close)

	old, _ := os.Getwd()
	if err := os.Chdir(e.work); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })

	var so, se bytes.Buffer
	code := Main([]string{"profile", "edit", "default", "--base-url", e.srv.URL + "/v1", "--model", "mock-sse"}, IO{
		Stdout: &so,
		Stderr: &se,
		Env: func(k string) string {
			if k == "ASKX_HOME" {
				return e.home
			}
			return ""
		},
	})
	if code != 0 {
		t.Fatalf("setup profile failed: code=%d stdout=%q stderr=%q", code, so.String(), se.String())
	}
	return e
}

func (e *sseEnv) envFn(k string) string {
	if k == "ASKX_HOME" {
		return e.home
	}
	return ""
}

// recordingWriter captures every individual Write call so tests can verify
// incremental streaming rather than buffered end-of-run output.
type recordingWriter struct {
	mu     sync.Mutex
	chunks []string
	buf    bytes.Buffer
}

func (w *recordingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.chunks = append(w.chunks, string(p))
	return w.buf.Write(p)
}

func TestStreamPlainTextDeltasAndAudit(t *testing.T) {
	e := newSSEEnv(t, sseTurn{deltas: []string{"Hello", ", ", "streaming", " world!"}})
	var so recordingWriter
	var se bytes.Buffer
	code := Main([]string{"--stream", "--no-tools", "say hello"}, IO{
		Stdout: &so,
		Stderr: &se,
		Env:    e.envFn,
	})
	if code != ExitOK {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, se.String())
	}
	if se.Len() != 0 {
		t.Fatalf("expected empty stderr, got %q", se.String())
	}
	got := so.buf.String()
	if got != "Hello, streaming world!\n" {
		t.Fatalf("unexpected stdout: %q", got)
	}
	if strings.Contains(got, "\x1b") {
		t.Fatalf("stdout must not contain ANSI escapes: %q", got)
	}
	// 4 delta writes + 1 trailing newline write
	if len(so.chunks) < 4 {
		t.Fatalf("expected incremental writes (>=4), got %d chunks: %#v", len(so.chunks), so.chunks)
	}
	// Verify SSE stream: true was requested
	if len(e.sse.reqs) != 1 || e.sse.reqs[0]["stream"] != true {
		t.Fatalf("expected stream=true in request, got %#v", e.sse.reqs)
	}
	// Audit log must be written cleanly
	recs, err := readAudit(e.home)
	if err != nil || len(recs) != 1 {
		t.Fatalf("expected 1 audit record, err=%v count=%d", err, len(recs))
	}
	if recs[0].Status != "ok" || recs[0].Exit != ExitOK {
		t.Fatalf("unexpected audit record: %+v", recs[0])
	}
}

func TestStreamJSONTextToolCallToolResultDone(t *testing.T) {
	e := newSSEEnv(t,
		sseTurn{
			toolCalls: []sseToolCall{{
				ID:   "call_read_1",
				Name: "read",
				Args: `{"path":"note.txt"}`,
			}},
		},
		sseTurn{
			deltas: []string{"The note ", "says ", "hello-stream."},
		},
	)
	if err := os.WriteFile(filepath.Join(e.work, "note.txt"), []byte("hello-stream\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var so, se bytes.Buffer
	code := Main([]string{"--stream-json", "read note.txt"}, IO{
		Stdout: &so,
		Stderr: &se,
		Env:    e.envFn,
	})
	if code != ExitOK {
		t.Fatalf("expected exit 0, got %d (stdout=%q stderr=%q)", code, so.String(), se.String())
	}

	lines := strings.Split(strings.TrimSpace(so.String()), "\n")
	if len(lines) < 5 {
		t.Fatalf("expected >=5 NDJSON lines (tool_call, tool_result, text..., done), got %d:\n%s", len(lines), so.String())
	}

	var events []StreamEvent
	for i, line := range lines {
		var ev StreamEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("line %d is not valid JSON: %v (%q)", i, err, line)
		}
		events = append(events, ev)
	}

	var sawToolCall, sawToolResult, sawDone bool
	var textCombined strings.Builder
	for _, ev := range events {
		switch ev.Type {
		case "tool_call":
			sawToolCall = true
			if ev.Name != "read" || ev.ID != "call_read_1" {
				t.Fatalf("unexpected tool_call event: %+v", ev)
			}
		case "tool_result":
			sawToolResult = true
			if ev.Name != "read" || ev.OK == nil || !*ev.OK || !strings.Contains(ev.Output, "hello-stream") {
				t.Fatalf("unexpected tool_result event: %+v", ev)
			}
		case "text":
			textCombined.WriteString(ev.Delta)
		case "done":
			sawDone = true
			if ev.Status != "ok" || ev.ExitCode == nil || *ev.ExitCode != ExitOK {
				t.Fatalf("unexpected done event: %+v", ev)
			}
			if ev.Answer != "The note says hello-stream." {
				t.Fatalf("unexpected done answer: %q", ev.Answer)
			}
			if ev.Turns < 2 || ev.Model != "mock-sse" || ev.Profile != "default" {
				t.Fatalf("missing metadata on done event: %+v", ev)
			}
		}
	}
	if !sawToolCall || !sawToolResult || !sawDone {
		t.Fatalf("missing expected events: tool_call=%v tool_result=%v done=%v\nstdout:\n%s", sawToolCall, sawToolResult, sawDone, so.String())
	}
	if textCombined.String() != "The note says hello-stream." {
		t.Fatalf("combined text deltas = %q", textCombined.String())
	}
	if events[len(events)-1].Type != "done" {
		t.Fatalf("last event must be done, got %q", events[len(events)-1].Type)
	}

	// Verify audit log written cleanly
	recs, err := readAudit(e.home)
	if err != nil || len(recs) != 1 || recs[0].Status != "ok" || len(recs[0].ToolCalls) != 1 {
		t.Fatalf("unexpected audit records: err=%v recs=%+v", err, recs)
	}
}

func TestStreamPolicyDenialStopsImmediately(t *testing.T) {
	t.Run("stream-json", func(t *testing.T) {
		e := newSSEEnv(t,
			sseTurn{
				toolCalls: []sseToolCall{{
					ID:   "call_bad_1",
					Name: "bash",
					Args: `{"command":"sudo rm -rf /"}`,
				}},
			},
			sseTurn{
				deltas: []string{"this turn must never run"},
			},
		)

		var so, se bytes.Buffer
		code := Main([]string{"--stream-json", "wipe everything"}, IO{
			Stdout: &so,
			Stderr: &se,
			Env:    e.envFn,
		})
		if code != ExitDenied {
			t.Fatalf("expected exit %d, got %d (stdout=%q stderr=%q)", ExitDenied, code, so.String(), se.String())
		}
		if len(e.sse.reqs) != 1 {
			t.Fatalf("expected run to abort immediately after 1 turn, got %d turns", len(e.sse.reqs))
		}

		lines := strings.Split(strings.TrimSpace(so.String()), "\n")
		var events []StreamEvent
		for i, line := range lines {
			var ev StreamEvent
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
				t.Fatalf("line %d invalid JSON: %v (%q)", i, err, line)
			}
			events = append(events, ev)
		}

		var sawDenied, sawError bool
		for _, ev := range events {
			switch ev.Type {
			case "denied":
				sawDenied = true
				if ev.Tool != "bash" || ev.Reason == "" {
					t.Fatalf("unexpected denied event: %+v", ev)
				}
			case "error":
				sawError = true
				if ev.ExitCode == nil || *ev.ExitCode != ExitDenied || len(ev.Denied) == 0 {
					t.Fatalf("unexpected error event: %+v", ev)
				}
			case "done":
				t.Fatalf("must not emit done on policy denial: %+v", ev)
			}
		}
		if !sawDenied || !sawError {
			t.Fatalf("expected both denied and error events, got:\n%s", so.String())
		}
		if events[len(events)-1].Type != "error" {
			t.Fatalf("last event must be error, got %q", events[len(events)-1].Type)
		}

		recs, err := readAudit(e.home)
		if err != nil || len(recs) != 1 || recs[0].Exit != ExitDenied {
			t.Fatalf("expected denied audit record, err=%v recs=%+v", err, recs)
		}
	})

	t.Run("stream-plain", func(t *testing.T) {
		e := newSSEEnv(t,
			sseTurn{
				toolCalls: []sseToolCall{{
					ID:   "call_bad_2",
					Name: "bash",
					Args: `{"command":"sudo rm -rf /"}`,
				}},
			},
		)

		var so, se bytes.Buffer
		code := Main([]string{"--stream", "wipe everything"}, IO{
			Stdout: &so,
			Stderr: &se,
			Env:    e.envFn,
		})
		if code != ExitDenied {
			t.Fatalf("expected exit %d, got %d", ExitDenied, code)
		}
		if !strings.Contains(se.String(), "policy denied") {
			t.Fatalf("expected policy denied on stderr, got %q", se.String())
		}
	})
}

func TestStreamCLIRefusesHonestly(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	old, _ := os.Getwd()
	_ = os.Chdir(work)
	t.Cleanup(func() { _ = os.Chdir(old) })

	envFn := func(k string) string {
		if k == "ASKX_HOME" {
			return home
		}
		return ""
	}
	var so, se bytes.Buffer
	code := Main([]string{"profile", "create", "mycli", "--style", "cli", "--command", "echo"}, IO{
		Stdout: &so, Stderr: &se, Env: envFn,
	})
	if code != 0 {
		t.Fatalf("create cli profile failed: %d %q %q", code, so.String(), se.String())
	}

	// --stream must refuse clearly on stderr with ExitConfig
	so.Reset()
	se.Reset()
	code = Main([]string{"-p", "mycli", "--stream", "hello"}, IO{Stdout: &so, Stderr: &se, Env: envFn})
	if code != ExitConfig {
		t.Fatalf("expected ExitConfig (%d), got %d (stdout=%q stderr=%q)", ExitConfig, code, so.String(), se.String())
	}
	if !strings.Contains(se.String(), "cannot stream") {
		t.Fatalf("expected honest refusal on stderr, got %q", se.String())
	}

	// --stream-json must refuse with a valid NDJSON error event and ExitConfig
	so.Reset()
	se.Reset()
	code = Main([]string{"-p", "mycli", "--stream-json", "hello"}, IO{Stdout: &so, Stderr: &se, Env: envFn})
	if code != ExitConfig {
		t.Fatalf("expected ExitConfig (%d), got %d", ExitConfig, code)
	}
	var ev StreamEvent
	if err := json.Unmarshal([]byte(strings.TrimSpace(so.String())), &ev); err != nil {
		t.Fatalf("expected valid NDJSON error event, got %q (%v)", so.String(), err)
	}
	if ev.Type != "error" || ev.ExitCode == nil || *ev.ExitCode != ExitConfig || !strings.Contains(ev.Error, "cannot stream") {
		t.Fatalf("unexpected refusal event: %+v", ev)
	}
}

func TestStreamFlagConflicts(t *testing.T) {
	home := t.TempDir()
	envFn := func(k string) string {
		if k == "ASKX_HOME" {
			return home
		}
		return ""
	}
	cases := [][]string{
		{"--stream", "--stream-json", "hi"},
		{"--stream", "--json", "hi"},
		{"--stream", "--full", "hi"},
		{"--stream-json", "--json", "hi"},
		{"--stream-json", "--text", "hi"},
	}
	for _, args := range cases {
		var so, se bytes.Buffer
		code := Main(args, IO{Stdout: &so, Stderr: &se, Env: envFn})
		if code != ExitUsage {
			t.Errorf("args %v: expected ExitUsage (%d), got %d (stdout=%q stderr=%q)", args, ExitUsage, code, so.String(), se.String())
		}
	}
}

func TestStreamErrorMidStream(t *testing.T) {
	e := newSSEEnv(t, sseTurn{status: http.StatusInternalServerError})

	var so, se bytes.Buffer
	code := Main([]string{"--stream-json", "--no-tools", "fail please"}, IO{
		Stdout: &so, Stderr: &se, Env: e.envFn,
	})
	if code != ExitError {
		t.Fatalf("expected ExitError, got %d", code)
	}
	var ev StreamEvent
	if err := json.Unmarshal([]byte(strings.TrimSpace(so.String())), &ev); err != nil {
		t.Fatalf("expected valid NDJSON error, got %q (%v)", so.String(), err)
	}
	if ev.Type != "error" || ev.ExitCode == nil || *ev.ExitCode != ExitError {
		t.Fatalf("unexpected error event: %+v", ev)
	}

	// Plain --stream error goes to stderr
	so.Reset()
	se.Reset()
	code = Main([]string{"--stream", "--no-tools", "fail please"}, IO{
		Stdout: &so, Stderr: &se, Env: e.envFn,
	})
	if code != ExitError || se.Len() == 0 {
		t.Fatalf("expected ExitError with stderr message, got code=%d stderr=%q", code, se.String())
	}
}

func TestStreamSessionContinuation(t *testing.T) {
	e := newSSEEnv(t,
		sseTurn{deltas: []string{"First ", "reply."}},
		sseTurn{deltas: []string{"Second ", "reply."}},
	)
	var so, se bytes.Buffer
	code := Main([]string{"--stream-json", "--no-tools", "--session", "s-stream-1", "turn 1"}, IO{
		Stdout: &so, Stderr: &se, Env: e.envFn,
	})
	if code != ExitOK {
		t.Fatalf("turn 1 failed: %d %q %q", code, so.String(), se.String())
	}

	so.Reset()
	se.Reset()
	code = Main([]string{"--stream-json", "--no-tools", "--session", "s-stream-1", "turn 2"}, IO{
		Stdout: &so, Stderr: &se, Env: e.envFn,
	})
	if code != ExitOK {
		t.Fatalf("turn 2 failed: %d %q %q", code, so.String(), se.String())
	}
	lines := strings.Split(strings.TrimSpace(so.String()), "\n")
	var last StreamEvent
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
		t.Fatal(err)
	}
	if last.Type != "done" || last.Session != "s-stream-1" || last.Answer != "Second reply." {
		t.Fatalf("unexpected done event: %+v", last)
	}
	if len(e.sse.reqs) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(e.sse.reqs))
	}
	msgs, _ := e.sse.reqs[1]["messages"].([]any)
	raw, _ := json.Marshal(msgs)
	if !strings.Contains(string(raw), "First reply.") {
		t.Fatalf("expected turn 2 request to carry session history, got %s", string(raw))
	}
}

func TestStreamBashSecretRedaction(t *testing.T) {
	e := newSSEEnv(t,
		sseTurn{
			toolCalls: []sseToolCall{{
				ID:   "call_bash_sec",
				Name: "bash",
				Args: `{"command":"echo API_KEY=sk-1234567890abcdef"}`,
			}},
		},
		sseTurn{
			deltas: []string{"ok"},
		},
	)
	var so, se bytes.Buffer
	code := Main([]string{"--stream-json", "run echo"}, IO{
		Stdout: &so, Stderr: &se, Env: e.envFn,
	})
	if code != ExitOK {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, se.String())
	}
	for _, line := range strings.Split(strings.TrimSpace(so.String()), "\n") {
		var ev StreamEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Type == "tool_call" && ev.Name == "bash" {
			cmd, _ := ev.Args["command"].(string)
			if strings.Contains(cmd, "sk-1234567890abcdef") {
				t.Fatalf("secret leaked in tool_call event: %q", cmd)
			}
			if !strings.Contains(cmd, "[redacted]") {
				t.Fatalf("expected [redacted] in bash tool_call command, got %q", cmd)
			}
		}
	}
}
