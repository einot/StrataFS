package volume_test

// Tests 17 and 20 of ADR 0067 §13 for Run with --allow-unconditional-root: the Put that
// follows a 501 and a read that finds nothing (§6), and what such a Put does if it lands
// late (§8).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"strata/internal/seal"
	"strata/internal/volume"
)

// wantOneBody checks that the PutIfMatch and the Put of this key sent the same bytes.
func (c *creation) wantOneBody(key string) {
	c.b.t.Helper()
	bodies := c.s.writesOf(key)
	if len(bodies) != 2 || !bytes.Equal(bodies[0], bodies[1]) {
		c.b.t.Errorf("%s: %d writes of %s were sent, want two of the same bytes (ADR 0067 §6)", c.what, len(bodies), key)
	}
}

// putReplies are those of the Put of the flag.
func putReplies() []reply {
	return []reply{
		{"no error", writeStored, nil},
		{"a lost reply", writeLost, []error{errReplyLost}},
		{"an error, and not stored", writeRefused, []error{errRefused}},
		{"no reply, and held back", writeHeldBack, []error{errReplyLost}},
	}
}

// TestRunWithTheFlag covers test 20 of ADR 0067 §13: a creation on a store that answers 501
// to every conditional write.
func TestRunWithTheFlag(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		b := newRunBucket(t, encrypted)
		b.store.allowPut()
		c := b.judged("a store that answers 501", false, allowUnconditional)
		c.s.scriptWriteAt(1, write501)
		c.s.scriptWriteAt(6, write501)
		config := c.wantCreated(flagRequests...)
		c.wantContent(config)
		c.wantOneBody(configKey)
		c.wantOneBody(fsinfoKey)
	})
}

// TestRunPutsConfig covers test 20 of ADR 0067 §13 for the Put of strata-config: each reply
// to it, with each result of the second read (§6).
func TestRunPutsConfig(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		for _, w := range putReplies() {
			for _, x := range configFinds() {
				b := newRunBucket(t, encrypted)
				b.store.allowPut()
				b.store.leaveHeld()
				c := b.judged(fmt.Sprintf("the Put of strata-config gets %s, and the read finds %s", w.what, x.what), false, allowUnconditional)
				c.s.scriptWriteAt(1, write501)
				c.s.scriptWriteAt(3, w.script)
				c.s.afterNumber(3, func() { x.set(c, 4) })
				config, err := c.run(b.ctx)
				if want, stops := configStep.afterPut(c, w, x); stops {
					c.wantStop(config, err, want)
					c.wantRequests(flagThenCreates[:4]...)
				} else {
					c.wantSuccess(config, err)
					c.wantRequests(flagThenCreates...)
				}
				c.wantOneBody(configKey)
			}
		}
	})
}

// TestRunPutsFsinfo covers test 20 of ADR 0067 §13 for the Put of fsinfo: each reply to it,
// with each result of the second read (§6).
func TestRunPutsFsinfo(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		for _, w := range putReplies() {
			for _, x := range fsinfoFinds() {
				b := newResumable(t, encrypted)
				b.store.allowPut()
				b.store.leaveHeld()
				c := b.judged(fmt.Sprintf("the Put of fsinfo gets %s, and the read finds %s", w.what, x.what), true, allowUnconditional)
				c.s.scriptWriteAt(2, write501)
				c.s.scriptWriteAt(4, w.script)
				c.s.afterNumber(4, func() { x.set(c, 5) })
				config, err := c.run(b.ctx)
				if want, stops := fsinfoStep.afterPut(c, w, x); stops {
					c.wantStop(config, err, want)
				} else {
					c.wantSuccess(config, err)
				}
				c.wantRequests(flagResumes...)
				c.wantOneBody(fsinfoKey)
			}
		}
	})
}

// TestRunCutWithTheFlag covers test 17 of ADR 0067 §13 for the way of the flag: the context
// ends before and after a request, and the way on. Each PutIfMatch gives a 501.
func TestRunCutWithTheFlag(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		canceled := context.Canceled
		config, info := configUnread(canceled), canceledRead()
		for _, tc := range []runCut{
			{"before Run", 0, false, 13, []error{canceled}, 0},
			{"after the first read of strata-config", 2, true, 13, []error{err501, canceled}, 2},
			{"in the Put of strata-config", 3, false, 15, []error{err501, canceled, config}, 4},
			{"after the Put of strata-config", 3, true, 15, []error{err501, config}, 4},
			{"in the second read of strata-config", 4, false, 15, []error{err501, config}, 4},
			{"after the first read of fsinfo", 7, true, 19, []error{err501, canceled}, 7},
			{"in the Put of fsinfo", 8, false, 21, []error{err501, canceled, info}, 9},
			{"after the Put of fsinfo", 8, true, 21, []error{err501, info}, 9},
			{"in the second read of fsinfo", 9, false, 21, []error{err501, info}, 9},
			{"after the second read of fsinfo", 9, true, 0, nil, 9},
		} {
			b := newRunBucket(t, encrypted)
			b.store.allowPut()
			c := b.judged("with the flag, the context ends "+tc.what, false, allowUnconditional)
			c.s.scriptWriteAt(1, write501)
			c.s.scriptWriteAt(6, write501)
			c.wantCut(tc, flagRequests)
		}

		b := newResumable(t, encrypted)
		b.store.allowPut()
		b.judged("with the flag, the context ends before Run with Resume", true, allowUnconditional).
			wantCut(runCut{number: 0, text: 17, why: []error{canceled}}, flagResumes)
	})
}

// TestRunAfterUnsupported covers test 20 of ADR 0067 §13: after text 16, a new run with the
// flag makes the filesystem, and after text 22, --resume with the flag. The store gives 501
// to every conditional write.
func TestRunAfterUnsupported(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		b := newRunBucket(t, encrypted)
		c := b.judged("a store that answers 501", false, nil)
		c.s.scriptWriteAt(1, write501)
		c.wantStopped(b.ctx, stopped(16), createRequests[:2]...)
		b.store.allowPut()
		c = b.judged("a new run with the flag", false, allowUnconditional)
		c.s.scriptWriteAt(1, write501)
		c.s.scriptWriteAt(6, write501)
		c.wantCreated(flagRequests...)

		b = newResumable(t, encrypted)
		c = b.judged("a store that answers 501, with Resume", true, nil)
		c.s.scriptWriteAt(2, write501)
		c.wantStopped(b.ctx, stopped(22), resumeInDoubt...)
		b.store.allowPut()
		c = b.judged("--resume with the flag", true, allowUnconditional)
		c.s.scriptWriteAt(2, write501)
		c.wantCreated(flagResumes...)
	})
}

// TestRunLatePutOfConfig covers test 20 of ADR 0067 §13 for text 15: the Put of run 1 lands
// after run 2 has made a filesystem. Nothing opens until the strata-config of run 2 is back.
// The other results of the second read are in TestRunPutsConfig.
func TestRunLatePutOfConfig(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		b := newRunBucket(t, encrypted)
		b.store.allowPut()
		c := b.judged("a Put of strata-config that lands late", false, allowUnconditional)
		c.s.scriptWriteAt(1, write501)
		c.s.scriptWriteAt(3, writeHeldBack)
		c.wantStopped(b.ctx, stopped(15, err501, errReplyLost), flagThenCreates[:4]...)

		config := b.judged("a second run", false, nil).wantCreated(createRequests...)
		saved, _, _ := b.store.object(configKey)
		b.land(c.what, nil)
		if now, _, _ := b.store.object(configKey); !bytes.Equal(now, c.lastWrite(configKey)) {
			t.Fatal("the late Put did not replace strata-config in this test")
		}
		f := b.filesystem()
		if v, err := f.open(f.ctx, writable); v != nil || !errors.Is(err, seal.ErrOtherConfig) {
			t.Errorf("Open after the late Put gives a Volume: %v, and the error %v, want one that matches seal.ErrOtherConfig (ADR 0067 §6)", v != nil, err)
		}
		b.store.set(configKey, saved)
		b.wantOpens("the saved strata-config is back", config)
	})
}

// TestRunLatePutOfFsinfo covers test 20 of ADR 0067 §13 for text 21: the Put of run 1 lands
// after --resume has finished the creation and a mount runs (§8). It has epoch 1. A mount
// that has stored a point finds it older. One that has stored none finds another writer.
func TestRunLatePutOfFsinfo(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		for _, stored := range []bool{true, false} {
			b := newRunBucket(t, encrypted)
			b.store.allowPut()
			c := b.judged(fmt.Sprintf("a Put of fsinfo that lands late, and a mount that has stored a point %v", stored), false, allowUnconditional)
			c.s.scriptWriteAt(4, write501)
			c.s.scriptWriteAt(6, writeHeldBack)
			c.wantStopped(b.ctx, stopped(21, err501, errReplyLost),
				reqPutConfig, reqConfig, reqPutBlock, reqPutFsinfo, reqFsinfo, reqPut, reqFsinfo)

			b.judged(c.what+", --resume", true, nil).wantCreated(resumeRequests...)
			f := b.filesystem()
			m := f.mount(nil)
			then := theirs
			if stored {
				m.wantStored(c.what)
				then = older
			}
			b.land(c.what, nil)
			e := m.wantSwap(c.what, then, []error{err412}, m.putIf(), reqFsinfo)
			want := volume.ErrDiverged
			if stored {
				want = volume.ErrInDoubt
			}
			if e.one != want {
				t.Errorf("%s: this test expects %v, want %v (ADR 0067 §8)", c.what, e.one, want)
			}

			late := f.opened(c.lastWrite(fsinfoKey))
			if got := f.mustOpen(writable).Info(); got.Epoch != 1 || got.Attempt != late.Attempt {
				t.Errorf("%s: a new Open gives epoch %d, want 1 and the attempt of the late Put (ADR 0067 §8)", c.what, got.Epoch)
			}
		}
	})
}
