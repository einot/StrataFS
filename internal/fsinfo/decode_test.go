package fsinfo_test

// Tests 6, 7 and 8 of ADR 0067 §13: the rules of §4, the level that is judged first,
// and what a payload of a higher level may hold.

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"strata/internal/fsinfo"
	"strata/internal/inode"
)

// label is the edits that put in a label with its length.
func label(s string) edit {
	return func(p []byte) {
		fill(offLabel, 64, 0)(p)
		put(offLabelLen, 1, uint64(len(s)))(p)
		copy(p[offLabel:offLabel+64], s)
	}
}

// TestDecodeAcceptsTheLimits covers test 6 of ADR 0067 §13: the sound side of each
// bound, both ways.
func TestDecodeAcceptsTheLimits(t *testing.T) {
	var firstOnly, lastOnly fsinfo.ID
	firstOnly[0], lastOnly[15] = 1, 1
	spaces, tildes := strings.Repeat(" ", 64), strings.Repeat("~", 64)
	three, threeInfo := aPayload(9, 8, 6, 2), anInfo(9, 8, 6, 2)
	none, noneInfo := aPayload(9), anInfo(9)

	for _, tc := range []struct {
		what   string
		base   []byte
		info   *fsinfo.Info
		edit   edit
		change func(i *fsinfo.Info)
	}{
		{"epoch 1", none, noneInfo, put(offEpoch, 8, 1), func(i *fsinfo.Info) { i.Epoch = 1 }},
		{"epoch 2^63 - 1", three, threeInfo, put(offEpoch, 8, maxEpoch), func(i *fsinfo.Info) { i.Epoch = maxEpoch }},
		{"the least time", three, threeInfo, put(offTime, 8, 1<<63), func(i *fsinfo.Info) { i.Time = math.MinInt64 }},
		{"time -1", three, threeInfo, put(offTime, 8, math.MaxUint64), func(i *fsinfo.Info) { i.Time = -1 }},
		{"time 0", three, threeInfo, put(offTime, 8, 0), func(i *fsinfo.Info) { i.Time = 0 }},
		{"the largest time", three, threeInfo, put(offTime, 8, math.MaxInt64), func(i *fsinfo.Info) { i.Time = math.MaxInt64 }},
		{"change 1", three, threeInfo, put(offChange, 8, 1), func(i *fsinfo.Info) { i.Change = 1 }},
		{"change 2^63 - 1", three, threeInfo, put(offChange, 8, math.MaxInt64), func(i *fsinfo.Info) { i.Change = math.MaxInt64 }},
		{"window 3600", three, threeInfo, put(offWindow, 4, 3600), func(i *fsinfo.Info) { i.Window = 3600 }},
		{"window 2^32 - 1", three, threeInfo, put(offWindow, 4, math.MaxUint32), func(i *fsinfo.Info) { i.Window = math.MaxUint32 }},
		{"keep 1 and no root", none, noneInfo, put(offKeep, 1, 1), func(i *fsinfo.Info) { i.Keep = 1 }},
		{"keep 3 and three roots", three, threeInfo, put(offKeep, 1, 3), func(i *fsinfo.Info) { i.Keep = 3 }},
		{"keep 64", three, threeInfo, put(offKeep, 1, 64), func(i *fsinfo.Info) { i.Keep = 64 }},
		{"no label", three, threeInfo, label(""), func(i *fsinfo.Info) { i.Label = "" }},
		{"a label of 64 bytes 0x20", three, threeInfo, label(spaces), func(i *fsinfo.Info) { i.Label = spaces }},
		{"a label of 64 bytes 0x7e", three, threeInfo, label(tildes), func(i *fsinfo.Info) { i.Label = tildes }},
		{"a writer whose first byte alone is not zero", three, threeInfo,
			func(p []byte) { copy(p[offWriter:], firstOnly[:]) }, func(i *fsinfo.Info) { i.Writer = firstOnly }},
		{"a writer whose last byte alone is not zero", three, threeInfo,
			func(p []byte) { copy(p[offWriter:], lastOnly[:]) }, func(i *fsinfo.Info) { i.Writer = lastOnly }},
		{"an attempt whose first byte alone is not zero", three, threeInfo,
			func(p []byte) { copy(p[offAttempt:], firstOnly[:]) }, func(i *fsinfo.Info) { i.Attempt = firstOnly }},
		{"an attempt whose last byte alone is not zero", three, threeInfo,
			func(p []byte) { copy(p[offAttempt:], lastOnly[:]) }, func(i *fsinfo.Info) { i.Attempt = lastOnly }},
		{"another active root", three, threeInfo, put(offActive+recBytes, 8, 77), func(i *fsinfo.Info) { i.Active = fileRecord(77) }},
		{"a reference of 256 bytes 0xff", three, threeInfo, fill(offSnapshots, 256, 0xff), func(i *fsinfo.Info) {
			for at := range i.Snapshots {
				i.Snapshots[at] = 0xff
			}
		}},
		{"a reference whose first and last bytes differ", three, threeInfo, func(p []byte) {
			p[offSnapshots], p[offSnapshots+255] = 1, 2
		}, func(i *fsinfo.Info) { i.Snapshots[0], i.Snapshots[255] = 1, 2 }},
		{"a retained root of a negative time", three, threeInfo, put(rootAt(1)+8, 8, 1<<63), func(i *fsinfo.Info) {
			i.Retained[1].Time = math.MinInt64
		}},
		{"a retained root that is later than the attempt", three, threeInfo, put(rootAt(0)+8, 8, math.MaxInt64), func(i *fsinfo.Info) {
			i.Retained[0].Time = math.MaxInt64
		}},
	} {
		p := with(tc.base, tc.edit)
		want := cloneInfo(tc.info)
		tc.change(want)
		wantDecode(t, tc.what, p, want)
		wantEncode(t, tc.what, want, p)
	}

	for _, tc := range []struct {
		what   string
		epoch  uint64
		epochs []uint64
		keep   int
	}{
		{"no retained root", 9, nil, 16},
		{"a root directly below the epoch", 9, []uint64{8}, 16},
		{"the two highest epochs", maxEpoch, []uint64{maxEpoch - 1}, 16},
		{"neighbours and gaps", 9, []uint64{7, 6, 1}, 16},
		{"16 roots", 100, descending(50, 16), 16},
		{"64 roots", 100, descending(99, 64), 64},
	} {
		p := with(aPayload(tc.epoch, tc.epochs...), put(offKeep, 1, uint64(tc.keep)))
		want := anInfo(tc.epoch, tc.epochs...)
		want.Keep = tc.keep
		if size := 644 + 272*len(tc.epochs); len(p) != size {
			t.Fatalf("%s: the payload of this test has %d bytes, want %d", tc.what, len(p), size)
		}
		wantDecode(t, tc.what, p, want)
		wantEncode(t, tc.what, want, p)
	}
}

// faultCase is a sound payload of level 1 with one fault. Each fault is damage at
// every level, since every field keeps its bounds (ADR 0067 §4).
type faultCase struct {
	what    string
	payload []byte
}

func faultCases() []faultCase {
	none, three := aPayload(9), aPayload(9, 8, 6, 2)
	at := func(i int) int { return rootAt(i) + rootRecord }
	many := func(keep uint64, n int) []byte {
		return with(aPayload(100, descending(99, n)...), put(offKeep, 1, keep))
	}
	cases := []faultCase{
		{"epoch 0", with(none, put(offEpoch, 8, 0))},
		{"epoch 2^63", with(none, put(offEpoch, 8, 1<<63))},
		{"epoch 2^64 - 1", with(three, put(offEpoch, 8, math.MaxUint64))},
		{"change 0", with(three, put(offChange, 8, 0))},
		{"change 2^63", with(three, put(offChange, 8, 1<<63))},
		{"change 2^64 - 1", with(three, put(offChange, 8, math.MaxUint64))},
		{"window 0", with(three, put(offWindow, 4, 0))},
		{"window 3599", with(three, put(offWindow, 4, 3599))},
		{"keep 0", with(none, put(offKeep, 1, 0))},
		{"keep 65", with(three, put(offKeep, 1, 65))},
		{"keep 255", with(three, put(offKeep, 1, 255))},
		{"three roots and keep 2", with(three, put(offKeep, 1, 2))},
		{"17 roots and keep 16", many(16, 17)},
		{"65 roots and keep 64", many(64, 65)},
		{"65 roots and keep 65", many(65, 65)},
		{"labelLen 65", with(three, fill(offLabel, 64, 'a'), put(offLabelLen, 1, 65))},
		{"labelLen 255", with(three, fill(offLabel, 64, 'a'), put(offLabelLen, 1, 255))},
		{"labelLen above the label", with(three, put(offLabelLen, 1, 7))},
		{"labelLen below the label", with(three, put(offLabelLen, 1, 5))},
		{"a zero writer", with(three, fill(offWriter, 16, 0))},
		{"a zero attempt", with(three, fill(offAttempt, 16, 0))},

		{"an active root of zeros", with(three, fill(offActive, 256, 0))},
		{"an active root of type 1", with(three, put(offActive+recType, 2, 1))},
		{"an active root of size 0", with(three, put(offActive+recSize, 8, 0))},
		{"an active root of 0 inodes", with(three, put(offActive+recInodes, 8, 0))},
		{"an active root of 2^63 bytes", with(three, put(offActive+recBytes, 8, 1<<63))},
		{"an active root with bit 11 of the flags", with(three, put(offActive+recVersion, 1, 0x08))},

		{"a retained root of the epoch of the fsinfo", with(three, put(rootAt(0), 8, 9))},
		{"a retained root above the epoch of the fsinfo", with(three, put(rootAt(0), 8, 10))},
		{"a retained root of epoch 2^64 - 1", with(three, put(rootAt(0), 8, math.MaxUint64))},
		{"roots 0 and 1 of one epoch", with(three, put(rootAt(1), 8, 8))},
		{"roots 1 and 2 of one epoch", with(three, put(rootAt(2), 8, 6))},
		{"root 1 newer than root 0", with(aPayload(9, 5, 6, 2))},
		{"root 2 newer than root 1", with(three, put(rootAt(2), 8, 7))},
		{"root 2 newer than root 0", with(aPayload(20, 8, 6, 9))},
		{"the last of three roots of epoch 0", with(three, put(rootAt(2), 8, 0))},
		{"the only root of epoch 0", aPayload(9, 0)},

		{"one byte short", three[:len(three)-1]},
		{"one root short", three[:rootAt(2)]},
		{"no root of three", three[:offRoots]},
		{"retained one too high", with(three, put(offRetained, 1, 4))},
		{"retained 64 and three roots", with(three, put(offKeep, 1, 64), put(offRetained, 1, 64))},
		{"retained 255 and three roots", with(three, put(offKeep, 1, 255), put(offRetained, 1, 255))},
	}
	for i := range 3 {
		cases = append(cases,
			faultCase{fmt.Sprintf("retained root %d of zeros", i), with(three, fill(at(i), 256, 0))},
			faultCase{fmt.Sprintf("retained root %d of type 1", i), with(three, put(at(i)+recType, 2, 1))},
			faultCase{fmt.Sprintf("retained root %d of 0 inodes", i), with(three, put(at(i)+recInodes, 8, 0))},
		)
	}
	return cases
}

// TestDecodeRules covers test 6 of ADR 0067 §13, and of test 8 that every other rule
// holds at a higher level.
func TestDecodeRules(t *testing.T) {
	for _, base := range [][]byte{aPayload(9), aPayload(9, 8, 6, 2)} {
		if _, err := fsinfo.Decode(base); err != nil {
			t.Fatalf("Decode of the payload without a fault = %v, want nil (ADR 0067 §4)", err)
		}
	}
	for _, tc := range faultCases() {
		wantDamaged(t, tc.what, tc.payload)
		for _, level := range []uint32{2, math.MaxUint32} {
			wantDamaged(t, fmt.Sprintf("%s, at level %d", tc.what, level), atLevel(tc.payload, level, nil))
		}
	}
}

// TestDecodeLabelBytes covers test 6 of ADR 0067 §13 for each value of a byte of the
// label, and for each byte after it.
func TestDecodeLabelBytes(t *testing.T) {
	base, info := aPayload(9, 8), anInfo(9, 8)
	for v := range 256 {
		for _, s := range []string{string([]byte{byte(v)}), "ab" + string([]byte{byte(v)}) + "c"} {
			what := fmt.Sprintf("the label %q", s)
			p := with(base, label(s))
			if v < 0x20 || v > 0x7e {
				wantDamaged(t, what, p)
				continue
			}
			want := cloneInfo(info)
			want.Label = s
			wantDecode(t, what, p, want)
		}
	}
	for at := len(info.Label); at < 64; at++ {
		wantDamaged(t, fmt.Sprintf("byte %d of the label is 'a', after its end", at), with(base, put(offLabel+at, 1, 'a')))
	}
}

// TestDecodeLengths covers test 6 of ADR 0067 §13: every length below that of a
// payload with one root is refused at each level, and at level 1 also a longer one.
func TestDecodeLengths(t *testing.T) {
	one := aPayload(9, 8)
	higher := atLevel(one, 2, nil)
	for n := range one {
		wantDamaged(t, fmt.Sprintf("the first %d of %d bytes", n, len(one)), one[:n:n])
		wantDamaged(t, fmt.Sprintf("the first %d of %d bytes at level 2", n, len(one)), higher[:n:n])
	}
	wantDamaged(t, "no payload", nil)
	for _, base := range [][]byte{aPayload(9), one} {
		for _, extra := range [][]byte{{0}, {1}, make([]byte, rootSize), one[offRoots:]} {
			what := fmt.Sprintf("%d bytes with %d added at level 1", len(base), len(extra))
			wantDamaged(t, what, append(bytes.Clone(base), extra...))
		}
	}
}

// TestDecodeReservedByte covers tests 6 and 8 of ADR 0067 §13 for the byte reservation of a
// payload that has nothing after its retained roots. At level 1 only 0 is sound: 1 lacks
// its 24 bytes, and no other value is known. At a higher level the byte is not judged.
func TestDecodeReservedByte(t *testing.T) {
	base, want := aPayload(9, 8), anInfo(9, 8)
	want.Level = 2
	for v := range 256 {
		p := with(base, put(offReserved, 1, uint64(v)))
		if v != 0 {
			wantDamaged(t, fmt.Sprintf("the byte reservation %#02x at level 1", v), p)
		}
		wantDecode(t, fmt.Sprintf("the byte reservation %#02x at level 2", v), atLevel(p, 2, nil), want)
	}
}

// TestDecodeAddedBytes covers test 8 of ADR 0067 §13: 0 to 1,000 bytes after the last
// retained root of a higher level are not judged, and Decode says nothing of them.
func TestDecodeAddedBytes(t *testing.T) {
	rng := rand.New(rand.NewPCG(67, 8))
	extra := randomBytes(rng, 1000)
	for _, tc := range []struct {
		base []byte
		want *fsinfo.Info
	}{
		{aPayload(9), anInfo(9)},
		{aPayload(9, 8, 6), anInfo(9, 8, 6)},
	} {
		for _, level := range []uint32{2, math.MaxUint32} {
			tc.want.Level = level
			for n := range len(extra) + 1 {
				wantDecode(t, fmt.Sprintf("%d added bytes at level %d", n, level), atLevel(tc.base, level, extra[:n]), tc.want)
				if t.Failed() {
					return
				}
			}
		}
	}
}

// newer is the edits that make the record at off one of this version. If garbage is
// not nil, it takes all other bits of the record from there.
func newer(off int, version uint8, garbage []byte) edit {
	return func(p []byte) {
		if garbage != nil {
			copy(p[off:off+256], garbage)
		}
		p[off+recVersion] = p[off+recVersion]&0x0f | version<<4
	}
}

// TestDecodeNewerRecords covers test 8 of ADR 0067 §13. A newer record of a higher
// level is accepted, whatever else it holds, and is known only by its version. At
// level 1 it gives its *VersionError.
func TestDecodeNewerRecords(t *testing.T) {
	rng := rand.New(rand.NewPCG(67, 9))
	base := aPayload(9, 8, 6, 2)
	for version := uint8(1); version <= 15; version++ {
		for _, garbage := range [][]byte{nil, randomBytes(rng, 256)} {
			what := fmt.Sprintf("version %d, with other bytes: %v", version, garbage != nil)

			p := with(base, newer(offActive, version, garbage))
			want := anInfo(9, 8, 6, 2)
			want.Level = 2
			want.Active, want.ActiveVersion = inode.FileRecord{}, version
			wantNewer(t, "the active root of "+what, p, version)
			wantDecode(t, "the active root at level 2 of "+what, atLevel(p, 2, nil), want)

			for i := range 3 {
				p := with(base, newer(rootAt(i)+rootRecord, version, garbage))
				want := anInfo(9, 8, 6, 2)
				want.Level = 2
				want.Retained[i].File, want.Retained[i].Version = inode.FileRecord{}, version
				wantNewer(t, fmt.Sprintf("retained root %d of %s", i, what), p, version)
				wantDecode(t, fmt.Sprintf("retained root %d at level 2 of %s", i, what), atLevel(p, 2, nil), want)
			}
		}
	}
}

// TestDecodeEverythingNewer covers test 8 of ADR 0067 §13 for all that is new at once,
// and one other fault beside it.
func TestDecodeEverythingNewer(t *testing.T) {
	p := with(aPayload(9, 8, 6), put(offReserved, 1, 0xff),
		newer(offActive, 3, nil), newer(rootAt(0)+rootRecord, 15, nil), newer(rootAt(1)+rootRecord, 1, nil))
	p = atLevel(p, 7, []byte{1, 2, 3})
	want := anInfo(9, 8, 6)
	want.Level = 7
	want.Active, want.ActiveVersion = inode.FileRecord{}, 3
	want.Retained[0].File, want.Retained[0].Version = inode.FileRecord{}, 15
	want.Retained[1].File, want.Retained[1].Version = inode.FileRecord{}, 1
	wantDecode(t, "all that a higher level may have", p, want)

	for _, tc := range []struct {
		what string
		edit edit
	}{
		{"window 3599", put(offWindow, 4, 3599)},
		{"a zero attempt", fill(offAttempt, 16, 0)},
		{"two roots of one epoch", put(rootAt(1), 8, 8)},
		{"a damaged retained root", fill(rootAt(1)+rootRecord, 256, 0)},
		{"a damaged active root", fill(offActive, 256, 0)},
	} {
		wantDamaged(t, tc.what+", beside all that a higher level may have", with(p, tc.edit))
	}
}

// TestDecodeRecordErrors covers the errors for a record in ADR 0067 §12: they name the
// root, and hold the error of the record and its text.
func TestDecodeRecordErrors(t *testing.T) {
	base := aPayload(9, 8, 6, 2)
	for _, tc := range []struct {
		off              int
		damaged, version string // the text before that of the record's own error
	}{
		{offActive, "the payload of fsinfo is damaged: the active root: ", ""},
		{rootAt(0) + rootRecord, "the payload of fsinfo is damaged: the retained root of epoch 8: ", "the retained root of epoch 8: "},
		{rootAt(1) + rootRecord, "the payload of fsinfo is damaged: the retained root of epoch 6: ", "the retained root of epoch 6: "},
		{rootAt(2) + rootRecord, "the payload of fsinfo is damaged: the retained root of epoch 2: ", "the retained root of epoch 2: "},
	} {
		zeros := with(base, fill(tc.off, 256, 0))
		for _, level := range []uint32{1, 2} {
			what := fmt.Sprintf("a record of zeros at %d, at level %d", tc.off, level)
			err := wantDamaged(t, what, atLevel(zeros, level, nil))
			if !errors.Is(err, inode.ErrDamaged) {
				t.Errorf("%s: the error %v does not match inode.ErrDamaged (ADR 0067 §12)", what, err)
			}
			var re *inode.RecordError
			if !errors.As(err, &re) {
				t.Errorf("%s: Decode = %v, want an error that holds an *inode.RecordError (ADR 0067 §12)", what, err)
				continue
			}
			if re.Rule != inode.RuleFileType {
				t.Errorf("%s: the *RecordError has rule %v, want %v (ADR 0065 §3)", what, re.Rule, inode.RuleFileType)
			}
			if got, want := err.Error(), tc.damaged+re.Error(); got != want {
				t.Errorf("%s: the text is\n%q, want\n%q (ADR 0067 §12)", what, got, want)
			}
		}

		what := fmt.Sprintf("a newer record at %d", tc.off)
		err := wantNewer(t, what, with(base, newer(tc.off, 1, nil)), 1)
		var ve *inode.VersionError
		if !errors.As(err, &ve) {
			continue // wantNewer has reported it
		}
		if got, want := err.Error(), tc.version+ve.Error(); got != want {
			t.Errorf("%s: the text is\n%q, want\n%q (ADR 0067 §12)", what, got, want)
		}
	}
}

// TestDecodeOrder covers the steps under "How it is decoded" in ADR 0067 §4: the
// length, then the fields, then active, then the retained roots, and of one root its
// epoch before its record. The type of the error shows which fault came first.
func TestDecodeOrder(t *testing.T) {
	base := aPayload(9, 8, 6)
	active := newer(offActive, 1, nil)
	root0, root1 := newer(rootAt(0)+rootRecord, 2, nil), newer(rootAt(1)+rootRecord, 3, nil)
	noRecord0, noRecord1 := fill(rootAt(0)+rootRecord, 256, 0), fill(rootAt(1)+rootRecord, 256, 0)

	wantDamaged(t, "an added byte and a newer active root", append(with(base, active), 0))
	wantDamaged(t, "a zero writer and a newer active root", with(base, active, fill(offWriter, 16, 0)))
	wantNewer(t, "a newer active root and a damaged retained one", with(base, active, noRecord0), 1)
	wantNewer(t, "a newer active root and a newer retained one", with(base, active, root0), 1)
	wantDamaged(t, "a damaged active root and a newer retained one", with(base, fill(offActive, 256, 0), root0))
	wantNewer(t, "a newer root 0 and a damaged root 1", with(base, root0, noRecord1), 2)
	wantNewer(t, "a newer root 0 and a newer root 1", with(base, root0, root1), 2)
	wantDamaged(t, "a damaged root 0 and a newer root 1", with(base, noRecord0, root1))

	epoch0, epoch1 := put(rootAt(0), 8, 9), put(rootAt(1), 8, 8)
	wantDamaged(t, "a wrong epoch and a newer record in root 0", with(base, epoch0, root0))
	wantDamaged(t, "a wrong epoch and a newer record in root 1", with(base, epoch1, root1))
	wantNewer(t, "a newer record in root 0 and a wrong epoch in root 1", with(base, root0, epoch1), 2)
	err := wantDamaged(t, "a wrong epoch and a damaged record in root 0", with(base, epoch0, noRecord0))
	var re *inode.RecordError
	if errors.As(err, &re) {
		t.Errorf("a wrong epoch and a damaged record in root 0: Decode = %v, want the error for the epoch (ADR 0067 §4)", err)
	}
}

// TestDecodeFieldOrder covers "The fields in their order" and "The first fault is the
// one in the error" of ADR 0067 §4, for the faults outside a record at level 1. The ADR
// pins no more of these texts than that they name the fault. So each must have the name
// of its field, and a payload with two faults must give the text of the first alone.
func TestDecodeFieldOrder(t *testing.T) {
	base, roots := aPayload(9), aPayload(9, 8, 6)[offRoots:]
	set := func(edits ...edit) func(p []byte) []byte {
		return func(p []byte) []byte { return with(p, edits...) }
	}
	// The steps are in the order of §4. before names the later steps that each is
	// paired with: its neighbour, but for keep and retained. The rule of retained
	// compares it with keep, so a fault in keep changes the text of a fault in
	// retained. These two are not paired with each other. Each is paired with the
	// step before both and the step after both.
	steps := []struct {
		step   string
		name   string // what the text must have
		fault  func(p []byte) []byte
		before []string
	}{
		{"length", "bytes", func(p []byte) []byte { return append(bytes.Clone(p), 0) }, []string{"epoch"}},
		{"epoch", "epoch", set(put(offEpoch, 8, 0)), []string{"change"}},
		{"change", "change", set(put(offChange, 8, 0)), []string{"window"}},
		{"window", "window", set(put(offWindow, 4, 3599)), []string{"keep", "retained"}},
		{"keep", "keep", set(put(offKeep, 1, 0)), []string{"labelLen"}},
		{"retained", "retained", func(p []byte) []byte {
			return append(with(p, put(offKeep, 1, 1), put(offRetained, 1, 2)), roots...)
		}, []string{"labelLen"}},
		{"labelLen", "label", set(fill(offLabel, 64, 'a'), put(offLabelLen, 1, 65)), []string{"reserved"}},
		// With 1 the length would be the first fault. The field is "reservation" in §4, and
		// "reserved" was its name before. The ADR does not pin the word of the text.
		{"reserved", "reserv", set(put(offReserved, 1, 2)), []string{"writer"}},
		{"writer", "writer", set(fill(offWriter, 16, 0)), []string{"attempt"}},
		{"attempt", "attempt", set(fill(offAttempt, 16, 0)), []string{"label"}},
		{"label", "label", set(put(offLabel, 1, 0x1f)), nil},
	}

	index := make(map[string]int)
	alone := make([]string, len(steps))
	seen := make(map[string]string)
	for i, s := range steps {
		index[s.step] = i
		err := wantDamaged(t, "a fault in "+s.step, s.fault(base))
		if err == nil {
			continue // wantDamaged has reported it
		}
		alone[i] = err.Error()
		if !strings.Contains(alone[i], s.name) {
			t.Errorf("a fault in %s: the text %q does not have %q, want the fault that it is (ADR 0067 §4)", s.step, alone[i], s.name)
		}
		if other, ok := seen[alone[i]]; ok {
			t.Errorf("faults in %s and in %s give one text, %q, want the fault that it is (ADR 0067 §4)", other, s.step, alone[i])
		}
		seen[alone[i]] = s.step
	}
	for i, s := range steps {
		for _, later := range s.before {
			at, ok := index[later]
			if !ok || at <= i {
				t.Fatalf("this test pairs %s with %q, which is no later step", s.step, later)
			}
			what := fmt.Sprintf("faults in %s and in %s", s.step, later)
			err := wantDamaged(t, what, s.fault(steps[at].fault(base)))
			if err != nil && err.Error() != alone[i] {
				t.Errorf("%s: the text is\n%q, want that of the first alone\n%q (ADR 0067 §4)", what, err, alone[i])
			}
		}
	}
}

// TestPayloadLevel covers test 7 of ADR 0067 §13.
func TestPayloadLevel(t *testing.T) {
	rng := rand.New(rand.NewPCG(67, 7))
	for _, level := range []uint32{1, 2, 0x01020304, math.MaxUint32} {
		for _, n := range []int{0, 1, 31, 640, 5000} {
			p := append(make([]byte, 4), randomBytes(rng, n)...)
			put(offLevel, 4, uint64(level))(p)
			if got, err := fsinfo.PayloadLevel(p); got != level || err != nil {
				t.Errorf("PayloadLevel of level %d and %d random bytes = %d, %v, want the level and nil (ADR 0067 §12)", level, n, got, err)
			}
		}
	}
	damaged := func(what string, p []byte) {
		t.Helper()
		if level, err := fsinfo.PayloadLevel(p); level != 0 || !errors.Is(err, fsinfo.ErrDamaged) {
			t.Errorf("%s: PayloadLevel = %d, %v, want 0 and an error that matches ErrDamaged (ADR 0067 §12)", what, level, err)
		}
		wantDamaged(t, what, p)
	}
	for n := range 4 {
		damaged(fmt.Sprintf("%d bytes", n), []byte{1, 1, 1}[:n])
	}
	damaged("nil", nil)
	damaged("level 0 and nothing else", make([]byte, 4))
	damaged("level 0 and random bytes", append(make([]byte, 4), randomBytes(rng, 640)...))
	damaged("a sound payload with level 0", with(aPayload(9, 8), put(offLevel, 4, 0)))
}
