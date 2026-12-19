package askx

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ledger is the budget ledger of one run tree (spec section 16.6): runs/RUN_ID.ledger, an
// append-only JSONL file that every process of the tree appends to under an exclusive file
// lock. The total of the tree is the sum of its lines, so a child that is a separate process
// is held to the same budget as the run that started it.
type ledger struct{ path string }

// ledgerLimits are the limits of the whole tree, written once in the first line by the top
// run. A nil limit is no limit.
type ledgerLimits struct {
	Tokens *int64   `json:"tokens"`
	USD    *float64 `json:"usd"`
}

// ledgerEntry is one line: what one LLM turn, media generation or decision spent.
type ledgerEntry struct {
	TS        string  `json:"ts"`
	Call      string  `json:"call"`
	Parent    string  `json:"parent"`
	Tokens    int64   `json:"tokens"`
	USD       float64 `json:"usd"`
	Estimated bool    `json:"estimated"`
}

// ledgerState is what the lines of a ledger add up to.
type ledgerState struct {
	Limits    ledgerLimits
	HasLimits bool // the limits line has been written
	Tokens    int64
	USD       float64

	calls map[string]*callSpend // by call, for what a call and the calls it started spent
}

// callSpend is what one call spent and which call started it.
type callSpend struct {
	parent string
	tokens int64
	usd    float64
}

// note adds one line to the per-call totals.
func (s *ledgerState) note(call, parent string, tokens int64, usd float64) {
	if s.calls == nil {
		s.calls = map[string]*callSpend{}
	}
	c := s.calls[call]
	if c == nil {
		c = &callSpend{}
		s.calls[call] = c
	}
	if c.parent == "" {
		c.parent = parent
	}
	c.tokens += tokens
	c.usd += usd
}

// under is what call spent together with every call it started, directly or not. A budget a
// child is given counts this, so it holds the child and what it started and not what its
// parent or its siblings spent.
func (s ledgerState) under(call string) (int64, float64) {
	var tokens int64
	var usd float64
	for id, c := range s.calls {
		if s.startedBy(id, call) {
			tokens += c.tokens
			usd += c.usd
		}
	}
	return tokens, usd
}

// startedBy says whether id is call or was started, through any chain of calls, by call.
func (s ledgerState) startedBy(id, call string) bool {
	for steps := 0; id != "" && steps <= len(s.calls); steps++ {
		if id == call {
			return true
		}
		c := s.calls[id]
		if c == nil {
			return false
		}
		id = c.parent
	}
	return false
}

func ledgerDir(h string) string { return filepath.Join(h, "runs") }

func openLedger(h, runID string) *ledger {
	return &ledger{path: filepath.Join(ledgerDir(h), runID+".ledger")}
}

// with opens the ledger, takes the exclusive lock, runs fn on the locked file and releases it.
func (l *ledger) with(fn func(f *os.File) error) error {
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(l.path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := lockFile(f); err != nil {
		return err
	}
	defer unlockFile(f)
	return fn(f)
}

// readState sums the lines of the locked file.
func readState(f *os.File) (ledgerState, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return ledgerState{}, err
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return ledgerState{}, err
	}
	return parseLedger(b), nil
}

func parseLedger(b []byte) ledgerState {
	var st ledgerState
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var l struct {
			Limits *ledgerLimits `json:"limits"`
			Call   string        `json:"call"`
			Parent string        `json:"parent"`
			Tokens int64         `json:"tokens"`
			USD    float64       `json:"usd"`
		}
		if json.Unmarshal(line, &l) != nil { // a torn or foreign line adds nothing
			continue
		}
		if l.Limits != nil {
			if !st.HasLimits { // the first limits line is the tree's; later ones change nothing
				st.Limits, st.HasLimits = *l.Limits, true
			}
			continue
		}
		st.Tokens += l.Tokens
		st.USD += l.USD
		st.note(l.Call, l.Parent, l.Tokens, l.USD)
	}
	return st
}

// start writes the limits of the tree as the first line, once: a ledger that already has
// lines keeps the limits it was given.
func (l *ledger) start(lim ledgerLimits) error {
	return l.with(func(f *os.File) error {
		if st, err := f.Stat(); err != nil || st.Size() > 0 {
			return err
		}
		b, _ := json.Marshal(struct {
			Limits ledgerLimits `json:"limits"`
		}{lim})
		_, err := f.Write(append(b, '\n'))
		return err
	})
}

// add appends one line and returns the total of the whole ledger with it.
func (l *ledger) add(e ledgerEntry) (ledgerState, error) {
	var st ledgerState
	err := l.with(func(f *os.File) error {
		var err error
		if st, err = readState(f); err != nil {
			return err
		}
		if e.TS == "" {
			e.TS = time.Now().UTC().Format(time.RFC3339)
		}
		b, _ := json.Marshal(e)
		if _, err = f.Write(append(b, '\n')); err != nil {
			return err
		}
		st.Tokens += e.Tokens
		st.USD += e.USD
		st.note(e.Call, e.Parent, e.Tokens, e.USD)
		return nil
	})
	return st, err
}

// state reads the total of the ledger.
func (l *ledger) state() (ledgerState, error) {
	var st ledgerState
	err := l.with(func(f *os.File) error {
		var err error
		st, err = readState(f)
		return err
	})
	return st, err
}

// peek reads the ledger if there is one, without creating it. A call that joins a run tree
// reads the limits of the tree this way before it has spent anything.
func (l *ledger) peek() (ledgerState, error) {
	f, err := os.Open(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		return ledgerState{}, nil
	}
	if err != nil {
		return ledgerState{}, err
	}
	defer f.Close()
	if err := lockFile(f); err != nil {
		return ledgerState{}, err
	}
	defer unlockFile(f)
	return readState(f)
}

// pruneLedgers deletes ledgers that nothing has written to for more than days days.
func pruneLedgers(h string, days int) {
	if days <= 0 {
		return
	}
	cut := time.Now().AddDate(0, 0, -days)
	ents, _ := os.ReadDir(ledgerDir(h))
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".ledger") {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(cut) {
			os.Remove(filepath.Join(ledgerDir(h), e.Name()))
		}
	}
}
