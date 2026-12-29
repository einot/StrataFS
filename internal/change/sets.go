package change

import (
	"maps"
	"math"
	"slices"
	"sync"
	"sync/atomic"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
)

// Sets is the live set, the sealed set, the held blocks, the stored root, the gate and the placer.
// All its methods can run at the same time.
type Sets struct {
	slot       uint64 // the length of a slot of a file
	layout     tree.Layout
	codec      inode.Codec
	hasher     dir.Hasher
	dataTrees  *tree.Trees
	inodeTrees *tree.Trees
	dirs       *dir.Dirs
	charged    func(live, sealed int64)

	// places has an element for each first look that computes. It is taken before the
	// gate and never under it, since two calls could else wait for each other.
	places chan struct{}

	// numbers has a lock of its own, below the gate.
	numbers *numbers

	// isHintSettled says that no creation asks for the last block of the inode file any
	// more (§13). It is only ever set, also under the shared gate and without the gate,
	// so it is no internal/fsm table: exemption E26 (docs/adr/exemptions.md).
	isHintSettled atomic.Bool

	// gate guards everything below, and the sets themselves. Whoever changes a set or
	// the root holds it exclusively.
	gate    sync.RWMutex
	live    *set
	sealed  *Sealed // nil if there is none
	root    inode.FileRecord
	counter uint64

	// moves is how many steps gave a directory another parent. A walk of IsBelow is good
	// only while it stays the same.
	moves uint64

	// told is the charge that Charged or Spend was given last.
	toldLive, toldSealed int64
}

// Sealed is the sealed set. Its changes stay as they are until End or GiveBack. Until then LetGo can
// take away a held block, but none that a Splice, a Check or an Edit of this set asks for. All its
// methods can run at the same time as each other and as those of Sets. The slices ascend by Number,
// and nobody may change them.
type Sealed struct {
	set     *set
	root    inode.FileRecord
	counter uint64

	// end is how many blocks the inode file has after the point.
	end uint64
}

// set is one of the two sets.
type set struct {
	number  uint64
	objects map[inode.Number]*object

	// blocks are the blocks of the inode file with a changed record, and nodes are the
	// nodes that the point can make above them. The zero mark of a block says that no
	// record of it is in use, with the changes of the set and of what lies below it.
	blocks slotMap[struct{}]
	nodes  newNodes

	// madeEnd is the end of the last block with an object that the set made, also if it
	// freed that again. It is 0 if there is none.
	madeEnd uint64

	held *heldBlocks
	list *letting // the blocks that LetGo still has to judge, or nil

	// These sums are kept so that no step has to look at every change.
	objectsCharge int64 // of all objects, by object.charge
	heldCharge    int64 // what this set is charged for held blocks, by Sets.heldCharges
	chunks        int   // the changed chunks of all files
	names         int   // the changed names of all directories

	// tally is what the steps add to Totals. count and uncount leave it alone, since they
	// run in GiveBack too, where no step makes a change.
	tally tally
}

func newSet(number uint64) *set {
	return &set{
		number:  number,
		objects: make(map[inode.Number]*object),
		held:    &heldBlocks{blocks: make(map[block.Ref]heldBlock)},
	}
}

// count adds the sums of o to those of the set. uncount takes them away. Each change
// of an object lies between an uncount and a count.
func (t *set) count(o *object, slot uint64) {
	t.objectsCharge += o.charge(slot)
	t.names += o.names.len()
	if o.data != nil {
		t.chunks += o.data.chunks.len()
	}
}

func (t *set) uncount(o *object, slot uint64) {
	t.objectsCharge -= o.charge(slot)
	t.names -= o.names.len()
	if o.data != nil {
		t.chunks -= o.data.chunks.len()
	}
}

// changes is the number that Counts gives.
func (t *set) changes() int {
	return len(t.objects) + t.chunks + t.names
}

// isEmpty reports whether the set has no change. It can hold blocks all the same.
func (t *set) isEmpty() bool {
	return len(t.objects) == 0
}

// charge is what the set is charged (§8). inodeSlots is slotsOf the set.
func (t *set) charge(inodeSlots uint64) int64 {
	return t.objectsCharge + t.heldCharge +
		int64(t.blocks.len())*(inodeBlock+kib) + t.nodes.charge(inodeSlots)
}

// storedSlots is the number of blocks of the stored inode file.
func (s *Sets) storedSlots() uint64 {
	return s.root.Tree.Size / inodeBlock
}

// slotsOf is the number of blocks that the inode file can have after the point of t.
// It can be too high. The sealed set counts its own objects alone. The live set counts
// those of both, since its point starts from the root that the sealed set makes.
func (s *Sets) slotsOf(t *set) uint64 {
	slots := max(s.storedSlots(), t.madeEnd)
	if t == s.live && s.sealed != nil {
		slots = max(slots, s.sealed.set.madeEnd)
	}
	return slots
}

// zerosOf is the number of blocks from first to end in which t, or what lies below it,
// leaves no record in use. It can be too high and never too low.
func (s *Sets) zerosOf(t *set, first, end uint64) uint64 {
	count := t.blocks.zeros(first, end)
	if t == s.live && s.sealed != nil {
		count += s.sealed.set.blocks.zeros(first, end)
	}
	return count
}

// oldEnd is the number of blocks that the inode file has when the point of the live
// set begins.
func (s *Sets) oldEnd() uint64 {
	if s.sealed != nil {
		return s.sealed.end
	}
	return s.storedSlots()
}

// charges is what the two sets are charged now.
func (s *Sets) charges() (live, sealed int64) {
	live = s.live.charge(s.slotsOf(s.live))
	if s.sealed != nil {
		t := s.sealed.set
		sealed = t.charge(s.slotsOf(t))
	}
	return live, sealed
}

// tell calls Charged if the charge is not the one that was told last. It is the last
// step of every exclusive hold but that of Apply.
func (s *Sets) tell() {
	live, sealed := s.charges()
	if live == s.toldLive && sealed == s.toldSealed {
		return
	}
	s.toldLive, s.toldSealed = live, sealed
	if s.charged != nil {
		s.charged(live, sealed)
	}
}

// Newest is the number of the live set, or of the sealed one if the live one is empty, or 0.
func (s *Sets) Newest() uint64 {
	s.gate.RLock()
	defer s.gate.RUnlock()
	return s.newest()
}

func (s *Sets) newest() uint64 {
	switch {
	case !s.live.isEmpty():
		return s.live.number
	case s.sealed != nil:
		return s.sealed.set.number
	}
	return 0
}

// Counts is the number of changes in each set: the objects, the chunks and the names.
func (s *Sets) Counts() (live, sealed int) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	live = s.live.changes()
	if s.sealed != nil {
		sealed = s.sealed.set.changes()
	}
	return live, sealed
}

// Seal returns nil if the live set is empty, or if there is a sealed set.
//
// TLA+: docs/tla/ConsistencyPoint.tla Seal
// TLA+: docs/tla/TreeData.tla Seal
func (s *Sets) Seal() *Sealed {
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.sealed != nil || s.live.isEmpty() {
		return nil
	}
	t := s.live
	// A block that gets only free records does not make the file longer.
	end := s.storedSlots()
	for index := range t.blocks.ascend(end, math.MaxUint64) {
		if t.blocks.zeros(index, index+1) == 0 {
			end = index + 1
		}
	}
	// The new number is what seals the buffers: a step writes only in one that was
	// made in the live set of now.
	s.sealed = &Sealed{set: t, root: s.root, counter: s.counter, end: end}
	s.live = newSet(t.number + 1)
	s.tell()
	return s.sealed
}

// End makes root the stored root (§4, step 6). made has all new blocks.
//
// The caller then calls LetGo until it gives false, before any call gets room and
// before the next seal. Else the charge can be too low (§13). An End over an unfinished
// list loses nothing: the new list has every block that the live set then holds.
//
// It does nothing for a z that is not the sealed set.
//
// TLA+: docs/tla/ConsistencyPoint.tla End
// TLA+: docs/tla/TreeData.tla End
func (s *Sets) End(z *Sealed, root inode.FileRecord, made []tree.Block) {
	s.gate.Lock()
	defer s.gate.Unlock()
	if z == nil || z != s.sealed {
		return
	}
	t := s.live
	t.held.addAll(z.set.held, true)
	for _, b := range made {
		// A step completes a chunk itself, so no Splice asks for an old one.
		if b.Ref.Kind != seal.KindData {
			t.held.add(b.Ref, b.Plaintext, marks{})
		}
	}
	t.heldCharge = t.held.charge()
	s.sealed = nil
	s.root = root
	t.list = newLetting(t, t.held.refs())
	s.giveNumbers(z.set)
	s.tell()
}

// giveNumbers lets the numbers that a stored set freed be used again. The new root is
// in place, so their stored records are zero.
func (s *Sets) giveNumbers(stored *set) {
	var freed []inode.Number
	for n, o := range stored.objects {
		if o.isFree && s.canGive(n, new(inode.Raw)) {
			freed = append(freed, n)
		}
	}
	// The placer prefers the last one, so the order of the map must not decide.
	slices.Sort(freed)
	for _, n := range freed {
		s.numbers.give(n, stored.objects[n].freedFrom)
	}
}

// GiveBack puts the sealed set under the live set (§5).
//
// It does nothing for a z that is not the sealed set.
//
// TLA+: docs/tla/ConsistencyPoint.tla GiveBack
// TLA+: docs/tla/TreeData.tla GiveBack
func (s *Sets) GiveBack(z *Sealed) {
	s.gate.Lock()
	defer s.gate.Unlock()
	if z == nil || z != s.sealed {
		return
	}
	t, old := s.live, z.set
	for n, below := range old.objects {
		o := t.objects[n]
		if o == nil {
			below.wasSealed = below.isOnceSealed()
			t.objects[n] = below
			t.count(below, s.slot)
			continue
		}
		t.uncount(o, s.slot)
		o.putUnder(below, s.slot)
		t.count(o, s.slot)
	}
	for index := range old.blocks.ascend(0, math.MaxUint64) {
		// The mark of the live set was made with the changes of both.
		if _, ok := t.blocks.get(index); !ok {
			t.blocks.put(index, struct{}{}, old.blocks.zeros(index, index+1) > 0)
		}
	}
	t.nodes.join(&old.nodes)
	t.madeEnd = max(t.madeEnd, old.madeEnd)
	t.tally.join(&old.tally)

	// A block that the live set holds was asked for by one of its steps, so it is
	// needed. The judging begins anew, since the set has other changes now. It goes on
	// also without a suspect: the sealed set can have directories that wait for it.
	if old.list != nil {
		suspects := old.list.suspects
		for r := range t.held.blocks {
			delete(suspects, r)
		}
		t.list = newLetting(t, suspects)
	}
	// Of a block that both held, each part was charged to one of them, but for what the
	// two points would have made in its place. Now there is one point.
	t.heldCharge += old.heldCharge
	for r, b := range old.held.blocks {
		if b.isMadeAnew && t.held.blocks[r].isMadeAnew {
			t.heldCharge -= costOf(r, claimOf(r, b.plaintext)).renewed
		}
	}
	t.held.addAll(old.held, false)
	s.sealed = nil
	s.tell()
}

// Move changes the stored root of a read-only mount. It returns ErrInvalid if a set has a change.
//
// It returns ErrInvalid also for a root that New refuses. No step may create an object
// after it, since the placer keeps the end of the first root.
func (s *Sets) Move(root inode.FileRecord) error {
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.sealed != nil || !s.live.isEmpty() || !isRoot(root) {
		return ErrInvalid
	}
	s.root = root
	s.tell()
	return nil
}

// Number is the number of the set.
func (z *Sealed) Number() uint64 {
	return z.set.number
}

// Counter is the counter of change at the seal.
func (z *Sealed) Counter() uint64 {
	return z.counter
}

// Root is the stored root below the set.
func (z *Sealed) Root() inode.FileRecord {
	return z.root
}

// Held returns an old block that the set holds. The content stays good after LetGo.
func (z *Sealed) Held(r block.Ref) ([]byte, bool) {
	return z.set.held.get(r)
}

// Files is each file and symlink with changed data, and each new one. It is made anew
// at each call.
func (z *Sealed) Files() []SealedFile {
	files := make([]SealedFile, 0, len(z.set.objects))
	for _, n := range slices.Sorted(maps.Keys(z.set.objects)) {
		o := z.set.objects[n]
		f := o.data
		if f == nil {
			continue
		}
		e := tree.Edit{Keep: f.keep, Size: f.size, Chunks: make([]tree.Chunk, 0, f.chunks.len())}
		for slot, c := range f.chunks.ascend(0, math.MaxUint64) {
			e.Chunks = append(e.Chunks, tree.Chunk{Index: slot, Data: c.bytes()})
		}
		files = append(files, SealedFile{Number: n, IsNew: o.isNew, Edit: e})
	}
	return files
}

// Records is each changed object, each one of Files and Dirs too.
//
// Whether the point allocates, changes or releases a record follows from the stored
// one. IsFree over a free record is an object that the set made and freed, and leaves
// the record free.
func (z *Sealed) Records() []SealedRecord {
	records := make([]SealedRecord, 0, len(z.set.objects))
	for _, n := range slices.Sorted(maps.Keys(z.set.objects)) {
		o := z.set.objects[n]
		records = append(records, SealedRecord{Number: n, IsFree: o.isFree, HasRecord: o.hasRecord, Record: o.record})
	}
	return records
}

// SealedFile is the changed data of a file.
type SealedFile struct {
	Number inode.Number
	IsNew  bool // it begins as an empty file
	Edit   tree.Edit
}

// SealedRecord is a record that the point makes anew.
type SealedRecord struct {
	Number    inode.Number
	IsFree    bool
	HasRecord bool         // a set has attributes. Else those of the stored root stay
	Record    inode.Record // Tree and Dir are zero, and the point sets them
}
