package askx

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// Composition (spec sections 7 and 16.5): a child askx belongs to the run that started it.
// Most of this runs in process with the environment a child would find set; the tests that
// matter most run the real binary through a scripted bash call, because a shell call to askx
// is exactly what must not escape the budget.

// builtAskx is the real binary, built once for the tests that start it as a child.
var builtAskx struct {
	once sync.Once
	dir  string
	path string
	err  error
}

// askxBinary builds cmd/askx once and returns its path.
func askxBinary(t *testing.T) string {
	t.Helper()
	builtAskx.once.Do(func() {
		dir, err := os.MkdirTemp("", "askx-bin-")
		if err != nil {
			builtAskx.err = err
			return
		}
		builtAskx.dir = dir
		name := "askx"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		_, here, _, _ := runtime.Caller(0)
		cmd := exec.Command("go", "build", "-o", filepath.Join(dir, name), "./cmd/askx")
		cmd.Dir = filepath.Join(filepath.Dir(here), "..", "..")
		if out, err := cmd.CombinedOutput(); err != nil {
			builtAskx.err = fmt.Errorf("go build ./cmd/askx: %v\n%s", err, out)
			return
		}
		builtAskx.path = filepath.Join(dir, name)
	})
	if builtAskx.err != nil {
		t.Fatal(builtAskx.err)
	}
	return builtAskx.path
}

func needShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("these tests script a POSIX shell")
	}
}

// shq quotes a word for a POSIX shell.
func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// asChild makes the next runs of e look like a child started by the call parent of run, at
// depth, under approve (empty: none handed down), as the contract of 16.5 says it arrives.
func (e *env) asChild(run, parent string, depth int, approve string) {
	e.vars[envRunID], e.vars[envParentID], e.vars[envDepth] = run, parent, fmt.Sprint(depth)
	if approve != "" {
		e.vars[envApprove] = approve
	}
}

// seedLedger writes the ledger of a run tree: its limits (0 means none) and what calls spent.
func (e *env) seedLedger(run string, tokens int64, usd float64, spent ...ledgerEntry) {
	e.t.Helper()
	lim := ledgerLimits{}
	if tokens > 0 {
		lim.Tokens = &tokens
	}
	if usd > 0 {
		lim.USD = &usd
	}
	l := openLedger(e.home, run)
	if err := l.start(lim); err != nil {
		e.t.Fatal(err)
	}
	for _, s := range spent {
		if _, err := l.add(s); err != nil {
			e.t.Fatal(err)
		}
	}
}

func ledgerEntries(t *testing.T, lines []string) []ledgerEntry {
	t.Helper()
	var out []ledgerEntry
	for _, l := range lines[1:] { // the first line holds the limits
		var le ledgerEntry
		if err := json.Unmarshal([]byte(l), &le); err != nil {
			t.Fatalf("bad ledger line %q: %v", l, err)
		}
		out = append(out, le)
	}
	return out
}

func turnUsing(in, out int) testkit.Turn {
	return testkit.Turn{Text: "ok", Usage: &testkit.Usage{In: in, Out: out}}
}

// --- the real binary as a child (section 7) ---------------------------------------------------

// The model runs `askx` through the shell. The child is a process of its own, yet what it
// spends is counted in the ledger of the run that started it, so the budget stops both.
func TestS7_Composition_AShellCallToAskxIsStoppedByTheSharedBudget(t *testing.T) {
	needShell(t)
	bin := askxBinary(t)
	for _, wire := range testkit.Wires {
		t.Run(string(wire), func(t *testing.T) {
			e := newEnv(t)
			t.Setenv("HOME", e.home)
			llm := e.mockFunc("m", wire, func(r testkit.Request) testkit.Turn {
				switch {
				case strings.HasPrefix(r.LastUserText(), "child task"):
					return testkit.Turn{Text: "child done", Usage: &testkit.Usage{In: 500, Out: 100}}
				case len(r.ToolResults()) == 0: // the run's first turn: hand the work to a child
					return testkit.Turn{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": shq(bin) + " 'child task'; echo exit=$?"}}},
						Usage: &testkit.Usage{In: 100, Out: 20}}
				}
				return testkit.Turn{Text: "parent done"}
			})
			r, o := e.ask("", "--budget", "500", "start")
			if o.code != ExitIncomplete || r.Status != StatusIncomplete {
				t.Fatalf("the run is stopped by the budget its child spent: %+v / %+v", r, o)
			}
			if !strings.Contains(r.Error, "token budget 500 used up: 720 tokens spent in the run (120 by this call)") {
				t.Fatalf("the error counts the child: %q", r.Error)
			}
			if llm.Hits() != 2 { // the run's first turn and the child's; nothing after
				t.Fatalf("the model was asked %d times", llm.Hits())
			}

			// one ledger for the tree: the limits, the run's turn, the child's turn
			lines := e.ledgerLines(r.RunID)
			if lines[0] != `{"limits":{"tokens":500,"usd":null}}` {
				t.Fatalf("limits: %s", lines[0])
			}
			spent := ledgerEntries(t, lines)
			if len(spent) != 2 || spent[0].Tokens != 120 || spent[1].Tokens != 600 {
				t.Fatalf("ledger lines: %v", lines)
			}
			if spent[0].Call != r.CallID || spent[0].Parent != "" {
				t.Fatalf("the run's own line: %+v", spent[0])
			}
			if spent[1].Parent != r.CallID || spent[1].Call == r.CallID || spent[1].Call == "" {
				t.Fatalf("the child's line names the call that started it: %+v", spent[1])
			}
			if n := len(ledgerFiles(t, e.home)); n != 1 {
				t.Fatalf("a child must not start a ledger of its own: %d files", n)
			}

			// two audit records of one run: the child's at depth 1, the top run's at 0
			recs := e.auditRecords()
			if len(recs) != 2 {
				t.Fatalf("records: %+v", recs)
			}
			child, top := recs[0], recs[1]
			if child.Depth != 1 || child.ParentID != r.CallID || child.RunID != r.RunID || child.CallID != spent[1].Call {
				t.Fatalf("child record: %+v", child)
			}
			if child.Exit != ExitIncomplete || !strings.Contains(child.Error, "token budget 500 used up: 720 tokens spent in the run (600 by this call)") {
				t.Fatalf("the child is stopped by the same budget: %+v", child)
			}
			if top.Depth != 0 || top.ParentID != "" || top.CallID != r.CallID || top.Exit != ExitIncomplete {
				t.Fatalf("top record: %+v", top)
			}
		})
	}
}

func ledgerFiles(t *testing.T, home string) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(ledgerDir(home), "*.ledger"))
	return m
}

// A child that is asked for more than the run has is refused (exit 3), however the call is
// spelled, and never reaches a model.
func TestS7_Composition_AShellCallCannotRaiseTheBudgetOrLoosenThePolicy(t *testing.T) {
	needShell(t)
	bin := askxBinary(t)
	e := newEnv(t)
	t.Setenv("HOME", e.home)
	var cmds []string
	for _, flags := range []string{"--budget none", "--budget 2m", "--budget 501", "--approve bypass", "--approve ask"} {
		cmds = append(cmds, shq(bin)+" "+flags+" 'child task'; echo exit=$?")
	}
	llm := e.mockFunc("m", testkit.OpenAI, func(r testkit.Request) testkit.Turn {
		if strings.HasPrefix(r.LastUserText(), "child task") {
			return testkit.Turn{Text: "the child ran"}
		}
		if len(r.ToolResults()) == 0 {
			return testkit.Turn{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": strings.Join(cmds, "\n")}}}}
		}
		return say("parent done")
	})
	r, o := e.ask("", "--budget", "500", "start")
	if o.code != 0 {
		t.Fatalf("%+v %+v", r, o)
	}
	if llm.Hits() != 2 { // the run's two turns; a refused child asks nobody
		t.Fatalf("a refused child reached the model: %d requests", llm.Hits())
	}
	out := llm.Last().ToolResults()[0].Content
	if strings.Count(out, "exit=3") != len(cmds) || strings.Contains(out, "exit=0") {
		t.Fatalf("every attempt to loosen is exit 3, not ignored: %q", out)
	}
	if !strings.Contains(out, "would raise the budget") || !strings.Contains(out, "would loosen the run") {
		t.Fatalf("the refusals say why: %q", out)
	}
}

// Depth past the limit is refused through the real chain: askx calls askx calls askx.
func TestS7_Composition_DepthPastTheLimitIsRefusedThroughTheRealChain(t *testing.T) {
	needShell(t)
	bin := askxBinary(t)
	e := newEnv(t)
	t.Setenv("HOME", e.home)
	llm := e.mockFunc("m", testkit.OpenAI, func(r testkit.Request) testkit.Turn {
		level := strings.TrimSpace(r.LastUserText())
		if len(r.ToolResults()) > 0 {
			return say("level " + level + " done")
		}
		next := fmt.Sprintf("L%d", int(level[1]-'0')+1)
		return testkit.Turn{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": shq(bin) + " " + next + "; echo exit=$?"}}}}
	})
	r, o := e.ask("", "L0")
	if o.code != 0 || r.Answer != "level L0 done" {
		t.Fatalf("%+v %+v", r, o)
	}
	// L0 at depth 0, L1 at 1, L2 at 2; the call at depth 3 is refused before any model is asked
	if llm.Hits() != 6 {
		t.Fatalf("model requests: %d", llm.Hits())
	}
	byDepth := map[int]Record{}
	for _, rec := range e.auditRecords() {
		byDepth[rec.Depth] = rec
	}
	if len(byDepth) != 4 {
		t.Fatalf("records by depth: %+v", byDepth)
	}
	for d := 0; d <= 3; d++ {
		rec := byDepth[d]
		if rec.RunID != r.RunID {
			t.Errorf("depth %d belongs to another run: %+v", d, rec)
		}
		if d > 0 && rec.ParentID != byDepth[d-1].CallID {
			t.Errorf("depth %d: parent %q, want the call above %q", d, rec.ParentID, byDepth[d-1].CallID)
		}
	}
	if refused := byDepth[3]; refused.Exit != ExitIncomplete || refused.Turns != 0 || !strings.Contains(refused.Error, "depth limit") {
		t.Fatalf("the call past the limit: %+v", refused)
	}
	if byDepth[2].Exit != 0 || byDepth[1].Exit != 0 || byDepth[0].Exit != 0 {
		t.Fatalf("the calls above it finish: %+v", byDepth)
	}
	if n := len(ledgerFiles(t, e.home)); n != 1 {
		t.Fatalf("one ledger for the whole chain: %d", n)
	}
}

// A child started in a pipeline reads the pipe, and one started without input never waits for
// any: the command a shell tool runs has the null device on stdin.
func TestS7_Composition_AChildReadsAPipeAndNeverWaitsOnTheToolsStdin(t *testing.T) {
	needShell(t)
	bin := askxBinary(t)
	e := newEnv(t)
	t.Setenv("HOME", e.home)
	llm := e.mockFunc("m", testkit.OpenAI, func(r testkit.Request) testkit.Turn {
		if u := r.LastUserText(); strings.HasPrefix(u, "child") {
			return say("saw: " + strings.ReplaceAll(u, "\n", " "))
		}
		if len(r.ToolResults()) == 0 {
			return testkit.Turn{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{
				"command": "printf 'from the pipe' | " + shq(bin) + " child-a; " + shq(bin) + " child-b"}}}}
		}
		return say("done")
	})
	r, o := e.ask("", "start")
	if o.code != 0 {
		t.Fatalf("%+v %+v", r, o)
	}
	out := llm.Last().ToolResults()[0].Content
	if !strings.Contains(out, "child-a") || !strings.Contains(out, "from the pipe") || !strings.Contains(out, "saw: child-b\n") {
		t.Fatalf("the children's answers: %q", out)
	}
}

// --- the environment every command gets (section 16.5) ----------------------------------------

// asksEnv runs a call whose first turn has the model print the ASKX_ variables its shell sees,
// and returns them.
func asksEnv(t *testing.T, e *env, wire testkit.Wire, args ...string) (*Result, map[string]string) {
	t.Helper()
	first := call("bash", map[string]any{"command": `env | grep '^ASKX_' | sort`})
	for _, a := range args {
		if a == ToolsCode { // the shell is an operation of a script in code mode
			first = call("REPL", map[string]any{"code": `print(await ops.bash({command: "env | grep '^ASKX_' | sort"}))`})
		}
	}
	llm := e.mock("m", wire, first, say("done"))
	r, o := e.ask("", append(args, "go")...)
	if (r.ExitCode == ExitConfig || r.ExitCode == ExitError) && strings.Contains(r.Error, "runtime") {
		t.Skipf("this machine cannot host the code harness: %s", r.Error)
	}
	if o.code != 0 {
		t.Fatalf("%+v %+v", r, o)
	}
	got := map[string]string{}
	for _, l := range strings.Split(llm.Last().ToolResults()[0].Content, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.HasPrefix(k, "ASKX_") {
			got[k] = v
		}
	}
	return r, got
}

func TestS16_5_Env_EveryCommandOfARunGetsTheContract(t *testing.T) {
	needShell(t)
	for _, wire := range testkit.Wires {
		t.Run(string(wire), func(t *testing.T) {
			e := newEnv(t)
			r, got := asksEnv(t, e, wire)
			want := map[string]string{
				envRunID: r.RunID, envParentID: r.CallID, envDepth: "1", envApprove: "deny", envHome: e.home,
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("a command saw %v, want %v", got, want)
			}
		})
	}
}

func TestS16_5_Env_ACommandSeesTheModeTheCallRunsIn(t *testing.T) {
	needShell(t)
	e := newEnv(t)
	_, got := asksEnv(t, e, testkit.OpenAI, "--approve", "bypass")
	if got[envApprove] != "bypass" {
		t.Fatalf("the top of a run may choose its mode, and its commands are told: %v", got)
	}
}

func TestS16_5_Env_AChildHandsTheRunOnOneLevelDeeper(t *testing.T) {
	needShell(t)
	e := newEnv(t)
	e.asChild("tree1", "parentcall", 1, "ask")
	r, got := asksEnv(t, e, testkit.OpenAI, "--approve", "deny")
	want := map[string]string{
		envRunID: "tree1", envParentID: r.CallID, envDepth: "2", envApprove: "deny", envHome: e.home,
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("a command of a child saw %v, want %v", got, want)
	}
	if r.RunID != "tree1" {
		t.Fatalf("a child's result belongs to the run it joined: %+v", r)
	}
}

func TestS16_5_Env_FreehandCommandsGetTheContractToo(t *testing.T) {
	needShell(t)
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("freehand needs bash")
	}
	e := newEnv(t)
	r, got := asksEnv(t, e, testkit.OpenAI, "--tools", "freehand")
	if got[envRunID] != r.RunID || got[envParentID] != r.CallID || got[envDepth] != "1" {
		t.Fatalf("freehand brings its own bash tool, which must be given the contract: %v", got)
	}
}

func TestS16_5_Env_CodeModeCommandsGetTheContractToo(t *testing.T) {
	needShell(t)
	e := newEnv(t)
	r, got := asksEnv(t, e, testkit.OpenAI, "--tools", ToolsCode)
	if got[envRunID] != r.RunID || got[envParentID] != r.CallID || got[envDepth] != "1" || got[envApprove] != "deny" {
		t.Fatalf("a script's bash is the toolkit's bash: %v", got)
	}
}

func TestS16_5_Env_ACommandCannotInheritAnotherRunsContract(t *testing.T) {
	needShell(t)
	// the process that started askx holds a contract of its own; the commands of this call
	// get this call's, whatever the process had
	t.Setenv(envRunID, "stale-run")
	t.Setenv(envParentID, "stale-parent")
	t.Setenv(envDepth, "7")
	e := newEnv(t)
	r, got := asksEnv(t, e, testkit.OpenAI)
	if got[envRunID] != r.RunID || got[envParentID] != r.CallID || got[envDepth] != "1" {
		t.Fatalf("%v", got)
	}
}

func TestS16_5_Env_CLIAndACPProfilesGetTheContract(t *testing.T) {
	names := []string{envRunID, envParentID, envDepth, envApprove, envHome}
	check := func(t *testing.T, got map[string]any, runID, parent, depth string, e *env) {
		t.Helper()
		want := map[string]any{envRunID: runID, envParentID: parent, envDepth: depth, envApprove: "deny", envHome: e.home}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("the adapter process saw %v, want %v", got, want)
		}
	}
	t.Run("cli", func(t *testing.T) {
		e := newEnv(t)
		log := filepath.Join(t.TempDir(), "cli.ndjson")
		e.cliProfile("tool", testkit.CLIScript{Runs: []testkit.CLIReply{{Stdout: reply("ok") + "\n"}}, Log: log, Env: names})
		r, o := e.ask("", "-p", "tool", "hi")
		if o.code != 0 {
			t.Fatalf("%+v %+v", r, o)
		}
		lines := testkit.ReadLog(t, log)
		if len(lines) == 0 {
			t.Fatal("the CLI was never run")
		}
		check(t, lines[0]["env"].(map[string]any), r.RunID, r.CallID, "1", e)
	})
	t.Run("acp", func(t *testing.T) {
		e := newEnv(t)
		log := filepath.Join(t.TempDir(), "acp.ndjson")
		e.acpProfile("agent", testkit.ACPScript{Turns: []testkit.ACPReply{{Chunks: []string{reply("ok")}}}, Log: log, Env: names})
		r, o := e.ask("", "-p", "agent", "hi")
		if o.code != 0 {
			t.Fatalf("%+v %+v", r, o)
		}
		var env map[string]any
		for _, l := range testkit.ReadLog(t, log) {
			if l["type"] == "prompt" {
				env, _ = l["env"].(map[string]any)
			}
		}
		if env == nil {
			t.Fatal("the agent never got a prompt")
		}
		check(t, env, r.RunID, r.CallID, "1", e)
	})
	t.Run("a child's adapter is one level deeper in the same run", func(t *testing.T) {
		e := newEnv(t)
		log := filepath.Join(t.TempDir(), "cli.ndjson")
		e.cliProfile("tool", testkit.CLIScript{Runs: []testkit.CLIReply{{Stdout: reply("ok") + "\n"}}, Log: log, Env: names})
		e.asChild("tree9", "above", 1, "deny")
		r, o := e.ask("", "-p", "tool", "hi")
		if o.code != 0 {
			t.Fatalf("%+v %+v", r, o)
		}
		check(t, testkit.ReadLog(t, log)[0]["env"].(map[string]any), "tree9", r.CallID, "2", e)
	})
}

func TestS16_5_Env_StdioMcpServersGetTheContract(t *testing.T) {
	doc := map[string]any{"mcpServers": map[string]any{
		"plain":  map[string]any{"command": "srv"},
		"envs":   map[string]any{"command": "srv", "env": map[string]any{"KEEP": "1", envRunID: "from-the-file"}},
		"longer": map[string]any{"command": "srv", "environment": map[string]any{"KEEP": "2"}},
		"remote": map[string]any{"url": "https://example.invalid/mcp"},
	}}
	vars := []string{envRunID + "=r1", envDepth + "=2"}
	withCallEnv(doc, vars)
	servers := doc["mcpServers"].(map[string]any)
	get := func(name, field string) map[string]any {
		m, _ := servers[name].(map[string]any)[field].(map[string]any)
		return m
	}
	if m := get("plain", "env"); m[envRunID] != "r1" || m[envDepth] != "2" {
		t.Errorf("a server with no env gets one: %v", m)
	}
	if m := get("envs", "env"); m["KEEP"] != "1" || m[envRunID] != "r1" {
		t.Errorf("the file's own variables stay, the run's contract wins: %v", m)
	}
	if m := get("longer", "environment"); m["KEEP"] != "2" || m[envRunID] != "r1" || servers["longer"].(map[string]any)["env"] != nil {
		t.Errorf("the key ToolNexus reads first is the one that is filled: %v", servers["longer"])
	}
	if _, ok := servers["remote"].(map[string]any)["env"]; ok {
		t.Error("a server reached by URL starts no process of ours")
	}
}

// ToolNexus also takes a file that is the servers themselves, with no mcpServers around them, and
// starts a local server whatever url it carries. Those servers belong to the run like the others.
func TestS16_5_Env_AnMcpFileWithNoWrapperIsReadLikeOneThatHasIt(t *testing.T) {
	t.Setenv("ASKX_TEST_WORD", "filled")
	path := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.WriteFile(path, []byte(`{
		"bare":  {"command": "srv", "args": ["${ASKX_TEST_WORD}"], "env": {"A": "${ASKX_TEST_WORD}"}},
		"local": {"type": "local", "command": "srv", "url": "https://example.invalid/mcp"},
		"far":   {"type": "remote", "command": "srv", "url": "https://example.invalid/mcp"}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := loadMcpExpanded(path)
	if err != nil {
		t.Fatal(err)
	}
	withCallEnv(doc, []string{envRunID + "=r1"})
	cfg, err := tn.ParseMcpConfig(doc)
	if err != nil {
		t.Fatal(err)
	}
	if b := cfg["bare"]; strings.Join(b.Command, " ") != "srv filled" || b.Env["A"] != "filled" || b.Env[envRunID] != "r1" {
		t.Errorf("a server with no wrapper around it: %+v", b)
	}
	if cfg["local"].Env[envRunID] != "r1" || cfg["far"].Env[envRunID] != "" {
		t.Errorf("a server that is started has the run, one that is reached has not: %+v", cfg)
	}
}

func TestS16_5_Env_WithoutAPerCommandShellTheProcessHoldsThem(t *testing.T) {
	t.Setenv("ASKX_TEST_KEPT", "before")
	os.Unsetenv("ASKX_TEST_NEW")
	vars := []string{"ASKX_TEST_KEPT=during", "ASKX_TEST_NEW=1"}
	release := holdProcessEnv(vars)
	if os.Getenv("ASKX_TEST_KEPT") != "during" || os.Getenv("ASKX_TEST_NEW") != "1" {
		t.Fatal("the variables are set while a call holds them")
	}
	second := make(chan struct{})
	go func() {
		r := holdProcessEnv([]string{"ASKX_TEST_KEPT=second"})
		close(second)
		r()
	}()
	select {
	case <-second:
		t.Fatal("a second call took the process environment while the first held it")
	default:
	}
	release()
	<-second
	if v, ok := os.LookupEnv("ASKX_TEST_NEW"); ok {
		t.Errorf("a variable that was not set is unset again: %q", v)
	}
	if os.Getenv("ASKX_TEST_KEPT") != "before" {
		t.Errorf("a variable that was set is restored: %q", os.Getenv("ASKX_TEST_KEPT"))
	}
}

func TestS16_5_Env_WithVarsLetsTheContractWin(t *testing.T) {
	got := withVars([]string{"A=1", envRunID + "=old", "B=2"}, []string{envRunID + "=new", "C=3"})
	want := []string{"A=1", "B=2", envRunID + "=new", "C=3"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v", got)
	}
}

// --- policy: a child may tighten, never loosen (sections 9 and 16.5) --------------------------

func TestS16_5_Policy_AChildThatAsksToLoosenTheModeIsRefused(t *testing.T) {
	for _, tc := range []struct{ parent, flag string }{{"deny", "bypass"}, {"deny", "ask"}, {"ask", "bypass"}} {
		t.Run(tc.parent+"->"+tc.flag, func(t *testing.T) {
			e := newEnv(t)
			llm := e.mock("m", testkit.OpenAI, say("x"))
			e.asChild("tree1", "above", 1, tc.parent)
			r, o := e.ask("", "--approve", tc.flag, "hi")
			if o.code != ExitConfig || r.Status != StatusError || !strings.Contains(r.Error, "would loosen") {
				t.Fatalf("exit 3, not silently ignored: %+v / %+v", r, o)
			}
			if llm.Hits() != 0 {
				t.Fatal("a refused child reaches no model")
			}
			if rec := e.lastAudit(); rec.Exit != ExitConfig || rec.ParentID != "above" || rec.Depth != 1 {
				t.Fatalf("a refusal is audited: %+v", rec)
			}
		})
	}
}

func TestS16_5_Policy_AChildMayTightenTheMode(t *testing.T) {
	for _, tc := range []struct{ parent, flag, want string }{
		{"bypass", "deny", "deny"}, {"bypass", "ask", "ask"}, {"ask", "deny", "deny"}, {"deny", "deny", "deny"}, {"bypass", "bypass", "bypass"},
	} {
		t.Run(tc.parent+"->"+tc.flag, func(t *testing.T) {
			e := newEnv(t)
			e.mock("m", testkit.OpenAI, say("x"))
			e.asChild("tree1", "above", 1, tc.parent)
			r, o := e.ask("", "--approve", tc.flag, "hi")
			if o.code != 0 {
				t.Fatalf("%+v %+v", r, o)
			}
			if rec := e.lastAudit(); rec.Approve != tc.want {
				t.Fatalf("effective mode %q, want %q", rec.Approve, tc.want)
			}
		})
	}
}

// A mode that comes from a file rather than a flag is not a request: where it is looser than
// the run's, the run's wins without a word.
func TestS16_5_Policy_AConfigLooserThanTheRunIsTightenedNotRefused(t *testing.T) {
	for _, tc := range []struct{ config, parent, want string }{
		{"bypass", "deny", "deny"}, {"ask", "deny", "deny"}, {"bypass", "ask", "ask"}, {"deny", "bypass", "deny"},
	} {
		t.Run(tc.config+"/"+tc.parent, func(t *testing.T) {
			e := newEnv(t)
			e.set("approve: " + tc.config)
			e.mock("m", testkit.OpenAI, say("x"))
			e.asChild("tree1", "above", 1, tc.parent)
			if r, o := e.ask("", "hi"); o.code != 0 {
				t.Fatalf("%+v %+v", r, o)
			}
			if rec := e.lastAudit(); rec.Approve != tc.want {
				t.Fatalf("effective mode %q, want %q", rec.Approve, tc.want)
			}
		})
	}
}

// The mode is what the tools enforce, not only what the record says: a child of a run that
// denies cannot write outside the workdir whatever its own config allows.
func TestS16_5_Policy_AChildOfADenyingRunCannotWriteOutsideTheWorkdir(t *testing.T) {
	e := newEnv(t)
	e.set("approve: bypass")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	e.mock("m", testkit.OpenAI, call("write", map[string]any{"path": outside, "content": "x"}), say("done"))
	e.asChild("tree1", "above", 1, "deny")
	r, o := e.ask("", "write it")
	if o.code != ExitDenied || r.Status != StatusDenied {
		t.Fatalf("%+v %+v", r, o)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("the file was written")
	}
}

func TestS16_5_Policy_AtTheTopTheUserMayLoosenTheModeByFlag(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	if r, o := e.ask("", "--approve", "bypass", "hi"); o.code != 0 {
		t.Fatalf("%+v %+v", r, o)
	}
	if rec := e.lastAudit(); rec.Approve != "bypass" || rec.Depth != 0 || rec.ParentID != "" {
		t.Fatalf("%+v", rec)
	}
}

// --- depth (section 16.5) ---------------------------------------------------------------------

func TestS16_5_Depth_ACallAtTheLimitIsRefusedWithExit4(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	e.asChild("tree1", "above", 3, "")
	r, o := e.ask("", "hi")
	if o.code != ExitIncomplete || r.Status != StatusIncomplete || !strings.Contains(r.Error, "depth limit reached") {
		t.Fatalf("%+v %+v", r, o)
	}
	if llm.Hits() != 0 {
		t.Fatal("a call past the limit reaches no model")
	}
	rec := e.lastAudit()
	if rec.Exit != ExitIncomplete || rec.Depth != 3 || rec.ParentID != "above" || rec.RunID != "tree1" {
		t.Fatalf("the refusal is in the audit record of its run: %+v", rec)
	}
	if len(ledgerFiles(t, e.home)) != 0 {
		t.Fatal("a refused call leaves no ledger")
	}
}

func TestS16_5_Depth_TheCallsBelowTheLimitRun(t *testing.T) {
	for _, depth := range []int{1, 2} {
		e := newEnv(t)
		e.mock("m", testkit.OpenAI, say("x"))
		e.asChild("tree1", "above", depth, "")
		if r, o := e.ask("", "hi"); o.code != 0 {
			t.Fatalf("depth %d: %+v %+v", depth, r, o)
		}
		if rec := e.lastAudit(); rec.Depth != depth {
			t.Fatalf("%+v", rec)
		}
	}
}

func TestS16_5_Depth_TheConfiguredLimitDecides(t *testing.T) {
	e := newEnv(t)
	e.set("depth: 2")
	e.mock("m", testkit.OpenAI, say("x"))
	e.asChild("tree1", "above", 2, "")
	if r, o := e.ask("", "hi"); o.code != ExitIncomplete {
		t.Fatalf("depth 2 is at the limit of 2: %+v %+v", r, o)
	}
	e.asChild("tree1", "above", 1, "")
	if r, o := e.ask("", "hi"); o.code != 0 {
		t.Fatalf("depth 1 is below it: %+v %+v", r, o)
	}
}

func TestS16_5_Depth_ZeroSwitchesCompositionOffAndStillRunsTheTop(t *testing.T) {
	e := newEnv(t)
	e.set("depth: 0")
	e.mock("m", testkit.OpenAI, say("x"))
	if r, o := e.ask("", "hi"); o.code != 0 {
		t.Fatalf("a run at the top is not a child: %+v %+v", r, o)
	}
	e.asChild("tree1", "above", 1, "")
	if r, o := e.ask("", "hi"); o.code != ExitIncomplete {
		t.Fatalf("every child is refused: %+v %+v", r, o)
	}
}

func TestS16_5_Depth_ARunThatNamesNoDepthIsOneLevelDown(t *testing.T) {
	e := newEnv(t)
	e.set("depth: 1")
	e.mock("m", testkit.OpenAI, say("x"))
	e.vars[envRunID] = "tree1"
	if r, o := e.ask("", "hi"); o.code != ExitIncomplete {
		t.Fatalf("a call that names a run is a child, so depth 1: %+v %+v", r, o)
	}
}

func TestS16_5_Depth_ATopRunAtTheDefaultLimitRecordsDepthZero(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	if _, o := e.ask("", "hi"); o.code != 0 {
		t.Fatalf("%+v", o)
	}
	if rec := e.lastAudit(); rec.Depth != 0 || rec.ParentID != "" {
		t.Fatalf("%+v", rec)
	}
}

// --- what a call may not take from its environment --------------------------------------------

func TestS16_5_Env_ValuesThatMakeNoSenseAreRefusedNotIgnored(t *testing.T) {
	for _, tc := range []struct{ name, key, val string }{
		{"a run ID that is a path", envRunID, "../escape"},
		{"a run ID with a slash", envRunID, "a/b"},
		{"a run ID that is too long", envRunID, strings.Repeat("a", 65)},
		{"a parent that is a path", envParentID, "../x"},
		{"a depth that is not a number", envDepth, "deep"},
		{"a negative depth", envDepth, "-1"},
		{"a mode that does not exist", envApprove, "yolo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			llm := e.mock("m", testkit.OpenAI, say("x"))
			e.asChild("tree1", "above", 1, "")
			e.vars[tc.key] = tc.val
			r, o := e.ask("", "hi")
			if o.code != ExitConfig || !strings.Contains(r.Error, tc.key) {
				t.Fatalf("exit 3 naming the variable: %+v / %+v", r, o)
			}
			if llm.Hits() != 0 {
				t.Fatal("reached a model")
			}
			if ents, _ := os.ReadDir(filepath.Dir(e.home)); len(ents) > 0 {
				for _, ent := range ents {
					if strings.HasSuffix(ent.Name(), ".ledger") {
						t.Fatalf("a ledger was written outside runs/: %s", ent.Name())
					}
				}
			}
		})
	}
}

func TestS16_5_Env_VariablesInADotEnvFileAreNotAContract(t *testing.T) {
	e := newEnv(t)
	e.writeFile(".env", envRunID+"=from-a-file\n")
	if err := os.WriteFile(filepath.Join(e.home, ".env"), []byte(envRunID+"=from-a-file\n"+envDepth+"=9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.mock("m", testkit.OpenAI, say("x"))
	r, o := e.ask("", "hi")
	if o.code != 0 || r.RunID == "from-a-file" || e.lastAudit().Depth != 0 {
		t.Fatalf("only the process environment says a call is a child: %+v %+v", r, o)
	}
}

// --- budget: a child shares the ledger of its run (sections 8 and 16.6) -----------------------

func TestS16_6_Budget_AChildAppendsToTheLedgerOfItsRun(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, turnUsing(200, 100))
	e.seedLedger("tree1", 1000, 0, ledgerEntry{Call: "above", Tokens: 400})
	e.asChild("tree1", "above", 1, "")
	r, o := e.ask("", "hi")
	if o.code != 0 || r.RunID != "tree1" {
		t.Fatalf("%+v %+v", r, o)
	}
	lines := e.ledgerLines("tree1")
	if lines[0] != `{"limits":{"tokens":1000,"usd":null}}` || len(lines) != 3 {
		t.Fatalf("the ledger of the run keeps its limits and gains the child's line: %v", lines)
	}
	got := ledgerEntries(t, lines)[1]
	if got.Tokens != 300 || got.Call != r.CallID || got.Parent != "above" {
		t.Fatalf("the child's line: %+v", got)
	}
	if len(ledgerFiles(t, e.home)) != 1 {
		t.Fatal("no second ledger")
	}
}

func TestS16_6_Budget_TheLimitsOfTheRunHoldTheTotalOfItsChildren(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, turnUsing(200, 100))
	e.seedLedger("tree1", 1000, 0, ledgerEntry{Call: "above", Tokens: 900})
	e.asChild("tree1", "above", 1, "")
	r, o := e.ask("", "hi")
	if o.code != ExitIncomplete || !strings.Contains(r.Error, "token budget 1k used up: 1200 tokens spent in the run (300 by this call)") {
		t.Fatalf("%+v %+v", r, o)
	}
	if r.Usage.Total != 300 {
		t.Fatalf("the call keeps what it spent: %+v", r.Usage)
	}
}

func TestS16_6_Budget_ARunWhoseLedgerIsSpentLeavesNoRoomForAChild(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, turnUsing(200, 100))
	e.seedLedger("tree1", 1000, 0, ledgerEntry{Call: "above", Tokens: 1000})
	e.asChild("tree1", "above", 1, "")
	if r, o := e.ask("", "hi"); o.code != ExitIncomplete {
		t.Fatalf("%+v %+v", r, o)
	}
	if llm.Hits() != 0 {
		t.Fatal("the total is checked before the turn")
	}
}

func TestS16_6_Budget_TheConfigsBudgetIsTheBudgetOfARunAtTheTopNotOfItsChildren(t *testing.T) {
	e := newEnv(t)
	e.set("budget: {tokens: 100}")
	e.mock("m", testkit.OpenAI, turnUsing(200, 100))
	if _, o := e.ask("", "hi"); o.code != ExitIncomplete {
		t.Fatalf("at the top the config's 100 holds: %+v", o)
	}
	e.seedLedger("tree1", 10000, 0)
	e.asChild("tree1", "above", 1, "")
	if r, o := e.ask("", "hi"); o.code != 0 {
		t.Fatalf("a child takes the limits its run was given, not its own config's: %+v %+v", r, o)
	}
}

func TestS16_6_Budget_AChildMayLowerItsShareAndThatShareCountsOnlyItsOwnSpend(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, turnUsing(200, 100))
	// others have spent 5000 of the 10000; the child asks for 400 for itself
	e.seedLedger("tree1", 10000, 0, ledgerEntry{Call: "above", Tokens: 3000}, ledgerEntry{Call: "sibling", Parent: "above", Tokens: 2000})
	e.asChild("tree1", "above", 1, "")
	if r, o := e.ask("", "--budget", "400", "hi"); o.code != 0 {
		t.Fatalf("what the others spent is not the child's: %+v %+v", r, o)
	}
	if llm.Hits() != 1 {
		t.Fatalf("hits %d", llm.Hits())
	}
}

func TestS16_6_Budget_AChildStopsAtItsOwnShareWithoutTouchingTheRunsLimit(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, testkit.Turn{Calls: []testkit.Call{bashEcho}, Usage: &testkit.Usage{In: 200, Out: 100}}, turnUsing(200, 100))
	e.seedLedger("tree1", 10000, 0, ledgerEntry{Call: "above", Tokens: 5000})
	e.asChild("tree1", "above", 1, "")
	r, o := e.ask("", "--budget", "400", "hi")
	if o.code != ExitIncomplete || !strings.Contains(r.Error, "token budget 400 used up: 600 tokens spent by this call and the calls it started") {
		t.Fatalf("%+v %+v", r, o)
	}
	if got := ledgerEntries(t, e.ledgerLines("tree1")); len(got) != 3 {
		t.Fatalf("the child spent its two turns: %+v", got)
	}
}

func TestS16_6_Budget_AnAgentsBudgetIsAShareOfTheRunWhenTheAgentIsCalledAsAChild(t *testing.T) {
	e := newEnv(t)
	e.globalAgent("cheap", agentFile("does: text\ndescription: d\nbudget: {tokens: 400}", "be brief"))
	e.mock("m", testkit.OpenAI, testkit.Turn{Calls: []testkit.Call{bashEcho}, Usage: &testkit.Usage{In: 200, Out: 100}}, turnUsing(200, 100))
	e.seedLedger("tree1", 10000, 0, ledgerEntry{Call: "above", Tokens: 5000})
	e.asChild("tree1", "above", 1, "")
	r, o := e.ask("", "@cheap", "hi")
	if o.code != ExitIncomplete || !strings.Contains(r.Error, "token budget 400 used up: 600 tokens spent by this call") {
		t.Fatalf("an agent's budget holds the agent, however much the run has spent: %+v %+v", r, o)
	}
}

func TestS16_6_Budget_AChildMayNotRaiseTheLimitsOfItsRun(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		ok   bool
	}{
		{"more tokens", []string{"--budget", "2000"}, false},
		{"no limit", []string{"--budget", "none"}, false},
		{"a USD limit above the run's", []string{"--budget", "$5"}, false},
		{"exactly the run's tokens", []string{"--budget", "1000"}, true},
		{"fewer tokens", []string{"--budget", "999"}, true},
		{"a USD limit equal to the run's", []string{"--budget", "$2"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.mock("m", testkit.OpenAI, turnUsing(1, 1))
			e.profile("m", strings.Replace(e.profiles["m"], "}", ", price: {in: 1, out: 1}}", 1))
			e.seedLedger("tree1", 1000, 2)
			e.asChild("tree1", "above", 1, "")
			r, o := e.ask("", append(tc.args, "hi")...)
			if tc.ok && o.code != 0 {
				t.Fatalf("lowering is allowed: %+v %+v", r, o)
			}
			if !tc.ok && (o.code != ExitConfig || !strings.Contains(r.Error, "may only lower")) {
				t.Fatalf("raising is exit 3, not ignored: %+v %+v", r, o)
			}
		})
	}
}

func TestS16_6_Budget_AChildMayAddALimitTheRunDoesNotHave(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, turnUsing(1, 1))
	e.profile("m", strings.Replace(e.profiles["m"], "}", ", price: {in: 1, out: 1}}", 1))
	e.seedLedger("tree1", 0, 0) // a run with no limits at all
	e.asChild("tree1", "above", 1, "")
	if r, o := e.ask("", "--budget", "500", "hi"); o.code != 0 {
		t.Fatalf("%+v %+v", r, o)
	}
	if r, o := e.ask("", "--budget", "none", "hi"); o.code != 0 {
		t.Fatalf("no limit under a run with none: %+v %+v", r, o)
	}
}

func TestS16_6_Budget_AUsdLimitOfTheRunNeedsAPricedProfileInTheChildToo(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, turnUsing(1, 1))
	e.seedLedger("tree1", 0, 1.5)
	e.asChild("tree1", "above", 1, "")
	r, o := e.ask("", "hi")
	if o.code != ExitConfig || !strings.Contains(r.Error, "has no price") {
		t.Fatalf("an unpriced call cannot slip under the run's USD limit: %+v %+v", r, o)
	}
	if llm.Hits() != 0 {
		t.Fatal("reached a model")
	}
}

func TestS16_6_Budget_ACallThatNamesARunWithNoLedgerStartsOneWithItsOwnLimits(t *testing.T) {
	e := newEnv(t)
	e.set("budget: {tokens: 5k}")
	e.mock("m", testkit.OpenAI, turnUsing(10, 5))
	e.asChild("tree7", "above", 1, "")
	r, o := e.ask("", "hi")
	if o.code != 0 || r.RunID != "tree7" {
		t.Fatalf("%+v %+v", r, o)
	}
	lines := e.ledgerLines("tree7")
	if lines[0] != `{"limits":{"tokens":5000,"usd":null}}` {
		t.Fatalf("there is nothing to inherit, so the call's own limits start the ledger: %v", lines)
	}
	if got := ledgerEntries(t, lines); len(got) != 1 || got[0].Parent != "above" {
		t.Fatalf("%+v", got)
	}
}

// --- the ledger can tell what one call and its children spent ---------------------------------

func TestS16_6_Ledger_UnderCountsACallAndEverythingItStarted(t *testing.T) {
	var st ledgerState
	st.note("top", "", 100, 0.1)
	st.note("a", "top", 200, 0.2)
	st.note("a", "top", 50, 0.05) // a second turn of the same call
	st.note("a1", "a", 400, 0.4)
	st.note("a1x", "a1", 800, 0.8)
	st.note("b", "top", 1600, 1.6)
	st.note("orphan", "gone", 3200, 3.2) // started by a call that never wrote a line
	for _, tc := range []struct {
		call string
		want int64
	}{
		{"top", 100 + 250 + 400 + 800 + 1600}, {"a", 250 + 400 + 800}, {"a1", 1200}, {"a1x", 800}, {"b", 1600},
		{"orphan", 3200}, {"gone", 3200}, {"never", 0},
	} {
		if got, _ := st.under(tc.call); got != tc.want {
			t.Errorf("under(%s) = %d, want %d", tc.call, got, tc.want)
		}
	}
	if _, usd := st.under("a"); usd < 1.44 || usd > 1.46 {
		t.Errorf("usd under a = %v", usd)
	}
}

func TestS16_6_Ledger_AMalformedChainOfCallsCannotLoopForever(t *testing.T) {
	var st ledgerState
	st.note("a", "b", 1, 0)
	st.note("b", "a", 2, 0)
	if got, _ := st.under("c"); got != 0 {
		t.Fatalf("%d", got)
	}
	if got, _ := st.under("a"); got != 3 {
		t.Fatalf("%d", got)
	}
}

func TestS16_6_Ledger_PeekReadsWithoutCreating(t *testing.T) {
	h := t.TempDir()
	l := openLedger(h, "nothing")
	st, err := l.peek()
	if err != nil || st.HasLimits || st.Tokens != 0 {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err := os.Stat(l.path); !os.IsNotExist(err) {
		t.Fatal("peek must not create the ledger")
	}
	if err := l.start(ledgerLimits{}); err != nil {
		t.Fatal(err)
	}
	if st, _ := l.peek(); !st.HasLimits || st.Limits.Tokens != nil {
		t.Fatalf("a ledger with no limits still has its limits line: %+v", st)
	}
}

// --- the skill (section 7) ---------------------------------------------------------------------

func TestS7_Skill_FrontmatterNamesTheSkillAndDescribesItOnOneLine(t *testing.T) {
	doc := embeddedSkill()
	if doc.Name != "askx" {
		t.Fatalf("name %q", doc.Name)
	}
	if doc.Description == "" || strings.Contains(doc.Description, "\n") || len(doc.Description) > 200 {
		t.Fatalf("it costs one line of context until needed: %q", doc.Description)
	}
	if !strings.Contains(doc.Body, "askx @") {
		t.Fatal("the skill teaches askx @agent")
	}
}

func TestS7_Skill_TeachesTheSurfaceThatExistsAndNothingThatWasRemoved(t *testing.T) {
	text := skillText
	for _, want := range []string{"askx @reviewer", "askx agent list", "--budget", "--approve", "--tools none", "--schema", "-o README.md",
		"NOT a sandbox", "exit 6", "Depth", "same budget"} {
		if !strings.Contains(text, want) {
			t.Errorf("the skill must mention %q", want)
		}
	}
	for _, gone := range []string{"--coretools", "profiles.yaml", "askx jev", "askx warm", "--max-cost", "--stream-json", "soul",
		"template", "--no-tools", "--no-bash", "--max-tokens-budget", "--full", "catalog", "token:", "style:"} {
		if strings.Contains(text, gone) {
			t.Errorf("the skill still mentions %q", gone)
		}
	}
}

func TestS7_Skill_EveryRunWithToolsIsGivenTheAskxSkillAsOneLine(t *testing.T) {
	for _, tools := range []string{ToolsStandard, ToolsFreehand, ToolsCode} {
		for _, wire := range testkit.Wires {
			t.Run(tools+"/"+string(wire), func(t *testing.T) {
				e := newEnv(t)
				llm := e.mock("m", wire, say("x"))
				r, o := e.ask("", "--tools", tools, "hi")
				if r.ExitCode == ExitConfig && (tools == ToolsFreehand || tools == ToolsCode) {
					t.Skipf("this machine cannot host the %s harness: %s", tools, r.Error)
				}
				if o.code != 0 {
					t.Fatalf("%+v %+v", r, o)
				}
				sys := llm.Last().System()
				line := "- **askx**: " + embeddedSkill().Description
				if strings.Count(sys, line) != 1 {
					t.Fatalf("the system prompt lists the skill on one line: %q", sys)
				}
				if strings.Contains(sys, "## When to use it") {
					t.Fatalf("only the one line, not the whole skill, until the model asks for it: %q", sys)
				}
				hasSkillTool := slices.Contains(llm.Last().ToolNames(), "skill")
				switch tools {
				case ToolsStandard:
					if !hasSkillTool {
						t.Fatalf("the model has a tool to load it: %v", llm.Last().ToolNames())
					}
				case ToolsFreehand: // bash and history only: the line says how to read the rest with bash
					if hasSkillTool || !strings.Contains(sys, "askx help composition") {
						t.Fatalf("freehand has no skill tool and the line points at bash: %v %q", llm.Last().ToolNames(), sys)
					}
				}
			})
		}
	}
}

func TestS7_Skill_ANoToolsRunGetsNoSkillBecauseItHasNoShell(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	if r, o := e.ask("", "--tools", "none", "hi"); o.code != 0 {
		t.Fatalf("%+v %+v", r, o)
	}
	if strings.Contains(llm.Last().System(), "askx") || len(llm.Last().ToolNames()) != 0 {
		t.Fatalf("a bare model cannot compose: %q %v", llm.Last().System(), llm.Last().ToolNames())
	}
}

func TestS7_Skill_LoadingItShowsTheTextAndTheAgentsVisibleFromHere(t *testing.T) {
	e := newEnv(t)
	e.globalAgent("reviewer", agentFile("does: text\ndescription: Review a diff for bugs", "x"))
	e.projectAgent("local", agentFile("does: text\ndescription: Summarize\n  the repo\tquickly", "x"))
	e.projectAgent("reviewer", agentFile("does: text\ndescription: The project reviewer", "x")) // shadows the global one
	e.globalAgent("broken", "not an agent")
	llm := e.mock("m", testkit.OpenAI, call("skill", map[string]any{"name": "askx"}), say("done"))
	if r, o := e.ask("", "hi"); o.code != 0 {
		t.Fatalf("%+v %+v", r, o)
	}
	got := llm.Last().ToolResults()[0].Content
	for _, want := range []string{"askx @reviewer", "## Agents you can call from here",
		"- `@local`: Summarize the repo quickly", "- `@reviewer`: The project reviewer"} {
		if !strings.Contains(got, want) {
			t.Errorf("the loaded skill must hold %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Review a diff for bugs") || strings.Contains(got, "broken") {
		t.Errorf("a shadowed or broken agent is not offered:\n%s", got)
	}
}

func TestS7_Skill_TheAgentListIsShortAndNamesTheRestByCommand(t *testing.T) {
	e := newEnv(t)
	var names []string
	for i := 0; i < maxSkillAgents+5; i++ {
		names = append(names, fmt.Sprintf("agent%02d", i))
		e.globalAgent(names[i], agentFile("does: text\ndescription: agent number "+fmt.Sprint(i), "x"))
	}
	llm := e.mock("m", testkit.OpenAI, call("skill", map[string]any{"name": "askx"}), say("done"))
	if r, o := e.ask("", "hi"); o.code != 0 {
		t.Fatalf("%+v %+v", r, o)
	}
	got := llm.Last().ToolResults()[0].Content
	sort.Strings(names)
	if !strings.Contains(got, "`@"+names[0]+"`") || strings.Contains(got, "`@"+names[len(names)-1]+"`") || !strings.Contains(got, "- and 5 more: askx agent list") {
		t.Fatalf("the list stops at %d and says how to see the rest:\n%s", maxSkillAgents, got)
	}
}

func TestS7_Skill_AnAgentDescriptionIsOneLineOfPlainText(t *testing.T) {
	got := oneLine("first\nsecond\x1b[31m red\t"+strings.Repeat("x", 300), 40)
	if strings.ContainsAny(got, "\n\t\x1b") || len([]rune(got)) > 40 || !strings.HasPrefix(got, "first second [31m red") {
		t.Fatalf("%q", got)
	}
}
