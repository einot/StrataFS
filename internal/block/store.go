package block

// The stores: the one place that decides whether a block is uploaded, and the
// only code that calls Put. A nil from Store lets a caller reference the block,
// so whatever is in doubt here leads to an upload or to an error.
//
// Spec: docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §2, §7, §8, §9, §10, §12, §21;
// docs/adr/0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md §5

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"

	"strata/internal/seal"
)

// uploadStep is what a Store does next about its block.
type uploadStep uint8

const (
	uploadSkip uploadStep = iota + 1
	uploadAsk             // with a HEAD, and then decide again
	uploadPut
)

func (s uploadStep) String() string {
	switch s {
	case uploadSkip:
		return "skip"
	case uploadAsk:
		return "ask"
	case uploadPut:
		return "put"
	}
	return fmt.Sprintf("uploadStep(%d)", uint8(s))
}

// headAnswer is what a Store knows from a HEAD.
type headAnswer uint8

const (
	headOff      headAnswer = iota + 1 // HEAD is off for the kind
	headNotAsked                       // HEAD is on, and was not asked
	headMatches                        // it found an object of exactly the length of the sealed body
	headOther                          // it answered anything else
)

// decideUpload is the upload decision. It is pure.
//
// Whatever it does not name is an upload: a needless one costs a PUT, and a
// needless skip loses a block. So a Known block whose HEAD did not find it is
// uploaded too, since the HEAD can be the newer answer.
func decideUpload(s blockState, head headAnswer) uploadStep {
	switch s {
	case blockUnknown:
		switch head {
		case headNotAsked:
			return uploadAsk
		case headMatches:
			return uploadSkip
		}
	case blockKnown:
		switch head {
		case headOff, headNotAsked, headMatches:
			return uploadSkip
		}
	}
	return uploadPut
}

// storeJoins lets one Store at a time work on an object. The others wait for it.
//
// The key is the object and not the Ref, since two metadata kinds of one name
// are one object.
//
// mu is a leaf lock: nothing is acquired, called or logged while it is held.
type storeJoins struct {
	mu    sync.Mutex
	turns map[knowledgeKey]*storeTurn
}

// storeTurn is the work of one leader. Only the leader writes answered and err,
// before done is closed, and others read them only after that.
//
// answered begins false, which tells the joined calls to start again. So a
// leader that ends in any way but with the answer of a PUT, a panic included,
// hands them nothing.
type storeTurn struct {
	done     chan struct{}
	answered bool  // a PUT gave err, which is nil if the block is stored
	err      error // the store's own
}

func newStoreJoins() *storeJoins {
	return &storeJoins{turns: make(map[knowledgeKey]*storeTurn)}
}

// enter returns the turn that runs for key, or a new one that the caller leads
// and must end. joined, unless it is nil, counts a call that found one. That is
// in the hold, so that a caller that waits is always counted.
func (j *storeJoins) enter(key knowledgeKey, joined *atomic.Int64) (turn *storeTurn, leads bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if turn, ok := j.turns[key]; ok {
		if joined != nil {
			joined.Add(1)
		}
		return turn, false
	}
	turn = &storeTurn{done: make(chan struct{})}
	j.turns[key] = turn
	return turn, true
}

// end takes the leader's turn away and wakes the calls that joined it. Both are
// in one hold, so one key never has two leaders.
func (j *storeJoins) end(key knowledgeKey, turn *storeTurn) {
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.turns, key)
	close(turn.done)
}

// Store makes sure that the block want, whose plaintext the caller has, is in
// the bucket. want comes from Name.
//
// nil means that the block may be referenced: this mount stored it, or has
// fetched and verified it, or a HEAD that Options asks for found it. After any
// error it may or may not be in the bucket.
//
// If ctx ends before there is a result, the error is ctx.Err() itself. Any other
// error is an *Error. It wraps ErrChanged if plaintext does not have the name
// want. That is found only by a call that seals, and not if the block is already
// known to be stored, or if another Store of it answers this call.
//
// The caller may not change plaintext before Store returns. Store keeps no
// reference to it. A request of its own runs in the caller's goroutine, so Store
// returns only when that has returned.
func (l *Layer) Store(ctx context.Context, want Ref, plaintext []byte) error {
	joined := false
	for {
		if l.scheduler.closed() {
			return storeError(want, ErrClosed)
		}
		if !validRef(want) {
			return storeError(want, ErrInvalid)
		}
		if n, limit := int64(len(plaintext)), l.maxPlaintext(want.Kind); n > limit {
			return storeError(want, fmt.Errorf("%w: %d bytes is above the limit of %d", ErrInvalid, n, limit))
		}
		counters := l.counters.of(want.Kind)
		if decideUpload(l.knowledge.lookup(want), l.headSetting(want.Kind)) == uploadSkip {
			counters.skippedKnown.Add(1)
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		// A call counts as joined once, however often it starts again.
		count := &counters.storeJoins
		if joined {
			count = nil
		}
		turn, leads := l.joins.enter(knowledgeKeyOf(want), count)
		if leads {
			return l.leadStore(ctx, want, plaintext, turn)
		}
		joined = true
		if again, err := l.awaitStore(ctx, want, turn); !again {
			return err
		}
	}
}

// headSetting is what a Store of kind k knows from a HEAD before it asks.
func (l *Layer) headSetting(k seal.Kind) headAnswer {
	on := l.headMeta
	if k == seal.KindData {
		on = l.headData
	}
	if on {
		return headNotAsked
	}
	return headOff
}

// storeError makes an *Error for one call, which shares it with no other: a call
// that joined can have another kind. It returns an error for the reason that
// fetchError does.
func storeError(want Ref, err error) error {
	return &Error{Op: "store", Ref: want, Err: err}
}

// awaitStore waits for the leader of turn, and says whether the call must start
// again. It takes only the answer of a PUT. A skip of the leader rests on what
// the leader saw, and that can be older than this call.
func (l *Layer) awaitStore(ctx context.Context, want Ref, turn *storeTurn) (again bool, err error) {
	select {
	case <-turn.done:
	case <-l.scheduler.closing:
	case <-ctx.Done():
	}

	// Several can be ready, and the answer of a PUT outweighs the others.
	ended := false
	select {
	case <-turn.done:
		ended = true
	default:
	}
	if ended && turn.answered {
		if turn.err != nil {
			return false, storeError(want, turn.err)
		}
		// The leader still worked after its PUT had answered, and a fetch can have
		// found the block missing in that time.
		return l.knowledge.lookup(want) == blockSuspect, nil
	}
	if l.scheduler.closed() {
		return false, storeError(want, ErrClosed)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return true, nil
}

// leadStore stores want for this call and for those that join turn. What must
// happen whatever the sealer, the store and the tier do is deferred: a panic, or
// a runtime.Goexit, is the caller's to see, and strands nobody.
//
// The slot goes back before the turn ends, and the turn ends after everything
// else, so a joined call returns to a block that is cached and a slot that is
// free.
func (l *Layer) leadStore(ctx context.Context, want Ref, plaintext []byte, turn *storeTurn) error {
	defer l.joins.end(knowledgeKeyOf(want), turn)
	counters := l.counters.of(want.Kind)

	// Another leader can have stored the block since this call last looked.
	head := l.headSetting(want.Kind)
	step := decideUpload(l.knowledge.lookup(want), head)
	if step == uploadSkip {
		counters.skippedKnown.Add(1)
		return nil
	}

	// Once for the copy of the plaintext, and once for the body.
	uploadCtx, release, err := l.scheduler.acquire(ctx, 2*l.sealer.MaxBody(want.Kind))
	if err != nil {
		if err == ErrClosed {
			return storeError(want, err)
		}
		return err // the caller's own ctx.Err()
	}
	defer release()

	// The only read of plaintext. The bytes that are cached are then the bytes
	// that were named and sealed, even if the caller changes its buffer.
	own := make([]byte, len(plaintext))
	copy(own, plaintext)
	body, err := l.sealer.Seal(want.Kind, own, want.Name)
	if err != nil {
		if errors.Is(err, seal.ErrNameMismatch) {
			err = fmt.Errorf("%w: %w", ErrChanged, err)
		}
		return storeError(want, err)
	}

	if step == uploadAsk {
		if err := uploadEnded(uploadCtx, want); err != nil {
			return err
		}
		counters.heads.Add(1)
		info, err := l.objects.Head(uploadCtx, want.Key())
		head = headOther
		if err == nil {
			counters.headsFound.Add(1)
			if info.Size == int64(len(body)) {
				head = headMatches
			}
		}
		// A HEAD sees only the length. A fetch can have found damage since the
		// last look, and the match would hide it.
		if decideUpload(l.knowledge.lookup(want), head) == uploadSkip {
			counters.skippedHead.Add(1)
			return nil
		}
	}

	if err := uploadEnded(uploadCtx, want); err != nil {
		return err
	}
	counters.puts.Add(1)
	if err := l.objects.Put(uploadCtx, want.Key(), body); err != nil {
		// This look comes before the release, which ends uploadCtx too. A PUT that
		// was cut says nothing to the calls that joined.
		if ended := uploadEnded(uploadCtx, want); ended != nil {
			return ended
		}
		counters.putErrors.Add(1)
		turn.answered, turn.err = true, err
		return storeError(want, err)
	}

	// The block is stored, whatever has ended meanwhile. The answer comes first,
	// so that a panic below cannot take it from the calls that joined.
	turn.answered = true
	counters.putBytes.Add(int64(len(body)))
	if l.fireBlock(want, blockStored).Repaired {
		writeRecord(l.log, slog.LevelInfo, "block repaired", "key", want.Key(), "kind", want.Kind.String())
	}
	l.cache.put(want, own)
	if l.tier != nil {
		l.tier.Put(want, body)
	}
	return nil
}

// uploadEnded returns nil while uploadCtx is alive, and otherwise the error of
// the Store that it was given to: ErrClosed if the layer ended it, and else the
// caller's own ctx.Err(). Only the context can tell. The error of a request
// cannot, since a store error can match context.DeadlineExceeded.
func uploadEnded(uploadCtx context.Context, want Ref) error {
	err := uploadCtx.Err()
	if err != nil && context.Cause(uploadCtx) == ErrClosed {
		return storeError(want, ErrClosed)
	}
	return err
}

// Forget makes a block that is known to be stored unknown again, so that the
// next Store of it does not skip. A block that a fetch found damaged, missing or with
// a block version that this release does not know stays as it is. Forget ignores an
// invalid Ref, leaves the cache alone, and works on a closed layer. It does not stop
// a Store that already runs.
func (l *Layer) Forget(r Ref) {
	if !validRef(r) {
		return
	}
	l.knowledge.forget(r)
}
