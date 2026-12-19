package askx

import (
	"flag"
	"strings"
)

// sessionHistCmd handles the history verbs of "askx session". ok is false for other verbs.
func sessionHistCmd(args []string, o IO) (int, bool) {
	h := home(o.Env)
	verb := args[0]
	fs := flag.NewFlagSet("session "+verb, flag.ContinueOnError)
	fs.SetOutput(o.Stderr)
	var yes, whole bool
	var turn, to, backup string
	var ids multi
	fs.BoolVar(&yes, "yes", false, "apply the edit (without it the command only previews)")
	fs.BoolVar(&whole, "whole", false, "show whole message text (default: the first 200 characters of each)")
	fs.StringVar(&turn, "turn", "", "turn number or message ID")
	fs.StringVar(&to, "to", "", "branch: copy only turns up to this turn or message ID")
	fs.StringVar(&backup, "backup", "", "restore: backup name (default newest)")
	fs.Var(&ids, "id", "drop: turn number or message ID (repeatable)")
	// positional SESSION [NEWID] then flags
	var pos []string
	rest := args[1:]
	for len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		pos, rest = append(pos, rest[0]), rest[1:]
	}
	switch verb {
	case "show", "messages", "rewind", "drop", "branch", "backups", "restore":
	default:
		return 0, false
	}
	more, err := parseInterspersed(fs, rest)
	if err != nil {
		return ExitUsage, true
	}
	pos = append(pos, more...)
	if len(pos) == 0 {
		return fail(o, ExitUsage, "usage: askx session %s SESSION_ID ...", verb), true
	}
	id := pos[0]
	fail2 := func(err error) (int, bool) { return fail(o, ExitConfig, "%v", err), true }
	switch verb {
	case "show", "messages":
		msgs, rev, err := SessionMessages(h, id)
		if err != nil {
			return fail2(err)
		}
		if !whole {
			for i := range msgs {
				if r := []rune(msgs[i].Text); len(r) > 200 {
					msgs[i].Text = string(r[:200]) + "..."
				}
			}
		}
		return out(o, map[string]any{"status": "ok", "session": id, "revision": rev, "messages": msgs}), true
	case "rewind":
		if turn == "" {
			return fail(o, ExitUsage, "usage: askx session rewind SESSION_ID --turn N|MSGID [--yes]"), true
		}
		r, err := SessionRewind(h, id, turn, yes)
		if err != nil {
			return fail2(err)
		}
		return out(o, map[string]any{"status": "ok", "edit": r}), true
	case "drop":
		if turn != "" {
			ids = append(ids, turn)
		}
		if len(ids) == 0 {
			return fail(o, ExitUsage, "usage: askx session drop SESSION_ID --id TURN|MSGID [--id ...] [--yes]"), true
		}
		r, err := SessionDrop(h, id, ids, yes)
		if err != nil {
			return fail2(err)
		}
		return out(o, map[string]any{"status": "ok", "edit": r}), true
	case "branch":
		if len(pos) < 2 {
			return fail(o, ExitUsage, "usage: askx session branch SESSION_ID NEW_ID [--to TURN|MSGID]"), true
		}
		r, err := SessionBranch(h, id, pos[1], to)
		if err != nil {
			return fail2(err)
		}
		return out(o, map[string]any{"status": "ok", "edit": r}), true
	case "backups":
		names, err := SessionBackups(h, id)
		if err != nil {
			return fail2(err)
		}
		return out(o, map[string]any{"status": "ok", "session": id, "backups": names}), true
	case "restore":
		r, err := SessionRestore(h, id, backup)
		if err != nil {
			return fail2(err)
		}
		return out(o, map[string]any{"status": "ok", "edit": r}), true
	}
	return 0, false
}
