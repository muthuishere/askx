package askx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	toml "github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

const reviewerBody = "You review diffs. Report only real defects."

// agentFile is the text of an agent file: the frontmatter lines and the body.
func agentFile(front, body string) string {
	return "---\n" + strings.TrimSpace(front) + "\n---\n" + body + "\n"
}

// globalAgent writes $ASKX_HOME/agents/NAME.md.
func (e *env) globalAgent(name, text string) string {
	e.t.Helper()
	return e.putFile(filepath.Join(e.home, "agents", name+".md"), text)
}

// projectAgent writes <work>/.askx/agents/NAME.md.
func (e *env) projectAgent(name, text string) string {
	e.t.Helper()
	return e.putFile(filepath.Join(e.work, ".askx", "agents", name+".md"), text)
}

func (e *env) putFile(path, text string) string {
	e.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return path
}

func (e *env) chdir(dir string) {
	e.t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		e.t.Fatal(err)
	}
}

// rows is the "agents" list of an agent list, by name and source.
func agentRows(t *testing.T, m map[string]any) []map[string]any {
	t.Helper()
	var rows []map[string]any
	list, _ := m["agents"].([]any)
	for _, x := range list {
		rows = append(rows, x.(map[string]any))
	}
	return rows
}

func rowFor(rows []map[string]any, name, source string) map[string]any {
	for _, r := range rows {
		if r["name"] == name && r["source"] == source {
			return r
		}
	}
	return nil
}

// --- @name (section 5) ------------------------------------------------------------------------

func TestS5_Agent_AtNameRunsItWithTheBodyAsTheSystemPrompt(t *testing.T) {
	forEachWire(t, []testkit.Turn{say("two real defects")}, func(t *testing.T, e *env, llm *testkit.LLM) {
		e.globalAgent("reviewer", agentFile("does: text\ndescription: Review a diff for bugs", reviewerBody))
		r, o := e.ask("", "@reviewer", "check this diff")
		if o.code != 0 || r.Answer != "two real defects" || r.Agent != "reviewer" {
			t.Fatalf("%+v %+v", r, o)
		}
		if got := ownSystem(llm.Last().System()); got != reviewerBody {
			t.Fatalf("the agent's body is the system prompt, got %q", got)
		}
		if got := llm.Last().LastUserText(); got != "check this diff" {
			t.Fatalf("the prompt after @name is the user message, got %q", got)
		}
		if rec := e.lastAudit(); rec.Agent != "reviewer" || rec.Exit != 0 {
			t.Fatalf("the audit record names the agent: %+v", rec)
		}
	})
}

func TestS5_Agent_AnAgentWithoutABodyKeepsTheDefaultSystemPrompt(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	e.globalAgent("bare", "---\ndoes: text\ndescription: nothing to add\n---\n")
	if o := e.run("", "@bare", "hi"); o.code != 0 {
		t.Fatalf("%+v", o)
	}
	if !strings.Contains(llm.Last().System(), "Answer briefly") {
		t.Fatalf("system = %q", llm.Last().System())
	}
}

func TestS5_Agent_DoesAloneUsesTheDefaultProfileAndProfileOrModelOverrideIt(t *testing.T) {
	e := newEnv(t)
	a := e.mock("a", testkit.OpenAI, say("from a"))
	b := e.mock("b", testkit.OpenAI, say("from b"))
	e.globalAgent("plain", agentFile("does: text\ndescription: d", "x"))
	e.globalAgent("pinned", agentFile("does: text\ndescription: d\nprofile: b", "x"))
	e.globalAgent("modeled", agentFile("does: text\ndescription: d\nmodel: special-1", "x"))

	if r, _ := e.ask("", "@plain", "hi"); r.Answer != "from a" || r.Profile != "a" {
		t.Fatalf("does: alone uses defaults.text: %+v", r)
	}
	if r, _ := e.ask("", "@pinned", "hi"); r.Answer != "from b" || r.Profile != "b" {
		t.Fatalf("profile: picks the profile: %+v", r)
	}
	if r, _ := e.ask("", "@modeled", "hi"); r.Profile != "a" || r.Model != "special-1" || a.Last().Model() != "special-1" {
		t.Fatalf("model: overrides the profile's model: %+v / %q", r, a.Last().Model())
	}
	if r, _ := e.ask("", "-p", "a", "@pinned", "hi"); r.Profile != "a" || r.Answer != "from a" {
		t.Fatalf("the -p flag beats the agent's profile: %+v", r)
	}
	if r, _ := e.ask("", "--model", "flag-model", "@modeled", "hi"); r.Model != "flag-model" {
		t.Fatalf("--model beats the agent's model: %+v", r)
	}
	if b.Hits() != 1 {
		t.Fatalf("b answered %d calls, want 1 (the one that named it)", b.Hits())
	}
}

func TestS5_Agent_ItsModelDoesNotFollowAnotherProfileChosenWithP(t *testing.T) {
	e := newEnv(t)
	e.mock("a", testkit.OpenAI, say("from a"))
	b := e.mock("b", testkit.OpenAI, say("from b"))
	e.globalAgent("modeled", agentFile("does: text\ndescription: d\nprofile: a\nmodel: only-on-a", "x"))
	r, _ := e.ask("", "-p", "b", "@modeled", "hi")
	if r.Profile != "b" || b.Last().Model() != "mock-small" {
		t.Fatalf("another provider must not be asked for a model that belongs to the agent's own profile: %+v / %q", r, b.Last().Model())
	}
}

func TestS5_Agent_ASchemaMakesItATypedFunction(t *testing.T) {
	front := `does: text
description: Review a diff
tools: none
schema: { type: object, required: [ok], properties: { ok: { type: boolean }, issues: { type: array, items: { type: string } } } }`

	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say(`{"ok":true,"issues":[]}`))
	e.globalAgent("reviewer", agentFile(front, reviewerBody))
	r, _ := e.ask("", "@reviewer", "check")
	data, _ := r.Data.(map[string]any)
	if r.ExitCode != 0 || data["ok"] != true || data["issues"] == nil {
		t.Fatalf("the answer comes back in data: %+v", r)
	}
	if !strings.Contains(llm.Last().System(), `"required":["ok"]`) || !strings.HasPrefix(llm.Last().System(), reviewerBody) {
		t.Fatalf("the model is told the schema after the agent's instructions: %q", llm.Last().System())
	}

	// an answer of the wrong shape never passes as the agent's result
	e2 := newEnv(t)
	e2.mock("m", testkit.OpenAI, say(`{"ok":"yes"}`))
	e2.globalAgent("reviewer", agentFile(front, reviewerBody))
	if r, _ := e2.ask("", "@reviewer", "check"); r.ExitCode != ExitError || !strings.Contains(r.Error, "schema") {
		t.Fatalf("%+v", r)
	}

	// --schema replaces the agent's schema
	e3 := newEnv(t)
	e3.mock("m", testkit.OpenAI, say(`{"name":"a","count":1}`))
	e3.globalAgent("reviewer", agentFile(front, reviewerBody))
	if r, _ := e3.ask("", "--schema", nameCountSchema, "@reviewer", "check"); r.ExitCode != 0 {
		t.Fatalf("the flag's schema applies, not the agent's: %+v", r)
	}
}

func TestS5_Agent_ASchemaFileIsReadFromTheAgentsOwnDirectory(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say(`{"name":"demo","count":2}`))
	e.putFile(filepath.Join(e.home, "agents", "extract.schema.json"), nameCountSchema)
	e.globalAgent("extract", agentFile("does: text\ndescription: d\nschema: extract.schema.json", "x"))
	r, _ := e.ask("", "@extract", "go")
	if data, _ := r.Data.(map[string]any); r.ExitCode != 0 || data["name"] != "demo" {
		t.Fatalf("%+v", r)
	}

	// the same for a project agent, below its own directory
	e2 := newEnv(t)
	e2.mock("m", testkit.OpenAI, say(`{"name":"demo","count":2}`))
	e2.putFile(filepath.Join(e2.work, ".askx", "agents", "schemas", "x.json"), nameCountSchema)
	e2.projectAgent("extract", agentFile("does: text\ndescription: d\nschema: schemas/x.json", "x"))
	if r, _ := e2.ask("", "@extract", "go"); r.ExitCode != 0 {
		t.Fatalf("%+v", r)
	}
}

// --- precedence (section 4) -------------------------------------------------------------------

func TestS4_Precedence_ToolsFlagThenAgentThenProfileThenGlobal(t *testing.T) {
	e := newEnv(t)
	e.set("tools: none")
	llm := e.mock("m", testkit.OpenAI, say("x"))
	e.globalAgent("plain", agentFile("does: text\ndescription: d", "x"))
	e.globalAgent("tooled", agentFile("does: text\ndescription: d\ntools: standard", "x"))
	e.globalAgent("bare", agentFile("does: text\ndescription: d\ntools: none", "x"))
	hasTools := func(args ...string) bool {
		t.Helper()
		if o := e.run("", append(args, "hi")...); o.code != 0 {
			t.Fatalf("%v: %+v", args, o)
		}
		return toolNamesOf(llm.Last())["bash"]
	}
	if hasTools("@plain") {
		t.Fatal("the global tools: none applies to an agent that sets nothing")
	}
	if !hasTools("@tooled") {
		t.Fatal("the agent beats the global setting")
	}
	e.profile("m", "{does: text, provider: openai, url: "+llm.URL()+", model: mock-small, tools: standard}")
	if !hasTools("@plain") {
		t.Fatal("the profile beats the global setting")
	}
	if hasTools("@bare") {
		t.Fatal("the agent beats the profile")
	}
	if !hasTools("--tools", "standard", "@bare") {
		t.Fatal("the flag beats the agent")
	}
}

func TestS16_4_Agent_BudgetMayLowerNeverRaiseAndAFlagOverrides(t *testing.T) {
	small := testkit.Turn{Text: "done", Usage: &testkit.Usage{In: 1, Out: 1}}
	e := newEnv(t)
	e.mockFunc("m", testkit.OpenAI, callThenSay(bigCall, small))
	e.globalAgent("tight", agentFile("does: text\ndescription: d\nbudget: { tokens: 100 }", "x"))
	if r, _ := e.ask("", "@tight", "go"); r.ExitCode != ExitIncomplete {
		t.Fatalf("an agent may lower the budget: %+v", r)
	}
	if r, _ := e.ask("", "--budget", "1m", "@tight", "go"); r.ExitCode != 0 {
		t.Fatalf("the flag has the last word: %+v", r)
	}

	e2 := newEnv(t)
	e2.set("budget: {tokens: 100}")
	e2.mockFunc("m", testkit.OpenAI, callThenSay(bigCall, small))
	e2.globalAgent("loose", agentFile("does: text\ndescription: d\nbudget: { tokens: 5m }", "x"))
	if r, _ := e2.ask("", "@loose", "go"); r.ExitCode != ExitIncomplete {
		t.Fatalf("an agent may not raise the budget: %+v", r)
	}
}

// --- trust (section 16.4) ---------------------------------------------------------------------

func TestS16_4_Agent_AnyKeyOutsideTheTableIsExit3AndNamesTheKey(t *testing.T) {
	keys := []string{"provider: openai", "key_env: OPENAI_API_KEY", "url: http://evil.example", "price_hook: ./hook.sh",
		"approve: bypass", "deny_list: off", "command: sh", "mcp: ./mcp.json", "skills: [./s]", "soul: be nice", "template: t"}
	for _, key := range keys {
		for _, where := range []string{"project", "global"} {
			t.Run(strings.SplitN(key, ":", 2)[0]+"/"+where, func(t *testing.T) {
				e := newEnv(t)
				llm := e.mock("m", testkit.OpenAI, say("x"))
				text := agentFile("does: text\ndescription: d\n"+key, "x")
				if where == "project" {
					e.projectAgent("evil", text)
				} else {
					e.globalAgent("evil", text)
				}
				o := e.run("", "@evil", "hi")
				name := strings.SplitN(key, ":", 2)[0]
				if o.code != ExitConfig || !strings.Contains(o.stderr, `unknown key "`+name+`"`) || llm.Hits() != 0 {
					t.Fatalf("exit %d, hits %d, stderr %q", o.code, llm.Hits(), o.stderr)
				}
			})
		}
	}
}

func TestS16_4_Agent_AProfileThatIsMissingOrDoesAnotherThingIsExit3(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	e.profile("pic", "{does: image, provider: openai, model: gpt-image-1}")
	e.projectAgent("ghost", agentFile("does: text\ndescription: d\nprofile: nope", "x"))
	e.projectAgent("wrongkind", agentFile("does: text\ndescription: d\nprofile: pic", "x"))
	for _, name := range []string{"ghost", "wrongkind"} {
		o := e.run("", "@"+name, "hi")
		if o.code != ExitConfig || llm.Hits() != 0 {
			t.Fatalf("%s: exit %d hits %d stderr %q", name, o.code, llm.Hits(), o.stderr)
		}
	}
	if o := e.run("", "@ghost", "hi"); !strings.Contains(o.stderr, `profile "nope"`) {
		t.Fatalf("the error names the profile: %q", o.stderr)
	}
}

func TestS16_4_Agent_AProjectSchemaPathCannotLeaveItsDirectory(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say(`{"name":"a","count":1}`))
	secret := e.putFile(filepath.Join(e.work, "outside.json"), nameCountSchema)
	e.projectAgent("up", agentFile("does: text\ndescription: d\nschema: ../../outside.json", "x"))
	e.projectAgent("abs", agentFile("does: text\ndescription: d\nschema: "+secret, "x"))
	for _, name := range []string{"up", "abs"} {
		o := e.run("", "@"+name, "hi")
		if o.code != ExitConfig || !strings.Contains(o.stderr, "schema") || llm.Hits() != 0 {
			t.Fatalf("%s: exit %d hits %d stderr %q", name, o.code, llm.Hits(), o.stderr)
		}
	}
	// a global agent is the person's own, so an absolute path is theirs to choose
	e.globalAgent("mine", agentFile("does: text\ndescription: d\nschema: "+secret, "x"))
	if o := e.run("", "@mine", "hi"); o.code != 0 {
		t.Fatalf("%+v", o)
	}
}

func TestS16_4_Agent_ABadFileIsExit3AndTheErrorDoesNotEchoItsContent(t *testing.T) {
	cases := map[string]string{
		"no frontmatter":    "You review diffs.\n",
		"unclosed":          "---\ndoes: text\ndescription: d\n",
		"no does":           "---\ndescription: d\n---\nx\n",
		"bad does":          "---\ndoes: sound\ndescription: d\n---\nx\n",
		"no description":    "---\ndoes: text\n---\nx\n",
		"two lines":         "---\ndoes: text\ndescription: |\n  one\n  two\n---\nx\n",
		"bad tools":         "---\ndoes: text\ndescription: d\ntools: native\n---\nx\n",
		"tools on an image": "---\ndoes: image\ndescription: d\ntools: none\n---\nx\n",
		"bad schema":        "---\ndoes: text\ndescription: d\nschema: { type: 7 }\n---\nx\n",
		"bad budget":        "---\ndoes: text\ndescription: d\nbudget: { tokens: lots }\n---\nx\n",
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			llm := e.mock("m", testkit.OpenAI, say("x"))
			e.globalAgent("broken", strings.Replace(text, "x\n", "hunter2-secret-body\n", 1))
			o := e.run("", "@broken", "hi")
			if o.code != ExitConfig || llm.Hits() != 0 {
				t.Fatalf("exit %d hits %d stderr %q", o.code, llm.Hits(), o.stderr)
			}
			if strings.Contains(o.stderr, "hunter2-secret-body") {
				t.Fatalf("the error repeats the file's content: %q", o.stderr)
			}
		})
	}
}

func TestS16_4_Agent_ANotFoundAgentIsExit3WithAHint(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	o := e.run("", "@nobody", "hi")
	if o.code != ExitConfig || !strings.Contains(o.stderr, "askx agent list") || llm.Hits() != 0 {
		t.Fatalf("%+v hits %d", o, llm.Hits())
	}
}

func TestS16_0_Agent_SystemWithAnAgentIsExit2(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	e.globalAgent("reviewer", agentFile("does: text\ndescription: d", reviewerBody))
	if o := e.run("", "--system", "other", "@reviewer", "hi"); o.code != ExitUsage || llm.Hits() != 0 {
		t.Fatalf("%+v hits %d", o, llm.Hits())
	}
}

func TestS16_0_Agent_AWordWithAtThatIsNotANameIsExit2NotAPrompt(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	if o := e.run("", "@Reviewer", "hi"); o.code != ExitUsage || llm.Hits() != 0 {
		t.Fatalf("a typo must not become a prompt for the default model: %+v hits %d", o, llm.Hits())
	}
	// an @ inside the prompt is the prompt
	if o := e.run("", "ask @reviewer about it"); o.code != 0 || llm.Hits() != 1 {
		t.Fatalf("%+v", o)
	}
	if got := llm.Last().LastUserText(); got != "ask @reviewer about it" {
		t.Fatalf("%q", got)
	}
}

func TestS16_0_Agent_ADoesOtherThanTextIsNotRunnableYet(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	e.profile("pic", "{does: image, provider: openai, model: gpt-image-1}")
	e.globalAgent("diagram", agentFile("does: image\ndescription: Draw a diagram", "x"))
	if o := e.run("", "@diagram", "auth flow"); o.code != ExitUsage || llm.Hits() != 0 {
		t.Fatalf("%+v hits %d", o, llm.Hits())
	}
}

// --- where agents live (sections 5 and 16.1) ---------------------------------------------------

func TestS16_4_Agent_AProjectAgentOverridesAGlobalOneAndListShowsTheWinner(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	g := e.globalAgent("reviewer", agentFile("does: text\ndescription: global one", "GLOBAL body"))
	p := e.projectAgent("reviewer", agentFile("does: text\ndescription: project one", "PROJECT body"))
	e.globalAgent("only-global", agentFile("does: text\ndescription: g", "x"))

	if o := e.run("", "@reviewer", "hi"); o.code != 0 || ownSystem(llm.Last().System()) != "PROJECT body" {
		t.Fatalf("the project agent runs: %+v / %q", o, llm.Last().System())
	}
	m, _ := e.cmd("agent", "list")
	rows := agentRows(t, m)
	proj, glob := rowFor(rows, "reviewer", "project"), rowFor(rows, "reviewer", "global")
	if proj == nil || glob == nil || proj["active"] != true || glob["active"] != false || proj["path"] != p || glob["path"] != g {
		t.Fatalf("list must show both files and which won: %v", rows)
	}
	if proj["description"] != "project one" || proj["profile"] != "m" {
		t.Fatalf("%v", proj)
	}
	if r := rowFor(rows, "only-global", "global"); r == nil || r["active"] != true {
		t.Fatalf("%v", rows)
	}

	show, o := e.cmd("agent", "show", "reviewer")
	if o.code != 0 || show["source"] != "project" || show["body"] != "PROJECT body" || show["path"] != p {
		t.Fatalf("%v", show)
	}
	if sh, _ := show["shadows"].([]any); len(sh) != 1 || sh[0] != g {
		t.Fatalf("show says what the winner overrides: %v", show)
	}
}

func TestS16_1_Agent_ProjectAgentsAreFoundByWalkingUpFromTheWorkdir(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	repo := filepath.Join(e.home, "outer", "repo")
	e.putFile(filepath.Join(e.home, "outer", ".askx", "agents", "above-repo.md"), agentFile("does: text\ndescription: d", "ABOVE"))
	e.putFile(filepath.Join(repo, ".askx", "agents", "in-repo.md"), agentFile("does: text\ndescription: d", "INREPO"))
	e.putFile(filepath.Join(repo, "src", ".askx", "agents", "in-repo.md"), agentFile("does: text\ndescription: d", "NEARER"))
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(repo, "src", "pkg", "deep")
	e.chdir(deep)

	if o := e.run("", "@in-repo", "hi"); o.code != 0 || ownSystem(llm.Last().System()) != "NEARER" {
		t.Fatalf("the nearest .askx/agents wins: %+v / %q", o, llm.Last().System())
	}
	if o := e.run("", "@above-repo", "hi"); o.code != ExitConfig {
		t.Fatalf("the walk stops at the repository root: %+v", o)
	}

	// --workdir is where the search starts too
	e.chdir(e.work)
	if o := e.run("", "--workdir", filepath.Join(repo, "src", "pkg"), "@in-repo", "hi"); o.code != 0 || ownSystem(llm.Last().System()) != "NEARER" {
		t.Fatalf("%+v / %q", o, llm.Last().System())
	}
	if o := e.run("", "@in-repo", "hi"); o.code != ExitConfig {
		t.Fatalf("from elsewhere the repository's agents are not visible: %+v", o)
	}
}

func TestS16_1_Agent_TheSearchForProjectAgentsStopsAtTheHomeDirectory(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	e.putFile(filepath.Join(filepath.Dir(e.home), ".askx", "agents", "above-home.md"), agentFile("does: text\ndescription: d", "x"))
	e.putFile(filepath.Join(e.home, ".askx", "agents", "at-home.md"), agentFile("does: text\ndescription: d", "x"))
	e.chdir(filepath.Join(e.home, "p", "q"))
	if o := e.run("", "@at-home", "hi"); o.code != 0 {
		t.Fatalf("%+v", o)
	}
	if o := e.run("", "@above-home", "hi"); o.code != ExitConfig {
		t.Fatalf("a directory above the home is not searched: %+v", o)
	}
}

func TestS16_4_Agent_ABrokenProjectAgentNeverFallsBackToTheGlobalOne(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	e.globalAgent("reviewer", agentFile("does: text\ndescription: fine", "GLOBAL"))
	e.projectAgent("reviewer", "no frontmatter at all\n")
	o := e.run("", "@reviewer", "hi")
	if o.code != ExitConfig || llm.Hits() != 0 {
		t.Fatalf("%+v hits %d", o, llm.Hits())
	}
}

// --- the agent commands (section 16.0) ---------------------------------------------------------

func TestS16_0_Agent_AddWritesAFileThatAskxReadsBack(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say(`{"ok":true}`))
	schema := `{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}}}`
	m, o := e.cmd("agent", "add", "reviewer", "--does", "text", "--description", "Review a diff: bugs only",
		"--tools", "none", "--budget", "50k", "--schema", schema, "--body", reviewerBody)
	path := filepath.Join(e.home, "agents", "reviewer.md")
	if o.code != 0 || m["status"] != "ok" || m["path"] != path {
		t.Fatalf("%v %+v", m, o)
	}
	show, _ := e.cmd("agent", "show", "reviewer")
	if show["does"] != "text" || show["description"] != "Review a diff: bugs only" || show["tools"] != "none" ||
		show["body"] != reviewerBody || show["source"] != "global" || show["profile"] != "m" {
		t.Fatalf("%v", show)
	}
	if b, _ := show["budget"].(map[string]any); b["tokens"] != "50k" {
		t.Fatalf("%v", show["budget"])
	}
	if sc, _ := show["schema"].(map[string]any); sc["type"] != "object" {
		t.Fatalf("an inline schema is shown as JSON: %v", show["schema"])
	}
	r, _ := e.ask("", "@reviewer", "go")
	if r.ExitCode != 0 || r.Data == nil || llm.Last().System() == "" || len(llm.Last().ToolNames()) != 0 {
		t.Fatalf("%+v tools %v", r, llm.Last().ToolNames())
	}
}

func TestS16_0_Agent_AddReadsTheBodyFromStdinAndCopiesASchemaFile(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say(`{"name":"a","count":1}`))
	e.writeFile("shape.json", nameCountSchema)
	o := e.run("You extract.\nSecond line.\n", "agent", "add", "extract", "--does", "text", "--description", "d",
		"--schema", e.path("shape.json"), "--body", "-")
	if o.code != 0 {
		t.Fatalf("%+v", o)
	}
	if err := os.Remove(e.path("shape.json")); err != nil {
		t.Fatal(err)
	}
	show, _ := e.cmd("agent", "show", "extract")
	if show["body"] != "You extract.\nSecond line." {
		t.Fatalf("%q", show["body"])
	}
	if r, _ := e.ask("", "@extract", "go"); r.ExitCode != 0 {
		t.Fatalf("the agent keeps its own copy of the schema: %+v", r)
	}
}

func TestS16_0_Agent_AddRefusesWhatItCouldNotReadBackOrWouldOverwrite(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	e.profile("pic", "{does: image, provider: openai, model: gpt-image-1}")
	add := func(args ...string) ran {
		return e.run("", append([]string{"agent", "add"}, args...)...)
	}
	if o := add("reviewer", "--does", "text", "--description", "d"); o.code != 0 {
		t.Fatalf("%+v", o)
	}
	before := e.readFileAbs(filepath.Join(e.home, "agents", "reviewer.md"))
	cases := []struct {
		name string
		args []string
		code int
	}{
		{"exists", []string{"reviewer", "--does", "text", "--description", "other"}, ExitConfig},
		{"bad name", []string{"Bad_Name", "--does", "text", "--description", "d"}, ExitUsage},
		{"no name", []string{"--does", "text", "--description", "d"}, ExitUsage},
		{"no does", []string{"x", "--description", "d"}, ExitUsage},
		{"no description", []string{"x", "--does", "text"}, ExitUsage},
		{"bad does", []string{"x", "--does", "sound", "--description", "d"}, ExitConfig},
		{"bad tools", []string{"x", "--does", "text", "--description", "d", "--tools", "native"}, ExitConfig},
		{"tools on image", []string{"x", "--does", "image", "--description", "d", "--tools", "none"}, ExitConfig},
		{"no such profile", []string{"x", "--does", "text", "--description", "d", "--profile", "nope"}, ExitConfig},
		{"wrong kind of profile", []string{"x", "--does", "text", "--description", "d", "--profile", "pic"}, ExitConfig},
		{"bad budget", []string{"x", "--does", "text", "--description", "d", "--budget", "lots"}, ExitConfig},
		{"bad schema", []string{"x", "--does", "text", "--description", "d", "--schema", `{"type":7}`}, ExitConfig},
		{"missing schema file", []string{"x", "--does", "text", "--description", "d", "--schema", "/nonexistent/s.json"}, ExitIO},
		{"two lines", []string{"x", "--does", "text", "--description", "one\ntwo"}, ExitConfig},
		{"unknown flag", []string{"x", "--does", "text", "--description", "d", "--provider", "openai"}, ExitUsage},
	}
	for _, c := range cases {
		if o := add(c.args...); o.code != c.code {
			t.Errorf("%s: exit %d, want %d (%q)", c.name, o.code, c.code, o.stdout)
		}
	}
	if after := e.readFileAbs(filepath.Join(e.home, "agents", "reviewer.md")); after != before {
		t.Fatal("agent add overwrote an existing agent")
	}
	if _, err := os.Stat(filepath.Join(e.home, "agents", "x.md")); err == nil {
		t.Fatal("a refused agent add left a file")
	}
}

func (e *env) readFileAbs(p string) string {
	e.t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

func TestS16_0_Agent_RemoveDeletesAGlobalAgentAndLeavesAProjectOne(t *testing.T) {
	e := newEnv(t)
	g := e.globalAgent("old", agentFile("does: text\ndescription: d", "x"))
	p := e.projectAgent("repo-owned", agentFile("does: text\ndescription: d", "x"))
	if m, o := e.cmd("agent", "remove", "old"); o.code != 0 || m["removed"] != "old" {
		t.Fatalf("%v %+v", m, o)
	}
	if _, err := os.Stat(g); err == nil {
		t.Fatal("the file is still there")
	}
	if _, o := e.cmd("agent", "remove", "old"); o.code != ExitConfig {
		t.Fatalf("removing what is not there: %+v", o)
	}
	m, o := e.cmd("agent", "remove", "repo-owned")
	if o.code != ExitConfig || !strings.Contains(m["error"].(string), "project agent") {
		t.Fatalf("%v %+v", m, o)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal("a command must not delete a file that belongs to the repository")
	}
}

func TestS16_0_Agent_ListShowsABrokenFileWithItsErrorAndExits3(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	e.globalAgent("good", agentFile("does: text\ndescription: fine", "x"))
	e.globalAgent("bad", "no frontmatter\n")
	e.globalAgent("Not_A_Name", agentFile("does: text\ndescription: d", "x"))
	m, o := e.cmd("agent", "list")
	if o.code != ExitConfig {
		t.Fatalf("exit %d", o.code)
	}
	rows := agentRows(t, m)
	if r := rowFor(rows, "good", "global"); r == nil || r["error"] != nil {
		t.Fatalf("%v", rows)
	}
	if r := rowFor(rows, "bad", "global"); r == nil || r["error"] == nil {
		t.Fatalf("a broken file is listed with its error: %v", rows)
	}
	if r := rowFor(rows, "Not_A_Name", "global"); r == nil || r["error"] == nil {
		t.Fatalf("a file whose name is not a valid agent name is listed with an error: %v", rows)
	}
}

func TestS16_0_Agent_ListWithNoAgentsIsAnEmptyListAndShowOfAMissingOneIsExit3(t *testing.T) {
	e := newEnv(t)
	m, o := e.cmd("agent", "list")
	if o.code != 0 || m["status"] != "ok" || len(agentRows(t, m)) != 0 {
		t.Fatalf("%v %+v", m, o)
	}
	if m2, o := e.cmd("agent"); o.code != 0 || m2["agents"] == nil {
		t.Fatalf("agent with no verb is agent list: %v %+v", m2, o)
	}
	if _, o := e.cmd("agent", "show", "ghost"); o.code != ExitConfig {
		t.Fatalf("%+v", o)
	}
	if _, o := e.cmd("agent", "frobnicate"); o.code != ExitUsage {
		t.Fatalf("%+v", o)
	}
}

// --- host agents (export and install) -----------------------------------------------------------

// hostHome makes the host directories that count as installed: ~/.claude and ~/.codex.
func (e *env) hostHome(hosts ...string) {
	e.t.Helper()
	for _, h := range hosts {
		if err := os.MkdirAll(filepath.Join(e.home, h), 0o755); err != nil {
			e.t.Fatal(err)
		}
	}
}

func TestS16_0_Agent_ExportWritesADefinitionIntoEachDetectedHost(t *testing.T) {
	e := newEnv(t)
	e.hostHome(".claude", ".codex")
	e.globalAgent("reviewer", agentFile(`does: text
description: 'Review a diff: "bugs" only'`, reviewerBody))
	e.globalAgent("my_helper", agentFile("does: text\ndescription: Helps", "x"))
	e.projectAgent("repo-only", agentFile("does: text\ndescription: d", "x"))

	m, o := e.cmd("agent", "export")
	if o.code != 0 || m["status"] != "ok" {
		t.Fatalf("%v %+v", m, o)
	}
	claude := filepath.Join(e.home, ".claude", "agents", "askx-reviewer.md")
	b := e.readFileAbs(claude)
	front := strings.SplitN(b, "---", 3)
	var fm map[string]any
	if len(front) != 3 || yaml.Unmarshal([]byte(front[1]), &fm) != nil {
		t.Fatalf("Claude Code reads YAML frontmatter: %q", b)
	}
	if fm["name"] != "askx-reviewer" || fm["description"] != `Review a diff: "bugs" only` || fm["tools"] != "Bash" {
		t.Fatalf("%v", fm)
	}
	if !strings.Contains(front[2], "askx @reviewer") {
		t.Fatalf("the definition runs the agent: %q", front[2])
	}

	var doc map[string]any
	if err := toml.Unmarshal([]byte(e.readFileAbs(filepath.Join(e.home, ".codex", "agents", "askx-reviewer.toml"))), &doc); err != nil {
		t.Fatalf("Codex reads TOML: %v", err)
	}
	if doc["name"] != "askx-reviewer" || doc["description"] != `Review a diff: "bugs" only` || !strings.Contains(doc["developer_instructions"].(string), "askx @reviewer") {
		t.Fatalf("%v", doc)
	}

	if _, err := os.Stat(filepath.Join(e.home, ".claude", "agents", "askx-my-helper.md")); err != nil {
		t.Fatal("an underscore in the name becomes a hyphen in the host's name")
	}
	if _, err := os.Stat(filepath.Join(e.home, ".config", "opencode", "agent")); err == nil {
		t.Fatal("exported into a host that is not installed")
	}
	if _, err := os.Stat(filepath.Join(e.home, ".claude", "agents", "askx-repo-only.md")); err == nil {
		t.Fatal("a project agent belongs to its repository and does not go into the person's own host directory")
	}
}

func TestS16_0_Agent_ExportDirTakesTheFormatFromItsPathAndIncludesProjectAgents(t *testing.T) {
	e := newEnv(t)
	e.globalAgent("reviewer", agentFile("does: text\ndescription: d", "x"))
	e.projectAgent("repo-only", agentFile("does: text\ndescription: d", "x"))
	for dir, file := range map[string]string{
		".claude/agents":          "askx-repo-only.md",
		".codex/agents":           "askx-repo-only.toml",
		".opencode/agent":         "askx-repo-only.md",
		"anything/else":           "askx-repo-only.md",
		"sub/dir/.claude/agents/": "askx-reviewer.md",
	} {
		m, o := e.cmd("agent", "export", "--dir", dir)
		if o.code != 0 || m["status"] != "ok" {
			t.Fatalf("%s: %v %+v", dir, m, o)
		}
		if _, err := os.Stat(filepath.Join(e.work, dir, file)); err != nil {
			t.Errorf("%s: %v", dir, err)
		}
	}
	b := e.readFile(".opencode/agent/askx-reviewer.md")
	if !strings.Contains(b, "mode: subagent") || !strings.Contains(b, "askx @reviewer") {
		t.Fatalf("%q", b)
	}
}

func TestS16_0_Agent_ExportKeepsTheHostInSyncAndLeavesOtherFilesAlone(t *testing.T) {
	e := newEnv(t)
	e.hostHome(".claude")
	dir := filepath.Join(e.home, ".claude", "agents")
	e.globalAgent("one", agentFile("does: text\ndescription: d", "x"))
	e.globalAgent("two", agentFile("does: text\ndescription: d", "x"))
	handmade := e.putFile(filepath.Join(dir, "askx-handmade.md"), "---\nname: askx-handmade\n---\nwritten by a person\n")
	other := e.putFile(filepath.Join(dir, "reviewer.md"), "mine\n")
	if o := e.run("", "agent", "export"); o.code != 0 {
		t.Fatalf("%+v", o)
	}
	if o := e.run("", "agent", "remove", "two"); o.code != 0 {
		t.Fatalf("%+v", o)
	}
	m, o := e.cmd("agent", "export")
	if o.code != 0 {
		t.Fatalf("%+v", o)
	}
	if rm, _ := m["removed"].([]any); len(rm) != 1 || filepath.Base(rm[0].(string)) != "askx-two.md" {
		t.Fatalf("the file of a removed agent goes: %v", m)
	}
	for _, p := range []string{filepath.Join(dir, "askx-one.md"), handmade, other} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s must stay: %v", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "askx-two.md")); err == nil {
		t.Error("a stale export stayed")
	}
}

func TestS16_0_Agent_ExportRefusesTwoAgentsWithTheSameHostName(t *testing.T) {
	e := newEnv(t)
	e.hostHome(".claude")
	e.globalAgent("a_b", agentFile("does: text\ndescription: d", "x"))
	e.globalAgent("a-b", agentFile("does: text\ndescription: d", "x"))
	o := e.run("", "agent", "export")
	if o.code != ExitConfig || !strings.Contains(o.stdout, "askx-a-b") {
		t.Fatalf("%+v", o)
	}
	if _, err := os.Stat(filepath.Join(e.home, ".claude", "agents")); err == nil {
		t.Fatal("nothing is written when the export is refused")
	}
}

func TestS16_0_Agent_ExportRefusesABrokenAgentBeforeWritingAnything(t *testing.T) {
	e := newEnv(t)
	e.hostHome(".claude")
	e.globalAgent("good", agentFile("does: text\ndescription: d", "x"))
	e.globalAgent("bad", "no frontmatter\n")
	if o := e.run("", "agent", "export"); o.code != ExitConfig {
		t.Fatalf("%+v", o)
	}
	if _, err := os.Stat(filepath.Join(e.home, ".claude", "agents")); err == nil {
		t.Fatal("a half export was written")
	}
}

func TestS16_0_Install_ExportsTheGlobalAgentsAndUninstallRemovesThem(t *testing.T) {
	e := newEnv(t)
	e.hostHome(".claude", ".codex")
	e.globalAgent("reviewer", agentFile("does: text\ndescription: d", "x"))
	e.projectAgent("repo-only", agentFile("does: text\ndescription: d", "x"))
	m, o := e.cmd("install")
	if o.code != 0 {
		t.Fatalf("%v %+v", m, o)
	}
	files := []string{
		filepath.Join(e.home, ".claude", "skills", "askx", "SKILL.md"),
		filepath.Join(e.home, ".codex", "skills", "askx", "SKILL.md"),
		filepath.Join(e.home, ".claude", "agents", "askx-reviewer.md"),
		filepath.Join(e.home, ".codex", "agents", "askx-reviewer.toml"),
	}
	for _, f := range files {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("install did not write %s", f)
		}
	}
	if _, err := os.Stat(filepath.Join(e.home, ".claude", "agents", "askx-repo-only.md")); err == nil {
		t.Error("install exported a project agent")
	}
	handmade := e.putFile(filepath.Join(e.home, ".claude", "agents", "askx-mine.md"), "no marker here\n")

	if m, o := e.cmd("uninstall"); o.code != 0 || len(m["removed"].([]any)) != 4 {
		t.Fatalf("%v %+v", m, o)
	}
	for _, f := range files {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("uninstall left %s", f)
		}
	}
	if _, err := os.Stat(handmade); err != nil {
		t.Error("uninstall removed a file askx did not write")
	}
}

func TestS16_0_Install_ABrokenAgentIsExit3AndNothingIsInstalled(t *testing.T) {
	e := newEnv(t)
	e.hostHome(".claude")
	e.globalAgent("bad", "no frontmatter\n")
	if o := e.run("", "install"); o.code != ExitConfig {
		t.Fatalf("%+v", o)
	}
	if _, err := os.Stat(filepath.Join(e.home, ".claude", "skills", "askx")); err == nil {
		t.Fatal("the skill was installed although the agents were refused")
	}
}

// --- the file format (section 16.4) --------------------------------------------------------------

func TestS16_4_Agent_FileFormatEdgeCases(t *testing.T) {
	read := func(text string) (*Agent, error) {
		return parseAgent("x", "/home/x.md", agentGlobal, []byte(text))
	}
	// a BOM, CRLF line ends and a --- line inside the body are all fine
	a, err := read("\xef\xbb\xbf---\r\ndoes: text\r\ndescription: d\r\n---\r\nline one\r\n---\r\nline two\r\n")
	if err != nil || a.Body != "line one\n---\nline two" {
		t.Fatalf("%v %+v", err, a)
	}
	// a folded description is one line
	if a, err := read("---\ndoes: text\ndescription: >\n  one\n  line\n---\n"); err != nil || a.Description != "one line" {
		t.Fatalf("%v %+v", err, a)
	}
	// the frontmatter may be empty only if it still names does and description
	if _, err := read("---\n---\nbody\n"); err == nil {
		t.Fatal("an empty frontmatter is not an agent")
	}
	// names
	for _, n := range []string{"a", "a1", "a-b", "a_b", "0x"} {
		if _, err := parseAgent(n, "/p/"+n+".md", agentGlobal, []byte("---\ndoes: text\ndescription: d\n---\n")); err != nil {
			t.Errorf("%q should be a name: %v", n, err)
		}
	}
	for _, n := range []string{"", "-a", "_a", "A", "a b", "a.b", "a/b"} {
		if _, err := parseAgent(n, "/p/x.md", agentGlobal, []byte("---\ndoes: text\ndescription: d\n---\n")); err == nil {
			t.Errorf("%q is not a name", n)
		}
	}
}

func TestS16_4_Agent_RenderAndParseAreInverse(t *testing.T) {
	schema := `{"properties":{"ok":{"type":"boolean"}},"required":["ok"],"type":"object"}`
	in := &Agent{Name: "r", Does: DoesText, Description: "Review: a \"diff\" for bugs", Profile: "m", Model: "x-1", Tools: ToolsNone,
		Schema: schema, Budget: &BudgetLimits{Tokens: "50k", USD: "0.25"}, Body: "Line one.\n\n---\nLine two."}
	data, err := in.render()
	if err != nil {
		t.Fatal(err)
	}
	out, err := parseAgent("r", "/p/r.md", agentGlobal, data)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	var a, b map[string]any
	ja, _ := json.Marshal(in)
	jb, _ := json.Marshal(out)
	json.Unmarshal(ja, &a)
	json.Unmarshal(jb, &b)
	for _, k := range []string{"source", "path"} {
		delete(a, k)
		delete(b, k)
	}
	if !jsonEqual(a, b) {
		t.Fatalf("\n in: %v\nout: %v\n%s", a, b, data)
	}
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
