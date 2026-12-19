package askx

import (
	"fmt"
	"io"
	"strconv"
	"strings"
)

// The audit commands (spec section 10 and 16.10): askx audit shows the last run as a tree,
// askx audit list the recent runs, askx audit show RUN_ID one run. The log is a record for each
// call; a call that another started names it as its parent, so a run is a tree, and what each
// call spent is what its own record says. The run's total is the sum of its calls.

// auditTotal is what a run spent: the sum of what each of its calls spent.
type auditTotal struct {
	Calls int     `json:"calls"`
	Turns int     `json:"turns"`
	Usage Usage   `json:"usage"`
	USD   float64 `json:"usd"`
}

// auditRun is the records of one run, in the order they were written.
type auditRun struct {
	ID      string
	Records []Record
}

// auditRunLine is one run in askx audit list --json.
type auditRunLine struct {
	RunID   string  `json:"run_id"`
	TS      string  `json:"ts"` // when its last call finished
	Status  string  `json:"status"`
	Exit    int     `json:"exit"`
	Calls   int     `json:"calls"`
	Agent   string  `json:"agent"`
	Profile string  `json:"profile"`
	Type    string  `json:"type"`
	Usage   Usage   `json:"usage"`
	USD     float64 `json:"usd"`
}

// priced says whether a record's USD is a price. A call that nothing priced reports usd 0 with
// the source none, which is not a cost of zero (spec section 8).
func (r Record) priced() bool { return r.USDSource != "" && r.USDSource != SourceNone }

func totalOf(recs []Record) auditTotal {
	var t auditTotal
	for _, r := range recs {
		t.Calls++
		t.Turns += r.Turns
		t.Usage.In += r.Usage.In
		t.Usage.Out += r.Usage.Out
		t.Usage.Cached += r.Usage.Cached
		t.Usage.Total += r.Usage.Total
		t.Usage.Estimated = t.Usage.Estimated || r.Usage.Estimated
		t.USD += r.USD
	}
	return t
}

// auditRuns groups the log by run, the run whose last call finished longest ago first. A record
// with no run ID belongs to no run.
func auditRuns(recs []Record) []auditRun {
	last := map[string]int{}
	by := map[string][]Record{}
	for i, r := range recs {
		if r.RunID == "" {
			continue
		}
		by[r.RunID] = append(by[r.RunID], r)
		last[r.RunID] = i
	}
	runs := make([]auditRun, 0, len(by))
	for id, rs := range by {
		runs = append(runs, auditRun{ID: id, Records: rs})
	}
	// insertion sort on the position of the last record: the log is small and already nearly in order
	for i := 1; i < len(runs); i++ {
		for j := i; j > 0 && last[runs[j].ID] < last[runs[j-1].ID]; j-- {
			runs[j], runs[j-1] = runs[j-1], runs[j]
		}
	}
	return runs
}

// findAuditRun finds the run a RUN_ID or a CALL_ID names.
func findAuditRun(runs []auditRun, id string) (auditRun, bool) {
	for _, r := range runs {
		if r.ID == id {
			return r, true
		}
	}
	for _, r := range runs {
		for _, rec := range r.Records {
			if rec.CallID == id {
				return r, true
			}
		}
	}
	return auditRun{}, false
}

// roots are the calls of a run that nothing above them in the log started: the top call, and a
// call whose parent never wrote a record (it is still running, or was killed).
func (r auditRun) roots() (roots []Record, children map[string][]Record) {
	have := map[string]bool{}
	for _, rec := range r.Records {
		have[rec.CallID] = true
	}
	children = map[string][]Record{}
	for _, rec := range r.Records {
		if rec.ParentID == "" || !have[rec.ParentID] || rec.ParentID == rec.CallID {
			roots = append(roots, rec)
			continue
		}
		children[rec.ParentID] = append(children[rec.ParentID], rec)
	}
	return roots, children
}

// top is the call that started the run: the first root.
func (r auditRun) top() Record {
	roots, _ := r.roots()
	if len(roots) > 0 {
		return roots[0]
	}
	return r.Records[0]
}

func (r auditRun) line() auditRunLine {
	t := r.top()
	tot := totalOf(r.Records)
	return auditRunLine{
		RunID: r.ID, TS: r.Records[len(r.Records)-1].TS, Status: t.Status, Exit: t.Exit, Calls: tot.Calls,
		Agent: t.Agent, Profile: t.Profile, Type: t.Type, Usage: tot.Usage, USD: tot.USD,
	}
}

// --- text ------------------------------------------------------------------------------------

func commas(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		s = "-" + s
	}
	return s
}

func tokenText(u Usage) string {
	s := commas(u.Total) + " tokens"
	if u.Estimated {
		s = "~" + s
	}
	return s
}

// usdLine is the cost of a call: what it was priced at and by what, or a dash when nothing
// priced it. A dash is not zero.
func usdLine(usd float64, source string) string {
	if source == "" || source == SourceNone {
		return "usd -"
	}
	return fmt.Sprintf("$%.4f (%s)", usd, source)
}

func durationText(ms int64) string {
	if ms < 1000 {
		return strconv.FormatInt(ms, 10) + "ms"
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000)
}

// auditClip makes a detail one line that fits a terminal.
func auditClip(s string, n int) string {
	return strings.ReplaceAll(oneLine(s, n), "…", "...")
}

func callLine(r Record) string {
	who := r.Profile
	switch {
	case r.Agent != "" && r.Profile != "":
		who = "@" + r.Agent + " (" + r.Profile + ")"
	case r.Agent != "":
		who = "@" + r.Agent
	case who == "":
		who = "-"
	}
	typ := r.Type
	if typ == "" {
		typ = "-"
	}
	status := r.Status
	if status == "" {
		status = "-"
	}
	return fmt.Sprintf("%s  %s  %s  %s(%d)  %s  %s  %s", r.CallID, who, typ, status, r.Exit, durationText(r.DurationMs), tokenText(r.Usage), usdLine(r.USD, r.USDSource))
}

// details are what a call did, one line each, below the line of the call: every tool call with
// what was decided about it, the approvals, the files, and what went wrong.
func details(r Record) []string {
	var out []string
	for _, tc := range r.ToolCalls {
		what := tc.Command
		if what == "" {
			what = tc.Path
		}
		s := fmt.Sprintf("tool %s  %s", tc.Name, tc.Decision)
		if what != "" {
			s += "  " + auditClip(what, 100)
		}
		var notes []string
		if tc.Reason != "" {
			notes = append(notes, tc.Reason)
		}
		if tc.Error != "" {
			notes = append(notes, "failed: "+tc.Error)
		} else if !tc.OK && tc.Decision == "allow" {
			notes = append(notes, "failed")
		}
		if len(notes) > 0 {
			s += "  (" + auditClip(strings.Join(notes, "; "), 120) + ")"
		}
		out = append(out, s)
	}
	for _, a := range r.Approvals {
		out = append(out, fmt.Sprintf("approval %s  %s by %s", a.ID, a.Answer, a.By))
	}
	for _, f := range r.Files {
		out = append(out, "file "+auditClip(f, 160))
	}
	for _, fa := range r.FallbackAttempts {
		out = append(out, fmt.Sprintf("fallback from %s: %s", fa.Profile, auditClip(fa.Error, 120)))
	}
	for _, w := range r.Warnings {
		out = append(out, "warning "+auditClip(w, 160))
	}
	if r.Error != "" {
		out = append(out, "error "+auditClip(r.Error, 200))
	}
	return out
}

func writeAuditTree(w io.Writer, run auditRun) {
	tot := totalOf(run.Records)
	usd := "usd -"
	for _, r := range run.Records {
		if r.priced() {
			usd = fmt.Sprintf("$%.4f", tot.USD)
			break
		}
	}
	calls := "calls"
	if tot.Calls == 1 {
		calls = "call"
	}
	fmt.Fprintf(w, "run %s  %d %s  %s  %s\n", run.ID, tot.Calls, calls, tokenText(tot.Usage), usd)
	roots, children := run.roots()
	for _, r := range roots {
		writeCall(w, r, children, "", true, true)
	}
}

// writeCall prints a call, what it did, and the calls it started. prefix is what the lines of
// the call start with, top is true for a root, and last for the final child of its parent.
func writeCall(w io.Writer, r Record, children map[string][]Record, prefix string, top, last bool) {
	branch, below := "", prefix
	if !top {
		if last {
			branch, below = "\\- ", prefix+"   "
		} else {
			branch, below = "+- ", prefix+"|  "
		}
	}
	fmt.Fprintf(w, "%s%s%s\n", prefix, branch, callLine(r))
	kids := children[r.CallID]
	detail := "   "
	if len(kids) > 0 {
		detail = "|  "
	}
	if top {
		below = prefix
	}
	for _, d := range details(r) {
		fmt.Fprintf(w, "%s%s%s\n", below, detail, d)
	}
	for i, k := range kids {
		writeCall(w, k, children, below, false, i == len(kids)-1)
	}
}

func writeRunList(w io.Writer, runs []auditRun) {
	if len(runs) == 0 {
		fmt.Fprintln(w, "no audit records yet")
		return
	}
	for _, run := range runs {
		l := run.line()
		who := l.Profile
		if l.Agent != "" {
			who = "@" + l.Agent
		}
		calls := "calls"
		if l.Calls == 1 {
			calls = "call"
		}
		usd := "usd -"
		for _, r := range run.Records {
			if r.priced() {
				usd = fmt.Sprintf("$%.4f", l.USD)
				break
			}
		}
		fmt.Fprintf(w, "%s  %s  %s(%d)  %d %s  %s  %s  %s  %s\n", l.RunID, l.TS, l.Status, l.Exit, l.Calls, calls, tokenText(l.Usage), usd, l.Type, who)
	}
}

// --- the command -----------------------------------------------------------------------------

// auditCmd is askx audit [list | show RUN_ID] [--json].
func auditCmd(args []string, o IO) int {
	asJSON := false
	var pos []string
	for _, a := range args {
		switch {
		case a == "--json":
			asJSON = true
		case strings.HasPrefix(a, "-") && a != "-":
			return fail(o, ExitUsage, "unknown flag %s: askx audit takes --json", a)
		default:
			pos = append(pos, a)
		}
	}
	recs, err := readAudit(home(o.Env))
	if err != nil {
		return fail(o, ExitIO, "%v", err)
	}
	runs := auditRuns(recs)

	sub := ""
	if len(pos) > 0 {
		sub = pos[0]
	}
	switch sub {
	case "", "show":
		var run auditRun
		switch {
		case sub == "" && len(pos) == 0:
			if len(runs) == 0 { // nothing has been recorded yet: an answer, not a failure
				if asJSON {
					return out(o, map[string]any{"status": "ok", "run_id": "", "records": []Record{}, "total": auditTotal{}})
				}
				fmt.Fprintln(o.Stdout, "no audit records yet")
				return ExitOK
			}
			run = runs[len(runs)-1]
		case len(pos) == 2:
			var ok bool
			if run, ok = findAuditRun(runs, pos[1]); !ok {
				return fail(o, ExitError, "no audit record for %q", pos[1])
			}
		default:
			return fail(o, ExitUsage, "usage: askx audit show RUN_ID [--json]")
		}
		if asJSON {
			return out(o, map[string]any{"status": "ok", "run_id": run.ID, "records": run.Records, "total": totalOf(run.Records)})
		}
		writeAuditTree(o.Stdout, run)
		return ExitOK
	case "list":
		if len(pos) != 1 {
			return fail(o, ExitUsage, "usage: askx audit list [--json]")
		}
		if len(runs) > 20 {
			runs = runs[len(runs)-20:]
		}
		if asJSON {
			lines := make([]auditRunLine, 0, len(runs))
			for _, r := range runs {
				lines = append(lines, r.line())
			}
			return out(o, map[string]any{"status": "ok", "runs": lines})
		}
		writeRunList(o.Stdout, runs)
		return ExitOK
	}
	return fail(o, ExitUsage, "unknown: askx audit %s (list|show)", sub)
}
