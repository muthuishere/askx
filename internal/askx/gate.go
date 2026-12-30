package askx

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// What the policy says about one tool call (spec section 9).
const (
	actAllow = "allow"
	actDeny  = "deny"
	actAsk   = "ask"
)

type verdict struct {
	action  string
	reason  string // why a call is denied or asked about
	path    string
	command string // bash only, secrets redacted
}

// builtinFileTools are the ToolNexus builtins that take a path. ToolNexus keeps them inside the
// workdir itself, except where askx turns that off so that an approved call can leave it.
var builtinFileTools = map[string]bool{
	"read": true, "write": true, "edit": true, "multiedit": true, "grep": true, "glob": true,
	"apply_patch": true, "notebook_edit": true,
}

// gate decides every tool call of one attempt: the fixed rules first (the deny list, then the
// working directory), then, when the guard is on, the guard, which can only raise the decision.
type gate struct {
	r        *run
	pol      *policy
	dir      string // the working directory
	workReal string // the same, with symlinks resolved
	mode     string // the mode in force: the run's approve mode, deny where nobody could answer
	canAsk   bool   // a call that needs approval can be put to someone, or stopped on
	guard    *guard // nil when guard is off
	every    bool   // each change is asked about, inside the folder too (approve: every)
	stops    bool   // a run of this kind stops and waits when it has a session (standard tools, not ACP)
}

// check is the decision for one call. An approved call has been asked about already, so only
// the rules nobody may waive apply to it.
func (g *gate) check(ctx context.Context, ev tn.BeforeToolEvent, approved bool) (verdict, error) {
	// the deny list is refused in every mode: bypass skips the question, never this
	if ev.Name == "bash" {
		cmd, _ := ev.Args["command"].(string)
		if why := g.pol.checkCommand(cmd); why != "" {
			return verdict{action: actDeny, reason: why, command: redactCommand(cmd)}, nil
		}
	}
	v := verdict{action: actAllow}
	if approved {
		return v, nil
	}
	if w := g.workdir(ev); w != nil {
		v = *w
	}
	if p := g.paid(ev); p != nil && v.action != actDeny { // a generation costs money (media.go)
		v = *p
	}
	if g.every && v.action == actAllow && !onlyLooks(ev) {
		if g.r.allowed(ev) {
			v.reason = "approved with its button on the chat page"
		} else {
			v = g.askFirst(ev)
		}
	}
	if g.guard != nil && v.action != actDeny {
		gv, err := g.guard.check(ctx, ev)
		if err != nil {
			return verdict{}, err
		}
		switch {
		case gv.action == actDeny:
			v = verdict{action: actDeny, reason: gv.reason, path: v.path, command: v.command}
		case gv.action == actAsk && v.action == actAllow:
			v = verdict{action: actAsk, reason: gv.reason, path: v.path, command: v.command}
		case v.action == actAllow && gv.reason != "":
			v.reason = gv.reason // the audit record shows what the guard thought of a call it let through
		}
	}
	if v.action == actAsk && !g.askable(ev) {
		v = verdict{action: actDeny, reason: v.reason + g.noAsker(), path: v.path, command: v.command}
	}
	return v, nil
}

func (g *gate) askFirst(ev tn.BeforeToolEvent) verdict {
	v := verdict{action: actAsk, reason: "this agent asks before every change", path: argPath(ev.Args)}
	if ev.Name == "bash" {
		cmd, _ := ev.Args["command"].(string)
		v.command = redactCommand(cmd)
	}
	return v
}

// noAskerHint is what a refusal says when the call would have been put to someone and there is no
// one to put it to.
const noAskerHint = " (this needs approval and nobody can give it here: run where someone can, or pass --session to stop and be asked later)"

// noAskerNoStop is the same for a run that never stops (freehand, code, an ACP profile, a call
// inside code mode): a session would not help it, so the refusal does not offer one.
const noAskerNoStop = " (this needs approval and nobody can give it here: run where someone can)"

// noAsker is the hint for this run: it names --session only where a session would stop the run.
func (g *gate) noAsker() string {
	if g.stops {
		return noAskerHint
	}
	return noAskerNoStop
}

// askable says whether a call can be put to someone. A call that a script makes inside code mode
// cannot: it cannot be paused and continued later.
func (g *gate) askable(ev tn.BeforeToolEvent) bool { return g.canAsk && ev.ParentID == "" }

// workdir is the working directory rule. A file tool that reaches outside the workdir, a read as
// much as a write, is a secure operation (spec section 9): under deny it ends the run, under ask
// it is put to someone, and under bypass nothing is checked. ToolNexus confines the file tools
// too under deny, but the gate decides first, so the run ends as denied.
func (g *gate) workdir(ev tn.BeforeToolEvent) *verdict {
	if g.pol.outside {
		return nil
	}
	destructive := isDestructive(ev)
	if !destructive && !builtinFileTools[ev.Name] && ev.Name != "bash" {
		return nil
	}
	asks := g.mode == ApproveAsk
	paths := toolPaths(ev.Args)
	if ev.Name == "bash" {
		paths = nil
		if wd, ok := ev.Args["workdir"].(string); ok && wd != "" {
			paths = []string{wd}
		}
	}
	for _, tp := range paths {
		if ev.Name == "read" && g.r.attachedHere(tp) { // the person gave it to this conversation
			continue
		}
		abs := tp
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(g.dir, abs)
		}
		why := ""
		switch {
		case !insideReal(g.workReal, g.dir, tp):
			why = "outside working directory: " + tp
		case destructive && hardlinked(realPath(abs)):
			why = "hardlinked file: " + tp
		default:
			continue
		}
		if asks {
			return &verdict{action: actAsk, reason: why, path: tp}
		}
		if g.r.approve == ApproveAsk { // ask was set, and nobody can be asked
			why += g.noAsker()
		}
		return &verdict{action: actDeny, reason: why, path: tp}
	}
	return nil
}

// before is the BeforeTool hook.
func (g *gate) before(ctx context.Context, ev tn.BeforeToolEvent) (*tn.ToolOverride, error) {
	r := g.r
	r.toolBegan(ev.Name, ev.ID)
	if isDestructive(ev) {
		r.mu.Lock()
		r.destructive[ev.ID] = true
		r.mu.Unlock()
	}
	r.noteCall(ev)
	v, err := g.check(ctx, ev, false)
	if err != nil {
		return nil, err
	}
	switch v.action {
	case actDeny:
		return r.denyCall(ev.Name, v.reason, v.path, v.command)
	case actAsk:
		return r.raise(ev, v), nil
	}
	if v.reason != "" { // allowed by the guard: its opinion is part of the record
		r.mu.Lock()
		r.guarded[ev.ID] = v.reason
		r.mu.Unlock()
	}
	if p, _ := ev.Args["path"].(string); ev.Name == "read" && r.attachedHere(p) {
		return r.readGiven(ctx, ev.Args)
	}
	return nil, nil
}

// denyCall records a refused call and stops the run: a denied call is never an ok run.
func (r *run) denyCall(tool, why, path, command string) (*tn.ToolOverride, error) {
	r.mu.Lock()
	r.toolCalls = append(r.toolCalls, ToolCall{Name: tool, Decision: actDeny, Reason: why, Path: path, Command: command})
	r.denied = append(r.denied, Denial{Tool: tool, Reason: why})
	r.mu.Unlock()
	r.emit(StreamEvent{Type: "denied", Tool: tool, Reason: why})
	return nil, errPolicyDenied
}

// raise turns a call that needs approval into a request. The tool has not run and is not run
// here: with a resolver ToolNexus runs it once after a yes, and without one the run stops.
func (r *run) raise(ev tn.BeforeToolEvent, v verdict) *tn.ToolOverride {
	args := make(map[string]any, len(ev.Args))
	for k, a := range ev.Args {
		args[k] = a
	}
	data := map[string]any{"tool": ev.Name, "arguments": args}
	if v.reason != "" {
		data["reason"] = v.reason
	}
	req := tn.Request{
		ID: newID(), Kind: "approval", Prompt: promptFor(ev.Name, v.reason), Data: data,
		ExpiresAt: time.Now().Add(r.cfg.approveTTL()).UTC().Format(time.RFC3339),
	}
	ac := &askedCall{callID: ev.ID, tool: ev.Name, args: args, reason: v.reason, req: req}
	r.mu.Lock()
	r.requests[req.ID] = ac
	r.asked[ev.ID] = ac
	r.mu.Unlock()
	res := tn.Pending(req)
	return &tn.ToolOverride{Result: &res}
}

// noteCall remembers the calls of the turn in flight, in the order the model made them.
func (r *run) noteCall(ev tn.BeforeToolEvent) {
	if ev.ParentID != "" {
		return
	}
	r.mu.Lock()
	r.turnCalls = append(r.turnCalls, ev.ID)
	r.mu.Unlock()
}

// noteResult keeps what a call of the turn in flight returned. A run that stops for approval
// must give every result of its turn back when it continues, because ToolNexus drops them all
// and takes them from the host.
func (r *run) noteResult(ev tn.AfterToolEvent) {
	if ev.ParentID != "" {
		return
	}
	r.mu.Lock()
	r.turnOut[ev.ID] = turnResult{ID: ev.ID, Output: ev.Result.Output, IsError: ev.Result.IsError}
	r.mu.Unlock()
}

// newTurn forgets the calls and results of the turn before: a turn is what the model said in one
// reply.
func (r *run) newTurn() {
	r.mu.Lock()
	r.turnCalls, r.turnOut = nil, map[string]turnResult{}
	r.mu.Unlock()
}

// after is the AfterTool hook.
func (g *gate) after(_ context.Context, ev tn.AfterToolEvent) (*tn.ToolOverride, error) {
	r := g.r
	r.noteResult(ev)
	r.toolRan(ev)
	te := ToolCall{Name: ev.Name, OK: !ev.Result.IsError, Decision: actAllow, Path: argPath(ev.Args)}
	if ev.Name == "bash" {
		cmd, _ := ev.Args["command"].(string)
		te.Command = redactCommand(cmd)
	}
	if ev.Result.IsError {
		te.Error = redactCommand(firstLine(ev.Result.Output, 200))
	} else if r.paidTools[ev.Name] { // a generation: the file it made
		if p := readyPath(ev.Result.Output); p != "" {
			te.Path = relTo(g.dir, p)
		}
	}
	r.mu.Lock()
	if ac := r.asked[ev.ID]; ac != nil { // asked about, and answered yes: it ran
		te.Decision, te.Reason = actAsk, "approved"
	} else if why := r.guarded[ev.ID]; why != "" {
		te.Reason = why
	}
	r.toolCalls = append(r.toolCalls, te)
	if !ev.Result.IsError && ev.Name != "bash" && (r.destructive[ev.ID] || fileWriters[ev.Name]) {
		for _, tp := range toolPaths(ev.Args) {
			r.changed[relTo(g.dir, tp)] = true
		}
	}
	r.mu.Unlock()
	return nil, nil
}

// requestFor finds the call a request was raised for.
func (r *run) requestFor(id string) *askedCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.requests[id]
}

// waitFor is the resolver ToolNexus calls when a request is raised and someone is there to
// answer: the caller's OnApproval or the terminal. It is asked one question at a time.
func (r *run) waitFor(ctx context.Context, req tn.Request) (tn.Answer, error) {
	ac := r.requestFor(req.ID)
	if ac == nil || req.Kind != "approval" || r.resolver() == nil {
		return tn.Answer{}, fmt.Errorf("a tool asked for input (%s): askx answers only the approvals it raises", req.Kind)
	}
	r.askMu.Lock()
	defer r.askMu.Unlock()
	view := requestView(req)
	r.emit(StreamEvent{Type: "pending", Request: view}) // before anyone is asked
	if r.o.approverBy == byTerminal {                   // it hides and shows for itself
		view = &PendingRequest{ID: req.ID, Kind: req.Kind, Prompt: req.Prompt, Data: req.Data}
	}
	ok, reason, answer := r.putToResolver(ctx, view)
	r.settle(ac, answer, r.o.approverBy, reason)
	if ok {
		return tn.Answer{ID: req.ID, Ok: true}, nil
	}
	return tn.AnswerDeclined(req.ID, reason), nil
}

// putToResolver asks the resolver and waits for it, but no longer than the request lives
// (approve_ttl). It returns the answer and how it is worded in the audit record.
func (r *run) putToResolver(ctx context.Context, view *PendingRequest) (ok bool, reason, answer string) {
	approve := r.resolver()
	type reply struct {
		ok     bool
		reason string
	}
	ch := make(chan reply, 1)
	go func() {
		o, why := approve(*view)
		ch <- reply{o, why}
	}()
	timer := time.NewTimer(r.cfg.approveTTL())
	defer timer.Stop()
	select {
	case x := <-ch:
		if x.ok {
			return true, "", answerApproved
		}
		return false, firstNonEmpty(x.reason, "declined"), answerDeclined
	case <-timer.C:
		return false, "expired", answerExpired
	case <-ctx.Done():
		return false, "cancelled", answerDeclined
	}
}

// settle records how a request was answered: in the audit record, and, for a call that will not
// run, as the call.
func (r *run) settle(ac *askedCall, answer, by, reason string) {
	if answer == answerApproved {
		r.toolBegan(ac.tool, ac.callID) // it starts now, not when it was asked about
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ac.answer, ac.by = answer, by
	r.approvals = append(r.approvals, Approval{ID: ac.req.ID, Answer: answer, By: by})
	if answer == answerApproved {
		return // the after-tool hook records the call, with its result
	}
	te := ToolCall{Name: ac.tool, Decision: actAsk, Reason: answer, Path: argPath(ac.args)}
	if reason != "" && reason != answer {
		te.Reason = answer + ": " + redactCommand(reason)
	}
	if ac.tool == "bash" {
		cmd, _ := ac.args["command"].(string)
		te.Command = redactCommand(cmd)
	}
	r.toolCalls = append(r.toolCalls, te)
}

// resetApproval clears what the gate keeps of an attempt.
func (r *run) resetApproval() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.destructive, r.guarded = map[string]bool{}, map[string]string{}
	r.requests, r.asked = map[string]*askedCall{}, map[string]*askedCall{}
	r.turnCalls, r.turnOut = nil, map[string]turnResult{}
	r.approvals = nil
}
