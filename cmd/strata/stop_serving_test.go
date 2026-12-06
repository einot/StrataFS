package main

// Clean-room tests for ADR 0033, "A clean shutdown answers no call after its
// final commit"
// (docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md),
// the cmd/strata block of §10, R1 to R4, written from §3 and §6 without
// reading the implementation. C1 to C4 (ADR 0016 §4) stand unchanged where
// they are.
//
// Covered:
//   - R1: TestDrainTimeoutIsTenSeconds.
//   - R2: TestStopServingCancelsThenShutsDownThenWaits.
//   - R3: TestStopServingBoundsShutdownsContext.
//   - R4: TestStopServingResult.
//
// Not covered: that stopServing logs nothing (§6), since it is given no
// logger, and run's order (§10, "What only review can show").
//
// Safety (§10): every wait is bounded at rsBound, 5 s, or less; every
// stopServing runs in its own goroutine, which recovers a panic; nothing here
// is parallel.

import (
	"context"
	"errors"
	"fmt"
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
func rsRun(t *testing.T, cancel func(), shutdown func(context.Context) error, ran <-chan struct{},
	bound time.Duration) rsResult {
	t.Helper()
	ch := make(chan rsResult, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				ch <- rsResult{err: fmt.Errorf("stopServing panicked: %v", r), at: time.Now(), panicked: true}
			}
		}()
		err := stopServing(cancel, shutdown, ran, bound)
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

// TestStopServingCancelsThenShutsDownThenWaits is ADR 0033 §10, R2 (§3 steps
// 1 to 3, §6): stopServing calls cancel once, then shutdown once, and nothing
// else, and does not return before ran is closed; ran closes 100 ms after
// shutdown returns, well inside a 5 s bound, so it returns nil.
func TestStopServingCancelsThenShutsDownThenWaits(t *testing.T) {
	var mu sync.Mutex
	var events []string
	var closedAt time.Time
	ran := make(chan struct{})

	cancel := func() {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, "cancel")
	}
	shutdown := func(context.Context) error {
		mu.Lock()
		events = append(events, "shutdown")
		mu.Unlock()
		go func() {
			time.Sleep(100 * time.Millisecond)
			mu.Lock()
			closedAt = time.Now()
			mu.Unlock()
			close(ran)
		}()
		return nil
	}

	r := rsRun(t, cancel, shutdown, ran, 5*time.Second)

	mu.Lock()
	got := append([]string(nil), events...)
	closed := closedAt
	mu.Unlock()

	want := []string{"cancel", "shutdown"}
	same := len(got) == len(want)
	for i := 0; same && i < len(want); i++ {
		same = got[i] == want[i]
	}
	if !same {
		t.Errorf("stopServing made the calls %q, want %q: cancel once, before anything else, then shutdown once "+
			"(ADR 0033 §6; §10, R2)", got, want)
	}
	if closed.IsZero() || r.at.Before(closed) {
		t.Errorf("stopServing returned before ran was closed (ran closed at %v, stopServing returned at %v), "+
			"want it to wait for ran: run waits for Run to return before the final commit (ADR 0033 §3 step 3, "+
			"§6; §10, R2)", closed, r.at)
	}
	if r.err != nil {
		t.Errorf("stopServing = %v, want nil: shutdown returned nil and ran closed in time (ADR 0033 §6; §10, R2)",
			r.err)
	}
}

// TestStopServingBoundsShutdownsContext is ADR 0033 §10, R3 (§6): shutdown
// runs under context.WithTimeout(context.Background(), bound), live when
// shutdown is entered, with its deadline bound after the call began, and
// cancelled once stopServing has returned.
func TestStopServingBoundsShutdownsContext(t *testing.T) {
	const bound = 5 * time.Second
	ran := make(chan struct{})
	close(ran)

	var gotCtx context.Context
	var errOnEntry error
	shutdown := func(ctx context.Context) error {
		gotCtx = ctx
		errOnEntry = ctx.Err()
		return nil
	}

	t0 := time.Now()
	r := rsRun(t, func() {}, shutdown, ran, bound)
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

// TestStopServingResult is ADR 0033 §10, R4 (§6): the result is
// errors.Join(shutdownErr, waitErr), where waitErr is nil if ran closed in
// time and otherwise wraps the context's error.
func TestStopServingResult(t *testing.T) {
	errE := errors.New("ADR 0033 R4: shutdown's own error")

	t.Run("shutdown fails, ran closes", func(t *testing.T) {
		ran := make(chan struct{})
		close(ran)
		r := rsRun(t, func() {}, func(context.Context) error { return errE }, ran, rsBound)
		if !errors.Is(r.err, errE) {
			t.Errorf("stopServing, when shutdown returned E and ran closed, = %v, want an error errors.Is "+
				"matches to E (ADR 0033 §6; §10, R4)", r.err)
		}
	})

	t.Run("shutdown succeeds, ran never closes", func(t *testing.T) {
		ran := make(chan struct{})
		const bound = 100 * time.Millisecond
		start := time.Now()
		r := rsRun(t, func() {}, func(context.Context) error { return nil }, ran, bound)
		took := r.at.Sub(start)
		if r.err == nil {
			t.Errorf("stopServing, when ran never closed within the bound, = nil, want an error (ADR 0033 §6; " +
				"§10, R4)")
		}
		if !errors.Is(r.err, context.DeadlineExceeded) {
			t.Errorf("stopServing, when ran never closed within the bound, = %v, want an error errors.Is "+
				"matches to context.DeadlineExceeded: waitErr wraps the context's error (ADR 0033 §6; §10, R4)",
				r.err)
		}
		if took < bound {
			t.Errorf("stopServing returned after %v, want no sooner than the bound, %v (ADR 0033 §6; §10, R4)",
				took, bound)
		}
		if took > 2*time.Second {
			t.Errorf("stopServing returned after %v with a bound of %v, want within 2 s (ADR 0033 §6; §10, R4)",
				took, bound)
		}
	})

	t.Run("shutdown fails, ran never closes", func(t *testing.T) {
		ran := make(chan struct{})
		r := rsRun(t, func() {}, func(context.Context) error { return errE }, ran, 100*time.Millisecond)
		if !errors.Is(r.err, errE) {
			t.Errorf("stopServing, when shutdown returned E and ran never closed, = %v, want an error errors.Is "+
				"matches to E (ADR 0033 §6; §10, R4)", r.err)
		}
		if !errors.Is(r.err, context.DeadlineExceeded) {
			t.Errorf("stopServing, when shutdown returned E and ran never closed, = %v, want an error errors.Is "+
				"matches to context.DeadlineExceeded too (ADR 0033 §6; §10, R4)", r.err)
		}
	})
}
