package testkit_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// Layer 1, ACP (docs/SPEC-NEXT.md sections 9 and 15). askx leaves ACP agents in
// bypass and answers their permission requests with allow; these tests pin
// what ToolNexus does with a permission request when askx sets no handler.

func loadACP(t *testing.T, s testkit.ACPScript, tweak func(*tn.ACPOptions)) *tn.ACPClient {
	t.Helper()
	proc := s.Proc(t)
	o := tn.ACPOptions{
		Command: proc.Command, Args: proc.Args, Env: proc.EnvList(), Cwd: t.TempDir(),
		PermissionTimeout: 5 * time.Second, RequestTimeout: 5 * time.Second,
	}
	if tweak != nil {
		tweak(&o)
	}
	c, err := tn.LoadACP(bg(), o)
	if err != nil {
		t.Fatalf("LoadACP: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func askACP(t *testing.T, c *tn.ACPClient, text string) string {
	t.Helper()
	resp, err := c.Generate(tn.InProcessRequest{Messages: []any{map[string]any{"role": "user", "content": text}}})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	return resp.Content
}

// permissionAnswer returns the outcome and option the agent saw the client
// choose for its one permission request.
func permissionAnswer(t *testing.T, log string) (outcome, option string) {
	t.Helper()
	for _, ev := range testkit.ReadLog(t, log) {
		if ev["type"] == "permission-answer" {
			o, _ := ev["outcome"].(string)
			id, _ := ev["optionId"].(string)
			return o, id
		}
	}
	t.Fatal("the agent never saw an answer to its permission request")
	return "", ""
}

// An ACP permission request is auto-allowed when no handler is set.
func TestS15_ACP_PermissionAutoAllowedWithoutHandler(t *testing.T) {
	ask := func(t *testing.T, options []testkit.ACPOption, handler func(context.Context, json.RawMessage) (string, error)) (string, string) {
		t.Helper()
		log := filepath.Join(t.TempDir(), "acp.ndjson")
		c := loadACP(t, testkit.ACPScript{
			Turns: []testkit.ACPReply{{Permission: &testkit.ACPPermission{Options: options}, Chunks: []string{"all done"}}},
			Log:   log,
		}, func(o *tn.ACPOptions) { o.OnPermission = handler })
		if got := askACP(t, c, "do it"); got != "all done" {
			t.Fatalf("the turn must complete after the permission request, got %q", got)
		}
		_ = c.Close()
		return permissionAnswer(t, log)
	}

	t.Run("default options", func(t *testing.T) {
		if o, id := ask(t, nil, nil); o != "selected" || id != "allow" {
			t.Fatalf("answer = %s/%s", o, id)
		}
	})
	t.Run("first allow-kind option, whatever its position", func(t *testing.T) {
		o, id := ask(t, []testkit.ACPOption{
			{ID: "no", Kind: "reject_once"},
			{ID: "always", Kind: "allow_always"},
			{ID: "once", Kind: "allow_once"},
		}, nil)
		if o != "selected" || id != "always" {
			t.Fatalf("answer = %s/%s", o, id)
		}
	})
	t.Run("no allow option cancels", func(t *testing.T) {
		if o, _ := ask(t, []testkit.ACPOption{{ID: "no", Kind: "reject_once"}}, nil); o != "cancelled" {
			t.Fatalf("outcome = %s", o)
		}
	})
	t.Run("a handler overrides the default", func(t *testing.T) {
		var got json.RawMessage
		o, id := ask(t, nil, func(_ context.Context, p json.RawMessage) (string, error) { got = p; return "reject", nil })
		if o != "selected" || id != "reject" {
			t.Fatalf("answer = %s/%s", o, id)
		}
		if len(got) == 0 {
			t.Fatal("the handler was not given the request")
		}
	})
	t.Run("a failing handler rejects", func(t *testing.T) {
		o, id := ask(t, nil, func(context.Context, json.RawMessage) (string, error) { return "", errors.New("no") })
		if o != "selected" || id != "reject" {
			t.Fatalf("answer = %s/%s", o, id)
		}
	})
}

// askx starts an ACP session in a named mode ("bypass") with session/set_mode.
func TestS15_ACP_ModeIsSetOnTheSession(t *testing.T) {
	log := filepath.Join(t.TempDir(), "acp.ndjson")
	c := loadACP(t, testkit.ACPScript{Turns: []testkit.ACPReply{{Chunks: []string{"ok"}}}, Log: log},
		func(o *tn.ACPOptions) { o.Mode = "bypass" })
	_ = askACP(t, c, "hi")
	_ = c.Close()
	var saw bool
	for _, ev := range testkit.ReadLog(t, log) {
		if ev["type"] != "session/set_mode" {
			continue
		}
		p, _ := ev["params"].(map[string]any)
		saw = p["modeId"] == "bypass"
	}
	if !saw {
		t.Fatalf("session/set_mode with modeId bypass not seen: %v", testkit.ReadLog(t, log))
	}
}
