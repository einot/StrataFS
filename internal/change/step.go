package change

// How a step looks, and how it makes its change (§3).

import (
	"context"
	"errors"
	"maps"
	"slices"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// errCopied is the result of a read that came to an old chunk of which the Need has a
// good copy. It never leaves the package.
var errCopied = errors.New("the old chunk is copied already")

// maxBlock is the length of the largest block of metadata. A block whose length
// nothing says counts as this long (§8).
const maxBlock = 65536

// Need is what one call has got for its step. One goroutine uses it.
type Need struct {
	refs   []block.Ref
	blocks map[block.Ref][]byte // what the caller fetched, and no set holds
	copies map[spot]*copied
	charge int64
}

// NewNeed makes an empty Need.
func (s *Sets) NewNeed() *Need {
	return &Need{
		blocks: make(map[block.Ref][]byte),
		copies: make(map[spot]*copied),
	}
}

// Refs is the blocks to fetch now, of every kind, each once.
func (n *Need) Refs() []block.Ref {
	return n.refs
}

// Got hands over a block of Refs. The Need lets go of a data chunk when the next look has copied it. A
// nil plaintext is an empty block, and the Need keeps it as an empty slice that is not nil.
//
// It ignores a block that Refs does not name.
func (n *Need) Got(r block.Ref, plaintext []byte) {
	if slices.Contains(n.refs, r) {
		n.blocks[r] = notNil(plaintext)
	}
}

// Lost says that a block of Refs cannot be had. It returns nil if the step can go another way, as a
// creation that takes another number (§3). Else it returns err.
func (n *Need) Lost(r block.Ref, err error) error {
	return err
}

// Charge is the room that the step needs, by the last look. For each slot whose old bytes the step
// copies, it has the larger of two: the capacity of the new buffer, and that of the sealed buffer or
// the length of the old chunk that it copies (§8). A block of Refs is in it too.
func (n *Need) Charge() int64 {
	return n.charge
}

// Drop lets go of all blocks and buffers, and empties Refs. It keeps Charge as it was, until the next
// look. The Need can then be used again. After an Apply that succeeded it does nothing.
func (n *Need) Drop() {
	n.refs = nil
	clear(n.blocks)
	clear(n.copies)
}

// settle takes over what a run found out, and lets go of all that the run did not
// ask for. What a set holds goes too, since Charge does not count it.
func (n *Need) settle(r *run) {
	n.refs = r.lacked
	n.charge = r.charge
	for ref := range n.blocks {
		if _, ok := r.asked[ref]; !ok || r.sets.find(ref) != nil {
			delete(n.blocks, ref)
		}
	}
	used := make(map[spot]struct{})
	for number, f := range r.files {
		for _, sl := range f.order {
			if sl.copy != nil {
				used[spot{number: number, slot: sl.slot}] = struct{}{}
			}
		}
	}
	for at := range n.copies {
		if _, ok := used[at]; !ok {
			delete(n.copies, at)
		}
	}
}

// Look is a first look of §3. At most 8 calls compute at once. A call waits for its place before the
// gate, and not longer than ctx. room is the size of the room that the call has, and 0 if it has none.
// If nothing is missing and step returned an error, Look returns that. Else, if the step needs more
// than room, it returns ErrRoom. In both cases n has kept and made no buffer in this look. Else, if
// something is missing, it returns ErrAgain, whatever step returned.
func (s *Sets) Look(ctx context.Context, n *Need, room int64, step func(*Step) error) error {
	select {
	case s.places <- struct{}{}:
	default:
		select {
		case s.places <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	copies, err := s.firstLook(n, room, step)
	for _, c := range copies {
		c.make()
	}
	// Only now, since two slots can have the same old chunk.
	for _, c := range copies {
		if c.from == nil {
			delete(n.blocks, c.ref)
		}
	}
	return err
}

// firstLook is the part of Look that has a place and the gate. It gives both back,
// also after a panic in step. It returns the copies to make.
func (s *Sets) firstLook(n *Need, room int64, step func(*Step) error) ([]*copied, error) {
	defer func() { <-s.places }()
	s.gate.RLock()
	defer s.gate.RUnlock()

	r := s.newRun(n)
	stepErr := r.do(step)
	err := r.result(stepErr, len(r.lacked) > 0, room)
	n.settle(r)
	if !r.isJudged || err != nil && err != ErrAgain {
		return nil, err
	}
	return r.newCopies(), err
}

// Apply is the last look and the change. It returns ErrAgain, ErrRoom or the error of step, and has
// then changed nothing. Else it returns the number of the set to wait for: the live one if step
// changed something, else that of Newest.
func (s *Sets) Apply(n *Need, r Room, step func(*Step) error) (set uint64, err error) {
	s.gate.Lock()
	defer s.gate.Unlock()

	last := s.newRun(n)
	stepErr := last.do(step)
	if err := last.result(stepErr, len(last.lacked) > 0 || last.lacksCopy, r.Size()); err != nil {
		n.settle(last)
		return 0, err
	}

	// From here on nothing can fail.
	set = s.newest()
	if len(last.blocks) > 0 {
		last.change()
		set = s.live.number
		s.toldLive, s.toldSealed = s.charges()
		r.Spend(s.toldLive, s.toldSealed)
	}
	n.Drop()
	n.charge = last.charge
	return set, nil
}

// run is one run of a step. It writes to nothing but itself until change.
type run struct {
	sets    *Sets
	need    *Need
	records *inode.File // over the blocks that somebody holds
	trees   *tree.Trees // the same, for the data of files

	files map[inode.Number]*stepFile // each object that the step has looked up

	asked   map[block.Ref]struct{} // the old blocks that the step needs, held or not
	lacked  []block.Ref            // those that nobody holds, each once
	claimed map[block.Ref]int64    // the lengths of these, as far as a parent says

	// found is the old chunk that the last read came to, and copy is what the Need has
	// for the slot of that read. locate sets and reads them.
	found block.Ref
	copy  *copied

	// What judge finds out.
	blocks    []uint64 // of the inode file, with a record that the step changes, ascending
	isJudged  bool
	lacksCopy bool // a copy that Apply needs is not there

	charge int64
}

func (s *Sets) newRun(n *Need) *run {
	return &run{
		sets:    s,
		need:    n,
		files:   make(map[inode.Number]*stepFile),
		asked:   make(map[block.Ref]struct{}),
		claimed: make(map[block.Ref]int64),
	}
}

// do runs step, and works out what it needs. The error is that of step, or of what
// it wants to change.
func (r *run) do(step func(*Step) error) error {
	var err error
	if r.records, err = inode.NewFile(heldOnly(r.fetch), r.sets.codec); err != nil {
		return err
	}
	if r.trees, err = tree.New(heldOnly(r.fetch), r.sets.layout); err != nil {
		return err
	}
	st := &Step{run: r}
	defer func() { st.run = nil }()
	err = step(st)
	// A step that lacked a block has not said all that it changes. A part of it could
	// need a block that the whole does not.
	if err == nil && len(r.lacked) == 0 {
		err = r.judge()
	}
	r.measure()
	r.charge = r.sum()
	return err
}

// result is what a look returns, in the order of §3.
func (r *run) result(stepErr error, isMissing bool, room int64) error {
	switch {
	case stepErr != nil && !isMissing:
		return stepErr
	case r.charge > room:
		return ErrRoom
	case isMissing:
		return ErrAgain
	}
	return nil
}

// peek returns an old block that a set or the Need has, or nil.
func (r *run) peek(ref block.Ref) []byte {
	if plaintext := r.sets.find(ref); plaintext != nil {
		return plaintext
	}
	return r.need.blocks[ref]
}

// held is the tree.Held of the run.
func (r *run) held(ref block.Ref) ([]byte, bool) {
	r.asked[ref] = struct{}{}
	return r.peek(ref), false
}

// lack notes a block that the caller has to fetch.
func (r *run) lack(ref block.Ref) {
	if !slices.Contains(r.lacked, ref) {
		r.lacked = append(r.lacked, ref)
	}
}

// fetch gives the reads of tree and inode the blocks that somebody holds, and notes
// the others.
func (r *run) fetch(ref block.Ref) ([]byte, error) {
	if ref.Kind == seal.KindData {
		r.found = ref
		if r.copy != nil && r.copy.ref == ref {
			return nil, errCopied
		}
	}
	plaintext, _ := r.held(ref)
	if plaintext == nil {
		r.lack(ref)
		return nil, errLacked
	}
	return plaintext, nil
}

// judge works out what the changes need, for each file and for the inode file. After
// a nil error, something can be lacked all the same.
func (r *run) judge() error {
	var blocks []uint64
	for _, n := range slices.Sorted(maps.Keys(r.files)) {
		f := r.files[n]
		if err := r.planFile(f); err != nil {
			return err
		}
		if index := blockOf(n); f.isChanged && (len(blocks) == 0 || blocks[len(blocks)-1] != index) {
			blocks = append(blocks, index)
		}
	}
	if len(blocks) > 0 {
		refs, err := r.sets.missingRecords(blocks, r.held)
		if err != nil {
			return err
		}
		for _, ref := range refs {
			r.lack(ref)
		}
	}
	r.blocks = blocks
	r.isJudged = true
	return nil
}

// measure finds the lengths of the lacked blocks. Only the entry of a parent says one,
// so it goes down each tree over the nodes that the step asked for.
func (r *run) measure() {
	if len(r.lacked) == 0 {
		return
	}
	r.measureTree(tree.InodeFileLayout(), r.sets.root.Tree)
	for _, f := range r.files {
		r.measureTree(r.sets.layout, f.record.Tree)
	}
}

func (r *run) measureTree(l tree.Layout, root tree.Root) {
	if root.Depth == 0 {
		return
	}
	ref := block.Ref{Kind: seal.KindIndirect, Name: root.Name}
	want := tree.Expect{Level: int(root.Depth) - 1, Span: root.Size, Last: true, Top: true}
	r.measureNode(l, ref, want, maxBlock)
}

// measureNode notes the length of the node if it is lacked, and else goes on below
// it. length is what is known of its length.
func (r *run) measureNode(l tree.Layout, ref block.Ref, want tree.Expect, length int64) {
	if _, ok := r.asked[ref]; !ok {
		return
	}
	plaintext := r.peek(ref)
	if plaintext == nil {
		// One block can have two places.
		r.claimed[ref] = max(r.claimed[ref], length)
		return
	}
	if want.Level == 0 {
		return // the leaves of the inode file all have one length
	}
	node, err := l.DecodeNode(plaintext, want)
	if err != nil {
		return // the step has this error already
	}
	for i := range node.Len() {
		e := node.Entry(i)
		if e.Hole() {
			continue
		}
		size := int64(50) // of an entry (ADR 0064 §1)
		if want.Level == 1 {
			size = 40
		}
		r.measureNode(l, block.Ref{Kind: seal.KindIndirect, Name: e.Name}, tree.Expect{
			Level: want.Level - 1,
			Span:  e.Span,
			Last:  want.Last && i == node.Len()-1,
			Child: e.Child,
		}, 16+size*int64(e.Child.Entries))
	}
}

// sum is Need.Charge (§8). It counts no change of a step that was not judged.
func (r *run) sum() int64 {
	var sum int64
	for ref := range r.asked {
		// An old chunk is in the row of its slot.
		if ref.Kind == seal.KindData || r.sets.find(ref) != nil {
			continue
		}
		if plaintext := r.need.blocks[ref]; plaintext != nil {
			sum += heldCharge(plaintext)
			continue
		}
		length, ok := r.claimed[ref]
		if !ok {
			length = maxBlock
		}
		sum += length + kib
	}
	if !r.isJudged {
		// A judgement that failed can still have found an old chunk to fetch.
		for _, ref := range r.lacked {
			if ref.Kind == seal.KindData {
				sum += int64(r.sets.slot) + kib
			}
		}
		return sum
	}

	for _, f := range r.files {
		if !f.isChanged {
			continue
		}
		nodes := &newNodes{}
		if f.live != nil {
			nodes = &f.live.nodes
		} else {
			sum += kib
		}
		for _, sl := range f.order {
			sum += sl.charge(f.slot)
		}
		sum += addedNodes(nodes, f.places, slotCount(f.base, f.slot), slotCount(f.size, f.slot))
	}
	live := r.sets.live
	for _, index := range r.blocks {
		if _, ok := live.blocks[index]; !ok {
			sum += inodeBlock + kib
		}
	}
	if len(r.blocks) > 0 {
		slots := r.sets.inodeSlots()
		sum += addedNodes(&live.nodes, r.blocks, slots, slots)
	}
	return sum
}

// addedNodes is what the places add to the charge of the nodes, if the tree goes from
// before to after slots. A tree that gets smaller does not lower it.
func addedNodes(nodes *newNodes, places []uint64, before, after uint64) int64 {
	now := nodes.charge(after)
	return nodes.with(places, after) - now + max(now-nodes.charge(before), 0)
}

// change makes the change in the live set. The gate is held exclusively, the step was
// judged, and nothing is missing.
func (r *run) change() {
	s := r.sets
	// The blocks come first: what the live set holds is needed from this step on.
	for ref := range r.asked {
		if ref.Kind != seal.KindData {
			s.hold(ref, r.peek(ref))
		}
	}
	for _, f := range r.files {
		if f.isChanged {
			r.changeFile(f)
		}
	}
	for _, index := range r.blocks {
		s.live.blocks[index] = struct{}{}
		s.live.nodes.add(index)
	}
	s.counter++
}

// Step is what one run of a step can do. It is good only during that run.
type Step struct {
	run *run // nil after the run
}

// Object is an object with the changes of both sets. Tree and Dir of its Record are zero, since no
// set holds a root (§1).
type Object struct {
	Record     inode.Record
	Size, Used uint64
	Count      uint32 // the names in a directory
}

// Object is false for a number whose record is free.
func (s *Step) Object(n inode.Number) (Object, bool, error) {
	f, ok, err := s.object(n)
	if err != nil || !ok {
		return Object{}, false, err
	}
	o := Object{Record: f.record, Size: f.size, Used: f.used()}
	if f.record.Type == vfs.TypeDir {
		o.Size, o.Used = f.record.Dir.Size, f.record.Dir.Size
		o.Count = f.record.Dir.Count
	}
	o.Record.Tree, o.Record.Dir = tree.Root{}, dir.Root{}
	return o, true, nil
}

// Counter is the value of the counter of change that all records of this step take.
func (s *Step) Counter() uint64 {
	if s.run == nil {
		return 0
	}
	return s.run.sets.counter + 1
}

// object returns the notes of the run on an object, and false if its record is free.
func (s *Step) object(n inode.Number) (*stepFile, bool, error) {
	r := s.run
	if r == nil || n == 0 || n > inode.MaxNumber {
		return nil, false, ErrInvalid
	}
	if f := r.files[n]; f != nil {
		return f, true, nil
	}
	record, isUsed, err := r.sets.readRecord(r.records, n)
	if err == errLacked {
		return nil, false, ErrAgain
	}
	if err != nil || !isUsed {
		return nil, false, err
	}
	f := r.sets.newStepFile(n, record)
	r.files[n] = f
	return f, true, nil
}
