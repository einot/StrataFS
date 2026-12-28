package point

// Tests of a point that stops at each of its writes, part P6b of ADR 0068, on the real internal/volume and internal/block
// over a bucket in memory.
//
// Spec: ADR 0068 §4 (nothing names a block before it is stored), §5 (what can fail), §13 (What the contract of part P6b
// settles) and §14. ADR 0067 §8 says how a doubt about fsinfo ends.
//
// The uploads of a point run at once. So which block is the write number k differs from run to run, and no test here
// depends on it.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/volume"
)

// testNamed is the block layer as Points have it. For each Name it notes how many requests had begun before.
type testNamed struct {
	tree.Blocks
	objects *testObjects

	mu    sync.Mutex
	names []int
}

func (n *testNamed) Name(k seal.Kind, plaintext []byte) (block.Ref, error) {
	n.mu.Lock()
	n.names = append(n.names, n.objects.count())
	n.mu.Unlock()
	return n.Blocks.Name(k, plaintext)
}

// take gives the notes and forgets them.
func (n *testNamed) take() []int {
	n.mu.Lock()
	defer n.mu.Unlock()
	names := n.names
	n.names = nil
	return names
}

// testMount is one mount of the filesystem in a testBucket, with its Points. Its testFS has no blocks of its own, and reads
// what is stored through the block layer.
type testMount struct {
	t     *testing.T
	b     *testBucket
	fs    *testFS
	named *testNamed
	model *testModel
}

// testMountOf makes the Points of a mount. The chunks have at most testSlot bytes.
func testMountOf(t *testing.T, b *testBucket) *testMount {
	t.Helper()
	x := &testMount{t: t, b: b, named: &testNamed{Blocks: b.layer, objects: b.objects}}
	fs := &testFS{t: t, chunk: testSlot, clock: &testClock{now: testStart}, log: &testLog{}, blocks: testNewBlocks(nil), store: &testStore{t: t},
		hasher: b.volume.Sealer(), maxDirty: 256 * testMiB}
	x.fs = fs
	x.follow()
	layout, err := tree.DataLayout(testSlot)
	fs.must(err)
	fs.trees, err = tree.New(b.layer, layout)
	fs.must(err)
	fs.dirs, err = dir.New(b.layer, fs.hasher)
	fs.must(err)
	fs.codec, err = inode.NewCodec(layout)
	fs.must(err)
	fs.file, err = inode.NewFile(b.layer, fs.codec)
	fs.must(err)

	c := fs.config()
	c.Store, c.Blocks = b.store, x.named
	fs.p, err = newPoints(c, nil)
	if err != nil || fs.p == nil {
		t.Fatalf("newPoints on a bucket = %p, %v, want Points and nil (ADR 0068 §13)", fs.p, err)
	}
	// testBucketOn counts the goroutines, when its layer has closed.
	t.Cleanup(func() { fs.finish(math.MaxInt) })
	return x
}

// follow notes what the volume has stored, for the test that reads it.
func (x *testMount) follow() {
	x.fs.store.root, x.fs.store.counter = x.b.store.Durable()
}

// begin starts advance for the sealed set of the model.
func (x *testMount) begin(r *pointRun) <-chan testTried {
	return x.fs.beginAdvance(context.Background(), r)
}

// ends is end and letGo, and then the model has no point.
func (x *testMount) ends(r *pointRun, o outcome) {
	x.t.Helper()
	x.fs.finishes(r, o)
	x.model.z = nil
	x.follow()
}

// point is a whole point that must be stored. A new mount on the bucket must read the state at its seal.
func (x *testMount) point(when string) {
	x.t.Helper()
	if !x.model.seal() {
		x.t.Fatal("Seal = nil after a change (ADR 0068 §13)")
	}
	r := &pointRun{set: x.model.z}
	if got := testTriedEnds(x.t, "advance", x.begin(r)); got.outcome != outcomeStored || got.err != nil {
		x.t.Fatalf("advance = %v, %v for a point %s, want stored and nil (ADR 0068 §13)", got.outcome, got.err, when)
	}
	x.ends(r, outcomeStored)
	x.wantStored(when, x.model.then)
}

// wantStored checks that a new mount on a copy of the bucket reads each object as in want, and no other.
func (x *testMount) wantStored(when string, want map[inode.Number]*testObject) {
	x.t.Helper()
	x.t.Logf("a new mount reads the bucket %s", when)
	other := testMountOf(x.t, testBucketOn(x.t, x.b.objects.copied()))
	for _, n := range slices.Sorted(maps.Keys(x.model.all)) {
		other.fs.wantObject(other.fs.p, n, want[n])
	}
	if got := other.fs.store.root.Inodes; int(got) != len(want) {
		x.t.Fatalf("a new mount counts %d inodes %s, want %d (ADR 0068 §13)", got, when, len(want))
	}
}

// testCrashPoint is a mount with one stored point, and a second set that is sealed.
type testCrashPoint struct {
	*testMount
	r      *pointRun
	old    map[inode.Number]*testObject // the state of the first point
	counts [2]int
	built  built     // what build gives for the second point
	first  block.Ref // a new block of it
	blocks int       // how many new blocks it has
	writes int       // the writes of the second point: its new blocks and fsinfo
	begun  int       // the requests before the second point
	file   inode.Number
}

// testNewCrashPoint makes the same changes each time. The set has data, nodes, names, records and new objects.
func testNewCrashPoint(t *testing.T) *testCrashPoint {
	t.Helper()
	x := testMountOf(t, testNewBucket(t, testSlot))
	x.model = testModelOf(x.fs)
	m := x.model
	file, d := m.create(inode.Root, false), m.create(inode.Root, true)
	m.write(file, 0, testNoise()[:3*testSlot])
	m.link(d, testLong("stored", 5)...)
	gone := m.create(d, false)
	m.write(gone, 0, testNoise()[100:][:testSlot])
	x.point("after the first point")

	c := &testCrashPoint{testMount: x, old: m.then, file: file}
	m.write(file, testSlot, testNoise()[200:][:2*testSlot])
	m.write(m.create(d, false), 0, testNoise()[300:][:3*testSlot])
	m.link(m.create(inode.Root, true), "alpha", "bravo")
	m.link(d, testLong("later", 3)...)
	m.chmod(d)
	m.remove(gone)
	if !m.seal() {
		t.Fatal("Seal = nil after a change (ADR 0068 §13)")
	}
	// A run of build changes nothing, and says how many blocks the point has.
	b := x.fs.builds(context.Background(), m.z, nil)
	x.fs.must(b.err)
	if c.blocks = len(b.built.blocks); c.blocks < 4 {
		t.Fatalf("the point has %d new blocks, and the test needs 4 at least", c.blocks)
	}
	c.built, c.first, c.writes = b.built, b.built.blocks[0].Ref, c.blocks+1
	c.r, c.counts = &pointRun{set: m.z}, x.fs.counts()
	x.named.take()
	c.begun = x.b.objects.count()
	return c
}

// swaps is how many writes of fsinfo began in the second point.
func (c *testCrashPoint) swaps() int {
	count := 0
	for _, r := range c.b.objects.since(c.begun) {
		if r.method == testMethodPutIfMatch {
			count++
		}
	}
	return count
}

// goesOn makes one more change, and stores all in another point.
func (c *testCrashPoint) goesOn() {
	c.t.Helper()
	c.model.write(c.file, 5*testSlot, testNoise()[400:][:testSlot])
	c.model.link(inode.Root, "after the crash")
	c.point("after one more change and another point")
}

// TestWritesOfAPoint covers ADR 0068 §4: a point writes each new block one time, and fsinfo last.
func TestWritesOfAPoint(t *testing.T) {
	c := testNewCrashPoint(t)
	if got := testTriedEnds(t, "advance", c.begin(c.r)); got.outcome != outcomeStored || got.err != nil {
		t.Fatalf("advance = %v, %v, want stored and nil (ADR 0068 §13)", got.outcome, got.err)
	}
	var writes []testRequest
	for _, r := range c.b.objects.since(c.begun) {
		if r.method == testMethodPut || r.method == testMethodPutIfMatch {
			writes = append(writes, r)
		}
	}
	if len(writes) != c.writes || writes[len(writes)-1] != (testRequest{testMethodPutIfMatch, seal.FsinfoObjectKey}) || c.swaps() != 1 {
		t.Fatalf("the point makes the writes %v, want one for each of its %d new blocks, and then one of fsinfo (ADR 0068 §4)", writes, c.blocks)
	}
	c.ends(c.r, outcomeStored)
	c.wantStored("after the second point", c.model.then)
	c.goesOn()
}

// TestCrashAtEachWrite covers ADR 0068 §4, §5 and §14: the store stops at each write of a point, and that write is done or
// not. A new mount reads the old state whole, and the new one only if fsinfo was written. When the store is back, the same
// process goes on, and every change is stored one time.
func TestCrashAtEachWrite(t *testing.T) {
	writes := 1 // the first case says how many there are
	for write := 1; write <= writes; write++ {
		for _, isDone := range []bool{false, true} {
			t.Run(fmt.Sprintf("write %d, done: %v", write, isDone), func(t *testing.T) {
				c := testNewCrashPoint(t)
				if write == 1 {
					writes = c.writes
				}
				if c.writes != writes {
					t.Fatalf("the point has %d writes, and it had %d in the first case. The test needs the same", c.writes, writes)
				}
				isSwap := write == writes
				c.b.objects.stopAt(write, isDone)
				got := testTriedEnds(t, "advance", c.begin(c.r))
				want, wantErr := outcomeNotStored, testErrAway
				if isSwap {
					want, wantErr = outcomeInDoubt, volume.ErrInDoubt
				}
				if got.outcome != want || !errors.Is(got.err, wantErr) {
					t.Fatalf("advance = %v, %v, want %v and an error that matches %q (ADR 0068 §13)", got.outcome, got.err, want, wantErr)
				}
				if n := c.swaps(); (n > 0) != isSwap {
					t.Fatalf("the point began %d writes of fsinfo, and the store stopped at write %d of %d (ADR 0068 §4)", n, write, writes)
				}
				c.fs.wantCounts("after the crash, since the set is still sealed", c.counts)
				state := c.old
				if isSwap && isDone {
					state = c.model.then
				}
				c.wantStored("after the crash", state)

				if isSwap {
					got = c.fs.settle(context.Background(), c.r)
					if got.outcome != outcomeInDoubt || !errors.Is(got.err, volume.ErrInDoubt) {
						t.Fatalf("settle while the store is away = %v, %v, want in doubt and volume.ErrInDoubt (ADR 0068 §13)", got.outcome, got.err)
					}
					testSame(t, "what r keeps while the store is away", c.r.built, c.built)
					c.fs.wantCounts("while the store is away, since the set is still sealed", c.counts)
				}
				c.b.objects.back()
				if isSwap {
					got = c.fs.settle(context.Background(), c.r)
					if want = outcomeNotStored; isDone {
						want = outcomeStored
					}
					if got.outcome != want || (got.err == nil) != isDone {
						t.Fatalf("settle = %v, %v, want %v, and an error only if the point is not stored (ADR 0068 §13)", got.outcome, got.err, want)
					}
					c.fs.wantCounts("after the doubt, since the set is still sealed", c.counts)
				}
				c.ends(c.r, want)
				c.goesOn()
			})
		}
		if t.Failed() {
			return
		}
	}
}

// TestOneUploadFails covers ADR 0068 §4 and §5: one upload fails, and the store goes on working. The point is not stored, and
// it does not write fsinfo at all. The next one stores everything.
func TestOneUploadFails(t *testing.T) {
	c := testNewCrashPoint(t)
	c.b.objects.on(testMethodPut, c.first.Key(), testRule{err: testErrStore})
	if got := testTriedEnds(t, "advance", c.begin(c.r)); got.outcome != outcomeNotStored || !errors.Is(got.err, testErrStore) {
		t.Fatalf("advance = %v, %v, want not stored and the error of the store (ADR 0068 §13)", got.outcome, got.err)
	}
	if n := c.swaps(); n != 0 {
		t.Fatalf("the point began %d writes of fsinfo after an upload had failed, want none (ADR 0068 §4)", n)
	}
	c.wantStored("after the failed upload", c.old)
	c.b.objects.clear()
	c.ends(c.r, outcomeNotStored)
	c.goesOn()
}

// TestOrderInTheBucket covers ADR 0068 §4: a point has all its names before its first upload begins, and writes fsinfo after
// its last upload has ended.
func TestOrderInTheBucket(t *testing.T) {
	c := testNewCrashPoint(t)
	gate := testNewGate(t, true)
	c.b.objects.on(testMethodPut, c.first.Key(), testRule{gate: gate})
	stillRun := -1 // the uploads that ran when fsinfo was written
	c.b.objects.on(testMethodPutIfMatch, seal.FsinfoObjectKey, testRule{then: func() { stillRun, _ = c.b.objects.atOnce() }})
	done := c.begin(c.r)
	testUntil(t, "only the upload that is held still runs", func() bool {
		running, _ := c.b.objects.atOnce()
		return gate.entered.Load() == 1 && running == 1 && len(c.b.puts(c.begun)) == c.blocks || len(done) > 0
	})
	time.Sleep(testPause)
	if n := c.swaps(); n != 0 || len(done) > 0 {
		t.Fatalf("the point began %d writes of fsinfo, and has ended: %v, while an upload of it runs. Want none, and that it waits (ADR 0068 §4)", n,
			len(done) > 0)
	}
	gate.open()
	if got := testTriedEnds(t, "advance", done); got.outcome != outcomeStored || got.err != nil {
		t.Fatalf("advance = %v, %v, want stored and nil (ADR 0068 §13)", got.outcome, got.err)
	}
	if stillRun != 0 {
		t.Errorf("%d uploads ran when fsinfo was written, want 0, and -1 is no write (ADR 0068 §4)", stillRun)
	}

	names := c.named.take()
	begun := slices.IndexFunc(c.b.objects.since(c.begun), func(r testRequest) bool { return r.method == testMethodPut })
	if len(names) == 0 || begun < 0 {
		t.Fatalf("the point made %d names, and its first upload is request %d. The test needs both", len(names), begun)
	}
	if last := slices.Max(names); last > c.begun+begun {
		t.Errorf("the point named a block after %d requests, and its first upload was request %d. Want all names before it (ADR 0068 §4)", last,
			c.begun+begun)
	}
	c.ends(c.r, outcomeStored)
	c.wantStored("after the point", c.model.then)
}
