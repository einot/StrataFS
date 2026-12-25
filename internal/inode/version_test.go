package inode_test

// Tests 1 to 4 of ADR 0067 §13, and the half of test 36 that is about Edit: a
// record, or a node of the inode file, of a version that this release does not
// know (§3, §12). They are written from the ADR, without the implementation.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"strata/internal/block"
	"strata/internal/fsm"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
)

// ofVersion puts a version into the upper 4 bits of byte 60, and keeps the 12 bits
// of flags.
func ofVersion(v uint8) edit {
	return func(r *inode.Raw) { r[offFlags] = r[offFlags]&0x0f | v<<4 }
}

// versionIn is the version that the bytes say.
func versionIn(raw inode.Raw) uint8 { return raw[offFlags] >> 4 }

// wantVersionError checks that err holds this *VersionError, matches seal.ErrNewer,
// and matches no error for damage or for a fault of the caller.
func wantVersionError(t *testing.T, what string, err error, want inode.VersionError) {
	t.Helper()
	var ve *inode.VersionError
	if !errors.As(err, &ve) {
		t.Errorf("%s: the error is %v, want a *VersionError with %+v (ADR 0067 §3, §12)", what, err, want)
		return
	}
	if *ve != want {
		t.Errorf("%s: the *VersionError has %+v, want %+v (ADR 0067 §12)", what, *ve, want)
	}
	if !errors.Is(err, seal.ErrNewer) {
		t.Errorf("%s: the error %v does not match seal.ErrNewer (ADR 0067 §3)", what, err)
	}
	for _, other := range []error{inode.ErrDamaged, inode.ErrInvalid, tree.ErrMalformed, block.ErrDamaged, seal.ErrCorrupt} {
		if errors.Is(err, other) {
			t.Errorf("%s: the error %v matches %q, want none for damage or a fault of the caller (ADR 0067 §3)", what, err, other)
		}
	}
}

// wantNewer checks that Judge gives StateNewer, the zero Record and the
// *VersionError.
func wantNewer(t *testing.T, c inode.Codec, what string, n inode.Number, raw inode.Raw, version uint8) {
	t.Helper()
	given := raw
	state, record, err := c.Judge(n, &given)
	if state != inode.StateNewer {
		t.Errorf("%s: Judge as record %d = %v, %v, want Newer (ADR 0067 §3)", what, n, state, err)
	}
	wantVersionError(t, what, err, inode.VersionError{Number: n, Version: version})
	if record != (inode.Record{}) {
		t.Errorf("%s: Judge as record %d gives\n%+v beside the error %v, want the zero Record (ADR 0067 §12)", what, n, record, err)
	}
	if given != raw {
		t.Errorf("%s: Judge as record %d changed the bytes: %s", what, n, diff(given, raw))
	}
}

// wantNewerFile checks that DecodeFile gives the zero FileRecord and the
// *VersionError.
func wantNewerFile(t *testing.T, what string, raw inode.Raw, version uint8) {
	t.Helper()
	given := raw
	record, err := inode.DecodeFile(&given)
	wantVersionError(t, what, err, inode.VersionError{File: true, Version: version})
	if record != (inode.FileRecord{}) {
		t.Errorf("%s: DecodeFile gives %+v beside the error %v, want the zero FileRecord (ADR 0067 §12)", what, record, err)
	}
	if given != raw {
		t.Errorf("%s: DecodeFile changed the bytes: %s", what, diff(given, raw))
	}
}

// wantIllegalNewer checks that the table refuses a step on a newer record, and that
// the error holds the *VersionError.
func wantIllegalNewer(t *testing.T, what string, c inode.Codec, s step, n inode.Number, before inode.Raw, r inode.Record, version uint8) {
	t.Helper()
	what = fmt.Sprintf("%s: %s of number %d", what, s.name, n)
	got, err := try(t, what, c, s, n, before, r)
	if !errors.Is(err, fsm.ErrIllegal) {
		t.Errorf("%s = %v, want an error that matches fsm.ErrIllegal (ADR 0067 §3, §12)", what, err)
	}
	wantVersionError(t, what, err, inode.VersionError{Number: n, Version: version})
	if want := "fsm: record: illegal transition from Newer on " + s.name; err != nil && !strings.Contains(err.Error(), want) {
		t.Errorf("%s: the error is %v, want one whose text has %q (ADR 0014 §2, ADR 0067 §3)", what, err, want)
	}
	if got != (inode.Raw{}) {
		t.Errorf("%s gives a Raw that is not zero beside the error %v (ADR 0065 §12)", what, err)
	}
}

// TestNewerRecords covers test 1 of ADR 0067 §13.
func TestNewerRecords(t *testing.T) {
	c := newCodec(t)
	f1, _ := vectorF1()
	for version := uint8(1); version <= 15; version++ {
		newer := ofVersion(version)
		for _, v := range append(vectors(), emptyFile(), dirRecR5(), dirRecR6()) {
			wantNewer(t, c, fmt.Sprintf("%s, of version %d", v.what, version), v.number, with(v.raw, newer), version)
		}
		what := fmt.Sprintf("a file of version %d as record 0", version)
		wantNewer(t, c, what, 0, with(vectorR2().raw, newer), version)
		// Not 256 zero bytes, so not free.
		for _, n := range []inode.Number{0, 1, 2, inode.MaxNumber} {
			wantNewer(t, c, fmt.Sprintf("zeros but for version %d", version), n, with(inode.Raw{}, newer), version)
		}

		wantNewerFile(t, fmt.Sprintf("F1, of version %d", version), with(f1, newer), version)
		wantNewerFile(t, fmt.Sprintf("zeros but for version %d", version), with(inode.Raw{}, newer), version)
	}
}

// TestVersionErrorText covers the texts of ADR 0067 §3, and Unwrap of §12.
func TestVersionErrorText(t *testing.T) {
	for _, tc := range []struct {
		err  inode.VersionError
		want string
	}{
		{inode.VersionError{Number: 700, Version: 1}, "inode record 700 has version 1, which this release of strata does not know"},
		{inode.VersionError{Number: 0, Version: 15}, "inode record 0 has version 15, which this release of strata does not know"},
		{inode.VersionError{Number: inode.MaxNumber, Version: 9},
			"inode record 549755813887 has version 9, which this release of strata does not know"},
		{inode.VersionError{File: true, Version: 1}, "the record of the inode file has version 1, which this release of strata does not know"},
		{inode.VersionError{File: true, Version: 12}, "the record of the inode file has version 12, which this release of strata does not know"},
	} {
		if got := tc.err.Error(); got != tc.want {
			t.Errorf("Error of %+v = %q, want %q (ADR 0067 §3)", tc.err, got, tc.want)
		}
		if got := tc.err.Unwrap(); got != seal.ErrNewer {
			t.Errorf("Unwrap of %+v = %v, want seal.ErrNewer (ADR 0067 §12)", tc.err, got)
		}
	}

	raw := with(vectorR2().raw, ofVersion(1))
	want := "inode record 700 has version 1, which this release of strata does not know"
	if _, _, err := newCodec(t).Judge(700, &raw); err == nil || err.Error() != want {
		t.Errorf("Judge of a record of version 1 has the error %v, want %q (ADR 0067 §3)", err, want)
	}
	f1, _ := vectorF1()
	raw = with(f1, ofVersion(1))
	want = "the record of the inode file has version 1, which this release of strata does not know"
	if _, err := inode.DecodeFile(&raw); err == nil || err.Error() != want {
		t.Errorf("DecodeFile of a record of version 1 = %v, want %q (ADR 0067 §3)", err, want)
	}
}

// TestVersionComesBeforeEveryRule covers test 2 of ADR 0067 §13 for a record. Each
// row first shows that its fault alone gives its rule in version 0.
func TestVersionComesBeforeEveryRule(t *testing.T) {
	c := newCodec(t)
	dir, file, verf, link := vectorR1().raw, vectorR2().raw, vectorR3().raw, vectorR4().raw
	for _, tc := range []faultCase{
		{"a file as record 0", 0, file, inode.RuleZero},
		{"a type of 0", 700, with(file, set(offType, 2, 0)), inode.RuleType},
		{"the type of the inode file", 700, with(file, set(offType, 2, 0x0100)), inode.RuleType},
		{"a file as record 1", 1, file, inode.RuleRoot},
		{"a generation of 0", 700, with(file, set(offGeneration, 8, 0)), inode.RuleGeneration},
		{"a mode of 0xffff", 700, with(file, set(offMode, 2, 0xffff)), inode.RuleMode},
		{"a file with 0 links", 700, with(file, set(offNLink, 4, 0)), inode.RuleNLink},
		{"a change of 0", 700, with(file, set(offChange, 8, 0)), inode.RuleChange},
		{"a flag", 700, with(file, set(offFlags, 2, 1)), inode.RuleReserved},
		{"every flag", 700, with(file, set(offFlags, 2, 0x0fff)), inode.RuleReserved},
		{"attributes", 700, with(file, fill(offAttrs, 32, 0xff)), inode.RuleReserved},
		{"a depth of 4", 700, with(file, set(offDepth, 2, 4)), inode.RuleTree},
		{"a verifier with a mark of 2", 2, with(verf, set(offMark, 1, 2)), inode.RuleVerifier},
		{"a symlink of 4097 bytes", 3, with(link, fill(offInline, 108, 0), aRoot(4097, 4097, 0, 0xff)), inode.RuleTarget},
		{"a directory of parent 0", 5, with(dir, set(offInline, 8, 0)), inode.RuleParent},
		{"a directory of used 1", 5, with(dir, set(offUsed, 8, 1)), inode.RuleDirectory},
	} {
		wantDamaged(t, c, tc.what, tc.n, tc.raw, tc.rule)
		for _, version := range []uint8{1, 15} {
			wantNewer(t, c, fmt.Sprintf("%s, in version %d", tc.what, version), tc.n, with(tc.raw, ofVersion(version)), version)
		}
	}

	ones := fill(0, inode.Size, 0xff)
	for version := uint8(1); version <= 15; version++ {
		raw := with(inode.Raw{}, ones, ofVersion(version))
		for _, n := range []inode.Number{0, 1, 2, 700, inode.MaxNumber} {
			wantNewer(t, c, fmt.Sprintf("bytes 0xff but for version %d", version), n, raw, version)
		}
	}

	// A wrong number is a fault of the caller, whatever the bytes are.
	raw := with(inode.Raw{}, ones, ofVersion(1))
	if state, _, err := c.Judge(inode.MaxNumber+1, &raw); state != 0 || !errors.Is(err, inode.ErrInvalid) || errors.Is(err, seal.ErrNewer) {
		t.Errorf("Judge of a newer record as record 2^39 = %v, %v, want the zero State and only ErrInvalid (ADR 0065 §12)", state, err)
	}
}

// TestVersionComesBeforeEveryFileRule covers test 2 of ADR 0067 §13 for the inode
// file's own record.
func TestVersionComesBeforeEveryFileRule(t *testing.T) {
	f1, _ := vectorF1()
	for _, tc := range []struct {
		what string
		raw  inode.Raw
		rule inode.Rule
	}{
		{"a type of 1", with(f1, set(offType, 2, 1)), inode.RuleFileType},
		{"a sound file", vectorR2().raw, inode.RuleFileType},
		{"a generation", with(f1, set(offGeneration, 8, 1)), inode.RuleFileZero},
		{"every flag", with(f1, set(offFlags, 2, 0x0fff)), inode.RuleFileZero},
		{"a size of 196609", with(f1, set(offSize, 8, 196_609)), inode.RuleFileSize},
		{"a depth of 4", with(f1, set(offDepth, 2, 4)), inode.RuleFileTree},
		{"0 inodes", with(f1, set(offInline, 8, 0)), inode.RuleFileInodes},
		{"2^63 bytes", with(f1, set(offMark, 8, 1<<63)), inode.RuleFileBytes},
	} {
		wantFileDamaged(t, tc.what, tc.raw, tc.rule)
		for _, version := range []uint8{1, 15} {
			wantNewerFile(t, fmt.Sprintf("%s, in version %d", tc.what, version), with(tc.raw, ofVersion(version)), version)
		}
	}
	for version := uint8(1); version <= 15; version++ {
		raw := with(inode.Raw{}, fill(0, inode.Size, 0xff), ofVersion(version))
		wantNewerFile(t, fmt.Sprintf("bytes 0xff but for version %d", version), raw, version)
	}
}

// TestBitsOfVersionAndFlags covers test 3 of ADR 0067 §13: each of the 16 bits of
// bytes 60 and 61, alone. Byte 60 is the more significant one.
func TestBitsOfVersionAndFlags(t *testing.T) {
	c := newCodec(t)
	f1, _ := vectorF1()
	for _, b := range []struct {
		off     int
		bit     byte
		version uint8 // 0 for a bit of flags
	}{
		{60, 0x80, 8}, {60, 0x40, 4}, {60, 0x20, 2}, {60, 0x10, 1},
		{60, 0x08, 0}, {60, 0x04, 0}, {60, 0x02, 0}, {60, 0x01, 0},
		{61, 0x80, 0}, {61, 0x40, 0}, {61, 0x20, 0}, {61, 0x10, 0},
		{61, 0x08, 0}, {61, 0x04, 0}, {61, 0x02, 0}, {61, 0x01, 0},
	} {
		one := set(b.off, 1, uint64(b.bit))
		for _, v := range append(vectors(), emptyFile(), dirRecR5(), dirRecR6()) {
			what := fmt.Sprintf("%s, with byte %d of %#02x", v.what, b.off, b.bit)
			if b.version != 0 {
				wantNewer(t, c, what, v.number, with(v.raw, one), b.version)
			} else {
				wantDamaged(t, c, what, v.number, with(v.raw, one), inode.RuleReserved)
			}
		}
		what := fmt.Sprintf("F1, with byte %d of %#02x", b.off, b.bit)
		if b.version != 0 {
			wantNewerFile(t, what, with(f1, one), b.version)
		} else {
			wantFileDamaged(t, what, with(f1, one), inode.RuleFileZero)
		}
	}
}

// TestStepsOnANewerRecord covers test 4 of ADR 0067 §13 for the three steps. A wrong
// number still comes first, and a wrong Record after (ADR 0065 §15, test 8).
func TestStepsOnANewerRecord(t *testing.T) {
	c := newCodec(t)
	for _, v := range append(vectors(), emptyFile(), dirRecR5()) {
		for _, version := range []uint8{1, 8, 15} {
			what := fmt.Sprintf("%s, of version %d", v.what, version)
			before := with(v.raw, ofVersion(version))
			for _, s := range []step{allocate, change, release} {
				for _, n := range []inode.Number{0, inode.MaxNumber + 1} {
					wantInvalid(t, what, c, s, n, before, v.record)
				}
				if s.name == release.name && v.number == inode.Root {
					wantInvalid(t, what, c, s, v.number, before, v.record)
					continue
				}
				wantIllegalNewer(t, what, c, s, v.number, before, v.record, version)
				wantIllegalNewer(t, what+", with a wrong Record", c, s, v.number, before, inode.Record{}, version)
			}
		}
	}
}

// TestEditBesideNewer covers test 4 of ADR 0067 §13: a new version of a block
// carries the bytes of its newer records as they are.
func TestEditBesideNewer(t *testing.T) {
	blocks := []*inode.Block{aBlock(0), aBlock(1)}
	blocks[0][0] = with(fileRaw(76, 6), ofVersion(2))
	blocks[0][5] = with(fileRaw(77, 7), ofVersion(1))
	blocks[0][6] = with(inode.Raw{}, fill(0, inode.Size, 0xff), ofVersion(15))
	blocks[1][44] = with(inode.Raw{}, ofVersion(9))
	f := makeFile(t, blocks...)
	next := fileRaw(9, 30)

	what := "other records of the blocks"
	got := f.mustEdit(t, what, []inode.Changed{{Number: 7, Raw: next}, {Number: 10, Raw: next}, {Number: 299, Raw: next}})
	want := map[uint64]*inode.Block{
		0: changedBlock(blocks[0], map[int]inode.Raw{7: next, 10: next}),
		1: changedBlock(blocks[1], map[int]inode.Raw{43: next}),
	}
	wantEdit(t, what, got.e, 2, 2, want)
	// Record 10 had a used of 100. The newer records count for nothing.
	wantTotals(t, what, got, someInodes+2, someBytes+3*30-100)

	f.splice(t, got.e, got.inodes, got.total)
	f.wantBlock(t, what+", stored", 0, want[0])
	f.wantBlock(t, what+", stored", 1, want[1])
	f.fake.wantIntact(t)
}

// TestEditOfANewerRecord covers test 4 of ADR 0067 §13: Edit replaces no newer
// record, and its error is that of the lowest number that is damaged or newer.
func TestEditOfANewerRecord(t *testing.T) {
	flag := set(offFlags, 2, 1)
	blocks := []*inode.Block{aBlock(0), aBlock(1), aBlock(2)}
	blocks[0][5] = with(fileRaw(75, 5), flag)
	blocks[0][6] = with(fileRaw(76, 6), ofVersion(1))
	blocks[1][44] = with(fileRaw(77, 7), ofVersion(3))
	blocks[1][45] = with(fileRaw(78, 8), flag)
	f := makeFile(t, blocks...)
	next := fileRaw(9, 30)
	for _, tc := range []struct {
		what    string
		changed []inode.Changed
		n       inode.Number
		version uint8 // 0 if the record n is damaged
	}{
		{"a newer record gets a sound one", []inode.Changed{{Number: 6, Raw: next}}, 6, 1},
		{"a newer record is removed", []inode.Changed{{Number: 6}}, 6, 1},
		{"a newer record gets its own bytes in version 0", []inode.Changed{{Number: 6, Raw: fileRaw(76, 6)}}, 6, 1},
		{"a newer record after a sound one", []inode.Changed{{Number: 2, Raw: next}, {Number: 300, Raw: next}}, 300, 3},
		{"two newer records", []inode.Changed{{Number: 6, Raw: next}, {Number: 300, Raw: next}}, 6, 1},
		{"a damaged and then a newer record in a block", []inode.Changed{{Number: 5, Raw: next}, {Number: 6, Raw: next}}, 5, 0},
		{"a newer and then a damaged record in a block", []inode.Changed{{Number: 300, Raw: next}, {Number: 301, Raw: next}}, 300, 3},
		{"a damaged and then a newer record in two blocks", []inode.Changed{{Number: 5, Raw: next}, {Number: 300, Raw: next}}, 5, 0},
		{"a newer and then a damaged record in two blocks", []inode.Changed{{Number: 6, Raw: next}, {Number: 301, Raw: next}}, 6, 1},
	} {
		_, err := f.edit(t, context.Background(), tc.what, tc.changed)
		var be *inode.BlocksError
		if errors.As(err, &be) {
			t.Errorf("%s: Edit = %v, want no *BlocksError, since every block was read (ADR 0065 §12)", tc.what, err)
		}
		if tc.version != 0 {
			wantVersionError(t, tc.what, err, inode.VersionError{Number: tc.n, Version: tc.version})
			continue
		}
		var re *inode.RecordError
		if !errors.As(err, &re) || errors.Is(err, seal.ErrNewer) {
			t.Errorf("%s: Edit = %v, want a *RecordError that does not match seal.ErrNewer (ADR 0067 §12)", tc.what, err)
			continue
		}
		if re.Number != tc.n || re.Rule != inode.RuleReserved {
			t.Errorf("%s: Edit blames rule %v of record %d, want rule Reserved of record %d (ADR 0067 §12)", tc.what, re.Rule, re.Number, tc.n)
		}
	}

	what := "a newer record, and a missing leaf"
	leaf := leafRef(blocks[2])
	f.fake.begin(faults{leaf: missing(leaf)}.hook)
	_, err := f.edit(t, context.Background(), what, []inode.Changed{{Number: 6, Raw: next}, {Number: number(2, 5), Raw: next}})
	wantBlocksError(t, what, err, []uint64{2})
	if !errors.Is(err, block.ErrMissing) || errors.Is(err, seal.ErrNewer) {
		t.Errorf("%s: Edit = %v, want one that matches block.ErrMissing and not seal.ErrNewer (ADR 0065 §12)", what, err)
	}
	f.fake.wantIntact(t)
}

// TestEditRefusesANewerRaw covers test 4 of ADR 0067 §13: a new Raw that is newer is
// ErrInvalid, before any fetch, as a damaged one is.
func TestEditRefusesANewerRaw(t *testing.T) {
	next, root := fileRaw(9, 30), vectorR1().raw
	stored := aBlock(0)
	stored[6] = with(fileRaw(76, 6), ofVersion(1))
	f, none := makeFile(t, stored, aBlock(1)), noFile(t)
	for version := uint8(1); version <= 15; version++ {
		newer := ofVersion(version)
		for _, tc := range []struct {
			what    string
			f       *inodeFile
			changed []inode.Changed
		}{
			{"over a sound record", f, []inode.Changed{{Number: 10, Raw: with(next, newer)}}},
			{"after a sound one", f, []inode.Changed{{Number: 10, Raw: next}, {Number: 300, Raw: with(next, newer)}}},
			{"over a free record", f, []inode.Changed{{Number: 7, Raw: with(inode.Raw{}, newer)}}},
			{"past the end", f, []inode.Changed{{Number: 900, Raw: with(next, newer)}}},
			{"as record 1", f, []inode.Changed{{Number: 1, Raw: with(root, newer)}}},
			{"over a newer record", f, []inode.Changed{{Number: 6, Raw: with(stored[6], newer)}}},
			{"as record 1 of a new file", none, []inode.Changed{{Number: 1, Raw: with(root, newer)}}},
		} {
			what := fmt.Sprintf("a Raw of version %d %s", version, tc.what)
			tc.f.wantEditInvalid(t, what, tc.changed)
			if _, err := tc.f.edit(t, context.Background(), what, tc.changed); errors.Is(err, seal.ErrNewer) {
				t.Errorf("%s: Edit = %v, which matches seal.ErrNewer, want only ErrInvalid, a fault of the caller (ADR 0065 §12)", what, err)
			}
		}
	}
}

// changedNode stores a copy of the node r with another byte, under the right name of
// its new bytes.
func (w *twenty) changedNode(r block.Ref, off int, b byte) block.Ref {
	p := bytes.Clone(w.fake.blocks[r].want)
	p[off] = b
	return w.fake.add(seal.KindIndirect, p)
}

// changeA gives the node A another byte, and the top node the new name of A. The
// first entry of a node is at byte 16, and begins with the name (ADR 0064 §1).
func (w *twenty) changeA(t *testing.T, off int, b byte) {
	t.Helper()
	top := bytes.Clone(w.fake.blocks[w.node()].want)
	if !bytes.Equal(top[16:48], w.a.Name[:]) {
		t.Fatalf("bytes 16 to 47 of the top node are % x, want the name of A (ADR 0064 §1)", top[16:48])
	}
	w.a = w.changedNode(w.a, off, b)
	copy(top[16:48], w.a.Name[:])
	w.at.Tree.Name = w.fake.add(seal.KindIndirect, top).Name
}

// wantNodeError checks that err is the *tree.MalformedError of the node r. That of
// RuleVersion is no damage (ADR 0067 §3).
func wantNodeError(t *testing.T, what string, err error, r block.Ref, rule tree.Rule, version uint8) {
	t.Helper()
	var me *tree.MalformedError
	if !errors.As(err, &me) {
		t.Errorf("%s: Err of the *BlocksError is %v, want a *tree.MalformedError with rule %v (ADR 0065 §12)", what, err, rule)
		return
	}
	if me.Ref != r || me.Rule != rule || me.Version != version {
		t.Errorf("%s: the *tree.MalformedError has Ref %v, rule %v and Version %d, want %v, %v and %d (ADR 0067 §12)", what, me.Ref, me.Rule,
			me.Version, r, rule, version)
	}
	newer := rule == tree.RuleVersion
	if errors.Is(err, seal.ErrNewer) != newer || errors.Is(err, tree.ErrMalformed) == newer {
		t.Errorf("%s: the error %v matches seal.ErrNewer: %v, and tree.ErrMalformed: %v, want %v and %v (ADR 0067 §3)", what, err,
			errors.Is(err, seal.ErrNewer), errors.Is(err, tree.ErrMalformed), newer, !newer)
	}
}

// TestEditWithANewerNode covers test 36 of ADR 0067 §13 at depth 1. The counts are
// those of TestEditWithAMalformedNode.
func TestEditWithANewerNode(t *testing.T) {
	for _, version := range []uint8{2, 0, 255} {
		w := depth1(t)
		w.at.Tree.Name = w.changedNode(w.node(), 4, version).Name
		for _, tc := range []struct{ blocks, node int }{
			{20, 1 + (1 + 8) + (1 + 8) + (1 + 4)},
			{17, 1 + (1 + 8) + (1 + 8) + 1},
			{1, 1 + 1},
		} {
			what := fmt.Sprintf("the node has version %d, and %d blocks change", version, tc.blocks)
			w.fake.begin(nil)
			_, err := w.edit(t, context.Background(), what, w.changed[:tc.blocks])
			first := wantBlocksError(t, what, err, w.indexes(upTo(1, tc.blocks)))
			wantNodeError(t, what, first, w.node(), tree.RuleVersion, version)
			w.wantCount(t, what, "the node", w.node(), tc.node)
			w.wantNoLeaf(t, what)
		}
	}
}

// TestEditPastANewerNode covers test 36 of ADR 0067 §13 at depth 2: Edit goes on past
// a node of version 2 as past a malformed one, and does not count it as a failure of
// the store (ADR 0065 §12, The early stop).
func TestEditPastANewerNode(t *testing.T) {
	for _, tc := range []struct {
		what    string
		off     int
		value   byte
		rule    tree.Rule
		version uint8
	}{
		{"A is malformed", 0, 'X', tree.RuleMagic, 0},
		{"A has version 2", 4, 2, tree.RuleVersion, 2},
	} {
		t.Run(tc.what, func(t *testing.T) {
			w := depth2(t)
			w.changeA(t, tc.off, tc.value)

			w.fake.begin(nil)
			_, err := w.edit(t, context.Background(), tc.what, w.changed)
			first := wantBlocksError(t, tc.what, err, w.indexes(upTo(1, 12)))
			wantNodeError(t, tc.what, first, w.a, tc.rule, tc.version)
			// Step 1, the run 1 to 8 and each of its blocks, the run 9 to 16 and the
			// four of its blocks that are under A.
			w.wantCount(t, tc.what, "A", w.a, 1+(1+8)+(1+4))

			// Four store failures do not stop Edit. If A counted too, it would stop at
			// the 16th block, and name 17 to 20.
			what := tc.what + ", and the leaves 13 to 16 give store failures"
			w.fake.begin(w.fail(storeFailure, upTo(13, 16)...).hook)
			_, err = w.edit(t, context.Background(), what, w.changed)
			first = wantBlocksError(t, what, err, w.indexes(upTo(1, 16)))
			wantNodeError(t, what, first, w.a, tc.rule, tc.version)

			what = tc.what + ", and only blocks under B change"
			w.fake.begin(nil)
			got := w.mustEdit(t, what, w.changed[12:])
			want := make(map[uint64]*inode.Block)
			for i := uint64(12); i < 20; i++ {
				want[i] = changedBlock(aBlock(i), map[int]inode.Raw{10: w.changed[i].Raw})
			}
			wantEdit(t, what, got.e, 20, 20, want)
			w.fake.wantIntact(t)
		})
	}
}

// TestEditPastNewerLeaves covers ADR 0065 §12, The early stop: a *block.Error that
// matches seal.ErrNewer says something about the block, so ten of them stop nothing.
// The count of the node is that of ten damaged leaves (ADR 0065 §15, test 36).
func TestEditPastNewerLeaves(t *testing.T) {
	w := depth1(t)
	newer := func(r block.Ref) error {
		return &block.Error{Op: "fetch", Ref: r, Err: fmt.Errorf("the body has %w", seal.ErrNewer)}
	}
	what := "the leaves 1 to 10 are newer"
	bad := w.fail(newer, upTo(1, 10)...)
	w.fake.begin(bad.hook)
	_, err := w.edit(t, context.Background(), what, w.changed)
	first := wantBlocksError(t, what, err, w.indexes(upTo(1, 10)))
	if want := bad[w.leaves[0]]; first != want {
		t.Errorf("%s: Err of the *BlocksError is %v, want %v, what Fetch gave (ADR 0065 §12)", what, first, want)
	}
	w.wantCount(t, what, "the node", w.node(), 20)
}
