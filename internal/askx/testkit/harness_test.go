package testkit_test

import (
	"context"
	"sync"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// The Layer 1 tests (docs/SPEC-NEXT.md section 13) test ToolNexus only. They
// run a real ToolNexus client against the mock LLM, with a small toolkit and a
// before-tool hook that raises approvals the way askx will under approve: ask.

// forEachWire runs fn once per wire format, as subtests.
func forEachWire(t *testing.T, fn func(t *testing.T, wire testkit.Wire)) {
	t.Helper()
	for _, w := range testkit.Wires {
		t.Run(string(w), func(t *testing.T) { fn(t, w) })
	}
}

func bg() context.Context { return context.Background() }

// harness is one ToolNexus client, toolkit and mock LLM, with counters.
type harness struct {
	t    *testing.T
	wire testkit.Wire
	llm  *testkit.LLM
	tk   *tn.Toolkit

	mu         sync.Mutex
	gated      map[string]bool   // tool names whose calls raise an approval
	execs      map[string]int    // tool name -> times its Execute ran
	answered   map[string]bool   // tool name -> Execute ran with a ToolContext.Answer
	hooked     map[string]int    // call id -> times the before-tool hook ran
	afterSaw   map[string]string // call id -> output the after-tool hook saw
	afterCalls map[string]int    // call id -> times the after-tool hook ran
}

// Tool outputs, so a test can tell which result reached the model.
const (
	outLookup  = "LOOKED-UP"
	outDeploy  = "DEPLOYED"
	outDeploy2 = "DEPLOYED-2"
	outNotify  = "NOTIFIED"
)

// newHarness starts a mock LLM on wire with turns. Calls to the tools named in
// gated raise an approval request (id "req-<call id>") from the before-tool
// hook instead of running.
//
// Tools: lookup is read-only, so ToolNexus may run it beside other safe calls;
// deploy, deploy2 and notify have no hints, so each runs alone, in order.
func newHarness(t *testing.T, wire testkit.Wire, gated []string, turns ...testkit.Turn) *harness {
	t.Helper()
	h := &harness{
		t: t, wire: wire,
		gated:      map[string]bool{},
		execs:      map[string]int{},
		answered:   map[string]bool{},
		hooked:     map[string]int{},
		afterSaw:   map[string]string{},
		afterCalls: map[string]int{},
	}
	for _, g := range gated {
		h.gated[g] = true
	}
	h.llm = testkit.NewLLM(t, wire, turns...)
	tk, err := tn.CreateToolkit(bg(), tn.Options{Builtins: false, ExtraTools: []tn.Tool{
		h.tool("lookup", outLookup, true),
		h.tool("deploy", outDeploy, false),
		h.tool("deploy2", outDeploy2, false),
		h.tool("notify", outNotify, false),
	}})
	if err != nil {
		t.Fatalf("CreateToolkit: %v", err)
	}
	t.Cleanup(func() { tk.Close() })
	h.tk = tk
	return h
}

func (h *harness) tool(name, out string, readOnly bool) tn.Tool {
	tool := tn.Tool{
		Name: name, Description: name, Source: tn.SourceCustom,
		InputSchema: tn.JSONSchema{"type": "object"},
		Execute: func(_ map[string]any, tc *tn.ToolContext) (tn.ToolResult, error) {
			h.mu.Lock()
			h.execs[name]++
			if tc != nil && tc.Answer != nil {
				h.answered[name] = true
			}
			h.mu.Unlock()
			return tn.ToolResult{Output: out}, nil
		},
	}
	if readOnly {
		tool.Hints = &tn.ToolHints{ReadOnly: true}
	}
	return tool
}

func (h *harness) beforeTool(_ context.Context, ev tn.BeforeToolEvent) (*tn.ToolOverride, error) {
	h.mu.Lock()
	h.hooked[ev.ID]++
	gated := h.gated[ev.Name]
	h.mu.Unlock()
	if !gated {
		return nil, nil
	}
	r := tn.Pending(tn.Request{
		ID:     "req-" + ev.ID,
		Kind:   "approval",
		Prompt: "Approve the call to " + ev.Name + "?",
		Data:   map[string]any{"tool": ev.Name, "arguments": ev.Args},
	})
	return &tn.ToolOverride{Result: &r}, nil
}

func (h *harness) afterTool(_ context.Context, ev tn.AfterToolEvent) (*tn.ToolOverride, error) {
	h.mu.Lock()
	h.afterSaw[ev.ID] = ev.Result.Output
	h.afterCalls[ev.ID]++
	h.mu.Unlock()
	return nil, nil
}

// client builds a ToolNexus client wired to the mock LLM, the harness hooks and
// waitFor (nil: no resolver, so an approval halts the run).
func (h *harness) client(waitFor func(tn.Request) (tn.Answer, error), tweak ...func(*tn.ClientOptions)) *tn.Client {
	o := tn.ClientOptions{
		BaseURL: h.llm.URL(), Style: tn.ClientStyle(h.wire), Model: "mock-model", APIKey: "test-key",
		Hooks:   &tn.Hooks{BeforeTool: h.beforeTool, AfterTool: h.afterTool},
		WaitFor: waitFor, MaxTurns: 6, RetryBaseMs: 1,
	}
	for _, f := range tweak {
		f(&o)
	}
	return tn.CreateClient(o)
}

func (h *harness) exec(name string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.execs[name]
}

func (h *harness) hookRuns(callID string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hooked[callID]
}

func (h *harness) after(callID string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.afterSaw[callID]
	return s, ok
}

// halted runs the harness's first turn to the point where it halts, with no
// resolver, and returns the result. It fails the test if the run did not halt.
func (h *harness) halted() tn.RunResult {
	h.t.Helper()
	res, err := h.client(nil).Run(bg(), "ship it", h.tk)
	if err != nil {
		h.t.Fatalf("Run: %v", err)
	}
	if res.Status != tn.RunStatusPending || res.Pending == nil {
		h.t.Fatalf("expected a halted run, got status %q pending %v", res.Status, res.Pending)
	}
	return res
}

// results returns the tool results the model was shown on its latest request,
// keyed by call id.
func (h *harness) results() map[string]testkit.ToolResult {
	out := map[string]testkit.ToolResult{}
	for _, r := range h.llm.Last().ToolResults() {
		out[r.ID] = r
	}
	return out
}

// call builds a scripted tool call with no arguments.
func call(id, name string) testkit.Call { return testkit.Call{ID: id, Name: name} }

func turnCalls(calls ...testkit.Call) testkit.Turn { return testkit.Turn{Calls: calls} }

func turnText(s string) testkit.Turn { return testkit.Turn{Text: s} }
