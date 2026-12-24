package tree

// The splice: the new tree of a file after a change. It goes down the old tree
// to the slots that change, and then builds the new nodes from level 0 up. What
// it makes is fixed by the grid of ADR 0064 §2, so it is judged by that, and by
// Check. It shares no code with Check, so that one fault is not in both (§6).
//
// Data and growth never lower the number of entries of a range, at any level, so
// they need only the nodes on the way down. Zeros over data and a cut can lower
// it. Then a cell can fit in one node with its neighbour, and the grid wants the
// two as one. So such a call also looks at neighbours on its way up, and fetches
// those that it joins (§6, "Join").
//
// The unit of every range here is the slot. Bytes come in only where entries
// are read or made.

import (
	"context"
	"errors"
	"slices"
	"sort"

	"strata/internal/block"
	"strata/internal/seal"
)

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

// oldNode is a node of the old tree.
type oldNode struct {
	first, end uint64 // its range
	name       seal.Name
	want       Expect
	node       Node // the zero Node until it is fetched
}

// gap is a free run of the old tree where a change can come. No cell that begins
// before Keep is in it, at any level below the one where it was found. Two gaps
// that were found at different levels can meet.
type gap struct{ first, end uint64 }

// workRange is a range of one level that is built again, and its new entries.
type workRange struct {
	first, end uint64
	list       []unit
}

// levelBuild is a level below that of the old top node while it is built, in the
// order of the file.
type levelBuild struct {
	level   int
	olds    []oldNode   // the nodes on a way that no work range has taken yet
	changes []unit      // those that no work range has taken yet
	wait    []workRange // each lies before the next, which is in its sibling
	done    []unit      // the finished cells, and the finished holes
}

// view is the entries of the old node that was looked at last in a level. Many
// changes can ask the same node about their siblings, or about their old leaves at
// level 0, and a node has up to 1638 entries to decode.
type view struct {
	first uint64 // tells which node, since those of one level do not overlap
	units []unit // nil if there is none
}

// splice is one call of Splice.
type splice struct {
	trees *Trees
	old   Root
	edit  Edit
	slot  uint64

	oldSlots, newSlots uint64
	oldRange, newRange uint64 // the shortest range that begins at 0 and holds the file

	// keepEnd is the number of old slots that begin before Keep. An old slot or
	// cell that begins there or later counts as a hole (ADR 0064 §6, "Collect").
	keepEnd uint64
	joins   bool // siblings are looked at in this call

	touched []uint64    // the old slots to go down to, ascending
	olds    [][]oldNode // the fetched nodes on the ways, by level, in the order of the file
	gaps    []gap       // in the order of the file

	// extra has the other fetched nodes, by level and first slot: those that
	// decided about a sibling, and the neighbours that were joined. One place is
	// never fetched twice, and encode asks for all of them (ADR 0064 §6). A
	// neighbour that was joined has no node here, since its entries were taken.
	extra []map[uint64]oldNode
	views []view // by level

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
// It fails if a node that it needs cannot be read. Data and growth need only the
// nodes on the way to a change. Zeros over data and a cut can also need a
// neighbour, since a tree with two nodes that should be one would depend on its
// history (§7, "What must be readable").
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
		keepEnd:  slotCount(e.Keep, t.layout.slot),
		listed:   make(map[block.Ref]struct{}),
	}
	if !s.editIsValid() {
		return Root{}, nil, ErrInvalid
	}
	if s.isTooDeep() {
		return Root{}, nil, ErrLayout
	}
	if e.Keep > 0 && len(e.Chunks) == 0 && e.Keep == old.Size && e.Size == old.Size {
		return old, nil, nil
	}
	if e.Size == 0 {
		return Root{}, nil, nil
	}

	s.oldRange = t.layout.grid.rangeOver(s.oldSlots)
	s.newRange = t.layout.grid.rangeOver(s.newSlots)
	if old.Depth > 0 {
		if err := s.goDown(ctx); err != nil {
			return Root{}, nil, err
		}
	}
	if t.layout.inline && e.Size <= InlineSize {
		root, err := s.inlineRoot(ctx)
		return root, nil, err
	}
	changes, err := s.changedSlots(ctx)
	if err != nil {
		return Root{}, nil, err
	}
	if s.joins, err = s.needsJoins(changes); err != nil {
		return Root{}, nil, err
	}
	root, err := s.goUp(ctx, changes)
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

// inlineRoot is the root of a new file that is inline. After a cut, its old bytes
// can be in a leaf. The nodes on the way to slot 0 were fetched also if the slot
// was given, because Check opens them too (ADR 0064 §7, "To 148 bytes or less").
func (s *splice) inlineRoot(ctx context.Context) (Root, error) {
	built, isBuilt, err := s.buildSlot(ctx)
	if err != nil {
		return Root{}, err
	}
	r := Root{Size: s.edit.Size, Used: s.edit.Size}
	switch {
	case len(s.edit.Chunks) > 0:
		copy(r.Inline[:], s.edit.Chunks[0].Data)
	case isBuilt:
		copy(r.Inline[:], built.Data)
	}
	return r, nil
}

// needsJoins reports whether this call looks at siblings (ADR 0064 §6, "Join").
// It is for the whole call, because each other change keeps the number of
// entries of every range, or makes it greater. Only levels below that of the old
// top node have siblings to look at.
func (s *splice) needsJoins(changes []unit) (bool, error) {
	if s.old.Depth < 2 {
		return false, nil
	}
	if s.edit.Keep < s.old.Size {
		return true, nil
	}
	for _, c := range changes {
		if c.first >= s.keepEnd {
			break
		}
		if !c.isHole() {
			continue
		}
		name, _, err := s.oldLeaf(c.first)
		if err != nil {
			return false, err
		}
		if name != (seal.Name{}) {
			return true, nil
		}
	}
	return false, nil
}

// goDown fetches the old nodes on the way to each slot that changes, level by
// level from the top, and finds the gaps. It judges each node before it uses
// anything of it (ADR 0064 §6, step 4).
func (s *splice) goDown(ctx context.Context) error {
	for _, c := range s.edit.Chunks {
		if c.Index < s.keepEnd {
			s.touched = append(s.touched, c.Index)
		}
	}
	// If the file is cut or grows, another slot ends it than before. So the last
	// slot that begins before Keep counts as changed, also if its entry stays (ADR
	// 0064 §6, step 4). An old root with a node has a Keep above 0 here.
	last := s.keepEnd - 1
	moves := s.edit.Keep < s.old.Size || s.edit.Size > s.edit.Keep
	if moves && !s.isTouched(last, s.keepEnd) {
		s.touched = append(s.touched, last)
	}

	top := int(s.old.Depth) - 1
	s.olds = make([][]oldNode, top+1)
	s.extra = make([]map[uint64]oldNode, top+1)
	s.views = make([]view, top+1)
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
// level 0. A stored cell that begins at Keep or after it is never fetched, and
// its range is free (ADR 0064 §6, "Collect").
func (s *splice) waysDown(o oldNode, units []unit) ([]oldNode, []gap) {
	var below []oldNode
	var gaps []gap
	free := o.first // the end of the last stored unit that begins before Keep
	for i, u := range units {
		if u.isHole() || u.first >= s.keepEnd {
			continue
		}
		if free < u.first && s.isTouched(free, u.first) {
			gaps = append(gaps, gap{first: free, end: u.first})
		}
		free = u.end
		if s.isTouched(u.first, u.end) {
			below = append(below, childOf(o, units, i))
		}
	}
	// A new slot can come after Keep and still be in the range of an old node that
	// reaches it. Space after Keep counts as free (ADR 0064 §6).
	grows := s.edit.Size > s.edit.Keep && o.first < s.keepEnd && s.keepEnd <= o.end
	if free < o.end && (grows || s.isTouched(free, o.end)) {
		gaps = append(gaps, gap{first: free, end: o.end})
	}
	return below, gaps
}

// childOf returns the child of o that unit i stands for, without its node. units
// are the entries of o, one for each. The unit is no hole, and o is above level
// 0.
func childOf(o oldNode, units []unit, i int) oldNode {
	u := units[i]
	return oldNode{
		first: u.first,
		end:   u.end,
		name:  u.name,
		want: Expect{
			Level: o.want.Level - 1,
			Span:  o.node.Entry(i).Span,
			Last:  o.want.Last && i == len(units)-1,
			Child: u.child,
		},
	}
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
	return entriesOfBoth(left, right) <= s.trees.layout.grid.capacity(o.want.Level-1)
}

// entriesOfBoth is the number of entries of one node over two siblings. Two holes
// that meet are one entry.
func entriesOfBoth(left, right Shape) int {
	n := left.Entries + right.Entries
	if left.HoleLast && right.HoleFirst {
		n--
	}
	return n
}

// holeShape is how a sibling of holes counts.
func holeShape() Shape {
	return Shape{Entries: 1, HoleFirst: true, HoleLast: true}
}

// shapeOf is the shape of a node with these entries, without its used.
func shapeOf(list []unit) Shape {
	n := len(list)
	return Shape{
		Entries:   n,
		HoleFirst: n > 0 && list[0].isHole(),
		HoleLast:  n > 0 && list[n-1].isHole(),
	}
}

// changedSlots returns one unit for each slot that was given or is built, in the
// order of the file, and lists their blocks. The old leaf of a built slot is
// fetched before the first name is made. Only a join fetches after that (ADR 0064
// §6).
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
	// After a cut inside a slot, its old leaf is longer than what is kept. So the
	// slot is built also if the file ends at Keep.
	if keep%s.slot == 0 || s.edit.Size <= keep && keep >= s.old.Size {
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
	name, span, err := s.oldLeaf(index)
	if err != nil {
		return Chunk{}, false, err
	}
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
// of level 0 has it, the way ended at a hole. The error is that of unitsOf, which
// cannot occur here, since goDown judged the node.
func (s *splice) oldLeaf(i uint64) (seal.Name, uint64, error) {
	if s.old.Depth == 0 {
		return s.old.Name, s.old.Size, nil
	}
	o, ok := nodeOver(s.olds[0], i, i+1)
	if !ok {
		return seal.Name{}, 0, nil
	}
	units, err := s.unitsOf(o)
	if err != nil {
		return seal.Name{}, 0, err
	}
	j := sort.Search(len(units), func(j int) bool { return units[j].end > i })
	if j == len(units) {
		return seal.Name{}, 0, nil // the range goes on after the old end
	}
	// The unit has whole slots. The leaf can be shorter, and its span tells.
	return units[j].name, o.node.Entry(j).Span, nil
}

// nodeOver returns the node of olds that holds the range, and false if none does.
// olds are of one level, in the order of the file.
func nodeOver(olds []oldNode, first, end uint64) (oldNode, bool) {
	i := sort.Search(len(olds), func(i int) bool { return olds[i].end > first })
	if i == len(olds) || olds[i].first > first || olds[i].end < end {
		return oldNode{}, false
	}
	return olds[i], true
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
func (s *splice) goUp(ctx context.Context, changes []unit) (Root, error) {
	top := int(s.old.Depth) - 1 // of the old tree; -1 for a root without a node
	if s.joins {
		changes = s.withLastSlot(changes)
	}
	for level := 0; level < top; level++ {
		next, root, err := s.buildLevel(ctx, level, changes)
		if err != nil {
			return Root{}, err
		}
		if root != nil {
			return *root, nil
		}
		// Only the levels above are asked about siblings from here on.
		s.olds[level], s.extra[level], s.views[level] = nil, nil, view{}
		changes = next
	}

	// From here on each level has one work range, the new Ω, and all of its
	// entries are known.
	g := s.trees.layout.grid
	for level := max(top, 0); ; level++ {
		var units []unit
		switch {
		case level == top:
			var ok bool
			if units, ok = s.onGrid(s.olds[level][0]); !ok {
				return Root{}, ErrLayout
			}
		case level == 0 && s.old.Name != (seal.Name{}):
			units = []unit{{end: 1, name: s.old.Name}}
		}
		w := workRange{end: s.newRange}
		w.list = s.collect(w.first, w.end, units, changes)
		if len(w.list) <= g.capacity(level) {
			return s.lastLevel(level, w)
		}
		if level+1 >= g.depthMax {
			// On the real grid only false entries of nodes that were not fetched
			// can lead here (ADR 0064 §8).
			return Root{}, ErrLayout
		}
		next, err := s.cells(level, w.first, w.end, w.list, nil)
		if err != nil {
			return Root{}, err
		}
		s.olds, s.extra, s.views = nil, nil, nil
		changes = next
	}
}

// lastLevel returns the root of the new tree. w begins at slot 0, holds the new
// file and fits in one node of the level, so nothing is above it (ADR 0064 §6,
// "End").
func (s *splice) lastLevel(level int, w workRange) (Root, error) {
	if len(w.list) == 1 && w.list[0].isHole() {
		return Root{Size: s.edit.Size}, nil
	}
	if s.newSlots == 1 {
		return Root{Size: s.edit.Size, Used: s.edit.Size, Name: w.list[0].name}, nil
	}
	name, shape, err := s.encode(level, w.first, w.end, w.list)
	if err != nil {
		return Root{}, err
	}
	return Root{
		Size:  s.edit.Size,
		Used:  shape.Used,
		Depth: uint32(level) + 1,
		Name:  name,
	}, nil
}

// withLastSlot returns the changes with a hole for the last slot that begins
// before Keep, if that slot counts as changed and is in a hole above level 0. It
// needs a work range too, since the stored cell before that hole can take it in
// after a cut (ADR 0064 §6, "Collect"). If a node of level 0 has the slot, that
// node is a work range already, and a hole here would remove a leaf that stays.
func (s *splice) withLastSlot(changes []unit) []unit {
	last := unit{first: s.keepEnd - 1, end: s.keepEnd}
	if !s.isTouched(last.first, last.end) {
		return changes
	}
	i := sort.Search(len(changes), func(i int) bool { return changes[i].first >= last.first })
	if i < len(changes) && changes[i].first == last.first {
		return changes
	}
	if _, ok := nodeOver(s.olds[0], last.first, last.end); ok {
		return changes
	}
	return slices.Insert(changes, i, last)
}

// buildLevel builds what changes at a level below that of the old top node, and
// returns what it finished. If this is the last level of the new tree, it returns
// the root instead: after a cut, the new Ω can fit below the old top node (ADR
// 0064 §6, "End").
//
// The work ranges are made one after another, so that only one list is held, and
// those of the ranges that wait (§6, "Memory").
func (s *splice) buildLevel(ctx context.Context, level int, changes []unit) ([]unit, *Root, error) {
	b := &levelBuild{level: level, olds: s.olds[level], changes: changes}
	for len(b.olds) > 0 || len(b.changes) > 0 {
		w, err := s.nextRange(b)
		if err != nil {
			return nil, nil, err
		}
		root, err := s.climb(ctx, b, w)
		if err != nil || root != nil {
			return nil, root, err
		}
	}
	// A range waits only for a later one in its sibling, and that one either joins
	// it or ends the wait.
	if len(b.wait) > 0 {
		return nil, nil, errLost
	}
	return b.done, nil, nil
}

// nextRange takes the next work range from b, with its changes (ADR 0064 §6,
// "Collect").
func (s *splice) nextRange(b *levelBuild) (workRange, error) {
	isOld := len(b.olds) > 0
	if isOld && len(b.changes) > 0 {
		o, c := b.olds[0], b.changes[0]
		// A join can make a finished cell longer than an old cell of this level,
		// which is then gone. An old cell with an equal range is gone too, but the
		// change replaces all of its entries, so to take it gives the same.
		isGone := c.first <= o.first && c.end >= o.end && c.end-c.first > o.end-o.first
		isOld = !isGone && o.first <= c.first
	}

	var w workRange
	var units []unit
	if isOld {
		// An old cell keeps its range.
		o := b.olds[0]
		b.olds = b.olds[1:]
		var ok bool
		if units, ok = s.onGrid(o); !ok {
			return workRange{}, ErrLayout
		}
		w.first, w.end = o.first, o.end
	} else {
		c := b.changes[0]
		var ok bool
		if w.first, w.end, ok = s.freeRange(c); !ok {
			// A finished cell that covers old cells of this level has its own range.
			// So has one over two gaps that meet, and the climb goes on from it. A
			// slot has neither, and to go on could drop an old node.
			if !s.joins || b.level == 0 {
				return workRange{}, errLost
			}
			w.first, w.end = c.first, c.end
		}
		for len(b.olds) > 0 && b.olds[0].first < w.end {
			b.olds = b.olds[1:]
		}
	}
	n := sort.Search(len(b.changes), func(i int) bool { return b.changes[i].first >= w.end })
	w.list = s.collect(w.first, w.end, units, b.changes[:n])
	b.changes = b.changes[n:]
	return w, nil
}

// climb joins the work range w with its sibling for as long as both fit in one
// node. Then it finishes the result, or lets it wait for a later work range in
// its sibling. It returns the root if this is the last level (ADR 0064 §6,
// "Join" and "End").
func (s *splice) climb(ctx context.Context, b *levelBuild, w workRange) (*Root, error) {
	limit := s.trees.layout.grid.capacity(b.level)
	for {
		if len(w.list) > limit {
			return nil, s.finish(b, w)
		}
		if w.first == 0 && w.end >= s.newRange {
			root, err := s.lastLevel(b.level, w)
			if err != nil {
				return nil, err
			}
			return &root, nil
		}
		if !s.joins {
			return nil, s.finish(b, w)
		}

		length := w.end - w.first
		isLeft := w.first/length%2 == 0
		var sib workRange
		if isLeft {
			sib.first, sib.end = w.end, w.end+length
			if sib.first >= s.newSlots {
				w.end = sib.end
				continue
			}
			if b.beginsBefore(sib.end) {
				b.wait = append(b.wait, w)
				return nil, nil
			}
		} else {
			sib.first, sib.end = w.first-length, w.first
			if n := len(b.wait); n > 0 && b.wait[n-1].first == sib.first && b.wait[n-1].end == sib.end {
				left := b.wait[n-1]
				if entriesOfBoth(shapeOf(left.list), shapeOf(w.list)) > limit {
					return nil, s.finish(b, w)
				}
				b.wait = b.wait[:n-1]
				w = joinRanges(left, w)
				continue
			}
			// What is finished did not fit with more, so the parent does not either.
			if n := len(b.done); n > 0 && b.done[n-1].end > sib.first {
				return nil, s.finish(b, w)
			}
		}

		// Nothing in the sibling changed, so the old tree tells what it is.
		shape, cell, ok, err := s.oldSibling(ctx, b.level, sib.first, sib.end)
		if err != nil {
			return nil, err
		}
		left, right := shape, shapeOf(w.list)
		if isLeft {
			left, right = right, left
		}
		if !ok || entriesOfBoth(left, right) > limit {
			return nil, s.finish(b, w)
		}
		if sib.list, err = s.takeSibling(ctx, b.level, sib.first, sib.end, cell); err != nil {
			return nil, err
		}
		if isLeft {
			w = joinRanges(w, sib)
		} else {
			w = joinRanges(sib, w)
		}
	}
}

// beginsBefore reports whether a later work range begins before the slot end.
func (b *levelBuild) beginsBefore(end uint64) bool {
	return len(b.olds) > 0 && b.olds[0].first < end ||
		len(b.changes) > 0 && b.changes[0].first < end
}

// joinRanges returns the parent of two siblings. Its list is a new one, since the
// old lists can still be in use.
func joinRanges(left, right workRange) workRange {
	list := make([]unit, 0, len(left.list)+len(right.list))
	list = append(list, left.list...)
	rest := right.list
	if n := len(list); n > 0 && len(rest) > 0 && list[n-1].isHole() && rest[0].isHole() {
		list[n-1].end = rest[0].end
		rest = rest[1:]
	}
	return workRange{first: left.first, end: right.end, list: append(list, rest...)}
}

// finish makes w final, and with it each range that waits, since none of them can
// join any more. Those come first, so done and the list of blocks stay in the
// order of the file.
func (s *splice) finish(b *levelBuild, w workRange) error {
	for _, r := range append(b.wait, w) {
		var err error
		if b.done, err = s.cells(b.level, r.first, r.end, r.list, b.done); err != nil {
			return err
		}
	}
	b.wait = nil
	return nil
}

// oldSibling returns what the old tree has in a range of the given level that no
// change is in. It is false if that is more than one cell. Then the range did not
// fit in one node, and nothing in it is needed. If the cell is nil, there are only
// holes. Else it is the one cell, without its node, and the Shape is that of its
// entry (ADR 0064 §6, "What the old tree says of a sibling").
//
// It fetches a node only if that has one entry and exactly this range. Such a
// node goes in the end, so Check does not open what this did not.
func (s *splice) oldSibling(ctx context.Context, level int, first, end uint64) (Shape, *oldNode, bool, error) {
	if first >= s.oldRange {
		return holeShape(), nil, true, nil
	}
	o := s.lowestOver(level, first, end)
	for {
		units, err := s.unitsOf(o)
		if err != nil {
			return Shape{}, nil, false, err
		}
		found := -1
		i := sort.Search(len(units), func(i int) bool { return units[i].end > first })
		for ; i < len(units) && units[i].first < min(end, s.keepEnd); i++ {
			u := units[i]
			if u.isHole() {
				continue
			}
			if found >= 0 || u.first != first || u.end != end {
				return Shape{}, nil, false, nil
			}
			found = i
		}
		if found < 0 {
			return holeShape(), nil, true, nil
		}
		cell := childOf(o, units, found)
		if cell.want.Level == level {
			return cell.want.Child, &cell, true, nil
		}
		if cell.want.Child.Entries != 1 {
			return Shape{}, nil, false, nil
		}
		// The level falls with each fetch, so this ends.
		if o, err = s.fetchOne(ctx, cell); err != nil {
			return Shape{}, nil, false, err
		}
		s.remember(o)
	}
}

// lowestOver returns the lowest fetched node above the level that holds the
// range. The old top node holds everything that is left.
func (s *splice) lowestOver(level int, first, end uint64) oldNode {
	top := len(s.olds) - 1
	for l := level + 1; l < top; l++ {
		// A node that was fetched to decide had the range of a sibling, so it
		// begins where this one does.
		if o, ok := s.extra[l][first]; ok && o.end >= end {
			return o
		}
		if o, ok := nodeOver(s.olds[l], first, end); ok {
			return o
		}
	}
	return s.olds[top][0]
}

// unitsOf is onGrid for a node that many changes can ask about. It keeps the units
// of the last one of each level. The result must not be changed.
func (s *splice) unitsOf(o oldNode) ([]unit, error) {
	v := &s.views[o.want.Level]
	if v.units == nil || v.first != o.first {
		units, ok := s.onGrid(o)
		if !ok {
			return nil, ErrLayout
		}
		*v = view{first: o.first, units: units}
	}
	return v.units, nil
}

// fetchOne fetches the node of o in the caller's goroutine, and judges it like a
// node on a way.
func (s *splice) fetchOne(ctx context.Context, o oldNode) (oldNode, error) {
	node, err := s.trees.fetchNode(ctx, o.name, o.want)
	if err != nil {
		return oldNode{}, err
	}
	o.node = node
	if _, ok := s.onGrid(o); !ok {
		return oldNode{}, ErrLayout
	}
	return o, nil
}

// remember adds a node that is on no way to extra.
func (s *splice) remember(o oldNode) {
	level := o.want.Level
	if s.extra[level] == nil {
		s.extra[level] = make(map[uint64]oldNode)
	}
	s.extra[level][o.first] = o
}

// takeSibling returns the entries of a sibling that is joined. cell is what
// oldSibling said of it. It is fetched here, unless it was fetched to decide.
func (s *splice) takeSibling(ctx context.Context, level int, first, end uint64, cell *oldNode) ([]unit, error) {
	if cell == nil {
		return s.collect(first, end, nil, nil), nil
	}
	o, ok := s.extra[level][first]
	if !ok {
		var err error
		if o, err = s.fetchOne(ctx, *cell); err != nil {
			return nil, err
		}
	}
	units, ok := s.onGrid(o)
	if !ok {
		return nil, ErrLayout
	}
	o.node = Node{}
	s.remember(o)
	return s.collect(first, end, units, nil), nil
}

// freeRange returns the longest range in one gap that holds the change c. No old
// cell that begins before Keep is in it.
//
// It is false if c does not lie in one gap. That occurs only for a finished cell
// that a join made longer. A slot is in a node that was fetched, or the way to it
// ended at a run without a stored cell, or it is after the old end, and each such
// run is a gap. The ends of a gap are those of stored cells and of nodes, which
// onGrid accepted as ranges, so a gap that has a slot has a range over it.
//
// After a cut, two gaps can meet and a longer range can be free over both. Then
// the climb finds the longer range, since such a call joins (ADR 0064 §6,
// "Collect").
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

// collect returns the new entries of the range from first to end: the old units
// that begin before Keep, with each change in place of what it covers. Whatever
// neither of them stores is a hole, up to the end of the range or of the file. So
// holes that meet are one entry, and the old holes need no look. A change that is
// a hole only removes what it covers.
//
// A finished cell of the level below can cover a part of an old one. The others
// that came from the same old cell cover the rest of it, so the old one goes.
func (s *splice) collect(first, end uint64, units, changes []unit) []unit {
	list := make([]unit, 0, len(units)+2*len(changes)+1)
	at := first
	put := func(u unit) {
		if at < u.first {
			list = append(list, unit{first: at, end: u.first})
		}
		list = append(list, u)
		at = u.end
	}
	isKept := func(u unit) bool { return !u.isHole() && u.first < s.keepEnd }
	for _, c := range changes {
		for len(units) > 0 && units[0].first < c.end {
			u := units[0]
			units = units[1:]
			if isKept(u) && u.end <= c.first {
				put(u)
			}
		}
		if !c.isHole() {
			put(c)
		}
	}
	for _, u := range units {
		if isKept(u) {
			put(u)
		}
	}
	if end = min(end, s.newSlots); at < end {
		list = append(list, unit{first: at, end: end})
	}
	return list
}

// cells splits the range from first to end until each part fits in one node, and
// adds the parts to done, encoded and named. list is what touches the range. For
// a half it is a part of the same list, and never a copy (ADR 0064 §6, "Split").
func (s *splice) cells(level int, first, end uint64, list, done []unit) ([]unit, error) {
	if first >= s.newSlots {
		return done, nil
	}
	g := s.trees.layout.grid
	if len(list) > g.capacity(level) {
		// This cannot occur, since a range of base slots always fits: it has at
		// most base leaves, or lies in one cell of the level below.
		if end-first <= uint64(g.base) {
			return nil, errLost
		}
		// A hole over the middle is in both halves.
		mid := first + (end-first)/2
		left := sort.Search(len(list), func(i int) bool { return list[i].first >= mid })
		right := sort.Search(len(list), func(i int) bool { return list[i].end > mid })
		done, err := s.cells(level, first, mid, list[:left], done)
		if err != nil {
			return nil, err
		}
		return s.cells(level, mid, end, list[right:], done)
	}
	if len(list) == 1 && list[0].isHole() {
		return append(done, unit{first: first, end: end}), nil
	}

	name, shape, err := s.encode(level, first, end, list)
	if err != nil {
		return nil, err
	}
	return append(done, unit{first: first, end: end, name: name, child: shape}), nil
}

// encode makes the node of a finished cell, names it, and lists it. It returns
// what an entry for the node must say.
func (s *splice) encode(level int, first, end uint64, list []unit) (seal.Name, Shape, error) {
	entries := make([]Entry, len(list))
	shape := shapeOf(list)
	for i, u := range list {
		from := max(u.first, first) * s.slot
		to := min(min(u.end, end)*s.slot, s.edit.Size)
		entries[i] = Entry{Name: u.name, Span: to - from, Child: u.child}
		switch {
		case u.isHole():
		case level == 0:
			shape.Used += to - from
		default:
			shape.Used += u.child.Used
		}
	}
	plaintext, err := s.trees.layout.grid.encodeNode(level, entries)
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
	if !s.wasFetched(level, first, ref.Name) {
		s.list(ref, plaintext)
	}
	return ref.Name, shape, nil
}

// wasFetched reports whether this call fetched an old node of the level with this
// name that begins at first. Why it was fetched does not matter, and its range can
// be another one, since that of a last cell can be longer (ADR 0064 §6, "It
// returns").
func (s *splice) wasFetched(level int, first uint64, name seal.Name) bool {
	if level >= len(s.olds) {
		return false // above the old top node, or there is no old node
	}
	if o, ok := nodeOver(s.olds[level], first, first+1); ok {
		return o.first == first && o.name == name
	}
	o, ok := s.extra[level][first]
	return ok && o.name == name
}
