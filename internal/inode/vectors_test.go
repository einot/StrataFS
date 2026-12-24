package inode_test

// Tests of internal/inode, written from ADR 0065 without the implementation.
// This file has the helpers that all of them use, and test 1 of ADR 0065 §15:
// the vectors R1 to R4. Their bytes are typed from the ADR. No helper encodes a
// Record: a field is put into a Raw at the offset that the table of §2 gives.

import (
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// The offsets of the table of ADR 0065 §2. offMark is byte 8 of inline, which
// says whether an empty file has a verifier.
const (
	offGeneration = 0
	offType       = 8
	offMode       = 10
	offUID        = 12
	offGID        = 16
	offSize       = 20
	offUsed       = 28
	offATime      = 36
	offMTime      = 44
	offCTime      = 52
	offFlags      = 60
	offDepth      = 62
	offRoot       = 64
	offChange     = 96
	offNLink      = 104
	offBTime      = 108
	offAttrs      = 116
	offInline     = 148
	offMark       = 156
)

// maxData is the largest size of a file of 1 MiB chunks: 2^31 slots (ADR 0064
// §9).
const maxData uint64 = 1 << 51

// edit is one change of the bytes of a record.
type edit func(*inode.Raw)

// set puts v at off as a big-endian number of size bytes.
func set(off, size int, v uint64) edit {
	return func(r *inode.Raw) {
		for i := range size {
			r[off+size-1-i] = byte(v >> (8 * i))
		}
	}
}

// fill gives each of the size bytes at off the value b.
func fill(off, size int, b byte) edit {
	return func(r *inode.Raw) {
		for i := range size {
			r[off+i] = b
		}
	}
}

// with returns base after the edits. base is a copy, so the caller's stays.
func with(base inode.Raw, edits ...edit) inode.Raw {
	for _, e := range edits {
		e(&base)
	}
	return base
}

// piece is one row of a vector: the bytes at an offset.
type piece struct {
	off int
	hex string
}

// rawOf returns the record with these pieces, and zeros elsewhere.
func rawOf(pieces ...piece) inode.Raw {
	var r inode.Raw
	for _, p := range pieces {
		b, err := hex.DecodeString(strings.ReplaceAll(p.hex, " ", ""))
		if err != nil {
			panic(err)
		}
		copy(r[p.off:], b)
	}
	return r
}

// vector is a sound record, as bytes and as a Record.
type vector struct {
	what   string
	number inode.Number
	raw    inode.Raw
	record inode.Record
}

// vectorR1 is the root directory.
func vectorR1() vector {
	var r inode.Record
	r.Generation = 0x0102030405060708
	r.Type = vfs.TypeDir
	r.Mode = 0o755
	r.UID = 501
	r.GID = 20
	r.ATime = 1
	r.MTime = 2
	r.CTime = 3
	r.BTime = 9
	r.Change = 4
	r.NLink = 2
	r.Parent = 1
	return vector{"R1, the root directory", 1, rawOf(
		piece{0, "01 02 03 04 05 06 07 08"},
		piece{8, "00 02 01 ed"},
		piece{12, "00 00 01 f5 00 00 00 14"},
		piece{36, "00 00 00 00 00 00 00 01"},
		piece{44, "00 00 00 00 00 00 00 02"},
		piece{52, "00 00 00 00 00 00 00 03"},
		piece{96, "00 00 00 00 00 00 00 04"},
		piece{104, "00 00 00 02"},
		piece{108, "00 00 00 00 00 00 00 09"},
		piece{148, "00 00 00 00 00 00 00 01"},
	), r}
}

// vectorR2 is a regular file in Tree form.
func vectorR2() vector {
	var r inode.Record
	r.Generation = 0x1112131415161718
	r.Type = vfs.TypeReg
	r.Mode = 0o640
	r.UID = 1000
	r.GID = 100
	r.ATime = -1
	r.MTime = 5
	r.CTime = 6
	r.BTime = -2
	r.Change = 7
	r.NLink = 1
	r.Tree.Size = 5_000_000
	r.Tree.Used = 3_145_728
	r.Tree.Depth = 1
	r.Tree.Name = seal.Name{
		0x20, 0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27, 0x28, 0x29, 0x2a, 0x2b, 0x2c, 0x2d, 0x2e, 0x2f,
		0x30, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37, 0x38, 0x39, 0x3a, 0x3b, 0x3c, 0x3d, 0x3e, 0x3f,
	}
	return vector{"R2, a regular file in Tree form", 700, rawOf(
		piece{0, "11 12 13 14 15 16 17 18"},
		piece{8, "00 01 01 a0"},
		piece{12, "00 00 03 e8 00 00 00 64"},
		piece{20, "00 00 00 00 00 4c 4b 40"},
		piece{28, "00 00 00 00 00 30 00 00"},
		piece{36, "ff ff ff ff ff ff ff ff"},
		piece{44, "00 00 00 00 00 00 00 05"},
		piece{52, "00 00 00 00 00 00 00 06"},
		piece{60, "00 00 00 01"},
		piece{64, "20 21 22 23 24 25 26 27 28 29 2a 2b 2c 2d 2e 2f"},
		piece{80, "30 31 32 33 34 35 36 37 38 39 3a 3b 3c 3d 3e 3f"},
		piece{96, "00 00 00 00 00 00 00 07"},
		piece{104, "00 00 00 01"},
		piece{108, "ff ff ff ff ff ff ff fe"},
	), r}
}

// vectorR3 is an empty file with a verifier.
func vectorR3() vector {
	var r inode.Record
	r.Generation = 0x2122232425262728
	r.Type = vfs.TypeReg
	r.Mode = 0o644
	r.ATime = 10
	r.MTime = 11
	r.CTime = 12
	r.BTime = 14
	r.Change = 13
	r.NLink = 1
	r.Exclusive = true
	r.Verifier = [8]byte{0xa0, 0xa1, 0xa2, 0xa3, 0xa4, 0xa5, 0xa6, 0xa7}
	return vector{"R3, an empty file with a verifier", 2, rawOf(
		piece{0, "21 22 23 24 25 26 27 28"},
		piece{8, "00 01 01 a4"},
		piece{36, "00 00 00 00 00 00 00 0a"},
		piece{44, "00 00 00 00 00 00 00 0b"},
		piece{52, "00 00 00 00 00 00 00 0c"},
		piece{96, "00 00 00 00 00 00 00 0d"},
		piece{104, "00 00 00 01"},
		piece{108, "00 00 00 00 00 00 00 0e"},
		piece{148, "a0 a1 a2 a3 a4 a5 a6 a7 01"},
	), r}
}

// vectorR4 is a symlink to "the/target".
func vectorR4() vector {
	var r inode.Record
	r.Generation = 0x3132333435363738
	r.Type = vfs.TypeLnk
	r.Mode = 0o777
	r.UID = 501
	r.GID = 20
	r.ATime = 15
	r.MTime = 16
	r.CTime = 17
	r.BTime = 19
	r.Change = 18
	r.NLink = 1
	r.Tree.Size = 10
	r.Tree.Used = 10
	copy(r.Tree.Inline[:], "the/target")
	return vector{"R4, a symlink", 3, rawOf(
		piece{0, "31 32 33 34 35 36 37 38"},
		piece{8, "00 05 01 ff"},
		piece{12, "00 00 01 f5 00 00 00 14"},
		piece{20, "00 00 00 00 00 00 00 0a"},
		piece{28, "00 00 00 00 00 00 00 0a"},
		piece{36, "00 00 00 00 00 00 00 0f"},
		piece{44, "00 00 00 00 00 00 00 10"},
		piece{52, "00 00 00 00 00 00 00 11"},
		piece{96, "00 00 00 00 00 00 00 12"},
		piece{104, "00 00 00 01"},
		piece{108, "00 00 00 00 00 00 00 13"},
		piece{148, "74 68 65 2f 74 61 72 67 65 74"},
	), r}
}

func vectors() []vector {
	return []vector{vectorR1(), vectorR2(), vectorR3(), vectorR4()}
}

// emptyFile is R3 without its verifier: an empty file that never had one.
func emptyFile() vector {
	v := vectorR3()
	v.what = "an empty file without a verifier"
	v.raw = with(v.raw, fill(offInline, 9, 0))
	v.record.Exclusive = false
	v.record.Verifier = [8]byte{}
	return v
}

// newCodec returns the Codec for regular files of 1 MiB chunks (ADR 0065 §15).
func newCodec(t testing.TB) inode.Codec {
	t.Helper()
	l, err := tree.DataLayout(1_048_576)
	if err != nil {
		t.Fatalf("DataLayout(1048576) = %v, want nil", err)
	}
	c, err := inode.NewCodec(l)
	if err != nil {
		t.Fatalf("NewCodec for a max-chunk of 1048576 = %v, want nil (ADR 0065 §12)", err)
	}
	return c
}

// diff says where got differs from want, for the first eight bytes that do.
func diff(got, want inode.Raw) string {
	var b strings.Builder
	n := 0
	for i := range got {
		if got[i] == want[i] {
			continue
		}
		if n++; n <= 8 {
			fmt.Fprintf(&b, " byte %d is %02x, want %02x;", i, got[i], want[i])
		}
	}
	return fmt.Sprintf("%d bytes differ:%s", n, b.String())
}

// wantUsed checks that Judge says used and gives record.
func wantUsed(t *testing.T, c inode.Codec, what string, n inode.Number, raw inode.Raw, record inode.Record) {
	t.Helper()
	given := raw
	state, got, err := c.Judge(n, &given)
	if state != inode.StateUsed || err != nil {
		t.Errorf("%s: Judge as record %d = %v, %v, want Used, nil (ADR 0065 §2)", what, n, state, err)
		return
	}
	if got != record {
		t.Errorf("%s: Judge as record %d gives\n%+v, want\n%+v (ADR 0065 §2)", what, n, got, record)
	}
	if given != raw {
		t.Errorf("%s: Judge as record %d changed the bytes: %s", what, n, diff(given, raw))
	}
}

// wantBothWays checks that raw and record are the same record: Judge gives
// record, and Allocate over zeros gives raw.
func wantBothWays(t *testing.T, c inode.Codec, what string, n inode.Number, raw inode.Raw, record inode.Record) {
	t.Helper()
	wantUsed(t, c, what, n, raw, record)
	var free inode.Raw
	got, err := c.Allocate(n, &free, record)
	if err != nil {
		t.Errorf("%s: Allocate of number %d = %v, want nil (ADR 0065 §12)", what, n, err)
		return
	}
	if got != raw {
		t.Errorf("%s: Allocate of number %d: %s (ADR 0065 §2)", what, n, diff(got, raw))
	}
	if free != (inode.Raw{}) {
		t.Errorf("%s: Allocate of number %d wrote into before, want it unchanged", what, n)
	}
}

// TestVectors covers test 1 of ADR 0065 §15.
func TestVectors(t *testing.T) {
	c := newCodec(t)
	for _, v := range vectors() {
		t.Run(v.what, func(t *testing.T) {
			wantBothWays(t, c, v.what, v.number, v.raw, v.record)
		})
	}
}

// TestConstants covers the numbers of ADR 0065 §1 and §12.
func TestConstants(t *testing.T) {
	for _, tc := range []struct {
		what      string
		got, want uint64
	}{
		{"Size", inode.Size, 256},
		{"PerBlock", inode.PerBlock, 256},
		{"Root", uint64(inode.Root), 1},
		{"MaxNumber", uint64(inode.MaxNumber), 549_755_813_887},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %d, want %d (ADR 0065 §1, §12)", tc.what, tc.got, tc.want)
		}
	}
}
