package dir

// What a change needs of the old tree. A consistency point splices without a
// fetch, so a step asks here first which old blocks its Splice and Check will want
// (ADR 0068 §3, §13).
//
// All is judged around the places of the step, which are the hashes of its
// changes. The 57 ranges that hold a place each hold the one before. So the
// longest of them that fits in one block of a level is found by a look at each,
// and what is in them is summed from the inside out. The sums come from the
// parents, and what the sets and the step add to them is exact.
//
// How many blocks a range touches follows from the ranges in it that are split:
// those of the stored directory, with those that the sets and the step make or
// undo. The step can do that only to ranges that hold a place of it, which are the
// ranges that are looked at here.
//
// Some of it is not known before a block is there. Then a number of blocks is
// taken that is too high and never too low, so a block is named only if it is
// needed for certain. The caller calls again with what was named. When nothing is
// named any more, nothing is unknown that could change the answer.

import (
	"cmp"
	"encoding/binary"
	"math/bits"
	"slices"
	"sort"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/tree"
)

// Splits says for which ranges around the cookie of one change that changed. Bit b of element l
// stands for the range of 2^b hashes, at level l.
type Splits struct {
	Made   [MaxDepth]uint64 // split now, and not before
	Undone [MaxDepth]uint64 // split before, and not now
}

// Sums is what the changes of the sets add to a range of the stored directory.
type Sums struct {
	Bytes, Count int64           // of the entries in the range
	Splits       [MaxDepth]int64 // by level: the ranges in it that are split now, less those in the stored directory
}

// lookoutRanges is the number of ranges that hold one hash.
const lookoutRanges = hashBits + 1

// lookoutEntry is what counts of an entry of a leaf.
type lookoutEntry struct {
	hash uint64
	size int64
}

// lookoutBlock is a block of the old tree, or the entries of an empty or inline
// directory.
type lookoutBlock struct {
	level int
	rng   Range
	name  seal.Name
	sum   Sum // what its parent or the root says
	isTop bool

	isAsked bool
	isRead  bool // it is held, and breaks no rule
	isOnWay bool
	kids    []*lookoutBlock
	entries []lookoutEntry
}

func (b *lookoutBlock) ref() block.Ref {
	if b.level == 0 {
		return leafRef(b.name)
	}
	return nodeRef(b.name)
}

// compare is the order of the result and of the errors: from the top down, and then
// by range.
func (b *lookoutBlock) compare(c *lookoutBlock) int {
	return cmp.Or(cmp.Compare(c.level, b.level), cmp.Compare(b.rng.Start, c.rng.Start))
}

// kidFrom is the index of the first kid whose range ends at or after hash, or
// len(b.kids).
func (b *lookoutBlock) kidFrom(hash uint64) int {
	return sort.Search(len(b.kids), func(i int) bool { return b.kids[i].rng.last() >= hash })
}

// isFalse reports whether b, which is no top block, has sums that no true node has.
// All of its entries would fit in one leaf, so it would not be there (ADR 0068
// §13).
func (b *lookoutBlock) isFalse(l limits) bool {
	return b.level > 0 && !b.isTop && b.sum.Nodes >= 2 && b.sum.Bytes <= uint64(l.leaf)
}

// lookoutTally is what the stored directory has in a range.
type lookoutTally struct {
	bytes, count int64
	blocks       [MaxDepth]int64 // by level, of the whole blocks in it
	isHidden     [MaxDepth]bool  // blocks lacks those below a node that is not known
}

func (t *lookoutTally) add(o lookoutTally) {
	t.bytes += o.bytes
	t.count += o.count
	for level := range t.blocks {
		t.blocks[level] += o.blocks[level]
		t.isHidden[level] = t.isHidden[level] || o.isHidden[level]
	}
}

// whole is the tally of b and all that is below it. Only blocks that are known are
// looked at.
func (b *lookoutBlock) whole() lookoutTally {
	t := lookoutTally{bytes: int64(b.sum.Bytes), count: int64(b.sum.Count)}
	if b.level < MaxDepth {
		t.blocks[b.level] = 1
	}
	if b.level == 0 {
		return t
	}
	if b.isRead {
		for _, kid := range b.kids {
			below := kid.whole()
			for level := range b.level {
				t.blocks[level] += below.blocks[level]
				t.isHidden[level] = t.isHidden[level] || below.isHidden[level]
			}
		}
		return t
	}
	// The root does not give the number of children.
	t.blocks[b.level-1] = int64(b.sum.Nodes)
	t.isHidden[b.level-1] = b.isTop
	for level := range b.level - 1 {
		t.isHidden[level] = true
	}
	return t
}

// lookoutSum is the entries of a range.
type lookoutSum struct {
	bytes, count int64
}

// lookoutRange is one range around a place. "Before" is with the changes of the
// sets, and "now" with the step too.
type lookoutRange struct {
	isKnown     bool // false if it is a part of a block that is not there
	before, now lookoutSum

	// splits is the number of ranges in it that are split at a level before, and
	// splitsNow the same now. It is good only if isCounted is set, and splitsNow can be
	// too high while something is missing.
	splits, splitsNow [MaxDepth]int64
	isCounted         [MaxDepth]bool

	// fitsBefore and fitsNow say that it fits at a level for certain, and overBefore
	// that it did not fit there for certain.
	fitsBefore, overBefore, fitsNow [MaxDepth + 1]bool

	wasSplit, isSplit [MaxDepth]bool // the range itself
	moved             int64          // splits made less undone, at the level that is worked on, in the ranges around the place up to this one
}

// lookoutPlace is the hash of one change of the step.
type lookoutPlace struct {
	hash uint64
	// own is the number of ranges, from the shortest, that hold no earlier change of
	// the step. The others belong to an earlier place.
	own int
	// low is the bits of the first range that is known.
	low int
	way [MaxDepth + 1]*lookoutBlock // by level, the old blocks whose ranges hold hash

	sums       [lookoutRanges]Sums // what the sets add
	first, end [lookoutRanges]int  // the places in each range
	ranges     [lookoutRanges]lookoutRange
}

// around is the range of 2^b hashes that holds the place.
func (p *lookoutPlace) around(b int) Range {
	return Range{Start: p.hash &^ (1<<b - 1), Bits: uint8(b)}
}

// lookout is one call of Missing.
type lookout struct {
	dirs   *Dirs
	held   tree.Held
	top    *lookoutBlock
	places []lookoutPlace

	// What the first i changes of the step add, and how many of them make the
	// directory larger.
	bytes, count, grown []int64

	lacked []*lookoutBlock
	err    error // the one that comes first by errAt
	errAt  *lookoutBlock

	// hasLearned says that a node was read that tells more of the numbers of blocks.
	hasLearned bool

	// isContradicted says that a range fitted before at a level at which it holds
	// split ranges.
	isContradicted bool
}

// Missing names the old blocks that a Splice of all changes needs at the places of the step and
// that held does not have. It may name too many, and never too few. If it names none, it returns
// one Splits for each change of the step.
//
// The caller fetches them and calls again, until none is named: what is below a
// block that is not held is not looked at. held is asked for each block that is
// needed, also for one that is there. The result goes from the top level down, then
// by range, and has no Ref twice. Missing keeps nothing after it returns, and
// fetches nothing.
//
// It judges the state after all changes of the step. A change whose Old equals its
// New does nothing, and only names a place. Old is not compared with the directory,
// so there is no ErrConflict.
//
// The errors are a *MalformedError for the old root, then ErrInvalid for arguments
// that break their contract or lead to a sum below 0, then a *MalformedError for the
// highest held block that breaks a rule, also if others are missing. ErrFull and
// ErrTooDeep come only when nothing is missing, and so does ErrInvalid for sums of
// the sets that say that a range fits and is split.
func (d *Dirs) Missing(old Root, sets func(Range) Sums, step []Change, held tree.Held) ([]block.Ref, []Splits, error) {
	if err := checkRoot(old, d.limits); err != nil {
		return nil, nil, err
	}
	if held == nil || !d.lookoutIsValid(step) {
		return nil, nil, ErrInvalid
	}
	m := &lookout{dirs: d, held: held}
	if err := m.open(old); err != nil {
		return nil, nil, err
	}
	m.findPlaces(step, sets)
	for {
		m.hasLearned = false
		if !m.weigh() {
			return nil, nil, ErrInvalid
		}
		m.needRanges()
		m.needFalse()
		// A node of level 2 or more tells how many blocks are below it. With that, a
		// longer range can turn out to fit at a lower level. Each turn but the last reads
		// such a node, so this ends.
		if !m.hasLearned {
			break
		}
	}
	if m.err != nil {
		return nil, nil, m.err
	}
	if len(m.lacked) > 0 {
		return m.missing(), nil, nil
	}
	if m.isContradicted {
		// All nodes in that range are there and break no rule, so the stored numbers of
		// blocks go with their bytes. Only false sums of the sets are left as a cause.
		return nil, nil, ErrInvalid
	}

	all := &m.places[0].ranges[hashBits]
	if all.now.count > int64(MaxEntries) {
		return nil, nil, ErrFull
	}
	if !all.fitsNow[MaxDepth] {
		return nil, nil, ErrTooDeep
	}
	return nil, m.splits(), nil
}

// lookoutIsValid reports whether the changes keep the contract of Missing. That of
// Splice also refuses a change that does nothing.
func (d *Dirs) lookoutIsValid(step []Change) bool {
	for i, c := range step {
		if i > 0 && c.Cookie <= step[i-1].Cookie {
			return false
		}
		// A change without entries is not judged by them, and must still be at a place.
		if c.Cookie > LastCookie || !d.spliceCanHold(c.Cookie, c.Old) || !d.spliceCanHold(c.Cookie, c.New) {
			return false
		}
	}
	return len(step) > 0
}

// open makes the top block from the old root. An empty or inline directory has no
// block. Its entries then stand for a leaf that is held.
func (m *lookout) open(old Root) error {
	m.top = &lookoutBlock{
		level: int(old.Depth),
		rng:   Whole(),
		name:  old.Name,
		sum:   Sum{Bytes: old.Size, Count: old.Count},
		isTop: true,
	}
	if old.Name != (seal.Name{}) {
		return nil
	}
	entries, err := old.inline()
	if err != nil {
		return err
	}
	m.top.isAsked, m.top.isRead = true, true
	for _, e := range entries {
		m.top.entries = append(m.top.entries, lookoutEntry{hash: hashOf(e.Cookie), size: int64(e.Size())})
	}
	return nil
}

// need asks for the block b, and judges it if it is held. Each block is asked for
// once in a call.
func (m *lookout) need(b *lookoutBlock) {
	if b.isAsked {
		return
	}
	b.isAsked = true
	plaintext, judged := m.held(b.ref())
	if plaintext == nil {
		m.lacked = append(m.lacked, b)
		return
	}
	want := Expect{Level: b.level, Range: b.rng, Top: b.isTop, Sum: b.sum}
	var err error
	if b.level == 0 {
		b.entries, err = m.dirs.lookoutLeaf(plaintext, want, judged)
	} else {
		var children []Child
		children, err = decodeNode(plaintext, want, m.dirs.limits)
		b.kids = make([]*lookoutBlock, len(children))
		for i, c := range children {
			b.kids[i] = &lookoutBlock{level: b.level - 1, rng: c.Range, name: c.Name, sum: c.Sum}
		}
	}
	if err != nil {
		if m.err == nil || b.compare(m.errAt) < 0 {
			m.err, m.errAt = withRef(err, b.ref()), b
		}
		return
	}
	b.isRead = true
	if b.level > 1 {
		m.hasLearned = true
	}
}

// lookoutLeaf judges a leaf by what its parent says of it, and returns what counts
// of its entries. If it was not judged before, its form, its entries and their
// hashes are judged too. That takes milliseconds for a full leaf.
func (d *Dirs) lookoutLeaf(p []byte, want Expect, judged bool) ([]lookoutEntry, error) {
	if !judged {
		entries, err := decodeLeaf(p, want, d.limits)
		if err != nil {
			return nil, err
		}
		if err := d.judgeHashes(block.Ref{}, entries); err != nil {
			return nil, err
		}
	}
	count, err := readHeader(p, leafMagic, 0, minEntry, d.limits.leaf, func(count int) bool {
		return count*minEntry <= len(p)-headerSize
	})
	if err != nil {
		return nil, err
	}
	raw := p[headerSize:]
	entries := make([]lookoutEntry, 0, count)
	at := 0
	for range count {
		left := len(raw) - at
		if left < minEntry {
			return nil, malformed(RuleEntry)
		}
		size := entryHeader + int(raw[at+lengthAt])
		if size < minEntry || size > left {
			return nil, malformed(RuleEntry)
		}
		cookie := binary.BigEndian.Uint64(raw[at:])
		if !want.Range.Contains(cookie) {
			return nil, malformed(RuleRange)
		}
		entries = append(entries, lookoutEntry{hash: hashOf(cookie), size: int64(size)})
		at += size
	}
	if at != len(raw) {
		return nil, malformed(RuleEnd)
	}
	if uint64(len(raw)) != want.Sum.Bytes || uint64(count) != uint64(want.Sum.Count) {
		return nil, malformed(RuleChild)
	}
	return entries, nil
}

// findPlaces makes the places, needs the blocks on the way to each, and gets what
// the sets add to each range that is known then.
func (m *lookout) findPlaces(step []Change, sets func(Range) Sums) {
	n := len(step)
	m.places = make([]lookoutPlace, n)
	m.bytes, m.count, m.grown = make([]int64, n+1), make([]int64, n+1), make([]int64, n+1)
	for i, c := range step {
		m.places[i].hash = hashOf(c.Cookie)
		m.bytes[i+1] = m.bytes[i] + int64(c.New.Size()-c.Old.Size())
		m.count[i+1] = m.count[i]
		if c.New != (Entry{}) {
			m.count[i+1]++
		}
		if c.Old != (Entry{}) {
			m.count[i+1]--
		}
		m.grown[i+1] = m.grown[i]
		if c.Grows() {
			m.grown[i+1]++
		}
	}

	for i := range m.places {
		p := &m.places[i]
		m.goDown(p)
		p.own = lookoutRanges
		if i > 0 {
			p.own = bits.Len64(p.hash ^ m.places[i-1].hash)
		}
		for b := range p.ranges {
			x := p.around(b)
			p.first[b] = sort.Search(n, func(j int) bool { return m.places[j].hash >= x.Start })
			p.end[b] = sort.Search(n, func(j int) bool { return m.places[j].hash > x.last() })
			switch {
			case sets == nil || b < p.low:
			case b >= p.own:
				p.sums[b] = m.places[i-1].sums[b]
			default:
				p.sums[b] = sets(x)
			}
		}
	}
}

// goDown needs the blocks on the way to p. A place can be in a gap between the
// children of a node, where the directory holds nothing.
func (m *lookout) goDown(p *lookoutPlace) {
	for b := m.top; ; {
		b.isOnWay = true
		m.need(b)
		p.way[b.level] = b
		if !b.isRead {
			p.low = int(b.rng.Bits)
			return
		}
		i := b.kidFrom(p.hash)
		if i == len(b.kids) || p.hash < b.kids[i].rng.Start {
			return
		}
		b = b.kids[i]
	}
}

// stored returns the tallies of the ranges around p, from p.low on. The blocks of a
// level are right only for a range that is not inside one of them.
func (m *lookout) stored(p *lookoutPlace) [lookoutRanges]lookoutTally {
	// First each thing is put at the shortest range that holds it. For anything beside
	// the place that is the length of the difference of the hashes.
	var at [lookoutRanges]lookoutTally
	for level := m.top.level; level >= 0; level-- {
		b := p.way[level]
		if b == nil {
			break
		}
		if !b.isRead {
			at[b.rng.Bits].add(b.whole())
			break
		}
		if level < MaxDepth {
			at[b.rng.Bits].blocks[level]++
		}
		for _, e := range b.entries {
			t := &at[bits.Len64(e.hash^p.hash)]
			t.bytes += e.size
			t.count++
		}
		for _, kid := range b.kids {
			if kid != p.way[level-1] {
				at[bits.Len64(kid.rng.Start^p.hash)].add(kid.whole())
			}
		}
	}
	for b := 1; b < lookoutRanges; b++ {
		at[b].add(at[b-1])
	}
	return at
}

// weigh works out for each range around a place at which levels it fits, before and
// now. It is false if a sum is below 0.
func (m *lookout) weigh() bool {
	for i := range m.places {
		if !m.weighBefore(&m.places[i]) {
			return false
		}
	}
	for level := 0; ; level++ {
		for i := range m.places {
			p := &m.places[i]
			for b := p.low; b < lookoutRanges; b++ {
				r := &p.ranges[b]
				if level == 0 {
					r.fitsNow[0] = r.now.bytes <= int64(m.dirs.limits.leaf)
				} else {
					r.fitsNow[level] = r.fitsNow[level-1] || m.isFew(r.isCounted[level-1], r.splitsNow[level-1])
				}
			}
		}
		if level == MaxDepth {
			return true
		}
		// What a level holds decides what fits at the next one.
		if !m.countSplits(level) {
			return false
		}
	}
}

// isFew reports whether a range with the given number of split ranges touches few
// enough blocks for one node above them. It touches one more than it has splits.
func (m *lookout) isFew(isCounted bool, splits int64) bool {
	return isCounted && splits < int64(m.dirs.limits.node)
}

// weighBefore fills in the ranges around p, but for what countSplits adds. It is
// false if a sum is below 0.
func (m *lookout) weighBefore(p *lookoutPlace) bool {
	at := m.stored(p)
	p.ranges = [lookoutRanges]lookoutRange{}
	var inner lookoutRange // the range before, which has no more of anything
	for b := p.low; b < lookoutRanges; b++ {
		r, t, sums := &p.ranges[b], &at[b], &p.sums[b]
		first, end := p.first[b], p.end[b]
		r.isKnown = true
		r.before = lookoutSum{bytes: t.bytes + sums.Bytes, count: t.count + sums.Count}
		r.now = lookoutSum{
			bytes: r.before.bytes + m.bytes[end] - m.bytes[first],
			count: r.before.count + m.count[end] - m.count[first],
		}
		if r.before.bytes < inner.before.bytes || r.before.count < inner.before.count ||
			r.now.bytes < inner.now.bytes || r.now.count < inner.now.count {
			return false
		}
		inner = *r

		stored, isCounted := m.storedSplits(p, b, t)
		r.isCounted = isCounted
		for level := range r.splits {
			r.splits[level] = stored[level] + sums.Splits[level]
			if isCounted[level] && r.splits[level] < 0 {
				return false
			}
		}
		m.fitBefore(r)
	}
	return true
}

// storedSplits is the number of split ranges at each level in the range of 2^b
// hashes around p in the stored directory, and whether it is known. t is its tally.
func (m *lookout) storedSplits(p *lookoutPlace, b int, t *lookoutTally) (splits [MaxDepth]int64, isCounted [MaxDepth]bool) {
	for level := range splits {
		isCounted[level] = true
		way := p.way[level]
		if level > m.top.level || way != nil && b <= int(way.rng.Bits) {
			continue // it is in one block of that level
		}
		splits[level] = max(t.blocks[level]-1, 0)
		isCounted[level] = !t.isHidden[level]
	}
	// An inline directory has no blocks to count. With the limits of the format it
	// fits in a leaf, but not always with those of a test.
	if m.top.name == (seal.Name{}) && t.bytes > int64(m.dirs.limits.leaf) {
		x := p.around(b)
		entries := m.top.entries
		first := sort.Search(len(entries), func(i int) bool { return entries[i].hash >= x.Start })
		end := sort.Search(len(entries), func(i int) bool { return entries[i].hash > x.last() })
		splits = lookoutSplits(x, entries[first:end], m.dirs.limits)
	}
	return splits, isCounted
}

// lookoutSplits is the number of split ranges at each level in x, which holds the
// entries. Each step halves x, so the stack is bounded.
func lookoutSplits(x Range, entries []lookoutEntry, l limits) [MaxDepth]int64 {
	var splits [MaxDepth]int64
	size := int64(0)
	for _, e := range entries {
		size += e.size
	}
	if size <= int64(l.leaf) || x.Bits == 0 {
		return splits
	}
	low, high := x.halves()
	cut := sort.Search(len(entries), func(i int) bool { return entries[i].hash >= high.Start })
	a, b := lookoutSplits(low, entries[:cut], l), lookoutSplits(high, entries[cut:], l)
	for level := range splits {
		splits[level] = a[level] + b[level]
	}
	if cut == 0 || cut == len(entries) {
		return splits
	}
	for level := range splits {
		splits[level]++
		if splits[level] < int64(l.node) {
			break // x fits at the next level
		}
	}
	return splits
}

// fitBefore judges at which levels r fitted before the step, and at which it did
// not. Neither is said where a node that is not there decides.
func (m *lookout) fitBefore(r *lookoutRange) {
	fits := r.before.bytes <= int64(m.dirs.limits.leaf)
	r.fitsBefore[0], r.overBefore[0] = fits, !fits
	for level := 1; level <= MaxDepth; level++ {
		isCounted := r.isCounted[level-1]
		fits = fits || m.isFew(isCounted, r.splits[level-1])
		r.fitsBefore[level], r.overBefore[level] = fits, !fits && isCounted
	}
	// What does not fit at a level fits at none below it.
	for level := MaxDepth - 1; level >= 0; level-- {
		r.overBefore[level] = r.overBefore[level] || r.overBefore[level+1]
	}
}

// countSplits works out which ranges around the places are split at the level, and
// how many such ranges each of them holds now. It is false if a number is below 0.
//
// While something is missing, a number can be too high. A range that holds no change
// that grows can only lose splits, so that bounds what is not known.
func (m *lookout) countSplits(level int) bool {
	// Each range counts at its first place alone. total has the sums of the ranges of
	// the first i places.
	total := make([]int64, len(m.places)+1)
	for i := range m.places {
		p := &m.places[i]
		moved := int64(0)
		for b := 1; b < p.own; b++ {
			r := &p.ranges[b]
			r.wasSplit[level], r.isSplit[level] = p.split(level, b)
			change := int64(0)
			if r.isSplit[level] {
				change++
			}
			if r.wasSplit[level] {
				change--
			}
			if m.grown[p.end[b]] == m.grown[p.first[b]] {
				change = min(change, 0)
			}
			moved += change
			r.moved = moved
		}
		total[i+1] = total[i] + moved
	}
	for i := range m.places {
		p := &m.places[i]
		for b := p.low; b < lookoutRanges; b++ {
			r := &p.ranges[b]
			first, end := p.first[b], p.end[b]
			r.splitsNow[level] = r.splits[level] + m.places[first].ranges[b].moved + total[end] - total[first+1]
			if r.isCounted[level] && r.splitsNow[level] < 0 {
				return false
			}
		}
	}
	return true
}

// split reports whether the range of 2^b hashes around p was split at the level for
// certain, and whether it can be split now. b is above 0.
func (p *lookoutPlace) split(level, b int) (was, is bool) {
	r, half := &p.ranges[b], &p.ranges[b-1]
	is = !r.fitsNow[level]
	if !half.isKnown {
		return false, is
	}
	was = r.overBefore[level] && half.before.count > 0 && half.before.count < r.before.count
	is = is && half.now.count > 0 && half.now.count < r.now.count
	return was, is
}

// needRanges needs the blocks beside those on the ways: at each level those that
// meet the longest range around a place that fits there now (ADR 0068 §13).
func (m *lookout) needRanges() {
	// All entries go back into the record, whatever the limit of a leaf.
	isInline := m.places[0].ranges[hashBits].now.bytes <= InlineSize
	for level := m.top.level - 1; level >= 0; level-- {
		last := Range{Bits: lookoutRanges} // no range
		for i := range m.places {
			p := &m.places[i]
			b := hashBits
			for !isInline && b >= p.low && !p.ranges[b].fitsNow[level] {
				b--
			}
			if b < p.low {
				continue // what is on the way is needed all the same
			}
			if x := p.around(b); x != last {
				m.needIn(m.top, level, x)
				last = x
			}
		}
	}

	// If a range fitted at a level before the step and does not now, a node of that
	// level can hide whether it was split at a lower one. The steps that made it fit
	// have needed that node, so it is there. Without it the Splits could be wrong.
	for i := range m.places {
		p := &m.places[i]
		if p.low > 0 {
			continue
		}
		for level := range MaxDepth {
			b := hashBits
			for b >= 0 && (p.ranges[b].fitsBefore[level] || p.ranges[b].overBefore[level]) {
				b--
			}
			if b < 0 {
				continue
			}
			for above := m.top.level - 1; above > level; above-- {
				m.needIn(m.top, above, p.around(b))
			}
		}
	}
}

// needFalse needs the nodes in each range that contradicts itself, since one of them
// is false, or has a false one below it. The parents count a range as split if both
// of its halves have blocks. If its bytes say that it fitted, a step that makes it
// too long would count it a second time, and a later step would find too many blocks
// in a longer range and leave out a join.
//
// The leaves are not needed: they say nothing of the numbers of blocks. A directory
// that is empty, inline or one leaf has no nodes to need, and then only the sums of
// the sets can be wrong. In a sound directory with true sums of the sets there is no
// such range.
func (m *lookout) needFalse() {
	last := Range{Bits: lookoutRanges} // no range
	for i := range m.places {
		p := &m.places[i]
		// The longest one holds all others around the place.
		b := hashBits
		for b >= p.low && !p.ranges[b].isContradictory() {
			b--
		}
		if b < p.low {
			continue
		}
		m.isContradicted = true
		x := p.around(b)
		if x == last {
			continue
		}
		last = x
		for level := m.top.level - 1; level > 0; level-- {
			m.needIn(m.top, level, x)
		}
	}
}

// isContradictory reports whether r fitted at a level before the step, and yet held
// ranges that were split there. What fits at a level holds no such range.
func (r *lookoutRange) isContradictory() bool {
	for level := range r.splits {
		if r.fitsBefore[level] && r.isCounted[level] && r.splits[level] > 0 {
			return true
		}
	}
	return false
}

// needIn needs each block of the level below b whose range meets x. The blocks
// between the two levels were needed before: the callers begin at the highest level,
// and a range that fits at a level fits at every higher one.
func (m *lookout) needIn(b *lookoutBlock, level int, x Range) {
	for i := b.kidFrom(x.Start); i < len(b.kids) && b.kids[i].rng.Start <= x.last(); i++ {
		if kid := b.kids[i]; kid.level > level {
			m.needIn(kid, level, x)
		} else {
			m.need(kid)
		}
	}
}

// missing is the result if a block is not held. Of the nodes that are false for
// certain it names only the one with the lowest range, beside the blocks on the
// ways. One of level 1 gives an error once it is held. One of level 2 can break no
// rule, and then the next call can name another. For one place that can be at most
// 56 nodes, which together have no more children than one node (ADR 0068 §13).
func (m *lookout) missing() []block.Ref {
	var bad *lookoutBlock
	for _, b := range m.lacked {
		if b.isFalse(m.dirs.limits) && (bad == nil || b.rng.Start < bad.rng.Start) {
			bad = b
		}
	}
	if bad != nil {
		m.lacked = slices.DeleteFunc(m.lacked, func(b *lookoutBlock) bool { return b != bad && !b.isOnWay })
	}
	slices.SortFunc(m.lacked, (*lookoutBlock).compare)

	// A false tree can name one block at two places.
	var refs []block.Ref
	named := make(map[block.Ref]struct{}, len(m.lacked))
	for _, b := range m.lacked {
		ref := b.ref()
		if _, ok := named[ref]; !ok {
			named[ref] = struct{}{}
			refs = append(refs, ref)
		}
	}
	return refs
}

// splits is the result if nothing is missing. All is then known.
func (m *lookout) splits() []Splits {
	list := make([]Splits, len(m.places))
	for i := range m.places {
		p := &m.places[i]
		for b := 1; b < p.own; b++ {
			r := &p.ranges[b]
			for level := range MaxDepth {
				switch {
				case r.isSplit[level] && !r.wasSplit[level]:
					list[i].Made[level] |= 1 << b
				case r.wasSplit[level] && !r.isSplit[level]:
					list[i].Undone[level] |= 1 << b
				}
			}
		}
	}
	return list
}
