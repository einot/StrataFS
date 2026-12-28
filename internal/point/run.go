package point

// One point after its seal: the build, the uploads and the swap, the end of a doubt, and
// what happens to the sets then. The names here are pinned nowhere else than in §13.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §4, §5, §13, §15

import (
	"context"
	"errors"
	"fmt"

	"strata/internal/block"
	"strata/internal/change"
	"strata/internal/volume"
)

var errOtherRoot = errors.New("the doubt ended, and the durable root is not that of the point")

// outcome says how a try to store a point has ended (§15). It is a result, and nothing keeps it as a state.
type outcome uint8

const (
	outcomeStored    outcome = iota + 1
	outcomeNotStored         // the set goes back, and a new point is tried
	outcomeInDoubt           // settle comes next
	outcomeDiverged          // the mount becomes Diverged
	outcomeFault             // the mount becomes Halted
)

// String gives "stored", "not stored", "in doubt", "diverged", "fault", and "outcome(n)" for any other value.
func (o outcome) String() string {
	switch o {
	case outcomeStored:
		return "stored"
	case outcomeNotStored:
		return "not stored"
	case outcomeInDoubt:
		return "in doubt"
	case outcomeDiverged:
		return "diverged"
	case outcomeFault:
		return "fault"
	}
	return fmt.Sprintf("outcome(%d)", uint8(o))
}

// pointRun is one sealed set on its way into the store. One goroutine at a time uses it.
type pointRun struct {
	set    *change.Sealed
	built  built  // zero after every outcome but outcomeStored and outcomeInDoubt
	report Report // for Budget.Stored, the sum of both reports. It is zero if the point gives no measure for B

	fire func(on phaseEvent) bool // nil for none. false says that the mount has ended
}

// tells fires an event of the phase, if somebody wants it, and says whether to go on.
func (r *pointRun) tells(on phaseEvent) bool {
	return r.fire == nil || r.fire(on)
}

// advance is steps 2 to 5 of §4 for r.set, which Sets.Seal gave: build, Put and Swap. It changes no set.
// The error is nil for outcomeStored alone.
//
// TLA+: docs/tla/ConsistencyPoint.tla StoreBlock, Swap
// TLA+: docs/tla/TreeData.tla SwapDoubt, End
func (p *Points) advance(ctx context.Context, r *pointRun) (outcome, error) {
	r.built, r.report = built{}, Report{}
	made, err := p.build(ctx, r.set)
	if err != nil {
		return r.fail(outcomeOfBuild(err), err)
	}
	r.built = made
	if !r.tells(phaseUpload) {
		return r.fail(outcomeNotStored, errMountEnded)
	}

	put, err := p.store.Put(ctx, made.blocks)
	if err != nil {
		return r.fail(outcomeOfPut(err), err)
	}
	// Put can succeed after ctx has ended, and a write of the root would then only
	// bring a doubt.
	if err := ctx.Err(); err != nil {
		return r.fail(outcomeNotStored, err)
	}
	if !r.tells(phaseAttempt) {
		return r.fail(outcomeNotStored, errMountEnded)
	}
	// This is also for a point that has no block, or the old root (§13).
	swap, err := p.store.Swap(ctx, made.root, made.change)
	if err != nil {
		return r.fail(outcomeOfSwap(err), err)
	}
	r.report = Report{Sent: put.Sent + swap.Sent, Took: put.Took + swap.Took}
	return outcomeStored, nil
}

// settle tries once to end the doubt in which advance has left r. It changes no set. The error is nil for
// outcomeStored alone.
//
// TLA+: docs/tla/ConsistencyPoint.tla Settle
// TLA+: docs/tla/TreeData.tla End, GiveBack
func (p *Points) settle(ctx context.Context, r *pointRun) (outcome, error) {
	if err := p.store.Settle(ctx); err != nil {
		return r.fail(outcomeOfSettle(err), err)
	}
	if root, counter := p.store.Durable(); root != r.built.root || counter != r.built.change {
		return r.fail(outcomeNotStored, errOtherRoot)
	}
	return outcomeStored, nil
}

// fail lets go of the new blocks, unless a later end can need them.
func (r *pointRun) fail(o outcome, err error) (outcome, error) {
	if o != outcomeInDoubt {
		r.built = built{}
	}
	return o, err
}

func outcomeOfBuild(err error) outcome {
	var fault *faultError
	if errors.As(err, &fault) {
		return outcomeFault
	}
	return outcomeNotStored
}

func outcomeOfPut(err error) outcome {
	switch {
	case errors.Is(err, volume.ErrDiverged):
		return outcomeDiverged
	case isAny(err, block.ErrInvalid, block.ErrChanged):
		return outcomeFault
	}
	return outcomeNotStored
}

func outcomeOfSwap(err error) outcome {
	o := outcomeOfSettle(err)
	if o == outcomeFault && errors.Is(err, volume.ErrNotStored) {
		return outcomeNotStored
	}
	return o
}

// outcomeOfSettle takes an error that it does not know for a fault: after one nobody can
// say what the store holds, or a new try would fail in the same way.
func outcomeOfSettle(err error) outcome {
	switch {
	case errors.Is(err, volume.ErrDiverged):
		return outcomeDiverged
	case errors.Is(err, volume.ErrInDoubt):
		return outcomeInDoubt
	}
	return outcomeFault
}

// end is the hold of step 6 of §4 after outcomeStored, and the giving back after outcomeNotStored. From
// then on no call gets room until letGo has returned. After any other outcome it does nothing.
//
// TLA+: docs/tla/ConsistencyPoint.tla End, GiveBack
// TLA+: docs/tla/TreeData.tla End, GiveBack
func (p *Points) end(r *pointRun, o outcome) {
	if o != outcomeStored && o != outcomeNotStored {
		return
	}
	// Before letGo has judged the old blocks, the charge can be too low.
	p.beginLettingGo()
	if o == outcomeStored {
		p.sets.End(r.set, r.built.root, r.built.blocks)
		p.budget.Stored(r.report.Sent, r.report.Took)
	} else {
		p.sets.GiveBack(r.set)
	}
	// The caller still has r during letGo, and nothing of the point may stay in memory
	// for that long.
	*r = pointRun{}
}

// letGo lets go of what the live set does not need, and then calls get room again. It comes after each
// end that did something.
//
// TLA+: docs/tla/ConsistencyPoint.tla LetGo
func (p *Points) letGo() {
	for p.sets.LetGo() {
	}
	p.endLettingGo()
}
