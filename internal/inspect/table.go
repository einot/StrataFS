package inspect

// What is known of the objects while their names are read.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §5, §8

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"sync"

	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/vfs"
)

// What is known of a record is the low three bits of its byte. It is a value that is
// computed once, and then a mark that a name was found (ADR 0070 §9).
const (
	recordFree uint8 = iota
	recordBad        // damaged or newer
	recordFile
	recordLink
	recordDir
)

const (
	recordNamed = 3 // added to one of the last three above, once a name was found
	recordMask  = 7
	nlinkShift  = 3
	manyNames   = 31 // in the upper five bits: the counts are in extra.many
	maxInByte   = 30 // links that the upper five bits can hold
	pieceBytes  = 320
	extraBytes  = 96
	dirBytes    = 24
	manyBytes   = 16
	maxOddNames = 1 << 16
)

// The marks of a directory. The first three find the loops: a chain of parents is marked as
// it is followed, and then gets its result.
const (
	dirOnChain uint8 = 1 << iota
	dirToRoot        // its chain of parents leads to the root directory
	dirAstray        // it does not
	dirOddName       // a name of it has another type, or is not in its parent
	dirAbove         // it is above an object whose path is wanted
)

// table holds one byte for each record of a block that is not a hole, and more for a
// directory and for an object with many names. It grows by pieces: a copy into a larger one
// would need twice the memory for a moment.
type table struct {
	limit int64

	mu     sync.Mutex
	used   int64
	isFull bool // it holds no pieces any more
	pieces map[uint64]*piece
	odd    []oddName
	judged []entryFault // from odd, for the end of the step

	// The totals of the records, for StepNames, and the most chunks that they can name.
	objects, bytes, mostChunks uint64
}

// piece is for one block of the inode file.
type piece struct {
	records [inode.PerBlock]uint8
	extra   *extra // nil if every object is a file or a symlink with one link
}

type extra struct {
	dirs []dirRecord  // ascending
	many []manyRecord // those with more than maxInByte links, or with more names than links
	got  []uint8      // names found, for an object with 2 to maxInByte links; else nil
}

type dirRecord struct {
	parent inode.Number
	nlink  uint32
	subs   uint32 // directories in it. A directory has fewer than 2^32 entries
	slot   uint8
	marks  uint8
}

type manyRecord struct {
	got  uint64
	want uint32
	slot uint8
}

// oddName is a name of a directory that is not in its parent. Which of several names is the
// second one can only be said at the end, since the workers read in any order.
type oddName struct {
	inode, directory inode.Number
	cookie           uint64
	name             string
}

func newTable(limit int64) *table {
	return &table{limit: limit, pieces: make(map[uint64]*piece)}
}

func (p *piece) more() *extra {
	if p.extra == nil {
		p.extra = new(extra)
	}
	return p.extra
}

// add takes a record that is in use.
func (p *piece) add(slot uint8, record *inode.Record) {
	if record.Type == vfs.TypeDir {
		p.addDir(slot, record)
		return
	}
	what := recordFile
	if record.Type == vfs.TypeLnk {
		what = recordLink
	}
	nlink := record.NLink
	switch {
	case nlink > maxInByte:
		x := p.more()
		x.many = append(x.many, manyRecord{want: nlink, slot: slot})
		nlink = manyNames
	case nlink > 1:
		if x := p.more(); x.got == nil {
			x.got = make([]uint8, inode.PerBlock)
		}
	}
	p.records[slot] = what | uint8(nlink)<<nlinkShift
}

func (p *piece) addDir(slot uint8, record *inode.Record) {
	x := p.more()
	x.dirs = append(x.dirs, dirRecord{parent: record.Parent, nlink: record.NLink, slot: slot})
	p.records[slot] = recordDir
}

func (p *piece) size() int64 {
	size := int64(pieceBytes)
	if x := p.extra; x != nil {
		size += extraBytes + int64(cap(x.dirs))*dirBytes + int64(cap(x.many))*manyBytes + int64(cap(x.got))
	}
	return size
}

func (p *piece) dir(slot uint8) *dirRecord {
	if p.extra == nil {
		return nil
	}
	i, ok := slices.BinarySearchFunc(p.extra.dirs, slot, func(d dirRecord, slot uint8) int {
		return cmp.Compare(d.slot, slot)
	})
	if !ok {
		return nil
	}
	return &p.extra.dirs[i]
}

// hasName is for the low three bits of a byte. A directory has a name only in its parent.
func hasName(what uint8) bool { return what > recordDir }

// countName takes one more name of a file or a symlink.
func (p *piece) countName(slot uint8) {
	what, want := p.records[slot]&recordMask, p.records[slot]>>nlinkShift
	hadName := hasName(what)
	if !hadName {
		what += recordNamed
	}
	switch {
	case want == manyNames:
		p.manyOf(slot).got++
	case want == 1 && !hadName:
		// The mark is the count.
	case want == 1:
		x := p.more()
		x.many = append(x.many, manyRecord{want: 1, got: 2, slot: slot})
		want = manyNames
	case p.extra.got[slot] == want:
		p.extra.many = append(p.extra.many, manyRecord{want: uint32(want), got: uint64(want) + 1, slot: slot})
		want = manyNames
	default:
		p.extra.got[slot]++
	}
	p.records[slot] = what | want<<nlinkShift
}

func (p *piece) manyOf(slot uint8) *manyRecord {
	// Not in order, since a surplus name adds one at the end. There are at most 256.
	for i := range p.extra.many {
		if p.extra.many[i].slot == slot {
			return &p.extra.many[i]
		}
	}
	return &manyRecord{} // cannot happen: manyNames is set only with a record here
}

// links returns the count in the record of a file or a symlink, and the names found.
func (p *piece) links(slot uint8) (want, got uint64) {
	what, count := p.records[slot]&recordMask, p.records[slot]>>nlinkShift
	switch {
	case count == manyNames:
		m := p.manyOf(slot)
		return uint64(m.want), m.got
	case count > 1:
		return uint64(count), uint64(p.extra.got[slot])
	case hasName(what):
		return 1, 1
	}
	return 1, 0
}

// put takes a piece. A table that is full takes no more.
func (t *table) put(index uint64, p *piece) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.isFull && t.charge(p.size()) {
		t.pieces[index] = p
	}
}

// addTotals takes what the records of one block sum to.
func (t *table) addTotals(objects, bytes, mostChunks uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.objects = addCapped(t.objects, objects)
	t.bytes = addCapped(t.bytes, bytes)
	t.mostChunks = addCapped(t.mostChunks, mostChunks)
}

// charge counts size bytes, and lets go of the pieces if they are too many. The caller holds
// mu, or is alone.
func (t *table) charge(size int64) bool {
	if size > t.limit-t.used {
		t.isFull = true
		t.judgeOdd() // the names that wait are at fault, and need the pieces
		t.pieces = nil
		return false
	}
	t.used += size
	return true
}

func split(n inode.Number) (index uint64, slot uint8) {
	return uint64(n) / inode.PerBlock, uint8(uint64(n) % inode.PerBlock)
}

// dir returns the directory n, or nil if there is none.
func (t *table) dir(n inode.Number) *dirRecord {
	index, slot := split(n)
	p := t.pieces[index]
	if p == nil {
		return nil
	}
	return p.dir(slot)
}

// The reasons of an entry (ADR 0070 §5).
const (
	reasonFree   = "free"
	reasonType   = "type"
	reasonParent = "parent"
	reasonTwice  = "twice"
)

// entryFault is an entry that does not fit its object.
type entryFault struct {
	directory inode.Number
	number    inode.Number
	name      string
	reason    string
}

// name takes entries of the directory in, and returns those that are at fault. isLost says
// that a block of records was not read, so that nothing is known of them.
func (t *table) name(in inode.Number, entries []dir.Entry, isLost func(index uint64) bool) []entryFault {
	t.mu.Lock()
	defer t.mu.Unlock()
	var faults []entryFault
	parent := t.dir(in)
	for i := range entries {
		if t.isFull {
			return faults
		}
		e := &entries[i]
		if e.Type == vfs.TypeDir && parent != nil {
			parent.subs++
		}
		if reason := t.nameOne(in, e, isLost); reason != "" {
			faults = append(faults, entryFault{directory: in, number: inode.Number(e.Number), name: e.Name, reason: reason})
		}
	}
	return faults
}

func (t *table) nameOne(in inode.Number, e *dir.Entry, isLost func(uint64) bool) string {
	n := inode.Number(e.Number)
	index, slot := split(n)
	p := t.pieces[index]
	if p == nil {
		if isLost(index) {
			return ""
		}
		return reasonFree
	}
	what := p.records[slot] & recordMask
	switch what {
	case recordFree:
		return reasonFree
	case recordBad:
		return ""
	case recordDir, recordDir + recordNamed:
		return t.nameDir(p, slot, in, e)
	}

	// A name of another type is a name all the same. If it did not count, one fault would
	// give a second line.
	before := p.size()
	p.countName(slot)
	if grown := p.size() - before; grown > 0 {
		t.charge(grown)
	}
	isLink := what == recordLink || what == recordLink+recordNamed
	if isLink != (e.Type == vfs.TypeLnk) || e.Type == vfs.TypeDir {
		return reasonType
	}
	return ""
}

func (t *table) nameDir(p *piece, slot uint8, in inode.Number, e *dir.Entry) string {
	n := inode.Number(e.Number)
	d := p.dir(slot)
	hadName := hasName(p.records[slot] & recordMask)
	switch {
	case e.Type != vfs.TypeDir:
		d.marks |= dirOddName
		return reasonType
	case n == inode.Root:
		return reasonTwice
	case d.parent == in && hadName:
		return reasonTwice
	case d.parent == in:
		p.records[slot] += recordNamed
		return ""
	}
	hadName = hadName || d.marks&dirOddName != 0
	d.marks |= dirOddName
	if len(t.odd) < maxOddNames {
		// A copy, since the names of a leaf share its text.
		t.odd = append(t.odd, oddName{inode: n, directory: in, cookie: e.Cookie, name: strings.Clone(e.Name)})
		return ""
	}
	if hadName {
		return reasonTwice
	}
	return reasonParent
}

// oddFaults returns the names that waited, judged. The caller is alone.
func (t *table) oddFaults() []entryFault {
	t.judgeOdd()
	return t.judged
}

// judgeOdd judges the names that wait. The caller holds mu, or is alone.
func (t *table) judgeOdd() {
	slices.SortFunc(t.odd, func(a, b oddName) int {
		return cmp.Or(cmp.Compare(a.inode, b.inode), cmp.Compare(a.directory, b.directory), cmp.Compare(a.cookie, b.cookie))
	})
	for i, o := range t.odd {
		index, slot := split(o.inode)
		reason := reasonParent
		if p := t.pieces[index]; i > 0 && t.odd[i-1].inode == o.inode ||
			p != nil && hasName(p.records[slot]&recordMask) {
			reason = reasonTwice
		}
		t.judged = append(t.judged, entryFault{directory: o.directory, number: o.inode, name: o.name, reason: reason})
	}
	t.odd = nil
}

// indexes returns the blocks that the table knows, in order. The caller is alone.
func (t *table) indexes() []uint64 {
	return slices.Sorted(maps.Keys(t.pieces))
}

// findLoops gives each directory its result: whether its chain of parents leads to the root
// directory. The caller is alone.
func (t *table) findLoops() {
	for index, p := range t.pieces {
		if p.extra == nil {
			continue
		}
		for i := range p.extra.dirs {
			t.followParents(inode.Number(index*inode.PerBlock + uint64(p.extra.dirs[i].slot)))
		}
	}
}

// followParents follows the chain of n twice, and keeps no list of it. A chain stops at a
// directory that has its result, so all of them together take a time that is linear.
func (t *table) followParents(n inode.Number) {
	result := dirAstray
	at := n
	for {
		if at == inode.Root {
			result = dirToRoot
			break
		}
		d := t.dir(at)
		if d == nil || d.marks&dirOnChain != 0 {
			break
		}
		if done := d.marks & (dirToRoot | dirAstray); done != 0 {
			result = done
			break
		}
		d.marks |= dirOnChain
		at = d.parent
	}
	for at = n; at != inode.Root; {
		d := t.dir(at)
		if d == nil || d.marks&dirOnChain == 0 {
			return
		}
		d.marks = d.marks&^dirOnChain | result
		at = d.parent
	}
}

// leadsToRoot is for after findLoops.
func (t *table) leadsToRoot(n inode.Number) bool {
	if n == inode.Root {
		return true
	}
	d := t.dir(n)
	return d != nil && d.marks&dirToRoot != 0
}
