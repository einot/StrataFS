// Tests of the life of a Key, as a table and as what Destroy does to K, written
// from ADR 0062 §8 and §10 and ADR 0014 §2 and §3 without sight of the
// implementation. They are in package seal because the types are not exported, and
// because only this package can see that Destroy clears K. Beside the names that
// ADR 0062 §10 pins, they use the field held of Key and the field k of what it
// returns. The file declares only test functions.
package seal

import (
	"slices"
	"testing"

	"strata/internal/fsm"
)

func TestKeyStateTable(t *testing.T) {
	if got := keyStates.Name(); got != "key" {
		t.Errorf("the table's name is %q, want %q (ADR 0062 §10)", got, "key")
	}
	want := []fsm.Edge[keyState, keyEvent]{{From: keyLive, On: keyDestroy, To: keySpent}}
	if got := keyStates.Edges(); !slices.Equal(got, want) {
		t.Errorf("the table's edges are %v, want exactly %v (ADR 0062 §10)", got, want)
	}
}

func TestKeyStateStrings(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{keyLive.String(), "Live"},
		{keySpent.String(), "Spent"},
		{keyDestroy.String(), "Destroy"},
		{keyState(1).String(), "Live"},
		{keyState(2).String(), "Spent"},
		{keyEvent(1).String(), "Destroy"},
		{keyState(0).String(), "keyState(0)"},
		{keyState(3).String(), "keyState(3)"},
		{keyEvent(0).String(), "keyEvent(0)"},
		{keyEvent(2).String(), "keyEvent(2)"},
	} {
		if c.got != c.want {
			t.Errorf("String() = %q, want %q (ADR 0062 §10, ADR 0014 §3)", c.got, c.want)
		}
	}
}

// No message here prints the bytes. One goroutine runs the test, so it reads them
// without the Key's lock.
func TestDestroyClearsTheKey(t *testing.T) {
	var want [32]byte
	for i := range want {
		want[i] = byte(i + 1)
	}
	key, err := NewKey(want[:])
	if err != nil {
		t.Fatalf("NewKey of 32 bytes: %v, want a Key (ADR 0062 §13)", err)
	}
	if key.held().k != want {
		t.Fatal("a live Key does not hold the bytes given to NewKey, want them, or this test shows nothing (ADR 0062 §8)")
	}

	c := *key
	state := c.held()
	if err := key.Destroy(); err != nil {
		t.Fatalf("the first Destroy: %v, want no error (ADR 0062 §10)", err)
	}
	if state.k != ([32]byte{}) {
		t.Error("K is not 32 zero bytes after Destroy, want it cleared, also as a copy of the Key sees it (ADR 0062 §8, §10)")
	}

	if err := key.Destroy(); err == nil {
		t.Error("the second Destroy gave no error, want one (ADR 0062 §10)")
	}
	if state.k != ([32]byte{}) {
		t.Error("K is not 32 zero bytes after a second Destroy, want no change (ADR 0062 §10)")
	}
}
