package bucketfs

// The clock of the system, and a context that ends by a timer of a clock. Both are copies of
// those in internal/point/clock.go, which keeps its own unexported.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §4, §6

import (
	"context"
	"time"
)

// systemClock is the point.Clock of the system.
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func (systemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// until returns a context that ends with ctx or when timer fires. After timer its cause is
// context.DeadlineExceeded. stop ends it too, and returns when its goroutine has ended. It
// can be called again.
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
