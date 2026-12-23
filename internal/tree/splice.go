package tree

// The splice: the new tree of a file after a change. It goes down the old tree
// to the slots that change, and then builds the new nodes from level 0 up. What
// it makes is fixed by the grid of ADR 0064 §2, so it is judged by that, and by
// Check. It shares no code with Check, so that one fault is not in both (§6).
//
// The unit of every range here is the slot. Bytes come in only where entries
// are read or made.

import (
	"context"
	"errors"
	"sort"

	"strata/internal/block"
	"strata/internal/seal"
)

// errNotYet is the result for a cut, and for data that becomes a hole: both need
// the join. P7 removes it (ADR 0064 §14).
var errNotYet = errors.New("not supported yet")

// errLost is the result for a state that cannot occur, where to go on would be a
// guess about which bytes a file has. It is a fault of strata.
var errLost = errors.New("a change does not fit in the old tree")

// unit is one entry of a work range: a leaf, a stored cell or a hole.
type unit struct {
	first, end uint64    // of a stored cell: its whole range, not cut to the file
	name       seal.Name // zero for a hole
	child      Shape     // above level 0
}

func (u unit) isHole() bool {
	return u.name == seal.Name{}
}

// oldNode is a fetched node of the old tree.
type oldNode struct {
	first, end uint64 // its range
	name       seal.Name
	want       Expect
	node       Node
}

// gap is a longest free run of the old tree where a change can come. No cell of
// a level below the one where it was found is in it.
type gap struct{ first, end uint64 }

// workRange is a range of one level that is built again, and the old node that
// had it, if there was one.
type workRange struct {
	level      int
	first, end uint64
	old        *oldNode
}

// splice is one call of Splice.
type splice struct {
	trees *Trees
	old   Root
	edit  Edit
	slot  uint64

	oldSlots, newSlots uint64
	oldRange, newRange uint64 // the shortest range that begins at 0 and holds the file

	touched []uint64    // the old slots to go down to, ascending
	olds    [][]oldNode // the fetched nodes of each level, in the order of the file
	gaps    []gap       // in the order of the file, and apart from each other

	blocks []Block
	listed map[block.Ref]struct{} // what is in blocks
}

// Splice returns the root of the file after e, and the blocks to store, children
// first. It stores nothing. The caller must call Check on the result, and must
// store every block before it lets anything durable name the root and before it
// gives the root to another method of Trees. It must not change a Data before
// that. After an error the Root is the zero Root, and there are no blocks.
//
// Every block of old must be in the bucket, because Splice leaves out the nodes
// that it takes over. With e.Keep 0 it does not look at old, so a file whose
// tree is damaged can be written again (ADR 0064 §6).
//
// It returns ErrTooLarge, ErrInvalid for an Edit that breaks its contract, and
// ErrLayout for an old tree that is not on the grid. A *MalformedError has the
// Ref of the block, and the zero Ref if the old root is what is wrong. An error
// of Fetch or Name is returned as it is. ctx acts only through Fetch (§12).
func (t *Trees) Splice(ctx context.Context, old Root, e Edit) (Root, []Block, error) {
	if e.Keep > 0 {
		if err := t.layout.CheckRoot(old); err != nil {
			return Root{}, nil, err
		}
	} else {
		old = Root{}
	}
	if e.Size > t.layout.MaxSize() {
		return Root{}, nil, ErrTooLarge
	}
	s := &splice{
		trees:    t,
		old:      old,
		edit:     e,
		slot:     t.layout.slot,
		oldSlots: slotCount(old.Size, t.layout.slot),
		newSlots: slotCount(e.Size, t.layout.slot),
		listed:   make(map[block.Ref]struct{}),
	}
	if !s.editIsValid() {
		return Root{}, nil, ErrInvalid
	}
	if s.isTooDeep() {
		return Root{}, nil, ErrLayout
	}
	// P7 adds the cut at Keep.
	if e.Keep > 0 && e.Keep < old.Size {
		return Root{}, nil, errNotYet
	}
	if e.Keep > 0 && len(e.Chunks) == 0 && e.Keep == old.Size && e.Size == old.Size {
		return old, nil, nil
	}
	// P7: after a cut, the old bytes can be in a leaf, which the way down has to
	// find and fetch before this (ADR 0064 §7, "To 148 bytes or less").
	if e.Size == 0 || t.layout.inline && e.Size <= InlineSize {
		return s.inlineRoot(), nil, nil
	}

	s.oldRange = t.layout.grid.rangeOver(s.oldSlots)
	s.newRange = t.layout.grid.rangeOver(s.newSlots)
	if old.Depth > 0 {
		if err := s.goDown(ctx); err != nil {
			return Root{}, nil, err
		}
	}
	changes, err := s.changedSlots(ctx)
	if err != nil {
		return Root{}, nil, err
	}
	root, err := s.goUp(changes)
	if err != nil {
		return Root{}, nil, err
	}
	return root, s.blocks, nil
}

// slotCount is the number of slots of a file of size bytes.
func slotCount(size, slot uint64) uint64 {
	n := size / slot
	if size%slot != 0 {
		n++
	}
	return n
}

// rangeOver is the length of the shortest range that begins at slot 0 and holds
// the given number of slots: Ω of ADR 0064 §2.
func (g grid) rangeOver(slots uint64) uint64 {
	length := uint64(g.base)
	for length < slots {
		length *= 2
	}
	return length
}

// editIsValid reports whether the edit keeps the contract of Edit.
func (s *splice) editIsValid() bool {
	if s.edit.Keep > s.edit.Size || s.edit.Keep > s.old.Size {
		return false
	}
	least := uint64(0) // the least index that may come next
	for _, c := range s.edit.Chunks {
		// The index is judged before its product, which could wrap.
		if c.Index < least || c.Index >= s.newSlots {
			return false
		}
		if uint64(len(c.Data)) != s.slotLen(c.Index) {
			return false
		}
		least = c.Index + 1
	}
	return true
}

// slotLen is the length of slot i, which the new file has.
func (s *splice) slotLen(i uint64) uint64 {
	return min(s.slot, s.edit.Size-i*s.slot)
}

// isTooDeep reports whether the size of the old file is too small for the depth
// of its root, by the three conditions of ADR 0064 §8. It needs no fetch. Each
// condition holds for every greater depth too, because on some grids the one for
// depth 3 is weaker than that for depth 2. A depth above 3, which only a small
// grid allows, gets no stricter check here.
func (s *splice) isTooDeep() bool {
	g := s.trees.layout.grid
	depth, n := s.old.Depth, s.oldSlots
	return depth >= 1 && n == 1 ||
		depth >= 2 && n <= uint64(g.leafMax) ||
		depth >= 3 && n <= uint64(g.upperMax)*uint64(g.base)
}

// inlineRoot is the root of a new file that is empty or inline. Its old bytes are
// inline too, since the old file was not longer. P7: that does not hold after a
// cut, when they can be in a leaf (ADR 0064 §7, "To 148 bytes or less").
func (s *splice) inlineRoot() Root {
	r := Root{Size: s.edit.Size, Used: s.edit.Size}
	if len(s.edit.Chunks) > 0 {
		copy(r.Inline[:], s.edit.Chunks[0].Data)
	} else {
		copy(r.Inline[:], s.old.Inline[:s.edit.Keep])
	}
	return r
}

// goDown fetches the old nodes on the way to each slot that changes, level by
// level from the top, and finds the gaps. It judges each node before it uses
// anything of it (ADR 0064 §6, step 4).
func (s *splice) goDown(ctx context.Context) error {
	// P7: after a cut, only the chunks that begin before Keep count here, and the
	// last slot is the last one that begins before Keep. It then counts as changed
	// also if the file does not grow (ADR 0064 §6, step 4).
	for _, c := range s.edit.Chunks {
		if c.Index < s.oldSlots {
			s.touched = append(s.touched, c.Index)
		}
	}
	// If the file grows, what ended it no longer does, so the last slot counts as
	// changed.
	last := s.oldSlots - 1
	if s.edit.Size > s.edit.Keep && !s.isTouched(last, s.oldSlots) {
		s.touched = append(s.touched, last)
	}

	top := int(s.old.Depth) - 1
	s.olds = make([][]oldNode, top+1)
	nodes := []oldNode{{
		end:  s.oldRange,
		name: s.old.Name,
		want: Expect{Level: top, Span: s.old.Size, Last: true, Top: true},
	}}
	for level := top; level >= 0 && len(nodes) > 0; level-- {
		// Each job writes only its own element of these and of nodes.
		below := make([][]oldNode, len(nodes))
		gaps := make([][]gap, len(nodes))
		err := runCrew(ctx, len(nodes), func(ctx context.Context, i int) error {
			node, err := s.trees.fetchNode(ctx, nodes[i].name, nodes[i].want)
			if err != nil {
				return err
			}
			if nodes[i].want.Top && node.Shape().Used != s.old.Used {
				return malformed(RuleRootUsed)
			}
			nodes[i].node = node
			units, ok := s.onGrid(nodes[i])
			if !ok {
				return ErrLayout
			}
			if level > 0 {
				below[i], gaps[i] = s.waysDown(nodes[i], units)
			}
			return nil
		})
		if err != nil {
			return err
		}
		s.olds[level] = nodes
		nodes = nil
		for i := range below {
			nodes = append(nodes, below[i]...)
			s.gaps = append(s.gaps, gaps[i]...)
		}
	}
	if s.newRange > s.oldRange {
		s.gaps = append(s.gaps, gap{first: s.oldRange, end: s.newRange})
	}
	sort.Slice(s.gaps, func(i, j int) bool { return s.gaps[i].first < s.gaps[j].first })
	return nil
}

// isTouched reports whether a slot to go down to is in the range.
func (s *splice) isTouched(first, end uint64) bool {
	i := sort.Search(len(s.touched), func(i int) bool { return s.touched[i] >= first })
	return i < len(s.touched) && s.touched[i] < end
}

// waysDown returns the children of o to fetch next, and the gaps of o where a
// change can come. units are the entries of o, one for each, and o is above
// level 0.
//
// P7: after a cut, a stored cell that begins at Keep or after it counts as free
// (ADR 0064 §6, "Collect").
func (s *splice) waysDown(o oldNode, units []unit) ([]oldNode, []gap) {
	var below []oldNode
	var gaps []gap
	free := o.first // the end of the last stored unit
	for i, u := range units {
		if u.isHole() {
			continue
		}
		if free < u.first && s.isTouched(free, u.first) {
			gaps = append(gaps, gap{first: free, end: u.first})
		}
		free = u.end
		if s.isTouched(u.first, u.end) {
			below = append(below, oldNode{
				first: u.first,
				end:   u.end,
				name:  u.name,
				want: Expect{
					Level: o.want.Level - 1,
					Span:  o.node.Entry(i).Span,
					Last:  o.want.Last && i == len(units)-1,
					Child: u.child,
				},
			})
		}
	}
	// A new slot can come after the old end and still be in the range of the old
	// node that ended the file. Space after the old end counts as free (ADR 0064
	// §6).
	grows := o.want.Last && s.edit.Size > s.edit.Keep
	if free < o.end && (grows || s.isTouched(free, o.end)) {
		gaps = append(gaps, gap{first: free, end: o.end})
	}
	return below, gaps
}

// onGrid returns the entries of o as units, one for each, and false if o is not
// a node that Splice could have made, as far as o alone shows it. Such a tree
// reads right, but the steps below would build a wrong one from it (ADR 0064
// §8).
func (s *splice) onGrid(o oldNode) ([]unit, bool) {
	level, n := o.want.Level, o.node.Len()
	if o.want.Top && level > 0 && n < 2 {
		return nil, false
	}
	units := make([]unit, 0, n)
	off := o.first * s.slot
	for i := range n {
		e := o.node.Entry(i)
		end := off + e.Span
		endsFile := o.want.Last && i == n-1
		// So every entry begins at a slot too.
		if !endsFile && end%s.slot != 0 {
			return nil, false
		}
		u := unit{first: off / s.slot, end: slotCount(end, s.slot), name: e.Name, child: e.Child}
		switch {
		case u.isHole():
		case level == 0:
			if u.end-u.first != 1 {
				return nil, false
			}
		case endsFile:
			reach, ok := s.lastRange(u.first)
			if !ok || reach < u.end {
				return nil, false
			}
			u.end = reach
		case !s.isRange(u.first, u.end):
			return nil, false
		}
		units = append(units, u)
		off = end
	}
	if level > 0 {
		for i := range units {
			if s.couldJoin(o, units, i) {
				return nil, false
			}
		}
	}
	return units, true
}

// isRange reports whether the slots from first to end are a range of ADR 0064
// §2.
func (s *splice) isRange(first, end uint64) bool {
	base, length := uint64(s.trees.layout.grid.base), end-first
	if length == 0 || length%base != 0 || first%length != 0 {
		return false
	}
	k := length / base
	return k&(k-1) == 0
}

// lastRange returns the end of the longest range in the old Ω that begins at
// first, and false if none does. That is the range of the last cell, whose span
// ends with the file (ADR 0064 §2).
func (s *splice) lastRange(first uint64) (uint64, bool) {
	base := uint64(s.trees.layout.grid.base)
	if first == 0 {
		return s.oldRange, true
	}
	if first%base != 0 {
		return 0, false
	}
	// The lowest set bit is the longest length that first is a multiple of. The
	// old Ω is a multiple of it too, so the range does not leave it.
	k := first / base
	return first + (k&-k)*base, true
}

// couldJoin reports whether unit i of o and its sibling would fit in one node, by
// their numbers and ends. Then they should be one cell. If the sibling is more
// than one cell, it did not fit alone, and there is nothing to judge.
func (s *splice) couldJoin(o oldNode, units []unit, i int) bool {
	u := units[i]
	length := u.end - u.first
	if u.isHole() || length >= o.end-o.first {
		return false
	}
	left, right := u.child, u.child
	if u.first/length%2 == 0 {
		if i+1 == len(units) {
			return false
		}
		next := units[i+1]
		switch {
		case next.isHole() && next.end >= min(u.end+length, s.oldSlots):
			right = holeShape()
		case !next.isHole() && next.first == u.end && next.end == u.end+length:
			right = next.child
		default:
			return false
		}
	} else {
		if i == 0 {
			return false
		}
		prev := units[i-1]
		switch {
		case prev.isHole() && prev.first <= u.first-length:
			left = holeShape()
		case !prev.isHole() && prev.end == u.first && prev.first == u.first-length:
			left = prev.child
		default:
			return false
		}
	}
	sum := left.Entries + right.Entries
	if left.HoleLast && right.HoleFirst {
		sum--
	}
	return sum <= s.trees.layout.grid.capacity(o.want.Level-1)
}

// holeShape is how a sibling of holes counts.
func holeShape() Shape {
	return Shape{Entries: 1, HoleFirst: true, HoleLast: true}
}

// changedSlots returns one unit for each slot that was given or is built, in the
// order of the file, and lists their blocks. The old leaf of a built slot is the
// last fetch, so the names come after it.
func (s *splice) changedSlots(ctx context.Context) ([]unit, error) {
	built, isBuilt, err := s.buildSlot(ctx)
	if err != nil {
		return nil, err
	}
	changes := make([]unit, 0, len(s.edit.Chunks)+1)
	add := func(c Chunk) error {
		u := unit{first: c.Index, end: c.Index + 1}
		if !onlyZeros(c.Data) {
			ref, err := s.trees.blocks.Name(s.trees.layout.leaf, c.Data)
			if err != nil {
				return err
			}
			u.name = ref.Name
			// It is listed also if the old tree has the name, so that Store can
			// repair a damaged block (ADR 0064 §6).
			s.list(ref, c.Data)
		}
		changes = append(changes, u)
		return nil
	}
	for _, c := range s.edit.Chunks {
		if isBuilt && built.Index < c.Index {
			if err := add(built); err != nil {
				return nil, err
			}
			isBuilt = false
		}
		if err := add(c); err != nil {
			return nil, err
		}
	}
	if isBuilt {
		if err := add(built); err != nil {
			return nil, err
		}
	}
	return changes, nil
}

// buildSlot returns the slot at Keep, filled with zeros up to its new length, and
// false if there is nothing to fill (ADR 0064 §6, "The slot at Keep"). Its bytes
// are always a new slice: the cache can hold what Fetch returned.
func (s *splice) buildSlot(ctx context.Context) (Chunk, bool, error) {
	keep := s.edit.Keep
	index := keep / s.slot
	// P7: after a cut inside a slot, that slot is built also if Size is Keep (ADR
	// 0064 §6, "The slot at Keep").
	if keep%s.slot == 0 || s.edit.Size <= keep {
		return Chunk{}, false, nil
	}
	i := sort.Search(len(s.edit.Chunks), func(i int) bool { return s.edit.Chunks[i].Index >= index })
	if i < len(s.edit.Chunks) && s.edit.Chunks[i].Index == index {
		return Chunk{}, false, nil
	}

	kept := keep - index*s.slot
	if s.trees.layout.inline && s.old.Size <= InlineSize {
		data := make([]byte, s.slotLen(index))
		copy(data, s.old.Inline[:kept])
		return Chunk{Index: index, Data: data}, true, nil
	}
	name, span := s.oldLeaf(index)
	if name == (seal.Name{}) {
		return Chunk{}, false, nil
	}
	ref := block.Ref{Kind: s.trees.layout.leaf, Name: name}
	plaintext, err := s.trees.blocks.Fetch(ctx, ref)
	if err != nil {
		return Chunk{}, false, err
	}
	if uint64(len(plaintext)) != span {
		return Chunk{}, false, &MalformedError{Ref: ref, Rule: RuleLeaf}
	}
	data := make([]byte, s.slotLen(index))
	copy(data, plaintext[:kept])
	return Chunk{Index: index, Data: data}, true, nil
}

// oldLeaf returns the name and the span of the old leaf in slot i. The zero name
// stands for a hole. Every node on the way to slot i was fetched, so if no node
// of level 0 has it, the way ended at a hole.
func (s *splice) oldLeaf(i uint64) (seal.Name, uint64) {
	if s.old.Depth == 0 {
		return s.old.Name, s.old.Size
	}
	for _, o := range s.olds[0] {
		if i < o.first || i >= o.end {
			continue
		}
		off := o.first * s.slot
		for j := range o.node.Len() {
			e := o.node.Entry(j)
			off += e.Span
			if off > i*s.slot {
				return e.Name, e.Span
			}
		}
	}
	return seal.Name{}, 0
}

// onlyZeros reports whether a slot with these bytes is a hole.
func onlyZeros(data []byte) bool {
	for _, b := range data {
		if b != 0 {
			return false
		}
	}
	return true
}

// list adds a block to the result, unless its Ref is there already.
func (s *splice) list(ref block.Ref, plaintext []byte) {
	if _, ok := s.listed[ref]; ok {
		return
	}
	s.listed[ref] = struct{}{}
	s.blocks = append(s.blocks, Block{Ref: ref, Plaintext: plaintext})
}

// goUp builds the new tree from its changed slots, one level at a time, and
// returns its root. The finished cells of a level are the changes of the next
// (ADR 0064 §6, step 6).
func (s *splice) goUp(changes []unit) (Root, error) {
	top := int(s.old.Depth) - 1 // of the old tree; -1 for a root without a node
	// P7: after a cut, the new Ω can fit at a level below that of the old top
	// node. This loop then has to stop there (ADR 0064 §6, "End").
	for level := 0; level < top; level++ {
		next, err := s.buildLevel(level, changes)
		if err != nil {
			return Root{}, err
		}
		s.olds[level] = nil
		changes = next
	}

	// From here on each level has one work range, the new Ω, and all of its
	// entries are known. P7 adds an Ω that is shorter than an old cell.
	g := s.trees.layout.grid
	for level := max(top, 0); ; level++ {
		w := workRange{level: level, end: s.newRange}
		var units []unit
		switch {
		case level == top:
			w.old = &s.olds[level][0]
			var ok bool
			if units, ok = s.onGrid(*w.old); !ok {
				return Root{}, ErrLayout
			}
		case level == 0 && s.old.Name != (seal.Name{}):
			units = []unit{{end: 1, name: s.old.Name}}
		}
		list, err := s.collect(w, units, changes)
		if err != nil {
			return Root{}, err
		}
		if len(list) == 1 && list[0].isHole() {
			return Root{Size: s.edit.Size}, nil
		}
		if s.newSlots == 1 {
			return Root{Size: s.edit.Size, Used: s.edit.Size, Name: list[0].name}, nil
		}
		fits := len(list) <= g.capacity(level)
		if !fits && level+1 >= g.depthMax {
			// On the real grid only false entries of nodes that were not fetched
			// can lead here (ADR 0064 §8).
			return Root{}, ErrLayout
		}
		next, err := s.cells(w, w.first, w.end, list, nil)
		if err != nil {
			return Root{}, err
		}
		if fits {
			return Root{
				Size:  s.edit.Size,
				Used:  next[0].child.Used,
				Depth: uint32(level) + 1,
				Name:  next[0].name,
			}, nil
		}
		s.olds = nil
		changes = next
	}
}

// buildLevel builds what changes at a level below that of the old top node, and
// returns the finished cells. The work ranges are made one after another, so
// that only one list is held (ADR 0064 §6, "Memory").
//
// P7 adds here: the old cells from Keep on as holes, and the work range for a
// last slot that is in a hole above level 0. It also holds here each work range
// that waits for a later one, with which it can join (ADR 0064 §6, "Memory").
func (s *splice) buildLevel(level int, changes []unit) ([]unit, error) {
	var done []unit
	olds := s.olds[level]
	for len(olds) > 0 || len(changes) > 0 {
		w := workRange{level: level}
		if len(olds) > 0 && (len(changes) == 0 || changes[0].first >= olds[0].first) {
			// An old cell keeps its range.
			w.first, w.end, w.old = olds[0].first, olds[0].end, &olds[0]
			olds = olds[1:]
		} else {
			var ok bool
			if w.first, w.end, ok = s.freeRange(changes[0]); !ok {
				return nil, errLost
			}
		}
		n := sort.Search(len(changes), func(i int) bool { return changes[i].first >= w.end })
		var err error
		if done, err = s.buildRange(w, changes[:n], done); err != nil {
			return nil, err
		}
		changes = changes[n:]
	}
	return done, nil
}

// buildRange builds one work range and adds its finished cells to done. It is a
// function of its own so that its list is let go of.
func (s *splice) buildRange(w workRange, changes, done []unit) ([]unit, error) {
	var units []unit
	if w.old != nil {
		var ok bool
		if units, ok = s.onGrid(*w.old); !ok {
			return nil, ErrLayout
		}
	}
	list, err := s.collect(w, units, changes)
	if err != nil {
		return nil, err
	}
	return s.cells(w, w.first, w.end, list, done)
}

// freeRange returns the longest range that holds the change c and no old cell.
//
// It is false if c is in no gap, or if the gap does not begin and end where a
// range can. Neither can occur. A slot is in a node that was fetched, or the way
// to it ended at a run without a stored cell, or it is after the old end, and
// each such run is a gap. The ends of a gap are those of stored cells and of
// nodes, which onGrid accepted as ranges.
func (s *splice) freeRange(c unit) (first, end uint64, ok bool) {
	i := sort.Search(len(s.gaps), func(i int) bool { return s.gaps[i].end > c.first })
	if i == len(s.gaps) {
		return 0, 0, false
	}
	in := s.gaps[i]
	for length := uint64(s.trees.layout.grid.base); ; length *= 2 {
		at := c.first - c.first%length
		if at < in.first || at+length > in.end {
			break
		}
		first, end, ok = at, at+length, true
	}
	return first, end, ok && c.end <= end
}

// collect returns the new entries of a work range: the old units, with each
// change in place of what it covers. Whatever neither of them stores is a hole,
// up to the end of the range or of the file. So holes that meet are one entry,
// and the old holes need no look.
//
// A finished cell of the level below can cover a part of an old one. The others
// that came from the same old cell cover the rest of it, so the old one goes.
func (s *splice) collect(w workRange, units, changes []unit) ([]unit, error) {
	list := make([]unit, 0, len(units)+2*len(changes)+1)
	at := w.first
	put := func(u unit) {
		if at < u.first {
			list = append(list, unit{first: at, end: u.first})
		}
		list = append(list, u)
		at = u.end
	}
	for _, c := range changes {
		for len(units) > 0 && units[0].first < c.end {
			u := units[0]
			units = units[1:]
			switch {
			case u.isHole():
			case u.end <= c.first:
				put(u)
			case w.level == 0 && c.isHole():
				// Data becomes a hole, so a neighbour may have to join. P7 adds
				// that.
				return nil, errNotYet
			}
		}
		if !c.isHole() {
			put(c)
		}
	}
	for _, u := range units {
		if !u.isHole() {
			put(u)
		}
	}
	if end := min(w.end, s.newSlots); at < end {
		list = append(list, unit{first: at, end: end})
	}
	return list, nil
}

// cells splits the range from first to end until each part fits in one node, and
// adds the parts to done, encoded and named. list is what touches the range. It
// is a part of the list of w, and never a copy (ADR 0064 §6, "Split").
//
// P7 adds the join between the split and the encoding.
func (s *splice) cells(w workRange, first, end uint64, list, done []unit) ([]unit, error) {
	if first >= s.newSlots {
		return done, nil
	}
	g := s.trees.layout.grid
	if len(list) > g.capacity(w.level) {
		// This cannot occur, since a range of base slots always fits: it has at
		// most base leaves, or lies in one cell of the level below.
		if end-first <= uint64(g.base) {
			return nil, errLost
		}
		// A hole over the middle is in both halves.
		mid := first + (end-first)/2
		left := sort.Search(len(list), func(i int) bool { return list[i].first >= mid })
		right := sort.Search(len(list), func(i int) bool { return list[i].end > mid })
		done, err := s.cells(w, first, mid, list[:left], done)
		if err != nil {
			return nil, err
		}
		return s.cells(w, mid, end, list[right:], done)
	}
	if len(list) == 1 && list[0].isHole() {
		return append(done, unit{first: first, end: end}), nil
	}

	name, shape, err := s.encode(w, first, end, list)
	if err != nil {
		return nil, err
	}
	return append(done, unit{first: first, end: end, name: name, child: shape}), nil
}

// encode makes the node of a finished cell, names it, and lists it. It returns
// what an entry for the node must say.
func (s *splice) encode(w workRange, first, end uint64, list []unit) (seal.Name, Shape, error) {
	entries := make([]Entry, len(list))
	shape := Shape{
		Entries:   len(list),
		HoleFirst: len(list) > 0 && list[0].isHole(),
		HoleLast:  len(list) > 0 && list[len(list)-1].isHole(),
	}
	for i, u := range list {
		from := max(u.first, first) * s.slot
		to := min(min(u.end, end)*s.slot, s.edit.Size)
		entries[i] = Entry{Name: u.name, Span: to - from, Child: u.child}
		switch {
		case u.isHole():
		case w.level == 0:
			shape.Used += to - from
		default:
			shape.Used += u.child.Used
		}
	}
	plaintext, err := s.trees.layout.grid.encodeNode(w.level, entries)
	if err != nil {
		return seal.Name{}, Shape{}, err
	}
	ref, err := s.trees.blocks.Name(seal.KindIndirect, plaintext)
	if err != nil {
		return seal.Name{}, Shape{}, err
	}
	// Only a node that this call has fetched at this place is known to be in the
	// bucket. Any other is listed, also with an old name, so that a missing node
	// is written again (ADR 0064 §6).
	if w.old == nil || w.old.first != first || w.old.name != ref.Name {
		s.list(ref, plaintext)
	}
	return ref.Name, shape, nil
}
