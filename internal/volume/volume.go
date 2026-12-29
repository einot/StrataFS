// Package volume is a filesystem of format 3 as objects in a bucket. It creates one,
// opens one, finds its root directory, stores a point by a swap of fsinfo, and reads
// fsinfo again while a mount runs.
//
// A write of fsinfo that has no usable reply is a doubt, and one read settles it. In doubt
// a mount writes nothing. A mount that has met another writer writes nothing more. A
// creation writes fsinfo last, and each run of it judges the bucket anew.
//
// It reaches the bucket only through Objects, which has no Delete. It starts no goroutine
// of its own, and holds no lock that its short methods need while a request runs or a line
// is logged. A creation uses the block layer, which starts one for each fetch, and closes
// it before it returns.
//
// Its input is hostile: whoever can write the bucket, or answers for it, chooses what
// every read gives. No error and no line of the log holds the encryption key or the id of
// the filesystem, or the ID of a writer, an attempt or a reservation. What they can show of
// the objects is limited: numbers, times, the names of blocks in hex, the key of an object
// as quoteKey gives it, and the label of an fsinfo, which is at most 64 bytes of printable
// ASCII. The label is in the log, and in the error for a reservation. What the store says
// beside the objects, such as the text of an error, is passed on as it is.
//
// Spec: docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §1, §3, §6, §7, §8, §9, §10, §12;
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §3
package volume

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"strata/internal/fsinfo"
	"strata/internal/fsm"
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

	// ErrLost says that the bucket holds data of a filesystem, and that strata-config or fsinfo is gone.
	ErrLost = errors.New("an object that every filesystem needs is gone")

	// Only of Run (§6), and never both. ErrConfigStored: a way on is --resume, with the key
	// file of this run. Not every stop with a strata-config in the bucket matches it.
	// ErrConfigTaken: the strata-config that is there is not of this run.
	ErrConfigStored = errors.New("strata-config is in the bucket, or can be")
	ErrConfigTaken  = errors.New("another run has written strata-config")
)

// Volume holds the base of one mount. Its methods are safe for concurrent use. Only
// one of Swap, Settle and Refresh runs at a time: a second call waits for the first,
// also if the context of the second ends. The other methods never wait for a request.
// There is nothing to close.
type Volume struct {
	bucket             namedObjects
	sealer             seal.Sealer
	log                *slog.Logger
	now                func() time.Time
	readOnly           bool
	allowUnconditional bool
	writer             fsinfo.ID // drawn for this Volume, so that it knows its own late writes
	label              string

	// turn is held by the one call that may read or write fsinfo, from its first look at
	// the fields to its last line in the log. It is taken before mu, never after it.
	turn           sync.Mutex
	warnedLevel    uint32 // under turn: the highest level that was warned of, or 0
	warnedReserved bool   // under turn: the warning of a reservation was logged
	snapshotsLog   bool   // under turn: the line about the snapshots was logged

	// The fields below are written with both turn and mu held, so either is enough to
	// read them. mu is never held during a request or a call of the log, so Info does not
	// wait for either.
	mu              sync.Mutex
	fsinfoKnowledge *fsm.Machine[fsinfoState, fsinfoEvent]
	base            *fsinfo.Info // replaced, and never changed, since Info gives it away
	etag            string       // of base, from the last reply or read that showed it
	attempt         *fsinfo.Info // the last one that was sent, until its outcome is known; else nil
	lastEpoch       uint64       // the highest that this mount has used or read
	contact         time.Time    // before the last request that showed what fsinfo holds
	diverged        error        // set once, and then the result of every call (exemption E20)
}

// Sealer works also after the Key was destroyed, for as long as the caller holds it.
func (v *Volume) Sealer() seal.Sealer {
	return v.sealer
}

// Info is the base, and nobody may change it. During a Swap, and in doubt, it is
// still the old base. An Info that was returned never changes.
func (v *Volume) Info() *fsinfo.Info {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.base
}

// RefreshEvery is how often the caller calls Refresh: 60 s, for both kinds (ADR 0067 §9).
func (v *Volume) RefreshEvery() time.Duration {
	// A read-only mount has to read within half of the window, and the least window that
	// fsinfo can hold is an hour.
	return time.Minute
}
