// Package dir is the shape of a directory in the bucket: entries in the order of
// a keyed hash of their names, cut into leaves by halving the range of all
// hashes, below an index of nodes. Equal entries so give an equal tree.
//
// The package turns leaves and nodes into bytes and back, and checks them and the
// root of a directory. Group finds a name, Place gives a new name its cookie,
// After lists, Walk meets every block, Splice changes a directory, and Check
// judges the result of Splice before it is stored. Missing names the old blocks
// that a step must have, so that Splice can later run without a fetch.
// internal/inode uses only the root: Root, CheckRoot and InlineSize. internal/change
// uses the look-ups, Missing and what goes with them.
//
// It logs nothing and stores nothing: Splice returns the blocks to store. The
// caller has the inode that a log record needs, and this package does not.
//
// Its input is hostile. In a plain filesystem, whoever can write the bucket can
// make any block and name it correctly, so the name proves nothing about the
// content. A block is therefore checked in full before any of it is used.
//
// Spec: docs/adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md §1, §2, §3, §5, §7, §8, §9, §11, §12; docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §3, §13
package dir

import (
	"errors"
	"fmt"
	"strconv"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// The numbers of the format (ADR 0066 §1, §2, §3). Another value of any of them
// is another format.
const (
	LeafBytes  = 65520 // bytes of entries in a leaf
	NodeMax    = 1260  // children of a node
	MaxDepth   = 3     // the largest level of a node
	InlineSize = 96    // bytes of entries that the record can hold
	GroupMax   = 128   // entries of one directory with one hash

	MaxEntries uint32 = 1<<32 - 1
	MaxNumber  uint64 = 1<<39 - 1 // as inode.MaxNumber
	LastCookie uint64 = 1<<63 - 1
)

const (
	// A cookie is the hash of the name above 7 bits that tell equal hashes apart
	// (ADR 0066 §1). No hash is 0, so the least cookie is 128.
	hashBits  = 56
	groupBits = 7
	minCookie = 1 << groupBits

	// minNumber is the least inode number of an entry. 1 is the root directory,
	// which no entry names.
	minNumber = 2

	// The least and the largest size of an entry: its header, and a name of 1 to
	// 255 bytes (ADR 0066 §2).
	entryHeader = 18
	minEntry    = entryHeader + 1
	maxEntry    = entryHeader + maxName
	maxName     = 255
)

// The errors of this package (ADR 0066 §11). All but ErrMalformed are returned
// as they are, without a wrapper.
var (
	// ErrMalformed is wrapped by every *MalformedError but that of RuleVersion,
	// which wraps seal.ErrNewer (ADR 0067 §3).
	ErrMalformed = errors.New("malformed directory")

	// ErrFull is the result for a group that has GroupMax entries, and for a
	// directory that would have more than MaxEntries.
	ErrFull = errors.New("no room for another entry in the directory")

	// ErrTooDeep is the result for a tree that would need a level above MaxDepth.
	ErrTooDeep = errors.New("the tree of the directory would be too deep")

	// ErrConflict is the result for a change whose old entry is not the stored
	// one.
	ErrConflict = errors.New("the directory does not hold what the change expects")

	// ErrMismatch is a fault of strata, and not of the bucket.
	ErrMismatch = errors.New("the new directory does not match the change")

	// ErrInvalid is the result for an argument that breaks the contract of a
	// call. It says nothing about the bucket.
	ErrInvalid = errors.New("invalid argument")
)

// Hasher gives the order of names. A seal.Sealer is one.
type Hasher interface {
	// DirHash is from 1 to 2^56-1 (ADR 0066 §1).
	DirHash(name string) uint64
}

// Entry is one name of a directory. The zero Entry is nothing.
type Entry struct {
	Cookie uint64
	Number uint64
	Type   vfs.FileType
	Name   string
}

// Size is the bytes that e takes in a leaf, and 0 for the zero Entry.
func (e Entry) Size() int {
	if e == (Entry{}) {
		return 0
	}
	return entryHeader + len(e.Name)
}

// Root is the part of a directory's record that describes its entries. It is
// comparable. The zero Root is an empty directory. A Root from the bucket is not
// to be used before CheckRoot has accepted it.
type Root struct {
	Size   uint64           // bytes of all entries
	Count  uint32           // number of entries
	Depth  uint32           // level of the top block
	Name   seal.Name        // the top block, or the zero name
	Inline [InlineSize]byte // the entries of an inline directory, then zeros
}

// Range is the 2^Bits hashes from Start.
type Range struct {
	Start uint64
	Bits  uint8
}

// Whole is the range of all hashes: Range{0, 56}.
func Whole() Range {
	return Range{Start: 0, Bits: hashBits}
}

// Contains reports whether the hash in cookie is in r.
func (r Range) Contains(cookie uint64) bool {
	hash := hashOf(cookie)
	// The end of r is not computed, since a false r could wrap it.
	return hash >= r.Start && hash-r.Start < 1<<r.Bits
}

// hashOf is the hash in a cookie. For a cookie with bit 63, which none may have,
// it is above every hash.
func hashOf(cookie uint64) uint64 {
	return cookie >> groupBits
}

// sound reports whether r is a range of ADR 0066 §3: j * 2^b up to the next
// multiple, inside the 2^56 hashes.
func (r Range) sound() bool {
	if r.Bits > hashBits || r.Start >= 1<<hashBits {
		return false
	}
	mask := uint64(1)<<r.Bits - 1
	return r.Start&mask == 0
}

// holds reports whether inner is inside r. Both must be sound: ranges are
// aligned, so one that begins in r and is not longer also ends in it.
func (r Range) holds(inner Range) bool {
	return inner.Bits <= r.Bits && inner.Start >= r.Start && inner.Start-r.Start < 1<<r.Bits
}

// halves are the two halves of r, which must have Bits above 0.
func (r Range) halves() (Range, Range) {
	bits := r.Bits - 1
	return Range{Start: r.Start, Bits: bits}, Range{Start: r.Start + 1<<bits, Bits: bits}
}

// Sum is what a parent says of a block below it. Nodes is 0 for a leaf.
type Sum struct {
	Nodes int    // the number of children in it
	Bytes uint64 // the bytes of all entries below it
	Count uint32 // the number of all entries below it
}

// possible reports whether a block of the given level can have the sums s, by
// RuleSum (ADR 0066 §9).
func (s Sum) possible(level int, l limits) bool {
	if s.Count == 0 || !sizeFits(s.Bytes, s.Count) {
		return false
	}
	if level == 0 {
		return s.Nodes == 0 && s.Bytes <= uint64(l.leaf)
	}
	// Each child holds an entry, so there are no more children than entries.
	return s.Nodes > 0 && s.Nodes <= l.node && uint64(s.Nodes) <= uint64(s.Count)
}

// sizeFits reports whether count entries can have size bytes. The products are
// below 2^41.
func sizeFits(size uint64, count uint32) bool {
	n := uint64(count)
	return size >= minEntry*n && size <= maxEntry*n
}

// Child is one child of a node.
type Child struct {
	Name  seal.Name
	Range Range
	Sum   Sum
}

// Expect is what the walk knows of a block before it fetches it. For a top node
// Sum.Nodes is not judged, since the record does not hold it.
type Expect struct {
	Level int
	Range Range
	Top   bool
	Sum   Sum
}

// possible reports whether w is something that a sound parent or a sound root
// can say. It looks only at what RuleRange and RuleSum judge. A finer fault, such
// as 200 entries in a range of one hash, passes RuleSum in the parent. So it can
// come from the bucket, and must end as a *MalformedError and not as ErrInvalid.
func (w Expect) possible(l limits) bool {
	sum := w.Sum
	if w.Top && w.Level > 0 {
		sum.Nodes = 1
	}
	return w.Range.sound() && sum.possible(w.Level, l)
}

// Change is what one cookie holds in the old directory, and what it is to hold.
// The zero Entry is nothing.
type Change struct {
	Cookie   uint64
	Old, New Entry
}

// Shrinks reports whether the change makes the directory smaller. Such a change
// can need a block that is beside its own (ADR 0066 §8).
func (c Change) Shrinks() bool {
	return c.New.Size() < c.Old.Size()
}

// Grows reports whether the change makes the directory larger.
func (c Change) Grows() bool {
	return c.New.Size() > c.Old.Size()
}

// Rule names one check of a leaf, a node or a root (ADR 0066 §9). The order of
// the constants is that of §11, and not quite the order in which a node is
// judged.
type Rule uint8

const (
	// RuleLength refuses a block that is shorter than one entry or child allows,
	// or longer than the largest.
	RuleLength Rule = iota + 1
	// RuleMagic refuses a block of another sort.
	RuleMagic
	// RuleVersion refuses a version that this release does not know. That is not
	// damage (ADR 0067 §3).
	RuleVersion
	// RuleLevel refuses a level other than the one that the walk expects.
	RuleLevel
	// RuleCount refuses a count that is out of range or does not fit the length.
	RuleCount
	// RuleReserved refuses a header whose reserved bytes are not zero.
	RuleReserved
	// RuleEntry refuses an entry without a name, or one that is cut short.
	RuleEntry
	// RuleCookie refuses a cookie that strata never gives to an entry.
	RuleCookie
	// RuleOrder refuses entries or children that do not ascend.
	RuleOrder
	// RuleRange refuses an entry or a child outside the range of its block, and
	// a child whose range is none.
	RuleRange
	// RuleNumber refuses an inode number that no entry can have.
	RuleNumber
	// RuleType refuses a type that strata does not store.
	RuleType
	// RuleName refuses a name that no entry can have.
	RuleName
	// RuleDuplicate refuses a name that is there twice.
	RuleDuplicate
	// RuleEnd refuses bytes after the last entry.
	RuleEnd
	// RuleHole refuses a child without a name.
	RuleHole
	// RuleSum refuses sums that no child can have.
	RuleSum
	// RuleGrid refuses children that are not in the one shape of ADR 0066 §3.
	RuleGrid
	// RuleChild refuses a block that is not what its parent or the record says.
	RuleChild
	// RuleHash refuses an entry whose cookie does not have the hash of its name.
	// It needs the key, so the decoders do not judge it.
	RuleHash

	// RuleRootDepth refuses a depth above MaxDepth.
	RuleRootDepth
	// RuleRootSize refuses a size that the number of entries cannot have.
	RuleRootSize
	// RuleRootShape refuses a size, a depth and a name that do not go together.
	RuleRootShape
	// RuleRootInline refuses inline bytes that must be zero and are not.
	RuleRootInline
)

var ruleNames = [...]string{
	RuleLength:     "Length",
	RuleMagic:      "Magic",
	RuleVersion:    "Version",
	RuleLevel:      "Level",
	RuleCount:      "Count",
	RuleReserved:   "Reserved",
	RuleEntry:      "Entry",
	RuleCookie:     "Cookie",
	RuleOrder:      "Order",
	RuleRange:      "Range",
	RuleNumber:     "Number",
	RuleType:       "Type",
	RuleName:       "Name",
	RuleDuplicate:  "Duplicate",
	RuleEnd:        "End",
	RuleHole:       "Hole",
	RuleSum:        "Sum",
	RuleGrid:       "Grid",
	RuleChild:      "Child",
	RuleHash:       "Hash",
	RuleRootDepth:  "RootDepth",
	RuleRootSize:   "RootSize",
	RuleRootShape:  "RootShape",
	RuleRootInline: "RootInline",
}

// String is the constant's name without "Rule", and "Rule(N)" for a value that
// is no rule (ADR 0066 §11, ADR 0064 §12).
func (r Rule) String() string {
	if r == 0 || int(r) >= len(ruleNames) {
		return "Rule(" + strconv.FormatUint(uint64(r), 10) + ")"
	}
	return ruleNames[r]
}

// MalformedError says which rule of ADR 0066 §9 a block or a root breaks. For
// RuleVersion that is no damage (ADR 0067 §3).
type MalformedError struct {
	Ref     block.Ref // the zero Ref for a root, and from the decoders
	Rule    Rule
	Version uint8 // what the block says, for RuleVersion; else 0
}

// Error holds the rule and, if there is a Ref, the key and the kind. For
// RuleVersion it holds the version in place of the rule, and does not say that
// the block is malformed. It holds no other byte of a plaintext, since the text
// goes into the log.
func (e *MalformedError) Error() string {
	if e.Rule == RuleVersion {
		what := "the block"
		if e.Ref != (block.Ref{}) {
			what = fmt.Sprintf("%s (%s)", e.Ref.Key(), e.Ref.Kind)
		}
		return fmt.Sprintf("%s has version %d, which this release of strata does not know", what, e.Version)
	}
	if e.Ref == (block.Ref{}) {
		return fmt.Sprintf("malformed directory: rule %s", e.Rule)
	}
	return fmt.Sprintf("malformed directory: %s (%s): rule %s", e.Ref.Key(), e.Ref.Kind, e.Rule)
}

// Unwrap returns seal.ErrNewer for RuleVersion, and ErrMalformed for every other
// rule.
func (e *MalformedError) Unwrap() error {
	if e.Rule == RuleVersion {
		return seal.ErrNewer
	}
	return ErrMalformed
}

// malformed is the error for a broken rule where no Ref is known. It is not for
// RuleVersion, whose error also needs the version. Its result is an error and not a
// *MalformedError, so that no caller can turn a nil pointer into an error that is
// not nil.
func malformed(r Rule) error {
	return &MalformedError{Rule: r}
}

// LostError is Splice's error for blocks that are missing or damaged, or of a
// version that strata does not know. Such a block gives an error that matches
// block.ErrMissing, block.ErrDamaged, ErrMalformed or seal.ErrNewer.
type LostError struct {
	// Join is false if the blocks are on the way to a change. Ranges are then
	// their own. It is true if the smaller directory must join them, or needs
	// what they hold. Ranges are then twice as long, each a block's own range and
	// the half beside it. For false sums that would reach the root, and that no
	// other need has found, Ranges is the range of all hashes.
	Join   bool
	Ranges []Range // ascending, and none inside another
	Err    error   // that of the lost block with the lowest range
}

// Error does not name the ranges. They are hashes of names, which an encrypted
// filesystem keeps from whoever reads only its log.
func (e *LostError) Error() string {
	where := "on the way to a change"
	if e.Join {
		where = "beside a change"
	}
	return fmt.Sprintf("lost blocks of a directory %s, in %d ranges: %v", where, len(e.Ranges), e.Err)
}

// Unwrap returns Err.
func (e *LostError) Unwrap() error {
	return e.Err
}

// limits holds the numbers that decide where a tree is cut. They are values and
// not constants so that a test can reach the edges of a block with a few entries
// (ADR 0066 §12). A test makes them smaller and never larger, since the format
// has no room for more.
type limits struct {
	leaf  int // bytes of entries in a leaf
	node  int // children of a node
	group int // entries with one hash
}

// realLimits is the limits of the format. It is a function so that nothing can
// change it.
func realLimits() limits {
	return limits{leaf: LeafBytes, node: NodeMax, group: GroupMax}
}

// Dirs reads and changes directories. All its methods can run at the same time.
// No goroutine outlives the call that started it.
type Dirs struct {
	blocks tree.Blocks
	hasher Hasher
	limits limits
}

// New returns ErrInvalid for a nil argument.
func New(b tree.Blocks, h Hasher) (*Dirs, error) {
	return newDirs(b, h, realLimits())
}

// newDirs is New with other limits. It returns ErrInvalid also for a limit below
// 2, with which the levels of a tree would not end (ADR 0066 §12).
func newDirs(b tree.Blocks, h Hasher, l limits) (*Dirs, error) {
	if b == nil || h == nil || l.leaf < 2 || l.node < 2 || l.group < 2 {
		return nil, ErrInvalid
	}
	return &Dirs{blocks: b, hasher: h, limits: l}, nil
}
