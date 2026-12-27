package fsinfo_test

// Tests 8 and 49 to 51 of ADR 0067 §13: the reservation of a write cache (§4), what Encode,
// Next and First do with one (§12), and the two texts (§7, §9). The vector V7 is in
// vectors_test.go.

import (
	"bytes"
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"strata/internal/fsinfo"
)

// reservationRaw is the 24 bytes of a reservation.
func reservationRaw(x fsinfo.ID, since int64) []byte {
	raw := make([]byte, 24)
	copy(raw, x[:])
	put(16, 8, uint64(since))(raw)
	return raw
}

// reservedWith is a copy of base with 1 in the byte reservation, and with these bytes after
// the last retained root.
func reservedWith(base, added []byte) []byte {
	return append(with(base, put(offReserved, 1, 1)), added...)
}

// TestReservationLengths covers test 49 of ADR 0067 §13: at level 1 the byte 1 has exactly 24
// bytes, the byte 0 has none, and no other value is sound.
func TestReservationLengths(t *testing.T) {
	long := append(reservationRaw(id(0xc0), 2), 1, 2, 3, 4, 5, 6, 7, 8)
	for _, epochs := range [][]uint64{nil, {8, 6}} {
		base := aPayload(9, epochs...)
		for n := range len(long) + 1 {
			what := fmt.Sprintf("%d retained roots and %d added bytes", len(epochs), n)
			reserved := reservedWith(base, long[:n])
			if n == 24 {
				want := anInfo(9, epochs...)
				want.Reservation = fsinfo.Reservation{ID: id(0xc0), Since: 2}
				wantDecode(t, what+", with the byte 1", reserved, want)
				wantEncode(t, what+", with the byte 1", want, reserved)
			} else {
				wantDamaged(t, what+", with the byte 1", reserved)
			}
			if n > 0 {
				wantDamaged(t, what+", with the byte 0", append(bytes.Clone(base), long[:n]...))
			}
		}
		for v := 2; v < 256; v++ {
			p := with(base, put(offReserved, 1, uint64(v)))
			what := fmt.Sprintf("%d retained roots and the byte %#02x", len(epochs), v)
			wantDamaged(t, what, p)
			wantDamaged(t, what+", with 24 added bytes", append(p, long[:24]...))
		}
	}
}

// TestReservationValues covers test 49 of ADR 0067 §13 for the id and since, both ways.
func TestReservationValues(t *testing.T) {
	var firstOnly, lastOnly fsinfo.ID
	firstOnly[0], lastOnly[15] = 1, 1
	base := aPayload(9, 8)
	for _, since := range []int64{math.MinInt64, -1, 0, 1, math.MaxInt64} {
		for _, x := range []fsinfo.ID{id(0xc0), firstOnly, lastOnly} {
			what := fmt.Sprintf("a reservation with the id %x and since %d", x, since)
			p := reservedWith(base, reservationRaw(x, since))
			want := anInfo(9, 8)
			want.Reservation = fsinfo.Reservation{ID: x, Since: since}
			wantDecode(t, what, p, want)
			wantEncode(t, what, want, p)
		}
		wantDamaged(t, fmt.Sprintf("a zero id and since %d", since), reservedWith(base, reservationRaw(fsinfo.ID{}, since)))
	}
}

// TestReservationBesideTheMostRoots covers test 49 of ADR 0067 §13: the largest payload of
// level 1 has 18,076 bytes, both ways.
func TestReservationBesideTheMostRoots(t *testing.T) {
	epochs := descending(99, 64)
	p := reservedWith(with(aPayload(100, epochs...), put(offKeep, 1, 64)), reservationRaw(id(0xc0), 2))
	if len(p) != 18_076 {
		t.Fatalf("the payload of this test has %d bytes, want 18076 (ADR 0067 §4)", len(p))
	}
	want := anInfo(100, epochs...)
	want.Keep = 64
	want.Reservation = fsinfo.Reservation{ID: id(0xc0), Since: 2}
	wantDecode(t, "64 retained roots and a reservation", p, want)
	wantEncode(t, "64 retained roots and a reservation", want, p)
}

// TestReservationOrder covers "How it is decoded" of ADR 0067 §4 for a reservation: the
// length is judged first, and the id last. The error for the first fault is the same with
// and without the second.
func TestReservationOrder(t *testing.T) {
	base := aPayload(9, 8, 6)
	sound := reservedWith(base, reservationRaw(id(0xc0), 2))
	noID := reservedWith(base, reservationRaw(fsinfo.ID{}, 2))
	short := reservedWith(base, nil)
	wantFirst := func(what string, both, first []byte) {
		t.Helper()
		got, want := wantDamaged(t, what, both), wantDamaged(t, what+": the first alone", first)
		if got != nil && want != nil && got.Error() != want.Error() {
			t.Errorf("%s: the text is\n%q, want that of the first alone\n%q (ADR 0067 §4)", what, got, want)
		}
	}

	last := wantDamaged(t, "a zero id", noID)
	for _, tc := range []struct {
		what string
		edit edit
	}{
		{"window 3599", put(offWindow, 4, 3599)},
		{"a zero writer", fill(offWriter, 16, 0)},
		{"a damaged active root", fill(offActive, 256, 0)},
		{"a wrong epoch in the last retained root", put(rootAt(1), 8, 8)},
		{"a damaged last retained root", fill(rootAt(1)+rootRecord, 256, 0)},
	} {
		wantFirst(tc.what+" and a zero id", with(noID, tc.edit), with(sound, tc.edit))
		if err := wantDamaged(t, tc.what, with(sound, tc.edit)); err != nil && last != nil && err.Error() == last.Error() {
			t.Errorf("%s and a zero id give one text, %q, want the fault that it is (ADR 0067 §4)", tc.what, err)
		}
	}
	wantNewer(t, "a newer active root and a zero id", with(noID, newer(offActive, 1, nil)), 1)
	wantNewer(t, "a newer last retained root and a zero id", with(noID, newer(rootAt(1)+rootRecord, 3, nil)), 3)

	wantFirst("no bytes of the reservation, and epoch 0", with(short, put(offEpoch, 8, 0)), short)
	wantFirst("no bytes of the reservation, and a newer active root", with(short, newer(offActive, 1, nil)), short)
	other := with(base, put(offReserved, 1, 2))
	wantFirst("the byte 2 and a newer active root", with(other, newer(offActive, 1, nil)), other)
}

// TestReservationAboveTheKnownLevel covers test 8 of ADR 0067 §13: neither the byte nor the
// added bytes are judged there, and the Reservation is zero. The added bytes begin with what
// is a reservation at level 1. Every value has some lengths, and some values have every
// length: all pairs would take seconds under the race detector.
func TestReservationAboveTheKnownLevel(t *testing.T) {
	added := append(reservationRaw(id(0xc0), 2), randomBytes(rand.New(rand.NewPCG(67, 49)), 976)...)
	base, want := aPayload(9, 8), anInfo(9, 8)
	check := func(level uint32, v int, added []byte) {
		t.Helper()
		want.Level = level
		p := atLevel(with(base, put(offReserved, 1, uint64(v))), level, added)
		wantDecode(t, fmt.Sprintf("the byte %#02x and %d added bytes at level %d", v, len(added), level), p, want)
	}
	for v := range 256 {
		for _, n := range []int{0, 1, 23, 24, 25, 1000} {
			check(2, v, added[:n])
		}
		check(math.MaxUint32, v, added[:24])
	}
	for _, v := range []int{1, 2, 0xff} {
		for n := range len(added) + 1 {
			check(2, v, added[:n])
			if t.Failed() {
				return
			}
		}
	}
	check(2, 1, make([]byte, 24))
}

// TestEncodeRefusesASinceWithoutAnID covers test 50 of ADR 0067 §13.
func TestEncodeRefusesASinceWithoutAnID(t *testing.T) {
	for _, since := range []int64{math.MinInt64, -1, 1, math.MaxInt64} {
		i := anInfo(9, 8)
		i.Reservation.Since = since
		wantEncodeInvalid(t, fmt.Sprintf("a zero id and since %d", since), i)
	}
	i := anInfo(9, 8)
	i.Level = 2
	i.Reservation = fsinfo.Reservation{ID: id(0xc0), Since: 2}
	wantEncodeInvalid(t, "a reservation at level 2", i)
}

// TestNextRefusesAReservation covers test 50 of ADR 0067 §13. The base stays as it is.
func TestNextRefusesAReservation(t *testing.T) {
	for _, since := range []int64{math.MinInt64, 0, 2, math.MaxInt64} {
		what := fmt.Sprintf("a base with a reservation since %d", since)
		base := anInfo(9, 8, 6)
		base.Reservation = fsinfo.Reservation{ID: id(0xc0), Since: since}
		before := cloneInfo(base)
		wantNextInvalid(t, what, base, aPoint(9))
		wantInfo(t, what+": the base after Next", base, before)
		wantEncode(t, what+": after Next", base, reservedWith(aPayload(9, 8, 6), reservationRaw(id(0xc0), since)))
	}
}

// TestNoReservationIsMade covers test 50 of ADR 0067 §13: neither First nor Next makes one.
func TestNoReservationIsMade(t *testing.T) {
	first := mustFirst(t, "a new filesystem", aPoint(0))
	next := mustNext(t, "the first point", first, aPoint(1))
	for _, i := range []*fsinfo.Info{first, next} {
		if i.Reservation != (fsinfo.Reservation{}) {
			t.Errorf("epoch %d has the reservation %+v, want none (ADR 0067 §4, §12)", i.Epoch, i.Reservation)
		}
	}
}

// TestReservationTexts covers test 51 of ADR 0067 §13. The local time of this test is not
// UTC, so that a local time in a text would show.
func TestReservationTexts(t *testing.T) {
	local := time.Local
	t.Cleanup(func() { time.Local = local })
	time.Local = time.FixedZone("test", 3*60*60)

	at := func(year int, month time.Month, day, hour, minute, second, nanosecond int) int64 {
		return time.Date(year, month, day, hour, minute, second, nanosecond, time.UTC).UnixNano()
	}
	ten, eleven := at(2026, 12, 25, 10, 0, 0, 0), at(2026, 12, 25, 11, 0, 0, 0)
	const tenText, elevenText = "2026-12-25T10:00:00Z", "2026-12-25T11:00:00Z"
	for _, tc := range []struct {
		what        string
		label       string
		since, last int64

		// What the texts must have for these three.
		quoted, sinceText, lastText string
	}{
		{"the values of §7", "host/1", ten, eleven, `"host/1"`, tenText, elevenText},
		{"an empty label", "", ten, eleven, `""`, tenText, elevenText},
		{"a label with a quote and a backslash", `a"b\c`, ten, eleven, `"a\"b\\c"`, tenText, elevenText},
		{"a label that is not ASCII", "h\u00f6st\n", ten, eleven, `"h\u00f6st\n"`, tenText, elevenText},
		{"fractions of a second", "host/1", ten + 1, eleven + 999_999_999, `"host/1"`, tenText, elevenText},
		{"times before 1970", "host/1", at(1960, 2, 29, 1, 2, 3, 4), -1, `"host/1"`, "1960-02-29T01:02:03Z", "1969-12-31T23:59:59Z"},
		{"the time 0", "host/1", 0, 0, `"host/1"`, "1970-01-01T00:00:00Z", "1970-01-01T00:00:00Z"},
		{"the least and the largest time", "host/1", math.MinInt64, math.MaxInt64, `"host/1"`, "1677-09-21T00:12:43Z", "2262-04-11T23:47:16Z"},
	} {
		start := "the filesystem is reserved by the write cache of " + tc.quoted + " since " + tc.sinceText +
			", and its last upload was at " + tc.lastText + "; "
		refusal := start + "this release of strata cannot write to it; unmount it there, or mount it here with --read-only; if that machine is gone for good, a release of strata with the write cache can remove the reservation"
		warning := start + "newer changes can be in that cache, and this mount does not show them"
		var err error = &fsinfo.ReservedError{Label: tc.label, Since: tc.since, Time: tc.last}
		if got := err.Error(); got != refusal {
			t.Errorf("%s: the text of ReservedError is\n%q, want\n%q (ADR 0067 §7)", tc.what, got, refusal)
		}
		if got := fsinfo.ReservedWarning(tc.label, tc.since, tc.last); got != warning {
			t.Errorf("%s: ReservedWarning is\n%q, want\n%q (ADR 0067 §9)", tc.what, got, warning)
		}
	}
}
