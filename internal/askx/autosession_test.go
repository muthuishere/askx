package askx

import (
	"testing"
	"time"
)

func TestAutoSessionWindow(t *testing.T) {
	h, d := t.TempDir(), t.TempDir()
	t0 := time.Now()
	s1 := autoSession(h, d, t0)
	if s2 := autoSession(h, d, t0.Add(4*time.Minute)); s2 != s1 {
		t.Fatalf("within 5 min must continue: %s vs %s", s1, s2)
	}
	// the window counts from the previous question, not the first
	if s3 := autoSession(h, d, t0.Add(8*time.Minute)); s3 != s1 {
		t.Fatalf("4 min after the last question must continue")
	}
	s4 := autoSession(h, d, t0.Add(14*time.Minute))
	if s4 == s1 {
		t.Fatalf("over 5 min must start fresh")
	}
	if other := autoSession(h, t.TempDir(), t0.Add(14*time.Minute)); other == s4 {
		t.Fatalf("another folder must have its own session")
	}
	if _, err := clearFolderSession(h, d); err != nil {
		t.Fatal(err)
	}
	if s5 := autoSession(h, d, t0.Add(15*time.Minute)); s5 == s4 {
		t.Fatalf("clear must start fresh")
	}
}

func TestAutoSessionContinuesConversation(t *testing.T) {
	e := newEnv(t, text("first"), text("second"))
	m1, _ := e.run("", "remember FOO-42")
	m2, _ := e.run("", "what did I say?")
	if m1["session"] == nil || m1["session"] != m2["session"] {
		t.Fatalf("same folder within 5 min must share a session: %v / %v", m1, m2)
	}
	if len(e.llm.reqs[1]["messages"].([]any)) < 3 {
		t.Fatalf("history not sent: %v", e.llm.reqs[1]["messages"])
	}
}
