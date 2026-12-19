package testkit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	return response(answers, nil, nil)
}

// UncalibratedResponse is Response for a backend that says its probabilities
// are not calibrated.
func UncalibratedResponse(answers map[string]Answer) []byte {
	f := false
	return response(answers, &f, nil)
}

func response(answers map[string]Answer, calibrated *bool, usage map[string]any) []byte {
	if usage == nil {
		usage = map[string]any{"input_tokens": 12, "output_tokens": 3}
	}
	body := map[string]any{
		"model":   "mock-classifier",
		"answers": answers,
		"usage":   usage,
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

// ClassifierRequest is one request a ClassifierServer received: the state of the question and
// the questions, as the System One wire carries them.
type ClassifierRequest struct {
	N         int
	Model     string
	State     map[string]any
	Questions map[string]map[string]any
}

// ClassifierServer is a local HTTP server that speaks the System One wire of a ToolNexus
// classifier. Point a profile with does: decision and provider: custom at its URL. It answers each
// request from a function, so a test can rate each call differently, and it records them.
type ClassifierServer struct {
	srv    *httptest.Server
	answer func(ClassifierRequest) (map[string]Answer, int)

	mu    sync.Mutex
	calls []ClassifierRequest
	usage map[string]any
	uncal bool
}

// ReportUsage sets the usage the server reports with every answer: the tokens in and out and,
// when cost is above 0, a cost in USD. Zero tokens report nothing, as a backend does that does not
// say what a call used. Without it each answer reports 12 in and 3 out.
func (s *ClassifierServer) ReportUsage(in, out int, cost float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usage = map[string]any{"input_tokens": in, "output_tokens": out}
	if cost > 0 {
		s.usage["cost"] = cost
	}
}

// Uncalibrated makes the server say that its probabilities are not calibrated, as the OpenAI
// Decisions backend does.
func (s *ClassifierServer) Uncalibrated() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uncal = true
}

// NewClassifierServer starts the server. answer returns the answers by question name and a status:
// 0 or 200 sends the answers, any other status sends an error body with that status.
func NewClassifierServer(t testing.TB, answer func(ClassifierRequest) (map[string]Answer, int)) *ClassifierServer {
	t.Helper()
	s := &ClassifierServer{answer: answer}
	s.srv = httptest.NewServer(s)
	t.Cleanup(s.srv.Close)
	return s
}

// URL is the base URL of the classifier: the request goes to URL/systemone.
func (s *ClassifierServer) URL() string { return s.srv.URL }

// Calls returns every request seen so far.
func (s *ClassifierServer) Calls() []ClassifierRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ClassifierRequest(nil), s.calls...)
}

func (s *ClassifierServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model     string                    `json:"model"`
		State     map[string]any            `json:"state"`
		Questions map[string]map[string]any `json:"questions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	req := ClassifierRequest{N: len(s.calls) + 1, Model: body.Model, State: body.State, Questions: body.Questions}
	s.calls = append(s.calls, req)
	s.mu.Unlock()
	answers, status := s.answer(req)
	if status != 0 && status != http.StatusOK {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":"mock classifier failure"}`))
		return
	}
	s.mu.Lock()
	usage, uncal := s.usage, s.uncal
	s.mu.Unlock()
	var cal *bool
	if uncal {
		f := false
		cal = &f
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(response(answers, cal, usage))
}
