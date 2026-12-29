package bucketfs

// The numbers of the whole filesystem.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §3, §9

import (
	"context"

	"strata/internal/vfs"
)

// A bucket has no size, so a client sees a fixed room that no user can fill.
const (
	freeBytes = 1 << 50
	freeFiles = 1 << 30
)

// FSStat gives the totals of the moment. TotalFiles less FreeFiles is the number of objects.
func (f *FS) FSStat(ctx context.Context, h vfs.Handle) (vfs.Stat, error) {
	if _, err := f.objectNow(ctx, h); err != nil {
		return vfs.Stat{}, err
	}
	// Bytes is below 2^63, so the sum cannot wrap.
	t := f.points.Sets().Totals()
	return vfs.Stat{
		TotalBytes: t.Bytes + freeBytes,
		FreeBytes:  freeBytes,
		AvailBytes: freeBytes,
		TotalFiles: t.Inodes + freeFiles,
		FreeFiles:  freeFiles,
	}, nil
}
