package askx

import "testing"

func TestWarmNameChangesAfterEdit(t *testing.T) {
	h, id := seedSession(t)
	if warmName(h, "p", "") != "p" {
		t.Error("no session keeps the plain name")
	}
	a := warmName(h, "p", id)
	if _, err := SessionRewind(h, id, "1", true); err != nil {
		t.Fatal(err)
	}
	b := warmName(h, "p", id)
	if a == b {
		t.Fatalf("an edited session must not reuse the old warm backend session: %s", a)
	}
	if warmSessionKey(a, Profile{}, ".") == warmSessionKey(b, Profile{}, ".") {
		t.Error("warm keys must differ")
	}
}
