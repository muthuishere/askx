package testkit

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"testing"

	tn "github.com/muthuishere/toolnexus/golang"
)

// Answer is one classifier answer in its wire shape. Build it with Noul,
// Choice or Score. Every answer built here passes tn.ValidateDecision for a
// question of the matching type, so it also works through the fail-closed
// State(...).Evaluate.
type Answer map[string]any

// Noul is the probability that a statement holds.
func Noul(p float64) Answer { return Answer{"type": "noul", "noul": p} }

// Choice is one option from the offered set. The probabilities must cover the
// offered options and sum to 1.
func Choice(choice string, probabilities map[string]float64, confidence float64) Answer {
	return Answer{"type": "choice", "choice": choice, "probabilities": floats(probabilities), "confidence": confidence}
}

// Score is a rating against an ordered rubric. levels is the rubric, lowest
// first; the probabilities are keyed "0", "1", ... and sum to 1.
func Score(score float64, levels []string, probabilities map[string]float64, confidence float64) Answer {
	legend := map[string]any{}
	for i, l := range levels {
		legend[strconv.Itoa(i)] = l
	}
	return Answer{"type": "score", "score": score, "legend": legend, "probabilities": floats(probabilities), "confidence": confidence}
}

func floats(m map[string]float64) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Response is a recorded classifier response body for the given answers,
// calibrated, as the System One wire returns it.
func Response(answers map[string]Answer) []byte {
	return response(answers, nil)
}

// UncalibratedResponse is Response for a backend that says its probabilities
// are not calibrated.
func UncalibratedResponse(answers map[string]Answer) []byte {
	f := false
	return response(answers, &f)
}

func response(answers map[string]Answer, calibrated *bool) []byte {
	body := map[string]any{
		"model":   "mock-classifier",
		"answers": answers,
		"usage":   map[string]any{"input_tokens": 12, "output_tokens": 3},
	}
	if calibrated != nil {
		body["calibrated"] = *calibrated
	}
	raw, _ := json.Marshal(body)
	return raw
}

// Static returns a ToolNexus classifier in static mode: it answers from the
// recorded decisions and never touches the network, a key or a model. A
// request with no matching recording is an error. A recording matches on the
// exact question set and the exact state.
//
// Its HTTPClient fails the test if anything ever tries to use the network.
func Static(t testing.TB, recs ...tn.RecordedDecision) *tn.Classifier {
	t.Helper()
	c, err := tn.CreateClassifier(tn.ClassifierOptions{
		Style:      tn.StyleStatic,
		Decisions:  recs,
		HTTPClient: &http.Client{Transport: noNetwork{t}},
	})
	if err != nil {
		t.Fatalf("testkit: static classifier: %v", err)
	}
	return c
}

type noNetwork struct{ t testing.TB }

func (n noNetwork) RoundTrip(r *http.Request) (*http.Response, error) {
	n.t.Errorf("testkit: unexpected network request to %s", r.URL)
	return nil, http.ErrUseLastResponse
}

// NoNetwork is an http.RoundTripper that fails the test on any request. Hand
// it to any client that must not reach out.
func NoNetwork(t testing.TB) http.RoundTripper { return noNetwork{t} }

// ScriptedClassifier is a ToolNexus classifier in custom mode whose decisions
// come from a function, for tests that must not depend on the exact wording of
// the questions askx builds. It records every evaluation.
type ScriptedClassifier struct {
	*tn.Classifier

	mu    sync.Mutex
	calls []ClassifierCall
}

// ClassifierCall is one evaluation a ScriptedClassifier saw.
type ClassifierCall struct {
	State     any
	Questions map[string]tn.Question
}

// Scripted builds a ScriptedClassifier. answer returns the decision for one
// evaluation; an error is returned to the caller as a classifier failure.
func Scripted(t testing.TB, answer func(state any, qs map[string]tn.Question) (tn.Decision, error)) *ScriptedClassifier {
	t.Helper()
	s := &ScriptedClassifier{}
	c, err := tn.CreateClassifier(tn.ClassifierOptions{
		Style: tn.StyleCustom,
		Evaluate: func(_ context.Context, state any, qs map[string]tn.Question) (tn.Decision, error) {
			s.mu.Lock()
			s.calls = append(s.calls, ClassifierCall{State: state, Questions: qs})
			s.mu.Unlock()
			return answer(state, qs)
		},
	})
	if err != nil {
		t.Fatalf("testkit: scripted classifier: %v", err)
	}
	s.Classifier = c
	return s
}

// Calls returns every evaluation seen so far.
func (s *ScriptedClassifier) Calls() []ClassifierCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ClassifierCall(nil), s.calls...)
}

// Decide builds a Decision directly, calibrated, from answers keyed by
// question name.
func Decide(answers map[string]tn.DecisionAnswer) tn.Decision {
	return tn.Decision{Model: "mock-classifier", Answers: answers, Calibrated: true}
}
