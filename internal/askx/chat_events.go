package askx

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	machine "github.com/muthuishere/aos/events"
)

// Agents that start by themselves. An agent file names its events in when; the chat server watches for
// them, in its own process, and each one opens a conversation with that agent. The person hears of it by
// a notification and answers on the page.

// whenRule is one entry of when: something the machine does, a time, or the start of askx.
type whenRule struct {
	text  string
	cond  *machine.Condition
	cron  *cronSpec
	every time.Duration
	start bool
	late  bool // this start comes after its time
}

const minEvery = 5 * time.Minute

var weekdays = map[string]string{"sundays": "0", "mondays": "1", "tuesdays": "2", "wednesdays": "3", "thursdays": "4", "fridays": "5", "saturdays": "6", "daily": "*", "weekdays": "1-5"}

// parseWhen reads one entry of when.
func parseWhen(s string) (whenRule, error) {
	w := strings.Fields(strings.ToLower(s))
	r := whenRule{text: strings.Join(strings.Fields(s), " ")}
	switch {
	case len(w) == 1 && w[0] == "startup":
		r.start = true
		return r, nil
	case len(w) == 2 && w[0] == "every":
		d, err := time.ParseDuration(w[1])
		if err != nil || d < minEvery {
			return r, fmt.Errorf("%q: every takes a time of at least 5m, such as every 30m or every 2h", s)
		}
		r.every = d
		return r, nil
	case len(w) == 2 && weekdays[w[0]] != "":
		t, err := time.Parse("15:04", w[1])
		if err != nil {
			return r, fmt.Errorf("%q: give the time as HH:MM, such as %s 09:00", s, w[0])
		}
		r.cron, err = parseCron(fmt.Sprintf("%d %d * * %s", t.Minute(), t.Hour(), weekdays[w[0]]))
		return r, err
	case len(w) > 0 && w[0] == "cron":
		c, err := parseCron(strings.Join(w[1:], " "))
		if err == nil && c.shortest() < minEvery {
			err = errors.New("two starts are less than 5 minutes apart")
		}
		if err != nil {
			return r, fmt.Errorf("%q: %v", s, err)
		}
		r.cron = c
		return r, nil
	}
	c, err := machine.Parse(s)
	if err != nil {
		return r, fmt.Errorf("%q is not an event askx knows: use startup, every 2h, daily 09:00, weekdays 09:00, mondays 09:00, cron 0 9 * * 1-5, %s", s, strings.Join(machine.Forms, ", "))
	}
	r.cond = &c
	return r, nil
}

// cronSpec is minute, hour, day of the month, month and day of the week, as bits.
type cronSpec struct {
	f        [5]uint64
	domOrDow bool // both days are limited: either one is enough, as cron has it
}

func parseCron(s string) (*cronSpec, error) {
	w := strings.Fields(s)
	if len(w) != 5 {
		return nil, errors.New("cron takes five fields: minute hour day month weekday")
	}
	c := &cronSpec{domOrDow: !strings.HasPrefix(w[2], "*") && !strings.HasPrefix(w[4], "*")}
	for i, lim := range [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}} {
		for _, part := range strings.Split(w[i], ",") {
			rng, stepText, stepped := strings.Cut(part, "/")
			lo, hi, step := lim[0], lim[1], 1
			var err error
			if stepped {
				if step, err = strconv.Atoi(stepText); err != nil || step < 1 {
					return nil, fmt.Errorf("%q is not a cron field", w[i])
				}
			}
			if rng != "*" {
				a, b, isRange := strings.Cut(rng, "-")
				if lo, err = strconv.Atoi(a); err != nil {
					return nil, fmt.Errorf("%q is not a cron field", w[i])
				}
				if isRange {
					if hi, err = strconv.Atoi(b); err != nil {
						return nil, fmt.Errorf("%q is not a cron field", w[i])
					}
				} else if !stepped {
					hi = lo
				}
			}
			if lo < lim[0] || hi > lim[1] || lo > hi {
				return nil, fmt.Errorf("%q is out of range in cron", w[i])
			}
			for n := lo; n <= hi; n += step {
				c.f[i] |= 1 << n
			}
		}
	}
	if c.f[4]&(1<<7) != 0 { // 7 is Sunday too
		c.f[4] |= 1
	}
	return c, nil
}

// shortest is the least time between two of its minutes. It takes every day as one it runs on.
func (c *cronSpec) shortest() time.Duration {
	const day = 24 * 60
	first, last, gap := -1, -1, day
	for m := range day {
		if c.f[1]&(1<<(m/60)) == 0 || c.f[0]&(1<<(m%60)) == 0 {
			continue
		}
		if last >= 0 {
			gap = min(gap, m-last)
		} else {
			first = m
		}
		last = m
	}
	if first >= 0 {
		gap = min(gap, first+day-last)
	}
	return time.Duration(gap) * time.Minute
}

func (c *cronSpec) has(i, n int) bool { return c.f[i]&(1<<n) != 0 }

func (c *cronSpec) day(t time.Time) bool {
	dom, dow := c.has(2, t.Day()), c.has(4, int(t.Weekday()))
	day := dom && dow
	if c.domOrDow {
		day = dom || dow
	}
	return day && c.has(3, int(t.Month()))
}

func (c *cronSpec) at(t time.Time) bool {
	return c.day(t) && c.has(0, t.Minute()) && c.has(1, t.Hour())
}

// due says whether a minute after from and up to now matches. A machine that slept through several of
// them gets one, and nothing older than a day.
func (c *cronSpec) due(from, now time.Time) bool {
	if old := now.Add(-24 * time.Hour); from.Before(old) {
		from = old
	}
	for t := from.Truncate(time.Minute).Add(time.Minute); !t.After(now); t = t.Add(time.Minute) {
		if c.at(t) {
			return true
		}
	}
	return false
}

// What keeps agents that start by themselves from running away.
const (
	eventPause  = 30 * time.Minute // between two starts of an agent by the same machine event
	eventPerDay = 24               // starts of one agent in a day, whatever starts it
	eventTick   = 5 * time.Second
	eventReload = 15 * time.Second // how soon a changed agent file or setting counts
)

type eventRule struct {
	agent string
	whenRule
}

type eventRunner struct {
	c      *chatServer
	rules  []eventRule
	sig    string
	begun  bool
	stop   context.CancelFunc // of the watch that is running
	last   time.Time          // up to when the clock rules have been looked at
	fired  map[string]time.Time
	perDay map[string]int
	day    string
	dirty  bool // fired or perDay is not written yet
}

func newEventRunner(c *chatServer, now time.Time) *eventRunner {
	e := &eventRunner{c: c, stop: func() {}, last: now}
	e.fired, e.day, e.perDay = c.sched.times()
	return e
}

// runEvents watches until the server ends.
func (c *chatServer) runEvents() {
	e := newEventRunner(c, time.Now())
	hits := make(chan eventHit, 16)
	tick := time.NewTicker(eventTick)
	defer tick.Stop()
	defer func() { e.stop() }()
	var loaded time.Time
	for {
		if now := time.Now(); now.Sub(loaded) >= eventReload {
			loaded = now
			e.load(hits)
		}
		c.lapseAll(time.Now())
		e.clock(time.Now())
		select {
		case <-c.ctx.Done():
			return
		case h := <-hits:
			if h.sig == e.sig { // not one of the rules as they were before
				e.machine(e.rules[h.rule], h.detail, time.Now())
			}
		case <-tick.C:
		}
	}
}

type eventHit struct {
	sig    string
	rule   int
	detail string
}

// load reads which agents start by themselves, and watches anew when that has changed.
func (e *eventRunner) load(hits chan<- eventHit) {
	var rules []eventRule
	cfg, err := loadConfig(e.c.s.home)
	if err != nil {
		return // a config that is being edited: go on with what there was
	}
	broken := map[string]bool{} // an agent file that is being edited: its times stay
	if cfg.chatEvents() {
		for _, a := range discover([]agentDir{{globalAgentDir(e.c.s.home), agentGlobal}}) {
			if a.problem(cfg) != nil {
				broken[a.Name] = true
				continue
			}
			for _, w := range a.Agent.When {
				if r, err := parseWhen(w); err == nil {
					rules = append(rules, eventRule{a.Name, r})
				}
			}
		}
	}
	sig := ""
	for _, r := range rules {
		sig += r.agent + "\x00" + r.text + "\n"
	}
	e.prune(rules, broken)
	first := !e.begun
	e.begun = true
	if sig == e.sig {
		return
	}
	e.stop()
	e.rules, e.sig = rules, sig
	var conds []machine.Condition
	var at []int
	for i, r := range rules {
		switch {
		case r.cond != nil:
			if err := machine.Check(*r.cond); err != nil {
				fmt.Fprintf(e.c.s.stderr, "askx: chat: %s cannot wait for %q here: %v\n", r.agent, r.text, err)
				continue
			}
			conds, at = append(conds, *r.cond), append(at, i)
		case r.start && first:
			e.fire(r, "Askx has started", time.Now())
		}
	}
	ctx, cancel := context.WithCancel(e.c.ctx)
	e.stop = cancel
	go machine.Watch(ctx, conds, eventTick, func(ev machine.Event) {
		select {
		case hits <- eventHit{sig, at[ev.Index], ev.Detail}:
		case <-ctx.Done():
		}
	})
}

// prune forgets the times of what is no longer there. An entry that comes back, or a switch that is
// turned on again, counts from then, so nothing that was missed on purpose is made up for.
func (e *eventRunner) prune(rules []eventRule, broken map[string]bool) {
	here := map[string]bool{}
	for _, r := range rules {
		here[r.agent+"\x00"+r.text] = true
	}
	for k := range e.fired {
		if agent, _, _ := strings.Cut(k, "\x00"); !here[k] && !broken[agent] {
			delete(e.fired, k)
			e.dirty = true
		}
	}
	e.keep()
}

func (e *eventRunner) mark(key string, at time.Time) { e.fired[key], e.dirty = at, true }

func (e *eventRunner) keep() {
	if e.dirty {
		e.dirty = false
		e.c.sched.keepTimes(e.fired, e.day, e.perDay)
	}
}

// clock starts what is due by the time, counted from the last start: askx may have been off since.
func (e *eventRunner) clock(now time.Time) {
	for _, r := range e.rules {
		key := r.agent + "\x00" + r.text
		if at := e.fired[key]; (r.cron != nil || r.every > 0) && (at.IsZero() || at.After(now)) {
			e.mark(key, e.last) // new, or the clock was set back: counted from here
		}
		switch {
		case r.cron != nil && r.cron.due(e.fired[key], now):
			r.late = !r.cron.due(now.Add(-lateAfter), now)
			e.mark(key, now)
			e.fire(r, now.Format("Monday 2 January, 15:04"), now)
		case r.every > 0 && now.Sub(e.fired[key]) >= r.every:
			over := now.Sub(e.fired[key]) % r.every // since the latest time it was due
			e.mark(key, now)
			if over < lateMost {
				e.fire(r, now.Format("Monday 2 January, 15:04"), now)
			}
		}
	}
	e.last = now
	e.keep()
}

// machine starts an agent for something the machine did, unless that has just happened.
func (e *eventRunner) machine(r eventRule, detail string, now time.Time) {
	key := r.agent + "\x00" + r.text
	if at := e.fired[key]; !at.IsZero() && now.Sub(at) < eventPause {
		return
	}
	if e.fire(r, detail, now) {
		e.mark(key, now)
		e.keep()
	}
}

// fire starts a run, unless the agent is paused, has begun enough of them today or its last one still
// works or waits for an answer that can still be given.
func (e *eventRunner) fire(r eventRule, detail string, now time.Time) bool {
	if d := now.Format(time.DateOnly); d != e.day {
		e.day, e.perDay = d, map[string]int{}
	}
	if e.perDay[r.agent] >= eventPerDay {
		return false
	}
	_, err := e.c.begin(r.agent, r.text, detail, r.late, now)
	if err != nil && !errors.Is(err, errPaused) && !errors.Is(err, errGoing) {
		fmt.Fprintf(e.c.s.stderr, "askx: chat: %s could not start for %q: %v\n", r.agent, r.text, err)
	}
	if err != nil {
		return false
	}
	if e.perDay[r.agent]++; e.perDay[r.agent] == eventPerDay {
		fmt.Fprintf(e.c.s.stderr, "askx: chat: %s has started %d times today and does not start by itself again before tomorrow\n", r.agent, eventPerDay)
	}
	e.dirty = true
	e.keep()
	return true
}

// tellAbout is the notification for a run that nobody watched: that it waits, is done or has failed.
// The caller holds v.mu.
func tellAbout(rec *chatRecord, t *chatTurn) (title, body string) {
	if p := rec.Plan; p != nil && p.State == runFailed && t.Step > 0 { // t itself may have gone well
		return rec.Agent + " could not finish", p.Note
	}
	switch t.State {
	case turnWaiting:
		return rec.Agent + " needs your answer", requestLine(t.Request)
	case turnDone:
		body = withoutActions(t.leg().Text)
		if n := len(t.leg().Files); body == "" && n == 1 {
			body = "Made a file."
		} else if body == "" && n > 1 {
			body = fmt.Sprintf("Made %d files.", n)
		}
		return rec.Agent + ": " + firstNonEmpty(rec.Event, rec.Title), body
	case turnStopped, turnInterrupted:
		return "", ""
	}
	return rec.Agent + " could not finish", firstLine(t.Error, 200)
}
