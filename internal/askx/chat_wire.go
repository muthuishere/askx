package askx

import (
	"encoding/json"
	"strings"
)

// Agents of one conversation may speak different APIs. The stored conversation is in the form of the
// one that answered last: Anthropic keeps tool calls and results as blocks, every other backend as
// OpenAI messages, and neither API takes the form of the other. So it is put in the form of the agent
// that answers next.

// toWire puts a conversation in the form of an API. turns[n] is what the first n user messages of
// the old form are in the new one, because Anthropic counts tool results as user messages.
func toWire(msgs []any, anthropic bool) (out []any, turns []int, changed bool) {
	turns = []int{0}
	users := 0
	add := func(m map[string]any) {
		if m["role"] == "user" {
			users++
		}
		out = append(out, m)
	}
	for _, raw := range msgs {
		m, ok := raw.(map[string]any)
		if !ok {
			out = append(out, raw)
			continue
		}
		role, _ := m["role"].(string)
		blocks, _ := m["content"].([]any)
		switch {
		case anthropic && role == "system": // it is sent beside the messages
			changed = true
		case anthropic && role == "assistant" && m["tool_calls"] != nil:
			changed = true
			add(map[string]any{"role": role, "content": toolUses(m)})
		case anthropic && role == "tool":
			changed = true
			b := map[string]any{"type": "tool_result", "tool_use_id": m["tool_call_id"], "content": m["content"]}
			rest(b, m, "role", "tool_call_id", "content")
			if n := len(out); n > 0 { // the results of one turn are one message
				if last, _ := out[n-1].(map[string]any); last["role"] == "user" && hasBlock(last, "tool_result") {
					last["content"] = append(last["content"].([]any), b)
					continue
				}
			}
			add(map[string]any{"role": "user", "content": []any{b}})
		case !anthropic && role == "assistant" && len(blocks) > 0:
			changed = true
			add(toolCallsOf(blocks))
		case !anthropic && role == "user" && hasBlock(m, "tool_result"):
			changed = true
			for _, x := range blocks {
				b, _ := x.(map[string]any)
				if b["type"] == "tool_result" {
					t := map[string]any{"role": "tool", "tool_call_id": b["tool_use_id"], "content": blockText(b["content"])}
					rest(t, b, "type", "tool_use_id", "content", "is_error", "cache_control")
					add(t)
				}
			}
			if s := blockText(blocks); s != "" {
				add(map[string]any{"role": "user", "content": s})
			}
		default:
			add(m)
		}
		if role == "user" {
			turns = append(turns, users)
		}
	}
	return out, turns, changed
}

// rest copies what else a stored message has, such as the pictures a tool returned.
func rest(to, from map[string]any, but ...string) {
	for k, v := range from {
		if !oneOf(k, but) {
			to[k] = v
		}
	}
}

func hasBlock(m map[string]any, typ string) bool {
	bs, _ := m["content"].([]any)
	for _, x := range bs {
		if b, _ := x.(map[string]any); b["type"] == typ {
			return true
		}
	}
	return false
}

func blockText(content any) string {
	if s, ok := content.(string); ok {
		return s
	}
	bs, _ := content.([]any)
	var out []string
	for _, x := range bs {
		if b, _ := x.(map[string]any); b["type"] == "text" {
			if s, _ := b["text"].(string); s != "" {
				out = append(out, s)
			}
		}
	}
	return strings.Join(out, "\n")
}

func toolUses(m map[string]any) []any {
	var out []any
	if s := blockText(m["content"]); s != "" {
		out = append(out, map[string]any{"type": "text", "text": s})
	}
	calls, _ := m["tool_calls"].([]any)
	for _, x := range calls {
		c, _ := x.(map[string]any)
		fn, _ := c["function"].(map[string]any)
		var in any = map[string]any{}
		if s, ok := fn["arguments"].(string); ok {
			var obj map[string]any
			if json.Unmarshal([]byte(s), &obj) == nil && obj != nil {
				in = obj
			}
		} else if fn["arguments"] != nil {
			in = fn["arguments"]
		}
		out = append(out, map[string]any{"type": "tool_use", "id": c["id"], "name": fn["name"], "input": in})
	}
	return out
}

func toolCallsOf(blocks []any) map[string]any {
	m := map[string]any{"role": "assistant", "content": blockText(blocks)}
	var calls []any
	for _, x := range blocks {
		b, _ := x.(map[string]any)
		if b["type"] != "tool_use" {
			continue
		}
		args, _ := json.Marshal(b["input"])
		if b["input"] == nil {
			args = []byte("{}")
		}
		calls = append(calls, map[string]any{"id": b["id"], "type": "function", "function": map[string]any{"name": b["name"], "arguments": string(args)}})
	}
	if calls != nil {
		m["tool_calls"] = calls
	}
	return m
}

// fitSession puts the memory of a conversation in the form of the API that answers next.
func fitSession(h, session string, anthropic bool, turns []*chatTurn) error {
	st, err := openStore(h)
	if err != nil {
		return err
	}
	msgs, err := st.Get(session)
	if err != nil || len(msgs) == 0 {
		return err
	}
	out, at, changed := toWire(msgs, anthropic)
	if !changed {
		return nil
	}
	if err := st.Save(session, out); err != nil {
		return err
	}
	for _, t := range turns {
		if t.From < len(at) {
			t.From = at[t.From]
		}
	}
	return nil
}
