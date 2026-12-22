package block

// Clean-room tests for the block knowledge. They are written from ADR 0063 §7, §15, §16
// and §18, without reading the code.
//
// Of the properties of ADR 0063 §15, this file covers:
//   - 16, whole: the table has exactly the 14 edges;
//   - 17 to 22, the states and the counts, by events instead of requests. Here "skipped"
//     reads as "is Known", and "uploaded with no HEAD" reads as "is Suspect" (§16).
//
// Still open: P6 and P7 show 2, 8, 11, 12, 15 and 17 to 22 again through Fetch and Store,
// with both sealers. Property 9 is all P6's.
//
// A lookup of a Known key is a use of it, so a test that depends on the order of use looks
// at the states only after its last event, unless the lookup is the use that it tests.

import (
	"errors"
	"math/rand"
	"sync"
	"testing"

	"strata/internal/fsm"
	"strata/internal/seal"
)

// blockEdge is one edge of the table of ADR 0063 §7.
type blockEdge struct {
	from blockState
	on   blockEvent
	to   blockState
}

// callerEdges are the edges of the four events that a caller may fire.
var callerEdges = []blockEdge{
	{blockUnknown, blockStored, blockKnown},
	{blockUnknown, blockVerified, blockKnown},
	{blockUnknown, blockVerifyFailed, blockSuspect},
	{blockUnknown, blockGetNotFound, blockSuspect},
	{blockKnown, blockStored, blockKnown},
	{blockKnown, blockVerified, blockKnown},
	{blockKnown, blockVerifyFailed, blockSuspect},
	{blockKnown, blockGetNotFound, blockSuspect},
	{blockSuspect, blockStored, blockKnown},
	{blockSuspect, blockVerified, blockSuspect},
	{blockSuspect, blockVerifyFailed, blockSuspect},
	{blockSuspect, blockGetNotFound, blockSuspect},
}

// ownEdges are the edges of the two events that are the knowledge's own.
var ownEdges = []blockEdge{
	{blockUnknown, blockOverflowed, blockSuspect},
	{blockKnown, blockForgotten, blockUnknown},
}

// failures are the two events that make a block Suspect.
var failures = []blockEvent{blockVerifyFailed, blockGetNotFound}

// mustFire fires ev on r, and stops the test on an error.
func mustFire(t *testing.T, k *knowledge, r Ref, ev blockEvent) blockChange {
	t.Helper()
	got, err := k.fire(r, ev)
	if err != nil {
		t.Fatalf("ADR 0063 §7: fire(%s, %v) gives the error %v, want none", r.Key(), ev, err)
	}
	return got
}

// wantFire fires ev on r and checks the change.
func wantFire(t *testing.T, k *knowledge, r Ref, ev blockEvent, want blockChange) {
	t.Helper()
	if got := mustFire(t, k, r, ev); got != want {
		t.Errorf("ADR 0063 §7: fire(%s, %v) = %+v, want %+v", r.Key(), ev, got, want)
	}
}

func wantState(t *testing.T, k *knowledge, r Ref, want blockState) {
	t.Helper()
	if got := k.lookup(r); got != want {
		t.Errorf("ADR 0063 §7: lookup(%s) (kind %v) = %v, want %v", r.Key(), r.Kind, got, want)
	}
}

func wantCounts(t *testing.T, k *knowledge, known, suspect int, unrecorded int64) {
	t.Helper()
	if kn, su, un := k.counts(); kn != known || su != suspect || un != unrecorded {
		t.Errorf("ADR 0063 §7: counts() = (%d, %d, %d), want (%d, %d, %d)", kn, su, un, known, suspect, unrecorded)
	}
}

// knowledgeIn returns a new knowledge with bounds (8, 8) in which r is in state s.
func knowledgeIn(t *testing.T, r Ref, s blockState) *knowledge {
	t.Helper()
	k := newKnowledge(8, 8)
	switch s {
	case blockKnown:
		mustFire(t, k, r, blockStored)
	case blockSuspect:
		mustFire(t, k, r, blockVerifyFailed)
	}
	return k
}

// wantOnlyEntry checks the counts of a knowledge whose only key is in state s.
func wantOnlyEntry(t *testing.T, k *knowledge, s blockState) {
	t.Helper()
	switch s {
	case blockKnown:
		wantCounts(t, k, 1, 0, 0)
	case blockSuspect:
		wantCounts(t, k, 0, 1, 0)
	default:
		wantCounts(t, k, 0, 0, 0)
	}
}

func TestBlockStatesTable(t *testing.T) {
	if got := blockStates.Name(); got != "blockKnowledge" {
		t.Errorf("ADR 0063 §7: the table's name is %q, want %q", got, "blockKnowledge")
	}

	want := make(map[blockEdge]bool)
	for _, e := range callerEdges {
		want[e] = true
	}
	for _, e := range ownEdges {
		want[e] = true
	}
	if len(want) != 14 {
		t.Fatalf("the test lists %d edges, want the 14 of ADR 0063 §7", len(want))
	}

	seen := make(map[blockEdge]bool)
	for _, e := range blockStates.Edges() {
		edge := blockEdge{e.From, e.On, e.To}
		if !want[edge] {
			t.Errorf("ADR 0063 §15 property 16: the table has the edge %v --%v--> %v, which §7 does not have", e.From, e.On, e.To)
		}
		if seen[edge] {
			t.Errorf("ADR 0063 §15 property 16: the table has the edge %v --%v--> %v twice", e.From, e.On, e.To)
		}
		seen[edge] = true
	}
	for edge := range want {
		if !seen[edge] {
			t.Errorf("ADR 0063 §15 property 16: the table lacks the edge %v --%v--> %v", edge.from, edge.on, edge.to)
		}
	}
}

func TestBlockStateAndEventStrings(t *testing.T) {
	states := []struct {
		value blockState
		num   uint8
		want  string
	}{
		{blockUnknown, 1, "Unknown"},
		{blockKnown, 2, "Known"},
		{blockSuspect, 3, "Suspect"},
		{blockState(0), 0, "blockState(0)"},
		{blockState(4), 4, "blockState(4)"},
	}
	for _, s := range states {
		if got := s.value.String(); got != s.want {
			t.Errorf("ADR 0063 §18: blockState %d has the String %q, want %q", uint8(s.value), got, s.want)
		}
		if uint8(s.value) != s.num {
			t.Errorf("ADR 0063 §18: %s is %d, want %d", s.want, uint8(s.value), s.num)
		}
	}

	events := []struct {
		value blockEvent
		num   uint8
		want  string
	}{
		{blockStored, 1, "Stored"},
		{blockVerified, 2, "Verified"},
		{blockVerifyFailed, 3, "VerifyFailed"},
		{blockGetNotFound, 4, "GetNotFound"},
		{blockForgotten, 5, "Forgotten"},
		{blockOverflowed, 6, "Overflowed"},
		{blockEvent(0), 0, "blockEvent(0)"},
		{blockEvent(7), 7, "blockEvent(7)"},
	}
	for _, e := range events {
		if got := e.value.String(); got != e.want {
			t.Errorf("ADR 0063 §18: blockEvent %d has the String %q, want %q", uint8(e.value), got, e.want)
		}
		if uint8(e.value) != e.num {
			t.Errorf("ADR 0063 §18: %s is %d, want %d", e.want, uint8(e.value), e.num)
		}
	}
}

func TestKnowledgeAppliesEachCallerEvent(t *testing.T) {
	r := testRef(seal.KindData, 1)
	for _, e := range callerEdges {
		t.Run(e.from.String()+"/"+e.on.String(), func(t *testing.T) {
			k := knowledgeIn(t, r, e.from)
			wantFire(t, k, r, e.on, blockChange{
				From:     e.from,
				To:       e.to,
				Repaired: e.from == blockSuspect && e.on == blockStored,
			})
			wantState(t, k, r, e.to)
			wantOnlyEntry(t, k, e.to)
		})
	}
}

func TestKnowledgeUnseenKeyIsUnknown(t *testing.T) {
	k := newKnowledge(8, 8)
	for i, kind := range allKinds {
		wantState(t, k, testRef(kind.kind, i), blockUnknown)
		wantCounts(t, k, 0, 0, 0)
	}
}

func TestKnowledgeRefusesEventsThatAreNotACallers(t *testing.T) {
	r := testRef(seal.KindData, 1)
	for _, s := range []blockState{blockUnknown, blockKnown, blockSuspect} {
		for _, ev := range []blockEvent{blockForgotten, blockOverflowed, blockEvent(0), blockEvent(7)} {
			t.Run(s.String()+"/"+ev.String(), func(t *testing.T) {
				k := knowledgeIn(t, r, s)
				got, err := k.fire(r, ev)
				if !errors.Is(err, fsm.ErrIllegal) {
					t.Errorf("ADR 0063 §7, §18: fire(%v) gives the error %v, want one that wraps fsm.ErrIllegal", ev, err)
				}
				if got != (blockChange{}) {
					t.Errorf("ADR 0063 §18: fire(%v) = %+v, want a zero blockChange", ev, got)
				}
				wantOnlyEntry(t, k, s)
				wantState(t, k, r, s)
			})
		}
	}
}

func TestKnowledgeKeyIsTheObjectKey(t *testing.T) {
	k := newKnowledge(8, 8)
	mustFire(t, k, testRef(seal.KindIndirect, 1), blockVerifyFailed)
	wantState(t, k, testRef(seal.KindInodeFile, 1), blockSuspect)
	wantState(t, k, testRef(seal.KindDirent, 1), blockSuspect)
	wantState(t, k, testRef(seal.KindData, 1), blockUnknown)

	wantFire(t, k, testRef(seal.KindDirent, 1), blockStored, blockChange{From: blockSuspect, To: blockKnown, Repaired: true})
	wantState(t, k, testRef(seal.KindIndirect, 1), blockKnown)
	wantCounts(t, k, 1, 0, 0)
}

func TestKnowledgeBoundsKnownAndKeepsTheLatestHalf(t *testing.T) {
	cases := []struct {
		name     string
		maxKnown int
		event    blockEvent
	}{
		{"8 stored", 8, blockStored},
		{"8 verified", 8, blockVerified},
		{"9 stored", 9, blockStored},
		{"9 verified", 9, blockVerified},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			k := newKnowledge(tc.maxKnown, 4)
			refs := testRefs(seal.KindData, 0, 100)
			for i, r := range refs {
				mustFire(t, k, r, tc.event)
				if known, _, _ := k.counts(); known > tc.maxKnown {
					t.Fatalf("ADR 0063 §15 property 17: after %d blocks, known is %d, above the bound of %d", i+1, known, tc.maxKnown)
				}
			}
			for _, r := range refs[96:] {
				if got := k.lookup(r); got != blockKnown {
					t.Errorf("ADR 0063 §15 property 18: one of the last 4 keys used is %v, want Known", got)
				}
			}
		})
	}
}

func TestKnowledgeUsesKeepABlockKnown(t *testing.T) {
	still := blockChange{From: blockKnown, To: blockKnown}
	uses := []struct {
		name string
		use  func(t *testing.T, k *knowledge, r Ref)
	}{
		{"lookup", func(t *testing.T, k *knowledge, r Ref) { wantState(t, k, r, blockKnown) }},
		{"stored", func(t *testing.T, k *knowledge, r Ref) { wantFire(t, k, r, blockStored, still) }},
		{"verified", func(t *testing.T, k *knowledge, r Ref) { wantFire(t, k, r, blockVerified, still) }},
	}
	for _, u := range uses {
		t.Run(u.name, func(t *testing.T) {
			k := newKnowledge(8, 4)
			a := testRef(seal.KindData, 0)
			mustFire(t, k, a, blockStored)
			for _, r := range testRefs(seal.KindData, 1, 50) {
				mustFire(t, k, r, blockStored)
				// The state is taken from the use itself. A lookup after it would be a second
				// use, and would hide a first one that does not count.
				u.use(t, k, a)
			}
			wantState(t, k, a, blockKnown)
		})
	}
}

func TestKnowledgeOnlyStoredEndsSuspect(t *testing.T) {
	for _, failure := range failures {
		t.Run(failure.String(), func(t *testing.T) {
			k := newKnowledge(8, 8)
			r := testRef(seal.KindData, 1)
			wantFire(t, k, r, failure, blockChange{From: blockUnknown, To: blockSuspect})
			for range 3 {
				wantFire(t, k, r, blockVerified, blockChange{From: blockSuspect, To: blockSuspect})
				wantState(t, k, r, blockSuspect)
			}
			wantFire(t, k, r, blockStored, blockChange{From: blockSuspect, To: blockKnown, Repaired: true})
			wantFire(t, k, r, blockStored, blockChange{From: blockKnown, To: blockKnown})
		})
	}
}

func TestKnowledgeKnownDoesNotPushOutSuspect(t *testing.T) {
	k := newKnowledge(4, 4)
	s := testRef(seal.KindData, 0)
	mustFire(t, k, s, blockVerifyFailed)
	for _, r := range testRefs(seal.KindData, 1, 100) {
		mustFire(t, k, r, blockStored)
	}
	wantState(t, k, s, blockSuspect)
	if _, suspect, _ := k.counts(); suspect != 1 {
		t.Errorf("ADR 0063 §7: suspect is %d after 100 other blocks were stored, want 1", suspect)
	}
}

func TestKnowledgeCountsFailuresPastTheSuspectBound(t *testing.T) {
	k := newKnowledge(8, 2)
	refs := testRefs(seal.KindData, 0, 4)
	a, b, c, d := refs[0], refs[1], refs[2], refs[3]
	stays := blockChange{From: blockSuspect, To: blockSuspect}

	wantFire(t, k, a, blockVerifyFailed, blockChange{From: blockUnknown, To: blockSuspect})
	wantFire(t, k, b, blockVerifyFailed, blockChange{From: blockUnknown, To: blockSuspect})
	wantCounts(t, k, 0, 2, 0)

	wantFire(t, k, c, blockVerifyFailed, blockChange{From: blockUnknown, To: blockSuspect, FirstOverflow: true})
	wantCounts(t, k, 0, 2, 1)
	wantState(t, k, c, blockSuspect)
	wantState(t, k, d, blockSuspect)
	wantCounts(t, k, 0, 2, 1)

	wantFire(t, k, c, blockVerifyFailed, stays)
	wantCounts(t, k, 0, 2, 2)
	wantFire(t, k, d, blockGetNotFound, stays)
	wantCounts(t, k, 0, 2, 3)

	// a has an entry, so its failure is not counted.
	wantFire(t, k, a, blockVerifyFailed, stays)
	wantCounts(t, k, 0, 2, 3)
}

func TestKnowledgeAfterAnOverflow(t *testing.T) {
	k := newKnowledge(8, 2)
	refs := testRefs(seal.KindData, 0, 6)
	a, b, c, d, e, f := refs[0], refs[1], refs[2], refs[3], refs[4], refs[5]
	stays := blockChange{From: blockSuspect, To: blockSuspect}
	uploaded := blockChange{From: blockSuspect, To: blockKnown}
	repaired := blockChange{From: blockSuspect, To: blockKnown, Repaired: true}

	for _, r := range []Ref{a, b, c} {
		mustFire(t, k, r, blockVerifyFailed)
	}
	wantCounts(t, k, 0, 2, 1)

	// A good fetch makes no block without an entry Known, and stores nothing.
	wantFire(t, k, d, blockVerified, stays)
	wantCounts(t, k, 0, 2, 1)
	wantFire(t, k, c, blockVerified, stays)
	wantCounts(t, k, 0, 2, 1)

	// An upload does, but it is not known to be a repair.
	wantFire(t, k, d, blockStored, uploaded)
	wantCounts(t, k, 1, 2, 1)
	wantFire(t, k, c, blockStored, uploaded)
	wantCounts(t, k, 2, 2, 1)

	// The place that a repair frees is used by the next failure, which is not counted.
	wantFire(t, k, a, blockStored, repaired)
	wantCounts(t, k, 3, 1, 1)
	wantFire(t, k, e, blockVerifyFailed, stays)
	wantCounts(t, k, 3, 2, 1)

	wantFire(t, k, f, blockVerifyFailed, stays)
	wantCounts(t, k, 3, 2, 2)
	wantFire(t, k, b, blockStored, repaired)
	wantCounts(t, k, 4, 1, 2)
}

func TestKnowledgeFailureWithoutRoomRemovesKnown(t *testing.T) {
	for _, failure := range failures {
		t.Run(failure.String(), func(t *testing.T) {
			k := newKnowledge(8, 1)
			a := testRef(seal.KindData, 1)
			known := testRef(seal.KindData, 2)
			mustFire(t, k, a, blockVerifyFailed)
			mustFire(t, k, known, blockStored)
			wantCounts(t, k, 1, 1, 0)

			wantFire(t, k, known, failure, blockChange{From: blockKnown, To: blockSuspect, FirstOverflow: true})
			wantCounts(t, k, 0, 1, 1)
			wantState(t, k, known, blockSuspect)

			wantFire(t, k, known, blockVerified, blockChange{From: blockSuspect, To: blockSuspect})
			wantState(t, k, known, blockSuspect)
			wantFire(t, k, known, blockStored, blockChange{From: blockSuspect, To: blockKnown})
		})
	}
}

func TestKnowledgeForget(t *testing.T) {
	k := newKnowledge(8, 1)
	refs := testRefs(seal.KindData, 0, 4)
	unseen, known, s, u := refs[0], refs[1], refs[2], refs[3]

	k.forget(unseen)
	wantCounts(t, k, 0, 0, 0)

	mustFire(t, k, known, blockStored)
	k.forget(known)
	wantState(t, k, known, blockUnknown)
	wantCounts(t, k, 0, 0, 0)

	mustFire(t, k, s, blockVerifyFailed)
	k.forget(s)
	wantState(t, k, s, blockSuspect)
	wantCounts(t, k, 0, 1, 0)

	mustFire(t, k, known, blockStored)
	mustFire(t, k, u, blockVerifyFailed)
	wantCounts(t, k, 1, 1, 1)
	k.forget(known)
	wantState(t, k, known, blockSuspect)
	wantCounts(t, k, 0, 1, 1)

	k.forget(u)
	wantState(t, k, u, blockSuspect)
	wantCounts(t, k, 0, 1, 1)

	wantFire(t, k, s, blockStored, blockChange{From: blockSuspect, To: blockKnown, Repaired: true})
}

func TestKnowledgeForgottenKeysAreSuspectAfterAnOverflow(t *testing.T) {
	k := newKnowledge(4, 1)
	mustFire(t, k, testRef(seal.KindData, 0), blockVerifyFailed)
	mustFire(t, k, testRef(seal.KindData, 1), blockVerifyFailed)
	refs := testRefs(seal.KindData, 2, 50)
	for _, r := range refs {
		mustFire(t, k, r, blockStored)
	}

	states := make([]blockState, len(refs))
	known := 0
	for i, r := range refs {
		states[i] = k.lookup(r)
		switch states[i] {
		case blockKnown:
			known++
		case blockSuspect:
		default:
			t.Errorf("ADR 0063 §7: after an overflow, key %d is %v, want Known or Suspect", i, states[i])
		}
	}
	if known > 4 {
		t.Errorf("ADR 0063 §15 property 17: %d keys are Known, above the bound of 4", known)
	}
	for i := 48; i < 50; i++ {
		if states[i] != blockKnown {
			t.Errorf("ADR 0063 §15 property 18: key %d, one of the last 2 used, is %v, want Known", i, states[i])
		}
	}
}

func TestKnowledgeConcurrentFailures(t *testing.T) {
	const (
		workers = 8
		keys    = 16
	)
	k := newKnowledge(8, 8)
	first := make([]int, workers)
	var wg sync.WaitGroup
	for g := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, r := range testRefs(seal.KindData, g*keys, keys) {
				change, err := k.fire(r, blockVerifyFailed)
				if err != nil {
					t.Errorf("ADR 0063 §7: a concurrent VerifyFailed gives the error %v, want none", err)
				}
				if change.FirstOverflow {
					first[g]++
				}
			}
		}()
	}
	wg.Wait()

	wantCounts(t, k, 0, 8, 120)
	total := 0
	for _, n := range first {
		total += n
	}
	if total != 1 {
		t.Errorf("ADR 0063 §7: %d changes have FirstOverflow, want exactly 1", total)
	}
}

func TestKnowledgeConcurrentUse(t *testing.T) {
	const (
		workers    = 8
		steps      = 3000
		maxKnown   = 16
		maxSuspect = 8
	)
	k := newKnowledge(maxKnown, maxSuspect)
	refs := make([]Ref, 64)
	for i := range refs {
		refs[i] = testRef(allKinds[i%len(allKinds)].kind, i)
	}
	events := []blockEvent{blockStored, blockVerified, blockVerifyFailed, blockGetNotFound}

	first := make([]int, workers)
	var wg sync.WaitGroup
	for g := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewSource(int64(g)))
			for range steps {
				r := refs[rng.Intn(len(refs))]
				switch n := rng.Intn(6); n {
				case 4:
					k.lookup(r)
				case 5:
					k.forget(r)
				default:
					change, err := k.fire(r, events[n])
					if err != nil {
						t.Errorf("ADR 0063 §7: a concurrent %v gives the error %v, want none", events[n], err)
					}
					if change.FirstOverflow {
						first[g]++
					}
				}
				if known, suspect, _ := k.counts(); known > maxKnown || suspect > maxSuspect {
					t.Errorf("ADR 0063 §7: concurrent use: known is %d and suspect %d, above the bounds of %d and %d",
						known, suspect, maxKnown, maxSuspect)
				}
			}
		}()
	}
	wg.Wait()

	total := 0
	for _, n := range first {
		total += n
	}
	want := 0
	if _, _, unrecorded := k.counts(); unrecorded > 0 {
		want = 1
	}
	if total != want {
		t.Errorf("ADR 0063 §7: %d changes have FirstOverflow, want %d", total, want)
	}

	for _, r := range refs {
		if got := mustFire(t, k, r, blockStored); got.To != blockKnown {
			t.Errorf("ADR 0063 §7: Stored after concurrent use goes to %v, want Known", got.To)
		}
		wantState(t, k, r, blockKnown)
	}
}
