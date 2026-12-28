package point

import (
	"context"
	"errors"
	"time"

	"strata/internal/block"
	"strata/internal/budget"
	"strata/internal/change"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

const (
	// callTime is the clock of a call (§9), and permitTime how long it waits for its permit.
	callTime   = 30 * time.Second
	permitTime = time.Second

	// firstRoom is the least that a call asks for while it does not know its whole need.
	firstRoom = 2 << 20

	// exactRooms is how often a Pass asks for exactly what the last look said (§13). One
	// is not enough: after a seal the live set is new and pays for nothing.
	exactRooms = 2
)

// Call says what the caller is about to do.
type Call struct {
	Room       int64 // a first guess of what the step needs. 0 is right for a call that does not know, or that can end without a change
	Bulk       bool  // a WRITE with UNSTABLE
	Waits      bool  // the caller will call Wait
	Repeatable bool  // the client can send it again after its change, as a stable WRITE (§9)
}

// Ticket is what a call waits for. The zero Ticket waits for nothing.
type Ticket struct {
	set        uint64    // the number of the set that has the change
	start      time.Time // of the clock of the call
	repeatable bool
}

// Pass is one call that can change something. One goroutine uses it.
//
// Exemption E28 (docs/adr/exemptions.md) covers locksMoves, isDone and isEnded: each is
// only ever set, and ends with the Pass.
type Pass struct {
	points *Points
	call   Call
	need   *change.Need
	start  time.Time

	caller context.Context // that of the caller
	ctx    context.Context // ends with caller, or with the clock of the call
	stop   func()          // ends ctx

	room  *budget.Room // nil for none
	exact int          // the requests for exactly what a look said

	locksMoves bool // LockMoves was called
	isDone     bool // a Step has made its change
	isEnded    bool // End was called
}

// Enter waits for the permit, the gate and the room, and starts the clock of the call. It holds no
// lock when it returns.
func (p *Points) Enter(ctx context.Context, c Call) (*Pass, error) {
	// All timers come first, so that whoever moves the clock can do it as soon as the call
	// waits for anything.
	start := p.clock.Now()
	timer := p.clock.After(callTime)
	var permitTimer <-chan time.Time
	if p.permit != nil {
		permitTimer = p.clock.After(permitTime)
	}

	a := &Pass{points: p, call: c, need: p.sets.NewNeed(), start: start, caller: ctx}
	a.ctx, a.stop = until(ctx, timer)
	hasEntered := false
	defer func() {
		if !hasEntered {
			a.End()
		}
	}()
	if p.permit != nil {
		if err := a.takePermit(permitTimer); err != nil {
			return nil, err
		}
	}
	if c.Room > 0 {
		if err := a.takeRoom(min(c.Room, p.least)); err != nil {
			return nil, p.withStatus(err)
		}
	}
	hasEntered = true
	return a, nil
}

func (a *Pass) takePermit(timer <-chan time.Time) error {
	ctx, stop := until(a.ctx, timer)
	defer stop()
	err := a.points.permit(ctx, a.call.Bulk)
	if err == nil {
		return nil
	}
	if end := a.ended(); end != nil {
		return end
	}
	if ctx.Err() != nil {
		// The permit did not come in time. Err says only that ctx was cancelled.
		err = context.Cause(ctx)
	}
	return withCause(vfs.ErrJukebox, err)
}

// ended returns the error of a call whose clock or whose caller has ended, and else nil.
// Only this decides it: a timeout of the store matches context.DeadlineExceeded too.
func (a *Pass) ended() error {
	cause := a.caller.Err()
	// The timer can be ahead of the goroutine that waits for it, or of Now.
	if a.points.clock.Now().Sub(a.start) >= callTime || context.Cause(a.ctx) == context.DeadlineExceeded {
		cause = errors.Join(cause, context.DeadlineExceeded)
	}
	if cause == nil {
		return nil
	}
	return withCause(vfs.ErrJukebox, cause)
}

// takeRoom waits for room. The call has none, and holds no lock.
func (a *Pass) takeRoom(need int64) error {
	room, err := a.points.budget.Take(a.ctx, need, a.call.Bulk)
	if err != nil {
		if end := a.ended(); end != nil {
			return end
		}
		return err
	}
	a.room = room
	return nil
}

// returnRoom gives the room back, if the call has one, and returns its size.
func (a *Pass) returnRoom() int64 {
	if a.room == nil {
		return 0
	}
	size := a.room.Size()
	a.room.Return()
	a.room = nil
	return size
}

// LockMoves says that the step moves a directory to another parent. It takes no lock and does not wait.
// Each later Step of this Pass then has the move lock (§2) while it looks and changes.
func (a *Pass) LockMoves() {
	a.locksMoves = true
}

// Step makes the change by §3. step can run many times, and changes something only in its last run.
// After LockMoves it takes the move lock before its first look, gives it back before each wait for
// room or for the store, and has given it back when it returns. After an error, Step can be called again.
// After nil it cannot: one Pass makes one change.
//
// The caller has one duty that nothing here checks. After each step, each directory but the root has a
// name in the directory that its Parent names. So a step that creates or moves a directory links it
// there. Else a later move can make a loop.
func (a *Pass) Step(step func(*change.Step) error) (Ticket, error) {
	p := a.points
	if a.isDone || a.isEnded {
		return Ticket{}, p.withStatus(ErrInvalid)
	}
	for {
		t, err := a.try(step)
		switch err {
		case nil:
			a.isDone = true
			a.returnRoom()
			if t.hasChanged && p.wake != nil && p.budget.Waiting() > 0 {
				p.wake()
			}
			if t.set == 0 {
				return Ticket{}, nil
			}
			return Ticket{set: t.set, start: a.start, repeatable: a.call.Repeatable}, nil
		case change.ErrRoom:
			err = a.takeNextRoom(t.isWhole)
		case change.ErrAgain:
			err = a.fetch()
		}
		if err != nil {
			a.need.Drop()
			return Ticket{}, p.withStatus(err)
		}
	}
}

// try is what one try found out.
type try struct {
	set        uint64 // the number that Apply gave
	hasChanged bool   // Apply changed something
	isWhole    bool   // after ErrRoom: the look seems to have seen the whole need (§13)
}

// try looks and changes in one hold of the move lock, if the call needs that. After
// change.ErrAgain the Need names blocks to fetch. After any other error, and after a
// panic of step, it has let go of all.
func (a *Pass) try(step func(*change.Step) error) (t try, err error) {
	giveBack, err := a.holdMoves()
	if err != nil {
		return try{}, err
	}
	defer giveBack()
	keepsBlocks := false
	defer func() {
		if !keepsBlocks {
			a.need.Drop()
		}
	}()

	hasRun := false
	// This runs in the hold of the gate. So no change comes after the end of the clock,
	// also if the call has waited for the gate.
	run := func(s *change.Step) error {
		if err := a.ended(); err != nil {
			return err
		}
		hasRun = true
		return step(s)
	}
	sets, room := a.points.sets, &spending{budget: a.points.budget, room: a.room}
	for {
		hasRun = false
		err = sets.Look(a.ctx, a.need, room.Size(), run)
		if err == nil {
			t.set, err = sets.Apply(a.need, room, run)
		}
		if err != change.ErrAgain {
			break
		}
		if len(a.need.Refs()) > 0 {
			keepsBlocks = true
			return t, err
		}
		// The next look has only to go on, as after another move.
	}
	if err != nil && !hasRun {
		// The wait for a place among the first looks ended with the call.
		if end := a.ended(); end != nil {
			err = end
		}
	}
	t.hasChanged = room.isSpent
	t.isWhole = namesOnlyData(a.need.Refs())
	return t, err
}

// holdMoves takes the move lock after LockMoves, and else does nothing.
func (a *Pass) holdMoves() (giveBack func(), err error) {
	if !a.locksMoves {
		return func() {}, nil
	}
	moves := a.points.moves
	select {
	case moves <- struct{}{}:
		return func() { <-moves }, nil
	case <-a.ctx.Done():
		if end := a.ended(); end != nil {
			return nil, end
		}
		return nil, a.ctx.Err()
	}
}

// namesOnlyData says whether no block but data chunks is missing. A look that knows all
// others has mostly judged the whole change.
func namesOnlyData(refs []block.Ref) bool {
	for _, r := range refs {
		if r.Kind != seal.KindData {
			return false
		}
	}
	return true
}

// takeNextRoom gives the room back and takes one that is larger, after a try that gave
// change.ErrRoom. The Need keeps its Charge after Drop.
func (a *Pass) takeNextRoom(isWhole bool) error {
	last, charge := a.returnRoom(), a.need.Charge()
	if isWhole && a.exact < exactRooms {
		a.exact++
		return a.takeRoom(charge)
	}
	return a.takeRoom(max(charge, min(max(2*last, firstRoom), a.points.least)))
}

// spending is the change.Room of one try. It notes that Apply changed something, and
// stands also for a call without a room, which budget.Budget does not give.
type spending struct {
	budget  *budget.Budget
	room    *budget.Room // nil for none
	isSpent bool
}

// Size is 0 without a room.
func (s *spending) Size() int64 {
	if s.room == nil {
		return 0
	}
	return s.room.Size()
}

// Spend is called by Apply if it changed something, and only then.
func (s *spending) Spend(live, sealed int64) {
	s.isSpent = true
	if s.room == nil {
		s.budget.Set(live, sealed)
		return
	}
	s.room.Spend(live, sealed)
}

// fetch gets the blocks that the Need names. The call holds no lock.
func (a *Pass) fetch() error {
	refs := a.need.Refs()
	results, err := a.fetchAll(refs)
	if end := a.ended(); end != nil {
		return end
	}
	if err != nil {
		return err
	}
	for i, r := range refs {
		if results[i].err == nil {
			a.need.Got(r, results[i].plaintext)
		}
	}
	for i, r := range refs {
		lost := results[i].err
		if lost == nil {
			continue
		}
		if err := a.need.Lost(r, lost); err != nil {
			return a.points.classify(err)
		}
		a.points.log.Warn("a creation goes on without a block of the inode file that could not be read",
			"block", r.Key(), "reason", reasonOf(lost))
	}
	return nil
}

// fetched is the result of one fetch.
type fetched struct {
	plaintext []byte
	err       error
}

// fetchAll fetches each block, at most 8 at once, which is the number of tree.Each. It
// returns when all fetches have ended. One that fails does not cancel the others, since
// tree.Each is not told of it: what they give is still good for the next look.
//
// The error is not that of a fetch. It says that a fetch ended its goroutine, and then
// some blocks can be without a result.
func (a *Pass) fetchAll(refs []block.Ref) ([]fetched, error) {
	results := make([]fetched, len(refs))
	err := tree.Each(a.ctx, len(refs), func(ctx context.Context, i int) error {
		plaintext, err := a.points.blocks.Fetch(ctx, refs[i])
		results[i] = fetched{plaintext: plaintext, err: err}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return results, nil
}

// End gives back the room. A second call does nothing. Every Pass needs it, before Wait.
func (a *Pass) End() {
	if a.isEnded {
		return
	}
	a.isEnded = true
	a.need.Drop()
	a.returnRoom()
	a.stop()
}
