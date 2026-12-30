package askx

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

func (p *chatPage) upload(name, data string, tweak func(*http.Request)) (upload, answer) {
	p.t.Helper()
	req, _ := http.NewRequest("POST", p.url+"/chat/api/uploads?name="+name, bytes.NewReader([]byte(data)))
	req.Header.Set("Origin", p.url)
	req.Header.Set("Content-Type", "application/octet-stream")
	if p.cookie != nil {
		req.AddCookie(p.cookie)
	}
	if tweak != nil {
		tweak(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	var b bytes.Buffer
	b.ReadFrom(resp.Body)
	var u upload
	json.Unmarshal(b.Bytes(), &u)
	return u, answer{status: resp.StatusCode, header: resp.Header, body: b.Bytes()}
}

func rawOf(r testkit.Request) string { b, _ := json.Marshal(r.Body); return string(b) }

func (p *chatPage) turn(id string, n int) turnView {
	p.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		v := p.c.conv(id)
		v.mu.Lock()
		var t *turnView
		if len(v.rec.Turns) >= n && v.rec.Turns[n-1].State != turnWorking {
			x := v.rec.Turns[n-1].view(p.e.home, id)
			t = &x
		}
		v.mu.Unlock()
		if t != nil {
			return *t
		}
	}
	p.t.Fatalf("turn %d did not end", n)
	return turnView{}
}

func TestChat_AttachedFilesReachTheModelAndStayWithTheConversation(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("0"), say("A"), say("B"), say("C"))
	p := e.chat().signIn()
	pic, _ := p.upload("fox.png", string(testkit.TinyPNG), nil)
	odd, _ := p.upload("odd.pdf", "NOT-A-PDF", nil)
	big, _ := p.upload("big.bin", strings.Repeat("\x00", 70<<20), nil)
	if odd.Kind != fileText || big.Size != 70<<20 {
		t.Fatalf("%+v %+v", odd, big)
	}
	oid := p.must("chats", map[string]any{"kind": "profile", "name": "m", "text": "look", "files": []string{odd.ID, big.ID}})["id"].(string)
	if tv := p.turn(oid, 1); tv.State != turnDone || tv.Files[0].Name != "in-1.txt" || tv.Files[1].Size != 70<<20 || tv.Files[1].Gone != "" || !strings.Contains(rawOf(llm.Requests()[0]), "NOT-A-PDF") {
		t.Fatalf("%+v", tv)
	}
	txt, _ := p.upload("..%2F..%2Fnotes.txt", "LINE-ONE", nil)
	if pic.Kind != fileImage || pic.Mime != "image/png" || txt.Name != "notes.txt" || txt.Kind != fileText {
		t.Fatalf("%+v %+v", pic, txt)
	}
	if a := p.do("GET", "/chat/api/uploads/"+pic.ID, nil, nil); a.status != 200 || a.header.Get("Content-Type") != "image/png" {
		t.Fatalf("%d %s", a.status, a.body)
	}
	id := p.must("chats", map[string]any{"kind": "profile", "name": "m", "text": "look", "files": []string{pic.ID, txt.ID}})["id"].(string)
	tv := p.turn(id, 1)
	if tv.State != turnDone || len(tv.Files) != 2 || tv.Files[0].Name != "in-1.png" || tv.Files[1].Caption != "notes.txt" || tv.Files[1].Gone != "" {
		t.Fatalf("%+v", tv)
	}
	raw := rawOf(llm.Requests()[1])
	if !strings.Contains(raw, "LINE-ONE") || !strings.Contains(raw, "image/png") || !strings.Contains(raw, "in-2.txt (notes.txt, also part") {
		t.Fatalf("the model got %.900s", raw)
	}
	if a := p.file(id, tv.Files[0], "", nil); a.status != 200 || !bytes.Equal(a.body, testkit.TinyPNG) {
		t.Fatalf("%d", a.status)
	}
	if ents, _ := os.ReadDir(uploadsDir(e.home)); len(ents) != 0 {
		t.Errorf("uploads are left: %v", ents)
	}

	// again, with the file of the first message
	p.must("chats/"+id+"/send", map[string]any{"text": "again", "files": []string{"in-1.png"}})
	if tv = p.turn(id, 2); len(tv.Files) != 1 || tv.Files[0].Name != "in-3.png" || tv.Files[0].Caption != "fox.png" {
		t.Fatalf("%+v", tv.Files)
	}
	copyID := p.must("chats/"+id+"/branch", map[string]any{"turn": 0})["id"].(string)
	p.must("chats/"+id+"/undo", map[string]any{})
	if _, err := os.Stat(filepath.Join(chatDir(e.home, id), "in-3.png")); !os.IsNotExist(err) {
		t.Errorf("undo left the file: %v", err)
	}
	for _, f := range []string{"in-1.png", "in-2.txt", "in-3.png"} {
		if _, err := os.Stat(filepath.Join(chatDir(e.home, copyID), f)); err != nil {
			t.Error(err)
		}
	}
}

func TestChat_AnAttachedFileThatCannotBeUsedIsSaidAndNotDropped(t *testing.T) {
	m := newMediaEnv(t)
	e := m.env
	e.mock("m", testkit.OpenAI, say("A"))
	e.globalAgent("plain", "---\ndescription: d\ndoes: text\nprofile: m\ntools: none\n---\nx\n")
	p := e.chat().signIn()
	zip, _ := p.upload("a.zip", "PK\x03\x04\x00\x00", nil)
	pic, _ := p.upload("fox.png", string(testkit.TinyPNG), nil)
	for _, c := range []struct {
		kind, name, file, want string
	}{
		{"agent", "plain", zip.ID, "cannot open a.zip"},
		{"profile", "pic", pic.ID, "from words only"},
		{"profile", "clip", zip.ID, "takes one picture"},
		{"profile", "m", "0123456789abcdef", "attach it again"},
		{"profile", "m", "../../config", "not an attached file"},
	} {
		a := p.do("POST", "/chat/api/chats", map[string]any{"kind": c.kind, "name": c.name, "text": "x", "files": []string{c.file}}, nil)
		if a.status != 400 || !strings.Contains(string(a.body), c.want) {
			t.Errorf("%s: %d %s", c.name, a.status, a.body)
		}
	}
	if n := len(m.mock.Calls()); n != 0 {
		t.Fatalf("%d generations", n)
	}
	ents, _ := os.ReadDir(chatsDir(e.home))
	for _, x := range ents {
		if chatIDRe.MatchString(x.Name()) {
			t.Errorf("a conversation is left: %s", x.Name())
		}
	}
	id := p.must("chats", map[string]any{"kind": "profile", "name": "clip", "text": "it runs", "files": []string{pic.ID}})["id"].(string)
	if tv := p.turn(id, 1); tv.State != turnDone {
		t.Fatalf("%+v", tv)
	}
	if c := m.mock.Calls(); len(c) != 1 || !strings.HasPrefix(c[0].Args["image"].(string), "data:image/png;base64,") || strings.Contains(c[0].Args["prompt"].(string), "fox.png") {
		t.Fatalf("%+v", c)
	}
}

func TestChat_AnUploadNeedsTheSameSignInAndPageAsTheRest(t *testing.T) {
	p := newEnv(t).chat()
	if _, a := p.upload("a.txt", "x", nil); a.status != 401 {
		t.Errorf("not signed in: %d", a.status)
	}
	p.signIn()
	for what, tweak := range map[string]func(*http.Request){
		"another site": func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		"a form":       func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") },
	} {
		if _, a := p.upload("a.txt", "x", tweak); a.status != 403 && a.status != 415 {
			t.Errorf("%s: %d", what, a.status)
		}
	}
	if _, a := p.upload("a.txt", "", nil); a.status != 400 {
		t.Errorf("empty: %d", a.status)
	}
}

func TestChat_AnAttachedFileCanBeReadWithTheToolAndItsNeighboursCannot(t *testing.T) {
	e := newEnv(t)
	got := ""
	e.mockFunc("m", testkit.OpenAI, func(r testkit.Request) testkit.Turn {
		s := rawOf(r)
		i := strings.Index(s, "/in-1.csv")
		if i < 0 {
			return say("end")
		}
		full := s[strings.LastIndex(s[:i], "- ")+2:i] + "/in-1.csv"
		if !strings.Contains(s, "tool_calls") {
			return testkit.Turn{Calls: []testkit.Call{{Name: "read", Args: map[string]any{"path": full, "offset": 1, "limit": 1}}}}
		}
		got = s
		return testkit.Turn{Calls: []testkit.Call{{Name: "read", Args: map[string]any{"path": filepath.Join(filepath.Dir(full), "chat.json")}}}}
	})
	p := e.chat().signIn()
	u, _ := p.upload("a.csv", "ROW-ONE\n"+strings.Repeat("x,", maxInlineText), nil)
	id := p.must("chats", map[string]any{"kind": "profile", "name": "m", "text": "x", "files": []string{u.ID}})["id"].(string)
	tv := p.turn(id, 1)
	var seen []string
	for _, l := range tv.Legs {
		for _, s := range l.Steps {
			b, _ := json.Marshal(s)
			seen = append(seen, string(b))
		}
	}
	if len(seen) != 2 || !strings.Contains(got, "ROW-ONE") || strings.Contains(seen[0], "denied") || !strings.Contains(seen[1], "denied") {
		t.Fatalf("%s %v %s", tv.State, seen, tv.Error)
	}
}

func TestChat_RewriteKnowsWhatTheMessageIsForAndSendsNothing(t *testing.T) {
	m := newMediaEnv(t)
	e := m.env
	llm := e.mock("m", testkit.OpenAI, say("  better words \n"), say("again"), say("third"))
	e.globalAgent("film", "---\ndescription: d\ndoes: text\nprofile: m\nmakes: video\n---\nRun genvideo.\n")
	e.globalAgent("boss", "---\ndescription: d\ndoes: text\nprofile: m\n---\nBOSS-RULES\n")
	e.set("chat: {agent: '@boss'}")
	p := e.chat().signIn()
	pic, _ := p.upload("fox.png", string(testkit.TinyPNG), nil)
	r := p.must("rewrite", map[string]any{"kind": "agent", "name": "film", "text": "a fox", "files": []string{pic.ID}})
	if r["text"] != "better words" || r["by"] != "boss" {
		t.Fatalf("%v", r)
	}
	p.must("rewrite", map[string]any{"kind": "profile", "name": "pic", "text": "a fox"})
	p.must("rewrite", map[string]any{"kind": "profile", "name": "m", "text": "a fox"})
	for i, want := range []string{"video generator", "image generator", "to an assistant"} {
		if s := rawOf(llm.Requests()[i]); !strings.Contains(s, want) || strings.Contains(s, "BOSS-RULES") || strings.Contains(s, "genvideo") || strings.Contains(s, "\"tools\"") {
			t.Errorf("%d: %.600s", i, s)
		}
	}
	if s := rawOf(llm.Requests()[0]); !strings.Contains(s, "image/png") {
		t.Error("it did not see the picture")
	}
	if len(m.mock.Calls()) != 0 || len(p.c.convs) != 0 {
		t.Error("something was sent")
	}
	if a := p.do("POST", "/chat/api/rewrite", map[string]any{"kind": "profile", "name": "m", "text": " "}, nil); a.status != 400 {
		t.Errorf("empty: %d", a.status)
	}
}

func TestS2_Agent_MakesIsForTheToolOfATextAgent(t *testing.T) {
	for _, bad := range []string{"does: text\nmakes: song", "does: image\nmakes: video"} {
		if _, err := parseAgent("a", "a.md", agentGlobal, []byte("---\ndescription: d\n"+bad+"\n---\nx\n")); err == nil {
			t.Errorf("%s was taken", bad)
		}
	}
	a, err := parseAgent("a", "a.md", agentGlobal, []byte("---\ndescription: d\ndoes: text\nmakes: video\n---\nx\n"))
	if err != nil || a.makes() != DoesVideo {
		t.Fatalf("%v %+v", err, a)
	}
	if b, _ := a.render(); !strings.Contains(string(b), "makes: video") {
		t.Errorf("%s", b)
	}
}

// A kept-open claude process is shown each file once, and every request says which file its marks stand for.
func TestS11_Warm_AFileIsGivenToTheProcessOnce(t *testing.T) {
	img := func(d string) any {
		return map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64," + d}}
	}
	pdf := map[string]any{"type": "file", "file": map[string]any{"file_data": "data:application/pdf;base64,UERG"}}
	a := &warmStreamCLIAdapter{}
	if c, err := a.withMedia("P", nil); err != nil || c != "P" {
		t.Fatalf("%v %v", c, err)
	}
	c, err := a.withMedia("P", []any{img("QQ=="), pdf})
	b, _ := json.Marshal(c)
	if err != nil || len(c.([]any)) != 5 || !strings.Contains(string(b), `"data":"QQ==","media_type":"image/png"`) || !strings.Contains(string(b), `"type":"document"`) || !strings.Contains(string(b), "for file 1, file 2.") {
		t.Fatalf("%v %s", err, b)
	}
	c, err = a.withMedia("P", []any{img("QQ=="), pdf, img("Qg=="), img("QQ==")})
	b, _ = json.Marshal(c)
	if err != nil || len(c.([]any)) != 3 || strings.Contains(string(b), "QQ==") || !strings.Contains(string(b), "for file 1, file 2, file 3, file 1.") {
		t.Fatalf("%v %s", err, b)
	}
	if _, err = a.withMedia("P", []any{map[string]any{"type": "input_audio"}}); err == nil {
		t.Error("a sound was dropped without a word")
	}
}
