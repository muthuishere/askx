package askx

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// A generation that fails, a reply that is not what was asked for, and the agents that make
// images and videos (spec sections 3, 5 and 16.0).

// fakeMedia is a media client that answers as the test says.
type fakeMedia struct {
	tn.UnsupportedMedia
	image func() (tn.MediaResult, error)
}

func (f *fakeMedia) Name() string           { return "fal" }
func (f *fakeMedia) Supports(v string) bool { return v == "image" }
func (f *fakeMedia) Image(context.Context, map[string]any, tn.MediaCall) (tn.MediaResult, error) {
	return f.image()
}

func TestS3_Media_AFailedGenerationIsExitOneAndNothingIsCountedOrWritten(t *testing.T) {
	m := newMediaEnv(t)
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, cost: 5k, price: {unit: 0.04}}")
	m.mock.Err = errors.New("the model refused this prompt")
	r, o := m.ask("", "x", "-o", "a.png")
	if o.code != ExitError || r.Status != StatusError || !strings.Contains(r.Error, "the model refused this prompt") {
		t.Fatalf("%+v", r)
	}
	if r.Turns != 0 || r.Usage.Total != 0 || r.USD != 0 || len(r.Files) != 0 {
		t.Fatalf("a generation that failed is not counted: %+v", r)
	}
	if _, err := os.Stat(m.path("a.png")); err == nil {
		t.Fatal("a file was written")
	}
	if st := m.spent(r.RunID); st.Tokens != 0 || st.USD != 0 {
		t.Fatalf("%+v", st)
	}
	if rec := m.lastAudit(); rec.Exit != ExitError || rec.Status != StatusError || rec.Type != DoesImage {
		t.Fatalf("%+v", rec)
	}
}

func TestS3_Media_AProviderThatIsUnavailableOrTimesOutSaysSoInTheError(t *testing.T) {
	m := newMediaEnv(t)
	m.mock.Unavailable = true
	r, o := m.ask("", "x", "-o", "a.png")
	if o.code != ExitError || !strings.Contains(r.Error, "unavailable") || !strings.Contains(r.Error, "no credits") {
		t.Fatalf("%+v", r)
	}
	m.mock.Unavailable = false
	m.mock.Err = &tn.MediaError{Message: "gave up after 90s", Status: "timeout"}
	r, o = m.ask("", "x", "-o", "a.png")
	if o.code != ExitError || !strings.Contains(r.Error, "timeout") || !strings.Contains(r.Error, "gave up after 90s") {
		t.Fatalf("%+v", r)
	}
}

func TestS3_Media_AFailedGenerationFallsToTheNextProfileAndTheRecordKeepsTheFirst(t *testing.T) {
	m := newMediaEnv(t)
	other := m.backing("openrouter")
	m.vars["OPENROUTER_API_KEY"] = "or-test-key"
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, price: {unit: 0.04}, fallback: [pic-b]}")
	m.profile("pic-b", "{does: image, provider: openrouter, model: or-image, price: {unit: 0.02}}")
	m.mock.Err = errors.New("fal is down")
	r, o := m.ask("", "x", "-o", "a.png")
	if o.code != ExitOK || r.Profile != "pic-b" || r.Model != "or-image" || r.Turns != 1 {
		t.Fatalf("%+v", r)
	}
	if len(m.mock.Calls()) != 1 || len(other.Calls()) != 1 {
		t.Fatalf("fal %d, openrouter %d", len(m.mock.Calls()), len(other.Calls()))
	}
	if r.USD != 0.02 || r.USDSource != SourceProfile {
		t.Fatalf("only the generation that was made is counted: %v %s", r.USD, r.USDSource)
	}
	rec := m.lastAudit()
	if len(rec.FallbackAttempts) != 1 || rec.FallbackAttempts[0].Profile != "pic" || !strings.Contains(rec.FallbackAttempts[0].Error, "fal is down") {
		t.Fatalf("%+v", rec.FallbackAttempts)
	}
	if got := m.readFile("a.png"); got != string(testkit.TinyPNG) {
		t.Fatalf("%d bytes", len(got))
	}
}

func TestS3_Media_AMisconfiguredFirstProfileIsNotFallenBackFrom(t *testing.T) {
	m := newMediaEnv(t)
	other := m.backing("openrouter")
	m.vars["OPENROUTER_API_KEY"] = "or-test-key"
	delete(m.vars, "FAL_API_KEY")
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, fallback: [pic-b]}")
	m.profile("pic-b", "{does: image, provider: openrouter, model: or-image}")
	r, o := m.ask("", "x", "-o", "a.png")
	if o.code != ExitConfig || !strings.Contains(r.Error, "FAL_API_KEY") || len(other.Calls()) != 0 {
		t.Fatalf("a missing key is the person's to fix, not a reason to spend on another provider: %+v", r)
	}
}

func TestS3_Media_AReplyThatIsNotWhatWasAskedForIsWrittenWithAWarningOrFailsTheCall(t *testing.T) {
	png := base64.StdEncoding.EncodeToString(testkit.TinyPNG)
	for _, tc := range []struct {
		name  string
		reply tn.MediaResult
		err   error
		code  int
		file  bool
		want  string // in the error, or in the warnings when the call goes through
	}{
		{"bytes that are not base64", tn.MediaResult{Files: []tn.MediaFile{{Type: "image", Data: "***not base64***"}}}, nil, ExitError, false, "not valid base64"},
		{"no file at all", tn.MediaResult{Status: "completed"}, nil, ExitError, false, "no file"},
		{"a file of another type", tn.MediaResult{Files: []tn.MediaFile{{Type: "audio", MimeType: "audio/mpeg", Data: png}}}, nil, ExitOK, true, "the provider returned audio/mpeg for a.png"},
		{"more than one file", tn.MediaResult{Files: []tn.MediaFile{{Type: "image", MimeType: "image/png", Data: png}, {Type: "image", MimeType: "image/png", Data: png}}}, nil, ExitOK, true, "returned 2 files; the first was written"},
		{"a file with no type", tn.MediaResult{Files: []tn.MediaFile{{Type: "image", Data: png}}}, nil, ExitOK, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newMediaEnv(t)
			m.serve("fal", &fakeMedia{image: func() (tn.MediaResult, error) { return tc.reply, tc.err }})
			r, o := m.ask("", "x", "-o", "a.png")
			if o.code != tc.code {
				t.Fatalf("%+v", r)
			}
			if _, err := os.Stat(m.path("a.png")); (err == nil) != tc.file {
				t.Fatalf("file written = %v, want %v", err == nil, tc.file)
			}
			got := r.Error
			if tc.code == ExitOK {
				got = strings.Join(m.lastAudit().Warnings, "\n")
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("%q does not say %q", got, tc.want)
			}
			if r.Turns != 1 && tc.name != "bytes that are not base64" {
				// a generation that came back is counted, even when what came back cannot be written
				t.Fatalf("turns = %d", r.Turns)
			}
		})
	}
}

// --- agents --------------------------------------------------------------------------------

func TestS16_0_Agent_AnImageAgentIsCalledByNameAndItsBodyGoesInFrontOfThePrompt(t *testing.T) {
	m := newMediaEnv(t)
	m.globalAgent("logo", agentFile("does: image\ndescription: Logos in flat colours", "Flat vector logo, two colours, white background."))
	r, o := m.ask("", "@logo", "a coffee shop", "-o", "logo.png")
	if o.code != ExitOK || r.Agent != "logo" || r.Type != DoesImage || r.Profile != "pic" {
		t.Fatalf("%+v", r)
	}
	if got, _ := m.mock.Calls()[0].Args["prompt"].(string); got != "Flat vector logo, two colours, white background.\n\na coffee shop" {
		t.Fatalf("an image model has no system prompt, so the body of the agent goes in front of the prompt: %q", got)
	}
	if rec := m.lastAudit(); rec.Agent != "logo" || rec.Type != DoesImage {
		t.Fatalf("%+v", rec)
	}

	// a video agent, with a profile of its own, and the prompt from stdin
	m.profile("slow", "{does: video, provider: fal, model: kling-slow, key_env: FAL_API_KEY, price: {unit: 0.2}}")
	m.globalAgent("trailer", agentFile("does: video\ndescription: Short trailers\nprofile: slow", "Cinematic, slow camera."))
	r, o = m.ask("a knight rides", "@trailer", "-o", "t.mp4")
	if o.code != ExitOK || r.Agent != "trailer" || r.Type != DoesVideo || r.Profile != "slow" || r.Model != "kling-slow" {
		t.Fatalf("%+v", r)
	}
	calls := m.mock.Calls()
	if got, _ := calls[len(calls)-1].Args["prompt"].(string); got != "Cinematic, slow camera.\n\na knight rides" {
		t.Fatalf("%q", got)
	}
}

func TestS16_0_Agent_AnImageAgentHoldsOToItsType(t *testing.T) {
	m := newMediaEnv(t)
	m.globalAgent("logo", agentFile("does: image\ndescription: Logos", "Flat."))
	r, o := m.ask("", "@logo", "a shop")
	if o.code != ExitUsage || !strings.Contains(r.Error, "an image call writes a file") {
		t.Fatalf("%+v", r)
	}
	r, o = m.ask("", "@logo", "a shop", "-o", "logo.mp4")
	if o.code != ExitUsage || !strings.Contains(r.Error, "does not look like an image") {
		t.Fatalf("the agent decides the type, not the file name: %+v", r)
	}
	r, o = m.ask("", "@logo", "a shop", "-o", "logo.txt")
	if o.code != ExitUsage {
		t.Fatalf("%+v", r)
	}
	if len(m.mock.Calls()) != 0 {
		t.Fatal("nothing was generated")
	}
}

func TestS16_0_Agent_AnImageAgentRefusesWhatIsOnlyForTextCalls(t *testing.T) {
	m := newMediaEnv(t)
	m.globalAgent("logo", agentFile("does: image\ndescription: Logos", "Flat."))
	m.profile("t", "{does: text, provider: openai, url: http://127.0.0.1:9, model: m}")
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--system", "be brief"}, ExitUsage, "--system replaces the system prompt"},
		{[]string{"--session", "s"}, ExitUsage, "--session is for text calls"},
		{[]string{"--schema", `{"type":"object"}`}, ExitUsage, "--schema is for text calls"},
		{[]string{"-p", "t"}, ExitConfig, `profile "t" does text; this call makes an image`},
		{[]string{"-p", "clip"}, ExitConfig, `profile "clip" does video; this call makes an image`},
	} {
		r, o := m.ask("", append([]string{"@logo", "a shop", "-o", "logo.png"}, tc.args...)...)
		if o.code != tc.code || !strings.Contains(r.Error, tc.want) {
			t.Fatalf("%v: %+v", tc.args, r)
		}
	}
	if len(m.mock.Calls()) != 0 {
		t.Fatal("nothing was generated")
	}
}

func TestS16_0_Agent_AnImageAgentThatNamesAProfileOfAnotherTypeIsRefused(t *testing.T) {
	m := newMediaEnv(t)
	m.globalAgent("logo", agentFile("does: image\ndescription: Logos\nprofile: clip", "Flat."))
	r, o := m.ask("", "@logo", "a shop", "-o", "logo.png")
	if o.code != ExitConfig || !strings.Contains(r.Error, "does video, the agent does image") {
		t.Fatalf("%+v", r)
	}
}

func TestS16_0_Agent_AnImageAgentIsListedWithTheProfileItWouldUse(t *testing.T) {
	m := newMediaEnv(t)
	m.globalAgent("logo", agentFile("does: image\ndescription: Logos", "Flat."))
	list, o := m.cmd("agent", "list")
	if o.code != ExitOK {
		t.Fatalf("%+v", o)
	}
	row := rowFor(agentRows(t, list), "logo", "global")
	if row == nil || row["does"] != "image" || row["profile"] != "pic" {
		t.Fatalf("%v", row)
	}
}
