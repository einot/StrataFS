package change

import (
	"maps"
	"math"
	"slices"
	"sync"

	"strata/internal/block"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
)

// Sets is the live set, the sealed set, the held blocks, the stored root and the gate.
// All its methods can run at the same time.
type Sets struct {
	slot       uint64 // the length of a slot of a file
	layout     tree.Layout
	codec      inode.Codec
	dataTrees  *tree.Trees
	inodeTrees *tree.Trees
	charged    func(live, sealed int64)

	// places has an element for each first look that computes. It is taken before the
	// gate and never under it, since two calls could else wait for each other.
	places chan struct{}

	// gate guards everything below, and the sets themselves. Whoever changes a set or
	// the root holds it exclusively.
	gate    sync.RWMutex
	live    *set
	sealed  *Sealed // nil if there is none
	root    inode.FileRecord
	counter uint64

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
}

// set is one of the two sets.
type set struct {
	number uint64
	files  map[inode.Number]*file

	// blocks are the blocks of the inode file with a changed record, and nodes are the
	// nodes that the point can make above them.
	blocks map[uint64]struct{}
	nodes  newNodes

	held *heldBlocks
	list *letting // the blocks that LetGo still has to judge, or nil

	// These sums are kept so that no step has to look at every change.
	filesCharge int64 // of all files, by file.charge
	heldCharge  int64 // of the held blocks that this set is charged for
	chunks      int   // the changed chunks of all files
}

func newSet(number uint64) *set {
	return &set{
		number: number,
		files:  make(map[inode.Number]*file),
		blocks: make(map[uint64]struct{}),
		held:   &heldBlocks{blocks: make(map[block.Ref][]byte)},
	}
}

// count adds the sums of f to those of the set. uncount takes them away. Each change
// of a file lies between an uncount and a count.
func (t *set) count(f *file, slot uint64) {
	t.filesCharge += f.charge(slot)
	t.chunks += f.chunks.len()
}

func (t *set) uncount(f *file, slot uint64) {
	t.filesCharge -= f.charge(slot)
	t.chunks -= f.chunks.len()
}

// isEmpty reports whether the set has no change. It can hold blocks all the same.
func (t *set) isEmpty() bool {
	return len(t.files) == 0
}

// charge is what the set is charged (§8). inodeSlots is the number of blocks of the
// inode file.
func (t *set) charge(inodeSlots uint64) int64 {
	return t.filesCharge + t.heldCharge +
		int64(len(t.blocks))*(inodeBlock+kib) + t.nodes.charge(inodeSlots)
}

// inodeSlots is the number of blocks of the inode file.
func (s *Sets) inodeSlots() uint64 {
	return s.root.Tree.Size / inodeBlock
}

// charges is what the two sets are charged now.
func (s *Sets) charges() (live, sealed int64) {
	live = s.live.charge(s.inodeSlots())
	if s.sealed != nil {
		sealed = s.sealed.set.charge(s.inodeSlots())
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

// filesOf returns what the two sets have of a file, and nil for one that has nothing.
func (s *Sets) filesOf(n inode.Number) (live, sealed *file) {
	if s.sealed != nil {
		sealed = s.sealed.set.files[n]
	}
	return s.live.files[n], sealed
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

// Counts is the number of changes in each set.
func (s *Sets) Counts() (live, sealed int) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	live = s.live.chunks + len(s.live.files)
	if s.sealed != nil {
		sealed = s.sealed.set.chunks + len(s.sealed.set.files)
	}
	return live, sealed
}

// Seal returns nil if the live set is empty, or if there is a sealed set.
func (s *Sets) Seal() *Sealed {
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.sealed != nil || s.live.isEmpty() {
		return nil
	}
	// The new number is what seals the buffers: a step writes only in one that was
	// made in the live set of now.
	s.sealed = &Sealed{set: s.live, root: s.root, counter: s.counter}
	s.live = newSet(s.live.number + 1)
	s.tell()
	return s.sealed
}

// End makes root the stored root (§4, step 6). made has all new blocks.
//
// The caller calls LetGo until it gives false before each End. If it does not, nothing
// is lost: the new list has every block that the live set then holds.
//
// It does nothing for a z that is not the sealed set.
func (s *Sets) End(z *Sealed, root inode.FileRecord, made []tree.Block) {
	s.gate.Lock()
	defer s.gate.Unlock()
	if z == nil || z != s.sealed {
		return
	}
	t := s.live
	t.held.addAll(z.set.held)
	for _, b := range made {
		// A step completes a chunk itself, so no Splice asks for an old one.
		if b.Ref.Kind != seal.KindData {
			t.held.add(b.Ref, b.Plaintext)
		}
	}
	t.heldCharge = t.held.charge()
	s.sealed = nil
	s.root = root
	t.list = newLetting(t, t.held.refs())
	s.tell()
}

// GiveBack puts the sealed set under the live set (§5).
//
// It does nothing for a z that is not the sealed set.
func (s *Sets) GiveBack(z *Sealed) {
	s.gate.Lock()
	defer s.gate.Unlock()
	if z == nil || z != s.sealed {
		return
	}
	t, old := s.live, z.set
	for n, below := range old.files {
		f := t.files[n]
		if f == nil {
			t.files[n] = below
			t.count(below, s.slot)
			continue
		}
		t.uncount(f, s.slot)
		f.putUnder(below, s.slot)
		t.count(f, s.slot)
	}
	maps.Copy(t.blocks, old.blocks)
	t.nodes.join(&old.nodes)

	// A block that the live set holds was asked for by one of its steps, so it is
	// needed. The judging begins anew, since the set has other changes now.
	var suspects map[block.Ref]struct{}
	if old.list != nil {
		suspects = old.list.suspects
		for r := range t.held.blocks {
			delete(suspects, r)
		}
	}
	t.held.addAll(old.held)
	t.heldCharge += old.heldCharge // what both held was charged there alone
	t.list = newLetting(t, suspects)
	s.sealed = nil
	s.tell()
}

// Move changes the stored root of a read-only mount. It returns ErrInvalid if a set has a change.
//
// It returns ErrInvalid also for a root that New refuses.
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

// Files is the changed files. It is made anew at each call.
func (z *Sealed) Files() []SealedFile {
	files := make([]SealedFile, 0, len(z.set.files))
	for _, n := range slices.Sorted(maps.Keys(z.set.files)) {
		f := z.set.files[n]
		e := tree.Edit{Keep: f.keep, Size: f.size, Chunks: make([]tree.Chunk, 0, f.chunks.len())}
		for slot, c := range f.chunks.ascend(0, math.MaxUint64) {
			e.Chunks = append(e.Chunks, tree.Chunk{Index: slot, Data: c.bytes()})
		}
		files = append(files, SealedFile{Number: n, Edit: e})
	}
	return files
}

// Records is the changed records, each object of Files too.
func (z *Sealed) Records() []SealedRecord {
	records := make([]SealedRecord, 0, len(z.set.files))
	for _, n := range slices.Sorted(maps.Keys(z.set.files)) {
		records = append(records, SealedRecord{Number: n})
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
