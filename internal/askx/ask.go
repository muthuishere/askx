package askx

import (
	"context"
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

const defaultSystem = "Answer briefly and naturally; never pad. Use a tool only when the task needs it (reading or changing files, running a command); a plain question gets a plain answer. When you create or change files, do it with the tools and reply with one short line."

// run is the state of one call. CLI, library and server all come here: this is the one ask path.
type run struct {
	cfg    *Config
	o      *callOpts
	start  time.Time
	res    *Result
	lookup func(string) string
	meter  *meter

	// what the call resolved to, shared by every attempt of a fallback chain
	agent    *Agent // the agent called with @name, nil without one
	input    promptInput
	picture  string // what a video starts with, as a data: URI
	schema   *loadedSchema
	outPath  string  // absolute -o path, empty without -o
	tokens   int64   // token limit of the whole call; 0 means none
	usdLimit float64 // USD limit of the whole call; 0 means none
	pricer   *pricer
	provider string
	tools    string
	approve  string

	// a decision (decide.go): what it asks, and what to tell the audit record about it
	decision bool
	dc       *decideCall
	warnings []string

	// an image or a video (media.go): the type of a direct call, "" for text and decisions, and the
	// media tools a model was given, which are a paid generation to the policy
	media     string
	paidTools map[string]bool
	mediaOnce sync.Once // the media directory of the run is made once
	mediaErr  error

	// the run tree the call belongs to (spec section 16.5)
	inh   inherited
	depth int           // how deep this call is: 0 at the top
	tree  *ledgerLimits // the limits of the tree it joined, nil at the top

	council []councilMember // who answers before the call's own model does (council.go)

	attempts []FallbackAttempt

	evMu        sync.Mutex // serialises OnEvent: tool hooks and the stream loop both emit
	pendingSent map[string]bool

	mu        sync.Mutex // guards what the hooks record
	toolCalls []ToolCall
	changed   map[string]bool
	denied    []Denial
	made      made // the files a command made (made.go)

	// approval (approval.go, gate.go): what the gate keeps while it asks
	destructive   map[string]bool       // the calls that were destructive, by call ID
	guarded       map[string]string     // what the guard said of a call it let through, by call ID
	requests      map[string]*askedCall // the calls that needed approval, by request ID
	asked         map[string]*askedCall // the same, by call ID
	turnCalls     []string              // the calls of the turn in flight, in the order the model made them
	turnOut       map[string]turnResult // what each of them returned
	approvals     []Approval
	askMu         sync.Mutex   // one question at a time
	resume        *resumeState // set when this call continues a stopped run
	recordApprove string       // the approve mode the audit record shows, when it is not r.approve
}

// ask is the single ask path (spec section 17).
func (c *Client) ask(ctx context.Context, o *callOpts) *Result {
	if ctx == nil {
		ctx = context.Background()
	}
	r := &run{cfg: c.cfg, o: o, start: time.Now(), changed: map[string]bool{}}
	r.resetApproval()
	r.res = &Result{Type: DoesText, Session: o.session, RunID: newID(), CallID: newID()}
	if o.decide {
		r.res.Type = DoesDecision
	}
	r.meter = newMeter(meterConfig{})
	r.exec(ctx)
	if r.res.handedOver {
		return r.res
	}
	return r.finish()
}

func (r *run) fail(code int, format string, a ...any) {
	r.res.ExitCode = code
	r.res.Error = fmt.Sprintf(format, a...)
}

// warn notes something for the audit record that did not stop the call.
func (r *run) warn(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, w := range r.warnings {
		if w == msg {
			return
		}
	}
	r.warnings = append(r.warnings, msg)
}

// emit sends one event to OnEvent, one at a time.
func (r *run) emit(ev StreamEvent) {
	if r.meter != nil {
		switch ev.Type {
		case "text":
			r.meter.sawText(len(ev.Delta))
		case "tool_call", "tool_result":
			r.meter.sawTool()
		}
	}
	if r.o.onEvent == nil {
		return
	}
	r.evMu.Lock()
	defer r.evMu.Unlock()
	if ev.Type == "pending" && ev.Request != nil { // the stream and the resolver both report a request: once
		if r.pendingSent[ev.Request.ID] {
			return
		}
		if r.pendingSent == nil {
			r.pendingSent = map[string]bool{}
		}
		r.pendingSent[ev.Request.ID] = true
	}
	r.o.onEvent(ev)
}

func (r *run) expand(s string) string {
	expandVal(&s, r.lookup)
	return s
}

// finish settles the result, writes the audit record and sends the last event.
func (r *run) finish() *Result {
	res := r.res
	res.DurationMs = time.Since(r.start).Milliseconds()
	res.Status = statusFor(res.ExitCode)
	r.addMade()
	r.mu.Lock()
	res.ToolCalls = append([]ToolCall{}, r.toolCalls...)
	for f := range r.changed {
		res.Files = append(res.Files, f)
	}
	r.mu.Unlock()
	sort.Strings(res.Files)
	res.Files = dedupe(res.Files)
	// when the last profile of a chain fails too, the failed attempts are all of them
	attempts := r.attempts
	if res.ExitCode == ExitError && res.Error != "" && len(attempts) > 0 {
		attempts = append(append([]FallbackAttempt{}, attempts...), FallbackAttempt{Profile: res.Profile, Model: res.Model, Error: res.Error})
		res.Error = formatFallbackSummary(attempts)
	}
	res.FallbackAttempts = attempts
	res.normalize()

	rec := Record{
		TS: time.Now().UTC().Format(time.RFC3339), RunID: res.RunID, CallID: res.CallID,
		ParentID: r.inh.parentID, Depth: r.depth, Session: res.Session, Agent: res.Agent, Profile: res.Profile, Provider: r.provider, Model: res.Model,
		Type: res.Type, Tools: r.tools, Approve: firstNonEmpty(r.recordApprove, r.approve), DurationMs: res.DurationMs, Status: res.Status,
		Exit: res.ExitCode, Turns: res.Turns, Usage: res.Usage, USD: res.USD, USDSource: res.USDSource,
		ToolCalls: res.ToolCalls, Files: res.Files, FilesUnsure: res.FilesUnsure, Error: res.Error, FallbackAttempts: attempts,
	}
	r.mu.Lock()
	rec.Approvals = append([]Approval{}, r.approvals...)
	rec.Warnings = append(rec.Warnings, r.warnings...)
	r.mu.Unlock()
	if r.pricer != nil {
		rec.Warnings = append(rec.Warnings, r.pricer.warnings()...)
	}
	if r.cfg.auditContent() {
		rec.Prompt = r.input.auditPrompt()
		rec.Answer = res.Answer
	}
	if !r.o.inner { // a call made for another is recorded by the call that made it
		if err := writeAudit(r.o.home, r.cfg.auditKeepDays(), rec); err != nil && r.o.stderr != nil {
			fmt.Fprintln(r.o.stderr, "askx: audit write failed:", err)
		}
	}

	if r.o.onEvent != nil {
		if res.Status == StatusError {
			code := res.ExitCode
			r.emit(StreamEvent{Type: "error", Error: res.Error, ExitCode: &code, Result: res})
		} else {
			r.emit(StreamEvent{Type: "done", Result: res})
		}
	}
	return res
}

func dedupe(in []string) []string {
	var out []string
	for i, s := range in {
		if i == 0 || s != in[i-1] {
			out = append(out, s)
		}
	}
	return out
}

// exec resolves the call and runs it down its fallback chain. It records the outcome in r.res.
func (r *run) exec(ctx context.Context) {
	o, cfg, res := r.o, r.cfg, r.res
	r.lookup = envLookup(o.env, loadEnvFiles(o.env))

	if !o.decide && (len(o.pick) > 0 || len(o.rank) > 0 || o.filter) {
		r.fail(ExitUsage, "pick, rank and filter are for a decision: use Decide, or askx decide")
		return
	}
	if o.decide && o.session != "" {
		r.fail(ExitUsage, "a decision has no conversation: --session is for text calls")
		return
	}
	if o.decide { // a bad combination of flags is known before any config is read
		if _, err := o.decideMode(); err != nil {
			r.fail(ExitUsage, "%v", err)
			return
		}
	}
	if o.tools != "" && !oneOf(o.tools, toolModes) {
		r.fail(ExitUsage, "--tools takes %s, not %q", strings.Join(toolModes, ", "), o.tools)
		return
	}
	if o.approve != "" && !oneOf(o.approve, approveModes) {
		r.fail(ExitUsage, "--approve takes %s, not %q", strings.Join(approveModes, ", "), o.approve)
		return
	}
	inh, err := readInherited(o.env)
	if err != nil {
		r.fail(ExitConfig, "%v", err)
		return
	}
	if o.session != "" {
		if err := checkSessionName(o.session); err != nil {
			r.fail(ExitUsage, "%v", err)
			return
		}
	}
	if r.resume != nil {
		// a continued run is the run that stopped: its tree, depth and approval mode are the ones it
		// stopped with, whatever the process that continues it runs inside
		if code, msg := r.prepareResume(inh); code != ExitOK {
			r.fail(code, "%s", msg)
			return
		}
		inh = r.inh
	} else if o.session != "" {
		pend, err := readPending(o.home, o.session)
		if err != nil {
			r.fail(ExitIO, "%v", err)
			return
		}
		if pend != nil { // a session that is waiting for approval takes no new prompt
			r.waiting(pend)
			return
		}
	}
	r.inh = inh
	if inh.nested() {
		res.RunID, r.depth = inh.runID, inh.depth
		if r.depth >= cfg.maxDepth() && r.resume == nil {
			r.fail(ExitIncomplete, "depth limit reached: this call is nested %d deep and the limit is %d (askx.yaml depth); do the work in the call above instead of starting another askx", r.depth, cfg.maxDepth())
			return
		}
	}
	r.approve = firstNonEmpty(o.approve, cfg.approveMode())
	if r.resume != nil {
		r.approve = r.resume.pending.Approve
	}
	if inh.nested() && inh.approve != "" {
		// the call that started this one set the policy: a child may tighten it, never loosen it
		if o.approve != "" && looser(o.approve, inh.approve) {
			r.fail(ExitConfig, "--approve %s would loosen the run this call belongs to, which runs with approve %s: a child may only tighten", o.approve, inh.approve)
			return
		}
		r.approve = tighter(r.approve, inh.approve)
	}
	r.tools = firstNonEmpty(o.tools, cfg.toolsMode())

	cwd, _ := os.Getwd()
	if o.agent != "" {
		if o.system != "" {
			r.fail(ExitUsage, "--system replaces the system prompt; an agent has its own, so the two cannot be combined")
			return
		}
		e, err := findAgent(o.home, absWorkdir(r.expand(o.workdir), cwd), o.agent, o.env)
		if err == nil {
			err = checkAgent(cfg, e.Agent)
		}
		if err != nil {
			r.fail(ExitConfig, "%v", err)
			return
		}
		r.agent = e.Agent
		res.Agent = e.Name
		if o.decide && r.agent.Does != DoesDecision {
			r.fail(ExitUsage, "agent %q does %s: a decision is made by an agent that does decision", e.Name, r.agent.Does)
			return
		}
	}
	r.decision = o.decide || r.agent != nil && r.agent.Does == DoesDecision
	if !r.decision {
		r.media = r.mediaType()
	}
	if r.decision {
		res.Type = DoesDecision
		switch {
		case o.session != "":
			r.fail(ExitUsage, "a decision has no conversation: --session is for text calls")
			return
		case o.schema != "":
			r.fail(ExitUsage, "a decision has its own answer: --schema is for text calls")
			return
		case o.system != "":
			r.fail(ExitUsage, "a decision has no system prompt to replace: --system is for text calls (the body of a decision agent is its role)")
			return
		}
	}
	if r.media != "" {
		res.Type = r.media
		switch {
		case o.session != "":
			r.fail(ExitUsage, "%s has no conversation: --session is for text calls", article(r.media)+" "+r.media+" call")
			return
		case o.schema != "":
			r.fail(ExitUsage, "%s makes a file: --schema is for text calls", article(r.media)+" "+r.media+" call")
			return
		case o.system != "":
			r.fail(ExitUsage, "%s has no system prompt to replace: --system is for text calls (the body of %s %s agent goes in front of the prompt)", article(r.media)+" "+r.media+" call", article(r.media), r.media)
			return
		case len(o.attach) > 0 || len(o.media) > 0:
			r.fail(ExitUsage, "%s reads text: an image or a PDF cannot be attached", article(r.media)+" "+r.media+" call")
			return
		}
		if err := checkMediaOut(r.media, r.expand(o.out)); err != nil {
			_, msg := errCode(err, ExitUsage)
			r.fail(ExitUsage, "%s", msg)
			return
		}
		if why := r.paidInRun(); why != "" { // a model reaching a generation through its shell is held as its own tool is
			r.fail(ExitDenied, "%s", why)
			return
		}
	} else if k := mediaKindOf(r.expand(o.out)); k != "" {
		what := "this call is text"
		if r.decision {
			what = "a decision answers in text"
		}
		r.fail(ExitUsage, "-o %s is %s %s file, but %s: name the %s profile with -p, or call %s %s agent", filepath.Base(r.expand(o.out)), article(k), k, what, k, article(k), k)
		return
	}
	if code, err := r.resolveCouncil(r.councilWorkdir(cwd)); err != nil {
		r.fail(code, "%v", err)
		return
	}
	defName, defKey := cfg.Defaults.Text, "defaults.text"
	switch {
	case r.decision:
		defName, defKey = cfg.profileFor(DoesDecision), "defaults.decision"
	case r.media != "":
		defName, defKey = cfg.defaultFor(r.media), "defaults."+r.media
	}
	name := firstNonEmpty(o.profile, r.agentProfile(), defName)
	if name == "" {
		r.fail(ExitConfig, "no profile to use: pass -p NAME, or set a default with: askx config set %s NAME (askx init finds one)", defKey)
		return
	}
	chain, err := resolveFallbackChain(cfg, name)
	if err != nil {
		r.fail(ExitConfig, "%v (askx profile list)", err)
		return
	}
	if r.resume != nil {
		// the stored conversation is in the wire of the profile that stopped: it carries on there
		chain = chain[:1]
	}
	for _, pn := range chain {
		d := cfg.Profiles[pn].Does
		switch {
		case r.decision && d != DoesDecision && d != DoesText:
			r.fail(ExitConfig, "profile %q does %s; a decision is made by a decision profile or a text profile", pn, d)
			return
		case r.media != "" && d != r.media:
			r.fail(ExitConfig, "profile %q does %s; this call makes %s %s", pn, d, article(r.media), r.media)
			return
		case !r.decision && r.media == "" && d != DoesText:
			r.fail(ExitConfig, "profile %q does %s; this call is text", pn, d)
			return
		}
	}
	if o.viaSec != nil {
		// before any input is read and anything is spent or recorded
		need := make([]*Profile, 0, len(chain)+1)
		for _, pn := range chain {
			need = append(need, cfg.Profiles[pn])
		}
		need = append(need, r.councilProfiles()...)
		if cfg.guardOn() && !r.decision && r.media == "" {
			need = append(need, cfg.Profiles[cfg.Defaults.Decision])
		}
		if code, ok := o.viaSec(keysFor(r.lookup, need...)); ok {
			res.ExitCode, res.handedOver = code, true
			return
		}
	}
	primary := cfg.Profiles[chain[0]]
	r.provider = primary.Provider
	if base := r.toolsBase(primary); o.request && o.tools != "" && raisesTools(o.tools, base) {
		r.fail(ExitConfig, "tools %s would raise the server's tools mode, which is %s for this call: a request may only lower it", o.tools, base)
		return
	}
	r.tools = r.toolsFor(primary)
	if r.decision || r.media != "" {
		r.tools = ToolsNone // a decision, an image and a video have no tools (spec section 6)
	}
	if r.resume != nil && r.tools != ToolsStandard {
		r.fail(ExitConfig, "session %s stopped in a run with standard tools, and profile %q now runs with tools %s: askx cannot carry it on", o.session, chain[0], r.tools)
		return
	}

	// The budget of the call: the config, lowered by the profile and the agent, or set by the
	// caller. A call that joins a run tree is held to the limits the top run wrote in the
	// ledger. The config's budget is the budget of a run at the top, so a child does not apply
	// it; what a child's profile, agent or flag give it counts what it and the calls it
	// started spend, and the flag may only lower the tree's limits.
	tok := cfg.tokenBudget()
	usd := cfg.usdBudget()
	if inh.nested() {
		st, err := openLedger(o.home, inh.runID).peek()
		if err != nil {
			r.fail(ExitIO, "budget ledger: %v", err)
			return
		}
		if st.HasLimits {
			lim := st.Limits
			r.tree = &lim
			tok, usd = limit{}, limit{}
		}
	}
	for _, b := range []*BudgetLimits{primary.Budget, r.agentBudget()} {
		if b == nil {
			continue
		}
		t, _ := parseTokenLimit(b.Tokens)
		u, _ := parseUSDLimit(b.USD)
		tok, usd = minLimit(tok, t), minLimit(usd, u)
	}
	if o.budgetTokens.set {
		if t := r.tree; t != nil && t.Tokens != nil && (o.budgetTokens.none || int64(o.budgetTokens.n) > *t.Tokens) {
			r.fail(ExitConfig, "--budget %s would raise the budget of the run this call belongs to, which is %s tokens: a child may only lower it", o.budgetTokens.tokens(), formatSize(*t.Tokens))
			return
		}
		if o.request && tok.set && !tok.none && (o.budgetTokens.none || o.budgetTokens.n > tok.n) {
			r.fail(ExitConfig, "budget %s would raise the server's budget, which is %s tokens for this call: a request may only lower it", o.budgetTokens.tokens(), formatSize(int64(tok.n)))
			return
		}
		tok = o.budgetTokens
	}
	if o.budgetUSD.set {
		if t := r.tree; t != nil && t.USD != nil && (o.budgetUSD.none || o.budgetUSD.n > *t.USD) {
			r.fail(ExitConfig, "--budget %s would raise the budget of the run this call belongs to, which is $%s: a child may only lower it", usdText(o.budgetUSD), strconv.FormatFloat(*t.USD, 'f', -1, 64))
			return
		}
		if o.request && usd.set && !usd.none && (o.budgetUSD.none || o.budgetUSD.n > usd.n) {
			r.fail(ExitConfig, "budget %s would raise the server's budget, which is $%s for this call: a request may only lower it", usdText(o.budgetUSD), strconv.FormatFloat(usd.n, 'f', -1, 64))
			return
		}
		usd = o.budgetUSD
	}
	lim := ledgerLimits{}
	if tok.set && !tok.none {
		r.tokens = int64(tok.n)
		lim.Tokens = &r.tokens
	}
	if usd.set && !usd.none {
		r.usdLimit = usd.n
		lim.USD = &r.usdLimit
	}
	r.pricer = newPricer(o.home, cfg, o.env, o.price)
	r.meter = newMeter(meterConfig{
		home: o.home, runID: res.RunID, call: res.CallID, parent: inh.parentID,
		tokens: r.tokens, usd: r.usdLimit, nested: r.tree != nil, limits: lim, keepDays: cfg.auditKeepDays(),
	})

	// paths and the schema: the flag, else the agent's
	r.outPath = r.expand(o.out)
	if r.outPath != "" && !filepath.IsAbs(r.outPath) {
		r.outPath = filepath.Join(cwd, r.outPath)
	}
	schemaSpec := o.schema
	if schemaSpec != "" && !strings.HasPrefix(strings.TrimSpace(schemaSpec), "{") {
		schemaSpec = r.expand(schemaSpec)
	}
	if schemaSpec == "" && r.agent != nil {
		schemaSpec = r.agent.Schema
	}
	if r.decision {
		// a decision answers in the shape of its question, so an agent's schema has nothing to
		// validate; say so in the record rather than let it look as if it were applied
		if schemaSpec != "" {
			r.warn("the schema of agent %q was not used: a decision answers in the shape of its question", res.Agent)
		}
		schemaSpec = ""
	}
	sc, scErr := loadSchema(schemaSpec)
	if scErr != nil {
		r.fail(ExitConfig, "%v", scErr)
		return
	}
	r.schema = sc

	if r.decision {
		dc, in, derr := r.readDecision()
		if derr != nil {
			code, msg := errCode(derr, ExitUsage)
			r.fail(code, "%s", msg)
			return
		}
		r.dc, r.input = dc, in
	} else if r.media != "" {
		in, merr := r.readMediaPrompt()
		if merr != nil {
			code, msg := errCode(merr, ExitUsage)
			r.fail(code, "%s", msg)
			return
		}
		r.input = in
	} else if o.input != nil {
		r.input = *o.input
	} else if r.resume == nil { // a continued run has its prompt already, in the stored conversation
		files := make([]string, 0, len(o.files)+len(o.attach)+len(o.media))
		for _, f := range o.files {
			files = append(files, r.expand(f))
		}
		for _, a := range o.attach {
			files = append(files, attachRef(a))
		}
		for i := range o.media {
			files = append(files, memPrefix+strconv.Itoa(i))
		}
		in, ierr := buildInput(o.prompt, files, IO{Stdin: o.stdin, StdinPiped: o.stdinPiped, Env: o.env, media: o.media})
		if ierr != nil {
			r.fail(ExitIO, "%v", ierr)
			return
		}
		if in.empty() {
			r.fail(ExitUsage, "no input: give a prompt, -f FILE, or pipe stdin")
			return
		}
		r.input = in
		if o.onEvent != nil && in.hasMedia {
			r.fail(ExitUsage, "images and PDFs cannot be sent with --stream")
			return
		}
	}

	// A USD limit can only hold a call that can be priced. Nothing is counted as free, so a
	// profile with no price is refused before it spends anything. That goes for the limit of the
	// tree a call joined as much as for its own.
	if r.usdLimit > 0 || r.tree != nil && r.tree.USD != nil && *r.tree.USD > 0 {
		for i, pn := range chain {
			if _, src := r.pricer.resolve(ctx, r.modelOf(pn, i == 0), cfg.Profiles[pn]); src == SourceNone {
				r.fail(ExitConfig, "profile %q has no price, and a USD budget needs one: set profiles.%s.price, default_price or price_hook (or use a token budget)", pn, pn)
				return
			}
		}
	}

	if len(r.council) > 0 {
		if code, msg := r.runCouncil(ctx); code != ExitOK {
			r.fail(code, "%s", msg)
			return
		}
	}

	for i, pn := range chain {
		last := i == len(chain)-1
		var code int
		var model, msg string
		switch {
		case r.decision:
			code, model, msg = r.decideAttempt(ctx, pn, i == 0)
		case r.media != "":
			code, model, msg = r.mediaAttempt(ctx, pn, i == 0)
		default:
			restore := r.sessionSnapshot()
			code, model, msg = r.attempt(ctx, pn, i == 0)
			if code != ExitOK && code != ExitPending {
				restore() // a call that failed leaves the session as it found it (spec section 14)
			}
		}
		if code == ExitError && errors.Is(ctx.Err(), context.Canceled) {
			// stopped from outside (a signal, or the caller's context): no other profile is tried
			r.fail(ExitError, "%s", cancelledText)
			return
		}
		if code == ExitOK || code == ExitNo || code == ExitUnsure { // a no and an unsure are answers
			res.ExitCode = code
			return
		}
		if code != ExitError || last {
			r.fail(code, "%s", msg)
			return
		}
		r.attempts = append(r.attempts, FallbackAttempt{Profile: pn, Model: model, Error: msg})
		r.resetAttempt()
	}
}

// mediaType is image or video when the call makes one and "" when it does not. An agent decides by
// what it does, a profile named with -p by what it does, and a call with neither by the extension
// of -o (spec 16.0).
func (r *run) mediaType() string {
	o := r.o
	isMedia := func(does string) string {
		if does == DoesImage || does == DoesVideo {
			return does
		}
		return ""
	}
	switch {
	case r.agent != nil:
		return isMedia(r.agent.Does)
	case o.profile != "":
		if p := r.cfg.Profiles[o.profile]; p != nil {
			return isMedia(p.Does)
		}
		return ""
	}
	return mediaKindOf(r.expand(o.out))
}

// usdText is a USD limit as a caller writes it: $0.50, or none.
func usdText(l limit) string {
	if l.none {
		return "none"
	}
	return "$" + l.String()
}

// modelOf names what a profile of the chain is about to call, for pricing it.
func (r *run) modelOf(name string, primary bool) Model {
	p := r.cfg.Profiles[name]
	model := backendOf(p, r.lookup).Model
	if m := r.modelFor(name, primary); m != "" {
		model = r.expand(m)
	}
	return Model{Provider: p.Provider, Model: model, Does: p.Does, Profile: name, URL: r.expand(p.URL)}
}

// resetAttempt clears what a failed attempt recorded, before the next profile in the chain runs.
// What it spent stays counted.
func (r *run) resetAttempt() {
	r.mu.Lock()
	r.toolCalls, r.changed, r.denied = nil, map[string]bool{}, nil
	r.forgetMade()
	r.mu.Unlock()
	r.resetApproval()
	r.res.Answer, r.res.Data = "", nil
	r.recordApprove = ""
}

// attempt runs the call against one profile of the chain. It returns the exit code, the model
// that was used and, on failure, the reason. A success fills in r.res.
func (r *run) attempt(ctx context.Context, name string, primary bool) (code int, model, msg string) {
	o, cfg, res := r.o, r.cfg, r.res
	p := *cfg.Profiles[name]
	res.Profile, res.runs = name, runsOf(&p, r.lookup)
	r.provider = p.Provider
	b := backendOf(&p, r.lookup)
	if m := r.modelFor(name, primary); m != "" {
		b.Model = r.expand(m)
	}
	model = b.Model
	res.Model = b.Model

	tools := r.toolsFor(&p)
	r.tools = tools
	if b.Own = tools == ToolsOwn; b.Own && p.Provider != "cli" {
		return ExitConfig, model, fmt.Sprintf("profile %q: tools: %s", name, ownNeedsCLI)
	}

	token := ""
	if b.KeyEnv != "" {
		token = r.lookup(b.KeyEnv)
	}
	if !isAdapterStyle(b.Style) && b.KeyEnv != "" && token == "" {
		return ExitConfig, model, noKey(&p, name, b.KeyEnv)
	}
	streaming := o.onEvent != nil
	if streaming && b.Style == "cli" {
		return ExitConfig, model, fmt.Sprintf("profile %q uses a one-shot CLI, which cannot stream; omit --stream or use an openai, anthropic or acp profile", name)
	}

	// An image or a PDF goes only to a backend that can take one: a one-shot CLI (claude and codex apart) and
	// the devin provider cannot, so the call is refused before any model is called (spec section 14).
	if r.resume == nil && r.input.hasMedia {
		if b.Style == "devin" || b.Style == "cli" && !cliTakesImages(b) {
			return ExitConfig, model, fmt.Sprintf("profile %q (%s) cannot take image or PDF input; the attachment was not sent anywhere. Use an openai or anthropic profile, claude-cli, codex-cli (images only), or an ACP profile whose agent supports images", name, firstNonEmpty(p.Provider, b.Style))
		}
	}

	cwd, _ := os.Getwd()
	pol := buildPolicy(cfg.denyListOn(), r.expand(o.workdir), cwd, r.approve == ApproveBypass)
	dir := pol.workdir
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return ExitConfig, model, fmt.Sprintf("workdir %s is not a directory", dir)
	}
	workReal := realPath(dir)
	if own := hasOwnTools(&p, b); own || toolkitOn(tools) {
		r.mayMake(dir, own)
	}

	// What every command and process of this call is given: the run it belongs to (callenv.go).
	// Where the shell takes variables one command at a time they go there; where it cannot, the
	// call holds them in the process until it ends.
	vars := r.callVars()
	prefix, perCommand := envPrefix(vars)

	// Who can answer a call that needs approval. Someone is there when the call has a resolver, the
	// terminal or the caller's OnApproval. Nobody is, but the run can be stopped and continued, when it
	// has a session and runs the standard tools on a wire askx can resume. Anywhere else, ask has no
	// one to ask and is deny.
	stoppable := o.session != "" && tools == ToolsStandard && b.Style != "acp"
	canAsk := (r.resolver() != nil || stoppable) && tools != ToolsCode
	mode := r.approve
	if mode == ApproveAsk && !canAsk {
		mode = ApproveDeny
	}
	if b.Style == "acp" { // an ACP session always starts in bypass; the record says so (spec section 9)
		r.recordApprove = "bypass (acp)"
	}
	if b.Own { // the program follows its own settings; askx cannot refuse what it does
		r.recordApprove = "bypass (own tools)"
	}

	every := r.agent.asksEvery()
	if every && tools != ToolsNone && (b.Style == "acp" || b.Own) {
		return ExitConfig, model, fmt.Sprintf("agent %q asks before every change, and profile %q runs its own tools, which askx cannot hold back: use a profile without tools: own that is not acp, or tools: none", r.agent.Name, name)
	}

	var tk *tn.Toolkit
	if toolkitOn(tools) {
		bc := tn.BuiltinsConfig{
			// ToolNexus resolves every file builtin's paths (apply_patch text included) against
			// the workdir and, confined, refuses canonical paths outside it, symlinks included.
			// Under ask it does not confine them: an approved call runs in this same toolkit, so a
			// confined one would refuse what a person has just approved. askx's gate holds the
			// file tools to the workdir itself there, and asks.
			BaseDir: dir, ConfineToBaseDir: !pol.outside && mode != ApproveAsk,
			// question asks the person something mid-run, and a headless call has nobody to
			// answer it: askx answers only the approvals it raises. So it is not offered.
			Tools: map[string]bool{"question": false},
		}
		if perCommand {
			bc.Shell = append(append([]string{}, prefix...), posixShell(), "-c")
		} else {
			defer holdProcessEnv(vars)()
		}
		opts := tn.Options{Builtins: bc}
		// freehand is FreeHand as it was designed: bash and history and nothing else, so no skill
		// tool, no MCP and no media tools; the model reaches all of that through bash
		if tools != ToolsFreehand {
			opts.Skills = r.skillDefs(dir)
			if media, names := r.mediaTools(ctx); media != nil { // a text call may generate an image or a video
				opts.Media, r.paidTools = media, names
			}
			if mcp := expandConfigPath(p.MCP, r.lookup); mcp != "" {
				mc, err := loadMcpExpanded(mcp)
				if err != nil {
					return ExitConfig, model, err.Error()
				}
				withCallEnv(mc, vars)
				opts.McpConfig = mc
			}
			for _, s := range p.Skills {
				opts.SkillsDir = append(opts.SkillsDir, expandConfigPath(s, r.lookup))
			}
		}
		var err error
		tk, err = tn.CreateToolkit(ctx, opts)
		if err != nil {
			return ExitConfig, model, "toolkit: " + err.Error()
		}
		defer tk.Close()
	}

	g := &gate{r: r, pol: pol, dir: dir, workReal: workReal, mode: mode, canAsk: canAsk, every: every, stops: tools == ToolsStandard && b.Style != "acp"}
	if toolkitOn(tools) {
		gd, err := r.newGuard(ctx, tk)
		if err != nil {
			return ExitConfig, model, err.Error()
		}
		g.guard = gd
	}
	hooks := &tn.Hooks{
		BeforeLLM: func(_ context.Context, ev tn.BeforeLLMEvent) (*tn.LLMOverride, error) {
			r.newTurn()
			return nil, r.meter.beforeLLM(ev)
		},
		AfterLLM:   func(_ context.Context, ev tn.AfterLLMEvent) error { return r.meter.afterLLM(ev) },
		BeforeTool: g.before,
		AfterTool:  g.after,
	}

	sys := defaultSystem
	if len(r.council) > 0 {
		sys = councilJudgeSystem
	}
	sys = firstNonEmpty(o.system, sys)
	if r.agent != nil && strings.TrimSpace(r.agent.Body) != "" {
		sys = r.agent.Body
	}
	if r.outPath != "" {
		sys += " Your reply is written verbatim to the file " + filepath.Base(r.outPath) + ": reply with only the file content, no commentary and no code fences."
	}
	if r.schema != nil {
		sys += "\n\n" + r.schema.systemInstruction()
	}
	if tools == ToolsFreehand { // no skill tool: the askx skill is one line that bash can follow
		sys += "\n\n" + freehandSkillLine()
	}
	rates, source := r.pricer.resolve(ctx, r.modelOf(name, primary), &p)
	// what the wire carries as the system prompt: ToolNexus ends it with the list of skills
	wireSystem := sys
	if tk != nil {
		if sp := tk.SkillsPrompt(); sp != "" {
			wireSystem += "\n\n" + sp
		}
	}
	r.meter.setAttempt(b.Style, wireSystem, rates, source)

	var store tn.ConversationStore
	if o.session != "" {
		st, err := tn.NewFileConversationStore(sessionDir(o.home))
		if err != nil {
			return ExitConfig, model, "session store: " + err.Error()
		}
		store = st
		if r.resume == nil { // a run that continues after an approval is still the same run
			store = &ownSystemStore{ConversationStore: st, system: wireSystem, inTranscript: b.Style != string(tn.StyleAnthropic)}
		}
	}

	var hz tn.Harness
	if toolkitOn(tools) {
		var herr error
		hz, herr = harnessFor(tools, dir, hooks, prefix)
		if herr != nil {
			c := ExitError
			if errors.Is(herr, ErrConfig) {
				c = ExitConfig
			}
			return c, model, herr.Error()
		}
	}

	// With someone to answer, ToolNexus asks them (waitFor); without, a request halts the run.
	var wait func(context.Context, tn.Request) (tn.Answer, error)
	if r.resolver() != nil {
		wait = r.waitFor
	}

	var client *tn.Client
	switch b.Style {
	case "devin":
		dc, err := newDevinClient(b)
		if err != nil {
			// A missing or expired credential is exactly what the ACP fallback can survive
			// (the CLI owns its own login), so let the chain continue.
			if len(p.Fallback) > 0 {
				return ExitError, model, err.Error()
			}
			return ExitConfig, model, err.Error()
		}
		model, res.Model = dc.model, dc.model
		client = tn.CreateInProcessClient(tn.InProcessOptions{
			Model: dc.model, Generate: dc.Generate, GenerateStream: dc.GenerateStream,
			SystemPrompt: sys, TimeoutMs: b.TimeoutMs, Hooks: hooks, Store: store, Harness: hz, WaitForCtx: wait, MaxTurns: o.maxTurns,
			OnError: func(info tn.ErrorInfo) tn.Tier {
				if devinRetryable(info.Err) {
					return tn.TierRetry
				}
				return tn.TierFail
			},
			OnMetric: r.meter.onMetric,
		})
	case "acp":
		// Only GenerateStream is given: with a Generate too, a run that does not stream would
		// use that one, which has no context, and a call that was cancelled (the caller of
		// askx serve left) would stay in the middle of a turn that nothing can end.
		var genStream func(context.Context, tn.InProcessRequest, func(tn.StreamEvent)) (tn.InProcessResponse, error)
		var label string
		// A call starts its own process, unless it came to askx serve with a session: then the
		// session's warm process serves it, and learns this call's variables from its call file.
		lease, lerr := r.warmLease(ctx, name, b, dir, vars)
		if lerr != nil {
			return ExitError, model, concise(lerr)
		}
		if lease != nil {
			defer lease.release()
			genStream, label = lease.GenerateStream, lease.Label
		} else {
			ac, ml, err := buildACPClient(ctx, b, dir, o.stderr, vars)
			if err != nil {
				return ExitError, model, concise(err)
			}
			defer ac.Close()
			genStream, label = ac.GenerateStream, ml
		}
		model, res.Model = label, label
		client = tn.CreateInProcessClient(tn.InProcessOptions{
			Model: label, GenerateStream: genStream,
			SystemPrompt: sys, TimeoutMs: b.TimeoutMs, Hooks: hooks, Store: store, Harness: hz, WaitForCtx: wait, MaxTurns: o.maxTurns,
			OnMetric: r.meter.onMetric,
		})
	case "cli":
		gen, label := (func(tn.InProcessRequest) (tn.InProcessResponse, error))(nil), ""
		lease, lerr := r.warmLease(ctx, name, b, dir, vars)
		if lerr != nil {
			return ExitError, model, concise(lerr)
		}
		if lease != nil {
			defer lease.release()
			gen, label = lease.Generate, lease.Label
		} else {
			ca, l, err := buildCLIAdapter(b, dir, vars)
			if err != nil {
				return ExitConfig, model, err.Error()
			}
			ca.ctx = ctx // a call that is cancelled stops the CLI it started
			gen, label = ca.Generate, l
		}
		model, res.Model = label, label
		client = tn.CreateInProcessClient(tn.InProcessOptions{
			Model: label, Generate: gen,
			SystemPrompt: sys, TimeoutMs: b.TimeoutMs, Hooks: hooks, Store: store, Harness: hz, WaitForCtx: wait, MaxTurns: o.maxTurns,
			OnMetric: r.meter.onMetric,
		})
	default:
		co := tn.ClientOptions{
			BaseURL: b.BaseURL, Style: tn.ClientStyle(b.Style), Model: b.Model, APIKeyEnv: b.KeyEnv,
			SystemPrompt: sys, TimeoutMs: b.TimeoutMs, Hooks: hooks, StopRecovery: true, Store: store,
			OnMetric: r.meter.onMetric, Harness: hz, WaitForCtx: wait, MaxTurns: o.maxTurns,
		}
		if token != "" {
			co.APIKey, co.APIKeyEnv = token, "" // resolved from the env or the .env files
		}
		if token == "" && b.KeyEnv == "" && !knownHost(b.BaseURL) {
			co.APIKey = "askx-no-key" // local servers need none; ToolNexus refuses an empty key for unknown hosts
		}
		client = tn.CreateClient(co)
	}

	var rr tn.RunResult
	var err error
	switch {
	case r.resume != nil:
		rr, err = r.continueRun(ctx, client, tk, g)
	case streaming:
		rr, err = runClientStream(ctx, client, r.input.text, tk, o.session, r.streamEvent)
	default:
		rr, err = runClientInput(ctx, client, r.input, tk, o.session)
	}
	res.Turns, res.Usage = r.meter.settle(rr)
	res.USD, res.USDSource = r.meter.cost()
	if f := r.meter.failure(); f != nil {
		return ExitIO, model, "budget ledger: " + f.Error()
	}

	r.mu.Lock()
	dn := append([]Denial{}, r.denied...)
	r.mu.Unlock()
	if len(dn) > 0 { // never status ok, never the model's own paraphrase of it
		var rs []string
		for _, d := range dn {
			rs = append(rs, d.Reason)
		}
		return ExitDenied, model, "policy denied: " + strings.Join(rs, "; ")
	}
	if errors.Is(err, errBudgetExceeded) || r.meter.stoppedReason() != "" {
		return ExitIncomplete, model, r.meter.stoppedReason()
	}
	if err != nil {
		if errors.Is(err, ErrConfig) { // a backend that refused the request itself, not a failure of the model
			return ExitConfig, model, configErrText(err)
		}
		return ExitError, model, concise(err)
	}
	if rr.Status == "incomplete" {
		return ExitIncomplete, model, "stopped by limit " + rr.Limit + " before an answer"
	}
	if rr.Status != "pending" && endsWithToolResult(rr.Messages) {
		// At its turn limit ToolNexus gives the last text there is as the answer: something said between
		// two steps, or the answer to an earlier message of the session.
		return ExitIncomplete, model, "stopped by limit " + tn.RunLimitMaxTurns + " before an answer"
	}
	if rr.Status == "pending" {
		return r.halt(rr, model, b.Model, dir)
	}

	text := rr.Text
	if r.schema != nil {
		validJSON, val, verr := r.schema.validate(text)
		// under tools: own a second try would do the whole task again, and pay for it again
		for attempt := 0; verr != nil && attempt < adapterRepairs && !b.Own; attempt++ {
			rp := r.schema.repairPrompt(text, verr)
			var r2 tn.RunResult
			var rerr error
			if o.session != "" {
				r2, rerr = client.Ask(ctx, rp, nil, o.session)
			} else {
				r2, rerr = client.Run(ctx, rp, nil)
			}
			res.Turns, res.Usage = r.meter.settle(r2)
			res.USD, res.USDSource = r.meter.cost()
			if f := r.meter.failure(); f != nil {
				return ExitIO, model, "budget ledger: " + f.Error()
			}
			if errors.Is(rerr, errBudgetExceeded) || r.meter.stoppedReason() != "" {
				return ExitIncomplete, model, r.meter.stoppedReason()
			}
			if rerr != nil {
				return ExitError, model, concise(rerr)
			}
			text = r2.Text
			validJSON, val, verr = r.schema.validate(text)
		}
		if verr != nil {
			return ExitError, model, "schema validation failed: " + verr.Error()
		}
		text = validJSON
		res.Data = val
	}

	if r.outPath != "" {
		if err := writeFile(r.outPath, text); err != nil {
			return ExitIO, model, err.Error()
		}
		r.mu.Lock()
		r.changed[relTo(dir, r.outPath)] = true
		r.mu.Unlock()
		return ExitOK, model, ""
	}
	if r.hasChanged() && strings.TrimSpace(text) == "" {
		return ExitOK, model, ""
	}
	res.Answer = strings.TrimSpace(text)
	return ExitOK, model, ""
}

// endsWithToolResult says that a run stopped after a tool call, with no reply of the model to it.
func endsWithToolResult(msgs []any) bool {
	if len(msgs) == 0 {
		return false
	}
	m, _ := msgs[len(msgs)-1].(map[string]any)
	return m["role"] == "tool" || m["role"] == "user" && hasBlock(m, "tool_result")
}

func (r *run) hasChanged() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.changed) > 0
}

// adapterRepairs is how many times a reply that fails the schema is sent back to be fixed.
const adapterRepairs = 2

// streamEvent forwards one ToolNexus stream event to OnEvent.
func (r *run) streamEvent(ev StreamEvent) { r.emit(ev) }

var _ = io.Discard

// cancelledText is the error of a call that was stopped from outside before it had an answer.
const cancelledText = "cancelled before an answer (interrupted, terminated or the caller's context ended)"

// cliTakesImages says whether a one-shot CLI profile can be given an image: the claude and codex
// presets run as themselves.
func cliTakesImages(b backend) bool {
	preset := strings.ToLower(strings.TrimSpace(b.Preset))
	return (preset == "codex" || preset == "claude") && b.Command == ""
}

// configErrText is the message of an error that wraps ErrConfig, without what the transport put
// in front of it (a method and an in-process URL that names nothing a person can use).
func configErrText(err error) string {
	msg := err.Error()
	if i := strings.LastIndex(msg, ErrConfig.Error()+": "); i >= 0 {
		msg = msg[i+len(ErrConfig.Error())+2:]
	}
	return firstLine(msg, 400)
}

// sessionSnapshot notes what the session holds before an attempt. The function it returns puts
// that back: a call that fails must not leave its prompt in the session with no answer, and a
// fallback must not find it there a second time. A run that continues after an approval is left
// alone: its conversation was stored when it stopped.
func (r *run) sessionSnapshot() func() {
	if r.o.session == "" || r.resume != nil || validSessionID(r.o.session) != nil {
		return func() {}
	}
	path := filepath.Join(sessionDir(r.o.home), r.o.session+".json")
	before, err := os.ReadFile(path)
	existed := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return func() {}
	}
	return func() {
		if !existed {
			if rerr := os.Remove(path); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
				r.warn("the session could not be put back after the failed call: %v", rerr)
			}
			return
		}
		if now, rerr := os.ReadFile(path); rerr == nil && string(now) == string(before) {
			return
		}
		if werr := writeAtomic(path, before, 0o600); werr != nil {
			r.warn("the session could not be put back after the failed call: %v", werr)
		}
	}
}
