package bucketfs

// How a client makes sure that its earlier changes are stored.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §4, §5, §7

import (
	"context"

	"strata/internal/point"
	"strata/internal/vfs"
)

// Commit waits until every change that was made before it is durable, whatever the file and
// the range: a point stores all changes together (ADR 0068, Assumption 3). It asks no policy,
// since it changes nothing.
//
// TLA+: docs/tla/NfsDurability.tla OwnCommit, OwnCommitFails
func (f *FS) Commit(ctx context.Context, h vfs.Handle, off uint64, count uint32) error {
	at, err := decodeHandle(h)
	if err != nil {
		return err
	}
	// The look has given its permit back when it returns, and Flush takes its own.
	err = f.look(ctx, at.number, false, func(ctx context.Context, r *reader) error {
		_, err := r.resolve(ctx, at, f.points.Sets().ViewObject(at.number))
		return err
	})
	if err != nil {
		return err
	}
	if err := f.points.Flush(ctx); err != nil {
		return point.StatusOf(err)
	}
	return nil
}
