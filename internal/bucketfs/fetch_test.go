package bucketfs

// Tests of the permit of a read, §4 of ADR 0069: a read takes one only if it must fetch, and gives it back.

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"strata/internal/point"
	"strata/internal/vfs"
)

// testFetchWantPermits checks the calls of the two permit functions since the last forget, and forgets them.
func testFetchWantPermits(fs *testFS, when string, wantAsked []bool, wantReturned int) {
	fs.t.Helper()
	asked, returned := fs.permits.seen()
	fs.permits.forget()
	if !slices.Equal(asked, wantAsked) || returned != wantReturned {
		fs.t.Errorf("%s: TakePermit was called with bulk %v, and ReturnPermit %d times, want %v and %d (ADR 0069 §4)", when, asked, returned,
			wantAsked, wantReturned)
	}
}

// TestPermit_CachedNeedsNone covers ADR 0069 §4: a read whose blocks are cached needs neither a permit nor the
// store.
func TestPermit_CachedNeedsNone(t *testing.T) {
	fs := testErrorsOpen(t, nil, func(o *Options) { o.CacheBytes = 8 * testMiB })
	h := testErrorsHandle(testErrorsObject)
	if _, err := fs.getAttr(context.Background(), h); err != nil {
		t.Fatalf("the first GetAttr = %v, want nil (ADR 0069 §4)", err)
	}
	fs.permits.forget()
	if _, err := fs.getAttr(context.Background(), h); err != nil {
		t.Errorf("GetAttr of a cached record = %v, want nil (ADR 0069 §4)", err)
	}
	testFetchWantPermits(fs, "a cached record", nil, 0)

	fs.bucket.fail(testBlockKey, errors.New("503 Slow Down"))
	fs.permits.refuse(true)
	if _, err := fs.getAttr(context.Background(), h); err != nil {
		t.Errorf("GetAttr of a cached record = %v while the store is away and no permit is free, want nil (ADR 0069 §4)", err)
	}
	testFetchWantPermits(fs, "a cached record while the store is away", nil, 0)
}

// TestPermit_TakenOnceAndGivenBack covers ADR 0069 §4: a read that fetches takes one permit that is not bulk, for
// all its fetches, and gives it back also after an error.
func TestPermit_TakenOnceAndGivenBack(t *testing.T) {
	fs := testErrorsOpen(t, nil, nil)
	h := testErrorsHandle(testErrorsObject)
	fs.permits.forget()
	before := fs.bucket.gets(testBlockKey)
	if _, err := fs.GetAttr(context.Background(), h); err != nil {
		t.Errorf("GetAttr = %v, want nil (ADR 0069 §4)", err)
	}
	testFetchWantPermits(fs, "a read with fetches", []bool{false}, 1)
	if gets := fs.bucket.gets(testBlockKey) - before; gets < 2 {
		t.Errorf("GetAttr sent %d reads, and the test needs 2 or more for one permit", gets)
	}

	fs.bucket.fail(testBlockKey, errors.New("503 Slow Down"))
	if _, err := fs.GetAttr(context.Background(), h); err != vfs.ErrJukebox {
		t.Errorf("GetAttr while the store is away = %v, want ErrJukebox (ADR 0069 §5)", err)
	}
	testFetchWantPermits(fs, "a read whose fetch fails", []bool{false}, 1)
}

// testFetchBegun starts a GetAttr that gets no permit, and returns when it waits for one.
func testFetchBegun(fs *testFS, ctx context.Context) <-chan error {
	fs.t.Helper()
	fs.permits.refuse(true)
	fs.permits.forget()
	timers := fs.clock.timersOf(time.Second)
	done := make(chan error, 1)
	go func() {
		_, err := fs.GetAttr(ctx, testErrorsHandle(testErrorsObject))
		done <- err
	}()
	testUntil(fs.t, "GetAttr waits for a permit, with a timer of 1 s", func() bool {
		asked, _ := fs.permits.seen()
		return len(asked) == 1 && fs.clock.timersOf(time.Second) > timers
	})
	select {
	case err := <-done:
		fs.t.Fatalf("GetAttr = %v before it has a permit, want it to wait for 1 s on the clock (ADR 0069 §4)", err)
	case <-time.After(testPause):
	}
	return done
}

// TestPermit_WaitsOneSecond covers ADR 0069 §4: after 1 s without a permit the client is told to ask again.
func TestPermit_WaitsOneSecond(t *testing.T) {
	fs := testErrorsOpen(t, nil, nil)
	before := fs.bucket.gets(testBlockKey)
	done := testFetchBegun(fs, context.Background())
	fs.clock.set(time.Second)
	if err := testGet(t, "GetAttr returns after 1 s without a permit", done); err != vfs.ErrJukebox {
		t.Errorf("GetAttr without a permit = %v, want ErrJukebox (ADR 0069 §4)", err)
	}
	testFetchWantPermits(fs, "a read that got no permit", []bool{false}, 0)
	if gets := fs.bucket.gets(testBlockKey) - before; gets != 0 {
		t.Errorf("a read without a permit sent %d reads, want none (ADR 0069 §4)", gets)
	}
}

// TestPermit_EndsWithTheCaller covers ADR 0069 §4: the wait for a permit ends with the ctx of the caller.
func TestPermit_EndsWithTheCaller(t *testing.T) {
	fs := testErrorsOpen(t, nil, nil)
	before := fs.bucket.gets(testBlockKey)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := testFetchBegun(fs, ctx)
	cancel()
	if err := testGet(t, "GetAttr returns after the end of its ctx", done); err != vfs.ErrJukebox {
		t.Errorf("GetAttr of a caller that has ended = %v, want ErrJukebox (ADR 0069 §4)", err)
	}
	testFetchWantPermits(fs, "a read whose caller has ended", []bool{false}, 0)
	if gets := fs.bucket.gets(testBlockKey) - before; gets != 0 {
		t.Errorf("a read without a permit sent %d reads, want none (ADR 0069 §4)", gets)
	}
}

// TestPermit_OfAChange covers ADR 0068 §8 and §13: Enter takes the permit of a change from the Options too, and it is
// a bulk one for a bulk call alone.
func TestPermit_OfAChange(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	for _, call := range []point.Call{{}, {Bulk: true, Room: 1}} {
		fs.permits.forget()
		ctx, cancel := context.WithTimeout(context.Background(), testLimit)
		pass, err := fs.points.Enter(ctx, call)
		if err != nil {
			cancel()
			t.Fatalf("Enter with %+v = %v, want nil (ADR 0068 §13)", call, err)
		}
		pass.End()
		cancel()
		if asked, _ := fs.permits.seen(); !slices.Equal(asked, []bool{call.Bulk}) {
			t.Errorf("Enter with %+v called TakePermit with bulk %v, want one call with %v (ADR 0068 §8)", call, asked, call.Bulk)
		}
	}
}

// TestPermit_NoneWithoutFunctions covers ADR 0069 §4: a mount without permit functions reads all the same.
func TestPermit_NoneWithoutFunctions(t *testing.T) {
	fs := testErrorsOpen(t, nil, func(o *Options) { o.TakePermit, o.ReturnPermit = nil, nil })
	if _, err := fs.GetAttr(context.Background(), testErrorsHandle(testErrorsObject)); err != nil {
		t.Errorf("GetAttr = %v without permit functions, want nil (ADR 0069 §4)", err)
	}
}
