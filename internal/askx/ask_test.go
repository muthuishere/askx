package askx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// forEachWire runs fn once per provider wire, as subtests, with a fresh env and a mock LLM.
func forEachWire(t *testing.T, turns []testkit.Turn, fn func(t *testing.T, e *env, llm *testkit.LLM)) {
	t.Helper()
	for _, w := range testkit.Wires {
		t.Run(string(w), func(t *testing.T) {
			e := newEnv(t)
			fn(t, e, e.mock("m", w, turns...))
		})
	}
}

func toolNamesOf(r testkit.Request) map[string]bool {
	m := map[string]bool{}
	for _, n := range r.ToolNames() {
		m[n] = true
	}
	return m
}

// --- the ask path (spec sections 2 and 16.0) -------------------------------------------------

func TestS16_0_Ask_AnswerIsPrintedAndToolsAreOfferedByDefault(t *testing.T) {
	forEachWire(t, []testkit.Turn{say("Paris.")}, func(t *testing.T, e *env, llm *testkit.LLM) {
		o := e.run("", "capital of France?")
		if o.code != 0 || o.stdout != "Paris.\n" || o.stderr != "" {
			t.Fatalf("%+v", o)
		}
		if llm.Hits() != 1 {
			t.Fatalf("a plain question is one completion, got %d", llm.Hits())
		}
		req := llm.Last()
		if req.Model() != "mock-small" || !strings.Contains(req.LastUserText(), "capital of France?") {
			t.Fatalf("model %q, user text %q", req.Model(), req.LastUserText())
		}
		names := toolNamesOf(req)
		for _, want := range []string{"read", "write", "edit", "bash", "grep", "glob"} {
			if !names[want] {
				t.Errorf("%q not offered by default (have %v)", want, names)
			}
		}
	})
}

func TestS16_8_Result_HasEveryField(t *testing.T) {
	forEachWire(t, []testkit.Turn{say("hi")}, func(t *testing.T, e *env, llm *testkit.LLM) {
		o := e.run("", "--json", "hello")
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(o.stdout), &raw); err != nil {
			t.Fatalf("%q: %v", o.stdout, err)
		}
		for _, k := range []string{"status", "answer", "data", "files", "type", "agent", "profile", "model", "session", "run_id",
			"call_id", "turns", "duration_ms", "usage", "usd", "usd_source", "tool_calls", "pending", "exit_code"} {
			if _, ok := raw[k]; !ok {
				t.Errorf("field %q missing from %s", k, o.stdout)
			}
		}
		for k, want := range map[string]string{"data": "null", "files": "[]", "tool_calls": "[]", "pending": "null", "status": `"ok"`,
			"answer": `"hi"`, "type": `"text"`, "agent": `""`, "profile": `"m"`, "session": `""`, "turns": "1", "usd": "0",
			"usd_source": `"none"`, "exit_code": "0"} {
			if string(raw[k]) != want {
				t.Errorf("%s = %s, want %s", k, raw[k], want)
			}
		}
		var u struct {
			In, Out, Cached, Total int64
			Estimated              bool
		}
		var wire struct {
			Usage map[string]any `json:"usage"`
			Run   string         `json:"run_id"`
			Call  string         `json:"call_id"`
		}
		json.Unmarshal([]byte(o.stdout), &wire)
		if len(wire.Usage) != 5 {
			t.Errorf("usage = %v", wire.Usage)
		}
		_ = u
		if wire.Run == "" || wire.Call == "" || wire.Run == wire.Call {
			t.Errorf("run_id %q call_id %q", wire.Run, wire.Call)
		}
	})
}

func TestS16_7_Tokens_InCountsTheCachedPartOnBothWires(t *testing.T) {
	turn := testkit.Turn{Text: "ok", Usage: &testkit.Usage{In: 100, Out: 20, Cached: 40}}
	forEachWire(t, []testkit.Turn{turn}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r, _ := e.ask("", "hi")
		want := Usage{In: 100, Out: 20, Cached: 40, Total: 120}
		if r.Usage != want {
			t.Fatalf("usage = %+v, want %+v", r.Usage, want)
		}
	})
}

func TestS16_0_Ask_ProfileFlagPicksTheProfile(t *testing.T) {
	e := newEnv(t)
	a := e.mock("a", testkit.OpenAI, say("from a"))
	b := e.mock("b", testkit.Anthropic, say("from b"))
	if o := e.run("", "hi"); o.stdout != "from a\n" {
		t.Fatalf("the default is the first text profile: %+v", o)
	}
	r, _ := e.ask("", "-p", "b", "hi")
	if r.Answer != "from b" || r.Profile != "b" || a.Hits() != 1 || b.Hits() != 1 {
		t.Fatalf("%+v hits a=%d b=%d", r, a.Hits(), b.Hits())
	}
}

func TestS16_0_Ask_ModelFlagOverridesTheProfileModel(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	r, _ := e.ask("", "--model", "other-model", "hi")
	if llm.Last().Model() != "other-model" || r.Model != "other-model" {
		t.Fatalf("model %q / %q", llm.Last().Model(), r.Model)
	}
}

func TestS16_0_Ask_SystemFlagReplacesTheSystemPrompt(t *testing.T) {
	forEachWire(t, []testkit.Turn{say("x")}, func(t *testing.T, e *env, llm *testkit.LLM) {
		e.run("", "hi")
		if !strings.Contains(llm.Last().System(), "Answer briefly") {
			t.Fatalf("default system prompt missing: %q", llm.Last().System())
		}
		e.run("", "--system", "You are a pirate.", "hi")
		got := llm.Last().System()
		if got != "You are a pirate." {
			t.Fatalf("system = %q", got)
		}
	})
}

// --- config problems --------------------------------------------------------------------------

func TestS16_2_Config_NoProfileIsExit3WithAHint(t *testing.T) {
	e := newEnv(t)
	o := e.run("", "hi")
	if o.code != ExitConfig || !strings.Contains(o.stderr, "askx init") {
		t.Fatalf("%+v", o)
	}
	r, _ := e.ask("", "hi")
	if r.Status != StatusError || r.ExitCode != ExitConfig || r.Error == "" {
		t.Fatalf("%+v", r)
	}
}

func TestS16_2_Config_UnknownKeyIsExit3AndNamesTheKey(t *testing.T) {
	for name, yml := range map[string]string{
		"top level": "frobnicate: 1\n",
		"profile":   "profiles:\n  m: {does: text, provider: openai, url: http://x/v1, model: m, bogus: 1}\n",
		"audit":     "audit: {contnet: true}\n",
	} {
		e := newEnv(t)
		if err := os.WriteFile(configPath(e.home), []byte(yml), 0o600); err != nil {
			t.Fatal(err)
		}
		o := e.run("", "hi")
		key := map[string]string{"top level": "frobnicate", "profile": "bogus", "audit": "contnet"}[name]
		if o.code != ExitConfig || !strings.Contains(o.stderr, key) {
			t.Errorf("%s: %+v", name, o)
		}
	}
}

func TestS16_1_Files_OnlyProfilesYamlIsExit3AndSaysAskxInit(t *testing.T) {
	e := newEnv(t)
	os.WriteFile(filepath.Join(e.home, "profiles.yaml"), []byte("profiles: {}\n"), 0o600)
	o := e.run("", "hi")
	if o.code != ExitConfig || !strings.Contains(o.stderr, "askx init") || strings.Count(strings.TrimSpace(o.stderr), "\n") != 0 {
		t.Fatalf("one line telling the user to run askx init: %+v", o)
	}
	if _, err := os.Stat(configPath(e.home)); err == nil {
		t.Fatal("a call must not create or migrate the config")
	}
}

func TestS16_2_Config_ABadValueIsExit3AndNamesTheKey(t *testing.T) {
	for yml, key := range map[string]string{
		"approve: maybe\n": "approve", "tools: everything\n": "tools", "budget: {tokens: lots}\n": "budget.tokens",
		"depth: -1\n": "depth",
	} {
		e := newEnv(t)
		os.WriteFile(configPath(e.home), []byte(yml), 0o600)
		o := e.run("", "hi")
		if o.code != ExitConfig || !strings.Contains(o.stderr, key) {
			t.Errorf("%q: %+v", yml, o)
		}
	}
}

// --- tools (section 6) ------------------------------------------------------------------------

func TestS6_Tools_NoneSendsNoTools(t *testing.T) {
	forEachWire(t, []testkit.Turn{say("x")}, func(t *testing.T, e *env, llm *testkit.LLM) {
		e.run("", "--tools", "none", "hi")
		if n := llm.Last().ToolNames(); len(n) != 0 {
			t.Fatalf("--tools none still sent %v", n)
		}
	})
}

func TestS6_Tools_EachModeGivesTheModelItsToolList(t *testing.T) {
	standard := []string{"apply_patch", "bash", "edit", "glob", "grep", "question", "read", "todowrite", "webfetch", "write"}
	want := map[string][]string{
		ToolsStandard: standard,
		ToolsNone:     {},
		ToolsFreehand: append(append([]string{}, standard...), "history"),
		ToolsCode:     {"Poll", "REPL"},
	}
	for mode, names := range want {
		t.Run(mode, func(t *testing.T) {
			e := newEnv(t)
			llm := e.mock("m", testkit.OpenAI, say("x"))
			r, o := e.ask("", "--tools", mode, "hi")
			if r.ExitCode == ExitConfig && (mode == ToolsFreehand || mode == ToolsCode) {
				t.Skipf("this machine cannot host the %s harness: %s", mode, r.Error) // needs a shell or a JS runtime
			}
			if o.code != 0 {
				t.Fatalf("%+v", o)
			}
			got := append([]string{}, llm.Last().ToolNames()...)
			sort.Strings(got)
			sort.Strings(names)
			if strings.Join(got, ",") != strings.Join(names, ",") {
				t.Fatalf("--tools %s gave %v, want %v", mode, got, names)
			}
		})
	}
}

func TestS6_Tools_FlagBeatsProfileBeatsGlobal(t *testing.T) {
	e := newEnv(t)
	e.set("tools: none")
	llm := e.mock("m", testkit.OpenAI, say("x"))
	e.run("", "hi")
	if n := llm.Last().ToolNames(); len(n) != 0 {
		t.Fatalf("global tools: none: %v", n)
	}
	e.profile("m", "{does: text, provider: openai, url: "+llm.URL()+", model: mock-small, tools: standard}")
	e.run("", "hi")
	if !toolNamesOf(llm.Last())["bash"] {
		t.Fatalf("the profile's tools: standard beats the global none: %v", llm.Last().ToolNames())
	}
	e.run("", "--tools", "none", "hi")
	if n := llm.Last().ToolNames(); len(n) != 0 {
		t.Fatalf("the flag beats the profile: %v", n)
	}
}

func TestS6_Tools_ABadModeIsExit2(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	if o := e.run("", "--tools", "bogus", "hi"); o.code != ExitUsage || llm.Hits() != 0 {
		t.Fatalf("%+v hits %d", o, llm.Hits())
	}
}

// --- input ------------------------------------------------------------------------------------

func TestS16_0_Input_PromptFileAndStdinAreJoinedInOrder(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("summary"))
	e.writeFile("notes.txt", "FILE-BODY-123")
	r, _ := e.ask("STDIN-BODY-456", "summarize", "-f", "notes.txt")
	if r.ExitCode != 0 || r.Answer != "summary" {
		t.Fatalf("%+v", r)
	}
	u := llm.Last().LastUserText()
	i, j, k := strings.Index(u, "summarize"), strings.Index(u, "FILE-BODY-123"), strings.Index(u, "STDIN-BODY-456")
	if i < 0 || j < 0 || k < 0 || !(i < j && j < k) {
		t.Fatalf("prompt, file and stdin must all be there, in that order: %q", u)
	}
}

func TestS16_0_Input_PipedStdinAloneIsThePrompt(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	if o := e.run("just stdin"); o.code != 0 {
		t.Fatalf("%+v", o)
	}
	if got := llm.Last().LastUserText(); !strings.Contains(got, "just stdin") || strings.Contains(got, "<stdin>") {
		t.Fatalf("user text = %q", got)
	}
}

func TestS16_0_Input_DashFileReadsStdinAsAFile(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	if o := e.run("PIPED-TEXT", "what is this", "-f", "-"); o.code != 0 {
		t.Fatalf("%+v", o)
	}
	u := llm.Last().LastUserText()
	if !strings.Contains(u, "what is this") || strings.Count(u, "PIPED-TEXT") != 1 {
		t.Fatalf("stdin must arrive once, as an attachment to the prompt: %q", u)
	}
}

func TestS12_Exit_NoInputIsExit2(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	r, o := e.ask("")
	if o.code != ExitUsage || r.Status != StatusError || llm.Hits() != 0 {
		t.Fatalf("%+v %+v", r, o)
	}
}

func TestS12_Exit_UnreadableInputIsExit5(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	r, o := e.ask("", "-f", "missing.txt", "read it")
	if o.code != ExitIO || r.Status != StatusError || llm.Hits() != 0 {
		t.Fatalf("%+v %+v", r, o)
	}
}

func TestS12_Exit_BadFlagsAreExit2(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	for _, args := range [][]string{
		{"--nosuchflag", "hi"}, {"--approve", "maybe", "hi"}, {"--budget", "banana", "hi"}, {"--budget", "$0", "hi"},
		{"-f"}, {"--tools"},
	} {
		if o := e.run("", args...); o.code != ExitUsage {
			t.Errorf("%v: %+v", args, o)
		}
	}
	if llm.Hits() != 0 {
		t.Fatalf("a bad flag must not reach the model (%d hits)", llm.Hits())
	}
}

// --- -o, files the tools change ---------------------------------------------------------------

func TestS16_0_Out_WritesTheAnswerToTheFile(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("# Title\nbody"))
	o := e.run("", "write a doc", "-o", "out/doc.md")
	if o.code != 0 || o.stdout != "" {
		t.Fatalf("with -o stdout prints nothing: %+v", o)
	}
	if got := e.readFile("out/doc.md"); got != "# Title\nbody\n" {
		t.Fatalf("file = %q", got)
	}
	if !strings.Contains(llm.Last().System(), "doc.md") {
		t.Fatalf("the model is told the reply is the file: %q", llm.Last().System())
	}
	r, _ := e.ask("", "write a doc", "-o", "out/doc2.md")
	if r.Answer != "" || len(r.Files) != 1 || r.Files[0] != "out/doc2.md" {
		t.Fatalf("answer %q files %v", r.Answer, r.Files)
	}
}

func TestS16_0_Out_ToolWrittenFilesAreListedRelativeToTheWorkdir(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, call("write", map[string]any{"path": "src/a.txt", "content": "hello"}), say("created"))
	r, _ := e.ask("", "create src/a.txt saying hello")
	if r.ExitCode != 0 || e.readFile("src/a.txt") != "hello" {
		t.Fatalf("%+v", r)
	}
	if len(r.Files) != 1 || r.Files[0] != "src/a.txt" {
		t.Fatalf("files = %v", r.Files)
	}
	if len(r.ToolCalls) != 1 || r.ToolCalls[0].Name != "write" || !r.ToolCalls[0].OK || r.ToolCalls[0].Decision != "allow" {
		t.Fatalf("tool_calls = %+v", r.ToolCalls)
	}
	if r.Turns != 2 {
		t.Fatalf("turns = %d", r.Turns)
	}
}

// --- sessions ---------------------------------------------------------------------------------

func TestS16_0_Session_ContinuesAConversationOnBothWires(t *testing.T) {
	forEachWire(t, []testkit.Turn{say("first answer"), say("second answer")}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r1, _ := e.ask("", "--session", "s1", "remember the number 42")
		if r1.Session != "s1" || r1.Answer != "first answer" {
			t.Fatalf("%+v", r1)
		}
		r2, _ := e.ask("", "--session", "s1", "what number?")
		if r2.Session != "s1" || r2.Answer != "second answer" {
			t.Fatalf("%+v", r2)
		}
		second := llm.Last()
		var all []string
		for _, m := range second.Messages() {
			b, _ := json.Marshal(m)
			all = append(all, string(b))
		}
		if h := strings.Join(all, "\n"); !strings.Contains(h, "remember the number 42") || !strings.Contains(h, "first answer") {
			t.Fatalf("the second call must carry the first exchange:\n%s", h)
		}
		m, _ := e.cmd("session", "list")
		if !strings.Contains(mustJSON(m), `"s1"`) {
			t.Fatalf("session list: %v", m)
		}
	})
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

// --- --schema ---------------------------------------------------------------------------------

const nameCountSchema = `{"type":"object","properties":{"name":{"type":"string"},"count":{"type":"integer"}},"required":["name","count"],"additionalProperties":false}`

func TestS16_0_Schema_ValidAnswerIsUnwrappedAndParsedIntoData(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("```json\n{\"name\": \"askx\", \"count\": 3}\n```"))
	o := e.run("", "--schema", nameCountSchema, "extract")
	var got map[string]any
	if o.code != 0 || json.Unmarshal([]byte(strings.TrimSpace(o.stdout)), &got) != nil || got["name"] != "askx" || got["count"] != float64(3) {
		t.Fatalf("inline schema, text mode: %+v", o)
	}

	file := filepath.Join(t.TempDir(), "out.schema.json")
	os.WriteFile(file, []byte(nameCountSchema), 0o600)
	e2 := newEnv(t)
	e2.mock("m", testkit.OpenAI, say(`{"name":"demo","count":7}`))
	r, _ := e2.ask("", "--schema", file, "extract")
	data, _ := r.Data.(map[string]any)
	if r.ExitCode != 0 || data["name"] != "demo" || data["count"] != float64(7) {
		t.Fatalf("schema file: %+v", r)
	}

	e3 := newEnv(t)
	e3.mock("m", testkit.OpenAI, say(`{"name":"fileout","count":1}`))
	if o := e3.run("", "--schema", nameCountSchema, "-o", "result.json", "extract"); o.code != 0 {
		t.Fatalf("%+v", o)
	}
	if !strings.Contains(e3.readFile("result.json"), `"fileout"`) {
		t.Fatalf("validated JSON expected in the file: %q", e3.readFile("result.json"))
	}
}

func TestS16_0_Schema_AnInvalidAnswerIsRepairedOrFails(t *testing.T) {
	schema := `{"type":"object","properties":{"ok":{"type":"boolean"},"score":{"type":"integer"}},"required":["ok","score"]}`
	forEachWire(t, []testkit.Turn{say(`{"ok":true,"score":"not-an-int"}`), say(`{"ok":true,"score":42}`)}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r, _ := e.ask("", "--schema", schema, "rate this")
		data, _ := r.Data.(map[string]any)
		if r.ExitCode != 0 || r.Turns != 2 || data["score"] != float64(42) {
			t.Fatalf("one repair turn expected: %+v", r)
		}
	})

	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say(`not json`), say(`still not json`), say(`{"ok":"wrong-type"}`))
	r, _ := e.ask("", "--schema", schema, "rate this")
	if r.ExitCode != ExitError || !strings.Contains(r.Error, "schema validation failed") || r.Data != nil {
		t.Fatalf("never an unvalidated answer: %+v", r)
	}
	if llm.Hits() != 3 {
		t.Fatalf("the first try and two repairs, got %d", llm.Hits())
	}

	e2 := newEnv(t)
	llm2 := e2.mock("m", testkit.OpenAI, say("x"))
	for _, spec := range []string{`{"type": 12345}`, "/nonexistent/path/schema.json"} {
		if o := e2.run("", "--schema", spec, "hello"); o.code != ExitConfig {
			t.Errorf("%s: %+v", spec, o)
		}
	}
	if llm2.Hits() != 0 {
		t.Fatal("a bad schema must not reach the model")
	}
}

// --- --stream ---------------------------------------------------------------------------------

func TestS16_8_Stream_TextThenDoneCarryingTheObject(t *testing.T) {
	forEachWire(t, []testkit.Turn{say("hello world")}, func(t *testing.T, e *env, llm *testkit.LLM) {
		o := e.run("", "--stream", "hi")
		evs := events(t, o.stdout)
		if o.code != 0 || len(evs) < 2 {
			t.Fatalf("%+v", o)
		}
		var text string
		for _, ev := range evs[:len(evs)-1] {
			if ev["type"] != "text" {
				t.Fatalf("only text before the end: %v", ev)
			}
			text += ev["delta"].(string)
		}
		last := evs[len(evs)-1]
		res, _ := last["result"].(map[string]any)
		if text != "hello world" || last["type"] != "done" || res["status"] != "ok" || res["answer"] != "hello world" || res["exit_code"] != float64(0) {
			t.Fatalf("text %q, last %v", text, last)
		}
		if !llm.Last().Stream() {
			t.Fatal("the request was not a streaming one")
		}
	})
}

func TestS16_8_Stream_ToolCallAndResultEventsAreRedacted(t *testing.T) {
	forEachWire(t, []testkit.Turn{call("bash", map[string]any{"command": "echo API_KEY=supersecretvalue123 >/dev/null; echo ok"}), say("finished")}, func(t *testing.T, e *env, llm *testkit.LLM) {
		o := e.run("", "--stream", "go")
		if strings.Contains(o.stdout, "supersecretvalue123") {
			t.Fatalf("secret on the stream:\n%s", o.stdout)
		}
		var types []string
		for _, ev := range events(t, o.stdout) {
			if ev["type"] != "text" {
				types = append(types, ev["type"].(string))
			}
		}
		if strings.Join(types, ",") != "tool_call,tool_result,done" {
			t.Fatalf("events: %v\n%s", types, o.stdout)
		}
	})
}

func TestS16_8_Stream_ADeniedCallEmitsDeniedAndDoneWithStatusDenied(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, call("bash", map[string]any{"command": "sudo touch /etc/x"}), say("fine"))
	o := e.run("", "--stream", "go")
	evs := events(t, o.stdout)
	if o.code != ExitDenied || llm.Hits() != 1 {
		t.Fatalf("%+v hits %d", o, llm.Hits())
	}
	var sawDenied bool
	for _, ev := range evs {
		sawDenied = sawDenied || ev["type"] == "denied"
	}
	last := evs[len(evs)-1]
	res, _ := last["result"].(map[string]any)
	if !sawDenied || last["type"] != "done" || res["status"] != "denied" || res["exit_code"] != float64(ExitDenied) {
		t.Fatalf("%s", o.stdout)
	}
}

func TestS16_8_Stream_AFailureEndsWithAnErrorEventCarryingTheExitCode(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, testkit.Turn{Status: 400, Error: "bad request from mock"})
	o := e.run("", "--stream", "hi")
	evs := events(t, o.stdout)
	last := evs[len(evs)-1]
	res, _ := last["result"].(map[string]any)
	if o.code != ExitError || last["type"] != "error" || last["exit_code"] != float64(ExitError) || res["status"] != "error" || !strings.Contains(last["error"].(string), "bad request from mock") {
		t.Fatalf("%+v", o)
	}
	// a config problem is also one error event, not a text message
	e2 := newEnv(t)
	o2 := e2.run("", "--stream", "hi")
	last2 := events(t, o2.stdout)
	if o2.code != ExitConfig || last2[len(last2)-1]["type"] != "error" || last2[len(last2)-1]["exit_code"] != float64(ExitConfig) {
		t.Fatalf("%+v", o2)
	}
}

func TestS16_8_Stream_SessionContinues(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("one"), say("two"))
	e.run("", "--stream", "--session", "st", "remember blue")
	o := e.run("", "--stream", "--session", "st", "what colour?")
	evs := events(t, o.stdout)
	res, _ := evs[len(evs)-1]["result"].(map[string]any)
	if res["session"] != "st" || res["answer"] != "two" {
		t.Fatalf("%s", o.stdout)
	}
	b, _ := json.Marshal(llm.Last().Messages())
	if !strings.Contains(string(b), "remember blue") {
		t.Fatal("the second streamed call must carry the first exchange")
	}
}

// --- failures and limits (section 12) ---------------------------------------------------------

func TestS12_Exit_AnEndpointFailureIsExit1WithTheReason(t *testing.T) {
	forEachWire(t, []testkit.Turn{{Status: 400, Error: "model says no"}}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r, o := e.ask("", "hi")
		if o.code != ExitError || r.Status != StatusError || !strings.Contains(r.Error, "model says no") {
			t.Fatalf("%+v %+v", r, o)
		}
		if o2 := e.run("", "hi"); o2.stdout != "" || !strings.Contains(o2.stderr, "model says no") {
			t.Fatalf("text mode: the error goes to stderr, stdout stays empty: %+v", o2)
		}
	})
}

func TestS12_Exit_TheTokenBudgetStopsTheRunWithExit4AndKeepsTheUsage(t *testing.T) {
	big := &testkit.Usage{In: 60, Out: 50}
	forEachWire(t, []testkit.Turn{
		{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": "echo hi"}}}, Usage: big}, {Text: "never", Usage: big},
	}, func(t *testing.T, e *env, llm *testkit.LLM) {
		r, o := e.ask("", "--budget", "100", "go")
		if o.code != ExitIncomplete || r.Status != StatusIncomplete || r.ExitCode != ExitIncomplete {
			t.Fatalf("%+v %+v", r, o)
		}
		if r.Usage.Total != 110 || r.Usage.In != 60 || r.Usage.Out != 50 || r.Turns != 1 {
			t.Fatalf("what was spent must stay counted: %+v turns %d", r.Usage, r.Turns)
		}
		if llm.Hits() != 1 || r.Error == "" {
			t.Fatalf("the run stops after the turn that passed the limit: hits %d, error %q", llm.Hits(), r.Error)
		}
		rec := e.auditRecords()
		if got := rec[len(rec)-1]; got.Exit != ExitIncomplete || got.Status != StatusIncomplete || got.Usage.Total != 110 {
			t.Fatalf("audit: %+v", got)
		}
	})
}

// callThenSay answers a request that has no tool result yet with first, and every later one of
// the same run with then. Unlike a script of turns it gives every run of a test the same story.
func callThenSay(first, then testkit.Turn) func(testkit.Request) testkit.Turn {
	return func(r testkit.Request) testkit.Turn {
		if len(r.ToolResults()) > 0 {
			return then
		}
		return first
	}
}

// bigCall is a turn that asks for a tool call and reports 110 tokens spent.
var bigCall = testkit.Turn{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": "echo hi"}}}, Usage: &testkit.Usage{In: 60, Out: 50}}

func TestS16_2_Budget_ConfigAndProfileSetTheTokenLimit(t *testing.T) {
	small := testkit.Turn{Text: "done", Usage: &testkit.Usage{In: 1, Out: 1}}

	e := newEnv(t)
	e.set("budget: {tokens: 100}")
	e.mockFunc("m", testkit.OpenAI, callThenSay(bigCall, small))
	if r, _ := e.ask("", "go"); r.ExitCode != ExitIncomplete {
		t.Fatalf("budget.tokens: 100 in the config: %+v", r)
	}
	if r, _ := e.ask("", "--budget", "1m", "go"); r.ExitCode != 0 {
		t.Fatalf("a flag overrides the config: %+v", r)
	}

	// a profile may lower the budget ...
	e2 := newEnv(t)
	llm := e2.mockFunc("m", testkit.OpenAI, callThenSay(bigCall, small))
	e2.profile("m", "{does: text, provider: openai, url: "+llm.URL()+", model: m, budget: {tokens: 100}}")
	if r, _ := e2.ask("", "go"); r.ExitCode != ExitIncomplete {
		t.Fatalf("a profile may lower the budget: %+v", r)
	}

	// ... and may never raise it
	e3 := newEnv(t)
	e3.set("budget: {tokens: 100}")
	llm3 := e3.mockFunc("m", testkit.OpenAI, callThenSay(bigCall, small))
	e3.profile("m", "{does: text, provider: openai, url: "+llm3.URL()+", model: m, budget: {tokens: 5m}}")
	if r, _ := e3.ask("", "go"); r.ExitCode != ExitIncomplete {
		t.Fatalf("a profile may not raise the budget: %+v", r)
	}
}

func TestS16_2_Budget_ANoneBudgetIsNoLimit(t *testing.T) {
	e := newEnv(t)
	e.set("budget: {tokens: 10}")
	e.mockFunc("m", testkit.OpenAI, callThenSay(bigCall, say("ok")))
	if r, _ := e.ask("", "--budget", "none", "go"); r.ExitCode != 0 {
		t.Fatalf("--budget none: %+v", r)
	}
}

func TestS16_0_Budget_UsdIsRefusedUntilPricesExist(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	if r, _ := e.ask("", "--budget", "$0.50", "hi"); r.ExitCode != ExitConfig || llm.Hits() != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestS12_Exit_AStreamingRunWithAnImageIsExit2(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	e.writeFile("shot.png", "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
	o := e.run("", "--stream", "-f", "shot.png", "what is this")
	evs := events(t, o.stdout)
	if o.code != ExitUsage || evs[len(evs)-1]["type"] != "error" || llm.Hits() != 0 {
		t.Fatalf("%+v", o)
	}
}

// --- audit ------------------------------------------------------------------------------------

func TestS16_10_Audit_OneRecordPerCallAndContentOnlyWhenAsked(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.Anthropic, say("the answer"))
	r, _ := e.ask("", "--session", "aud", "the question")
	recs := e.auditRecords()
	if len(recs) != 1 {
		t.Fatalf("%d records", len(recs))
	}
	a := recs[0]
	if a.RunID != r.RunID || a.CallID != r.CallID || a.Session != "aud" || a.Profile != "m" || a.Provider != "anthropic" || a.Model != "mock-small" ||
		a.Type != "text" || a.Tools != "standard" || a.Approve != "deny" || a.Status != "ok" || a.Exit != 0 || a.Turns != 1 || a.Usage.Total != 15 {
		t.Fatalf("%+v", a)
	}
	if a.Prompt != "" || a.Answer != "" {
		t.Fatalf("no content unless audit.content: %+v", a)
	}
	raw, _ := os.ReadFile(filepath.Join(e.home, "audit", mustGlobOne(t, filepath.Join(e.home, "audit"))))
	for _, k := range []string{`"ts"`, `"run_id"`, `"call_id"`, `"parent_id"`, `"depth"`, `"approvals"`, `"usd_source"`, `"tool_calls"`, `"files"`, `"error"`} {
		if !strings.Contains(string(raw), k) {
			t.Errorf("audit line lacks %s: %s", k, raw)
		}
	}

	e.set("audit: {content: true}")
	e.run("", "the second question")
	recs = e.auditRecords()
	if b := recs[len(recs)-1]; b.Prompt != "the second question" || b.Answer != "the answer" {
		t.Fatalf("audit.content: true: %+v", b)
	}
}

func mustGlobOne(t *testing.T, dir string) string {
	t.Helper()
	l, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if len(l) != 1 {
		t.Fatalf("audit files: %v", l)
	}
	return filepath.Base(l[0])
}

func TestS16_10_Audit_AFailedCallIsRecordedToo(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, testkit.Turn{Status: 400, Error: "nope"})
	e.run("", "hi")
	recs := e.auditRecords()
	if len(recs) != 1 || recs[0].Status != "error" || recs[0].Exit != ExitError || !strings.Contains(recs[0].Error, "nope") {
		t.Fatalf("%+v", recs)
	}
}
