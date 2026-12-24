package tree_test

// Test 5 of ADR 0064 §13, CheckRoot. Also DataLayout, InodeFileLayout, MaxSize
// and the zero Layout of §10.

import (
	"fmt"
	"math"
	"testing"

	"strata/internal/seal"
	"strata/internal/tree"
)

// The largest size of a file of 4096-byte chunks, and of the inode file: 2^31
// slots (ADR 0064 §9, §10).
const (
	maxData4K uint64 = 1 << 43
	maxInode  uint64 = 1 << 47
)

// noName and aName are the two names of a root that the rules tell apart.
var (
	noName seal.Name
	aName  = seal.Name{31: 1}
)

// rootCase is a root, and the rule that refuses it, or 0 if it is accepted.
type rootCase struct {
	what string
	root tree.Root
	rule tree.Rule
}

// aRoot is a root whose Inline holds a byte of 1 at each place of set.
func aRoot(size, used uint64, depth uint32, name seal.Name, set ...int) tree.Root {
	r := tree.Root{Size: size, Used: used, Depth: depth, Name: name}
	for _, i := range set {
		r.Inline[i] = 1
	}
	return r
}

func runRootCases(t *testing.T, l tree.Layout, cases []rootCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.what, func(t *testing.T) {
			err := l.CheckRoot(tc.root)
			if tc.rule != 0 {
				wantRule(t, err, tc.rule)
				return
			}
			if err != nil {
				t.Errorf("CheckRoot of size %d, used %d and depth %d = %v, want nil (ADR 0064 §1)", tc.root.Size, tc.root.Used,
					tc.root.Depth, err)
			}
		})
	}
}

// TestCheckRootAccepts covers test 5 of ADR 0064 §13: each shape of §1 at its
// limits. The depth is never compared with the size.
func TestCheckRootAccepts(t *testing.T) {
	full := aRoot(108, 108, 0, noName)
	for i := range full.Inline {
		full.Inline[i] = 0xff
	}
	cases := []rootCase{
		{"empty", tree.Root{}, 0},
		{"inline of 1", aRoot(1, 1, 0, noName, 0), 0},
		{"inline of 1, a zero byte", aRoot(1, 1, 0, noName), 0},
		{"inline of 10, all its bytes set", aRoot(10, 10, 0, noName, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9), 0},
		{"inline of 108, all its bytes set", full, 0},
		{"a chunk of 109", aRoot(109, 109, 0, aName), 0},
		{"a chunk of 4096", aRoot(4096, 4096, 0, aName), 0},
		{"a tree of 109", aRoot(109, 109, 1, aName), 0},
	}
	for _, size := range []uint64{109, 4096, 4097, maxData4K} {
		cases = append(cases, rootCase{fmt.Sprintf("a hole of %d", size), aRoot(size, 0, 0, noName), 0})
	}
	for _, size := range []uint64{4097, maxData4K} {
		for depth := uint32(1); depth <= tree.MaxDepth; depth++ {
			for _, used := range []uint64{1, size} {
				cases = append(cases, rootCase{fmt.Sprintf("a tree of %d, depth %d, used %d", size, depth, used),
					aRoot(size, used, depth, aName), 0})
			}
		}
	}
	runRootCases(t, dataLayout(t, 4096), cases)
}

// TestCheckRootRefuses covers test 5 of ADR 0064 §13: each case that The test
// surface lists for a data layout.
func TestCheckRootRefuses(t *testing.T) {
	runRootCases(t, dataLayout(t, 4096), []rootCase{
		{"a tree above MaxSize", aRoot(maxData4K+1, maxData4K+1, 3, aName), tree.RuleRootSize},
		{"a hole above MaxSize", aRoot(maxData4K+1, 0, 0, noName), tree.RuleRootSize},
		{"a hole of 2^64 - 1", aRoot(math.MaxUint64, 0, 0, noName), tree.RuleRootSize},

		{"depth 4", aRoot(4097, 4097, 4, aName), tree.RuleRootDepth},
		{"depth 2^32 - 1", aRoot(4097, 4097, math.MaxUint32, aName), tree.RuleRootDepth},

		{"size 0 with a depth", aRoot(0, 0, 1, noName), tree.RuleRootShape},
		{"size 0 with a name", aRoot(0, 0, 0, aName), tree.RuleRootShape},
		{"size 0 with a depth and a name", aRoot(0, 0, 1, aName), tree.RuleRootShape},
		{"size 1 with a depth", aRoot(1, 1, 1, noName), tree.RuleRootShape},
		{"size 1 with a name", aRoot(1, 1, 0, aName), tree.RuleRootShape},
		{"size 1 with a depth and a name", aRoot(1, 1, 1, aName), tree.RuleRootShape},
		{"size 108 with a depth", aRoot(108, 108, 1, noName), tree.RuleRootShape},
		{"size 108 with a name", aRoot(108, 108, 0, aName), tree.RuleRootShape},
		{"size 108 with a depth and a name", aRoot(108, 108, 1, aName), tree.RuleRootShape},
		{"size 109 with a zero name and depth 1", aRoot(109, 0, 1, noName), tree.RuleRootShape},
		{"size 4097 with a zero name and depth 3", aRoot(4097, 0, 3, noName), tree.RuleRootShape},
		{"size 4097 with a name and depth 0", aRoot(4097, 4097, 0, aName), tree.RuleRootShape},

		{"empty with used 1", aRoot(0, 1, 0, noName), tree.RuleRootUsed},
		{"inline with used of the size - 1", aRoot(10, 9, 0, noName), tree.RuleRootUsed},
		{"inline with used of the size + 1", aRoot(10, 11, 0, noName), tree.RuleRootUsed},
		{"a hole with used 1", aRoot(4096, 1, 0, noName), tree.RuleRootUsed},
		{"a chunk with used 0", aRoot(4096, 0, 0, aName), tree.RuleRootUsed},
		{"a chunk with used of the size - 1", aRoot(4096, 4095, 0, aName), tree.RuleRootUsed},
		{"a chunk with used of the size + 1", aRoot(4096, 4097, 0, aName), tree.RuleRootUsed},
		{"a tree with used 0", aRoot(8192, 0, 1, aName), tree.RuleRootUsed},
		{"a tree with used of the size + 1", aRoot(8192, 8193, 1, aName), tree.RuleRootUsed},

		{"inline of 10 with byte 10 set", aRoot(10, 10, 0, noName, 10), tree.RuleRootInline},
		{"inline of 10 with byte 107 set", aRoot(10, 10, 0, noName, 107), tree.RuleRootInline},
		{"empty with byte 0 set", aRoot(0, 0, 0, noName, 0), tree.RuleRootInline},
		{"empty with byte 107 set", aRoot(0, 0, 0, noName, 107), tree.RuleRootInline},
		{"a hole with byte 0 set", aRoot(4096, 0, 0, noName, 0), tree.RuleRootInline},
		{"a hole with byte 107 set", aRoot(4096, 0, 0, noName, 107), tree.RuleRootInline},
		{"a chunk with byte 0 set", aRoot(4096, 4096, 0, aName, 0), tree.RuleRootInline},
		{"a chunk with byte 107 set", aRoot(4096, 4096, 0, aName, 107), tree.RuleRootInline},
		{"a tree with byte 0 set", aRoot(8192, 8192, 1, aName, 0), tree.RuleRootInline},
		{"a tree with byte 107 set", aRoot(8192, 8192, 1, aName, 107), tree.RuleRootInline},
	})
}

// TestCheckRootNamesTheFirstFault covers the order of the rules of a root in
// ADR 0064 §8.
func TestCheckRootNamesTheFirstFault(t *testing.T) {
	runRootCases(t, dataLayout(t, 4096), []rootCase{
		{"size and depth", aRoot(maxData4K+1, 1, 4, aName), tree.RuleRootSize},
		{"depth and shape", aRoot(4097, 0, 4, noName), tree.RuleRootDepth},
		{"shape and used", aRoot(0, 1, 0, aName), tree.RuleRootShape},
		{"used and inline", aRoot(4096, 1, 0, noName, 0), tree.RuleRootUsed},
	})
}

// TestCheckRootOfTheInodeFile covers ADR 0064 §1 and The test surface: the
// inode file has no inline shape, and its slots are of 65,536 bytes.
func TestCheckRootOfTheInodeFile(t *testing.T) {
	runRootCases(t, tree.InodeFileLayout(), []rootCase{
		{"empty", tree.Root{}, 0},
		{"a hole of 1", aRoot(1, 0, 0, noName), 0},
		{"a hole of 108", aRoot(108, 0, 0, noName), 0},
		{"a hole of 65537", aRoot(65_537, 0, 0, noName), 0},
		{"a chunk of 1", aRoot(1, 1, 0, aName), 0},
		{"a chunk of 108", aRoot(108, 108, 0, aName), 0},
		{"a chunk of 65536", aRoot(65_536, 65_536, 0, aName), 0},
		{"a tree of 1", aRoot(1, 1, 1, aName), 0},
		{"a tree of 65537", aRoot(65_537, 65_537, 1, aName), 0},
		{"a hole of MaxSize", aRoot(maxInode, 0, 0, noName), 0},
		{"a tree of MaxSize", aRoot(maxInode, maxInode, 3, aName), 0},

		{"a hole above MaxSize", aRoot(maxInode+1, 0, 0, noName), tree.RuleRootSize},
		{"a tree above MaxSize", aRoot(maxInode+1, 1, 3, aName), tree.RuleRootSize},
		{"size 0 with a depth", aRoot(0, 0, 1, noName), tree.RuleRootShape},
		{"size 0 with a name", aRoot(0, 0, 0, aName), tree.RuleRootShape},
		{"size 1 with a zero name and depth 1", aRoot(1, 0, 1, noName), tree.RuleRootShape},
		{"size 65537 with a zero name and depth 1", aRoot(65_537, 0, 1, noName), tree.RuleRootShape},
		{"size 65537 with a name and depth 0", aRoot(65_537, 65_537, 0, aName), tree.RuleRootShape},
		{"size 10 with used of an inline file", aRoot(10, 10, 0, noName), tree.RuleRootUsed},
		{"size 10 with byte 0 set", aRoot(10, 0, 0, noName, 0), tree.RuleRootInline},
	})
}

// TestDataLayout covers DataLayout and MaxSize of ADR 0064 §10: the chunk is a
// multiple of 1024 from 4096 on, and a file has 2^31 slots and at most 2^62
// bytes.
func TestDataLayout(t *testing.T) {
	for _, maxChunk := range []uint32{0, 3072, 4095, 4097, 5000} {
		if _, err := tree.DataLayout(maxChunk); err != tree.ErrInvalid {
			t.Errorf("DataLayout(%d) = %v, want ErrInvalid (ADR 0064 §10)", maxChunk, err)
		}
	}
	for _, tc := range []struct {
		maxChunk uint32
		maxSize  uint64
	}{
		{4096, 1 << 43},
		{5120, 5120 << 31},
		{1_048_576, 1 << 51},
		{4_294_966_272, 1 << 62},
	} {
		if got := dataLayout(t, tc.maxChunk).MaxSize(); got != tc.maxSize {
			t.Errorf("MaxSize for DataLayout(%d) = %d, want %d (ADR 0064 §9, §10)", tc.maxChunk, got, tc.maxSize)
		}
	}
	if got := tree.InodeFileLayout().MaxSize(); got != maxInode {
		t.Errorf("MaxSize of the inode file = %d, want 2^47 = %d (ADR 0064, The test surface)", got, maxInode)
	}
}

// TestZeroLayout covers ADR 0064 §10: the zero Layout is invalid. MaxSize is 0,
// and the methods that return an error return ErrInvalid, for sound input too.
func TestZeroLayout(t *testing.T) {
	var zero tree.Layout
	if got := zero.MaxSize(); got != 0 {
		t.Errorf("MaxSize of the zero Layout = %d, want 0 (ADR 0064 §10)", got)
	}
	for _, r := range []tree.Root{{}, aRoot(1, 1, 0, noName, 0), aRoot(4097, 4097, 1, aName), aRoot(1, 1, 9, aName)} {
		wantInvalid(t, zero.CheckRoot(r))
	}
	for _, g := range goldens() {
		n, err := zero.DecodeNode(g.plaintext(), g.expect())
		wantInvalid(t, err)
		wantZeroNode(t, n)
	}
	n, err := zero.DecodeNode(nil, tree.Expect{})
	wantInvalid(t, err)
	wantZeroNode(t, n)
}
