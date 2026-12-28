package point

// Tests of one whole point, part P6b of ADR 0068: advance, settle, end and letGo, over a Store that does what the test
// says.
//
// Spec: ADR 0068 §4 (the steps of a point), §5 (what can fail), §13 (What the contract of part P6b settles) and §15.
// Every test also ends with the checks of testFS.finish: no room is left, nothing was logged, and no goroutine is left.
//
//   - testScript is the Store. It notes each call, and a test can set a function for each method.
//   - testTried is what one call of advance or settle gave.
//   - testHashHook is a hasher that notes how many calls wait for room.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
	"strata/internal/volume"
)

// The methods of testScript that have no name in testObjects.
const (
	testMethodSwap   = "Swap"
	testMethodSettle = "Settle"
)

// testStoreCall is one call of a testScript.
type testStoreCall struct {
	method string
	blocks []tree.Block     // of Put
	root   inode.FileRecord // of Swap
	change uint64           // of Swap
}

// testScript is a Store over the blocks and the root of a testFS. A Put and a Swap that give nil store what they get.
// The methods that no point calls fail the test.
type testScript struct {
	*testStore
	t  *testing.T
	fs *testFS

	// Each runs first in its method. If it gives an error, the method gives that and does nothing. A test sets them
	// while no point runs.
	onPut, onSwap func(ctx context.Context) (Report, error)
	onSettle      func(ctx context.Context) error
	durable       func() (inode.FileRecord, uint64) // in place of what is stored

	mu    sync.Mutex
	calls []testStoreCall
}

var _ Store = (*testScript)(nil)

// testScripted gives the Points of fs, which must be open, such a Store.
func testScripted(t *testing.T, fs *testFS) *testScript {
	s := &testScript{testStore: fs.store, t: t, fs: fs}
	fs.p.store = s
	return s
}

func (s *testScript) note(c testStoreCall) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, c)
}

func (s *testScript) Put(ctx context.Context, blocks []tree.Block) (Report, error) {
	s.note(testStoreCall{method: testMethodPut, blocks: blocks})
	var report Report
	if s.onPut != nil {
		var err error
		if report, err = s.onPut(ctx); err != nil {
			return report, err
		}
	}
	s.fs.blocks.put(blocks)
	return report, nil
}

func (s *testScript) Swap(ctx context.Context, root inode.FileRecord, counter uint64) (Report, error) {
	s.note(testStoreCall{method: testMethodSwap, root: root, change: counter})
	var report Report
	if s.onSwap != nil {
		var err error
		if report, err = s.onSwap(ctx); err != nil {
			return report, err
		}
	}
	s.fs.store.root, s.fs.store.counter = root, counter
	return report, nil
}

func (s *testScript) Settle(ctx context.Context) error {
	s.note(testStoreCall{method: testMethodSettle})
	if s.onSettle != nil {
		return s.onSettle(ctx)
	}
	return nil
}

func (s *testScript) Durable() (inode.FileRecord, uint64) {
	if s.durable != nil {
		return s.durable()
	}
	return s.testStore.Durable()
}

// follow lets each method succeed again.
func (s *testScript) follow() {
	s.onPut, s.onSwap, s.onSettle, s.durable = nil, nil, nil, nil
}

// take gives the calls and forgets them.
func (s *testScript) take() []testStoreCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	calls := s.calls
	s.calls = nil
	return calls
}

// wantCalls takes the calls, and checks their methods.
func (s *testScript) wantCalls(when string, want ...string) []testStoreCall {
	s.t.Helper()
	calls := s.take()
	var got []string
	for _, c := range calls {
		got = append(got, c.method)
	}
	if !slices.Equal(got, want) {
		s.t.Fatalf("the point has called %v %s, want %v (ADR 0068 §13)", got, when, want)
	}
	return calls
}

// ended waits for the end of the ctx that a method got, and gives its error. The test has ended the ctx of the caller
// before, so that one ends at once. It can run on any goroutine.
func (s *testScript) ended(method string, ctx context.Context) error {
	if ctx.Done() == nil {
		s.t.Errorf("%s gets a ctx that never ends, want that of the caller (ADR 0068 §13)", method)
		return context.Canceled
	}
	timer := time.NewTimer(testLimit / 2)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		s.t.Errorf("%s gets a ctx that did not end with that of the caller in %v (ADR 0068 §13)", method, testLimit/2)
		return context.Canceled
	}
}

// testDoubt is a Swap of which nobody knows whether it was done.
func testDoubt(context.Context) (Report, error) {
	return Report{}, volume.ErrInDoubt
}

// testTried is what one advance or settle gave.
type testTried struct {
	outcome  outcome
	err      error
	returned bool // else it panicked, or its goroutine ended by runtime.Goexit
	panicked any
}

// testTry runs f on its own goroutine.
func testTry(f func() (outcome, error)) <-chan testTried {
	done := make(chan testTried, 1)
	go func() {
		var r testTried
		defer func() {
			r.panicked = recover()
			done <- r
		}()
		r.outcome, r.err = f()
		r.returned = true
	}()
	return done
}

// testTriedEnds waits for an advance or a settle that must return.
func testTriedEnds(t testing.TB, what string, done <-chan testTried) testTried {
	t.Helper()
	r := testGet(t, what+" returns", done)
	if !r.returned {
		t.Fatalf("%s did not return. The value of its panic is %v, and nil is a runtime.Goexit (ADR 0068 §13)", what, r.panicked)
	}
	return r
}

// beginAdvance starts advance on its own goroutine.
func (fs *testFS) beginAdvance(ctx context.Context, r *pointRun) <-chan testTried {
	return testTry(func() (outcome, error) { return fs.p.advance(ctx, r) })
}

// advance is a whole advance that must return.
func (fs *testFS) advance(ctx context.Context, r *pointRun) testTried {
	fs.t.Helper()
	return testTriedEnds(fs.t, "advance", fs.beginAdvance(ctx, r))
}

// settle is a whole settle that must return.
func (fs *testFS) settle(ctx context.Context, r *pointRun) testTried {
	fs.t.Helper()
	return testTriedEnds(fs.t, "settle", testTry(func() (outcome, error) { return fs.p.settle(ctx, r) }))
}

// inTime runs f, which must return.
func (fs *testFS) inTime(what string, f func()) {
	fs.t.Helper()
	testTriedEnds(fs.t, what, testTry(func() (outcome, error) {
		f()
		return 0, nil
	}))
}

// finishes is end and letGo.
func (fs *testFS) finishes(r *pointRun, o outcome) {
	fs.t.Helper()
	fs.inTime("end", func() { fs.p.end(r, o) })
	fs.inTime("letGo", fs.p.letGo)
}

// asks starts a call that must wait for this room.
func (fs *testFS) asks(when string, room int64) <-chan testEntry {
	fs.t.Helper()
	done := fs.beginEnter(context.Background(), Call{Room: room})
	testUntil(fs.t, "a call asks for room "+when, func() bool { return fs.p.budget.Waiting() == 1 || len(done) > 0 })
	fs.stillAsks(when, done)
	return done
}

// stillAsks checks that this call, the only one, waits for room.
func (fs *testFS) stillAsks(when string, done <-chan testEntry) {
	fs.t.Helper()
	if n := fs.p.budget.Waiting(); n != 1 || len(done) > 0 {
		fs.t.Fatalf("%d calls wait for room %s, want the one that asks, since no call gets room now (ADR 0068 §13)", n, when)
	}
}

func testIsZeroBuilt(b built) bool {
	return b.root == (inode.FileRecord{}) && b.change == 0 && b.blocks == nil
}

// testWantZeroRun checks that nothing of a point is left in r.
func testWantZeroRun(t *testing.T, when string, r *pointRun) {
	t.Helper()
	if r.set != nil || !testIsZeroBuilt(r.built) || r.report != (Report{}) {
		t.Errorf("r has the set %p, %d blocks (nil: %v), the root %+v, the counter %d and the report %+v %s, want a zero r (ADR 0068 §13)", r.set,
			len(r.built.blocks), r.built.blocks == nil, r.built.root, r.built.change, r.report, when)
	}
}

// testWant is what must hold after an advance or a settle.
type testWant struct {
	set    *change.Sealed
	counts [2]int
	built  built // kept if the point is stored or in doubt
}

// wantTried checks what advance or settle gave and left. If the point is stored, the test looks at the report itself.
func (s *testScript) wantTried(when string, w testWant, r *pointRun, got testTried, o outcome, err error) {
	s.t.Helper()
	if got.outcome != o {
		s.t.Errorf("the outcome %s is %v, want %v (ADR 0068 §13)", when, got.outcome, o)
	}
	if got.err != err {
		s.t.Errorf("the error %s is %#v, want %#v itself (ADR 0068 §13)", when, got.err, err)
	}
	s.wantLeft(when, w, r, o)
}

// wantLeft checks what advance or settle left after this outcome.
func (s *testScript) wantLeft(when string, w testWant, r *pointRun, o outcome) {
	s.t.Helper()
	if r.set != w.set {
		s.t.Errorf("r has the set %p %s, want still %p (ADR 0068 §13)", r.set, when, w.set)
	}
	if o != outcomeStored && r.report != (Report{}) {
		s.t.Errorf("r has the report %+v %s, want a zero one, since the point is not stored (ADR 0068 §13)", r.report, when)
	}
	if o == outcomeStored || o == outcomeInDoubt {
		testSame(s.t, "what r keeps "+when, r.built, w.built)
	} else if !testIsZeroBuilt(r.built) {
		s.t.Errorf("r keeps %d blocks (nil: %v), the root %+v and the counter %d %s, want nothing (ADR 0068 §13)", len(r.built.blocks),
			r.built.blocks == nil, r.built.root, r.built.change, when)
	}
	s.fs.wantCounts(when, w.counts)
}

// wants is what must hold after each try to store z, which is sealed.
func (s *testScript) wants(z *change.Sealed) testWant {
	s.t.Helper()
	b := s.fs.builds(context.Background(), z, nil)
	s.fs.must(b.err)
	return testWant{set: z, counts: s.fs.counts(), built: b.built}
}

// doubts is an advance that must end in doubt.
func (s *testScript) doubts(r *pointRun) {
	s.t.Helper()
	s.onSwap = testDoubt
	if got := s.fs.advance(context.Background(), r); got.outcome != outcomeInDoubt {
		s.t.Fatalf("advance = %v, %v, want in doubt, since Swap gave volume.ErrInDoubt (ADR 0068 §13)", got.outcome, got.err)
	}
	s.take()
}

// stores ends the point r of the model as a stored one. New Points on its root must read the state at the seal.
func (s *testScript) stores(m *testModel, r *pointRun) {
	s.t.Helper()
	old, root := m.z.Root(), r.built.root
	s.fs.finishes(r, outcomeStored)
	if s.fs.store.root != root {
		s.t.Fatalf("the Store has the root %+v, want %+v, that of the point (ADR 0068 §13)", s.fs.store.root, root)
	}
	used := m.usedBytes()
	if want := old.Bytes + used - m.used; root.Bytes != want {
		s.t.Fatalf("the new root counts %d bytes, want %d, the sum of used over all records (ADR 0065 §3, ADR 0068 §13)", root.Bytes, want)
	}
	if want := int(old.Inodes) + len(m.then) - m.stored; int(root.Inodes) != want {
		s.t.Fatalf("the new root counts %d inodes, want %d (ADR 0068 §13)", root.Inodes, want)
	}
	if got := s.fs.p.Sets().ViewObject(inode.Root).Root; got != root {
		s.t.Fatalf("the sets read below the root %+v, want %+v, that of the point (ADR 0068 §4)", got, root)
	}
	m.stored, m.used = len(m.then), used
	m.wantThen()
	m.z = nil
}

// point is a whole point of the model that must be stored. Each fetch fails while advance runs, and it needs none.
func (s *testScript) point(m *testModel) {
	s.t.Helper()
	if !m.seal() {
		s.t.Fatal("Seal = nil after a change (ADR 0068 §13)")
	}
	r := &pointRun{set: m.z}
	s.fs.blocks.forget()
	s.fs.blocks.refuse(errors.New("the point fetches a block"))
	got := s.fs.advance(context.Background(), r)
	s.fs.blocks.refuse(nil)
	if asked := s.fs.blocks.fetches(); got.outcome != outcomeStored || got.err != nil || len(asked) > 0 {
		s.t.Fatalf("advance = %v, %v, and it fetches %v, want stored, nil and no fetch (ADR 0068 §13 and §14, test 2)", got.outcome, got.err, asked)
	}
	s.take()
	s.stores(m, r)
}

// TestOrderOfAPoint covers ADR 0068 §4 and §13: build, then Put with all new blocks, and Swap only after Put gave nil.
func TestOrderOfAPoint(t *testing.T) {
	n := testAt(0, 2)
	t.Run("with new blocks", func(t *testing.T) {
		fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
		s, m := testScripted(t, fs), testModelOf(fs, n)
		m.write(n, 0, testNoise()[:2*testSlot])
		if !m.seal() {
			t.Fatal("Seal = nil after a change (ADR 0068 §13)")
		}
		m.chmod(n)
		w := s.wants(m.z)
		if len(w.built.blocks) < 3 {
			t.Fatalf("the point has %d new blocks, and the test needs 3 at least", len(w.built.blocks))
		}
		gate := testNewGate(t, true)
		s.onPut = func(ctx context.Context) (Report, error) { return Report{1000, 3 * time.Second}, gate.wait(ctx) }
		s.onSwap = func(context.Context) (Report, error) { return Report{20, 500 * time.Millisecond}, nil }
		r := &pointRun{set: m.z}
		done := fs.beginAdvance(context.Background(), r)
		testUntil(t, "Put runs", func() bool { return gate.entered.Load() == 1 || len(done) > 0 })
		time.Sleep(testPause)
		put := s.wantCalls("while Put runs", testMethodPut)[0]
		testSame(t, "the call of Put", built{w.built.root, w.built.change, put.blocks}, w.built)
		gate.open()
		got := testTriedEnds(t, "advance", done)
		swap := s.wantCalls("after Put", testMethodSwap)[0]
		if swap.root != w.built.root || swap.change != m.z.Counter() {
			t.Errorf("Swap gets the root %+v and the counter %d, want %+v and %d (ADR 0068 §13)", swap.root, swap.change, w.built.root, m.z.Counter())
		}
		s.wantTried("after a point that is stored", w, r, got, outcomeStored, nil)
		if want := (Report{1020, 3500 * time.Millisecond}); r.report != want {
			t.Errorf("r has the report %+v, want %+v, the sum of both (ADR 0068 §13)", r.report, want)
		}
		s.stores(m, r)
	})
	t.Run("without a new block", func(t *testing.T) {
		fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
		s, m := testScripted(t, fs), testModelOf(fs, n)
		m.remove(m.create(inode.Root, false))
		if !m.seal() {
			t.Fatal("Seal = nil after a creation and a removal, want a set (ADR 0068 §13)")
		}
		old, counter := m.z.Root(), m.z.Counter()
		r := &pointRun{set: m.z}
		if got := fs.advance(context.Background(), r); got.outcome != outcomeStored || got.err != nil {
			t.Fatalf("advance = %v, %v, want stored and nil (ADR 0068 §13)", got.outcome, got.err)
		}
		calls := s.wantCalls("for a set without a new block", testMethodPut, testMethodSwap)
		if len(calls[0].blocks) != 0 || calls[1].root != old || calls[1].change != counter {
			t.Errorf("Put gets %d blocks, and Swap the root %+v and the counter %d. Want no block, the old root %+v and %d (ADR 0068 §13)",
				len(calls[0].blocks), calls[1].root, calls[1].change, old, counter)
		}
		s.stores(m, r)
	})
}

// TestErrorsOfTheStore covers the table of ADR 0068 §13, What an error means: each row for each method, also wrapped, and
// two rows at once.
func TestErrorsOfTheStore(t *testing.T) {
	const (
		notStored = outcomeNotStored
		inDoubt   = outcomeInDoubt
		diverged  = outcomeDiverged
		fault     = outcomeFault
	)
	n := testAt(0, 2)
	rows := []struct {
		name              string
		err               error
		put, swap, settle outcome
	}{
		{"volume.ErrDiverged", volume.ErrDiverged, diverged, diverged, diverged},
		{"volume.ErrInDoubt", volume.ErrInDoubt, notStored, inDoubt, inDoubt},
		{"volume.ErrNotStored", volume.ErrNotStored, notStored, notStored, fault},
		{"block.ErrInvalid", block.ErrInvalid, fault, fault, fault},
		{"block.ErrChanged", block.ErrChanged, fault, fault, fault},
		{"block.ErrClosed", block.ErrClosed, notStored, fault, fault},
		{"context.Canceled", context.Canceled, notStored, fault, fault},
		{"context.DeadlineExceeded", context.DeadlineExceeded, notStored, fault, fault},
		{"volume.ErrNoEpoch", volume.ErrNoEpoch, notStored, fault, fault},
		{"volume.ErrInvalid", volume.ErrInvalid, notStored, fault, fault},
		{"an error that nobody knows", errors.New("nobody knows this error"), notStored, fault, fault},

		{"ErrInDoubt beside ErrOlder", errors.Join(volume.ErrInDoubt, volume.ErrOlder), notStored, inDoubt, inDoubt},
		{"ErrOlder beside ErrInDoubt", errors.Join(volume.ErrOlder, volume.ErrInDoubt), notStored, inDoubt, inDoubt},
		{"ErrNotStored beside context.Canceled", errors.Join(volume.ErrNotStored, context.Canceled), notStored, notStored, fault},
		{"context.Canceled beside ErrNotStored", errors.Join(context.Canceled, volume.ErrNotStored), notStored, notStored, fault},
		{"ErrDiverged beside ErrInDoubt", errors.Join(volume.ErrDiverged, volume.ErrInDoubt), diverged, diverged, diverged},
		{"ErrInDoubt beside ErrDiverged", errors.Join(volume.ErrInDoubt, volume.ErrDiverged), diverged, diverged, diverged},
		{"block.ErrChanged beside context.Canceled", errors.Join(block.ErrChanged, context.Canceled), fault, fault, fault},
		{"context.Canceled beside block.ErrChanged", errors.Join(context.Canceled, block.ErrChanged), fault, fault, fault},
	}
	for _, method := range []string{testMethodPut, testMethodSwap, testMethodSettle} {
		t.Run(method, func(t *testing.T) {
			fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
			s := testScripted(t, fs)
			fs.do(Call{}, testWrite(n, 0, testSlot))
			z := fs.seal()
			fs.do(Call{}, testChmod(n))
			w := s.wants(z)
			for _, row := range rows {
				for _, isWrapped := range []bool{false, true} {
					err := row.err
					if isWrapped {
						err = fmt.Errorf("a request of the point: %w", err)
					}
					// The report beside an error counts for nothing.
					fails := func(context.Context) (Report, error) { return Report{5, time.Second}, err }
					when := fmt.Sprintf("after %s gave %s, wrapped: %v", method, row.name, isWrapped)
					s.follow()
					r := &pointRun{set: z}
					var got testTried
					var want outcome
					switch method {
					case testMethodPut:
						s.onPut, want = fails, row.put
						got = fs.advance(context.Background(), r)
						s.wantCalls(when, testMethodPut)
					case testMethodSwap:
						s.onSwap, want = fails, row.swap
						got = fs.advance(context.Background(), r)
						s.wantCalls(when, testMethodPut, testMethodSwap)
					default:
						s.doubts(r)
						s.onSettle, want = func(context.Context) error { return err }, row.settle
						got = fs.settle(context.Background(), r)
						s.wantCalls(when, testMethodSettle)
					}
					s.wantTried(when, w, r, got, want, err)
				}
			}
		})
	}
}

// testNameless is a tree.Blocks that cannot name a block.
type testNameless struct {
	tree.Blocks
	err error
}

func (b testNameless) Name(seal.Kind, []byte) (block.Ref, error) {
	return block.Ref{}, b.err
}

// TestErrorsOfBuild covers ADR 0068 §13: a *faultError of build is a fault, and any other error a point that is not
// stored. The Store gets no call.
func TestErrorsOfBuild(t *testing.T) {
	n := testAt(0, 2)
	sealed := func(t *testing.T) (*testScript, testWant) {
		fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
		s := testScripted(t, fs)
		fs.do(Call{}, testWrite(n, 0, testSlot))
		z := fs.seal()
		fs.do(Call{}, testChmod(n))
		return s, testWant{set: z, counts: fs.counts()}
	}
	t.Run("a fault", func(t *testing.T) {
		s, w := sealed(t)
		s.fs.blocks.lie(seal.KindIndirect)
		r := &pointRun{set: w.set}
		got := s.fs.advance(context.Background(), r)
		testWantFault(t, got.err, n, tree.ErrMismatch)
		s.wantTried("after a fault of build", w, r, got, outcomeFault, got.err)
		s.wantCalls("after a fault of build")
	})
	t.Run("a failure", func(t *testing.T) {
		s, w := sealed(t)
		cause := errors.New("no name for this block")
		s.fs.p.blocks = testNameless{s.fs.blocks, &block.Error{Op: "name", Ref: block.Ref{Kind: seal.KindData}, Err: cause}}
		r := &pointRun{set: w.set}
		got := s.fs.advance(context.Background(), r)
		testWantFailure(t, got.err, cause)
		s.wantTried("after a failure of build", w, r, got, outcomeNotStored, got.err)
		s.wantCalls("after a failure of build")
	})
}

// TestEndOfTheContextInAPoint covers ADR 0068 §13, Where ctx can end.
func TestEndOfTheContextInAPoint(t *testing.T) {
	n := testAt(0, 2)
	put, both := []string{testMethodPut}, []string{testMethodPut, testMethodSwap}
	for _, tc := range []struct {
		name    string
		isEnded bool // before advance
		script  func(s *testScript, cancel func())
		calls   []string
		want    outcome
	}{
		{"before advance", true, func(*testScript, func()) {}, nil, outcomeNotStored},
		{"in a Put that gives ctx.Err()", false, func(s *testScript, cancel func()) {
			s.onPut = func(ctx context.Context) (Report, error) {
				cancel()
				return Report{}, s.ended(testMethodPut, ctx)
			}
		}, put, outcomeNotStored},
		{"in a Put that gives nil", false, func(s *testScript, cancel func()) {
			s.onPut = func(ctx context.Context) (Report, error) {
				cancel()
				s.ended(testMethodPut, ctx)
				return Report{1000, time.Second}, nil
			}
		}, put, outcomeNotStored},
		{"in a Swap that gives nil", false, func(s *testScript, cancel func()) {
			s.onSwap = func(ctx context.Context) (Report, error) {
				cancel()
				s.ended(testMethodSwap, ctx)
				return Report{0, time.Second}, nil
			}
		}, both, outcomeStored},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
			s := testScripted(t, fs)
			fs.do(Call{}, testWrite(n, 0, testSlot))
			w := s.wants(fs.seal())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.isEnded {
				cancel()
			}
			tc.script(s, cancel)
			r := &pointRun{set: w.set}
			got := fs.advance(ctx, r)
			want := ctx.Err()
			if want == nil {
				t.Fatal("ctx has not ended, and the test needs that")
			}
			if tc.want == outcomeStored {
				want = nil
			}
			s.wantTried("after the end of ctx", w, r, got, tc.want, want)
			s.wantCalls("after the end of ctx", tc.calls...)
		})
	}
	t.Run("in a Swap that gives ErrNotStored", func(t *testing.T) {
		fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
		s := testScripted(t, fs)
		fs.do(Call{}, testWrite(n, 0, testSlot))
		w := s.wants(fs.seal())
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var gave error
		s.onSwap = func(ctx context.Context) (Report, error) {
			cancel()
			gave = errors.Join(volume.ErrNotStored, s.ended(testMethodSwap, ctx))
			return Report{}, gave
		}
		r := &pointRun{set: w.set}
		got := fs.advance(ctx, r)
		s.wantTried("after the end of ctx in Swap", w, r, got, outcomeNotStored, gave)
		s.wantCalls("after the end of ctx in Swap", testMethodPut, testMethodSwap)
	})
	t.Run("in settle", func(t *testing.T) {
		fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
		s := testScripted(t, fs)
		fs.do(Call{}, testWrite(n, 0, testSlot))
		w := s.wants(fs.seal())
		r := &pointRun{set: w.set}
		s.doubts(r)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var gave error
		s.onSettle = func(ctx context.Context) error {
			cancel()
			gave = errors.Join(volume.ErrInDoubt, s.ended(testMethodSettle, ctx))
			return gave
		}
		got := fs.settle(ctx, r)
		s.wantTried("after the end of ctx in Settle", w, r, got, outcomeInDoubt, gave)
		s.wantCalls("after the end of ctx in Settle", testMethodSettle)
	})
}

// TestSettleComparesBoth covers ADR 0068 §5 and §13: after Settle gave nil, the point is stored only if Durable has its
// root and its counter.
func TestSettleComparesBoth(t *testing.T) {
	n := testAt(0, 2)
	for _, isRoot := range []bool{true, false} {
		for _, isCounter := range []bool{true, false} {
			t.Run(fmt.Sprintf("the root is equal: %v, the counter is equal: %v", isRoot, isCounter), func(t *testing.T) {
				fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
				s := testScripted(t, fs)
				fs.do(Call{}, testWrite(n, 0, testSlot))
				w := s.wants(fs.seal())
				r := &pointRun{set: w.set}
				s.doubts(r)
				if w.built.root == fs.store.root || w.built.change == fs.store.counter {
					t.Fatal("the point has the old root or the old counter, and the test needs new ones")
				}
				if isRoot {
					fs.store.root = w.built.root
				}
				if isCounter {
					fs.store.counter = w.built.change
				}
				got := fs.settle(context.Background(), r)
				s.wantCalls("in settle", testMethodSettle)
				if isRoot && isCounter {
					s.wantTried("after a doubt that ended", w, r, got, outcomeStored, nil)
					if r.report != (Report{}) {
						t.Errorf("r has the report %+v after a doubt, want a zero one (ADR 0068 §13)", r.report)
					}
					return
				}
				if got.err == nil {
					t.Error("settle gives nil for a point that is not stored, want an error (ADR 0068 §13)")
				}
				s.wantTried("after a doubt that ended with another state", w, r, got, outcomeNotStored, got.err)
			})
		}
	}
}

// TestSettleAgain covers ADR 0068 §13: settle tries one time, and a doubt that goes on keeps the new blocks, since a later
// end can need them.
func TestSettleAgain(t *testing.T) {
	n := testAt(0, 2)
	fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
	s, m := testScripted(t, fs), testModelOf(fs, n)
	m.write(n, 0, testNoise()[:testSlot])
	if !m.seal() {
		t.Fatal("Seal = nil after a change (ADR 0068 §13)")
	}
	m.chmod(n)
	w := s.wants(m.z)
	r := &pointRun{set: m.z}
	s.doubts(r)
	for i := range 3 {
		err := fmt.Errorf("try %d: %w", i, volume.ErrInDoubt)
		s.onSettle = func(context.Context) error { return err }
		got := fs.settle(context.Background(), r)
		when := fmt.Sprintf("after try %d to end the doubt", i)
		s.wantTried(when, w, r, got, outcomeInDoubt, err)
		s.wantCalls(when, testMethodSettle)
	}
	s.onSettle = func(context.Context) error {
		fs.store.root, fs.store.counter = w.built.root, w.built.change
		return nil
	}
	s.wantTried("after the last try", w, r, fs.settle(context.Background(), r), outcomeStored, nil)
	s.stores(m, r)
}

// TestReportOfAPoint covers ADR 0068 §13 and §15: a stored point gives a measure for B, but not one that was in doubt.
func TestReportOfAPoint(t *testing.T) {
	n := testAt(0, 2)
	for _, isInDoubt := range []bool{false, true} {
		t.Run(fmt.Sprintf("in doubt: %v", isInDoubt), func(t *testing.T) {
			fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
			s, m := testScripted(t, fs), testModelOf(fs, n)
			m.write(n, 0, testNoise()[:testSlot])
			if !m.seal() {
				t.Fatal("Seal = nil after a change (ADR 0068 §13)")
			}
			sent := Report{1 << 30, time.Second}
			s.onPut = func(context.Context) (Report, error) { return sent, nil }
			r := &pointRun{set: m.z}
			want := fs.p.budget.Limit()
			if isInDoubt {
				s.doubts(r)
				s.onSettle = func(context.Context) error {
					fs.store.root, fs.store.counter = r.built.root, r.built.change
					return nil
				}
				if got := fs.settle(context.Background(), r); got.outcome != outcomeStored || got.err != nil {
					t.Fatalf("settle = %v, %v, want stored and nil (ADR 0068 §13)", got.outcome, got.err)
				}
				sent = Report{}
			} else {
				if got := fs.advance(context.Background(), r); got.outcome != outcomeStored || got.err != nil {
					t.Fatalf("advance = %v, %v, want stored and nil (ADR 0068 §13)", got.outcome, got.err)
				}
				want *= 2
			}
			if r.report != sent {
				t.Errorf("r has the report %+v, want %+v (ADR 0068 §13)", r.report, sent)
			}
			s.stores(m, r)
			if got := fs.p.budget.Limit(); got != want {
				t.Errorf("B is %d after the point, want %d (ADR 0068 §8 and §15)", got, want)
			}
		})
	}
}

// TestEndThatDoesNothing covers ADR 0068 §13: after any outcome but stored and not stored, end changes nothing.
func TestEndThatDoesNothing(t *testing.T) {
	n := testAt(0, 2)
	fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
	s := testScripted(t, fs)
	fs.do(Call{}, testWrite(n, 0, testSlot))
	z := fs.seal()
	fs.do(Call{}, testChmod(n))
	w := s.wants(z)
	limit := fs.p.budget.Limit()
	for _, o := range []outcome{outcomeInDoubt, outcomeDiverged, outcomeFault, 0, 9} {
		when := fmt.Sprintf("after end with the outcome %d", uint8(o))
		report := Report{1 << 30, time.Second}
		r := &pointRun{set: z, built: w.built, report: report}
		fs.inTime("end", func() { fs.p.end(r, o) })
		if r.set != z || r.report != report {
			t.Errorf("r has the set %p and the report %+v %s, want still %p and %+v (ADR 0068 §13)", r.set, r.report, when, z, report)
		}
		testSame(t, "what r has "+when, r.built, w.built)
		fs.wantCounts(when, w.counts)
		if got := fs.p.budget.Limit(); got != limit {
			t.Errorf("B is %d %s, want still %d (ADR 0068 §13)", got, when, limit)
		}
		fs.enter(Call{Room: testMiB}).End()
	}
	s.wantCalls("in end")
}

// TestNoRoomBeforeLetGo covers ADR 0068 §8 and §13: from end until letGo has returned no call gets room, and r is zero. A
// call that has its room goes on.
func TestNoRoomBeforeLetGo(t *testing.T) {
	n := testAt(0, 2)
	for _, isStored := range []bool{true, false} {
		t.Run(fmt.Sprintf("stored: %v", isStored), func(t *testing.T) {
			fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
			s := testScripted(t, fs)
			fs.do(Call{}, testWrite(n, 0, testSlot))
			w := s.wants(fs.seal())
			fs.do(Call{}, testChmod(n))
			held := fs.enter(Call{Room: 3 * testMiB})
			r := &pointRun{set: w.set}
			o := outcomeStored
			if isStored {
				if got := fs.advance(context.Background(), r); got.outcome != o || got.err != nil {
					t.Fatalf("advance = %v, %v, want stored and nil (ADR 0068 §13)", got.outcome, got.err)
				}
			} else {
				// advance leaves no blocks for this outcome. end must let go of them too.
				o = outcomeNotStored
				r.built, r.report = w.built, Report{5, time.Second}
			}
			fs.inTime("end", func() { fs.p.end(r, o) })
			testWantZeroRun(t, "after end", r)
			if _, sealed := fs.p.sets.Counts(); sealed != 0 {
				t.Errorf("the sealed set has %d changes after end, want none (ADR 0068 §13)", sealed)
			}
			done := fs.asks("after end", testMiB)
			fs.ends("a Step whose call had its room before end", testBegin(held, testChmod(n)))
			held.End()
			time.Sleep(testPause)
			fs.stillAsks("after another call has ended", done)
			fs.inTime("letGo", fs.p.letGo)
			fs.entered(done).End()
		})
	}
}

// TestSpaceEndsBeforeTheSet covers ADR 0068 §8 and §13: end takes the room away before End takes the charge of the sealed
// set away. Else a call would get room between the two.
func TestSpaceEndsBeforeTheSet(t *testing.T) {
	n := testAt(0, 2)
	fs := testNew(t, testSlot, testFile{n: n, chunks: 1})
	testScripted(t, fs)
	fs.grow(32 * testMiB)
	for i := range uint64(7) {
		fs.do(Call{}, testWrite(n, i*testMiB, testMiB))
	}
	r := &pointRun{set: fs.seal()}
	fs.p.budget.Stored(1, 13*time.Second)
	live, sealed, rooms := fs.p.budget.Amounts()
	limit := fs.p.budget.Limit()
	if limit != testLeast || live+rooms+2*testMiB > limit || sealed <= 8*testMiB {
		t.Fatalf("B is %d, and the charge is %d and %d with %d of rooms. The test needs %d, and a sealed set above 8 MiB alone", limit, live, sealed, rooms,
			testLeast)
	}
	done := fs.asks("beside a large sealed set", 2*testMiB)
	if got := fs.advance(context.Background(), r); got.outcome != outcomeStored || got.err != nil {
		t.Fatalf("advance = %v, %v, want stored and nil (ADR 0068 §13)", got.outcome, got.err)
	}
	fs.stillAsks("after advance", done)
	fs.inTime("end", func() { fs.p.end(r, outcomeStored) })
	fs.stillAsks("after end, which takes the charge of the sealed set away", done)
	time.Sleep(testPause)
	fs.stillAsks("a while after end", done)
	fs.inTime("letGo", fs.p.letGo)
	fs.entered(done).End()
}

// testHashHook is testHasher. While isOn is set, it notes each name, and how many calls wait for room.
type testHashHook struct {
	testHasher
	isOn    atomic.Bool
	waiting func() int

	mu    sync.Mutex
	notes []testHashNote
}

type testHashNote struct {
	name    string
	waiting int
}

func (h *testHashHook) DirHash(name string) uint64 {
	if h.isOn.Load() {
		note := testHashNote{name, h.waiting()}
		h.mu.Lock()
		h.notes = append(h.notes, note)
		h.mu.Unlock()
	}
	return h.testHasher.DirHash(name)
}

// testThreeParts is a filesystem, not open yet, for a letting go in three parts: a directory, a file, and a directory. The
// names of the first one begin with "first", and those of the other one with "second".
func testThreeParts(t *testing.T) *testFS {
	return testStocked(t, testSlot, testFile{n: testAt(0, 2), isDir: true, names: testLong("first", 3)}, testFile{n: testAt(0, 3), chunks: 1},
		testFile{n: testAt(0, 4), isDir: true, names: testLong("second", 3)})
}

// threeParts makes the changes, and gives the sealed set. The leaf of each directory is a new block of the point, and the
// live set has one more name for each, and 2,100 chunks of the file between them.
func (fs *testFS) threeParts() *change.Sealed {
	fs.t.Helper()
	fs.grow(32 * testMiB)
	link := func(what string, number inode.Number) {
		fs.t.Helper()
		fs.do(Call{}, func(s *change.Step) error { return s.Link(testAt(0, 2), "first "+what, number, vfs.TypeReg) })
		fs.do(Call{}, func(s *change.Step) error { return s.Link(testAt(0, 4), "second "+what, number+1, vfs.TypeReg) })
	}
	link("before the seal", testLinked)
	z := fs.seal()
	link("after the seal", testLinked+2)
	const all = 2100 * testSlot
	for done := 0; done < all; done += testMiB {
		fs.do(Call{}, testWrite(testAt(0, 3), uint64(done), min(testMiB, all-done)))
	}
	return z
}

// TestNoRoomInsideLetGo covers ADR 0068 §8 and §13: letGo gives room again only after the last part of the letting go.
func TestNoRoomInsideLetGo(t *testing.T) {
	fs := testThreeParts(t)
	h := &testHashHook{waiting: func() int { return fs.p.budget.Waiting() }}
	fs.hasher = h
	fs.open(nil)
	testScripted(t, fs)
	r := &pointRun{set: fs.threeParts()}
	if got := fs.advance(context.Background(), r); got.outcome != outcomeStored || got.err != nil {
		t.Fatalf("advance = %v, %v, want stored and nil (ADR 0068 §13)", got.outcome, got.err)
	}
	fs.inTime("end", func() { fs.p.end(r, outcomeStored) })
	done := fs.asks("after end", testMiB)
	h.isOn.Store(true)
	fs.inTime("letGo", fs.p.letGo)
	h.isOn.Store(false)
	fs.entered(done).End()

	h.mu.Lock()
	defer h.mu.Unlock()
	seen := make(map[string]int)
	for _, note := range h.notes {
		which, _, _ := strings.Cut(note.name, " ")
		seen[which]++
		if note.waiting != 1 {
			t.Fatalf("%d calls wait while the letting go judges a name of the %s directory, want 1, since no call gets room before its end (ADR 0068 §13)",
				note.waiting, which)
		}
	}
	if seen["first"] == 0 || seen["second"] == 0 {
		t.Errorf("the letting go has judged these numbers of names: %v. The test needs some of both directories", seen)
	}
}

// TestLetGoRunsToItsEnd covers ADR 0068 §13: letGo calls Sets.LetGo until it gives false, also after a giving back.
func TestLetGoRunsToItsEnd(t *testing.T) {
	t.Run("stored", func(t *testing.T) {
		control := testThreeParts(t)
		control.open(nil)
		z := control.threeParts()
		b := control.builds(context.Background(), z, nil)
		control.must(b.err)
		control.blocks.put(b.built.blocks)
		control.p.sets.End(z, b.built.root, b.built.blocks)
		more := 0
		for control.p.sets.LetGo() {
			if more++; more > 1000 {
				t.Fatal("LetGo still says that there is more after 1,000 parts (ADR 0068 §13)")
			}
		}
		if more < 2 {
			t.Fatalf("LetGo gave true %d times, and the test needs a letting go of three parts at least (ADR 0068 §13)", more)
		}

		fs := testThreeParts(t)
		fs.open(nil)
		testScripted(t, fs)
		r := &pointRun{set: fs.threeParts()}
		if got := fs.advance(context.Background(), r); got.outcome != outcomeStored || got.err != nil {
			t.Fatalf("advance = %v, %v, want stored and nil (ADR 0068 §13)", got.outcome, got.err)
		}
		fs.finishes(r, outcomeStored)
		if fs.p.sets.LetGo() {
			t.Error("LetGo = true after letGo, want false, since letGo runs to the end (ADR 0068 §13)")
		}
	})
	t.Run("not stored", func(t *testing.T) {
		n := testAt(0, 2)
		fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
		testScripted(t, fs)
		fs.do(Call{}, testWrite(n, 0, testSlot))
		r := &pointRun{set: fs.seal()}
		fs.inTime("end", func() { fs.p.end(r, outcomeNotStored) })
		done := fs.asks("after a giving back", testMiB)
		fs.inTime("letGo", fs.p.letGo)
		if fs.p.sets.LetGo() {
			t.Error("LetGo = true after a giving back and letGo, want false (ADR 0068 §13)")
		}
		fs.entered(done).End()
	})
}

// TestPointAfterAFailedOne covers ADR 0068 §5 and §13: after points that are not stored, the next one has every change one
// time. It fetches nothing, and no failure moves the stored root of the sets.
func TestPointAfterAFailedOne(t *testing.T) {
	file, d := testAt(0, 2), testAt(0, 3)
	putFails := func(s *testScript, r *pointRun) testTried {
		s.onPut = func(context.Context) (Report, error) { return Report{}, testErrStore }
		return s.fs.advance(context.Background(), r)
	}
	doubt := func(s *testScript, r *pointRun) testTried {
		s.doubts(r)
		return s.fs.settle(context.Background(), r)
	}
	var attempt built // of the last doubt that noted it
	for _, tc := range []struct {
		name  string
		fails []func(s *testScript, r *pointRun) testTried
	}{
		{"an error of Put", []func(*testScript, *pointRun) testTried{putFails}},
		{"three errors of Put", []func(*testScript, *pointRun) testTried{putFails, putFails, putFails}},
		{"the end of ctx", []func(*testScript, *pointRun) testTried{func(s *testScript, r *pointRun) testTried {
			return s.fs.advance(testEndedContext(), r)
		}}},
		{"volume.ErrNotStored of Swap", []func(*testScript, *pointRun) testTried{func(s *testScript, r *pointRun) testTried {
			s.onSwap = func(context.Context) (Report, error) { return Report{}, volume.ErrNotStored }
			return s.fs.advance(context.Background(), r)
		}}},
		{"a doubt that ends as not stored", []func(*testScript, *pointRun) testTried{doubt}},
		{"a doubt after which Durable has an older attempt", []func(*testScript, *pointRun) testTried{
			func(s *testScript, r *pointRun) testTried {
				s.doubts(r)
				attempt = r.built
				return s.fs.settle(context.Background(), r)
			},
			func(s *testScript, r *pointRun) testTried {
				s.durable = func() (inode.FileRecord, uint64) { return attempt.root, attempt.change }
				return doubt(s, r)
			},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testNew(t, testSlot, testFile{n: file, chunks: 3}, testFile{n: d, isDir: true, names: testLong("stored", 10)})
			s, m := testScripted(t, fs), testModelOf(fs, file, d)
			round := 0
			var last inode.Number
			more := func() {
				t.Helper()
				m.write(file, uint64(round)*testSlot+100, testNoise()[round*1000:][:5000])
				made := m.create(inode.Root, false)
				m.write(made, 0, testNoise()[round*3000:][:2*testSlot])
				m.link(d, testLong(fmt.Sprintf("round %d", round), 3)...)
				m.chmod(d)
				if last != 0 && round%2 == 0 {
					m.remove(last)
				}
				last = made
				round++
			}
			more()
			root := fs.store.root
			for i, fail := range tc.fails {
				if !m.seal() {
					t.Fatal("Seal = nil after a change (ADR 0068 §13)")
				}
				more()
				r := &pointRun{set: m.z}
				got := fail(s, r)
				if got.outcome != outcomeNotStored || got.err == nil {
					t.Fatalf("point %d gives %v, %v, want not stored and an error (ADR 0068 §13)", i, got.outcome, got.err)
				}
				fs.finishes(r, outcomeNotStored)
				m.z = nil
				if now := fs.p.Sets().ViewObject(file).Root; now != root || fs.store.root != root {
					t.Fatalf("the sets read below the root %+v after point %d has failed, want still %+v (ADR 0068 §13)", now, i, root)
				}
				s.follow()
				more()
			}
			s.take()
			s.point(m)
			more()
			s.point(m)
		})
	}
}

// TestPanicInAPoint covers ADR 0068 §13: a panic of the Store goes on to the caller, and the set is still sealed. It can be
// given back.
func TestPanicInAPoint(t *testing.T) {
	n := testAt(0, 2)
	want := testCrash{"the Store panics"}
	for _, method := range []string{testMethodPut, testMethodSwap, testMethodSettle} {
		t.Run(method, func(t *testing.T) {
			fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
			s, m := testScripted(t, fs), testModelOf(fs, n)
			m.write(n, 0, testNoise()[:testSlot])
			if !m.seal() {
				t.Fatal("Seal = nil after a change (ADR 0068 §13)")
			}
			m.chmod(n)
			counts := fs.counts()
			r := &pointRun{set: m.z}
			crash := func(context.Context) (Report, error) { panic(want) }
			run := func() (outcome, error) { return fs.p.advance(context.Background(), r) }
			switch method {
			case testMethodPut:
				s.onPut = crash
			case testMethodSwap:
				s.onSwap = crash
			default:
				s.doubts(r)
				s.onSettle = func(context.Context) error { panic(want) }
				run = func() (outcome, error) { return fs.p.settle(context.Background(), r) }
			}
			got := testGet(t, "the point ends", testTry(run))
			if got.returned || got.panicked != any(want) {
				t.Fatalf("the point returned: %v, with %v, %v and the panic %#v. Want the panic %#v (ADR 0068 §13)", got.returned, got.outcome, got.err,
					got.panicked, want)
			}
			fs.wantCounts("after the panic, since the set is still sealed", counts)
			fs.inTime("GiveBack", func() { fs.p.sets.GiveBack(m.z) })
			m.z = nil
			if _, sealed := fs.p.sets.Counts(); sealed != 0 {
				t.Errorf("the sealed set has %d changes after GiveBack, want none (ADR 0068 §13)", sealed)
			}
			s.follow()
			s.point(m)
		})
	}
}

// TestNamesOfTheOutcomes covers ADR 0068 §13: the text of each outcome.
func TestNamesOfTheOutcomes(t *testing.T) {
	for o, want := range map[outcome]string{outcomeStored: "stored", outcomeNotStored: "not stored", outcomeInDoubt: "in doubt",
		outcomeDiverged: "diverged", outcomeFault: "fault", 0: "outcome(0)", 9: "outcome(9)"} {
		if got := o.String(); got != want {
			t.Errorf("the outcome %d has the name %q, want %q (ADR 0068 §13)", uint8(o), got, want)
		}
	}
}
