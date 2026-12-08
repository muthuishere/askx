package askx

import (
	"testing"

	tn "github.com/muthuishere/toolnexus/golang"
)

func seedSession(t *testing.T) (string, string) {
	t.Helper()
	h := t.TempDir()
	st, _ := tn.NewFileConversationStore(sessionDir(h))
	msgs := []any{
		map[string]any{"role": "system", "content": "sys"},
		map[string]any{"role": "user", "content": "one"},
		map[string]any{"role": "assistant", "content": "a1"},
		map[string]any{"role": "user", "content": "two: run tool"},
		map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{map[string]any{"id": "c1", "type": "function"}}},
		map[string]any{"role": "tool", "tool_call_id": "c1", "content": "result"},
		map[string]any{"role": "assistant", "content": "a2"},
		map[string]any{"role": "user", "content": "three"},
		map[string]any{"role": "assistant", "content": "a3"},
	}
	if err := st.Save("s", msgs); err != nil {
		t.Fatal(err)
	}
	return h, "s"
}

func TestHistoryListsStableIDs(t *testing.T) {
	h, id := seedSession(t)
	a, _, err := SessionMessages(h, id)
	if err != nil || len(a) != 9 || a[1].Turn != 1 || a[3].Turn != 2 || a[7].Turn != 3 {
		t.Fatalf("%v %+v", err, a)
	}
	b, _, _ := SessionMessages(h, id)
	for i := range a {
		if a[i].ID != b[i].ID {
			t.Fatal("ids must be stable across reads")
		}
	}
}

func TestRewindPreviewThenApplyWithBackup(t *testing.T) {
	h, id := seedSession(t)
	pre, err := SessionRewind(h, id, "1", false)
	if err != nil || !pre.DryRun || pre.After != 3 {
		t.Fatalf("%v %+v", err, pre)
	}
	if m, _, _ := SessionMessages(h, id); len(m) != 9 {
		t.Fatal("preview must not change anything")
	}
	r, err := SessionRewind(h, id, "1", true)
	if err != nil || r.Backup == "" || r.Revision != 1 {
		t.Fatalf("%v %+v", err, r)
	}
	m, _, _ := SessionMessages(h, id)
	if len(m) != 3 || m[2].Text != "a1" {
		t.Fatalf("%+v", m)
	}
	if SessionRevision(h, id) != 1 {
		t.Fatal("revision must bump")
	}
	// restore brings it back, and ids of the surviving prefix are unchanged
	if _, err := SessionRestore(h, id, ""); err != nil {
		t.Fatal(err)
	}
	m2, _, _ := SessionMessages(h, id)
	if len(m2) != 9 || m2[1].ID != m[1].ID {
		t.Fatalf("restore: %d msgs, id %s vs %s", len(m2), m2[1].ID, m[1].ID)
	}
}

func TestDropKeepsToolIntegrityAndIDs(t *testing.T) {
	h, id := seedSession(t)
	before, _, _ := SessionMessages(h, id)
	r, err := SessionDrop(h, id, []string{before[3].ID}, true) // message id inside turn 2
	if err != nil || len(r.Removed) != 4 {
		t.Fatalf("whole turn incl. tool call and result must go: %v %+v", err, r)
	}
	after, _, _ := SessionMessages(h, id)
	if len(after) != 5 {
		t.Fatalf("%d", len(after))
	}
	if after[3].ID != before[7].ID {
		t.Error("surviving messages keep their IDs after a delete")
	}
	msgs, _, _, _ := loadSession(h, id)
	if err := checkIntegrity(msgs); err != nil {
		t.Fatal(err)
	}
}

func TestIntegrityRefusesOrphans(t *testing.T) {
	bad := []any{
		map[string]any{"role": "user", "content": "x"},
		map[string]any{"role": "tool", "tool_call_id": "zz", "content": "r"},
	}
	if checkIntegrity(bad) == nil {
		t.Error("orphan tool result must fail")
	}
	open := []any{
		map[string]any{"role": "user", "content": "x"},
		map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"id": "c"}}},
		map[string]any{"role": "user", "content": "y"},
	}
	if checkIntegrity(open) == nil {
		t.Error("unanswered tool call must fail")
	}
}

func TestBranchAndSidecarsStayOutOfSessionList(t *testing.T) {
	h, id := seedSession(t)
	if _, err := SessionBranch(h, id, "s2", "2"); err != nil {
		t.Fatal(err)
	}
	if _, err := SessionBranch(h, id, "s2", ""); err == nil {
		t.Error("branch must not overwrite")
	}
	m, _, _ := SessionMessages(h, "s2")
	if len(m) != 7 {
		t.Fatalf("%d", len(m))
	}
	SessionRewind(h, id, "1", true)
	st, _ := tn.NewFileConversationStore(sessionDir(h))
	items, _ := st.List()
	if len(items) != 2 {
		t.Fatalf("sidecars/backups leaked into sessions/: %+v", items)
	}
	if _, _, err := SessionMessages(h, "../x"); err == nil {
		t.Error("path traversal must be rejected")
	}
}
