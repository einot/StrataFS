package dir

// Spec: ADR 0066 §3 (the cost at the edge, and a longer range with nothing else in
// it), §11 (a node with one child) and §12 (the values D1 and D2, tests 9 and 27).

import (
	"encoding/hex"
	"errors"
	"fmt"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// cutValue is a row of the table of D1 and D2 in §12.
type cutValue struct {
	name   string
	format string
	size   uint64
	count  int
	depth  uint32
	top    string
	leaves int
	node   int   // the bytes of the node, or 0
	ends   []int // where the batches end, if there are several
}

func cutValues() []cutValue {
	return []cutValue{
		{
			name:   "D1",
			format: "f%04d",
			size:   46000,
			count:  2000,
			depth:  0,
			top:    "4170b8cde9079314b307cb39cc92b86f2f157e5948260e67842b56e2cb9984a5",
			leaves: 1,
			ends:   []int{1, 4, 5, 700, 1999, 2000},
		},
		{
			name:   "D2",
			format: "f%05d",
			size:   480000,
			count:  20000,
			depth:  1,
			top:    "53613bcd7dd16d63c6e58f60112415da2bdac6db3010ee4d7bf5529612089b90",
			leaves: 8,
			node:   432,
			ends:   []int{3, 2500, 2730, 2731, 9000, 19999, 20000},
		},
	}
}

// entries are the names of the value in the order in which they are added.
func (v cutValue) entries(h Hasher) []Entry {
	group := map[uint64]uint64{}
	entries := make([]Entry, v.count)
	for i := range entries {
		name := fmt.Sprintf(v.format, i)
		hash := h.DirHash(name)
		entries[i] = Entry{Cookie: hash<<7 | group[hash], Number: 2 + uint64(i), Type: vfs.TypeReg, Name: name}
		group[hash]++
	}
	return entries
}

// judge compares the directory with the row.
func (v cutValue) judge(w *cutDir) {
	w.t.Helper()
	r := w.root
	if r.Size != v.size || int64(r.Count) != int64(v.count) || r.Depth != v.depth {
		w.t.Errorf("%s: ADR 0066 §12: size %d, count %d, depth %d, want %d, %d, %d", w.hint, r.Size, r.Count, r.Depth, v.size, v.count, v.depth)
	}
	if got := hex.EncodeToString(r.Name[:]); got != v.top {
		w.t.Errorf("%s: ADR 0066 §12: the top block is %s, want %s", w.hint, got, v.top)
	}
	if r.Inline != ([InlineSize]byte{}) {
		w.t.Errorf("%s: ADR 0066 §2: the inline bytes are not zero", w.hint)
	}
	leaves, node := 0, 0
	for ref, p := range w.blocks {
		if ref.Kind == seal.KindDirent {
			leaves++
		} else {
			node += len(p)
		}
	}
	if leaves != v.leaves || node != v.node {
		w.t.Errorf("%s: ADR 0066 §12: %d leaves and %d bytes of nodes, want %d and %d", w.hint, leaves, node, v.leaves, v.node)
	}
}

// TestSpliceValues makes D1 and D2 in one batch, through New, and in several.
func TestSpliceValues(t *testing.T) {
	h := fakePlain()
	for _, v := range cutValues() {
		entries := v.entries(h)
		t.Run(v.name+" in one batch", func(t *testing.T) {
			w := cutNew(t, v.name, realLimits(), h, nil)
			d, err := New(w.f, h)
			if err != nil {
				t.Fatalf("New = %v, want no error", err)
			}
			w.d = d
			list := w.splice(cutBatch(cutAdd(entries...)))
			v.judge(w)
			if len(list) != len(w.blocks) {
				t.Errorf("ADR 0066 §12: the list has %d blocks, want %d", len(list), len(w.blocks))
			}
		})
		t.Run(v.name+" in several batches", func(t *testing.T) {
			w := cutNew(t, v.name, realLimits(), h, nil)
			from := 0
			for _, end := range v.ends {
				w.hint = fmt.Sprintf("%s, names %d to %d", v.name, from, end-1)
				w.splice(cutBatch(cutAdd(entries[from:end]...)))
				from = end
			}
			v.judge(w)
		})
	}
}

// cutLevels counts the blocks of a list by their level: nodes by their byte 5 (§2),
// and leaves at 0.
func cutLevels(list []tree.Block) map[int]int {
	levels := map[int]int{}
	for _, b := range list {
		levels[int(b.Plaintext[5])]++
	}
	return levels
}

// TestSpliceEdge adds and removes one name in 1,000 steps at the edge of a split. The
// name is in the first sixteenth, and the leaf there is full.
func TestSpliceEdge(t *testing.T) {
	cases := []struct {
		name  string
		node  int
		more  []uint64    // the places of pairs beside the full leaf
		depth [2]uint32   // without the name and with it
		most  map[int]int // the most blocks of a level that one step stores
	}{
		// Three leaves become four, below one node.
		{"a leaf splits", 4, []uint64{4, 8}, [2]uint32{1, 1}, map[int]int{0: 2, 1: 1}},
		// Two nodes of level 1. The first has three leaves, and then four.
		{"a leaf splits below two levels", 4, []uint64{2, 4, 8, 10, 12}, [2]uint32{2, 2}, map[int]int{0: 2, 1: 1, 2: 1}},
		// The first node has four leaves. A fifth splits it, so two nodes of level 1
		// are stored (§3, "Nodes that one new name makes at a level").
		{"a leaf and its node split", 4, []uint64{2, 4, 6, 8, 12}, [2]uint32{2, 2}, map[int]int{0: 2, 1: 2, 2: 1}},
		// The top node has four leaves. A fifth splits it, and the tree gets deeper.
		{"a leaf and the top node split", 4, []uint64{4, 8, 12}, [2]uint32{1, 2}, map[int]int{0: 2, 1: 2, 2: 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := cutNewMaker()
			entries := append(m.pairs(c.more...), m.entry(cutAt(0), 0, 50), m.entry(cutAt(1), 0, 50))
			name := m.entry(cutAt(0), 1, 20)
			w := cutNew(t, c.name, limits{leaf: 100, node: c.node, group: 2}, m.h, entries)
			start := w.root
			var with Root
			judge := func(list []tree.Block) {
				t.Helper()
				for level, n := range cutLevels(list) {
					if n > c.most[level] {
						t.Fatalf("%s: ADR 0066 §3: the step stores %d blocks of level %d, want at most %d", w.hint, n, level, c.most[level])
					}
				}
			}
			for i := range 500 {
				w.hint = fmt.Sprintf("%s, time %d, added", c.name, i)
				list := w.splice(cutAdd(name))
				judge(list)
				if i == 0 {
					with = w.root
					if n := cutLevels(list)[0]; n != 2 {
						t.Fatalf("the case stores %d leaves, want a split into 2", n)
					}
					if got := [2]uint32{start.Depth, with.Depth}; got != c.depth {
						t.Fatalf("the case has the depths %v, want %v", got, c.depth)
					}
				}
				if w.root != with {
					t.Fatalf("%s: ADR 0066 §3: the root with the name is not that of the first time", w.hint)
				}
				w.hint = fmt.Sprintf("%s, time %d, removed", c.name, i)
				judge(w.splice(cutGone(name)))
				if w.root != start {
					t.Fatalf("%s: ADR 0066 §3: the root without the name is not that of the start", w.hint)
				}
			}
		})
	}
}

// cutChain is a directory with a node limit of 2, as test 27 asks.
func cutChain(t *testing.T, m *cutMaker, entries []Entry) *cutDir {
	t.Helper()
	return cutNew(t, t.Name(), limits{leaf: 100, node: 2, group: 2}, m.h, entries)
}

// cutTimes holds how often a block was fetched in the last call.
func cutTimes(t *testing.T, w *cutDir, what string, b fakeBlock, want int) {
	t.Helper()
	if n := w.f.fetched()[b.ref]; n != want {
		t.Errorf("ADR 0066 §11: %s was fetched %d times, want %d", what, n, want)
	}
}

// TestSpliceOnlyChild is the example of §11: A below N1, and two leaves below N2.
func TestSpliceOnlyChild(t *testing.T) {
	m := cutNewMaker()
	gone := m.pairs(8, 12)
	w := cutChain(t, m, append(m.pairs(0), gone...))
	n1 := w.at(1, cutPart(1, 0))
	n2 := w.at(1, cutPart(1, 1))
	a := w.at(0, cutPart(1, 0))
	if len(n1.children) != 1 || len(n2.children) != 2 {
		t.Fatalf("the case has nodes with %d and %d children, want 1 and 2", len(n1.children), len(n2.children))
	}
	list := w.splice(cutGone(gone...))
	cutTimes(t, w, "N1", n1, 1)
	cutTimes(t, w, "A", a, 0)
	if w.root.Name != a.ref.Name || w.root.Depth != 0 {
		t.Errorf("ADR 0066 §11: the root is %s, want the leaf A", cutShow(w.root))
	}
	if len(list) != 0 {
		t.Errorf("ADR 0066 §11: the list has %d blocks, want none", len(list))
	}
}

// TestSpliceOnlyChildRewritten has a node with one child whose range grows and stays
// below Ω. It is written again, with the longer range of its child.
func TestSpliceOnlyChildRewritten(t *testing.T) {
	m := cutNewMaker()
	gone := m.pairs(4, 6)
	w := cutChain(t, m, append(m.pairs(0, 8, 12), gone...))
	n1 := w.at(1, cutPart(2, 0))
	a := w.at(0, cutPart(2, 0))
	list := w.splice(cutGone(gone...))
	cutTimes(t, w, "the node with one child", n1, 1)
	cutTimes(t, w, "its child", a, 0)
	now := w.at(1, cutPart(1, 0))
	if len(now.children) != 1 || now.children[0].Name != a.ref.Name || now.children[0].Range != cutPart(1, 0) {
		t.Fatalf("ADR 0066 §11: the node has the children %+v, want A with the lower half", now.children)
	}
	written := false
	for _, b := range list {
		written = written || b.Ref == now.ref
	}
	if !written || now.ref == n1.ref {
		t.Error("ADR 0066 §11: the node with one child was not written again")
	}
}

// TestSpliceTwoChildrenKept has a node with two children whose range grows. It keeps
// its name and is not fetched, also if it becomes the top.
func TestSpliceTwoChildrenKept(t *testing.T) {
	cases := []struct {
		name   string
		stay   []uint64
		leave  []uint64
		before Range
		after  Range
	}{
		{"it stays below the top", []uint64{0, 2, 8, 12}, []uint64{4, 6}, cutPart(2, 0), cutPart(1, 0)},
		{"it becomes the top", []uint64{0, 4}, []uint64{8, 12}, cutPart(1, 0), Whole()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := cutNewMaker()
			gone := m.pairs(c.leave...)
			w := cutChain(t, m, append(m.pairs(c.stay...), gone...))
			node := w.at(1, c.before)
			if len(node.children) != 2 {
				t.Fatalf("the case has a node with %d children, want 2", len(node.children))
			}
			list := w.splice(cutGone(gone...))
			cutTimes(t, w, "the node with two children", node, 0)
			if now := w.at(1, c.after); now.ref != node.ref {
				t.Errorf("ADR 0066 §11: the node is %v now, want its old name %v", now.ref, node.ref)
			}
			for _, b := range list {
				if b.Ref == node.ref {
					t.Error("ADR 0066 §11: the unchanged node is in the list")
				}
			}
			if c.after == Whole() && w.root.Name != node.ref.Name {
				t.Errorf("ADR 0066 §11: the root is %s, want the node as the top", cutShow(w.root))
			}
		})
	}
}

// TestSpliceOnlyChildTwice has a node with one child above another one.
func TestSpliceOnlyChildTwice(t *testing.T) {
	lower := cutPart(1, 0)
	t.Run("both are needed no more", func(t *testing.T) {
		m := cutNewMaker()
		gone := m.pairs(8, 10, 12, 14)
		w := cutChain(t, m, append(m.pairs(0), gone...))
		n2, n1, a := w.at(2, lower), w.at(1, lower), w.at(0, lower)
		w.splice(cutGone(gone...))
		cutTimes(t, w, "the higher node", n2, 1)
		cutTimes(t, w, "the lower node", n1, 1)
		cutTimes(t, w, "the leaf", a, 0)
		if w.root.Name != a.ref.Name || w.root.Depth != 0 {
			t.Errorf("ADR 0066 §11: the root is %s, want the leaf", cutShow(w.root))
		}
	})
	t.Run("only the higher one is needed no more", func(t *testing.T) {
		m := cutNewMaker()
		gone := m.pairs(12, 14)
		w := cutChain(t, m, append(m.pairs(0, 8, 10), gone...))
		n2, n1, a := w.at(2, lower), w.at(1, lower), w.at(0, lower)
		w.splice(cutGone(gone...))
		cutTimes(t, w, "the higher node", n2, 1)
		cutTimes(t, w, "the lower node", n1, 0)
		cutTimes(t, w, "the leaf", a, 0)
		if now := w.at(1, lower); now.ref != n1.ref {
			t.Errorf("ADR 0066 §11: the lower node is %v now, want its old name %v", now.ref, n1.ref)
		}
	})
	t.Run("both, and the leaf goes into the record", func(t *testing.T) {
		m := cutNewMaker()
		gone := m.pairs(8, 10, 12, 14)
		w := cutChain(t, m, append([]Entry{m.entry(cutAt(0), 0, 50)}, gone...))
		n2, n1, a := w.at(2, lower), w.at(1, lower), w.at(0, lower)
		w.splice(cutGone(gone...))
		cutTimes(t, w, "the higher node", n2, 1)
		cutTimes(t, w, "the lower node", n1, 1)
		cutTimes(t, w, "the leaf", a, 1)
	})
}

// TestSpliceOnlyChildLost is the example of §11 with a lost N1. The other half of its
// range is the upper one, so the range of the error is Ω.
func TestSpliceOnlyChildLost(t *testing.T) {
	for _, how := range cutLosses() {
		t.Run(how.name, func(t *testing.T) {
			m := cutNewMaker()
			gone := m.pairs(8, 12)
			w := cutChain(t, m, append(m.pairs(0), gone...))
			n1 := w.at(1, cutPart(1, 0))
			cause := w.lose(n1, how)
			w.lost(cutGone(gone...), true, []Range{Whole()}, n1, how, cause)
			// After one removal alone, no longer range fits at the level of N1.
			w.splice(cutGone(gone[1]))
		})
	}
}

// TestSpliceHiddenDepth has a tree that seems to need a fourth level until the nodes
// with one child are read (§11). A node holds 3 children.
//
// Before, the top node of level 3 has three children of level 2, all in the lower half:
// a in the first eighth, with one child above one small leaf; b in the second eighth,
// with 3; and Y in the second quarter, with 2. The batch leaves one small leaf of b,
// which joins that of a. So the first quarter has one block of level 1, and the lower
// half one of level 2, with 3 children. If a and b counted as two, the lower half would
// have two blocks of level 2. The upper half gets two, and 4 do not fit below one top.
func TestSpliceHiddenDepth(t *testing.T) {
	m := cutNewMaker()
	entries := []Entry{m.entry(cutFine(0), 0, 30)}
	var gone, more []Entry
	for _, p := range []uint64{8, 9, 10, 11, 12} {
		gone = append(gone, m.pair(cutFine(p))...)
	}
	entries = append(entries, gone...)
	for _, p := range []uint64{16, 20, 24, 28} {
		entries = append(entries, m.pair(cutFine(p))...)
	}
	for _, p := range []uint64{32, 36, 40, 44, 48, 52, 56, 60} {
		more = append(more, m.pair(cutFine(p))...)
	}
	w := cutNew(t, "a hidden join", limits{leaf: 100, node: 3, group: 2}, m.h, entries)
	top := w.at(3, Whole())
	a, b, y := w.at(2, cutPart(3, 0)), w.at(2, cutPart(3, 1)), w.at(2, cutPart(2, 1))
	if len(top.children) != 3 || len(a.children) != 1 || len(b.children) != 3 || len(y.children) != 2 {
		t.Fatalf("the case has nodes with %d, %d, %d and %d children, want 3, 1, 3 and 2", len(top.children), len(a.children), len(b.children), len(y.children))
	}
	below, leaf := w.at(1, cutPart(3, 0)), w.at(0, cutPart(3, 0))

	w.splice(cutBatch(cutGone(gone[1:]...), cutAdd(more...)))
	cutTimes(t, w, "a", a, 1)
	cutTimes(t, w, "the node below a", below, 1)
	cutTimes(t, w, "the leaf below a", leaf, 1)
	cutTimes(t, w, "Y", y, 1)
	if w.root.Depth != 3 {
		t.Fatalf("the case has the depth %d after the batch, want 3", w.root.Depth)
	}
	if n := len(w.at(2, cutPart(1, 0)).children); n != 3 {
		t.Errorf("the case has %d children below the lower half after the batch, want 3", n)
	}
	w.at(2, cutPart(2, 2))
	w.at(2, cutPart(2, 3))
}

// TestSpliceIntoRecord empties all leaves but one, which has no change.
func TestSpliceIntoRecord(t *testing.T) {
	cases := []struct {
		name  string
		sizes [2]int
		times int
	}{
		{"96 bytes go into the record", [2]int{48, 48}, 1},
		{"97 bytes stay in the leaf", [2]int{48, 49}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := cutNewMaker()
			gone := m.pairs(8)
			w := cutChain(t, m, append([]Entry{m.entry(cutAt(0), 0, c.sizes[0]), m.entry(cutAt(1), 0, c.sizes[1])}, gone...))
			a := w.at(0, cutPart(1, 0))
			list := w.splice(cutGone(gone...))
			cutTimes(t, w, "the leaf without a change", a, c.times)
			if inline := w.root.Name == (seal.Name{}); inline != (c.times == 1) {
				t.Errorf("ADR 0066 §2: the root is %s", cutShow(w.root))
			}
			if err := CheckRoot(w.root); err != nil {
				t.Errorf("ADR 0066 §9: CheckRoot = %v, want no error", err)
			}
			if len(list) != 0 {
				t.Errorf("ADR 0066 §11: the list has %d blocks, want none", len(list))
			}
		})
	}
	t.Run("the leaf is lost", func(t *testing.T) {
		m := cutNewMaker()
		gone := m.pairs(8)
		w := cutChain(t, m, append([]Entry{m.entry(cutAt(0), 0, 50)}, gone...))
		a := w.at(0, cutPart(1, 0))
		w.f.fail(a.ref, fmt.Errorf("the leaf: %w", block.ErrMissing))
		var lost *LostError
		if err := w.refused(cutGone(gone...)); !errors.As(err, &lost) || !lost.Join {
			t.Errorf("ADR 0066 §11: Splice = %v, want a *LostError with Join", err)
		}
	})
}
