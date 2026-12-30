package askx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/muthuishere/aos/show"
)

// A question that comes while no page is in front of the person is asked on the desktop: a card of aos
// with Chat, Block and Allow once. The answer comes back in this process and goes the way of an answer
// on the page, which checks again. Only a press is an answer: a card that closes, runs out of time or
// does not open leaves the question on the page.

const (
	cardFor   = time.Minute            // how long a card stays
	cardArm   = time.Second            // Allow does not count before that; aos holds to it too
	cardGap   = time.Second            // between two cards, so a second click does not land on the next one
	cardLook  = 500 * time.Millisecond // how soon a card goes when its question is answered elsewhere
	cardLock  = 5 * time.Second        // how often a locked screen is looked at
	cardRunes = 4000                   // more than any card shows; aos leaves Allow out long before
)

const (
	cardChat  = "chat"
	cardBlock = "block"
	cardAllow = "allow"
)

// cardAsk is a request that a conversation waits for.
type cardAsk struct{ chat, request string }

// cardLine is the questions that wait for their card. aos shows any number at once; a person gets one.
type cardLine struct {
	mu   sync.Mutex // nothing else is locked under it
	asks []cardAsk
	busy bool
}

// desk is the desktop of the person. Without one, questions are notifications.
type desk struct {
	show   func(context.Context, show.Notice) (show.Answer, error)
	open   func(id string) error // the page, at a conversation
	locked func() (bool, error)
}

// askOnDesk puts a question in the line. The caller may hold the lock of the conversation.
func (c *chatServer) askOnDesk(a cardAsk) {
	c.cards.mu.Lock()
	defer c.cards.mu.Unlock()
	if slices.Contains(c.cards.asks, a) {
		return
	}
	c.cards.asks = append(c.cards.asks, a)
	if !c.cards.busy {
		c.cards.busy = true
		go c.showCards()
	}
}

func (c *chatServer) showCards() {
	for {
		c.cards.mu.Lock()
		if len(c.cards.asks) == 0 || c.ctx.Err() != nil {
			c.cards.asks, c.cards.busy = nil, false
			c.cards.mu.Unlock()
			return
		}
		a := c.cards.asks[0]
		c.cards.asks = c.cards.asks[1:]
		c.cards.mu.Unlock()
		if c.showCard(a) {
			c.pause(cardGap)
		}
	}
}

// pause waits, and says whether askx still runs.
func (c *chatServer) pause(d time.Duration) bool {
	select {
	case <-time.After(d):
		return true
	case <-c.ctx.Done():
		return false
	}
}

// asked is the request of a card as it is stored, or nil when nobody needs a card for it: it was answered
// or has expired, or a page is in front of the person and shows it.
func (c *chatServer) asked(a cardAsk) (v *chatConv, p *pendingFile, about string) {
	if c.watched() {
		return nil, nil, ""
	}
	if v = c.conv(a.chat); v == nil {
		return nil, nil, ""
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	t := v.rec.last()
	if v.rec.deleted || t == nil || t.State != turnWaiting || t.Request == nil || t.Request.ID != a.request || t.expired(time.Now()) {
		return nil, nil, ""
	}
	p, err := readPending(c.s.home, v.rec.session())
	if err != nil || p == nil || p.Request.ID != a.request {
		return nil, nil, ""
	}
	if r := v.rec.Plan; t.Step > 0 && len(r.Steps) > 1 {
		about = fmt.Sprintf("Step %d of %d. ", t.Step, len(r.Steps))
	}
	return v, p, about
}

// showCard asks one question and carries out the answer. shown is whether there was a card.
func (c *chatServer) showCard(a cardAsk) (shown bool) {
	for {
		if _, p, _ := c.asked(a); p == nil {
			return false
		}
		// its minute begins when it is shown, which nobody sees on a locked screen
		if locked, err := c.desk.locked(); err != nil || !locked {
			break
		}
		if !c.pause(cardLock) {
			return false
		}
	}
	v, p, about := c.asked(a)
	if p == nil {
		return false
	}
	n := cardOf(v.rec.Agent, about, p)
	ctx, cancel := context.WithCancel(c.ctx)
	defer cancel()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(cardLook):
				if _, p, _ := c.asked(a); p == nil {
					cancel()
				}
			}
		}
	}()
	ans, err := c.desk.show(ctx, n)
	gone := ctx.Err() != nil
	cancel()
	if err != nil {
		if gone {
			return true
		}
		fmt.Fprintln(c.s.stderr, "askx: chat: the question could not be shown on the desktop:", err)
		if _, p, _ := c.asked(a); p != nil && c.tell != nil {
			c.tell(v.rec.Agent+" needs your answer", requestLine(p.whole()), a.chat)
		}
		return false
	}
	switch ans.Answer {
	case cardChat:
		err = c.desk.open(a.chat)
	case cardBlock:
		err = c.answer(v, a.request, false, "", "")
	case cardAllow:
		if n.NeedsAll != cardAllow || ans.After < cardArm {
			break // it was not there to be pressed
		}
		// what is stored now has to be what the card showed
		if q, err := readPending(c.s.home, v.rec.session()); err != nil || q == nil || q.Request.ID != a.request || q.seen() != p.seen() {
			break
		}
		err = c.answer(v, a.request, true, "", "")
	}
	if err != nil && !errors.Is(err, errAskGone) {
		fmt.Fprintln(c.s.stderr, "askx: chat: the answer on the desktop did not get through:", err)
		if _, p, _ := c.asked(a); p != nil && c.tell != nil {
			c.tell("Your answer to "+v.rec.Agent+" did not get through", err.Error(), a.chat)
		}
	}
	return true
}

// cardOf is the card for a request. Allow is on it only when the card shows exactly what would run; aos
// takes it away as well when not all of it fits.
func cardOf(agent, about string, p *pendingFile) show.Notice {
	code, exact := cardCode(p)
	tool, _ := p.Request.Data["tool"].(string)
	n := show.Notice{
		Title:   agent + " wants to run this",
		Text:    about + "In " + homeShort(p.Workdir) + ".",
		Code:    code,
		Buttons: []show.Button{{ID: cardChat, Text: "Chat"}, {ID: cardBlock, Text: "Block", Warn: true}},
		Default: cardChat,
		Badge:   "A",
		Timeout: cardFor,
	}
	if tool != "bash" {
		n.Title = agent + " wants to use " + tool
	}
	if exact {
		n.Buttons = append(n.Buttons, show.Button{ID: cardAllow, Text: "Allow once"})
		n.Default, n.NeedsAll = cardAllow, cardAllow
	} else {
		n.Text += " This card cannot show it exactly as it is. To allow it, choose Chat."
	}
	return n
}

func homeShort(dir string) string {
	h, err := os.UserHomeDir()
	if rest, ok := strings.CutPrefix(dir, h); err == nil && ok && (rest == "" || rest[0] == '/' || rest[0] == '\\') {
		return "~" + rest
	}
	return dir
}

// cardCode is what a card shows of a request, and whether that is all of it with nothing changed.
func cardCode(p *pendingFile) (code string, exact bool) {
	a := askViewOf(p.whole(), "")
	exact = !p.hides() && !a.Cut && len(a.Args) > 0
	lines := make([]string, len(a.Args))
	for i, kv := range a.Args {
		lines[i] = kv[0] + ": " + kv[1]
		if len(a.Args) > 1 && strings.Contains(kv[1], "\n") { // its lines could pass for another argument
			exact = false
		}
	}
	code = strings.Join(lines, "\n")
	if tool, _ := p.Request.Data["tool"].(string); tool == "bash" && len(a.Args) == 1 && a.Args[0][0] == "command" {
		code = a.Args[0][1]
	}
	if r := []rune(code); len(r) > cardRunes {
		code, exact = string(r[:cardRunes])+"…", false
	}
	return code, exact && cardPlain(code)
}

// cardPlain says whether a card shows s as it is. aos writes out what its fonts do not have, such as Tamil,
// Arabic or an emoji, and what cannot be seen; it turns a tab into spaces; and a space at the end of a line
// is not seen. So only letters that every font has count.
func cardPlain(s string) bool {
	if strings.TrimSpace(s) == "" {
		return false
	}
	for _, r := range s {
		if r != '\n' && (r < ' ' || r > '~') && (r < 0xC0 || r > 0xFF) {
			return false
		}
	}
	for _, l := range strings.Split(s, "\n") {
		if strings.HasSuffix(l, " ") {
			return false
		}
	}
	return !strings.HasPrefix(s, "\n") && !strings.HasSuffix(s, "\n")
}
