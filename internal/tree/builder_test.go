package tree

// The content model and the canonical builder of ADR 0064 §13, with the builder's
// own tests. The builder follows §2 and nothing else. The helpers for trees that
// are made by hand are here too.

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"strings"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
)

// gridTestCut is what the tests know of a layout.
type gridTestCut struct {
	layout Layout
	slot   uint64
	leaf   seal.Kind
	inline bool
	grid   grid
}

// gridTestDataCut is DataLayout(maxChunk) with the grid g.
func gridTestDataCut(t testing.TB, maxChunk uint32, g grid) gridTestCut {
	t.Helper()
	l, err := DataLayout(maxChunk)
	if err != nil {
		t.Fatalf("DataLayout(%d) = %v, want a layout (ADR 0064 §10)", maxChunk, err)
	}
	l.grid = g
	return gridTestCut{layout: l, slot: uint64(maxChunk), leaf: seal.KindData, inline: true, grid: g}
}

// gridTestInodeCut is InodeFileLayout with the grid g.
func gridTestInodeCut(g grid) gridTestCut {
	l := InodeFileLayout()
	l.grid = g
	return gridTestCut{layout: l, slot: 65536, leaf: seal.KindInodeFile, grid: g}
}

// gridTestFile is the content of a file. slot gives the bytes of slot i, cut to
// the file, or nil for zeros. Nobody may change them.
type gridTestFile struct {
	size    uint64
	slotLen uint64
	slot    func(i uint64) []byte
}

func (f gridTestFile) slots() uint64 {
	return (f.size + f.slotLen - 1) / f.slotLen
}

// fill writes the bytes of the file from off into p.
func (f gridTestFile) fill(p []byte, off uint64) {
	clear(p)
	for len(p) > 0 {
		in := off % f.slotLen
		n := min(uint64(len(p)), f.slotLen-in)
		if s := f.slot(off / f.slotLen); s != nil {
			copy(p[:n], s[in:])
		}
		p = p[n:]
		off += n
	}
}

// gridTestBytes are n bytes, none of them zero. Another id gives other bytes.
func gridTestBytes(id uint64, n int) []byte {
	r := rand.New(rand.NewPCG(id, 64))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(1 + r.IntN(255))
	}
	return b
}

// gridTestPat is pat(n) of ADR 0062 §14.
func gridTestPat(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

// gridTestSlots is a file of size bytes with data in the slots that data names.
// Each of them has other bytes, none of them zero.
func gridTestSlots(c gridTestCut, size uint64, data ...uint64) gridTestFile {
	slots := make(map[uint64][]byte, len(data))
	for _, i := range data {
		slots[i] = gridTestBytes(i, int(min(c.slot, size-i*c.slot)))
	}
	return gridTestFile{size: size, slotLen: c.slot, slot: func(i uint64) []byte { return slots[i] }}
}

// gridTestSame is a file of n full slots. Those with data all have pat(slot).
func gridTestSame(c gridTestCut, n uint64, data func(i uint64) bool) gridTestFile {
	pat := gridTestPat(int(c.slot))
	return gridTestFile{size: n * c.slot, slotLen: c.slot, slot: func(i uint64) []byte {
		if data(i) {
			return pat
		}
		return nil
	}}
}

// gridTestFlat is the file with this content.
func gridTestFlat(c gridTestCut, content []byte) gridTestFile {
	size := uint64(len(content))
	return gridTestFile{size: size, slotLen: c.slot, slot: func(i uint64) []byte {
		return content[i*c.slot : min((i+1)*c.slot, size)]
	}}
}

// gridTestFrom are the numbers from first to end - 1.
func gridTestFrom(first, end uint64) []uint64 {
	var n []uint64
	for i := first; i < end; i++ {
		n = append(n, i)
	}
	return n
}

// gridTestT9 and gridTestT10 are the files T9 and T10 of ADR 0064 §13.
func gridTestT9(c gridTestCut) gridTestFile {
	return gridTestSame(c, 1639, func(uint64) bool { return true })
}

func gridTestT10(c gridTestCut) gridTestFile {
	return gridTestSame(c, 6552, func(i uint64) bool { return i < 1638 || i == 6551 })
}

// gridTestMade is a node that the builder made.
type gridTestMade struct {
	level     int
	off       uint64
	span      uint64
	ref       block.Ref
	shape     Shape
	entries   []Entry
	plaintext []byte
}

// gridTestStored is a block that a tree needs in the bucket.
type gridTestStored struct {
	ref       block.Ref
	plaintext []byte
}

// gridTestTree is what the builder returns. nodes are from the top level down,
// and in the order of the file in each level. blocks has the children first, and
// each Ref once.
type gridTestTree struct {
	root   Root
	nodes  []gridTestMade
	blocks []gridTestStored
}

// put puts every block of the tree into b.
func (tr gridTestTree) put(b *gridTestBlocks) {
	for _, s := range tr.blocks {
		b.put(s.ref, s.plaintext)
	}
}

// gridTestChild is a leaf or a stored cell, as an entry names it.
type gridTestChild struct {
	name  seal.Name
	shape Shape
}

// gridTestUnit is one slot with data, one stored cell, or one longest run of
// holes: the slots from first to end - 1. For holes, child is nil.
type gridTestUnit struct {
	first uint64
	end   uint64
	child *gridTestChild
}

// gridTestAddHole adds the holes from first to end - 1. A run that they continue
// becomes longer.
func gridTestAddHole(units []gridTestUnit, first, end uint64) []gridTestUnit {
	if n := len(units); n > 0 && units[n-1].child == nil {
		units[n-1].end = end
		return units
	}
	return append(units, gridTestUnit{first: first, end: end})
}

func gridTestZero(p []byte) bool {
	for _, b := range p {
		if b != 0 {
			return false
		}
	}
	return true
}

// gridTestSpan is the sum of the spans of entries.
func gridTestSpan(entries []Entry) uint64 {
	var sum uint64
	for _, e := range entries {
		sum += e.Span
	}
	return sum
}

// gridTestShape is what a parent's entry says of a node of entries (ADR 0064 §1).
func gridTestShape(level int, entries []Entry) Shape {
	hole := func(e Entry) bool { return e.Name == seal.Name{} }
	s := Shape{Entries: len(entries), HoleFirst: hole(entries[0]), HoleLast: hole(entries[len(entries)-1])}
	for _, e := range entries {
		switch {
		case level > 0:
			s.Used += e.Child.Used
		case !hole(e):
			s.Used += e.Span
		}
	}
	return s
}

// gridTestBuild is the canonical builder: the one tree of f by ADR 0064 §2, from Ω
// down by halves. Of names it calls only Name.
func gridTestBuild(t testing.TB, c gridTestCut, names Blocks, f gridTestFile) gridTestTree {
	t.Helper()
	tr := gridTestTree{root: Root{Size: f.size}}
	if f.size == 0 {
		return tr
	}
	if c.inline && f.size <= 148 {
		tr.root.Used = f.size
		copy(tr.root.Inline[:], f.slot(0))
		return tr
	}

	seen := make(map[block.Ref]bool)
	store := func(k seal.Kind, p []byte) block.Ref {
		ref, err := names.Name(k, p)
		if err != nil {
			t.Fatalf("Name of a block of %d bytes = %v, want nil", len(p), err)
		}
		if !seen[ref] {
			seen[ref] = true
			tr.blocks = append(tr.blocks, gridTestStored{ref: ref, plaintext: p})
		}
		return ref
	}

	// The slots.
	n := f.slots()
	var units []gridTestUnit
	var last []byte
	var leaf *gridTestChild
	for i := uint64(0); i < n; i++ {
		p := f.slot(i)
		if gridTestZero(p) {
			units = gridTestAddHole(units, i, i+1)
			continue
		}
		if len(p) != len(last) || &p[0] != &last[0] {
			leaf = &gridTestChild{name: store(c.leaf, p).Name}
			last = p
		}
		units = append(units, gridTestUnit{first: i, end: i + 1, child: leaf})
	}
	if leaf == nil {
		return tr
	}
	if n == 1 {
		tr.root.Used = f.size
		tr.root.Name = leaf.name
		return tr
	}

	// The levels.
	base := uint64(c.grid.base)
	omega := base
	for omega < n {
		omega *= 2
	}
	var levels [][]gridTestMade
	for level := 0; ; level++ {
		limit := c.grid.leafMax
		if level > 0 {
			limit = c.grid.upperMax
		}
		top := len(units) <= limit
		var made []gridTestMade
		var above []gridTestUnit

		var cells func(units []gridTestUnit, first, length uint64)
		cells = func(units []gridTestUnit, first, length uint64) {
			if first >= n {
				return
			}
			end := min(first+length, n)
			lo := sort.Search(len(units), func(i int) bool { return units[i].end > first })
			hi := sort.Search(len(units), func(i int) bool { return units[i].first >= end })
			units = units[lo:hi]
			if len(units) > limit {
				if length == base {
					t.Fatalf("the shortest range has %d entries at level %d, and the grid is %+v", len(units), level, c.grid)
				}
				cells(units, first, length/2)
				cells(units, first+length/2, length/2)
				return
			}
			if len(units) == 1 && units[0].child == nil {
				above = gridTestAddHole(above, first, end)
				return
			}
			entries := make([]Entry, len(units))
			for i, u := range units {
				from, to := max(u.first, first), min(u.end, end)
				entries[i].Span = min(to*c.slot, f.size) - from*c.slot
				if u.child != nil {
					entries[i].Name = u.child.name
					entries[i].Child = u.child.shape
				}
			}
			p, err := c.grid.encodeNode(level, entries)
			if err != nil {
				t.Fatalf("%+v.encodeNode of %d entries at level %d = %v, want nil (ADR 0064 §2)", c.grid, len(entries), level, err)
			}
			m := gridTestMade{level: level, off: first * c.slot, span: gridTestSpan(entries), entries: entries, plaintext: p}
			m.ref = store(seal.KindIndirect, p)
			m.shape = gridTestShape(level, entries)
			made = append(made, m)
			above = append(above, gridTestUnit{first: first, end: end, child: &gridTestChild{name: m.ref.Name, shape: m.shape}})
		}
		cells(units, 0, omega)
		levels = append(levels, made)
		if top {
			break
		}
		units = above
	}

	for _, made := range slices.Backward(levels) {
		tr.nodes = append(tr.nodes, made...)
	}
	tr.root.Depth = uint32(len(levels))
	tr.root.Used = tr.nodes[0].shape.Used
	tr.root.Name = tr.nodes[0].ref.Name
	return tr
}

// gridTestLeaf puts a leaf into b, and returns the entry for it.
func gridTestLeaf(b *gridTestBlocks, k seal.Kind, p []byte) Entry {
	return Entry{Name: b.add(k, p).Name, Span: uint64(len(p))}
}

// gridTestNode puts a node that a test made by hand into b, and returns the
// parent's entry for it.
func gridTestNode(t testing.TB, g grid, b *gridTestBlocks, level int, entries ...Entry) Entry {
	t.Helper()
	p, err := g.encodeNode(level, entries)
	if err != nil {
		t.Fatalf("%+v.encodeNode of %d entries at level %d = %v, want nil (ADR 0064 §13)", g, len(entries), level, err)
	}
	return Entry{Name: b.add(seal.KindIndirect, p).Name, Span: gridTestSpan(entries), Child: gridTestShape(level, entries)}
}

// gridTestRoot is the root of a tree whose top node is of level, and has the
// entry top.
func gridTestRoot(level int, top Entry) Root {
	return Root{Size: top.Span, Used: top.Child.Used, Depth: uint32(level) + 1, Name: top.Name}
}

// gridTestText writes the entries of a node, with one slot as the unit: d3 is
// three full slots with data, h2 is a hole of two slots, and n(6,1,2,first) is a
// node with its span, its used, its number of entries and its ends that are
// holes.
func gridTestText(c gridTestCut, m gridTestMade) string {
	slots := func(n uint64) string {
		if n%c.slot != 0 {
			return fmt.Sprintf("%d bytes", n)
		}
		return fmt.Sprint(n / c.slot)
	}
	var words []string
	leaves := 0
	flush := func() {
		if leaves > 0 {
			words = append(words, fmt.Sprintf("d%d", leaves))
		}
		leaves = 0
	}
	for _, e := range m.entries {
		if e.Name != (seal.Name{}) && m.level == 0 && e.Span == c.slot {
			leaves++
			continue
		}
		flush()
		switch {
		case e.Name == seal.Name{}:
			words = append(words, "h"+slots(e.Span))
		case m.level == 0:
			words = append(words, fmt.Sprintf("d(%d bytes)", e.Span))
		default:
			ends := "none"
			switch {
			case e.Child.HoleFirst && e.Child.HoleLast:
				ends = "both"
			case e.Child.HoleFirst:
				ends = "first"
			case e.Child.HoleLast:
				ends = "last"
			}
			words = append(words, fmt.Sprintf("n(%s,%s,%d,%s)", slots(e.Span), slots(e.Child.Used), e.Child.Entries, ends))
		}
	}
	flush()
	return strings.Join(words, " ")
}

// TestBuilderTrees covers ADR 0064 §13, The canonical builder: trees that were
// worked out by hand from §2. want has each node, from the top level down and in
// the order of the file.
func TestBuilderTrees(t *testing.T) {
	threes, fours, eights := gridTestSmall[0], gridTestSmall[1], gridTestSmall[2]
	for _, tc := range []struct {
		name  string
		grid  grid
		slots uint64
		data  []uint64
		depth uint32
		want  []string
	}{
		{"the example of §2", threes, 12, []uint64{0, 1, 2, 11}, 2, []string{
			"n(3,3,3,none) h3 n(6,1,2,first)", "d3", "h5 d1"}},
		{"5 slots", threes, 5, []uint64{0}, 1, []string{"d1 h4"}},
		{"8 slots", threes, 8, []uint64{0}, 1, []string{"d1 h7"}},
		{"both ends", threes, 12, []uint64{0, 11}, 1, []string{"d1 h10 d1"}},
		{"a hole of one cell", threes, 12, []uint64{0, 9, 10, 11}, 2, []string{
			"n(6,1,2,last) h3 n(3,3,3,none)", "d1 h5", "d3"}},
		{"a node of one entry", threes, 24, []uint64{0, 6, 9, 23}, 3, []string{
			"n(12,3,3,none) n(12,1,1,none)",
			"n(6,1,2,last) n(3,1,2,last) n(3,1,2,last)", "n(12,1,2,first)",
			"d1 h5", "d1 h2", "d1 h2", "h11 d1"}},
		{"full, threes", threes, 12, gridTestFrom(0, 12), 3, []string{
			"n(6,6,2,none) n(6,6,2,none)",
			"n(3,3,3,none) n(3,3,3,none)", "n(3,3,3,none) n(3,3,3,none)",
			"d3", "d3", "d3", "d3"}},
		{"full, fours", fours, 12, gridTestFrom(0, 12), 2, []string{
			"n(4,4,4,none) n(4,4,4,none) n(4,4,4,none)", "d4", "d4", "d4"}},
		{"full, eights", eights, 12, gridTestFrom(0, 12), 2, []string{
			"n(8,8,8,none) n(4,4,4,none)", "d8", "d4"}},
		{"T4", gridTestReal, 3, []uint64{0, 2}, 1, []string{"d1 h1 d1"}},
		{"T5", gridTestReal, 1639, []uint64{1638}, 1, []string{"h1638 d1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := gridTestDataCut(t, 4096, tc.grid)
			b := gridTestNewBlocks(t)
			tr := gridTestBuild(t, c, b, gridTestSlots(c, tc.slots*4096, tc.data...))
			gridTestSound(t, c, tr, tc.slots*4096, uint64(len(tc.data))*4096, tc.depth, tc.want)
			if want := len(tc.data) + len(tc.want); len(tr.blocks) != want {
				t.Errorf("the list has %d blocks, want %d: no two are equal here (ADR 0064 §13)", len(tr.blocks), want)
			}
		})
	}
}

// TestBuilderT9AndT10 covers ADR 0064 §13: T9 and T10, whose chunks are all
// equal. Each has 4 different blocks.
func TestBuilderT9AndT10(t *testing.T) {
	c := gridTestDataCut(t, 4096, gridTestReal)
	for _, tc := range []struct {
		name string
		file gridTestFile
		size uint64
		want []string
	}{
		{"T9", gridTestT9(c), 6713344, []string{"n(1638,1638,1638,none) n(1,1,1,none)", "d1638", "d1"}},
		{"T10", gridTestT10(c), 26836992, []string{"n(1638,1638,1638,none) h1638 n(3276,1,2,first)", "d1638", "h3275 d1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := gridTestBuild(t, c, gridTestNewBlocks(t), tc.file)
			gridTestSound(t, c, tr, tc.size, 6713344, 2, tc.want)
			if len(tr.blocks) != 4 {
				t.Errorf("the list has %d blocks, want 4 (ADR 0064 §13)", len(tr.blocks))
			}
		})
	}
}

// gridTestSound checks a built tree against what was worked out by hand, and
// that its parts agree with each other.
func gridTestSound(t *testing.T, c gridTestCut, tr gridTestTree, size, used uint64, depth uint32, want []string) {
	t.Helper()
	var got []string
	made := make(map[block.Ref]gridTestMade)
	for _, m := range tr.nodes {
		got = append(got, gridTestText(c, m))
		made[m.ref] = m
		if m.ref != gridTestRef(seal.KindIndirect, m.plaintext) {
			t.Errorf("the node at %d of level %d has the Ref %v, which is not that of its plaintext", m.off, m.level, m.ref)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("the nodes are\n%q, want\n%q (ADR 0064 §2)", got, want)
	}
	if len(tr.nodes) == 0 {
		return
	}
	root := Root{Size: size, Used: used, Depth: depth, Name: tr.nodes[0].ref.Name}
	if tr.root != root {
		t.Errorf("the root is %+v, want %+v (ADR 0064 §1, §2)", tr.root, root)
	}
	if err := c.layout.CheckRoot(tr.root); err != nil {
		t.Errorf("CheckRoot of the built root = %v, want nil (ADR 0064 §8)", err)
	}

	// Each named entry of a node is the next node of the level below, at its place.
	next := 1
	for _, m := range tr.nodes {
		off := m.off
		for _, e := range m.entries {
			if m.level > 0 && e.Name != (seal.Name{}) {
				if next >= len(tr.nodes) {
					t.Fatalf("a node of level %d names more children than there are nodes", m.level)
				}
				child := tr.nodes[next]
				next++
				if child.level != m.level-1 || child.off != off || child.span != e.Span || child.shape != e.Child ||
					child.ref.Name != e.Name {
					t.Errorf("the entry at %d of level %d is %+v, and its node is at %d of level %d with span %d and shape %+v", off,
						m.level, e, child.off, child.level, child.span, child.shape)
				}
			}
			off += e.Span
		}
	}
	if next != len(tr.nodes) {
		t.Errorf("the entries name %d nodes with the top, want all %d", next, len(tr.nodes))
	}

	// The list.
	seen := make(map[block.Ref]bool)
	for _, s := range tr.blocks {
		if seen[s.ref] {
			t.Errorf("the block %v is twice in the list, want once (ADR 0064 §13)", s.ref)
		}
		seen[s.ref] = true
		if s.ref != gridTestRef(s.ref.Kind, s.plaintext) {
			t.Errorf("the block %v of the list has another name than its plaintext", s.ref)
		}
		if s.ref.Kind != seal.KindIndirect {
			continue
		}
		m := made[s.ref]
		kind := c.leaf
		if m.level > 0 {
			kind = seal.KindIndirect
		}
		for _, e := range m.entries {
			if e.Name != (seal.Name{}) && !seen[block.Ref{Kind: kind, Name: e.Name}] {
				t.Errorf("the node %v stands before a child in the list, want the children first (ADR 0064 §13)", s.ref)
				break
			}
		}
	}
	for ref := range made {
		if !seen[ref] {
			t.Errorf("the node %v is not in the list (ADR 0064 §13)", ref)
		}
	}
}

// TestBuilderRoots covers ADR 0064 §1 and §2: the roots of files without a node.
func TestBuilderRoots(t *testing.T) {
	data := gridTestDataCut(t, 4096, gridTestReal)
	inode := gridTestInodeCut(gridTestReal)
	zeros := func(c gridTestCut, size uint64) gridTestFile { return gridTestSlots(c, size) }
	for _, tc := range []struct {
		name   string
		cut    gridTestCut
		file   gridTestFile
		used   uint64
		chunk  bool
		inline bool
	}{
		{"empty", data, zeros(data, 0), 0, false, false},
		{"1 byte", data, gridTestSlots(data, 1, 0), 1, false, true},
		{"148 bytes", data, gridTestSlots(data, 148, 0), 148, false, true},
		{"148 zeros", data, zeros(data, 148), 148, false, true},
		{"149 bytes", data, gridTestSlots(data, 149, 0), 149, true, false},
		{"149 zeros", data, zeros(data, 149), 0, false, false},
		{"149 zeros that are written", data, gridTestFlat(data, make([]byte, 149)), 0, false, false},
		{"one slot", data, gridTestSlots(data, 4096, 0), 4096, true, false},
		{"three slots of zeros", data, zeros(data, 12288), 0, false, false},
		{"the empty inode file", inode, zeros(inode, 0), 0, false, false},
		{"an inode file of 1 byte", inode, gridTestSlots(inode, 1, 0), 1, true, false},
		{"an inode file of 100 zeros", inode, zeros(inode, 100), 0, false, false},
	} {
		want := Root{Size: tc.file.size, Used: tc.used}
		var blocks []gridTestStored
		if tc.inline {
			copy(want.Inline[:], tc.file.slot(0))
		}
		if tc.chunk {
			p := tc.file.slot(0)
			blocks = []gridTestStored{{ref: gridTestRef(tc.cut.leaf, p), plaintext: p}}
			want.Name = blocks[0].ref.Name
		}
		tr := gridTestBuild(t, tc.cut, gridTestNewBlocks(t), tc.file)
		if tr.root != want || len(tr.nodes) != 0 {
			t.Errorf("%s: the root is %+v with %d nodes, want %+v and none (ADR 0064 §1)", tc.name, tr.root, len(tr.nodes), want)
		}
		same := func(a, b gridTestStored) bool { return a.ref == b.ref && bytes.Equal(a.plaintext, b.plaintext) }
		if !slices.EqualFunc(tr.blocks, blocks, same) {
			t.Errorf("%s: the list has %d blocks, want %d (ADR 0064 §2)", tc.name, len(tr.blocks), len(blocks))
		}
	}
}
