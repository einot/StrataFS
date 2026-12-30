package volume

// How a point is stored: one conditional write of fsinfo, and one read that settles every
// reply that does not say that the write was stored.
//
// Spec: docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §8, §9, §10, §12

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/store"
)

// Swap makes one attempt. nil means that the point is stored. In doubt, it settles
// first, and writes nothing if that fails. ADR 0067 §8 has every step and every error. On
// a read-only Volume it returns ErrInvalid.
func (v *Volume) Swap(ctx context.Context, active inode.FileRecord, change uint64) error {
	if v.readOnly {
		return ErrInvalid
	}
	v.turn.Lock()
	defer v.turn.Unlock()
	if v.diverged != nil {
		return v.diverged
	}
	if v.inDoubt() {
		if _, err := v.probe(ctx, logEvery); err != nil {
			return err
		}
	}
	attempt, object, err := v.makeAttempt(active, change)
	if err != nil {
		return err
	}
	// A write under a context that has ended would only bring a doubt.
	if err := ctx.Err(); err != nil {
		return beside(ErrNotStored, err)
	}
	return v.send(ctx, attempt, object)
}

// Settle ends a doubt with one read, or returns ErrInDoubt or ErrDiverged (ADR 0067 §8).
// Without a doubt it returns nil and sends no request, also on a read-only Volume.
func (v *Volume) Settle(ctx context.Context) error {
	v.turn.Lock()
	defer v.turn.Unlock()
	if v.diverged != nil {
		return v.diverged
	}
	if !v.inDoubt() {
		return nil
	}
	_, err := v.probe(ctx, logEvery)
	return err
}

// makeAttempt makes the fsinfo that follows the base, and the object of it. The caller
// holds turn.
func (v *Volume) makeAttempt(active inode.FileRecord, change uint64) (*fsinfo.Info, []byte, error) {
	// Next refuses this too, but with the error for a wrong argument.
	if max(v.base.Epoch, v.lastEpoch) >= math.MaxInt64 {
		v.log.Error(ErrNoEpoch.Error(), "our_epoch", v.base.Epoch)
		return nil, nil, ErrNoEpoch
	}
	attempt, err := v.base.Next(fsinfo.Point{
		LastEpoch: v.lastEpoch,
		Time:      v.now().UnixNano(),
		Change:    change,
		Writer:    v.writer,
		Attempt:   fsinfo.NewID(),
		Label:     v.label,
		Active:    active,
	})
	if err != nil {
		return nil, nil, ErrInvalid
	}
	payload, err := attempt.Encode()
	if err != nil {
		return nil, nil, ErrInvalid
	}
	object, err := v.sealer.SealFsinfo(payload)
	if err != nil {
		return nil, nil, beside(ErrNotStored, err)
	}
	return attempt, object, nil
}

// send writes object, which is that of attempt, on the condition that fsinfo is still the
// base. Without an ETag in the reply, one read decides. The caller holds turn, and the
// mount is Known.
//
// TLA+: docs/tla/FsinfoSwap.tla SwapOK, SwapReplyLost, SwapRefused, SwapLate, SwapUnknown
func (v *Volume) send(ctx context.Context, attempt *fsinfo.Info, object []byte) error {
	at := v.clock()
	v.openAttempt(attempt)
	etag, writeErr := v.bucket.objects.PutIfMatch(ctx, seal.FsinfoObjectKey, object, v.etag)
	if writeErr == nil && etag != "" {
		// The point is stored, also if the table were to refuse the event. fire has
		// logged that.
		_ = v.fire(fsinfoSwapOK)
		v.adopt(attempt, etag, at)
		return nil
	}

	// A 412 is a doubt too: it does not say who wrote fsinfo, and a store can refuse a
	// condition that held.
	if err := v.fire(fsinfoSwapUnknown); err != nil {
		return beside(ErrInDoubt, err, writeErr)
	}
	if !errors.Is(writeErr, store.ErrUnsupported) {
		verdict, err := v.probe(ctx, logEvery)
		return swapResult(verdict, err, writeErr)
	}
	if !v.allowUnconditional {
		v.log.Error("the store does not support conditional writes, and this mount may not write fsinfo unconditionally",
			"our_epoch", v.base.Epoch)
		// The store can have done what it refused, so the read follows here too.
		verdict, err := v.probe(ctx, logEvery)
		return swapResult(verdict, err,
			fmt.Errorf("the store does not support conditional writes, and this mount may not write fsinfo unconditionally: %w", writeErr))
	}
	v.log.Warn("the store lacks conditional writes; concurrent mounts are unsafe")
	verdict, err := v.probe(ctx, fsinfo.Unchanged)
	if err != nil || verdict != fsinfo.Unchanged {
		// After Earlier the attempt is not sent: it follows the old base, so it would
		// leave the root of the new one out of the retained roots.
		return swapResult(verdict, err, writeErr)
	}
	return v.sendUnconditionally(ctx, attempt, object, writeErr)
}

// sendUnconditionally writes the same object once more, without a condition. The operator
// allowed that, the store has just refused a condition with refusal, and a read has shown
// the base. No reply of this write is trusted, so a second read decides alone. The caller
// holds turn, and the mount is Known.
//
// FsinfoSwap.tla leaves out a store without conditional writes, so this is no action of
// it.
func (v *Volume) sendUnconditionally(ctx context.Context, attempt *fsinfo.Info, object []byte, refusal error) error {
	if err := ctx.Err(); err != nil {
		return beside(ErrNotStored, err, refusal)
	}
	// The first read closed the attempt. Without it, the second would take a point that
	// is stored for an earlier one.
	v.openAttempt(attempt)
	writeErr := v.bucket.objects.Put(ctx, seal.FsinfoObjectKey, object)
	if err := v.fire(fsinfoSwapUnknown); err != nil {
		return beside(ErrInDoubt, err, refusal, writeErr)
	}
	verdict, err := v.probe(ctx, fsinfo.Ours)
	return swapResult(verdict, err, refusal, writeErr)
}

// swapResult is what Swap returns after a write that a read had to settle. verdict and
// err are those of probe. writeErrs are the errors of the writes of this call, and each
// can be nil.
func swapResult(verdict fsinfo.Verdict, err error, writeErrs ...error) error {
	switch {
	case verdict == fsinfo.Theirs:
		// It is remembered for later calls, which have no such write.
		return err
	case err != nil:
		return beside(err, writeErrs...)
	case verdict == fsinfo.Ours:
		return nil
	}
	return beside(ErrNotStored, writeErrs...)
}

// logEvery is the quiet of a probe that logs every verdict.
const logEvery fsinfo.Verdict = 0

// probe reads fsinfo once, and does what the verdict of ADR 0067 §8 asks. In doubt it is
// the settling read, and in Known the idle read. It logs the verdict, unless that is
// quiet. The caller holds turn, and the mount has not diverged.
//
// The error is nil for Ours, Unchanged and Earlier. After them the mount is Known. The
// verdict is 0 if the read decided nothing, or if the machine refused an event. The error
// is then ErrInDoubt beside the cause, but in Known it is that of the read alone.
//
// An idle read that decided nothing is logged only if ctx is still alive. If ctx has
// ended, strata cut the read off itself, and the store has not failed (ADR 0067 §9). The
// kind of the error cannot tell: a timeout of the store matches context.DeadlineExceeded
// too.
//
// TLA+: docs/tla/FsinfoSwap.tla SwapUnknown, ProbeOurs, ProbeUnchanged, ProbeEarlier, ProbeOlder, ProbeTheirs
func (v *Volume) probe(ctx context.Context, quiet fsinfo.Verdict) (fsinfo.Verdict, error) {
	base, doubt := v.base, v.inDoubt()
	at := v.clock()
	got, etag, err := v.bucket.readFsinfo(ctx, v.sealer, false)

	var level *fsinfo.LevelError
	switch {
	case errors.As(err, &level):
		// Nothing after the level was read, and Judge needs nothing else.
		got = &fsinfo.Info{Level: level.Level}
	case errors.Is(err, store.ErrNotFound):
		got = nil
	case err != nil && doubt:
		v.log.Error("fsinfo is in doubt, and the read that would settle it decided nothing",
			"our_epoch", base.Epoch, "err", err)
		return 0, beside(ErrInDoubt, err)
	case err != nil:
		if ctx.Err() == nil {
			v.log.Warn("fsinfo could not be read again", "our_epoch", base.Epoch, "err", err)
		}
		return 0, err
	}

	verdict := fsinfo.Judge(got, base, v.attempt, v.writer)
	if !doubt {
		if verdict == fsinfo.Unchanged {
			v.adopt(base, etag, at)
			return verdict, nil
		}
		// The mount no longer knows fsinfo, though it has sent nothing.
		if err := v.fire(fsinfoSwapUnknown); err != nil {
			return 0, beside(ErrInDoubt, err)
		}
	}

	switch verdict {
	case fsinfo.Ours:
		if err := v.fire(fsinfoProbeOurs); err != nil {
			return 0, beside(ErrInDoubt, err)
		}
		v.adopt(got, etag, at)
		if quiet != verdict {
			v.log.Info("a write of fsinfo whose outcome was in doubt was stored", "epoch", got.Epoch)
		}
		return verdict, nil
	case fsinfo.Unchanged:
		if err := v.fire(fsinfoProbeUnchanged); err != nil {
			return 0, beside(ErrInDoubt, err)
		}
		held := v.etag
		v.adopt(base, etag, at)
		if quiet != verdict {
			v.log.Warn("fsinfo is still the one this mount holds, so the doubt is over; the next point uses the ETag just read",
				"our_epoch", base.Epoch, "held_etag", held, "etag", etag)
		}
		return verdict, nil
	case fsinfo.Earlier:
		if err := v.fire(fsinfoProbeEarlier); err != nil {
			return 0, beside(ErrInDoubt, err)
		}
		v.adopt(got, etag, at)
		v.log.Warn("an earlier write of fsinfo by this mount was stored late; the next point follows it",
			"our_epoch", base.Epoch, "their_epoch", got.Epoch)
		return verdict, nil
	case fsinfo.Older:
		// Neither the base nor the attempt changes, and the epoch is below one that
		// already counts.
		v.log.Error("fsinfo is older than the one this mount holds; the mount stores nothing until a read shows something else",
			"our_epoch", base.Epoch, "their_epoch", got.Epoch, "writer", got.Label)
		return verdict, beside(ErrInDoubt, ErrOlder)
	}
	return fsinfo.Theirs, v.diverge(got, level)
}

// diverge remembers for good that this mount stores nothing more, and returns the error
// that every later call gets. got is nil if fsinfo is gone, and level is not nil if the
// level is above the known one. The caller holds turn, and not mu.
//
// TLA+: docs/tla/FsinfoSwap.tla Diverge
func (v *Volume) diverge(got *fsinfo.Info, level *fsinfo.LevelError) error {
	diverged := ErrDiverged
	if level != nil {
		diverged = beside(ErrDiverged, level)
	}
	v.mu.Lock()
	v.diverged = diverged
	v.mu.Unlock()

	switch {
	case level != nil:
		v.log.Error("the level of the filesystem was raised; this mount stores nothing more",
			"our_epoch", v.base.Epoch, "err", level)
	case got == nil:
		v.log.Error("fsinfo is gone; this mount stores nothing more", "our_epoch", v.base.Epoch)
	default:
		v.log.Error("another writer has written this bucket; copy what this mount has not stored before you stop it, and stop the other writer before you mount again",
			"our_epoch", v.base.Epoch, "their_epoch", got.Epoch, "writer", got.Label)
	}
	return diverged
}

// openAttempt says that attempt is about to be sent. From here on its epoch counts as
// used, whatever becomes of it. The caller holds turn, and not mu.
func (v *Volume) openAttempt(attempt *fsinfo.Info) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.attempt = attempt
	v.lastEpoch = max(v.lastEpoch, attempt.Epoch)
}

// adopt makes info the base, with the ETag that the reply or the read gave, and closes
// the attempt. at is the time before that request. The caller holds turn, and not mu.
func (v *Volume) adopt(info *fsinfo.Info, etag string, at time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.base, v.etag, v.attempt = info, etag, nil
	v.lastEpoch = max(v.lastEpoch, info.Epoch)
	v.contact = at
}

// clock is the time of the wall clock. The monotonic reading of Go can stop while a
// computer sleeps, so it is dropped.
func (v *Volume) clock() time.Time {
	return v.now().Round(0)
}

// beside returns an error that matches err and each cause that is not nil. The text has
// one line, if each of theirs has.
func beside(err error, causes ...error) error {
	for _, cause := range causes {
		if cause != nil {
			err = fmt.Errorf("%w: %w", err, cause)
		}
	}
	return err
}
