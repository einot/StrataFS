package volume_test

// Tests 52 and 53 of ADR 0067 §13: an fsinfo with the reservation of a write cache. A
// writable Open refuses it (§7), a read-only mount warns once (§9), and a writable mount
// that runs takes it for another writer (§8).

import (
	"errors"
	"testing"
	"time"

	"strata/internal/fsinfo"
	"strata/internal/volume"
)

// reservedLabel is the holder of every reservation here. It is not the label of a mount.
const reservedLabel = "cache-host/7"

// The since and the time of every fsinfo with a reservation here. The clock of a mount shows
// another time.
var (
	reservedSince = time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC).UnixNano()
	reservedLast  = time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC).UnixNano()
)

const reservedRefusal = `the filesystem is reserved by the write cache of "cache-host/7" since 2026-12-25T10:00:00Z, and its last upload was at 2026-12-25T11:00:00Z; this release of strata cannot write to it; unmount it there, or mount it here with --read-only; if that machine is gone for good, a release of strata with the write cache can remove the reservation`

const reservedWarning = `the filesystem is reserved by the write cache of "cache-host/7" since 2026-12-25T10:00:00Z, and its last upload was at 2026-12-25T11:00:00Z; newer changes can be in that cache, and this mount does not show them`

// withReservation is a copy of i with a new reservation, which no code of v0.3 makes. No
// record of the log may hold its id (ADR 0067 §9).
func (f *filesystem) withReservation(i *fsinfo.Info) *fsinfo.Info {
	i = cloneInfo(i)
	i.Label = reservedLabel
	i.Time = reservedLast
	i.Reservation = fsinfo.Reservation{ID: fsinfo.NewID(), Since: reservedSince}
	f.log.forbid("the id of a reservation", i.Reservation.ID[:])
	return i
}

// asReserved is the refusal of a reservation, which is no damage and no level.
func asReserved() check {
	return check{"the *fsinfo.ReservedError of this reservation, and no damage", func(err error) bool {
		var e *fsinfo.ReservedError
		var level *fsinfo.LevelError
		return errors.As(err, &e) && *e == fsinfo.ReservedError{Label: reservedLabel, Since: reservedSince, Time: reservedLast} &&
			!errors.As(err, &level) && !errors.Is(err, fsinfo.ErrDamaged) && !errors.Is(err, volume.ErrDiverged)
	}}
}

// notReserved is c for an error that is no refusal of a reservation.
func notReserved(c check) check {
	return check{c.what + ", and no *fsinfo.ReservedError", func(err error) bool {
		var e *fsinfo.ReservedError
		return c.ok(err) && !errors.As(err, &e)
	}}
}

// TestOpenOfAReservation covers test 52 of ADR 0067 §13: a writable Open is refused, writes
// nothing and logs nothing. A read-only one succeeds and warns once, also if three later
// reads find a reservation.
func TestOpenOfAReservation(t *testing.T) {
	each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		payload := f.put(f.withReservation(f.next(f.info(4), 5)))
		if !m.readOnly {
			f.wantRefused(f.ctx, "a reservation", m, theName+": "+reservedRefusal, asReserved(), reqConfig, reqRoot, reqFsinfo)
			return
		}
		v := f.mustOpen(m)
		f.wantRequests("Open of a reservation", reqConfig, reqRoot, reqFsinfo)
		f.wantInfo("Open of a reservation", v.Info(), f.decoded(payload))
		f.wantLog("Open of a reservation", warning(reservedWarning))

		same := f.next(f.info(5), 6)
		same.Label, same.Time, same.Reservation = reservedLabel, reservedLast, v.Info().Reservation
		f.wantMove("the same reservation", v, f.put(same))
		f.wantMove("another reservation", v, f.put(f.withReservation(f.info(7))))
		f.wantMove("a third reservation", v, f.put(f.withReservation(f.info(8))))
	})
}

// TestOpenJudgesAReservationLast covers §7, step 8, and test 52 of ADR 0067 §13: a fault of
// the payload or a newer root is named, and not the reservation beside it.
func TestOpenJudgesAReservationLast(t *testing.T) {
	each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
		for _, tc := range []struct {
			what   string
			change func(payload []byte) []byte
			want   check
		}{
			{"a window of 0", noWindow, is(fsinfo.ErrDamaged)},
			{"a zero id", func(p []byte) []byte {
				clear(p[len(p)-24 : len(p)-8])
				return p
			}, is(fsinfo.ErrDamaged)},
			{"a byte too many", func(p []byte) []byte { return append(p, 0) }, is(fsinfo.ErrDamaged)},
			{"a newer active root", func(p []byte) []byte { return newerRecord(p, offActive) }, asNewer()},
			{"a newer retained root", func(p []byte) []byte { return newerRecord(p, offRoots+rootRecord) }, asNewer()},
		} {
			f := newFilesystem(t, encrypted)
			payload := tc.change(f.encode(f.withReservation(f.next(f.info(4), 5))))
			f.putPayload(payload)
			_, err := fsinfo.Decode(payload)
			if err == nil {
				t.Errorf("%s: Decode = nil, want an error (ADR 0067 §4)", tc.what)
				continue
			}
			f.wantRefused(f.ctx, "a reservation and "+tc.what, m, theName+": "+err.Error(), notReserved(tc.want), reqConfig, reqRoot, reqFsinfo)
		}
	})
}

// TestReservationAtAHigherLevel covers ADR 0067 §4 and §7: above the known level nobody
// knows if there is a reservation, so only the level is named.
func TestReservationAtAHigherLevel(t *testing.T) {
	each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		f.putPayload(atLevel(f.encode(f.withReservation(f.info(5))), 2))
		if !m.readOnly {
			f.wantRefused(f.ctx, "level 2 and a reservation", m, theName+": "+levelTwoRefusal, notReserved(asLevel(2)),
				reqConfig, reqRoot, reqFsinfo)
			return
		}
		f.mustOpen(m)
		f.wantLog("level 2 and a reservation", warning(levelTwoWarning))
	})
}

// TestRefreshWarnsOfAReservationOnce covers test 52 of ADR 0067 §13: the warning comes with
// the first fsinfo with a reservation that the mount moves to, and once for the mount (§9).
func TestRefreshWarnsOfAReservationOnce(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		ours := f.info(5)
		f.put(ours)
		v := f.mustOpen(m)
		f.wantLog("Open without a reservation")

		// What the mount does not move to gets no warning.
		old := f.withReservation(f.info(4))
		f.put(old)
		f.wantOlder("a reservation with a lower epoch", v, old)
		f.putPayload(newerRecord(f.encode(f.withReservation(f.info(6))), offActive))
		f.wantKept(f.ctx, "a reservation and a newer active root", v, theName+": "+newerActiveText, asNewer(), notUsed(ours))

		f.wantMove("the first reservation", v, f.put(f.withReservation(f.info(6))), warning(reservedWarning))
		f.wantSame("the first reservation, read again", v)
		f.wantMove("the second reservation", v, f.put(f.withReservation(f.info(7))))
		f.wantMove("no reservation", v, f.put(f.info(8)))
		f.wantMove("a reservation after none", v, f.put(f.withReservation(f.info(9))))
	})
}

// TestReservationWhileAWriterRuns covers test 53 of ADR 0067 §13: a mount that runs takes the
// fsinfo of a reservation for that of another writer, and diverges. wantOne checks that no
// error holds a *fsinfo.ReservedError, and wantDiverged that no later call writes.
func TestReservationWhileAWriterRuns(t *testing.T) {
	reserved := func(what string, above uint64) reading {
		return reading{what: what, verdict: fsinfo.Theirs, set: func(m *mount) {
			m.t.Helper()
			m.put(m.withReservation(m.info(m.base.Epoch + above)))
		}}
	}
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		for _, r := range []reading{
			reserved("a reservation with a higher epoch", 1),
			reserved("a reservation with an equal epoch", 0),
		} {
			for _, tc := range []struct {
				what  string
				doubt bool
				call  func(m *mount, what string) expected
			}{
				{"a Swap", false, func(m *mount, what string) expected {
					return m.wantSwap(what, r, []error{err412}, m.putIf(), reqFsinfo)
				}},
				{"an idle read", false, func(m *mount, what string) expected {
					m.clock.move(quarter)
					return m.wantRefresh(what, r, true)
				}},
				{"a Settle in doubt", true, func(m *mount, what string) expected {
					m.wantSettle(what, r)
					return expected{one: volume.ErrDiverged}
				}},
				{"a Refresh in doubt", true, func(m *mount, what string) expected { return m.wantRefresh(what, r, false) }},
				{"a Swap in doubt", true, func(m *mount, what string) expected { return m.wantSwap(what, r, nil, reqFsinfo) }},
			} {
				what := tc.what + " that meets " + r.what
				m := newMount(t, encrypted, nil)
				if tc.doubt {
					m.doubt()
				}
				r.set(m)
				_, before := m.stored()
				e := tc.call(m, what)
				if e.one != volume.ErrDiverged {
					t.Errorf("%s gives %v, want ErrDiverged (ADR 0067 §8)", what, e.one)
				}
				if _, after := m.stored(); after != before {
					t.Errorf("%s: the fsinfo with the reservation was replaced, want it as it was (ADR 0067 §8)", what)
				}
				m.wantRefused(m.ctx, "a new mount after "+what, writable, theName+": "+reservedRefusal, asReserved(),
					reqConfig, reqRoot, reqFsinfo)
				m.wantDiverged(what, e.beside...)
			}
		}

		// With the flag, no Put follows a 501. The fake fails the test for one.
		wantReplyAndReading(t, encrypted, unconditional, reply{"501", write501, []error{err501}},
			reserved("a reservation with a higher epoch", 1))
	})
}

// TestOlderReservation covers ADR 0067 §8: a reservation with an epoch below that of the base
// is Older, as every old copy. The mount stays in doubt, and goes on once the base is there.
func TestOlderReservation(t *testing.T) {
	r := reading{what: "an older reservation", verdict: fsinfo.Older, set: func(m *mount) {
		m.t.Helper()
		m.put(m.withReservation(m.info(m.base.Epoch - 1)))
	}}
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		m := newMount(t, encrypted, nil)
		r.set(m)
		m.wantSwap("an older reservation", r, []error{err412}, m.putIf(), reqFsinfo)
		theBase.set(m)
		m.wantSettle("the base is there again", theBase)
		m.wantStored("the next point")
	})
}
