package askx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// End to end (spec section 18): the real binary, a throwaway home, no terminal, and mock
// providers. Nothing here runs in process: every call is a process of its own, the way a user
// or a script would start it.

// e2eWorld is one home, one workdir and the binary that runs in them.
type e2eWorld struct {
	t     *testing.T
	bin   string
	home  string
	work  string
	env   []string
	limit time.Duration // how long one call may take; 0 is 60s
}

type e2eRan struct {
	stdout, stderr string
	code           int
}

// obj is stdout as the result object.
func (r e2eRan) obj(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &m); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\nstdout: %s\nstderr: %s", err, r.stdout, r.stderr)
	}
	return m
}

func (w *e2eWorld) cmd(args ...string) *exec.Cmd {
	cmd := exec.Command(w.bin, args...)
	cmd.Dir = w.work
	cmd.Env = w.env
	cmd.Stdin = nil // the null device
	return cmd
}

// run starts askx, waits for it and returns what it printed and its exit code.
func (w *e2eWorld) run(args ...string) e2eRan {
	w.t.Helper()
	cmd := w.cmd(args...)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		w.t.Fatal(err)
	}
	go func() { done <- cmd.Wait() }()
	code := 0
	limit := 60 * time.Second
	if w.limit > 0 {
		limit = w.limit
	}
	select {
	case err := <-done:
		if err != nil {
			var ee *exec.ExitError
			if !errors.As(err, &ee) {
				w.t.Fatal(err)
			}
			code = ee.ExitCode()
		}
	case <-time.After(limit):
		cmd.Process.Kill()
		<-done
		w.t.Fatalf("askx %v did not end in %s\nstdout: %s\nstderr: %s", args, limit, so.String(), se.String())
	}
	return e2eRan{so.String(), se.String(), code}
}

// want fails unless the call ended with code.
func (w *e2eWorld) want(code int, args ...string) e2eRan {
	w.t.Helper()
	r := w.run(args...)
	if r.code != code {
		w.t.Fatalf("askx %v: exit %d, want %d\nstdout: %s\nstderr: %s", args, r.code, code, r.stdout, r.stderr)
	}
	return r
}

func (w *e2eWorld) put(path, text string) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

// e2eBash is a model turn that runs one shell command.
func e2eBash(command string) testkit.Turn {
	return testkit.Turn{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": command}}}}
}

// e2eReply scripts the model by what the request carries: a marker in the prompt picks the flow,
// and the tool results it holds say how far the flow is.
func e2eReply(outside string) func(testkit.Request) testkit.Turn {
	return func(req testkit.Request) testkit.Turn {
		raw, _ := json.Marshal(req.Body["messages"])
		body := string(raw)
		results := req.ToolResults()
		has := func(s string) bool { return strings.Contains(body, s) }
		switch {
		case has("E2E-SCHEMA"):
			return testkit.Turn{Text: `{"name":"askx","count":3}`}
		case has("E2E-TOOL"), has("E2E-BUDGET"):
			if len(results) == 0 {
				return e2eBash("echo hi-from-bash")
			}
			return testkit.Turn{Text: "the shell said: " + strings.TrimSpace(results[len(results)-1].Content)}
		case has("E2E-DENY"):
			if len(results) == 0 {
				return e2eBash("sudo -n true")
			}
			return testkit.Turn{Text: "the model's own account of it"}
		case has("E2E-APPROVE"):
			if len(results) == 0 {
				return testkit.Turn{Calls: []testkit.Call{{Name: "edit", Args: map[string]any{"path": outside, "oldString": "before", "newString": "after"}}}}
			}
			return testkit.Turn{Text: "changed"}
		case has("E2E-NEST"):
			if len(results) == 0 {
				return e2eBash("askx @child kid-question")
			}
			return testkit.Turn{Text: "the child said: " + strings.TrimSpace(results[len(results)-1].Content)}
		case has("kid-question"):
			return testkit.Turn{Text: "CHILD-ANSWER"}
		case strings.Contains(req.System(), "PIRATE-AGENT"):
			return testkit.Turn{Text: "arr"}
		}
		return testkit.Turn{Text: "plain answer"}
	}
}

func e2eFreeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func e2eNum(m map[string]any, key string) float64 { f, _ := m[key].(float64); return f }

func TestS18_E2E_TheBinaryAsAUserDrivesIt(t *testing.T) {
	needShell(t)
	bin := askxBinary(t)
	w := &e2eWorld{t: t, bin: bin, home: t.TempDir(), work: t.TempDir()}
	outside := filepath.Join(t.TempDir(), "o.txt")
	w.put(outside, "before")

	llm := testkit.NewLLMFunc(t, testkit.OpenAI, e2eReply(outside))
	claude := testkit.NewLLM(t, testkit.Anthropic, testkit.Turn{Text: "from the anthropic wire"})
	classifier := testkit.NewClassifierServer(t, func(r testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		raw, _ := json.Marshal(r)
		p := 0.03
		if strings.Contains(string(raw), "E2E-YES") {
			p = 0.97
		}
		out := map[string]testkit.Answer{}
		for name, q := range r.Questions {
			if crit, _ := q["criteria"].(map[string]any); q["type"] == "choice" && len(crit) > 0 {
				probs := map[string]float64{}
				for opt := range crit {
					probs[opt] = 0.1 / float64(len(crit))
				}
				probs["green"] += 0.9
				out[name] = testkit.Choice("green", probs, 0.9)
				continue
			}
			out[name] = testkit.Noul(p)
		}
		return out, 0
	})

	w.put(filepath.Join(w.home, "askx.yaml"), fmt.Sprintf(`defaults: {text: m, decision: g}
profiles:
  m: {does: text, provider: openai, url: %s, model: mock-small}
  a: {does: text, provider: anthropic, url: %s, model: mock-small}
  g: {does: decision, provider: custom, url: %s, model: mock-classifier, key_env: ASKX_E2E_DECIDE_KEY}
  c: {does: text, provider: cli, %s}
  n: {does: text, provider: acp, %s}
`, llm.URL(), claude.URL(), classifier.URL(),
		procFlow(testkit.CLIScript{Runs: []testkit.CLIReply{{Stdout: reply("from the cli") + "\n"}}}.Proc(t)),
		procFlow(testkit.ACPScript{NoModes: true, Turns: []testkit.ACPReply{{Chunks: []string{reply("hello without modes")}}}}.Proc(t))))
	w.put(filepath.Join(w.home, "agents", "pirate.md"),
		"---\ndoes: text\ndescription: Answer as a pirate\ntools: none\n---\nPIRATE-AGENT: answer as a pirate.\n")
	w.put(filepath.Join(w.home, "agents", "child.md"),
		"---\ndoes: text\ndescription: The child of a nested call\ntools: none\n---\nYou are the child.\n")

	// The environment of a user: no askx variable of an outer run, the binary on PATH.
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "ASKX_") || k == "HOME" || k == "PATH" {
			continue
		}
		w.env = append(w.env, kv)
	}
	w.env = append(w.env, "ASKX_HOME="+w.home, "HOME="+w.home,
		"PATH="+filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"),
		"ASKX_E2E_DECIDE_KEY=dummy", "ASKX_SERVE_TOKEN=e2e-token")

	t.Run("plain answer", func(t *testing.T) {
		r := w.want(ExitOK, "--tools", "none", "say", "something")
		if strings.TrimSpace(r.stdout) != "plain answer" {
			t.Fatalf("stdout is the answer and nothing else: %q (stderr %q)", r.stdout, r.stderr)
		}
		r = w.want(ExitOK, "-p", "a", "--tools", "none", "say", "something")
		if strings.TrimSpace(r.stdout) != "from the anthropic wire" || claude.Hits() != 1 {
			t.Fatalf("the anthropic profile answers: %q, %d hits", r.stdout, claude.Hits())
		}
	})

	t.Run("json object", func(t *testing.T) {
		m := w.want(ExitOK, "--json", "--tools", "none", "say", "something").obj(t)
		if m["status"] != "ok" || m["answer"] != "plain answer" || m["type"] != "text" || m["profile"] != "m" ||
			m["model"] != "mock-small" || e2eNum(m, "exit_code") != 0 || e2eNum(m, "turns") != 1 || m["run_id"] == "" || m["call_id"] == "" {
			t.Fatalf("%v", m)
		}
		u, _ := m["usage"].(map[string]any)
		if e2eNum(u, "in") != 10 || e2eNum(u, "out") != 5 || e2eNum(u, "total") != 15 || u["estimated"] != false {
			t.Fatalf("usage is what the provider reported: %v", u)
		}
	})

	t.Run("schema", func(t *testing.T) {
		schema := `{"type":"object","required":["name","count"],"properties":{"name":{"type":"string"},"count":{"type":"integer"}}}`
		m := w.want(ExitOK, "--json", "--tools", "none", "--schema", schema, "E2E-SCHEMA").obj(t)
		d, _ := m["data"].(map[string]any)
		if d["name"] != "askx" || e2eNum(d, "count") != 3 {
			t.Fatalf("data holds the parsed value: %v", m)
		}
	})

	t.Run("agent", func(t *testing.T) {
		m := w.want(ExitOK, "--json", "@pirate", "hello").obj(t)
		if m["agent"] != "pirate" || m["answer"] != "arr" {
			t.Fatalf("%v", m)
		}
		if sys := llm.Last().System(); !strings.Contains(sys, "PIRATE-AGENT") {
			t.Fatalf("the body of the agent is the system prompt: %q", sys)
		}
		if out := w.want(ExitOK, "agent", "list").stdout; !strings.Contains(out, "pirate") || !strings.Contains(out, "child") {
			t.Fatalf("agent list: %q", out)
		}
	})

	t.Run("tool call", func(t *testing.T) {
		m := w.want(ExitOK, "--json", "E2E-TOOL").obj(t)
		if m["answer"] != "the shell said: hi-from-bash" || e2eNum(m, "turns") != 2 {
			t.Fatalf("the model sees what its command printed: %v", m)
		}
		calls, _ := m["tool_calls"].([]any)
		if len(calls) != 1 {
			t.Fatalf("one tool call: %v", m)
		}
		if c, _ := calls[0].(map[string]any); c["name"] != "bash" || c["ok"] != true || c["decision"] != "allow" {
			t.Fatalf("%v", c)
		}
	})

	t.Run("budget", func(t *testing.T) {
		m := w.want(ExitIncomplete, "--json", "--budget", "12", "E2E-BUDGET").obj(t)
		u, _ := m["usage"].(map[string]any)
		if e2eNum(m, "exit_code") != float64(ExitIncomplete) || m["status"] == "ok" || e2eNum(u, "total") < 12 {
			t.Fatalf("a limit stops the run and keeps the usage so far: %v", m)
		}
	})

	t.Run("deny list", func(t *testing.T) {
		m := w.want(ExitDenied, "--json", "--approve", "bypass", "E2E-DENY").obj(t)
		if m["status"] != "denied" || strings.Contains(fmt.Sprint(m["answer"]), "own account") {
			t.Fatalf("a refused command ends the run, in bypass too: %v", m)
		}
		calls, _ := m["tool_calls"].([]any)
		if len(calls) != 1 {
			t.Fatalf("%v", m)
		}
		if c, _ := calls[0].(map[string]any); c["name"] != "bash" || c["decision"] != "deny" || c["ok"] != false {
			t.Fatalf("%v", c)
		}
	})

	t.Run("approve by session", func(t *testing.T) {
		r := w.want(ExitPending, "--approve", "ask", "--session", "e2e", "E2E-APPROVE")
		m := r.obj(t) // printed without --json
		p, _ := m["pending"].(map[string]any)
		id, _ := p["id"].(string)
		if m["status"] != "pending" || id == "" {
			t.Fatalf("%v", m)
		}
		if b, _ := os.ReadFile(outside); string(b) != "before" {
			t.Fatalf("nothing is written before the approval: %q", b)
		}
		if _, err := os.Stat(filepath.Join(w.home, "sessions", "e2e.pending.json")); err != nil {
			t.Fatalf("the request is kept: %v", err)
		}
		w.want(ExitUsage, "session", "approve", "e2e", "not-the-id")
		got := w.want(ExitOK, "session", "approve", "e2e", id)
		if b, _ := os.ReadFile(outside); string(b) != "after" {
			t.Fatalf("the approved call ran: %q\n%s\n%s", b, got.stdout, got.stderr)
		}
		if !strings.Contains(got.stdout, "changed") {
			t.Fatalf("the run carried on to its answer: %q", got.stdout)
		}
	})

	t.Run("decide", func(t *testing.T) {
		m := w.want(ExitOK, "decide", "--json", "E2E-YES is this fine?").obj(t)
		d, _ := m["data"].(map[string]any)
		if m["answer"] != "yes" || m["type"] != "decision" || d["answer"] != "yes" || d["calibrated"] != true {
			t.Fatalf("%v", m)
		}
		r := w.want(ExitNo, "decide", "is this fine?")
		if strings.TrimSpace(r.stdout) != "no" {
			t.Fatalf("%q", r.stdout)
		}
		if n := len(classifier.Calls()); n != 2 {
			t.Fatalf("the classifier was asked twice, not %d times", n)
		}
	})

	t.Run("nested call", func(t *testing.T) {
		m := w.want(ExitOK, "--json", "E2E-NEST").obj(t)
		if m["answer"] != "the child said: CHILD-ANSWER" {
			t.Fatalf("the parent sees the answer of the child: %v", m)
		}
		run, _ := m["run_id"].(string)
		out := w.want(ExitOK, "audit", "show", run, "--json").stdout
		if n := strings.Count(out, `"call_id"`); n != 2 {
			t.Fatalf("one run, two records, not %d:\n%s", n, out)
		}
		if strings.Count(out, `"run_id":"`+run+`"`)+strings.Count(out, `"run_id": "`+run+`"`) < 1 ||
			!strings.Contains(out, `"child"`) || !strings.Contains(out, m["call_id"].(string)) {
			t.Fatalf("the child belongs to the run of its parent:\n%s", out)
		}
		last := w.want(ExitOK, "audit", "--json").stdout
		if !strings.Contains(last, run) || strings.Count(last, `"call_id"`) != 2 {
			t.Fatalf("askx audit shows the last run with both calls:\n%s", last)
		}
	})

	t.Run("serve", func(t *testing.T) {
		addr := e2eFreeAddr(t)
		cmd := w.cmd("serve", "--addr", addr)
		var se bytes.Buffer
		cmd.Stderr = &se
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		exited := make(chan error, 1)
		go func() { exited <- cmd.Wait() }()
		stopped := false
		defer func() {
			if !stopped {
				cmd.Process.Kill()
				<-exited
			}
		}()
		base := "http://" + addr
		post := func(token string) (int, string) {
			req, _ := http.NewRequest("POST", base+"/v1/ask", strings.NewReader(`{"prompt":"say something","tools":"none"}`))
			req.Header.Set("Content-Type", "application/json")
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return 0, err.Error()
			}
			defer resp.Body.Close()
			b, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, string(b)
		}
		deadline := time.Now().Add(15 * time.Second)
		code, body := 0, ""
		for {
			if code, body = post(""); code != 0 {
				break
			}
			select {
			case err := <-exited:
				stopped = true
				t.Fatalf("askx serve ended early: %v\n%s", err, se.String())
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("askx serve never listened on %s: %s\n%s", addr, body, se.String())
			}
			time.Sleep(25 * time.Millisecond)
		}
		if code != http.StatusUnauthorized {
			t.Fatalf("no token: %d %s", code, body)
		}
		if code, body = post("wrong"); code != http.StatusUnauthorized {
			t.Fatalf("a wrong token: %d %s", code, body)
		}
		code, body = post("e2e-token")
		var m map[string]any
		if err := json.Unmarshal([]byte(body), &m); err != nil || code != http.StatusOK {
			t.Fatalf("with the token: %d %s (%v)", code, body, err)
		}
		if m["status"] != "ok" || m["answer"] != "plain answer" {
			t.Fatalf("%v", m)
		}
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		select {
		case <-exited:
			stopped = true
		case <-time.After(15 * time.Second):
			t.Fatalf("SIGTERM did not stop askx serve\n%s", se.String())
		}
		if c, _ := post("e2e-token"); c != 0 {
			t.Fatalf("the server still answers after it stopped: %d", c)
		}
	})

	t.Run("session", func(t *testing.T) {
		w.want(ExitOK, "--session", "e2esess", "--tools", "none", "E2E-FIRST-TURN")
		w.want(ExitOK, "--session", "e2esess", "--tools", "none", "second turn")
		raw, _ := json.Marshal(llm.Last().Messages())
		if !strings.Contains(string(raw), "E2E-FIRST-TURN") {
			t.Fatalf("the second request carries the first turn: %s", raw)
		}
		if out := w.want(ExitOK, "session", "list").stdout; !strings.Contains(out, "e2esess") {
			t.Fatalf("session list: %q", out)
		}
	})

	t.Run("attachment", func(t *testing.T) {
		w.put(filepath.Join(w.work, "notes.md"), "E2E-ATTACHED-TEXT\n")
		w.want(ExitOK, "--tools", "none", "-f", "notes.md", "what is in the file?")
		raw, _ := json.Marshal(llm.Last().Messages())
		if !strings.Contains(string(raw), "E2E-ATTACHED-TEXT") {
			t.Fatalf("the model sees the file: %s", raw)
		}
	})

	t.Run("stdin", func(t *testing.T) {
		cmd := w.cmd("--tools", "none")
		cmd.Stdin = strings.NewReader("E2E-FROM-STDIN")
		out, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(out)) != "plain answer" {
			t.Fatalf("%v %q", err, out)
		}
		raw, _ := json.Marshal(llm.Last().Messages())
		if !strings.Contains(string(raw), "E2E-FROM-STDIN") {
			t.Fatalf("the piped prompt reaches the model: %s", raw)
		}
	})

	t.Run("output file", func(t *testing.T) {
		f := filepath.Join(w.work, "answer.txt")
		w.want(ExitOK, "--tools", "none", "-o", f, "write it down")
		if b, err := os.ReadFile(f); err != nil || strings.TrimSpace(string(b)) != "plain answer" {
			t.Fatalf("%v %q", err, b)
		}
	})

	t.Run("stream", func(t *testing.T) {
		r := w.want(ExitOK, "--stream", "--tools", "none", "say", "something")
		var last map[string]any
		var text string
		for _, line := range strings.Split(strings.TrimSpace(r.stdout), "\n") {
			var ev map[string]any
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
				t.Fatalf("a stream line is one JSON object: %q", line)
			}
			if ev["type"] == "text" {
				text += fmt.Sprint(ev["delta"])
			}
			last = ev
		}
		res, _ := last["result"].(map[string]any)
		if last["type"] != "done" || res["status"] != "ok" || !strings.Contains(text, "plain answer") {
			t.Fatalf("text deltas then done: %q\n%s", text, r.stdout)
		}
	})

	t.Run("agent add", func(t *testing.T) {
		w.want(ExitOK, "agent", "add", "e2ebot", "--does", "text", "--description", "A bot made by the test",
			"--tools", "none", "--body", "E2E-BOT-BODY: answer briefly.")
		w.want(ExitOK, "@e2ebot", "hello")
		if sys := llm.Last().System(); !strings.Contains(sys, "E2E-BOT-BODY") {
			t.Fatalf("the body of the new agent is the system prompt: %q", sys)
		}
	})

	t.Run("audit list", func(t *testing.T) {
		r := w.want(ExitOK, "audit", "list")
		if strings.TrimSpace(r.stdout) == "" || strings.Contains(r.stdout, "no audit records yet") {
			t.Fatalf("the earlier calls are listed: %q", r.stdout)
		}
	})

	t.Run("decide pick", func(t *testing.T) {
		r := w.want(ExitOK, "decide", "--pick", "red,green,blue", "Which colour is grass?")
		if !strings.Contains(r.stdout, "green") {
			t.Fatalf("%q", r.stdout)
		}
	})

	t.Run("acp agent with no modes", func(t *testing.T) {
		m := w.want(ExitOK, "-p", "n", "--json", "hi").obj(t)
		if m["status"] != "ok" || m["answer"] != "hello without modes" {
			t.Fatalf("an agent that refuses session/set_mode still answers: %v", m)
		}
	})

	t.Run("unmetered budget stop", func(t *testing.T) {
		m := w.want(ExitIncomplete, "-p", "c", "--budget", "5", "--json", "hello there").obj(t)
		u, _ := m["usage"].(map[string]any)
		if e2eNum(u, "out") <= 0 {
			t.Fatalf("the stopped reply is counted: %v", m)
		}
	})

	t.Run("old config", func(t *testing.T) {
		old := *w
		old.home = t.TempDir()
		old.env = nil
		for _, kv := range w.env {
			if !strings.HasPrefix(kv, "ASKX_HOME=") && !strings.HasPrefix(kv, "HOME=") {
				old.env = append(old.env, kv)
			}
		}
		old.env = append(old.env, "ASKX_HOME="+old.home, "HOME="+old.home)
		old.put(filepath.Join(old.home, "profiles.yaml"), "profiles: {}\n")
		r := old.want(ExitConfig, "--tools", "none", "hello")
		if !strings.Contains(r.stderr, "askx init") {
			t.Fatalf("the message tells the user to run askx init: %q", r.stderr)
		}
	})

}
