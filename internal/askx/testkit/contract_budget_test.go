package testkit_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// Layer 1, budget (docs/SPEC-NEXT.md sections 8, 16.6 and 16.7). Each test pins one claim
// about ToolNexus v0.32.0 that the ledger, the estimates and the prices rest on.

func budgetClient(h *harness, wire testkit.Wire, hooks *tn.Hooks, onMetric func(tn.MetricEvent)) *tn.Client {
	return tn.CreateClient(tn.ClientOptions{
		BaseURL: h.llm.URL(), Style: tn.ClientStyle(wire), Model: "mock-model", APIKey: "test-key",
		SystemPrompt: "BE BRIEF", MaxTurns: 6, RetryBaseMs: 1, Hooks: hooks, OnMetric: onMetric,
	})
}

// BeforeLLM runs before each model call and sees the request as ToolNexus built it: the
// messages (the system message first on the OpenAI wire, which the Anthropic wire carries
// outside them), the user's prompt last, and the tool definitions. An error from it ends
// the run before the model is asked. The check "before each LLM turn" of section 16.6 and the
// estimate of what was sent (16.7) are made here.
func TestS8_Hooks_BeforeLLMSeesTheRequestAndAnErrorStopsTheRunBeforeTheModelIsAsked(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, nil, turnText("never asked"))
		stop := errors.New("the ledger is over its limit")
		var seen []tn.BeforeLLMEvent
		c := budgetClient(h, wire, &tn.Hooks{BeforeLLM: func(_ context.Context, ev tn.BeforeLLMEvent) (*tn.LLMOverride, error) {
			seen = append(seen, ev)
			return nil, stop
		}}, nil)

		_, err := c.Run(bg(), "hello there", h.tk)
		if !errors.Is(err, stop) {
			t.Fatalf("the hook's error must come back as the run's error, got %v", err)
		}
		if h.llm.Hits() != 0 {
			t.Fatalf("the model was asked %d times after the hook refused", h.llm.Hits())
		}
		if len(seen) != 1 || seen[0].Turn != 0 {
			t.Fatalf("the hook ran %d times", len(seen))
		}
		msgs := seen[0].Messages
		first, _ := msgs[0].(map[string]any)
		last, _ := msgs[len(msgs)-1].(map[string]any)
		// The OpenAI wire carries the system prompt as the first message; the Anthropic wire
		// carries it outside the messages, so the hook does not see it there.
		if wire == testkit.OpenAI && (first["role"] != "system" || !strings.Contains(first["content"].(string), "BE BRIEF")) {
			t.Fatalf("the system message is first on the OpenAI wire: %v", first)
		}
		if wire == testkit.Anthropic && first["role"] != "user" {
			t.Fatalf("the Anthropic wire's messages start with the user's: %v", first)
		}
		if last["role"] != "user" || last["content"] != "hello there" {
			t.Fatalf("the prompt is last: %v", last)
		}
		if len(seen[0].Tools) != 4 {
			t.Fatalf("the hook sees the tool definitions: %d", len(seen[0].Tools))
		}
	})
}

// BeforeLLM runs before every turn of a run, with the transcript so far: after a tool turn it
// holds the assistant message that asked for the tool and the tool's result.
func TestS8_Hooks_BeforeLLMRunsBeforeEveryTurnWithTheTranscriptSoFar(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, nil, turnCalls(call("c1", "lookup")), turnText("done"))
		var sizes []int
		c := budgetClient(h, wire, &tn.Hooks{BeforeLLM: func(_ context.Context, ev tn.BeforeLLMEvent) (*tn.LLMOverride, error) {
			sizes = append(sizes, len(ev.Messages))
			return nil, nil
		}}, nil)
		if _, err := c.Run(bg(), "go", h.tk); err != nil {
			t.Fatal(err)
		}
		if len(sizes) != 2 || sizes[1] <= sizes[0] {
			t.Fatalf("the transcript grows by the assistant message and the tool result: %v", sizes)
		}
	})
}

// A turn's llm metric event is emitted before that turn's AfterLLM hook, and an error from
// AfterLLM ends the run without undoing the metric: what the turn spent has been reported.
func TestS8_Hooks_TheMetricComesBeforeAfterLLMAndASpentTurnStaysReportedWhenItStopsTheRun(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, nil, testkit.Turn{Calls: []testkit.Call{call("c1", "lookup")}, Usage: &testkit.Usage{In: 60, Out: 50}}, turnText("never"))
		var mu sync.Mutex
		var order []string
		stop := errors.New("budget")
		c := budgetClient(h, wire, &tn.Hooks{AfterLLM: func(_ context.Context, ev tn.AfterLLMEvent) error {
			mu.Lock()
			order = append(order, "after")
			mu.Unlock()
			return stop
		}}, func(ev tn.MetricEvent) {
			if ev.Event == "llm" && ev.Status == "ok" {
				mu.Lock()
				order = append(order, "metric")
				mu.Unlock()
				if ev.PromptTokens != 60 || ev.CompletionTokens != 50 {
					t.Errorf("metric %+v", ev)
				}
			}
		})
		if _, err := c.Run(bg(), "go", h.tk); !errors.Is(err, stop) {
			t.Fatalf("err = %v", err)
		}
		if strings.Join(order, ",") != "metric,after" {
			t.Fatalf("order = %v", order)
		}
		if h.llm.Hits() != 1 || h.exec("lookup") != 0 {
			t.Fatalf("the run stops before the tools of the turn that passed the limit: hits %d, lookup runs %d", h.llm.Hits(), h.exec("lookup"))
		}
	})
}

// The cost a provider reports for a call is in the raw response AfterLLM receives: usage.cost
// on the OpenAI wire (OpenRouter and gateways like it). The Anthropic wire carries none.
func TestS8_Cost_AfterLLMSeesTheCostAProviderReportsOnAPlainCall(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, nil, testkit.Turn{Text: "ok", Cost: 0.0042})
		var usage any
		c := budgetClient(h, wire, &tn.Hooks{AfterLLM: func(_ context.Context, ev tn.AfterLLMEvent) error {
			usage = ev.Response["usage"]
			return nil
		}}, nil)
		if _, err := c.Run(bg(), "go", h.tk); err != nil {
			t.Fatal(err)
		}
		u, _ := usage.(map[string]any)
		cost, has := u["cost"]
		if wire == testkit.OpenAI && (!has || cost != 0.0042) {
			t.Fatalf("usage = %v", usage)
		}
		if wire == testkit.Anthropic && has {
			t.Fatalf("the Anthropic wire has no cost field: %v", usage)
		}
	})
}

// A streamed call gives AfterLLM no payload, so a cost the provider reports on a stream is not
// visible there; the tokens still reach the metric event.
func TestS8_Cost_AStreamedCallShowsAfterLLMNoPayloadButTheMetricStillCountsTheTokens(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		h := newHarness(t, wire, nil, testkit.Turn{Text: "ok", Cost: 0.0042, Usage: &testkit.Usage{In: 30, Out: 7}})
		var resp map[string]any
		var metric tn.MetricEvent
		c := budgetClient(h, wire, &tn.Hooks{AfterLLM: func(_ context.Context, ev tn.AfterLLMEvent) error {
			resp = ev.Response
			return nil
		}}, func(ev tn.MetricEvent) {
			if ev.Event == "llm" && ev.Status == "ok" {
				metric = ev
			}
		})
		streamed(t, c, "go", h.tk)
		if len(resp) != 1 || resp["streamed"] != true {
			t.Fatalf("AfterLLM saw %v", resp)
		}
		if metric.PromptTokens != 30 || metric.CompletionTokens != 7 {
			t.Fatalf("metric %+v", metric)
		}
	})
}

// An in-process model (the CLI, ACP and Devin adapters are built this way) that reports no
// usage is counted as zero tokens, not as an error. That is the "unmetered" case of 16.7, where
// askx estimates. Usage the model does report reaches the metric event as given.
func TestS8_Usage_AnInProcessModelWithoutUsageReportsZeroTokens(t *testing.T) {
	for _, tc := range []struct {
		name             string
		usage            *tn.InProcessUsage
		wantIn, wantOut  int
		wantTotalNonZero bool
	}{
		{"none", nil, 0, 0, false},
		{"reported", &tn.InProcessUsage{PromptTokens: 7, CompletionTokens: 3, TotalTokens: 10}, 7, 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var metrics []tn.MetricEvent
			c := tn.CreateInProcessClient(tn.InProcessOptions{
				Model: "adapter",
				Generate: func(tn.InProcessRequest) (tn.InProcessResponse, error) {
					return tn.InProcessResponse{Content: "hi", Usage: tc.usage}, nil
				},
				OnMetric: func(ev tn.MetricEvent) {
					if ev.Event == "llm" {
						metrics = append(metrics, ev)
					}
				},
			})
			if _, err := c.Run(bg(), "go", nil); err != nil {
				t.Fatal(err)
			}
			if len(metrics) != 1 || metrics[0].PromptTokens != tc.wantIn || metrics[0].CompletionTokens != tc.wantOut {
				t.Fatalf("metrics %+v", metrics)
			}
		})
	}
}

// For an in-process model AfterLLM receives the assistant message the adapter returned, in the
// OpenAI shape, so the text and the tool calls received can be measured on every backend.
func TestS8_Usage_AfterLLMSeesTheAssistantMessageOfAnInProcessModel(t *testing.T) {
	var resp map[string]any
	c := tn.CreateInProcessClient(tn.InProcessOptions{
		Model: "adapter",
		Generate: func(tn.InProcessRequest) (tn.InProcessResponse, error) {
			return tn.InProcessResponse{Content: "the answer"}, nil
		},
		Hooks: &tn.Hooks{AfterLLM: func(_ context.Context, ev tn.AfterLLMEvent) error { resp = ev.Response; return nil }},
	})
	if _, err := c.Run(bg(), "go", nil); err != nil {
		t.Fatal(err)
	}
	choices, _ := resp["choices"].([]any)
	if len(choices) != 1 {
		t.Fatalf("response %v", resp)
	}
	msg := choices[0].(map[string]any)["message"].(map[string]any)
	if msg["content"] != "the answer" {
		t.Fatalf("message %v", msg)
	}
}
