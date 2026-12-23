package block

// Flights, and the pool that admits them: which of them may run, within a
// number of slots and a budget of bytes, and which of them nothing wants any
// more. It is plain data, so that a test can walk every sequence of events. The
// scheduler holds the lock and does what each step says.
//
// Spec: docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §9, §19

import (
	"container/list"
	"errors"
	"fmt"

	"strata/internal/fsm"
)

type flightPhase uint8

const (
	flightQueuedPrefetch flightPhase = iota + 1
	flightQueuedDemand
	flightRunningPrefetch
	flightRunningDemand
	flightLeavingPrefetch
	flightLeavingDemand
	flightDone
)

type flightEvent uint8

const (
	flightPromote flightEvent = iota + 1
	flightAdmit
	flightAbandon
	flightSettle
)

var flightPhases = fsm.NewTable("flightPhase",
	fsm.Edge[flightPhase, flightEvent]{From: flightQueuedPrefetch, On: flightPromote, To: flightQueuedDemand},
	fsm.Edge[flightPhase, flightEvent]{From: flightQueuedPrefetch, On: flightAdmit, To: flightRunningPrefetch},
	fsm.Edge[flightPhase, flightEvent]{From: flightQueuedPrefetch, On: flightAbandon, To: flightDone},
	fsm.Edge[flightPhase, flightEvent]{From: flightQueuedDemand, On: flightAdmit, To: flightRunningDemand},
	fsm.Edge[flightPhase, flightEvent]{From: flightQueuedDemand, On: flightAbandon, To: flightDone},
	fsm.Edge[flightPhase, flightEvent]{From: flightRunningPrefetch, On: flightPromote, To: flightRunningDemand},
	fsm.Edge[flightPhase, flightEvent]{From: flightRunningPrefetch, On: flightAbandon, To: flightLeavingPrefetch},
	fsm.Edge[flightPhase, flightEvent]{From: flightRunningPrefetch, On: flightSettle, To: flightDone},
	fsm.Edge[flightPhase, flightEvent]{From: flightRunningDemand, On: flightAbandon, To: flightLeavingDemand},
	fsm.Edge[flightPhase, flightEvent]{From: flightRunningDemand, On: flightSettle, To: flightDone},
	fsm.Edge[flightPhase, flightEvent]{From: flightLeavingPrefetch, On: flightSettle, To: flightDone},
	fsm.Edge[flightPhase, flightEvent]{From: flightLeavingDemand, On: flightSettle, To: flightDone})

func (p flightPhase) String() string {
	switch p {
	case flightQueuedPrefetch:
		return "QueuedPrefetch"
	case flightQueuedDemand:
		return "QueuedDemand"
	case flightRunningPrefetch:
		return "RunningPrefetch"
	case flightRunningDemand:
		return "RunningDemand"
	case flightLeavingPrefetch:
		return "LeavingPrefetch"
	case flightLeavingDemand:
		return "LeavingDemand"
	case flightDone:
		return "Done"
	}
	return fmt.Sprintf("flightPhase(%d)", uint8(p))
}

func (e flightEvent) String() string {
	switch e {
	case flightPromote:
		return "Promote"
	case flightAdmit:
		return "Admit"
	case flightAbandon:
		return "Abandon"
	case flightSettle:
		return "Settle"
	}
	return fmt.Sprintf("flightEvent(%d)", uint8(e))
}

// maxPrefetchRequests is how many prefetch requests one flight keeps. Each one
// costs the scheduler a registration, so without a bound a client that reads
// one block again and again while its fetch hangs would make memory grow.
const maxPrefetchRequests = 4

// flight is one piece of work that needs a slot and memory. While it is wanted
// it is Queued or Running: the event that takes the last of waiters and
// requests also fires Abandon.
type flight struct {
	flightPhase *fsm.Machine[flightPhase, flightEvent]
	need        int64
	waiters     int
	requests    int

	// The list that holds the flight, and its element there, so that it can
	// leave the middle of a queue at once. Both are nil when it is Done.
	in    *list.List
	place *list.Element

	// owner is the scheduler's. The pool never reads it.
	owner *transfer
}

func (f *flight) phase() flightPhase {
	return f.flightPhase.State()
}

// wanted returns how many demand waiters and prefetch requests want f.
func (f *flight) wanted() (waiters, requests int) {
	return f.waiters, f.requests
}

// moveTo puts f at the end of l, or in no list if l is nil.
func (f *flight) moveTo(l *list.List) {
	if f.in != nil {
		f.in.Remove(f.place)
	}
	f.in, f.place = l, nil
	if l != nil {
		f.place = l.PushBack(f)
	}
}

// poolStep is what one event did to flights: Start now run, in this order;
// Cancel were running and are abandoned; Drop were waiting and never run.
type poolStep struct{ Start, Cancel, Drop []*flight }

// poolCounts is what a pool holds. Running and Bytes count a flight until it
// settles, so also while it is Leaving.
type poolCounts struct {
	Running, RunningPrefetch int
	Bytes, PrefetchBytes     int64
	WaitingDemand            int
	WaitingPrefetch          int
	Waiters, Requests        int
}

// pool admits flights to its slots and its memory. It has no lock: its owner
// guards it.
type pool struct {
	slots      int
	budget     int64
	maxWaiting int

	// Every flight that is not Done is in one of these lists, of *flight.
	demandQueue   *list.List
	prefetchQueue *list.List
	running       *list.List

	bytes           int64
	runningPrefetch int
	prefetchBytes   int64
}

// newPool returns an empty pool. slots, budget and every need are 1 or more.
func newPool(slots int, budget int64, maxWaiting int) *pool {
	return &pool{
		slots:         slots,
		budget:        budget,
		maxWaiting:    maxWaiting,
		demandQueue:   list.New(),
		prefetchQueue: list.New(),
		running:       list.New(),
	}
}

// demand makes a flight with one waiter. It can be in Start at once.
func (p *pool) demand(need int64) (*flight, poolStep, error) {
	f := &flight{
		flightPhase: fsm.NewMachine(flightPhases, flightQueuedDemand),
		need:        need,
		waiters:     1,
	}
	f.moveTo(p.demandQueue)
	var step poolStep
	err := p.admit(&step)
	return f, step, err
}

// prefetch makes a flight with one request, which can be in Start at once. It
// refuses one that could never start, and one too many in the queue. The flight
// is then nil.
func (p *pool) prefetch(need int64) (*flight, prefetchOutcome, poolStep, error) {
	switch {
	case p.slots/2 == 0:
		return nil, prefetchNoShare, poolStep{}, nil
	case need > p.budget/2:
		return nil, prefetchTooLarge, poolStep{}, nil
	case p.prefetchQueue.Len() >= p.maxWaiting:
		return nil, prefetchQueueFull, poolStep{}, nil
	}
	f := &flight{
		flightPhase: fsm.NewMachine(flightPhases, flightQueuedPrefetch),
		need:        need,
		requests:    1,
	}
	f.moveTo(p.prefetchQueue)
	var step poolStep
	err := p.admit(&step)
	return f, prefetchQueued, step, err
}

// joinDemand adds a waiter, and makes a prefetch flight a demand flight for
// good.
func (p *pool) joinDemand(f *flight) (poolStep, error) {
	switch f.phase() {
	case flightQueuedDemand, flightRunningDemand:
	default:
		// The table refuses this event in a Leaving phase and in Done.
		from, _, err := f.flightPhase.Fire(flightPromote)
		if err != nil {
			return poolStep{}, err
		}
		if from == flightQueuedPrefetch {
			f.moveTo(p.demandQueue)
		} else {
			p.runningPrefetch--
			p.prefetchBytes -= f.need
		}
	}
	f.waiters++
	var step poolStep
	err := p.admit(&step)
	return step, err
}

// joinPrefetch adds a request if there is room for one. It never promotes.
func (p *pool) joinPrefetch(f *flight) (kept bool, err error) {
	if f.waiters+f.requests == 0 {
		return false, fmt.Errorf("flightPhase: a prefetch cannot join a flight in %s: %w", f.phase(), fsm.ErrIllegal)
	}
	if f.requests >= maxPrefetchRequests {
		return false, nil
	}
	f.requests++
	return true, nil
}

// leaveDemand takes one waiter away, and abandons a flight that nothing wants.
func (p *pool) leaveDemand(f *flight) (poolStep, error) {
	if f.waiters == 0 {
		return poolStep{}, fmt.Errorf("flightPhase: a flight in %s has no waiter to leave it: %w", f.phase(), fsm.ErrIllegal)
	}
	return p.leave(f, 1, 0)
}

// leavePrefetch takes one request away, and abandons a flight that nothing
// wants.
func (p *pool) leavePrefetch(f *flight) (poolStep, error) {
	if f.requests == 0 {
		return poolStep{}, fmt.Errorf("flightPhase: a flight in %s has no prefetch request to leave it: %w", f.phase(), fsm.ErrIllegal)
	}
	return p.leave(f, 0, 1)
}

func (p *pool) leave(f *flight, waiters, requests int) (poolStep, error) {
	var step poolStep
	if err := p.withdraw(f, waiters, requests, &step); err != nil {
		return poolStep{}, err
	}
	err := p.admit(&step)
	return step, err
}

// settle ends a flight whose code has returned, and gives back what it held.
func (p *pool) settle(f *flight) (poolStep, error) {
	from, _, err := f.flightPhase.Fire(flightSettle)
	if err != nil {
		return poolStep{}, err
	}
	f.moveTo(nil)
	f.waiters, f.requests = 0, 0
	p.bytes -= f.need
	if from == flightRunningPrefetch || from == flightLeavingPrefetch {
		p.runningPrefetch--
		p.prefetchBytes -= f.need
	}
	var step poolStep
	err = p.admit(&step)
	return step, err
}

// withdrawPrefetches takes every request away from every flight.
func (p *pool) withdrawPrefetches() (poolStep, error) {
	return p.withdrawEach(false)
}

// withdrawAll takes every waiter and every request away from every flight.
func (p *pool) withdrawAll() (poolStep, error) {
	return p.withdrawEach(true)
}

// withdrawEach admits only after the last flight is judged. Otherwise a flight
// could start and be abandoned in one step.
func (p *pool) withdrawEach(waitersToo bool) (poolStep, error) {
	var step poolStep
	var errs []error
	for _, l := range []*list.List{p.demandQueue, p.prefetchQueue, p.running} {
		var next *list.Element
		for el := l.Front(); el != nil; el = next {
			next = el.Next() // the flight can leave the list
			f := el.Value.(*flight)
			waiters := 0
			if waitersToo {
				waiters = f.waiters
			}
			if waiters+f.requests == 0 {
				continue // nothing to take, as from a flight that is Leaving
			}
			if err := p.withdraw(f, waiters, f.requests, &step); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if err := p.admit(&step); err != nil {
		errs = append(errs, err)
	}
	return step, errors.Join(errs...)
}

// withdraw takes waiters and requests away from f, and abandons it if none is
// left. It fires before it changes anything, so an error changes nothing.
func (p *pool) withdraw(f *flight, waiters, requests int, step *poolStep) error {
	if f.waiters == waiters && f.requests == requests {
		from, _, err := f.flightPhase.Fire(flightAbandon)
		if err != nil {
			return err
		}
		if from == flightQueuedPrefetch || from == flightQueuedDemand {
			f.moveTo(nil)
			step.Drop = append(step.Drop, f)
		} else {
			// It keeps its slot and its memory until its code has returned.
			step.Cancel = append(step.Cancel, f)
		}
	}
	f.waiters -= waiters
	f.requests -= requests
	return nil
}

// admit starts every flight that may start now. Only the head of a queue is
// looked at, so a large flight is never passed for ever by smaller ones, and a
// demand that waits stops every prefetch.
func (p *pool) admit(step *poolStep) error {
	for {
		prefetch := p.demandQueue.Len() == 0
		queue := p.demandQueue
		if prefetch {
			queue = p.prefetchQueue
		}
		head := queue.Front()
		if head == nil {
			return nil
		}
		f := head.Value.(*flight)
		if !p.fits(f.need, prefetch) {
			return nil
		}
		if _, _, err := f.flightPhase.Fire(flightAdmit); err != nil {
			return err
		}
		f.moveTo(p.running)
		p.bytes += f.need
		if prefetch {
			p.runningPrefetch++
			p.prefetchBytes += f.need
		}
		step.Start = append(step.Start, f)
	}
}

// fits reports whether a flight can start now. One that needs more than the
// whole budget starts when no other holds memory, or it never could. The
// comparisons subtract, since a sum could overflow.
func (p *pool) fits(need int64, prefetch bool) bool {
	if p.running.Len() >= p.slots {
		return false
	}
	if p.bytes != 0 && need > p.budget-p.bytes {
		return false
	}
	if !prefetch {
		return true
	}
	return p.runningPrefetch < p.slots/2 && need <= p.budget/2-p.prefetchBytes
}

func (p *pool) counts() poolCounts {
	c := poolCounts{
		Running:         p.running.Len(),
		RunningPrefetch: p.runningPrefetch,
		Bytes:           p.bytes,
		PrefetchBytes:   p.prefetchBytes,
		WaitingDemand:   p.demandQueue.Len(),
		WaitingPrefetch: p.prefetchQueue.Len(),
	}
	for _, l := range []*list.List{p.demandQueue, p.prefetchQueue, p.running} {
		for el := l.Front(); el != nil; el = el.Next() {
			waiters, requests := el.Value.(*flight).wanted()
			c.Waiters += waiters
			c.Requests += requests
		}
	}
	return c
}
