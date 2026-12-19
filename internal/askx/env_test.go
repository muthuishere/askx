package askx

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// TestMain lets the test binary play the mock CLI and the mock ACP agent of the kit.
func TestMain(m *testing.M) {
	code := testkit.Main(m)
	if builtAskx.dir != "" { // the real binary some composition tests start as a child
		os.RemoveAll(builtAskx.dir)
	}
	os.Exit(code)
}

// env is one test's world: an askx home, a working directory the process sits in, an
// environment of variables and an askx.yaml built up by the helpers below.
type env struct {
	t    *testing.T
	home string
	work string
	vars map[string]string

	top      []string          // top-level lines of askx.yaml
	profiles map[string]string // profile name -> YAML flow mapping
	defaults map[string]string // type -> profile name
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, home: t.TempDir(), work: t.TempDir(), vars: map[string]string{},
		profiles: map[string]string{}, defaults: map[string]string{}}
	e.vars["ASKX_HOME"] = e.home
	e.vars["HOME"] = e.home
	old, _ := os.Getwd()
	if err := os.Chdir(e.work); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(old) })
	return e
}

// set adds a top-level askx.yaml line, such as `approve: bypass`.
func (e *env) set(line string) *env {
	e.top = append(e.top, line)
	e.write()
	return e
}

// profile adds a profile written as a YAML flow mapping. The first text profile added becomes
// defaults.text unless a default was set.
func (e *env) profile(name, flow string) *env {
	e.profiles[name] = flow
	if strings.Contains(flow, "does: text") && e.defaults["text"] == "" {
		e.defaults["text"] = name
	}
	e.write()
	return e
}

// useDefault sets defaults.<does>.
func (e *env) useDefault(does, name string) *env {
	e.defaults[does] = name
	e.write()
	return e
}

func (e *env) write() {
	e.t.Helper()
	var b strings.Builder
	for _, l := range e.top {
		b.WriteString(l + "\n")
	}
	if len(e.defaults) > 0 {
		b.WriteString("defaults:\n")
		var keys []string
		for k := range e.defaults {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "  %s: %s\n", k, e.defaults[k])
		}
	}
	if len(e.profiles) > 0 {
		b.WriteString("profiles:\n")
		var names []string
		for n := range e.profiles {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Fprintf(&b, "  %s: %s\n", n, e.profiles[n])
		}
	}
	if err := os.WriteFile(configPath(e.home), []byte(b.String()), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

// mock starts a mock LLM on a wire and adds a text profile that points at it.
func (e *env) mock(name string, wire testkit.Wire, turns ...testkit.Turn) *testkit.LLM {
	e.t.Helper()
	llm := testkit.NewLLM(e.t, wire, turns...)
	e.profile(name, fmt.Sprintf("{does: text, provider: %s, url: %s, model: mock-small}", wire, llm.URL()))
	return llm
}

// mockOpts is mock with extra profile fields, such as `fallback: [b]`.
func (e *env) mockOpts(name string, wire testkit.Wire, extra string, turns ...testkit.Turn) *testkit.LLM {
	e.t.Helper()
	llm := testkit.NewLLM(e.t, wire, turns...)
	e.profile(name, fmt.Sprintf("{does: text, provider: %s, url: %s, model: mock-small, %s}", wire, llm.URL(), extra))
	return llm
}

// mockFunc is mock with a reply computed from each request.
func (e *env) mockFunc(name string, wire testkit.Wire, reply func(testkit.Request) testkit.Turn) *testkit.LLM {
	e.t.Helper()
	llm := testkit.NewLLMFunc(e.t, wire, reply)
	e.profile(name, fmt.Sprintf("{does: text, provider: %s, url: %s, model: mock-small}", wire, llm.URL()))
	return llm
}

// ownSystem is the system prompt of a request as the call wrote it. A run that has tools is
// given the askx skill, and ToolNexus ends its system prompt with the list of skills; this cuts
// that list off.
func ownSystem(s string) string {
	if i := strings.Index(s, "\n\nSkills provide specialized instructions"); i >= 0 {
		return s[:i]
	}
	return s
}

// say is a mock turn that answers with text.
func say(s string) testkit.Turn { return testkit.Turn{Text: s} }

// call is a mock turn that asks for one tool call.
func call(name string, args map[string]any) testkit.Turn {
	return testkit.Turn{Calls: []testkit.Call{{Name: name, Args: args}}}
}

// procFlow turns a kit helper process into the command, args and env of a profile.
func procFlow(p testkit.Proc) string {
	b, _ := json.Marshal(map[string]any{"command": p.Command, "args": p.Args, "env": p.Env})
	return string(b[1 : len(b)-1])
}

// cliProfile adds a text profile of provider cli that runs a scripted mock CLI.
func (e *env) cliProfile(name string, s testkit.CLIScript) {
	e.t.Helper()
	e.profile(name, fmt.Sprintf("{does: text, provider: cli, %s}", procFlow(s.Proc(e.t))))
}

// acpProfile adds a text profile of provider acp that runs a scripted mock ACP agent.
func (e *env) acpProfile(name string, s testkit.ACPScript) {
	e.t.Helper()
	e.profile(name, fmt.Sprintf("{does: text, provider: acp, %s}", procFlow(s.Proc(e.t))))
}

// ran is what one askx run printed.
type ran struct {
	stdout, stderr string
	code           int
}

// run runs askx with stdin piped when it is not empty.
func (e *env) run(stdin string, args ...string) ran {
	e.t.Helper()
	var so, se bytes.Buffer
	code := Main(args, IO{Stdin: strings.NewReader(stdin), StdinPiped: stdin != "", Stdout: &so, Stderr: &se,
		Env: func(k string) string { return e.vars[k] }})
	return ran{so.String(), se.String(), code}
}

// ask runs an ask with --json and decodes the one object it prints.
func (e *env) ask(stdin string, args ...string) (*Result, ran) {
	e.t.Helper()
	o := e.run(stdin, append([]string{"--json"}, args...)...)
	var r Result
	if err := json.Unmarshal([]byte(strings.TrimSpace(o.stdout)), &r); err != nil || strings.Count(strings.TrimSpace(o.stdout), "\n") != 0 {
		e.t.Fatalf("stdout must be one JSON object, got %q (stderr %q): %v", o.stdout, o.stderr, err)
	}
	if r.ExitCode != o.code {
		e.t.Fatalf("exit_code %d in the object, %d from the process", r.ExitCode, o.code)
	}
	return &r, o
}

// cmd runs a command that prints one JSON object and decodes it generically.
func (e *env) cmd(args ...string) (map[string]any, ran) {
	e.t.Helper()
	o := e.run("", args...)
	var m map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(o.stdout)), &m); err != nil {
		e.t.Fatalf("askx %v: stdout is not one JSON object: %q (stderr %q)", args, o.stdout, o.stderr)
	}
	return m, o
}

// events decodes the NDJSON a --stream run printed.
func events(t *testing.T, stdout string) []map[string]any {
	t.Helper()
	var evs []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(stdout), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not NDJSON: %q", l)
		}
		evs = append(evs, m)
	}
	return evs
}

// auditRecords reads every audit record the home holds.
func (e *env) auditRecords() []Record {
	e.t.Helper()
	recs, err := readAudit(e.home)
	if err != nil {
		e.t.Fatal(err)
	}
	return recs
}

// lastAudit is the newest audit record.
func (e *env) lastAudit() Record {
	e.t.Helper()
	recs := e.auditRecords()
	if len(recs) == 0 {
		e.t.Fatal("no audit record was written")
	}
	return recs[len(recs)-1]
}

func (e *env) path(rel string) string { return filepath.Join(e.work, rel) }

func (e *env) writeFile(rel, content string) {
	e.t.Helper()
	p := e.path(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) readFile(rel string) string {
	e.t.Helper()
	b, err := os.ReadFile(e.path(rel))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}
