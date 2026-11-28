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

func TestLibraryBudgetGuardrails(t *testing.T) {
	homeDir := t.TempDir()
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "f.txt"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Mock server reports 10 prompt + 5 completion = 15 tokens per turn.
	srv := mockOpenAIServer(t, func(turn int, body map[string]any) map[string]any {
		msgs, _ := body["messages"].([]any)
		raw, _ := json.Marshal(msgs)
		if contains(string(raw), "multi-turn") {
			return map[string]any{
				"role": "assistant",
				"tool_calls": []any{map[string]any{
					"id":   fmt.Sprintf("c%d", turn),
					"type": "function",
					"function": map[string]any{
						"name":      "read",
						"arguments": `{"path":"f.txt"}`,
					},
				}},
			}
		}
		return map[string]any{"role": "assistant", "content": "under-budget-ok"}
	})
	cfg := &askx.Config{
		DefaultProfile: "mock",
		Profiles: map[string]*askx.Profile{
			"mock": {
				BaseURL:      srv.URL + "/v1",
				Style:        "openai",
				Model:        "mock-model",
				CostPer1MIn:  1000,
				CostPer1MOut: 2000,
			},
		},
	}
	if err := askx.SaveConfig(homeDir, cfg); err != nil {
		t.Fatal(err)
	}

	// 1. Under budget succeeds.
	resOK, err := askx.Ask(context.Background(), askx.Request{
		Home:            homeDir,
		Workdir:         workDir,
		NoTools:         true,
		Prompt:          "simple",
		MaxTokensBudget: 100,
		MaxCost:         1.0,
	})
	if err != nil || resOK.ExitCode != askx.ExitOK || resOK.Answer != "under-budget-ok" || resOK.CostUSD <= 0 {
		t.Fatalf("expected under-budget success, got err=%v res=%+v", err, resOK)
	}

	// 2. Exceeding MaxTokensBudget returns ErrIncomplete + ExitIncomplete + Reason.
	resTok, err := askx.Ask(context.Background(), askx.Request{
		Home:            homeDir,
		Workdir:         workDir,
		Prompt:          "multi-turn",
		MaxTokensBudget: 20, // 15 on turn 1, 30 on turn 2 -> abort
	})
	if !errors.Is(err, askx.ErrIncomplete) || resTok.ExitCode != askx.ExitIncomplete || resTok.Reason != "budget_exceeded" || resTok.Turns != 2 {
		t.Fatalf("expected token budget ErrIncomplete, got err=%v res=%+v", err, resTok)
	}

	// 3. Exceeding MaxCost returns ErrIncomplete + ExitIncomplete + CostUSD.
	// Per turn: (10*1000 + 5*2000)/1e6 = $0.02. Budget $0.03 aborts on turn 2 ($0.04).
	resCost, err := askx.Ask(context.Background(), askx.Request{
		Home:    homeDir,
		Workdir: workDir,
		Prompt:  "multi-turn",
		MaxCost: 0.03,
	})
	if !errors.Is(err, askx.ErrIncomplete) || resCost.ExitCode != askx.ExitIncomplete || resCost.Reason != "budget_exceeded" || resCost.CostUSD < 0.039 {
		t.Fatalf("expected cost budget ErrIncomplete, got err=%v res=%+v", err, resCost)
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
