package askx

import (
	"context"
	"encoding/binary"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// Layer 2, the files an answer made, over HTTP as the page asks for them.

const tinySVG = `<?xml version="1.0"?><!-- a --><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 9 9"><script>alert(1)</script><rect width="9" height="9"/></svg>`

func ftyp(brand string) string {
	b := binary.BigEndian.AppendUint32(nil, 24)
	return string(b) + "ftyp" + brand + "\x00\x00\x02\x00" + brand + "mp41"
}

// writes is a model that writes files with the write tool and then answers.
func (e *env) writes(name, answer string, files ...string) *testkit.LLM {
	t := testkit.Turn{}
	for i := 0; i < len(files); i += 2 {
		t.Calls = append(t.Calls, testkit.Call{Name: "write", Args: map[string]any{"path": files[i], "content": files[i+1]}})
	}
	return e.mock(name, testkit.OpenAI, t, say(answer))
}

func (p *chatPage) file(id string, f fileView, query string, tweak func(*http.Request)) answer {
	p.t.Helper()
	return p.do("GET", "/chat/api/chats/"+id+"/files/"+f.Name+query, nil, tweak)
}

func TestFileType(t *testing.T) {
	for _, c := range []struct{ head, kind, typ string }{
		{"\x89PNG\r\n\x1a\n", fileImage, "image/png"}, {"\xff\xd8\xff\xe0", fileImage, "image/jpeg"}, {"GIF89a", fileImage, "image/gif"},
		{"RIFF0000WEBPVP8 ", fileImage, "image/webp"}, {ftyp("avif"), fileImage, "image/avif"}, {tinySVG, fileImage, "image/svg+xml"},
		{"\xef\xbb\xbf\n<!DOCTYPE svg PUBLIC \"x\" \"y\"><svg/>", fileImage, "image/svg+xml"}, {"<svg:svg xmlns:svg='x'/>", fileImage, "image/svg+xml"},
		{ftyp("isom"), fileVideo, "video/mp4"}, {ftyp("mp42"), fileVideo, "video/mp4"}, {ftyp("qt  "), fileVideo, "video/quicktime"},
		{"\x1a\x45\xdf\xa3\x9f\x42\x82\x84webm", fileVideo, "video/webm"}, {"\x1a\x45\xdf\xa3\x9f\x42\x82\x88matroska", fileOther, ""},
		{"RIFF0000WAVEfmt ", fileAudio, "audio/wav"}, {"ID3\x04", fileAudio, "audio/mpeg"}, {"\xff\xfb\x90", fileAudio, "audio/mpeg"},
		{ftyp("M4A "), fileAudio, "audio/mp4"}, {"OggS\x00\x02 vorbis", fileAudio, "audio/ogg"}, {"fLaC", fileAudio, "audio/flac"}, {"\xff\xf1\x50", fileAudio, "audio/aac"},
		{"%PDF-1.7", filePDF, "application/pdf"}, {ftyp("heic"), fileOther, ""}, {"PK\x03\x04\x00", fileOther, ""},
		{"<!doctype html><svg></svg>", fileText, ""}, {"<html><svg/></html>", fileText, ""}, {"<?xml version='1.0'?><a/>", fileText, ""},
		{"package main", fileText, ""}, {"grün", fileText, ""}, {"gr\xc3", fileText, ""}, {"", fileText, ""}, {"a\x00b", fileOther, ""},
	} {
		if k, typ := fileType([]byte(c.head)); k != c.kind || typ != c.typ {
			t.Errorf("%q: %s %s, want %s %s", c.head, k, typ, c.kind, c.typ)
		}
	}
}

// A picture, a page and a text made with the write tool are under the answer that made them, after a
// reload too, and only the picture is ever shown by its address.
func TestChat_FilesAreShownByWhatTheyAre(t *testing.T) {
	e := newEnv(t)
	html := "<!doctype html><script>fetch('/chat/api/state')</script>"
	e.writes("m", "Done.", "rabbit.svg", tinySVG, "sub/page.html", html, "notes.go", "package main\n", "feed.xml", "<?xml version='1.0'?><x xmlns='http://www.w3.org/1999/xhtml'/>")
	p := e.chat().signIn()
	id := p.start("profile", "m", "draw")
	p.until(id, turnDone)
	p.stop()
	os.Remove(e.path("rabbit.svg")) // the conversation has its own copy
	p = e.chat().signIn()
	fs := p.until(id, turnDone).end().Legs[0].Files
	if len(fs) != 4 {
		t.Fatalf("%+v", fs)
	}
	by := map[string]fileView{}
	for _, f := range fs {
		by[f.From] = f
		if f.Gone != "" || f.Size == 0 {
			t.Errorf("%+v", f)
		}
	}
	svg := by["rabbit.svg"]
	if svg.Kind != fileImage || svg.Type != "SVG" || svg.Text != "" {
		t.Errorf("%+v", svg)
	}
	a := p.file(id, svg, "", nil)
	if csp := a.header.Get("Content-Security-Policy"); a.status != 200 || string(a.body) != tinySVG || a.header.Get("Content-Type") != "image/svg+xml" || !strings.HasPrefix(csp, "default-src 'none';") || !strings.HasSuffix(csp, "; sandbox") || strings.Contains(csp, "script") {
		t.Errorf("%d %v", a.status, a.header)
	}
	if a.header.Get("X-Content-Type-Options") != "nosniff" || a.header.Get("Cache-Control") != "no-store" || a.header.Get("Content-Disposition") != "attachment; filename=rabbit.svg" {
		t.Errorf("%v", a.header)
	}
	if a = p.file(id, svg, "?download", nil); a.header.Get("Content-Disposition") != "attachment; filename=rabbit.svg" {
		t.Errorf("%v", a.header)
	}
	for _, n := range []string{"sub/page.html", "feed.xml", "notes.go"} {
		f := by[n]
		if a = p.file(id, f, "", nil); f.Kind != fileText || f.Text == "" || a.header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(a.header.Get("Content-Disposition"), "attachment") || !strings.Contains(a.header.Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("%s: %+v %v", n, f, a.header)
		}
	}
	// neither another conversation nor someone who is not signed in has them
	e.mock("n", testkit.OpenAI, say("x"))
	other := p.start("profile", "n", "x")
	p.until(other, turnDone)
	if a = p.file(other, svg, "", nil); a.status != 404 {
		t.Errorf("from another conversation: %d", a.status)
	}
	p.cookie = nil
	if a = p.file(id, svg, "", nil); a.status != 401 {
		t.Errorf("without a sign-in: %d", a.status)
	}
}

func TestChat_APartOfAVideoCanBeAskedFor(t *testing.T) {
	e := newEnv(t)
	body := ftyp("isom") + strings.Repeat("0123456789", 500)
	os.MkdirAll(chatDir(e.home, "x"), 0o700)
	e.writeFile("clip.mp4", body)
	e.writeFile("song.mp3", "ID3\x04"+body)
	e.writeFile("doc.pdf", "%PDF-1.7\n"+body)
	p := e.chat().signIn()
	id := p.withFiles("clip.mp4", "song.mp3", "doc.pdf")
	fs := p.until(id, turnDone).end().Legs[0].Files
	if len(fs) != 3 || fs[0].Kind != fileVideo || fs[1].Kind != fileAudio || fs[2].Kind != filePDF {
		t.Fatalf("%+v", fs)
	}
	for r, want := range map[string]string{"bytes=0-1": body[:2], "bytes=100-109": body[100:110], "bytes=-5": body[len(body)-5:]} {
		a := p.file(id, fs[0], "", func(q *http.Request) { q.Header.Set("Range", r) })
		if a.status != 206 || string(a.body) != want || a.header.Get("Content-Type") != "video/mp4" || !strings.HasSuffix(a.header.Get("Content-Range"), fmt.Sprintf("/%d", len(body))) {
			t.Errorf("%s: %d %q %v", r, a.status, a.body, a.header)
		}
	}
	if a := p.file(id, fs[0], "", func(q *http.Request) { q.Header.Set("Range", "bytes=99999-") }); a.status != 416 {
		t.Errorf("a part past the end: %d", a.status)
	}
	if a := p.file(id, fs[0], "", nil); a.status != 200 || a.header.Get("Accept-Ranges") != "bytes" {
		t.Errorf("%d %v", a.status, a.header)
	}
	if a := p.file(id, fs[2], "", nil); a.header.Get("Content-Type") != "application/pdf" || !strings.HasPrefix(a.header.Get("Content-Security-Policy"), "script-src 'none'") || a.header.Get("Content-Disposition") != "" {
		t.Errorf("%v", a.header)
	}
	csp := p.do("GET", "/chat/", nil, nil).header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "media-src 'self';") || strings.Contains(csp, "object-src") || strings.Contains(csp, "blob:") || strings.Contains(csp, "data:") {
		t.Errorf("the page: %s", csp)
	}
}

// withFiles is a conversation whose one answer recorded these files, as finish records them.
func (p *chatPage) withFiles(files ...string) string {
	p.t.Helper()
	id := newID()
	os.MkdirAll(chatDir(p.e.home, id), 0o700)
	kept, _ := keepFiles(p.e.home, id, files, nil, 1)
	now := time.Now().UTC()
	r := &chatRecord{Version: 1, ID: id, Title: "files", Kind: "profile", Agent: "m", Created: now, Updated: now, Seq: 1, NextID: 1,
		Turns: []*chatTurn{{ID: 1, Seq: 1, By: "m", Kind: "profile", State: turnDone, Changed: files, Legs: []chatLeg{{Files: kept}}}}}
	if err := saveChat(p.e.home, r); err != nil {
		p.t.Fatal(err)
	}
	p.c.mu.Lock()
	p.c.convs[id] = &chatConv{rec: r}
	p.c.mu.Unlock()
	return id
}

func TestChat_AFileOutsideTheFolderIsNeverKept(t *testing.T) {
	e := newEnv(t)
	png := "\x89PNG\r\n\x1a\n"
	out := e.outside("o.png", png)
	e.writeFile("in.png", png)
	if err := os.Symlink(out, e.path("link.png")); err != nil {
		t.Skip(err)
	}
	os.Symlink(filepath.Dir(out), e.path("dir"))
	os.Symlink("in.png", e.path("near.png"))
	os.MkdirAll(chatDir(e.home, "x"), 0o700)
	got, more := keepFiles(e.home, "x", []string{out, "link.png", "dir/o.png", "../" + filepath.Base(filepath.Dir(out)) + "/o.png", "~/o.png", "gone.png", ".", "in.png", "near.png"}, nil, 1)
	if len(got) != 2 || got[0].Caption != "in.png" || got[1].Caption != "near.png" || more != 0 {
		t.Errorf("%+v %d", got, more)
	}
}

// A file that was not copied is served from where it is, as long as it is that file.
func TestChat_AFileThatIsReferredTo(t *testing.T) {
	e := newEnv(t)
	big := ftyp("isom")
	e.writeFile("big.mp4", big)
	if err := os.Truncate(e.path("big.mp4"), maxFileCopy+1); err != nil { // sparse
		t.Skip(err)
	}
	e.writeFile("huge.png", "\x89PNG\r\n\x1a\n")
	os.Truncate(e.path("huge.png"), maxShown+1)
	e.writeFile(".env", "KEY=value\n")
	e.writeFile("deploy.txt", "-----BEGIN OPENSSH PRIVATE KEY-----\n")
	p := e.chat().signIn()
	id := p.withFiles("big.mp4", "huge.png", ".env", "deploy.txt")
	get := func() []fileView { return p.until(id, turnDone).end().Legs[0].Files }
	fs := get()
	if len(fs) != 4 || !fs[1].Big || !fs[2].Secret || !fs[3].Secret || fs[2].Text+fs[3].Text != "" {
		t.Fatalf("%+v", fs)
	}
	var names []string
	ents, _ := os.ReadDir(chatDir(e.home, id))
	for _, x := range ents {
		names = append(names, x.Name())
	}
	if strings.Join(names, " ") != "chat.json file-2" {
		t.Errorf("only the picture is copied: %v", names)
	}
	p.follow("?chat="+id, "", func(ev sse) bool {
		if strings.Contains(ev.data, filepath.Base(e.work)) {
			t.Errorf("the page was told where a file is: %s", ev.data)
		}
		return ev.event == "chat"
	})
	if a := p.file(id, fs[0], "", func(r *http.Request) { r.Header.Set("Range", "bytes=0-11") }); a.status != 206 || string(a.body) != big[:12] {
		t.Errorf("%d %q", a.status, a.body)
	}
	if a := p.file(id, fs[2], "", nil); a.status != 200 || !strings.HasPrefix(a.header.Get("Content-Disposition"), "attachment") {
		t.Errorf("%d %v", a.status, a.header)
	}

	// it is swapped for a link out of the folder, changed, or removed
	os.Remove(e.path(".env"))
	os.Symlink(e.outside("o", "KEY=value\n"), e.path(".env"))
	e.writeFile("deploy.txt", "something else")
	os.Remove(e.path("big.mp4"))
	fs = get()
	for i, why := range map[int]string{0: "The file is gone.", 2: "The file is gone.", 3: "It has changed since this answer."} {
		if a := p.file(id, fs[i], "", nil); fs[i].Gone != why || a.status != 404 {
			t.Errorf("%s: %q %d", fs[i].Caption, fs[i].Gone, a.status)
		}
	}

	// undo removes what was copied and leaves the files themselves
	p.must("chats/"+id+"/undo", map[string]any{})
	if _, err := os.Stat(filepath.Join(chatDir(e.home, id), "file-2")); err == nil || e.readFile("deploy.txt") == "" || e.readFile("huge.png") == "" {
		t.Error("undo removed the wrong files")
	}
}

func TestChat_TooManyFilesAreCounted(t *testing.T) {
	e := newEnv(t)
	var fs []string
	for i := range maxRunFiles + 3 {
		n := fmt.Sprintf("f%d.txt", i)
		e.writeFile(n, "x")
		fs = append(fs, n)
	}
	os.MkdirAll(chatDir(e.home, "x"), 0o700)
	if got, more := keepFiles(e.home, "x", fs, nil, 1); len(got) != maxRunFiles || more != 3 {
		t.Errorf("%d files and %d more", len(got), more)
	}
}

func TestChat_FilesAreInABranchAndAfterAnApproval(t *testing.T) {
	e := newEnv(t)
	e.set("approve: ask")
	out := e.outside("o.txt", "before")
	e.mock("m", testkit.OpenAI,
		testkit.Turn{Calls: []testkit.Call{{Name: "write", Args: map[string]any{"path": "a.svg", "content": tinySVG}}}},
		call("edit", edit(out, "before", "after")), call("write", map[string]any{"path": "b.txt", "content": "B"}), say("ok"), say("more"))
	p := e.chat().signIn()
	id := p.start("profile", "m", "q")
	tv := p.until(id, turnWaiting).end()
	if fs := tv.Legs[0].Files; len(fs) != 1 || fs[0].Caption != "a.svg" {
		t.Fatalf("before the answer: %+v", tv)
	}
	p.must("chats/"+id+"/answer", map[string]any{"request": tv.Ask.ID, "approve": true})
	tv = p.until(id, turnDone).end()
	if len(tv.Legs) != 2 || len(tv.Legs[1].Files) != 1 || tv.Legs[1].Files[0].Caption != "b.txt" || tv.Legs[1].Files[0].Name != "file-2" {
		t.Fatalf("after it: %+v", tv)
	}
	b := p.must("chats/"+id+"/branch", map[string]any{})["id"].(string)
	os.RemoveAll(chatDir(e.home, id)) // the branch has its own
	fs := p.until(b, turnDone).end().Legs[0].Files
	if a := p.file(b, fs[0], "", nil); a.status != 200 || string(a.body) != tinySVG {
		t.Errorf("%d %s", a.status, a.body)
	}
}

// What a command made is shown, and what may be of someone else is apart and never copied.
func TestChat_FilesMadeByACommand(t *testing.T) {
	needsShell(t)
	e := newEnv(t)
	e.old("clip.bin", ftyp("isom"))
	e.old("make.sh", "echo x > quiet.txt\n")
	e.mock("m", testkit.OpenAI, bash("cat clip.bin > rabbit.mp4; sh make.sh"), say("Saved."))
	p := e.chat().signIn()
	id := p.start("profile", "m", "a rabbit video")
	fs := p.until(id, turnDone).end().Legs[0].Files
	if len(fs) != 2 || fs[0].Caption != "rabbit.mp4" || fs[0].Kind != fileVideo || fs[0].Unsure || fs[1].Caption != "quiet.txt" || !fs[1].Unsure || fs[1].Text != "" {
		t.Fatalf("%+v", fs)
	}
	if _, err := os.Stat(filepath.Join(chatDir(e.home, id), fs[1].Name)); err == nil {
		t.Error("a file that may be of someone else was copied")
	}
	if a := p.file(id, fs[1], "", nil); a.status != 200 || string(a.body) != "x\n" {
		t.Errorf("%d %q", a.status, a.body)
	}
}

// ---- another agent in the same conversation

func TestChat_AnotherAgentGoesOnInTheSameConversation(t *testing.T) {
	for _, w := range []struct{ a, b testkit.Wire }{{testkit.OpenAI, testkit.Anthropic}, {testkit.Anthropic, testkit.OpenAI}, {testkit.OpenAI, testkit.OpenAI}} {
		t.Run(string(w.a)+" to "+string(w.b), func(t *testing.T) {
			e := newEnv(t)
			e.writeFile("a.txt", "TOOL-RESULT")
			read := call("read", map[string]any{"path": "a.txt"})
			read.Text = "LOOKING"
			a := e.mock("one", w.a, read, say("A-ONE"), say("A-THREE"))
			b := e.mock("two", w.b, call("read", map[string]any{"path": "a.txt"}), say("A-TWO"))
			p := e.chat().signIn()
			id := p.start("profile", "one", "Q-ONE")
			p.until(id, turnDone)
			p.must("chats/"+id+"/send", map[string]any{"text": "Q-TWO", "kind": "profile", "name": "two"})
			v := p.until(id, turnDone)
			if v.Agent != "two" || v.Title != "Q-ONE" || len(v.Turns) != 2 || v.Turns[0].By != "one" || v.Turns[1].By != "two" || v.end().Forgotten {
				t.Fatalf("%+v", v)
			}
			msgs := b.Requests()[0].Messages()
			s := bodyOf(b.Requests()[0])
			for _, x := range []string{"Q-ONE", "LOOKING", "TOOL-RESULT", "A-ONE", "Q-TWO"} {
				if !strings.Contains(s, x) {
					t.Errorf("%s is not remembered: %s", x, s)
				}
			}
			for _, x := range msgs {
				m := x.(map[string]any)
				role := m["role"]
				if w.b == testkit.Anthropic && (role == "system" || role == "tool" || m["tool_calls"] != nil) || w.b == testkit.OpenAI && (hasBlock(m, "tool_use") || hasBlock(m, "tool_result")) {
					t.Errorf("a message the API does not take: %v", m)
				}
			}
			p.must("chats/"+id+"/send", map[string]any{"text": "Q-THREE", "kind": "profile", "name": "one"})
			if v = p.until(id, turnDone); v.end().By != "one" || v.Agent != "one" {
				t.Errorf("%+v", v)
			}
			if s = bodyOf(a.Last()); !strings.Contains(s, "A-TWO") || strings.Count(s, "TOOL-RESULT") < 2 {
				t.Errorf("back at the first: %s", s)
			}
			for _, want := range []int{2, 1, 0} { // each undo takes one message out of the memory
				p.must("chats/"+id+"/undo", map[string]any{})
				msgs, _, _ := SessionMessages(e.home, "chat-"+id)
				n := 0
				for _, m := range msgs {
					if strings.HasPrefix(m.Text, "Q-") {
						n++
					}
				}
				if n != want {
					t.Errorf("%d messages are remembered, want %d: %+v", n, want, msgs)
				}
			}
		})
	}
}

func TestChat_AnAgentWithNoMemoryAnswersOnce(t *testing.T) {
	e := newEnv(t)
	m := e.mock("m", testkit.OpenAI, say("A-ONE"), say("A-THREE"))
	e.mockFunc("c", testkit.OpenAI, func(testkit.Request) testkit.Turn { return say("COUNCIL") })
	e.globalAgent("panel", "---\ndoes: text\ndescription: d\nprofile: c\nask: [c, c]\n---\n")
	p := e.chat().signIn()
	id := p.start("profile", "m", "Q-ONE")
	p.until(id, turnDone)
	p.must("chats/"+id+"/send", map[string]any{"text": "Q-TWO", "kind": "agent", "name": "panel"})
	v := p.until(id, turnDone)
	if tv := v.end(); v.Agent != "m" || tv.By != "panel" || !tv.Alone || !tv.Forgotten {
		t.Fatalf("%+v", v)
	}
	p.must("chats/"+id+"/send", map[string]any{"text": "Q-THREE"})
	if v = p.until(id, turnDone); v.end().By != "m" {
		t.Errorf("%+v", v.end())
	}
	if s := bodyOf(m.Last()); strings.Contains(s, "COUNCIL") || !strings.Contains(s, "A-ONE") {
		t.Errorf("%s", s)
	}
	b := p.must("chats/"+id+"/branch", map[string]any{"turn": 1})["id"].(string) // the message after it was not remembered
	if n := sessionTurns(e.home, "chat-"+b); n != 1 {
		t.Errorf("the branch remembers %d messages", n)
	}
	if a := p.do("POST", "/chat/api/chats/"+id+"/send", map[string]any{"text": "x", "kind": "agent", "name": "nobody"}, nil); a.status != 409 || p.until(id, turnDone).Agent != "m" {
		t.Errorf("%d", a.status)
	}
}

// ---- agents and profiles that make an image or a video

// slowVideo is a provider that never finishes.
type slowVideo struct {
	tn.UnsupportedMedia
	started chan struct{}
}

func (*slowVideo) Name() string           { return "fal" }
func (*slowVideo) Supports(v string) bool { return v == "video" }
func (s *slowVideo) Video(ctx context.Context, _ map[string]any, _ tn.MediaCall) (tn.MediaResult, error) {
	close(s.started)
	<-ctx.Done()
	return tn.MediaResult{}, ctx.Err()
}

func TestChat_AnImageOrVideoAgentMakesAFileOfEachMessage(t *testing.T) {
	m := newMediaEnv(t)
	m.env.mock("m", testkit.OpenAI, say("A-ONE"), say("A-LAST"))
	m.env.globalAgent("painter", "---\ndoes: image\ndescription: Paints\nprofile: pic\n---\nWatercolour.\n")
	m.env.globalAgent("judge", "---\ndoes: decision\ndescription: d\nprofile: m\n---\nx\n")
	p := m.env.chat().signIn()
	labels := map[string]string{}
	for _, c := range p.do("GET", "/chat/api/state", nil, nil).object(t)["choices"].([]any) {
		x := c.(map[string]any)
		labels[x["name"].(string)+" "+x["does"].(string)] = x["label"].(string)
	}
	if l := labels["painter image"]; !strings.Contains(l, "costs about $0.04") || !strings.Contains(l, "stands alone") || !strings.Contains(labels["clip video"], "$0.1 a second") || len(labels) != 4 {
		t.Fatalf("%v", labels)
	}

	id := p.start("agent", "painter", "A red fox, jumping!")
	tv := p.until(id, turnDone).end()
	if len(tv.Legs[0].Files) != 1 || tv.Makes != "image" || !tv.Alone || !tv.Priced || tv.USD != 0.04 || len(tv.Changed) != 0 {
		t.Fatalf("%+v", tv)
	}
	f := tv.Legs[0].Files[0]
	if a := p.file(id, f, "", nil); f.Caption != "a-red-fox-jumping.png" || a.header.Get("Content-Type") != "image/png" || string(a.body) != string(testkit.TinyPNG) {
		t.Errorf("%+v %v", f, a.header)
	}
	if got := m.mock.Calls()[0].Args["prompt"]; got != "Watercolour.\n\nA red fox, jumping!" {
		t.Errorf("the prompt: %q", got)
	}
	if left, _ := filepath.Glob(filepath.Join(m.env.home, "media", "*")); len(left) != 0 {
		t.Errorf("a second copy is left: %v", left)
	}
	if r := m.lastAudit(); r.Type != DoesImage || r.Agent != "painter" || r.USD != 0.04 {
		t.Errorf("%+v", r)
	}
	if a := p.do("POST", "/chat/api/chats/"+id+"/branch", map[string]any{}, nil); a.status != 409 {
		t.Errorf("it remembers nothing: %d", a.status)
	}

	// in a conversation with someone else it makes one, and the conversation goes on
	id = p.start("profile", "m", "Q-ONE")
	p.until(id, turnDone)
	p.must("chats/"+id+"/send", map[string]any{"text": "a clip", "kind": "profile", "name": "clip"})
	v := p.until(id, turnDone)
	if tv = v.end(); v.Agent != "m" || tv.By != "clip" || tv.Makes != "video" || tv.Legs[0].Files[0].Kind != fileVideo || !tv.Forgotten {
		t.Fatalf("%+v", v)
	}
	p.must("chats/"+id+"/send", map[string]any{"text": "Q-LAST"})
	if v = p.until(id, turnDone); v.end().By != "m" || v.end().Forgotten || len(v.Turns) != 3 {
		t.Errorf("%+v", v)
	}
	if a := p.do("POST", "/chat/api/chats", map[string]any{"kind": "agent", "name": "judge", "text": "x"}, nil); a.status != 400 {
		t.Errorf("a decision agent: %d", a.status)
	}
}

func TestChat_AVideoIsHeldToTheBudgetAndCanBeStopped(t *testing.T) {
	m := newMediaEnv(t)
	slow := &slowVideo{started: make(chan struct{})}
	p := m.env.chat().signIn()
	m.env.set("budget: {usd: 0.01}")
	id := p.start("profile", "pic", "one")
	if p.until(id, turnLimit); len(m.mock.Calls()) != 1 { // it is made and paid for, and the limit is said
		t.Errorf("%d calls", len(m.mock.Calls()))
	}
	m.serve("fal", slow)
	id = p.start("profile", "clip", "a long one")
	<-slow.started
	p.must("chats/"+id+"/stop", map[string]any{})
	if tv := p.until(id, turnStopped).end(); len(tv.Legs[0].Files) != 0 || tv.Makes != "video" {
		t.Errorf("%+v", tv)
	}
}
