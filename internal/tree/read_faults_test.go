package tree

// Tests of P3 of ADR 0064 for what ReadAt refuses: the parts, the order of the
// errors, and of §13 the tests 7 and 15.

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
)

// gridTestShapes is a file of each shape of a root (ADR 0064 §1).
func gridTestShapes(t *testing.T) map[string]*gridTestStand {
	t.Helper()
	small := gridTestDataCut(t, 4096, gridTestSmall[0])
	real := gridTestDataCut(t, 4096, gridTestReal)
	return map[string]*gridTestStand{
		"a tree":         gridTestSet(t, small, gridTestSlots(small, 12*4096, gridTestFrom(0, 12)...)),
		"a chunk":        gridTestSet(t, real, gridTestSlots(real, 4096, 0)),
		"a hole":         gridTestSet(t, real, gridTestSlots(real, 10000)),
		"an inline file": gridTestSet(t, real, gridTestSlots(real, 100, 0)),
	}
}

// gridTestRefusedParts reads these parts of s, and checks ErrInvalid without a
// fetch and without a write.
func gridTestRefusedParts(t *testing.T, what string, s *gridTestStand, ranges []gridTestRange) {
	t.Helper()
	s.blocks.clear()
	b := gridTestBuffers(ranges...)
	o := gridTestRead(t, context.Background(), s.blocks, s.trees, s.root, b.parts)
	if o.end != gridTestReturned || o.err != ErrInvalid {
		t.Errorf("%s: ReadAt %s with %v, want it to return ErrInvalid as it is (ADR 0064 §10, §12)", what, o.end, o.err)
	}
	if n := len(s.blocks.fetches()); n != 0 {
		t.Errorf("%s: ReadAt makes %d fetches, want none before the parts were checked (ADR 0064 §10)", what, n)
	}
	b.untouched(t, what)
}

// TestReadRefusesParts covers ADR 0064 §10 and The test surface: the parts that
// ReadAt refuses.
func TestReadRefusesParts(t *testing.T) {
	for name, s := range gridTestShapes(t) {
		size := s.file.size
		for _, tc := range []struct {
			name   string
			ranges []gridTestRange
		}{
			{"a part that begins inside the one before it", []gridTestRange{{0, 2}, {1, 1}}},
			{"an empty part inside the one before it", []gridTestRange{{0, 2}, {1, 0}}},
			{"a part before the empty one before it", []gridTestRange{{5, 0}, {3, 1}}},
			{"an empty part before the empty one before it", []gridTestRange{{5, 0}, {3, 0}}},
			{"parts in the wrong order", []gridTestRange{{size - 1, 1}, {0, 1}}},
			{"an empty part after the end", []gridTestRange{{0, 1}, {size + 1, 0}}},
			{"a part after the end", []gridTestRange{{0, 1}, {size + 1, 1}}},
			{"a part that ends after the end", []gridTestRange{{0, 1}, {size - 4, 5}}},
			{"a part of the whole file and one byte", []gridTestRange{{0, size + 1}}},
			{"an offset and a length that wrap", []gridTestRange{{0, 1}, {math.MaxUint64, 2}}},
			{"only an offset and a length that wrap", []gridTestRange{{math.MaxUint64, 2}}},
		} {
			gridTestRefusedParts(t, name+", "+tc.name, s, tc.ranges)
		}
	}

	c := gridTestDataCut(t, 4096, gridTestReal)
	empty := gridTestSet(t, c, gridTestSlots(c, 0))
	for _, r := range []gridTestRange{{0, 1}, {1, 0}, {1, 1}, {math.MaxUint64, 2}} {
		gridTestRefusedParts(t, "an empty file", empty, []gridTestRange{r})
		gridTestRefusedParts(t, "an empty file, after an empty part", empty, []gridTestRange{{0, 0}, r})
	}
}

// TestReadAcceptsParts covers ADR 0064 §10: an empty part at the end, and parts
// that touch.
func TestReadAcceptsParts(t *testing.T) {
	for name, s := range gridTestShapes(t) {
		size := s.file.size
		s.gives(t, name+", an empty part at the end", gridTestRange{size, 0})
		s.gives(t, name+", all and an empty part at the end", gridTestRange{0, size}, gridTestRange{size, 0})
		s.gives(t, name+", two parts that touch", gridTestRange{0, 50}, gridTestRange{50, size - 50})
		s.gives(t, name+", an empty part between two that touch", gridTestRange{0, 50}, gridTestRange{50, 0},
			gridTestRange{50, 1})
	}
	c := gridTestDataCut(t, 4096, gridTestReal)
	empty := gridTestSet(t, c, gridTestSlots(c, 0))
	empty.gives(t, "an empty part of an empty file", gridTestRange{0, 0})
}

// TestReadChecksTheRootFirst covers ADR 0064 §12: the *MalformedError of the root
// comes before ErrInvalid for the parts, and also without parts.
func TestReadChecksTheRootFirst(t *testing.T) {
	c := gridTestDataCut(t, 4096, gridTestReal)
	b := gridTestNewBlocks(t)
	for _, tc := range []struct {
		name string
		root Root
		rule Rule
	}{
		{"a chunk above one slot", Root{Size: 8192, Used: 8192, Name: seal.Name{1}}, RuleRootShape},
		{"a hole with a used", Root{Size: 8192, Used: 1}, RuleRootUsed},
	} {
		s := gridTestByHand(t, c, b, gridTestSlots(c, 8192), tc.root)
		for _, ranges := range [][]gridTestRange{nil, {{0, 1}}, {{0, 8193}}, {{5, 1}, {0, 1}}} {
			b.clear()
			buf := gridTestBuffers(ranges...)
			o := gridTestRead(t, context.Background(), b, s.trees, s.root, buf.parts)
			gridTestWantMalformed(t, tc.name, o.err, block.Ref{}, tc.rule)
			if n := len(b.fetches()); n != 0 {
				t.Errorf("%s: ReadAt makes %d fetches, want none (ADR 0064 §12)", tc.name, n)
			}
			buf.untouched(t, tc.name)
		}
	}
}

// TestReadEndsInEveryTree covers ADR 0064 §8 and §13, test 7: a node that names
// itself, a level that is not one lower, and a depth of 4.
func TestReadEndsInEveryTree(t *testing.T) {
	const size = 8192
	c := gridTestDataCut(t, 4096, gridTestReal)
	b := gridTestNewBlocks(t)
	low := gridTestNode(t, c.grid, b, 0, gridTestLeaf(b, c.leaf, gridTestBytes(0, 4096)),
		gridTestLeaf(b, c.leaf, gridTestBytes(1, 4096)))
	skips := gridTestNode(t, c.grid, b, 2, low)

	itself := block.Ref{Kind: seal.KindIndirect, Name: seal.Name{0: 7, 31: 7}}
	p, err := c.grid.encodeNode(2, []Entry{{Name: itself.Name, Span: size, Child: Shape{Used: size, Entries: 1}}})
	if err != nil {
		t.Fatalf("encodeNode of a node that names itself = %v, want nil (ADR 0064 §10)", err)
	}
	b.put(itself, p)

	node := func(name seal.Name) block.Ref { return block.Ref{Kind: seal.KindIndirect, Name: name} }
	for _, tc := range []struct {
		name    string
		root    Root
		ref     block.Ref
		rule    Rule
		fetches []block.Ref
	}{
		{"a node that names itself", Root{Size: size, Used: size, Depth: 3, Name: itself.Name}, itself, RuleLevel,
			[]block.Ref{itself, itself}},
		{"a node of level 0 under one of level 2", Root{Size: size, Used: size, Depth: 3, Name: skips.Name}, node(low.Name),
			RuleLevel, []block.Ref{node(skips.Name), node(low.Name)}},
		{"a top node of level 0 with a depth of 3", Root{Size: size, Used: size, Depth: 3, Name: low.Name}, node(low.Name),
			RuleLevel, []block.Ref{node(low.Name)}},
		{"a depth of 4", Root{Size: size, Used: size, Depth: 4, Name: itself.Name}, block.Ref{}, RuleRootDepth, nil},
	} {
		s := gridTestByHand(t, c, b, gridTestSlots(c, size), tc.root)
		b.clear()
		o := gridTestRead(t, context.Background(), b, s.trees, s.root, gridTestBuffers(gridTestRange{0, 1}).parts)
		gridTestWantMalformed(t, tc.name, o.err, tc.ref, tc.rule)
		gridTestFetched(t, tc.name, b, tc.fetches, nil)
	}
}

// TestReadFirstFaultOfTheNodes covers ADR 0064 §5: the first fault in the order
// of the fetches ends the call, and then no leaf is fetched.
func TestReadFirstFaultOfTheNodes(t *testing.T) {
	const top, a, b, a0, a1 = 0, 1, 2, 3, 4
	magic := func(p []byte) []byte {
		p[0] ^= 1
		return p
	}
	c := gridTestDataCut(t, 4096, gridTestSmall[0])
	for _, tc := range []struct {
		name    string
		damaged []int
		found   int
		nodes   []int
	}{
		{"one at level 0 and a later one at level 1", []int{a0, b}, b, []int{top, a, b}},
		{"two at level 0", []int{a1, a0}, a0, []int{top, a, b, a0}},
	} {
		s := gridTestSet(t, c, gridTestSlots(c, 12*4096, gridTestFrom(0, 12)...))
		for _, ref := range s.node(tc.damaged...) {
			s.blocks.change(ref, magic)
		}
		o := gridTestRead(t, context.Background(), s.blocks, s.trees, s.root,
			gridTestBuffers(gridTestRange{0, s.file.size}).parts)
		gridTestWantMalformed(t, tc.name, o.err, s.node(tc.found)[0], RuleMagic)
		gridTestFetched(t, tc.name, s.blocks, s.node(tc.nodes...), nil)
	}
}

// TestReadMissingNode covers ADR 0064 §12: the error of Fetch for a node is
// returned as it is.
func TestReadMissingNode(t *testing.T) {
	c := gridTestDataCut(t, 4096, gridTestSmall[0])
	for missing, nodes := range map[int][]int{0: {0}, 2: {0, 1, 2}, 3: {0, 1, 2, 3}} {
		s := gridTestSet(t, c, gridTestSlots(c, 12*4096, gridTestFrom(0, 12)...))
		s.blocks.remove(s.node(missing)[0])
		o := gridTestRead(t, context.Background(), s.blocks, s.trees, s.root,
			gridTestBuffers(gridTestRange{0, s.file.size}).parts)
		log := s.blocks.fetches()
		if len(log) == 0 {
			t.Fatalf("ReadAt = %v without a fetch, want the fetches of the nodes (ADR 0064 §5)", o.err)
		}
		if want := log[len(log)-1].err; o.err != want || !errors.Is(o.err, block.ErrMissing) {
			t.Errorf("with node %d missing, ReadAt = %v, want the error of Fetch itself, %v (ADR 0064 §12)", missing, o.err, want)
		}
		gridTestFetched(t, "a missing node", s.blocks, s.node(nodes...), nil)
	}
}

// TestReadFalseChild covers ADR 0064 §8: a child whose used is not what the entry
// says.
func TestReadFalseChild(t *testing.T) {
	c := gridTestDataCut(t, 4096, gridTestReal)
	b := gridTestNewBlocks(t)
	child := gridTestNode(t, c.grid, b, 0, gridTestLeaf(b, c.leaf, gridTestBytes(0, 4096)),
		gridTestLeaf(b, c.leaf, gridTestBytes(1, 4096)))
	child.Child.Used--
	top := gridTestNode(t, c.grid, b, 1, child)
	s := gridTestByHand(t, c, b, gridTestSlots(c, 8192), gridTestRoot(1, top))
	o := gridTestRead(t, context.Background(), b, s.trees, s.root, gridTestBuffers(gridTestRange{0, 1}).parts)
	ref := block.Ref{Kind: seal.KindIndirect, Name: child.Name}
	gridTestWantMalformed(t, "a false used", o.err, ref, RuleChild)
	gridTestFetched(t, "a false used", b, []block.Ref{{Kind: seal.KindIndirect, Name: top.Name}, ref}, nil)
}

// TestReadLeafLength covers ADR 0064 §8 and §13, test 15: a leaf whose length is
// not its span is refused, also if the bytes that are read are there.
func TestReadLeafLength(t *testing.T) {
	data := gridTestDataCut(t, 4096, gridTestReal)
	inode := gridTestInodeCut(gridTestReal)
	for _, tc := range []struct {
		name string
		cut  gridTestCut
		file gridTestFile
		leaf uint64
	}{
		{"a leaf inside a tree", data, gridTestSlots(data, 3*4096, 0, 1, 2), 1},
		{"a short last leaf", data, gridTestSlots(data, 2*4096+100, 0, 1, 2), 2},
		{"a chunk of one slot", data, gridTestSlots(data, 4096, 0), 0},
		{"a chunk of 149 bytes", data, gridTestSlots(data, 149, 0), 0},
		{"a leaf of the inode file", inode, gridTestSlots(inode, 2*65536, 0, 1), 0},
		{"an inode file of one block", inode, gridTestSlots(inode, 65536, 0), 0},
	} {
		for _, change := range []struct {
			name string
			edit func(p []byte) []byte
		}{
			{"one byte shorter", func(p []byte) []byte { return p[:len(p)-1] }},
			{"one byte longer", func(p []byte) []byte { return append(p, 1) }},
			{"empty", func(p []byte) []byte { return p[:0] }},
		} {
			s := gridTestSet(t, tc.cut, tc.file)
			ref := s.leaf(tc.leaf)[0]
			s.blocks.change(ref, change.edit)
			what := tc.name + ", " + change.name
			for _, r := range []gridTestRange{{0, tc.file.size}, {tc.leaf * tc.cut.slot, 1}} {
				s.blocks.clear()
				o := gridTestRead(t, context.Background(), s.blocks, s.trees, s.root, gridTestBuffers(r).parts)
				gridTestWantMalformed(t, what, o.err, ref, RuleLeaf)
				asked := func(f gridTestFetch) bool { return f.ref == ref }
				if !slices.ContainsFunc(s.blocks.fetches(), asked) {
					t.Errorf("%s: the leaf was not fetched (ADR 0064 §5)", what)
				}
			}
		}
	}
}
