package askx

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// Session history management. The transcript itself stays in the ToolNexus conversation
// store (canonical OpenAI-style messages, shared by every profile, model and harness).
// askx keeps three things beside it, never inside sessions/: stable message IDs
// (session-meta/), reversible backups (session-backups/) and a revision counter.
//
// Editing history changes the conversation only. It does not undo file changes, shell
// commands, MCP calls or any other effect the earlier turns had.

// HistMessage is one stored message with its stable ID.
type HistMessage struct {
	ID        string   `json:"id"`
	Turn      int      `json:"turn"` // 0 = preamble (system prompt), 1.. = user turns
	Role      string   `json:"role"`
	Text      string   `json:"text"`
	ToolCalls []string `json:"tool_calls,omitempty"`
	ToolCall  string   `json:"tool_call_id,omitempty"`
}

type sessionMeta struct {
	Next     int      `json:"next"`
	IDs      []string `json:"ids"`
	Hashes   []string `json:"hashes"`
	Revision int      `json:"revision"`
}

// HistEdit is the result of a rewind, drop or restore.
type HistEdit struct {
	Session  string   `json:"session"`
	Action   string   `json:"action"`
	DryRun   bool     `json:"dry_run"`
	Removed  []string `json:"removed_ids,omitempty"`
	Before   int      `json:"messages_before"`
	After    int      `json:"messages_after"`
	Backup   string   `json:"backup,omitempty"`
	Revision int      `json:"revision"`
	Notice   string   `json:"notice"`
}

const histNotice = "conversation history only: files, shell commands, MCP calls and other external effects of the removed turns are NOT undone"

func validSessionID(id string) error {
	if id == "" || strings.ContainsAny(id, "/\\") || strings.Contains(id, "..") {
		return fmt.Errorf("invalid session id %q", id)
	}
	return nil
}

func hashMsg(m any) string {
	b, _ := json.Marshal(m)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:6])
}

func metaPath(h, id string) string  { return filepath.Join(h, "session-meta", id+".json") }
func backupDir(h, id string) string { return filepath.Join(h, "session-backups", id) }

func loadMeta(h, id string) sessionMeta {
	var m sessionMeta
	if b, err := os.ReadFile(metaPath(h, id)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func saveMeta(h, id string, m sessionMeta) error {
	if err := os.MkdirAll(filepath.Dir(metaPath(h, id)), 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(m)
	return writeAtomic(metaPath(h, id), b, 0o600)
}

// reconcile assigns IDs: messages that still match the stored prefix keep their ID, the
// rest (new turns, or anything edited outside askx) get fresh IDs. IDs are never reused.
func reconcile(m sessionMeta, msgs []any) sessionMeta {
	out := sessionMeta{Next: m.Next, Revision: m.Revision}
	keep := true
	for i, msg := range msgs {
		hs := hashMsg(msg)
		same := i < len(m.IDs) && i < len(m.Hashes) && m.Hashes[i] == hs
		if !same && i == 0 && len(m.IDs) > 1 && len(m.Hashes) > 1 && len(msgs) > 1 && systemMessages(msgs) == 1 {
			same = m.Hashes[1] == hashMsg(msgs[1]) // the system prompt of another agent, in the same place
		}
		if keep && same {
			out.IDs = append(out.IDs, m.IDs[i])
		} else {
			keep = false
			out.Next++
			out.IDs = append(out.IDs, "m"+strconv.Itoa(out.Next))
		}
		out.Hashes = append(out.Hashes, hs)
	}
	return out
}

func msgField(m any, k string) string {
	if mm, ok := m.(map[string]any); ok {
		if s, ok := mm[k].(string); ok {
			return s
		}
	}
	return ""
}

func msgText(m any) string {
	mm, ok := m.(map[string]any)
	if !ok {
		return ""
	}
	switch c := mm["content"].(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, p := range c {
			if pm, ok := p.(map[string]any); ok {
				if t, ok := pm["text"].(string); ok {
					parts = append(parts, t)
				} else if t, _ := pm["type"].(string); t == "image_url" {
					u := ""
					if iu, ok := pm["image_url"].(map[string]any); ok {
						u, _ = iu["url"].(string)
					}
					parts = append(parts, describeImagePart(u))
				} else if t != "" {
					if d, ok := pm["data"].(string); ok {
						mt, _ := pm["mimeType"].(string)
						parts = append(parts, fmt.Sprintf("[%s %s ~%dKB]", t, mt, len(d)*3/4/1024))
					} else {
						parts = append(parts, "["+t+"]")
					}
				}
			}
		}
		return strings.Join(parts, " ")
	}
	return ""
}

func toolCallIDs(m any) []string {
	mm, ok := m.(map[string]any)
	if !ok {
		return nil
	}
	calls, _ := mm["tool_calls"].([]any)
	var ids []string
	for _, c := range calls {
		if cm, ok := c.(map[string]any); ok {
			if id, ok := cm["id"].(string); ok {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// turnOf returns the turn number of every message: 0 before the first user message.
func turnOf(msgs []any) []int {
	t := make([]int, len(msgs))
	cur := 0
	for i, m := range msgs {
		if msgField(m, "role") == "user" {
			cur++
		}
		t[i] = cur
	}
	return t
}

// checkIntegrity reports tool calls without results and results without a call.
func checkIntegrity(msgs []any) error {
	pending := map[string]bool{}
	seen := map[string]bool{}
	for _, m := range msgs {
		switch msgField(m, "role") {
		case "assistant":
			for _, id := range toolCallIDs(m) {
				pending[id], seen[id] = true, true
			}
		case "tool":
			id := msgField(m, "tool_call_id")
			if !seen[id] {
				return fmt.Errorf("tool result %q has no matching tool call", id)
			}
			delete(pending, id)
		case "user":
			if len(pending) > 0 {
				return fmt.Errorf("tool call without a result before the next user message")
			}
		}
	}
	return nil
}

func openStore(h string) (*tn.FileConversationStore, error) {
	return tn.NewFileConversationStore(sessionDir(h))
}

func loadSession(h, id string) ([]any, sessionMeta, *tn.FileConversationStore, error) {
	if err := validSessionID(id); err != nil {
		return nil, sessionMeta{}, nil, err
	}
	st, err := openStore(h)
	if err != nil {
		return nil, sessionMeta{}, nil, err
	}
	msgs, err := st.Get(id)
	if err != nil {
		return nil, sessionMeta{}, nil, err
	}
	if msgs == nil {
		return nil, sessionMeta{}, nil, fmt.Errorf("no session %q", id)
	}
	meta := reconcile(loadMeta(h, id), msgs)
	if err := saveMeta(h, id, meta); err != nil {
		return nil, sessionMeta{}, nil, err
	}
	return msgs, meta, st, nil
}

// SessionMessages lists a session's messages with stable IDs, turns, roles and text.
func SessionMessages(h, id string) ([]HistMessage, int, error) {
	msgs, meta, _, err := loadSession(h, id)
	if err != nil {
		return nil, 0, err
	}
	turns := turnOf(msgs)
	out := make([]HistMessage, len(msgs))
	for i, m := range msgs {
		out[i] = HistMessage{ID: meta.IDs[i], Turn: turns[i], Role: msgField(m, "role"), Text: msgText(m),
			ToolCalls: toolCallIDs(m), ToolCall: msgField(m, "tool_call_id")}
	}
	return out, meta.Revision, nil
}

// resolveTurn maps "3" or a message ID to a turn number.
func resolveTurn(ref string, msgs []any, meta sessionMeta) (int, error) {
	turns := turnOf(msgs)
	if n, err := strconv.Atoi(ref); err == nil {
		max := 0
		if len(turns) > 0 {
			max = turns[len(turns)-1]
		}
		if n < 1 || n > max {
			return 0, fmt.Errorf("turn %d out of range (1..%d)", n, max)
		}
		return n, nil
	}
	for i, id := range meta.IDs {
		if id == ref {
			if turns[i] == 0 {
				return 0, fmt.Errorf("message %s is the system preamble, not part of a turn", ref)
			}
			return turns[i], nil
		}
	}
	return 0, fmt.Errorf("no message or turn %q", ref)
}

func backupSession(h, id string, msgs []any, meta sessionMeta) (string, error) {
	dir := backupDir(h, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := time.Now().UTC().Format("20060102T150405.000000000Z") + ".json"
	b, _ := json.Marshal(map[string]any{"version": 1, "messages": msgs, "ids": meta.IDs, "hashes": meta.Hashes})
	return name, writeAtomic(filepath.Join(dir, name), b, 0o600)
}

func applyEdit(h, id, action string, keepMsg func(i, turn int) bool, yes bool) (*HistEdit, error) {
	msgs, meta, st, err := loadSession(h, id)
	if err != nil {
		return nil, err
	}
	turns := turnOf(msgs)
	var kept []any
	var next sessionMeta
	next.Next, next.Revision = meta.Next, meta.Revision
	var removed []string
	for i, m := range msgs {
		if keepMsg(i, turns[i]) {
			kept = append(kept, m)
			next.IDs = append(next.IDs, meta.IDs[i])
			next.Hashes = append(next.Hashes, meta.Hashes[i])
		} else {
			removed = append(removed, meta.IDs[i])
		}
	}
	if err := checkIntegrity(kept); err != nil {
		return nil, fmt.Errorf("edit refused, it would break tool call integrity: %v", err)
	}
	res := &HistEdit{Session: id, Action: action, DryRun: !yes, Removed: removed, Before: len(msgs), After: len(kept), Revision: meta.Revision, Notice: histNotice}
	if !yes || len(removed) == 0 {
		res.DryRun = !yes
		return res, nil
	}
	bk, err := backupSession(h, id, msgs, meta)
	if err != nil {
		return nil, err
	}
	next.Revision++
	if kept == nil {
		kept = []any{}
	}
	if err := st.Save(id, kept); err != nil {
		return nil, err
	}
	if err := saveMeta(h, id, next); err != nil {
		return nil, err
	}
	res.Backup, res.Revision = bk, next.Revision
	return res, nil
}

// SessionRewind keeps turns 1..turn (turn is a number or a message ID) and removes the later ones.
// Without yes it only previews.
func SessionRewind(h, id, ref string, yes bool) (*HistEdit, error) {
	msgs, meta, _, err := loadSession(h, id)
	if err != nil {
		return nil, err
	}
	t, err := resolveTurn(ref, msgs, meta)
	if err != nil {
		return nil, err
	}
	return applyEdit(h, id, "rewind", func(_, turn int) bool { return turn <= t }, yes)
}

// SessionDrop removes whole turns (numbers or message IDs). A turn is removed as one unit so
// a tool call and its result can never be separated. Without yes it only previews.
func SessionDrop(h, id string, refs []string, yes bool) (*HistEdit, error) {
	msgs, meta, _, err := loadSession(h, id)
	if err != nil {
		return nil, err
	}
	drop := map[int]bool{}
	for _, r := range refs {
		t, err := resolveTurn(r, msgs, meta)
		if err != nil {
			return nil, err
		}
		drop[t] = true
	}
	return applyEdit(h, id, "drop", func(_, turn int) bool { return !drop[turn] }, yes)
}

// SessionBackups lists the backups of a session, oldest first.
func SessionBackups(h, id string) ([]string, error) {
	if err := validSessionID(id); err != nil {
		return nil, err
	}
	ents, _ := os.ReadDir(backupDir(h, id))
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names, nil
}

// SessionRestore puts a backup (default: the newest) back. The current history is backed up first.
func SessionRestore(h, id, backup string) (*HistEdit, error) {
	names, err := SessionBackups(h, id)
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no backups for session %q", id)
	}
	if backup == "" {
		backup = names[len(names)-1]
	}
	if strings.ContainsAny(backup, "/\\") {
		return nil, fmt.Errorf("invalid backup name")
	}
	b, err := os.ReadFile(filepath.Join(backupDir(h, id), backup))
	if err != nil {
		return nil, fmt.Errorf("backup %q: %v", backup, err)
	}
	var f struct {
		Messages []any    `json:"messages"`
		IDs      []string `json:"ids"`
		Hashes   []string `json:"hashes"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	st, err := openStore(h)
	if err != nil {
		return nil, err
	}
	cur, _ := st.Get(id)
	meta := loadMeta(h, id)
	if cur != nil {
		if _, err := backupSession(h, id, cur, reconcile(meta, cur)); err != nil {
			return nil, err
		}
	}
	if err := st.Save(id, f.Messages); err != nil {
		return nil, err
	}
	next := reconcile(sessionMeta{Next: meta.Next, Revision: meta.Revision, IDs: f.IDs, Hashes: f.Hashes}, f.Messages)
	next.Revision++
	if err := saveMeta(h, id, next); err != nil {
		return nil, err
	}
	return &HistEdit{Session: id, Action: "restore", Backup: backup, Before: len(cur), After: len(f.Messages), Revision: next.Revision, Notice: histNotice}, nil
}

// SessionBranch copies a session (optionally only turns 1..upTo) to a new ID.
func SessionBranch(h, id, newID, upTo string) (*HistEdit, error) {
	msgs, meta, st, err := loadSession(h, id)
	if err != nil {
		return nil, err
	}
	if err := validSessionID(newID); err != nil {
		return nil, err
	}
	if ex, _ := st.Get(newID); ex != nil {
		return nil, fmt.Errorf("session %q already exists", newID)
	}
	keep := msgs
	if upTo != "" {
		t, err := resolveTurn(upTo, msgs, meta)
		if err != nil {
			return nil, err
		}
		turns := turnOf(msgs)
		keep = nil
		for i, m := range msgs {
			if turns[i] <= t {
				keep = append(keep, m)
			}
		}
	}
	if err := checkIntegrity(keep); err != nil {
		return nil, err
	}
	if err := st.Save(newID, keep); err != nil {
		return nil, err
	}
	if err := saveMeta(h, newID, reconcile(sessionMeta{}, keep)); err != nil {
		return nil, err
	}
	return &HistEdit{Session: newID, Action: "branch", Before: len(msgs), After: len(keep), Notice: "copy of " + id + "; the original is unchanged"}, nil
}

// SessionRevision is the edit counter of a session (0 = never edited through askx).
func SessionRevision(h, id string) int { return loadMeta(h, id).Revision }
