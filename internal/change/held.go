package change

// The old blocks that a set holds, what they are charged, and how strata lets go of
// those that the set no longer needs.

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

const (
	// letGoPlaces is the most places that one LetGo judges.
	letGoPlaces = 1024

	// letGoNames is the most of them in one call of dir.Missing.
	letGoNames = 8

	// letGoBytes ends a LetGo: so many bytes of blocks of directories that nobody had
	// judged before. Each name in such a leaf is hashed under the gate (§13).
	letGoBytes = 524288
)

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

// heldBlock is an old block in one set. Its plaintext is never nil, since tree.Held
// takes that as a block that is not held.
type heldBlock struct {
	plaintext []byte
	marks
}

// marks says what the set knows of a held block of a directory. All are false for any
// other block. A mark is only ever set, but for what addAll leaves out. Exemption E27
// (docs/adr/exemptions.md) covers them.
type marks struct {
	// isAsked says that a step or a judgement of the set asked for the block, also only
	// for a look-up.
	isAsked bool

	// isMadeAnew says that a dir.Missing asked for it, for changes of the set. So the
	// point can make another block in its place.
	isMadeAnew bool

	// isJudged says that a dir.Missing had it, gave no error and named nothing.
	isJudged bool
}

func (m marks) with(o marks) marks {
	return marks{
		isAsked:    m.isAsked || o.isAsked,
		isMadeAnew: m.isMadeAnew || o.isMadeAnew,
		isJudged:   m.isJudged || o.isJudged,
	}
}

// cost is the parts of the charge of an old block (§8).
type cost struct {
	kept    int64 // for each held block
	rest    int64 // beside it, for one of a directory that somebody asked for: its decoded form
	renewed int64 // for what the point makes in the place of one of a directory
}

// costOf takes what is known of the block. A node of a file has the kind of one of a
// directory, so rest and renewed say only what they would be.
func costOf(r block.Ref, c claim) cost {
	parts := cost{kept: c.length + kib, renewed: c.length + kib}
	if r.Kind == seal.KindDirent {
		parts.rest = c.length + 48*c.count
	} else {
		parts.rest = 7 * c.length
	}
	return parts
}

// of is the charge of a block that one set alone holds.
func (c cost) of(m marks) int64 {
	sum := c.kept
	if m.isAsked {
		sum += c.rest
	}
	if m.isMadeAnew {
		sum += c.renewed
	}
	return sum
}

// claimOf is the claim that a sound parent of the block has.
func claimOf(r block.Ref, plaintext []byte) claim {
	c := claim{length: int64(len(plaintext))}
	if r.Kind == seal.KindDirent {
		c.count = int64(dir.LeafCount(plaintext))
	}
	return c
}

// heldBlocks is the old blocks of one set.
//
// Whoever changes it holds the gate exclusively and mu. So a reader needs only one
// of the two, and Sealed.Held never waits for the gate.
type heldBlocks struct {
	mu     sync.RWMutex
	blocks map[block.Ref]heldBlock
}

func (h *heldBlocks) get(r block.Ref) ([]byte, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	b, ok := h.blocks[r]
	return b.plaintext, ok
}

// add puts a block in, or adds the marks to those of one that is there.
func (h *heldBlocks) add(r block.Ref, plaintext []byte, m marks) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b, ok := h.blocks[r]
	if !ok {
		b.plaintext = notNil(plaintext)
	}
	b.marks = b.marks.with(m)
	h.blocks[r] = b
}

// addAll adds the blocks of the sealed set. If that was stored, its needs have ended
// with it, and only what was found out about a block stays.
func (h *heldBlocks) addAll(from *heldBlocks, isStored bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for r, b := range from.blocks {
		if isStored {
			b.marks = marks{isJudged: b.isJudged}
		}
		b.marks = b.marks.with(h.blocks[r].marks)
		h.blocks[r] = b
	}
}

func (h *heldBlocks) remove(r block.Ref) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.blocks, r)
}

// refs is a new set of the Refs of all blocks.
func (h *heldBlocks) refs() map[block.Ref]struct{} {
	refs := make(map[block.Ref]struct{}, len(h.blocks))
	for r := range h.blocks {
		refs[r] = struct{}{}
	}
	return refs
}

// charge is what all blocks are charged together, if no other set holds any.
func (h *heldBlocks) charge() int64 {
	var sum int64
	for r, b := range h.blocks {
		sum += costOf(r, claimOf(r, b.plaintext)).of(b.marks)
	}
	return sum
}

// notNil returns an empty slice for nil. The block layer can give nil for an empty
// block, and that would else be asked for at each look.
func notNil(plaintext []byte) []byte {
	if plaintext == nil {
		return []byte{}
	}
	return plaintext
}

// heldBy returns a block as each of the two sets holds it. The plaintext is nil for a
// set that does not. The gate must be held.
func (s *Sets) heldBy(r block.Ref) (live, sealed heldBlock) {
	if s.sealed != nil {
		sealed = s.sealed.set.held.blocks[r]
	}
	return s.live.held.blocks[r], sealed
}

// find returns a block that a set holds, or nil. The gate must be held.
func (s *Sets) find(r block.Ref) []byte {
	live, sealed := s.heldBy(r)
	if live.plaintext != nil {
		return live.plaintext
	}
	return sealed.plaintext
}

// isJudged reports whether a dir.Missing found a held block sound. A block does not
// change, so that goes for both sets. The gate must be held.
func (s *Sets) isJudged(r block.Ref) bool {
	live, sealed := s.heldBy(r)
	return live.isJudged || sealed.isJudged
}

// heldCharges is what each set is charged for one old block (§8). The sealed set pays
// for the block if it holds it. It pays the rest only if it needs the block itself, and
// else the live set does. Each set pays for what its own point makes.
func (s *Sets) heldCharges(r block.Ref) (live, sealed int64) {
	top, below := s.heldBy(r)
	switch {
	case top.plaintext == nil && below.plaintext == nil:
		return 0, 0
	case below.plaintext == nil:
		return costOf(r, claimOf(r, top.plaintext)).of(top.marks), 0
	}
	c := costOf(r, claimOf(r, below.plaintext))
	sealed = c.of(below.marks)
	if top.isAsked && !below.isAsked {
		live += c.rest
	}
	if top.isMadeAnew {
		live += c.renewed
	}
	return live, sealed
}

// recharge runs a change of one held block, and moves the charge of both sets with it.
// The gate must be held exclusively.
func (s *Sets) recharge(r block.Ref, change func()) {
	liveBefore, sealedBefore := s.heldCharges(r)
	change()
	live, sealed := s.heldCharges(r)
	s.live.heldCharge += live - liveBefore
	if s.sealed != nil {
		s.sealed.set.heldCharge += sealed - sealedBefore
	}
}

// hold gives the live set a block that a step needs, and takes it out of both lists.
// The gate must be held exclusively.
func (s *Sets) hold(r block.Ref, plaintext []byte, m marks) {
	s.live.list.mark(r)
	if s.sealed != nil {
		s.sealed.set.list.mark(r)
	}
	s.recharge(r, func() { s.live.held.add(r, plaintext, m) })
}

// letting is the list of the blocks that End kept, while it is judged. It belongs to
// the set that holds the blocks, and so goes with it at a seal.
type letting struct {
	// suspects are the blocks without a mark. To mark a block is to take it out.
	suspects map[block.Ref]struct{}

	// numbers are the objects that are not judged yet, ascending, and next is where the
	// first of them goes on: the slot of a file, or the cookie in a directory after which
	// it does. An object that a step changes for the first time after End is not in it:
	// that step has marked what it needs.
	numbers []inode.Number
	next    uint64

	// hasFailed says that a judgement gave an error. Then nothing is dropped, since what
	// is needed is not known. Exemption E27 (docs/adr/exemptions.md) covers it. sound is
	// what the judgements without an error asked for.
	hasFailed bool
	sound     map[block.Ref]struct{}
}

// newLetting is the list of the suspects for all changes that t has now, or nil if
// there is nothing to judge. A directory with changed names is judged also without a
// suspect, since that gives its blocks their charge.
func newLetting(t *set, suspects map[block.Ref]struct{}) *letting {
	if len(suspects) == 0 && t.names == 0 {
		return nil
	}
	return &letting{
		suspects: suspects,
		numbers:  slices.Sorted(maps.Keys(t.objects)),
		sound:    make(map[block.Ref]struct{}),
	}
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
//
// A judgement that fails is not reported. LetGo then goes on, drops nothing, and
// charges what it could not judge as needed, so that the charge is never too low.
//
// TLA+: docs/tla/ConsistencyPoint.tla LetGo
func (s *Sets) LetGo() bool {
	s.gate.Lock()
	defer s.gate.Unlock()
	// Only one set can have a list. End makes one for the live set when there is no
	// sealed set, and a seal takes it along.
	t := s.live
	if t.list == nil && s.sealed != nil {
		t = s.sealed.set
	}
	l := t.list
	if l == nil {
		return false
	}
	if len(l.suspects) == 0 && t.names == 0 && !l.hasFailed {
		l.numbers = nil // nothing can be dropped, and no block gets another charge
	} else {
		s.judgePart(t)
	}
	if len(l.numbers) > 0 {
		s.tell()
		return true
	}
	if l.hasFailed {
		s.needUnsound(t)
	} else {
		for r := range l.suspects {
			// If the live set holds it too, that is charged for it from now on.
			s.recharge(r, func() { t.held.remove(r) })
		}
	}
	t.list = nil
	s.tell()
	return false
}

// needUnsound charges the leaves and nodes of t that no good judgement asked for as if
// t needed them. The kind of a node does not say whether it is one of a file.
func (s *Sets) needUnsound(t *set) {
	for r := range t.held.refs() {
		if r.Kind != seal.KindDirent && r.Kind != seal.KindIndirect {
			continue
		}
		if _, ok := t.list.sound[r]; !ok {
			s.recharge(r, func() { t.held.add(r, nil, marks{isAsked: true, isMadeAnew: true}) })
		}
	}
}

// judging is one hold of LetGo. Only the changes and the blocks of its set count.
type judging struct {
	sets *Sets
	set  *set
	left int // the places that this hold can still judge

	asked    []block.Ref // by the judgement that runs
	unjudged int64       // the length of all blocks of directories that nobody had judged
}

// held is the tree.Held for all but the names of directories.
func (j *judging) held(r block.Ref) ([]byte, bool) {
	j.asked = append(j.asked, r)
	return j.set.held.blocks[r].plaintext, false
}

// heldName is the tree.Held for the names of directories.
func (j *judging) heldName(r block.Ref) ([]byte, bool) {
	plaintext, _ := j.held(r)
	isJudged := j.sets.isJudged(r)
	if !isJudged {
		j.unjudged += int64(len(plaintext))
	}
	return plaintext, isJudged
}

// fetch gives the reads of records what the set holds.
func (j *judging) fetch(r block.Ref) ([]byte, error) {
	if plaintext, _ := j.held(r); plaintext != nil {
		return plaintext, nil
	}
	return nil, errLacked
}

// end closes one judgement. What a failed one asked for says nothing.
func (j *judging) end(isGood bool) {
	l := j.set.list
	if isGood {
		for _, r := range j.asked {
			l.mark(r)
			l.sound[r] = struct{}{}
		}
	} else {
		l.hasFailed = true
	}
	j.asked = j.asked[:0]
}

// judgePart marks what the next places of t need. A judgement that fails is noted, and
// the next object goes on.
func (s *Sets) judgePart(t *set) {
	l := t.list
	j := &judging{sets: s, set: t, left: letGoPlaces}
	records, err := inode.NewFile(heldOnly(j.fetch), s.codec)
	if err != nil {
		l.numbers, l.hasFailed = nil, true
		return
	}

	// Each object takes a place for its block of the inode file and one for its end. With
	// 3 left there is also one for a chunk or a name, so each turn gets on.
	var blocks []uint64
	for j.left >= 3 && len(l.numbers) > 0 && j.unjudged < letGoBytes {
		n := l.numbers[0]
		o := t.objects[n]
		if index := blockOf(n); len(blocks) == 0 || blocks[len(blocks)-1] != index {
			blocks = append(blocks, index)
			j.left--
		}
		j.left--
		isDone := true
		// Else no old block of its own is needed: a new object has none, and a freed one or
		// one with other attributes needs only its record.
		if !o.isNew && (o.data != nil || o.names.len() > 0) {
			r, isUsed, err := s.readRecord(records, n)
			isGood := err == nil && isUsed && (o.data != nil || r.Type == vfs.TypeDir)
			j.end(isGood)
			switch {
			case !isGood:
			case o.data != nil:
				isDone = j.judgeFile(o.data, r.Tree)
			default:
				isDone = j.judgeNames(&o.names, r.Dir)
			}
		}
		if isDone {
			l.numbers, l.next = l.numbers[1:], 0
		}
	}
	if len(blocks) == 0 {
		return
	}
	zeros := func(first, end uint64) uint64 { return s.zerosOf(t, first, end) }
	lacked, err := s.missingRecords(blocks, s.slotsOf(t), zeros, j.held)
	j.end(err == nil && len(lacked) == 0)
}

// judgeFile judges the next slots of a file. It is false if the file has more, and
// next then says where. A file whose judgement failed has no more.
func (j *judging) judgeFile(f *file, root tree.Root) (isDone bool) {
	s, l := j.sets, j.set.list
	var slots []uint64
	isDone = true
	// A cut since the last part can have taken the slot where it goes on.
	for slot := range f.chunks.ascend(l.next, max(l.next, slotCount(f.size, s.slot))) {
		if j.left == 0 {
			isDone = false
			break
		}
		slots = append(slots, slot)
		j.left--
	}
	lacked, err := s.dataTrees.Missing(root, tree.Pending{
		Keep:  min(f.keep, root.Size),
		Size:  f.size,
		Runs:  runsOf(slots),
		Zeros: f.chunks.zeros,
	}, j.held)
	isGood := err == nil && len(lacked) == 0
	j.end(isGood)
	if !isGood || isDone {
		return true
	}
	l.next = slots[len(slots)-1] + 1
	return false
}

// judgeNames is judgeFile for the next names of a directory. What it finds needed gets
// its whole charge here.
func (j *judging) judgeNames(t *names, root dir.Root) (isDone bool) {
	s, l := j.sets, j.set.list
	for {
		var places []dir.Change
		most := min(j.left, letGoNames)
		isLast := true
		for c := range t.ascend(l.next) {
			if len(places) == most {
				isLast = false
				break
			}
			// The sums have the names of the set already, so this is only a place.
			places = append(places, dir.Change{Cookie: c.Cookie})
		}
		if len(places) == 0 {
			return true // steps since the last part took the other names out
		}
		j.left -= len(places)
		lacked, _, err := s.dirs.Missing(root, t.sums, places, j.heldName)
		isGood := err == nil && len(lacked) == 0
		if isGood {
			for _, r := range j.asked {
				s.recharge(r, func() {
					j.set.held.add(r, nil, marks{isAsked: true, isMadeAnew: true, isJudged: true})
				})
			}
		}
		j.end(isGood)
		if !isGood || isLast {
			return true
		}
		l.next = places[len(places)-1].Cookie
		if j.left == 0 || j.unjudged >= letGoBytes {
			return false
		}
	}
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
