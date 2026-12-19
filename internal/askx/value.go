package askx

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Sizes are token counts written with an optional k or m suffix: 1500, 200k, 1m, 1.5m.

// parseSize reads a size such as "200k" or "1m" into a whole number.
func parseSize(s string) (int64, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	if t == "" {
		return 0, fmt.Errorf("empty size")
	}
	mult := 1.0
	switch {
	case strings.HasSuffix(t, "k"):
		mult, t = 1e3, strings.TrimSuffix(t, "k")
	case strings.HasSuffix(t, "m"):
		mult, t = 1e6, strings.TrimSuffix(t, "m")
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0, fmt.Errorf("bad size %q (use a number, or one with k or m: 200k, 1m)", s)
	}
	n := f * mult
	if n > float64(math.MaxInt64/2) {
		return 0, fmt.Errorf("size %q is too large", s)
	}
	return int64(math.Round(n)), nil
}

// formatSize writes a token count the way people type it: 1000000 is 1m, 200000 is 200k.
func formatSize(n int64) string {
	switch {
	case n >= 1_000_000 && n%1_000_000 == 0:
		return strconv.FormatInt(n/1_000_000, 10) + "m"
	case n >= 1_000 && n%1_000 == 0:
		return strconv.FormatInt(n/1_000, 10) + "k"
	}
	return strconv.FormatInt(n, 10)
}

// limit is one budget limit: not given, none (unlimited on purpose), or a number.
type limit struct {
	set  bool
	none bool
	n    float64
}

func (l limit) String() string {
	switch {
	case !l.set:
		return ""
	case l.none:
		return "none"
	}
	return strconv.FormatFloat(l.n, 'f', -1, 64)
}

// tokens is a token limit as a size: 1m, 200k, 1500 or none.
func (l limit) tokens() string {
	if l.none {
		return "none"
	}
	return formatSize(int64(l.n))
}

// parseTokenLimit reads a token limit: "", "none", or a size.
func parseTokenLimit(s string) (limit, error) {
	t := strings.TrimSpace(s)
	switch strings.ToLower(t) {
	case "":
		return limit{}, nil
	case "none":
		return limit{set: true, none: true}, nil
	}
	n, err := parseSize(t)
	if err != nil {
		return limit{}, err
	}
	if n <= 0 {
		return limit{}, fmt.Errorf("a token budget must be above 0; use none for no limit")
	}
	return limit{set: true, n: float64(n)}, nil
}

// parseUSDLimit reads a USD limit: "", "none", or a number with an optional leading $.
func parseUSDLimit(s string) (limit, error) {
	t := strings.TrimSpace(s)
	switch strings.ToLower(t) {
	case "":
		return limit{}, nil
	case "none":
		return limit{set: true, none: true}, nil
	}
	f, err := strconv.ParseFloat(strings.TrimPrefix(t, "$"), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return limit{}, fmt.Errorf("bad USD amount %q (use a number such as 0.50, or none)", s)
	}
	if f <= 0 {
		return limit{}, fmt.Errorf("a USD budget must be above 0; use none for no limit")
	}
	return limit{set: true, n: f}, nil
}

// parseBudgetFlag reads --budget: tokens (200k, 1m), USD with a leading $, or none.
// none applies to the tokens limit and clears the USD limit too.
func parseBudgetFlag(s string) (tokens, usd limit, err error) {
	t := strings.TrimSpace(s)
	switch {
	case strings.EqualFold(t, "none"):
		return limit{set: true, none: true}, limit{set: true, none: true}, nil
	case strings.HasPrefix(t, "$"):
		usd, err = parseUSDLimit(t)
		return limit{}, usd, err
	}
	tokens, err = parseTokenLimit(t)
	if err != nil {
		return limit{}, limit{}, fmt.Errorf("--budget %q: %v", s, err)
	}
	return tokens, limit{}, nil
}

// parseDuration reads a duration such as 30s, 5m or 1h; an empty string is zero.
func parseDuration(s string) (time.Duration, error) {
	t := strings.TrimSpace(s)
	if t == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(t)
	if err != nil {
		return 0, fmt.Errorf("bad duration %q (use 30s, 5m, 1h)", s)
	}
	if d < 0 {
		return 0, fmt.Errorf("negative duration %q", s)
	}
	return d, nil
}

// shortDuration writes a duration the way it is written in askx.yaml: 1h, 30m, 1h30m, 45s.
func shortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = s[:len(s)-2] // 1h0m0s is 1h0m
	}
	if strings.HasSuffix(s, "h0m") {
		s = s[:len(s)-2] // and 1h0m is 1h
	}
	return s
}

// minLimit returns the stricter of two limits: a number beats not set, and a smaller number
// beats a larger one. none does not lower anything, so it never wins over a number.
func minLimit(a, b limit) limit {
	switch {
	case !a.set || a.none:
		if b.set {
			return b
		}
		return a
	case !b.set || b.none:
		return a
	case b.n < a.n:
		return b
	}
	return a
}
