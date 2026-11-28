package askx

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// scriptedOpenAI serves per-turn responses or HTTP error status codes.
type scriptedStep struct {
	status int
	msg    map[string]any
	prompt int
	comp   int
}

type scriptedOpenAIServer struct {
	mu    sync.Mutex
	steps []scriptedStep
	reqs  []map[string]any
}

func (s *scriptedOpenAIServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
		http.NotFound(w, r)
		return
	}
	var body map[string]any
	b, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(b, &body)
	s.reqs = append(s.reqs, body)

	idx := len(s.reqs) - 1
	if idx >= len(s.steps) {
		idx = len(s.steps) - 1
	}
	step := s.steps[idx]
	if step.status != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(step.status)
		_, _ = w.Write([]byte(`{"error":{"message":"upstream failure from mock"}}`))
		return
	}
	finish := "stop"
	if _, ok := step.msg["tool_calls"]; ok {
		finish = "tool_calls"
	}
	p := step.prompt
	if p == 0 {
		p = 10
	}
	c := step.comp
	if c == 0 {
		c = 5
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id":      "chatcmpl-scripted",
		"object":  "chat.completion",
		"model":   "mock-small",
		"choices": []any{map[string]any{"index": 0, "message": step.msg, "finish_reason": finish}},
		"usage":   map[string]any{"prompt_tokens": p, "completion_tokens": c, "total_tokens": p + c},
	})
}

func newScriptedEnv(t *testing.T, steps ...scriptedStep) (*env, *scriptedOpenAIServer) {
	t.Helper()
	sc := &scriptedOpenAIServer{steps: steps}
	e := &env{t: t, home: t.TempDir(), work: t.TempDir()}
	e.srv = httptest.NewServer(sc)
	t.Cleanup(e.srv.Close)
	e.vars = map[string]string{"ASKX_HOME": e.home}
	old, _ := os.Getwd()
	_ = os.Chdir(e.work)
	t.Cleanup(func() { _ = os.Chdir(old) })
	if _, code := e.run("", "profile", "edit", "default", "--base-url", e.srv.URL+"/v1", "--model", "mock-small"); code != 0 {
		t.Fatalf("setup profile failed")
	}
	return e, sc
}

func usageTotalTokens(t *testing.T, u any) float64 {
	t.Helper()
	m, ok := u.(map[string]any)
	if !ok {
		t.Fatalf("usage is not an object: %#v", u)
	}
	v, ok := m["totalTokens"].(float64)
	if !ok {
		t.Fatalf("usage missing totalTokens: %#v", m)
	}
	return v
}

func TestAbortedRunPreservesPartialUsageOnPolicyDenial(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "escape.txt")
	e, _ := newScriptedEnv(t,
		scriptedStep{msg: toolCall("read", map[string]any{"path": "note.txt"}), prompt: 12, comp: 6},
		scriptedStep{msg: toolCall("write", map[string]any{"path": outside, "content": "nope"}), prompt: 20, comp: 8},
	)
	if err := os.WriteFile(filepath.Join(e.work, "note.txt"), []byte("hello-partial\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	m, code := e.run("", "--full", "read note.txt then write outside")
	if code != ExitDenied || m["status"] != "error" {
		t.Fatalf("expected ExitDenied, got code=%d body=%v", code, m)
	}
	turns, _ := m["turns"].(float64)
	if turns < 2 {
		t.Fatalf("--full turns = %v, want >= 2 (body=%v)", m["turns"], m)
	}
	if tot := usageTotalTokens(t, m["usage"]); tot <= 0 {
		t.Fatalf("--full usage.totalTokens = %v, want > 0 (body=%v)", tot, m)
	}
	tcs, _ := m["tool_calls"].([]any)
	if len(tcs) < 2 {
		t.Fatalf("--full tool_calls = %v, want both read allow and write deny", m["tool_calls"])
	}

	recs, err := readAudit(e.home)
	if err != nil || len(recs) == 0 {
		t.Fatalf("readAudit: err=%v len=%d", err, len(recs))
	}
	rec := recs[len(recs)-1]
	if rec.Exit != ExitDenied || rec.Turns < 2 {
		t.Fatalf("audit record turns/exit wrong: %+v", rec)
	}
	if tot := usageTotalTokens(t, rec.Usage); tot != 46 {
		t.Fatalf("audit usage.totalTokens = %v, want 46 (rec=%+v)", tot, rec)
	}
	if len(rec.ToolCalls) != 2 || rec.ToolCalls[0].Name != "read" || rec.ToolCalls[0].Decision != "allow" ||
		rec.ToolCalls[1].Name != "write" || rec.ToolCalls[1].Decision != "deny" {
		t.Fatalf("audit tool_calls unexpected: %+v", rec.ToolCalls)
	}
}

func TestAbortedRunPreservesPartialUsageOnTurn2HTTPError(t *testing.T) {
	e, _ := newScriptedEnv(t,
		scriptedStep{msg: toolCall("read", map[string]any{"path": "note.txt"}), prompt: 14, comp: 7},
		scriptedStep{status: http.StatusInternalServerError},
	)
	if err := os.WriteFile(filepath.Join(e.work, "note.txt"), []byte("hello-http500\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	m, code := e.run("", "--full", "read note.txt")
	if code != ExitError || m["status"] != "error" {
		t.Fatalf("expected ExitError, got code=%d body=%v", code, m)
	}
	turns, _ := m["turns"].(float64)
	if turns != 1 {
		t.Fatalf("--full turns = %v, want 1 (body=%v)", m["turns"], m)
	}
	if tot := usageTotalTokens(t, m["usage"]); tot != 21 {
		t.Fatalf("--full usage.totalTokens = %v, want 21 (body=%v)", tot, m)
	}
	tcs, _ := m["tool_calls"].([]any)
	if len(tcs) != 1 {
		t.Fatalf("--full tool_calls = %v, want 1", m["tool_calls"])
	}

	recs, err := readAudit(e.home)
	if err != nil || len(recs) == 0 {
		t.Fatalf("readAudit: err=%v len=%d", err, len(recs))
	}
	rec := recs[len(recs)-1]
	if rec.Exit != ExitError || rec.Turns != 1 {
		t.Fatalf("audit record turns/exit wrong: %+v", rec)
	}
	if tot := usageTotalTokens(t, rec.Usage); tot != 21 {
		t.Fatalf("audit usage.totalTokens = %v, want 21 (rec=%+v)", tot, rec)
	}
	if len(rec.ToolCalls) != 1 || rec.ToolCalls[0].Name != "read" || !rec.ToolCalls[0].OK {
		t.Fatalf("audit tool_calls unexpected: %+v", rec.ToolCalls)
	}
}

func TestMaxTurnsLimitPreservesAuditAndFullUsage(t *testing.T) {
	e, _ := newScriptedEnv(t,
		scriptedStep{msg: toolCall("glob", map[string]any{"pattern": "*"}), prompt: 11, comp: 4},
		scriptedStep{msg: toolCall("glob", map[string]any{"pattern": "*"}), prompt: 13, comp: 5},
	)
	m, code := e.run("", "--full", "--max-turns", "2", "loop")
	if code != ExitIncomplete || m["status"] != "error" {
		t.Fatalf("expected ExitIncomplete, got code=%d body=%v", code, m)
	}
	if turns, _ := m["turns"].(float64); turns != 2 {
		t.Fatalf("--full turns = %v, want 2", m["turns"])
	}
	if tot := usageTotalTokens(t, m["usage"]); tot != 33 {
		t.Fatalf("--full usage.totalTokens = %v, want 33", tot)
	}
	recs, err := readAudit(e.home)
	if err != nil || len(recs) == 0 {
		t.Fatalf("readAudit: err=%v len=%d", err, len(recs))
	}
	rec := recs[len(recs)-1]
	if rec.Exit != ExitIncomplete || rec.Turns != 2 || usageTotalTokens(t, rec.Usage) != 33 {
		t.Fatalf("audit record unexpected: %+v", rec)
	}
}

// mockAnthropicServer implements a scripted Anthropic /v1/messages endpoint.
type anthropicStep struct {
	status     int
	errType    string
	errMessage string
	content    []map[string]any
	stopReason string
	inTokens   int
	outTokens  int
}

type mockAnthropicServer struct {
	mu      sync.Mutex
	steps   []anthropicStep
	reqs    []map[string]any
	headers []http.Header
	paths   []string
}

func (m *mockAnthropicServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.paths = append(m.paths, r.URL.Path)
	m.headers = append(m.headers, r.Header.Clone())
	if r.URL.Path != "/v1/messages" && r.URL.Path != "/messages" {
		http.NotFound(w, r)
		return
	}
	var body map[string]any
	b, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(b, &body)
	m.reqs = append(m.reqs, body)

	idx := len(m.reqs) - 1
	if idx >= len(m.steps) {
		idx = len(m.steps) - 1
	}
	step := m.steps[idx]
	w.Header().Set("Content-Type", "application/json")
	if step.status != 0 {
		w.WriteHeader(step.status)
		et := step.errType
		if et == "" {
			et = "api_error"
		}
		em := step.errMessage
		if em == "" {
			em = "anthropic mock error"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"type": "error",
			"error": map[string]any{
				"type":    et,
				"message": em,
			},
		})
		return
	}
	sr := step.stopReason
	if sr == "" {
		sr = "end_turn"
	}
	inTok := step.inTokens
	if inTok == 0 {
		inTok = 15
	}
	outTok := step.outTokens
	if outTok == 0 {
		outTok = 7
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id":          "msg_mock_1",
		"type":        "message",
		"role":        "assistant",
		"model":       body["model"],
		"content":     step.content,
		"stop_reason": sr,
		"usage": map[string]any{
			"input_tokens":  inTok,
			"output_tokens": outTok,
		},
	})
}

func newAnthropicEnv(t *testing.T, token string, steps ...anthropicStep) (*env, *mockAnthropicServer) {
	t.Helper()
	anth := &mockAnthropicServer{steps: steps}
	e := &env{t: t, home: t.TempDir(), work: t.TempDir()}
	e.srv = httptest.NewServer(anth)
	t.Cleanup(e.srv.Close)
	e.vars = map[string]string{"ASKX_HOME": e.home}
	old, _ := os.Getwd()
	_ = os.Chdir(e.work)
	t.Cleanup(func() { _ = os.Chdir(old) })
	args := []string{"profile", "edit", "default",
		"--base-url", e.srv.URL,
		"--style", "anthropic",
		"--model", "claude-sonnet-4-20250514",
	}
	if token != "" {
		args = append(args, "--token", token)
	}
	if m, code := e.run("", args...); code != 0 {
		t.Fatalf("setup anthropic profile failed: code=%d %v", code, m)
	}
	return e, anth
}

func TestAnthropicStylePlainCompletionAndHeaders(t *testing.T) {
	e, anth := newAnthropicEnv(t, "sk-ant-test-key-123", anthropicStep{
		content:   []map[string]any{{"type": "text", "text": "Tokyo."}},
		inTokens:  18,
		outTokens: 4,
	})
	m, code := e.run("", "--full", "capital of Japan?")
	if code != ExitOK || m["status"] != "ok" || m["answer"] != "Tokyo." {
		t.Fatalf("got code=%d body=%v", code, m)
	}
	if len(anth.paths) != 1 || anth.paths[0] != "/v1/messages" {
		t.Fatalf("expected POST /v1/messages, got %v", anth.paths)
	}
	if got := anth.headers[0].Get("x-api-key"); got != "sk-ant-test-key-123" {
		t.Fatalf("x-api-key = %q, want sk-ant-test-key-123", got)
	}
	if got := anth.headers[0].Get("anthropic-version"); got == "" {
		t.Fatalf("anthropic-version header missing")
	}
	if anth.reqs[0]["model"] != "claude-sonnet-4-20250514" {
		t.Fatalf("model = %v", anth.reqs[0]["model"])
	}
	if tot := usageTotalTokens(t, m["usage"]); tot != 22 {
		t.Fatalf("usage.totalTokens = %v, want 22", tot)
	}
}

func TestAnthropicStyleMultiTurnToolUseRead(t *testing.T) {
	e, anth := newAnthropicEnv(t, "sk-ant-tool-key",
		anthropicStep{
			stopReason: "tool_use",
			content: []map[string]any{
				{
					"type":  "tool_use",
					"id":    "toolu_01",
					"name":  "read",
					"input": map[string]any{"path": "secret.txt"},
				},
			},
			inTokens:  25,
			outTokens: 10,
		},
		anthropicStep{
			stopReason: "end_turn",
			content:    []map[string]any{{"type": "text", "text": "File says: ANTHROPIC-OK"}},
			inTokens:   40,
			outTokens:  8,
		},
	)
	if err := os.WriteFile(filepath.Join(e.work, "secret.txt"), []byte("ANTHROPIC-OK\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	m, code := e.run("", "--full", "read secret.txt")
	if code != ExitOK || m["status"] != "ok" || m["answer"] != "File says: ANTHROPIC-OK" {
		t.Fatalf("got code=%d body=%v", code, m)
	}
	if len(anth.reqs) != 2 {
		t.Fatalf("expected 2 requests (tool_use + tool_result), got %d", len(anth.reqs))
	}
	// Verify second request carries a tool_result block containing the file contents.
	turn2Bytes, _ := json.Marshal(anth.reqs[1]["messages"])
	turn2Str := string(turn2Bytes)
	if !strings.Contains(turn2Str, `"type":"tool_result"`) || !strings.Contains(turn2Str, "toolu_01") || !strings.Contains(turn2Str, "ANTHROPIC-OK") {
		t.Fatalf("turn 2 messages missing tool_result with file content: %s", turn2Str)
	}
	if turns, _ := m["turns"].(float64); turns != 2 {
		t.Fatalf("turns = %v, want 2", m["turns"])
	}
	if tot := usageTotalTokens(t, m["usage"]); tot != 83 {
		t.Fatalf("usage.totalTokens = %v, want 83", tot)
	}
	recs, err := readAudit(e.home)
	if err != nil || len(recs) == 0 {
		t.Fatalf("readAudit: err=%v len=%d", err, len(recs))
	}
	rec := recs[len(recs)-1]
	if rec.Turns != 2 || len(rec.ToolCalls) != 1 || rec.ToolCalls[0].Name != "read" || !rec.ToolCalls[0].OK {
		t.Fatalf("audit record unexpected: %+v", rec)
	}
}

func TestAnthropicStyleErrorPropagation(t *testing.T) {
	t.Run("401 unauthorized", func(t *testing.T) {
		e, _ := newAnthropicEnv(t, "sk-ant-bad", anthropicStep{
			status:     http.StatusUnauthorized,
			errType:    "authentication_error",
			errMessage: "invalid x-api-key",
		})
		m, code := e.run("", "hi")
		if code != ExitError || m["status"] != "error" {
			t.Fatalf("expected ExitError for 401, got code=%d body=%v", code, m)
		}
		errMsg, _ := m["error"].(string)
		if !strings.Contains(errMsg, "401") && !strings.Contains(errMsg, "invalid x-api-key") {
			t.Fatalf("error message did not propagate 401 details: %q", errMsg)
		}
	})

	t.Run("500 internal error on turn 2 preserves partial usage", func(t *testing.T) {
		e, _ := newAnthropicEnv(t, "sk-ant-500",
			anthropicStep{
				stopReason: "tool_use",
				content: []map[string]any{
					{
						"type":  "tool_use",
						"id":    "toolu_02",
						"name":  "read",
						"input": map[string]any{"path": "a.txt"},
					},
				},
				inTokens:  30,
				outTokens: 9,
			},
			anthropicStep{
				status:     http.StatusInternalServerError,
				errType:    "api_error",
				errMessage: "overloaded backend",
			},
		)
		if err := os.WriteFile(filepath.Join(e.work, "a.txt"), []byte("hi\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		m, code := e.run("", "--full", "read a.txt")
		if code != ExitError || m["status"] != "error" {
			t.Fatalf("expected ExitError for 500, got code=%d body=%v", code, m)
		}
		if turns, _ := m["turns"].(float64); turns != 1 {
			t.Fatalf("--full turns = %v, want 1", m["turns"])
		}
		if tot := usageTotalTokens(t, m["usage"]); tot != 39 {
			t.Fatalf("--full usage.totalTokens = %v, want 39", tot)
		}
		recs, _ := readAudit(e.home)
		rec := recs[len(recs)-1]
		if rec.Turns != 1 || usageTotalTokens(t, rec.Usage) != 39 {
			t.Fatalf("audit record missing partial usage on anthropic 500: %+v", rec)
		}
	})
}
