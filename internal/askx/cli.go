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
	"slices"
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
	ExitIncomplete = 4 // a limit (max turns, token/cost budget) stopped the run before an answer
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

	media []MemMedia // library: in-memory attachments (unexported; set by Request.Media)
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
	// Tokens is always set on success: input, output, cached (read), cache_write, total.
	Tokens *Tokens `json:"tokens,omitempty"`
	// --full adds these.
	Profile          string            `json:"profile,omitempty"`
	Model            string            `json:"model,omitempty"`
	Turns            int               `json:"turns,omitempty"`
	DurationMs       *int64            `json:"duration_ms,omitempty"`
	Usage            any               `json:"usage,omitempty"`
	CostUSD          float64           `json:"cost_usd,omitempty"`
	Reason           string            `json:"reason,omitempty"`
	ToolCalls        []ToolEvent       `json:"tool_calls,omitempty"`
	FallbackAttempts []FallbackAttempt `json:"fallback_attempts,omitempty"`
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
		case "jev", "jevx":
			return jevCmd(args[1:], o)
		case "init":
			return initCmd(args[1:], o)
		case "doctor":
			return doctorCmd(args[1:], o)
		case "models":
			return modelsCmd(args[1:], o)
		case "audit":
			return auditCmd(args[1:], o)
		case "clear", "new":
			return clearCmd(args[1:], o)
		case "session":
			return sessionCmd(args[1:], o)
		case "template", "templates":
			return templateCmd(args[1:], o)
		case "role", "roles":
			return roleCmd(args[1:], o)
		case "catalog":
			return catalogCmd(args[1:], o)
		case "warm":
			return warmCmd(args[1:], o)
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
			return skillCmd(args[1:], o)
		case "version", "--version":
			fmt.Fprintln(o.Stdout, "askx "+Version)
			return ExitOK
		case "tool-server":
			return toolServerCmd(args[1:], o)
		case "ask":
			args = args[1:]
		default:
			named, err := nameCommand(args, o)
			if err != nil {
				if slices.Contains(args, "--json") || slices.Contains(args, "--full") {
					return fail(o, ExitConfig, "%v", err)
				}
				fmt.Fprintln(o.Stderr, "askx:", err)
				return ExitConfig
			}
			args = named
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
	profile, model, baseURL, style, keyEnv, out, session, system, mcp, schema, template string
	files, skills, disable                                                              multi
	attach                                                                              multi
	noTools, withTools, verbose, noBash, jsonOut, full, text                            bool
	newSession, noSession, quiet                                                        bool
	stream, streamJSON                                                                  bool
	workdir                                                                             string
	coretools, role                                                                     string
	maxTurns, maxTokens, maxTokensBudget, timeoutMs                                     int
	maxCost                                                                             float64
}

func ask(args []string, o IO) int {
	var f askFlags
	fs := flag.NewFlagSet("askx", flag.ContinueOnError)
	fs.SetOutput(o.Stderr)
	fs.StringVar(&f.profile, "profile", "", "profile name (default: the configured default)")
	fs.StringVar(&f.profile, "p", "", "short for --profile")
	fs.StringVar(&f.role, "role", "", "the job: a ready-made role (dev, tester, reviewer, writer) or $ASKX_HOME/roles/NAME.md")
	fs.StringVar(&f.model, "model", "", "override the profile's model")
	fs.StringVar(&f.baseURL, "base-url", "", "override the profile's endpoint")
	fs.StringVar(&f.coretools, "coretools", "", "who supplies the built-in tools: toolnexus (default) | freehand | codemode | raw | native")
	fs.StringVar(&f.style, "style", "", "openai | anthropic | acp | cli | devin")
	fs.StringVar(&f.keyEnv, "key-env", "", "NAME of the env var holding the API key")
	fs.Var(&f.files, "f", "input file: text, image (.png/.jpg/.jpeg/.webp/.gif), or .pdf (repeatable)")
	fs.Var(&f.files, "file", "input file: text, image (.png/.jpg/.jpeg/.webp/.gif), or .pdf (repeatable)")
	fs.StringVar(&f.out, "o", "", "write the answer to this file; stdout gets {status, files}")
	fs.StringVar(&f.out, "out", "", "same as -o")
	fs.StringVar(&f.session, "session", "", "session id: continue (or start) a stored conversation")
	fs.StringVar(&f.system, "system", "", "extra system instruction (e.g. output format)")
	fs.StringVar(&f.schema, "schema", "", "JSON Schema (file path or inline JSON) to validate the final answer against")
	fs.StringVar(&f.template, "t", "", "named prompt template from $ASKX_HOME/templates/NAME.md")
	fs.StringVar(&f.template, "template", "", "same as -t")
	fs.StringVar(&f.mcp, "with-mcp", "", "path to an mcp.json to add for this call")
	fs.Var(&f.attach, "attach", "attach an image or PDF: a path, an http(s) URL, a data: URI, - (stdin) or b64:FILE (repeatable; -f still works)")
	fs.Var(&f.skills, "skills-dir", "skills directory to add (repeatable)")
	fs.Var(&f.disable, "disable-tool", "drop a tool by name (repeatable)")
	fs.BoolVar(&f.noTools, "no-tools", false, "completion only: no tools at all")
	fs.BoolVar(&f.noBash, "no-bash", false, "drop the bash tool for this call")
	fs.StringVar(&f.workdir, "workdir", "", "run in this directory; write/edit stay inside it")
	fs.BoolVar(&f.withTools, "with-tools", false, "accepted for compatibility; tools are on by default")
	fs.BoolVar(&f.newSession, "new", false, "start a fresh conversation in this folder (same as askx clear, then ask)")
	fs.BoolVar(&f.noSession, "no-session", false, "stateless: do not continue or record this folder's conversation")
	fs.BoolVar(&f.quiet, "q", false, "text mode: no session/token line on stderr")
	fs.BoolVar(&f.verbose, "v", false, "diagnostics (tool trace, usage) on stderr")
	fs.BoolVar(&f.jsonOut, "json", false, "one JSON line on stdout (scripts); the default is plain text")
	fs.BoolVar(&f.full, "full", false, "JSON with everything: tool calls, usage, timing, files (implies --json)")
	fs.BoolVar(&f.text, "text", false, "plain text output (the default; accepted for explicitness)")
	fs.BoolVar(&f.stream, "stream", false, "stream assistant text deltas to stdout as they arrive (plain text, zero ANSI)")
	fs.BoolVar(&f.streamJSON, "stream-json", false, "stream typed NDJSON events (text, tool_call, tool_result, denied, done, error) to stdout")
	fs.IntVar(&f.maxTurns, "max-turns", 0, "cap on model round trips")
	fs.IntVar(&f.maxTokens, "max-tokens", 0, "cap on tokens per completion (default: model default)")
	fs.IntVar(&f.maxTokensBudget, "max-tokens-budget", 0, "stop with exit 4 once cumulative tokens exceed N")
	fs.Float64Var(&f.maxCost, "max-cost", 0, "stop with exit 4 once estimated cumulative cost exceeds USD")
	fs.IntVar(&f.timeoutMs, "timeout-ms", 0, "whole-request deadline")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return fail(o, ExitUsage, "%v (askx help)", err)
	}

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
	var tpl *Template
	if f.template != "" {
		var terr error
		tpl, terr = loadTemplate(h, f.template)
		if terr != nil {
			return bad(ExitConfig, "%v", terr)
		}
	}
	var role *Role
	if f.role != "" {
		var rerr error
		if role, rerr = loadRole(h, f.role); rerr != nil {
			return bad(ExitConfig, "%v", rerr)
		}
	}
	lookup := envLookup(o.Env, loadEnvFiles(o.Env))
	expandVal(&f.workdir, lookup)
	// One conversation per folder: a question within AutoSessionWindow of the previous one in
	// the same folder continues it. --session picks one by hand; --new or askx clear restarts.
	if f.session == "" && !f.noSession && o.Env("ASKX_NO_AUTO_SESSION") == "" {
		if f.newSession {
			_, _ = clearFolderSession(h, f.workdir)
		}
		f.session = autoSession(h, f.workdir, time.Now())
	}
	expandVal(&f.out, lookup)
	expandVal(&f.mcp, lookup)
	schemaSpec := f.schema
	if schemaSpec == "" && tpl != nil {
		schemaSpec = tpl.Schema
	}
	if !strings.HasPrefix(strings.TrimSpace(schemaSpec), "{") {
		expandVal(&schemaSpec, lookup)
	}
	sc, scErr := loadSchema(schemaSpec)
	if scErr != nil {
		return bad(ExitConfig, "%v", scErr)
	}
	for i := range f.skills {
		expandVal(&f.skills[i], lookup)
	}
	for i := range f.files {
		expandVal(&f.files[i], lookup)
	}
	tplProfile := ""
	if tpl != nil {
		tplProfile = tpl.Profile
	}
	chosen := firstNonEmpty(f.profile, roleProfile(role), tplProfile, o.Env("ASKX_PROFILE"))
	if chosen == "" && f.pickedConnection(o.Env) == "" && !hasConfig(h) {
		if cfg, err = firstRun(h, lookup, o, f.quiet); err != nil {
			return bad(ExitConfig, "%v", err)
		}
	}
	name := firstNonEmpty(chosen, cfg.DefaultProfile, "default")
	chain, cerr := resolveFallbackChain(cfg, name)
	if cerr != nil {
		return bad(ExitConfig, "%v", cerr)
	}
	if len(chain) > 1 {
		ov := profileOverrides{
			baseURL:   f.baseURL,
			model:     f.model,
			style:     f.style,
			keyEnv:    f.keyEnv,
			maxTurns:  f.maxTurns,
			maxTokens: f.maxTokens,
			timeoutMs: f.timeoutMs,
		}
		for i, pn := range chain {
			if _, _, code, msg := prepareProfile(cfg, pn, i == 0, ov, o.Env, lookup, true); code != ExitOK {
				return bad(code, "%s", msg)
			}
		}
		var attempts []FallbackAttempt
		for i, pn := range chain {
			last := i == len(chain)-1
			code, triedModel, errMsg := askOneProfile(args, f, pos, o, h, cfg, tpl, role, lookup, sc, pn, i == 0, attempts, !last)
			if code != ExitError || last {
				return code
			}
			attempts = append(attempts, FallbackAttempt{Profile: pn, Model: triedModel, Error: errMsg})
		}
	}
	code, _, _ := askOneProfile(args, f, pos, o, h, cfg, tpl, role, lookup, sc, name, true, nil, false)
	return code
}

func askOneProfile(args []string, f askFlags, pos []string, o IO, h string, cfg *Config, tpl *Template, role *Role, lookup func(string) string, sc *loadedSchema, name string, isPrimary bool, priorAttempts []FallbackAttempt, suppressOnError bool) (int, string, string) {
	var err error
	jsonMode := f.jsonOut || f.full
	streamMode := f.stream || f.streamJSON
	var streamMu sync.Mutex
	bad := func(code int, format string, a ...any) (int, string, string) {
		msg := fmt.Sprintf(format, a...)
		if f.streamJSON {
			ec := code
			emitStreamJSON(o.Stdout, &streamMu, StreamEvent{Type: "error", Status: "error", Error: msg, ExitCode: &ec})
		} else if jsonMode {
			emit(o.Stdout, response{Status: "error", Error: msg})
		} else {
			fmt.Fprintln(o.Stderr, "askx:", msg)
		}
		return code, "", msg
	}
	if !isPrimary {
		f.baseURL, f.model, f.style, f.keyEnv = "", "", "", ""
	}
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
	if isPrimary && f.coretools != "" {
		p.CoreTools = f.coretools
	}
	if err := resolveProfileExt(home(o.Env), name, &p); err != nil {
		return bad(ExitConfig, "%v", err)
	}
	if f.keyEnv != "" && looksLikeSecret(f.keyEnv) {
		return bad(ExitUsage, "--key-env takes an env var NAME, not a key value (value not shown)")
	}
	p.KeyEnv = firstNonEmpty(f.keyEnv, p.KeyEnv)
	if looksLikeSecret(p.KeyEnv) {
		return bad(ExitConfig, "profile %q key_env is not an env var NAME (value not shown); fix with askx profile edit %s --key-env NAME", name, name)
	}
	if tpl != nil && tpl.MaxTurns > 0 {
		p.MaxTurns = tpl.MaxTurns
	}
	if f.maxTokensBudget < 0 {
		return bad(ExitUsage, "--max-tokens-budget must be >= 0")
	}
	if f.maxCost < 0 {
		return bad(ExitUsage, "--max-cost must be >= 0")
	}
	if p.MaxTokensBudget < 0 || p.MaxCost < 0 || p.CostPer1MIn < 0 || p.CostPer1MOut < 0 {
		return bad(ExitConfig, "profile %q has negative budget or cost rate", name)
	}
	if f.maxTurns > 0 {
		p.MaxTurns = f.maxTurns
	}
	if f.maxTokens > 0 {
		p.MaxTokens = f.maxTokens
	}
	if f.maxTokensBudget > 0 {
		p.MaxTokensBudget = f.maxTokensBudget
	}
	if f.maxCost > 0 {
		p.MaxCost = f.maxCost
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
			return bad(ExitConfig, "env var %s (profile %q key_env) is not set; run under: sec run %s -- askx ...%s", p.KeyEnv, name, p.KeyEnv, readyHint(cfg, name))
		}
	}
	toolsOn := p.toolsOn()
	if tpl != nil && tpl.Tools != nil {
		toolsOn = *tpl.Tools
	}
	if f.noTools {
		toolsOn = false
	}
	if f.withTools {
		toolsOn = true
	}

	tplBody := ""
	if tpl != nil {
		tplBody = tpl.Body
	}
	inp, perr := buildInputWithTemplate(tplBody, pos, withAttach(f.files, f.attach), o)
	if perr != nil {
		return bad(ExitIO, "%v", perr)
	}
	if inp.empty() {
		return bad(ExitUsage, "no input: give a prompt, -f FILE, or pipe stdin")
	}

	rid := newID()
	var cliCacheRead, cliCacheWrite int // prompt-cache counts an agent CLI reports itself
	ep := hostOnly(p.BaseURL)
	if isAdapterStyle(p.Style) {
		ep = adapterEndpointLabel(p)
	}
	rec := Record{TS: time.Now().UTC().Format(time.RFC3339), RequestID: rid, SessionID: f.session,
		Profile: name, Role: roleName(role), Model: p.Model, Endpoint: ep, Tools: toolsOn}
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
	finish := func(code int, r response) (int, string, string) {
		if suppressOnError && code == ExitError {
			return code, p.Model, r.Error
		}
		rec.DurationMs = time.Since(start).Milliseconds()
		attemptsOut := append([]FallbackAttempt{}, priorAttempts...)
		if code == ExitError && r.Error != "" && len(priorAttempts) > 0 {
			attemptsOut = append(attemptsOut, FallbackAttempt{Profile: name, Model: p.Model, Error: r.Error})
			r.Error = formatFallbackSummary(attemptsOut)
		}
		if len(attemptsOut) > 0 {
			rec.FallbackAttempts = attemptsOut
		}
		rec.Status, rec.Exit, rec.Error = r.Status, code, r.Error
		if f.session != "" {
			r.Session = f.session
		}
		if p.Audit != nil && p.Audit.LogContent {
			rec.Prompt = inp.auditPrompt()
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
			return code, p.Model, r.Error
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
				return code, p.Model, ""
			}
			if r.Error != "" {
				fmt.Fprintln(o.Stderr, "askx:", r.Error)
			}
			for _, d := range r.Denied {
				fmt.Fprintf(o.Stderr, "askx: denied %s: %s\n", d.Tool, d.Reason)
			}
			return code, p.Model, r.Error
		}
		if jsonMode {
			if f.full {
				dms := rec.DurationMs
				r.Profile, r.Model, r.Turns, r.DurationMs, r.Usage, r.CostUSD, r.Reason, r.ToolCalls, r.FallbackAttempts =
					name, p.Model, rec.Turns, &dms, rec.Usage, rec.CostUSD, rec.Reason, rec.ToolCalls, rec.FallbackAttempts
			} else {
				r.CostUSD = rec.CostUSD
				if len(rec.FallbackAttempts) > 0 && code != ExitOK {
					r.FallbackAttempts = rec.FallbackAttempts
				}
			}
			if code == ExitOK {
				r.Tokens = tokensFor(rec.Usage, p.Style, cliCacheRead, cliCacheWrite)
			}
			emit(o.Stdout, r)
			return code, p.Model, r.Error
		}
		// text mode: the answer on stdout; errors and denials on stderr, exit code decides.
		if code == ExitOK {
			if r.Answer != nil {
				fmt.Fprintln(o.Stdout, *r.Answer)
			}
			if !f.quiet {
				fmt.Fprintln(o.Stderr, "askx: "+tokensFor(rec.Usage, p.Style, cliCacheRead, cliCacheWrite).line(r.Session, rec.CostUSD))
			}
			return code, p.Model, ""
		}
		if r.Error != "" {
			fmt.Fprintln(o.Stderr, "askx:", r.Error)
		}
		for _, d := range r.Denied {
			fmt.Fprintf(o.Stderr, "askx: denied %s: %s\n", d.Tool, d.Reason)
		}
		return code, p.Model, r.Error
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
	budget := newBudgetTracker(p)
	hooks := &tn.Hooks{
		AfterLLM: func(_ context.Context, _ tn.AfterLLMEvent) error {
			return budget.checkAfterLLM()
		},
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

	sys := withRole(firstNonEmpty(p.SystemPrompt, defaultSystem), role)
	if f.out != "" {
		sys += " Your reply is written verbatim to the file " + filepath.Base(f.out) + ": reply with only the file content, no commentary and no code fences."
	}
	tplSystem := ""
	if tpl != nil {
		tplSystem = tpl.System
	}
	if extraSys := firstNonEmpty(f.system, tplSystem); extraSys != "" {
		sys += " " + extraSys
	}
	if sc != nil {
		sys += "\n\n" + sc.systemInstruction()
	}
	var store tn.ConversationStore
	var resume *promptStore
	if f.session != "" {
		st, err := tn.NewFileConversationStore(filepath.Join(h, "sessions"))
		if err != nil {
			return finish(ExitConfig, response{Status: "error", Error: "session store: " + err.Error()})
		}
		resume = &promptStore{ConversationStore: st, separate: p.Style == "anthropic"}
		store = resume
	}
	var metrics runMetrics
	hz, herr := harnessFor(p, hooks, toolsOn)
	if herr != nil {
		return finish(ExitConfig, response{Status: "error", Error: herr.Error()})
	}
	var client *tn.Client
	switch p.Style {
	case "devin":
		dc, err := newDevinClient(p)
		if err != nil {
			// A missing/expired credential is exactly what the ACP fallback can
			// survive (the CLI owns its own login), so let the chain continue.
			if len(p.Fallback) > 0 {
				return finish(ExitError, response{Status: "error", Error: err.Error()})
			}
			return finish(ExitConfig, response{Status: "error", Error: err.Error()})
		}
		p.Model, rec.Model = dc.model, dc.model
		ioOpts := tn.InProcessOptions{
			Model:          dc.model,
			Generate:       dc.Generate,
			GenerateStream: dc.GenerateStream,
			SystemPrompt:   sys,
			MaxTurns:       p.MaxTurns,
			TimeoutMs:      p.TimeoutMs,
			Hooks:          hooks,
			Store:          store,
			OnError: func(info tn.ErrorInfo) tn.Tier {
				if devinRetryable(info.Err) {
					return tn.TierRetry
				}
				return tn.TierFail
			},
			OnMetric: func(ev tn.MetricEvent) {
				metrics.onMetric(ev)
				budget.onMetric(ev)
			},
		}
		if p.MaxTokens > 0 {
			ioOpts.RequestParams = map[string]any{"max_tokens": p.MaxTokens}
		}
		ioOpts.Harness = hz
		client = tn.CreateInProcessClient(ioOpts)
	case "acp":
		var gen func(tn.InProcessRequest) (tn.InProcessResponse, error)
		var genStream func(context.Context, tn.InProcessRequest, func(tn.StreamEvent)) (tn.InProcessResponse, error)
		var modelLabel string
		if !streamMode {
			if wg, ml, ok := tryWarmGenerate(ctx, h, warmName(h, name, f.session), p, cwd); ok {
				gen, modelLabel = wg, ml
			}
		}
		if gen == nil {
			var acpStderr io.Writer
			if f.verbose {
				acpStderr = o.Stderr
			}
			acpClient, ml, err := buildACPClient(ctx, p, cwd, acpStderr)
			if err != nil {
				return finish(ExitError, response{Status: "error", Error: concise(err)})
			}
			defer acpClient.Close()
			gen, genStream, modelLabel = acpClient.Generate, acpClient.GenerateStream, ml
		}
		p.Model, rec.Model = modelLabel, modelLabel
		ioOpts := tn.InProcessOptions{
			Model:          modelLabel,
			Generate:       gen,
			GenerateStream: genStream,
			SystemPrompt:   sys,
			MaxTurns:       p.MaxTurns,
			TimeoutMs:      p.TimeoutMs,
			Hooks:          hooks,
			Store:          store,
			OnMetric: func(ev tn.MetricEvent) {
				metrics.onMetric(ev)
				budget.onMetric(ev)
			},
		}
		if p.MaxTokens > 0 {
			ioOpts.RequestParams = map[string]any{"max_tokens": p.MaxTokens}
		}
		ioOpts.Harness = hz
		client = tn.CreateInProcessClient(ioOpts)
	case "cli":
		var gen func(tn.InProcessRequest) (tn.InProcessResponse, error)
		var modelLabel string
		if wg, ml, ok := tryWarmGenerate(ctx, h, warmName(h, name, f.session), p, cwd); ok {
			gen, modelLabel = wg, ml
		} else {
			ca, ml, err := buildCLIAdapter(p, cwd)
			if ca != nil {
				ca.onCache = func(r, w int) { cliCacheRead += r; cliCacheWrite += w }
			}
			if err != nil {
				return finish(ExitConfig, response{Status: "error", Error: err.Error()})
			}
			gen, modelLabel = ca.Generate, ml
		}
		p.Model, rec.Model = modelLabel, modelLabel
		ioOpts := tn.InProcessOptions{
			Model:        modelLabel,
			Generate:     gen,
			SystemPrompt: sys,
			MaxTurns:     p.MaxTurns,
			TimeoutMs:    p.TimeoutMs,
			Hooks:        hooks,
			Store:        store,
			OnMetric: func(ev tn.MetricEvent) {
				metrics.onMetric(ev)
				budget.onMetric(ev)
			},
		}
		if p.MaxTokens > 0 {
			ioOpts.RequestParams = map[string]any{"max_tokens": p.MaxTokens}
		}
		ioOpts.Harness = hz
		client = tn.CreateInProcessClient(ioOpts)
	default:
		co := tn.ClientOptions{BaseURL: p.BaseURL, Style: tn.ClientStyle(p.Style), Model: p.Model, APIKeyEnv: p.KeyEnv,
			SystemPrompt: sys, MaxTurns: p.MaxTurns, TimeoutMs: p.TimeoutMs, Hooks: hooks, StopRecovery: true, Store: store,
			PromptCache: promptCache(f.session),
			OnMetric: func(ev tn.MetricEvent) {
				metrics.onMetric(ev)
				budget.onMetric(ev)
			}}
		if token != "" {
			co.APIKey, co.APIKeyEnv = token, "" // raw or ${VAR} token resolved from env/.env
		}
		if token == "" && p.KeyEnv == "" && !knownHost(p.BaseURL) {
			co.APIKey = "askx-no-key" // local servers need none; toolnexus refuses an empty key for unknown hosts
		}
		if p.MaxTokens > 0 {
			co.RequestParams = map[string]any{"max_tokens": p.MaxTokens}
		}
		co.Harness = hz
		client = tn.CreateClient(co)
	}
	if resume != nil {
		resume.system = fullSystem(sys, hz, tk)
	}
	var res tn.RunResult
	if streamMode {
		res, err = runClientStream(ctx, client, inp.text, tk, f.session, onStreamEvent)
	} else {
		res, err = runClientInput(ctx, client, inp, tk, f.session)
	}
	rec.Turns, rec.Usage = metrics.resolve(res)
	rec.CostUSD = budget.cost()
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
	if errors.Is(err, errBudgetExceeded) || budget.exceededReason() != "" {
		rec.Turns, rec.Usage, rec.CostUSD = budget.snapshot()
		rec.Reason = "budget_exceeded"
		return finish(ExitIncomplete, response{Status: "error", Error: budget.exceededReason(), Files: rec.Files})
	}
	if err != nil {
		return finish(ExitError, response{Status: "error", Error: concise(err), Files: rec.Files})
	}
	if res.Status == "incomplete" {
		rec.Reason = res.Limit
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
			metrics.reset()
			var r2 tn.RunResult
			var rerr error
			if f.session != "" {
				r2, rerr = client.Ask(ctx, rp, nil, f.session)
			} else {
				r2, rerr = client.Run(ctx, rp, nil)
			}
			if errors.Is(rerr, errBudgetExceeded) || budget.exceededReason() != "" {
				rec.Turns, rec.Usage, rec.CostUSD = budget.snapshot()
				rec.Reason = "budget_exceeded"
				return finish(ExitIncomplete, response{Status: "error", Error: budget.exceededReason(), Files: rec.Files})
			}
			t2, u2 := metrics.resolve(r2)
			rec.Turns += t2
			rec.Usage = addUsage(rec.Usage, u2)
			rec.CostUSD = budget.cost()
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
