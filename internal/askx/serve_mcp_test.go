package askx

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// Layer 2, the MCP half of the Server group (docs/SPEC.md sections 11 and 16.12): POST /mcp
// offers every agent as a tool, in plain Streamable HTTP, one JSON answer to each request.

// rpc sends one request to POST /mcp and returns the message that answers it.
func (s *served) rpc(method string, params any) map[string]any {
	s.e.t.Helper()
	body := map[string]any{"jsonrpc": "2.0", "id": 7, "method": method}
	if params != nil {
		body["params"] = params
	}
	a := s.post("/mcp", body)
	if a.status != http.StatusOK {
		s.e.t.Fatalf("%s: HTTP %d: %s", method, a.status, a.body)
	}
	m := a.object(s.e.t)
	if m["jsonrpc"] != "2.0" || m["id"] != float64(7) {
		s.e.t.Fatalf("%s: an answer carries the version and the id of its request: %s", method, a.body)
	}
	return m
}

// toolCall is tools/call; it returns the result of the tool.
func (s *served) toolCall(name string, args map[string]any) map[string]any {
	s.e.t.Helper()
	m := s.rpc("tools/call", map[string]any{"name": name, "arguments": args})
	res, _ := m["result"].(map[string]any)
	if m["error"] != nil || res == nil {
		s.e.t.Fatalf("%s: a protocol error: %v", name, m)
	}
	return res
}

// toolText is the text a tool result holds.
func toolText(t *testing.T, res map[string]any) string {
	t.Helper()
	blocks, _ := res["content"].([]any)
	if len(blocks) != 1 {
		t.Fatalf("a result holds one block of text: %v", res)
	}
	b, _ := blocks[0].(map[string]any)
	if b["type"] != "text" {
		t.Fatalf("%v", b)
	}
	s, _ := b["text"].(string)
	return s
}

func rpcErrorCode(m map[string]any) float64 {
	e, _ := m["error"].(map[string]any)
	c, _ := e["code"].(float64)
	return c
}

func TestS11_MCP_InitializeNamesTheServerAndPingAnswers(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	s := e.serve()
	for _, c := range []struct{ asks, gets string }{
		{"2025-06-18", "2025-06-18"}, {"2025-03-26", "2025-03-26"}, {"2024-11-05", "2024-11-05"}, {"1999-01-01", "2025-06-18"}, {"", "2025-06-18"},
	} {
		m := s.rpc("initialize", map[string]any{"protocolVersion": c.asks, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "1"}})
		res, _ := m["result"].(map[string]any)
		info, _ := res["serverInfo"].(map[string]any)
		caps, _ := res["capabilities"].(map[string]any)
		if res["protocolVersion"] != c.gets || info["name"] != "askx" || info["version"] != Version || caps["tools"] == nil || len(caps) != 1 {
			t.Errorf("version %q: %v", c.asks, m)
		}
	}
	if m := s.rpc("ping", nil); fmt.Sprint(m["result"]) != "map[]" || m["error"] != nil {
		t.Errorf("ping: %v", m)
	}
	note := s.post("/mcp", map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	if note.status != http.StatusAccepted || len(note.body) != 0 {
		t.Errorf("a notification is accepted and not answered: HTTP %d %q", note.status, note.body)
	}
}

func TestS11_MCP_EveryAgentIsATool(t *testing.T) {
	e, _ := decideEnv(t, yesNo(0.9))
	e.mock("m", testkit.OpenAI, say("x"))
	e.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, price: {unit: 0.04}}")
	e.globalAgent("writer", agentFile("does: text\ndescription: Writes tersely\nprofile: m", "You write."))
	e.projectAgent("gate", agentFile("does: decision\ndescription: Is it safe?\nprofile: g", "You judge."))
	e.globalAgent("diagram", agentFile("does: image\ndescription: Draws\nprofile: pic", "Draw."))
	e.globalAgent("broken", agentFile("does: text\ndescription: Points nowhere\nprofile: nope", "x"))
	s := e.serve()
	m := s.rpc("tools/list", nil)
	res, _ := m["result"].(map[string]any)
	list, _ := res["tools"].([]any)
	tools := map[string]map[string]any{}
	var names []string
	for _, x := range list {
		tool, _ := x.(map[string]any)
		names = append(names, fmt.Sprint(tool["name"]))
		tools[fmt.Sprint(tool["name"])] = tool
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "askx_gate,askx_writer" {
		t.Fatalf("one tool for each agent that can be called, named askx_<agent>: %v", names)
	}
	propsOf := func(name string) map[string]any {
		schema, _ := tools[name]["inputSchema"].(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		if schema["type"] != "object" || fmt.Sprint(schema["required"]) != "[prompt]" || schema["additionalProperties"] != false {
			t.Errorf("%s: %v", name, schema)
		}
		return props
	}
	if tools["askx_writer"]["description"] != "Writes tersely" || tools["askx_gate"]["description"] != "Is it safe?" {
		t.Errorf("the description of the tool is the agent's: %v", tools)
	}
	writer, gate := propsOf("askx_writer"), propsOf("askx_gate")
	for _, k := range []string{"prompt", "files", "schema", "tools", "budget", "session"} {
		if writer[k] == nil {
			t.Errorf("a text agent takes %s: %v", k, writer)
		}
	}
	for _, k := range []string{"prompt", "files", "pick", "rank", "filter"} {
		if gate[k] == nil {
			t.Errorf("a decision agent takes %s: %v", k, gate)
		}
	}
	if writer["pick"] != nil || gate["schema"] != nil || gate["session"] != nil || gate["budget"] != nil || gate["tools"] != nil {
		t.Errorf("a tool takes what its agent takes: %v and %v", writer, gate)
	}
	// the list is read when it is asked for
	e.globalAgent("late", agentFile("does: text\ndescription: Added later\nprofile: m", "You write."))
	res, _ = s.rpc("tools/list", nil)["result"].(map[string]any)
	if list, _ := res["tools"].([]any); len(list) != 3 {
		t.Errorf("an agent added while the server runs is a tool: %v", list)
	}
}

func TestS11_MCP_ACallRunsTheAgentAsARequestWould(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("terse answer"), say(`{"name":"askx","count":3}`), say("remembered"), say("which one?"))
	e.globalAgent("writer", agentFile("does: text\ndescription: Writes tersely\nprofile: m", "You write tersely."))
	e.writeFile("notes.md", "the launch is on Friday")
	s := e.serve()

	res := s.toolCall("askx_writer", map[string]any{"prompt": "hi", "files": []string{"notes.md"}})
	if toolText(t, res) != "terse answer" || res["isError"] != false || res["structuredContent"] != nil {
		t.Fatalf("%v", res)
	}
	if text := llm.Last().LastUserText(); !strings.Contains(text, "the launch is on Friday") || !strings.Contains(ownSystem(llm.Last().System()), "You write tersely.") {
		t.Fatalf("the files and the agent's body reach the model: %q", text)
	}
	if rec := e.lastAudit(); rec.Agent != "writer" || rec.Exit != 0 || rec.Status != StatusOK {
		t.Fatalf("a tool call is a call like any other, and it is audited as one: %+v", rec)
	}

	res = s.toolCall("askx_writer", map[string]any{"prompt": "extract", "schema": json.RawMessage(nameCountSchema)})
	sc, _ := res["structuredContent"].(map[string]any)
	if res["isError"] != false || sc["name"] != "askx" || sc["count"] != float64(3) {
		t.Fatalf("a schema gives structured content: %v", res)
	}

	s.toolCall("askx_writer", map[string]any{"prompt": "remember 42", "session": "mcp1"})
	s.toolCall("askx_writer", map[string]any{"prompt": "what?", "session": "mcp1"})
	if b, _ := json.Marshal(llm.Last().Messages()); !strings.Contains(string(b), "remember 42") {
		t.Fatalf("a session continues over MCP too: %s", b)
	}
}

func TestS11_MCP_ACallThatDidNotSucceedIsAnErrorResultAndAProtocolErrorIsNot(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, testkit.Turn{Status: 400, Error: "model says no"})
	e.globalAgent("writer", agentFile("does: text\ndescription: Writes\nprofile: m", "You write."))
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("TOP SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := e.serve()
	res := s.toolCall("askx_writer", map[string]any{"prompt": "hi"})
	if res["isError"] != true || !strings.Contains(toolText(t, res), "model says no") {
		t.Fatalf("a failed call is a result with isError: %v", res)
	}
	hits := llm.Hits()
	for _, c := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"a file outside the working directory", map[string]any{"prompt": "hi", "files": []string{outside}}, "outside the working directory"},
		{"a tools mode above the server's", map[string]any{"prompt": "hi", "tools": "freehand"}, "would raise the server's tools mode"},
		{"a budget above the server's", map[string]any{"prompt": "hi", "budget": "none"}, "would raise the server's budget"},
	} {
		res := s.toolCall("askx_writer", c.args)
		if res["isError"] != true || !strings.Contains(toolText(t, res), c.want) {
			t.Errorf("%s: %v", c.name, res)
		}
	}
	if llm.Hits() != hits {
		t.Fatal("what was refused asked the model nothing")
	}
}

func TestS11_MCP_ADecisionAgentAnswersAsADecisionDoes(t *testing.T) {
	var p atomic.Value
	p.Store(0.93)
	e, _ := decideEnv(t, func(req testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		if req.Questions[qPick] != nil {
			return map[string]testkit.Answer{qPick: testkit.Choice("green", map[string]float64{"red": 0.05, "green": 0.95}, 0.95)}, 0
		}
		return map[string]testkit.Answer{qAnswer: testkit.Noul(p.Load().(float64))}, 0
	})
	e.globalAgent("gate", agentFile("does: decision\ndescription: Is it safe?\nprofile: g", "You judge."))
	s := e.serve()
	for _, c := range []struct {
		p    float64
		text string
	}{{0.93, "yes"}, {0.05, "no"}, {0.5, "unsure"}} {
		p.Store(c.p)
		res := s.toolCall("askx_gate", map[string]any{"prompt": "is it safe?"})
		sc, _ := res["structuredContent"].(map[string]any)
		if toolText(t, res) != c.text || res["isError"] != false || sc["answer"] != c.text {
			t.Errorf("p %v: no and unsure are answers, not errors: %v", c.p, res)
		}
	}
	res := s.toolCall("askx_gate", map[string]any{"prompt": "which colour is grass?", "pick": []string{"red", "green"}})
	if toolText(t, res) != "green" || res["isError"] != false {
		t.Errorf("pick: %v", res)
	}
	if rec := e.lastAudit(); rec.Agent != "gate" || rec.Type != DoesDecision {
		t.Fatalf("%+v", rec)
	}
}

func TestS11_MCP_AMessageThatIsNotACallOfAToolIsAProtocolError(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("never"))
	e.globalAgent("writer", agentFile("does: text\ndescription: Writes\nprofile: m", "You write."))
	s := e.serve()
	for _, c := range []struct {
		name   string
		method string
		params any
		code   float64
	}{
		{"a tool that is not there", "tools/call", map[string]any{"name": "askx_nobody", "arguments": map[string]any{"prompt": "hi"}}, -32602},
		{"a name that is not an askx tool", "tools/call", map[string]any{"name": "writer", "arguments": map[string]any{"prompt": "hi"}}, -32602},
		{"no name", "tools/call", map[string]any{"arguments": map[string]any{"prompt": "hi"}}, -32602},
		{"an argument the tool does not take", "tools/call", map[string]any{"name": "askx_writer", "arguments": map[string]any{"prompt": "hi", "approve": "bypass"}}, -32602},
		{"an argument of the wrong type", "tools/call", map[string]any{"name": "askx_writer", "arguments": map[string]any{"prompt": 7}}, -32602},
		{"a method the server has not", "resources/list", nil, -32601},
		{"a method nobody has", "no/such", nil, -32601},
	} {
		if m := s.rpc(c.method, c.params); rpcErrorCode(m) != c.code || m["result"] != nil {
			t.Errorf("%s: %v", c.name, m)
		}
	}
	if a := s.post("/mcp", map[string]any{"jsonrpc": "1.0", "id": 7, "method": "ping"}); a.status != http.StatusOK || rpcErrorCode(a.object(t)) != -32600 {
		t.Errorf("a message that is not JSON-RPC 2.0: %s", a.body)
	}
	if a := s.post("/mcp", "not json"); a.status != http.StatusBadRequest || rpcErrorCode(a.object(t)) != -32700 {
		t.Errorf("a body that is not JSON: HTTP %d %s", a.status, a.body)
	}
	if llm.Hits() != 0 {
		t.Fatal("none of these is a call")
	}
}

// The Streamable HTTP transport asks both of a server: a web page of another site is refused even
// with the token (403), and so is a protocol version the server does not speak (400).
func TestS11_MCP_AForeignOriginAndAnUnknownVersionAreRefused(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	e.globalAgent("writer", agentFile("does: text\ndescription: Writes\nprofile: m", "You write."))
	s := e.serve()
	for _, c := range []struct {
		header, value string
		status        int
	}{
		{"Origin", "https://evil.example", http.StatusForbidden},
		{"Origin", "http://127.0.0.1.evil.example", http.StatusForbidden},
		{"Origin", "http://localhost.evil.example:7711", http.StatusForbidden},
		{"Origin", "null", http.StatusForbidden},
		{"Origin", "http://localhost:6274", http.StatusOK},
		{"Origin", "http://127.0.0.1:7711", http.StatusOK},
		{"Origin", "http://[::1]:7711", http.StatusOK},
		{"MCP-Protocol-Version", "1999-01-01", http.StatusBadRequest},
		{"MCP-Protocol-Version", "2026-07-28", http.StatusBadRequest},
		{"MCP-Protocol-Version", "2025-06-18", http.StatusOK},
		{"MCP-Protocol-Version", "2024-11-05", http.StatusOK},
	} {
		req, err := http.NewRequest("POST", s.url+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"askx_writer","arguments":{"prompt":"hi"}}}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+serveToken)
		req.Header.Set(c.header, c.value)
		hits := llm.Hits()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		err = json.NewDecoder(resp.Body).Decode(&m)
		resp.Body.Close()
		if err != nil || resp.StatusCode != c.status {
			t.Errorf("%s %q: HTTP %d, want %d: %v %v", c.header, c.value, resp.StatusCode, c.status, m, err)
		}
		if c.status != http.StatusOK && (rpcErrorCode(m) != rpcInvalidRequest || llm.Hits() != hits) {
			t.Errorf("%s %q: what is refused starts no call: %v", c.header, c.value, m)
		}
	}
}

// initialize is where the version is agreed, so a version header that is not served does not stop
// it, alone or in a batch. Anything else under that header is refused, and told what is served.
func TestS11_MCP_InitializeIsAnsweredWhateverTheVersionHeader(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("never"))
	e.globalAgent("writer", agentFile("does: text\ndescription: Writes\nprofile: m", "You write."))
	s := e.serve()
	post := func(version, body string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest("POST", s.url+"/mcp", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+serveToken)
		req.Header.Set("MCP-Protocol-Version", version)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, b
	}
	const (
		call = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"askx_writer","arguments":{"prompt":"hi"}}}`
		note = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	)
	for _, v := range []string{"2025-11-25", "2026-07-28"} {
		initialize := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":%q,"capabilities":{}}}`, v)
		agreed := func(m map[string]any) bool {
			res, _ := m["result"].(map[string]any)
			return m["id"] == float64(1) && res["protocolVersion"] == mcpLatest
		}
		refused := func(m map[string]any, id any) bool {
			er, _ := m["error"].(map[string]any)
			msg, _ := er["message"].(string)
			return m["id"] == id && rpcErrorCode(m) == rpcInvalidRequest && strings.Contains(msg, "2025-06-18, 2025-03-26, 2024-11-05")
		}

		var m map[string]any
		if code, b := post(v, initialize); code != http.StatusOK || json.Unmarshal(b, &m) != nil || !agreed(m) {
			t.Errorf("%s: initialize alone: HTTP %d %s", v, code, b)
		}
		var list []map[string]any
		if code, b := post(v, "["+initialize+","+note+","+call+"]"); code != http.StatusOK || json.Unmarshal(b, &list) != nil || len(list) != 2 || !agreed(list[0]) || !refused(list[1], float64(2)) {
			t.Errorf("%s: in a batch initialize is answered and the call beside it is refused: HTTP %d %s", v, code, b)
		}
		m = nil
		if code, b := post(v, call); code != http.StatusBadRequest || json.Unmarshal(b, &m) != nil || !refused(m, float64(2)) {
			t.Errorf("%s: a call alone: HTTP %d %s", v, code, b)
		}
		m = nil
		if code, b := post(v, "["+call+"]"); code != http.StatusBadRequest || json.Unmarshal(b, &m) != nil || !refused(m, nil) {
			t.Errorf("%s: a batch with no initialize: HTTP %d %s", v, code, b)
		}
	}
	if llm.Hits() != 0 {
		t.Fatal("a call that is refused asks the model nothing")
	}
}

func TestS11_MCP_ABatchIsAnsweredAndNotificationsAreNot(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	s := e.serve()
	a := s.post("/mcp", `[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/initialized"},{"jsonrpc":"2.0","id":"two","method":"tools/list"}]`)
	var answers []map[string]any
	if err := json.Unmarshal(a.body, &answers); err != nil || a.status != http.StatusOK || len(answers) != 2 {
		t.Fatalf("a batch is answered with the answers of its requests: HTTP %d %s", a.status, a.body)
	}
	if answers[0]["id"] != float64(1) || answers[1]["id"] != "two" {
		t.Fatalf("%v", answers)
	}
	if n := s.post("/mcp", `[{"jsonrpc":"2.0","method":"notifications/initialized"}]`); n.status != http.StatusAccepted || len(n.body) != 0 {
		t.Errorf("a batch of notifications gets no answer: HTTP %d %q", n.status, n.body)
	}
	if n := s.post("/mcp", `{"jsonrpc":"2.0","id":3,"result":{}}`); n.status != http.StatusAccepted {
		t.Errorf("an answer to something the server never asked is not answered: HTTP %d %q", n.status, n.body)
	}
	if n := s.post("/mcp", `[]`); n.status != http.StatusBadRequest {
		t.Errorf("an empty batch: HTTP %d", n.status)
	}
}
