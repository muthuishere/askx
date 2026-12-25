package askx

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// Stop and resume (spec section 9). A run that needs an approval nobody can give is stopped: the
// request goes into sessions/NAME.pending.json and the process ends with exit 7. askx session
// approve or decline continues it, in another process, as the same run.

// resumeState is a call that continues a run which stopped for approval.
type resumeState struct {
	session   string
	requestID string
	approve   bool
	reason    string // why a decline, as the person gave it
	pending   *pendingFile
}

// resolver is who answers an approval request as it is raised, or nil when there is nobody. A
// terminal is a person at one process: a call that belongs to a run has none of its own.
func (r *run) resolver() Approver {
	if r.o.approver == nil {
		return nil
	}
	if r.o.approverBy == byTerminal && r.inh.nested() {
		return nil
	}
	return r.o.approver
}

// waiting ends a call that names a session which is waiting for approval: nothing new is asked in
// it until the request is answered. It answers with the request that is waiting.
func (r *run) waiting(pend *pendingFile) {
	r.res.Pending = pend.view()
	r.res.ExitCode = ExitPending
	if pend.expired(time.Now()) {
		r.res.Error = fmt.Sprintf("session %s has a request that expired and cannot be approved: askx session decline %s %s clears it", r.o.session, r.o.session, pend.Request.ID)
	}
}

// halt is the end of a run that ToolNexus stopped on a request: the request, the results of the
// turn and what is needed to carry on go into the pending file, and the call ends with exit 7.
func (r *run) halt(rr tn.RunResult, model, requested, dir string) (int, string, string) {
	if rr.Pending == nil {
		return ExitError, model, "the run stopped for input and did not say what for"
	}
	ac := r.requestFor(rr.Pending.ID)
	if ac == nil || rr.Pending.Kind != "approval" {
		return ExitError, model, fmt.Sprintf("a tool asked for input (%s): askx answers only the approvals it raises", rr.Pending.Kind)
	}
	if r.o.session == "" {
		return ExitDenied, model, "a call needs approval and there is no session to wait in: pass --session NAME"
	}

	// Every call of the turn except the halted one comes back on resume, with what it returned. A
	// call that never ran, because it needed an approval of its own, says so.
	r.mu.Lock()
	results := make([]turnResult, 0, len(r.turnCalls))
	for _, id := range r.turnCalls {
		if id == ac.callID {
			continue
		}
		if t, ok := r.turnOut[id]; ok {
			results = append(results, t)
		} else {
			results = append(results, turnResult{ID: id, Output: notRunText, IsError: true})
		}
	}
	r.mu.Unlock()

	te := ToolCall{Name: ac.tool, Decision: actAsk, Reason: "waiting for approval", Path: argPath(ac.args)}
	if ac.tool == "bash" {
		cmd, _ := ac.args["command"].(string)
		te.Command = redactCommand(cmd)
	}
	r.mu.Lock()
	r.toolCalls = append(r.toolCalls, te)
	r.mu.Unlock()

	pf := &pendingFile{
		Request:   PendingRequest{ID: ac.req.ID, Kind: ac.req.Kind, Prompt: ac.req.Prompt, Data: ac.req.Data},
		CallID:    ac.callID,
		ExpiresAt: ac.req.ExpiresAt,
		RunID:     r.res.RunID, Profile: r.res.Profile, Agent: r.res.Agent,
		ParentID: r.inh.parentID, Depth: r.depth, Approve: r.approve, Model: requested,
		Workdir: dir, System: r.o.system, Out: r.outPath,
		TurnResults: results,
	}
	if r.schema != nil {
		pf.Schema = r.schema.raw
	}
	if err := writePending(r.o.home, r.o.session, pf); err != nil {
		return ExitIO, model, "pending file: " + err.Error()
	}
	r.res.Pending = pf.view()
	return ExitPending, model, ""
}

// prepareResume checks that a request can be answered and makes the call the run that stopped.
// It returns the exit code and the reason when it cannot.
func (r *run) prepareResume(caller inherited) (int, string) {
	rs, o := r.resume, r.o
	pend, err := readPending(o.home, rs.session)
	if err != nil {
		return ExitIO, err.Error()
	}
	if pend == nil {
		return ExitUsage, fmt.Sprintf("session %s is not waiting for approval", rs.session)
	}
	if rs.requestID != pend.Request.ID {
		return ExitUsage, fmt.Sprintf("session %s is waiting for request %s, not %s: an answer applies only to the call it was asked about", rs.session, pend.Request.ID, rs.requestID)
	}
	if rs.approve {
		// an approval is a person's: a run that is itself inside a run is not one
		if caller.nested() {
			return ExitDenied, "an approval is for a person: it cannot be given from inside a run"
		}
		if pend.expired(time.Now()) {
			return ExitDenied, fmt.Sprintf("request %s expired at %s and can no longer be approved: askx session decline %s %s clears it", pend.Request.ID, pend.ExpiresAt, rs.session, pend.Request.ID)
		}
	}
	rs.pending = pend

	// the run that stopped, not the process that continues it
	r.res.RunID = pend.RunID
	r.depth = pend.Depth
	r.inh = inherited{parentID: pend.ParentID, depth: pend.Depth}
	if pend.Depth > 0 || pend.ParentID != "" {
		r.inh.runID = pend.RunID
	}
	o.agent, o.profile, o.model = pend.Agent, pend.Profile, pend.Model
	o.workdir, o.system, o.schema, o.out = pend.Workdir, pend.System, pend.Schema, pend.Out
	o.tools, o.approve, o.prompt = "", "", ""
	o.files, o.attach, o.media = nil, nil, nil
	o.session = rs.session
	return ExitOK, ""
}

// continueRun answers the request that stopped the run, with the tool run once if it was approved,
// and carries the conversation on from the stored transcript.
func (r *run) continueRun(ctx context.Context, client *tn.Client, tk *tn.Toolkit, g *gate) (tn.RunResult, error) {
	rs := r.resume
	pend := rs.pending
	req := tn.Request{ID: pend.Request.ID, Kind: pend.Request.Kind, Prompt: pend.Request.Prompt, Data: pend.Request.Data, ExpiresAt: pend.ExpiresAt}
	tool, _ := req.Data["tool"].(string)
	args, _ := req.Data["arguments"].(map[string]any)
	why, _ := req.Data["reason"].(string)
	ac := &askedCall{callID: pend.CallID, tool: tool, args: args, reason: why, req: req}
	r.mu.Lock()
	r.requests[req.ID] = ac
	r.asked[ac.callID] = ac
	r.mu.Unlock()

	var halted turnResult
	switch {
	case !rs.approve:
		r.settle(ac, answerDeclined, bySession, rs.reason)
		out := "declined/expired: " + req.Prompt
		if rs.reason != "" {
			out = "declined: " + rs.reason
		}
		halted = turnResult{ID: ac.callID, Output: out, IsError: true}
	case pend.Result != nil:
		// an earlier approval already ran the call and the run after it failed: it is not run again
		halted = *pend.Result
	default:
		halted = r.runApproved(ctx, tk, g, ac)
		pend.Result = &halted
		if err := writePending(r.o.home, rs.session, pend); err != nil {
			return tn.RunResult{}, fmt.Errorf("pending file: %v", err)
		}
	}

	results := append(append([]turnResult{}, pend.TurnResults...), halted)
	relay := make([]tn.RelayResult, len(results))
	for i, t := range results {
		relay[i] = tn.RelayResult{ID: t.ID, Output: t.Output, IsError: t.IsError}
	}
	rr, err := client.AskWithAnswer(ctx, tk, rs.session, req, tn.RelayAnswer(req.ID, relay))
	if err == nil {
		deletePending(r.o.home, rs.session) // a run that stops again writes its new request after this
	}
	return rr, err
}

// runApproved runs the call that was approved. ToolNexus does not run a tool when a stored
// conversation is resumed: the host supplies the output, so askx runs it, in the same toolkit,
// under the same deny list.
func (r *run) runApproved(ctx context.Context, tk *tn.Toolkit, g *gate, ac *askedCall) turnResult {
	ev := tn.BeforeToolEvent{Name: ac.tool, Args: ac.args, ID: ac.callID}
	if t, ok := tk.Get(ac.tool); ok {
		ev.Hints = t.Hints
	}
	if isDestructive(ev) {
		r.mu.Lock()
		r.destructive[ac.callID] = true
		r.mu.Unlock()
	}
	// the rules nobody may waive hold at the time the call runs, not only when it was asked about
	v, err := g.check(ctx, ev, true)
	if err == nil && v.action == actDeny {
		r.settle(ac, answerDeclined, bySession, "denied: "+v.reason)
		r.denyCall(ac.tool, v.reason, v.path, v.command)
		return turnResult{ID: ac.callID, Output: "denied: " + v.reason, IsError: true}
	}
	if err != nil {
		return turnResult{ID: ac.callID, Output: err.Error(), IsError: true}
	}
	r.settle(ac, answerApproved, bySession, "")
	out, xerr := tk.Execute(ctx, ac.tool, ac.args)
	if xerr != nil {
		out = tn.ToolResult{Output: xerr.Error(), IsError: true}
	}
	if tn.PendingOf(out) != nil { // a tool that asks for input of its own cannot be answered here
		out = tn.ToolResult{Output: "the tool asked for input, which askx cannot give", IsError: true}
	}
	g.after(ctx, tn.AfterToolEvent{Name: ac.tool, Args: ac.args, Result: out, ID: ac.callID})
	return turnResult{ID: ac.callID, Output: out.Output, IsError: out.IsError}
}

// Approve runs the call a stopped session is waiting on and carries the run on from there. The
// request ID must be the one the session is waiting for. The Result is the result of the run
// that was continued: it may stop again, with a new request.
func (c *Client) Approve(ctx context.Context, session, requestID string, opts ...Option) (*Result, error) {
	return c.answer(ctx, session, requestID, true, "", opts)
}

// Decline refuses the call a stopped session is waiting on. The model is told it was declined,
// with the reason when one is given, and the run carries on.
func (c *Client) Decline(ctx context.Context, session, requestID, reason string, opts ...Option) (*Result, error) {
	return c.answer(ctx, session, requestID, false, reason, opts)
}

func (c *Client) answer(ctx context.Context, session, requestID string, approve bool, reason string, opts []Option) (*Result, error) {
	o := c.base.clone()
	for _, f := range opts {
		f(&o)
	}
	o.session = session
	res := c.resumeCall(ctx, &o, &resumeState{session: session, requestID: requestID, approve: approve, reason: reason})
	return res, res.err()
}

// resumeCall is the one ask path with a stopped run to continue.
func (c *Client) resumeCall(ctx context.Context, o *callOpts, rs *resumeState) *Result {
	if ctx == nil {
		ctx = context.Background()
	}
	r := &run{cfg: c.cfg, o: o, start: time.Now(), changed: map[string]bool{}, resume: rs}
	r.resetApproval()
	r.res = &Result{Type: DoesText, Session: o.session, RunID: newID(), CallID: newID()}
	r.meter = newMeter(meterConfig{})
	if err := checkSessionName(rs.session); err != nil {
		r.fail(ExitUsage, "%v", err)
		return r.finish()
	}
	r.exec(ctx)
	return r.finish()
}

// sessionAnswerCmd is askx session approve|decline SESSION REQUEST_ID [REASON] (spec section 16.0).
func sessionAnswerCmd(verb string, args []string, o IO) int {
	fs := flag.NewFlagSet("session "+verb, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var asJSON bool
	fs.BoolVar(&asJSON, "json", false, "print the result object")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return fail(o, ExitUsage, "%v", err)
	}
	usage := "usage: askx session approve SESSION REQUEST_ID | askx session decline SESSION REQUEST_ID [REASON]"
	max := 2
	if verb == "decline" {
		max = 3
	}
	if len(pos) < 2 || len(pos) > max {
		return fail(o, ExitUsage, "%s", usage)
	}
	h := home(o.Env)
	cfg, err := loadConfig(h)
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	co := callOpts{home: h, env: o.Env, stderr: o.Stderr, viaSec: func(keys []secKey) (int, bool) { return throughSec(o, keys) }}
	c := &Client{base: co, cfg: cfg}
	var res *Result
	if verb == "approve" {
		res, _ = c.Approve(context.Background(), pos[0], pos[1])
	} else {
		reason := ""
		if len(pos) == 3 {
			reason = pos[2]
		}
		res, _ = c.Decline(context.Background(), pos[0], pos[1], reason)
	}
	if res.handedOver {
		return res.ExitCode
	}
	return render(o, res, asJSON)
}

// isPendingID says whether a name in the sessions directory is the pending file of a stopped run
// and not a conversation.
func isPendingID(id string) bool { return strings.HasSuffix(id, pendingSuffix) }
