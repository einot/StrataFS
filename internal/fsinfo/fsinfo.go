// Package fsinfo is the payload of fsinfo, the one object of format 3 that strata
// writes more than once. It has the decoder, the encoder, and the two decisions about
// a payload that need nothing else: what the next one holds, and what the one that a
// read gave means for a mount. Nothing uses it yet.
//
// It does no I/O, holds no state and logs nothing. The machine that knows what the
// bucket holds is that of its caller (ADR 0067 §10).
//
// Its input is hostile. In a plain filesystem, whoever can write the bucket chooses
// every byte of a payload. So a payload is judged in full before any of it is used,
// and no count in it decides an allocation before it is compared with the length.
//
// Spec: docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §1, §4, §6, §8, §12
package fsinfo

import (
	"crypto/rand"
	"errors"
	"fmt"

	"strata/internal/inode"
)

// KnownLevel is the highest level that this release knows (ADR 0067 §1).
const KnownLevel uint32 = 1

// ErrDamaged is wrapped by the error of Decode for a payload that breaks a rule.
var ErrDamaged = errors.New("the payload of fsinfo is damaged")

// ErrInvalid is the result for an argument that breaks the contract of a call. It is
// a fault of the caller, and says nothing about the bucket.
var ErrInvalid = errors.New("invalid argument")

// LevelError refuses a writable mount of a filesystem whose level is above
// KnownLevel.
type LevelError struct{ Level uint32 }

// Error does not name the store. The caller puts that before it.
func (e *LevelError) Error() string {
	return fmt.Sprintf("%s; use a release that knows level %d, or mount with --read-only", levels(e.Level), e.Level)
}

// LevelWarning is the text for whoever reads such a filesystem (ADR 0067 §1).
func LevelWarning(level uint32) string {
	return fmt.Sprintf("%s; some data may be unreadable with this release, and gives an I/O error; "+
		"a release that knows level %d can read all of it", levels(level), level)
}

// levels is what both texts begin with.
func levels(level uint32) string {
	return fmt.Sprintf("the filesystem has level %d, and this release of strata knows levels up to %d", level, KnownLevel)
}

// Root is a retained root. If its record is newer, Version is that of the record,
// and File is zero. Decode gives that only for a level above KnownLevel.
type Root struct {
	Epoch   uint64
	Time    int64
	File    inode.FileRecord
	Version uint8
}

// ID is a writer or an attempt. The zero ID is neither.
type ID [16]byte

// NewID draws one from crypto/rand.
func NewID() ID {
	var id ID
	for id == (ID{}) {
		// There is no error to look at: Read ends the program in its place.
		rand.Read(id[:])
	}
	return id
}

// Info is what a payload says.
type Info struct {
	Level           uint32
	Epoch           uint64
	Time            int64
	Change          uint64
	Window          uint32 // seconds
	Keep            int
	Writer, Attempt ID
	Label           string
	Active          inode.FileRecord
	ActiveVersion   uint8 // as Root.Version, for Active
	Snapshots       [256]byte
	Retained        []Root // the newest first
}
