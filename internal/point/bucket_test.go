package point

// Tests of NewBucket, part P6b of ADR 0068, on the real internal/volume and internal/block.
//
// Spec: ADR 0068 §4 (steps 4 and 5), §5 and §13, What the contract of part P6b settles. ADR 0063 §2, §8 and §12
// say what the block layer does, and ADR 0067 §8 and §9 what the volume does.
//
// The first part of this file is the tools, which the tests of a whole point use too:
//
//   - testObjects, a bucket in memory, with a testRule for each request that is not to simply succeed;
//   - testGate, which holds requests;
//   - testSealer, which can hold Seal of one block;
//   - testBucket, a filesystem in such a bucket with its volume, its block layer and the Store of NewBucket.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/tree"
	"strata/internal/volume"
)

// The methods of testObjects, as the list of requests names them.
const (
	testMethodGet         = "Get"
	testMethodHead        = "Head"
	testMethodList        = "List"
	testMethodGetWithETag = "GetWithETag"
	testMethodPut         = "Put"
	testMethodPutIfMatch  = "PutIfMatch"
)

const (
	// testUploads is how many blocks Put stores at once at most (ADR 0068 §13).
	testUploads = 32

	// testRefreshAfter is a quarter of the window of 86,400 s. After it, an idle mount reads fsinfo again
	// (ADR 0067 §9).
	testRefreshAfter = 6 * time.Hour
)

var (
	testErrStore = errors.New("the store refuses this request")
	testErrAway  = errors.New("the store is away")
)

// testGate holds requests until open. Each one that waits notes if its ctx ends, and then ends with ctx.Err(). At
// a deaf gate it goes on waiting, and the request succeeds.
type testGate struct {
	isDeaf  bool
	opened  chan struct{}
	once    sync.Once
	entered atomic.Int64
	cut     atomic.Int64
	endless atomic.Int64 // those whose ctx can never end
}

// testNewGate is a gate that the end of the test opens.
func testNewGate(t testing.TB, isDeaf bool) *testGate {
	g := &testGate{isDeaf: isDeaf, opened: make(chan struct{})}
	t.Cleanup(g.open)
	return g
}

// open lets all go on that wait or come later. A second call does nothing.
func (g *testGate) open() {
	g.once.Do(func() { close(g.opened) })
}

func (g *testGate) wait(ctx context.Context) error {
	g.entered.Add(1)
	if ctx.Done() == nil {
		g.endless.Add(1)
	}
	if g.isDeaf {
		<-g.opened
		return nil
	}
	select {
	case <-g.opened:
		return nil
	case <-ctx.Done():
		g.cut.Add(1)
		return ctx.Err()
	}
}

// testRequest is one request of testObjects. The key of a List is its prefix.
type testRequest struct {
	method, key string
}

// testRule says what a request does, in the order of the fields. The zero value lets it succeed.
type testRule struct {
	// gate holds it first.
	gate *testGate

	// then runs after the gate.
	then func()

	// panics is the value of a panic, and exits calls runtime.Goexit.
	panics any
	exits  bool

	// err is returned, and nothing is done.
	err error

	// lost is returned after the request was done.
	lost error
}

type testRuleFor struct {
	testRequest
	rule testRule
}

type testVersion struct {
	body []byte
	etag string
}

// testObjects is a volume.Objects in memory. It keeps no reference to a body, and makes its copy when the request
// is done.
type testObjects struct {
	mu            sync.Mutex
	objects       map[string]testVersion
	writes        int // each gives the next ETag
	log           []testRequest
	rules         []testRuleFor
	running, most int // of Put
	isAway        bool
	left          int  // if above 0, the store stops at the write that makes it 0
	isLastDone    bool // that write is done
}

var _ volume.Objects = (*testObjects)(nil)

func testNewObjects() *testObjects {
	return &testObjects{objects: make(map[string]testVersion)}
}

// on sets the rule for each request with this method and key. An empty method or key fits each one. If several rules
// fit, the newest counts.
func (o *testObjects) on(method, key string, rule testRule) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.rules = append(o.rules, testRuleFor{testRequest{method, key}, rule})
}

// clear takes all rules away. Requests that run keep theirs.
func (o *testObjects) clear() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.rules = nil
}

// stop makes each request fail with testErrAway and change nothing, those that are held included.
func (o *testObjects) stop() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.isAway = true
}

// stopAt makes the store stop at a write from now on: at the first one for 1. That write gets testErrAway too, and
// isDone says whether it is done. A write is a Put or a PutIfMatch that no rule makes fail.
func (o *testObjects) stopAt(write int, isDone bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.left, o.isLastDone = write, isDone
}

// back ends a stop, also one that has not come yet.
func (o *testObjects) back() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.isAway, o.left = false, 0
}

// copied is a store of its own with the same objects, and without the rules, the stop and the requests.
func (o *testObjects) copied() *testObjects {
	o.mu.Lock()
	defer o.mu.Unlock()
	c := testNewObjects()
	c.writes = o.writes
	for key, v := range o.objects {
		c.objects[key] = testVersion{bytes.Clone(v.body), v.etag}
	}
	return c
}

// body is that of an object, and nobody may change it. It makes no request.
func (o *testObjects) body(key string) ([]byte, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	v, ok := o.objects[key]
	return v.body, ok
}

// count is how many requests began.
func (o *testObjects) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.log)
}

// since is the requests from number first on, in the order in which they began.
func (o *testObjects) since(first int) []testRequest {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.log[first:])
}

// atOnce is how many Puts run, and how many ran at once at most.
func (o *testObjects) atOnce() (running, most int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.running, o.most
}

func (o *testObjects) begin(r testRequest) (testRule, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.log = append(o.log, r)
	if r.method == testMethodPut {
		o.running++
		o.most = max(o.most, o.running)
	}
	if o.isAway {
		return testRule{}, testErrAway
	}
	for _, f := range slices.Backward(o.rules) {
		if (f.method == "" || f.method == r.method) && (f.key == "" || f.key == r.key) {
			return f.rule, nil
		}
	}
	return testRule{}, nil
}

func (o *testObjects) leave(r testRequest) {
	if r.method == testMethodPut {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.running--
	}
}

// request is one request. do runs with the lock, if the request is done.
func (o *testObjects) request(ctx context.Context, method, key string, do func() error) error {
	r := testRequest{method, key}
	defer o.leave(r)
	rule, err := o.begin(r)
	if err != nil {
		return err
	}
	if rule.gate != nil {
		err = rule.gate.wait(ctx)
	} else {
		err = ctx.Err()
	}
	if err != nil {
		return err
	}
	if rule.then != nil {
		rule.then()
	}
	if rule.panics != nil {
		panic(rule.panics)
	}
	if rule.exits {
		runtime.Goexit()
	}
	if rule.err != nil {
		return rule.err
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	if o.isAway {
		return testErrAway
	}
	if o.left > 0 && (method == testMethodPut || method == testMethodPutIfMatch) {
		if o.left--; o.left == 0 {
			o.isAway = true
			if o.isLastDone {
				do()
			}
			return testErrAway
		}
	}
	if err := do(); err != nil {
		return err
	}
	return rule.lost
}

// write makes a new version of an object. The caller has the lock.
func (o *testObjects) write(key string, data []byte) string {
	o.writes++
	v := testVersion{bytes.Clone(data), fmt.Sprintf("%q", fmt.Sprint(o.writes))}
	o.objects[key] = v
	return v.etag
}

func (o *testObjects) read(ctx context.Context, method, key string) (testVersion, error) {
	var got testVersion
	err := o.request(ctx, method, key, func() error {
		v, ok := o.objects[key]
		if !ok {
			return fmt.Errorf("%s: %w", key, store.ErrNotFound)
		}
		got = testVersion{bytes.Clone(v.body), v.etag}
		return nil
	})
	if err != nil {
		return testVersion{}, err
	}
	return got, nil
}

func (o *testObjects) Get(ctx context.Context, key string) ([]byte, error) {
	v, err := o.read(ctx, testMethodGet, key)
	return v.body, err
}

func (o *testObjects) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	v, err := o.read(ctx, testMethodGetWithETag, key)
	return v.body, v.etag, err
}

func (o *testObjects) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	v, err := o.read(ctx, testMethodHead, key)
	if err != nil {
		return store.ObjectInfo{}, err
	}
	return store.ObjectInfo{Key: key, Size: int64(len(v.body)), ETag: v.etag}, nil
}

func (o *testObjects) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	var list []store.ObjectInfo
	err := o.request(ctx, testMethodList, prefix, func() error {
		for key, v := range o.objects {
			if strings.HasPrefix(key, prefix) && key > after {
				list = append(list, store.ObjectInfo{Key: key, Size: int64(len(v.body)), ETag: v.etag})
			}
		}
		slices.SortFunc(list, func(a, b store.ObjectInfo) int { return strings.Compare(a.Key, b.Key) })
		if max > 0 && len(list) > max {
			list = list[:max]
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return list, nil
}

func (o *testObjects) Put(ctx context.Context, key string, data []byte) error {
	return o.request(ctx, testMethodPut, key, func() error {
		o.write(key, data)
		return nil
	})
}

func (o *testObjects) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	var made string
	err := o.request(ctx, testMethodPutIfMatch, key, func() error {
		// The ETag of an object that is not there is empty, and so is the argument that means that.
		if o.objects[key].etag != etag {
			return fmt.Errorf("%s: %w", key, store.ErrPrecondition)
		}
		made = o.write(key, data)
		return nil
	})
	if err != nil {
		return "", err
	}
	return made, nil
}

func (o *testObjects) Name() string { return "the bucket of the test" }

// testSealGate holds one Seal. entered is closed when Seal waits, and returned when it has returned.
type testSealGate struct {
	entered, opened, returned chan struct{}
	once                      sync.Once
}

// open lets Seal go on. A second call does nothing.
func (g *testSealGate) open() {
	g.once.Do(func() { close(g.opened) })
}

// testSealer is a seal.Sealer that can hold Seal of one block.
type testSealer struct {
	seal.Sealer
	mu    sync.Mutex
	gates map[seal.Name]*testSealGate
}

// hold holds the next Seal that is asked for this name. The end of the test opens the gate.
func (s *testSealer) hold(t testing.TB, want seal.Name) *testSealGate {
	g := &testSealGate{entered: make(chan struct{}), opened: make(chan struct{}), returned: make(chan struct{})}
	t.Cleanup(g.open)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gates == nil {
		s.gates = make(map[seal.Name]*testSealGate)
	}
	s.gates[want] = g
	return g
}

func (s *testSealer) Seal(k seal.Kind, plaintext []byte, want seal.Name) ([]byte, error) {
	s.mu.Lock()
	g := s.gates[want]
	delete(s.gates, want)
	s.mu.Unlock()
	if g != nil {
		defer close(g.returned)
		close(g.entered)
		<-g.opened
	}
	return s.Sealer.Seal(k, plaintext, want)
}

func testIsClosed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// testBucket is a filesystem in a bucket in memory, as one mount has it.
type testBucket struct {
	t       testing.TB
	objects *testObjects
	clock   *testClock // the wall clock of the volume
	volume  *volume.Volume
	sealer  *testSealer
	layer   *block.Layer
	store   Store
}

// testNewBucket makes a filesystem in a new bucket, without compression and encryption, and mounts it.
func testNewBucket(t testing.TB, maxChunk uint32) *testBucket {
	t.Helper()
	o := testNewObjects()
	creation, err := volume.JudgeCreation(context.Background(), volume.CreateOptions{Objects: o, MaxChunk: maxChunk}, nil)
	if err == nil {
		_, err = creation.Run(context.Background(), nil)
	}
	if err != nil {
		t.Fatalf("the test itself failed: %v", err)
	}
	return testBucketOn(t, o)
}

// testBucketOn mounts the filesystem in o. The layer has 64 slots, so that its limit does not hide that of Put. It
// has no cache. At the end of the test it is closed, and no goroutine may be left.
func testBucketOn(t testing.TB, o *testObjects) *testBucket {
	t.Helper()
	return testBucketWith(t, o, nil)
}

// testBucketWith is testBucketOn with other Options of the volume. edit is nil for none.
func testBucketWith(t testing.TB, o *testObjects, edit func(v *volume.Options)) *testBucket {
	t.Helper()
	before := runtime.NumGoroutine()
	b := &testBucket{t: t, objects: o, clock: &testClock{now: testStart}}
	options := volume.Options{Objects: o, Log: slog.New(slog.DiscardHandler), Now: b.clock.Now}
	if edit != nil {
		edit(&options)
	}
	var err error
	b.volume, err = volume.Open(context.Background(), options)
	if err != nil {
		t.Fatalf("the test itself failed: %v", err)
	}
	b.sealer = &testSealer{Sealer: b.volume.Sealer()}
	b.layer, err = block.New(block.Options{Objects: o, Sealer: b.sealer, Uploads: 2 * testUploads})
	if err != nil {
		t.Fatalf("the test itself failed: %v", err)
	}
	b.store = NewBucket(b.volume, b.layer)
	t.Cleanup(func() {
		closed := make(chan struct{})
		go func() {
			defer close(closed)
			b.layer.Close()
		}()
		testGet(t, "the block layer closes", closed)
		if !t.Failed() {
			testWantGoroutines(t, "after the block layer has closed", before)
		}
	})
	return b
}

// blocks is count blocks of kind k with size bytes each, which is at least 8. Two blocks with the same number and the
// same size have the same bytes.
func (b *testBucket) blocks(k seal.Kind, first, count, size int) []tree.Block {
	b.t.Helper()
	made := make([]tree.Block, 0, count)
	for i := first; i < first+count; i++ {
		p := bytes.Clone(testNoise()[:size])
		binary.LittleEndian.PutUint64(p, uint64(i))
		r, err := b.layer.Name(k, p)
		if err != nil {
			b.t.Fatalf("the test itself failed: %v", err)
		}
		made = append(made, tree.Block{Ref: r, Plaintext: p})
	}
	return made
}

// data is count data blocks of 200 bytes each.
func (b *testBucket) data(first, count int) []tree.Block {
	b.t.Helper()
	return b.blocks(seal.KindData, first, count, 200)
}

// testBytes is the length of the stored bodies of all these blocks. The filesystem is plain, so each body is its version byte
// and the plaintext (ADR 0073 §3).
func testBytes(blocks []tree.Block) int64 {
	sum := int64(0)
	for _, made := range blocks {
		sum += int64(len(made.Plaintext)) + 1
	}
	return sum
}

// testKeys is the keys of all these blocks, sorted.
func testKeys(blocks []tree.Block) []string {
	var keys []string
	for _, made := range blocks {
		keys = append(keys, made.Ref.Key())
	}
	slices.Sort(keys)
	return keys
}

// puts is the keys of all Puts from request number first on, sorted.
func (b *testBucket) puts(first int) []string {
	var keys []string
	for _, r := range b.objects.since(first) {
		if r.method == testMethodPut {
			keys = append(keys, r.key)
		}
	}
	slices.Sort(keys)
	return keys
}

// sum adds one count of the layer for data and for metadata.
func (b *testBucket) sum(count func(s block.PrefixStats) int64) int64 {
	s := b.layer.Stats()
	return count(s.Data) + count(s.Meta)
}

func (b *testBucket) putErrors() int64 {
	return b.sum(func(s block.PrefixStats) int64 { return s.PutErrors })
}

func (b *testBucket) skipped() int64 {
	return b.sum(func(s block.PrefixStats) int64 { return s.SkippedKnown })
}

func (b *testBucket) refused() int64 {
	return b.sum(func(s block.PrefixStats) int64 { return s.PrefetchRefused })
}

// wantObjects checks that the bucket has these blocks with the right bytes: the byte 0, which is the block version of a regular
// block, and the plaintext (ADR 0073 §3).
func (b *testBucket) wantObjects(blocks []tree.Block) {
	b.t.Helper()
	for i, made := range blocks {
		want := append([]byte{0}, made.Plaintext...)
		if got, ok := b.objects.body(made.Ref.Key()); !ok || !bytes.Equal(got, want) {
			b.t.Errorf("block %d of %d is in the bucket: %v, with %d bytes. Want its %d bytes (ADR 0068 §13)", i, len(blocks), ok, len(got),
				len(want))
		}
	}
}

// testPutResult is how one Put ended.
type testPutResult struct {
	report   Report
	err      error
	returned bool // else it panicked, or its goroutine ended by runtime.Goexit
	panicked any
}

// begin starts Put on its own goroutine.
func (b *testBucket) begin(ctx context.Context, blocks []tree.Block) <-chan testPutResult {
	done := make(chan testPutResult, 1)
	go func() {
		var r testPutResult
		defer func() {
			r.panicked = recover()
			done <- r
		}()
		r.report, r.err = b.store.Put(ctx, blocks)
		r.returned = true
	}()
	return done
}

// until waits for cond while a Put runs that must not end before. The look at cond that ends the wait decides. A second one could
// give false while Put still runs, and the receive from done would then hang.
func (b *testBucket) until(what string, done <-chan testPutResult, cond func() bool) {
	b.t.Helper()
	var isMet bool
	testUntil(b.t, what, func() bool {
		isMet = cond()
		return isMet || len(done) > 0
	})
	if !isMet {
		r := <-done
		b.t.Fatalf("Put ended before this happened: %s. It returned: %v, with the error %v and the panic %v (ADR 0068 §13)", what, r.returned, r.err,
			r.panicked)
	}
}

// full waits until as many Puts of the store run as can.
func (b *testBucket) full(done <-chan testPutResult) {
	b.t.Helper()
	b.until("32 uploads run", done, func() bool {
		running, _ := b.objects.atOnce()
		return running >= testUploads
	})
}

// stillRuns checks after a pause that Put has not ended.
func (b *testBucket) stillRuns(when string, done <-chan testPutResult) {
	b.t.Helper()
	time.Sleep(testPause)
	select {
	case r := <-done:
		b.t.Fatalf("Put ended %s, while uploads of it run. It returned: %v, with the error %v and the panic %v (ADR 0068 §13)", when, r.returned, r.err,
			r.panicked)
	default:
	}
}

// ends waits for a Put that must return.
func (b *testBucket) ends(done <-chan testPutResult) (Report, error) {
	b.t.Helper()
	r := testGet(b.t, "Put returns", done)
	if !r.returned {
		b.t.Fatalf("Put did not return. The value of its panic is %v, and nil is a runtime.Goexit (ADR 0068 §13)", r.panicked)
	}
	return r.report, r.err
}

// put is a whole Put that must return.
func (b *testBucket) put(ctx context.Context, blocks []tree.Block) (Report, error) {
	b.t.Helper()
	return b.ends(b.begin(ctx, blocks))
}

// stores is a whole Put that must succeed.
func (b *testBucket) stores(blocks []tree.Block) Report {
	b.t.Helper()
	report, err := b.put(context.Background(), blocks)
	if err != nil {
		b.t.Fatalf("Put of %d blocks = %v, want nil (ADR 0068 §13)", len(blocks), err)
	}
	return report
}

// testWantFailed checks an error that matches want, beside a zero report.
func testWantFailed(t testing.TB, what string, report Report, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("%s = %v, want an error that matches %q (ADR 0068 §13)", what, err, want)
	}
	if report != (Report{}) {
		t.Errorf("%s gives the report %+v beside an error, want a zero one (ADR 0068 §13)", what, report)
	}
}

// testWantBare checks that the error is ctx.Err() itself, beside a zero report.
func testWantBare(t testing.TB, ctx context.Context, report Report, err error) {
	t.Helper()
	if want := ctx.Err(); want == nil || err != want {
		t.Errorf("Put = %#v, want ctx.Err() itself, which is %#v (ADR 0068 §13)", err, want)
	}
	if report != (Report{}) {
		t.Errorf("Put gives the report %+v beside an error, want a zero one (ADR 0068 §13)", report)
	}
}

func testEndedContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// TestPutRuns32AtOnce covers ADR 0068 §13: at most 32 uploads run at once, they start in the order of the list, and
// nil means that each block is stored.
func TestPutRuns32AtOnce(t *testing.T) {
	b := testNewBucket(t, 4096)
	blocks := b.data(0, 100)
	gate := testNewGate(t, false)
	b.objects.on(testMethodPut, "", testRule{gate: gate})
	first := b.objects.count()

	done := b.begin(context.Background(), blocks)
	b.full(done)
	b.stillRuns("before the store has answered", done)
	if running, _ := b.objects.atOnce(); running != testUploads {
		t.Errorf("%d uploads run at once, want 32 (ADR 0068 §13)", running)
	}
	if got, want := b.puts(first), testKeys(blocks[:testUploads]); !slices.Equal(got, want) {
		t.Errorf("the uploads that run are %v, want the first 32 of the list, %v (ADR 0068 §13)", got, want)
	}

	gate.open()
	report, err := b.ends(done)
	if err != nil {
		t.Fatalf("Put = %v, want nil (ADR 0068 §13)", err)
	}
	if _, most := b.objects.atOnce(); most != testUploads {
		t.Errorf("%d uploads ran at once at most, want 32 (ADR 0068 §13)", most)
	}
	if want := testBytes(blocks); report.Sent != want {
		t.Errorf("Put says that it sent %d bytes, want %d (ADR 0068 §13)", report.Sent, want)
	}
	if got, want := b.puts(first), testKeys(blocks); !slices.Equal(got, want) {
		t.Errorf("Put made %d uploads, want one for each of the 100 blocks (ADR 0068 §13)", len(got))
	}
	b.wantObjects(blocks)
}

// TestPutStopsAfterAnError covers ADR 0068 §13: after the first error no new upload starts. A goroutine notes its
// error before another block can take its place.
func TestPutStopsAfterAnError(t *testing.T) {
	t.Run("all 32 fail together", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		gate := testNewGate(t, false)
		b.objects.on(testMethodPut, "", testRule{gate: gate, err: testErrStore})
		first := b.objects.count()
		done := b.begin(context.Background(), b.data(0, 100))
		b.full(done)
		gate.open()
		report, err := b.ends(done)
		testWantFailed(t, "Put", report, err, testErrStore)
		if got := len(b.puts(first)); got != testUploads {
			t.Errorf("Put made %d uploads, want only the 32 that ran before the first error (ADR 0068 §13)", got)
		}
	})
	t.Run("each fails at once", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		b.objects.on(testMethodPut, "", testRule{err: testErrStore})
		for try := range 20 {
			first := b.objects.count()
			report, err := b.put(context.Background(), b.data(100*try, 100))
			testWantFailed(t, "Put", report, err, testErrStore)
			if got := len(b.puts(first)); got < 1 || got > testUploads {
				t.Errorf("Put number %d made %d uploads, want 1 to 32, since each of them fails (ADR 0068 §13)", try, got)
			}
		}
	})
}

// TestPutLetsTheOthersEnd covers ADR 0068 §13: after an error the uploads that run are not cancelled, and Put returns
// only when they have ended.
func TestPutLetsTheOthersEnd(t *testing.T) {
	const bad = 5
	b := testNewBucket(t, 4096)
	blocks := b.data(0, 100)
	gate, failing := testNewGate(t, false), testNewGate(t, false)
	b.objects.on(testMethodPut, "", testRule{gate: gate})
	b.objects.on(testMethodPut, blocks[bad].Ref.Key(), testRule{gate: failing, err: testErrStore})

	done := b.begin(context.Background(), blocks)
	b.until("32 uploads wait in the store", done, func() bool { return gate.entered.Load()+failing.entered.Load() >= testUploads })
	failing.open()
	b.until("one upload has failed", done, func() bool { return b.putErrors() == 1 })
	b.stillRuns("after one upload has failed", done)
	if n := gate.cut.Load(); n != 0 {
		t.Errorf("%d uploads were cancelled after the error of another one, want 0 (ADR 0068 §13)", n)
	}
	gate.open()
	report, err := b.ends(done)
	testWantFailed(t, "Put", report, err, testErrStore)
	b.wantObjects(slices.Concat(blocks[:bad], blocks[bad+1:testUploads]))
}

// TestPutSendsOnlyTheRest covers ADR 0068 §13, A point after a failed one: the block layer skips what is stored, and
// Sent has only what this Put sent.
func TestPutSendsOnlyTheRest(t *testing.T) {
	b := testNewBucket(t, 4096)
	var blocks []tree.Block
	for i := range 100 {
		blocks = append(blocks, b.blocks(seal.KindData, i, 1, 100+i)...)
	}
	b.objects.on(testMethodPut, blocks[50].Ref.Key(), testRule{err: testErrStore})
	report, err := b.put(context.Background(), blocks)
	testWantFailed(t, "Put", report, err, testErrStore)
	b.objects.clear()

	var rest []tree.Block
	for _, made := range blocks {
		if _, ok := b.objects.body(made.Ref.Key()); !ok {
			rest = append(rest, made)
		}
	}
	if len(rest) == 0 || len(rest) == len(blocks) {
		t.Fatalf("%d of 100 blocks are not stored after a Put that failed at number 50, and the test needs a part", len(rest))
	}
	first := b.objects.count()
	if got, want := b.stores(blocks).Sent, testBytes(rest); got != want {
		t.Errorf("the second Put says that it sent %d bytes, want %d, the bytes of the %d blocks that were not stored (ADR 0068 §13)", got, want, len(rest))
	}
	if got, want := b.puts(first), testKeys(rest); !slices.Equal(got, want) {
		t.Errorf("the second Put made %d uploads, want exactly the %d blocks that were not stored (ADR 0068 §13)", len(got), len(want))
	}
	b.wantObjects(blocks)

	first = b.objects.count()
	if got := b.stores(blocks).Sent; got != 0 {
		t.Errorf("a Put of blocks that are all stored says that it sent %d bytes, want 0 (ADR 0068 §13)", got)
	}
	if got := b.objects.since(first); len(got) != 0 {
		t.Errorf("a Put of blocks that are all stored made the requests %v, want none (ADR 0068 §13)", got)
	}
}

// TestPutAndTheEndOfTheContext covers ADR 0068 §13: Put looks at ctx before each start, and gives ctx.Err() as it is.
// If all blocks are stored, the end of ctx is no error.
func TestPutAndTheEndOfTheContext(t *testing.T) {
	t.Run("before new blocks", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		blocks := b.data(0, 100)
		first, ctx := b.objects.count(), testEndedContext()
		report, err := b.put(ctx, blocks)
		testWantBare(t, ctx, report, err)
		if got := b.objects.since(first); len(got) != 0 {
			t.Errorf("Put with a ctx that has ended made the requests %v, want none (ADR 0068 §13)", got)
		}
	})
	t.Run("before blocks that are stored", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		blocks := b.data(0, 100)
		b.stores(blocks)
		skipped, ctx := b.skipped(), testEndedContext()
		report, err := b.put(ctx, blocks)
		testWantBare(t, ctx, report, err)
		if got := b.skipped() - skipped; got != 0 {
			t.Errorf("Put with a ctx that has ended started %d uploads of stored blocks, want 0 (ADR 0068 §13)", got)
		}
	})
	t.Run("while 32 uploads wait", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		gate := testNewGate(t, false)
		b.objects.on(testMethodPut, "", testRule{gate: gate})
		first := b.objects.count()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := b.begin(ctx, b.data(0, 100))
		b.full(done)
		cancel()
		report, err := b.ends(done)
		testWantBare(t, ctx, report, err)
		if got := len(b.puts(first)); got != testUploads {
			t.Errorf("Put made %d uploads, want the 32 that ran before the end of ctx (ADR 0068 §13)", got)
		}
		if got := gate.cut.Load(); got != testUploads {
			t.Errorf("%d of the 32 uploads saw the end of ctx, want all, since they have the ctx of Put (ADR 0068 §13)", got)
		}
	})
	t.Run("before the stored part of a list", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		blocks := b.data(0, 100)
		b.stores(blocks[testUploads:])
		gate := testNewGate(t, true)
		b.objects.on(testMethodPut, "", testRule{gate: gate})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := b.begin(ctx, blocks)
		b.full(done)
		skipped := b.skipped()
		cancel()
		gate.open()
		report, err := b.ends(done)
		testWantBare(t, ctx, report, err)
		if got := b.skipped() - skipped; got != 0 {
			t.Errorf("Put started %d uploads after the end of ctx, want 0 (ADR 0068 §13)", got)
		}
		b.wantObjects(blocks[:testUploads])
	})
	t.Run("with an empty list", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		first := b.objects.count()
		for _, ctx := range []context.Context{testEndedContext(), context.Background()} {
			for _, blocks := range [][]tree.Block{nil, {}} {
				report, err := b.put(ctx, blocks)
				if err != nil || report.Sent != 0 {
					t.Errorf("Put of an empty list = %+v, %v, want Sent 0 and nil, also after the end of ctx (ADR 0068 §13)", report, err)
				}
			}
		}
		if got := b.objects.since(first); len(got) != 0 {
			t.Errorf("Put of an empty list made the requests %v, want none (ADR 0068 §13)", got)
		}
	})
	t.Run("in the last upload", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		blocks := b.data(0, 40)
		gate := testNewGate(t, true)
		b.objects.on(testMethodPut, blocks[39].Ref.Key(), testRule{gate: gate})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		first := b.objects.count()
		done := b.begin(ctx, blocks)
		b.until("all uploads have begun, and only the last one still runs", done, func() bool {
			// The number of the requests comes first. Once all have begun, running can only fall, so a 1 after that stays until the
			// gate opens. In the other order, more uploads could begin between the two looks.
			if len(b.puts(first)) != len(blocks) {
				return false
			}
			running, _ := b.objects.atOnce()
			return gate.entered.Load() == 1 && running == 1
		})
		cancel()
		gate.open()
		report, err := b.ends(done)
		if want := testBytes(blocks); err != nil || report.Sent != want {
			t.Errorf("Put = %+v, %v, want %d bytes and nil, since every block is stored (ADR 0068 §13)", report, err, want)
		}
		b.wantObjects(blocks)
	})
	t.Run("after an error of the store", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		blocks := b.data(0, 2)
		// The first upload fails only when the other one runs, since no new one starts after an error.
		failing, gate := testNewGate(t, false), testNewGate(t, true)
		b.objects.on(testMethodPut, blocks[0].Ref.Key(), testRule{gate: failing, err: testErrStore})
		b.objects.on(testMethodPut, blocks[1].Ref.Key(), testRule{gate: gate})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := b.begin(ctx, blocks)
		b.until("both uploads run", done, func() bool { return failing.entered.Load() == 1 && gate.entered.Load() == 1 })
		failing.open()
		b.until("one upload has failed", done, func() bool { return b.putErrors() == 1 })
		cancel()
		gate.open()
		report, err := b.ends(done)
		testWantBare(t, ctx, report, err)
	})
}

// wrong is a block with the Ref of another one.
func (b *testBucket) wrong(i int) tree.Block {
	b.t.Helper()
	two := b.data(i, 2)
	return tree.Block{Ref: two[0].Ref, Plaintext: two[1].Plaintext}
}

// TestPutOfAWrongBlock covers ADR 0068 §13: block.ErrInvalid and block.ErrChanged count before the end of ctx and
// before an error of the store.
func TestPutOfAWrongBlock(t *testing.T) {
	t.Run("alone", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		sound := b.data(0, 1)[0]
		for _, tc := range []struct {
			name string
			made tree.Block
			want error
		}{
			{"a plaintext with another name", b.wrong(10), block.ErrChanged},
			{"a zero Ref", tree.Block{Plaintext: sound.Plaintext}, block.ErrInvalid},
			{"a chunk above the largest one", tree.Block{Ref: sound.Ref, Plaintext: testNoise()[:4097]}, block.ErrInvalid},
		} {
			first := b.objects.count()
			report, err := b.put(context.Background(), []tree.Block{tc.made})
			testWantFailed(t, "Put of "+tc.name, report, err, tc.want)
			if got := b.objects.since(first); len(got) != 0 {
				t.Errorf("Put of %s made the requests %v, want none (ADR 0063 §8)", tc.name, got)
			}
		}
	})
	t.Run("and the end of ctx", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		wrong := b.wrong(0)
		held := b.sealer.hold(t, wrong.Ref.Name)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := b.begin(ctx, []tree.Block{wrong})
		b.until("the wrong block is sealed", done, func() bool { return testIsClosed(held.entered) })
		cancel()
		held.open()
		report, err := b.ends(done)
		testWantFailed(t, "Put of a wrong block whose ctx has ended", report, err, block.ErrChanged)
	})
	for _, isWrongFirst := range []bool{true, false} {
		for _, isStoreFirst := range []bool{true, false} {
			t.Run(fmt.Sprintf("and an error of the store, wrong block first %v, store first %v", isWrongFirst, isStoreFirst), func(t *testing.T) {
				b := testNewBucket(t, 4096)
				wrong, sound := b.wrong(0), b.data(10, 1)[0]
				blocks := []tree.Block{sound, wrong}
				if isWrongFirst {
					blocks = []tree.Block{wrong, sound}
				}
				gate := testNewGate(t, false)
				b.objects.on(testMethodPut, sound.Ref.Key(), testRule{gate: gate, err: testErrStore})
				held := b.sealer.hold(t, wrong.Ref.Name)
				done := b.begin(context.Background(), blocks)
				b.until("both uploads run", done, func() bool { return testIsClosed(held.entered) && gate.entered.Load() == 1 })
				if isStoreFirst {
					gate.open()
					b.until("the store has failed", done, func() bool { return b.putErrors() == 1 })
					b.stillRuns("after the error of the store", done)
					held.open()
				} else {
					held.open()
					b.until("the wrong block is refused", done, func() bool { return testIsClosed(held.returned) })
					b.stillRuns("after the refusal of the wrong block", done)
					gate.open()
				}
				report, err := b.ends(done)
				testWantFailed(t, "Put of a wrong block beside an error of the store", report, err, block.ErrChanged)
			})
		}
	}
}

// TestPutWhenAnUploadExits covers ADR 0068 §13: an upload that ends by runtime.Goexit is an error. None runs in the
// goroutine of the caller, since Put would never return then.
func TestPutWhenAnUploadExits(t *testing.T) {
	for _, tc := range []struct {
		name      string
		count, at int
	}{{"the first", 40, 0}, {"the last", 40, 39}, {"the only one", 1, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			b := testNewBucket(t, 4096)
			blocks := b.data(0, tc.count)
			b.objects.on(testMethodPut, blocks[tc.at].Ref.Key(), testRule{exits: true})
			report, err := b.put(context.Background(), blocks)
			if err == nil || report != (Report{}) {
				t.Errorf("Put = %+v, %v, want a zero report and an error, since one upload has no result (ADR 0068 §13)", report, err)
			}
			if _, ok := b.objects.body(blocks[tc.at].Ref.Key()); ok {
				t.Error("the block whose upload ended without a result is stored, and the test needs one that is not")
			}
		})
	}
	t.Run("all 32", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		gate := testNewGate(t, false)
		b.objects.on(testMethodPut, "", testRule{gate: gate, exits: true})
		first := b.objects.count()
		done := b.begin(context.Background(), b.data(0, 100))
		b.full(done)
		gate.open()
		if _, err := b.ends(done); err == nil {
			t.Error("Put = nil, want an error, since 32 uploads have no result (ADR 0068 §13)")
		}
		if got := len(b.puts(first)); got != testUploads {
			t.Errorf("Put made %d uploads, want only the 32 that ran before the first Goexit (ADR 0068 §13)", got)
		}
	})
}

// testCrash is the value of a panic.
type testCrash struct {
	text string
}

// TestPutWhenAnUploadPanics covers ADR 0068 §13: a panic of an upload stops new starts, waits for the uploads that
// run, and goes on in the goroutine that called Put, before any error.
func TestPutWhenAnUploadPanics(t *testing.T) {
	want := testCrash{"the store panics"}
	wantPanic := func(t *testing.T, done <-chan testPutResult) {
		t.Helper()
		r := testGet(t, "Put ends", done)
		if r.returned || r.panicked != any(want) {
			t.Errorf("Put returned: %v, with the error %v and the panic %#v. Want the panic %#v (ADR 0068 §13)", r.returned, r.err, r.panicked, want)
		}
	}
	for _, isWithError := range []bool{false, true} {
		t.Run(fmt.Sprintf("beside an error of the store: %v", isWithError), func(t *testing.T) {
			b := testNewBucket(t, 4096)
			blocks := b.data(0, testUploads)
			gate, failing, panicking := testNewGate(t, false), testNewGate(t, false), testNewGate(t, false)
			b.objects.on(testMethodPut, "", testRule{gate: gate})
			b.objects.on(testMethodPut, blocks[7].Ref.Key(), testRule{gate: panicking, panics: want})
			if isWithError {
				b.objects.on(testMethodPut, blocks[3].Ref.Key(), testRule{gate: failing, err: testErrStore})
			}
			done := b.begin(context.Background(), blocks)
			b.full(done)
			if isWithError {
				failing.open()
				b.until("one upload has failed", done, func() bool { return b.putErrors() == 1 })
			}
			panicking.open()
			b.stillRuns("after the panic of one upload", done)
			if n := gate.cut.Load(); n != 0 {
				t.Errorf("%d uploads were cancelled after the panic of another one, want 0 (ADR 0068 §13)", n)
			}
			gate.open()
			wantPanic(t, done)
		})
	}
	t.Run("all 32", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		gate := testNewGate(t, false)
		b.objects.on(testMethodPut, "", testRule{gate: gate, panics: want})
		first := b.objects.count()
		done := b.begin(context.Background(), b.data(0, 100))
		b.full(done)
		gate.open()
		wantPanic(t, done)
		if got := len(b.puts(first)); got != testUploads {
			t.Errorf("Put made %d uploads, want only the 32 that ran before the first panic (ADR 0068 §13)", got)
		}
	})
}

// TestReportOfPut covers ADR 0068 §13, The report: Sent has the bodies of data and of metadata that this call sent,
// and Took is the time of the whole call.
func TestReportOfPut(t *testing.T) {
	b := testNewBucket(t, 4096)
	data := b.blocks(seal.KindData, 0, 10, 300)
	nodes := b.blocks(seal.KindIndirect, 100, 5, 1000)
	leaves := b.blocks(seal.KindDirent, 200, 4, 2000)
	records := b.blocks(seal.KindInodeFile, 300, 3, 65_536)
	known := slices.Concat(data[:4], nodes[:2], records[:1])
	if got, want := b.stores(known).Sent, testBytes(known); got != want {
		t.Errorf("Put says that it sent %d bytes, want %d (ADR 0068 §13)", got, want)
	}

	gate := testNewGate(t, false)
	b.objects.on(testMethodPut, "", testRule{gate: gate})
	begun := time.Now()
	done := b.begin(context.Background(), slices.Concat(data, nodes, leaves, records))
	b.until("the uploads wait in the store", done, func() bool { return gate.entered.Load() > 0 })
	b.stillRuns("before the store has answered", done)
	gate.open()
	report, err := b.ends(done)
	all := time.Since(begun)
	if err != nil {
		t.Fatalf("Put = %v, want nil (ADR 0068 §13)", err)
	}
	if want := testBytes(slices.Concat(data[4:], nodes[2:], leaves, records[1:])); report.Sent != want {
		t.Errorf("Put says that it sent %d bytes, want %d, those of the blocks that were not stored (ADR 0068 §13)", report.Sent, want)
	}
	if report.Took < testPause || report.Took > all {
		t.Errorf("Put says that it took %v, want from %v, for which the store did not answer, to %v (ADR 0068 §13)", report.Took, testPause, all)
	}
}

// wantDurable checks what Durable gives.
func (b *testBucket) wantDurable(when string, root inode.FileRecord, change uint64) {
	b.t.Helper()
	if gotRoot, gotChange := b.store.Durable(); !reflect.DeepEqual(gotRoot, root) || gotChange != change {
		b.t.Errorf("Durable %s = %+v, %d, want %+v, %d (ADR 0068 §13)", when, gotRoot, gotChange, root, change)
	}
}

// swap is a Swap to the same root with the counter one higher.
func (b *testBucket) swap() (Report, error) {
	info := b.volume.Info()
	return b.store.Swap(context.Background(), info.Active, info.Change+1)
}

// doubt makes a Swap whose reply is lost, and whose read fails. isDone says whether its write is done.
func (b *testBucket) doubt(isDone bool) {
	b.t.Helper()
	info := b.volume.Info()
	b.objects.on("", seal.FsinfoObjectKey, testRule{err: testErrStore})
	write := testRule{err: testErrStore}
	if isDone {
		write = testRule{lost: testErrStore}
	}
	b.objects.on(testMethodPutIfMatch, seal.FsinfoObjectKey, write)
	report, err := b.swap()
	testWantFailed(b.t, "Swap whose reply is lost", report, err, volume.ErrInDoubt)
	b.wantDurable("in doubt", info.Active, info.Change)
	b.objects.clear()
}

// TestSwapOfTheBucket covers ADR 0068 §13: Swap is that of the volume, and Durable gives the new state only after it.
func TestSwapOfTheBucket(t *testing.T) {
	b := testNewBucket(t, 4096)
	info := b.volume.Info()
	b.wantDurable("before a Swap", info.Active, info.Change)
	gate := testNewGate(t, false)
	b.objects.on(testMethodPutIfMatch, seal.FsinfoObjectKey, testRule{gate: gate})
	done := make(chan testPutResult, 1)
	go func() {
		report, err := b.swap()
		done <- testPutResult{report: report, err: err, returned: true}
	}()
	testUntil(t, "the write of fsinfo waits in the store", func() bool { return gate.entered.Load() == 1 || len(done) > 0 })
	b.wantDurable("during a Swap", info.Active, info.Change)
	gate.open()
	r := testGet(t, "Swap returns", done)
	if r.err != nil {
		t.Fatalf("Swap = %v, want nil (ADR 0068 §13)", r.err)
	}
	if r.report.Sent != 0 || r.report.Took <= 0 {
		t.Errorf("Swap gives the report %+v, want Sent 0 and Took above 0 (ADR 0068 §13)", r.report)
	}
	b.wantDurable("after a Swap", info.Active, info.Change+1)
}

// TestDoubtOfTheBucket covers ADR 0068 §5 and §13: a Swap whose outcome nobody knows is a doubt, and Settle and
// Refresh end it. Durable then has the new state only if the write was done.
func TestDoubtOfTheBucket(t *testing.T) {
	for _, isDone := range []bool{true, false} {
		t.Run(fmt.Sprintf("Settle, write done %v", isDone), func(t *testing.T) {
			b := testNewBucket(t, 4096)
			info := b.volume.Info()
			b.doubt(isDone)
			if err := b.store.Settle(context.Background()); err != nil {
				t.Fatalf("Settle = %v, want nil (ADR 0068 §13)", err)
			}
			want := info.Change
			if isDone {
				want++
			}
			b.wantDurable("after the doubt", info.Active, want)
		})
		t.Run(fmt.Sprintf("Settle while the store is away, write done %v", isDone), func(t *testing.T) {
			b := testNewBucket(t, 4096)
			info := b.volume.Info()
			b.doubt(isDone)
			b.objects.stop()
			for range 2 {
				if err := b.store.Settle(context.Background()); !errors.Is(err, volume.ErrInDoubt) {
					t.Fatalf("Settle while the store is away = %v, want volume.ErrInDoubt (ADR 0068 §13)", err)
				}
				b.wantDurable("while the store is away", info.Active, info.Change)
			}
			b.objects.back()
			if err := b.store.Settle(context.Background()); err != nil {
				t.Fatalf("Settle when the store is back = %v, want nil (ADR 0068 §13)", err)
			}
		})
		t.Run(fmt.Sprintf("Settle after another mount has written, write done %v", isDone), func(t *testing.T) {
			b := testNewBucket(t, 4096)
			info := b.volume.Info()
			b.doubt(isDone)
			if _, err := testBucketOn(t, b.objects).swap(); err != nil {
				t.Fatalf("the Swap of the other mount = %v, want nil (ADR 0068 §13)", err)
			}
			if err := b.store.Settle(context.Background()); !errors.Is(err, volume.ErrDiverged) {
				t.Errorf("Settle after another mount has written = %v, want volume.ErrDiverged (ADR 0067 §8, ADR 0068 §13)", err)
			}
			b.wantDurable("after a divergence", info.Active, info.Change)
		})
	}
	t.Run("Refresh", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		info := b.volume.Info()
		b.doubt(true)
		if isNew, err := b.store.Refresh(context.Background()); !isNew || err != nil {
			t.Errorf("Refresh in doubt = %v, %v, want true and nil, since the write was done (ADR 0067 §9)", isNew, err)
		}
		b.wantDurable("after the doubt", info.Active, info.Change+1)
	})
}

// cuts runs f, which must make a request that waits at the gate, and ends its ctx there. It gives the error of f.
func (b *testBucket) cuts(what string, gate *testGate, f func(ctx context.Context) error) error {
	b.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- f(ctx) }()
	testUntil(b.t, "a request of "+what+" waits in the store", func() bool { return gate.entered.Load() > 0 || len(done) > 0 })
	if gate.entered.Load() == 0 {
		b.t.Fatalf("%s = %v without the request that the test holds (ADR 0068 §13)", what, <-done)
	}
	cancel()
	testUntil(b.t, "the request of "+what+" sees the end of ctx", func() bool { return gate.cut.Load()+gate.endless.Load() > 0 })
	if gate.cut.Load() == 0 {
		b.t.Fatalf("the request of %s has a ctx that never ends, want that of the caller (ADR 0068 §13)", what)
	}
	return testGet(b.t, what+" returns", done)
}

// TestEndOfTheContextInTheBucket covers ADR 0068 §13, Where ctx can end, and ADR 0067 §8 and §9: Swap, Settle and Refresh
// give their ctx to the volume. A request that its ctx ends is not done here.
func TestEndOfTheContextInTheBucket(t *testing.T) {
	t.Run("before Swap", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		info := b.volume.Info()
		first := b.objects.count()
		report, err := b.store.Swap(testEndedContext(), info.Active, info.Change+1)
		testWantFailed(t, "Swap after the end of ctx", report, err, volume.ErrNotStored)
		testWantFailed(t, "Swap after the end of ctx", report, err, context.Canceled)
		for _, r := range b.objects.since(first) {
			if r.method == testMethodPut || r.method == testMethodPutIfMatch {
				t.Errorf("Swap after the end of ctx made the request %v, want no write (ADR 0067 §8)", r)
			}
		}
		b.wantDurable("after a Swap whose ctx had ended", info.Active, info.Change)
	})
	t.Run("in the write of Swap", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		info := b.volume.Info()
		gate := testNewGate(t, false)
		b.objects.on(testMethodPutIfMatch, seal.FsinfoObjectKey, testRule{gate: gate})
		var report Report
		err := b.cuts("Swap", gate, func(ctx context.Context) error {
			var err error
			report, err = b.store.Swap(ctx, info.Active, info.Change+1)
			return err
		})
		testWantFailed(t, "Swap whose ctx ends in its write", report, err, volume.ErrInDoubt)
		b.wantDurable("in doubt", info.Active, info.Change)
		if err := b.store.Settle(context.Background()); err != nil {
			t.Fatalf("Settle with another ctx = %v, want nil (ADR 0067 §8)", err)
		}
		b.wantDurable("after the doubt, since the write was not done", info.Active, info.Change)
	})
	t.Run("in the read of Settle", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		info := b.volume.Info()
		b.doubt(true)
		gate := testNewGate(t, false)
		b.objects.on("", seal.FsinfoObjectKey, testRule{gate: gate})
		if err := b.cuts("Settle", gate, b.store.Settle); !errors.Is(err, volume.ErrInDoubt) {
			t.Fatalf("Settle whose ctx ends in its read = %v, want volume.ErrInDoubt (ADR 0068 §13)", err)
		}
		b.wantDurable("in doubt", info.Active, info.Change)
		b.objects.clear()
		if err := b.store.Settle(context.Background()); err != nil {
			t.Fatalf("Settle with another ctx = %v, want nil (ADR 0067 §8)", err)
		}
		b.wantDurable("after the doubt, since the write was done", info.Active, info.Change+1)
	})
	t.Run("in the read of Refresh", func(t *testing.T) {
		b := testNewBucket(t, 4096)
		info := b.volume.Info()
		b.clock.set(testRefreshAfter + time.Second)
		gate := testNewGate(t, false)
		b.objects.on("", seal.FsinfoObjectKey, testRule{gate: gate})
		var isNew bool
		err := b.cuts("Refresh", gate, func(ctx context.Context) error {
			var err error
			isNew, err = b.store.Refresh(ctx)
			return err
		})
		if isNew || !errors.Is(err, context.Canceled) {
			t.Errorf("Refresh whose ctx ends in its read = %v, %v, want false and context.Canceled (ADR 0067 §9)", isNew, err)
		}
		b.wantDurable("after a Refresh whose ctx has ended", info.Active, info.Change)
	})
}

// TestRefreshOfTheBucket covers ADR 0068 §13 and ADR 0067 §9: without a doubt, Refresh reads fsinfo only after 6
// hours without contact.
func TestRefreshOfTheBucket(t *testing.T) {
	b := testNewBucket(t, 4096)
	refresh := func(at time.Duration, want int) {
		t.Helper()
		b.clock.set(at)
		first := b.objects.count()
		if isNew, err := b.store.Refresh(context.Background()); isNew || err != nil {
			t.Errorf("Refresh after %v = %v, %v, want false and nil (ADR 0067 §9)", at, isNew, err)
		}
		got := b.objects.since(first)
		if len(got) != want {
			t.Errorf("Refresh after %v made the requests %v, want %d (ADR 0067 §9)", at, got, want)
		}
		for _, r := range got {
			if r.key != seal.FsinfoObjectKey || !strings.HasPrefix(r.method, testMethodGet) {
				t.Errorf("Refresh after %v made the request %v, want a read of fsinfo (ADR 0067 §9)", at, r)
			}
		}
	}
	refresh(time.Minute, 0)
	refresh(testRefreshAfter-time.Minute, 0)
	refresh(testRefreshAfter+time.Second, 1)
	refresh(testRefreshAfter+time.Minute, 0)
}

// TestDivergedBucket covers ADR 0068 §13: Refresh and Swap give the volume.ErrDiverged of the volume, after another
// writer has stored a point.
func TestDivergedBucket(t *testing.T) {
	for _, isRefresh := range []bool{true, false} {
		t.Run(fmt.Sprintf("Refresh %v", isRefresh), func(t *testing.T) {
			b := testNewBucket(t, 4096)
			info := b.volume.Info()
			other := testBucketOn(t, b.objects)
			if _, err := other.swap(); err != nil {
				t.Fatalf("the Swap of the other mount = %v, want nil (ADR 0068 §13)", err)
			}
			if isRefresh {
				b.clock.set(testRefreshAfter + time.Second)
				if isNew, err := b.store.Refresh(context.Background()); isNew || !errors.Is(err, volume.ErrDiverged) {
					t.Errorf("Refresh = %v, %v, want false and volume.ErrDiverged (ADR 0068 §13)", isNew, err)
				}
			} else {
				report, err := b.swap()
				testWantFailed(t, "Swap after that of another mount", report, err, volume.ErrDiverged)
			}
			b.wantDurable("after a divergence", info.Active, info.Change)
		})
	}
}

// fetches checks that the layer gives a block back.
func (b *testBucket) fetches(when string, made tree.Block) {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testLimit)
	defer cancel()
	if got, err := b.layer.Fetch(ctx, made.Ref); err != nil || !bytes.Equal(got, made.Plaintext) {
		b.t.Errorf("Fetch %s gives %d bytes and %v, want the %d bytes of the block (ADR 0063 §12)", when, len(got), err, len(made.Plaintext))
	}
}

// TestQuietBucket covers ADR 0068 §13: Quiet stops the prefetch of the layer, and nothing else.
func TestQuietBucket(t *testing.T) {
	b := testNewBucket(t, 4096)
	blocks := b.data(0, 2)
	b.stores(blocks[:1])
	if !b.layer.Prefetch(context.Background(), blocks[0].Ref) {
		t.Fatal("Prefetch before Quiet = false, and the test needs true (ADR 0063 §2)")
	}
	refused := b.refused()
	b.store.Quiet()
	if b.layer.Prefetch(context.Background(), blocks[0].Ref) {
		t.Error("Prefetch after Quiet = true, want false (ADR 0068 §13)")
	}
	if got := b.refused() - refused; got != 1 {
		t.Errorf("the layer has refused %d prefetches after Quiet, want 1 (ADR 0063 §10)", got)
	}
	b.stores(blocks)
	b.wantObjects(blocks)
	b.fetches("after Quiet", blocks[0])
	b.fetches("after Quiet", blocks[1])
}

// testListener counts the calls that it gets.
type testListener struct {
	calls atomic.Int64
}

func (l *testListener) Ended(error) { l.calls.Add(1) }
func (l *testListener) Space(int64) { l.calls.Add(1) }

// TestListenerOfTheBucket covers ADR 0068 §13: NewBucket never calls the Listener.
func TestListenerOfTheBucket(t *testing.T) {
	b := testNewBucket(t, 4096)
	l := &testListener{}
	b.store.Watch(l)
	b.stores(b.data(0, 10))
	if _, err := b.swap(); err != nil {
		t.Fatalf("Swap = %v, want nil (ADR 0068 §13)", err)
	}
	b.doubt(true)
	if err := b.store.Settle(context.Background()); err != nil {
		t.Fatalf("Settle = %v, want nil (ADR 0068 §13)", err)
	}
	if _, err := testBucketOn(t, b.objects).swap(); err != nil {
		t.Fatalf("the Swap of the other mount = %v, want nil (ADR 0068 §13)", err)
	}
	if _, err := b.swap(); !errors.Is(err, volume.ErrDiverged) {
		t.Fatalf("Swap after that of another mount = %v, want volume.ErrDiverged (ADR 0068 §13)", err)
	}
	b.store.Quiet()
	if err := b.store.Close(context.Background()); err != nil {
		t.Errorf("Close = %v, want nil (ADR 0068 §13)", err)
	}
	time.Sleep(testPause)
	if n := l.calls.Load(); n != 0 {
		t.Errorf("the Listener was called %d times, want 0 (ADR 0068 §13)", n)
	}
}

// TestCloseOfTheBucket covers ADR 0068 §13: Close closes the layer, gives nil and does not look at ctx.
func TestCloseOfTheBucket(t *testing.T) {
	for _, ctx := range []context.Context{context.Background(), testEndedContext()} {
		t.Run(fmt.Sprintf("ctx has ended with %v", ctx.Err()), func(t *testing.T) {
			b := testNewBucket(t, 4096)
			blocks := b.data(0, 100)
			b.stores(blocks[:50])
			done := make(chan error, 1)
			go func() { done <- b.store.Close(ctx) }()
			if err := testGet(t, "Close returns", done); err != nil {
				t.Errorf("Close = %v, want nil (ADR 0068 §13)", err)
			}
			first := b.objects.count()
			report, err := b.put(context.Background(), blocks)
			testWantFailed(t, "Put after Close", report, err, block.ErrClosed)
			if got := b.objects.since(first); len(got) != 0 {
				t.Errorf("Put after Close made the requests %v, want none (ADR 0063 §12)", got)
			}
		})
	}
}
