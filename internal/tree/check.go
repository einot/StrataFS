package tree

// The check of a new tree against the old one and the change. It is written from
// ADR 0064 §6 and not from the splice, and shares no code with it, so that one
// fault is not in both. It knows the length of a slot, and nothing of ranges,
// cells and capacities.
//
// Where something cannot be, the answer is ErrMismatch: a save that is refused
// loses nothing, and one that is wrongly let through loses a file.

import (
	"bytes"
	"context"
	"math"

	"strata/internal/block"
	"strata/internal/seal"
)

// noEnd is the end of a hole that nothing follows, and the start of a chunk that
// is not there. It is above every offset, since a file ends at 2^62 at most.
const noEnd uint64 = math.MaxUint64

// Check returns nil if next, with blocks, is the file old after e, and changes
// nothing. It must run before the first Store of a block, and before anything
// names next. With e.Keep 0 it does not look at old. It keeps none of its
// arguments.
//
// It compares every byte that the change can reach: each chunk of e, the slot at
// e.Keep, and what must be a hole. Everything else must have the names and spans
// that the old tree has. Each new node must be in blocks, or be the old node of
// the same place, and must describe its children as they are.
//
// The errors say whom to blame:
//   - ErrMismatch: strata. The new tree or the list is wrong, so nothing of the
//     file may be stored. The same splice would fail again.
//   - ErrInvalid: the caller. e breaks its contract.
//   - A *MalformedError: the bucket. The old root, or an old block, breaks a rule
//     of ADR 0064 §8. It has the zero Ref for the root.
//   - Any other error is that of Fetch or Name, as it is.
//
// It does not find a wrong e, an old tree that was already wrong, or a tree with
// the right bytes whose nodes are not those of the grid. It also does not find a
// chunk whose Ref is not the name of its bytes, or a block of the list that
// next does not need (ADR 0064 §6).
func (t *Trees) Check(ctx context.Context, old Root, e Edit, next Root, blocks []Block) error {
	if e.Keep > 0 {
		if err := t.layout.CheckRoot(old); err != nil {
			return err
		}
	} else {
		// A file whose root is malformed can be repaired by a truncate to 0.
		old = Root{}
	}
	if !t.layout.validEdit(old.Size, e) {
		return ErrInvalid
	}
	// The error of CheckRoot would blame the bucket for a root that strata made.
	if t.layout.CheckRoot(next) != nil || next.Size != e.Size {
		return ErrMismatch
	}
	if e.Keep > 0 && len(e.Chunks) == 0 && e.Keep == e.Size && e.Keep == old.Size {
		if next != old {
			return ErrMismatch
		}
		return nil
	}

	list := make(map[block.Ref][]byte, len(blocks))
	for _, b := range blocks {
		// Two chunks with one name would each be found here, but Store uploads
		// only the first and takes the second for known. So a repeat is refused,
		// also with equal bytes: a correct splice makes none.
		if _, ok := list[b.Ref]; ok {
			return ErrMismatch
		}
		list[b.Ref] = b.Plaintext
	}

	c := &check{
		trees:   t,
		ctx:     ctx,
		edit:    e,
		oldSize: old.Size,
		used:    next.Used,
		list:    list,
		old:     cursor{root: t.layout.rootPlace(old)},
		next:    cursor{root: t.layout.rootPlace(next)},
	}
	return c.run()
}

// validEdit reports whether e keeps the contract of Edit for an old file of
// oldSize bytes.
func (l Layout) validEdit(oldSize uint64, e Edit) bool {
	if e.Size > l.MaxSize() || e.Keep > e.Size || e.Keep > oldSize {
		return false
	}
	slots := e.Size / l.slot
	if e.Size%l.slot != 0 {
		slots++
	}
	for i, c := range e.Chunks {
		if i > 0 && c.Index <= e.Chunks[i-1].Index {
			return false
		}
		// Index is compared first, so the product is below Size and cannot wrap.
		if c.Index >= slots || uint64(len(c.Data)) != min(l.slot, e.Size-c.Index*l.slot) {
			return false
		}
	}
	return true
}

// place is what one tree has at an offset: a hole, a leaf or a node.
type place struct {
	start, end uint64
	name       seal.Name // the zero name for a hole and for inline content
	inline     []byte    // the bytes of an inline root, which is a leaf without a name
	level      int       // that of a node; -1 for a hole and a leaf, which are below every node
	want       Expect    // of a node; its Span is end-start
}

func (p place) isNode() bool {
	return p.level >= 0
}

func (p place) isHole() bool {
	return !p.isNode() && p.inline == nil && p.name == seal.Name{}
}

// isLeaf reports whether p is a leaf with a name.
func (p place) isLeaf() bool {
	return !p.isNode() && p.name != seal.Name{}
}

// holeFrom is a hole at p that nothing follows.
func holeFrom(p uint64) place {
	return place{start: p, end: noEnd, level: -1}
}

// rootPlace is the place of a root that CheckRoot has accepted.
func (l Layout) rootPlace(r Root) place {
	p := place{end: r.Size, name: r.Name, level: -1}
	switch {
	case r.Depth > 0:
		p.level = int(r.Depth) - 1
		p.want = Expect{Level: p.level, Span: r.Size, Last: true, Top: true}
	case l.inline && r.Size > 0 && r.Size <= InlineSize:
		p.inline = r.Inline[:r.Size]
	}
	return p
}

// frame is an opened node, and the entry that its cursor has reached.
type frame struct {
	node  Node
	last  bool   // the node reaches the end of its file
	index int    // the current entry
	start uint64 // where that entry begins
}

// cursor goes through one tree in the order of the file. It opens nothing by
// itself.
type cursor struct {
	root place
	path []frame // the opened nodes, from the top
}

// at moves the cursor to p, which is never below the last one, and returns the
// place that holds p. It lets go of each node that ends at or before p.
func (c *cursor) at(p uint64) place {
	for len(c.path) > 0 {
		f := &c.path[len(c.path)-1]
		for f.index < f.node.Len() {
			e := f.node.Entry(f.index)
			end := f.start + e.Span
			if end > p {
				return f.place(e, end)
			}
			f.index++
			f.start = end
		}
		// Without this the array would still hold the plaintext.
		*f = frame{}
		c.path = c.path[:len(c.path)-1]
	}
	if p >= c.root.end {
		return holeFrom(p)
	}
	return c.root
}

// place is that of the current entry e, which ends at end.
func (f *frame) place(e Entry, end uint64) place {
	p := place{start: f.start, end: end, name: e.Name, level: -1}
	if f.node.level > 0 && !e.Hole() {
		p.level = f.node.level - 1
		p.want = Expect{
			Level: p.level,
			Span:  e.Span,
			Last:  f.last && f.index == f.node.Len()-1,
			Child: e.Child,
		}
	}
	return p
}

// open puts the node at p, which is where the cursor is, on the path.
func (c *cursor) open(p place, n Node) {
	c.path = append(c.path, frame{node: n, last: p.want.Last, start: p.start})
}

// check is one call of Check. Only the cursors change.
type check struct {
	trees   *Trees
	ctx     context.Context
	edit    Edit
	oldSize uint64
	used    uint64 // of the new root
	list    map[block.Ref][]byte
	old     cursor
	next    cursor
}

// run goes through both trees side by side. Each turn moves p forward, or opens
// a node and so goes a level down. So it ends.
func (c *check) run() error {
	changed := 0 // the next chunk of the edit
	for p := uint64(0); p < c.edit.Size; {
		chunk := noEnd
		var data []byte
		if changed < len(c.edit.Chunks) {
			chunk = c.edit.Chunks[changed].Index * c.trees.layout.slot
			data = c.edit.Chunks[changed].Data
		}

		// Both are moved before anything is fetched, so that no node is held
		// that ends here.
		n, o := c.next.at(p), c.oldAt(p)
		if !n.isHole() && n.start != p || !o.isHole() && o.start != p {
			return ErrMismatch
		}

		if n.isNode() || o.isNode() {
			if c.canSkip(n, o, chunk) {
				p = n.end
				continue
			}
			if err := c.openHigher(n, o); err != nil {
				return err
			}
			continue
		}

		to, err := c.compare(n, o, p, chunk, data)
		if err != nil {
			return err
		}
		if to <= p {
			return ErrMismatch
		}
		if p == chunk {
			changed++
		}
		p = to
	}
	// No step goes past a chunk, so none can be left.
	if changed != len(c.edit.Chunks) {
		return ErrMismatch
	}
	return nil
}

// oldAt is the place of the old tree at p, as the edit leaves it: from Keep on
// there is only a hole.
//
// An old hole that reaches Keep therefore has no end. If it kept its own, which
// is the old size, the comparison would stop there. That can be inside a slot,
// and a correct growth of a file that ends in a hole would be refused. A hole
// that ends before Keep keeps its end, because old bytes can follow it.
func (c *check) oldAt(p uint64) place {
	o := c.old.at(p)
	if p >= c.edit.Keep || o.isHole() && o.end >= c.edit.Keep {
		return holeFrom(p)
	}
	return o
}

// canSkip reports whether the nodes n and o are the same subtree, and the edit
// changes nothing in it. chunk is where the next chunk begins.
//
// Both exceptions are for a change that the splice forgot, which looks like
// equal trees: a chunk that is under the node, and a cut that goes through it.
// A node that ends at Keep has lost nothing.
//
// The comparison of want includes Last. A node that ended the old file can have
// a short last leaf, which is wrong once the file goes on after it. It includes
// Top too, but two top nodes have to be ruled out here: no entry says their
// shape, and the used of the new one is still to be compared.
func (c *check) canSkip(n, o place, chunk uint64) bool {
	if !n.isNode() || !o.isNode() || n.want.Top || o.want.Top {
		return false
	}
	if n.want != o.want || n.name != o.name || n.start != o.start || n.end != o.end {
		return false
	}
	cut := n.end > c.edit.Keep && c.edit.Keep < c.oldSize
	return chunk >= n.end && !cut
}

// openHigher opens the one of n and o that has the higher level, or both if they
// have the same. To open both always could fetch an old node that the splice did
// not need, and a correct write next to a damaged node would then be refused.
func (c *check) openHigher(n, o place) error {
	if o.level > n.level {
		node, err := c.trees.fetchNode(c.ctx, o.name, o.want)
		if err != nil {
			return err
		}
		c.old.open(o, node)
		return nil
	}

	// The new node is judged first, so that the bucket is not blamed for a fault
	// of strata.
	node, listed, err := c.listed(n)
	if err != nil {
		return err
	}
	if n.level > o.level {
		// The old tree has no node of this level here, so nobody stored it.
		if !listed {
			return ErrMismatch
		}
		c.next.open(n, node)
		return nil
	}

	if !listed && !c.isOldNode(n, o) {
		return ErrMismatch
	}
	oldNode, err := c.trees.fetchNode(c.ctx, o.name, o.want)
	if err != nil {
		return err
	}
	if !listed {
		// The block is right as the old tree names it. If it is wrong as the new
		// tree does, the splice should not have kept it.
		node, err = c.trees.layout.DecodeNode(oldNode.plaintext, n.want)
		if err != nil || !c.isSound(n, node) {
			return ErrMismatch
		}
	}
	c.old.open(o, oldNode)
	c.next.open(n, node)
	return nil
}

// listed returns the new node n from the list, judged, and false if it is not
// there.
func (c *check) listed(n place) (Node, bool, error) {
	ref := block.Ref{Kind: seal.KindIndirect, Name: n.name}
	plaintext, ok := c.list[ref]
	if !ok {
		return Node{}, false, nil
	}
	node, err := c.trees.layout.DecodeNode(plaintext, n.want)
	if err != nil {
		return Node{}, false, ErrMismatch
	}
	// This comes after DecodeNode, because the block layer refuses to name a
	// node that is too long, and its error would hide the ErrMismatch.
	named, err := c.trees.blocks.Name(seal.KindIndirect, plaintext)
	if err != nil {
		return Node{}, false, err
	}
	if named != ref || !c.isSound(n, node) {
		return Node{}, false, ErrMismatch
	}
	return node, true, nil
}

// isOldNode reports whether n is the old node o of the same level, as far as
// their parents say. No entry says the shape of a top node. For an old one it is
// judged after the fetch, when the node is decoded as n. For a new one there is
// only the used of the root.
func (c *check) isOldNode(n, o place) bool {
	if n.name != o.name || n.start != o.start || n.end != o.end {
		return false
	}
	switch {
	case o.want.Top:
		return true
	case n.want.Top:
		return o.want.Child.Used == c.used
	}
	return n.want.Child == o.want.Child
}

// isSound reports whether the new node keeps the rules that DecodeNode does not
// know. The used of a top node is that of the root. At level 0 each leaf is one
// slot, and each hole is whole slots, but for the end of the file. A leaf that
// was not filled when the file grew still reads right, but the next splice would
// refuse the tree (ADR 0064 §6, point 10).
func (c *check) isSound(n place, node Node) bool {
	if n.want.Top && node.Shape().Used != c.used {
		return false
	}
	if n.level > 0 {
		return true
	}
	slot := c.trees.layout.slot
	start := n.start
	for i := range node.Len() {
		e := node.Entry(i)
		if start%slot != 0 || start >= c.edit.Size {
			return false
		}
		end := start + e.Span
		if e.Hole() {
			if end%slot != 0 && end != c.edit.Size {
				return false
			}
		} else if e.Span != min(slot, c.edit.Size-start) {
			return false
		}
		start = end
	}
	return true
}

// compare judges the slot at p, or as many as n and o cover alike, and returns
// where the next turn begins. Neither n nor o is a node. data is the chunk that
// begins at chunk.
func (c *check) compare(n, o place, p, chunk uint64, data []byte) (uint64, error) {
	slot, keep, size := c.trees.layout.slot, c.edit.Keep, c.edit.Size
	if p%slot != 0 {
		return 0, ErrMismatch
	}
	q := p + min(slot, size-p) // the end of the slot

	switch {
	case p == chunk:
		if !c.isChunk(n, q, data) {
			return 0, ErrMismatch
		}
		return q, nil

	case p >= keep:
		if n.isHole() {
			return min(n.end, chunk), nil
		}
		if n.inline != nil && allZero(n.inline) {
			return q, nil
		}
		return 0, ErrMismatch

	case n.isHole() && o.isHole():
		return min(n.end, o.end, chunk), nil

	case keep < p+slot && (keep < c.oldSize || size > keep):
		if err := c.checkBuilt(n, o, p, q); err != nil {
			return 0, err
		}
		return q, nil

	case n.isLeaf() && o.isLeaf() && n.name == o.name && n.end == o.end:
		// The name says what the bytes are, so neither is fetched.
		return n.end, nil
	}
	return 0, ErrMismatch
}

// isChunk reports whether n, at a slot that ends at q, holds data. The name of a
// leaf is not computed: that would hash every chunk a second time, and Store
// finds a wrong one when it seals.
func (c *check) isChunk(n place, q uint64, data []byte) bool {
	switch {
	case n.end < q:
		return false
	case n.isHole():
		return allZero(data)
	case n.inline != nil:
		return bytes.Equal(n.inline, data)
	}
	plaintext, ok := c.list[block.Ref{Kind: c.trees.layout.leaf, Name: n.name}]
	return ok && n.end == q && bytes.Equal(plaintext, data)
}

// checkBuilt judges the slot from p to q that Keep is inside of: the old bytes
// below Keep, and then zeros. It is a function of its own so that the old leaf
// is let go of.
func (c *check) checkBuilt(n, o place, p, q uint64) error {
	kept := c.edit.Keep - p // above 0, and at most q-p
	if n.end < q || o.end < c.edit.Keep {
		return ErrMismatch
	}

	// In both of these, nil stands for a hole.
	var now, was []byte
	takesOld := false // n is the old leaf, whose bytes are not here yet
	switch {
	case n.isHole():
	case n.inline != nil:
		now = n.inline
	default:
		var ok bool
		now, ok = c.list[block.Ref{Kind: c.trees.layout.leaf, Name: n.name}]
		if !ok {
			if !o.isLeaf() || n.name != o.name || n.end != o.end {
				return ErrMismatch
			}
			takesOld = true
		}
	}
	// What the list alone can refute is judged before the fetch, so that the
	// bucket is not blamed for it.
	if !n.isHole() && !takesOld && !isTail(now, kept, q-p) {
		return ErrMismatch
	}

	switch {
	case o.isHole():
	case o.inline != nil:
		was = o.inline
	default:
		ref := block.Ref{Kind: c.trees.layout.leaf, Name: o.name}
		plaintext, err := c.trees.blocks.Fetch(c.ctx, ref)
		if err != nil {
			return err
		}
		if uint64(len(plaintext)) != o.end-o.start {
			return &MalformedError{Ref: ref, Rule: RuleLeaf}
		}
		was = plaintext
	}
	if takesOld {
		now = was
		if !isTail(now, kept, q-p) {
			return ErrMismatch
		}
	}

	// Each that is not a hole has at least kept bytes: the new one by isTail,
	// and the old one because it reaches Keep.
	var same bool
	switch {
	case now == nil && was == nil:
		same = true
	case now == nil:
		same = allZero(was[:kept])
	case was == nil:
		same = allZero(now[:kept])
	default:
		same = bytes.Equal(now[:kept], was[:kept])
	}
	if !same {
		return ErrMismatch
	}
	return nil
}

// isTail reports whether b has the length of its slot, and is zero after the
// kept bytes.
func isTail(b []byte, kept, length uint64) bool {
	return uint64(len(b)) == length && allZero(b[kept:])
}

// allZero reports whether b has no other byte than zero.
func allZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}
