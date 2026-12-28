package sunrpc

// The permits of a connection: a call that waits long needs one, and there are
// fewer of them than places for calls. So calls that wait for a slow store
// cannot take every place, and the connection goes on reading further calls.
//
// Exemption E23 (docs/adr/exemptions.md) covers this file: the permits are
// amounts and have no named states, so no internal/fsm table runs them.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §8, §13

import (
	"context"
	"errors"
	"slices"
	"sync"
)

// ErrCallEnded is the result of TakePermit after the reply of the call.
var ErrCallEnded = errors.New("sunrpc: the call has ended")

// permitKey is the context key under which serveConn puts a call's *permitCall.
type permitKey struct{}

// connPermits is the permits of one connection.
//
// While mu is free, nobody waits who could have a permit: every change that
// could let a waiting take have one ends in grantLocked.
type connPermits struct {
	max     int // permits out at once
	maxBulk int // of them, those taken with bulk

	// mu guards everything below, and the fields of every permitCall and
	// permitWaiter of the connection. It is never held together with lifeMu
	// or a writeMu.
	mu        sync.Mutex
	taken     int // permits out
	bulkTaken int // of them, those taken with bulk
	// The takes that wait, the longest waiting first.
	waiting     []*permitWaiter
	bulkWaiting []*permitWaiter
}

// permitCall is one call, as its connection's permits see it.
type permitCall struct {
	permits *connPermits
	ended   bool // the reply is written or dropped, so it gets no permit any more
	held    bool // it has a permit
	bulk    bool // that permit was taken with bulk
}

// permitWaiter is one TakePermit that asked for a permit.
type permitWaiter struct {
	call *permitCall
	bulk bool
	// answered is closed when the take has its result, which is then in err.
	answered chan struct{}
	err      error
}

func newConnPermits(maxPermits, maxBulk int) *connPermits {
	return &connPermits{max: maxPermits, maxBulk: maxBulk}
}

// newCall returns a call without a permit. The caller must call its end.
func (p *connPermits) newCall() *permitCall {
	return &permitCall{permits: p}
}

// TakePermit takes a permit of the connection for the call that ctx belongs to, and waits for one
// until ctx ends. Then it returns ctx.Err(). It returns nil at once if the call has a permit already,
// or if ctx is not that of a call.
func TakePermit(ctx context.Context, bulk bool) error {
	c, ok := ctx.Value(permitKey{}).(*permitCall)
	if !ok {
		return nil
	}
	w, err := c.ask(ctx, bulk)
	if w == nil {
		return err
	}
	select {
	case <-w.answered:
		return w.err
	case <-ctx.Done():
		return w.giveUp(ctx.Err())
	}
}

// ReturnPermit gives the permit back before the call ends. Without a permit it does nothing.
func ReturnPermit(ctx context.Context) {
	c, ok := ctx.Value(permitKey{}).(*permitCall)
	if !ok {
		return
	}
	c.permits.mu.Lock()
	defer c.permits.mu.Unlock()
	c.releaseLocked()
}

// ask returns the result of a take that needs no new permit, with a nil
// waiter, or else a waiter, which is answered already if a permit was free.
func (c *permitCall) ask(ctx context.Context, bulk bool) (*permitWaiter, error) {
	p := c.permits
	p.mu.Lock()
	defer p.mu.Unlock()
	if c.ended {
		return nil, ErrCallEnded
	}
	if c.held {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// A take joins its queue even if a permit is free, so that grantLocked is
	// the only place that decides who goes first.
	w := &permitWaiter{call: c, bulk: bulk, answered: make(chan struct{})}
	if bulk {
		p.bulkWaiting = append(p.bulkWaiting, w)
	} else {
		p.waiting = append(p.waiting, w)
	}
	p.grantLocked()
	return w, nil
}

// giveUp ends a wait whose context ended with err, and returns the result of
// the take. A result that came first stands: the call has the permit then, and
// an error here would leave its caller unaware of it.
func (w *permitWaiter) giveUp(err error) error {
	p := w.call.permits
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-w.answered:
		return w.err
	default:
	}
	isW := func(o *permitWaiter) bool { return o == w }
	if w.bulk {
		p.bulkWaiting = slices.DeleteFunc(p.bulkWaiting, isW)
	} else {
		p.waiting = slices.DeleteFunc(p.waiting, isW)
	}
	return err
}

// end gives the call's permit back, answers its waiting takes with
// ErrCallEnded, and lets it take no other.
func (c *permitCall) end() {
	c.permits.mu.Lock()
	defer c.permits.mu.Unlock()
	c.ended = true
	c.permits.answerLocked(c, ErrCallEnded)
	c.releaseLocked()
}

// releaseLocked gives c's permit back, if it has one, and passes it on. The
// caller holds the permits' mu.
func (c *permitCall) releaseLocked() {
	if !c.held {
		return
	}
	c.held = false
	c.permits.taken--
	if c.bulk {
		c.permits.bulkTaken--
	}
	c.permits.grantLocked()
}

// grantLocked gives the free permits to the takes that wait: first to those
// that are not bulk, and then to bulk ones up to their own limit, each class
// in the order in which it came. The caller holds p.mu.
func (p *connPermits) grantLocked() {
	for p.taken < p.max {
		var w *permitWaiter
		switch {
		case len(p.waiting) > 0:
			w = p.waiting[0]
		case len(p.bulkWaiting) > 0 && p.bulkTaken < p.maxBulk:
			w = p.bulkWaiting[0]
		default:
			return
		}
		p.taken++
		if w.bulk {
			p.bulkTaken++
		}
		w.call.held, w.call.bulk = true, w.bulk
		// The permit is the call's, so it answers every take of the call.
		p.answerLocked(w.call, nil)
	}
}

// answerLocked answers every waiting take of c with err, and takes it out of
// its queue. The caller holds p.mu.
func (p *connPermits) answerLocked(c *permitCall, err error) {
	ofCall := func(w *permitWaiter) bool { return w.call == c }
	for _, q := range []*[]*permitWaiter{&p.waiting, &p.bulkWaiting} {
		for _, w := range *q {
			if ofCall(w) {
				w.err = err
				close(w.answered)
			}
		}
		*q = slices.DeleteFunc(*q, ofCall)
	}
}
