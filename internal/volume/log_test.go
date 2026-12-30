package volume_test

// The log part of test 43 of ADR 0067 §13: each line of §9 for a writable mount, with its
// level, message and fields, written out here. The other tests compare the whole log of
// each call too. The line of a refused event is left out, since no reply of a store causes
// it.

import (
	"log/slog"
	"math"
	"testing"

	"strata/internal/volume"
)

// TestLogOfAWritableMount covers test 43 of ADR 0067 §13. strata-config has the ETag
// etag-1, and the fsinfo of the mount etag-2.
func TestLogOfAWritableMount(t *testing.T) {
	swap := func(m *mount) { m.v.Swap(m.ctx, activeRoot(1), 2) }
	idle := func(m *mount) {
		m.clock.move(quarter)
		m.v.Refresh(m.ctx)
	}
	// after calls Swap, whose write gives this reply. Then r is there.
	after := func(w writeScript, r reading) func(m *mount) {
		return func(m *mount) {
			m.store.scriptWrites(w)
			m.store.hooks(nil, func(n int, _ request) {
				if n == 0 {
					r.set(m)
				}
			})
			swap(m)
			m.store.hooks(nil, nil)
		}
	}
	notStored := line(slog.LevelWarn, "fsinfo is still the one this mount holds, so the doubt is over; the next point uses the ETag just read",
		"our_epoch", "5", "held_etag", "etag-2", "etag", "etag-3")
	const noAnswerText = "s3://volume-test: fsinfo cannot be read: the fake store answers 500"
	raised := ofLevelTwo("a higher epoch", higherEpoch, nil)

	for _, tc := range []struct {
		what  string
		allow bool
		act   func(m *mount)
		want  []record
	}{
		{"a point that is stored", false, swap, nil},
		{"Ours", false, after(writeLost, theAttempt), []record{
			line(slog.LevelInfo, "a write of fsinfo whose outcome was in doubt was stored", "epoch", "6"),
		}},
		{"Unchanged", false, after(writeRefused, theBase), []record{notStored}},
		{"Unchanged in Known", false, idle, nil},
		{"Earlier", false, after(writeRefused, earlier), []record{
			line(slog.LevelWarn, "an earlier write of fsinfo by this mount was stored late; the next point follows it",
				"our_epoch", "5", "their_epoch", "8"),
		}},
		{"Older", false, after(writeRefused, older), []record{
			line(slog.LevelError, "fsinfo is older than the one this mount holds; the mount stores nothing until a read shows something else",
				"our_epoch", "5", "their_epoch", "4", "writer", "writer/4"),
		}},
		{"Theirs, an fsinfo", false, after(writeRefused, theirs), []record{
			line(slog.LevelError, "another writer has written this bucket; copy what this mount has not stored before you stop it, and stop the other writer before you mount again",
				"our_epoch", "5", "their_epoch", "6", "writer", "writer/6"),
		}},
		{"Theirs, no object", false, func(m *mount) {
			m.store.remove(fsinfoKey)
			idle(m)
		}, []record{line(slog.LevelError, "fsinfo is gone; this mount stores nothing more", "our_epoch", "5")}},
		{"Theirs, a higher level", false, func(m *mount) {
			raised.set(m)
			idle(m)
		}, []record{
			line(slog.LevelError, "the level of the filesystem was raised; this mount stores nothing more", "our_epoch", "5", "err",
				"the filesystem has level 2, and this release of strata knows levels up to 1; use a release that knows level 2, or mount with --read-only"),
		}},
		{"no verdict, in doubt", false, after(writeRefused, noAnswer), []record{
			line(slog.LevelError, "fsinfo is in doubt, and the read that would settle it decided nothing", "our_epoch", "5", "err", noAnswerText),
		}},
		{"no verdict, in Known", false, func(m *mount) {
			noAnswer.set(m)
			idle(m)
		}, []record{line(slog.LevelWarn, "fsinfo could not be read again", "our_epoch", "5", "err", noAnswerText)}},
		{"a 501 with the flag", true, func(m *mount) {
			m.store.allowPut()
			m.store.scriptWrites(write501, writeStored)
			swap(m)
		}, []record{line(slog.LevelWarn, "the store lacks conditional writes; concurrent mounts are unsafe")}},
		{"two 501s with the flag", true, func(m *mount) {
			m.store.allowPut()
			m.store.scriptWrites(write501, writeStored, write501, writeStored)
			swap(m)
			swap(m)
		}, []record{
			line(slog.LevelWarn, "the store lacks conditional writes; concurrent mounts are unsafe"),
			line(slog.LevelWarn, "the store lacks conditional writes; concurrent mounts are unsafe"),
		}},
		{"a 501 without the flag", false, after(write501, theBase), []record{
			line(slog.LevelError, "the store does not support conditional writes, and this mount may not write fsinfo unconditionally", "our_epoch", "5"),
			notStored,
		}},
	} {
		t.Run(tc.what, func(t *testing.T) {
			each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
				m := newMount(t, encrypted, func(o *volume.Options) { o.AllowUnconditional = tc.allow })
				tc.act(m)
				m.wantLog(tc.what, tc.want...)
			})
		})
	}

	t.Run("no epoch is left", func(t *testing.T) {
		f := newFilesystem(t, false)
		f.put(f.info(math.MaxInt64))
		m := f.mount(nil)
		swap(m)
		m.wantLog("no epoch is left", line(slog.LevelError,
			"fsinfo has the last epoch, so this filesystem can store nothing more; copy its files into a new one",
			"our_epoch", "9223372036854775807"))
	})
}
