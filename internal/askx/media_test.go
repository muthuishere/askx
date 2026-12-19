package askx

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// The Media group (spec sections 3, 6, 8, 9, 16.3 and 16.8): an image or a video is made by a
// profile that does image or video, through ToolNexus media. The tests put a mock media client
// behind the provider fal, so that the profile is read, checked and resolved as written; one test
// runs the real OpenAI client against a local server to see what goes over the wire.

const mediaKey = "fal-test-key-7c41d9"

// mediaEnv is an env with an image profile "pic" and a video profile "clip" of provider fal, and
// a mock media client behind that provider. cfgs is what ToolNexus was given for each client.
type mediaEnv struct {
	*env
	mock *testkit.MediaMock

	mu   sync.Mutex
	cfgs []tn.MediaConfig
}

func newMediaEnv(t *testing.T) *mediaEnv {
	t.Helper()
	e := newEnv(t)
	m := &mediaEnv{env: e}
	m.mock = m.backing("fal")
	e.vars["FAL_API_KEY"] = mediaKey
	e.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, price: {unit: 0.04}}")
	e.profile("clip", "{does: video, provider: fal, model: kling-x, key_env: FAL_API_KEY, price: {unit: 0.1}}")
	e.useDefault("image", "pic")
	e.useDefault("video", "clip")
	return m
}

// backing puts a mock media client behind a provider, for the length of the test.
func (m *mediaEnv) backing(provider string) *testkit.MediaMock {
	mock := testkit.NewMediaMock(m.t)
	mock.ClientName = provider
	m.serve(provider, mock)
	return mock
}

// serve puts any media client behind a provider, for the length of the test.
func (m *mediaEnv) serve(provider string, c tn.MediaClient) {
	old := mediaFactories[provider]
	mediaFactories[provider] = func(cfg tn.MediaConfig) (tn.MediaClient, error) {
		m.mu.Lock()
		m.cfgs = append(m.cfgs, cfg)
		m.mu.Unlock()
		return c, nil
	}
	m.t.Cleanup(func() { mediaFactories[provider] = old })
}

// configs is a copy of what the clients were built with.
func (m *mediaEnv) configs() []tn.MediaConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]tn.MediaConfig(nil), m.cfgs...)
}

// mvhd makes the bytes of a minimal MP4: a ftyp box and a moov box that holds a movie header of
// version 0 or 1 with the given timescale and duration, and an mdat box.
func mvhd(version byte, timescale uint32, duration uint64, moovFirst bool) []byte {
	box := func(typ string, body []byte) []byte {
		b := make([]byte, 8, 8+len(body))
		binary.BigEndian.PutUint32(b, uint32(8+len(body)))
		copy(b[4:], typ)
		return append(b, body...)
	}
	var h []byte
	if version == 1 {
		h = make([]byte, 4+8+8+4+8)
		h[0] = 1
		binary.BigEndian.PutUint32(h[20:], timescale)
		binary.BigEndian.PutUint64(h[24:], duration)
	} else {
		h = make([]byte, 4+4+4+4+4)
		binary.BigEndian.PutUint32(h[12:], timescale)
		binary.BigEndian.PutUint32(h[16:], uint32(duration))
	}
	h = append(h, make([]byte, 80)...) // the rest of the header: rate, volume, matrix, next track
	moov := box("moov", box("mvhd", h))
	ftyp := box("ftyp", []byte("mp42\x00\x00\x00\x00mp42isom"))
	mdat := box("mdat", []byte("not a real picture"))
	if moovFirst {
		return bytes.Join([][]byte{ftyp, moov, mdat}, nil)
	}
	return bytes.Join([][]byte{ftyp, mdat, moov}, nil)
}

func TestS3_Media_AnImageCallWritesItsFileToO(t *testing.T) {
	m := newMediaEnv(t)
	r, o := m.ask("", "a red fox", "-o", "fox.png")
	if o.code != ExitOK || r.Status != StatusOK || r.Type != DoesImage {
		t.Fatalf("%+v %+v", r, o)
	}
	if r.Answer != "" || r.Profile != "pic" || r.Model != "flux-x" || r.Turns != 1 {
		t.Fatalf("a generation has no answer and counts as one turn: %+v", r)
	}
	if got := m.readFile("fox.png"); got != string(testkit.TinyPNG) {
		t.Fatalf("the file is what the provider made: %d bytes", len(got))
	}
	if len(r.Files) != 1 || r.Files[0] != "fox.png" {
		t.Fatalf("files = %v", r.Files)
	}
	calls := m.mock.Calls()
	if len(calls) != 1 || calls[0].Verb != "image" || calls[0].Args["prompt"] != "a red fox" {
		t.Fatalf("the provider was asked for %+v", calls)
	}
	if len(r.ToolCalls) != 0 {
		t.Fatalf("an image call has no tools: %+v", r.ToolCalls)
	}
}

func TestS3_Media_ThePlainFormPrintsNothingAndTheFileIsTheResult(t *testing.T) {
	m := newMediaEnv(t)
	o := m.run("", "a red fox", "-o", "fox.png")
	if o.code != ExitOK || o.stdout != "" || o.stderr != "" {
		t.Fatalf("%+v", o)
	}
	if _, err := os.Stat(m.path("fox.png")); err != nil {
		t.Fatal(err)
	}
}

func TestS3_Media_AVideoCallIsPickedByTheExtensionOfO(t *testing.T) {
	m := newMediaEnv(t)
	r, o := m.ask("", "a fox runs", "-o", "run.mp4")
	if o.code != ExitOK || r.Type != DoesVideo || r.Profile != "clip" || r.Model != "kling-x" {
		t.Fatalf("%+v %+v", r, o)
	}
	if got := m.readFile("run.mp4"); got != string(testkit.TinyMP4) {
		t.Fatalf("%d bytes", len(got))
	}
	calls := m.mock.Calls()
	if len(calls) != 1 || calls[0].Verb != "video" {
		t.Fatalf("%+v", calls)
	}
}

func TestS3_Media_TheExtensionOfOPicksTheTypeWhateverTheCase(t *testing.T) {
	for _, tc := range []struct{ out, does string }{
		{"a.png", DoesImage}, {"a.jpg", DoesImage}, {"a.jpeg", DoesImage}, {"a.webp", DoesImage}, {"a.gif", DoesImage},
		{"A.PNG", DoesImage}, {"a.mp4", DoesVideo}, {"a.mov", DoesVideo}, {"a.webm", DoesVideo}, {"A.MP4", DoesVideo},
	} {
		t.Run(tc.out, func(t *testing.T) {
			m := newMediaEnv(t)
			r, o := m.ask("", "x", "-o", tc.out)
			if o.code != ExitOK || r.Type != tc.does {
				t.Fatalf("%+v %+v", r, o)
			}
		})
	}
}

func TestS3_Media_AProfileNamedWithPDecidesTheTypeAndOMustAgreeWithIt(t *testing.T) {
	m := newMediaEnv(t)
	if r, o := m.ask("", "-p", "clip", "x", "-o", "a.mp4"); o.code != ExitOK || r.Profile != "clip" || r.Type != DoesVideo {
		t.Fatalf("%+v %+v", r, o)
	}
	// the profile is an image profile and the file is not an image: neither is guessed at
	r, o := m.ask("", "-p", "pic", "x", "-o", "a.txt")
	if o.code != ExitUsage || !strings.Contains(r.Error, "does not look like an image") || !strings.Contains(r.Error, ".png") {
		t.Fatalf("%+v", r)
	}
	r, o = m.ask("", "-p", "pic", "x", "-o", "a.mp4")
	if o.code != ExitUsage || !strings.Contains(r.Error, "does not look like an image") {
		t.Fatalf("a video file is not what an image profile makes: %+v", r)
	}
	if n := len(m.mock.Calls()); n != 1 {
		t.Fatalf("nothing was generated by the refused calls: %d calls", n)
	}
}

func TestS3_Media_AnImageCallNeedsOAndSaysSo(t *testing.T) {
	m := newMediaEnv(t)
	r, o := m.ask("", "-p", "pic", "a red fox")
	if o.code != ExitUsage || !strings.Contains(r.Error, "-o PATH") || !strings.Contains(r.Error, ".png") {
		t.Fatalf("%+v", r)
	}
	r, o = m.ask("", "-p", "clip", "a red fox")
	if o.code != ExitUsage || !strings.Contains(r.Error, "a video call writes a file") || !strings.Contains(r.Error, ".mp4") {
		t.Fatalf("%+v", r)
	}
	if len(m.mock.Calls()) != 0 {
		t.Fatal("nothing is generated when there is nowhere to write it")
	}
}

func TestS3_Media_ATextCallDoesNotTakeAnImageFileForO(t *testing.T) {
	m := newMediaEnv(t)
	llm := m.mock2()
	r, o := m.ask("", "-p", "t", "describe it", "-o", "fox.png")
	if o.code != ExitUsage || !strings.Contains(r.Error, "is an image file") || !strings.Contains(r.Error, "-p") {
		t.Fatalf("%+v", r)
	}
	if llm.Hits() != 0 {
		t.Fatal("the model was called")
	}
	// a decision answers in text
	d := m.run("", "decide", "is it fine?", "-o", "fox.png")
	if d.code != ExitUsage || !strings.Contains(d.stderr, "a decision answers in text") {
		t.Fatalf("a decision does not write an image: %+v", d)
	}
}

// mock2 adds a text profile "t" that answers with text.
func (m *mediaEnv) mock2() *testkit.LLM {
	m.t.Helper()
	llm := testkit.NewLLM(m.t, testkit.OpenAI, say("a fox"))
	m.profile("t", fmt.Sprintf("{does: text, provider: openai, url: %s, model: mock-small}", llm.URL()))
	return llm
}

func TestS3_Media_ThereIsNoDefaultImageProfileUntilOneIsSet(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	r, o := e.ask("", "a fox", "-o", "fox.png")
	if o.code != ExitConfig || !strings.Contains(r.Error, "defaults.image") {
		t.Fatalf("%+v", r)
	}
	r, o = e.ask("", "a fox", "-o", "fox.mp4")
	if o.code != ExitConfig || !strings.Contains(r.Error, "defaults.video") {
		t.Fatalf("%+v", r)
	}
}

func TestS3_Media_AnOThatDisagreesWithTheProfileIsRefusedBeforeAnythingIsGenerated(t *testing.T) {
	m := newMediaEnv(t)
	// -o says image, the profile named says video: the profile decides, so -o is what is wrong
	r, o := m.ask("", "-p", "clip", "x", "-o", "a.png")
	if o.code != ExitUsage || !strings.Contains(r.Error, "does not look like a video") {
		t.Fatalf("%+v", r)
	}
	// a fallback that makes another type is not a fallback: the file says so when it is read
	m.profile("pic2", "{does: image, provider: fal, model: flux-y, key_env: FAL_API_KEY, fallback: [clip], price: {unit: 0.04}}")
	r, o = m.ask("", "-p", "pic2", "x", "-o", "a.png")
	if o.code != ExitConfig || !strings.Contains(r.Error, `"clip" does video, but this profile does image`) {
		t.Fatalf("%+v", r)
	}
	if len(m.mock.Calls()) != 0 {
		t.Fatal("nothing was generated")
	}
}

func TestS3_Media_TheFileTheProviderMakesCanComeInAnyOfTheShapesAClientHasButAUrl(t *testing.T) {
	for _, shape := range []testkit.Shape{testkit.Inline, testkit.OnDisk} {
		t.Run(string(shape), func(t *testing.T) {
			m := newMediaEnv(t)
			m.mock.Shape = shape
			m.mock.Dir = t.TempDir()
			r, o := m.ask("", "x", "-o", "out/fox.png") // a directory that is not there yet
			if o.code != ExitOK {
				t.Fatalf("%+v", r)
			}
			if got := m.readFile("out/fox.png"); got != string(testkit.TinyPNG) {
				t.Fatalf("%d bytes", len(got))
			}
			if len(r.Files) != 1 || r.Files[0] != filepath.Join("out", "fox.png") {
				t.Fatalf("files = %v", r.Files)
			}
		})
	}
	m := newMediaEnv(t)
	m.mock.Shape = testkit.Remote
	r, o := m.ask("", "x", "-o", "fox.png")
	if o.code != ExitError || !strings.Contains(r.Error, "does not fetch URLs") {
		t.Fatalf("a URL is not fetched: %+v", r)
	}
	if _, err := os.Stat(m.path("fox.png")); err == nil {
		t.Fatal("nothing is written for a URL")
	}
	// the generation was made and paid for, so it is counted even though there is no file
	if r.Turns != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestS3_Media_AFileAlreadyAtOIsReplacedAndNeverLeftHalfWritten(t *testing.T) {
	m := newMediaEnv(t)
	m.writeFile("fox.png", "the old picture")
	if r, o := m.ask("", "x", "-o", "fox.png"); o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	if got := m.readFile("fox.png"); got != string(testkit.TinyPNG) {
		t.Fatalf("the file was not replaced: %q", got)
	}
	ents, _ := os.ReadDir(m.work)
	for _, e := range ents {
		if e.Name() != "fox.png" {
			t.Fatalf("a temporary file is left behind: %s", e.Name())
		}
	}
	// a failed generation leaves the file that was there
	m.writeFile("keep.png", "keep me")
	m.mock.Err = fmt.Errorf("the provider is down")
	if r, o := m.ask("", "x", "-o", "keep.png"); o.code != ExitError {
		t.Fatalf("%+v", r)
	}
	if got := m.readFile("keep.png"); got != "keep me" {
		t.Fatalf("a call that failed overwrote the file: %q", got)
	}
}

func TestS3_Media_ThePromptIsTheWordsTheFilesAndTheInputWithNoFrameRoundThem(t *testing.T) {
	m := newMediaEnv(t)
	m.writeFile("style.txt", "in watercolour\n")
	m.writeFile("more.md", "on a hill")
	r, o := m.ask("a red fox\n", "a fox", "-f", "style.txt", "-f", "more.md", "-o", "fox.png")
	if o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	got, _ := m.mock.Calls()[0].Args["prompt"].(string)
	if want := "a fox\n\nin watercolour\n\non a hill\n\na red fox"; got != want {
		t.Fatalf("the prompt sent to the provider was %q, want %q", got, want)
	}
	for _, leak := range []string{"style.txt", "more.md", "<file", m.work} {
		if strings.Contains(got, leak) {
			t.Fatalf("the prompt names a local file, %q: %q", leak, got)
		}
	}
	// piped input alone is a prompt
	m2 := newMediaEnv(t)
	if r, o := m2.ask("a blue cat", "-o", "cat.png"); o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	if got, _ := m2.mock.Calls()[0].Args["prompt"].(string); got != "a blue cat" {
		t.Fatalf("%q", got)
	}
	// and so is "-f -"
	m3 := newMediaEnv(t)
	if r, o := m3.ask("a green bird", "-f", "-", "-o", "bird.png"); o.code != ExitOK {
		t.Fatalf("%+v", r)
	} else if got, _ := m3.mock.Calls()[0].Args["prompt"].(string); got != "a green bird" {
		t.Fatalf("%q", got)
	}
}

func TestS3_Media_AnImageCallReadsTextAndRefusesAnImageOrAPDF(t *testing.T) {
	m := newMediaEnv(t)
	m.writeFile("ref.png", string(testkit.TinyPNG))
	m.writeFile("doc.pdf", "%PDF-1.4\n%mock\n")
	m.writeFile("bin.dat", "\x00\x01\x02\x03\xff\xfe")
	for _, tc := range []struct {
		name string
		in   string
		args []string
		want string
	}{
		{"an image file", "", []string{"x", "-f", "ref.png"}, "reads text"},
		{"a PDF file", "", []string{"x", "-f", "doc.pdf"}, "reads text"},
		{"a binary file", "", []string{"x", "-f", "bin.dat"}, "not text"},
		{"an image on stdin", string(testkit.TinyPNG), []string{"x", "-f", "-"}, "reads text"},
		{"piped binary", "\x00\x01\x02\x03\xff\xfe", []string{"x"}, "not text"},
		{"a file that is not there", "", []string{"x", "-f", "nope.txt"}, "nope.txt"},
		{"nothing to say", "", []string{}, "no input"},
		{"stdin given twice", "a", []string{"-f", "-", "-f", "-"}, "once"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"-p", "pic", "-o", "x.png"}, tc.args...)
			r, o := m.ask(tc.in, args...)
			if o.code == ExitOK || !strings.Contains(r.Error, tc.want) {
				t.Fatalf("%+v", r)
			}
		})
	}
	if n := len(m.mock.Calls()); n != 0 {
		t.Fatalf("%d generations were made for input a call cannot use", n)
	}
	// the library's attach and in-memory media are refused the same way
	c := approvalClient(t, m.env)
	for name, opt := range map[string]Option{
		"WithAttach": WithAttach("ref.png"),
		"WithMedia":  WithMedia(MemMedia{Name: "a.png", MIME: "image/png", Data: testkit.TinyPNG}),
	} {
		res, err := c.Ask(context.Background(), "x", WithProfile("pic"), WithOut("x.png"), opt)
		if err == nil || res.ExitCode != ExitUsage {
			t.Fatalf("%s: %+v, %v", name, res, err)
		}
	}
}

func TestS3_Media_FlagsForATextCallAreExitTwoAndTheOnesThatDoNotApplyAreIgnored(t *testing.T) {
	m := newMediaEnv(t)
	for _, tc := range []struct {
		flag, val, want string
	}{
		{"--session", "s1", "--session is for text calls"},
		{"--schema", `{"type":"object"}`, "--schema is for text calls"},
		{"--system", "be brief", "--system is for text calls"},
	} {
		r, o := m.ask("", "-p", "pic", "x", "-o", "a.png", tc.flag, tc.val)
		if o.code != ExitUsage || !strings.Contains(r.Error, tc.want) {
			t.Fatalf("%s: %+v", tc.flag, r)
		}
	}
	if len(m.mock.Calls()) != 0 {
		t.Fatal("a refused call made nothing")
	}
	// tools and approve have nothing to act on here: they are accepted, and the call is the same
	r, o := m.ask("", "-p", "pic", "x", "-o", "a.png", "--tools", "freehand", "--approve", "bypass", "--workdir", m.work)
	if o.code != ExitOK || len(r.ToolCalls) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestS3_Media_AStreamedCallEndsWithDoneAndTheResult(t *testing.T) {
	m := newMediaEnv(t)
	o := m.run("", "--stream", "a fox", "-o", "fox.png")
	if o.code != ExitOK {
		t.Fatalf("%+v", o)
	}
	evs := events(t, o.stdout)
	last := evs[len(evs)-1]
	res, _ := last["result"].(map[string]any)
	if last["type"] != "done" || res["type"] != "image" || res["status"] != "ok" {
		t.Fatalf("%v", last)
	}
	for _, ev := range evs {
		if ev["type"] == "text" {
			t.Fatalf("an image call has no text to stream: %v", ev)
		}
	}
}
