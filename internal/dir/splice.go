package dir

// The splice: the new tree of a directory after a change. ADR 0066 §3 fixes it
// for the new entries alone, so it is judged by that, and by Check. It shares no
// code with Check but the codec, so that one fault is not in both.
//
// A range that fits at one level fits at every level above it, since it then
// touches one cell there. So all that the levels say of a range is the lowest
// level at which it fits, and what one block of that level would hold. That is a
// spliceState. The state of a range follows from those of its two halves, and
// the state of the range of all hashes is the new tree.
//
// The sums in the nodes give the states without the blocks. So the shape is
// worked out from what is known, and the blocks that it needs beside those on the
// way to a change are fetched, until nothing is missing (§11). Only then is
// anything encoded.

import (
	"context"
	"errors"
	"slices"
	"sort"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/tree"
)

// spliceErrCut is the result for entries of one hash that are too much for a
// leaf. That cannot occur with the limits of the format (ADR 0066 §3), so it is a
// fault of strata.
var spliceErrCut = errors.New("the entries of one hash do not fit in a leaf")

// spliceErrSums is the result for a new tree whose sums are false, though no
// unread node can be the cause. That cannot occur, so it is a fault of strata.
var spliceErrSums = errors.New("the sums of the new tree do not fit its shape")

// spliceBlock is a block of the old tree, or the entries of an inline directory.
type spliceBlock struct {
	level int
	rng   Range
	name  seal.Name
	sum   Sum // what its parent or the root says

	isRead  bool
	changes []Change // on a way: those of a leaf, or those between the children of a node
	kids    []*spliceBlock
	// entries is what a leaf holds. For a node it is the new entries that are in
	// the range of none of its children.
	entries []Entry
}

// spliceState is what a range of the new tree holds, as one block of the lowest
// level at which the range fits. An empty range has the state nil. If old is
// set, the content is that of an old block that was not read. Else it is in parts
// at level 0, and in cells above it.
//
// The first four fields come from the sums, so they are right before the blocks
// that are joined were read. Until then those blocks are in splice.needs, and
// parts and cells lack what they hold. Nothing may be encoded from such a state.
type spliceState struct {
	level int
	nodes int // the number of cells above level 0, also of those that are not read
	bytes uint64
	count uint64

	old   *spliceBlock
	parts [][]Entry
	cells []spliceCell

	// isPending says that a node with one child must be read before anything of the
	// range is known. All else is then zero.
	isPending bool
}

// spliceCell is a finished cell one level below the state that holds it. Its own
// state can be of a lower level. Then only nodes with one child are between them.
type spliceCell struct {
	rng   Range
	state *spliceState
}

// isChain reports whether s is an old node with one child that was not read. The
// range then fits at a lower level too, and only the node tells at which (ADR
// 0066 §11).
func (s *spliceState) isChain() bool {
	return s.old != nil && s.level > 0 && s.old.sum.Nodes == 1
}

// width is the number of cells of the level below that the range of s touches.
// level is above 0, and s fits at it.
func (s *spliceState) width(level int) int {
	if s.level < level {
		return 1
	}
	return s.nodes
}

// splice is one call of Splice.
type splice struct {
	dirs *Dirs
	old  Root
	top  *spliceBlock
	ways []*spliceBlock // the blocks on the way to a change

	needs []*spliceBlock // what the last look at the shape asked for

	// known has the old blocks that were read, and what is in blocks. No new block
	// can equal an old one that was not read: the new tree still names that one, or
	// it was read to make what replaces it.
	known  map[block.Ref]struct{}
	blocks []tree.Block
}

// Splice returns the root of the directory after the changes, and the blocks to
// store, children first. It stores nothing. The changes ascend by Cookie. After
// an error the Root is the zero Root, and there are no blocks.
//
// It fetches the blocks on the way to a change. After a removal it can also need
// blocks beside them, since two blocks that fit in one must become one (ADR 0066
// §11). If blocks that it needs are lost, the error is a *LostError, and §8 says
// what the caller does then. Any other error of Fetch or Name is returned as it
// is. ctx acts only through Fetch.
//
// It returns ErrInvalid for changes that break their contract, ErrConflict if the
// directory does not hold what they expect, ErrFull and ErrTooDeep. A
// *MalformedError is for the old root.
func (d *Dirs) Splice(ctx context.Context, old Root, changes []Change) (Root, []tree.Block, error) {
	if err := checkRoot(old, d.limits); err != nil {
		return Root{}, nil, err
	}
	if !d.spliceIsValid(changes) {
		return Root{}, nil, ErrInvalid
	}
	s := &splice{dirs: d, old: old, known: make(map[block.Ref]struct{})}
	if err := s.open(changes); err != nil {
		return Root{}, nil, err
	}
	if err := s.goDown(ctx); err != nil {
		return Root{}, nil, err
	}
	if err := s.apply(changes); err != nil {
		return Root{}, nil, err
	}
	state, err := s.settle(ctx)
	if err != nil {
		return Root{}, nil, err
	}
	root, err := s.finish(state)
	if err != nil {
		return Root{}, nil, err
	}
	return root, s.blocks, nil
}

// spliceIsValid reports whether the changes keep the contract of Splice (ADR 0066
// §11, step 1).
func (d *Dirs) spliceIsValid(changes []Change) bool {
	for i, c := range changes {
		if i > 0 && c.Cookie <= changes[i-1].Cookie {
			return false
		}
		if c.Old == c.New || !d.spliceCanHold(c.Cookie, c.Old) || !d.spliceCanHold(c.Cookie, c.New) {
			return false
		}
	}
	return len(changes) > 0
}

// spliceCanHold reports whether cookie can hold e. Only the zero Entry as a whole
// is nothing.
func (d *Dirs) spliceCanHold(cookie uint64, e Entry) bool {
	if e == (Entry{}) {
		return true
	}
	// judgeEntry leaves the length to the leaf's own field, which a caller's entry
	// does not have.
	if e.Cookie != cookie || len(e.Name) == 0 || len(e.Name) > maxName {
		return false
	}
	if _, rule := judgeEntry(nil, 0, e, Whole()); rule != 0 {
		return false
	}
	return hashOf(cookie) == d.hasher.DirHash(e.Name)
}

// open makes the top block from the old root. An empty or inline directory has
// none in the bucket. Its entries then stand for a leaf that was read.
func (s *splice) open(changes []Change) error {
	s.top = &spliceBlock{
		level:   int(s.old.Depth),
		rng:     Whole(),
		name:    s.old.Name,
		sum:     Sum{Bytes: s.old.Size, Count: s.old.Count},
		changes: changes,
	}
	if s.old.Name != (seal.Name{}) {
		return nil
	}
	entries, err := readEntries(s.old.Inline[:s.old.Size], int(s.old.Count), Whole())
	if err != nil {
		return err
	}
	s.top.isRead, s.top.entries = true, entries
	s.ways = []*spliceBlock{s.top}
	return nil
}

// goDown fetches the blocks on the way to each change, level by level (ADR 0066
// §11, step 2).
func (s *splice) goDown(ctx context.Context) error {
	if s.top.isRead {
		return nil
	}
	for blocks := []*spliceBlock{s.top}; len(blocks) > 0; {
		if err := s.fetch(ctx, blocks, false); err != nil {
			return err
		}
		s.ways = append(s.ways, blocks...)
		var below []*spliceBlock
		for _, b := range blocks {
			below = append(below, b.handDown()...)
		}
		blocks = below
	}
	return nil
}

// handDown gives the changes of a node to the children whose ranges they are in,
// and returns those children. The node keeps the changes between them. A leaf
// has no children and keeps all.
func (b *spliceBlock) handDown() []*spliceBlock {
	var below []*spliceBlock
	var between []Change // a new slice, since b.changes is the caller's memory
	rest := b.changes
	for _, kid := range b.kids {
		first, end := kid.rng.Start, kid.rng.Start+1<<kid.rng.Bits
		from := sort.Search(len(rest), func(i int) bool { return hashOf(rest[i].Cookie) >= first })
		to := sort.Search(len(rest), func(i int) bool { return hashOf(rest[i].Cookie) >= end })
		between = append(between, rest[:from]...)
		if from < to {
			kid.changes = rest[from:to]
			below = append(below, kid)
		}
		rest = rest[to:]
	}
	if len(b.kids) > 0 {
		b.changes = append(between, rest...)
	}
	return below
}

// fetch reads the blocks, which are of one level and ascend, at most 8 at a time.
// It fetches all of them even if some are lost, so that the caller learns of
// every lost block of the level at once (ADR 0066 §11). isJoin says that they are
// not on the way to a change.
func (s *splice) fetch(ctx context.Context, blocks []*spliceBlock, isJoin bool) error {
	// Each job writes only its own block and its own element.
	lost := make([]error, len(blocks))
	err := tree.Each(ctx, len(blocks), func(ctx context.Context, i int) error {
		err := s.read(ctx, blocks[i])
		if spliceIsLost(err) {
			lost[i] = err
			return nil
		}
		return err
	})
	if err != nil {
		return err
	}
	if err := spliceLost(blocks, lost, isJoin); err != nil {
		return err
	}
	for _, b := range blocks {
		s.known[block.Ref{Kind: spliceKind(b.level), Name: b.name}] = struct{}{}
	}
	return nil
}

// read fetches one block, and judges it by what the old tree says of it.
func (s *splice) read(ctx context.Context, b *spliceBlock) error {
	want := Expect{Level: b.level, Range: b.rng, Top: b == s.top, Sum: b.sum}
	if b.level == 0 {
		entries, err := s.dirs.fetchLeaf(ctx, b.name, want)
		if err != nil {
			return err
		}
		b.isRead, b.entries = true, entries
		return nil
	}
	children, err := s.dirs.fetchNode(ctx, b.name, want)
	if err != nil {
		return err
	}
	b.isRead, b.kids = true, make([]*spliceBlock, len(children))
	for i, c := range children {
		b.kids[i] = &spliceBlock{level: b.level - 1, rng: c.Range, name: c.Name, sum: c.Sum}
	}
	return nil
}

// spliceKind is the kind of a block of the given level (ADR 0066 §2).
func spliceKind(level int) seal.Kind {
	if level == 0 {
		return seal.KindDirent
	}
	return seal.KindIndirect
}

// spliceIsLost reports whether err says that a block is missing or damaged, or of a
// version that this release does not know. The next point can succeed after any
// other failure, so none of those is a loss (ADR 0066 §8).
func spliceIsLost(err error) bool {
	return errors.Is(err, block.ErrMissing) || errors.Is(err, block.ErrDamaged) ||
		errors.Is(err, ErrMalformed) || errors.Is(err, seal.ErrNewer)
}

// spliceLost returns the *LostError for the blocks that have an error in lost, and
// nil if none has.
func spliceLost(blocks []*spliceBlock, lost []error, isJoin bool) error {
	var first error
	var ranges []Range
	for i, err := range lost {
		if err == nil {
			continue
		}
		if first == nil {
			first = err
		}
		r := blocks[i].rng
		if isJoin && r.Bits < hashBits {
			// The range that held too much for one block before the change. If nothing
			// in it shrinks, the block is not needed (ADR 0066 §8).
			r = Range{Start: r.Start &^ (1 << r.Bits), Bits: r.Bits + 1}
		}
		ranges = append(ranges, r)
	}
	if first == nil {
		return nil
	}
	return &LostError{Join: isJoin, Ranges: spliceOutermost(ranges), Err: first}
}

// spliceOutermost sorts the ranges and drops each that is inside another. Twice
// the range of one lost block can hold that of the next.
func spliceOutermost(ranges []Range) []Range {
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].Start != ranges[j].Start {
			return ranges[i].Start < ranges[j].Start
		}
		return ranges[i].Bits > ranges[j].Bits
	})
	kept := ranges[:0]
	for _, r := range ranges {
		if len(kept) == 0 || !kept[len(kept)-1].holds(r) {
			kept = append(kept, r)
		}
	}
	return kept
}

// apply compares each change with what the directory holds, and makes it (ADR 0066
// §11, step 3). Then it judges the new number of entries.
func (s *splice) apply(changes []Change) error {
	for _, b := range s.ways {
		var err error
		if b.entries, err = spliceApply(b.entries, b.changes); err != nil {
			return err
		}
	}
	count := uint64(s.old.Count)
	for _, c := range changes {
		if c.Old == (Entry{}) {
			count++
		}
	}
	// Each removed entry was found, so this cannot go below 0.
	for _, c := range changes {
		if c.New == (Entry{}) {
			count--
		}
	}
	if count > uint64(MaxEntries) {
		return ErrFull
	}
	return nil
}

// spliceApply returns the entries after the changes, in a new slice if there are
// any. A gap between the children of a node holds nothing, so there each change
// must expect nothing.
func spliceApply(entries []Entry, changes []Change) ([]Entry, error) {
	if len(changes) == 0 {
		return entries, nil
	}
	list := make([]Entry, 0, len(entries)+len(changes))
	for _, c := range changes {
		for len(entries) > 0 && entries[0].Cookie < c.Cookie {
			list = append(list, entries[0])
			entries = entries[1:]
		}
		var held Entry
		if len(entries) > 0 && entries[0].Cookie == c.Cookie {
			held = entries[0]
			entries = entries[1:]
		}
		if held != c.Old {
			return nil, ErrConflict
		}
		if c.New != (Entry{}) {
			list = append(list, c.New)
		}
	}
	list = append(list, entries...)
	if spliceHasTwins(list) {
		return nil, ErrConflict
	}
	return list, nil
}

// spliceHasTwins reports whether a name is in the list twice. Equal names have
// equal hashes, and at most 128 cookies have one hash, which bounds the inner loop.
func spliceHasTwins(list []Entry) bool {
	for i, e := range list {
		for j := i - 1; j >= 0 && hashOf(list[j].Cookie) == hashOf(e.Cookie); j-- {
			if list[j].Name == e.Name {
				return true
			}
		}
	}
	return false
}

// settle returns the state of the range of all hashes, once every block that the
// new tree needs was read (ADR 0066 §11, step 4).
//
// Only a node with one child hides another need. So one look finds all others,
// also those of a join inside another join, and the shape is worked out again
// after each fetch. The highest level goes first, so the leaves that a node shows
// to be needed are in one fetch with those that were known before. Each round
// reads a block that was not read before, and what a round can ask for lies in
// ranges that the changes made smaller. So it ends.
//
// The state is returned only if nothing is needed, since it can lack content else,
// and only if its sums can be true.
func (s *splice) settle(ctx context.Context) (*spliceState, error) {
	for {
		s.needs = nil
		state, err := s.stateOf(s.top)
		if err != nil {
			return nil, err
		}
		if state != nil && !state.isPending && state.bytes <= InlineSize {
			s.needAll(state)
		}
		if len(s.needs) == 0 {
			if !s.hasFalseSums(state) {
				return state, nil
			}
			if err := s.findFalseSums(ctx, state); err != nil {
				return nil, err
			}
			continue
		}
		highest := 0
		for _, b := range s.needs {
			highest = max(highest, b.level)
		}
		blocks := slices.DeleteFunc(s.needs, func(b *spliceBlock) bool { return b.level < highest })
		// A longer range asks after the shorter ones in it, also for a block that lies
		// before theirs. The ranges of one level do not overlap.
		sort.Slice(blocks, func(i, j int) bool { return blocks[i].rng.Start < blocks[j].rng.Start })
		if err := s.fetch(ctx, blocks, true); err != nil {
			return nil, err
		}
	}
}

// hasFalseSums reports whether the new tree has nodes though all of its entries
// would fit in one leaf. No sound tree is so, and CheckRoot would refuse the root.
// The cause is an unread node: RuleSum accepts such sums, because it would else
// refuse the whole parent (ADR 0066 §11).
func (s *splice) hasFalseSums(state *spliceState) bool {
	return state != nil && state.level > 0 && state.bytes <= uint64(s.dirs.limits.leaf)
}

// findFalseSums reads the unread node with the lowest range that has false sums, or
// has them below it. A false node of level 1 always breaks RuleGrid or RuleChild
// when it is read. One of level 2 can pass, but then it holds a false one of level
// 1, which the next look finds. So this ends. A tree of at most InlineSize bytes
// does not get here, since needAll asks for its blocks first.
//
// The *LostError has the range of all hashes, because the new directory would have
// to be one leaf, and the change that made it so small can be anywhere (§11).
func (s *splice) findFalseSums(ctx context.Context, state *spliceState) error {
	b := s.falseNode(state)
	if b == nil {
		return spliceErrSums
	}
	err := s.fetch(ctx, []*spliceBlock{b}, true)
	var lost *LostError
	if errors.As(err, &lost) {
		lost.Ranges = []Range{Whole()}
	}
	return err
}

// falseNode returns the first unread node with two or more children whose entries
// would fit in one leaf, and nil if there is none. The cells ascend, so the first
// has the lowest range.
func (s *splice) falseNode(state *spliceState) *spliceBlock {
	if b := state.old; b != nil {
		if b.level > 0 && b.sum.Nodes >= 2 && b.sum.Bytes <= uint64(s.dirs.limits.leaf) {
			return b
		}
		return nil
	}
	for _, c := range state.cells {
		if b := s.falseNode(c.state); b != nil {
			return b
		}
	}
	return nil
}

// needAll asks for every unread block of a new tree whose entries go into the
// record (ADR 0066 §11, "What Splice fetches beside the way to a change"). With
// the limits of the format and true sums that is at most one leaf. With false sums
// it can be a node, and then that node or one below it fails when it is read.
//
// A block that a join has asked for is in no state any more, so none is asked for
// twice.
func (s *splice) needAll(state *spliceState) {
	if state.old != nil {
		s.needs = append(s.needs, state.old)
	}
	for _, c := range state.cells {
		s.needAll(c.state)
	}
}

// need asks for the blocks of unread states, and returns the state of a range of
// which nothing is known before they are read. At least one of them is a node with
// one child. A join of other blocks asks for them without it.
func (s *splice) need(states ...*spliceState) *spliceState {
	for _, st := range states {
		s.needs = append(s.needs, st.old)
	}
	return &spliceState{isPending: true}
}

// stateOf is the state of the range of an old block, with the changes in it.
func (s *splice) stateOf(b *spliceBlock) (*spliceState, error) {
	if !b.isRead {
		return &spliceState{
			level: b.level,
			nodes: b.sum.Nodes,
			bytes: b.sum.Bytes,
			count: uint64(b.sum.Count),
			old:   b,
		}, nil
	}
	return s.stateIn(b.rng, b.kids, b.entries)
}

// stateIn is the state of the range x, which holds the old blocks kids and,
// between them, entries. It works out the two halves first, since what an unread
// block beside x counts can depend on them (ADR 0066 §11).
//
// Each step halves x, or goes to a child one level down with the same range. So
// the stack is bounded, whatever the bucket holds.
func (s *splice) stateIn(x Range, kids []*spliceBlock, entries []Entry) (*spliceState, error) {
	if len(kids) == 0 {
		if len(entries) == 0 {
			return nil, nil
		}
		size := uint64(0)
		for i := range entries {
			size += uint64(entries[i].Size())
		}
		if size <= uint64(s.dirs.limits.leaf) {
			return &spliceState{bytes: size, count: uint64(len(entries)), parts: [][]Entry{entries}}, nil
		}
	}
	if len(kids) == 1 && kids[0].rng == x {
		return s.stateOf(kids[0])
	}
	if x.Bits == 0 {
		return nil, spliceErrCut
	}

	low, high := x.halves()
	k := sort.Search(len(kids), func(i int) bool { return kids[i].rng.Start >= high.Start })
	e := sort.Search(len(entries), func(i int) bool { return hashOf(entries[i].Cookie) >= high.Start })
	a, err := s.stateIn(low, kids[:k], entries[:e])
	if err != nil {
		return nil, err
	}
	b, err := s.stateIn(high, kids[k:], entries[e:])
	if err != nil {
		return nil, err
	}
	return s.merge(x, a, b)
}

// merge is the state of x from those of its halves a and b.
func (s *splice) merge(x Range, a, b *spliceState) (*spliceState, error) {
	if a == nil {
		return s.grow(b), nil
	}
	if b == nil {
		return s.grow(a), nil
	}
	if a.isPending || b.isPending {
		return &spliceState{isPending: true}, nil
	}

	// x fits at no level below that of either half. At the level above both it always
	// fits, since each half is then one cell, and a node has room for two.
	level := max(a.level, b.level)
	fits := s.fits(level, a, b)
	// A node with one child can turn out to be much less than one block of its level.
	// To go on with its sums could ask for a block that only a longer range needs, or
	// find the tree too deep where it is not.
	if fits && (a.isChain() && a.level == level || b.isChain() && b.level == level) {
		return s.needAt(level, a, b), nil
	}
	if !fits {
		level++
	}
	if level > MaxDepth {
		return nil, ErrTooDeep
	}
	if level == 0 {
		return s.joinLeaves(a, b), nil
	}
	return s.joinCells(x, level, a, b), nil
}

// grow is the state of a range whose other half is empty. Its blocks keep their
// bytes and only their range grows, except for a node with one child: that names
// the range of the child, which grows too (ADR 0066 §11).
func (s *splice) grow(state *spliceState) *spliceState {
	if state != nil && !state.isPending && state.isChain() {
		return s.need(state)
	}
	return state
}

// fits reports whether two halves fit in one block of the level, which is not
// below that of either.
func (s *splice) fits(level int, a, b *spliceState) bool {
	if level == 0 {
		return a.bytes+b.bytes <= uint64(s.dirs.limits.leaf)
	}
	return a.width(level)+b.width(level) <= s.dirs.limits.node
}

// needAt asks for the unread nodes of the level among two halves that fit in one
// node of it. At least one has one child, so it must be read before anything else
// of the longer range is known. One with more children will be joined at this level
// in any case.
func (s *splice) needAt(level int, a, b *spliceState) *spliceState {
	var unread []*spliceState
	for _, st := range []*spliceState{a, b} {
		if st.old != nil && st.level == level {
			unread = append(unread, st)
		}
	}
	return s.need(unread...)
}

// joinLeaves is the state of two halves that fit in one leaf. It asks for each
// half that was not read. The sums are right without it, so a longer range can go
// on from here.
func (s *splice) joinLeaves(a, b *spliceState) *spliceState {
	var parts [][]Entry
	for _, st := range []*spliceState{a, b} {
		if st.old != nil {
			s.needs = append(s.needs, st.old)
		}
		parts = append(parts, st.parts...)
	}
	return &spliceState{bytes: a.bytes + b.bytes, count: a.count + b.count, parts: parts}
}

// joinCells is the state of the halves a and b of x, which fit in one node of the
// level and in no block below it. So a half of a lower level is a finished cell.
// It asks for each half of the level that was not read. That is a node with two or
// more children, since merge has stopped at any other. So the sums are right
// without it, as in joinLeaves.
func (s *splice) joinCells(x Range, level int, a, b *spliceState) *spliceState {
	low, high := x.halves()
	var cells []spliceCell
	for _, half := range []spliceCell{{rng: low, state: a}, {rng: high, state: b}} {
		switch {
		case half.state.level < level:
			cells = append(cells, half)
		case half.state.old != nil:
			s.needs = append(s.needs, half.state.old)
		case cells == nil:
			// Nothing else uses the state of a half, so its list can be taken.
			cells = half.state.cells
		default:
			cells = append(cells, half.state.cells...)
		}
	}
	return &spliceState{
		level: level,
		nodes: a.width(level) + b.width(level),
		bytes: a.bytes + b.bytes,
		count: a.count + b.count,
		cells: cells,
	}
}

// finish encodes the new blocks and returns the new root. state is that of the
// range of all hashes, and its level is the first at which that is a cell. So it
// is the depth (ADR 0066 §3).
func (s *splice) finish(state *spliceState) (Root, error) {
	if state == nil {
		return Root{}, nil
	}
	root := Root{Size: state.bytes, Count: uint32(state.count)}
	if state.bytes <= InlineSize {
		// The record has the entries as a leaf packs them, so the encoder of a leaf
		// makes them, with the limit of the record.
		b, err := encodeLeaf(Whole(), state.gather(nil), limits{leaf: InlineSize})
		if err != nil {
			return Root{}, err
		}
		copy(root.Inline[:], b[headerSize:])
		return root, nil
	}
	top, err := s.encode(Whole(), state, true)
	if err != nil {
		return Root{}, err
	}
	root.Depth, root.Name = uint32(state.level), top.Name
	return root, nil
}

// gather adds all entries below the state to list. Every block below it was read.
func (s *spliceState) gather(list []Entry) []Entry {
	for _, part := range s.parts {
		list = append(list, part...)
	}
	for _, c := range s.cells {
		list = c.state.gather(list)
	}
	return list
}

// encode makes the block of a state whose range x is final, with all that is new
// below it, and returns what a parent says of it. An old block that was not read
// keeps its name and its sums, also if its range grew.
func (s *splice) encode(x Range, state *spliceState, isTop bool) (Child, error) {
	if state.old != nil {
		return Child{Name: state.old.name, Range: x, Sum: state.old.sum}, nil
	}
	if state.level == 0 {
		plaintext, err := encodeLeaf(x, slices.Concat(state.parts...), s.dirs.limits)
		if err != nil {
			return Child{}, err
		}
		return s.add(x, 0, plaintext, Sum{Bytes: state.bytes, Count: uint32(state.count)})
	}
	children := make([]Child, len(state.cells))
	for i, c := range state.cells {
		var err error
		if children[i], err = s.encodeCell(c, state.level-1); err != nil {
			return Child{}, err
		}
	}
	return s.encodeNode(x, state.level, isTop, children)
}

// encodeCell makes a finished cell of the level. If its range fits at a lower level
// too, there is one block of each level from that one up, and each node has one
// child (ADR 0066 §3).
func (s *splice) encodeCell(c spliceCell, level int) (Child, error) {
	child, err := s.encode(c.rng, c.state, false)
	for l := c.state.level + 1; err == nil && l <= level; l++ {
		child, err = s.encodeNode(c.rng, l, false, []Child{child})
	}
	return child, err
}

// encodeNode makes one node.
func (s *splice) encodeNode(x Range, level int, isTop bool, children []Child) (Child, error) {
	plaintext, err := encodeNode(level, x, isTop, children, s.dirs.limits)
	if err != nil {
		return Child{}, err
	}
	// The encoder has refused more than MaxEntries.
	size, count := totals(children)
	return s.add(x, level, plaintext, Sum{Nodes: len(children), Bytes: size, Count: uint32(count)})
}

// add names a new block and lists it, unless it is listed or the old tree has it.
// It returns what a parent says of the block.
func (s *splice) add(x Range, level int, plaintext []byte, sum Sum) (Child, error) {
	ref, err := s.dirs.blocks.Name(spliceKind(level), plaintext)
	if err != nil {
		return Child{}, err
	}
	if _, ok := s.known[ref]; !ok {
		s.known[ref] = struct{}{}
		s.blocks = append(s.blocks, tree.Block{Ref: ref, Plaintext: plaintext})
	}
	return Child{Name: ref.Name, Range: x, Sum: sum}, nil
}
