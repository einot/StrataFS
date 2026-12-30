package point

// The waits of a call that are not for the bucket: for a point that stores its change,
// and before the change while the store fails.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §6, §9, §10, §13

import (
	"context"
	"errors"
	"time"

	"strata/internal/vfs"
)

// waitTime is the clock of a call that waits for a point (§9). It starts with the call.
const waitTime = 2 * time.Minute

var (
	errReadOnly      = errors.New("the mount is read-only")
	errStoresNothing = errors.New("the mount stores nothing more")
	errClosed        = errors.New("the mount is closed")

	// errHeld says that Apply found the store Failing. It never leaves Step.
	errHeld = errors.New("the call is held until the store answers")
)

// Mutable is true in Writable alone. ACCESS asks it. The mode can change right after it, so only Enter
// and Step decide about a change.
func (p *Points) Mutable() bool {
	return p.mode.State() == mountWritable
}

// gate asks mayChange. The error is that of a call that is refused, and nil for gateOpen
// and gateHeld. It takes no lock, so it can run under the gate of the sets.
func (p *Points) gate() (gateVerdict, error) {
	mode := p.mode.State()
	verdict := mayChange(mode, p.health.State())
	switch {
	case verdict == gateOpen, verdict == gateHeld:
		return verdict, nil
	case verdict == gateClosed:
		return verdict, withCause(vfs.ErrJukebox, errClosed)
	case mode == mountReadOnly:
		return verdict, withCause(vfs.ErrROFS, errReadOnly)
	}
	return verdict, withCause(vfs.ErrROFS, errStoresNothing)
}

// passGate asks the gate, and waits while it holds the call. The call has no lock. It
// keeps its room and its blocks.
func (a *Pass) passGate() error {
	p := a.points
	isCounted := false
	defer func() {
		if isCounted {
			p.endWait()
		}
	}()
	for {
		// The channel comes before the gate. So a change after the look closes it.
		_, _, changed := p.look(0)
		verdict, err := p.gate()
		if err != nil {
			return err
		}
		if !a.isHeldBy(verdict) {
			return nil
		}
		if err := a.ended(); err != nil {
			return err
		}
		if !isCounted {
			isCounted = true
			p.beginWait(0)
			p.hint()
		}
		select {
		case <-changed:
		case <-a.ctx.Done():
			if err := a.ended(); err != nil {
				return err
			}
			return withCause(vfs.ErrJukebox, a.ctx.Err())
		}
	}
}

// isHeldBy says whether the call may not go on yet. One that will not wait for a point
// goes on.
func (a *Pass) isHeldBy(verdict gateVerdict) bool {
	return verdict == gateHeld && a.call.Waits
}

// mayApply is asked in the hold of the gate of the sets, just before the change.
func (a *Pass) mayApply() error {
	verdict, err := a.points.gate()
	if err != nil {
		return err
	}
	if a.isHeldBy(verdict) {
		return errHeld
	}
	return nil
}

// Wait returns nil only if the step is durable.
//
// An error does not undo the change, and a later point can still store it. The error is vfs.ErrIO if 2
// minutes have passed since Enter began, if ctx has ended, or if the mount is closed. For a Repeatable
// call it is vfs.ErrJukebox in these three cases. While the mount is Diverged or Halted, it is
// vfs.ErrIO for every call, and no point comes any more. After Stop such a mount is closed too, and
// the rule for a closed mount holds.
//
// It needs no goroutine. The timer that it leaves behind is a channel that nobody else
// has.
func (p *Points) Wait(ctx context.Context, t Ticket) error {
	if t.set == 0 {
		return nil
	}
	w := &wait{points: p, caller: ctx, set: t.set, start: t.start, late: vfs.ErrIO}
	if t.repeatable {
		w.late = vfs.ErrJukebox
	}
	left := waitTime - p.clock.Now().Sub(t.start)
	return w.run(p.clock.After(max(left, 0)))
}

// Flush is COMMIT: it waits for all that the sets have now.
//
// In a mount that is Diverged or Halted it returns vfs.ErrIO, also if no change is left. It returns
// vfs.ErrJukebox if the mount is closed, if no permit comes in 1 s, if ctx ends, or after 2 minutes.
func (p *Points) Flush(ctx context.Context) error {
	// Before the wait begins, an ended mount counts also if every set was stored (§13).
	if err := waitEnd(p.mode.State(), vfs.ErrJukebox); err != nil {
		return err
	}
	set := p.sets.Newest()
	if isStored, _, _ := p.look(set); isStored {
		return nil // also for 0, which is no change
	}

	w := &wait{points: p, caller: ctx, set: set, start: p.clock.Now(), late: vfs.ErrJukebox}
	timer := p.clock.After(waitTime)
	if p.permit != nil {
		if err := p.takeFlushPermit(ctx, p.clock.After(permitTime)); err != nil {
			if _, isOver, end := w.look(); isOver {
				return end
			}
			return withCause(vfs.ErrJukebox, err)
		}
	}
	return w.run(timer)
}

// takeFlushPermit waits for a permit that is not bulk. The call keeps it until its reply.
func (p *Points) takeFlushPermit(ctx context.Context, timer <-chan time.Time) error {
	timed, stop := until(ctx, timer, p.ended)
	defer stop()
	err := p.permit(timed, false)
	if err != nil && timed.Err() != nil {
		// Err says only that the context was cancelled.
		err = context.Cause(timed)
	}
	return err
}

// wait is one call that waits until a set is durable.
type wait struct {
	points *Points
	caller context.Context
	set    uint64
	start  time.Time  // of the clock of the call
	late   vfs.Status // of a call that ends without an answer: vfs.ErrJukebox if the client can send it again

	hasFired bool // the timer. It can be ahead of Now
}

// run waits. timer fires at the end of the clock.
func (w *wait) run(timer <-chan time.Time) error {
	p := w.points
	isCounted := false
	defer func() {
		if isCounted {
			p.endWait()
		}
	}()
	for {
		changed, isOver, err := w.look()
		if isOver {
			return err
		}
		if !isCounted {
			isCounted = true
			p.beginWait(w.set)
			p.hint()
		}
		select {
		case <-changed:
		case <-timer:
			w.hasFired = true
		case <-w.caller.Done():
		}
	}
}

// look says whether the wait is over, and how, by the table of §13. A set that was stored
// comes first, whatever has ended since.
//
// TLA+: docs/tla/ConsistencyPoint.tla Reply
// TLA+: docs/tla/NfsDurability.tla OwnCommit, OwnCommitFails
func (w *wait) look() (changed <-chan struct{}, isOver bool, err error) {
	isStored, mode, changed := w.points.look(w.set)
	if isStored {
		return nil, true, nil
	}
	if err := waitEnd(mode, w.late); err != nil {
		return nil, true, err
	}
	cause := w.caller.Err()
	if w.hasFired || w.points.clock.Now().Sub(w.start) >= waitTime {
		cause = errors.Join(cause, context.DeadlineExceeded)
	}
	if cause != nil {
		return nil, true, withCause(w.late, cause)
	}
	return changed, false, nil
}

// waitEnd is the error of a wait for a point in a mount that has ended, and else nil. A
// read-only mount has no change to wait for. An unknown mode counts as an end.
func waitEnd(mode mountMode, late vfs.Status) error {
	switch mode {
	case mountWritable, mountReadOnly:
		return nil
	case mountClosed:
		return withCause(late, errClosed)
	}
	return withCause(vfs.ErrIO, errStoresNothing)
}
