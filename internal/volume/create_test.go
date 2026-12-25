package volume_test

// Tests 16 and 17 of ADR 0067 §13 for Run, and test 20 without the flag: what a creation
// stores, one that is cut at each request, and each reply to its two conditional writes.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/fsinfo"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/volume"
)

// TestRunArguments covers test 16 of ADR 0067 §13: a wrong key argument gives its error as
// it is, a zero Config, and no request (§12).
func TestRunArguments(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		for _, resume := range []bool{false, true} {
			b := newRunBucket(t, encrypted)
			if resume {
				b = newResumable(t, encrypted)
			}
			c := b.judged(fmt.Sprintf("a wrong key argument, resume %v", resume), resume, nil)
			var key *seal.Key
			want := seal.ErrNoKey
			if !encrypted {
				key, want = newKey(t, randomKey(t)), volume.ErrInvalid
			}
			config, err := c.made.Run(b.ctx, key)
			if err != want || config != (seal.Config{}) {
				t.Errorf("%s: Run = %+v, %v, want the zero Config and %q itself (ADR 0067 §12)", c.what, config, err, want)
			}
			c.wantRequests()
		}
	})
}

// TestRunWithoutAKeyYet covers test 16 of ADR 0067 §13 for --generate-key: JudgeCreation
// takes a nil key, and Run does not.
func TestRunWithoutAKeyYet(t *testing.T) {
	b := newRunBucket(t, true)
	c := b.prepare("no key yet", false, nil)
	c.keyless = true
	c.mustJudge()
	config, err := c.made.Run(b.ctx, nil)
	if err != seal.ErrNoKey || config != (seal.Config{}) {
		t.Errorf("Run without a key = %+v, %v, want the zero Config and seal.ErrNoKey itself (ADR 0067 §12)", config, err)
	}
	c.wantRequests()
	c.wantCreated(createRequests...)
}

// TestRunKey covers ADR 0067 §12 for test 16 of §13: a Creation does not keep the key of
// JudgeCreation, and Run does not destroy its own. A destroyed key sends nothing.
func TestRunKey(t *testing.T) {
	for _, resume := range []bool{false, true} {
		b, requests := newRunBucket(t, true), createRequests
		if resume {
			b, requests = newResumable(t, true), resumeRequests
		}
		c := b.judged(fmt.Sprintf("a destroyed key, resume %v", resume), resume, nil)
		key := c.newKey()
		c.destroy(key, "NewKey")
		config, err := c.made.Run(b.ctx, key)
		if !errors.Is(err, seal.ErrKeySpent) || !strings.HasPrefix(err.Error(), theName+": ") || config != (seal.Config{}) {
			t.Errorf("%s: Run = %+v, %v, want the zero Config, and seal.ErrKeySpent after %q (ADR 0067 §6)", c.what, config, err, theName+": ")
		}
		c.wantRequests()

		// mustJudge has destroyed its key, and wantCreated checks that Run has not.
		c.what = fmt.Sprintf("a second key of the same bytes, resume %v", resume)
		c.wantCreated(requests...)
	}
}

// TestRunWithAWrongChunkSize covers test 16 of ADR 0067 §13 for a strata-config that cannot
// be made (§6).
func TestRunWithAWrongChunkSize(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		const wrong = 4097
		b := newRunBucket(t, encrypted)
		c := b.judged("a chunk size of 4097", false, func(o *volume.CreateOptions) { o.MaxChunk = wrong })
		var want error
		if encrypted {
			_, want = seal.NewKeyedConfig(wrong, seal.CompressionNone, c.newKey())
		} else {
			_, want = seal.NewPlainConfig(wrong, seal.CompressionNone)
		}
		if want == nil {
			t.Fatal("a max-chunk of 4097 is accepted (ADR 0062 §6)")
		}
		config, err := c.run(b.ctx)
		if err == nil || err.Error() != theName+": "+want.Error() || config != (seal.Config{}) {
			t.Errorf("%s: Run = %+v, %v, want the zero Config and %q (ADR 0067 §6)", c.what, config, err, theName+": "+want.Error())
		}
		c.wantRequests()
	})
}

// TestRunWithAWrongCompression covers test 16 of ADR 0067 §13 for a compression that seal
// refuses (ADR 0073 §14). JudgeCreation does not judge it without Resume. A wrong chunk size
// is named first.
func TestRunWithAWrongCompression(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		for _, wrong := range []seal.Compression{3, 255} {
			for _, size := range []uint32{maxChunk, 4097} {
				b := newRunBucket(t, encrypted)
				what := fmt.Sprintf("Compression(%d) and a chunk size of %d", uint8(wrong), size)
				c := b.judged(what, false, func(o *volume.CreateOptions) { o.Compression, o.MaxChunk = wrong, size })
				var want error
				if encrypted {
					_, want = seal.NewKeyedConfig(size, wrong, c.newKey())
				} else {
					_, want = seal.NewPlainConfig(size, wrong)
				}
				if want == nil {
					t.Fatalf("%s: seal accepts it (ADR 0073 §14)", what)
				}
				config, err := c.run(b.ctx)
				if err == nil || err.Error() != theName+": "+want.Error() || config != (seal.Config{}) {
					t.Errorf("%s: Run = %+v, %v, want the zero Config and %q (ADR 0067 §6)", what, config, err, theName+": "+want.Error())
				}
				c.wantRequests()
			}
		}
	})
}

// wantCompression checks that the Config of a Run and the stored strata-config have this
// word (ADR 0073 §6).
func (c *creation) wantCompression(config seal.Config, want seal.Compression, word string) {
	c.b.t.Helper()
	if config.Compression != want {
		c.b.t.Errorf("%s: Run gives the Config %+v, want compression %s (ADR 0067 §12, ADR 0073 §6)", c.what, config, word)
	}
	object, _, ok := c.b.store.object(configKey)
	if !ok || !strings.Contains(string(object), "\ncompression "+word+"\n") {
		c.b.t.Errorf("%s: the stored strata-config is %q, want the line %q (ADR 0073 §6)", c.what, object, "compression "+word)
	}
}

// TestRunCompression covers property 26 of ADR 0073 §16 and test 16 of ADR 0067 §13: the
// default of each mode, and each given word.
func TestRunCompression(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		byDefault, defaultWord := seal.CompressionDeflate, "deflate"
		if encrypted {
			byDefault, defaultWord = seal.CompressionNone, "none"
		}
		for _, tc := range []struct {
			given, want seal.Compression
			word        string
		}{
			{0, byDefault, defaultWord},
			{seal.CompressionNone, seal.CompressionNone, "none"},
			{seal.CompressionDeflate, seal.CompressionDeflate, "deflate"},
		} {
			b := newRunBucket(t, encrypted)
			c := b.judged(fmt.Sprintf("Compression(%d)", uint8(tc.given)), false, func(o *volume.CreateOptions) { o.Compression = tc.given })
			config := c.wantCreated(createRequests...)
			c.wantCompression(config, tc.want, tc.word)
			c.wantContent(config)
		}
	})
}

// TestRunResumesTheCompression covers property 26 of ADR 0073 §16 with Resume: the word of
// strata-config stays, also if it is not the default of the mode (ADR 0073 §6).
func TestRunResumesTheCompression(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		for has, word := range map[seal.Compression]string{seal.CompressionNone: "none", seal.CompressionDeflate: "deflate"} {
			for _, given := range []seal.Compression{0, has} {
				b := newRunBucket(t, encrypted)
				b.store.set(configKey, b.newConfigWith(maxChunk, has))
				c := b.judged(fmt.Sprintf("--resume with a strata-config of %s, Compression(%d)", word, uint8(given)), true, func(o *volume.CreateOptions) {
					o.Compression = given
				})
				config := c.wantCreated(resumeRequests...)
				c.wantCompression(config, has, word)
				c.wantContent(config)
			}
		}
	})
}

// TestRunCreates covers tests 16 and 17 of ADR 0067 §13 for a creation that nothing stops:
// its requests, all that it stores, and that the filesystem opens (§6). The clock moves on
// at each call, so the times show that it was read once.
func TestRunCreates(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		for _, resume := range []bool{false, true} {
			for _, size := range []uint32{0, 4 << 20} {
				want := size
				if size == 0 {
					want = maxChunk
				}
				b, requests := newRunBucket(t, encrypted), createRequests
				if resume {
					b.store.set(configKey, b.newConfig(want))
					requests = resumeRequests
				}
				c := b.judged(fmt.Sprintf("resume %v, a chunk size of %d", resume, size), resume, func(o *volume.CreateOptions) {
					o.MaxChunk = size
					o.Now = func() time.Time {
						b.clock.move(time.Second)
						return b.clock.Now()
					}
				})
				before := b.clock.Now().UnixNano()
				config := c.wantCreated(requests...)
				after := b.clock.Now().UnixNano()
				if config.MaxChunk != want || config.Encrypted != encrypted {
					t.Errorf("%s: Run gives the Config %+v, want a max-chunk of %d and encrypted %v (ADR 0067 §12)", c.what, config, want, encrypted)
				}
				info, _ := c.wantContent(config)
				if info.Time <= before || info.Time > after {
					t.Errorf("%s: the time is %d, want one above %d and at most %d (ADR 0067 §6)", c.what, info.Time, before, after)
				}

				b.store.remove(fsinfoKey)
				b.judged(c.what+", and then without fsinfo", true, nil)
			}
		}
	})
}

// TestRunTwice covers "Each Run is a run of its own" of ADR 0067 §12, for tests 16 and 20 of
// §13. The second run in one bucket finds the first. In a bucket that is empty again, it
// makes a filesystem with another id, writer, attempt and generation.
func TestRunTwice(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		for _, resume := range []bool{false, true} {
			b, requests := newRunBucket(t, encrypted), createRequests
			second, secondRequests := stopped(12), createRequests[:2]
			if resume {
				b, requests = newResumable(t, encrypted), resumeRequests
				second, secondRequests = stopped(18), resumeInDoubt
			}
			c := b.judged(fmt.Sprintf("two runs of one Creation, resume %v", resume), resume, nil)
			config := c.wantCreated(requests...)
			first := c.identityOf(config)
			blockKey := c.blockRef().Key()

			c.s.restart()
			c.wantStopped(b.ctx, second, secondRequests...)
			b.wantOpens(c.what, config)

			b.store.remove(fsinfoKey)
			b.store.remove(blockKey)
			if !resume {
				b.store.remove(configKey)
			}
			c.s.restart()
			config = c.wantCreated(requests...)
			then := c.identityOf(config)
			if sameID := first.id == then.id; sameID != resume {
				t.Errorf("%s: the two filesystems have one id: %v, want %v (ADR 0067 §12)", c.what, sameID, resume)
			}
			if first.writer == then.writer || first.attempt == then.attempt || first.generation == then.generation {
				t.Errorf("%s: the two runs have\n%+v and\n%+v, want another writer, attempt and generation (ADR 0067 §12)",
					c.what, first, then)
			}
		}
	})
}

// runIdentity is what each run draws for itself.
type runIdentity struct {
	id              [32]byte
	writer, attempt fsinfo.ID
	generation      uint64
}

func (c *creation) identityOf(config seal.Config) runIdentity {
	c.b.t.Helper()
	info, root := c.wantContent(config)
	return runIdentity{id: config.ID, writer: info.Writer, attempt: info.Attempt, generation: root.Generation}
}

// TestRunInALocalDirectory covers test 17 of ADR 0067 §13 for a real store: a directory. The
// creation has a nil Now, which means time.Now (§12), so its time is that of the real clock.
func TestRunInALocalDirectory(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		local, err := store.OpenLocal(t.TempDir())
		if err != nil {
			t.Fatalf("OpenLocal of an empty directory: %v, want nil (ADR 0036 §3)", err)
		}
		b := newRunBucket(t, encrypted)
		c := b.judged("a local directory", false, func(o *volume.CreateOptions) {
			o.Objects = local
			o.Now = nil
		})
		before := time.Now().UnixNano()
		config, err := c.run(b.ctx)
		after := time.Now().UnixNano()
		if err != nil {
			t.Fatalf("Run in a local directory = %v, want nil (ADR 0067 §6)", err)
		}

		var o volume.Options
		o.Objects = local
		o.Encrypted = encrypted
		o.Key = c.newKey()
		o.Label = "host/1"
		o.Log = slog.New(handler{k: newKeeper(t)})
		o.Now = b.clock.Now
		v, err := volume.Open(b.ctx, o)
		if err != nil {
			t.Fatalf("Open of the new filesystem = %v, want nil (ADR 0067 §7)", err)
		}
		c.destroy(o.Key, "Open")
		if got := v.Sealer().Config(); got != config {
			t.Errorf("the filesystem has the Config %+v, want %+v (ADR 0067 §12)", got, config)
		}
		if got := v.Info().Time; got < before || got > after {
			t.Errorf("with a nil Now, the time of fsinfo is %d, want one from %d to %d, that of time.Now (ADR 0067 §12)", got, before, after)
		}
	})
}

// runCut is a creation whose context ends at a request, before it takes effect or after it.
// Number 0 is before Run. text is the number of the text, or 0 for a success.
type runCut struct {
	what     string
	number   int
	after    bool
	text     int
	why      []error
	requests int
}

// wantCut runs a creation that is cut so, and takes the way on that its text names. all are
// the requests of a creation that is not cut.
func (c *creation) wantCut(tc runCut, all []string) {
	c.b.t.Helper()
	ctx, cancel := context.WithCancel(c.b.ctx)
	defer cancel()
	stop := func(n int, _ request) {
		if n == tc.number {
			cancel()
		}
	}
	switch {
	case tc.number == 0:
		cancel()
	case tc.after:
		c.s.afterEach(stop)
	default:
		c.s.beforeEach(stop)
	}
	if tc.text != 0 {
		c.wantStopped(ctx, stopped(tc.text, tc.why...), all[:tc.requests]...)
		c.b.wantWayOn(c.what, tc.text, nil)
		return
	}
	config, err := c.run(ctx)
	c.wantSuccess(config, err)
	c.wantRequests(all[:tc.requests]...)
}

// TestRunCut covers test 17 of ADR 0067 §13: a creation that is cut before and after each
// request, and the way on (§6, "This closes #196").
func TestRunCut(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		canceled := context.Canceled
		config, info := configUnread(canceled), canceledRead()
		for _, tc := range []runCut{
			{"before Run", 0, false, 13, []error{canceled}, 0},
			{"in the write of strata-config", 1, false, 14, []error{canceled, config}, 2},
			{"after the write of strata-config", 1, true, 14, []error{config}, 2},
			{"in the read of strata-config", 2, false, 14, []error{config}, 2},
			{"after the read of strata-config", 2, true, 17, []error{canceled}, 2},
			{"in the write of the block", 3, false, 17, []error{canceled}, 3},
			{"after the write of the block", 3, true, 19, []error{canceled}, 3},
			{"in the write of fsinfo", 4, false, 20, []error{canceled, info}, 5},
			{"after the write of fsinfo", 4, true, 0, nil, 4},
		} {
			b := newRunBucket(t, encrypted)
			b.judged("the context ends "+tc.what, false, nil).wantCut(tc, createInDoubt)
		}

		b := newResumable(t, encrypted)
		b.judged("the context ends before Run with Resume", true, nil).
			wantCut(runCut{number: 0, text: 17, why: []error{canceled}}, resumeInDoubt)
	})
}

// TestRunWhoseBlockFails covers test 17 of ADR 0067 §13 for step 7 of §6: text 17 with the
// error of the block layer, no write of fsinfo, and --resume finishes.
func TestRunWhoseBlockFails(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		for _, resume := range []bool{false, true} {
			for _, script := range []writeScript{writeFailed, writeLost} {
				b, requests := newRunBucket(t, encrypted), createRequests[:3]
				if resume {
					b, requests = newResumable(t, encrypted), resumeRequests[:1]
				}
				c := b.judged(fmt.Sprintf("the write of the block gives %q, resume %v", script.err, resume), resume, nil)
				c.s.scriptWriteAt(len(requests), script)
				config, err := c.run(b.ctx)
				c.wantRequests(requests...)
				want := &block.Error{Op: "store", Ref: c.blockRef(), Err: script.err}
				c.wantStop(config, err, stopped(17, want))
				var got *block.Error
				if !errors.As(err, &got) || got.Op != want.Op || got.Ref != want.Ref {
					t.Errorf("%s: Run = %v, want one that holds the *block.Error of %v (ADR 0067 §6)", c.what, err, want.Ref)
				}
				b.wantWayOn(c.what, 17, nil)
			}
		}
	})
}

// runReplies are those that leave a write in doubt, and one that lands later or never.
func runReplies() []reply {
	return append(replies(), reply{"no reply, and held back", writeHeldBack, []error{errReplyLost}})
}

// flagOptions are the options without and with --allow-unconditional-root.
func flagOptions() map[string]func(o *volume.CreateOptions) {
	return map[string]func(o *volume.CreateOptions){"without the flag": nil, "with the flag": allowUnconditional}
}

// TestRunConfigReplies covers test 20 of ADR 0067 §13 for strata-config: whatever the reply
// is, one read decides (§6). The fake store fails the test for a Put, so with the flag none
// follows another reply than a 501, nor a read that finds something or fails.
func TestRunConfigReplies(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		for how, change := range flagOptions() {
			for _, w := range append(runReplies(), reply{"an ETag", writeStored, nil}) {
				for _, x := range configFinds() {
					want501 := len(w.errs) == 1 && w.errs[0] == err501
					if change != nil && want501 && x.is == foundNothing {
						continue // the way of the flag
					}
					b := newRunBucket(t, encrypted)
					b.store.leaveHeld()
					c := b.judged(fmt.Sprintf("%s, strata-config gets %s, and the read finds %s", how, w.what, x.what), false, change)
					c.s.scriptWriteAt(1, w.script)
					c.s.afterNumber(1, func() { x.set(c, 2) })
					config, err := c.run(b.ctx)
					if want, stops := configStep.afterWrite(c, w, x); stops {
						c.wantStop(config, err, want)
						c.wantRequests(createRequests[:2]...)
						continue
					}
					c.wantSuccess(config, err)
					c.wantRequests(createRequests...)
				}
			}
		}
	})
}

// TestRunFsinfoReplies covers test 20 of ADR 0067 §13 for fsinfo: after each reply without
// an ETag, one read decides (§6, §8). No Put follows, as in TestRunConfigReplies.
func TestRunFsinfoReplies(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		for how, change := range flagOptions() {
			for _, w := range runReplies() {
				for _, x := range fsinfoFinds() {
					want501 := len(w.errs) == 1 && w.errs[0] == err501
					if change != nil && want501 && x.is == foundNothing {
						continue // the way of the flag
					}
					b := newResumable(t, encrypted)
					b.store.leaveHeld()
					c := b.judged(fmt.Sprintf("%s, fsinfo gets %s, and the read finds %s", how, w.what, x.what), true, change)
					c.s.scriptWriteAt(2, w.script)
					c.s.afterNumber(2, func() { x.set(c, 3) })
					config, err := c.run(b.ctx)
					if want, stops := fsinfoStep.afterWrite(c, w, x); stops {
						c.wantStop(config, err, want)
					} else {
						c.wantSuccess(config, err)
					}
					c.wantRequests(resumeInDoubt...)
				}
			}
		}
	})
}

// TestRunLateConditionalWrite covers test 20 of ADR 0067 §13: after texts 13 and 19 the
// write can still land. The way on takes it, or it is refused, and it replaces nothing.
func TestRunLateConditionalWrite(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		for _, first := range []bool{true, false} {
			b := newRunBucket(t, encrypted)
			c := b.judged(fmt.Sprintf("strata-config lands late, before the next run %v", first), false, nil)
			c.s.scriptWriteAt(1, writeHeldBack)
			c.wantStopped(b.ctx, stopped(13, errReplyLost), createRequests[:2]...)
			if first {
				b.land(c.what, nil)
				b.judged(c.what+", --resume", true, nil).wantCreated(resumeRequests...)
			} else {
				config := b.judged(c.what+", a second run", false, nil).wantCreated(createRequests...)
				b.land(c.what, err412)
				b.wantOpens(c.what, config)
			}

			b = newRunBucket(t, encrypted)
			c = b.judged(fmt.Sprintf("fsinfo lands late, before the next run %v", first), false, nil)
			c.s.scriptWriteAt(4, writeHeldBack)
			c.wantStopped(b.ctx, stopped(19, errReplyLost), createInDoubt...)
			if first {
				b.land(c.what, nil)
				b.wantToMount(c.what)
				continue
			}
			config := b.judged(c.what+", --resume", true, nil).wantCreated(resumeRequests...)
			b.land(c.what, err412)
			b.wantOpens(c.what, config)
			if n := b.timesStored(fsinfoKey); n != 1 {
				t.Errorf("%s: fsinfo was stored %d times, want once (ADR 0067 §8)", c.what, n)
			}
		}
	})
}

// TestRunInDoubtAboutFsinfo covers test 20 of ADR 0067 §13 for text 20, both ways: --resume
// says to mount if the write was stored, and finishes the creation if not.
func TestRunInDoubtAboutFsinfo(t *testing.T) {
	eachProtection(t, func(t *testing.T, encrypted bool) {
		read := &readError{theName + ": fsinfo cannot be read: " + errFailed.Error(), errFailed}
		for _, script := range []writeScript{writeLost, writeRefused} {
			b := newRunBucket(t, encrypted)
			c := b.judged(fmt.Sprintf("the write of fsinfo gives %q, and the read fails", script.err), false, nil)
			c.s.scriptWriteAt(4, script)
			c.s.scriptReadAt(5, readScript{err: errFailed})
			c.wantStopped(b.ctx, stopped(20, script.err, read), createInDoubt...)
			if stored := script.err == errReplyLost; b.has(fsinfoKey) != stored {
				t.Fatalf("%s: fsinfo is stored: %v, want %v", c.what, !stored, stored)
			}
			b.wantWayOn(c.what, 20, nil)
		}
	})
}
