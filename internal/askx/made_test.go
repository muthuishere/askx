package askx

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// Layer 2, the files a run made with a command, in the result of the call.

func bash(cmd string) testkit.Turn { return call("bash", map[string]any{"command": cmd}) }

// old writes a file that was there long before the run.
func (e *env) old(rel, content string) {
	e.writeFile(rel, content)
	then := time.Now().Add(-time.Hour)
	os.Chtimes(e.path(rel), then, then)
}

func needsShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a POSIX shell")
	}
}

func (e *env) made(t *testing.T, want, unsure string) *Result {
	t.Helper()
	res, _ := e.ask("", "go", "--json")
	slices.Sort(res.Files)
	if got := strings.Join(res.Files, " "); got != want {
		t.Errorf("files %q, want %q: %q %s", got, want, res.Answer, res.Error)
	}
	if got := strings.Join(res.FilesUnsure, " "); got != unsure {
		t.Errorf("files_unsure %q, want %q", got, unsure)
	}
	return res
}

func TestMade_ByACommand(t *testing.T) {
	needsShell(t)
	for name, c := range map[string]struct{ cmd, answer, files, unsure string }{
		"the command names it":              {"echo x > out.png", "done", "out.png", ""},
		"its output names it":               {"f=chart; echo x > sub/$f.svg; echo saved sub/$f.svg", "done", "sub/chart.svg", ""},
		"the answer names it":               {"sh make.sh", "I made \u201csilent.mp4\u201d.", "silent.mp4", ""},
		"nothing names it":                  {"sh make.sh", "done", "", "silent.mp4"},
		"it was there and did not change":   {"cat old.txt; ls", "old.txt is there", "", ""},
		"it was there and changed":          {"echo y >> old.txt", "done", "old.txt", ""},
		"a copy that keeps the date":        {"cp -p old.txt copy.txt", "done", "copy.txt", ""},
		"such a copy, by the answer only":   {"sh copy.sh", "I made silent.txt", "", "silent.txt"},
		"hidden, node_modules and a link":   {"mkdir -p .h node_modules; echo x | tee .h/a.png node_modules/b.png .c.png; ln -s old.txt l.txt", "done", "", ""},
		"a command that failed half way":    {"echo x > half.png; exit 3", "sorry", "half.png", ""},
		"a name that is part of another":    {"echo x > a.png; echo x > b-a.png", "done", "a.png b-a.png", ""},
		"a file that is deleted once more":  {"echo x > tmp.png; rm tmp.png", "tmp.png", "", ""},
		"askx's own home is not looked at":  {"mkdir -p home; echo x > home/z.png; echo x > ok.png", "done", "ok.png", ""},
		"a command that names no real file": {"echo ghost.png", "ghost.png", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.old("old.txt", "x\n")
			e.old("make.sh", "n=silent; echo x > $n.mp4\n")
			e.old("copy.sh", "n=silent; cp -p old.txt $n.txt\n")
			os.Mkdir(e.path("sub"), 0o755)
			if strings.Contains(name, "home") {
				e.home = e.path("home")
				os.Mkdir(e.home, 0o700)
				e.vars["ASKX_HOME"] = e.home
			}
			e.mock("m", testkit.OpenAI, bash(c.cmd), say(c.answer))
			res := e.made(t, c.files, c.unsure)
			if rec := e.lastAudit(); strings.Join(rec.Files, " ") != strings.Join(res.Files, " ") || len(rec.FilesUnsure) != len(res.FilesUnsure) {
				t.Errorf("audit %v %v", rec.Files, rec.FilesUnsure)
			}
		})
	}
}

// A file someone else changes meanwhile is never the run's own, even when a later command lists it
// and the answer names it.
func TestMade_AFileOfSomeoneElse(t *testing.T) {
	needsShell(t)
	e := newEnv(t)
	n := 0
	e.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn {
		n++
		switch n {
		case 1:
			return bash("echo mine > mine.png")
		case 2:
			e.writeFile("theirs.png", "x") // between two commands
			return bash("ls")
		}
		return say("mine.png and theirs.png")
	})
	e.made(t, "mine.png", "theirs.png")
}

func TestMade_NothingIsLookedForWithoutAReason(t *testing.T) {
	e := newEnv(t)
	e.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn { e.writeFile("x.png", "x"); return say("x.png") })
	e.made(t, "", "") // no tool was used
	e.old("a.txt", "x")
	e.mock("m", testkit.OpenAI, call("read", map[string]any{"path": "a.txt"}), say("a.txt"))
	e.made(t, "", "")
}

// A file finished just before the run is not the run's, though a command and the answer name it.
func TestMade_AFileFromJustBefore(t *testing.T) {
	needsShell(t)
	for range 20 {
		e := newEnv(t)
		e.mock("m", testkit.OpenAI, bash("ls just.png"), say("just.png"))
		e.writeFile("just.png", "x")
		e.made(t, "", "")
	}
}

// An approved command answers for what it made, not for what was there or was written while the run
// waited for the answer. In a terminal another process runs it; in the chat page the same run does.
func TestMade_ByAnApprovedCommand(t *testing.T) {
	needsShell(t)
	setup := func() *env {
		e := newEnv(t).set("approve: ask")
		e.old("old.txt", "x")
		cmd := fmt.Sprintf("cd %s; ls old.txt meanwhile.txt; echo x > new.txt", e.work)
		e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": cmd, "workdir": filepath.Dir(e.work)}), say("old.txt, meanwhile.txt and new.txt"))
		return e
	}
	e := setup()
	r, _ := e.ask("", "--session", "s", "go", "--json")
	if r.Pending == nil {
		t.Fatalf("it did not ask: %+v", r)
	}
	e.writeFile("meanwhile.txt", "x")
	res, _ := e.answer("approve", "s", r.Pending.ID)
	if strings.Join(res.Files, " ") != "new.txt" || len(res.FilesUnsure) != 0 {
		t.Errorf("terminal: %v, unsure %v: %+v", res.Files, res.FilesUnsure, res)
	}

	e = setup()
	p := e.chat().signIn()
	id := p.start("profile", "m", "go")
	tv := p.until(id, turnWaiting).end()
	e.writeFile("meanwhile.txt", "x")
	p.must("chats/"+id+"/answer", map[string]any{"request": tv.Ask.ID, "approve": true})
	var got []string
	for _, l := range p.until(id, turnDone).end().Legs {
		for _, f := range l.Files {
			got = append(got, fmt.Sprint(f.Caption, " ", f.Unsure))
		}
	}
	if s := strings.Join(got, ", "); s != "new.txt false" && s != "new.txt false, meanwhile.txt true" {
		t.Errorf("chat: %s", s)
	}
}

// Codex and the ACP agents write with tools of their own.
func TestMade_ByACLIWithItsOwnTools(t *testing.T) {
	needsShell(t)
	e := newEnv(t)
	e.old("cli.sh", "cat >/dev/null; echo x > pic.png; echo x > other.png; echo '<openai_response>{\"role\":\"assistant\",\"content\":\"I drew pic.png\"}</openai_response>'")
	e.profile("c", fmt.Sprintf("{does: text, provider: cli, tools: none, command: sh, args: [%s]}", e.path("cli.sh")))
	e.made(t, "pic.png", "other.png")

	// with another run at work in the directory it may be of either
	c := claimFolder(realPath(e.work))
	defer c.release()
	e.made(t, "", "other.png pic.png")
}

func TestMade_ByAMemberOfACouncil(t *testing.T) {
	needsShell(t)
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("settled"))
	e.mock("a", testkit.OpenAI, bash("echo x > a.png"), say("A"))
	e.mock("b", testkit.OpenAI, say("B"))
	e.globalAgent("draws", "---\ndoes: text\ndescription: d\nprofile: a\ntools: standard\n---\n")
	e.globalAgent("panel", "---\ndoes: text\ndescription: d\nprofile: m\nask: [\"@draws\", b]\n---\n")
	res, _ := e.ask("", "@panel", "go", "--json")
	if strings.Join(res.Files, " ") != "a.png" || len(res.FilesUnsure) != 0 {
		t.Errorf("%v %v %s", res.Files, res.FilesUnsure, res.Error)
	}
}

func TestMade_ALotOfFiles(t *testing.T) {
	needsShell(t)
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, bash("i=0; while [ $i -lt 130 ]; do echo x > f$i.txt; i=$((i+1)); done"), say("done"))
	res, _ := e.ask("", "go", "--json")
	if len(res.Files) != 0 || len(res.FilesUnsure) != madeFiles || !strings.Contains(strings.Join(e.lastAudit().Warnings, " "), "30 more files") {
		t.Errorf("%d %d %v", len(res.Files), len(res.FilesUnsure), e.lastAudit().Warnings)
	}
}

func TestChangedSince_InAHomeOnlyItsOwnFiles(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "a.txt"), nil, 0o600)
	os.WriteFile(filepath.Join(dir, "sub", "b.txt"), nil, 0o600)
	since := time.Now().Add(-time.Minute)
	for user, want := range map[string]int{dir: 1, filepath.Join(dir, "sub"): 1, t.TempDir(): 2, "": 2} {
		if got, all := changedSince(dir, t.TempDir(), user, since); len(got) != want || !all {
			t.Errorf("home %s: %+v", user, got)
		}
	}
}

func TestNames(t *testing.T) {
	for _, c := range []struct {
		text, name string
		want       bool
	}{
		{"saved a.png", "a.png", true}, {"saved ./out/a.png.", "a.png", true}, {"\u201ca.png\u201d", "a.png", true}, {"`a.png`,", "a.png", true}, {"\u00fca.png", "a.png", false},
		{"b-a.png", "a.png", false}, {"x.a.png", "a.png", false}, {"a.png.bak", "a.png", false}, {"a.pngx", "a.png", false}, {"b-a.png a.png", "a.png", true}, {"", "a.png", false},
	} {
		if names(c.text, c.name) != c.want {
			t.Errorf("%q in %q: %v", c.name, c.text, !c.want)
		}
	}
}
