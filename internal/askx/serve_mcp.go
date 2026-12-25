package askx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// The MCP side of askx serve (spec section 11 and 16.12): POST /mcp speaks JSON-RPC over HTTP,
// the Streamable HTTP transport in its plain form (one JSON answer to each request, no stream and
// no session), and offers one tool for each agent, named askx_<agent>.

const (
	mcpLatest     = "2025-06-18"
	mcpToolPrefix = "askx_"
	mcpNameMax    = 64
)

var mcpVersions = map[string]bool{"2025-06-18": true, "2025-03-26": true, "2024-11-05": true}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

const (
	rpcParse          = -32700
	rpcInvalidRequest = -32600
	rpcNoMethod       = -32601
	rpcInvalidParams  = -32602
)

func rpcFail(id json.RawMessage, code int, format string, a ...any) *rpcResponse {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: fmt.Sprintf(format, a...)}}
}

// localOrigin says whether a request may come from where its Origin header says. A program sends
// none. A web page always does, and only a page this machine serves is let through: the transport
// asks for this check, so that a site whose name is made to resolve to this machine is refused.
func localOrigin(origin string) bool {
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return strings.EqualFold(u.Hostname(), "localhost") || ip != nil && ip.IsLoopback()
}

// versionProblem says why a request that names this protocol version is not served, or nothing. A
// client that names none is one from before the header, and is served. The code of the answer is a
// plain -32600 on purpose: the version error of 2026-07-28 tells a client not to fall back to
// initialize, and every version served here starts with it.
func versionProblem(v string) string {
	if v == "" || mcpVersions[v] {
		return ""
	}
	served := slices.Sorted(maps.Keys(mcpVersions))
	slices.Reverse(served)
	return fmt.Sprintf("MCP-Protocol-Version %q is not served: start with initialize and use one of %s", v, strings.Join(served, ", "))
}

// isInitialize: initialize is where a version is agreed, so it is answered whatever the header says.
func isInitialize(q rpcRequest) bool { return q.Method == "initialize" }

func (s *server) handleMCP(w http.ResponseWriter, r *http.Request) {
	if !localOrigin(r.Header.Get("Origin")) {
		writeJSON(w, http.StatusForbidden, rpcFail(nil, rpcInvalidRequest, "a request from another origin is not served"))
		return
	}
	b, ok := readBody(w, r)
	if !ok {
		return
	}
	badVersion := versionProblem(r.Header.Get("MCP-Protocol-Version"))
	t := bytes.TrimSpace(b)
	if len(t) > 0 && t[0] == '[' { // a batch
		var reqs []rpcRequest
		if err := json.Unmarshal(t, &reqs); err != nil || len(reqs) == 0 {
			writeJSON(w, http.StatusBadRequest, rpcFail(nil, rpcParse, "not a JSON-RPC batch"))
			return
		}
		if badVersion != "" && !slices.ContainsFunc(reqs, isInitialize) {
			writeJSON(w, http.StatusBadRequest, rpcFail(nil, rpcInvalidRequest, "%s", badVersion))
			return
		}
		resps := []*rpcResponse{}
		for _, q := range reqs {
			if badVersion != "" && !isInitialize(q) { // initialize is answered, what came with it is not run
				if q.Method != "" && len(q.ID) > 0 {
					resps = append(resps, rpcFail(q.ID, rpcInvalidRequest, "%s", badVersion))
				}
				continue
			}
			if resp := s.rpc(r.Context(), q); resp != nil {
				resps = append(resps, resp)
			}
		}
		if len(resps) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, http.StatusOK, resps)
		return
	}
	var q rpcRequest
	if err := json.Unmarshal(t, &q); err != nil {
		writeJSON(w, http.StatusBadRequest, rpcFail(nil, rpcParse, "not JSON-RPC: %v", err))
		return
	}
	if badVersion != "" && !isInitialize(q) {
		writeJSON(w, http.StatusBadRequest, rpcFail(q.ID, rpcInvalidRequest, "%s", badVersion))
		return
	}
	resp := s.rpc(r.Context(), q)
	if resp == nil { // a notification, or an answer to something the server never asked
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// rpc answers one message; it returns nil for one that wants no answer.
func (s *server) rpc(ctx context.Context, q rpcRequest) *rpcResponse {
	if q.Method == "" { // a response, not a request
		return nil
	}
	notification := len(q.ID) == 0
	if q.JSONRPC != "2.0" {
		if notification {
			return nil
		}
		return rpcFail(q.ID, rpcInvalidRequest, `"jsonrpc" must be "2.0"`)
	}
	ok := func(result any) *rpcResponse {
		if notification {
			return nil
		}
		return &rpcResponse{JSONRPC: "2.0", ID: q.ID, Result: result}
	}
	switch {
	case q.Method == "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(q.Params, &p)
		version := mcpLatest
		if mcpVersions[p.ProtocolVersion] {
			version = p.ProtocolVersion
		}
		return ok(map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "askx", "version": Version},
		})
	case q.Method == "ping":
		return ok(map[string]any{})
	case q.Method == "tools/list":
		return ok(map[string]any{"tools": s.mcpTools()})
	case q.Method == "tools/call":
		if notification {
			return nil
		}
		res, err := s.mcpCall(ctx, q.Params)
		if err != nil {
			return rpcFail(q.ID, rpcInvalidParams, "%v", err)
		}
		return ok(res)
	case strings.HasPrefix(q.Method, "notifications/"):
		return nil
	}
	if notification {
		return nil
	}
	return rpcFail(q.ID, rpcNoMethod, "method not found: %s", q.Method)
}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func prop(typ, desc string) map[string]any { return map[string]any{"type": typ, "description": desc} }

func listProp(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

// mcpTools is one tool for each agent the server can be asked to call.
func (s *server) mcpTools() []mcpTool {
	tools := []mcpTool{}
	for _, a := range s.agents() {
		name := mcpToolPrefix + a.Name
		if len(name) > mcpNameMax {
			continue // longer than a tool name may be
		}
		desc := a.Description
		if desc == "" {
			desc = "the askx agent " + a.Name
		}
		props := map[string]any{
			"prompt": prop("string", "what to ask"),
			"files":  listProp("paths of files to attach, inside the server's working directory"),
		}
		if a.Does == DoesDecision {
			props["pick"] = listProp("choose one of these options instead of answering yes or no")
			props["rank"] = listProp("put these items in order, the best fit first")
			props["filter"] = prop("boolean", "keep the items that pass: the lines of the files")
		} else {
			props["schema"] = prop("object", "a JSON Schema the answer must satisfy")
			props["tools"] = map[string]any{"type": "string", "enum": toolModes, "description": "the tools mode of the call, no higher than the server gives it"}
			props["budget"] = map[string]any{"type": []string{"integer", "string"}, "description": `tokens, or a string such as "200k" or "$1", no higher than the server's budget`}
			props["session"] = prop("string", "continue or start a stored conversation")
		}
		tools = append(tools, mcpTool{Name: name, Description: desc, InputSchema: map[string]any{
			"type": "object", "properties": props, "required": []string{"prompt"}, "additionalProperties": false,
		}})
	}
	return tools
}

type mcpAskArgs struct {
	Prompt  string          `json:"prompt"`
	Files   []string        `json:"files"`
	Schema  json.RawMessage `json:"schema"`
	Tools   string          `json:"tools"`
	Budget  json.RawMessage `json:"budget"`
	Session string          `json:"session"`
}

type mcpDecideArgs struct {
	Prompt string   `json:"prompt"`
	Files  []string `json:"files"`
	Pick   []string `json:"pick"`
	Rank   []string `json:"rank"`
	Filter bool     `json:"filter"`
}

// mcpCall runs tools/call. An error is a request that is not a call of a tool (a protocol error);
// a call that ran and did not succeed is a result with isError, as MCP has it.
func (s *server) mcpCall(ctx context.Context, params json.RawMessage) (map[string]any, error) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.Name == "" {
		return nil, fmt.Errorf("tools/call takes a name and arguments")
	}
	var agent *serverAgent
	if name, ok := strings.CutPrefix(p.Name, mcpToolPrefix); ok {
		for _, a := range s.agents() {
			if a.Name == name {
				a := a
				agent = &a
				break
			}
		}
	}
	if agent == nil {
		return nil, fmt.Errorf("unknown tool %q", p.Name)
	}
	args := p.Arguments
	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage("{}")
	}
	var res *Result
	if agent.Does == DoesDecision {
		var a mcpDecideArgs
		if err := decodeStrict(args, &a); err != nil {
			return nil, fmt.Errorf("%s: %v", p.Name, err)
		}
		res = s.decide(ctx, decideRequest{Prompt: a.Prompt, Files: a.Files, Pick: a.Pick, Rank: a.Rank, Filter: a.Filter, agent: agent.Name})
	} else {
		var a mcpAskArgs
		if err := decodeStrict(args, &a); err != nil {
			return nil, fmt.Errorf("%s: %v", p.Name, err)
		}
		res = s.ask(ctx, askRequest{Prompt: a.Prompt, Agent: agent.Name, Files: a.Files, Schema: a.Schema, Tools: a.Tools, Budget: a.Budget, Session: a.Session}, nil)
	}
	return toolResult(res), nil
}

// toolResult is the result of tools/call for a finished call. A decision's no and unsure are
// answers, so they are not errors.
func toolResult(res *Result) map[string]any {
	isErr := res.ExitCode != ExitOK && res.ExitCode != ExitNo && res.ExitCode != ExitUnsure
	text := res.Answer
	var structured json.RawMessage
	if isErr {
		text = firstNonEmpty(res.Error, res.Status)
		if res.Pending != nil {
			text += fmt.Sprintf(" (request %s of session %s: askx session approve %s %s, or askx session decline %s %s)", res.Pending.ID, res.Session, res.Session, res.Pending.ID, res.Session, res.Pending.ID)
		}
	} else if res.Data != nil {
		if b, err := json.Marshal(res.Data); err == nil && len(b) > 0 && b[0] == '{' {
			structured = b
			if text == "" {
				text = string(b)
			}
		}
	}
	out := map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": isErr}
	if structured != nil {
		out["structuredContent"] = structured
	}
	return out
}
