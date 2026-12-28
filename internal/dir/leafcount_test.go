package dir_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"strata/internal/dir"
	"strata/internal/vfs"
)

// TestLeafCount covers LeafCount of ADR 0068 §13: the count in the header of a leaf, and at most what
// its length allows. The header has 16 bytes with the count at 6, and the shortest entry has 19 bytes
// (ADR 0066 §3).
func TestLeafCount(t *testing.T) {
	leaf := func(entries, length int) []byte {
		t.Helper()
		var all []dir.Entry
		for i := range entries {
			name := strings.Repeat(string(rune('a'+i%26)), length)
			all = append(all, dir.Entry{Cookie: uint64(i+1) << 7, Number: uint64(i + 2), Type: vfs.TypeReg, Name: name})
		}
		p, err := dir.EncodeLeaf(dir.Whole(), all)
		if err != nil {
			t.Fatalf("EncodeLeaf of %d entries with names of %d bytes = %v, want nil (ADR 0066 §11)", entries, length, err)
		}
		return p
	}
	claims := func(p []byte, count uint16) []byte {
		p = bytes.Clone(p)
		binary.BigEndian.PutUint16(p[6:], count)
		return p
	}
	type leafCase struct {
		name string
		p    []byte
		want int
	}
	cases := []leafCase{
		{"nil", nil, 0},
		{"15 bytes", make([]byte, 15), 0},
		{"a header alone that claims 5 entries", claims(make([]byte, 16), 5), 0},
		{"a leaf of 10 entries cut to 54 bytes", leaf(10, 1)[:54], 2},
		{"a leaf of 10 long names that claims 65,535", claims(leaf(10, 255), 65_535), 143},
	}
	for _, entries := range []int{1, 10, 3448} {
		sound := leaf(entries, 1)
		other := bytes.Clone(sound)
		other[0] ^= 0xff
		cases = append(cases, leafCase{fmt.Sprintf("a leaf of %d entries", entries), sound, entries},
			leafCase{fmt.Sprintf("a leaf of %d entries with a wrong magic", entries), other, entries})
	}
	for _, tc := range cases {
		if got := dir.LeafCount(tc.p); got != tc.want {
			t.Errorf("LeafCount of %s = %d, want %d (ADR 0068 §13)", tc.name, got, tc.want)
		}
	}
}
