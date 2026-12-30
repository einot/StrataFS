package point

// What starts the points of a mount and tries them again, and the clean stop.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §4, §5, §6, §7, §9, §10, §13, §15

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	// defaultInterval is the Config.Interval of 0 (ADR 0009).
	defaultInterval = 5 * time.Second

	// lateTime is how long a point runs until it is late (§9).
	lateTime = 30 * time.Second

	// refreshTime is the time from one idle Refresh to the next (§9).
	refreshTime = 60 * time.Second

	// The longest pause (§5), while a call waits and while none does.
	awaitedPause = 5 * time.Second
	longestPause = 30 * time.Second

	// maxPanicFrames bounds the error of a panic.
	maxPanicFrames = 32
)

// New starts the point, which runs until Stop. The stored root is Store.Durable.
//
// Its only error is ErrInvalid: for a nil Store, Blocks, Hasher or Log, for an Interval, a MaxChunk or a
// MaxDirty that is refused, and for a durable root that no filesystem can have. Then nothing runs,
// Watch was not called, and the caller closes the Store. After nil, Stop closes it.
//
// New does not read the first root directory. The caller has done that (ADR 0067 §7).
func New(c Config) (*Points, error) {
	if c.Interval < 0 {
		return nil, ErrInvalid
	}
	interval := c.Interval
	if interval == 0 {
		interval = defaultInterval
	}

	hints := make(chan struct{}, 1)
	p, err := newPoints(c, func() {
		select {
		case hints <- struct{}{}:
		default: // the driver has not looked yet since the last one
		}
	})
	if err != nil {
		return nil, err
	}
	d := &driver{
		points:   p,
		interval: interval,
		hints:    hints,
		stops:    make(chan context.Context, 1),
		hasEnded: make(chan struct{}),
	}
	p.driver = d
	if !c.ReadOnly {
		d.intervalTimer = p.clock.After(interval)
	}
	d.refreshTimer = p.clock.After(refreshTime)
	c.Store.Watch(listener{points: p})
	go d.run()
	return p, nil
}

// Stop makes the last point (§6), and closes the Store. Every Points needs it, also one whose mount has
// ended. Before it, the caller gives the running calls up to 10 s (ADR 0033 §6).
//
// Stop tries again until every change is stored, ctx has ended, or the mount has ended. So ctx needs a
// deadline, which is 60 s (O7). Stop returns later than that if a call of the Store does not hear the
// end of its ctx.
//
// It returns an error if something is not known to be stored, and the error of Store.Close too. After
// it, each change gets vfs.ErrJukebox. A second call returns what the first did.
func (p *Points) Stop(ctx context.Context) error {
	d := p.driver
	d.stop.Do(func() { d.stopErr = p.stopOnce(ctx) })
	return d.stopErr
}

// stopOnce is Stop, for its first call.
//
// TLA+: docs/tla/NfsDurability.tla FinalCommit
func (p *Points) stopOnce(ctx context.Context) error {
	d := p.driver
	p.store.Quiet()
	d.stops <- ctx
	<-d.hasEnded // no try runs any more, so Close is alone

	lost, unknown := p.sets.Counts()
	stoppedIn, reason := p.howEnded()
	if stoppedIn != phaseSwapping && stoppedIn != phaseDoubt {
		// No swap of the sealed set is open.
		lost, unknown = lost+unknown, 0
	}
	err := p.store.Close(ctx)
	if lost+unknown == 0 {
		return err
	}
	for _, next := range []error{d.lastErr, ctx.Err(), errClosed} {
		if reason == nil {
			reason = next
		}
	}
	return errors.Join(err, fmt.Errorf("%d changes are lost, and %d are not known to be stored: %w", lost, unknown, reason))
}

// driver is the one goroutine that starts the tries of a mount and does what follows them.
// So it is the point lock of §2. It waits for nothing but its next event.
//
// Exemption E30 (docs/adr/exemptions.md) covers what it notes beside the three machines:
// the try and the timers that run, isRefreshing, isIntervalOver, isRefreshDue, isPausing,
// failures and stopCtx.
type driver struct {
	points   *Points
	interval time.Duration

	hints    chan struct{}        // has room for one
	stops    chan context.Context // the ctx of Stop, one time
	hasEnded chan struct{}        // closed when the driver has ended

	stop    sync.Once
	stopErr error // of Stop. Only stop guards it

	// From here on only the goroutine of the driver uses the fields, and Stop after
	// hasEnded is closed. But while a try runs, its goroutine has point.

	// The try. results is nil if none runs. follow does what comes after it.
	results chan tryResult
	tryCtx  context.Context
	follow  func(tryResult)

	isRefreshing bool // the try is an idle Refresh, which a point that is due cuts off

	// The point that runs or is in doubt, and the number of its set. It has no set in a
	// doubt that an idle Refresh began.
	point  pointRun
	number uint64

	// Each timer is nil if nobody waits for it.
	intervalTimer <-chan time.Time
	lateTimer     <-chan time.Time
	pauseTimer    <-chan time.Time
	refreshTimer  <-chan time.Time

	isIntervalOver bool // since the last seal
	isRefreshDue   bool // refreshTimer has fired

	isPausing   bool
	pauseBegan  time.Time
	pauseLength time.Duration

	failures int // the tries in a row that stored nothing

	// lastErr is the error of the last try. It is nil if that stored its point, and also
	// after a Settle of an idle doubt that gave nil.
	lastErr error

	stopCtx  context.Context // nil until Stop
	stopDone <-chan struct{} // its Done, until the driver has heard of it
}

// tryResult is how a try has ended.
type tryResult struct {
	outcome outcome
	err     error
	isCut   bool // the driver had ended its ctx before it returned
}

// run is the driver. A panic here ends strata, since the sets can be half changed (§13).
// The close of hasEnded is no defer, so that a Stop stays blocked after a panic until the
// process has ended.
//
// TLA+: docs/tla/NfsDurability.tla FinalCommit
func (d *driver) run() {
	for !d.isDone() {
		d.startNext()
		d.await()
	}
	d.points.shut()
	close(d.hasEnded)
}

// await deals with one event. Every rule that can start something is asked after each
// event, so an event only notes what it says.
//
// TLA+: docs/tla/NfsDurability.tla CommitterStop
func (d *driver) await() {
	select {
	case <-d.hints:
	case <-d.intervalTimer:
		d.intervalTimer, d.isIntervalOver = nil, true
	case <-d.lateTimer:
		d.lateTimer = nil
		d.noteLate()
	case <-d.pauseTimer:
		d.endPause()
	case <-d.refreshTimer:
		d.refreshTimer, d.isRefreshDue = nil, true
	case r := <-d.results:
		d.endTry(r)
	case ctx := <-d.stops:
		d.stopCtx, d.stopDone = ctx, ctx.Done()
		d.endPause()
	case <-d.stopDone:
		d.stopDone = nil // it stays closed
		d.points.cutTry()
	}
}

// isDone says whether the clean stop has nothing more to do. It comes after the result of
// the try, so that no call of the Store runs beside Close.
func (d *driver) isDone() bool {
	if d.stopCtx == nil || d.results != nil {
		return false
	}
	if d.isStopOver() || d.points.isOver() {
		return true
	}
	return d.hasNoChange()
}

// hasNoChange says whether both sets are empty.
func (d *driver) hasNoChange() bool {
	live, sealed := d.points.sets.Counts()
	return live+sealed == 0
}

// isStopOver says whether the time of the clean stop has passed. Then no try starts.
func (d *driver) isStopOver() bool {
	return d.stopCtx != nil && d.stopCtx.Err() != nil
}

// startNext starts the try that is due, and asks for the timers that have to begin again.
func (d *driver) startNext() {
	p := d.points
	if p.isOver() {
		d.dropAll()
		return
	}
	if p.Mutable() {
		d.startNextPoint() // a read-only mount has no points
	}
	// A point comes first, since it would only cut the Refresh off.
	if d.isRefreshDue {
		d.isRefreshDue = false
		d.startRefresh()
	}
	// The result is waited for as that of any other try, and then the point starts. A stop
	// also cuts off the Settle of an idle doubt if nothing is left to store. A point or a
	// sealed set always has a change, so they go on.
	if d.isRefreshing && (d.stopCtx != nil || d.isPointDue()) || d.stopCtx != nil && d.hasNoChange() {
		p.cutTry()
	}
}

// startNextPoint starts the point or the end of a doubt that is due.
func (d *driver) startNextPoint() {
	p := d.points
	if live, _ := p.sets.Counts(); d.isIntervalOver && live == 0 {
		d.isIntervalOver = false
		d.intervalTimer = p.clock.After(d.interval)
	}
	d.shortenPause()
	if d.results != nil || d.isPausing || d.isStopOver() {
		return
	}
	switch p.phaseNow() {
	case phaseIdle:
		if d.isPointDue() {
			d.startPoint()
		}
	case phaseDoubt:
		if d.point.set == nil {
			d.startSettle() // an idle Refresh began the doubt
			return
		}
		d.start(func(ctx context.Context) (outcome, error) { return p.settle(ctx, &d.point) }, d.afterSettle)
	}
}

// dropAll is for a mount that has ended: nothing starts any more, and nobody waits for a
// timer. A try that still runs has the point.
func (d *driver) dropAll() {
	d.intervalTimer, d.lateTimer, d.refreshTimer = nil, nil, nil
	d.endPause()
	if d.results == nil {
		d.point = pointRun{}
	}
}

// isPointDue says whether the live set has a change and there is a reason for a point.
func (d *driver) isPointDue() bool {
	p := d.points
	if live, _ := p.sets.Counts(); live == 0 {
		return false
	}
	return d.isIntervalOver || d.stopCtx != nil || p.isWanted() || p.budget.Waiting() > 0 || p.health.State() == healthFailing
}

// startPoint seals the live set and starts its point.
//
// TLA+: docs/tla/ConsistencyPoint.tla Seal
// TLA+: docs/tla/TreeData.tla Seal
// TLA+: docs/tla/NfsDurability.tla Tick
func (d *driver) startPoint() {
	p := d.points
	set := p.sets.Seal()
	if set == nil {
		return
	}
	if !p.firePhase(phaseSeal) {
		return // the mount has ended, and the set stays sealed
	}
	d.point, d.number = pointRun{set: set, fire: p.firePhase}, set.Number()
	d.isIntervalOver = false
	d.intervalTimer = p.clock.After(d.interval)
	d.lateTimer = p.clock.After(lateTime)
	d.start(func(ctx context.Context) (outcome, error) { return p.advance(ctx, &d.point) }, d.afterAdvance)
}

// start runs do in a goroutine of its own. follow gets the result, in the driver, unless
// the mount has ended by then.
func (d *driver) start(do func(context.Context) (outcome, error), follow func(tryResult)) {
	ctx, results := d.points.beginTry(), make(chan tryResult, 1)
	d.tryCtx, d.results, d.follow = ctx, results, follow
	go func() {
		var r tryResult
		hasReturned := false
		defer func() {
			if !hasReturned {
				r = tryResult{outcome: outcomeFault, err: panicError(recover())}
			}
			results <- r
		}()
		r.outcome, r.err = do(ctx)
		hasReturned = true
	}()
}

// panicError is the error of a try that did not return. v is nil for a runtime.Goexit. It
// has only the type of v, and the frames without their arguments: the value and a
// traceback can show file data. Only the deferred function of a try calls it.
func panicError(v any) error {
	what := "runtime.Goexit"
	if v != nil {
		what = fmt.Sprintf("%T", v)
	}
	pcs := make([]uintptr, maxPanicFrames)
	pcs = pcs[:runtime.Callers(3, pcs)]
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
	return fmt.Errorf("a try did not return: %s at %s", what, strings.Join(trace, ", "))
}

// endTry takes the result of the try, and does what follows it.
func (d *driver) endTry(r tryResult) {
	r.isCut = d.tryCtx.Err() != nil
	d.points.forgetTry()
	follow := d.follow
	d.results, d.tryCtx, d.follow = nil, nil, nil
	d.lateTimer, d.isRefreshing = nil, false
	if !d.points.isOver() {
		follow(r)
	}
}

func (d *driver) afterAdvance(r tryResult) {
	d.afterPoint(r, false)
}

func (d *driver) afterSettle(r tryResult) {
	d.afterPoint(r, true)
}

// afterPoint follows a try of a point. If the first event is not fired, the mount has
// ended, and nothing else is done. If the mount ends later, the end of the point still
// runs, since half of it is of no use.
//
// TLA+: docs/tla/ConsistencyPoint.tla Swap, Settle, End, GiveBack
// TLA+: docs/tla/TreeData.tla SwapDoubt, End, GiveBack
// TLA+: docs/tla/NfsDurability.tla OwnCommit, Tick
func (d *driver) afterPoint(r tryResult, wasInDoubt bool) {
	p := d.points
	switch r.outcome {
	case outcomeStored:
		if !p.firePhase(phaseEnd) {
			return
		}
		p.end(&d.point, r.outcome)
		p.fireHealth(healthPointStored)
		p.answer(d.number)
		p.letGo()
		failures := d.failures
		d.failures, d.lastErr = 0, nil
		if failures > 0 {
			p.log.Info("a consistency point is stored again", "set", d.number, "failures", failures)
		}
	case outcomeNotStored:
		if !p.firePhase(phaseGiveBack) {
			return
		}
		p.fireHealth(healthPointFailed)
		p.end(&d.point, r.outcome)
		p.letGo()
		d.noteFailure(r, "a consistency point was not stored; its changes stay, and it is tried again")
	case outcomeInDoubt:
		if wasInDoubt {
			d.noteFailure(r, "") // internal/volume has logged the read
			return
		}
		if !p.firePhase(phaseSwapDoubt) {
			return
		}
		p.fireHealth(healthDoubtBegan)
		d.noteFailure(r, "a consistency point is in doubt; its changes stay until a read of fsinfo decides")
	default:
		p.endMount(r.err)
	}
}

// noteFailure counts a try that stored nothing, logs it, and begins the pause. It logs
// nothing without a message, and for a try that was cut off.
func (d *driver) noteFailure(r tryResult, message string) {
	p := d.points
	d.failures++
	d.lastErr = r.err
	if p.isOver() {
		return // the line of the end says it, and there is no next try
	}
	if message != "" && !r.isCut {
		p.log.Warn(message, "set", d.number, "failures", d.failures, "err", r.err)
	}
	if d.isStopOver() {
		return // there is no next try to wait for
	}
	d.isPausing, d.pauseBegan = true, p.clock.Now()
	d.pauseLength = pauseAfter(d.failures, d.isAwaited())
	d.pauseTimer = p.clock.After(d.pauseLength)
}

// noteLate says that a point has run for 30 s. The point goes on.
func (d *driver) noteLate() {
	p := d.points
	// The result can be there already, and then the point is not late.
	if len(d.results) > 0 || p.isOver() {
		return
	}
	p.fireHealth(healthPointLate)
	p.log.Info("a consistency point has run for 30 s; new calls that would wait for one are held", "set", d.number)
}

// isAwaited says whether a call waits, or the clean stop.
func (d *driver) isAwaited() bool {
	return d.stopCtx != nil || d.points.callsWait() > 0 || d.points.budget.Waiting() > 0
}

// shortenPause ends a long pause 5 s after it began, if a call has begun to wait since.
func (d *driver) shortenPause() {
	if !d.isPausing || d.pauseLength <= awaitedPause || !d.isAwaited() {
		return
	}
	left := awaitedPause - d.points.clock.Now().Sub(d.pauseBegan)
	if left <= 0 {
		d.endPause()
		return
	}
	d.pauseLength = awaitedPause
	d.pauseTimer = d.points.clock.After(left)
}

func (d *driver) endPause() {
	d.isPausing, d.pauseTimer = false, nil
}

// pauseAfter is the pause after so many tries in a row that stored nothing (§5). failures is at least 1.
func pauseAfter(failures int, isAwaited bool) time.Duration {
	longest := longestPause
	if isAwaited {
		longest = awaitedPause
	}
	pause := time.Second
	for n := 1; n < failures && pause < longest; n++ {
		pause *= 2
	}
	return min(pause, longest)
}
