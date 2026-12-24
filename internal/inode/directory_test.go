package inode_test

// Tests of a directory in the inode record, written from ADR 0066 §2, §9, §11 and
// §12 (test 23, the vectors R5 and R6) and ADR 0065 §2 and §12, without the
// implementation. The bytes of R5 and R6 are typed from the ADR. dirRecPut and
// dirRecPacked put fields at the offsets of the tables of ADR 0066 §2, and
// TestDirectoryVectors compares both with the typed bytes.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// The offsets of ADR 0066 §2 that vectors_test.go does not have.
const (
	dirRecCount   = offInline + 8
	dirRecEntries = offInline + 12
)

// The cookies of L1: the hash 0x01020304050607 with a c of 0 and of 1.
const (
	dirRecCookie0 uint64 = 0x0081018202830380
	dirRecCookie1 uint64 = 0x0081018202830381
)

// The bounds of an entry: 18 bytes and a name of 1 to 255.
const (
	dirRecLeast uint64 = 19
	dirRecMost  uint64 = 273
)

func dirRecEntry(cookie, number uint64, typ vfs.FileType, name string) dir.Entry {
	return dir.Entry{Cookie: cookie, Number: number, Type: typ, Name: name}
}

// dirRecPacked is a root with these entries packed in Inline. It judges nothing. It
// cuts what is above 96 bytes, but not Size.
func dirRecPacked(entries ...dir.Entry) dir.Root {
	var b []byte
	for _, e := range entries {
		b = binary.BigEndian.AppendUint64(b, e.Cookie)
		b = binary.BigEndian.AppendUint64(b, e.Number)
		b = append(b, byte(e.Type), byte(len(e.Name)))
		b = append(b, e.Name...)
	}
	r := dir.Root{Size: uint64(len(b)), Count: uint32(len(entries))}
	copy(r.Inline[:], b)
	return r
}

// dirRecL1 is a root with the two entries of L1, 41 bytes.
func dirRecL1() dir.Root {
	return dirRecPacked(dirRecEntry(dirRecCookie0, 700, vfs.TypeReg, "a"), dirRecEntry(dirRecCookie1, 3, vfs.TypeLnk, "link"))
}

// dirRecTop is a root with a top block.
func dirRecTop(size uint64, count, depth uint32) dir.Root {
	return dir.Root{Size: size, Count: count, Depth: depth, Name: seal.Name{31: 1}}
}

// dirRecWith returns r after the change. r is a copy, so the caller's stays.
func dirRecWith(r dir.Root, change func(*dir.Root)) dir.Root {
	change(&r)
	return r
}

// dirRecByte returns r with another byte of Inline.
func dirRecByte(r dir.Root, i int, b byte) dir.Root {
	r.Inline[i] = b
	return r
}

// dirRecPut puts a root into a record, with a used that is its size.
func dirRecPut(d dir.Root) edit {
	return func(r *inode.Raw) {
		set(offSize, 8, d.Size)(r)
		set(offUsed, 8, d.Size)(r)
		set(offDepth, 2, uint64(d.Depth))(r)
		copy(r[offRoot:offRoot+32], d.Name[:])
		set(dirRecCount, 4, uint64(d.Count))(r)
		copy(r[dirRecEntries:], d.Inline[:])
	}
}

// dirRecOf is v with another root.
func dirRecOf(v vector, what string, d dir.Root) vector {
	v.what = what
	v.raw = with(v.raw, dirRecPut(d))
	v.record.Dir = d
	return v
}

// dirRecR5 is a directory in the Inline form.
func dirRecR5() vector {
	var r inode.Record
	r.Generation = 0x4142434445464748
	r.Type = vfs.TypeDir
	r.Mode = 0o750
	r.UID = 1000
	r.GID = 100
	r.ATime = 20
	r.MTime = 21
	r.CTime = 22
	r.BTime = 24
	r.Change = 23
	r.NLink = 2
	r.Parent = 1
	r.Dir = dirRecL1()
	return vector{"R5, a directory in the Inline form", 701, rawOf(
		piece{0, "41 42 43 44 45 46 47 48"},
		piece{8, "00 02 01 e8"},
		piece{12, "00 00 03 e8 00 00 00 64"},
		piece{20, "00 00 00 00 00 00 00 29"},
		piece{28, "00 00 00 00 00 00 00 29"},
		piece{36, "00 00 00 00 00 00 00 14"},
		piece{44, "00 00 00 00 00 00 00 15"},
		piece{52, "00 00 00 00 00 00 00 16"},
		piece{96, "00 00 00 00 00 00 00 17"},
		piece{104, "00 00 00 02"},
		piece{108, "00 00 00 00 00 00 00 18"},
		piece{148, "00 00 00 00 00 00 00 01"},
		piece{156, "00 00 00 02"},
		piece{160, "00 81 01 82 02 83 03 80 00 00 00 00 00 00 02 bc 01 01 61"},
		piece{179, "00 81 01 82 02 83 03 81 00 00 00 00 00 00 00 03 05 04 6c 69 6e 6b"},
	), r}
}

// dirRecR6 is a directory in the Tree form.
func dirRecR6() vector {
	r := dirRecR5().record
	r.NLink = 5
	r.Parent = 701
	r.Dir = dir.Root{Size: 70_000, Count: 1_900, Depth: 1, Name: seal.Name{
		0x60, 0x61, 0x62, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68, 0x69, 0x6a, 0x6b, 0x6c, 0x6d, 0x6e, 0x6f,
		0x70, 0x71, 0x72, 0x73, 0x74, 0x75, 0x76, 0x77, 0x78, 0x79, 0x7a, 0x7b, 0x7c, 0x7d, 0x7e, 0x7f,
	}}
	return vector{"R6, a directory in the Tree form", 702, rawOf(
		piece{0, "41 42 43 44 45 46 47 48"},
		piece{8, "00 02 01 e8"},
		piece{12, "00 00 03 e8 00 00 00 64"},
		piece{20, "00 00 00 00 00 01 11 70"},
		piece{28, "00 00 00 00 00 01 11 70"},
		piece{36, "00 00 00 00 00 00 00 14"},
		piece{44, "00 00 00 00 00 00 00 15"},
		piece{52, "00 00 00 00 00 00 00 16"},
		piece{60, "00 00 00 01"},
		piece{64, "60 61 62 63 64 65 66 67 68 69 6a 6b 6c 6d 6e 6f"},
		piece{80, "70 71 72 73 74 75 76 77 78 79 7a 7b 7c 7d 7e 7f"},
		piece{96, "00 00 00 00 00 00 00 17"},
		piece{104, "00 00 00 05"},
		piece{108, "00 00 00 00 00 00 00 18"},
		piece{148, "00 00 00 00 00 00 02 bd"},
		piece{156, "00 00 07 6c"},
	), r}
}

// dirRecMalformed checks that Judge finds damage by RuleDirectory, and that Err is
// the error of dir.CheckRoot with this rule.
func dirRecMalformed(t *testing.T, c inode.Codec, what string, n inode.Number, raw inode.Raw, rule dir.Rule) {
	t.Helper()
	given := raw
	state, _, err := c.Judge(n, &given)
	var re *inode.RecordError
	if state != inode.StateDamaged || !errors.As(err, &re) {
		t.Errorf("%s: Judge as record %d = %v, %v, want Damaged and a *RecordError with rule Directory (ADR 0065 §2)", what, n, state, err)
		return
	}
	if re.Rule != inode.RuleDirectory || re.Number != n {
		t.Errorf("%s: Judge as record %d blames rule %v of record %d, want rule Directory of record %d (ADR 0065 §2)", what, n, re.Rule,
			re.Number, n)
	}
	var me *dir.MalformedError
	if !errors.As(re.Err, &me) {
		t.Errorf("%s: Err of the *RecordError is %v, want the *dir.MalformedError of CheckRoot with rule %v (ADR 0066 §9, §11)", what,
			re.Err, rule)
		return
	}
	if me.Rule != rule || me.Ref != (block.Ref{}) {
		t.Errorf("%s: the *dir.MalformedError has rule %v and Ref %v, want rule %v and the zero Ref (ADR 0066 §9, §11)", what, me.Rule,
			me.Ref, rule)
	}
	if !errors.Is(err, dir.ErrMalformed) || !errors.Is(err, inode.ErrDamaged) {
		t.Errorf("%s: the error %v does not match both dir.ErrMalformed and inode.ErrDamaged (ADR 0065 §12, ADR 0066 §11)", what, err)
	}
	if given != raw {
		t.Errorf("%s: Judge as record %d changed the bytes: %s", what, n, diff(given, raw))
	}
}

// dirRecForm is a sound root.
type dirRecForm struct {
	what string
	root dir.Root
}

// dirRecSound are roots at the sound side of each limit of ADR 0066 §2 and §9.
func dirRecSound() []dirRecForm {
	const c0, c1 = dirRecCookie0, dirRecCookie1
	five := make([]dir.Entry, 5)
	for i := range five {
		five[i] = dirRecEntry(c0+uint64(i), 9, vfs.TypeReg, string(rune('a'+i)))
	}
	return []dirRecForm{
		{"an empty directory", dir.Root{}},
		{"19 bytes in the record", dirRecPacked(dirRecEntry(c0, 700, vfs.TypeReg, "a"))},
		{"96 bytes in the record", dirRecPacked(dirRecEntry(c0, 700, vfs.TypeReg, strings.Repeat("x", 78)))},
		{"five entries in the record", dirRecPacked(five...)},
		{"97 bytes in a leaf", dirRecTop(97, 1, 0)},
		{"97 bytes in a leaf, and the most entries", dirRecTop(97, 5, 0)},
		{"65520 bytes in a leaf", dirRecTop(65_520, 240, 0)},
		{"65520 bytes in a leaf, and the most entries", dirRecTop(65_520, 3_448, 0)},
		{"65521 bytes in a tree", dirRecTop(65_521, 241, 1)},
		{"65521 bytes in a tree of depth 3", dirRecTop(65_521, 241, 3)},
		{"70000 bytes, and the fewest entries", dirRecTop(70_000, 257, 1)},
		{"70000 bytes, and the most entries", dirRecTop(70_000, 3_684, 2)},
		{"the most entries, each of the least length", dirRecTop(dirRecLeast*math.MaxUint32, math.MaxUint32, 3)},
		{"the most entries, each of the greatest length", dirRecTop(dirRecMost*math.MaxUint32, math.MaxUint32, 3)},

		{"the least and the largest cookie", dirRecPacked(dirRecEntry(128, 9, vfs.TypeReg, "a"), dirRecEntry(1<<63-1, 9, vfs.TypeReg, "b"))},
		{"the least and the largest number", dirRecPacked(dirRecEntry(c0, 2, vfs.TypeReg, "a"), dirRecEntry(c1, 1<<39-1, vfs.TypeReg, "b"))},
		{"a directory in the directory", dirRecPacked(dirRecEntry(c0, 9, vfs.TypeDir, "a"))},
		{"names that begin with a dot", dirRecPacked(dirRecEntry(c0, 9, vfs.TypeReg, "..."), dirRecEntry(c1, 9, vfs.TypeReg, ".a"))},
		{"a name that is not UTF-8", dirRecPacked(dirRecEntry(c0, 9, vfs.TypeReg, "\xff\x01"))},
		// Only RuleHash finds this one, and it needs the key (ADR 0066 §9).
		{"one name with two hashes", dirRecPacked(dirRecEntry(c0, 9, vfs.TypeReg, "a"), dirRecEntry(c0+128, 9, vfs.TypeReg, "a"))},
	}
}

// dirRecFault is a root that breaks one rule.
type dirRecFault struct {
	what string
	root dir.Root
	rule dir.Rule
}

// dirRecBadRoots break the rules of a root of ADR 0066 §9.
func dirRecBadRoots() []dirRecFault {
	l1 := dirRecL1()
	one := dirRecPacked(dirRecEntry(dirRecCookie0, 700, vfs.TypeReg, "a"))
	return []dirRecFault{
		{"a tree of depth 4", dirRecTop(70_000, 1_900, 4), dir.RuleRootDepth},
		{"a tree of depth 65535", dirRecTop(70_000, 1_900, 65_535), dir.RuleRootDepth},
		{"an empty directory of depth 4", dir.Root{Depth: 4}, dir.RuleRootDepth},

		{"18 bytes", dir.Root{Size: 18, Count: 1}, dir.RuleRootSize},
		{"19 bytes and no entry", dirRecWith(one, func(r *dir.Root) { r.Count = 0 }), dir.RuleRootSize},
		{"an entry and no bytes", dir.Root{Count: 1}, dir.RuleRootSize},
		{"41 bytes for three entries", dirRecWith(l1, func(r *dir.Root) { r.Count = 3 }), dir.RuleRootSize},
		{"a leaf of 97 bytes for six entries", dirRecTop(97, 6, 0), dir.RuleRootSize},
		{"a leaf of 65520 bytes for 239 entries", dirRecTop(65_520, 239, 0), dir.RuleRootSize},
		{"a leaf of 65520 bytes for 3449 entries", dirRecTop(65_520, 3_449, 0), dir.RuleRootSize},
		{"a tree of 70000 bytes for 256 entries", dirRecTop(70_000, 256, 1), dir.RuleRootSize},
		{"a tree of 70000 bytes for 3685 entries", dirRecTop(70_000, 3_685, 1), dir.RuleRootSize},
		{"one byte too few for the most entries", dirRecTop(dirRecLeast*math.MaxUint32-1, math.MaxUint32, 3), dir.RuleRootSize},
		{"one byte too many for the most entries", dirRecTop(dirRecMost*math.MaxUint32+1, math.MaxUint32, 3), dir.RuleRootSize},
		{"2^64 - 1 bytes", dirRecTop(math.MaxUint64, math.MaxUint32, 3), dir.RuleRootSize},

		{"an empty directory of depth 1", dir.Root{Depth: 1}, dir.RuleRootShape},
		{"an empty directory with a block", dirRecTop(0, 0, 0), dir.RuleRootShape},
		{"19 bytes in a leaf", dirRecTop(19, 1, 0), dir.RuleRootShape},
		{"96 bytes in a leaf", dirRecTop(96, 1, 0), dir.RuleRootShape},
		{"41 bytes in the record, and a block", dirRecWith(l1, func(r *dir.Root) { r.Name[0] = 1 }), dir.RuleRootShape},
		{"41 bytes in the record, and depth 1", dirRecWith(l1, func(r *dir.Root) { r.Depth = 1 }), dir.RuleRootShape},
		{"97 bytes without a block", dir.Root{Size: 97, Count: 1}, dir.RuleRootShape},
		{"97 bytes, cut into the record", dirRecPacked(dirRecEntry(dirRecCookie0, 700, vfs.TypeReg, strings.Repeat("x", 79))),
			dir.RuleRootShape},
		{"97 bytes in a tree", dirRecTop(97, 1, 1), dir.RuleRootShape},
		{"65520 bytes without a block", dir.Root{Size: 65_520, Count: 240}, dir.RuleRootShape},
		{"65520 bytes in a tree", dirRecTop(65_520, 240, 1), dir.RuleRootShape},
		{"65521 bytes in a leaf", dirRecTop(65_521, 241, 0), dir.RuleRootShape},
		{"65521 bytes in a tree without a block", dir.Root{Size: 65_521, Count: 241, Depth: 1}, dir.RuleRootShape},

		{"an empty directory with byte 12 of inline", dirRecByte(dir.Root{}, 0, 1), dir.RuleRootInline},
		{"an empty directory with byte 107 of inline", dirRecByte(dir.Root{}, 95, 1), dir.RuleRootInline},
		{"the byte after the entries", dirRecByte(l1, 41, 1), dir.RuleRootInline},
		{"byte 107 of inline after the entries", dirRecByte(l1, 95, 1), dir.RuleRootInline},
		{"a leaf with byte 12 of inline", dirRecByte(dirRecTop(97, 1, 0), 0, 1), dir.RuleRootInline},
		{"a leaf with byte 107 of inline", dirRecByte(dirRecTop(97, 1, 0), 95, 1), dir.RuleRootInline},
		{"a tree with byte 12 of inline", dirRecByte(dirRecTop(70_000, 1_900, 1), 0, 1), dir.RuleRootInline},
		{"a tree with byte 107 of inline", dirRecByte(dirRecTop(70_000, 1_900, 1), 95, 1), dir.RuleRootInline},
	}
}

// dirRecBadEntries break the rules of an entry of ADR 0066 §9 in the Inline form.
// RuleRange is not here, because every hash is in Ω. The length of the first entry
// of L1 is byte 17 of Inline, and that of the second is byte 36.
func dirRecBadEntries() []dirRecFault {
	const c0, c1 = dirRecCookie0, dirRecCookie1
	const file = vfs.TypeReg
	l1 := dirRecL1()
	two := func(first, second dir.Entry) dir.Root { return dirRecPacked(first, second) }
	a, b := dirRecEntry(c0, 9, file, "a"), dirRecEntry(c1, 9, file, "b")

	faults := []dirRecFault{
		{"a first entry without a name", two(dirRecEntry(c0, 9, file, ""), dirRecEntry(c1, 9, file, "link")), dir.RuleEntry},
		{"a last entry without a name", two(dirRecEntry(c0, 9, file, "aa"), dirRecEntry(c1, 9, file, "")), dir.RuleEntry},
		{"a last entry that is one byte too long", dirRecByte(l1, 36, 5), dir.RuleEntry},
		{"a first entry that is too long", dirRecByte(l1, 17, 255), dir.RuleEntry},
		{"57 bytes of two entries for three", dirRecWith(two(a, dirRecEntry(c1, 9, file, strings.Repeat("b", 20))),
			func(r *dir.Root) { r.Count = 3 }), dir.RuleEntry},

		{"a first cookie of 0", two(dirRecEntry(0, 9, file, "a"), b), dir.RuleCookie},
		{"a first cookie of 127", two(dirRecEntry(127, 9, file, "a"), b), dir.RuleCookie},
		{"a second cookie of 127", two(a, dirRecEntry(127, 9, file, "b")), dir.RuleCookie},
		{"a second cookie of 2^63", two(a, dirRecEntry(1<<63, 9, file, "b")), dir.RuleCookie},
		{"a second cookie of 2^64 - 1", two(a, dirRecEntry(math.MaxUint64, 9, file, "b")), dir.RuleCookie},

		{"one cookie twice", two(a, dirRecEntry(c0, 9, file, "b")), dir.RuleOrder},
		{"cookies that fall", two(b, a), dir.RuleOrder},
		{"hashes that fall", two(a, dirRecEntry(128, 9, file, "b")), dir.RuleOrder},

		{"a number of 0", two(dirRecEntry(c0, 0, file, "a"), b), dir.RuleNumber},
		{"a number of 1", two(a, dirRecEntry(c1, 1, file, "b")), dir.RuleNumber},
		{"a number of 2^39", two(a, dirRecEntry(c1, 1<<39, file, "b")), dir.RuleNumber},
		{"a number of 2^64 - 1", two(dirRecEntry(c0, math.MaxUint64, file, "a"), b), dir.RuleNumber},

		{"one name twice with one hash", two(a, dirRecEntry(c1, 9, file, "a")), dir.RuleDuplicate},
		{"the first name again as the third", dirRecPacked(a, b, dirRecEntry(c1+1, 9, file, "a")), dir.RuleDuplicate},

		{"two entries for one", dirRecWith(l1, func(r *dir.Root) { r.Count = 1 }), dir.RuleEnd},
		{"a zero byte after the last entry", dirRecWith(l1, func(r *dir.Root) { r.Size = 42 }), dir.RuleEnd},
		{"a last entry that is one byte too short", dirRecByte(l1, 36, 3), dir.RuleEnd},
	}
	for _, typ := range []vfs.FileType{0, 3, 4, 6, 255} {
		faults = append(faults,
			dirRecFault{fmt.Sprintf("a first type of %d", typ), two(dirRecEntry(c0, 9, typ, "a"), b), dir.RuleType},
			dirRecFault{fmt.Sprintf("a second type of %d", typ), two(a, dirRecEntry(c1, 9, typ, "b")), dir.RuleType})
	}
	for _, name := range []string{"/", "\x00", ".", "..", "/x", "x/", "x/y", "\x00x", "x\x00", "x\x00y"} {
		faults = append(faults,
			dirRecFault{fmt.Sprintf("a first name of %q", name), two(dirRecEntry(c0, 9, file, name), b), dir.RuleName},
			dirRecFault{fmt.Sprintf("a second name of %q", name), two(a, dirRecEntry(c1, 9, file, name)), dir.RuleName})
	}
	return faults
}

func dirRecFaults() []dirRecFault { return append(dirRecBadRoots(), dirRecBadEntries()...) }

// TestDirectoryVectors covers R5 and R6 of ADR 0066 §12.
func TestDirectoryVectors(t *testing.T) {
	c := newCodec(t)
	for _, v := range []vector{dirRecR5(), dirRecR6()} {
		t.Run(v.what, func(t *testing.T) {
			if put := with(v.raw, fill(offSize, 16, 0), dirRecPut(v.record.Dir)); put != v.raw {
				t.Fatalf("%s: the helper dirRecPut of this test is wrong: %s (ADR 0066 §2)", v.what, diff(put, v.raw))
			}
			wantBothWays(t, c, v.what, v.number, v.raw, v.record)
			wantDone(t, v.what+", with the same Record", c, change, v.number, v.raw, v.record, v.raw)
		})
	}
}

// TestDirectoryEmptyIsZeros covers ADR 0066 §2: an empty directory has only zeros in
// these fields, so R1 of ADR 0065 stays valid.
func TestDirectoryEmptyIsZeros(t *testing.T) {
	c := newCodec(t)
	v := vectorR1()
	v.record.Dir = dir.Root{}
	for _, f := range []struct {
		what      string
		off, size int
	}{
		{"size", offSize, 8},
		{"used", offUsed, 8},
		{"depth", offDepth, 2},
		{"root", offRoot, 32},
		{"inline 8 to 107", dirRecCount, 100},
	} {
		if cleared := with(v.raw, fill(f.off, f.size, 0)); cleared != v.raw {
			t.Errorf("%s: %s is not all zero in the vector (ADR 0066 §2)", v.what, f.what)
		}
	}
	wantBothWays(t, c, v.what, v.number, v.raw, v.record)
}

// TestDirectoryUsedIsNotSize covers ADR 0066 §9 and §12, test 23: a used that is not
// the size has no error of CheckRoot, and comes before every fault of the root.
func TestDirectoryUsedIsNotSize(t *testing.T) {
	c := newCodec(t)
	wantNil := func(t *testing.T, what string, n inode.Number, raw inode.Raw) {
		t.Helper()
		if re := wantDamaged(t, c, what, n, raw, inode.RuleDirectory); re != nil && re.Err != nil {
			t.Errorf("%s: Err of the *RecordError is %v, want nil, since used is judged first (ADR 0066 §9)", what, re.Err)
		}
	}
	for _, v := range []vector{dirRecR5(), dirRecR6()} {
		wantNil(t, v.what+", with a used one below size", v.number, with(v.raw, set(offUsed, 8, v.record.Dir.Size-1)))
		wantNil(t, v.what+", with a used one above size", v.number, with(v.raw, set(offUsed, 8, v.record.Dir.Size+1)))
	}
	v := dirRecR5()
	for _, f := range dirRecFaults() {
		raw := with(v.raw, dirRecPut(f.root), set(offUsed, 8, f.root.Size^1))
		wantNil(t, f.what+", and a used that is not size", v.number, raw)
	}
}

// TestDirectoryRules covers ADR 0066 §9 and §12, test 23: each fault of a root and of
// an inline entry, in the root directory and in another one, with its rule.
func TestDirectoryRules(t *testing.T) {
	c := newCodec(t)
	for _, f := range dirRecFaults() {
		t.Run(f.what, func(t *testing.T) {
			for _, v := range []vector{dirRecR5(), vectorR1()} {
				dirRecMalformed(t, c, f.what, v.number, with(v.raw, dirRecPut(f.root)), f.rule)
			}
		})
	}
}

// TestDirectoryLimits covers the sound side of the limits of ADR 0066 §2 and §9.
// dirRecBadRoots has the other side.
func TestDirectoryLimits(t *testing.T) {
	c := newCodec(t)
	for _, s := range dirRecSound() {
		t.Run(s.what, func(t *testing.T) {
			for _, base := range []vector{dirRecR5(), vectorR1()} {
				v := dirRecOf(base, s.what, s.root)
				wantBothWays(t, c, v.what, v.number, v.raw, v.record)
			}
		})
	}
}

// TestDirectoryParentComesFirst covers the order of ADR 0065 §2: the parent is still
// bytes 0 to 7 of inline, and RuleParent comes before RuleDirectory.
func TestDirectoryParentComesFirst(t *testing.T) {
	c := newCodec(t)
	v := dirRecR5()
	for _, parent := range []inode.Number{0, v.number, inode.MaxNumber + 1, math.MaxUint64} {
		wrong := set(offInline, 8, uint64(parent))
		what := fmt.Sprintf("a parent of %d", parent)
		wantDamaged(t, c, what, v.number, with(v.raw, wrong), inode.RuleParent)
		wantDamaged(t, c, what+", and a wrong used", v.number, with(v.raw, wrong, set(offUsed, 8, 40)), inode.RuleParent)
		for _, f := range dirRecFaults() {
			wantDamaged(t, c, what+", and "+f.what, v.number, with(v.raw, dirRecPut(f.root), wrong), inode.RuleParent)
		}
	}
	far := v
	far.raw = with(v.raw, set(offInline, 8, uint64(inode.MaxNumber)))
	far.record.Parent = inode.MaxNumber
	wantBothWays(t, c, "a parent of 2^39 - 1 beside entries", far.number, far.raw, far.record)
}

// TestDirectoryRefusesARecord covers ADR 0066 §11 and ADR 0065 §12: a Record that
// Judge would not give back is ErrInvalid.
func TestDirectoryRefusesARecord(t *testing.T) {
	c := newCodec(t)
	inline, full, none := dirRecR5(), dirRecR6(), dirRecOf(dirRecR5(), "an empty directory", dir.Root{})
	leaf := dirRecOf(dirRecR5(), "a directory in the Leaf form", dirRecTop(97, 1, 0))
	aName := seal.Name{31: 1}

	type row struct {
		what string
		from vector
		edit func(*inode.Record)
	}
	var rows []row
	for _, v := range []vector{none, inline, leaf, full} {
		size := v.record.Dir.Size
		for _, e := range []struct {
			what string
			tree tree.Root
		}{
			{"a Tree.Size", tree.Root{Size: 1}},
			{"a Tree.Used", tree.Root{Used: 1}},
			{"a Tree.Size and a Tree.Used", tree.Root{Size: size + 1, Used: size + 1}},
			{"a Tree.Depth", tree.Root{Depth: 1}},
			{"a Tree.Name", tree.Root{Name: aName}},
			{"byte 0 of Tree.Inline", tree.Root{Inline: [108]byte{0: 1}}},
			{"byte 8 of Tree.Inline", tree.Root{Inline: [108]byte{8: 1}}},
			{"byte 107 of Tree.Inline", tree.Root{Inline: [108]byte{107: 1}}},
		} {
			rows = append(rows, row{v.what + ", with " + e.what, v, func(r *inode.Record) { r.Tree = e.tree }})
		}
	}
	// The same directory, but described in Tree and not in Dir.
	rows = append(rows, row{"a directory in Tree and not in Dir", full, func(r *inode.Record) {
		r.Tree = tree.Root{Size: r.Dir.Size, Used: r.Dir.Size, Depth: r.Dir.Depth, Name: r.Dir.Name}
		r.Dir = dir.Root{}
	}})

	for _, v := range []vector{vectorR2(), vectorR3(), emptyFile(), vectorR4()} {
		for _, e := range []struct {
			what string
			dir  dir.Root
		}{
			{"a Dir.Size", dir.Root{Size: 1}},
			{"a Dir.Count", dir.Root{Count: 1}},
			{"a Dir.Depth", dir.Root{Depth: 1}},
			{"a Dir.Depth of 65536", dir.Root{Depth: 65_536}},
			{"a Dir.Name", dir.Root{Name: aName}},
			{"byte 0 of Dir.Inline", dirRecByte(dir.Root{}, 0, 1)},
			{"byte 95 of Dir.Inline", dirRecByte(dir.Root{}, 95, 1)},
			{"a sound inline Dir", inline.record.Dir},
			{"a sound Dir with a tree", full.record.Dir},
		} {
			rows = append(rows, row{v.what + ", with " + e.what, v, func(r *inode.Record) { r.Dir = e.dir }})
		}
	}

	// Cut to 16 bits, these depths would be 0 and 1, which are right for the form.
	for _, v := range []vector{none, inline, leaf} {
		rows = append(rows, row{v.what + ", with a Dir.Depth of 65536", v, func(r *inode.Record) { r.Dir.Depth = 65_536 }})
	}
	rows = append(rows, row{full.what + ", with a Dir.Depth of 65537", full, func(r *inode.Record) { r.Dir.Depth = 65_537 }})

	for _, f := range dirRecFaults() {
		rows = append(rows, row{f.what, inline, func(r *inode.Record) { r.Dir = f.root }})
	}

	for _, tc := range rows {
		t.Run(tc.what, func(t *testing.T) {
			n, r := tc.from.number, tc.from.record
			wantDone(t, tc.what+", before the fault", c, allocate, n, inode.Raw{}, r, tc.from.raw)
			tc.edit(&r)
			wantInvalid(t, tc.what, c, allocate, n, inode.Raw{}, r)
			wantInvalid(t, tc.what, c, change, n, tc.from.raw, r)
		})
	}
}

// TestDirectoryChangesItsForm covers ADR 0066 §2: Change from each form to each
// other, so also from Empty to Inline, Leaf, Tree and back to Empty.
func TestDirectoryChangesItsForm(t *testing.T) {
	c := newCodec(t)
	forms := []vector{
		dirRecOf(dirRecR5(), "Empty", dir.Root{}),
		dirRecOf(dirRecR5(), "Inline", dirRecL1()),
		dirRecOf(dirRecR5(), "Leaf", dirRecTop(5_000, 150, 0)),
		dirRecOf(dirRecR5(), "Tree", dirRecR6().record.Dir),
	}
	if forms[1].raw != dirRecR5().raw {
		t.Fatalf("the Inline form of this test is not R5: %s (ADR 0066 §12)", diff(forms[1].raw, dirRecR5().raw))
	}
	for _, from := range forms {
		for _, to := range forms {
			what := from.what + " to " + to.what
			wantDone(t, what, c, change, from.number, from.raw, to.record, to.raw)
			wantUsed(t, c, what, to.number, to.raw, to.record)
		}
	}
	for _, from := range forms {
		wantDone(t, from.what+", released", c, release, from.number, from.raw, from.record, inode.Raw{})
	}
}

// TestDirectoryRecordUsed covers Record.Used of ADR 0065 §12 and ADR 0066 §11.
func TestDirectoryRecordUsed(t *testing.T) {
	hole := vectorR2().record
	hole.Tree = tree.Root{Size: 5_000}
	for _, tc := range []struct {
		what   string
		record inode.Record
		want   uint64
	}{
		{"the zero Record", inode.Record{}, 0},
		{"R1, an empty directory", vectorR1().record, 0},
		{"R2, a file whose used is below its size", vectorR2().record, 3_145_728},
		{"a file that is a hole", hole, 0},
		{"R3, an empty file with a verifier", vectorR3().record, 0},
		{"R4, a symlink", vectorR4().record, 10},
		{"R5, an inline directory", dirRecR5().record, 41},
		{"a directory with one leaf", dirRecOf(dirRecR5(), "", dirRecTop(97, 1, 0)).record, 97},
		{"R6, a directory with a tree", dirRecR6().record, 70_000},
	} {
		given := tc.record
		if got := given.Used(); got != tc.want {
			t.Errorf("%s: Used() = %d, want %d (ADR 0065 §12, ADR 0066 §11)", tc.what, got, tc.want)
		}
		if given != tc.record {
			t.Errorf("%s: Used() changed the Record to\n%+v, want\n%+v (ADR 0065 §12)", tc.what, given, tc.record)
		}
	}
}

// TestDirectoryInTheTotals covers ADR 0066 §11: Edit counts Used() of a directory in
// the total bytes of ADR 0065 §3.
func TestDirectoryInTheTotals(t *testing.T) {
	const small, large, file uint64 = 41, 70_000, 100
	inline, full := dirRecR5().raw, dirRecR6().raw
	empty := with(inline, dirRecPut(dir.Root{}))
	stored := changedBlock(aBlock(0), map[int]inode.Raw{20: full, 21: inline, 22: empty})
	f := makeFile(t, stored)
	for _, tc := range []struct {
		what    string
		records map[int]inode.Raw
		inodes  uint64
		total   uint64
	}{
		{"an empty directory is made", map[int]inode.Raw{30: empty}, someInodes + 1, someBytes},
		{"an inline directory is made", map[int]inode.Raw{30: inline}, someInodes + 1, someBytes + small},
		{"a directory with a tree is made", map[int]inode.Raw{30: full}, someInodes + 1, someBytes + large},
		{"an empty directory grows", map[int]inode.Raw{22: inline}, someInodes, someBytes + small},
		{"an inline directory grows", map[int]inode.Raw{21: full}, someInodes, someBytes - small + large},
		{"the root directory grows", map[int]inode.Raw{1: with(vectorR1().raw, dirRecPut(dirRecL1()))}, someInodes, someBytes + small},
		{"a directory shrinks", map[int]inode.Raw{20: inline}, someInodes, someBytes - large + small},
		{"a directory becomes empty", map[int]inode.Raw{20: empty}, someInodes, someBytes - large},
		{"a directory gets another mode", map[int]inode.Raw{20: with(full, set(offMode, 2, 0o700))}, someInodes, someBytes},
		{"a directory is released", map[int]inode.Raw{20: {}}, someInodes - 1, someBytes - large},
		{"an empty directory is released", map[int]inode.Raw{22: {}}, someInodes - 1, someBytes},
		{"a directory becomes a file", map[int]inode.Raw{20: stored[10]}, someInodes, someBytes - large + file},
		{"a file becomes a directory", map[int]inode.Raw{10: full}, someInodes, someBytes - file + large},
		{"a directory and a file change places", map[int]inode.Raw{10: full, 20: stored[10]}, someInodes, someBytes},
		{"an inline directory and a file change places, and the directory grows", map[int]inode.Raw{10: full, 21: stored[10]}, someInodes,
			someBytes - small + large},
	} {
		var changed []inode.Changed
		for i := range stored {
			if raw, ok := tc.records[i]; ok {
				changed = append(changed, inode.Changed{Number: number(0, i), Raw: raw})
			}
		}
		got := f.mustEdit(t, tc.what, changed)
		wantEdit(t, tc.what, got.e, 1, 1, map[uint64]*inode.Block{0: changedBlock(stored, tc.records)})
		wantTotals(t, tc.what, got, tc.inodes, tc.total)
	}
	f.fake.wantIntact(t)

	what := "a new file whose root directory has entries"
	first := noFile(t).mustEdit(t, what, []inode.Changed{{Number: 1, Raw: with(vectorR1().raw, dirRecPut(dirRecL1()))}})
	wantTotals(t, what, first, 1, small)
}

// TestDirectoryMaxNumber covers ADR 0066 §11 and §12, test 23: the two constants are
// one number.
func TestDirectoryMaxNumber(t *testing.T) {
	if got, want := uint64(dir.MaxNumber), uint64(inode.MaxNumber); got != want {
		t.Errorf("dir.MaxNumber = %d, want inode.MaxNumber, which is %d (ADR 0066 §11)", got, want)
	}
}
