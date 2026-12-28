package volume

// What a running mount reads again, and what it takes from that.
//
// Spec: docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §1, §5, §9, §12

import (
	"context"
	"time"

	"strata/internal/fsinfo"
)

// Refresh reads fsinfo again (ADR 0067 §9), on a writable Volume only in doubt or after
// W/4. It reports whether the base is now another fsinfo. It does not look at record 1.
// The caller of a read-only Volume does, with RootDirectory, before it serves the new
// root.
func (v *Volume) Refresh(ctx context.Context) (bool, error) {
	v.turn.Lock()
	defer v.turn.Unlock()
	if v.readOnly {
		return v.refreshReadOnly(ctx)
	}
	if v.diverged != nil {
		return false, v.diverged
	}
	if !v.inDoubt() && !v.readIsDue() {
		return false, nil
	}
	verdict, err := v.probe(ctx, logEvery)
	return err == nil && verdict != fsinfo.Unchanged, err
}

// readIsDue reports whether a writable mount that is Known has had no contact with fsinfo
// for W/4, or cannot tell since the clock went back. The caller holds turn.
func (v *Volume) readIsDue() bool {
	now := v.clock()
	// Every window fits: it has 4 bytes.
	quarter := time.Duration(v.base.Window) * time.Second / 4
	return now.Before(v.contact) || now.Sub(v.contact) >= quarter
}

// refreshReadOnly is Refresh for a read-only Volume. An error changes nothing, and is
// already in the log, but for that of a read that was cut off. The next call reads again.
// The caller holds turn.
//
// A read that failed was cut off if ctx has ended. Then strata did that itself, whatever
// the kind of the error (ADR 0067 §9).
//
// TLA+: docs/tla/FsinfoSwap.tla Refresh
func (v *Volume) refreshReadOnly(ctx context.Context) (bool, error) {
	base := v.base
	at := v.clock()
	got, etag, err := v.bucket.readFsinfo(ctx, v.sealer, v.readOnly)
	if err != nil {
		if ctx.Err() == nil {
			v.log.Error("fsinfo could not be used; the mount keeps its root",
				"our_epoch", base.Epoch, "err", err)
		}
		return false, err
	}
	switch {
	case got.Epoch > base.Epoch && got.Level >= base.Level:
		v.accept(got, etag, at)
		return true, nil
	case got.Writer == base.Writer && got.Attempt == base.Attempt:
		return false, nil
	}
	// An old copy, or a restored one. To take it would show the clients an older state
	// than the one that they have seen.
	v.log.Error("fsinfo is not newer than the one this mount holds; the mount keeps its root",
		"our_epoch", base.Epoch, "their_epoch", got.Epoch,
		"our_level", base.Level, "their_level", got.Level, "writer", got.Label)
	return false, ErrOlder
}

// accept adopts an fsinfo that Open or a read-only mount has read, and logs what the
// operator has to know of it. A writable mount needs it only once: each later base of it
// is a copy of the first in what is logged here. The caller holds turn, and not mu.
func (v *Volume) accept(info *fsinfo.Info, etag string, at time.Time) {
	v.adopt(info, etag, at)

	// The level of the base never falls, so the highest one stands for all that were
	// warned of.
	if info.Level > fsinfo.KnownLevel && info.Level > v.warnedLevel {
		v.warnedLevel = info.Level
		v.log.Warn(v.bucket.name + ": " + fsinfo.LevelWarning(info.Level))
	}
	// Once for the mount: a later reservation tells the reader nothing new.
	if info.Reservation.ID != (fsinfo.ID{}) && !v.warnedReserved {
		v.warnedReserved = true
		v.log.Warn(v.bucket.name + ": " + fsinfo.ReservedWarning(info.Label, info.Reservation.Since, info.Time))
	}
	if info.Snapshots != [256]byte{} && !v.snapshotsLog {
		v.snapshotsLog = true
		v.log.Info(v.bucket.name + ": the filesystem has snapshots, which this release of strata does not show")
	}
}
