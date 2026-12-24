package dir

// Test 4 of ADR 0066 §12: a block has one form. What an encoder accepts, its
// decoder accepts and gives back. What a decoder accepts, the encoder makes again
// with equal bytes. The blocks are random leaves, and those of random trees that a
// straight builder makes from §3.
//
// Spec: ADR 0066 §1 (the cookie), §2 (the blocks), §3 (the shape), §9 (the rules)
// and §11 (the codec), in
// docs/adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md.

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sort"
	"testing"

	"strata/internal/seal"
	"strata/internal/vfs"
)

// tripSeed is the first half of each random seed. The second is in each failure.
const tripSeed = 66

// tripOmega is Ω, the range of all hashes (ADR 0066 §3).
var tripOmega = Range{Start: 0, Bits: 56}

// tripRawEntries packs entries by the first table of ADR 0066 §2. It checks
// nothing, and shares no code with the encoders.
func tripRawEntries(entries []Entry) []byte {
	var b []byte
	for _, e := range entries {
		b = binary.BigEndian.AppendUint64(b, e.Cookie)
		b = binary.BigEndian.AppendUint64(b, e.Number)
		b = append(b, byte(e.Type), byte(len(e.Name)))
		b = append(b, e.Name...)
	}
	return b
}

// tripRawHeader is the 16 bytes before the entries or the children.
func tripRawHeader(magic string, level, count int) []byte {
	b := []byte(magic)
	b = append(b, 1, byte(level))
	b = binary.BigEndian.AppendUint16(b, uint16(count))
	return append(b, make([]byte, 8)...)
}

// tripRawLeaf writes a leaf by the tables of ADR 0066 §2.
func tripRawLeaf(entries []Entry) []byte {
	return append(tripRawHeader("SDIR", 0, len(entries)), tripRawEntries(entries)...)
}

// tripRawNode writes a node by the tables of ADR 0066 §2.
func tripRawNode(level int, children []Child) []byte {
	b := tripRawHeader("SDIX", level, len(children))
	for _, c := range children {
		// 7 bytes of start and 1 of bits, then 2 of nodes and 6 of bytes.
		place := c.Range.Start<<8 | uint64(c.Range.Bits)
		sums := uint64(uint16(c.Sum.Nodes))<<48 | c.Sum.Bytes
		b = append(b, c.Name[:]...)
		b = binary.BigEndian.AppendUint64(b, place)
		b = binary.BigEndian.AppendUint64(b, sums)
		b = binary.BigEndian.AppendUint32(b, c.Sum.Count)
	}
	return b
}

// tripSumOf is what a parent says of a leaf with these entries.
func tripSumOf(entries []Entry) Sum {
	s := Sum{Count: uint32(len(entries))}
	for _, e := range entries {
		s.Bytes += uint64(18 + len(e.Name))
	}
	return s
}

// tripSumOfChildren is what a parent says of a node with these children.
func tripSumOfChildren(children []Child) Sum {
	s := Sum{Nodes: len(children)}
	for _, c := range children {
		s.Bytes += c.Sum.Bytes
		s.Count += c.Sum.Count
	}
	return s
}

// tripExpect is what the walk knows of a block. For a top block it does not say
// the number of children, since the record does not hold it (ADR 0066 §11).
func tripExpect(level int, r Range, top bool, s Sum) Expect {
	if top {
		s.Nodes = 0
	}
	return Expect{Level: level, Range: r, Top: top, Sum: s}
}

// tripName is a random name that ADR 0066 §9 allows, of 1 to longest bytes.
func tripName(rng *rand.Rand, longest int) string {
	n := 1 + rng.IntN(longest)
	if rng.IntN(16) == 0 {
		n = longest
	}
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(1 + rng.IntN(255))
		if b[i] == '/' {
			b[i] = 'x'
		}
	}
	name := string(b)
	if name == "." || name == ".." {
		return "x"
	}
	return name
}

// tripGroup is n random entries with one hash, ascending. Their c are any n
// different numbers below group, since names can have been removed.
func tripGroup(rng *rand.Rand, hash uint64, n, group, longest int) []Entry {
	places := rng.Perm(group)[:n]
	slices.Sort(places)
	types := []vfs.FileType{vfs.TypeReg, vfs.TypeDir, vfs.TypeLnk}
	names := make(map[string]bool)
	entries := make([]Entry, 0, n)
	for _, c := range places {
		name := tripName(rng, longest)
		for names[name] {
			name = tripName(rng, longest)
		}
		names[name] = true
		number := 2 + rng.Uint64N(1<<39-2)
		entries = append(entries, Entry{Cookie: hash<<7 | uint64(c), Number: number, Type: types[rng.IntN(3)], Name: name})
	}
	return entries
}

// tripEntries is the entries of at most draws random hashes, ascending. One hash
// in eight has up to group names.
func tripEntries(rng *rand.Rand, draws, group, longest int, hash func() uint64) []Entry {
	seen := make(map[uint64]bool)
	var hashes []uint64
	for range draws {
		if h := max(hash(), 1); !seen[h] {
			seen[h] = true
			hashes = append(hashes, h)
		}
	}
	slices.Sort(hashes)
	var entries []Entry
	for _, h := range hashes {
		n := 1
		if rng.IntN(8) == 0 {
			n = 1 + rng.IntN(group)
		}
		entries = append(entries, tripGroup(rng, h, n, group, longest)...)
	}
	return entries
}

// tripRange is a random range of 2^bits hashes.
func tripRange(rng *rand.Rand, bits uint8) Range {
	return Range{Start: rng.Uint64N(1<<56) >> bits << bits, Bits: bits}
}

// tripHashes gives random hashes of r.
func tripHashes(rng *rand.Rand, r Range) func() uint64 {
	return func() uint64 { return r.Start + rng.Uint64N(uint64(1)<<r.Bits) }
}

// tripCheckLeaf encodes a sound leaf, and checks both directions of test 4. It
// returns the plaintext.
func tripCheckLeaf(t *testing.T, what string, r Range, top bool, entries []Entry, l limits) []byte {
	t.Helper()
	p, err := encodeLeaf(r, entries, l)
	if err != nil {
		t.Fatalf("%s: encodeLeaf of %d sound entries for %+v = %v, want nil (ADR 0066 §9)", what, len(entries), r, err)
	}
	if raw := tripRawLeaf(entries); !bytes.Equal(p, raw) {
		t.Fatalf("%s: encodeLeaf gives\n%x\nwant\n%x (ADR 0066 §2)", what, p, raw)
	}

	want := tripExpect(0, r, top, tripSumOf(entries))
	given := bytes.Clone(p)
	got, err := decodeLeaf(given, want, l)
	if err != nil {
		t.Fatalf("%s: decodeLeaf of what encodeLeaf made, with %+v = %v, want nil (ADR 0066 §12, test 4)", what, want, err)
	}
	// The result shares no memory with the plaintext (ADR 0066 §11).
	clear(given)
	if !slices.Equal(got, entries) {
		t.Fatalf("%s: decodeLeaf gives %+v, want %+v (ADR 0066 §12, test 4)", what, got, entries)
	}
	again, err := encodeLeaf(r, got, l)
	if err != nil || !bytes.Equal(again, p) {
		t.Fatalf("%s: encodeLeaf of the decoded entries = %x, %v, want the same bytes %x (ADR 0066 §12, test 4)", what, again, err, p)
	}

	if l == realLimits() {
		q, err := EncodeLeaf(r, entries)
		if err != nil || !bytes.Equal(q, p) {
			t.Fatalf("%s: EncodeLeaf = %x, %v, want what encodeLeaf gives with the real limits (ADR 0066 §11)", what, q, err)
		}
		got, err := DecodeLeaf(p, want)
		if err != nil || !slices.Equal(got, entries) {
			t.Fatalf("%s: DecodeLeaf = %+v, %v, want what decodeLeaf gives with the real limits (ADR 0066 §11)", what, got, err)
		}
	}
	return p
}

// tripCheckNode is tripCheckLeaf for a node.
func tripCheckNode(t *testing.T, what string, level int, r Range, top bool, children []Child, l limits) []byte {
	t.Helper()
	p, err := encodeNode(level, r, top, children, l)
	if err != nil {
		t.Fatalf("%s: encodeNode of level %d for %+v, top %v = %v, want nil for the sound children %+v (ADR 0066 §9)", what, level, r,
			top, err, children)
	}
	if raw := tripRawNode(level, children); !bytes.Equal(p, raw) {
		t.Fatalf("%s: encodeNode gives\n%x\nwant\n%x (ADR 0066 §2)", what, p, raw)
	}

	want := tripExpect(level, r, top, tripSumOfChildren(children))
	given := bytes.Clone(p)
	got, err := decodeNode(given, want, l)
	if err != nil {
		t.Fatalf("%s: decodeNode of what encodeNode made, with %+v = %v, want nil (ADR 0066 §12, test 4)", what, want, err)
	}
	clear(given)
	if !slices.Equal(got, children) {
		t.Fatalf("%s: decodeNode gives %+v, want %+v (ADR 0066 §12, test 4)", what, got, children)
	}
	again, err := encodeNode(level, r, top, got, l)
	if err != nil || !bytes.Equal(again, p) {
		t.Fatalf("%s: encodeNode of the decoded children = %x, %v, want the same bytes %x (ADR 0066 §12, test 4)", what, again, err, p)
	}

	if l == realLimits() {
		q, err := EncodeNode(level, r, top, children)
		if err != nil || !bytes.Equal(q, p) {
			t.Fatalf("%s: EncodeNode = %x, %v, want what encodeNode gives with the real limits (ADR 0066 §11)", what, q, err)
		}
		got, err := DecodeNode(p, want)
		if err != nil || !slices.Equal(got, children) {
			t.Fatalf("%s: DecodeNode = %+v, %v, want what decodeNode gives with the real limits (ADR 0066 §11)", what, got, err)
		}
	}
	return p
}

// TestRoundTripLeaf covers ADR 0066 §12, test 4, with random leaves of each
// length of range, with the real limits.
func TestRoundTripLeaf(t *testing.T) {
	l := realLimits()
	for seed := range uint64(4 * 57) {
		what := fmt.Sprintf("seed %d, %d", tripSeed, seed)
		rng := rand.New(rand.NewPCG(tripSeed, seed))
		r := tripRange(rng, uint8(seed%57))
		if r == (Range{}) {
			// It holds only the hash 0, which no name has (ADR 0066 §1).
			continue
		}
		longest := []int{1, 20, 100, 255}[rng.IntN(4)]
		entries := tripEntries(rng, 1+rng.IntN(300), 128, longest, tripHashes(rng, r))
		size, n := 0, 0
		for n < len(entries) && size+18+len(entries[n].Name) <= l.leaf {
			size += 18 + len(entries[n].Name)
			n++
		}
		tripCheckLeaf(t, what, r, r == tripOmega, entries[:n], l)
	}
}

// TestRoundTripFullGroup covers ADR 0066 §1 and §3: 128 of the longest names with
// one hash have 34,944 bytes, and fit in the leaf of that single hash.
func TestRoundTripFullGroup(t *testing.T) {
	rng := rand.New(rand.NewPCG(tripSeed, 0))
	for _, hash := range []uint64{1, 1 << 55, 1<<56 - 1} {
		entries := tripGroup(rng, hash, 128, 128, 200)
		for i := range entries {
			for len(entries[i].Name) < 255 {
				entries[i].Name += "y"
			}
		}
		names := make(map[string]bool)
		for _, e := range entries {
			names[e.Name] = true
		}
		if len(names) != 128 {
			t.Fatalf("the test made %d names for the hash %#x, want 128 different ones", len(names), hash)
		}
		p := tripCheckLeaf(t, fmt.Sprintf("a full group with the hash %#x", hash), Range{Start: hash}, false, entries, realLimits())
		if len(p) != 16+34944 {
			t.Errorf("the leaf of 128 of the longest names has %d bytes, want 16 and 34,944 (ADR 0066 §1)", len(p))
		}
	}
}

// tripCell is a cell of §3, with the block that it is.
type tripCell struct {
	r         Range
	sum       Sum
	name      seal.Name
	plaintext []byte
}

func tripNewCell(r Range, s Sum, p []byte) tripCell {
	return tripCell{r: r, sum: s, name: seal.Name(sha256.Sum256(p)), plaintext: p}
}

// expect is what the parent or the root of a tree says of c.
func (c tripCell) expect(level int) Expect {
	return tripExpect(level, c.r, c.r == tripOmega, c.sum)
}

// tripHalves is the two halves of r. It does not use Range.halves.
func tripHalves(r Range) (low, high Range) {
	bits := r.Bits - 1
	return Range{Start: r.Start, Bits: bits}, Range{Start: r.Start + uint64(1)<<bits, Bits: bits}
}

// tripCut calls cell for each longest range in r that fits and holds something of
// in, from r down by halves (ADR 0066 §3).
func tripCut[T any](r Range, in []T, hash func(T) uint64, fits func([]T) bool, cell func(Range, []T)) {
	if len(in) == 0 {
		return
	}
	if fits(in) {
		cell(r, in)
		return
	}
	if r.Bits == 0 {
		panic("the test made a single hash that does not fit in one block")
	}
	low, high := tripHalves(r)
	i := sort.Search(len(in), func(i int) bool { return hash(in[i]) >= high.Start })
	tripCut(low, in[:i], hash, fits, cell)
	tripCut(high, in[i:], hash, fits, cell)
}

// tripBuild makes the tree of entries straight from ADR 0066 §3: first the
// leaves, and then each level of nodes, until one block covers Ω. It checks each
// block by test 4. It returns nil for a tree with more than 3 levels of nodes.
func tripBuild(t *testing.T, what string, entries []Entry, l limits) [][]tripCell {
	t.Helper()
	var cells []tripCell
	tripCut(tripOmega, entries,
		func(e Entry) uint64 { return e.Cookie >> 7 },
		func(in []Entry) bool { return tripSumOf(in).Bytes <= uint64(l.leaf) },
		func(r Range, in []Entry) {
			cells = append(cells, tripNewCell(r, tripSumOf(in), tripCheckLeaf(t, what, r, r == tripOmega, in, l)))
		})
	levels := [][]tripCell{cells}
	for cells[0].r != tripOmega {
		level := len(levels)
		if level > MaxDepth {
			return nil
		}
		children := make([]Child, len(cells))
		for i, c := range cells {
			children[i] = Child{Name: c.name, Range: c.r, Sum: c.sum}
		}
		cells = nil
		tripCut(tripOmega, children,
			func(c Child) uint64 { return c.Range.Start },
			func(in []Child) bool { return len(in) <= l.node },
			func(r Range, in []Child) {
				p := tripCheckNode(t, what, level, r, r == tripOmega, in, l)
				cells = append(cells, tripNewCell(r, tripSumOfChildren(in), p))
			})
		levels = append(levels, cells)
	}
	return levels
}

// tripLongest is the cells of ADR 0066 §3 by their definition, and not by
// halving: for each start that no cell holds yet, the longest range around it
// whose weights are at most limit together.
func tripLongest(starts []uint64, weights []int, limit int) []Range {
	below := make([]int, len(starts)+1)
	for i, w := range weights {
		below[i+1] = below[i] + w
	}
	at := func(hash uint64) int {
		return sort.Search(len(starts), func(i int) bool { return starts[i] >= hash })
	}
	var ranges []Range
	for i := 0; i < len(starts); {
		for bits := uint8(56); ; bits-- {
			start := starts[i] >> bits << bits
			from, to := at(start), at(start+uint64(1)<<bits)
			if below[to]-below[from] <= limit {
				ranges = append(ranges, Range{Start: start, Bits: bits})
				i = to
				break
			}
			if bits == 0 {
				panic("the test made a single hash that does not fit in one block")
			}
		}
	}
	return ranges
}

// tripShape is the ranges of the cells of each level, by tripLongest.
func tripShape(entries []Entry, l limits) [][]Range {
	starts := make([]uint64, len(entries))
	weights := make([]int, len(entries))
	for i, e := range entries {
		starts[i], weights[i] = e.Cookie>>7, 18+len(e.Name)
	}
	ranges := tripLongest(starts, weights, l.leaf)
	levels := [][]Range{ranges}
	for ranges[0] != tripOmega {
		starts, weights = nil, nil
		for _, r := range ranges {
			starts, weights = append(starts, r.Start), append(weights, 1)
		}
		ranges = tripLongest(starts, weights, l.node)
		levels = append(levels, ranges)
	}
	return levels
}

// tripCheckTree decodes the tree from its top block down, each block with the
// Expect that its parent gives. It compares the ranges with §3 and the entries
// with those that the tree was made of.
func tripCheckTree(t *testing.T, what string, levels [][]tripCell, entries []Entry, l limits) {
	t.Helper()
	blocks := make(map[seal.Name][]byte)
	for _, cells := range levels {
		for _, c := range cells {
			blocks[c.name] = c.plaintext
		}
	}

	ranges := make([][]Range, len(levels))
	var found []Entry
	var visit func(name seal.Name, want Expect)
	visit = func(name seal.Name, want Expect) {
		ranges[want.Level] = append(ranges[want.Level], want.Range)
		if want.Level == 0 {
			in, err := decodeLeaf(blocks[name], want, l)
			if err != nil {
				t.Fatalf("%s: decodeLeaf with %+v, as its parent says, = %v, want nil (ADR 0066 §12, test 4)", what, want, err)
			}
			found = append(found, in...)
			return
		}
		children, err := decodeNode(blocks[name], want, l)
		if err != nil {
			t.Fatalf("%s: decodeNode with %+v, as its parent says, = %v, want nil (ADR 0066 §12, test 4)", what, want, err)
		}
		for _, c := range children {
			visit(c.Name, Expect{Level: want.Level - 1, Range: c.Range, Sum: c.Sum})
		}
	}
	top := levels[len(levels)-1][0]
	visit(top.name, top.expect(len(levels)-1))

	if shape := tripShape(entries, l); !slices.EqualFunc(ranges, shape, slices.Equal[[]Range]) {
		t.Fatalf("%s: the ranges of the levels, from the leaves up, are\n%v\nwant the longest ones that fit\n%v (ADR 0066 §3)", what,
			ranges, shape)
	}
	if !slices.Equal(found, entries) {
		t.Fatalf("%s: the leaves hold %d entries, want the %d that the tree was made of, in their order (ADR 0066 §1)", what,
			len(found), len(entries))
	}
}

// tripRandomTree makes a random tree with small limits from a seed. levels is nil
// for one with more than 3 levels of nodes.
func tripRandomTree(t *testing.T, rng *rand.Rand, what string) (l limits, entries []Entry, levels [][]tripCell) {
	t.Helper()
	l = limits{leaf: 300 + rng.IntN(400), node: 2 + rng.IntN(3), group: 2 + rng.IntN(3)}

	// A leaf can hold a whole group, as ADR 0066 §12 asks of the limits.
	longest := 1 + rng.IntN(min(255, l.leaf/l.group-18))
	leaves := 1
	for range rng.IntN(4) {
		leaves *= l.node
	}
	leaves = 1 + rng.IntN(leaves)
	size := 18 + longest/2
	draws := 1 + leaves*l.leaf*6/10/size

	wide := tripHashes(rng, tripOmega)
	near := tripHashes(rng, tripRange(rng, uint8(6+rng.IntN(45))))
	hash := wide
	switch rng.IntN(3) {
	case 0:
		hash = near
	case 1:
		hash = func() uint64 {
			if rng.IntN(2) == 0 {
				return near()
			}
			return wide()
		}
	}
	entries = tripEntries(rng, draws, l.group, longest, hash)
	return l, entries, tripBuild(t, what, entries, l)
}

// TestRoundTripTrees covers ADR 0066 §12, test 4, and the shape of §3, with many
// random trees and small limits.
func TestRoundTripTrees(t *testing.T) {
	var depths [MaxDepth + 1]int
	onlyChild := 0
	for seed := range uint64(1000) {
		what := fmt.Sprintf("seed %d, %d", tripSeed, seed)
		l, entries, levels := tripRandomTree(t, rand.New(rand.NewPCG(tripSeed, seed)), what)
		if levels == nil {
			continue
		}
		what = fmt.Sprintf("%s, limits %+v", what, l)
		tripCheckTree(t, what, levels, entries, l)
		depths[len(levels)-1]++
		for _, cells := range levels[1:] {
			for _, c := range cells {
				if c.sum.Nodes == 1 {
					onlyChild++
				}
			}
		}
	}
	for depth, n := range depths {
		if n < 20 {
			t.Errorf("only %d of the random trees have the depth %d, want at least 20: this test then shows too little", n, depth)
		}
	}
	if onlyChild < 10 {
		t.Errorf("only %d nodes of the random trees have one child, want at least 10: this test then shows too little", onlyChild)
	}
}

// TestRoundTripLargeTrees covers ADR 0066 §12, test 4, and the shape of §3, with
// the real limits, and once with the real limit of a node over small leaves.
func TestRoundTripLargeTrees(t *testing.T) {
	small := limits{leaf: 400, node: 1260, group: 2}
	for i, tc := range []struct {
		l              limits
		draws, longest int
		bits           uint8
		depth          int
	}{
		{realLimits(), 20, 30, 56, 0},
		{realLimits(), 1500, 30, 56, 1},
		{realLimits(), 1500, 30, 10, 1},
		{realLimits(), 400, 255, 40, 1},
		{small, 20000, 40, 56, 2},
	} {
		seed := uint64(10000 + i)
		what := fmt.Sprintf("seed %d, %d, limits %+v", tripSeed, seed, tc.l)
		rng := rand.New(rand.NewPCG(tripSeed, seed))
		entries := tripEntries(rng, tc.draws, tc.l.group, tc.longest, tripHashes(rng, tripRange(rng, tc.bits)))
		levels := tripBuild(t, what, entries, tc.l)
		if len(levels) != tc.depth+1 {
			t.Fatalf("%s: the tree of %d entries has %d levels, want %d for this test", what, len(entries), len(levels), tc.depth+1)
		}
		tripCheckTree(t, what, levels, entries, tc.l)
	}
}

// TestRoundTripOneBit covers ADR 0066 §12, test 4: with one bit of a sound block
// turned over, the decoder refuses it, or the encoder makes the changed bytes.
func TestRoundTripOneBit(t *testing.T) {
	accepted, refused := 0, 0
	for seed := range uint64(500) {
		rng := rand.New(rand.NewPCG(tripSeed, 20000+seed))
		what := fmt.Sprintf("seed %d, %d", tripSeed, 20000+seed)
		l, _, levels := tripRandomTree(t, rng, what)
		if levels == nil {
			continue
		}
		for range 20 {
			level := rng.IntN(len(levels))
			c := levels[level][rng.IntN(len(levels[level]))]
			bit := rng.IntN(8 * len(c.plaintext))
			if rng.IntN(4) == 0 {
				// The header and the first cookie, or the first name of a child.
				bit = rng.IntN(8 * 24)
			}
			p := bytes.Clone(c.plaintext)
			p[bit/8] ^= 1 << (bit % 8)
			at := fmt.Sprintf("%s, limits %+v, level %d, bit %d of byte %d turned over", what, l, level, bit%8, bit/8)
			check := fuzzCheckNode
			if level == 0 {
				check = fuzzCheckLeaf
			}
			if check(t, at, p, c.expect(level), l) {
				accepted++
			} else {
				refused++
			}
		}
	}
	if accepted < 100 || refused < 100 {
		t.Errorf("%d changed blocks were accepted and %d refused, want at least 100 of each: this test then shows too little",
			accepted, refused)
	}
}

// tripSpoilEntries changes one thing of entries. The result can still be sound.
func tripSpoilEntries(rng *rand.Rand, entries []Entry) []Entry {
	entries = slices.Clone(entries)
	i, j := rng.IntN(len(entries)), rng.IntN(len(entries))
	e := &entries[i]
	switch rng.IntN(9) {
	case 0:
		e.Cookie = []uint64{0, 127, 128, 1<<63 - 1, 1 << 63, math.MaxUint64}[rng.IntN(6)]
	case 1:
		e.Cookie ^= 1 << rng.IntN(64)
	case 2:
		e.Number = []uint64{0, 1, 2, MaxNumber, MaxNumber + 1, math.MaxUint64}[rng.IntN(6)]
	case 3:
		e.Type = vfs.FileType(rng.IntN(8))
	case 4:
		e.Name = []string{"", ".", "..", "a/b", "a\x00", "...", "\xff"}[rng.IntN(7)]
	case 5:
		again := *e
		again.Cookie++
		entries = slices.Insert(entries, i+1, again)
	case 6:
		entries[i], entries[j] = entries[j], entries[i]
	case 7:
		entries = slices.Delete(entries, i, i+1)
	}
	return entries
}

// TestRoundTripRefusedLeaf covers ADR 0066 §11: EncodeLeaf returns ErrInvalid
// exactly for what DecodeLeaf refuses.
func TestRoundTripRefusedLeaf(t *testing.T) {
	accepted, refused := 0, 0
	for seed := range uint64(3000) {
		what := fmt.Sprintf("seed %d, %d", tripSeed, 30000+seed)
		rng := rand.New(rand.NewPCG(tripSeed, 30000+seed))
		r := tripRange(rng, uint8(4+rng.IntN(53)))
		entries := tripSpoilEntries(rng, tripEntries(rng, 1+rng.IntN(5), 4, 10, tripHashes(rng, r)))
		switch rng.IntN(20) {
		case 0:
			r.Bits = 57
		case 1:
			r.Start++
		case 2:
			r.Start += 1 << 56
		}

		p, encodeErr := EncodeLeaf(r, entries)
		raw, want := tripRawLeaf(entries), tripExpect(0, r, false, tripSumOf(entries))
		_, decodeErr := DecodeLeaf(raw, want)
		if tripCompare(t, what, fmt.Sprintf("the entries %+v for %+v", entries, r), p, encodeErr, raw, decodeErr) {
			accepted++
		} else {
			refused++
		}
	}
	if accepted < 100 || refused < 100 {
		t.Errorf("%d lists of entries were accepted and %d refused, want at least 100 of each: this test then shows too little",
			accepted, refused)
	}
}

// tripCompare checks that an encoder and its decoder agree on one block, of which
// raw is the bytes by the tables of §2. It says whether they accept it.
func tripCompare(t *testing.T, what, block string, p []byte, encodeErr error, raw []byte, decodeErr error) bool {
	t.Helper()
	if (encodeErr == nil) != (decodeErr == nil) {
		t.Fatalf("%s: the encoder gives %v and the decoder %v for %s, want both to accept it or both to refuse it (ADR 0066 §11)", what,
			encodeErr, decodeErr, block)
	}
	if encodeErr == nil {
		if !bytes.Equal(p, raw) {
			t.Fatalf("%s: the encoder gives\n%x\nfor %s, want\n%x (ADR 0066 §2)", what, p, block, raw)
		}
		return true
	}
	if encodeErr != ErrInvalid || len(p) != 0 {
		t.Fatalf("%s: the encoder gives %d bytes and %v for %s, want none and ErrInvalid (ADR 0066 §11)", what, len(p), encodeErr, block)
	}
	return false
}

// tripSpoilChildren changes one thing of children. The result can still be sound.
func tripSpoilChildren(rng *rand.Rand, children []Child) []Child {
	children = slices.Clone(children)
	i, j := rng.IntN(len(children)), rng.IntN(len(children))
	c := &children[i]
	switch rng.IntN(13) {
	case 0:
		c.Name = seal.Name{}
	case 1:
		c.Name[rng.IntN(32)] ^= 1
	case 2:
		c.Range.Bits++
	case 3:
		c.Range.Bits--
	case 4:
		c.Range.Start ^= 1 << rng.IntN(56)
	case 5:
		c.Sum.Nodes++
	case 6:
		c.Sum.Nodes = 0
	case 7:
		c.Sum.Bytes = 18
	case 8:
		c.Sum.Bytes++
	case 9:
		c.Sum.Count = uint32(rng.IntN(2))
	case 10:
		children[i], children[j] = children[j], children[i]
	case 11:
		children = slices.Delete(children, i, i+1)
	case 12:
		children = slices.Insert(children, i, *c)
	}
	return children
}

// TestRoundTripRefusedNode covers ADR 0066 §11: encodeNode returns ErrInvalid
// exactly for what decodeNode refuses.
func TestRoundTripRefusedNode(t *testing.T) {
	accepted, refused := 0, 0
	for seed := range uint64(600) {
		what := fmt.Sprintf("seed %d, %d", tripSeed, 40000+seed)
		rng := rand.New(rand.NewPCG(tripSeed, 40000+seed))
		l, _, levels := tripRandomTree(t, rng, what)
		if len(levels) < 2 {
			continue
		}
		for range 10 {
			level := 1 + rng.IntN(len(levels)-1)
			c := levels[level][rng.IntN(len(levels[level]))]
			sound, err := decodeNode(c.plaintext, c.expect(level), l)
			if err != nil {
				t.Fatalf("%s: decodeNode of a sound node = %v, want nil (ADR 0066 §9)", what, err)
			}
			children := tripSpoilChildren(rng, sound)
			r, top := c.r, c.r == tripOmega
			switch rng.IntN(20) {
			case 0:
				level = 0
			case 1:
				level = 4
			case 2:
				level = 1 + rng.IntN(3)
			case 3:
				r.Bits = 57
			}

			p, encodeErr := encodeNode(level, r, top, children, l)
			raw, want := tripRawNode(level, children), tripExpect(level, r, top, tripSumOfChildren(children))
			_, decodeErr := decodeNode(raw, want, l)
			block := fmt.Sprintf("the children %+v of level %d for %+v, top %v, limits %+v", children, level, r, top, l)
			if tripCompare(t, what, block, p, encodeErr, raw, decodeErr) {
				accepted++
			} else {
				refused++
			}
		}
	}
	if accepted < 100 || refused < 100 {
		t.Errorf("%d lists of children were accepted and %d refused, want at least 100 of each: this test then shows too little",
			accepted, refused)
	}
}

// TestRoundTripSumsThatWrap covers RuleChild of ADR 0066 §9: two children with
// 2^32 - 1 entries each have more than any parent can say. The sum that wraps is
// not theirs.
func TestRoundTripSumsThatWrap(t *testing.T) {
	low, high := tripHalves(tripOmega)
	s := Sum{Nodes: 1260, Bytes: 19 * uint64(MaxEntries), Count: MaxEntries}
	children := []Child{
		{Name: seal.Name{1}, Range: low, Sum: s},
		{Name: seal.Name{2}, Range: high, Sum: s},
	}
	if p, err := EncodeNode(2, tripOmega, true, children); err != ErrInvalid || len(p) != 0 {
		t.Errorf("EncodeNode of two children with 2^32 - 1 entries each gives %d bytes and %v, want ErrInvalid (ADR 0066 §9, §11)",
			len(p), err)
	}
	want := tripExpect(2, tripOmega, true, tripSumOfChildren(children))
	got, err := DecodeNode(tripRawNode(2, children), want)
	rootWantRule(t, "DecodeNode of two children whose counts wrap to that of the parent", err, RuleChild)
	if len(got) != 0 {
		t.Errorf("DecodeNode gives %d children with an error, want none (ADR 0066 §11)", len(got))
	}
}
