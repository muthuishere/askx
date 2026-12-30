package askx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

func TestParseWhen(t *testing.T) {
	for _, s := range []string{"startup", "every 5m", "Daily 09:00", "weekdays 18:30", "mondays 7:05", "cron */15 9-17 * * 1-5", "cron 0 0 1,15 * 7", "cron */5 * * * *", "cron 0,58 9,11 * * *", "memory below 10 GB", "wake"} {
		if _, err := parseWhen(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{"", "startup now", "every 4m", "every day", "daily", "daily 25:00", "cron 0 9 * *", "cron 60 * * * *", "cron 5-1 * * * *", "cron */0 * * * *", "cron a * * * *", "cron * * * * *", "cron 0,4 9 * * *", "cron 0,58 9-10 * * *", "cron 0,58 0,23 * * *", "shutdown", "memory below lots"} {
		if _, err := parseWhen(s); err == nil {
			t.Errorf("%q was taken", s)
		}
	}
}

func TestCronDue(t *testing.T) {
	at := func(s string) time.Time {
		x, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	for _, c := range []struct {
		when, from, now string
		want            bool
	}{
		{"weekdays 09:00", "2026-12-28 08:59:58", "2026-12-28 09:00:03", true}, // a Monday
		{"weekdays 09:00", "2026-12-28 09:00:03", "2026-12-28 09:00:08", false},
		{"weekdays 09:00", "2026-12-27 08:59:58", "2026-12-27 09:00:03", false},
		{"sundays 09:00", "2026-12-27 08:00:00", "2026-12-27 11:00:00", true},  // slept through it
		{"daily 09:00", "2026-12-20 10:00:00", "2026-12-28 08:00:00", true},    // away for a week: once
		{"cron 0 9 1 * 1", "2026-12-28 08:59:00", "2026-12-28 09:00:00", true}, // either day is enough
		{"cron 0 9 * * 7", "2026-12-27 08:59:00", "2026-12-27 09:00:00", true},
	} {
		r, err := parseWhen(c.when)
		if err != nil {
			t.Fatal(err)
		}
		if got := r.cron.due(at(c.from), at(c.now)); got != c.want {
			t.Errorf("%s from %s to %s: %v", c.when, c.from, c.now, got)
		}
	}
}

func TestOnlyLooks(t *testing.T) {
	bash := func(c string) tn.BeforeToolEvent {
		return tn.BeforeToolEvent{Name: "bash", Args: map[string]any{"command": c}}
	}
	for _, c := range []string{"ps -axo pid=,rss=,comm=", "vm_stat", " df -h ", "ps -p 12,34 -o pid=,rss=,comm=", "klark agent list --json", "aos process list", "askx audit"} {
		if !onlyLooks(bash(c)) {
			t.Errorf("%q is asked about", c)
		}
	}
	for _, c := range []string{"ps eww", "ps -p 12 -o pid=,args=", "ps -axo pid=,rss=,comm= -E", "vm_stat; rm x", "df -h > x", "uptime && kill 1", "uptime\nkill 1", "klark agent close x", "klark agent listx", "askx agent add x", "aos process kill 1",
		"klark agent list $(kill 1)", "klark agent list `kill 1`", "aos draw bubble hi --preview x.png", "aos app list '--out=x'", "aos window list | sh", "date 0101", ""} {
		if onlyLooks(bash(c)) {
			t.Errorf("%q is not asked about", c)
		}
	}
	for n, want := range map[string]bool{"read": true, "write": false, "edit": false, "webfetch": false, "mail_send": false} {
		if onlyLooks(tn.BeforeToolEvent{Name: n}) != want {
			t.Errorf("%s: %v", n, !want)
		}
	}
}

func TestAgent_WhenAndApproveAreRefusedWhereTheyWouldNotHold(t *testing.T) {
	head := "---\ndoes: text\ndescription: d\n"
	for why, c := range map[string]struct {
		text string
		src  string
	}{
		"a project agent that starts by itself": {head + "when: startup\n---\nx\n", agentProject},
		"an event that is not there":            {head + "when: full moon\n---\nx\n", agentGlobal},
		"another approve":                       {head + "approve: bypass\n---\nx\n", agentGlobal},
		"a council":                             {head + "ask: [a, b]\nwhen: startup\n---\nx\n", agentGlobal},
		"an image agent":                        {"---\ndoes: image\ndescription: d\nwhen: startup\n---\n", agentGlobal},
	} {
		if _, err := parseAgent("x", "x.md", c.src, []byte(c.text)); err == nil {
			t.Errorf("%s was taken", why)
		}
	}
	a, err := parseAgent("x", "x.md", agentGlobal, []byte(head+"when: [startup, memory below 10GB]\n---\nx\n"))
	if err != nil || len(a.When) != 2 || !a.asksEvery() {
		t.Fatalf("%+v %v", a, err)
	}
	b, _ := a.render()
	if again, err := parseAgent("x", "x.md", agentGlobal, b); err != nil || strings.Join(again.When, "|") != "startup|memory below 10GB" {
		t.Errorf("%s %v", b, err)
	}
	if _, err := parseAgent("x", "x.md", agentProject, []byte(head+"approve: every\n---\nx\n")); err != nil {
		t.Errorf("a project agent may tighten: %v", err)
	}
}

func TestApproveEvery_AChangeInTheFolderIsAskedAboutAndRefusedWhereNobodyAnswers(t *testing.T) {
	for _, mode := range []string{"deny", "ask", "bypass"} {
		e := newEnv(t)
		e.mockFunc("m", testkit.OpenAI, callThenSay(call("write", map[string]any{"path": "a.txt", "content": "hi"}), say("done")))
		e.set("approve: " + mode)
		e.globalAgent("ops", "---\ndoes: text\ndescription: d\nprofile: m\ntools: standard\napprove: every\n---\nx\n")
		o := e.run("", "@ops", "go", "--json")
		if o.code != ExitDenied || !strings.Contains(o.stdout, "asks before every change") {
			t.Errorf("%s: exit %d %s", mode, o.code, o.stdout)
		}
	}
}

func TestChat_AnAnswerNobodyWatchedIsTold(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("one"), say("two"), say("three"), say("four"))
	e.useDefault("text", "m")
	p := e.chat().signIn()
	told := make(chan string, 8)
	p.c.tell = func(title, body, id string) error { told <- title + " | " + body + " | " + id; return nil }
	expect := func(text, answer string, want bool) {
		t.Helper()
		id := p.start("profile", "m", text)
		p.until(id, turnDone)
		select {
		case s := <-told:
			if !want || s != "m: "+text+" | "+answer+" | "+id {
				t.Errorf("%s: %q", text, s)
			}
		case <-time.After(300 * time.Millisecond):
			if want {
				t.Errorf("%s: nothing was told", text)
			}
		}
	}
	expect("no page", "one", true)
	open, leave, gone := make(chan bool), make(chan bool), make(chan bool)
	go func() {
		p.follow("?stream=a&front=1", "", func(sse) bool {
			close(open)
			<-leave
			return true
		})
		close(gone)
	}()
	<-open
	expect("in front", "two", false)
	p.must("front", map[string]any{"stream": "a", "front": false})
	expect("behind", "three", true)
	p.must("front", map[string]any{"stream": "a", "front": true})
	close(leave)
	<-gone
	for i := 0; p.c.watched() && i < 100; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	p.must("front", map[string]any{"stream": "a", "front": true}) // too late: its stream is gone
	expect("closed", "four", true)
}

func TestChat_AnAgentThatStartsByItselfAsksAndTells(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	t.Chdir(dir)
	e.mockFunc("m", testkit.OpenAI, callThenSay(call("write", map[string]any{"path": "a.txt", "content": "hi"}), say("All good.")))
	e.useDefault("text", "m")
	e.globalAgent("ops", "---\ndoes: text\ndescription: d\ntools: standard\nwhen: [startup, memory below 1GB]\n---\nx\n")
	p := e.chat().signIn()
	told := make(chan string, 8)
	p.c.tell = func(title, body, id string) error { told <- title + " | " + body; return nil }
	r := newEventRunner(p.c, time.Now())
	hits := make(chan eventHit, 4)
	r.load(hits)
	if n := len(p.c.rows()); n != 0 {
		t.Fatalf("it started while events are off: %d", n)
	}
	r = newEventRunner(p.c, time.Now())
	p.must("settings/events", map[string]any{"on": true})
	r.load(hits)
	defer func() { r.stop() }()
	rows := p.c.rows()
	if len(rows) != 1 || !rows[0].Event || rows[0].Title != "startup" {
		t.Fatalf("%+v", rows)
	}
	id := rows[0].ID
	ask := p.until(id, turnWaiting).end().Ask
	if s := <-told; !strings.HasPrefix(s, "ops needs your answer | write") {
		t.Errorf("%q", s)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); err == nil {
		t.Fatal("it wrote before the answer")
	}
	low := r.rules[1]
	r.machine(low, "0.5 GB of 8.0 GB available", time.Now())
	if n := len(p.c.rows()); n != 1 {
		t.Errorf("a second one began while the first waits: %d", n)
	}
	p.must("chats/"+id+"/answer", map[string]any{"request": ask.ID, "approve": true})
	p.until(id, turnDone)
	select {
	case s := <-told:
		t.Errorf("a run that went well was told: %q", s)
	case <-time.After(200 * time.Millisecond):
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "hi" {
		t.Errorf("the approved write: %q", b)
	}
	now := time.Now()
	r.machine(low, "low", now)
	if n := len(p.c.rows()); n != 2 {
		t.Fatalf("low memory: %d", n)
	}
	id = p.c.sched.get("ops").Chat
	ask = p.until(id, turnWaiting).end().Ask
	p.must("chats/"+id+"/answer", map[string]any{"request": ask.ID, "approve": true})
	p.until(id, turnDone)
	r.machine(low, "low", now.Add(eventPause/2))
	if n := len(p.c.rows()); n != 2 {
		t.Errorf("it started again too soon: %d", n)
	}
	r.load(hits)
	if n := len(p.c.rows()); n != 2 {
		t.Errorf("startup ran again: %d", n)
	}
	p.must("settings/agent", map[string]any{"name": "ops", "body": "x", "tools": true, "when": []string{" daily 09:00 ", ""}})
	r.load(hits)
	if len(r.rules) != 1 || r.rules[0].text != "daily 09:00" {
		t.Errorf("%+v", r.rules)
	}
	if a := p.do("POST", "/chat/api/settings/agent", map[string]any{"name": "ops", "body": "x", "tools": true, "when": []string{"full moon"}}, nil); a.status != 409 {
		t.Errorf("an event that is not there: %d", a.status)
	}
}

// A question that nobody answered in time holds its agent back no longer and cannot be approved.
func TestChat_AnExpiredQuestionIsOverForItsAgent(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	t.Chdir(dir)
	e.mockFunc("m", testkit.OpenAI, callThenSay(call("write", map[string]any{"path": "a.txt", "content": "hi"}), say("ok")))
	e.useDefault("text", "m")
	e.globalAgent("ops", "---\ndoes: text\ndescription: d\ntools: standard\nwhen: [\"daily 09:00\"]\n---\nx\n")
	p := e.chat().signIn()
	r := newEventRunner(p.c, time.Now())
	w, err := parseWhen("daily 09:00")
	if err != nil {
		t.Fatal(err)
	}
	rule, now := eventRule{"ops", w}, time.Now()
	if !r.fire(rule, "x", now) {
		t.Fatal("it did not start")
	}
	id := p.c.sched.get("ops").Chat
	ask := p.until(id, turnWaiting).end().Ask
	if r.fire(rule, "x", now) {
		t.Error("a second one began while the first can be answered")
	}
	v := p.c.conv(id)
	v.mu.Lock()
	v.rec.last().Expires = now.Add(-time.Second).UTC().Format(time.RFC3339)
	v.mu.Unlock()
	if a := p.do("POST", "/chat/api/chats/"+id+"/answer", map[string]any{"request": ask.ID, "approve": true}, nil); a.status != 409 || !strings.Contains(string(a.body), "expired") {
		t.Errorf("approving an expired request: %d %s", a.status, a.body)
	}
	if v := p.until(id, turnWaiting).end(); len(v.Legs) != 1 || v.Ask == nil {
		t.Errorf("the refused approval left a trace: %+v", v)
	}
	if !r.fire(rule, "x", now) || p.c.sched.get("ops").Chat == id {
		t.Error("an expired question still holds the agent back")
	}
	if h := p.c.sched.get("ops").Runs; len(h) != 3 || h[2].State != runUnanswered || h[1].State != runSkipped {
		t.Errorf("the list of runs: %+v", h)
	}
	p.must("chats/"+id+"/answer", map[string]any{"request": ask.ID, "approve": false})
	p.until(id, turnDone)
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); err == nil {
		t.Error("it wrote without an approval")
	}
}

func TestChat_AnAgentStartsAtMost24TimesADay(t *testing.T) {
	e := newEnv(t)
	e.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn { return say("ok") })
	e.useDefault("text", "m")
	e.globalAgent("ops", "---\ndoes: text\ndescription: d\nwhen: every 5m\n---\nx\n")
	p := e.chat().signIn()
	w, _ := parseWhen("every 5m")
	now := time.Date(2026, 12, 30, 1, 0, 0, 0, time.Local)
	r := newEventRunner(p.c, now)
	r.rules = []eventRule{{"ops", w}}
	for range eventPerDay + 3 {
		r.clock(now)
		if id := p.c.sched.get("ops").Chat; id != "" {
			p.until(id, turnDone)
		}
		now = now.Add(5 * time.Minute)
	}
	if n := len(p.c.rows()); n != eventPerDay {
		t.Errorf("%d starts in a day", n)
	}
	again := newEventRunner(p.c, now) // a restart does not give it another 24
	if again.fire(r.rules[0], "x", now) {
		t.Error("a restart forgot how often it has started")
	}
	r.clock(now.Add(24 * time.Hour))
	if n := len(p.c.rows()); n != eventPerDay+1 {
		t.Errorf("the next day: %d", n)
	}
	p.until(p.c.sched.get("ops").Chat, turnDone)
}

func TestInit_AddsAskxOpsOnce(t *testing.T) {
	h := t.TempDir()
	if ok, err := addOps(h); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	f := filepath.Join(globalAgentDir(h), "askx-ops.md")
	os.WriteFile(f, []byte("mine"), 0o644)
	if ok, _ := addOps(h); ok {
		t.Error("it was written over")
	}
	os.MkdirAll(filepath.Join(globalAgentDir(h), "removed"), 0o755)
	os.Rename(f, filepath.Join(globalAgentDir(h), "removed", "askx-ops-20260101-000000.md"))
	if ok, _ := addOps(h); ok {
		t.Error("one that was removed came back")
	}
}

func TestChatActions(t *testing.T) {
	text, as := chatActions("Low.\n\n```buttons\nClose a, 1 GB | klark agent close a\nTell me more\n | rm x\nHidden | ls \u202e x\n```\n")
	if text != "Low." || len(as) != 2 || as[0] != (chatAction{"Close a, 1 GB", "klark agent close a"}) || as[1] != (chatAction{Label: "Tell me more"}) {
		t.Errorf("%q %+v", text, as)
	}
	if text, as := chatActions("Low.\n```buttons\nClose a | kl"); strings.TrimSpace(text) != "Low." || as != nil {
		t.Errorf("still being written: %q %+v", text, as)
	}
	if text, as := chatActions("```sh\nls\n```"); text != "```sh\nls\n```" || as != nil {
		t.Errorf("%q %+v", text, as)
	}
}

func TestChat_AButtonApprovesItsOwnCommandOnce(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	t.Chdir(dir)
	bash := func(c string) testkit.Turn { return call("bash", map[string]any{"command": c}) }
	e.mock("m", testkit.OpenAI, say("Low.\n```buttons\nMake one | touch one\n```"), bash("touch one"), bash("touch one two"), say("done"))
	e.useDefault("text", "m")
	e.globalAgent("ops", "---\ndoes: text\ndescription: d\ntools: standard\napprove: every\n---\nx\n")
	p := e.chat().signIn()
	id := p.start("agent", "ops", "look")
	tv := p.until(id, turnDone).end()
	if l := tv.Legs[0]; len(l.Actions) != 1 || strings.Contains(l.html()+l.Text, "touch") {
		t.Fatalf("%+v", l)
	}
	for _, bad := range []map[string]any{{"turn": tv.ID, "action": 1}, {"turn": tv.ID, "action": -1}, {"turn": tv.ID + 1, "action": 0}} {
		if a := p.do("POST", "/chat/api/chats/"+id+"/do", bad, nil); a.status != 409 {
			t.Errorf("%v: %d", bad, a.status)
		}
	}
	p.must("chats/"+id+"/do", map[string]any{"turn": tv.ID, "action": 0})
	ask := p.until(id, turnWaiting).end().Ask // the second command is another one
	if _, err := os.Stat("one"); err != nil {
		t.Error("the button did not run its command")
	}
	if _, err := os.Stat("two"); err == nil || ask == nil || !strings.Contains(ask.Args[0][1], "touch one two") {
		t.Errorf("another command was let through: %+v", ask)
	}
}

func TestPageURL(t *testing.T) {
	for addr, want := range map[string]string{"127.0.0.1:7711": "http://localhost:7711/chat/", "[::]:7711": "http://localhost:7711/chat/", "192.168.1.5:80": "http://192.168.1.5:80/chat/"} {
		if got := pageURL(addr); got != want {
			t.Errorf("%s: %s", addr, got)
		}
	}
}
