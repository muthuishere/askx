package askx

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFallbackProfileFlagsAndClear(t *testing.T) {
	e := newEnv(t, text("ok"))

	if _, code := e.run("", "profile", "create", "sec", "--base-url", e.srv.URL+"/v1", "--model", "sec-m"); code != ExitOK {
		t.Fatalf("create sec failed: %d", code)
	}
	if _, code := e.run("", "profile", "create", "ter", "--base-url", e.srv.URL+"/v1", "--model", "ter-m"); code != ExitOK {
		t.Fatalf("create ter failed: %d", code)
	}
	res, code := e.run("", "profile", "create", "pri", "--base-url", e.srv.URL+"/v1", "--model", "pri-m", "--fallback", "sec", "--fallback", "ter")
	if code != ExitOK {
		t.Fatalf("create pri with fallback failed: %d %#v", code, res)
	}
	prof := res["profile"].(map[string]any)
	fbs, ok := prof["fallback"].([]any)
	if !ok || len(fbs) != 2 || fbs[0] != "sec" || fbs[1] != "ter" {
		t.Fatalf("expected fallback [sec ter], got %#v", prof["fallback"])
	}

	// Verify profile list includes fallback
	listRes, code := e.run("", "profile", "list")
	if code != ExitOK {
		t.Fatalf("profile list failed: %d", code)
	}
	foundPri := false
	for _, raw := range listRes["profiles"].([]any) {
		row := raw.(map[string]any)
		if row["name"] == "pri" {
			foundPri = true
			if lf, ok := row["fallback"].([]any); !ok || len(lf) != 2 {
				t.Fatalf("profile list missing fallback for pri: %#v", row)
			}
		}
	}
	if !foundPri {
		t.Fatalf("pri not found in profile list")
	}

	// Clear and replace fallback via profile edit
	res, code = e.run("", "profile", "edit", "pri", "--clear-fallback", "--fallback", "ter")
	if code != ExitOK {
		t.Fatalf("edit clear+replace failed: %d %#v", code, res)
	}
	prof = res["profile"].(map[string]any)
	fbs, ok = prof["fallback"].([]any)
	if !ok || len(fbs) != 1 || fbs[0] != "ter" {
		t.Fatalf("expected fallback [ter], got %#v", prof["fallback"])
	}

	// Clear completely
	res, code = e.run("", "profile", "edit", "pri", "--clear-fallback")
	if code != ExitOK {
		t.Fatalf("edit clear failed: %d %#v", code, res)
	}
	prof = res["profile"].(map[string]any)
	if _, exists := prof["fallback"]; exists {
		t.Fatalf("expected fallback cleared, got %#v", prof["fallback"])
	}

	// Empty fallback name is rejected with ExitUsage
	if _, code := e.run("", "profile", "edit", "pri", "--fallback", "  "); code != ExitUsage {
		t.Fatalf("expected ExitUsage for empty fallback, got %d", code)
	}
}

func TestFallbackPrimary500ToSecondaryOK(t *testing.T) {
	e := newEnv(t, text("unused"))
	e.llm.status = http.StatusInternalServerError

	secLLM := &mockLLM{replies: []map[string]any{text("from secondary")}}
	secSrv := httptest.NewServer(secLLM)
	defer secSrv.Close()

	if _, code := e.run("", "profile", "create", "secondary", "--base-url", secSrv.URL+"/v1", "--model", "sec-model"); code != ExitOK {
		t.Fatalf("create secondary failed: %d", code)
	}
	if _, code := e.run("", "profile", "edit", "default", "--fallback", "secondary"); code != ExitOK {
		t.Fatalf("edit default fallback failed: %d", code)
	}

	res, code := e.run("", "--full", "hello")
	if code != ExitOK {
		t.Fatalf("expected ExitOK, got %d: %#v", code, res)
	}
	if res["answer"] != "from secondary" {
		t.Fatalf("expected answer from secondary, got %#v", res["answer"])
	}
	if res["profile"] != "secondary" || res["model"] != "sec-model" {
		t.Fatalf("expected answering profile=secondary model=sec-model, got %#v / %#v", res["profile"], res["model"])
	}
	attempts, ok := res["fallback_attempts"].([]any)
	if !ok || len(attempts) != 1 {
		t.Fatalf("expected 1 fallback_attempt, got %#v", res["fallback_attempts"])
	}
	a0 := attempts[0].(map[string]any)
	if a0["profile"] != "default" || a0["model"] != "mock-small" || a0["error"] == "" {
		t.Fatalf("unexpected fallback_attempt[0]: %#v", a0)
	}

	// Verify audit JSONL records answering profile + fallback_attempts
	recs, err := readAudit(e.home)
	if err != nil || len(recs) != 1 {
		t.Fatalf("readAudit: err=%v len=%d", err, len(recs))
	}
	r := recs[0]
	if r.Profile != "secondary" || r.Model != "sec-model" || r.Status != "ok" || r.Exit != ExitOK {
		t.Fatalf("unexpected audit record: %#v", r)
	}
	if len(r.FallbackAttempts) != 1 || r.FallbackAttempts[0].Profile != "default" || r.FallbackAttempts[0].Error == "" {
		t.Fatalf("unexpected audit fallback_attempts: %#v", r.FallbackAttempts)
	}
}

func TestFallbackPrimaryUnreachableToSecondaryOK(t *testing.T) {
	e := newEnv(t, text("unused"))

	// Create and immediately close a server to guarantee connection refused
	deadSrv := httptest.NewServer(http.NotFoundHandler())
	deadURL := deadSrv.URL + "/v1"
	deadSrv.Close()

	secLLM := &mockLLM{replies: []map[string]any{text("saved by secondary")}}
	secSrv := httptest.NewServer(secLLM)
	defer secSrv.Close()

	if _, code := e.run("", "profile", "create", "secondary", "--base-url", secSrv.URL+"/v1", "--model", "sec-model"); code != ExitOK {
		t.Fatalf("create secondary failed: %d", code)
	}
	if _, code := e.run("", "profile", "edit", "default", "--base-url", deadURL, "--fallback", "secondary"); code != ExitOK {
		t.Fatalf("edit default failed: %d", code)
	}

	res, code := e.run("", "--full", "ping")
	if code != ExitOK {
		t.Fatalf("expected ExitOK, got %d: %#v", code, res)
	}
	if res["answer"] != "saved by secondary" || res["profile"] != "secondary" {
		t.Fatalf("unexpected response: %#v", res)
	}
	attempts, ok := res["fallback_attempts"].([]any)
	if !ok || len(attempts) != 1 {
		t.Fatalf("expected 1 fallback_attempt, got %#v", res["fallback_attempts"])
	}
}

func TestFallbackCircularAndUnknownTargets(t *testing.T) {
	e := newEnv(t, text("should never be called"))

	// 1. Unknown fallback target
	if _, code := e.run("", "profile", "edit", "default", "--fallback", "does-not-exist"); code != ExitOK {
		t.Fatalf("edit default failed: %d", code)
	}
	res, code := e.run("", "hello")
	if code != ExitConfig {
		t.Fatalf("expected ExitConfig for unknown fallback target, got %d: %#v", code, res)
	}
	if !strings.Contains(res["error"].(string), "does-not-exist") {
		t.Fatalf("expected error mentioning unknown target, got %#v", res["error"])
	}
	if len(e.llm.reqs) != 0 {
		t.Fatalf("model must not be called on unknown fallback target, got %d calls", len(e.llm.reqs))
	}

	// 2. Circular chain: a -> b -> a
	if _, code := e.run("", "profile", "create", "a", "--base-url", e.srv.URL+"/v1", "--model", "m", "--fallback", "b"); code != ExitOK {
		t.Fatalf("create a failed: %d", code)
	}
	if _, code := e.run("", "profile", "create", "b", "--base-url", e.srv.URL+"/v1", "--model", "m", "--fallback", "a"); code != ExitOK {
		t.Fatalf("create b failed: %d", code)
	}
	res, code = e.run("", "-p", "a", "hello")
	if code != ExitConfig {
		t.Fatalf("expected ExitConfig for circular fallback chain, got %d: %#v", code, res)
	}
	if !strings.Contains(strings.ToLower(res["error"].(string)), "circular") {
		t.Fatalf("expected circular error message, got %#v", res["error"])
	}
	if len(e.llm.reqs) != 0 {
		t.Fatalf("model must not be called on circular chain, got %d calls", len(e.llm.reqs))
	}

	// 3. Self-loop: self -> self
	if _, code := e.run("", "profile", "create", "self", "--base-url", e.srv.URL+"/v1", "--model", "m", "--fallback", "self"); code != ExitOK {
		t.Fatalf("create self failed: %d", code)
	}
	res, code = e.run("", "-p", "self", "hello")
	if code != ExitConfig {
		t.Fatalf("expected ExitConfig for self-loop, got %d: %#v", code, res)
	}
	if len(e.llm.reqs) != 0 {
		t.Fatalf("model must not be called on self-loop, got %d calls", len(e.llm.reqs))
	}
}

func TestFallbackTransitiveChain(t *testing.T) {
	e := newEnv(t, text("unused"))
	e.llm.status = http.StatusTooManyRequests

	midLLM := &mockLLM{status: http.StatusBadGateway}
	midSrv := httptest.NewServer(midLLM)
	defer midSrv.Close()

	endLLM := &mockLLM{replies: []map[string]any{text("from tertiary")}}
	endSrv := httptest.NewServer(endLLM)
	defer endSrv.Close()

	if _, code := e.run("", "profile", "create", "tertiary", "--base-url", endSrv.URL+"/v1", "--model", "ter-m"); code != ExitOK {
		t.Fatalf("create tertiary failed: %d", code)
	}
	if _, code := e.run("", "profile", "create", "secondary", "--base-url", midSrv.URL+"/v1", "--model", "sec-m", "--fallback", "tertiary"); code != ExitOK {
		t.Fatalf("create secondary failed: %d", code)
	}
	if _, code := e.run("", "profile", "edit", "default", "--fallback", "secondary"); code != ExitOK {
		t.Fatalf("edit default failed: %d", code)
	}

	res, code := e.run("", "--full", "hello")
	if code != ExitOK {
		t.Fatalf("expected ExitOK, got %d: %#v", code, res)
	}
	if res["profile"] != "tertiary" || res["answer"] != "from tertiary" {
		t.Fatalf("unexpected response: %#v", res)
	}
	attempts := res["fallback_attempts"].([]any)
	if len(attempts) != 2 {
		t.Fatalf("expected 2 fallback_attempts, got %#v", attempts)
	}
	if attempts[0].(map[string]any)["profile"] != "default" || attempts[1].(map[string]any)["profile"] != "secondary" {
		t.Fatalf("unexpected fallback attempt order: %#v", attempts)
	}
}

func TestFallbackPolicyDenialNeverFallsBack(t *testing.T) {
	e := newEnv(t, toolCall("bash", map[string]any{"command": "sudo rm -rf /"}))

	secLLM := &mockLLM{replies: []map[string]any{text("secondary must not be called")}}
	secSrv := httptest.NewServer(secLLM)
	defer secSrv.Close()

	if _, code := e.run("", "profile", "create", "secondary", "--base-url", secSrv.URL+"/v1", "--model", "sec-model"); code != ExitOK {
		t.Fatalf("create secondary failed: %d", code)
	}
	if _, code := e.run("", "profile", "edit", "default", "--fallback", "secondary"); code != ExitOK {
		t.Fatalf("edit default failed: %d", code)
	}

	res, code := e.run("", "--full", "run dangerous command")
	if code != ExitDenied {
		t.Fatalf("expected ExitDenied (6), got %d: %#v", code, res)
	}
	if len(secLLM.reqs) != 0 {
		t.Fatalf("secondary MUST NOT be called after policy denial, got %d calls", len(secLLM.reqs))
	}
	if res["profile"] != "default" {
		t.Fatalf("expected profile=default, got %#v", res["profile"])
	}
	if _, has := res["fallback_attempts"]; has {
		t.Fatalf("expected no fallback_attempts on policy denial, got %#v", res["fallback_attempts"])
	}
}

func TestFallbackAllProfilesFail(t *testing.T) {
	e := newEnv(t, text("unused"))
	e.llm.status = http.StatusInternalServerError

	secLLM := &mockLLM{status: http.StatusServiceUnavailable}
	secSrv := httptest.NewServer(secLLM)
	defer secSrv.Close()

	if _, code := e.run("", "profile", "create", "secondary", "--base-url", secSrv.URL+"/v1", "--model", "sec-model"); code != ExitOK {
		t.Fatalf("create secondary failed: %d", code)
	}
	if _, code := e.run("", "profile", "edit", "default", "--fallback", "secondary"); code != ExitOK {
		t.Fatalf("edit default failed: %d", code)
	}

	res, code := e.run("", "--full", "hello")
	if code != ExitError {
		t.Fatalf("expected ExitError (1), got %d: %#v", code, res)
	}
	errMsg, _ := res["error"].(string)
	if !strings.Contains(errMsg, "all profiles in fallback chain failed") || !strings.Contains(errMsg, "default") || !strings.Contains(errMsg, "secondary") {
		t.Fatalf("expected summary error mentioning both profiles, got %q", errMsg)
	}
	attempts, ok := res["fallback_attempts"].([]any)
	if !ok || len(attempts) != 2 {
		t.Fatalf("expected 2 fallback_attempts in --full, got %#v", res["fallback_attempts"])
	}

	// Verify audit record was written with attempts
	recs, err := readAudit(e.home)
	if err != nil || len(recs) != 1 {
		t.Fatalf("readAudit: err=%v len=%d", err, len(recs))
	}
	r := recs[0]
	if r.Status != "error" || r.Exit != ExitError || len(r.FallbackAttempts) != 2 {
		t.Fatalf("unexpected audit record: %#v", r)
	}
}

func TestFallbackFileIOErrorNeverFallsBack(t *testing.T) {
	e := newEnv(t, text("file content"))

	secLLM := &mockLLM{replies: []map[string]any{text("secondary must not be called")}}
	secSrv := httptest.NewServer(secLLM)
	defer secSrv.Close()

	if _, code := e.run("", "profile", "create", "secondary", "--base-url", secSrv.URL+"/v1", "--model", "sec-model"); code != ExitOK {
		t.Fatalf("create secondary failed: %d", code)
	}
	if _, code := e.run("", "profile", "edit", "default", "--fallback", "secondary"); code != ExitOK {
		t.Fatalf("edit default failed: %d", code)
	}

	// Point -o at an existing directory so writeFile fails with ExitIO
	dirOut := filepath.Join(e.work, "outdir")
	if err := os.MkdirAll(dirOut, 0o755); err != nil {
		t.Fatal(err)
	}
	_, code := e.run("", "-o", dirOut, "write something")
	if code != ExitIO {
		t.Fatalf("expected ExitIO (5), got %d", code)
	}
	if len(secLLM.reqs) != 0 {
		t.Fatalf("secondary must not be called on ExitIO, got %d calls", len(secLLM.reqs))
	}
}
