package askx

import (
	"strings"

	tn "github.com/muthuishere/toolnexus/golang"
)

// promptStore makes a continued conversation use the system prompt of the current question.
// ToolNexus replays a stored transcript as it is, system prompt included, so without this a
// second role (or --system, or profile) in one conversation would still get the first one's
// instructions. The file keeps its original first message, so stored message IDs do not move.
type promptStore struct {
	tn.ConversationStore
	system   string // the full current prompt; set before the run
	separate bool   // anthropic style: the prompt travels outside the messages
	resumed  bool
	original any // the stored system message, nil when there was none
}

func isSystemMessage(m any) bool {
	x, ok := m.(map[string]any)
	return ok && x["role"] == "system"
}

func (s *promptStore) Get(id string) ([]any, error) {
	msgs, err := s.ConversationStore.Get(id)
	if err != nil || len(msgs) == 0 || s.system == "" {
		return msgs, err
	}
	s.resumed, s.original = true, nil
	if isSystemMessage(msgs[0]) {
		s.original, msgs = msgs[0], msgs[1:]
	}
	if s.separate {
		return msgs, nil
	}
	return append([]any{map[string]any{"role": "system", "content": s.system}}, msgs...), nil
}

func (s *promptStore) Save(id string, msgs []any) error {
	if s.resumed {
		if len(msgs) > 0 && isSystemMessage(msgs[0]) {
			msgs = msgs[1:]
		}
		if s.original != nil {
			msgs = append([]any{s.original}, msgs...)
		}
	}
	return s.ConversationStore.Save(id, msgs)
}

// fullSystem is the system prompt ToolNexus builds for a new conversation: the host's prompt
// as the harness extends it, then the skills list.
func fullSystem(sys string, hz tn.Harness, tk *tn.Toolkit) string {
	if hz != nil {
		sys = hz.Prompt(sys)
	}
	var parts []string
	for _, p := range []string{sys, tk.SkillsPrompt()} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, "\n\n")
}
