package change

// The old blocks that a set holds, and how strata lets go of those that the set no
// longer needs.

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"

	"strata/internal/block"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
)

// letGoPlaces is the most places that one LetGo judges.
const letGoPlaces = 1024

// errLacked is the result of a read that came to a block that nobody holds. It never
// leaves the package.
var errLacked = errors.New("an old block is not held")

// heldOnly is a tree.Blocks that fetches nothing: it gives what its function has.
type heldOnly func(r block.Ref) ([]byte, error)

// Name is never called, since nothing here makes a block.
func (h heldOnly) Name(seal.Kind, []byte) (block.Ref, error) {
	return block.Ref{}, ErrInvalid
}

// Fetch returns the result of the function.
func (h heldOnly) Fetch(_ context.Context, r block.Ref) ([]byte, error) {
	return h(r)
}

// heldBlocks is the old blocks of one set. No plaintext in it is nil, since tree.Held
// takes that as a block that is not held.
//
// Whoever changes it holds the gate exclusively and mu. So a reader needs only one
// of the two, and Sealed.Held never waits for the gate.
type heldBlocks struct {
	mu     sync.RWMutex
	blocks map[block.Ref][]byte
}

func (h *heldBlocks) get(r block.Ref) ([]byte, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	plaintext, ok := h.blocks[r]
	return plaintext, ok
}

func (h *heldBlocks) add(r block.Ref, plaintext []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.blocks[r] = notNil(plaintext)
}

func (h *heldBlocks) addAll(from *heldBlocks) {
	h.mu.Lock()
	defer h.mu.Unlock()
	maps.Copy(h.blocks, from.blocks)
}

func (h *heldBlocks) remove(r block.Ref) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.blocks, r)
}

// refs is a new set of the names of all blocks.
func (h *heldBlocks) refs() map[block.Ref]struct{} {
	refs := make(map[block.Ref]struct{}, len(h.blocks))
	for r := range h.blocks {
		refs[r] = struct{}{}
	}
	return refs
}

// charge is what all blocks are charged together.
func (h *heldBlocks) charge() int64 {
	var sum int64
	for _, plaintext := range h.blocks {
		sum += heldCharge(plaintext)
	}
	return sum
}

// heldCharge is what one held block is charged.
func heldCharge(plaintext []byte) int64 {
	return int64(len(plaintext)) + kib
}

// notNil returns an empty slice for nil. The block layer can give nil for an empty
// block, and that would else be asked for at each look.
func notNil(plaintext []byte) []byte {
	if plaintext == nil {
		return []byte{}
	}
	return plaintext
}

// find returns a block that a set holds, or nil. The gate must be held.
func (s *Sets) find(r block.Ref) []byte {
	if plaintext, ok := s.live.held.blocks[r]; ok {
		return plaintext
	}
	if s.sealed != nil {
		return s.sealed.set.held.blocks[r]
	}
	return nil
}

// hold gives the live set a block that a step needs, and marks it. The gate must be
// held exclusively.
func (s *Sets) hold(r block.Ref, plaintext []byte) {
	s.live.list.mark(r)
	isCharged := true
	if s.sealed != nil {
		s.sealed.set.list.mark(r)
		_, isInBoth := s.sealed.set.held.blocks[r]
		isCharged = !isInBoth
	}
	if _, ok := s.live.held.blocks[r]; ok {
		return
	}
	s.live.held.add(r, plaintext)
	if isCharged {
		s.live.heldCharge += heldCharge(plaintext)
	}
}

// letting is the list of the blocks that End kept, while it is judged. It belongs to
// the set that holds the blocks, and so goes with it at a seal.
type letting struct {
	// suspects are the blocks without a mark. To mark a block is to take it out.
	suspects map[block.Ref]struct{}

	// numbers are the objects that are not judged yet, ascending, and next is the slot
	// where the first of them goes on. An object that a step changes for the first time
	// after End is not in it: that step has marked what it needs.
	numbers []inode.Number
	next    uint64
}

// newLetting is the list of the suspects for all changes that t has now, or nil if
// there are no suspects.
func newLetting(t *set, suspects map[block.Ref]struct{}) *letting {
	if len(suspects) == 0 {
		return nil
	}
	return &letting{suspects: suspects, numbers: slices.Sorted(maps.Keys(t.objects))}
}

// mark says that a block is needed. l can be nil.
func (l *letting) mark(r block.Ref) {
	if l != nil {
		delete(l.suspects, r)
	}
}

// LetGo judges one part of the blocks that End kept, and says whether there is more. It judges each
// block against the set that has it at that moment: the live set, or the sealed one if a seal came
// since End. It judges the sealed set with the changes of that set alone. It drops only what that
// set does not need (§3).
func (s *Sets) LetGo() bool {
	s.gate.Lock()
	defer s.gate.Unlock()
	// Only one set can have a list. End makes one for the live set when there is no
	// sealed set, and a seal takes it along.
	t := s.live
	if t.list == nil && s.sealed != nil {
		t = s.sealed.set
	}
	if t.list == nil {
		return false
	}
	if len(t.list.suspects) == 0 || !s.judgePart(t) {
		// After a failure nothing is dropped, since what is needed is not known.
		t.list = nil
		return false
	}
	if len(t.list.numbers) > 0 {
		return true
	}
	for r := range t.list.suspects {
		charge := heldCharge(t.held.blocks[r])
		t.held.remove(r)
		t.heldCharge -= charge
		// Then the live set alone holds it, and is charged for it.
		if _, ok := s.live.held.blocks[r]; ok {
			s.live.heldCharge += charge
		}
	}
	t.list = nil
	s.tell()
	return false
}

// judgePart marks what the next places of t need. It is false if that cannot be
// said. Only the changes and the blocks of t count.
func (s *Sets) judgePart(t *set) bool {
	l := t.list
	held := func(r block.Ref) ([]byte, bool) {
		l.mark(r)
		return t.held.blocks[r], false
	}
	records, err := inode.NewFile(heldOnly(func(r block.Ref) ([]byte, error) {
		if plaintext, _ := held(r); plaintext != nil {
			return plaintext, nil
		}
		return nil, errLacked
	}), s.codec)
	if err != nil {
		return false
	}

	// Each object takes a place for its block of the inode file and one for its end. With
	// 3 left there is also one for a chunk, so each turn gets on.
	var blocks []uint64
	for left := letGoPlaces; left >= 3 && len(l.numbers) > 0; {
		n := l.numbers[0]
		o := t.objects[n]
		if index := blockOf(n); len(blocks) == 0 || blocks[len(blocks)-1] != index {
			blocks = append(blocks, index)
			left--
		}
		left--
		f := o.data
		if f == nil || o.isNew {
			// No old block of its own is needed: a new object has none, and a freed one or
			// one with other attributes needs only its record.
			l.numbers, l.next = l.numbers[1:], 0
			continue
		}
		r, isUsed, err := s.readRecord(records, n)
		if err != nil || !isUsed {
			return false
		}

		var slots []uint64
		isDone := true
		// A cut since the last part can have taken the slot where it goes on.
		for slot := range f.chunks.ascend(l.next, max(l.next, slotCount(f.size, s.slot))) {
			if left == 0 {
				isDone = false
				break
			}
			slots = append(slots, slot)
			left--
		}
		lacked, err := s.dataTrees.Missing(r.Tree, tree.Pending{
			Keep:  min(f.keep, r.Tree.Size),
			Size:  f.size,
			Runs:  runsOf(slots),
			Zeros: f.chunks.zeros,
		}, held)
		if err != nil || len(lacked) > 0 {
			return false
		}
		if isDone {
			l.numbers, l.next = l.numbers[1:], 0
		} else {
			l.next = slots[len(slots)-1] + 1
		}
	}
	if len(blocks) == 0 {
		return true
	}
	zeros := func(first, end uint64) uint64 { return s.zerosOf(t, first, end) }
	lacked, err := s.missingRecords(blocks, s.slotsOf(t), zeros, held)
	return err == nil && len(lacked) == 0
}

// missingRecords is Missing for changed records in these blocks of the inode file,
// which ascend. slots is the number of blocks of the file with the changes, and zeros
// is the Zeros of tree.Pending.
func (s *Sets) missingRecords(blocks []uint64, slots uint64, zeros func(first, end uint64) uint64, held tree.Held) ([]block.Ref, error) {
	return s.inodeTrees.Missing(s.root.Tree, tree.Pending{
		Keep:   s.root.Tree.Size,
		Size:   slots * inodeBlock,
		Runs:   runsOf(blocks),
		Zeros:  zeros,
		Leaves: true,
	}, held)
}

// readRecord returns the record of n in the stored root, and false if it is free.
func (s *Sets) readRecord(records *inode.File, n inode.Number) (inode.Record, bool, error) {
	raw, err := records.Read(context.Background(), s.root, n)
	if err != nil {
		return inode.Record{}, false, err
	}
	state, r, err := s.codec.Judge(n, &raw)
	if err != nil {
		return inode.Record{}, false, err
	}
	return r, state == inode.StateUsed, nil
}

// blockOf is the block of the inode file that has the record of n.
func blockOf(n inode.Number) uint64 {
	return uint64(n) / inode.PerBlock
}

// runsOf joins slots, which ascend, to runs.
func runsOf(slots []uint64) []tree.Run {
	var runs []tree.Run
	for _, slot := range slots {
		if n := len(runs); n > 0 && runs[n-1].End == slot {
			runs[n-1].End++
			continue
		}
		runs = append(runs, tree.Run{First: slot, End: slot + 1})
	}
	return runs
}
