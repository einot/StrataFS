package volume_test

// Tests 23, 24 and 25 of ADR 0067 §13: a write that lands after the settling read (#141),
// the same after a restart, and an older fsinfo that somebody put back (§8). The part of
// test 23 with the flag is in unconditional_test.go.

import (
	"testing"

	"strata/internal/fsinfo"
)

// wantRetained checks that the first retained root of the stored fsinfo is that of i.
func (m *mount) wantRetained(what string, i *fsinfo.Info) {
	m.t.Helper()
	got, _ := m.stored()
	want := fsinfo.Root{Epoch: i.Epoch, Time: i.Time, File: i.Active}
	if len(got.Retained) == 0 || got.Retained[0] != want {
		m.t.Errorf("%s: the retained roots are\n%+v, want first\n%+v (ADR 0067 §8)", what, got.Retained, want)
	}
}

// delayed calls Swap with a write that lands only when the test says so. The read shows the
// base. It returns the attempt.
func (m *mount) delayed() *fsinfo.Info {
	m.t.Helper()
	m.store.scriptWrites(writeHeldBack)
	m.wantSwap("a write that is delayed", theBase, []error{errReplyLost}, m.putIf(), reqFsinfo)
	return m.opened(m.attempt())
}

func (m *mount) land() {
	m.t.Helper()
	if _, err := m.store.land(); err != nil {
		m.t.Fatalf("the late write = %v, want it stored", err)
	}
}

// TestLateWrite covers test 23 of ADR 0067 §13: the mount does not take itself for another
// writer.
func TestLateWrite(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		m := newMount(t, encrypted, nil)
		late := m.delayed()
		m.land()
		m.wantSwap("after the late write", earlier, []error{err412}, m.putIf(), reqFsinfo)
		m.wantInfo("after the late write", m.v.Info(), late)
		m.wantNothingToSettle("after the late write")
		m.wantStored("the point on the late one")
		m.wantRetained("the point on the late one", late)
	})
}

// TestLateWriteInAnIdleRead covers test 23 of ADR 0067 §13 for an idle read: Unchanged
// closed the attempt, so the late one is Earlier, and not Ours (§8).
func TestLateWriteInAnIdleRead(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		m := newMount(t, encrypted, nil)
		late := m.delayed()
		m.land()
		m.clock.move(quarter)
		m.wantRefresh("an idle read of the late write", earlier, true)
		m.wantInfo("after the idle read", m.v.Info(), late)
		m.wantStored("the point on the late one")
		m.wantRetained("the point on the late one", late)
	})
}

// TestLateWriteAfterARestart covers test 24 of ADR 0067 §13: the second mount has another
// writer, so it diverges. A third one loads the late state.
func TestLateWriteAfterARestart(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		first := newMount(t, encrypted, nil)
		late := first.delayed()
		second := first.mount(nil)
		first.land()
		second.wantSwap("the second mount", theirs, []error{err412}, second.putIf(), reqFsinfo)

		third := first.mount(nil)
		third.wantInfo("the third mount", third.v.Info(), late)
		third.wantStored("a point of the third mount")
		third.wantRetained("a point of the third mount", late)
		second.wantDiverged("the second mount")
	})
}

// TestOlderFsinfo covers test 25 of ADR 0067 §13 for a writable mount, and test 40 for the
// epoch after Older: nothing is written until a read shows the base.
func TestOlderFsinfo(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		m := newMount(t, encrypted, nil)
		old := m.base
		m.wantStored("a point")
		m.put(old)
		_, etag := m.stored()
		m.wantSwap("an older fsinfo", older, []error{err412}, m.putIf(), reqFsinfo)
		failed := m.opened(m.attempt()).Epoch
		m.wantSwap("an older fsinfo, in doubt", older, nil, reqFsinfo)
		m.wantSettle("an older fsinfo, in doubt", older)
		if got, now := m.stored(); now != etag || got.Epoch != old.Epoch {
			t.Errorf("an older fsinfo was replaced by epoch %d, want it as it was put (ADR 0067 §8)", got.Epoch)
		}

		theBase.set(m)
		e := m.judge(theBase, false)
		m.wantStoredAfter("the base is there again", e.lines, reqFsinfo)
		if got := m.v.Info().Epoch; got <= failed {
			t.Errorf("the epoch after Older is %d, want one above %d, which the failed attempt used (ADR 0067 §8)", got, failed)
		}
	})
}
