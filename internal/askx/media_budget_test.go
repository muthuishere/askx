package askx

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// A generation is counted like any other call (spec sections 8 and 16.7): in tokens, in USD and
// in the ledger of the run it belongs to. What a provider reports is used as it is; what it does
// not report is the profile's cost and price; and nothing is ever counted as free without the
// record saying so.

func floatp(v float64) *float64 { return &v }
func intp(v int) *int           { return &v }

// spent is what the ledger of a run holds.
func (m *mediaEnv) spent(runID string) ledgerState {
	m.t.Helper()
	st, err := openLedger(m.home, runID).peek()
	if err != nil {
		m.t.Fatal(err)
	}
	return st
}

func TestS8_Media_TheCostOfTheProfileIsWhatAnImageIsCountedAsAndTheLedgerHoldsIt(t *testing.T) {
	m := newMediaEnv(t)
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, cost: 5k}")
	r, o := m.ask("", "x", "-o", "a.png")
	if o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	if r.Usage.In != 0 || r.Usage.Out != 5000 || r.Usage.Total != 5000 || !r.Usage.Estimated || r.Turns != 1 {
		t.Fatalf("the cost is a number the profile gave, so it is marked as an estimate: %+v", r.Usage)
	}
	if r.USD != 0 || r.USDSource != "none" {
		t.Fatalf("nothing prices it in USD: %v %s", r.USD, r.USDSource)
	}
	if st := m.spent(r.RunID); st.Tokens != 5000 {
		t.Fatalf("the ledger holds %+v", st)
	}
	if rec := m.lastAudit(); rec.Usage.Total != 5000 || !rec.Usage.Estimated || rec.Turns != 1 {
		t.Fatalf("%+v", rec)
	}
}

func TestS8_Media_ThePriceOfTheProfileIsTheUSDOfAGenerationAndAVideoIsPricedBySecond(t *testing.T) {
	m := newMediaEnv(t)
	r, o := m.ask("", "x", "-o", "a.png")
	if o.code != ExitOK || r.USD != 0.04 || r.USDSource != SourceProfile {
		t.Fatalf("%+v", r)
	}
	// a video of 4.2 seconds is counted as 5: 5 x 0.1
	m.mock.VideoBytes = mvhd(0, 1000, 4200, true)
	r, o = m.ask("", "x", "-o", "a.mp4")
	if o.code != ExitOK || r.USDSource != SourceProfile || fmt.Sprintf("%.4f", r.USD) != "0.5000" {
		t.Fatalf("%+v", r)
	}
	if st := m.spent(r.RunID); fmt.Sprintf("%.4f", st.USD) != "0.5000" {
		t.Fatalf("%+v", st)
	}
}

func TestS8_Media_WhatTheProviderReportedIsUsedAsItIsAndNotEstimated(t *testing.T) {
	m := newMediaEnv(t)
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, cost: 5k, price: {unit: 0.04}}")
	m.mock.Usage = &tn.MediaUsage{InputTokens: intp(10), OutputTokens: intp(20), CostUsd: floatp(0.07)}
	r, o := m.ask("", "x", "-o", "a.png")
	if o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	if r.Usage.In != 10 || r.Usage.Out != 20 || r.Usage.Total != 30 || r.Usage.Estimated {
		t.Fatalf("the provider's count beats the profile's cost: %+v", r.Usage)
	}
	if r.USD != 0.07 || r.USDSource != SourceReported {
		t.Fatalf("the provider's cost beats the profile's price: %v %s", r.USD, r.USDSource)
	}
}

func TestS8_Media_ACostTheProviderReportsAloneIsCountedAndTheTokensComeFromTheProfile(t *testing.T) {
	m := newMediaEnv(t)
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, cost: 2k}")
	m.mock.Usage = &tn.MediaUsage{CostUsd: floatp(0.02)}
	r, o := m.ask("", "x", "-o", "a.png")
	if o.code != ExitOK || r.USD != 0.02 || r.USDSource != SourceReported || r.Usage.Total != 2000 || !r.Usage.Estimated {
		t.Fatalf("%+v", r)
	}
}

func TestS8_Media_AGenerationWithNoCostAnywhereIsChargedAsZeroTokensAndTheRecordSaysSo(t *testing.T) {
	m := newMediaEnv(t)
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY}")
	r, o := m.ask("", "x", "-o", "a.png")
	if o.code != ExitOK || r.Usage.Total != 0 || r.Usage.Estimated || r.Turns != 1 {
		t.Fatalf("%+v", r)
	}
	rec := m.lastAudit()
	if len(rec.Warnings) == 0 || !strings.Contains(strings.Join(rec.Warnings, "\n"), "charged 0 tokens") || !strings.Contains(strings.Join(rec.Warnings, "\n"), `profile "pic"`) {
		t.Fatalf("a generation is never counted as free without saying so: %v", rec.Warnings)
	}
}

func TestS16_7_Media_TheUnitsOfAVideoAreTheSecondsAskedForElseTheLengthOfTheFileElseOne(t *testing.T) {
	inline := func(b []byte) []tn.MediaFile {
		return []tn.MediaFile{{Type: "file", MimeType: "video/mp4", Data: base64.StdEncoding.EncodeToString(b)}}
	}
	onDisk := func(b []byte) []tn.MediaFile {
		p := filepath.Join(t.TempDir(), "v.mp4")
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return []tn.MediaFile{{Type: "file", Path: p}}
	}
	const unknown = "the length of the video is not known"
	for _, tc := range []struct {
		name  string
		does  string
		args  map[string]any
		files []tn.MediaFile
		units float64
		warn  bool
	}{
		{"an image is one", DoesImage, nil, inline(testkit.TinyPNG), 1, false},
		{"seconds asked for", DoesVideo, map[string]any{"seconds": float64(6)}, inline(testkit.TinyMP4), 6, false},
		{"seconds asked for as an integer", DoesVideo, map[string]any{"seconds": 8}, nil, 8, false},
		{"seconds asked for beat the file", DoesVideo, map[string]any{"seconds": float64(3)}, inline(mvhd(0, 1000, 9000, true)), 3, false},
		{"the file, rounded up", DoesVideo, nil, inline(mvhd(0, 1000, 4200, true)), 5, false},
		{"the file on disk", DoesVideo, nil, onDisk(mvhd(0, 600, 3600, false)), 6, false},
		{"a file with a version 1 header", DoesVideo, nil, inline(mvhd(1, 90000, 450000, true)), 5, false},
		{"zero seconds asked for is none asked for", DoesVideo, map[string]any{"seconds": float64(0)}, inline(mvhd(0, 1000, 2000, true)), 2, false},
		{"a file with no readable length", DoesVideo, nil, inline(testkit.TinyMP4), 1, true},
		{"no file", DoesVideo, nil, nil, 1, true},
		{"a url", DoesVideo, nil, []tn.MediaFile{{Type: "file", URL: "https://media.invalid/v.mp4"}}, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			units, warn := mediaUnits(tc.does, tc.args, tc.files)
			if units != tc.units || (warn != "") != tc.warn || tc.warn && !strings.Contains(warn, unknown) {
				t.Fatalf("units %v, warning %q; want %v, warning %v", units, warn, tc.units, tc.warn)
			}
		})
	}
}

func TestS16_7_Media_TheLengthOfAnMP4IsReadFromItsMovieHeaderAndNothingElseIsTrusted(t *testing.T) {
	read := func(b []byte) (float64, bool) { return mp4Seconds(strings.NewReader(string(b)), int64(len(b))) }
	if s, ok := read(mvhd(0, 1000, 2500, true)); !ok || s != 2.5 {
		t.Fatalf("%v %v", s, ok)
	}
	if s, ok := read(mvhd(0, 1000, 2500, false)); !ok || s != 2.5 {
		t.Fatalf("a header after the data is found: %v %v", s, ok)
	}
	if s, ok := read(mvhd(1, 1000, 7_000_000_000, true)); !ok || s != 7_000_000 {
		t.Fatalf("a version 1 header holds a 64 bit duration: %v %v", s, ok)
	}
	good := mvhd(0, 1000, 2500, true)
	for name, b := range map[string][]byte{
		"empty":                      nil,
		"text":                       []byte("this is not a video, only some text that is long enough"),
		"a box longer than the file": good[:len(good)-30],
		"a box of size 4":            append([]byte("\x00\x00\x00\x04moov"), make([]byte, 40)...),
		"a timescale of zero":        mvhd(0, 0, 100, true),
		"no movie header":            append([]byte("\x00\x00\x00\x10ftypmp42\x00\x00\x00\x00"), []byte("\x00\x00\x00\x10moov0000\x00\x00\x00\x00")...),
	} {
		if s, ok := read(b); ok {
			t.Errorf("%s: a length of %v was read", name, s)
		}
	}
}

func TestS3_Media_AVideoLongerThanTheCallNamedIsCountedFromItsHeaderAndTheCostIsPerSecond(t *testing.T) {
	m := newMediaEnv(t)
	m.profile("clip", "{does: video, provider: fal, model: kling-x, key_env: FAL_API_KEY, cost: 2k}")
	m.mock.VideoBytes = mvhd(0, 1000, 4200, true)
	r, o := m.ask("", "x", "-o", "a.mp4")
	if o.code != ExitOK || r.Usage.Total != 10_000 || !r.Usage.Estimated {
		t.Fatalf("5 seconds at 2k: %+v", r)
	}
	// a file with no readable length is counted as one second, and the record says so
	m.mock.VideoBytes = nil
	r, o = m.ask("", "x", "-o", "b.mp4")
	if o.code != ExitOK || r.Usage.Total != 2_000 {
		t.Fatalf("%+v", r)
	}
	if w := strings.Join(m.lastAudit().Warnings, "\n"); !strings.Contains(w, "the length of the video is not known") || !strings.Contains(w, "charged as 1 second") {
		t.Fatalf("%q", w)
	}
}

func TestS8_Media_ABudgetTooSmallStillDeliversTheFileTheGenerationMadeAndStopsTheRun(t *testing.T) {
	m := newMediaEnv(t)
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, cost: 5k}")
	r, o := m.ask("", "--budget", "1k", "x", "-o", "a.png")
	if o.code != ExitIncomplete || r.Status != StatusIncomplete || !strings.Contains(r.Error, "budget") {
		t.Fatalf("%+v", r)
	}
	if got := m.readFile("a.png"); got != string(testkit.TinyPNG) {
		t.Fatal("the generation was made and paid for: the file is kept")
	}
	if len(r.Files) != 1 || r.Files[0] != "a.png" || r.Usage.Total != 5000 || r.Turns != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestS8_Media_AGenerationInARunTreeCountsTowardItsBudgetAndNoneIsMadeOnceItIsSpent(t *testing.T) {
	m := newMediaEnv(t)
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, cost: 100}")
	m.set("approve: bypass") // a call inside a run makes an image only where the run allows it
	// a child of a run that has a budget of 150 tokens
	m.vars[envRunID], m.vars[envParentID], m.vars[envDepth] = "run-parent", "call-parent", "1"
	if err := os.MkdirAll(ledgerDir(m.home), 0o700); err != nil {
		t.Fatal(err)
	}
	tokens := int64(150)
	if err := openLedger(m.home, "run-parent").start(ledgerLimits{Tokens: &tokens}); err != nil {
		t.Fatal(err)
	}

	if r, o := m.ask("", "x", "-o", "one.png"); o.code != ExitOK {
		t.Fatalf("the first fits: %+v", r)
	}
	// the second is made, because there was room when it was started; it ends over the limit
	r, o := m.ask("", "x", "-o", "two.png")
	if o.code != ExitIncomplete || len(r.Files) != 1 {
		t.Fatalf("%+v", r)
	}
	if got := m.readFile("two.png"); got != string(testkit.TinyPNG) {
		t.Fatal("a generation that was paid for is delivered")
	}
	// the third has no room: nothing is asked of the provider
	r, o = m.ask("", "x", "-o", "three.png")
	if o.code != ExitIncomplete || !strings.Contains(r.Error, "budget") || len(r.Files) != 0 {
		t.Fatalf("%+v", r)
	}
	if n := len(m.mock.Calls()); n != 2 {
		t.Fatalf("the provider was asked %d times", n)
	}
	if _, err := os.Stat(m.path("three.png")); err == nil {
		t.Fatal("a file was written without a generation")
	}
	if st := m.spent("run-parent"); st.Tokens != 200 {
		t.Fatalf("what the children spent is in the ledger of the run they belong to: %+v", st)
	}
	if rec := m.lastAudit(); rec.RunID != "run-parent" || rec.ParentID != "call-parent" || rec.Depth != 1 || rec.Type != DoesImage {
		t.Fatalf("%+v", rec)
	}
}

func TestS8_Media_AUSDBudgetNeedsAPriceAndNothingElseStandsInForOne(t *testing.T) {
	m := newMediaEnv(t)
	m.set("default_price: {in: 1, out: 2}") // prices text; an image is priced per image
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, cost: 5k}")
	r, o := m.ask("", "--budget", "$1", "x", "-o", "a.png")
	if o.code != ExitConfig || !strings.Contains(r.Error, `profile "pic" has no price`) {
		t.Fatalf("%+v", r)
	}
	if len(m.mock.Calls()) != 0 {
		t.Fatal("an unpriced generation is refused before it is paid for")
	}
	// with a price it is held to the limit
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, price: {unit: 0.04}}")
	if r, o := m.ask("", "--budget", "$0.05", "x", "-o", "a.png"); o.code != ExitOK || r.USD != 0.04 {
		t.Fatalf("%+v", r)
	}
	r, o = m.ask("", "--budget", "$0.03", "x", "-o", "b.png")
	if o.code != ExitIncomplete || !strings.Contains(r.Error, "budget") || len(r.Files) != 1 {
		t.Fatalf("a generation that costs more than the limit is delivered, and stops the run: %+v", r)
	}
}

func TestS3_Media_TheAuditRecordOfAGenerationNamesTheFileAndNotThePromptUnlessContentIsOn(t *testing.T) {
	m := newMediaEnv(t)
	if r, o := m.ask("", "a secret plan of a fox", "-o", "fox.png"); o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	rec := m.lastAudit()
	if rec.Type != DoesImage || rec.Profile != "pic" || rec.Provider != "fal" || rec.Model != "flux-x" || rec.Status != StatusOK || rec.Exit != ExitOK {
		t.Fatalf("%+v", rec)
	}
	if len(rec.Files) != 1 || rec.Files[0] != "fox.png" || rec.Turns != 1 || rec.USD != 0.04 {
		t.Fatalf("%+v", rec)
	}
	if rec.Prompt != "" || rec.Answer != "" {
		t.Fatalf("the prompt is in the record: %+v", rec)
	}
	m.set("audit: {content: true}")
	if r, o := m.ask("", "a loud plan of a fox", "-o", "fox2.png"); o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	if rec := m.lastAudit(); rec.Prompt != "a loud plan of a fox" {
		t.Fatalf("with audit.content the prompt is kept: %+v", rec)
	}
}
