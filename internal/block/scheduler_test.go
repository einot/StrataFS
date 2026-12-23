package block

// Clean-room tests for the scheduler. They are written from ADR 0063 §9, §12, §15, §16 and
// §19, without reading the code.
//
// Of the properties of ADR 0063 §15, this file covers these, with a run of the test's own in
// place of a GET:
//   - 23, 24 and 26 to 32: the number of runs, who waits, and what each caller gets;
//   - 33: a fetch succeeds while every upload slot is held;
//   - 34: a run that panics, and one that calls runtime.Goexit;
//   - 45 and 46, the scheduler's part: which flights end, what each call gets, and that no
//     goroutine is left.
//
// layer_flight_test.go shows these again through Fetch and Prefetch. layer_store_test.go shows
// 33 through the Layer, and layer_join_test.go shows 45 and 46 for a Store. Property 25 is in
// flight_test.go.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/seal"
)

const (
	// schedTestWait bounds every wait of these tests.
	schedTestWait = 10 * time.Second
	// schedTestLen is the length of a block that a run returns.
	schedTestLen = 100
)

// schedTestRun is the code of a flight. It waits until the test releases it.
type schedTestRun struct {
	ref  Ref
	need int64

	ignoresCtx bool   // it waits for the release only
	end        func() // called after the release, if it is not nil
	err        error  // returned instead of the block, if it is not nil
	spare      bool   // the block has spare capacity

	entered chan context.Context
	gate    chan struct{}
	once    sync.Once
	runs    atomic.Int32
}

func (r *schedTestRun) run(ctx context.Context) ([]byte, error) {
	r.runs.Add(1)
	select {
	case r.entered <- ctx:
	default:
	}
	if r.ignoresCtx {
		<-r.gate
	} else {
		select {
		case <-r.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if r.end != nil {
		r.end()
	}
	if r.err != nil {
		return nil, r.err
	}
	data := plaintext(r.ref, schedTestLen)
	if r.spare {
		data = spareCopy(data)
	}
	return data, nil
}

func (r *schedTestRun) release() {
	r.once.Do(func() { close(r.gate) })
}

// schedTestFetch is one call of fetch. Its results may be read once done is closed.
type schedTestFetch struct {
	done    chan struct{}
	ref     Ref
	data    []byte
	outcome fetchOutcome
	err     error
}

// schedTestUpload is one call of acquire. Its results may be read once done is closed.
type schedTestUpload struct {
	done    chan struct{}
	ctx     context.Context
	release func()
	err     error
}

// schedTest is a scheduler, with everything that must end when the test does.
type schedTest struct {
	t     *testing.T
	s     *scheduler
	cache *cache
	ctx   context.Context

	// log is what the scheduler logs. At the end of the test, a record of level Error
	// fails it, unless its message is expected.
	log      *schedTestLog
	expected string

	calls    sync.WaitGroup
	mu       sync.Mutex
	runs     []*schedTestRun
	releases []func()
}

// newSchedTest returns a scheduler with 4 fetches, or as change makes it. Its cleanup
// releases every run and upload, ends every call, closes the scheduler, and then looks for
// errors in the log.
func newSchedTest(t *testing.T, change func(c *schedulerConfig)) *schedTest {
	t.Helper()
	log := &schedTestLog{}
	config := schedulerConfig{
		Cache:             newCache(1 << 20),
		Log:               slog.New(&schedTestHandler{log: log}),
		Fetches:           4,
		FetchBytes:        100,
		WaitingPrefetches: 256,
		Uploads:           2,
		UploadBytes:       100,
	}
	if change != nil {
		change(&config)
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &schedTest{t: t, s: newScheduler(config), cache: config.Cache, ctx: ctx, log: log}
	t.Cleanup(func() {
		h.mu.Lock()
		for _, r := range h.runs {
			r.release()
		}
		h.mu.Unlock()
		cancel()
		if !schedTestEnds(schedTestDone(h.calls.Wait)) {
			t.Error("ADR 0063 §9: a call did not return after its context had ended")
		}
		h.mu.Lock()
		for _, release := range h.releases {
			release()
		}
		h.mu.Unlock()
		if !schedTestEnds(schedTestDone(h.s.close)) {
			t.Error("ADR 0063 §12: close did not return after every run and upload had ended")
		}
		log.mu.Lock()
		defer log.mu.Unlock()
		for _, record := range log.records {
			if record.level >= slog.LevelError && record.message != h.expected {
				t.Errorf("ADR 0063 §9, §19: the scheduler logged an error that the test did not expect: %s", record.text)
			}
		}
	})
	return h
}

// schedTestFetches is a change of the configuration that sets Fetches only.
func schedTestFetches(n int) func(c *schedulerConfig) {
	return func(c *schedulerConfig) { c.Fetches = n }
}

// schedTestDone calls f in a goroutine, and returns a channel that closes when f returns.
func schedTestDone(f func()) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	return done
}

func schedTestEnds(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	case <-time.After(schedTestWait):
		return false
	}
}

// schedTestAtOnce calls every f at the same time, and waits for all.
func schedTestAtOnce(fs ...func()) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, f := range fs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			f()
		}()
	}
	close(start)
	wg.Wait()
}

// held returns a run of need 2 that waits for its release.
func (h *schedTest) held(r Ref) *schedTestRun {
	run := &schedTestRun{ref: r, need: 2, entered: make(chan context.Context, 16), gate: make(chan struct{})}
	h.mu.Lock()
	h.runs = append(h.runs, run)
	h.mu.Unlock()
	return run
}

// open returns a run of need 2 that does not wait.
func (h *schedTest) open(r Ref) *schedTestRun {
	run := h.held(r)
	run.release()
	return run
}

// ended returns a context that has ended.
func (h *schedTest) ended() context.Context {
	ctx, cancel := context.WithCancel(h.ctx)
	cancel()
	return ctx
}

// within waits for done. what names the section and what should happen.
func (h *schedTest) within(done <-chan struct{}, what string) {
	h.t.Helper()
	if !schedTestEnds(done) {
		fetches, uploads := h.s.counts()
		h.t.Fatalf("ADR 0063 %s: it did not happen in %v; fetches %+v, uploads %+v", what, schedTestWait, fetches, uploads)
	}
}

// until polls ok.
func (h *schedTest) until(what string, ok func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(schedTestWait)
	for !ok() {
		if time.Now().After(deadline) {
			fetches, uploads := h.s.counts()
			h.t.Fatalf("ADR 0063 %s: it did not happen in %v; fetches %+v, uploads %+v", what, schedTestWait, fetches, uploads)
		}
		time.Sleep(100 * time.Microsecond)
	}
}

func (h *schedTest) untilFetches(what string, ok func(c poolCounts) bool) {
	h.t.Helper()
	h.until(what, func() bool {
		fetches, _ := h.s.counts()
		return ok(fetches)
	})
}

func (h *schedTest) untilUploads(what string, ok func(c poolCounts) bool) {
	h.t.Helper()
	h.until(what, func() bool {
		_, uploads := h.s.counts()
		return ok(uploads)
	})
}

func (h *schedTest) fetchCounts() poolCounts {
	fetches, _ := h.s.counts()
	return fetches
}

func (h *schedTest) uploadCounts() poolCounts {
	_, uploads := h.s.counts()
	return uploads
}

// started waits until run runs, and returns the context that it got.
func (h *schedTest) started(run *schedTestRun, what string) context.Context {
	h.t.Helper()
	select {
	case ctx := <-run.entered:
		return ctx
	case <-time.After(schedTestWait):
		fetches, uploads := h.s.counts()
		h.t.Fatalf("ADR 0063 %s: the run did not start in %v; fetches %+v, uploads %+v", what, schedTestWait, fetches, uploads)
		return nil
	}
}

func (h *schedTest) wantRuns(run *schedTestRun, want int32, what string) {
	h.t.Helper()
	if got := run.runs.Load(); got != want {
		h.t.Errorf("ADR 0063 %s: the code of the flight ran %d times, want %d", what, got, want)
	}
}

// goFetch calls fetch in a goroutine.
func (h *schedTest) goFetch(ctx context.Context, run *schedTestRun) *schedTestFetch {
	call := &schedTestFetch{done: make(chan struct{}), ref: run.ref}
	h.calls.Add(1)
	go func() {
		defer h.calls.Done()
		defer close(call.done)
		call.data, call.outcome, call.err = h.s.fetch(ctx, run.ref, run.need, run.run)
	}()
	return call
}

// wantBlock waits for call, which must return its block.
func (h *schedTest) wantBlock(call *schedTestFetch, outcome fetchOutcome, what string) {
	h.t.Helper()
	h.within(call.done, what)
	if call.err != nil || !bytes.Equal(call.data, plaintext(call.ref, schedTestLen)) {
		h.t.Errorf("ADR 0063 %s: fetch returned %d bytes and the error %v, want the %d bytes of the block", what, len(call.data), call.err, schedTestLen)
	}
	if call.outcome != outcome {
		h.t.Errorf("ADR 0063 %s: fetch has the outcome %d, want %d", what, call.outcome, outcome)
	}
}

// wantFetchError waits for call, which must return exactly err and a nil slice.
func (h *schedTest) wantFetchError(call *schedTestFetch, outcome fetchOutcome, err error, what string) {
	h.t.Helper()
	h.within(call.done, what)
	if call.err != err || call.data != nil {
		h.t.Errorf("ADR 0063 %s: fetch returned %d bytes and the error %v, want a nil slice and %v", what, len(call.data), call.err, err)
	}
	if call.outcome != outcome {
		h.t.Errorf("ADR 0063 %s: fetch has the outcome %d, want %d", what, call.outcome, outcome)
	}
}

// prefetch calls prefetch, and checks its outcome.
func (h *schedTest) prefetch(ctx context.Context, run *schedTestRun, want prefetchOutcome, what string) {
	h.t.Helper()
	if got := h.s.prefetch(ctx, run.ref, run.need, run.run); got != want {
		h.t.Fatalf("ADR 0063 %s: prefetch has the outcome %d, want %d", what, got, want)
	}
}

// goAcquire calls acquire in a goroutine.
func (h *schedTest) goAcquire(ctx context.Context, need int64) *schedTestUpload {
	call := &schedTestUpload{done: make(chan struct{})}
	h.calls.Add(1)
	go func() {
		defer h.calls.Done()
		defer close(call.done)
		call.ctx, call.release, call.err = h.s.acquire(ctx, need)
		if call.release != nil {
			h.mu.Lock()
			h.releases = append(h.releases, call.release)
			h.mu.Unlock()
		}
	}()
	return call
}

// wantSlot waits for call, which must have got its slot.
func (h *schedTest) wantSlot(call *schedTestUpload, what string) {
	h.t.Helper()
	h.within(call.done, what)
	if call.err != nil || call.ctx == nil || call.release == nil {
		h.t.Fatalf("ADR 0063 %s: acquire gives the error %v, a context: %v, a release: %v, want nil and both",
			what, call.err, call.ctx != nil, call.release != nil)
	}
}

// wantNoSlot waits for call, which must return exactly err and nothing else.
func (h *schedTest) wantNoSlot(call *schedTestUpload, err error, what string) {
	h.t.Helper()
	h.within(call.done, what)
	if call.err != err || call.ctx != nil || call.release != nil {
		h.t.Errorf("ADR 0063 %s: acquire gives the error %v, a context: %v, a release: %v, want %v and neither",
			what, call.err, call.ctx != nil, call.release != nil, err)
	}
}

// S1.
func TestSchedulerOneBurstMakesOneRun(t *testing.T) {
	const what = "§9, §15 property 23"
	h := newSchedTest(t, nil)
	run := h.held(testRef(seal.KindData, 1))

	calls := []*schedTestFetch{h.goFetch(h.ctx, run)}
	h.started(run, what)
	for range 31 {
		calls = append(calls, h.goFetch(h.ctx, run))
	}
	h.untilFetches(what+": 32 waiters", func(c poolCounts) bool { return c.Waiters == 32 })
	run.release()
	for _, call := range calls {
		h.within(call.done, what)
	}
	if got := h.fetchCounts(); got != (poolCounts{}) {
		t.Errorf("ADR 0063 §9: when the last waiter has returned, the counts are %+v, want 0", got)
	}

	h.wantRuns(run, 1, what)
	h.wantBlock(calls[0], fetchStarted, what)
	for _, call := range calls[1:] {
		h.wantBlock(call, fetchJoined, what)
		if len(call.data) == 0 || len(calls[0].data) == 0 || &call.data[0] != &calls[0].data[0] {
			t.Fatalf("ADR 0063 §9: two waiters of one flight got different arrays")
		}
	}
}

// S1b. In S1 every caller has joined before the run ends. Here the callers race with the end
// of the flight. A call that misses in the cache just before the flight settles, and does not
// look again in the hold of the mutex in which it looks for a flight, makes a second run.
func TestSchedulerABurstThatMeetsTheEndOfAFlightMakesOneRun(t *testing.T) {
	const (
		what    = "§9, single-flight, §15 property 23"
		rounds  = 1000
		callers = 8
	)
	// All blocks together are charged 1,000 times 356 bytes, so 356,000. The cache has 1 MiB,
	// of which data may use 786,432, so nothing is evicted.
	h := newSchedTest(t, nil)
	for i, r := range testRefs(seal.KindData, 0, rounds) {
		run := h.open(r)
		fs := make([]func(), callers)
		for g := range fs {
			fs[g] = func() {
				// Each caller comes a little later than the one before it. How much later
				// changes from round to round.
				for range g * (i % 8) {
					runtime.Gosched()
				}
				data, _, err := h.s.fetch(h.ctx, r, run.need, run.run)
				if err != nil || !bytes.Equal(data, plaintext(r, schedTestLen)) {
					t.Errorf("ADR 0063 %s: round %d, caller %d: fetch returned %d bytes and the error %v, want the block",
						what, i, g, len(data), err)
				}
			}
		}
		h.calls.Add(1)
		h.within(schedTestDone(func() {
			defer h.calls.Done()
			schedTestAtOnce(fs...)
		}), what+": every caller returns")
		h.wantRuns(run, 1, what)
		if t.Failed() {
			t.Fatalf("ADR 0063 %s: round %d failed", what, i)
		}
	}
}

// S2.
func TestSchedulerFetchWithAnEndedContext(t *testing.T) {
	const what = "§9, the order of Fetch"
	r := testRef(seal.KindData, 1)

	t.Run("cached", func(t *testing.T) {
		h := newSchedTest(t, nil)
		h.cache.put(r, plaintext(r, schedTestLen))
		run := h.open(r)
		h.wantBlock(h.goFetch(h.ended(), run), fetchHit, what)
		h.wantRuns(run, 0, what)
	})
	t.Run("not cached", func(t *testing.T) {
		// One call could give the right answer by luck.
		h := newSchedTest(t, nil)
		run := h.open(r)
		for range 100 {
			h.wantFetchError(h.goFetch(h.ended(), run), fetchNone, context.Canceled, what)
		}
		if got := h.fetchCounts(); got != (poolCounts{}) {
			t.Errorf("ADR 0063 %s: the counts are %+v, want 0", what, got)
		}
		h.wantRuns(run, 0, what)
	})
	t.Run("a prefetch runs", func(t *testing.T) {
		h := newSchedTest(t, nil)
		p, run := h.held(r), h.open(r)
		h.prefetch(h.ctx, p, prefetchQueued, what)
		h.started(p, what)
		h.wantFetchError(h.goFetch(h.ended(), run), fetchNone, context.Canceled, what)
		if got := h.fetchCounts(); got.RunningPrefetch != 1 || got.Waiters != 0 || got.Requests != 1 {
			t.Errorf("ADR 0063 %s: the counts are %+v, want the prefetch as it was", what, got)
		}
		h.wantRuns(run, 0, what)
	})
}

// S3.
func TestSchedulerASecondFetchIsAHit(t *testing.T) {
	const what = "§9, single-flight"
	h := newSchedTest(t, nil)
	first, second := h.open(testRef(seal.KindData, 1)), h.open(testRef(seal.KindData, 1))
	h.wantBlock(h.goFetch(h.ctx, first), fetchStarted, what)
	h.wantBlock(h.goFetch(h.ctx, second), fetchHit, what)
	h.wantRuns(first, 1, what)
	h.wantRuns(second, 0, what)
}

// S3, repeated. A second fetch could be a hit by luck, if the block came to the cache just
// after the waiter woke. So each caller looks in the cache itself, at once.
func TestSchedulerABlockIsCachedBeforeItsWaiterReturns(t *testing.T) {
	const (
		what    = "§9, how a flight ends"
		workers = 8
		each    = 125
	)
	h := newSchedTest(t, nil)
	fs := make([]func(), workers)
	for g := range fs {
		fs[g] = func() {
			// The cache of 1 MiB holds all 1,000 blocks, which are charged 356 bytes each.
			for _, r := range testRefs(seal.KindData, g*each, each) {
				run := h.open(r)
				data, outcome, err := h.s.fetch(h.ctx, r, run.need, run.run)
				_, cached := h.cache.get(r)
				if err != nil || outcome != fetchStarted || !bytes.Equal(data, plaintext(r, schedTestLen)) {
					t.Errorf("ADR 0063 %s: fetch returned %d bytes, the outcome %d and the error %v, want the block and fetchStarted",
						what, len(data), outcome, err)
					return
				}
				if !cached {
					t.Errorf("ADR 0063 %s: fetch returned %s before it was in the cache", what, r.Key())
					return
				}
			}
		}
	}
	h.calls.Add(1)
	h.within(schedTestDone(func() {
		defer h.calls.Done()
		schedTestAtOnce(fs...)
	}), what+": all fetches return")
}

// S4.
func TestSchedulerAFailureGoesToEveryWaiter(t *testing.T) {
	const what = "§9, §15 property 30"
	h := newSchedTest(t, nil)
	r := testRef(seal.KindData, 1)
	run := h.held(r)
	run.err = errors.New("the store failed")

	var calls []*schedTestFetch
	calls = append(calls, h.goFetch(h.ctx, run))
	h.started(run, what)
	for range 7 {
		calls = append(calls, h.goFetch(h.ctx, run))
	}
	h.untilFetches(what+": 8 waiters", func(c poolCounts) bool { return c.Waiters == 8 })
	run.release()
	for i, call := range calls {
		outcome := fetchJoined
		if i == 0 {
			outcome = fetchStarted
		}
		h.wantFetchError(call, outcome, run.err, what)
	}
	h.wantRuns(run, 1, what)
	if _, ok := h.cache.get(r); ok {
		t.Errorf("ADR 0063 %s: a failed fetch left a block in the cache", what)
	}

	again := h.open(r)
	h.wantBlock(h.goFetch(h.ctx, again), fetchStarted, what)
	h.wantRuns(again, 1, what)
}

// S5.
func TestSchedulerOneWaiterThatCancelsReturnsAtOnce(t *testing.T) {
	const what = "§9, §15 property 28"
	for _, starterLeaves := range []bool{true, false} {
		t.Run(fmt.Sprintf("starterLeaves=%v", starterLeaves), func(t *testing.T) {
			h := newSchedTest(t, nil)
			run := h.held(testRef(seal.KindData, 1))
			ctx, cancel := context.WithCancel(h.ctx)
			defer cancel()
			starterCtx, joinerCtx := h.ctx, ctx
			if starterLeaves {
				starterCtx, joinerCtx = ctx, h.ctx
			}
			starter := h.goFetch(starterCtx, run)
			runCtx := h.started(run, what)
			joiner := h.goFetch(joinerCtx, run)
			h.untilFetches(what+": 2 waiters", func(c poolCounts) bool { return c.Waiters == 2 })

			cancel()
			leaver, leaverOutcome := joiner, fetchJoined
			stayer, stayerOutcome := starter, fetchStarted
			if starterLeaves {
				leaver, leaverOutcome, stayer, stayerOutcome = starter, fetchStarted, joiner, fetchJoined
			}
			h.wantFetchError(leaver, leaverOutcome, context.Canceled, what)
			if got := h.fetchCounts(); got.Waiters != 1 || got.Running != 1 {
				t.Errorf("ADR 0063 %s: after one of two has left, the counts are %+v, want 1 waiter and 1 running", what, got)
			}
			if err := runCtx.Err(); err != nil {
				t.Errorf("ADR 0063 %s: the context of the run has ended with %v while a waiter is left", what, err)
			}
			run.release()
			h.wantBlock(stayer, stayerOutcome, what)
			h.wantRuns(run, 1, what)
		})
	}
}

// S6.
func TestSchedulerANewcomerDoesNotInheritADeadFlight(t *testing.T) {
	const what = "§9, §15 property 29"
	h := newSchedTest(t, schedTestFetches(2))
	r := testRef(seal.KindData, 1)
	dead, second, third := h.held(r), h.held(r), h.held(r)
	dead.ignoresCtx = true
	dead.err = errors.New("the request was cancelled")

	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	first := h.goFetch(ctx, dead)
	deadCtx := h.started(dead, what)
	cancel()
	h.wantFetchError(first, fetchStarted, context.Canceled, what)
	h.within(deadCtx.Done(), what+": the context of the run ends")

	newcomer := h.goFetch(h.ctx, second)
	h.started(second, what)
	if got := h.fetchCounts(); got.Running != 2 {
		t.Errorf("ADR 0063 %s: Running is %d beside the abandoned run, want 2", what, got.Running)
	}
	dead.release()
	h.untilFetches(what+": the abandoned run has ended", func(c poolCounts) bool { return c.Running == 1 })

	joiner := h.goFetch(h.ctx, third)
	h.untilFetches(what+": 2 waiters", func(c poolCounts) bool { return c.Waiters == 2 })
	second.release()
	h.wantBlock(newcomer, fetchStarted, what)
	h.wantBlock(joiner, fetchJoined, what)
	h.wantRuns(dead, 1, what)
	h.wantRuns(second, 1, what)
	h.wantRuns(third, 0, what)
}

// S6b.
func TestSchedulerAPrefetchDoesNotJoinADeadFlight(t *testing.T) {
	const what = "§9, an abandoned flight can no longer be joined"
	h := newSchedTest(t, nil)
	r := testRef(seal.KindData, 1)
	dead, second := h.held(r), h.held(r)
	dead.ignoresCtx = true

	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	call := h.goFetch(ctx, dead)
	h.started(dead, what)
	cancel()
	h.wantFetchError(call, fetchStarted, context.Canceled, what)

	h.prefetch(h.ctx, second, prefetchQueued, what)
	h.started(second, what)
	if got := h.fetchCounts(); got.Running != 2 || got.RunningPrefetch != 1 || got.Requests != 1 {
		t.Errorf("ADR 0063 %s: the counts are %+v, want 2 running, 1 of them a prefetch with 1 request", what, got)
	}
	dead.release()
	second.release()
	h.untilFetches(what+": both runs have ended", func(c poolCounts) bool { return c == poolCounts{} })
	h.wantRuns(dead, 1, what)
	h.wantRuns(second, 1, what)
}

// S7.
func TestSchedulerAnAbandonedRunThatSucceedsIsCached(t *testing.T) {
	const what = "§9, a GET that succeeds in spite of being cancelled"
	h := newSchedTest(t, nil)
	r := testRef(seal.KindData, 1)
	run, later := h.held(r), h.open(r)
	run.ignoresCtx = true

	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	call := h.goFetch(ctx, run)
	h.started(run, what)
	cancel()
	h.wantFetchError(call, fetchStarted, context.Canceled, what)
	run.release()
	h.untilFetches(what+": the run has ended", func(c poolCounts) bool { return c.Running == 0 })
	h.wantBlock(h.goFetch(h.ctx, later), fetchHit, what)
	h.wantRuns(later, 0, what)
}

type schedTestKey struct{}

// S8.
func TestSchedulerTheContextOfAFlightIsNobodys(t *testing.T) {
	const what = "§9, the context of a flight"
	h := newSchedTest(t, nil)
	run := h.held(testRef(seal.KindData, 1))
	ctx, cancel := context.WithTimeout(context.WithValue(h.ctx, schedTestKey{}, "a value"), time.Hour)
	defer cancel()

	starter := h.goFetch(ctx, run)
	runCtx := h.started(run, what)
	if v := runCtx.Value(schedTestKey{}); v != nil {
		t.Errorf("ADR 0063 %s: it has the caller's value %v", what, v)
	}
	if d, ok := runCtx.Deadline(); ok {
		t.Errorf("ADR 0063 %s: it has the deadline %v", what, d)
	}

	other := h.goFetch(h.ctx, run)
	h.untilFetches(what+": 2 waiters", func(c poolCounts) bool { return c.Waiters == 2 })
	cancel()
	h.wantFetchError(starter, fetchStarted, context.Canceled, what)
	if err := runCtx.Err(); err != nil {
		t.Errorf("ADR 0063 %s: it ended with the caller that started the flight: %v", what, err)
	}
	run.release()
	h.wantBlock(other, fetchJoined, what)
	h.within(runCtx.Done(), what+": it ends after the flight")
}

// S9.
func TestSchedulerTheOrderOfPrefetch(t *testing.T) {
	const what = "§9, the order of Prefetch"
	r := testRef(seal.KindData, 1)

	t.Run("stopped before cached", func(t *testing.T) {
		h := newSchedTest(t, nil)
		h.cache.put(r, plaintext(r, schedTestLen))
		h.s.stopPrefetch()
		h.prefetch(h.ctx, h.open(r), prefetchStopped, what)
	})
	t.Run("cached before ended", func(t *testing.T) {
		h := newSchedTest(t, nil)
		h.cache.put(r, plaintext(r, schedTestLen))
		h.prefetch(h.ended(), h.open(r), prefetchCached, what)
	})
	t.Run("ended before joined", func(t *testing.T) {
		h := newSchedTest(t, nil)
		run := h.held(r)
		h.prefetch(h.ctx, run, prefetchQueued, what)
		h.started(run, what)
		h.prefetch(h.ended(), run, prefetchEnded, what)
		if got := h.fetchCounts(); got.Requests != 1 {
			t.Errorf("ADR 0063 %s: Requests is %d after a prefetch with an ended context, want 1", what, got.Requests)
		}
	})
	t.Run("joined before too large", func(t *testing.T) {
		h := newSchedTest(t, nil)
		run, large := h.held(r), h.open(r)
		large.need = 60
		h.prefetch(h.ctx, run, prefetchQueued, what)
		h.started(run, what)
		h.prefetch(h.ctx, large, prefetchJoined, what)
		h.wantRuns(large, 0, what)
	})
	t.Run("joined before no share", func(t *testing.T) {
		h := newSchedTest(t, schedTestFetches(1))
		run := h.held(r)
		h.goFetch(h.ctx, run)
		h.started(run, what)
		h.prefetch(h.ctx, run, prefetchJoined, what)
	})
	t.Run("no share", func(t *testing.T) {
		h := newSchedTest(t, schedTestFetches(1))
		run := h.open(r)
		h.prefetch(h.ctx, run, prefetchNoShare, what)
		h.wantRuns(run, 0, what)
	})
	t.Run("too large", func(t *testing.T) {
		h := newSchedTest(t, func(c *schedulerConfig) { c.FetchBytes = 8 })
		large, fits := h.open(r), h.open(testRef(seal.KindData, 2))
		large.need, fits.need = 5, 4
		h.prefetch(h.ctx, large, prefetchTooLarge, what)
		h.prefetch(h.ctx, fits, prefetchQueued, what)
		h.started(fits, what)
		h.wantRuns(large, 0, what)
	})
	t.Run("queue full", func(t *testing.T) {
		h := newSchedTest(t, func(c *schedulerConfig) { c.Fetches, c.WaitingPrefetches = 2, 1 })
		runs, waits, refused := h.held(r), h.held(testRef(seal.KindData, 2)), h.held(testRef(seal.KindData, 3))
		h.prefetch(h.ctx, runs, prefetchQueued, what)
		h.started(runs, what)
		h.prefetch(h.ctx, waits, prefetchQueued, what)
		if got := h.fetchCounts(); got.WaitingPrefetch != 1 {
			t.Errorf("ADR 0063 %s: WaitingPrefetch is %d, want 1", what, got.WaitingPrefetch)
		}
		h.prefetch(h.ctx, refused, prefetchQueueFull, what)
	})
}

// S10.
func TestSchedulerDemandPromotesAPrefetch(t *testing.T) {
	const what = "§9, §15 property 27"
	refs := testRefs(seal.KindData, 1, 3)

	t.Run("waiting", func(t *testing.T) {
		h := newSchedTest(t, schedTestFetches(2))
		p1, p2, p3, joiner := h.held(refs[0]), h.held(refs[1]), h.held(refs[2]), h.held(refs[2])
		h.prefetch(h.ctx, p1, prefetchQueued, what)
		h.started(p1, what)
		h.prefetch(h.ctx, p2, prefetchQueued, what)
		h.prefetch(h.ctx, p3, prefetchQueued, what)

		call := h.goFetch(h.ctx, joiner)
		h.started(p3, what+": it overtakes the other prefetch")
		if got := h.fetchCounts(); got.WaitingPrefetch != 1 {
			t.Errorf("ADR 0063 %s: WaitingPrefetch is %d, want 1", what, got.WaitingPrefetch)
		}
		h.wantRuns(p2, 0, what)
		p3.release()
		h.wantBlock(call, fetchJoined, what)
		h.wantRuns(joiner, 0, what)
		p1.release()
		h.started(p2, what)
	})
	t.Run("running", func(t *testing.T) {
		h := newSchedTest(t, nil)
		p1, p2, p3, joiner := h.held(refs[0]), h.held(refs[1]), h.held(refs[2]), h.held(refs[0])
		h.prefetch(h.ctx, p1, prefetchQueued, what)
		h.prefetch(h.ctx, p2, prefetchQueued, what)
		h.started(p1, what)
		h.started(p2, what)
		h.prefetch(h.ctx, p3, prefetchQueued, what)
		h.wantRuns(p3, 0, what)

		call := h.goFetch(h.ctx, joiner)
		h.started(p3, what+": the promotion frees a share")
		p1.release()
		h.wantBlock(call, fetchJoined, what)
		h.wantRuns(p1, 1, what)
		h.wantRuns(joiner, 0, what)
	})
}

// S11.
func TestSchedulerNoPrefetchStartsWhileDemandWaits(t *testing.T) {
	const what = "§9, §15 property 26"
	h := newSchedTest(t, schedTestFetches(2))
	refs := testRefs(seal.KindData, 1, 4)
	a, b, c, p := h.held(refs[0]), h.held(refs[1]), h.held(refs[2]), h.held(refs[3])
	callA, callB := h.goFetch(h.ctx, a), h.goFetch(h.ctx, b)
	h.started(a, what)
	h.started(b, what)
	h.prefetch(h.ctx, p, prefetchQueued, what)
	callC := h.goFetch(h.ctx, c)
	h.untilFetches(what+": both wait", func(c poolCounts) bool { return c.WaitingDemand == 1 && c.WaitingPrefetch == 1 })

	a.release()
	h.wantBlock(callA, fetchStarted, what)
	h.started(c, what)
	if got := h.fetchCounts(); got.WaitingPrefetch != 1 {
		t.Errorf("ADR 0063 %s: WaitingPrefetch is %d after demand took the free slot, want 1", what, got.WaitingPrefetch)
	}
	h.wantRuns(p, 0, what)

	b.release()
	h.wantBlock(callB, fetchStarted, what)
	h.started(p, what)
	c.release()
	h.wantBlock(callC, fetchStarted, what)
}

// S12.
func TestSchedulerAPrefetchEndsWithItsContext(t *testing.T) {
	const what = "§9, what wants a flight"
	refs := testRefs(seal.KindData, 1, 2)

	t.Run("running and waiting", func(t *testing.T) {
		h := newSchedTest(t, schedTestFetches(2))
		runs, waits := h.held(refs[0]), h.held(refs[1])
		ctx1, cancel1 := context.WithCancel(h.ctx)
		defer cancel1()
		ctx2, cancel2 := context.WithCancel(h.ctx)
		defer cancel2()
		h.prefetch(ctx1, runs, prefetchQueued, what)
		runCtx := h.started(runs, what)
		h.prefetch(ctx2, waits, prefetchQueued, what)

		cancel2()
		h.untilFetches(what+": the waiting prefetch is dropped", func(c poolCounts) bool { return c.WaitingPrefetch == 0 })
		cancel1()
		h.within(runCtx.Done(), what+": the context of the run ends")
		h.untilFetches(what+": every count is 0", func(c poolCounts) bool { return c == poolCounts{} })
		h.wantRuns(waits, 0, what)
	})
	t.Run("a fetch joined and left", func(t *testing.T) {
		h := newSchedTest(t, nil)
		run := h.held(refs[0])
		prefetchCtx, cancelPrefetch := context.WithCancel(h.ctx)
		defer cancelPrefetch()
		fetchCtx, cancelFetch := context.WithCancel(h.ctx)
		defer cancelFetch()
		h.prefetch(prefetchCtx, run, prefetchQueued, what)
		runCtx := h.started(run, what)
		call := h.goFetch(fetchCtx, run)
		h.untilFetches(what+": the fetch joined", func(c poolCounts) bool { return c.Waiters == 1 })

		cancelFetch()
		h.wantFetchError(call, fetchJoined, context.Canceled, what)
		if got := h.fetchCounts(); got.Requests != 1 || got.Waiters != 0 || got.Running != 1 {
			t.Errorf("ADR 0063 %s: the counts are %+v, want 1 request, no waiter and 1 running", what, got)
		}
		if err := runCtx.Err(); err != nil {
			t.Errorf("ADR 0063 %s: the run has ended with %v while the prefetch wants it", what, err)
		}
		cancelPrefetch()
		h.within(runCtx.Done(), what+": the context of the run ends")
	})
}

// S12b.
func TestSchedulerAPrefetchThatJoinedWantsTheFlight(t *testing.T) {
	const what = "§9, what wants a flight"
	for _, starterFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("starterEndsFirst=%v", starterFirst), func(t *testing.T) {
			h := newSchedTest(t, nil)
			run := h.held(testRef(seal.KindData, 1))
			ctx1, cancel1 := context.WithCancel(h.ctx)
			defer cancel1()
			ctx2, cancel2 := context.WithCancel(h.ctx)
			defer cancel2()
			h.prefetch(ctx1, run, prefetchQueued, what)
			runCtx := h.started(run, what)
			h.prefetch(ctx2, run, prefetchJoined, what)
			if got := h.fetchCounts(); got.Requests != 2 {
				t.Errorf("ADR 0063 %s: Requests is %d after two prefetches, want 2", what, got.Requests)
			}

			first, last := cancel1, cancel2
			if !starterFirst {
				first, last = cancel2, cancel1
			}
			first()
			h.untilFetches(what+": one request is left", func(c poolCounts) bool { return c.Requests == 1 })
			if err := runCtx.Err(); err != nil {
				t.Errorf("ADR 0063 %s: the run has ended with %v while a prefetch wants it", what, err)
			}
			last()
			h.within(runCtx.Done(), what+": the context of the run ends")
			h.untilFetches(what+": every count is 0", func(c poolCounts) bool { return c == poolCounts{} })
			h.wantRuns(run, 1, what)
		})
	}
}

// schedTestAfterCtx is a context that never ends. context.AfterFunc registers with its
// AfterFunc method, which counts.
type schedTestAfterCtx struct {
	context.Context
	never chan struct{}

	mu                  sync.Mutex
	registered, stopped int
}

func (c *schedTestAfterCtx) Done() <-chan struct{} { return c.never }

func (c *schedTestAfterCtx) AfterFunc(func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.registered++
	first := true
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		was := first
		if first {
			first = false
			c.stopped++
		}
		return was
	}
}

// left returns how many registrations are not stopped.
func (c *schedTestAfterCtx) left() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.registered - c.stopped
}

// S13.
func TestSchedulerKeepsFewPrefetchRequests(t *testing.T) {
	const what = "§9, a flight keeps at most 4 prefetch requests"
	h := newSchedTest(t, nil)
	run := h.held(testRef(seal.KindData, 1))
	ctx := &schedTestAfterCtx{Context: context.Background(), never: make(chan struct{})}

	h.prefetch(ctx, run, prefetchQueued, what)
	h.started(run, what)
	for range 99 {
		h.prefetch(ctx, run, prefetchJoined, what)
	}
	if got := h.fetchCounts(); got.Requests != 4 {
		t.Errorf("ADR 0063 %s: Requests is %d after 100 calls, want 4", what, got.Requests)
	}
	if got := ctx.left(); got > 4 {
		t.Errorf("ADR 0063 %s: %d registrations are left after 100 calls, want at most 4", what, got)
	}
	run.release()
	h.until(what+": every registration is stopped", func() bool {
		return h.fetchCounts() == poolCounts{} && ctx.left() == 0
	})
	h.wantRuns(run, 1, what)
}

// S14.
func TestSchedulerWalksThatHoldBlocksAllEnd(t *testing.T) {
	const what = "§9, §15 property 31"
	h := newSchedTest(t, func(c *schedulerConfig) { c.Fetches, c.FetchBytes = 1, 2 })
	walks := make([]func(), 8)
	for i := range walks {
		walks[i] = func() {
			var blocks [][]byte
			refs := testRefs(seal.KindIndirect, 10*i, 3)
			for _, r := range refs {
				run := h.open(r)
				data, _, err := h.s.fetch(h.ctx, r, run.need, run.run)
				if err != nil {
					t.Errorf("ADR 0063 %s: walk %d gets the error %v", what, i, err)
					return
				}
				blocks = append(blocks, data)
			}
			for j, r := range refs {
				if !bytes.Equal(blocks[j], plaintext(r, schedTestLen)) {
					t.Errorf("ADR 0063 %s: walk %d holds wrong bytes", what, i)
				}
			}
		}
	}
	h.calls.Add(1)
	h.within(schedTestDone(func() {
		defer h.calls.Done()
		schedTestAtOnce(walks...)
	}), what+": all walks end")
}

// S15.
func TestSchedulerABlockAboveTheBudgetIsFetchedAlone(t *testing.T) {
	const what = "§9, §15 property 32"
	h := newSchedTest(t, func(c *schedulerConfig) { c.FetchBytes = 4 })
	large, small := h.held(testRef(seal.KindData, 1)), h.held(testRef(seal.KindData, 2))
	large.need, small.need = 6, 1
	largeCall := h.goFetch(h.ctx, large)
	h.started(large, what)
	smallCall := h.goFetch(h.ctx, small)
	h.untilFetches(what+": the small one waits", func(c poolCounts) bool { return c.WaitingDemand == 1 })
	h.wantRuns(small, 0, what)
	large.release()
	h.wantBlock(largeCall, fetchStarted, what)
	h.started(small, what)
	small.release()
	h.wantBlock(smallCall, fetchStarted, what)
}

// S16.
func TestSchedulerUploadsHaveTheirOwnSlots(t *testing.T) {
	const what = "§9, §15 property 33"
	h := newSchedTest(t, func(c *schedulerConfig) { c.Uploads = 1 })
	first := h.goAcquire(h.ctx, 2)
	h.wantSlot(first, what)
	h.wantBlock(h.goFetch(h.ctx, h.open(testRef(seal.KindIndirect, 1))), fetchStarted, what)

	second := h.goAcquire(h.ctx, 2)
	h.untilUploads(what+": the second upload waits", func(c poolCounts) bool { return c.WaitingDemand == 1 })
	first.release()
	h.wantSlot(second, what)
	first.release()
	want := poolCounts{Running: 1, Bytes: 2, Waiters: 1}
	if got := h.uploadCounts(); got != want {
		t.Errorf("ADR 0063 §9: after a second release of the first upload the counts are %+v, want %+v", got, want)
	}
	second.release()

	large := h.goAcquire(h.ctx, 150)
	h.wantSlot(large, what+": an upload above UploadBytes is alone")
	large.release()
	if got := h.uploadCounts(); got != (poolCounts{}) {
		t.Errorf("ADR 0063 §9: after every release the counts are %+v, want 0", got)
	}
}

// S17.
func TestSchedulerTheContextOfAnUpload(t *testing.T) {
	const what = "§9, an upload"

	t.Run("comes from the caller's", func(t *testing.T) {
		h := newSchedTest(t, nil)
		ctx, cancel := context.WithCancel(context.WithValue(h.ctx, schedTestKey{}, "a value"))
		defer cancel()
		call := h.goAcquire(ctx, 2)
		h.wantSlot(call, what)
		if v := call.ctx.Value(schedTestKey{}); v != "a value" {
			t.Errorf("ADR 0063 %s: its context has the value %v, want the caller's", what, v)
		}
		if err := call.ctx.Err(); err != nil {
			t.Errorf("ADR 0063 %s: its context has already ended: %v", what, err)
		}
		cancel()
		h.within(call.ctx.Done(), what+": its context ends with the caller's")
		call.release()
	})
	t.Run("ends with the release", func(t *testing.T) {
		h := newSchedTest(t, nil)
		call := h.goAcquire(h.ctx, 2)
		h.wantSlot(call, what)
		if err := call.ctx.Err(); err != nil {
			t.Errorf("ADR 0063 %s: its context has ended before the release: %v", what, err)
		}
		call.release()
		if call.ctx.Err() == nil {
			t.Errorf("ADR 0063 %s: its context has not ended after the release", what)
		}
	})
	t.Run("ended before", func(t *testing.T) {
		h := newSchedTest(t, nil)
		// A slot is free, so one call could give the right answer by luck.
		for range 100 {
			h.wantNoSlot(h.goAcquire(h.ended(), 2), context.Canceled, what)
		}
		if got := h.uploadCounts(); got != (poolCounts{}) {
			t.Errorf("ADR 0063 %s: the counts are %+v, want 0", what, got)
		}
	})
	t.Run("ended while waiting", func(t *testing.T) {
		h := newSchedTest(t, func(c *schedulerConfig) { c.Uploads = 1 })
		holder := h.goAcquire(h.ctx, 2)
		h.wantSlot(holder, what)
		ctx, cancel := context.WithCancel(h.ctx)
		defer cancel()
		call := h.goAcquire(ctx, 2)
		h.untilUploads(what+": it waits", func(c poolCounts) bool { return c.WaitingDemand == 1 })
		cancel()
		h.wantNoSlot(call, context.Canceled, what)
		if got := h.uploadCounts(); got.WaitingDemand != 0 || got.Running != 1 {
			t.Errorf("ADR 0063 %s: the counts are %+v, want 1 running and none that waits", what, got)
		}
	})
	t.Run("ends as the slot comes", func(t *testing.T) {
		h := newSchedTest(t, func(c *schedulerConfig) { c.Uploads = 1 })
		for range 300 {
			holder := h.goAcquire(h.ctx, 2)
			h.wantSlot(holder, what)
			ctx, cancel := context.WithCancel(h.ctx)
			call := h.goAcquire(ctx, 2)
			h.untilUploads(what+": it waits", func(c poolCounts) bool { return c.WaitingDemand == 1 })
			schedTestAtOnce(holder.release, cancel)
			h.within(call.done, what)
			if call.err == nil {
				h.wantSlot(call, what)
				call.release()
			} else {
				h.wantNoSlot(call, context.Canceled, what)
			}
		}
		if got := h.uploadCounts(); got != (poolCounts{}) {
			t.Errorf("ADR 0063 %s: after 300 rounds the counts are %+v, want 0", what, got)
		}
	})
}

// schedTestSecret stands for plaintext. No log may hold it.
const schedTestSecret = "c1c4da-orchid-7731"

// schedTestPanic is the value of a panic. Its text is the secret.
type schedTestPanic struct{ text string }

func (p schedTestPanic) Error() string { return p.text }

// schedTestEndByPanic and schedTestEndByGoexit end a run. They have names so that a test can
// look for them among the frames of the record. Neither name holds the name of the panic's
// type, which the test looks for too.
//
//go:noinline
func schedTestEndByPanic() { panic(schedTestPanic{schedTestSecret}) }

//go:noinline
func schedTestEndByGoexit() { runtime.Goexit() }

type schedTestRecord struct {
	level   slog.Level
	message string
	text    string
}

// schedTestLog is what every copy of a schedTestHandler writes to.
type schedTestLog struct {
	panics bool // set before the first record

	mu      sync.Mutex
	records []schedTestRecord
}

func (l *schedTestLog) add(record schedTestRecord) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.records = append(l.records, record)
}

// schedTestHandler keeps each record as text, and then panics if its log says so.
type schedTestHandler struct {
	log   *schedTestLog
	attrs []slog.Attr
}

func (s *schedTestHandler) Enabled(context.Context, slog.Level) bool { return true }

func (s *schedTestHandler) Handle(_ context.Context, record slog.Record) error {
	var text strings.Builder
	text.WriteString(record.Message)
	add := func(a slog.Attr) bool {
		v := a.Value.Resolve().Any()
		fmt.Fprintf(&text, "\n%s=%+v %#v", a.Key, v, v)
		return true
	}
	for _, a := range s.attrs {
		add(a)
	}
	record.Attrs(add)
	s.log.add(schedTestRecord{record.Level, record.Message, text.String()})
	if s.log.panics {
		panic("the handler panics")
	}
	return nil
}

func (s *schedTestHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	all := append(s.attrs[:len(s.attrs):len(s.attrs)], attrs...)
	return &schedTestHandler{log: s.log, attrs: all}
}

func (s *schedTestHandler) WithGroup(string) slog.Handler { return s }

// S18.
func TestSchedulerARunThatPanicsHangsNobody(t *testing.T) {
	const (
		what    = "§9, §10, §15 property 34"
		message = "block fetch panicked"
	)
	ends := []struct {
		name   string
		end    func()
		frame  string
		panics bool
	}{
		{"panic", schedTestEndByPanic, "schedTestEndByPanic", true},
		{"Goexit", schedTestEndByGoexit, "schedTestEndByGoexit", false},
	}
	loggers := []struct {
		name         string
		panics, none bool
	}{
		{"a log that captures", false, false},
		{"a log that panics", true, false},
		{"no log", false, true},
	}
	for _, e := range ends {
		for _, l := range loggers {
			t.Run(e.name+"/"+l.name, func(t *testing.T) {
				h := newSchedTest(t, func(c *schedulerConfig) {
					c.Fetches = 1
					if l.none {
						c.Log = nil
					}
				})
				h.expected = message
				h.log.panics = l.panics
				r := testRef(seal.KindIndirect, 1)
				run := h.held(r)
				run.end = e.end
				first := h.goFetch(h.ctx, run)
				h.started(run, what)
				second := h.goFetch(h.ctx, run)
				h.untilFetches(what+": 2 waiters", func(c poolCounts) bool { return c.Waiters == 2 })
				run.release()
				h.within(first.done, what)
				h.within(second.done, what)
				if got := h.fetchCounts(); got != (poolCounts{}) {
					t.Errorf("ADR 0063 %s: after the run the counts are %+v, want 0", what, got)
				}

				err := first.err
				if err == nil || errors.Is(err, ErrClosed) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("ADR 0063 %s: the error is %v, want one of its own", what, err)
				}
				h.wantFetchError(first, fetchStarted, err, what)
				h.wantFetchError(second, fetchJoined, err, what)
				h.wantBlock(h.goFetch(h.ctx, h.open(r)), fetchStarted, what+": the next fetch works")

				h.log.mu.Lock()
				defer h.log.mu.Unlock()
				var logged []schedTestRecord
				for _, record := range h.log.records {
					if record.level == slog.LevelError {
						logged = append(logged, record)
					}
					if strings.Contains(record.text, schedTestSecret) {
						t.Errorf("ADR 0063 %s: a record holds the value of the panic", what)
					}
				}
				if l.none || l.panics {
					return
				}
				if len(logged) != 1 {
					t.Fatalf("ADR 0063 %s: the log has %d Error records, want 1", what, len(logged))
				}
				if logged[0].message != message {
					t.Errorf("ADR 0063 %s: the message is %q, want %q", what, logged[0].message, message)
				}
				// The last two are the file and the function of a frame.
				hold := []string{r.Key(), fmt.Sprint(r.Kind), "scheduler_test.go:", e.frame}
				if e.panics {
					hold = append(hold, "schedTestPanic")
				}
				for _, s := range hold {
					if !strings.Contains(logged[0].text, s) {
						t.Errorf("ADR 0063 %s: the record does not hold %q", what, s)
					}
				}
			})
		}
	}
}

// S19.
func TestSchedulerStopPrefetch(t *testing.T) {
	const what = "§12, §15 property 45"
	h := newSchedTest(t, nil)
	refs := testRefs(seal.KindData, 1, 8)
	var p [5]*schedTestRun
	var runCtx [4]context.Context
	for i := range p {
		p[i] = h.held(refs[i])
		p[i].ignoresCtx = true
	}
	start := func(i int) {
		t.Helper()
		h.prefetch(h.ctx, p[i], prefetchQueued, what)
		runCtx[i] = h.started(p[i], what)
	}
	joined := func(ctx context.Context, i, waiters int) *schedTestFetch {
		t.Helper()
		call := h.goFetch(ctx, p[i])
		h.untilFetches(what+": the fetch joined", func(c poolCounts) bool { return c.Waiters == waiters })
		return call
	}

	start(0)
	start(1)
	stays := joined(h.ctx, 1, 1)
	start(2)
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	leaves := joined(ctx, 2, 2)
	cancel()
	h.wantFetchError(leaves, fetchJoined, context.Canceled, what)
	start(3)
	h.prefetch(h.ctx, p[4], prefetchQueued, what)
	want := poolCounts{Running: 4, RunningPrefetch: 2, Bytes: 8, PrefetchBytes: 4, WaitingPrefetch: 1, Waiters: 1, Requests: 5}
	if got := h.fetchCounts(); got != want {
		t.Fatalf("ADR 0063 §9: before stopPrefetch the counts are %+v, want %+v", got, want)
	}

	h.within(schedTestDone(h.s.stopPrefetch), what+": stopPrefetch returns while every run is held")
	want = poolCounts{Running: 4, RunningPrefetch: 2, Bytes: 8, PrefetchBytes: 4, Waiters: 1}
	if got := h.fetchCounts(); got != want {
		t.Errorf("ADR 0063 %s: after stopPrefetch the counts are %+v, want %+v", what, got, want)
	}
	for _, i := range []int{0, 2, 3} {
		h.within(runCtx[i].Done(), fmt.Sprintf("%s: the context of p%d ends", what, i+1))
	}
	if err := runCtx[1].Err(); err != nil {
		t.Errorf("ADR 0063 %s: the context of p2 has ended with %v, and a fetch wants it", what, err)
	}
	p[1].release()
	h.wantBlock(stays, fetchJoined, what)
	for _, i := range []int{0, 2, 3} {
		p[i].release()
	}
	h.untilFetches(what+": every run has ended", func(c poolCounts) bool { return c == poolCounts{} })
	h.wantRuns(p[4], 0, what)

	h.wantBlock(h.goFetch(h.ctx, h.open(refs[5])), fetchStarted, what)
	upload := h.goAcquire(h.ctx, 2)
	h.wantSlot(upload, what)
	upload.release()
	h.prefetch(h.ctx, h.open(refs[6]), prefetchStopped, what)
}

// S19b.
func TestSchedulerStopPrefetchEndsEachRegistration(t *testing.T) {
	const what = "§9, §12, a request that stopPrefetch withdrew"

	// joinedPrefetch returns a held prefetch that a fetch joined, the context of its run,
	// and the fetch.
	joinedPrefetch := func(ctx context.Context, h *schedTest) (*schedTestRun, context.Context, *schedTestFetch) {
		h.t.Helper()
		run := h.held(testRef(seal.KindData, 1))
		h.prefetch(ctx, run, prefetchQueued, what)
		runCtx := h.started(run, what)
		call := h.goFetch(h.ctx, run)
		h.untilFetches(what+": the fetch joined", func(c poolCounts) bool { return c.Waiters == 1 })
		return run, runCtx, call
	}

	t.Run("a context that counts", func(t *testing.T) {
		h := newSchedTest(t, nil)
		ctx := &schedTestAfterCtx{Context: context.Background(), never: make(chan struct{})}
		run, runCtx, call := joinedPrefetch(ctx, h)
		if got := ctx.left(); got != 1 {
			t.Errorf("ADR 0063 %s: %d registrations are left before stopPrefetch, want 1", what, got)
		}
		h.within(schedTestDone(h.s.stopPrefetch), what+": stopPrefetch returns")
		if got := ctx.left(); got != 0 {
			t.Errorf("ADR 0063 %s: %d registrations are left after stopPrefetch, want 0", what, got)
		}
		if err := runCtx.Err(); err != nil {
			t.Errorf("ADR 0063 %s: the run has ended with %v, and a fetch wants it", what, err)
		}
		run.release()
		h.wantBlock(call, fetchJoined, what)
	})
	t.Run("a context that ends later", func(t *testing.T) {
		h := newSchedTest(t, nil)
		ctx, cancel := context.WithCancel(h.ctx)
		defer cancel()
		run, runCtx, call := joinedPrefetch(ctx, h)
		h.within(schedTestDone(h.s.stopPrefetch), what+": stopPrefetch returns")
		cancel()
		if err := runCtx.Err(); err != nil {
			t.Errorf("ADR 0063 %s: the run has ended with %v, and a fetch wants it", what, err)
		}
		run.release()
		h.wantBlock(call, fetchJoined, what)
	})
}

// S20.
func TestSchedulerClose(t *testing.T) {
	const what = "§12, §15 property 46"
	goroutines := runtime.NumGoroutine()
	h := newSchedTest(t, func(c *schedulerConfig) { c.Fetches, c.Uploads = 1, 1 })
	refs := testRefs(seal.KindData, 1, 4)
	h.cache.put(refs[2], plaintext(refs[2], schedTestLen))
	if h.s.closed() {
		t.Errorf("ADR 0063 %s: closed() is true before close", what)
	}

	run, waits := h.held(refs[0]), h.held(refs[1])
	run.ignoresCtx = true
	starter := h.goFetch(h.ctx, run)
	runCtx := h.started(run, what)
	joiner := h.goFetch(h.ctx, run)
	h.untilFetches(what+": 2 waiters", func(c poolCounts) bool { return c.Waiters == 2 })
	waiter := h.goFetch(h.ctx, waits)
	h.untilFetches(what+": the second fetch waits", func(c poolCounts) bool { return c.WaitingDemand == 1 })
	upload := h.goAcquire(h.ctx, 2)
	h.wantSlot(upload, what)
	uploadWaiter := h.goAcquire(h.ctx, 2)
	h.untilUploads(what+": the second upload waits", func(c poolCounts) bool { return c.WaitingDemand == 1 })

	var released, early atomic.Bool
	closeOnce := func() {
		h.s.close()
		if !released.Load() {
			early.Store(true)
		}
	}
	bothClosed := schedTestDone(func() { schedTestAtOnce(closeOnce, closeOnce) })

	h.wantFetchError(starter, fetchStarted, ErrClosed, what)
	h.wantFetchError(joiner, fetchJoined, ErrClosed, what)
	h.wantFetchError(waiter, fetchStarted, ErrClosed, what)
	h.wantNoSlot(uploadWaiter, ErrClosed, what)
	if !h.s.closed() {
		t.Errorf("ADR 0063 %s: closed() is false after a call returned ErrClosed", what)
	}
	// The run is still held here, so only close can have ended its context.
	h.within(runCtx.Done(), what+": close cancels the fetch that runs")
	h.within(upload.ctx.Done(), what+": the context of the upload ends")
	if cause := context.Cause(upload.ctx); cause != ErrClosed {
		t.Errorf("ADR 0063 %s: the cause of the upload's context is %v, want ErrClosed", what, cause)
	}

	released.Store(true)
	run.release()
	upload.release()
	h.within(bothClosed, what+": both close calls return")
	if early.Load() {
		t.Errorf("ADR 0063 %s: close returned while a run and an upload were held", what)
	}
	h.wantRuns(waits, 0, what)
	if fetches, uploads := h.s.counts(); fetches != (poolCounts{}) || uploads != (poolCounts{}) {
		t.Errorf("ADR 0063 %s: after close the counts are %+v and %+v, want 0", what, fetches, uploads)
	}

	cached, fresh := h.open(refs[2]), h.open(refs[3])
	h.wantFetchError(h.goFetch(h.ctx, cached), fetchNone, ErrClosed, what)
	h.wantFetchError(h.goFetch(h.ended(), cached), fetchNone, ErrClosed, what)
	h.wantFetchError(h.goFetch(h.ctx, fresh), fetchNone, ErrClosed, what)
	h.prefetch(h.ctx, cached, prefetchStopped, what)
	h.wantNoSlot(h.goAcquire(h.ctx, 2), ErrClosed, what)
	h.wantNoSlot(h.goAcquire(h.ended(), 2), ErrClosed, what)
	h.wantRuns(fresh, 0, what)
	h.until(what+": no goroutine is left", func() bool { return runtime.NumGoroutine() <= goroutines })
}

// S21.
func TestSchedulerStress(t *testing.T) {
	const (
		what    = "§9, §12, §15 properties 24 and 46"
		fetches = 4
		uploads = 2
		budget  = 100
		workers = 12
		steps   = 300
	)
	// The cache holds few of the blocks, so most are fetched many times.
	h := newSchedTest(t, func(c *schedulerConfig) { c.Cache = newCache(5 * (schedTestLen + 256)) })
	refs := testRefs(seal.KindData, 1, 16)
	needs := make([]int64, len(refs))
	for i := range needs {
		needs[i] = int64(4 * (i + 1))
	}

	var fetching, uploading, progress atomic.Int64
	pause := func() { time.Sleep(time.Duration(rand.Intn(100)) * time.Microsecond) }
	run := func(r Ref) func(context.Context) ([]byte, error) {
		return func(ctx context.Context) ([]byte, error) {
			if n := fetching.Add(1); n > fetches {
				t.Errorf("ADR 0063 %s: %d runs at once, want at most %d", what, n, fetches)
			}
			defer fetching.Add(-1)
			pause()
			if err := ctx.Err(); err != nil && rand.Intn(2) == 0 {
				return nil, err
			}
			return plaintext(r, schedTestLen), nil
		}
	}
	checkError := func(ctx context.Context, call string, err error) {
		if errors.Is(err, ErrClosed) {
			if !h.s.closed() {
				t.Errorf("ADR 0063 %s: %s gives ErrClosed before close", what, call)
			}
			return
		}
		if ctx.Err() == nil || err != ctx.Err() {
			t.Errorf("ADR 0063 %s: %s gives the error %v, and its own context has %v", what, call, err, ctx.Err())
		}
	}
	step := func(ctx context.Context) {
		i := rand.Intn(len(refs))
		switch rand.Intn(5) {
		case 0:
			got := h.s.prefetch(ctx, refs[i], needs[i], run(refs[i]))
			if got < prefetchQueued || got > prefetchQueueFull {
				t.Errorf("ADR 0063 §19: prefetch has the outcome %d", got)
			}
			pause()
		case 1:
			uploadCtx, release, err := h.s.acquire(ctx, needs[i])
			if err != nil {
				if uploadCtx != nil || release != nil {
					t.Errorf("ADR 0063 %s: acquire gives an error and something else", what)
				}
				checkError(ctx, "acquire", err)
				return
			}
			if n := uploading.Add(1); n > uploads {
				t.Errorf("ADR 0063 %s: %d uploads at once, want at most %d", what, n, uploads)
			}
			pause()
			uploading.Add(-1)
			release()
		default:
			data, _, err := h.s.fetch(ctx, refs[i], needs[i], run(refs[i]))
			if err != nil {
				if data != nil {
					t.Errorf("ADR 0063 %s: fetch gives an error and a slice", what)
				}
				checkError(ctx, "fetch", err)
				return
			}
			if !bytes.Equal(data, plaintext(refs[i], schedTestLen)) {
				t.Errorf("ADR 0063 %s: fetch gives wrong bytes", what)
			}
		}
	}
	worker := func() {
		for range steps {
			ctx, cancel := context.WithCancel(h.ctx)
			var timer *time.Timer
			if rand.Intn(2) == 0 {
				timer = time.AfterFunc(time.Duration(rand.Intn(200))*time.Microsecond, cancel)
			}
			step(ctx)
			if timer != nil {
				timer.Stop()
			}
			cancel()
			f, u := h.s.counts()
			if f.Running > fetches || f.RunningPrefetch > fetches/2 || f.Bytes > budget || f.PrefetchBytes > budget/2 ||
				u.Running > uploads || u.Bytes > budget {
				t.Errorf("ADR 0063 %s: a limit does not hold: fetches %+v, uploads %+v", what, f, u)
			}
			progress.Add(1)
		}
	}

	all := make([]func(), workers)
	for i := range all {
		all[i] = worker
	}
	h.calls.Add(1)
	workersDone := schedTestDone(func() {
		defer h.calls.Done()
		schedTestAtOnce(all...)
	})
	h.until(what+": half of the steps", func() bool { return progress.Load() >= workers*steps/2 })
	h.within(schedTestDone(h.s.stopPrefetch), what+": stopPrefetch returns")
	h.until(what+": three quarters of the steps", func() bool { return progress.Load() >= workers*steps*3/4 })
	h.within(schedTestDone(h.s.close), what+": close returns")
	if f, u := h.s.counts(); f != (poolCounts{}) || u != (poolCounts{}) {
		t.Errorf("ADR 0063 %s: after close the counts are %+v and %+v, want 0", what, f, u)
	}
	if n := fetching.Load(); n != 0 {
		t.Errorf("ADR 0063 %s: %d runs are left after close", what, n)
	}
	h.within(workersDone, what+": every call returns")
}

// S22.
func TestSchedulerGivesSlicesWithoutSpareCapacity(t *testing.T) {
	const what = "§6, §9, the slice of a flight"
	for _, budget := range []int64{1 << 20, 0} {
		t.Run(fmt.Sprintf("cache=%d", budget), func(t *testing.T) {
			h := newSchedTest(t, func(c *schedulerConfig) { c.Cache = newCache(budget) })
			run := h.held(testRef(seal.KindData, 1))
			run.spare = true
			calls := []*schedTestFetch{h.goFetch(h.ctx, run)}
			h.started(run, what)
			for range 3 {
				calls = append(calls, h.goFetch(h.ctx, run))
			}
			h.untilFetches(what+": 4 waiters", func(c poolCounts) bool { return c.Waiters == 4 })
			run.release()
			for i, call := range calls {
				outcome := fetchJoined
				if i == 0 {
					outcome = fetchStarted
				}
				h.wantBlock(call, outcome, what)
				if len(call.data) != schedTestLen || cap(call.data) != schedTestLen {
					t.Errorf("ADR 0063 %s: waiter %d has len %d and cap %d, want %d and %d",
						what, i, len(call.data), cap(call.data), schedTestLen, schedTestLen)
				}
			}
		})
	}
}

// S23.
func TestSchedulerACancelMeetsTheEndOfTheFlight(t *testing.T) {
	const what = "§9, a waiter's ctx ends as its flight ends"
	h := newSchedTest(t, nil)
	for i := range 300 {
		run := h.held(testRef(seal.KindData, i))
		ctx, cancel := context.WithCancel(h.ctx)
		call := h.goFetch(ctx, run)
		h.started(run, what)
		schedTestAtOnce(cancel, run.release)
		h.within(call.done, what)
		if call.err == nil {
			h.wantBlock(call, fetchStarted, what)
		} else {
			h.wantFetchError(call, fetchStarted, context.Canceled, what)
		}
	}
	h.untilFetches(what+": the counts end at 0", func(c poolCounts) bool { return c == poolCounts{} })
}

// schedTestSlowCtx is a context whose Done waits until gate is closed, and then returns
// gate. So whoever calls Done sees a context that has ended.
type schedTestSlowCtx struct {
	context.Context
	gate chan struct{}
}

func (c *schedTestSlowCtx) Done() <-chan struct{} {
	<-c.gate
	return c.gate
}

func (c *schedTestSlowCtx) Err() error {
	select {
	case <-c.gate:
		return context.Canceled
	default:
		return nil
	}
}

// S24. This test needs that fetch does not call Done of its context before its flight has
// started. ADR 0063 does not promise that, but there is no other way to make the result and
// the end of the context ready together. A change that calls Done earlier fails this test and
// is not a defect by itself. The test must then be adapted.
func TestSchedulerTheResultWinsOverAnEndedContext(t *testing.T) {
	const what = "§9, if the flight has a result, the waiter gets it"
	h := newSchedTest(t, nil)
	round := func(r Ref) {
		run := h.held(r)
		ctx := &schedTestSlowCtx{Context: context.Background(), gate: make(chan struct{})}
		end := sync.OnceFunc(func() { close(ctx.gate) })
		defer end()
		// If fetch calls Done before its flight starts, or with the mutex held, then nothing
		// moves until Done returns, and counts could wait for ever. So Done returns in the end.
		var late atomic.Bool
		watchdog := time.AfterFunc(schedTestWait/2, func() {
			late.Store(true)
			end()
		})
		defer watchdog.Stop()

		call := h.goFetch(ctx, run)
		const hint = "if fetch now calls ctx.Done() before its flight starts, that is no defect by itself, and this test must be adapted"
		h.started(run, what+" ("+hint+")")
		run.release()
		h.untilFetches(what+": the flight has settled", func(c poolCounts) bool { return c == poolCounts{} })
		if late.Load() {
			t.Fatalf("ADR 0063 %s: the flight did not settle in %v while Done of a waiter's context waited; %s", what, schedTestWait/2, hint)
		}
		end()
		h.wantBlock(call, fetchStarted, what)
	}
	for _, r := range testRefs(seal.KindData, 1, 50) {
		round(r)
	}
}
