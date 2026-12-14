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

func isAdapterStyle(style string) bool {
	s := strings.ToLower(strings.TrimSpace(style))
	return s == "acp" || s == "cli" || s == "devin"
}

func adapterEndpointLabel(p Profile) string {
	style := strings.ToLower(strings.TrimSpace(p.Style))
	target := firstNonEmpty(p.Preset, filepath.Base(p.Command))
	if target == "" || target == "." {
		return style
	}
	return style + ":" + target
}

func validateAdapterProfile(name string, p Profile) error {
	style := strings.ToLower(strings.TrimSpace(p.Style))
	preset := strings.ToLower(strings.TrimSpace(p.Preset))
	switch style {
	case "acp":
		if preset == "" && p.Command == "" {
			return fmt.Errorf("profile %q (style acp) needs --preset devin|opencode or --command CMD", name)
		}
		if preset != "" && preset != "devin" && preset != "opencode" && preset != "freehand" {
			return fmt.Errorf("profile %q: unknown acp preset %q (use devin, opencode, freehand, or --command)", name, p.Preset)
		}
		return nil
	case "cli":
		if preset == "" && p.Command == "" {
			return fmt.Errorf("profile %q (style cli) needs --preset claude|devin|opencode|copilot|gemini|freehand or --command CMD", name)
		}
		switch preset {
		case "", "claude", "devin", "opencode", "copilot", "gemini", "codex", "freehand", "muse":
			return nil
		default:
			return fmt.Errorf("profile %q: unknown cli preset %q (use claude, devin, opencode, copilot, gemini, codex, freehand, muse, or --command)", name, p.Preset)
		}
	case "devin":
		// Native backend: credentials come from Devin's own store, so no
		// base_url/model/key_env is required.
		return nil
	default:
		return nil
	}
}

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
func buildACPClient(ctx context.Context, p Profile, cwd string, stderr io.Writer) (*acpAdapter, string, error) {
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
	reqTimeout := 30 * time.Second
	if p.TimeoutMs > 0 {
		reqTimeout = time.Duration(p.TimeoutMs) * time.Millisecond
	}
	acp, err := tn.LoadACP(ctx, tn.ACPOptions{
		Command:        command,
		Args:           args,
		Env:            envMapToSlice(p.Env),
		Cwd:            absCwd,
		Mode:           mode,
		Model:          acpModel,
		RequestTimeout: reqTimeout,
		Stderr:         stderr,
	})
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
	images  bool // the CLI takes image files via -i (codex exec)
	// claudeJSON: the claude preset runs with --output-format json, so the reply carries usage.
	claudeJSON bool
	// museJSON: the muse preset runs with --json, so the reply is an event stream with usage.
	museJSON bool
	// native: the CLI runs its own agent; send plain text and take plain text back.
	native bool
	// commands are served to the CLI as MCP tools for the run (muse only).
	commands []ToolCommand
	// onCache receives the CLI's own prompt-cache read/write counts per call.
	onCache func(read, write int)
}

var claudePresetArgs = []string{
	"-p",
	"--tools", "",
	"--disable-slash-commands",
	"--strict-mcp-config",
	"--setting-sources", "",
	"--no-session-persistence",
}

func buildCLIAdapter(p Profile, cwd string) (*cliAdapter, string, error) {
	preset := strings.ToLower(strings.TrimSpace(p.Preset))
	var (
		bin   string
		args  []string
		stdin bool
	)
	switch preset {
	case "claude":
		bin = "claude"
		args = append(append([]string{}, claudePresetArgs...), "--output-format", "json")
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
	case "muse":
		bin = "muse"
		args = museArgs(normCore(p) == CoreNative)
		if p.Model != "" {
			args = append(args, "--model", p.Model)
		}
		if off := museSkillsOff(firstNonEmpty(p.Command, bin)); off != "" {
			args = append(args, "-c", off)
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
	modelLabel := firstNonEmpty(p.Model, preset, filepath.Base(bin))
	return &cliAdapter{
		bin:        bin,
		args:       args,
		env:        envMapToSlice(p.Env),
		cwd:        cwd,
		stdin:      stdin,
		timeout:    timeout,
		repairs:    repairs,
		images:     preset == "codex" && p.Command == "",
		claudeJSON: preset == "claude" && p.Command == "",
		museJSON:   preset == "muse",
		native:     normCore(p) == CoreNative,
		commands:   p.Commands,
	}, modelLabel, nil
}

func (a *cliAdapter) Generate(req tn.InProcessRequest) (tn.InProcessResponse, error) {
	sanitized, media := extractMediaFromBody(req.Body)
	if len(media) > 0 {
		if !a.images {
			return tn.InProcessResponse{}, errNoMedia("cli (" + a.bin + ")")
		}
		paths, cleanup, err := materializeImages(media)
		defer cleanup()
		if err != nil {
			return tn.InProcessResponse{}, err
		}
		cp := *a
		args := []string{a.args[0]}
		for _, p := range paths {
			args = append(args, "-i", p)
		}
		cp.args = append(args, a.args[1:]...)
		a = &cp
	}
	body, err := json.MarshalIndent(sanitized, "", "  ")
	if err != nil {
		return tn.InProcessResponse{}, fmt.Errorf("cli adapter: encode request: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), a.timeout)
	defer cancel()
	if a.native {
		prompt, err := nativePrompt(sanitized)
		if err != nil {
			return tn.InProcessResponse{}, err
		}
		reply, usage, err := a.ask(ctx, prompt)
		if err != nil {
			return tn.InProcessResponse{}, err
		}
		if strings.TrimSpace(reply) == "" {
			return tn.InProcessResponse{}, fmt.Errorf("cli adapter (%s): empty answer", a.bin)
		}
		return tn.InProcessResponse{Content: strings.TrimSpace(reply), Usage: usage}, nil
	}

	var lastBad string
	var lastCause error
	var usage *tn.InProcessUsage
	for attempt := 0; attempt <= a.repairs; attempt++ {
		prompt := buildCLIAdapterPrompt(body, lastBad, lastCause)
		reply, u, err := a.ask(ctx, prompt)
		if err != nil {
			return tn.InProcessResponse{}, err
		}
		usage = addInProcUsage(usage, u)
		parsed, parseErr := parseCLIReply(reply)
		if parseErr == nil {
			parsed.Usage = usage
			return parsed, nil
		}
		lastBad, lastCause = reply, parseErr
	}
	return tn.InProcessResponse{}, fmt.Errorf("cli adapter: reply failed validation after %d repair(s): %w", a.repairs, lastCause)
}

// ask runs the CLI once and unwraps presets whose output carries usage.
func (a *cliAdapter) ask(ctx context.Context, prompt string) (string, *tn.InProcessUsage, error) {
	reply, err := a.execOnce(ctx, prompt)
	var u *tn.InProcessUsage
	var cr, cw int
	switch {
	case a.museJSON:
		if err != nil && strings.TrimSpace(reply) == "" {
			return "", nil, err // muse stopped before its first event
		}
		if reply, u, cr, err = unwrapMuseJSON(reply); err != nil {
			return "", nil, err
		}
	case err != nil:
		return "", nil, err
	case a.claudeJSON:
		reply, u, cr, cw = unwrapClaudeJSON(reply)
	default:
		return reply, nil, nil
	}
	if a.onCache != nil {
		a.onCache(cr, cw)
	}
	return reply, u, nil
}

// serveCommands gives one muse run the profile's commands as MCP tools. Muse loads MCP
// servers only in a trusted workspace, so it runs in an empty temporary folder that is
// trusted for this run alone; the caller's folder is never trusted or read.
func (a *cliAdapter) serveCommands() (args []string, dir string, cleanup func(), err error) {
	exe, err := askxBinary()
	if err != nil {
		return nil, "", nil, err
	}
	tmp, err := os.MkdirTemp("", "askx-tools-*")
	if err != nil {
		return nil, "", nil, err
	}
	cleanup = func() { os.RemoveAll(tmp) }
	spec := filepath.Join(tmp, "tools.json")
	dir = filepath.Join(tmp, "work")
	b, err := json.Marshal(a.commands)
	if err == nil {
		err = os.WriteFile(spec, b, 0o600)
	}
	if err == nil {
		err = os.Mkdir(dir, 0o700)
	}
	if err != nil {
		cleanup()
		return nil, "", nil, err
	}
	server, _ := json.Marshal(map[string]any{"command": exe, "args": []string{"tool-server", spec}})
	return []string{"--trust-workspace", "-c", "mcpServers.askx=" + string(server)}, dir, cleanup, nil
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

	dir := a.cwd
	if len(a.commands) > 0 {
		extra, work, cleanup, err := a.serveCommands()
		if err != nil {
			return "", fmt.Errorf("cli adapter: %w", err)
		}
		defer cleanup()
		argv, dir = append(argv, extra...), work
	}
	cmd := exec.CommandContext(ctx, a.bin, argv...)
	cmd.Dir = dir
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
			err = fmt.Errorf("cli adapter (%s): %v: %s", a.bin, err, firstLine(msg, 300))
		} else {
			err = fmt.Errorf("cli adapter (%s): %w", a.bin, err)
		}
		if a.museJSON {
			return stdout.String(), err // the event stream says why it failed
		}
		return "", err
	}
	return stdout.String(), nil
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
