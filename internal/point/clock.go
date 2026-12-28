package point

import (
	"context"
	"time"
)

// Clock is a clock that a test can move.
//
// Its methods run also under the gate of the sets, so they may take only a lock of their
// own.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

// systemClock is the Clock of the system.
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func (systemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// until returns a context that ends with ctx, or when timer fires. Then its cause is
// context.DeadlineExceeded. stop ends it too, and returns when its goroutine has ended.
// It can be called again.
func until(ctx context.Context, timer <-chan time.Time) (timed context.Context, stop func()) {
	timed, cancel := context.WithCancelCause(ctx)
	hasEnded := make(chan struct{})
	go func() {
		defer close(hasEnded)
		select {
		case <-timer:
			cancel(context.DeadlineExceeded)
		case <-timed.Done():
		}
	}()
	return timed, func() {
		cancel(nil)
		<-hasEnded
	}
}
