// Package inspect describes and checks a filesystem of format 3. It writes nothing: a
// Bucket has no method that writes, and what stands in for one sends no request.
//
// Open reads what a read-only mount reads at its start. Check then looks at one state of
// the filesystem, the one that Open found, and reports what is wrong with it. It returns
// nil only if everything that its options ask for was looked at. If it is not sure that a
// case was looked at, it says so with a finding of KindUnchecked, and never with nil.
//
// Its input is hostile: whoever can write the bucket, or answers for it, chooses what every
// read gives. No number of the bucket sizes an allocation without a bound, and a table that
// is full makes the check incomplete, and not the memory larger.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §3, §4, §5, §6, §7, §8, §9, §11;
// docs/adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md §11;
// docs/adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md §2, §3;
// docs/adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md §9;
// docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §1, §3, §7, §9
package inspect

import (
	"context"
	"errors"
	"log/slog"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/tree"
	"strata/internal/volume"
)

// Bucket is all that this package may ask of a bucket. Every store.Store is one.
type Bucket interface {
	store.Reader
	GetWithETag(ctx context.Context, key string) ([]byte, string, error)
	Name() string
}

// Options is what Open needs. Encrypted says that a key was given. A nil Bucket or Log, and an
// Encrypted that does not fit Key, give the errors of volume.Open, and no request is made.
type Options struct {
	Bucket    Bucket
	Encrypted bool
	Key       *seal.Key    // the caller destroys it once Open has returned, also with an error
	Log       *slog.Logger // the warnings of ADR 0067 §1 and §9
}

// Description is what is known of a filesystem. After an error it has what was found out before.
type Description struct {
	Config *seal.UnverifiedConfig // nil if no sound strata-config was read

	// IsVerified says that the check of Config fits. For an encrypted filesystem it needs the key, so
	// nobody without the key has altered Config. For a plain one it is a digest that anybody can
	// compute. It then excludes an accident, and not a deliberate change. So it is true for a plain
	// filesystem whose digest fits also if a key was given, which Open refuses.
	IsVerified bool

	Info *fsinfo.Info // nil if no sound fsinfo was read
}

// CheckOptions says what Check does. A number of zero or less selects its default.
type CheckOptions struct {
	Contents bool // fetch every chunk

	// Progress is nil for none, and is never called twice at once. Each pass of a step begins with a
	// call whose Done is 0. The run asks the bucket nothing between the end of what came before and
	// the return of that call. After it, Progress is called each time that Done has grown. In a file
	// that is after each node that names chunks, or with Contents after each chunk, and not only at
	// the end of the file. No call is left out to save time: the caller limits its own output.
	Progress func(Progress)

	Memory   int64 // bytes that the run plans for: 1<<30. Below 1<<29 or above 1<<36 it is ErrMemory
	Workers  int   // requests at once: 32
	MaxNames int   // names of chunks at once: Memory/16, at most math.MaxInt/32+1. Above Memory/16 it is ErrMemory
	MaxTable int64 // bytes for what is known of objects: Memory/2. A larger one is ErrMemory
	MaxLists int   // passes of StepList: 64
}

// Progress says how far a pass of a step is.
type Progress struct {
	Step Step
	Pass int // 1 for the first pass of the step

	// Done and Total have the unit of the step. Total can be an estimate, so Done can pass it. For
	// StepFiles and StepLook it is Info.Active.Bytes: the bytes of all files, inline ones and
	// directories included. The last Done equals it in a sound filesystem.
	Done, Total uint64
}

type Step string

// The steps, with their units. The totals of the first four come from the record of the inode file.
const (
	StepRecords Step = "read objects"   // objects
	StepNames   Step = "read names"     // names in directories, against the number of objects
	StepFiles   Step = "read files"     // bytes of files, without holes
	StepLook    Step = "look at chunks" // bytes of files, without holes
	StepList    Step = "list chunks"    // parts of the listing
	StepPaths   Step = "find paths"     // names in directories, against the number of objects
)

// Kind is the first word of the line of a finding.
type Kind string

const (
	// Damage.
	KindMissing   Kind = "missing"   // the bucket does not hold a block
	KindDamaged   Kind = "damaged"   // the bytes of a block are not those of its name
	KindMalformed Kind = "malformed" // a block breaks a rule of ADR 0064 or ADR 0066
	KindRecord    Kind = "record"    // an inode record breaks a rule of ADR 0065
	KindEntry     Kind = "entry"     // a name does not fit its object
	KindLinks     Kind = "links"     // an object has another number of names than its record says
	KindLoop      Kind = "loop"      // a directory that is not below the root directory

	// No damage, and the check is not complete.
	KindNewer     Kind = "newer"     // of a version that this release does not know
	KindUnchecked Kind = "unchecked" // nothing is known

	// Neither.
	KindTotals Kind = "totals" // the totals for df are wrong
	KindPath   Kind = "path"   // the path of an object of an earlier finding, or that it has none
)

// isDamage reports whether k is of the first group.
func (k Kind) isDamage() bool {
	switch k {
	case KindMissing, KindDamaged, KindMalformed, KindRecord, KindEntry, KindLinks, KindLoop:
		return true
	}
	return false
}

// Finding is one line of the report. A field that its kind does not have is zero (§7). For links of
// a directory, Want is its link count, and Got is 2 plus its entries of the type directory, also
// those at fault.
type Finding struct {
	Kind      Kind
	Epoch     uint64       // of the state that was looked at; 0 for a path
	Inode     inode.Number // 0 for the inode file
	Ref       block.Ref
	Offset    uint64       // of the place, in bytes of the object; 0 for a directory
	Length    uint64       // 0 for a directory
	Directory inode.Number // of an entry
	Name      string       // of an entry, or the path; empty if no name leads to the object
	Reason    string       // of an entry: free, type, parent or twice
	Want, Got uint64       // of links: the count in the record, and the names found
	Totals    [2][2]uint64 // of totals: objects and bytes in the record, and as counted
	Err       error        // for malformed, record, newer and unchecked
}

// Result counts what Check did. A finding is counted before report is called.
type Result struct {
	Epoch     uint64
	Objects   uint64          // inode records in use
	Chunks    uint64          // places where a file names a chunk
	Found     map[Kind]uint64 // without KindPath
	IsCounted bool            // links, loop and totals were judged, and Unreached is known
	Unreached uint64          // objects without a name (#123)

	// HasAllPaths says that each object with a finding of damage has a KindPath. For an entry, that
	// is the directory that holds it. Record 0 is no object: it gets no path, and does not make this
	// false. The path of the root directory is "/".
	HasAllPaths bool
}

// Damaged says whether a finding of the first group was made.
func (r Result) Damaged() bool {
	for kind, n := range r.Found {
		if n > 0 && kind.isDamage() {
			return true
		}
	}
	return false
}

var (
	// ErrMemory is for a Memory that is too small or too large, for a MaxNames above Memory/16, and for a
	// MaxTable above Memory/2. No request was made.
	ErrMemory = errors.New("a check needs from 512 MiB to 64 GiB of memory")
	// ErrIncomplete is returned if the run got to its end and a part was not checked.
	ErrIncomplete = errors.New("a part of the filesystem could not be checked; the report says which")
	// ErrNoAnswer is beside the last error of the store.
	ErrNoAnswer = errors.New("the store failed for too many blocks in a row, so the check stopped")
	// ErrReplaced: fsinfo is of an older state than at the start.
	ErrReplaced = errors.New("fsinfo is older than when the check began, so somebody has replaced it")
)

// damages are the errors that are damage. What is newer matches none of them (ADR 0067 §3).
var damages = [...]error{
	volume.ErrLost, seal.ErrConfigDamaged, seal.ErrCorrupt, seal.ErrOtherConfig, fsinfo.ErrDamaged,
	block.ErrMissing, block.ErrDamaged, tree.ErrMalformed, dir.ErrMalformed, inode.ErrDamaged,
}

// IsDamage says whether err, from Open or Check, is damage. Every other error is not.
func IsDamage(err error) bool {
	for _, damage := range damages {
		if errors.Is(err, damage) {
			return true
		}
	}
	return false
}
