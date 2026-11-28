package askx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// Sentinel errors returned by library calls.
var (
	ErrPolicyDenied = errors.New("askx: policy denied tool call")
	ErrConfig       = errors.New("askx: configuration error")
	ErrIncomplete   = errors.New("askx: stopped by limit before an answer")
	ErrIO           = errors.New("askx: I/O error")
	ErrUsage        = errors.New("askx: invalid request")
)

// Denial records a single refused tool call.
type Denial struct {
	Tool   string `json:"tool"`
	Reason string `json:"reason"`
}

// PolicyDeniedError is returned when a permission policy refuses a tool call.
type PolicyDeniedError struct {
	Message string
	Denied  []Denial
	Files   []string
}

func (e *PolicyDeniedError) Error() string { return e.Message }
func (e *PolicyDeniedError) Unwrap() error { return ErrPolicyDenied }

// SessionInfo describes one stored conversation session.
type SessionInfo struct {
	ID        string `json:"id"`
	UpdatedAt string `json:"updated_at"`
	Messages  int    `json:"messages,omitempty"`
}

// DoctorCheck is the health check result for one profile.
type DoctorCheck = doctorCheck

// InitOptions configures programmatic auto-discovery.
type InitOptions struct {
	Home      string
	Force     bool
	OllamaURL string
	LocalURL  string
	Env       func(string) string
}

// InitResult reports what Init discovered and wrote.
type InitResult struct {
	Config  string   `json:"config"`
	Default string   `json:"default"`
	Added   []string `json:"added"`
	Kept    []string `json:"kept"`
	Total   int      `json:"total"`
}

// DoctorOptions configures programmatic profile health checks.
type DoctorOptions struct {
	Home string
	Env  func(string) string
}

// DoctorResult reports the health of all configured profiles.
type DoctorResult struct {
	Healthy bool          `json:"healthy"`
	Config  string        `json:"config"`
	Checks  []DoctorCheck `json:"checks"`
}

// Request configures one programmatic Ask call.
type Request struct {
	Prompt       string
	Files        []string
	Profile      string
	Model        string
	BaseURL      string
	Style        string
	KeyEnv       string
	Session      string
	System       string
	Schema       string
	McpConfig    string
	SkillsDirs   []string
	DisableTools []string
	Workdir      string
	OutFile      string
	NoTools      bool
	NoBash       bool
	MaxTurns     int
	MaxTokens    int
	TimeoutMs    int
	Home         string
	Env          func(string) string
	Verbose      io.Writer
}

// Result is the structured outcome of one Ask call.
type Result struct {
	Answer           string            `json:"answer,omitempty"`
	Data             any               `json:"data,omitempty"`
	Files            []string          `json:"files,omitempty"`
	Session          string            `json:"session,omitempty"`
	Profile          string            `json:"profile,omitempty"`
	Model            string            `json:"model,omitempty"`
	Turns            int               `json:"turns,omitempty"`
	DurationMs       int64             `json:"duration_ms"`
	Usage            any               `json:"usage,omitempty"`
	ToolCalls        []ToolEvent       `json:"tool_calls,omitempty"`
	FallbackAttempts []FallbackAttempt `json:"fallback_attempts,omitempty"`
	Denied           []Denial          `json:"denied,omitempty"`
	ExitCode         int               `json:"exit_code"`
}

// DefaultHome returns the resolved askx config directory.
func DefaultHome(env func(string) string) string {
	if env == nil {
		env = os.Getenv
	}
	return home(env)
}

// LoadConfigFile loads profiles.yaml (or migrates config.json / seeds defaults).
func LoadConfigFile(dir string) (*Config, error) {
	if dir == "" {
		dir = DefaultHome(nil)
	}
	return loadConfig(dir)
}

// SaveConfigFile writes profiles.yaml with 0600 permissions.
func SaveConfigFile(dir string, cfg *Config) error {
	if dir == "" {
		dir = DefaultHome(nil)
	}
	return saveConfig(dir, cfg)
}

// ListSessions lists stored conversation sessions in homeDir.
func ListSessions(homeDir string, includeCount bool) ([]SessionInfo, error) {
	if homeDir == "" {
		homeDir = DefaultHome(nil)
	}
	st, err := tn.NewFileConversationStore(sessionDir(homeDir))
	if err != nil {
		return nil, fmt.Errorf("%w: session store: %v", ErrConfig, err)
	}
	items, err := st.List()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrIO, err)
	}
	outList := make([]SessionInfo, 0, len(items))
	for _, it := range items {
		s := SessionInfo{ID: it.ID, UpdatedAt: it.UpdatedAt.UTC().Format(time.RFC3339)}
		if includeCount {
			msgs, err := st.Get(it.ID)
			if err != nil {
				return nil, fmt.Errorf("%w: read session %s: %v", ErrIO, it.ID, err)
			}
			s.Messages = len(msgs)
		}
		outList = append(outList, s)
	}
	return outList, nil
}

// DeleteSession deletes a stored conversation session by id (idempotent).
func DeleteSession(homeDir, id string) error {
	if homeDir == "" {
		homeDir = DefaultHome(nil)
	}
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("%w: session id is required", ErrUsage)
	}
	st, err := tn.NewFileConversationStore(sessionDir(homeDir))
	if err != nil {
		return fmt.Errorf("%w: session store: %v", ErrConfig, err)
	}
	if err := st.Delete(id); err != nil {
		return fmt.Errorf("%w: delete session: %v", ErrIO, err)
	}
	return nil
}

// ReadAuditRecords returns all audit records stored under homeDir.
func ReadAuditRecords(homeDir string) ([]Record, error) {
	if homeDir == "" {
		homeDir = DefaultHome(nil)
	}
	recs, err := readAudit(homeDir)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrIO, err)
	}
	return recs, nil
}

// RunInitLib runs programmatic discovery and writes profiles.yaml.
func RunInitLib(ctx context.Context, opts InitOptions) (*InitResult, error) {
	env := opts.Env
	if env == nil {
		env = os.Getenv
	}
	h := opts.Home
	if h == "" {
		h = home(env)
	}
	envWithHome := func(k string) string {
		if k == "ASKX_HOME" {
			return h
		}
		return env(k)
	}
	var args []string
	if opts.Force {
		args = append(args, "--force")
	}
	if opts.OllamaURL != "" {
		args = append(args, "--ollama-url", opts.OllamaURL)
	}
	if opts.LocalURL != "" {
		args = append(args, "--local-url", opts.LocalURL)
	}
	var buf strings.Builder
	var errBuf strings.Builder
	code := runInit(args, IO{Stdout: &buf, Stderr: &errBuf, Env: envWithHome}, defaultInitDeps())
	if code != ExitOK {
		return nil, fmt.Errorf("%w: %s", ErrConfig, strings.TrimSpace(buf.String()+" "+errBuf.String()))
	}
	var raw struct {
		Config  string   `json:"config"`
		Default string   `json:"default"`
		Added   []string `json:"added"`
		Kept    []string `json:"kept"`
		Total   int      `json:"total"`
	}
	if err := jsonUnmarshalString(buf.String(), &raw); err != nil {
		return nil, err
	}
	return &InitResult{Config: raw.Config, Default: raw.Default, Added: raw.Added, Kept: raw.Kept, Total: raw.Total}, nil
}

// RunDoctorLib checks every configured profile in homeDir.
func RunDoctorLib(ctx context.Context, opts DoctorOptions) (*DoctorResult, error) {
	env := opts.Env
	if env == nil {
		env = os.Getenv
	}
	h := opts.Home
	if h == "" {
		h = home(env)
	}
	envWithHome := func(k string) string {
		if k == "ASKX_HOME" {
			return h
		}
		return env(k)
	}
	var buf strings.Builder
	var errBuf strings.Builder
	_ = runDoctor(nil, IO{Stdout: &buf, Stderr: &errBuf, Env: envWithHome}, defaultInitDeps())
	var res DoctorResult
	if err := jsonUnmarshalString(buf.String(), &res); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrConfig, strings.TrimSpace(buf.String()+" "+errBuf.String()))
	}
	return &res, nil
}

// Execute runs one request programmatically without mutating global process cwd
// or writing to os.Stdout/os.Stderr. Safe for concurrent use.
func Execute(ctx context.Context, req Request) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	env := req.Env
	if env == nil {
		env = os.Getenv
	}
	h := req.Home
	if h == "" {
		h = home(env)
	}
	envWithHome := func(k string) string {
		if k == "ASKX_HOME" {
			return h
		}
		return env(k)
	}

	cfg, err := loadConfig(h)
	if err != nil {
		return &Result{ExitCode: ExitConfig}, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	lookup := envLookup(envWithHome, loadEnvFiles(envWithHome))

	workdir := req.Workdir
	outFile := req.OutFile
	mcpFlag := req.McpConfig
	schemaSpec := req.Schema
	skills := append([]string{}, req.SkillsDirs...)
	files := append([]string{}, req.Files...)
	expandVal(&workdir, lookup)
	expandVal(&outFile, lookup)
	expandVal(&mcpFlag, lookup)
	if !strings.HasPrefix(strings.TrimSpace(schemaSpec), "{") {
		expandVal(&schemaSpec, lookup)
	}
	for i := range skills {
		expandVal(&skills[i], lookup)
	}
	for i := range files {
		expandVal(&files[i], lookup)
	}
	sc, scErr := loadSchema(schemaSpec)
	if scErr != nil {
		return &Result{ExitCode: ExitConfig}, fmt.Errorf("%w: %v", ErrConfig, scErr)
	}

	name := firstNonEmpty(req.Profile, envWithHome("ASKX_PROFILE"), cfg.DefaultProfile, "default")
	if _, ok := cfg.Profiles[name]; !ok {
		return &Result{ExitCode: ExitConfig}, fmt.Errorf("%w: no profile %q", ErrConfig, name)
	}
	chain, chainErr := resolveFallbackChain(cfg, name)
	if chainErr != nil {
		return &Result{ExitCode: ExitConfig}, fmt.Errorf("%w: %v", ErrConfig, chainErr)
	}
	ov := profileOverrides{
		baseURL:   req.BaseURL,
		model:     req.Model,
		style:     req.Style,
		keyEnv:    req.KeyEnv,
		maxTurns:  req.MaxTurns,
		maxTokens: req.MaxTokens,
		timeoutMs: req.TimeoutMs,
	}
	p0, token0, prepCode, prepMsg := prepareProfile(cfg, chain[0], true, ov, envWithHome, lookup, false)
	if prepCode != ExitOK {
		sentinel := ErrConfig
		if prepCode == ExitUsage {
			sentinel = ErrUsage
		}
		return &Result{ExitCode: prepCode}, fmt.Errorf("%w: %s", sentinel, prepMsg)
	}

	var pos []string
	if req.Prompt != "" {
		pos = []string{req.Prompt}
	}
	prompt, perr := buildPrompt(pos, files, IO{})
	if perr != nil {
		return &Result{ExitCode: ExitIO}, fmt.Errorf("%w: %v", ErrIO, perr)
	}
	if strings.TrimSpace(prompt) == "" {
		return &Result{ExitCode: ExitUsage}, fmt.Errorf("%w: prompt or files required", ErrUsage)
	}

	rid := newID()
	start := time.Now()
	finish := func(p Profile, rec Record, code int, ans string, data any, dn []Denial, errOut error) (*Result, error) {
		rec.DurationMs = time.Since(start).Milliseconds()
		rec.Exit = code
		if errOut == nil {
			rec.Status = "ok"
		} else {
			rec.Status = "error"
			rec.Error = errOut.Error()
		}
		if p.Audit != nil && p.Audit.LogContent {
			rec.Prompt = prompt
			rec.Answer = ans
		}
		_ = writeAudit(h, p.Audit, rec)
		return &Result{
			Answer:           ans,
			Data:             data,
			Files:            rec.Files,
			Session:          req.Session,
			Profile:          rec.Profile,
			Model:            rec.Model,
			Turns:            rec.Turns,
			DurationMs:       rec.DurationMs,
			Usage:            rec.Usage,
			ToolCalls:        rec.ToolCalls,
			FallbackAttempts: rec.FallbackAttempts,
			Denied:           dn,
			ExitCode:         code,
		}, errOut
	}

	runAttempt := func(profName string, p Profile, token string) (int, string, any, []Denial, Record, error, bool) {
		toolsOn := p.toolsOn() && !req.NoTools
		ep := hostOnly(p.BaseURL)
		if isAdapterStyle(p.Style) {
			ep = adapterEndpointLabel(p)
		}
		rec := Record{
			TS:        time.Now().UTC().Format(time.RFC3339),
			RequestID: rid,
			SessionID: req.Session,
			Profile:   profName,
			Model:     p.Model,
			Endpoint:  ep,
			Tools:     toolsOn,
		}

		cwd, _ := os.Getwd()
		if workdir != "" {
			if p.Permissions == nil {
				p.Permissions = &Permissions{}
			}
			p.Permissions.Workdir = workdir
		}
		pol, perr2 := buildPolicy(p, cwd, req.NoBash)
		if perr2 != nil {
			return ExitConfig, "", nil, nil, rec, fmt.Errorf("%w: %v", ErrConfig, perr2), false
		}
		effectiveDir := pol.workdir
		workReal := realPath(effectiveDir)

		var tk *tn.Toolkit
		if toolsOn {
			opts := tn.Options{
				DisableTools: append(append([]string{}, p.DisableTools...), req.DisableTools...),
				Builtins:     tn.BuiltinsConfig{BaseDir: effectiveDir, ConfineToBaseDir: !pol.outside},
			}
			if req.NoBash || (p.Permissions != nil && strings.EqualFold(p.Permissions.Bash, "deny")) {
				opts.DisableTools = append(opts.DisableTools, "bash", "bash_output", "kill_shell")
			}
			if m := firstNonEmpty(mcpFlag, p.McpConfig); m != "" {
				mc, err := loadMcpExpanded(m)
				if err != nil {
					return ExitConfig, "", nil, nil, rec, fmt.Errorf("%w: %v", ErrConfig, err), false
				}
				opts.McpConfig = mc
			}
			opts.SkillsDir = append(append([]string{}, p.SkillsDirs...), skills...)
			var err error
			tk, err = tn.CreateToolkit(ctx, opts)
			if err != nil {
				return ExitConfig, "", nil, nil, rec, fmt.Errorf("%w: toolkit: %v", ErrConfig, err), false
			}
			defer tk.Close()
		}

		var mu sync.Mutex
		changed := map[string]bool{}
		var denied []Denial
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
						denied = append(denied, Denial{Tool: "bash", Reason: why})
						mu.Unlock()
						return nil, errPolicyDenied
					}
				}
				if ev.Name != "bash" && isDestructive(ev) && !pol.outside {
					for _, tp := range toolPaths(ev.Args) {
						abs := tp
						if !filepath.IsAbs(abs) {
							abs = filepath.Join(effectiveDir, abs)
						}
						if insideReal(workReal, effectiveDir, tp) && hardlinked(realPath(abs)) {
							mu.Lock()
							rec.ToolCalls = append(rec.ToolCalls, ToolEvent{Name: ev.Name, Decision: "deny", Reason: "hardlinked file", Path: tp})
							denied = append(denied, Denial{Tool: ev.Name, Reason: "hardlinked file: " + tp})
							mu.Unlock()
							return nil, errPolicyDenied
						}
						if !insideReal(workReal, effectiveDir, tp) {
							mu.Lock()
							rec.ToolCalls = append(rec.ToolCalls, ToolEvent{Name: ev.Name, Decision: "deny", Reason: "outside working directory", Path: tp})
							denied = append(denied, Denial{Tool: ev.Name, Reason: "outside working directory: " + tp})
							mu.Unlock()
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
						changed[relTo(effectiveDir, tp)] = true
					}
				}
				mu.Unlock()
				if req.Verbose != nil {
					fmt.Fprintf(req.Verbose, "askx: tool %s ok=%v %s\n", ev.Name, te.OK, path)
				}
				return nil, nil
			},
		}

		sys := firstNonEmpty(p.SystemPrompt, defaultSystem)
		if outFile != "" {
			sys += " Your reply is written verbatim to the file " + filepath.Base(outFile) + ": reply with only the file content, no commentary and no code fences."
		}
		if req.System != "" {
			sys += " " + req.System
		}
		if sc != nil {
			sys += "\n\n" + sc.systemInstruction()
		}

		var store tn.ConversationStore
		if req.Session != "" {
			st, err := tn.NewFileConversationStore(sessionDir(h))
			if err != nil {
				return ExitConfig, "", nil, nil, rec, fmt.Errorf("%w: session store: %v", ErrConfig, err), false
			}
			store = st
		}

		var client *tn.Client
		switch p.Style {
		case "acp":
			acpClient, modelLabel, err := buildACPClient(ctx, p, effectiveDir, req.Verbose)
			if err != nil {
				return ExitError, "", nil, nil, rec, err, true
			}
			defer acpClient.Close()
			p.Model, rec.Model = modelLabel, modelLabel
			ioOpts := tn.InProcessOptions{
				Model:        modelLabel,
				Generate:     acpClient.Generate,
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
		case "cli":
			ca, modelLabel, err := buildCLIAdapter(p, effectiveDir)
			if err != nil {
				return ExitConfig, "", nil, nil, rec, fmt.Errorf("%w: %v", ErrConfig, err), false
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
			co := tn.ClientOptions{
				BaseURL:      p.BaseURL,
				Style:        tn.ClientStyle(p.Style),
				Model:        p.Model,
				APIKeyEnv:    p.KeyEnv,
				SystemPrompt: sys,
				MaxTurns:     p.MaxTurns,
				TimeoutMs:    p.TimeoutMs,
				Hooks:        hooks,
				StopRecovery: true,
				Store:        store,
			}
			if token != "" {
				co.APIKey, co.APIKeyEnv = token, ""
			}
			if token == "" && p.KeyEnv == "" && !knownHost(p.BaseURL) {
				co.APIKey = "askx-no-key"
			}
			if p.MaxTokens > 0 {
				co.RequestParams = map[string]any{"max_tokens": p.MaxTokens}
			}
			client = tn.CreateClient(co)
		}

		var res tn.RunResult
		var err error
		if req.Session != "" {
			res, err = client.Ask(ctx, prompt, tk, req.Session)
		} else {
			res, err = client.Run(ctx, prompt, tk)
		}
		rec.Turns, rec.Usage = res.Turns, res.Usage
		for k := range changed {
			rec.Files = append(rec.Files, k)
		}
		sort.Strings(rec.Files)

		mu.Lock()
		dn := append([]Denial{}, denied...)
		mu.Unlock()
		if len(dn) > 0 {
			var rs []string
			for _, d := range dn {
				rs = append(rs, d.Reason)
			}
			return ExitDenied, "", nil, dn, rec, &PolicyDeniedError{
				Message: "policy denied: " + strings.Join(rs, "; "),
				Denied:  dn,
				Files:   rec.Files,
			}, false
		}
		if err != nil {
			return ExitError, "", nil, nil, rec, err, true
		}
		if res.Status == "incomplete" {
			return ExitIncomplete, "", nil, nil, rec, fmt.Errorf("%w: stopped by limit %s", ErrIncomplete, res.Limit), false
		}
		if res.Status == "pending" {
			return ExitError, "", nil, nil, rec, errors.New("a tool asked for input; askx is non-interactive"), false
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
				if req.Session != "" {
					r2, rerr = client.Ask(ctx, rp, nil, req.Session)
				} else {
					r2, rerr = client.Run(ctx, rp, nil)
				}
				rec.Turns += r2.Turns
				rec.Usage = addUsage(rec.Usage, r2.Usage)
				if rerr != nil {
					return ExitError, "", nil, nil, rec, rerr, true
				}
				res.Text = r2.Text
				validJSON, val, verr = sc.validate(res.Text)
			}
			if verr != nil {
				return ExitError, "", nil, nil, rec, fmt.Errorf("schema validation failed: %w", verr), false
			}
			res.Text = validJSON
			parsedData = val
		}

		if outFile != "" {
			if err := writeFile(outFile, res.Text); err != nil {
				return ExitIO, "", nil, nil, rec, fmt.Errorf("%w: %v", ErrIO, err), false
			}
			rel := relTo(effectiveDir, outFile)
			if !changed[rel] {
				rec.Files = append(rec.Files, rel)
			}
			return ExitOK, "", parsedData, nil, rec, nil, false
		}
		return ExitOK, strings.TrimSpace(res.Text), parsedData, nil, rec, nil, false
	}

	var attempts []FallbackAttempt
	for idx, profName := range chain {
		var p Profile
		var token string
		if idx == 0 {
			p, token = p0, token0
		} else {
			var code int
			var msg string
			p, token, code, msg = prepareProfile(cfg, profName, false, ov, envWithHome, lookup, false)
			if code != ExitOK {
				sentinel := ErrConfig
				if code == ExitUsage {
					sentinel = ErrUsage
				}
				rec := Record{
					TS:               time.Now().UTC().Format(time.RFC3339),
					RequestID:        rid,
					SessionID:        req.Session,
					Profile:          profName,
					FallbackAttempts: attempts,
				}
				return finish(p, rec, code, "", nil, nil, fmt.Errorf("%w: %s", sentinel, msg))
			}
		}
		code, ans, parsedData, dn, rec, errOut, fallbackable := runAttempt(profName, p, token)
		if fallbackable {
			fbErr := concise(errOut)
			if len(chain) > 1 {
				attempts = append(attempts, FallbackAttempt{Profile: profName, Model: rec.Model, Error: fbErr})
			}
			if idx < len(chain)-1 {
				if req.Verbose != nil {
					fmt.Fprintf(req.Verbose, "askx: profile %s failed (%s); falling back to %s\n", profName, fbErr, chain[idx+1])
				}
				continue
			}
			if len(chain) > 1 {
				errOut = errors.New(formatFallbackSummary(attempts))
			}
		}
		rec.FallbackAttempts = attempts
		return finish(p, rec, code, ans, parsedData, dn, errOut)
	}
	return &Result{ExitCode: ExitError}, errors.New("no profiles executed")
}

func jsonUnmarshalString(s string, dst any) error {
	return json.Unmarshal([]byte(s), dst)
}
