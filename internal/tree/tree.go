// Package tree is the shape of a file in the bucket: a tree whose leaves are
// the file's chunks and whose nodes are indirect blocks. It turns a node into
// bytes and back, checks nodes and roots, reads the bytes of a file through its
// tree, and walks a tree to name every block of it. It also changes trees: it
// makes the new tree of a file from the old one and the change, and checks the
// new one against both, before anything of it is stored. Missing names the old
// blocks that such a change needs, so that the caller can fetch them first.
// Nothing uses it yet.
//
// It reaches the bucket only through Blocks, and logs nothing. The caller has
// the inode that a log record needs, and this package does not.
//
// Its input is hostile. In a plain filesystem, whoever can write the bucket can
// make any node and name it correctly, so the name proves nothing about the
// content. A node is therefore checked in full before any of it is used.
//
// Spec: docs/adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md §1, §2, §5, §6, §7, §8, §9, §10, §11, §12, §13, §14; docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §3, §13
package tree

import (
	"errors"
	"fmt"
	"strconv"

	"strata/internal/block"
	"strata/internal/seal"
)

// The numbers of the format (ADR 0064 §1, §2, §9). Another value of any of them
// is another format.
const (
	LeafEntries  = 1638 // entries in a node of level 0, and slots in the shortest range
	UpperEntries = 1310 // entries in a node above level 0
	MaxDepth     = 3    // levels of nodes in one tree
	InlineSize   = 108  // bytes of a file that its inode can hold
	MinSpan      = 4096 // least span of an entry that is not the last of its file
)

// The errors of this package (ADR 0064 §12). All but ErrMalformed are returned
// as they are, without a wrapper.
var (
	// ErrMalformed is wrapped by every *MalformedError but that of RuleVersion,
	// which wraps seal.ErrNewer (ADR 0067 §3).
	ErrMalformed = errors.New("malformed tree")

	// ErrLayout is the result of Splice for a sound tree that is not on the
	// grid.
	ErrLayout = errors.New("the tree has a shape that this release cannot change")

	// ErrTooLarge is the result of Splice for an Edit.Size above MaxSize.
	ErrTooLarge = errors.New("the size is above the largest of a file")

	// ErrMismatch is the result of Check. It is a fault of strata, and not of
	// the bucket.
	ErrMismatch = errors.New("the new tree does not match the change")

	// ErrInvalid is the result for an argument that breaks the contract of a
	// call. It says nothing about the bucket.
	ErrInvalid = errors.New("invalid argument")
)

// Rule names one check of a node, a root or a leaf (ADR 0064 §8). The order of
// the constants is that of the tables there. It is not quite the order in which
// a node is judged, since its entries are checked in one pass.
type Rule uint8

const (
	// RuleLength refuses a node that is shorter than one entry allows, or
	// longer than a metadata block.
	RuleLength Rule = iota + 1
	// RuleMagic refuses a block that is not a node.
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
	// RuleSpan refuses an entry that spans too little, or a leaf that spans more
	// than a slot.
	RuleSpan
	// RuleHoles refuses two adjacent holes, and a node of holes only.
	RuleHoles
	// RuleSum refuses spans that do not sum to what the parent gave.
	RuleSum
	// RuleShape refuses an entry that says something impossible about its child.
	RuleShape
	// RuleChild refuses a node that is not what its parent's entry says.
	RuleChild

	// RuleRootSize refuses a size above MaxSize.
	RuleRootSize
	// RuleRootDepth refuses a depth above MaxDepth.
	RuleRootDepth
	// RuleRootShape refuses a size, a depth and a name that do not go together.
	RuleRootShape
	// RuleRootUsed refuses a used that does not fit the shape of the root.
	RuleRootUsed
	// RuleRootInline refuses inline bytes that must be zero and are not.
	RuleRootInline

	// RuleLeaf refuses a leaf whose length is not its span.
	RuleLeaf
)

var ruleNames = [...]string{
	RuleLength:     "Length",
	RuleMagic:      "Magic",
	RuleVersion:    "Version",
	RuleLevel:      "Level",
	RuleCount:      "Count",
	RuleReserved:   "Reserved",
	RuleSpan:       "Span",
	RuleHoles:      "Holes",
	RuleSum:        "Sum",
	RuleShape:      "Shape",
	RuleChild:      "Child",
	RuleRootSize:   "RootSize",
	RuleRootDepth:  "RootDepth",
	RuleRootShape:  "RootShape",
	RuleRootUsed:   "RootUsed",
	RuleRootInline: "RootInline",
	RuleLeaf:       "Leaf",
}

// String is the constant's name without "Rule", and "Rule(N)" for a value that
// is no rule (ADR 0064 §12).
func (r Rule) String() string {
	if r == 0 || int(r) >= len(ruleNames) {
		return "Rule(" + strconv.FormatUint(uint64(r), 10) + ")"
	}
	return ruleNames[r]
}

// MalformedError says which rule a block or a root breaks. The block is what
// its name says, so this is not damage that the block layer could repair (ADR
// 0064 §12). For RuleVersion it is no damage at all (ADR 0067 §3).
type MalformedError struct {
	Ref     block.Ref // the zero Ref for a root, and from DecodeNode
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
		return fmt.Sprintf("malformed tree: rule %s", e.Rule)
	}
	return fmt.Sprintf("malformed tree: %s (%s): rule %s", e.Ref.Key(), e.Ref.Kind, e.Rule)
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
