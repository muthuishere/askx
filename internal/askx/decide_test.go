package askx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// Layer 2, askx decide (docs/SPEC.md section 3). The classifier is a local server speaking
// the System One wire, so what a real backend does with a question is the ToolNexus part, and what
// askx does with its answer is tested here.

type classify = func(testkit.ClassifierRequest) (map[string]testkit.Answer, int)

// decideEnv is a home whose default decision profile is a classifier server that answers with answer.
func decideEnv(t *testing.T, answer classify) (*env, *testkit.ClassifierServer) {
	t.Helper()
	srv := testkit.NewClassifierServer(t, answer)
	e := newEnv(t)
	e.profile("g", fmt.Sprintf("{does: decision, provider: custom, url: %s, model: mock-classifier}", srv.URL()))
	e.useDefault("decision", "g")
	return e, srv
}

// yesNo answers every question with the probability p.
func yesNo(p float64) classify {
	return func(testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		return map[string]testkit.Answer{qAnswer: testkit.Noul(p)}, 0
	}
}

// byItem answers a question about each item by name: a probability for a filter.
func byItem(key string, p map[string]float64) classify {
	return func(req testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		item, _ := req.State["item"].(string)
		return map[string]testkit.Answer{key: testkit.Noul(p[item])}, 0
	}
}

// everyItem answers every question of a filter with the probability p.
func everyItem(p float64) classify {
	return func(testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		return map[string]testkit.Answer{qFilter: testkit.Noul(p)}, 0
	}
}

// evenly is a spread of probability over the levels of a ranking.
func evenly(n int) map[string]float64 {
	m := map[string]float64{}
	for i := 0; i < n; i++ {
		m[fmt.Sprint(i)] = 1 / float64(n)
	}
	return m
}

// decide runs askx decide with --json and decodes the one object it prints.
func (e *env) decide(stdin string, args ...string) (*Result, ran) {
	e.t.Helper()
	o := e.run(stdin, append([]string{"decide", "--json"}, args...)...)
	var r Result
	if err := json.Unmarshal([]byte(strings.TrimSpace(o.stdout)), &r); err != nil || strings.Count(strings.TrimSpace(o.stdout), "\n") != 0 {
		e.t.Fatalf("stdout must be one JSON object, got %q (stderr %q): %v", o.stdout, o.stderr, err)
	}
	if r.ExitCode != o.code {
		e.t.Fatalf("exit_code %d in the object, %d from the process", r.ExitCode, o.code)
	}
	return &r, o
}

func dataOf(t *testing.T, r *Result) map[string]any {
	t.Helper()
	m, ok := r.Data.(map[string]any)
	if !ok {
		t.Fatalf("data is not an object: %#v", r.Data)
	}
	return m
}

func TestS3_Decide_YesIsExit0AndTheQuestionReachesTheClassifier(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.93))
	e.writeFile("ci.log", "build failed: exit status 2\n")
	r, o := e.decide("", "does this log show a failure?", "-f", "ci.log")
	if o.code != ExitOK || r.Answer != "yes" || r.Status != StatusOK || r.Type != DoesDecision || r.Error != "" {
		t.Fatalf("%+v %s", r, o.stderr)
	}
	d := dataOf(t, r)
	if d["answer"] != "yes" || d["probability"] != 0.93 || d["calibrated"] != true {
		t.Fatalf("data %v", d)
	}
	calls := srv.Calls()
	if len(calls) != 1 {
		t.Fatalf("one question, one request: %d", len(calls))
	}
	q := calls[0].Questions[qAnswer]
	if q["type"] != "noul" || q["instructions"] != "does this log show a failure?" || len(calls[0].Questions) != 1 {
		t.Fatalf("the prompt is the question: %v", calls[0].Questions)
	}
	st := calls[0].State
	input, _ := st["input"].([]any)
	if st["role"] != roleAnswer || len(input) != 1 {
		t.Fatalf("the state is the role and the input: %v", st)
	}
	f, _ := input[0].(map[string]any)
	if f["name"] != "ci.log" || !strings.Contains(fmt.Sprint(f["text"]), "build failed") {
		t.Fatalf("the file is what the question is about: %v", f)
	}
	if len(st) != 2 {
		t.Fatalf("nothing else is sent: %v", st)
	}
}

func TestS3_Decide_ExitCodesFollowTheBandsAndBothEndsAreInclusive(t *testing.T) {
	for _, c := range []struct {
		p    float64
		code int
		word string
	}{
		{1, ExitOK, "yes"}, {0.93, ExitOK, "yes"}, {0.8, ExitOK, "yes"},
		{0.79, ExitUnsure, "unsure"}, {0.5, ExitUnsure, "unsure"}, {0.21, ExitUnsure, "unsure"},
		{0.2, ExitNo, "no"}, {0.07, ExitNo, "no"}, {0, ExitNo, "no"},
	} {
		e, _ := decideEnv(t, yesNo(c.p))
		o := e.run("", "decide", "is it fine?")
		if o.code != c.code || o.stdout != c.word+"\n" || o.stderr != "" {
			t.Errorf("p %v: want exit %d and %q, got exit %d, stdout %q, stderr %q", c.p, c.code, c.word, o.code, o.stdout, o.stderr)
		}
	}
}

func TestS3_Decide_TheBandsAreConfigurable(t *testing.T) {
	for _, c := range []struct {
		p    float64
		code int
	}{{0.95, ExitOK}, {0.9, ExitOK}, {0.85, ExitUnsure}, {0.15, ExitUnsure}, {0.1, ExitNo}, {0.05, ExitNo}} {
		e, _ := decideEnv(t, yesNo(c.p))
		e.set("decide: {yes: 0.9, no: 0.1}")
		o := e.run("", "decide", "is it fine?")
		if o.code != c.code {
			t.Errorf("p %v with bands 0.9 and 0.1: want exit %d, got %d", c.p, c.code, o.code)
		}
	}
}

func TestS3_Decide_AnUncalibratedBackendSaysSo(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.9))
	srv.Uncalibrated()
	r, _ := e.decide("", "is it fine?")
	if r.ExitCode != ExitOK || dataOf(t, r)["calibrated"] != false {
		t.Fatalf("%+v", r)
	}
}

func TestS3_Decide_TheQuestionMayComeOnStdinAndTheEvidenceToo(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.1))
	// with no prompt, the text piped in is the question
	r, _ := e.decide("is the sky green?\n")
	if r.ExitCode != ExitNo {
		t.Fatalf("%+v", r)
	}
	c := srv.Calls()[0]
	if c.Questions[qAnswer]["instructions"] != "is the sky green?" || c.State["input"] != nil {
		t.Fatalf("%v %v", c.Questions, c.State)
	}
	// with one, it is what the question is about
	e.decide("the sky is blue\n", "is the sky green?")
	c = srv.Calls()[1]
	input, _ := c.State["input"].([]any)
	if c.Questions[qAnswer]["instructions"] != "is the sky green?" || len(input) != 1 {
		t.Fatalf("%v %v", c.Questions, c.State)
	}
	in, _ := input[0].(map[string]any)
	if in["name"] != "stdin" || in["text"] != "the sky is blue" {
		t.Fatalf("%v", in)
	}
}

func TestS3_Decide_NoQuestionIsExit2AndNothingIsSent(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.9))
	e.writeFile("notes.txt", "hello")
	for _, args := range [][]string{{}, {"-f", "notes.txt"}} {
		r, o := e.decide("", args...)
		if o.code != ExitUsage || !strings.Contains(r.Error, "no input") || r.Type != DoesDecision {
			t.Errorf("%v: %+v", args, r)
		}
	}
	if len(srv.Calls()) != 0 {
		t.Fatal("a call that has no question asks the classifier nothing")
	}
}

// What askx init leaves on a machine with only Claude Code or Codex: a text default and nothing else.
func TestDecide_RunsOnTheTextDefaultUntilThereIsADecisionDefault(t *testing.T) {
	e, _ := decideEnv(t, yesNo(0.95))
	m := e.mock("m", testkit.OpenAI, say(`{"answer":{"noul":0.05}}`))
	e.useDefault("text", "m")
	if r, _ := e.decide("", "is it fine?"); r.Profile == "m" || m.Hits() != 0 {
		t.Fatalf("a decision default comes first: %+v", r)
	}
	delete(e.defaults, "decision")
	e.write()
	r, o := e.decide("", "is it fine?")
	if o.code != ExitNo || r.Profile != "m" || m.Hits() != 1 || dataOf(t, r)["calibrated"] != false {
		t.Fatalf("%+v %+v", r, o)
	}
	e.globalAgent("gate", agentFile("does: decision\ndescription: d", "x"))
	if r, _ := e.decide("", "@gate", "is it fine?"); r.Profile != "m" {
		t.Fatalf("a decision agent too: %+v", r)
	}
}

func TestS3_Decide_NoDecisionProfileIsExit3(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("hi"))
	delete(e.defaults, "text")
	e.write()
	r, o := e.decide("", "is it fine?")
	if o.code != ExitConfig || !strings.Contains(r.Error, "askx config set defaults.decision") {
		t.Fatalf("%+v", r)
	}
	e.profile("img", "{does: image, provider: fal, model: m, key_env: FAL_API_KEY}")
	r, o = e.decide("", "-p", "img", "is it fine?")
	if o.code != ExitConfig || !strings.Contains(r.Error, "does image") {
		t.Fatalf("a media profile cannot decide: %+v", r)
	}
}

func TestS3_Decide_PickChoosesOneOptionAndReadsTheFilesItNames(t *testing.T) {
	e, srv := decideEnv(t, func(testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		return map[string]testkit.Answer{qPick: testkit.Choice("b.patch", map[string]float64{"a.patch": 0.1, "b.patch": 0.9}, 0.9)}, 0
	})
	e.writeFile("a.patch", "fix: check nil before use\n")
	e.writeFile("b.patch", "fix: ignore the error\n")
	r, o := e.decide("", "which fix is safest?", "--pick", "a.patch,b.patch")
	if o.code != ExitOK || r.Answer != "b.patch" {
		t.Fatalf("%+v %s", r, o.stderr)
	}
	d := dataOf(t, r)
	probs, _ := d["probabilities"].(map[string]any)
	if d["pick"] != "b.patch" || d["probability"] != 0.9 || d["sure"] != true || d["calibrated"] != true || probs["a.patch"] != 0.1 {
		t.Fatalf("data %v", d)
	}
	q := srv.Calls()[0].Questions[qPick]
	crit, _ := q["criteria"].(map[string]any)
	if q["type"] != "choice" || q["instructions"] != "which fix is safest?" || len(crit) != 2 {
		t.Fatalf("%v", q)
	}
	if !strings.Contains(fmt.Sprint(crit["a.patch"]), "check nil before use") || !strings.Contains(fmt.Sprint(crit["b.patch"]), "ignore the error") {
		t.Fatalf("an option that is a file stands for its text, which is all that tells options apart: %v", crit)
	}
}

func TestS3_Decide_PlainOptionsAreDescribedAndNotLeftAsTheirOwnNames(t *testing.T) {
	e, srv := decideEnv(t, func(testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		return map[string]testkit.Answer{qPick: testkit.Choice("green", map[string]float64{"red": 0.05, "green": 0.95}, 0.95)}, 0
	})
	r, _ := e.decide("", "which colour is grass?", "--pick", "red, green")
	if r.ExitCode != ExitOK || r.Answer != "green" {
		t.Fatalf("%+v", r)
	}
	crit, _ := srv.Calls()[0].Questions[qPick]["criteria"].(map[string]any)
	if len(crit) != 2 || crit["red"] == "red" || crit["green"] == "green" || crit["red"] == crit["green"] {
		t.Fatalf("a description that is only the name leaves the options unlike in name alone: %v", crit)
	}
	if w := e.lastAudit().Warnings; len(w) != 0 {
		t.Fatalf("the classifier warned: %v", w)
	}
}

func TestS3_Decide_APickThatIsNotSureIsExit9ButKeepsItsBestGuess(t *testing.T) {
	for name, a := range map[string]testkit.Answer{
		"low confidence": testkit.Choice("a", map[string]float64{"a": 0.55, "b": 0.45}, 0.55),
		// ToolNexus's Thresholds do not demote a flat answer; askx reads NearUniform itself
		"flat probabilities": testkit.Choice("a", map[string]float64{"a": 0.52, "b": 0.48}, 0.9),
	} {
		a := a
		e, _ := decideEnv(t, func(testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
			return map[string]testkit.Answer{qPick: a}, 0
		})
		r, o := e.decide("", "which one?", "--pick", "a,b")
		d := dataOf(t, r)
		if o.code != ExitUnsure || r.Answer != "unsure" || d["pick"] != "a" || d["sure"] != false {
			t.Errorf("%s: %+v", name, r)
		}
		if o.stderr != "" {
			t.Errorf("%s: an unsure pick is an answer, not an error: %q", name, o.stderr)
		}
	}
}

func TestS3_Decide_PickNeedsTwoDistinctOptions(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.9))
	for _, opt := range []string{"a", "a,a", "a,,b", " ,b"} {
		r, o := e.decide("", "which?", "--pick", opt)
		if o.code != ExitUsage || !strings.Contains(r.Error, "--pick") {
			t.Errorf("--pick %q: %+v", opt, r)
		}
	}
	many := make([]string, 256)
	for i := range many {
		many[i] = fmt.Sprintf("option-%d", i)
	}
	if r, o := e.decide("", "which?", "--pick", strings.Join(many, ",")); o.code != ExitUsage || !strings.Contains(r.Error, "at most 255") {
		t.Errorf("256 options: %+v", r)
	}
	if len(srv.Calls()) != 0 {
		t.Fatal("a bad flag asks the classifier nothing")
	}
}

func TestS3_Decide_RankPutsTheBestFitFirstAndAsksOneQuestionPerItem(t *testing.T) {
	scores := map[string]float64{"bug1": 1, "bug2": 3.6, "bug3": 2.2}
	e, srv := decideEnv(t, func(req testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		item, _ := req.State["item"].(string)
		return map[string]testkit.Answer{qRank: testkit.Score(scores[item], rankLevels, evenly(5), 0.9)}, 0
	})
	o := e.run("", "decide", "order by urgency", "--rank", "bug1,bug2,bug3")
	if o.code != ExitOK || o.stdout != "bug2\nbug3\nbug1\n" {
		t.Fatalf("%+v", o)
	}
	r, _ := e.decide("", "order by urgency", "--rank", "bug1,bug2,bug3")
	d := dataOf(t, r)
	rk, _ := d["ranking"].([]any)
	if len(rk) != 3 || d["calibrated"] != true {
		t.Fatalf("%v", d)
	}
	first, _ := rk[0].(map[string]any)
	if first["item"] != "bug2" || first["score"] != 3.6 {
		t.Fatalf("%v", rk)
	}
	seen := map[string]bool{}
	for _, c := range srv.Calls() {
		seen[fmt.Sprint(c.State["item"])] = true
		q := c.Questions[qRank]
		levels, _ := q["criteria"].([]any)
		if q["type"] != "score" || q["instructions"] != "order by urgency" || len(levels) != len(rankLevels) || len(c.Questions) != 1 {
			t.Fatalf("%v", c.Questions)
		}
		if c.State["role"] != roleRank {
			t.Fatalf("%v", c.State)
		}
	}
	if len(srv.Calls()) != 6 || len(seen) != 3 {
		t.Fatalf("one request per item, per run: %d calls, items %v", len(srv.Calls()), seen)
	}
}

func TestS3_Decide_RankKeepsTheGivenOrderForEqualScores(t *testing.T) {
	e, _ := decideEnv(t, func(req testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		return map[string]testkit.Answer{qRank: testkit.Score(2, rankLevels, evenly(5), 0.9)}, 0
	})
	o := e.run("", "decide", "which?", "--rank", "c,a,b")
	if o.code != ExitOK || o.stdout != "c\na\nb\n" {
		t.Fatalf("%+v", o)
	}
}

func TestS3_Decide_RankNeedsTwoDistinctItems(t *testing.T) {
	e, _ := decideEnv(t, yesNo(0.9))
	for _, items := range []string{"a", "a,a", "a,,b"} {
		if r, o := e.decide("", "which?", "--rank", items); o.code != ExitUsage || !strings.Contains(r.Error, "--rank") {
			t.Errorf("--rank %q: %+v", items, r)
		}
	}
}

func TestS3_Decide_FilterKeepsTheItemsThatAreYesAndNothingUnsure(t *testing.T) {
	e, srv := decideEnv(t, byItem(qFilter, map[string]float64{"a": 0.95, "b": 0.05, "c": 0.5, "d": 0.8}))
	r, o := e.decide("a\n\nb\n  c  \nd\n", "is this about billing?", "--filter")
	if o.code != ExitOK || r.Answer != "a\nd" {
		t.Fatalf("%+v %s", r, o.stderr)
	}
	d := dataOf(t, r)
	kept, _ := d["kept"].([]any)
	items, _ := d["items"].([]any)
	if len(kept) != 2 || kept[0] != "a" || kept[1] != "d" || len(items) != 4 || d["calibrated"] != true {
		t.Fatalf("%v", d)
	}
	for i, want := range []string{"yes", "no", "unsure", "yes"} {
		it, _ := items[i].(map[string]any)
		if it["answer"] != want || it["item"] != []string{"a", "b", "c", "d"}[i] {
			t.Errorf("item %d: %v", i, it)
		}
	}
	for _, c := range srv.Calls() {
		q := c.Questions[qFilter]
		if q["type"] != "noul" || q["instructions"] != "is this about billing?" || c.State["role"] != roleFilter {
			t.Fatalf("%v %v", c.Questions, c.State)
		}
	}
	if len(srv.Calls()) != 4 {
		t.Fatalf("blank lines are not items: %d requests", len(srv.Calls()))
	}
}

func TestS3_Decide_FilterReadsItsItemsFromFilesAndPrintsNothingWhenNonePass(t *testing.T) {
	e, srv := decideEnv(t, byItem(qFilter, map[string]float64{})) // every item is a no
	e.writeFile("items.txt", "one\ntwo\n")
	o := e.run("", "decide", "is it a fruit?", "--filter", "-f", "items.txt")
	if o.code != ExitOK || o.stdout != "" || o.stderr != "" {
		t.Fatalf("%+v", o)
	}
	if len(srv.Calls()) != 2 {
		t.Fatalf("%d", len(srv.Calls()))
	}
}

func TestS3_Decide_FilterNeedsAPromptAndItems(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.9))
	if r, o := e.decide("a\nb\n", "--filter"); o.code != ExitUsage || !strings.Contains(r.Error, "prompt") {
		t.Errorf("no prompt: %+v", r)
	}
	if r, o := e.decide("", "is it a fruit?", "--filter"); o.code != ExitUsage || !strings.Contains(r.Error, "no items") {
		t.Errorf("no items: %+v", r)
	}
	if len(srv.Calls()) != 0 {
		t.Fatal("a bad call asks the classifier nothing")
	}
}

func TestS3_Decide_OneModeAtATime(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.9))
	for _, args := range [][]string{
		{"--pick", "a,b", "--rank", "a,b"}, {"--pick", "a,b", "--filter"}, {"--rank", "a,b", "--filter"},
	} {
		r, o := e.decide("x\n", append([]string{"which?"}, args...)...)
		if o.code != ExitUsage || !strings.Contains(r.Error, "cannot be combined") {
			t.Errorf("%v: %+v", args, r)
		}
	}
	if len(srv.Calls()) != 0 {
		t.Fatal("a bad call asks the classifier nothing")
	}
	// the flags are wrong whatever the config says: exit 2 comes before exit 3
	bare := newEnv(t)
	if r, o := bare.decide("", "which?", "--pick", "a,b", "--filter"); o.code != ExitUsage || !strings.Contains(r.Error, "cannot be combined") {
		t.Errorf("%+v", r)
	}
}

func TestS3_Decide_AFilterHasAtMost1000ItemsAndNoneIsAsked(t *testing.T) {
	e, srv := decideEnv(t, everyItem(0.9))
	r, o := e.decide(strings.Repeat("item\n", 1001), "is it fine?", "--filter")
	if o.code != ExitUsage || !strings.Contains(r.Error, "at most 1000") {
		t.Fatalf("%+v", r)
	}
	if len(srv.Calls()) != 0 {
		t.Fatalf("%d requests", len(srv.Calls()))
	}
}

func TestS3_Decide_AtMost16QuestionsAreInFlight(t *testing.T) {
	var cur, most atomic.Int32
	e, srv := decideEnv(t, func(req testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		n := cur.Add(1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
		cur.Add(-1)
		return map[string]testkit.Answer{qFilter: testkit.Noul(0.9)}, 0
	})
	r, o := e.decide(strings.Repeat("item\n", 48), "is it fine?", "--filter")
	if o.code != ExitOK || len(srv.Calls()) != 48 || len(dataOf(t, r)["kept"].([]any)) != 48 {
		t.Fatalf("%d %+v", len(srv.Calls()), o)
	}
	if m := most.Load(); m > 16 || m < 2 {
		t.Fatalf("up to 16 at once, and more than one: %d", m)
	}
}

func TestS3_Decide_AFailureNamesTheItemByNumberAndStopsTheRest(t *testing.T) {
	e, srv := decideEnv(t, func(req testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		if req.State["item"] == "secret-three" {
			time.Sleep(40 * time.Millisecond) // the items before it have answered by then
			return nil, 400
		}
		time.Sleep(10 * time.Millisecond)
		return map[string]testkit.Answer{qFilter: testkit.Noul(0.9)}, 0
	})
	items := "one\ntwo\nsecret-three\nfour\n" + strings.Repeat("more\n", 396)
	r, o := e.decide(items, "is it fine?", "--filter")
	if o.code != ExitError || !strings.Contains(r.Error, "item 3") || strings.Contains(r.Error, "secret") {
		t.Fatalf("an item is named by its number, never its text: %+v", r)
	}
	if n := len(srv.Calls()); n >= 400 {
		t.Fatalf("the rest was not stopped: %d requests", n)
	}
	if r.Answer != "" {
		t.Fatalf("a failed filter has no partial answer: %q", r.Answer)
	}
}

// A profile that cannot take a file refuses it before anything is sent, so an answer is never about
// a file the model did not see.
func TestS3_Decide_AFileTheProfileCannotTakeIsRefusedAndNothingIsSent(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.9))
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	e.writeFile("shot.png", png)
	e.writeFile("doc.pdf", "%PDF-1.4\n")
	e.writeFile("blob.bin", "abc\x00def")
	llm := e.mock("t", testkit.OpenAI, say(`{"answer":{"noul":0.9}}`))
	for _, args := range [][]string{
		{"-f", "shot.png"}, {"-f", "doc.pdf"}, {"--pick", "shot.png,doc.pdf"}, {"--rank", "shot.png,x"}, {"--filter", "-f", "shot.png"},
		{"-f", "https://example.com/a.mp4"}, {"-p", "t", "-f", "shot.png"},
	} {
		r, o := e.decide("", append([]string{"is it fine?"}, args...)...)
		if o.code != ExitConfig || !strings.Contains(r.Error, "cannot decide about") || !strings.Contains(r.Error, "nothing was sent") {
			t.Errorf("%v: %+v", args, r)
		}
	}
	if r, o := e.decide(png, "is it fine?"); o.code != ExitConfig || !strings.Contains(r.Error, "cannot decide about stdin") {
		t.Errorf("an image on stdin: %+v", r)
	}
	if r, o := e.decide("", "is it fine?", "-f", "blob.bin"); o.code != ExitUsage || !strings.Contains(r.Error, "not text") {
		t.Errorf("bytes of no known type: %+v", r)
	}
	if len(srv.Calls()) != 0 || llm.Hits() != 0 {
		t.Fatal("what is refused is not sent")
	}
}

func TestS3_Decide_FlagsThatDoNotApplyAreRefusedAndToolsAreIgnored(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.9))
	for _, args := range [][]string{
		{"--session", "s1"}, {"--schema", `{"type":"object"}`}, {"--system", "be terse"},
	} {
		r, o := e.decide("", append([]string{"is it fine?"}, args...)...)
		if o.code != ExitUsage || r.Type != DoesDecision || !strings.Contains(r.Error, args[0]) {
			t.Errorf("%v: %+v", args, r)
		}
	}
	if len(srv.Calls()) != 0 {
		t.Fatal("a refused flag asks the classifier nothing")
	}
	r, o := e.decide("", "is it fine?", "--tools", "freehand", "--approve", "bypass")
	if o.code != ExitOK || r.Answer != "yes" {
		t.Fatalf("tools and approve have nothing to do with a decision, and are accepted: %+v", r)
	}
	if rec := e.lastAudit(); rec.Tools != ToolsNone {
		t.Fatalf("a decision runs with no tools: %q", rec.Tools)
	}
}

func TestS3_Decide_TheAuditRecordIsOfTypeDecision(t *testing.T) {
	e, _ := decideEnv(t, yesNo(0.05))
	r, o := e.decide("", "is it fine?")
	if o.code != ExitNo {
		t.Fatalf("%+v", r)
	}
	recs := e.auditRecords()
	if len(recs) != 1 {
		t.Fatalf("one record: %d", len(recs))
	}
	rec := recs[0]
	if rec.Type != DoesDecision || rec.Exit != ExitNo || rec.Status != StatusOK || rec.Profile != "g" || rec.Provider != "custom" ||
		rec.Turns != 1 || rec.Usage.Total != 15 || rec.Prompt != "" || rec.Answer != "" {
		t.Fatalf("%+v", rec)
	}
	if rec.RunID != r.RunID || rec.CallID != r.CallID {
		t.Fatalf("the record is the call's: %+v", rec)
	}
}

func TestS3_Decide_EachAnswerIsCountedInTheBudgetAndTheLedger(t *testing.T) {
	e, srv := decideEnv(t, everyItem(0.9))
	srv.ReportUsage(100, 20, 0)
	r, o := e.decide("a\nb\nc\n", "is it fine?", "--filter")
	if o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	if r.Turns != 3 || r.Usage != (Usage{In: 300, Out: 60, Total: 360}) {
		t.Fatalf("turns %d, usage %+v", r.Turns, r.Usage)
	}
	st, err := openLedger(e.home, r.RunID).peek()
	if err != nil || st.Tokens != 360 {
		t.Fatalf("the ledger holds what was spent: %+v %v", st, err)
	}
}

func TestS3_Decide_UsageThatIsNotReportedIsEstimatedAndMarked(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.9))
	srv.ReportUsage(0, 0, 0)
	r, _ := e.decide("", "is it fine?")
	if !r.Usage.Estimated || r.Usage.In == 0 || r.Usage.Out != 0 || r.Usage.Total != r.Usage.In {
		t.Fatalf("%+v", r.Usage)
	}
}

func TestS3_Decide_ACostTheBackendReportsIsUsedAsItIsElseTheProfilesPrice(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.9))
	srv.ReportUsage(100, 10, 0.002)
	r, _ := e.decide("", "is it fine?")
	if r.USDSource != SourceReported || math.Abs(r.USD-0.002) > 1e-9 {
		t.Fatalf("%v %s", r.USD, r.USDSource)
	}

	e2, srv2 := decideEnv(t, yesNo(0.9))
	e2.profile("g", fmt.Sprintf("{does: decision, provider: custom, url: %s, model: mock-classifier, price: {in: 3, out: 15}}", srv2.URL()))
	srv2.ReportUsage(100, 10, 0)
	r, _ = e2.decide("", "is it fine?")
	if r.USDSource != SourceProfile || math.Abs(r.USD-0.00045) > 1e-9 {
		t.Fatalf("%v %s", r.USD, r.USDSource)
	}
}

func TestS3_Decide_ASpentBudgetStopsTheBatchAndKeepsWhatWasSpent(t *testing.T) {
	e, srv := decideEnv(t, everyItem(0.9))
	srv.ReportUsage(60, 0, 0)
	r, o := e.decide(strings.Repeat("item\n", 60), "is it fine?", "--filter", "--budget", "100")
	if o.code != ExitIncomplete || r.Status != StatusIncomplete || !strings.Contains(r.Error, "token budget") {
		t.Fatalf("%+v", r)
	}
	if r.Usage.Total < 120 || r.Turns < 2 {
		t.Fatalf("what was spent is kept: %+v turns %d", r.Usage, r.Turns)
	}
	if n := len(srv.Calls()); n >= 60 {
		t.Fatalf("the questions after the limit were not asked: %d requests", n)
	}
	if rec := e.lastAudit(); rec.Exit != ExitIncomplete || rec.Usage.Total != r.Usage.Total {
		t.Fatalf("%+v", rec)
	}
}

func TestS3_Decide_AMissingKeyIsExit3NamingTheVariable(t *testing.T) {
	t.Setenv("ASKX_TEST_DECIDE_KEY", "")
	e := newEnv(t)
	e.profile("g", "{does: decision, provider: custom, url: http://127.0.0.1:9, model: m, key_env: ASKX_TEST_DECIDE_KEY}")
	e.useDefault("decision", "g")
	r, o := e.decide("", "is it fine?")
	if o.code != ExitConfig || !strings.Contains(r.Error, "env var ASKX_TEST_DECIDE_KEY") || !strings.Contains(r.Error, "is not set") {
		t.Fatalf("%+v", r)
	}
}

func TestS3_Decide_AFailingClassifierIsExit1AndFallsToTheNextProfile(t *testing.T) {
	bad := testkit.NewClassifierServer(t, func(testkit.ClassifierRequest) (map[string]testkit.Answer, int) { return nil, 400 })
	good := testkit.NewClassifierServer(t, yesNo(0.9))
	e := newEnv(t)
	e.profile("bad", fmt.Sprintf("{does: decision, provider: custom, url: %s, model: m}", bad.URL()))
	e.useDefault("decision", "bad")
	r, o := e.decide("", "is it fine?")
	if o.code != ExitError || !strings.Contains(r.Error, "400") {
		t.Fatalf("%+v", r)
	}

	e.profile("bad", fmt.Sprintf("{does: decision, provider: custom, url: %s, model: m, fallback: [good]}", bad.URL()))
	e.profile("good", fmt.Sprintf("{does: decision, provider: custom, url: %s, model: m}", good.URL()))
	r, o = e.decide("", "is it fine?")
	if o.code != ExitOK || r.Profile != "good" {
		t.Fatalf("%+v", r)
	}
	rec := e.lastAudit()
	if len(rec.FallbackAttempts) != 1 || rec.FallbackAttempts[0].Profile != "bad" {
		t.Fatalf("%+v", rec.FallbackAttempts)
	}
}

func TestS3_Decide_TheModelFlagReplacesTheProfilesModel(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.9))
	e.decide("", "is it fine?", "--model", "other-model")
	if got := srv.Calls()[0].Model; got != "other-model" {
		t.Fatalf("%q", got)
	}
}

func TestS3_Decide_OutWritesTheAnswerToAFile(t *testing.T) {
	e, _ := decideEnv(t, byItem(qFilter, map[string]float64{"a": 0.9, "b": 0.1, "c": 0.9}))
	r, o := e.decide("a\nb\nc\n", "is it fine?", "--filter", "-o", "kept.txt")
	if o.code != ExitOK || r.Answer != "" || len(r.Files) != 1 || r.Files[0] != "kept.txt" {
		t.Fatalf("%+v", r)
	}
	if got := e.readFile("kept.txt"); got != "a\nc\n" {
		t.Fatalf("%q", got)
	}
}

func TestS3_Decide_StreamEndsWithADoneEventForANo(t *testing.T) {
	e, _ := decideEnv(t, yesNo(0.05))
	o := e.run("", "decide", "--stream", "is it fine?")
	if o.code != ExitNo {
		t.Fatalf("%+v", o)
	}
	evs := events(t, o.stdout)
	if len(evs) != 1 || evs[0]["type"] != "done" {
		t.Fatalf("a no is a finished call, not a failed one: %v", evs)
	}
	res, _ := evs[0]["result"].(map[string]any)
	if res["exit_code"] != float64(ExitNo) || res["answer"] != "no" || res["type"] != "decision" {
		t.Fatalf("%v", res)
	}
}

func TestS3_Decide_ADecisionAgentIsCalledWithItsNameAndItsBodyIsTheRole(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.05))
	e.globalAgent("gate", agentFile("does: decision\ndescription: Is the change safe?\nprofile: g\nschema: {type: object}", "You are a strict reviewer."))
	for _, args := range [][]string{{"@gate", "is it fine?"}, {"decide", "@gate", "is it fine?"}} {
		before := len(srv.Calls())
		o := e.run("", append(args[:len(args):len(args)], "--json")...)
		var r Result
		if err := json.Unmarshal([]byte(strings.TrimSpace(o.stdout)), &r); err != nil {
			t.Fatalf("%q %v", o.stdout, err)
		}
		if o.code != ExitNo || r.Type != DoesDecision || r.Agent != "gate" || r.Answer != "no" {
			t.Fatalf("%v: %+v", args, r)
		}
		c := srv.Calls()[before]
		if c.State["role"] != "You are a strict reviewer." {
			t.Fatalf("the body of a decision agent is its role: %v", c.State)
		}
	}
	rec := e.lastAudit()
	if rec.Agent != "gate" || len(rec.Warnings) == 0 || !strings.Contains(rec.Warnings[0], "schema") {
		t.Fatalf("an agent's schema is not used, and the record says so: %+v", rec)
	}
}

func TestS3_Decide_ATextAgentCannotDecideAndADecisionAgentHasNoSession(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.9))
	e.mock("m", testkit.OpenAI, say("hi"))
	e.globalAgent("writer", agentFile("does: text\ndescription: Writes", "You write."))
	e.globalAgent("gate", agentFile("does: decision\ndescription: Is the change safe?\nprofile: g", "You are a strict reviewer."))
	if r, o := e.decide("", "@writer", "is it fine?"); o.code != ExitUsage || !strings.Contains(r.Error, "does text") {
		t.Errorf("%+v", r)
	}
	if r, o := e.ask("", "@gate", "is it fine?", "--session", "s1"); o.code != ExitUsage || !strings.Contains(r.Error, "--session") {
		t.Errorf("%+v", r)
	}
	if r, o := e.ask("", "@gate", "is it fine?", "--system", "x"); o.code != ExitUsage {
		t.Errorf("%+v", r)
	}
	if len(srv.Calls()) != 0 {
		t.Fatal("nothing was asked")
	}
}

func TestS3_Decide_ATextProfileIsTheSchemaFallbackAndSaysItIsNotCalibrated(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("t", testkit.OpenAI, say(`{"answer":{"noul":0.9}}`))
	e.useDefault("decision", "t")
	r, o := e.decide("", "is it fine?")
	if o.code != ExitOK || r.Answer != "yes" || r.Type != DoesDecision || r.Profile != "t" {
		t.Fatalf("%+v %s", r, o.stderr)
	}
	d := dataOf(t, r)
	if d["calibrated"] != false || d["probability"] != 0.9 {
		t.Fatalf("data %v", d)
	}
	req := llm.Last()
	if len(req.ToolNames()) != 0 || !strings.Contains(req.System(), roleAnswer) {
		t.Fatalf("a bare model, told its role: tools %v system %q", req.ToolNames(), req.System())
	}
	// the call it made is counted in the result and the record, and writes no record of its own
	if r.Turns != 1 || r.Usage.In != 10 || r.Usage.Out != 5 || r.Usage.Total != 15 {
		t.Fatalf("turns %d usage %+v", r.Turns, r.Usage)
	}
	recs := e.auditRecords()
	if len(recs) != 1 || recs[0].Type != DoesDecision || recs[0].Usage.Total != 15 || recs[0].Turns != 1 {
		t.Fatalf("one record, the decision's: %+v", recs)
	}
	if st, err := openLedger(e.home, r.RunID).peek(); err != nil || st.Tokens != 15 {
		t.Fatalf("what the call spent is in the ledger once: %+v %v", st, err)
	}
}

func TestS3_Decide_ATextProfileCanPickAndFilterToo(t *testing.T) {
	e := newEnv(t)
	e.mockFunc("t", testkit.OpenAI, func(req testkit.Request) testkit.Turn {
		text := req.LastUserText()
		switch {
		case strings.Contains(text, `"pick"`) && strings.Contains(text, "Choose exactly one option"):
			return say(`{"pick":{"choice":"red","confidence":0.9}}`)
		case strings.Contains(text, `"item": "apple"`), strings.Contains(text, `"item": "pear"`):
			return say(`{"keep":{"noul":0.95}}`)
		}
		return say(`{"keep":{"noul":0.02}}`)
	})
	e.useDefault("decision", "t")
	r, o := e.decide("", "which colour is an apple?", "--pick", "red,blue")
	if o.code != ExitOK || r.Answer != "red" || dataOf(t, r)["calibrated"] != false {
		t.Fatalf("%+v", r)
	}
	r, o = e.decide("apple\nhammer\npear\n", "is it a fruit?", "--filter")
	if o.code != ExitOK || r.Answer != "apple\npear" || dataOf(t, r)["calibrated"] != false {
		t.Fatalf("%+v", r)
	}
	if r.Turns != 3 || r.Usage.Total != 45 {
		t.Fatalf("each question is a call, and all are counted: turns %d usage %+v", r.Turns, r.Usage)
	}
	if n := len(e.auditRecords()); n != 2 {
		t.Fatalf("a record for each decide call and none for the calls inside: %d", n)
	}
}

func TestS3_Decide_ATextProfileThatRunsOutOfBudgetStopsTheCall(t *testing.T) {
	e := newEnv(t)
	e.mock("t", testkit.OpenAI, say(`{"answer":{"noul":0.9}}`))
	e.useDefault("decision", "t")
	r, o := e.decide("", "is it fine?", "--budget", "5")
	if o.code != ExitIncomplete || r.Status != StatusIncomplete || r.Usage.Total != 15 {
		t.Fatalf("%+v", r)
	}
}

func TestS3_Decide_TheLibraryReturnsTheAnswerAsAnExitCodeAndNoError(t *testing.T) {
	e, _ := decideEnv(t, yesNo(0.1))
	c, err := New(WithHome(e.home), WithEnv(func(k string) string { return e.vars[k] }))
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Decide(context.Background(), "is it fine?")
	if err != nil || res.ExitCode != ExitNo || res.Answer != "no" || res.Type != DoesDecision {
		t.Fatalf("%+v %v", res, err)
	}

	e2, _ := decideEnv(t, func(testkit.ClassifierRequest) (map[string]testkit.Answer, int) {
		return map[string]testkit.Answer{qPick: testkit.Choice("a", map[string]float64{"a": 0.5, "b": 0.5}, 0.5)}, 0
	})
	c2, _ := New(WithHome(e2.home), WithEnv(func(k string) string { return e2.vars[k] }))
	res, err = c2.Decide(context.Background(), "which?", WithPick("a", "b"))
	if err != nil || res.ExitCode != ExitUnsure || res.Answer != "unsure" {
		t.Fatalf("%+v %v", res, err)
	}

	if _, err := c.Ask(context.Background(), "x", WithPick("a", "b")); !errors.Is(err, ErrUsage) {
		t.Fatalf("pick, rank and filter belong to Decide: %v", err)
	}
	if _, err := c.Decide(context.Background(), "x", WithSession("s")); !errors.Is(err, ErrUsage) {
		t.Fatalf("%v", err)
	}
	if res, err := c.Decide(context.Background(), "x", WithPick("a")); !errors.Is(err, ErrUsage) || res.ExitCode != ExitUsage {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestS3_Decide_TheLibraryRefusesWhatADecisionHasNoUseFor(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.9))
	c, err := New(WithHome(e.home), WithEnv(func(k string) string { return e.vars[k] }))
	if err != nil {
		t.Fatal(err)
	}
	for name, opt := range map[string]Option{
		"session": WithSession("s"),
		"schema":  WithSchema(`{"type":"object"}`),
		"system":  WithSystem("be brief"),
		"no type": WithMedia(MemMedia{Name: "a.bin", MIME: "application/zip", Data: []byte("x")}),
	} {
		res, err := c.Decide(context.Background(), "is it fine?", opt)
		if !errors.Is(err, ErrUsage) || res == nil || res.ExitCode != ExitUsage {
			t.Errorf("%s: %+v %v", name, res, err)
		}
	}
	if len(srv.Calls()) != 0 {
		t.Fatal("nothing was asked")
	}
}

func TestS3_Decide_ATextProfileMayBeNamedWithPAndTheModelFlagReachesIt(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.9))
	llm := e.mock("t", testkit.OpenAI, say(`{"answer":{"noul":0.1}}`))
	r, o := e.decide("", "is it fine?", "-p", "t", "--model", "other-model")
	if o.code != ExitNo || r.Answer != "no" || r.Profile != "t" || dataOf(t, r)["calibrated"] != false {
		t.Fatalf("%+v %s", r, o.stderr)
	}
	if got := llm.Last().Model(); got != "other-model" {
		t.Fatalf("the text profile was called with model %q", got)
	}
	if len(srv.Calls()) != 0 {
		t.Fatal("the default decision profile was not asked")
	}
}

func TestS3_Decide_ADecisionIsMadeInsideARunTreeAndCountsTowardItsBudget(t *testing.T) {
	e, srv := decideEnv(t, everyItem(0.9))
	srv.ReportUsage(100, 0, 0)
	// a child of a run that has a budget of 150 tokens: the first answer fits, the second does not
	e.vars[envRunID] = "run-parent"
	e.vars[envParentID] = "call-parent"
	e.vars[envDepth] = "1"
	if err := os.MkdirAll(ledgerDir(e.home), 0o700); err != nil {
		t.Fatal(err)
	}
	tokens := int64(150)
	led := openLedger(e.home, "run-parent")
	if err := led.start(ledgerLimits{Tokens: &tokens}); err != nil {
		t.Fatal(err)
	}
	r, o := e.decide("a\nb\n", "is it fine?", "--filter")
	if o.code != ExitIncomplete {
		t.Fatalf("%+v", r)
	}
	if st, _ := led.peek(); st.Tokens < 150 {
		t.Fatalf("what the decision spent is in the ledger of the run it belongs to: %+v", st)
	}
	rec := e.lastAudit()
	if rec.RunID != "run-parent" || rec.ParentID != "call-parent" || rec.Depth != 1 || rec.Type != DoesDecision {
		t.Fatalf("%+v", rec)
	}
}

func TestS16_0_Doctor_ADecisionKeyIsLookedForWhereACallLooksForIt(t *testing.T) {
	t.Setenv("ASKX_TEST_DECIDE_KEY", "")
	e := newEnv(t)
	e.profile("g", "{does: decision, provider: custom, url: http://127.0.0.1:9, model: m, key_env: ASKX_TEST_DECIDE_KEY}")
	e.useDefault("decision", "g")
	// a key that is only in an .env file is not one a classifier is given
	e.vars["ASKX_TEST_DECIDE_KEY"] = "in-the-test-environment"
	e.writeFile(".env", "ASKX_TEST_DECIDE_KEY=in-the-env-file\n")
	m, o := e.cmd("doctor")
	if o.code != ExitConfig || m["healthy"] != false {
		t.Fatalf("a call cannot find the key, so doctor does not either: %+v %v", o, m)
	}
	checks, _ := m["checks"].([]any)
	c, _ := checks[0].(map[string]any)
	problems, _ := c["problems"].([]any)
	if len(problems) != 1 || !strings.Contains(fmt.Sprint(problems[0]), "ASKX_TEST_DECIDE_KEY") {
		t.Fatalf("%v", c)
	}
	t.Setenv("ASKX_TEST_DECIDE_KEY", "in-the-process")
	if m, o := e.cmd("doctor"); o.code != ExitOK || m["healthy"] != true {
		t.Fatalf("%+v %v", o, m)
	}
}

func TestS16_0_ProfileTest_ADecisionProfileMakesOneLiveCallAndAnyAnswerIsOK(t *testing.T) {
	e, srv := decideEnv(t, yesNo(0.5)) // an unsure answer is an answer
	m, o := e.cmd("profile", "test", "g")
	live, _ := m["live"].(map[string]any)
	if o.code != ExitOK || m["status"] != "ok" || live["ok"] != true || live["reply"] != "unsure" || live["calibrated"] != true {
		t.Fatalf("%+v %v", o, m)
	}
	if len(srv.Calls()) != 1 {
		t.Fatalf("one live call: %d", len(srv.Calls()))
	}

	bad := testkit.NewClassifierServer(t, func(testkit.ClassifierRequest) (map[string]testkit.Answer, int) { return nil, 400 })
	e.profile("bad", fmt.Sprintf("{does: decision, provider: custom, url: %s, model: m}", bad.URL()))
	m, o = e.cmd("profile", "test", "bad")
	live, _ = m["live"].(map[string]any)
	if o.code != ExitError || m["status"] != "error" || live["ok"] != false || live["error"] == "" {
		t.Fatalf("%+v %v", o, m)
	}
}
