package point

import (
	"context"
	"errors"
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

// errMountEnded says that a wait or a point was cut off by the end of the mount.
var errMountEnded = errors.New("the mount has ended")

// until returns a context that ends with ctx, when timer fires, or when ended is closed,
// which is that of the mount or nil. After timer its cause is context.DeadlineExceeded.
// stop ends it too, and returns when its goroutine has ended. It can be called again.
func until(ctx context.Context, timer <-chan time.Time, ended <-chan struct{}) (timed context.Context, stop func()) {
	timed, cancel := context.WithCancelCause(ctx)
	hasEnded := make(chan struct{})
	go func() {
		defer close(hasEnded)
		select {
		case <-timer:
			cancel(context.DeadlineExceeded)
		case <-ended:
			cancel(errMountEnded)
		case <-timed.Done():
		}
	}()
	return timed, func() {
		cancel(nil)
		<-hasEnded
	}
}
