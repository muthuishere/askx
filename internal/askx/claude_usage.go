package askx

import (
	"encoding/json"
	"strings"

	tn "github.com/muthuishere/toolnexus/golang"
)

// unwrapClaudeJSON reads `claude -p --output-format json` output: the reply text is
// "result" and usage is the CLI's own count. Input counts every prompt token the CLI
// sent (input + cache write + cache read), which includes Claude Code's own system prompt.
// Anything that is not that JSON is returned unchanged.
func unwrapClaudeJSON(out string) (string, *tn.InProcessUsage, int, int) {
	var v struct {
		Type   string  `json:"type"`
		Result *string `json:"result"`
		Usage  struct {
			Input      int `json:"input_tokens"`
			CacheWrite int `json:"cache_creation_input_tokens"`
			CacheRead  int `json:"cache_read_input_tokens"`
			Output     int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &v); err != nil || v.Result == nil {
		return out, nil, 0, 0
	}
	in := v.Usage.Input + v.Usage.CacheWrite + v.Usage.CacheRead
	return *v.Result, &tn.InProcessUsage{PromptTokens: in, CompletionTokens: v.Usage.Output, TotalTokens: in + v.Usage.Output}, v.Usage.CacheRead, v.Usage.CacheWrite
}

func addInProcUsage(a, b *tn.InProcessUsage) *tn.InProcessUsage {
	if b == nil {
		return a
	}
	if a == nil {
		c := *b
		return &c
	}
	return &tn.InProcessUsage{PromptTokens: a.PromptTokens + b.PromptTokens, CompletionTokens: a.CompletionTokens + b.CompletionTokens, TotalTokens: a.TotalTokens + b.TotalTokens}
}
