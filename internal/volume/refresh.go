package volume

// What a running mount reads again, and what it takes from that.
//
// Spec: docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §1, §5, §9, §12

import (
	"context"

	"strata/internal/fsinfo"
)

// Refresh reads fsinfo again, and reports whether the base is now another fsinfo. It does
// not look at record 1. The caller of a read-only Volume does, with RootDirectory, before
// it serves the new root.
//
// For a read-only Volume, an error changes nothing, and is already in the log. The next
// call reads again.
func (v *Volume) Refresh(ctx context.Context) (bool, error) {
	if !v.readOnly {
		// Part P5b of ADR 0067 replaces this with the idle read of a writable mount.
		return false, ErrInvalid
	}
	v.turn.Lock()
	defer v.turn.Unlock()

	// Only the holder of turn replaces the base, so it stays the same during the read.
	base := v.Info()
	got, etag, err := v.bucket.readFsinfo(ctx, v.sealer, v.readOnly)
	if err != nil {
		v.log.Error("fsinfo could not be used; the mount keeps its root",
			"our_epoch", base.Epoch, "err", err)
		return false, err
	}
	switch {
	case got.Epoch > base.Epoch && got.Level >= base.Level:
		v.accept(got, etag)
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

// accept makes info the base, and logs what the operator has to know of it. The caller
// holds turn, and not mu.
func (v *Volume) accept(info *fsinfo.Info, etag string) {
	v.mu.Lock()
	v.base, v.etag = info, etag
	v.mu.Unlock()

	// The level of the base never falls, so the highest one stands for all that were
	// warned of.
	if info.Level > fsinfo.KnownLevel && info.Level > v.warnedLevel {
		v.warnedLevel = info.Level
		v.log.Warn(v.bucket.name + ": " + fsinfo.LevelWarning(info.Level))
	}
	if info.Snapshots != [256]byte{} && !v.snapshotsLog {
		v.snapshotsLog = true
		v.log.Info(v.bucket.name + ": the filesystem has snapshots, which this release of strata does not show")
	}
}
