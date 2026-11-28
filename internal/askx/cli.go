// Package askx is the askx completion CLI: one request in, compact JSON out.
package askx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// Exit codes.
const (
	ExitOK         = 0
	ExitError      = 1 // model / endpoint / tool runtime failure
	ExitUsage      = 2 // bad flags or no input
	ExitConfig     = 3 // profile / config problem
	ExitIncomplete = 4 // a limit (max turns) stopped the run before an answer
	ExitIO         = 5 // reading input or writing output failed
	ExitDenied     = 6 // a permission policy denied a tool call; the run was stopped
)

// Version is set at build time.
var Version = "0.1.0-dev"

// IO is the process boundary, injectable for tests.
type IO struct {
	Stdin      io.Reader
	StdinPiped bool
	Stdout     io.Writer
	Stderr     io.Writer
	Env        func(string) string // nil = os.Getenv
}

type response struct {
	Status string   `json:"status"`
	Answer *string  `json:"answer,omitempty"`
	Data   any      `json:"data,omitempty"`
	Files  []string `json:"files,omitempty"`
	Error  string   `json:"error,omitempty"`
	// Denied lists every policy denial (exit 6).
	Denied []denial `json:"denied,omitempty"`
	// Session is echoed only when the caller passed --session.
	Session string `json:"session,omitempty"`
	// --full adds these.
	Profile    string      `json:"profile,omitempty"`
	Model      string      `json:"model,omitempty"`
	Turns      int         `json:"turns,omitempty"`
	DurationMs *int64      `json:"duration_ms,omitempty"`
	Usage      any         `json:"usage,omitempty"`
	ToolCalls  []ToolEvent `json:"tool_calls,omitempty"`
}

func emit(w io.Writer, r response) {
	b, _ := json.Marshal(r)
	fmt.Fprintln(w, string(b))
}

func fail(o IO, code int, format string, a ...any) int {
	emit(o.Stdout, response{Status: "error", Error: fmt.Sprintf(format, a...)})
	return code
}

// Main runs askx with args (without the program name) and returns the exit code.
func Main(args []string, o IO) int {
	if o.Env == nil {
		o.Env = os.Getenv
	}
	if len(args) > 0 {
		switch args[0] {
		case "profile", "profiles":
			return profileCmd(args[1:], o)
		case "init":
			return initCmd(args[1:], o)
		case "doctor":
			return doctorCmd(args[1:], o)
		case "audit":
			return auditCmd(args[1:], o)
		case "session":
			return sessionCmd(args[1:], o)
		case "help", "-h", "--help":
			t := ""
			if len(args) > 1 {
				t = args[1]
			}
			s, ok := helpTopic(t)
			if !ok {
				fmt.Fprintln(o.Stderr, "askx: no help topic", t)
				return ExitUsage
			}
			fmt.Fprint(o.Stdout, s)
			return ExitOK
		case "install":
			return installCmd(args[1:], o, false)
		case "uninstall":
			return installCmd(args[1:], o, true)
		case "skill":
			fmt.Fprint(o.Stdout, skillText)
			return ExitOK
		case "version", "--version":
			fmt.Fprintln(o.Stdout, "askx "+Version)
			return ExitOK
		case "ask":
			args = args[1:]
		}
	}
	return ask(args, o)
}

type denial struct {
	Tool   string `json:"tool"`
	Reason string `json:"reason"`
}

// errPolicyDenied aborts the ToolNexus run from a BeforeTool hook.
var errPolicyDenied = errors.New("askx policy denied a tool call")

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(s string) error { *m = append(*m, s); return nil }

// parseInterspersed lets flags and positionals mix (askx "q" -o out.txt).
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		if args[0] == "--" {
			return append(pos, args[1:]...), nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

type askFlags struct {
	profile, model, baseURL, style, keyEnv, out, session, system, mcp, schema string
	files, skills, disable                                                    multi
	noTools, withTools, verbose, noBash, jsonOut, full, text                  bool
	stream, streamJSON                                                        bool
	workdir                                                                   string
	maxTurns, maxTokens, timeoutMs                                            int
}

func ask(args []string, o IO) int {
	var f askFlags
	fs := flag.NewFlagSet("askx", flag.ContinueOnError)
	fs.SetOutput(o.Stderr)
	fs.StringVar(&f.profile, "profile", "", "profile name (default: the configured default)")
	fs.StringVar(&f.profile, "p", "", "short for --profile")
	fs.StringVar(&f.model, "model", "", "override the profile's model")
	fs.StringVar(&f.baseURL, "base-url", "", "override the profile's endpoint")
	fs.StringVar(&f.style, "style", "", "openai | anthropic | acp | cli")
	fs.StringVar(&f.keyEnv, "key-env", "", "NAME of the env var holding the API key")
	fs.Var(&f.files, "f", "input file (repeatable)")
	fs.Var(&f.files, "file", "input file (repeatable)")
	fs.StringVar(&f.out, "o", "", "write the answer to this file; stdout gets {status, files}")
	fs.StringVar(&f.out, "out", "", "same as -o")
	fs.StringVar(&f.session, "session", "", "session id: continue (or start) a stored conversation")
	fs.StringVar(&f.system, "system", "", "extra system instruction (e.g. output format)")
	fs.StringVar(&f.schema, "schema", "", "JSON Schema (file path or inline JSON) to validate the final answer against")
	fs.StringVar(&f.mcp, "with-mcp", "", "path to an mcp.json to add for this call")
	fs.Var(&f.skills, "skills-dir", "skills directory to add (repeatable)")
	fs.Var(&f.disable, "disable-tool", "drop a tool by name (repeatable)")
	fs.BoolVar(&f.noTools, "no-tools", false, "completion only: no tools at all")
	fs.BoolVar(&f.noBash, "no-bash", false, "drop the bash tool for this call")
	fs.StringVar(&f.workdir, "workdir", "", "run in this directory; write/edit stay inside it")
	fs.BoolVar(&f.withTools, "with-tools", false, "accepted for compatibility; tools are on by default")
	fs.BoolVar(&f.verbose, "v", false, "diagnostics (tool trace, usage) on stderr")
	fs.BoolVar(&f.jsonOut, "json", false, "one JSON line on stdout (scripts); the default is plain text")
	fs.BoolVar(&f.full, "full", false, "JSON with everything: tool calls, usage, timing, files (implies --json)")
	fs.BoolVar(&f.text, "text", false, "plain text output (the default; accepted for explicitness)")
	fs.BoolVar(&f.stream, "stream", false, "stream assistant text deltas to stdout as they arrive (plain text, zero ANSI)")
	fs.BoolVar(&f.streamJSON, "stream-json", false, "stream typed NDJSON events (text, tool_call, tool_result, denied, done, error) to stdout")
	fs.IntVar(&f.maxTurns, "max-turns", 0, "cap on model round trips")
	fs.IntVar(&f.maxTokens, "max-tokens", 0, "cap on tokens per completion (default: model default)")
	fs.IntVar(&f.timeoutMs, "timeout-ms", 0, "whole-request deadline")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return fail(o, ExitUsage, "%v (askx help)", err)
	}

	streamMode := f.stream || f.streamJSON
	jsonMode := (f.jsonOut || f.full) && !f.streamJSON
	var streamMu sync.Mutex
	// bad reports an ask-path error: NDJSON error in --stream-json, JSON on stdout in --json, text on stderr otherwise.
	bad := func(code int, format string, a ...any) int {
		msg := fmt.Sprintf(format, a...)
		if f.streamJSON {
			ec := code
			emitStreamJSON(o.Stdout, &streamMu, StreamEvent{
				Type:     "error",
				Status:   "error",
				Error:    msg,
				Session:  f.session,
				ExitCode: &ec,
			})
		} else if jsonMode {
			emit(o.Stdout, response{Status: "error", Error: msg})
		} else {
			fmt.Fprintln(o.Stderr, "askx:", msg)
		}
		return code
	}
	if f.stream && f.streamJSON {
		return bad(ExitUsage, "--stream and --stream-json cannot be used together")
	}
	if f.stream && (f.jsonOut || f.full) {
		return bad(ExitUsage, "--stream cannot be combined with --json or --full; use --stream-json for NDJSON")
	}
	if f.streamJSON && f.jsonOut {
		return bad(ExitUsage, "--stream-json cannot be combined with --json")
	}
	if f.streamJSON && f.text {
		return bad(ExitUsage, "--stream-json cannot be combined with --text")
	}
	h := home(o.Env)
	cfg, err := loadConfig(h)
	if err != nil {
		return bad(ExitConfig, "%v", err)
	}
	lookup := envLookup(o.Env, loadEnvFiles(o.Env))
	expandVal(&f.workdir, lookup)
	expandVal(&f.out, lookup)
	expandVal(&f.mcp, lookup)
	if !strings.HasPrefix(strings.TrimSpace(f.schema), "{") {
		expandVal(&f.schema, lookup)
	}
	sc, scErr := loadSchema(f.schema)
	if scErr != nil {
		return bad(ExitConfig, "%v", scErr)
	}
	for i := range f.skills {
		expandVal(&f.skills[i], lookup)
	}
	for i := range f.files {
		expandVal(&f.files[i], lookup)
	}
	name := firstNonEmpty(f.profile, o.Env("ASKX_PROFILE"), cfg.DefaultProfile, "default")
	pp, ok := cfg.Profiles[name]
	if !ok {
		return bad(ExitConfig, "no profile %q (askx profile list)", name)
	}
	p := *pp
	// env expansion + credential resolution: raw token, ${VAR} or key_env NAME.
	expandVal(&p.BaseURL, lookup)
	expandVal(&p.Model, lookup)
	expandVal(&p.Token, lookup)
	expandVal(&p.Command, lookup)
	for i := range p.Args {
		expandVal(&p.Args[i], lookup)
	}
	if len(p.Env) > 0 {
		envExpanded := make(map[string]string, len(p.Env))
		for k, v := range p.Env {
			expandVal(&v, lookup)
			envExpanded[k] = v
		}
		p.Env = envExpanded
	}
	expandVal(&p.SystemPrompt, lookup)
	expandVal(&p.McpConfig, lookup)
	for i := range p.SkillsDirs {
		expandVal(&p.SkillsDirs[i], lookup)
	}
	if p.Permissions != nil {
		expandVal(&p.Permissions.Workdir, lookup)
	}
	token := p.Token
	if token == "" && p.KeyEnv != "" {
		token = lookup(p.KeyEnv)
	}
	// precedence: flag > env > profile
	p.BaseURL = firstNonEmpty(f.baseURL, o.Env("ASKX_BASE_URL"), p.BaseURL)
	p.Model = firstNonEmpty(f.model, o.Env("ASKX_MODEL"), p.Model)
	p.Style = strings.ToLower(firstNonEmpty(f.style, p.Style, "openai"))
	if f.keyEnv != "" && looksLikeSecret(f.keyEnv) {
		return bad(ExitUsage, "--key-env takes an env var NAME, not a key value (value not shown)")
	}
	p.KeyEnv = firstNonEmpty(f.keyEnv, p.KeyEnv)
	if looksLikeSecret(p.KeyEnv) {
		return bad(ExitConfig, "profile %q key_env is not an env var NAME (value not shown); fix with askx profile edit %s --key-env NAME", name, name)
	}
	if f.maxTurns > 0 {
		p.MaxTurns = f.maxTurns
	}
	if f.maxTokens > 0 {
		p.MaxTokens = f.maxTokens
	}
	if f.timeoutMs > 0 {
		p.TimeoutMs = f.timeoutMs
	}
	if isAdapterStyle(p.Style) {
		if err := validateAdapterProfile(name, p); err != nil {
			return bad(ExitConfig, "%v", err)
		}
		if streamMode && p.Style == "cli" {
			return bad(ExitConfig, "profile %q uses style %q, which cannot stream; omit --stream/--stream-json or use an openai, anthropic, or acp profile", name, p.Style)
		}
	} else {
		if p.BaseURL == "" || p.Model == "" {
			return bad(ExitConfig, "profile %q needs base_url and model (askx profile edit %s --base-url URL --model M)", name, name)
		}
		if p.KeyEnv != "" && token == "" && o.Env(p.KeyEnv) == "" {
			return bad(ExitConfig, "env var %s (profile %q key_env) is not set; run under: sec run %s -- askx ...", p.KeyEnv, name, p.KeyEnv)
		}
	}
	toolsOn := p.toolsOn() && !f.noTools
	if f.withTools {
		toolsOn = true
	}

	prompt, perr := buildPrompt(pos, f.files, o)
	if perr != nil {
		return bad(ExitIO, "%v", perr)
	}
	if strings.TrimSpace(prompt) == "" {
		return bad(ExitUsage, "no input: give a prompt, -f FILE, or pipe stdin")
	}

	rid := newID()
	ep := hostOnly(p.BaseURL)
	if isAdapterStyle(p.Style) {
		ep = adapterEndpointLabel(p)
	}
	rec := Record{TS: time.Now().UTC().Format(time.RFC3339), RequestID: rid, SessionID: f.session,
		Profile: name, Model: p.Model, Endpoint: ep, Tools: toolsOn}
	start := time.Now()
	var (
		streamWroteAny bool
		streamLastByte byte
		streamSawTool  bool
	)
	onStreamEvent := func(ev StreamEvent) {
		if f.streamJSON {
			emitStreamJSON(o.Stdout, &streamMu, ev)
			return
		}
		if !f.stream {
			return
		}
		streamMu.Lock()
		defer streamMu.Unlock()
		switch ev.Type {
		case "text":
			if ev.Delta == "" {
				return
			}
			if streamWroteAny && streamSawTool && streamLastByte != '\n' {
				fmt.Fprint(o.Stdout, "\n")
			}
			streamSawTool = false
			fmt.Fprint(o.Stdout, ev.Delta)
			streamWroteAny = true
			streamLastByte = ev.Delta[len(ev.Delta)-1]
		case "tool_call", "tool_result":
			if streamWroteAny {
				streamSawTool = true
			}
		}
	}
	finish := func(code int, r response) int {
		rec.DurationMs = time.Since(start).Milliseconds()
		rec.Status, rec.Exit, rec.Error = r.Status, code, r.Error
		if f.session != "" {
			r.Session = f.session
		}
		if p.Audit != nil && p.Audit.LogContent {
			rec.Prompt = prompt
			if r.Answer != nil {
				rec.Answer = *r.Answer
			}
		}
		if err := writeAudit(h, p.Audit, rec); err != nil {
			fmt.Fprintln(o.Stderr, "askx: audit write failed:", err)
		}
		if f.verbose {
			fmt.Fprintf(o.Stderr, "askx: request=%s profile=%s model=%s turns=%d tools=%d %dms\n", rid, name, p.Model, rec.Turns, len(rec.ToolCalls), rec.DurationMs)
		}
		if f.streamJSON {
			dms := rec.DurationMs
			ec := code
			if code == ExitOK {
				ev := StreamEvent{
					Type:       "done",
					Status:     "ok",
					Data:       r.Data,
					Files:      r.Files,
					Session:    r.Session,
					Profile:    name,
					Model:      p.Model,
					Turns:      rec.Turns,
					DurationMs: &dms,
					Usage:      rec.Usage,
					ExitCode:   &ec,
				}
				if r.Answer != nil {
					ev.Answer = *r.Answer
				}
				if f.full {
					ev.ToolCalls = rec.ToolCalls
				}
				emitStreamJSON(o.Stdout, &streamMu, ev)
			} else {
				var dnOut []Denial
				for _, d := range r.Denied {
					dnOut = append(dnOut, Denial{Tool: d.Tool, Reason: d.Reason})
				}
				emitStreamJSON(o.Stdout, &streamMu, StreamEvent{
					Type:       "error",
					Status:     "error",
					Error:      r.Error,
					Denied:     dnOut,
					Files:      r.Files,
					Session:    r.Session,
					DurationMs: &dms,
					ExitCode:   &ec,
				})
			}
			return code
		}
		if f.stream {
			streamMu.Lock()
			if streamWroteAny && streamLastByte != '\n' {
				fmt.Fprint(o.Stdout, "\n")
			} else if !streamWroteAny && code == ExitOK && r.Answer != nil && *r.Answer != "" {
				fmt.Fprintln(o.Stdout, *r.Answer)
			}
			streamMu.Unlock()
			if code == ExitOK {
				return code
			}
			if r.Error != "" {
				fmt.Fprintln(o.Stderr, "askx:", r.Error)
			}
			for _, d := range r.Denied {
				fmt.Fprintf(o.Stderr, "askx: denied %s: %s\n", d.Tool, d.Reason)
			}
			return code
		}
		if jsonMode {
			if f.full {
				dms := rec.DurationMs
				r.Profile, r.Model, r.Turns, r.DurationMs, r.Usage, r.ToolCalls =
					name, p.Model, rec.Turns, &dms, rec.Usage, rec.ToolCalls
			}
			emit(o.Stdout, r)
			return code
		}
		// text mode: the answer on stdout; errors and denials on stderr, exit code decides.
		if code == ExitOK {
			if r.Answer != nil {
				fmt.Fprintln(o.Stdout, *r.Answer)
			}
			return code
		}
		if r.Error != "" {
			fmt.Fprintln(o.Stderr, "askx:", r.Error)
		}
		for _, d := range r.Denied {
			fmt.Fprintf(o.Stderr, "askx: denied %s: %s\n", d.Tool, d.Reason)
		}
		return code
	}

	cwd, _ := os.Getwd()
	if f.workdir != "" {
		if p.Permissions == nil {
			p.Permissions = &Permissions{}
		} else {
			cp := *p.Permissions
			p.Permissions = &cp
		}
		p.Permissions.Workdir = f.workdir
	}
	pol, perr2 := buildPolicy(p, cwd, f.noBash)
	if perr2 != nil {
		return finish(ExitConfig, response{Status: "error", Error: perr2.Error()})
	}
	if pol.workdir != cwd {
		if err := os.Chdir(pol.workdir); err != nil {
			return finish(ExitConfig, response{Status: "error", Error: "workdir: " + err.Error()})
		}
		defer os.Chdir(cwd)
		cwd = pol.workdir
	}
	workReal := realPath(cwd)
	ctx := context.Background()
	var tk *tn.Toolkit
	if toolsOn {
		opts := tn.Options{DisableTools: append(append([]string{}, p.DisableTools...), f.disable...),
			// ToolNexus resolves every file builtin's paths (apply_patch text included) against
			// the workdir and, confined, refuses canonical paths outside it, symlinks included.
			Builtins: tn.BuiltinsConfig{BaseDir: cwd, ConfineToBaseDir: !pol.outside}}
		if f.noBash || (p.Permissions != nil && strings.EqualFold(p.Permissions.Bash, "deny")) {
			opts.DisableTools = append(opts.DisableTools, "bash", "bash_output", "kill_shell")
		}
		if m := firstNonEmpty(f.mcp, p.McpConfig); m != "" {
			mc, err := loadMcpExpanded(m)
			if err != nil {
				return finish(ExitConfig, response{Status: "error", Error: err.Error()})
			}
			opts.McpConfig = mc
		}
		opts.SkillsDir = append(append([]string{}, p.SkillsDirs...), f.skills...)
		tk, err = tn.CreateToolkit(ctx, opts)
		if err != nil {
			return finish(ExitConfig, response{Status: "error", Error: "toolkit: " + err.Error()})
		}
		defer tk.Close()
	}

	var mu sync.Mutex
	changed := map[string]bool{}
	var denied []denial
	destructiveCall := map[string]bool{}
	hooks := &tn.Hooks{
		BeforeTool: func(_ context.Context, ev tn.BeforeToolEvent) (*tn.ToolOverride, error) {
			if isDestructive(ev) {
				mu.Lock()
				destructiveCall[ev.ID] = true
				mu.Unlock()
			}
			if ev.Name == "bash" {
				cmd, _ := ev.Args["command"].(string)
				if why := pol.checkCommand(cmd); why != "" {
					mu.Lock()
					rec.ToolCalls = append(rec.ToolCalls, ToolEvent{Name: "bash", Decision: "deny", Reason: why, Command: redactCommand(cmd)})
					denied = append(denied, denial{"bash", why})
					mu.Unlock()
					if f.streamJSON {
						emitStreamJSON(o.Stdout, &streamMu, StreamEvent{Type: "denied", Tool: "bash", Reason: why})
					}
					return nil, errPolicyDenied
				}
			}
			if ev.Name != "bash" && isDestructive(ev) && !pol.outside {
				for _, tp := range toolPaths(ev.Args) {
					abs := tp
					if !filepath.IsAbs(abs) {
						abs = filepath.Join(cwd, abs)
					}
					if insideReal(workReal, cwd, tp) && hardlinked(realPath(abs)) {
						reason := "hardlinked file: " + tp
						mu.Lock()
						rec.ToolCalls = append(rec.ToolCalls, ToolEvent{Name: ev.Name, Decision: "deny", Reason: "hardlinked file", Path: tp})
						denied = append(denied, denial{ev.Name, reason})
						mu.Unlock()
						if f.streamJSON {
							emitStreamJSON(o.Stdout, &streamMu, StreamEvent{Type: "denied", Tool: ev.Name, Reason: reason})
						}
						return nil, errPolicyDenied
					}
					if !insideReal(workReal, cwd, tp) {
						reason := "outside working directory: " + tp
						mu.Lock()
						rec.ToolCalls = append(rec.ToolCalls, ToolEvent{Name: ev.Name, Decision: "deny", Reason: "outside working directory", Path: tp})
						denied = append(denied, denial{ev.Name, reason})
						mu.Unlock()
						if f.streamJSON {
							emitStreamJSON(o.Stdout, &streamMu, StreamEvent{Type: "denied", Tool: ev.Name, Reason: reason})
						}
						return nil, errPolicyDenied
					}
				}
			}
			return nil, nil
		},
		AfterTool: func(_ context.Context, ev tn.AfterToolEvent) (*tn.ToolOverride, error) {
			path := argPath(ev.Args)
			te := ToolEvent{Name: ev.Name, OK: !ev.Result.IsError, Decision: "allow", Path: path}
			if ev.Name == "bash" {
				cmd, _ := ev.Args["command"].(string)
				te.Command = redactCommand(cmd)
			}
			if ev.Result.IsError {
				te.Error = redactCommand(firstLine(ev.Result.Output, 200))
			}
			mu.Lock()
			rec.ToolCalls = append(rec.ToolCalls, te)
			if !ev.Result.IsError && ev.Name != "bash" && (destructiveCall[ev.ID] || fileWriters[ev.Name]) {
				for _, tp := range toolPaths(ev.Args) {
					changed[relTo(cwd, tp)] = true
				}
			}
			mu.Unlock()
			if f.verbose {
				fmt.Fprintf(o.Stderr, "askx: tool %s ok=%v %s\n", ev.Name, te.OK, path)
			}
			return nil, nil
		},
	}

	sys := firstNonEmpty(p.SystemPrompt, defaultSystem)
	if f.out != "" {
		sys += " Your reply is written verbatim to the file " + filepath.Base(f.out) + ": reply with only the file content, no commentary and no code fences."
	}
	if f.system != "" {
		sys += " " + f.system
	}
	if sc != nil {
		sys += "\n\n" + sc.systemInstruction()
	}
	var store tn.ConversationStore
	if f.session != "" {
		st, err := tn.NewFileConversationStore(filepath.Join(h, "sessions"))
		if err != nil {
			return finish(ExitConfig, response{Status: "error", Error: "session store: " + err.Error()})
		}
		store = st
	}
	var client *tn.Client
	switch p.Style {
	case "acp":
		var acpStderr io.Writer
		if f.verbose {
			acpStderr = o.Stderr
		}
		acpClient, modelLabel, err := buildACPClient(ctx, p, cwd, acpStderr)
		if err != nil {
			return finish(ExitError, response{Status: "error", Error: concise(err)})
		}
		defer acpClient.Close()
		p.Model, rec.Model = modelLabel, modelLabel
		ioOpts := tn.InProcessOptions{
			Model:          modelLabel,
			Generate:       acpClient.Generate,
			GenerateStream: acpClient.GenerateStream,
			SystemPrompt:   sys,
			MaxTurns:       p.MaxTurns,
			TimeoutMs:      p.TimeoutMs,
			Hooks:          hooks,
			Store:          store,
		}
		if p.MaxTokens > 0 {
			ioOpts.RequestParams = map[string]any{"max_tokens": p.MaxTokens}
		}
		client = tn.CreateInProcessClient(ioOpts)
	case "cli":
		ca, modelLabel, err := buildCLIAdapter(p, cwd)
		if err != nil {
			return finish(ExitConfig, response{Status: "error", Error: err.Error()})
		}
		p.Model, rec.Model = modelLabel, modelLabel
		ioOpts := tn.InProcessOptions{
			Model:        modelLabel,
			Generate:     ca.Generate,
			SystemPrompt: sys,
			MaxTurns:     p.MaxTurns,
			TimeoutMs:    p.TimeoutMs,
			Hooks:        hooks,
			Store:        store,
		}
		if p.MaxTokens > 0 {
			ioOpts.RequestParams = map[string]any{"max_tokens": p.MaxTokens}
		}
		client = tn.CreateInProcessClient(ioOpts)
	default:
		co := tn.ClientOptions{BaseURL: p.BaseURL, Style: tn.ClientStyle(p.Style), Model: p.Model, APIKeyEnv: p.KeyEnv,
			SystemPrompt: sys, MaxTurns: p.MaxTurns, TimeoutMs: p.TimeoutMs, Hooks: hooks, StopRecovery: true, Store: store}
		if token != "" {
			co.APIKey, co.APIKeyEnv = token, "" // raw or ${VAR} token resolved from env/.env
		}
		if token == "" && p.KeyEnv == "" && !knownHost(p.BaseURL) {
			co.APIKey = "askx-no-key" // local servers need none; toolnexus refuses an empty key for unknown hosts
		}
		if p.MaxTokens > 0 {
			co.RequestParams = map[string]any{"max_tokens": p.MaxTokens}
		}
		client = tn.CreateClient(co)
	}
	var res tn.RunResult
	if streamMode {
		res, err = runClientStream(ctx, client, prompt, tk, f.session, onStreamEvent)
	} else if f.session != "" {
		res, err = client.Ask(ctx, prompt, tk, f.session)
	} else {
		res, err = client.Run(ctx, prompt, tk)
	}
	rec.Turns, rec.Usage = res.Turns, res.Usage
	for k := range changed {
		rec.Files = append(rec.Files, k)
	}
	sort.Strings(rec.Files)
	mu.Lock()
	dn := append([]denial{}, denied...)
	mu.Unlock()
	if len(dn) > 0 { // never status ok, never the model's paraphrase
		var rs []string
		for _, d := range dn {
			rs = append(rs, d.Reason)
		}
		return finish(ExitDenied, response{Status: "error", Error: "policy denied: " + strings.Join(rs, "; "), Denied: dn, Files: rec.Files})
	}
	if err != nil {
		return finish(ExitError, response{Status: "error", Error: concise(err)})
	}
	if res.Status == "incomplete" {
		return finish(ExitIncomplete, response{Status: "error", Error: "stopped by limit " + res.Limit + " before an answer; raise --max-turns", Files: rec.Files})
	}
	if res.Status == "pending" {
		return finish(ExitError, response{Status: "error", Error: "a tool asked for input; askx is non-interactive"})
	}
	var parsedData any
	if sc != nil {
		repairs := p.Repairs
		if repairs == 0 {
			repairs = 2
		} else if repairs < 0 {
			repairs = 0
		}
		validJSON, val, verr := sc.validate(res.Text)
		for attempt := 0; verr != nil && attempt < repairs; attempt++ {
			rp := sc.repairPrompt(res.Text, verr)
			var r2 tn.RunResult
			var rerr error
			if f.session != "" {
				r2, rerr = client.Ask(ctx, rp, nil, f.session)
			} else {
				r2, rerr = client.Run(ctx, rp, nil)
			}
			rec.Turns += r2.Turns
			rec.Usage = addUsage(rec.Usage, r2.Usage)
			if rerr != nil {
				return finish(ExitError, response{Status: "error", Error: concise(rerr), Files: rec.Files})
			}
			res.Text = r2.Text
			validJSON, val, verr = sc.validate(res.Text)
		}
		if verr != nil {
			return finish(ExitError, response{Status: "error", Error: "schema validation failed: " + verr.Error(), Files: rec.Files})
		}
		res.Text = validJSON
		parsedData = val
	}
	if f.out != "" {
		if err := writeFile(f.out, res.Text); err != nil {
			return finish(ExitIO, response{Status: "error", Error: err.Error()})
		}
		rel := relTo(cwd, f.out)
		if !changed[rel] {
			rec.Files = append(rec.Files, rel)
		}
		return finish(ExitOK, response{Status: "ok", Data: parsedData, Files: rec.Files})
	}
	if len(rec.Files) > 0 && strings.TrimSpace(res.Text) == "" {
		return finish(ExitOK, response{Status: "ok", Files: rec.Files})
	}
	ans := strings.TrimSpace(res.Text)
	return finish(ExitOK, response{Status: "ok", Answer: &ans, Data: parsedData, Files: rec.Files})
}

const defaultSystem = "Answer briefly and naturally; never pad. Use a tool only when the task needs it (reading or changing files, running a command); a plain question gets a plain answer. When you create or change files, do it with the tools and reply with one short line."

func buildPrompt(pos []string, files []string, o IO) (string, error) {
	var b strings.Builder
	b.WriteString(strings.Join(pos, " "))
	for _, p := range files {
		data, err := os.ReadFile(p)
		if err != nil {
			return "", fmt.Errorf("read input %s: %v", p, err)
		}
		fmt.Fprintf(&b, "\n\n<file path=%q>\n%s\n</file>", p, data)
	}
	if o.StdinPiped && o.Stdin != nil {
		data, err := io.ReadAll(o.Stdin)
		if err != nil {
			return "", fmt.Errorf("read stdin: %v", err)
		}
		if s := strings.TrimSpace(string(data)); s != "" {
			if b.Len() == 0 {
				b.WriteString(s)
			} else {
				fmt.Fprintf(&b, "\n\n<stdin>\n%s\n</stdin>", s)
			}
		}
	}
	return strings.TrimSpace(b.String()), nil
}

func writeFile(p, s string) error {
	if d := filepath.Dir(p); d != "" {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("write %s: %v", p, err)
		}
	}
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		return fmt.Errorf("write %s: %v", p, err)
	}
	return nil
}

func argPath(a map[string]any) string {
	for _, k := range []string{"path", "file_path", "notebook_path"} {
		if s, ok := a[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func inside(cwd, p string) bool {
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	r, err := filepath.Rel(cwd, filepath.Clean(p))
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}

func relTo(cwd, p string) string {
	if !filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	if r, err := filepath.Rel(cwd, p); err == nil && !strings.HasPrefix(r, "..") {
		return r
	}
	return p
}

func hostOnly(u string) string {
	x, err := url.Parse(u)
	if err != nil || x.Host == "" {
		return ""
	}
	return x.Scheme + "://" + x.Host
}

func knownHost(u string) bool {
	h := hostOnly(u)
	return h == "https://api.openai.com" || h == "https://api.anthropic.com" || h == "https://openrouter.ai"
}

func concise(err error) string {
	var pe *tn.ProviderError
	if errors.As(err, &pe) {
		return firstLine(pe.Error(), 400)
	}
	return firstLine(err.Error(), 400)
}

func firstLine(s string, n int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > n {
		s = s[:n] + "..."
	}
	return s
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

var _ = strconv.Itoa

// fileWriters are the ToolNexus builtins that change files, whatever their hints say.
var fileWriters = map[string]bool{"write": true, "edit": true, "multiedit": true, "apply_patch": true, "notebook_edit": true}

// isDestructive: any tool ToolNexus hints Destructive, plus the known file writers.
func isDestructive(ev tn.BeforeToolEvent) bool {
	return fileWriters[ev.Name] || (ev.Hints != nil && ev.Hints.Destructive)
}

// insideReal reports whether p (relative to cwd) really lies inside workReal, after symlinks.
func insideReal(workReal, cwd, p string) bool {
	if strings.HasPrefix(p, "~") {
		return false
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	r, err := filepath.Rel(workReal, realPath(p))
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}
