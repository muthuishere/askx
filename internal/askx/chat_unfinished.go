package askx

import (
	"fmt"
	"path/filepath"
	"strings"
)

// A run that ends before its answer leaves nothing in the session, but what it did to files stays. So
// the next message begins with what the runs before it had done: the page has kept it.

// chatMaxTurns is how many turns of the tool loop a message of the chat page may take: someone is there
// to stop it, and the budget holds. Every other call has the 10 of ToolNexus.
const chatMaxTurns = 50

// maxTurns is the turn limit of a turn; 0 is that of ToolNexus. A conversation that began by itself has
// nobody in front of it until its second message. The caller holds mu.
func (v *chatConv) maxTurns(t *chatTurn) int {
	if v.rec.Event != "" && t == v.rec.Turns[0] && len(t.Legs) == 1 {
		return 0
	}
	return chatMaxTurns
}

// retold says that the next message tells the agent about this turn. A run that failed or was refused
// before it did anything is only left out, so that trying again is a clean start.
func (t *chatTurn) retold() bool {
	if t.Image || t.Alone {
		return false
	}
	switch t.State {
	case turnStopped, turnInterrupted, turnLimit:
		return true
	case turnFailed, turnDenied:
		for _, l := range t.Legs {
			if len(l.Steps) > 0 || l.Text != "" {
				return true
			}
		}
		return len(t.Changed) > 0
	}
	return false
}

// unfinished is what an agent is told of the runs that ended without an answer since its last one, or "".
// dir is where the conversation keeps its attached files.
func unfinished(turns []*chatTurn, dir string) string {
	from := len(turns)
	for from > 0 {
		t := turns[from-1]
		if !t.retold() && (t.State == turnDone || t.State == turnWaiting) && !t.Image && !t.Alone {
			break
		}
		from--
	}
	var told []*chatTurn
	for _, t := range turns[from:] {
		if t.retold() {
			told = append(told, t)
		}
	}
	if len(told) == 0 {
		return ""
	}
	const most = 3
	if len(told) > most {
		told = told[len(told)-most:]
	}
	var b strings.Builder
	b.WriteString("[A note from Askx. Your work on the message before this one ended early, so it may be missing from your memory. What you had done is still done: look at the files before you change them again.\n")
	for _, t := range told {
		fmt.Fprintf(&b, "\nThe message was: %s\n", cutRunes(t.Text, 2000))
		for _, f := range t.Files {
			fmt.Fprintf(&b, "Attached to it: %s\n", filepath.Join(dir, f.Name))
		}
		b.WriteString("How it ended: " + map[string]string{
			turnStopped: "the person stopped it", turnInterrupted: "Askx itself was stopped", turnLimit: "a limit stopped it",
			turnDenied: "a rule refused a call", turnFailed: "it failed"}[t.State])
		if t.Error != "" {
			b.WriteString(". " + cutRunes(firstLine(t.Error, 400), 400))
		}
		b.WriteString("\n")
		var steps []string
		text := ""
		for _, l := range t.Legs {
			for _, s := range l.Steps {
				if s.Name != "" {
					steps = append(steps, strings.TrimSpace(s.Name+" "+s.Detail)+": "+s.State)
				}
			}
			if l.Text != "" {
				text = l.Text
			}
		}
		if n := len(steps) - 40; n > 0 {
			steps = append([]string{fmt.Sprintf("(%d earlier steps)", n)}, steps[n:]...)
		}
		for _, s := range steps {
			b.WriteString("- " + s + "\n")
		}
		if len(t.Changed) > 0 {
			b.WriteString("Files that were changed: " + strings.Join(t.Changed, ", ") + "\n")
		}
		if text != "" {
			b.WriteString("You had written: " + cutRunes(text, 2000) + "\n")
		}
	}
	b.WriteString("The new message follows.]\n\n")
	return b.String()
}

// cutRunes is the first n characters of a text.
func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
