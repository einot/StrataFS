package tree_test

// Clean-room tests for P2 of ADR 0064, the codec of a file tree
// (docs/adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md),
// written without reading the implementation. They cover §1 (the byte format
// and the shapes of a root), §8 (the rules, and the order in which they are
// judged), §10 and §12 (the surface and the errors), and of §13 the tests 1 to
// 6 and 8, the RuleLevel part of 7, and the seam:
//
//	golden_test.go  test 1, the golden nodes N1 to N5
//	codec_test.go   tests 2, 3 and 8, and Node, Entry and Hole
//	rules_test.go   tests 4 and 7, Rule and MalformedError
//	root_test.go    test 5, the layouts and MaxSize
//	fuzz_test.go    test 6, and what DecodeNode allocates
//	grid_test.go    the seam, in package tree itself
//
// The tests for P3, reading, are in package tree itself too. They cover §2, §5,
// §8, §10 and §12, and of §13 the tests 7 and 9 to 18:
//
//	blocks_test.go        the fake Blocks, the held fetches, and the call of ReadAt
//	builder_test.go       the content model, and the canonical builder with its tests
//	read_test.go          New and newTrees, and tests 9 to 12
//	read_faults_test.go   tests 7 and 15, the parts, and the order of the errors
//	read_workers_test.go  tests 13, 14, 16 and 17, an early cancel, and two reads at once
//	read_bounds_test.go   test 18, and the least span below the top node
//
// Those for P4, the walk, are there too, with the same fake and builder. They
// cover §11, and what §8, §10 and §12 say of Walk:
//
//	walk_test.go  tests 19 to 24, and the table of P4 in The test surface
//
// Those for P5, the check before each save, are there too, with the same fake and
// builder. They cover §6 from The slot at Keep on, and what §8, §10 and §12 say of
// Check:
//
//	check_test.go  tests 25 to 27, and the table of P5 in The test surface
//
// Those for P6 and P7, the splice, are there too, with the same fake and builder.
// They cover §6 up to The check before each save, §7, and what §8, §10 and §12 say of
// Splice. They cover the tests 28 to 41 by the two tables What P6 ran of these tests
// and What P7 adds to these tests in §13:
//
//	splice_test.go          the call of Splice, tests 31 and 34 to 39, and the tables of P6 and P7 in The test surface
//	splice_model_test.go    tests 28 to 30, 32 to 34, 37 and 40
//	splice_workers_test.go  test 41
//	splice_golden_test.go   the golden roots T1 to T11, and the depths of test 32
//
// Those for a node of a version that strata does not know are by ADR 0067 §3 and §12.
// Of its §13, test 34 is in rules_test.go, and test 35 in package tree itself:
//
//	newer_test.go  each call that reads nodes, over a tree with one such node
//
// No test of this package may call t.Parallel: TestDecodeNodeAllocates counts
// the allocations of the whole process, and the tests of ReadAt, Walk, Check and
// Splice count their goroutines.

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"slices"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/tree"
)

// maxSpan is the largest span that a node can cover, 2^62 (ADR 0064 §9, §10).
const maxSpan uint64 = 1 << 62

// seq is n bytes, of which byte i is first + i (ADR 0062 §14).
func seq(first byte, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = first + byte(i)
	}
	return b
}

// name is the name seq(first, 32).
func name(first byte) seal.Name {
	return seal.Name(seq(first, 32))
}

// hashName is the name of entry i of N5: SHA-256 of i as 8 big-endian bytes.
func hashName(i int) seal.Name {
	return seal.Name(sha256.Sum256(binary.BigEndian.AppendUint64(nil, uint64(i))))
}

// rawEntry is an entry as it lies in a node. used and shape are not written at
// level 0.
type rawEntry struct {
	name  seal.Name
	span  uint64
	used  uint64
	shape uint16
}

// rawNode writes a node by the tables of ADR 0064 §1. It checks nothing, and it
// does not use EncodeNode, so a test can make a node that EncodeNode refuses.
func rawNode(level byte, entries ...rawEntry) []byte {
	b := []byte("SIND")
	b = append(b, 1, level)
	b = binary.BigEndian.AppendUint16(b, uint16(len(entries)))
	b = append(b, make([]byte, 8)...)
	for _, e := range entries {
		b = append(b, e.name[:]...)
		b = binary.BigEndian.AppendUint64(b, e.span)
		if level > 0 {
			b = binary.BigEndian.AppendUint64(b, e.used)
			b = binary.BigEndian.AppendUint16(b, e.shape)
		}
	}
	return b
}

// rawOf turns entries into raw ones, by the table of the shape field of §1.
func rawOf(entries []tree.Entry) []rawEntry {
	raw := make([]rawEntry, len(entries))
	for i, e := range entries {
		shape := uint16(e.Child.Entries)
		if e.Child.HoleFirst {
			shape |= 1 << 15
		}
		if e.Child.HoleLast {
			shape |= 1 << 14
		}
		raw[i] = rawEntry{name: e.Name, span: e.Span, used: e.Child.Used, shape: shape}
	}
	return raw
}

func rawLeaf(first byte, span uint64) rawEntry {
	return rawEntry{name: name(first), span: span}
}

func rawHole(span uint64) rawEntry {
	return rawEntry{span: span}
}

func rawChild(first byte, span, used uint64, shape uint16) rawEntry {
	return rawEntry{name: name(first), span: span, used: used, shape: shape}
}

func leaf(first byte, span uint64) tree.Entry {
	return tree.Entry{Name: name(first), Span: span}
}

func hole(span uint64) tree.Entry {
	return tree.Entry{Span: span}
}

func child(first byte, span uint64, s tree.Shape) tree.Entry {
	return tree.Entry{Name: name(first), Span: span, Child: s}
}

// nodeLimit is the largest count of a node of level (ADR 0064 §1).
func nodeLimit(level int) int {
	if level == 0 {
		return tree.LeafEntries
	}
	return tree.UpperEntries
}

// noHole makes every entry of manyEntries a named one.
func noHole(int) bool {
	return false
}

// oddHoles makes entries 1, 3, 5 and so on of manyEntries holes.
func oddHoles(i int) bool {
	return i%2 == 1
}

// evenHoles makes entries 0, 2, 4 and so on of manyEntries holes.
func evenHoles(i int) bool {
	return i%2 == 0
}

// manyEntries makes n entries for a node of level, with different names and
// spans. Above level 0, used and the number of entries of the children vary,
// and all four pairs of ends occur. No leaf is above 8192 bytes, and no span is
// below 4096.
func manyEntries(level, n int, isHole func(int) bool) []tree.Entry {
	entries := make([]tree.Entry, n)
	for i := range entries {
		e := tree.Entry{Span: tree.MinSpan + uint64(i)}
		if level > 0 {
			e.Span = 1000*tree.MinSpan + tree.MinSpan*uint64(i)
		}
		if !isHole(i) {
			e.Name = hashName(i)
			if level > 0 {
				e.Child = tree.Shape{
					Used:      e.Span - 3*uint64(i),
					Entries:   1 + 11*i%nodeLimit(level-1),
					HoleFirst: i/2%2 == 1,
					HoleLast:  i/4%2 == 1,
				}
			}
		}
		entries[i] = e
	}
	return entries
}

// spanOf is the sum of the spans of entries.
func spanOf(entries []tree.Entry) uint64 {
	var sum uint64
	for _, e := range entries {
		sum += e.Span
	}
	return sum
}

// rawSpanOf is spanOf for raw entries. It wraps where they do.
func rawSpanOf(entries []rawEntry) uint64 {
	var sum uint64
	for _, e := range entries {
		sum += e.span
	}
	return sum
}

// entriesOf reads every entry of n.
func entriesOf(n tree.Node) []tree.Entry {
	entries := make([]tree.Entry, n.Len())
	for i := range entries {
		entries[i] = n.Entry(i)
	}
	return entries
}

// changed is a copy of p after change.
func changed(p []byte, change func(p []byte)) []byte {
	p = slices.Clone(p)
	change(p)
	return p
}

// setCount writes the count of a node (ADR 0064 §1).
func setCount(p []byte, count int) {
	binary.BigEndian.PutUint16(p[6:], uint16(count))
}

func dataLayout(t testing.TB, maxChunk uint32) tree.Layout {
	t.Helper()
	l, err := tree.DataLayout(maxChunk)
	if err != nil {
		t.Fatalf("DataLayout(%d) = %v, want a layout (ADR 0064 §10)", maxChunk, err)
	}
	return l
}

// wantRule checks that err is a *MalformedError with rule and a zero Ref.
func wantRule(t *testing.T, err error, rule tree.Rule) {
	t.Helper()
	var m *tree.MalformedError
	if !errors.As(err, &m) || m == nil {
		t.Errorf("the error is %v, want a *MalformedError with rule %v (ADR 0064 §8, §12)", err, rule)
		return
	}
	if m.Rule != rule {
		t.Errorf("the rule is %v, want %v: the first rule that fails is reported (ADR 0064 §8)", m.Rule, rule)
	}
	if m.Ref != (block.Ref{}) {
		t.Errorf("the Ref is %v, want the zero Ref (ADR 0064 §12)", m.Ref)
	}
	wantSort(t, err)
}

// wantSort checks which of the two errors a *MalformedError matches, by its rule:
// seal.ErrNewer for RuleVersion, and ErrMalformed for every other rule. Its Version
// is then 0 (ADR 0064 §12, ADR 0067 §3 and §12).
func wantSort(t *testing.T, err error) {
	t.Helper()
	var m *tree.MalformedError
	if !errors.As(err, &m) || m == nil {
		t.Errorf("the error is %v, want a *MalformedError (ADR 0064 §12)", err)
		return
	}
	newer := m.Rule == tree.RuleVersion
	if got := errors.Is(err, seal.ErrNewer); got != newer {
		t.Errorf("errors.Is(%v, seal.ErrNewer) = %v, want %v for the rule %v (ADR 0067 §12)", err, got, newer, m.Rule)
	}
	if got := errors.Is(err, tree.ErrMalformed); got == newer {
		t.Errorf("errors.Is(%v, ErrMalformed) = %v, want %v for the rule %v (ADR 0067 §12)", err, got, !newer, m.Rule)
	}
	if !newer && m.Version != 0 {
		t.Errorf("the error %v of the rule %v has the Version %d, want 0 (ADR 0067 §12)", err, m.Rule, m.Version)
	}
}

// wantVersion checks that a *MalformedError with RuleVersion has the version that the
// block p says (ADR 0067 §12).
func wantVersion(t *testing.T, err error, p []byte) {
	t.Helper()
	var m *tree.MalformedError
	if errors.As(err, &m) && m != nil && m.Rule == tree.RuleVersion && m.Version != p[4] {
		t.Errorf("the error %v has the Version %d, want that of the block, %d (ADR 0067 §12)", err, m.Version, p[4])
	}
}

// wantInvalid checks that err is ErrInvalid itself, without a wrapper.
func wantInvalid(t *testing.T, err error) {
	t.Helper()
	if err != tree.ErrInvalid {
		t.Errorf("the error is %v, want ErrInvalid as it is (ADR 0064 §10, §12)", err)
	}
}

// wantZeroNode checks that n is the zero Node, as after every error.
func wantZeroNode(t *testing.T, n tree.Node) {
	t.Helper()
	if n.Len() != 0 || n.Shape() != (tree.Shape{}) {
		t.Errorf("the Node has Len %d and Shape %+v, want the zero Node (ADR 0064, The test surface)", n.Len(), n.Shape())
	}
}

// accepted checks that DecodeNode accepts p, and returns the Node.
func accepted(t *testing.T, l tree.Layout, p []byte, want tree.Expect) tree.Node {
	t.Helper()
	n, err := l.DecodeNode(p, want)
	if err != nil {
		t.Fatalf("DecodeNode of a sound node with %+v = %v, want nil (ADR 0064 §8)", want, err)
	}
	return n
}

// refused checks that DecodeNode refuses p by rule, with the zero Node.
func refused(t *testing.T, l tree.Layout, p []byte, want tree.Expect, rule tree.Rule) {
	t.Helper()
	n, err := l.DecodeNode(p, want)
	wantRule(t, err, rule)
	wantVersion(t, err, p)
	wantZeroNode(t, n)
}
