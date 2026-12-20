package askx

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Live end to end: the real binary against the real CLIs and services installed on this machine.
// It spends real tokens and needs the CLIs logged in, so it never runs in the default suite (spec
// section 13: no test needs a network, a key or an installed CLI). Run it with
//
//	ASKX_E2E_LIVE=1 go test -count=1 -run TestS18_E2ELive -v ./internal/askx/   (or: task e2e:live)
//
// ASKX_E2E_PROFILES (comma separated) limits the smoke to some profiles, ASKX_E2E_SKIP leaves some
// out, and ASKX_E2E_PROFILE names the one the flows run on (default claude-cli). askx's home is a
// temp directory set up by askx init; HOME stays the real one, because that is where each CLI keeps
// its login.

// liveBinaries is the program each profile askx init can add needs on PATH.
var liveBinaries = map[string]string{
	"claude-cli": "claude", "codex-cli": "codex", "copilot-cli": "copilot",
	"devin": "devin", "devin-cli": "devin", "devin-acp": "devin",
	"opencode-acp": "opencode", "grok-acp": "grok", "freehand-acp": "freehand",
}

func liveList(name string) map[string]bool {
	m := map[string]bool{}
	for _, s := range strings.Split(os.Getenv(name), ",") {
		if s = strings.TrimSpace(s); s != "" {
			m[s] = true
		}
	}
	return m
}

func liveWorld(t *testing.T) *e2eWorld {
	t.Helper()
	if os.Getenv("ASKX_E2E_LIVE") != "1" {
		t.Skip("live e2e: set ASKX_E2E_LIVE=1 (spends real tokens)")
	}
	needShell(t)
	bin := askxBinary(t)
	w := &e2eWorld{t: t, bin: bin, home: t.TempDir(), work: t.TempDir()}
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "ASKX_") {
			continue
		}
		w.env = append(w.env, kv)
	}
	w.env = append(w.env, "ASKX_HOME="+w.home)
	w.limit = 4 * time.Minute // a real CLI can be slow to start and to answer
	w.want(0, "init")
	return w
}

func TestS18_E2ELive_EveryProfileInitFindsAnswers(t *testing.T) {
	w := liveWorld(t)
	list := w.want(0, "profile", "list").obj(t)
	only, skip := liveList("ASKX_E2E_PROFILES"), liveList("ASKX_E2E_SKIP")
	rows, _ := list["profiles"].([]any)
	if len(rows) == 0 {
		t.Fatalf("askx init found no profile: %v", list)
	}
	for _, row := range rows {
		name, _ := row.(map[string]any)["name"].(string)
		t.Run(name, func(t *testing.T) {
			if (len(only) > 0 && !only[name]) || skip[name] {
				t.Skip("not selected")
			}
			if b := liveBinaries[name]; b != "" {
				if _, err := exec.LookPath(b); err != nil {
					t.Skipf("%s is not on PATH", b)
				}
			}
			t.Parallel()
			sw := *w // each parallel subtest reports through its own t
			sw.t = t
			r := sw.run("-p", name, "--tools", "none", "--json", "Reply with exactly the word PONG and nothing else.")
			if r.code != 0 {
				t.Fatalf("exit %d\nstdout: %s\nstderr tail: %s", r.code, r.stdout, tail(r.stderr, 600))
			}
			o := r.obj(t)
			if o["status"] != "ok" || !strings.Contains(strings.ToUpper(o["answer"].(string)), "PONG") {
				t.Fatalf("%v", o)
			}
			if u, _ := o["usage"].(map[string]any); e2eNum(u, "total") <= 0 {
				t.Fatalf("a call is never free: %v", o["usage"])
			}
		})
	}
}

func TestS18_E2ELive_TheFlowsAUserRuns(t *testing.T) {
	w := liveWorld(t)
	p := os.Getenv("ASKX_E2E_PROFILE")
	if p == "" {
		p = "claude-cli"
	}
	if b := liveBinaries[p]; b != "" {
		if _, err := exec.LookPath(b); err != nil {
			t.Skipf("%s is not on PATH", b)
		}
	}
	ask := func(args ...string) []string { return append([]string{"-p", p, "--tools", "none"}, args...) }
	has := func(t *testing.T, r e2eRan, want string) {
		t.Helper()
		if r.code != 0 || !strings.Contains(strings.ToUpper(r.stdout), want) {
			t.Fatalf("want %q: exit %d\nstdout: %s\nstderr tail: %s", want, r.code, r.stdout, tail(r.stderr, 600))
		}
	}

	t.Run("session remembers", func(t *testing.T) {
		has(t, w.run(ask("--session", "live-s1", "Remember the word KIWI. Reply only OK.")...), "OK")
		has(t, w.run(ask("--session", "live-s1", "What word did I ask you to remember? Reply with the word only.")...), "KIWI")
		has(t, w.want(0, "session", "list"), "LIVE-S1")
	})
	t.Run("attachment", func(t *testing.T) {
		f := filepath.Join(w.work, "notes.md")
		w.put(f, "The secret code word is MANGO-42.\n")
		has(t, w.run(ask("-f", f, "What is the secret code word? Reply with it only.")...), "MANGO-42")
	})
	t.Run("stdin", func(t *testing.T) {
		cmd := w.cmd(ask("Reply with exactly the word that follows, nothing else.")...)
		cmd.Stdin = strings.NewReader("FROMSTDIN")
		out, err := cmd.Output()
		if err != nil || !strings.Contains(strings.ToUpper(string(out)), "FROMSTDIN") {
			t.Fatalf("%v %s", err, out)
		}
	})
	t.Run("output file", func(t *testing.T) {
		f := filepath.Join(w.work, "answer.txt")
		w.want(0, ask("-o", f, "Reply with exactly: WRITTEN")...)
		if b, err := os.ReadFile(f); err != nil || !strings.Contains(strings.ToUpper(string(b)), "WRITTEN") {
			t.Fatalf("%v %q", err, b)
		}
	})
	t.Run("schema", func(t *testing.T) {
		o := w.want(0, ask("--json", "--schema", `{"type":"object","properties":{"capital":{"type":"string"}},"required":["capital"]}`, "What is the capital of France?")...).obj(t)
		if d, _ := o["data"].(map[string]any); !strings.Contains(strings.ToLower(asString(d["capital"])), "paris") {
			t.Fatalf("%v", o)
		}
	})
	t.Run("decide", func(t *testing.T) {
		w.want(0, "decide", "-p", p, "Is 2+2 equal to 4?")
		w.want(ExitNo, "decide", "-p", p, "Is the sun cold?")
		has(t, w.run("decide", "-p", p, "--pick", "red,green,blue", "Which colour is grass?"), "GREEN")
	})
	t.Run("budget stops and counts", func(t *testing.T) {
		r := w.want(ExitIncomplete, ask("--budget", "20", "--json", "Write a 100 word essay on rivers.")...)
		u, _ := r.obj(t)["usage"].(map[string]any)
		if e2eNum(u, "out") <= 0 || e2eNum(u, "total") <= 20 {
			t.Fatalf("the stopped reply is counted: %v", u)
		}
	})
	t.Run("agent", func(t *testing.T) {
		w.want(0, "agent", "add", "pirate", "--does", "text", "--description", "Answers like a pirate",
			"--profile", p, "--tools", "none", "--body", "You are a pirate. Start every answer with ARRR.")
		has(t, w.run("@pirate", "Say hello in five words."), "ARRR")
	})
	t.Run("audit", func(t *testing.T) {
		has(t, w.want(0, "audit", "list"), strings.ToUpper(p))
	})
}

// A profile where askx owns the tools: the model's bash call runs in the workdir.
func TestS18_E2ELive_AskxRunsTheModelsTool(t *testing.T) {
	w := liveWorld(t)
	if _, err := exec.LookPath("devin"); err != nil {
		t.Skip("devin is not on PATH")
	}
	w.put(filepath.Join(w.work, "three.txt"), "a\nb\nc\n")
	o := w.want(0, "-p", "devin", "--json", "Use the bash tool to run: wc -l three.txt . Then reply with only the number.").obj(t)
	calls, _ := o["tool_calls"].([]any)
	if len(calls) == 0 || !strings.Contains(asString(o["answer"]), "3") {
		t.Fatalf("%v", o)
	}
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

// --tools freehand over a real model: bash is the one tool, the work lands on disk, a session
// carries on across calls, and no copy of the transcript is left outside the session store.
func TestS18_E2ELive_FreehandWorksAndCarriesASession(t *testing.T) {
	w := liveWorld(t)
	if _, err := exec.LookPath("devin"); err != nil {
		t.Skip("devin is not on PATH")
	}
	o := w.want(0, "-p", "devin", "--tools", "freehand", "--session", "fh", "--json", "Use bash to write the word kiwi into note.txt. Then reply with only: done").obj(t)
	calls, _ := o["tool_calls"].([]any)
	if len(calls) == 0 {
		t.Fatalf("freehand ran bash: %v", o)
	}
	for _, c := range calls {
		if m, _ := c.(map[string]any); m["name"] != "bash" {
			t.Fatalf("bash is the only tool: %v", calls)
		}
	}
	if b, err := os.ReadFile(filepath.Join(w.work, "note.txt")); err != nil || !strings.Contains(string(b), "kiwi") {
		t.Fatalf("the work is on disk: %q %v", b, err)
	}
	o = w.want(0, "-p", "devin", "--tools", "freehand", "--session", "fh", "--json", "Which word did you save? Reply with only the word, without running anything.").obj(t)
	if !strings.Contains(strings.ToLower(asString(o["answer"])), "kiwi") {
		t.Fatalf("the session carried on: %v", o)
	}
}
