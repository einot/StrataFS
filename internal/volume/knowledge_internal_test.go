package volume

// Test 41 of ADR 0067 §13: the table of §10, compared edge by edge, and the texts of its
// states and events. It is written from the ADR, without reading the code.

import (
	"fmt"
	"testing"
)

func TestFsinfoStatesTable(t *testing.T) {
	if got := fsinfoStates.Name(); got != "fsinfoKnowledge" {
		t.Errorf("the name of the table is %q, want %q (ADR 0067 §10)", got, "fsinfoKnowledge")
	}

	type edge struct {
		from fsinfoState
		on   fsinfoEvent
		to   fsinfoState
	}
	want := map[edge]bool{
		{fsinfoKnown, fsinfoSwapOK, fsinfoKnown}:           true,
		{fsinfoKnown, fsinfoSwapUnknown, fsinfoInDoubt}:    true,
		{fsinfoInDoubt, fsinfoProbeOurs, fsinfoKnown}:      true,
		{fsinfoInDoubt, fsinfoProbeUnchanged, fsinfoKnown}: true,
		{fsinfoInDoubt, fsinfoProbeEarlier, fsinfoKnown}:   true,
	}
	if len(want) != 5 {
		t.Fatalf("the constants give %d different edges, want the 5 of ADR 0067 §10", len(want))
	}
	seen := make(map[edge]bool)
	for _, e := range fsinfoStates.Edges() {
		got := edge{e.From, e.On, e.To}
		if !want[got] {
			t.Errorf("the table has the edge %v --%v--> %v, which ADR 0067 §10 does not have", e.From, e.On, e.To)
		}
		if seen[got] {
			t.Errorf("the table has the edge %v --%v--> %v twice (ADR 0067 §10)", e.From, e.On, e.To)
		}
		seen[got] = true
	}
	for e := range want {
		if !seen[e] {
			t.Errorf("the table lacks the edge %v --%v--> %v (ADR 0067 §10)", e.from, e.on, e.to)
		}
	}
}

func TestFsinfoStateAndEventStrings(t *testing.T) {
	for _, tc := range []struct {
		value fmt.Stringer
		want  string
	}{
		{fsinfoKnown, "Known"},
		{fsinfoInDoubt, "InDoubt"},
		{fsinfoState(9), "fsinfoState(9)"},
		{fsinfoSwapOK, "SwapOK"},
		{fsinfoSwapUnknown, "SwapUnknown"},
		{fsinfoProbeOurs, "ProbeOurs"},
		{fsinfoProbeUnchanged, "ProbeUnchanged"},
		{fsinfoProbeEarlier, "ProbeEarlier"},
		{fsinfoEvent(9), "fsinfoEvent(9)"},
	} {
		if got := tc.value.String(); got != tc.want {
			t.Errorf("String of a %T = %q, want %q (ADR 0067 §10)", tc.value, got, tc.want)
		}
	}
}
