package tree

// Test 35 of ADR 0067 §13, for a file tree: a node of a version that strata does not
// know (§3, §12). Each call that reads nodes gives a *MalformedError with RuleVersion
// that matches seal.ErrNewer. All that is outside the range of that node still reads
// right. ReadAt, Walk, Splice and Check do else what ADR 0064 §5, §6, §8 and §11 say of a
// malformed node.

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
)

// gridTestVersion changes the version of a node to gridTestLater.
func gridTestVersion(p []byte) []byte {
	p[4] = gridTestLater
	return p
}

// gridTestNewer is s with the node at place in a later version. That node has the right
// name of its new bytes, and so has each node above it, so no name shows a fault.
func gridTestNewer(t *testing.T, s *gridTestStand, place int) *gridTestStand {
	t.Helper()
	b := gridTestNewBlocks(t)
	tr := gridTestTree{nodes: slices.Clone(s.tree.nodes)}
	for _, l := range s.tree.blocks {
		if l.ref.Kind != seal.KindIndirect {
			tr.blocks = append(tr.blocks, l)
		}
	}

	// Each named entry above level 0 is the next node of the level below. So from the
	// last entry of the last node, they are the nodes from the last one.
	child := len(tr.nodes)
	for i := len(tr.nodes) - 1; i >= 0; i-- {
		m := &tr.nodes[i]
		m.entries = slices.Clone(m.entries)
		for j := len(m.entries) - 1; j >= 0 && m.level > 0; j-- {
			if m.entries[j].Name != (seal.Name{}) {
				child--
				m.entries[j].Name = tr.nodes[child].ref.Name
			}
		}
		p, err := s.cut.grid.encodeNode(m.level, m.entries)
		if err != nil {
			t.Fatalf("encodeNode of node %d = %v, want nil (ADR 0064 §13)", i, err)
		}
		if i == place {
			p = gridTestVersion(p)
		}
		m.ref, m.plaintext = gridTestRef(seal.KindIndirect, p), p
		tr.blocks = append(tr.blocks, gridTestStored{ref: m.ref, plaintext: p})
	}
	if child != 1 {
		t.Fatalf("the entries name %d nodes, want the %d below the top (ADR 0064 §13)", len(tr.nodes)-child, len(tr.nodes)-1)
	}
	tr.root = s.root
	tr.root.Name = tr.nodes[0].ref.Name
	tr.put(b)
	n := gridTestByHand(t, s.cut, b, s.file, tr.root)
	n.tree = tr
	return n
}

// gridTestEachNewer runs f for the tree of gridTestD12 with each of its nodes in turn in
// a later version: the top node, two of level 1, and four of level 0.
func gridTestEachNewer(t *testing.T, f func(t *testing.T, s *gridTestStand, place int, m gridTestMade)) {
	t.Helper()
	sound, _ := gridTestD12(t)
	for place, m := range sound.tree.nodes {
		t.Run(fmt.Sprintf("node %d, of level %d", place, m.level), func(t *testing.T) {
			s := gridTestNewer(t, sound, place)
			f(t, s, place, s.tree.nodes[place])
		})
	}
}

// TestNewerReadAt covers ADR 0067 §3 and §13, test 35, for ReadAt: a slot in the range of
// the newer node gives its error, and no leaf is fetched. Every other slot reads right,
// and does not need that node.
func TestNewerReadAt(t *testing.T) {
	const slot = 4096
	gridTestEachNewer(t, func(t *testing.T, s *gridTestStand, _ int, m gridTestMade) {
		fails := func(what string, r gridTestRange) {
			t.Helper()
			s.blocks.clear()
			o := gridTestRead(t, context.Background(), s.blocks, s.trees, s.root, gridTestBuffers(r).parts)
			if o.end != gridTestReturned {
				t.Fatalf("%s: ReadAt %s with the value %v, want it to return (ADR 0064 §12)", what, o.end, o.value)
			}
			gridTestWantMalformed(t, what, o.err, m.ref, RuleVersion)
		}
		asked := func(what string, log []gridTestFetch) {
			t.Helper()
			for _, f := range log {
				if f.ref == m.ref {
					t.Errorf("%s: ReadAt fetches the newer node, which is not on its way (ADR 0064 §5)", what)
				}
			}
		}

		for i := range s.file.slots() {
			what, off := fmt.Sprintf("slot %d", i), i*slot
			if off < m.off || off >= m.off+m.span {
				asked(what, s.gives(t, what, gridTestRange{off, slot}))
				continue
			}
			fails(what, gridTestRange{off, slot})
			var way []block.Ref
			for _, n := range s.tree.nodes {
				if n.level >= m.level && off >= n.off && off < n.off+n.span {
					way = append(way, n.ref)
				}
			}
			gridTestFetched(t, what, s.blocks, way, nil)
		}

		fails("the whole file", gridTestRange{0, s.file.size})
		for _, f := range s.blocks.fetches() {
			if f.leaf() {
				t.Errorf("the whole file: the leaf %v is fetched, want all nodes first (ADR 0064 §5)", f.ref)
			}
		}

		var outside []gridTestRange
		if m.off > 0 {
			outside = append(outside, gridTestRange{0, m.off})
		}
		if end := m.off + m.span; end < s.file.size {
			outside = append(outside, gridTestRange{end, s.file.size - end})
		}
		if len(outside) > 0 {
			what := "all bytes outside the newer node"
			asked(what, s.gives(t, what, outside...))
		}
	})
}

// TestNewerWalk covers ADR 0067 §3 and §13, test 35, for Walk: the item of the newer node
// comes a second time with the error. Then the walk goes on after that node.
func TestNewerWalk(t *testing.T) {
	gridTestEachNewer(t, func(t *testing.T, s *gridTestStand, _ int, m gridTestMade) {
		sound := gridTestItems(s, 0)
		at := slices.IndexFunc(sound, func(it Item) bool { return it.Node && it.Ref == m.ref })
		if at < 0 {
			t.Fatalf("the items of the tree do not have the node %v", m.ref)
		}
		items := slices.Concat(sound[:at+1], sound[at:at+1])
		for _, it := range sound[at+1:] {
			if it.Off >= m.off+m.span {
				items = append(items, it)
			}
		}
		var fetches []block.Ref
		for i, it := range items {
			if it.Node && i != at+1 {
				fetches = append(fetches, it.Ref)
			}
		}
		s.walk(t, "one newer node", context.Background(), 0, gridTestDescend, gridTestWalked{
			items:   items,
			faults:  []gridTestFault{{at: at + 1, ref: m.ref, rule: RuleVersion}},
			fetches: fetches,
		})
	})
}

// TestNewerSpliceAndCheck covers ADR 0067 §3 and §13, test 35, for Splice and Check: a
// write to slot 0 with a newer node on its way. Neither reads what is below that node.
// Check blames the bucket, and not strata.
func TestNewerSpliceAndCheck(t *testing.T) {
	sound, _ := gridTestD12(t)
	way := []int{0, 1, 3}
	for i, place := range way {
		t.Run(fmt.Sprintf("node %d", place), func(t *testing.T) {
			s := gridTestNewer(t, sound, place)
			e := Edit{Keep: s.file.size, Size: s.file.size, Chunks: gridTestNew(s.cut, s.file.size, 0)}
			k := gridTestEditOf(t, s.cut, s.file, s.tree, e)
			ref, fetches := s.tree.nodes[place].ref, k.refs(way[:i+1])
			gridTestStopsMalformed(t, "Splice", k.blocks, k.trees, k.root, k.e, ref, RuleVersion, fetches)
			k.malformed(t, "Check", ref, RuleVersion, fetches)
		})
	}
}

// TestNewerListed covers the table of ADR 0064 §12 for Check: a node of the list that
// DecodeNode refuses is ErrMismatch, also if it refuses the version. That node is a fault
// of strata, which makes only version 1, and so no newer node of the bucket.
func TestNewerListed(t *testing.T) {
	k := gridTestFiles(t).write0(t)
	top := k.after.nodes[0]
	p := gridTestVersion(bytes.Clone(top.plaintext))
	ref := gridTestRef(seal.KindIndirect, p)
	next := k.after.root
	next.Name = ref.Name
	list := append(gridTestWithout(t, k.list, top.ref), Block{Ref: ref, Plaintext: p})
	k.refuses(t, "the new top node has a later version", next, list, nil)
}
