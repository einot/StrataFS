package volume_test

// The read-only half of tests 25, 26 and 42 of ADR 0067 §13: Refresh of a read-only
// mount, with what it returns, what it logs, and what Info gives after it (§9).
//
// The last row of the first table of §9 is the caller's. Here Refresh only shows that it
// does not look at record 1.

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/fsinfo"
	"strata/internal/store"
	"strata/internal/volume"
)

func number(n uint64) string { return strconv.FormatUint(n, 10) }

// notNewer is the line of row 3.
func notNewer(ours, theirs *fsinfo.Info) record {
	return line(slog.LevelError, "fsinfo is not newer than the one this mount holds; the mount keeps its root",
		"our_epoch", number(ours.Epoch), "their_epoch", number(theirs.Epoch),
		"our_level", number(uint64(ours.Level)), "their_level", number(uint64(theirs.Level)), "writer", theirs.Label)
}

// notUsed is the line of row 4. wantKept puts in the text of the error.
func notUsed(ours *fsinfo.Info) record {
	return line(slog.LevelError, "fsinfo could not be used; the mount keeps its root", "our_epoch", number(ours.Epoch), "err", "")
}

func warning(text string) record { return line(slog.LevelWarn, theName+": "+text) }

func snapshotsLine() record { return line(slog.LevelInfo, theName+": "+snapshotsText) }

// wantMove calls Refresh, which must move to the fsinfo of payload with one read. The
// Info from before the call must stay as it was.
func (f *filesystem) wantMove(what string, v *volume.Volume, payload []byte, lines ...record) {
	f.t.Helper()
	before := v.Info()
	was := cloneInfo(before)
	f.store.begin()
	moved, err := v.Refresh(f.ctx)
	if !moved || err != nil {
		f.t.Errorf("%s: Refresh = %v, %v, want true, nil (ADR 0067 §9)", what, moved, err)
	}
	f.wantRequests(what, reqFsinfo)
	f.wantInfo(what+": after Refresh", v.Info(), f.decoded(payload))
	f.wantInfo(what+": the Info from before Refresh", before, was)
	f.wantLog(what, lines...)
}

// wantSame calls Refresh, which must find the fsinfo that the mount holds.
func (f *filesystem) wantSame(what string, v *volume.Volume) {
	f.t.Helper()
	was := cloneInfo(v.Info())
	f.store.begin()
	moved, err := v.Refresh(f.ctx)
	if moved || err != nil {
		f.t.Errorf("%s: Refresh = %v, %v, want false, nil (ADR 0067 §9)", what, moved, err)
	}
	f.wantRequests(what, reqFsinfo)
	f.wantInfo(what+": after Refresh", v.Info(), was)
	f.wantLog(what)
}

// wantKept calls Refresh, which must refuse what it finds, and returns the error. An
// empty text is not compared. It must log these lines.
func (f *filesystem) wantKept(ctx context.Context, what string, v *volume.Volume, text string, want check, lines ...record) error {
	f.t.Helper()
	was := cloneInfo(v.Info())
	f.store.begin()
	moved, err := v.Refresh(ctx)
	if moved {
		f.t.Errorf("%s: Refresh = true, %v, want false (ADR 0067 §9)", what, err)
	}
	f.wantError(what+": Refresh", err, text, want)
	f.wantRequests(what, reqFsinfo)
	f.wantInfo(what+": after Refresh", v.Info(), was)
	for _, l := range lines {
		if _, ok := l.fields["err"]; ok && err != nil {
			l.fields["err"] = err.Error()
		}
	}
	f.wantLog(what, lines...)
	return err
}

// wantOlder is wantKept for row 3. ErrOlder is there without ErrInDoubt (§12), which this
// test knows by its text.
func (f *filesystem) wantOlder(what string, v *volume.Volume, theirs *fsinfo.Info) {
	f.t.Helper()
	err := f.wantKept(f.ctx, what, v, "", is(volume.ErrOlder), notNewer(v.Info(), theirs))
	if err != nil && strings.Contains(err.Error(), "it is not known what fsinfo holds") {
		f.t.Errorf("%s: Refresh = %v, want ErrOlder alone, since a read-only mount has no doubt (ADR 0067 §9, §12)", what, err)
	}
}

// TestRefreshMoves covers test 26 of ADR 0067 §13, row 1. Each active root names a block
// that nobody stored, and Refresh does not ask for it (row 5).
func TestRefreshMoves(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		first := f.info(5)
		f.put(first)
		v := f.mustOpen(m)
		f.wantLog("Open")
		second := f.next(first, 6)
		f.wantMove("the next epoch", v, f.put(second))
		f.wantSame("the same again", v)
		f.wantMove("a gap in the epochs", v, f.put(f.next(second, 40)))
		f.wantMove("an fsinfo without a retained root", v, f.put(f.info(41)))
	})
}

// TestRefreshFindsTheSame covers row 2 of ADR 0067 §9, also for the same fsinfo with
// another ETag, and in an encrypted filesystem with another r.
func TestRefreshFindsTheSame(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		payload := f.put(f.info(5))
		v := f.mustOpen(m)
		f.wantLog("Open")
		f.wantSame("nobody wrote", v)
		f.wantSame("nobody wrote, once more", v)
		f.putPayload(payload)
		f.wantSame("the same payload was stored again", v)
	})
}

// TestRefreshRefusesWhatIsNotNewer covers test 25 of ADR 0067 §13 for a read-only mount,
// and row 3 of §9.
func TestRefreshRefusesWhatIsNotNewer(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		ours := f.info(5)
		f.put(ours)
		v := f.mustOpen(m)
		f.wantLog("Open")
		for _, tc := range []struct {
			what        string
			epoch       uint64
			sameWriter  bool
			sameAttempt bool
		}{
			{"epoch 4", 4, false, false},
			{"epoch 1", 1, false, false},
			{"an equal epoch of another attempt", 5, false, false},
			{"epoch 4 of the same writer", 4, true, false},
			{"an equal epoch and writer, and another attempt", 5, true, false},
			{"an equal epoch and attempt, and another writer", 5, false, true},
		} {
			theirs := f.info(tc.epoch)
			if tc.sameWriter {
				theirs.Writer = ours.Writer
			}
			if tc.sameAttempt {
				theirs.Attempt = ours.Attempt
			}
			f.put(theirs)
			f.wantOlder(tc.what, v, theirs)
			f.wantOlder(tc.what+", read again", v, theirs)
		}
		f.wantMove("a higher epoch after all that", v, f.put(f.info(6)))
	})
}

// TestRefreshRefusesALowerLevel covers row 3 of ADR 0067 §9: a lower level is refused,
// although its epoch is higher.
func TestRefreshRefusesALowerLevel(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		f.putPayload(atLevel(f.encode(f.info(5)), 2))
		v := f.mustOpen(m)
		f.wantLog("Open at level 2", warning(levelTwoWarning))
		theirs := f.info(9)
		f.put(theirs)
		f.wantOlder("level 1 with a higher epoch", v, theirs)
		f.wantMove("level 2 with a higher epoch", v, f.higher(6, 2))
	})
}

// higher stores an fsinfo of this epoch and level with added bytes, and returns its
// payload.
func (f *filesystem) higher(epoch uint64, level uint32) []byte {
	f.t.Helper()
	payload := atLevel(f.encode(f.info(epoch)), level, 0xaa, 0xbb)
	f.putPayload(payload)
	return payload
}

// TestRefreshRefusesAHigherLevelThatIsNotNewer covers row 3 of ADR 0067 §9 for a higher
// level: without a higher epoch it is refused, and the level gets no warning.
func TestRefreshRefusesAHigherLevelThatIsNotNewer(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		f.put(f.info(5))
		v := f.mustOpen(m)
		f.wantLog("Open at level 1")
		f.wantOlder("level 2 with a lower epoch", v, f.decoded(f.higher(4, 2)))
		f.wantOlder("level 2 with an equal epoch", v, f.decoded(f.higher(5, 2)))
		f.wantMove("level 2 with a higher epoch", v, f.higher(6, 2), warning(levelTwoWarning))
	})
}

// TestRefreshShowsAnOldCopy covers test 25 of ADR 0067 §13: the store answers once with
// the version before the last, and its ETag. One writer made both, as a writable mount
// does.
func TestRefreshShowsAnOldCopy(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		old := f.info(5)
		f.put(old)
		v := f.mustOpen(m)
		f.wantLog("Open")
		last := f.info(10)
		last.Writer = old.Writer
		f.wantMove("epoch 10 of the same writer", v, f.put(last))
		f.store.scriptRead(0, readScript{back: 1})
		f.wantOlder("an old copy", v, old)
		f.wantSame("the last version again", v)
	})
}

// TestRefreshComparesWithTheLastAccepted covers ADR 0067 §9: the epoch that counts is that
// of the last fsinfo that Refresh accepted, also if the caller could not serve it.
func TestRefreshComparesWithTheLastAccepted(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		f.put(f.info(5))
		v := f.mustOpen(m)
		f.wantLog("Open")
		f.wantMove("epoch 10", v, f.put(f.info(10)))
		theirs := f.info(9)
		f.put(theirs)
		f.wantOlder("epoch 9 after epoch 10", v, theirs)
		if got := v.Info().Epoch; got != 10 {
			t.Errorf("Info().Epoch after a refused epoch 9 = %d, want 10 (ADR 0067 §9)", got)
		}
	})
}

// TestRefreshKeepsItsRoot covers test 26 of ADR 0067 §13, row 4. The error is the one that
// Open gives. Row 4 comes before each other row, so the epoch of the fault does not matter.
// The next Refresh reads again.
func TestRefreshKeepsItsRoot(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		for _, x := range append(faults(), higherFaults()...) {
			for _, epoch := range []uint64{3, 5, 9} {
				what := x.what + ", at epoch " + number(epoch)
				f := newFilesystem(t, encrypted)
				ours := f.info(5)
				f.put(ours)
				v := f.mustOpen(m)
				f.wantLog(what + ": Open")
				x.set(f, f.info(epoch), 0)
				f.wantKept(f.ctx, what, v, f.wantText(x), x.want, notUsed(ours))
				f.wantMove(what+", and then a sound fsinfo", v, f.put(f.info(10)))
			}
		}
	})
}

// TestRefreshWithoutAnObject covers row 4 of ADR 0067 §9 for an fsinfo that is gone.
// Refresh does not list the bucket.
func TestRefreshWithoutAnObject(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		ours := f.info(5)
		f.put(ours)
		v := f.mustOpen(m)
		f.wantLog("Open")
		f.store.remove(fsinfoKey)
		f.wantKept(f.ctx, "no fsinfo", v, "", is(store.ErrNotFound), notUsed(ours))
		f.wantKept(f.ctx, "no fsinfo, read again", v, "", is(store.ErrNotFound), notUsed(ours))
		f.wantMove("an fsinfo is there again", v, f.put(f.info(6)))
	})
}

// TestRefreshWithAnEndedContext covers test 54 of ADR 0067 §13 for a read-only mount: the
// caller ends the context, before the call or in the read. Nothing is logged, and the mount
// keeps its root.
func TestRefreshWithAnEndedContext(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		for _, inRead := range []bool{false, true} {
			what := "a context that ends, in the read: " + strconv.FormatBool(inRead)
			f := newFilesystem(t, encrypted)
			f.put(f.info(5))
			v := f.mustOpen(m)
			f.wantLog(what + ": Open")
			payload := f.put(f.info(6))
			ctx, cancel := context.WithCancel(f.ctx)
			if inRead {
				f.store.hooks(func(int, request) { cancel() }, nil)
			} else {
				cancel()
			}
			f.wantKept(ctx, what, v, unreadable(reqFsinfo, context.Canceled), is(context.Canceled))
			cancel()
			f.store.hooks(nil, nil)
			f.wantMove(what+", and then another context", v, payload)
		}
	})
}

// TestRefreshOfAStoreThatGivesUp covers test 54 of ADR 0067 §13 for a read-only mount: the
// store ends the read at a deadline of its own, and the context of the caller is alive. So
// the line of row 4 is there.
func TestRefreshOfAStoreThatGivesUp(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		ours := f.info(5)
		f.put(ours)
		v := f.mustOpen(m)
		f.wantLog("Open")
		payload := f.put(f.info(6))
		f.store.scriptRead(0, readScript{err: errGaveUp})
		f.wantKept(f.ctx, "a store that gives up", v, unreadable(reqFsinfo, errGaveUp), is(context.DeadlineExceeded), notUsed(ours))
		f.wantMove("the next read", v, payload)
	})
}

// TestRefreshThatDecidedBeforeTheCut covers ADR 0067 §9 for a read-only mount: the context
// ends after the store has answered with an older fsinfo. The read keeps its verdict, and
// its line.
func TestRefreshThatDecidedBeforeTheCut(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		const what = "a context that ends after the read of an older fsinfo"
		f := newFilesystem(t, encrypted)
		ours := f.info(5)
		f.put(ours)
		v := f.mustOpen(m)
		f.wantLog("Open")
		theirs := f.info(4)
		f.put(theirs)
		ctx, cancel := context.WithCancel(f.ctx)
		defer cancel()
		f.store.hooks(nil, func(int, request) { cancel() })
		err := f.wantKept(ctx, what, v, "", is(volume.ErrOlder), notNewer(ours, theirs))
		f.store.hooks(nil, nil)
		if is(context.Canceled).ok(err) {
			t.Errorf("%s: Refresh = %v, want no error of the context, since the read has decided (ADR 0067 §9)", what, err)
		}
	})
}

// TestRefreshAtAHigherLevel covers test 26 of ADR 0067 §13: level 2 in three reads, each
// with a higher epoch, gives three moves and one warning. Another level gives another one.
func TestRefreshAtAHigherLevel(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		f.put(f.info(5))
		v := f.mustOpen(m)
		f.wantLog("Open at level 1")
		f.wantMove("level 2, the first time", v, f.higher(6, 2), warning(levelTwoWarning))
		f.wantMove("level 2, the second time", v, f.higher(7, 2))
		f.wantMove("level 2, the third time", v, f.higher(8, 2))
		f.wantMove("level 3, the first time", v, f.higher(9, 3), warning(levelThreeWarning))
		f.wantMove("level 3, the second time", v, f.higher(10, 3))

		// Open logs the warning too, and Refresh does not repeat it.
		v = f.mustOpen(m)
		f.wantLog("Open at level 3", warning(levelThreeWarning))
		f.wantMove("level 3 after an Open at level 3", v, f.higher(11, 3))
	})
}

// TestRefreshWarnsOfALevelThatItHolds covers ADR 0067 §9: the warning comes when the mount
// first holds the level, and not when it refuses an fsinfo of that level.
func TestRefreshWarnsOfALevelThatItHolds(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		ours := f.info(5)
		f.put(ours)
		v := f.mustOpen(m)
		f.wantLog("Open at level 1")
		f.putPayload(newerRecord(atLevel(f.encode(f.info(6)), 2), offActive))
		f.wantKept(f.ctx, "level 2 with a newer active root", v, theName+": "+newerActiveText, asNewer(), notUsed(ours))
		f.wantMove("level 2 that can be read", v, f.higher(7, 2), warning(levelTwoWarning))
	})
}

// within runs do, which must return within waitBound.
func within(t *testing.T, what string, do func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		do()
	}()
	select {
	case <-done:
	case <-time.After(waitBound):
		t.Fatalf("%s did not return in %v (ADR 0067 §12)", what, waitBound)
	}
}

// TestRefreshTwiceAtOnce covers the read-only part of test 42 of ADR 0067 §13: one Refresh
// runs at a time, and the other methods never wait for a request.
func TestRefreshTwiceAtOnce(t *testing.T) {
	type result struct {
		moved bool
		err   error
	}
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		old := f.decoded(f.put(f.info(5)))
		v := f.mustOpen(m)
		f.wantLog("Open")
		payload := f.put(f.info(6))
		f.store.begin()

		first, second := make(chan result, 1), make(chan result, 1)
		held := f.store.holdNext()
		go func() {
			moved, err := v.Refresh(f.ctx)
			first <- result{moved, err}
		}()
		held.wait(t)

		var info *fsinfo.Info
		within(t, "Info, Sealer and RefreshEvery during a Refresh", func() {
			info = v.Info()
			v.Sealer()
			v.RefreshEvery()
		})
		f.wantInfo("during a Refresh", info, old)

		next := f.store.holdNext()
		calling := make(chan struct{})
		go func() {
			close(calling)
			moved, err := v.Refresh(f.ctx)
			second <- result{moved, err}
		}()
		<-calling
		select {
		case <-next.arrived:
			t.Error("a second Refresh sent a request before the first returned, want one at a time (ADR 0067 §12)")
		case <-time.After(100 * time.Millisecond):
		}
		held.release()
		next.release()

		var one, two result
		within(t, "two calls of Refresh", func() { one, two = <-first, <-second })
		if one != (result{true, nil}) {
			t.Errorf("the first Refresh = %v, %v, want true, nil (ADR 0067 §9)", one.moved, one.err)
		}
		if two != (result{false, nil}) {
			t.Errorf("the second Refresh = %v, %v, want false, nil, since the first has moved (ADR 0067 §9)", two.moved, two.err)
		}
		f.wantRequests("two calls of Refresh", reqFsinfo, reqFsinfo)
		f.wantInfo("after two calls of Refresh", v.Info(), f.decoded(payload))
		f.wantLog("two calls of Refresh")
	})
}

// TestMethodsAtOnce covers the read-only part of test 42 of ADR 0067 §13 for the race
// detector: all methods run at once while the epoch rises.
func TestMethodsAtOnce(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		f.put(f.info(5))
		v := f.mustOpen(m)

		stop := make(chan struct{})
		var callers sync.WaitGroup
		for range 4 {
			callers.Add(1)
			go func() {
				defer callers.Done()
				seen := uint64(5)
				for {
					select {
					case <-stop:
						return
					default:
					}
					if _, err := v.Refresh(f.ctx); err != nil {
						t.Errorf("Refresh beside others = %v, want nil, since the epoch only rises (ADR 0067 §9)", err)
						return
					}
					info := cloneInfo(v.Info())
					if info.Epoch < seen {
						t.Errorf("Info().Epoch falls from %d to %d (ADR 0067 §9)", seen, info.Epoch)
						return
					}
					seen = info.Epoch
					v.Sealer().Config()
					v.RefreshEvery()
				}
			}()
		}
		var payload []byte
		for epoch := uint64(6); epoch <= 25; epoch++ {
			payload = f.put(f.info(epoch))
			if _, err := v.Refresh(f.ctx); err != nil {
				t.Errorf("Refresh at epoch %d = %v, want nil (ADR 0067 §9)", epoch, err)
			}
		}
		close(stop)
		within(t, "the calls of all methods", callers.Wait)
		f.wantInfo("after the last epoch", v.Info(), f.decoded(payload))
		f.wantLog("moves only")
	})
}

// TestRefreshLogsSnapshotsOnce covers the second row of the log table of ADR 0067 §9.
func TestRefreshLogsSnapshotsOnce(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		with := func(epoch uint64) []byte {
			i := f.info(epoch)
			i.Snapshots[17] = 1
			return f.put(i)
		}
		f.put(f.info(5))
		v := f.mustOpen(m)
		f.wantLog("Open without snapshots")
		f.wantMove("the first snapshots", v, with(6), snapshotsLine())
		f.wantMove("snapshots again", v, with(7))
		f.wantMove("no snapshots", v, f.put(f.info(8)))
		f.wantMove("snapshots after none", v, with(9))

		v = f.mustOpen(m)
		f.wantLog("Open with snapshots", snapshotsLine())
		f.wantMove("snapshots after an Open that logged them", v, with(10))
	})
}
