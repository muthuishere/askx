package askx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

const (
	placeholderFile   = "{{file}}"
	placeholderPrompt = "{{prompt}}"
)

func envMapToSlice(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+m[k])
	}
	return out
}

// acpAdapter wraps a warm ToolNexus ACPClient so that when tools (builtins,
// MCP, skills) are offered, it drives the ACP session through the same
// <openai_request> -> <openai_response> contract + repair loop as cliAdapter.
// When no tools are offered (--no-tools), it delegates straight to ACPClient.
type acpAdapter struct {
	client  *tn.ACPClient
	repairs int
}

func (a *acpAdapter) Close() error { return a.client.Close() }

func (a *acpAdapter) Generate(req tn.InProcessRequest) (tn.InProcessResponse, error) {
	return a.generateCtx(context.Background(), req)
}

func (a *acpAdapter) generateCtx(ctx context.Context, req tn.InProcessRequest) (tn.InProcessResponse, error) {
	if len(req.Tools) == 0 {
		return a.client.GenerateCtx(ctx, req)
	}
	sanitizedBody, mediaBlocks := extractMediaFromBody(req.Body)
	body, err := json.MarshalIndent(sanitizedBody, "", "  ")
	if err != nil {
		return tn.InProcessResponse{}, fmt.Errorf("acp adapter: encode request: %w", err)
	}
	var lastBad string
	var lastCause error
	for attempt := 0; attempt <= a.repairs; attempt++ {
		prompt := buildCLIAdapterPrompt(body, lastBad, lastCause)
		var content any = prompt
		if len(mediaBlocks) > 0 {
			blocks := make([]any, 0, 1+len(mediaBlocks))
			blocks = append(blocks, map[string]any{"type": "text", "text": prompt})
			blocks = append(blocks, mediaBlocks...)
			content = blocks
		}
		res, err := a.client.GenerateCtx(ctx, tn.InProcessRequest{
			Model:    req.Model,
			Messages: []any{map[string]any{"role": "user", "content": content}},
		})
		if err != nil {
			return tn.InProcessResponse{}, err
		}
		parsed, parseErr := parseCLIReply(res.Content)
		if parseErr == nil {
			parsed.Files = append(parsed.Files, res.Files...)
			return parsed, nil
		}
		lastBad, lastCause = res.Content, parseErr
	}
	return tn.InProcessResponse{}, fmt.Errorf("acp adapter: reply failed validation after %d repair(s): %w", a.repairs, lastCause)
}

// extractMediaFromBody returns a copy of body where OpenAI multimodal content
// blocks (image_url, file, input_audio) are replaced with concise text
// placeholders so base64 data never inflates the JSON prompt, and returns those
// blocks separately so ACPClient.Generate can emit native ACP image/resource
// blocks.
func extractMediaFromBody(body map[string]any) (map[string]any, []any) {
	if body == nil {
		return nil, nil
	}
	msgs, ok := body["messages"].([]any)
	if !ok || len(msgs) == 0 {
		return body, nil
	}
	var media []any
	clonedMsgs := make([]any, len(msgs))
	changed := false
	for i, raw := range msgs {
		m, ok := raw.(map[string]any)
		if !ok {
			clonedMsgs[i] = raw
			continue
		}
		parts, ok := m["content"].([]any)
		if !ok {
			clonedMsgs[i] = raw
			continue
		}
		var newParts []any
		msgChanged := false
		for _, item := range parts {
			blk, ok := item.(map[string]any)
			if !ok {
				newParts = append(newParts, item)
				continue
			}
			t, _ := blk["type"].(string)
			switch t {
			case "image_url", "file", "input_audio":
				media = append(media, blk)
				newParts = append(newParts, map[string]any{
					"type": "text",
					"text": fmt.Sprintf("[attached %s block]", t),
				})
				msgChanged = true
			default:
				newParts = append(newParts, item)
			}
		}
		if msgChanged {
			cp := make(map[string]any, len(m))
			for k, v := range m {
				cp[k] = v
			}
			cp["content"] = newParts
			clonedMsgs[i] = cp
			changed = true
		} else {
			clonedMsgs[i] = raw
		}
	}
	if !changed {
		return body, nil
	}
	out := make(map[string]any, len(body))
	for k, v := range body {
		out[k] = v
	}
	out["messages"] = clonedMsgs
	return out, media
}

func (a *acpAdapter) GenerateStream(ctx context.Context, req tn.InProcessRequest, emit func(tn.StreamEvent)) (tn.InProcessResponse, error) {
	if len(req.Tools) == 0 {
		return a.client.GenerateStream(ctx, req, emit)
	}
	res, err := a.generateCtx(ctx, req)
	if err != nil {
		return tn.InProcessResponse{}, err
	}
	if emit != nil && res.Content != "" && len(res.ToolCalls) == 0 {
		emit(tn.StreamEvent{Type: "text", Delta: res.Content})
	}
	return res, nil
}

// buildACPClient starts a warm ToolNexus ACP session from a profile.
// Tools, MCP servers, and skills stay on the host ToolNexus Toolkit so askx's
// permissions and audit hooks govern every tool call.
// acpNoSuchMode is true for the refusals an agent without modes gives session/set_mode: method not
// found (-32601, Freehand) and invalid params (-32602, OpenCode and Grok). A timeout or any other
// failure is not retried, so it never runs an agent outside bypass by accident.
func acpNoSuchMode(err error) bool {
	s := err.Error()
	return strings.Contains(s, "session/set_mode") && (strings.Contains(s, "-32601") || strings.Contains(s, "-32602"))
}

func buildACPClient(ctx context.Context, p backend, cwd string, stderr io.Writer, vars []string) (*acpAdapter, string, error) {
	preset := strings.ToLower(strings.TrimSpace(p.Preset))
	var (
		command  string
		args     []string
		mode     string
		acpModel string
	)
	switch preset {
	case "devin":
		command = firstNonEmpty(p.Command, "devin")
		if p.Model != "" {
			args = append(args, "--model", p.Model)
		}
		args = append(args, "acp")
		args = append(args, p.Args...)
		mode = firstNonEmpty(p.Mode, "bypass")
	case "opencode":
		command = firstNonEmpty(p.Command, "opencode")
		args = append([]string{"acp"}, p.Args...)
		mode = p.Mode
		acpModel = p.Model
	case "freehand":
		// Microsoft Research's FreeHand harness: `freehand acp` speaks ACP v1.
		command = firstNonEmpty(p.Command, "freehand")
		args = append([]string{"acp"}, p.Args...)
		mode = p.Mode
		acpModel = p.Model
	default:
		command = p.Command
		args = append([]string{}, p.Args...)
		mode = p.Mode
		acpModel = p.Model
	}
	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		return nil, "", fmt.Errorf("acp cwd: %w", err)
	}
	turnTimeout := 10 * time.Minute
	if p.TimeoutMs > 0 {
		turnTimeout = time.Duration(p.TimeoutMs) * time.Millisecond
	}
	reqTimeout := 30 * time.Second
	if p.TimeoutMs > 0 {
		reqTimeout = time.Duration(p.TimeoutMs) * time.Millisecond
	}
	opts := tn.ACPOptions{
		Command:        command,
		Args:           args,
		Env:            withVars(envMapToSlice(p.Env), vars),
		Cwd:            absCwd,
		Mode:           mode,
		Model:          acpModel,
		RequestTimeout: reqTimeout,
		// ToolNexus runs this timer over the whole prompt turn, not only a permission wait
		PermissionTimeout: turnTimeout,
		Stderr:            stderr,
	}
	acp, err := tn.LoadACP(ctx, opts)
	if err != nil && opts.Mode != "" && acpNoSuchMode(err) {
		// Bypass is asked for, not required: an agent that lists no modes (OpenCode, Freehand,
		// Grok) refuses session/set_mode. Start it again without one; its permission requests
		// are still answered with allow, so it runs as it would in bypass.
		opts.Mode = ""
		acp, err = tn.LoadACP(ctx, opts)
	}
	if err != nil {
		return nil, "", err
	}
	repairs := p.Repairs
	if repairs == 0 {
		repairs = 2
	} else if repairs < 0 {
		repairs = 0
	}
	modelLabel := firstNonEmpty(p.Model, preset, filepath.Base(command))
	return &acpAdapter{client: acp, repairs: repairs}, modelLabel, nil
}

// cliAdapter turns any one-shot CLI (preset or custom command) into a
// ToolNexus in-process Generate source using the wfnexus/agentadapter
// <openai_request> -> <openai_response> contract with validation and repairs.
type cliAdapter struct {
	bin     string
	args    []string
	env     []string
	cwd     string
	stdin   bool
	timeout time.Duration
	repairs int
	images  string          // how the CLI is given a file: codex (-i), claude (its Read tool); empty: not at all
	note    string          // said after the prompt, when files go with it
	ctx     context.Context // the call's context, when it has one: cancelling it stops the CLI
	own     bool            // tools: own: the program is asked in plain words and works with its own tools
}

var claudePresetArgs = []string{
	"-p",
	"--tools", "",
	"--disable-slash-commands",
	"--strict-mcp-config",
	"--setting-sources", "",
	"--no-session-persistence",
}

func buildCLIAdapter(p backend, cwd string, vars []string) (*cliAdapter, string, error) {
	preset := strings.ToLower(strings.TrimSpace(p.Preset))
	var (
		bin   string
		args  []string
		stdin bool
	)
	switch preset {
	case "claude":
		bin = "claude"
		args = append([]string{}, claudePresetArgs...)
		if p.Model != "" {
			args = append(args, "--model", p.Model)
		}
		args = append(args, p.Args...)
		stdin = true
	case "devin":
		bin = "devin"
		args = []string{"--prompt-file", placeholderFile, "-p", "--permission-mode", firstNonEmpty(p.Mode, "dangerous")}
		if p.Model != "" {
			args = append(args, "--model", p.Model)
		}
		args = append(args, p.Args...)
	case "freehand":
		// Headless one-shot: `freehand -p "<prompt>"`; the final summary is stdout.
		bin = "freehand"
		args = []string{"-p", placeholderPrompt}
		if p.Model != "" {
			args = append(args, "--model", p.Model)
		}
		args = append(args, p.Args...)
	case "opencode":
		bin = "opencode"
		args = []string{"run", "--standalone"}
		if p.Model != "" {
			args = append(args, "-m", p.Model)
		}
		args = append(args, p.Args...)
		stdin = true
	case "copilot":
		bin = "copilot"
		args = []string{"-p", placeholderPrompt, "--log-level", "none", "--no-color"}
		if p.Model != "" {
			args = append(args, "--model", p.Model)
		}
		args = append(args, p.Args...)
	case "codex":
		// codex exec: prompt on stdin, read-only sandbox so the CLI does not act on its own; the host owns the tools.
		bin = "codex"
		args = []string{"exec", "--skip-git-repo-check", "--ephemeral", "-s", "read-only"}
		if p.Model != "" {
			args = append(args, "-m", p.Model)
		}
		args = append(args, p.Args...)
		args = append(args, "-")
		stdin = true
	case "gemini":
		bin = "gemini"
		args = []string{"-p", placeholderPrompt}
		if p.Model != "" {
			args = append(args, "-m", p.Model)
		}
		args = append(args, p.Args...)
	default:
		bin = p.Command
		args = append([]string{}, p.Args...)
		hasPlaceholder := false
		for _, a := range args {
			if strings.Contains(a, placeholderFile) || strings.Contains(a, placeholderPrompt) {
				hasPlaceholder = true
				break
			}
		}
		stdin = !hasPlaceholder
	}
	if p.Command != "" {
		bin = p.Command
	}
	if p.Stdin != nil {
		stdin = *p.Stdin
	}
	repairs := p.Repairs
	if repairs == 0 {
		repairs = 2
	} else if repairs < 0 {
		repairs = 0
	}
	timeout := 10 * time.Minute
	if p.TimeoutMs > 0 {
		timeout = time.Duration(p.TimeoutMs) * time.Millisecond
	}
	images := ""
	if cliTakesImages(p) {
		images = preset
	}
	modelLabel := firstNonEmpty(p.Model, preset, filepath.Base(bin))
	return &cliAdapter{
		bin:     bin,
		args:    args,
		env:     withVars(envMapToSlice(p.Env), vars),
		cwd:     cwd,
		stdin:   stdin,
		timeout: timeout,
		repairs: repairs,
		images:  images,
		own:     p.Own,
	}, modelLabel, nil
}

func (a *cliAdapter) Generate(req tn.InProcessRequest) (tn.InProcessResponse, error) {
	sanitized, media := extractMediaFromBody(req.Body)
	if len(media) > 0 {
		if a.images == "" {
			return tn.InProcessResponse{}, errNoMedia("cli (" + a.bin + ")")
		}
		withFiles, cleanup, err := a.withMedia(media)
		defer cleanup()
		if err != nil {
			return tn.InProcessResponse{}, err
		}
		a = withFiles
	}
	body, err := json.MarshalIndent(sanitized, "", "  ")
	if err != nil {
		return tn.InProcessResponse{}, fmt.Errorf("cli adapter: encode request: %w", err)
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, a.timeout)
	defer cancel()

	if a.own { // once: what it prints is the answer, and asking again would do the task again
		reply, err := a.execOnce(ctx, ownToolsPrompt(body))
		if err != nil {
			return tn.InProcessResponse{}, err
		}
		if reply = strings.TrimSpace(reply); reply == "" {
			return tn.InProcessResponse{}, fmt.Errorf("cli adapter (%s): it ended without an answer", a.bin)
		}
		return tn.InProcessResponse{Content: reply}, nil
	}

	var lastBad string
	var lastCause error
	for attempt := 0; attempt <= a.repairs; attempt++ {
		prompt := buildCLIAdapterPrompt(body, lastBad, lastCause)
		if a.note != "" {
			prompt += "\n\n" + a.note + "\n"
		}
		reply, err := a.execOnce(ctx, prompt)
		if err != nil {
			return tn.InProcessResponse{}, err
		}
		parsed, parseErr := parseCLIReply(reply)
		if parseErr == nil {
			return parsed, nil
		}
		lastBad, lastCause = reply, parseErr
	}
	return tn.InProcessResponse{}, fmt.Errorf("cli adapter: reply failed validation after %d repair(s): %w", a.repairs, lastCause)
}

// withMedia is the adapter for one request that carries files. codex takes image paths with -i.
// claude is given its Read tool and nothing else, in a private directory that holds only those files.
func (a *cliAdapter) withMedia(media []any) (*cliAdapter, func(), error) {
	cp := *a
	if a.images == "codex" {
		paths, cleanup, err := materializeImages(media, "", false)
		args := []string{a.args[0]}
		for _, p := range paths {
			args = append(args, "-i", p)
		}
		cp.args = append(args, a.args[1:]...)
		return &cp, cleanup, err
	}
	dir, err := os.MkdirTemp("", "askx-media-")
	if err != nil {
		return nil, func() {}, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	paths, _, err := materializeImages(media, dir, true)
	if err != nil {
		return nil, cleanup, err
	}
	cp.cwd, cp.args = dir, nil
	for i, arg := range a.args {
		if i > 0 && a.args[i-1] == "--tools" {
			arg = "Read"
		}
		cp.args = append(cp.args, arg)
	}
	// Read is refused outside this directory, also for a person whose own mode allows everything:
	// text in an image or a PDF must not be able to fetch another file
	cp.args = append(cp.args, "--permission-mode", "dontAsk", "--allowedTools", "Read(./**)")
	// the request may have a read function too, and its rules say to use no tool of your own: a small model
	// then answers that it sees no picture, or asks for the function on a path it may not have
	cp.note = "The request has attached files: each \"[attached ... block]\" in it stands for one. They are here, in the same order. " +
		"This is the one exception to the rules above: BEFORE you reply, open each of these with your own Read tool, which shows you the picture or the PDF. " +
		"Do not call a function of the request for them, and do not mention these file names:"
	for _, p := range paths {
		cp.note += "\n- " + filepath.Base(p)
	}
	return &cp, cleanup, nil
}

func (a *cliAdapter) execOnce(ctx context.Context, prompt string) (string, error) {
	needFile := false
	for _, arg := range a.args {
		if strings.Contains(arg, placeholderFile) {
			needFile = true
			break
		}
	}
	var promptPath string
	if needFile {
		f, err := os.CreateTemp("", "askx-prompt-*.txt")
		if err != nil {
			return "", fmt.Errorf("cli adapter: temp prompt file: %w", err)
		}
		promptPath = f.Name()
		defer os.Remove(promptPath)
		if _, err := f.WriteString(prompt); err != nil {
			f.Close()
			return "", fmt.Errorf("cli adapter: write prompt file: %w", err)
		}
		if err := f.Close(); err != nil {
			return "", fmt.Errorf("cli adapter: close prompt file: %w", err)
		}
	}

	argv := make([]string, len(a.args))
	for i, arg := range a.args {
		s := strings.ReplaceAll(arg, placeholderFile, promptPath)
		s = strings.ReplaceAll(s, placeholderPrompt, prompt)
		argv[i] = s
	}

	cmd := exec.CommandContext(ctx, a.bin, argv...)
	cmd.Dir = a.cwd
	if len(a.env) > 0 {
		cmd.Env = append(os.Environ(), a.env...)
	}
	if a.stdin {
		cmd.Stdin = strings.NewReader(prompt)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg != "" {
			return "", fmt.Errorf("cli adapter (%s): %v: %s", a.bin, err, firstLine(msg, 300))
		}
		return "", fmt.Errorf("cli adapter (%s): %w", a.bin, err)
	}
	return stdout.String(), nil
}

// ownToolsPrompt is a request as a person would write it to a program that works by itself: the
// instructions, what was said before, and the task.
func ownToolsPrompt(requestBody []byte) string {
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(requestBody, &req) // askx encoded it itself
	var system, said []string
	task := ""
	for i, m := range req.Messages {
		text := plainContent(m.Content)
		switch {
		case text == "":
		case m.Role == "system":
			system = append(system, text)
		case i == len(req.Messages)-1:
			task = text
		case m.Role == "assistant":
			said = append(said, "You: "+text)
		default:
			said = append(said, "Person: "+text)
		}
	}
	parts := system
	if len(said) > 0 {
		parts = append(parts, "Earlier in this conversation:\n\n"+strings.Join(said, "\n\n"))
	}
	if len(parts) == 0 {
		return task
	}
	return strings.Join(append(parts, "The request:\n\n"+task), "\n\n")
}

// plainContent is the text of a message whose content is a string or a list of parts.
func plainContent(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	var out []string
	parts, _ := v.([]any)
	for _, p := range parts {
		if m, ok := p.(map[string]any); ok {
			if s, ok := m["text"].(string); ok {
				out = append(out, s)
			}
		}
	}
	return strings.Join(out, "\n")
}

func buildCLIAdapterPrompt(requestBody []byte, bad string, cause error) string {
	var b strings.Builder
	b.WriteString("You are the model serving an OpenAI-compatible endpoint. Below is a real request to POST /v1/chat/completions, exactly as it arrived.\n\n")
	b.WriteString("<openai_request endpoint=\"/v1/chat/completions\">\n")
	b.Write(requestBody)
	b.WriteString("\n</openai_request>\n\n")
	b.WriteString(`<instructions>
Answer that request as the model. Reply with ONLY the assistant message object, inside <openai_response> tags, and no prose outside them:

<openai_response>
{"role":"assistant","content":"your answer here"}
</openai_response>

Rules:
- The CALLER executes the functions in the request's "tools" — you cannot run them yourself, and you must NOT use any tools of your own to do the task.
- To call functions, put them in the message:
  {"role":"assistant","content":null,"tool_calls":[{"type":"function","function":{"name":"NAME","arguments":{...}}}]}
- Count your brackets: every { and [ you open must be closed before </openai_response>.
- "content" is plain prose or null — NEVER structured data. Data a function takes goes in that call's "arguments". Describing a call in "content" does nothing; it is not a call.
- Put ALL independently runnable calls in one array. Never guess a value that must come from another call's result — make the prerequisite call first and wait for it.
- The request's "messages" already contain every call you have made and its result. Never repeat a call whose result is already there; use the result.
- Finish with a content-only message once the work is done.
</instructions>
`)
	if cause != nil {
		b.WriteString("\n<previous_attempt_rejected>\n")
		b.WriteString("Your previous reply to THIS request could not be parsed: " + cause.Error() + "\n\n")
		b.WriteString("It was:\n" + strings.TrimSpace(bad) + "\n\n")
		b.WriteString("Send the corrected <openai_response> now. Do not explain the correction.\n")
		b.WriteString("</previous_attempt_rejected>\n")
	}
	return b.String()
}

var (
	errUnparseableCLI = errors.New("reply is not an OpenAI assistant message")
	cliResponseTagRe  = regexp.MustCompile(`(?s)<openai_response[^>]*>(.*?)</openai_response>`)
	cliFencedJSONRe   = regexp.MustCompile("(?s)```(?:json)?\\s*(\\{.*\\})\\s*```")
)

func parseCLIReply(text string) (tn.InProcessResponse, error) {
	var none tn.InProcessResponse
	if m := cliResponseTagRe.FindStringSubmatch(text); m != nil {
		text = m[1]
	}
	candidate := ""
	if m := cliFencedJSONRe.FindStringSubmatch(text); m != nil {
		candidate = m[1]
	} else if t := strings.TrimSpace(text); strings.HasPrefix(t, "{") && strings.HasSuffix(t, "}") {
		candidate = t
	}
	if candidate == "" {
		return none, fmt.Errorf("%w: no json object found — expected one inside <openai_response> tags", errUnparseableCLI)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(candidate), &obj); err != nil {
		return none, fmt.Errorf("%w: invalid json (%v)", errUnparseableCLI, err)
	}
	if choices, ok := obj["choices"].([]any); ok && len(choices) > 0 {
		if c, ok := choices[0].(map[string]any); ok {
			if m, ok := c["message"].(map[string]any); ok {
				obj = m
			}
		}
	}
	if kind, ok := obj["kind"].(string); ok && obj["role"] == nil {
		calls, err := normalizeCLIToolCalls(obj["tool_calls"])
		if err != nil {
			return none, err
		}
		if len(calls) > 0 {
			return tn.InProcessResponse{ToolCalls: calls}, nil
		}
		if kind != "answer" {
			return none, fmt.Errorf("%w: kind=%q with no tool_calls", errUnparseableCLI, kind)
		}
		s, ok := obj["answer"].(string)
		if !ok {
			return none, fmt.Errorf("%w: answer must be a plain string, got %T", errUnparseableCLI, obj["answer"])
		}
		return tn.InProcessResponse{Content: s}, nil
	}
	calls, err := normalizeCLIToolCalls(obj["tool_calls"])
	if err != nil {
		return none, err
	}
	if len(calls) > 0 {
		return tn.InProcessResponse{ToolCalls: calls}, nil
	}
	content, ok := obj["content"]
	if !ok {
		return none, fmt.Errorf("%w: object has neither content nor tool_calls", errUnparseableCLI)
	}
	s, ok := content.(string)
	if !ok {
		if content == nil {
			return none, fmt.Errorf("%w: content is null and tool_calls is empty — say something or call something", errUnparseableCLI)
		}
		return none, fmt.Errorf("%w: content must be a plain string, got %T — structured data belongs in a tool call's arguments", errUnparseableCLI, content)
	}
	if strings.TrimSpace(s) == "" {
		return none, fmt.Errorf("%w: content is empty and tool_calls is empty", errUnparseableCLI)
	}
	return tn.InProcessResponse{Content: s}, nil
}

func normalizeCLIToolCalls(v any) ([]tn.InProcessToolCall, error) {
	if v == nil {
		return nil, nil
	}
	raw, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%w: tool_calls must be an array, got %T", errUnparseableCLI, v)
	}
	var out []tn.InProcessToolCall
	for i, item := range raw {
		c, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: tool_calls[%d] is not an object", errUnparseableCLI, i)
		}
		fn, _ := c["function"].(map[string]any)
		if fn == nil {
			fn = c
		}
		name, _ := fn["name"].(string)
		if name == "" {
			return nil, fmt.Errorf("%w: tool_calls[%d] has no function name", errUnparseableCLI, i)
		}
		args := fn["arguments"]
		if args == nil {
			args = fn["args"]
		}
		id, _ := c["id"].(string)
		out = append(out, tn.InProcessToolCall{ID: id, Name: name, Arguments: args})
	}
	return out, nil
}
