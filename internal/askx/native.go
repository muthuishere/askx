package askx

import (
	"encoding/json"
	"fmt"
	"strings"
)

// nativePrompt renders a request as plain text for a CLI that runs its own agent
// (coretools: native): system prompt, earlier turns of the session, then the question.
// No <openai_request> contract, because that contract forbids the CLI's own tools.
func nativePrompt(body map[string]any) (string, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("cli adapter: encode request: %w", err)
	}
	var req struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return "", fmt.Errorf("cli adapter: read request: %w", err)
	}
	var system, turns []string
	last := ""
	for i, m := range req.Messages {
		text := messageText(m.Content)
		if text == "" {
			continue
		}
		switch {
		case m.Role == "system" || m.Role == "developer":
			system = append(system, text)
		case i == len(req.Messages)-1:
			last = text
		default:
			turns = append(turns, m.Role+": "+text)
		}
	}
	var b strings.Builder
	if len(system) > 0 {
		b.WriteString(strings.Join(system, "\n\n") + "\n\n")
	}
	if len(turns) > 0 {
		b.WriteString("Earlier in this conversation:\n" + strings.Join(turns, "\n") + "\n\n")
	}
	b.WriteString(last)
	return b.String(), nil
}

// messageText reads OpenAI message content: a string, or text parts.
func messageText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var out []string
	for _, p := range parts {
		if p.Text != "" {
			out = append(out, p.Text)
		}
	}
	return strings.Join(out, "\n")
}
