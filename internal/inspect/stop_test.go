package inspect_test

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/inspect"
	"strata/internal/seal"
	"strata/internal/tree"
)

var allSteps = []inspect.Step{inspect.StepRecords, inspect.StepNames, inspect.StepFiles, inspect.StepList, inspect.StepLook,
	inspect.StepPaths}

// wantGoroutines waits until there are no more goroutines than before.
func wantGoroutines(t *testing.T, what string, before int) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			t.Errorf("%s: %d goroutines, and %d before: Check left some (ADR 0070 §3)", what, runtime.NumGoroutine(), before)
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// stoppable is a filesystem with a chunk that is gone, so that every step runs.
func stoppable(t *testing.T) *bucket {
	t.Helper()
	b := plainBucket(t, buildRich)
	b.lose(b.view().chunk(richChunks, 1).key())
	return b
}

// TestStopByContext is the part of test 10 of ADR 0070 §11 for an end of ctx. It and the four after it count
// goroutines, so they are not parallel: every parallel test of the package waits until they have ended.
func TestStopByContext(t *testing.T) {
	b := stoppable(t)
	f := b.open()
	for _, step := range allSteps {
		for _, isHanging := range []bool{false, true} {
			what := fmt.Sprintf("in %q, while a request hangs: %v", step, isHanging)
			before := runtime.NumGoroutine()
			ctx, cancel := context.WithCancel(context.Background())
			var isIn, hung atomic.Bool
			b.hook(func(ctx context.Context, _ request) error {
				if !isHanging || !isIn.Load() {
					return nil
				}
				// The request answers only once ctx has ended.
				hung.Store(true)
				cancel()
				<-ctx.Done()
				return ctx.Err()
			})
			hasBegun := false
			out := run(t, ctx, f, inspect.CheckOptions{Progress: atBegin(step, func() {
				hasBegun = true
				isIn.Store(true)
				if !isHanging {
					cancel()
				}
			})}, nil)
			cancel()
			if !hasBegun || isHanging && !hung.Load() {
				t.Errorf("%s: the step began: %v, a request hung: %v, and the test needs it", what, hasBegun, hung.Load())
			}
			if !errors.Is(out.err, context.Canceled) {
				t.Errorf("%s: Check = %v, want context.Canceled (ADR 0070 §6)", what, out.err)
			}
			// Suspected places that are not settled give no finding, and nothing is unchecked. The chunk itself is
			// reported before StepPaths.
			for _, found := range out.findings {
				if step != inspect.StepPaths || found.Kind != inspect.KindMissing {
					t.Errorf("%s: there is the finding %+v, want none (ADR 0070 §6)", what, found)
				}
			}
			wantGoroutines(t, what, before)
		}
	}
	b.hook(nil)
}

// stopsByFinding has a filesystem with a first finding in each step that can have one.
var stopsByFinding = []struct {
	name   string
	build  func(*stock)
	damage func(*bucket)
	kind   inspect.Kind
}{
	{"read objects", buildRich, func(b *bucket) { b.lose(b.view().inodeBlock(1).key()) }, inspect.KindMissing},
	{"read names", buildRich, func(b *bucket) { b.lose(b.view().leaf(richSub, 0).key()) }, inspect.KindMissing},
	{"the counts", func(s *stock) {
		s.putFile(2, tree.Root{}, 3)
		s.root(file("name", 2))
	}, func(*bucket) {}, inspect.KindLinks},
	{"read files", buildRich, func(b *bucket) { b.lose(b.view().node(richChunks).key()) }, inspect.KindMissing},
	{"look at chunks", buildRich, func(b *bucket) { b.lose(b.view().chunk(richChunks, 1).key()) }, inspect.KindMissing},
	{"find paths", buildRich, func(b *bucket) { b.lose(b.view().chunk(richChunks, 1).key()) }, inspect.KindPath},
}

// TestStopByReport is the part of test 10 of ADR 0070 §11 for an error of report.
func TestStopByReport(t *testing.T) {
	errReport := errors.New("the report of this test fails")
	for _, c := range stopsByFinding {
		b := plainBucket(t, c.build)
		c.damage(b)
		f := b.open()
		before := runtime.NumGoroutine()
		hasFailed, later := false, 0
		out := run(t, context.Background(), f, inspect.CheckOptions{}, func(found inspect.Finding) error {
			if hasFailed {
				later++
			}
			if found.Kind != c.kind {
				return nil
			}
			hasFailed = true
			return errReport
		})
		if !hasFailed {
			t.Errorf("%s: there is no finding %q among %+v, and the test needs it", c.name, c.kind, out.findings)
		}
		if out.err != errReport {
			t.Errorf("%s: Check = %v, want the error of report as it is (ADR 0070 §3)", c.name, out.err)
		}
		if later != 0 {
			t.Errorf("%s: report was called %d times after its error, want never", c.name, later)
		}
		wantGoroutines(t, c.name, before)
	}
}

// panicOf is what comes out of Check as a panic, or nil.
func panicOf(t *testing.T, f *inspect.Filesystem, o inspect.CheckOptions, report func(inspect.Finding) error) any {
	t.Helper()
	o.MaxNames = smallNames
	caught := make(chan any, 1)
	go func() {
		defer func() { caught <- recover() }()
		_, err := f.Check(context.Background(), o, report)
		t.Errorf("Check returned %v, want a panic (ADR 0070 §3)", err)
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case value := <-caught:
		return value
	case <-timer.C:
		t.Fatalf("Check did not end in %v after a panic (ADR 0070 §3)", limit)
		return nil
	}
}

// TestStopWhileARequestHangs is the part of test 10 of ADR 0070 §11 in which report fails or panics while a request of
// another worker hangs. Only the end of its context ends that request.
func TestStopWhileARequestHangs(t *testing.T) {
	const thrown = "the panic of this test"
	errReport := errors.New("the report of this test fails")
	for _, isPanic := range []bool{false, true} {
		what := fmt.Sprintf("with a panic %v", isPanic)
		b := plainBucket(t, func(s *stock) {
			root := s.tree(content(1, 5000))
			root.Name = s.patchBlock(seal.KindIndirect, root.Name, offReserved, 1)
			s.putFile(2, root, 1)
			s.putFile(3, s.tree(content(2, 5000)), 1)
			s.root(file("malformed", 2), file("hanging", 3))
		})
		node := b.view().node(3).key()
		f := b.open()
		before := runtime.NumGoroutine()
		hanging := make(chan struct{})
		var once sync.Once
		b.hook(func(ctx context.Context, r request) error {
			if r.key != node {
				return nil
			}
			once.Do(func() { close(hanging) })
			<-ctx.Done()
			return ctx.Err()
		})
		report := func(inspect.Finding) error {
			select {
			case <-hanging:
			case <-time.After(limit):
				t.Errorf("%s: no request hangs, and the test needs one", what)
			}
			if isPanic {
				panic(thrown)
			}
			return errReport
		}
		if isPanic {
			if got := panicOf(t, f, inspect.CheckOptions{}, report); got != thrown {
				t.Errorf("a panic of report gives %v, want it to come out of Check (ADR 0070 §3)", got)
			}
		} else if out := run(t, context.Background(), f, inspect.CheckOptions{}, report); out.err != errReport {
			t.Errorf("Check = %v, want the error of report as it is (ADR 0070 §3)", out.err)
		}
		wantGoroutines(t, what, before)
	}
}

// TestStopWhileASettlementHangs has a batch of 1,024 suspected places that is settled in the middle of StepFiles, while
// another worker waits for a malformed node. Once a request of the settlement hangs, the node is answered, and report
// fails for it (ADR 0070 §6).
//
// The requests of a settlement that hang can take every place for a fetch. So the malformed node must have its place
// before: the node of the long file is answered only after the malformed one was asked for, and no chunk is asked for
// earlier. To hold the chunks themselves could take every place too.
func TestStopWhileASettlementHangs(t *testing.T) {
	errReport := errors.New("the report of this test fails")
	for _, isRefresh := range []bool{true, false} {
		what := fmt.Sprintf("in Refresh %v", isRefresh)
		b := plainBucket(t, buildMalformedAndLong(1100))
		v := b.view()
		malformed, longNode := refOf(seal.KindIndirect, v.record(2).Tree.Name).Key(), v.node(3).key()
		_, chunks := v.file(3)
		for _, p := range chunks {
			b.lose(p.key())
		}
		f := b.open()
		before := runtime.NumGoroutine()
		hanging, hasBegun := make(chan struct{}), make(chan struct{})
		var once, onceBegun sync.Once
		var mu sync.Mutex
		asked := map[string]int{}
		b.hook(func(ctx context.Context, r request) error {
			if r.key == longNode {
				select {
				case <-hasBegun:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(limit / 4):
					t.Errorf("%s: the malformed node was not asked for while the node of the long file waited, and the test needs it", what)
					return nil
				}
			}
			if r.key == malformed {
				onceBegun.Do(func() { close(hasBegun) })
				// Until this answer the step cannot end, so a settlement can only be that of a full batch.
				select {
				case <-hanging:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(limit / 4):
					t.Errorf("%s: no request of a settlement hangs, and the test needs one", what)
					return nil
				}
			}
			mu.Lock()
			asked[r.key]++
			// A chunk that is not found is fetched again only when it is settled.
			isSecondLook := strings.HasPrefix(r.key, "b/") && asked[r.key] > 1
			mu.Unlock()
			if isRefresh && r.key != fsinfoKey || !isRefresh && !isSecondLook {
				return nil
			}
			once.Do(func() { close(hanging) })
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(limit / 4):
				t.Errorf("%s: the context of %v did not end after report failed (ADR 0070 §6)", what, r)
				return errStore
			}
		})
		calls := 0
		out := run(t, context.Background(), f, inspect.CheckOptions{Contents: true}, func(found inspect.Finding) error {
			calls++
			if calls == 1 && found.Kind != inspect.KindMalformed {
				t.Errorf("%s: the first finding is %+v, and the test needs the malformed node", what, found)
			}
			return errReport
		})
		if out.err != errReport {
			t.Errorf("%s: Check = %v, want the error of report as it is (ADR 0070 §6)", what, out.err)
		}
		if calls != 1 {
			t.Errorf("%s: report was called %d times, want never again after its error (ADR 0070 §3)", what, calls)
		}
		wantGoroutines(t, what, before)
	}
}

// TestStopByPanic is the part of test 10 of ADR 0070 §11 for a panic of report and of Progress.
func TestStopByPanic(t *testing.T) {
	const thrown = "the panic of this test"
	b := stoppable(t)
	f := b.open()
	for _, step := range allSteps {
		before := runtime.NumGoroutine()
		o := inspect.CheckOptions{Progress: atBegin(step, func() { panic(thrown) })}
		if got := panicOf(t, f, o, func(inspect.Finding) error { return nil }); got != thrown {
			t.Errorf("a panic of Progress in %q gives %v, want it to come out of Check (ADR 0070 §3)", step, got)
		}
		wantGoroutines(t, fmt.Sprintf("a panic of Progress in %q", step), before)
	}
	for _, c := range stopsByFinding {
		b := plainBucket(t, c.build)
		c.damage(b)
		f := b.open()
		before := runtime.NumGoroutine()
		got := panicOf(t, f, inspect.CheckOptions{}, func(found inspect.Finding) error {
			if found.Kind == c.kind {
				panic(thrown)
			}
			return nil
		})
		if got != thrown {
			t.Errorf("a panic of report in %q gives %v, want it to come out of Check (ADR 0070 §3)", c.name, got)
		}
		wantGoroutines(t, "a panic of report in "+c.name, before)
	}
}
