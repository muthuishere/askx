package askx

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// A text call that has tools may make an image or a video: ToolNexus gives it generate_image and
// generate_video, made of the profiles named by defaults.image and defaults.video (spec sections
// 3, 6 and 9). A generation costs money, so a model's call to one of them is a secure operation:
// denied under deny, put to someone under ask, allowed under bypass.

var drawFox = map[string]any{"prompt": "a red fox"}

// text is a text profile "m" whose model says what the turns say.
func (m *mediaEnv) text(turns ...testkit.Turn) *testkit.LLM {
	m.t.Helper()
	return m.env.mock("m", testkit.OpenAI, turns...)
}

// mediaDirOf is where the files the tools made in a run are kept.
func (m *mediaEnv) mediaDirOf(runID string) string { return filepath.Join(m.home, "media", runID) }

func TestS3_Media_ATextCallIsOfferedTheToolsOfTheDefaultProfilesThatCanBeUsed(t *testing.T) {
	m := newMediaEnv(t)
	llm := m.env.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn { return say("x") })

	offered := func(args ...string) []string {
		t.Helper()
		if r, o := m.ask("", append(args, "hi")...); o.code != ExitOK {
			t.Fatalf("%+v", r)
		}
		return llm.Last().ToolNames()
	}
	names := offered()
	if !slices.Contains(names, "generate_image") || !slices.Contains(names, "generate_video") || !slices.Contains(names, "bash") {
		t.Fatalf("the media tools come with the standard ones: %v", names)
	}

	delete(m.defaults, "video")
	m.write()
	names = offered()
	if !slices.Contains(names, "generate_image") || slices.Contains(names, "generate_video") {
		t.Fatalf("only the profile that is set is offered: %v", names)
	}

	if names := offered("--tools", "none"); len(names) != 0 {
		t.Fatalf("a call with no tools has none: %v", names)
	}

	delete(m.defaults, "image")
	m.write()
	built := len(m.configs())
	names = offered()
	if slices.Contains(names, "generate_image") || slices.Contains(names, "generate_video") || !slices.Contains(names, "bash") {
		t.Fatalf("with no default image or video profile there is no tool for either: %v", names)
	}
	if len(m.configs()) != built {
		t.Fatal("a client was built for a profile that no call uses")
	}
}

func TestS3_Media_AToolThatCouldOnlyFailIsNotOfferedAndTheRecordSaysWhy(t *testing.T) {
	m := newMediaEnv(t)
	llm := m.env.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn { return say("x") })
	m.profile("clip", "{does: video, provider: fal, model: kling-x, key_env: FAL_VIDEO_KEY, price: {unit: 0.1}}")
	if r, o := m.ask("", "hi"); o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	names := llm.Last().ToolNames()
	if !slices.Contains(names, "generate_image") || slices.Contains(names, "generate_video") {
		t.Fatalf("a video profile with no key is not offered: %v", names)
	}
	w := strings.Join(m.lastAudit().Warnings, "\n")
	if !strings.Contains(w, "generate_video is not offered") || !strings.Contains(w, "FAL_VIDEO_KEY") {
		t.Fatalf("%q", w)
	}
	if strings.Contains(w, mediaKey) {
		t.Fatal("a key is in the record")
	}

	// a USD budget needs every generation to have a price: a profile with none is not offered
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY}")
	m.profile("clip", "{does: video, provider: fal, model: kling-x, key_env: FAL_API_KEY, price: {unit: 0.1}}")
	m.profile("m", "{does: text, provider: openai, url: "+llm.URL()+", model: mock-small, price: {in: 1, out: 1}}")
	if r, o := m.ask("", "--budget", "$1", "hi"); o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	names = llm.Last().ToolNames()
	if slices.Contains(names, "generate_image") || !slices.Contains(names, "generate_video") {
		t.Fatalf("%v", names)
	}
	if w := strings.Join(m.lastAudit().Warnings, "\n"); !strings.Contains(w, `generate_image is not offered: profile "pic" has no price, and a USD budget needs one`) {
		t.Fatalf("%q", w)
	}
}

func TestS9_Media_AModelsPaidGenerationIsDeniedByDefaultAndNothingIsMade(t *testing.T) {
	m := newMediaEnv(t)
	llm := m.text(call("generate_image", drawFox), say("Here is your fox!"))
	r, o := m.ask("", "draw a fox")
	if o.code != ExitDenied || r.Status != StatusDenied {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(r.Error, "paid generation: generate_image") || !strings.Contains(r.Error, "--approve ask or bypass") {
		t.Fatalf("the error says what would allow it: %q", r.Error)
	}
	if r.Answer != "" || llm.Hits() != 1 {
		t.Fatalf("the run stops at the denial: %+v hits %d", r, llm.Hits())
	}
	if len(m.mock.Calls()) != 0 || len(r.Files) != 0 || r.Turns != 1 {
		t.Fatalf("nothing is made: %d calls, files %v, turns %d", len(m.mock.Calls()), r.Files, r.Turns)
	}
	if len(r.ToolCalls) != 1 || r.ToolCalls[0].Name != "generate_image" || r.ToolCalls[0].Decision != "deny" || r.ToolCalls[0].OK || !strings.Contains(r.ToolCalls[0].Reason, "paid generation") {
		t.Fatalf("%+v", r.ToolCalls)
	}
	if rec := m.lastAudit(); rec.Exit != ExitDenied || len(rec.ToolCalls) != 1 || rec.ToolCalls[0].Decision != "deny" {
		t.Fatalf("%+v", rec)
	}
	if _, err := os.Stat(m.mediaDirOf(r.RunID)); err == nil {
		if ents, _ := os.ReadDir(m.mediaDirOf(r.RunID)); len(ents) != 0 {
			t.Fatalf("a file was kept: %v", ents)
		}
	}

	// a person's own call, in the same home under the same policy, is not a model's
	if r, o := m.ask("", "a red fox", "-o", "fox.png"); o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
}

func TestS9_Media_UnderBypassAModelsGenerationIsMadeCountedAndKeptInTheHome(t *testing.T) {
	m := newMediaEnv(t)
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, cost: 5k, price: {unit: 0.04}}")
	llm := m.text(
		testkit.Turn{Calls: []testkit.Call{{Name: "generate_image", Args: drawFox}}, Usage: &testkit.Usage{In: 100, Out: 20}},
		testkit.Turn{Text: "made it", Usage: &testkit.Usage{In: 130, Out: 5}})
	r, o := m.ask("", "--approve", "bypass", "draw a fox")
	if o.code != ExitOK || r.Answer != "made it" || llm.Hits() != 2 {
		t.Fatalf("%+v", r)
	}
	if calls := m.mock.Calls(); len(calls) != 1 || calls[0].Verb != "image" || calls[0].Args["prompt"] != "a red fox" {
		t.Fatalf("%+v", calls)
	}

	// the file is where nothing else is: the media directory of the run, in the home
	ents, err := os.ReadDir(m.mediaDirOf(r.RunID))
	if err != nil || len(ents) != 1 || !strings.HasPrefix(ents[0].Name(), "image-") || !strings.HasSuffix(ents[0].Name(), ".png") {
		t.Fatalf("%v %v", ents, err)
	}
	kept := filepath.Join(m.mediaDirOf(r.RunID), ents[0].Name())
	if b, _ := os.ReadFile(kept); string(b) != string(testkit.TinyPNG) {
		t.Fatalf("%d bytes", len(b))
	}
	if st, _ := os.Stat(m.mediaDirOf(r.RunID)); st.Mode().Perm() != 0o700 {
		t.Fatalf("the directory is private to the user: %v", st.Mode())
	}
	if len(r.Files) != 1 || r.Files[0] != kept {
		t.Fatalf("files = %v, want %s", r.Files, kept)
	}
	tc := r.ToolCalls[0]
	if tc.Name != "generate_image" || !tc.OK || tc.Decision != "allow" || tc.Path != kept {
		t.Fatalf("%+v", tc)
	}
	if rs := llm.Last().ToolResults(); len(rs) != 1 || !strings.Contains(rs[0].Content, "image ready: "+kept) {
		t.Fatalf("the model is told where the file is: %+v", rs)
	}

	// the two turns of the model and the generation
	if r.Turns != 3 || r.Usage.In != 230 || r.Usage.Out != 5025 || !r.Usage.Estimated {
		t.Fatalf("%+v turns %d", r.Usage, r.Turns)
	}
	if r.USD != 0.04 {
		t.Fatalf("usd = %v from %s", r.USD, r.USDSource)
	}
	if st := m.spent(r.RunID); st.Tokens != 5255 {
		t.Fatalf("the ledger holds the generation with the turns: %+v", st)
	}
	if rec := m.lastAudit(); len(rec.Files) != 1 || rec.Files[0] != kept || rec.Approve != "bypass" {
		t.Fatalf("%+v", rec)
	}
}

func TestS16_7_Media_AVideoTheModelAsksForIsCountedBySecondsAndTheArgumentsReachTheClient(t *testing.T) {
	m := newMediaEnv(t)
	m.profile("clip", "{does: video, provider: fal, model: kling-x, key_env: FAL_API_KEY, cost: 2k, price: {unit: 0.1}}")
	m.text(call("generate_video", map[string]any{"prompt": "a fox runs", "seconds": 6}), say("made it"))
	r, o := m.ask("", "--approve", "bypass", "film a fox")
	if o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	calls := m.mock.Calls()
	if len(calls) != 1 || calls[0].Verb != "video" || calls[0].Args["prompt"] != "a fox runs" || calls[0].Args["seconds"] != float64(6) {
		t.Fatalf("%+v", calls)
	}
	if r.Usage.Out < 12_000 || fmt.Sprintf("%.2f", r.USD) != "0.60" {
		t.Fatalf("6 seconds at 2k tokens and 0.1: %+v usd %v", r.Usage, r.USD)
	}
	if len(r.Files) != 1 || !strings.HasSuffix(r.Files[0], ".mp4") {
		t.Fatalf("%v", r.Files)
	}
}

func TestS9_Media_UnderAskTheGenerationIsPutToThePersonAndTheAnswerDecidesIt(t *testing.T) {
	// a terminal that says yes
	m := newMediaEnv(t)
	m.set("approve: ask")
	llm := m.text(call("generate_image", drawFox), say("made it"))
	o := m.runWith(IO{Stdin: strings.NewReader("y\n"), Terminal: true}, "--json", "draw a fox")
	if o.code != ExitOK || !strings.Contains(o.stderr, "Approve the call to generate_image?") || !strings.Contains(o.stderr, "paid generation") {
		t.Fatalf("%+v", o)
	}
	if len(m.mock.Calls()) != 1 || llm.Hits() != 2 {
		t.Fatalf("calls %d, hits %d", len(m.mock.Calls()), llm.Hits())
	}
	if rec := m.lastAudit(); len(rec.Approvals) != 1 || rec.Approvals[0].Answer != answerApproved || rec.Approvals[0].By != byTerminal {
		t.Fatalf("%+v", rec.Approvals)
	}

	// a library caller that says no: the model is told, and nothing is made
	m2 := newMediaEnv(t)
	m2.set("approve: ask")
	m2.text(call("generate_image", drawFox), say("fine, no picture"))
	var seen []PendingRequest
	res, err := approvalClient(t, m2.env).Ask(context.Background(), "draw a fox", WithOnApproval(func(p PendingRequest) (bool, string) {
		seen = append(seen, p)
		return false, ""
	}))
	if err != nil || res.ExitCode != ExitOK || res.Answer != "fine, no picture" {
		t.Fatalf("%+v %v", res, err)
	}
	if len(seen) != 1 || seen[0].Data["tool"] != "generate_image" || len(m2.mock.Calls()) != 0 {
		t.Fatalf("%+v, %d calls", seen, len(m2.mock.Calls()))
	}
	if rec := m2.lastAudit(); len(rec.Approvals) != 1 || rec.Approvals[0].Answer != answerDeclined {
		t.Fatalf("%+v", rec.Approvals)
	}
}

func TestS9_Media_UnderAskWithNobodyToAnswerAGenerationIsDeniedAndTheErrorSaysHowToBeAsked(t *testing.T) {
	m := newMediaEnv(t)
	m.set("approve: ask")
	m.text(call("generate_image", drawFox), say("made it"))
	r, o := m.ask("", "draw a fox")
	if o.code != ExitDenied || !strings.Contains(r.Error, "paid generation: generate_image") || !strings.Contains(r.Error, "--session") {
		t.Fatalf("%+v", r)
	}
	if len(m.mock.Calls()) != 0 {
		t.Fatal("something was made")
	}
}

func TestS9_Media_UnderAskInASessionTheRunStopsAndAnApprovalMakesTheGeneration(t *testing.T) {
	m := newMediaEnv(t)
	m.set("approve: ask")
	llm := m.text(call("generate_image", drawFox), say("made it"))
	r, o := m.ask("", "--session", "pics", "draw a fox")
	if o.code != ExitPending || r.Pending == nil || r.Pending.Data["tool"] != "generate_image" {
		t.Fatalf("%+v", r)
	}
	if len(m.mock.Calls()) != 0 {
		t.Fatal("something was made before the answer")
	}
	res, o := m.answer("approve", "pics", r.Pending.ID)
	if o.code != ExitOK || res.Answer != "made it" || len(m.mock.Calls()) != 1 || llm.Hits() != 2 {
		t.Fatalf("%+v %+v", res, o)
	}
	if len(res.Files) != 1 || !strings.HasPrefix(res.Files[0], m.mediaDirOf(r.RunID)) {
		t.Fatalf("the run went on in the same run, so the file is in its directory: %v", res.Files)
	}
	// declined, nothing is made
	m3 := newMediaEnv(t)
	m3.set("approve: ask")
	m3.text(call("generate_image", drawFox), say("no picture then"))
	r, _ = m3.ask("", "--session", "pics", "draw a fox")
	res, o = m3.answer("decline", "pics", r.Pending.ID)
	if o.code != ExitOK || res.Answer != "no picture then" || len(m3.mock.Calls()) != 0 {
		t.Fatalf("%+v %+v", res, o)
	}
}

func TestS8_Media_AGenerationThatEndsOverTheLimitIsDeliveredAndTheRunStopsAtItsNextTurn(t *testing.T) {
	m := newMediaEnv(t)
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, cost: 5k}")
	llm := m.text(
		testkit.Turn{Calls: []testkit.Call{{Name: "generate_image", Args: drawFox}}, Usage: &testkit.Usage{In: 60, Out: 40}},
		testkit.Turn{Text: "never", Usage: &testkit.Usage{In: 1, Out: 1}})
	r, o := m.ask("", "--approve", "bypass", "--budget", "2k", "draw a fox")
	if o.code != ExitIncomplete || r.Status != StatusIncomplete || !strings.Contains(r.Error, "budget") {
		t.Fatalf("%+v", r)
	}
	if llm.Hits() != 1 || len(m.mock.Calls()) != 1 {
		t.Fatalf("hits %d, calls %d", llm.Hits(), len(m.mock.Calls()))
	}
	if len(r.Files) != 1 || !r.ToolCalls[0].OK || r.Usage.Total != 5100 {
		t.Fatalf("the generation was made and paid for, so it is delivered: %+v", r)
	}
}

func TestS8_Media_AGenerationIsNotStartedWhenTheBudgetIsAlreadySpent(t *testing.T) {
	m := newMediaEnv(t)
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, cost: 5k}")
	llm := m.text(
		testkit.Turn{Calls: []testkit.Call{{Name: "generate_image", Args: drawFox}}, Usage: &testkit.Usage{In: 60, Out: 40}},
		testkit.Turn{Text: "never", Usage: &testkit.Usage{In: 1, Out: 1}})
	r, o := m.ask("", "--approve", "bypass", "--budget", "100", "draw a fox")
	if o.code != ExitIncomplete || len(m.mock.Calls()) != 0 || llm.Hits() != 1 {
		t.Fatalf("%+v calls %d hits %d", r, len(m.mock.Calls()), llm.Hits())
	}
	if len(r.ToolCalls) != 1 || r.ToolCalls[0].OK || !strings.Contains(r.ToolCalls[0].Error, "not generated") || r.Usage.Total != 100 {
		t.Fatalf("%+v", r.ToolCalls)
	}
}

func TestS3_Media_AFileTheClientLeftOnDiskIsKeptWhereItIsAndANewOneIsNamedByItsKind(t *testing.T) {
	m := newMediaEnv(t)
	m.mock.Shape = testkit.OnDisk
	m.mock.Dir = t.TempDir()
	m.text(call("generate_image", drawFox), say("made it"))
	r, o := m.ask("", "--approve", "bypass", "draw a fox")
	if o.code != ExitOK || len(r.Files) != 1 || filepath.Dir(r.Files[0]) != m.mock.Dir {
		t.Fatalf("%+v", r)
	}
}

func TestS3_Media_TheRealClientSavesTheFilesOfTheToolsInTheMediaDirectoryOfTheRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"b64_json": base64.StdEncoding.EncodeToString(testkit.TinyPNG)}}})
	}))
	t.Cleanup(srv.Close)
	m := newMediaEnv(t)
	m.vars["OPENAI_API_KEY"] = "sk-test-openai-5d20e8"
	m.profile("pic", "{does: image, provider: openai, url: '"+srv.URL+"/v1', model: gpt-image-x, price: {unit: 0.04}}")
	m.text(call("generate_image", drawFox), say("made it"))
	r, o := m.ask("", "--approve", "bypass", "draw a fox")
	if o.code != ExitOK || len(r.Files) != 1 {
		t.Fatalf("%+v", r)
	}
	if filepath.Dir(r.Files[0]) != m.mediaDirOf(r.RunID) {
		t.Fatalf("the file is %s, not in %s", r.Files[0], m.mediaDirOf(r.RunID))
	}
	if b, _ := os.ReadFile(r.Files[0]); string(b) != string(testkit.TinyPNG) {
		t.Fatalf("%d bytes", len(b))
	}
}

func TestS3_Media_TheFilesOfOldRunsAreDeletedAfterAuditKeepDays(t *testing.T) {
	m := newMediaEnv(t)
	m.set("audit: {keep_days: 7}")
	old := filepath.Join(m.home, "media", "old-run")
	recent := filepath.Join(m.home, "media", "recent-run")
	for _, d := range []string{old, recent} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "image-1.png"), testkit.TinyPNG, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	long := time.Now().AddDate(0, 0, -10)
	if err := os.Chtimes(old, long, long); err != nil {
		t.Fatal(err)
	}
	m.text(call("generate_image", drawFox), say("made it"))
	r, o := m.ask("", "--approve", "bypass", "draw a fox")
	if o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(old); err == nil {
		t.Fatal("a run from ten days ago is still there with audit.keep_days 7")
	}
	for _, d := range []string{recent, m.mediaDirOf(r.RunID)} {
		if _, err := os.Stat(d); err != nil {
			t.Fatalf("%s was deleted", d)
		}
	}
}

func TestS3_Media_AFlagOfTheTextCallIsNotAFlagOfTheProfilesTheToolsUse(t *testing.T) {
	m := newMediaEnv(t)
	m.text(call("generate_image", drawFox), say("made it"))
	r, o := m.ask("", "--approve", "bypass", "--model", "some-text-model", "draw a fox")
	if o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	if cfgs := m.configs(); len(cfgs) == 0 || cfgs[0].Model != "flux-x" {
		t.Fatalf("--model names the model of the text profile, not of the image profile: %+v", cfgs)
	}
	if r.USD != 0.04 || r.USDSource != SourceProfile {
		t.Fatalf("the generation is priced as the image profile is, whatever model the call named: %v %s", r.USD, r.USDSource)
	}
}

func TestS3_Media_ACallThatMakesNothingLeavesNoDirectoryBehind(t *testing.T) {
	m := newMediaEnv(t)
	m.text(say("no picture today"))
	if r, o := m.ask("", "hi"); o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	if ents, err := os.ReadDir(filepath.Join(m.home, "media")); err == nil && len(ents) != 0 {
		t.Fatalf("a text call that made no image left %v", ents)
	}
}

func TestS3_Media_AClientThatAnswersWithAUrlGivesTheToolsNoFileAndTheRecordNoUrl(t *testing.T) {
	m := newMediaEnv(t)
	m.mock.Shape = testkit.Remote
	m.text(call("generate_image", drawFox), say("done"))
	r, o := m.ask("", "--approve", "bypass", "draw a fox")
	if o.code != ExitOK || len(r.Files) != 0 {
		t.Fatalf("a URL is not a file askx has: %+v", r)
	}
	if len(r.ToolCalls) != 1 || r.ToolCalls[0].Path != "" || strings.Contains(r.ToolCalls[0].Error, "://") {
		t.Fatalf("%+v", r.ToolCalls)
	}
	w := strings.Join(m.lastAudit().Warnings, "\n")
	if !strings.Contains(w, "https://media.invalid") || strings.Contains(w, "image.png") || !strings.Contains(w, "does not fetch URLs") {
		t.Fatalf("the record names the host and nothing that could be a signed link: %q", w)
	}
}

func TestS3_Media_AUSDLimitOfTheRunATextCallBelongsToHoldsTheToolsToo(t *testing.T) {
	m := newMediaEnv(t)
	llm := m.env.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn { return say("x") })
	m.profile("m", "{does: text, provider: openai, url: "+llm.URL()+", model: mock-small, price: {in: 1, out: 1}}")
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY}") // no price
	// a child of a run that has a budget of one dollar
	m.vars[envRunID], m.vars[envParentID], m.vars[envDepth] = "run-parent", "call-parent", "1"
	if err := os.MkdirAll(ledgerDir(m.home), 0o700); err != nil {
		t.Fatal(err)
	}
	usd := 1.0
	if err := openLedger(m.home, "run-parent").start(ledgerLimits{USD: &usd}); err != nil {
		t.Fatal(err)
	}
	if r, o := m.ask("", "hi"); o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	names := llm.Last().ToolNames()
	if slices.Contains(names, "generate_image") || !slices.Contains(names, "generate_video") {
		t.Fatalf("%v", names)
	}
	if w := strings.Join(m.lastAudit().Warnings, "\n"); !strings.Contains(w, "generate_image is not offered") {
		t.Fatalf("%q", w)
	}
}

func TestS9_Media_ACallAModelStartsFromItsShellIsHeldToTheSameRuleAsItsTool(t *testing.T) {
	for _, tc := range []struct {
		mode string
		code int
		want string
	}{
		{ApproveDeny, ExitDenied, "approve: deny"},
		{ApproveAsk, ExitDenied, "nobody can be asked inside a run"},
		{ApproveBypass, ExitOK, ""},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			m := newMediaEnv(t)
			m.set("approve: " + tc.mode)
			m.vars[envRunID], m.vars[envParentID], m.vars[envDepth], m.vars[envApprove] = "run-top", "call-top", "1", tc.mode
			if err := os.MkdirAll(ledgerDir(m.home), 0o700); err != nil {
				t.Fatal(err)
			}
			tokens := int64(1_000_000)
			if err := openLedger(m.home, "run-top").start(ledgerLimits{Tokens: &tokens}); err != nil {
				t.Fatal(err)
			}
			r, o := m.ask("", "a red fox", "-o", "fox.png")
			if o.code != tc.code {
				t.Fatalf("%+v", r)
			}
			if tc.code == ExitOK {
				if len(m.mock.Calls()) != 1 {
					t.Fatal("not made")
				}
				return
			}
			if r.Status != StatusDenied || r.Type != DoesImage || !strings.Contains(r.Error, "paid generation") || !strings.Contains(r.Error, tc.want) {
				t.Fatalf("%+v", r)
			}
			if len(m.mock.Calls()) != 0 || len(m.configs()) != 0 {
				t.Fatal("something was made, or a client was built")
			}
			if _, err := os.Stat(m.path("fox.png")); err == nil {
				t.Fatal("a file was written")
			}
			if rec := m.lastAudit(); rec.Exit != ExitDenied || rec.Status != StatusDenied || rec.RunID != "run-top" {
				t.Fatalf("%+v", rec)
			}
		})
	}
}
