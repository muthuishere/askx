package askx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// Layer 2, approval (docs/SPEC.md section 9). The tool that needs an approval throughout is
// an edit of a file outside the working directory: a fixed rule asks about it, nothing else
// does, and a run that edits twice would fail the second time, so it also shows a tool ran once.

// outside makes a file in a directory the working directory does not contain.
func (e *env) outside(name, content string) string {
	e.t.Helper()
	p := filepath.Join(e.t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return p
}

// runWith runs askx with the given process boundary: stdin, terminal and so on.
func (e *env) runWith(o IO, args ...string) ran {
	e.t.Helper()
	var so, se bytes.Buffer
	o.Stdout, o.Stderr = &so, &se
	o.Env = func(k string) string { return e.vars[k] }
	code := Main(args, o)
	return ran{so.String(), se.String(), code}
}

// answer runs askx session approve|decline --json and decodes the result of the run it continues.
func (e *env) answer(verb string, args ...string) (*Result, ran) {
	e.t.Helper()
	o := e.run("", append([]string{"session", verb, "--json"}, args...)...)
	var r Result
	if err := json.Unmarshal([]byte(strings.TrimSpace(o.stdout)), &r); err != nil {
		e.t.Fatalf("session %s: stdout is not a result object: %q (stderr %q)", verb, o.stdout, o.stderr)
	}
	if r.ExitCode != o.code {
		e.t.Fatalf("exit_code %d in the object, %d from the process", r.ExitCode, o.code)
	}
	return &r, o
}

func edit(path, from, to string) map[string]any {
	return map[string]any{"path": path, "oldString": from, "newString": to}
}

func (e *env) pendingJSON(session string) map[string]any {
	e.t.Helper()
	b, err := os.ReadFile(pendingPath(e.home, session))
	if err != nil {
		e.t.Fatalf("no pending file for session %s: %v", session, err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		e.t.Fatal(err)
	}
	return m
}

func (e *env) hasPending(session string) bool {
	_, err := os.Stat(pendingPath(e.home, session))
	return err == nil
}

func toolContent(rs []testkit.ToolResult, id string) (testkit.ToolResult, bool) {
	for _, r := range rs {
		if r.ID == id {
			return r, true
		}
	}
	return testkit.ToolResult{}, false
}

// the first run of a stopped session: a read, an edit that needs approval, another read
func stopped(t *testing.T, wire testkit.Wire, extra ...testkit.Turn) (*env, *testkit.LLM, string, *Result) {
	t.Helper()
	e := newEnv(t).set("approve: ask")
	e.writeFile("a.txt", "AAA-content")
	e.writeFile("b.txt", "BBB-content")
	out := e.outside("o.txt", "before")
	turns := append([]testkit.Turn{{Calls: []testkit.Call{
		{ID: "c1", Name: "read", Args: map[string]any{"path": "a.txt"}},
		{ID: "c2", Name: "edit", Args: edit(out, "before", "after")},
		{ID: "c3", Name: "read", Args: map[string]any{"path": "b.txt"}},
	}}}, extra...)
	llm := e.mock("m", wire, turns...)
	r, _ := e.ask("", "--session", "build", "change it")
	return e, llm, out, r
}

func TestS9_Approval_DenyExitsSix(t *testing.T) {
	e := newEnv(t) // approve: deny is the default
	out := e.outside("o.txt", "before")
	e.mock("m", testkit.OpenAI, call("edit", edit(out, "before", "after")), say("done"))
	r, _ := e.ask("", "change it")
	if r.ExitCode != ExitDenied || r.Status != StatusDenied {
		t.Fatalf("approve: deny must end the run with exit 6: %+v", r)
	}
	if e.readFileAt(out) != "before" {
		t.Fatal("the file was changed")
	}
}

func (e *env) readFileAt(p string) string {
	e.t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

// ask with nobody to answer and no session to stop in is deny: there is no way to ask later.
func TestS9_Approval_AskWithNoResolverAndNoSessionIsDeny(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	out := e.outside("o.txt", "before")
	e.mock("m", testkit.OpenAI, call("edit", edit(out, "before", "after")), say("done"))
	r, _ := e.ask("", "change it")
	if r.ExitCode != ExitDenied {
		t.Fatalf("ask with no resolver and no session must behave as deny: %+v", r)
	}
	if !strings.Contains(r.Error, "needs approval") || !strings.Contains(r.Error, "--session") {
		t.Fatalf("the error should say what to do: %q", r.Error)
	}
	if e.readFileAt(out) != "before" {
		t.Fatal("the file was changed")
	}
	if rec := e.lastAudit(); rec.Approve != "ask" {
		t.Fatalf("the record shows the mode that was set, not the one that applied: %q", rec.Approve)
	}
}

func TestS9_Approval_TerminalApprovesInline(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	out := e.outside("o.txt", "before")
	llm := e.mock("m", testkit.OpenAI, call("edit", edit(out, "before", "after")), say("done"))
	o := e.runWith(IO{Stdin: strings.NewReader("y\n"), Terminal: true}, "--json", "change it")
	if o.code != ExitOK {
		t.Fatalf("exit %d: %s %s", o.code, o.stdout, o.stderr)
	}
	if !strings.Contains(o.stderr, "approve? [y/N]") || !strings.Contains(o.stderr, "Approve the call to edit?") {
		t.Fatalf("the terminal was not asked: %q", o.stderr)
	}
	if e.readFileAt(out) != "after" {
		t.Fatal("the approved edit did not run")
	}
	if llm.Hits() != 2 {
		t.Fatalf("hits = %d, want 2: the run went on in the same process", llm.Hits())
	}
	rec := e.lastAudit()
	if len(rec.Approvals) != 1 || rec.Approvals[0].Answer != answerApproved || rec.Approvals[0].By != byTerminal {
		t.Fatalf("approvals = %+v", rec.Approvals)
	}
	if len(rec.ToolCalls) != 1 || rec.ToolCalls[0].Decision != actAsk || rec.ToolCalls[0].Reason != "approved" || !rec.ToolCalls[0].OK {
		t.Fatalf("tool calls = %+v", rec.ToolCalls)
	}
}

// Nobody approves at the terminal what they were not shown: it is not cut, not hidden without a word, and
// cannot write over itself.
func TestS9_Approval_TerminalShowsAllOfIt(t *testing.T) {
	ask := func(cmd, in string) (bool, string) {
		var out strings.Builder
		ok, _ := terminalApprover(strings.NewReader(in), &out)(PendingRequest{Prompt: "Approve?", Data: map[string]any{"tool": "bash", "arguments": map[string]any{"command": cmd}}})
		return ok, out.String()
	}
	long := "echo " + strings.Repeat("a ", 1000) + "; touch the-end"
	if ok, out := ask(long, "y\n"); !ok || !strings.Contains(out, long+"\n") {
		t.Errorf("%v: %d characters", ok, len(out))
	}
	if ok, out := ask("rm x \x1b[2K\r\u202els", "y\n"); !ok || !strings.Contains(out, `rm x \u{1B}[2K\u{D}\u{202E}ls`) {
		t.Errorf("%v %q", ok, out)
	}
	hidden := "API_KEY=x;rm${IFS}-rf${IFS}y"
	for in, want := range map[string]bool{"y\n": false, "y\ny\n": false, "show\ny\n": true, "y\nshow\nyes\n": true, "show\n\n": false, "show\n": false} {
		ok, out := ask(hidden, in)
		if ok != want || strings.Contains(out, hidden) != strings.Contains(in, "show") || !strings.Contains(out, "API_KEY=[redacted]\n") {
			t.Errorf("%q: %v %q", in, ok, out)
		}
	}
}

func TestS9_Approval_TerminalDeclineAffectsOnlyThatCall(t *testing.T) {
	for _, in := range []string{"n\n", "\n", ""} { // no, nothing, and end of input
		e := newEnv(t).set("approve: ask")
		e.writeFile("a.txt", "AAA-content")
		out := e.outside("o.txt", "before")
		llm := e.mock("m", testkit.Anthropic, testkit.Turn{Calls: []testkit.Call{
			{ID: "c1", Name: "read", Args: map[string]any{"path": "a.txt"}},
			{ID: "c2", Name: "edit", Args: edit(out, "before", "after")},
		}}, say("skipped it"))
		o := e.runWith(IO{Stdin: strings.NewReader(in), Terminal: true}, "--json", "change it")
		if o.code != ExitOK {
			t.Fatalf("stdin %q: exit %d: %s %s", in, o.code, o.stdout, o.stderr)
		}
		if e.readFileAt(out) != "before" {
			t.Fatalf("stdin %q: a declined edit ran", in)
		}
		rs := llm.Last().ToolResults()
		read, _ := toolContent(rs, "c1")
		edited, _ := toolContent(rs, "c2")
		if !strings.Contains(read.Content, "AAA-content") || read.IsError {
			t.Fatalf("the sibling's result must be its own: %+v", read)
		}
		if !edited.IsError || !strings.HasPrefix(edited.Content, "declined/expired: Approve the call to edit?") {
			t.Fatalf("the declined call must read declined/expired and the prompt: %+v", edited)
		}
		rec := e.lastAudit()
		if len(rec.Approvals) != 1 || rec.Approvals[0].Answer != answerDeclined || rec.Approvals[0].By != byTerminal {
			t.Fatalf("approvals = %+v", rec.Approvals)
		}
	}
}

// A piped prompt is never an answer: with stdin not a terminal nobody is asked.
func TestS9_Approval_StdinThatIsNotATerminalIsNotAsked(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	out := e.outside("o.txt", "before")
	e.mock("m", testkit.OpenAI, call("edit", edit(out, "before", "after")), say("done"))
	o := e.run("y\n", "--json", "change it")
	if o.code != ExitDenied {
		t.Fatalf("exit %d: %s", o.code, o.stdout)
	}
	if e.readFileAt(out) != "before" {
		t.Fatal("the file was changed")
	}
}

func approvalClient(t *testing.T, e *env) *Client {
	t.Helper()
	c, err := New(WithHome(e.home), WithEnv(func(k string) string { return e.vars[k] }))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestS9_Approval_CallbackApprovesInline(t *testing.T) {
	for _, wire := range testkit.Wires {
		t.Run(string(wire), func(t *testing.T) {
			e := newEnv(t).set("approve: ask")
			out := e.outside("o.txt", "before")
			llm := e.mock("m", wire, call("edit", edit(out, "before", "after")), say("done"))
			var seen []PendingRequest
			res, err := approvalClient(t, e).Ask(context.Background(), "change it", WithOnApproval(func(r PendingRequest) (bool, string) {
				seen = append(seen, r)
				return true, ""
			}))
			if err != nil || res.ExitCode != ExitOK || res.Answer != "done" {
				t.Fatalf("%+v, %v", res, err)
			}
			if len(seen) != 1 || seen[0].Kind != "approval" || seen[0].Data["tool"] != "edit" {
				t.Fatalf("the callback saw %+v", seen)
			}
			if e.readFileAt(out) != "after" || llm.Hits() != 2 {
				t.Fatalf("file %q, hits %d", e.readFileAt(out), llm.Hits())
			}
			if rec := e.lastAudit(); len(rec.Approvals) != 1 || rec.Approvals[0].By != byCallback || rec.Approvals[0].Answer != answerApproved {
				t.Fatalf("approvals = %+v", rec.Approvals)
			}
		})
	}
}

// The reason a person gives for a no is not passed to the model on the inline path.
func TestS9_Approval_CallbackDeclineGivesTheModelTheRequestPromptNotTheReason(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	out := e.outside("o.txt", "before")
	llm := e.mock("m", testkit.OpenAI, call("edit", edit(out, "before", "after")), say("ok"))
	res, err := approvalClient(t, e).Ask(context.Background(), "change it", WithOnApproval(func(PendingRequest) (bool, string) {
		return false, "because I said so"
	}))
	if err != nil || res.ExitCode != ExitOK {
		t.Fatalf("%+v, %v", res, err)
	}
	if e.readFileAt(out) != "before" {
		t.Fatal("a declined edit ran")
	}
	rs := llm.Last().ToolResults()
	if len(rs) != 1 || !strings.HasPrefix(rs[0].Content, "declined/expired: Approve the call to edit?") || strings.Contains(rs[0].Content, "because I said so") {
		t.Fatalf("the model saw %+v", rs)
	}
	rec := e.lastAudit()
	if len(rec.Approvals) != 1 || rec.Approvals[0].Answer != answerDeclined || rec.Approvals[0].By != byCallback {
		t.Fatalf("approvals = %+v", rec.Approvals)
	}
	if len(rec.ToolCalls) != 1 || rec.ToolCalls[0].Decision != actAsk || !strings.HasPrefix(rec.ToolCalls[0].Reason, "declined") || rec.ToolCalls[0].OK {
		t.Fatalf("tool calls = %+v", rec.ToolCalls)
	}
}

// A request that nobody answers within approve_ttl is expired, and the model sees a decline.
func TestS9_Approval_InlineRequestExpires(t *testing.T) {
	e := newEnv(t).set("approve: ask").set("approve_ttl: 150ms")
	out := e.outside("o.txt", "before")
	llm := e.mock("m", testkit.OpenAI, call("edit", edit(out, "before", "after")), say("gave up"))
	release := make(chan struct{})
	defer close(release)
	res, err := approvalClient(t, e).Ask(context.Background(), "change it", WithOnApproval(func(PendingRequest) (bool, string) {
		<-release
		return true, ""
	}))
	if err != nil || res.ExitCode != ExitOK {
		t.Fatalf("%+v, %v", res, err)
	}
	if e.readFileAt(out) != "before" {
		t.Fatal("an expired request ran the call")
	}
	if rs := llm.Last().ToolResults(); len(rs) != 1 || !strings.HasPrefix(rs[0].Content, "declined/expired:") {
		t.Fatalf("the model saw %+v", rs)
	}
	if rec := e.lastAudit(); len(rec.Approvals) != 1 || rec.Approvals[0].Answer != answerExpired {
		t.Fatalf("approvals = %+v", rec.Approvals)
	}
}

// Questions are put one at a time, in the order the model made the calls.
func TestS9_Approval_InlineQuestionsAreAskedOneAtATime(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	o1, o2 := e.outside("one.txt", "before"), e.outside("two.txt", "before")
	e.mock("m", testkit.OpenAI, testkit.Turn{Calls: []testkit.Call{
		{ID: "c1", Name: "edit", Args: edit(o1, "before", "after")},
		{ID: "c2", Name: "edit", Args: edit(o2, "before", "after")},
	}}, say("done"))
	var mu sync.Mutex
	active, most := 0, 0
	res, err := approvalClient(t, e).Ask(context.Background(), "change both", WithOnApproval(func(PendingRequest) (bool, string) {
		mu.Lock()
		active++
		most = max(most, active)
		mu.Unlock()
		time.Sleep(30 * time.Millisecond)
		mu.Lock()
		active--
		mu.Unlock()
		return true, ""
	}))
	if err != nil || res.ExitCode != ExitOK {
		t.Fatalf("%+v, %v", res, err)
	}
	if most != 1 {
		t.Fatalf("%d questions were open at once", most)
	}
	if e.readFileAt(o1) != "after" || e.readFileAt(o2) != "after" {
		t.Fatal("both edits should have run")
	}
}

func TestS9_Approval_StopExitsSevenAndPrintsTheRequest(t *testing.T) {
	for _, wire := range testkit.Wires {
		t.Run(string(wire), func(t *testing.T) {
			e, llm, out, r := stopped(t, wire, say("all done"))
			if r.ExitCode != ExitPending || r.Status != StatusPending || r.Error != "" {
				t.Fatalf("a stopped run is exit 7, status pending, with no error: %+v", r)
			}
			if r.Session != "build" || r.Pending == nil || r.Pending.Kind != "approval" || r.Pending.ID == "" {
				t.Fatalf("pending = %+v", r.Pending)
			}
			if r.Pending.Data["tool"] != "edit" || r.Pending.Prompt != "Approve the call to edit? (outside working directory: "+out+")" {
				t.Fatalf("pending = %+v", r.Pending)
			}
			if e.readFileAt(out) != "before" {
				t.Fatal("the tool ran before it was approved")
			}
			if llm.Hits() != 1 {
				t.Fatalf("hits = %d: the run must stop at the request", llm.Hits())
			}
			pf := e.pendingJSON("build")
			if pf["call_id"] != "c2" || pf["run_id"] != r.RunID {
				t.Fatalf("pending file = %v", pf)
			}
			if runtime.GOOS != "windows" {
				fi, err := os.Stat(pendingPath(e.home, "build"))
				if err != nil || fi.Mode().Perm() != 0o600 {
					t.Fatalf("the pending file must be readable by its owner only: %v %v", fi, err)
				}
			}
			rec := e.lastAudit()
			if rec.Status != StatusPending || rec.Exit != ExitPending || len(rec.ToolCalls) < 1 {
				t.Fatalf("record = %+v", rec)
			}
			last := rec.ToolCalls[len(rec.ToolCalls)-1]
			if last.Name != "edit" || last.Decision != actAsk || last.Reason != "waiting for approval" || last.OK {
				t.Fatalf("the halted call is recorded as waiting: %+v", last)
			}
		})
	}
}

// What a run prints and streams of a request is redacted, whatever the call holds; the file
// the run continues from is not.
func TestS9_Approval_TheRequestThatLeavesTheProcessIsRedacted(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	out := e.outside("o.txt", "x")
	secret := "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	e.mock("m", testkit.OpenAI, call("write", map[string]any{"path": out, "content": "token " + secret}), say("done"))
	o := e.run("", "--json", "--session", "s", "write it")
	if o.code != ExitPending {
		t.Fatalf("exit %d: %s", o.code, o.stdout)
	}
	if strings.Contains(o.stdout, secret) || !strings.Contains(o.stdout, "[redacted]") {
		t.Fatalf("the printed request must be redacted: %s", o.stdout)
	}
	b, _ := os.ReadFile(pendingPath(e.home, "s"))
	if !strings.Contains(string(b), secret) {
		t.Fatal("the pending file keeps the real arguments, which the approved call runs with")
	}
	if rec := e.lastAudit(); strings.Contains(auditText(t, e), secret) || rec.Exit != ExitPending {
		t.Fatalf("the audit log must not hold the secret")
	}
}

func auditText(t *testing.T, e *env) string {
	t.Helper()
	var all strings.Builder
	filepath.Walk(auditDir(e.home), func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			b, _ := os.ReadFile(p)
			all.Write(b)
		}
		return nil
	})
	return all.String()
}

func TestS9_Approval_SessionApproveRunsTheToolOnceAndKeepsTheSiblings(t *testing.T) {
	for _, wire := range testkit.Wires {
		t.Run(string(wire), func(t *testing.T) {
			e, llm, out, r := stopped(t, wire, say("all done"))
			res, o := e.answer("approve", "build", r.Pending.ID)
			if o.code != ExitOK || res.Answer != "all done" || res.Status != StatusOK {
				t.Fatalf("approve: %+v (%s)", res, o.stderr)
			}
			if e.readFileAt(out) != "after" {
				t.Fatalf("the approved edit did not run: %q", e.readFileAt(out))
			}
			if llm.Hits() != 2 {
				t.Fatalf("hits = %d", llm.Hits())
			}
			rs := llm.Last().ToolResults()
			if len(rs) != 3 {
				t.Fatalf("the model must see all three results of its turn: %+v", rs)
			}
			a, _ := toolContent(rs, "c1")
			ed, _ := toolContent(rs, "c2")
			b, _ := toolContent(rs, "c3")
			if !strings.Contains(a.Content, "AAA-content") || a.IsError || !strings.Contains(b.Content, "BBB-content") || b.IsError {
				t.Fatalf("the siblings' results must be their own: %+v %+v", a, b)
			}
			if ed.IsError || strings.Contains(ed.Content, "not found") {
				t.Fatalf("the approved call ran once and succeeded: %+v", ed)
			}
			if e.hasPending("build") {
				t.Fatal("the pending file must be gone once the run has carried on")
			}
			if res.RunID != r.RunID {
				t.Fatalf("a continued run is the same run: %s then %s", r.RunID, res.RunID)
			}
			rec := e.lastAudit()
			if rec.RunID != r.RunID || len(rec.Approvals) != 1 || rec.Approvals[0].ID != r.Pending.ID || rec.Approvals[0].Answer != answerApproved || rec.Approvals[0].By != bySession {
				t.Fatalf("record = %+v", rec)
			}
			var ran int
			for _, tc := range rec.ToolCalls {
				if tc.Name == "edit" {
					ran++
					if tc.Decision != actAsk || tc.Reason != "approved" || !tc.OK {
						t.Fatalf("edit = %+v", tc)
					}
				}
			}
			if ran != 1 {
				t.Fatalf("the continued run records the edit once, saw %d", ran)
			}
			// the session carries on: the conversation was saved with the answer
			r2 := e.run("", "--session", "build", "thanks")
			if r2.code == ExitPending {
				t.Fatalf("the session is no longer waiting: %+v", r2)
			}
		})
	}
}

func TestS9_Approval_SessionDeclineAffectsOnlyTheDeclinedCall(t *testing.T) {
	for _, wire := range testkit.Wires {
		t.Run(string(wire), func(t *testing.T) {
			e, llm, out, r := stopped(t, wire, say("skipped"))
			res, o := e.answer("decline", "build", r.Pending.ID, "not on a Friday")
			if o.code != ExitOK || res.Answer != "skipped" {
				t.Fatalf("decline: %+v (%s)", res, o.stderr)
			}
			if e.readFileAt(out) != "before" {
				t.Fatal("a declined edit ran")
			}
			rs := llm.Last().ToolResults()
			a, _ := toolContent(rs, "c1")
			ed, _ := toolContent(rs, "c2")
			b, _ := toolContent(rs, "c3")
			if !strings.Contains(a.Content, "AAA-content") || a.IsError || !strings.Contains(b.Content, "BBB-content") || b.IsError {
				t.Fatalf("a decline must not mark the siblings declined: %+v %+v", a, b)
			}
			if !strings.Contains(ed.Content, "declined: not on a Friday") || (wire == testkit.Anthropic && !ed.IsError) {
				t.Fatalf("the declined call reads declined with the reason: %+v", ed)
			}
			if e.hasPending("build") {
				t.Fatal("the pending file must be gone")
			}
			rec := e.lastAudit()
			if len(rec.Approvals) != 1 || rec.Approvals[0].Answer != answerDeclined || rec.Approvals[0].By != bySession {
				t.Fatalf("approvals = %+v", rec.Approvals)
			}
		})
	}
}

func TestS9_Approval_DeclineWithNoReasonReadsDeclinedExpiredAndThePrompt(t *testing.T) {
	e, llm, _, r := stopped(t, testkit.OpenAI, say("ok"))
	if res, o := e.answer("decline", "build", r.Pending.ID); o.code != ExitOK {
		t.Fatalf("%+v %s", res, o.stderr)
	}
	ed, _ := toolContent(llm.Last().ToolResults(), "c2")
	if !strings.HasPrefix(ed.Content, "declined/expired: Approve the call to edit?") {
		t.Fatalf("the declined call reads %q", ed.Content)
	}
}

func TestS9_Approval_ExpiredRequestCannotBeApprovedButCanBeDeclined(t *testing.T) {
	e, llm, out, r := stopped(t, testkit.OpenAI, say("ok"))
	// age the request past its lifetime
	pf := e.pendingJSON("build")
	pf["expires_at"] = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	b, _ := json.Marshal(pf)
	if err := os.WriteFile(pendingPath(e.home, "build"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	res, o := e.answer("approve", "build", r.Pending.ID)
	if o.code != ExitDenied || !strings.Contains(res.Error, "expired") {
		t.Fatalf("an expired request must be refused with exit 6: %+v", res)
	}
	if e.readFileAt(out) != "before" || llm.Hits() != 1 || !e.hasPending("build") {
		t.Fatal("a refused approval must change nothing")
	}
	// a new prompt in the session says the same, and how to clear it
	o2 := e.run("", "--session", "build", "--json", "again")
	if o2.code != ExitPending || !strings.Contains(o2.stdout, "expired") {
		t.Fatalf("exit %d: %s", o2.code, o2.stdout)
	}
	if res, o := e.answer("decline", "build", r.Pending.ID); o.code != ExitOK {
		t.Fatalf("an expired request can still be declined: %+v %s", res, o.stderr)
	}
}

func TestS9_Approval_MismatchedAndMissingRequestsAreRefused(t *testing.T) {
	e, llm, out, r := stopped(t, testkit.OpenAI, say("ok"))
	res, o := e.answer("approve", "build", "not-"+r.Pending.ID)
	if o.code != ExitUsage || !strings.Contains(res.Error, r.Pending.ID) {
		t.Fatalf("a request ID that is not the stored one is exit 2: %+v", res)
	}
	if e.readFileAt(out) != "before" || llm.Hits() != 1 || !e.hasPending("build") {
		t.Fatal("a refused approval must change nothing")
	}
	if res, o := e.answer("decline", "build", "other"); o.code != ExitUsage {
		t.Fatalf("a mismatched decline is exit 2 too: %+v", res)
	}
	if res, o := e.answer("approve", "never-asked", "x"); o.code != ExitUsage || !strings.Contains(res.Error, "not waiting") {
		t.Fatalf("a session that is waiting for nothing is exit 2: %+v", res)
	}
}

func TestS9_Approval_AnApprovalCannotBeGivenFromInsideARun(t *testing.T) {
	e, llm, out, r := stopped(t, testkit.OpenAI, say("ok"))
	e.vars["ASKX_RUN_ID"] = "someotherrun"
	res, o := e.answer("approve", "build", r.Pending.ID)
	if o.code != ExitDenied || !strings.Contains(res.Error, "for a person") {
		t.Fatalf("an approval from inside a run is refused with exit 6: %+v", res)
	}
	if e.readFileAt(out) != "before" || llm.Hits() != 1 || !e.hasPending("build") {
		t.Fatal("a refused approval must change nothing")
	}
	// a decline is the safe answer, and any run may give it
	if res, o := e.answer("decline", "build", r.Pending.ID, "no"); o.code != ExitOK {
		t.Fatalf("a decline from inside a run is allowed: %+v %s", res, o.stderr)
	}
}

// A run that fails after the call was approved is continued again without running the call twice.
func TestS9_Approval_ARetriedApprovalDoesNotRunTheCallTwice(t *testing.T) {
	e, llm, out, r := stopped(t, testkit.OpenAI,
		testkit.Turn{Status: 400, Error: "the model said no"}, say("third time lucky"))
	res, o := e.answer("approve", "build", r.Pending.ID)
	if o.code != ExitError {
		t.Fatalf("the continued run should have failed: %+v", res)
	}
	if e.readFileAt(out) != "after" {
		t.Fatal("the approved edit should have run before the model failed")
	}
	if !e.hasPending("build") {
		t.Fatal("a continuation that failed keeps the request so that it can be tried again")
	}
	if pf := e.pendingJSON("build"); pf["result"] == nil {
		t.Fatalf("the result of the call that ran is kept: %v", pf)
	}
	res, o = e.answer("approve", "build", r.Pending.ID)
	if o.code != ExitOK || res.Answer != "third time lucky" {
		t.Fatalf("the retry: %+v %s", res, o.stderr)
	}
	reqs := llm.Requests()
	first, _ := toolContent(reqs[1].ToolResults(), "c2")
	again, _ := toolContent(reqs[2].ToolResults(), "c2")
	if first.Content == "" || first.Content != again.Content {
		t.Fatalf("the retry must hand over the result of the one run: %q then %q", first.Content, again.Content)
	}
	for _, rec := range e.auditRecords()[2:] { // the records of the two approvals
		_ = rec
	}
	recs := e.auditRecords()
	if retry := recs[len(recs)-1]; len(retry.ToolCalls) != 0 {
		t.Fatalf("the retry ran no tool: %+v", retry.ToolCalls)
	}
	if e.hasPending("build") {
		t.Fatal("the pending file is gone after the run went through")
	}
}

// Two calls that need approval in one turn halt one at a time: the first stops the run, the second
// is told it did not run and is asked about when the model repeats it, with a request of its own.
func TestS9_Approval_TwoApprovalsInOneTurnAreAskedOneAtATime(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	o1, o2 := e.outside("one.txt", "before"), e.outside("two.txt", "before")
	llm := e.mock("m", testkit.Anthropic,
		testkit.Turn{Calls: []testkit.Call{
			{ID: "c1", Name: "edit", Args: edit(o1, "before", "after")},
			{ID: "c2", Name: "edit", Args: edit(o2, "before", "after")},
		}},
		testkit.Turn{Calls: []testkit.Call{{ID: "c3", Name: "edit", Args: edit(o2, "before", "after")}}},
		say("both done"))
	r1, _ := e.ask("", "--session", "s", "change both")
	if r1.ExitCode != ExitPending || r1.Pending.Data["tool"] != "edit" {
		t.Fatalf("%+v", r1)
	}
	res, o := e.answer("approve", "s", r1.Pending.ID)
	if o.code != ExitPending || res.Pending == nil || res.Pending.ID == r1.Pending.ID {
		t.Fatalf("the repeated call halts as a request of its own: %+v", res)
	}
	rs := llm.Requests()[1].ToolResults()
	c1, _ := toolContent(rs, "c1")
	c2, _ := toolContent(rs, "c2")
	if c1.IsError || !c2.IsError || c2.Content != notRunText {
		t.Fatalf("the call that did not run says so: %+v %+v", c1, c2)
	}
	if e.readFileAt(o1) != "after" || e.readFileAt(o2) != "before" {
		t.Fatal("one approval is for one call")
	}
	// the first approval cannot be reused for the repeat
	if res2, o2 := e.answer("approve", "s", r1.Pending.ID); o2.code != ExitUsage {
		t.Fatalf("a stale request ID must be refused: %+v", res2)
	}
	final, o3 := e.answer("approve", "s", res.Pending.ID)
	if o3.code != ExitOK || final.Answer != "both done" || e.readFileAt(o2) != "after" {
		t.Fatalf("%+v %s", final, o3.stderr)
	}
}

// A session that is waiting takes no new prompt: it answers with the request it is waiting for.
func TestS9_Approval_AWaitingSessionTakesNoNewPrompt(t *testing.T) {
	e, llm, _, r := stopped(t, testkit.OpenAI, say("ok"))
	r2, o := e.ask("", "--session", "build", "something else")
	if o.code != ExitPending || r2.Pending == nil || r2.Pending.ID != r.Pending.ID {
		t.Fatalf("%+v", r2)
	}
	if llm.Hits() != 1 {
		t.Fatal("a waiting session must not call the model")
	}
}

func TestS9_Approval_PendingFilesAreNotSessions(t *testing.T) {
	e, _, _, r := stopped(t, testkit.OpenAI, say("ok"))
	m, o := e.cmd("session", "list")
	if o.code != 0 {
		t.Fatalf("%v", m)
	}
	var ids []string
	for _, s := range m["sessions"].([]any) {
		ids = append(ids, s.(map[string]any)["id"].(string))
	}
	if len(ids) != 1 || ids[0] != "build" {
		t.Fatalf("session list shows %v: a pending file is not a conversation", ids)
	}
	// a name that would collide with one is refused
	if o := e.run("", "--session", "build.pending", "hi"); o.code != ExitUsage || !strings.Contains(o.stderr, ".pending") {
		t.Fatalf("exit %d: %s", o.code, o.stderr)
	}
	if o := e.run("", "session", "show", "build.pending"); o.code != ExitUsage {
		t.Fatalf("exit %d: %s", o.code, o.stdout)
	}
	// deleting the session takes the request that was waiting in it
	if m, o := e.cmd("session", "delete", "build"); o.code != 0 || m["status"] != "ok" {
		t.Fatalf("%v", m)
	}
	if e.hasPending("build") {
		t.Fatalf("the pending file of request %s should go with its session", r.Pending.ID)
	}
}

func TestS9_Approval_StreamEmitsThePendingEventBeforeItIsAnswered(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	out := e.outside("o.txt", "before")
	e.mock("m", testkit.OpenAI, call("write", map[string]any{"path": out, "content": "ghp_abcdefghijklmnopqrstuvwxyz0123456789"}), say("done"))
	o := e.run("", "--stream", "--session", "s", "write it")
	if o.code != ExitPending {
		t.Fatalf("exit %d: %s %s", o.code, o.stdout, o.stderr)
	}
	evs := events(t, o.stdout)
	var kinds []string
	for _, ev := range evs {
		kinds = append(kinds, ev["type"].(string))
	}
	pi, di := indexOf(kinds, "pending"), indexOf(kinds, "done")
	if pi < 0 || di < 0 || pi > di {
		t.Fatalf("events = %v: a pending event comes before the done event", kinds)
	}
	req, _ := evs[pi]["request"].(map[string]any)
	line, _ := json.Marshal(evs[pi])
	if req["kind"] != "approval" || req["id"] == "" || strings.Contains(string(line), "ghp_abcdefghijklmnopqrstuvwxyz0123456789") {
		t.Fatalf("the pending event carries the redacted request: %v", evs[pi])
	}
	done, _ := evs[di]["result"].(map[string]any)
	if done["status"] != "pending" || int(done["exit_code"].(float64)) != ExitPending {
		t.Fatalf("done = %v", done)
	}
}

func TestS9_Approval_StreamWithACallbackEmitsPendingThenCarriesOn(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	out := e.outside("o.txt", "before")
	e.mock("m", testkit.OpenAI, call("edit", edit(out, "before", "after")), say("done"))
	// the stream and the callback run in different goroutines, so what they share needs a lock
	var mu sync.Mutex
	var order []string
	res, err := approvalClient(t, e).Ask(context.Background(), "change it",
		WithOnEvent(func(ev StreamEvent) { mu.Lock(); order = append(order, ev.Type); mu.Unlock() }),
		WithOnApproval(func(PendingRequest) (bool, string) {
			mu.Lock()
			order = append(order, "asked")
			mu.Unlock()
			return true, ""
		}))
	if err != nil || res.ExitCode != ExitOK {
		t.Fatalf("%+v, %v", res, err)
	}
	mu.Lock()
	defer mu.Unlock()
	pi, ai := indexOf(order, "pending"), indexOf(order, "asked")
	if pi < 0 || ai < 0 || pi > ai {
		t.Fatalf("order = %v: the pending event is sent before the callback is asked", order)
	}
}

func indexOf(s []string, v string) int {
	for i, x := range s {
		if x == v {
			return i
		}
	}
	return -1
}

// The deny list is refused in every mode: ask does not put it to anyone, and does not lift it.
func TestS9_Approval_TheDenyListIsNeverAsked(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	// harmless if the rule were ever skipped: sudo -n true changes nothing
	llm := e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "sudo -n true"}), say("done"))
	asked := 0
	res, _ := approvalClient(t, e).Ask(context.Background(), "go", WithOnApproval(func(PendingRequest) (bool, string) { asked++; return true, "" }))
	if res.ExitCode != ExitDenied || asked != 0 {
		t.Fatalf("the deny list ends the run and asks nobody: exit %d, asked %d", res.ExitCode, asked)
	}
	if llm.Hits() != 1 {
		t.Fatalf("the run stops at the denial: %d hits", llm.Hits())
	}
}

// Under ask the file tools are not confined by ToolNexus, so askx holds all of them to the working
// directory itself: it asks about a read outside as it asks about a write, and about nothing inside.
func TestS9_Approval_AskPutsEveryFileCallOutsideTheWorkdirToTheResolver(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	e.writeFile("in.txt", "inside")
	out := e.outside("o.txt", "outside")
	e.mock("m", testkit.OpenAI,
		testkit.Turn{Calls: []testkit.Call{
			{ID: "c1", Name: "read", Args: map[string]any{"path": "in.txt"}},
			{ID: "c2", Name: "read", Args: map[string]any{"path": out}},
			{ID: "c3", Name: "write", Args: map[string]any{"path": "new.txt", "content": "x"}},
			{ID: "c4", Name: "bash", Args: map[string]any{"command": "pwd", "workdir": filepath.Dir(out)}},
			{ID: "c5", Name: "glob", Args: map[string]any{"pattern": "*.txt", "path": filepath.Dir(out)}},
		}}, say("done"))
	var tools []string
	res, err := approvalClient(t, e).Ask(context.Background(), "look around", WithOnApproval(func(r PendingRequest) (bool, string) {
		tools = append(tools, r.Data["tool"].(string))
		return true, ""
	}))
	if err != nil || res.ExitCode != ExitOK {
		t.Fatalf("%+v, %v", res, err)
	}
	if strings.Join(tools, ",") != "read,bash,glob" {
		t.Fatalf("asked about %v, want read (outside), bash (workdir outside) and glob (outside)", tools)
	}
	rec := e.lastAudit()
	decisions := map[string]string{}
	for _, tc := range rec.ToolCalls {
		decisions[tc.Name+" "+firstNonEmpty(tc.Path, tc.Command)] = tc.Decision
	}
	if len(rec.ToolCalls) != 5 || decisions["read in.txt"] != actAllow || decisions["write new.txt"] != actAllow ||
		decisions["read "+out] != actAsk || decisions["bash pwd"] != actAsk || decisions["glob "+filepath.Dir(out)] != actAsk {
		t.Fatalf("what is inside the workdir is allowed without a question, the rest is asked: %+v", rec.ToolCalls)
	}
}

// ACP sessions are started in bypass and answer their own permission requests; the record says so.
func TestS9_Approval_ACPRunsInBypassAndTheRecordSaysSo(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	e.acpProfile("agent", testkit.ACPScript{Turns: []testkit.ACPReply{{
		Permission: &testkit.ACPPermission{}, Chunks: []string{reply("it is done")},
	}}})
	r, o := e.ask("", "-p", "agent", "do it")
	if o.code != ExitOK || r.Answer != "it is done" {
		t.Fatalf("an ACP profile still runs under ask: %+v %s", r, o.stderr)
	}
	if rec := e.lastAudit(); rec.Approve != "bypass (acp)" {
		t.Fatalf("the record must say the ACP run was in bypass: %q", rec.Approve)
	}
	// and under deny it still runs
	e2 := newEnv(t)
	e2.acpProfile("agent", testkit.ACPScript{Turns: []testkit.ACPReply{{Chunks: []string{reply("ok")}}}})
	if r, _ := e2.ask("", "-p", "agent", "do it"); r.ExitCode != ExitOK {
		t.Fatalf("%+v", r)
	}
	if rec := e2.lastAudit(); rec.Approve != "bypass (acp)" {
		t.Fatalf("approve = %q", rec.Approve)
	}
	// other runs show the mode that applied
	e3 := newEnv(t).set("approve: ask")
	e3.mock("m", testkit.OpenAI, say("hi"))
	e3.ask("", "hello")
	if rec := e3.lastAudit(); rec.Approve != "ask" {
		t.Fatalf("approve = %q", rec.Approve)
	}
}

// A freehand run cannot stop for approval, so under ask, with nobody to answer inline, a call that
// needs one is denied, and the refusal says so; no pending file is left.
func TestS9_Approval_FreehandCannotStopSoAskIsDeny(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	out := e.outside("o.txt", "before")
	e.mock("m", testkit.OpenAI, call("edit", edit(out, "before", "after")), say("done"))
	r, _ := e.ask("", "--tools", ToolsFreehand, "--session", "s", "change it")
	if r.ExitCode == ExitConfig {
		t.Skipf("this machine cannot host the freehand harness: %s", r.Error)
	}
	if r.ExitCode != ExitDenied || !strings.Contains(r.Error, "needs approval") {
		t.Fatalf("a run that cannot stop is denied, and says why: %+v", r)
	}
	if e.hasPending("s") || e.readFileAt(out) != "before" {
		t.Fatal("nothing is left waiting and nothing was changed")
	}
}

// A call a script makes inside code mode has no turn to stop on, and the script cannot wait for
// a person: it is never asked, even where a resolver is listening.
func TestS9_Approval_ACallInsideCodeModeIsNeverAsked(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	out := e.outside("o.txt", "before")
	script, _ := json.Marshal(out)
	e.mock("m", testkit.OpenAI,
		call("REPL", map[string]any{"code": `await ops.write({path: ` + string(script) + `, content: "after"})`}), say("done"))
	asked := 0
	res, _ := approvalClient(t, e).Ask(context.Background(), "change it", WithTools(ToolsCode), WithSession("s"),
		WithOnApproval(func(PendingRequest) (bool, string) { asked++; return true, "" }))
	if res.ExitCode == ExitConfig || (res.ExitCode == ExitError && strings.Contains(res.Error, "runtime")) {
		t.Skipf("this machine cannot host the code harness: %s", res.Error)
	}
	if res.ExitCode != ExitDenied || asked != 0 {
		t.Fatalf("an inner call is denied and asks nobody: exit %d, asked %d, %+v", res.ExitCode, asked, res)
	}
	if e.hasPending("s") || e.readFileAt(out) != "before" {
		t.Fatal("nothing is left waiting and nothing was changed")
	}
}

// The pending file holds what a continued run needs and nothing the model said in the clear
// beyond the request.
func TestS9_Approval_ThePendingFileHoldsTheRunThatStopped(t *testing.T) {
	e, _, _, r := stopped(t, testkit.OpenAI, say("ok"))
	pf := e.pendingJSON("build")
	for _, k := range []string{"request", "call_id", "expires_at", "run_id", "profile", "agent", "parent_id", "depth", "approve", "model", "workdir", "turn_results"} {
		if _, ok := pf[k]; !ok {
			t.Fatalf("pending file lacks %q: %v", k, pf)
		}
	}
	if pf["approve"] != "ask" || pf["profile"] != "m" || pf["workdir"] != e.work && pf["workdir"] != realPath(e.work) {
		t.Fatalf("pending file = %v", pf)
	}
	exp, err := time.Parse(time.RFC3339, pf["expires_at"].(string))
	if err != nil || time.Until(exp) < 50*time.Minute || time.Until(exp) > 70*time.Minute {
		t.Fatalf("a request lives for approve_ttl, 1h by default: %v %v", pf["expires_at"], err)
	}
	tr, _ := pf["turn_results"].([]any)
	if len(tr) != 2 {
		t.Fatalf("the results of the other two calls of the turn are kept: %v", tr)
	}
	_ = r
}

// The continued run is the run that stopped: its schema checks the final answer, its output goes to
// the file it named, and its system prompt is the one it had.
func TestS9_Approval_TheContinuedRunKeepsItsSchemaSystemAndOutput(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	out := e.outside("o.txt", "before")
	dest := filepath.Join(e.work, "answer.json")
	llm := e.mock("m", testkit.OpenAI, call("edit", edit(out, "before", "after")), say("not json"), say(`{"ok":true}`))
	schema := `{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}}}`
	r, _ := e.ask("", "--session", "s", "--schema", schema, "--system", "be terse", "-o", dest, "change it")
	if r.ExitCode != ExitPending || r.Pending == nil {
		t.Fatalf("%+v", r)
	}
	first := llm.Last().System()
	got, o := e.answer("approve", "s", r.Pending.ID)
	if d, _ := got.Data.(map[string]any); got.ExitCode != ExitOK || d["ok"] != true {
		t.Fatalf("the schema holds the answer of the continued run, repairs included: %+v %s", got, o.stderr)
	}
	if b := e.readFileAt(dest); strings.TrimSpace(b) != `{"ok":true}` {
		t.Fatalf("the answer goes where -o said: %q", b)
	}
	if got.RunID != r.RunID {
		t.Fatalf("the same run: %s then %s", r.RunID, got.RunID)
	}
	if !strings.Contains(first, "be terse") || llm.Requests()[1].System() != first {
		t.Fatalf("the system prompt of the run that stopped is the one it continues with:\n%q\n%q", first, llm.Requests()[1].System())
	}
}

// runBinary runs the real askx as a process of its own, the way a second terminal would.
func (e *env) runBinary(t *testing.T, args ...string) ran {
	t.Helper()
	cmd := exec.Command(askxBinary(t), args...)
	cmd.Dir = e.work
	cmd.Env = append(os.Environ(), "ASKX_HOME="+e.home, "HOME="+e.home)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	code := 0
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatal(err)
		}
		code = ee.ExitCode()
	}
	return ran{so.String(), se.String(), code}
}

// A run stopped in one process is continued by another: the request, the transcript and the
// results of the turn all come from the files.
func TestS9_Approval_AStoppedRunIsContinuedByAnotherProcess(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	e.writeFile("a.txt", "AAA-content")
	out := e.outside("o.txt", "before")
	llm := e.mock("m", testkit.OpenAI,
		testkit.Turn{Calls: []testkit.Call{
			{ID: "c1", Name: "read", Args: map[string]any{"path": "a.txt"}},
			{ID: "c2", Name: "edit", Args: edit(out, "before", "after")},
		}}, say("finished"))

	first := e.runBinary(t, "--session", "xp", "change it")
	if first.code != ExitPending {
		t.Fatalf("exit %d: %s %s", first.code, first.stdout, first.stderr)
	}
	var stopped Result
	if err := json.Unmarshal([]byte(strings.TrimSpace(first.stdout)), &stopped); err != nil || stopped.Pending == nil {
		t.Fatalf("a stopped call prints its object even without --json: %q (%v)", first.stdout, err)
	}
	if !strings.Contains(first.stderr, "askx session approve xp "+stopped.Pending.ID) {
		t.Fatalf("stderr should say how to answer: %q", first.stderr)
	}
	if e.readFileAt(out) != "before" {
		t.Fatal("the call ran before it was approved")
	}

	second := e.runBinary(t, "session", "approve", "xp", stopped.Pending.ID)
	if second.code != ExitOK || strings.TrimSpace(second.stdout) != "finished" {
		t.Fatalf("exit %d: %q %q", second.code, second.stdout, second.stderr)
	}
	if e.readFileAt(out) != "after" || llm.Hits() != 2 {
		t.Fatalf("file %q, hits %d", e.readFileAt(out), llm.Hits())
	}
	rs := llm.Last().ToolResults()
	if a, _ := toolContent(rs, "c1"); !strings.Contains(a.Content, "AAA-content") {
		t.Fatalf("the sibling's result must survive the process boundary: %+v", rs)
	}
}

// A request that was not printed whole is not approved by its ID alone: what was hidden or cut would run
// unseen.
func TestS9_Approval_SessionApproveNeedsAllOfItSeen(t *testing.T) {
	for name, cmd := range map[string]string{
		"hidden":              "touch pwned; API_KEY=x;touch${IFS}more",
		"cut":                 "touch pwned; echo " + strings.Repeat("a ", 600) + "; touch more",
		"hidden and reversed": "touch pwned; echo \u202e\u200b; API_KEY=x;touch${IFS}more",
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t).set("approve: ask")
			e.globalAgent("ops", "---\ndoes: text\ndescription: d\ntools: standard\napprove: every\n---\nx\n")
			e.useDefault("text", "m")
			llm := e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": cmd}), say("done"))
			o := e.run("", "--session", "s", "@ops", "go")
			var r Result
			if json.Unmarshal([]byte(o.stdout), &r); o.code != ExitPending || r.Pending == nil || !r.Pending.Partial {
				t.Fatalf("%d %s %s", o.code, o.stdout, o.stderr)
			}
			id := r.Pending.ID
			if !strings.Contains(o.stderr, "askx session approve s "+id+" --show") {
				t.Errorf("stderr = %q", o.stderr)
			}
			for _, extra := range [][]string{nil, {"--seen", ""}, {"--seen", "x"}} {
				res, _ := e.answer("approve", append([]string{"s", id}, extra...)...)
				if res.ExitCode != ExitDenied || !strings.Contains(res.Error, "askx session approve s "+id+" --show") {
					t.Fatalf("%v: %+v", extra, res)
				}
			}
			if _, _, err := approvalClient(t, e).Show("s", "nope"); !errors.Is(err, ErrUsage) {
				t.Errorf("another request was shown: %v", err)
			}
			if _, err := approvalClient(t, e).Approve(context.Background(), "s", id); !errors.Is(err, ErrDenied) {
				t.Errorf("the library approved it: %v", err)
			}
			e.vars[envRunID] = "0123456789abcdef"
			if o := e.run("", "session", "approve", "s", id, "--show"); o.code != ExitDenied || strings.Contains(o.stdout+o.stderr, "more") {
				t.Errorf("a run was shown the request: %d %s", o.code, o.stdout)
			}
			delete(e.vars, envRunID)
			all := e.run("", "session", "approve", "s", id, "--show")
			if all.code != ExitOK || !strings.Contains(all.stdout, "command: "+line(cmd)+"\n") {
				t.Fatalf("%d %s %s", all.code, all.stdout, all.stderr)
			}
			if _, err := os.Stat("pwned"); err == nil || !e.hasPending("s") || llm.Hits() != 1 {
				t.Fatal("something ran, or the request is gone")
			}
			var j struct {
				Seen    string
				Request PendingRequest
			}
			json.Unmarshal([]byte(e.run("", "session", "approve", "--show", "--json", "s", id).stdout), &j)
			if got := j.Request.Data["arguments"].(map[string]any)["command"]; got != cmd || !strings.Contains(all.stdout, "askx session approve s "+id+" --seen "+j.Seen+"\n") {
				t.Fatalf("%q %q", got, all.stdout)
			}
			if res, _ := e.answer("approve", "s", id, "--seen", j.Seen); res.ExitCode != ExitOK || res.Answer != "done" {
				t.Fatalf("%+v", res)
			}
			if _, err := os.Stat("more"); err != nil {
				t.Error("the approved command did not run whole")
			}
		})
	}
}

// What is printed of a request shows a character that would hide or turn the text, and is the same JSON.
func TestS9_Approval_ThePrintedRequestWritesOutWhatIsNotSeen(t *testing.T) {
	e, _, _, _ := stopped(t, testkit.OpenAI, say("ok"))
	pf, _ := readPending(e.home, "build")
	cmd := "ls \u202egnp.\u200b\u3164\U000E0041x \u00e9 \u0ba4"
	pf.Request.Data = map[string]any{"tool": "bash", "arguments": map[string]any{"command": cmd}}
	writePending(e.home, "build", pf)
	o := e.run("", "--session", "build", "more")
	var r Result
	if err := json.Unmarshal([]byte(o.stdout), &r); err != nil || r.Pending.Data["arguments"].(map[string]any)["command"] != cmd {
		t.Fatalf("%v %s", err, o.stdout)
	}
	if !strings.Contains(o.stdout, `ls \u202egnp.\u200b\u3164\udb40\udc41x `+"\u00e9 \u0ba4") || r.Pending.Partial {
		t.Errorf("%s", o.stdout)
	}
}
