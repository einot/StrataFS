package dir

// Spec: ADR 0066 §11 (Check: the order in which it judges its arguments, what it accepts,
// what it may skip, and how it judges the root and the list) and §12 (test 17).
//
// The sound new trees come from the second builder and not from Splice. Each wrong one is
// made from a sound one with one fault, and all names above the fault are made again.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// weighCase is an old directory, changes, and the sound new tree.
type weighCase struct {
	t       *testing.T
	w       *cutDir // the old one
	m       *cutMaker
	changes []Change
	after   []Entry
	next    Root
	sound   map[block.Ref][]byte // all blocks of the new tree
	list    []tree.Block         // those that the old one does not have
	read    map[block.Ref]int    // what Check fetched for the sound tree
}

// weighNew makes a case. Check must accept its sound tree, so that a wrong one has only
// its own fault.
func weighNew(t *testing.T, hint string, l limits, m *cutMaker, entries []Entry, changes []Change) *weighCase {
	t.Helper()
	c := &weighCase{t: t, w: cutNew(t, hint, l, m.h, entries), m: m, changes: changes}
	c.after = cutApply(c.w.entries, changes)
	c.next, c.sound = build(c.after, l)
	c.list = c.listed(c.next, c.sound)
	if err := c.run(c.next, c.list); err != nil {
		t.Fatalf("%s: ADR 0066 §11: Check of the sound tree = %v, want no error", hint, err)
	}
	c.read = c.w.f.fetched()
	return c
}

// listed is the blocks of a tree that the old one does not have, children first.
func (c *weighCase) listed(root Root, blocks map[block.Ref][]byte) []tree.Block {
	c.t.Helper()
	var list []tree.Block
	for _, b := range blocksOf(c.t, root, blocks, c.w.l) {
		if _, there := c.w.blocks[b.ref]; !there {
			list = append(list, tree.Block{Ref: b.ref, Plaintext: blocks[b.ref]})
		}
	}
	slices.Reverse(list)
	return list
}

func (c *weighCase) run(next Root, list []tree.Block) error {
	c.w.f.reset()
	return c.w.d.Check(c.w.ctx, c.w.root, c.changes, next, list)
}

// refused holds that Check gives ErrMismatch for this new tree. Check can then fetch more
// than Splice did, but never a block that the old tree does not name.
func (c *weighCase) refused(what string, next Root, list []tree.Block) {
	c.t.Helper()
	if err := c.run(next, list); !errors.Is(err, ErrMismatch) {
		c.t.Errorf("%s, %s: ADR 0066 §11: Check = %v, want ErrMismatch", c.w.hint, what, err)
	}
	for ref := range c.w.f.fetched() {
		if _, named := c.w.blocks[ref]; !named {
			c.t.Errorf("%s, %s: ADR 0066 §11: Check asked for %v, which the old tree does not name", c.w.hint, what, ref)
		}
	}
}

// weighPart is one block of the new tree while it is made again.
type weighPart struct {
	level    int
	r        Range
	top      bool
	children []Child // of a node, with the names of the blocks as they are now
	block    tree.Block
	listed   bool
}

// remake makes the new tree again, from the leaves up. before can change the children of
// a node. after can change the block, and if it is listed. The node above then names the
// block as after left it, and gives the sums and the range of the sound tree.
func (c *weighCase) remake(before, after func(p *weighPart)) (Root, []tree.Block) {
	c.t.Helper()
	sound := map[block.Ref]fakeBlock{}
	for _, b := range blocksOf(c.t, c.next, c.sound, c.w.l) {
		sound[b.ref] = b
	}
	var list []tree.Block
	var visit func(ref block.Ref) seal.Name
	visit = func(ref block.Ref) seal.Name {
		b := sound[ref]
		p := weighPart{level: b.level, r: b.r, top: b.top, children: slices.Clone(b.children)}
		for i := range p.children {
			p.children[i].Name = visit(cutRef(b.level-1, p.children[i].Name))
		}
		if before != nil {
			before(&p)
		}
		var plaintext []byte
		var err error
		if b.level == 0 {
			plaintext, err = encodeLeaf(b.r, b.entries, c.w.l)
		} else {
			plaintext, err = encodeNode(b.level, b.r, b.top, p.children, c.w.l)
		}
		if err != nil {
			c.t.Fatalf("%s: the case has a block that no encoder makes: %v", c.w.hint, err)
		}
		p.block = weighBlock(c.t, ref.Kind, plaintext)
		_, there := c.w.blocks[p.block.Ref]
		p.listed = !there
		if after != nil {
			after(&p)
		}
		if p.listed {
			list = append(list, p.block)
		}
		return p.block.Ref.Name
	}
	root := c.next
	root.Name = visit(cutRef(int(root.Depth), root.Name))
	return root, list
}

// weighBlock is a block under its right name.
func weighBlock(t *testing.T, kind seal.Kind, plaintext []byte) tree.Block {
	t.Helper()
	ref, err := fakeRef(kind, plaintext)
	if err != nil {
		t.Fatalf("a block of the case has no name: %v", err)
	}
	return tree.Block{Ref: ref, Plaintext: plaintext}
}

// weighEntries is two entries with one hash, of 45 and 35 bytes, in each of the places. A
// leaf of 100 bytes holds one such pair, and has room for 20 bytes more.
func weighEntries(m *cutMaker, places ...uint64) []Entry {
	var entries []Entry
	for _, p := range places {
		entries = append(entries, m.entry(cutAt(p), 0, 45), m.entry(cutAt(p), 1, 35))
	}
	return entries
}

// weighNumbers replaces the number of the first entry in each of the places.
func weighNumbers(entries []Entry, places ...uint64) []Change {
	var changes []Change
	for _, e := range entries {
		if slices.ContainsFunc(places, func(p uint64) bool { return e.Cookie == cutAt(p)<<7 }) {
			changes = append(changes, cutSwap(e, cutNumber(e))...)
		}
	}
	return changes
}

// weighDeep is a tree of depth 2 with three nodes of two leaves each: the places 0 and 2,
// then 4 and 6, then 8 and 12. The changes replace numbers in some of the leaves.
func weighDeep(t *testing.T, places ...uint64) *weighCase {
	t.Helper()
	m := cutNewMaker()
	entries := weighEntries(m, 0, 2, 4, 6, 8, 12)
	c := weighNew(t, "depth 2", limits{leaf: 100, node: 3, group: 2}, m, entries, weighNumbers(entries, places...))
	if c.next.Depth != 2 || len(c.w.at(2, Whole()).children) != 3 {
		t.Fatalf("the case has the root %s, want depth 2 and three nodes", cutShow(c.next))
	}
	return c
}

// weighForms has a case for each form of §2 but the Empty one, and for the depths 1 and 2.
// The trees have a replace, a create and a removal in different leaves. The first change
// of each case replaces a number.
func weighForms(t *testing.T) []*weighCase {
	t.Helper()
	form := func(name string, node int, depth uint32, fill func(m *cutMaker) ([]Entry, []Change)) *weighCase {
		m := cutNewMaker()
		entries, changes := fill(m)
		c := weighNew(t, name, limits{leaf: 100, node: node, group: 2}, m, entries, changes)
		if inline := c.next.Name == (seal.Name{}); c.next.Depth != depth || inline != (name == "Inline") {
			t.Fatalf("the case %q has the root %s", name, cutShow(c.next))
		}
		return c
	}
	batch := func(m *cutMaker, entries []Entry) ([]Entry, []Change) {
		return entries, cutBatch(weighNumbers(entries, 0), cutAdd(m.entry(cutAt(5), 0, 20)), cutGone(entries[len(entries)-1]))
	}
	return []*weighCase{
		form("Inline", 4, 0, func(m *cutMaker) ([]Entry, []Change) {
			entries := []Entry{m.entry(cutAt(1), 0, 30), m.entry(cutAt(2), 0, 30)}
			return entries, cutBatch(cutSwap(entries[0], cutNumber(entries[0])), cutAdd(m.entry(cutAt(9), 0, 20)))
		}),
		form("Leaf", 4, 0, func(m *cutMaker) ([]Entry, []Change) {
			entries := []Entry{m.entry(cutAt(1), 0, 33), m.entry(cutAt(2), 0, 33), m.entry(cutAt(3), 0, 33)}
			return entries, cutSwap(entries[0], cutNumber(entries[0]))
		}),
		form("depth 1", 4, 1, func(m *cutMaker) ([]Entry, []Change) { return batch(m, weighEntries(m, 0, 4, 8, 12)) }),
		form("depth 2", 3, 2, func(m *cutMaker) ([]Entry, []Change) { return batch(m, weighEntries(m, 0, 2, 4, 6, 8, 12)) }),
	}
}

// weighStep gives Check what Splice makes of the changes. The blocks are not stored yet
// when Check looks, and it fetches none that Splice did not (§11). Then they are stored.
func weighStep(t *testing.T, hint string, d *Dirs, f *fakeBlocks, old Root, changes []Change) Root {
	t.Helper()
	f.reset()
	next, list, err := d.Splice(context.Background(), old, changes)
	if err != nil {
		t.Fatalf("%s: ADR 0066 §11: Splice = %v, want no error", hint, err)
	}
	spliced := f.fetched()
	f.reset()
	if err := d.Check(context.Background(), old, changes, next, list); err != nil {
		t.Fatalf("%s: ADR 0066 §11: Check = %v, want no error", hint, err)
	}
	for ref := range f.fetched() {
		if spliced[ref] == 0 {
			t.Fatalf("%s: ADR 0066 §11: Check fetched %v, and Splice did not", hint, ref)
		}
	}
	f.store(list)
	return next
}

// TestCheckAcceptsRandom runs the histories of TestSpliceRandom, which belong to test 6
// too. With 2 to 5 children for a node, they often have nodes with one child, and ranges
// that grow. TestSpliceRandom holds that they meet each row of the table of §11.
func TestCheckAcceptsRandom(t *testing.T) {
	for seed := uint64(1); seed <= cutRuns; seed++ {
		g := cutNewRandom(seed)
		w := cutNew(t, "", g.l, g.m.h, nil)
		for i := range cutSteps {
			w.hint = fmt.Sprintf("seed %d, batch %d, node limit %d", seed, i, g.l.node)
			changes := g.batch(w)
			after := cutApply(w.entries, changes)
			if len(changes) == 0 || cutTooDeep(after, w.l) {
				continue
			}
			next := weighStep(t, w.hint, w.d, w.f, w.root, changes)
			w.entries = after
			w.root, w.blocks = build(after, w.l)
			if next != w.root {
				t.Fatalf("%s: ADR 0066 §3: the root is %s, want that of the second builder: %s", w.hint, cutShow(next), cutShow(w.root))
			}
		}
	}
}

// TestCheckAccepts gives Check what Splice makes in the histories of model_test.go, which
// are those of test 8 and the others of test 6.
func TestCheckAccepts(t *testing.T) {
	for _, run := range slices.Concat(modelHistories(), modelNarrow()) {
		t.Run(run.what, func(t *testing.T) {
			f := newFakeBlocks()
			d, err := newDirs(f, run.h, run.l)
			if err != nil {
				t.Fatalf("newDirs = %v, want no error", err)
			}
			var root Root
			for i, changes := range run.batches {
				root = weighStep(t, fmt.Sprintf("%s, batch %d", run.what, i), d, f, root, changes)
			}
		})
	}
}

// TestCheckShorterRange has an old top block that is full. One new name in the other half
// gives it a shorter range. It keeps its bytes and its name, so it is not in the list, and
// Check judges the bytes that it has read for the new range and sums (§11).
func TestCheckShorterRange(t *testing.T) {
	cases := []struct {
		name   string
		places []uint64 // of the pairs, which are all in the upper half
		depth  uint32   // before
		listed int
	}{
		{"a full leaf", []uint64{8}, 0, 2},
		{"a full node", []uint64{8, 12}, 1, 3},
	}
	for _, s := range cases {
		t.Run(s.name, func(t *testing.T) {
			m := cutNewMaker()
			c := weighNew(t, s.name, limits{leaf: 100, node: 2, group: 2}, m, m.pairs(s.places...), cutAdd(m.entry(cutAt(0), 0, 20)))
			kept := c.w.at(int(s.depth), Whole())
			if c.w.root.Depth != s.depth || c.next.Depth != s.depth+1 || len(c.list) != s.listed {
				t.Fatalf("the case goes from the depth %d to %d with %d blocks, want %d, %d and %d", c.w.root.Depth, c.next.Depth, len(c.list), s.depth, s.depth+1, s.listed)
			}
			if now := cutAround(blocksOf(t, c.next, c.sound, c.w.l), kept.level, cutPart(1, 1)); now.ref != kept.ref || now.r != cutPart(1, 1) {
				t.Fatalf("the case has %v with %+v in the upper half, want the old top block", now.ref, now.r)
			}
			if !maps.Equal(c.read, map[block.Ref]int{kept.ref: 1}) {
				t.Errorf("ADR 0066 §11: Check fetched %v, want only the old top block, once", c.read)
			}

			// The new top node and the root agree on a sum that is one byte too low.
			next, list := c.remake(func(p *weighPart) {
				if p.top {
					p.children[1].Sum.Bytes--
				}
			}, nil)
			next.Size--
			if err := checkRoot(next, c.w.l); err != nil {
				t.Fatalf("the case breaks a rule of §9: %v", err)
			}
			c.refused("a wrong sum of the kept block", next, list)

			// All sums and ranges are right, but the new top node gives the kept block a
			// name that is neither in the list nor in the old tree. Nobody stored it.
			found := false
			next, list = c.remake(nil, func(p *weighPart) {
				if p.level == kept.level && p.r == cutPart(1, 1) {
					found = true
					p.block.Ref.Name = rulesC(0x99, 0, 56, 0, 0, 0).Name
					p.listed = false
				}
			})
			if !found || len(list) != s.listed {
				t.Fatalf("the case has %d listed blocks, want %d without the kept one", len(list), s.listed)
			}
			c.refused("another name for the kept block", next, list)
		})
	}
}

// TestCheckLowerBlockOnTop is the example of §11: N1 has one child A, and a removal of all
// else makes A the top block. The new root does not give the number of children of A, so
// that of the old tree counts. Splice does not read A, and nor may Check.
func TestCheckLowerBlockOnTop(t *testing.T) {
	cases := []struct {
		name  string
		stay  []uint64 // the places of the pairs below A
		leave []uint64
		level int // of A
	}{
		{"a leaf", []uint64{0}, []uint64{8, 12}, 0},
		{"a node with two children", []uint64{0, 4}, []uint64{8, 10, 12, 14}, 1},
	}
	for _, s := range cases {
		t.Run(s.name, func(t *testing.T) {
			m := cutNewMaker()
			gone := m.pairs(s.leave...)
			c := weighNew(t, s.name, limits{leaf: 100, node: 2, group: 2}, m, append(m.pairs(s.stay...), gone...), cutGone(gone...))
			n1, a := c.w.at(s.level+1, cutPart(1, 0)), c.w.at(s.level, cutPart(1, 0))
			if len(n1.children) != 1 || len(a.children) != 2*s.level {
				t.Fatalf("the case has nodes with %d and %d children, want 1 and %d", len(n1.children), len(a.children), 2*s.level)
			}
			if c.next.Name != a.ref.Name || int(c.next.Depth) != s.level || len(c.list) != 0 {
				t.Fatalf("the case has the new root %s and %d blocks, want A and none", cutShow(c.next), len(c.list))
			}
			if n := c.read[a.ref]; n != 0 {
				t.Errorf("ADR 0066 §11: Check fetched A %d times, want never", n)
			}
		})
	}
}

// TestCheckEntries has new trees that are sound, but hold other entries than the old one
// after the changes: one left out, one added, or one with a wrong field.
func TestCheckEntries(t *testing.T) {
	fields := []struct {
		name string
		edit func(h fakeHasher, e *Entry)
	}{
		{"number", func(_ fakeHasher, e *Entry) { e.Number++ }},
		{"type", func(_ fakeHasher, e *Entry) { e.Type = vfs.TypeDir }},
		{"cookie", func(_ fakeHasher, e *Entry) { e.Cookie += 2 }},
		{"name", func(h fakeHasher, e *Entry) {
			e.Name = "?" + e.Name[1:]
			h[e.Name] = e.Cookie >> 7
		}},
	}
	for _, c := range weighForms(t) {
		wrong := func(cookie uint64, what string, entries []Entry) {
			t.Helper()
			slices.SortFunc(entries, func(a, b Entry) int { return cmp.Compare(a.Cookie, b.Cookie) })
			root, blocks := build(entries, c.w.l)
			c.refused(fmt.Sprintf("the entry %#x %s", cookie, what), root, c.listed(root, blocks))
		}
		for i, e := range c.after {
			wrong(e.Cookie, "is left out", slices.Delete(slices.Clone(c.after), i, i+1))
			for _, field := range fields {
				entries := slices.Clone(c.after)
				field.edit(c.m.h, &entries[i])
				wrong(e.Cookie, "has a wrong "+field.name, entries)
			}
		}
		for _, p := range []uint64{0, 6, 9, 14} {
			e := c.m.entry(cutAt(p)+2, 0, 20)
			wrong(e.Cookie, "is added", append(slices.Clone(c.after), e))
		}
		for i, change := range c.changes {
			others := slices.Delete(slices.Clone(c.changes), i, i+1)
			wrong(change.Cookie, "is as before its change", cutApply(c.w.entries, others))
		}
	}
}

// TestCheckOldRoot gives the old root as the new one, with an empty list.
func TestCheckOldRoot(t *testing.T) {
	for _, c := range weighForms(t) {
		c.refused("the old root", c.w.root, nil)
	}
	// Here not even the sums change.
	c := weighDeep(t, 0)
	if c.next.Size != c.w.root.Size || c.next.Count != c.w.root.Count {
		t.Fatalf("the case has other sums after the changes: %s", cutShow(c.next))
	}
	c.refused("the old root with equal sums", c.w.root, nil)
}

// TestCheckKeptLeaf has two leaves with a change, of which one has its old name. All sums
// are right.
func TestCheckKeptLeaf(t *testing.T) {
	for _, places := range [][]uint64{{0, 2}, {0, 8}} {
		for i := range places {
			c := weighDeep(t, places...)
			others := slices.Delete(slices.Clone(c.changes), i, i+1)
			root, blocks := build(cutApply(c.w.entries, others), c.w.l)
			if root.Size != c.next.Size || root.Count != c.next.Count || root == c.w.root {
				t.Fatalf("the case has the root %s, want other blocks and equal sums", cutShow(root))
			}
			c.refused("a leaf with a change has its old name", root, c.listed(root, blocks))
		}
	}
}

// TestCheckMissing leaves out one block of the list. The bucket has it all the same, and
// refused holds that Check does not ask for it.
func TestCheckMissing(t *testing.T) {
	for _, c := range weighForms(t) {
		c.w.f.store(c.list)
		for i := range c.list {
			c.refused("a block is missing", c.next, slices.Delete(slices.Clone(c.list), i, i+1))
		}
	}
}

// TestCheckNextSums has a root with one wrong sum, which no rule of §9 refuses.
func TestCheckNextSums(t *testing.T) {
	edits := []struct {
		name string
		tree bool // only for a tree
		edit func(r *Root)
	}{
		{"size one too high", false, func(r *Root) { r.Size++ }},
		{"size one too low", false, func(r *Root) { r.Size-- }},
		{"count one too high", false, func(r *Root) { r.Count++ }},
		{"count one too low", false, func(r *Root) { r.Count-- }},
		{"depth one too high", true, func(r *Root) { r.Depth++ }},
	}
	for _, c := range weighForms(t) {
		if c.w.hint == "Inline" {
			continue // its sums and its entries are judged together by §9
		}
		for _, e := range edits {
			if e.tree && c.next.Depth == 0 {
				continue
			}
			next := c.next
			e.edit(&next)
			if err := checkRoot(next, c.w.l); err != nil {
				t.Fatalf("%s, %s: the case breaks a rule of §9: %v", c.w.hint, e.name, err)
			}
			c.refused(e.name, next, c.list)
		}
	}
}

// TestCheckNextRefused has a root that CheckRoot refuses. Check gives ErrMismatch, and
// looks at no block first.
func TestCheckNextRefused(t *testing.T) {
	edits := []struct {
		name string
		edit func(r *Root)
	}{
		{"depth 4", func(r *Root) { r.Depth = 4 }},
		{"count 0", func(r *Root) { r.Count = 0 }},
		{"a byte after the inline entries", func(r *Root) { r.Inline[InlineSize-1] = 1 }},
	}
	for _, c := range weighForms(t) {
		for _, e := range edits {
			next := c.next
			e.edit(&next)
			if checkRoot(next, c.w.l) == nil {
				t.Fatalf("%s, %s: the case has a root that §9 accepts", c.w.hint, e.name)
			}
			c.refused(e.name, next, c.list)
			if n := c.w.asked(); n != 0 {
				t.Errorf("%s, %s: ADR 0066 §11: there were %d fetches, want none", c.w.hint, e.name, n)
			}
		}
	}
}

// TestCheckFalseSums has an old tree with false sums, as TestSpliceFalseSums. The new
// root is what a Splice would give that trusts them. The false node is unchanged and has
// two children, so point 1 and point 2 of §11 alone would let it pass.
func TestCheckFalseSums(t *testing.T) {
	f, m := newFakeBlocks(), cutNewMaker()
	l := limits{leaf: 200, node: 2, group: 2}
	b := cutFalseTree{t, f, l}
	e := m.entry(cutAt(0), 0, 20)
	low, _ := b.sound(1, cutPart(1, 0), e)
	bad := b.node(1, cutPart(1, 1),
		rulesC(0x51, cutPart(2, 2).Start, 54, 0, 110, 4),
		rulesC(0x52, cutPart(2, 3).Start, 54, 0, 110, 4))
	top := b.node(2, Whole(), low,
		Child{Name: bad.Name, Range: cutPart(1, 1), Sum: Sum{Nodes: 2, Bytes: 190, Count: 8}})
	old := Root{Size: 210, Count: 9, Depth: 2, Name: top.Name}
	next := Root{Size: 190, Count: 8, Depth: 1, Name: bad.Name}
	if checkRoot(old, l) != nil || checkRoot(next, l) == nil {
		t.Fatalf("the case wants a sound old root and a wrong new one: %v, %v", checkRoot(old, l), checkRoot(next, l))
	}
	d, err := newDirs(f, m.h, l)
	if err != nil {
		t.Fatalf("newDirs = %v, want no error", err)
	}
	if err := d.Check(context.Background(), old, cutGone(e), next, nil); !errors.Is(err, ErrMismatch) {
		t.Errorf("ADR 0066 §11: Check = %v, want ErrMismatch", err)
	}
	if n := len(f.fetched()); n != 0 {
		t.Errorf("ADR 0066 §11: %d blocks were fetched, want none", n)
	}
}

// TestCheckSums has a node that says wrong sums of unchanged children. Two that cancel
// out leave the total of the node right. No total has the number of children.
func TestCheckSums(t *testing.T) {
	leaves := func(t *testing.T) *weighCase {
		m := cutNewMaker()
		entries := weighEntries(m, 0, 4, 8, 12)
		return weighNew(t, "leaves", limits{leaf: 100, node: 4, group: 2}, m, entries, weighNumbers(entries, 0))
	}
	nodes := func(t *testing.T) *weighCase { return weighDeep(t, 0) }
	cases := []struct {
		name string
		make func(t *testing.T) *weighCase
		edit func(a, b *Sum) // of the last two children of the top node, which are unchanged
	}{
		{"the bytes of two leaves", leaves, func(a, b *Sum) { a.Bytes++; b.Bytes-- }},
		{"the counts of two leaves", leaves, func(a, b *Sum) { a.Count++; b.Count-- }},
		{"the bytes of two nodes", nodes, func(a, b *Sum) { a.Bytes++; b.Bytes-- }},
		{"the counts of two nodes", nodes, func(a, b *Sum) { a.Count++; b.Count-- }},
		{"one child too many in a node", nodes, func(_, b *Sum) { b.Nodes++ }},
		{"one child too few in a node", nodes, func(_, b *Sum) { b.Nodes-- }},
	}
	for _, s := range cases {
		t.Run(s.name, func(t *testing.T) {
			c := s.make(t)
			next, list := c.remake(func(p *weighPart) {
				if p.top {
					n := len(p.children)
					s.edit(&p.children[n-2].Sum, &p.children[n-1].Sum)
				}
			}, nil)
			c.refused(s.name, next, list)
		})
	}
}

// TestCheckOnlyChild keeps a node with one child while its range grows. Its only child
// then has too short a range (§11).
func TestCheckOnlyChild(t *testing.T) {
	m := cutNewMaker()
	gone := m.pairs(4, 6)
	c := weighNew(t, "a node with one child", limits{leaf: 100, node: 2, group: 2}, m, append(m.pairs(0, 8, 12), gone...), cutGone(gone...))
	kept := c.w.at(1, cutPart(2, 0))
	if len(kept.children) != 1 {
		t.Fatalf("the case has a node with %d children, want 1", len(kept.children))
	}
	found := false
	next, list := c.remake(nil, func(p *weighPart) {
		if p.level == 1 && p.r == cutPart(1, 0) {
			found = true
			p.block.Ref, p.listed = kept.ref, false
		}
	})
	if !found {
		t.Fatal("the case has no node for the lower half after the changes")
	}
	c.refused("the node is kept", next, list)
}

// weighEach gives edit each listed block of the new tree, one at a time. judge gets the
// level of the block, and the new tree with that one fault.
func weighEach(t *testing.T, c *weighCase, edit func(p *weighPart), judge func(level int, next Root, list []tree.Block)) {
	t.Helper()
	var parts []weighPart
	next, list := c.remake(nil, func(p *weighPart) {
		if p.listed {
			parts = append(parts, *p)
		}
	})
	if next != c.next || len(list) != len(c.list) {
		t.Fatalf("the case makes the root %s again, want %s", cutShow(next), cutShow(c.next))
	}
	for _, at := range parts {
		next, list := c.remake(nil, func(p *weighPart) {
			if p.level == at.level && p.r == at.r {
				edit(p)
			}
		})
		judge(at.level, next, list)
	}
}

// TestCheckOldName has new bytes in the list under the name that the block had before,
// and the node above names it so too. The block layer would store nothing for that name.
func TestCheckOldName(t *testing.T) {
	// The first node has two changed leaves, and the last one has one. So a node is still
	// new if the first leaf has its old name, and the top node is always new.
	c := weighDeep(t, 0, 2, 8)
	levels := map[int]int{}
	weighEach(t, c, func(p *weighPart) {
		p.block.Ref, p.listed = c.w.at(p.level, p.r).ref, true
	}, func(level int, next Root, list []tree.Block) {
		levels[level]++
		c.refused(fmt.Sprintf("an old name at level %d", level), next, list)
	})
	if levels[0] != 3 || levels[1] != 2 || levels[2] != 1 {
		t.Errorf("the case has the listed blocks %v by level, want 3 leaves and 3 nodes", levels)
	}
}

// TestCheckOtherName has a listed block under a name that is that of no block.
func TestCheckOtherName(t *testing.T) {
	for _, c := range weighForms(t) {
		if c.w.hint == "Inline" {
			continue // it has no block
		}
		weighEach(t, c, func(p *weighPart) {
			p.block.Ref.Name = rulesC(0x99, 0, 56, 0, 0, 0).Name
		}, func(level int, next Root, list []tree.Block) {
			c.refused(fmt.Sprintf("a wrong name at level %d", level), next, list)
		})
	}
}

// TestCheckListedMalformed has a listed block that does not decode. Its name is right. One
// of a later version is ErrMismatch too: strata makes only version 1, so it is no newer
// block of the bucket (ADR 0064 §12, ADR 0067 §3).
func TestCheckListedMalformed(t *testing.T) {
	for _, bad := range []struct {
		what   string
		offset int
		value  byte
	}{
		{"a malformed block", 8, 1},
		{"a block of a later version", 4, fakeLater},
	} {
		for _, c := range weighForms(t) {
			if c.w.hint == "Inline" {
				continue // it has no block
			}
			weighEach(t, c, func(p *weighPart) {
				p.block = weighBlock(t, p.block.Ref.Kind, rulesPatch(p.block.Plaintext, bad.offset, bad.value))
			}, func(level int, next Root, list []tree.Block) {
				c.refused(fmt.Sprintf("%s at level %d", bad.what, level), next, list)
			})
		}
	}
}

// TestCheckListedTwice has one Ref twice in the list, with equal and with other bytes. The
// second one is once the last of the list, and once the first. Nothing is fetched.
func TestCheckListedTwice(t *testing.T) {
	for _, c := range weighForms(t) {
		for _, b := range c.list {
			for _, more := range []struct {
				name  string
				block tree.Block
			}{
				{"twice with equal bytes", b},
				{"twice with other bytes", tree.Block{Ref: b.Ref, Plaintext: rulesPatch(b.Plaintext, 8, 1)}},
			} {
				one := []tree.Block{more.block}
				for _, list := range [][]tree.Block{slices.Concat(c.list, one), slices.Concat(one, c.list)} {
					c.refused(more.name, c.next, list)
					if n := c.w.asked(); n != 0 {
						t.Errorf("%s, %s: ADR 0066 §11: there were %d fetches, want none", c.w.hint, more.name, n)
					}
				}
			}
		}
	}
}

// TestCheckListedUnneeded has a sound block in the list that the new tree does not hold.
func TestCheckListedUnneeded(t *testing.T) {
	for _, c := range weighForms(t) {
		p, err := encodeLeaf(Whole(), []Entry{c.m.entry(cutAt(3), 0, 40)}, c.w.l)
		if err != nil {
			t.Fatalf("a block of the case: %v", err)
		}
		extra := []tree.Block{weighBlock(t, seal.KindDirent, p)}
		for _, b := range c.w.tree() {
			if _, kept := c.sound[b.ref]; !kept {
				extra = append(extra, tree.Block{Ref: b.ref, Plaintext: c.w.blocks[b.ref]})
			}
		}
		for _, b := range extra {
			what := fmt.Sprintf("%v is listed and not needed", b.Ref)
			one := []tree.Block{b}
			c.refused(what, c.next, slices.Concat(c.list, one))
			c.refused(what, c.next, slices.Concat(one, c.list))
		}
	}
}

// TestCheckConflict has changes whose Old the old directory does not hold. The new tree
// is what they lead to. That is ErrMismatch here, and not ErrConflict.
func TestCheckConflict(t *testing.T) {
	for _, c := range weighForms(t) {
		sound := c.changes
		first := sound[0]
		number, absent := first, first
		number.Old.Number += 5
		absent.Old = Entry{}
		nothing := cutGone(c.m.entry(cutAt(10), 0, 30))
		for _, wrong := range []struct {
			name    string
			changes []Change
		}{
			{"Old has another number", slices.Concat([]Change{number}, sound[1:])},
			{"Old is absent where an entry is", slices.Concat([]Change{absent}, sound[1:])},
			{"Old is where nothing is", cutBatch(sound, nothing)},
		} {
			c.changes = wrong.changes
			c.refused(wrong.name, c.next, c.list)
			if err := c.run(c.next, c.list); errors.Is(err, ErrConflict) {
				t.Errorf("%s, %s: ADR 0066 §11: Check = %v, want no ErrConflict", c.w.hint, wrong.name, err)
			}
		}
	}
}

// TestCheckInvalid has changes that step 1 of Splice refuses, also none at all. The new
// root is the old one, which is sound. Nothing is fetched.
func TestCheckInvalid(t *testing.T) {
	for _, c := range weighForms(t) {
		first := c.changes[0]
		low, high := cutAdd(c.m.entry(cutAt(9), 1, 20)), cutAdd(c.m.entry(cutAt(10), 0, 20))
		number := first
		number.New.Number = 1
		for _, wrong := range []struct {
			name    string
			changes []Change
		}{
			{"no changes, nil", nil},
			{"no changes, empty", []Change{}},
			{"Old and New are equal", cutSwap(first.Old, first.Old)},
			{"changes that descend", slices.Concat(high, low)},
			{"two changes of one cookie", []Change{first, first}},
			{"number 1", []Change{number}},
		} {
			c.changes = wrong.changes
			if err := c.run(c.w.root, nil); !errors.Is(err, ErrInvalid) {
				t.Errorf("%s, %s: ADR 0066 §11: Check = %v, want ErrInvalid", c.w.hint, wrong.name, err)
			}
			if n := c.w.asked(); n != 0 {
				t.Errorf("%s, %s: ADR 0066 §11: there were %d fetches, want none", c.w.hint, wrong.name, n)
			}
		}
	}
}

// TestCheckInvalidEntry has one entry that step 1 of Splice refuses, once as Old and once
// as New. The hasher agrees with the cookie, but for the case of the hash, so no other
// rule refuses the entry. Nothing is fetched.
func TestCheckInvalidEntry(t *testing.T) {
	m := cutNewMaker()
	entries := weighEntries(m, 0, 4, 8, 12)
	c := weighNew(t, "one wrong entry", limits{leaf: 100, node: 4, group: 2}, m, entries, weighNumbers(entries, 0))
	good := m.entry(cutAt(9), 0, 30)
	named := func(name string) Entry {
		e := good
		e.Name = name
		m.h[name] = cutAt(9)
		return e
	}
	moved := good
	moved.Cookie += 128
	for _, wrong := range []struct {
		name   string
		cookie uint64 // of the change
		entry  Entry
	}{
		{"the cookie is not that of the change", good.Cookie + 1, good},
		{"an empty name", good.Cookie, named("")},
		{"a name of 256 bytes", good.Cookie, named(strings.Repeat("x", 256))},
		{"the hash of the name is not that of the cookie", moved.Cookie, moved},
	} {
		for _, side := range []struct {
			name   string
			change Change
		}{
			{"Old", Change{Cookie: wrong.cookie, Old: wrong.entry}},
			{"New", Change{Cookie: wrong.cookie, New: wrong.entry}},
		} {
			c.changes = []Change{side.change}
			if err := c.run(c.w.root, nil); !errors.Is(err, ErrInvalid) {
				t.Errorf("%s: %s: ADR 0066 §11: Check = %v, want ErrInvalid", side.name, wrong.name, err)
			}
			if n := c.w.asked(); n != 0 {
				t.Errorf("%s: %s: ADR 0066 §11: there were %d fetches, want none", side.name, wrong.name, n)
			}
		}
	}
}

// TestCheckOrder has several wrong arguments. Check judges next, then the old root, then
// the changes, and then if a Ref is in the list twice, all before any fetch (§11).
func TestCheckOrder(t *testing.T) {
	c := weighDeep(t, 0)
	badNext, badOld := c.next, c.w.root
	badNext.Depth, badOld.Depth = 4, 4
	twice := slices.Concat(c.list, c.list[:1])
	mismatch := func(err error) bool { return errors.Is(err, ErrMismatch) }
	malformed := func(err error) bool { return fakeMalformed(err, block.Ref{}, RuleRootDepth) }
	invalid := func(err error) bool { return errors.Is(err, ErrInvalid) }
	cases := []struct {
		name    string
		old     Root
		changes []Change
		next    Root
		list    []tree.Block
		want    string
		right   func(error) bool
	}{
		{"all four", badOld, nil, badNext, twice, "ErrMismatch", mismatch},
		{"all but next", badOld, nil, c.next, twice, "a *MalformedError", malformed},
		{"only the old root", badOld, c.changes, c.next, c.list, "a *MalformedError", malformed},
		{"the changes and the list", c.w.root, nil, c.next, twice, "ErrInvalid", invalid},
		{"only the list", c.w.root, c.changes, c.next, twice, "ErrMismatch", mismatch},
	}
	for _, o := range cases {
		c.w.f.reset()
		if err := c.w.d.Check(context.Background(), o.old, o.changes, o.next, o.list); !o.right(err) {
			t.Errorf("%s: ADR 0066 §11: Check = %v, want %s", o.name, err, o.want)
		}
		if n := c.w.asked(); n != 0 {
			t.Errorf("%s: ADR 0066 §11: there were %d fetches, want none", o.name, n)
		}
	}
}

// weighReads is cases in which Check reads blocks of the old tree for each reason: they
// are on the way to a change, are joined, have one child, or go into the record.
func weighReads() []func(t *testing.T) *weighCase {
	cases := []func(t *testing.T) *weighCase{
		func(t *testing.T) *weighCase { return weighDeep(t, 0, 8) },
		func(t *testing.T) *weighCase {
			m := cutNewMaker()
			gone := m.pairs(4, 6)
			return weighNew(t, "the range of a node grows", limits{leaf: 100, node: 2, group: 2}, m, append(m.pairs(0, 8, 12), gone...), cutGone(gone...))
		},
		func(t *testing.T) *weighCase {
			m := cutNewMaker()
			gone := m.pairs(8)
			entries := append([]Entry{m.entry(cutAt(0), 0, 50)}, gone...)
			return weighNew(t, "a leaf goes into the record", limits{leaf: 100, node: 4, group: 2}, m, entries, cutGone(gone...))
		},
	}
	for _, side := range cutSides() {
		cases = append(cases, func(t *testing.T) *weighCase {
			m := cutNewMaker()
			entries, _, bad := side.make(m)
			return weighNew(t, side.name+" is joined", limits{leaf: 100, node: side.node, group: 2}, m, entries, bad["a removal after which P fits"])
		})
	}
	return cases
}

// TestCheckDamage has one bad block in the old tree, and a sound new tree. If Check reads
// the block, the error is that of the block. Else the new tree passes.
func TestCheckDamage(t *testing.T) {
	losses := append(cutLosses(), cutLoss{"failing", errors.New("the store is down")})
	read, unread := 0, 0
	for _, fresh := range weighReads() {
		for i := range fresh(t).w.tree() {
			for _, how := range losses {
				c := fresh(t)
				b := c.w.tree()[i]
				row := cutRow(b, c.next, blocksOf(t, c.next, c.sound, c.w.l), c.changes)
				if must := row == cutOnWay || row == cutLeafJoined || row == cutLeafInline; must && c.read[b.ref] == 0 {
					t.Errorf("%s: ADR 0066 §11: Check did not read %v, which is %s", c.w.hint, b.ref, row)
				}
				if c.read[b.ref] > 0 && !cutFetched[row] {
					t.Errorf("%s: ADR 0066 §11: Check read %v (%s), which Splice does not fetch", c.w.hint, b.ref, row)
				}

				cause := c.w.lose(b, how)
				err := c.run(c.next, c.list)
				if c.read[b.ref] == 0 {
					unread++
					if err != nil {
						t.Errorf("%s, %s: ADR 0066 §11: Check = %v, want no error, since it need not read %v", c.w.hint, how.name, err, b.ref)
					}
					continue
				}
				read++
				right := err == cause
				if cause == nil {
					right = fakeMalformed(err, b.ref, how.rule())
				}
				if !right {
					t.Errorf("%s, %s: ADR 0066 §11: Check = %v, want the error of the block %v itself", c.w.hint, how.name, err, b.ref)
				}
				var lost *LostError
				if errors.Is(err, ErrMismatch) || errors.As(err, &lost) {
					t.Errorf("%s, %s: ADR 0066 §11: Check = %v, want neither ErrMismatch nor a *LostError", c.w.hint, how.name, err)
				}
			}
		}
	}
	if read == 0 || unread == 0 {
		t.Errorf("%d bad blocks were read and %d were not, so the test shows too little", read, unread)
	}
}

// TestCheckDamageAndMismatch has one bad block in the old tree, and a new tree that is
// wrong. Check gives ErrMismatch or the error of the block, and never nil. Which of them
// comes is open (§11).
func TestCheckDamageAndMismatch(t *testing.T) {
	losses := append(cutLosses(), cutLoss{"failing", errors.New("the store is down")})
	for _, fresh := range weighReads() {
		for i := range fresh(t).w.tree() {
			for _, how := range losses {
				c := fresh(t)
				b := c.w.tree()[i]
				cause := c.w.lose(b, how)
				judge := func(what string, next Root, list []tree.Block) {
					t.Helper()
					err := c.run(next, list)
					plain := cause != nil && err == cause || cause == nil && fakeMalformed(err, b.ref, how.rule())
					if !plain && !errors.Is(err, ErrMismatch) {
						t.Errorf("%s, %s, %s: ADR 0066 §11: Check = %v, want ErrMismatch or the error of %v", c.w.hint, how.name, what, err, b.ref)
					}
				}
				judge("the old root", c.w.root, nil)
				for n, e := range c.after {
					root, blocks := build(slices.Delete(slices.Clone(c.after), n, n+1), c.w.l)
					judge(fmt.Sprintf("the entry %#x is left out", e.Cookie), root, c.listed(root, blocks))
				}
			}
		}
	}
}

// TestCheckNameFails has a Name that fails, for the leaves or for the nodes of the list.
// Its error passes unchanged (§11).
func TestCheckNameFails(t *testing.T) {
	for _, kind := range []seal.Kind{seal.KindDirent, seal.KindIndirect} {
		c := weighDeep(t, 0, 8)
		down := errors.New("no name")
		c.w.gate(c.m.h).name = func(k seal.Kind) error {
			if k == kind {
				return down
			}
			return nil
		}
		if err := c.run(c.next, c.list); err != down {
			t.Errorf("ADR 0066 §11: Check = %v if Name fails for the kind %v, want its error itself", err, kind)
		}
	}
}

// TestCheckContext ends the ctx before the call, and at each fetch.
func TestCheckContext(t *testing.T) {
	c := weighDeep(t, 0, 8)
	total := int32(0)
	for _, n := range c.read {
		total += int32(n)
	}
	for at := int32(0); at <= total; at++ {
		ctx, end := context.WithCancel(context.Background())
		if at == 0 {
			end()
		}
		var calls atomic.Int32
		c.w.f.onFetch(func(context.Context, block.Ref) {
			if calls.Add(1) == at {
				end()
			}
		})
		c.w.ctx = ctx
		if err := c.run(c.next, c.list); err != context.Canceled {
			t.Errorf("ADR 0066 §11: Check = %v if the ctx ends at fetch %d of %d, want the bare context.Canceled", err, at, total)
		}
		end()
	}
}
