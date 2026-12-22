package block

// Clean-room tests for Ref, and the helpers that the other tests of this package share.
// They are written from ADR 0063 §7, §15, §16 and §18, without reading the code.
//
// Of the properties of ADR 0063 §15, this file covers:
//   - 2, the key only: data is under "b/", and each other kind is under "m/".
//
// Still open: P6 and P7 show 2, 8, 11, 12, 15 and 17 to 22 again through Fetch and Store,
// with both sealers. Property 9 is all P6's.

import (
	"strings"
	"testing"

	"strata/internal/seal"
)

// allKinds is every kind of block, with the prefix of its object key.
var allKinds = []struct {
	name   string
	kind   seal.Kind
	prefix string
}{
	{"data", seal.KindData, "b/"},
	{"indirect", seal.KindIndirect, "m/"},
	{"inode-file", seal.KindInodeFile, "m/"},
	{"dirent", seal.KindDirent, "m/"},
}

// testRef returns the Ref of kind whose name is number i. Different numbers give different
// names, and no name is zero.
func testRef(kind seal.Kind, i int) Ref {
	var n seal.Name
	n[0] = 0x5a
	n[29] = byte(i >> 16)
	n[30] = byte(i >> 8)
	n[31] = byte(i)
	return Ref{Kind: kind, Name: n}
}

// testRefs returns count Refs of kind, whose names are the numbers from first on.
func testRefs(kind seal.Kind, first, count int) []Ref {
	refs := make([]Ref, count)
	for i := range refs {
		refs[i] = testRef(kind, first+i)
	}
	return refs
}

func TestRefKey(t *testing.T) {
	var counting, repeated seal.Name
	for i := range counting {
		counting[i] = byte(i)
		repeated[i] = 0xab
	}
	const countingHex = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

	for _, k := range allKinds {
		t.Run(k.name, func(t *testing.T) {
			if got, want := (Ref{Kind: k.kind, Name: counting}).Key(), k.prefix+countingHex; got != want {
				t.Errorf("ADR 0063 §15 property 2: Key() = %q, want %q", got, want)
			}
			if got, want := (Ref{Kind: k.kind, Name: repeated}).Key(), k.prefix+strings.Repeat("ab", 32); got != want {
				t.Errorf("ADR 0063 §15 property 2: Key() = %q, want %q", got, want)
			}
		})
	}
}
