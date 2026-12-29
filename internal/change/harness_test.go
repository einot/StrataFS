package change_test

// The harness of the tests of internal/change, parts P5a and P5b of ADR 0068. It has:
//
//   - store, an object store over a map, and heldBlocks, which has only what a sealed set holds;
//   - model, a file as plain bytes, and build, which makes the tree of one;
//   - listing, the names of a directory, and overlay, what one step changes in it;
//   - filesystem, an inode file with files on a store, its Sets, and what the test knows of them;
//   - sparse, a large tree in which only the ways that a test needs exist;
//   - call, one step from its first look to its change, which can stop between any two looks;
//   - point, a consistency point that gets only held blocks.
//
// What a comment calls raw returns an error, and can run on any goroutine. The rest ends the
// test itself, keeps the models, and is only for a test that does one thing at a time.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"strata/internal/block"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

const (
	// slot is the length of a chunk in most tests.
	slot uint64 = 4096

	// nodeSlots is the number of entries that fit in a node of level 0 (ADR 0064 §2).
	nodeSlots uint64 = 1638

	// mostRounds is the number of looks after which a call fails, if the test does not set another.
	mostRounds = 100

	// muchRoom is the least B of ADR 0068 §8, more than any small step needs.
	muchRoom int64 = 5 << 20

	// smallFile is the number of slots up to which each check reads a whole file.
	smallFile = 64
)

// hasher is a dir.Hasher. A name that begins with # and 14 hex digits has that hash, but for 0.
// So a test chooses where a name goes. A name of shortName has a hash below 2^27. Each other name has
// a hash from its SHA-256.
type hasher struct{}

// shortName is one of 4,096 names of 3 bytes. Their hashes ascend with i, at equal distances.
func shortName(i int) string {
	return string([]byte{'~', byte('0' + i/64), byte('0' + i%64)})
}

func (hasher) DirHash(name string) uint64 {
	if len(name) == 3 && name[0] == '~' && name[1]-'0' < 64 && name[2]-'0' < 64 {
		return (uint64(name[1]-'0')*64 + uint64(name[2]-'0') + 1) << 14
	}
	if len(name) >= 15 && name[0] == '#' {
		if hash, err := strconv.ParseUint(name[1:15], 16, 64); err == nil && hash > 0 {
			return hash
		}
	}
	sum := sha256.Sum256([]byte(name))
	return max(1, binary.BigEndian.Uint64(sum[:])>>8)
}

// refOf is the Ref of a block. Its name is the SHA-256 of the plaintext.
func refOf(k seal.Kind, plaintext []byte) block.Ref {
	return block.Ref{Kind: k, Name: seal.Name(sha256.Sum256(plaintext))}
}

// allZero says whether p has only zeros.
func allZero(p []byte) bool {
	return len(p) == 0 || p[0] == 0 && bytes.Equal(p[1:], p[:len(p)-1])
}

// noise is 4 MiB of fixed bytes of which none is 0. Nobody may change it.
var noise = sync.OnceValue(func() []byte {
	rng := rand.New(rand.NewPCG(68, 5))
	p := make([]byte, 4<<20)
	for i := 0; i < len(p); i += 8 {
		binary.LittleEndian.PutUint64(p[i:], rng.Uint64()|0x0101010101010101)
	}
	return p
})

// someBytes is n new bytes of which none is 0. Another from gives other bytes.
func someBytes(from uint64, n uint64) []byte {
	p := make([]byte, n)
	src := noise()
	at := int(from % uint64(len(src)))
	for done := 0; done < len(p); at = 0 {
		done += copy(p[done:], src[at:])
	}
	return p
}

// content is the first content of slot i of a file. There are 64 contents, so a store keeps
// few chunks also for a long file. Nobody may change it.
func content(slotSize, i uint64) []byte {
	off := i % 64 * 1021
	return noise()[off : off+slotSize : off+slotSize]
}

// storedBlock is a block of a store, and the SHA-256 of its bytes when it came.
type storedBlock struct {
	p   []byte
	sum [sha256.Size]byte
}

// store is a tree.Blocks over a map. Each fetch of a block gives the same memory, as a cache
// does, and intact finds a change of it.
type store struct {
	mu     sync.Mutex
	blocks map[block.Ref]storedBlock
	faults map[block.Ref]error
}

func newStore() *store {
	return &store{blocks: make(map[block.Ref]storedBlock), faults: make(map[block.Ref]error)}
}

func (s *store) Name(k seal.Kind, plaintext []byte) (block.Ref, error) {
	return refOf(k, plaintext), nil
}

func (s *store) Fetch(ctx context.Context, r block.Ref) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.faults[r]; err != nil {
		return nil, err
	}
	b, ok := s.blocks[r]
	if !ok {
		return nil, missing(r)
	}
	return b.p, nil
}

// put stores a copy of a block. A block that is there already stays as it is.
func (s *store) put(r block.Ref, plaintext []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.blocks[r]; !ok {
		s.blocks[r] = storedBlock{bytes.Clone(plaintext), sha256.Sum256(plaintext)}
	}
}

// replace gives a block another content, which does not match its name.
func (s *store) replace(r block.Ref, plaintext []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blocks[r] = storedBlock{bytes.Clone(plaintext), sha256.Sum256(plaintext)}
}

// drop removes a block.
func (s *store) drop(r block.Ref) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.blocks, r)
}

// fail makes each fetch of r return err. A nil err ends that.
func (s *store) fail(r block.Ref, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults[r] = err
}

// intact returns an error if somebody wrote into the memory that a fetch gave out. Raw.
func (s *store) intact() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for r, b := range s.blocks {
		if sha256.Sum256(b.p) != b.sum {
			return fmt.Errorf("the block %v was changed in the memory that Fetch returned, which a cache can hold (ADR 0068 §1)", r)
		}
	}
	return nil
}

// missing is the error of a fetch of a block that is not there.
func missing(r block.Ref) error {
	return &block.Error{Op: "fetch", Ref: r, Err: fmt.Errorf("%w: gone", block.ErrMissing)}
}

// heldBlocks is the tree.Blocks of a point. It has only what the sealed set holds, and notes
// each fetch of another block.
type heldBlocks struct {
	z     *change.Sealed
	mu    sync.Mutex
	lacks []block.Ref
	wrong error
}

func (b *heldBlocks) Name(k seal.Kind, plaintext []byte) (block.Ref, error) {
	return refOf(k, plaintext), nil
}

func (b *heldBlocks) Fetch(_ context.Context, r block.Ref) ([]byte, error) {
	p, ok := b.z.Held(r)
	b.mu.Lock()
	defer b.mu.Unlock()
	if !ok {
		b.lacks = append(b.lacks, r)
		return nil, missing(r)
	}
	if refOf(r.Kind, p) != r && b.wrong == nil {
		b.wrong = fmt.Errorf("Held gives other bytes for %v (ADR 0068 §3)", r)
	}
	return p, nil
}

// fault is err with what the point did. If the point asked for a block that is not held, that
// is the error, also if err is nil.
func (b *heldBlocks) fault(what string, err error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case len(b.lacks) > 0:
		return fmt.Errorf("%s asks for %v, and that is not held (ADR 0068 §3, §14 test 2)", what, b.lacks)
	case b.wrong != nil:
		return fmt.Errorf("%s: %w", what, b.wrong)
	case err != nil:
		return fmt.Errorf("%s: %w (ADR 0068 §4)", what, err)
	}
	return nil
}

// run is the slots from first to end, without end.
type run struct{ first, end uint64 }

// model is a file as plain bytes. slots has each slot that is not all zeros, with its full
// length and zeros past the end of the file. Nobody changes such a slice, so clones share it.
type model struct {
	slot, size uint64
	slots      map[uint64][]byte
}

// newModel is a file of size bytes with the data of content in these slots. The rest is holes.
func newModel(slotSize, size uint64, data ...run) *model {
	m := &model{slot: slotSize, slots: make(map[uint64][]byte)}
	m.size = size
	for _, r := range data {
		for i := r.first; i < min(r.end, m.count()); i++ {
			p := content(slotSize, i)
			if n := size - i*slotSize; n < slotSize {
				short := make([]byte, slotSize)
				copy(short, p[:n])
				p = short
			}
			m.slots[i] = p
		}
	}
	return m
}

// fullModel is a file of size bytes without a hole.
func fullModel(slotSize, size uint64) *model {
	return newModel(slotSize, size, run{0, size/slotSize + 1})
}

// count is the number of slots.
func (m *model) count() uint64 {
	return (m.size + m.slot - 1) / m.slot
}

func (m *model) clone() *model {
	return &model{slot: m.slot, size: m.size, slots: maps.Clone(m.slots)}
}

func (m *model) put(i uint64, p []byte) {
	if allZero(p) {
		delete(m.slots, i)
	} else {
		m.slots[i] = p
	}
}

func (m *model) write(off uint64, p []byte) {
	if len(p) == 0 {
		return
	}
	for done := 0; done < len(p); {
		at := off + uint64(done)
		i := at / m.slot
		full := make([]byte, m.slot)
		copy(full, m.slots[i])
		done += copy(full[at-i*m.slot:], p[done:])
		m.put(i, full)
	}
	m.size = max(m.size, off+uint64(len(p)))
}

func (m *model) resize(size uint64) {
	maps.DeleteFunc(m.slots, func(i uint64, _ []byte) bool { return i*m.slot >= size })
	if i := size / m.slot; m.slots[i] != nil {
		full := make([]byte, m.slot)
		copy(full, m.slots[i][:size-i*m.slot])
		m.put(i, full)
	}
	m.size = size
}

// read is the bytes from off to end, cut at the end of the file.
func (m *model) read(off, end uint64) []byte {
	end = min(end, m.size)
	if off >= end {
		return nil
	}
	out := make([]byte, end-off)
	for at := off; at < end; {
		i := at / m.slot
		next := min(end, (i+1)*m.slot)
		if p := m.slots[i]; p != nil {
			copy(out[at-off:], p[at-i*m.slot:min(m.slot, end-i*m.slot)])
		}
		at = next
	}
	return out
}

// listing is the names of a directory.
type listing struct {
	entries map[uint64]dir.Entry // by cookie
	cookies map[string]uint64    // by name
	bytes   uint64
}

func newListing() *listing {
	return &listing{entries: make(map[uint64]dir.Entry), cookies: make(map[string]uint64)}
}

func (l *listing) clone() *listing {
	return &listing{entries: maps.Clone(l.entries), cookies: maps.Clone(l.cookies), bytes: l.bytes}
}

// set makes e the entry of a cookie. The zero Entry is none.
func (l *listing) set(cookie uint64, e dir.Entry) {
	old := l.entries[cookie]
	if l.cookies[old.Name] == cookie {
		delete(l.cookies, old.Name)
	}
	delete(l.entries, cookie)
	if e != (dir.Entry{}) {
		l.entries[cookie] = e
		l.cookies[e.Name] = cookie
	}
	l.bytes += uint64(e.Size()) - uint64(old.Size())
}

// sorted gives the entries, ascending by cookie.
func (l *listing) sorted() []dir.Entry {
	var all []dir.Entry
	for _, c := range slices.Sorted(maps.Keys(l.entries)) {
		all = append(all, l.entries[c])
	}
	return all
}

// differences are the changes that make next of old, ascending. A nil listing is an empty one.
func differences(old, next *listing) []dir.Change {
	if old == nil {
		old = newListing()
	}
	if next == nil {
		next = newListing()
	}
	var all []dir.Change
	for c, e := range next.entries {
		if e != old.entries[c] {
			all = append(all, dir.Change{Cookie: c, Old: old.entries[c], New: e})
		}
	}
	for c, e := range old.entries {
		if _, ok := next.entries[c]; !ok {
			all = append(all, dir.Change{Cookie: c, Old: e})
		}
	}
	slices.SortFunc(all, func(a, b dir.Change) int { return cmp.Compare(a.Cookie, b.Cookie) })
	return all
}

// overlay is a listing with the changes of one step, which it does not have itself.
type overlay struct {
	base    *listing
	over    map[uint64]dir.Entry
	cookies map[string]uint64 // of the names in over. 0 is a name that is gone
	bytes   uint64
	count   int
}

func newOverlay(l *listing) *overlay {
	return &overlay{base: l, over: make(map[uint64]dir.Entry), cookies: make(map[string]uint64), bytes: l.bytes, count: len(l.entries)}
}

func (v *overlay) at(cookie uint64) dir.Entry {
	if e, ok := v.over[cookie]; ok {
		return e
	}
	return v.base.entries[cookie]
}

func (v *overlay) find(name string) (dir.Entry, bool) {
	cookie, ok := v.cookies[name]
	if !ok {
		cookie = v.base.cookies[name]
	}
	if cookie == 0 {
		return dir.Entry{}, false
	}
	return v.at(cookie), true
}

// link is Link: a name that is there keeps its cookie, and a new one gets the lowest free one of
// its hash (ADR 0066 §1).
func (v *overlay) link(name string, to inode.Number, t vfs.FileType) {
	old, ok := v.find(name)
	cookie := old.Cookie
	if !ok {
		cookie = hasher{}.DirHash(name) << 7
		for v.at(cookie) != (dir.Entry{}) {
			cookie++
		}
		v.count++
	}
	e := dir.Entry{Cookie: cookie, Number: uint64(to), Type: t, Name: name}
	v.bytes += uint64(e.Size()) - uint64(old.Size())
	v.over[cookie], v.cookies[name] = e, cookie
}

// unlink is Unlink of a name that is there.
func (v *overlay) unlink(name string) {
	if old, ok := v.find(name); ok {
		v.bytes -= uint64(old.Size())
		v.count--
		v.over[old.Cookie], v.cookies[name] = dir.Entry{}, 0
	}
}

// commit puts the changes into the listing.
func (v *overlay) commit() {
	for c, e := range v.over {
		v.base.set(c, e)
	}
}

// builtFile is a file with its tree. Nobody changes it, so many filesystems can have it.
type builtFile struct {
	model  *model
	root   tree.Root
	blocks []tree.Block
}

// build makes the tree of a model with Splice.
func build(t testing.TB, m *model) *builtFile {
	t.Helper()
	e := tree.Edit{Size: m.size}
	for _, i := range slices.Sorted(maps.Keys(m.slots)) {
		e.Chunks = append(e.Chunks, tree.Chunk{Index: i, Data: m.slots[i][:min(m.slot, m.size-i*m.slot)]})
	}
	trees, err := tree.New(newStore(), dataLayout(t, m.slot))
	if err != nil {
		t.Fatalf("tree.New = %v, want nil (ADR 0064 §10)", err)
	}
	root, blocks, err := trees.Splice(context.Background(), tree.Root{}, e)
	if err != nil {
		t.Fatalf("Splice of a new file of %d bytes = %v, want nil (ADR 0064 §6)", m.size, err)
	}
	return &builtFile{m, root, blocks}
}

func dataLayout(t testing.TB, slotSize uint64) tree.Layout {
	t.Helper()
	l, err := tree.DataLayout(uint32(slotSize))
	if err != nil {
		t.Fatalf("DataLayout of %d = %v, want nil (ADR 0064 §10)", slotSize, err)
	}
	return l
}

// rootRecord is the record of an empty root directory.
func rootRecord() inode.Record {
	return inode.Record{Generation: 1, Type: vfs.TypeDir, Mode: 0o755, ATime: 1, MTime: 1, CTime: 1, BTime: 1, Change: 1, NLink: 2,
		Parent: inode.Root}
}

// fileRecord is the record of a regular file with this tree.
func fileRecord(n inode.Number, root tree.Root) inode.Record {
	return inode.Record{Generation: 1000 + uint64(n), Type: vfs.TypeReg, Mode: 0o644, UID: 1000, GID: 1000, ATime: 1, MTime: 2, CTime: 3,
		BTime: 3, Change: 1, NLink: 1, Tree: root}
}

// plain is a record without its tree and its directory, as SetRecord and Create take it and as
// Object gives it.
func plain(r inode.Record) inode.Record {
	var zero inode.Record
	r.Tree, r.Dir = zero.Tree, zero.Dir
	return r
}

// object is what a test knows of an object: its record without the tree, or that it is gone.
type object struct {
	record inode.Record
	isGone bool
	dir    inode.Number // the directory of its Free
}

// hasData says whether the object is present and has a model of its bytes.
func (o object) hasData() bool {
	return !o.isGone && o.record.Type != vfs.TypeDir
}

// firstCounter is the counter of change that the Sets of a new filesystem begin with.
const firstCounter uint64 = 7

// filesystem is an inode file with files on a store, and the Sets under test.
type filesystem struct {
	t      testing.TB
	name   string // what a failure says beside the history, as the seed
	slot   uint64
	store  *store
	layout tree.Layout
	codec  inode.Codec
	data   *tree.Trees
	file   *inode.File
	sets   *change.Sets

	mu           sync.Mutex
	live, sealed int64 // the charge that Charged or Spend reported last

	// The rest is what a test that does one thing at a time knows.
	root    inode.FileRecord
	models  map[inode.Number]*model // the state with all changes
	counter uint64                  // that of the last change
	number  uint64                  // that of the live set
	dirty   bool                    // the live set has a change
	running *point                  // the point of the sealed set
	letting bool                    // LetGo has not returned false since the last End
	hot     map[inode.Number]uint64 // the slot of the last change
	turn    uint64
	history []string

	// objects has each object that a test named, also those that are gone. models has the bytes of
	// each file and symlink in it. A test that takes a model away forgets that object.
	objects map[inode.Number]object
	touched []inode.Number // the objects of the last step

	// inRoot says of some objects whether the stored root inRootOf has them.
	inRoot   map[inode.Number]bool
	inRootOf inode.FileRecord

	// What no creation may get, beside a number that is in use (ADR 0068 §13): those that a call
	// holds, those of Avoid, and those that a failed point had sealed as new.
	holders map[*call]inode.Number
	avoided map[inode.Number]bool
	once    map[inode.Number]bool

	// rewritten has the files and symlinks that Files must have when the live set is sealed: those
	// with changed data, and the new ones (ADR 0068 §13).
	rewritten map[inode.Number]bool

	// names has the names of each directory whose names the test knows, and below those that the
	// stored root has.
	names, below map[inode.Number]*listing

	// dirs reads the stored directories. walked has the names of some roots that it read.
	dirs   *dir.Dirs
	walked map[dir.Root]*listing

	// hasher is that of the Sets. If it is nil, that is the plain one.
	hasher dir.Hasher

	// linked counts the numbers that newNumber gave.
	linked inode.Number

	// letsGoFirst makes each point call LetGo until it gives false, before its first Splice. A seal
	// can then come before that (ADR 0068 §13). The tests of directories switch it on.
	letsGoFirst bool

	// quiet leaves the reads after each step to the test.
	quiet bool

	// forget lets the store drop old blocks of the inode file, some points after they were
	// replaced. leaves has the newest one of each index. A test that keeps a view cannot use it.
	forget bool
	leaves map[uint64]block.Ref
	old    []block.Ref
}

// newFilesystem stores the root directory and these files, and makes two empty sets on that.
func newFilesystem(t testing.TB, slotSize uint64, files map[inode.Number]*builtFile) *filesystem {
	t.Helper()
	records := map[inode.Number]inode.Record{inode.Root: rootRecord()}
	f := &filesystem{t: t, slot: slotSize, store: newStore(), layout: dataLayout(t, slotSize), models: make(map[inode.Number]*model),
		counter: firstCounter, number: 1, hot: make(map[inode.Number]uint64), leaves: make(map[uint64]block.Ref)}
	f.objects = map[inode.Number]object{inode.Root: {record: rootRecord()}}
	f.holders = make(map[*call]inode.Number)
	f.avoided = make(map[inode.Number]bool)
	f.once = make(map[inode.Number]bool)
	f.rewritten = make(map[inode.Number]bool)
	f.names = map[inode.Number]*listing{inode.Root: newListing()}
	f.below = map[inode.Number]*listing{inode.Root: newListing()}
	for n, b := range files {
		records[n] = fileRecord(n, b.root)
		f.objects[n] = object{record: plain(records[n])}
		f.models[n] = b.model.clone()
		for _, made := range b.blocks {
			f.store.put(made.Ref, made.Plaintext)
		}
	}
	var err error
	if f.codec, err = inode.NewCodec(f.layout); err != nil {
		t.Fatalf("NewCodec = %v, want nil (ADR 0065 §12)", err)
	}
	if f.data, err = tree.New(f.store, f.layout); err != nil {
		t.Fatalf("tree.New = %v, want nil (ADR 0064 §10)", err)
	}
	if f.file, err = inode.NewFile(f.store, f.codec); err != nil {
		t.Fatalf("NewFile = %v, want nil (ADR 0065 §12)", err)
	}
	if f.dirs, err = dir.New(f.store, hasher{}); err != nil {
		t.Fatalf("dir.New = %v, want nil (ADR 0066 §11)", err)
	}
	var changed []inode.Changed
	for _, n := range slices.Sorted(maps.Keys(records)) {
		raw, err := f.codec.Allocate(n, new(inode.Raw), records[n])
		if err != nil {
			t.Fatalf("Allocate of %d = %v, want nil (ADR 0065 §6)", n, err)
		}
		changed = append(changed, inode.Changed{Number: n, Raw: raw})
	}
	f.root = f.stored(inode.FileRecord{}, changed)
	f.sets = f.newSets(f.root, firstCounter, f.setCharge)
	return f
}

// stored puts changed records into the inode file at, stores its new blocks, and returns its
// new record. The Sets do not know of it. So a test can use it to make a record that is
// damaged, or a root for Move, and then make new Sets.
func (f *filesystem) stored(at inode.FileRecord, changed []inode.Changed) inode.FileRecord {
	f.t.Helper()
	ctx := context.Background()
	trees, err := tree.New(f.store, tree.InodeFileLayout())
	if err != nil {
		f.t.Fatalf("tree.New for the inode file = %v, want nil (ADR 0064 §10)", err)
	}
	e, inodes, total, err := f.file.Edit(ctx, at, changed)
	if err != nil {
		f.t.Fatalf("Edit = %v, want nil (ADR 0065 §12)", err)
	}
	root, blocks, err := trees.Splice(ctx, at.Tree, e)
	if err != nil {
		f.t.Fatalf("Splice of the inode file = %v, want nil (ADR 0064 §6)", err)
	}
	for _, b := range blocks {
		f.store.put(b.Ref, b.Plaintext)
	}
	return inode.FileRecord{Tree: root, Inodes: inodes, Bytes: total}
}

// newSets makes other Sets on a stored root. charged can be nil.
func (f *filesystem) newSets(root inode.FileRecord, counter uint64, charged func(live, sealed int64)) *change.Sets {
	f.t.Helper()
	var h dir.Hasher = hasher{}
	if f.hasher != nil {
		h = f.hasher
	}
	s, err := change.New(change.Config{MaxChunk: uint32(f.slot), Hasher: h, Charged: charged}, root, counter)
	if err != nil || s == nil {
		f.t.Fatalf("New = %p, %v, want Sets and nil (ADR 0068 §13)", s, err)
	}
	return s
}

// stock puts records into the stored root, with the blocks of their trees, and makes new Sets on
// it. It is for the beginning of a test. The objects are known only when a test names them.
func (f *filesystem) stock(records map[inode.Number]inode.Record, blocks ...tree.Block) {
	f.t.Helper()
	for _, b := range blocks {
		f.store.put(b.Ref, b.Plaintext)
	}
	var changed []inode.Changed
	for _, n := range slices.Sorted(maps.Keys(records)) {
		raw, err := f.codec.Allocate(n, new(inode.Raw), records[n])
		if err != nil {
			f.t.Fatalf("Allocate of %d = %v, want nil (ADR 0065 §6)", n, err)
		}
		changed = append(changed, inode.Changed{Number: n, Raw: raw})
	}
	if len(changed) > 0 {
		f.root = f.stored(f.root, changed)
	}
	f.restart()
}

// restart makes new Sets on the stored root, as a new mount does. The old ones must be empty.
func (f *filesystem) restart() {
	f.t.Helper()
	if f.dirty || f.running != nil {
		f.fatal("the test makes new Sets, and the old ones have changes")
	}
	f.note("new Sets on the stored root")
	f.setCharge(0, 0)
	f.sets = f.newSets(f.root, f.counter, f.setCharge)
	f.number = 1
	clear(f.holders)
	clear(f.avoided)
	clear(f.once)
}

// family gives the records of the root directory and of these directories, by their parents. Each has a
// name in its parent, if that is a directory of the family. The test knows them all from then on.
func (f *filesystem) family(parents map[inode.Number]inode.Number) map[inode.Number]inode.Record {
	f.t.Helper()
	records := map[inode.Number]inode.Record{inode.Root: rootRecord()}
	names := map[inode.Number]*listing{inode.Root: newListing()}
	for n, parent := range parents {
		records[n], names[n] = newDir(parent), newListing()
	}
	for n, parent := range parents {
		if l := names[parent]; l != nil {
			v := newOverlay(l)
			v.link(fmt.Sprintf("d%d", n), n, vfs.TypeDir)
			v.commit()
		}
	}
	for n, l := range names {
		r := records[n]
		if len(l.entries) > 0 {
			root, blocks, err := f.dirs.Splice(context.Background(), dir.Root{}, differences(nil, l))
			f.must(err)
			for _, b := range blocks {
				f.store.put(b.Ref, b.Plaintext)
			}
			r.Dir = root
		}
		records[n] = r
		f.objects[n] = object{record: plain(r)}
		f.names[n], f.below[n] = l, l.clone()
	}
	return records
}

// plant puts a family and other records into the stored root, and makes new Sets on it.
func (f *filesystem) plant(parents map[inode.Number]inode.Number, others map[inode.Number]inode.Record) {
	f.t.Helper()
	records := f.family(parents)
	maps.Copy(records, others)
	var changed []inode.Changed
	for _, n := range slices.Sorted(maps.Keys(records)) {
		raw, err := f.file.Read(context.Background(), f.root, n)
		f.must(err)
		if raw == (inode.Raw{}) {
			raw, err = f.codec.Allocate(n, &raw, records[n])
		} else {
			raw, err = f.codec.Change(n, &raw, records[n])
		}
		f.must(err)
		changed = append(changed, inode.Changed{Number: n, Raw: raw})
	}
	f.root = f.stored(f.root, changed)
	f.restart()
}

// The numbers of the large trees that a sparse makes.
const (
	// midNodes is the number of children of a node of level 1. Each covers nodeSlots slots.
	midNodes uint64 = 1024
	midSlots        = midNodes * nodeSlots

	// topNodes is the number of children of a top node of level 2. At most 1,281 fit in a file.
	topNodes uint64 = 1100
)

// sparse makes the tree of a file, or of the inode file, in which most entries name blocks that do not
// exist. Their spans and sums are sound, so only a fetch of such a block fails.
type sparse struct {
	f    *filesystem
	slot uint64 // the length of a chunk
	salt string // of the names that are made up
	made int

	// real has the chunks that exist, by slot. last is the length of the last one, if it is not a
	// whole slot.
	real map[uint64]seal.Name
	last uint64

	// alone has those slots of real of which zeros let nodes join at the levels 0 and 1. Such a slot is
	// the first or the last one of its node, or is far from both ends.
	alone map[uint64]bool

	// lows and mids are the nodes of the levels 0 and 1 that exist, by their place.
	lows, mids map[uint64]block.Ref

	// isDir says that the first name of a leaf of leafOf is that of a directory.
	isDir bool
}

func (f *filesystem) newSparse(slotSize uint64, salt string) *sparse {
	return &sparse{f: f, slot: slotSize, salt: salt, real: make(map[uint64]seal.Name), alone: make(map[uint64]bool),
		lows: make(map[uint64]block.Ref), mids: make(map[uint64]block.Ref)}
}

// name is a new name of a block that does not exist.
func (s *sparse) name() seal.Name {
	s.made++
	return seal.Name(sha256.Sum256(fmt.Appendf(nil, "%s %d", s.salt, s.made)))
}

// chunk stores the chunk of a slot.
func (s *sparse) chunk(k seal.Kind, i uint64, p []byte) block.Ref {
	r := refOf(k, p)
	s.f.store.put(r, p)
	s.real[i] = r.Name
	return r
}

// node stores a node, and gives the entry that its parent has for it.
func (s *sparse) node(level int, entries []tree.Entry) tree.Entry {
	s.f.t.Helper()
	p, err := tree.EncodeNode(level, entries)
	s.f.must(err)
	r := refOf(seal.KindIndirect, p)
	s.f.store.put(r, p)
	e := tree.Entry{Name: r.Name}
	e.Child.Entries = len(entries)
	e.Child.HoleFirst, e.Child.HoleLast = entries[0].Hole(), entries[len(entries)-1].Hole()
	for _, c := range entries {
		e.Span += c.Span
		switch {
		case c.Hole():
		case level == 0:
			e.Child.Used += c.Span
		default:
			e.Child.Used += c.Child.Used
		}
	}
	return e
}

// low is the entry of a node of level 0. It exists if it has a chunk that exists. If zeros in the node
// beside it let the two join, it exists too, and has one chunk and one hole. Else it is only a name.
func (s *sparse) low(at uint64) tree.Entry {
	s.f.t.Helper()
	isReal, isSmall := false, false
	holes := make(map[uint64]bool)
	for i := range s.real {
		if i/nodeSlots == at {
			isReal = true
		}
	}
	for i := range s.alone {
		switch in := i % nodeSlots; {
		case i/nodeSlots == at^1:
			isSmall = true
		case i/nodeSlots != at:
		case in == 0:
			// The hole at the far end meets that of the small node.
			holes[1], holes[nodeSlots-1] = true, true
		case in == nodeSlots-1:
			holes[0], holes[in-1] = true, true
		default:
			holes[in-1], holes[in+1] = true, true
		}
	}
	var entries []tree.Entry
	switch {
	case isSmall:
		// Its hole lies on the side of the node with the zeros.
		entries = []tree.Entry{{Name: s.name(), Span: s.slot}, {Span: (nodeSlots - 1) * s.slot}}
		if at%2 == 1 {
			slices.Reverse(entries)
		}
	case isReal:
		for in := range nodeSlots {
			e := tree.Entry{Span: s.slot}
			name, ok := s.real[at*nodeSlots+in]
			switch {
			case ok:
				e.Name = name
			case !holes[in]:
				e.Name = s.name()
			}
			entries = append(entries, e)
		}
		if _, ok := s.real[(at+1)*nodeSlots-1]; ok && s.last > 0 && s.isEnd(at) {
			entries[nodeSlots-1].Span = s.last
		}
	default:
		return tree.Entry{Name: s.name(), Span: nodeSlots * s.slot, Child: tree.Shape{Used: nodeSlots * s.slot, Entries: int(nodeSlots)}}
	}
	e := s.node(0, entries)
	s.lows[at] = block.Ref{Kind: seal.KindIndirect, Name: e.Name}
	return e
}

// isEnd says whether no chunk that exists lies behind this node of level 0.
func (s *sparse) isEnd(at uint64) bool {
	for i := range s.real {
		if i/nodeSlots > at {
			return false
		}
	}
	return true
}

// mid is the entry of a node of level 1, as low is that of one of level 0. One that can join the node
// beside it has 287 children, since 1,023 and 287 are just as many as fit in one node.
func (s *sparse) mid(at uint64) tree.Entry {
	s.f.t.Helper()
	isReal, isSmall := false, false
	for i := range s.real {
		if i/midSlots == at {
			isReal = true
		}
	}
	for i := range s.alone {
		if i/midSlots == at^1 {
			isSmall = true
		}
	}
	var entries []tree.Entry
	switch {
	case isSmall:
		// Each child has a chunk and a hole in turn. 62 cover two ranges, and 225 cover four.
		half := tree.Shape{Used: nodeSlots / 2 * s.slot, Entries: int(nodeSlots), HoleLast: true}
		for i := range 287 {
			e := tree.Entry{Name: s.name(), Span: 4 * nodeSlots * s.slot, Child: half}
			if i < 62 {
				e.Span = 2 * nodeSlots * s.slot
			}
			entries = append(entries, e)
		}
	case isReal:
		for in := range midNodes {
			entries = append(entries, s.low(at*midNodes+in))
		}
	default:
		return tree.Entry{Name: s.name(), Span: midSlots * s.slot, Child: tree.Shape{Used: midSlots * s.slot, Entries: int(midNodes)}}
	}
	e := s.node(1, entries)
	s.mids[at] = block.Ref{Kind: seal.KindIndirect, Name: e.Name}
	return e
}

// deep is a tree with three levels of nodes, whose top node has so many children.
func (s *sparse) deep(count uint64) tree.Root {
	s.f.t.Helper()
	var entries []tree.Entry
	for at := range count {
		entries = append(entries, s.mid(at))
	}
	e := s.node(2, entries)
	return tree.Root{Size: e.Span, Used: e.Child.Used, Depth: 3, Name: e.Name}
}

// flat is a tree with two levels of nodes, whose top node has so many children.
func (s *sparse) flat(count uint64) tree.Root {
	s.f.t.Helper()
	var entries []tree.Entry
	for at := range count {
		entries = append(entries, s.low(at))
	}
	e := s.node(1, entries)
	return tree.Root{Size: e.Span, Used: e.Child.Used, Depth: 2, Name: e.Name}
}

// sparseInodes begins an inode file with these records. Each of alone is the only record of its block,
// and its removal lets nodes join.
func (f *filesystem) sparseInodes(records map[inode.Number]inode.Record, alone ...inode.Number) *sparse {
	f.t.Helper()
	blocks := make(map[uint64][]byte)
	for n, r := range records {
		raw, err := f.codec.Allocate(n, new(inode.Raw), r)
		f.must(err)
		i := blockOf(n)
		if blocks[i] == nil {
			blocks[i] = make([]byte, 65_536)
		}
		copy(blocks[i][uint64(n)%inode.PerBlock*256:], raw[:])
	}
	s := f.newSparse(65_536, "the inode file")
	for i, p := range blocks {
		s.chunk(seal.KindInodeFile, i, p)
	}
	for _, n := range alone {
		s.alone[blockOf(n)] = true
	}
	return s
}

// useInodes makes a tree of a sparse the inode file, and makes new Sets on it.
func (f *filesystem) useInodes(root tree.Root) {
	f.t.Helper()
	f.root = inode.FileRecord{Tree: root, Inodes: 1_000_000, Bytes: 1 << 40}
	f.restart()
}

// The most entries of 273 bytes that fit in a leaf, and the most children of a node of a directory.
const (
	leafNames = 240
	dirNodes  = 1260
)

// cut cuts a range into equal parts, whose number is a power of two, and halves the first ones.
func cut(r dir.Range, parts, halved int) []dir.Range {
	bits := r.Bits
	for p := parts; p > 1; p /= 2 {
		bits--
	}
	var all []dir.Range
	for i := range parts {
		start := r.Start + uint64(i)<<bits
		if i < halved {
			half := uint64(1) << (bits - 1)
			all = append(all, dir.Range{Start: start, Bits: bits - 1}, dir.Range{Start: start + half, Bits: bits - 1})
		} else {
			all = append(all, dir.Range{Start: start, Bits: bits})
		}
	}
	return all
}

// leafOf stores a leaf with these names. The first one is that of the object n, and each other one has a
// number that no other name has. It gives what the parent says of the leaf.
func (s *sparse) leafOf(r dir.Range, n inode.Number, names []string) dir.Child {
	s.f.t.Helper()
	l := newListing()
	for i, name := range names {
		kind := vfs.TypeReg
		if i > 0 {
			n = s.f.newNumber()
		} else if s.isDir {
			kind = vfs.TypeDir
		}
		v := newOverlay(l)
		v.link(name, n, kind)
		v.commit()
	}
	p, err := dir.EncodeLeaf(r, l.sorted())
	s.f.must(err)
	ref := refOf(seal.KindDirent, p)
	s.f.store.put(ref, p)
	return dir.Child{Name: ref.Name, Range: r, Sum: dir.Sum{Bytes: l.bytes, Count: uint32(len(names))}}
}

// branch stores a node of a directory over r, with a child for each of ranges. Those of real exist. Each
// other one is only a name, of a block that is as full as it can be, and so is all below it.
func (s *sparse) branch(level int, r dir.Range, ranges []dir.Range, real ...dir.Child) dir.Child {
	s.f.t.Helper()
	full := dir.Sum{Bytes: leafNames * 273, Count: leafNames}
	for range level - 1 {
		full = dir.Sum{Nodes: dirNodes, Bytes: full.Bytes * dirNodes, Count: full.Count * dirNodes}
	}
	return s.branchOf(level, r, ranges, full, real...)
}

// branchOf is branch with another sum for each child that does not exist.
func (s *sparse) branchOf(level int, r dir.Range, ranges []dir.Range, other dir.Sum, real ...dir.Child) dir.Child {
	s.f.t.Helper()
	var children []dir.Child
	sum := dir.Sum{Nodes: len(ranges)}
	for _, at := range ranges {
		c := dir.Child{Range: at, Sum: other}
		if i := slices.IndexFunc(real, func(c dir.Child) bool { return c.Range == at }); i >= 0 {
			c = real[i]
		} else {
			c.Name = s.name()
		}
		children = append(children, c)
		sum.Bytes += c.Sum.Bytes
		sum.Count += c.Sum.Count
	}
	p, err := dir.EncodeNode(level, r, r == dir.Whole(), children)
	s.f.must(err)
	ref := refOf(seal.KindIndirect, p)
	s.f.store.put(ref, p)
	return dir.Child{Name: ref.Name, Range: r, Sum: sum}
}

// dirOver is the root of a directory with this top node.
func dirOver(top dir.Child, level uint32) dir.Root {
	return dir.Root{Size: top.Sum.Bytes, Count: top.Sum.Count, Depth: level, Name: top.Name}
}

// fullDir is a directory with a full leaf and two full nodes on one way, below a top node with two
// children. The first name of the leaf is that of the file n. It gives the names of the leaf, whose range
// begins with the hash 0, which no name has. Two directories with another salt share no block.
func (f *filesystem) fullDir(salt string, n inode.Number) (dir.Root, []string) {
	f.t.Helper()
	s := f.newSparse(0, salt)
	upper := cut(lowerHalf, 1024, 236)
	lower := cut(upper[0], 1024, 236)
	names := longNames(lower[0], leafNames)
	leaf := s.leafOf(lower[0], n, names)
	node := s.branch(1, upper[0], lower, leaf)
	node = s.branch(2, lowerHalf, upper, node)
	return dirOver(s.branch(3, dir.Whole(), []dir.Range{lowerHalf, upperHalf}, node), 3), names
}

// The entries of 21 bytes that fill a leaf, and the children of the top node of a denseDir.
const (
	denseNames = 3120
	denseTops  = 88
)

// denseDir is a directory with a leaf that is full of names of 3 bytes and with two full nodes on one way,
// below a top node with as many children as a directory can have there: with one more, it would have more
// than 2^32 - 1 names. All else is as empty as it can be without a join. The first name of the leaf, which
// it gives, is that of the object n. Two directories with another salt share no block.
func (f *filesystem) denseDir(salt string, n inode.Number, isDir bool) (dir.Root, string) {
	f.t.Helper()
	s := f.newSparse(0, salt)
	s.isDir = isDir

	// Two leaves of 32,761 bytes do not fit in one, and neither do two nodes with 631 children. 121 is the
	// least number of entries with so many bytes.
	const half = 631
	leaf := dir.Sum{Bytes: 32_761, Count: 121}
	low := dir.Sum{Nodes: half, Bytes: half * leaf.Bytes, Count: half * leaf.Count}
	mid := dir.Sum{Nodes: half, Bytes: half * low.Bytes, Count: half * low.Count}

	tops := cut(dir.Whole(), 64, denseTops-64)
	upper := cut(tops[0], 1024, 236)
	lower := cut(upper[0], 1024, 236)
	var names []string
	for i := range denseNames {
		names = append(names, shortName(i))
	}
	node := s.branchOf(1, upper[0], lower, leaf, s.leafOf(lower[0], n, names))
	node = s.branchOf(2, tops[0], upper, low, node)
	return dirOver(s.branchOf(3, dir.Whole(), tops, mid, node), 3), names[0]
}

// joiningDir is a directory in which the removal of the first name lets two leaves join, and by that two
// nodes at each of the levels 1 and 2. That name is of the file n. What joins fills one block each time. It
// also gives the leaf and the two nodes that the others join.
func (f *filesystem) joiningDir(salt string, n inode.Number) (dir.Root, string, []block.Ref) {
	f.t.Helper()
	s := f.newSparse(0, salt)

	// Of each pair of nodes, one has 1,000 children and the other one 261. One less fits in a node.
	many := func(r dir.Range) []dir.Range { return cut(r, 512, 488) }
	few := func(r dir.Range) []dir.Range { return cut(r, 256, 5) }
	tops := cut(dir.Whole(), 2, 1)
	upper := many(tops[0])
	lower := many(upper[0])
	names := longNames(lower[0], leafNames)
	leaf := s.leafOf(lower[0], n, names)
	small := s.leafOf(lower[1], f.newNumber(), longNames(lower[1], 1))
	node := s.branch(1, upper[0], lower, leaf, small)
	low := s.branch(1, upper[1], few(upper[1]))
	node = s.branch(2, tops[0], upper, node, low)
	mid := s.branch(2, tops[1], few(tops[1]))
	joined := []block.Ref{{Kind: seal.KindDirent, Name: small.Name}, {Kind: seal.KindIndirect, Name: low.Name}, {Kind: seal.KindIndirect, Name: mid.Name}}
	return dirOver(s.branch(3, dir.Whole(), tops, node, mid), 3), names[0], joined
}

// know loads an object of the stored root that no step changed yet. Only a file without data can
// be loaded. An object that is known already, or free, stays as it is.
func (f *filesystem) know(n inode.Number) {
	f.t.Helper()
	if _, ok := f.objects[n]; ok || n == 0 || n > inode.MaxNumber {
		return
	}
	raw, err := f.file.Read(context.Background(), f.root, n)
	f.must(err)
	state, r, err := f.codec.Judge(n, &raw)
	f.must(err)
	if state != inode.StateUsed {
		return
	}
	o := object{record: plain(r)}
	f.objects[n] = o
	if r.Type == vfs.TypeDir && r.Dir == (dir.Root{}) {
		f.names[n], f.below[n] = newListing(), newListing()
	}
	if o.hasData() && f.models[n] == nil {
		if r.Tree.Size != 0 {
			f.fatal("the test names the object %d, which has data and no model", n)
		}
		f.models[n] = newModel(f.slot, 0)
	}
}

// record is the record of an object that is present, without its tree.
func (f *filesystem) record(n inode.Number) inode.Record {
	f.t.Helper()
	f.know(n)
	o, ok := f.objects[n]
	if !ok || o.isGone {
		f.fatal("the test asks for the record of %d, which is not present", n)
	}
	return o.record
}

// avoid is Avoid.
func (f *filesystem) avoid(n inode.Number) {
	f.note("Avoid of %d", n)
	f.avoided[n] = true
	f.sets.Avoid(n)
}

// mayGet checks a number that Create gave to a call (ADR 0068 §13). Raw.
func (f *filesystem) mayGet(c *call, n inode.Number) error {
	what := ""
	switch o, ok := f.objects[n]; {
	case n < 2 || n > inode.MaxNumber:
		what = "is no number for a new object"
	case ok && !o.isGone:
		what = "is in use"
	case f.avoided[n]:
		what = "was given to Avoid"
	case f.once[n]:
		what = "was sealed as new by a point that failed"
	case f.running != nil && f.running.fresh[n]:
		what = "is new in the sealed set"
	}
	for other, held := range f.holders {
		if other != c && held == n {
			what = "is held by another call"
		}
	}
	if what == "" {
		raw, err := f.file.Read(context.Background(), f.root, n)
		if err != nil {
			return fmt.Errorf("Create gives %d, and the stored record cannot be read: %w (ADR 0068 §13)", n, err)
		}
		if raw != (inode.Raw{}) {
			what = "has a stored record"
		}
	}
	if what != "" {
		return fmt.Errorf("Create gives %d, which %s (ADR 0065 §6, ADR 0068 §13)", n, what)
	}
	return nil
}

func (f *filesystem) setCharge(live, sealed int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.live, f.sealed = live, sealed
}

// charge is what Charged or Spend reported last. Raw.
func (f *filesystem) charge() (live, sealed int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.live, f.sealed
}

// note adds a line to the history that a failure prints.
func (f *filesystem) note(format string, args ...any) {
	f.history = append(f.history, "  "+fmt.Sprintf(format, args...))
}

// fatal ends the test, and prints the name and the history.
func (f *filesystem) fatal(format string, args ...any) {
	f.t.Helper()
	f.t.Fatalf("%s\n%s\nthe history:\n%s", fmt.Sprintf(format, args...), f.name, strings.Join(f.history, "\n"))
}

// must is fatal for an error that is not nil.
func (f *filesystem) must(err error) {
	f.t.Helper()
	if err != nil {
		f.fatal("%v", err)
	}
}

// opKind says which method of Step an op calls.
type opKind uint8

const (
	opData opKind = iota // Write or Resize
	opSet
	opCreate
	opFree
	opLink
	opUnlink
	opLookup
	opBelow
)

// errBelow is what the op of isBelow returns if the answer is true, as a RENAME into its own subtree
// does.
var errBelow = errors.New("the new parent lies below the directory that moves")

// created stands for the number that Create gave in the same run of a step.
const created inode.Number = 1<<62 + 1

// op is one call of Write, or of Resize if isResize is true. With another kind it is one call of
// SetRecord, Create, Free, Link, Unlink, Lookup or IsBelow. The last four have the directory in n.
type op struct {
	n        inode.Number
	isResize bool
	off      uint64
	p        []byte
	size     uint64

	kind   opKind
	record inode.Record
	dir    inode.Number // of Create and Free

	name   string
	to     inode.Number // of Link. It can be created. For IsBelow it is top
	toType vfs.FileType
}

// link is a Link of a file, and linkAs one of any type.
func link(d inode.Number, name string, to inode.Number) op {
	return linkAs(d, name, to, vfs.TypeReg)
}

func linkAs(d inode.Number, name string, to inode.Number, t vfs.FileType) op {
	return op{kind: opLink, n: d, name: name, to: to, toType: t}
}

func unlink(d inode.Number, name string) op {
	return op{kind: opUnlink, n: d, name: name}
}

func lookup(d inode.Number, name string) op {
	return op{kind: opLookup, n: d, name: name}
}

// isBelow asks whether d is top or lies below it. If so, the step ends with errBelow.
func isBelow(d, top inode.Number) op {
	return op{kind: opBelow, n: d, to: top}
}

// nameOf is the name of a directory in the one that its Parent names. Each caller of the package must
// keep it there, so a test that lost it is wrong.
func (f *filesystem) nameOf(n inode.Number) string {
	f.t.Helper()
	parent := f.record(n).Parent
	if l := f.names[parent]; l != nil {
		for _, e := range l.entries {
			if e.Number == uint64(n) {
				return e.Name
			}
		}
	}
	f.fatal("the directory %d has no name in its parent %d, so the test itself is wrong", n, parent)
	return ""
}

// move is a RENAME of the directory n into another directory. It keeps its name, and asks before its
// SetRecord.
func (f *filesystem) move(n, to inode.Number) []op {
	f.t.Helper()
	r, name := f.record(n), f.nameOf(n)
	from := r.Parent
	r.Parent = to
	return []op{lookup(from, name), isBelow(to, n), unlink(from, name), linkAs(to, name, n, vfs.TypeDir), setRecord(n, r)}
}

// liesBelow is what IsBelow must say, by the parents that the test knows. It fails for a loop.
func (f *filesystem) liesBelow(d, top inode.Number) bool {
	f.t.Helper()
	at := d
	for range 1000 {
		if at == top {
			return true
		}
		if at == inode.Root {
			return false
		}
		at = f.record(at).Parent
	}
	f.fatal("the parents of %d do not lead to the root directory, so a move has made a loop (ADR 0068 §3)", d)
	return false
}

// firstLinked is the lowest number of an entry whose object no test makes.
const firstLinked inode.Number = 1 << 30

// newNumber is a number for an entry that no other entry has. So no two directories share a leaf.
func (f *filesystem) newNumber() inode.Number {
	f.linked++
	return firstLinked + f.linked
}

// short is a name for a message.
func short(name string) string {
	if len(name) > 40 {
		return fmt.Sprintf("%q and %d more bytes", name[:32], len(name)-32)
	}
	return strconv.Quote(name)
}

func setRecord(n inode.Number, r inode.Record) op {
	return op{kind: opSet, n: n, record: r}
}

func create(d inode.Number, r inode.Record) op {
	return op{kind: opCreate, n: created, record: r, dir: d}
}

func free(n, d inode.Number) op {
	return op{kind: opFree, n: n, dir: d}
}

func write(n inode.Number, off uint64, p []byte) op {
	return op{n: n, off: off, p: p}
}

func resize(n inode.Number, size uint64) op {
	return op{n: n, isResize: true, size: size}
}

func (o op) String() string {
	switch {
	case o.kind == opSet:
		return fmt.Sprintf("SetRecord of %d with type %d, mode %#o", o.n, o.record.Type, o.record.Mode)
	case o.kind == opCreate:
		return fmt.Sprintf("Create in %d with type %d", o.dir, o.record.Type)
	case o.kind == opFree:
		return fmt.Sprintf("Free of %d in %d", o.n, o.dir)
	case o.kind == opLink:
		return fmt.Sprintf("Link of %s in %d to %d with type %d", short(o.name), o.n, o.to, o.toType)
	case o.kind == opUnlink:
		return fmt.Sprintf("Unlink of %s in %d", short(o.name), o.n)
	case o.kind == opLookup:
		return fmt.Sprintf("Lookup of %s in %d", short(o.name), o.n)
	case o.kind == opBelow:
		return fmt.Sprintf("IsBelow of %d and %d", o.n, o.to)
	case o.isResize:
		return fmt.Sprintf("Resize of %d to %d", o.n, o.size)
	}
	what := "data"
	if allZero(o.p) {
		what = "zeros"
	}
	return fmt.Sprintf("Write to %d at %d of %d bytes of %s", o.n, o.off, len(o.p), what)
}

// do is the op in a step. Its number must not be that of created.
func (o op) do(s *change.Step) error {
	switch {
	case o.kind == opSet:
		return s.SetRecord(o.n, o.record)
	case o.kind == opCreate:
		_, err := s.Create(o.dir, o.record)
		return err
	case o.kind == opFree:
		return s.Free(o.n, o.dir)
	case o.kind == opLink:
		return s.Link(o.n, o.name, o.to, o.toType)
	case o.kind == opUnlink:
		return s.Unlink(o.n, o.name)
	case o.kind == opLookup:
		_, _, err := s.Lookup(o.n, o.name)
		return err
	case o.kind == opBelow:
		below, err := s.IsBelow(o.n, o.to)
		if err == nil && below {
			return errBelow
		}
		return err
	case o.isResize:
		return s.Resize(o.n, o.size)
	}
	return s.Write(o.n, o.off, o.p)
}

// with is the op with this number in place of created.
func (o op) with(made inode.Number) op {
	if o.n == created {
		o.n = made
	}
	if o.to == created {
		o.to = made
	}
	return o
}

// run is do for an op that can name created. made is the number of this run of the step, and
// Create sets it. It returns the number of the op's object.
func (o op) run(s *change.Step, made *inode.Number) (inode.Number, error) {
	if o.kind == opCreate {
		n, err := s.Create(o.dir, o.record)
		if err == nil {
			*made = n
		}
		return n, err
	}
	o = o.with(*made)
	return o.n, o.do(s)
}

// after is the size of a file of this size after the op.
func (o op) after(size uint64) uint64 {
	switch {
	case o.isResize:
		return o.size
	case len(o.p) == 0:
		return size
	}
	return max(size, o.off+uint64(len(o.p)))
}

// apply does the op in a model, and says whether it is a change.
func (o op) apply(m *model) bool {
	if o.isResize {
		changed := o.size != m.size
		m.resize(o.size)
		return changed
	}
	m.write(o.off, o.p)
	return len(o.p) > 0
}

// stepOf is a step that does these ops, and returns the first error unchanged.
func stepOf(ops ...op) func(*change.Step) error {
	return func(s *change.Step) error {
		var made inode.Number
		for _, o := range ops {
			if _, err := o.run(s, &made); err != nil {
				return err
			}
		}
		return nil
	}
}

// room is a change.Room that counts the calls of Spend.
type room struct {
	f      *filesystem
	size   int64
	spends int
}

func (r *room) Size() int64 {
	if r.spends > 0 {
		return 0
	}
	return r.size
}

func (r *room) Spend(live, sealed int64) {
	r.spends++
	r.f.setCharge(live, sealed)
}

// call is one step on its way, with its Need. All its methods are raw, and one goroutine uses
// it. A test can call look, handle and apply itself, and do other things between them.
type call struct {
	f    *filesystem
	ctx  context.Context
	need *change.Need
	step func(*change.Step) error
	ops  []op // what finish does in the models

	// room is what the call has. After an ErrRoom it is Charge and extra.
	room, extra int64

	// limit is the number of looks after which the call fails. After each ErrRoom a call fetches all its
	// blocks again, so a step with many names can need more than mostRounds.
	limit int

	rounds, fetches, spends int
	before, after           int64 // the live charge around the last apply
	wrong                   error // what the step itself saw

	// made is the number that Create gave in the last run of a step of f.call, or 0.
	made inode.Number

	// asks counts the fetches of each block after an ErrAgain.
	asks map[block.Ref]int
}

// newCall is a call for any step. It has no room yet.
func (f *filesystem) newCall(step func(*change.Step) error) *call {
	return &call{f: f, ctx: context.Background(), need: f.sets.NewNeed(), step: step, limit: mostRounds}
}

// call is a call for these ops, on copies of their bytes. Its step also checks the counter and
// the sizes against the models, so it is only for a test that does one thing at a time.
func (f *filesystem) call(ops ...op) *call {
	ops = slices.Clone(ops)
	for i := range ops {
		ops[i].p = bytes.Clone(ops[i].p)
		if ops[i].n != created {
			f.know(ops[i].n)
		}
	}
	var c *call
	c = f.newCall(func(s *change.Step) error {
		c.release()
		c.made = 0
		if got := s.Counter(); got != f.counter+1 {
			c.wrong = fmt.Errorf("Step.Counter = %d after %d, want one more (ADR 0065 §8)", got, f.counter)
		}
		state := make(map[inode.Number]expected)
		for _, o := range ops {
			n, err := o.run(s, &c.made)
			if got := errors.Is(err, errBelow); o.kind == opBelow && (got || err == nil) && got != f.liesBelow(o.n, o.to) {
				c.wrong = fmt.Errorf("%v gives %v, want %v, by the newest parents (ADR 0068 §13)", o, got, !got)
			}
			if err != nil {
				return err
			}
			if o.kind == opCreate {
				if err := f.mayGet(c, n); err != nil {
					c.wrong = err
				}
				f.holders[c] = n
			}
			want, ok := state[n]
			if !ok {
				want = f.expected(n)
			}
			want = want.after(o.with(c.made))
			state[n] = want
			if want.names != nil && (o.kind == opLink || o.kind == opUnlink || o.kind == opLookup) {
				e, isThere, err := s.Lookup(n, o.name)
				if err != nil {
					return err
				}
				if wantEntry, wantThere := want.names.find(o.name); e != wantEntry || isThere != wantThere {
					c.wrong = fmt.Errorf("Lookup after %v = %+v, %v, want %+v, %v (ADR 0068 §13)", o, e, isThere, wantEntry, wantThere)
				}
			}
			at, ok, err := s.Object(n)
			if err != nil {
				return err
			}
			if err := want.compare(at, ok); err != nil {
				c.wrong = fmt.Errorf("Object of %d after %v: %w (ADR 0068 §13)", n, o, err)
			}
		}
		return nil
	})
	c.ops = ops
	return c
}

// expected is what Object must give for an object inside a step.
type expected struct {
	isPresent bool
	record    inode.Record
	size      uint64
	names     *overlay // of a directory whose names the test knows. Else nil
}

// expected is the state of an object before a step.
func (f *filesystem) expected(n inode.Number) expected {
	o, ok := f.objects[n]
	want := expected{isPresent: ok && !o.isGone, record: o.record}
	if m := f.models[n]; m != nil && want.isPresent {
		want.size = m.size
	}
	if l := f.names[n]; l != nil && want.isPresent {
		want.names = newOverlay(l)
	}
	return want
}

// after is the state after one more op.
func (e expected) after(o op) expected {
	switch o.kind {
	case opSet:
		e.record = plain(o.record)
	case opCreate:
		e = expected{isPresent: true, record: plain(o.record)}
		if o.record.Type == vfs.TypeDir {
			e.names = newOverlay(newListing())
		}
	case opFree:
		return expected{}
	case opLink:
		if e.names != nil {
			e.names.link(o.name, o.to, o.toType)
		}
	case opUnlink:
		if e.names != nil {
			e.names.unlink(o.name)
		}
	case opLookup, opBelow:
	default:
		e.size = o.after(e.size)
	}
	return e
}

// compare compares what Object gave. The size of a directory is that of its names.
func (e expected) compare(at change.Object, ok bool) error {
	switch {
	case ok != e.isPresent:
		return fmt.Errorf("it is present: %v, want %v", ok, e.isPresent)
	case !ok:
		return nil
	case at.Record != e.record:
		return fmt.Errorf("the record is %+v, want %+v", at.Record, e.record)
	case at.Size != e.size && e.record.Type != vfs.TypeDir:
		return fmt.Errorf("the size is %d, want %d", at.Size, e.size)
	case e.names != nil && (at.Size != e.names.bytes || at.Used != e.names.bytes || int(at.Count) != e.names.count):
		return fmt.Errorf("the directory has Size %d, Used %d and Count %d, want %d, %d and %d", at.Size, at.Used, at.Count, e.names.bytes,
			e.names.bytes, e.names.count)
	}
	return nil
}

// release says that the call holds no number any more, as far as the test knows.
func (c *call) release() {
	if c.made != 0 {
		delete(c.f.holders, c)
	}
}

// drop is Drop. The number of the call goes back.
func (c *call) drop() {
	c.need.Drop()
	c.release()
}

// look does one Look with the room of the call. It checks Charge against that room.
func (c *call) look() error {
	if c.rounds++; c.rounds > c.limit {
		return fmt.Errorf("the call has not ended after %d looks, with a room of %d and a Charge of %d (ADR 0068 §3)", c.limit, c.room,
			c.need.Charge())
	}
	err := c.f.sets.Look(c.ctx, c.need, c.room, c.step)
	charge := c.need.Charge()
	switch {
	case charge < 0:
		return fmt.Errorf("Charge = %d after Look, want at least 0 (ADR 0068 §8)", charge)
	case errors.Is(err, change.ErrRoom) && charge <= c.room:
		return fmt.Errorf("Look says that the room is too small, with a room of %d and a Charge of %d (ADR 0068 §8)", c.room, charge)
	case (err == nil || errors.Is(err, change.ErrAgain)) && charge > c.room:
		return fmt.Errorf("Look = %v with a room of %d and a Charge of %d, want ErrRoom (ADR 0068 §8)", err, c.room, charge)
	}
	return err
}

// handle does what an error of look or apply asks for: a fetch of Refs, or Drop and a larger
// room. It returns every other error unchanged.
func (c *call) handle(err error) error {
	switch {
	case errors.Is(err, change.ErrRoom):
		charge := c.need.Charge()
		c.drop()
		if after := c.need.Charge(); after != charge || len(c.need.Refs()) != 0 {
			return fmt.Errorf("after Drop, Charge is %d and Refs has %d blocks, want %d and none (ADR 0068 §13)", after, len(c.need.Refs()),
				charge)
		}
		c.room = charge + c.extra
		return nil
	case errors.Is(err, change.ErrAgain):
		return c.fetch()
	}
	return err
}

// fetch gets each block of Refs from the store, and hands it over with Got, or its error with
// Lost.
func (c *call) fetch() error {
	refs := slices.Clone(c.need.Refs())
	seen := make(map[block.Ref]bool)
	if c.asks == nil {
		c.asks = make(map[block.Ref]int)
	}
	for _, r := range refs {
		c.asks[r]++
		if seen[r] {
			return fmt.Errorf("Refs names %v twice (ADR 0068 §13)", r)
		}
		seen[r] = true
		c.fetches++
		p, err := c.f.store.Fetch(c.ctx, r)
		if err == nil {
			c.need.Got(r, p)
		} else if err := c.need.Lost(r, err); err != nil {
			return err
		}
	}
	return nil
}

// prepare looks until nothing is missing. The next thing is then apply.
func (c *call) prepare() error {
	for {
		err := c.look()
		if err == nil {
			return nil
		}
		if err := c.handle(err); err != nil {
			c.drop()
			return err
		}
	}
}

// apply does one Apply with the room of the call. It checks the calls of Spend.
func (c *call) apply() (uint64, error) {
	r := &room{f: c.f, size: c.room}
	c.before, _ = c.f.charge()
	set, err := c.f.sets.Apply(c.need, r, c.step)
	c.after, _ = c.f.charge()
	c.spends = r.spends
	switch {
	case err != nil && r.spends != 0:
		return 0, fmt.Errorf("Apply called Spend %d times and returned an error, %v, want no call (ADR 0068 §13)", r.spends, err)
	case r.spends > 1:
		return 0, fmt.Errorf("Apply called Spend %d times, want at most one (ADR 0068 §13)", r.spends)
	case err == nil && c.need.Charge() > c.room:
		return 0, fmt.Errorf("Apply = nil with a room of %d and a Charge of %d, want ErrRoom (ADR 0068 §8)", c.room, c.need.Charge())
	}
	return set, err
}

// run takes the call from where it is to its change, or to an error that ends it.
func (c *call) run() (uint64, error) {
	for {
		if err := c.prepare(); err != nil {
			return 0, err
		}
		set, err := c.apply()
		if err == nil {
			return set, nil
		}
		if err := c.handle(err); err != nil {
			c.drop()
			return 0, err
		}
	}
}

// clobber writes over the bytes of the ops. After Apply the sets have copies (ADR 0068 §13).
func (c *call) clobber() {
	for _, o := range c.ops {
		for i := range o.p {
			o.p[i] = 0xee
		}
	}
}

// finish runs a call of f.call to its end, does its ops in the models, and checks the number
// of the set, Spend, the charge, and all reads.
func (f *filesystem) finish(c *call) uint64 {
	f.t.Helper()
	set, err := c.run()
	if err == nil {
		err = c.wrong
	}
	if err != nil {
		f.fatal("the step %v: %v", c.ops, err)
	}
	changed := false
	f.touched = f.touched[:0]
	for _, o := range c.ops {
		o = o.with(c.made)
		f.touched = append(f.touched, o.n)
		if f.change(o) {
			changed = true
		}
	}
	c.release()
	c.clobber()
	want, spends := f.newest(), 0
	if changed {
		f.counter++
		f.dirty = true
		want, spends = f.number, 1
	}
	if set != want || c.spends != spends {
		f.fatal("Apply of %v gives the set %d and calls Spend %d times, want %d and %d (ADR 0068 §13)", c.ops, set, c.spends, want, spends)
	}
	if most := c.before + c.need.Charge(); c.after > most {
		f.fatal("Apply of %v: the live charge rises from %d to %d, and Charge is %d (ADR 0068 §8)", c.ops, c.before, c.after, c.need.Charge())
	}
	if !f.quiet {
		f.verify(false)
	}
	return set
}

// change does an op in the models and the objects, and says whether it is a change. Each call of
// SetRecord, Create, Free, Link and Unlink is one (ADR 0068 §13).
func (f *filesystem) change(o op) bool {
	switch o.kind {
	case opSet:
		f.objects[o.n] = object{record: plain(o.record)}
	case opCreate:
		made := object{record: plain(o.record)}
		f.objects[o.n] = made
		if made.hasData() {
			f.models[o.n] = newModel(f.slot, 0)
			f.rewritten[o.n] = true
		} else {
			f.names[o.n] = newListing()
		}
	case opFree:
		f.objects[o.n] = object{isGone: true, dir: o.dir}
		delete(f.models, o.n)
		delete(f.rewritten, o.n)
		delete(f.names, o.n)
	case opLink, opUnlink:
		if l := f.names[o.n]; l != nil {
			step := newOverlay(l)
			if o.kind == opLink {
				step.link(o.name, o.to, o.toType)
			} else {
				step.unlink(o.name)
			}
			step.commit()
		}
	case opLookup, opBelow:
		return false
	default:
		if !o.apply(f.models[o.n]) {
			return false
		}
		f.rewritten[o.n] = true
		f.hot[o.n] = o.off / f.slot
		if o.isResize {
			f.hot[o.n] = o.size / f.slot
		}
	}
	return true
}

// do is one whole step.
func (f *filesystem) do(ops ...op) uint64 {
	f.t.Helper()
	f.note("a step: %v", ops)
	return f.finish(f.call(ops...))
}

// newest is what Newest must give.
func (f *filesystem) newest() uint64 {
	switch {
	case f.dirty:
		return f.number
	case f.running != nil:
		return f.running.z.Number()
	}
	return 0
}

// still runs try, which must change nothing: neither a read, nor a number, nor the charge.
func (f *filesystem) still(what string, try func()) {
	f.t.Helper()
	live, sealed := f.sets.Counts()
	liveCharge, sealedCharge := f.charge()
	newest := f.sets.Newest()
	try()
	liveNow, sealedNow := f.sets.Counts()
	liveChargeNow, sealedChargeNow := f.charge()
	if live != liveNow || sealed != sealedNow || liveCharge != liveChargeNow || sealedCharge != sealedChargeNow || newest != f.sets.Newest() {
		f.fatal("%s: Counts, the charges and Newest were %d, %d, %d, %d, %d and are %d, %d, %d, %d, %d, want no change (ADR 0068 §3)", what, live,
			sealed, liveCharge, sealedCharge, newest, liveNow, sealedNow, liveChargeNow, sealedChargeNow, f.sets.Newest())
	}
	f.verify(true)
}

// readView gives the bytes from off to end that a view of that range shows, cut at the end of
// the file, and the size of the file: Parts, then the tree in Root below Keep, else zeros. Raw.
func (f *filesystem) readView(v change.FileView, n inode.Number, off, end uint64) ([]byte, uint64, error) {
	ctx := context.Background()
	raw, err := f.file.Read(ctx, v.Root, n)
	if err != nil {
		return nil, 0, fmt.Errorf("the record of %d in the Root of its view: %w (ADR 0068 §1)", n, err)
	}
	state, record, err := f.codec.Judge(n, &raw)
	want := inode.StateUsed
	if v.IsNew {
		// Its tree begins with the zero root, which is that of the zero record.
		want = inode.StateFree
		record = inode.Record{}
	}
	if err != nil || state != want {
		return nil, 0, fmt.Errorf("the record of %d in the Root of its view is %v, %v, and the view has IsNew %v (ADR 0068 §1)", n, state, err,
			v.IsNew)
	}
	if v.IsGone || v.IsNew && !v.HasSize {
		return nil, 0, fmt.Errorf("the view of %d has IsGone %v, IsNew %v and HasSize %v, want an object with data (ADR 0068 §13)", n, v.IsGone,
			v.IsNew, v.HasSize)
	}
	size := record.Tree.Size
	if v.HasSize {
		size = v.Size
	}
	keep := min(v.Keep, record.Tree.Size)
	end = min(end, size)
	if off >= end {
		if len(v.Parts) > 0 {
			return nil, 0, fmt.Errorf("a view past the end of %d has %d Parts, want none (ADR 0068 §13)", n, len(v.Parts))
		}
		return nil, size, nil
	}
	out := make([]byte, end-off)
	var gaps []tree.Part
	at := off
	gap := func(to uint64) {
		if to = min(to, keep); at < to {
			gaps = append(gaps, tree.Part{Off: at, P: out[at-off : to-off]})
		}
	}
	for _, p := range v.Parts {
		stop := p.Off + uint64(len(p.P))
		if p.Off < at || stop > end {
			return nil, 0, fmt.Errorf("a view of %d from %d to %d has a Part from %d to %d after byte %d (ADR 0068 §13)", n, off, end, p.Off, stop, at)
		}
		gap(p.Off)
		copy(out[p.Off-off:], p.P)
		at = stop
	}
	gap(end)
	if len(gaps) > 0 {
		if err := f.data.ReadAt(ctx, record.Tree, gaps); err != nil {
			return nil, 0, fmt.Errorf("ReadAt below the Keep of a view of %d: %w (ADR 0068 §1)", n, err)
		}
	}
	return out, size, nil
}

// compare checks that a view shows the bytes of the model from off to end. Raw, if nobody
// changes the model.
func (f *filesystem) compare(v change.FileView, n inode.Number, m *model, off, end uint64) error {
	got, size, err := f.readView(v, n, off, end)
	if err != nil {
		return err
	}
	if size != m.size {
		return fmt.Errorf("the size of %d is %d, want %d (ADR 0068 §1)", n, size, m.size)
	}
	want := m.read(off, end)
	if bytes.Equal(got, want) {
		return nil
	}
	i := 0
	for got[i] == want[i] {
		i++
	}
	at := off + uint64(i)
	return fmt.Errorf("byte %d of %d, in slot %d, reads as %#x, want %#x. The view has Keep %d, Size %d, HasSize %v and %d Parts (ADR 0068 §1)",
		at, n, at/f.slot, got[i], want[i], v.Keep, v.Size, v.HasSize, len(v.Parts))
}

// windows are the slots of a file that a check reads: all, if full is true or the file is
// small. Else those near the last change, near the first border of two nodes, at the end, and
// at a place that moves.
func (f *filesystem) windows(n inode.Number, m *model, full bool) []run {
	slots := m.count()
	if full || slots <= smallFile {
		var all []run
		for first := uint64(0); first <= slots; first += 512 {
			all = append(all, run{first, min(first+512, slots+1)})
		}
		return all
	}
	f.turn += 97
	var some []run
	for _, i := range []uint64{f.hot[n], nodeSlots, slots, f.turn % slots} {
		first := min(i, slots)
		first -= min(first, 2)
		some = append(some, run{first, first + 5})
	}
	return some
}

// reads compares the files of models with what sets show.
func (f *filesystem) reads(sets *change.Sets, models map[inode.Number]*model, full bool) error {
	for _, n := range slices.Sorted(maps.Keys(models)) {
		m := models[n]
		for _, w := range f.windows(n, m, full) {
			off, end := w.first*f.slot, w.end*f.slot
			if err := f.compare(sets.ViewFile(n, off, end), n, m, off, end); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkObject compares an object with what sets show of it: IsNew, IsGone and its record, which is
// that of the view or else the stored one. Raw.
func (f *filesystem) checkObject(sets *change.Sets, n inode.Number, want object) error {
	v := sets.ViewObject(n)
	raw, err := f.file.Read(context.Background(), v.Root, n)
	if err != nil {
		return fmt.Errorf("the record of %d in the Root of its view: %w (ADR 0068 §1)", n, err)
	}
	state, stored, err := f.codec.Judge(n, &raw)
	if err != nil {
		return fmt.Errorf("the record of %d in the Root of its view: %w (ADR 0068 §1)", n, err)
	}
	inRoot := state == inode.StateUsed
	what := ""
	switch {
	case !v.IsGone && !inRoot && !v.IsNew:
		// Neither the sets nor the root have it.
		if !want.isGone || v.HasRecord || v.HasSize {
			what = "is unknown"
		}
	case v.IsNew == inRoot:
		what = "is new and stored, or neither"
	case v.IsGone != want.isGone:
		what = "is gone, or is not"
	case v.IsGone && (v.HasRecord || v.HasSize || v.Size != 0 || v.Added != 0 || v.Bytes != 0 || v.Count != 0):
		what = "is gone and still has something"
	case v.IsNew && !v.IsGone && !v.HasRecord:
		what = "is new and has no record"
	}
	if what != "" {
		return fmt.Errorf("the object %d %s: the view has IsNew %v, IsGone %v, HasRecord %v, HasSize %v, Size %d, and it is in the Root: %v. "+
			"The test has it as gone: %v (ADR 0068 §13)", n, what, v.IsNew, v.IsGone, v.HasRecord, v.HasSize, v.Size, inRoot, want.isGone)
	}
	if want.isGone {
		return nil
	}
	got := plain(stored)
	if v.HasRecord {
		got = plain(v.Record)
	}
	if got != want.record {
		return fmt.Errorf("the record of %d is %+v, want %+v (ADR 0068 §1)", n, got, want.record)
	}
	return nil
}

// checkObjects compares objects with what sets show: all if full is true or if they are few, and
// else those of the last step, those of also, and some that change from call to call. It leaves out
// a file without a model, which the test has forgotten.
func (f *filesystem) checkObjects(sets *change.Sets, objects map[inode.Number]object, models map[inode.Number]*model, full bool,
	also ...inode.Number) error {
	numbers := slices.Sorted(maps.Keys(objects))
	if !full && len(numbers) > 16 {
		some := append(slices.Clone(f.touched), also...)
		for range 8 {
			f.turn++
			some = append(some, numbers[f.turn%uint64(len(numbers))])
		}
		numbers = some
	}
	for _, n := range numbers {
		o, ok := objects[n]
		if !ok || o.hasData() && models[n] == nil {
			continue
		}
		if err := f.checkObject(sets, n, o); err != nil {
			return err
		}
	}
	return nil
}

// storedNames reads the names that a root of a directory has, one time for each of the last roots.
// The result is a copy.
func (f *filesystem) storedNames(r dir.Root) (*listing, error) {
	if l := f.walked[r]; l != nil {
		return l.clone(), nil
	}
	l := newListing()
	err := f.dirs.Walk(context.Background(), r, func(i dir.Item) (bool, error) {
		for _, e := range i.Entries {
			l.set(e.Cookie, e)
		}
		return true, i.Err
	})
	if err != nil {
		return nil, err
	}
	if f.walked == nil || len(f.walked) > 30 {
		f.walked = make(map[dir.Root]*listing)
	}
	f.walked[r] = l
	return l.clone(), nil
}

// readNames reads a directory as sets show it: the stored names in the Root of the view, and the
// changes of ViewDir in pages of most. It gives the changes too.
func (f *filesystem) readNames(sets *change.Sets, d inode.Number, most int) (*listing, []dir.Change, error) {
	var changes []dir.Change
	v := sets.ViewDir(d, 0, most)
	for page := v; ; {
		if len(page.Changes) > most || page.More && len(page.Changes) != most || page.ObjectView != v.ObjectView {
			return nil, nil, fmt.Errorf("a page of ViewDir of %d has %d changes, More %v and the view %+v, want at most %d, just that if More is "+
				"true, and the view of the first page, %+v (ADR 0068 §13)", d, len(page.Changes), page.More, page.ObjectView, most, v.ObjectView)
		}
		changes = append(changes, page.Changes...)
		if !page.More {
			break
		}
		page = sets.ViewDir(d, changes[len(changes)-1].Cookie, most)
		if len(page.Changes) == 0 {
			return nil, nil, fmt.Errorf("ViewDir of %d says that there is more, and the next page is empty (ADR 0068 §13)", d)
		}
	}
	raw, err := f.file.Read(context.Background(), v.Root, d)
	if err != nil {
		return nil, nil, fmt.Errorf("the record of %d in the Root of its view: %w (ADR 0068 §1)", d, err)
	}
	state, record, err := f.codec.Judge(d, &raw)
	if err != nil || v.IsGone || v.IsNew != (state == inode.StateFree) {
		return nil, nil, fmt.Errorf("the record of %d in the Root of its view is %v, %v, and the view has IsNew %v and IsGone %v (ADR 0068 §13)", d,
			state, err, v.IsNew, v.IsGone)
	}
	if v.IsNew {
		record = inode.Record{}
	}
	l, err := f.storedNames(record.Dir)
	if err != nil {
		return nil, nil, fmt.Errorf("the stored names of %d: %w (ADR 0066 §11)", d, err)
	}
	last := uint64(0)
	for _, c := range changes {
		if c.Cookie <= last || c.Old != l.entries[c.Cookie] || c.Old == c.New {
			return nil, nil, fmt.Errorf("ViewDir of %d has the change %+v after the cookie %#x, want ascending cookies, an Old that Root has, "+
				"which is %+v, and another New (ADR 0068 §13)", d, c, last, l.entries[c.Cookie])
		}
		last = c.Cookie
	}
	for _, c := range changes {
		l.set(c.Cookie, c.New)
	}
	if int64(l.bytes) != int64(record.Dir.Size)+v.Bytes || int64(len(l.entries)) != int64(record.Dir.Count)+v.Count {
		return nil, nil, fmt.Errorf("the view of %d has Bytes %d and Count %d over %d and %d, want %d and %d in all (ADR 0068 §13)", d, v.Bytes,
			v.Count, record.Dir.Size, record.Dir.Count, l.bytes, len(l.entries))
	}
	return l, changes, nil
}

// checkNames compares directories with what sets show: all if full is true, and else those of the
// last step, those of also, and some small ones.
func (f *filesystem) checkNames(sets *change.Sets, names map[inode.Number]*listing, full bool, also ...inode.Number) error {
	numbers := slices.Sorted(maps.Keys(names))
	if !full {
		f.turn++
		first := f.turn
		some := uint64(max(1, len(numbers)/8))
		kept := numbers[:0]
		for i, d := range numbers {
			isTurn := (uint64(i)+first)%some == 0 && len(names[d].entries) <= 64
			if isTurn || slices.Contains(f.touched, d) || slices.Contains(also, d) {
				kept = append(kept, d)
			}
		}
		numbers = kept
	}
	for _, d := range numbers {
		want := names[d]
		most := 1000
		if len(want.entries) < 300 {
			f.turn++
			most = []int{1000, 7, 64}[f.turn%3]
		}
		got, _, err := f.readNames(sets, d, most)
		if err != nil {
			return err
		}
		if wrong := differences(want, got); len(wrong) > 0 {
			return fmt.Errorf("the directory %d has %d wrong names, the first one is %+v, where Old is what the test has (ADR 0068 §1)", d, len(wrong),
				wrong[0])
		}
	}
	return nil
}

// isStored says whether the stored root has an object. It reads each record one time, since bareEnd notes what a
// point changes. For a root that a test has set itself, it reads all again.
func (f *filesystem) isStored(n inode.Number) bool {
	f.t.Helper()
	if f.inRoot == nil || f.inRootOf != f.root {
		f.inRoot, f.inRootOf = make(map[inode.Number]bool), f.root
	}
	is, ok := f.inRoot[n]
	if !ok {
		raw, err := f.file.Read(context.Background(), f.root, n)
		f.must(err)
		// A record that nobody can judge is one that is stored.
		state, _, err := f.codec.Judge(n, &raw)
		is = err != nil || state == inode.StateUsed
		f.inRoot[n] = is
	}
	return is
}

// checkInodes checks Totals.Inodes: the number of the stored root, and what the changes add to it and take from it
// (ADR 0069). It does not count all objects, since the root of some tests has made up totals.
func (f *filesystem) checkInodes() {
	f.t.Helper()
	count := int64(f.root.Inodes)
	for n, o := range f.objects {
		switch isStored := f.isStored(n); {
		case !o.isGone && !isStored:
			count++
		case o.isGone && isStored:
			count--
		}
	}
	if got, want := f.sets.Totals().Inodes, uint64(max(count, 0)); got != want {
		f.fatal("Totals has %d inodes, want %d, over %d in the stored root (ADR 0069)", got, want, f.root.Inodes)
	}
}

// verify checks that every file reads as its model, the objects, the names, Newest and Counts, and the number of
// objects. If full is false, it reads only some windows of a file that is not small, and some objects.
func (f *filesystem) verify(full bool) {
	f.t.Helper()
	if err := f.reads(f.sets, f.models, full); err != nil {
		f.fatal("%v", err)
	}
	if err := f.checkObjects(f.sets, f.objects, f.models, full); err != nil {
		f.fatal("%v", err)
	}
	if err := f.checkNames(f.sets, f.names, full); err != nil {
		f.fatal("%v", err)
	}
	if got, want := f.sets.Newest(), f.newest(); got != want {
		f.fatal("Newest = %d, want %d (ADR 0068 §13)", got, want)
	}
	if live, sealed := f.sets.Counts(); live > 0 != f.dirty || sealed > 0 != (f.running != nil) {
		f.fatal("Counts = %d, %d, want changes in the live set: %v, and in the sealed set: %v (ADR 0068 §13)", live, sealed, f.dirty,
			f.running != nil)
	}
	f.checkInodes()
}

// letGo judges one part of the held blocks, and says whether there is more.
func (f *filesystem) letGo() bool {
	more := f.sets.LetGo()
	f.note("LetGo gives %v", more)
	f.letting = more
	return more
}

// letGoAll calls LetGo until it gives false.
func (f *filesystem) letGoAll() {
	f.t.Helper()
	f.note("LetGo to its end")
	f.must(drain(f.sets))
	f.letting = false
}

// drain calls LetGo until it gives false. Raw.
func drain(sets *change.Sets) error {
	for range 10_000 {
		if !sets.LetGo() {
			return nil
		}
	}
	return errors.New("LetGo still says that there is more after 10,000 parts (ADR 0068 §3)")
}

// splicedFile is what a point made of one file.
type splicedFile struct {
	number    inode.Number
	old, next tree.Root
	edit      tree.Edit
}

// splicedDir is what a point made of one directory.
type splicedDir struct {
	number    inode.Number
	old, next dir.Root
}

// point is one consistency point (ADR 0068 §4). Its Splice, Check and Edit get only blocks
// that the sealed set holds.
type point struct {
	f     *filesystem
	z     *change.Sealed
	held  *heldBlocks
	want  map[inode.Number]*model // the state at the seal
	built bool

	// objects is the state at the seal too. fresh has the objects that the set made, also those that
	// it freed again. once is that of the filesystem before the seal.
	objects map[inode.Number]object
	fresh   map[inode.Number]bool
	once    map[inode.Number]bool

	// rewritten is that of the filesystem before the seal.
	rewritten map[inode.Number]bool

	// names is the state at the seal too.
	names map[inode.Number]*listing

	// letsGoFirst is that of the filesystem.
	letsGoFirst bool

	// swap, if it is not nil, gives other blocks in place of those that Splice made of a directory.
	swap func(d inode.Number, root dir.Root, blocks []tree.Block) (dir.Root, []tree.Block)

	// numbers are those of Records, as build found them.
	numbers []inode.Number

	// between, if it is not nil, runs between two steps of build.
	between func()

	// What build made.
	files     []splicedFile
	dirs      []splicedDir
	inodeEdit tree.Edit
	root      inode.FileRecord
	made      []tree.Block
}

// pointOf is a point for a sealed set. Several can work on one set at the same time. Raw.
func (f *filesystem) pointOf(z *change.Sealed) *point {
	return &point{f: f, z: z, held: &heldBlocks{z: z}, letsGoFirst: f.letsGoFirst}
}

// seal seals the live set, and checks the number and the counter. It gives nil if the live set
// is empty or if a point runs.
func (f *filesystem) seal() *point {
	f.t.Helper()
	z := f.sets.Seal()
	if want := f.dirty && f.running == nil; (z != nil) != want {
		f.fatal("Seal gives a set: %v, want %v (ADR 0068 §13)", z != nil, want)
	}
	if z == nil {
		return nil
	}
	f.note("the seal of set %d", f.number)
	if z.Number() != f.number || z.Counter() != f.counter || z.Root() != f.root {
		f.fatal("the sealed set has the number %d, the counter %d and the root %+v, want %d, %d and %+v (ADR 0068 §2)", z.Number(), z.Counter(),
			z.Root(), f.number, f.counter, f.root)
	}
	p := f.pointOf(z)
	p.want = make(map[inode.Number]*model)
	for n, m := range f.models {
		p.want[n] = m.clone()
	}
	p.objects = maps.Clone(f.objects)
	p.fresh = make(map[inode.Number]bool)
	for _, s := range z.Records() {
		raw, err := f.file.Read(context.Background(), f.root, s.Number)
		f.must(err)
		if raw == (inode.Raw{}) {
			p.fresh[s.Number] = true
		}
	}
	p.once, f.once = f.once, make(map[inode.Number]bool)
	p.rewritten, f.rewritten = f.rewritten, make(map[inode.Number]bool)
	var files []inode.Number
	for _, s := range z.Files() {
		files = append(files, s.Number)
	}
	if want := slices.Sorted(maps.Keys(p.rewritten)); !slices.Equal(files, want) {
		f.fatal("Files of the sealed set has the objects %v, want %v, those with changed data and the new ones (ADR 0068 §13)", files, want)
	}
	p.names = make(map[inode.Number]*listing)
	for d, l := range f.names {
		p.names[d] = l.clone()
	}
	f.checkSealedDirs(p)
	f.number++
	f.dirty = false
	f.running = p
	return p
}

// checkSealedDirs checks that Dirs has just the directories whose names differ from those of the
// stored root, each with just the changes that make the difference (ADR 0068 §13).
func (f *filesystem) checkSealedDirs(p *point) {
	f.t.Helper()
	got := p.z.Dirs()
	for _, d := range slices.Sorted(maps.Keys(p.names)) {
		want := differences(f.below[d], p.names[d])
		if len(want) == 0 {
			continue
		}
		if len(got) == 0 || got[0].Number != d {
			f.fatal("Dirs has %d more directories, and the next one is not %d, which has %d changed names (ADR 0068 §13)", len(got), d, len(want))
		}
		if got[0].IsNew != p.fresh[d] || !slices.Equal(got[0].Changes, want) {
			f.fatal("Dirs has %d with IsNew %v and %d changes, want %v and %d changes, or others of them (ADR 0068 §13)", d, got[0].IsNew,
				len(got[0].Changes), p.fresh[d], len(want))
		}
		got = got[1:]
	}
	if len(got) > 0 {
		f.fatal("Dirs has %d with %d changes, and no name of it differs from the stored root, or it is gone (ADR 0068 §13)", got[0].Number,
			len(got[0].Changes))
	}
}

// pause runs between.
func (p *point) pause() {
	if p.between != nil {
		p.between()
	}
}

// record reads a record of the stored root below the sealed set, from the held blocks. It is a
// used one or a free one.
func (p *point) record(file *inode.File, n inode.Number) (inode.Raw, inode.State, inode.Record, error) {
	what := fmt.Sprintf("the read of record %d at the point", n)
	raw, err := file.Read(context.Background(), p.z.Root(), n)
	if err := p.held.fault(what, err); err != nil {
		return raw, 0, inode.Record{}, err
	}
	state, r, err := p.f.codec.Judge(n, &raw)
	if err != nil {
		return raw, state, r, fmt.Errorf("%s gives %v, %w, want a used record or a free one", what, state, err)
	}
	if state == inode.StateFree {
		r = inode.Record{}
	}
	return raw, state, r, nil
}

// step makes the new record of an object: the step of ADR 0065 §6 that the stored record asks for.
// root is the new tree, or nil if Files does not have the object.
func (p *point) step(s change.SealedRecord, raw inode.Raw, state inode.State, stored inode.Record, root *tree.Root) (inode.Raw, error) {
	isStored := state == inode.StateUsed
	switch {
	case s.IsFree && (s.HasRecord || root != nil):
		return raw, fmt.Errorf("the freed object %d has HasRecord %v, and is in Files: %v, want neither (ADR 0068 §13)", s.Number, s.HasRecord,
			root != nil)
	case s.IsFree && isStored:
		return p.f.codec.Release(s.Number, &raw)
	case s.IsFree:
		return inode.Raw{}, nil
	case !isStored && !s.HasRecord:
		return raw, fmt.Errorf("the new object %d has no record in Records (ADR 0068 §13)", s.Number)
	case !isStored && root == nil && s.Record.Type != vfs.TypeDir:
		return raw, fmt.Errorf("Files leaves out the new object %d of type %d (ADR 0068 §13)", s.Number, s.Record.Type)
	}
	r := stored
	if s.HasRecord {
		r = plain(s.Record)
		r.Tree, r.Dir = stored.Tree, stored.Dir
	}
	if root != nil {
		r.Tree = *root
	}
	if i := p.dirOf(s.Number); i >= 0 {
		r.Dir = p.dirs[i].next
	}
	if isStored {
		return p.f.codec.Change(s.Number, &raw, r)
	}
	return p.f.codec.Allocate(s.Number, &raw, r)
}

// dirOf is the index of a directory in dirs, or -1.
func (p *point) dirOf(d inode.Number) int {
	return slices.IndexFunc(p.dirs, func(s splicedDir) bool { return s.number == d })
}

// buildDirs makes the new trees of all changed directories. Raw.
func (p *point) buildDirs(file *inode.File) error {
	ctx := context.Background()
	dirs, err := dir.New(p.held, hasher{})
	if err != nil {
		return err
	}
	last := inode.Number(0)
	for _, s := range p.z.Dirs() {
		if s.Number <= last {
			return fmt.Errorf("Dirs has %d after %d, want ascending numbers (ADR 0068 §13)", s.Number, last)
		}
		last = s.Number
		_, state, r, err := p.record(file, s.Number)
		if err != nil {
			return err
		}
		if s.IsNew != (state == inode.StateFree) {
			return fmt.Errorf("Dirs has %d with IsNew %v, and its record in Sealed.Root is %v (ADR 0068 §13)", s.Number, s.IsNew, state)
		}
		p.pause()
		root, blocks, err := dirs.Splice(ctx, r.Dir, s.Changes)
		if err := p.held.fault(fmt.Sprintf("Splice of the directory %d", s.Number), err); err != nil {
			return err
		}
		p.pause()
		err = dirs.Check(ctx, r.Dir, s.Changes, root, blocks)
		if err := p.held.fault(fmt.Sprintf("Check of the directory %d", s.Number), err); err != nil {
			return err
		}
		if p.swap != nil {
			root, blocks = p.swap(s.Number, root, blocks)
		}
		p.dirs = append(p.dirs, splicedDir{s.Number, r.Dir, root})
		p.made = append(p.made, blocks...)
	}
	return nil
}

// build makes the new trees of all changed files and directories, their records and the new inode
// file, each with Splice and Check. It stores nothing. Raw.
func (p *point) build() error {
	if p.letsGoFirst {
		if err := drain(p.f.sets); err != nil {
			return err
		}
	}
	ctx := context.Background()
	at := p.z.Root()
	data, err := tree.New(p.held, p.f.layout)
	if err != nil {
		return err
	}
	inodes, err := tree.New(p.held, tree.InodeFileLayout())
	if err != nil {
		return err
	}
	file, err := inode.NewFile(p.held, p.f.codec)
	if err != nil {
		return err
	}
	next := make(map[inode.Number]tree.Root)
	last := inode.Number(0)
	for _, s := range p.z.Files() {
		if s.Number <= last {
			return fmt.Errorf("Files has %d after %d, want ascending numbers (ADR 0068 §13)", s.Number, last)
		}
		last = s.Number
		_, state, r, err := p.record(file, s.Number)
		if err != nil {
			return err
		}
		if s.IsNew != (state == inode.StateFree) {
			return fmt.Errorf("Files has %d with IsNew %v, and its record in Sealed.Root is %v (ADR 0068 §13)", s.Number, s.IsNew, state)
		}
		if s.Edit.Keep > min(r.Tree.Size, s.Edit.Size) {
			return fmt.Errorf("the Edit of %d has Keep %d and Size %d, and the file has %d bytes in Sealed.Root, want a Keep above neither "+
				"(ADR 0068 §1)", s.Number, s.Edit.Keep, s.Edit.Size, r.Tree.Size)
		}
		p.pause()
		root, blocks, err := data.Splice(ctx, r.Tree, s.Edit)
		if err := p.held.fault(fmt.Sprintf("Splice of %d", s.Number), err); err != nil {
			return err
		}
		p.pause()
		err = data.Check(ctx, r.Tree, s.Edit, root, blocks)
		if err := p.held.fault(fmt.Sprintf("Check of %d", s.Number), err); err != nil {
			return err
		}
		next[s.Number] = root
		p.files = append(p.files, splicedFile{s.Number, r.Tree, root, s.Edit})
		p.made = append(p.made, blocks...)
	}
	if err := p.buildDirs(file); err != nil {
		return err
	}
	p.pause()
	var changed []inode.Changed
	last = 0
	dirsLeft := len(p.dirs)
	for _, s := range p.z.Records() {
		if s.Number <= last {
			return fmt.Errorf("Records has %d after %d, want ascending numbers (ADR 0068 §13)", s.Number, last)
		}
		last = s.Number
		p.numbers = append(p.numbers, s.Number)
		raw, state, r, err := p.record(file, s.Number)
		if err != nil {
			return err
		}
		var newTree *tree.Root
		if root, ok := next[s.Number]; ok {
			newTree = &root
			delete(next, s.Number)
		}
		if p.dirOf(s.Number) >= 0 {
			if dirsLeft--; s.IsFree {
				return fmt.Errorf("Dirs has the freed directory %d (ADR 0068 §13)", s.Number)
			}
		}
		if raw, err = p.step(s, raw, state, r, newTree); err != nil {
			return fmt.Errorf("the new record of %d: %w (ADR 0065 §6)", s.Number, err)
		}
		changed = append(changed, inode.Changed{Number: s.Number, Raw: raw})
	}
	if len(next) > 0 {
		return fmt.Errorf("Records leaves out %d objects of Files, want each of them (ADR 0068 §13)", len(next))
	}
	if dirsLeft != 0 {
		return fmt.Errorf("Records leaves out %d objects of Dirs, want each of them (ADR 0068 §13)", dirsLeft)
	}
	e, count, total, err := file.Edit(ctx, at, changed)
	if err := p.held.fault("Edit of the inode file", err); err != nil {
		return err
	}
	p.pause()
	root, blocks, err := inodes.Splice(ctx, at.Tree, e)
	if err := p.held.fault("Splice of the inode file", err); err != nil {
		return err
	}
	p.pause()
	err = inodes.Check(ctx, at.Tree, e, root, blocks)
	if err := p.held.fault("Check of the inode file", err); err != nil {
		return err
	}
	p.inodeEdit = e
	p.root = inode.FileRecord{Tree: root, Inodes: count, Bytes: total}
	p.made = append(p.made, blocks...)
	p.built = true
	return nil
}

// commit lets go of the rest of the last point, stores the new blocks, and ends the point. Raw.
func (p *point) commit() error {
	// All parts are done before the next point ends (ADR 0068 §3).
	if err := drain(p.f.sets); err != nil {
		return err
	}
	for _, b := range p.made {
		p.f.store.put(b.Ref, b.Plaintext)
	}
	p.f.sets.End(p.z, p.root, p.made)
	return nil
}

// make is build for a test that does one thing at a time.
func (p *point) make() {
	p.f.t.Helper()
	p.f.note("the trees of the point")
	p.f.must(p.build())
}

// bareEnd is end without its checks, after make.
func (p *point) bareEnd() {
	f := p.f
	f.t.Helper()
	f.note("the point is stored")
	f.must(p.commit())
	if f.inRoot != nil && f.inRootOf == f.root {
		for n, o := range p.objects {
			f.inRoot[n] = !o.isGone
		}
		f.inRootOf = p.root
	}
	f.root, f.running, f.letting = p.root, nil, true
	for d, l := range p.names {
		f.below[d] = l
	}
	for d := range f.below {
		if p.objects[d].isGone {
			delete(f.below, d)
		}
	}
}

// end ends the point as a stored one, after make if that was not called. New Sets on the new
// root must read the state at the seal.
func (p *point) end() {
	f := p.f
	f.t.Helper()
	if !p.built {
		p.make()
	}
	p.bareEnd()
	sets := f.newSets(p.root, p.z.Counter(), nil)
	err := f.reads(sets, p.want, false)
	if err == nil {
		err = f.checkObjects(sets, p.objects, p.want, false, p.numbers...)
	}
	if err == nil {
		var changed []inode.Number
		for _, s := range p.dirs {
			changed = append(changed, s.number)
		}
		err = f.checkNames(sets, p.names, false, changed...)
	}
	if err != nil {
		f.fatal("new Sets on the stored root, which must have the state at the seal: %v", err)
	}
	if f.forget {
		p.forget()
	}
	if !f.quiet {
		f.verify(false)
	}
}

// forget drops blocks of the inode file that were replaced some points ago.
func (p *point) forget() {
	f := p.f
	for _, c := range p.inodeEdit.Chunks {
		if old, ok := f.leaves[c.Index]; ok {
			f.old = append(f.old, old)
		}
		f.leaves[c.Index] = refOf(seal.KindInodeFile, c.Data)
	}
	for ; len(f.old) > 16; f.old = f.old[1:] {
		isNewest := false
		for _, r := range f.leaves {
			isNewest = isNewest || r == f.old[0]
		}
		if !isNewest {
			f.store.drop(f.old[0])
		}
	}
}

// giveBack ends the point as a failed one.
func (p *point) giveBack() {
	f := p.f
	f.t.Helper()
	f.note("the point fails, and its set is given back")
	f.sets.GiveBack(p.z)
	for n := range p.fresh {
		// One that the set freed again was never in the point as a new object.
		if !p.objects[n].isGone {
			f.once[n] = true
		}
	}
	maps.Copy(f.once, p.once)
	for n := range p.rewritten {
		if !f.objects[n].isGone {
			f.rewritten[n] = true
		}
	}
	f.running, f.dirty = nil, true
	if !f.quiet {
		f.verify(false)
	}
}

// point does a whole point that is stored. It gives nil if the live set is empty.
func (f *filesystem) point() *point {
	f.t.Helper()
	p := f.seal()
	if p != nil {
		p.end()
	}
	return p
}

// settle ends the running point, stores all changes, and lets go of all blocks. Then every file
// reads as its model, nothing is charged, Totals has the bytes of the stored root, and nobody has changed a block of
// the store.
func (f *filesystem) settle() {
	f.t.Helper()
	if f.running != nil {
		f.running.end()
	}
	f.point()
	f.letGoAll()
	f.verify(true)
	if live, sealed := f.charge(); live != 0 || sealed != 0 {
		f.fatal("two empty sets that have let go of all blocks are charged %d and %d, want 0 and 0 (ADR 0068 §8)", live, sealed)
	}
	if got := f.sets.Totals().Bytes; got != f.root.Bytes {
		f.fatal("Totals has %d bytes over two empty sets, want the %d of the stored root (ADR 0069)", got, f.root.Bytes)
	}
	f.must(f.store.intact())
}
