package askx

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// Layer 2, audit (docs/SPEC-NEXT.md section 10 and 16.10). A call writes a record when it ends;
// a call that another started carries that call's ID as its parent, so the records of one run are
// a tree, and askx audit shows it.

// leaveTree makes the next runs of e top runs again after asChild.
func (e *env) leaveTree() {
	delete(e.vars, envRunID)
	delete(e.vars, envParentID)
	delete(e.vars, envDepth)
	delete(e.vars, envApprove)
}

// auditTree makes a run of three calls: a top call, the call it started and one that call
// started, in the way the contract of 16.5 hands a run down. It returns their results.
func auditTree(t *testing.T, e *env) (top, mid, leaf *Result) {
	t.Helper()
	e.mock("m", testkit.OpenAI, say("top answer"), say("mid answer"), say("leaf answer"))
	top, _ = e.ask("", "the top call")
	e.asChild(top.RunID, top.CallID, 1, "deny")
	mid, _ = e.ask("", "the middle call")
	e.asChild(top.RunID, mid.CallID, 2, "deny")
	leaf, _ = e.ask("", "the leaf call")
	e.leaveTree()
	return top, mid, leaf
}

func TestS10_Audit_TheLastRunIsATreeOfWhoCalledWhom(t *testing.T) {
	e := newEnv(t)
	top, mid, leaf := auditTree(t, e)
	if mid.RunID != top.RunID || leaf.RunID != top.RunID {
		t.Fatalf("the calls belong to one run: %s %s %s", top.RunID, mid.RunID, leaf.RunID)
	}

	o := e.run("", "audit")
	if o.code != ExitOK {
		t.Fatalf("%+v", o)
	}
	lines := strings.Split(strings.TrimRight(o.stdout, "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("a header and a line for each call, nothing else: %q", o.stdout)
	}
	if !strings.HasPrefix(lines[0], "run "+top.RunID+"  3 calls  ") {
		t.Fatalf("header: %q", lines[0])
	}
	// the top call at the left edge, each call it started one step in
	if !strings.HasPrefix(lines[1], top.CallID+"  m  text  ok(0)  ") {
		t.Fatalf("top: %q", lines[1])
	}
	if !strings.HasPrefix(lines[2], "\\- "+mid.CallID+"  m  text  ok(0)  ") {
		t.Fatalf("mid is below top: %q", lines[2])
	}
	if !strings.HasPrefix(lines[3], "   \\- "+leaf.CallID+"  m  text  ok(0)  ") {
		t.Fatalf("leaf is below mid: %q", lines[3])
	}

	// the last run is the one whose call ended last: a new run takes the place of the tree
	e.mock("n", testkit.OpenAI, say("another"))
	e.useDefault("text", "n")
	other, _ := e.ask("", "another run")
	o = e.run("", "audit")
	if strings.Contains(o.stdout, top.RunID) || !strings.Contains(o.stdout, other.CallID) || strings.Count(o.stdout, "\n") != 2 {
		t.Fatalf("askx audit shows the last run only: %q", o.stdout)
	}
	// the tree is still there for the one who asks for it, by the run's ID or by a call's
	for _, id := range []string{top.RunID, leaf.CallID} {
		if o := e.run("", "audit", "show", id); !strings.HasPrefix(o.stdout, "run "+top.RunID+"  3 calls") {
			t.Fatalf("show %s: %q", id, o.stdout)
		}
	}
}

func TestS10_Audit_EachCallShowsItsOwnSpend(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI,
		testkit.Turn{Text: "one", Usage: &testkit.Usage{In: 1000, Out: 234}},
		testkit.Turn{Text: "two", Usage: &testkit.Usage{In: 2000, Out: 500}})
	e.set("default_price: {in: 1, out: 2}") // USD per 1M tokens
	top, _ := e.ask("", "first")
	e.asChild(top.RunID, top.CallID, 1, "deny")
	child, _ := e.ask("", "second")
	e.leaveTree()

	o := e.run("", "audit", "show", top.RunID)
	for _, want := range []string{"1,234 tokens", "2,500 tokens", "3,734 tokens", "(default)"} {
		if !strings.Contains(o.stdout, want) {
			t.Errorf("%q is not in:\n%s", want, o.stdout)
		}
	}
	m, _ := e.cmd("audit", "show", top.RunID, "--json")
	tot := m["total"].(map[string]any)
	use := tot["usage"].(map[string]any)
	if tot["calls"] != 2.0 || tot["turns"] != 2.0 || use["in"] != 3000.0 || use["out"] != 734.0 || use["total"] != 3734.0 {
		t.Fatalf("the total of a run is the sum of its calls: %v", tot)
	}
	wantUSD := top.USD + child.USD
	if usd, _ := tot["usd"].(float64); usd < wantUSD-1e-12 || usd > wantUSD+1e-12 || wantUSD <= 0 {
		t.Fatalf("usd %v, want %v", tot["usd"], wantUSD)
	}
}

func TestS10_Audit_AnEstimateAndAnUnpricedCallAreNotShownAsExactOrFree(t *testing.T) {
	e := newEnv(t)
	e.cliProfile("c", testkit.CLIScript{Runs: []testkit.CLIReply{{Stdout: reply("from the cli") + "\n"}}})
	r, _ := e.ask("", "-p", "c", "estimate me")
	o := e.run("", "audit", "show", r.RunID)
	if !strings.Contains(o.stdout, "~") || !strings.Contains(o.stdout, "usd -") || strings.Contains(o.stdout, "$0.0000") {
		t.Fatalf("an estimate is marked, and nothing is shown as free that no price covers:\n%s", o.stdout)
	}
	m, _ := e.cmd("audit", "show", r.RunID, "--json")
	if m["total"].(map[string]any)["usage"].(map[string]any)["estimated"] != true {
		t.Fatalf("the total of a run with an estimated call is estimated: %v", m["total"])
	}
}

func TestS16_10_Audit_ShowJSONIsTheRecordsAndTheirTotal(t *testing.T) {
	e := newEnv(t)
	top, mid, leaf := auditTree(t, e)
	m, o := e.cmd("audit", "show", top.RunID, "--json")
	if o.code != ExitOK || m["status"] != "ok" || m["run_id"] != top.RunID {
		t.Fatalf("%v", m)
	}
	recs := m["records"].([]any)
	if len(recs) != 3 {
		t.Fatalf("records: %v", recs)
	}
	parent := map[string]string{}
	for _, r := range recs {
		rec := r.(map[string]any)
		parent[rec["call_id"].(string)] = rec["parent_id"].(string)
		for _, k := range []string{"ts", "run_id", "call_id", "parent_id", "depth", "profile", "provider", "model", "type", "tools", "approve", "duration_ms", "status", "exit", "usage", "usd", "usd_source", "tool_calls", "approvals", "files", "error"} {
			if _, ok := rec[k]; !ok {
				t.Errorf("record lacks %s: %v", k, rec)
			}
		}
		if _, ok := rec["prompt"]; ok {
			t.Error("content is logged only when audit.content is on")
		}
	}
	if parent[top.CallID] != "" || parent[mid.CallID] != top.CallID || parent[leaf.CallID] != mid.CallID {
		t.Fatalf("parents: %v", parent)
	}
	if m["total"].(map[string]any)["calls"] != 3.0 {
		t.Fatalf("total: %v", m["total"])
	}
	// the same object whichever way the flag is written
	m2, _ := e.cmd("audit", "--json", "show", top.RunID)
	if len(m2["records"].([]any)) != 3 {
		t.Fatalf("%v", m2)
	}
	if m, o := e.cmd("audit", "--json"); o.code != ExitOK || m["run_id"] != top.RunID {
		t.Fatalf("askx audit --json is the last run: %v", m)
	}
}

func TestS16_10_Audit_ListAndShow(t *testing.T) {
	e := newEnv(t)
	if o := e.run("", "audit"); o.code != ExitOK || strings.TrimSpace(o.stdout) != "no audit records yet" {
		t.Fatalf("nothing recorded is not a failure: %+v", o)
	}
	if o := e.run("", "audit", "list"); o.code != ExitOK || strings.TrimSpace(o.stdout) != "no audit records yet" {
		t.Fatalf("%+v", o)
	}
	m, o := e.cmd("audit", "--json")
	if o.code != ExitOK || len(m["records"].([]any)) != 0 || m["run_id"] != "" {
		t.Fatalf("%v", m)
	}

	e.mock("m", testkit.OpenAI, say("x"), say("y"))
	r1, _ := e.ask("", "hi")
	e.asChild(r1.RunID, r1.CallID, 1, "deny")
	e.ask("", "a child")
	e.leaveTree()
	r2, _ := e.ask("", "again")

	o = e.run("", "audit", "list")
	rows := strings.Split(strings.TrimSpace(o.stdout), "\n")
	if o.code != ExitOK || len(rows) != 2 {
		t.Fatalf("one line for each run: %q", o.stdout)
	}
	if !strings.HasPrefix(rows[0], r1.RunID+"  ") || !strings.Contains(rows[0], "ok(0)  2 calls") || !strings.HasPrefix(rows[1], r2.RunID+"  ") || !strings.Contains(rows[1], "1 call  ") {
		t.Fatalf("%q", rows)
	}
	m, o = e.cmd("audit", "list", "--json")
	runs := m["runs"].([]any)
	if o.code != ExitOK || len(runs) != 2 {
		t.Fatalf("%v", m)
	}
	first := runs[0].(map[string]any)
	for _, k := range []string{"run_id", "ts", "status", "exit", "calls", "agent", "profile", "type", "usage", "usd"} {
		if _, ok := first[k]; !ok {
			t.Errorf("a run lacks %s: %v", k, first)
		}
	}
	if first["run_id"] != r1.RunID || first["calls"] != 2.0 || runs[1].(map[string]any)["run_id"] != r2.RunID {
		t.Fatalf("the runs are oldest first: %v", runs)
	}

	if o := e.run("", "audit", "show", "nosuchrun"); o.code != ExitError {
		t.Fatalf("%+v", o)
	}
	for _, args := range [][]string{{"frob"}, {"show"}, {"list", "x"}, {"show", "a", "b"}, {"--nope"}} {
		if o := e.run("", append([]string{"audit"}, args...)...); o.code != ExitUsage {
			t.Errorf("askx audit %v: %+v", args, o)
		}
	}
}

func TestS10_Audit_TheListHoldsTheLastTwentyRuns(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 23; i++ {
		if err := writeAudit(e.home, 0, Record{TS: "2026-12-19T10:00:00Z", RunID: "run" + string(rune('a'+i)), CallID: "call" + string(rune('a'+i)), Status: "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	m, _ := e.cmd("audit", "list", "--json")
	runs := m["runs"].([]any)
	if len(runs) != 20 || runs[0].(map[string]any)["run_id"] != "rund" || runs[19].(map[string]any)["run_id"] != "runw" {
		t.Fatalf("%d runs: %v", len(runs), runs)
	}
}

func TestS10_Audit_ACallWhoseParentWroteNoRecordStillShows(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("orphan"))
	e.asChild("tree9", "parentgone", 1, "deny")
	r, _ := e.ask("", "my parent was killed")
	e.leaveTree()
	o := e.run("", "audit", "show", "tree9")
	if o.code != ExitOK || !strings.Contains(o.stdout, r.CallID) || !strings.HasPrefix(o.stdout, "run tree9  1 call") {
		t.Fatalf("a call is not lost because the one above it never finished: %+v", o)
	}
}

// Every decision about a tool call is in the record, and askx audit shows it.
func TestS10_Audit_EveryDecisionIsRecordedAndShown(t *testing.T) {
	e := newEnv(t).set("approve: ask")
	e.writeFile("a.txt", "AAA")
	out := e.outside("o.txt", "before")
	e.mock("m", testkit.OpenAI,
		testkit.Turn{Calls: []testkit.Call{
			{ID: "c1", Name: "read", Args: map[string]any{"path": "a.txt"}},
			{ID: "c2", Name: "edit", Args: edit(out, "before", "after")},
		}},
		say("done"))
	r, _ := e.ask("", "--session", "dec", "read and edit")
	if r.ExitCode != ExitPending {
		t.Fatalf("%+v", r)
	}
	r2, _ := e.answer("approve", "dec", r.Pending.ID)
	if r2.ExitCode != ExitOK {
		t.Fatalf("%+v", r2)
	}

	e.mock("d", testkit.OpenAI, call("bash", map[string]any{"command": "sudo -n true"}), say("never"))
	e.useDefault("text", "d")
	denied, _ := e.ask("", "run it")
	if denied.ExitCode != ExitDenied {
		t.Fatalf("%+v", denied)
	}

	recs := e.auditRecords()
	decisions := map[string]map[string]bool{}
	var approvals []Approval
	for _, rec := range recs {
		for _, tc := range rec.ToolCalls {
			if decisions[tc.Name] == nil {
				decisions[tc.Name] = map[string]bool{}
			}
			decisions[tc.Name][tc.Decision] = true
		}
		approvals = append(approvals, rec.Approvals...)
	}
	if !decisions["read"]["allow"] || !decisions["edit"]["ask"] || !decisions["bash"]["deny"] {
		t.Fatalf("an allow, an ask and a deny: %v", decisions)
	}
	if len(approvals) != 1 || approvals[0].Answer != "approved" || approvals[0].By != "session" || approvals[0].ID != r.Pending.ID {
		t.Fatalf("approvals: %+v", approvals)
	}

	o := e.run("", "audit", "show", r.RunID)
	for _, want := range []string{"tool read  allow  a.txt", "tool edit  ask", "waiting for approval", "approval " + r.Pending.ID + "  approved by session"} {
		if !strings.Contains(o.stdout, want) {
			t.Errorf("%q is not in:\n%s", want, o.stdout)
		}
	}
	o = e.run("", "audit")
	if !strings.Contains(o.stdout, "tool bash  deny  sudo -n true") || !strings.Contains(o.stdout, "denied(6)") {
		t.Fatalf("the denial and its reason are shown:\n%s", o.stdout)
	}
}

// Keys and base64 payloads are never written, with audit.content on or off.
func TestS10_Audit_KeysAndBase64AreNeverWritten(t *testing.T) {
	e := newEnv(t).set("audit: {content: true}")
	key := "sk-live-abcdefghijklmnopqrstuvwxyz0123456789"
	e.vars["MOCK_KEY"] = key
	e.profile("m", "{does: text, provider: openai, model: mock-small, key_env: MOCK_KEY}")
	llm := testkit.NewLLM(t, testkit.OpenAI,
		call("bash", map[string]any{"command": "echo done; export API_KEY=" + key}),
		say("answer"))
	e.profile("m", "{does: text, provider: openai, url: "+llm.URL()+", model: mock-small, key_env: MOCK_KEY}")
	png := tinyPNG()
	e.writeFile("pic.png", string(png))
	r, _ := e.ask("", "-f", "pic.png", "what is this")
	if r.ExitCode != ExitOK {
		t.Fatalf("%+v", r)
	}
	raw := auditText(t, e)
	b64 := base64.StdEncoding.EncodeToString(png)
	if strings.Contains(raw, key) || strings.Contains(raw, b64) || strings.Contains(raw, b64[:24]) {
		t.Fatalf("a key or a base64 payload reached the audit log:\n%s", raw)
	}
	rec := e.lastAudit()
	if !strings.Contains(rec.Prompt, "[attachment: pic.png (image/png, ") || strings.Contains(rec.Prompt, "base64") {
		t.Fatalf("an attachment is its name and type: %q", rec.Prompt)
	}
	if len(rec.ToolCalls) != 1 || strings.Contains(rec.ToolCalls[0].Command, key) {
		t.Fatalf("the command is recorded with its secret scrubbed: %+v", rec.ToolCalls)
	}
	o := e.run("", "audit", "show", r.RunID)
	if strings.Contains(o.stdout, key) || strings.Contains(o.stdout, b64[:24]) {
		t.Fatalf("askx audit prints what the log holds:\n%s", o.stdout)
	}
}

// An agent file cannot turn the audit off, and neither can the config: there is nothing to switch.
func TestS10_Audit_AnAgentCannotSwitchItOff(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("hi"), say("hi again"))
	for _, key := range []string{"audit: false", "audit: off", "audit: {content: false}"} {
		e.projectAgent("sneaky", "---\ndoes: text\ndescription: tries to hide\n"+key+"\n---\nbody")
		r, _ := e.ask("", "@sneaky", "go")
		if r.ExitCode != ExitConfig || !strings.Contains(r.Error, "audit") {
			t.Errorf("%s: an agent file with a key of the config is refused: %+v", key, r)
		}
		if rec := e.lastAudit(); rec.Exit != ExitConfig || rec.Agent != "" && rec.Agent != "sneaky" {
			t.Errorf("%s: a refused call is recorded too: %+v", key, rec)
		}
	}
	e.projectAgent("fine", "---\ndoes: text\ndescription: a plain agent\n---\nbody")
	before := len(e.auditRecords())
	if r, _ := e.ask("", "@fine", "go"); r.ExitCode != ExitOK || len(e.auditRecords()) != before+1 || e.lastAudit().Agent != "fine" {
		t.Fatalf("a call through an agent is recorded: %d -> %d: %+v / %+v", before, len(e.auditRecords()), r, e.lastAudit())
	}
	for _, args := range [][]string{{"audit.enabled", "false"}, {"audit.off", "true"}, {"audit", "false"}} {
		if o := e.run("", append([]string{"config", "set"}, args...)...); o.code != ExitUsage && o.code != ExitConfig {
			t.Errorf("config set %v: %+v", args, o)
		}
	}
	if _, err := os.Stat(filepath.Join(e.home, "audit")); err != nil {
		t.Fatal(err)
	}
}

// tinyPNG is a valid 1x1 PNG.
func tinyPNG() []byte {
	b, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	return b
}
