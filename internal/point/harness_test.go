package point

// The harness of the tests of internal/point, part P6a of ADR 0068. It has:
//
//   - testClock, a clock that a test moves;
//   - testBlocks, a tree.Blocks over a map, with faults and with fetches that wait;
//   - testStore, a Store of which only Durable may be called;
//   - testLog, which keeps what is logged;
//   - testFS, a stored filesystem in memory with its Points, and what a test does with them;
//   - testNotes, the runs of a step and the room that its call had in each;
//   - testStop, a step that stops in its first run;
//   - testBuilt, what one run of build gave, and the end of a point after it;
//   - testRunner, the one goroutine that runs points while calls wait for room.
//
// Each package-level name here begins with test, so that no name of the code can be the same.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/budget"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

const (
	testKiB = 1 << 10
	testMiB = 1 << 20

	// testLeast is the least B with chunks of up to 1 MiB (ADR 0068 §8). B stays there in these tests.
	testLeast int64 = 5 * testMiB

	// testFirst is the least request of a call that has not seen all that it needs (ADR 0068 §13).
	testFirst int64 = 2 * testMiB

	// testLimit ends each wait for something that must happen.
	testLimit = 20 * time.Second

	// testPause is a wait that shows that something does not happen. If it is too short, a fault can
	// get through, and sound code never fails.
	testPause = 50 * time.Millisecond

	// testCounter is the counter of change of the stored root.
	testCounter uint64 = 7

	// testLinked and those after it are numbers of entries whose objects no test makes.
	testLinked inode.Number = 1 << 30

	// The three messages that are logged (ADR 0068 §13).
	testLostLine  = "a creation goes on without a block of the inode file that could not be read"
	testFaultLine = "a call broke a contract inside strata and changed nothing"
	testHeldLine  = "a consistency point fetches a block that it should hold"
)

var (
	testErrOwn  = errors.New("an error of the caller")
	testErrGone = errors.New("the object is not there")
	testErrMove = errors.New("this step moves a directory to another parent")
)

// testStart is what the clock of a test shows first.
var testStart = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

// testNoise is 2 MiB of fixed bytes of which none is 0. Nobody may change it.
var testNoise = sync.OnceValue(func() []byte {
	rng := rand.New(rand.NewPCG(68, 6))
	p := make([]byte, 2*testMiB)
	for i := 0; i < len(p); i += 8 {
		binary.LittleEndian.PutUint64(p[i:], rng.Uint64()|0x0101010101010101)
	}
	return p
})

// testUntil waits until cond is true.
func testUntil(t testing.TB, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(testLimit)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("this did not happen in %v: %s", testLimit, what)
		}
		runtime.Gosched()
	}
}

// testGet receives from c.
func testGet[T any](t testing.TB, what string, c <-chan T) T {
	t.Helper()
	timer := time.NewTimer(testLimit)
	defer timer.Stop()
	select {
	case v := <-c:
		return v
	case <-timer.C:
		t.Fatalf("this did not happen in %v: %s", testLimit, what)
		panic("not reached")
	}
}

// testClock is a Clock that only set moves.
type testClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []testTimer     // those that have not ended
	every  []testTimer     // one for each of asked
	asked  []time.Duration // the arguments of After
	isIdle bool            // After keeps nothing, and no time ever comes. For tests that measure memory
}

type testTimer struct {
	at time.Time
	c  chan time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.isIdle {
		return nil
	}
	c.asked = append(c.asked, d)
	timer := testTimer{c.now.Add(d), make(chan time.Time, 1)}
	c.every = append(c.every, timer)
	if d <= 0 {
		timer.c <- c.now
	} else {
		c.timers = append(c.timers, timer)
	}
	return timer.c
}

// set moves the clock to d after testStart.
func (c *testClock) set(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = testStart.Add(d)
	c.timers = slices.DeleteFunc(c.timers, func(timer testTimer) bool {
		if timer.at.After(c.now) {
			return false
		}
		timer.c <- c.now
		return true
	})
}

// timersAsked gives the arguments of all calls of After.
func (c *testClock) timersAsked() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.asked)
}

// isTaken says whether timer number i of timersAsked has ended, and somebody has received from it.
func (c *testClock) isTaken(i int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return i < len(c.every) && !c.every[i].at.After(c.now) && len(c.every[i].c) == 0
}

// testHasher is a dir.Hasher with the SHA-256 of the name.
type testHasher struct{}

func (testHasher) DirHash(name string) uint64 {
	sum := sha256.Sum256([]byte(name))
	return max(1, binary.BigEndian.Uint64(sum[:])>>8)
}

// testRefOf is the Ref of a block. Its name is the SHA-256 of the plaintext.
func testRefOf(k seal.Kind, plaintext []byte) block.Ref {
	return block.Ref{Kind: k, Name: seal.Name(sha256.Sum256(plaintext))}
}

// testFetchError is a *block.Error of a fetch of r.
func testFetchError(r block.Ref, cause error) error {
	return &block.Error{Op: "fetch", Ref: r, Err: cause}
}

// testHold makes one fetch wait.
type testHold struct {
	begun   chan struct{}
	release chan struct{}
	once    sync.Once
	isDeaf  bool        // the fetch goes on after the end of its ctx
	isCut   atomic.Bool // the ctx of the fetch ended while it waited
}

// let lets the fetch go on. It can be called many times, and before the fetch.
func (h *testHold) let() {
	h.once.Do(func() { close(h.release) })
}

// testBlocks is a tree.Blocks over a map, or over a file outside the Go heap.
type testBlocks struct {
	mu            sync.Mutex
	blocks        map[block.Ref][]byte
	faults        map[block.Ref]error
	holds         map[block.Ref]*testHold // each for one fetch
	fetched       []block.Ref             // each fetch that began
	running, most int                     // the fetches that run now, and the most that ran at once
	refused       error                   // of each fetch, if it is not nil
	lies          int                     // so many of the next names of lieKind are wrong
	lieKind       seal.Kind

	// Tests that measure memory use these. The two functions run first in each Name and Fetch, without the
	// lock. A test sets them while nobody uses the blocks.
	disk    *testDisk // has the blocks in place of the map. Then fetched stays empty
	begun   int       // how many fetches began
	onName  func(block.Ref)
	onFetch func(block.Ref)
}

// testNewBlocks has its blocks in disk, or in a map if that is nil.
func testNewBlocks(disk *testDisk) *testBlocks {
	return &testBlocks{blocks: make(map[block.Ref][]byte), faults: make(map[block.Ref]error), holds: make(map[block.Ref]*testHold), disk: disk}
}

// load gives a new copy of a block. The caller has the lock.
func (b *testBlocks) load(r block.Ref) ([]byte, bool) {
	if b.disk != nil {
		return b.disk.load(r)
	}
	p, ok := b.blocks[r]
	return bytes.Clone(p), ok
}

func (b *testBlocks) Name(k seal.Kind, plaintext []byte) (block.Ref, error) {
	r := testRefOf(k, plaintext)
	if b.onName != nil {
		b.onName(r)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lies > 0 && k == b.lieKind {
		b.lies--
		r.Name[0] ^= 1
	}
	return r, nil
}

func (b *testBlocks) Fetch(ctx context.Context, r block.Ref) ([]byte, error) {
	if b.onFetch != nil {
		b.onFetch(r)
	}
	b.mu.Lock()
	b.begun++
	if b.disk == nil {
		b.fetched = append(b.fetched, r)
	}
	b.running++
	b.most = max(b.most, b.running)
	h := b.holds[r]
	delete(b.holds, r)
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.running--
	}()

	isDeaf := h != nil && h.isDeaf
	if h != nil {
		close(h.begun)
		if isDeaf {
			<-h.release
		} else {
			select {
			case <-h.release:
			case <-ctx.Done():
				h.isCut.Store(true)
			}
		}
	}
	if err := ctx.Err(); err != nil && !isDeaf {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.refused != nil {
		return nil, b.refused
	}
	if err := b.faults[r]; err != nil {
		return nil, err
	}
	p, ok := b.load(r)
	if !ok {
		return nil, testFetchError(r, fmt.Errorf("%w: gone", block.ErrMissing))
	}
	return p, nil
}

// put stores blocks.
func (b *testBlocks) put(blocks []tree.Block) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, made := range blocks {
		if b.disk != nil {
			b.disk.save(made.Ref, made.Plaintext)
		} else {
			b.blocks[made.Ref] = bytes.Clone(made.Plaintext)
		}
	}
}

// fail makes each fetch of r return err. A nil err ends that.
func (b *testBlocks) fail(r block.Ref, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.faults[r] = err
}

// refuse makes each fetch of any block return err. A nil err ends that.
func (b *testBlocks) refuse(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refused = err
}

// lie makes the next name of a block of kind k wrong.
func (b *testBlocks) lie(k seal.Kind) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lies, b.lieKind = 1, k
}

// lose removes blocks, and gives what puts them back.
func (b *testBlocks) lose(refs ...block.Ref) (repair func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	lost := make(map[block.Ref][]byte)
	for _, r := range refs {
		if p, ok := b.blocks[r]; ok {
			lost[r] = p
			delete(b.blocks, r)
		}
	}
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		maps.Copy(b.blocks, lost)
	}
}

// shorten takes the last byte of a block away, and gives what puts it back.
func (b *testBlocks) shorten(r block.Ref) (repair func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	sound := b.blocks[r]
	b.blocks[r] = sound[:len(sound)-1]
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.blocks[r] = sound
	}
}

// fetches gives the Ref of each fetch that began since the last forget.
func (b *testBlocks) fetches() []block.Ref {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.fetched)
}

// atOnce gives how many fetches run now, and the most that ran at once.
func (b *testBlocks) atOnce() (running, most int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.running, b.most
}

// forget begins the list of fetches again.
func (b *testBlocks) forget() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.fetched, b.most = nil, b.running
}

// testStore is a Store. Part P6a calls only Durable.
type testStore struct {
	t        testing.TB
	root     inode.FileRecord
	counter  uint64
	durables atomic.Int64
}

func (s *testStore) Durable() (inode.FileRecord, uint64) {
	s.durables.Add(1)
	return s.root, s.counter
}

func (s *testStore) wrong(method string) error {
	s.t.Errorf("Store.%s was called, want only Durable (ADR 0068 §13)", method)
	return errors.New("not in this part")
}

func (s *testStore) Put(context.Context, []tree.Block) (Report, error) {
	return Report{}, s.wrong("Put")
}

func (s *testStore) Swap(context.Context, inode.FileRecord, uint64) (Report, error) {
	return Report{}, s.wrong("Swap")
}

func (s *testStore) Settle(context.Context) error          { return s.wrong("Settle") }
func (s *testStore) Refresh(context.Context) (bool, error) { return false, s.wrong("Refresh") }
func (s *testStore) Watch(Listener)                        { s.wrong("Watch") }
func (s *testStore) Quiet()                                { s.wrong("Quiet") }
func (s *testStore) Close(context.Context) error           { return s.wrong("Close") }

// testLine is one line of the log.
type testLine struct {
	level   slog.Level
	message string
	attrs   map[string]string
}

// testLog keeps the lines of the log.
type testLog struct {
	mu    sync.Mutex
	lines []testLine
}

// take gives the lines and forgets them.
func (l *testLog) take() []testLine {
	l.mu.Lock()
	defer l.mu.Unlock()
	lines := l.lines
	l.lines = nil
	return lines
}

// testHandler is the slog.Handler of a testLog.
type testHandler struct {
	log   *testLog
	attrs []slog.Attr
}

func (h testHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h testHandler) WithGroup(string) slog.Handler            { return h }

func (h testHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return testHandler{h.log, append(slices.Clone(h.attrs), attrs...)}
}

func (h testHandler) Handle(_ context.Context, r slog.Record) error {
	line := testLine{r.Level, r.Message, make(map[string]string)}
	add := func(a slog.Attr) bool {
		line.attrs[a.Key] = a.Value.Resolve().String()
		return true
	}
	for _, a := range h.attrs {
		add(a)
	}
	r.Attrs(add)
	h.log.mu.Lock()
	defer h.log.mu.Unlock()
	h.log.lines = append(h.log.lines, line)
	return nil
}

// testFile is a stored object: a file with so many whole chunks, or a directory with these names, each
// for an object that no test makes.
type testFile struct {
	n      inode.Number
	chunks int
	isDir  bool
	names  []string

	size  int      // of a file without whole chunks: the length of its only chunk, at least 109
	ghost bool     // that chunk does not exist
	root  dir.Root // of a directory without names: its tree, whose blocks the test has stored
}

// testChanges makes a new name of each entry, for a directory that has none of them.
func testChanges(h dir.Hasher, entries ...dir.Entry) []dir.Change {
	var changes []dir.Change
	for _, e := range entries {
		e.Cookie = h.DirHash(e.Name) << 7
		changes = append(changes, dir.Change{Cookie: e.Cookie, New: e})
	}
	slices.SortFunc(changes, func(a, b dir.Change) int { return cmp.Compare(a.Cookie, b.Cookie) })
	return changes
}

// testAt is number i in block index of the inode file (ADR 0065).
func testAt(index, i uint64) inode.Number {
	return inode.Number(index*inode.PerBlock + i)
}

// testFiles is count empty files in one block of the inode file.
func testFiles(index, first uint64, count int) []testFile {
	var files []testFile
	for i := range count {
		files = append(files, testFile{n: testAt(index, first+uint64(i))})
	}
	return files
}

// testRootRecord is the record of an empty root directory.
func testRootRecord() inode.Record {
	return inode.Record{Generation: 1, Type: vfs.TypeDir, Mode: 0o755, ATime: 1, MTime: 1, CTime: 1, BTime: 1, Change: 1, NLink: 2,
		Parent: inode.Root}
}

// testFileRecord is the record of a new file.
func testFileRecord() inode.Record {
	return inode.Record{Generation: 77, Type: vfs.TypeReg, Mode: 0o600, UID: 7, GID: 8, ATime: 4, MTime: 5, CTime: 6, BTime: 6, Change: 1,
		NLink: 1}
}

// testDirRecord is the record of a new directory.
func testDirRecord(parent inode.Number) inode.Record {
	r := testFileRecord()
	r.Type, r.NLink, r.Parent = vfs.TypeDir, 2, parent
	return r
}

// testFS is a stored filesystem in memory, and its Points.
type testFS struct {
	t      testing.TB
	chunk  uint32
	clock  *testClock
	blocks *testBlocks
	store  *testStore
	log    *testLog

	inodes map[uint64]block.Ref         // the blocks of the inode file, by index
	data   map[inode.Number][]block.Ref // the chunks of each file

	// What reads the stored state.
	codec inode.Codec
	file  *inode.File
	trees *tree.Trees
	dirs  *dir.Dirs

	// Those of the Config. A test can set others before open.
	hasher   dir.Hasher
	maxDirty int64

	p      *Points
	onWake func() // set before open
	wakes  atomic.Int64
	taken  atomic.Int64 // the rooms of the test itself
}

// testNew is testStocked and open, without a permit.
func testNew(t testing.TB, chunk uint32, files ...testFile) *testFS {
	t.Helper()
	fs := testStocked(t, chunk, files...)
	fs.open(nil)
	return fs
}

// testStocked stores the root directory and these files. At the end of the test it checks what must
// hold after every test: no room, no call that waits, no line in the log that the test did not take,
// and no goroutine.
func testStocked(t testing.TB, chunk uint32, files ...testFile) *testFS {
	t.Helper()
	return testStockedOn(t, testNewBlocks(nil), chunk, files...)
}

// testStockedOn is testStocked with these blocks.
func testStockedOn(t testing.TB, blocks *testBlocks, chunk uint32, files ...testFile) *testFS {
	t.Helper()
	before := runtime.NumGoroutine()
	fs := &testFS{t: t, chunk: chunk, clock: &testClock{now: testStart}, log: &testLog{}, store: &testStore{t: t, counter: testCounter}}
	fs.hasher, fs.maxDirty = testHasher{}, 256*testMiB
	fs.blocks = blocks
	fs.inodes = make(map[uint64]block.Ref)
	fs.data = make(map[inode.Number][]block.Ref)
	t.Cleanup(func() { fs.finish(before) })

	ctx := context.Background()
	layout, err := tree.DataLayout(chunk)
	fs.must(err)
	fs.trees, err = tree.New(fs.blocks, layout)
	fs.must(err)
	fs.dirs, err = dir.New(fs.blocks, fs.hasher)
	fs.must(err)
	records := map[inode.Number]inode.Record{inode.Root: testRootRecord()}
	for _, file := range files {
		// Each record has a Generation of its own. Else two blocks of the inode file could be equal, and so
		// be one block of the store.
		if file.isDir {
			r := testDirRecord(inode.Root)
			r.Generation += uint64(file.n)
			r.Dir = file.root
			if len(file.names) > 0 {
				var entries []dir.Entry
				for i, name := range file.names {
					entries = append(entries, dir.Entry{Number: uint64(testLinked) + uint64(file.n)<<10 + uint64(i), Type: vfs.TypeReg, Name: name})
				}
				root, blocks, err := fs.dirs.Splice(ctx, dir.Root{}, testChanges(fs.hasher, entries...))
				fs.must(err)
				fs.blocks.put(blocks)
				r.Dir = root
			}
			records[file.n] = r
			continue
		}
		r := testFileRecord()
		r.Generation += uint64(file.n)
		if file.chunks > 0 {
			e := tree.Edit{Size: uint64(file.chunks) * uint64(chunk)}
			for i := range uint64(file.chunks) {
				p := bytes.Clone(testNoise()[:chunk])
				binary.LittleEndian.PutUint64(p, uint64(file.n))
				binary.LittleEndian.PutUint64(p[8:], i+1)
				e.Chunks = append(e.Chunks, tree.Chunk{Index: i, Data: p})
				fs.data[file.n] = append(fs.data[file.n], testRefOf(seal.KindData, p))
			}
			root, blocks, err := fs.trees.Splice(ctx, tree.Root{}, e)
			fs.must(err)
			fs.blocks.put(blocks)
			r.Tree = root
		} else if file.size > 0 {
			p := bytes.Clone(testNoise()[:file.size])
			binary.LittleEndian.PutUint64(p, uint64(file.n))
			root, blocks, err := fs.trees.Splice(ctx, tree.Root{}, tree.Edit{Size: uint64(file.size), Chunks: []tree.Chunk{{Data: p}}})
			fs.must(err)
			if !file.ghost {
				fs.blocks.put(blocks)
			}
			r.Tree = root
		}
		records[file.n] = r
	}

	fs.codec, err = inode.NewCodec(layout)
	fs.must(err)
	fs.file, err = inode.NewFile(fs.blocks, fs.codec)
	fs.must(err)
	var changed []inode.Changed
	for _, n := range slices.Sorted(maps.Keys(records)) {
		raw, err := fs.codec.Allocate(n, new(inode.Raw), records[n])
		fs.must(err)
		changed = append(changed, inode.Changed{Number: n, Raw: raw})
	}
	e, inodes, total, err := fs.file.Edit(ctx, inode.FileRecord{}, changed)
	fs.must(err)
	inodeTrees, err := tree.New(fs.blocks, tree.InodeFileLayout())
	fs.must(err)
	root, made, err := inodeTrees.Splice(ctx, inode.FileRecord{}.Tree, e)
	fs.must(err)
	fs.blocks.put(made)
	fs.store.root = inode.FileRecord{Tree: root, Inodes: inodes, Bytes: total}

	for n := range records {
		index := uint64(n) / inode.PerBlock
		if _, ok := fs.inodes[index]; ok {
			continue
		}
		b, err := fs.file.ReadBlock(ctx, fs.store.root, index)
		fs.must(err)
		var p []byte
		for i := range b {
			p = append(p, b[i][:]...)
		}
		fs.inodes[index] = testRefOf(seal.KindInodeFile, p)
	}
	fs.blocks.forget()
	return fs
}

func (fs *testFS) must(err error) {
	fs.t.Helper()
	if err != nil {
		fs.t.Fatalf("the test itself failed: %v", err)
	}
}

// config is a Config that newPoints accepts.
func (fs *testFS) config() Config {
	return Config{Store: fs.store, Blocks: fs.blocks, Hasher: fs.hasher, MaxChunk: fs.chunk, MaxDirty: fs.maxDirty,
		Interval: 5 * time.Second, Clock: fs.clock, Log: slog.New(testHandler{log: fs.log})}
}

// open makes the Points.
func (fs *testFS) open(permit func(ctx context.Context, bulk bool) error) {
	fs.t.Helper()
	c := fs.config()
	c.Permit = permit
	p, err := newPoints(c, func() {
		if fs.onWake != nil {
			fs.onWake()
		}
		fs.wakes.Add(1)
	})
	if err != nil || p == nil {
		fs.t.Fatalf("newPoints = %p, %v, want Points and nil (ADR 0068 §13)", p, err)
	}
	fs.p = p
}

// finish is the last thing of each test that has not failed.
func (fs *testFS) finish(before int) {
	if fs.t.Failed() {
		return
	}
	if fs.p != nil {
		if _, _, rooms := fs.p.budget.Amounts(); rooms != 0 {
			fs.t.Errorf("%d bytes of room are left after all calls have ended, want 0 (ADR 0068 §13)", rooms)
		}
		if n := fs.p.budget.Waiting(); n != 0 {
			fs.t.Errorf("%d calls still wait for room after all calls have ended (ADR 0068 §13)", n)
		}
	}
	if lines := fs.log.take(); len(lines) > 0 {
		fs.t.Errorf("the log has %+v, want nothing more (ADR 0068 §13)", lines)
	}
	testWantGoroutines(fs.t, "after the test", before)
}

// testWantGoroutines waits until no more goroutines are left than there were before.
func testWantGoroutines(t testing.TB, when string, before int) {
	t.Helper()
	testUntil(t, fmt.Sprintf("only %d goroutines are left %s, as before (ADR 0068 §13)", before, when), func() bool {
		return runtime.NumGoroutine() <= before
	})
}

// testEntry is what one Enter returned.
type testEntry struct {
	pass *Pass
	err  error
}

// beginEnter starts an Enter on its own goroutine.
func (fs *testFS) beginEnter(ctx context.Context, c Call) <-chan testEntry {
	done := make(chan testEntry, 1)
	go func() {
		pass, err := fs.p.Enter(ctx, c)
		done <- testEntry{pass, err}
	}()
	return done
}

// entered waits for an Enter that must succeed. The Pass ends with the test at the latest.
func (fs *testFS) entered(done <-chan testEntry) *Pass {
	fs.t.Helper()
	e := testGet(fs.t, "Enter returns", done)
	if e.err != nil || e.pass == nil {
		fs.t.Fatalf("Enter = %p, %v, want a Pass and nil (ADR 0068 §13)", e.pass, e.err)
	}
	fs.t.Cleanup(func() {
		if !fs.t.Failed() {
			e.pass.End()
		}
	})
	return e.pass
}

func (fs *testFS) enter(c Call) *Pass {
	fs.t.Helper()
	return fs.entered(fs.beginEnter(context.Background(), c))
}

// testResult is what one Step returned.
type testResult struct {
	ticket Ticket
	err    error
}

// testBegin starts a Step on its own goroutine.
func testBegin(pass *Pass, step func(*change.Step) error) <-chan testResult {
	done := make(chan testResult, 1)
	go func() {
		ticket, err := pass.Step(step)
		done <- testResult{ticket, err}
	}()
	return done
}

// step runs a Step to its end.
func (fs *testFS) step(pass *Pass, step func(*change.Step) error) (Ticket, error) {
	fs.t.Helper()
	r := testGet(fs.t, "Step returns", testBegin(pass, step))
	return r.ticket, r.err
}

// ends waits for a Step that must succeed.
func (fs *testFS) ends(what string, done <-chan testResult) Ticket {
	fs.t.Helper()
	r := testGet(fs.t, what+" returns", done)
	if r.err != nil {
		fs.t.Fatalf("%s = %v, want nil (ADR 0068 §13)", what, r.err)
	}
	return r.ticket
}

// do is one whole call that must succeed.
func (fs *testFS) do(c Call, step func(*change.Step) error) Ticket {
	fs.t.Helper()
	pass := fs.enter(c)
	ticket := fs.ends("Step", testBegin(pass, step))
	pass.End()
	return ticket
}

// testRoom is a room of the test itself, which blocks others.
type testRoom struct {
	fs   *testFS
	room *budget.Room
	n    int64
}

// back gives the room back. A second call does nothing.
func (r *testRoom) back() {
	r.room.Return()
	r.fs.taken.Add(-r.n)
	r.n = 0
}

// take takes room that must be there.
func (fs *testFS) take(n int64) *testRoom {
	fs.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testLimit)
	defer cancel()
	room, err := fs.p.budget.Take(ctx, n, false)
	if err != nil {
		fs.t.Fatalf("the test gets no room of %d: %v", n, err)
	}
	fs.taken.Add(n)
	r := &testRoom{fs, room, n}
	fs.t.Cleanup(r.back)
	return r
}

// takeRest takes all that is left of B.
func (fs *testFS) takeRest() *testRoom {
	fs.t.Helper()
	live, _, rooms := fs.p.budget.Amounts()
	return fs.take(fs.p.budget.Limit() - live - rooms)
}

// waiting waits until n calls wait for room.
func (fs *testFS) waiting(n int) {
	fs.t.Helper()
	testUntil(fs.t, fmt.Sprintf("%d calls wait for room", n), func() bool { return fs.p.budget.Waiting() == n })
}

// rooms is the sum of all rooms but those of the test.
func (fs *testFS) rooms() int64 {
	_, _, rooms := fs.p.budget.Amounts()
	return rooms - fs.taken.Load()
}

// wantRooms checks the sum of all rooms but those of the test.
func (fs *testFS) wantRooms(when string, want int64) {
	fs.t.Helper()
	if got := fs.rooms(); got != want {
		fs.t.Errorf("the calls have %d bytes of room %s, want %d (ADR 0068 §13)", got, when, want)
	}
}

// live is the charge of the live set.
func (fs *testFS) live() int64 {
	live, _, _ := fs.p.budget.Amounts()
	return live
}

// counts is the changes of both sets.
func (fs *testFS) counts() [2]int {
	live, sealed := fs.p.sets.Counts()
	return [2]int{live, sealed}
}

// wantCounts checks that no set has changed.
func (fs *testFS) wantCounts(when string, want [2]int) {
	fs.t.Helper()
	if got := fs.counts(); got != want {
		fs.t.Errorf("the sets have %v changes %s, want %v (ADR 0068 §13)", got, when, want)
	}
}

// hold makes the next fetch of r wait. The end of the test lets it go.
func (fs *testFS) hold(r block.Ref, isDeaf bool) *testHold {
	h := &testHold{begun: make(chan struct{}), release: make(chan struct{}), isDeaf: isDeaf}
	fs.blocks.mu.Lock()
	defer fs.blocks.mu.Unlock()
	fs.blocks.holds[r] = h
	fs.t.Cleanup(h.let)
	return h
}

// chargeOf is what the live set would have to pay more for a step. The sets must hold all that it needs.
func (fs *testFS) chargeOf(step func(*change.Step) error) int64 {
	fs.t.Helper()
	need := fs.p.sets.NewNeed()
	err := fs.p.sets.Look(context.Background(), need, 0, step)
	charge, refs := need.Charge(), len(need.Refs())
	need.Drop()
	if !errors.Is(err, change.ErrRoom) || charge <= 0 || refs != 0 {
		fs.t.Fatalf("Look without room = %v, with a Charge of %d and %d blocks in Refs. The test needs ErrRoom and no block", err, charge, refs)
	}
	return charge
}

// wantLine takes the log, which must have one line with this level, message and these attributes.
func (fs *testFS) wantLine(when string, level slog.Level, message string, keys ...string) testLine {
	fs.t.Helper()
	lines := fs.log.take()
	if len(lines) != 1 || lines[0].level != level || lines[0].message != message {
		fs.t.Fatalf("the log has %+v %s, want one line %v %q (ADR 0068 §13)", lines, when, level, message)
	}
	got := slices.Sorted(maps.Keys(lines[0].attrs))
	if slices.Sort(keys); !slices.Equal(got, keys) {
		fs.t.Fatalf("the line %+v has the attributes %v, want %v (ADR 0068 §13)", lines[0], got, keys)
	}
	return lines[0]
}

// wantNoLine checks that nothing was logged.
func (fs *testFS) wantNoLine(when string) {
	fs.t.Helper()
	if lines := fs.log.take(); len(lines) > 0 {
		fs.t.Errorf("the log has %+v %s, want nothing (ADR 0068 §13)", lines, when)
	}
}

// testWantError checks the status and the cause of an error of Enter or Step.
func testWantError(t testing.TB, what string, err error, want vfs.Status, cause error) {
	t.Helper()
	var status vfs.Status
	if !errors.As(err, &status) || status != want {
		t.Fatalf("%s = %v, want an error that matches %v (ADR 0068 §13)", what, err, want)
	}
	if cause != nil && !errors.Is(err, cause) {
		t.Fatalf("%s = %v, want an error that matches its cause %v (ADR 0068 §13)", what, err, cause)
	}
}

// testNotes is what a step saw in its runs.
type testNotes struct {
	mu   sync.Mutex
	runs int
	seen []int64
}

func (n *testNotes) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.runs
}

// amounts gives the rooms that the call had, one after the other, without the runs that had none. If
// no other call has room, these are its requests in their order.
func (n *testNotes) amounts() []int64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.seen)
}

// noting notes each run of step, and the room of the call in it.
func (fs *testFS) noting(step func(*change.Step) error) (func(*change.Step) error, *testNotes) {
	notes := &testNotes{}
	return func(s *change.Step) error {
		room := fs.rooms()
		notes.mu.Lock()
		notes.runs++
		if room > 0 && (len(notes.seen) == 0 || notes.seen[len(notes.seen)-1] != room) {
			notes.seen = append(notes.seen, room)
		}
		notes.mu.Unlock()
		return step(s)
	}, notes
}

// testWantRequests checks the requests for room of one call.
func testWantRequests(t testing.TB, notes *testNotes, want ...int64) {
	t.Helper()
	if got := notes.amounts(); !slices.Equal(got, want) {
		t.Errorf("the call asks for %d bytes of room, one after the other, want %d (ADR 0068 §13)", got, want)
	}
}

// testStop stops a step in its first run, where it holds the gate.
type testStop struct {
	in, out chan struct{}
	entered atomic.Bool
	once    sync.Once
}

func testNewStop(t testing.TB) *testStop {
	s := &testStop{in: make(chan struct{}), out: make(chan struct{})}
	t.Cleanup(s.let)
	return s
}

// let lets the step go on. A second call does nothing.
func (s *testStop) let() {
	s.once.Do(func() { close(s.out) })
}

func (s *testStop) stopping(step func(*change.Step) error) func(*change.Step) error {
	return func(c *change.Step) error {
		if s.entered.CompareAndSwap(false, true) {
			close(s.in)
			<-s.out
		}
		return step(c)
	}
}

// testChmod is a SETATTR. It needs the block of the inode file with n.
func testChmod(n inode.Number) func(*change.Step) error {
	return func(s *change.Step) error {
		o, ok, err := s.Object(n)
		if err != nil {
			return err
		}
		if !ok {
			return testErrGone
		}
		r := o.Record
		r.Mode ^= 0o100
		r.Change = s.Counter()
		return s.SetRecord(n, r)
	}
}

// testRead reads the record of n, changes nothing and returns result.
func testRead(n inode.Number, result error) func(*change.Step) error {
	return func(s *change.Step) error {
		if _, _, err := s.Object(n); err != nil {
			return err
		}
		return result
	}
}

// testWrite writes size bytes that are not 0.
func testWrite(n inode.Number, off uint64, size int) func(*change.Step) error {
	return func(s *change.Step) error {
		return s.Write(n, off, testNoise()[testMiB:][:size])
	}
}

// testScan reads the records of all these files, one after the other, and then changes those from
// first on. It stops at the first block that is missing.
func testScan(files []testFile, first int) func(*change.Step) error {
	return func(s *change.Step) error {
		for _, file := range files {
			if _, _, err := s.Object(file.n); err != nil {
				return err
			}
		}
		for _, file := range files[first:] {
			if err := testChmod(file.n)(s); err != nil {
				return err
			}
		}
		return nil
	}
}

// testCreate makes an object with a name in d, notes its number, and returns result.
func testCreate(d inode.Number, name string, r inode.Record, made *inode.Number, result error) func(*change.Step) error {
	return func(s *change.Step) error {
		n, err := s.Create(d, r)
		if err != nil {
			return err
		}
		*made = n
		if err := s.Link(d, name, n, r.Type); err != nil {
			return err
		}
		return result
	}
}

// create makes a new file in d, and gives its number.
func (fs *testFS) create(d inode.Number, name string) inode.Number {
	fs.t.Helper()
	var n inode.Number
	fs.do(Call{}, testCreate(d, name, testFileRecord(), &n, nil))
	return n
}

// mkdir makes a new directory in d, and gives its number.
func (fs *testFS) mkdir(d inode.Number, name string) inode.Number {
	fs.t.Helper()
	var n inode.Number
	fs.do(Call{}, testCreate(d, name, testDirRecord(d), &n, nil))
	return n
}

// testMove moves directory x with this name into directory to. Before it changes anything it asks
// mayMove, and returns testErrMove if that says no, as a RENAME does before LockMoves.
func testMove(x inode.Number, name string, to func(parent inode.Number) inode.Number, mayMove func() bool) func(*change.Step) error {
	return func(s *change.Step) error {
		o, ok, err := s.Object(x)
		if err != nil {
			return err
		}
		if !ok {
			return testErrGone
		}
		from := o.Record.Parent
		target := to(from)
		if _, ok, err := s.Lookup(from, name); err != nil {
			return err
		} else if !ok {
			return testErrGone
		}
		if !mayMove() {
			return testErrMove
		}
		if isBelow, err := s.IsBelow(target, x); err != nil {
			return err
		} else if isBelow {
			return vfs.ErrInval
		}
		if err := s.Unlink(from, name); err != nil {
			return err
		}
		if err := s.Link(target, name, x, vfs.TypeDir); err != nil {
			return err
		}
		r := o.Record
		r.Parent = target
		r.Change = s.Counter()
		return s.SetRecord(x, r)
	}
}

// testInto is a target for testMove that does not depend on the parent.
func testInto(d inode.Number) func(inode.Number) inode.Number {
	return func(inode.Number) inode.Number { return d }
}

func testYes() bool { return true }

// testBuilt is what one run of build gave, or the panic that came out of it.
type testBuilt struct {
	built    built
	err      error
	panicked any
}

// beginBuild starts build on its own goroutine, and begins the list of fetches again. If held is not nil,
// it is buildFrom with that.
func (fs *testFS) beginBuild(ctx context.Context, z *change.Sealed, held func(block.Ref) ([]byte, bool)) <-chan testBuilt {
	fs.blocks.forget()
	done := make(chan testBuilt, 1)
	go func() {
		var r testBuilt
		defer func() {
			r.panicked = recover()
			done <- r
		}()
		if held == nil {
			r.built, r.err = fs.p.build(ctx, z)
		} else {
			r.built, r.err = fs.p.buildFrom(ctx, z, held)
		}
	}()
	return done
}

// builds is a whole run of build, which can fail and must not panic.
func (fs *testFS) builds(ctx context.Context, z *change.Sealed, held func(block.Ref) ([]byte, bool)) testBuilt {
	fs.t.Helper()
	return fs.endsBuild(fs.beginBuild(ctx, z, held))
}

// endsBuild waits for a build that must not panic.
func (fs *testFS) endsBuild(done <-chan testBuilt) testBuilt {
	fs.t.Helper()
	r := testGet(fs.t, "build returns", done)
	if r.panicked != nil {
		fs.t.Fatalf("build panics with %v (ADR 0068 §13)", r.panicked)
	}
	return r
}

// testHide is Held of a set without these blocks.
func testHide(z *change.Sealed, hidden ...block.Ref) func(block.Ref) ([]byte, bool) {
	return func(r block.Ref) ([]byte, bool) {
		if slices.Contains(hidden, r) {
			return nil, false
		}
		return z.Held(r)
	}
}

// wantWarned takes the log. It must have one line for each block that the last build fetched, and no more.
func (fs *testFS) wantWarned(when string, z *change.Sealed) {
	fs.t.Helper()
	kinds := make(map[string]string)
	for _, r := range fs.blocks.fetches() {
		kinds[fmt.Sprint(r.Key())] = fmt.Sprint(r.Kind)
	}
	for _, line := range fs.log.take() {
		key := line.attrs["block"]
		want := map[string]string{"block": key, "kind": kinds[key], "set": fmt.Sprint(z.Number())}
		if _, ok := kinds[key]; !ok || line.level != slog.LevelWarn || line.message != testHeldLine || !maps.Equal(line.attrs, want) {
			fs.t.Fatalf("the log has %+v %s, want one Warn %q for each block that was fetched, with %v (ADR 0068 §13)", line, when, testHeldLine, want)
		}
		delete(kinds, key)
	}
	if len(kinds) > 0 {
		fs.t.Fatalf("the log has no line %s for these blocks that were fetched and not held: %v (ADR 0068 §13)", when, kinds)
	}
}

// seal seals the live set, which must have a change.
func (fs *testFS) seal() *change.Sealed {
	fs.t.Helper()
	z := fs.p.sets.Seal()
	if z == nil {
		fs.t.Fatal("Seal = nil, and the test needs a sealed set (ADR 0068 §13)")
	}
	return z
}

// letGo calls LetGo until nothing is left. It can run on any goroutine.
func (fs *testFS) letGo() {
	for range 100_000 {
		if !fs.p.sets.LetGo() {
			return
		}
	}
	fs.t.Error("LetGo still says that there is more after 100,000 parts (ADR 0068 §3)")
}

// stored ends a point as a stored one, in the order of ADR 0068 §4 and §8. It can run on any goroutine.
func (fs *testFS) stored(z *change.Sealed, b built) {
	fs.blocks.put(b.blocks)
	fs.store.root, fs.store.counter = b.root, b.change
	sent := int64(0)
	for _, made := range b.blocks {
		sent += int64(len(made.Plaintext))
	}
	fs.p.budget.SetSpace(0)
	fs.p.sets.End(z, b.root, b.blocks)
	fs.p.budget.Stored(sent, time.Second)
	b = built{} // so that no chunk stays while the letting go runs
	fs.letGo()
	fs.p.budget.SetSpace(math.MaxInt64)
}

// givenBack ends a point as a failed one. It can run on any goroutine.
func (fs *testFS) givenBack(z *change.Sealed) {
	fs.p.budget.SetSpace(0)
	fs.p.sets.GiveBack(z)
	fs.letGo()
	fs.p.budget.SetSpace(math.MaxInt64)
}

// fresh makes new Points on the stored root, as a new mount does.
func (fs *testFS) fresh() *Points {
	fs.t.Helper()
	p, err := newPoints(fs.config(), nil)
	if err != nil || p == nil {
		fs.t.Fatalf("newPoints on the root of a point = %p, %v, want Points and nil (ADR 0068 §13)", p, err)
	}
	return p
}

// record is the record of n in the stored root. It is false for a free one.
func (fs *testFS) record(n inode.Number) (inode.Record, bool) {
	fs.t.Helper()
	raw, err := fs.file.Read(context.Background(), fs.store.root, n)
	fs.must(err)
	state, r, err := fs.codec.Judge(n, &raw)
	fs.must(err)
	return r, state == inode.StateUsed
}

// topOf is the top block of the stored contents of n, which must have a block of a tree: a node of a file,
// or a leaf or a node of a directory.
func (fs *testFS) topOf(n inode.Number) block.Ref {
	fs.t.Helper()
	r, _ := fs.record(n)
	ref := block.Ref{Kind: seal.KindIndirect, Name: r.Tree.Name}
	if r.Type == vfs.TypeDir {
		if ref.Name = r.Dir.Name; r.Dir.Depth == 0 {
			ref.Kind = seal.KindDirent
		}
	} else if r.Tree.Depth == 0 {
		fs.t.Fatalf("the file %d has no node, and the test needs one (ADR 0064 §1)", n)
	}
	if ref.Name == (seal.Name{}) {
		fs.t.Fatalf("the contents of %d have no block, and the test needs one", n)
	}
	return ref
}

// inodeTop is the top node of the stored inode file, which must have two blocks at least.
func (fs *testFS) inodeTop() block.Ref {
	fs.t.Helper()
	root := fs.store.root.Tree
	if root.Depth == 0 {
		fs.t.Fatal("the inode file has no node, and the test needs one (ADR 0064 §1)")
	}
	return block.Ref{Kind: seal.KindIndirect, Name: root.Name}
}

// testRunner runs points while calls wait for room. It is the only goroutine that does, so no two points
// overlap.
type testRunner struct {
	fs     *testFS
	tokens chan struct{}
	quit   chan struct{}
	gone   chan struct{}
	once   sync.Once
	points atomic.Int64 // those that were stored
}

// runner makes a runner that wake wakes. It comes before open, and start after it.
func (fs *testFS) runner() *testRunner {
	r := &testRunner{fs: fs, tokens: make(chan struct{}, 1), quit: make(chan struct{}), gone: make(chan struct{})}
	fs.onWake = r.wake
	return r
}

// wake puts a token there. If there is one already, it does nothing.
func (r *testRunner) wake() {
	select {
	case r.tokens <- struct{}{}:
	default:
	}
}

func (r *testRunner) start() {
	r.fs.t.Cleanup(r.stop)
	go r.run()
}

// stop waits for the end of the goroutine. A second call does nothing.
func (r *testRunner) stop() {
	r.once.Do(func() {
		close(r.quit)
		testGet(r.fs.t, "the goroutine that runs points ends", r.gone)
	})
}

// run does points after each token: while there is something to seal, and while calls still wait.
func (r *testRunner) run() {
	defer close(r.gone)
	for {
		select {
		case <-r.quit:
			return
		case <-r.tokens:
		}
		for {
			z := r.fs.p.sets.Seal()
			if z == nil {
				break
			}
			b, err := r.fs.p.build(context.Background(), z)
			if err != nil {
				r.fs.t.Errorf("build of set %d = %v, want nil, since the set holds all that it needs (ADR 0068 §14, test 2)", z.Number(), err)
				r.fs.givenBack(z)
				return
			}
			r.fs.stored(z, b)
			r.points.Add(1)
			if r.fs.p.budget.Waiting() == 0 {
				break
			}
		}
	}
}

// testAwait is testGet for a call that can wait for a point. Its message has what the budget says.
func testAwait[T any](fs *testFS, what string, c <-chan T) T {
	fs.t.Helper()
	timer := time.NewTimer(testLimit)
	defer timer.Stop()
	select {
	case v := <-c:
		return v
	case <-timer.C:
		live, sealed, rooms := fs.p.budget.Amounts()
		fs.t.Fatalf("this did not happen in %v: %s. The sets are charged %d and %d, the rooms are %d, B is %d, and %d calls wait (ADR 0068 §8)",
			testLimit, what, live, sealed, rooms, fs.p.budget.Limit(), fs.p.budget.Waiting())
		panic("not reached")
	}
}
