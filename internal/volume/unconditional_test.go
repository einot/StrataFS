package volume_test

// Test 39 of ADR 0067 §13, and the part of test 23 with the flag: the way of
// --allow-unconditional-root on a store that answers 501 (§8).

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"strata/internal/fsinfo"
	"strata/internal/volume"
)

// stored501 is Ours after the Put of the flag, which is not logged.
func stored501() reading {
	r := theAttempt
	r.quiet = true
	return r
}

// wantSameBytes checks that the last two writes sent one body: the Put sends the attempt of
// the PutIfMatch.
func (m *mount) wantSameBytes(what string) {
	m.t.Helper()
	bodies := m.sent.all()
	if n := len(bodies); n < 2 || !bytes.Equal(bodies[n-2], bodies[n-1]) {
		m.t.Errorf("%s: the last two of %d writes differ, want the bytes of the PutIfMatch in the Put (ADR 0067 §8)", what, n)
	}
}

// TestUnconditionalStores covers test 39 of ADR 0067 §13: the point that the Put stored is
// the base, and the next Swap follows it.
func TestUnconditionalStores(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		m := newMount(t, encrypted, unconditional)
		m.store.allowPut()
		for _, what := range []string{"the first point", "the second point"} {
			before := m.base
			m.store.scriptWrites(write501, writeStored)
			m.wantSwap(what, stored501(), []error{err501}, m.putIf(), reqFsinfo, reqPut, reqFsinfo)
			m.wantSameBytes(what)
			if r := m.v.Info().Retained; len(r) == 0 || r[0].Epoch != before.Epoch || r[0].File != before.Active {
				t.Errorf("%s: the retained roots are %+v, want the root of epoch %d first (ADR 0067 §8)", what, r, before.Epoch)
			}
			m.wantNothingToSettle(what)
		}
	})
}

// TestUnconditionalPutOnlyAfterUnchanged covers test 39 of ADR 0067 §13: with the flag, no
// Put follows another reply than a 501, nor another verdict than Unchanged. The fake fails
// the test for a Put.
func TestUnconditionalPutOnlyAfterUnchanged(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		for _, w := range replies() {
			for _, r := range readings() {
				if w.script.err == err501 && r.verdict == fsinfo.Unchanged {
					continue
				}
				wantReplyAndReading(t, encrypted, unconditional, w, r)
			}
		}
	})
}

// TestUnconditionalSecondRead covers test 39 of ADR 0067 §13: the read after the Put
// decides alone, whatever the Put gave. The attempt is open again, so a later read of it
// ends a doubt.
func TestUnconditionalSecondRead(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		for _, w := range []reply{
			{"no error", writeStored, nil},
			{"a lost reply", writeLost, []error{errReplyLost}},
			{"an error, and not stored", writeRefused, []error{errRefused}},
		} {
			for _, r := range readings() {
				if r.verdict == fsinfo.Ours {
					r = stored501()
				}
				what := "a Put with " + w.what + ", then " + r.what
				m := newMount(t, encrypted, unconditional)
				m.store.allowPut()
				m.store.scriptWrites(write501, w.script)
				m.store.hooks(nil, func(n int, _ request) {
					switch n {
					case 0:
						// The first read gives the base with another ETag, which the mount takes.
						m.put(m.base)
						_, m.etag = m.stored()
					case 2:
						r.set(m)
					}
				})
				writes := append([]error{err501}, w.errs...)
				e := m.wantSwap(what, r, writes, m.putIf(), reqFsinfo, reqPut, reqFsinfo)
				m.store.hooks(nil, nil)
				m.wantSameBytes(what)
				m.wantAfter(what, r, e)
			}
		}
	})
}

// TestUnconditionalCut covers test 39 of ADR 0067 §13: the context ends before and after
// each request. The Unchanged of the first read logs nothing, also if the context then
// stops the Put. It closes the attempt: if the PutIfMatch lands after that, it is Earlier.
func TestUnconditionalCut(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		canceled, read := context.Canceled, canceledRead()
		for _, tc := range []struct {
			what     string
			after    bool
			n        int
			requests int
			one      error
			beside   []error
			stored   bool
		}{
			{"in the PutIfMatch", false, 0, 2, volume.ErrInDoubt, []error{canceled, read}, false},
			{"after the PutIfMatch", true, 0, 2, volume.ErrInDoubt, []error{err501, read}, false},
			{"in the first read", false, 1, 2, volume.ErrInDoubt, []error{err501, read}, false},
			{"after the first read", true, 1, 2, volume.ErrNotStored, []error{err501, canceled}, false},
			{"in the Put", false, 2, 4, volume.ErrInDoubt, []error{err501, canceled, read}, false},
			{"after the Put", true, 2, 4, volume.ErrInDoubt, []error{err501, read}, true},
			{"in the second read", false, 3, 4, volume.ErrInDoubt, []error{err501, read}, true},
			{"after the second read", true, 3, 4, nil, nil, true},
		} {
			what := "the context ends " + tc.what
			m := newMount(t, encrypted, unconditional)
			m.store.allowPut()
			var lines []record
			if tc.after || tc.n > 0 {
				w := write501
				if tc.one == volume.ErrNotStored {
					w.landing = landsLater
				}
				m.store.scriptWrites(w)
				lines = append(lines, line(slog.LevelWarn, msgFlag))
			}
			if tc.one == volume.ErrInDoubt {
				lines = append(lines, line(slog.LevelError, msgUndecided, "our_epoch", "5", "err", read.Error()))
			}
			ctx, cancel := context.WithCancel(m.ctx)
			stop := func(n int, _ request) {
				if n == tc.n {
					cancel()
				}
			}
			if tc.after {
				m.store.hooks(nil, stop)
			} else {
				m.store.hooks(stop, nil)
			}
			requests := []string{m.putIf(), reqFsinfo, reqPut, reqFsinfo}[:tc.requests]
			err := m.v.Swap(ctx, activeRoot(1), 2)
			cancel()
			m.store.hooks(nil, nil)

			m.wantOne(what+": Swap", err, tc.one, tc.beside...)
			m.wantRequests(what+": Swap", requests...)
			m.wantLog(what+": Swap", lines...)
			attempt := m.opened(m.attempt())
			m.last = attempt.Epoch
			got, etag := m.stored()
			if stored := got.Attempt == attempt.Attempt; stored != tc.stored {
				t.Errorf("%s: the attempt is stored: %v, want %v (ADR 0067 §8)", what, stored, tc.stored)
			}
			if tc.one == nil {
				m.follow(got, etag)
			}
			m.wantBase(what + ": after Swap")

			switch tc.one {
			case volume.ErrInDoubt:
				then := theBase
				if tc.stored {
					then = theAttempt
				}
				m.wantSettle(what+", and another context", then)
			case volume.ErrNotStored:
				m.wantNothingToSettle(what)
				m.land()
				m.clock.move(quarter)
				m.wantRefresh(what+", and the PutIfMatch lands late", earlier, true)
				m.wantInfo(what+", and the PutIfMatch lands late", m.v.Info(), attempt)
			}
			m.wantNothingToSettle(what)
			m.wantStored(what + ", and the next point")
		}
	})
}

// TestUnconditionalLateWrite covers test 23 of ADR 0067 §13 with the flag: a Put that lands
// late is Earlier, no Put follows that verdict, and its root is retained.
func TestUnconditionalLateWrite(t *testing.T) {
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		m := newMount(t, encrypted, unconditional)
		m.store.allowPut()
		m.store.scriptWrites(write501, writeHeldBack)
		m.wantSwap("a Put that is delayed", theBase, []error{err501, errReplyLost}, m.putIf(), reqFsinfo, reqPut, reqFsinfo)
		late := m.opened(m.attempt())
		if _, err := m.store.land(); err != nil {
			t.Fatalf("the late Put = %v, want it stored", err)
		}

		m.store.scriptWrites(write501)
		m.wantSwap("after the late Put", earlier, []error{err501}, m.putIf(), reqFsinfo)
		m.wantInfo("after the late Put", m.v.Info(), late)

		m.store.scriptWrites(write501, writeStored)
		m.wantSwap("the point on the late one", stored501(), []error{err501}, m.putIf(), reqFsinfo, reqPut, reqFsinfo)
		m.wantRetained("the point on the late one", late)
	})
}
