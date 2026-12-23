package tree

// Tests of P6 of ADR 0064, Splice for data and growth, by hand: of §13 the tests 31
// and 35 to 39, the rules of §6 up to The check before each save, what P6 refuses
// by §14, and the table of P6 in The test surface. Each runs in gridTestSplice,
// which checks when and where Splice calls Fetch and Name. The right result comes
// from the canonical builder.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/seal"
)

// gridTestSpliced is what a call of Splice did.
type gridTestSpliced struct {
	gridTestOutcome
	root Root
	list []Block

	// log has the fetches, and most is the largest number of them at once.
	log  []gridTestFetch
	most int

	// started is the largest number of goroutines that were seen beside those from
	// before the call and the caller's.
	started int
}

// gridTestCtxKey is the key of a value in the ctx that gridTestSplice gives.
type gridTestCtxKey struct{}

// gridTestSplice calls Splice in a new goroutine. It checks what ADR 0064 says of
// every call: Name runs in the caller's goroutine, after the last fetch has ended;
// the first fetch and that of a leaf are made there too, and a leaf is only the
// last fetch; each fetch has a ctx that is made from the caller's, and that has not
// ended if nothing failed and the caller's has not; after an error there is no root
// and no block; neither the arguments nor the bytes of a fetch are changed; and
// nothing is left behind.
func gridTestSplice(t *testing.T, ctx context.Context, b *gridTestBlocks, trees *Trees, old Root, e Edit) gridTestSpliced {
	t.Helper()
	ctx = context.WithValue(ctx, gridTestCtxKey{}, true)
	chunks := slices.Clone(e.Chunks)
	for i := range chunks {
		chunks[i].Data = slices.Clone(chunks[i].Data)
	}

	b.clear()
	b.setSplice(true)
	defer b.setSplice(false)
	before := runtime.NumGoroutine()
	inProgress := 0
	done := make(chan gridTestSpliced, 1)
	go func() {
		o := gridTestSpliced{gridTestOutcome: gridTestOutcome{end: gridTestExited}}
		defer func() {
			inProgress = b.inProgress()
			if o.end != gridTestReturned {
				if v := recover(); v != nil {
					o.end, o.value = gridTestPanicked, v
				}
			}
			done <- o
		}()
		b.setCaller(gridTestGoroutine())
		o.root, o.list, o.err = trees.Splice(ctx, old, e)
		o.end = gridTestReturned
	}()

	var o gridTestSpliced
	select {
	case o = <-done:
	case <-time.After(2 * gridTestPatience):
		t.Fatalf("Splice has not ended after %v (ADR 0064 §12)", 2*gridTestPatience)
	}
	if inProgress != 0 {
		t.Errorf("when Splice ended, %d fetches were in progress, want 0: the call waits for all workers (ADR 0064 §12)", inProgress)
	}
	gridTestSettle(t, "Splice", before)

	caller := b.callerIs()
	calls, returned, running := b.spliced()
	o.log, o.most, o.started = b.fetches(), b.mostAtOnce(), max(running-before-1, 0)
	for i, call := range calls {
		if call.goroutine != caller {
			t.Errorf("Splice makes call %d of Name in goroutine %d, want the caller's, %d (ADR 0064 §6)", i, call.goroutine, caller)
		}
		if call.active != 0 || call.fetches != len(o.log) {
			t.Errorf("at call %d of Name %d of %d fetches had begun, and %d were in progress, want all and 0 (ADR 0064, The test surface, "+
				"P6)", i, call.fetches, len(o.log), call.active)
		}
	}
	for i, f := range o.log {
		if (i == 0 || f.leaf()) && f.goroutine != caller {
			t.Errorf("fetch %d, of %v, is made in goroutine %d, want the caller's, %d (ADR 0064 §6)", i, f.ref, f.goroutine, caller)
		}
		if f.leaf() && i != len(o.log)-1 {
			t.Errorf("the leaf %v is fetch %d of %d, want a leaf only as the last one (ADR 0064 §6)", f.ref, i+1, len(o.log))
		}
		if f.ctx.Value(gridTestCtxKey{}) == nil {
			t.Errorf("fetch %d, of %v, has a ctx that is not made from the caller's (ADR 0064 §12)", i, f.ref)
		}
	}
	// errNotYet comes only after every fetch succeeded, or before the first one.
	if o.end == gridTestReturned && (o.err == nil || o.err == errNotYet) && ctx.Err() == nil {
		for i, f := range o.log {
			if f.ended != nil {
				t.Errorf("at the start of fetch %d, of %v, its ctx has ended with %v, want a live one: nothing failed (ADR 0064 §12)", i, f.ref,
					f.ended)
			}
		}
	}
	for _, r := range returned {
		if !bytes.Equal(r.p, r.want) {
			t.Errorf("Splice changed the bytes of %v that Fetch returned (ADR 0064 §6)", r.ref)
		}
	}
	for _, l := range o.list {
		for _, r := range returned {
			if r.ref.Kind != seal.KindIndirect && len(r.p) > 0 && len(l.Plaintext) > 0 && &r.p[0] == &l.Plaintext[0] {
				t.Errorf("the block %v of the list lies in the bytes that Fetch returned, want a new slice (ADR 0064 §6)", l.Ref)
			}
		}
	}
	sameChunk := func(a, b Chunk) bool { return a.Index == b.Index && bytes.Equal(a.Data, b.Data) }
	if !slices.EqualFunc(chunks, e.Chunks, sameChunk) {
		t.Errorf("Splice changed the Chunks of the Edit (ADR 0064, The test surface, P6)")
	}
	if o.err != nil && (o.root != (Root{}) || len(o.list) != 0) {
		t.Errorf("with the error %v Splice returns the root %+v and %d blocks, want the zero Root and none (ADR 0064 §12)", o.err, o.root,
			len(o.list))
	}
	return o
}

// gridTestCounts is refs with the number of times that each is there.
func gridTestCounts(refs []block.Ref) map[block.Ref]int {
	counts := make(map[block.Ref]int, len(refs))
	for _, ref := range refs {
		counts[ref]++
	}
	return counts
}

// gridTestRefs are the Refs of the fetches of log.
func gridTestRefs(log []gridTestFetch) []block.Ref {
	var refs []block.Ref
	for _, f := range log {
		refs = append(refs, f.ref)
	}
	return refs
}

// gridTestWent checks that exactly these blocks were fetched, each as often as it
// is in want, and that the levels go down. The order in one level is not judged.
func gridTestWent(t *testing.T, what string, b *gridTestBlocks, log []gridTestFetch, want []block.Ref) {
	t.Helper()
	got := gridTestRefs(log)
	if !maps.Equal(gridTestCounts(got), gridTestCounts(want)) {
		t.Errorf("%s: the fetches are\n%v, want, in any order inside a level,\n%v (ADR 0064 §6, §13)", what, got, want)
	}
	last := 256
	for i, ref := range got {
		level, ok := b.heightOf(ref)
		if !ok {
			continue
		}
		if level > last {
			t.Errorf("%s: fetch %d is a node of level %d after one of level %d, want each level after the one above it (ADR 0064 §6)", what, i,
				level, last)
		}
		last = level
	}
}

// gridTestNodePlace is a node at its place in a tree.
type gridTestNodePlace struct {
	level int
	off   uint64
	span  uint64
	ref   block.Ref
	shape Shape
}

func (m gridTestMade) place() gridTestNodePlace {
	return gridTestNodePlace{level: m.level, off: m.off, span: m.span, ref: m.ref, shape: m.shape}
}

// inlined says whether a file of size bytes is inline.
func (c gridTestCut) inlined(size uint64) bool {
	return c.inline && size <= InlineSize
}

// exact is the list that Splice must return, in its order (ADR 0064 §6, It
// returns). given says which of the blocks are chunks of the Edit, and fresh is the
// number of nodes of the new tree that the old tree does not have before Keep at
// the same place. name gives the names of the leaves.
func (k *gridTestChecked) exact(name func(seal.Kind, []byte) block.Ref) (list []Block, given []bool, fresh int) {
	seen := make(map[block.Ref]bool)
	add := func(ref block.Ref, p []byte, own bool) {
		if !seen[ref] {
			seen[ref] = true
			list = append(list, Block{Ref: ref, Plaintext: p})
			given = append(given, own)
		}
	}
	leaf := func(p []byte, own bool) {
		if !gridTestZero(p) {
			add(name(k.cut.leaf, p), p, own)
		}
	}
	if !k.cut.inlined(k.file.size) {
		slot, built := gridTestBuilt(k.cut, k.old.size, k.e)
		for _, ch := range k.e.Chunks {
			if built && slot < ch.Index {
				leaf(k.file.slot(slot), false)
				built = false
			}
			leaf(ch.Data, true)
		}
		if built {
			leaf(k.file.slot(slot), false)
		}
	}

	had := make(map[gridTestNodePlace]bool, len(k.before.nodes))
	for _, m := range k.before.nodes {
		if m.off < k.e.Keep {
			had[m.place()] = true
		}
	}
	for level := range int(k.after.root.Depth) {
		for _, m := range k.after.nodes {
			if m.level == level && !had[m.place()] {
				fresh++
				add(m.ref, m.plaintext, false)
			}
		}
	}
	return list, given, fresh
}

// ways are the blocks that Splice must fetch: each old node whose bytes hold the
// start of a touched slot, and then the old leaf of a built slot (ADR 0064 §6,
// steps 4 and 5). It is for an Edit whose Keep is 0 or the old size.
func (k *gridTestChecked) ways(name func(seal.Kind, []byte) block.Ref) []block.Ref {
	if k.e.Keep == 0 || k.e.Keep == k.e.Size && len(k.e.Chunks) == 0 {
		return nil
	}
	var touched []uint64
	n := k.old.slots()
	for _, ch := range k.e.Chunks {
		if ch.Index < n {
			touched = append(touched, ch.Index*k.cut.slot)
		}
	}
	if k.e.Size > k.e.Keep {
		touched = append(touched, (n-1)*k.cut.slot)
	}
	var refs []block.Ref
	for _, m := range k.before.nodes {
		if slices.ContainsFunc(touched, func(at uint64) bool { return m.off <= at && at < m.off+m.span }) {
			refs = append(refs, m.ref)
		}
	}
	if slot, ok := gridTestBuilt(k.cut, k.old.size, k.e); ok && !k.cut.inlined(k.old.size) {
		if p := k.old.slot(slot); !gridTestZero(p) {
			refs = append(refs, name(k.cut.leaf, p))
		}
	}
	return refs
}

// gridTestDiff says how got differs from want, or nothing if it does not. A chunk
// of the Edit must be the caller's memory.
func gridTestDiff(got, want []Block, given []bool) string {
	for i := range min(len(got), len(want)) {
		switch {
		case got[i].Ref != want[i].Ref:
			return fmt.Sprintf("block %d of the list is %v, want %v", i, got[i].Ref, want[i].Ref)
		case !bytes.Equal(got[i].Plaintext, want[i].Plaintext):
			return fmt.Sprintf("block %d of the list, %v, has other bytes than its name says", i, got[i].Ref)
		case given[i] && &got[i].Plaintext[0] != &want[i].Plaintext[0]:
			return fmt.Sprintf("block %d of the list, %v, is a copy, want the Data of the caller", i, got[i].Ref)
		}
	}
	if len(got) != len(want) {
		return fmt.Sprintf("the list has %d blocks, want %d", len(got), len(want))
	}
	return ""
}

// splices calls Splice for k, and checks the root, the list and the fetches
// against the builder. Then Check must give nil, with no fetch that Splice did not
// make (ADR 0064 §13, tests 29, 33 and 40).
func (k *gridTestChecked) splices(t *testing.T, what string, ctx context.Context) gridTestSpliced {
	t.Helper()
	o := gridTestSplice(t, ctx, k.blocks, k.trees, k.root, k.e)
	if o.gridTestOutcome != gridTestAccept {
		t.Errorf("%s: Splice %s with the error %v and the value %v, want it to return nil (ADR 0064 §6)\n%s", what, o.end, o.err, o.value,
			k.text())
		return o
	}
	if o.root != k.after.root {
		t.Errorf("%s: the root is %+v, want that of the builder, %+v (ADR 0064 §2, §13 test 29)\n%s", what, o.root, k.after.root, k.text())
	}
	want, given, _ := k.exact(gridTestRef)
	if diff := gridTestDiff(o.list, want, given); diff != "" {
		t.Errorf("%s: %s (ADR 0064 §6, It returns, §13 test 33)\n%s", what, diff, k.text())
	}
	ways := k.ways(gridTestRef)
	gridTestWent(t, what, k.blocks, o.log, ways)

	// A level with one node starts no goroutine.
	alone := true
	last := -2
	for _, ref := range ways {
		level, _ := k.blocks.heightOf(ref)
		alone = alone && level != last
		last = level
	}
	if alone && o.started > 0 {
		t.Errorf("%s: Splice started %d goroutines, want none: no level has two nodes to fetch (ADR 0064 §6)", what, o.started)
	}
	calls, _, _ := k.blocks.spliced()
	for _, call := range calls {
		if call.kind != k.cut.leaf && call.kind != seal.KindIndirect {
			t.Errorf("%s: Splice calls Name for the kind %v (ADR 0064, The test surface, P6)", what, call.kind)
		}
	}

	check := gridTestCheck(t, context.Background(), k.blocks, k.trees, k.root, k.e, o.root, o.list)
	if check != gridTestAccept {
		t.Errorf("%s: Check of the result %s with %v, want nil (ADR 0064 §13, test 40)\n%s", what, check.end, check.err, k.text())
	}
	had := gridTestCounts(gridTestRefs(o.log))
	for ref, n := range gridTestCounts(gridTestRefs(k.blocks.fetches())) {
		if n > had[ref] {
			t.Errorf("%s: Check fetches %v %d times, and Splice %d times, want no more (ADR 0064 §13, test 40)", what, ref, n, had[ref])
		}
	}
	return o
}

// gridTestStops checks that Splice returns the error want itself after exactly
// these fetches.
func gridTestStops(t *testing.T, what string, b *gridTestBlocks, trees *Trees, old Root, e Edit, want error, fetches []block.Ref) {
	t.Helper()
	o := gridTestSplice(t, context.Background(), b, trees, old, e)
	if o.gridTestOutcome != (gridTestOutcome{end: gridTestReturned, err: want}) {
		t.Errorf("%s: Splice %s with the error %v and the value %v, want it to return %v itself (ADR 0064 §8, §12, §14)", what, o.end, o.err,
			o.value, want)
	}
	gridTestWent(t, what, b, o.log, fetches)
}

// gridTestStopsMalformed is gridTestStops for a *MalformedError.
func gridTestStopsMalformed(t *testing.T, what string, b *gridTestBlocks, trees *Trees, old Root, e Edit, ref block.Ref, rule Rule,
	fetches []block.Ref) {
	t.Helper()
	o := gridTestSplice(t, context.Background(), b, trees, old, e)
	gridTestWantMalformed(t, what, o.err, ref, rule)
	gridTestWent(t, what, b, o.log, fetches)
}

// gridTestStopsMissing checks that Splice returns the *block.Error that Fetch gave
// for the missing block ref, after exactly these fetches.
func gridTestStopsMissing(t *testing.T, what string, b *gridTestBlocks, trees *Trees, old Root, e Edit, ref block.Ref,
	fetches []block.Ref) {
	t.Helper()
	o := gridTestSplice(t, context.Background(), b, trees, old, e)
	gridTestWent(t, what, b, o.log, fetches)
	for _, f := range o.log {
		if f.ref == ref {
			if _, ok := f.err.(*block.Error); !ok || o.end != gridTestReturned || o.err != f.err {
				t.Errorf("%s: Splice %s with %v, want the *block.Error of Fetch itself, %v (ADR 0064 §12, §13 test 38)", what, o.end, o.err,
					f.err)
			}
			return
		}
	}
	t.Errorf("%s: Splice does not fetch %v, and returns %v (ADR 0064 §6)", what, ref, o.err)
}

// stops is gridTestStops for the old tree and the Edit of k.
func (k *gridTestChecked) stops(t *testing.T, what string, want error, fetches []block.Ref) {
	t.Helper()
	gridTestStops(t, what, k.blocks, k.trees, k.root, k.e, want, fetches)
}

// gridTestReads checks that a new fake with only these blocks reads every byte of
// f.
func gridTestReads(t *testing.T, what string, c gridTestCut, r Root, f gridTestFile, lists ...[]Block) {
	t.Helper()
	b := gridTestNewBlocks(t)
	for _, list := range lists {
		for _, l := range list {
			b.put(l.Ref, l.Plaintext)
		}
	}
	gridTestByHand(t, c, b, f, r).quick(t, what, 0, f.size)
}

// TestSpliceByHand covers ADR 0064 §2, §6 and §13, tests 29, 31 and 33: trees that
// were worked out by hand. nodes has each node of the new tree, from the top level
// down. fetched are places in the old tree, in the same order, and list is the
// number of blocks that are returned.
func TestSpliceByHand(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	sparse := []uint64{0, 1, 2, 23}
	for _, tc := range []struct {
		name    string
		slots   uint64
		data    []uint64
		size    uint64
		write   []uint64
		nodes   []string
		fetched []int
		list    int
	}{
		{"24 slots, a write of slot 7", 24, sparse, 24, []uint64{7}, []string{
			"n(12,4,3,none) n(12,1,1,none)",
			"n(3,3,3,none) h3 n(6,1,3,both)", "n(12,1,2,first)",
			"d3", "h1 d1 h4", "h11 d1"}, []int{0}, 5},
		{"24 slots, a write of slots 6 and 7", 24, sparse, 24, []uint64{6, 7}, []string{
			"n(12,5,3,none) n(12,1,1,none)",
			"n(3,3,3,none) h3 n(6,2,3,last)", "n(12,1,2,first)",
			"d3", "d2 h4", "h11 d1"}, []int{0}, 6},
		{"24 slots, a write of slots 7 and 10", 24, sparse, 24, []uint64{7, 10}, []string{
			"n(6,3,2,last) n(6,2,2,none) n(12,1,1,none)",
			"n(3,3,3,none) h3", "n(3,1,3,both) n(3,1,3,both)", "n(12,1,2,first)",
			"d3", "h1 d1 h1", "h1 d1 h1", "h11 d1"}, []int{0}, 8},
		{"24 slots, a write of slots 4 and 7", 24, sparse, 24, []uint64{4, 7}, []string{
			"n(12,5,3,none) n(12,1,1,none)",
			"n(3,3,3,none) n(3,1,3,both) n(6,1,3,both)", "n(12,1,2,first)",
			"d3", "h1 d1 h1", "h1 d1 h4", "h11 d1"}, []int{0}, 7},
		{"6 slots, a write of slot 2", 6, []uint64{0, 5}, 6, []uint64{2}, []string{
			"n(3,2,3,none) n(3,1,2,first)",
			"d1 h1 d1", "h2 d1"}, []int{0}, 4},
		{"3 full slots to 4", 3, gridTestFrom(0, 3), 4, nil, []string{
			"n(3,3,3,none) h1", "d3"}, []int{0}, 1},
		{"3 full slots to 4, with data", 3, gridTestFrom(0, 3), 4, []uint64{3}, []string{
			"n(3,3,3,none) n(1,1,1,none)", "d3", "d1"}, []int{0}, 3},
		{"6 full slots to 7", 6, gridTestFrom(0, 6), 7, nil, []string{
			"n(3,3,3,none) n(3,3,3,none) h1", "d3", "d3"}, []int{0, 2}, 1},
		{"12 full slots to 13", 12, gridTestFrom(0, 12), 13, nil, []string{
			"n(6,6,2,none) n(6,6,2,none) h1",
			"n(3,3,3,none) n(3,3,3,none)", "n(3,3,3,none) n(3,3,3,none)",
			"d3", "d3", "d3", "d3"}, []int{0, 2, 6}, 1},
		{"12 full slots to 13, with data", 12, gridTestFrom(0, 12), 13, []uint64{12}, []string{
			"n(6,6,2,none) n(6,6,2,none) n(1,1,1,none)",
			"n(3,3,3,none) n(3,3,3,none)", "n(3,3,3,none) n(3,3,3,none)", "n(1,1,1,none)",
			"d3", "d3", "d3", "d3", "d1"}, []int{0, 2, 6}, 4},
		{"9 full slots to 10", 9, gridTestFrom(0, 9), 10, nil, []string{
			"n(6,6,2,none) n(4,3,2,last)",
			"n(3,3,3,none) n(3,3,3,none)", "n(3,3,3,none) h1",
			"d3", "d3", "d3"}, []int{0, 3}, 3},
		{"3 full slots to 100", 3, gridTestFrom(0, 3), 100, nil, []string{
			"n(3,3,3,none) h97", "d3"}, []int{0}, 1},
		{"1 full slot to 12, with data in slot 11", 1, []uint64{0}, 12, []uint64{11}, []string{
			"d1 h10 d1"}, nil, 2},
		{"2 slots with a hole to 5", 2, []uint64{0}, 5, nil, []string{
			"d1 h4"}, []int{0}, 1},
		{"3 full slots to 12, with data in all", 3, gridTestFrom(0, 3), 12, gridTestFrom(3, 12), []string{
			"n(6,6,2,none) n(6,6,2,none)",
			"n(3,3,3,none) n(3,3,3,none)", "n(3,3,3,none) n(3,3,3,none)",
			"d3", "d3", "d3", "d3"}, []int{0}, 15},
		{"12 slots that end in a hole to 13", 12, []uint64{0, 1, 2}, 13, nil, []string{
			"n(3,3,3,none) h10", "d3"}, []int{0}, 1},

		// The new slot is after the old end, inside the old Ω, and in no old cell (§6,
		// Collect).
		{"16 full slots to 19, with data in slot 18", 16, gridTestFrom(0, 16), 19, []uint64{18}, []string{
			"n(6,6,2,none) n(6,6,2,none) n(7,5,3,none)",
			"n(3,3,3,none) n(3,3,3,none)", "n(3,3,3,none) n(3,3,3,none)", "n(3,3,3,none) n(3,1,2,last) n(1,1,1,none)",
			"d3", "d3", "d3", "d3", "d3", "d1 h2", "d1"}, []int{0, 3, 9}, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := gridTestSlots(c, tc.slots*slot, tc.data...)
			size := tc.size * slot
			k := gridTestEdit(t, c, old, Edit{Keep: old.size, Size: size, Chunks: gridTestNew(c, size, tc.write...)})
			var nodes []string
			for _, m := range k.after.nodes {
				nodes = append(nodes, gridTestText(c, m))
			}
			if !slices.Equal(nodes, tc.nodes) {
				t.Fatalf("the builder makes the nodes\n%q, want\n%q (ADR 0064 §2)", nodes, tc.nodes)
			}
			o := k.splices(t, tc.name, context.Background())
			gridTestWent(t, tc.name, k.blocks, o.log, k.refs(tc.fetched))
			if len(o.list) != tc.list {
				t.Errorf("the list has %d blocks, want %d (ADR 0064 §6, It returns)", len(o.list), tc.list)
			}
		})
	}
}

// TestSpliceOrderOfTheList covers ADR 0064 §6, It returns: the leaves come by slot,
// and a leaf that is an old one keeps its place.
func TestSpliceOrderOfTheList(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	old := gridTestSlots(c, 3*slot, 0, 1, 2)
	d := gridTestBytes(100, slot)
	k := gridTestEdit(t, c, old, Edit{3 * slot, 3 * slot, []Chunk{{1, d}, {2, old.slot(0)}}})
	o := k.splices(t, "slot 1 gets D and slot 2 gets A", context.Background())
	want := []block.Ref{gridTestRef(c.leaf, d), gridTestRef(c.leaf, old.slot(0)), k.after.nodes[0].ref}
	var got []block.Ref
	for _, l := range o.list {
		got = append(got, l.Ref)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the list is\n%v, want D, A and the node,\n%v (ADR 0064 §6, It returns)", got, want)
	}

	// The same bytes in two new slots are one block, at the first of them.
	k = gridTestEdit(t, c, old, Edit{3 * slot, 6 * slot, []Chunk{{1, d}, {3, slices.Clone(d)}, {5, old.slot(0)}}})
	o = k.splices(t, "slots 1 and 3 get D", context.Background())
	if len(o.list) != 5 {
		t.Errorf("the list has %d blocks, want 5: D, A and three nodes (ADR 0064 §6, It returns)", len(o.list))
	}

	// A built slot is at its place between two chunks.
	short := gridTestSlots(c, 2*slot+100, 0, 1, 2)
	k = gridTestEdit(t, c, short, Edit{2*slot + 100, 4 * slot, gridTestNew(c, 4*slot, 0, 3)})
	o = k.splices(t, "a built slot between two chunks", context.Background())
	if len(o.list) < 3 || o.list[1].Ref != gridTestRef(c.leaf, k.file.slot(2)) {
		t.Errorf("block 1 of the %d in the list is not the built slot (ADR 0064 §6, It returns)", len(o.list))
	}
}

// gridTestLists checks that list has the block ref.
func gridTestLists(t *testing.T, what string, list []Block, ref block.Ref) {
	t.Helper()
	if !slices.ContainsFunc(list, func(l Block) bool { return l.Ref == ref }) {
		t.Errorf("%s: %v is not in the list of %d blocks (ADR 0064 §6, It returns)", what, ref, len(list))
	}
}

// TestSpliceEqualNames covers ADR 0064 §6, It returns: a new node with the name of an
// old one at another place, and a chunk with the bytes of a node. Both are in the
// list.
func TestSpliceEqualNames(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	old := gridTestSlots(c, 15*slot, gridTestFrom(0, 15)...)
	k := gridTestEdit(t, c, old, Edit{15 * slot, 18 * slot, []Chunk{
		{12, gridTestBytes(100, slot)}, {15, old.slot(12)}, {16, old.slot(13)}, {17, old.slot(14)}}})
	if len(k.before.nodes) != 9 || k.before.nodes[8].off != 12*slot {
		t.Fatalf("15 full slots have %d nodes, want 9, the last at slot 12 (ADR 0064 §2)", len(k.before.nodes))
	}
	what := "the node over slots 15 to 17 is the old one over 12 to 14"
	o := k.splices(t, what, context.Background())
	gridTestLists(t, what, o.list, k.before.nodes[8].ref)
	gridTestWent(t, what, k.blocks, o.log, k.refs([]int{0, 3, 8}))
	if len(o.list) != 8 {
		t.Errorf("%s: the list has %d blocks, want 4 leaves and 4 nodes (ADR 0064 §6, It returns)", what, len(o.list))
	}

	// The last chunk has the bytes of the new node over slots 0 to 2. For the growth
	// slot 0 gets other bytes. With its old ones the node would be the one that was
	// fetched, and so not in the list.
	const size = 3*slot + 136
	x, y, z, d := gridTestBytes(1, slot), gridTestBytes(2, slot), gridTestBytes(3, slot), gridTestBytes(100, slot)
	node := gridTestBuild(t, c, gridTestNewBlocks(t), gridTestOf(c, 3*slot, [][]byte{d, y, z})).nodes[0]
	if len(node.plaintext) != 136 {
		t.Fatalf("a node of 3 leaves has %d bytes, want 136 (ADR 0064 §1)", len(node.plaintext))
	}
	p := slices.Clone(node.plaintext)
	for name, k := range map[string]*gridTestChecked{
		"Keep 0": gridTestEdit(t, c, gridTestSlots(c, 0), Edit{0, size, []Chunk{{0, d}, {1, y}, {2, z}, {3, p}}}),
		"growth": gridTestEdit(t, c, gridTestOf(c, 3*slot, [][]byte{x, y, z}), Edit{3 * slot, size, []Chunk{{0, d}, {3, p}}}),
	} {
		what := "a chunk with the bytes of a node, " + name
		o := k.splices(t, what, context.Background())
		for _, kind := range []seal.Kind{c.leaf, seal.KindIndirect} {
			gridTestLists(t, what, o.list, block.Ref{Kind: kind, Name: node.ref.Name})
		}
	}
}

// TestSpliceEachPlace covers ADR 0064 §6, How often, and §13, test 40: two places
// with one name are two fetches, for Splice and for Check.
func TestSpliceEachPlace(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	old := gridTestSame(c, 6, func(uint64) bool { return true })
	k := gridTestEdit(t, c, old, Edit{6 * slot, 6 * slot, gridTestNew(c, 6*slot, 0, 3)})
	if len(k.before.nodes) != 3 || k.before.nodes[1].ref != k.before.nodes[2].ref {
		t.Fatalf("the old tree has %d nodes, want the top and twice A (ADR 0064 §6)", len(k.before.nodes))
	}
	o := k.splices(t, "two places of A", context.Background())
	want := k.refs([]int{0, 1, 2})
	gridTestWent(t, "two places of A", k.blocks, o.log, want)
	gridTestInOrder(t, "Check of two places of A", k.blocks, want)
}

// TestSpliceShortLastChunk covers ADR 0064 §6, The slot at Keep: a short last chunk
// that gets longer is fetched once, as the last fetch, unless its slot is in
// Chunks.
func TestSpliceShortLastChunk(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	c := f.c
	inode := gridTestInodeCut(gridTestSmall[0])
	one := gridTestSlots(c, 1000, 0)
	least := gridTestSlots(c, 149, 0)
	hole := gridTestSlots(c, 2*slot+100, 0)
	const keep = 2*slot + 100
	for _, tc := range []struct {
		name   string
		cut    gridTestCut
		old    gridTestFile
		e      Edit
		nodes  []int
		leaves []uint64
	}{
		{"to 3 slots", c, f.short, Edit{keep, 3 * slot, nil}, []int{0}, []uint64{2}},
		{"by one byte", c, f.short, Edit{keep, keep + 1, nil}, []int{0}, []uint64{2}},
		{"to 7 slots and a part", c, f.short, Edit{keep, 7*slot + 9, gridTestNew(c, 7*slot+9, 0, 6)}, []int{0}, []uint64{2}},
		{"to 3 slots, with its slot in Chunks", c, f.short, Edit{keep, 3 * slot, gridTestNew(c, 3*slot, 2)}, []int{0}, nil},
		{"no growth, with another chunk", c, f.short, Edit{keep, keep, gridTestNew(c, keep, 0)}, []int{0}, nil},
		{"the last slot is a hole", c, hole, Edit{keep, 3 * slot, nil}, []int{0}, nil},
		{"the root is one chunk, to 2000 bytes", c, one, Edit{1000, 2000, nil}, nil, []uint64{0}},
		{"the root is one chunk, to 3 slots", c, one, Edit{1000, 3 * slot, nil}, nil, []uint64{0}},
		{"the root is one chunk, with slot 0 in Chunks", c, one, Edit{1000, 3 * slot, gridTestNew(c, 3*slot, 0)}, nil, nil},
		{"the root is one chunk of 149 bytes, to 150", c, least, Edit{149, 150, nil}, nil, []uint64{0}},
		{"the root is one chunk of 149 bytes, to 3 slots", c, least, Edit{149, 3 * slot, nil}, nil, []uint64{0}},
		{"the inode file", inode, gridTestSlots(inode, 65536+100, 0, 1), Edit{65536 + 100, 5 * 65536, nil}, []int{0}, []uint64{1}},
	} {
		k := gridTestEdit(t, tc.cut, tc.old, tc.e)
		o := k.splices(t, tc.name, context.Background())
		gridTestWent(t, tc.name, k.blocks, o.log, k.refs(tc.nodes, tc.leaves...))
	}

	// The built slot has the old 100 bytes, and then zeros.
	k := gridTestEdit(t, c, f.short, Edit{keep, 3 * slot, nil})
	o := k.splices(t, "to 3 slots", context.Background())
	if len(o.list) == 0 || len(o.list[0].Plaintext) != slot || !bytes.Equal(o.list[0].Plaintext[:100], f.short.slot(2)) ||
		!gridTestZero(o.list[0].Plaintext[100:]) {
		t.Errorf("the first of %d blocks is not the slot with the old 100 bytes and zeros (ADR 0064 §6, The slot at Keep)", len(o.list))
	}

	for fault, edit := range map[string]func(p []byte) []byte{
		"short": func(p []byte) []byte { return p[:len(p)-1] },
		"long":  func(p []byte) []byte { return append(p, 1) },
	} {
		for name, k := range map[string]*gridTestChecked{
			"under a node":          gridTestEdit(t, c, f.short, Edit{keep, 3 * slot, nil}),
			"the root is one chunk": gridTestEdit(t, c, one, Edit{1000, 3 * slot, nil}),
		} {
			refs := k.ways(gridTestRef)
			leaf := refs[len(refs)-1]
			k.blocks.change(leaf, edit)
			what := fmt.Sprintf("the old leaf is one byte too %s, %s", fault, name)
			gridTestStopsMalformed(t, what, k.blocks, k.trees, k.root, k.e, leaf, RuleLeaf, refs)
		}
	}
}

// TestSpliceLeafWithSpareCapacity covers ADR 0064 §6, The slot at Keep: the new slot
// is a new slice. Here the old leaf lies in a longer slice, so a Splice that makes it
// longer in place would write after its end.
func TestSpliceLeafWithSpareCapacity(t *testing.T) {
	const slot = 4096
	const keep = 2*slot + 100
	f := gridTestFiles(t)
	one := gridTestSlots(f.c, 1000, 0)
	for name, k := range map[string]*gridTestChecked{
		"under a node, to 3 slots":               gridTestEdit(t, f.c, f.short, Edit{keep, 3 * slot, nil}),
		"under a node, inside its slot":          gridTestEdit(t, f.c, f.short, Edit{keep, keep + 1000, nil}),
		"the root is one chunk, to 3 slots":      gridTestEdit(t, f.c, one, Edit{1000, 3 * slot, nil}),
		"the root is one chunk, inside its slot": gridTestEdit(t, f.c, one, Edit{1000, 2000, nil}),
	} {
		var whole []byte
		n := 0
		k.blocks.leafAct = func(ctx context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error) {
			p, err := gridTestGood(ctx, b, r)
			if err != nil {
				return nil, err
			}
			n = len(p)
			whole = bytes.Repeat([]byte{0xAA}, n+2*slot)
			copy(whole, p)
			return whole[:n], nil
		}
		what := "a leaf with spare capacity, " + name
		o := k.splices(t, what, context.Background())
		at := k.e.Keep / slot
		if n == 0 || !bytes.Equal(whole[:n], k.old.slot(at)) || bytes.Count(whole[n:], []byte{0xAA}) != 2*slot {
			t.Errorf("%s: the %d bytes of the leaf, or those after them, have changed (ADR 0064 §6, The slot at Keep)", what, n)
		}

		// If the built slot lay in the same memory, it would change now.
		for i := range whole {
			whole[i] = 0x55
		}
		built := k.file.slot(at)
		for _, l := range o.list {
			if l.Ref == gridTestRef(f.c.leaf, built) && !bytes.Equal(l.Plaintext, built) {
				t.Errorf("%s: the built slot lies in the memory that Fetch returned (ADR 0064 §6, The slot at Keep)", what)
			}
		}
	}
}

// TestSpliceLargestFile covers ADR 0064 §9, §12 and The test surface, P6: a Size that
// is MaxSize is accepted. The builder is too slow for it, so the tree is made by hand.
func TestSpliceLargestFile(t *testing.T) {
	const slot = 4096
	ctx := context.Background()
	p := gridTestBytes(1, slot)
	c := gridTestDataCut(t, slot, gridTestReal)
	largest := c.layout.MaxSize()
	made := gridTestNewBlocks(t)
	top := gridTestNode(t, c.grid, made, 0, Entry{Span: largest - slot}, gridTestLeaf(made, c.leaf, p))
	ref := gridTestNodeRef(top)
	for _, tc := range []struct {
		name   string
		chunks []Chunk
		root   Root
		list   []Block
	}{
		{"a hole", nil, Root{Size: largest}, nil},
		{"a chunk in the last slot", []Chunk{{largest/slot - 1, p}}, gridTestRoot(0, top),
			[]Block{{Ref: gridTestRef(c.leaf, p), Plaintext: p}, {Ref: ref, Plaintext: made.blocks[ref]}}},
	} {
		what := "a file of MaxSize, " + tc.name
		b := gridTestNewBlocks(t)
		trees := gridTestTrees(t, c, b)
		e := Edit{Size: largest, Chunks: tc.chunks}
		o := gridTestSplice(t, ctx, b, trees, Root{}, e)
		diff := gridTestDiff(o.list, tc.list, []bool{true, false})
		if o.gridTestOutcome != gridTestAccept || o.root != tc.root || diff != "" {
			t.Errorf("%s: Splice %s with %v and the root %+v, want nil and %+v. %s (ADR 0064 §2, §9)", what, o.end, o.err, o.root, tc.root,
				diff)
		}
		gridTestWent(t, what, b, o.log, nil)
		if err := trees.Check(ctx, Root{}, e, tc.root, tc.list); err != nil {
			t.Errorf("%s: Check of the right result = %v, want nil (ADR 0064 §13, test 40)", what, err)
		}
	}
}

// TestSpliceInodeFileIsNeverInline covers ADR 0064 §1, §2 and §10: an inode file of up
// to 148 bytes is a leaf or a hole. When it grows, that leaf is fetched.
func TestSpliceInodeFileIsNeverInline(t *testing.T) {
	const slot = 65536
	c := gridTestInodeCut(gridTestSmall[0])
	for _, size := range []uint64{1, 100, 148} {
		for name, chunks := range map[string][]Chunk{
			"data":     gridTestNew(c, size, 0),
			"zeros":    gridTestZeros(c, size, 0),
			"no chunk": nil,
		} {
			what := fmt.Sprintf("a new inode file of %d bytes, %s", size, name)
			o := gridTestEdit(t, c, gridTestSlots(c, 0), Edit{0, size, chunks}).splices(t, what, context.Background())
			used, blocks := uint64(0), 0
			if name == "data" {
				used, blocks = size, 1
			}
			if o.root.Used != used || o.root.Inline != ([InlineSize]byte{}) || len(o.list) != blocks {
				t.Errorf("%s: the root is %+v with %d blocks, want the used %d, no inline byte and %d (ADR 0064 §1)", what, o.root, len(o.list),
					used, blocks)
			}
		}
	}
	for _, size := range []uint64{101, 5000, slot, 3*slot + 7} {
		what := fmt.Sprintf("an inode file of 100 bytes to %d", size)
		k := gridTestEdit(t, c, gridTestSlots(c, 100, 0), Edit{100, size, nil})
		o := k.splices(t, what, context.Background())
		gridTestWent(t, what, k.blocks, o.log, k.refs(nil, 0))
	}
}

// TestSpliceInline covers ADR 0064 §6, §14 and The test surface, P6: an inline file
// grows without a fetch, also if its bytes or its chunks are zeros.
func TestSpliceInline(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	for name, old := range map[string]gridTestFile{
		"100 of data":  gridTestSlots(c, 100, 0),
		"100 of zeros": gridTestSlots(c, 100),
		"148 of data":  gridTestSlots(c, 148, 0),
		"148 of zeros": gridTestSlots(c, 148),
	} {
		for _, size := range []uint64{100, 120, 148, 149, 5000, 12288} {
			if size < old.size {
				continue
			}
			last := (size - 1) / slot
			for what, chunks := range map[string][]Chunk{
				"no chunk":                nil,
				"a chunk in slot 0":       gridTestNew(c, size, 0),
				"zeros in slot 0":         gridTestZeros(c, size, 0),
				"a chunk in the last one": gridTestNew(c, size, last),
				"zeros in the last one":   gridTestZeros(c, size, last),
			} {
				k := gridTestEdit(t, c, old, Edit{old.size, size, chunks})
				o := k.splices(t, fmt.Sprintf("inline bytes, %s, to %d, %s", name, size, what), context.Background())
				if len(o.log) != 0 {
					t.Errorf("inline bytes, %s, to %d, %s: there were %d fetches, want none (ADR 0064 §6)", name, size, what, len(o.log))
				}
			}
		}
	}
}

// TestSpliceNoChange covers ADR 0064 §6, step 3, and §13, test 37: an Edit that
// changes nothing gives the old root and no blocks, without a fetch.
func TestSpliceNoChange(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	for name, old := range map[string]gridTestFile{
		"D12":            f.d12,
		"a short end":    f.short,
		"a chunk":        gridTestSlots(f.c, slot, 0),
		"a hole":         gridTestSlots(f.c, 2*slot),
		"an inline file": gridTestSlots(f.c, 100, 0),
		"an empty file":  gridTestSlots(f.c, 0),
	} {
		for _, chunks := range [][]Chunk{nil, {}} {
			k := gridTestEdit(t, f.c, old, Edit{old.size, old.size, chunks})
			o := k.splices(t, name, context.Background())
			if o.root != k.root || len(o.list) != 0 || len(o.log) != 0 {
				t.Errorf("%s: no change gives %+v, %d blocks and %d fetches, want the old root, none and none (ADR 0064 §6)", name, o.root,
					len(o.list), len(o.log))
			}
		}
		k := gridTestEdit(t, f.c, old, Edit{0, 0, nil})
		if o := k.splices(t, name+", Keep 0 and Size 0", context.Background()); o.root != (Root{}) {
			t.Errorf("%s, Keep 0 and Size 0: the root is %+v, want the zero Root (ADR 0064 §6)", name, o.root)
		}
	}
}

// TestSpliceNilAndEmpty covers ADR 0064, The test surface, P6: nil and empty Chunks
// are the same.
func TestSpliceNilAndEmpty(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	for _, chunks := range [][]Chunk{nil, {}} {
		for name, e := range map[string]Edit{"growth": {12 * slot, 13 * slot, chunks}, "Keep 0": {0, 13 * slot, chunks}} {
			gridTestEdit(t, f.c, f.d12, e).splices(t, fmt.Sprintf("%s, Chunks nil is %v", name, chunks == nil), context.Background())
		}
	}
}

// TestSpliceTwice covers ADR 0064, The test surface, P6: two calls at once share all
// arguments, on one Trees.
func TestSpliceTwice(t *testing.T) {
	f := gridTestFiles(t)
	for name, k := range map[string]*gridTestChecked{"a write": f.write0(t), "a built slot": f.grow(t)} {
		want, given, _ := k.exact(gridTestRef)
		for range 10 {
			var roots [2]Root
			var lists [2][]Block
			var errs [2]error
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := range errs {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					roots[i], lists[i], errs[i] = k.trees.Splice(context.Background(), k.root, k.e)
				}()
			}
			close(start)
			wg.Wait()
			for i, err := range errs {
				if diff := gridTestDiff(lists[i], want, given); err != nil || roots[i] != k.after.root || diff != "" {
					t.Errorf("%s: splice %d of two at once gives %+v and %v, want %+v and nil. %s (ADR 0064 §10)", name, i, roots[i], err,
						k.after.root, diff)
				}
			}
		}
	}
}

// TestSpliceCtx covers ADR 0064 §12: Splice looks at ctx only through Fetch.
func TestSpliceCtx(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	inline := gridTestSlots(f.c, 100, 0)
	for name, k := range map[string]*gridTestChecked{
		"Keep 0":         gridTestEdit(t, f.c, f.d12, Edit{0, 5 * slot, gridTestNew(f.c, 5*slot, 0, 4)}),
		"no change":      gridTestEdit(t, f.c, f.d12, Edit{12 * slot, 12 * slot, nil}),
		"an inline file": gridTestEdit(t, f.c, inline, Edit{100, 5 * slot, nil}),
		"a hole":         gridTestEdit(t, f.c, gridTestSlots(f.c, 2*slot), Edit{2 * slot, 5 * slot, gridTestNew(f.c, 5*slot, 1)}),
	} {
		k.blocks.heeds = true
		k.splices(t, "an ended ctx and no fetch, "+name, ended)
	}
	for name, k := range map[string]*gridTestChecked{"a write": f.write0(t), "a built slot": f.grow(t)} {
		k.splices(t, "an ended ctx that Fetch ignores, "+name, ended)
		k.blocks.heeds = true
		o := gridTestSplice(t, ended, k.blocks, k.trees, k.root, k.e)
		if o.end != gridTestReturned || o.err != context.Canceled {
			t.Errorf("an ended ctx, %s: Splice %s with %v, want context.Canceled as it is (ADR 0064 §12)", name, o.end, o.err)
		}
		gridTestWent(t, "an ended ctx, "+name, k.blocks, o.log, k.refs([]int{0}))
	}

	// The ctx ends when the old leaf is fetched.
	for name, k := range map[string]*gridTestChecked{
		"under a node":          f.grow(t),
		"the root is one chunk": gridTestEdit(t, f.c, gridTestSlots(f.c, 1000, 0), Edit{1000, 3 * slot, nil}),
	} {
		live, cancel := context.WithCancel(context.Background())
		k.blocks.heeds = true
		k.blocks.leafAct = gridTestCall(cancel)
		o := gridTestSplice(t, live, k.blocks, k.trees, k.root, k.e)
		cancel()
		if o.end != gridTestReturned || o.err != context.Canceled {
			t.Errorf("the ctx ends at the old leaf, %s: Splice %s with %v, want context.Canceled as it is (ADR 0064 §12)", name, o.end, o.err)
		}
		gridTestWent(t, "the ctx ends at the old leaf, "+name, k.blocks, o.log, k.ways(gridTestRef))
	}
}

// TestSpliceInvalid covers ADR 0064 §10, §12 and The test surface, P6: an Edit that
// breaks its contract, without a fetch.
func TestSpliceInvalid(t *testing.T) {
	const slot = 4096
	s, _ := gridTestD12(t)
	largest := s.cut.layout.MaxSize()
	full, short := gridTestBytes(1, slot), gridTestBytes(2, 100)
	for _, tc := range []struct {
		name string
		e    Edit
		want error
	}{
		{"Size above MaxSize", Edit{12 * slot, largest + 1, nil}, ErrTooLarge},
		{"Size above MaxSize, Keep 0", Edit{0, largest + 1, nil}, ErrTooLarge},
		{"Size 2^64 - 1", Edit{12 * slot, 1<<64 - 1, nil}, ErrTooLarge},
		{"Keep above Size", Edit{12 * slot, 12*slot - 1, nil}, ErrInvalid},
		{"Keep above the old size", Edit{12*slot + 1, 13 * slot, nil}, ErrInvalid},
		{"an Index twice", Edit{12 * slot, 12 * slot, []Chunk{{3, full}, {3, full}}}, ErrInvalid},
		{"an Index below the one before it", Edit{12 * slot, 12 * slot, []Chunk{{3, full}, {2, full}}}, ErrInvalid},
		{"an Index that is the number of slots", Edit{12 * slot, 12 * slot, []Chunk{{12, full}}}, ErrInvalid},
		{"the same, after a short last slot", Edit{11 * slot, 11*slot + 100, []Chunk{{12, short}}}, ErrInvalid},
		{"an Index of 2^52", Edit{12 * slot, 12 * slot, []Chunk{{1 << 52, full}}}, ErrInvalid},
		{"an Index of 2^64 - 1", Edit{12 * slot, 12 * slot, []Chunk{{1<<64 - 1, full}}}, ErrInvalid},
		{"an Index of 2^52, Keep 0", Edit{0, 12 * slot, []Chunk{{1 << 52, full}}}, ErrInvalid},
		{"a full slot, one byte short", Edit{12 * slot, 12 * slot, []Chunk{{0, full[:slot-1]}}}, ErrInvalid},
		{"a full slot, one byte long", Edit{12 * slot, 12 * slot, []Chunk{{0, gridTestBytes(1, slot+1)}}}, ErrInvalid},
		{"a short last slot, one byte short", Edit{11 * slot, 11*slot + 100, []Chunk{{11, short[:99]}}}, ErrInvalid},
		{"a short last slot, one byte long", Edit{11 * slot, 11*slot + 100, []Chunk{{11, full[:101]}}}, ErrInvalid},
		{"an inline Size, one byte short", Edit{100, 100, []Chunk{{0, short[:99]}}}, ErrInvalid},
		{"an inline Size, one byte long", Edit{100, 100, []Chunk{{0, full[:101]}}}, ErrInvalid},
		{"a chunk with Size 0", Edit{0, 0, []Chunk{{0, full}}}, ErrInvalid},
		{"an empty chunk with Size 0", Edit{0, 0, []Chunk{{0, nil}}}, ErrInvalid},
	} {
		gridTestStops(t, tc.name, s.blocks, s.trees, s.root, tc.e, tc.want, nil)
	}
}

// TestSpliceOrderOfTheErrors covers ADR 0064 §12, §14 and The test surface, P6: the
// errors before any fetch. Each case whose name begins with "then" has the faults of
// those after it too.
func TestSpliceOrderOfTheErrors(t *testing.T) {
	const slot = 4096
	s, _ := gridTestD12(t)
	largest := s.cut.layout.MaxSize()
	full := gridTestBytes(1, slot)
	malformed := Root{Size: 3 * slot, Used: 3 * slot, Name: seal.Name{1}}
	deep := Root{Size: 3 * slot, Used: 3 * slot, Depth: 2, Name: seal.Name{1}}
	wrong := []Chunk{{5, full}, {5, full}}
	zeros := gridTestZeros(s.cut, 2*slot, 0)

	gridTestStopsMalformed(t, "a malformed old root first", s.blocks, s.trees, malformed, Edit{2 * slot, largest + 1, wrong}, block.Ref{},
		RuleRootShape, nil)
	gridTestStopsMalformed(t, "a malformed old root and no change", s.blocks, s.trees, malformed, Edit{3 * slot, 3 * slot, nil}, block.Ref{},
		RuleRootShape, nil)
	for _, tc := range []struct {
		name string
		old  Root
		e    Edit
		want error
	}{
		{"then Size", deep, Edit{2 * slot, largest + 1, wrong}, ErrTooLarge},
		{"then the other fields", deep, Edit{2 * slot, 2 * slot, wrong}, ErrInvalid},
		{"then the depth", deep, Edit{2 * slot, 2 * slot, zeros}, ErrLayout},
		{"the depth and no change", deep, Edit{3 * slot, 3 * slot, nil}, ErrLayout},
		{"then a cut", s.root, Edit{2 * slot, 2 * slot, zeros}, errNotYet},
		{"Keep 0, Size first", malformed, Edit{0, largest + 1, wrong}, ErrTooLarge},
		{"Keep 0, then the other fields", malformed, Edit{0, 2 * slot, wrong}, ErrInvalid},
	} {
		gridTestStops(t, tc.name, s.blocks, s.trees, tc.old, tc.e, tc.want, nil)
	}
	if text := errNotYet.Error(); text != "not supported yet" {
		t.Errorf("the text of errNotYet is %q, want %q (ADR 0064 §14)", text, "not supported yet")
	}
}

// TestSpliceRefusesACut covers ADR 0064 §14, The cut: errNotYet before any fetch.
func TestSpliceRefusesACut(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	inline := gridTestSlots(f.c, 100, 0)
	hole := gridTestSlots(f.c, 2*slot)
	for _, tc := range []struct {
		name string
		old  gridTestFile
		e    Edit
	}{
		{"D12 to 3 slots", f.d12, Edit{3 * slot, 3 * slot, nil}},
		{"D12 to 3 slots, and growth back", f.d12, Edit{3 * slot, 12 * slot, nil}},
		{"D12 by one byte", f.d12, Edit{12*slot - 1, 12*slot - 1, nil}},
		{"D12 to one byte, with a chunk", f.d12, Edit{1, 13 * slot, gridTestNew(f.c, 13*slot, 0, 12)}},
		{"one chunk", gridTestSlots(f.c, slot, 0), Edit{1000, 1000, nil}},
		{"an inline file", inline, Edit{50, 50, nil}},
		{"an inline file, and growth", inline, Edit{50, 120, nil}},
		{"a hole", hole, Edit{slot, slot, nil}},
		{"a hole, and growth", hole, Edit{slot, 3 * slot, nil}},
	} {
		gridTestEdit(t, f.c, tc.old, tc.e).stops(t, "a cut of "+tc.name, errNotYet, nil)
	}
}

// TestSpliceRefusesANewHole covers ADR 0064 §14, The hole: zeros over a leaf give
// errNotYet after all fetches. Every error of a fetch comes first.
func TestSpliceRefusesANewHole(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	c := f.c
	const keep = 2*slot + 100
	k := gridTestEdit(t, c, f.d12, Edit{12 * slot, 12 * slot, gridTestZeros(c, 12*slot, 0)})
	k.stops(t, "D12, zeros in slot 0", errNotYet, k.refs([]int{0, 1, 3}))
	k = gridTestEdit(t, c, f.short, Edit{keep, 3 * slot, gridTestZeros(c, 3*slot, 0)})
	k.stops(t, "zeros in slot 0, and a built slot", errNotYet, k.refs([]int{0}, 2))
	k = gridTestEdit(t, c, f.short, Edit{keep, 3 * slot, gridTestZeros(c, 3*slot, 2)})
	k.stops(t, "zeros in the last slot, which gets longer", errNotYet, k.refs([]int{0}))
	k = gridTestEdit(t, c, gridTestSlots(c, slot, 0), Edit{slot, slot, gridTestZeros(c, slot, 0)})
	k.stops(t, "zeros in the only chunk", errNotYet, nil)
	k = gridTestEdit(t, c, gridTestSlots(c, 1000, 0), Edit{1000, 3 * slot, gridTestZeros(c, 3*slot, 0)})
	k.stops(t, "zeros in the only chunk, and growth", errNotYet, nil)

	// A built slot of zeros. Splice makes no leaf of zeros, so these trees are made by
	// hand.
	h := &gridTestHand{t: t, c: c, b: gridTestNewBlocks(t)}
	trees := gridTestTrees(t, c, h.b)
	zeros := gridTestLeaf(h.b, c.leaf, make([]byte, 100))
	root := gridTestRoot(0, h.node(0, h.leaf(slot), h.leaf(slot), zeros))
	gridTestStops(t, "a built slot of zeros under a node", h.b, trees, root, Edit{keep, 3 * slot, nil}, errNotYet,
		[]block.Ref{{Kind: seal.KindIndirect, Name: root.Name}, {Kind: c.leaf, Name: zeros.Name}})
	zeros = gridTestLeaf(h.b, c.leaf, make([]byte, 1000))
	root = Root{Size: 1000, Used: 1000, Name: zeros.Name}
	gridTestStops(t, "a built slot of zeros, and the root is one chunk", h.b, trees, root, Edit{1000, 3 * slot, nil}, errNotYet,
		[]block.Ref{{Kind: c.leaf, Name: zeros.Name}})

	// The faults that come before it.
	k = gridTestEdit(t, c, f.d12, Edit{12 * slot, 12 * slot, append(gridTestZeros(c, 12*slot, 0), gridTestNew(c, 12*slot, 11)...)})
	missing := k.before.nodes[6].ref
	k.blocks.remove(missing)
	k.blocks.meet(k.refs([]int{3, 6})...)
	gridTestStopsMissing(t, "zeros in slot 0, and a missing node over slot 11", k.blocks, k.trees, k.root, k.e, missing,
		k.refs([]int{0, 1, 2, 3, 6}))
	k = gridTestEdit(t, c, f.short, Edit{keep, 3 * slot, gridTestZeros(c, 3*slot, 0)})
	leaf := gridTestRef(c.leaf, f.short.slot(2))
	k.blocks.remove(leaf)
	gridTestStopsMissing(t, "zeros in slot 0, and a missing old leaf", k.blocks, k.trees, k.root, k.e, leaf, k.refs([]int{0}, 2))

	// Zeros where no leaf is.
	for _, tc := range []struct {
		name string
		old  gridTestFile
		e    Edit
	}{
		{"in a hole of the top node", f.e12, Edit{12 * slot, 12 * slot, gridTestZeros(c, 12*slot, 4)}},
		{"in a hole of a node of level 0", f.e12, Edit{12 * slot, 12 * slot, gridTestZeros(c, 12*slot, 7)}},
		{"in a hole that is the whole file", gridTestSlots(c, 2*slot), Edit{2 * slot, 2 * slot, gridTestZeros(c, 2*slot, 1)}},
		{"after the old end", f.d12, Edit{12 * slot, 14 * slot, gridTestZeros(c, 14*slot, 12, 13)}},
		{"with Keep 0", f.d12, Edit{0, 12 * slot, append(gridTestZeros(c, 12*slot, 0), gridTestNew(c, 12*slot, 3)...)}},
	} {
		gridTestEdit(t, c, tc.old, tc.e).splices(t, "zeros "+tc.name, context.Background())
	}
}

// TestSpliceName covers ADR 0064 §12 and The test surface, P6: an error, a panic and
// a Goexit of Name go on to the caller, for a leaf and for a node.
func TestSpliceName(t *testing.T) {
	f := gridTestFiles(t)
	fault := errors.New("the error of the test")
	value := &struct{ name string }{"the value of the test"}
	for _, kind := range []seal.Kind{seal.KindData, seal.KindIndirect} {
		for _, tc := range []struct {
			name string
			act  func() (block.Ref, error)
			want gridTestOutcome
		}{
			{"an error", func() (block.Ref, error) { return block.Ref{}, fault }, gridTestOutcome{end: gridTestReturned, err: fault}},
			{"a panic", func() (block.Ref, error) { panic(value) }, gridTestOutcome{end: gridTestPanicked, value: value}},
			{"a Goexit", func() (block.Ref, error) {
				runtime.Goexit()
				return block.Ref{}, nil
			}, gridTestOutcome{end: gridTestExited}},
		} {
			k := f.write0(t)
			k.blocks.onName(func(got seal.Kind, plaintext []byte) (block.Ref, error) {
				if got == kind {
					return tc.act()
				}
				return gridTestRef(got, plaintext), nil
			})
			what := fmt.Sprintf("%s of Name for the kind %v", tc.name, kind)
			o := gridTestSplice(t, context.Background(), k.blocks, k.trees, k.root, k.e)
			if o.gridTestOutcome != tc.want {
				t.Errorf("%s: Splice %s with the error %v and the value %v, want: %s, %v, %v (ADR 0064 §12)", what, o.end, o.err, o.value,
					tc.want.end, tc.want.err, tc.want.value)
			}
			gridTestWent(t, what, k.blocks, o.log, k.refs([]int{0, 1, 3}))
		}
	}
}

// TestSpliceNameFailsAtEachCall covers ADR 0064 §12 and The test surface, P6: an error
// of Name comes back as it is, whichever call gives it, and no call of Name follows.
// The number of calls is taken from a run without a fault, since it is not promised.
func TestSpliceNameFailsAtEachCall(t *testing.T) {
	const slot = 4096
	const keep = 2*slot + 100
	f := gridTestFiles(t)
	for _, tc := range []struct {
		name          string
		old           gridTestFile
		e             Edit
		before, after uint32
	}{
		{"only a built slot", f.short, Edit{keep, 3 * slot, nil}, 1, 1},
		{"a built slot and a chunk after it", f.short, Edit{keep, 4 * slot, gridTestNew(f.c, 4*slot, 3)}, 1, 2},
		{"growth from one node to depth 3", gridTestSlots(f.c, 3*slot, 0, 1, 2),
			Edit{3 * slot, 12 * slot, gridTestNew(f.c, 12*slot, gridTestFrom(3, 12)...)}, 1, 3},
		{"a write at depth 3", f.d12, Edit{12 * slot, 12 * slot, gridTestNew(f.c, 12*slot, 0)}, 3, 3},
	} {
		k := gridTestEdit(t, f.c, tc.old, tc.e)
		if k.root.Depth != tc.before || k.after.root.Depth != tc.after {
			t.Fatalf("%s: the depths are %d and %d, want %d and %d (ADR 0064 §2)", tc.name, k.root.Depth, k.after.root.Depth, tc.before, tc.after)
		}
		o := gridTestSplice(t, context.Background(), k.blocks, k.trees, k.root, k.e)
		n := k.blocks.named()
		if o.gridTestOutcome != gridTestAccept || o.root != k.after.root || n == 0 {
			t.Fatalf("%s: Splice %s with %v, the root %+v and %d calls of Name, want nil, %+v and at least one (ADR 0064 §6)", tc.name, o.end,
				o.err, o.root, n, k.after.root)
		}
		for bad := 1; bad <= n; bad++ {
			fault := fmt.Errorf("the error of call %d", bad)
			k := gridTestEdit(t, f.c, tc.old, tc.e)
			calls := 0
			k.blocks.onName(func(kind seal.Kind, plaintext []byte) (block.Ref, error) {
				calls++
				if calls == bad {
					return block.Ref{}, fault
				}
				return gridTestRef(kind, plaintext), nil
			})
			o := gridTestSplice(t, context.Background(), k.blocks, k.trees, k.root, k.e)
			if o.end != gridTestReturned || o.err != fault || o.root != (Root{}) || o.list != nil {
				t.Errorf("%s: call %d of %d of Name fails: Splice %s with %v, the root %+v and %d blocks (nil is %v), want that error itself, the "+
					"zero Root and nil (ADR 0064 §12)", tc.name, bad, n, o.end, o.err, o.root, len(o.list), o.list == nil)
			}
			if calls != bad {
				t.Errorf("%s: call %d of %d of Name fails, and there are %d calls, want none after it (ADR 0064 §12)", tc.name, bad, n, calls)
			}
		}
	}
}

// TestSpliceKeep0 covers ADR 0064 §6, step 1, and §13, test 35: with Keep 0 nothing
// of the old root is looked at, and the list alone gives every byte.
func TestSpliceKeep0(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	c := f.c

	// off is a top node of level 1 over one slot and a hole of 3 slots.
	b := gridTestNewBlocks(t)
	off := gridTestNode(t, c.grid, b, 1, gridTestNode(t, c.grid, b, 0, gridTestLeaf(b, c.leaf, gridTestBytes(1, slot))),
		Entry{Span: 3 * slot})
	for name, old := range map[string]Root{
		"a malformed old root":              {Size: 2 * slot, Used: 2 * slot, Name: seal.Name{1}},
		"an old root above MaxSize":         {Size: 1<<64 - 1, Depth: 200},
		"a depth that is too large":         {Size: 3 * slot, Used: 3 * slot, Depth: 2, Name: seal.Name{1}},
		"an old tree that is off the grid":  gridTestRoot(1, off),
		"an old root that nobody has":       {Size: 12 * slot, Used: 12 * slot, Depth: 3, Name: seal.Name{1}},
		"an old root with a bad inline end": {Size: 1, Used: 1, Inline: [InlineSize]byte{1, 1}},
	} {
		for what, e := range map[string]Edit{
			"new chunks": {0, 5*slot + 10, gridTestNew(c, 5*slot+10, 0, 5)},
			"a hole":     {0, 5 * slot, nil},
			"inline":     {0, 100, gridTestNew(c, 100, 0)},
			"empty":      {0, 0, nil},
		} {
			k := gridTestEdit(t, c, f.d12, e)
			k.root = old
			k.splices(t, name+", Keep 0, "+what, context.Background())
		}
	}

	// With Keep 0 the fake has no old block, so every old node is missing.
	var chunks []Chunk
	for i := range uint64(12) {
		chunks = append(chunks, Chunk{Index: i, Data: f.d12.slot(i)})
	}
	k := gridTestEdit(t, c, f.d12, Edit{0, 12 * slot, chunks})
	o := k.splices(t, "all slots again", context.Background())
	if o.root != k.root {
		t.Errorf("all slots again: the root is %+v, want the old one, %+v (ADR 0064 §2)", o.root, k.root)
	}
	gridTestReads(t, "all slots again, only the list", c, o.root, f.d12, o.list)
}

// TestSpliceTwoFromOneRoot covers ADR 0064 §13, test 36: two splices from one stored
// root, and the blocks of the first are never stored.
func TestSpliceTwoFromOneRoot(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	c := f.c
	stored := gridTestWhole(gridTestBuild(t, c, gridTestNewBlocks(t), f.d12))
	first := Edit{12 * slot, 14 * slot, gridTestNew(c, 14*slot, 0, 13)}
	second := Edit{12 * slot, 15 * slot, append(slices.Clone(first.Chunks), Chunk{Index: 14, Data: gridTestBytes(300, slot)})}
	gridTestEdit(t, c, f.d12, first).splices(t, "the splice that is not stored", context.Background())
	k := gridTestEdit(t, c, f.d12, second)
	o := k.splices(t, "the second splice", context.Background())
	gridTestReads(t, "the second splice and the stored root", c, o.root, k.file, stored, o.list)
}

// TestSpliceNeedsNoNeighbour covers ADR 0064 §6 and §13, tests 37 and 38: a
// neighbour is not fetched, so a write and a growth succeed while it is missing or
// malformed.
func TestSpliceNeedsNoNeighbour(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	grow := func() *gridTestChecked {
		return gridTestEdit(t, f.c, f.d12, Edit{12 * slot, 13 * slot, gridTestNew(f.c, 13*slot, 12)})
	}
	for _, tc := range []struct {
		name string
		make func() *gridTestChecked
		on   []int
	}{
		{"a write to slot 0", func() *gridTestChecked { return f.write0(t) }, []int{0, 1, 3}},
		{"growth", grow, []int{0, 2, 6}},
	} {
		for what, spoil := range map[string]func(b *gridTestBlocks, ref block.Ref){
			"missing":   func(b *gridTestBlocks, ref block.Ref) { b.remove(ref) },
			"malformed": func(b *gridTestBlocks, ref block.Ref) { b.change(ref, gridTestMagic) },
		} {
			k := tc.make()
			for place, m := range k.before.nodes {
				if !slices.Contains(tc.on, place) {
					spoil(k.blocks, m.ref)
				}
			}
			o := k.splices(t, fmt.Sprintf("%s, and all neighbours are %s", tc.name, what), context.Background())
			gridTestWent(t, tc.name, k.blocks, o.log, k.refs(tc.on))
		}

		// A node on the way is needed. Nothing below it is fetched.
		for i, place := range tc.on {
			k := tc.make()
			ref, fetches := k.before.nodes[place].ref, k.refs(tc.on[:i+1])
			k.blocks.remove(ref)
			what := fmt.Sprintf("%s, and node %d is missing", tc.name, place)
			gridTestStopsMissing(t, what, k.blocks, k.trees, k.root, k.e, ref, fetches)
			k = tc.make()
			k.blocks.change(ref, gridTestMagic)
			what = fmt.Sprintf("%s, and node %d is malformed", tc.name, place)
			gridTestStopsMalformed(t, what, k.blocks, k.trees, k.root, k.e, ref, RuleMagic, fetches)
		}
	}

	k := f.grow(t)
	leaf := gridTestRef(f.c.leaf, f.short.slot(2))
	k.blocks.remove(leaf)
	gridTestStopsMissing(t, "growth, and the short last leaf is missing", k.blocks, k.trees, k.root, k.e, leaf, k.refs([]int{0}, 2))
}

// TestSpliceFalseEntries covers ADR 0064 §8 and §13, tests 37 and 39: false entries
// in the old tree. One that is not on the way changes no fetch. One that is gives
// RuleChild with the Ref of the node, and a false used of the root RuleRootUsed with
// the zero Ref.
func TestSpliceFalseEntries(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	k := f.write0(t)
	top := k.before.nodes[0]
	retop := func(edit func(e []Entry)) Root {
		entries := slices.Clone(top.entries)
		edit(entries)
		return gridTestRoot(top.level, gridTestNode(t, f.c.grid, k.blocks, top.level, entries...))
	}

	false1 := retop(func(e []Entry) { e[1].Child.HoleFirst = true })
	o := gridTestSplice(t, context.Background(), k.blocks, k.trees, false1, k.e)
	if o.gridTestOutcome != gridTestAccept {
		t.Errorf("a false end of B, which is not on the way: Splice %s with %v, want nil (ADR 0064 §8)", o.end, o.err)
	}
	topRef := block.Ref{Kind: seal.KindIndirect, Name: false1.Name}
	gridTestWent(t, "a false end of B", k.blocks, o.log, append([]block.Ref{topRef}, k.refs([]int{1, 3})...))

	a := k.before.nodes[1].ref
	for name, edit := range map[string]func(e []Entry){
		"used":  func(e []Entry) { e[0].Child.Used -= slot },
		"count": func(e []Entry) { e[0].Child.Entries = 3 },
		"end":   func(e []Entry) { e[0].Child.HoleFirst = true },
	} {
		r := retop(edit)
		ref := block.Ref{Kind: seal.KindIndirect, Name: r.Name}
		gridTestStopsMalformed(t, "a false "+name+" of A", k.blocks, k.trees, r, k.e, a, RuleChild, []block.Ref{ref, a})
	}

	r := k.root
	r.Used -= slot
	gridTestStopsMalformed(t, "a false used of the root", k.blocks, k.trees, r, k.e, block.Ref{}, RuleRootUsed, k.refs([]int{0}))
}

// gridTestHand makes the nodes of an old tree by hand. Each of its leaves has other
// bytes.
type gridTestHand struct {
	t  *testing.T
	c  gridTestCut
	b  *gridTestBlocks
	id uint64
}

// leaf is an entry for n bytes of data.
func (h *gridTestHand) leaf(n int) Entry {
	h.id++
	return gridTestLeaf(h.b, h.c.leaf, gridTestBytes(h.id, n))
}

// hole is an entry for a hole of n slots.
func (h *gridTestHand) hole(n uint64) Entry {
	return Entry{Span: n * h.c.slot}
}

// slots is a node of level 0. Each number above 0 is a run of that many full slots
// with data, and one below 0 is a hole.
func (h *gridTestHand) slots(runs ...int) Entry {
	h.t.Helper()
	var entries []Entry
	for _, n := range runs {
		if n < 0 {
			entries = append(entries, h.hole(uint64(-n)))
			continue
		}
		for range n {
			entries = append(entries, h.leaf(int(h.c.slot)))
		}
	}
	return h.node(0, entries...)
}

func (h *gridTestHand) node(level int, entries ...Entry) Entry {
	h.t.Helper()
	return gridTestNode(h.t, h.c.grid, h.b, level, entries...)
}

// gridTestWriteAndGrow are the two Edits of test 39 for an old tree of size bytes: a
// write to slot 0, and growth by one slot.
func gridTestWriteAndGrow(c gridTestCut, size uint64) map[string]Edit {
	return map[string]Edit{
		"a write":  {size, size, gridTestNew(c, size, 0)},
		"a growth": {size, size + c.slot, nil},
	}
}

// gridTestOffTheGrid checks an old tree of c whose top node, of level, is sound and not
// on the grid. A write and a growth give ErrLayout after the fetch of the top node, and
// RuleRootUsed if the used of the root is false too.
func gridTestOffTheGrid(t *testing.T, name string, c gridTestCut, level int, make func(h *gridTestHand) Entry) {
	t.Helper()
	h := &gridTestHand{t: t, c: c, b: gridTestNewBlocks(t)}
	root := gridTestRoot(level, make(h))
	ref := block.Ref{Kind: seal.KindIndirect, Name: root.Name}
	if _, err := c.layout.DecodeNode(h.b.blocks[ref], Expect{Level: level, Span: root.Size, Last: true, Top: true}); err != nil {
		t.Fatalf("%s: DecodeNode of the top node = %v, want nil, so that only the grid refuses it (ADR 0064 §8)", name, err)
	}
	trees := gridTestTrees(t, c, h.b)
	for change, e := range gridTestWriteAndGrow(c, root.Size) {
		what := name + ", " + change
		gridTestStops(t, what, h.b, trees, root, e, ErrLayout, []block.Ref{ref})

		// A used of 0 would be refused before the fetch.
		less := root
		less.Used -= min(c.slot, root.Used-1)
		gridTestStopsMalformed(t, what+", and a false used of the root", h.b, trees, less, e, block.Ref{}, RuleRootUsed, []block.Ref{ref})
	}
}

// TestSpliceOffTheGrid covers ADR 0064 §8 and §13, test 39: an old tree that is
// sound, and not on the grid. The fault is in the top node. Each tree breaks no other
// rule of §8 than the one that its name says.
func TestSpliceOffTheGrid(t *testing.T) {
	for _, tc := range []struct {
		name  string
		slot  uint32
		level int
		top   func(h *gridTestHand) Entry
	}{
		{"a top node with one entry", 4096, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.slots(1, -2, 1))
		}},
		{"a leaf that is no slot", 8192, 0, func(h *gridTestHand) Entry {
			return h.node(0, h.leaf(4096), h.leaf(8192), h.leaf(4096))
		}},
		{"a hole that is not whole slots", 8192, 0, func(h *gridTestHand) Entry {
			return h.node(0, h.leaf(8192), Entry{Span: 4096}, h.leaf(4096))
		}},
		{"an entry of 2 slots", 4096, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.slots(2), h.hole(4), h.slots(1, -5))
		}},
		{"an entry of 6 slots at slot 3", 4096, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.hole(3), h.slots(1, -4, 1), h.slots(3))
		}},
		{"a last entry of 9 slots at slot 3", 4096, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.slots(3), h.slots(-8, 1))
		}},
		{"two siblings that fit in one node", 4096, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.slots(1, -2), h.slots(-2, 1), h.slots(-5, 1))
		}},
		{"a node and a hole that fit in one node", 4096, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.slots(1, -2), h.hole(3), h.slots(-5, 1))
		}},

		// Entries that are no range. The 3 entries of a node do not fit with a sibling.
		{"three entries of 4 slots", 4096, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.slots(1, -2, 1), h.slots(1, -2, 1), h.slots(1, -2, 1))
		}},
		{"an entry of 4 slots at slot 0, and only its length is wrong", 4096, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.slots(1, -2, 1), h.hole(2), h.slots(-5, 1))
		}},
		{"an entry of 9 slots at slot 0", 4096, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.slots(1, -7, 1), h.hole(3), h.slots(-5, 1))
		}},
		{"a last entry at slot 7", 4096, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.slots(3), h.hole(4), h.slots(-4, 1))
		}},
		{"a last entry that begins inside slot 6", 8192, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.slots(3), Entry{Span: 3*8192 + 4096}, h.node(0, Entry{Span: 4*8192 + 4096}, h.leaf(8192)))
		}},

		// Siblings that fit in one node, which has at most 3 entries.
		{"a node and a hole that ends with the file", 4096, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.slots(1, -2), h.hole(2))
		}},
		{"a hole and a node", 4096, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.hole(3), h.slots(1, -2), h.slots(1, -4, 1))
		}},
		{"a node of 3 entries and a hole that meets its hole", 4096, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.slots(-1, 1, -1), h.hole(3), h.slots(1, -4, 1))
		}},
		{"a hole and a node of 3 entries whose hole it meets", 4096, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.hole(3), h.slots(-1, 1, -1), h.slots(1, -4, 1))
		}},
		{"two siblings of 6 slots", 4096, 1, func(h *gridTestHand) Entry {
			return h.node(1, h.slots(1, -5), h.slots(-5, 1), h.slots(-11, 1))
		}},
	} {
		gridTestOffTheGrid(t, tc.name, gridTestDataCut(t, tc.slot, gridTestSmall[0]), tc.level, tc.top)
	}

	// The limit for nodes of level 0 is leafMax, which is 4 here, and not upperMax, 3.
	fours := gridTestDataCut(t, 4096, gridTestSmall[1])
	gridTestOffTheGrid(t, "two siblings with 4 entries on the grid of fours", fours, 1, func(h *gridTestHand) Entry {
		return h.node(1, h.slots(1, -3), h.slots(1, -3), h.slots(1, -6, 1))
	})
}

// TestSpliceOffTheGridInTheMiddle covers ADR 0064 §8 and §13, test 39: a node of level 1
// that is not on the grid, under a sound top node of level 2. The file has 24 slots, and
// both nodes of level 1 have the fault. Only the one on the way is fetched, and nothing
// below it.
func TestSpliceOffTheGridInTheMiddle(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	for _, tc := range []struct {
		name string
		node func(h *gridTestHand) Entry
	}{
		{"two siblings that fit in one node", func(h *gridTestHand) Entry {
			return h.node(1, h.slots(1, -2), h.slots(-2, 1), h.slots(-5, 1))
		}},
		{"an entry of 6 slots after a hole of 3", func(h *gridTestHand) Entry {
			return h.node(1, h.hole(3), h.slots(1, -4, 1), h.slots(3))
		}},
	} {
		h := &gridTestHand{t: t, c: c, b: gridTestNewBlocks(t)}
		first, last := tc.node(h), tc.node(h)
		root := gridTestRoot(2, h.node(2, first, last))
		trees := gridTestTrees(t, c, h.b)
		write := func(i uint64) Edit { return Edit{24 * slot, 24 * slot, gridTestNew(c, 24*slot, i)} }
		for _, change := range []struct {
			name string
			e    Edit
			node Entry
		}{
			{"a write to slot 0", write(0), first},
			{"a write to slot 11", write(11), first},
			{"a write to slot 12", write(12), last},
			{"a write to slot 23", write(23), last},
			{"growth", Edit{24 * slot, 25 * slot, nil}, last},
		} {
			gridTestStops(t, tc.name+" at level 1, "+change.name, h.b, trees, root, change.e, ErrLayout,
				[]block.Ref{{Kind: seal.KindIndirect, Name: root.Name}, gridTestNodeRef(change.node)})
		}
	}
}

// TestSpliceOffTheGridBelow covers ADR 0064 §8 and §13, test 39: a node of level 0
// that is not on the grid, under a sound top node.
func TestSpliceOffTheGridBelow(t *testing.T) {
	c := gridTestDataCut(t, 8192, gridTestSmall[0])
	h := &gridTestHand{t: t, c: c, b: gridTestNewBlocks(t)}
	bad := func() Entry { return h.node(0, h.leaf(8192), h.leaf(4096), Entry{Span: 12288}) }
	first, last := bad(), bad()
	root := gridTestRoot(1, h.node(1, first, last))
	trees := gridTestTrees(t, c, h.b)
	top := block.Ref{Kind: seal.KindIndirect, Name: root.Name}
	for change, e := range gridTestWriteAndGrow(c, root.Size) {
		child := first
		if change == "a growth" {
			child = last
		}
		gridTestStops(t, "a fault of level 0, "+change, h.b, trees, root, e, ErrLayout, []block.Ref{top, gridTestNodeRef(child)})
	}
}

// TestSpliceDepth covers ADR 0064 §8 and §13, test 39: a depth that the size is too
// small for is ErrLayout before any fetch. With one slot more, the top node is
// fetched, which is missing here.
func TestSpliceDepth(t *testing.T) {
	small := gridTestDataCut(t, 4096, gridTestSmall[0])
	real := gridTestDataCut(t, 4096, gridTestReal)

	// Here upperMax × base is 2, so for depth 3 the limit of depth 2, leafMax, is the
	// stricter one.
	narrow := gridTestDataCut(t, 4096, grid{base: 1, leafMax: 8, upperMax: 2, depthMax: 16})
	for _, tc := range []struct {
		cut   gridTestCut
		depth uint32
		slots uint64
		ok    bool
	}{
		{small, 1, 1, false},
		{small, 1, 2, true},
		{small, 2, 3, false},
		{small, 2, 4, true},
		{small, 3, 9, false},
		{small, 3, 10, true},
		{small, 4, 9, false},
		{small, 4, 10, true},
		{narrow, 3, 5, false},
		{narrow, 3, 8, false},
		{narrow, 3, 9, true},
		{real, 1, 1, false},
		{real, 1, 2, true},
		{real, 2, 1638, false},
		{real, 2, 1639, true},
		{real, 3, 2145780, false},
		{real, 3, 2145781, true},
	} {
		b := gridTestNewBlocks(t)
		trees := gridTestTrees(t, tc.cut, b)
		size := tc.slots * tc.cut.slot
		root := Root{Size: size, Used: size, Depth: tc.depth, Name: seal.Name{1}}
		for change, e := range gridTestWriteAndGrow(tc.cut, size) {
			what := fmt.Sprintf("a depth of %d for %d slots with %+v, %s", tc.depth, tc.slots, tc.cut.grid, change)
			if tc.ok {
				top := block.Ref{Kind: seal.KindIndirect, Name: root.Name}
				gridTestStopsMissing(t, what, b, trees, root, e, top, []block.Ref{top})
			} else {
				gridTestStops(t, what, b, trees, root, e, ErrLayout, nil)
			}
		}
	}
}

// TestSpliceMissingLevel covers ADR 0064 §8 and §13, test 39: the new tree needs a
// level that the grid does not have. The first one needs it by false entries, and
// the second one is honest.
func TestSpliceMissingLevel(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, grid{base: 3, leafMax: 3, upperMax: 3, depthMax: 3})
	b := gridTestNewBlocks(t)
	trees := gridTestTrees(t, c, b)
	three := Shape{Used: 3 * slot, Entries: 3}
	top := gridTestNode(t, c.grid, b, 2, Entry{Name: seal.Name{1}, Span: 3 * slot, Child: three}, Entry{Span: 9 * slot},
		Entry{Name: seal.Name{2}, Span: 3 * slot, Child: three})
	root := gridTestRoot(2, top)
	gridTestStops(t, "a write to slot 6 of 15", b, trees, root, Edit{15 * slot, 15 * slot, gridTestNew(c, 15*slot, 6)}, ErrLayout,
		[]block.Ref{gridTestNodeRef(top)})
	gridTestStops(t, "22 full slots, Keep 0", b, trees, root, Edit{0, 22 * slot, gridTestNew(c, 22*slot, gridTestFrom(0, 22)...)},
		ErrLayout, nil)
}
