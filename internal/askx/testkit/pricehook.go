package testkit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// HookOptions says what a mock price hook does when it is run.
type HookOptions struct {
	// Stdout is printed verbatim: usually TokenRates or UnitRate.
	Stdout string
	// Stderr is printed to standard error.
	Stderr string
	// Exit is the exit code.
	Exit int
	// SleepSeconds is slept before anything is printed, to exercise the
	// hook's timeout.
	SleepSeconds int
}

// TokenRates is a price hook answer for a token-priced model: USD per 1M
// tokens. A zero cached leaves it out, which means "same as in".
func TokenRates(in, out, cached float64) string {
	m := map[string]any{"in": in, "out": out}
	if cached != 0 {
		m["cached"] = cached
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// UnitRate is a price hook answer for an image or video model: USD per image
// or per second.
func UnitRate(unit float64) string { return fmt.Sprintf(`{"unit":%v}`, unit) }

// PriceHook is an executable script that stands in for the user's price hook:
// it prints fixed output, and records how often it ran, what it was sent on
// standard input and what environment it saw.
type PriceHook struct {
	// Path is the executable; put it in price_hook.
	Path string
	dir  string
}

// NewPriceHook writes a mock price hook. It needs /bin/sh, so it skips the
// test on Windows.
func NewPriceHook(t testing.TB, o HookOptions) *PriceHook {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("testkit: the mock price hook is a /bin/sh script")
	}
	dir := t.TempDir()
	q := shellQuote
	var sb strings.Builder
	sb.WriteString("#!/bin/sh\n")
	fmt.Fprintf(&sb, "dir=%s\n", q(dir))
	sb.WriteString("echo x >> \"$dir/calls\"\n")
	sb.WriteString("cat > \"$dir/stdin.$$\"\n")
	sb.WriteString("env > \"$dir/env.txt\"\n")
	if o.SleepSeconds > 0 {
		fmt.Fprintf(&sb, "sleep %d\n", o.SleepSeconds)
	}
	fmt.Fprintf(&sb, "printf '%%s' %s >&2\n", q(o.Stderr))
	fmt.Fprintf(&sb, "printf '%%s' %s\n", q(o.Stdout))
	fmt.Fprintf(&sb, "exit %d\n", o.Exit)
	path := filepath.Join(dir, "hook.sh")
	if err := os.WriteFile(path, []byte(sb.String()), 0o755); err != nil {
		t.Fatalf("testkit: write price hook: %v", err)
	}
	return &PriceHook{Path: path, dir: dir}
}

// shellQuote quotes s for /bin/sh.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Calls is how many times the hook has run.
func (h *PriceHook) Calls() int {
	raw, err := os.ReadFile(filepath.Join(h.dir, "calls"))
	if err != nil {
		return 0
	}
	return strings.Count(string(raw), "\n")
}

// Inputs returns what the hook was sent on standard input, one entry per call.
func (h *PriceHook) Inputs() []string {
	files, _ := filepath.Glob(filepath.Join(h.dir, "stdin.*"))
	sort.Slice(files, func(i, j int) bool {
		a, _ := os.Stat(files[i])
		b, _ := os.Stat(files[j])
		if a == nil || b == nil || a.ModTime().Equal(b.ModTime()) {
			return files[i] < files[j]
		}
		return a.ModTime().Before(b.ModTime())
	})
	out := make([]string, 0, len(files))
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		out = append(out, string(raw))
	}
	return out
}

// Env returns the environment the hook saw on its latest run.
func (h *PriceHook) Env() map[string]string {
	raw, _ := os.ReadFile(filepath.Join(h.dir, "env.txt"))
	out := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok && k != "" {
			out[k] = v
		}
	}
	return out
}

// String reports what the hook has seen, for failure messages.
func (h *PriceHook) String() string {
	return "price hook " + h.Path + ": " + strconv.Itoa(h.Calls()) + " calls"
}
