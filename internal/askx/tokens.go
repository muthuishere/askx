package askx

import (
	"flag"
	"fmt"
	"strings"

	tn "github.com/muthuishere/toolnexus/golang"
)

// Tokens is the token count every successful answer reports. Input is the prompt as the
// provider reports it (OpenAI includes the cached part; Anthropic excludes it), Cached is
// the prompt served from the provider cache, CacheWrite what was written to it.
type Tokens struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	Cached     int `json:"cached"`
	CacheWrite int `json:"cache_write,omitempty"`
	Total      int `json:"total"`
}

func tokensOf(u any) *Tokens {
	t := &Tokens{}
	var x tn.Usage
	switch v := u.(type) {
	case tn.Usage:
		x = v
	case *tn.Usage:
		if v != nil {
			x = *v
		}
	default:
		return t
	}
	t.Input, t.Output, t.Cached, t.CacheWrite, t.Total = x.PromptTokens, x.CompletionTokens, x.CacheReadTokens, x.CacheWriteTokens, x.TotalTokens
	if t.Total == 0 {
		t.Total = t.Input + t.Output
	}
	return t
}

// tokensFor normalises usage so input always counts every prompt token: Anthropic reports
// input_tokens without the cached and cache-written part, so those are added back. cached
// is the part of input served from the provider cache. extraRead/extraWrite carry the
// cache counts an agent CLI reported itself (its input already includes them).
func tokensFor(u any, style string, extraRead, extraWrite int) *Tokens {
	t := tokensOf(u)
	if style == "anthropic" {
		t.Input += t.Cached + t.CacheWrite
	}
	t.Cached += extraRead
	t.CacheWrite += extraWrite
	t.Total = t.Input + t.Output
	return t
}

// line is the one-line stderr summary of text mode.
func (t *Tokens) line(session string, cost float64) string {
	var b strings.Builder
	if session != "" {
		fmt.Fprintf(&b, "session=%s ", session)
	}
	fmt.Fprintf(&b, "in=%d out=%d cached=%d", t.Input, t.Output, t.Cached)
	if t.CacheWrite > 0 {
		fmt.Fprintf(&b, " cache_write=%d", t.CacheWrite)
	}
	if cost > 0 {
		fmt.Fprintf(&b, " cost=$%.6f", cost)
	}
	return b.String()
}

// clearCmd: askx clear [--workdir DIR] forgets the folder's conversation.
func clearCmd(args []string, o IO) int {
	fs := flag.NewFlagSet("askx clear", flag.ContinueOnError)
	fs.SetOutput(o.Stderr)
	dir := fs.String("workdir", "", "folder to clear (default: the current one)")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	d, err := clearFolderSession(home(o.Env), *dir)
	if err != nil {
		return fail(o, ExitIO, "clear: %v", err)
	}
	fmt.Fprintln(o.Stdout, "askx: new conversation for "+d)
	return ExitOK
}
