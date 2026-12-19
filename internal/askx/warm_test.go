package askx

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// Layer 2, the warm sessions of askx serve (docs/SPEC-NEXT.md sections 11 and 16.5). An ACP agent
// or a CLI that streams its input is started once for an askx session and serves that session's
// calls, one at a time. The mock processes of the kit log each prompt with the number it has in
// its process, so a count that goes on past 1 shows the process was reused.

// streamCLIProfile adds a text profile of provider cli whose command takes its messages as
// stream-json, as `claude -p --input-format stream-json` does.
func (e *env) streamCLIProfile(name string, s testkit.StreamCLIScript) {
	e.t.Helper()
	p := s.Proc(e.t)
	p.Args = []string{"--input-format", "stream-json"}
	e.profile(name, fmt.Sprintf("{does: text, provider: cli, %s}", procFlow(p)))
}

// promptsOf are the entries of a mock process's log that are one prompt each: those of an ACP
// agent and the messages of a stream CLI.
func promptsOf(t *testing.T, log string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, l := range testkit.ReadLog(t, log) {
		if l["type"] == "prompt" || (l["type"] == nil && l["n"] != nil) {
			out = append(out, l)
		}
	}
	return out
}

func numOf(m map[string]any, k string) float64 { v, _ := m[k].(float64); return v }

// varsOf reads the NAME=value lines of a call file as a mock process logged them.
func varsOf(text string) map[string]string {
	vars := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			vars[k] = v
		}
	}
	return vars
}

// waitFor polls until cond holds, and fails the test when it has not within d.
func waitFor(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("gave up waiting until %s", what)
}

func needProcesses(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("these tests look for a process by its ID")
	}
}

func acpTurns(answers ...string) []testkit.ACPReply {
	var turns []testkit.ACPReply
	for _, a := range answers {
		turns = append(turns, testkit.ACPReply{Chunks: []string{reply(a)}})
	}
	return turns
}

// --- the process stays up ----------------------------------------------------------------------

func TestS11_Warm_AnACPAgentStaysUpBetweenTheCallsOfOneSession(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "acp.ndjson")
	e.acpProfile("agent", testkit.ACPScript{Log: log, Turns: acpTurns("one", "two", "three")})
	s := e.serve()
	r1 := s.ask(map[string]any{"prompt": "first", "session": "w1"})
	r2 := s.ask(map[string]any{"prompt": "second", "session": "w1"})
	if r1.Answer != "one" || r2.Answer != "two" || r1.ExitCode != 0 || r2.ExitCode != 0 {
		t.Fatalf("%+v %+v", r1, r2)
	}
	ps := promptsOf(t, log)
	if len(ps) != 2 || numOf(ps[0], "n") != 1 || numOf(ps[1], "n") != 2 || ps[0]["pid"] != ps[1]["pid"] {
		t.Fatalf("the second call is the second prompt of the same process: %v", ps)
	}
	infos := s.pool.sessions()
	if len(infos) != 1 || infos[0].Calls != 2 || !infos[0].Alive || infos[0].Style != "acp" || infos[0].Profile != "agent" {
		t.Fatalf("%+v", infos)
	}
	// a call that did not come to the server starts a process of its own, as it always did
	if r, o := e.ask("", "--session", "w1", "third"); o.code != 0 || r.Answer != "one" {
		t.Fatalf("%+v %+v", r, o)
	}
	ps = promptsOf(t, log)
	if len(ps) != 3 || numOf(ps[2], "n") != 1 || ps[2]["pid"] == ps[0]["pid"] {
		t.Fatalf("a call of the command line never uses the server's process: %v", ps)
	}
	if s.pool.sessions()[0].Calls != 2 {
		t.Fatal("and does not count as a call of the server's session")
	}
}

func TestS11_Warm_EachSessionHasItsOwnProcessAndACallWithNoSessionHasNone(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "acp.ndjson")
	e.acpProfile("agent", testkit.ACPScript{Log: log, Turns: acpTurns("one", "two")})
	s := e.serve()
	for _, body := range []map[string]any{
		{"prompt": "a", "session": "s1"}, {"prompt": "b", "session": "s2"}, {"prompt": "c"},
	} {
		if r := s.ask(body); r.ExitCode != 0 {
			t.Fatalf("%v: %+v", body, r)
		}
	}
	ps := promptsOf(t, log)
	if len(ps) != 3 {
		t.Fatalf("%v", ps)
	}
	pids := map[any]bool{}
	for _, p := range ps {
		pids[p["pid"]] = true
		if numOf(p, "n") != 1 {
			t.Errorf("a conversation is the session's, so two sessions never share one process: %v", p)
		}
	}
	if len(pids) != 3 {
		t.Fatalf("three calls, three processes: %v", ps)
	}
	if infos := s.pool.sessions(); len(infos) != 2 {
		t.Fatalf("a call with no session leaves nothing to keep: %+v", infos)
	}
	if r := s.ask(map[string]any{"prompt": "d", "session": "s1"}); r.Answer != "two" {
		t.Fatalf("the first session went on in its own process: %+v", r)
	}
	if ps = promptsOf(t, log); numOf(ps[3], "n") != 2 || ps[3]["pid"] != ps[0]["pid"] {
		t.Fatalf("%v", ps)
	}
}

func TestS11_Warm_AStreamJSONCLIStaysUpToo(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "stream.ndjson")
	e.streamCLIProfile("stream", testkit.StreamCLIScript{Log: log, Replies: []string{reply("one"), reply("two")}})
	s := e.serve()
	r1 := s.ask(map[string]any{"prompt": "first", "session": "c1"})
	r2 := s.ask(map[string]any{"prompt": "second", "session": "c1"})
	if r1.Answer != "one" || r2.Answer != "two" {
		t.Fatalf("%+v %+v", r1, r2)
	}
	ps := promptsOf(t, log)
	if len(ps) != 2 || numOf(ps[0], "n") != 1 || numOf(ps[1], "n") != 2 || ps[0]["pid"] != ps[1]["pid"] {
		t.Fatalf("one process took both messages: %v", ps)
	}
	infos := s.pool.sessions()
	if len(infos) != 1 || infos[0].Style != "cli" || infos[0].Calls != 2 || float64(infos[0].PID) != numOf(ps[0], "pid") {
		t.Fatalf("%+v", infos)
	}
	// with no session the same profile runs once, as it does on the command line
	if r := s.ask(map[string]any{"prompt": "third"}); r.ExitCode != 0 || r.Answer != "one" {
		t.Fatalf("%+v", r)
	}
	if ps = promptsOf(t, log); len(ps) != 3 || ps[2]["pid"] == ps[0]["pid"] || len(s.pool.sessions()) != 1 {
		t.Fatalf("%v", ps)
	}
}

func TestS11_Warm_OnlyAnACPAgentOrAStreamingCLIIsKept(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "cli.ndjson")
	e.cliProfile("plain", testkit.CLIScript{Runs: []testkit.CLIReply{{Stdout: reply("from the cli") + "\n"}}, Log: log})
	s := e.serve()
	if r := s.ask(map[string]any{"prompt": "hi", "session": "k1"}); r.ExitCode != 0 || r.Answer != "from the cli" {
		t.Fatalf("%+v", r)
	}
	if r := s.ask(map[string]any{"prompt": "again", "session": "k1"}); r.ExitCode != 0 {
		t.Fatalf("%+v", r)
	}
	if len(s.pool.sessions()) != 0 || len(testkit.ReadLog(t, log)) != 2 {
		t.Fatalf("a CLI that does not stream is run once for each call: %v", s.pool.sessions())
	}
	e2 := newEnv(t)
	e2.mock("m", testkit.OpenAI, say("one"), say("two"))
	s2 := e2.serve()
	s2.ask(map[string]any{"prompt": "a", "session": "k2"})
	if r := s2.ask(map[string]any{"prompt": "b", "session": "k2"}); r.Answer != "two" || len(s2.pool.sessions()) != 0 {
		t.Fatalf("a provider over HTTP has nothing to keep warm: %+v", r)
	}
}

func TestS11_Warm_ASessionThatWasEditedDoesNotReuseTheProcess(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "acp.ndjson")
	e.acpProfile("agent", testkit.ACPScript{Log: log, Turns: acpTurns("one", "two", "three")})
	s := e.serve()
	s.ask(map[string]any{"prompt": "first", "session": "w1"})
	s.ask(map[string]any{"prompt": "second", "session": "w1"})
	if _, err := SessionRewind(e.home, "w1", "1", true); err != nil {
		t.Fatal(err)
	}
	s.ask(map[string]any{"prompt": "after the rewind", "session": "w1"})
	ps := promptsOf(t, log)
	if len(ps) != 3 || numOf(ps[2], "n") != 1 || ps[2]["pid"] == ps[0]["pid"] {
		t.Fatalf("a process that remembers the turns that were removed is not reused: %v", ps)
	}
}

// --- the variables of the call -----------------------------------------------------------------

func TestS11_Warm_TheProcessReadsTheVariablesOfTheCallFromAFileThatIsRewrittenForEachCall(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "acp.ndjson")
	names := []string{envHome, envCallFile, envRunID, envParentID}
	e.acpProfile("agent", testkit.ACPScript{Log: log, Turns: acpTurns("one", "two", "three"), Env: names, Files: []string{envCallFile}})
	s := e.serve()
	r1 := s.ask(map[string]any{"prompt": "first", "session": "w1"})
	r2 := s.ask(map[string]any{"prompt": "second", "session": "w1"})
	ps := promptsOf(t, log)
	if len(ps) != 2 {
		t.Fatalf("%v", ps)
	}
	file := ""
	for i, r := range []*Result{r1, r2} {
		env, _ := ps[i]["env"].(map[string]any)
		files, _ := ps[i]["files"].(map[string]any)
		file, _ = env[envCallFile].(string)
		if env[envHome] != e.home || filepath.Dir(file) != filepath.Join(e.home, "warm") || !strings.HasSuffix(file, ".call") {
			t.Errorf("a process started for a call is told its home and the file to read: %v", env)
		}
		if env[envRunID] != "" || env[envParentID] != "" {
			t.Errorf("it is started before its calls, so it has no run of its own: %v", env)
		}
		vars := varsOf(fmt.Sprint(files[envCallFile]))
		if vars[envRunID] != r.RunID || vars[envParentID] != r.CallID || vars[envDepth] != "1" || vars[envApprove] != ApproveDeny || vars[envHome] != e.home {
			t.Errorf("call %d: the file holds the variables of that call, %s and %s: %v", i+1, r.RunID, r.CallID, vars)
		}
	}
	if r1.RunID == r2.RunID {
		t.Fatal("two calls are two runs")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("a call file is removed when its call ends: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(e.home, "warm")); len(entries) != 0 {
		t.Fatalf("no call file is left behind: %v", entries)
	}
	// a process a call starts for itself is given the variables directly, and no file
	r3, _ := e.ask("", "--session", "w1", "third")
	env, _ := promptsOf(t, log)[2]["env"].(map[string]any)
	if env[envRunID] != r3.RunID || env[envParentID] != r3.CallID || env[envCallFile] != "" {
		t.Fatalf("%v", env)
	}
}

func TestS11_Warm_AStreamingCLIIsGivenTheCallFileToo(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "stream.ndjson")
	e.streamCLIProfile("stream", testkit.StreamCLIScript{Log: log, Replies: []string{reply("one")}, Env: []string{envHome, envCallFile}, Files: []string{envCallFile}})
	s := e.serve()
	r := s.ask(map[string]any{"prompt": "first", "session": "c1"})
	ps := promptsOf(t, log)
	if r.ExitCode != 0 || len(ps) != 1 {
		t.Fatalf("%+v %v", r, ps)
	}
	env, _ := ps[0]["env"].(map[string]any)
	files, _ := ps[0]["files"].(map[string]any)
	vars := varsOf(fmt.Sprint(files[envCallFile]))
	if env[envHome] != e.home || vars[envRunID] != r.RunID || vars[envParentID] != r.CallID {
		t.Fatalf("%v %v", env, vars)
	}
}

func TestS11_Warm_TheCallsOfOneSessionTakeTurns(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "acp.ndjson")
	slow := testkit.ACPReply{Chunks: []string{reply("ok")}, DelayMS: 80}
	e.acpProfile("agent", testkit.ACPScript{Log: log, Turns: []testkit.ACPReply{slow}, Files: []string{envCallFile}})
	s := e.serve()
	const calls = 4
	results := make([]*Result, calls)
	var wg sync.WaitGroup
	for i := 0; i < calls; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a := s.post("/v1/ask", map[string]any{"prompt": fmt.Sprintf("call-%d", i), "session": "busy"})
			results[i] = a.result(t)
		}()
	}
	wg.Wait()
	ps := promptsOf(t, log)
	if len(ps) != calls {
		t.Fatalf("%v", ps)
	}
	for k := 0; k < calls; k++ {
		if results[k].ExitCode != 0 || results[k].Answer != "ok" {
			t.Fatalf("call %d: %+v", k, results[k])
		}
	}
	seen := map[float64]bool{}
	for _, p := range ps {
		seen[numOf(p, "n")] = true
		if p["pid"] != ps[0]["pid"] {
			t.Errorf("one process served them all: %v", ps)
		}
		// the call a prompt belongs to is the one named last in it (a session's earlier turns come
		// first); while it is served the file holds that call's variables and not another's
		text := fmt.Sprint(p["text"])
		files, _ := p["files"].(map[string]any)
		vars := varsOf(fmt.Sprint(files[envCallFile]))
		owner, at := -1, -1
		for k := 0; k < calls; k++ {
			if i := strings.LastIndex(text, fmt.Sprintf("call-%d", k)); i > at {
				owner, at = k, i
			}
		}
		if owner < 0 {
			t.Errorf("a prompt of no call: %q", text)
		} else if vars[envParentID] != results[owner].CallID || vars[envRunID] != results[owner].RunID {
			t.Errorf("the prompt of call-%d was served while the file held %v, not %s", owner, vars, results[owner].CallID)
		}
	}
	if len(seen) != calls {
		t.Fatalf("the prompts were taken one after the other: %v", ps)
	}
	if infos := s.pool.sessions(); len(infos) != 1 || infos[0].Calls != calls {
		t.Fatalf("%+v", infos)
	}
}

// --- the process goes away ---------------------------------------------------------------------

func TestS11_Warm_AnIdleSessionIsClosedAfterItsTimeToLive(t *testing.T) {
	needProcesses(t)
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "acp.ndjson")
	e.acpProfile("agent", testkit.ACPScript{Log: log, Turns: acpTurns("one", "two")})
	s := e.serveFor(150 * time.Millisecond)
	s.ask(map[string]any{"prompt": "first", "session": "w1"})
	first := promptsOf(t, log)[0]
	if len(s.pool.sessions()) != 1 {
		t.Fatal("a call leaves its session warm")
	}
	waitFor(t, 10*time.Second, "the idle session is closed", func() bool { return len(s.pool.sessions()) == 0 })
	waitFor(t, 10*time.Second, "its process has ended", func() bool { return !processAlive(int(numOf(first, "pid"))) })
	if r := s.ask(map[string]any{"prompt": "second", "session": "w1"}); r.Answer != "one" {
		t.Fatalf("%+v", r)
	}
	ps := promptsOf(t, log)
	if numOf(ps[1], "n") != 1 || ps[1]["pid"] == first["pid"] {
		t.Fatalf("after its time to live the session starts a new process: %v", ps)
	}
}

func TestS11_Warm_ASessionInUseIsNotIdleHoweverLongTheCallTakes(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "acp.ndjson")
	e.acpProfile("agent", testkit.ACPScript{Log: log, Turns: []testkit.ACPReply{{Chunks: []string{reply("slow")}, DelayMS: 500}, {Chunks: []string{reply("again")}}}})
	s := e.serveFor(100 * time.Millisecond)
	if r := s.ask(map[string]any{"prompt": "first", "session": "w1"}); r.ExitCode != 0 || r.Answer != "slow" {
		t.Fatalf("a call that takes five times the time to live is not cut off: %+v", r)
	}
	if r := s.ask(map[string]any{"prompt": "second", "session": "w1"}); r.Answer != "again" {
		t.Fatalf("%+v", r)
	}
	if ps := promptsOf(t, log); len(ps) != 2 || numOf(ps[1], "n") != 2 {
		t.Fatalf("the process lived through the first call, and the second was quick enough to find it: %v", ps)
	}
}

func TestS11_Warm_ACallThatFailsClosesItsProcess(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "stream.ndjson")
	e.streamCLIProfile("stream", testkit.StreamCLIScript{Log: log, Replies: []string{reply("one")}, ExitAt: 2, Files: []string{envCallFile}})
	s := e.serve()
	if r := s.ask(map[string]any{"prompt": "first", "session": "c1"}); r.ExitCode != 0 || r.Answer != "one" {
		t.Fatalf("%+v", r)
	}
	r := s.ask(map[string]any{"prompt": "second", "session": "c1"})
	if r.ExitCode != ExitError || r.Error == "" {
		t.Fatalf("the process left without an answer: %+v", r)
	}
	if infos := s.pool.sessions(); len(infos) != 0 {
		t.Fatalf("a session whose call failed is not kept: %+v", infos)
	}
	if entries, _ := os.ReadDir(filepath.Join(e.home, "warm")); len(entries) != 0 {
		t.Fatalf("and leaves no call file: %v", entries)
	}
	if r := s.ask(map[string]any{"prompt": "third", "session": "c1"}); r.ExitCode != 0 || r.Answer != "one" {
		t.Fatalf("the next call starts a new process: %+v", r)
	}
	ps := promptsOf(t, log)
	if len(ps) != 3 || numOf(ps[2], "n") != 1 || ps[2]["pid"] == ps[0]["pid"] {
		t.Fatalf("%v", ps)
	}
}

func TestS11_Warm_ACallThatIsCancelledClosesItsProcess(t *testing.T) {
	needProcesses(t)
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "acp.ndjson")
	e.acpProfile("agent", testkit.ACPScript{Log: log, Turns: []testkit.ACPReply{{Chunks: []string{reply("one")}}, {Hang: true}, {Chunks: []string{reply("three")}}}})
	s := e.serve()
	if r := s.ask(map[string]any{"prompt": "first", "session": "w1"}); r.ExitCode != 0 {
		t.Fatalf("%+v", r)
	}
	// the caller of the second call gives up while the agent is in the middle of its turn
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", s.url+"/v1/ask", strings.NewReader(`{"prompt":"second","session":"w1"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+serveToken)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
		t.Fatal("the call hangs, so the caller gives up")
	}
	waitFor(t, 15*time.Second, "the session of the cancelled call is closed", func() bool { return len(s.pool.sessions()) == 0 })
	hung := promptsOf(t, log)[1]
	waitFor(t, 15*time.Second, "its process has ended", func() bool { return !processAlive(int(numOf(hung, "pid"))) })
	if r := s.ask(map[string]any{"prompt": "third", "session": "w1"}); r.ExitCode != 0 || r.Answer != "one" {
		t.Fatalf("the next call starts a new process: %+v", r)
	}
	if ps := promptsOf(t, log); len(ps) != 3 || numOf(ps[2], "n") != 1 || ps[2]["pid"] == ps[0]["pid"] {
		t.Fatalf("a process that was in the middle of a turn would hand the next call a conversation that is not where it thinks: %v", ps)
	}
}

func TestS11_Warm_StoppingTheServerClosesEveryProcess(t *testing.T) {
	needProcesses(t)
	e := newEnv(t)
	acpLog := filepath.Join(t.TempDir(), "acp.ndjson")
	cliLog := filepath.Join(t.TempDir(), "stream.ndjson")
	e.acpProfile("agent", testkit.ACPScript{Log: acpLog, Turns: acpTurns("one")})
	e.streamCLIProfile("stream", testkit.StreamCLIScript{Log: cliLog, Replies: []string{reply("one")}})
	t.Setenv("ASKX_SERVE_TOKEN", serveToken)
	e.vars["ASKX_SERVE_TOKEN"] = serveToken
	rs := e.startServe("--addr", "127.0.0.1:0")
	for _, profile := range []string{"agent", "stream"} {
		if r := rs.ask(map[string]any{"prompt": "hi", "profile": profile, "session": "w-" + profile}); r.ExitCode != 0 {
			t.Fatalf("%s: %+v", profile, r)
		}
	}
	pids := []int{int(numOf(promptsOf(t, acpLog)[0], "pid")), int(numOf(promptsOf(t, cliLog)[0], "pid"))}
	for _, pid := range pids {
		if !processAlive(pid) {
			t.Fatalf("process %d is not up while the server runs", pid)
		}
	}
	if code := rs.stop(); code != ExitOK {
		t.Fatalf("%d: %s", code, rs.stderr.String())
	}
	for _, pid := range pids {
		waitFor(t, 15*time.Second, fmt.Sprintf("process %d has ended", pid), func() bool { return !processAlive(pid) })
	}
	if entries, _ := os.ReadDir(filepath.Join(e.home, "warm")); len(entries) != 0 {
		t.Fatalf("a stopped server leaves no call file: %v", entries)
	}
}

func TestS11_Warm_AStoppedPoolTakesNoMoreCalls(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "acp.ndjson")
	e.acpProfile("agent", testkit.ACPScript{Log: log, Turns: acpTurns("one")})
	s := e.serve()
	s.pool.close()
	r := s.ask(map[string]any{"prompt": "hi", "session": "w1"})
	if r.ExitCode != ExitError || !strings.Contains(r.Error, "stopping") {
		t.Fatalf("%+v", r)
	}
	if len(promptsOf(t, log)) != 0 {
		t.Fatal("no process was started")
	}
	s.pool.close() // closing twice is harmless
}

// --- ASKX_CALL_FILE: what a call made from a warm process reads --------------------------------

// warmChild makes the next runs of e look like calls made by a process askx serve keeps warm: it
// has ASKX_CALL_FILE, and no run of its own. It returns the call file.
func (e *env) warmChild(vars ...string) string {
	e.t.Helper()
	path := callFilePath(e.home, "k-"+filepath.Base(e.home))
	if err := writeCallFile(path, vars); err != nil {
		e.t.Fatal(err)
	}
	e.vars[envCallFile] = path
	return path
}

func TestS16_5_Env_ACallFileMakesACallAChildOfTheCallItNames(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("ok"))
	e.warmChild(envRunID+"=tree7", envParentID+"=parent7", envDepth+"=1", envApprove+"=deny", envHome+"="+e.home)
	r, o := e.ask("", "hi")
	if o.code != 0 || r.RunID != "tree7" {
		t.Fatalf("a call that finds the file joins the run it names: %+v %+v", r, o)
	}
	if rec := e.lastAudit(); rec.RunID != "tree7" || rec.ParentID != "parent7" || rec.Depth != 1 || rec.Approve != ApproveDeny {
		t.Fatalf("%+v", rec)
	}
	if lines := e.ledgerLines("tree7"); len(lines) < 2 {
		t.Fatalf("it is counted in the ledger of that run: %v", lines)
	}
}

func TestS16_5_Env_TheModeOfTheCallFileMayOnlyBeTightened(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("ok"))
	e.warmChild(envRunID+"=tree7", envParentID+"=parent7", envDepth+"=1", envApprove+"=deny")
	if r, o := e.ask("", "--approve", "bypass", "hi"); o.code != ExitConfig || !strings.Contains(r.Error, "loosen") {
		t.Fatalf("a call made from a warm process may not loosen the mode of the call it belongs to: %+v %+v", r, o)
	}
	if r, o := e.ask("", "--approve", "deny", "hi"); o.code != 0 {
		t.Fatalf("%+v %+v", r, o)
	}
}

func TestS16_5_Env_ACallFileIsHeldToTheDepthLimit(t *testing.T) {
	e := newEnv(t)
	e.set("depth: 2")
	llm := e.mock("m", testkit.OpenAI, say("ok"))
	e.warmChild(envRunID+"=tree7", envParentID+"=parent7", envDepth+"=2")
	if r, o := e.ask("", "hi"); o.code != ExitIncomplete || llm.Hits() != 0 {
		t.Fatalf("depth 2 is at the limit of 2: %+v %+v", r, o)
	}
}

func TestS16_5_Env_ARunIDInTheEnvironmentIsReadBeforeACallFile(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("ok"))
	e.warmChild(envRunID+"=fromfile", envParentID+"=pfile", envDepth+"=1")
	e.asChild("fromenv", "penv", 1, "")
	r, o := e.ask("", "hi")
	if o.code != 0 || r.RunID != "fromenv" {
		t.Fatalf("a process that has a run of its own has no use for the file: %+v %+v", r, o)
	}
	if rec := e.lastAudit(); rec.ParentID != "penv" {
		t.Fatalf("%+v", rec)
	}
}

func TestS16_5_Env_ACallFileThatIsNotOneAskxServeMadeIsRefused(t *testing.T) {
	good := []string{envRunID + "=tree7", envParentID + "=parent7", envDepth + "=1"}
	for _, c := range []struct {
		name  string
		setup func(e *env) string // the value of ASKX_CALL_FILE
		want  string
	}{
		{"a file that is not there: the process is between calls", func(e *env) string {
			p := e.warmChild(good...)
			os.Remove(p)
			return p
		}, "not serving a call"},
		{"a file somewhere else", func(e *env) string {
			p := filepath.Join(t.TempDir(), "x.call")
			writeCallFile(p, good)
			return p
		}, "not a call file askx serve made"},
		{"a file of the warm directory that is not a call file", func(e *env) string {
			p := filepath.Join(e.home, "warm", "x.txt")
			writeCallFile(p, good)
			return p
		}, "not a call file askx serve made"},
		{"a file in a directory under the warm directory", func(e *env) string {
			p := filepath.Join(e.home, "warm", "sub", "x.call")
			writeCallFile(p, good)
			return p
		}, "not a call file askx serve made"},
		{"a path that climbs out of the warm directory", func(e *env) string {
			p := filepath.Join(e.home, "warm", "..", "x.call")
			writeCallFile(filepath.Join(e.home, "x.call"), good)
			return p
		}, "not a call file askx serve made"},
		{"a file that is too large", func(e *env) string {
			p := callFilePath(e.home, "big")
			writeCallFile(p, append(good, "PAD="+strings.Repeat("x", 5000)))
			return p
		}, "too large"},
		{"a run that is not an ID askx made", func(e *env) string {
			return e.warmChild(envRunID+"=../escape", envDepth+"=1")
		}, envRunID},
		{"a depth that is not a number", func(e *env) string {
			return e.warmChild(envRunID+"=tree7", envDepth+"=deep")
		}, envDepth},
		{"a mode that does not exist", func(e *env) string {
			return e.warmChild(envRunID+"=tree7", envApprove+"=yolo")
		}, envApprove},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			llm := e.mock("m", testkit.OpenAI, say("ok"))
			e.vars[envCallFile] = c.setup(e)
			r, o := e.ask("", "hi")
			if o.code != ExitConfig || !strings.Contains(r.Error, c.want) || llm.Hits() != 0 {
				t.Fatalf("a call that cannot say which run it belongs to is refused, not run as a top call outside every budget: %+v %+v", r, o)
			}
			if strings.Contains(r.Error, "tree7") && c.name != "a depth that is not a number" {
				t.Logf("error: %s", r.Error)
			}
		})
	}
}

func TestS16_5_Env_ACallFileWithNoRunIsNotAChild(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("ok"))
	e.warmChild() // an empty file: a process that was started and is not serving a call yet
	r, o := e.ask("", "hi")
	if o.code != 0 || r.RunID == "" || r.RunID == "tree7" {
		t.Fatalf("%+v %+v", r, o)
	}
	if rec := e.lastAudit(); rec.Depth != 0 || rec.ParentID != "" {
		t.Fatalf("a file that names no run makes a call a top call: %+v", rec)
	}
}

// the call file is a unit too: what is written is what is read, whole or not at all
func TestS16_5_Env_ACallFileIsReplacedWholeAndReadBack(t *testing.T) {
	h := t.TempDir()
	path := callFilePath(h, "key")
	if err := writeCallFile(path, []string{"A=1", "B=two"}); err != nil {
		t.Fatal(err)
	}
	if err := writeCallFile(path, []string{"C=3"}); err != nil {
		t.Fatal(err)
	}
	got, err := readCallFile(h, path)
	if err != nil || len(got) != 1 || got["C"] != "3" {
		t.Fatalf("%v %v", got, err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 && runtime.GOOS != "windows" {
		t.Fatalf("a call file is private: %v %v", fi, err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Fatalf("no temporary file is left: %v", entries)
	}
}
