package testkit

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// ACPOption is one choice offered in a permission request.
type ACPOption struct {
	ID string `json:"id"`
	// Kind is allow_once, allow_always, reject_once or reject_always.
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
}

// DefaultACPOptions are offered when an ACPPermission names none.
var DefaultACPOptions = []ACPOption{
	{ID: "allow", Kind: "allow_once", Name: "Allow"},
	{ID: "reject", Kind: "reject_once", Name: "Reject"},
}

// ACPPermission makes the agent send session/request_permission and wait for
// the client's answer before it replies. The answer is written to the log as
// {"type":"permission-answer","outcome":...,"optionId":...}.
type ACPPermission struct {
	ToolCallID string      `json:"tool_call_id,omitempty"`
	Options    []ACPOption `json:"options,omitempty"`
}

// ACPReply is what the agent does for one session/prompt.
type ACPReply struct {
	// Chunks are sent as agent_message_chunk updates, in order.
	Chunks []string `json:"chunks,omitempty"`
	// Permission, when set, is asked for first.
	Permission *ACPPermission `json:"permission,omitempty"`
	// StopReason is the prompt's stopReason. Empty: end_turn.
	StopReason string `json:"stop_reason,omitempty"`
	// Hang never answers the prompt. A session/cancel then ends it with
	// stopReason "cancelled".
	Hang bool `json:"hang,omitempty"`
	// DelayMS holds the answer back for this many milliseconds after the prompt was logged: a
	// turn that takes time, for a test that needs two calls to overlap.
	DelayMS int `json:"delay_ms,omitempty"`
}

// ACPScript scripts a mock ACP agent that runs as a child process.
type ACPScript struct {
	// Turns answers the successive session/prompt requests; the last repeats.
	Turns []ACPReply `json:"turns"`
	// Log is an NDJSON file the agent appends to: every prompt it receives
	// ({"type":"prompt","n":1,"text":...}), every permission answer, every
	// session/cancel and every session/set_mode, set_config_option and
	// set_model with its params. Read it with ReadLog.
	Log string `json:"log,omitempty"`
	// Env names environment variables to record with every prompt, as {"env":{...}}, to
	// prove what the agent process inherited (for example ASKX_RUN_ID).
	Env []string `json:"env,omitempty"`
	// Files names environment variables that hold the path of a file. Every prompt is logged with
	// {"files":{NAME: content}}, the content when the prompt arrived ("" for a variable that is not
	// set or a file that is not there): to prove what a file kept for the process held at that time.
	Files []string `json:"files,omitempty"`
	// NoModes makes session/set_mode fail with "method not found", as a real agent that lists
	// no modes does (OpenCode, Freehand and Grok on 2026-12-19). The call is still logged.
	NoModes bool `json:"no_modes,omitempty"`
}

// Proc is the command line that starts this agent.
func (s ACPScript) Proc(t testing.TB) Proc { return self(t, "acp", s) }

// Config turns the script into the engine's configuration.
func (s ACPScript) Config() ACPConfig {
	return ACPConfig{Log: s.Log, Env: s.Env, Files: s.Files, NoModes: s.NoModes, Reply: func(n int, _ string) ACPReply {
		if len(s.Turns) == 0 {
			return ACPReply{}
		}
		i := n - 1
		if i >= len(s.Turns) {
			i = len(s.Turns) - 1
		}
		return s.Turns[i]
	}}
}

// ACPConfig drives ServeACP. Reply may look at the prompt text, which a JSON
// script cannot; use it from a helper that runs inside the child process.
type ACPConfig struct {
	// Reply answers the n-th (1-based) session/prompt, whose text blocks
	// joined together are prompt.
	Reply func(n int, prompt string) ACPReply
	// Log is the NDJSON log path; empty logs nothing.
	Log string
	// Env names environment variables to record with every prompt.
	Env []string
	// Files names environment variables that hold a file path; see ACPScript.Files.
	Files []string
	// NoModes: see ACPScript.NoModes.
	NoModes bool
}

type rpcMsg struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
}

// ServeACP plays a minimal ACP agent over JSON-RPC 2.0, one object per line,
// until in is closed. It implements initialize, session/new, session/set_mode,
// session/set_config_option, session/set_model, session/prompt and
// session/cancel, which is what the ToolNexus ACP client uses.
func ServeACP(in io.Reader, out io.Writer, cfg ACPConfig) {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(out)
	const sessionID = "mock-sess-1"

	next := func() (rpcMsg, bool) {
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var m rpcMsg
			if json.Unmarshal([]byte(line), &m) == nil {
				return m, true
			}
		}
		return rpcMsg{}, false
	}
	respond := func(id json.RawMessage, result any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}

	prompts := 0
	var hung json.RawMessage // the prompt id a Hang reply left unanswered
	for {
		msg, ok := next()
		if !ok {
			return
		}
		switch msg.Method {
		case "initialize":
			respond(msg.ID, map[string]any{"protocolVersion": 1,
				"agentCapabilities": map[string]any{"promptCapabilities": map[string]any{}}})
		case "session/new":
			respond(msg.ID, map[string]any{"sessionId": sessionID})
		case "session/set_mode", "session/set_config_option", "session/set_model":
			appendLine(cfg.Log, map[string]any{"type": msg.Method, "params": msg.Params})
			if msg.Method == "session/set_mode" && cfg.NoModes {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID,
					"error": map[string]any{"code": -32601, "message": "Method not found"}})
				continue
			}
			respond(msg.ID, map[string]any{})
		case "session/cancel":
			appendLine(cfg.Log, map[string]any{"type": "session/cancel", "hasId": len(msg.ID) > 0})
			if hung != nil {
				respond(hung, map[string]any{"stopReason": "cancelled"})
				hung = nil
			}
		case "session/prompt":
			prompts++
			var p struct {
				Prompt []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			var sb strings.Builder
			for _, b := range p.Prompt {
				sb.WriteString(b.Text)
			}
			line := map[string]any{"type": "prompt", "n": prompts, "pid": os.Getpid(), "text": sb.String()}
			if len(cfg.Env) > 0 {
				env := map[string]string{}
				for _, k := range cfg.Env {
					env[k] = os.Getenv(k)
				}
				line["env"] = env
			}
			if len(cfg.Files) > 0 {
				line["files"] = readEnvFiles(cfg.Files)
			}
			appendLine(cfg.Log, line)
			r := cfg.Reply(prompts, sb.String())
			if r.Hang {
				hung = msg.ID
				continue
			}
			if r.DelayMS > 0 {
				time.Sleep(time.Duration(r.DelayMS) * time.Millisecond)
			}
			if r.Permission != nil {
				askPermission(enc, next, cfg.Log, sessionID, prompts, r.Permission)
			}
			for _, c := range r.Chunks {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"sessionId": sessionID,
					"update": map[string]any{"sessionUpdate": "agent_message_chunk",
						"content": map[string]any{"type": "text", "text": c}},
				}})
			}
			stop := r.StopReason
			if stop == "" {
				stop = "end_turn"
			}
			respond(msg.ID, map[string]any{"stopReason": stop})
		}
	}
}

// askPermission sends session/request_permission and logs the client's answer.
func askPermission(enc *json.Encoder, next func() (rpcMsg, bool), log, sessionID string, n int, perm *ACPPermission) {
	opts := perm.Options
	if len(opts) == 0 {
		opts = DefaultACPOptions
	}
	wire := make([]any, len(opts))
	for i, o := range opts {
		wire[i] = map[string]any{"optionId": o.ID, "name": o.Name, "kind": o.Kind}
	}
	callID := perm.ToolCallID
	if callID == "" {
		callID = fmt.Sprintf("tool-%d", n)
	}
	id := fmt.Sprintf("perm-%d", n)
	_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": "session/request_permission", "params": map[string]any{
		"sessionId": sessionID,
		"toolCall":  map[string]any{"toolCallId": callID, "title": "mock tool", "kind": "execute", "status": "pending"},
		"options":   wire,
	}})
	want := fmt.Sprintf("%q", id)
	for {
		m, ok := next()
		if !ok {
			return
		}
		if m.Method != "" || string(m.ID) != want {
			if m.Method == "session/cancel" {
				appendLine(log, map[string]any{"type": "session/cancel", "hasId": len(m.ID) > 0})
			}
			continue
		}
		var res struct {
			Outcome struct {
				Outcome  string `json:"outcome"`
				OptionID string `json:"optionId"`
			} `json:"outcome"`
		}
		_ = json.Unmarshal(m.Result, &res)
		appendLine(log, map[string]any{"type": "permission-answer", "outcome": res.Outcome.Outcome, "optionId": res.Outcome.OptionID})
		return
	}
}

// readEnvFiles reads, for each variable named, the file its value is the path of.
func readEnvFiles(names []string) map[string]string {
	out := map[string]string{}
	for _, k := range names {
		out[k] = ""
		if p := os.Getenv(k); p != "" {
			if b, err := os.ReadFile(p); err == nil {
				out[k] = string(b)
			}
		}
	}
	return out
}

// appendLine appends v as one JSON line to path, in a single write so that
// concurrent helpers do not interleave. An empty path does nothing.
func appendLine(path string, v map[string]any) {
	if path == "" {
		return
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(raw, '\n'))
}

// ReadLog reads a helper's NDJSON log. A log that was never written is empty.
func ReadLog(t testing.TB, path string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("testkit: read log: %v", err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("testkit: bad log line %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}
