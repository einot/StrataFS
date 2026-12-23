package tree

// Test 18 of ADR 0064 §13: what one read can cost, whatever the bucket holds
// (§8, the table for a read of one range of 1 MiB). And the least span that these
// bounds need, below the top node.

import (
	"context"
	"slices"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
)

// gridTestMiB is the largest read of the table in ADR 0064 §8.
const gridTestMiB = 1 << 20

// gridTestHostile is a tree of three levels that names one leaf of 4096 bytes 257
// times, each time through two nodes of one entry.
func gridTestHostile(t *testing.T) (*gridTestStand, block.Ref) {
	t.Helper()
	c := gridTestDataCut(t, 4096, gridTestReal)
	b := gridTestNewBlocks(t)
	p := gridTestBytes(0, 4096)
	leaf := gridTestLeaf(b, c.leaf, p)
	low := gridTestNode(t, c.grid, b, 0, leaf)
	middle := gridTestNode(t, c.grid, b, 1, low)
	top := gridTestNode(t, c.grid, b, 2, slices.Repeat([]Entry{middle}, 257)...)
	root := gridTestRoot(2, top)
	if root.Size != 1052672 || root.Used != 1052672 || root.Depth != 3 {
		t.Fatalf("the root of the hostile tree is %+v, want 1,052,672 bytes and a depth of 3", root)
	}
	f := gridTestFile{size: root.Size, slotLen: 4096, slot: func(uint64) []byte { return p }}
	return gridTestByHand(t, c, b, f, root), block.Ref{Kind: seal.KindData, Name: leaf.Name}
}

// TestReadCostOfAHostileTree covers ADR 0064 §8 and §13, test 18: at most 258
// leaves, and 258 nodes for each level. Every place of a block is a fetch.
func TestReadCostOfAHostileTree(t *testing.T) {
	s, _ := gridTestHostile(t)
	log := s.gives(t, "the hostile tree", gridTestRange{4095, gridTestMiB})
	leaves := gridTestLeafFetches(log)
	if nodes := len(log) - leaves; nodes != 515 || leaves != 257 {
		t.Errorf("a read of 1 MiB makes %d fetches of nodes and %d of leaves, want 515 and 257 (ADR 0064 §5, §8)", nodes, leaves)
	}
}

// TestReadCostOfAFalseLeaf covers ADR 0064 §8 and §13, test 18: the first leaf
// that lies about its length ends the read, so each worker fetches at most one.
func TestReadCostOfAFalseLeaf(t *testing.T) {
	s, ref := gridTestHostile(t)
	s.blocks.change(ref, func(p []byte) []byte { return append(p, 1) })
	b := gridTestBuffers(gridTestRange{4095, gridTestMiB})
	o := gridTestRead(t, context.Background(), s.blocks, s.trees, s.root, b.parts)
	gridTestWantMalformed(t, "a leaf that is one byte too long", o.err, ref, RuleLeaf)
	if n := gridTestLeafFetches(s.blocks.fetches()); n < 1 || n > 8 {
		t.Errorf("a read with a false leaf makes %d leaf fetches, want 1 to 8 (ADR 0064 §8)", n)
	}
}

// TestReadShortLeafInsideTheFile covers ADR 0064 §8: only the last entry of the
// file can span less than 4,096 bytes. Here the last entry of the first node of
// level 0 does. That node is the last of its parent, and the parent is not the
// last of the top node.
func TestReadShortLeafInsideTheFile(t *testing.T) {
	c := gridTestDataCut(t, 4096, gridTestReal)
	b := gridTestNewBlocks(t)
	var content []byte
	leaf := func(id uint64, n int) Entry {
		p := gridTestBytes(id, n)
		content = append(content, p...)
		return gridTestLeaf(b, c.leaf, p)
	}
	x := gridTestNode(t, c.grid, b, 0, leaf(0, 4096), leaf(1, 100))
	m1 := gridTestNode(t, c.grid, b, 1, x)
	y := gridTestNode(t, c.grid, b, 0, leaf(2, 4096))
	m2 := gridTestNode(t, c.grid, b, 1, y)
	top := gridTestNode(t, c.grid, b, 2, m1, m2)

	s := gridTestByHand(t, c, b, gridTestFlat(c, content), gridTestRoot(2, top))
	o := gridTestRead(t, context.Background(), b, s.trees, s.root, gridTestBuffers(gridTestRange{0, 1}).parts)
	node := func(e Entry) block.Ref { return block.Ref{Kind: seal.KindIndirect, Name: e.Name} }
	gridTestWantMalformed(t, "a short leaf inside the file", o.err, node(x), RuleSpan)
	gridTestFetched(t, "a short leaf inside the file", b, []block.Ref{node(top), node(m1), node(x)}, nil)
}

// TestReadBytesOfSoundLeaves covers ADR 0064 §8 and §13, test 18: a read of 1 MiB
// fetches at most 1 MiB and two slots of sound leaves.
func TestReadBytesOfSoundLeaves(t *testing.T) {
	c := gridTestDataCut(t, 65536, gridTestReal)
	b := gridTestNewBlocks(t)
	var content []byte
	var entries []Entry
	for i := range uint64(257) {
		n := 4096
		if i == 0 || i == 256 {
			n = 65536
		}
		p := gridTestBytes(i, n)
		content = append(content, p...)
		entries = append(entries, gridTestLeaf(b, c.leaf, p))
	}
	root := gridTestRoot(0, gridTestNode(t, c.grid, b, 0, entries...))
	if root.Size != 1175552 {
		t.Fatalf("the file has %d bytes, want 1,175,552", root.Size)
	}
	s := gridTestByHand(t, c, b, gridTestFlat(c, content), root)
	log := s.gives(t, "long leaves at both ends", gridTestRange{65535, gridTestMiB})
	leaves, sum := 0, 0
	for _, f := range log {
		if f.leaf() {
			leaves++
			sum += f.n
		}
	}
	if leaves != 257 || sum != 1175552 || sum > gridTestMiB+2*65536 {
		t.Errorf("a read of 1 MiB fetches %d leaves with %d bytes, want 257 with 1,175,552, which is within 1 MiB and two slots "+
			"(ADR 0064 §8)", leaves, sum)
	}
}
