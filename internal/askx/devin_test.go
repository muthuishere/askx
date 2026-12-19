package askx

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	tn "github.com/muthuishere/toolnexus/golang"
)

/* ------------------------------ helpers ------------------------------ */

func devinFrame(t *testing.T, flags byte, payload []byte) []byte {
	t.Helper()
	head := make([]byte, 5)
	head[0] = flags
	binary.BigEndian.PutUint32(head[1:], uint32(len(payload)))
	return append(head, payload...)
}

func devinEnd(t *testing.T, body string) []byte {
	t.Helper()
	return devinFrame(t, 0x02, []byte(body))
}

func devinData(t *testing.T, fields ...func([]byte) []byte) []byte {
	t.Helper()
	var b []byte
	for _, f := range fields {
		b = f(b)
	}
	return devinFrame(t, 0x00, b)
}

func txt(s string) func([]byte) []byte {
	return func(b []byte) []byte { return pbString(b, 3, s) }
}

func callChunk(id, name, args string) func([]byte) []byte {
	return func(b []byte) []byte {
		var tc []byte
		if id != "" {
			tc = pbString(tc, 1, id)
		}
		if name != "" {
			tc = pbString(tc, 2, name)
		}
		if args != "" {
			tc = pbString(tc, 3, args)
		}
		return pbBytes(b, 6, tc)
	}
}

// devinMock starts a Connect-streaming stand-in for the Devin backend.
func devinMock(t *testing.T, handler func(reqBody []byte) http.HandlerFunc) (*devinClient, *[]byte) {
	t.Helper()
	var mu sync.Mutex
	var last []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		frames, err := devinEnvelopes(r.Body, false) // one request envelope
		if err != nil || len(frames) != 1 {
			http.Error(w, "bad request frame", http.StatusBadRequest)
			return
		}
		mu.Lock()
		last = frames[0].data
		mu.Unlock()
		w.Header().Set("content-type", "application/connect+proto")
		handler(frames[0].data)(w, r)
	}))
	t.Cleanup(srv.Close)
	return &devinClient{apiKey: "test-key", model: "gpt-6-sol-medium", baseURL: srv.URL, version: "3000.16.16", http: srv.Client()}, &last
}

/* ------------------------------- tests ------------------------------- */

func TestDevinBuildRequestToolLoop(t *testing.T) {
	d := &devinClient{apiKey: "KEY123", model: "gpt-6-sol-medium", version: "3000.16.16"}
	req := tn.InProcessRequest{
		Messages: []any{
			map[string]any{"role": "system", "content": "you are terse"},
			map[string]any{"role": "user", "content": "list files"},
			map[string]any{"role": "assistant", "content": "", "tool_calls": []any{
				map[string]any{"id": "call_1", "type": "function", "function": map[string]any{
					"name": "bash", "arguments": `{"command":"ls"}`,
				}},
			}},
			map[string]any{"role": "tool", "tool_call_id": "call_1", "content": "a.txt"},
		},
		Tools: []any{
			map[string]any{"type": "function", "function": map[string]any{
				"name": "bash", "description": "run a command",
				"parameters": map[string]any{"type": "object", "properties": map[string]any{}},
			}},
		},
		Body: map[string]any{"max_tokens": 4096},
	}
	raw, err := d.buildRequest(req)
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	top, err := pbRead(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}

	meta, err := pbRead(pbFirst(top, 1))
	if err != nil {
		t.Fatalf("metadata: %v", err)
	}
	if got := string(pbFirst(meta, 3)); got != "KEY123" {
		t.Fatalf("api_key = %q", got)
	}
	if got := string(pbFirst(meta, 7)); got != "3000.16.16" {
		t.Fatalf("metadata.7 (required) = %q", got)
	}
	if got := string(pbFirst(top, 2)); got != "you are terse" {
		t.Fatalf("system prompt = %q", got)
	}

	msgs := pbAll(top, 3)
	if len(msgs) != 3 {
		t.Fatalf("messages = %d, want 3 (system lifted out)", len(msgs))
	}
	wantSrc := []uint64{1, 2, 4}
	for i, m := range msgs {
		f, _ := pbRead(m)
		if f[1].num != 2 || f[1].u != wantSrc[i] {
			t.Fatalf("message %d source = %d, want %d", i, f[1].u, wantSrc[i])
		}
	}
	// assistant tool call
	asst, _ := pbRead(msgs[1])
	tc, _ := pbRead(pbFirst(asst, 6))
	if string(pbFirst(tc, 1)) != "call_1" || string(pbFirst(tc, 2)) != "bash" {
		t.Fatalf("tool call id/name wrong: %q %q", pbFirst(tc, 1), pbFirst(tc, 2))
	}
	// tool result linkage
	tr, _ := pbRead(msgs[2])
	if string(pbFirst(tr, 7)) != "call_1" {
		t.Fatalf("tool_call_id = %q", pbFirst(tr, 7))
	}

	if len(pbAll(top, 10)) != 1 {
		t.Fatalf("tools = %d", len(pbAll(top, 10)))
	}
	tool, _ := pbRead(pbFirst(top, 10))
	if string(pbFirst(tool, 1)) != "bash" || !strings.Contains(string(pbFirst(tool, 3)), `"type":"object"`) {
		t.Fatalf("tool def wrong: %q %q", pbFirst(tool, 1), pbFirst(tool, 3))
	}
	if got := string(pbFirst(top, 21)); got != "gpt-6-sol-medium" {
		t.Fatalf("model = %q", got)
	}
	// required constants: field 7 = 5, field 20 = 1
	var sawProto, sawFlag bool
	for _, f := range top {
		if f.num == 7 && f.u == 5 {
			sawProto = true
		}
		if f.num == 20 && f.u == 1 {
			sawFlag = true
		}
	}
	if !sawProto || !sawFlag {
		t.Fatalf("missing protocol constants (field7=%v field20=%v)", sawProto, sawFlag)
	}
	// config carries temperature/top_p doubles (mandatory)
	cfg, _ := pbRead(pbFirst(top, 8))
	var doubles int
	for _, f := range cfg {
		if f.wire == 1 {
			doubles++
		}
	}
	if doubles != 2 {
		t.Fatalf("config doubles = %d, want 2 (temperature, top_p)", doubles)
	}
}

func TestDevinGenerateStreamTextAndFragmentedToolCalls(t *testing.T) {
	d, _ := devinMock(t, func([]byte) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Write(devinData(t, txt("Hel"), txt("lo")))
			// fragments as the backend really sends them: the first carries
			// id+name, the rest carry only argument bytes
			w.Write(devinData(t, callChunk("call_a", "bash", `{"comm`)))
			w.Write(devinData(t, callChunk("", "", `and":`)))
			w.Write(devinData(t, callChunk("", "", `"ls"}`)))
			w.Write(devinData(t, callChunk("call_b", "read", `{}`)))
			w.Write(devinEnd(t, `{}`))
		}
	})

	var seen strings.Builder
	res, err := d.GenerateStream(context.Background(), tn.InProcessRequest{
		Messages: []any{map[string]any{"role": "user", "content": "hi"}},
	}, func(ev tn.StreamEvent) {
		if ev.Type == "text" {
			seen.WriteString(ev.Delta)
		}
	})
	if err != nil {
		t.Fatalf("GenerateStream: %v", err)
	}
	if res.Content != "Hello" || seen.String() != "Hello" {
		t.Fatalf("content = %q, streamed = %q", res.Content, seen.String())
	}
	if len(res.ToolCalls) != 2 {
		t.Fatalf("tool calls = %d, want 2", len(res.ToolCalls))
	}
	if res.ToolCalls[0].ID != "call_a" || res.ToolCalls[0].Name != "bash" {
		t.Fatalf("call 0 = %+v", res.ToolCalls[0])
	}
	if got := string(res.ToolCalls[0].Arguments.(json.RawMessage)); got != `{"command":"ls"}` {
		t.Fatalf("fragmented arguments = %q", got)
	}
	if res.ToolCalls[1].Name != "read" {
		t.Fatalf("call 1 = %+v", res.ToolCalls[1])
	}
}

func TestDevinGenerateStreamGzip(t *testing.T) {
	d, _ := devinMock(t, func([]byte) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("connect-content-encoding", "gzip")
			gz := func(flags byte, payload []byte) []byte {
				var buf bytes.Buffer
				zw := gzip.NewWriter(&buf)
				zw.Write(payload)
				zw.Close()
				return devinFrame(t, flags, buf.Bytes())
			}
			w.Write(gz(0x00, pbString(nil, 3, "zipped")))
			w.Write(gz(0x02, []byte(`{}`)))
		}
	})
	res, err := d.Generate(tn.InProcessRequest{
		Messages: []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if res.Content != "zipped" {
		t.Fatalf("content = %q", res.Content)
	}
}

func TestDevinStreamErrorIsTypedAndClassified(t *testing.T) {
	d, _ := devinMock(t, func([]byte) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Write(devinEnd(t, `{"error":{"code":"resource_exhausted","message":"slow down"}}`))
		}
	})
	_, err := d.Generate(tn.InProcessRequest{
		Messages: []any{map[string]any{"role": "user", "content": "hi"}},
	})
	var de *devinError
	if !errors.As(err, &de) || de.Code != "resource_exhausted" {
		t.Fatalf("err = %v", err)
	}
	if !devinRetryable(err) {
		t.Fatal("resource_exhausted must be retryable")
	}
	if devinRetryable(&devinError{Code: "permission_denied"}) {
		t.Fatal("permission_denied must not be retryable")
	}
}

func TestDevinCredentialsFromFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "credentials.toml")
	body := `windsurf_api_key = "$API_KEYtok"
api_server_url = "https://example.test"
`
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVIN_CREDENTIALS", p)
	t.Setenv("WINDSURF_API_KEY", "")
	t.Setenv("WINDSURF_API_SERVER_URL", "")

	key, host, err := loadDevinCredentials()
	if err != nil {
		t.Fatalf("loadDevinCredentials: %v", err)
	}
	if key != "$API_KEYtok" || host != "https://example.test" {
		t.Fatalf("key=%q host=%q", key, host)
	}

	d, err := newDevinClient(backend{Style: "devin"})
	if err != nil {
		t.Fatalf("newDevinClient: %v", err)
	}
	if d.baseURL != "https://example.test" || d.apiKey != "$API_KEYtok" {
		t.Fatalf("client = %+v", d)
	}
	if d.model != devinDefaultModel {
		t.Fatalf("default model = %q", d.model)
	}
}

func TestDevinProfileValidation(t *testing.T) {
	if !isAdapterStyle("devin") {
		t.Fatal("devin must be an adapter style (no url or model requirement)")
	}
	p := &Profile{Does: DoesText, Provider: "devin"}
	if err := checkProvider("d", p); err != nil {
		t.Fatalf("a devin profile must validate with no url, model or command: %v", err)
	}
}

// TestDevinLive is the only test that touches the network; opt in with
// ASKX_DEVIN_LIVE=1 (it spends real quota).
func TestDevinLive(t *testing.T) {
	if os.Getenv("ASKX_DEVIN_LIVE") != "1" {
		t.Skip("set ASKX_DEVIN_LIVE=1 to run the live Devin backend test")
	}
	d, err := newDevinClient(backend{Style: "devin"})
	if err != nil {
		t.Fatalf("newDevinClient: %v", err)
	}
	res, err := d.Generate(tn.InProcessRequest{
		Messages: []any{map[string]any{"role": "user", "content": "Reply with exactly: ASKX-DEVIN-LIVE"}},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if !strings.Contains(res.Content, "ASKX-DEVIN-LIVE") {
		t.Fatalf("content = %q", res.Content)
	}
}

// TestDevinWireContract pins the fields the backend actually rejects the call
// without. It exists so a refactor cannot silently drop one: the failure names
// the drifted field instead of surfacing as a remote "invalid_argument".
func TestDevinWireContract(t *testing.T) {
	d := &devinClient{apiKey: "KEY", model: "swe-2-1-medium", version: "3000.16.16"}
	raw, err := d.buildRequest(tn.InProcessRequest{
		Messages: []any{
			map[string]any{"role": "user", "content": "hi"},
			map[string]any{"role": "assistant", "content": "", "tool_calls": []any{
				map[string]any{"id": "call_1", "type": "function", "function": map[string]any{
					"name": "bash", "arguments": `{"command":"ls"}`,
				}},
			}},
			map[string]any{"role": "tool", "tool_call_id": "call_1", "content": "out"},
		},
		Tools: []any{map[string]any{"type": "function", "function": map[string]any{
			"name": "bash", "description": "run", "parameters": map[string]any{"type": "object"},
		}}},
	})
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	top, err := pbRead(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}

	require := func(ok bool, field, why string) {
		t.Helper()
		if !ok {
			t.Fatalf("wire contract drift: %s missing/wrong (%s)", field, why)
		}
	}

	// 1. metadata.api_key (the only auth) and metadata.7 (the server rejects a
	//    call without the client version duplicate).
	metaRaw := pbFirst(top, 1)
	require(len(metaRaw) > 0, "GetChatMessageRequest.metadata", "auth rides here")
	meta, _ := pbRead(metaRaw)
	require(string(pbFirst(meta, 3)) == "KEY", "metadata.3 api_key", "credential")
	require(string(pbFirst(meta, 7)) == "3000.16.16", "metadata.7 client_version", "server rejects the call without it")
	require(string(pbFirst(meta, 1)) == "devin-cli", "metadata.1 ide_name", "identifies the client")
	require(string(pbFirst(meta, 5)) != "", "metadata.5 os", "platform tag")

	// 2. protocol constants.
	var field7, field20 uint64
	for _, f := range top {
		switch f.num {
		case 7:
			field7 = f.u
		case 20:
			field20 = f.u
		}
	}
	require(field7 == 5, "request.7", "client protocol constant")
	require(field20 == 1, "request.20", "flag the server expects")

	// 3. model id.
	require(string(pbFirst(top, 21)) == "swe-2-1-medium", "request.21 model", "the call is routed by it")

	// 4. completion config: temperature (5) and top_p (8) are doubles and both
	//    are mandatory; a config without them is rejected as invalid_argument.
	cfgRaw := pbFirst(top, 8)
	require(len(cfgRaw) > 0, "request.8 completion_config", "mandatory")
	cfg, _ := pbRead(cfgRaw)
	var doubles int
	var temp, topP bool
	for _, f := range cfg {
		if f.wire != 1 || len(f.b) != 8 {
			continue
		}
		doubles++
		switch f.num {
		case 5:
			temp = true
		case 8:
			topP = true
		}
	}
	require(doubles == 2 && temp && topP, "completion_config.5 temperature + .8 top_p", "doubles; the server rejects the call without both")

	// 5. conversation: user source 1, assistant tool call on field 6, tool
	//    result source 4 + field 7 pointing back at the call id.
	msgs := pbAll(top, 3)
	require(len(msgs) == 3, "request.3 messages", "conversation")
	pbVar := func(fs []pbField, num int) uint64 {
		for _, f := range fs {
			if f.num == num {
				return f.u
			}
		}
		return 0
	}
	user, _ := pbRead(msgs[0])
	require(pbVar(user, 2) == 1, "message.source 1 (user)", "role mapping")
	asst, _ := pbRead(msgs[1])
	tcRaw := pbFirst(asst, 6)
	require(len(tcRaw) > 0, "message.6 tool_calls", "assistant tool call")
	tc, _ := pbRead(tcRaw)
	require(string(pbFirst(tc, 1)) == "call_1" && string(pbFirst(tc, 2)) == "bash" && string(pbFirst(tc, 3)) != "",
		"tool_call {1 id, 2 name, 3 arguments}", "round-trip of a previous turn")
	tool, _ := pbRead(msgs[2])
	require(pbVar(tool, 2) == 4 && string(pbFirst(tool, 7)) == "call_1", "message.source 4 + field 7 tool_call_id", "tool result linkage")

	// 6. tools ride on field 10 as {1 name, 2 description, 3 JSON schema}.
	tools := pbAll(top, 10)
	require(len(tools) == 1, "request.10 tools", "the model needs the schema")
	toolDef, _ := pbRead(tools[0])
	require(string(pbFirst(toolDef, 1)) == "bash", "tool.1 name", "tool definition")
	require(len(pbFirst(toolDef, 3)) > 0, "tool.3 parameters", "JSON schema string")
}
