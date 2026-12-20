package askx

import (
	"flag"
	"path/filepath"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// sessionDir is where --session transcripts live, under $ASKX_HOME.
func sessionDir(h string) string { return filepath.Join(h, "sessions") }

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
		if code == ExitOK && len(args) > 1 && (args[0] == "rewind" || args[0] == "drop" || args[0] == "restore") {
			forgetFreehandState(h, args[1]) // the history changed: freehand starts its transcript again from it
		}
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
		forgetFreehandState(h, args[1])
		return out(o, map[string]any{"status": "ok", "deleted": args[1]})
	}
	return fail(o, ExitUsage, "unknown: askx session %s (list|show|messages|rewind|drop|branch|backups|restore|delete|remove|approve|decline|path)", args[0])
}
