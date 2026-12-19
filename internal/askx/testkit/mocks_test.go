package testkit_test

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// Self-tests of the mocks. Layer 2 will lean on them for every budget, approval
// and composition test, so each one is checked against a real ToolNexus client
// or a real child process, not against its own helpers.

// ---------------------------------------------------------------- mock LLM

func plainClient(llm *testkit.LLM, wire testkit.Wire) *tn.Client {
	return tn.CreateClient(tn.ClientOptions{
		BaseURL: llm.URL(), Style: tn.ClientStyle(wire), Model: "mock-model", APIKey: "test-key",
		MaxTurns: 6, RetryBaseMs: 1,
	})
}

func emptyToolkit(t *testing.T) *tn.Toolkit {
	t.Helper()
	tk, err := tn.CreateToolkit(bg(), tn.Options{Builtins: false})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tk.Close() })
	return tk
}

// streamed runs prompt through the streaming client and returns the final
// result and the streamed text.
func streamed(t *testing.T, c *tn.Client, prompt string, tk *tn.Toolkit) (tn.RunResult, string) {
	t.Helper()
	ch, err := c.Stream(bg(), prompt, tk)
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	var done *tn.RunResult
	for ev := range ch {
		switch ev.Type {
		case "text":
			text.WriteString(ev.Delta)
		case "done":
			done = ev.Result
		case "error":
			t.Fatalf("stream error: %v", ev.Err)
		}
	}
	if done == nil {
		t.Fatal("the stream ended without a done event")
	}
	return *done, text.String()
}

// The mock LLM replays its script on both wires, as a plain reply and as a
// stream, with tool calls whose arguments reach the tool intact.
func TestMockLLM_ReplaysTheScriptOnBothWiresJSONAndStream(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		for _, stream := range []bool{false, true} {
			name := "json"
			if stream {
				name = "sse"
			}
			t.Run(name, func(t *testing.T) {
				h := newHarness(t, wire, nil,
					turnCalls(testkit.Call{ID: "c1", Name: "lookup", Args: map[string]any{"q": "the answer"}}),
					turnText("the long final answer, long enough to be split across several chunks"),
				)
				c := h.client(nil)
				var res tn.RunResult
				var text string
				if stream {
					res, text = streamed(t, c, "ship it", h.tk)
					if text != res.Text {
						t.Fatalf("streamed %q, final %q", text, res.Text)
					}
				} else {
					var err error
					if res, err = c.Run(bg(), "ship it", h.tk); err != nil {
						t.Fatal(err)
					}
				}
				if res.Text != "the long final answer, long enough to be split across several chunks" {
					t.Fatalf("text = %q", res.Text)
				}
				if len(res.ToolCalls) != 1 || res.ToolCalls[0].Name != "lookup" || res.ToolCalls[0].Args["q"] != "the answer" {
					t.Fatalf("tool calls = %+v", res.ToolCalls)
				}
				if res.ToolCalls[0].Output != outLookup || h.exec("lookup") != 1 {
					t.Fatalf("the tool did not run once with its output: %+v", res.ToolCalls[0])
				}

				if h.llm.Hits() != 2 {
					t.Fatalf("hits = %d, want 2", h.llm.Hits())
				}
				reqs := h.llm.Requests()
				if reqs[0].N != 1 || reqs[1].N != 2 || reqs[0].Stream() != stream {
					t.Fatalf("requests = %+v (stream %v)", reqs[0], stream)
				}
				if reqs[0].Model() != "mock-model" || reqs[0].LastUserText() != "ship it" {
					t.Fatalf("model %q, user text %q", reqs[0].Model(), reqs[0].LastUserText())
				}
				if got := strings.Join(reqs[0].ToolNames(), ","); got != "lookup,deploy,deploy2,notify" {
					t.Fatalf("tool names = %q", got)
				}
				if rs := reqs[1].ToolResults(); len(rs) != 1 || rs[0].ID != "c1" || rs[0].Content != outLookup {
					t.Fatalf("the second request carried %+v", rs)
				}
				if h.llm.Last().N != 2 {
					t.Fatal("Last is the latest request")
				}
			})
		}
	})
}

// The scripted usage is reported the way each provider does it. These are the
// numbers the budget tests (section 8, 16.7) are written against: OpenAI counts
// cached tokens inside the prompt, Anthropic reports them beside it, and
// ToolNexus's total for Anthropic leaves them out.
func TestMockLLM_UsageIsReportedPerWire(t *testing.T) {
	cached := &testkit.Usage{In: 100, Out: 20, Cached: 40}
	cases := []struct {
		name string
		turn testkit.Turn
		want map[testkit.Wire]tn.Usage
	}{
		{"default", testkit.Turn{Text: "ok"}, map[testkit.Wire]tn.Usage{
			testkit.OpenAI:    {PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
			testkit.Anthropic: {PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
		}},
		{"cached", testkit.Turn{Text: "ok", Usage: cached}, map[testkit.Wire]tn.Usage{
			testkit.OpenAI:    {PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120, CacheReadTokens: 40},
			testkit.Anthropic: {PromptTokens: 60, CompletionTokens: 20, TotalTokens: 80, CacheReadTokens: 40},
		}},
		{"none", testkit.Turn{Text: "ok", NoUsage: true}, map[testkit.Wire]tn.Usage{
			testkit.OpenAI: {}, testkit.Anthropic: {},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			forEachWire(t, func(t *testing.T, wire testkit.Wire) {
				for _, stream := range []bool{false, true} {
					llm := testkit.NewLLM(t, wire, tc.turn)
					c := plainClient(llm, wire)
					var res tn.RunResult
					if stream {
						res, _ = streamed(t, c, "hi", emptyToolkit(t))
					} else {
						var err error
						if res, err = c.Run(bg(), "hi", emptyToolkit(t)); err != nil {
							t.Fatal(err)
						}
					}
					if res.Usage != tc.want[wire] {
						t.Errorf("stream=%v: usage = %+v, want %+v", stream, res.Usage, tc.want[wire])
					}
				}
			})
		})
	}
}

// Usage adds up across the turns of a run, one entry per round trip.
func TestMockLLM_UsageSumsAcrossTurns(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, nil,
			testkit.Turn{Calls: []testkit.Call{call("c1", "lookup")}, Usage: &testkit.Usage{In: 30, Out: 4}},
			testkit.Turn{Text: "done", Usage: &testkit.Usage{In: 50, Out: 6}},
		)
		res, err := h.client(nil).Run(bg(), "go", h.tk)
		if err != nil {
			t.Fatal(err)
		}
		if res.Usage.PromptTokens != 80 || res.Usage.CompletionTokens != 10 || res.Turns != 2 {
			t.Fatalf("usage %+v over %d turns", res.Usage, res.Turns)
		}
	})
}

// A failing status is answered in the provider's own error shape. A transient
// one is retried by ToolNexus, a permanent one is not.
func TestMockLLM_ErrorStatuses(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		t.Run("transient is retried", func(t *testing.T) {
			llm := testkit.NewLLM(t, wire, testkit.Turn{Status: 503}, testkit.Turn{Text: "recovered"})
			res, err := plainClient(llm, wire).Run(bg(), "hi", emptyToolkit(t))
			if err != nil || res.Text != "recovered" || llm.Hits() != 2 {
				t.Fatalf("text %q, err %v, hits %d", res.Text, err, llm.Hits())
			}
		})
		t.Run("permanent is not", func(t *testing.T) {
			llm := testkit.NewLLM(t, wire, testkit.Turn{Status: 401, Error: "bad key"}, testkit.Turn{Text: "never"})
			_, err := plainClient(llm, wire).Run(bg(), "hi", emptyToolkit(t))
			if err == nil || !strings.Contains(err.Error(), "401") {
				t.Fatalf("got %v", err)
			}
			if llm.Hits() != 1 {
				t.Fatalf("hits = %d, want 1: a 401 must not be retried", llm.Hits())
			}
		})
		t.Run("a rate limit with Retry-After is retried", func(t *testing.T) {
			llm := testkit.NewLLM(t, wire,
				testkit.Turn{Status: 429, Header: map[string][]string{"Retry-After": {"0"}}},
				testkit.Turn{Text: "after the wait"})
			res, err := plainClient(llm, wire).Run(bg(), "hi", emptyToolkit(t))
			if err != nil || res.Text != "after the wait" || llm.Hits() != 2 {
				t.Fatalf("text %q, err %v, hits %d", res.Text, err, llm.Hits())
			}
		})
	})
}

// The last turn repeats, so a loop that never ends is a script of one tool call.
// A function script decides each reply from the request.
func TestMockLLM_LastTurnRepeatsAndFunctionScripts(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		llm := testkit.NewLLM(t, wire, turnCalls(call("c", "lookup")))
		tk, err := tn.CreateToolkit(bg(), tn.Options{Builtins: false, ExtraTools: []tn.Tool{{
			Name: "lookup", Description: "lookup", Source: tn.SourceCustom, InputSchema: tn.JSONSchema{"type": "object"},
			Execute: func(map[string]any, *tn.ToolContext) (tn.ToolResult, error) { return tn.ToolResult{Output: "x"}, nil },
		}}})
		if err != nil {
			t.Fatal(err)
		}
		defer tk.Close()
		res, err := tn.CreateClient(tn.ClientOptions{
			BaseURL: llm.URL(), Style: tn.ClientStyle(wire), Model: "m", APIKey: "k", MaxTurns: 3, RetryBaseMs: 1,
		}).Run(bg(), "loop", tk)
		if err != nil {
			t.Fatal(err)
		}
		if llm.Hits() != 3 || res.Status != tn.RunStatusIncomplete || len(res.ToolCalls) != 3 {
			t.Fatalf("hits %d, status %q, tool calls %d: a repeating tool call runs to the turn limit", llm.Hits(), res.Status, len(res.ToolCalls))
		}

		echo := testkit.NewLLMFunc(t, wire, func(r testkit.Request) testkit.Turn {
			return testkit.Turn{Text: "you said: " + r.LastUserText()}
		})
		got, err := plainClient(echo, wire).Run(bg(), "hello there", emptyToolkit(t))
		if err != nil || got.Text != "you said: hello there" {
			t.Fatalf("text %q, err %v", got.Text, err)
		}
	})
}

// The request helpers read both wires the same way: the system prompt, the user
// text, the tool names and the tool results.
func TestMockLLM_RequestHelpersReadBothWires(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		llm := testkit.NewLLM(t, wire, testkit.Turn{Text: "ok"})
		c := tn.CreateClient(tn.ClientOptions{
			BaseURL: llm.URL(), Style: tn.ClientStyle(wire), Model: "m", APIKey: "k", RetryBaseMs: 1,
			SystemPrompt: "You are a mock-test subject.",
		})
		if _, err := c.Run(bg(), "ping", emptyToolkit(t)); err != nil {
			t.Fatal(err)
		}
		r := llm.Last()
		if !strings.Contains(r.System(), "mock-test subject") {
			t.Fatalf("system = %q", r.System())
		}
		if r.LastUserText() != "ping" {
			t.Fatalf("user text = %q", r.LastUserText())
		}
		if r.Header.Get("Authorization") == "" && r.Header.Get("X-Api-Key") == "" {
			t.Fatalf("no credential header reached the mock: %v", r.Header)
		}
	})
}

// ---------------------------------------------------------------- mock ACP

// The mock ACP agent answers prompts in script order, repeats the last, logs
// what it was sent, and ends a hung turn when it is cancelled.
func TestMockACP_ScriptLogAndCancel(t *testing.T) {
	log := filepath.Join(t.TempDir(), "acp.ndjson")
	c := loadACP(t, testkit.ACPScript{
		Turns: []testkit.ACPReply{
			{Chunks: []string{"first ", "answer"}},
			{Chunks: []string{"second"}},
			{Hang: true},
		},
		Log: log,
	}, nil)

	if got := askACP(t, c, "one"); got != "first answer" {
		t.Fatalf("turn 1 = %q", got)
	}
	if got := askACP(t, c, "two"); got != "second" {
		t.Fatalf("turn 2 = %q", got)
	}

	ctx, cancel := context.WithTimeout(bg(), 300*time.Millisecond)
	defer cancel()
	_, err := c.GenerateCtx(ctx, tn.InProcessRequest{Messages: []any{map[string]any{"role": "user", "content": "three"}}})
	if err == nil {
		t.Fatal("a hung turn must end with the context's error")
	}

	var prompts []string
	var cancelled bool
	for _, ev := range testkit.ReadLog(t, log) {
		switch ev["type"] {
		case "prompt":
			prompts = append(prompts, ev["text"].(string))
		case "session/cancel":
			cancelled = true
		}
	}
	// ToolNexus frames the user's text ("user: one", then a marker), so the
	// agent's prompt contains the text rather than equalling it.
	if len(prompts) != 3 || !cancelled {
		t.Fatalf("prompts %q, cancelled %v", prompts, cancelled)
	}
	for i, want := range []string{"one", "two", "three"} {
		if !strings.Contains(prompts[i], want) {
			t.Fatalf("prompt %d = %q, want it to hold %q", i+1, prompts[i], want)
		}
	}

	// The script's last turn repeats: a fourth prompt hangs again.
	ctx2, cancel2 := context.WithTimeout(bg(), 200*time.Millisecond)
	defer cancel2()
	if _, err := c.GenerateCtx(ctx2, tn.InProcessRequest{Messages: []any{map[string]any{"role": "user", "content": "four"}}}); err == nil {
		t.Fatal("the last turn repeats, and it hangs")
	}
}

// The mock ACP agent records the environment variables a script names, with each prompt, to
// prove what the agent process inherited.
func TestMockACP_RecordsNamedEnvironmentVariables(t *testing.T) {
	log := filepath.Join(t.TempDir(), "acp.ndjson")
	c := loadACP(t, testkit.ACPScript{
		Turns: []testkit.ACPReply{{Chunks: []string{"ok"}}},
		Log:   log,
		Env:   []string{"ASKX_MOCK_SET", "ASKX_MOCK_UNSET"},
	}, func(o *tn.ACPOptions) { o.Env = append(o.Env, "ASKX_MOCK_SET=yes") })
	askACP(t, c, "hello")
	for _, ev := range testkit.ReadLog(t, log) {
		if ev["type"] != "prompt" {
			continue
		}
		env, _ := ev["env"].(map[string]any)
		if env["ASKX_MOCK_SET"] != "yes" || env["ASKX_MOCK_UNSET"] != "" || len(env) != 2 {
			t.Fatalf("recorded env = %v", env)
		}
		return
	}
	t.Fatal("no prompt was logged")
}

// The mock ACP agent records its process ID with each prompt, and what the files that the
// variables it names point at held when that prompt arrived.
func TestMockACP_RecordsItsProcessAndTheFilesNamedByVariables(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "acp.ndjson")
	file := filepath.Join(dir, "state.txt")
	if err := os.WriteFile(file, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := loadACP(t, testkit.ACPScript{
		Turns: []testkit.ACPReply{{Chunks: []string{"ok"}}},
		Log:   log,
		Files: []string{"ASKX_MOCK_FILE", "ASKX_MOCK_NONE"},
	}, func(o *tn.ACPOptions) { o.Env = append(o.Env, "ASKX_MOCK_FILE="+file) })
	askACP(t, c, "one")
	if err := os.WriteFile(file, []byte("after"), 0o600); err != nil {
		t.Fatal(err)
	}
	askACP(t, c, "two")
	var seen []map[string]any
	for _, ev := range testkit.ReadLog(t, log) {
		if ev["type"] == "prompt" {
			seen = append(seen, ev)
		}
	}
	if len(seen) != 2 {
		t.Fatalf("prompts logged: %v", seen)
	}
	first, _ := seen[0]["files"].(map[string]any)
	second, _ := seen[1]["files"].(map[string]any)
	if first["ASKX_MOCK_FILE"] != "before" || second["ASKX_MOCK_FILE"] != "after" || first["ASKX_MOCK_NONE"] != "" {
		t.Fatalf("files = %v then %v", first, second)
	}
	if pid, _ := seen[0]["pid"].(float64); pid <= 0 || seen[0]["pid"] != seen[1]["pid"] {
		t.Fatalf("pid = %v then %v", seen[0]["pid"], seen[1]["pid"])
	}
}

// A turn with a delay holds its answer back, and the prompt is logged before the wait.
func TestMockACP_ADelayHoldsTheAnswerBack(t *testing.T) {
	log := filepath.Join(t.TempDir(), "acp.ndjson")
	c := loadACP(t, testkit.ACPScript{Turns: []testkit.ACPReply{{Chunks: []string{"late"}, DelayMS: 200}}, Log: log}, nil)
	start := time.Now()
	if got := askACP(t, c, "hello"); got != "late" {
		t.Fatalf("answer = %q", got)
	}
	if took := time.Since(start); took < 200*time.Millisecond {
		t.Fatalf("the answer came after %v, before its delay", took)
	}
	if len(testkit.ReadLog(t, log)) == 0 {
		t.Fatal("the prompt was not logged")
	}
}

// ---------------------------------------------------------------- mock CLI

func runCLI(t *testing.T, p testkit.Proc, stdin string, args ...string) (stdout, stderr string, exit int) {
	t.Helper()
	cmd := exec.Command(p.Command, append(p.Args, args...)...)
	cmd.Env = append(os.Environ(), p.EnvList()...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		return out.String(), errb.String(), ee.ExitCode()
	}
	if err != nil {
		t.Fatalf("run %s: %v", p.Command, err)
	}
	return out.String(), errb.String(), 0
}

// The mock CLI prints its scripted answers in order, repeats the last, counts
// invocations through its log, and records the environment it inherited.
func TestMockCLI_ScriptCountLogAndEnv(t *testing.T) {
	log := filepath.Join(t.TempDir(), "cli.ndjson")
	p := testkit.CLIScript{
		Runs: []testkit.CLIReply{
			{Stdout: "first\n"},
			{Stdout: "partial", Stderr: "boom\n", Exit: 3},
		},
		Log: log, Env: []string{"ASKX_RUN_ID"},
	}.Proc(t)

	t.Setenv("ASKX_RUN_ID", "run-42")
	out, _, exit := runCLI(t, p, "prompt one", "--flag", "x")
	if out != "first\n" || exit != 0 {
		t.Fatalf("run 1: %q exit %d", out, exit)
	}
	out, errOut, exit := runCLI(t, p, "prompt two")
	if out != "partial" || errOut != "boom\n" || exit != 3 {
		t.Fatalf("run 2: %q %q exit %d", out, errOut, exit)
	}
	out, _, exit = runCLI(t, p, "prompt three")
	if out != "partial" || exit != 3 {
		t.Fatalf("run 3 repeats the last: %q exit %d", out, exit)
	}

	entries := testkit.ReadLog(t, log)
	if len(entries) != 3 {
		t.Fatalf("log has %d entries", len(entries))
	}
	for i, want := range []string{"prompt one", "prompt two", "prompt three"} {
		if entries[i]["n"] != float64(i+1) || entries[i]["prompt"] != want {
			t.Fatalf("entry %d = %v", i, entries[i])
		}
	}
	if args, _ := entries[0]["args"].([]any); len(args) != 2 || args[0] != "--flag" {
		t.Fatalf("args = %v", entries[0]["args"])
	}
	if env, _ := entries[0]["env"].(map[string]any); env["ASKX_RUN_ID"] != "run-42" {
		t.Fatalf("env = %v", entries[0]["env"])
	}
}

// With a prompt-file flag the prompt is read from the named file, not stdin.
func TestMockCLI_PromptFile(t *testing.T) {
	log := filepath.Join(t.TempDir(), "cli.ndjson")
	p := testkit.CLIScript{Runs: []testkit.CLIReply{{Stdout: "ok"}}, Log: log, PromptFile: "--prompt-file"}.Proc(t)
	file := filepath.Join(t.TempDir(), "prompt.txt")
	if err := os.WriteFile(file, []byte("from a file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, _, exit := runCLI(t, p, "this is ignored", "--prompt-file", file); out != "ok" || exit != 0 {
		t.Fatalf("out %q exit %d", out, exit)
	}
	if e := testkit.ReadLog(t, log); len(e) != 1 || e[0]["prompt"] != "from a file" {
		t.Fatalf("log = %v", e)
	}
}

// The mock stream CLI stays up between messages and counts them; started one-shot it answers once.
func TestMockStreamCLI_StaysUpAndCountsItsMessages(t *testing.T) {
	log := filepath.Join(t.TempDir(), "stream.ndjson")
	p := testkit.StreamCLIScript{Replies: []string{"one", "two"}, Log: log, Env: []string{"ASKX_CALL_FILE"}}.Proc(t)
	cmd := exec.Command(p.Command, "--input-format", "stream-json")
	cmd.Env = append(os.Environ(), append(p.EnvList(), "ASKX_CALL_FILE=/x/y.call")...)
	in, _ := cmd.StdinPipe()
	outPipe, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	watchdog := time.AfterFunc(20*time.Second, func() { _ = cmd.Process.Kill() })
	defer watchdog.Stop()
	sc := bufio.NewScanner(outPipe)
	ask := func(text string) string {
		b, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}})
		in.Write(append(b, '\n'))
		if !sc.Scan() {
			t.Fatal("no answer")
		}
		var m map[string]any
		json.Unmarshal(sc.Bytes(), &m)
		return m["result"].(string)
	}
	if a, b, c := ask("first"), ask("second"), ask("third"); a != "one" || b != "two" || c != "two" {
		t.Fatalf("%q %q %q", a, b, c)
	}
	in.Close()
	cmd.Wait()
	entries := testkit.ReadLog(t, log)
	if len(entries) != 3 || entries[2]["n"] != 3.0 || entries[0]["pid"] != entries[2]["pid"] || entries[1]["text"] != "second" {
		t.Fatalf("log = %v", entries)
	}
	if env, _ := entries[0]["env"].(map[string]any); env["ASKX_CALL_FILE"] != "/x/y.call" {
		t.Fatalf("env = %v", entries[0]["env"])
	}

	oneShot := testkit.StreamCLIScript{Replies: []string{"cold answer"}}.Proc(t)
	c2 := exec.Command(oneShot.Command)
	c2.Env = append(os.Environ(), oneShot.EnvList()...)
	c2.Stdin = strings.NewReader("a plain prompt\n")
	out, err := c2.Output()
	if err != nil || strings.TrimSpace(string(out)) != "cold answer" {
		t.Fatalf("one-shot: %q %v", out, err)
	}
}

// A mock stream CLI told to leave at its n-th message does so without answering it.
func TestMockStreamCLI_ExitAtLeavesWithoutAnswering(t *testing.T) {
	p := testkit.StreamCLIScript{Replies: []string{"one"}, ExitAt: 2}.Proc(t)
	cmd := exec.Command(p.Command)
	cmd.Env = append(os.Environ(), p.EnvList()...)
	in, _ := cmd.StdinPipe()
	outPipe, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	watchdog := time.AfterFunc(20*time.Second, func() { _ = cmd.Process.Kill() })
	defer watchdog.Stop()
	sc := bufio.NewScanner(outPipe)
	send := func() bool {
		in.Write([]byte(`{"type":"user","message":{"role":"user","content":"x"}}` + "\n"))
		return sc.Scan()
	}
	if !send() || send() {
		t.Fatal("the first message is answered and the second is not")
	}
	cmd.Wait()
}

// ---------------------------------------------------------------- mock price hook

// The mock price hook prints its fixed answer, counts its runs, records what it
// was sent and the environment it saw, and can fail.
func TestMockPriceHook(t *testing.T) {
	h := testkit.NewPriceHook(t, testkit.HookOptions{Stdout: testkit.TokenRates(3, 15, 0.3)})
	run := func(stdin string) (string, int) {
		cmd := exec.Command(h.Path)
		cmd.Env = append(os.Environ(), "ASKX_PRICE_MODEL=mock-model")
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.Output()
		if ee, ok := err.(*exec.ExitError); ok {
			return string(out), ee.ExitCode()
		}
		if err != nil {
			t.Fatal(err)
		}
		return string(out), 0
	}
	out, exit := run(`{"model":"mock-model"}`)
	if exit != 0 || out != `{"cached":0.3,"in":3,"out":15}` {
		t.Fatalf("out %q exit %d", out, exit)
	}
	run(`{"model":"other"}`)
	if h.Calls() != 2 {
		t.Fatalf("calls = %d, %s", h.Calls(), h)
	}
	inputs := h.Inputs()
	if len(inputs) != 2 || !strings.Contains(strings.Join(inputs, "|"), `"model":"mock-model"`) || !strings.Contains(strings.Join(inputs, "|"), `"model":"other"`) {
		t.Fatalf("inputs = %q", inputs)
	}
	if h.Env()["ASKX_PRICE_MODEL"] != "mock-model" && h.Env()["ASKX_PRICE_MODEL"] != "" {
		t.Fatalf("env = %v", h.Env())
	}
	if got := testkit.UnitRate(0.04); got != `{"unit":0.04}` {
		t.Fatalf("UnitRate = %q", got)
	}

	failing := testkit.NewPriceHook(t, testkit.HookOptions{Stderr: "no such model", Exit: 7})
	cmd := exec.Command(failing.Path)
	var errb strings.Builder
	cmd.Stderr = &errb
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 7 || errb.String() != "no such model" {
		t.Fatalf("err %v, stderr %q", err, errb.String())
	}
	if failing.Calls() != 1 {
		t.Fatalf("a failing hook still counts: %d", failing.Calls())
	}
}

// ---------------------------------------------------------------- mock media

// The mock media client keeps its own record of calls and serves only the verbs
// it was told to.
func TestMockMedia_VerbsAndCalls(t *testing.T) {
	c := testkit.NewMediaMock(t)
	if !c.Supports("image") || !c.Supports("video") || c.Supports("speech") || c.Name() != "mock-media" {
		t.Fatalf("defaults: name %q", c.Name())
	}
	c.Verbs = []string{"speech"}
	c.ClientName = "voice"
	if c.Supports("image") || !c.Supports("speech") || c.Name() != "voice" {
		t.Fatal("Verbs and ClientName must apply")
	}
}

// ---------------------------------------------------------------- mock classifier server

func TestMockClassifierServer_AnswersOnTheSystemOneWireAndRecords(t *testing.T) {
	srv := testkit.NewClassifierServer(t, func(req testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		return map[string]testkit.Answer{"q": testkit.Noul(0.9)}, 0
	})
	c, err := tn.CreateClassifier(tn.ClassifierOptions{
		Style: tn.StyleSystemOne, Backend: tn.BackendCustom, BaseURL: srv.URL(), Model: "mock-model",
		Supports: &tn.ClassifierSupports{},
	})
	if err != nil {
		t.Fatal(err)
	}
	qs, _ := tn.Questions(tn.Noul("q", "is it so?"))
	d, err := c.Evaluate(bg(), map[string]any{"role": "judge", "x": 1}, qs)
	if err != nil {
		t.Fatal(err)
	}
	if a, ok := d.Answers["q"].(tn.NoulAnswer); !ok || a.Noul != 0.9 || !d.Calibrated {
		t.Fatalf("decision = %+v", d)
	}
	if d.Usage.InputTokens != 12 || d.Usage.OutputTokens != 3 {
		t.Fatalf("the mock reports usage, as a classifier does: %+v", d.Usage)
	}
	calls := srv.Calls()
	if len(calls) != 1 || calls[0].Model != "mock-model" || calls[0].State["role"] != "judge" || calls[0].Questions["q"]["type"] != "noul" {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestMockClassifierServer_AStatusIsAnError(t *testing.T) {
	srv := testkit.NewClassifierServer(t, func(testkit.ClassifierRequest) (map[string]testkit.Answer, int) { return nil, 400 })
	c, err := tn.CreateClassifier(tn.ClassifierOptions{
		Style: tn.StyleSystemOne, Backend: tn.BackendCustom, BaseURL: srv.URL(), Model: "mock-model",
		Supports: &tn.ClassifierSupports{},
	})
	if err != nil {
		t.Fatal(err)
	}
	qs, _ := tn.Questions(tn.Noul("q", "is it so?"))
	if _, err := c.Evaluate(bg(), map[string]any{"x": 1}, qs); err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("err = %v", err)
	}
}
