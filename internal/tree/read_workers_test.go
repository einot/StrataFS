package tree

// Tests of P3 of ADR 0064 for the workers of ReadAt: of §13 the tests 13, 14, 16
// and 17, a cancel that comes too early, and two reads at once. The rules are in
// §5 and §12.

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/seal"
)

// gridTestLeaves is a file of n full slots with data on the real grid. For n up
// to 1638 that is at most one node.
func gridTestLeaves(t *testing.T, n uint64) *gridTestStand {
	t.Helper()
	c := gridTestDataCut(t, 4096, gridTestReal)
	return gridTestSet(t, c, gridTestSlots(c, n*4096, gridTestFrom(0, n)...))
}

// gridTestLeafFetches is the number of leaf fetches in log.
func gridTestLeafFetches(log []gridTestFetch) int {
	n := 0
	for _, f := range log {
		if f.leaf() {
			n++
		}
	}
	return n
}

// gridTestNine reads a new file of 9 leaves with script, and checks that nothing
// is left behind. script holds 8 fetches, and there must be leaves leaf fetches.
func gridTestNine(t *testing.T, ctx context.Context, script *gridTestScript, leaves int) (gridTestOutcome, []gridTestFetch) {
	t.Helper()
	s := gridTestLeaves(t, 9)
	script.k = 8
	s.blocks.setScript(script)
	b := gridTestBuffers(gridTestRange{0, s.file.size})
	o := gridTestRead(t, ctx, s.blocks, s.trees, s.root, b.parts)
	b.scribble()
	log := s.blocks.fetches()
	if n := gridTestLeafFetches(log); n != leaves {
		t.Errorf("there were %d leaf fetches, want exactly %d: nothing is taken after the first failure (ADR 0064 §12)", n, leaves)
	}
	return o, log
}

// gridTestWait is a fetch that waits for the end of its ctx, and returns
// ctx.Err().
var gridTestWait = gridTestAfter(gridTestCtxErr)

// TestReadWorkers covers ADR 0064 §5 and §13, test 13: exactly min(n, 8) leaf
// fetches at once, and the caller's goroutine makes one of them.
func TestReadWorkers(t *testing.T) {
	for _, n := range []int{1, 2, 7, 8, 9, 20} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			s := gridTestLeaves(t, uint64(n))
			want := min(n, 8)
			// The pause is for a fetch too many, which would show itself in it.
			s.blocks.setScript(&gridTestScript{k: want, full: func() { time.Sleep(50 * time.Millisecond) }})
			log := s.gives(t, "the whole file", gridTestRange{0, s.file.size})
			if most := s.blocks.most(); most != want {
				t.Errorf("at most %d leaf fetches were in progress at once, want exactly %d (ADR 0064 §5)", most, want)
			}
			if got := gridTestLeafFetches(log); got != n {
				t.Errorf("there were %d leaf fetches, want %d (ADR 0064 §5)", got, n)
			}
			held, callers := 0, 0
			for _, f := range log {
				if !f.held {
					continue
				}
				held++
				if f.goroutine == s.blocks.callerIs() {
					callers++
				}
			}
			if held != want || callers != 1 {
				t.Errorf("of %d held fetches the caller's goroutine made %d, want 1 of %d (ADR 0064 §5)", held, callers, want)
			}
		})
	}
}

// TestReadLetsGo covers ADR 0064 §5 and §13, test 14: at each fetch, the
// goroutine holds no node and no leaf that it got before. The fake reports a
// block that is held.
func TestReadLetsGo(t *testing.T) {
	small := gridTestDataCut(t, 4096, gridTestSmall[0])
	for name, s := range map[string]*gridTestStand{
		"7 nodes and 12 leaves": gridTestSet(t, small, gridTestSlots(small, 12*4096, gridTestFrom(0, 12)...)),
		"1 node and 20 leaves":  gridTestLeaves(t, 20),
	} {
		s.blocks.judges = true
		s.blocks.setScript(&gridTestScript{k: 8})
		log := s.gives(t, name, gridTestRange{0, s.file.size})
		caller := 0
		for _, f := range log {
			if f.leaf() && f.goroutine == s.blocks.callerIs() {
				caller++
			}
		}
		if caller == 0 {
			t.Errorf("%s: the caller's goroutine fetched no leaf, so its last node was not judged (ADR 0064 §5, §13)", name)
		}
	}
}

// gridTestRoles are the two places of the first fault: the caller's goroutine,
// and a started one. All other fetches do rest.
func gridTestRoles(fault, rest gridTestAction) map[string]*gridTestScript {
	return map[string]*gridTestScript{
		"the caller's": {caller: fault, rest: rest},
		"a started":    {caller: rest, started: []gridTestAction{fault}, rest: rest},
	}
}

// TestReadOneFailure covers ADR 0064 §12 and §13, test 16: one leaf of 9 fails.
// The call returns that error, and never fetches the ninth leaf, also if the
// others return good bytes after their ctx has ended.
func TestReadOneFailure(t *testing.T) {
	fault := errors.New("the fault of the test")
	for others, rest := range map[string]gridTestAction{
		"the others return ctx.Err()":  gridTestWait,
		"the others return good bytes": gridTestAfter(gridTestGood),
	} {
		for role, script := range gridTestRoles(gridTestFail(fault), rest) {
			t.Run(role+" fetch fails, "+others, func(t *testing.T) {
				o, _ := gridTestNine(t, context.Background(), script, 8)
				if o.end != gridTestReturned || o.err != fault {
					t.Errorf("ReadAt %s with %v, want it to return %v itself (ADR 0064 §12)", o.end, o.err, fault)
				}
			})
		}
	}
	for role, script := range gridTestRoles(gridTestShort, gridTestWait) {
		t.Run(role+" leaf is too short", func(t *testing.T) {
			o, log := gridTestNine(t, context.Background(), script, 8)
			for _, f := range log {
				if f.leaf() && f.n == 4095 {
					gridTestWantMalformed(t, "a short leaf", o.err, f.ref, RuleLeaf)
					return
				}
			}
			t.Errorf("no fetch returned a short leaf, and ReadAt = %v (ADR 0064 §13, test 16)", o.err)
		})
	}
}

// gridTestWantUnnamed checks the error for the Goexit of a started goroutine: it
// matches no error that ADR 0064 §12 names.
func gridTestWantUnnamed(t *testing.T, o gridTestOutcome) {
	t.Helper()
	if o.end != gridTestReturned || o.err == nil {
		t.Errorf("ReadAt %s with %v, want it to return an error (ADR 0064 §12)", o.end, o.err)
		return
	}
	for _, named := range []error{
		ErrMalformed, seal.ErrNewer, ErrLayout, ErrTooLarge, ErrMismatch, ErrInvalid,
		block.ErrMissing, block.ErrDamaged, block.ErrInvalid, block.ErrChanged, block.ErrClosed,
		context.Canceled, context.DeadlineExceeded,
	} {
		if errors.Is(o.err, named) {
			t.Errorf("the error for a Goexit, %v, matches %v, want no match (ADR 0064 §12)", o.err, named)
		}
	}
	var m *MalformedError
	if errors.As(o.err, &m) {
		t.Errorf("the error for a Goexit is the *MalformedError %v, want another (ADR 0064 §12)", m)
	}
}

// gridTestWant checks how ReadAt ended. err and value are compared by ==.
func gridTestWant(t *testing.T, o, want gridTestOutcome) {
	t.Helper()
	if o != want {
		t.Errorf("ReadAt %s with the error %v and the value %v, want: %s, %v, %v (ADR 0064 §12)", o.end, o.err, o.value, want.end,
			want.err, want.value)
	}
}

// TestReadCanceled covers ADR 0064 §12 and §13, test 17: the caller's ctx ends
// while 8 fetches wait.
func TestReadCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o, _ := gridTestNine(t, ctx, &gridTestScript{full: cancel, caller: gridTestWait, rest: gridTestWait}, 8)
	gridTestWant(t, o, gridTestOutcome{end: gridTestReturned, err: context.Canceled})
}

// TestReadOneFault covers ADR 0064 §12 and §13, test 17: the layer closes, a
// fetch panics, and a fetch calls Goexit, in the caller's goroutine and in a
// started one.
func TestReadOneFault(t *testing.T) {
	closed := &block.Error{Op: "fetch", Err: block.ErrClosed}
	for role, script := range gridTestRoles(gridTestFail(closed), gridTestWait) {
		t.Run(role+" fetch finds the layer closed", func(t *testing.T) {
			o, _ := gridTestNine(t, context.Background(), script, 8)
			gridTestWant(t, o, gridTestOutcome{end: gridTestReturned, err: closed})
		})
	}

	// If the others return good bytes, only the record of the panic or the Goexit
	// stops their workers.
	value := &struct{ name string }{"the value of the test"}
	for others, rest := range map[string]gridTestAction{
		"the others return ctx.Err()":  gridTestWait,
		"the others return good bytes": gridTestAfter(gridTestGood),
	} {
		for role, script := range gridTestRoles(gridTestPanic(value), rest) {
			t.Run(role+" fetch panics, "+others, func(t *testing.T) {
				o, _ := gridTestNine(t, context.Background(), script, 8)
				gridTestWant(t, o, gridTestOutcome{end: gridTestPanicked, value: value})
			})
		}
		for role, script := range gridTestRoles(gridTestExit, rest) {
			t.Run(role+" fetch calls Goexit, "+others, func(t *testing.T) {
				o, _ := gridTestNine(t, context.Background(), script, 8)
				if script.started == nil {
					gridTestWant(t, o, gridTestOutcome{end: gridTestExited})
					return
				}
				gridTestWantUnnamed(t, o)
			})
		}
	}
}

// TestReadFaultOfTheFirstNode covers ADR 0064 §12 and §13, test 17: a panic and a
// Goexit in the fetch of a node, which the caller's goroutine makes.
func TestReadFaultOfTheFirstNode(t *testing.T) {
	value := &struct{ name string }{"the value of the test"}
	for _, tc := range []struct {
		name string
		node gridTestAction
		want gridTestOutcome
	}{
		{"it panics", gridTestPanic(value), gridTestOutcome{end: gridTestPanicked, value: value}},
		{"it calls Goexit", gridTestExit, gridTestOutcome{end: gridTestExited}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, log := gridTestNine(t, context.Background(), &gridTestScript{node: tc.node}, 0)
			gridTestWant(t, o, tc.want)
			if len(log) != 1 {
				t.Errorf("there were %d fetches, want 1 (ADR 0064 §12)", len(log))
			}
		})
	}
}

// TestReadTwoFaults covers ADR 0064 §12, Two faults in one call. The second fault
// comes after the end of the shared ctx, so it is never the first in time.
func TestReadTwoFaults(t *testing.T) {
	v1 := &struct{ name string }{"the first value"}
	v2 := &struct{ name string }{"the second value"}
	fault := errors.New("the fault of the test")
	for _, tc := range []struct {
		name    string
		caller  gridTestAction
		started []gridTestAction
		want    gridTestOutcome
	}{
		{"two started ones panic", gridTestWait, []gridTestAction{gridTestPanic(v1), gridTestAfter(gridTestPanic(v2))},
			gridTestOutcome{end: gridTestPanicked, value: v1}},
		{"an error, then a started one panics", gridTestWait, []gridTestAction{gridTestFail(fault), gridTestAfter(gridTestPanic(v2))},
			gridTestOutcome{end: gridTestPanicked, value: v2}},
		{"a Goexit, then a started one panics", gridTestWait, []gridTestAction{gridTestExit, gridTestAfter(gridTestPanic(v2))},
			gridTestOutcome{end: gridTestPanicked, value: v2}},
		{"a started one panics, then the caller's", gridTestAfter(gridTestPanic(v2)), []gridTestAction{gridTestPanic(v1)},
			gridTestOutcome{end: gridTestPanicked, value: v2}},
		{"a started one panics, then the caller's calls Goexit", gridTestAfter(gridTestExit), []gridTestAction{gridTestPanic(v1)},
			gridTestOutcome{end: gridTestExited}},
		{"an error of the caller's, then a started one calls Goexit", gridTestFail(fault),
			[]gridTestAction{gridTestAfter(gridTestExit)}, gridTestOutcome{end: gridTestReturned, err: fault}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := &gridTestScript{caller: tc.caller, started: tc.started, rest: gridTestWait}
			o, _ := gridTestNine(t, context.Background(), script, 8)
			gridTestWant(t, o, tc.want)
		})
	}
}

// TestReadAfterCtx covers ADR 0064 §12 and §13, test 17: ReadAt looks at ctx only
// through Fetch. If every Fetch succeeds, it returns nil and fills every P.
func TestReadAfterCtx(t *testing.T) {
	read := func(t *testing.T, ctx context.Context, script *gridTestScript) {
		t.Helper()
		s := gridTestLeaves(t, 9)
		if script != nil {
			script.k = 8
			s.blocks.setScript(script)
		}
		s.blocks.clear()
		b := gridTestBuffers(gridTestRange{0, s.file.size})
		o := gridTestRead(t, ctx, s.blocks, s.trees, s.root, b.parts)
		s.right(t, "a read with an ended ctx", o, b)
		if n := gridTestLeafFetches(s.blocks.fetches()); n != 9 {
			t.Errorf("there were %d leaf fetches, want all 9 (ADR 0064 §12)", n)
		}
	}
	t.Run("before the call", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		read(t, ctx, nil)
	})
	for _, role := range []string{"the caller's", "a started"} {
		t.Run("during "+role+" fetch", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			read(t, ctx, gridTestRoles(gridTestCall(cancel), gridTestAfter(gridTestGood))[role])
		})
	}
}

// TestReadDoesNotCancelEarly covers ADR 0064 §12: the shared ctx is cancelled
// only after a recorded fault, and not when a worker finds no leaf left. Of two
// leaves one is slow, and its fetch looks at its ctx while the other worker ends.
// The pause can only miss a fault: it never fails code that is right.
func TestReadDoesNotCancelEarly(t *testing.T) {
	slow := func(ctx context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
			return gridTestGood(ctx, b, r)
		}
	}
	for role, script := range gridTestRoles(slow, gridTestGood) {
		t.Run(role+" fetch is slow", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := gridTestLeaves(t, 2)
			script.k = 2
			s.blocks.setScript(script)
			s.blocks.clear()
			b := gridTestBuffers(gridTestRange{0, s.file.size})
			o := gridTestRead(t, ctx, s.blocks, s.trees, s.root, b.parts)
			s.right(t, "a read with one slow leaf", o, b)
		})
	}
}

// TestReadWithAnEndedCtx covers ADR 0064 §12: if Fetch looks at a ctx that has
// ended, its error is returned. A call that needs no block succeeds. The first
// fetch is given the caller's ctx or one made from it, also for a node, so it is
// the only one.
func TestReadWithAnEndedCtx(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for name, s := range gridTestShapes(t) {
		s.blocks.heeds = true
		s.blocks.clear()
		empty := gridTestBuffers(gridTestRange{1, 0})
		o := gridTestRead(t, ctx, s.blocks, s.trees, s.root, empty.parts)
		s.right(t, name+", an empty part", o, empty)

		s.blocks.clear()
		all := gridTestBuffers(gridTestRange{0, s.file.size})
		o = gridTestRead(t, ctx, s.blocks, s.trees, s.root, all.parts)
		if s.root.Name == (seal.Name{}) {
			s.right(t, name, o, all)
			continue
		}
		gridTestWant(t, o, gridTestOutcome{end: gridTestReturned, err: context.Canceled})
		if s.root.Depth > 0 {
			gridTestFetched(t, name, s.blocks, s.node(0), nil)
		} else {
			gridTestFetched(t, name, s.blocks, nil, s.leaf(0))
		}
	}
}

// TestReadTwice covers ADR 0064 §10: two calls on one Trees at the same time.
func TestReadTwice(t *testing.T) {
	c := gridTestDataCut(t, 4096, gridTestSmall[0])
	s := gridTestSet(t, c, gridTestSlots(c, 12*4096, gridTestFrom(0, 12)...))
	for range 10 {
		s.blocks.clear()
		var buffers [2]*gridTestBuffer
		var errs [2]error
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range buffers {
			buffers[i] = gridTestBuffers(gridTestRange{0, s.file.size})
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs[i] = s.trees.ReadAt(context.Background(), s.root, buffers[i].parts)
			}()
		}
		runtime.Gosched()
		close(start)
		wg.Wait()
		if n := s.blocks.named(); n != 0 {
			t.Errorf("two reads at once called Name %d times, want never (ADR 0064, The test surface)", n)
		}
		for i, b := range buffers {
			if errs[i] != nil {
				t.Errorf("read %d of two at once = %v, want nil (ADR 0064 §10)", i, errs[i])
				continue
			}
			b.right(t, "one of two reads at once", s.file)
		}
	}
}
