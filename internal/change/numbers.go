// Spec: docs/adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md §6, §7, §12;
// docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §3, §8, §13
//
// Exemption E26 (docs/adr/exemptions.md) covers the lists of this file, its start,
// and that the file can grow no more: they are no internal/fsm table.

package change

import (
	"maps"
	"math/bits"
	"sync"

	"strata/internal/inode"
)

const (
	// mostListed is the most blocks that numbers lists: twice what an inode.Placer
	// knows (ADR 0065 §7). So at most one in 8,192 additions looks at the whole list.
	mostListed = 2 * 8192

	// lastEnd is the end of a file that has every number.
	lastEnd = inode.MaxNumber + 1
)

// numbers gives out inode numbers. It adds to an inode.Placer which numbers running
// calls hold, and which are avoided. Its methods can run at the same time. Its lock
// is below the gate.
type numbers struct {
	mu     sync.Mutex
	placer *inode.Placer
	most   int // the length of avoided when it is full

	held    map[inode.Number]struct{} // by running calls
	avoided map[inode.Number]struct{}

	// start is 0 until avoided is full. Then the placer is a new one that began there,
	// each number below start is avoided, and no block is learned any more.
	start inode.Number

	// cannotGrow says that noGrowth was called. A placer does not tell it, and the
	// next one must know it too.
	cannotGrow bool

	// blocks has every block that the placer knows, and some that it has forgotten. A
	// lost node can cover 1,677,312 blocks or more, so forget goes through this list.
	blocks map[uint64]struct{}
}

// newNumbers takes the stored size of the inode file divided by 256, and the length
// of the list of avoided numbers. The error is that of inode.NewPlacer.
func newNumbers(end inode.Number, most int) (*numbers, error) {
	placer, err := inode.NewPlacer(end)
	if err != nil {
		return nil, err
	}
	return &numbers{
		placer:  placer,
		most:    most,
		held:    make(map[inode.Number]struct{}),
		avoided: make(map[inode.Number]struct{}),
		blocks:  make(map[uint64]struct{}),
	}, nil
}

// learn teaches the placer a block. free is called under the lock, and only for an
// unknown block. It leaves out that running calls hold numbers.
func (u *numbers) learn(block uint64, free func() inode.Mask) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.start > 0 || u.placer.Knows(block) {
		return
	}
	mask := free()
	first := inode.Number(block * inode.PerBlock)
	for word := range mask {
		for left := mask[word]; left != 0; left &= left - 1 {
			n := first + inode.Number(word*64+bits.TrailingZeros64(left))
			if u.isHeld(n) || u.avoids(n) {
				mask[word] &^= left & -left
			}
		}
	}
	u.placer.Learn(block, mask)
	// The placer does not take a block past its end.
	if u.placer.Knows(block) {
		u.list(block)
	}
}

// take gives out a number for a new object in d. The caller holds it until use or
// undo.
func (u *numbers) take(d inode.Number) (inode.Number, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for {
		n, err := u.placer.Take(d)
		if err != nil {
			return 0, err
		}
		u.list(blockOf(n)) // the placer can have begun it
		// An undo can have given the placer an avoided number. The placer does not offer
		// it a second time, so this ends.
		if !u.avoids(n) {
			u.held[n] = struct{}{}
			return n, nil
		}
	}
}

// use says that the call no longer holds n, and that n is not to be offered again.
func (u *numbers) use(n inode.Number) {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.held, n)
}

// undo takes back a take of n for d. It does nothing for a number that no call
// holds, since that one can belong to an object.
func (u *numbers) undo(n, d inode.Number) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.isHeld(n) {
		return
	}
	delete(u.held, n)
	// A number below start came from an earlier placer, and this one has not counted it.
	if n >= u.start {
		u.placer.Undo(n, d)
	}
}

// give says that n, which was removed from d, can be given out again. It does
// nothing if n is held or avoided.
func (u *numbers) give(n, d inode.Number) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.start > 0 || u.isHeld(n) || u.avoids(n) {
		return
	}
	u.placer.Give(n, d)
}

// forget says that the blocks from first to before end can no longer be read.
func (u *numbers) forget(first, end uint64) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for block := range u.blocks {
		if first <= block && block < end {
			u.forgetBlock(block)
		}
	}
}

// noGrowth says that no block can be added to the file, whose stored size divided by
// 256 is end.
func (u *numbers) noGrowth(end inode.Number) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.cannotGrow = true
	u.placer.NoGrowth(end)
}

// isAvoided reports whether n is on the list of avoided numbers or, once that list
// is full, below the start.
func (u *numbers) isAvoided(n inode.Number) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.avoids(n)
}

// avoid makes sure that n is not given out. past is the first number after every
// block of the root and of the sets.
//
// If the list has no place for n, no number that was ever used is given out again: a
// new placer begins past all of them, and it learns no block.
func (u *numbers) avoid(n, past inode.Number) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.avoids(n) {
		return
	}
	if len(u.avoided) < u.most {
		u.avoided[n] = struct{}{}
		u.forgetBlock(blockOf(n)) // so that the next learn sees the list
		return
	}

	start := max(min(past, lastEnd), min(n, inode.MaxNumber)+1)
	for h := range u.held {
		start = max(start, h+1)
	}
	if rest := start % inode.PerBlock; rest != 0 {
		start += inode.PerBlock - rest
	}
	placer, err := inode.NewPlacer(start)
	if err != nil {
		return // start is a multiple of 256 from 256 to lastEnd, so this cannot be
	}
	if u.cannotGrow {
		placer.NoGrowth(start)
	}
	u.placer, u.start = placer, start
	clear(u.blocks)
}

// The methods below need the lock.

func (u *numbers) isHeld(n inode.Number) bool {
	_, ok := u.held[n]
	return ok
}

func (u *numbers) avoids(n inode.Number) bool {
	_, ok := u.avoided[n]
	return ok || n < u.start
}

// list notes a block that the placer knows.
func (u *numbers) list(block uint64) {
	if _, ok := u.blocks[block]; ok {
		return
	}
	if len(u.blocks) >= mostListed {
		maps.DeleteFunc(u.blocks, func(b uint64, _ struct{}) bool { return !u.placer.Knows(b) })
	}
	u.blocks[block] = struct{}{}
}

func (u *numbers) forgetBlock(block uint64) {
	u.placer.Forget(block)
	delete(u.blocks, block)
}
