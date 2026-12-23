package inode

// Test 12 of ADR 0065 §15: the seam drawGeneration of §12. It is not exported,
// so this file alone is inside the package.

import "testing"

// TestDrawGeneration covers ADR 0065 §4 and §12: eight bytes, big-endian, and
// another draw for 0.
func TestDrawGeneration(t *testing.T) {
	zeros := [8]byte{}
	for _, tc := range []struct {
		what  string
		draws [][8]byte
		want  uint64
	}{
		{"zeros and then a number", [][8]byte{zeros, {1, 2, 3, 4, 5, 6, 7, 8}}, 0x0102030405060708},
		{"a number at once", [][8]byte{{0xf1, 0xf2, 0xf3, 0xf4, 0xf5, 0xf6, 0xf7, 0xf8}}, 0xf1f2f3f4f5f6f7f8},
		{"zeros three times", [][8]byte{zeros, zeros, zeros, {0, 0, 0, 0, 0, 0, 0, 1}}, 1},
		{"a number whose last byte is 0", [][8]byte{{1, 0, 0, 0, 0, 0, 0, 0}}, 1 << 56},
	} {
		t.Run(tc.what, func(t *testing.T) {
			calls := 0
			got := drawGeneration(func(b []byte) {
				if len(b) != 8 {
					t.Fatalf("%s: drawGeneration asks for %d bytes, want 8 (ADR 0065 §12)", tc.what, len(b))
				}
				if calls == len(tc.draws) {
					t.Fatalf("%s: drawGeneration draws again after %d draws, want it to stop (ADR 0065 §4)", tc.what, calls)
				}
				copy(b, tc.draws[calls][:])
				calls++
			})
			if got != tc.want || calls != len(tc.draws) {
				t.Errorf("%s: drawGeneration = %#x after %d draws, want %#x after %d (ADR 0065 §4, §12)", tc.what, got, calls, tc.want,
					len(tc.draws))
			}
		})
	}
}
