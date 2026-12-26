package askx

import (
	"flag"
	"path/filepath"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// sessionDir is where --session transcripts live, under $ASKX_HOME.
func sessionDir(h string) string { return filepath.Join(h, "sessions") }

// ownSystemStore gives a call the conversation of a session with the call's own system prompt.
// ToolNexus takes a stored conversation as it is, with the system prompt of the call that began it,
// so an agent that joined a session would work under the instructions of another one.
type ownSystemStore struct {
	tn.ConversationStore
	system       string
	inTranscript bool // the system prompt is the first message; the Anthropic API takes it beside them
}

func (s *ownSystemStore) Get(id string) ([]any, error) {
	msgs, err := s.ConversationStore.Get(id)
	if err != nil || len(msgs) == 0 {
		return msgs, err
	}
	out := make([]any, 0, len(msgs)+1)
	if s.inTranscript && s.system != "" {
		out = append(out, map[string]any{"role": "system", "content": s.system})
	}
	return append(out, msgs[systemMessages(msgs):]...), nil
}

// systemMessages counts the system messages a conversation starts with.
func systemMessages(msgs []any) int {
	n := 0
	for n < len(msgs) && (msgField(msgs[n], "role") == "system" || msgField(msgs[n], "role") == "developer") {
		n++
	}
	return n
}

// sessionCmd manages stored conversations (--session): list, delete, path.
func sessionCmd(args []string, o IO) int {
	h := home(o.Env)
	if len(args) == 0 {
		args = []string{"list"}
	}
	st, err := tn.NewFileConversationStore(sessionDir(h))
	if err != nil {
		return fail(o, ExitConfig, "session store: %v", err)
	}
	if len(args) > 1 && isPendingID(args[1]) && args[0] != "approve" && args[0] != "decline" {
		return fail(o, ExitUsage, "%q is not a session: %v", args[1], checkSessionName(args[1]))
	}
	if code, ok := sessionHistCmd(args, o); ok {
		return code
	}
	switch args[0] {
	case "approve", "decline":
		return sessionAnswerCmd(args[0], args[1:], o)
	case "path":
		return out(o, map[string]any{"status": "ok", "dir": sessionDir(h)})
	case "list":
		fs := flag.NewFlagSet("session list", flag.ContinueOnError)
		var long bool
		fs.BoolVar(&long, "long", false, "include the message count")
		if err := fs.Parse(args[1:]); err != nil {
			return fail(o, ExitUsage, "%v", err)
		}
		items, err := st.List()
		if err != nil {
			return fail(o, ExitIO, "%v", err)
		}
		type sess struct {
			ID        string `json:"id"`
			UpdatedAt string `json:"updated_at"`
			Messages  int    `json:"messages,omitempty"`
		}
		var outList []sess
		for _, it := range items {
			if isPendingID(it.ID) { // the request of a stopped run, not a conversation
				continue
			}
			s := sess{ID: it.ID, UpdatedAt: it.UpdatedAt.UTC().Format(time.RFC3339)}
			if long {
				msgs, err := st.Get(it.ID)
				if err != nil {
					return fail(o, ExitIO, "read session %s: %v", it.ID, err)
				}
				s.Messages = len(msgs)
			}
			outList = append(outList, s)
		}
		if outList == nil {
			outList = []sess{}
		}
		return out(o, map[string]any{"status": "ok", "sessions": outList})
	case "delete", "remove":
		if len(args) < 2 {
			return fail(o, ExitUsage, "usage: askx session delete SESSION_ID")
		}
		deletePending(h, args[1]) // a request that was waiting in it goes with it
		if err := st.Delete(args[1]); err != nil {
			return fail(o, ExitIO, "delete session: %v", err)
		}
		return out(o, map[string]any{"status": "ok", "deleted": args[1]})
	}
	return fail(o, ExitUsage, "unknown: askx session %s (list|show|messages|rewind|drop|branch|backups|restore|delete|remove|approve|decline|path)", args[0])
}
