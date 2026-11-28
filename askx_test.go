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

func TestLibraryFallbackChains(t *testing.T) {
	homeDir := t.TempDir()
	workDir := t.TempDir()

	var secHits atomic.Int64
	secSrv := mockOpenAIServer(t, func(turn int, body map[string]any) map[string]any {
		secHits.Add(1)
		return map[string]any{"role": "assistant", "content": "from-secondary"}
	})

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"error":{"message":"primary down"}}`)
	}))
	defer errSrv.Close()

	denySrv := mockOpenAIServer(t, func(turn int, body map[string]any) map[string]any {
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
	})

	cfg := &askx.Config{
		DefaultProfile: "primary",
		Profiles: map[string]*askx.Profile{
			"primary": {
				BaseURL:  errSrv.URL + "/v1",
				Style:    "openai",
				Model:    "pri-model",
				Fallback: []string{"secondary"},
			},
			"secondary": {
				BaseURL: secSrv.URL + "/v1",
				Style:   "openai",
				Model:   "sec-model",
			},
			"deny-pri": {
				BaseURL:  denySrv.URL + "/v1",
				Style:    "openai",
				Model:    "deny-model",
				Fallback: []string{"secondary"},
			},
			"cyc-a": {
				BaseURL:  secSrv.URL + "/v1",
				Style:    "openai",
				Model:    "m",
				Fallback: []string{"cyc-b"},
			},
			"cyc-b": {
				BaseURL:  secSrv.URL + "/v1",
				Style:    "openai",
				Model:    "m",
				Fallback: []string{"cyc-a"},
			},
			"all-fail-1": {
				BaseURL:  errSrv.URL + "/v1",
				Style:    "openai",
				Model:    "f1",
				Fallback: []string{"all-fail-2"},
			},
			"all-fail-2": {
				BaseURL: errSrv.URL + "/v1",
				Style:   "openai",
				Model:   "f2",
			},
		},
	}
	if err := askx.SaveConfig(homeDir, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	// 1. Primary 500 -> falls back to secondary
	res, err := askx.Ask(context.Background(), askx.Request{
		Home:    homeDir,
		Workdir: workDir,
		Profile: "primary",
		NoTools: true,
		Prompt:  "hello",
	})
	if err != nil {
		t.Fatalf("expected fallback success, got err=%v res=%#v", err, res)
	}
	if res.Answer != "from-secondary" || res.Profile != "secondary" || res.Model != "sec-model" {
		t.Fatalf("unexpected fallback result: %#v", res)
	}
	if len(res.FallbackAttempts) != 1 || res.FallbackAttempts[0].Profile != "primary" {
		t.Fatalf("expected 1 fallback attempt for primary, got %#v", res.FallbackAttempts)
	}

	// 2. Circular chain fails fast with ErrConfig without calling server
	beforeHits := secHits.Load()
	resCyc, errCyc := askx.Ask(context.Background(), askx.Request{
		Home:    homeDir,
		Workdir: workDir,
		Profile: "cyc-a",
		NoTools: true,
		Prompt:  "hello",
	})
	if !errors.Is(errCyc, askx.ErrConfig) || resCyc.ExitCode != askx.ExitConfig {
		t.Fatalf("expected ErrConfig for circular chain, got err=%v res=%#v", errCyc, resCyc)
	}
	if secHits.Load() != beforeHits {
		t.Fatalf("server should not be called on circular chain")
	}

	// 3. Policy denial stops immediately, never calls secondary
	beforeHits = secHits.Load()
	resDeny, errDeny := askx.Ask(context.Background(), askx.Request{
		Home:    homeDir,
		Workdir: workDir,
		Profile: "deny-pri",
		Prompt:  "run dangerous",
	})
	if !errors.Is(errDeny, askx.ErrPolicyDenied) || resDeny.ExitCode != askx.ExitDenied {
		t.Fatalf("expected ErrPolicyDenied, got err=%v res=%#v", errDeny, resDeny)
	}
	if secHits.Load() != beforeHits {
		t.Fatalf("secondary MUST NOT be called after policy denial")
	}

	// 4. All profiles fail -> ExitError with summary and audit record
	resFail, errFail := askx.Ask(context.Background(), askx.Request{
		Home:    homeDir,
		Workdir: workDir,
		Profile: "all-fail-1",
		NoTools: true,
		Prompt:  "hello",
	})
	if errFail == nil || resFail.ExitCode != askx.ExitError {
		t.Fatalf("expected ExitError, got err=%v res=%#v", errFail, resFail)
	}
	if len(resFail.FallbackAttempts) != 2 || !contains(errFail.Error(), "all-fail-1") || !contains(errFail.Error(), "all-fail-2") {
		t.Fatalf("expected summary of both attempts, got err=%q attempts=%#v", errFail.Error(), resFail.FallbackAttempts)
	}
	recs, err := askx.ReadAudit(homeDir)
	if err != nil || len(recs) < 2 {
		t.Fatalf("ReadAudit: err=%v len=%d", err, len(recs))
	}
	last := recs[len(recs)-1]
	if last.Exit != askx.ExitError || len(last.FallbackAttempts) != 2 {
		t.Fatalf("unexpected final audit record: %#v", last)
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
