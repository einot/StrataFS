// Package inode is the inode record: its 256 bytes, what makes them sound, and
// the steps of its life. It also has what goes with a record: link counts, times,
// the generation of an object and the handle that names it. And it is the inode
// file, which holds the records: its own record, the reads, how changed records
// become a change of the file, and which number a new object gets. Nothing uses it
// yet.
//
// It reaches the bucket only through tree.Blocks. It logs nothing and starts no
// goroutine. It holds no lock but one inside a call of Edit, and that one never
// during a fetch.
//
// Its input is hostile. In a plain filesystem, whoever can write the bucket
// chooses every byte of a record, and a client chooses every byte of a handle. A
// record is therefore judged in full before any of it is used. The reads of the
// file return it as it is, and their caller has to judge it.
//
// Spec: docs/adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md §1, §2, §3, §4, §5, §6, §7, §8, §11, §12
// Spec: docs/adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md §2, §9, §11
package inode

import (
	"errors"
	"fmt"
	"strconv"

	"strata/internal/seal"
)

// Number is an inode number. 0 is no object (ADR 0065 §1).
type Number uint64

// The numbers of the format (ADR 0065 §1).
const (
	Size             = 256       // bytes in a record
	PerBlock         = 256       // records in a block
	Root      Number = 1         // the root directory
	MaxNumber Number = 1<<39 - 1 // the inode file has at most 2^47 bytes
)

// Raw is a record as the inode file holds it.
type Raw [Size]byte

// Mask says which records of a block can be given out. Record i is bit i%64 of
// word i/64, where bit 0 is the least significant one.
type Mask [4]uint64

// The errors of this package (ADR 0065 §12). All but ErrDamaged are returned as
// they are, without a wrapper.
var (
	// ErrDamaged is wrapped by every *RecordError.
	ErrDamaged = errors.New("damaged inode record")

	// ErrInvalid is the result for an argument that breaks the contract of a
	// call. It is a fault of the caller, and says nothing about the bucket.
	ErrInvalid = errors.New("invalid argument")

	// ErrFull is the result of the placer's Take if every number is in use. A
	// limit is reached, and nothing is wrong.
	ErrFull = errors.New("no inode number is left")

	// ErrNoGrowth is the result of the placer's Take after NoGrowth, if no known
	// block has room. A damaged block stops the growth of the file (§10).
	ErrNoGrowth = errors.New("the inode file cannot grow, and its known blocks are full")

	// ErrTooMany is the result of Relink for a count that would pass 2^32-1.
	ErrTooMany = errors.New("the link count is at its limit")
)

// Rule names one check of a record. The order of the constants is that of the
// tables of ADR 0065 §2 and §3, which is also the order in which they are judged.
// All of them are for version 0: the version is judged before them, and is no rule
// (ADR 0067 §3).
type Rule uint8

const (
	// RuleZero refuses a record 0 that is not all zero.
	RuleZero Rule = iota + 1
	// RuleType refuses a type other than file, directory and symlink.
	RuleType
	// RuleRoot refuses a record 1 that is not a directory.
	RuleRoot
	// RuleGeneration refuses the generation 0.
	RuleGeneration
	// RuleMode refuses a mode above 07777.
	RuleMode
	// RuleNLink refuses a link count of 0, and for a directory also 1.
	RuleNLink
	// RuleChange refuses a change of 0, and of 2^63 or more.
	RuleChange
	// RuleReserved refuses flags and attrs that are not zero.
	RuleReserved
	// RuleTree refuses the root of a file or a symlink that CheckRoot refuses.
	RuleTree
	// RuleVerifier refuses inline bytes of an empty file that are no verifier.
	RuleVerifier
	// RuleTarget refuses a symlink whose size or depth no target has.
	RuleTarget
	// RuleParent refuses a parent that the directory cannot have.
	RuleParent
	// RuleDirectory refuses a directory whose used is not its size, and one whose
	// root dir.CheckRoot refuses (ADR 0066 §9).
	RuleDirectory

	// The rules below are those of the inode file's own record (§3), which
	// DecodeFile judges.

	// RuleFileType refuses a type other than that of the inode file.
	RuleFileType
	// RuleFileZero refuses a field that is not zero and has no use there.
	RuleFileZero
	// RuleFileSize refuses a size that is not whole blocks, or is out of range.
	RuleFileSize
	// RuleFileTree refuses a root that CheckRoot refuses, and a used of 0.
	RuleFileTree
	// RuleFileInodes refuses a number of used records that is out of range.
	RuleFileInodes
	// RuleFileBytes refuses a sum of used that is out of range.
	RuleFileBytes
)

var ruleNames = [...]string{
	RuleZero:       "Zero",
	RuleType:       "Type",
	RuleRoot:       "Root",
	RuleGeneration: "Generation",
	RuleMode:       "Mode",
	RuleNLink:      "NLink",
	RuleChange:     "Change",
	RuleReserved:   "Reserved",
	RuleTree:       "Tree",
	RuleVerifier:   "Verifier",
	RuleTarget:     "Target",
	RuleParent:     "Parent",
	RuleDirectory:  "Directory",
	RuleFileType:   "FileType",
	RuleFileZero:   "FileZero",
	RuleFileSize:   "FileSize",
	RuleFileTree:   "FileTree",
	RuleFileInodes: "FileInodes",
	RuleFileBytes:  "FileBytes",
}

// String is the constant's name without "Rule", and "Rule(N)" for a value that
// is no rule (ADR 0065 §12).
func (r Rule) String() string {
	if r == 0 || int(r) >= len(ruleNames) {
		return "Rule(" + strconv.FormatUint(uint64(r), 10) + ")"
	}
	return ruleNames[r]
}

// RecordError is damage: a record of version 0 that is not zero and breaks a rule.
type RecordError struct {
	Number Number // 0 for a rule of ADR 0065 §3
	Rule   Rule

	// Err is the error of the layout's CheckRoot for RuleTree and RuleFileTree, and
	// that of dir.CheckRoot for RuleDirectory. It is nil for a directory whose used
	// is not its size, and for every other rule.
	Err error
}

// Error holds the number and the rule. It holds no byte of the record, since the
// text goes into the log.
func (e *RecordError) Error() string {
	text := fmt.Sprintf("damaged inode record %d: rule %s", uint64(e.Number), e.Rule)
	if e.Rule >= RuleFileType {
		text = fmt.Sprintf("damaged inode record of the inode file: rule %s", e.Rule)
	}
	if e.Err != nil {
		text += ": " + e.Err.Error()
	}
	return text
}

// Unwrap returns ErrDamaged, and Err if there is one.
func (e *RecordError) Unwrap() []error {
	if e.Err == nil {
		return []error{ErrDamaged}
	}
	return []error{ErrDamaged, e.Err}
}

// VersionError is the error for a record of a version that this release does not
// know. It wraps seal.ErrNewer, and does not match ErrDamaged (ADR 0067 §3).
type VersionError struct {
	Number  Number
	File    bool  // the inode file's own record; Number is then 0
	Version uint8 // 1 to 15
}

// Error holds the number and the version, and no other byte of the record.
func (e *VersionError) Error() string {
	what := "the record of the inode file"
	if !e.File {
		what = fmt.Sprintf("inode record %d", uint64(e.Number))
	}
	return fmt.Sprintf("%s has version %d, which this release of strata does not know", what, e.Version)
}

// Unwrap returns seal.ErrNewer.
func (e *VersionError) Unwrap() error {
	return seal.ErrNewer
}
