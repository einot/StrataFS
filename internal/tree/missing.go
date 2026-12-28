package tree

// What a change needs of the old tree. A consistency point splices without a
// fetch, so a step asks here first which old blocks its Splice and Check will want
// (ADR 0068 §3, §13).
//
// The way to a changed slot is certain. What a join takes in is not, since the
// entries of a range after all changes are not known here. So for each range there
// is a number of entries that it has at least. A range fits in one node as far as
// that number tells, and every old node in such a range is named. A number that is
// too low names a block too many. One that is too high would leave a block out, and
// stop a point. So wherever there is a doubt, the lower number is taken.
//
// As in the splice, the unit of every range is the slot.

import (
	"cmp"
	"errors"
	"math"
	"slices"
	"sort"

	"strata/internal/block"
	"strata/internal/seal"
)

// Held gives the content of an old block that the caller has, and nil if the caller does not
// have it. Nobody may change the content. judged says that an earlier Missing had this block and
// gave no error.
type Held func(r block.Ref) (plaintext []byte, judged bool)

// Run is the slots from First to End, without End.
type Run struct{ First, End uint64 }

// Pending is what the sets and one step change in a file.
type Pending struct {
	Keep uint64 // the lowest size since the stored root, that of the step included
	Size uint64 // the size after the step
	Runs []Run  // the slots of the chunks that the step changes. Each is not empty, and begins at the end of the last or later

	// Zeros is the number of chunks in the slots from first to end that the sets or the step
	// make all zeros. It may be too high and never too low. nil stands for none.
	Zeros func(first, end uint64) uint64

	// Leaves asks for the old leaf in each slot of Runs too. Only the inode file needs it.
	Leaves bool
}

// leafLevel is the level of a leaf in the result, below every node.
const leafLevel = -1

// blockAt is a place in the old tree.
type blockAt struct {
	level int
	first uint64
}

// compare is the order of the result and of the errors: from the top down, and then
// by place.
func (a blockAt) compare(b blockAt) int {
	return cmp.Or(cmp.Compare(b.level, a.level), cmp.Compare(a.first, b.first))
}

// lackedBlock is an old block that is needed and not held.
type lackedBlock struct {
	at  blockAt
	ref block.Ref
}

// heldNode is an old node that is held and was judged, with one unit for each entry.
type heldNode struct {
	oldNode
	units []unit
}

// lookout is one call of Missing.
type lookout struct {
	trees   *Trees
	held    Held
	pending Pending
	grid    *splice // only for what it knows of the old root and its ranges
	keepEnd uint64  // the old slots that begin before Keep
	cut     bool    // Keep is below the old size
	places  []Run   // the slots to go down to, ascending, all before keepEnd

	// nodes has each node that was needed so far. It is nil for one that is not held,
	// or that breaks a rule. Nothing below such a node is looked at.
	nodes map[blockAt]*heldNode
	top   *heldNode

	sums   map[sumKey]rangeSum // those that no later node can change
	lacked []lackedBlock
	err    error // the one that comes first by errAt
	errAt  blockAt
}

// Missing names the old blocks that a Splice of the changes needs at the places of the step and
// that held does not have. It may name too many, and never too few.
//
// The caller fetches them and calls again, until none is named: what is below a
// block that is not held is not looked at. held is asked for each block that is
// needed, also for one that is there. The result goes from the top level down, then
// by place, and has no Ref twice. Missing keeps nothing after it returns, and
// fetches nothing.
//
// The errors are those of Splice, in its order: a *MalformedError for the old root,
// ErrTooLarge, ErrInvalid for a Pending that breaks its contract, and ErrLayout for
// an old size that does not fit the depth. After them come the errors of the held
// blocks, also if others are missing. ErrLayout is also the result for an entry that
// claims more than its length can have. With p.Keep 0 it does not look at old.
//
// It never names a leaf of file data. The step must have the bytes of the slot at
// Keep itself (ADR 0068 §13).
func (t *Trees) Missing(old Root, p Pending, held Held) ([]block.Ref, error) {
	if p.Keep > 0 {
		if err := t.layout.CheckRoot(old); err != nil {
			return nil, err
		}
	} else {
		old = Root{}
	}
	if p.Size > t.layout.MaxSize() {
		return nil, ErrTooLarge
	}
	slot := t.layout.slot
	if held == nil || p.Keep > p.Size || p.Keep > old.Size || !runsAreValid(p.Runs, slotCount(p.Size, slot)) {
		return nil, ErrInvalid
	}
	m := &lookout{
		trees:   t,
		held:    held,
		pending: p,
		keepEnd: slotCount(p.Keep, slot),
		cut:     p.Keep < old.Size,
		nodes:   make(map[blockAt]*heldNode),
		sums:    make(map[sumKey]rangeSum),
	}
	m.grid = &splice{
		trees:    t,
		old:      old,
		slot:     slot,
		oldSlots: slotCount(old.Size, slot),
		keepEnd:  m.keepEnd,
	}
	if m.grid.isTooDeep() {
		return nil, ErrLayout
	}
	if p.Keep == 0 {
		return nil, nil
	}
	m.grid.oldRange = t.layout.grid.rangeOver(m.grid.oldSlots)

	m.findPlaces()
	if len(m.places) == 0 {
		return nil, nil
	}
	if old.Depth == 0 {
		if p.Leaves && old.Name != (seal.Name{}) && touches(p.Runs, 0, 1) {
			m.needLeaf(0, old.Name, old.Size)
		}
		return m.result()
	}
	top := int(old.Depth) - 1
	m.top = m.need(oldNode{
		end:  m.grid.oldRange,
		name: old.Name,
		want: Expect{Level: top, Span: old.Size, Last: true, Top: true},
	})
	if m.top != nil {
		m.goDown(m.top)
		m.findJoins(top)
	}
	return m.result()
}

// runsAreValid reports whether the runs keep the contract of Pending in a file of
// the given number of slots.
func runsAreValid(runs []Run, slots uint64) bool {
	least := uint64(0)
	for _, r := range runs {
		if r.First < least || r.End <= r.First || r.End > slots {
			return false
		}
		least = r.End
	}
	return true
}

// touches reports whether one of the runs, which ascend, has a slot from first to
// end.
func touches(runs []Run, first, end uint64) bool {
	i := sort.Search(len(runs), func(i int) bool { return runs[i].End > first })
	return i < len(runs) && runs[i].First < end
}

// findPlaces fills places: the runs before Keep, and the last slot that begins
// before Keep if the end of the file moves (ADR 0064 §6, step 4).
func (m *lookout) findPlaces() {
	for _, r := range m.pending.Runs {
		if r.First >= m.keepEnd {
			break
		}
		m.places = append(m.places, Run{First: r.First, End: min(r.End, m.keepEnd)})
	}
	last := m.keepEnd - 1
	if (m.cut || m.pending.Size > m.pending.Keep) && !touches(m.places, last, m.keepEnd) {
		m.places = append(m.places, Run{First: last, End: m.keepEnd})
	}
}

// result is what Missing returns.
func (m *lookout) result() ([]block.Ref, error) {
	if m.err != nil {
		return nil, m.err
	}
	slices.SortStableFunc(m.lacked, func(a, b lackedBlock) int { return a.at.compare(b.at) })
	var refs []block.Ref
	named := make(map[block.Ref]struct{}, len(m.lacked))
	for _, l := range m.lacked {
		if _, ok := named[l.ref]; !ok {
			named[l.ref] = struct{}{}
			refs = append(refs, l.ref)
		}
	}
	return refs, nil
}

// fail keeps err if it comes before the one that is kept. The nodes are not judged
// from the top down, since a join at a low level is looked for first.
func (m *lookout) fail(at blockAt, err error) {
	if m.err == nil || at.compare(m.errAt) < 0 {
		m.err, m.errAt = err, at
	}
}

// need returns the old node of o, and nil if it is not held or breaks a rule. Each
// place is asked for and judged once in a call.
func (m *lookout) need(o oldNode) *heldNode {
	at := blockAt{level: o.want.Level, first: o.first}
	h, ok := m.nodes[at]
	if !ok {
		h = m.judge(at, o)
		m.nodes[at] = h
	}
	return h
}

// judge asks for the node of o, and judges it as Splice does when it has fetched it.
// It looks at claims too, which Splice does not.
func (m *lookout) judge(at blockAt, o oldNode) *heldNode {
	ref := block.Ref{Kind: seal.KindIndirect, Name: o.name}
	plaintext, _ := m.held(ref)
	if plaintext == nil {
		m.lacked = append(m.lacked, lackedBlock{at: at, ref: ref})
		return nil
	}
	node, err := m.trees.layout.DecodeNode(plaintext, o.want)
	if err != nil {
		// DecodeNode made this error for this call alone, so it can be changed.
		var broken *MalformedError
		if errors.As(err, &broken) {
			broken.Ref = ref
		}
		m.fail(at, err)
		return nil
	}
	if o.want.Top && node.Shape().Used != m.grid.old.Used {
		m.fail(at, malformed(RuleRootUsed))
		return nil
	}
	o.node = node
	units, ok := m.grid.onGrid(o)
	if !ok || !m.claimsFit(o) {
		m.fail(at, ErrLayout)
		return nil
	}
	return &heldNode{oldNode: o, units: units}
}

// claimsFit reports whether no entry of o claims more entries for its child than its
// length can have. Each entry of a child of level 0 is at least one slot, and each
// of a higher one at least one whole range of base slots, or it ends the file. False
// claims of nodes that nobody fetched could else fill the top node at a point (ADR
// 0068 §13).
func (m *lookout) claimsFit(o oldNode) bool {
	if o.want.Level == 0 {
		return true
	}
	for i := range o.node.Len() {
		e := o.node.Entry(i)
		if e.Hole() {
			continue
		}
		most := slotCount(e.Span, m.grid.slot)
		if o.want.Level > 1 {
			most = slotCount(most, uint64(m.trees.layout.grid.base)) // ranges, rounded up
		}
		if uint64(e.Child.Entries) > most {
			return false
		}
	}
	return true
}

// needLeaf asks for the old leaf in a slot.
func (m *lookout) needLeaf(slot uint64, name seal.Name, span uint64) {
	at := blockAt{level: leafLevel, first: slot}
	ref := block.Ref{Kind: m.trees.layout.leaf, Name: name}
	plaintext, _ := m.held(ref)
	switch {
	case plaintext == nil:
		m.lacked = append(m.lacked, lackedBlock{at: at, ref: ref})
	case uint64(len(plaintext)) != span:
		m.fail(at, &MalformedError{Ref: ref, Rule: RuleLeaf})
	}
}

// goDown needs the nodes below h on the way to each place, and the leaves if they
// are asked for.
func (m *lookout) goDown(h *heldNode) {
	for i, u := range h.units {
		// No place is at Keep or after it, so nothing there is on a way.
		if u.isHole() || !touches(m.places, u.first, u.end) {
			continue
		}
		if h.want.Level > 0 {
			if child := m.need(childOf(h.oldNode, h.units, i)); child != nil {
				m.goDown(child)
			}
			continue
		}
		// The last slot before Keep can be a place that is in no run. Its leaf is not
		// asked for.
		if m.pending.Leaves && touches(m.pending.Runs, u.first, u.end) {
			m.needLeaf(u.first, u.name, h.node.Entry(i).Span)
		}
	}
}

// reach is a place, and the longest range around it that could fit in one node of
// some level.
type reach struct {
	slot uint64
	run  Run
}

// findJoins needs the old nodes that a join could take in, at each level below top,
// which is that of the old top node (ADR 0068 §13).
func (m *lookout) findJoins(top int) {
	if top == 0 || !m.cut && m.zeros(Run{End: m.keepEnd}) == 0 {
		return
	}

	// At level 0 the longest range is the same for each slot in it. So a long run
	// costs a step for each such range, and not for each slot.
	var reaches []reach
	next := uint64(0)
	for _, p := range m.places {
		for slot := max(p.First, next); slot < p.End; slot = next {
			run, isKnown := m.longest(0, reach{slot: slot})
			if isKnown {
				reaches = append(reaches, reach{slot: slot, run: run})
			}
			next = run.End
		}
	}

	// Above it the range also rests on the one that was found a level lower. Places
	// that share that one share all that follow.
	for level := 1; level < top; level++ {
		var above []reach
		for _, r := range reaches {
			run, isKnown := m.longest(level, r)
			if !isKnown {
				continue
			}
			if n := len(above); n == 0 || above[n-1].run != run {
				above = append(above, reach{slot: r.slot, run: run})
			}
		}
		reaches = above
	}
}

// longest returns the longest range around the place of below that could now fit in
// one node of the level, and needs each old node of that level in it. below has the
// range that was found one level lower, and no range at level 0.
//
// It is false if a node that decides is not held or breaks a rule. Then the run is
// what is known so far, or what that node covers. The next call goes on.
func (m *lookout) longest(level int, below reach) (Run, bool) {
	h, unknown, ok := m.nodeOnWay(level, below.slot)
	if !ok {
		return unknown, false
	}

	limit := uint64(m.trees.layout.grid.capacity(level))
	var run Run
	var all, clean tally
	hasNode := h != nil
	switch {
	case h != nil && (below.run.First > h.first || below.run.End < h.end):
		run = Run{First: h.first, End: h.end}
		all = m.tallyAround(h.units, below.run)
		if m.zeros(run) == 0 && (level == 0 || h.node.Len() > 1) {
			clean = all
		}
	case below.run != (Run{}):
		// All that is in it counts as nothing.
		run = below.run
	default:
		base := uint64(m.trees.layout.grid.base)
		first := below.slot - below.slot%base
		run = Run{First: first, End: first + base}
		all = holeTally()
	}

	isKnown := true
	for isKnown && (run.First > 0 || run.End < m.keepEnd) {
		length := run.End - run.First
		sibling := Run{First: run.End, End: run.End + length}
		parent := Run{First: run.First, End: sibling.End}
		isLeft := run.First/length%2 == 0
		if !isLeft {
			sibling = Run{First: run.First - length, End: run.First}
			parent = Run{First: sibling.First, End: run.End}
		}
		zeros := m.zeros(parent)
		// Without a cut and without zeros in it, a range has lost nothing. So it fits
		// only if it did before, and then it is in one old node or in one hole.
		isWhole := !m.cut && zeros == 0
		if isWhole && hasNode {
			break
		}

		sum := m.siblingSum(level, sibling)
		if isWhole && sum.hasNode {
			break
		}
		left, right := rangeSum{all: all, clean: clean}, sum
		if !isLeft {
			left, right = right, left
		}
		both := joinSums(level, left, right, zeros)
		if both.least > limit {
			break
		}
		if len(sum.hidden) > 0 {
			// The range could fit, so what hides its entries is needed. With it, the
			// same step is done again. The levels of the hidden nodes fall, so this ends.
			for _, o := range sum.hidden {
				if m.need(o) == nil {
					isKnown = false
				}
			}
			continue
		}
		run, all, clean = parent, both.all, both.clean
		hasNode = hasNode || sum.hasNode
	}
	m.needIn(level, m.top, run)
	return run, isKnown
}

// nodeOnWay returns the old node of the level that holds the slot, which is a place,
// and nil if the slot is in a hole above that level. It is false if a node on the
// way is not known. Then the run is what that node covers.
func (m *lookout) nodeOnWay(level int, slot uint64) (*heldNode, Run, bool) {
	h := m.top
	for h.want.Level > level {
		u := h.units[unitOver(h.units, slot)]
		if u.isHole() {
			return nil, Run{}, true
		}
		child := m.nodes[blockAt{level: h.want.Level - 1, first: u.first}]
		if child == nil {
			return nil, Run{First: u.first, End: u.end}, false
		}
		h = child
	}
	return h, Run{}, true
}

// unitOver is the index of the unit that holds the slot. The units are those of a
// node whose range holds the slot, and the slot is in the old file.
func unitOver(units []unit, slot uint64) int {
	return sort.Search(len(units), func(i int) bool { return units[i].end > slot })
}

// needIn needs each old node of the level in the range that begins before Keep. h is
// a node of a higher level that touches the range. What is between the two levels was
// needed before the range was accepted.
func (m *lookout) needIn(level int, h *heldNode, run Run) {
	end := min(run.End, m.keepEnd)
	for i := unitOver(h.units, run.First); i < len(h.units) && h.units[i].first < end; i++ {
		if h.units[i].isHole() {
			continue
		}
		child := m.need(childOf(h.oldNode, h.units, i))
		if child != nil && child.want.Level > level {
			m.needIn(level, child, run)
		}
	}
}

// zeros is the number of chunks of zeros in the range before Keep. Those after it
// take no old entry away that counts.
func (m *lookout) zeros(r Run) uint64 {
	end := min(r.End, m.keepEnd)
	if m.pending.Zeros == nil || r.First >= end {
		return 0
	}
	return min(m.pending.Zeros(r.First, end), end-r.First)
}

// tally is a number of entries in the order of the file, where holes that touch are
// one. The zero tally is of nothing, so holes on both sides of it touch.
type tally struct {
	entries   uint64
	holeFirst bool
	holeLast  bool
}

func holeTally() tally {
	return tally{entries: 1, holeFirst: true, holeLast: true}
}

// tallyOf is the tally of units that lie side by side in one node.
func tallyOf(units []unit) tally {
	n := len(units)
	if n == 0 {
		return tally{}
	}
	return tally{entries: uint64(n), holeFirst: units[0].isHole(), holeLast: units[n-1].isHole()}
}

// joinTallies is the tally of a and then b.
func joinTallies(a, b tally) tally {
	switch {
	case a.entries == 0:
		return b
	case b.entries == 0:
		return a
	}
	n := a.entries + b.entries
	if a.holeLast && b.holeFirst {
		n--
	}
	return tally{entries: n, holeFirst: a.holeFirst, holeLast: b.holeLast}
}

// tallyAround is the tally of the units that begin before Keep, without what lies in
// the range out. The zero Run leaves nothing out. A hole that reaches out of the
// range counts there.
func (m *lookout) tallyAround(units []unit, out Run) tally {
	units = units[:m.countKept(units)]
	if out == (Run{}) {
		return tallyOf(units)
	}
	before := sort.Search(len(units), func(i int) bool { return units[i].first >= out.First })
	all := tallyOf(units[:before])
	if out.End < m.keepEnd {
		all = joinTallies(all, tallyOf(units[unitOver(units, out.End):]))
	}
	return all
}

// countKept is the number of units that begin before Keep.
func (m *lookout) countKept(units []unit) int {
	return sort.Search(len(units), func(i int) bool { return units[i].first >= m.keepEnd })
}

// sumKey is a range at a level.
type sumKey struct {
	level int
	run   Run
}

// rangeSum is what the entries of the parents say of a range at a level.
type rangeSum struct {
	all     tally  // all old entries that count
	clean   tally  // those of the old nodes that nothing can have changed
	least   uint64 // the range has at least as many entries now
	hasNode bool   // an old node of this level or of a higher one is in it

	// hidden are the nodes of a higher level that must be there before the entries
	// under them can be counted. They count as nothing until then.
	hidden []oldNode
}

// joinSums is the sum of a range from those of its halves. zeros is the number of
// chunks of zeros in it. Its least is the greatest of the three numbers of ADR 0068
// §13: a range never has fewer entries than one of its halves.
func joinSums(level int, left, right rangeSum, zeros uint64) rangeSum {
	s := rangeSum{
		all:     joinTallies(left.all, right.all),
		clean:   joinTallies(left.clean, right.clean),
		hasNode: left.hasNode || right.hasNode,
		hidden:  slices.Concat(left.hidden, right.hidden),
	}
	s.least = max(lessZeros(level, s.all.entries, zeros), s.clean.entries, left.least, right.least)
	return s
}

// lessZeros is the least that is left of a number of entries of a level after some
// slots with data became holes. One such slot takes at most 2 entries away at level
// 0, and a loss of a is one of at most 2a+2 a level higher (ADR 0068 §13).
func lessZeros(level int, entries, zeros uint64) uint64 {
	if zeros == 0 {
		return entries
	}
	loss := uint64(2)
	for range level {
		// A small grid can have so many levels that this would wrap. No tree has as
		// many entries as the bound.
		loss = min(2*loss+2, 1<<40)
	}
	if zeros > entries/loss {
		return 0
	}
	return entries - zeros*loss
}

// siblingSum is the sum of a range that no place of this search is in. Several
// places can ask for one range.
func (m *lookout) siblingSum(level int, run Run) rangeSum {
	key := sumKey{level: level, run: run}
	s, ok := m.sums[key]
	if !ok {
		s = m.sumOf(level, m.top, run)
		if len(s.hidden) == 0 {
			m.sums[key] = s
		}
	}
	return s
}

// sumOf is the sum of a range at a level. h is a node of a higher level whose range
// holds all of the range that begins before Keep.
//
// It ends, since a range that is halved touches two units of h, and the units of a
// node above level 0 begin at multiples of base.
func (m *lookout) sumOf(level int, h *heldNode, run Run) rangeSum {
	if run.First >= m.keepEnd {
		return rangeSum{}
	}
	i := unitOver(h.units, run.First)
	u := h.units[i]
	if u.end < min(run.End, m.keepEnd) {
		mid := run.First + (run.End-run.First)/2
		left := m.sumOf(level, h, Run{First: run.First, End: mid})
		right := m.sumOf(level, h, Run{First: mid, End: run.End})
		return joinSums(level, left, right, m.zeros(run))
	}
	if u.isHole() {
		return rangeSum{all: holeTally(), least: 1}
	}
	if h.want.Level-1 == level {
		return m.sumOfNode(level, h, i)
	}

	// The range of a last cell can go on after the old end, where nothing is.
	isInside := run.First <= u.first && u.end <= run.End
	if isInside && u.child.Entries > 1 && min(u.end, m.grid.oldSlots) <= m.keepEnd &&
		m.zeros(Run{First: u.first, End: u.end}) == 0 {
		// It did not fit in one node of a lower level, and has lost nothing.
		return rangeSum{least: math.MaxUint64, hasNode: true}
	}
	if child := m.nodes[blockAt{level: h.want.Level - 1, first: u.first}]; child != nil {
		return m.sumOf(level, child, run)
	}
	return rangeSum{hasNode: true, hidden: []oldNode{childOf(h.oldNode, h.units, i)}}
}

// sumOfNode is the sum of the old node of the level that unit i of h stands for. Its
// entry says all, unless the cut goes through the node. Then the node is on the way
// to the last slot before Keep.
func (m *lookout) sumOfNode(level int, h *heldNode, i int) rangeSum {
	u := h.units[i]
	s := rangeSum{
		all: tally{
			entries:   uint64(u.child.Entries),
			holeFirst: u.child.HoleFirst,
			holeLast:  u.child.HoleLast,
		},
		hasNode: true,
	}
	if min(u.end, m.grid.oldSlots) > m.keepEnd {
		child := m.nodes[blockAt{level: level, first: u.first}]
		if child == nil {
			return rangeSum{hasNode: true, hidden: []oldNode{childOf(h.oldNode, h.units, i)}}
		}
		s.all = m.tallyAround(child.units, Run{})
	}
	zeros := m.zeros(Run{First: u.first, End: u.end})
	// Above level 0, a join at a lower level can have taken the only entry of a node
	// into a cell that goes on beside it.
	if zeros == 0 && (level == 0 || u.child.Entries > 1) {
		s.clean = s.all
	}
	s.least = max(lessZeros(level, s.all.entries, zeros), s.clean.entries)
	return s
}
