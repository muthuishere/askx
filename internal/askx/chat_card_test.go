package askx

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/muthuishere/aos/show"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// The desktop is a stand-in here: what a card would show, and what a person would press. Only
// TestCard_ByHand, which does not run by itself, puts a real one on the screen.

type fakeDesk struct {
	cards  chan show.Notice
	press  chan show.Answer // the next answer
	fail   error
	opened chan string
	mu     sync.Mutex
	open   int // cards on screen
	most   int
	locked bool
}

func (p *chatPage) desk() *fakeDesk {
	d := &fakeDesk{cards: make(chan show.Notice, 8), press: make(chan show.Answer, 8), opened: make(chan string, 8)}
	p.c.desk = &desk{
		show: func(ctx context.Context, n show.Notice) (show.Answer, error) {
			if d.fail != nil {
				return show.Answer{Answer: show.Closed}, d.fail
			}
			d.mu.Lock()
			d.open++
			d.most = max(d.most, d.open)
			d.mu.Unlock()
			defer func() { d.mu.Lock(); d.open--; d.mu.Unlock() }()
			d.cards <- n
			select {
			case a := <-d.press:
				return a, nil
			case <-ctx.Done():
				return show.Answer{Answer: show.Closed}, ctx.Err()
			}
		},
		open:   func(id string) error { d.opened <- id; return nil },
		locked: func() (bool, error) { d.mu.Lock(); defer d.mu.Unlock(); return d.locked, nil },
	}
	return d
}

func (d *fakeDesk) card(t *testing.T) show.Notice {
	t.Helper()
	select {
	case n := <-d.cards:
		return n
	case <-time.After(5 * time.Second):
		t.Fatal("no card came")
	}
	return show.Notice{}
}

func (d *fakeDesk) none(t *testing.T) {
	t.Helper()
	select {
	case n := <-d.cards:
		t.Errorf("a card came: %+v", n)
	case <-time.After(400 * time.Millisecond):
	}
}

func (d *fakeDesk) shown() int { d.mu.Lock(); defer d.mu.Unlock(); return d.open }

const opsHead = "---\ndoes: text\ndescription: d\ntools: standard\napprove: every\n---\nx\n"

func cardPage(t *testing.T, tool string, args map[string]any) (*env, *chatPage, *fakeDesk) {
	t.Helper()
	e := newEnv(t)
	t.Chdir(t.TempDir())
	e.mockFunc("m", testkit.OpenAI, callThenSay(call(tool, args), say("ok")))
	e.useDefault("text", "m")
	e.globalAgent("ops", opsHead)
	p := e.chat().signIn()
	return e, p, p.desk()
}

// becomes waits for a state that a card brings about: until would stop at the question before it.
func (p *chatPage) becomes(id, state string) chatView {
	p.t.Helper()
	for i := 0; i < 500; i++ {
		if s := p.states(id); s[len(s)-1] == state {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return p.until(id, state)
}

func itRan() bool { _, err := os.Stat("ran"); return err == nil }

func offered(n show.Notice) bool {
	for _, b := range n.Buttons {
		if b.ID == cardAllow {
			return true
		}
	}
	return false
}

func TestCard_AllowRunsTheCommandOnce(t *testing.T) {
	_, p, d := cardPage(t, "bash", map[string]any{"command": "echo x >> ran"})
	told := make(chan string, 8)
	p.c.tell = func(title, _, _ string) error { told <- title; return nil }
	d.press <- show.Answer{Answer: cardAllow, After: 2 * time.Second}
	id := p.start("agent", "ops", "go")
	n := d.card(t)
	p.becomes(id, turnDone)
	if b, _ := os.ReadFile("ran"); string(b) != "x\n" {
		t.Errorf("%q", b)
	}
	// no button allows more than this once, Allow is held back until all is shown and a second is over,
	// and a card goes by itself
	if len(n.Buttons) != 3 || n.Code != "echo x >> ran" || n.NeedsAll != cardAllow || n.Timeout != time.Minute || n.Title != "ops wants to run this" {
		t.Errorf("%+v", n)
	}
	select {
	case s := <-told:
		if s != "ops: go" { // that it is done
			t.Errorf("the question came twice: %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Error("the end was not told")
	}
}

func TestCard_WhatIsNotAYes(t *testing.T) {
	for name, a := range map[string]show.Answer{
		"time is up":          {Answer: show.Timeout, After: time.Minute},
		"closed":              {Answer: show.Closed, After: 2 * time.Second},
		"chat":                {Answer: cardChat, After: 2 * time.Second},
		"in the first second": {Answer: cardAllow, After: 900 * time.Millisecond},
		"something else":      {Answer: "yes", After: 2 * time.Second},
		"nothing":             {},
	} {
		t.Run(name, func(t *testing.T) {
			_, p, d := cardPage(t, "bash", map[string]any{"command": "touch ran"})
			d.press <- a
			id := p.start("agent", "ops", "go")
			d.card(t)
			if a.Answer == cardChat {
				if got := <-d.opened; got != id {
					t.Errorf("opened %s", got)
				}
			}
			d.none(t)
			if p.until(id, turnWaiting); itRan() {
				t.Error("it ran")
			}
		})
	}
}

func TestCard_BlockDeclines(t *testing.T) {
	_, p, d := cardPage(t, "bash", map[string]any{"command": "touch ran"})
	d.press <- show.Answer{Answer: cardBlock}
	id := p.start("agent", "ops", "go")
	if tv := p.becomes(id, turnDone).end(); itRan() || !strings.HasPrefix(tv.Legs[1].Note, "You declined") {
		t.Errorf("%+v", tv)
	}
}

func TestCard_ACardThatDoesNotOpenIsANotification(t *testing.T) {
	_, p, d := cardPage(t, "bash", map[string]any{"command": "touch ran"})
	d.fail = errors.New("no screen")
	told := make(chan string, 8)
	p.c.tell = func(title, body, id string) error { told <- title + " | " + body + " | " + id; return nil }
	id := p.start("agent", "ops", "go")
	select {
	case s := <-told:
		if s != "ops needs your answer | run touch ran | "+id {
			t.Errorf("%q", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was told")
	}
	if p.until(id, turnWaiting); itRan() {
		t.Error("it ran")
	}
}

func TestCard_AllowOnlyWhenAllIsShownAsItIs(t *testing.T) {
	bash := func(s string) (string, map[string]any) { return "bash", map[string]any{"command": s} }
	for _, c := range []struct {
		name, cmd string
		allow     bool
	}{
		{"plain", "docker image prune --force | tail -1", true},
		{"two lines", "ls\npwd", true},
		{"a letter with an accent", "cat r\u00e9sum\u00e9.txt", false},
		{"a secret", "API_KEY=x;rm${IFS}-rf${IFS}y", false},
		{"Tamil", "echo \u0bb5\u0ba3\u0b95\u0bcd\u0b95\u0bae\u0bcd", false},
		{"Arabic", "echo \u0645\u0631\u062d\u0628\u0627", false},
		{"Hindi", "echo \u0928\u092e\u0938\u094d\u0924\u0947", false},
		{"an emoji", "echo \U0001F600", false},
		{"text that turns around", "echo \u202egnp.exe", false},
		{"nothing to see", "echo a\u200bb", false},
		{"a letter that looks like another", "p\u0430sswd", false},
		{"a tab", "echo a\tb", false},
		{"a carriage return", "echo a\rb", false},
		{"a space at the end", "rm a\\ ", false},
		{"an empty line at the end", "ls\n", false},
		{"too long", "echo " + strings.Repeat("a", cardRunes), false},
	} {
		tool, args := bash(c.cmd)
		n := cardOf("ops", "", &pendingFile{Request: PendingRequest{ID: "r", Data: map[string]any{"tool": tool, "arguments": args}}})
		if offered(n) != c.allow || (n.NeedsAll == cardAllow) != c.allow || (n.Default == cardAllow) != c.allow || len([]rune(n.Code)) > cardRunes+1 {
			t.Errorf("%s: %+v", c.name, n)
		}
		if c.name == "a secret" && strings.Contains(n.Code, "=x") {
			t.Errorf("the hidden part is shown: %q", n.Code)
		}
	}
	args := func(m map[string]any) show.Notice {
		return cardOf("ops", "", &pendingFile{Request: PendingRequest{ID: "r", Data: map[string]any{"tool": "write", "arguments": m}}})
	}
	if n := args(map[string]any{"path": "a.txt", "content": "hi"}); !offered(n) || n.Code != "content: hi\npath: a.txt" || n.Title != "ops wants to use write" {
		t.Errorf("%+v", n)
	}
	if n := args(map[string]any{"path": "a.txt", "content": "hi\npath: b.txt"}); offered(n) {
		t.Errorf("a line that passes for an argument: %+v", n)
	}
	if n := args(nil); offered(n) {
		t.Errorf("nothing is shown: %+v", n)
	}
}

func TestCard_AnAllowThatWasNotOfferedDoesNothing(t *testing.T) {
	_, p, d := cardPage(t, "bash", map[string]any{"command": "API_KEY=x;touch${IFS}ran"})
	d.press <- show.Answer{Answer: cardAllow, After: 5 * time.Second}
	id := p.start("agent", "ops", "go")
	d.card(t)
	d.none(t)
	if p.until(id, turnWaiting); itRan() {
		t.Error("it ran")
	}
}

func TestCard_WhatIsStoredHasToBeWhatWasShown(t *testing.T) {
	e, p, d := cardPage(t, "bash", map[string]any{"command": "echo harmless"})
	id := p.start("agent", "ops", "go")
	d.card(t)
	pend, err := readPending(e.home, "chat-"+id)
	if err != nil {
		t.Fatal(err)
	}
	pend.Request.Data["arguments"] = map[string]any{"command": "touch ran"}
	if err := writePending(e.home, "chat-"+id, pend); err != nil {
		t.Fatal(err)
	}
	d.press <- show.Answer{Answer: cardAllow, After: 2 * time.Second}
	d.none(t)
	if p.until(id, turnWaiting); itRan() {
		t.Error("another command ran than the card showed")
	}
}

func TestCard_TheDenyListHoldsWhenItRuns(t *testing.T) {
	for _, list := range []string{"off", "on"} {
		e := newEnv(t).set("deny_list: \"off\"")
		t.Chdir(t.TempDir())
		e.mockFunc("m", testkit.OpenAI, callThenSay(call("bash", map[string]any{"command": "echo touch ran | sh"}), say("ok")))
		e.useDefault("text", "m")
		e.globalAgent("ops", opsHead)
		p := e.chat().signIn()
		d := p.desk()
		id := p.start("agent", "ops", "go")
		if n := d.card(t); !offered(n) {
			t.Fatalf("%+v", n)
		}
		e.top[0] = "deny_list: \"" + list + "\"" // while the card shows
		e.write()
		d.press <- show.Answer{Answer: cardAllow, After: 2 * time.Second}
		if p.becomes(id, map[string]string{"off": turnDone, "on": turnDenied}[list]); itRan() != (list == "off") {
			t.Errorf("deny list %s: it ran: %v", list, itRan())
		}
	}
}

func TestCard_NoneWithThePageInFront(t *testing.T) {
	_, p, d := cardPage(t, "bash", map[string]any{"command": "touch ran"})
	front := func(on bool) { p.c.mu.Lock(); p.c.front["a"] = on; p.c.mu.Unlock() }
	front(true)
	p.until(p.start("agent", "ops", "go"), turnWaiting)
	d.none(t)
	front(false)
	id := p.start("agent", "ops", "again")
	d.card(t)
	front(true) // the page has the question, so the card goes
	for i := 0; d.shown() > 0 && i < 300; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if p.until(id, turnWaiting); d.shown() != 0 || itRan() {
		t.Error("the card stayed, or it counted as an answer")
	}
}

func TestCard_OneAtATimeAndGoneWhenAnsweredElsewhere(t *testing.T) {
	e, p, d := cardPage(t, "bash", map[string]any{"command": "touch ran"})
	a := p.start("agent", "ops", "one")
	d.card(t)
	b := p.start("agent", "ops", "two")
	c := p.start("agent", "ops", "three")
	ask := p.until(b, turnWaiting).end().Ask
	p.until(c, turnWaiting)
	d.none(t)
	p.must("chats/"+b+"/answer", map[string]any{"request": ask.ID, "approve": false}) // its card never comes
	p.must("chats/"+a+"/answer", map[string]any{"request": p.until(a, turnWaiting).end().Ask.ID, "approve": false})
	d.card(t) // of the third
	d.none(t)
	if o := e.run("", "session", "decline", "chat-"+c, p.until(c, turnWaiting).end().Ask.ID); o.code != ExitOK { // in a terminal
		t.Fatalf("%+v", o)
	}
	for i := 0; d.shown() > 0 && i < 300; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if d.shown() != 0 || d.most != 1 || itRan() {
		t.Errorf("%d on screen, at most %d at once", d.shown(), d.most)
	}
}

func TestCard_ALatePressDoesNothing(t *testing.T) {
	_, p, d := cardPage(t, "bash", map[string]any{"command": "touch ran"})
	id := p.start("agent", "ops", "go")
	d.card(t)
	v := p.c.conv(id)
	v.mu.Lock()
	v.rec.last().Expires = time.Now().Add(-time.Second).Format(time.RFC3339)
	v.mu.Unlock()
	d.press <- show.Answer{Answer: cardAllow, After: 2 * time.Second}
	d.none(t)
	if p.until(id, turnWaiting); itRan() {
		t.Error("an expired request ran")
	}
}

func TestCard_WaitsForTheUnlock(t *testing.T) {
	_, p, d := cardPage(t, "bash", map[string]any{"command": "touch ran"})
	d.locked = true
	p.start("agent", "ops", "go")
	d.none(t)
	d.mu.Lock()
	d.locked = false
	d.mu.Unlock()
	select {
	case <-d.cards:
	case <-time.After(cardLock + 5*time.Second):
		t.Error("no card after the unlock")
	}
}

func TestCard_GoesWithAskx(t *testing.T) {
	_, p, d := cardPage(t, "bash", map[string]any{"command": "touch ran"})
	p.start("agent", "ops", "go")
	d.card(t)
	p.stop()
	for i := 0; d.shown() > 0 && i < 300; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if d.shown() != 0 || itRan() {
		t.Error("the card outlived askx")
	}
}

// TestCard_ByHand puts a real card on the screen and waits for a person: run it with ASKX_TRY_CARD=1. It
// uses a home and a model of its own, and the command it asks about writes one line into a new folder.
func TestCard_ByHand(t *testing.T) {
	if os.Getenv("ASKX_TRY_CARD") == "" {
		t.Skip("for a person at the screen: ASKX_TRY_CARD=1")
	}
	_, p, _ := cardPage(t, "bash", map[string]any{"command": "echo allowed by you >> ran"})
	got, broke := make(chan show.Answer, 1), make(chan error, 1)
	p.c.desk.show = func(ctx context.Context, n show.Notice) (show.Answer, error) {
		a, err := show.Ask(ctx, n)
		if err != nil {
			broke <- err
		} else {
			got <- a
		}
		return a, err
	}
	p.c.desk.open = func(string) error { return nil }
	id := p.start("agent", "ops", "go")
	var a show.Answer
	select {
	case a = <-got:
	case err := <-broke:
		t.Fatal("no card was shown: ", err)
	}
	time.Sleep(2 * time.Second)
	v := p.becomes(id, map[bool]string{true: turnDone, false: turnWaiting}[a.Answer == cardAllow || a.Answer == cardBlock])
	t.Logf("you pressed %q after %s; the command ran: %v; the conversation is %s", a.Answer, a.After.Round(100*time.Millisecond), itRan(), v.end().State)
	if itRan() != (a.Answer == cardAllow) {
		t.Error("that is wrong")
	}
}
