package block

// The scheduler: it joins the fetches of one block into one flight, gives
// fetches and uploads their slots and memory, and ends them all at shutdown.
// The rules of admission are the pool's. Here are the lock, the goroutines and
// the contexts.
//
// Spec: docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §9, §12, §19

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"slices"
	"sync"

	"strata/internal/fsm"
)

type layerPhase uint32

const (
	layerServing layerPhase = iota + 1
	layerQuiet
	layerClosed
)

type layerEvent uint8

const (
	layerStopPrefetch layerEvent = iota + 1
	layerClose
)

var layerPhases = fsm.NewTable("layerPhase",
	fsm.Edge[layerPhase, layerEvent]{From: layerServing, On: layerStopPrefetch, To: layerQuiet},
	fsm.Edge[layerPhase, layerEvent]{From: layerQuiet, On: layerStopPrefetch, To: layerQuiet},
	fsm.Edge[layerPhase, layerEvent]{From: layerClosed, On: layerStopPrefetch, To: layerClosed},
	fsm.Edge[layerPhase, layerEvent]{From: layerServing, On: layerClose, To: layerClosed},
	fsm.Edge[layerPhase, layerEvent]{From: layerQuiet, On: layerClose, To: layerClosed},
	fsm.Edge[layerPhase, layerEvent]{From: layerClosed, On: layerClose, To: layerClosed})

func (p layerPhase) String() string {
	switch p {
	case layerServing:
		return "Serving"
	case layerQuiet:
		return "Quiet"
	case layerClosed:
		return "Closed"
	}
	return fmt.Sprintf("layerPhase(%d)", uint32(p))
}

func (e layerEvent) String() string {
	switch e {
	case layerStopPrefetch:
		return "StopPrefetch"
	case layerClose:
		return "Close"
	}
	return fmt.Sprintf("layerEvent(%d)", uint8(e))
}

// fetchOutcome is how a fetch began, whatever its result.
type fetchOutcome uint8

const (
	fetchNone fetchOutcome = iota + 1
	fetchHit
	fetchJoined
	fetchStarted
)

// prefetchOutcome is what became of a prefetch. prefetchJoined also stands for
// a request that the flight had no room to keep.
type prefetchOutcome uint8

const (
	prefetchQueued prefetchOutcome = iota + 1
	prefetchJoined
	prefetchCached
	prefetchEnded
	prefetchStopped
	prefetchNoShare
	prefetchTooLarge
	prefetchQueueFull
)

// errFetchPanicked is the result of a fetch whose code did not return. It says
// nothing of the panic's value, which can hold plaintext.
var errFetchPanicked = errors.New("the code of a block fetch did not return")

// maxPanicFrames bounds the record of a panic.
const maxPanicFrames = 32

// schedulerConfig holds resolved values. No default is applied.
type schedulerConfig struct {
	Cache             *cache
	Log               *slog.Logger // nil logs nothing
	Fetches           int
	FetchBytes        int64
	WaitingPrefetches int
	Uploads           int
	UploadBytes       int64
}

// scheduler runs the flights of one layer.
//
// mu guards both pools, joinable, every transfer and every Fire of layerPhase.
// The phase and the flights change in one hold, or a request could start after
// close had returned. The cache's mutex may be taken under mu. The code of a
// flight, the logger, the cancellation of a context and every wait may not come
// under it: hold sees to the logger and the cancellations.
//
// wg counts the goroutines of the fetches, the uploads that hold a slot, and
// the registrations of prefetch requests. It grows only in a hold in which the
// phase is not Closed, so never while close waits for its end.
//
// closing is closed once, in the hold in which the phase first becomes Closed.
// It wakes a Store that waits for another one. The scheduler does not know such
// a call, and wg does not count it, since it makes no request.
type scheduler struct {
	cache   *cache
	log     *slog.Logger
	wg      sync.WaitGroup
	closing chan struct{}

	mu         sync.Mutex
	layerPhase *fsm.Atomic[layerPhase, layerEvent]
	fetches    *pool
	uploads    *pool
	joinable   map[Ref]*transfer
}

// transfer is the scheduler's side of one flight: a fetch, or an upload, which
// has no run.
type transfer struct {
	flight *flight
	ref    Ref
	run    func(context.Context) ([]byte, error)

	// A fetch gets its context when it starts. An upload brings its own.
	ctx    context.Context
	cancel context.CancelCauseFunc

	// The result of a fetch, or the grant of an upload. It is fixed once, and
	// done is closed with it.
	done     chan struct{}
	resolved bool
	data     []byte
	err      error

	requests []*prefetchRequest
	released bool // an upload has given its slot back
}

// prefetchRequest is the registration of one kept request on its context.
type prefetchRequest struct {
	stop func() bool
}

func newScheduler(c schedulerConfig) *scheduler {
	return &scheduler{
		cache:      c.Cache,
		log:        c.Log,
		closing:    make(chan struct{}),
		layerPhase: fsm.NewAtomic(layerPhases, layerServing),
		fetches:    newPool(c.Fetches, c.FetchBytes, c.WaitingPrefetches),
		uploads:    newPool(c.Uploads, c.UploadBytes, 0),
		joinable:   make(map[Ref]*transfer),
	}
}

// aftermath is what a hold leaves to be done once mu is released.
type aftermath struct {
	cancels []context.CancelCauseFunc
	cause   error // nil is context.Canceled
	errs    []error
}

// fail keeps an error of a machine, if it is one. None can happen, so the hold
// goes on and the error is only logged.
func (a *aftermath) fail(err error) {
	if err != nil {
		a.errs = append(a.errs, err)
	}
}

// hold runs do under mu, and then does what it left.
func (s *scheduler) hold(do func(out *aftermath)) {
	var out aftermath
	func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		do(&out)
	}()
	for _, cancel := range out.cancels {
		cancel(out.cause)
	}
	for _, err := range out.errs {
		s.logIllegal(err)
	}
}

// resolve fixes the result of t and wakes its waiters. Only the first call
// counts, and no other code closes done. mu must be held.
func (t *transfer) resolve(data []byte, err error) {
	if t.resolved {
		return
	}
	t.resolved = true
	t.data, t.err = data, err
	close(t.done)
}

// carryLocked does what a pool's step says, in the hold that made the step.
func (s *scheduler) carryLocked(step poolStep, out *aftermath) {
	for _, f := range step.Start {
		t := f.owner
		s.wg.Add(1)
		if t.run == nil {
			t.resolve(nil, nil) // the upload has its slot
			continue
		}
		// The flight serves every caller that joins it, so its context is no
		// caller's.
		t.ctx, t.cancel = context.WithCancelCause(context.Background())
		go s.runFetch(t)
	}
	for _, f := range step.Cancel {
		s.forgetLocked(f.owner)
		out.cancels = append(out.cancels, f.owner.cancel)
	}
	for _, f := range step.Drop {
		s.forgetLocked(f.owner)
	}
}

// forgetLocked makes t impossible to join, and drops its registrations. A newer
// flight of the same block can be in the map: that one stays.
func (s *scheduler) forgetLocked(t *transfer) {
	if s.joinable[t.ref] == t {
		delete(s.joinable, t.ref)
	}
	s.dropRequestsLocked(t)
}

// dropRequestsLocked ends every registration of t. Where stop returns false,
// the function has begun: it finds itself forgotten, and calls wg.Done.
func (s *scheduler) dropRequestsLocked(t *transfer) {
	for _, req := range t.requests {
		if req.stop() {
			s.wg.Done()
		}
	}
	t.requests = nil
}

// keepRequestLocked makes the end of ctx take one request away from t. mu keeps
// the function from looking for req before it is there.
func (s *scheduler) keepRequestLocked(ctx context.Context, t *transfer) {
	req := &prefetchRequest{}
	s.wg.Add(1)
	req.stop = context.AfterFunc(ctx, func() {
		defer s.wg.Done()
		s.endRequest(t, req)
	})
	t.requests = append(t.requests, req)
}

// endRequest takes req away from t, unless it is already forgotten.
func (s *scheduler) endRequest(t *transfer, req *prefetchRequest) {
	s.hold(func(out *aftermath) {
		i := slices.Index(t.requests, req)
		if i < 0 {
			return
		}
		t.requests = slices.Delete(t.requests, i, i+1)
		step, err := s.fetches.leavePrefetch(t.flight)
		out.fail(err)
		s.carryLocked(step, out)
	})
}

// newFetchLocked ties a new flight to its block. It comes before the step that
// made the flight is carried out, since that step can start it.
func (s *scheduler) newFetchLocked(f *flight, r Ref, run func(context.Context) ([]byte, error)) *transfer {
	t := &transfer{flight: f, ref: r, run: run, done: make(chan struct{})}
	f.owner = t
	s.joinable[r] = t
	return t
}

// fetch returns the plaintext of r: from the cache, from the flight of another
// caller, or from a new one with the code run. run has a goroutine of its own
// and holds no lock. It must not call the scheduler.
func (s *scheduler) fetch(ctx context.Context, r Ref, need int64, run func(context.Context) ([]byte, error)) ([]byte, fetchOutcome, error) {
	var (
		t       *transfer
		data    []byte
		outcome = fetchNone
		err     error
	)
	s.hold(func(out *aftermath) {
		if s.closed() {
			err = ErrClosed
			return
		}
		// The cache is read in the hold that looks for a flight. Otherwise a
		// flight that ends in between would be missed in both places.
		if hit, ok := s.cache.get(r); ok {
			data, outcome = hit, fetchHit
			return
		}
		if err = ctx.Err(); err != nil {
			return
		}
		if joined, ok := s.joinable[r]; ok {
			step, joinErr := s.fetches.joinDemand(joined.flight)
			out.fail(joinErr)
			s.carryLocked(step, out)
			if joinErr == nil {
				t, outcome = joined, fetchJoined
				return
			}
			// A flight that does not count this caller could leave it waiting,
			// so it gets one of its own.
		}
		f, step, demandErr := s.fetches.demand(need)
		out.fail(demandErr)
		t, outcome = s.newFetchLocked(f, r, run), fetchStarted
		s.carryLocked(step, out)
	})
	if t == nil {
		return data, outcome, err
	}

	select {
	case <-t.done:
	case <-ctx.Done():
		left := false
		s.hold(func(out *aftermath) {
			if t.resolved {
				return
			}
			left = true
			step, leaveErr := s.fetches.leaveDemand(t.flight)
			out.fail(leaveErr)
			s.carryLocked(step, out)
		})
		if left {
			return nil, outcome, ctx.Err()
		}
	}
	return t.data, outcome, t.err
}

// prefetch asks for r without waiting for it. The request lasts until ctx ends,
// prefetch stops or the flight ends.
func (s *scheduler) prefetch(ctx context.Context, r Ref, need int64, run func(context.Context) ([]byte, error)) prefetchOutcome {
	var outcome prefetchOutcome
	s.hold(func(out *aftermath) {
		if s.layerPhase.State() != layerServing {
			outcome = prefetchStopped
			return
		}
		if _, ok := s.cache.get(r); ok {
			outcome = prefetchCached
			return
		}
		if ctx.Err() != nil {
			outcome = prefetchEnded
			return
		}
		if t, ok := s.joinable[r]; ok {
			kept, err := s.fetches.joinPrefetch(t.flight)
			out.fail(err)
			if kept {
				s.keepRequestLocked(ctx, t)
			}
			outcome = prefetchJoined
			return
		}
		f, made, step, err := s.fetches.prefetch(need)
		out.fail(err)
		outcome = made
		if f != nil {
			s.keepRequestLocked(ctx, s.newFetchLocked(f, r, run))
		}
		s.carryLocked(step, out)
	})
	return outcome
}

// runFetch is the goroutine of one fetch. What must happen whatever run does is
// deferred: run can panic, or end the goroutine with runtime.Goexit.
func (s *scheduler) runFetch(t *transfer) {
	defer s.wg.Done()
	defer t.cancel(nil)

	var data []byte
	err := errFetchPanicked
	defer func() {
		s.hold(func(out *aftermath) {
			step, settleErr := s.fetches.settle(t.flight)
			out.fail(settleErr)
			t.resolve(data, err)
			s.forgetLocked(t)
			s.carryLocked(step, out)
		})
	}()

	returned := false
	defer func() {
		if returned {
			return
		}
		pcs := make([]uintptr, maxPanicFrames)
		pcs = pcs[:runtime.Callers(2, pcs)]
		s.logPanic(t.ref, recover(), pcs)
	}()

	got, runErr := t.run(t.ctx)
	returned = true
	if runErr != nil {
		err = runErr
		return
	}
	// An abandoned flight that succeeds is cached too: the block is good, and
	// the request is paid for.
	data, err = s.cache.put(t.ref, got), nil
}

// acquire waits for an upload slot and need bytes. The caller works under
// uploadCtx, which close cancels, and calls release when its work has returned.
// With an error it holds nothing, and both are nil.
func (s *scheduler) acquire(ctx context.Context, need int64) (uploadCtx context.Context, release func(), err error) {
	granted, cancel := context.WithCancelCause(ctx)
	t := &transfer{ctx: granted, cancel: cancel, done: make(chan struct{})}
	s.hold(func(out *aftermath) {
		if s.closed() {
			err = ErrClosed
			return
		}
		if err = ctx.Err(); err != nil {
			return
		}
		f, step, demandErr := s.uploads.demand(need)
		out.fail(demandErr)
		t.flight, f.owner = f, t
		s.carryLocked(step, out)
	})
	if err != nil {
		cancel(nil)
		return nil, nil, err
	}

	select {
	case <-t.done:
		err = t.err
	case <-ctx.Done():
		giveBack := false
		s.hold(func(out *aftermath) {
			if t.resolved {
				err = t.err
				giveBack = err == nil
				return
			}
			step, leaveErr := s.uploads.leaveDemand(t.flight)
			out.fail(leaveErr)
			s.carryLocked(step, out)
		})
		if giveBack {
			s.release(t)
		}
		if err == nil {
			err = ctx.Err()
		}
	}
	if err != nil {
		cancel(nil)
		return nil, nil, err
	}
	return granted, func() { s.release(t) }, nil
}

// release gives the slot of an upload back. Only the first call acts.
func (s *scheduler) release(t *transfer) {
	first := false
	s.hold(func(out *aftermath) {
		if t.released {
			return
		}
		t.released, first = true, true
		step, err := s.uploads.settle(t.flight)
		out.fail(err)
		s.carryLocked(step, out)
	})
	if first {
		t.cancel(nil)
		s.wg.Done()
	}
}

// stopPrefetch withdraws every prefetch request and refuses new ones. It does
// not wait for the flights that it cancels.
func (s *scheduler) stopPrefetch() {
	s.hold(func(out *aftermath) {
		_, _, err := s.layerPhase.Fire(layerStopPrefetch)
		out.fail(err)
		for _, t := range s.joinable {
			s.dropRequestsLocked(t)
		}
		step, err := s.fetches.withdrawPrefetches()
		out.fail(err)
		s.carryLocked(step, out)
	})
}

// close refuses every later call, gives ErrClosed to every call that waits, and
// cancels what runs. It returns when all of that has ended.
func (s *scheduler) close() {
	s.hold(func(out *aftermath) {
		out.cause = ErrClosed
		from, _, err := s.layerPhase.Fire(layerClose)
		out.fail(err)
		if err == nil && from != layerClosed {
			close(s.closing)
		}
		for _, t := range s.joinable {
			t.resolve(nil, ErrClosed)
			s.forgetLocked(t)
		}
		step, err := s.fetches.withdrawAll()
		out.fail(err)
		s.carryLocked(step, out)

		step, err = s.uploads.withdrawAll()
		out.fail(err)
		s.carryLocked(step, out)
		for _, f := range step.Drop {
			f.owner.resolve(nil, ErrClosed)
		}
	})
	s.wg.Wait()
}

// closed reads the phase without mu.
func (s *scheduler) closed() bool {
	return s.layerPhase.State() == layerClosed
}

// counts returns what both pools hold at one moment.
func (s *scheduler) counts() (fetches, uploads poolCounts) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fetches.counts(), s.uploads.counts()
}

// logPanic records that the code of a fetch did not return. v is nil for a
// runtime.Goexit. Only the type of v is logged, and the frames without their
// arguments: the value and a traceback can show plaintext.
func (s *scheduler) logPanic(r Ref, v any, pcs []uintptr) {
	what := "runtime.Goexit"
	if v != nil {
		what = fmt.Sprintf("%T", v)
	}
	var trace []string
	if len(pcs) > 0 {
		frames := runtime.CallersFrames(pcs)
		for len(trace) < maxPanicFrames {
			frame, more := frames.Next()
			trace = append(trace, fmt.Sprintf("%s %s:%d", frame.Function, frame.File, frame.Line))
			if !more {
				break
			}
		}
	}
	writeRecord(s.log, slog.LevelError, "block fetch panicked",
		"key", r.Key(), "kind", r.Kind.String(), "panic", what, "frames", trace)
}

// logIllegal records a transition that a table refused, with the keys of ADR
// 0014 §9. An error without an IllegalError is a pool's own, which has no event.
func (s *scheduler) logIllegal(err error) {
	var layer *fsm.IllegalError[layerPhase, layerEvent]
	if errors.As(err, &layer) {
		writeRecord(s.log, slog.LevelError, "illegal transition",
			"machine", layer.Machine, "from", layer.From.String(), "event", layer.On.String(), "err", err)
		return
	}
	var fl *fsm.IllegalError[flightPhase, flightEvent]
	if errors.As(err, &fl) {
		writeRecord(s.log, slog.LevelError, "illegal transition",
			"machine", fl.Machine, "from", fl.From.String(), "event", fl.On.String(), "err", err)
		return
	}
	writeRecord(s.log, slog.LevelError, "illegal transition", "machine", flightPhases.Name(), "err", err)
}

// writeRecord writes every record of the package, with no lock held. A nil log
// logs nothing. A logger that panics must not keep a flight from ending, or turn
// a good block into an error, so its panic is dropped.
func writeRecord(log *slog.Logger, level slog.Level, msg string, args ...any) {
	if log == nil {
		return
	}
	defer func() { _ = recover() }()
	log.Log(context.Background(), level, msg, args...)
}
