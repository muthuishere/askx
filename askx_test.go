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

func TestLibraryMultimodalFiles(t *testing.T) {
	homeDir := t.TempDir()
	workDir := t.TempDir()
	notesPath := filepath.Join(workDir, "notes.txt")
	imgPath := filepath.Join(workDir, "diagram.png")
	pdfPath := filepath.Join(workDir, "spec.pdf")
	if err := os.WriteFile(notesPath, []byte("context notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0xff}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pdfPath, []byte("%PDF-1.4\n%%EOF\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var gotParts []any
	srv := mockOpenAIServer(t, func(turn int, body map[string]any) map[string]any {
		msgs, _ := body["messages"].([]any)
		for i := len(msgs) - 1; i >= 0; i-- {
			if m, ok := msgs[i].(map[string]any); ok && m["role"] == "user" {
				gotParts, _ = m["content"].([]any)
				break
			}
		}
		return map[string]any{"role": "assistant", "content": "multimodal-lib-ok"}
	})

	cfg := &askx.Config{
		DefaultProfile: "mock",
		Profiles: map[string]*askx.Profile{
			"mock": {
				BaseURL: srv.URL + "/v1",
				Style:   "openai",
				Model:   "mock-model",
				Audit:   &askx.Audit{LogContent: true},
			},
		},
	}
	if err := askx.SaveConfig(homeDir, cfg); err != nil {
		t.Fatal(err)
	}

	res, err := askx.Ask(context.Background(), askx.Request{
		Home:    homeDir,
		Workdir: workDir,
		NoTools: true,
		Prompt:  "analyze",
		Files:   []string{notesPath, imgPath, pdfPath},
	})
	if err != nil || res.Answer != "multimodal-lib-ok" {
		t.Fatalf("Ask multimodal: err=%v res=%#v", err, res)
	}
	if len(gotParts) != 3 {
		t.Fatalf("expected 3 parts [text, image_url, file], got %d: %#v", len(gotParts), gotParts)
	}
	if p1, _ := gotParts[1].(map[string]any); p1["type"] != "image_url" {
		t.Fatalf("part[1] expected image_url, got %#v", p1)
	}
	if p2, _ := gotParts[2].(map[string]any); p2["type"] != "file" {
		t.Fatalf("part[2] expected file, got %#v", p2)
	}

	// Missing attachment returns ErrIO and ExitIO.
	badRes, badErr := askx.Ask(context.Background(), askx.Request{
		Home:    homeDir,
		Workdir: workDir,
		NoTools: true,
		Prompt:  "analyze",
		Files:   []string{filepath.Join(workDir, "nope.png")},
	})
	if !errors.Is(badErr, askx.ErrIO) || badRes.ExitCode != askx.ExitIO {
		t.Fatalf("expected ErrIO/ExitIO, got err=%v code=%d", badErr, badRes.ExitCode)
	}
}

func TestLibraryTemplates(t *testing.T) {
	homeDir := t.TempDir()
	workDir := t.TempDir()
	var sawTools bool
	var sawSystem string
	srv := mockOpenAIServer(t, func(turn int, body map[string]any) map[string]any {
		if tools, ok := body["tools"].([]any); ok && len(tools) > 0 {
			sawTools = true
		}
		msgs, _ := body["messages"].([]any)
		for _, m := range msgs {
			mm, _ := m.(map[string]any)
			if mm["role"] == "system" {
				sawSystem, _ = mm["content"].(string)
			}
		}
		return map[string]any{"role": "assistant", "content": `{"ok":true}`}
	})
	cfg := &askx.Config{
		DefaultProfile: "default",
		Profiles: map[string]*askx.Profile{
			"default": {BaseURL: srv.URL + "/v1", Style: "openai", Model: "mock-default"},
			"tplprof": {BaseURL: srv.URL + "/v1", Style: "openai", Model: "mock-tpl"},
		},
	}
	if err := askx.SaveConfig(homeDir, cfg); err != nil {
		t.Fatal(err)
	}
	tplDir := filepath.Join(homeDir, "templates")
	if err := os.MkdirAll(tplDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tplContent := "---\nprofile: tplprof\ntools: false\nsystem: Library template system\nschema: '{\"type\":\"object\",\"properties\":{\"ok\":{\"type\":\"boolean\"}},\"required\":[\"ok\"]}'\n---\nAnalyze this.\n"
	if err := os.WriteFile(filepath.Join(tplDir, "check.md"), []byte(tplContent), 0o600); err != nil {
		t.Fatal(err)
	}

	list, err := askx.ListTemplates(homeDir)
	if err != nil || len(list) != 1 || list[0].Name != "check" {
		t.Fatalf("ListTemplates: err=%v list=%#v", err, list)
	}
	loaded, err := askx.LoadTemplate(homeDir, "check")
	if err != nil || loaded.Profile != "tplprof" || loaded.Body != "Analyze this." {
		t.Fatalf("LoadTemplate: err=%v tpl=%#v", err, loaded)
	}

	res, err := askx.Ask(context.Background(), askx.Request{
		Home:     homeDir,
		Workdir:  workDir,
		Template: "check",
		Prompt:   "extra input",
	})
	if err != nil {
		t.Fatalf("Ask with template: %v", err)
	}
	if res.Profile != "tplprof" || res.Model != "mock-tpl" {
		t.Fatalf("expected tplprof/mock-tpl, got %s/%s", res.Profile, res.Model)
	}
	if sawTools {
		t.Fatalf("expected tools: false from template")
	}
	if !contains(sawSystem, "Library template system") {
		t.Fatalf("expected template system instruction, got %q", sawSystem)
	}

	// Path traversal rejected with ErrConfig.
	if _, err := askx.LoadTemplate(homeDir, "../../etc/passwd"); !errors.Is(err, askx.ErrConfig) {
		t.Fatalf("expected ErrConfig for traversal, got %v", err)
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

func TestLibraryWarmServerLifecycle(t *testing.T) {
	homeDir := t.TempDir()

	st, err := askx.GetWarmStatus(context.Background(), homeDir)
	if err != nil || st.Running {
		t.Fatalf("expected stopped initially, got st=%+v err=%v", st, err)
	}

	ws, err := askx.StartWarmServer(context.Background(), askx.WarmOptions{Home: homeDir})
	if err != nil {
		t.Fatalf("StartWarmServer: %v", err)
	}
	defer ws.Stop()

	st, err = askx.GetWarmStatus(context.Background(), homeDir)
	if err != nil || !st.Running || st.PID == 0 {
		t.Fatalf("expected running warm server, got st=%+v err=%v", st, err)
	}

	stopRes, err := askx.WarmStop(context.Background(), homeDir)
	if err != nil || !stopRes.Stopped {
		t.Fatalf("WarmStop: res=%+v err=%v", stopRes, err)
	}
	<-ws.Done()

	st, err = askx.GetWarmStatus(context.Background(), homeDir)
	if err != nil || st.Running {
		t.Fatalf("expected stopped after WarmStop, got st=%+v err=%v", st, err)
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

func TestLibraryAbortedRunPartialUsageAndAnthropicStyle(t *testing.T) {
	homeDir := t.TempDir()
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "info.txt"), []byte("lib-anthropic-ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. OpenAI server: turn 1 calls read, turn 2 triggers policy denial (exit 6).
	var oaiTurn atomic.Int64
	oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turn := int(oaiTurn.Add(1))
		w.Header().Set("Content-Type", "application/json")
		var msg map[string]any
		if turn == 1 {
			msg = map[string]any{
				"role": "assistant",
				"tool_calls": []any{map[string]any{
					"id":   "c1",
					"type": "function",
					"function": map[string]any{
						"name":      "read",
						"arguments": `{"path":"info.txt"}`,
					},
				}},
			}
		} else {
			msg = map[string]any{
				"role": "assistant",
				"tool_calls": []any{map[string]any{
					"id":   "c2",
					"type": "function",
					"function": map[string]any{
						"name":      "bash",
						"arguments": `{"command":"sudo rm -rf /"}`,
					},
				}},
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      fmt.Sprintf("chatcmpl-%d", turn),
			"object":  "chat.completion",
			"model":   "mock-model",
			"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": "tool_calls"}},
			"usage":   map[string]any{"prompt_tokens": 12, "completion_tokens": 8, "total_tokens": 20},
		})
	}))
	t.Cleanup(oaiSrv.Close)

	// 2. Anthropic mock /v1/messages server: turn 1 calls read, turn 2 returns answer.
	var anthTurn atomic.Int64
	var gotKey, gotVer string
	anthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			http.NotFound(w, r)
			return
		}
		gotKey = r.Header.Get("x-api-key")
		gotVer = r.Header.Get("anthropic-version")
		turn := int(anthTurn.Add(1))
		w.Header().Set("Content-Type", "application/json")
		if turn == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "msg_1",
				"type":        "message",
				"role":        "assistant",
				"model":       "claude-sonnet-4-20250514",
				"stop_reason": "tool_use",
				"content": []any{map[string]any{
					"type":  "tool_use",
					"id":    "toolu_lib_1",
					"name":  "read",
					"input": map[string]any{"path": "info.txt"},
				}},
				"usage": map[string]any{"input_tokens": 20, "output_tokens": 5},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":          "msg_2",
			"type":        "message",
			"role":        "assistant",
			"model":       "claude-sonnet-4-20250514",
			"stop_reason": "end_turn",
			"content":     []any{map[string]any{"type": "text", "text": "read complete"}},
			"usage":       map[string]any{"input_tokens": 30, "output_tokens": 10},
		})
	}))
	t.Cleanup(anthSrv.Close)

	cfg := &askx.Config{
		DefaultProfile: "oai",
		Profiles: map[string]*askx.Profile{
			"oai": {
				BaseURL: oaiSrv.URL + "/v1",
				Style:   "openai",
				Model:   "mock-model",
			},
			"anth": {
				BaseURL: anthSrv.URL,
				Style:   "anthropic",
				Model:   "claude-sonnet-4-20250514",
				Token:   "sk-ant-lib-key",
			},
		},
	}
	if err := askx.SaveConfig(homeDir, cfg); err != nil {
		t.Fatal(err)
	}

	// Aborted multi-turn run preserves partial turns, usage, and tool calls.
	resDeny, err := askx.Ask(context.Background(), askx.Request{
		Home:    homeDir,
		Profile: "oai",
		Workdir: workDir,
		Prompt:  "read then deny",
	})
	if !errors.Is(err, askx.ErrPolicyDenied) {
		t.Fatalf("expected ErrPolicyDenied, got %v", err)
	}
	if resDeny.Turns != 2 || len(resDeny.ToolCalls) != 2 {
		t.Fatalf("expected partial turns=2 and 2 tool calls, got turns=%d toolCalls=%+v", resDeny.Turns, resDeny.ToolCalls)
	}
	usageBytes, _ := json.Marshal(resDeny.Usage)
	if !contains(string(usageBytes), `"totalTokens":40`) {
		t.Fatalf("expected partial totalTokens=40 in Result.Usage, got %s", usageBytes)
	}

	// Anthropic multi-turn run via library API.
	resAnth, err := askx.Ask(context.Background(), askx.Request{
		Home:    homeDir,
		Profile: "anth",
		Workdir: workDir,
		Prompt:  "read info.txt",
	})
	if err != nil {
		t.Fatalf("Anthropic Ask failed: %v", err)
	}
	if resAnth.Answer != "read complete" || resAnth.Turns != 2 {
		t.Fatalf("unexpected Anthropic result: %+v", resAnth)
	}
	if gotKey != "sk-ant-lib-key" || gotVer == "" {
		t.Fatalf("unexpected Anthropic headers: key=%q ver=%q", gotKey, gotVer)
	}

	// Verify both runs are in audit with accurate turns and usage.
	recs, err := askx.ReadAudit(homeDir)
	if err != nil || len(recs) != 2 {
		t.Fatalf("ReadAudit: err=%v len=%d", err, len(recs))
	}
	if recs[0].Exit != askx.ExitDenied || recs[0].Turns != 2 {
		t.Fatalf("first audit record should preserve partial turns: %+v", recs[0])
	}
	if recs[1].Exit != askx.ExitOK || recs[1].Turns != 2 {
		t.Fatalf("second audit record should be anthropic ok: %+v", recs[1])
	}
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

func TestLibraryCatalogAndSubagentSkill(t *testing.T) {
	homeDir := t.TempDir()
	cfg := &askx.Config{
		DefaultProfile: "reviewer",
		Profiles: map[string]*askx.Profile{
			"reviewer": {
				BaseURL:     "http://127.0.0.1:11434/v1",
				Style:       "openai",
				Model:       "qwen3.5:4b",
				Category:    "review",
				Description: "Fast local diff reviewer",
				WhenToUse:   "When reviewing small diffs before commit",
				Tags:        []string{"diff", "review"},
			},
		},
	}
	if err := askx.SaveConfig(homeDir, cfg); err != nil {
		t.Fatal(err)
	}
	entries, err := askx.Catalog(homeDir, "review")
	if err != nil || len(entries) != 1 || entries[0].Name != "reviewer" || entries[0].SkillName != "askx-reviewer" {
		t.Fatalf("Catalog: err=%v entries=%+v", err, entries)
	}
	md := askx.RenderSubagentSkill("reviewer", cfg.Profiles["reviewer"])
	if !contains(md, "name: askx-reviewer") || !contains(md, "Category: review") || !contains(md, "askx -p reviewer") {
		t.Fatalf("unexpected RenderSubagentSkill output:\n%s", md)
	}
}
