package tree

// Tests of P4 of ADR 0064, Walk: of §13 the tests 19 to 24, the rules for ctx of
// §11, and the table of P4 in The test surface. Almost every walk here runs in
// gridTestWalk, which checks when and where Walk calls visit and Fetch.

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/seal"
)

// gridTestGap is the time between two calls of visit, before the first, or after
// the last.
type gridTestGap struct {
	// item is the number of items that were given before it.
	item int

	// The fetches in it are those of the log from first to end - 1. want are the
	// Refs that they must have.
	first int
	end   int
	want  []block.Ref
}

// gridTestSettle waits until there are at most before goroutines again.
func gridTestSettle(t *testing.T, what string, before int) {
	t.Helper()
	deadline := time.Now().Add(gridTestPatience)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			t.Errorf("%v after %s there are %d goroutines, want the %d from before: none outlives the call (ADR 0064 §10)",
				gridTestPatience, what, runtime.NumGoroutine(), before)
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// gridTestWalk calls Walk in a new goroutine, and returns the items that visit
// was given. It checks what the table of P4 says of every walk: visit and Fetch
// run in the caller's goroutine, one at a time, and no goroutine is started; Name
// is never called; and a node is fetched once, after visit returned true and nil
// for it with Err nil, and before the next call of visit. Nothing else is fetched.
func gridTestWalk(t *testing.T, ctx context.Context, b *gridTestBlocks, trees *Trees, r Root, from uint64,
	visit func(Item) (bool, error)) ([]Item, gridTestOutcome) {
	t.Helper()
	b.clear()
	b.setWalk(true, 0)
	defer b.setWalk(false, 0)
	before := runtime.NumGoroutine()

	var items []Item
	var gaps []gridTestGap
	inProgress := 0
	done := make(chan gridTestOutcome, 1)
	go func() {
		o := gridTestOutcome{end: gridTestExited}
		var gap gridTestGap
		defer func() {
			inProgress = b.inProgress()
			if o.end != gridTestReturned {
				if v := recover(); v != nil {
					o.end, o.value = gridTestPanicked, v
				}
			}
			gap.end = b.count()
			gaps = append(gaps, gap)
			done <- o
		}()
		caller := gridTestGoroutine()
		b.setCaller(caller)

		// Only the first strange call is reported, since a walk can have many.
		var once sync.Once
		watched := func(it Item) (descend bool, err error) {
			gap.end = b.count()
			gaps = append(gaps, gap)
			items = append(items, it)
			g, active, running := gridTestGoroutine(), b.inProgress(), runtime.NumGoroutine()
			if g != caller || active != 0 || running > before+1 {
				once.Do(func() {
					t.Errorf("visit of item %d runs in goroutine %d with %d fetches in progress and %d goroutines, want the caller's, %d, "+
						"with 0 and at most %d (ADR 0064, The test surface, P4)", len(items)-1, g, active, running, caller, before+1)
				})
			}

			// Deferred, so that nothing may be fetched after a panic or a Goexit.
			var want []block.Ref
			defer func() {
				b.setWalk(true, it.Level)
				gap = gridTestGap{item: len(items), first: b.count(), want: want}
			}()
			descend, err = visit(it)
			if descend && err == nil && it.Node && it.Err == nil {
				want = []block.Ref{it.Ref}
			}
			return descend, err
		}
		o.err = trees.Walk(ctx, r, from, watched)
		o.end = gridTestReturned
	}()

	var o gridTestOutcome
	select {
	case o = <-done:
	case <-time.After(2 * gridTestPatience):
		t.Fatalf("Walk has not ended after %v (ADR 0064 §11)", 2*gridTestPatience)
	}
	if inProgress != 0 {
		t.Errorf("when Walk ended, %d fetches were in progress, want 0 (ADR 0064 §11)", inProgress)
	}
	gridTestSettle(t, "Walk", before)
	if n := b.named(); n != 0 {
		t.Errorf("Walk called Name %d times, want never (ADR 0064, The test surface, P4)", n)
	}

	log := b.fetches()
	caller := b.callerIs()
	between, right := 0, true
	for _, gap := range gaps {
		var got []block.Ref
		for _, f := range log[gap.first:gap.end] {
			between++
			got = append(got, f.ref)
			if f.leaf() || f.goroutine != caller {
				t.Errorf("Walk fetches %v in goroutine %d, want only nodes, in the caller's, %d (ADR 0064, The test surface, P4)", f.ref,
					f.goroutine, caller)
			}
		}
		if !slices.Equal(got, gap.want) {
			t.Errorf("after %d items and before the next, Walk fetches %v, want %v (ADR 0064, The test surface, P4)", gap.item, got,
				gap.want)
			right = false
			break
		}
	}
	if !b.nests && right && between != len(log) {
		t.Errorf("%d fetches were made while visit ran, want none (ADR 0064, The test surface, P4)", len(log)-between)
	}
	return items, o
}

// gridTestDescend is a visitor that descends into every node.
func gridTestDescend(Item) (bool, error) {
	return true, nil
}

// gridTestAt is a visitor that descends into every node, and does act for the
// item number at, from 0.
func gridTestAt(at int, act func() (bool, error)) func(Item) (bool, error) {
	n := 0
	return func(Item) (bool, error) {
		n++
		if n == at+1 {
			return act()
		}
		return true, nil
	}
}

// gridTestFault is what the item number at must have as its Err: err itself, or a
// *MalformedError with ref and rule if err is nil.
type gridTestFault struct {
	at   int
	err  error
	ref  block.Ref
	rule Rule
}

// gridTestGave compares items by ==. In want no item has an Err: faults has them.
func gridTestGave(t *testing.T, what string, got, want []Item, faults ...gridTestFault) {
	t.Helper()
	for i := range min(len(got), len(want)) {
		plain := got[i]
		plain.Err = nil
		if plain != want[i] {
			t.Errorf("%s: without its Err, item %d is\n%+v, want\n%+v (ADR 0064 §11)", what, i, plain, want[i])
			return
		}
		k := slices.IndexFunc(faults, func(f gridTestFault) bool { return f.at == i })
		switch {
		case k < 0:
			if got[i].Err != nil {
				t.Errorf("%s: item %d has the Err %v, want nil (ADR 0064 §11)", what, i, got[i].Err)
				return
			}
		case faults[k].err != nil:
			if got[i].Err != faults[k].err {
				t.Errorf("%s: item %d has the Err %v, want %v itself (ADR 0064 §12)", what, i, got[i].Err, faults[k].err)
			}
		default:
			gridTestWantMalformed(t, fmt.Sprintf("%s: item %d", what, i), got[i].Err, faults[k].ref, faults[k].rule)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%s: Walk gives %d items, want %d (ADR 0064 §11)", what, len(got), len(want))
	}
}

// gridTestWalked is what a walk must do.
type gridTestWalked struct {
	items   []Item
	faults  []gridTestFault
	fetches []block.Ref

	// outcome is that Walk returns nil, if it is left out.
	outcome gridTestOutcome
}

// walk walks s with gridTestWalk, and compares everything with want.
func (s *gridTestStand) walk(t *testing.T, what string, ctx context.Context, from uint64, visit func(Item) (bool, error),
	want gridTestWalked) {
	t.Helper()
	items, o := gridTestWalk(t, ctx, s.blocks, s.trees, s.root, from, visit)
	if want.outcome.end == "" {
		want.outcome.end = gridTestReturned
	}
	if o != want.outcome {
		t.Errorf("%s: Walk %s with the error %v and the value %v, want: %s, %v, %v (ADR 0064 §11, §12)", what, o.end, o.err, o.value,
			want.outcome.end, want.outcome.err, want.outcome.value)
	}
	gridTestGave(t, what, items, want.items, want.faults...)
	gridTestFetched(t, what, s.blocks, want.fetches, nil)
}

// gridTestItems are the items of a built tree that end after from, by ADR 0064
// §11. They follow from the entries of the nodes that the builder made.
func gridTestItems(s *gridTestStand, from uint64) []Item {
	// Each named entry above level 0 is the next node of the level below.
	nodes := s.tree.nodes
	children := make([][]int, len(nodes))
	next := 1
	for i, m := range nodes {
		children[i] = make([]int, len(m.entries))
		for j, e := range m.entries {
			if m.level > 0 && e.Name != (seal.Name{}) {
				children[i][j] = next
				next++
			}
		}
	}

	var items []Item
	give := func(it Item) {
		if it.Off+it.Span > from {
			items = append(items, it)
		}
	}
	var node func(i int, child Shape)
	node = func(i int, child Shape) {
		m := nodes[i]
		give(Item{Off: m.off, Span: m.span, Node: true, Level: m.level, Ref: m.ref, Child: child})
		off := m.off
		for j, e := range m.entries {
			switch {
			case e.Name == seal.Name{}:
				give(Item{Off: off, Span: e.Span})
			case m.level == 0:
				give(Item{Off: off, Span: e.Span, Ref: block.Ref{Kind: s.cut.leaf, Name: e.Name}})
			default:
				node(children[i][j], e.Child)
			}
			off += e.Span
		}
	}
	node(0, Shape{Used: s.root.Used})
	return items
}

// gridTestNodeRef is the Ref of the node that e names.
func gridTestNodeRef(e Entry) block.Ref {
	return block.Ref{Kind: seal.KindIndirect, Name: e.Name}
}

// gridTestNodeItem is the item at off of the node of level that e names.
func gridTestNodeItem(off uint64, level int, e Entry) Item {
	return Item{Off: off, Span: e.Span, Node: true, Level: level, Ref: gridTestNodeRef(e), Child: e.Child}
}

// gridTestTopItem is the item of the top node of a tree with root r.
func gridTestTopItem(r Root) Item {
	ref := block.Ref{Kind: seal.KindIndirect, Name: r.Name}
	return Item{Span: r.Size, Node: true, Level: int(r.Depth) - 1, Ref: ref, Child: Shape{Used: r.Used}}
}

// nodeItem is the item of a node of the built tree. All but the Ref is given by
// the test.
func (s *gridTestStand) nodeItem(place int, off, span uint64, level int, child Shape) Item {
	return Item{Off: off, Span: span, Node: true, Level: level, Ref: s.node(place)[0], Child: child}
}

// leafItem is the item of the leaf of a full slot.
func (s *gridTestStand) leafItem(slot uint64) Item {
	return Item{Off: slot * s.cut.slot, Span: s.cut.slot, Ref: s.leaf(slot)[0]}
}

// gridTestD12 is a file of 12 full slots on the grid of threes, and its items,
// written by hand. Its nodes are the top T, A and B of level 1, and a0 to a3.
func gridTestD12(t *testing.T) (*gridTestStand, []Item) {
	t.Helper()
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	s := gridTestSet(t, c, gridTestSlots(c, 12*slot, gridTestFrom(0, 12)...))
	if len(s.tree.nodes) != 7 {
		t.Fatalf("the tree has %d nodes, want 7 (ADR 0064 §2)", len(s.tree.nodes))
	}
	middle := Shape{Used: 6 * slot, Entries: 2}
	low := Shape{Used: 3 * slot, Entries: 3}
	return s, []Item{
		s.nodeItem(0, 0, 12*slot, 2, Shape{Used: 12 * slot}),
		s.nodeItem(1, 0, 6*slot, 1, middle),
		s.nodeItem(3, 0, 3*slot, 0, low), s.leafItem(0), s.leafItem(1), s.leafItem(2),
		s.nodeItem(4, 3*slot, 3*slot, 0, low), s.leafItem(3), s.leafItem(4), s.leafItem(5),
		s.nodeItem(2, 6*slot, 6*slot, 1, middle),
		s.nodeItem(5, 6*slot, 3*slot, 0, low), s.leafItem(6), s.leafItem(7), s.leafItem(8),
		s.nodeItem(6, 9*slot, 3*slot, 0, low), s.leafItem(9), s.leafItem(10), s.leafItem(11),
	}
}

// gridTestAll are the places of the nodes of gridTestD12 in the order of a walk.
var gridTestAll = []int{0, 1, 3, 4, 2, 5, 6}

// gridTestE12 is a file of 12 slots on the grid of threes, with data in 0, 1, 2
// and 11, and its items, written by hand.
func gridTestE12(t *testing.T) (*gridTestStand, []Item) {
	t.Helper()
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	s := gridTestSet(t, c, gridTestSlots(c, 12*slot, 0, 1, 2, 11))
	if len(s.tree.nodes) != 3 {
		t.Fatalf("the tree has %d nodes, want 3 (ADR 0064 §2)", len(s.tree.nodes))
	}
	return s, []Item{
		s.nodeItem(0, 0, 12*slot, 1, Shape{Used: 4 * slot}),
		s.nodeItem(1, 0, 3*slot, 0, Shape{Used: 3 * slot, Entries: 3}),
		s.leafItem(0), s.leafItem(1), s.leafItem(2),
		{Off: 3 * slot, Span: 3 * slot},
		s.nodeItem(2, 6*slot, 6*slot, 0, Shape{Used: slot, Entries: 2, HoleFirst: true}),
		{Off: 6 * slot, Span: 5 * slot},
		s.leafItem(11),
	}
}

// gridTestOne8 is a file of 8 slots with data in slot 0: one node, and no level
// above it.
func gridTestOne8(t *testing.T) *gridTestStand {
	t.Helper()
	c := gridTestDataCut(t, 4096, gridTestSmall[0])
	return gridTestSet(t, c, gridTestSlots(c, 8*4096, 0))
}

// gridTestInode03 is an inode file of 4 blocks and 100 bytes, with data in blocks
// 0 and 3.
func gridTestInode03(t *testing.T) *gridTestStand {
	t.Helper()
	c := gridTestInodeCut(gridTestSmall[0])
	return gridTestSet(t, c, gridTestSlots(c, 4*65536+100, 0, 3))
}

// gridTestSix are the files of TestReadEveryEdge, of 12 slots and 100 bytes, on
// each small grid.
func gridTestSix(t *testing.T) map[string]*gridTestStand {
	t.Helper()
	stands := make(map[string]*gridTestStand)
	for _, g := range gridTestSmall {
		c := gridTestDataCut(t, 4096, g)
		for name, data := range map[string][]uint64{
			"all":                 gridTestFrom(0, 13),
			"0, 1, 2 and 11":      {0, 1, 2, 11},
			"every second":        {0, 2, 4, 6, 8, 10, 12},
			"only 7":              {7},
			"all but the first 4": gridTestFrom(4, 13),
			"all but the last 4":  gridTestFrom(0, 9),
		} {
			stands[fmt.Sprintf("%+v %s", g, name)] = gridTestSet(t, c, gridTestSlots(c, 12*4096+100, data...))
		}
	}
	return stands
}

// gridTestMagic changes the first byte of a node, so that RuleMagic refuses it.
func gridTestMagic(p []byte) []byte {
	p[0] ^= 1
	return p
}

// TestWalkByHand covers ADR 0064 §11 and §13, test 19: the items of two trees
// that were written by hand.
func TestWalkByHand(t *testing.T) {
	s, items := gridTestD12(t)
	s.walk(t, "12 slots of data", context.Background(), 0, gridTestDescend,
		gridTestWalked{items: items, fetches: s.node(gridTestAll...)})
	s, items = gridTestE12(t)
	s.walk(t, "slots 0, 1, 2 and 11", context.Background(), 0, gridTestDescend,
		gridTestWalked{items: items, fetches: s.node(0, 1, 2)})
}

// TestWalkCovers covers ADR 0064 §13, test 19: the leaves and holes cover the
// file without gap or overlap.
func TestWalkCovers(t *testing.T) {
	for name, s := range gridTestSix(t) {
		items, o := gridTestWalk(t, context.Background(), s.blocks, s.trees, s.root, 0, gridTestDescend)
		gridTestWant(t, o, gridTestOutcome{end: gridTestReturned})
		gridTestGave(t, name, items, gridTestItems(s, 0))
		var end uint64
		for i, it := range items {
			if it.Node {
				continue
			}
			if it.Off != end || it.Span == 0 {
				t.Errorf("%s: item %d has %d bytes at %d, want some at %d, where the last one ended (ADR 0064 §13, test 19)", name, i,
					it.Span, it.Off, end)
				break
			}
			end += it.Span
		}
		if end != s.root.Size {
			t.Errorf("%s: the leaves and holes end at %d, want %d (ADR 0064 §13, test 19)", name, end, s.root.Size)
		}
	}
}

// TestWalkOneNode covers ADR 0064, The test surface, P4: the item of a top node
// of level 0.
func TestWalkOneNode(t *testing.T) {
	const slot = 4096
	s := gridTestOne8(t)
	s.walk(t, "one slot of 8", context.Background(), 0, gridTestDescend, gridTestWalked{
		items: []Item{
			s.nodeItem(0, 0, 8*slot, 0, Shape{Used: slot}),
			s.leafItem(0),
			{Off: slot, Span: 7 * slot},
		},
		fetches: s.node(0),
	})
}

// TestWalkInodeFile covers ADR 0064 §13, test 19, and the kind of a leaf with
// InodeFileLayout.
func TestWalkInodeFile(t *testing.T) {
	const slot = 65536
	s := gridTestInode03(t)
	low := Shape{Used: slot, Entries: 2, HoleLast: true}
	for _, i := range []uint64{0, 3} {
		if kind := s.leafItem(i).Ref.Kind; kind != seal.KindInodeFile {
			t.Fatalf("the test expects the kind %v for a leaf, want KindInodeFile (ADR 0064 §13, test 19)", kind)
		}
	}
	s.walk(t, "the inode file", context.Background(), 0, gridTestDescend, gridTestWalked{
		items: []Item{
			s.nodeItem(0, 0, 4*slot+100, 1, Shape{Used: 2 * slot}),
			s.nodeItem(1, 0, 3*slot, 0, low),
			s.leafItem(0),
			{Off: slot, Span: 2 * slot},
			s.nodeItem(2, 3*slot, slot+100, 0, low),
			s.leafItem(3),
			{Off: 4 * slot, Span: 100},
		},
		fetches: s.node(0, 1, 2),
	})
}

// TestWalkOffTheGrid covers ADR 0064 §11: a hole is given with its span, and two
// holes from two nodes stay two items.
func TestWalkOffTheGrid(t *testing.T) {
	c := gridTestDataCut(t, 8192, gridTestReal)
	b := gridTestNewBlocks(t)
	first := gridTestLeaf(b, c.leaf, gridTestBytes(0, 5000))
	last := gridTestLeaf(b, c.leaf, gridTestBytes(1, 1))
	n0 := gridTestNode(t, c.grid, b, 0, first, Entry{Span: 4096})
	n1 := gridTestNode(t, c.grid, b, 0, Entry{Span: 10000}, last)
	top := gridTestNode(t, c.grid, b, 1, n0, n1)
	root := gridTestRoot(1, top)
	if root.Size != 19097 || root.Used != 5001 {
		t.Fatalf("the root has %d bytes and a used of %d, want 19097 and 5001 (ADR 0064 §13, test 19)", root.Size, root.Used)
	}
	s := gridTestByHand(t, c, b, gridTestSlots(c, root.Size), root)
	s.walk(t, "off the grid", context.Background(), 0, gridTestDescend, gridTestWalked{
		items: []Item{
			{Span: 19097, Node: true, Level: 1, Ref: gridTestNodeRef(top), Child: Shape{Used: 5001}},
			{Span: 9096, Node: true, Ref: gridTestNodeRef(n0), Child: Shape{Used: 5000, Entries: 2, HoleLast: true}},
			{Span: 5000, Ref: block.Ref{Kind: seal.KindData, Name: first.Name}},
			{Off: 5000, Span: 4096},
			{Off: 9096, Span: 10001, Node: true, Ref: gridTestNodeRef(n1), Child: Shape{Used: 1, Entries: 2, HoleFirst: true}},
			{Off: 9096, Span: 10000},
			{Off: 19096, Span: 1, Ref: block.Ref{Kind: seal.KindData, Name: last.Name}},
		},
		fetches: []block.Ref{gridTestNodeRef(top), gridTestNodeRef(n0), gridTestNodeRef(n1)},
	})
}

// TestWalkShortLeafInsideTheFile covers ADR 0064 §8 and §11: only the last entry
// of the file can span less than 4,096 bytes. The tree is that of
// TestReadShortLeafInsideTheFile. The walk goes on after the node that is
// refused.
func TestWalkShortLeafInsideTheFile(t *testing.T) {
	c := gridTestDataCut(t, 4096, gridTestReal)
	b := gridTestNewBlocks(t)
	x := gridTestNode(t, c.grid, b, 0, gridTestLeaf(b, c.leaf, gridTestBytes(0, 4096)),
		gridTestLeaf(b, c.leaf, gridTestBytes(1, 100)))
	m1 := gridTestNode(t, c.grid, b, 1, x)
	leaf := gridTestLeaf(b, c.leaf, gridTestBytes(2, 4096))
	y := gridTestNode(t, c.grid, b, 0, leaf)
	m2 := gridTestNode(t, c.grid, b, 1, y)
	top := gridTestNode(t, c.grid, b, 2, m1, m2)
	root := gridTestRoot(2, top)
	s := gridTestByHand(t, c, b, gridTestSlots(c, root.Size), root)
	s.walk(t, "a short leaf inside the file", context.Background(), 0, gridTestDescend, gridTestWalked{
		items: []Item{
			gridTestTopItem(root),
			gridTestNodeItem(0, 1, m1),
			gridTestNodeItem(0, 0, x),
			gridTestNodeItem(0, 0, x),
			gridTestNodeItem(4196, 1, m2),
			gridTestNodeItem(4196, 0, y),
			{Off: 4196, Span: 4096, Ref: block.Ref{Kind: seal.KindData, Name: leaf.Name}},
		},
		faults: []gridTestFault{{at: 3, ref: gridTestNodeRef(x), rule: RuleSpan}},
		fetches: []block.Ref{gridTestNodeRef(top), gridTestNodeRef(m1), gridTestNodeRef(x), gridTestNodeRef(m2),
			gridTestNodeRef(y)},
	})
}

// TestWalkLetsGo covers ADR 0064 §11 and §13, test 19: at the start of each
// Fetch, Walk holds only the nodes above the one that it fetches, and no refused
// one. The fake reports a block that is held.
func TestWalkLetsGo(t *testing.T) {
	const a, a0 = 1, 3
	s, items := gridTestD12(t)
	s.blocks.judges = true
	s.walk(t, "a sound tree", context.Background(), 0, gridTestDescend,
		gridTestWalked{items: items, fetches: s.node(gridTestAll...)})

	s, items = gridTestD12(t)
	s.blocks.judges = true
	s.blocks.change(s.node(a0)[0], gridTestMagic)
	s.walk(t, "a0 is damaged", context.Background(), 0, gridTestDescend, gridTestWalked{
		items:   slices.Concat(items[:3], items[2:3], items[6:]),
		faults:  []gridTestFault{{at: 3, ref: s.node(a0)[0], rule: RuleMagic}},
		fetches: s.node(gridTestAll...),
	})

	s, items = gridTestD12(t)
	s.blocks.judges = true
	s.blocks.change(s.node(a)[0], gridTestMagic)
	s.walk(t, "A is damaged", context.Background(), 0, gridTestDescend, gridTestWalked{
		items:   slices.Concat(items[:2], items[1:2], items[10:]),
		faults:  []gridTestFault{{at: 2, ref: s.node(a)[0], rule: RuleMagic}},
		fetches: s.node(0, 1, 2, 5, 6),
	})
}

// TestWalkEachPlace covers ADR 0064, The test surface, P4: a node is fetched once
// for each of its places, also if two places have one name.
func TestWalkEachPlace(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	b := gridTestNewBlocks(t)
	first := gridTestLeaf(b, c.leaf, gridTestBytes(0, slot))
	second := gridTestLeaf(b, c.leaf, gridTestBytes(1, slot))
	x := gridTestNode(t, c.grid, b, 0, first, second)
	top := gridTestNode(t, c.grid, b, 1, x, x)
	root := gridTestRoot(1, top)
	s := gridTestByHand(t, c, b, gridTestSlots(c, root.Size), root)
	one := block.Ref{Kind: seal.KindData, Name: first.Name}
	two := block.Ref{Kind: seal.KindData, Name: second.Name}
	s.walk(t, "one name at two places", context.Background(), 0, gridTestDescend, gridTestWalked{
		items: []Item{
			gridTestTopItem(root),
			gridTestNodeItem(0, 0, x), {Off: 0, Span: slot, Ref: one}, {Off: slot, Span: slot, Ref: two},
			gridTestNodeItem(2*slot, 0, x), {Off: 2 * slot, Span: slot, Ref: one}, {Off: 3 * slot, Span: slot, Ref: two},
		},
		fetches: []block.Ref{gridTestNodeRef(top), gridTestNodeRef(x), gridTestNodeRef(x)},
	})
}

// gridTestNodeKey and gridTestLeafKey are the keys of ADR 0064 §11, without the
// layout, for one file.
type gridTestNodeKey struct {
	ref   block.Ref
	level int
	span  uint64
	child Shape
	last  bool
}

type gridTestLeafKey struct {
	ref  block.Ref
	span uint64
}

// gridTestSeen is a visitor that descends into a node once for each key.
type gridTestSeen struct {
	size   uint64
	nodes  map[gridTestNodeKey]bool
	leaves map[gridTestLeafKey]bool
}

func gridTestNewSeen(size uint64) *gridTestSeen {
	return &gridTestSeen{size: size, nodes: make(map[gridTestNodeKey]bool), leaves: make(map[gridTestLeafKey]bool)}
}

func (v *gridTestSeen) visit(it Item) (bool, error) {
	if !it.Node {
		if it.Ref != (block.Ref{}) {
			v.leaves[gridTestLeafKey{ref: it.Ref, span: it.Span}] = true
		}
		return false, nil
	}
	key := gridTestNodeKey{ref: it.Ref, level: it.Level, span: it.Span, child: it.Child, last: it.Off+it.Span == v.size}
	if v.nodes[key] {
		return false, nil
	}
	v.nodes[key] = true
	return true, nil
}

// TestWalkSkipsWhatWasSeen covers ADR 0064 §11 and §13, test 20: a hostile tree
// that names one child 1,310 times at two levels costs 5 fetches.
func TestWalkSkipsWhatWasSeen(t *testing.T) {
	const many = 1310
	c := gridTestDataCut(t, 4096, gridTestReal)
	b := gridTestNewBlocks(t)
	leaf := gridTestLeaf(b, c.leaf, gridTestBytes(0, 4096))
	m := gridTestNode(t, c.grid, b, 0, leaf)
	n := gridTestNode(t, c.grid, b, 1, slices.Repeat([]Entry{m}, many)...)
	top := gridTestNode(t, c.grid, b, 2, slices.Repeat([]Entry{n}, many)...)
	root := gridTestRoot(2, top)
	if root.Size != 7029145600 || root.Used != 7029145600 {
		t.Fatalf("the root has %d bytes and a used of %d, want 7,029,145,600 twice (ADR 0064 §13, test 20)", root.Size, root.Used)
	}

	want := []Item{gridTestTopItem(root)}
	for i := range uint64(many) {
		off := i * n.Span
		want = append(want, gridTestNodeItem(off, 1, n))
		if i != 0 && i != many-1 {
			continue
		}
		for j := range uint64(many) {
			want = append(want, gridTestNodeItem(off+j*4096, 0, m))
			if i == j {
				want = append(want, Item{Off: off + j*4096, Span: 4096, Ref: block.Ref{Kind: seal.KindData, Name: leaf.Name}})
			}
		}
	}
	if len(want) != 3933 {
		t.Fatalf("the test expects %d items, want 3,933 (ADR 0064 §13, test 20)", len(want))
	}
	s := gridTestByHand(t, c, b, gridTestSlots(c, root.Size), root)
	s.walk(t, "a hostile tree", context.Background(), 0, gridTestNewSeen(root.Size).visit, gridTestWalked{
		items: want,
		fetches: []block.Ref{gridTestNodeRef(top), gridTestNodeRef(n), gridTestNodeRef(m), gridTestNodeRef(n),
			gridTestNodeRef(m)},
	})
}

// TestWalkGoesOnAfterDamage covers ADR 0064 §11 and §13, test 21: a node that
// cannot be read, or that is refused, comes once more with Err, and all items
// after it still come.
func TestWalkGoesOnAfterDamage(t *testing.T) {
	const top, b, a1, a3 = 0, 2, 4, 6
	ctx := context.Background()

	// Whether the visitor descends into an item with Err makes no difference.
	for _, descend := range []bool{true, false} {
		s, items := gridTestD12(t)
		s.blocks.change(s.node(a1)[0], gridTestMagic)
		visit := func(it Item) (bool, error) { return it.Err == nil || descend, nil }
		s.walk(t, fmt.Sprintf("a1 is damaged, descend is %v", descend), ctx, 0, visit, gridTestWalked{
			items:   slices.Concat(items[:7], items[6:7], items[10:]),
			faults:  []gridTestFault{{at: 7, ref: s.node(a1)[0], rule: RuleMagic}},
			fetches: s.node(gridTestAll...),
		})
	}

	s, items := gridTestD12(t)
	s.blocks.remove(s.node(b)[0])
	got, o := gridTestWalk(t, ctx, s.blocks, s.trees, s.root, 0, gridTestDescend)
	gridTestWant(t, o, gridTestOutcome{end: gridTestReturned})
	gridTestFetched(t, "B is missing", s.blocks, s.node(0, 1, 3, 4, 2), nil)
	log := s.blocks.fetches()
	if len(log) != 5 || !errors.Is(log[4].err, block.ErrMissing) {
		t.Fatalf("B is missing: there are %d fetches, want 5, the last with ErrMissing (ADR 0064 §13, test 21)", len(log))
	}
	gridTestGave(t, "B is missing", got, slices.Concat(items[:11], items[10:11]), gridTestFault{at: 11, err: log[4].err})

	// A failure of the store can match an error of context, and is damage all the
	// same: the type decides, and ctx is live.
	for _, cause := range []error{context.DeadlineExceeded, context.Canceled} {
		s, items := gridTestD12(t)
		failure := &block.Error{Op: "fetch", Ref: s.node(a1)[0], Err: cause}
		s.blocks.onFetch(s.node(a1)[0], gridTestFail(failure))
		s.walk(t, fmt.Sprintf("a failure of the store with %q", cause), ctx, 0, gridTestDescend, gridTestWalked{
			items:   slices.Concat(items[:7], items[6:7], items[10:]),
			faults:  []gridTestFault{{at: 7, err: failure}},
			fetches: s.node(gridTestAll...),
		})
	}

	s, items = gridTestD12(t)
	s.blocks.change(s.node(a3)[0], gridTestMagic)
	s.walk(t, "a3 is damaged", ctx, 0, gridTestDescend, gridTestWalked{
		items:   slices.Concat(items[:16], items[15:16]),
		faults:  []gridTestFault{{at: 16, ref: s.node(a3)[0], rule: RuleMagic}},
		fetches: s.node(gridTestAll...),
	})

	// The top node was not accepted, so it is not compared with the root.
	s, items = gridTestD12(t)
	s.blocks.change(s.node(top)[0], gridTestMagic)
	s.walk(t, "the top is damaged", ctx, 0, gridTestDescend, gridTestWalked{
		items:   slices.Concat(items[:1], items[:1]),
		faults:  []gridTestFault{{at: 1, ref: s.node(top)[0], rule: RuleMagic}},
		fetches: s.node(top),
	})
}

// TestWalkFrom covers ADR 0064 §11 and §13, test 22: an item is given if it ends
// after from, and is never cut. A node that ends at or before from is not
// fetched.
func TestWalkFrom(t *testing.T) {
	const slot uint64 = 4096
	s, all := gridTestE12(t)
	for _, tc := range []struct {
		from  []uint64
		items []int
		nodes []int
	}{
		{[]uint64{0, 1, slot - 1}, []int{0, 1, 2, 3, 4, 5, 6, 7, 8}, []int{0, 1, 2}},
		{[]uint64{slot, slot + 1}, []int{0, 1, 3, 4, 5, 6, 7, 8}, []int{0, 1, 2}},
		{[]uint64{3*slot - 1}, []int{0, 1, 4, 5, 6, 7, 8}, []int{0, 1, 2}},
		{[]uint64{3 * slot, 4 * slot, 6*slot - 1}, []int{0, 5, 6, 7, 8}, []int{0, 2}},
		{[]uint64{6 * slot, 7 * slot, 11*slot - 1}, []int{0, 6, 7, 8}, []int{0, 2}},
		{[]uint64{11 * slot, 12*slot - 1}, []int{0, 6, 8}, []int{0, 2}},
		{[]uint64{12 * slot, 12*slot + 1, 1<<64 - 1}, nil, nil},
	} {
		var want []Item
		for _, i := range tc.items {
			want = append(want, all[i])
		}
		for _, from := range tc.from {
			s.walk(t, fmt.Sprintf("from %d", from), context.Background(), from, gridTestDescend,
				gridTestWalked{items: want, fetches: s.node(tc.nodes...)})
		}
	}
}

// TestWalkFromEveryEdge covers ADR 0064 §13, test 22: from at each edge of a slot
// and next to it, for the files of test 19.
func TestWalkFromEveryEdge(t *testing.T) {
	stands := gridTestSix(t)
	stands["12 slots of data"], _ = gridTestD12(t)
	stands["slots 0, 1, 2 and 11"], _ = gridTestE12(t)
	stands["one slot of 8"] = gridTestOne8(t)
	stands["the inode file"] = gridTestInode03(t)
	for name, s := range stands {
		for _, from := range gridTestPoints(s.root.Size, s.cut.slot) {
			what := fmt.Sprintf("%s, from %d", name, from)
			items, o := gridTestWalk(t, context.Background(), s.blocks, s.trees, s.root, from, gridTestDescend)
			gridTestWant(t, o, gridTestOutcome{end: gridTestReturned})
			gridTestGave(t, what, items, gridTestItems(s, from))
			if t.Failed() {
				t.Fatalf("%s: that was the first wrong walk (ADR 0064 §13, test 22)", what)
			}
		}
	}
}

// TestWalkOneNodeTwoShapes covers ADR 0064 §11 and §13, test 23: the visitor that
// skips by the key still meets a second place with a false shape.
func TestWalkOneNodeTwoShapes(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	b := gridTestNewBlocks(t)
	var leaves []Entry
	for i := range uint64(3) {
		leaves = append(leaves, gridTestLeaf(b, c.leaf, gridTestBytes(i, slot)))
	}
	leaf := func(off uint64, e Entry) Item {
		return Item{Off: off, Span: slot, Ref: block.Ref{Kind: seal.KindData, Name: e.Name}}
	}
	x := gridTestNode(t, c.grid, b, 0, leaves[0], leaves[1])
	y := gridTestNode(t, c.grid, b, 0, leaves[2])
	false2 := x
	false2.Child.Used = 8191
	top := gridTestNode(t, c.grid, b, 1, x, false2, y)
	root := gridTestRoot(1, top)
	if root.Size != 20480 || root.Used != 20479 {
		t.Fatalf("the root has %d bytes and a used of %d, want 20480 and 20479 (ADR 0064 §13, test 23)", root.Size, root.Used)
	}
	s := gridTestByHand(t, c, b, gridTestSlots(c, root.Size), root)
	s.walk(t, "one node with two shapes", context.Background(), 0, gridTestNewSeen(root.Size).visit, gridTestWalked{
		items: []Item{
			gridTestTopItem(root),
			gridTestNodeItem(0, 0, x), leaf(0, leaves[0]), leaf(slot, leaves[1]),
			gridTestNodeItem(2*slot, 0, false2),
			gridTestNodeItem(2*slot, 0, false2),
			gridTestNodeItem(4*slot, 0, y), leaf(4*slot, leaves[2]),
		},
		faults:  []gridTestFault{{at: 5, ref: gridTestNodeRef(x), rule: RuleChild}},
		fetches: []block.Ref{gridTestNodeRef(top), gridTestNodeRef(x), gridTestNodeRef(x), gridTestNodeRef(y)},
	})
}

// TestWalkOneLeafTwoSpans covers ADR 0064 §11 and §13, test 23: one leaf name at
// two spans gives two items with two keys.
func TestWalkOneLeafTwoSpans(t *testing.T) {
	c := gridTestDataCut(t, 8192, gridTestReal)
	b := gridTestNewBlocks(t)
	long := gridTestLeaf(b, c.leaf, gridTestBytes(0, 8192))
	short := long
	short.Span = 4096
	z := gridTestLeaf(b, c.leaf, gridTestBytes(1, 4096))
	top := gridTestNode(t, c.grid, b, 0, long, short, z)
	root := gridTestRoot(0, top)
	if root.Size != 16384 || root.Used != 16384 {
		t.Fatalf("the root has %d bytes and a used of %d, want 16384 twice (ADR 0064 §13, test 23)", root.Size, root.Used)
	}
	s := gridTestByHand(t, c, b, gridTestSlots(c, root.Size), root)
	seen := gridTestNewSeen(root.Size)
	one := block.Ref{Kind: seal.KindData, Name: long.Name}
	s.walk(t, "one leaf with two spans", context.Background(), 0, seen.visit, gridTestWalked{
		items: []Item{
			gridTestTopItem(root),
			{Span: 8192, Ref: one},
			{Off: 8192, Span: 4096, Ref: one},
			{Off: 12288, Span: 4096, Ref: block.Ref{Kind: seal.KindData, Name: z.Name}},
		},
		fetches: []block.Ref{gridTestNodeRef(top)},
	})
	if len(seen.leaves) != 3 {
		t.Errorf("the visitor has %d keys of leaves, want 3 (ADR 0064 §11, §13 test 23)", len(seen.leaves))
	}
}

// TestWalkFalseUsed covers ADR 0064 §11 and §13, test 24, on T9: a used that is
// false in the root, in an entry of the top node, and in both.
func TestWalkFalseUsed(t *testing.T) {
	const used = 6713344
	ctx := context.Background()
	c := gridTestDataCut(t, 4096, gridTestReal)
	s := gridTestSet(t, c, gridTestT9(c))
	sound := gridTestItems(s, 0)
	if len(sound) != 1642 || s.root.Used != used {
		t.Fatalf("T9 has %d items and a used of %d, want 1,642 and 6,713,344 (ADR 0064 §13)", len(sound), s.root.Used)
	}
	s.walk(t, "T9", ctx, 0, gridTestDescend, gridTestWalked{items: sound, fetches: s.node(0, 1, 2)})

	// All items come, and then the top node again.
	s.root.Used = used - 1
	items := slices.Clone(sound)
	items[0].Child = Shape{Used: used - 1}
	s.walk(t, "a false used in the root", ctx, 0, gridTestDescend, gridTestWalked{
		items:   slices.Concat(items, items[:1]),
		faults:  []gridTestFault{{at: 1642, rule: RuleRootUsed}},
		fetches: s.node(0, 1, 2),
	})

	// If the visitor does not descend, the top node is not known.
	stay := func(Item) (bool, error) { return false, nil }
	s.walk(t, "a false used in the root, and no descent", ctx, 0, stay, gridTestWalked{items: items[:1]})

	// The second entry of a new top node says 4095.
	entries := slices.Clone(s.tree.nodes[0].entries)
	entries[1].Child.Used = 4095
	top := gridTestNode(t, c.grid, s.blocks, 1, entries...)
	root := gridTestRoot(1, top)
	if root.Used != used-1 {
		t.Fatalf("the sum of the false top node is %d, want 6,713,343 (ADR 0064 §13, test 24)", root.Used)
	}
	s = gridTestByHand(t, c, s.blocks, s.file, root)
	fetches := []block.Ref{gridTestNodeRef(top), gridTestNodeRef(entries[0]), gridTestNodeRef(entries[1])}
	n1 := gridTestNodeItem(6709248, 0, entries[1])
	items = slices.Concat([]Item{gridTestTopItem(root)}, sound[1:1640], []Item{n1, n1})
	child := gridTestFault{at: 1641, ref: gridTestNodeRef(entries[1]), rule: RuleChild}
	s.walk(t, "a false used in an entry, and its sum in the root", ctx, 0, gridTestDescend,
		gridTestWalked{items: items, faults: []gridTestFault{child}, fetches: fetches})

	s.root.Used = used
	items[0] = gridTestTopItem(s.root)
	s.walk(t, "a false used in an entry, and the true sum in the root", ctx, 0, gridTestDescend, gridTestWalked{
		items:   slices.Concat(items, items[:1]),
		faults:  []gridTestFault{child, {at: 1642, rule: RuleRootUsed}},
		fetches: fetches,
	})
}

// TestWalkFalseUsedOverOneNode covers ADR 0064 §11 and §13, test 24: a top node of
// level 0 is compared with the root too.
func TestWalkFalseUsedOverOneNode(t *testing.T) {
	const slot = 4096
	s := gridTestOne8(t)
	s.root.Used = 2 * slot
	top := s.nodeItem(0, 0, 8*slot, 0, Shape{Used: 2 * slot})
	s.walk(t, "a false used in the root over one node", context.Background(), 0, gridTestDescend, gridTestWalked{
		items:   []Item{top, s.leafItem(0), {Off: slot, Span: 7 * slot}, top},
		faults:  []gridTestFault{{at: 3, rule: RuleRootUsed}},
		fetches: s.node(0),
	})
}

// TestWalkFaultsAfterFrom covers ADR 0064 §11 and §13, tests 21, 22 and 24
// together: with a from above 0, the top node is still compared with the root,
// and a damaged node still comes again.
func TestWalkFaultsAfterFrom(t *testing.T) {
	const a1 = 4
	s, items := gridTestD12(t)
	s.root.Used--
	items[0].Child.Used--
	s.walk(t, "a false used in the root, from slot 1", context.Background(), 4096, gridTestDescend, gridTestWalked{
		items:   slices.Concat(items[:3], items[4:], items[:1]),
		faults:  []gridTestFault{{at: 18, rule: RuleRootUsed}},
		fetches: s.node(gridTestAll...),
	})

	s, items = gridTestD12(t)
	s.blocks.change(s.node(a1)[0], gridTestMagic)
	s.walk(t, "a1 is damaged, from inside it", context.Background(), 16384, gridTestDescend, gridTestWalked{
		items:   slices.Concat(items[:2], items[6:7], items[6:7], items[10:]),
		faults:  []gridTestFault{{at: 3, ref: s.node(a1)[0], rule: RuleMagic}},
		fetches: s.node(0, 1, 4, 2, 5, 6),
	})
}

// TestWalkFalseUsedBelowTheTop covers ADR 0064 §11 and §13, test 24, with three
// levels: a false used hides what is under the node, and nothing else.
func TestWalkFalseUsedBelowTheTop(t *testing.T) {
	const slot = 4096
	const a, b, a0, a1, a2, a3 = 1, 2, 3, 4, 5, 6
	sound, items := gridTestD12(t)
	c := sound.cut

	// The new A says 2 slots for a0, which has 3.
	low := slices.Clone(sound.tree.nodes[a].entries)
	low[0].Child.Used = 2 * slot
	newA := gridTestNode(t, c.grid, sound.blocks, 1, low...)
	entryB := sound.tree.nodes[0].entries[1]
	if newA.Child.Used != 5*slot {
		t.Fatalf("the sum of the new A is %d, want 5 slots (ADR 0064 §13, test 24)", newA.Child.Used)
	}

	top := gridTestNode(t, c.grid, sound.blocks, 2, newA, entryB)
	root := gridTestRoot(2, top)
	if root.Used != 11*slot {
		t.Fatalf("the sum of the top node is %d, want 11 slots (ADR 0064 §13, test 24)", root.Used)
	}
	s := gridTestByHand(t, c, sound.blocks, sound.file, root)
	falseA0 := gridTestNodeItem(0, 0, low[0])
	s.walk(t, "a false used of a0", context.Background(), 0, gridTestDescend, gridTestWalked{
		items: slices.Concat([]Item{gridTestTopItem(root), gridTestNodeItem(0, 1, newA), falseA0, falseA0}, items[6:]),
		faults: []gridTestFault{
			{at: 3, ref: sound.node(a0)[0], rule: RuleChild},
		},
		fetches: slices.Concat([]block.Ref{gridTestNodeRef(top), gridTestNodeRef(newA)}, sound.node(a0, a1, b, a2, a3)),
	})

	// The top node still says 6 slots for A.
	falseA := newA
	falseA.Child.Used = 6 * slot
	top = gridTestNode(t, c.grid, sound.blocks, 2, falseA, entryB)
	root = gridTestRoot(2, top)
	if root.Used != 12*slot {
		t.Fatalf("the sum of the top node is %d, want 12 slots (ADR 0064 §13, test 24)", root.Used)
	}
	s = gridTestByHand(t, c, sound.blocks, sound.file, root)
	item := gridTestNodeItem(0, 1, falseA)
	s.walk(t, "a false used of A", context.Background(), 0, gridTestDescend, gridTestWalked{
		items:   slices.Concat([]Item{gridTestTopItem(root), item, item}, items[10:]),
		faults:  []gridTestFault{{at: 2, ref: gridTestNodeRef(newA), rule: RuleChild}},
		fetches: slices.Concat([]block.Ref{gridTestNodeRef(top), gridTestNodeRef(newA)}, sound.node(b, a2, a3)),
	})
}

// TestWalkWithAnEndedCtx covers ADR 0064 §11, What follows from the rule for ctx:
// a ctx that has ended before the call. The root is checked first, and a walk
// with no item returns nil.
func TestWalkWithAnEndedCtx(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	late, cancelLate := context.WithDeadline(context.Background(), time.Now().Add(-time.Hour))
	defer cancelLate()
	caused, cancelCause := context.WithCancelCause(context.Background())
	cancelCause(errors.New("the cause of the test"))

	c := gridTestDataCut(t, 4096, gridTestReal)
	malformed := gridTestByHand(t, c, gridTestNewBlocks(t), gridTestSlots(c, 8192), Root{Size: 8192, Used: 1})
	empty := gridTestSet(t, c, gridTestSlots(c, 0))
	shapes := gridTestShapes(t)
	for _, tc := range []struct {
		name string
		ctx  context.Context
		err  error
	}{
		{"canceled", canceled, context.Canceled},
		{"past its deadline", late, context.DeadlineExceeded},
		{"canceled with a cause", caused, context.Canceled},
	} {
		items, o := gridTestWalk(t, tc.ctx, malformed.blocks, malformed.trees, malformed.root, 0, gridTestDescend)
		gridTestWantMalformed(t, tc.name+", a malformed root", o.err, block.Ref{}, RuleRootUsed)
		gridTestGave(t, tc.name+", a malformed root", items, nil)

		empty.walk(t, tc.name+", an empty file", tc.ctx, 0, gridTestDescend, gridTestWalked{})
		for name, s := range shapes {
			what := tc.name + ", " + name
			s.walk(t, what+", from the end", tc.ctx, s.root.Size, gridTestDescend, gridTestWalked{})
			want := gridTestWalked{outcome: gridTestOutcome{end: gridTestReturned, err: tc.err}}
			if name == "an inline file" {
				want = gridTestWalked{}
			}
			s.walk(t, what, tc.ctx, 0, gridTestDescend, want)
		}
	}
}

// TestWalkCtxEndsInVisit covers ADR 0064 §11, What follows from the rule for ctx:
// a ctx that a call of visit ends.
func TestWalkCtxEndsInVisit(t *testing.T) {
	const slot = 4096
	stopped := gridTestOutcome{end: gridTestReturned, err: context.Canceled}
	fault := errors.New("the error of the test")
	for _, tc := range []struct {
		name  string
		at    int
		heeds bool
		used  uint64
		err   error
		items int
		nodes []int
		want  gridTestOutcome
	}{
		{"in the last call", 18, false, 12 * slot, nil, 19, gridTestAll, gridTestOutcome{}},
		{"on the top node", 0, false, 12 * slot, nil, 1, []int{0}, stopped},
		{"on the top node, and Fetch looks at ctx", 0, true, 12 * slot, nil, 1, []int{0}, stopped},
		{"on slot 11, with a false used in the root", 18, false, 12*slot - 1, nil, 19, gridTestAll, stopped},
		{"with an error of visit", 6, false, 12 * slot, fault, 7, []int{0, 1, 3}, gridTestOutcome{end: gridTestReturned, err: fault}},
	} {
		s, items := gridTestD12(t)
		s.blocks.heeds = tc.heeds
		s.root.Used = tc.used
		items[0].Child.Used = tc.used
		ctx, cancel := context.WithCancel(context.Background())
		visit := gridTestAt(tc.at, func() (bool, error) {
			cancel()
			return true, tc.err
		})
		s.walk(t, tc.name, ctx, 0, visit,
			gridTestWalked{items: items[:tc.items], fetches: s.node(tc.nodes...), outcome: tc.want})
		cancel()
	}
}

// TestWalkCtxEndsInFetch covers ADR 0064 §11, What follows from the rule for ctx:
// a ctx that ends during the fetch of a1. Damage is then not given, and an error
// that ends the walk by itself is returned.
func TestWalkCtxEndsInFetch(t *testing.T) {
	const a1 = 4
	damaged := func(ctx context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error) {
		p, err := gridTestGood(ctx, b, r)
		if err != nil {
			return nil, err
		}
		return gridTestMagic(p), nil
	}
	missing := &block.Error{Op: "fetch", Err: block.ErrMissing}
	closed := &block.Error{Op: "fetch", Err: block.ErrClosed}
	for _, tc := range []struct {
		name string
		act  gridTestAction
		err  error
	}{
		{"a damaged node", damaged, context.Canceled},
		{"a missing node", gridTestFail(missing), context.Canceled},
		{"a closed layer", gridTestFail(closed), closed},
	} {
		s, items := gridTestD12(t)
		ctx, cancel := context.WithCancel(context.Background())
		s.blocks.onFetch(s.node(a1)[0], func(ctx context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error) {
			cancel()
			return tc.act(ctx, b, r)
		})
		s.walk(t, "ctx ends, and "+tc.name, ctx, 0, gridTestDescend, gridTestWalked{
			items:   items[:7],
			fetches: s.node(0, 1, 3, 4),
			outcome: gridTestOutcome{end: gridTestReturned, err: tc.err},
		})
		cancel()
	}
}

// gridTestCounting is a ctx that counts its calls of Err and Done.
type gridTestCounting struct {
	context.Context
	errs  atomic.Int64
	dones atomic.Int64
}

func (c *gridTestCounting) Err() error {
	c.errs.Add(1)
	return c.Context.Err()
}

func (c *gridTestCounting) Done() <-chan struct{} {
	c.dones.Add(1)
	return c.Context.Done()
}

// TestWalkLooksAtCtx covers ADR 0064 §11: ctx is looked at directly before each
// call of visit, and nowhere else. Fetch is given the caller's ctx itself.
func TestWalkLooksAtCtx(t *testing.T) {
	const size = 12 * 4096
	for _, tc := range []struct {
		name    string
		from    uint64
		cancels bool
		items   int
		nodes   []int
		errs    int64
		want    gridTestOutcome
	}{
		{"a whole walk", 0, false, 19, gridTestAll, 19, gridTestOutcome{}},
		{"a cancel on the top node", 0, true, 1, []int{0}, 2, gridTestOutcome{end: gridTestReturned, err: context.Canceled}},
		{"no item", size, false, 0, nil, 0, gridTestOutcome{}},
	} {
		s, items := gridTestD12(t)
		parent, cancel := context.WithCancel(context.Background())
		ctx := &gridTestCounting{Context: parent}
		for _, ref := range s.node(gridTestAll...) {
			s.blocks.onFetch(ref, func(got context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error) {
				if got != context.Context(ctx) {
					t.Errorf("%s: Fetch is given another ctx than the caller's (ADR 0064 §11)", tc.name)
				}
				return gridTestGood(got, b, r)
			})
		}
		visit := gridTestAt(0, func() (bool, error) {
			if tc.cancels {
				cancel()
			}
			return true, nil
		})
		s.walk(t, tc.name, ctx, tc.from, visit,
			gridTestWalked{items: items[:tc.items], fetches: s.node(tc.nodes...), outcome: tc.want})
		if errs, dones := ctx.errs.Load(), ctx.dones.Load(); errs != tc.errs || dones != 0 {
			t.Errorf("%s: Walk calls Err %d times and Done %d times, want %d and 0 (ADR 0064 §11)", tc.name, errs, dones, tc.errs)
		}
		cancel()
	}
}

// TestWalkMalformedRoot covers ADR 0064 §11 and §12: a malformed root ends the
// call before any item, whatever from is.
func TestWalkMalformedRoot(t *testing.T) {
	c := gridTestDataCut(t, 4096, gridTestReal)
	for _, tc := range []struct {
		root Root
		rule Rule
	}{
		{Root{Size: 8192, Used: 8192, Name: seal.Name{1}}, RuleRootShape},
		{Root{Size: 8192, Used: 1}, RuleRootUsed},
		{Root{Size: 0, Name: seal.Name{1}}, RuleRootShape},
		{Root{Size: 100, Used: 100, Depth: 1, Name: seal.Name{1}}, RuleRootShape},
		{Root{Size: 100, Used: 1}, RuleRootUsed},
	} {
		s := gridTestByHand(t, c, gridTestNewBlocks(t), gridTestSlots(c, tc.root.Size), tc.root)
		for _, from := range []uint64{0, tc.root.Size} {
			what := fmt.Sprintf("a root of %d bytes that breaks %v, from %d", tc.root.Size, tc.rule, from)
			items, o := gridTestWalk(t, context.Background(), s.blocks, s.trees, s.root, from, gridTestDescend)
			gridTestWantMalformed(t, what, o.err, block.Ref{}, tc.rule)
			gridTestGave(t, what, items, nil)
			gridTestFetched(t, what, s.blocks, nil, nil)
		}
	}
}

// TestWalkWithoutNodes covers ADR 0064 §11 and The test surface, P4: a file that
// is empty or inline gives no item, and one chunk or one hole gives one, without
// a fetch.
func TestWalkWithoutNodes(t *testing.T) {
	ctx := context.Background()
	data := gridTestDataCut(t, 4096, gridTestReal)
	inode := gridTestInodeCut(gridTestReal)
	for _, size := range []uint64{0, 1, 108} {
		s := gridTestSet(t, data, gridTestFlat(data, gridTestBytes(0, int(size))))
		s.walk(t, fmt.Sprintf("%d bytes", size), ctx, 0, gridTestDescend, gridTestWalked{})
	}

	for _, tc := range []struct {
		name string
		cut  gridTestCut
		size uint64
		kind seal.Kind
		hole bool
	}{
		{"a chunk of 109 bytes", data, 109, seal.KindData, false},
		{"a chunk of 4096 bytes", data, 4096, seal.KindData, false},
		{"an inode file of 1 byte", inode, 1, seal.KindInodeFile, false},
		{"an inode file of 100 bytes", inode, 100, seal.KindInodeFile, false},
		{"a hole of 109 bytes", data, 109, seal.KindData, true},
		{"a hole of 1 TiB", data, 1 << 40, seal.KindData, true},
		{"a hole of 1 byte in the inode file", inode, 1, seal.KindInodeFile, true},
	} {
		// The root of a hole is written by hand: the builder looks at every slot. Its
		// item has the zero Ref, so kind is only for a chunk.
		s := gridTestByHand(t, tc.cut, gridTestNewBlocks(t), gridTestSlots(tc.cut, tc.size), Root{Size: tc.size})
		item := Item{Span: tc.size}
		if !tc.hole {
			s = gridTestSet(t, tc.cut, gridTestSlots(tc.cut, tc.size, 0))
			item.Ref = block.Ref{Kind: tc.kind, Name: s.root.Name}
		}
		for _, from := range []uint64{0, tc.size - 1} {
			s.walk(t, fmt.Sprintf("%s, from %d", tc.name, from), ctx, from, gridTestDescend, gridTestWalked{items: []Item{item}})
		}
		s.walk(t, tc.name+", from the end", ctx, tc.size, gridTestDescend, gridTestWalked{})
	}
}

// TestWalkDescend covers ADR 0064 §11: descend false skips what is under a node,
// and has no effect for a leaf and a hole.
func TestWalkDescend(t *testing.T) {
	const a = 1
	ctx := context.Background()
	s, items := gridTestD12(t)
	ref := s.node(a)[0]
	s.walk(t, "no descent into A", ctx, 0, func(it Item) (bool, error) { return it.Ref != ref, nil }, gridTestWalked{
		items:   slices.Concat(items[:2], items[10:]),
		fetches: s.node(0, 2, 5, 6),
	})

	nodes := func(it Item) (bool, error) { return it.Node, nil }
	s.walk(t, "descend is false for each leaf", ctx, 0, nodes,
		gridTestWalked{items: items, fetches: s.node(gridTestAll...)})
	s, items = gridTestE12(t)
	s.walk(t, "descend is false for each leaf and hole", ctx, 0, nodes,
		gridTestWalked{items: items, fetches: s.node(0, 1, 2)})
}

// TestWalkErrorOfVisit covers ADR 0064 §11: an error of visit ends the walk, and
// is returned as it is. descend is then not looked at.
func TestWalkErrorOfVisit(t *testing.T) {
	const a1 = 4
	fault := errors.New("the error of the test")
	for _, tc := range []struct {
		name  string
		stand func(t *testing.T) (*gridTestStand, []Item)
		at    int
		nodes []int
	}{
		{"for a node", gridTestD12, 1, []int{0}},
		{"for a leaf", gridTestD12, 8, []int{0, 1, 3, 4}},
		{"for a hole", gridTestE12, 5, []int{0, 1}},
	} {
		s, items := tc.stand(t)
		s.walk(t, "an error "+tc.name, context.Background(), 0, gridTestAt(tc.at, func() (bool, error) { return true, fault }),
			gridTestWalked{
				items:   items[:tc.at+1],
				fetches: s.node(tc.nodes...),
				outcome: gridTestOutcome{end: gridTestReturned, err: fault},
			})
	}

	// The same for an item that is given again.
	again := func(it Item) (bool, error) {
		if it.Err != nil {
			return true, fault
		}
		return true, nil
	}
	s, items := gridTestD12(t)
	s.blocks.change(s.node(a1)[0], gridTestMagic)
	s.walk(t, "an error for a damaged node", context.Background(), 0, again, gridTestWalked{
		items:   slices.Concat(items[:7], items[6:7]),
		faults:  []gridTestFault{{at: 7, ref: s.node(a1)[0], rule: RuleMagic}},
		fetches: s.node(0, 1, 3, 4),
		outcome: gridTestOutcome{end: gridTestReturned, err: fault},
	})

	s, items = gridTestD12(t)
	s.root.Used--
	items[0].Child.Used--
	s.walk(t, "an error for a false used in the root", context.Background(), 0, again, gridTestWalked{
		items:   slices.Concat(items, items[:1]),
		faults:  []gridTestFault{{at: 19, rule: RuleRootUsed}},
		fetches: s.node(gridTestAll...),
		outcome: gridTestOutcome{end: gridTestReturned, err: fault},
	})
}

// TestWalkErrorOfFetch covers ADR 0064 §11: a closed layer, and an error that is
// no *block.Error, end the walk and are never given to the visitor. ctx is live.
func TestWalkErrorOfFetch(t *testing.T) {
	const a1 = 4
	for name, err := range map[string]error{
		"a closed layer":                  &block.Error{Op: "fetch", Err: block.ErrClosed},
		"a closed layer, wrapped deeper":  &block.Error{Op: "fetch", Err: fmt.Errorf("%w: gone", block.ErrClosed)},
		"an error that is no block.Error": errors.New("the error of the test"),
	} {
		s, items := gridTestD12(t)
		s.blocks.onFetch(s.node(a1)[0], gridTestFail(err))
		s.walk(t, name, context.Background(), 0, gridTestDescend, gridTestWalked{
			items:   items[:7],
			fetches: s.node(0, 1, 3, 4),
			outcome: gridTestOutcome{end: gridTestReturned, err: err},
		})
	}
}

// TestWalkPanicAndGoexit covers ADR 0064 §11: a panic or a Goexit of visit or of
// Fetch passes through Walk, and no call of visit follows.
func TestWalkPanicAndGoexit(t *testing.T) {
	const a1 = 4
	value := &struct{ name string }{"the value of the test"}
	for _, tc := range []struct {
		name  string
		visit func() (bool, error)
		fetch gridTestAction
		want  gridTestOutcome
	}{
		{"a panic", func() (bool, error) { panic(value) }, gridTestPanic(value),
			gridTestOutcome{end: gridTestPanicked, value: value}},
		{"a Goexit", func() (bool, error) {
			runtime.Goexit()
			return true, nil
		}, gridTestExit, gridTestOutcome{end: gridTestExited}},
	} {
		s, items := gridTestD12(t)
		s.walk(t, tc.name+" of visit", context.Background(), 0, gridTestAt(6, tc.visit),
			gridTestWalked{items: items[:7], fetches: s.node(0, 1, 3), outcome: tc.want})
		s.blocks.onFetch(s.node(a1)[0], tc.fetch)
		s.walk(t, tc.name+" of Fetch", context.Background(), 0, gridTestDescend,
			gridTestWalked{items: items[:7], fetches: s.node(0, 1, 3, 4), outcome: tc.want})
	}
}

// TestWalkVisitCallsTrees covers ADR 0064, The test surface, P4: visit may call
// any method of the same Trees.
func TestWalkVisitCallsTrees(t *testing.T) {
	ctx := context.Background()
	s, items := gridTestD12(t)
	s.blocks.nests = true
	calls := 0
	visit := func(it Item) (bool, error) {
		// On A, and on the leaf of slot 4.
		if it != items[1] && it != items[8] {
			return true, nil
		}
		calls++
		before := runtime.NumGoroutine()
		b := gridTestBuffers(gridTestRange{0, s.file.size})
		if err := s.trees.ReadAt(ctx, s.root, b.parts); err != nil {
			t.Errorf("ReadAt inside visit = %v, want nil (ADR 0064, The test surface, P4)", err)
		} else {
			b.right(t, "ReadAt inside visit", s.file)
		}
		gridTestSettle(t, "ReadAt inside visit", before)

		var inner []Item
		err := s.trees.Walk(ctx, s.root, 0, func(it Item) (bool, error) {
			inner = append(inner, it)
			return true, nil
		})
		if err != nil {
			t.Errorf("Walk inside visit = %v, want nil (ADR 0064, The test surface, P4)", err)
		}
		gridTestGave(t, "a walk inside visit", inner, items)
		return true, nil
	}
	got, o := gridTestWalk(t, ctx, s.blocks, s.trees, s.root, 0, visit)
	gridTestWant(t, o, gridTestOutcome{end: gridTestReturned})
	gridTestGave(t, "the walk around the others", got, items)
	if calls != 2 {
		t.Errorf("visit called ReadAt and Walk %d times, want 2 (ADR 0064, The test surface, P4)", calls)
	}
}

// TestWalkTwice covers ADR 0064, The test surface, P4: two walks at once on one
// Trees.
func TestWalkTwice(t *testing.T) {
	s, items := gridTestD12(t)
	for range 10 {
		s.blocks.clear()
		var got [2][]Item
		var errs [2]error
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range got {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs[i] = s.trees.Walk(context.Background(), s.root, 0, func(it Item) (bool, error) {
					got[i] = append(got[i], it)
					return true, nil
				})
			}()
		}
		close(start)
		wg.Wait()
		for i := range got {
			if errs[i] != nil {
				t.Errorf("walk %d of two at once = %v, want nil (ADR 0064, The test surface, P4)", i, errs[i])
			}
			gridTestGave(t, "one of two walks at once", got[i], items)
		}
		log := s.blocks.fetches()
		if n := s.blocks.named(); len(log) != 14 || gridTestLeafFetches(log) != 0 || n != 0 {
			t.Errorf("two walks at once make %d fetches, %d of them of leaves, and call Name %d times, want 14, 0 and 0 (ADR 0064, "+
				"The test surface, P4)", len(log), gridTestLeafFetches(log), n)
		}
	}
}
