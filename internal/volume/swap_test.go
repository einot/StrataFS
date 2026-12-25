package volume_test

// Tests 22, 38, 40 and 44 of ADR 0067 §13: what Swap writes, what it returns for each reply
// and each read, and what Volume keeps after it (§8).

import (
	"context"
	"log/slog"
	"math"
	"strings"
	"testing"
	"time"

	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/volume"
)

var onlyWritable = []mode{writable}

// TestSwapStores covers test 38 of ADR 0067 §13 for a reply with an ETag: no read follows,
// and the attempt is the next base.
func TestSwapStores(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		m := newMount(t, encrypted, nil)
		for _, what := range []string{"the first point", "the second point", "the third point"} {
			before := m.v.Info()
			was := cloneInfo(before)
			m.wantStored(what)
			m.wantInfo(what+": the Info from before", before, was)
			m.wantNothingToSettle(what)
		}
	})
}

// TestSwapReplies covers tests 22 and 38 of ADR 0067 §13: each reply that has no ETag, with
// each result of the read, and the calls after it. The fake fails the test for a Put.
func TestSwapReplies(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		for _, w := range replies() {
			for _, r := range readings() {
				wantReplyAndReading(t, encrypted, nil, w, r)
			}
		}
	})
}

// TestSwapInDoubt covers step 2 of Swap in ADR 0067 §8, for tests 22 and 38 of §13: it
// reads once, and writes only if the doubt ends. No error of an earlier write is there.
func TestSwapInDoubt(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		for _, r := range readings() {
			what := "in doubt, then " + r.what
			m := newMount(t, encrypted, nil)
			m.doubt()
			r.set(m)
			switch r.verdict {
			case fsinfo.Ours, fsinfo.Unchanged, fsinfo.Earlier:
				e := m.judge(r, false)
				m.wantStoredAfter(what, e.lines, reqFsinfo)
				m.wantNothingToSettle(what)
			default:
				e := m.wantSwap(what, r, nil, reqFsinfo)
				m.wantAfter(what, r, e)
			}
		}
	})
}

// TestSwapWithAnEndedContext covers test 40 of ADR 0067 §13: nothing is sent, no epoch is
// used, and the mount stays Known.
func TestSwapWithAnEndedContext(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		m := newMount(t, encrypted, nil)
		ctx, cancel := context.WithCancel(m.ctx)
		cancel()
		err := m.v.Swap(ctx, activeRoot(1), 2)
		m.wantOne("Swap with an ended context", err, volume.ErrNotStored, context.Canceled)
		m.wantRequests("Swap with an ended context")
		m.wantBase("after Swap with an ended context")
		m.wantLog("Swap with an ended context")
		m.wantNothingToSettle("after an ended context")
		m.wantStored("after an ended context")
	})
}

// TestSwapWhoseContextEnds covers test 40 of ADR 0067 §13: the context ends in the write,
// so the read fails too. Settle with another context ends the doubt.
func TestSwapWhoseContextEnds(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		for _, tc := range []struct {
			what    string
			scripts []writeScript
			before  bool // the write itself finds the ended context
			err     error
			then    reading
		}{
			{"a write that was stored", []writeScript{writeLost}, false, errReplyLost, theAttempt},
			{"a write that was not stored", []writeScript{writeRefused}, false, errRefused, theBase},
			{"a write that the context stops", nil, true, context.Canceled, theBase},
		} {
			m := newMount(t, encrypted, nil)
			ctx, cancel := context.WithCancel(m.ctx)
			stop := func(n int, _ request) {
				if n == 0 {
					cancel()
				}
			}
			m.store.scriptWrites(tc.scripts...)
			if tc.before {
				m.store.hooks(stop, nil)
			} else {
				m.store.hooks(nil, stop)
			}
			put := m.putIf()
			err := m.v.Swap(ctx, activeRoot(1), 2)
			cancel()
			m.store.hooks(nil, nil)

			read := canceledRead()
			m.wantOne(tc.what+": Swap", err, volume.ErrInDoubt, tc.err, read)
			m.wantRequests(tc.what+": Swap", put, reqFsinfo)
			m.wantBase(tc.what + ": in doubt")
			m.wantLog(tc.what+": Swap", line(slog.LevelError, msgUndecided, "our_epoch", "5", "err", read.Error()))
			m.last = m.opened(m.attempt()).Epoch

			m.wantSettle(tc.what+", with another context", tc.then)
			m.wantNothingToSettle(tc.what)
			m.wantStored(tc.what + ", and the next point")
		}
	})
}

// TestSwapOrder covers the order of the steps of Swap in ADR 0067 §8, for test 40 of §13: a
// divergence and a doubt come before the context.
func TestSwapOrder(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		ended, end := context.WithCancel(context.WithValue(context.Background(), marker{}, true))
		end()

		what := "in doubt, with an ended context"
		m := newMount(t, encrypted, nil)
		m.doubt()
		read := canceledRead()
		m.store.begin()
		m.wantOne(what+": Swap", m.v.Swap(ended, activeRoot(1), 2), volume.ErrInDoubt, read)
		m.wantRequests(what+": Swap", reqFsinfo)
		m.wantBase(what)
		m.wantLog(what+": Swap", line(slog.LevelError, msgUndecided, "our_epoch", "5", "err", read.Error()))
		m.wantSettle(what, theBase)
		m.wantStored(what + ", and the next point")

		what = "diverged, with an ended context"
		m = newMount(t, encrypted, nil)
		theirs.set(m)
		m.wantSwap("another writer", theirs, []error{err412}, m.putIf(), reqFsinfo)
		m.store.begin()
		m.wantOne(what+": Swap", m.v.Swap(ended, activeRoot(1), 2), volume.ErrDiverged)
		m.wantRequests(what + ": Swap")
		m.wantBase(what)
		m.wantLog(what + ": Swap")

		what = "in doubt, and the context ends after the settling read"
		m = newMount(t, encrypted, nil)
		m.doubt()
		theBase.set(m)
		ctx, cancel := context.WithCancel(m.ctx)
		defer cancel()
		m.store.hooks(nil, func(n int, _ request) {
			if n == 0 {
				cancel()
			}
		})
		m.store.begin()
		err := m.v.Swap(ctx, activeRoot(1), 2)
		m.store.hooks(nil, nil)
		e := m.judge(theBase, false)
		m.wantOne(what+": Swap", err, volume.ErrNotStored, context.Canceled)
		m.wantRequests(what+": Swap", reqFsinfo)
		m.wantBase(what)
		m.wantLog(what+": Swap", e.lines...)
		m.wantNothingToSettle(what)
		m.wantStored(what + ", and the next point")
	})
}

// TestSwapWithoutAnEpoch covers ErrNoEpoch, for test 40 of ADR 0067 §13. The epoch before
// the last can still be followed. An attempt that was not stored uses the last epoch too.
func TestSwapWithoutAnEpoch(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		wantNoEpoch := func(what string, m *mount, ours uint64) {
			t.Helper()
			for range 2 {
				m.store.begin()
				m.wantOne(what+": Swap", m.v.Swap(m.ctx, activeRoot(1), 2), volume.ErrNoEpoch)
				m.wantRequests(what + ": Swap")
				m.wantBase(what + ": after Swap")
				m.wantLog(what+": Swap", line(slog.LevelError, volume.ErrNoEpoch.Error(), "our_epoch", number(ours)))
				m.wantNothingToSettle(what)
			}
		}
		f := newFilesystem(t, encrypted)
		f.put(f.info(math.MaxInt64 - 1))
		m := f.mount(nil)
		m.wantStored("the last epoch")
		wantNoEpoch("a base with the last epoch", m, math.MaxInt64)

		f = newFilesystem(t, encrypted)
		f.put(f.info(math.MaxInt64 - 1))
		m = f.mount(nil)
		m.store.scriptWrites(writeRefused)
		m.wantSwap("the last epoch, not stored", theBase, []error{errRefused}, m.putIf(), reqFsinfo)
		wantNoEpoch("an attempt that used the last epoch", m, math.MaxInt64-1)
	})
}

// TestSwapRefusesItsArguments covers ErrInvalid, for test 40 of ADR 0067 §13. No epoch is
// used.
func TestSwapRefusesItsArguments(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		m := newMount(t, encrypted, nil)
		noInodes := activeRoot(1)
		noInodes.Inodes = 0
		for _, tc := range []struct {
			what   string
			active inode.FileRecord
			change uint64
		}{
			{"the zero active root", inode.FileRecord{}, 2},
			{"an active root of 0 inodes", noInodes, 2},
			{"change 2^63", activeRoot(1), 1 << 63},
		} {
			m.store.begin()
			m.wantOne(tc.what+": Swap", m.v.Swap(m.ctx, tc.active, tc.change), volume.ErrInvalid)
			m.wantRequests(tc.what)
			m.wantBase(tc.what)
			m.wantLog(tc.what)
		}
		m.wantStored("after what was refused")
	})
}

// TestSwapOfAReadOnlyVolume covers test 40 of ADR 0067 §13: Swap is ErrInvalid, and Settle
// has nothing to do. Neither sends a request.
func TestSwapOfAReadOnlyVolume(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, how mode) {
		f := newFilesystem(t, encrypted)
		f.put(f.info(5))
		m := &mount{filesystem: f, v: f.mustOpen(how)}
		m.follow(f.stored())
		f.wantLog("Open")
		f.store.begin()
		m.wantOne("Swap of a read-only Volume", m.v.Swap(m.ctx, activeRoot(1), 2), volume.ErrInvalid)
		m.wantOne("Settle of a read-only Volume", m.v.Settle(m.ctx), nil)
		m.wantRequests("Swap and Settle of a read-only Volume")
		m.wantBase("a read-only Volume")
		m.wantLog("Swap and Settle of a read-only Volume")
	})
}

// TestSwapContent covers test 44 of ADR 0067 §13, from the bodies that were sent.
func TestSwapContent(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		f := newFilesystem(t, encrypted)
		i := f.info(5)
		i.Change = 40
		f.put(i)
		m := f.mount(nil)
		var sent []*fsinfo.Info
		for n, tc := range []struct{ change, want uint64 }{{39, 40}, {41, 41}, {0, 41}, {50, 50}} {
			m.clock.move(time.Duration(n+1) * 12_345)
			root := activeRoot(byte(100 + n))
			if err := m.v.Swap(m.ctx, root, tc.change); err != nil {
				t.Fatalf("Swap %d = %v, want nil (ADR 0067 §8)", n, err)
			}
			got := m.opened(m.attempt())
			sent = append(sent, got)
			if got.Change != tc.want {
				t.Errorf("Swap %d with change %d sends %d, want %d, the higher of it and the base's (ADR 0067 §8)", n, tc.change, got.Change, tc.want)
			}
			if want := m.clock.Now().UnixNano(); got.Time != want {
				t.Errorf("Swap %d sends the time %d, want %d (ADR 0067 §4, §8)", n, got.Time, want)
			}
			if got.Active != root {
				t.Errorf("Swap %d sends the active root %+v, want %+v (ADR 0067 §8)", n, got.Active, root)
			}
			if got.Label != "host/1" {
				t.Errorf("Swap %d sends the label %q, want %q (ADR 0067 §8)", n, got.Label, "host/1")
			}
			for before, other := range sent[:n] {
				if got.Attempt == other.Attempt {
					t.Errorf("Swaps %d and %d have one attempt, want one for each (ADR 0067 §4)", before, n)
				}
				if got.Writer != other.Writer {
					t.Errorf("Swaps %d and %d have two writers, want one for each mount (ADR 0067 §4)", before, n)
				}
			}
		}

		second := f.mount(nil)
		second.wantStored("a point of a second Volume")
		if second.opened(second.attempt()).Writer == sent[0].Writer {
			t.Error("two Volumes have one writer, want one for each (ADR 0067 §4)")
		}
	})
}

// TestSwapLabel covers the label of test 44 of ADR 0067 §13.
func TestSwapLabel(t *testing.T) {
	for _, tc := range []struct{ given, want string }{
		{"", ""},
		{"a host with spaces/123", "a host with spaces/123"},
		{"h\u00f6st/1", "h??st/1"},
		{"a\nb\x00\x7f\xff", "a?b???"},
		{strings.Repeat("a", 64), strings.Repeat("a", 64)},
		{strings.Repeat("a", 63) + "\u00f6", strings.Repeat("a", 63) + "?"},
		{strings.Repeat("a", 65), strings.Repeat("a", 64)},
	} {
		m := newMount(t, false, func(o *volume.Options) { o.Label = tc.given })
		if err := m.v.Swap(m.ctx, activeRoot(1), 2); err != nil {
			t.Errorf("Swap with the label %q = %v, want nil (ADR 0067 §12)", tc.given, err)
			continue
		}
		if got := m.opened(m.attempt()).Label; got != tc.want {
			t.Errorf("Swap with the label %q sends %q, want %q (ADR 0067 §12)", tc.given, got, tc.want)
		}
	}
}
