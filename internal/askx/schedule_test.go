package askx

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

const stepsHead = "---\ndoes: text\ndescription: d\ntools: standard\nwhen: daily 09:00\n"

// ran waits until the newest run of an agent stands as wanted.
func (p *chatPage) ran(agent, state string) schedRun {
	p.t.Helper()
	var r schedRun
	for i := 0; i < 500; i++ {
		if a := p.c.sched.get(agent); len(a.Runs) > 0 {
			if r = a.Runs[0]; r.State == state {
				return r
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.t.Fatalf("the run is %+v, want %s", r, state)
	return r
}

func (p *chatPage) schedule() (out struct {
	On     bool
	Agents []schedView
}) {
	p.t.Helper()
	if err := json.Unmarshal(p.do("GET", "/chat/api/schedule", nil, nil).body, &out); err != nil {
		p.t.Fatal(err)
	}
	return out
}

func (p *chatPage) states(id string) (out []string) {
	v := p.c.conv(id)
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, t := range v.rec.Turns {
		out = append(out, t.State)
	}
	return out
}

func clockAt(t *testing.T, s string) time.Time {
	t.Helper()
	x, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestAgent_Steps(t *testing.T) {
	a, err := parseAgent("x", "x.md", agentGlobal, []byte(stepsHead+"steps:\n  - Look at the disk.\n  - |\n    Clean up.\n    Then say so.\n---\nx\n"))
	if err != nil || len(a.Steps) != 2 {
		t.Fatalf("%+v %v", a, err)
	}
	b, _ := a.render()
	if again, err := parseAgent("x", "x.md", agentGlobal, b); err != nil || strings.Join(again.Steps, "|") != strings.Join(a.Steps, "|") {
		t.Errorf("%s %v", b, err)
	}
	for why, c := range map[string]struct{ text, src string }{
		"a project agent": {"---\ndoes: text\ndescription: d\nsteps: [a]\n---\nx\n", agentProject},
		"a council":       {"---\ndoes: text\ndescription: d\nask: [a, b]\nsteps: [a]\n---\nx\n", agentGlobal},
		"an image agent":  {"---\ndoes: image\ndescription: d\nsteps: [a]\n---\n", agentGlobal},
		"an empty step":   {stepsHead + "steps: [a, \" \"]\n---\nx\n", agentGlobal},
		"eleven":          {stepsHead + "steps: [a, a, a, a, a, a, a, a, a, a, a]\n---\nx\n", agentGlobal},
	} {
		if _, err := parseAgent("x", "x.md", c.src, []byte(c.text)); err == nil {
			t.Errorf("%s was taken", why)
		}
	}
}

func TestSchedule_EachStepSeesWhatCameBefore(t *testing.T) {
	e := newEnv(t)
	m := e.mock("m", testkit.OpenAI, say("The disk is full."), say("Cleaned."), say("Report."))
	e.useDefault("text", "m")
	file := e.globalAgent("tidy", stepsHead+"steps: [Look at the disk, Clean up, Write a report]\n---\nx\n")
	p := e.chat().signIn()
	told := make(chan string, 8)
	p.c.tell = func(title, body, id string) error { told <- title + " | " + body; return nil }
	id := p.must("schedule/run", map[string]any{"name": "tidy"})["id"].(string)
	r := p.ran("tidy", runFinished)
	if r.Chat != id || r.Step != 3 || r.Steps != 3 || r.Why != "" {
		t.Errorf("%+v", r)
	}
	reqs := m.Requests()
	if len(reqs) != 3 {
		t.Fatalf("%d requests", len(reqs))
	}
	for _, want := range []string{"Look at the disk", "The disk is full.", "Clean up", "Cleaned.", "Write a report"} {
		if !strings.Contains(bodyOf(reqs[2]), want) {
			t.Errorf("the last step does not see %q", want)
		}
	}
	select {
	case s := <-told:
		t.Errorf("told of a run that went well: %q", s)
	case <-time.After(200 * time.Millisecond):
	}
	v := p.until(id, turnDone)
	if len(v.Turns) != 3 || v.Turns[1].Step != 2 || v.Run == nil || v.Run.State != runFinished || len(v.Run.Steps) != 3 {
		t.Errorf("%+v", v.Run)
	}
	// going on by hand is not a step, and does not change how the run ended
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if a := p.schedule().Agents; len(a) != 0 {
		t.Errorf("an agent that is gone: %+v", a)
	}
}

func TestSchedule_AFailureStopsTheRestAndIsTold(t *testing.T) {
	e := newEnv(t)
	m := e.mock("m", testkit.OpenAI, say("one"), testkit.Turn{Status: 400, Error: "no such thing"})
	e.useDefault("text", "m")
	e.globalAgent("tidy", stepsHead+"steps: [a, b, c]\n---\nx\n")
	p := e.chat().signIn()
	told := make(chan string, 8)
	p.c.tell = func(title, body, id string) error { told <- title + " | " + body; return nil }
	p.must("schedule/run", map[string]any{"name": "tidy"})
	r := p.ran("tidy", runFailed)
	if r.Step != 2 || r.Note == "" || m.Hits() != 2 {
		t.Errorf("%+v, %d calls", r, m.Hits())
	}
	if s := <-told; !strings.HasPrefix(s, "tidy could not finish | ") {
		t.Errorf("%q", s)
	}
}

func TestSchedule_ANoStopsTheRestAndAYesCarriesOn(t *testing.T) {
	for _, yes := range []bool{true, false} {
		e := newEnv(t)
		t.Chdir(t.TempDir())
		e.mockFunc("m", testkit.OpenAI, func(r testkit.Request) testkit.Turn {
			switch r.LastUserText() {
			case "write it":
				if len(r.ToolResults()) == 0 {
					return call("write", map[string]any{"path": "a.txt", "content": "hi"})
				}
				return say("after the answer")
			case "report":
				return say("reported")
			}
			return say("looked")
		})
		e.useDefault("text", "m")
		e.globalAgent("tidy", stepsHead+"steps: [look, write it, report]\n---\nx\n")
		p := e.chat().signIn()
		id := p.must("schedule/run", map[string]any{"name": "tidy"})["id"].(string)
		if r := p.ran("tidy", runWaiting); r.Step != 2 {
			t.Fatalf("%+v", r)
		}
		if a := p.do("POST", "/chat/api/schedule/run", map[string]any{"name": "tidy"}, nil); a.status != 409 {
			t.Errorf("a second run while the first waits: %d", a.status)
		}
		// askx is started again meanwhile: the question is still there and an answer carries the run on
		p.stop()
		p = e.chat().signIn()
		ask := p.until(id, turnWaiting).end().Ask
		p.must("chats/"+id+"/answer", map[string]any{"request": ask.ID, "approve": yes})
		if yes {
			if r := p.ran("tidy", runFinished); r.Allowed != 1 || len(p.states(id)) != 3 {
				t.Errorf("%+v %v", r, p.states(id))
			}
		} else if r := p.ran("tidy", runBlocked); r.Step != 2 || r.Allowed != 0 || len(p.states(id)) != 2 {
			t.Errorf("%+v %v", r, p.states(id))
		}
		p.stop()
	}
}

func TestSchedule_TheBudgetIsForTheWholeRun(t *testing.T) {
	p := &chatPlan{Steps: []string{"a", "b"}, Step: 2, State: runGoing, Budget: &BudgetLimits{Tokens: "1k", USD: "0.5"}}
	turns := []*chatTurn{{Step: 1, Usage: Usage{Total: 300}, USD: 0.2}, {Step: 0, Usage: Usage{Total: 900}}}
	if b, over := p.left(turns); over || b.Tokens != "700" || b.USD != "0.3" {
		t.Errorf("%+v %v", b, over)
	}
	turns[0].Usage.Total = 1000
	if _, over := p.left(turns); !over {
		t.Error("nothing is left")
	}
}

func TestSchedule_ASpentBudgetEndsTheRun(t *testing.T) {
	e := newEnv(t)
	big := testkit.Turn{Text: "x", Usage: &testkit.Usage{In: 3000, Out: 1000}}
	m := e.mock("m", testkit.OpenAI, big, big, big)
	e.useDefault("text", "m")
	e.globalAgent("tidy", "---\ndoes: text\ndescription: d\ntools: none\nwhen: daily 09:00\nbudget: {tokens: 6000}\nsteps: [a, b, c]\n---\nx\n")
	p := e.chat().signIn()
	p.must("schedule/run", map[string]any{"name": "tidy"})
	if r := p.ran("tidy", runFailed); r.Step != 2 || m.Hits() != 2 {
		t.Errorf("each step had the whole budget: %+v, %d calls", r, m.Hits())
	}
}

func TestSchedule_OneLateRunAfterAskxWasOff(t *testing.T) {
	e := newEnv(t)
	e.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn { return say("ok") })
	e.useDefault("text", "m")
	e.set("chat: {events: true}")
	e.globalAgent("tidy", stepsHead+"---\nx\n")
	hits := make(chan eventHit, 4)
	runs := func(p *chatPage) int { return len(p.c.sched.get("tidy").Runs) }

	p := e.chat().signIn()
	r := newEventRunner(p.c, clockAt(t, "2026-12-28 11:00"))
	r.load(hits)
	r.clock(clockAt(t, "2026-12-28 11:00"))
	if runs(p) != 0 {
		t.Fatal("a new agent made up for a time before it was there")
	}
	r.stop()
	p.stop()

	p = e.chat().signIn() // off at 09:00, back at 11:00
	r = newEventRunner(p.c, clockAt(t, "2026-12-29 11:00"))
	r.load(hits)
	r.clock(clockAt(t, "2026-12-29 11:00"))
	if got := p.ran("tidy", runFinished); !got.Late || got.Why != "daily 09:00" || runs(p) != 1 {
		t.Fatalf("%+v", got)
	}
	r.clock(clockAt(t, "2026-12-29 11:01"))
	r.stop()
	p.stop()

	p = e.chat().signIn() // and once more on the same day: nothing is due
	r = newEventRunner(p.c, clockAt(t, "2026-12-29 12:00"))
	r.load(hits)
	r.clock(clockAt(t, "2026-12-29 12:00"))
	if runs(p) != 1 {
		t.Fatal("it ran twice for one time")
	}
	r.clock(clockAt(t, "2026-12-30 09:00"))
	if got := p.ran("tidy", runFinished); got.Late || runs(p) != 2 {
		t.Fatalf("on time: %+v", got)
	}

	// paused: the time passes and is not made up for
	p.must("schedule/pause", map[string]any{"name": "tidy", "on": true})
	r.stop()
	p.stop()
	p = e.chat().signIn()
	if a := p.schedule().Agents; len(a) != 1 || !a[0].Paused || a[0].Next != nil || len(a[0].History) != 2 {
		t.Fatalf("a restart lost it: %+v", a)
	}
	r = newEventRunner(p.c, clockAt(t, "2026-12-31 11:00"))
	r.load(hits)
	r.clock(clockAt(t, "2026-12-31 11:00"))
	p.must("schedule/pause", map[string]any{"name": "tidy", "on": false})
	r.clock(clockAt(t, "2026-12-31 11:01"))
	if runs(p) != 2 {
		t.Fatal("it made up for a time while it was paused")
	}
	if a := p.schedule(); !a.On || a.Agents[0].Next == nil {
		t.Errorf("%+v", a)
	}

	// off for a while as a whole: the same
	p.must("settings/events", map[string]any{"on": false})
	r.load(hits)
	r.clock(clockAt(t, "2027-01-01 11:00"))
	p.must("settings/events", map[string]any{"on": true})
	r.load(hits)
	r.clock(clockAt(t, "2027-01-01 11:01"))
	if runs(p) != 2 {
		t.Fatal("it made up for a time while everything was off")
	}
	r.stop()
}

func TestSchedule_EveryCarriesOnAfterARestart(t *testing.T) {
	e := newEnv(t)
	e.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn { return say("ok") })
	e.useDefault("text", "m")
	e.set("chat: {events: true}")
	e.globalAgent("tidy", "---\ndoes: text\ndescription: d\nwhen: every 2h\n---\nx\n")
	at := func(when string, want int) {
		t.Helper()
		p := e.chat().signIn()
		r := newEventRunner(p.c, clockAt(t, when))
		r.load(make(chan eventHit, 4))
		r.clock(clockAt(t, when))
		if n := len(p.c.sched.get("tidy").Runs); n != want {
			t.Fatalf("%s: %d runs, want %d", when, n, want)
		} else if n > 0 {
			p.ran("tidy", runFinished)
		}
		r.stop()
		p.stop()
	}
	at("2026-12-28 10:00", 0)
	at("2026-12-28 11:00", 0)
	at("2026-12-28 12:00", 1)
	at("2026-12-28 13:00", 1)
	at("2027-01-05 13:00", 2) // days later: once, for the latest time it was due
	at("2027-01-05 14:00", 2)
	at("2027-01-05 15:00", 3)
}

func TestSchedule_SkipsAreListedOnceInARow(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, testkit.Turn{Text: "slow", Delay: 700 * time.Millisecond})
	e.useDefault("text", "m")
	e.globalAgent("tidy", stepsHead+"---\nx\n")
	p := e.chat().signIn()
	if _, err := p.c.begin("tidy", "daily 09:00", "now", false, time.Now()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := p.c.begin("tidy", "daily 09:00", "now", false, time.Now()); err != errGoing {
			t.Fatalf("%v", err)
		}
	}
	a := p.c.sched.get("tidy")
	if len(a.Runs) != 2 || a.Runs[0].State != runSkipped || a.Runs[0].Times != 3 {
		t.Errorf("%+v", a.Runs)
	}
	p.until(a.Chat, turnDone)
}

func TestSchedule_WhatAskxLeftBehind(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, testkit.Turn{Text: "slow", Delay: 5 * time.Second})
	e.useDefault("text", "m")
	e.globalAgent("tidy", stepsHead+"steps: [a, b]\n---\nx\n")
	p := e.chat().signIn()
	id := p.must("schedule/run", map[string]any{"name": "tidy"})["id"].(string)
	p.stop() // askx ends while it runs
	p = e.chat().signIn()
	if r := p.ran("tidy", runCut); r.Step != 1 || len(p.states(id)) != 1 {
		t.Errorf("%+v", r)
	}
	p.stop()

	// a file that says it runs, from an askx that was killed
	f := filepath.Join(e.home, "schedule.json")
	b, _ := os.ReadFile(f)
	os.WriteFile(f, []byte(strings.Replace(string(b), `"state": "cut"`, `"state": "running"`, 1)), 0o600)
	p = e.chat().signIn()
	p.ran("tidy", runCut)
	p.stop()

	os.WriteFile(f, []byte("{broken"), 0o600)
	s := loadSchedule(e.home, io.Discard)
	if len(s.d.Agents) != 0 {
		t.Errorf("%+v", s.d)
	}
	if b, _ := os.ReadFile(f + ".bad"); string(b) != "{broken" {
		t.Error("the broken file is not kept")
	}
}

// A pause that is lost must not start anything: nothing starts by itself until the person says so.
func TestSchedule_ALostFileStartsNothing(t *testing.T) {
	for what, lost := range map[string]string{"broken": "{broken", "another version": `{"version": 2, "agents": {"tidy": {"paused": true}}}`, "empty": ""} {
		t.Run(what, func(t *testing.T) {
			e := newEnv(t).set("chat: {events: true}")
			e.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn { return say("ok") })
			e.useDefault("text", "m")
			e.globalAgent("tidy", "---\ndoes: text\ndescription: d\ntools: standard\nwhen: [startup, daily 09:00, memory below 1GB]\n---\nx\n")
			f := filepath.Join(e.home, "schedule.json")
			os.WriteFile(f, []byte(lost), 0o600)
			for range 2 { // a restart does not make it forget
				p := e.chat().signIn()
				r := newEventRunner(p.c, clockAt(t, "2026-12-30 08:59"))
				r.load(make(chan eventHit, 4))
				r.clock(clockAt(t, "2026-12-30 09:00"))
				r.machine(r.rules[2], "low", clockAt(t, "2026-12-30 09:01"))
				if n := len(p.c.rows()); n != 0 {
					t.Fatalf("%d started", n)
				}
				if b := p.do("GET", "/chat/api/schedule", nil, nil).body; !strings.Contains(string(b), `"on":false`) || !strings.Contains(string(b), "which agents you had paused") {
					t.Errorf("the page is not told why: %s", b)
				}
				r.stop()
				p.stop()
			}
			p := e.chat().signIn()
			p.must("schedule/run", map[string]any{"name": "tidy"}) // by hand it still runs
			p.ran("tidy", runFinished)
			r := newEventRunner(p.c, clockAt(t, "2026-12-30 09:05"))
			p.must("settings/events", map[string]any{"on": true})
			r.load(make(chan eventHit, 4))
			defer r.stop()
			for i := 0; len(p.c.rows()) < 2 && i < 100; i++ {
				time.Sleep(10 * time.Millisecond)
			}
			if a := p.schedule(); !a.On || len(p.c.rows()) != 2 {
				t.Errorf("after it was turned on: %v, %d", a.On, len(p.c.rows()))
			}
		})
	}
}

func TestSchedule_AnAgentOfTheFolderDoesNotRunInItsPlace(t *testing.T) {
	e := newEnv(t)
	m := e.mock("m", testkit.OpenAI, say("ok"))
	e.useDefault("text", "m")
	e.globalAgent("tidy", stepsHead+"---\nx\n")
	e.projectAgent("tidy", "---\ndoes: text\ndescription: another\n---\nx\n")
	t.Chdir(e.work)
	p := e.chat().signIn()
	if a := p.do("POST", "/chat/api/schedule/run", map[string]any{"name": "tidy"}, nil); a.status != 409 || m.Hits() != 0 {
		t.Errorf("%d %s", a.status, a.body)
	}
	for _, bad := range []string{"nope", "../askx", ""} {
		if a := p.do("POST", "/chat/api/schedule/pause", map[string]any{"name": bad, "on": true}, nil); a.status != 409 {
			t.Errorf("%q: %d", bad, a.status)
		}
	}
}

func TestSchedule_NobodyIsToldWithThePageInFront(t *testing.T) {
	e := newEnv(t)
	t.Chdir(t.TempDir())
	e.mockFunc("m", testkit.OpenAI, callThenSay(call("write", map[string]any{"path": "a.txt", "content": "hi"}), say("ok")))
	e.useDefault("text", "m")
	e.globalAgent("tidy", stepsHead+"---\nx\n")
	p := e.chat().signIn()
	told := make(chan string, 8)
	p.c.tell = func(title, body, id string) error { told <- title; return nil }
	p.c.mu.Lock()
	p.c.front["a"] = true
	p.c.mu.Unlock()
	if _, err := p.c.begin("tidy", "daily 09:00", "now", false, time.Now()); err != nil {
		t.Fatal(err)
	}
	p.ran("tidy", runWaiting)
	select {
	case s := <-told:
		t.Errorf("%q", s)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestSchedule_ADeletedConversationEndsItsRun(t *testing.T) {
	e := newEnv(t)
	t.Chdir(t.TempDir())
	e.mockFunc("m", testkit.OpenAI, callThenSay(call("write", map[string]any{"path": "a.txt", "content": "hi"}), say("ok")))
	e.useDefault("text", "m")
	e.globalAgent("tidy", "---\ndoes: text\ndescription: d\ntools: standard\nwhen: daily 09:00\nsteps: [one, two]\n---\nx\n")
	p := e.chat().signIn()
	id, err := p.c.begin("tidy", "", "", false, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p.ran("tidy", runWaiting)
	p.must("chats/"+id+"/delete", map[string]any{})
	if h := p.schedule().Agents[0].History; len(h) != 1 || h[0].State != runStopped || h[0].Chat != "" {
		t.Errorf("%+v", h)
	}
	p.c.lapseAll(time.Now().Add(48 * time.Hour)) // nothing brings it back
	if _, err := os.Stat(chatDir(e.home, id)); err == nil {
		t.Error("the conversation came back")
	}
	if _, err := p.c.begin("tidy", "daily 09:00", "now", false, time.Now()); err != nil {
		t.Errorf("the next start: %v", err)
	}
	p.ran("tidy", runWaiting)
}

func TestSchedule_TheFormWritesTheAgentFile(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("ok"))
	e.useDefault("text", "m")
	e.profile("free", "{does: text, provider: cli, command: claude, tools: own}")
	p := e.chat().signIn()
	form := map[string]any{"new": true, "name": "Morning tidy", "body": "", "tools": true, "when": []string{"daily 09:00"}, "steps": []string{" Look ", "", "Report"}}
	p.must("settings/agent", form)
	a := p.schedule().Agents
	if len(a) != 1 || a[0].Name != "morning-tidy" || strings.Join(a[0].Steps, "|") != "Look|Report" || a[0].Description != "Look" || a[0].Next != nil {
		t.Fatalf("%+v", a)
	}
	p.must("settings/agent", map[string]any{"name": "morning-tidy", "body": "x", "tools": true}) // the other form leaves them
	if a = p.schedule().Agents; len(a) != 1 || len(a[0].Steps) != 2 || len(a[0].When) != 1 {
		t.Errorf("%+v", a)
	}
	if r := p.do("POST", "/chat/api/settings/agent", map[string]any{"name": "morning-tidy", "body": "x", "tools": true, "profile": "free"}, nil); r.status != 409 || !strings.Contains(string(r.body), "tools of its own") {
		t.Errorf("%d %s", r.status, r.body)
	}
	p.must("settings/agent", map[string]any{"name": "morning-tidy", "body": "x", "tools": true, "when": []string{}, "steps": []string{}})
	if a = p.schedule().Agents; len(a) != 0 {
		t.Errorf("%+v", a)
	}
}

func TestSchedule_StepsWithoutAStartAskToo(t *testing.T) {
	e := newEnv(t)
	t.Chdir(t.TempDir())
	e.mockFunc("m", testkit.OpenAI, callThenSay(call("write", map[string]any{"path": "a.txt", "content": "hi"}), say("ok")))
	e.useDefault("text", "m")
	p := e.chat().signIn()
	p.must("settings/agent", map[string]any{"new": true, "name": "by-hand", "body": "x", "tools": true, "when": []string{}, "steps": []string{"write it"}})
	p.must("schedule/run", map[string]any{"name": "by-hand"})
	p.ran("by-hand", runWaiting)
	if _, err := os.Stat("a.txt"); err == nil {
		t.Error("it wrote without asking")
	}
}

func TestCronNext(t *testing.T) {
	for _, c := range [][3]string{
		{"daily 09:00", "2026-12-30 09:00", "2026-12-31 09:00"},
		{"weekdays 09:00", "2027-01-01 10:00", "2027-01-04 09:00"},
		{"cron 0 0 29 2 *", "2026-12-30 09:00", "2028-02-29 00:00"},
	} {
		r, err := parseWhen(c[0])
		if err != nil {
			t.Fatal(err)
		}
		if got := r.cron.next(clockAt(t, c[1])); !got.Equal(clockAt(t, c[2])) {
			t.Errorf("%s after %s: %s", c[0], c[1], got)
		}
	}
	r, _ := parseWhen("cron 0 0 31 2 *")
	if got := r.cron.next(clockAt(t, "2026-12-30 09:00")); !got.IsZero() {
		t.Errorf("31 February: %s", got)
	}
}
