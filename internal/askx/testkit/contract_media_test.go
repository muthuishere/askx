package testkit_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// Layer 1, media (docs/SPEC-NEXT.md section 3, "Media"). askx adds no provider
// code: it maps a profile to a ToolNexus media client, writes the file to -o and
// charges the budget. These tests pin the ToolNexus side of that, with a custom
// client that returns a fixed file.

func intp(n int) *int           { return &n }
func floatp(f float64) *float64 { return &f }

func newMedia(t *testing.T, clients ...tn.MediaClient) *tn.Media {
	t.Helper()
	m, err := tn.CreateMedia(clients...)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The typed call returns the custom client's file, whichever way the client
// hands it back: inline bytes, a path on disk, or a URL.
func TestS3_Media_TypedCallReturnsTheClientsFile(t *testing.T) {
	for _, shape := range []testkit.Shape{testkit.Inline, testkit.OnDisk, testkit.Remote} {
		t.Run(string(shape), func(t *testing.T) {
			c := testkit.NewMediaMock(t)
			c.Shape = shape
			m := newMedia(t, c)

			img, err := m.Image(bg(), tn.ImageInput{Prompt: "a red fox", AspectRatio: "16:9"})
			if err != nil {
				t.Fatal(err)
			}
			vid, err := m.Video(bg(), tn.VideoInput{Prompt: "the fox runs", Seconds: 4})
			if err != nil {
				t.Fatal(err)
			}
			if len(img.Files) != 1 || len(vid.Files) != 1 {
				t.Fatalf("files: image %d video %d", len(img.Files), len(vid.Files))
			}
			if img.Files[0].Type != "image" || img.Files[0].MimeType != "image/png" {
				t.Fatalf("image file = %+v", img.Files[0])
			}
			if vid.Files[0].Type != "file" || vid.Files[0].MimeType != "video/mp4" {
				t.Fatalf("video file = %+v", vid.Files[0])
			}
			for _, tc := range []struct {
				f    tn.MediaFile
				want []byte
			}{{img.Files[0], testkit.TinyPNG}, {vid.Files[0], testkit.TinyMP4}} {
				switch shape {
				case testkit.Inline:
					got, err := base64.StdEncoding.DecodeString(tc.f.Data)
					if err != nil || !bytes.Equal(got, tc.want) {
						t.Fatalf("inline data: %v %q", err, tc.f.Data)
					}
				case testkit.OnDisk:
					got, err := os.ReadFile(tc.f.Path)
					if err != nil || !bytes.Equal(got, tc.want) {
						t.Fatalf("file on disk: %v", err)
					}
				case testkit.Remote:
					if !strings.HasPrefix(tc.f.URL, "https://") || tc.f.Data != "" || tc.f.Path != "" {
						t.Fatalf("remote file = %+v", tc.f)
					}
				}
			}

			// The client received the canonical arguments, nothing renamed.
			calls := c.Calls()
			if len(calls) != 2 || calls[0].Verb != "image" || calls[1].Verb != "video" {
				t.Fatalf("calls = %+v", calls)
			}
			if calls[0].Args["prompt"] != "a red fox" || calls[0].Args["aspectRatio"] != "16:9" {
				t.Fatalf("image args = %v", calls[0].Args)
			}
			if calls[1].Args["prompt"] != "the fox runs" || calls[1].Args["seconds"] != 4 {
				t.Fatalf("video args = %v", calls[1].Args)
			}
		})
	}
}

// An argument that is not canonical for the verb is refused before any client is
// called, so a profile or flag cannot smuggle one through.
func TestS3_Media_UnknownArgumentIsRefused(t *testing.T) {
	c := testkit.NewMediaMock(t)
	m := newMedia(t, c)
	_, err := m.Generate(bg(), "image", map[string]any{"prompt": "x", "steps": 50}, tn.MediaCall{})
	if err == nil || !strings.Contains(err.Error(), `"steps" not supported`) {
		t.Fatalf("got %v", err)
	}
	if len(c.Calls()) != 0 {
		t.Fatal("the client was called with an argument no client accepts")
	}
	if _, err := m.Generate(bg(), "image", map[string]any{}, tn.MediaCall{}); err == nil {
		t.Fatal("a call missing its required prompt must fail")
	}
}

// Usage the provider reports is passed through as it came, and is nil when the
// provider reported none. ToolNexus never estimates it, so an absent usage must
// never be read as free.
func TestS3_Media_UsagePassesThroughAndIsNeverEstimated(t *testing.T) {
	withUsage := testkit.NewMediaMock(t)
	withUsage.Usage = &tn.MediaUsage{InputTokens: intp(120), OutputTokens: intp(900), CostUsd: floatp(0.04)}
	res, err := newMedia(t, withUsage).Image(bg(), tn.ImageInput{Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	u := res.Usage
	if u == nil || u.InputTokens == nil || *u.InputTokens != 120 || *u.OutputTokens != 900 || *u.CostUsd != 0.04 {
		t.Fatalf("usage = %+v", u)
	}

	none := testkit.NewMediaMock(t)
	res, err = newMedia(t, none).Image(bg(), tn.ImageInput{Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Usage != nil {
		t.Fatalf("a provider that reports no usage must give nil, got %+v", res.Usage)
	}
}

// A client reporting its cost in unconverted units keeps them in Raw, and only
// those fields it reported are set.
func TestS3_Media_UsageKeepsOnlyWhatWasReported(t *testing.T) {
	c := testkit.NewMediaMock(t)
	c.Usage = &tn.MediaUsage{Raw: map[string]any{"credits": 3.0}}
	res, err := newMedia(t, c).Video(bg(), tn.VideoInput{Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	u := res.Usage
	if u == nil || u.CostUsd != nil || u.InputTokens != nil || u.OutputTokens != nil || u.Raw["credits"] != 3.0 {
		t.Fatalf("usage = %+v", u)
	}
}

// "Unavailable" falls through to the next client. Any other error stops there:
// the next client is not tried.
func TestS3_Media_UnavailableFallsToTheNextClientAnErrorDoesNot(t *testing.T) {
	t.Run("unavailable falls through", func(t *testing.T) {
		first := testkit.NewMediaMock(t)
		first.ClientName = "first"
		first.Unavailable = true
		second := testkit.NewMediaMock(t)
		second.ClientName = "second"
		res, err := newMedia(t, first, second).Image(bg(), tn.ImageInput{Prompt: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if len(first.Calls()) != 1 || len(second.Calls()) != 1 || len(res.Files) != 1 {
			t.Fatalf("first %d, second %d, files %d", len(first.Calls()), len(second.Calls()), len(res.Files))
		}
		if res.Style != "second" {
			t.Fatalf("the result names who served it: %q, want second", res.Style)
		}
	})
	t.Run("an error stops", func(t *testing.T) {
		first := testkit.NewMediaMock(t)
		first.ClientName = "first"
		first.Err = errors.New("provider returned 500")
		second := testkit.NewMediaMock(t)
		second.ClientName = "second"
		_, err := newMedia(t, first, second).Image(bg(), tn.ImageInput{Prompt: "x"})
		if err == nil || !strings.Contains(err.Error(), "provider returned 500") || errors.Is(err, tn.ErrMediaUnavailable) {
			t.Fatalf("got %v", err)
		}
		if len(second.Calls()) != 0 {
			t.Fatal("a plain error must not fall through to the next client")
		}
	})
	t.Run("all unavailable is unavailable", func(t *testing.T) {
		a, b := testkit.NewMediaMock(t), testkit.NewMediaMock(t)
		a.ClientName, b.ClientName = "a", "b"
		a.Unavailable, b.Unavailable = true, true
		_, err := newMedia(t, a, b).Image(bg(), tn.ImageInput{Prompt: "x"})
		if !errors.Is(err, tn.ErrMediaUnavailable) {
			t.Fatalf("got %v", err)
		}
		if !strings.Contains(err.Error(), "a: no credits") || !strings.Contains(err.Error(), "b: no credits") {
			t.Fatalf("the error should say why each client was unavailable: %v", err)
		}
	})
	t.Run("a client without the verb is skipped", func(t *testing.T) {
		imageOnly := testkit.NewMediaMock(t)
		imageOnly.ClientName, imageOnly.Verbs = "image-only", []string{"image"}
		both := testkit.NewMediaMock(t)
		both.ClientName = "both"
		m := newMedia(t, imageOnly, both)
		if _, err := m.Video(bg(), tn.VideoInput{Prompt: "x"}); err != nil {
			t.Fatal(err)
		}
		if len(imageOnly.Calls()) != 0 || len(both.Calls()) != 1 {
			t.Fatalf("image-only %d, both %d", len(imageOnly.Calls()), len(both.Calls()))
		}
		if got := strings.Join(m.Verbs(), ","); got != "image,video" {
			t.Fatalf("verbs = %q", got)
		}
		onlyImage := newMedia(t, imageOnly)
		if onlyImage.Supports("video") {
			t.Fatal("a router with no video client must not claim video")
		}
		if _, err := onlyImage.Video(bg(), tn.VideoInput{Prompt: "x"}); err == nil {
			t.Fatal("video through an image-only router must fail")
		}
	})
}

func mediaToolkit(t *testing.T, m *tn.Media) *tn.Toolkit {
	t.Helper()
	tk, err := tn.CreateToolkit(bg(), tn.Options{Builtins: false, Media: m})
	if err != nil {
		t.Fatalf("CreateToolkit: %v", err)
	}
	t.Cleanup(func() { tk.Close() })
	return tk
}

// A text agent gets generate_image and generate_video as tools, one for each
// verb some client supports.
func TestS3_Media_ToolsAreGenerateImageAndGenerateVideo(t *testing.T) {
	both := mediaToolkit(t, newMedia(t, testkit.NewMediaMock(t)))
	got := names(both)
	if !equalStrings(got, []string{"generate_image", "generate_video"}) {
		t.Fatalf("tools = %v", got)
	}
	c := testkit.NewMediaMock(t)
	c.Verbs = []string{"image"}
	if got := names(mediaToolkit(t, newMedia(t, c))); !equalStrings(got, []string{"generate_image"}) {
		t.Fatalf("image-only tools = %v", got)
	}
}

func names(tk *tn.Toolkit) []string {
	var out []string
	for _, tool := range tk.Tools() {
		out = append(out, tool.Name)
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Through a run, the model calls generate_image and the file comes back in
// RunResult.Files, with the tool name and call id, and the provider's usage
// rides on the tool call's metadata.
func TestS3_Media_GenerateImageToolInARun(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		c := testkit.NewMediaMock(t)
		c.Shape = testkit.OnDisk
		c.Usage = &tn.MediaUsage{CostUsd: floatp(0.04)}
		tk := mediaToolkit(t, newMedia(t, c))

		llm := testkit.NewLLM(t, wire,
			testkit.Turn{Calls: []testkit.Call{{ID: "m1", Name: "generate_image", Args: map[string]any{"prompt": "a red fox"}}}},
			testkit.Turn{Text: "here is your fox"},
		)
		client := tn.CreateClient(tn.ClientOptions{
			BaseURL: llm.URL(), Style: tn.ClientStyle(wire), Model: "mock-model", APIKey: "test-key", MaxTurns: 4, RetryBaseMs: 1,
		})
		res, err := client.Run(bg(), "draw a fox", tk)
		if err != nil {
			t.Fatal(err)
		}
		if res.Text != "here is your fox" || len(res.ToolCalls) != 1 {
			t.Fatalf("text %q, tool calls %d", res.Text, len(res.ToolCalls))
		}
		call := res.ToolCalls[0]
		if call.IsError || !strings.HasPrefix(call.Output, "image ready: ") {
			t.Fatalf("tool call = %+v", call)
		}
		if call.Metadata["source"] != "media" || call.Metadata["verb"] != "image" || call.Metadata["client"] != "mock-media" {
			t.Fatalf("metadata = %v", call.Metadata)
		}
		u, ok := call.Metadata["usage"].(*tn.MediaUsage)
		if !ok || u.CostUsd == nil || *u.CostUsd != 0.04 {
			t.Fatalf("usage metadata = %#v", call.Metadata["usage"])
		}

		if len(res.Files) != 1 {
			t.Fatalf("files = %+v", res.Files)
		}
		f := res.Files[0]
		if f.Type != "image" || f.MimeType != "image/png" || f.From != "generate_image" || f.CallID != "m1" {
			t.Fatalf("file = %+v", f)
		}
		onDisk, err := os.ReadFile(f.Path)
		if err != nil || !bytes.Equal(onDisk, testkit.TinyPNG) {
			t.Fatalf("the file the client wrote must be named by Path: %v", err)
		}
		if got, _ := base64.StdEncoding.DecodeString(f.Data); !bytes.Equal(got, testkit.TinyPNG) {
			t.Fatalf("the part carries the file's bytes, got %d", len(got))
		}
		if calls := c.Calls(); len(calls) != 1 || calls[0].Args["prompt"] != "a red fox" {
			t.Fatalf("the client saw %+v", calls)
		}
		// An image part does reach the model, so the video check below is not
		// vacuous: the same inspection finds these bytes.
		raw, _ := json.Marshal(llm.Last().Body)
		if !strings.Contains(string(raw), base64.StdEncoding.EncodeToString(testkit.TinyPNG)) {
			t.Fatal("the generated image was not sent to the model")
		}
	})
}

// A video through the tool comes back as a file in RunResult.Files, but its
// bytes never reach the model: only image parts do.
func TestS3_Media_GenerateVideoToolKeepsVideoBytesFromTheModel(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		c := testkit.NewMediaMock(t)
		tk := mediaToolkit(t, newMedia(t, c))
		llm := testkit.NewLLM(t, wire,
			testkit.Turn{Calls: []testkit.Call{{ID: "v1", Name: "generate_video", Args: map[string]any{"prompt": "the fox runs", "seconds": 4}}}},
			testkit.Turn{Text: "done"},
		)
		client := tn.CreateClient(tn.ClientOptions{
			BaseURL: llm.URL(), Style: tn.ClientStyle(wire), Model: "mock-model", APIKey: "test-key", MaxTurns: 4, RetryBaseMs: 1,
		})
		res, err := client.Run(bg(), "make a clip", tk)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Files) != 1 || res.Files[0].Type != "file" || res.Files[0].MimeType != "video/mp4" || res.Files[0].From != "generate_video" {
			t.Fatalf("files = %+v", res.Files)
		}
		if !strings.HasPrefix(res.ToolCalls[0].Output, "video ready: ") {
			t.Fatalf("output = %q", res.ToolCalls[0].Output)
		}
		raw, _ := json.Marshal(llm.Last().Body)
		if strings.Contains(string(raw), base64.StdEncoding.EncodeToString(testkit.TinyMP4)) {
			t.Fatal("video bytes were sent to the model")
		}
		if calls := c.Calls(); len(calls) != 1 || calls[0].Args["seconds"] != float64(4) {
			t.Fatalf("the client saw %+v", calls)
		}
	})
}

// A media failure through the tool is a tool error the model can read, not a
// failed run, so the run can continue and report it.
func TestS3_Media_ToolFailureIsAnErrorResultNotAFailedRun(t *testing.T) {
	forEachWire(t, func(t *testing.T, wire testkit.Wire) {
		c := testkit.NewMediaMock(t)
		c.Unavailable = true
		tk := mediaToolkit(t, newMedia(t, c))
		llm := testkit.NewLLM(t, wire,
			testkit.Turn{Calls: []testkit.Call{{ID: "m1", Name: "generate_image", Args: map[string]any{"prompt": "a red fox"}}}},
			testkit.Turn{Text: "could not draw it"},
		)
		client := tn.CreateClient(tn.ClientOptions{
			BaseURL: llm.URL(), Style: tn.ClientStyle(wire), Model: "mock-model", APIKey: "test-key", MaxTurns: 4, RetryBaseMs: 1,
		})
		res, err := client.Run(bg(), "draw a fox", tk)
		if err != nil {
			t.Fatalf("a media failure must not fail the run: %v", err)
		}
		if !res.ToolCalls[0].IsError || !strings.Contains(res.ToolCalls[0].Output, "no credits") || len(res.Files) != 0 {
			t.Fatalf("tool call = %+v, files %d", res.ToolCalls[0], len(res.Files))
		}
		if res.ToolCalls[0].Metadata["usage"] != nil {
			t.Fatal("a failed call has no usage")
		}
	})
}
