package askx

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// The ledger of a run (spec sections 8 and 16.6).

// ledgerLines reads the raw lines of a run's ledger.
func (e *env) ledgerLines(runID string) []string {
	e.t.Helper()
	b, err := os.ReadFile(openLedger(e.home, runID).path)
	if err != nil {
		e.t.Fatalf("a run that reached a model leaves a ledger: %v", err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func TestS16_6_Ledger_TheFirstLineHoldsTheLimitsAndEveryLaterLineIsOneTurn(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI,
		testkit.Turn{Calls: []testkit.Call{{Name: "bash", Args: map[string]any{"command": "echo hi"}}}, Usage: &testkit.Usage{In: 10, Out: 5}},
		testkit.Turn{Text: "done", Usage: &testkit.Usage{In: 30, Out: 7}})
	r, _ := e.ask("", "go")
	if r.ExitCode != 0 || r.Turns != 2 {
		t.Fatalf("%+v", r)
	}
	lines := e.ledgerLines(r.RunID)
	if lines[0] != `{"limits":{"tokens":1000000,"usd":null}}` {
		t.Fatalf("the first line holds the limits of the tree: %s", lines[0])
	}
	if len(lines) != 3 {
		t.Fatalf("one line per turn after it: %v", lines)
	}
	var total int64
	for _, l := range lines[1:] {
		var en struct {
			TS        string  `json:"ts"`
			Call      string  `json:"call"`
			Parent    *string `json:"parent"`
			Tokens    int64   `json:"tokens"`
			USD       float64 `json:"usd"`
			Estimated bool    `json:"estimated"`
		}
		if err := json.Unmarshal([]byte(l), &en); err != nil || en.TS == "" || en.Call != r.CallID || en.Parent == nil || en.Estimated {
			t.Fatalf("a ledger line is {ts, call, parent, tokens, usd, estimated}: %s (%v)", l, err)
		}
		total += en.Tokens
	}
	if total != r.Usage.Total || total != 52 {
		t.Fatalf("the total is the sum of the lines: %d against %+v", total, r.Usage)
	}
}

func TestS16_6_Ledger_TheLimitsOfTheCallAreWrittenWithTheTokensAndUsdItWasGiven(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("a"), say("b"), say("c"))
	e.set("default_price: {in: 1, out: 1}")
	for _, c := range []struct{ flag, want string }{
		{"none", `{"limits":{"tokens":null,"usd":null}}`},
		{"200k", `{"limits":{"tokens":200000,"usd":null}}`},
		{"$0.5", `{"limits":{"tokens":1000000,"usd":0.5}}`},
	} {
		r, _ := e.ask("", "--budget", c.flag, "go")
		if r.ExitCode != 0 {
			t.Fatalf("--budget %s: %+v", c.flag, r)
		}
		if got := e.ledgerLines(r.RunID)[0]; got != c.want {
			t.Fatalf("--budget %s: %s, want %s", c.flag, got, c.want)
		}
	}
}

func TestS16_6_Ledger_TheLimitsAreWrittenOnceByTheTopRun(t *testing.T) {
	one, five := int64(1000), int64(5)
	l := openLedger(t.TempDir(), "run")
	if err := l.start(ledgerLimits{Tokens: &one}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.add(ledgerEntry{Call: "c", Tokens: 3}); err != nil {
		t.Fatal(err)
	}
	if err := l.start(ledgerLimits{Tokens: &five}); err != nil { // a second start changes nothing
		t.Fatal(err)
	}
	st, err := l.state()
	if err != nil || st.Limits.Tokens == nil || *st.Limits.Tokens != 1000 || st.Tokens != 3 {
		t.Fatalf("%+v %v", st, err)
	}
}

// TestHelperLedgerWriter is not a test: the test binary runs it as a child process that appends
// to a ledger, so the lock is exercised across processes.
func TestHelperLedgerWriter(t *testing.T) {
	path := os.Getenv("ASKX_TEST_LEDGER_FILE")
	if path == "" {
		t.Skip("a helper process of TestS8_Ledger_ConcurrentWritersAddUpExactly")
	}
	n, _ := strconv.Atoi(os.Getenv("ASKX_TEST_LEDGER_N"))
	l := &ledger{path: path}
	for i := 0; i < n; i++ {
		if _, err := l.add(ledgerEntry{Call: os.Getenv("ASKX_TEST_LEDGER_CALL"), Tokens: 7, USD: 0.001}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestS8_Ledger_ConcurrentWritersAddUpExactly(t *testing.T) {
	l := openLedger(t.TempDir(), "tree")
	const each = 40
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	// two children as separate processes, the way a shell call to askx makes them ...
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cmd := exec.Command(os.Args[0], "-test.run=^TestHelperLedgerWriter$", "-test.count=1")
			cmd.Env = append(os.Environ(), "ASKX_TEST_LEDGER_FILE="+l.path,
				"ASKX_TEST_LEDGER_N="+strconv.Itoa(each), "ASKX_TEST_LEDGER_CALL=child"+strconv.Itoa(i))
			if out, err := cmd.CombinedOutput(); err != nil {
				errs <- fmt.Errorf("child %d: %v\n%s", i, err, out)
			}
		}(i)
	}
	// ... and two writers inside this process
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < each; j++ {
				if _, err := l.add(ledgerEntry{Call: "goroutine", Tokens: 3, USD: 0.002}); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	b, err := os.ReadFile(l.path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) != 4*each {
		t.Fatalf("every append is one whole line: %d lines, want %d", len(lines), 4*each)
	}
	for _, ln := range lines {
		if !json.Valid([]byte(ln)) {
			t.Fatalf("a torn line: %q", ln)
		}
	}
	st, err := l.state()
	if err != nil || st.Tokens != 2*each*7+2*each*3 || math.Abs(st.USD-(2*each*0.001+2*each*0.002)) > 1e-9 {
		t.Fatalf("the total is the sum of every line: %+v %v", st, err)
	}
}

func TestS8_Ledger_ARunThatCannotWriteItsLedgerStopsWithExit5BeforeAskingTheModel(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("never asked"))
	if err := os.WriteFile(filepath.Join(e.home, "runs"), []byte("a file where the directory belongs"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, o := e.ask("", "go")
	if o.code != ExitIO || r.Status != StatusError || !strings.Contains(r.Error, "ledger") || llm.Hits() != 0 {
		t.Fatalf("a call that cannot be counted must not run unmetered: %+v hits %d", r, llm.Hits())
	}
}

func TestS16_6_Ledger_ALedgerNothingHasWrittenToForLongerThanKeepDaysIsRemoved(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("ok"))
	if err := os.MkdirAll(ledgerDir(e.home), 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(ledgerDir(e.home), "old.ledger")
	recent := filepath.Join(ledgerDir(e.home), "recent.ledger")
	for _, p := range []string{old, recent} {
		if err := os.WriteFile(p, []byte(`{"limits":{"tokens":1,"usd":null}}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().AddDate(0, 0, -40)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	if r, _ := e.ask("", "go"); r.ExitCode != 0 {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("a ledger older than audit.keep_days (30) is removed: %v", err)
	}
	if _, err := os.Stat(recent); err != nil {
		t.Fatalf("a recent ledger stays: %v", err)
	}
}

func TestS16_6_Ledger_ACallThatNeverReachesAModelLeavesNoLedger(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("never"))
	if r, _ := e.ask("", ""); r.ExitCode != ExitUsage { // no input
		t.Fatalf("%+v", r)
	}
	if ents, _ := os.ReadDir(ledgerDir(e.home)); len(ents) != 0 {
		t.Fatalf("no ledger without a turn: %v", ents)
	}
}
