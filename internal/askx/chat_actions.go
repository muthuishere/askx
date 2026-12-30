package askx

import (
	"strings"
	"unicode"

	tn "github.com/muthuishere/toolnexus/golang"
)

// An answer may end with a few things to do, which the page shows as buttons:
//
//	```buttons
//	Close ctx-optimize (idle 3 h) | klark agent close ctx-optimize
//	Show me more
//	```
//
// A button sends a message. One with a command shows that command, and pressing it approves that
// command, once, for the run it starts: it says as much as the approval the agent would ask for.
type chatAction struct {
	Label   string `json:"label"`
	Command string `json:"command,omitempty"`
}

const (
	maxActions   = 8
	actionsFence = "```buttons"
)

// chatActions takes the buttons out of an answer.
func chatActions(text string) (string, []chatAction) {
	i := strings.LastIndex("\n"+text, "\n"+actionsFence+"\n")
	if i < 0 {
		return text, nil
	}
	block, after, closed := strings.Cut(text[i+len(actionsFence):], "\n```")
	if !closed {
		return text[:i], nil // still being written
	}
	var as []chatAction
	for _, l := range strings.Split(block, "\n") {
		label, cmd, _ := strings.Cut(l, "|")
		a := chatAction{Label: firstLine(strings.TrimSpace(label), 120), Command: strings.TrimSpace(cmd)}
		hidden := strings.IndexFunc(l, func(r rune) bool { return !unicode.IsPrint(r) && r != '\r' && r != '\t' }) >= 0
		if a.Label == "" || hidden || len(a.Command) > 500 || len(as) == maxActions { // what cannot be shown whole is not offered
			continue
		}
		as = append(as, a)
	}
	return strings.TrimSpace(text[:i] + strings.TrimPrefix(after, "\n")), as
}

// message is what the agent is told when the button is pressed.
func (a chatAction) message() string {
	if a.Command == "" {
		return a.Label
	}
	return a.Label + "\n\nRun exactly this, once: " + a.Command + "\nThen say what changed, and offer what is left."
}

// allowed says that the person has pressed the button of this very command. It counts once.
func (r *run) allowed(ev tn.BeforeToolEvent) bool {
	cmd, _ := ev.Args["command"].(string)
	wd, _ := ev.Args["workdir"].(string)
	r.mu.Lock()
	defer r.mu.Unlock()
	if ev.Name != "bash" || wd != "" || r.o.allow == "" || strings.TrimSpace(cmd) != r.o.allow {
		return false
	}
	r.o.allow = ""
	return true
}

func withoutActions(text string) string {
	text, _ = chatActions(text)
	return firstLine(text, 200)
}
