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
	"strconv"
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
	Prompt   string
	Template string
	Files    []string
	// Attachments are images or PDFs: a path, an http(s) URL, a data: URI or b64:FILE (same as the CLI --attach).
	Attachments []string
	// Media is in-memory image or PDF data (library only).
	Media           []MemMedia
	Profile         string
	Role            string // a ready-made role or roles/NAME.md in the askx home (docs/ROLES.md)
	Model           string
	BaseURL         string
	Style           string
	CoreTools       string // toolnexus | freehand | codemode | raw | native (overrides the profile)
	KeyEnv          string
	Session         string
	System          string
	Schema          string
	McpConfig       string
	SkillsDirs      []string
	DisableTools    []string
	Workdir         string
	OutFile         string
	NoTools         bool
	WithTools       bool
	NoBash          bool
	MaxTurns        int
	MaxTokens       int
	MaxTokensBudget int
	MaxCost         float64
	CostPer1MIn     float64
	CostPer1MOut    float64
	TimeoutMs       int
	Home            string
	Env             func(string) string
	Verbose         io.Writer
	// OnEvent, when non-nil, enables streaming and receives incremental
	// StreamEvent updates (text, tool_call, tool_result, denied) plus a
	// terminal done or error event.
	OnEvent func(StreamEvent)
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
	CostUSD          float64           `json:"cost_usd,omitempty"`
	Reason           string            `json:"reason,omitempty"`
	ToolCalls        []ToolEvent       `json:"tool_calls,omitempty"`
	Denied           []Denial          `json:"denied,omitempty"`
	FallbackAttempts []FallbackAttempt `json:"fallback_attempts,omitempty"`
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

// ListTemplates lists stored named prompt templates in homeDir.
func ListTemplates(homeDir string) ([]TemplateInfo, error) {
	if homeDir == "" {
		homeDir = DefaultHome(nil)
	}
	items, err := listTemplates(homeDir)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	return items, nil
}

// LoadTemplate loads a named prompt template from homeDir.
func LoadTemplate(homeDir, name string) (*Template, error) {
	if homeDir == "" {
		homeDir = DefaultHome(nil)
	}
	tpl, err := loadTemplate(homeDir, name)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	return tpl, nil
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
		return executeSingle(ctx, req, "", nil, false)
	}
	tplProfile := ""
	if req.Template != "" {
		if tpl, terr := loadTemplate(h, req.Template); terr == nil && tpl != nil {
			tplProfile = tpl.Profile
		}
	}
	var wants string
	if req.Role != "" {
		if r, rerr := loadRole(h, req.Role); rerr == nil {
			wants = r.Profile
		} // executeSingle reports a bad role
	}
	startName := firstNonEmpty(req.Profile, wants, tplProfile, envWithHome("ASKX_PROFILE"), cfg.DefaultProfile, "default")
	chain, cerr := resolveFallbackChain(cfg, startName)
	if cerr != nil {
		var emitMu sync.Mutex
		if req.OnEvent != nil {
			ec := ExitConfig
			emitMu.Lock()
			req.OnEvent(StreamEvent{Type: "error", Status: "error", Error: fmt.Sprintf("%v: %v", ErrConfig, cerr), ExitCode: &ec})
			emitMu.Unlock()
		}
		return &Result{ExitCode: ExitConfig}, fmt.Errorf("%w: %v", ErrConfig, cerr)
	}
	if len(chain) <= 1 {
		return executeSingle(ctx, req, startName, nil, false)
	}
	// Pre-validate every profile in the chain before making any model calls.
	lookup := envLookup(envWithHome, loadEnvFiles(envWithHome))
	ov := profileOverrides{
		baseURL:   req.BaseURL,
		model:     req.Model,
		style:     req.Style,
		keyEnv:    req.KeyEnv,
		maxTurns:  req.MaxTurns,
		maxTokens: req.MaxTokens,
		timeoutMs: req.TimeoutMs,
	}
	for i, pn := range chain {
		if _, _, code, msg := prepareProfile(cfg, pn, i == 0, ov, envWithHome, lookup, false); code != ExitOK {
			sentinel := ErrConfig
			if code == ExitUsage {
				sentinel = ErrUsage
			}
			return &Result{ExitCode: code}, fmt.Errorf("%w: %s", sentinel, msg)
		}
	}
	var attempts []FallbackAttempt
	for i, pn := range chain {
		subReq := req
		subReq.Profile = pn
		if i > 0 {
			subReq.BaseURL, subReq.Model, subReq.Style, subReq.KeyEnv = "", "", "", ""
		}
		last := i == len(chain)-1
		res, rerr := executeSingle(ctx, subReq, pn, attempts, !last)
		if rerr == nil || res.ExitCode != ExitError {
			return res, rerr
		}
		attempts = append(attempts, FallbackAttempt{Profile: pn, Model: res.Model, Error: rerr.Error()})
		if last {
			summary := formatFallbackSummary(attempts)
			res.FallbackAttempts = attempts
			return res, errors.New(summary)
		}
	}
	return executeSingle(ctx, req, startName, nil, false)
}

func executeSingle(ctx context.Context, req Request, forcedProfile string, priorAttempts []FallbackAttempt, suppressOnError bool) (*Result, error) {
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

	var eventMu sync.Mutex
	emitEv := func(ev StreamEvent) {
		if req.OnEvent == nil {
			return
		}
		eventMu.Lock()
		defer eventMu.Unlock()
		req.OnEvent(ev)
	}
	failEarly := func(code int, err error) (*Result, error) {
		ec := code
		emitEv(StreamEvent{
			Type:     "error",
			Status:   "error",
			Error:    err.Error(),
			Session:  req.Session,
			ExitCode: &ec,
		})
		return &Result{ExitCode: code}, err
	}

	cfg, err := loadConfig(h)
	if err != nil {
		return failEarly(ExitConfig, fmt.Errorf("%w: %v", ErrConfig, err))
	}
	var tpl *Template
	if req.Template != "" {
		var terr error
		tpl, terr = loadTemplate(h, req.Template)
		if terr != nil {
			return &Result{ExitCode: ExitConfig}, fmt.Errorf("%w: %v", ErrConfig, terr)
		}
	}
	var role *Role
	if req.Role != "" {
		var rerr error
		if role, rerr = loadRole(h, req.Role); rerr != nil {
			return failEarly(ExitConfig, fmt.Errorf("%w: %v", ErrConfig, rerr))
		}
	}
	lookup := envLookup(envWithHome, loadEnvFiles(envWithHome))

	workdir := req.Workdir
	outFile := req.OutFile
	mcpFlag := req.McpConfig
	schemaSpec := req.Schema
	if schemaSpec == "" && tpl != nil {
		schemaSpec = tpl.Schema
	}
	skills := append([]string{}, req.SkillsDirs...)
	files := append([]string{}, req.Files...)
	for _, a := range req.Attachments {
		files = append(files, attachRef(a))
	}
	for i := range req.Media {
		files = append(files, memPrefix+strconv.Itoa(i))
	}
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
		return failEarly(ExitConfig, fmt.Errorf("%w: %v", ErrConfig, scErr))
	}

	tplProfile := ""
	if tpl != nil {
		tplProfile = tpl.Profile
	}
	name := firstNonEmpty(forcedProfile, req.Profile, roleProfile(role), tplProfile, envWithHome("ASKX_PROFILE"), cfg.DefaultProfile, "default")
	pp, ok := cfg.Profiles[name]
	if !ok {
		return failEarly(ExitConfig, fmt.Errorf("%w: no profile %q", ErrConfig, name))
	}
	p := *pp
	expandVal(&p.BaseURL, lookup)
	expandVal(&p.Model, lookup)
	expandVal(&p.Token, lookup)
	expandVal(&p.Command, lookup)
	if len(p.Args) > 0 {
		argsCopy := make([]string, len(p.Args))
		for i, a := range p.Args {
			expandVal(&a, lookup)
			argsCopy[i] = a
		}
		p.Args = argsCopy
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
	if len(p.SkillsDirs) > 0 {
		sdCopy := make([]string, len(p.SkillsDirs))
		for i, s := range p.SkillsDirs {
			expandVal(&s, lookup)
			sdCopy[i] = s
		}
		p.SkillsDirs = sdCopy
	}
	if p.Permissions != nil {
		cp := *p.Permissions
		expandVal(&cp.Workdir, lookup)
		p.Permissions = &cp
	}

	token := p.Token
	if token == "" && p.KeyEnv != "" {
		token = lookup(p.KeyEnv)
	}
	p.BaseURL = firstNonEmpty(req.BaseURL, envWithHome("ASKX_BASE_URL"), p.BaseURL)
	p.Model = firstNonEmpty(req.Model, envWithHome("ASKX_MODEL"), p.Model)
	p.Style = strings.ToLower(firstNonEmpty(req.Style, p.Style, "openai"))
	if req.CoreTools != "" {
		p.CoreTools = req.CoreTools
	}
	if err := resolveProfileExt(DefaultHome(nil), name, &p); err != nil {
		return failEarly(ExitConfig, fmt.Errorf("%w: %v", ErrConfig, err))
	}
	if req.KeyEnv != "" && looksLikeSecret(req.KeyEnv) {
		return failEarly(ExitUsage, fmt.Errorf("%w: key_env takes an env var NAME, not a key value", ErrUsage))
	}
	p.KeyEnv = firstNonEmpty(req.KeyEnv, p.KeyEnv)
	if looksLikeSecret(p.KeyEnv) {
		return failEarly(ExitConfig, fmt.Errorf("%w: profile %q key_env is not an env var NAME", ErrConfig, name))
	}
	if tpl != nil && tpl.MaxTurns > 0 {
		p.MaxTurns = tpl.MaxTurns
	}
	if req.MaxTokensBudget < 0 || req.MaxCost < 0 || req.CostPer1MIn < 0 || req.CostPer1MOut < 0 {
		return &Result{ExitCode: ExitUsage}, fmt.Errorf("%w: budget and cost rate values must be >= 0", ErrUsage)
	}
	if p.MaxTokensBudget < 0 || p.MaxCost < 0 || p.CostPer1MIn < 0 || p.CostPer1MOut < 0 {
		return &Result{ExitCode: ExitConfig}, fmt.Errorf("%w: profile %q has negative budget or cost rate", ErrConfig, name)
	}
	if req.MaxTurns > 0 {
		p.MaxTurns = req.MaxTurns
	}
	if req.MaxTokens > 0 {
		p.MaxTokens = req.MaxTokens
	}
	if req.MaxTokensBudget > 0 {
		p.MaxTokensBudget = req.MaxTokensBudget
	}
	if req.MaxCost > 0 {
		p.MaxCost = req.MaxCost
	}
	if req.CostPer1MIn > 0 {
		p.CostPer1MIn = req.CostPer1MIn
	}
	if req.CostPer1MOut > 0 {
		p.CostPer1MOut = req.CostPer1MOut
	}
	if req.TimeoutMs > 0 {
		p.TimeoutMs = req.TimeoutMs
	}
	if isAdapterStyle(p.Style) {
		if err := validateAdapterProfile(name, p); err != nil {
			return failEarly(ExitConfig, fmt.Errorf("%w: %v", ErrConfig, err))
		}
		if req.OnEvent != nil && p.Style == "cli" {
			return failEarly(ExitConfig, fmt.Errorf("%w: profile %q uses style %q, which cannot stream; omit OnEvent or use an openai, anthropic, or acp profile", ErrConfig, name, p.Style))
		}
	} else {
		if p.BaseURL == "" || p.Model == "" {
			return failEarly(ExitConfig, fmt.Errorf("%w: profile %q needs base_url and model", ErrConfig, name))
		}
		if p.KeyEnv != "" && token == "" && envWithHome(p.KeyEnv) == "" {
			return failEarly(ExitConfig, fmt.Errorf("%w: env var %s (profile %q key_env) is not set", ErrConfig, p.KeyEnv, name))
		}
	}

	toolsOn := p.toolsOn()
	if tpl != nil && tpl.Tools != nil {
		toolsOn = *tpl.Tools
	}
	if req.NoTools {
		toolsOn = false
	}
	if req.WithTools {
		toolsOn = true
	}

	var pos []string
	if req.Prompt != "" {
		pos = []string{req.Prompt}
	}
	tplBody := ""
	if tpl != nil {
		tplBody = tpl.Body
	}
	inp, perr := buildInputWithTemplate(tplBody, pos, files, IO{media: req.Media})
	if perr != nil {
		return failEarly(ExitIO, fmt.Errorf("%w: %v", ErrIO, perr))
	}
	if inp.empty() {
		return failEarly(ExitUsage, fmt.Errorf("%w: prompt or files required", ErrUsage))
	}

	rid := newID()
	ep := hostOnly(p.BaseURL)
	if isAdapterStyle(p.Style) {
		ep = adapterEndpointLabel(p)
	}
	rec := Record{
		TS:        time.Now().UTC().Format(time.RFC3339),
		RequestID: rid,
		SessionID: req.Session,
		Profile:   name,
		Role:      roleName(role),
		Model:     p.Model,
		Endpoint:  ep,
		Tools:     toolsOn,
	}
	start := time.Now()
	finish := func(code int, ans string, data any, dn []Denial, errOut error) (*Result, error) {
		rec.DurationMs = time.Since(start).Milliseconds()
		rec.Exit = code
		attemptsOut := append([]FallbackAttempt{}, priorAttempts...)
		if code == ExitError && errOut != nil && len(priorAttempts) > 0 && !suppressOnError {
			attemptsOut = append(attemptsOut, FallbackAttempt{Profile: name, Model: p.Model, Error: errOut.Error()})
			errOut = errors.New(formatFallbackSummary(attemptsOut))
		}
		if len(attemptsOut) > 0 {
			rec.FallbackAttempts = attemptsOut
		}
		if errOut == nil {
			rec.Status = "ok"
		} else {
			rec.Status = "error"
			rec.Error = errOut.Error()
		}
		if p.Audit != nil && p.Audit.LogContent {
			rec.Prompt = inp.auditPrompt()
			rec.Answer = ans
		}
		if !(suppressOnError && code == ExitError) {
			_ = writeAudit(h, p.Audit, rec)
		}
		res := &Result{
			Answer:           ans,
			Data:             data,
			Files:            rec.Files,
			Session:          req.Session,
			Profile:          name,
			Model:            p.Model,
			Turns:            rec.Turns,
			DurationMs:       rec.DurationMs,
			Usage:            rec.Usage,
			CostUSD:          rec.CostUSD,
			Reason:           rec.Reason,
			ToolCalls:        rec.ToolCalls,
			Denied:           dn,
			FallbackAttempts: rec.FallbackAttempts,
			ExitCode:         code,
		}
		if req.OnEvent != nil && !(suppressOnError && code == ExitError) {
			dms := rec.DurationMs
			ec := code
			if errOut == nil {
				emitEv(StreamEvent{
					Type:       "done",
					Status:     "ok",
					Answer:     ans,
					Data:       data,
					Files:      rec.Files,
					Session:    req.Session,
					Profile:    name,
					Model:      p.Model,
					Turns:      rec.Turns,
					DurationMs: &dms,
					Usage:      rec.Usage,
					ToolCalls:  rec.ToolCalls,
					ExitCode:   &ec,
				})
			} else {
				emitEv(StreamEvent{
					Type:       "error",
					Status:     "error",
					Error:      errOut.Error(),
					Denied:     dn,
					Files:      rec.Files,
					Session:    req.Session,
					DurationMs: &dms,
					ExitCode:   &ec,
				})
			}
		}
		return res, errOut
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
		return finish(ExitConfig, "", nil, nil, fmt.Errorf("%w: %v", ErrConfig, perr2))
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
				return finish(ExitConfig, "", nil, nil, fmt.Errorf("%w: %v", ErrConfig, err))
			}
			opts.McpConfig = mc
		}
		opts.SkillsDir = append(append([]string{}, p.SkillsDirs...), skills...)
		tk, err = tn.CreateToolkit(ctx, opts)
		if err != nil {
			return finish(ExitConfig, "", nil, nil, fmt.Errorf("%w: toolkit: %v", ErrConfig, err))
		}
		defer tk.Close()
	}

	var mu sync.Mutex
	changed := map[string]bool{}
	var denied []Denial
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
					denied = append(denied, Denial{Tool: "bash", Reason: why})
					mu.Unlock()
					emitEv(StreamEvent{Type: "denied", Tool: "bash", Reason: why})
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
						reason := "hardlinked file: " + tp
						mu.Lock()
						rec.ToolCalls = append(rec.ToolCalls, ToolEvent{Name: ev.Name, Decision: "deny", Reason: "hardlinked file", Path: tp})
						denied = append(denied, Denial{Tool: ev.Name, Reason: reason})
						mu.Unlock()
						emitEv(StreamEvent{Type: "denied", Tool: ev.Name, Reason: reason})
						return nil, errPolicyDenied
					}
					if !insideReal(workReal, effectiveDir, tp) {
						reason := "outside working directory: " + tp
						mu.Lock()
						rec.ToolCalls = append(rec.ToolCalls, ToolEvent{Name: ev.Name, Decision: "deny", Reason: "outside working directory", Path: tp})
						denied = append(denied, Denial{Tool: ev.Name, Reason: reason})
						mu.Unlock()
						emitEv(StreamEvent{Type: "denied", Tool: ev.Name, Reason: reason})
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

	sys := withRole(firstNonEmpty(p.SystemPrompt, defaultSystem), role)
	if outFile != "" {
		sys += " Your reply is written verbatim to the file " + filepath.Base(outFile) + ": reply with only the file content, no commentary and no code fences."
	}
	tplSystem := ""
	if tpl != nil {
		tplSystem = tpl.System
	}
	if extraSys := firstNonEmpty(req.System, tplSystem); extraSys != "" {
		sys += " " + extraSys
	}
	if sc != nil {
		sys += "\n\n" + sc.systemInstruction()
	}

	var store tn.ConversationStore
	var resume *promptStore
	if req.Session != "" {
		st, err := tn.NewFileConversationStore(sessionDir(h))
		if err != nil {
			return finish(ExitConfig, "", nil, nil, fmt.Errorf("%w: session store: %v", ErrConfig, err))
		}
		resume = &promptStore{ConversationStore: st, separate: p.Style == "anthropic"}
		store = resume
	}

	var metrics runMetrics
	onMetric := func(ev tn.MetricEvent) {
		metrics.onMetric(ev)
		budget.onMetric(ev)
	}
	hz, herr := harnessFor(p, hooks, toolsOn)
	if herr != nil {
		return finish(ExitConfig, "", nil, nil, herr)
	}
	var client *tn.Client
	switch p.Style {
	case "acp":
		var gen func(tn.InProcessRequest) (tn.InProcessResponse, error)
		var genStream func(context.Context, tn.InProcessRequest, func(tn.StreamEvent)) (tn.InProcessResponse, error)
		var modelLabel string
		if req.OnEvent == nil {
			if wg, ml, ok := tryWarmGenerate(ctx, h, warmName(h, name, req.Session), p, effectiveDir); ok {
				gen, modelLabel = wg, ml
			}
		}
		if gen == nil {
			acpClient, ml, err := buildACPClient(ctx, p, effectiveDir, req.Verbose)
			if err != nil {
				return finish(ExitError, "", nil, nil, err)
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
			OnMetric:       onMetric,
		}
		if p.MaxTokens > 0 {
			ioOpts.RequestParams = map[string]any{"max_tokens": p.MaxTokens}
		}
		ioOpts.Harness = hz
		client = tn.CreateInProcessClient(ioOpts)
	case "cli":
		var gen func(tn.InProcessRequest) (tn.InProcessResponse, error)
		var modelLabel string
		if wg, ml, ok := tryWarmGenerate(ctx, h, warmName(h, name, req.Session), p, effectiveDir); ok {
			gen, modelLabel = wg, ml
		} else {
			ca, ml, err := buildCLIAdapter(p, effectiveDir)
			if err != nil {
				return finish(ExitConfig, "", nil, nil, fmt.Errorf("%w: %v", ErrConfig, err))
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
			OnMetric:     onMetric,
		}
		if p.MaxTokens > 0 {
			ioOpts.RequestParams = map[string]any{"max_tokens": p.MaxTokens}
		}
		ioOpts.Harness = hz
		client = tn.CreateInProcessClient(ioOpts)
	default:
		co := tn.ClientOptions{
			PromptCache:  promptCache(req.Session),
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
			OnMetric:     onMetric,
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
		co.Harness = hz
		client = tn.CreateClient(co)
	}

	if resume != nil {
		resume.system = fullSystem(sys, hz, tk)
	}
	var res tn.RunResult
	if req.OnEvent != nil {
		res, err = runClientStream(ctx, client, inp.text, tk, req.Session, emitEv)
	} else {
		res, err = runClientInput(ctx, client, inp, tk, req.Session)
	}
	rec.Turns, rec.Usage = metrics.resolve(res)
	rec.CostUSD = budget.cost()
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
		return finish(ExitDenied, "", nil, dn, &PolicyDeniedError{
			Message: "policy denied: " + strings.Join(rs, "; "),
			Denied:  dn,
			Files:   rec.Files,
		})
	}
	if errors.Is(err, errBudgetExceeded) || budget.exceededReason() != "" {
		rec.Turns, rec.Usage, rec.CostUSD = budget.snapshot()
		rec.Reason = "budget_exceeded"
		return finish(ExitIncomplete, "", nil, nil, fmt.Errorf("%w: %s", ErrIncomplete, budget.exceededReason()))
	}
	if err != nil {
		return finish(ExitError, "", nil, nil, err)
	}
	if res.Status == "incomplete" {
		rec.Reason = res.Limit
		return finish(ExitIncomplete, "", nil, nil, fmt.Errorf("%w: stopped by limit %s", ErrIncomplete, res.Limit))
	}
	if res.Status == "pending" {
		return finish(ExitError, "", nil, nil, errors.New("a tool asked for input; askx is non-interactive"))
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
			if req.Session != "" {
				r2, rerr = client.Ask(ctx, rp, nil, req.Session)
			} else {
				r2, rerr = client.Run(ctx, rp, nil)
			}
			if errors.Is(rerr, errBudgetExceeded) || budget.exceededReason() != "" {
				rec.Turns, rec.Usage, rec.CostUSD = budget.snapshot()
				rec.Reason = "budget_exceeded"
				return finish(ExitIncomplete, "", nil, nil, fmt.Errorf("%w: %s", ErrIncomplete, budget.exceededReason()))
			}
			t2, u2 := metrics.resolve(r2)
			rec.Turns += t2
			rec.Usage = addUsage(rec.Usage, u2)
			rec.CostUSD = budget.cost()
			if rerr != nil {
				return finish(ExitError, "", nil, nil, rerr)
			}
			res.Text = r2.Text
			validJSON, val, verr = sc.validate(res.Text)
		}
		if verr != nil {
			return finish(ExitError, "", nil, nil, fmt.Errorf("schema validation failed: %w", verr))
		}
		res.Text = validJSON
		parsedData = val
	}

	if outFile != "" {
		if err := writeFile(outFile, res.Text); err != nil {
			return finish(ExitIO, "", nil, nil, fmt.Errorf("%w: %v", ErrIO, err))
		}
		rel := relTo(effectiveDir, outFile)
		if !changed[rel] {
			rec.Files = append(rec.Files, rel)
		}
		return finish(ExitOK, "", parsedData, nil, nil)
	}
	return finish(ExitOK, strings.TrimSpace(res.Text), parsedData, nil, nil)
}

func jsonUnmarshalString(s string, dst any) error {
	return json.Unmarshal([]byte(s), dst)
}
