package dir

// Spec: ADR 0066 §1 (the cookie), §2 (the blocks), §11 (the declarations) and
// §12 (the vectors L1 and X1, test 1).

import (
	"bytes"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"strata/internal/seal"
	"strata/internal/vfs"
)

// vecL1 is the vector L1 of ADR 0066 §12, as it is printed there.
const vecL1 = `
53444952 01 00 0002 0000000000000000
0081018202830380 00000000000002bc 01 01 61
0081018202830381 0000000000000003 05 04 6c696e6b
`

// vecX1 is the vector X1 of ADR 0066 §12, as it is printed there.
const vecX1 = `
53444958 01 01 0002 0000000000000000
202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f 00000000000000 37 0000 000000009c40 000003e8
404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f 80000000000000 37 0000 000000007530 00000384
`

// vecBytes turns the printed form of a vector into its bytes.
func vecBytes(t *testing.T, printed string, length int) []byte {
	t.Helper()
	p, err := hex.DecodeString(strings.Join(strings.Fields(printed), ""))
	if err != nil {
		t.Fatalf("the printed vector is not hex: %v", err)
	}
	if len(p) != length {
		t.Fatalf("the printed vector has %d bytes, want %d", len(p), length)
	}
	return p
}

// vecEntries are the entries that §12 describes for L1. A cookie is the hash in
// bits 62 to 7, and c in bits 6 to 0 (§1).
func vecEntries() []Entry {
	const hash uint64 = 0x01020304050607
	return []Entry{
		{Cookie: hash<<7 | 0, Number: 700, Type: vfs.TypeReg, Name: "a"},
		{Cookie: hash<<7 | 1, Number: 3, Type: vfs.TypeLnk, Name: "link"},
	}
}

// vecName is the name whose bytes count up from first.
func vecName(first byte) seal.Name {
	var n seal.Name
	for i := range n {
		n[i] = first + byte(i)
	}
	return n
}

// vecChildren are the children that §12 describes for X1.
func vecChildren() []Child {
	return []Child{
		{Name: vecName(0x20), Range: Range{Start: 0, Bits: 55}, Sum: Sum{Bytes: 40000, Count: 1000}},
		{Name: vecName(0x40), Range: Range{Start: 1 << 55, Bits: 55}, Sum: Sum{Bytes: 30000, Count: 900}},
	}
}

// vecSpoil changes every byte of p.
func vecSpoil(p []byte) {
	for i := range p {
		p[i] ^= 0xff
	}
}

func TestVectorL1Decode(t *testing.T) {
	p := vecBytes(t, vecL1, 57)
	want := Expect{Level: 0, Range: Whole(), Top: true, Sum: Sum{Bytes: 41, Count: 2}}
	got, err := DecodeLeaf(p, want)
	if err != nil {
		t.Fatalf("ADR 0066 §12: DecodeLeaf(L1) = %v, want no error", err)
	}
	if !slices.Equal(got, vecEntries()) {
		t.Fatalf("ADR 0066 §12: DecodeLeaf(L1) = %+v, want %+v", got, vecEntries())
	}
	vecSpoil(p)
	if !slices.Equal(got, vecEntries()) {
		t.Errorf("ADR 0066 §11: the entries changed with the plaintext: %+v", got)
	}
}

func TestVectorL1Encode(t *testing.T) {
	want := vecBytes(t, vecL1, 57)
	got, err := EncodeLeaf(Whole(), vecEntries())
	if err != nil {
		t.Fatalf("ADR 0066 §12: EncodeLeaf of the entries of L1 = %v, want no error", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("ADR 0066 §12: EncodeLeaf of the entries of L1\n got %x\nwant %x", got, want)
	}
}

func TestVectorX1Decode(t *testing.T) {
	p := vecBytes(t, vecX1, 120)
	want := Expect{Level: 1, Range: Whole(), Top: true, Sum: Sum{Bytes: 70000, Count: 1900}}
	got, err := DecodeNode(p, want)
	if err != nil {
		t.Fatalf("ADR 0066 §12: DecodeNode(X1) = %v, want no error", err)
	}
	if !slices.Equal(got, vecChildren()) {
		t.Fatalf("ADR 0066 §12: DecodeNode(X1) = %+v, want %+v", got, vecChildren())
	}
	vecSpoil(p)
	if !slices.Equal(got, vecChildren()) {
		t.Errorf("ADR 0066 §11: the children changed with the plaintext: %+v", got)
	}
}

func TestVectorX1Encode(t *testing.T) {
	want := vecBytes(t, vecX1, 120)
	got, err := EncodeNode(1, Whole(), true, vecChildren())
	if err != nil {
		t.Fatalf("ADR 0066 §12: EncodeNode of the children of X1 = %v, want no error", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("ADR 0066 §12: EncodeNode of the children of X1\n got %x\nwant %x", got, want)
	}
}

// TestVectorLimits holds the numbers of §2 and §12 that every block depends on.
func TestVectorLimits(t *testing.T) {
	if got, want := realLimits(), (limits{leaf: 65520, node: 1260, group: 128}); got != want {
		t.Errorf("ADR 0066 §12: realLimits() = %+v, want %+v", got, want)
	}
	if got, want := Whole(), (Range{Start: 0, Bits: 56}); got != want {
		t.Errorf("ADR 0066 §11: Whole() = %+v, want %+v", got, want)
	}
}

// TestVectorEntrySize holds the sizes of an entry that §2 states, in Size and in
// the block.
func TestVectorEntrySize(t *testing.T) {
	cases := []struct {
		name   string
		length int
		size   int
	}{
		{"the shortest name", 1, 19},
		{"a name of 20 bytes", 20, 38},
		{"the longest name", 255, 273},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := Entry{Cookie: 128, Number: 2, Type: vfs.TypeReg, Name: strings.Repeat("x", c.length)}
			if got := e.Size(); got != c.size {
				t.Errorf("ADR 0066 §2: Size() = %d, want %d", got, c.size)
			}
			p, err := EncodeLeaf(Whole(), []Entry{e})
			if err != nil {
				t.Fatalf("ADR 0066 §2: EncodeLeaf = %v, want no error", err)
			}
			if len(p) != 16+c.size {
				t.Errorf("ADR 0066 §2: the leaf has %d bytes, want 16 and %d", len(p), c.size)
			}
		})
	}
	if got := (Entry{}).Size(); got != 0 {
		t.Errorf("ADR 0066 §11: the zero Entry has Size() = %d, want 0", got)
	}
}

// TestVectorFullNode shows that 1,260 children fill a block of 65,536 bytes
// exactly (§2). Two neighbours have 80,000 bytes together, so no range that is
// longer than a child fits (§3).
func TestVectorFullNode(t *testing.T) {
	children := make([]Child, 1260)
	for i := range children {
		name := vecName(1)
		name[0] = byte(i >> 8)
		name[1] = byte(i)
		children[i] = Child{
			Name:  name,
			Range: Range{Start: uint64(i) << 45, Bits: 45},
			Sum:   Sum{Bytes: 40000, Count: 1000},
		}
	}
	p, err := EncodeNode(1, Whole(), true, children)
	if err != nil {
		t.Fatalf("ADR 0066 §2: EncodeNode of 1,260 children = %v, want no error", err)
	}
	if len(p) != 65536 {
		t.Fatalf("ADR 0066 §2: a node of 1,260 children has %d bytes, want 65536", len(p))
	}
	want := Expect{Level: 1, Range: Whole(), Top: true, Sum: Sum{Bytes: 50400000, Count: 1260000}}
	got, err := DecodeNode(p, want)
	if err != nil {
		t.Fatalf("ADR 0066 §2: DecodeNode of 1,260 children = %v, want no error", err)
	}
	if !slices.Equal(got, children) {
		t.Error("ADR 0066 §2: the 1,260 children did not come back as they were")
	}
}
