package askx

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// --tools freehand is FreeHand as it was designed (spec section 6): one shell tool, bash, and a
// history tool for the model to prune its own context, and nothing else.

func TestS6_Freehand_OffersOnlyBashAndHistoryWithTheFreehandPrompt(t *testing.T) {
	forEachWire(t, []testkit.Turn{say("x")}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r, o := e.ask("", "--tools", "freehand", "hi")
		if o.code != 0 {
			t.Fatalf("%+v %+v", r, o)
		}
		if got := llm.Last().ToolNames(); !slices.Equal(got, []string{"bash", "history"}) {
			t.Fatalf("freehand offers bash and history only: %v", got)
		}
		sys := llm.Last().System()
		if !strings.Contains(sys, "You have one tool, bash") || !strings.Contains(sys, "call history with drop=") {
			t.Fatalf("the model is told it has one tool, bash, and how to prune: %q", sys)
		}
		if strings.Contains(sys, "skill tool") || strings.Contains(sys, "You also have bash") {
			t.Fatalf("no skill tool and no other tools are promised: %q", sys)
		}
		if !strings.Contains(sys, "- **askx**: ") || !strings.Contains(sys, "askx help composition") {
			t.Fatalf("the askx skill is one line that bash can follow: %q", sys)
		}
	})
}

// A profile's MCP servers and skills and the default image profile are offered under standard,
// and under freehand none of them are: the model reaches them through bash, as FreeHand does.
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
	if fh := offered("freehand"); !slices.Equal(fh, []string{"bash", "history"}) {
		t.Fatalf("freehand offers bash and history only: %v", fh)
	}
}

// bash runs, history prunes a result the model no longer needs, and the run ends with the answer.
func TestS6_Freehand_BashRunsAndHistoryStubsAResultTheModelDropped(t *testing.T) {
	e := newEnv(t)
	turns := []testkit.Turn{
		{Calls: []testkit.Call{{ID: "c1", Name: "bash", Args: map[string]any{"command": "echo big-output-123"}}}},
		{Calls: []testkit.Call{{ID: "c2", Name: "history", Args: map[string]any{"drop": []any{"c1"}}}}},
	}
	for i := 0; i < 4; i++ { // ToolNexus applies drops in batches, at most once every 4 model calls
		turns = append(turns, testkit.Turn{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": "true"}}}})
	}
	turns = append(turns, say("done"))
	llm := e.mock("m", testkit.OpenAI, turns...)
	r, o := e.ask("", "--tools", "freehand", "go")
	if o.code != 0 || r.Answer != "done" {
		t.Fatalf("%+v %+v", r, o)
	}
	reqs := llm.Requests()
	if res := reqs[1].ToolResults(); len(res) == 0 || !strings.Contains(res[len(res)-1].Content, "big-output-123") {
		t.Fatalf("bash ran and the model saw its output: %+v", res)
	}
	last := reqs[len(reqs)-1]
	for _, m := range last.ToolResults() {
		if strings.Contains(m.Content, "big-output-123") {
			t.Fatalf("a result the model dropped is a stub by the end: %+v", last.ToolResults())
		}
	}
	for _, c := range r.ToolCalls {
		if c.Name != "bash" && c.Name != "history" {
			t.Fatalf("only bash and history were called: %+v", r.ToolCalls)
		}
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
