package bucketfs

// The harness of the tests of internal/bucketfs, part P7c of ADR 0069. It has:
//
//   - testBucket, a volume.Objects in memory, with faults, waits and counts;
//   - testStock, which changes the stored state by hand, also to one that strata never makes;
//   - testClock, a clock that a test moves;
//   - testLog, which keeps what is logged;
//   - testPermits, the two permit functions of a mount;
//   - testFS, a mount with all of these, and what a test does with it;
//   - testTrace, which finds the key of a stored block.
//
// Each package-level name here begins with test, so that no name of the code can be the same. No test of
// this package calls t.Parallel, since testOpen counts the goroutines of the whole process.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/point"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/tree"
	"strata/internal/vfs"
	"strata/internal/volume"
)

const (
	testMiB = 1 << 20

	// testChunk is the length of a chunk in most tests, the least that a filesystem can have.
	testChunk uint32 = 4096

	// testLimit ends each wait for something that must happen.
	testLimit = 20 * time.Second

	// testPause is a wait that shows that something does not happen. If it is too short, a fault can get
	// through, and sound code never fails.
	testPause = 50 * time.Millisecond

	// The two lines of internal/point that the harness waits for (ADR 0068 §13).
	testNotStoredLine   = "a consistency point was not stored; its changes stay, and it is tried again"
	testStoredAgainLine = "a consistency point is stored again"
)

// testStart is what the clock of a test shows first.
var testStart = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

// testOwner owns what testMake and testRecord make. testOther is somebody else.
var (
	testOwner = vfs.Caller{UID: 501, GID: 20}
	testOther = vfs.Caller{UID: 700, GID: 700}
)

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

// testMust is for a step of the test itself, which cannot fail.
func testMust(t testing.TB, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("the test itself failed, in %s: %v", what, err)
	}
}

// testWantGoroutines waits until no more goroutines are left than there were before.
func testWantGoroutines(t testing.TB, when string, before int) {
	t.Helper()
	testUntil(t, fmt.Sprintf("only %d goroutines are left %s, as before", before, when), func() bool {
		return runtime.NumGoroutine() <= before
	})
}

// testBytes is n bytes of which none is 0. Another from gives other bytes.
func testBytes(from, n int) []byte {
	p := make([]byte, n)
	for i := range p {
		p[i] = byte((from*31+i*7+i/251)%255) + 1
	}
	return p
}

// testBlockKey says whether a key is that of a block.
func testBlockKey(key string) bool {
	return strings.HasPrefix(key, "b/") || strings.HasPrefix(key, "m/")
}

// testKey matches this key alone.
func testKey(key string) func(string) bool {
	return func(k string) bool { return k == key }
}

// testAny matches every key.
func testAny(string) bool { return true }

// testFault is an error for each key that match accepts.
type testFault struct {
	match func(string) bool
	err   error
}

func (f testFault) of(key string) error {
	if f.err != nil && f.match(key) {
		return fmt.Errorf("%s: %w", key, f.err)
	}
	return nil
}

// testHang lets each Get of a key that match accepts wait, or each Put if isPut is set.
type testHang struct {
	match func(string) bool
	isPut bool
	free  chan struct{}
	once  sync.Once
}

func (h *testHang) release() {
	h.once.Do(func() { close(h.free) })
}

// testBucket is a volume.Objects in memory. The functions that a test gives it run with its lock held, so they
// call no method of it.
type testBucket struct {
	t testing.TB

	mu       sync.Mutex
	objects  map[string][]byte
	getFault testFault
	putFault testFault
	hangs    []*testHang
	getKeys  []string // of each Get, GetWithETag and Head that began
	putKeys  []string // of each Put and PutIfMatch that began
}

func testNewBucket(t testing.TB) *testBucket {
	return &testBucket{t: t, objects: make(map[string][]byte)}
}

// fail makes each Get, GetWithETag and Head of a key that match accepts give an error that wraps err. It
// replaces what an earlier fail said. A nil err ends that, and match can then be nil.
func (b *testBucket) fail(match func(key string) bool, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.getFault = testFault{match, err}
}

// failPuts is fail for Put and PutIfMatch. Such a call stores nothing.
func (b *testBucket) failPuts(match func(key string) bool, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.putFault = testFault{match, err}
}

// hang makes each Get and GetWithETag of a key that match accepts wait until release or the end of its ctx.
func (b *testBucket) hang(match func(key string) bool) (release func()) {
	return b.addHang(match, false)
}

// hangPuts is hang for Put and PutIfMatch. Such a call has stored nothing while it waits, and puts counts it.
func (b *testBucket) hangPuts(match func(key string) bool) (release func()) {
	return b.addHang(match, true)
}

func (b *testBucket) addHang(match func(key string) bool, isPut bool) (release func()) {
	h := &testHang{match: match, isPut: isPut, free: make(chan struct{})}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.hangs = append(b.hangs, h)
	return h.release
}

// calm ends every fault and every wait.
func (b *testBucket) calm() {
	b.fail(nil, nil)
	b.failPuts(nil, nil)
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, h := range b.hangs {
		h.release()
	}
	b.hangs = nil
}

func testCount(keys []string, match func(string) bool) int {
	n := 0
	for _, key := range keys {
		if match(key) {
			n++
		}
	}
	return n
}

// gets is how many calls of Get, GetWithETag and Head of such a key began.
func (b *testBucket) gets(match func(key string) bool) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return testCount(b.getKeys, match)
}

// puts is how many calls of Put and PutIfMatch of such a key began.
func (b *testBucket) puts(match func(key string) bool) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return testCount(b.putKeys, match)
}

// keys gives the keys of the objects that match accepts, ascending.
func (b *testBucket) keys(match func(key string) bool) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var keys []string
	for key := range b.objects {
		if match(key) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

// lose removes an object, and gives what puts it back.
func (b *testBucket) lose(key string) (repair func()) {
	b.t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.swap(key, nil)
}

// damage changes one byte of an object, and gives what repairs it.
func (b *testBucket) damage(key string) (repair func()) {
	b.t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	p := bytes.Clone(b.objects[key])
	if len(p) > 0 {
		p[len(p)/2] ^= 0x40
	}
	return b.swap(key, p)
}

// swap gives an object other bytes, or removes it if p is nil. The caller has the lock.
func (b *testBucket) swap(key string, p []byte) (repair func()) {
	b.t.Helper()
	sound, ok := b.objects[key]
	if !ok || len(sound) == 0 {
		b.t.Fatalf("the bucket has no object %q, and the test needs it", key)
	}
	if p == nil {
		delete(b.objects, key)
	} else {
		b.objects[key] = p
	}
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.objects[key] = sound
	}
}

// beginGet notes a read, waits if it must, and gives the error that the read then has.
func (b *testBucket) beginGet(ctx context.Context, key string, canHang bool) error {
	b.mu.Lock()
	b.getKeys = append(b.getKeys, key)
	var hang *testHang
	if canHang {
		hang = b.hangOf(key, false)
	}
	b.mu.Unlock()
	hang.wait(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.getFault.of(key)
}

// beginPut notes a write, waits if it must, and gives the error that the write then has.
func (b *testBucket) beginPut(ctx context.Context, key string) error {
	b.mu.Lock()
	b.putKeys = append(b.putKeys, key)
	hang := b.hangOf(key, true)
	b.mu.Unlock()
	hang.wait(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.putFault.of(key)
}

// hangOf is what a read or a write of this key waits for, or nil. The caller has the lock.
func (b *testBucket) hangOf(key string, isPut bool) *testHang {
	var hang *testHang
	for _, h := range b.hangs {
		if h.isPut == isPut && h.match(key) {
			select {
			case <-h.free:
			default:
				hang = h
			}
		}
	}
	return hang
}

// wait returns at release or at the end of ctx, and at once for nil.
func (h *testHang) wait(ctx context.Context) {
	if h == nil {
		return
	}
	select {
	case <-h.free:
	case <-ctx.Done():
	}
}

func (b *testBucket) Name() string { return "test:bucket" }

func (b *testBucket) Get(ctx context.Context, key string) ([]byte, error) {
	p, _, err := b.GetWithETag(ctx, key)
	return p, err
}

func (b *testBucket) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	if err := b.beginGet(ctx, key, true); err != nil {
		return nil, "", err
	}
	return b.plain().GetWithETag(ctx, key)
}

func (b *testBucket) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	if err := b.beginGet(ctx, key, false); err != nil {
		return store.ObjectInfo{}, err
	}
	return b.plain().Head(ctx, key)
}

func (b *testBucket) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	return b.plain().List(ctx, prefix, after, max)
}

func (b *testBucket) Put(ctx context.Context, key string, data []byte) error {
	if err := b.beginPut(ctx, key); err != nil {
		return err
	}
	return b.plain().Put(ctx, key, data)
}

func (b *testBucket) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	if err := b.beginPut(ctx, key); err != nil {
		return "", err
	}
	return b.plain().PutIfMatch(ctx, key, data, etag)
}

// plain gives the same objects without faults, waits and counts.
func (b *testBucket) plain() volume.Objects { return testPlain{b} }

type testPlain struct{ b *testBucket }

func testETag(p []byte) string {
	sum := sha256.Sum256(p)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

func (p testPlain) Name() string { return p.b.Name() }

func (p testPlain) Get(ctx context.Context, key string) ([]byte, error) {
	data, _, err := p.GetWithETag(ctx, key)
	return data, err
}

func (p testPlain) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	p.b.mu.Lock()
	defer p.b.mu.Unlock()
	data, ok := p.b.objects[key]
	if !ok {
		return nil, "", fmt.Errorf("get %s: %w", key, store.ErrNotFound)
	}
	return bytes.Clone(data), testETag(data), nil
}

func (p testPlain) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	data, etag, err := p.GetWithETag(ctx, key)
	if err != nil {
		return store.ObjectInfo{}, err
	}
	return store.ObjectInfo{Key: key, Size: int64(len(data)), ETag: etag}, nil
}

func (p testPlain) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	keys := p.b.keys(func(key string) bool { return strings.HasPrefix(key, prefix) && key > after })
	if max > 0 && len(keys) > max {
		keys = keys[:max]
	}
	var infos []store.ObjectInfo
	for _, key := range keys {
		info, err := p.Head(ctx, key)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		infos = append(infos, info)
	}
	return infos, nil
}

func (p testPlain) Put(ctx context.Context, key string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.b.mu.Lock()
	defer p.b.mu.Unlock()
	p.b.objects[key] = append([]byte{}, data...)
	return nil
}

func (p testPlain) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	p.b.mu.Lock()
	defer p.b.mu.Unlock()
	old, ok := p.b.objects[key]
	if ok != (etag != "") || ok && testETag(old) != etag {
		return "", fmt.Errorf("put %s: %w", key, store.ErrPrecondition)
	}
	p.b.objects[key] = append([]byte{}, data...)
	return testETag(data), nil
}

// testCreate makes a new filesystem in an empty bucket, encrypted if key is not nil.
func testCreate(t testing.TB, b *testBucket, chunk uint32, key *seal.Key) seal.Config {
	t.Helper()
	ctx := context.Background()
	c, err := volume.JudgeCreation(ctx, volume.CreateOptions{Objects: b.plain(), Encrypted: key != nil, MaxChunk: chunk,
		UID: testOwner.UID, GID: testOwner.GID, Label: "test"}, key)
	testMust(t, "JudgeCreation", err)
	config, err := c.Run(ctx, key)
	testMust(t, "Creation.Run", err)
	return config
}

// testMake is a bucket with a new filesystem.
func testMake(t testing.TB, chunk uint32) *testBucket {
	t.Helper()
	b := testNewBucket(t)
	testCreate(t, b, chunk, nil)
	return b
}

// testRecord is a sound record of a new object. A parent counts only for a directory. The caller gives a
// symlink its target.
func testRecord(t vfs.FileType, parent inode.Number) inode.Record {
	at := testStart.UnixNano()
	r := inode.Record{Generation: inode.NewGeneration(), Type: t, Mode: 0o644, UID: testOwner.UID, GID: testOwner.GID, ATime: at, MTime: at,
		CTime: at, BTime: at, Change: 1, NLink: 1}
	if t == vfs.TypeDir {
		r.Mode, r.NLink, r.Parent = 0o755, 2, parent
	}
	return r
}

// testStock is the stored state of a plain filesystem while a test changes it by hand.
type testStock struct {
	t      testing.TB
	ctx    context.Context
	chunk  uint64
	at     inode.FileRecord
	sealer seal.Sealer
	layer  *block.Layer
	codec  inode.Codec
	inodes *inode.File
	trees  *tree.Trees
	dirs   *dir.Dirs

	raws    map[inode.Number]inode.Raw
	patches []testPatch
	blocks  []tree.Block
}

// testPatch changes the bytes of a record after Edit.
type testPatch struct {
	n     inode.Number
	patch func(raw []byte)
}

// testStocked changes the stored state, and gives the new stored root. No writable mount may have the bucket
// open, since this is another writer.
func testStocked(t testing.TB, b *testBucket, edit func(*testStock)) inode.FileRecord {
	t.Helper()
	ctx := context.Background()
	v, err := volume.Open(ctx, volume.Options{Objects: b.plain(), Log: slog.New(testHandler{log: &testLog{}})})
	testMust(t, "volume.Open", err)
	s := &testStock{t: t, ctx: ctx, at: v.Info().Active, sealer: v.Sealer(), raws: make(map[inode.Number]inode.Raw)}
	s.chunk = uint64(s.sealer.Config().MaxChunk)
	s.layer, err = block.New(block.Options{Objects: b.plain(), Sealer: s.sealer})
	testMust(t, "block.New", err)
	defer s.layer.Close()
	layout, err := tree.DataLayout(uint32(s.chunk))
	testMust(t, "DataLayout", err)
	s.trees, err = tree.New(s.layer, layout)
	testMust(t, "tree.New", err)
	s.dirs, err = dir.New(s.layer, s.sealer)
	testMust(t, "dir.New", err)
	s.codec, err = inode.NewCodec(layout)
	testMust(t, "NewCodec", err)
	s.inodes, err = inode.NewFile(s.layer, s.codec)
	testMust(t, "NewFile", err)

	edit(s)

	var changed []inode.Changed
	for _, n := range slices.Sorted(maps.Keys(s.raws)) {
		changed = append(changed, inode.Changed{Number: n, Raw: s.raws[n]})
	}
	e, objects, total, err := s.inodes.Edit(ctx, s.at, changed)
	testMust(t, "File.Edit", err)
	for _, p := range s.patches {
		off := uint64(p.n) % inode.PerBlock * inode.Size
		p.patch(s.chunkOf(&e, uint64(p.n)/inode.PerBlock)[off : off+inode.Size])
	}
	inodeTrees, err := tree.New(s.layer, tree.InodeFileLayout())
	testMust(t, "tree.New for the inode file", err)
	top, blocks, err := inodeTrees.Splice(ctx, s.at.Tree, e)
	testMust(t, "Splice of the inode file", err)
	for _, made := range append(s.blocks, blocks...) {
		testMust(t, "Store of a block", s.layer.Store(ctx, made.Ref, made.Plaintext))
	}
	root := inode.FileRecord{Tree: top, Inodes: objects, Bytes: total}
	testMust(t, "Swap", v.Swap(ctx, root, v.Info().Change+1))
	return root
}

// chunkOf is the content of a block of the inode file in e. If e does not change the block, it does now, with
// the stored content.
func (s *testStock) chunkOf(e *tree.Edit, index uint64) []byte {
	s.t.Helper()
	i, ok := slices.BinarySearchFunc(e.Chunks, index, func(c tree.Chunk, index uint64) int { return cmp.Compare(c.Index, index) })
	if !ok {
		stored, err := s.inodes.ReadBlock(s.ctx, s.at, index)
		testMust(s.t, "ReadBlock", err)
		var p []byte
		for i := range stored {
			p = append(p, stored[i][:]...)
		}
		e.Chunks = slices.Insert(e.Chunks, i, tree.Chunk{Index: index, Data: p})
	}
	return e.Chunks[i].Data
}

// record is the record of n, with what put has changed.
func (s *testStock) record(n inode.Number) inode.Record {
	s.t.Helper()
	raw, ok := s.raws[n]
	if !ok {
		var err error
		raw, err = s.inodes.Read(s.ctx, s.at, n)
		testMust(s.t, "File.Read", err)
	}
	state, r, err := s.codec.Judge(n, &raw)
	testMust(s.t, "Judge", err)
	if state != inode.StateUsed {
		s.t.Fatalf("the stored state has no object %d, and the test needs it", n)
	}
	return r
}

// put gives n this record, whatever it had.
func (s *testStock) put(n inode.Number, r inode.Record) {
	s.t.Helper()
	raw, err := s.codec.Allocate(n, new(inode.Raw), r)
	testMust(s.t, fmt.Sprintf("Allocate of %d", n), err)
	s.raws[n] = raw
}

// names makes the tree of a directory with these names. A Cookie of 0 becomes the first one of the name.
func (s *testStock) names(entries ...dir.Entry) dir.Root {
	s.t.Helper()
	var changes []dir.Change
	for _, e := range entries {
		if e.Cookie == 0 {
			e.Cookie = s.sealer.DirHash(e.Name) << 7
		}
		changes = append(changes, dir.Change{Cookie: e.Cookie, New: e})
	}
	slices.SortFunc(changes, func(a, b dir.Change) int { return cmp.Compare(a.Cookie, b.Cookie) })
	root, blocks, err := s.dirs.Splice(s.ctx, dir.Root{}, changes)
	testMust(s.t, "Splice of a directory", err)
	s.blocks = append(s.blocks, blocks...)
	return root
}

// file makes the tree of a file, or of a symlink, with this content.
func (s *testStock) file(p []byte) tree.Root {
	s.t.Helper()
	if len(p) == 0 {
		return tree.Root{}
	}
	e := tree.Edit{Size: uint64(len(p))}
	for part := range slices.Chunk(bytes.Clone(p), int(s.chunk)) {
		e.Chunks = append(e.Chunks, tree.Chunk{Index: uint64(len(e.Chunks)), Data: part})
	}
	root, blocks, err := s.trees.Splice(s.ctx, tree.Root{}, e)
	testMust(s.t, "Splice of a file", err)
	s.blocks = append(s.blocks, blocks...)
	return root
}

// patchRecord changes the 256 bytes of the record of n, after all that put did. Nothing judges the result.
func (s *testStock) patchRecord(n inode.Number, patch func(raw []byte)) {
	s.patches = append(s.patches, testPatch{n, patch})
}

// patchLeaf changes the plaintext of the only leaf of a directory that names made in this run, and gives the
// root with the new leaf. Nothing judges the result.
func (s *testStock) patchLeaf(root dir.Root, patch func(p []byte)) dir.Root {
	s.t.Helper()
	at := slices.IndexFunc(s.blocks, func(b tree.Block) bool { return b.Ref == block.Ref{Kind: seal.KindDirent, Name: root.Name} })
	if root.Depth != 0 || at < 0 {
		s.t.Fatalf("the directory %+v has no leaf of its own that this run made, and the test needs one", root)
	}
	p := bytes.Clone(s.blocks[at].Plaintext)
	patch(p)
	r, err := s.layer.Name(seal.KindDirent, p)
	testMust(s.t, "Name of a leaf", err)
	s.blocks = append(s.blocks, tree.Block{Ref: r, Plaintext: p})
	root.Name = r.Name
	return root
}

// testClock is a point.Clock that only set moves.
type testClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []testTimer     // those that have not ended
	asked  []time.Duration // the arguments of After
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
	c.asked = append(c.asked, d)
	timer := testTimer{c.now.Add(d), make(chan time.Time, 1)}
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

// timersOf is how many timers of this length were asked for.
func (c *testClock) timersOf(d time.Duration) int {
	n := 0
	for _, asked := range c.timersAsked() {
		if asked == d {
			n++
		}
	}
	return n
}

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

// has says whether there is a line with this message, and forgets nothing.
func (l *testLog) has(message string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.ContainsFunc(l.lines, func(line testLine) bool { return line.message == message })
}

// takeOnly gives the lines with this message, and forgets those alone.
func (l *testLog) takeOnly(message string) []testLine {
	l.mu.Lock()
	defer l.mu.Unlock()
	var taken, rest []testLine
	for _, line := range l.lines {
		if line.message == message {
			taken = append(taken, line)
		} else {
			rest = append(rest, line)
		}
	}
	l.lines = rest
	return taken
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
	// A member of a group has the key "group.member".
	var add func(prefix string, a slog.Attr)
	add = func(prefix string, a slog.Attr) {
		v := a.Value.Resolve()
		if v.Kind() != slog.KindGroup {
			line.attrs[prefix+a.Key] = v.String()
			return
		}
		for _, member := range v.Group() {
			add(prefix+a.Key+".", member)
		}
	}
	for _, a := range h.attrs {
		add("", a)
	}
	r.Attrs(func(a slog.Attr) bool {
		add("", a)
		return true
	})
	h.log.mu.Lock()
	defer h.log.mu.Unlock()
	h.log.lines = append(h.log.lines, line)
	return nil
}

// testPermits has the two permit functions of a mount.
type testPermits struct {
	mu        sync.Mutex
	isRefused bool
	asked     []bool // the bulk flag of each call of TakePermit
	returned  int    // the calls of ReturnPermit
}

func (p *testPermits) take(ctx context.Context, bulk bool) error {
	p.mu.Lock()
	p.asked = append(p.asked, bulk)
	isRefused := p.isRefused
	p.mu.Unlock()
	if isRefused {
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

func (p *testPermits) giveBack(context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.returned++
}

// refuse(true) makes each later TakePermit wait for the end of its ctx. refuse(false) ends that.
func (p *testPermits) refuse(isRefused bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.isRefused = isRefused
}

// seen gives the bulk flag of each TakePermit, and the number of calls of ReturnPermit, since the last forget.
func (p *testPermits) seen() (asked []bool, returned int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.asked), p.returned
}

func (p *testPermits) forget() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked, p.returned = nil, 0
}

// testFS is a mount of a testBucket.
type testFS struct {
	*FS
	t        testing.TB
	bucket   *testBucket
	clock    *testClock
	log      *testLog
	permits  *testPermits
	isClosed atomic.Bool // the test itself has called Close
}

// testPrepare gives the Options of testOpen, and a testFS that has no FS yet.
func testPrepare(t testing.TB, b *testBucket) (*testFS, Options) {
	fs := &testFS{t: t, bucket: b, clock: &testClock{now: testStart}, log: &testLog{}, permits: &testPermits{}}
	return fs, Options{Objects: b, MaxDirty: 64 * testMiB, Interval: time.Hour, TakePermit: fs.permits.take, ReturnPermit: fs.permits.giveBack,
		Clock: fs.clock, Log: slog.New(testHandler{log: fs.log})}
}

// testOpen opens the filesystem of b. change can be nil. At the end of the test it ends all faults and waits,
// closes the mount, and checks that no goroutine is left.
func testOpen(t testing.TB, b *testBucket, change func(*Options)) *testFS {
	t.Helper()
	before := runtime.NumGoroutine()
	fs, o := testPrepare(t, b)
	if change != nil {
		change(&o)
	}
	f, err := Open(context.Background(), o)
	if err != nil || f == nil {
		t.Fatalf("Open = %p, %v, want a filesystem and nil (ADR 0069)", f, err)
	}
	fs.FS = f
	t.Cleanup(func() {
		b.calm()
		fs.permits.refuse(false)
		ctx, cancel := context.WithTimeout(context.Background(), testLimit)
		defer cancel()
		// A test that called Close itself has judged its error.
		if err := f.Close(ctx); err != nil && !fs.isClosed.Load() {
			t.Errorf("Close at the end of the test = %v, want nil (ADR 0069)", err)
		}
		if !t.Failed() {
			testWantGoroutines(t, "after Close (ADR 0069)", before)
		}
	})
	return fs
}

// Close is that of the FS. It notes that the test has called it.
func (fs *testFS) Close(ctx context.Context) error {
	fs.isClosed.Store(true)
	return fs.FS.Close(ctx)
}

// getAttr is GetAttr with a limit. A call that waits for ever ends the test after testLimit, with a text that says
// so. Only the goroutine of the test calls it.
func (fs *testFS) getAttr(ctx context.Context, h vfs.Handle) (vfs.Attr, error) {
	fs.t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type answer struct {
		attr vfs.Attr
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		attr, err := fs.GetAttr(ctx, h)
		done <- answer{attr, err}
	}()
	a := testGet(fs.t, "GetAttr returns", done)
	return a.attr, a.err
}

// step makes a change, and does not wait for a point. Only the goroutine of the test calls it.
func (fs *testFS) step(f func(*change.Step) error) {
	fs.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testLimit)
	defer cancel()
	pass, err := fs.points.Enter(ctx, point.Call{})
	if err != nil {
		fs.t.Fatalf("Enter = %v, want nil (ADR 0068 §13)", err)
	}
	defer pass.End()
	if _, err := pass.Step(f); err != nil {
		fs.t.Fatalf("Step = %v, want nil (ADR 0068 §13)", err)
	}
}

// flush stores all changes. It is only for a mount in which no point has failed.
func (fs *testFS) flush() {
	fs.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testLimit)
	defer cancel()
	if err := fs.points.Flush(ctx); err != nil {
		fs.t.Fatalf("Flush = %v, want nil (ADR 0068 §13)", err)
	}
}

// beginFlush starts a Flush on its own goroutine.
func (fs *testFS) beginFlush(ctx context.Context) <-chan error {
	done := make(chan error, 1)
	go func() { done <- fs.points.Flush(ctx) }()
	return done
}

// failPoint lets one point fail in its uploads. The mount must have a change. The changes stay, and the uploads
// work again.
func (fs *testFS) failPoint() {
	fs.t.Helper()
	fs.bucket.failPuts(testBlockKey, errors.New("503 for an upload"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := fs.beginFlush(ctx)
	testUntil(fs.t, "a point fails in its uploads", func() bool { return fs.log.has(testNotStoredLine) })
	cancel()
	testGet(fs.t, "Flush returns after the end of its ctx", done)
	fs.log.takeOnly(testNotStoredLine)
	fs.bucket.failPuts(nil, nil)
}

// flushAfterFailure is flush after failPoint. It moves the clock, by at most 90 s. After a failure the driver
// waits for up to 30 s on the clock, and that timer can begin after the line in the log.
func (fs *testFS) flushAfterFailure() {
	fs.t.Helper()
	done := fs.beginFlush(context.Background())
	at := fs.clock.Now().Sub(testStart)
	var err error
	isDone := false
	for range 3 {
		at += 30 * time.Second
		fs.clock.set(at)
		select {
		case err = <-done:
			isDone = true
		case <-time.After(100 * time.Millisecond):
		}
		if isDone {
			break
		}
	}
	if !isDone {
		err = testGet(fs.t, "Flush returns after the pause of a failed point", done)
	}
	if err != nil {
		fs.t.Fatalf("Flush after a failed point = %v, want nil (ADR 0068 §5)", err)
	}
	testUntil(fs.t, "the log says that a point is stored again", func() bool { return fs.log.has(testStoredAgainLine) })
	fs.log.takeOnly(testStoredAgainLine)
}

// add makes a file or a directory with a name in d, in one step. A new directory adds a link to d, as MKDIR does.
func (fs *testFS) add(d inode.Number, name string, r inode.Record) inode.Number {
	fs.t.Helper()
	var n inode.Number
	fs.step(func(s *change.Step) error {
		var err error
		if n, err = s.Create(d, r); err != nil {
			return err
		}
		if err := s.Link(d, name, n, r.Type); err != nil {
			return err
		}
		if r.Type != vfs.TypeDir {
			return nil
		}
		parent, ok, err := s.Object(d)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("the test adds %q to %d, which is not there", name, d)
		}
		parent.Record.NLink++
		return s.SetRecord(d, parent.Record)
	})
	return n
}

// addLink makes a symlink with a name in d, in one step.
func (fs *testFS) addLink(d inode.Number, name, target string) inode.Number {
	fs.t.Helper()
	var n inode.Number
	r := testRecord(vfs.TypeLnk, 0)
	fs.step(func(s *change.Step) error {
		var err error
		if n, err = s.Create(d, r); err != nil {
			return err
		}
		if err := s.Write(n, 0, []byte(target)); err != nil {
			return err
		}
		return s.Link(d, name, n, vfs.TypeLnk)
	})
	return n
}

// record is the newest record of n, without a fetch of the mount.
func (fs *testFS) record(n inode.Number) inode.Record {
	fs.t.Helper()
	v := fs.points.Sets().ViewObject(n)
	if v.IsGone {
		fs.t.Fatalf("the test asks for the record of %d, which is gone", n)
	}
	if v.HasRecord {
		return v.Record
	}
	trace := fs.trace(n)
	defer trace.layer.Close()
	return trace.record(n)
}

// handle is the handle of n.
func (fs *testFS) handle(n inode.Number) vfs.Handle {
	fs.t.Helper()
	return inode.EncodeHandle(n, fs.record(n).Generation)
}

// testTrace is a tree.Blocks over the stored blocks of a plain filesystem, which notes what it is asked for.
type testTrace struct {
	t      testing.TB
	layer  *block.Layer
	sealer seal.Sealer
	layout tree.Layout
	at     inode.FileRecord

	mu   sync.Mutex
	refs []block.Ref
}

// trace reads the stored root that the mount has now, from the plain bucket. The caller closes the layer.
func (fs *testFS) trace(n inode.Number) *testTrace {
	fs.t.Helper()
	v, err := volume.Open(context.Background(), volume.Options{Objects: fs.bucket.plain(), ReadOnly: true, Log: slog.New(testHandler{log: &testLog{}})})
	testMust(fs.t, "volume.Open", err)
	trace := &testTrace{t: fs.t, sealer: v.Sealer(), at: fs.points.Sets().ViewObject(n).Root}
	trace.layer, err = block.New(block.Options{Objects: fs.bucket.plain(), Sealer: trace.sealer})
	testMust(fs.t, "block.New", err)
	trace.layout, err = tree.DataLayout(trace.sealer.Config().MaxChunk)
	testMust(fs.t, "DataLayout", err)
	return trace
}

func (b *testTrace) Name(k seal.Kind, p []byte) (block.Ref, error) { return b.layer.Name(k, p) }

func (b *testTrace) Fetch(ctx context.Context, r block.Ref) ([]byte, error) {
	b.mu.Lock()
	b.refs = append(b.refs, r)
	b.mu.Unlock()
	return b.layer.Fetch(ctx, r)
}

// last is the key of the last block of this kind that was asked for.
func (b *testTrace) last(k seal.Kind, what string) string {
	b.t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range slices.Backward(b.refs) {
		if r.Kind == k {
			return r.Key()
		}
	}
	b.t.Fatalf("%s has no block of the kind %v in the stored root, and the test needs one", what, k)
	return ""
}

// record is the stored record of n.
func (b *testTrace) record(n inode.Number) inode.Record {
	b.t.Helper()
	codec, err := inode.NewCodec(b.layout)
	testMust(b.t, "NewCodec", err)
	file, err := inode.NewFile(b, codec)
	testMust(b.t, "NewFile", err)
	raw, err := file.Read(context.Background(), b.at, n)
	testMust(b.t, "File.Read", err)
	state, r, err := codec.Judge(n, &raw)
	testMust(b.t, "Judge", err)
	if state != inode.StateUsed {
		b.t.Fatalf("the stored root has no object %d, and the test needs it", n)
	}
	return r
}

// inodeKey is the key of the block of the inode file with record n, whatever that record says.
func (fs *testFS) inodeKey(n inode.Number) string {
	fs.t.Helper()
	trace := fs.trace(n)
	defer trace.layer.Close()
	codec, err := inode.NewCodec(trace.layout)
	testMust(fs.t, "NewCodec", err)
	file, err := inode.NewFile(trace, codec)
	testMust(fs.t, "NewFile", err)
	_, err = file.Read(context.Background(), trace.at, n)
	testMust(fs.t, "File.Read", err)
	return trace.last(seal.KindInodeFile, fmt.Sprintf("the record of %d", n))
}

// leafKey is the key of the leaf of d with the hash of name, whether d has that name or not.
func (fs *testFS) leafKey(d inode.Number, name string) string {
	fs.t.Helper()
	trace := fs.trace(d)
	defer trace.layer.Close()
	r := trace.record(d)
	dirs, err := dir.New(trace, trace.sealer)
	testMust(fs.t, "dir.New", err)
	_, err = dirs.Group(context.Background(), r.Dir, name)
	testMust(fs.t, "Group", err)
	return trace.last(seal.KindDirent, fmt.Sprintf("the directory %d", d))
}

// chunkKey is the key of chunk i of the file n.
func (fs *testFS) chunkKey(n inode.Number, i uint64) string {
	fs.t.Helper()
	trace := fs.trace(n)
	defer trace.layer.Close()
	r := trace.record(n)
	trees, err := tree.New(trace, trace.layout)
	testMust(fs.t, "tree.New", err)
	off := i * uint64(trace.sealer.Config().MaxChunk)
	testMust(fs.t, "ReadAt", trees.ReadAt(context.Background(), r.Tree, []tree.Part{{Off: off, P: make([]byte, 1)}}))
	return trace.last(seal.KindData, fmt.Sprintf("the file %d", n))
}
