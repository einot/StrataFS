package point

// Tests of a whole mount, part P6c of ADR 0068, stage 5: New over NewBucket, with the real internal/volume and internal/block, and
// a bucket in memory.
//
// Spec: ADR 0068 §14, tests 3, 5, 6, 7, 9, 12 and 13, and the sections that each test names. The clock of the volume and that of
// the Points are two testClocks.
//
//   - testWhole is one such mount. Each test ends with Stop, and then no goroutine and no line may be left.
//   - testUserCall is a call that adds 1 to the UID of a file.
//
// Two tests need a failure at an exact moment, or 100 failures. They have the Store of driver_test.go, and say so.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/budget"
	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
	"strata/internal/volume"
)

// What internal/volume logs (ADR 0067 §9).
const (
	testTheirsLine  = "another writer has written this bucket; copy what this mount has not stored before you stop it, and stop the other writer before you mount again"
	testEarlierLine = "an earlier write of fsinfo by this mount was stored late; the next point follows it"
)

func testIsStatus(err error, want vfs.Status) bool {
	var status vfs.Status
	return errors.As(err, &status) && status == want
}

// asks is how many timers of this length were asked for.
func (c *testClock) asks(d time.Duration) int {
	count := 0
	for _, asked := range c.timersAsked() {
		if asked == d {
			count++
		}
	}
	return count
}

// testWholeCall is one whole call: Enter, Step, End, and Wait if c says so.
func testWholeCall(ctx context.Context, p *Points, c Call, step func(*change.Step) error) error {
	pass, err := p.Enter(ctx, c)
	if err != nil {
		return err
	}
	ticket, err := pass.Step(step)
	pass.End()
	if err != nil || !c.Waits {
		return err
	}
	return p.Wait(ctx, ticket)
}

// testWhole is a mount with its driver, on a real volume and a real block layer.
type testWhole struct {
	*testMount
	said      *testLog // of the volume
	isStopped bool
}

// testWholeOf mounts b. edit is nil for none.
func testWholeOf(t *testing.T, b *testBucket, edit func(c *Config)) *testWhole {
	t.Helper()
	x := &testWhole{testMount: testMountOf(t, b), said: &testLog{}}
	c := x.fs.config()
	c.Store, c.Blocks = b.store, x.named
	if edit != nil {
		edit(&c)
	}
	p, err := New(c)
	if err != nil || p == nil {
		t.Fatalf("New on a bucket = %p, %v, want Points and nil (ADR 0068 §13)", p, err)
	}
	x.fs.p = p
	t.Cleanup(x.finish)
	return x
}

// testWholeNew mounts a new filesystem with so many files of 3 chunks each, all stored.
func testWholeNew(t *testing.T, count int, edit func(c *Config)) (*testWhole, []inode.Number) {
	t.Helper()
	said := &testLog{}
	b := testBucketWith(t, testNewBucket(t, testSlot).objects, func(v *volume.Options) { v.Log = slog.New(testHandler{log: said}) })
	x := testWholeOf(t, b, edit)
	x.said, x.model = said, testModelOf(x.fs)
	var files []inode.Number
	for i := range count {
		n := x.model.create(inode.Root, false)
		x.model.write(n, 0, testNoise()[64*i:][:3*testSlot])
		files = append(files, n)
	}
	x.stores("before the test")
	return x, files
}

// finish stops the mount if the test has not.
func (x *testWhole) finish() {
	if x.isStopped {
		return
	}
	if x.t.Failed() {
		go x.fs.p.Stop(testEndedContext())
		return
	}
	x.fs.wantNoLine("at the end of the test")
	x.stops()
}

func (x *testWhole) beginStop() <-chan error {
	x.isStopped = true
	done := make(chan error, 1)
	go func() { done <- x.fs.p.Stop(context.Background()) }()
	return done
}

// stops is a Stop that must give nil.
func (x *testWhole) stops() {
	x.t.Helper()
	if err := testGet(x.t, "Stop returns", x.beginStop()); err != nil {
		x.t.Fatalf("Stop = %v, want nil (ADR 0068 §13)", err)
	}
}

// starts begins a whole call.
func (x *testWhole) starts(c Call, step func(*change.Step) error) <-chan error {
	p, done := x.fs.p, make(chan error, 1)
	go func() { done <- testWholeCall(context.Background(), p, c, step) }()
	return done
}

// wantNil waits for a call that must succeed.
func (x *testWhole) wantNil(what string, done <-chan error) {
	x.t.Helper()
	if err := testGet(x.t, what+" returns", done); err != nil {
		x.t.Fatalf("%s = %v, want nil (ADR 0068 §13)", what, err)
	}
}

// isIdle says whether every change is stored and the store answers.
func (x *testWhole) isIdle() bool {
	return x.fs.counts() == [2]int{} && x.fs.phaseNow() == phaseIdle && x.fs.p.health.State() == healthAnswering
}

// stores makes all changes durable by a Flush.
func (x *testWhole) stores(when string) {
	x.t.Helper()
	x.wantNil("a Flush "+when, x.fs.beginFlush(context.Background()))
	testUntil(x.t, "every change is stored "+when+" (ADR 0068 §13)", x.isIdle)
}

// at moves the clock of the Points to so many seconds.
func (x *testWhole) at(seconds int) { x.fs.clock.set(time.Duration(seconds) * time.Second) }

// goesOn waits for isOver. While the driver waits for its clock, that moves on by 5 s each time.
func (x *testWhole) goesOn(what string, isOver func() bool) {
	x.t.Helper()
	waits := func() bool {
		phase := x.fs.phaseNow()
		return phase == phaseIdle || phase == phaseDoubt
	}
	deadline := time.Now().Add(testLimit)
	for !isOver() {
		if time.Now().After(deadline) {
			x.t.Fatalf("this did not happen in %v, although the clock moved on: %s", testLimit, what)
		}
		if !waits() {
			runtime.Gosched()
			continue
		}
		time.Sleep(testPause)
		if waits() && !isOver() {
			x.fs.clock.set(x.fs.clock.Now().Sub(testStart) + 5*time.Second)
		}
	}
}

// wantLines takes the log, which must have these messages in this order.
func (x *testWhole) wantLines(when string, want ...string) {
	x.t.Helper()
	var got []string
	for _, line := range x.fs.log.take() {
		got = append(got, line.message)
	}
	if !slices.Equal(got, want) {
		x.t.Errorf("the log has %q %s, want %q (ADR 0068 §13)", got, when, want)
	}
}

// swaps is how many writes of fsinfo began since request number first.
func (x *testWhole) swaps(first int) int {
	count := 0
	for _, r := range x.b.objects.since(first) {
		if r.method == testMethodPutIfMatch {
			count++
		}
	}
	return count
}

// fsinfo is the bytes of fsinfo now.
func (x *testWhole) fsinfo() []byte {
	x.t.Helper()
	p, ok := x.b.objects.body(seal.FsinfoObjectKey)
	if !ok {
		x.t.Fatal("the bucket has no fsinfo, and the test needs one")
	}
	return bytes.Clone(p)
}

// puts writes fsinfo past the mount, as a late write or a store that shows an old version does.
func (x *testWhole) puts(fsinfo []byte) {
	x.b.objects.mu.Lock()
	defer x.b.objects.mu.Unlock()
	x.b.objects.write(seal.FsinfoObjectKey, fsinfo)
}

// The ways in which a block of the bucket can be broken.
const (
	testIsDamaged = "damaged"
	testIsMissing = "missing"
	testIsRefused = "refused by the store each time"
)

// breaks breaks the block of a stored chunk. It gives what a call that needs it must get.
func (x *testWhole) breaks(n inode.Number, slot uint64, how string) (vfs.Status, error) {
	x.t.Helper()
	r, err := x.b.layer.Name(seal.KindData, x.model.now[n].slots[slot])
	x.fs.must(err)
	key, o := r.Key(), x.b.objects
	if _, ok := o.body(key); !ok {
		x.t.Fatalf("the bucket has no block for chunk %d of %d, and the test needs it", slot, n)
	}
	if how == testIsRefused {
		o.on("", key, testRule{err: testErrStore})
		return vfs.ErrJukebox, testErrStore
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if how == testIsMissing {
		delete(o.objects, key)
		return vfs.ErrIO, block.ErrMissing
	}
	p := bytes.Clone(o.objects[key].body)
	p[100] ^= 1
	o.write(key, p)
	return vfs.ErrIO, block.ErrDamaged
}

// testUserCall is a call that adds 1 to the UID of n. record is what it made, once done has something.
type testUserCall struct {
	n      inode.Number
	record inode.Record
	done   <-chan error
}

// adds begins a testUserCall.
func (x *testWhole) adds(c Call, n inode.Number) *testUserCall {
	u := &testUserCall{n: n}
	u.done = x.starts(c, func(s *change.Step) error {
		o, ok, err := s.Object(n)
		if err != nil {
			return err
		}
		if !ok {
			return testErrGone
		}
		u.record = o.Record
		u.record.UID++
		u.record.Change = s.Counter()
		return s.SetRecord(n, u.record)
	})
	return u
}

// notes tells the model of calls that have returned and have made their change.
func (x *testWhole) notes(calls ...*testUserCall) {
	for _, u := range calls {
		x.model.now[u.n].record = u.record
	}
}

// reads gives the first bytes of a file, as a READ with this view does. It can run on any goroutine.
func (fs *testFS) reads(v change.FileView, n inode.Number, end uint64) ([]byte, error) {
	ctx, p := context.Background(), make([]byte, end)
	if !v.IsNew {
		raw, err := fs.file.Read(ctx, v.Root, n)
		if err != nil {
			return nil, err
		}
		_, r, err := fs.codec.Judge(n, &raw)
		if err != nil {
			return nil, err
		}
		below := min(v.Keep, r.Tree.Size, end)
		var parts []tree.Part
		for off := uint64(0); off < below; off += testSlot {
			parts = append(parts, tree.Part{Off: off, P: p[off:min(off+testSlot, below)]})
		}
		if len(parts) > 0 {
			if err := fs.trees.ReadAt(ctx, r.Tree, parts); err != nil {
				return nil, err
			}
		}
	}
	for _, part := range v.Parts {
		if part.Off < end {
			copy(p[part.Off:], part.P)
		}
	}
	return p, nil
}

// bytes is the whole contents of a file.
func (o *testObject) bytes() []byte {
	p := make([]byte, o.size)
	for i, slot := range o.slots {
		copy(p[i*testSlot:], slot)
	}
	return p
}

// wantReads checks what a read of the mount gives now.
func (fs *testFS) wantReads(when string, n inode.Number, want *testObject) {
	fs.t.Helper()
	got, err := fs.reads(fs.p.Sets().ViewFile(n, 0, want.size), n, want.size)
	if err != nil {
		fs.t.Fatalf("a read of %d %s = %v, want nil (ADR 0068 §9)", n, when, err)
	}
	if !bytes.Equal(got, want.bytes()) {
		fs.t.Errorf("a read of %d %s gives other bytes than the calls have written (ADR 0068 §1)", n, when)
	}
}

// TestStableWritersShareASwap covers ADR 0068 §7 and §14, test 5 (#44): 32 stable writers to 32 files begin while a swap is held.
// They need one more write of fsinfo. A WRITE to a file with a damaged block beside them fails, and changes nothing.
func TestStableWritersShareASwap(t *testing.T) {
	const writers = 32
	x, files := testWholeNew(t, writers+2, nil)
	bad, first := files[writers], files[writers+1]
	status, cause := x.breaks(bad, 1, testIsDamaged)
	gate := testNewGate(t, false)
	x.b.objects.on(testMethodPutIfMatch, seal.FsinfoObjectKey, testRule{gate: gate})
	begun := x.b.objects.count()

	const off = testSlot + 10
	p, stable := testNoise()[testMiB:][:100], Call{Waits: true, Repeatable: true}
	writes := func(n inode.Number) <-chan error {
		return x.starts(stable, func(s *change.Step) error { return s.Write(n, off, p) })
	}
	calls := []<-chan error{writes(first)}
	testUntil(t, "the first write of fsinfo waits in the store", func() bool { return gate.entered.Load() == 1 })
	for _, n := range files[:writers] {
		calls = append(calls, writes(n))
	}
	testUntil(t, "all 33 writers wait for a point (ADR 0068 §13)", func() bool { return x.fs.p.callsWait() == 1+writers })
	before := x.fs.counts()
	testWantError(t, "a WRITE to a damaged chunk", testGet(t, "a WRITE to a damaged chunk returns", writes(bad)), status, cause)
	x.fs.wantCounts("after a WRITE to a damaged chunk", before)
	if n := x.swaps(begun); n != 1 {
		t.Fatalf("%d writes of fsinfo began while the first one is held, want 1 (ADR 0068 §4)", n)
	}

	gate.open()
	for i, done := range calls {
		x.wantNil(fmt.Sprintf("stable writer %d", i), done)
	}
	testUntil(t, "every change is stored (ADR 0068 §13)", x.isIdle)
	if n := x.swaps(begun); n != 2 {
		t.Errorf("the 33 writers needed %d writes of fsinfo, want 2: the one that was held, and one for the 32 (ADR 0068 §14, test 5)", n)
	}
	for _, n := range append(files[:writers:writers], first) {
		x.model.now[n].write(off, p)
	}
	x.model.write(bad, testSlot, testNoise()[testMiB:][:testSlot])
	x.stops()
	x.wantStored("after 33 stable writes", x.model.now)
}

// TestBrokenChunkStopsNothingElse covers ADR 0068 §3 and §14, tests 3 and 6 (#199): a cut into a chunk that cannot be read fails
// with its status and changes nothing. Other calls become durable. A cut to 0 and a write of the whole chunk succeed.
func TestBrokenChunkStopsNothingElse(t *testing.T) {
	for _, how := range []string{testIsDamaged, testIsMissing, testIsRefused} {
		t.Run(how, func(t *testing.T) {
			x, files := testWholeNew(t, 3, nil)
			empty, whole, other := files[0], files[1], files[2]
			for _, n := range []inode.Number{empty, whole} {
				status, cause := x.breaks(n, 1, how)
				cut := x.starts(Call{Waits: true}, func(s *change.Step) error { return s.Resize(n, testSlot+100) })
				testWantError(t, "a cut into a chunk that is "+how, testGet(t, "the cut returns", cut), status, cause)
				x.fs.wantCounts("after a cut that failed", [2]int{})
				u := x.adds(Call{Waits: true}, other)
				x.wantNil("a call beside a chunk that is "+how, u.done)
				x.notes(u)
				testUntil(t, "the change beside it is stored (ADR 0068 §3)", x.isIdle)
			}
			x.model.resize(empty, 0)
			x.model.write(whole, testSlot, testNoise()[testMiB:][:testSlot])
			x.stores("after a cut to 0 and a write of the whole chunk")
			x.fs.wantMachines("beside a chunk that is "+how, mountWritable, phaseIdle, healthAnswering)
			x.wantStored("after a cut to 0 and a write of the whole chunk", x.model.now)
		})
	}
}

// TestDivergedMountIsQuiet covers ADR 0068 §9, §13 and §14, test 7 (#102): a point finds another writer. There is one line of
// internal/volume and one of the Points. After that the mount makes no request, asks for no timer and logs nothing.
func TestDivergedMountIsQuiet(t *testing.T) {
	x, files := testWholeNew(t, 1, nil)
	x.said.take()
	if _, err := testBucketOn(t, x.b.objects).swap(); err != nil {
		t.Fatalf("the Swap of the other mount = %v, want nil (ADR 0068 §13)", err)
	}
	err := testGet(t, "the call that finds another writer returns", x.starts(Call{Waits: true}, testAddUser(files[0])))
	testWantRefused(t, "the call that finds another writer", err, vfs.ErrIO, testEndedText)
	testUntil(t, "the end of the mount is logged (ADR 0068 §13)", func() bool { return x.fs.log.count() > 0 })
	x.fs.wantMountLine("after another writer", "Diverged", volume.ErrDiverged)
	if lines := x.said.take(); len(lines) != 1 || lines[0].level != slog.LevelError || lines[0].message != testTheirsLine {
		t.Errorf("the volume has logged %+v, want one Error %q (ADR 0067 §9)", lines, testTheirsLine)
	}
	if x.fs.p.Mutable() || x.fs.counts() == [2]int{} {
		t.Errorf("Mutable = %v and the sets have %v changes after another writer, want false and the change that was not stored (ADR 0068 §9)",
			x.fs.p.Mutable(), x.fs.counts())
	}

	requests, timers := x.b.objects.count(), x.fs.clock.timersAsked()
	for _, seconds := range []int{65, 130} {
		x.at(seconds)
		x.b.clock.set(time.Duration(seconds) * time.Second)
		time.Sleep(testPause)
		when := fmt.Sprintf("at %d s, after another writer", seconds)
		if got := x.b.objects.since(requests); len(got) > 0 {
			t.Errorf("the mount makes the requests %v %s, want none (ADR 0068 §9)", got, when)
		}
		if asked := x.fs.clock.timersAsked(); !slices.Equal(asked, timers) {
			t.Errorf("the timers asked for are %v %s, want no more than %v (ADR 0068 §13)", asked, when, timers)
		}
		x.fs.wantNoLine(when)
		if lines := x.said.take(); len(lines) > 0 {
			t.Errorf("the volume has logged %+v %s, want nothing (ADR 0068 §9)", lines, when)
		}
	}
	if err := testGet(t, "Stop returns", x.beginStop()); !errors.Is(err, volume.ErrDiverged) {
		t.Errorf("Stop = %v, want an error that matches volume.ErrDiverged (ADR 0068 §13)", err)
	}
}

// testDeadStore is a store that fails at the swap in one way.
type testDeadStore struct {
	name  string
	dies  func(x *testWhole, gate *testGate, old []byte) // gate holds the write of fsinfo first
	back  func(x *testWhole, gate *testGate, now []byte)
	hangs bool
	lines []string // of the whole outage
}

var testDeadStores = []testDeadStore{
	{"the reply is lost", func(x *testWhole, gate *testGate, _ []byte) {
		x.b.objects.on("", seal.FsinfoObjectKey, testRule{err: testErrStore})
		x.b.objects.on(testMethodPutIfMatch, seal.FsinfoObjectKey, testRule{gate: gate, lost: testErrStore})
	}, func(x *testWhole, _ *testGate, _ []byte) {
		x.b.objects.clear()
	}, false, []string{testInDoubtLine, testAgainLine}},
	{"the swap hangs", func(x *testWhole, gate *testGate, _ []byte) {
		x.b.objects.on(testMethodPutIfMatch, seal.FsinfoObjectKey, testRule{gate: gate})
	}, func(_ *testWhole, gate *testGate, _ []byte) {
		gate.open()
	}, true, []string{testLateLine}},
	{"fsinfo reads as older", func(x *testWhole, gate *testGate, old []byte) {
		x.b.objects.on(testMethodPutIfMatch, seal.FsinfoObjectKey, testRule{gate: gate, err: testErrStore})
		x.puts(old)
	}, func(x *testWhole, _ *testGate, now []byte) {
		x.b.objects.clear()
		x.puts(now)
	}, false, []string{testInDoubtLine, testNotStoredLine, testAgainLine}},
}

// TestStoreDiesAtTheSwap covers ADR 0068 §9 and §14, test 9: each call of the table ends at its time with its status. When the
// store is back, every change is stored once.
func TestStoreDiesAtTheSwap(t *testing.T) {
	for _, tc := range testDeadStores {
		t.Run(tc.name, func(t *testing.T) {
			x, files := testWholeNew(t, 3, nil)
			fs, old := x.fs, x.fsinfo()
			before := x.adds(Call{Waits: true}, files[2])
			x.wantNil("a call before the outage", before.done)
			x.notes(before)
			testUntil(t, "the change before the outage is stored", x.isIdle)
			now, gate := x.fsinfo(), testNewGate(t, false)
			tc.dies(x, gate, old)

			// The first call is in the point that is held. The two others come after its seal.
			once := x.adds(Call{Waits: true}, files[0])
			testUntil(t, "the write of fsinfo waits in the store", func() bool { return gate.entered.Load() == 1 })
			again := x.adds(Call{Waits: true, Repeatable: true}, files[1])
			testWaits(fs, "a call that is repeatable", 2, again.done)
			flush := fs.beginFlush(context.Background())
			testWaits(fs, "a Flush", 3, flush)
			if !tc.hangs {
				gate.open()
				testUntil(t, "the doubt is logged (ADR 0068 §13)", func() bool { return fs.log.count() > 0 })
			}

			x.at(30)
			testUntil(t, "the store is Failing at 30 s (ADR 0068 §9)", func() bool { return fs.p.health.State() == healthFailing })
			counts := fs.counts()
			held := x.starts(Call{Waits: true}, testAddUser(files[2]))
			testWaits(fs, "a new call", 4, held)
			x.at(60)
			testWantError(t, "a new call", testGet(t, "a new call returns after 30 s", held), vfs.ErrJukebox, context.DeadlineExceeded)
			fs.wantCounts("after a new call that was held", counts)

			fs.clock.set(2*time.Minute - 1)
			time.Sleep(testPause)
			testStillWaits(fs, "a call just under 2 minutes", 3, once.done)
			testStillWaits(fs, "a repeatable call just under 2 minutes", 3, again.done)
			testStillWaits(fs, "a Flush just under 2 minutes", 3, flush)
			x.at(120)
			testWantError(t, "a call that has made its change", testGet(t, "the call returns", once.done), vfs.ErrIO, context.DeadlineExceeded)
			testWantError(t, "a repeatable call", testGet(t, "the repeatable call returns", again.done), vfs.ErrJukebox, context.DeadlineExceeded)
			testWantError(t, "a Flush", testGet(t, "Flush returns", flush), vfs.ErrJukebox, context.DeadlineExceeded)

			tc.back(x, gate, now)
			x.goesOn("every change is stored when the store is back (ADR 0068 §9)", x.isIdle)
			x.wantLines("after the outage", tc.lines...)
			x.notes(once, again)
			x.stops()
			x.wantStored("after the outage", x.model.now)
		})
	}
}

// TestStopInTheDoubtOfAStore covers ADR 0068 §6 and §14, test 9: Stop begins in a doubt, and the store comes back. Every change is
// stored, also that of the live set, and both calls get nil.
func TestStopInTheDoubtOfAStore(t *testing.T) {
	for _, isDone := range []bool{true, false} {
		t.Run(fmt.Sprintf("the write was done: %v", isDone), func(t *testing.T) {
			x, files := testWholeNew(t, 2, nil)
			gate := testNewGate(t, false)
			write := testRule{gate: gate, err: testErrStore}
			if isDone {
				write = testRule{gate: gate, lost: testErrStore}
			}
			x.b.objects.on("", seal.FsinfoObjectKey, testRule{err: testErrStore})
			x.b.objects.on(testMethodPutIfMatch, seal.FsinfoObjectKey, write)
			first := x.adds(Call{Waits: true}, files[0])
			testUntil(t, "the write of fsinfo waits in the store", func() bool { return gate.entered.Load() == 1 })
			second := x.adds(Call{Waits: true}, files[1])
			testWaits(x.fs, "a call of the next point", 2, second.done)
			gate.open()
			testUntil(t, "the doubt is logged (ADR 0068 §13)", func() bool { return x.fs.log.count() > 0 })

			requests := x.b.objects.count()
			stopped := x.beginStop()
			testUntil(t, "Stop reads fsinfo at once (ADR 0068 §13)", func() bool { return x.b.objects.count() > requests })
			x.b.objects.clear()
			x.goesOn("Stop returns when the store is back (ADR 0068 §6)", func() bool { return len(stopped) > 0 })
			x.wantNil("Stop", stopped)
			x.wantNil("the call of the point in doubt", first.done)
			x.wantNil("the call of the next point", second.done)
			x.fs.log.take()
			x.notes(first, second)
			x.wantStored("after Stop", x.model.now)
		})
	}
}

// TestHangingRefreshAndACall covers ADR 0068 §9 and §14, test 9: the store hangs in the read of an idle Refresh, and a call comes.
// The read is cut off and logs nothing. 30 s later the store is Failing, and a new call changes nothing.
func TestHangingRefreshAndACall(t *testing.T) {
	x, files := testWholeNew(t, 2, nil)
	x.said.take()
	x.b.clock.set(testRefreshAfter + time.Second)
	reads, writes := testNewGate(t, false), testNewGate(t, false)
	x.b.objects.on("", seal.FsinfoObjectKey, testRule{gate: reads})
	x.b.objects.on(testMethodPut, "", testRule{gate: writes})
	x.at(60)
	testUntil(t, "the idle Refresh reads fsinfo at 60 s (ADR 0067 §9)", func() bool { return reads.entered.Load() == 1 })

	first := x.adds(Call{Waits: true}, files[0])
	testUntil(t, "the point cuts the read off and stores its blocks (ADR 0068 §9)", func() bool {
		return reads.cut.Load() == 1 && writes.entered.Load() > 0
	})
	if lines := x.said.take(); len(lines) > 0 {
		t.Errorf("the volume has logged %+v after a read that was cut off, want nothing (ADR 0068 §9)", lines)
	}
	x.at(90)
	testUntil(t, "the store is Failing 30 s later (ADR 0068 §9)", func() bool { return x.fs.p.health.State() == healthFailing })
	counts := x.fs.counts()
	held := x.starts(Call{Waits: true}, testAddUser(files[1]))
	testWaits(x.fs, "a new call", 2, held)
	x.at(120)
	testWantError(t, "a new call", testGet(t, "a new call returns after 30 s", held), vfs.ErrJukebox, context.DeadlineExceeded)
	x.fs.wantCounts("after a new call that was held", counts)

	reads.open()
	writes.open()
	x.wantNil("the call of the late point", first.done)
	testUntil(t, "every change is stored (ADR 0068 §13)", x.isIdle)
	x.wantLines("after a late point", testLateLine)
	x.notes(first)
	x.stops()
	x.wantStored("after a late point", x.model.now)
}

// TestIdleRefreshReadsAnOlderFsinfo covers ADR 0068 §9 and §14, test 9: the Refresh of an idle mount reads an older fsinfo, and
// later the right one. The health returns without a point.
func TestIdleRefreshReadsAnOlderFsinfo(t *testing.T) {
	x, files := testWholeNew(t, 1, nil)
	old := x.fsinfo()
	u := x.adds(Call{Waits: true}, files[0])
	x.wantNil("a call before the Refresh", u.done)
	x.notes(u)
	testUntil(t, "its change is stored", x.isIdle)
	now, first := x.fsinfo(), x.b.objects.count()
	x.puts(old)
	x.b.clock.set(testRefreshAfter + time.Second)
	x.at(60)
	testUntil(t, "the store is Failing after an older fsinfo (ADR 0068 §9)", func() bool { return x.fs.p.health.State() == healthFailing })
	x.fs.wantMachines("after an older fsinfo", mountWritable, phaseDoubt, healthFailing)
	x.puts(now)
	x.goesOn("the store answers again (ADR 0068 §9)", x.isIdle)
	for _, r := range x.b.objects.since(first) {
		if r.key != seal.FsinfoObjectKey || !strings.HasPrefix(r.method, testMethodGet) {
			t.Errorf("the idle mount makes the request %v, want only reads of fsinfo (ADR 0068 §9)", r)
		}
	}
	x.fs.wantNoLine("after a doubt without a point")
	x.stops()
	x.wantStored("after a doubt without a point", x.model.now)
}

// TestChargeAfter100Failures covers ADR 0068 §8 and §14, test 9: beside bulk writes, 100 points fail one after the other. Both sets
// are never charged more than --max-dirty and one node of the inode file. The Store is that of driver_test.go, since only that one
// can have chunks of 1 MiB here: with small ones, 100 full points would take too long.
func TestChargeAfter100Failures(t *testing.T) {
	const (
		writers  = 4
		failures = 100
	)
	fs := testStocked(t, testMiB, testFiles(0, 2, writers)...)
	fs.maxDirty = budget.LeastMaxDirty(testMiB)
	limit := fs.maxDirty + 66_560
	d := testNewDriven(t, fs)
	var puts atomic.Int64
	d.set(func(p *testPlan) {
		p.put = func(context.Context) (Report, error) {
			d.script.take() // else the script keeps the blocks of each try
			puts.Add(1)
			return Report{}, testErrStore
		}
	})
	d.start(nil)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ended := make(chan error, writers)
	for w := range writers {
		n := testAt(0, 2+uint64(w))
		go func() {
			for i := 0; ; i++ {
				p := testNoise()[(w*1000+i)*8%testMiB:][:testMiB]
				err := testWholeCall(ctx, fs.p, Call{Bulk: true, Room: 1536 * testKiB}, func(s *change.Step) error {
					return s.Write(n, uint64(i%16)*testMiB, p)
				})
				if ctx.Err() != nil {
					ended <- nil
					return
				}
				if err != nil && !testIsStatus(err, vfs.ErrJukebox) {
					ended <- err
					return
				}
			}
		}()
	}

	most := int64(0)
	check := func() {
		t.Helper()
		live, sealed, _ := fs.p.budget.Amounts()
		most = max(most, live+sealed)
		if live+sealed > limit {
			t.Fatalf("after %d failed points the sets are charged %d and %d, together %d, want at most %d (ADR 0068 §8)", puts.Load(), live, sealed,
				live+sealed, limit)
		}
	}
	deadline := time.Now().Add(2 * testLimit)
	for tried := int64(0); tried < failures; tried = puts.Load() {
		if time.Now().After(deadline) {
			t.Fatalf("only %d points were tried in %v (ADR 0068 §13)", tried, 2*testLimit)
		}
		fs.clock.set(fs.clock.Now().Sub(testStart) + 5*time.Second)
		for next := time.Now().Add(testPause); puts.Load() == tried && time.Now().Before(next); {
			check()
			runtime.Gosched()
		}
		check()
	}
	if len(ended) > 0 {
		t.Fatalf("a bulk WRITE = %v while the store refuses, want nil or vfs.ErrJukebox (ADR 0068 §9)", <-ended)
	}
	t.Logf("both sets were charged at most %d of %d", most, limit)
	if most < fs.maxDirty*3/4 {
		t.Errorf("both sets were charged at most %d, far below %d, so the test shows little", most, fs.maxDirty)
	}
	d.set(func(p *testPlan) { p.put = nil })
	cancel()
	for range writers {
		if err := testGet(t, "a writer ends", ended); err != nil {
			t.Errorf("a bulk WRITE = %v, want nil or vfs.ErrJukebox (ADR 0068 §9)", err)
		}
	}
	d.stops()
	for _, line := range fs.log.take() {
		if line.message != testNotStoredLine && line.message != testAgainLine && line.message != testLateLine {
			t.Errorf("the log has %+v, want only lines of points (ADR 0068 §13)", line)
		}
	}
}

// TestReadOnlyMountFollows covers ADR 0068 §9 and §14, test 12, and ADR 0067 §9: a read-only mount on the same bucket shows each
// new state after its next Refresh, and refuses changes.
func TestReadOnlyMountFollows(t *testing.T) {
	x, files := testWholeNew(t, 2, nil)
	r := testWholeOf(t, testBucketWith(t, x.b.objects, func(v *volume.Options) { v.ReadOnly = true }), func(c *Config) { c.ReadOnly = true })
	err := testGet(t, "a change on a read-only mount returns", r.starts(Call{}, testAddUser(files[0])))
	testWantRefused(t, "a change on a read-only mount", err, vfs.ErrROFS, testReadOnlyText)
	for round := 1; round <= 2; round++ {
		u := x.adds(Call{Waits: true}, files[0])
		x.wantNil("a change on the writable mount", u.done)
		x.notes(u)
		x.model.write(x.model.create(inode.Root, false), 50, testNoise()[testMiB+round:][:testSlot])
		x.model.resize(files[1], uint64(2*testSlot-round))
		x.stores(fmt.Sprintf("in round %d", round))

		root, _ := x.b.store.Durable()
		testUntil(t, "the read-only mount asks for its next 60 s (ADR 0068 §13)", func() bool { return r.fs.clock.asks(time.Minute) == round })
		r.at(60 * round)
		testUntil(t, fmt.Sprintf("the read-only mount moves to the root of round %d (ADR 0068 §9)", round), func() bool {
			return r.fs.p.Sets().ViewObject(inode.Root).Root == root
		})
		for n, want := range x.model.now {
			r.fs.wantObject(r.fs.p, n, want)
		}
	}
	r.fs.wantNoLine("on a read-only mount")
	r.stops()
}

// TestLateWriteOfFsinfo covers ADR 0067 §8 (#141) and ADR 0068 §5 and §14, test 12: a write of fsinfo is taken for one that was not
// done, and then it lands. The mount shows each change once, and the next point that is stored has each change once.
func TestLateWriteOfFsinfo(t *testing.T) {
	x, files := testWholeNew(t, 1, nil)
	x.said.take()
	n, base := files[0], x.fsinfo()
	user := x.model.now[n].record.UID
	reads := testNewGate(t, false)
	x.b.objects.on("", seal.FsinfoObjectKey, testRule{gate: reads})
	x.b.objects.on(testMethodPutIfMatch, seal.FsinfoObjectKey, testRule{lost: testErrStore})
	first := x.adds(Call{Waits: true}, n)
	testUntil(t, "the read after the lost reply waits in the store", func() bool { return reads.entered.Load() == 1 })
	attempt := x.fsinfo()
	if bytes.Equal(attempt, base) {
		t.Fatal("the write of fsinfo was not done, and the test needs its bytes")
	}
	x.puts(base)
	x.b.objects.clear()
	reads.open()
	testUntil(t, "the first point is logged as not stored (ADR 0068 §13)", func() bool { return x.fs.log.count() == 1 })
	second := x.adds(Call{}, n)
	x.wantNil("a second change that nobody waits for", second.done)

	x.puts(attempt)
	x.goesOn("the second point is logged as not stored (ADR 0068 §13)", func() bool { return x.fs.log.count() >= 2 })
	x.notes(second)
	if v := x.fs.p.Sets().ViewObject(n); !v.HasRecord {
		// The third point is stored already, so the root has both changes. The UID of second is checked below.
		x.fs.wantObject(x.fs.p, n, x.model.now[n])
	} else if v.Record.UID != user+2 {
		t.Errorf("a read shows the UID %d after a late write, want %d, each change once (ADR 0068 §9)", v.Record.UID, user+2)
	}
	x.goesOn("every change is stored (ADR 0068 §5)", x.isIdle)
	x.wantNil("the call whose write came late", first.done)
	x.wantLines("after a late write", testNotStoredLine, testNotStoredLine, testAgainLine)
	if !slices.ContainsFunc(x.said.take(), func(line testLine) bool { return line.message == testEarlierLine }) {
		t.Errorf("the volume has not logged %q, so the test did not make a late write (ADR 0067 §9)", testEarlierLine)
	}
	if got := x.model.now[n].record.UID; got != user+2 {
		t.Errorf("the second change made the UID %d, want %d (ADR 0068 §5)", got, user+2)
	}
	x.stops()
	x.wantStored("after a late write", x.model.now)
}

// TestNoCutByteReturns covers ADR 0068 §14, test 12, and ADR 0064: after a point, a file is cut and grows again, and one byte is
// written. No byte that was cut comes back, in the sets or in the bucket.
func TestNoCutByteReturns(t *testing.T) {
	x, files := testWholeNew(t, 1, nil)
	n := files[0]
	x.model.resize(n, 100)
	x.fs.wantReads("after a cut", n, x.model.now[n])
	x.model.resize(n, 3*testSlot)
	x.fs.wantReads("after a cut and growth", n, x.model.now[n])
	x.model.write(n, 2*testSlot+5, []byte{1})
	x.fs.wantReads("after one byte", n, x.model.now[n])
	x.stores("after one byte")
	x.fs.wantReads("after the point", n, x.model.now[n])
	x.model.write(n, 200, []byte{1})
	x.fs.wantReads("after one more byte", n, x.model.now[n])
	x.stops()
	x.wantStored("after one more byte", x.model.now)
}

// TestWriteAcrossAFailedPoint covers ADR 0068 §14, test 12: a first write copies a sealed chunk and waits for a fetch. The point
// fails, a second write to that chunk or a cut is answered, and the chunk is sealed again. Then the first write goes on. The bytes of
// both are there. A read whose view is older than the giving back, or than the end of a point, gives the bytes of its time.
//
// The Store is that of driver_test.go, which can hold one fetch.
func TestWriteAcrossAFailedPoint(t *testing.T) {
	const (
		first = 100
		cut   = 2000
	)
	for _, isCut := range []bool{false, true} {
		t.Run(fmt.Sprintf("a cut in place of the second write: %v", isCut), func(t *testing.T) {
			fs, d := testDriver(t)
			n := testAt(0, 3)
			want := testModelOf(fs, n).now[n]
			writes := func(off uint64, p []byte) func(*change.Step) error {
				return func(s *change.Step) error { return s.Write(n, off, p) }
			}
			wantOld := func(when string, v change.FileView, old []byte) {
				t.Helper()
				if got, err := fs.reads(v, n, uint64(len(old))); err != nil || !bytes.Equal(got, old) {
					t.Errorf("a read with an older view gives %v and the bytes of its time: %v, %s. Want nil and true (ADR 0068 §14, test 12)", err,
						bytes.Equal(got, old), when)
				}
			}
			fails, holds := testNewGate(t, false), testNewGate(t, false)
			var tries atomic.Int64
			d.set(func(p *testPlan) {
				p.put = func(ctx context.Context) (Report, error) {
					switch tries.Add(1) {
					case 1:
						if err := fails.wait(ctx); err != nil {
							return Report{}, err
						}
						return Report{}, testErrStore
					case 2:
						return Report{}, holds.wait(ctx)
					}
					return Report{}, nil
				}
			})

			p := testNoise()[testMiB:]
			fs.do(Call{}, writes(10, p[:50]))
			want.write(10, p[:50])
			flush := fs.beginFlush(context.Background())
			testUntil(t, "the first Put runs", func() bool { return fails.entered.Load() == 1 })
			view, old := fs.p.Sets().ViewFile(n, 0, want.size), want.bytes()

			// It reaches from the sealed chunk 0 into chunk 1, which it must fetch.
			fetch := fs.hold(fs.data[n][1], false)
			pass := fs.enter(Call{})
			done := testBegin(pass, writes(testSlot-first/2, p[1000:][:first]))
			testGet(t, "the first write fetches chunk 1", fetch.begun)
			fails.open()
			d.wantWarn("after the first Put", testNotStoredLine, 1, 1, testErrStore)
			if isCut {
				fs.do(Call{}, func(s *change.Step) error { return s.Resize(n, cut) })
				want.resize(cut)
			} else {
				fs.do(Call{}, writes(200, p[2000:][:300]))
				want.write(200, p[2000:][:300])
			}
			wantOld("after the giving back", view, old)

			// Those of New, of four calls, of the seal and of the pause.
			d.untilTimers("before the second try", 2+4+2+1)
			d.at(1)
			testUntil(t, "the second Put runs", func() bool { return holds.entered.Load() == 1 })
			fetch.let()
			fs.ends("the first write", done)
			pass.End()
			want.write(testSlot-first/2, p[1000:][:first])
			fs.wantReads("after both calls", n, want)
			wantOld("during the second point", view, old)

			view, old = fs.p.Sets().ViewFile(n, 0, want.size), want.bytes()
			holds.open()
			d.wantAnswer("the Flush", flush)
			d.wantAgain("after the second point", 2, 1)
			fs.wantReads("after the second point", n, want)
			wantOld("after the end of the second point", view, old)
			d.stops()
			fs.wantObject(fs.fresh(), n, want)
		})
	}
}

// TestCreationsStopAtTheBound covers ADR 0068 §8 and §14, test 13: creations that nobody waits for, with a store that is away. They
// stop when both sets are full. Each further one gets vfs.ErrJukebox after 30 s and has changed nothing. When the store is back, every
// name that was answered is stored.
func TestCreationsStopAtTheBound(t *testing.T) {
	maxDirty := budget.LeastMaxDirty(testSlot)
	x, _ := testWholeNew(t, 0, func(c *Config) { c.MaxDirty = maxDirty })
	d := x.model.create(inode.Root, true)
	x.stores("before the outage")
	gate := testNewGate(t, false)
	x.b.objects.on(testMethodPut, "", testRule{gate: gate})

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	names := make(map[string]inode.Number) // of the goroutine, until it has sent its error
	ended := make(chan error, 1)
	go func() {
		for i := 0; ; i++ {
			name := fmt.Sprintf("file %d", i)
			var n inode.Number
			if err := testWholeCall(ctx, x.fs.p, Call{}, testCreate(d, name, testFileRecord(), &n, nil)); err != nil {
				ended <- err
				return
			}
			names[name] = n
		}
	}()

	// The first time that a call waits for room, the seal gives it that. So if one waits beside a Put, both sets are full.
	testUntil(t, "both sets are full, and a creation waits for room (ADR 0068 §8)", func() bool {
		return gate.entered.Load() > 0 && x.fs.p.budget.Waiting() == 1 || len(ended) > 0
	})
	x.at(30)
	testWantError(t, "the first creation that finds no room", testGet(t, "it returns after 30 s", ended), vfs.ErrJukebox, context.DeadlineExceeded)
	live, sealed, _ := x.fs.p.budget.Amounts()
	t.Logf("%d creations were answered, and the sets are charged %d and %d", len(names), live, sealed)
	if live+sealed > maxDirty || len(names) < 1000 {
		t.Errorf("%d creations were answered, and both sets are charged %d, want 1,000 at least and at most %d (ADR 0068 §8)", len(names), live+sealed,
			maxDirty)
	}
	counts := x.fs.counts()
	var n inode.Number
	further := x.starts(Call{}, testCreate(d, "one more", testFileRecord(), &n, nil))
	x.fs.waiting(1)
	x.at(60)
	testWantError(t, "a further creation", testGet(t, "it returns after 30 s", further), vfs.ErrJukebox, context.DeadlineExceeded)
	x.fs.wantCounts("after a further creation", counts)

	gate.open()
	x.goesOn("every change is stored when the store is back (ADR 0068 §9)", x.isIdle)
	x.wantLines("after the outage", testLateLine)
	x.stops()
	for name, made := range names {
		x.model.now[d].names[name] = made
	}
	other := testMountOf(t, testBucketOn(t, x.b.objects.copied()))
	other.fs.wantObject(other.fs.p, d, x.model.now[d])
	if got, want := int(other.fs.store.root.Inodes), len(x.model.now)+len(names); got != want {
		t.Errorf("a new mount counts %d inodes, want %d, one for each creation that was answered (ADR 0068 §14, test 13)", got, want)
	}
}

// testTogether is what one writer of TestEverythingTogether did.
type testTogether struct {
	n                inode.Number
	stepped, durable uint64 // the last numbers that Step and Wait gave nil for
	err              error  // that no call may get
}

// testThreeOf is 3 chunks that begin with number each.
func testThreeOf(number uint64) []byte {
	p := bytes.Clone(testNoise()[:3*testSlot])
	for off := 0; off < len(p); off += testSlot {
		binary.LittleEndian.PutUint64(p[off:], number)
	}
	return p
}

// writesTogether writes one number after the other into n, until the mount is closed. Every third write waits for its point. After
// isStopping it makes 20 writes more at most, since Stop goes on while a set has a change.
func (x *testWhole) writesTogether(n inode.Number, isStopping *atomic.Bool) (w testTogether) {
	w = testTogether{n: n, stepped: 1, durable: 1}
	ctx, left := context.Background(), 20
	isOver := func(err error) bool { return strings.Contains(err.Error(), testClosedText) }
	for number := uint64(2); left > 0; {
		if isStopping.Load() {
			left--
		}
		c := Call{Waits: number%3 == 0, Bulk: number%3 != 0, Room: 64 * testKiB}
		p := testThreeOf(number)
		pass, err := x.fs.p.Enter(ctx, c)
		var ticket Ticket
		if err == nil {
			ticket, err = pass.Step(func(s *change.Step) error { return s.Write(n, 0, p) })
			pass.End()
		}
		if err != nil {
			if !testIsStatus(err, vfs.ErrJukebox) {
				w.err = err
				return w
			}
			if isOver(err) {
				return w
			}
			continue
		}
		w.stepped = number
		if c.Waits {
			err := x.fs.p.Wait(ctx, ticket)
			if err == nil {
				w.durable = number
			} else if isLate := errors.Is(err, context.DeadlineExceeded) && isStopping.Load(); !testIsStatus(err, vfs.ErrIO) || !isOver(err) && !isLate {
				// The clock passes 60 s only after isStopping, so no earlier Wait can come to its 2 minutes.
				w.err = fmt.Errorf("its Wait: %w", err)
				return w
			}
		}
		number++
	}
	return w
}

// TestEverythingTogether covers ADR 0068 §14, test 13, under the race detector: writers, readers, a Flush after the other, points and
// a Stop at the same time. A read never sees half a write or an older one. After Stop, a new mount has all that a Wait gave nil for,
// and all that was changed if Stop gave nil.
func TestEverythingTogether(t *testing.T) {
	const writers, readers = 4, 2
	x, files := testWholeNew(t, writers, nil)
	for _, n := range files {
		x.model.write(n, 0, testThreeOf(1))
	}
	x.stores("before the writers")

	var isStopping atomic.Bool
	quit := make(chan struct{})
	t.Cleanup(func() {
		if t.Failed() {
			isStopping.Store(true)
		}
	})
	wrote := make(chan testTogether, writers)
	for _, n := range files {
		go func() { wrote <- x.writesTogether(n, &isStopping) }()
	}
	others := make(chan error, readers+1)
	for range readers {
		go func() {
			last := make([]uint64, writers)
			for i := 0; ; i++ {
				select {
				case <-quit:
					others <- nil
					return
				default:
				}
				k := i % writers
				p, err := x.fs.reads(x.fs.p.Sets().ViewFile(files[k], 0, 3*testSlot), files[k], 3*testSlot)
				if err != nil {
					// Stop closes the block layer as the last thing, after the mount.
					if errors.Is(err, block.ErrClosed) && x.fs.p.mode.State() == mountClosed {
						err = nil
					}
					others <- err
					return
				}
				a, b, c := binary.LittleEndian.Uint64(p), binary.LittleEndian.Uint64(p[testSlot:]), binary.LittleEndian.Uint64(p[2*testSlot:])
				if a != b || b != c || a < last[k] {
					others <- fmt.Errorf("a read gives the numbers %d, %d and %d after %d, want three equal ones that are not older", a, b, c, last[k])
					return
				}
				last[k] = a
			}
		}()
	}
	go func() {
		for {
			if err := x.fs.p.Flush(context.Background()); err != nil {
				isLate := errors.Is(err, context.DeadlineExceeded) && isStopping.Load()
				if testIsStatus(err, vfs.ErrJukebox) && (strings.Contains(err.Error(), testClosedText) || isLate) {
					err = nil
				}
				others <- err
				return
			}
			runtime.Gosched()
		}
	}()

	moves := func() {
		x.fs.clock.set(x.fs.clock.Now().Sub(testStart) + time.Second)
		time.Sleep(2 * time.Millisecond)
	}
	for range 60 {
		moves()
	}
	isStopping.Store(true)
	stopped := x.beginStop()
	for deadline := time.Now().Add(testLimit); len(stopped) == 0; moves() {
		if time.Now().After(deadline) {
			t.Fatalf("Stop has not returned in %v beside writers (ADR 0068 §13)", testLimit)
		}
	}
	err := <-stopped
	close(quit)
	if err != nil && !strings.Contains(err.Error(), testClosedText) {
		t.Errorf("Stop = %v, want nil, or an error for a change that came just before the close (ADR 0068 §13)", err)
	}
	for range readers + 1 {
		if err := testGet(t, "a reader or the Flush ends", others); err != nil {
			t.Errorf("a reader or the Flush = %v, want nil (ADR 0068 §14, test 13)", err)
		}
	}
	other := testMountOf(t, testBucketOn(t, x.b.objects.copied()))
	for range writers {
		w := testGet(t, "a writer ends after Stop", wrote)
		if w.err != nil {
			t.Errorf("a WRITE = %v, want nil or vfs.ErrJukebox, and at the end vfs.ErrIO of its Wait (ADR 0068 §9)", w.err)
		}
		least := w.durable
		if err == nil {
			least = w.stepped
		}
		o := other.fs.read(other.fs.p, w.n)
		for i := range uint64(3) {
			if got := binary.LittleEndian.Uint64(o.slots[i]); got < least || got > w.stepped {
				t.Errorf("a new mount reads the number %d in chunk %d of %d, want from %d to %d. Stop gave %v (ADR 0068 §6)", got, i, w.n, least, w.stepped, err)
			}
		}
		t.Logf("file %d has %d writes, of which number %d was the last that a Wait gave nil for", w.n, w.stepped, w.durable)
	}
	for _, line := range x.fs.log.take() {
		if line.message != testLateLine {
			t.Errorf("the log has %+v, want at most that a point is late (ADR 0068 §13)", line)
		}
	}
}
