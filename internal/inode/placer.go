package inode

// Which number a new object gets. A number near that of its directory lets a
// listing read few blocks, and a number in a block that has others keeps the file
// dense.
//
// All of it is held in memory, and most of it is only a hint. The one thing that
// must never be wrong is a free mask: a 1 there is a number that Take can give.
//
// Take runs once for each new object, under a lock of the backend. So no call but
// NoGrowth searches all blocks, and none searches all directories. With n known
// blocks:
//
//   - Take, Learn, Undo, Give and Forget cost O(log n). Take and Give also look at
//     the at most 8 blocks that one directory remembers.
//   - Knows costs O(1).
//   - NoGrowth looks at every known block.
//
// A client chooses the order of the calls. So the limits bound the memory, however
// many calls came before.
//
// Spec: docs/adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md §7, §12

import (
	"container/heap"
	"container/list"
	"math"
	"math/bits"
	"slices"
)

// limits holds the numbers of ADR 0065 §7. They are values so that a test can
// reach them with a few blocks.
type limits struct {
	first  int // numbers of a directory that come from the shared block
	common int // free records of a block that gets a role in step 5
	freed  int // free records of a block that gets a role in step 3
	blocks int // known blocks
	dirs   int // directories that are followed
	perDir int // blocks that a directory remembers for step 3
}

// Placer chooses numbers (ADR 0065 §7). It is not safe for concurrent use.
//
// A role says to which block a directory or the placer points. It is no named
// state, since no change of it is illegal (§11).
type Placer struct {
	limits limits

	end  Number // the first number after the file
	stop Number // no block may pass it
	full error  // what Take returns if no block has room

	known  map[uint64]*knownBlock
	shared *knownBlock // the shared block of step 4, or nil

	all    blockHeap // every known block, the most free records first
	spare  blockHeap // those without a role, the most free records first
	oldest blockHeap // those without a role, the one used longest ago first
	uses   uint64    // the uses of blocks so far, which order them in oldest

	dirs    map[Number]*followedDir
	dirUses *list.List // of *followedDir, the one used last in front
}

// knownBlock is a block whose free records the placer knows. Only setFree changes
// free and count, and only setCurrent and setShared change a role.
type knownBlock struct {
	index  uint64
	free   Mask
	count  int          // the ones in free
	added  uint64       // the value of uses when it was added; no other block has it
	used   uint64       // the value of uses at its last use
	holder *followedDir // the directory whose current block it is, or nil

	at [heapCount]int // its place in each heap, from 1; 0 if it is not there
}

// freedBlock names a block that a directory remembers for step 3. It is no pointer,
// so that to forget a block needs no look at the directories. It is stale if the
// block was forgotten. Then added is wrong even if the block was learned again.
type freedBlock struct {
	index uint64
	added uint64
}

// followedDir is what the placer knows of a directory.
type followedDir struct {
	number  Number
	count   int           // its Takes outside its own block, less the Undos of such numbers
	current *knownBlock   // or nil
	freed   []freedBlock  // for step 3, the newest last; some can be stale
	use     *list.Element // in dirUses
}

// NewPlacer takes the size of the inode file divided by 256. The placer knows no
// block at the start. It returns ErrInvalid if end is not a multiple of 256 from
// 256 to MaxNumber+1.
func NewPlacer(end Number) (*Placer, error) {
	return newPlacer(end, limits{first: 32, common: 32, freed: 8, blocks: 8192, dirs: 4096, perDir: 8})
}

// newPlacer is NewPlacer with the limits as an argument. It returns ErrInvalid
// also if one of them is below 1, or if there are fewer than two blocks more than
// directories. Each directory has at most one current block, and there is one
// shared block. So with two more, a full placer always has a block to forget.
func newPlacer(end Number, l limits) (*Placer, error) {
	if !isEnd(end) || end > MaxNumber+1 {
		return nil, ErrInvalid
	}
	if min(l.first, l.common, l.freed, l.blocks, l.dirs, l.perDir) < 1 || l.blocks-2 < l.dirs {
		return nil, ErrInvalid
	}
	return &Placer{
		limits:  l,
		end:     end,
		stop:    MaxNumber + 1,
		full:    ErrFull,
		known:   make(map[uint64]*knownBlock),
		all:     blockHeap{which: heapAll, before: hasMoreFree},
		spare:   blockHeap{which: heapSpare, before: hasMoreFree},
		oldest:  blockHeap{which: heapOldest, before: wasUsedBefore},
		dirs:    make(map[Number]*followedDir),
		dirUses: list.New(),
	}, nil
}

// isEnd reports whether a file of whole blocks, and at least one, can end at end.
func isEnd(end Number) bool {
	return end >= PerBlock && end%PerBlock == 0
}

// isObject reports whether n can be the number of an object.
func isObject(n Number) bool {
	return n > 0 && n <= MaxNumber
}

// Knows reports whether the placer knows the block.
func (p *Placer) Knows(block uint64) bool {
	return p.known[block] != nil
}

// Learn teaches a block. free has a 1 only for a record that is free in all three
// views of ADR 0065 §6 and that no running call holds from Take. The placer cannot
// check that. The bits of the numbers 0 and 1 are ignored. Learn has no effect for
// a known block, and for one at or past the placer's end.
func (p *Placer) Learn(block uint64, free Mask) {
	if p.Knows(block) || block >= blockOf(p.end) {
		return
	}
	if block == 0 {
		free[0] &^= 1<<0 | 1<<Root
	}
	p.addBlock(block, free)
}

// Take chooses a number for a new object in dir. It does not offer the number
// again before an Undo or a Give, unless its block is forgotten and learned again.
// If no block has room, the error is ErrFull, or ErrNoGrowth after NoGrowth. It
// returns ErrInvalid for a dir that is no object. After an error nothing has
// changed.
func (p *Placer) Take(dir Number) (Number, error) {
	if !isObject(dir) {
		return 0, ErrInvalid
	}
	d := p.dirs[dir]
	home := blockOf(dir)
	// Step 1. Every creation changes the record of dir, so its block is read and
	// written anyway. A directory that needs no other block is not followed.
	if b := p.known[home]; b != nil && b.count > 0 {
		if d != nil {
			p.dirUses.MoveToFront(d.use)
		}
		return p.takeFrom(b), nil
	}

	c, err := p.choose(d)
	if err != nil {
		return 0, err
	}
	// The choice is made, so to make room here can only forget others. The roles
	// change last: until then the old blocks of dir and the placer keep theirs, and
	// are not forgotten.
	index := blockOf(p.end)
	if c.block != nil {
		index = c.block.index
	}
	isOutside := index != home // false only for a dir that is past the end
	if d == nil && isOutside {
		d = p.follow(dir)
	}
	b := c.block
	if b == nil {
		b = p.addBlock(index, Mask{math.MaxUint64, math.MaxUint64, math.MaxUint64, math.MaxUint64})
		p.end += PerBlock
	}
	switch c.role {
	case asShared:
		p.setShared(b)
	case asCurrent: // choose gives this only to a directory that is followed
		p.setCurrent(d, b)
	}
	if d != nil {
		p.dirUses.MoveToFront(d.use)
		if isOutside {
			d.count++
		}
	}
	return p.takeFrom(b), nil
}

// role is what the block of a choice becomes.
type role uint8

const (
	asItIs    role = iota // it gets no new role
	asCurrent             // the current block of the directory
	asShared              // the shared block
)

// choice is the block that a Take uses.
type choice struct {
	block *knownBlock // nil for a new block at the end of the file
	role  role
}

// choose takes steps 2 to 6 of ADR 0065 §7 for a directory, and changes nothing. d
// is nil for one that is not followed. A chosen block has a free record.
func (p *Placer) choose(d *followedDir) (choice, error) {
	if d != nil {
		if d.current != nil && d.current.count > 0 {
			return choice{block: d.current}, nil
		}
		// Here a current block of d itself is full, so only others have a holder.
		for _, f := range slices.Backward(d.freed) {
			if b := p.lookUp(f); b != nil && b.count >= p.limits.freed && b.holder == nil {
				return choice{block: b, role: asCurrent}, nil
			}
		}
	}

	// The first numbers come from a block for all, so that many small directories
	// do not take a block each.
	next := asCurrent
	if d == nil || d.count < p.limits.first {
		if p.shared != nil && p.shared.count > 0 {
			return choice{block: p.shared}, nil
		}
		next = asShared
	}
	if b := p.spare.first(); b != nil && b.count >= p.limits.common {
		return choice{block: b, role: next}, nil
	}
	if p.end < p.stop {
		return choice{role: next}, nil
	}

	// The file cannot grow, so every free record counts, whoever uses its block.
	if b := p.all.first(); b != nil && b.count > 0 {
		return choice{block: b}, nil
	}
	return choice{}, p.full
}

// Undo takes a Take back, before any point has sealed the object. If n is outside
// the block of dir, it also lowers the count of dir by one. It must not be called
// for a number that Allocate refused because its record is used. If the block of n
// is not known, it offers no number and only lowers the count. It never begins to
// follow dir. It does nothing if n or dir is out of range.
func (p *Placer) Undo(n, dir Number) {
	if !isObject(n) || n == Root || !isObject(dir) {
		return
	}
	if b := p.known[blockOf(n)]; b != nil {
		p.setFree(b, n, true)
		p.useBlock(b)
	}
	if d := p.dirs[dir]; d != nil && d.count > 0 && blockOf(n) != blockOf(dir) {
		d.count--
	}
}

// Give says that n, removed from dir, can be given out again, and that its block
// is one of step 3 for dir. It begins to follow dir if the placer does not yet. It
// also ends what the placer knows of n as a directory. If the block of n is not
// known, it does only that last thing. It does nothing if n or dir is out of range.
//
// The caller makes sure that the record of n is free in all three views of ADR
// 0065 §6, and that no running call holds n. The placer cannot check that.
func (p *Placer) Give(n, dir Number) {
	if !isObject(n) || n == Root || !isObject(dir) {
		return
	}
	if gone := p.dirs[n]; gone != nil {
		p.forgetDir(gone)
	}
	b := p.known[blockOf(n)]
	if b == nil {
		return
	}
	p.setFree(b, n, true)
	p.useBlock(b)
	d := p.dirs[dir]
	if d == nil {
		d = p.follow(dir)
	}
	p.dirUses.MoveToFront(d.use)
	p.remember(d, b)
}

// Forget says that a block can no longer be read. The placer offers nothing in it
// until it is learned again. The block loses its roles, and a new Learn does not
// give them back. The placer's end does not change. Forget has no effect for a
// block that is not known.
func (p *Placer) Forget(block uint64) {
	if b := p.known[block]; b != nil {
		p.forgetBlock(b)
	}
}

// NoGrowth says that no block can be added to the file, whose stored size divided
// by 256 is end. end becomes the placer's end. The placer forgets every block at or
// past it and begins none. This lasts as long as the placer. NoGrowth has no effect
// if end is not a multiple of 256 from 256 to the placer's end.
func (p *Placer) NoGrowth(end Number) {
	if !isEnd(end) || end > p.end {
		return
	}
	p.end, p.stop, p.full = end, end, ErrNoGrowth
	// The order of the map decides nothing: whatever is forgotten first, the same
	// blocks and roles are left.
	for index, b := range p.known {
		if index >= blockOf(end) {
			p.forgetBlock(b)
		}
	}
}

// addBlock makes room for a block that is not known, and adds it without a role.
func (p *Placer) addBlock(index uint64, free Mask) *knownBlock {
	if len(p.known) >= p.limits.blocks {
		// There is one without a role: newPlacer has seen to that.
		p.forgetBlock(p.oldest.first())
	}
	b := &knownBlock{index: index, free: free}
	for _, word := range free {
		b.count += bits.OnesCount64(word)
	}
	p.known[index] = b
	p.all.set(b, true)
	p.settle(b)
	p.useBlock(b)
	b.added = b.used
	return b
}

// forgetBlock lets go of a block: it leaves every role and every heap, and its
// entries in the lists of step 3 are stale from now on.
func (p *Placer) forgetBlock(b *knownBlock) {
	if b.holder != nil {
		p.setCurrent(b.holder, nil)
	}
	if p.shared == b {
		p.setShared(nil)
	}
	p.all.set(b, false)
	p.spare.set(b, false)
	p.oldest.set(b, false)
	delete(p.known, b.index)
}

// useBlock notes that b is used now.
func (p *Placer) useBlock(b *knownBlock) {
	p.uses++
	b.used = p.uses
	p.oldest.fix(b)
}

// setFree says whether the record of n, which is in b, can be given out.
func (p *Placer) setFree(b *knownBlock, n Number, isFree bool) {
	i := n % PerBlock
	word, bit := &b.free[i/64], uint64(1)<<(i%64)
	if (*word&bit != 0) == isFree {
		return
	}
	*word ^= bit
	if isFree {
		b.count++
	} else {
		b.count--
	}
	p.all.fix(b)
	p.spare.fix(b)
}

// takeFrom gives out the lowest free number of b, which has one.
func (p *Placer) takeFrom(b *knownBlock) Number {
	i := 0
	for b.free[i] == 0 {
		i++
	}
	record := i*64 + bits.TrailingZeros64(b.free[i])
	n := Number(b.index*PerBlock + uint64(record))
	p.setFree(b, n, false)
	p.useBlock(b)
	return n
}

// setCurrent makes b, which has no holder, the current block of d. If b is nil, d
// has none after it. A shared block that becomes a current one is shared no more.
func (p *Placer) setCurrent(d *followedDir, b *knownBlock) {
	old := d.current
	if old != nil {
		old.holder = nil
	}
	d.current = b
	if b != nil {
		b.holder = d
		if p.shared == b {
			p.shared = nil
		}
	}
	p.settle(old)
	p.settle(b)
}

// setShared makes b, which has no holder, the shared block. If b is nil, there is
// none after it.
func (p *Placer) setShared(b *knownBlock) {
	old := p.shared
	p.shared = b
	p.settle(old)
	p.settle(b)
}

// settle puts b where its roles say: only a block without one can be chosen in
// step 5, or be forgotten for memory. b can be nil.
func (p *Placer) settle(b *knownBlock) {
	if b == nil {
		return
	}
	isSpare := b.holder == nil && p.shared != b
	p.spare.set(b, isSpare)
	p.oldest.set(b, isSpare)
}

// follow makes room for a directory that is not followed, and adds it.
func (p *Placer) follow(n Number) *followedDir {
	if len(p.dirs) >= p.limits.dirs {
		p.forgetDir(p.dirUses.Back().Value.(*followedDir))
	}
	d := &followedDir{number: n}
	d.use = p.dirUses.PushFront(d)
	p.dirs[n] = d
	return d
}

// forgetDir lets go of a directory. Its current block stays known.
func (p *Placer) forgetDir(d *followedDir) {
	p.setCurrent(d, nil)
	p.dirUses.Remove(d.use)
	delete(p.dirs, d.number)
}

// remember makes b the newest block of step 3 for d. The stale entries go first, so
// that none of them takes the place of a block that can still be used.
func (p *Placer) remember(d *followedDir, b *knownBlock) {
	d.freed = slices.DeleteFunc(d.freed, func(f freedBlock) bool {
		known := p.lookUp(f)
		return known == nil || known == b
	})
	if len(d.freed) >= p.limits.perDir {
		d.freed = slices.Delete(d.freed, 0, 1)
	}
	d.freed = append(d.freed, freedBlock{index: b.index, added: b.added})
}

// lookUp returns the block that f names, or nil if f is stale.
func (p *Placer) lookUp(f freedBlock) *knownBlock {
	if b := p.known[f.index]; b != nil && b.added == f.added {
		return b
	}
	return nil
}

// The heaps of a Placer, as indexes of knownBlock.at.
const (
	heapAll = iota
	heapSpare
	heapOldest
	heapCount
)

// blockHeap holds blocks in an order, and gives the first one. Each block knows its
// place, so that one that changed is moved without a search.
type blockHeap struct {
	which  int // the index of this heap in knownBlock.at
	before func(a, b *knownBlock) bool
	blocks []*knownBlock
}

// hasMoreFree orders blocks by their free records. Of two equal ones the lower is
// first, so the file fills from its start.
func hasMoreFree(a, b *knownBlock) bool {
	if a.count != b.count {
		return a.count > b.count
	}
	return a.index < b.index
}

// wasUsedBefore orders blocks by their last use. No two have the same one.
func wasUsedBefore(a, b *knownBlock) bool {
	return a.used < b.used
}

// first returns the first block, or nil if there is none.
func (h *blockHeap) first() *knownBlock {
	if len(h.blocks) == 0 {
		return nil
	}
	return h.blocks[0]
}

// set adds b to the heap or takes it out, if that is not done yet.
func (h *blockHeap) set(b *knownBlock, isIn bool) {
	at := b.at[h.which]
	switch {
	case isIn && at == 0:
		heap.Push(h, b)
	case !isIn && at > 0:
		heap.Remove(h, at-1)
	}
}

// fix moves b to its place after a change, if it is in the heap.
func (h *blockHeap) fix(b *knownBlock) {
	if at := b.at[h.which]; at > 0 {
		heap.Fix(h, at-1)
	}
}

// The methods below are those of heap.Interface. Only package heap calls them.

func (h *blockHeap) Len() int {
	return len(h.blocks)
}

func (h *blockHeap) Less(i, j int) bool {
	return h.before(h.blocks[i], h.blocks[j])
}

func (h *blockHeap) Swap(i, j int) {
	h.blocks[i], h.blocks[j] = h.blocks[j], h.blocks[i]
	h.blocks[i].at[h.which] = i + 1
	h.blocks[j].at[h.which] = j + 1
}

func (h *blockHeap) Push(x any) {
	b := x.(*knownBlock)
	h.blocks = append(h.blocks, b)
	b.at[h.which] = len(h.blocks)
}

func (h *blockHeap) Pop() any {
	last := len(h.blocks) - 1
	b := h.blocks[last]
	h.blocks[last] = nil // so that the array does not hold a forgotten block
	h.blocks = h.blocks[:last]
	b.at[h.which] = 0
	return b
}
