package askx

import (
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// The files of a stopped run stay changed, so the next message says what it had done, once.
func TestChat_AStoppedRunIsToldToTheAgent(t *testing.T) {
	e := newEnv(t)
	slow := say("NEVER")
	slow.Delay = 20 * time.Second
	m := e.mock("m", testkit.OpenAI, call("write", map[string]any{"path": "made.txt", "content": "half"}), slow, say("SECOND"), say("THIRD"))
	p := e.chat().signIn()
	id := p.start("profile", "m", "FIRST-MESSAGE")
	for i := 0; m.Hits() < 2; i++ {
		if i > 500 {
			t.Fatal("the second call never came")
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.must("chats/"+id+"/stop", map[string]any{})
	if tv := p.until(id, turnStopped).end(); !tv.Retold || len(tv.Changed) != 1 {
		t.Fatalf("%+v", tv)
	}
	p.stop() // it is kept, not only in memory
	p = e.chat().signIn()
	p.must("chats/"+id+"/send", map[string]any{"text": "go on"})
	tv := p.until(id, turnDone).end()
	b := bodyOf(m.Last())
	for _, want := range []string{"FIRST-MESSAGE", "the person stopped it", "Write made.txt: ok", "Files that were changed: made.txt", "go on"} {
		if !strings.Contains(b, want) {
			t.Errorf("the agent is not told %q: %s", want, b)
		}
	}
	if tv.Text != "go on" || tv.Legs[0].Note == "" {
		t.Errorf("the page shows the words of the person, and that there was a note: %+v", tv)
	}
	p.must("chats/"+id+"/send", map[string]any{"text": "and now"})
	if tv = p.until(id, turnDone).end(); tv.Legs[0].Note != "" || strings.Count(bodyOf(m.Last()), "A note from Askx") != 1 {
		t.Errorf("told a second time: %s", bodyOf(m.Last()))
	}
}

func TestChat_AMessageMayTakeMoreTurnsAndGoOnAfterTheLimit(t *testing.T) {
	e := newEnv(t)
	n := 0
	m := e.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn {
		if n++; n == 13 || n > 13+chatMaxTurns {
			return say("ANSWER")
		}
		return bashEchoTurn()
	})
	p := e.chat().signIn()
	id := p.start("profile", "m", "long work")
	p.until(id, turnDone) // 12 turns of tools: more than the 10 of a call
	p.must("chats/"+id+"/send", map[string]any{"text": "longer work"})
	tv := p.until(id, turnLimit).end()
	if m.Hits() != 13+chatMaxTurns || !strings.Contains(tv.Error, "go on") || !tv.Retold {
		t.Fatalf("%d calls, %q", m.Hits(), tv.Error)
	}
	p.must("chats/"+id+"/send", map[string]any{"text": "go on"})
	p.until(id, turnDone)
	if b := bodyOf(m.Last()); !strings.Contains(b, "longer work") || !strings.Contains(b, "a limit stopped it") {
		t.Errorf("%s", b)
	}
}

func bashEchoTurn() testkit.Turn { return testkit.Turn{Calls: []testkit.Call{bashEcho}} }

func TestChat_WhichRunsAreRetold(t *testing.T) {
	step := []chatLeg{{Steps: []chatStep{{Name: "Run", Detail: "x", State: "ok"}}}}
	empty := []chatLeg{{}}
	turn := func(text, state string, legs []chatLeg) *chatTurn {
		return &chatTurn{Text: text, State: state, Legs: legs}
	}
	image := turn("PIC", turnStopped, empty)
	image.Image = true
	turns := []*chatTurn{
		turn("OLD", turnStopped, step), turn("ANSWERED", turnDone, step),
		turn("REFUSED", turnDenied, step), turn("NOTHING-DONE", turnFailed, empty), image, turn("LAST", turnInterrupted, empty),
	}
	got := unfinished(turns, "")
	for text, want := range map[string]bool{"OLD": false, "ANSWERED": false, "REFUSED": true, "NOTHING-DONE": false, "PIC": false, "LAST": true} {
		if strings.Contains(got, text) != want {
			t.Errorf("%s told: %v, want %v\n%s", text, !want, want, got)
		}
	}
	if s := unfinished(turns[:2], ""); s != "" {
		t.Errorf("nothing to tell after an answer: %q", s)
	}
	long := turn(strings.Repeat("é", 5000), turnStopped, []chatLeg{{Text: strings.Repeat("x", 9000)}})
	for range 200 {
		long.Legs[0].Steps = append(long.Legs[0].Steps, step[0].Steps...)
	}
	if s := unfinished([]*chatTurn{long, long, long, long}, ""); len(s) > 25000 {
		t.Errorf("the note is %d bytes", len(s))
	}
}

func TestChat_AConversationNobodyBeganKeepsTheShortLimit(t *testing.T) {
	first := &chatTurn{Legs: []chatLeg{{}}}
	v := &chatConv{rec: &chatRecord{Event: "daily 09:00", Turns: []*chatTurn{first}}}
	if n := v.maxTurns(first); n != 0 {
		t.Errorf("its first run: %d", n)
	}
	second := &chatTurn{Legs: []chatLeg{{}}}
	v.rec.Turns = append(v.rec.Turns, second)
	if n := v.maxTurns(second); n != chatMaxTurns {
		t.Errorf("a person's message in it: %d", n)
	}
}
