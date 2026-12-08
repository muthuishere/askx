package askx

// Native Devin backend: the same RPC the `devin` CLI uses, driven as an
// in-process model so every ToolNexus capability (MCP servers, agent skills,
// builtin read/write/edit/bash, custom functions, A2A) works unchanged —
// ToolNexus owns the tool registry and runs the loop; this file only carries
// one assistant turn over the wire.
//
// Wire contract (reverse-engineered, verified live against CLI 3000.16.16):
//   Connect RPC + protobuf, server-streaming, POST
//   https://server.codeium.com/exa.api_server_pb.ApiServerService/GetChatMessage
//   auth = Metadata.api_key (the stored windsurf_api_key); no OAuth, no daemon.
//   tools in  = field 10 {1 name, 2 description, 3 JSON schema}
//   text out  = field 3 (delta), tool calls out = field 6 {1 id, 2 name, 3 args}
//   tool result back = message source 4 + field 7 (tool_call_id)
//
// Keep the field numbers in sync with devinfinder/devin-direct-api.md.

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
	toml "github.com/pelletier/go-toml/v2"
)

const (
	devinRPC           = "/exa.api_server_pb.ApiServerService/GetChatMessage"
	devinDefaultHost   = "server.codeium.com"
	devinDefaultModel  = "gpt-6-sol-medium"
	devinDefaultCLIVer = "3000.16.16"

	// message sources (GetChatMessage.request.messages[].source)
	devinSrcUser      = 1
	devinSrcAssistant = 2
	devinSrcTool      = 4
)

// devinError is an error returned by the backend (Connect end-of-stream body).
type devinError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *devinError) Error() string {
	if e.Code == "" {
		return "devin: " + e.Message
	}
	return "devin: " + e.Code + ": " + e.Message
}

// devinRetryable reports whether a backend error is worth another attempt.
func devinRetryable(err error) bool {
	var de *devinError
	if !errors.As(err, &de) {
		return false
	}
	switch de.Code {
	case "unavailable", "resource_exhausted", "aborted", "deadline_exceeded", "internal":
		return true
	}
	return false
}

// truthyEnv reads a boolean-ish environment value.
func truthyEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// probeDevin runs one minimal turn against the backend, for `askx doctor --live`.
// It spends a token or two of the account's quota, so it is opt-in.
func probeDevin(ctx context.Context, p Profile) error {
	d, err := newDevinClient(p)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := d.GenerateStream(ctx, tn.InProcessRequest{
		Messages: []any{map[string]any{"role": "user", "content": "Reply with the single word: ok"}},
	}, nil)
	if err != nil {
		return err
	}
	if strings.TrimSpace(res.Content) == "" {
		return errors.New("backend returned an empty reply")
	}
	return nil
}

type devinClient struct {
	apiKey  string
	model   string
	baseURL string // e.g. https://server.codeium.com
	version string
	http    *http.Client
}

// newDevinClient resolves credentials and endpoint for a `style: devin` profile.
// Precedence for the key: profile token/key_env → WINDSURF_API_KEY → Devin's
// own credentials file (what `devin /login` writes).
func newDevinClient(p Profile) (*devinClient, error) {
	key := resolveDevinToken(p)
	var apiServer string

	credsKey, credsHost, _ := loadDevinCredentials()
	apiServer = credsHost
	if key == "" {
		key = credsKey
	}
	// p.BaseURL is shared with OpenAI-style profiles (the seeded default ends in
	// /v1); only honour it as a Devin host when it is not an OpenAI endpoint.
	profileBase := strings.TrimSuffix(p.BaseURL, "/")
	if strings.HasSuffix(profileBase, "/v1") {
		profileBase = ""
	}
	base := firstNonEmpty(os.Getenv("WINDSURF_API_SERVER_URL"), profileBase, apiServer, devinDefaultHost)
	base = strings.TrimSuffix(strings.TrimSpace(base), "/")
	if base == "" {
		base = devinDefaultHost
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "https://" + base
	}
	if key == "" {
		return nil, fmt.Errorf(`no Devin credential: run "devin /login" once, or set WINDSURF_API_KEY (profile %q)`, "devin")
	}

	// A profile reused from an OpenAI-style setup can carry a placeholder model
	// ("local", "default"); it is not a Devin model id.
	profileModel := strings.TrimSpace(p.Model)
	if profileModel == "local" || profileModel == "default" {
		profileModel = ""
	}
	model := firstNonEmpty(profileModel, os.Getenv("DEVIN_MODEL"), devinDefaultModel)
	version := firstNonEmpty(os.Getenv("DEVIN_CLI_VERSION"), devinDefaultCLIVer)
	return &devinClient{
		apiKey:  key,
		model:   model,
		baseURL: base,
		version: version,
		http:    &http.Client{Timeout: 0}, // the run context carries the deadline
	}, nil
}

func resolveDevinToken(p Profile) string {
	tok := strings.TrimSpace(p.Token)
	if strings.HasPrefix(tok, "${") && strings.HasSuffix(tok, "}") {
		tok = os.Getenv(strings.TrimSuffix(strings.TrimPrefix(tok, "${"), "}"))
	}
	if tok != "" {
		return tok
	}
	if p.KeyEnv != "" {
		return os.Getenv(p.KeyEnv)
	}
	return os.Getenv("WINDSURF_API_KEY")
}

// loadDevinCredentials reads windsurf_api_key + api_server_url from Devin's
// credentials file, if present.
func loadDevinCredentials() (key, host string, err error) {
	paths := []string{}
	if p := os.Getenv("DEVIN_CREDENTIALS"); p != "" {
		paths = append(paths, p)
	}
	home, _ := os.UserHomeDir()
	paths = append(paths,
		filepath.Join(home, ".local", "share", "devin", "credentials.toml"),
		filepath.Join(home, ".config", "devin", "credentials.toml"),
	)
	for _, p := range paths {
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			continue
		}
		var f struct {
			WindsurfAPIKey string `toml:"windsurf_api_key"`
			APIServerURL   string `toml:"api_server_url"`
		}
		if jerr := toml.Unmarshal(b, &f); jerr != nil {
			continue
		}
		if f.WindsurfAPIKey != "" {
			return f.WindsurfAPIKey, f.APIServerURL, nil
		}
	}
	return "", "", errors.New("devin credentials not found")
}

/* ---------------------------- protobuf ---------------------------- */

func pbVarint(dst []byte, field int, v uint64) []byte {
	dst = binary.AppendUvarint(dst, uint64(field)<<3)
	return binary.AppendUvarint(dst, v)
}

func pbBytes(dst []byte, field int, b []byte) []byte {
	dst = binary.AppendUvarint(dst, uint64(field)<<3|2)
	dst = binary.AppendUvarint(dst, uint64(len(b)))
	return append(dst, b...)
}

func pbString(dst []byte, field int, s string) []byte { return pbBytes(dst, field, []byte(s)) }

func pbDouble(dst []byte, field int, v float64) []byte {
	dst = binary.AppendUvarint(dst, uint64(field)<<3|1)
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], math.Float64bits(v))
	return append(dst, buf[:]...)
}

type pbField struct {
	num  int
	wire int
	u    uint64
	b    []byte
}

func pbRead(b []byte) ([]pbField, error) {
	var out []pbField
	for i := 0; i < len(b); {
		key, n := binary.Uvarint(b[i:])
		if n <= 0 {
			return nil, errors.New("protobuf: bad key")
		}
		i += n
		f := pbField{num: int(key >> 3), wire: int(key & 7)}
		switch f.wire {
		case 0:
			v, m := binary.Uvarint(b[i:])
			if m <= 0 {
				return nil, errors.New("protobuf: bad varint")
			}
			i += m
			f.u = v
		case 1:
			if i+8 > len(b) {
				return nil, io.ErrUnexpectedEOF
			}
			f.b = b[i : i+8]
			i += 8
		case 2:
			ln, m := binary.Uvarint(b[i:])
			if m <= 0 || i+m+int(ln) > len(b) {
				return nil, io.ErrUnexpectedEOF
			}
			i += m
			f.b = b[i : i+int(ln)]
			i += int(ln)
		case 5:
			if i+4 > len(b) {
				return nil, io.ErrUnexpectedEOF
			}
			f.b = b[i : i+4]
			i += 4
		default:
			return nil, fmt.Errorf("protobuf: unsupported wire type %d", f.wire)
		}
		out = append(out, f)
	}
	return out, nil
}

func pbFirst(fs []pbField, num int) []byte {
	for _, f := range fs {
		if f.num == num {
			return f.b
		}
	}
	return nil
}

func pbAll(fs []pbField, num int) [][]byte {
	var out [][]byte
	for _, f := range fs {
		if f.num == num {
			out = append(out, f.b)
		}
	}
	return out
}

/* --------------------------- request build -------------------------- */

func devinUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func devinOSTag() string {
	switch runtime.GOOS {
	case "darwin", "linux", "windows":
		return runtime.GOOS
	}
	return runtime.GOOS
}

func (d *devinClient) metadata() []byte {
	var b []byte
	b = pbString(b, 1, "devin-cli")
	b = pbString(b, 2, d.version)
	b = pbString(b, 3, d.apiKey)
	b = pbString(b, 4, "en")
	b = pbString(b, 5, devinOSTag())
	b = pbString(b, 7, d.version) // mandatory: the server rejects the call without it
	b = pbString(b, 12, "chisel")
	b = pbString(b, 28, "chisel")
	return b
}

func devinConfig(maxTokens int) []byte {
	if maxTokens <= 0 {
		maxTokens = 128000
	}
	var b []byte
	b = pbVarint(b, 1, 1)
	b = pbVarint(b, 2, uint64(maxTokens))
	b = pbVarint(b, 3, 400)
	b = pbDouble(b, 5, 1.0) // mandatory
	b = pbVarint(b, 7, 40)
	b = pbDouble(b, 8, 0.95) // mandatory
	return b
}

// devinTool turns one ToolNexus (OpenAI-shaped) tool into a field-10 entry.
func devinTool(raw any) ([]byte, bool) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, false
	}
	fn := m
	if inner, ok := m["function"].(map[string]any); ok {
		fn = inner
	}
	name, _ := fn["name"].(string)
	if name == "" {
		return nil, false
	}
	desc, _ := fn["description"].(string)
	schema := "{}"
	if params, ok := fn["parameters"]; ok && params != nil {
		if b, err := json.Marshal(params); err == nil {
			schema = string(b)
		}
	}
	var b []byte
	b = pbString(b, 1, name)
	b = pbString(b, 2, desc)
	b = pbString(b, 3, schema)
	return b, true
}

// devinMessage converts one OpenAI-shaped transcript message to a field-3 entry.
func devinMessage(raw any) ([]byte, bool) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, false
	}
	role, _ := m["role"].(string)
	text := devinTextContent(m["content"])

	switch role {
	case "system":
		return nil, false // lifted into the system prompt by the caller
	case "tool", "function":
		var b []byte
		b = pbString(b, 1, devinUUID())
		b = pbVarint(b, 2, devinSrcTool)
		if text != "" {
			b = pbString(b, 3, text)
		}
		if id := firstNonEmpty(str(m["tool_call_id"]), str(m["tool_use_id"])); id != "" {
			b = pbString(b, 7, id)
		}
		b = pbBytes(b, 8, pbVarint(nil, 1, 1))
		return b, true
	case "assistant":
		var b []byte
		b = pbString(b, 1, devinUUID())
		b = pbVarint(b, 2, devinSrcAssistant)
		if text != "" {
			b = pbString(b, 3, text)
		}
		for _, tc := range devinToolCalls(m["tool_calls"]) {
			b = pbBytes(b, 6, tc)
		}
		return b, true
	default: // user
		var b []byte
		b = pbString(b, 1, devinUUID())
		b = pbVarint(b, 2, devinSrcUser)
		b = pbString(b, 3, text)
		b = pbBytes(b, 8, pbVarint(nil, 1, 1))
		return b, true
	}
}

// devinToolCalls encodes assistant tool_calls as field-6 entries.
func devinToolCalls(raw any) [][]byte {
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	var out [][]byte
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		fn, _ := m["function"].(map[string]any)
		if fn == nil {
			fn = m
		}
		name, _ := fn["name"].(string)
		if name == "" {
			continue
		}
		id, _ := m["id"].(string)
		if id == "" {
			id = "call_" + strings.ReplaceAll(devinUUID(), "-", "")[:24]
		}
		args, _ := fn["arguments"].(string)
		if args == "" {
			if v, ok := fn["arguments"]; ok && v != nil {
				if b, err := json.Marshal(v); err == nil {
					args = string(b)
				}
			}
		}
		if args == "" {
			args = "{}"
		}
		var tc []byte
		tc = pbString(tc, 1, id)
		tc = pbString(tc, 2, name)
		tc = pbString(tc, 3, args)
		out = append(out, tc)
	}
	return out
}

// devinTextContent flattens OpenAI content (string or text-part array).
func devinTextContent(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, p := range c {
			m, ok := p.(map[string]any)
			if !ok {
				continue
			}
			if s, ok := m["text"].(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		if s, ok := c["text"].(string); ok {
			return s
		}
	}
	return ""
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func (d *devinClient) buildRequest(req tn.InProcessRequest) ([]byte, error) {
	var system []string
	var messages [][]byte
	for _, raw := range req.Messages {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := m["role"].(string); role == "system" {
			if t := devinTextContent(m["content"]); t != "" {
				system = append(system, t)
			}
			continue
		}
		if msg, ok := devinMessage(raw); ok {
			messages = append(messages, msg)
		}
	}
	if len(messages) == 0 {
		return nil, errors.New("devin: no messages to send")
	}

	var b []byte
	b = pbBytes(b, 1, d.metadata())
	if len(system) > 0 {
		b = pbString(b, 2, strings.Join(system, "\n\n"))
	}
	for _, msg := range messages {
		b = pbBytes(b, 3, msg)
	}
	b = pbVarint(b, 7, 5) // client protocol constant
	b = pbBytes(b, 8, devinConfig(maxTokensFromBody(req.Body)))
	for _, raw := range req.Tools {
		if tool, ok := devinTool(raw); ok {
			b = pbBytes(b, 10, tool)
		}
	}
	b = pbVarint(b, 20, 1)
	b = pbString(b, 21, d.model)
	b = pbString(b, 22, devinUUID())
	return b, nil
}

func maxTokensFromBody(body map[string]any) int {
	for _, k := range []string{"max_tokens", "max_completion_tokens"} {
		if v, ok := body[k]; ok {
			switch n := v.(type) {
			case int:
				return n
			case float64:
				return int(n)
			case json.Number:
				if i, err := n.Int64(); err == nil {
					return int(i)
				}
			}
		}
	}
	return 0
}

/* ----------------------------- transport ---------------------------- */

type devinEnvelope struct {
	end  bool
	data []byte
}

func devinEnvelopes(r io.Reader, gz bool) ([]devinEnvelope, error) {
	var out []devinEnvelope
	head := make([]byte, 5)
	for {
		if _, err := io.ReadFull(r, head); err != nil {
			if errors.Is(err, io.EOF) {
				return out, nil
			}
			return out, err
		}
		flags := head[0]
		ln := binary.BigEndian.Uint32(head[1:])
		payload := make([]byte, ln)
		if _, err := io.ReadFull(r, payload); err != nil {
			return out, err
		}
		if gz {
			zr, err := gzip.NewReader(bytes.NewReader(payload))
			if err != nil {
				return out, fmt.Errorf("devin: gzip envelope: %w", err)
			}
			plain, err := io.ReadAll(zr)
			zr.Close()
			if err != nil {
				return out, fmt.Errorf("devin: gzip envelope: %w", err)
			}
			payload = plain
		}
		out = append(out, devinEnvelope{end: flags&0x02 != 0, data: payload})
	}
}

// Generate runs one assistant turn, buffering the stream.
func (d *devinClient) Generate(req tn.InProcessRequest) (tn.InProcessResponse, error) {
	return d.GenerateStream(context.Background(), req, nil)
}

// GenerateStream runs one assistant turn, emitting text deltas as they arrive.
func (d *devinClient) GenerateStream(ctx context.Context, req tn.InProcessRequest, emit func(tn.StreamEvent)) (tn.InProcessResponse, error) {
	if bodyHasMedia(req.Body) {
		return tn.InProcessResponse{}, errNoMedia("native devin")
	}
	body, err := d.buildRequest(req)
	if err != nil {
		return tn.InProcessResponse{}, err
	}

	frame := make([]byte, 5, 5+len(body))
	binary.BigEndian.PutUint32(frame[1:], uint32(len(body)))
	frame = append(frame, body...)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		d.baseURL+devinRPC, bytes.NewReader(frame))
	if err != nil {
		return tn.InProcessResponse{}, err
	}
	httpReq.Header.Set("content-type", "application/connect+proto")
	httpReq.Header.Set("connect-protocol-version", "1")
	httpReq.Header.Set("accept-encoding", "identity")

	resp, err := d.http.Do(httpReq)
	if err != nil {
		return tn.InProcessResponse{}, fmt.Errorf("devin: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return tn.InProcessResponse{}, &devinError{Code: "http_" + fmt.Sprint(resp.StatusCode), Message: strings.TrimSpace(string(msg))}
	}

	envs, err := devinEnvelopes(resp.Body, strings.EqualFold(resp.Header.Get("connect-content-encoding"), "gzip"))
	if err != nil {
		return tn.InProcessResponse{}, err
	}

	var text strings.Builder
	calls := newDevinCallAccumulator()
	var endErr *devinError

	for _, env := range envs {
		if env.end {
			var body struct {
				Error *devinError `json:"error"`
			}
			if len(env.data) > 0 && json.Unmarshal(env.data, &body) == nil && body.Error != nil {
				endErr = body.Error
			}
			continue
		}
		fields, perr := pbRead(env.data)
		if perr != nil {
			return tn.InProcessResponse{}, fmt.Errorf("devin: decode response: %w", perr)
		}
		if deltas := pbAll(fields, 3); len(deltas) > 0 {
			s := string(bytes.Join(deltas, nil))
			text.WriteString(s)
			if emit != nil {
				emit(tn.StreamEvent{Type: "text", Delta: s})
			}
		}
		for _, raw := range pbAll(fields, 6) {
			cf, cerr := pbRead(raw)
			if cerr != nil {
				continue
			}
			calls.add(string(pbFirst(cf, 1)), string(pbFirst(cf, 2)), string(pbFirst(cf, 3)))
		}
	}

	if endErr != nil {
		return tn.InProcessResponse{}, endErr
	}

	out := tn.InProcessResponse{Content: text.String()}
	for _, c := range calls.list() {
		args := c.args
		if args == "" {
			args = "{}"
		}
		out.ToolCalls = append(out.ToolCalls, tn.InProcessToolCall{
			ID: c.id, Name: c.name, Arguments: json.RawMessage(args),
		})
	}
	return out, nil
}

type devinCall struct {
	id, name string
	args     string
}

type devinCallAccumulator struct {
	order []string
	byID  map[string]*devinCall
}

func newDevinCallAccumulator() *devinCallAccumulator {
	return &devinCallAccumulator{byID: map[string]*devinCall{}}
}

// add appends a streamed tool-call fragment. The first fragment of a call
// carries the id (and usually the name); every following fragment carries only
// more argument bytes, so those must attach to the call already in flight.
func (a *devinCallAccumulator) add(id, name, args string) {
	var c *devinCall
	switch {
	case id != "":
		c = a.byID[id]
		if c == nil {
			c = &devinCall{id: id}
			a.byID[id] = c
			a.order = append(a.order, id)
		}
	case name != "":
		// name without id: reuse the in-flight call if it has no name yet
		if n := len(a.order); n > 0 {
			c = a.byID[a.order[n-1]]
		}
		if c == nil {
			c = &devinCall{id: "call_" + devinUUID()[:8]}
			a.byID[c.id] = c
			a.order = append(a.order, c.id)
		}
	default:
		if len(a.order) == 0 {
			return // argument bytes before any id/name: nothing to attach to
		}
		c = a.byID[a.order[len(a.order)-1]]
	}
	if name != "" && c.name == "" {
		c.name = name
	}
	c.args += args
}

func (a *devinCallAccumulator) list() []devinCall {
	out := make([]devinCall, 0, len(a.order))
	for _, id := range a.order {
		out = append(out, *a.byID[id])
	}
	return out
}
