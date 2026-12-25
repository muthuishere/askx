package askx_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/muthuishere/askx"
	"github.com/muthuishere/askx/internal/askx/testkit"
)

// The library is the CLI without the process: the same askx.yaml, the same call path and the
// same result object (spec section 16.13).

// libHome writes an askx.yaml with one text profile `m` that points at url, plus extra lines.
func libHome(t *testing.T, url string, extra ...string) string {
	t.Helper()
	home := t.TempDir()
	cfg := strings.Join(extra, "\n") + fmt.Sprintf("\ndefaults: {text: m}\nprofiles:\n  m: {does: text, provider: openai, url: %s, model: mock-small}\n", url)
	if err := os.WriteFile(filepath.Join(home, "askx.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func say(s string) testkit.Turn { return testkit.Turn{Text: s} }

func newClient(t *testing.T, llm *testkit.LLM, extra ...string) (*askx.Client, string, string) {
	t.Helper()
	home, work := libHome(t, llm.URL(), extra...), t.TempDir()
	c, err := askx.New(askx.Home(home), askx.Workdir(work))
	if err != nil {
		t.Fatal(err)
	}
	return c, home, work
}

func TestS16_13_Library_AskReturnsTheSameObjectAsTheCLI(t *testing.T) {
	llm := testkit.NewLLM(t, testkit.OpenAI, say("Paris."))
	c, _, _ := newClient(t, llm)
	res, err := c.Ask(context.Background(), "capital of France?")
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "ok" || res.Answer != "Paris." || res.Profile != "m" || res.Model != "mock-small" || res.Type != "text" ||
		res.Turns != 1 || res.Usage.Total != 15 || res.ExitCode != askx.ExitOK || res.RunID == "" || res.CallID == "" {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(llm.Last().LastUserText(), "capital of France?") {
		t.Fatalf("the model saw %q", llm.Last().LastUserText())
	}
}

func TestS16_13_Library_OptionsReachTheCall(t *testing.T) {
	llm := testkit.NewLLM(t, testkit.OpenAI, say("one"), say("two"))
	c, home, work := newClient(t, llm)

	// per-call options win over what the client was built with
	if _, err := c.Ask(context.Background(), "hi", askx.Tools("none"), askx.System("You are terse."), askx.ModelID("other")); err != nil {
		t.Fatal(err)
	}
	req := llm.Last()
	if n := req.ToolNames(); len(n) != 0 || req.System() != "You are terse." || req.Model() != "other" {
		t.Fatalf("tools %v system %q model %q", n, req.System(), req.Model())
	}

	// a file, an output file and a session
	if err := os.WriteFile(filepath.Join(work, "notes.txt"), []byte("FILE-BODY"), 0o600); err != nil {
		t.Fatal(err)
	}
	// relative File and Out paths are the process's, as on the command line; a library caller
	// that sets a Workdir passes absolute ones
	res, err := c.Ask(context.Background(), "summarize", askx.File(filepath.Join(work, "notes.txt")), askx.Out(filepath.Join(work, "out.md")), askx.Session("lib-s"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(llm.Last().LastUserText(), "FILE-BODY") || res.Session != "lib-s" || res.Answer != "" || len(res.Files) != 1 || res.Files[0] != "out.md" {
		t.Fatalf("%+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "out.md")); !strings.Contains(string(b), "two") {
		t.Fatalf("out.md = %q", b)
	}
	if _, err := os.Stat(filepath.Join(home, "sessions")); err != nil {
		t.Fatalf("the session is stored under the home: %v", err)
	}
	msgs, _, err := askx.SessionMessages(home, "lib-s")
	if err != nil || len(msgs) < 2 {
		t.Fatalf("%v %v", msgs, err)
	}
}

func TestS16_13_Library_ASchemaFillsData(t *testing.T) {
	llm := testkit.NewLLM(t, testkit.OpenAI, say("```json\n{\"name\":\"askx\",\"count\":3}\n```"))
	c, _, _ := newClient(t, llm)
	res, err := c.Ask(context.Background(), "extract",
		askx.Schema(`{"type":"object","properties":{"name":{"type":"string"},"count":{"type":"integer"}},"required":["name","count"]}`))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := res.Data.(map[string]any)
	if data["name"] != "askx" || data["count"] != float64(3) {
		t.Fatalf("%+v", res)
	}
}

func TestS16_13_Library_AgentCallsAnAgentByName(t *testing.T) {
	llm := testkit.NewLLM(t, testkit.OpenAI, say(`{"ok":true}`))
	c, home, work := newClient(t, llm)
	agents := filepath.Join(home, "agents")
	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	text := "---\ndoes: text\ndescription: Review a diff\ntools: none\nschema: { type: object, required: [ok] }\n---\nYou review diffs.\n"
	if err := os.WriteFile(filepath.Join(agents, "reviewer.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	// a project agent next to the workdir wins over the global one
	proj := filepath.Join(work, ".askx", "agents")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "reviewer.md"), []byte(strings.Replace(text, "You review diffs.", "You review this project's diffs.", 1)), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := c.Ask(context.Background(), "check it", askx.Agent("reviewer"))
	if err != nil || res.Agent != "reviewer" {
		t.Fatalf("%+v %v", res, err)
	}
	if data, _ := res.Data.(map[string]any); data["ok"] != true {
		t.Fatalf("an agent with a schema fills data: %+v", res)
	}
	if got := llm.Last().System(); !strings.HasPrefix(got, "You review this project's diffs.") || len(llm.Last().ToolNames()) != 0 {
		t.Fatalf("system %q tools %v", got, llm.Last().ToolNames())
	}

	if res, err := c.Ask(context.Background(), "x", askx.Agent("nobody")); !errors.Is(err, askx.ErrConfig) || res.ExitCode != askx.ExitConfig {
		t.Fatalf("%+v %v", res, err)
	}
	if res, err := c.Ask(context.Background(), "x", askx.Agent("reviewer"), askx.System("other")); !errors.Is(err, askx.ErrUsage) || res.ExitCode != askx.ExitUsage {
		t.Fatalf("System with Agent is a usage error: %+v %v", res, err)
	}
}

func TestS16_13_Library_AnInMemoryImageIsAttachedWithMedia(t *testing.T) {
	llm := testkit.NewLLM(t, testkit.OpenAI, say("a pixel"))
	c, _, _ := newClient(t, llm)
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde\xff\xfe\x80")
	res, err := c.Ask(context.Background(), "what is this?", askx.Media(askx.MemMedia{Name: "px.png", Data: png}))
	if err != nil || res.Answer != "a pixel" {
		t.Fatalf("%+v %v", res, err)
	}
	var sawImage bool
	for _, m := range llm.Last().Messages() {
		if s := fmt.Sprint(m); strings.Contains(s, "image_url") && strings.Contains(s, "data:image/png;base64,") {
			sawImage = true
		}
	}
	if !sawImage {
		t.Fatalf("no image part in %v", llm.Last().Messages())
	}
}

func TestS16_13_Library_AFailureComesWithTheResultAndTheSentinelOfItsExitCode(t *testing.T) {
	denied := testkit.NewLLM(t, testkit.OpenAI, testkit.Turn{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": "sudo -n true"}}}})
	spend := testkit.NewLLM(t, testkit.OpenAI, testkit.Turn{
		Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": "echo hi"}}}, Usage: &testkit.Usage{In: 60, Out: 50}})
	down := testkit.NewLLM(t, testkit.OpenAI, testkit.Turn{Status: 400, Error: "model down"})

	cases := []struct {
		name string
		llm  *testkit.LLM
		opts []askx.Option
		want error
		code int
	}{
		{"denied", denied, nil, askx.ErrDenied, askx.ExitDenied},
		{"incomplete", spend, []askx.Option{askx.Budget(100)}, askx.ErrIncomplete, askx.ExitIncomplete},
		{"io", down, []askx.Option{askx.File("/no/such/file.txt")}, askx.ErrIO, askx.ExitIO},
		{"usage", down, []askx.Option{askx.Tools("bogus")}, askx.ErrUsage, askx.ExitUsage},
		{"config", down, []askx.Option{askx.Schema("/no/such/schema.json")}, askx.ErrConfig, askx.ExitConfig},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := newClient(t, tc.llm)
			res, err := c.Ask(context.Background(), "go", tc.opts...)
			if res == nil || res.ExitCode != tc.code || res.Error == "" || !errors.Is(err, tc.want) {
				t.Fatalf("res %+v err %v", res, err)
			}
		})
	}

	c, _, _ := newClient(t, down)
	res, err := c.Ask(context.Background(), "go")
	if res == nil || res.ExitCode != askx.ExitError || err == nil || !strings.Contains(err.Error(), "model down") {
		t.Fatalf("an endpoint failure is exit 1 and says why: %+v %v", res, err)
	}
	for _, sentinel := range []error{askx.ErrDenied, askx.ErrIncomplete, askx.ErrConfig, askx.ErrIO, askx.ErrUsage, askx.ErrPending} {
		if errors.Is(err, sentinel) {
			t.Fatalf("exit 1 is no sentinel: %v", sentinel)
		}
	}
}

func TestS16_13_Library_ABrokenConfigFailsNewWithErrConfig(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "askx.yaml"), []byte("frobnicate: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := askx.New(askx.Home(home)); !errors.Is(err, askx.ErrConfig) || !strings.Contains(err.Error(), "frobnicate") {
		t.Fatalf("%v", err)
	}
	// no config at all is not an error: a call then says there is no profile
	c, err := askx.New(askx.Home(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Ask(context.Background(), "hi"); !errors.Is(err, askx.ErrConfig) {
		t.Fatalf("%v", err)
	}
}

func TestS16_13_Library_OnEventStreamsAndEndsWithDone(t *testing.T) {
	llm := testkit.NewLLM(t, testkit.OpenAI, testkit.Turn{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": "echo hi"}}}}, say("all done"))
	c, _, _ := newClient(t, llm)
	var mu sync.Mutex
	var types []string
	var text strings.Builder
	var last askx.StreamEvent
	res, err := c.Ask(context.Background(), "go", askx.OnEvent(func(ev askx.StreamEvent) {
		mu.Lock()
		defer mu.Unlock()
		types = append(types, ev.Type)
		if ev.Type == "text" {
			text.WriteString(ev.Delta)
		}
		last = ev
	}))
	if err != nil || res.Answer != "all done" {
		t.Fatalf("%+v %v", res, err)
	}
	if text.String() != "all done" || last.Type != "done" || last.Result == nil || last.Result.Answer != "all done" {
		t.Fatalf("types %v text %q last %+v", types, text.String(), last)
	}
	joined := strings.Join(types, ",")
	if !strings.Contains(joined, "tool_call,tool_result") || strings.Count(joined, "done") != 1 {
		t.Fatalf("events: %s", joined)
	}
}

func TestS16_13_Library_ManyCallsAtOnceShareOneClientSafely(t *testing.T) {
	llm := testkit.NewLLMFunc(t, testkit.OpenAI, func(r testkit.Request) testkit.Turn {
		return say("echo: " + r.LastUserText())
	})
	c, home, _ := newClient(t, llm)
	const n = 12
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			prompt := fmt.Sprintf("question-%d", i)
			res, err := c.Ask(context.Background(), prompt, askx.Session(fmt.Sprintf("s%d", i)))
			if err != nil || !strings.Contains(res.Answer, prompt) {
				errs <- fmt.Errorf("call %d: %+v %v", i, res, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	files, _ := filepath.Glob(filepath.Join(home, "audit", "*.jsonl"))
	var lines int
	for _, f := range files {
		b, _ := os.ReadFile(f)
		lines += strings.Count(string(b), "\n")
	}
	if lines != n || llm.Hits() != n {
		t.Fatalf("%d audit lines and %d requests for %d calls", lines, llm.Hits(), n)
	}
}

func TestS16_13_Library_APolicyOptionCannotLoosenTheConfig(t *testing.T) {
	llm := testkit.NewLLM(t, testkit.OpenAI, testkit.Turn{Calls: []testkit.Call{{Name: "write", Args: map[string]any{"path": "/tmp/askx-lib-outside.txt", "content": "x"}}}}, say("done"))
	c, _, _ := newClient(t, llm)
	defer os.Remove("/tmp/askx-lib-outside.txt")
	res, err := c.Ask(context.Background(), "write outside the workdir")
	if !errors.Is(err, askx.ErrDenied) || res.ExitCode != askx.ExitDenied {
		t.Fatalf("approve: deny is the default for a library call too: %+v %v", res, err)
	}
	if _, statErr := os.Stat("/tmp/askx-lib-outside.txt"); statErr == nil {
		t.Fatal("the file was written outside the workdir")
	}
}

// --- the surface of section 16.13 -------------------------------------------------------------

// Every name 16.13 lists as an option exists, and is an option.
var _ = []askx.Option{
	askx.Home(""), askx.Workdir(""), askx.Agent(""), askx.Profile(""), askx.ModelID(""), askx.Tools(""),
	askx.Budget(0), askx.BudgetUSD(0), askx.Approve(""), askx.Session(""), askx.Schema(""), askx.File(""),
	askx.Attach(""), askx.Media(askx.MemMedia{}), askx.Out(""), askx.System(""), askx.OnEvent(nil),
	askx.OnApproval(nil), askx.Price(nil), askx.Pick(), askx.Rank(), askx.Filter(),
}

// decideClient is a client with a text profile and a decision profile, the decision behind a
// classifier server that answers as the function says.
func decideClient(t *testing.T, answer func(testkit.ClassifierRequest) (map[string]testkit.Answer, int)) (*askx.Client, *testkit.LLM, string) {
	t.Helper()
	llm := testkit.NewLLM(t, testkit.OpenAI, say("never asked"))
	srv := testkit.NewClassifierServer(t, answer)
	home, work := t.TempDir(), t.TempDir()
	cfg := fmt.Sprintf("defaults: {text: m, decision: g}\nprofiles:\n  m: {does: text, provider: openai, url: %s, model: mock-small}\n  g: {does: decision, provider: custom, url: %s, model: mock-classifier}\n", llm.URL(), srv.URL())
	if err := os.WriteFile(filepath.Join(home, "askx.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := askx.New(askx.Home(home), askx.Workdir(work))
	if err != nil {
		t.Fatal(err)
	}
	return c, llm, work
}

func answers(p float64) func(testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
	return func(testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		return map[string]testkit.Answer{"answer": testkit.Noul(p)}, 0
	}
}

func TestS16_13_Library_DecideAnswersYesNoAndUnsureAsResultsNotErrors(t *testing.T) {
	for _, tc := range []struct {
		p      float64
		answer string
		code   int
	}{{0.95, "yes", askx.ExitOK}, {0.05, "no", askx.ExitNo}, {0.5, "unsure", askx.ExitUnsure}} {
		t.Run(tc.answer, func(t *testing.T) {
			c, _, _ := decideClient(t, answers(tc.p))
			res, err := c.Decide(context.Background(), "does this log show a failure?")
			if err != nil || res == nil || res.ExitCode != tc.code || res.Answer != tc.answer || res.Type != "decision" {
				t.Fatalf("a no or an unsure is an answer, not an error: %+v %v", res, err)
			}
		})
	}
}

func TestS16_13_Library_FilterKeepsTheLinesThatPass(t *testing.T) {
	c, _, work := decideClient(t, func(req testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		item, _ := req.State["item"].(string)
		p := 0.05
		if strings.HasPrefix(item, "keep") {
			p = 0.95
		}
		return map[string]testkit.Answer{"keep": testkit.Noul(p)}, 0
	})
	items := filepath.Join(work, "items.txt")
	if err := os.WriteFile(items, []byte("keep one\ndrop two\nkeep three\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := c.Decide(context.Background(), "is it worth keeping?", askx.File(items), askx.Filter())
	if err != nil || res.ExitCode != askx.ExitOK || res.Answer != "keep one\nkeep three" {
		t.Fatalf("Filter reaches the call: %+v %v", res, err)
	}
}

func TestS16_13_Library_PickRankAndFilterBelongToDecideAndDecideRefusesWhatItCannotUse(t *testing.T) {
	c, llm, _ := decideClient(t, answers(0.9))
	ctx := context.Background()
	for name, o := range map[string]askx.Option{"Pick": askx.Pick("a", "b"), "Rank": askx.Rank("a", "b"), "Filter": askx.Filter()} {
		if res, err := c.Ask(ctx, "x", o); !errors.Is(err, askx.ErrUsage) || res.ExitCode != askx.ExitUsage {
			t.Errorf("Ask with %s is a usage error: %+v %v", name, res, err)
		}
	}
	for name, o := range map[string]askx.Option{
		"Session": askx.Session("s"), "Schema": askx.Schema(`{"type":"object"}`), "System": askx.System("x"),
	} {
		if res, err := c.Decide(ctx, "x", o); !errors.Is(err, askx.ErrUsage) || res.ExitCode != askx.ExitUsage {
			t.Errorf("Decide with %s is a usage error: %+v %v", name, res, err)
		}
	}
	// the profile here looks at text only, so a picture is a config problem and nothing is sent
	pic := askx.Media(askx.MemMedia{Name: "a.png", Data: testkit.TinyPNG})
	if res, err := c.Decide(ctx, "x", pic); !errors.Is(err, askx.ErrConfig) || res.ExitCode != askx.ExitConfig {
		t.Errorf("Decide with a picture the profile cannot take: %+v %v", res, err)
	}
	if llm.Hits() != 0 {
		t.Fatalf("a call that is refused sends nothing: %d requests", llm.Hits())
	}
}

func TestS16_13_Library_AnImageCallNeedsOutAndRefusesWhatItCannotUse(t *testing.T) {
	llm := testkit.NewLLM(t, testkit.OpenAI, say("never asked"))
	c, home, work := newClient(t, llm)
	agents := filepath.Join(home, "agents")
	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agents, "diagram.md"), []byte("---\ndoes: image\ndescription: Draws a diagram\n---\nDraw it plainly.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if res, err := c.Ask(ctx, "draw the auth flow", askx.Agent("diagram")); !errors.Is(err, askx.ErrUsage) || res.ExitCode != askx.ExitUsage {
		t.Fatalf("an image call needs Out: %+v %v", res, err)
	}
	png := filepath.Join(work, "flow.png")
	for name, o := range map[string]askx.Option{
		"Session": askx.Session("s"), "Schema": askx.Schema(`{"type":"object"}`), "System": askx.System("x"),
		"Attach": askx.Attach("a.png"), "Media": askx.Media(askx.MemMedia{Name: "a.png", Data: []byte("x")}),
	} {
		if res, err := c.Ask(ctx, "draw it", askx.Out(png), o); !errors.Is(err, askx.ErrUsage) || res.ExitCode != askx.ExitUsage {
			t.Errorf("an image call with %s is a usage error: %+v %v", name, res, err)
		}
	}
	if _, err := os.Stat(png); err == nil || llm.Hits() != 0 {
		t.Fatal("nothing was made and nothing was sent")
	}
}

// outsideFile makes a file in a directory the working directory does not contain: the file tool
// that edits it needs an approval under approve: ask, and nothing else does.
func outsideFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "o.txt")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func editCall(id, path, from, to string) testkit.Turn {
	return testkit.Turn{Calls: []testkit.Call{{ID: id, Name: "edit", Args: map[string]any{"path": path, "oldString": from, "newString": to}}}}
}

func contents(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestS16_13_Library_ApproveAndDeclineContinueARunThatStopped(t *testing.T) {
	out := outsideFile(t, "before")
	llm := testkit.NewLLM(t, testkit.OpenAI,
		editCall("c1", out, "before", "after"), say("done"),
		editCall("c2", out, "after", "again"), say("it was declined"))
	c, _, _ := newClient(t, llm)
	ctx := context.Background()

	res, err := c.Ask(ctx, "change it", askx.Approve("ask"), askx.Session("build"))
	if !errors.Is(err, askx.ErrPending) || res.ExitCode != askx.ExitPending || res.Pending == nil || res.Pending.Kind != "approval" || res.Pending.ID == "" {
		t.Fatalf("a run that needs an approval stops, and says what for: %+v %v", res, err)
	}
	if res.Pending.Data["tool"] != "edit" || contents(t, out) != "before" {
		t.Fatalf("the request names the tool, and the tool has not run: %+v", res.Pending)
	}
	if res, err = c.Approve(ctx, "build", res.Pending.ID); err != nil || res.Answer != "done" || contents(t, out) != "after" {
		t.Fatalf("an approval runs the tool and carries on: %+v %v", res, err)
	}

	res, err = c.Ask(ctx, "change it again", askx.Approve("ask"), askx.Session("build"))
	if !errors.Is(err, askx.ErrPending) || res.Pending == nil {
		t.Fatalf("%+v %v", res, err)
	}
	if res, err = c.Decline(ctx, "build", res.Pending.ID, "not now"); err != nil || res.Answer != "it was declined" || contents(t, out) != "after" {
		t.Fatalf("a decline leaves the file as it was and carries on: %+v %v", res, err)
	}
}

func TestS16_13_Library_OnApprovalAnswersARequestAsItIsRaisedAndTheRunNeverStops(t *testing.T) {
	out := outsideFile(t, "before")
	llm := testkit.NewLLM(t, testkit.OpenAI,
		editCall("c1", out, "before", "after"), say("edited"),
		editCall("c2", out, "after", "again"), say("not edited"))
	c, _, _ := newClient(t, llm)
	ctx := context.Background()

	var seen []askx.PendingRequest
	answer, why := true, ""
	opts := []askx.Option{askx.Approve("ask"), askx.Session("s"), askx.OnApproval(func(p askx.PendingRequest) (bool, string) {
		seen = append(seen, p)
		return answer, why
	})}
	res, err := c.Ask(ctx, "change it", opts...)
	if err != nil || res.ExitCode != askx.ExitOK || res.Answer != "edited" || contents(t, out) != "after" {
		t.Fatalf("a yes runs the tool inline: %+v %v", res, err)
	}
	answer, why = false, "not this file"
	res, err = c.Ask(ctx, "change it again", opts...)
	if err != nil || res.ExitCode != askx.ExitOK || res.Pending != nil || res.Answer != "not edited" || contents(t, out) != "after" {
		t.Fatalf("a no leaves it, and the run goes on and does not stop: %+v %v", res, err)
	}
	if len(seen) != 2 || seen[0].Kind != "approval" || seen[0].ID == "" || seen[0].Data["tool"] != "edit" || seen[0].Prompt == "" {
		t.Fatalf("the resolver was given each request, with the tool: %+v", seen)
	}
}

func TestS16_13_Library_PriceGivesTheRatesInPlaceOfTheHookAndFallsThroughWhenItCannot(t *testing.T) {
	llm := testkit.NewLLM(t, testkit.OpenAI, testkit.Turn{Text: "one", Usage: &testkit.Usage{In: 1000, Out: 500}}, testkit.Turn{Text: "two", Usage: &testkit.Usage{In: 1000, Out: 500}})
	c, _, _ := newClient(t, llm, "default_price: {in: 1, out: 2}")
	var got askx.Model
	res, err := c.Ask(context.Background(), "hi", askx.Price(func(m askx.Model) (askx.Rates, bool) {
		got = m
		return askx.Rates{In: 2, Out: 10}, true
	}))
	want := askx.Model{Provider: "openai", Model: "mock-small", Does: "text", Profile: "m", URL: llm.URL()}
	if err != nil || got != want || res.USDSource != "hook" || res.USD < 0.0069999 || res.USD > 0.0070001 {
		t.Fatalf("the function prices the call (usd %v from %q) and is given the model %+v: %+v %v", res.USD, res.USDSource, got, res, err)
	}
	// the answer is cached as the hook's is (per provider, model and type), so a model it has not
	// been asked about is the one that shows what happens when it cannot price
	res, err = c.Ask(context.Background(), "hi again", askx.ModelID("another-model"), askx.Price(func(askx.Model) (askx.Rates, bool) { return askx.Rates{}, false }))
	if err != nil || res.USDSource != "default" || res.USD < 0.0019999 || res.USD > 0.0020001 {
		t.Fatalf("a model it cannot price falls through to the next step: %+v %v", res, err)
	}
}

func TestS16_13_Library_AFileGivenToAttachIsTheSameAsAFileGivenToFile(t *testing.T) {
	llm := testkit.NewLLM(t, testkit.OpenAI, say("a pixel"))
	c, _, work := newClient(t, llm)
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde\xff\xfe\x80")
	path := filepath.Join(work, "px.png")
	if err := os.WriteFile(path, png, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := c.Ask(context.Background(), "what is this?", askx.Attach(path))
	if err != nil || res.Answer != "a pixel" || !strings.Contains(fmt.Sprint(llm.Last().Messages()), "data:image/png;base64,") {
		t.Fatalf("%+v %v", res, err)
	}
}
