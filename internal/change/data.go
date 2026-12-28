package change

// The data of files: the changed chunks of a set, and the notes that one run of a
// step makes about them. A run writes only into its notes. Then plan says for each
// slot what has to happen, and build does it, in Apply alone.

import (
	"bytes"
	"cmp"
	"context"
	"math"
	"slices"

	"strata/internal/block"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// buffer is the memory of a changed chunk. Its data is as long as its capacity.
type buffer struct {
	data []byte

	// made is the number of the live set in which it was made. If that is not the
	// number of the live set now, the buffer was sealed, and nobody may write in it
	// again (§1).
	made uint64
}

// charge is that of a chunk with this buffer.
func (b *buffer) charge() int64 {
	return int64(len(b.data)) + kib
}

// chunk is the whole content of a slot. After a cut the buffer still has old bytes
// after length.
type chunk struct {
	buf    *buffer
	length uint64
	isZero bool // all its bytes are zero
}

// bytes is the content. Its capacity is cut too, so no append can reach the rest.
func (c chunk) bytes() []byte {
	return c.buf.data[:c.length:c.length]
}

// file is what one set has of a file.
type file struct {
	keep   uint64 // the lowest size since the set began, that at its beginning included
	size   uint64
	chunks slotMap[chunk]
	nodes  newNodes // those that the point can make

	buffers int64  // the charge of all chunks
	added   uint64 // the length of all chunks
}

// charge is what the file is charged, but for its held blocks and its record.
func (f *file) charge(slot uint64) int64 {
	return kib + f.buffers + f.nodes.charge(slotCount(f.size, slot))
}

func (f *file) put(slot uint64, c chunk) {
	f.remove(slot)
	f.chunks.put(slot, c, c.isZero)
	f.buffers += c.buf.charge()
	f.added += c.length
}

func (f *file) remove(slot uint64) {
	c, ok := f.chunks.get(slot)
	if !ok {
		return
	}
	f.chunks.remove(slot)
	f.buffers -= c.buf.charge()
	f.added -= c.length
}

// removeFrom removes the chunks and the nodes from a slot on.
func (f *file) removeFrom(first uint64) {
	var slots []uint64
	for slot := range f.chunks.ascend(first, math.MaxUint64) {
		slots = append(slots, slot)
	}
	for _, slot := range slots {
		f.remove(slot)
	}
	f.nodes.cut(first)
}

// putUnder puts the changes of a sealed set under those of f, which is in the live
// set (§5).
func (f *file) putUnder(below *file, slot uint64) {
	kept := slotCount(f.keep, slot)
	for i, c := range below.chunks.ascend(0, kept) {
		if _, ok := f.chunks.get(i); ok {
			continue
		}
		if left := f.keep - i*slot; c.length > left {
			c.length = left
			c.isZero = isZeros(c.bytes())
		}
		f.put(i, c)
	}
	below.nodes.cut(kept)
	f.nodes.join(&below.nodes)
	f.keep = min(f.keep, below.keep)
}

// slotCount is the number of slots of a file of size bytes.
func slotCount(size, slot uint64) uint64 {
	n := size / slot
	if size%slot != 0 {
		n++
	}
	return n
}

// bufferSize is the capacity of the buffer of a chunk: 1 KiB, doubled until the
// length fits, and at most a slot (§8).
func bufferSize(length, slot uint64) uint64 {
	size := uint64(kib)
	for size < length {
		size *= 2
	}
	return min(size, slot)
}

// zeros is what isZeros compares with. Nobody writes to it.
var zeros [4096]byte

// isZeros reports whether b has no other byte than zero.
func isZeros(b []byte) bool {
	for len(b) > 0 {
		n := min(len(b), len(zeros))
		if !bytes.Equal(b[:n], zeros[:n]) {
			return false
		}
		b = b[n:]
	}
	return true
}

// clearRange clears b from first to end, if that is a range.
func clearRange(b []byte, first, end uint64) {
	if first < end {
		clear(b[first:end])
	}
}

// origin says where the bytes of a slot are before the step.
type origin uint8

const (
	fromNothing origin = iota // a hole, or past the end
	fromLive
	fromSealed
	fromStored // in the stored tree, where the slot can still be a hole
)

// action says how the chunk of a slot is made.
type action uint8

const (
	actNone action = iota // the slot has no change
	actKeep               // a shorter length, and the same buffer
	actOwn                // write into the buffer, which was never sealed, or let it grow
	actCopy               // a new buffer with a copy of old bytes, which the Need has
	actNew                // a new buffer, for which the hold has every byte
)

// piece is bytes that the step writes at a place of a slot.
type piece struct {
	at uint64
	p  []byte
}

func (p piece) end() uint64 {
	return p.at + uint64(len(p.p))
}

// stepSlot is what a run changes in one slot.
type stepSlot struct {
	slot   uint64
	origin origin
	from   chunk   // for fromLive and fromSealed
	kept   uint64  // so many of the old bytes were never cut off
	pieces []piece // what the step writes over them, ascending, without an overlap

	// What plan finds out.
	action    action
	length    uint64    // after the step
	isZero    bool      // all bytes are zero after the step
	ref       block.Ref // the old chunk
	oldLength uint64    // of the old chunk
	old       []byte    // the old bytes, at least kept; nil if they are not here or not needed
	copy      *copied   // a good copy of the old bytes that the Need has, or nil
}

// write notes a write. What it covers of earlier pieces goes.
func (sl *stepSlot) write(at uint64, p []byte) {
	added := piece{at: at, p: p}
	if n := len(sl.pieces); n == 0 || sl.pieces[n-1].end() <= at {
		sl.pieces = append(sl.pieces, added)
		return
	}
	var before, after []piece
	for _, q := range sl.pieces {
		if q.at < at {
			before = append(before, piece{at: q.at, p: q.p[:min(q.end(), at)-q.at]})
		}
		if q.end() > added.end() {
			start := max(q.at, added.end())
			after = append(after, piece{at: start, p: q.p[start-q.at:]})
		}
	}
	sl.pieces = append(append(before, added), after...)
}

// cut notes that the bytes from at on are gone.
func (sl *stepSlot) cut(at uint64) {
	sl.kept = min(sl.kept, at)
	var left []piece
	for _, q := range sl.pieces {
		if q.at < at {
			left = append(left, piece{at: q.at, p: q.p[:min(q.end(), at)-q.at]})
		}
	}
	sl.pieces = left
}

// isCovered reports whether the step writes over all old bytes that were kept.
func (sl *stepSlot) isCovered() bool {
	at := uint64(0)
	for _, p := range sl.pieces {
		if p.at > at {
			break
		}
		at = p.end()
	}
	return at >= sl.kept
}

// willBeZeros reports whether the slot has only zeros after the step. Without the old
// bytes it says no: then the step needs another look, which has them.
func (sl *stepSlot) willBeZeros() bool {
	for _, p := range sl.pieces {
		if !isZeros(p.p) {
			return false
		}
	}
	if sl.isCovered() {
		return true
	}
	if sl.old == nil {
		return false
	}
	at := uint64(0)
	for _, p := range sl.pieces {
		if end := min(p.at, sl.kept); at < end && !isZeros(sl.old[at:end]) {
			return false
		}
		at = p.end()
	}
	return at >= sl.kept || isZeros(sl.old[at:sl.kept])
}

// fill writes the pieces to data, which has the old bytes up to kept. Other bytes
// from there to stale can be old ones too, and become zeros.
func (sl *stepSlot) fill(data []byte, stale uint64) {
	at := sl.kept
	for _, p := range sl.pieces {
		clearRange(data, at, min(p.at, stale))
		copy(data[p.at:], p.p)
		at = max(at, p.end())
	}
	clearRange(data, at, min(uint64(len(data)), stale))
}

// charge is what the chunk adds to the charge of the live set (§8). What is copied is
// counted by the larger of the two buffers.
func (sl *stepSlot) charge(slot uint64) int64 {
	size := bufferSize(sl.length, slot)
	switch sl.action {
	case actKeep:
		if sl.origin == fromLive {
			return 0
		}
		return sl.from.buf.charge()
	case actOwn:
		// A buffer that was cut can be larger than its length asks for.
		return max(int64(size)-int64(len(sl.from.buf.data)), 0)
	case actCopy:
		source := sl.oldLength
		if sl.from.buf != nil {
			source = uint64(len(sl.from.buf.data))
		}
		return int64(max(size, source)) + kib
	case actNew:
		return int64(size) + kib
	}
	return 0
}

// stepFile is an object that a run has looked up, with the changes of the run.
type stepFile struct {
	number       inode.Number
	record       inode.Record // that of the stored root
	live, sealed *file        // what the sets have of it, or nil
	slot         uint64       // the length of a slot

	base  uint64 // the size before the step
	size  uint64 // the size now
	low   uint64 // the lowest size in the step, base included
	slots map[uint64]*stepSlot

	// isChanged says that a call of the step changed the file. Each call is judged for
	// itself, so it stays true if a later call takes the change back (§13).
	isChanged bool

	// What planFile finds out.
	order  []*stepSlot // slots, ascending
	places []uint64    // the slots that can make new nodes (§8), ascending
}

// newStepFile is an object with the changes of both sets, and none of the step.
func (s *Sets) newStepFile(n inode.Number, r inode.Record) *stepFile {
	f := &stepFile{number: n, record: r, slot: s.slot, slots: make(map[uint64]*stepSlot)}
	f.live, f.sealed = s.filesOf(n)
	switch {
	case f.live != nil:
		f.base = f.live.size
	case f.sealed != nil:
		f.base = f.sealed.size
	default:
		f.base = r.Tree.Size
	}
	f.size, f.low = f.base, f.base
	return f
}

// setsKeep is where the stored bytes end that both sets have left.
func (f *stepFile) setsKeep() uint64 {
	keep := f.record.Tree.Size
	for _, t := range []*file{f.live, f.sealed} {
		if t != nil {
			keep = min(keep, t.keep)
		}
	}
	return keep
}

// isMoved reports whether the step moved the end of the file, also if it came back
// after a cut.
func (f *stepFile) isMoved() bool {
	return f.size != f.base || f.low < f.base
}

// touch returns the notes on a slot. For a new one it looks up where the old bytes
// are: in the live set, then in the sealed one, then in the stored root (§1).
func (f *stepFile) touch(slot uint64) *stepSlot {
	if sl := f.slots[slot]; sl != nil {
		return sl
	}
	sl := &stepSlot{slot: slot}
	f.slots[slot] = sl
	off := slot * f.slot
	if off >= f.low {
		return sl // a cut of this step took what was there
	}
	kept := min(f.slot, f.low-off)
	if f.live != nil {
		if c, ok := f.live.chunks.get(slot); ok {
			sl.origin, sl.from, sl.kept = fromLive, c, min(kept, c.length)
			return sl
		}
		if off >= f.live.keep {
			return sl
		}
		kept = min(kept, f.live.keep-off)
	}
	if f.sealed != nil {
		if c, ok := f.sealed.chunks.get(slot); ok {
			sl.origin, sl.from, sl.kept = fromSealed, c, min(kept, c.length)
			return sl
		}
	}
	if keep := f.setsKeep(); off < keep {
		sl.origin, sl.kept = fromStored, min(kept, keep-off)
	}
	return sl
}

// grow makes the file longer. The last chunk becomes longer too.
func (f *stepFile) grow(size uint64) {
	if f.size%f.slot != 0 {
		f.touch(f.size / f.slot)
	}
	f.size = size
}

// cut makes the file shorter.
func (f *stepFile) cut(size uint64) {
	for slot := range f.slots {
		if slot*f.slot >= size {
			delete(f.slots, slot)
		}
	}
	if at := size % f.slot; at != 0 {
		f.touch(size / f.slot).cut(at)
	}
	f.size = size
	f.low = min(f.low, size)
}

// used is the estimate of the bytes that are not in holes (§13).
func (f *stepFile) used() uint64 {
	used := f.record.Tree.Used
	for _, t := range []*file{f.live, f.sealed} {
		if t != nil {
			used += t.added
		}
	}
	for slot, sl := range f.slots {
		// A chunk of the live set is counted already.
		if sl.origin != fromLive && len(sl.pieces) > 0 {
			used += min(f.slot, f.size-slot*f.slot)
		}
	}
	return min(used, f.size)
}

// changeable returns the notes on a file whose data the step wants to change.
func (s *Step) changeable(n inode.Number) (*stepFile, error) {
	f, ok, err := s.object(n)
	if err != nil {
		return nil, err
	}
	if !ok || f.record.Type == vfs.TypeDir {
		return nil, ErrInvalid
	}
	return f, nil
}

// Write notes that p is written at off. A file that ends before that becomes longer.
// p must not change until Look or Apply returns.
//
// With at least 1 byte it is a change of the file, also if the bytes are there already
// or a later call of the step cuts them off. An empty p changes nothing, and is never
// refused for its off (ADR 0007, Assumption 8).
func (s *Step) Write(n inode.Number, off uint64, p []byte) error {
	f, err := s.changeable(n)
	if err != nil {
		return err
	}
	if len(p) == 0 {
		return nil
	}
	end := off + uint64(len(p))
	if end < off || end > s.run.sets.layout.MaxSize() {
		return tree.ErrTooLarge
	}
	f.isChanged = true
	if end > f.size {
		f.grow(end)
	}
	for len(p) > 0 {
		at := off % f.slot
		count := min(uint64(len(p)), f.slot-at)
		f.touch(off/f.slot).write(at, p[:count])
		off += count
		p = p[count:]
	}
	return nil
}

// Resize notes a new size. What a file gets at its end is zeros.
//
// A size other than the one that the file has at that moment is a change of the file,
// also if a later call of the step brings the old size back. The same size changes
// nothing.
func (s *Step) Resize(n inode.Number, size uint64) error {
	f, err := s.changeable(n)
	if err != nil {
		return err
	}
	switch {
	case size > s.run.sets.layout.MaxSize():
		return tree.ErrTooLarge
	case size > f.size:
		f.isChanged = true
		f.grow(size)
	case size < f.size:
		f.isChanged = true
		f.cut(size)
	}
	return nil
}

// planFile works out what happens to each slot, and which old blocks that needs (§3).
func (r *run) planFile(f *stepFile) error {
	if !f.isChanged {
		return nil
	}
	for _, sl := range f.slots {
		f.order = append(f.order, sl)
	}
	slices.SortFunc(f.order, func(a, b *stepSlot) int { return cmp.Compare(a.slot, b.slot) })

	var planErr error
	var changed, toZeros []uint64
	for _, sl := range f.order {
		if err := r.plan(f, sl); err != nil && planErr == nil {
			planErr = err
		}
		if sl.action == actNone {
			continue
		}
		changed = append(changed, sl.slot)
		if sl.isZero {
			toZeros = append(toZeros, sl.slot)
		}
		if sl.action == actCopy && sl.copy == nil {
			r.lacksCopy = true
		}
	}
	f.findPlaces(changed)

	refs, err := r.sets.dataTrees.Missing(f.record.Tree, tree.Pending{
		Keep: min(f.setsKeep(), f.low),
		Size: f.size,
		Runs: runsOf(changed),
		Zeros: func(first, end uint64) uint64 {
			from, _ := slices.BinarySearch(toZeros, first)
			to, _ := slices.BinarySearch(toZeros, end)
			count := uint64(max(to-from, 0))
			for _, t := range []*file{f.live, f.sealed} {
				if t != nil {
					count += t.chunks.zeros(first, end)
				}
			}
			return count
		},
	}, r.held)
	// Missing judges the shape of the tree, so its error says more than that of plan.
	if err != nil {
		return err
	}
	if planErr != nil {
		return planErr
	}
	for _, ref := range refs {
		r.lack(ref)
	}
	return nil
}

// findPlaces fills places. The end counts by the Keep of the live set alone, since
// its point starts from the root that the sealed set makes (§8).
func (f *stepFile) findPlaces(changed []uint64) {
	f.places = slices.Clone(changed)
	keep := f.low
	if f.live != nil {
		keep = min(keep, f.live.keep)
	}
	if !f.isMoved() || keep == 0 {
		return
	}
	last := (keep - 1) / f.slot
	if i, ok := slices.BinarySearch(f.places, last); !ok {
		f.places = slices.Insert(f.places, i, last)
	}
}

// plan works out what happens to one slot.
func (r *run) plan(f *stepFile, sl *stepSlot) error {
	off := sl.slot * f.slot
	sl.length = min(f.slot, f.size-off)
	before := uint64(0) // the length before the step
	if off < f.base {
		before = min(f.slot, f.base-off)
	}
	isWritten := len(sl.pieces) > 0
	if !isWritten && (sl.origin == fromNothing || sl.kept == sl.length && sl.length == before) {
		return nil
	}

	needsOld := !sl.isCovered()
	var err error
	switch {
	case !isWritten && sl.kept == sl.length && sl.from.buf != nil:
		sl.action = actKeep
		sl.old = sl.from.bytes()
	case sl.origin == fromLive && sl.from.buf.made == r.sets.live.number:
		sl.action = actOwn
		sl.old = sl.from.bytes()
	case !needsOld:
		sl.action = actNew
	case sl.origin == fromStored:
		err = r.locate(f, sl)
	default:
		sl.action = actCopy
		sl.old = sl.from.bytes()
		c := r.need.copies[spot{number: f.number, slot: sl.slot}]
		if c != nil && c.from == sl.from.buf && c.length == sl.from.length && c.hasSize(sl.length, f.slot) {
			sl.copy = c
		}
	}
	if sl.action != actNone {
		sl.isZero = sl.willBeZeros()
	}
	return err
}

// locate finds the old bytes of a slot that only the stored root has. It reads one
// byte, which finds the old chunk and checks its length. So the copy can be made
// after the hold.
func (r *run) locate(f *stepFile, sl *stepSlot) error {
	root := &f.record.Tree
	if root.Name == (seal.Name{}) {
		if root.Size <= tree.InlineSize {
			sl.action = actNew
			sl.old = root.Inline[:root.Size]
		} else {
			sl.becomeHole()
		}
		return nil
	}

	// Until the way is known, the slot counts as one with an old chunk.
	off := sl.slot * f.slot
	sl.action = actCopy
	sl.oldLength = min(f.slot, root.Size-off)
	r.found, r.copy = block.Ref{}, nil
	c := r.need.copies[spot{number: f.number, slot: sl.slot}]
	if c != nil && c.from == nil && c.length == sl.oldLength && c.hasSize(sl.length, f.slot) {
		r.copy = c
	}
	var one [1]byte
	err := r.trees.ReadAt(context.Background(), *root, []tree.Part{{Off: off, P: one[:]}})
	sl.ref = r.found
	switch {
	case err == errLacked:
		return nil // the run has noted it
	case err == errCopied:
		sl.copy = r.copy
		sl.old = r.copy.data
		return nil
	case err != nil:
		return err
	case sl.ref == block.Ref{}:
		sl.becomeHole()
		return nil
	}
	plaintext := r.need.blocks[sl.ref]
	if uint64(len(plaintext)) != sl.oldLength {
		// The leaf has the length that its entry says, but no slot is that long here.
		return tree.ErrLayout
	}
	sl.old = plaintext
	return nil
}

// becomeHole says that the stored tree has a hole here. A hole that only gets
// another length stays one.
func (sl *stepSlot) becomeHole() {
	sl.kept = 0
	sl.action = actNone
	if len(sl.pieces) > 0 {
		sl.action = actNew
	}
}

// spot is a slot of a file.
type spot struct {
	number inode.Number
	slot   uint64
}

// copied is a copy of old bytes that a look made for Apply. It is good for a chunk
// only if the look-up still gives what it was made from.
type copied struct {
	from   *buffer   // a sealed buffer, or nil
	ref    block.Ref // else the old chunk
	length uint64    // of what was copied
	source []byte    // the bytes to copy; nil when that is done
	size   uint64    // the capacity of the new buffer
	data   []byte
}

// hasSize reports whether the buffer is the one that a chunk of this length gets.
func (c *copied) hasSize(length, slot uint64) bool {
	return c.size == bufferSize(length, slot)
}

// make makes the copy. It holds no lock, since nobody writes to the source.
func (c *copied) make() {
	c.data = make([]byte, c.size)
	copy(c.data, c.source)
	c.source = nil
}

// newCopies puts a copy in the Need for each slot that needs one and has none, if the
// old bytes are here. The bytes are copied later, after the hold.
func (r *run) newCopies() []*copied {
	var copies []*copied
	for n, f := range r.files {
		for _, sl := range f.order {
			if sl.action != actCopy || sl.copy != nil || sl.old == nil {
				continue
			}
			c := &copied{
				from:   sl.from.buf,
				ref:    sl.ref,
				length: sl.oldLength,
				source: sl.old,
				size:   bufferSize(sl.length, f.slot),
			}
			if c.from != nil {
				c.length = sl.from.length
			}
			r.need.copies[spot{number: n, slot: sl.slot}] = c
			copies = append(copies, c)
		}
	}
	return copies
}

// changeFile makes the change of one file in the live set.
func (r *run) changeFile(f *stepFile) {
	t := r.sets.live
	to := f.live
	if to == nil {
		to = &file{keep: f.base, size: f.base}
		t.files[f.number] = to
	} else {
		t.uncount(to, f.slot)
	}
	if f.low < f.base {
		to.removeFrom(slotCount(f.low, f.slot))
	}
	for _, sl := range f.order {
		if sl.action != actNone {
			to.put(sl.slot, sl.build(t.number, f.slot))
		}
	}
	for _, slot := range f.places {
		to.nodes.add(slot)
	}
	to.keep = min(to.keep, f.low)
	to.size = f.size
	t.count(to, f.slot)
}

// build makes the new chunk. number is that of the live set.
func (sl *stepSlot) build(number, slot uint64) chunk {
	c := chunk{buf: sl.from.buf, length: sl.length, isZero: sl.isZero}
	stale := uint64(0)
	switch sl.action {
	case actKeep:
		return c
	case actOwn:
		stale = uint64(len(c.buf.data))
		if stale < sl.length {
			c.buf = &buffer{data: make([]byte, bufferSize(sl.length, slot)), made: number}
			copy(c.buf.data, sl.old[:sl.kept])
			stale = 0
		}
	case actCopy:
		c.buf = &buffer{data: sl.copy.data, made: number}
		stale = sl.copy.length
	case actNew:
		c.buf = &buffer{data: make([]byte, bufferSize(sl.length, slot)), made: number}
		if sl.old != nil {
			copy(c.buf.data, sl.old[:sl.kept])
		}
	}
	sl.fill(c.buf.data[:sl.length], stale)
	return c
}
