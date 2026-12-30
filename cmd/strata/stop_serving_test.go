package main

// Clean-room tests for ADR 0033, "A clean shutdown answers no call after its
// final commit"
// (docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md),
// the cmd/strata block of §10, R1 to R4, written from §3 and §6 without
// reading the implementation, and as
// docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md
// section 19 changed them: stopServing waits for no committer, since Close ends
// the driver of the points itself.
//
// Covered:
//   - R1: TestDrainTimeoutIsTenSeconds.
//   - R2: TestStopServingCancelsThenShutsDown.
//   - R3: TestStopServingBoundsShutdownsContext.
//   - R4: TestStopServingResult.
//
// Not covered: that stopServing logs nothing (§6), since it is given no
// logger. The order of the whole stop is in mount_run_test.go.
//
// Safety (§10): every wait is bounded at rsBound, 5 s, or less; every
// stopServing runs in its own goroutine, which recovers a panic; nothing here
// is parallel.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

// rsBound is the longest any one wait in this file lasts (ADR 0033 §10,
// Safety).
const rsBound = 5 * time.Second

// rsResult is what one stopServing returned, and when.
type rsResult struct {
	err      error
	at       time.Time
	panicked bool
}

// rsRun runs stopServing in its own goroutine and waits for it under rsBound.
func rsRun(t *testing.T, cancel func(), shutdown func(context.Context) error, bound time.Duration) rsResult {
	t.Helper()
	ch := make(chan rsResult, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				ch <- rsResult{err: fmt.Errorf("stopServing panicked: %v", r), at: time.Now(), panicked: true}
			}
		}()
		err := stopServing(cancel, shutdown, bound)
		ch <- rsResult{err: err, at: time.Now()}
	}()
	select {
	case r := <-ch:
		if r.panicked {
			t.Fatalf("%v", r.err)
		}
		return r
	case <-time.After(rsBound):
		t.Fatalf("stopServing has not returned within %v (bound %v)", rsBound, bound)
		return rsResult{}
	}
}

// TestDrainTimeoutIsTenSeconds is ADR 0033 §10, R1: the drain's bound is a
// constant of 10 s, by the owner's decision (§2, §6).
func TestDrainTimeoutIsTenSeconds(t *testing.T) {
	if drainTimeout != 10*time.Second {
		t.Errorf("drainTimeout = %v, want 10s (ADR 0033 §2, §6; §10, R1)", drainTimeout)
	}
}

// TestStopServingCancelsThenShutsDown is ADR 0033 §10, R2 (§3 steps 1 and 2,
// §6): stopServing calls cancel once, then shutdown once, and nothing else.
func TestStopServingCancelsThenShutsDown(t *testing.T) {
	var mu sync.Mutex
	var events []string
	add := func(what string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, what)
	}

	r := rsRun(t, func() { add("cancel") }, func(context.Context) error {
		add("shutdown")
		return nil
	}, rsBound)

	mu.Lock()
	got := slices.Clone(events)
	mu.Unlock()
	if want := []string{"cancel", "shutdown"}; !slices.Equal(got, want) {
		t.Errorf("stopServing made the calls %q, want %q: cancel once, before anything else, then shutdown once "+
			"(ADR 0033 §6; §10, R2)", got, want)
	}
	if r.err != nil {
		t.Errorf("stopServing = %v, want nil: shutdown returned nil (ADR 0033 §6; §10, R2)", r.err)
	}
}

// TestStopServingBoundsShutdownsContext is ADR 0033 §10, R3 (§6): shutdown
// runs under context.WithTimeout(context.Background(), bound), live when
// shutdown is entered, with its deadline bound after the call began, and
// cancelled once stopServing has returned.
func TestStopServingBoundsShutdownsContext(t *testing.T) {
	const bound = 5 * time.Second

	var gotCtx context.Context
	var errOnEntry error
	shutdown := func(ctx context.Context) error {
		gotCtx = ctx
		errOnEntry = ctx.Err()
		return nil
	}

	t0 := time.Now()
	r := rsRun(t, func() {}, shutdown, bound)
	t1 := r.at

	if gotCtx == nil {
		t.Fatalf("stopServing never called shutdown, want it called once (ADR 0033 §6; §10, R3)")
	}
	if errOnEntry != nil {
		t.Errorf("shutdown's context was done on entry (%v), want it live (ADR 0033 §6; §10, R3)", errOnEntry)
	}
	dl, ok := gotCtx.Deadline()
	if !ok {
		t.Errorf("shutdown's context has no deadline, want one bound (%v) after the call (ADR 0033 §6; §10, R3)",
			bound)
	} else if dl.Before(t0.Add(bound)) || dl.After(t1.Add(bound)) {
		t.Errorf("shutdown's context's deadline is %v, want it in [%v, %v], the bound (%v) after the moments "+
			"just before and just after the call (ADR 0033 §6; §10, R3)", dl, t0.Add(bound), t1.Add(bound), bound)
	}
	if gotCtx.Err() == nil {
		t.Errorf("shutdown's context is not done after stopServing returned, want it cancelled before " +
			"stopServing returns (ADR 0033 §6; §10, R3)")
	}
}

// TestStopServingResult is ADR 0033 §10, R4 (§6), as ADR 0069 section 19 has it:
// the result is the error of shutdown as it is, and nothing around it, also if
// shutdown took the whole bound.
func TestStopServingResult(t *testing.T) {
	const ref = "ADR 0033 §6; §10, R4; ADR 0069 section 19"

	t.Run("shutdown fails", func(t *testing.T) {
		errE := errors.New("ADR 0033 R4: shutdown's own error")
		if r := rsRun(t, func() {}, func(context.Context) error { return errE }, rsBound); r.err != errE {
			t.Errorf("stopServing, when shutdown returned E, = %v, want E itself (%s)", r.err, ref)
		}
	})

	t.Run("shutdown takes the whole bound", func(t *testing.T) {
		const bound = 100 * time.Millisecond
		start := time.Now()
		r := rsRun(t, func() {}, func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}, bound)
		if r.err != context.DeadlineExceeded {
			t.Errorf("stopServing, when shutdown returned the error of its context, = %v, want context.DeadlineExceeded itself (%s)", r.err, ref)
		}
		if took := r.at.Sub(start); took < bound {
			t.Errorf("stopServing returned after %v, want no sooner than the bound, %v, which ends shutdown's context (%s)", took, bound, ref)
		}
	})
}
