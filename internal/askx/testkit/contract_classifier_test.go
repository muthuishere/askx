package testkit_test

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// Layer 1, the classifier (docs/SPEC-NEXT.md sections 3 and 15). `askx decide`
// is built on the ToolNexus classifier. These tests use its static mode, so no
// network, key or model is involved, and pin what askx will rely on.

// stateOf is the classifier state these tests ask about.
func stateOf(text string) map[string]any {
	return tn.State("judge", map[string]any{"text": text})
}

// questionSet turns judge questions into the map a recording is keyed on.
func questionSet(t *testing.T, qs ...tn.JudgeQuestion) map[string]tn.Question {
	t.Helper()
	m, err := tn.Questions(qs...)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// noulAt is a classifier that, asked whether text is true, answers p.
func noulFor(t *testing.T, recs map[string]float64) *tn.Classifier {
	t.Helper()
	q := tn.Noul("q", "Is this about billing?")
	set := questionSet(t, q)
	var rs []tn.RecordedDecision
	for text, p := range recs {
		rs = append(rs, tn.Recorded(stateOf(text), set, testkit.Response(map[string]testkit.Answer{"q": testkit.Noul(p)})))
	}
	return testkit.Static(t, rs...)
}

func noulBand(t *testing.T, c *tn.Classifier, text string, th tn.Thresholds) (float64, string) {
	t.Helper()
	d, err := c.State(stateOf(text)).Evaluate(bg(), tn.Noul("q", "Is this about billing?"))
	if err != nil {
		t.Fatalf("Evaluate(%q): %v", text, err)
	}
	a, err := d.Noul("q")
	if err != nil {
		t.Fatal(err)
	}
	return a.Noul, th.Band(a)
}

// A yes-or-no answer bands to yes, no and unsure at 0.8 and 0.2, both
// inclusive: exactly 0.8 is yes and exactly 0.2 is no.
func TestS3_Decide_YesNoUnsureBandsAreInclusive(t *testing.T) {
	th := tn.DefaultThresholds
	if th.Yes != 0.8 || th.No != 0.2 || th.MinConfidence != 0.6 {
		t.Fatalf("ToolNexus defaults moved: %+v; section 3 and 16.2 say 0.8 / 0.2 / 0.6", th)
	}
	cases := []struct {
		text string
		p    float64
		want string
	}{
		{"certain yes", 1.0, tn.BandYes},
		{"exactly 0.8", 0.8, tn.BandYes},
		{"just under 0.8", 0.79, tn.BandUncertain},
		{"middle", 0.5, tn.BandUncertain},
		{"just over 0.2", 0.21, tn.BandUncertain},
		{"exactly 0.2", 0.2, tn.BandNo},
		{"certain no", 0.0, tn.BandNo},
	}
	recs := map[string]float64{}
	for _, c := range cases {
		recs[c.text] = c.p
	}
	c := noulFor(t, recs)
	for _, tc := range cases {
		t.Run(tc.text, func(t *testing.T) {
			p, got := noulBand(t, c, tc.text, th)
			if p != tc.p || got != tc.want {
				t.Fatalf("noul %v banded %q, want %q", p, got, tc.want)
			}
		})
	}
}

// ToolNexus has two banding systems. Thresholds is the inclusive 0.8 / 0.2 one
// section 3 describes. Ask, Gate and Policy default to Bands, which is 0.30 /
// 0.70 and exclusive on the confident side, so they would disagree with it.
// askx bands with Thresholds and never with Ask.
func TestS3_Decide_AskBandsDisagreeSoAskxUsesThresholds(t *testing.T) {
	recs := map[string]float64{"seventy-five": 0.75, "twenty-five": 0.25, "eighty": 0.8}
	c := noulFor(t, recs)

	askBand := func(text string, bands ...tn.Bands) string {
		t.Helper()
		got, err := tn.Ask(bg(), c, stateOf(text), []tn.JudgeQuestion{tn.Noul("q", "Is this about billing?")}, bands...)
		if err != nil {
			t.Fatal(err)
		}
		return got["q"].Band
	}
	th := tn.DefaultThresholds

	// 0.75 and 0.25 are confident under Ask's default bands, unsure under ours.
	if got := askBand("seventy-five"); got != tn.BandYes {
		t.Fatalf("Ask default bands: 0.75 = %q, want yes", got)
	}
	if _, got := noulBand(t, c, "seventy-five", th); got != tn.BandUncertain {
		t.Fatalf("Thresholds: 0.75 = %q, want uncertain", got)
	}
	if got := askBand("twenty-five"); got != tn.BandNo {
		t.Fatalf("Ask default bands: 0.25 = %q, want no", got)
	}
	if _, got := noulBand(t, c, "twenty-five", th); got != tn.BandUncertain {
		t.Fatalf("Thresholds: 0.25 = %q, want uncertain", got)
	}

	// Moving Ask's bands to 0.2 / 0.8 does not reproduce Thresholds: the cut is
	// exclusive there, so exactly 0.8 is unsure under Ask and yes under ours.
	if got := askBand("eighty", tn.Bands{Low: 0.2, High: 0.8}); got != tn.BandUncertain {
		t.Fatalf("Ask bands 0.2/0.8: 0.8 = %q, want uncertain (exclusive)", got)
	}
	if _, got := noulBand(t, c, "eighty", th); got != tn.BandYes {
		t.Fatalf("Thresholds: 0.8 = %q, want yes (inclusive)", got)
	}
}

// Thresholds are configurable: `askx decide` reads them from the config and
// hands them to ToolNexus as-is.
func TestS3_Decide_ThresholdsAreConfigurable(t *testing.T) {
	c := noulFor(t, map[string]float64{"a": 0.9, "b": 0.7, "c": 0.3})
	strict := tn.Thresholds{Yes: 0.95, No: 0.05, MinConfidence: 0.9}
	loose := tn.Thresholds{Yes: 0.6, No: 0.4, MinConfidence: 0.5}
	for _, tc := range []struct {
		text string
		th   tn.Thresholds
		want string
	}{
		{"a", strict, tn.BandUncertain},
		{"a", loose, tn.BandYes},
		{"b", loose, tn.BandYes},
		{"c", loose, tn.BandNo},
		{"c", strict, tn.BandUncertain},
	} {
		if _, got := noulBand(t, c, tc.text, tc.th); got != tc.want {
			t.Errorf("%q with %+v = %q, want %q", tc.text, tc.th, got, tc.want)
		}
	}
}

// Choice and score answers decode, with the typed accessors askx uses for
// --pick and --rank. A choice or score is confident at MinConfidence or above.
func TestS15_Classifier_ChoiceAndScoreAnswersDecode(t *testing.T) {
	pick := tn.Choice("pick", "Which fix is safest?", map[string]string{
		"a.patch": "apply a.patch: it only touches the parser",
		"b.patch": "apply b.patch: it also changes the schema",
	})
	rate := tn.Score("urgency", "How urgent is this item?", "low", "medium", "high")
	set := questionSet(t, pick, rate)
	st := stateOf("two patches, one bug")
	resp := testkit.Response(map[string]testkit.Answer{
		"pick":    testkit.Choice("a.patch", map[string]float64{"a.patch": 0.7, "b.patch": 0.3}, 0.7),
		"urgency": testkit.Score(1.21, []string{"low", "medium", "high"}, map[string]float64{"0": 0.1, "1": 0.8, "2": 0.1}, 0.8),
	})
	c := testkit.Static(t, tn.Recorded(st, set, resp))

	d, err := c.State(st).Evaluate(bg(), pick, rate)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := d.Choice("pick")
	if err != nil {
		t.Fatal(err)
	}
	if ch.Choice != "a.patch" || ch.Probabilities["a.patch"] != 0.7 || ch.Confidence != 0.7 || ch.NearUniform {
		t.Fatalf("choice = %+v", ch)
	}
	sc, err := d.Score("urgency")
	if err != nil {
		t.Fatal(err)
	}
	if sc.Score != 1.21 {
		t.Fatalf("a score may fall between levels: got %v, want 1.21", sc.Score)
	}
	if got := strings.Join(sc.Levels(), ","); got != "low,medium,high" {
		t.Fatalf("score levels = %q", got)
	}

	th := tn.DefaultThresholds
	if th.Band(ch) != tn.BandYes || th.Band(sc) != tn.BandYes {
		t.Fatalf("confidence 0.7 and 0.8 are above %v, want yes: choice %q score %q", th.MinConfidence, th.Band(ch), th.Band(sc))
	}
	weak := tn.ChoiceAnswer{Choice: "a.patch", Confidence: 0.59}
	if th.Band(weak) != tn.BandUncertain {
		t.Fatalf("confidence 0.59 = %q, want uncertain", th.Band(weak))
	}
	if th.Band(tn.ChoiceAnswer{Choice: "a.patch", Confidence: 0.6}) != tn.BandYes {
		t.Fatal("MinConfidence is inclusive: 0.6 must band yes")
	}

	// A wrong-type read is an error, never a panic.
	if _, err := d.Noul("pick"); err == nil {
		t.Fatal("reading a choice as a noul must be an error")
	}
	if _, err := d.Choice("missing"); err == nil {
		t.Fatal("reading an absent answer must be an error")
	}
}

// A choice whose probabilities are flat carries no information. ToolNexus
// flags it so askx can treat the pick as unsure even when confidence is high.
func TestS15_Classifier_NearUniformChoiceIsFlagged(t *testing.T) {
	pick := tn.Choice("pick", "Which one?", map[string]string{"a": "pick a", "b": "pick b", "c": "pick c"})
	set := questionSet(t, pick)
	st := stateOf("flat")
	resp := testkit.Response(map[string]testkit.Answer{
		"pick": testkit.Choice("a", map[string]float64{"a": 0.34, "b": 0.33, "c": 0.33}, 0.95),
	})
	c := testkit.Static(t, tn.Recorded(st, set, resp))
	d, err := c.State(st).Evaluate(bg(), pick)
	if err != nil {
		t.Fatal(err)
	}
	ch, _ := d.Choice("pick")
	if !ch.NearUniform {
		t.Fatalf("0.34/0.33/0.33 must be flagged near-uniform: %+v", ch)
	}
	// Bands demotes it; Thresholds does not. askx reads NearUniform itself.
	if tn.DefaultBands.Band(ch) != tn.BandUncertain {
		t.Fatal("Bands demotes a near-uniform choice")
	}
	if tn.DefaultThresholds.Band(ch) != tn.BandYes {
		t.Fatal("Thresholds does not demote a near-uniform choice, so askx must check NearUniform itself")
	}
}

// The static mode answers from recordings only: no network, key or model. A
// request with no recording is an error, never an invented answer.
func TestS15_Classifier_StaticModeNeedsNoNetwork(t *testing.T) {
	c := noulFor(t, map[string]float64{"known": 0.9})
	if _, got := noulBand(t, c, "known", tn.DefaultThresholds); got != tn.BandYes {
		t.Fatalf("recorded answer = %q", got)
	}
	_, err := c.State(stateOf("never recorded")).Evaluate(bg(), tn.Noul("q", "Is this about billing?"))
	if err == nil || !strings.Contains(err.Error(), "no recorded decision") {
		t.Fatalf("an unrecorded request must be an error naming the missing recording, got %v", err)
	}
	// The same state with a different question is a different request.
	_, err = c.State(stateOf("known")).Evaluate(bg(), tn.Noul("q", "Is this about shipping?"))
	if err == nil {
		t.Fatal("a recording matches the exact question set, not just the state")
	}
	// testkit.Static fails the test if any request reaches the transport.
}

// Several states against one question set come back in order, one decision per
// state. One failure fails the whole batch, so --filter can never read an error
// as "filtered out".
func TestS15_Classifier_BatchKeepsOrderAndFailsClosed(t *testing.T) {
	q := tn.Noul("q", "Is this about billing?")
	set := questionSet(t, q)
	rec := func(text string, p float64) tn.RecordedDecision {
		return tn.Recorded(stateOf(text), set, testkit.Response(map[string]testkit.Answer{"q": testkit.Noul(p)}))
	}
	c := testkit.Static(t, rec("s0", 0.1), rec("s1", 0.9), rec("s2", 0.5), rec("s3", 0.85), rec("s4", 0.0))

	states := []any{stateOf("s0"), stateOf("s1"), stateOf("s2"), stateOf("s3"), stateOf("s4")}
	got, err := c.EvaluateBatch(bg(), states, set)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{tn.BandNo, tn.BandYes, tn.BandUncertain, tn.BandYes, tn.BandNo}
	if len(got) != len(want) {
		t.Fatalf("%d decisions for %d states", len(got), len(want))
	}
	for i, d := range got {
		a, err := d.Noul("q")
		if err != nil {
			t.Fatal(err)
		}
		if b := tn.DefaultThresholds.Band(a); b != want[i] {
			t.Errorf("state %d banded %q, want %q (batch order)", i, b, want[i])
		}
	}

	// State 2 has no recording: the whole batch fails and names the state.
	states[2] = stateOf("unknown")
	out, err := c.EvaluateBatch(bg(), states, set)
	if err == nil || !strings.Contains(err.Error(), "state 2") {
		t.Fatalf("a failing state must fail the batch and name its index, got %v", err)
	}
	if out != nil {
		t.Fatalf("a failed batch returns no partial decisions, got %d", len(out))
	}
	if _, err := c.EvaluateBatch(bg(), nil, set); err == nil {
		t.Fatal("an empty batch is an error, so an empty --filter input is askx's to handle")
	}
}

// Decide's answer carries Calibrated. A recording says so when the backend is
// not calibrated; a custom classifier (what askx builds over a text profile)
// sets it itself. The flag survives the fail-closed validation.
func TestS3_Decide_CalibratedFlag(t *testing.T) {
	q := tn.Noul("q", "Is this about billing?")
	set := questionSet(t, q)
	answers := map[string]testkit.Answer{"q": testkit.Noul(0.9)}
	c := testkit.Static(t,
		tn.Recorded(stateOf("calibrated"), set, testkit.Response(answers)),
		tn.Recorded(stateOf("uncalibrated"), set, testkit.UncalibratedResponse(answers)),
	)
	for text, want := range map[string]bool{"calibrated": true, "uncalibrated": false} {
		d, err := c.State(stateOf(text)).Evaluate(bg(), q)
		if err != nil {
			t.Fatal(err)
		}
		if d.Calibrated != want {
			t.Errorf("%s: Calibrated = %v, want %v", text, d.Calibrated, want)
		}
	}

	custom := testkit.Scripted(t, func(any, map[string]tn.Question) (tn.Decision, error) {
		d := testkit.Decide(map[string]tn.DecisionAnswer{"q": tn.NoulAnswer{Noul: 0.9}})
		d.Calibrated = false
		return d, nil
	})
	d, err := custom.State(stateOf("text profile")).Evaluate(bg(), q)
	if err != nil {
		t.Fatal(err)
	}
	if d.Calibrated {
		t.Fatal("a custom decision that says uncalibrated must stay uncalibrated")
	}
	if len(custom.Calls()) != 1 {
		t.Fatalf("custom evaluator calls = %d", len(custom.Calls()))
	}
}

// State(...).Evaluate validates the reply and fails closed; plain Evaluate does
// not. askx always uses the State form, so a malformed answer is an error and
// never a yes, a no or a pick.
func TestS15_Classifier_ValidationFailsClosed(t *testing.T) {
	pick := tn.Choice("pick", "Which?", map[string]string{"a": "pick a", "b": "pick b"})
	rate := tn.Score("rate", "How much?", "low", "high")
	noul := tn.Noul("q", "True?")

	bad := map[string]tn.Decision{
		"missing answer": testkit.Decide(map[string]tn.DecisionAnswer{}),
		"extra answer": testkit.Decide(map[string]tn.DecisionAnswer{
			"q": tn.NoulAnswer{Noul: 0.5}, "other": tn.NoulAnswer{Noul: 0.5},
		}),
		"noul out of range": testkit.Decide(map[string]tn.DecisionAnswer{"q": tn.NoulAnswer{Noul: 1.5}}),
		"wrong answer type": testkit.Decide(map[string]tn.DecisionAnswer{
			"q": tn.ChoiceAnswer{Choice: "a", Probabilities: map[string]float64{"a": 1}, Confidence: 1},
		}),
	}
	for name, d := range bad {
		d := d
		t.Run(name, func(t *testing.T) {
			c := testkit.Scripted(t, func(any, map[string]tn.Question) (tn.Decision, error) { return d, nil })
			if _, err := c.State(stateOf("x")).Evaluate(bg(), noul); err == nil || !strings.Contains(err.Error(), "invalid decision") {
				t.Fatalf("State.Evaluate must fail closed, got %v", err)
			}
			if _, err := c.Evaluate(bg(), stateOf("x"), questionSet(t, noul)); err != nil {
				t.Fatalf("plain Evaluate does not validate (that is why askx never uses it): %v", err)
			}
		})
	}

	choiceCases := map[string]tn.DecisionAnswer{
		"choice not offered":                  tn.ChoiceAnswer{Choice: "c", Probabilities: map[string]float64{"a": 0.5, "b": 0.5}, Confidence: 0.9},
		"probabilities do not sum":            tn.ChoiceAnswer{Choice: "a", Probabilities: map[string]float64{"a": 0.5, "b": 0.2}, Confidence: 0.9},
		"probability for an unoffered option": tn.ChoiceAnswer{Choice: "a", Probabilities: map[string]float64{"a": 0.5, "z": 0.5}, Confidence: 0.9},
	}
	for name, a := range choiceCases {
		a := a
		t.Run(name, func(t *testing.T) {
			c := testkit.Scripted(t, func(any, map[string]tn.Question) (tn.Decision, error) {
				return testkit.Decide(map[string]tn.DecisionAnswer{"pick": a}), nil
			})
			if _, err := c.State(stateOf("x")).Evaluate(bg(), pick); err == nil {
				t.Fatal("an invalid choice must fail closed")
			}
		})
	}

	t.Run("score outside the rubric", func(t *testing.T) {
		c := testkit.Scripted(t, func(any, map[string]tn.Question) (tn.Decision, error) {
			return testkit.Decide(map[string]tn.DecisionAnswer{"rate": tn.ScoreAnswer{
				Score: 4, Probabilities: map[string]float64{"0": 0.5, "1": 0.5}, Confidence: 0.9,
			}}), nil
		})
		if _, err := c.State(stateOf("x")).Evaluate(bg(), rate); err == nil {
			t.Fatal("a score above the top level must fail closed")
		}
	})

	t.Run("a classifier error is an error", func(t *testing.T) {
		c := testkit.Scripted(t, func(any, map[string]tn.Question) (tn.Decision, error) {
			return tn.Decision{}, errors.New("backend down")
		})
		if _, err := c.State(stateOf("x")).Evaluate(bg(), noul); err == nil || !strings.Contains(err.Error(), "backend down") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("a valid reply passes", func(t *testing.T) {
		c := testkit.Scripted(t, func(any, map[string]tn.Question) (tn.Decision, error) {
			return testkit.Decide(map[string]tn.DecisionAnswer{
				"pick": tn.ChoiceAnswer{Choice: "a", Probabilities: map[string]float64{"a": 0.8, "b": 0.2}, Confidence: 0.8},
				"rate": tn.ScoreAnswer{Score: 0.4, Probabilities: map[string]float64{"0": 0.6, "1": 0.4}, Confidence: 0.6},
			}), nil
		})
		if _, err := c.State(stateOf("x")).Evaluate(bg(), pick, rate); err != nil {
			t.Fatal(err)
		}
	})
}

// The answer builders in the test kit produce replies that pass the same
// validation, so every later test can use them for decide and the guard.
func TestTestkit_AnswerBuildersAreValid(t *testing.T) {
	pick := tn.Choice("pick", "Which?", map[string]string{"a": "pick a", "b": "pick b"})
	rate := tn.Score("rate", "How much?", "low", "mid", "high")
	noul := tn.Noul("q", "True?")
	set := questionSet(t, pick, rate, noul)

	var d tn.Decision
	raw := testkit.Response(map[string]testkit.Answer{
		"pick": testkit.Choice("b", map[string]float64{"a": 0.2, "b": 0.8}, 0.8),
		"rate": testkit.Score(1.5, []string{"low", "mid", "high"}, map[string]float64{"0": 0.2, "1": 0.5, "2": 0.3}, 0.5),
		"q":    testkit.Noul(0.42),
	})
	if err := d.UnmarshalJSON(raw); err != nil {
		t.Fatal(err)
	}
	if err := tn.ValidateDecision(set, d); err != nil {
		t.Fatalf("builders must produce valid answers: %v", err)
	}
	if !d.Calibrated {
		t.Fatal("Response is calibrated")
	}
	if err := d.UnmarshalJSON(testkit.UncalibratedResponse(map[string]testkit.Answer{"q": testkit.Noul(0.1)})); err != nil || d.Calibrated {
		t.Fatalf("UncalibratedResponse must decode as uncalibrated: calibrated=%v err=%v", d.Calibrated, err)
	}
}

// A batch keeps at most 16 states in flight, so one --filter over a long list is
// not a burst against the backend.
func TestS15_Classifier_BatchBoundsConcurrency(t *testing.T) {
	var mu sync.Mutex
	var inflight, peak int
	c := testkit.Scripted(t, func(any, map[string]tn.Question) (tn.Decision, error) {
		mu.Lock()
		inflight++
		if inflight > peak {
			peak = inflight
		}
		mu.Unlock()
		time.Sleep(15 * time.Millisecond)
		mu.Lock()
		inflight--
		mu.Unlock()
		return testkit.Decide(map[string]tn.DecisionAnswer{"q": tn.NoulAnswer{Noul: 0.5}}), nil
	})
	states := make([]any, 48)
	for i := range states {
		states[i] = stateOf(strconv.Itoa(i))
	}
	got, err := c.EvaluateBatch(bg(), states, questionSet(t, tn.Noul("q", "True?")))
	if err != nil || len(got) != 48 {
		t.Fatalf("%d decisions, err %v", len(got), err)
	}
	if peak < 2 || peak > 16 {
		t.Fatalf("peak concurrency = %d, want between 2 and 16", peak)
	}
}
