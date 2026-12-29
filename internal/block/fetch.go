package block

// The fetches: what a caller gets, and the code of a flight, which asks the tier
// and then the store, and checks every body before anybody sees it.
//
// Spec: docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §2, §4, §6, §7, §10;
// docs/adr/0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md §3, §5;
// docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §5, §9

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"strata/internal/fsm"
	"strata/internal/seal"
	"strata/internal/store"
)

// Fetch returns the plaintext of r, which has passed every check of the sealer.
//
// The slice is shared with the cache and with other callers, so nobody may change
// it. The slice of an empty block can be nil, so only the error says whether the
// call failed. A cached block is returned even if ctx has ended. If ctx ends
// before there is a result, the error is ctx.Err() itself. Any other error is an
// *Error. No failure is remembered.
func (l *Layer) Fetch(ctx context.Context, r Ref) ([]byte, error) {
	if l.scheduler.closed() {
		return nil, fetchError(r, ErrClosed)
	}
	if !validRef(r) {
		return nil, fetchError(r, ErrInvalid)
	}
	plaintext, outcome, err := l.scheduler.fetch(ctx, r, l.fetchNeed(r), l.fetchCode(r))
	l.counters.of(r.Kind).countFetch(outcome)
	if err == nil {
		return plaintext, nil
	}
	// The place where an error was made decides what it is. errors.Is would not
	// do: a store error can match context.DeadlineExceeded while ctx is alive.
	if _, ok := err.(*Error); ok {
		return nil, err // made by the flight, and shared by all its waiters
	}
	switch err {
	case ErrClosed:
		return nil, fetchError(r, err)
	case errFetchPanicked:
		return nil, fetchError(r, faultOf(err))
	}
	return nil, err // the caller's own ctx.Err()
}

// Prefetch asks for r without waiting for it, and returns whether the block is
// queued or being fetched. True is no promise that the fetch happens. The request
// is withdrawn when ctx ends.
func (l *Layer) Prefetch(ctx context.Context, r Ref) bool {
	if !validRef(r) {
		return false
	}
	counters := l.counters.of(r.Kind)
	switch l.scheduler.prefetch(ctx, r, l.fetchNeed(r), l.fetchCode(r)) {
	case prefetchQueued, prefetchJoined:
		counters.prefetches.Add(1)
		return true
	case prefetchStopped, prefetchNoShare, prefetchTooLarge, prefetchQueueFull:
		counters.prefetchRefused.Add(1)
	}
	return false
}

// validRef reports whether r can name a block. The zero name stands for a hole.
func validRef(r Ref) bool {
	return r.Kind.Valid() && r.Name != (seal.Name{})
}

// fetchError returns an error and not an *Error, so that no nil pointer can
// become an error that is not nil.
func fetchError(r Ref, err error) error {
	return &Error{Op: "fetch", Ref: r, Err: err}
}

// fetchNeed is the memory that a flight of r reserves: once for the body, and
// once for the plaintext.
func (l *Layer) fetchNeed(r Ref) int64 {
	return 2 * l.sealer.MaxBody(r.Kind)
}

// fetchCode is the code of a flight of r, for the scheduler.
func (l *Layer) fetchCode(r Ref) func(context.Context) ([]byte, error) {
	return func(ctx context.Context) ([]byte, error) {
		return l.fetchBlock(ctx, r)
	}
}

// fetchBlock is one flight. It runs with no lock held, and every error that it
// returns is an *Error. ctx is the flight's, and no caller's.
func (l *Layer) fetchBlock(ctx context.Context, r Ref) ([]byte, error) {
	limit := l.sealer.MaxBody(r.Kind)
	counters := l.counters.of(r.Kind)

	if l.tier != nil {
		if body, ok := l.tier.Get(ctx, r, limit); ok {
			// A local cache is no evidence about the bucket, so nothing here fires
			// an event.
			plaintext, err := l.sealer.Open(r.Kind, r.Name, body)
			switch {
			case err == nil:
				counters.tierHits.Add(1)
				return plaintext, nil
			case errors.Is(err, seal.ErrCorrupt):
				err = damagedBy(err)
			case errors.Is(err, seal.ErrNewer):
				// A local file whose first bytes are wrong looks like this too, and must
				// not hide a sound object of the bucket. So the store decides.
			default:
				// A fault of this process, which the store's body would meet too.
				return nil, fetchError(r, faultOf(err))
			}
			counters.tierDamaged.Add(1)
			l.tier.Drop(r)
			l.logBlock(slog.LevelWarn, "local cache entry failed verification", r, err)
		} else {
			counters.tierMisses.Add(1)
		}
	}

	// Only this look at ctx decides anything. Once the store has answered, the
	// answer is true of the bucket, whoever still waits for it.
	if err := ctx.Err(); err != nil {
		return nil, fetchError(r, err)
	}

	counters.gets.Add(1)
	body, err := l.objects.Get(store.WithMaxBytes(ctx, limit), r.Key())
	if err != nil {
		var tooLarge *store.TooLargeError
		switch {
		case errors.Is(err, store.ErrNotFound):
			counters.missing.Add(1)
			err = fmt.Errorf("%w: %w", ErrMissing, err)
			l.recordFailure(r, blockGetNotFound, "block missing", err)
		case errors.As(err, &tooLarge):
			counters.damaged.Add(1)
			err = damagedBy(err)
			l.recordFailure(r, blockVerifyFailed, "block failed verification", err)
		case ctx.Err() == nil:
			// This look is for the count alone: a GET that was cut is no failure of
			// the store.
			counters.getErrors.Add(1)
		}
		// Any failure but the first two says nothing about the object. It is not
		// logged, since its text can quote what a server sent.
		return nil, fetchError(r, err)
	}
	counters.getBytes.Add(int64(len(body)))

	plaintext, err := l.sealer.Open(r.Kind, r.Name, body)
	if err != nil {
		switch {
		case errors.Is(err, seal.ErrCorrupt):
			counters.damaged.Add(1)
			err = damagedBy(err)
			l.recordFailure(r, blockVerifyFailed, "block failed verification", err)
		case errors.Is(err, seal.ErrNewer):
			// Not called damage, so nothing is counted or logged, a first overflow
			// included. But an object that was overwritten most often looks like this,
			// and while the block counted as Known, no Store would repair it.
			l.fireBlock(r, blockVerifyFailed)
			err = faultOf(err)
		default:
			err = faultOf(err)
		}
		return nil, fetchError(r, err)
	}
	l.fireBlock(r, blockVerified)
	if l.tier != nil {
		// The store's own reply. It shares no memory with the plaintext, so a tier
		// that changed it could not change the cache, where nothing would find it.
		l.tier.Put(r, body)
	}
	return plaintext, nil
}

// damagedBy is the error for a body that err shows to be damaged.
func damagedBy(err error) error {
	return fmt.Errorf("%w: %w", ErrDamaged, err)
}

// faultOf is the error for a fetch that err ended inside strata. A version that this
// release does not know is in the bytes and no fault, so that error stays as it is.
func faultOf(err error) error {
	if errors.Is(err, seal.ErrNewer) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrFault, err)
}

// recordFailure fires ev for a block that the store does not have whole, and logs
// it. The first failure that the knowledge has no room for is logged too.
func (l *Layer) recordFailure(r Ref, ev blockEvent, msg string, err error) {
	change := l.fireBlock(r, ev)
	l.logBlock(slog.LevelError, msg, r, err)
	if change.FirstOverflow {
		writeRecord(l.log, slog.LevelError, "too many damaged blocks to remember")
	}
}

// fireBlock tells the knowledge what the store answered. The table has every edge
// that is fired here, so an error cannot happen. It would not change what the
// answer was, so it is only logged.
func (l *Layer) fireBlock(r Ref, ev blockEvent) blockChange {
	change, err := l.knowledge.fire(r, ev)
	if err == nil {
		return change
	}
	var illegal *fsm.IllegalError[blockState, blockEvent]
	if errors.As(err, &illegal) {
		writeRecord(l.log, slog.LevelError, "illegal transition",
			"machine", illegal.Machine, "from", illegal.From.String(), "event", illegal.On.String(), "err", err)
		return change
	}
	// The knowledge refused the event itself, before it looked at a state.
	writeRecord(l.log, slog.LevelError, "illegal transition",
		"machine", blockStates.Name(), "event", ev.String(), "err", err)
	return change
}

// logBlock writes the record of a block that failed.
func (l *Layer) logBlock(level slog.Level, msg string, r Ref, err error) {
	writeRecord(l.log, level, msg, "key", r.Key(), "kind", r.Kind.String(), "err", err)
}
