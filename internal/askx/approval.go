package askx

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// Approval (spec section 9). Under approve: ask a tool call that needs approval is not run. The
// before-tool hook raises a request instead, and the request is answered one of two ways:
//
//   - inline, by someone who is there: the terminal, or the caller's OnApproval;
//   - by stopping: the run ends with exit 7, the request goes into the pending file of its
//     session, and askx session approve or decline continues it later, in another process.

// Approver answers one approval request inline. ok approves it; reason is why not, when it does
// not.
type Approver func(req PendingRequest) (ok bool, reason string)

// the words an audit record uses for how a request was answered, and by whom
const (
	answerApproved = "approved"
	answerDeclined = "declined"
	answerExpired  = "expired"

	byTerminal = "terminal"
	byCallback = "callback"
	bySession  = "session"
)

// pendingSuffix ends the name of the file a stopped run leaves: sessions/NAME.pending.json.
const pendingSuffix = ".pending"

// pendingFile is sessions/NAME.pending.json (spec section 16.9): a stopped run and what it needs
// to be continued by another process.
type pendingFile struct {
	// the request as it was raised: the arguments are the real ones, which the approved call is
	// run with. Everything askx prints or sends out of the process shows a redacted copy.
	Request   PendingRequest `json:"request"`
	CallID    string         `json:"call_id"`
	ExpiresAt string         `json:"expires_at"`
	RunID     string         `json:"run_id"`
	Profile   string         `json:"profile"`
	Agent     string         `json:"agent"`

	// what the run was, so that the continued run is the same one
	ParentID string `json:"parent_id"`
	Depth    int    `json:"depth"`
	Approve  string `json:"approve"`
	Model    string `json:"model"`
	Workdir  string `json:"workdir"`
	System   string `json:"system,omitempty"`
	Schema   string `json:"schema,omitempty"`
	Out      string `json:"out,omitempty"`

	// every result of the halted turn except the halted call's, by call ID
	TurnResults []turnResult `json:"turn_results"`
	// the halted call's own result, once an approval has run it: a continuation that fails after
	// that is retried without running the call a second time
	Result *turnResult `json:"result,omitempty"`
}

// turnResult is one tool result of a turn, as ToolNexus takes it back on a resume.
type turnResult struct {
	ID      string `json:"id"`
	Output  string `json:"output"`
	IsError bool   `json:"isError"`
}

func pendingPath(home, session string) string {
	return filepath.Join(sessionDir(home), session+pendingSuffix+".json")
}

// checkSessionName refuses a session name that would collide with the pending file of another
// session, or that the store would list as a conversation of its own.
func checkSessionName(name string) error {
	if strings.HasSuffix(name, pendingSuffix) {
		return fmt.Errorf("a session name cannot end in %q: sessions/NAME%s.json is where a run waiting for approval is kept", pendingSuffix, pendingSuffix)
	}
	return nil
}

// readPending returns the pending file of a session, or nil when it has none.
func readPending(home, session string) (*pendingFile, error) {
	b, err := os.ReadFile(pendingPath(home, session))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pending file of session %s: %v", session, err)
	}
	var p pendingFile
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("pending file of session %s is not readable: %v (askx session delete %s clears it)", session, err, session)
	}
	if p.Request.ID == "" || p.CallID == "" || p.RunID == "" {
		return nil, fmt.Errorf("pending file of session %s is incomplete (askx session delete %s clears it)", session, session)
	}
	return &p, nil
}

// writePending stores the pending file whole or not at all, readable by its owner only.
func writePending(home, session string, p *pendingFile) error {
	dir := sessionDir(home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+session+".pending-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(b)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(name, 0o600)
	}
	if werr == nil {
		werr = os.Rename(name, pendingPath(home, session))
	}
	if werr != nil {
		os.Remove(name)
		return werr
	}
	return nil
}

func deletePending(home, session string) { os.Remove(pendingPath(home, session)) }

// expiry is when the request stops being answerable.
func (p *pendingFile) expiry() (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, p.ExpiresAt)
	return t, err == nil
}

func (p *pendingFile) expired(now time.Time) bool {
	t, ok := p.expiry()
	return ok && now.After(t)
}

// view is the request as it may leave the process: arguments redacted and cut. The file keeps
// the real ones.
func (p *pendingFile) view() *PendingRequest {
	v := p.Request
	v.Data = viewData(v.Data, redactCommand)
	v.Partial = p.partial()
	return &v
}

// partial says whether view leaves a part out: it is hidden, or cut. An approval by the ID alone would be
// of something nobody was shown.
func (p *pendingFile) partial() bool { return changesArgs(p.Request.Data, redactCommand) }

// whole is the request for a person who decides on it: secrets are hidden and nothing is cut.
func (p *pendingFile) whole() *PendingRequest {
	v := p.Request
	v.Data = viewData(v.Data, hideSecrets)
	return &v
}

// hides says whether whole leaves a part out. What is hidden runs all the same, and a value that looks
// like a secret can hold a command (API_KEY=x;rm) or name one, so nobody approves it unseen.
func (p *pendingFile) hides() bool { return hidesPart(p.Request.Data) }

func hidesPart(data map[string]any) bool { return changesArgs(data, hideSecrets) }

func changesArgs(data map[string]any, show func(string) string) bool {
	return !reflect.DeepEqual(viewData(data, show)["arguments"], data["arguments"])
}

// seen stands for the arguments as they are. Whoever was shown them has it, and an approval of a request
// with a hidden part has to bring it.
func (p *pendingFile) seen() string {
	b, _ := json.Marshal(p.Request.Data["arguments"])
	sum := sha256.Sum256(append([]byte(p.Request.ID+"\n"), b...))
	return hex.EncodeToString(sum[:])
}

// viewData copies a request's data with each text among the arguments of the call passed through
// show, so a request can be printed, streamed or handed to a callback.
func viewData(data map[string]any, show func(string) string) map[string]any {
	if data == nil {
		return nil
	}
	out := make(map[string]any, len(data))
	for k, v := range data {
		out[k] = v
	}
	if args, ok := data["arguments"].(map[string]any); ok {
		cp := make(map[string]any, len(args))
		for k, v := range args {
			if s, ok := v.(string); ok {
				cp[k] = show(s)
				continue
			}
			cp[k] = v
		}
		out["arguments"] = cp
	}
	return out
}

// requestView is the request as it leaves the process, from a ToolNexus request.
func requestView(req tn.Request) *PendingRequest {
	return &PendingRequest{ID: req.ID, Kind: req.Kind, Prompt: req.Prompt, Data: viewData(req.Data, redactCommand),
		Partial: changesArgs(req.Data, redactCommand)}
}

// howToAnswer is what a person types to answer a request that waits in a session.
func howToAnswer(session string, p *PendingRequest) string {
	if p.Partial {
		return fmt.Sprintf("a part of it is hidden or cut here, so look at all of it first: askx session approve %s %s --show, or askx session decline %s %s [REASON]", session, p.ID, session, p.ID)
	}
	return fmt.Sprintf("askx session approve %s %s, or askx session decline %s %s [REASON]", session, p.ID, session, p.ID)
}

// askedCall is a tool call the policy asked about: the request raised for it and, once it is
// known, how it was answered.
type askedCall struct {
	callID string
	tool   string
	args   map[string]any
	reason string
	req    tn.Request
	answer string // approved | declined | expired, empty until answered
	by     string
}

// the text a call that needs approval gets in a turn that another call halted
const notRunText = "not run: this call needs its own approval; call it again if it is still wanted"

// promptFor is the text of a request for a call: Approve the call to bash? (why).
func promptFor(tool, why string) string {
	if why == "" {
		return "Approve the call to " + tool + "?"
	}
	return "Approve the call to " + tool + "? (" + why + ")"
}
