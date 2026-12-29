package bucketfs

// The fetcher, which stands between whoever reads a block and the block layer. It takes the
// permit of a call only for a fetch that really waits, and tells storeReads what the store
// answered.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §4, §5, §11

import (
	"context"
	"errors"
	"sync"
	"time"

	"strata/internal/block"
	"strata/internal/point"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

const (
	// permitTime is how long a call waits for a permit.
	permitTime = time.Second

	// cutTime is how long a fetch must have run before the end of its clock says something
	// about the store.
	cutTime = 10 * time.Second
)

// errCut is what the log says of a fetch that a clock cut.
var errCut = errors.New("a fetch got no answer before the time of its call ended")

// endedContext has ended already. With it the block layer gives a cached block and starts
// nothing.
var endedContext = func() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}()

// fetcher is a tree.Blocks over the block layer. All its methods but close can run at the
// same time.
type fetcher struct {
	layer  *block.Layer
	health *storeReads
	clock  point.Clock
	permit *callPermit // nil if the fetches need none
}

var _ tree.Blocks = (*fetcher)(nil)

// newFetcher makes a fetcher. permit is nil for internal/point, whose calls have their permit
// already and whose driver needs none.
func (f *FS) newFetcher(permit *callPermit) *fetcher {
	return &fetcher{layer: f.layer, health: f.health, clock: f.clock, permit: permit}
}

// Name is that of the block layer.
func (b *fetcher) Name(k seal.Kind, plaintext []byte) (block.Ref, error) {
	return b.layer.Name(k, plaintext)
}

// Fetch is that of the block layer, but without a permit it gives vfs.ErrJukebox.
func (b *fetcher) Fetch(ctx context.Context, ref block.Ref) ([]byte, error) {
	// A cached block needs no permit, and is no answer of the store. Only this look tells it
	// from one.
	plaintext, err := b.layer.Fetch(endedContext, ref)
	var refused *block.Error
	if err == nil || errors.As(err, &refused) {
		return plaintext, err
	}
	if b.permit != nil && !b.permit.take() {
		return nil, vfs.ErrJukebox
	}
	began := b.clock.Now()
	plaintext, err = b.layer.Fetch(ctx, ref)
	b.note(ctx, err, began)
	return plaintext, err
}

// note tells storeReads what a fetch says about the store, if it says something.
func (b *fetcher) note(ctx context.Context, err error, began time.Time) {
	var failed *block.Error
	switch {
	case err == nil:
		b.health.answered()
	case !errors.As(err, &failed):
		// ctx has ended. A caller that went away says nothing about the store, and nor does a
		// clock that ended soon after the fetch began.
		if context.Cause(ctx) == context.DeadlineExceeded && b.clock.Now().Sub(began) >= cutTime {
			b.health.failed(errCut)
		}
	case errors.Is(err, block.ErrClosed) || point.Fault(err) != "":
	case point.StatusOf(err) == vfs.ErrJukebox:
		b.health.failed(err)
	default:
		b.health.answered() // it answered that the block is lost
	}
}

// close gives back the permit that this fetcher took. No Fetch may run any more.
func (b *fetcher) close() {
	if b.permit != nil {
		b.permit.giveBack()
	}
}

// callPermit is the permit that one fetcher takes for its call.
type callPermit struct {
	ctx     context.Context // of the call. That of a Fetch can end for the sake of another fetch
	isBulk  bool
	clock   point.Clock
	ask     func(ctx context.Context, bulk bool) error
	putBack func(ctx context.Context)

	// once and isTaken are the one result of one request, which all fetches of the call share.
	// They have no named states, so they need no internal/fsm table and no exemption (ADR
	// 0069 §11).
	once    sync.Once
	isTaken bool
}

// take says whether the call has its permit. Only the first take asks for it, and waits for
// at most permitTime. The others wait for the same result.
func (p *callPermit) take() bool {
	p.once.Do(func() {
		timed, stop := until(p.ctx, p.clock.After(permitTime))
		defer stop()
		p.isTaken = p.ask(timed, p.isBulk) == nil
	})
	return p.isTaken
}

// giveBack does nothing if this callPermit took none: the call can have one from elsewhere.
func (p *callPermit) giveBack() {
	if p.isTaken {
		p.isTaken = false
		p.putBack(p.ctx)
	}
}
