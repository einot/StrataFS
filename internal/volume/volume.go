// Package volume is a filesystem of format 3 as objects in a bucket. It opens one,
// finds its root directory, and reads fsinfo again while a mount runs. Nothing uses it
// yet.
//
// So far it only reads. A Volume of a writable mount can be opened, and cannot store a
// point.
//
// It reaches the bucket only through Objects, which has no Delete. It starts no
// goroutine, and holds no lock that its short methods need while a request runs or a
// line is logged.
//
// Its input is hostile: whoever can write the bucket, or answers for it, chooses what
// every read gives. No error and no line of the log holds the encryption key or the id of
// the filesystem, or the ID of a writer or an attempt. What they can show of the objects
// is limited: numbers, the names of blocks in hex, the key of an object as quoteKey
// gives it, and in the log the label of an fsinfo, which is at most 64 bytes of printable
// ASCII. What the store says beside the objects, such as the text of an error, is passed
// on as it is.
//
// Spec: docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §1, §3, §7, §9, §12
package volume

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"strata/internal/fsinfo"
	"strata/internal/seal"
	"strata/internal/store"
)

// Objects is all that this package may ask of a bucket. Every store.Store is one.
// It has no Delete, so nothing here can delete an object.
type Objects interface {
	store.Reader
	GetWithETag(ctx context.Context, key string) ([]byte, string, error)
	Put(ctx context.Context, key string, data []byte) error
	PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error)
	Name() string
}

// Options is what Open needs.
type Options struct {
	Objects            Objects
	Encrypted          bool      // --key-file was given
	Key                *seal.Key // the caller destroys it once Open returned, also with an error
	ReadOnly           bool
	AllowUnconditional bool
	Label              string // any string. fsinfo.Next cuts and cleans it
	Log                *slog.Logger
	Now                func() time.Time // nil for time.Now
}

// The errors of this package (ADR 0067 §8, §9, §12).
var (
	// ErrNotStored says that the caller can try again.
	ErrNotStored = errors.New("the point was not stored")

	// ErrInDoubt says that the caller can try again.
	ErrInDoubt = errors.New("it is not known what fsinfo holds")

	// ErrDiverged is for good. It is beside a *fsinfo.LevelError if the level is too
	// high.
	ErrDiverged = errors.New("another writer has written this bucket")

	// ErrOlder is beside ErrInDoubt, and alone for a read-only mount.
	ErrOlder = errors.New("fsinfo is older than the one this mount holds")

	// ErrNoEpoch is for good.
	ErrNoEpoch = errors.New("fsinfo has the last epoch, so this filesystem can store nothing more; copy its files into a new one")

	// ErrInvalid is a fault of the caller, and says nothing about the bucket.
	ErrInvalid = errors.New("invalid argument")
)

// Volume holds the base of one mount. Its methods are safe for concurrent use. Only
// one Refresh runs at a time: a second call waits for the first, also if the context of
// the second ends. The other methods never wait for a request. There is nothing to
// close.
type Volume struct {
	bucket   namedObjects
	sealer   seal.Sealer
	readOnly bool
	log      *slog.Logger

	// turn is held by the one call that may read fsinfo, from its request to its last
	// line in the log. It is taken before mu, never after it.
	turn         sync.Mutex
	warnedLevel  uint32 // under turn: the highest level that was warned of, or 0
	snapshotsLog bool   // under turn: the line about the snapshots was logged

	// mu guards the base. It is never held during a request or a call of the log, so
	// Info does not wait for either.
	mu   sync.Mutex
	base *fsinfo.Info // replaced, and never changed, since Info gives it away
	etag string       // of base, from the same response
}

// Sealer works also after the Key was destroyed, for as long as the caller holds it.
func (v *Volume) Sealer() seal.Sealer {
	return v.sealer
}

// Info is the base, and nobody may change it. An Info that was returned never changes.
func (v *Volume) Info() *fsinfo.Info {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.base
}

// RefreshEvery is how often the caller calls Refresh: 60 s, for both kinds of mount. A
// read-only mount has to read within half of the window, and the least window that
// fsinfo can hold is an hour (ADR 0067 §9).
func (v *Volume) RefreshEvery() time.Duration {
	return time.Minute
}
