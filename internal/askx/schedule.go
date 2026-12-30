package askx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Scheduled agents: agents with a when, which chat_events.go starts, and with steps, which are sent one
// after another in the same conversation. $ASKX_HOME/schedule.json remembers what a restart must not
// lose: who is paused, when each start last happened and how the last runs ended. It is read once and
// written when something changes.

const (
	maxSteps  = 10
	maxRuns   = 20              // runs of one agent that are remembered
	lateAfter = 2 * time.Minute // a start this long after its time says that it is late
	lateMost  = 24 * time.Hour  // and one later than this does not happen
)

// How a run stands.
const (
	runGoing      = "running"
	runWaiting    = "waiting"
	runFinished   = "finished" // every step ended without an error: not that the work is right
	runFailed     = "failed"
	runBlocked    = "blocked"    // the person declined what it asked for
	runUnanswered = "unanswered" // nobody answered in time
	runStopped    = "stopped"    // the person stopped it
	runCut        = "cut"        // askx ended while it ran
	runSkipped    = "skipped"    // it did not start: the one before still runs or waits
)

func (a *Agent) checkSteps() error {
	if len(a.Steps) == 0 {
		return nil
	}
	switch {
	case a.Source == agentProject:
		return errors.New("steps: a project agent cannot start by itself, so it has no steps; only one of your own can")
	case a.Does != DoesText:
		return errors.New("steps: only a text agent has steps")
	case len(a.Ask) > 0:
		return errors.New("steps: an agent with a council remembers nothing between messages, so it cannot have steps")
	case len(a.Steps) > maxSteps:
		return fmt.Errorf("steps: at most %d", maxSteps)
	}
	for i, s := range a.Steps {
		if err := checkChatText(s); err != nil {
			return fmt.Errorf("steps: number %d: %v", i+1, err)
		}
	}
	return nil
}

// chatPlan is the run that a conversation was begun for, kept with it. The steps are those the agent
// had at the start: a file that is changed meanwhile counts for the next run.
type chatPlan struct {
	Steps   []string      `json:"steps,omitempty"`
	Step    int           `json:"step"`              // the one it is at, from 1
	Budget  *BudgetLimits `json:"budget,omitempty"`  // for all steps together
	Blocked string        `json:"blocked,omitempty"` // the request that was declined, which ends the run
	Allowed []string      `json:"allowed,omitempty"` // the requests that were allowed
	State   string        `json:"state"`
	Note    string        `json:"note,omitempty"` // why it ended
}

func (p *chatPlan) going() bool {
	return p != nil && (p.State == runGoing || p.State == runWaiting)
}

// at is the step a message belongs to, 0 for one the person writes.
func (p *chatPlan) at() int {
	if !p.going() {
		return 0
	}
	return p.Step
}

// left is what the steps before have left of the budget.
func (p *chatPlan) left(turns []*chatTurn) (b *BudgetLimits, over bool) {
	if !p.going() || p.Budget == nil {
		return nil, false
	}
	var tokens int64
	usd := 0.0
	for _, t := range turns {
		if t.Step > 0 {
			tokens, usd = tokens+t.Usage.Total, usd+t.USD
		}
	}
	b = &BudgetLimits{}
	if l, err := parseTokenLimit(p.Budget.Tokens); err == nil && l.set && !l.none {
		n := int64(l.n) - tokens
		over = over || n <= 0
		b.Tokens = strconv.FormatInt(max(n, 1), 10)
	}
	if l, err := parseUSDLimit(p.Budget.USD); err == nil && l.set && !l.none {
		n := l.n - usd
		over = over || n <= 0
		b.USD = strconv.FormatFloat(max(n, 1e-9), 'f', -1, 64)
	}
	return b, over
}

// ---- what is remembered

type schedRun struct {
	Chat    string    `json:"chat,omitempty"` // its conversation
	At      time.Time `json:"at"`
	Why     string    `json:"why"` // the entry of when, "" for a run the person started
	Late    bool      `json:"late,omitempty"`
	State   string    `json:"state"`
	Note    string    `json:"note,omitempty"`
	Step    int       `json:"step,omitempty"`
	Steps   int       `json:"steps,omitempty"`
	Allowed int       `json:"allowed,omitempty"` // requests the person allowed
	Times   int       `json:"times,omitempty"`   // of a skipped start: how often in a row
}

type schedAgent struct {
	Paused bool       `json:"paused,omitempty"`
	Chat   string     `json:"chat,omitempty"` // the last conversation it began
	Runs   []schedRun `json:"runs,omitempty"` // the newest first
}

type schedData struct {
	Version int                    `json:"version"`
	Agents  map[string]*schedAgent `json:"agents"`
	Fired   map[string]time.Time   `json:"fired"` // agent and entry of when: its last start, or since when it is counted
	Day     string                 `json:"day,omitempty"`
	PerDay  map[string]int         `json:"per_day,omitempty"`
	Held    string                 `json:"held,omitempty"` // why nothing starts by itself until the person says so again
}

type schedule struct {
	starting sync.Mutex // one start at a time, so two cannot both find that nothing runs
	mu       sync.Mutex // held for a moment only, and nothing else is locked under it
	d        schedData
	path     string
	stderr   io.Writer
}

func loadSchedule(h string, stderr io.Writer) *schedule {
	s := &schedule{path: filepath.Join(h, "schedule.json"), stderr: stderr}
	b, err := os.ReadFile(s.path)
	if err == nil {
		err = json.Unmarshal(b, &s.d)
		if err == nil && s.d.Version != 1 {
			err = errors.New("another version of askx wrote it")
		}
	}
	lost := err != nil && !errors.Is(err, os.ErrNotExist)
	if lost { // who was paused is not known any more, and a pause that is lost must not start anything
		s.d = schedData{Held: fmt.Sprintf("schedule.json could not be read (%v), so askx does not know any more which agents you had paused.", err)}
	}
	if s.d.Held != "" {
		fmt.Fprintf(stderr, "askx: chat: %s Nothing starts by itself until you turn it on again under Scheduled agents on the page.\n", s.d.Held)
	}
	s.d.Version = 1
	if s.d.Agents == nil {
		s.d.Agents = map[string]*schedAgent{}
	}
	for n, a := range s.d.Agents {
		if a == nil {
			delete(s.d.Agents, n)
		}
	}
	// written at once, or the next start would find no file and begin afresh. A file that cannot be kept
	// aside stays, and is found again.
	if lost && os.Rename(s.path, s.path+".bad") == nil {
		s.save()
	}
	return s
}

// held says why nothing may start by itself, "" when it may.
func (s *schedule) held() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.d.Held
}

// release is the person turning it on again.
func (s *schedule) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.d.Held != "" {
		s.d.Held = ""
		s.save()
	}
}

// change does f to what is remembered of an agent and writes the file.
func (s *schedule) change(agent string, f func(*schedAgent)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.d.Agents[agent]
	if a == nil {
		a = &schedAgent{}
		s.d.Agents[agent] = a
	}
	f(a)
	s.save()
}

// save writes the file. The caller holds mu.
func (s *schedule) save() {
	b, err := json.MarshalIndent(s.d, "", " ")
	if err == nil {
		err = writeAtomic(s.path, b, 0o600)
	}
	if err != nil {
		fmt.Fprintln(s.stderr, "askx: chat: the schedule could not be saved:", err)
	}
}

func (s *schedule) get(agent string) schedAgent {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.d.Agents[agent]
	if a == nil {
		return schedAgent{}
	}
	out := *a
	out.Runs = slices.Clone(a.Runs)
	return out
}

func (s *schedule) forget(agent string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.d.Agents[agent] != nil {
		delete(s.d.Agents, agent)
		s.save()
	}
}

// keepTimes writes what the runner counts by.
func (s *schedule) keepTimes(fired map[string]time.Time, day string, perDay map[string]int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.d.Fired, s.d.Day, s.d.PerDay = map[string]time.Time{}, day, map[string]int{}
	for k, v := range fired {
		s.d.Fired[k] = v
	}
	for k, v := range perDay {
		s.d.PerDay[k] = v
	}
	s.save()
}

// times is the copy a runner begins with.
func (s *schedule) times() (fired map[string]time.Time, day string, perDay map[string]int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fired, perDay = map[string]time.Time{}, map[string]int{}
	for k, v := range s.d.Fired {
		fired[k] = v
	}
	for k, v := range s.d.PerDay {
		perDay[k] = v
	}
	return fired, s.d.Day, perDay
}

// began puts a run at the front, and skipped a start that did not happen.
func (a *schedAgent) began(r schedRun) {
	a.Chat = r.Chat
	a.push(r)
}

func (a *schedAgent) skipped(r schedRun) {
	// a frequent start behind a long run must not push the runs themselves out of the list
	if len(a.Runs) > 0 && a.Runs[0].State == runSkipped && a.Runs[0].Why == r.Why {
		a.Runs[0].At = r.At
		a.Runs[0].Times++
		return
	}
	r.State, r.Times = runSkipped, 1
	a.push(r)
}

func (a *schedAgent) push(r schedRun) {
	a.Runs = append([]schedRun{r}, a.Runs...)
	if len(a.Runs) > maxRuns {
		a.Runs = a.Runs[:maxRuns]
	}
}

// ---- a run

var (
	errPaused = errors.New("it is paused")
	errGoing  = errors.New("its last run still works or waits for your answer")
)

// begin starts a run of an agent, unless the last one still works or waits for an answer. why is the
// entry of when that is due, "" when the person asks for it: then a pause does not count.
func (c *chatServer) begin(agent, why, detail string, late bool, now time.Time) (string, error) {
	c.sched.starting.Lock()
	defer c.sched.starting.Unlock()
	was := c.sched.get(agent)
	if why != "" && (was.Paused || c.sched.held() != "") {
		return "", errPaused
	}
	if v := c.conv(was.Chat); v != nil {
		v.mu.Lock()
		c.lapse(v, now)
		t := v.rec.last()
		busy := v.rec.Plan.going() || t != nil && (t.State == turnWorking || t.State == turnWaiting && !t.expired(now))
		v.mu.Unlock()
		if busy {
			if why != "" {
				c.sched.change(agent, func(a *schedAgent) { a.skipped(schedRun{At: now, Why: why}) })
			}
			return "", errGoing
		}
	}
	cwd, _ := os.Getwd()
	e, err := findAgent(c.s.home, cwd, agent, c.s.env)
	switch {
	case err != nil:
		return "", err
	case e.Source == agentProject: // it would run in place of the one that was given a start
		return "", fmt.Errorf("this folder has an agent of the same name: %s", e.Path)
	case len(e.Agent.When) == 0 && len(e.Agent.Steps) == 0:
		return "", fmt.Errorf("%s has no start and no steps", agent)
	}
	steps := e.Agent.Steps
	text, title := "This started by itself: "+why+"\n"+detail, why
	if late {
		text += "\nIt is late: this computer was asleep or askx was not running at that time."
	}
	if why == "" {
		text, title = "", "Started by you"
		if len(steps) == 0 {
			text = "The person started this run by hand. Do what you do when you start by yourself: " + strings.Join(e.Agent.When, ", ") + "."
		}
	}
	if len(steps) > 0 {
		text = strings.TrimSpace(text + "\n\n" + steps[0])
	}
	v := c.newConv("agent", agent, title, why)
	v.rec.Plan = &chatPlan{Steps: steps, Step: 1, Budget: e.Agent.Budget, State: runGoing}
	c.sched.change(agent, func(a *schedAgent) {
		a.began(schedRun{Chat: v.rec.ID, At: now, Why: why, Late: late, State: runGoing, Step: 1, Steps: max(len(steps), 1)})
	})
	if err := c.first(v, text, false, nil); err != nil {
		c.setRun(v.rec, runFailed, err.Error())
		c.notify()
		return "", err
	}
	return v.rec.ID, nil
}

// setRun says how the run of a conversation stands, in the conversation and in the list of runs. The
// caller holds the lock of the conversation and saves it.
func (c *chatServer) setRun(rec *chatRecord, state, note string) {
	p := rec.Plan
	p.State, p.Note = state, firstLine(note, 300)
	c.sched.change(rec.Agent, func(a *schedAgent) {
		for i := range a.Runs {
			if r := &a.Runs[i]; r.Chat == rec.ID {
				r.State, r.Note, r.Step, r.Allowed = p.State, p.Note, p.Step, len(p.Allowed)
			}
		}
	})
}

// answered notes what the person said to a request of a run. Declining ends it, once the agent has
// heard of it: later steps may count on what was not done.
func (c *chatServer) answered(rec *chatRecord, request string, approve bool) {
	if !rec.Plan.going() {
		return
	}
	switch {
	case !approve:
		rec.Plan.Blocked = request
	case rec.Plan.Blocked == request: // the refusal did not get through, and this is another mind
		rec.Plan.Blocked = ""
	}
	if approve && !slices.Contains(rec.Plan.Allowed, request) {
		rec.Plan.Allowed = append(rec.Plan.Allowed, request)
	}
	c.setRun(rec, runGoing, "")
}

// advance carries a run on when a message of it has ended: to the next step, or to its end. tell is
// whether the person should hear of it. The caller holds v.mu.
func (c *chatServer) advance(v *chatConv, t *chatTurn) (tell bool) {
	p := v.rec.Plan
	if !p.going() || t.Step == 0 {
		return true
	}
	state, note := runFailed, t.Error
	switch {
	case t.State == turnWaiting:
		state, note, tell = runWaiting, "", true
	case t.State == turnInterrupted:
		state, note = runCut, ""
	case t.State == turnStopped:
		state, note = runStopped, ""
	case p.Blocked != "":
		state, note = runBlocked, ""
	case t.State != turnDone:
		tell = true
	case p.Step < len(p.Steps):
		if _, over := p.left(v.rec.Turns); over {
			note, tell = "The budget of this run is used up.", true
			break
		}
		p.Step++
		c.setRun(v.rec, runGoing, "")
		err := c.sendLocked(v, p.Steps[p.Step-1], false, "", nil)
		if err == nil {
			return false
		}
		if note, tell = err.Error(), true; c.ctx.Err() != nil {
			state, note, tell = runCut, "", false
		}
	default:
		// nobody needs to hear that it went well, unless it offers something to do
		_, acts := chatActions(t.leg().Text)
		state, note, tell = runFinished, "", len(acts) > 0
	}
	c.setRun(v.rec, state, note)
	v.changed(t)
	if err := saveChat(c.s.home, v.rec); err != nil {
		fmt.Fprintln(c.s.stderr, "askx: chat: the conversation could not be saved:", err)
	}
	c.notify()
	return tell
}

// lapse ends a run whose question can no longer be allowed, so that the agent can start again. The
// caller holds v.mu.
func (c *chatServer) lapse(v *chatConv, now time.Time) {
	t := v.rec.last()
	if v.rec.deleted || !v.rec.Plan.going() || t == nil || !t.expired(now) {
		return
	}
	c.setRun(v.rec, runUnanswered, "")
	v.changed(t)
	if err := saveChat(c.s.home, v.rec); err != nil {
		fmt.Fprintln(c.s.stderr, "askx: chat: the conversation could not be saved:", err)
	}
	c.notify()
}

func (c *chatServer) lapseAll(now time.Time) {
	c.sched.mu.Lock()
	var ids []string
	for _, a := range c.sched.d.Agents {
		for _, r := range a.Runs {
			if r.State == runWaiting {
				ids = append(ids, r.Chat)
			}
		}
	}
	c.sched.mu.Unlock()
	for _, id := range ids {
		if v := c.conv(id); v != nil {
			v.mu.Lock()
			c.lapse(v, now)
			v.mu.Unlock()
		}
	}
}

// settleRuns brings runs in order that an askx which is gone has left behind.
func (c *chatServer) settleRuns() {
	for _, v := range c.convs {
		if !v.rec.Plan.going() {
			continue
		}
		switch t := v.rec.last(); {
		case t != nil && t.State == turnWaiting:
			c.setRun(v.rec, runWaiting, "") // the question is still there, and an answer carries the run on
		case t != nil && t.State == turnFailed:
			c.setRun(v.rec, runFailed, t.Error)
		default:
			c.setRun(v.rec, runCut, "")
		}
		if err := saveChat(c.s.home, v.rec); err != nil {
			fmt.Fprintln(c.s.stderr, "askx: chat: the conversation could not be saved:", err)
		}
	}
	c.sched.mu.Lock()
	defer c.sched.mu.Unlock()
	changed := false
	for _, a := range c.sched.d.Agents {
		for i := range a.Runs {
			if r := &a.Runs[i]; r.State == runGoing || r.State == runWaiting {
				if v := c.convs[r.Chat]; v == nil || !v.rec.Plan.going() {
					r.State, changed = runCut, true
				}
			}
		}
	}
	if changed {
		c.sched.save()
	}
}

// ---- the page

// next is the first minute after t that matches, or the zero time when there is none in five years.
func (c *cronSpec) next(t time.Time) time.Time {
	end := t.AddDate(5, 0, 0)
	for t = t.Truncate(time.Minute).Add(time.Minute); t.Before(end); {
		switch {
		case !c.day(t):
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
		case c.at(t):
			return t
		default:
			t = t.Add(time.Minute)
		}
	}
	return time.Time{}
}

type schedView struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Runs        *runsView  `json:"runs,omitempty"`
	When        []string   `json:"when"`
	Steps       []string   `json:"steps"`
	Paused      bool       `json:"paused"`
	Next        *time.Time `json:"next,omitempty"` // of the starts that go by the clock
	Full        bool       `json:"full,omitempty"` // it has started as often as it may today
	Problem     string     `json:"problem,omitempty"`
	History     []schedRun `json:"history"`
}

// handleSchedule lists the person's own agents that have a start or steps.
func (c *chatServer) handleSchedule(w http.ResponseWriter, _ *http.Request) {
	cfg, err := loadConfig(c.s.home)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "%v", err)
		return
	}
	now, held := time.Now(), c.sched.held()
	on := cfg.chatEvents() && held == ""
	fired, day, perDay := c.sched.times()
	out := []schedView{}
	for _, e := range discover([]agentDir{{globalAgentDir(c.s.home), agentGlobal}}) {
		had := c.sched.get(e.Name)
		a := e.Agent
		if a == nil && len(had.Runs) == 0 || a != nil && len(a.When) == 0 && len(a.Steps) == 0 {
			continue
		}
		v := schedView{Name: e.Name, Paused: had.Paused, When: []string{}, Steps: []string{}, History: []schedRun{}}
		v.History = append(v.History, had.Runs...)
		for i := range v.History {
			if c.conv(v.History[i].Chat) == nil {
				v.History[i].Chat = "" // it was deleted
			}
		}
		if err := e.problem(cfg); err != nil {
			v.Problem = err.Error()
		} else {
			if err := c.s.canAsk(cfg, a); err != nil {
				v.Problem = err.Error()
			}
		}
		if a != nil {
			v.Description, v.When, v.Steps = a.Description, append(v.When, a.When...), append(v.Steps, a.Steps...)
			v.Runs = c.s.chatTarget(cfg, a, "").runs.view()
			if on && !had.Paused && v.Problem == "" {
				if v.Full = day == now.Format(time.DateOnly) && perDay[e.Name] >= eventPerDay; !v.Full {
					v.Next = nextStart(a, fired, now)
				}
			}
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "on": on, "held": held, "agents": out})
}

// canAsk says why an agent cannot be held to asking first, which one with a start or steps has to be.
func (s *server) canAsk(cfg *Config, a *Agent) error {
	if t := s.chatTarget(cfg, a, ""); t.free {
		return fmt.Errorf("%s cannot have a start or steps: %s uses tools of its own, so askx cannot make it ask first. Choose another one to run on", a.Name, firstNonEmpty(profileOfAgent(cfg, a), "its profile"))
	}
	return nil
}

func nextStart(a *Agent, fired map[string]time.Time, now time.Time) *time.Time {
	var first *time.Time
	for _, w := range a.When {
		r, err := parseWhen(w)
		if err != nil {
			continue
		}
		var t time.Time
		switch {
		case r.cron != nil:
			t = r.cron.next(now)
		case r.every > 0:
			if at := fired[a.Name+"\x00"+r.text]; !at.IsZero() {
				t = at.Add(r.every)
			} else {
				t = now.Add(r.every)
			}
		}
		if !t.IsZero() && (first == nil || t.Before(*first)) {
			first = &t
		}
	}
	return first
}

func (c *chatServer) handleScheduleDo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		On   bool   `json:"on"` // of pause
	}
	if !c.read(w, r, &req) {
		return
	}
	reply := map[string]any{"status": "ok"}
	e, err := findIn(globalAgentDir(c.s.home), req.Name)
	if err == nil {
		switch r.PathValue("do") {
		case "pause":
			c.sched.change(e, func(a *schedAgent) { a.Paused = req.On })
			c.notify()
		case "run":
			reply["id"], err = c.begin(e, "", "", false, time.Now())
		default:
			writeError(w, http.StatusNotFound, "not found")
			return
		}
	}
	if err != nil {
		writeError(w, http.StatusConflict, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, reply)
}

// findIn is the name of an agent that has a file in dir.
func findIn(dir, name string) (string, error) {
	if agentNameRe.MatchString(name) {
		if _, err := os.Stat(filepath.Join(dir, name+".md")); err == nil {
			return name, nil
		}
	}
	return "", fmt.Errorf("there is no agent %q of your own", name)
}
