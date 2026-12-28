package point

// The Store of v0.3: the blocks go through the block layer, and the root goes into fsinfo.
// The name NewBucket is pinned nowhere else than in §13 and §15.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §4, §5, §13, §15

import (
	"context"
	"errors"
	"sync"
	"time"

	"strata/internal/block"
	"strata/internal/inode"
	"strata/internal/tree"
	"strata/internal/volume"
)

var errUploadEnded = errors.New("a goroutine that stored a block ended before its work")

// bucket is a Store without a state of its own.
type bucket struct {
	volume *volume.Volume
	layer  *block.Layer
}

// NewBucket is the Store of v0.3. Its Close closes l, so nobody else does.
func NewBucket(v *volume.Volume, l *block.Layer) Store {
	return &bucket{volume: v, layer: l}
}

// Durable takes both values from one Info. Two calls could give those of two points.
func (b *bucket) Durable() (root inode.FileRecord, change uint64) {
	info := b.volume.Info()
	return info.Active, info.Change
}

// uploadsAtOnce is how many blocks one Put stores at once (§4, step 4).
const uploadsAtOnce = 32

// Put stores the blocks. nil means that Layer.Store gave nil for every one of them.
//
// tree.Each does not fit: it runs 8, and its first error cancels the others. Here the
// running ones go on, since a block that is stored now is skipped at the next try.
//
// TLA+: docs/tla/ConsistencyPoint.tla StoreBlock
func (b *bucket) Put(ctx context.Context, blocks []tree.Block) (Report, error) {
	begun, before := time.Now(), b.sent()
	var (
		u       uploads
		wg      sync.WaitGroup
		slots   = make(chan struct{}, uploadsAtOnce)
		started = 0
	)
	for _, one := range blocks {
		// The slot comes first: whoever gave it back has noted its error before.
		slots <- struct{}{}
		if u.hasStopped() || ctx.Err() != nil {
			break
		}
		started++
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			u.store(ctx, b.layer, one)
		}()
	}
	wg.Wait()

	if err := u.result(ctx, started == len(blocks)); err != nil {
		return Report{}, err
	}
	return Report{Sent: b.sent() - before, Took: time.Since(begun)}, nil
}

// sent is the bytes of all uploads so far. A block that was skipped adds nothing.
func (b *bucket) sent() int64 {
	stats := b.layer.Stats()
	return stats.Data.PutBytes + stats.Meta.PutBytes
}

// Swap makes root durable with one write of fsinfo.
//
// TLA+: docs/tla/ConsistencyPoint.tla Swap
func (b *bucket) Swap(ctx context.Context, root inode.FileRecord, change uint64) (Report, error) {
	begun := time.Now()
	if err := b.volume.Swap(ctx, root, change); err != nil {
		return Report{}, err
	}
	return Report{Took: time.Since(begun)}, nil
}

// Settle tries once to end a doubt.
//
// TLA+: docs/tla/ConsistencyPoint.tla Settle
func (b *bucket) Settle(ctx context.Context) error {
	return b.volume.Settle(ctx)
}

// Refresh looks for another writer.
func (b *bucket) Refresh(ctx context.Context) (bool, error) {
	return b.volume.Refresh(ctx)
}

// Watch does nothing: here nothing happens without a call.
func (b *bucket) Watch(Listener) {}

// Quiet stops the prefetches.
func (b *bucket) Quiet() {
	b.layer.StopPrefetch()
}

// Close closes the block layer. It does not look at ctx.
func (b *bucket) Close(context.Context) error {
	b.layer.Close()
	return nil
}

// uploads is what the goroutines of one Put share (exemption E29).
//
// It needs no state machine (ADR 0068 §10): each field is only ever set, and a later
// error or panic replaces none, so no event is illegal.
type uploads struct {
	// mu guards the fields below. It is not held during a Store.
	mu         sync.Mutex
	refused    error // the first that says that strata made a wrong block
	failed     error // the first of all others
	panicked   bool
	panicValue any // that of the first panic
}

// store stores one block and notes how that ended. A panic here would end strata, so it
// is kept for the caller's goroutine. A Goexit would leave the block out without a word,
// so it is an error.
func (u *uploads) store(ctx context.Context, l *block.Layer, one tree.Block) {
	finished := false
	defer func() {
		if v := recover(); v != nil {
			u.notePanic(v)
		} else if !finished {
			u.note(errUploadEnded)
		}
	}()
	if err := l.Store(ctx, one.Ref, one.Plaintext); err != nil {
		u.note(err)
	}
	finished = true
}

func (u *uploads) note(err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch isRefused := isAny(err, block.ErrInvalid, block.ErrChanged); {
	case isRefused && u.refused == nil:
		u.refused = err
	case !isRefused && u.failed == nil:
		u.failed = err
	}
}

func (u *uploads) notePanic(v any) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.panicked {
		u.panicked, u.panicValue = true, v
	}
}

// hasStopped says whether no more uploads may start.
func (u *uploads) hasStopped() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.panicked || u.refused != nil || u.failed != nil
}

// result is the end of Put, after all goroutines have ended. isAll says whether every
// block was started. If not, and nothing was noted, ctx has ended.
func (u *uploads) result(ctx context.Context, isAll bool) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch {
	case u.panicked:
		panic(u.panicValue)
	case u.refused != nil:
		return u.refused
	case isAll && u.failed == nil:
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return u.failed
}
