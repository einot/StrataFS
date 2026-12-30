package change

// How a step looks, and how it makes its change (§3).

import (
	"context"
	"errors"
	"slices"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
)

// errCopied is the result of a read that came to an old chunk of which the Need has a
// good copy. It never leaves the package.
var errCopied = errors.New("the old chunk is copied already")

// maxBlock is the length of the largest block of metadata. A block whose length
// nothing says counts as this long (§8).
const maxBlock = 65536

// purpose says what a run needs an old block for. A block can have several.
type purpose uint8

const (
	forChange purpose = 1 << iota // a look-up, or what the point makes anew
	forNumber                     // the number of a creation. Another number does not need it
	forHint                       // to teach the placer the last block. A creation can do without
	forWalk                       // the way to an ancestor that IsBelow has reached. The change does not need it
)

// Need is what one call has got for its step. One goroutine uses it.
type Need struct {
	sets   *Sets
	refs   []block.Ref
	wants  map[block.Ref]want   // one for each of refs
	blocks map[block.Ref][]byte // what the caller fetched, and no set holds
	copies map[spot]*copied
	charge int64

	// judged are the old blocks of directories that a dir.Missing of this call found
	// sound, held by a set or not. So Apply does not hash each name of a leaf once more.
	judged map[block.Ref]struct{}

	// number is the inode number that the call holds for a new object in near, or 0.
	number, near inode.Number

	// walk is how far IsBelow has come. It holds no block, so Drop leaves it.
	walk walk
}

// want says what a block of Refs is for.
type want struct {
	why  purpose
	lost lostPlace // for forNumber alone
}

// NewNeed makes an empty Need.
func (s *Sets) NewNeed() *Need {
	return &Need{
		sets:   s,
		wants:  make(map[block.Ref]want),
		blocks: make(map[block.Ref][]byte),
		copies: make(map[spot]*copied),
		judged: make(map[block.Ref]struct{}),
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
		delete(n.judged, r)
	}
}

// Lost says that a block of Refs cannot be had. It returns nil if the step can go another way, as a
// creation that takes another number (§3). Else it returns err. No step can go around a block that
// IsBelow needs.
//
// It takes the gate, so nothing that holds it may call this.
func (n *Need) Lost(r block.Ref, err error) error {
	w, ok := n.wants[r]
	switch {
	case !ok:
		return err
	case w.why == forHint:
		n.sets.isHintSettled.Store(true)
		return nil
	case w.why != forNumber || !isLoss(err):
		return err
	}
	n.sets.gate.RLock()
	defer n.sets.gate.RUnlock()
	n.sets.forget(w.lost)
	n.undo()
	return nil
}

// isLoss reports whether err says that a block is gone or cannot be used. A failure of
// the store says nothing about the block.
func isLoss(err error) bool {
	return errors.Is(err, block.ErrMissing) || errors.Is(err, block.ErrDamaged) ||
		errors.Is(err, tree.ErrMalformed) || errors.Is(err, seal.ErrNewer)
}

// undo gives the number back, if the Need has one.
func (n *Need) undo() {
	if n.number != 0 {
		n.sets.numbers.undo(n.number, n.near)
		n.number = 0
	}
}

// Charge is the room that the step needs, by the last look. While a walk of IsBelow has not ended, it has
// at least 195 KiB for new blocks, beside the old blocks that the change needs (§8). For each slot whose
// old bytes the step copies, it has the larger of two: the capacity of the new buffer, and that of the
// sealed buffer or the length of the old chunk that it copies (§8). A block of Refs is in it too, unless
// only the walk needs it: the 195 KiB cover the way to one ancestor.
func (n *Need) Charge() int64 {
	return n.charge
}

// Drop lets go of all blocks and buffers, empties Refs, and gives an unused inode number back, so that a
// later look can give another one. It keeps Charge as it was, until the next look, and what IsBelow has
// noted of its walk. The Need can then be used again. After an Apply that succeeded it does nothing.
func (n *Need) Drop() {
	n.refs = nil
	clear(n.wants)
	clear(n.blocks)
	clear(n.copies)
	clear(n.judged)
	n.undo()
}

// settle takes over what a run found out, and lets go of all that the run did not
// ask for. What a set holds goes too, since Charge does not count it.
func (n *Need) settle(r *run) {
	n.refs = r.lacked
	n.charge = r.charge
	if r.asksWalk {
		n.walk = r.walk
	}
	clear(n.wants)
	for _, ref := range r.lacked {
		w := want{why: r.asked[ref]}
		if w.why == forNumber {
			w.lost = r.placeOf(ref)
		}
		n.wants[ref] = w
	}
	if n.near != r.near {
		n.undo()
	}
	for ref := range n.blocks {
		if _, ok := r.asked[ref]; !ok || r.sets.find(ref) != nil {
			delete(n.blocks, ref)
		}
	}
	for ref := range n.judged {
		if _, ok := r.asked[ref]; !ok {
			delete(n.judged, ref)
		}
	}
	used := make(map[spot]struct{})
	for number, o := range r.objects {
		for _, sl := range o.order {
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
//
// TLA+: docs/tla/ConsistencyPoint.tla Look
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
	if r.isAgain {
		// The step has used a number that was given up at its end. So it runs once more,
		// with another one. If that has the same fate, the caller looks again. The Need has
		// nothing of the walk of the first run, so the second one walks the same way.
		r = s.newRun(n)
		stepErr = r.do(step)
	}
	err := r.result(stepErr, len(r.lacked) > 0 || r.lacksAnswer || r.isAgain, room)
	n.settle(r)
	if !r.isJudged || err != nil && err != ErrAgain {
		return nil, err
	}
	return r.newCopies(), err
}

// Apply is the last look and the change. It returns ErrAgain, ErrRoom or the error of step, and has
// then changed no set. Else it returns the number of the set to wait for: the live one if step
// changed something, else that of Newest.
//
// TLA+: docs/tla/ConsistencyPoint.tla Apply
// TLA+: docs/tla/TreeData.tla Write, ChangeCopy, Resize, Create, Chmod
// TLA+: docs/tla/NfsDurability.tla Apply
func (s *Sets) Apply(n *Need, r Room, step func(*Step) error) (set uint64, err error) {
	s.gate.Lock()
	defer s.gate.Unlock()

	last := s.newRun(n)
	last.isLast = true
	stepErr := last.do(step)
	isMissing := len(last.lacked) > 0 || last.lacksCopy || last.lacksAnswer || last.isAgain
	if err := last.result(stepErr, isMissing, r.Size()); err != nil {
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

// run is one run of a step. It changes no set until change. What it finds out about
// inode numbers goes at once to numbers, to Sets.isHintSettled and, for the number of a
// creation, to the Need. That stays also if the run fails, but for the number, which
// settle or Drop can give back. Which blocks of directories are sound goes to the Need
// at once too.
type run struct {
	sets    *Sets
	need    *Need
	records *inode.File // over the blocks that somebody holds
	trees   *tree.Trees // the same, for the data of files
	dirs    *dir.Dirs   // the same, for look-ups in directories

	objects map[inode.Number]*stepObject // each object that the step has looked up
	named   map[inode.Number]struct{}    // the numbers of the entries that Lookup gave

	why     purpose                // of what is asked for now
	asked   map[block.Ref]purpose  // the old blocks that the step needs, held or not
	lacked  []block.Ref            // those that nobody holds, each once
	claimed map[block.Ref]claim    // what a parent says of these, if one does
	spans   map[block.Ref]tree.Run // the blocks of the inode file under each node of it that was asked for

	// dirBlocks are those of asked that a directory needs. The mark says that Missing
	// asked for the block, so the point makes it anew.
	dirBlocks map[block.Ref]bool

	// found is the old chunk that the last read came to, and copy is what the Need has
	// for the slot of that read. locate sets and reads them.
	found block.Ref
	copy  *copied

	// The creation. Exemption E27 (docs/adr/exemptions.md) covers hasCreate.
	hasCreate bool         // Create was called, also if it was refused. No further call counts
	near      inode.Number // the directory of that first call, or 0 if there was none
	created   inode.Number // the number that it gave, or 0
	isLast    bool         // in Apply, which takes no second number
	isAgain   bool         // the number was given up, and another run takes the next one

	// The walk upward. walk is a copy of that of the Need, which settle puts back.
	// Exemption E27 (docs/adr/exemptions.md) covers asksWalk, lacksAnswer, isNotBelow and
	// isMove: each is only ever set, and ends with the run.
	asksWalk    bool // IsBelow was called
	pair        pair // for these two, by its first call
	walk        walk
	lacksAnswer bool  // IsBelow gave ErrAgain
	isNotBelow  bool  // IsBelow gave false for pair, so SetRecord may make pair.top a child of pair.d
	walkErr     error // the first other error that it gave
	isWalking   bool  // by needsFloor

	// isMove says that SetRecord gave a directory another parent.
	isMove bool

	// What judge finds out.
	blocks    []uint64 // of the inode file, with a record that the step changes, ascending
	emptied   []uint64 // those of them in which no record is in use after the step
	places    []uint64 // the blocks that can make new nodes of the inode file, ascending
	slots     uint64   // the number of blocks of the inode file after the step
	isJudged  bool
	lacksCopy bool // a copy that Apply needs is not there

	charge int64
}

func (s *Sets) newRun(n *Need) *run {
	return &run{
		sets:      s,
		need:      n,
		objects:   make(map[inode.Number]*stepObject),
		named:     make(map[inode.Number]struct{}),
		why:       forChange,
		asked:     make(map[block.Ref]purpose),
		claimed:   make(map[block.Ref]claim),
		spans:     make(map[block.Ref]tree.Run),
		dirBlocks: make(map[block.Ref]bool),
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
	if r.dirs, err = dir.New(heldOnly(r.fetchName), r.sets.hasher); err != nil {
		return err
	}
	st := &Step{run: r}
	defer func() { st.run = nil }()
	err = step(st)
	if err == nil {
		err = r.walkErr // the step has hidden that it has no answer
	}
	r.isWalking = r.needsFloor()
	// A step that lacked a block has not said all that it changes. A part of it could
	// need a block that the whole does not.
	if err == nil && len(r.lacked) == 0 && !r.lacksAnswer && !r.isAgain {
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

// asks says what the next blocks are asked for. The result ends that.
func (r *run) asks(why purpose) (end func()) {
	before := r.why
	r.why = why
	return func() { r.why = before }
}

// unask takes a purpose away from all blocks. The run no longer needs those that had
// no other.
func (r *run) unask(why purpose) {
	for ref, all := range r.asked {
		if all &^= why; all == 0 {
			delete(r.asked, ref)
		} else {
			r.asked[ref] = all
		}
	}
}

// peek returns an old block that a set or the Need has, or nil.
func (r *run) peek(ref block.Ref) []byte {
	if plaintext := r.sets.find(ref); plaintext != nil {
		return plaintext
	}
	return r.need.blocks[ref]
}

// held is the tree.Held of the run, for all but the names of directories. The nodes of
// files and the blocks of the inode file are cheap to judge, so it says of none that it
// was judged.
func (r *run) held(ref block.Ref) ([]byte, bool) {
	r.asked[ref] |= r.why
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

// judge works out what the changes need, for each object and for the inode file. After
// a nil error, something can be lacked all the same.
func (r *run) judge() error {
	var changed []inode.Number
	for n, o := range r.objects {
		if o.isChanged {
			changed = append(changed, n)
		}
	}
	slices.Sort(changed)
	// The size of an object is known only now. So no point fails on a record that a step
	// could judge (§13).
	for _, n := range changed {
		if o := r.objects[n]; o.isThere {
			if err := r.sets.judgeRecord(n, nil, o.record, o.size); err != nil {
				return err
			}
		}
	}
	for _, n := range changed {
		if err := r.planFile(r.objects[n]); err != nil {
			return err
		}
	}
	for _, n := range changed {
		if err := r.planNames(r.objects[n]); err != nil {
			return err
		}
	}
	if err := r.judgeBlocks(changed); err != nil {
		return err
	}
	r.isJudged = true
	return nil
}

// judgeBlocks works out what the changed records do to the inode file. What only the
// new object needs is asked for last, so that it is known to be only for the number.
func (r *run) judgeBlocks(changed []inode.Number) error {
	s := r.sets
	var others []uint64 // without the new object
	for _, n := range changed {
		index := blockOf(n)
		r.blocks = append(r.blocks, index)
		if n != r.created {
			others = append(others, index)
		}
	}
	r.blocks, others = slices.Compact(r.blocks), slices.Compact(others)
	for _, index := range r.blocks {
		why := forChange
		if _, ok := slices.BinarySearch(others, index); !ok {
			why = forNumber
		}
		isEmptied, err := r.isEmptied(index, why)
		if err != nil {
			return err
		}
		if isEmptied {
			r.emptied = append(r.emptied, index)
		}
	}

	r.places, r.slots = r.blocks, s.slotsOf(s.live)
	if _, err := r.needRecords(others, r.slots); err != nil {
		return err
	}
	if r.created == 0 {
		return nil
	}
	own := blockOf(r.created)
	r.slots = max(r.slots, own+1)
	if end := s.oldEnd(); end > 0 && own >= end {
		if i, ok := slices.BinarySearch(r.places, end-1); !ok {
			r.places = slices.Insert(slices.Clone(r.places), i, end-1)
		}
	}
	if len(others) == len(r.blocks) {
		return nil // the new object shares a block, so it needs nothing more
	}
	end := r.asks(forNumber)
	_, err := r.needRecords(r.blocks, r.slots)
	end()
	if err == nil {
		return nil
	}
	if err := r.lose(err); err != nil {
		return err
	}
	r.isAgain = true
	return ErrAgain
}

// isEmptied reports whether no record of a block of the inode file is in use after the
// step. The run has read a record of that block for the same purpose.
func (r *run) isEmptied(index uint64, why purpose) (bool, error) {
	first := inode.Number(index * inode.PerBlock)
	for i := range inode.PerBlock {
		if o := r.objects[first+inode.Number(i)]; o != nil && o.isThere {
			return false, nil
		}
	}
	defer r.asks(why)()
	b, err := r.records.ReadBlock(context.Background(), r.sets.root, index)
	if err != nil {
		return false, err
	}
	for i := range b {
		n := first + inode.Number(i)
		// Here an object that the step has looked up is free.
		if r.objects[n] == nil && r.sets.isUsed(n, &b[i]) {
			return false, nil
		}
	}
	return true, nil
}

// zeros counts the blocks from first to end without a record in use, for the live set
// with the step.
func (r *run) zeros(first, end uint64) uint64 {
	from, _ := slices.BinarySearch(r.emptied, first)
	to, _ := slices.BinarySearch(r.emptied, end)
	return uint64(max(to-from, 0)) + r.sets.zerosOf(r.sets.live, first, end)
}

// needRecords asks for the old blocks that changed records in these blocks of the
// inode file need, and reports whether one of them is not here.
func (r *run) needRecords(blocks []uint64, slots uint64) (isLacked bool, err error) {
	if len(blocks) == 0 {
		return false, nil
	}
	refs, err := r.sets.missingRecords(blocks, slots, r.zeros, r.held)
	if err != nil {
		return false, err
	}
	for _, ref := range refs {
		r.lack(ref)
	}
	return len(refs) > 0, nil
}

// claim is what is known of a block without its bytes.
type claim struct {
	length int64
	count  int64 // the entries in a leaf of a directory
}

// larger has the larger value of each part. One block can have two parents.
func (c claim) larger(o claim) claim {
	return claim{length: max(c.length, o.length), count: max(c.count, o.count)}
}

// measure finds the lengths of the lacked blocks. Only the entry of a parent says one,
// so it goes down each tree over the nodes that the step asked for.
func (r *run) measure() {
	if len(r.lacked) == 0 {
		return
	}
	r.measureInodes()
	for _, o := range r.objects {
		r.measureTree(r.sets.layout, o.root, nil)
		r.measureNames(o.dir)
	}
}

// measureInodes is measure for the inode file, and fills spans.
func (r *run) measureInodes() {
	r.measureTree(tree.InodeFileLayout(), r.sets.root.Tree, r.spans)
}

func (r *run) measureTree(l tree.Layout, root tree.Root, spans map[block.Ref]tree.Run) {
	if root.Depth == 0 {
		return
	}
	ref := block.Ref{Kind: seal.KindIndirect, Name: root.Name}
	want := tree.Expect{Level: int(root.Depth) - 1, Span: root.Size, Last: true, Top: true}
	r.measureNode(l, ref, want, maxBlock, 0, spans)
}

// measureNode notes the length of the node if it is lacked, and else goes on below
// it. length is what is known of its length, and off is where it begins. If spans is
// not nil, it gets the blocks of the inode file under the node.
func (r *run) measureNode(l tree.Layout, ref block.Ref, want tree.Expect, length int64, off uint64, spans map[block.Ref]tree.Run) {
	if _, ok := r.asked[ref]; !ok {
		return
	}
	if spans != nil {
		// One block can have two places. The one that counts is that over the number.
		at := blockOf(r.need.number)
		if old, ok := spans[ref]; !ok || at < old.First || at >= old.End {
			spans[ref] = tree.Run{First: off / inodeBlock, End: slotCount(off+want.Span, inodeBlock)}
		}
	}
	plaintext := r.peek(ref)
	if plaintext == nil {
		r.claimed[ref] = r.claimed[ref].larger(claim{length: length})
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
		if !e.Hole() {
			size := int64(50) // of an entry (ADR 0064 §1)
			if want.Level == 1 {
				size = 40
			}
			r.measureNode(l, block.Ref{Kind: seal.KindIndirect, Name: e.Name}, tree.Expect{
				Level: want.Level - 1,
				Span:  e.Span,
				Last:  want.Last && i == node.Len()-1,
				Child: e.Child,
			}, 16+size*int64(e.Child.Entries), off, spans)
		}
		off += e.Span
	}
}

// blockCharge is what an old block that the step asked for adds to the charge of the
// live set. If a set holds it already, that is only what neither pays yet. What the
// point makes in its place counts only for a step that was judged.
func (r *run) blockCharge(ref block.Ref) int64 {
	c, ok := r.claimed[ref]
	if plaintext := r.peek(ref); plaintext != nil {
		c = claimOf(ref, plaintext)
	} else if !ok {
		c = claim{length: maxBlock, count: (maxBlock - dirHeader) / leastEntry}
	}
	cost := costOf(ref, c)
	live, sealed := r.sets.heldBy(ref)
	sum := int64(0)
	if live.plaintext == nil && sealed.plaintext == nil {
		sum += cost.kept
	}
	isMadeAnew, isOfDir := r.dirBlocks[ref]
	if isOfDir && !live.isAsked && !sealed.isAsked {
		sum += cost.rest
	}
	if isMadeAnew && r.isJudged && !live.isMadeAnew {
		sum += cost.renewed
	}
	return sum
}

// sum is Need.Charge (§8). It counts no change of a step that was not judged.
func (r *run) sum() int64 {
	var sum int64
	if r.isWalking {
		sum = walkFloor
	}
	for ref, why := range r.asked {
		// An old chunk is in the row of its slot, and the floor covers what only the walk
		// needs.
		if ref.Kind != seal.KindData && why != forWalk {
			sum += r.blockCharge(ref)
		}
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

	for _, o := range r.objects {
		if !o.isChanged {
			continue
		}
		if o.entry == nil {
			sum += recordCharge
		}
		if !o.isThere {
			continue // a freed object has no data and no names
		}
		sum += o.namesCharge()
		nodes := &newNodes{}
		if o.live != nil {
			nodes = &o.live.nodes
		}
		for _, sl := range o.order {
			sum += sl.charge(o.slot)
		}
		sum += addedNodes(nodes, o.places, slotCount(o.base, o.slot), slotCount(o.size, o.slot))
	}
	live := r.sets.live
	for _, index := range r.blocks {
		if _, ok := live.blocks.get(index); !ok {
			sum += inodeBlock + kib
		}
	}
	if len(r.blocks) > 0 {
		sum += addedNodes(&live.nodes, r.places, r.sets.slotsOf(live), r.slots)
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
	// The blocks come first: what the live set holds is needed from this step on. None is
	// there for the walk alone, since Apply walks nowhere.
	for ref := range r.asked {
		if ref.Kind != seal.KindData {
			isMadeAnew, isOfDir := r.dirBlocks[ref]
			_, isJudged := r.need.judged[ref]
			s.hold(ref, r.peek(ref), marks{isAsked: isOfDir, isMadeAnew: isMadeAnew, isJudged: isJudged})
		}
	}
	for _, o := range r.objects {
		if o.isChanged {
			r.changeObject(o)
		}
	}
	for _, index := range r.blocks {
		_, isEmptied := slices.BinarySearch(r.emptied, index)
		s.live.blocks.put(index, struct{}{}, isEmptied)
	}
	for _, index := range r.places {
		s.live.nodes.add(index)
	}
	if r.created != 0 {
		s.numbers.use(r.created)
		r.need.number = 0
	}
	if r.isMove {
		s.moves++
	}
	s.counter++
}

// Step is what one run of a step can do. It is good only during that run.
type Step struct {
	run *run // nil after the run
}

// Counter is the value of the counter of change that all records of this step take.
func (s *Step) Counter() uint64 {
	if s.run == nil {
		return 0
	}
	return s.run.sets.counter + 1
}
