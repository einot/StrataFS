package inode_test

// Test 11 of ADR 0065 §15: the handle (§5). Also NewGeneration (§4).

import (
	"bytes"
	"math"
	"testing"

	"strata/internal/inode"
	"strata/internal/vfs"
)

// handleVector is a handle of ADR 0065 §15.
type handleVector struct {
	what       string
	n          inode.Number
	generation uint64
	handle     vfs.Handle
}

func handleVectors() []handleVector {
	return []handleVector{
		{"the handle of R1", 1, 0x0102030405060708,
			vfs.Handle{0x01, 0, 0, 0, 0, 0, 0, 0, 0x01, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08}},
		{"the handle of R2", 700, 0x1112131415161718,
			vfs.Handle{0x01, 0, 0, 0, 0, 0, 0, 0x02, 0xbc, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18}},
	}
}

// TestHandleVectors covers the two vectors, both ways.
func TestHandleVectors(t *testing.T) {
	for _, v := range handleVectors() {
		if got := inode.EncodeHandle(v.n, v.generation); !bytes.Equal(got, v.handle) {
			t.Errorf("%s: EncodeHandle(%d, %#x) = % x, want % x (ADR 0065 §15)", v.what, v.n, v.generation, []byte(got), []byte(v.handle))
		}
		n, generation, ok := inode.DecodeHandle(v.handle)
		if n != v.n || generation != v.generation || !ok {
			t.Errorf("%s: DecodeHandle(% x) = %d, %#x, %v, want %d, %#x, true (ADR 0065 §15)", v.what, []byte(v.handle), n, generation,
				ok, v.n, v.generation)
		}
	}
}

// TestDecodeHandleRefuses covers each other length up to 64, and each other form.
func TestDecodeHandleRefuses(t *testing.T) {
	sound := handleVectors()[1].handle
	if _, _, ok := inode.DecodeHandle(nil); ok {
		t.Error("DecodeHandle(nil) gives true, want false (ADR 0065 §5)")
	}
	for length := range 65 {
		h := make(vfs.Handle, length)
		copy(h, sound)
		if _, _, ok := inode.DecodeHandle(h); ok != (length == 17) {
			t.Errorf("DecodeHandle of %d bytes that begin with form 1 gives %v, want %v (ADR 0065 §5)", length, ok, length == 17)
		}
	}
	for form := range 256 {
		h := bytes.Clone(sound)
		h[0] = byte(form)
		if _, _, ok := inode.DecodeHandle(h); ok != (form == 1) {
			t.Errorf("DecodeHandle of a handle of form %d gives %v, want %v (ADR 0065 §5)", form, ok, form == 1)
		}
	}
}

// TestDecodeHandleOfAnyNumber covers numbers that no object has. They decode, so
// that the caller can answer vfs.ErrStale and not vfs.ErrBadHandle (ADR 0065 §5).
func TestDecodeHandleOfAnyNumber(t *testing.T) {
	for _, tc := range []struct {
		n          inode.Number
		generation uint64
		handle     vfs.Handle
	}{
		{0, 5, vfs.Handle{1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 5}},
		{700, 0, vfs.Handle{1, 0, 0, 0, 0, 0, 0, 2, 0xbc, 0, 0, 0, 0, 0, 0, 0, 0}},
		{inode.MaxNumber, 5, vfs.Handle{1, 0, 0, 0, 0x7f, 0xff, 0xff, 0xff, 0xff, 0, 0, 0, 0, 0, 0, 0, 5}},
		{inode.MaxNumber + 1, 5, vfs.Handle{1, 0, 0, 0, 0x80, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 5}},
		{math.MaxUint64, math.MaxUint64, append(vfs.Handle{1}, bytes.Repeat([]byte{0xff}, 16)...)},
	} {
		n, generation, ok := inode.DecodeHandle(tc.handle)
		if n != tc.n || generation != tc.generation || !ok {
			t.Errorf("DecodeHandle(% x) = %d, %#x, %v, want %d, %#x, true (ADR 0065 §5)", []byte(tc.handle), n, generation, ok, tc.n,
				tc.generation)
		}
	}
}

// TestNewGeneration covers ADR 0065 §4: a generation is not 0, and each object
// gets another. Two equal ones among 1,000 have a chance of about 3 in 10^14.
func TestNewGeneration(t *testing.T) {
	seen := make(map[uint64]bool)
	for i := range 1000 {
		g := inode.NewGeneration()
		if g == 0 || seen[g] {
			t.Fatalf("NewGeneration, call %d, gives %#x, want a number that is not 0 and was not given before (ADR 0065 §4)", i, g)
		}
		seen[g] = true
	}
}
