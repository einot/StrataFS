package dir

// Test 21 of ADR 0066 §12: DecodeLeaf, DecodeNode and CheckRoot on hostile
// input, and the memory that they allocate.
//
// Spec: ADR 0066 §2 (the blocks), §9 (the rules and the bounds), §11 (the codec)
// and §12 (test 21, and the vectors L1 and X1), in
// docs/adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md.
//
// No test of this file may call t.Parallel: TestFuzzMemory counts the memory of
// the whole process.

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math"
	"runtime"
	"strings"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
)

// The vectors L1 and X1 of ADR 0066 §12.
const (
	fuzzL1 = "53444952" + "01" + "00" + "0002" + "0000000000000000" +
		"0081018202830380" + "00000000000002bc" + "01" + "01" + "61" +
		"0081018202830381" + "0000000000000003" + "05" + "04" + "6c696e6b"
	fuzzX1 = "53444958" + "01" + "01" + "0002" + "0000000000000000" +
		"202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f" + "00000000000000" + "37" + "0000" +
		"000000009c40" + "000003e8" +
		"404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f" + "80000000000000" + "37" + "0000" +
		"000000007530" + "00000384"
)

// fuzzSmall is the small limits of the fuzz targets, with which a short input can
// be a sound node with several children above level 1.
var fuzzSmall = limits{leaf: 546, node: 2, group: 2}

func fuzzHex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("the test has a wrong vector: %v", err)
	}
	return b
}

// fuzzChanged is a copy of p after change.
func fuzzChanged(p []byte, change func(p []byte)) []byte {
	p = bytes.Clone(p)
	change(p)
	return p
}

// fuzzInvalid says whether no block can meet want: its level is not one of the
// decoder, its range is no range of §3, or its sums break RuleSum.
func fuzzInvalid(want Expect, node bool, l limits) bool {
	low, high := 0, 0
	if node {
		low, high = 1, 3
	}
	if want.Level < low || want.Level > high {
		return true
	}
	r := want.Range
	inside := uint64(1)<<r.Bits - 1
	if r.Bits > 56 || r.Start >= 1<<56 || r.Start&inside != 0 {
		return true
	}
	s, n := want.Sum, uint64(want.Sum.Count)
	if n == 0 || s.Bytes < 19*n || s.Bytes > 273*n {
		return true
	}
	if !node {
		return s.Nodes != 0 || s.Bytes > uint64(l.leaf)
	}
	return !want.Top && (s.Nodes < 1 || s.Nodes > l.node || uint64(s.Nodes) > n)
}

// fuzzRuleOf says whether rule is one of a node, or of a leaf (ADR 0066 §9).
func fuzzRuleOf(rule Rule, node bool) bool {
	switch rule {
	case RuleLength, RuleMagic, RuleVersion, RuleLevel, RuleCount, RuleReserved, RuleRange, RuleOrder, RuleChild:
		return true
	case RuleHole, RuleSum, RuleGrid:
		return node
	case RuleEntry, RuleCookie, RuleNumber, RuleType, RuleName, RuleDuplicate, RuleEnd:
		return !node
	}
	return false
}

// fuzzCheckError checks the error of a decoder for the block p: ErrInvalid exactly for
// an Expect that no block can meet, and else nil or a *MalformedError. That one matches
// seal.ErrNewer for RuleVersion, and ErrMalformed for every other rule (ADR 0067 §12).
func fuzzCheckError(t *testing.T, what string, err error, results int, p []byte, want Expect, node bool, l limits) {
	t.Helper()
	if invalid := fuzzInvalid(want, node, l); invalid != (err == ErrInvalid) {
		t.Fatalf("%s: the decoder gives %v with %+v, want ErrInvalid exactly for an Expect that no block can meet (ADR 0066 §11)", what,
			err, want)
	}
	if err == nil {
		return
	}
	if results != 0 {
		t.Fatalf("%s: the decoder gives %d results with the error %v, want none (ADR 0066 §11)", what, results, err)
	}
	if err == ErrInvalid {
		return
	}
	var m *MalformedError
	if !errors.As(err, &m) || m == nil {
		t.Fatalf("%s: the decoder gives %v, want a *MalformedError (ADR 0066 §11)", what, err)
	}
	if wrong := fakeSort(err, fakeVersion(p)); wrong != "" {
		t.Fatalf("%s: the decoder gives %v, but %s (ADR 0067 §12)", what, err, wrong)
	}
	if !fuzzRuleOf(m.Rule, node) || m.Ref != (block.Ref{}) {
		t.Fatalf("%s: the decoder names the rule %v and the Ref %v, want a rule of this kind of block and the zero Ref (ADR 0066 §9, §11)",
			what, m.Rule, m.Ref)
	}
}

// fuzzCheckLeaf checks what holds for every input of decodeLeaf, and says whether
// it was accepted. A panic fails the test by itself.
func fuzzCheckLeaf(t *testing.T, what string, p []byte, want Expect, l limits) bool {
	t.Helper()
	given := bytes.Clone(p)
	entries, err := decodeLeaf(given, want, l)
	if !bytes.Equal(given, p) {
		t.Fatalf("%s: decodeLeaf changed its input", what)
	}
	fuzzCheckError(t, what, err, len(entries), p, want, false, l)
	if err != nil {
		return false
	}
	if got := tripSumOf(entries); got != want.Sum {
		t.Fatalf("%s: decodeLeaf accepts entries with the sums %+v, want %+v (ADR 0066 §9, RuleChild)", what, got, want.Sum)
	}
	again, err := encodeLeaf(want.Range, entries, l)
	if err != nil || !bytes.Equal(again, p) {
		t.Fatalf("%s: encodeLeaf of an accepted leaf = %x, %v, want the same bytes %x: a leaf has one form (ADR 0066 §12, tests 4 and 21)",
			what, again, err, p)
	}
	return true
}

// fuzzCheckNode is fuzzCheckLeaf for a node.
func fuzzCheckNode(t *testing.T, what string, p []byte, want Expect, l limits) bool {
	t.Helper()
	given := bytes.Clone(p)
	children, err := decodeNode(given, want, l)
	if !bytes.Equal(given, p) {
		t.Fatalf("%s: decodeNode changed its input", what)
	}
	fuzzCheckError(t, what, err, len(children), p, want, true, l)
	if err != nil {
		return false
	}
	got := tripSumOfChildren(children)
	if got.Bytes != want.Sum.Bytes || got.Count != want.Sum.Count || (!want.Top && got.Nodes != want.Sum.Nodes) {
		t.Fatalf("%s: decodeNode accepts children with the sums %+v for %+v, want equal ones (ADR 0066 §9, RuleChild)", what, got, want)
	}
	again, err := encodeNode(want.Level, want.Range, want.Top, children, l)
	if err != nil || !bytes.Equal(again, p) {
		t.Fatalf("%s: encodeNode of an accepted node = %x, %v, want the same bytes %x: a node has one form (ADR 0066 §12, tests 4 and 21)",
			what, again, err, p)
	}
	return true
}

// fuzzExpect puts an Expect together from the arguments of a fuzz target.
func fuzzExpect(level int, start uint64, bits uint8, top bool, nodes int, size uint64, count uint32) Expect {
	return Expect{Level: level, Range: Range{Start: start, Bits: bits}, Top: top, Sum: Sum{Nodes: nodes, Bytes: size, Count: count}}
}

// fuzzAdd adds a seed for FuzzDecodeLeaf or FuzzDecodeNode.
func fuzzAdd(f *testing.F, p []byte, want Expect, small bool) {
	f.Add(p, want.Level, want.Range.Start, want.Range.Bits, want.Top, want.Sum.Nodes, want.Sum.Bytes, want.Sum.Count, small)
}

// FuzzDecodeLeaf covers ADR 0066 §12, test 21.
func FuzzDecodeLeaf(f *testing.F) {
	l1 := fuzzHex(f, fuzzL1)
	want := Expect{Range: tripOmega, Top: true, Sum: Sum{Bytes: 41, Count: 2}}
	fuzzAdd(f, l1, want, false)
	fuzzAdd(f, l1, want, true)

	below := want
	below.Top, below.Range = false, Range{Start: 0x01020304050607}
	fuzzAdd(f, l1, below, false)

	long := []Entry{rootEntry(1, 0, strings.Repeat("x", 255)), rootEntry(1<<56-1, 1, "\xff")}
	fuzzAdd(f, tripRawLeaf(long), Expect{Range: tripOmega, Sum: tripSumOf(long)}, true)
	twice := []Entry{rootEntry(1, 0, "a"), rootEntry(1, 1, "a")}
	fuzzAdd(f, tripRawLeaf(twice), Expect{Range: tripOmega, Sum: tripSumOf(twice)}, false)

	fuzzAdd(f, nil, want, false)
	fuzzAdd(f, l1[:16], want, false)
	fuzzAdd(f, l1[:len(l1)-1], want, false)
	fuzzAdd(f, append(bytes.Clone(l1), 0), want, false)
	fuzzAdd(f, fuzzHex(f, fuzzX1), want, false)
	fuzzAdd(f, fuzzChanged(l1, func(p []byte) { p[4] = 0 }), want, false)
	fuzzAdd(f, fuzzChanged(l1, func(p []byte) { p[4] = 2 }), want, false)
	fuzzAdd(f, fuzzChanged(l1, func(p []byte) { p[6], p[7] = 0xff, 0xff }), want, false)
	fuzzAdd(f, fuzzChanged(l1, func(p []byte) { p[33] = 0xff }), want, false)
	fuzzAdd(f, fuzzChanged(l1, func(p []byte) { p[33] = 0 }), want, false)
	fuzzAdd(f, fuzzChanged(l1, func(p []byte) { p[16] = 0x80 }), want, false)

	fuzzAdd(f, l1, fuzzExpect(1, 0, 56, true, 0, 41, 2), false)
	fuzzAdd(f, l1, fuzzExpect(0, 1, 56, true, 0, 41, 2), false)
	fuzzAdd(f, l1, fuzzExpect(0, 0, 57, true, 0, 41, 2), false)
	fuzzAdd(f, l1, fuzzExpect(0, 1<<56, 0, false, 0, 41, 2), false)
	fuzzAdd(f, l1, fuzzExpect(0, 0, 56, false, 1, 41, 2), false)
	fuzzAdd(f, l1, fuzzExpect(0, 0, 56, true, 0, 41, 0), false)
	fuzzAdd(f, l1, fuzzExpect(0, 0, 56, true, 0, 65521, 3000), false)
	fuzzAdd(f, l1, fuzzExpect(0, 0, 56, true, 0, 42, 2), false)

	f.Fuzz(func(t *testing.T, p []byte, level int, start uint64, bits uint8, top bool, nodes int, size uint64, count uint32,
		small bool) {
		if top && level == 0 {
			// ADR 0066 §11 says only of a top node that Nodes is not judged. For a
			// top leaf it is always 0.
			nodes = 0
		}
		l := realLimits()
		if small {
			l = fuzzSmall
		}
		want := fuzzExpect(level, start, bits, top, nodes, size, count)
		fuzzCheckLeaf(t, "fuzz", p, want, l)
		if !small {
			entries, err := DecodeLeaf(p, want)
			fuzzCheckError(t, "DecodeLeaf", err, len(entries), p, want, false, l)
		}
	})
}

// FuzzDecodeNode covers ADR 0066 §12, test 21.
func FuzzDecodeNode(f *testing.F) {
	x1 := fuzzHex(f, fuzzX1)
	want := Expect{Level: 1, Range: tripOmega, Top: true, Sum: Sum{Bytes: 70000, Count: 1900}}
	fuzzAdd(f, x1, want, false)
	fuzzAdd(f, x1, want, true)

	below := want
	below.Top, below.Sum.Nodes = false, 2
	fuzzAdd(f, x1, below, false)
	below.Sum.Nodes = 3
	fuzzAdd(f, x1, below, false)

	// A node of level 2 with small limits, and one with one child.
	low, high := tripHalves(tripOmega)
	s := Sum{Nodes: 2, Bytes: 1000, Count: 10}
	two := []Child{{Name: seal.Name{1}, Range: low, Sum: s}, {Name: seal.Name{2}, Range: high, Sum: s}}
	fuzzAdd(f, tripRawNode(2, two), tripExpect(2, tripOmega, true, tripSumOfChildren(two)), true)
	fuzzAdd(f, tripRawNode(2, two), tripExpect(2, tripOmega, true, tripSumOfChildren(two)), false)
	fuzzAdd(f, tripRawNode(3, two[:1]), tripExpect(3, low, false, tripSumOfChildren(two[:1])), true)
	fuzzAdd(f, tripRawNode(3, two[:1]), tripExpect(3, tripOmega, true, tripSumOfChildren(two[:1])), true)

	fuzzAdd(f, nil, want, false)
	fuzzAdd(f, x1[:16], want, false)
	fuzzAdd(f, x1[:len(x1)-1], want, false)
	fuzzAdd(f, x1[:68], want, false)
	fuzzAdd(f, fuzzHex(f, fuzzL1), want, false)
	fuzzAdd(f, fuzzChanged(x1, func(p []byte) { p[4] = 0 }), want, false)
	fuzzAdd(f, fuzzChanged(x1, func(p []byte) { p[4] = 2 }), want, false)
	fuzzAdd(f, fuzzChanged(x1, func(p []byte) { p[6], p[7] = 0xff, 0xff }), want, false)
	fuzzAdd(f, fuzzChanged(x1, func(p []byte) { clear(p[16:48]) }), want, false)
	fuzzAdd(f, fuzzChanged(x1, func(p []byte) { p[55] = 0xff }), want, false)
	fuzzAdd(f, fuzzChanged(x1, func(p []byte) { p[100] = 0 }), want, false)

	fuzzAdd(f, x1, fuzzExpect(0, 0, 56, true, 0, 70000, 1900), false)
	fuzzAdd(f, x1, fuzzExpect(4, 0, 56, true, 0, 70000, 1900), false)
	fuzzAdd(f, x1, fuzzExpect(-1, 0, 56, true, 0, 70000, 1900), false)
	fuzzAdd(f, x1, fuzzExpect(1, 0, 255, true, 0, 70000, 1900), false)
	fuzzAdd(f, x1, fuzzExpect(1, 0, 56, true, -1, 70000, 1900), false)
	fuzzAdd(f, x1, fuzzExpect(1, 0, 56, false, -1, 70000, 1900), false)
	fuzzAdd(f, x1, fuzzExpect(1, 0, 56, true, 0, math.MaxUint64, math.MaxUint32), false)

	f.Fuzz(func(t *testing.T, p []byte, level int, start uint64, bits uint8, top bool, nodes int, size uint64, count uint32,
		small bool) {
		l := realLimits()
		if small {
			l = fuzzSmall
		}
		want := fuzzExpect(level, start, bits, top, nodes, size, count)
		fuzzCheckNode(t, "fuzz", p, want, l)
		if !small {
			children, err := DecodeNode(p, want)
			fuzzCheckError(t, "DecodeNode", err, len(children), p, want, true, l)
		}
	})
}

// fuzzRootRule is the first rule that r breaks, or 0, by the tables of ADR 0066
// §2 and §9. The entries of the Inline form are judged as those of a leaf.
func fuzzRootRule(t *testing.T, r Root) Rule {
	t.Helper()
	n := uint64(r.Count)
	named := r.Name != seal.Name{}
	switch {
	case r.Depth > 3:
		return RuleRootDepth
	case r.Size < 19*n || r.Size > 273*n:
		return RuleRootSize
	case r.Size <= 96 && (r.Depth != 0 || named):
		return RuleRootShape
	case r.Size > 96 && r.Size <= 65520 && (r.Depth != 0 || !named):
		return RuleRootShape
	case r.Size > 65520 && (r.Depth == 0 || !named):
		return RuleRootShape
	}
	used := 0
	if r.Size <= 96 {
		used = int(r.Size)
	}
	for _, b := range r.Inline[used:] {
		if b != 0 {
			return RuleRootInline
		}
	}
	if used == 0 {
		return 0
	}
	p := append(tripRawHeader("SDIR", 0, int(r.Count)), r.Inline[:used]...)
	_, err := DecodeLeaf(p, Expect{Range: tripOmega, Top: true, Sum: Sum{Bytes: r.Size, Count: r.Count}})
	if err == nil {
		return 0
	}
	var m *MalformedError
	if !errors.As(err, &m) || m == nil {
		t.Fatalf("DecodeLeaf of the inline entries %x = %v, want nil or a *MalformedError (ADR 0066 §11)", r.Inline[:used], err)
	}
	return m.Rule
}

// FuzzCheckRoot covers ADR 0066 §12, test 21.
func FuzzCheckRoot(f *testing.F) {
	add := func(r Root) {
		f.Add(r.Size, r.Count, r.Depth, r.Name[:], r.Inline[:])
	}
	l1 := Root{Size: 41, Count: 2}
	copy(l1.Inline[:], fuzzHex(f, fuzzL1)[16:])
	add(Root{})
	add(l1)
	add(rootSized(97, 1))
	add(rootSized(65520, 1000))
	add(rootSized(70000, 1900))

	add(rootSet(l1, 41, 1))
	add(rootSet(l1, 33, 0))
	add(rootSet(l1, 33, 0xff))
	add(rootInline(1, rootEntry(1, 0, "a"), rootEntry(1, 1, "a")))
	add(rootInline(2, rootEntry(1, 0, "a"), rootEntry(1, 1, "a")))
	add(rootSet(Root{}, 0, 1))
	add(Root{Size: 41, Count: 2, Name: rootNamed})
	add(Root{Size: 70000, Count: 1900, Depth: 4, Name: rootNamed})
	add(Root{Size: math.MaxUint64, Count: math.MaxUint32, Depth: math.MaxUint32, Name: rootNamed})

	f.Fuzz(func(t *testing.T, size uint64, count, depth uint32, name, inline []byte) {
		r := Root{Size: size, Count: count, Depth: depth}
		copy(r.Name[:], name)
		copy(r.Inline[:], inline)
		rootWantRule(t, "CheckRoot", CheckRoot(r), fuzzRootRule(t, r))
	})
}

// fuzzFullLeaf is a full leaf of 3,448 entries with the shortest names, group of
// them with each hash. No sound leaf has more entries.
func fuzzFullLeaf(group int) []Entry {
	entries := make([]Entry, 3448)
	for i := range entries {
		c := i % group
		entries[i] = rootEntry(uint64(1+i/group), uint64(c), string([]byte{byte(0x80 + c)}))
	}
	return entries
}

// fuzzFullNode is 1,260 sound children of a top node: 788 ranges of 2^46 hashes,
// and 472 of half that. No two children fit in one block.
func fuzzFullNode(level int) []Child {
	s := Sum{Bytes: 40000, Count: 1000}
	if level > 1 {
		s.Nodes = 700
	}
	var ranges []Range
	for i := range uint64(1024) {
		r := Range{Start: i << 46, Bits: 46}
		if i < 236 {
			low, high := tripHalves(r)
			ranges = append(ranges, low, high)
		} else {
			ranges = append(ranges, r)
		}
	}
	children := make([]Child, len(ranges))
	for i, r := range ranges {
		children[i] = Child{Name: seal.Name{0: 1, 30: byte(i >> 8), 31: byte(i)}, Range: r, Sum: s}
	}
	return children
}

// The results of the measured calls are kept here, so that the compiler cannot
// remove a call, nor keep an allocation of its result on the stack.
var (
	fuzzEntries  []Entry
	fuzzChildren []Child
	fuzzErr      error
)

// fuzzAllocated is the bytes that one call of call allocates. It is the least of
// some means, since another goroutine of the process can only add to one.
func fuzzAllocated(call func()) uint64 {
	const runs = 10
	least := uint64(math.MaxUint64)
	for range 5 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for range runs {
			call()
		}
		runtime.ReadMemStats(&after)
		least = min(least, (after.TotalAlloc-before.TotalAlloc)/runs)
	}
	return least
}

// TestFuzzMemory covers ADR 0066 §9 and §12, test 21: a decoder allocates at most
// 8 times the length of its input and 4 KiB, for the worst sound blocks and for
// hostile counts.
func TestFuzzMemory(t *testing.T) {
	single, grouped := fuzzFullLeaf(1), fuzzFullLeaf(128)
	longest := make([]Entry, 240)
	for i := range longest {
		longest[i] = rootEntry(uint64(1+i), 0, strings.Repeat("x", 255))
	}
	leafOf := func(entries []Entry) Expect { return tripExpect(0, tripOmega, true, tripSumOf(entries)) }
	fullLeaf := tripRawLeaf(single)
	tinyLeaf := tripRawLeaf(single[:1])
	hollow := tripRawHeader("SDIR", 0, 3448)
	hollow = append(hollow, make([]byte, 65520)...)

	low, upper := fuzzFullNode(1), fuzzFullNode(3)
	nodeOf := func(level int, children []Child) Expect {
		return tripExpect(level, tripOmega, true, tripSumOfChildren(children))
	}
	fullNode := tripRawNode(1, low)
	tinyNode := fuzzHex(t, fuzzX1)[:68]
	huge := Expect{Level: 1, Range: tripOmega, Top: true, Sum: Sum{Bytes: 19 * uint64(MaxEntries), Count: MaxEntries}}

	setCount := func(count uint16) func(p []byte) {
		return func(p []byte) { p[6], p[7] = byte(count>>8), byte(count) }
	}
	for _, tc := range []struct {
		what string
		p    []byte
		want Expect
		rule Rule
	}{
		{"a full leaf with the shortest names", fullLeaf, leafOf(single), 0},
		{"a full leaf with the shortest names in groups of 128", tripRawLeaf(grouped), leafOf(grouped), 0},
		{"a full leaf with the longest names", tripRawLeaf(longest), leafOf(longest), 0},
		{"a leaf with one entry", tinyLeaf, leafOf(single[:1]), 0},
		{"no leaf", nil, leafOf(single), RuleLength},
		{"a leaf of 35 bytes with the count 65,535", fuzzChanged(tinyLeaf, setCount(65535)), leafOf(single), RuleCount},
		{"a leaf of 35 bytes with the count 3,448", fuzzChanged(tinyLeaf, setCount(3448)), leafOf(single), RuleCount},
		{"a full leaf with one more in the count", fuzzChanged(fullLeaf, setCount(3449)), leafOf(single), RuleCount},
		{"a full leaf of zeros", hollow, leafOf(single), RuleEntry},
		{"a full leaf with a wrong number in the last entry",
			fuzzChanged(fullLeaf, func(p []byte) { clear(p[len(p)-11 : len(p)-3]) }), leafOf(single), RuleNumber},

		{"a full node of level 1", fullNode, nodeOf(1, low), 0},
		{"a full node of level 3", tripRawNode(3, upper), nodeOf(3, upper), 0},
		{"no node", nil, nodeOf(1, low), RuleLength},
		{"a node of 68 bytes with the count 65,535", fuzzChanged(tinyNode, setCount(65535)), nodeOf(1, low), RuleCount},
		{"a node of 68 bytes with the count 1,260", fuzzChanged(tinyNode, setCount(1260)), nodeOf(1, low), RuleCount},
		{"a full node without the name of the last child",
			fuzzChanged(fullNode, func(p []byte) { clear(p[len(p)-52 : len(p)-20]) }), nodeOf(1, low), RuleHole},
		{"a node with a parent that says 2^32 - 1 entries", fuzzHex(t, fuzzX1), huge, RuleChild},
	} {
		got := fuzzAllocated(func() {
			if tc.want.Level == 0 {
				fuzzEntries, fuzzErr = DecodeLeaf(tc.p, tc.want)
			} else {
				fuzzChildren, fuzzErr = DecodeNode(tc.p, tc.want)
			}
		})
		rootWantRule(t, tc.what, fuzzErr, tc.rule)
		if limit := 8*uint64(len(tc.p)) + 4096; got > limit {
			t.Errorf("the decoder allocates %d bytes for %s of %d bytes, want at most %d (ADR 0066 §12, test 21)", got, tc.what, len(tc.p),
				limit)
		}
	}
	fuzzEntries, fuzzChildren = nil, nil

	for _, r := range []Root{
		{},
		rootInline(5, rootEntry(1, 0, "a"), rootEntry(1, 1, "b"), rootEntry(1, 2, "c"), rootEntry(1, 3, "d"), rootEntry(1, 4, "e")),
		{Size: 65521, Count: math.MaxUint32, Depth: 1, Name: rootNamed},
	} {
		got := fuzzAllocated(func() { fuzzErr = CheckRoot(r) })
		if limit := uint64(8*InlineSize + 4096); got > limit {
			t.Errorf("CheckRoot allocates %d bytes for the size %d and the count %d, want at most %d (ADR 0066 §12, test 21)", got, r.Size,
				r.Count, limit)
		}
	}
}
