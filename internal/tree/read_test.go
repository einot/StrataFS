package tree

// Tests of P3 of ADR 0064: New and newTrees, and of §13 the tests 9 to 12. The
// buffers that a read fills are here too.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
)

// gridTestRange is the n bytes at off.
type gridTestRange struct{ off, n uint64 }

// gridTestGuard is the number of bytes around each P that no read may change.
const gridTestGuard = 16

// gridTestBuffer is one long buffer of 0xAA. Each P is a piece of it.
type gridTestBuffer struct {
	parts []Part
	whole []byte

	// at is where each P begins in whole.
	at []int
}

func gridTestBuffers(ranges ...gridTestRange) *gridTestBuffer {
	size := gridTestGuard
	for _, r := range ranges {
		size += int(r.n) + gridTestGuard
	}
	b := &gridTestBuffer{whole: bytes.Repeat([]byte{0xAA}, size)}
	at := gridTestGuard
	for _, r := range ranges {
		b.at = append(b.at, at)
		b.parts = append(b.parts, Part{Off: r.off, P: b.whole[at : at+int(r.n)]})
		at += int(r.n) + gridTestGuard
	}
	return b
}

// right checks that every P has the bytes of f, and that nothing around them
// changed.
func (b *gridTestBuffer) right(t *testing.T, what string, f gridTestFile) bool {
	t.Helper()
	want := bytes.Repeat([]byte{0xAA}, len(b.whole))
	for i, p := range b.parts {
		f.fill(want[b.at[i]:][:len(p.P)], p.Off)
	}
	if bytes.Equal(b.whole, want) {
		return true
	}
	first := 0
	for b.whole[first] == want[first] {
		first++
	}
	for i, p := range b.parts {
		if first >= b.at[i] && first < b.at[i]+len(p.P) {
			t.Errorf("%s: byte %d of the file reads as %#x, want %#x (ADR 0064 §5)", what, p.Off+uint64(first-b.at[i]),
				b.whole[first], want[first])
			return false
		}
	}
	t.Errorf("%s: the read changed byte %d of the buffer, which is in no P (ADR 0064 §10)", what, first)
	return false
}

// untouched checks that nothing was written.
func (b *gridTestBuffer) untouched(t *testing.T, what string) {
	t.Helper()
	if n := bytes.Count(b.whole, []byte{0xAA}); n != len(b.whole) {
		t.Errorf("%s: %d bytes were written, want none before the parts were checked (ADR 0064 §10)", what, len(b.whole)-n)
	}
}

// scribble writes to every byte of every P, so that the race detector finds a
// late write of a worker.
func (b *gridTestBuffer) scribble() {
	for _, p := range b.parts {
		for i := range p.P {
			p.P[i] = 0x55
		}
	}
}

// gridTestStand is a file in a fake, and the Trees that reads it.
type gridTestStand struct {
	cut    gridTestCut
	blocks *gridTestBlocks
	trees  *Trees
	file   gridTestFile
	root   Root

	// tree is empty for a tree that a test made by hand.
	tree gridTestTree
}

// gridTestTrees is New for the real grid, and newTrees for another.
func gridTestTrees(t *testing.T, c gridTestCut, b Blocks) *Trees {
	t.Helper()
	var trees *Trees
	var err error
	if c.grid == gridTestReal {
		trees, err = New(b, c.layout)
	} else {
		trees, err = newTrees(b, c.layout, c.grid)
	}
	if err != nil || trees == nil {
		t.Fatalf("New or newTrees with %+v = %v, %v, want a *Trees and nil (ADR 0064 §13, The seam)", c.grid, trees, err)
	}
	return trees
}

// gridTestSet builds the tree of f, and puts it into a new fake.
func gridTestSet(t *testing.T, c gridTestCut, f gridTestFile) *gridTestStand {
	t.Helper()
	b := gridTestNewBlocks(t)
	tr := gridTestBuild(t, c, b, f)
	tr.put(b)
	s := gridTestByHand(t, c, b, f, tr.root)
	s.tree = tr
	return s
}

// gridTestByHand is a tree that is in b already.
func gridTestByHand(t *testing.T, c gridTestCut, b *gridTestBlocks, f gridTestFile, r Root) *gridTestStand {
	t.Helper()
	return &gridTestStand{cut: c, blocks: b, trees: gridTestTrees(t, c, b), file: f, root: r}
}

// leaf are the Refs of the leaves of these slots.
func (s *gridTestStand) leaf(slots ...uint64) []block.Ref {
	refs := make([]block.Ref, len(slots))
	for i, slot := range slots {
		refs[i] = gridTestRef(s.cut.leaf, s.file.slot(slot))
	}
	return refs
}

// node are the Refs of these nodes of the built tree.
func (s *gridTestStand) node(places ...int) []block.Ref {
	refs := make([]block.Ref, len(places))
	for i, place := range places {
		refs[i] = s.tree.nodes[place].ref
	}
	return refs
}

// right checks that a read succeeded, with the bytes of the file, and named
// nothing.
func (s *gridTestStand) right(t *testing.T, what string, o gridTestOutcome, b *gridTestBuffer) bool {
	t.Helper()
	if o.end != gridTestReturned || o.err != nil {
		t.Errorf("%s: ReadAt %s, with the error %v and the value %v, want it to return nil (ADR 0064 §5)", what, o.end, o.err,
			o.value)
		return false
	}
	if n := s.blocks.named(); n != 0 {
		t.Errorf("%s: ReadAt called Name %d times, want never (ADR 0064, The test surface)", what, n)
		return false
	}
	return b.right(t, what, s.file)
}

// gives reads these ranges in one call, checks the bytes, and returns the
// fetches.
func (s *gridTestStand) gives(t *testing.T, what string, ranges ...gridTestRange) []gridTestFetch {
	t.Helper()
	s.blocks.clear()
	b := gridTestBuffers(ranges...)
	o := gridTestRead(t, context.Background(), s.blocks, s.trees, s.root, b.parts)
	s.right(t, what, o, b)
	return s.blocks.fetches()
}

// quick reads the bytes from from to to in the goroutine of the test, and checks
// them. It is for tests of many reads.
func (s *gridTestStand) quick(t *testing.T, what string, from, to uint64) bool {
	t.Helper()
	s.blocks.clear()
	b := gridTestBuffers(gridTestRange{from, to - from})
	err := s.trees.ReadAt(context.Background(), s.root, b.parts)
	if s.right(t, what, gridTestOutcome{end: gridTestReturned, err: err}, b) {
		return true
	}
	t.Errorf("%s: that was the read of the bytes %d to %d of %d", what, from, to, s.file.size)
	return false
}

// pairs reads from each of points to each that is not before it, if that is at
// most longest bytes. It stops at the first wrong read.
func (s *gridTestStand) pairs(t *testing.T, what string, points []uint64, longest uint64) {
	t.Helper()
	for _, from := range points {
		for _, to := range points {
			if to >= from && to-from <= longest && !s.quick(t, what, from, to) {
				return
			}
		}
	}
}

// gridTestPoints are 0, size, and what is within one byte of a multiple of slot.
func gridTestPoints(size, slot uint64) []uint64 {
	points := []uint64{0, size}
	for e := uint64(0); e <= size; e += slot {
		points = append(points, e)
		if e > 0 {
			points = append(points, e-1)
		}
		if e < size {
			points = append(points, e+1)
		}
	}
	slices.Sort(points)
	return slices.Compact(points)
}

// gridTestFetched checks the fetches of one read: exactly these nodes, in this
// order, from the caller's goroutine and before any leaf; and exactly these
// leaves, in any order.
func gridTestFetched(t *testing.T, what string, b *gridTestBlocks, nodes, leaves []block.Ref) {
	t.Helper()
	log := b.fetches()
	caller := b.callerIs()
	var gotNodes []block.Ref
	got := make(map[block.Ref]int)
	count := 0
	for _, f := range log {
		if f.leaf() {
			got[f.ref]++
			count++
			if len(leaves) == 1 && f.goroutine != caller {
				t.Errorf("%s: goroutine %d fetches the only leaf, want the caller's, %d (ADR 0064 §5)", what, f.goroutine, caller)
			}
			continue
		}
		gotNodes = append(gotNodes, f.ref)
		if f.goroutine != caller {
			t.Errorf("%s: goroutine %d fetches the node %v, want the caller's, %d (ADR 0064 §5)", what, f.goroutine, f.ref, caller)
		}
		if count > 0 {
			t.Errorf("%s: the node %v is fetched after a leaf, want all nodes first (ADR 0064 §5)", what, f.ref)
		}
	}
	if !slices.Equal(gotNodes, nodes) {
		t.Errorf("%s: the fetches of nodes are\n%v, want\n%v (ADR 0064 §5)", what, gotNodes, nodes)
	}
	want := make(map[block.Ref]int)
	for _, ref := range leaves {
		want[ref]++
	}
	if !maps.Equal(got, want) {
		t.Errorf("%s: the fetches of leaves are\n%v, want\n%v (ADR 0064 §5)", what, got, want)
	}
}

// gridTestLater is the version of each node that a test makes with a version that
// strata does not know (ADR 0067 §3).
const gridTestLater = 2

// gridTestWantMalformed checks that err is a *MalformedError with this Ref and
// rule. For RuleVersion it matches seal.ErrNewer and has the Version gridTestLater. For
// every other rule it matches ErrMalformed and has the Version 0. It never matches both.
func gridTestWantMalformed(t *testing.T, what string, err error, ref block.Ref, rule Rule) {
	t.Helper()
	m, ok := err.(*MalformedError)
	if !ok || m == nil || m.Ref != ref || m.Rule != rule {
		t.Errorf("%s: the error is %v, want a *MalformedError with rule %v and the Ref %v (ADR 0064 §8, §12)", what, err, rule, ref)
		return
	}
	newer := rule == RuleVersion
	if errors.Is(err, seal.ErrNewer) != newer || errors.Is(err, ErrMalformed) == newer {
		t.Errorf("%s: the error %v matches seal.ErrNewer: %v, and ErrMalformed: %v, want %v and %v (ADR 0067 §12)", what, err,
			errors.Is(err, seal.ErrNewer), errors.Is(err, ErrMalformed), newer, !newer)
	}
	var version uint8
	if newer {
		version = gridTestLater
	}
	if m.Version != version {
		t.Errorf("%s: the error %v has the Version %d, want %d (ADR 0067 §12)", what, err, m.Version, version)
	}
}

// TestNewRefuses covers ADR 0064 §10 and §13, The seam: what New and newTrees
// refuse.
func TestNewRefuses(t *testing.T) {
	b := gridTestNewBlocks(t)
	l := gridTestLayout(t, gridTestReal)
	if trees, err := New(nil, l); trees != nil || err != ErrInvalid {
		t.Errorf("New without a Blocks = %v, %v, want nil and ErrInvalid (ADR 0064 §10)", trees, err)
	}
	if trees, err := New(b, Layout{}); trees != nil || err != ErrInvalid {
		t.Errorf("New with the zero Layout = %v, %v, want nil and ErrInvalid (ADR 0064 §10)", trees, err)
	}
	if trees, err := newTrees(nil, l, gridTestReal); trees != nil || err != ErrInvalid {
		t.Errorf("newTrees without a Blocks = %v, %v, want nil and ErrInvalid (ADR 0064 §13, The seam)", trees, err)
	}
	if trees, err := newTrees(b, Layout{}, gridTestReal); trees != nil || err != ErrInvalid {
		t.Errorf("newTrees with the zero Layout = %v, %v, want nil and ErrInvalid (ADR 0064 §13, The seam)", trees, err)
	}
	for _, g := range []grid{
		{0, 3, 3, 16},
		{-1, 3, 3, 16},
		{4, 3, 3, 16},
		{1638, 1639, 1310, 3},
		{3, 3, 1, 16},
		{1638, 1638, 1311, 3},
		{3, 3, 3, 0},
		{3, 3, 3, 257},
	} {
		if trees, err := newTrees(b, l, g); trees != nil || err != ErrInvalid {
			t.Errorf("newTrees with %+v = %v, %v, want nil and ErrInvalid (ADR 0064 §13, The seam)", g, trees, err)
		}
	}
}

// TestNewAccepts covers ADR 0064 §13, The seam: the grids at the limits of
// newTrees.
func TestNewAccepts(t *testing.T) {
	b := gridTestNewBlocks(t)
	l := gridTestLayout(t, gridTestReal)
	for _, g := range append([]grid{gridTestReal, {1, 1, 2, 1}, {1638, 1638, 1310, 256}}, gridTestSmall...) {
		if trees, err := newTrees(b, l, g); trees == nil || err != nil {
			t.Errorf("newTrees with %+v = %v, %v, want a *Trees and nil (ADR 0064 §13, The seam)", g, trees, err)
		}
	}
	for _, l := range []Layout{l, InodeFileLayout()} {
		if trees, err := New(b, l); trees == nil || err != nil {
			t.Errorf("New = %v, %v, want a *Trees and nil (ADR 0064 §10)", trees, err)
		}
	}
}

// TestNewSetsTheGrid covers ADR 0064, The test surface: New uses the real grid,
// and newTrees the one that it is given, whatever the layout holds.
func TestNewSetsTheGrid(t *testing.T) {
	real := gridTestDataCut(t, 4096, gridTestReal)
	s := gridTestSet(t, real, gridTestSlots(real, 9*4096, gridTestFrom(0, 9)...))
	if len(s.tree.nodes) != 1 {
		t.Fatalf("9 slots give %d nodes on the real grid, want 1 (ADR 0064 §2)", len(s.tree.nodes))
	}

	trees, err := New(s.blocks, gridTestLayout(t, gridTestSmall[0]))
	if err != nil {
		t.Fatalf("New with a layout of a small grid = %v, want nil (ADR 0064, The test surface)", err)
	}
	s.trees = trees
	s.quick(t, "New with a layout of a small grid", 0, s.file.size)

	trees, err = newTrees(s.blocks, real.layout, gridTestSmall[0])
	if err != nil {
		t.Fatalf("newTrees with a layout of the real grid = %v, want nil (ADR 0064, The test surface)", err)
	}
	b := gridTestBuffers(gridTestRange{0, 1})
	err = trees.ReadAt(context.Background(), s.root, b.parts)
	gridTestWantMalformed(t, "9 entries with a leafMax of 3", err, s.tree.nodes[0].ref, RuleCount)
}

// TestReadEveryEdge covers ADR 0064 §13, test 9, on the small grids.
func TestReadEveryEdge(t *testing.T) {
	const size = 12*4096 + 100
	for _, g := range gridTestSmall {
		c := gridTestDataCut(t, 4096, g)
		for _, tc := range []struct {
			name string
			data []uint64
		}{
			{"all", gridTestFrom(0, 13)},
			{"0, 1, 2 and 11", []uint64{0, 1, 2, 11}},
			{"every second", []uint64{0, 2, 4, 6, 8, 10, 12}},
			{"only 7", []uint64{7}},
			{"all but the first 4", gridTestFrom(4, 13)},
			{"all but the last 4", gridTestFrom(0, 9)},
		} {
			t.Run(fmt.Sprintf("%+v %s", g, tc.name), func(t *testing.T) {
				s := gridTestSet(t, c, gridTestSlots(c, size, tc.data...))
				s.pairs(t, tc.name, gridTestPoints(size, 4096), size)
			})
		}
	}
}

// TestReadEveryEdgeOfTheInodeFile covers ADR 0064 §13, test 9, with
// InodeFileLayout. The ranges are those that begin and end around one edge, or
// around two that are next to each other.
func TestReadEveryEdgeOfTheInodeFile(t *testing.T) {
	const size = 4*65536 + 100
	c := gridTestInodeCut(gridTestSmall[0])
	for _, data := range [][]uint64{{0, 1, 2, 3, 4}, {0, 3}} {
		t.Run(fmt.Sprint(data), func(t *testing.T) {
			s := gridTestSet(t, c, gridTestSlots(c, size, data...))
			s.pairs(t, "the inode file", gridTestPoints(size, 65536), 65536+2)
			s.quick(t, "the whole inode file", 0, size)
		})
	}
}

// TestReadAcrossTheRealNodes covers ADR 0064 §13, test 9, on the real grid: T9
// around the edge of its two nodes.
func TestReadAcrossTheRealNodes(t *testing.T) {
	const edge = 6709248
	c := gridTestDataCut(t, 4096, gridTestReal)
	s := gridTestSet(t, c, gridTestT9(c))
	for _, before := range []uint64{0, 1, 4095, 4096, 4097} {
		for _, after := range []uint64{0, 1, 4095, 4096} {
			s.quick(t, "T9", edge-before, edge+after)
		}
	}
}

// TestReadWithoutNodes covers ADR 0064 §13, test 9, and §5: files that have no
// node. A hole and inline bytes need no fetch.
func TestReadWithoutNodes(t *testing.T) {
	c := gridTestDataCut(t, 4096, gridTestReal)
	for _, tc := range []struct {
		name    string
		size    uint64
		data    []uint64
		fetches int
	}{
		{"a chunk of 109 bytes", 109, []uint64{0}, 1},
		{"a chunk of 4096 bytes", 4096, []uint64{0}, 1},
		{"1 inline byte", 1, []uint64{0}, 0},
		{"108 inline bytes", 108, []uint64{0}, 0},
		{"108 inline zeros", 108, nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := gridTestSet(t, c, gridTestSlots(c, tc.size, tc.data...))
			points := append(gridTestPoints(tc.size, 4096), tc.size/2, tc.size-1)
			s.pairs(t, tc.name, points, tc.size)
			s.quick(t, tc.name, 0, tc.size)
			if n := len(s.blocks.fetches()); n != tc.fetches {
				t.Errorf("a read of all makes %d fetches, want %d (ADR 0064 §5)", n, tc.fetches)
			}
		})
	}

	const tib uint64 = 1 << 40
	s := gridTestByHand(t, c, gridTestNewBlocks(t), gridTestSlots(c, tib), Root{Size: tib})
	for _, r := range []gridTestRange{{0, 5000}, {tib/2 - 1, 4098}, {tib - 5000, 5000}, {tib - 1, 1}, {tib, 0}} {
		s.quick(t, "a hole of 1 TiB", r.off, r.off+r.n)
		if n := len(s.blocks.fetches()); n != 0 {
			t.Errorf("a read of %d bytes at %d of a hole makes %d fetches, want none (ADR 0064 §5)", r.n, r.off, n)
		}
	}
}

// gridTestRandom makes trees that are not on the grid.
type gridTestRandom struct {
	t       *testing.T
	r       *rand.Rand
	cut     gridTestCut
	b       *gridTestBlocks
	content []byte

	// edges is where each entry of each node begins.
	edges []uint64
}

// node makes a node of level with everything under it, in the order of the file.
// If last is true, it reaches the end of the file.
func (h *gridTestRandom) node(level int, last bool) Entry {
	most := 8
	if level > 0 {
		most = 4
	}
	n := 1 + h.r.IntN(most)
	var entries []Entry
	hole := false
	for i := range n {
		h.edges = append(h.edges, uint64(len(h.content)))
		ends := last && i == n-1
		least := 4096
		if ends {
			least = 1
		}
		hole = n > 1 && !hole && h.r.IntN(3) == 0
		switch {
		case hole:
			span := least + h.r.IntN(20000)
			h.content = append(h.content, make([]byte, span)...)
			entries = append(entries, Entry{Span: uint64(span)})
		case level == 0:
			p := gridTestBytes(h.r.Uint64(), least+h.r.IntN(int(h.cut.slot)-least+1))
			h.content = append(h.content, p...)
			entries = append(entries, gridTestLeaf(h.b, h.cut.leaf, p))
		default:
			entries = append(entries, h.node(level-1, ends))
		}
	}
	return gridTestNode(h.t, h.cut.grid, h.b, level, entries...)
}

// TestReadTreesOffTheGrid covers ADR 0064 §13, test 10: leaves and holes of
// random lengths.
func TestReadTreesOffTheGrid(t *testing.T) {
	const seed = 64010
	c := gridTestDataCut(t, 16384, gridTestSmall[2])
	r := rand.New(rand.NewPCG(seed, 0))
	for i := range 30 {
		h := &gridTestRandom{t: t, r: r, cut: c, b: gridTestNewBlocks(t)}
		level := i % 4
		top := h.node(level, true)
		size := top.Span
		if size <= InlineSize {
			// Such a file is inline, so CheckRoot refuses a tree of it.
			continue
		}
		what := fmt.Sprintf("seed %d, tree %d of %d levels", seed, i, level+1)
		s := gridTestByHand(t, c, h.b, gridTestFlat(c, h.content), gridTestRoot(level, top))
		right := s.quick(t, what, 0, size)

		var points []uint64
		for _, e := range append(h.edges, size) {
			from, to := e-min(e, 1), min(e+1, size)
			points = append(points, from, e, to)
			right = right && s.quick(t, what, from, to) && s.quick(t, what, from, e) && s.quick(t, what, e, to)
		}
		for range 20 {
			from, to := points[r.IntN(len(points))], points[r.IntN(len(points))]
			right = right && s.quick(t, what, min(from, to), max(from, to))
		}
		if !right {
			return
		}
	}
}

// TestReadTreesWithMoreLevels covers ADR 0064 §5 and §13, test 10: a tree can
// have more levels than its size needs.
func TestReadTreesWithMoreLevels(t *testing.T) {
	small := gridTestDataCut(t, 4096, gridTestReal)
	large := gridTestDataCut(t, 16384, gridTestReal)
	inode := gridTestInodeCut(gridTestReal)
	for _, tc := range []struct {
		name string
		cut  gridTestCut
		hole int
		leaf int
	}{
		{"a leaf of 1000 bytes", small, 0, 1000},
		{"a hole and a leaf of 5000 bytes", large, 5000, 5000},
		{"a leaf of 100 bytes of the inode file", inode, 0, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := gridTestNewBlocks(t)
			p := gridTestBytes(1, tc.leaf)
			var entries []Entry
			if tc.hole > 0 {
				entries = append(entries, Entry{Span: uint64(tc.hole)})
			}
			entries = append(entries, gridTestLeaf(b, tc.cut.leaf, p))
			root := gridTestRoot(0, gridTestNode(t, tc.cut.grid, b, 0, entries...))
			s := gridTestByHand(t, tc.cut, b, gridTestFlat(tc.cut, append(make([]byte, tc.hole), p...)), root)
			hole, size := uint64(tc.hole), root.Size
			s.pairs(t, tc.name, []uint64{0, 1, hole, hole + 1, size - 50, size - 1, size}, size)
		})
	}
}

// TestReadOverwritesHoles covers ADR 0064 §13, test 11: every byte of a hole
// becomes 0, whatever was in P.
func TestReadOverwritesHoles(t *testing.T) {
	c := gridTestDataCut(t, 4096, gridTestSmall[0])
	for _, tc := range []struct {
		name  string
		slots uint64
		data  []uint64
		first uint64
		end   uint64
	}{
		{"at the front", 12, gridTestFrom(4, 12), 0, 4},
		{"inside a node", 3, []uint64{0, 2}, 1, 2},
		{"over whole nodes", 24, []uint64{0, 1, 2, 21, 22, 23}, 3, 21},
		{"at the end", 12, gridTestFrom(0, 4), 4, 12},
		{"the whole file", 12, nil, 0, 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := gridTestSet(t, c, gridTestSlots(c, tc.slots*4096, tc.data...))
			from, to := tc.first*4096, tc.end*4096
			for _, r := range []gridTestRange{{from, to - from}, {from, 1}, {to - 1, 1}, {from + 100, 3000}} {
				s.blocks.clear()
				b := gridTestBuffers(r)
				err := s.trees.ReadAt(context.Background(), s.root, b.parts)
				if err != nil {
					t.Fatalf("ReadAt of %d bytes at %d = %v, want nil (ADR 0064 §5)", r.n, r.off, err)
				}
				if !gridTestZero(b.parts[0].P) {
					t.Errorf("%d bytes at %d of a hole are not all 0 (ADR 0064 §4, §13 test 11)", r.n, r.off)
				}
				s.right(t, tc.name, gridTestOutcome{end: gridTestReturned, err: err}, b)
			}
			s.quick(t, "all, with the data around the hole", 0, s.file.size)
		})
	}
}

// TestReadFetches covers ADR 0064 §5 and §13, test 12: exactly the fetches that
// a read needs. The file has 12 full slots on the grid of threes. Its nodes are
// the top, two of level 1, and four of level 0 with 3 slots each.
func TestReadFetches(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	s := gridTestSet(t, c, gridTestSlots(c, 12*slot, gridTestFrom(0, 12)...))
	if len(s.tree.nodes) != 7 {
		t.Fatalf("the tree has %d nodes, want 7 (ADR 0064 §2)", len(s.tree.nodes))
	}
	const top, a, b, a0, a1, a2, a3 = 0, 1, 2, 3, 4, 5, 6
	for _, tc := range []struct {
		name   string
		ranges []gridTestRange
		nodes  []int
		leaves []uint64
	}{
		{"all", []gridTestRange{{0, 12 * slot}}, []int{top, a, b, a0, a1, a2, a3}, gridTestFrom(0, 12)},
		{"2 bytes over the middle", []gridTestRange{{6*slot - 1, 2}}, []int{top, a, b, a1, a2}, []uint64{5, 6}},
		{"1 byte at 0", []gridTestRange{{0, 1}}, []int{top, a, a0}, []uint64{0}},
		{"two parts in slot 0", []gridTestRange{{0, 1}, {10, 5}}, []int{top, a, a0}, []uint64{0}},
		{"parts in slots 0 and 11", []gridTestRange{{5, 7}, {11 * slot, 9}}, []int{top, a, b, a0, a3}, []uint64{0, 11}},
		{"an empty part", []gridTestRange{{0, 1}, {7 * slot, 0}}, []int{top, a, a0}, []uint64{0}},
		{"only empty parts", []gridTestRange{{0, 0}, {slot + 1, 0}, {12 * slot, 0}}, nil, nil},
		{"no parts", nil, nil, nil},
	} {
		s.gives(t, tc.name, tc.ranges...)
		gridTestFetched(t, tc.name, s.blocks, s.node(tc.nodes...), s.leaf(tc.leaves...))
	}

	for _, parts := range [][]Part{nil, {}} {
		s.blocks.clear()
		o := gridTestRead(t, context.Background(), s.blocks, s.trees, s.root, parts)
		if o.end != gridTestReturned || o.err != nil {
			t.Errorf("without parts ReadAt %s with %v, want it to return nil (ADR 0064 §10)", o.end, o.err)
		}
		if n := s.blocks.named(); n != 0 {
			t.Errorf("without parts ReadAt called Name %d times, want never (ADR 0064, The test surface)", n)
		}
		gridTestFetched(t, "without parts", s.blocks, nil, nil)
	}
}

// TestReadFetchesOfHoles covers ADR 0064 §13, test 12: no fetch for what a hole
// entry covers.
func TestReadFetchesOfHoles(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	s := gridTestSet(t, c, gridTestSlots(c, 12*slot, 0, 1, 2, 11))
	if len(s.tree.nodes) != 3 {
		t.Fatalf("the tree has %d nodes, want 3 (ADR 0064 §2)", len(s.tree.nodes))
	}
	s.gives(t, "slots 3 to 5", gridTestRange{3 * slot, 3 * slot})
	gridTestFetched(t, "slots 3 to 5", s.blocks, s.node(0), nil)
	s.gives(t, "slot 7", gridTestRange{7 * slot, slot})
	gridTestFetched(t, "slot 7", s.blocks, s.node(0, 2), nil)
}

// TestReadFetchesEachPlace covers ADR 0064 §5 and §13, test 12: two places with
// one name are two fetches. All chunks of T9 are equal.
func TestReadFetchesEachPlace(t *testing.T) {
	c := gridTestDataCut(t, 4096, gridTestReal)
	s := gridTestSet(t, c, gridTestT9(c))
	s.gives(t, "T9", gridTestRange{6709247, 2})
	gridTestFetched(t, "T9", s.blocks, s.node(0, 1, 2), s.leaf(1637, 1638))
}

// TestReadFetchesWithoutNodes covers ADR 0064 §13, test 12, and the kinds: a
// chunk is one fetch, and a hole and inline bytes are none.
func TestReadFetchesWithoutNodes(t *testing.T) {
	data := gridTestDataCut(t, 4096, gridTestReal)
	inode := gridTestInodeCut(gridTestReal)

	s := gridTestSet(t, data, gridTestSlots(data, 4096, 0))
	s.gives(t, "a chunk", gridTestRange{0, 4096})
	gridTestFetched(t, "a chunk", s.blocks, nil, s.leaf(0))

	s = gridTestSet(t, data, gridTestSlots(data, 8192))
	s.gives(t, "a hole", gridTestRange{0, 8192})
	gridTestFetched(t, "a hole", s.blocks, nil, nil)

	s = gridTestSet(t, data, gridTestSlots(data, 100, 0))
	s.gives(t, "an inline file", gridTestRange{0, 100})
	gridTestFetched(t, "an inline file", s.blocks, nil, nil)

	s = gridTestSet(t, inode, gridTestSlots(inode, 100, 0))
	s.gives(t, "an inode file of one block", gridTestRange{0, 100})
	gridTestFetched(t, "an inode file of one block", s.blocks, nil, s.leaf(0))

	s = gridTestSet(t, inode, gridTestSlots(inode, 2*65536, 0, 1))
	s.gives(t, "an inode file of two blocks", gridTestRange{0, 2 * 65536})
	gridTestFetched(t, "an inode file of two blocks", s.blocks, s.node(0), s.leaf(0, 1))
	for _, f := range s.blocks.fetches() {
		if f.ref.Kind != seal.KindIndirect && f.ref.Kind != seal.KindInodeFile {
			t.Errorf("a fetch of the inode file has the kind %v (ADR 0064, The test surface)", f.ref.Kind)
		}
	}
}

// TestReadIgnoresAFalseUsed covers ADR 0064 §5: ReadAt does not compare the used
// of the root with the top node.
func TestReadIgnoresAFalseUsed(t *testing.T) {
	c := gridTestDataCut(t, 4096, gridTestSmall[0])
	s := gridTestSet(t, c, gridTestSlots(c, 12*4096, 0, 1, 2, 11))
	true4 := s.root.Used
	for _, used := range []uint64{1, true4 - 1, true4 + 1, s.root.Size} {
		s.root.Used = used
		s.gives(t, fmt.Sprintf("a used of %d in place of %d", used, true4), gridTestRange{0, s.root.Size})
	}
}
