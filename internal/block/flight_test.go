package block

// Clean-room tests for the tables of the flights and of the layer, and for the pool. They
// are written from ADR 0063 §9, §12, §15, §16 and §19, without reading the code.
//
// Of the properties of ADR 0063 §15, this file covers:
//   - 25, whole: every sequence of events on three blocks, with the exact edges of
//     flightPhase and layerPhase.
//
// The other properties of the scheduler are in scheduler_test.go. P6 and P7 show those
// again through the Layer.

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"strata/internal/fsm"
)

// tableTestEdge is one edge of a table of ADR 0063.
type tableTestEdge[S, E comparable] struct {
	from S
	on   E
	to   S
}

// checkTableEdges checks that got holds exactly the edges of want, and none twice.
func checkTableEdges[S, E comparable](t *testing.T, section string, got, want []tableTestEdge[S, E]) {
	t.Helper()
	seen := make(map[tableTestEdge[S, E]]bool)
	for _, e := range got {
		if !slices.Contains(want, e) {
			t.Errorf("ADR 0063 %s: the table has the edge %v --%v--> %v, which the ADR does not have", section, e.from, e.on, e.to)
		}
		if seen[e] {
			t.Errorf("ADR 0063 %s: the table has the edge %v --%v--> %v twice", section, e.from, e.on, e.to)
		}
		seen[e] = true
	}
	for _, e := range want {
		if !seen[e] {
			t.Errorf("ADR 0063 %s: the table lacks the edge %v --%v--> %v", section, e.from, e.on, e.to)
		}
	}
}

// T1.
func TestFlightPhasesTable(t *testing.T) {
	if got := flightPhases.Name(); got != "flightPhase" {
		t.Errorf("ADR 0063 §9: the table's name is %q, want %q", got, "flightPhase")
	}
	want := []tableTestEdge[flightPhase, flightEvent]{
		{flightQueuedPrefetch, flightPromote, flightQueuedDemand},
		{flightQueuedPrefetch, flightAdmit, flightRunningPrefetch},
		{flightQueuedPrefetch, flightAbandon, flightDone},
		{flightQueuedDemand, flightAdmit, flightRunningDemand},
		{flightQueuedDemand, flightAbandon, flightDone},
		{flightRunningPrefetch, flightPromote, flightRunningDemand},
		{flightRunningPrefetch, flightAbandon, flightLeavingPrefetch},
		{flightRunningPrefetch, flightSettle, flightDone},
		{flightRunningDemand, flightAbandon, flightLeavingDemand},
		{flightRunningDemand, flightSettle, flightDone},
		{flightLeavingPrefetch, flightSettle, flightDone},
		{flightLeavingDemand, flightSettle, flightDone},
	}
	var got []tableTestEdge[flightPhase, flightEvent]
	for _, e := range flightPhases.Edges() {
		got = append(got, tableTestEdge[flightPhase, flightEvent]{e.From, e.On, e.To})
	}
	checkTableEdges(t, "§9", got, want)
}

// T2.
func TestLayerPhasesTable(t *testing.T) {
	if got := layerPhases.Name(); got != "layerPhase" {
		t.Errorf("ADR 0063 §12: the table's name is %q, want %q", got, "layerPhase")
	}
	want := []tableTestEdge[layerPhase, layerEvent]{
		{layerServing, layerStopPrefetch, layerQuiet},
		{layerQuiet, layerStopPrefetch, layerQuiet},
		{layerClosed, layerStopPrefetch, layerClosed},
		{layerServing, layerClose, layerClosed},
		{layerQuiet, layerClose, layerClosed},
		{layerClosed, layerClose, layerClosed},
	}
	var got []tableTestEdge[layerPhase, layerEvent]
	for _, e := range layerPhases.Edges() {
		got = append(got, tableTestEdge[layerPhase, layerEvent]{e.From, e.On, e.To})
	}
	checkTableEdges(t, "§12", got, want)
}

// T3.
func TestFlightAndLayerStrings(t *testing.T) {
	cases := []struct {
		value  fmt.Stringer
		number fmt.Stringer
		want   string
	}{
		{flightQueuedPrefetch, flightPhase(1), "QueuedPrefetch"},
		{flightQueuedDemand, flightPhase(2), "QueuedDemand"},
		{flightRunningPrefetch, flightPhase(3), "RunningPrefetch"},
		{flightRunningDemand, flightPhase(4), "RunningDemand"},
		{flightLeavingPrefetch, flightPhase(5), "LeavingPrefetch"},
		{flightLeavingDemand, flightPhase(6), "LeavingDemand"},
		{flightDone, flightPhase(7), "Done"},
		{flightPhase(0), flightPhase(0), "flightPhase(0)"},
		{flightPhase(8), flightPhase(8), "flightPhase(8)"},

		{flightPromote, flightEvent(1), "Promote"},
		{flightAdmit, flightEvent(2), "Admit"},
		{flightAbandon, flightEvent(3), "Abandon"},
		{flightSettle, flightEvent(4), "Settle"},
		{flightEvent(0), flightEvent(0), "flightEvent(0)"},
		{flightEvent(5), flightEvent(5), "flightEvent(5)"},

		{layerServing, layerPhase(1), "Serving"},
		{layerQuiet, layerPhase(2), "Quiet"},
		{layerClosed, layerPhase(3), "Closed"},
		{layerPhase(0), layerPhase(0), "layerPhase(0)"},
		{layerPhase(4), layerPhase(4), "layerPhase(4)"},

		{layerStopPrefetch, layerEvent(1), "StopPrefetch"},
		{layerClose, layerEvent(2), "Close"},
		{layerEvent(0), layerEvent(0), "layerEvent(0)"},
		{layerEvent(3), layerEvent(3), "layerEvent(3)"},
	}
	for _, c := range cases {
		if got := c.value.String(); got != c.want {
			t.Errorf("ADR 0063 §19: a %T has the String %q, want %q", c.value, got, c.want)
		}
		if c.value != c.number {
			t.Errorf("ADR 0063 §19: the constant %s does not have its pinned number", c.want)
		}
	}
}

// namedTestPool is a pool whose flights have names. A step is written as text, such as
// "start b c, cancel a", and as "" if it is empty. Start keeps its order. The order of the
// other two is not pinned, so their names are sorted.
type namedTestPool struct {
	t       *testing.T
	p       *pool
	flights map[string]*flight
	names   map[*flight]string
}

func newNamedTestPool(t *testing.T, slots int, budget int64, maxWaiting int) *namedTestPool {
	return &namedTestPool{
		t:       t,
		p:       newPool(slots, budget, maxWaiting),
		flights: make(map[string]*flight),
		names:   make(map[*flight]string),
	}
}

func (n *namedTestPool) text(s poolStep) string {
	var parts []string
	add := func(verb string, flights []*flight, ordered bool) {
		if len(flights) == 0 {
			return
		}
		var names []string
		for _, f := range flights {
			name, ok := n.names[f]
			if !ok {
				name = "(unknown)"
			}
			names = append(names, name)
		}
		if !ordered {
			slices.Sort(names)
		}
		parts = append(parts, verb+" "+strings.Join(names, " "))
	}
	add("start", s.Start, true)
	add("cancel", s.Cancel, false)
	add("drop", s.Drop, false)
	return strings.Join(parts, ", ")
}

// result checks what one event returned.
func (n *namedTestPool) result(call string, s poolStep, err error, want string) {
	n.t.Helper()
	if err != nil {
		n.t.Fatalf("ADR 0063 §9: %s gives the error %v, want none", call, err)
	}
	if got := n.text(s); got != want {
		n.t.Fatalf("ADR 0063 §9: the step of %s is %q, want %q", call, got, want)
	}
}

func (n *namedTestPool) add(name string, f *flight) {
	n.t.Helper()
	if f == nil {
		n.t.Fatalf("ADR 0063 §19: the new flight %s is nil", name)
	}
	n.flights[name] = f
	n.names[f] = name
}

func (n *namedTestPool) demand(name string, need int64, want string) {
	n.t.Helper()
	f, s, err := n.p.demand(need)
	n.add(name, f)
	n.result("demand "+name, s, err, want)
}

func (n *namedTestPool) prefetch(name string, need int64, want string) {
	n.t.Helper()
	f, outcome, s, err := n.p.prefetch(need)
	if outcome != prefetchQueued {
		n.t.Fatalf("ADR 0063 §9: prefetch %s has the outcome %d, want prefetchQueued", name, outcome)
	}
	n.add(name, f)
	n.result("prefetch "+name, s, err, want)
}

// refuse checks that a new prefetch is refused, and that this changes nothing.
func (n *namedTestPool) refuse(need int64, want prefetchOutcome) {
	n.t.Helper()
	before := n.p.counts()
	f, outcome, s, err := n.p.prefetch(need)
	n.result(fmt.Sprintf("a refused prefetch of need %d", need), s, err, "")
	if f != nil || outcome != want {
		n.t.Errorf("ADR 0063 §9: a prefetch of need %d gives a flight: %v, and the outcome %d, want no flight and %d", need, f != nil, outcome, want)
	}
	if after := n.p.counts(); after != before {
		n.t.Errorf("ADR 0063 §9: a refused prefetch changed the counts from %+v to %+v", before, after)
	}
}

func (n *namedTestPool) joinDemand(name, want string) {
	n.t.Helper()
	s, err := n.p.joinDemand(n.flights[name])
	n.result("joinDemand "+name, s, err, want)
}

func (n *namedTestPool) joinPrefetch(name string, want bool) {
	n.t.Helper()
	kept, err := n.p.joinPrefetch(n.flights[name])
	if err != nil || kept != want {
		n.t.Fatalf("ADR 0063 §9: joinPrefetch %s = %v, %v, want %v, nil", name, kept, err, want)
	}
}

func (n *namedTestPool) leaveDemand(name, want string) {
	n.t.Helper()
	s, err := n.p.leaveDemand(n.flights[name])
	n.result("leaveDemand "+name, s, err, want)
}

func (n *namedTestPool) leavePrefetch(name, want string) {
	n.t.Helper()
	s, err := n.p.leavePrefetch(n.flights[name])
	n.result("leavePrefetch "+name, s, err, want)
}

func (n *namedTestPool) settle(name, want string) {
	n.t.Helper()
	s, err := n.p.settle(n.flights[name])
	n.result("settle "+name, s, err, want)
	n.phase(name, flightDone)
}

func (n *namedTestPool) phase(name string, want flightPhase) {
	n.t.Helper()
	if got := n.flights[name].phase(); got != want {
		n.t.Errorf("ADR 0063 §9: the phase of %s is %v, want %v", name, got, want)
	}
}

func (n *namedTestPool) wanted(name string, waiters, requests int) {
	n.t.Helper()
	if w, r := n.flights[name].wanted(); w != waiters || r != requests {
		n.t.Errorf("ADR 0063 §9: wanted() of %s = (%d, %d), want (%d, %d)", name, w, r, waiters, requests)
	}
}

// counts checks every count except those of the waiters and the requests.
func (n *namedTestPool) counts(running, runningPrefetch int, bytes, prefetchBytes int64, waitingDemand, waitingPrefetch int) {
	n.t.Helper()
	got := n.p.counts()
	want := poolCounts{
		Running:         running,
		RunningPrefetch: runningPrefetch,
		Bytes:           bytes,
		PrefetchBytes:   prefetchBytes,
		WaitingDemand:   waitingDemand,
		WaitingPrefetch: waitingPrefetch,
		Waiters:         got.Waiters,
		Requests:        got.Requests,
	}
	if got != want {
		n.t.Errorf("ADR 0063 §9: counts() = %+v, want %+v", got, want)
	}
}

func (n *namedTestPool) allZero() {
	n.t.Helper()
	if got := n.p.counts(); got != (poolCounts{}) {
		n.t.Errorf("ADR 0063 §9: counts() = %+v at the end, want every count 0", got)
	}
}

// P1.
func TestPoolStartsDemandInOrder(t *testing.T) {
	n := newNamedTestPool(t, 1, 100, 256)
	n.demand("a", 2, "start a")
	n.demand("b", 2, "")
	n.demand("c", 2, "")
	n.counts(1, 0, 2, 0, 2, 0)
	n.phase("a", flightRunningDemand)
	n.phase("b", flightQueuedDemand)
	n.settle("a", "start b")
	n.settle("b", "start c")
	n.settle("c", "")
	n.allZero()
}

// P2.
func TestPoolNeverPassesTheHeadOfTheDemandQueue(t *testing.T) {
	n := newNamedTestPool(t, 4, 10, 256)
	n.demand("a", 6, "start a")
	n.demand("b", 6, "")
	n.demand("c", 2, "")
	n.counts(1, 0, 6, 0, 2, 0)
	n.settle("a", "start b c")
}

// P3.
func TestPoolNeverPassesTheHeadOfThePrefetchQueue(t *testing.T) {
	n := newNamedTestPool(t, 4, 8, 256)
	n.prefetch("a", 3, "start a")
	n.prefetch("b", 2, "")
	n.prefetch("c", 1, "")
	n.counts(1, 1, 3, 3, 0, 2)
	n.settle("a", "start b c")
	n.counts(2, 2, 3, 3, 0, 0)
}

// P4.
func TestPoolRefusesPrefetches(t *testing.T) {
	t.Run("one slot", func(t *testing.T) {
		n := newNamedTestPool(t, 1, 8, 256)
		n.refuse(9, prefetchNoShare)
	})
	t.Run("half of the bytes", func(t *testing.T) {
		n := newNamedTestPool(t, 4, 8, 256)
		n.refuse(5, prefetchTooLarge)
		n.prefetch("a", 4, "start a")
	})
	t.Run("halves are rounded down", func(t *testing.T) {
		n := newNamedTestPool(t, 3, 9, 256)
		n.refuse(5, prefetchTooLarge)
		n.prefetch("a", 4, "start a")
		n.prefetch("b", 4, "")
		n.counts(1, 1, 4, 4, 0, 1)
	})
	t.Run("a full queue", func(t *testing.T) {
		n := newNamedTestPool(t, 2, 100, 2)
		n.prefetch("a", 2, "start a")
		n.prefetch("b", 2, "")
		n.prefetch("c", 2, "")
		n.refuse(2, prefetchQueueFull)
		n.refuse(51, prefetchTooLarge)
		n.leavePrefetch("b", "drop b")
		n.phase("b", flightDone)
		n.prefetch("d", 2, "")
		n.counts(1, 1, 2, 2, 0, 2)
	})
}

// P5.
func TestPoolStartsNoPrefetchWhileDemandWaits(t *testing.T) {
	n := newNamedTestPool(t, 2, 10, 256)
	n.demand("d1", 6, "start d1")
	n.demand("d2", 6, "")
	n.prefetch("p", 2, "")
	n.counts(1, 0, 6, 0, 1, 1)
	n.settle("d1", "start d2 p")
}

// P6.
func TestPoolPromotesAWaitingPrefetch(t *testing.T) {
	n := newNamedTestPool(t, 2, 100, 256)
	n.prefetch("p1", 2, "start p1")
	n.demand("d1", 2, "start d1")
	n.prefetch("p2", 2, "")
	n.prefetch("p3", 2, "")
	n.demand("d2", 2, "")
	n.joinDemand("p3", "")
	n.phase("p3", flightQueuedDemand)
	n.counts(2, 1, 4, 2, 2, 1)
	n.settle("d1", "start d2")
	n.settle("d2", "start p3")
	n.phase("p3", flightRunningDemand)
	n.settle("p3", "")
	n.settle("p1", "start p2")
}

// P7.
func TestPoolPromotesARunningPrefetchForGood(t *testing.T) {
	n := newNamedTestPool(t, 4, 100, 256)
	n.prefetch("p1", 2, "start p1")
	n.prefetch("p2", 2, "start p2")
	n.prefetch("p3", 2, "")
	n.joinDemand("p1", "start p3")
	n.phase("p1", flightRunningDemand)
	n.counts(3, 2, 6, 4, 0, 0)
	n.leaveDemand("p1", "")
	n.phase("p1", flightRunningDemand)
	n.leavePrefetch("p1", "cancel p1")
	n.phase("p1", flightLeavingDemand)
	n.counts(3, 2, 6, 4, 0, 0)
	n.settle("p1", "")
	n.counts(2, 2, 4, 4, 0, 0)
}

// P8.
func TestPoolAbandonsAFlightThatNothingWants(t *testing.T) {
	t.Run("running", func(t *testing.T) {
		n := newNamedTestPool(t, 2, 100, 256)
		n.prefetch("p1", 2, "start p1")
		n.prefetch("p2", 2, "")
		n.leavePrefetch("p1", "cancel p1")
		n.phase("p1", flightLeavingPrefetch)
		n.phase("p2", flightQueuedPrefetch)
		n.counts(1, 1, 2, 2, 0, 1)
		n.settle("p1", "start p2")
	})
	t.Run("waiting", func(t *testing.T) {
		n := newNamedTestPool(t, 4, 10, 256)
		n.demand("a", 6, "start a")
		n.demand("b", 6, "")
		n.demand("c", 2, "")
		n.leaveDemand("b", "start c, drop b")
		n.phase("b", flightDone)
	})
}

// P9.
func TestPoolStartsALargeFlightAlone(t *testing.T) {
	n := newNamedTestPool(t, 4, 4, 256)
	n.demand("a", 2, "start a")
	n.demand("b", 6, "")
	n.demand("c", 1, "")
	n.settle("a", "start b")
	n.counts(1, 0, 6, 0, 1, 0)
	n.settle("b", "start c")
}

// P10.
func TestPoolKeepsAFlightUntilTheLastWaiterLeaves(t *testing.T) {
	n := newNamedTestPool(t, 4, 100, 256)
	n.demand("a", 2, "start a")
	n.joinDemand("a", "")
	n.joinDemand("a", "")
	n.wanted("a", 3, 0)
	n.leaveDemand("a", "")
	n.leaveDemand("a", "")
	n.phase("a", flightRunningDemand)
	n.leaveDemand("a", "cancel a")
	n.phase("a", flightLeavingDemand)
	n.wanted("a", 0, 0)
}

// P11.
func TestPoolKeepsFourPrefetchRequests(t *testing.T) {
	if maxPrefetchRequests != 4 {
		t.Errorf("ADR 0063 §9: maxPrefetchRequests is %d, want 4", maxPrefetchRequests)
	}
	n := newNamedTestPool(t, 4, 100, 256)
	n.prefetch("a", 2, "start a")
	for range 3 {
		n.joinPrefetch("a", true)
	}
	n.joinPrefetch("a", false)
	n.wanted("a", 0, 4)
	n.phase("a", flightRunningPrefetch)
	for range 3 {
		n.leavePrefetch("a", "")
	}
	n.leavePrefetch("a", "cancel a")
	n.phase("a", flightLeavingPrefetch)
}

// P12.
func TestPoolWithdrawPrefetches(t *testing.T) {
	n := newNamedTestPool(t, 4, 100, 256)
	n.prefetch("p1", 2, "start p1")
	n.prefetch("p2", 2, "start p2")
	n.joinDemand("p2", "")
	n.prefetch("p3", 2, "start p3")
	n.prefetch("p4", 2, "")
	n.prefetch("p5", 2, "")
	n.joinDemand("p5", "start p5")
	n.leaveDemand("p5", "")
	n.wanted("p5", 0, 1)
	n.counts(4, 2, 8, 4, 0, 1)

	s, err := n.p.withdrawPrefetches()
	n.result("withdrawPrefetches", s, err, "cancel p1 p3 p5, drop p4")
	n.phase("p2", flightRunningDemand)
	n.wanted("p2", 1, 0)
	n.counts(4, 2, 8, 4, 0, 0)
}

// P13.
func TestPoolWithdrawAll(t *testing.T) {
	n := newNamedTestPool(t, 1, 100, 256)
	n.demand("a", 2, "start a")
	n.demand("b", 2, "")
	s, err := n.p.withdrawAll()
	n.result("withdrawAll", s, err, "cancel a, drop b")
	n.phase("a", flightLeavingDemand)
	n.phase("b", flightDone)
	n.settle("a", "")
	n.allZero()
}

// P14.
func TestPoolRefusesIllegalEvents(t *testing.T) {
	// The pool has one flight in each state that a case needs. "leaving" and "prefetch" hold
	// the two slots, and "demand" waits.
	setUp := func(t *testing.T) *namedTestPool {
		n := newNamedTestPool(t, 2, 100, 256)
		n.demand("done", 2, "start done")
		n.settle("done", "")
		n.demand("leaving", 2, "start leaving")
		n.leaveDemand("leaving", "cancel leaving")
		n.prefetch("prefetch", 2, "start prefetch")
		n.demand("demand", 2, "")
		return n
	}
	joinPrefetch := func(p *pool, f *flight) (poolStep, error) {
		kept, err := p.joinPrefetch(f)
		if kept {
			return poolStep{}, errors.New("the request was kept")
		}
		return poolStep{}, err
	}
	cases := []struct {
		name  string
		on    string
		event func(p *pool, f *flight) (poolStep, error)
	}{
		{"joinDemand of a leaving flight", "leaving", (*pool).joinDemand},
		{"joinPrefetch of a leaving flight", "leaving", joinPrefetch},
		{"joinDemand of a done flight", "done", (*pool).joinDemand},
		{"joinPrefetch of a done flight", "done", joinPrefetch},
		{"settle of a waiting flight", "demand", (*pool).settle},
		{"settle twice", "done", (*pool).settle},
		{"leaveDemand with no waiter", "prefetch", (*pool).leaveDemand},
		{"leavePrefetch with no request", "demand", (*pool).leavePrefetch},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			n := setUp(t)
			type state struct {
				phase             flightPhase
				waiters, requests int
			}
			look := func() map[string]state {
				all := make(map[string]state)
				for name, f := range n.flights {
					w, r := f.wanted()
					all[name] = state{f.phase(), w, r}
				}
				return all
			}
			counts, states := n.p.counts(), look()
			s, err := c.event(n.p, n.flights[c.on])
			if !errors.Is(err, fsm.ErrIllegal) {
				t.Errorf("ADR 0063 §9, §19: the error is %v, want one that wraps fsm.ErrIllegal", err)
			}
			if got := n.text(s); got != "" {
				t.Errorf("ADR 0063 §19: the step of an illegal event is %q, want an empty one", got)
			}
			if after := n.p.counts(); after != counts {
				t.Errorf("ADR 0063 §19: an illegal event changed the counts from %+v to %+v", counts, after)
			}
			for name, after := range look() {
				if after != states[name] {
					t.Errorf("ADR 0063 §19: an illegal event changed the flight %s from %+v to %+v", name, states[name], after)
				}
			}
		})
	}
}

// P16. The budget is large, so only the slots can stop a prefetch.
func TestPoolRoundsHalfOfTheSlotsDown(t *testing.T) {
	t.Run("3 slots", func(t *testing.T) {
		n := newNamedTestPool(t, 3, 100, 256)
		n.prefetch("a", 2, "start a")
		n.prefetch("b", 2, "")
		n.counts(1, 1, 2, 2, 0, 1)
	})
	t.Run("5 slots", func(t *testing.T) {
		n := newNamedTestPool(t, 5, 100, 256)
		n.prefetch("a", 2, "start a")
		n.prefetch("b", 2, "start b")
		n.prefetch("c", 2, "")
		n.counts(2, 2, 4, 4, 0, 1)
	})
}

func isQueuedTestPhase(p flightPhase) bool {
	return p == flightQueuedPrefetch || p == flightQueuedDemand
}

func isRunningTestPhase(p flightPhase) bool {
	return p == flightRunningPrefetch || p == flightRunningDemand
}

func isLeavingTestPhase(p flightPhase) bool {
	return p == flightLeavingPrefetch || p == flightLeavingDemand
}

// holdsTestSlot reports whether a flight in phase p holds a slot and its memory.
func holdsTestSlot(p flightPhase) bool {
	return isRunningTestPhase(p) || isLeavingTestPhase(p)
}

func isDemandTestPhase(p flightPhase) bool {
	return p == flightQueuedDemand || p == flightRunningDemand || p == flightLeavingDemand
}

// poolWalkOp is a kind of event of property 25.
type poolWalkOp int

const (
	walkDemand poolWalkOp = iota
	walkPrefetch
	walkLeaveDemand
	walkLeavePrefetch
	walkSettle
	walkWithdrawPrefetches
	walkWithdrawAll
)

// poolWalkEvent is one event. n is a block for the first two kinds, a flight for the next
// three, and unused for the withdrawals. Both count from 0, and print from 1.
type poolWalkEvent struct {
	op poolWalkOp
	n  int
}

func (e poolWalkEvent) String() string {
	switch e.op {
	case walkDemand:
		return fmt.Sprintf("demand-block-%d", e.n+1)
	case walkPrefetch:
		return fmt.Sprintf("prefetch-block-%d", e.n+1)
	case walkLeaveDemand:
		return fmt.Sprintf("leaveDemand-flight-%d", e.n+1)
	case walkLeavePrefetch:
		return fmt.Sprintf("leavePrefetch-flight-%d", e.n+1)
	case walkSettle:
		return fmt.Sprintf("settle-flight-%d", e.n+1)
	case walkWithdrawPrefetches:
		return "withdrawPrefetches"
	default:
		return "withdrawAll"
	}
}

const poolWalkMaxWaiting = 256

// poolWalkSize is one row of the table of ADR 0063 §19.
type poolWalkSize struct {
	slots  int
	budget int64
	needs  [3]int64
	events int
}

// poolWalkFlight is what the test itself knows of a flight.
type poolWalkFlight struct {
	f                 *flight
	block             int
	need              int64
	demand            bool
	waiters, requests int
}

// poolWalk is one pool that is driven through one sequence.
type poolWalk struct {
	t                 *testing.T
	size              poolWalkSize
	done              []poolWalkEvent
	p                 *pool
	flights           []*poolWalkFlight
	demandQ           []*poolWalkFlight
	prefetchQ         []*poolWalkFlight
	used              [3]bool
	noPrefetch, noAsk bool
	refused           bool
}

func (w *poolWalk) fail(format string, args ...any) {
	w.t.Helper()
	w.t.Fatalf("ADR 0063 §9, §15 property 25: %s\nslots %d, budget %d, needs %v\nsequence: %v",
		fmt.Sprintf(format, args...), w.size.slots, w.size.budget, w.size.needs, w.done)
}

// joinable returns the flight of a block that can be joined, or nil.
func (w *poolWalk) joinable(block int) *poolWalkFlight {
	for _, f := range w.flights {
		if ph := f.f.phase(); f.block == block && (isQueuedTestPhase(ph) || isRunningTestPhase(ph)) {
			return f
		}
	}
	return nil
}

func (w *poolWalk) add(f *flight, block int, demand bool) *poolWalkFlight {
	w.t.Helper()
	if f == nil {
		w.fail("the new flight is nil")
	}
	wf := &poolWalkFlight{f: f, block: block, need: w.size.needs[block], demand: demand}
	w.flights = append(w.flights, wf)
	w.used[block] = true
	return wf
}

func withoutTestFlight(queue []*poolWalkFlight, f *flight) []*poolWalkFlight {
	return slices.DeleteFunc(queue, func(q *poolWalkFlight) bool { return q.f == f })
}

// refusal returns the outcome that the rules give to a new prefetch.
func (w *poolWalk) refusal(need int64) prefetchOutcome {
	switch {
	case w.size.slots/2 == 0:
		return prefetchNoShare
	case need > w.size.budget/2:
		return prefetchTooLarge
	case len(w.prefetchQ) >= poolWalkMaxWaiting:
		return prefetchQueueFull
	}
	return prefetchQueued
}

// apply makes one event, and moves the test's own queues. It checks what the step says
// against the phases (check 5) and against the queues (check 4).
func (w *poolWalk) apply(e poolWalkEvent) {
	w.t.Helper()
	w.done = append(w.done, e)
	before := make([]flightPhase, len(w.flights))
	for i, f := range w.flights {
		before[i] = f.f.phase()
	}

	var step poolStep
	var err error
	switch e.op {
	case walkDemand:
		if f := w.joinable(e.n); f != nil {
			waiting := f.f.phase() == flightQueuedPrefetch
			step, err = w.p.joinDemand(f.f)
			f.waiters++
			f.demand = true
			if waiting {
				w.prefetchQ = withoutTestFlight(w.prefetchQ, f.f)
				w.demandQ = append(w.demandQ, f)
			}
		} else {
			var made *flight
			made, step, err = w.p.demand(w.size.needs[e.n])
			f := w.add(made, e.n, true)
			f.waiters = 1
			w.demandQ = append(w.demandQ, f)
		}
	case walkPrefetch:
		if f := w.joinable(e.n); f != nil {
			room := f.requests < 4
			var kept bool
			kept, err = w.p.joinPrefetch(f.f)
			if kept != room {
				w.fail("joinPrefetch reports kept %v, want %v", kept, room)
			}
			if kept {
				f.requests++
			}
			break
		}
		counts := w.p.counts()
		want := w.refusal(w.size.needs[e.n])
		var made *flight
		var outcome prefetchOutcome
		made, outcome, step, err = w.p.prefetch(w.size.needs[e.n])
		if outcome != want {
			w.fail("prefetch has the outcome %d, want %d", outcome, want)
		}
		if want != prefetchQueued {
			if after := w.p.counts(); made != nil || after != counts {
				w.fail("a refused prefetch gives a flight: %v, and changed the counts from %+v to %+v", made != nil, counts, after)
			}
			w.refused = true
			break
		}
		f := w.add(made, e.n, false)
		f.requests = 1
		w.prefetchQ = append(w.prefetchQ, f)
	case walkLeaveDemand:
		step, err = w.p.leaveDemand(w.flights[e.n].f)
		w.flights[e.n].waiters--
	case walkLeavePrefetch:
		step, err = w.p.leavePrefetch(w.flights[e.n].f)
		w.flights[e.n].requests--
	case walkSettle:
		step, err = w.p.settle(w.flights[e.n].f)
		w.flights[e.n].waiters, w.flights[e.n].requests = 0, 0
	case walkWithdrawPrefetches:
		step, err = w.p.withdrawPrefetches()
		for _, f := range w.flights {
			f.requests = 0
		}
		w.noPrefetch = true
	case walkWithdrawAll:
		step, err = w.p.withdrawAll()
		for _, f := range w.flights {
			f.waiters, f.requests = 0, 0
		}
		w.noAsk = true
	}
	if err != nil {
		w.fail("a legal event gives the error %v", err)
	}

	w.checkMoves(e, before, step)

	for _, f := range step.Drop {
		w.demandQ = withoutTestFlight(w.demandQ, f)
		w.prefetchQ = withoutTestFlight(w.prefetchQ, f)
	}
	for _, f := range step.Start {
		queue := &w.demandQ
		if len(w.demandQ) == 0 {
			queue = &w.prefetchQ
		}
		if len(*queue) == 0 || (*queue)[0].f != f {
			w.fail("check 4: a flight started that was not the head of its queue, or a prefetch while demand waited")
		}
		*queue = (*queue)[1:]
	}
}

// checkMoves compares the step with how each phase changed. A flight that the event made
// has no phase before it.
func (w *poolWalk) checkMoves(e poolWalkEvent, before []flightPhase, step poolStep) {
	w.t.Helper()
	count := func(list []*flight, f *flight) int {
		n := 0
		for _, g := range list {
			if g == f {
				n++
			}
		}
		return n
	}
	asCount := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	starts, cancels, drops := 0, 0, 0
	for i, f := range w.flights {
		isNew := i >= len(before)
		var was flightPhase
		if !isNew {
			was = before[i]
		}
		now := f.f.phase()
		started := asCount((isNew || isQueuedTestPhase(was)) && isRunningTestPhase(now))
		cancelled := asCount(isRunningTestPhase(was) && isLeavingTestPhase(now))
		dropped := asCount(isQueuedTestPhase(was) && now == flightDone)
		starts, cancels, drops = starts+started, cancels+cancelled, drops+dropped
		if count(step.Start, f.f) != started || count(step.Cancel, f.f) != cancelled || count(step.Drop, f.f) != dropped {
			w.fail("check 5: flight %d went from %v to %v, and is %d times in Start, %d in Cancel and %d in Drop",
				i+1, was, now, count(step.Start, f.f), count(step.Cancel, f.f), count(step.Drop, f.f))
		}

		settled := e.op == walkSettle && e.n == i
		legal := true
		switch {
		case isQueuedTestPhase(was):
			legal = !isLeavingTestPhase(now)
		case isRunningTestPhase(was):
			legal = !isQueuedTestPhase(now) && (now == flightDone) == settled
		case isLeavingTestPhase(was):
			legal = (settled && now == flightDone) || (!settled && now == was)
		case was == flightDone:
			legal = now == flightDone
		}
		if !legal || (now != flightDone && isDemandTestPhase(now) != f.demand) {
			w.fail("flight %d went from %v to %v, which no edge of §9 allows here", i+1, was, now)
		}
	}
	if len(step.Start) != starts || len(step.Cancel) != cancels || len(step.Drop) != drops {
		w.fail("check 5: Start, Cancel and Drop have %d, %d and %d flights, want %d, %d and %d",
			len(step.Start), len(step.Cancel), len(step.Drop), starts, cancels, drops)
	}
}

// check makes the checks 1, 2, 3, 6 and 7.
func (w *poolWalk) check() {
	w.t.Helper()
	var sum poolCounts
	for i, f := range w.flights {
		ph := f.f.phase()
		switch {
		case holdsTestSlot(ph):
			sum.Running++
			sum.Bytes += f.need
			if !isDemandTestPhase(ph) {
				sum.RunningPrefetch++
				sum.PrefetchBytes += f.need
			}
		case ph == flightQueuedDemand:
			sum.WaitingDemand++
		case ph == flightQueuedPrefetch:
			sum.WaitingPrefetch++
		}
		sum.Waiters += f.waiters
		sum.Requests += f.requests
		if wa, re := f.f.wanted(); wa != f.waiters || re != f.requests {
			w.fail("check 1: wanted() of flight %d = (%d, %d), want (%d, %d)", i+1, wa, re, f.waiters, f.requests)
		}
		if unwanted, ended := f.waiters+f.requests == 0, isLeavingTestPhase(ph) || ph == flightDone; unwanted != ended {
			w.fail("check 7: flight %d has %d waiters and %d requests, and is %v", i+1, f.waiters, f.requests, ph)
		}
	}
	if got := w.p.counts(); got != sum {
		w.fail("check 1: counts() = %+v, the flights add up to %+v", got, sum)
	}

	size := w.size
	if sum.Running > size.slots || sum.RunningPrefetch > size.slots/2 || sum.PrefetchBytes > size.budget/2 ||
		(sum.Bytes > size.budget && sum.Running != 1) {
		w.fail("check 2: a limit does not hold: %+v", sum)
	}

	if len(w.demandQ) != sum.WaitingDemand || len(w.prefetchQ) != sum.WaitingPrefetch {
		w.fail("check 4: %d demands and %d prefetches should wait, and the counts are %+v", len(w.demandQ), len(w.prefetchQ), sum)
	}
	for _, f := range w.demandQ {
		if f.f.phase() != flightQueuedDemand {
			w.fail("check 4: a flight that should wait as demand is %v", f.f.phase())
		}
	}
	for _, f := range w.prefetchQ {
		if f.f.phase() != flightQueuedPrefetch {
			w.fail("check 4: a flight that should wait as prefetch is %v", f.f.phase())
		}
	}

	fits := func(need int64) bool {
		return sum.Running < size.slots && (sum.Bytes == 0 || sum.Bytes+need <= size.budget)
	}
	if len(w.demandQ) > 0 {
		if fits(w.demandQ[0].need) {
			w.fail("check 3: the head of the demand queue fits and still waits: %+v", sum)
		}
	} else if len(w.prefetchQ) > 0 {
		need := w.prefetchQ[0].need
		if fits(need) && sum.RunningPrefetch < size.slots/2 && sum.PrefetchBytes+need <= size.budget/2 {
			w.fail("check 3: the head of the prefetch queue fits and still waits: %+v", sum)
		}
	}

	if sum.WaitingDemand+sum.WaitingPrefetch > 0 && sum.Running == 0 {
		w.fail("check 6: a flight waits, and none holds a slot: %+v", sum)
	}
}

// legal returns every event that may come next.
func (w *poolWalk) legal() []poolWalkEvent {
	var events []poolWalkEvent
	if !w.noAsk && !w.refused {
		equal := w.size.needs[0] == w.size.needs[1] && w.size.needs[1] == w.size.needs[2]
		for b := range w.used {
			if equal && b > 0 && !w.used[b-1] {
				break
			}
			events = append(events, poolWalkEvent{walkDemand, b})
			if !w.noPrefetch {
				events = append(events, poolWalkEvent{walkPrefetch, b})
			}
		}
	}
	waiters, requests := 0, 0
	for i, f := range w.flights {
		if f.waiters > 0 {
			events = append(events, poolWalkEvent{walkLeaveDemand, i})
		}
		if f.requests > 0 {
			events = append(events, poolWalkEvent{walkLeavePrefetch, i})
		}
		if holdsTestSlot(f.f.phase()) {
			events = append(events, poolWalkEvent{walkSettle, i})
		}
		waiters += f.waiters
		requests += f.requests
	}
	if requests > 0 {
		events = append(events, poolWalkEvent{walkWithdrawPrefetches, 0})
	}
	if waiters+requests > 0 {
		events = append(events, poolWalkEvent{walkWithdrawAll, 0})
	}
	return events
}

// drain settles what holds a slot until nothing does.
func (w *poolWalk) drain() {
	w.t.Helper()
	for {
		i := slices.IndexFunc(w.flights, func(f *poolWalkFlight) bool { return holdsTestSlot(f.f.phase()) })
		if i < 0 {
			break
		}
		w.apply(poolWalkEvent{walkSettle, i})
		w.check()
	}
	for i, f := range w.flights {
		if f.f.phase() != flightDone {
			w.fail("at the end, flight %d is %v, want Done", i+1, f.f.phase())
		}
	}
	if got := w.p.counts(); got != (poolCounts{}) {
		w.fail("at the end, counts() = %+v, want every count 0", got)
	}
}

// visit replays seq on a new pool, checks the state after its last event, and drains the
// pool. It returns the events that may follow seq. The states before the last event are
// those of shorter sequences, which are visited too.
func (size poolWalkSize) visit(t *testing.T, seq []poolWalkEvent) []poolWalkEvent {
	t.Helper()
	w := &poolWalk{t: t, size: size, p: newPool(size.slots, size.budget, poolWalkMaxWaiting)}
	for _, e := range seq {
		w.apply(e)
	}
	w.check()
	if w.refused {
		return nil
	}
	next := w.legal()
	w.drain()
	return next
}

// explore visits seq and every longer sequence that starts with it. It returns how many it
// visited.
func (size poolWalkSize) explore(t *testing.T, seq []poolWalkEvent) int64 {
	t.Helper()
	next := size.visit(t, seq)
	visited := int64(1)
	if len(seq) < size.events {
		for _, e := range next {
			visited += size.explore(t, append(seq[:len(seq):len(seq)], e))
		}
	}
	return visited
}

// P15.
func TestPoolEverySequenceKeepsTheRules(t *testing.T) {
	sizes := []poolWalkSize{
		{2, 100, [3]int64{2, 2, 2}, 6},
		{2, 2, [3]int64{2, 2, 2}, 6},
		{2, 4, [3]int64{1, 2, 6}, 6},
		{4, 8, [3]int64{3, 2, 1}, 6},
	}
	for _, size := range sizes {
		name := fmt.Sprintf("slots=%d,budget=%d,needs=%d-%d-%d", size.slots, size.budget, size.needs[0], size.needs[1], size.needs[2])
		t.Run(name, func(t *testing.T) {
			var visited atomic.Int64
			t.Cleanup(func() {
				t.Logf("ADR 0063 §15 property 25: %d sequences of up to %d events", visited.Load(), size.events)
			})
			firsts := size.visit(t, nil)
			for _, first := range firsts {
				seconds := size.visit(t, []poolWalkEvent{first})
				visited.Add(1)
				for _, second := range seconds {
					t.Run(first.String()+","+second.String(), func(t *testing.T) {
						t.Parallel()
						visited.Add(size.explore(t, []poolWalkEvent{first, second}))
					})
				}
			}
		})
	}
}
