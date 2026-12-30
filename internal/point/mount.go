package point

// What is done under Points.mu: the events of the three machines, the end of a mount, the
// answers to the calls that wait, and the space that the store has.
//
// A method whose name ends in Locked is called in a hold of mu. In such a hold nobody
// calls Sets, Store, the Clock or the log. Only Budget.SetSpace and the end of a context
// are allowed there.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §5, §9, §10, §13, §15

import (
	"context"
	"errors"

	"strata/internal/volume"
)

// endMount ends the mount for err, if it is still Writable. It becomes Diverged if err matches volume.ErrDiverged, and
// else Halted. A later end does nothing (§10). It does not wait.
func (p *Points) endMount(err error) {
	p.mu.Lock()
	mode, hasEnded := p.endLocked(err)
	p.mu.Unlock()
	if hasEnded {
		p.tellEnd(mode, err)
	}
}

// endLocked is the hold of endMount. If it says that this was the end, the caller calls
// tellEnd after the hold.
func (p *Points) endLocked(cause error) (mode mountMode, hasEnded bool) {
	on := mountFault
	if errors.Is(cause, volume.ErrDiverged) {
		on = mountDiverge
	}
	// Only Writable has an edge for these events. A refusal is a later end.
	_, mode, err := p.mode.Fire(on)
	if err != nil {
		return mode, false
	}
	p.stopPhaseLocked()
	p.reason = cause
	if p.cancelTry != nil {
		p.cancelTry()
	}
	close(p.ended)
	p.wakeCallsLocked()
	return mode, true
}

// tellEnd logs the end of the mount, and gives the hint, which is all that the driver
// hears of it. The caller holds no lock.
func (p *Points) tellEnd(mode mountMode, cause error) {
	p.log.Error("the mount stores nothing more; it refuses changes, and reads go on",
		"mode", mode.String(), "err", cause)
	p.hint()
}

// stopPhaseLocked fires Stop of the phase, and keeps the phase that it left. Stopped has
// no edge, so only the first call does something.
func (p *Points) stopPhaseLocked() {
	if from, _, err := p.phase.Fire(phaseStop); err == nil {
		p.stoppedIn = from
	}
}

// firePhase fires one event of the phase, and says whether it did. In Stopped it fires nothing. An event that the table
// refuses is a fault of strata, and ends the mount.
//
// phaseStop is not for it: endMount and shut fire that together with an event of the mode.
func (p *Points) firePhase(on phaseEvent) bool {
	p.mu.Lock()
	if p.phase.State() == phaseStopped {
		p.mu.Unlock()
		return false
	}
	_, _, err := p.phase.Fire(on)
	if err == nil {
		p.mu.Unlock()
		return true
	}
	mode, hasEnded := p.endLocked(err)
	p.mu.Unlock()
	if hasEnded {
		p.tellEnd(mode, err)
	}
	return false
}

// fireHealth fires one event of the health, if the mount is Writable. If the store answers again, it wakes the calls that
// are held. An event that the table refuses ends the mount, as for the phase.
func (p *Points) fireHealth(on healthEvent) {
	p.mu.Lock()
	if p.mode.State() != mountWritable {
		p.mu.Unlock()
		return
	}
	from, to, err := p.health.Fire(on)
	if err == nil {
		if from != to && to == healthAnswering {
			p.wakeCallsLocked()
		}
		p.mu.Unlock()
		return
	}
	mode, hasEnded := p.endLocked(err)
	p.mu.Unlock()
	if hasEnded {
		p.tellEnd(mode, err)
	}
}

// answer says that every set up to this number is durable, and wakes the calls that wait.
//
// TLA+: docs/tla/ConsistencyPoint.tla Reply
func (p *Points) answer(number uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stored = max(p.stored, number)
	p.wakeCallsLocked()
}

// shut is the end of a clean stop. One hold fires Stop of the phase, if that is not Stopped, and Close of the mode.
//
// TLA+: docs/tla/NfsDurability.tla FinalCommit
func (p *Points) shut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopPhaseLocked()
	from, _, err := p.mode.Fire(mountClose)
	if err != nil {
		return // the mount is Closed already
	}
	if from == mountWritable {
		close(p.ended)
	}
	p.wakeCallsLocked()
}

// isOver says whether the mount has ended. A read-only one has not. An unknown mode counts
// as an end.
func (p *Points) isOver() bool {
	mode := p.mode.State()
	return mode != mountWritable && mode != mountReadOnly
}

// howEnded returns the phase in which the points stopped, and why the mount became
// Diverged or Halted, or nil.
func (p *Points) howEnded() (stoppedIn pointPhase, reason error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stoppedIn, p.reason
}

func (p *Points) phaseNow() pointPhase {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.phase.State()
}

// beginTry returns the ctx of a new try. The end of the mount ends it, also if that came
// before.
func (p *Points) beginTry() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cancelTry = cancel
	if p.isOver() {
		cancel()
	}
	return ctx
}

// cutTry ends the ctx of the try that runs, if one does.
func (p *Points) cutTry() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cancelTry != nil {
		p.cancelTry()
	}
}

// forgetTry says that the try has returned.
func (p *Points) forgetTry() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cancelTry()
	p.cancelTry = nil
}

// callsWait is how many calls are in Wait or in Flush, or are held by the gate. A call that waits for room is not in it.
func (p *Points) callsWait() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.waiting
}

// isWanted says whether a call has asked for a set that is not durable yet.
func (p *Points) isWanted() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asked > p.stored
}

// beginWait counts a call that waits, and notes the number of the set that it asks for,
// or 0 for none. The caller gives the hint after it, and calls endWait at the end.
func (p *Points) beginWait(set uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.waiting++
	p.asked = max(p.asked, set)
}

func (p *Points) endWait() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.waiting--
}

// look returns what a wait for a set decides by, all of one moment. changed is closed
// after the next change of any of it.
func (p *Points) look(set uint64) (isStored bool, mode mountMode, changed <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stored >= set, p.mode.State(), p.changed
}

// wakeCallsLocked wakes every call in Wait and in Flush, and every one that is held. Each
// looks again, and waits on the new channel if nothing has changed for it.
func (p *Points) wakeCallsLocked() {
	close(p.changed)
	p.changed = make(chan struct{})
}

// hint wakes whoever starts the points. The caller holds no lock.
func (p *Points) hint() {
	if p.wake != nil {
		p.wake()
	}
}

// beginLettingGo gives no call room until endLettingGo.
func (p *Points) beginLettingGo() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.isLettingGo = true
	p.budget.SetSpace(0)
}

// endLettingGo gives the space back that the store has now.
func (p *Points) endLettingGo() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.isLettingGo = false
	p.budget.SetSpace(p.space)
}

// listener is the Listener that New gives to Store.Watch. It is no part of Points, whose
// exported methods are for the backend.
type listener struct{ points *Points }

var _ Listener = listener{}

// Ended ends the mount.
func (l listener) Ended(err error) {
	l.points.endMount(err)
}

// Space keeps the number. During a letting go no call may get room, and endLettingGo sets
// it then.
func (l listener) Space(n int64) {
	p := l.points
	p.mu.Lock()
	defer p.mu.Unlock()
	p.space = n
	if !p.isLettingGo {
		p.budget.SetSpace(n)
	}
}
