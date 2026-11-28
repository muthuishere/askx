package askx_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/muthuishere/askx"
)

func mockOpenAIServer(t *testing.T, handler func(turn int, body map[string]any) map[string]any) *httptest.Server {
	t.Helper()
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object":"list","data":[{"id":"mock-model"}]}`)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		turn := int(n.Add(1))
		msg := handler(turn, body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      fmt.Sprintf("chatcmpl-%d", turn),
			"object":  "chat.completion",
			"model":   "mock-model",
			"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestLibraryConfigAskSchemaPolicyAuditAndSessions(t *testing.T) {
	homeDir := t.TempDir()
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "hello.txt"), []byte("library-hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	srv := mockOpenAIServer(t, func(turn int, body map[string]any) map[string]any {
		msgs, _ := body["messages"].([]any)
		last, _ := json.Marshal(msgs)
		s := string(last)
		switch {
		case contains(s, "trigger-deny"):
			return map[string]any{
				"role": "assistant",
				"tool_calls": []any{map[string]any{
					"id":   "c1",
					"type": "function",
					"function": map[string]any{
						"name":      "bash",
						"arguments": `{"command":"sudo rm -rf /"}`,
					},
				}},
			}
		case contains(s, "return-schema"):
			return map[string]any{"role": "assistant", "content": `{"ok":true,"label":"askx-lib"}`}
		default:
			return map[string]any{"role": "assistant", "content": "hello from library"}
		}
	})

	// 1. Create and save profiles.yaml programmatically
	cfg := &askx.Config{
		DefaultProfile: "mock",
		Profiles: map[string]*askx.Profile{
			"mock": {
				BaseURL: srv.URL + "/v1",
				Style:   "openai",
				Model:   "mock-model",
			},
		},
	}
	if err := askx.SaveConfig(homeDir, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	loaded, err := askx.LoadConfig(homeDir)
	if err != nil || loaded.DefaultProfile != "mock" {
		t.Fatalf("LoadConfig: err=%v cfg=%#v", err, loaded)
	}

	// 2. Doctor check programmatically
	doc, err := askx.Doctor(context.Background(), askx.DoctorOptions{Home: homeDir})
	if err != nil || !doc.Healthy {
		t.Fatalf("Doctor: err=%v doc=%#v", err, doc)
	}

	// 3. Plain Ask + Session
	res, err := askx.Ask(context.Background(), askx.Request{
		Home:    homeDir,
		Workdir: workDir,
		Session: "s-lib-1",
		Prompt:  "say hi",
	})
	if err != nil || res.Answer != "hello from library" {
		t.Fatalf("Ask plain: err=%v res=%#v", err, res)
	}
	sessions, err := askx.ListSessions(homeDir, true)
	if err != nil || len(sessions) != 1 || sessions[0].ID != "s-lib-1" {
		t.Fatalf("ListSessions: err=%v sessions=%#v", err, sessions)
	}
	if err := askx.DeleteSession(homeDir, "s-lib-1"); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}

	// 4. Schema-validated Ask populates Result.Data
	resSchema, err := askx.Ask(context.Background(), askx.Request{
		Home:    homeDir,
		Workdir: workDir,
		Prompt:  "return-schema",
		Schema:  `{"type":"object","properties":{"ok":{"type":"boolean"},"label":{"type":"string"}},"required":["ok","label"]}`,
	})
	if err != nil {
		t.Fatalf("Ask schema: %v", err)
	}
	data, ok := resSchema.Data.(map[string]any)
	if !ok || data["label"] != "askx-lib" {
		t.Fatalf("expected parsed Result.Data, got %#v", resSchema.Data)
	}

	// 5. Policy denial returns typed PolicyDeniedError matching ErrPolicyDenied
	resDeny, err := askx.Ask(context.Background(), askx.Request{
		Home:    homeDir,
		Workdir: workDir,
		Prompt:  "trigger-deny",
	})
	if !errors.Is(err, askx.ErrPolicyDenied) {
		t.Fatalf("expected ErrPolicyDenied, got err=%v", err)
	}
	var pde *askx.PolicyDeniedError
	if !errors.As(err, &pde) || len(pde.Denied) == 0 || resDeny.ExitCode != askx.ExitDenied {
		t.Fatalf("expected PolicyDeniedError with details, got err=%v res=%#v", err, resDeny)
	}

	// 6. Audit records readable programmatically
	recs, err := askx.ReadAudit(homeDir)
	if err != nil || len(recs) < 3 {
		t.Fatalf("ReadAudit: err=%v count=%d", err, len(recs))
	}
}

func TestLibraryConcurrentAskRaceSafe(t *testing.T) {
	homeDir := t.TempDir()
	srv := mockOpenAIServer(t, func(turn int, body map[string]any) map[string]any {
		return map[string]any{"role": "assistant", "content": "concurrent-ok"}
	})
	cfg := &askx.Config{
		DefaultProfile: "mock",
		Profiles: map[string]*askx.Profile{
			"mock": {BaseURL: srv.URL + "/v1", Style: "openai", Model: "mock-model"},
		},
	}
	if err := askx.SaveConfig(homeDir, cfg); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		wd := t.TempDir()
		go func(dir string) {
			defer wg.Done()
			res, err := askx.Ask(context.Background(), askx.Request{
				Home:    homeDir,
				Workdir: dir,
				NoTools: true,
				Prompt:  "ping",
			})
			if err != nil {
				errs <- err
				return
			}
			if res.Answer != "concurrent-ok" {
				errs <- fmt.Errorf("unexpected answer %q", res.Answer)
			}
		}(wd)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || indexStr(s, sub) >= 0)
}

func indexStr(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestLibraryAskStream(t *testing.T) {
	homeDir := t.TempDir()
	workDir := t.TempDir()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := json.Marshal(body["messages"])
		s := string(raw)

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		emitChunk := func(v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "data: %s\n\n", b)
			if flusher != nil {
				flusher.Flush()
			}
		}

		if contains(s, "trigger-deny") {
			emitChunk(map[string]any{
				"id": "c1", "object": "chat.completion.chunk", "model": "mock-sse",
				"choices": []any{map[string]any{
					"index": 0,
					"delta": map[string]any{
						"role": "assistant",
						"tool_calls": []any{map[string]any{
							"index": 0, "id": "tc1", "type": "function",
							"function": map[string]any{"name": "bash", "arguments": `{"command":"sudo rm -rf /"}`},
						}},
					},
				}},
			})
			emitChunk(map[string]any{
				"id": "c1", "object": "chat.completion.chunk", "model": "mock-sse",
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
			})
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}

		for _, d := range []string{"Hello ", "from ", "stream!"} {
			emitChunk(map[string]any{
				"id": "c2", "object": "chat.completion.chunk", "model": "mock-sse",
				"choices": []any{map[string]any{
					"index": 0,
					"delta": map[string]any{"role": "assistant", "content": d},
				}},
			})
		}
		emitChunk(map[string]any{
			"id": "c2", "object": "chat.completion.chunk", "model": "mock-sse",
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
		})
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)

	cfg := &askx.Config{
		DefaultProfile: "mock",
		Profiles: map[string]*askx.Profile{
			"mock": {BaseURL: srv.URL + "/v1", Style: "openai", Model: "mock-sse"},
			"cli":  {Style: "cli", Command: "echo"},
		},
	}
	if err := askx.SaveConfig(homeDir, cfg); err != nil {
		t.Fatal(err)
	}

	// 1. Streaming deltas + done event
	var got []askx.StreamEvent
	res, err := askx.AskStream(context.Background(), askx.Request{
		Home:    homeDir,
		Workdir: workDir,
		NoTools: true,
		Prompt:  "greet",
	}, func(ev askx.StreamEvent) {
		got = append(got, ev)
	})
	if err != nil || res.Answer != "Hello from stream!" {
		t.Fatalf("AskStream: err=%v res=%+v", err, res)
	}
	if len(got) != 4 || got[0].Type != "text" || got[3].Type != "done" {
		t.Fatalf("unexpected events: %+v", got)
	}

	// 2. Policy denial emits denied + error and returns ErrPolicyDenied
	var denyEvs []askx.StreamEvent
	resDeny, err := askx.AskStream(context.Background(), askx.Request{
		Home:    homeDir,
		Workdir: workDir,
		Prompt:  "trigger-deny",
	}, func(ev askx.StreamEvent) {
		denyEvs = append(denyEvs, ev)
	})
	if !errors.Is(err, askx.ErrPolicyDenied) || resDeny.ExitCode != askx.ExitDenied {
		t.Fatalf("expected ErrPolicyDenied, got err=%v res=%+v", err, resDeny)
	}
	var sawDenied, sawErr bool
	for _, ev := range denyEvs {
		if ev.Type == "denied" {
			sawDenied = true
		}
		if ev.Type == "error" && ev.ExitCode != nil && *ev.ExitCode == askx.ExitDenied {
			sawErr = true
		}
	}
	if !sawDenied || !sawErr {
		t.Fatalf("expected denied + error events, got %+v", denyEvs)
	}

	// 3. CLI style refuses honestly
	var cliEvs []askx.StreamEvent
	resCLI, err := askx.AskStream(context.Background(), askx.Request{
		Home:    homeDir,
		Workdir: workDir,
		Profile: "cli",
		Prompt:  "hi",
	}, func(ev askx.StreamEvent) {
		cliEvs = append(cliEvs, ev)
	})
	if !errors.Is(err, askx.ErrConfig) || resCLI.ExitCode != askx.ExitConfig {
		t.Fatalf("expected ErrConfig for cli stream, got err=%v res=%+v", err, resCLI)
	}
	if len(cliEvs) != 1 || cliEvs[0].Type != "error" {
		t.Fatalf("expected single error event for cli stream, got %+v", cliEvs)
	}
}
