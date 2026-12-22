// A test of the life of a Key as a table, written from ADR 0062 §10 and ADR 0014
// §2 and §3 without sight of the implementation. It is in package seal because the
// types are not exported. It uses only the names that ADR 0062 §10 pins, and
// declares only test functions.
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
