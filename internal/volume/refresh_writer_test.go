package volume_test

// The idle read of a writable mount: test 26 of ADR 0067 §13, and its part of tests 22 and
// 43 (§9, §10). Every check compares the whole log, so a refused event would show. The
// second half is test 54, a read that the caller cuts off.

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"strata/internal/fsinfo"
	"strata/internal/volume"
)

// TestIdleRead covers tests 22 and 26 of ADR 0067 §13: each verdict of an idle read that
// starts in Known. The base is a point of this mount, so an earlier attempt can be there.
func TestIdleRead(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		for _, r := range readings() {
			if r.verdict == fsinfo.Ours {
				continue // no attempt is open, and the last one is the base
			}
			what := "an idle read of " + r.what
			m := newMount(t, encrypted, nil)
			m.wantStored("a point")
			m.clock.move(quarter)
			r.set(m)
			e := m.wantRefresh(what, r, true)
			switch {
			case e.one == volume.ErrDiverged:
				m.wantDiverged(what, e.beside...)
				continue
			case e.one == volume.ErrInDoubt:
				r.set(m)
				m.wantRefresh(what+", and again at the same time", r, false)
				theBase.set(m)
				m.wantRefresh(what+", and then the base", theBase, false)
			case r.fault != nil:
				// The mount still knows its base, and the read is still due.
				m.wantNothingToSettle(what)
				theBase.set(m)
				m.wantRefresh(what+", and then the base", theBase, true)
			}
			m.wantNotDue(what)
			m.wantNothingToSettle(what)
			m.wantStored(what + ", and the next point")
		}
	})
}

// TestRefreshInDoubt covers tests 22, 26 and 43 of ADR 0067 §13: a Refresh in doubt is a
// settling read with the open attempt. No read is due by the clock, and each call reads
// until the doubt ends.
func TestRefreshInDoubt(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		for _, r := range readings() {
			what := "a Refresh in doubt, with " + r.what
			m := newMount(t, encrypted, nil)
			m.doubt()
			// So a contact that the settling read does not renew is due too early below.
			m.clock.move(quarter - 1)
			r.set(m)
			e := m.wantRefresh(what, r, false)
			switch e.one {
			case volume.ErrDiverged:
				m.wantDiverged(what, e.beside...)
				continue
			case volume.ErrInDoubt:
				r.set(m)
				m.wantRefresh(what+", and again", r, false)
				theAttempt.set(m)
				m.wantRefresh(what+", and then the attempt", theAttempt, false)
			}
			m.wantNotDue(what + ", once settled")
			m.clock.move(quarter - 1)
			m.wantNotDue(what + ", one nanosecond before W/4")
			m.clock.move(1)
			m.wantRefresh(what+", at W/4", theBase, true)
			m.wantStored(what + ", and the next point")
		}
	})
}

// TestIdleReadTime covers test 43 of ADR 0067 §13: when a read is due in Known.
func TestIdleReadTime(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		for _, window := range []uint32{3600, 86_400, 1<<32 - 1} {
			due := time.Duration(window) * time.Second / 4
			f := newFilesystem(t, encrypted)
			i := f.info(5)
			i.Window = window
			f.put(i)
			m := f.mount(nil)
			m.wantNotDue("after Open")
			m.clock.move(due - 1)
			m.wantNotDue("one nanosecond before W/4")
			m.clock.move(1)
			m.wantRefresh("at W/4", theBase, true)
			m.wantNotDue("after the read")
			m.clock.move(due - 1)
			m.wantNotDue("one nanosecond before W/4 after the read")

			m.wantStored("a point")
			m.clock.move(due - 1)
			m.wantNotDue("one nanosecond before W/4 after a point")
			m.clock.move(1)
			m.wantRefresh("at W/4 after a point", theBase, true)

			m.clock.move(-1)
			m.wantRefresh("a clock that went back", theBase, true)
			m.wantNotDue("after a clock that went back")
			m.clock.move(due - 1)
			m.wantNotDue("one nanosecond before W/4 after a clock that went back")
			m.clock.move(1)

			for range 2 {
				noAnswer.set(m)
				m.wantRefresh("a read that decides nothing", noAnswer, true)
			}
			m.wantRefresh("the read after it", theBase, true)
			m.wantNotDue("the read after it")

			// A write without a verdict of its own is settled by a read, which counts too.
			m.clock.move(due - 1)
			m.store.scriptWrites(writeRefused)
			m.wantSwap("a point that is not stored", theBase, []error{errRefused}, m.putIf(), reqFsinfo)
			m.clock.move(due - 1)
			m.wantNotDue("one nanosecond before W/4 after a settling read")
			m.clock.move(1)
			m.wantRefresh("at W/4 after a settling read", theBase, true)
		}
	})
}

// TestIdleReadCountsFromBeforeTheRequest covers ADR 0067 §9: the time of a contact is that
// before the request, also if the request takes an hour.
func TestIdleReadCountsFromBeforeTheRequest(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		slow := func(m *mount) {
			m.store.hooks(func(int, request) { m.clock.move(time.Hour) }, nil)
		}
		f := newFilesystem(t, encrypted)
		f.put(f.info(5))
		f.store.hooks(func(_ int, r request) {
			if r.verb == verbGetWithETag {
				f.clock.move(time.Hour)
			}
		}, nil)
		m := f.mount(nil)
		m.store.hooks(nil, nil)
		m.clock.move(quarter - time.Hour - 1)
		m.wantNotDue("one nanosecond before W/4 after a slow Open")
		m.clock.move(1)
		m.wantRefresh("at W/4 after a slow Open", theBase, true)

		m.clock.move(quarter)
		slow(m)
		m.wantRefresh("a slow read", theBase, true)
		m.store.hooks(nil, nil)
		m.clock.move(quarter - time.Hour - 1)
		m.wantNotDue("one nanosecond before W/4 after a slow read")
		m.clock.move(1)
		m.wantRefresh("at W/4 after a slow read", theBase, true)

		slow(m)
		if err := m.v.Swap(m.ctx, activeRoot(1), 2); err != nil {
			t.Fatalf("Swap with a slow write = %v, want nil (ADR 0067 §8)", err)
		}
		m.store.hooks(nil, nil)
		m.follow(m.stored())
		m.clock.move(quarter - time.Hour - 1)
		m.wantNotDue("one nanosecond before W/4 after a slow write")
		m.clock.move(1)
		m.wantRefresh("at W/4 after a slow write", theBase, true)
	})
}

// errGaveUp is the error of a store that ended a request at a deadline of its own. The
// context of the caller is alive.
var errGaveUp = fmt.Errorf("the fake store gives up: %w", context.DeadlineExceeded)

// refreshCut calls Refresh with a context that the caller ends: before the call, or in the
// read if inRead is set. The read must fail with it.
func (m *mount) refreshCut(what string, inRead bool, one error, lines ...record) {
	m.t.Helper()
	ctx, cancel := context.WithCancel(m.ctx)
	defer cancel()
	if inRead {
		m.store.hooks(func(int, request) { cancel() }, nil)
	} else {
		cancel()
	}
	m.store.begin()
	moved, err := m.v.Refresh(ctx)
	m.store.hooks(nil, nil)
	if moved {
		m.t.Errorf("%s: Refresh = true, %v, want false (ADR 0067 §9)", what, err)
	}
	m.wantOne(what+": Refresh", err, one, canceledRead())
	m.wantRequests(what+": Refresh", reqFsinfo)
	m.wantBase(what + ": after Refresh")
	m.wantLog(what+": Refresh", lines...)
}

// TestIdleReadThatIsCutOff covers test 54 of ADR 0067 §13 in Known: the caller ends the
// context, so nothing is logged and nothing changes. The next Refresh reads again, and the
// next Swap sends no read first.
func TestIdleReadThatIsCutOff(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		for _, inRead := range []bool{false, true} {
			what := fmt.Sprintf("an idle read that is cut off, in the read: %v", inRead)
			m := newMount(t, encrypted, nil)
			m.clock.move(quarter)
			m.refreshCut(what, inRead, nil)
			m.wantRefresh(what+", and the next one", theBase, true)
			m.wantNotDue(what + ", and the one after that")
			m.clock.move(quarter)
			m.refreshCut(what+", once more", inRead, nil)
			m.wantStored(what + ", and the next point")
		}
	})
}

// TestIdleReadOfAStoreThatGivesUp covers test 54 of ADR 0067 §13: the store ends the read at
// a deadline of its own, and the context of the caller is alive. That is a failure of the
// store, so it is logged.
func TestIdleReadOfAStoreThatGivesUp(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		const what = "a store that gives up"
		m := newMount(t, encrypted, nil)
		m.clock.move(quarter)
		m.store.scriptRead(0, readScript{err: errGaveUp})
		m.store.begin()
		moved, err := m.v.Refresh(m.ctx)
		if moved {
			t.Errorf("%s: Refresh = true, %v, want false (ADR 0067 §9)", what, err)
		}
		read := &readError{unreadable(reqFsinfo, errGaveUp), errGaveUp}
		m.wantOne(what+": Refresh", err, nil, read)
		m.wantRequests(what+": Refresh", reqFsinfo)
		m.wantBase(what + ": after Refresh")
		m.wantLog(what+": Refresh", line(slog.LevelWarn, msgNotRead, "our_epoch", number(m.base.Epoch), "err", read.Error()))
		m.wantRefresh(what+", and the next one", theBase, true)
	})
}

// TestReadInDoubtThatIsCutOff covers test 54 of ADR 0067 §13 in doubt: a read that is cut
// off there is logged as every other one that decides nothing.
func TestReadInDoubtThatIsCutOff(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		for _, inRead := range []bool{false, true} {
			what := fmt.Sprintf("a read in doubt that is cut off, in the read: %v", inRead)
			m := newMount(t, encrypted, nil)
			m.doubt()
			m.refreshCut(what, inRead, volume.ErrInDoubt,
				line(slog.LevelError, msgUndecided, "our_epoch", number(m.base.Epoch), "err", canceledRead().Error()))
			m.wantRefresh(what+", and the next one", theBase, false)
			m.wantStored(what + ", and the next point")
		}
	})
}

// TestIdleReadThatDecidedBeforeTheCut covers ADR 0067 §9: the context ends after the store
// has answered, and the read keeps its verdict.
func TestIdleReadThatDecidedBeforeTheCut(t *testing.T) {
	gone := reading{what: "no object", verdict: fsinfo.Theirs, gone: true, set: func(m *mount) { m.store.remove(fsinfoKey) }}
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		for _, r := range []reading{theirs, gone, theBase} {
			what := "a context that ends after the read of " + r.what
			m := newMount(t, encrypted, nil)
			m.clock.move(quarter)
			r.set(m)
			ctx, cancel := context.WithCancel(m.ctx)
			m.store.hooks(nil, func(int, request) { cancel() })
			m.store.begin()
			moved, err := m.v.Refresh(ctx)
			cancel()
			m.store.hooks(nil, nil)
			e := m.judge(r, true)
			if moved {
				t.Errorf("%s: Refresh = true, %v, want false (ADR 0067 §9)", what, err)
			}
			m.wantOne(what+": Refresh", err, e.one, e.beside...)
			m.wantRequests(what+": Refresh", reqFsinfo)
			m.wantBase(what + ": after Refresh")
			m.wantLog(what+": Refresh", e.lines...)
			if e.one != nil {
				m.wantDiverged(what, e.beside...)
				continue
			}
			m.wantNotDue(what)
			m.wantStored(what + ", and the next point")
		}
	})
}
