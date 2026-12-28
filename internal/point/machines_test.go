package point

// Tests of the three machines and of the gate for changes, part P6c of ADR 0068.
//
// Spec: ADR 0068 §10 (State and policy), and V1, V16 and V17 of docs/vocabulary.md. Every edge, verdict and name here is
// written by hand from those tables, and none comes from the code.

import (
	"errors"
	"fmt"
	"math"
	"testing"

	"strata/internal/fsm"
)

// The states and the events of each machine, in the order of §10. The first one of each is 1.
var (
	testModes  = []mountMode{mountWritable, mountReadOnly, mountDiverged, mountHalted, mountClosed}
	testPhases = []pointPhase{phaseIdle, phaseBuilding, phaseStoring, phaseSwapping, phaseDoubt, phaseStopped}
	testStates = []storeHealth{healthAnswering, healthFailing}

	testModeEvents  = []mountEvent{mountDiverge, mountFault, mountClose}
	testPhaseEvents = []phaseEvent{phaseSeal, phaseUpload, phaseAttempt, phaseEnd, phaseGiveBack, phaseSwapDoubt, phaseIdleDoubt, phaseDoubtOver, phaseStop}
	testStateEvents = []healthEvent{healthPointFailed, healthPointLate, healthDoubtBegan, healthPointStored, healthDoubtCleared}
)

// testArc is one edge that a machine must have.
type testArc[S, E comparable] struct {
	from S
	on   E
	to   S
}

// testArcs fires every event from every state, each on a new machine. The machine must have exactly these edges. states and
// events have values that the machine does not know, too.
func testArcs[S, E comparable](t *testing.T, name string, table *fsm.Table[S, E], states []S, events []E, count int, want []testArc[S, E]) {
	t.Helper()
	if got := table.Name(); got != name {
		t.Errorf("the table has the name %q, want %q (ADR 0068 §10)", got, name)
	}
	if len(want) != count {
		t.Fatalf("the test itself has %d edges of %q, want %d", len(want), name, count)
	}
	if got := len(table.Edges()); got != count {
		t.Errorf("the table %q has %d edges, want %d (ADR 0068 §10)", name, got, count)
	}
	next := make(map[testArc[S, E]]S)
	for _, arc := range want {
		next[testArc[S, E]{from: arc.from, on: arc.on}] = arc.to
	}
	if len(next) != count {
		t.Fatalf("the test itself has an edge of %q twice", name)
	}
	for _, from := range states {
		for _, on := range events {
			m := fsm.NewMachine(table, from)
			gotFrom, gotTo, err := m.Fire(on)
			to, isEdge := next[testArc[S, E]{from: from, on: on}]
			if !isEdge {
				if !errors.Is(err, fsm.ErrIllegal) {
					t.Errorf("%q: %v on %v = %v, want an error that matches fsm.ErrIllegal (ADR 0068 §10)", name, from, on, err)
				}
				to = from
			} else if err != nil {
				t.Errorf("%q: %v on %v = %v, want nil (ADR 0068 §10)", name, from, on, err)
			}
			if gotFrom != from || gotTo != to || m.State() != to {
				t.Errorf("%q: %v on %v goes from %v to %v, and the state is %v then. Want %v to %v (ADR 0068 §10)", name, from, on, gotFrom, gotTo,
					m.State(), from, to)
			}
		}
	}
}

// TestEdges covers ADR 0068 §10: each machine has its edges and no other. A refused event changes nothing.
func TestEdges(t *testing.T) {
	t.Run("mode", func(t *testing.T) {
		testArcs(t, "mode", mountModes, append([]mountMode{0, 6, math.MaxUint32}, testModes...), append([]mountEvent{0, 4}, testModeEvents...), 6,
			[]testArc[mountMode, mountEvent]{
				{mountWritable, mountDiverge, mountDiverged},
				{mountWritable, mountFault, mountHalted},
				{mountWritable, mountClose, mountClosed},
				{mountReadOnly, mountClose, mountClosed},
				{mountDiverged, mountClose, mountClosed},
				{mountHalted, mountClose, mountClosed},
			})
	})
	t.Run("phase", func(t *testing.T) {
		testArcs(t, "phase", pointPhases, append([]pointPhase{0, 7}, testPhases...), append([]phaseEvent{0, 10}, testPhaseEvents...), 17,
			[]testArc[pointPhase, phaseEvent]{
				{phaseIdle, phaseSeal, phaseBuilding},
				{phaseBuilding, phaseUpload, phaseStoring},
				{phaseStoring, phaseAttempt, phaseSwapping},
				{phaseSwapping, phaseEnd, phaseIdle},
				{phaseDoubt, phaseEnd, phaseIdle},
				{phaseBuilding, phaseGiveBack, phaseIdle},
				{phaseStoring, phaseGiveBack, phaseIdle},
				{phaseSwapping, phaseGiveBack, phaseIdle},
				{phaseDoubt, phaseGiveBack, phaseIdle},
				{phaseSwapping, phaseSwapDoubt, phaseDoubt},
				{phaseIdle, phaseIdleDoubt, phaseDoubt},
				{phaseDoubt, phaseDoubtOver, phaseIdle},
				{phaseIdle, phaseStop, phaseStopped},
				{phaseBuilding, phaseStop, phaseStopped},
				{phaseStoring, phaseStop, phaseStopped},
				{phaseSwapping, phaseStop, phaseStopped},
				{phaseDoubt, phaseStop, phaseStopped},
			})
	})
	t.Run("health", func(t *testing.T) {
		testArcs(t, "health", storeHealths, append([]storeHealth{0, 3, math.MaxUint32}, testStates...), append([]healthEvent{0, 6}, testStateEvents...), 9,
			[]testArc[storeHealth, healthEvent]{
				{healthAnswering, healthPointFailed, healthFailing},
				{healthFailing, healthPointFailed, healthFailing},
				{healthAnswering, healthPointLate, healthFailing},
				{healthFailing, healthPointLate, healthFailing},
				{healthAnswering, healthDoubtBegan, healthFailing},
				{healthFailing, healthDoubtBegan, healthFailing},
				{healthAnswering, healthPointStored, healthAnswering},
				{healthFailing, healthPointStored, healthAnswering},
				{healthFailing, healthDoubtCleared, healthAnswering},
			})
	})
}

// TestGate covers ADR 0068 §10, The gate for changes. An unknown mode or health opens nothing.
func TestGate(t *testing.T) {
	for _, row := range []struct {
		mode                        mountMode
		answering, failing, unknown gateVerdict
	}{
		{mountWritable, gateOpen, gateHeld, gateReadOnly},
		{mountReadOnly, gateReadOnly, gateReadOnly, gateReadOnly},
		{mountDiverged, gateReadOnly, gateReadOnly, gateReadOnly},
		{mountHalted, gateReadOnly, gateReadOnly, gateReadOnly},
		{mountClosed, gateClosed, gateClosed, gateClosed},
		{0, gateReadOnly, gateReadOnly, gateReadOnly},
		{6, gateReadOnly, gateReadOnly, gateReadOnly},
		{math.MaxUint32, gateReadOnly, gateReadOnly, gateReadOnly},
	} {
		for _, column := range []struct {
			health storeHealth
			want   gateVerdict
		}{
			{healthAnswering, row.answering},
			{healthFailing, row.failing},
			{0, row.unknown},
			{3, row.unknown},
			{math.MaxUint32, row.unknown},
		} {
			if got := mayChange(row.mode, column.health); got != column.want {
				t.Errorf("mayChange(%v, %v) = %v, want %v (ADR 0068 §10)", row.mode, column.health, got, column.want)
			}
		}
	}
}

// testNumbered is a type of the machines or of the gate.
type testNumbered interface {
	~uint8 | ~uint32
	fmt.Stringer
}

// testNames checks the names of all values of one type, which are 1 and up, and those of values without a name.
func testNames[T testNumbered](t *testing.T, name string, values []T, want ...string) {
	t.Helper()
	if len(values) != len(want) {
		t.Fatalf("the test itself has %d values of %s, and %d names", len(values), name, len(want))
	}
	for i, v := range values {
		if uint64(v) != uint64(i+1) {
			t.Errorf("the constant of %s for %q is %d, want %d (ADR 0014 §3, ADR 0068 §10)", name, want[i], uint64(v), i+1)
		}
		if got := v.String(); got != want[i] {
			t.Errorf("%s %d has the name %q, want %q (ADR 0068 §10)", name, uint64(v), got, want[i])
		}
	}
	for _, v := range []T{0, T(len(values) + 1), ^T(0)} {
		if got, want := v.String(), fmt.Sprintf("%s(%d)", name, uint64(v)); got != want {
			t.Errorf("the unknown %s %d has the name %q, want %q (ADR 0014 §3, ADR 0068 §10)", name, uint64(v), got, want)
		}
	}
}

// TestNamesOfTheMachines covers ADR 0068 §10 and docs/vocabulary.md: String gives the bare name.
func TestNamesOfTheMachines(t *testing.T) {
	testNames(t, "mountMode", testModes, "Writable", "ReadOnly", "Diverged", "Halted", "Closed")
	testNames(t, "mountEvent", testModeEvents, "Diverge", "Fault", "Close")
	testNames(t, "pointPhase", testPhases, "Idle", "Building", "Storing", "Swapping", "Doubt", "Stopped")
	testNames(t, "phaseEvent", testPhaseEvents, "Seal", "Upload", "Attempt", "End", "GiveBack", "SwapDoubt", "IdleDoubt", "DoubtOver", "Stop")
	testNames(t, "storeHealth", testStates, "Answering", "Failing")
	testNames(t, "healthEvent", testStateEvents, "PointFailed", "PointLate", "DoubtBegan", "PointStored", "DoubtCleared")
	testNames(t, "gateVerdict", []gateVerdict{gateOpen, gateHeld, gateReadOnly, gateClosed}, "Open", "Held", "ReadOnly", "Closed")
}
