package askx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A run belongs to the server, not to the request that started it: closing the page does not end
// it, and any page that opens the conversation follows it. A conversation has one run at a time.

type chatConv struct {
	mu     sync.Mutex
	rec    *chatRecord
	cancel context.CancelFunc // of the run that is working
}

var (
	errChatBusy    = errors.New("this conversation is still working on the last message")
	errChatWaiting = errors.New("approve or decline first: this conversation waits for your answer")
	errChatDeleted = errors.New("this conversation was deleted")
)

// changed marks a turn as changed. The caller holds mu.
func (v *chatConv) changed(t *chatTurn) {
	v.rec.Seq++
	t.Seq = v.rec.Seq
}

// sessionTurns is how many turns the session of a conversation holds.
func sessionTurns(h, session string) int {
	msgs, _, err := SessionMessages(h, session)
	if err != nil || len(msgs) == 0 {
		return 0
	}
	return msgs[len(msgs)-1].Turn
}

// target is what a conversation talks to, looked up again for each message: the config or an agent
// file may have changed.
type chatTarget struct {
	streams bool   // text can arrive as it is written
	council bool   // several models answer, and there is no memory between messages
	claude  bool   // it speaks the Anthropic API
	makes   string // image | video: each message makes one, and there is no memory either
	label   string // how it behaves, in words
	warn    bool   // it can act without asking
	asks    bool   // it would ask under approve: ask
	free    bool   // it uses tools of its own, which askx cannot hold to asking
	runs    runsOn // what its first profile runs on

	result string // image | video: what comes out, made directly or by the tool of a text agent
	start  bool   // a video can start with a picture
	sees   bool   // pictures can go into a message
	reads  bool   // and PDFs
	opens  bool   // it can open a file by its path
}

// alone says that it sees one message at a time and remembers none.
func (t chatTarget) alone() bool { return t.council || t.makes != "" }

func (s *server) chatTarget(cfg *Config, a *Agent, profile string) chatTarget {
	t := chatTarget{streams: true, sees: true, reads: true}
	tools, name := "", profile
	if a != nil {
		t.council = len(a.Ask) > 0
		tools, name = a.Tools, profileOfAgent(cfg, a)
		t.result = a.makes()
		if t.council && tools == "" {
			tools = ToolsNone
		}
	}
	chain, err := resolveFallbackChain(cfg, name)
	if err != nil || len(chain) == 0 {
		return t
	}
	first := cfg.Profiles[chain[0]]
	if first.Does == DoesImage || first.Does == DoesVideo {
		t := makesTarget(first)
		t.runs = runsOf(first, s.env)
		return t
	}
	t.runs = runsOf(first, s.env)
	t.claude = backendOf(first, nil).Style == "anthropic"
	for _, n := range chain {
		if backendOf(cfg.Profiles[n], nil).Style == "cli" { // it answers in one piece and refuses a stream
			t.streams = false
		}
	}
	// the label is that of the loosest profile that may answer: a fallback or a member of a council counts
	acp, own, away := false, false, false
	for _, n := range append(s.memberProfiles(cfg, a), chain...) {
		p := cfg.Profiles[n]
		if p == nil {
			continue
		}
		b := backendOf(p, nil)
		away = away || b.Style == "devin" // it runs on their machine
		if b.Style == "devin" || b.Style == "acp" || b.Style == "cli" && !cliTakesImages(b) {
			t.sees, t.reads = false, false // it is told the path and opens the file itself
		} else if b.Style == "cli" && b.Preset == "codex" {
			t.reads = false
		}
		switch {
		case b.Style == "acp":
			acp = true
		case hasOwnTools(p, b):
			own = true
		}
	}
	tools = firstNonEmpty(tools, first.Tools, cfg.toolsMode())
	t.free = acp || own
	t.opens = !away && (tools != ToolsNone || acp || own)
	switch {
	case a.asksEvery() && !acp && !own:
		t.label = "Asks before every change"
		if tools == ToolsNone {
			t.label = "No tools"
		}
	case acp:
		t.label, t.warn = "Runs without asking", true
	case own:
		t.label, t.warn = "Follows its own settings", true
	case tools == ToolsNone:
		t.label = "No tools"
	case cfg.approveMode() == ApproveBypass:
		t.label, t.warn = "Runs without asking", true
	case tools != ToolsStandard:
		t.label, t.warn = "Runs commands without asking", true
	case cfg.approveMode() == ApproveAsk:
		t.label = "Asks first outside the folder"
	default:
		t.label, t.asks = "Refuses to leave the folder", true
	}
	if !t.streams {
		t.label += ". Answer arrives in one piece"
	}
	if t.council {
		n := len(a.Ask)
		t.label = fmt.Sprintf("%d models answer, then one settles it. Each message stands alone. %s", n, t.label)
	}
	return t
}

// makesTarget is a profile that makes an image or a video of each message.
func makesTarget(p *Profile) chatTarget {
	t := chatTarget{makes: p.Does, result: p.Does, start: startsWithPicture(p), warn: true}
	price := "can cost money"
	if u := ratesOf(p.Price).Unit; u > 0 {
		price = "costs about $" + strconv.FormatFloat(u, 'f', -1, 64)
		if p.Does == DoesVideo {
			price += " a second"
		}
	}
	t.label = fmt.Sprintf("Makes %s %s of each message, which %s. Each message stands alone", article(p.Does), p.Does, price)
	if p.Does == DoesVideo {
		t.label += ". It can take minutes"
	}
	return t
}

// memberProfiles are the profiles that the members of a council may be answered by.
func (s *server) memberProfiles(cfg *Config, a *Agent) []string {
	if a == nil {
		return nil
	}
	var out []string
	cwd, _ := os.Getwd()
	for _, m := range a.Ask {
		name := m
		if cfg.Profiles[m] == nil {
			e, err := findAgent(s.home, cwd, strings.TrimPrefix(m, "@"), s.env)
			if err != nil {
				continue
			}
			name = profileOfAgent(cfg, e.Agent)
		}
		if chain, err := resolveFallbackChain(cfg, name); err == nil {
			out = append(out, chain...)
		}
	}
	return out
}

// chatTargetFor finds the agent or profile a conversation names.
func (s *server) chatTargetFor(kind, name string) (chatTarget, error) {
	cfg, err := loadConfig(s.home)
	if err != nil {
		return chatTarget{}, err
	}
	if kind == "agent" {
		cwd, _ := os.Getwd()
		e, err := findAgent(s.home, cwd, name, s.env)
		if err == nil {
			err = checkAgent(cfg, e.Agent)
		}
		if err == nil && e.Agent.Does == DoesDecision {
			err = fmt.Errorf("agent %q makes decisions: it has no place in a conversation yet", name)
		}
		if err != nil {
			return chatTarget{}, err
		}
		return s.chatTarget(cfg, e.Agent, ""), nil
	}
	p := cfg.Profiles[name]
	if kind != "profile" || p == nil {
		return chatTarget{}, fmt.Errorf("there is no %s %q", firstNonEmpty(kind, "agent"), name)
	}
	if p.Does == DoesDecision {
		return chatTarget{}, fmt.Errorf("profile %q makes decisions: it has no place in a conversation yet", name)
	}
	return s.chatTarget(cfg, nil, name), nil
}

// send adds a message to a conversation and starts its run. A conversation has one agent or profile,
// the one it began with: talking to another is a new conversation.
func (c *chatServer) send(v *chatConv, text string, image bool, files []string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return c.sendLocked(v, text, image, "", files)
}

// press does what a button under the last answer says. The page names the button, never the command.
func (c *chatServer) press(v *chatConv, turn, action int) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	t := v.rec.last()
	if t == nil || t.ID != turn || t.State != turnDone {
		return errors.New("this button is not of the last answer any more")
	}
	_, acts := chatActions(t.leg().Text)
	if action < 0 || action >= len(acts) {
		return errors.New("there is no such button")
	}
	return c.sendLocked(v, acts[action].message(), false, acts[action].Command, nil)
}

// sendLocked adds a message and starts its run. allow is a command that was approved with it.
func (c *chatServer) sendLocked(v *chatConv, text string, image bool, allow string, files []string) (failed error) {
	var given []chatFile
	if v.rec.deleted {
		return errChatDeleted
	}
	if t := v.rec.last(); t != nil {
		switch t.State {
		case turnWorking:
			return errChatBusy
		case turnWaiting:
			return errChatWaiting
		}
	}
	kind, who := v.rec.Kind, v.rec.Agent
	tg, err := c.s.chatTargetFor(kind, who)
	if err != nil {
		return err
	}
	if len(files) > 0 {
		to, name := tg, who
		if image {
			to, name = chatTarget{makes: DoesImage}, "/image"
		}
		fs, undo, err := c.takeFiles(v, files)
		if err == nil {
			if _, _, err = to.given(name, fs, func(f chatFile) string { return f.Name }); err != nil {
				undo()
			}
		}
		if err != nil {
			return err
		}
		given = fs
		defer func() {
			if failed != nil {
				undo()
			} else {
				c.dropUploads(files)
			}
		}()
	}
	wasRuns := v.rec.Runs
	if !image {
		v.rec.Runs = tg.runs
	}
	v.rec.NextID++
	t := &chatTurn{By: who, Kind: kind, Alone: tg.alone(), Makes: tg.makes, Runs: tg.runs, From: sessionTurns(c.s.home, v.rec.session()), ID: v.rec.NextID, At: time.Now().UTC(), Text: text, Allow: allow, Files: given, Image: image, State: turnWorking, Step: v.rec.Plan.at(), Legs: []chatLeg{{}}}
	if image {
		t.Makes, t.Runs = DoesImage, runsOn{} // the image profile answers, not the agent: known when it has
	}
	v.rec.Turns = append(v.rec.Turns, t)
	err = c.launch(v, t, func(ctx context.Context) *Result {
		if t.Makes != "" {
			return c.runMedia(ctx, v, t)
		}
		return c.runText(ctx, v, t)
	})
	if err != nil {
		v.rec.Turns = v.rec.Turns[:len(v.rec.Turns)-1]
		v.rec.Runs = wasRuns
	}
	return err
}

// launch saves the conversation and runs call for turn t on the server's own context. The caller
// holds v.mu and has checked that nothing else runs in the conversation.
func (c *chatServer) launch(v *chatConv, t *chatTurn, call func(context.Context) *Result) error {
	v.changed(t)
	v.rec.Updated = time.Now().UTC()
	if err := saveChat(c.s.home, v.rec); err != nil {
		return fmt.Errorf("the conversation could not be saved: %v", err)
	}
	c.mu.Lock()
	if c.closing {
		c.mu.Unlock()
		return errors.New("askx is stopping")
	}
	c.runs.Add(1)
	c.mu.Unlock()
	ctx, cancel := context.WithCancel(c.ctx)
	v.cancel = cancel
	go func() {
		defer c.runs.Done()
		defer cancel()
		var res *Result
		func() {
			defer func() {
				if p := recover(); p != nil { // a bug in one run must not end the server and the other runs
					res = earlyResult(DoesText, ExitError, "askx failed: %v", p)
				}
			}()
			res = call(ctx)
		}()
		c.finish(v, t, res)
	}()
	c.notify()
	return nil
}

func (c *chatServer) runText(ctx context.Context, v *chatConv, t *chatTurn) *Result {
	v.mu.Lock()
	kind, name, session := t.Kind, t.By, v.rec.session()
	left, _ := v.rec.Plan.left(v.rec.Turns)
	v.mu.Unlock()
	tg, err := c.s.chatTargetFor(kind, name)
	if err != nil {
		return earlyResult(DoesText, ExitConfig, "%v", err)
	}
	path := func(f chatFile) string { return filepath.Join(chatDir(c.s.home, v.rec.ID), f.Name) }
	into, note, err := tg.given(name, t.Files, path)
	if err != nil {
		return earlyResult(DoesText, ExitConfig, "%v", err)
	}
	req := askRequest{Prompt: t.Text + note, allow: t.Allow, left: left, attached: into, attachDir: chatDir(c.s.home, v.rec.ID)}
	if kind == "agent" {
		req.Agent = name
	} else {
		req.Profile = name
	}
	if !tg.alone() { // a council takes no session
		req.Session = session
		v.mu.Lock()
		err := fitSession(c.s.home, session, tg.claude, v.rec.Turns)
		t.From = sessionTurns(c.s.home, session)
		v.mu.Unlock()
		if err != nil {
			return earlyResult(DoesText, ExitIO, "the agent's memory could not be read: %v", err)
		}
	}
	stream := tg.streams
	for _, f := range into {
		if _, media := isMultimodalFile(f); media {
			stream = false // a message with a picture in it is answered in one piece
		}
	}
	return c.s.ask(ctx, req, c.events(v, t, stream))
}

// runMedia makes one image or video: with the agent or profile that was asked, or with the default
// image profile for /image. It is the direct call of a terminal, with the same budget and the same
// rules. The page never names the file.
func (c *chatServer) runMedia(ctx context.Context, v *chatConv, t *chatTurn) *Result {
	cfg, err := loadConfig(c.s.home)
	if err != nil {
		return earlyResult(t.Makes, ExitConfig, "%v", err)
	}
	o, early := c.s.callOptsFor(t.Makes, nil, nil, nil)
	if early != nil {
		return early
	}
	o.prompt = t.Text
	for _, f := range t.Files { // the picture a video starts with
		o.files = append(o.files, filepath.Join(chatDir(c.s.home, v.rec.ID), f.Name))
	}
	switch {
	case t.Image && cfg.Defaults.Image == "":
		return earlyResult(DoesImage, ExitConfig, "%s", noImageProfile)
	case t.Image:
		o.profile = cfg.Defaults.Image
	case t.Kind == "agent":
		o.agent = t.By
	default:
		o.profile = t.By
	}
	ext := map[string]string{DoesImage: ".png", DoesVideo: ".mp4"}[t.Makes]
	o.out = filepath.Join(c.s.home, "media", chatMedia+newID(), fileNameOf(t.Text, t.Makes)+ext)
	return c.s.run(ctx, &o)
}

// chatMedia begins the name of a directory that holds what a message of the page made, until it is
// moved into the conversation.
const chatMedia = "chat-"

// fileNameOf is a file name from the first words of a message.
func fileNameOf(text, or string) string {
	words := strings.FieldsFunc(strings.ToLower(text), func(c rune) bool { return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') })
	name := ""
	for _, w := range words {
		if len(name)+len(w) > 40 {
			break
		}
		name = strings.TrimPrefix(name+"-"+w, "-")
	}
	return firstNonEmpty(name, or)
}

const noImageProfile = "there is no default image profile. Add one in a terminal: askx profile add NAME --does image --provider PROVIDER"

var (
	errAskGone   = errors.New("this conversation does not wait for that request any more")
	errAskLong   = errors.New("this request is too long to show, so it can only be declined")
	errAskHidden = errors.New("a part of this request is hidden because it looks like a secret: show all of it first, then approve")
)

// showAll is the request a conversation waits for with nothing hidden, for the person who decides on it.
func (c *chatServer) showAll(v *chatConv, requestID string) (args [][2]string, seen string, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if t := v.rec.last(); t == nil || t.State != turnWaiting || t.Request == nil || t.Request.ID != requestID {
		return nil, "", errAskGone
	}
	p, err := readPending(c.s.home, v.rec.session())
	if err != nil {
		return nil, "", err
	}
	if p == nil || p.Request.ID != requestID {
		return nil, "", errAskGone
	}
	a := askViewOf(&p.Request, "")
	if a.Cut {
		return nil, "", errAskLong
	}
	return a.Args, p.seen(), nil
}

// answer approves or declines the request a conversation waits for and carries its run on. seen is what
// showAll gave, which an approval needs when a part of the request is hidden.
func (c *chatServer) answer(v *chatConv, requestID string, approve bool, seen, reason string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	t := v.rec.last()
	if t == nil || t.State != turnWaiting || t.Request == nil || t.Request.ID != requestID {
		return errAskGone
	}
	var bring string
	if approve {
		p, err := readPending(c.s.home, v.rec.session()) // what would run, not the copy that is shown
		switch {
		case err != nil:
			return err
		case askViewOf(t.Request, "").Cut || p != nil && askViewOf(&p.Request, "").Cut:
			return errAskLong
		case p != nil && p.hides() && seen != p.seen():
			return errAskHidden
		}
		if p != nil {
			bring = p.seen() // the page has shown all of it
		}
	}
	if approve && t.expired(time.Now()) {
		return errors.New("this request has expired and can only be declined: nothing was run. Ask again to get a new one")
	}
	tg, err := c.s.chatTargetFor(t.Kind, t.By)
	if err != nil {
		return err
	}
	cfg, err := loadConfig(c.s.home)
	if err != nil {
		return err
	}
	note := "You declined: "
	if approve {
		note = "You approved: "
	}
	note += requestLine(t.Request)
	if !approve && reason != "" {
		note += " (" + reason + ")"
	}
	t.State, t.Error, t.stopping = turnWorking, "", false
	t.Legs = append(t.Legs, chatLeg{Note: note})
	session := v.rec.session()
	left, _ := v.rec.Plan.left(v.rec.Turns)
	c.answered(v.rec, requestID, approve)
	err = c.launch(v, t, func(ctx context.Context) *Result {
		o, early := c.s.callOptsFor(DoesText, nil, nil, c.events(v, t, tg.streams))
		if early != nil {
			return early
		}
		o.session, o.attachDir, o.left = session, chatDir(c.s.home, v.rec.ID), left
		return (&Client{base: o, cfg: cfg}).resumeCall(ctx, &o, &resumeState{session: session, requestID: requestID, approve: approve, seen: bring, reason: reason})
	})
	if err != nil {
		t.State, t.Legs = turnWaiting, t.Legs[:len(t.Legs)-1]
		if v.rec.Plan.going() {
			c.setRun(v.rec, runWaiting, "")
		}
	}
	return err
}

// stop ends the run that is working.
func (c *chatServer) stop(v *chatConv) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	t := v.rec.last()
	if t == nil || t.State != turnWorking {
		return errors.New("nothing is running in this conversation")
	}
	t.stopping = true
	v.changed(t)
	v.cancel()
	c.notify()
	return nil
}

// undo takes the last message and its answer out of the conversation and out of what the model
// remembers. Files that were changed stay changed.
func (c *chatServer) undo(v *chatConv) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	t := v.rec.last()
	if t == nil {
		return errors.New("there is nothing to undo")
	}
	if t.State == turnWorking {
		return errChatBusy
	}
	session := v.rec.session()
	if t.Remembered || t.State == turnWaiting {
		var refs []string
		for n := t.From + 1; n <= sessionTurns(c.s.home, session); n++ {
			refs = append(refs, fmt.Sprint(n))
		}
		if len(refs) > 0 {
			if _, err := SessionDrop(c.s.home, session, refs, true); err != nil {
				return fmt.Errorf("the agent's memory could not be changed: %v", err)
			}
		}
		if t.State == turnWaiting {
			deletePending(c.s.home, session)
		}
	}
	v.rec.Turns = v.rec.Turns[:len(v.rec.Turns)-1]
	v.rec.Seq++
	v.rec.Reset = v.rec.Seq
	v.rec.Updated = time.Now().UTC()
	for _, f := range t.Files {
		os.Remove(filepath.Join(chatDir(c.s.home, v.rec.ID), f.Name))
	}
	for _, l := range t.Legs {
		for _, f := range l.Files {
			if f.Path == "" { // the copy, never the file itself
				os.Remove(filepath.Join(chatDir(c.s.home, v.rec.ID), f.Name))
			}
		}
	}
	if v.rec.Plan.going() { // it waited, and now there is nothing to answer
		c.setRun(v.rec, runBlocked, "")
	}
	c.notify()
	return saveChat(c.s.home, v.rec)
}

// remove deletes a conversation: what the page shows, the files kept with it and its session, with the
// backups that undo made of it. The files a run made in the folder stay, and so does the history that
// the program of an agent may keep itself.
func (c *chatServer) remove(v *chatConv) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if t := v.rec.last(); t != nil && t.State == turnWorking {
		return errors.New("stop the run first: this conversation is still working")
	}
	if err := os.RemoveAll(chatDir(c.s.home, v.rec.ID)); err != nil {
		return fmt.Errorf("the conversation could not be deleted: %v", err)
	}
	v.rec.deleted = true
	if v.rec.Plan.going() { // it waited, and now nobody can answer
		c.setRun(v.rec, runStopped, "Its conversation was deleted.")
	}
	c.mu.Lock()
	delete(c.convs, v.rec.ID)
	c.mu.Unlock()
	c.notify()
	deletePending(c.s.home, v.rec.session())
	st, err := openStore(c.s.home)
	if err == nil {
		err = st.Delete(v.rec.session()) // one that never had a session is no error
	}
	err = errors.Join(err, os.RemoveAll(metaPath(c.s.home, v.rec.session())), os.RemoveAll(backupDir(c.s.home, v.rec.session())))
	if err != nil {
		return fmt.Errorf("the conversation is deleted, but not all of its memory: %v", err)
	}
	return nil
}

// branch copies a conversation up to a turn into a new one. The memory is copied too, so both go on
// from there on their own. Whoever gave that answer goes on with it.
func (c *chatServer) branch(v *chatConv, turn int) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	at := -1
	for i, t := range v.rec.Turns {
		if t.ID == turn || turn == 0 {
			at = i
		}
	}
	if at < 0 {
		return "", errors.New("that message is not in this conversation")
	}
	switch v.rec.Turns[at].State {
	case turnWorking:
		return "", errChatBusy
	case turnWaiting:
		return "", errChatWaiting
	}
	kind, name := v.rec.Kind, v.rec.Agent
	if t := v.rec.Turns[at]; !t.Alone && !t.Image {
		kind, name = t.Kind, t.By
	}
	tg, err := c.s.chatTargetFor(kind, name)
	if err != nil {
		return "", err
	}
	if tg.alone() {
		return "", fmt.Errorf("%s remembers nothing, so there is nothing to go on from", name)
	}
	now := time.Now().UTC()
	title := chatTitle("Branch: " + strings.TrimPrefix(v.rec.Title, "Branch: "))
	n := &chatRecord{Version: 1, ID: newID(), Title: title, Kind: kind, Agent: name, Runs: tg.runs, Created: now, Updated: now, Seq: 1, NextID: v.rec.NextID}
	b, err := json.Marshal(v.rec.Turns[:at+1])
	if err == nil {
		err = json.Unmarshal(b, &n.Turns)
	}
	if err != nil {
		return "", err
	}
	remembered := false
	for _, t := range n.Turns {
		t.Seq, t.Branched = n.Seq, true
		remembered = remembered || t.Remembered
	}
	if !remembered {
		return "", errors.New("the agent remembers nothing of this conversation yet, so there is nothing to go on from")
	}
	upTo := sessionTurns(c.s.home, v.rec.session())
	if at+1 < len(v.rec.Turns) {
		upTo = v.rec.Turns[at+1].From
	}
	undo := func(err error) (string, error) {
		if st, err := openStore(c.s.home); err == nil {
			st.Delete(n.session())
		}
		os.RemoveAll(chatDir(c.s.home, n.ID))
		return "", err
	}
	if _, err := SessionBranch(c.s.home, v.rec.session(), n.session(), fmt.Sprint(upTo)); err != nil {
		return undo(fmt.Errorf("the agent's memory could not be copied: %v", err))
	}
	if err := os.MkdirAll(chatDir(c.s.home, n.ID), 0o700); err != nil {
		return undo(err)
	}
	for _, t := range n.Turns {
		for _, f := range t.Files {
			if err := copyFile(filepath.Join(chatDir(c.s.home, v.rec.ID), f.Name), filepath.Join(chatDir(c.s.home, n.ID), f.Name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return undo(err)
			}
		}
		for _, l := range t.Legs {
			for _, f := range l.Files {
				if f.Path != "" { // it was not copied: both refer to it
					continue
				}
				err := copyFile(filepath.Join(chatDir(c.s.home, v.rec.ID), f.Name), filepath.Join(chatDir(c.s.home, n.ID), f.Name))
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				if err != nil {
					return undo(err)
				}
			}
		}
	}
	if err := saveChat(c.s.home, n); err != nil {
		return undo(err)
	}
	c.mu.Lock()
	c.convs[n.ID] = &chatConv{rec: n}
	c.mu.Unlock()
	c.notify()
	return n.ID, nil
}

// events follows a run into its turn. It is nil for a run that cannot stream.
func (c *chatServer) events(v *chatConv, t *chatTurn, streams bool) func(StreamEvent) {
	if !streams {
		return nil
	}
	return func(ev StreamEvent) {
		v.mu.Lock()
		defer v.mu.Unlock()
		l := t.leg()
		switch ev.Type {
		case "text":
			l.Text += ev.Delta
		case "tool_call":
			if s := strings.TrimSpace(l.Text); s != "" { // said on the way, not the answer
				l.Steps = append(l.Steps, chatStep{Detail: s})
			}
			l.Text = ""
			l.Steps = append(l.Steps, chatStep{ID: ev.ID, Name: stepName(ev.Name), Detail: stepDetail(ev.Args), State: turnWorking})
		case "tool_result":
			for i := len(l.Steps) - 1; i >= 0; i-- {
				if s := &l.Steps[i]; s.ID == ev.ID && s.State == turnWorking {
					s.State = "ok"
					if ev.OK != nil && !*ev.OK {
						s.State = "failed"
					}
					break
				}
			}
		case "denied":
			for i := len(l.Steps) - 1; i >= 0; i-- {
				if s := &l.Steps[i]; s.Name == stepName(ev.Tool) && s.State == turnWorking {
					s.State = "denied"
					break
				}
			}
		default: // the end of the run is its result (finish)
			return
		}
		v.changed(t)
		c.notify()
	}
}

// settleDenied marks the step a run was refused for. The refusal ends the run, so its event may not
// arrive; the result always has it.
func settleDenied(l *chatLeg, res *Result) {
	name := ""
	for _, tc := range res.ToolCalls {
		if tc.Decision == "deny" {
			name = stepName(tc.Name)
		}
	}
	at := -1
	for i, s := range l.Steps {
		if s.State == "denied" {
			return
		}
		if (s.State == turnWorking || s.State == "failed") && (name == "" || s.Name == name) {
			at = i
		}
	}
	if at >= 0 {
		l.Steps[at].State = "denied"
	}
}

// finish records how a run ended.
func (c *chatServer) finish(v *chatConv, t *chatTurn, res *Result) {
	h := c.s.home
	v.mu.Lock()
	next := 1
	for _, o := range v.rec.Turns {
		for _, g := range o.Legs {
			next += len(g.Files)
		}
	}
	v.mu.Unlock()
	files, more := keepFiles(h, v.rec.ID, res.Files, res.FilesUnsure, next) // nothing else adds a file while the run is not over

	v.mu.Lock()
	defer v.mu.Unlock()
	session := v.rec.session()
	pend, _ := readPending(h, session)
	l := t.leg()

	if len(l.Steps) == 0 { // it did not stream: the steps are in the result
		for _, tc := range res.ToolCalls {
			l.Steps = append(l.Steps, resultStep(tc))
		}
	}
	if res.ExitCode == ExitOK || res.ExitCode == ExitPending {
		if res.Answer != "" || res.ExitCode == ExitOK {
			l.Text = res.Answer
		}
	}
	if res.Pending != nil {
		for i := range l.Steps { // the step that stopped the run
			if s := &l.Steps[i]; s.State == turnWorking || s.State == "failed" && pend != nil && s.ID == pend.CallID {
				s.State = "waiting"
			}
		}
	}
	if res.ExitCode == ExitDenied {
		settleDenied(l, res)
	}
	endSteps(l)
	l.Files, l.More = append(l.Files, files...), more
	t.Changed = dedupe(append(t.Changed, outsideMedia(h, res.Files)...))
	if len(res.Council) > 0 {
		t.Council, t.MemberRuns = res.Council, nil
		for _, m := range res.Council {
			t.MemberRuns = append(t.MemberRuns, m.runs)
		}
	}
	if res.runs.Name != "" { // the profile that answered, which a fallback may have changed
		t.Runs = res.runs
	}
	t.Profile, t.Model = firstNonEmpty(res.Profile, t.Profile), firstNonEmpty(res.Model, t.Model)
	t.Usage.In += res.Usage.In
	t.Usage.Out += res.Usage.Out
	t.Usage.Cached += res.Usage.Cached
	t.Usage.Total += res.Usage.Total
	t.Usage.Estimated = t.Usage.Estimated || res.Usage.Estimated
	t.USD += res.USD
	t.Priced = t.Priced || res.USDSource != SourceNone && res.USDSource != ""
	t.Ms += res.DurationMs

	t.Request, t.Expires, t.Hidden, t.Error, t.AskHint = nil, "", false, "", false
	switch {
	case res.ExitCode == ExitOK:
		t.State = turnDone
	case res.ExitCode == ExitPending && res.Pending != nil:
		t.State, t.Request = turnWaiting, res.Pending
	case t.stopping:
		t.State = turnStopped
	case c.ctx.Err() != nil:
		t.State = turnInterrupted
	default:
		t.State = map[int]string{ExitDenied: turnDenied, ExitIncomplete: turnLimit}[res.ExitCode]
		if t.State == "" {
			t.State = turnFailed
		}
		t.Error = strings.TrimPrefix(res.Error, "policy denied: ")
	}
	if len(t.Legs) > 1 && t.State != turnDone && t.State != turnWaiting && pend != nil {
		// the run did not get past the answer: the request is still there and can be answered again
		if pend.Result == nil && len(l.Steps) == 0 && l.Text == "" { // it did not even use the answer
			t.Legs = t.Legs[:len(t.Legs)-1]
		}
		if t.State == turnStopped {
			t.Error = "You stopped it after your answer."
		} else if t.State == turnInterrupted {
			t.Error = "Askx was stopped after your answer."
		}
		t.State, t.Request = turnWaiting, pend.whole()
	}
	if pend != nil && t.State == turnWaiting {
		t.Request, t.Expires, t.Hidden = pend.whole(), pend.ExpiresAt, pend.hides()
	}
	if t.State == turnDenied {
		if tg, err := c.s.chatTargetFor(t.Kind, t.By); err == nil {
			t.AskHint = tg.asks && !tg.council
		}
	}
	t.stopping = false
	t.Remembered = !t.Image && !t.Alone && t.State != turnWaiting && sessionTurns(h, session) > t.From
	v.cancel = nil
	v.rec.Updated = time.Now().UTC()
	v.changed(t)
	if err := saveChat(h, v.rec); err != nil {
		fmt.Fprintln(c.s.stderr, "askx: chat: the conversation could not be saved:", err)
	}
	c.notify()
	if !c.advance(v, t) || c.watched() {
		return
	}
	if t.State == turnWaiting && t.Request != nil && c.desk != nil {
		c.askOnDesk(cardAsk{v.rec.ID, t.Request.ID})
	} else if c.tell != nil {
		if title, body := tellAbout(v.rec, t); title != "" {
			go c.tell(title, body, v.rec.ID)
		}
	}
}

// stepName is what the page calls a tool.
func stepName(tool string) string {
	switch tool {
	case "bash":
		return "Run"
	case "read":
		return "Read"
	case "write":
		return "Write"
	case "edit", "multiedit", "apply_patch", "notebook_edit":
		return "Edit"
	case "grep", "glob":
		return "Search"
	case "webfetch":
		return "Open"
	case toolImage:
		return "Image"
	case toolVideo:
		return "Video"
	}
	return firstNonEmpty(tool, "Tool")
}

// stepDetail is what a call was about, in one line, with obvious secrets redacted.
func stepDetail(args map[string]any) string {
	d := argPath(args)
	if d == "" {
		d = strings.Join(toolPaths(args), ", ")
	}
	for _, k := range []string{"command", "pattern", "query", "url", "prompt", "name", "description"} {
		if s, ok := args[k].(string); ok && d == "" {
			d = s
		}
	}
	return firstLine(redactCommand(d), 300)
}

func resultStep(tc ToolCall) chatStep {
	s := chatStep{Name: stepName(tc.Name), Detail: firstLine(firstNonEmpty(tc.Command, tc.Path), 300), State: "failed"}
	switch {
	case tc.Decision == actDeny:
		s.State = "denied"
	case tc.OK:
		s.State = "ok"
	case tc.Reason == "waiting for approval":
		s.State = "waiting"
	case strings.HasPrefix(tc.Reason, answerDeclined):
		s.State = "declined"
	}
	return s
}

// requestLine is a request in a few words: read ../prices.csv.
func requestLine(p *PendingRequest) string {
	tool, _ := p.Data["tool"].(string)
	args, _ := p.Data["arguments"].(map[string]any)
	return writtenOut(strings.TrimSpace(strings.ToLower(stepName(tool)) + " " + stepDetail(args)))
}
