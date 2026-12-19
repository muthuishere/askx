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
	if _, err := c.Ask(context.Background(), "hi", askx.Tools("none"), askx.System("You are terse."), askx.Model("other")); err != nil {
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

func TestS16_13_Library_AnInMemoryImageIsAttached(t *testing.T) {
	llm := testkit.NewLLM(t, testkit.OpenAI, say("a pixel"))
	c, _, _ := newClient(t, llm)
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde\xff\xfe\x80")
	res, err := c.Ask(context.Background(), "what is this?", askx.Attach(askx.MemMedia{Name: "px.png", Data: png}))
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
	denied := testkit.NewLLM(t, testkit.OpenAI, testkit.Turn{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": "sudo rm -rf /"}}}})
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
