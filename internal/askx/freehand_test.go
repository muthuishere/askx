package askx

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// --tools freehand is FreeHand as it was designed (spec section 6): one shell tool, bash, and
// a context the model manages itself by editing its transcript file, and nothing else.

func TestS6_Freehand_OffersOnlyBashWithTheFreehandPrompt(t *testing.T) {
	forEachWire(t, []testkit.Turn{say("x")}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r, o := e.ask("", "--tools", "freehand", "hi")
		if o.code != 0 {
			t.Fatalf("%+v %+v", r, o)
		}
		if got := llm.Last().ToolNames(); !slices.Equal(got, []string{"bash"}) {
			t.Fatalf("freehand offers bash only: %v", got)
		}
		sys := llm.Last().System()
		if !strings.Contains(sys, "Tool: bash.") || !strings.Contains(sys, "transcript.json") {
			t.Fatalf("the model is told it has bash and where its context file is: %q", sys)
		}
		if strings.Contains(sys, "skill tool") || strings.Contains(sys, "call history") || strings.Contains(sys, "You also have bash") {
			t.Fatalf("no skill tool, no history tool and no other tools are promised: %q", sys)
		}
		if !strings.Contains(sys, "- **askx**: ") || !strings.Contains(sys, "askx help composition") {
			t.Fatalf("the askx skill is one line that bash can follow: %q", sys)
		}
	})
}

// A profile's MCP servers and skills and the default image profile are offered under standard,
// and under freehand none of them are: the model has bash alone, as FreeHand does. Nothing is
// left to bridge, so ToolNexus starts no tn-tool command either.
func TestS6_Freehand_LeavesOutMcpSkillsAndMediaToolsThatStandardOffers(t *testing.T) {
	m := newMediaEnv(t)
	dir := t.TempDir()
	mcp := filepath.Join(dir, "mcp.json")
	if err := os.WriteFile(mcp, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(dir, "skills", "notes")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: notes\ndescription: Take notes\n---\nWrite notes.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	llm := testkit.NewLLMFunc(t, testkit.OpenAI, func(testkit.Request) testkit.Turn { return say("x") })
	m.env.profile("m", "{does: text, provider: openai, url: "+llm.URL()+", model: mock-small, mcp: "+mcp+", skills: ["+filepath.Join(dir, "skills")+"]}")
	offered := func(tools string) []string {
		t.Helper()
		if r, o := m.ask("", "-p", "m", "--tools", tools, "hi"); o.code != ExitOK {
			t.Fatalf("%s: %+v %+v", tools, r, o)
		}
		return llm.Last().ToolNames()
	}
	std := offered("standard")
	if !slices.Contains(std, "skill") || !slices.Contains(std, "generate_image") || !slices.Contains(std, "read") {
		t.Fatalf("standard offers the builtins, the skill tool and the media tools: %v", std)
	}
	if fh := offered("freehand"); !slices.Equal(fh, []string{"bash"}) {
		t.Fatalf("freehand offers bash only: %v", fh)
	}
	if sys := llm.Last().System(); strings.Contains(sys, "tn-tool") {
		t.Fatalf("no tn-tool is promised when there is nothing to bridge: %q", sys)
	}
}

var transcriptPath = regexp.MustCompile(`Your context is the file (\S+transcript\.json)`)

// bash runs, the model cuts a result it no longer needs out of its transcript file, the next
// request carries the edited context, and the run ends with the answer.
func TestS6_Freehand_TheModelEditsItsTranscriptAndTheEditIsWhatIsSent(t *testing.T) {
	e := newEnv(t)
	n := 0
	llm := e.mockFunc("m", testkit.OpenAI, func(req testkit.Request) testkit.Turn {
		n++
		switch n {
		case 1:
			return testkit.Turn{Calls: []testkit.Call{{ID: "c1", Name: "bash", Args: map[string]any{"command": "echo big-output-123"}}}}
		case 2:
			m := transcriptPath.FindStringSubmatch(req.System())
			if m == nil {
				t.Errorf("the prompt names the transcript file: %q", req.System())
				return say("no transcript")
			}
			// the pattern is written so that the command itself does not hold the text it removes
			return testkit.Turn{Calls: []testkit.Call{{ID: "c2", Name: "bash", Args: map[string]any{"command": "perl -pi -e 's/big-output-1\\d3/trimmed/g' " + m[1]}}}}
		}
		return say("done")
	})
	r, o := e.ask("", "--tools", "freehand", "go")
	if o.code != 0 || r.Answer != "done" {
		t.Fatalf("%+v %+v", r, o)
	}
	reqs := llm.Requests()
	if len(reqs) != 3 {
		t.Fatalf("three model calls: %d", len(reqs))
	}
	if res := reqs[1].ToolResults(); len(res) == 0 || !strings.Contains(res[len(res)-1].Content, "big-output-123") {
		t.Fatalf("bash ran and the model saw its output: %+v", res)
	}
	for _, m := range reqs[2].ToolResults() {
		if strings.Contains(m.Content, "big-output-123") {
			t.Fatalf("the edited transcript is what is sent next: %+v", reqs[2].ToolResults())
		}
	}
	for _, c := range r.ToolCalls {
		if c.Name != "bash" {
			t.Fatalf("only bash was called: %+v", r.ToolCalls)
		}
	}
}

// The transcript holds the whole conversation, so it must not outlive the run: freehand's state
// directory is removed when the call ends.
func TestS6_Freehand_LeavesNoTranscriptBehind(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "echo hi"}), say("done"))
	if r, o := e.ask("", "--tools", "freehand", "go"); o.code != 0 || r.Answer != "done" {
		t.Fatalf("%+v %+v", r, o)
	}
	left, err := filepath.Glob(filepath.Join(tmp, "toolnexus-freehand-*"))
	if err != nil || len(left) != 0 {
		t.Fatalf("the freehand state is removed when the call ends: %v %v", left, err)
	}
}

// bash under freehand is askx's tool like any other: the deny list stops the run.
func TestS6_Freehand_TheDenyListHoldsForItsBash(t *testing.T) {
	e := newEnv(t)
	// harmless if the rule were ever skipped: sudo -n true changes nothing
	llm := e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "sudo -n true"}), say("done"))
	r, o := e.ask("", "--tools", "freehand", "go")
	if o.code != ExitDenied || r.Status != StatusDenied || llm.Hits() != 1 {
		t.Fatalf("the deny list ends a freehand run too: %+v %+v hits %d", r, o, llm.Hits())
	}
}

// A stored conversation keeps its transcript file beside the session, so a resumed run is told
// the same path and edits the same file; the session store does not list it as a session.
func TestS6_Freehand_AResumedSessionEditsTheSameTranscriptFile(t *testing.T) {
	e := newEnv(t)
	llm := e.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn { return say("ok") })
	path := func() string {
		t.Helper()
		if r, o := e.ask("", "--tools", "freehand", "--session", "s1", "hi"); o.code != 0 {
			t.Fatalf("%+v %+v", r, o)
		}
		m := transcriptPath.FindStringSubmatch(llm.Last().System())
		if m == nil {
			t.Fatalf("the prompt names the transcript file: %q", llm.Last().System())
		}
		if _, err := os.Stat(m[1]); err != nil {
			t.Fatalf("the session's transcript outlives the run: %v", err)
		}
		return m[1]
	}
	first, second := path(), path()
	if first != second || !strings.Contains(first, filepath.Join("sessions", "freehand")) {
		t.Fatalf("a resumed run edits the same file, kept with the sessions: %s then %s", first, second)
	}
	if m, o := e.cmd("session", "list"); o.code != 0 || len(m["sessions"].([]any)) != 1 {
		t.Fatalf("only the conversation is a session: %+v", m)
	}
}

// Freehand resumes from its transcript file, so when the session's history changes the file
// goes: the next run starts it again from the history askx keeps.
func TestS6_Freehand_ChangingASessionStartsItsTranscriptAgain(t *testing.T) {
	e := newEnv(t)
	e.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn { return say("ok") })
	state := freehandStateDir(e.home, "s1")
	ask := func() {
		t.Helper()
		if r, o := e.ask("", "--tools", "freehand", "--session", "s1", "hi"); o.code != 0 {
			t.Fatalf("%+v %+v", r, o)
		}
		if _, err := os.Stat(state); err != nil {
			t.Fatalf("the session has its freehand state: %v", err)
		}
	}
	ask()
	ask()
	if o := e.run("", "session", "rewind", "s1", "--turn", "1", "--yes"); o.code != 0 {
		t.Fatalf("rewind: %+v", o)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("a rewind removes the transcript: %v", err)
	}
	ask()
	if o := e.run("", "session", "delete", "s1"); o.code != 0 {
		t.Fatalf("delete: %+v", o)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("deleting the session removes its transcript: %v", err)
	}
}
