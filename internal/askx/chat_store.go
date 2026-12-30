package askx

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// What the chat page keeps: $ASKX_HOME/chats/ID/chat.json, and beside it the files its
// answers made. The askx session chat-ID is what the model remembers; this is what the person sees,
// so a failed turn, which leaves no trace in the session, is still here.

// How a turn stands.
const (
	turnWorking     = "working"
	turnDone        = "done"
	turnWaiting     = "waiting"     // needs an approval
	turnFailed      = "failed"      // a model, endpoint, tool or config problem
	turnDenied      = "denied"      // the policy refused a call
	turnLimit       = "limit"       // a budget, depth or turn limit
	turnStopped     = "stopped"     // the person stopped it
	turnInterrupted = "interrupted" // askx itself ended while it ran
)

type chatStep struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name"` // what the page calls it; "" is something the model said between steps
	Detail string `json:"detail"`
	State  string `json:"state"` // working | ok | failed | denied | waiting | declined | ""
}

// chatLeg is a stretch of a turn: the whole of it, or what came before or after an approval.
type chatLeg struct {
	Note  string     `json:"note,omitempty"` // how the request before it was answered
	Steps []chatStep `json:"steps,omitempty"`
	Text  string     `json:"text,omitempty"`
	Files []chatFile `json:"files,omitempty"`
	More  int        `json:"more,omitempty"` // files that were too many to show
}

type chatTurn struct {
	ID    int        `json:"id"`
	Seq   int64      `json:"seq"` // the conversation's count when the turn last changed
	At    time.Time  `json:"at"`
	Text  string     `json:"text"`
	Allow string     `json:"allow,omitempty"` // the command that its button approved
	Files []chatFile `json:"files,omitempty"` // what the person attached
	Image bool       `json:"image,omitempty"` // /image, a direct image call
	State string     `json:"state"`
	Legs  []chatLeg  `json:"legs"`

	Request *PendingRequest `json:"request,omitempty"`
	Expires string          `json:"expires,omitempty"`
	Hidden  bool            `json:"hidden,omitempty"` // a part of the request looks like a secret and is not shown

	Error   string          `json:"error,omitempty"`
	AskHint bool            `json:"ask_hint,omitempty"` // the config refuses where it could ask
	Changed []string        `json:"changed,omitempty"`
	Council []CouncilAnswer `json:"council,omitempty"`
	Profile string          `json:"profile,omitempty"`
	Model   string          `json:"model,omitempty"`
	Usage   Usage           `json:"usage"`
	USD     float64         `json:"usd"`
	Priced  bool            `json:"priced"`
	Ms      int64           `json:"ms"`

	Branched   bool     `json:"branched,omitempty"`    // copied from another conversation, which counts its cost
	By         string   `json:"by,omitempty"`          // the agent or profile that answers
	Kind       string   `json:"kind,omitempty"`        // agent | profile
	Alone      bool     `json:"alone,omitempty"`       // it keeps no memory: it saw this message only
	Makes      string   `json:"makes,omitempty"`       // image | video: a direct generation, not an answer
	Runs       runsOn   `json:"runs"`                  // what answered it
	MemberRuns []runsOn `json:"member_runs,omitempty"` // and the members of its council, in order
	From       int      `json:"from"`                  // how many turns the session had before this one
	Step       int      `json:"step,omitempty"`        // the step of a scheduled run it is
	Remembered bool     `json:"remembered"`            // the session holds this turn
	stopping   bool
}

func (t *chatTurn) leg() *chatLeg { return &t.Legs[len(t.Legs)-1] }

// expired says that the request a turn waits for can no longer be approved.
func (t *chatTurn) expired(now time.Time) bool {
	return t.State == turnWaiting && (&pendingFile{ExpiresAt: t.Expires}).expired(now)
}

type chatRecord struct {
	Version int         `json:"version"`
	ID      string      `json:"id"`
	Title   string      `json:"title"`
	Kind    string      `json:"kind"` // agent | profile: who answers the next message
	Agent   string      `json:"agent"`
	Runs    runsOn      `json:"runs"`
	Event   string      `json:"event,omitempty"` // what began it, when nobody did
	Plan    *chatPlan   `json:"plan,omitempty"`  // the scheduled run it was begun for
	Created time.Time   `json:"created"`
	Updated time.Time   `json:"updated"`
	Seq     int64       `json:"seq"`   // grows with every change
	Reset   int64       `json:"reset"` // the count at the last change that took a turn away
	NextID  int         `json:"next_id"`
	Turns   []*chatTurn `json:"turns"`
	deleted bool
}

func (r *chatRecord) last() *chatTurn {
	if len(r.Turns) == 0 {
		return nil
	}
	return r.Turns[len(r.Turns)-1]
}

func (r *chatRecord) session() string { return "chat-" + r.ID }

// chatIDRe is an ID as newID makes it. An ID from a request is looked up in memory, and a directory
// is read only when its name is one.
var chatIDRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

func chatsDir(h string) string    { return filepath.Join(h, "chats") }
func chatDir(h, id string) string { return filepath.Join(chatsDir(h), id) }

func saveChat(h string, r *chatRecord) error {
	if r.deleted { // a request that came while it was being deleted must not bring it back
		return errChatDeleted
	}
	if err := os.MkdirAll(chatDir(h, r.ID), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(chatDir(h, r.ID), "chat.json"), b, 0o600)
}

// loadChats reads every conversation. A run that was working belongs to a server that is gone. One
// that waits for an approval still waits, unless the request was answered somewhere else.
func loadChats(h string, stderr io.Writer) map[string]*chatRecord {
	out := map[string]*chatRecord{}
	dirs, _ := os.ReadDir(chatsDir(h))
	for _, d := range dirs {
		if !chatIDRe.MatchString(d.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(chatDir(h, d.Name()), "chat.json"))
		var r chatRecord
		if err == nil {
			err = json.Unmarshal(b, &r)
		}
		if err == nil && (r.ID != d.Name() || r.Version != 1) {
			err = fmt.Errorf("not a conversation this version of askx can read")
		}
		if err != nil {
			fmt.Fprintf(stderr, "askx: chat: conversation %s was left out: %v\n", d.Name(), err)
			continue
		}
		for _, t := range r.Turns { // from before a conversation could change its agent
			t.By, t.Kind = firstNonEmpty(t.By, r.Agent), firstNonEmpty(t.Kind, r.Kind)
		}
		if t := r.last(); t != nil {
			waits := func(p *pendingFile) bool { return p != nil && t.Request != nil && p.Request.ID == t.Request.ID }
			switch t.State {
			case turnWorking:
				t.State, t.stopping = turnInterrupted, false
				endSteps(t.leg())
				if p, _ := readPending(h, r.session()); waits(p) {
					t.State = turnWaiting // an answer was being carried out: it can be given again
					t.Request, t.Hidden = p.whole(), p.hides()
				}
			case turnWaiting:
				if p, err := readPending(h, r.session()); waits(p) {
					t.Request, t.Hidden = p.whole(), p.hides() // an older askx may have cut it
				} else if err == nil {
					t.State, t.Request, t.Error = turnFailed, nil, "This request was answered outside this page."
				}
			}
		}
		out[r.ID] = &r
	}
	return out
}

// endSteps closes the steps that never reported a result.
func endSteps(l *chatLeg) {
	for i := range l.Steps {
		if l.Steps[i].State == turnWorking {
			l.Steps[i].State = turnStopped
		}
	}
}

// chatTitle is the first line of a message, cut.
func chatTitle(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 60 {
		s = strings.TrimSpace(string(r[:59])) + "…"
	}
	return s
}
