package askx

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// An image given to a one-shot CLI profile is a config problem (exit 3), said before the CLI is
// run, in words that name the profile and no in-process URL.
func TestS14_Attach_AProfileThatCannotTakeAnAttachmentIsExit3(t *testing.T) {
	e := newEnv(t)
	log := e.path("cli.log")
	e.cliProfile("one", testkit.CLIScript{Log: log})
	e.writeFile("a.png", string(pngHead))
	r, o := e.ask("", "-p", "one", "-f", e.path("a.png"), "what is this?")
	if o.code != ExitConfig || r.Status != StatusError {
		t.Fatalf("exit %d, want %d: %+v", o.code, ExitConfig, r)
	}
	if strings.Contains(r.Error, "in-process") || strings.Contains(r.Error, "Post ") || !strings.Contains(r.Error, `"one"`) || !strings.Contains(r.Error, "cannot take image or PDF") {
		t.Fatalf("the error names the profile and nothing of the transport: %q", r.Error)
	}
	if _, err := os.Stat(log); err == nil {
		t.Fatal("the CLI was run although it cannot take the attachment")
	}
	if rec := e.lastAudit(); rec.Exit != ExitConfig || rec.Turns != 0 {
		t.Fatalf("audit: %+v", rec)
	}
	// without the attachment the same profile is not refused for it
	if _, o := e.ask("", "-p", "one", "plain text"); o.code == ExitConfig {
		t.Fatalf("a text call was refused: %s", o.stdout)
	}
}

func TestS14_Attach_ABackendErrorThatWrapsConfigIsCleaned(t *testing.T) {
	got := configErrText(&os.PathError{Op: "Post", Path: "http://in-process.invalid/x", Err: errNoMedia("cli (x)")})
	if strings.Contains(got, "in-process") || !strings.HasPrefix(got, "the cli (x) backend cannot take") {
		t.Fatalf("%q", got)
	}
}

// A call that fails leaves the session as it found it: the next call does not carry the prompt
// that got no answer.
func TestS14_Session_AFailedCallDoesNotStoreItsTurn(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("first answer"),
		testkit.Turn{Status: 400, Error: "bad request from the mock"}, say("third answer"))
	if r, _ := e.ask("", "--session", "s1", "remember 42"); r.Answer != "first answer" {
		t.Fatalf("%+v", r)
	}
	before := e.readSession(t, "s1")
	if r, o := e.ask("", "--session", "s1", "LOST-PROMPT"); o.code != ExitError {
		t.Fatalf("exit %d: %+v", o.code, r)
	}
	if after := e.readSession(t, "s1"); after != before {
		t.Fatalf("the failed call changed the session:\n%s\n%s", before, after)
	}
	if r, _ := e.ask("", "--session", "s1", "what number?"); r.Answer != "third answer" {
		t.Fatalf("%+v", r)
	}
	b, _ := json.Marshal(llm.Last().Messages())
	if strings.Contains(string(b), "LOST-PROMPT") || !strings.Contains(string(b), "remember 42") {
		t.Fatalf("the conversation sent after a failed call: %s", b)
	}

	// a session whose first call fails does not exist afterwards
	e2 := newEnv(t)
	e2.mock("m", testkit.OpenAI, testkit.Turn{Status: 400, Error: "no"})
	if _, o := e2.ask("", "--session", "new", "hello"); o.code != ExitError {
		t.Fatalf("exit %d", o.code)
	}
	if _, err := os.Stat(sessionDir(e2.home) + "/new.json"); err == nil {
		t.Fatal("a session was created by a call that failed")
	}
}

func (e *env) readSession(t *testing.T, id string) string {
	t.Helper()
	b, err := os.ReadFile(sessionDir(e.home) + "/" + id + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A call ended by SIGTERM (as `timeout` sends) still writes its audit record, as an error.
func TestS10_Audit_ACallStoppedByASignalIsRecorded(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGTERM on Windows")
	}
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, testkit.Turn{Text: "too late", Delay: 3 * time.Second})
	e.write()
	cmd := exec.Command(askxBinary(t), "--json", "-p", "m", "slow question")
	cmd.Dir = e.work
	cmd.Env = append(os.Environ(), "ASKX_HOME="+e.home, "HOME="+e.home)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for deadline := time.Now().Add(15 * time.Second); len(llm.Requests()) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			cmd.Process.Kill()
			t.Fatalf("the model was never called: %s", se.String())
		}
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		cmd.Process.Kill()
		t.Fatal("askx did not end within 10s of SIGTERM")
	}
	if code := cmd.ProcessState.ExitCode(); code != ExitError {
		t.Fatalf("exit %d, want %d; stdout %q stderr %q", code, ExitError, so.String(), se.String())
	}
	var r Result
	if err := json.Unmarshal(bytes.TrimSpace(so.Bytes()), &r); err != nil || r.Status != StatusError || !strings.Contains(r.Error, "cancelled") {
		t.Fatalf("result %q: %v", so.String(), err)
	}
	recs := e.auditRecords()
	if len(recs) != 1 || recs[0].Exit != ExitError || recs[0].Status != StatusError || recs[0].CallID != r.CallID {
		t.Fatalf("audit records: %+v", recs)
	}
}

// doctor asks a local endpoint whether it answers and calls no hosted provider.
func TestS16_0_Doctor_ProbesOnlyLocalEndpoints(t *testing.T) {
	var probed []string
	deps := defaultInitDeps()
	deps.probeModels = func(_ context.Context, u string) ([]string, error) {
		probed = append(probed, u)
		return nil, nil
	}
	e := newEnv(t)
	e.profile("local", "{does: text, provider: openai, url: http://127.0.0.1:9/v1, model: x}")
	e.profile("hosted", "{does: text, provider: openai, url: https://api.example.com/v1, model: x}")
	e.write()
	var so, se bytes.Buffer
	runDoctor(IO{Stdout: &so, Stderr: &se, Env: func(k string) string { return e.vars[k] }}, deps, false)
	if len(probed) != 1 || !strings.Contains(probed[0], "127.0.0.1") {
		t.Fatalf("probed %v, want the local endpoint only (%s %s)", probed, so.String(), se.String())
	}
}
