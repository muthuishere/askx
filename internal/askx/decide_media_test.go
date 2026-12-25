package askx

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// Layer 2, decisions about images, audio, video and PDFs (docs/SPEC.md section 3): the servers here
// speak the wire of the provider, and the tests look at what was put on it.

type wireCall struct {
	path string
	head http.Header
	body map[string]any
}

type wireServer struct {
	url   string
	mu    sync.Mutex
	calls []wireCall
}

func (s *wireServer) all() []wireCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]wireCall(nil), s.calls...)
}

// newWire records each request and answers it with reply: a body and a status, 0 for 200.
func newWire(t *testing.T, reply func(n int, c wireCall) (string, int)) *wireServer {
	t.Helper()
	s := &wireServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		c := wireCall{path: r.URL.Path, head: r.Header.Clone()}
		if err := json.Unmarshal(raw, &c.body); err != nil {
			t.Errorf("not JSON: %v", err)
		}
		s.mu.Lock()
		s.calls = append(s.calls, c)
		n := len(s.calls)
		s.mu.Unlock()
		body, status := reply(n, c)
		if status != 0 {
			w.WriteHeader(status)
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func geminiEnv(t *testing.T, reply func(n int, c wireCall) (string, int)) (*env, *wireServer) {
	t.Helper()
	t.Setenv("TEST_GEMINI_KEY", "test-key")
	s := newWire(t, reply)
	e := newEnv(t)
	e.profile("g", fmt.Sprintf("{does: decision, provider: gemini, url: %s/v1beta, key_env: TEST_GEMINI_KEY}", s.url))
	e.useDefault("decision", "g")
	return e, s
}

func geminiNoul(key string, p float64) string {
	return fmt.Sprintf(`{"answers":{%q:{"type":"noul","noul":%v,"confidence":0.9}},"usage":{"total_input_tokens":321,"total_output_tokens":0}}`, key, p)
}

// blocks are the content blocks of a request that are not text.
func (c wireCall) blocks() []map[string]any {
	var out []map[string]any
	list, _ := c.body["input"].([]any)
	for _, b := range list {
		if m := b.(map[string]any); m["type"] != "text" {
			out = append(out, m)
		}
	}
	return out
}

func testPNG(t *testing.T, w, h int) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestS3_Decide_GeminiTakesEveryTypeAndTheReplyIsRead(t *testing.T) {
	e, s := geminiEnv(t, func(int, wireCall) (string, int) { return geminiNoul(qAnswer, 0.93), 0 })
	e.writeFile("shot.png", testPNG(t, 4, 4))
	e.writeFile("call.wav", "RIFF\x24\x00\x00\x00WAVEfmt ")
	e.writeFile("clip.mp4", "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom")
	e.writeFile("inv.pdf", "%PDF-1.4\n")
	e.writeFile("notes.txt", "the notes")
	r, o := e.decide("", "is it fine?", "-f", "shot.png", "-f", "call.wav", "-f", "notes.txt", "-f", "clip.mp4", "-f", "inv.pdf",
		"-f", "https://youtu.be/abc", "-f", "https://example.com/a.webp?sig=1", "-f", "audio/mp3:https://example.com/stream")
	if o.code != ExitOK || r.Answer != "yes" || r.Model != geminiModel || r.Usage.In != 321 || r.Usage.Estimated || dataOf(t, r)["calibrated"] != true {
		t.Fatalf("%+v %s", r, o.stderr)
	}
	c := s.all()[0]
	if c.path != "/v1beta/decisions" || c.head.Get("x-goog-api-key") != "test-key" || c.head.Get("Authorization") != "" || c.body["model"] != geminiModel {
		t.Fatalf("path %s head %v model %v", c.path, c.head, c.body["model"])
	}
	var got []string
	for _, b := range c.blocks() {
		where := "data"
		if u, ok := b["uri"].(string); ok {
			where = u
		} else if raw, err := base64.StdEncoding.DecodeString(b["data"].(string)); err != nil || len(raw) == 0 {
			t.Errorf("%v: %v", b["type"], err)
		}
		got = append(got, fmt.Sprint(b["type"], " ", b["mime_type"], " ", where))
	}
	want := []string{"image image/png data", "audio audio/wav data", "video video/mp4 data", "document application/pdf data",
		"video video/mp4 https://youtu.be/abc", "image image/webp https://example.com/a.webp?sig=1", "audio audio/mp3 https://example.com/stream"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("sent:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	state, _ := c.body["input"].([]any)[0].(map[string]any)["text"].(string)
	for _, part := range []string{"the notes", "shot.png", "the attached image askx-file-0001"} {
		if !strings.Contains(state, part) {
			t.Errorf("the state does not have %q: %s", part, state)
		}
	}
	if strings.Contains(state, "sig=1") {
		t.Error("the query of a URL is a secret of the caller: it belongs in the uri only")
	}
}

func TestS3_Decide_GeminiCriteriaHaveTheNamesOfItsWire(t *testing.T) {
	e, s := geminiEnv(t, func(int, wireCall) (string, int) { return geminiNoul(qAnswer, 0.5), 0 })
	if r, o := e.decide("", "is it fine?"); o.code != ExitUnsure {
		t.Fatalf("%+v", r)
	}
	c := s.all()[0]
	if _, isText := c.body["input"].(string); !isText {
		t.Errorf("text alone goes as a string: %v", c.body["input"])
	}
	q := c.body["questions"].(map[string]any)[qAnswer].(map[string]any)
	if crit, ok := q["criteria"].(map[string]any); ok && (crit["true_description"] == nil || crit["false_description"] == nil || len(crit) != 2) {
		t.Errorf("criteria: %v", crit)
	}
}

func TestS3_Decide_GeminiRenamesTheCriteriaOfANoul(t *testing.T) {
	qs, _ := geminiQuestions(map[string]tn.Question{"q": tn.NoulQuestion{Instructions: "i", Criteria: &tn.NoulCriteria{True: "T", False: "F"}}})
	if got := fmt.Sprint(qs["q"].(map[string]any)["criteria"]); got != "map[false_description:F true_description:T]" {
		t.Fatal(got)
	}
}

func TestS3_Decide_TheServerTakesNoURL(t *testing.T) {
	e, s := geminiEnv(t, func(int, wireCall) (string, int) { return geminiNoul(qAnswer, 0.93), 0 })
	c, err := New(WithHome(e.home), WithEnv(func(k string) string { return firstNonEmpty(e.vars[k], os.Getenv(k)) }))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"https://example.com/a.png", "audio/mp3:https://example.com/a"} {
		o := c.base
		o.request, o.decide, o.prompt, o.files = true, true, "is it fine?", []string{f}
		if res := c.ask(context.Background(), &o); res.ExitCode != ExitUsage || !strings.Contains(res.Error, "working directory") {
			t.Errorf("%s: %+v", f, res)
		}
	}
	if len(s.all()) != 0 {
		t.Fatal("nothing is sent")
	}
}

func TestS3_Decide_GeminiPicksRanksAndFiltersFiles(t *testing.T) {
	e, s := geminiEnv(t, func(_ int, c wireCall) (string, int) {
		qs := c.body["questions"].(map[string]any)
		in, _ := json.Marshal(c.body["input"])
		if q, ok := qs[qPick].(map[string]any); ok {
			for id := range q["criteria"].(map[string]any) {
				if len(id) > 64 {
					return "option name too long", 400
				}
			}
			return fmt.Sprintf(`{"answers":{%q:{"type":"choice","choice":"option_002","probabilities":{"option_001":0.1,"option_002":0.9},"confidence":0.9}}}`, qPick), 0
		}
		p := 0.1
		if strings.Contains(string(in), "b.png") {
			p = 0.95
		}
		return geminiNoul(qFilter, p), 0
	})
	e.writeFile("a.png", testPNG(t, 4, 4))
	e.writeFile("b.png", testPNG(t, 5, 5))
	r, o := e.decide("", "which is wider?", "--pick", "a.png,b.png")
	if o.code != ExitOK || r.Answer != "b.png" {
		t.Fatalf("%+v %s", r, o.stderr)
	}
	if n := len(s.all()[0].blocks()); n != 2 {
		t.Fatalf("a pick sees both files in one request, got %d", n)
	}
	r, o = e.decide("", "is it wide?", "--filter", "-f", "a.png", "-f", "b.png")
	if o.code != ExitOK || r.Answer != "b.png" {
		t.Fatalf("%+v %s", r, o.stderr)
	}
	for _, c := range s.all()[1:] {
		if len(c.blocks()) != 1 {
			t.Errorf("each item of a filter is asked about alone: %d files", len(c.blocks()))
		}
	}
}

func TestS3_Decide_GeminiErrorsAreReportedAndABusyServerIsAskedAgain(t *testing.T) {
	e, s := geminiEnv(t, func(n int, _ wireCall) (string, int) {
		if n == 1 {
			return `{"error":{"message":"busy"}}`, 503
		}
		return geminiNoul(qAnswer, 0.01), 0
	})
	if r, o := e.decide("", "is it fine?"); o.code != ExitNo || len(s.all()) != 2 {
		t.Fatalf("%+v after %d requests", r, len(s.all()))
	}
	e, s = geminiEnv(t, func(int, wireCall) (string, int) { return `{"error":{"message":"blocked by safety"}}`, 400 })
	if r, o := e.decide("", "is it fine?"); o.code != ExitError || !strings.Contains(r.Error, "blocked by safety") || len(s.all()) != 1 {
		t.Fatalf("%+v after %d requests", r, len(s.all()))
	}
	e, _ = geminiEnv(t, func(int, wireCall) (string, int) { return geminiNoul("other", 0.99), 0 })
	if r, o := e.decide("", "is it fine?"); o.code != ExitError {
		t.Fatalf("an answer to another question is not an answer: %+v", r)
	}
}

func TestS3_Decide_GeminiNeedsItsKeyInTheEnvironment(t *testing.T) {
	t.Setenv(geminiKeyEnv, "")
	e := newEnv(t)
	e.profile("g", "{does: decision, provider: gemini}")
	e.useDefault("decision", "g")
	if r, o := e.decide("", "is it fine?"); o.code != ExitConfig || !strings.Contains(r.Error, geminiKeyEnv) {
		t.Fatalf("%+v", r)
	}
	if o := e.run("", "doctor"); !strings.Contains(o.stdout+o.stderr, geminiKeyEnv) {
		t.Fatalf("doctor does not name the key: %s", o.stdout)
	}
	if k := decisionKeyEnv(&Profile{Provider: providerGemini, URL: "https://proxy.example.com"}); k != "" {
		t.Fatalf("the default key goes to Google's endpoint only, not %q", k)
	}
}

func TestS3_Decide_TypesafeTakesPNGAndJPEGOnly(t *testing.T) {
	t.Setenv("TEST_TS_KEY", "test-key")
	s := newWire(t, func(int, wireCall) (string, int) {
		return string(testkit.Response(map[string]testkit.Answer{qAnswer: testkit.Noul(0.97)})), 0
	})
	e := newEnv(t)
	e.profile("g", fmt.Sprintf("{does: decision, provider: typesafe, url: %s, key_env: TEST_TS_KEY}", s.url))
	e.useDefault("decision", "g")
	e.writeFile("shot.png", testPNG(t, 300, 300))
	e.writeFile("call.wav", "RIFF\x24\x00\x00\x00WAVEfmt ")
	r, o := e.decide("", "is it fine?", "-f", "shot.png")
	if o.code != ExitOK {
		t.Fatalf("%+v %s", r, o.stderr)
	}
	c := s.all()[0]
	assets, _ := c.body["assets"].(map[string]any)
	state, _ := json.Marshal(c.body["state"])
	if len(assets) != 1 || c.head.Get("TypeSafe-Danger-Zone-Images") != "true" {
		t.Fatalf("assets %d, header %q", len(assets), c.head.Get("TypeSafe-Danger-Zone-Images"))
	}
	for ref := range assets {
		if !strings.Contains(string(state), ref) {
			t.Errorf("the state does not name %q: %s", ref, state)
		}
	}
	if r, o := e.decide("", "is it fine?", "-f", "call.wav"); o.code != ExitConfig || !strings.Contains(r.Error, "text, PNG and JPEG") {
		t.Fatalf("%+v", r)
	}
	if len(s.all()) != 1 {
		t.Fatal("what is refused is not sent")
	}
}

func TestS3_Decide_WhatAFileIsComesFromItsBytes(t *testing.T) {
	for _, c := range []struct{ name, data, mime, err string }{
		{"a.jpg", testPNG(t, 1, 1), "image/png", ""},
		{"stdin", "%PDF-1.4\n", "application/pdf", ""},
		{"a.mp3", "\xff\xfb\x90\x00\x00\x01", "audio/mp3", ""},
		{"a.csv", "a,b\n", "", ""},
		{"notes.txt", "BMW recall notice\n", "", ""}, // BM and ID3 are how a bitmap and an MP3 start
		{"stdin", "ID3 tags are missing\n", "", ""},
		{"a.png", "hello", "", "its content is text"},
		{"a.zip", "PK\x03\x04\x00\x00", "", "is not text"},
	} {
		m, err := decideMediaFrom(c.name, []byte(c.data))
		switch {
		case c.err != "":
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: %v", c.name, err)
			}
		case err != nil || (m == nil) != (c.mime == "") || m != nil && m.MIME != c.mime:
			t.Errorf("%s: %+v %v", c.name, m, err)
		}
	}
	for _, u := range []string{"https://example.com/watch", "https://u:p@example.com/a.png"} {
		if _, ok, err := decideURL(u); !ok || err == nil {
			t.Errorf("%s: must be refused", u)
		}
	}
}

func TestS3_Decide_TheAuditHoldsNoBytesOfAFile(t *testing.T) {
	e, _ := geminiEnv(t, func(int, wireCall) (string, int) { return geminiNoul(qAnswer, 0.93), 0 })
	e.set("audit: {content: true}")
	data := testPNG(t, 40, 40)
	e.writeFile("shot.png", data)
	if r, o := e.decide("", "is it fine?", "-f", "shot.png"); o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	rec, _ := json.Marshal(e.lastAudit())
	if !strings.Contains(string(rec), "[attachment: shot.png (image/png") || strings.Contains(string(rec), base64.StdEncoding.EncodeToString([]byte(data))[:40]) {
		t.Fatalf("%s", rec)
	}
}

func TestS3_Decide_TheLibraryTakesAttachAndMedia(t *testing.T) {
	e, s := geminiEnv(t, func(int, wireCall) (string, int) { return geminiNoul(qAnswer, 0.93), 0 })
	e.writeFile("shot.png", testPNG(t, 4, 4))
	c, err := New(WithHome(e.home), WithEnv(func(k string) string { return firstNonEmpty(e.vars[k], os.Getenv(k)) }))
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Decide(context.Background(), "is it fine?", WithAttach(e.path("shot.png")), WithAttach("https://example.com/a.mp4"),
		WithMedia(MemMedia{Name: "a.png", Data: []byte(testPNG(t, 4, 4))}), WithMedia(MemMedia{Name: "a.wav", MIME: "audio/wav", Data: []byte("RIFF")}))
	if err != nil || res.ExitCode != ExitOK {
		t.Fatalf("%+v %v", res, err)
	}
	var got []string
	for _, b := range s.all()[0].blocks() {
		got = append(got, b["mime_type"].(string))
	}
	if strings.Join(got, " ") != "image/png video/mp4 image/png audio/wav" {
		t.Fatalf("sent %v", got)
	}
}
