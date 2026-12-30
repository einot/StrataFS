// Package bucketfs is the filesystem of bucket format 3 as the NFS server sees it. It
// answers each call from one view of internal/change, and reads old blocks only from the
// stored root of that view. internal/point makes the changes and stores them.
//
// The package holds no change and has no second copy of the namespace. It stores nothing
// itself: only internal/point and internal/volume write to the bucket.
//
// A read waits while the store is away: the client gets vfs.ErrJukebox and sends the call
// again. Only data that is missing or damaged, or that this release cannot read, gives
// vfs.ErrIO. One function, (*FS).judge, decides between the two for each error.
//
// The package logs the start, as "filesystem opened", an outage of the store, an object that
// cannot be read, a name that does not match its object, a fault of strata, and the counters
// of the block layer. No line has the name of a file. Only the line for an outage has the
// text of an error, and that is the text of the store.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §1, §2, §3, §4, §5, §6
package bucketfs

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"strata/internal/block"
	"strata/internal/inode"
	"strata/internal/point"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
	"strata/internal/volume"
)

// Options is what Open needs.
type Options struct {
	Objects            volume.Objects // the bucket, for fsinfo and for the blocks
	Encrypted          bool           // --key-file was given
	Key                *seal.Key      // the caller destroys it once Open has returned, also with an error
	ReadOnly           bool
	AllowUnconditional bool
	Label              string
	CacheBytes         int64         // of the block cache. 0 caches nothing
	MaxDirty           int64         // --max-dirty
	Interval           time.Duration // --commit-interval
	AsyncNamespace     bool          // --async-namespace

	TakePermit   func(ctx context.Context, bulk bool) error // sunrpc.TakePermit; nil for none
	ReturnPermit func(ctx context.Context)                  // sunrpc.ReturnPermit; nil exactly if TakePermit is

	Clock point.Clock // nil for that of the system
	Log   *slog.Logger
}

// MaxDirtyError is the result of Open for a MaxDirty that is too small for the filesystem.
type MaxDirtyError struct{ Given, Least int64 }

func (e *MaxDirtyError) Error() string {
	return fmt.Sprintf("--max-dirty is %d bytes, and this filesystem needs at least %d", e.Given, e.Least)
}

// FS is a mounted filesystem of format 3. All its methods can run at the same time.
type FS struct {
	points *point.Points
	layer  *block.Layer

	// What the configuration object of the filesystem settles for good.
	sealer seal.Sealer
	layout tree.Layout // of the data of files
	codec  inode.Codec
	fsid   uint64

	root vfs.Handle
	verf [8]byte

	asyncNamespace bool

	// Both are nil if no permit is needed.
	takePermit   func(ctx context.Context, bulk bool) error
	returnPermit func(ctx context.Context)

	clock  point.Clock
	log    *slog.Logger
	health *storeReads

	// closing ends the goroutine that logs the counters, and countersEnded is closed when
	// that has ended.
	closing       chan struct{}
	countersEnded chan struct{}

	closeOnce sync.Once
	closeErr  error // of Close. Only closeOnce guards it
}

var _ vfs.FS = (*FS)(nil)

// Close stores the last changes and ends the mount. ctx needs a deadline (ADR 0068, O7). Its error is that of
// point.Points.Stop. A second call returns what the first did.
//
// TLA+: docs/tla/NfsDurability.tla FinalCommit
func (f *FS) Close(ctx context.Context) error {
	f.closeOnce.Do(func() {
		f.closeErr = f.points.Stop(ctx)
		close(f.closing)
		<-f.countersEnded
		// Stop has closed the block layer, so these counts are final.
		f.logCounters(slog.LevelInfo, f.Stats())
	})
	return f.closeErr
}

// WriteVerf is the write verifier for nfs.NewServer: 8 random bytes, drawn once by Open.
func (f *FS) WriteVerf() [8]byte {
	return f.verf
}

// Stats is the counters of the block layer.
func (f *FS) Stats() block.Stats {
	return f.layer.Stats()
}
