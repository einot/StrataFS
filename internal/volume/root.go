package volume

// The root directory, without which a mount can serve nothing.
//
// Spec: docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §3, §7, §12

import (
	"context"
	"errors"
	"fmt"

	"strata/internal/inode"
)

// RootDirectory is step 9 of ADR 0067 §7. It returns record 1 of at, or an error if that
// is not a sound directory. A nil f, a zero c, and an at that f refuses give ErrInvalid.
// Every other error wraps its reason. It does not name the store, so the caller does.
func RootDirectory(ctx context.Context, f *inode.File, c inode.Codec, at inode.FileRecord) (inode.Record, error) {
	if f == nil || c == (inode.Codec{}) {
		return inode.Record{}, ErrInvalid
	}
	raw, err := f.Read(ctx, at, inode.Root)
	if errors.Is(err, inode.ErrInvalid) {
		return inode.Record{}, ErrInvalid
	}
	if err != nil {
		return inode.Record{}, errRootDirectory(err)
	}
	// Judge refuses a record 1 that is no directory, so the type needs no check here.
	state, record, err := c.Judge(inode.Root, &raw)
	if err != nil {
		return inode.Record{}, errRootDirectory(err)
	}
	if state != inode.StateUsed {
		// Any other number may be free, and Judge does not call that damage.
		return inode.Record{}, errRootDirectory(fmt.Errorf("inode record %d is free: %w", inode.Root, inode.ErrDamaged))
	}
	return record, nil
}

func errRootDirectory(reason error) error {
	return fmt.Errorf("the root directory cannot be read: %w", reason)
}
