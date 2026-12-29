package change

// The objects of the sets, and the steps that make, change and free their records.
// inode.Codec judges each record, so there is no rule for one here.
//
// Exemption E26 (docs/adr/exemptions.md) covers object.wasSealed: it is no
// internal/fsm table.
//
// Spec: docs/adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md §6, §7;
// docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §1, §3, §5, §13

import (
	"context"
	"errors"
	"slices"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// object is what one set has of an object. An entry stays until its set is stored,
// also if the set made the object and freed it again: a call can wait for the set.
type object struct {
	// isNew says that the object is not in what lies below the set. Then nothing below
	// the set belongs to it.
	isNew bool

	// isFree says that the set freed it, and freedFrom is the directory that it was
	// in. Then the entry has no attributes, no data and no names.
	isFree    bool
	freedFrom inode.Number

	hasRecord bool
	record    inode.Record // Tree and Dir are zero

	// data is nil if the set has not changed the data. A new file or symlink always has
	// one.
	data *file

	// names are the changed names of a directory. If they come back to what lies below
	// the set, none is left, and the entry stays.
	names names

	// wasSealed is the mark "once sealed" of E26: a point that failed had the object as
	// a new one, and an attempt of that point can still land. So its number is not used
	// again before the set with this entry is stored.
	wasSealed bool
}

// charge is what the object is charged, but for its held blocks and its record (§8).
func (o *object) charge(slot uint64) int64 {
	sum := int64(recordCharge)
	if o.data != nil {
		sum += o.data.charge(slot)
	}
	if o.names.len() > 0 {
		sum += kib + o.names.charge()
	}
	return sum
}

// putUnder puts what a sealed set has of an object under o, which is in the live set
// (§5).
func (o *object) putUnder(below *object, slot uint64) {
	o.wasSealed = o.wasSealed || below.isOnceSealed()
	if o.isNew {
		return // nothing below belongs to it
	}
	o.isNew = below.isNew
	if o.isFree {
		return
	}
	if !o.hasRecord {
		o.hasRecord, o.record = below.hasRecord, below.record
	}
	switch {
	case o.data == nil:
		o.data = below.data
	case below.data != nil:
		o.data.putUnder(below.data, slot)
	}
	o.names.putUnder(&below.names)
}

// isOnceSealed is what wasSealed must be after a giving back of the set that has o.
func (o *object) isOnceSealed() bool {
	return o.wasSealed || o.isNew && !o.isFree
}

// entriesOf returns what the two sets have of an object, and nil for one that has
// nothing.
func (s *Sets) entriesOf(n inode.Number) (live, sealed *object) {
	if s.sealed != nil {
		sealed = s.sealed.set.objects[n]
	}
	return s.live.objects[n], sealed
}

// dataOf returns the data that the two sets have of an object, without what a later
// change hides.
func (s *Sets) dataOf(n inode.Number) (live, sealed *file) {
	top, below := s.entriesOf(n)
	if top != nil {
		live = top.data
	}
	if below != nil && (top == nil || !top.isNew && !top.isFree) {
		sealed = below.data
	}
	return live, sealed
}

// isUsed reports whether n is an object with the changes of both sets. stored is its
// record in the stored root. A damaged record counts as a used one.
func (s *Sets) isUsed(n inode.Number, stored *inode.Raw) bool {
	live, sealed := s.entriesOf(n)
	switch {
	case live != nil:
		return !live.isFree
	case sealed != nil:
		return !sealed.isFree
	}
	return *stored != inode.Raw{}
}

// canGive reports whether a creation can get n (§13), as far as the stored root and
// the sets say. That a running call holds n, or that n is avoided, is not looked at:
// numbers calls this under its own lock.
func (s *Sets) canGive(n inode.Number, stored *inode.Raw) bool {
	if s.isUsed(n, stored) || *stored != (inode.Raw{}) {
		return false
	}
	live, sealed := s.entriesOf(n)
	if sealed != nil && sealed.isNew {
		return false
	}
	return live == nil || !live.isNew || !live.wasSealed
}

// withSize is r with a tree of size bytes that breaks no rule, and with the root of
// an empty directory.
func withSize(r inode.Record, size uint64) inode.Record {
	r.Tree, r.Dir = tree.Root{}, dir.Root{}
	if r.Type == vfs.TypeDir {
		return r
	}
	r.Tree.Size = size
	if size <= tree.InlineSize {
		r.Tree.Used = size
	}
	return r
}

// standInSize is the size at which a record is judged while its real size can still
// change in the step. No symlink is empty, and only an empty file has a verifier.
func standInSize(t vfs.FileType) uint64 {
	if t == vfs.TypeLnk {
		return 1
	}
	return 0
}

// judgeRecord asks the Codec whether r can be the record of n if the object has size
// bytes. before is the record that it replaces, or nil. A record that is refused gives
// ErrInvalid.
func (s *Sets) judgeRecord(n inode.Number, before *inode.Record, r inode.Record, size uint64) error {
	var raw inode.Raw
	var err error
	if before == nil {
		_, err = s.codec.Allocate(n, &raw, withSize(r, size))
	} else if raw, err = s.codec.Allocate(n, &raw, withSize(*before, size)); err == nil {
		_, err = s.codec.Change(n, &raw, withSize(r, size))
	}
	if err != nil {
		return ErrInvalid
	}
	return nil
}

// stepObject is an object that a run has looked up, with the changes of the run.
type stepObject struct {
	number inode.Number
	entry  *object // that of the live set, or nil

	isThere bool         // its record is in use now
	record  inode.Record // the newest attributes. Tree and Dir are zero
	root    tree.Root    // of the stored data. Zero for a new object
	dir     dir.Root     // of the stored names. Zero for a new object

	// isChanged says that a call of the step changed the object. Each call is judged for
	// itself, so it stays true if a later call takes the change back (§13).
	isChanged bool

	isMade      bool // by this step
	isFreed     bool // by this step
	freedFrom   inode.Number
	hasRecord   bool // the step set the attributes
	changesData bool // the live set gets data for it

	// The data. live and sealed are what the sets have of it, or nil.
	live, sealed *file
	slot         uint64 // the length of a slot
	base         uint64 // the size before the step
	size         uint64 // the size now
	low          uint64 // the lowest size in the step, base included
	slots        map[uint64]*stepSlot

	// What planFile finds out.
	order  []*stepSlot // slots, ascending
	places []uint64    // the slots that can make new nodes (§8), ascending

	// The names of a directory. liveNames and sealedNames are what the sets have of them,
	// and are never nil.
	liveNames, sealedNames *names
	bytes, count           int64                  // of the entries now. A changed bucket can make them wrong
	names                  map[uint64]*dir.Change // by cookie: what the step touched, with the entry before it
	groups                 map[uint64][]dir.Entry // by hash: the entries now, for each hash that was looked up

	// What planNames finds out.
	changes []dir.Change // names, ascending
	splits  []dir.Splits // one for each of changes, once nothing is lacked
}

// newStepObject is an object with the changes of both sets, and none of the step.
// stored is its record in the stored root, if isStored is true.
func (s *Sets) newStepObject(n inode.Number, stored inode.Record, isStored bool) *stepObject {
	live, sealed := s.entriesOf(n)
	o := &stepObject{
		number:  n,
		entry:   live,
		isThere: isStored,
		record:  stored,
		slot:    s.slot,
		slots:   make(map[uint64]*stepSlot),
	}
	isNew := false
	for _, e := range []*object{sealed, live} {
		if e == nil {
			continue
		}
		o.isThere = !e.isFree
		isNew = isNew || e.isNew
		if e.hasRecord {
			o.record = e.record
		}
	}
	if !isNew {
		o.root, o.dir = stored.Tree, stored.Dir
	}
	o.record.Tree, o.record.Dir = tree.Root{}, dir.Root{}

	o.live, o.sealed = s.dataOf(n)
	switch {
	case o.live != nil:
		o.base = o.live.size
	case o.sealed != nil:
		o.base = o.sealed.size
	default:
		o.base = o.root.Size
	}
	o.size, o.low = o.base, o.base

	o.liveNames, o.sealedNames = s.namesOf(n)
	sums := o.setSums(dir.Whole())
	o.bytes, o.count = int64(o.dir.Size)+sums.Bytes, int64(o.dir.Count)+sums.Count
	return o
}

// object returns the notes of the run on an object, also if its record is free.
func (s *Step) object(n inode.Number) (*stepObject, error) {
	r := s.run
	if r == nil || n == 0 || n > inode.MaxNumber {
		return nil, ErrInvalid
	}
	if o := r.objects[n]; o != nil {
		return o, nil
	}
	record, isStored, err := r.sets.readRecord(r.records, n)
	if err == errLacked {
		return nil, ErrAgain
	}
	if err != nil {
		return nil, err
	}
	o := r.sets.newStepObject(n, record, isStored)
	r.objects[n] = o
	return o, nil
}

// used is object for one whose record must be in use.
func (s *Step) used(n inode.Number) (*stepObject, error) {
	o, err := s.object(n)
	if err != nil {
		return nil, err
	}
	if !o.isThere {
		return nil, ErrInvalid
	}
	return o, nil
}

// Object is an object with the changes of both sets. Tree and Dir of its Record are zero, since no
// set holds a root (§1).
type Object struct {
	Record     inode.Record
	Size, Used uint64
	Count      uint32 // the names in a directory
}

// Object is false for a number whose record is free.
//
// If a Lookup of the same run gave an entry with that number, this does what Avoid does,
// unless the run itself freed the object.
func (s *Step) Object(n inode.Number) (Object, bool, error) {
	o, err := s.object(n)
	if err != nil {
		return Object{}, false, err
	}
	if !o.isThere {
		if _, ok := s.run.named[n]; ok && !o.isFreed {
			s.run.sets.avoid(n)
		}
		return Object{}, false, nil
	}
	if o.record.Type == vfs.TypeDir {
		size, count := o.newestSums()
		return Object{Record: o.record, Size: size, Used: size, Count: count}, true, nil
	}
	return Object{Record: o.record, Size: o.size, Used: o.used()}, true, nil
}

// SetRecord changes the attributes. It ignores Tree and Dir.
//
// It is always a change, also with the values that are there. A record that Codec refuses is ErrInvalid.
// That goes for one that does not fit the size at the end of the step too, but then Look and Apply say so.
//
// A directory n gets another Parent only if IsBelow(r.Parent, n) has given false in this run. Else it is
// ErrInvalid. The caller sees to it that each directory but the root has a name in its Parent after each
// step. Then no move can make a loop, and Free refuses a directory that is the Parent of another one.
//
// TLA+: docs/tla/TreeData.tla Chmod
func (s *Step) SetRecord(n inode.Number, r inode.Record) error {
	o, err := s.used(n)
	if err != nil {
		return err
	}
	if err := s.run.sets.judgeRecord(n, &o.record, r, standInSize(o.record.Type)); err != nil {
		return err
	}
	if o.record.Type == vfs.TypeDir && r.Parent != o.record.Parent {
		if !s.run.isNotBelow || s.run.pair != (pair{d: r.Parent, top: n}) {
			return ErrInvalid
		}
		s.run.isMove = true
	}
	r.Tree, r.Dir = tree.Root{}, dir.Root{}
	o.record, o.hasRecord, o.isChanged = r, true, true
	return nil
}

// Create gives a new object near directory d its number. All runs of one step get the same one, until
// Lost or Drop gives it up. So a step uses only the number that its own run got.
//
// A run can call it once. Each further call gives ErrInvalid, also if the first one was
// refused. The new object has no data and no names, and Create ignores Tree and Dir.
// If no number is left, the error is inode.ErrFull or inode.ErrNoGrowth.
//
// Create does not check that the Parent of a new directory is in use. The caller links the directory there
// in the same step (SetRecord says why).
//
// TLA+: docs/tla/TreeData.tla Create
func (s *Step) Create(d inode.Number, r inode.Record) (inode.Number, error) {
	run := s.run
	isFirst := run != nil && !run.hasCreate
	if isFirst {
		run.hasCreate, run.near = true, d
	}
	in, err := s.used(d)
	if err != nil {
		return 0, err
	}
	if in.record.Type != vfs.TypeDir || !isFirst {
		return 0, ErrInvalid
	}
	// Other rules hold for the root directory and for a directory that is its own
	// parent, so the number that stands in is neither.
	standIn := inode.Root + 1
	if r.Parent == standIn {
		standIn++
	}
	if err := run.sets.judgeRecord(standIn, nil, r, standInSize(r.Type)); err != nil {
		return 0, err
	}
	n, err := run.takeNumber(d)
	if err != nil {
		return 0, err
	}
	run.created = n

	r.Tree, r.Dir = tree.Root{}, dir.Root{}
	entry, _ := run.sets.entriesOf(n)
	run.objects[n] = &stepObject{
		number:      n,
		entry:       entry,
		isThere:     true,
		record:      r,
		isChanged:   true,
		isMade:      true,
		hasRecord:   true,
		changesData: r.Type != vfs.TypeDir,
		slot:        run.sets.slot,
		slots:       make(map[uint64]*stepSlot),
		liveNames:   &noNames,
		sealedNames: &noNames,
	}
	return n, nil
}

// Free makes a record free, and drops the data of the object. d is the directory that it was in.
//
// The root directory and a directory that has a name now give ErrInvalid. The changes
// that the live set keeps of the names go too.
func (s *Step) Free(n, d inode.Number) error {
	o, err := s.used(n)
	if err != nil {
		return err
	}
	if d == 0 || d > inode.MaxNumber || o.count > 0 {
		return ErrInvalid
	}
	r := s.run
	raw, err := r.sets.codec.Allocate(n, new(inode.Raw), withSize(o.record, standInSize(o.record.Type)))
	if err != nil {
		return ErrInvalid
	}
	if _, err := r.sets.codec.Release(n, &raw); err != nil {
		return ErrInvalid
	}

	// End gives the number back to a placer that knows its block (ADR 0065 §7).
	why := forChange
	if o.isMade {
		why = forNumber
	}
	r.teach(blockOf(n), why)

	o.isThere, o.isFreed, o.freedFrom, o.isChanged = false, true, d, true
	o.record, o.hasRecord = inode.Record{}, false
	clear(o.slots)
	return nil
}

// changeObject makes the change of one object in the live set.
func (r *run) changeObject(o *stepObject) {
	t := r.sets.live
	// This comes first: the change can write in the data that the set has.
	before, after := uint64(0), uint64(0)
	if !o.isMade {
		before = r.sets.usedNow(o)
	}
	to := o.entry
	if to != nil {
		t.uncount(to, o.slot)
	}
	if to == nil || o.isMade {
		to = &object{isNew: o.isMade}
		t.objects[o.number] = to
	}
	if o.isMade {
		t.madeEnd = max(t.madeEnd, blockOf(o.number)+1)
	}
	if o.isFreed {
		to.isFree, to.freedFrom = true, o.freedFrom
		to.hasRecord, to.record, to.data, to.names = false, inode.Record{}, nil, names{}
	} else {
		if o.hasRecord {
			to.hasRecord, to.record = true, o.record
		}
		if o.changesData {
			to.data = r.changeFile(o)
		}
		if len(o.changes) > 0 {
			to.names.apply(o.changes, o.splits)
		}
	}
	t.count(to, o.slot)
	if !o.isFreed {
		// Not o.used(), which can count a chunk with the length that it had before.
		after = r.sets.usedNow(o)
	}
	t.tally.note(o, before, after)
}

// teach tells the placer which numbers of a block of the inode file are free. The run
// has read a record of that block for the same purpose.
func (r *run) teach(index uint64, why purpose) {
	s := r.sets
	defer r.asks(why)()
	s.numbers.learn(index, func() inode.Mask {
		// This runs under the lock of numbers, so it calls no method of numbers.
		var free inode.Mask
		b, err := r.records.ReadBlock(context.Background(), s.root, index)
		if err != nil {
			return free // it cannot be, and then nothing is offered
		}
		for i := range b {
			if s.canGive(inode.Number(index*inode.PerBlock)+inode.Number(i), &b[i]) {
				free[i/64] |= 1 << (i % 64)
			}
		}
		return free
	})
	if index+1 == s.storedSlots() {
		s.isHintSettled.Store(true)
	}
}

// askHint teaches the placer the last block of the stored inode file, if nobody did or
// tried that since the start. It is false while the run lacks a block for that. An
// error of the hint is nobody's error, and ends it.
func (r *run) askHint() bool {
	s := r.sets
	if s.isHintSettled.Load() {
		return true
	}
	if slots := s.storedSlots(); slots > 0 {
		if err := r.readHint(slots - 1); err == errLacked {
			return false
		}
	}
	s.isHintSettled.Store(true)
	r.unask(forHint) // neither the Need nor a set keeps it
	return true
}

func (r *run) readHint(index uint64) error {
	defer r.asks(forHint)()
	_, err := r.records.Read(context.Background(), r.sets.root, inode.Number(index*inode.PerBlock))
	if err == nil {
		r.teach(index, forHint)
	}
	return err
}

// takeNumber returns the number that the Need has for a new object in d, or takes one.
// It checks in each run that the number is still free. The run has read the record of
// d.
//
// TLA+: docs/tla/ConsistencyPoint.tla Look
func (r *run) takeNumber(d inode.Number) (inode.Number, error) {
	s, need := r.sets, r.need
	r.teach(blockOf(d), forChange)
	// Without the hint the number would come from a new block, and the hint would be too
	// late.
	if !r.askHint() {
		return 0, ErrAgain
	}
	if need.near != d {
		need.undo()
	}
	// This ends: each number that is given up is used, or its place is forgotten.
	for {
		if need.number == 0 {
			n, err := s.numbers.take(d)
			if err != nil {
				return 0, err
			}
			need.number, need.near = n, d
		}
		n := need.number
		canGive := !s.numbers.isAvoided(n)
		isLost := false
		if canGive {
			stored, err := r.wayTo(n, d)
			if err == errLacked {
				return 0, ErrAgain
			}
			if err != nil {
				if err := r.lose(err); err != nil {
					return 0, err
				}
				isLost = true
			}
			canGive = !isLost && s.canGive(n, &stored)
		}
		if canGive {
			return n, nil
		}
		if !isLost {
			// An undo would offer the same number again at once.
			s.numbers.use(n)
			need.number = 0
			r.unask(forNumber)
		}
		if r.isLast {
			r.isAgain = true
			return 0, ErrAgain
		}
	}
}

// wayTo returns the stored record of n, after it has asked for all old blocks that a
// new object with this number needs. Past the end of the file these are the way to the
// end. It returns errLacked if one is not here.
func (r *run) wayTo(n, d inode.Number) (inode.Raw, error) {
	defer r.asks(forNumber)()
	s := r.sets
	// The run has the block of d, and judges the change of that at its end.
	if index := blockOf(n); index != blockOf(d) {
		isLacked, err := r.needRecords([]uint64{index}, max(s.slotsOf(s.live), index+1))
		if err != nil {
			return inode.Raw{}, err
		}
		if isLacked {
			return inode.Raw{}, errLacked
		}
	}
	return r.records.Read(context.Background(), s.root, n)
}

// lose gives up the number of the Need, since err says that a held block on its way
// breaks a rule. If another record of the step needs that block too, it returns the
// error, and the number stays.
func (r *run) lose(err error) error {
	s := r.sets
	blocks := []uint64{blockOf(r.near)}
	for n, o := range r.objects {
		if o.isChanged && n != r.created {
			blocks = append(blocks, blockOf(n))
		}
	}
	slices.Sort(blocks)
	quiet := func(ref block.Ref) ([]byte, bool) { return r.peek(ref), false }
	if _, err := s.missingRecords(slices.Compact(blocks), s.slotsOf(s.live), r.zeros, quiet); err != nil {
		return err
	}

	r.measureInodes()
	var broken *tree.MalformedError
	var ref block.Ref
	if errors.As(err, &broken) {
		ref = broken.Ref
	}
	l := r.placeOf(ref)
	if ref == (block.Ref{}) {
		// An error that names no node can be about any of them.
		l.place = tree.Run{End: s.storedSlots()}
	}
	s.forget(l)
	r.need.undo()
	r.unask(forNumber)
	return nil
}

// lostPlace is a place in which no number can be given out.
type lostPlace struct {
	place  tree.Run // the blocks under what is lost
	number uint64   // the block of the number. A node beside its way can be lost too
	isPast bool     // the number lies past the end, so what is lost is the way to the end
}

// placeOf says what is gone if ref is lost, which only the number of the Need needs.
// measureInodes must have run. An old block of the inode file is that of the number.
func (r *run) placeOf(ref block.Ref) lostPlace {
	index := blockOf(r.need.number)
	l := lostPlace{
		place:  tree.Run{First: index, End: index + 1},
		number: index,
		isPast: index >= r.sets.storedSlots(),
	}
	if place, ok := r.spans[ref]; ok {
		l.place = place
	}
	return l
}

// forget makes the placer forget a place. That comes before the number goes back: else
// the placer would offer it again. The gate must be held.
func (s *Sets) forget(l lostPlace) {
	s.numbers.forget(l.place.First, l.place.End)
	s.numbers.forget(l.number, l.number+1)
	if l.isPast {
		s.numbers.noGrowth(inode.Number(s.storedSlots() * inode.PerBlock))
		s.isHintSettled.Store(true)
	}
}

// Avoid says that a name was found whose record n is free. No creation gets n until a restart
// (ADR 0066 §14).
//
// It does nothing for a number that no object can have.
func (s *Sets) Avoid(n inode.Number) {
	if n == 0 || n > inode.MaxNumber {
		return
	}
	s.gate.RLock()
	defer s.gate.RUnlock()
	s.avoid(n)
}

// avoid is Avoid for a holder of the gate, and for a number that an object can have.
func (s *Sets) avoid(n inode.Number) {
	s.numbers.avoid(n, inode.Number(s.slotsOf(s.live)*inode.PerBlock))
	// Nobody avoids 0 by itself. So this says that the list was full, and then the placer
	// learns no block any more.
	if s.numbers.isAvoided(0) {
		s.isHintSettled.Store(true)
	}
}
