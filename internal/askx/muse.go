package askx

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// museArgs is the base argv for Meta's Muse Code CLI. The prompt goes in a file, and the
// JSONL event stream carries the answer and the token count.
func museArgs(native bool) []string {
	args := []string{"exec", "--json", "--no-session-log", "--no-foreign-personal-context", "--prompt-file", placeholderFile}
	if !native {
		// askx owns the tools: keep Muse's own ones off.
		args = append(args, "--disable-shell", "--disable-write", "--disable-web-tools")
	}
	return args
}

// museSkills lists the installed skills as JSON (a variable so tests can replace it).
var museSkills = func(bin string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, bin, "skills", "list", "--json").Output()
}

// museSkillsOff returns the -c setting that turns every installed skill off for one run.
// Muse has no such flag, and the skill list costs about 14k input tokens per call.
// It returns "" when the list cannot be read: the run still works, it just costs more.
func museSkillsOff(bin string) string {
	raw, err := museSkills(bin)
	if err != nil {
		return ""
	}
	var list struct {
		Skills []struct {
			ID         string `json:"id"`
			Path       string `json:"path"`
			Scope      string `json:"scope"`
			Activation string `json:"activation"`
		} `json:"skills"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return ""
	}
	off := map[string]map[string]string{}
	for _, s := range list.Skills {
		key := s.Path
		if s.Scope == "bundled" {
			key = s.ID
		}
		if s.Activation == "off" || s.Scope == "" || key == "" {
			continue
		}
		if off[s.Scope] == nil {
			off[s.Scope] = map[string]string{}
		}
		off[s.Scope][key] = "off"
	}
	if len(off) == 0 {
		return ""
	}
	b, err := json.Marshal(off)
	if err != nil {
		return ""
	}
	return "skills.activation=" + string(b)
}

// unwrapMuseJSON reads the `muse exec --json` event stream: the final text, the CLI's own
// token count (input includes cached tokens) and the cached part. A failed run is an error
// carrying Muse's reason.
func unwrapMuseJSON(out string) (string, *tn.InProcessUsage, int, error) {
	var (
		text, reason string
		done, failed bool
		usage        *tn.InProcessUsage
		cached       int
	)
	for _, line := range strings.Split(out, "\n") {
		var ev struct {
			Type    string `json:"payload_type"`
			Payload struct {
				Text   string `json:"text"`
				Reason string `json:"reason"`
				Models []struct {
					Input  int `json:"input_tokens"`
					Output int `json:"output_tokens"`
					Cached int `json:"cached_tokens"`
				} `json:"models"`
			} `json:"payload"`
		}
		if !strings.HasPrefix(line, "{") || json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		switch {
		case ev.Type == "run.usage":
			for _, m := range ev.Payload.Models {
				usage = addInProcUsage(usage, &tn.InProcessUsage{PromptTokens: m.Input, CompletionTokens: m.Output, TotalTokens: m.Input + m.Output})
				cached += m.Cached
			}
		case ev.Type == "run.terminal.completed":
			done, text = true, ev.Payload.Text
		case strings.HasPrefix(ev.Type, "run.terminal."):
			failed, reason = true, firstNonEmpty(ev.Payload.Reason, ev.Type)
		}
	}
	if failed {
		return "", usage, cached, errors.New("muse: " + reason)
	}
	if !done {
		return "", usage, cached, errors.New("muse: the run ended without an answer")
	}
	return text, usage, cached, nil
}
