package inspect

// The workers of a check.
//
// How they stop needs no state machine, by exemption E32 (docs/adr/exemptions.md): that no
// more work is to be taken, the first error, and a panic are each only ever set, and a
// later one is legal and does not replace the first.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §9

import (
	"context"
	"errors"
	"sync"
)

var (
	// errStopped is for work that comes after the crew has stopped. The reason was
	// recorded before it, so nobody sees this error.
	errStopped = errors.New("the check has stopped")

	// errGoexit is for work that called runtime.Goexit, which would else leave it undone
	// without a word.
	errGoexit = errors.New("a goroutine of the check ended before its work")
)

// crew does the work of one step. The goroutine that calls run leads: it finds work and
// gives it to the workers, and does none itself. A worker can share what it finds. It is
// never started twice.
type crew struct {
	ctx    context.Context // of the work. It ends at the first failure
	cancel context.CancelFunc
	abort  func()        // ends the whole check, so that a panic waits for no request
	slots  chan struct{} // one for each worker
	wg     sync.WaitGroup

	// mu guards the fields below. It is held for no work and no cancel.
	mu         sync.Mutex
	stopped    bool
	err        error // the first failure
	panicked   bool
	panicValue any // of the first panic
}

func newCrew(ctx context.Context, workers int, abort func()) *crew {
	c := &crew{abort: abort, slots: make(chan struct{}, workers)}
	c.ctx, c.cancel = context.WithCancel(ctx)
	return c
}

// run calls lead, waits for all work, and returns the first error in time. No goroutine of
// the crew outlives it, whether it returns or panics. A panic of a worker goes on in the
// goroutine of the caller, and comes before any error.
func (c *crew) run(lead func() error) error {
	defer c.cancel()
	c.lead(lead)

	// Every worker has ended, so nothing else uses c now.
	if c.panicked {
		panic(c.panicValue)
	}
	return c.err
}

// lead does not recover: a panic of lead is in the goroutine of the caller already, and
// goes on after the wait.
func (c *crew) lead(lead func() error) {
	finished := false
	defer func() {
		if !finished {
			c.mu.Lock()
			c.stopped = true
			c.mu.Unlock()
			c.cancel()
			c.abort()
		}
		c.wg.Wait()
	}()
	if err := lead(); err != nil {
		c.fail(err)
	}
	finished = true
}

// give has a worker do the work, and waits for one that is free. Only the lead may call it:
// if every worker waited here, none would become free.
func (c *crew) give(do func(ctx context.Context) error) error {
	select {
	case c.slots <- struct{}{}:
		return c.start(do)
	case <-c.ctx.Done():
		return c.ctx.Err()
	}
}

// share has another worker do the work if one is free. Else the caller, which is a worker,
// does it at once.
func (c *crew) share(do func(ctx context.Context) error) error {
	select {
	case c.slots <- struct{}{}:
		return c.start(do)
	default:
		return do(c.ctx)
	}
}

// start begins work in a slot that the caller has taken. The look at stopped and the start
// are one step, so nothing begins after a record.
func (c *crew) start(do func(ctx context.Context) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		<-c.slots
		return errStopped
	}
	c.wg.Add(1)
	go c.work(do)
	return nil
}

func (c *crew) work(do func(ctx context.Context) error) {
	// Deferred first, so it runs last: run reads the records after it.
	defer c.wg.Done()
	defer func() { <-c.slots }()
	finished := false
	defer func() {
		if v := recover(); v != nil {
			c.failPanic(v)
		} else if !finished {
			c.fail(errGoexit)
		}
	}()
	if err := do(c.ctx); err != nil {
		c.fail(err)
	}
	finished = true
}

// fail records err, if it is the first failure, and stops the others. The record comes
// before the cancel. Otherwise an error that the cancel made could be the first.
func (c *crew) fail(err error) {
	c.mu.Lock()
	if c.err == nil {
		c.err = err
	}
	c.stopped = true
	c.mu.Unlock()
	c.cancel()
}

// failPanic records the value of a panic, if it is the first, and stops everything.
func (c *crew) failPanic(v any) {
	c.mu.Lock()
	if !c.panicked {
		c.panicked, c.panicValue = true, v
	}
	c.stopped = true
	c.mu.Unlock()
	c.cancel()
	c.abort()
}
