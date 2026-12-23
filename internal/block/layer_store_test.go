package block

// Clean-room tests of one Store at a time: the upload decision, what is sent, what a Store
// returns, and what it leaves in the cache, the knowledge and the tier. They are written from
// ADR 0063 §2 to §4, §6 to §8, §10, §12, §15, §16 and §18 to §21, without reading the code.
//
// Of the properties of ADR 0063 §15, this file covers:
//   - 22, 33, 35, 37 to 40, 48, 49, 57 and 59, whole;
//   - 1, 2, 4, 7, 11, 12, 15, 17 to 21, 41, 43 and 52, for a Store.
//
// layer_test.go has property 3, layer_join_test.go has the join and the end of the layer, and
// layer_stats_test.go has the counters.

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"strata/internal/seal"
	"strata/internal/store"
)

// T1.
func TestDecideUpload(t *testing.T) {
	const what = "§8, §21, §15 property 35"
	const skip, ask, put = uploadSkip, uploadAsk, uploadPut
	heads := [6]headAnswer{headOff, headNotAsked, headMatches, headOther, 0, 99}
	for _, row := range []struct {
		state blockState
		want  [6]uploadStep
	}{
		{blockUnknown, [6]uploadStep{put, ask, skip, put, put, put}},
		{blockKnown, [6]uploadStep{skip, skip, skip, put, put, put}},
		{blockSuspect, [6]uploadStep{put, put, put, put, put, put}},
		{0, [6]uploadStep{put, put, put, put, put, put}},
		{99, [6]uploadStep{put, put, put, put, put, put}},
	} {
		for i, head := range heads {
			if got := decideUpload(row.state, head); got != row.want[i] {
				t.Errorf("ADR 0063 %s: decideUpload(%v, headAnswer %d) = %v, want %v", what, row.state, uint8(head), got, row.want[i])
			}
		}
	}

	for i, head := range heads[:4] {
		if int(head) != i+1 {
			t.Errorf("ADR 0063 §21: headAnswer number %d is %d", i+1, uint8(head))
		}
	}
	for _, c := range []struct {
		value uploadStep
		num   uint8
		want  string
	}{
		{uploadSkip, 1, "skip"},
		{uploadAsk, 2, "ask"},
		{uploadPut, 3, "put"},
		{0, 0, "uploadStep(0)"},
		{4, 4, "uploadStep(4)"},
		{99, 99, "uploadStep(99)"},
	} {
		if got := c.value.String(); got != c.want || uint8(c.value) != c.num {
			t.Errorf("ADR 0063 §21: uploadStep %d has the String %q, want %d and %q", uint8(c.value), got, c.num, c.want)
		}
	}
}

// T2, each cell of the table of §8.
func TestStoreMakesTheRequestsOfTheTable(t *testing.T) {
	const what = "§8, §15 property 35"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range allKinds {
			b := layerTestMake(t, s, k.kind, 1, 100)
			for _, head := range []bool{false, true} {
				for _, state := range []blockState{blockUnknown, blockKnown, blockSuspect} {
					for _, stored := range []bool{false, true} {
						t.Run(fmt.Sprintf("%s/head=%v/%v/stored=%v", k.name, head, state, stored), func(t *testing.T) {
							h := layerTestNew(t, s, layerTestHeadFor(k.kind, head))
							h.startIn(b.ref, state)
							if stored {
								h.store.serve(b)
							}
							want, after := []string{layerTestPut}, blockKnown
							switch {
							case state == blockKnown:
								want = nil
							case state == blockUnknown && head && stored:
								want, after = []string{layerTestHead}, blockUnknown
							case state == blockUnknown && head:
								want = []string{layerTestHead, layerTestPut}
							}
							h.uploadBlock(what, b)
							for _, call := range h.wantCalls(what, 0, b.ref, want...) {
								if call.method == layerTestPut && !bytes.Equal(call.body, b.body) {
									t.Errorf("ADR 0063 %s: the PUT has %d bytes that are not the sealed body", what, len(call.body))
								}
							}
							h.wantState(what, b.ref, after)
						})
					}
				}
			}
		}
	})
}

// T2, what a HEAD can answer.
func TestStoreBelievesOnlyAHeadOfTheExactLength(t *testing.T) {
	const what = "§8, §15 property 38"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range []seal.Kind{seal.KindData, seal.KindDirent} {
			b := layerTestMake(t, s, k, 1, 100)
			for _, c := range []struct {
				name    string
				absent  bool
				answer  layerTestAnswer
				matches bool
			}{
				{"absent", true, layerTestAnswer{}, false},
				{"one byte shorter", false, layerTestAnswer{longer: -1}, false},
				{"shorter by the length of a tag", false, layerTestAnswer{longer: -layerTestTag}, false},
				{"one byte longer", false, layerTestAnswer{longer: 1}, false},
				{"an error", false, layerTestAnswer{err: errors.New("the store answers 503")}, false},
				{"a store without HEAD", false, layerTestAnswer{err: store.ErrUnsupported}, false},
				{"a match", false, layerTestAnswer{}, true},
			} {
				t.Run(fmt.Sprintf("%v/%s", k, c.name), func(t *testing.T) {
					h := layerTestNew(t, s, func(h *layerTest, o *Options) {
						layerTestHeadFor(k, true)(h, o)
						o.Tier = h.tier
					})
					if !c.absent {
						h.store.serve(b)
					}
					h.store.setHead(b.ref, c.answer)
					h.uploadBlock(what, b)
					h.wantRecords(what)
					if !c.matches {
						h.wantCalls(what, 0, b.ref, layerTestHead, layerTestPut, layerTestTierPut)
						h.wantState(what, b.ref, blockKnown)
						h.wantCached(what, b)
						h.uploadBlock(what+", the second Store", b)
						h.wantCalls(what+", the second Store skips", 3, b.ref)
						return
					}
					h.wantCalls(what, 0, b.ref, layerTestHead)
					h.wantState(what+", a HEAD fires no event", b.ref, blockUnknown)
					h.wantNotCached(what+", a Store that skipped adds nothing", b.ref)
					h.uploadBlock(what+", the second Store", b)
					h.wantCalls(what+", the second Store asks again", 1, b.ref, layerTestHead)
					h.wantState(what, b.ref, blockUnknown)
				})
			}
		}
	})
}

// T3. layer_test.go has the golden vectors.
func TestStoreRoundTrip(t *testing.T) {
	const what = "§3, §8, §15 properties 1 and 2"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range allKinds {
			for _, n := range []int{0, 1, 15, 16, 17, layerTestLimit(k.kind)} {
				t.Run(fmt.Sprintf("%s/%d", k.name, n), func(t *testing.T) {
					h := layerTestNew(t, s, nil)
					b := layerTestMake(t, s, k.kind, 1, n)
					h.uploadBlock(what, b)
					put := h.wantCalls(what, 0, b.ref, layerTestPut)[0]
					if want := k.prefix + hex.EncodeToString(b.ref.Name[:]); put.key != want {
						t.Errorf("ADR 0063 %s: the PUT has the key %q, want %q", what, put.key, want)
					}
					if !bytes.Equal(put.body, b.body) {
						t.Errorf("ADR 0063 %s: the PUT has %d bytes that are not the %d bytes of the sealer", what, len(put.body), len(b.body))
					}
					h.wantState("§7, Stored", b.ref, blockKnown)
					h.wantCached("§6, a Store that uploaded", b)
					h.wantRecords(what)

					h.another().fetchBlock(what, b)
					h.wantCalls(what+", a second layer", 1, b.ref, layerTestGet)
				})
			}
		}
	})
}

// T4, what is judged first.
func TestStoreTheOrderOfTheRefusals(t *testing.T) {
	const what = "§2, §8, step 1"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		tooLong := make([]byte, layerTestLimit(seal.KindData)+1)

		t.Run("closed before all", func(t *testing.T) {
			h := layerTestNew(t, s, nil)
			h.startIn(b.ref, blockKnown)
			h.within(schedTestDone(h.l.Close), "§12: Close returns")
			for _, ctx := range []context.Context{h.ctx, h.ended()} {
				h.wantStoreError(what, b.ref, h.result(what, h.goUpload(ctx, b.ref, b.plain)), ErrClosed)
				h.wantStoreError(what, b.ref, h.result(what, h.goUpload(ctx, b.ref, tooLong)), ErrClosed)
				invalid := Ref{Kind: seal.KindData}
				h.wantStoreError(what, invalid, h.result(what, h.goUpload(ctx, invalid, b.plain)), ErrClosed)
			}
			h.wantCalls(what, 0, b.ref)
			h.wantStats(what, b.ref, PrefixStats{})
		})
		t.Run("invalid before Known and before ctx", func(t *testing.T) {
			h := layerTestNew(t, s, nil)
			h.startIn(b.ref, blockKnown)
			invalid := Ref{Kind: seal.KindData}
			for _, ctx := range []context.Context{h.ctx, h.ended()} {
				h.wantStoreError(what, b.ref, h.result(what, h.goUpload(ctx, b.ref, tooLong)), ErrInvalid)
				h.wantStoreError(what, invalid, h.result(what, h.goUpload(ctx, invalid, b.plain)), ErrInvalid)
			}
			h.wantStats(what, b.ref, PrefixStats{})
		})
		t.Run("Known before ctx", func(t *testing.T) {
			h := layerTestNew(t, s, nil)
			h.startIn(b.ref, blockKnown)
			h.wantStored(what, h.goUpload(h.ended(), b.ref, b.plain))
			h.wantStored(what+", it does not read the plaintext", h.goUpload(h.ended(), b.ref, layerTestFlip(b.plain, 0)))
			h.wantCalls(what, 0, b.ref)
			h.wantNotCached(what+", a Store that skipped adds nothing", b.ref)
			h.wantStats(what, b.ref, PrefixStats{SkippedKnown: 2})
		})
		for _, state := range []blockState{blockUnknown, blockSuspect} {
			for _, head := range []bool{false, true} {
				t.Run(fmt.Sprintf("ctx has ended/%v/head=%v", state, head), func(t *testing.T) {
					h := layerTestNew(t, s, layerTestHeadFor(seal.KindData, head))
					h.startIn(b.ref, state)
					late := &layerTestLateCtx{Context: context.Background(), passed: make(chan struct{})}
					close(late.passed)
					// One call could give the right answer by luck.
					for range 50 {
						h.wantEnded(what, h.result(what, h.goUpload(h.ended(), b.ref, b.plain)), context.Canceled)
						h.wantEnded(what, h.result(what, h.goUpload(late, b.ref, b.plain)), context.DeadlineExceeded)
					}
					h.wantCalls(what+", no request", 0, b.ref)
					h.wantState(what, b.ref, state)
					h.wantStats(what, b.ref, PrefixStats{})
				})
			}
		}
		t.Run("ctx has ended, and another Store runs", func(t *testing.T) {
			h := layerTestNew(t, s, nil)
			g := h.holdPut(b.ref, true, layerTestAnswer{})
			leader := h.goUpload(h.ctx, b.ref, b.plain)
			h.entered(g, what)
			for range 50 {
				h.wantEnded(what, h.result(what, h.goUpload(h.ended(), b.ref, b.plain)), context.Canceled)
			}
			h.wantStats(what+", none joined", b.ref, PrefixStats{Puts: 1})
			g.open()
			h.wantStored(what, leader)
			h.wantCalls(what, 0, b.ref, layerTestPut)
		})
	})
}

// T4, what is invalid.
func TestStoreRefusesWhatIsInvalid(t *testing.T) {
	const what = "§2, §3, §15 property 4"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		start := func(t *testing.T) *layerTest {
			t.Helper()
			return layerTestNew(t, s, func(h *layerTest, o *Options) { o.HeadData, o.HeadMeta, o.Tier = true, true, h.tier })
		}
		check := func(h *layerTest, r Ref, p []byte) {
			h.t.Helper()
			h.wantStoreError(what, r, h.result(what, h.goUpload(h.ctx, r, p)), ErrInvalid)
			h.wantCalls(what+", no request", 0, r)
			h.wantRecords(what)
			wantCounts(h.t, h.l.knowledge, 0, 0, 0)
			if got := h.l.Stats(); got != (Stats{}) {
				h.t.Errorf("ADR 0063 §10: %s: it counts nowhere, but the counts are %+v", what, got)
			}
		}
		for i, r := range layerTestInvalidRefs() {
			t.Run(fmt.Sprintf("%d %v", i, r.Kind), func(t *testing.T) { check(start(t), r, []byte("strata")) })
		}
		for _, k := range allKinds {
			t.Run(k.name+"/above the limit", func(t *testing.T) {
				h := start(t)
				// An encrypted body has 16 bytes more, and they are no room for plaintext.
				over := 1
				if s.Config().Encrypted {
					over = layerTestTag
				}
				for i := 1; i <= over; i++ {
					check(h, testRef(k.kind, 1), make([]byte, layerTestLimit(k.kind)+i))
				}
			})
		}
	})
}

// T5, the rows of §2's table that a Store reaches with a live ctx.
func TestStoreTellsFailuresApart(t *testing.T) {
	const what = "§2, the table of errors, §15 properties 7, 39 and 49"
	refused := errors.New("the store answers 503")
	late := fmt.Errorf("the store gave up after its tries: %w", context.DeadlineExceeded)
	cancelled := fmt.Errorf("the store cancelled its own try: %w", context.Canceled)
	own := errors.New("Go refused to make a cipher")

	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindDirent, 1, 100)
		for _, c := range []struct {
			name    string
			plain   []byte
			sealErr error
			putErr  error
			want    []error
		}{
			{"the store fails", b.plain, nil, refused, []error{refused}},
			{"the store's own deadline", b.plain, nil, late, []error{late, context.DeadlineExceeded}},
			{"the store's own cancellation", b.plain, nil, cancelled, []error{cancelled, context.Canceled}},
			{"another plaintext", layerTestFlip(b.plain, 0), nil, nil, []error{ErrChanged, seal.ErrNameMismatch}},
			{"a shorter plaintext", b.plain[:99], nil, nil, []error{ErrChanged, seal.ErrNameMismatch}},
			{"Seal fails for another reason", b.plain, own, nil, []error{own}},
		} {
			for _, from := range []blockState{blockUnknown, blockSuspect} {
				t.Run(fmt.Sprintf("%s/from %v", c.name, from), func(t *testing.T) {
					sealer := &layerTestSealer{Sealer: s}
					if c.sealErr != nil {
						sealer.seal = func(seal.Kind, []byte, seal.Name) ([]byte, error) { return nil, c.sealErr }
					}
					// HEAD is on where no request may follow, so that a HEAD would be seen too.
					sends := c.putErr != nil
					h := layerTestNew(t, sealer, func(h *layerTest, o *Options) {
						layerTestHeadFor(seal.KindDirent, !sends)(h, o)
						o.Tier = h.tier
					})
					h.startIn(b.ref, from)
					h.store.setPut(b.ref, layerTestAnswer{err: c.putErr})

					err := h.result(what, h.goUpload(h.ctx, b.ref, c.plain))
					h.wantStoreError(what, b.ref, err, c.want...)
					want := PrefixStats{}
					if sends {
						h.wantCalls(what, 0, b.ref, layerTestPut)
						want = PrefixStats{Puts: 1, PutErrors: 1}
					} else {
						h.wantCalls(what+", no request", 0, b.ref)
					}
					h.wantStats(what, b.ref, want)
					h.wantState(what+", no event", b.ref, from)
					h.wantRecords(what + ", §10, it has no record")
					h.wantNotCached(what, b.ref)
					if got := h.uploads(); got != (poolCounts{}) {
						t.Errorf("ADR 0063 §8: %s: after the Store the upload counts are %+v, want 0", what, got)
					}
				})
			}
		}
	})
}

// T5, a PUT with an unknown outcome.
func TestStoreUploadsAgainAfterAPutThatFailed(t *testing.T) {
	const what = "§8, §15 property 37"
	refused := errors.New("the store answers 503")
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		for _, c := range []struct {
			name   string
			answer layerTestAnswer
			ends   bool // the ctx ends while the PUT is held
		}{
			{"it stores nothing", layerTestAnswer{err: refused}, false},
			{"it takes effect", layerTestAnswer{err: refused, stores: true}, false},
			{"it fails after ctx has ended", layerTestAnswer{ctxErr: true}, true},
			{"it takes effect after ctx has ended", layerTestAnswer{ctxErr: true, stores: true}, true},
		} {
			for _, from := range []blockState{blockUnknown, blockSuspect} {
				t.Run(fmt.Sprintf("%s/from %v", c.name, from), func(t *testing.T) {
					h := layerTestNew(t, s, layerTestWithTier)
					h.startIn(b.ref, from)
					g := h.holdPut(b.ref, true, c.answer)
					ctx, cancel := context.WithCancel(h.ctx)
					defer cancel()
					u := h.goUpload(ctx, b.ref, b.plain)
					held := h.entered(g, what)
					if c.ends {
						h.cut(what, held, cancel, false)
					}
					g.open()
					err := h.result(what, u)
					if c.ends {
						h.wantEnded(what, err, context.Canceled)
					} else {
						h.wantStoreError(what, b.ref, err, refused)
					}
					h.wantState(what+", no event", b.ref, from)
					h.wantNotCached(what, b.ref)
					h.wantRecords(what)

					h.store.setPut(b.ref, layerTestAnswer{})
					h.uploadBlock(what+", the next Store", b)
					calls := h.wantCalls(what, 0, b.ref, layerTestPut, layerTestPut, layerTestTierPut)
					if !bytes.Equal(calls[0].body, b.body) || !bytes.Equal(calls[1].body, b.body) {
						t.Errorf("ADR 0063 %s: the two PUTs have %d and %d bytes, want the sealed body in both", what, len(calls[0].body), len(calls[1].body))
					}
					h.wantState(what, b.ref, blockKnown)
				})
			}
		}
	})
}

// T6.
func TestStoreReadsThePlaintextOnce(t *testing.T) {
	const what = "§2, §8, §15 property 48"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, n := range []int{100, layerTestLimit(seal.KindData)} {
			t.Run(fmt.Sprintf("%d bytes", n), func(t *testing.T) {
				b := layerTestMake(t, s, seal.KindData, 1, n)
				buffer := spareCopy(b.plain)
				// The hook runs in the goroutine of the Store, so nothing races with it.
				sealer := &layerTestSealer{Sealer: s, seal: func(k seal.Kind, plaintext []byte, want seal.Name) ([]byte, error) {
					layerTestOverwrite(buffer)
					return s.Seal(k, plaintext, want)
				}}
				h := layerTestNew(t, sealer, nil)
				h.wantStored(what, h.goUpload(h.ctx, b.ref, buffer))
				if put := h.wantCalls(what, 0, b.ref, layerTestPut)[0]; !bytes.Equal(put.body, b.body) {
					t.Errorf("ADR 0063 %s: the stored body does not belong to the bytes that Store read", what)
				}
				h.wantCached(what, b)
				h.fetchBlock(what+", from the cache", b)
				h.wantCalls(what+", a hit", 1, b.ref)
				h.another().fetchBlock(what+", from the store", b)
			})
		}
	})
}

// T7.
func TestStoreSharesNoMemory(t *testing.T) {
	const what = "§6, §8, §15 properties 11, 12 and 15"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, cacheBytes := range []int64{1 << 20, 0} {
			t.Run(fmt.Sprintf("cache=%d", cacheBytes), func(t *testing.T) {
				h := layerTestNew(t, s, func(h *layerTest, o *Options) { o.CacheBytes, o.Tier = cacheBytes, h.tier })
				b := layerTestMake(t, s, seal.KindDirent, 1, 100)
				buffer := spareCopy(b.plain)
				h.wantStored(what, h.goUpload(h.ctx, b.ref, buffer))
				calls := h.wantCalls(what, 0, b.ref, layerTestPut, layerTestTierPut)

				// The caller has its buffer back. The store and the tier may keep the body.
				layerTestOverwrite(buffer)
				if !bytes.Equal(calls[0].body, b.body) {
					t.Errorf("ADR 0063 %s: a change of the caller's buffer changed the body", what)
				}
				layerTestOverwrite(calls[0].body)
				if cacheBytes == 0 {
					h.wantNotCached(what, b.ref)
					h.fetchBlock(what+", nothing is cached", b)
					h.wantCalls(what, 2, b.ref, layerTestTierGet, layerTestGet, layerTestTierPut)
				} else {
					h.wantCached(what, b)
					// fetchBlock also checks that the capacity equals the length.
					h.fetchBlock(what+", the cached slice", b)
					h.wantCalls(what+", a hit", 2, b.ref)
				}
				first := h.calls.count()
				h.uploadBlock(what+", the next Store", b)
				h.wantCalls(what+", the next Store skips", first, b.ref)
			})
		}
	})
}

// T8, properties 17 and 18.
func TestStoreKnownIsBounded(t *testing.T) {
	const what = "§7, §15 properties 17 and 18"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.KnownEntries = 8 })
		blocks := layerTestMakeAll(t, s, seal.KindData, 40, 100)
		for i, b := range blocks {
			if i%2 == 0 {
				h.uploadBlock(what, b)
			} else {
				h.store.serve(b)
				h.fetchBlock(what, b)
			}
			if got := h.l.Stats().KnownEntries; got > 8 {
				t.Fatalf("ADR 0063 %s: after %d blocks KnownEntries is %d, above the bound of 8", what, i+1, got)
			}
		}
		first := h.calls.count()
		for _, b := range blocks[36:] {
			h.uploadBlock(what, b)
		}
		if got := h.calls.count(); got != first {
			t.Errorf("ADR 0063 %s: the last 4 blocks made %d requests at their next Store, want none", what, got-first)
		}
	})
}

// T8, property 19.
func TestStoreRepairsADamagedBlock(t *testing.T) {
	const what = "§7, §8, §10, §15 property 19"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range allKinds {
			for _, head := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/head=%v", k.name, head), func(t *testing.T) {
					h := layerTestNew(t, s, layerTestHeadFor(k.kind, head))
					b := layerTestMake(t, s, k.kind, 1, 100)
					h.store.set(b.ref.Key(), layerTestReply{body: layerTestFlip(b.body, 0)})
					h.wantDamaged(what, b.ref)
					h.store.serve(b)
					h.fetchBlock(what+", a good fetch", b)

					h.uploadBlock(what, b)
					h.wantCalls(what, 0, b.ref, layerTestGet, layerTestGet, layerTestPut)
					h.wantState(what, b.ref, blockKnown)
					h.uploadBlock(what+", the second Store", b)
					h.wantCalls(what+", the second Store skips", 3, b.ref)
					h.wantRecords(what, layerTestLogged(layerTestMsgDamaged, b.ref), layerTestLogged(layerTestMsgRepaired, b.ref))
				})
			}
		}
	})
}

// T8, property 20.
func TestStoreUploadsEachBlockAfterAnOverflow(t *testing.T) {
	const what = "§7, §10, §15 property 20"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.SuspectEntries, o.HeadData = 2, true })
		blocks := layerTestMakeAll(t, s, seal.KindData, 5, 100)
		for _, b := range blocks[:4] {
			h.store.set(b.ref.Key(), layerTestReply{body: layerTestFlip(b.body, 0)})
			h.wantDamaged(what, b.ref)
		}
		// Each block is good now, and a HEAD of it would match. The last one was never seen.
		h.store.serve(blocks...)
		for _, b := range blocks[:4] {
			h.fetchBlock(what, b)
		}
		for _, b := range blocks {
			first := h.calls.count()
			h.uploadBlock(what, b)
			h.wantCalls(what+", no HEAD is believed", first, b.ref, layerTestPut)
			h.wantState(what, b.ref, blockKnown)
			h.uploadBlock(what+", the second Store", b)
			h.wantCalls(what+", the second Store skips", first+1, b.ref)
		}
		h.wantRecords(what+", only a block with an entry is repaired",
			layerTestLogged(layerTestMsgDamaged, blocks[0].ref),
			layerTestLogged(layerTestMsgDamaged, blocks[1].ref),
			layerTestLogged(layerTestMsgDamaged, blocks[2].ref),
			layerTestLogged(layerTestMsgOverflow, Ref{}),
			layerTestLogged(layerTestMsgDamaged, blocks[3].ref),
			layerTestLogged(layerTestMsgRepaired, blocks[0].ref),
			layerTestLogged(layerTestMsgRepaired, blocks[1].ref),
		)
	})
}

// T8, property 21.
func TestStorePlainRepairsDamageSeenAsAnotherKind(t *testing.T) {
	const what = "§7, §10, §15 property 21"
	s := layerTestPlainSealer(t)
	h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.HeadMeta = true })
	b := layerTestMake(t, s, seal.KindIndirect, 1, 100)
	h.store.set(b.ref.Key(), layerTestReply{body: layerTestFlip(b.body, 0)})
	h.wantDamaged(what, b.ref)

	dirent := b
	dirent.ref.Kind = seal.KindDirent
	h.uploadBlock(what, dirent)
	h.wantCalls(what, 1, dirent.ref, layerTestPut)
	h.wantState(what, b.ref, blockKnown)
	h.wantRecords(what+", the record has the kind of want",
		layerTestLogged(layerTestMsgDamaged, b.ref), layerTestLogged(layerTestMsgRepaired, dirent.ref))
}

// T8. An upload of a block that was not Suspect is no repair.
func TestStoreLogsNoOrdinaryUpload(t *testing.T) {
	const what = "§10, block repaired"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, nil)
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		h.uploadBlock(what, b)
		h.l.Forget(b.ref)
		h.uploadBlock(what, b)
		h.wantCalls(what, 0, b.ref, layerTestPut, layerTestPut)
		h.wantRecords(what)
	})
}

// T9.
func TestForget(t *testing.T) {
	const what = "§2, §7, §15 property 22"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		t.Run("Known", func(t *testing.T) {
			h := layerTestNew(t, s, nil)
			h.uploadBlock(what, b)
			h.l.Forget(b.ref)
			h.wantState(what, b.ref, blockUnknown)
			h.wantCached(what+", it does not touch the cache", b)
			h.uploadBlock(what, b)
			h.wantCalls(what, 0, b.ref, layerTestPut, layerTestPut)
			h.wantState(what, b.ref, blockKnown)
		})
		t.Run("Suspect", func(t *testing.T) {
			h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.HeadData = true })
			h.store.serve(b)
			h.startIn(b.ref, blockSuspect)
			h.l.Forget(b.ref)
			h.wantState(what, b.ref, blockSuspect)
			h.uploadBlock(what, b)
			h.wantCalls(what+", no HEAD", 0, b.ref, layerTestPut)
			h.wantRecords(what, layerTestLogged(layerTestMsgRepaired, b.ref))
		})
		t.Run("Known, after an overflow", func(t *testing.T) {
			h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.SuspectEntries = 1 })
			h.startIn(testRef(seal.KindData, 2), blockSuspect)
			h.startIn(testRef(seal.KindData, 3), blockSuspect)
			h.uploadBlock(what, b)
			h.l.Forget(b.ref)
			h.wantState(what, b.ref, blockSuspect)
		})
		t.Run("invalid", func(t *testing.T) {
			h := layerTestNew(t, s, nil)
			h.startIn(b.ref, blockKnown)
			for _, r := range layerTestInvalidRefs() {
				h.l.Forget(r)
			}
			wantCounts(t, h.l.knowledge, 1, 0, 0)
			h.wantState(what, b.ref, blockKnown)
		})
		t.Run("invalid, beside a Known block of each prefix", func(t *testing.T) {
			h := layerTestNew(t, s, nil)
			meta := layerTestMake(t, s, seal.KindDirent, 1, 100)
			known := []layerTestBlock{b, meta}
			for _, b := range known {
				h.startIn(b.ref, blockKnown)
			}
			check := func(r Ref) {
				t.Helper()
				h.l.Forget(r)
				wantCounts(t, h.l.knowledge, 2, 0, 0)
				for _, b := range known {
					h.wantState(fmt.Sprintf("%s, after Forget of the kind %d", what, uint8(r.Kind)), b.ref, blockKnown)
				}
			}
			for _, b := range known {
				for _, k := range []seal.Kind{0, 5, 255} {
					check(Ref{Kind: k, Name: b.ref.Name})
				}
			}
			for _, k := range allKinds {
				check(Ref{Kind: k.kind})
			}
		})
		t.Run("after Close", func(t *testing.T) {
			h := layerTestNew(t, s, nil)
			h.startIn(b.ref, blockKnown)
			h.within(schedTestDone(h.l.Close), "§12: Close returns")
			h.l.Forget(b.ref)
			h.wantState(what, b.ref, blockUnknown)
			h.wantCalls(what, 0, b.ref)
		})
	})
}

// T10.
func TestStoreLeavesTheFetchesTheirSlots(t *testing.T) {
	const what = "§9, §15 property 33"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		var seals atomic.Int64
		sealer := &layerTestSealer{Sealer: s, seal: func(k seal.Kind, plaintext []byte, want seal.Name) ([]byte, error) {
			seals.Add(1)
			return s.Seal(k, plaintext, want)
		}}
		h := layerTestNew(t, sealer, func(_ *layerTest, o *Options) { o.Uploads, o.Fetches = 2, 1 })
		blocks := layerTestMakeAll(t, s, seal.KindData, 4, 100)
		g := h.gate(true)
		var uploads []*layerTestUpload
		for _, b := range blocks {
			h.store.setPut(b.ref, layerTestAnswer{gate: g})
			uploads = append(uploads, h.goUpload(h.ctx, b.ref, b.plain))
		}
		h.entered(g, what)
		h.entered(g, what)
		h.untilUploads(what+": 2 uploads wait", func(c poolCounts) bool { return c.WaitingDemand == 2 })
		need := 2 * s.MaxBody(seal.KindData)
		if got, want := h.uploads(), (poolCounts{Running: 2, Bytes: 2 * need, WaitingDemand: 2, Waiters: 4}); got != want {
			t.Errorf("ADR 0063 §9: the upload counts are %+v, want %+v", got, want)
		}
		if got := seals.Load(); got != 2 {
			t.Errorf("ADR 0063 §8, step 3 before step 4: Seal was called %d times while 2 uploads run and 2 wait for a slot, want 2", got)
		}

		meta := layerTestMake(t, s, seal.KindIndirect, 1, 100)
		h.store.serve(meta)
		h.fetchBlock(what, meta)
		g.open()
		for _, u := range uploads {
			h.wantStored(what, u)
		}
		if running, most := h.store.putsAtOnce(); running != 0 || most != 2 {
			t.Errorf("ADR 0063 §9: %d PUTs run, and up to %d ran at once, want 0 and 2", running, most)
		}
	})
}

// T10, what one upload reserves, and that it has it before it seals.
func TestStoreReservesItsMemory(t *testing.T) {
	const what = "§8, step 3 before step 4, §9, the memory that an upload reserves"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range allKinds {
			t.Run(k.name, func(t *testing.T) {
				b := layerTestMake(t, s, k.kind, 1, 100)
				want := poolCounts{Running: 1, Waiters: 1, Bytes: 2 * layerTestMaxBody(s, k.kind)}
				sealer := &layerTestSealer{Sealer: s}
				h := layerTestNew(t, sealer, nil)
				// The hook writes inSeal in the goroutine of the Store, and the test reads it later.
				var inSeal poolCounts
				sealer.seal = func(k seal.Kind, plaintext []byte, want seal.Name) ([]byte, error) {
					inSeal = h.uploads()
					return s.Seal(k, plaintext, want)
				}
				g := h.holdPut(b.ref, true, layerTestAnswer{})
				u := h.goUpload(h.ctx, b.ref, b.plain)
				h.entered(g, what)
				if got := h.uploads(); got != want {
					t.Errorf("ADR 0063 %s: during the PUT the upload counts are %+v, want %+v", what, got, want)
				}
				g.open()
				h.wantStored(what, u)
				if inSeal != want {
					t.Errorf("ADR 0063 %s: during Seal the upload counts are %+v, want %+v", what, inSeal, want)
				}
				if got := h.uploads(); got != (poolCounts{}) {
					t.Errorf("ADR 0063 %s: after the Store the upload counts are %+v, want 0", what, got)
				}
			})
		}
	})
}

// T11, the ctx of the two requests that a reader gets.
func TestReadOnlyPassesTheContextOn(t *testing.T) {
	const what = "§2, ReadOnly, §4, §9, §15 properties 6 and 46"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range allKinds {
			t.Run(k.name, func(t *testing.T) {
				h := layerTestNew(t, s, func(h *layerTest, o *Options) {
					o.Objects, o.HeadData, o.HeadMeta = ReadOnly(layerTestReader{h.store}), true, true
				})
				b := layerTestMake(t, s, k.kind, 1, 100)
				h.store.serve(b)
				h.uploadBlock(what+", a HEAD finds it", b)
				h.fetchBlock(what, b)
				calls := h.wantCalls(what, 0, b.ref, layerTestHead, layerTestGet)
				if calls[0].ctx.Err() == nil {
					t.Errorf("ADR 0063 %s: the Store has returned, but the ctx that the reader got for the HEAD has not ended", what)
				}
				if want := layerTestMaxBody(s, k.kind); !calls[1].limited || calls[1].limit != want {
					t.Errorf("ADR 0063 %s: the GET has the limit %d (set: %v), want exactly %d", what, calls[1].limit, calls[1].limited, want)
				}
			})
		}
	})
}

// T11.
func TestStoreThroughReadOnly(t *testing.T) {
	const what = "§2, ReadOnly, §15 property 40"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		start := func(t *testing.T, head bool) *layerTest {
			t.Helper()
			return layerTestNew(t, s, func(h *layerTest, o *Options) {
				o.Objects, o.HeadData, o.Tier = ReadOnly(layerTestReader{h.store}), head, h.tier
			})
		}
		// The list of calls has each PUT that reaches the fake store.
		t.Run("Unknown", func(t *testing.T) {
			h := start(t, false)
			h.wantStoreError(what, b.ref, h.result(what, h.goUpload(h.ctx, b.ref, b.plain)), store.ErrUnsupported)
			h.wantCalls(what+", the reader sees nothing", 0, b.ref)
			h.wantState(what+", no event", b.ref, blockUnknown)
			h.wantNotCached(what, b.ref)
			h.wantRecords(what)
			h.wantStats(what, b.ref, PrefixStats{Puts: 1, PutErrors: 1})
		})
		t.Run("a HEAD does not find it", func(t *testing.T) {
			h := start(t, true)
			h.wantStoreError(what, b.ref, h.result(what, h.goUpload(h.ctx, b.ref, b.plain)), store.ErrUnsupported)
			h.wantCalls(what, 0, b.ref, layerTestHead)
			h.wantState(what+", no event", b.ref, blockUnknown)
		})
		t.Run("Known", func(t *testing.T) {
			h := start(t, false)
			h.store.serve(b)
			h.fetchBlock(what+", a fetch works", b)
			h.uploadBlock(what, b)
			h.wantCalls(what, 0, b.ref, layerTestTierGet, layerTestGet, layerTestTierPut)
		})
		t.Run("a HEAD finds it", func(t *testing.T) {
			h := start(t, true)
			h.store.serve(b)
			h.uploadBlock(what, b)
			h.wantCalls(what, 0, b.ref, layerTestHead)
		})
	})
}

// T12.
func TestStoreAndTheTier(t *testing.T) {
	const what = "§10, §15 properties 41 and 43"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range allKinds {
			t.Run(k.name, func(t *testing.T) {
				h := layerTestNew(t, s, layerTestWithTier)
				b := layerTestMake(t, s, k.kind, 1, 100)
				h.tier.set(b.ref, layerTestReply{body: b.body})
				h.fetchBlock(what+", a hit of the tier", b)
				h.wantCached(what, b)
				h.uploadBlock(what+", neither the tier nor the cache is evidence", b)

				calls := h.wantCalls(what, 0, b.ref, layerTestTierGet, layerTestPut, layerTestTierPut)
				put, offered := calls[1].body, calls[2].body
				if !bytes.Equal(offered, b.body) {
					t.Fatalf("ADR 0063 %s: the tier is offered %d bytes that are not the stored body", what, len(offered))
				}
				if len(put) != len(offered) || &put[0] != &offered[0] {
					t.Errorf("ADR 0063 §8, step 6: the tier is offered another slice than the body of the PUT")
				}
				if s.Config().Encrypted && bytes.Contains(offered, b.plain) {
					t.Errorf("ADR 0063 %s: the tier is offered plaintext", what)
				}
			})
		}
	})
}

// T13.
func TestStoreLooksAgainAfterAHead(t *testing.T) {
	const what = "§8, §15 property 57"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		n := int64(len(b.body))
		for _, c := range []struct {
			name   string
			stored bool // so the HEAD matches
			event  blockEvent
			puts   bool
			stats  PrefixStats
		}{
			{"it matches, and damage was found", true, blockVerifyFailed, true, PrefixStats{Heads: 1, HeadsFound: 1, Puts: 1, PutBytes: n}},
			{"it finds nothing, and the block became Known", false, blockVerified, true, PrefixStats{Heads: 1, Puts: 1, PutBytes: n}},
			{"it matches, and the block became Known", true, blockVerified, false, PrefixStats{Heads: 1, HeadsFound: 1, SkippedHead: 1}},
		} {
			t.Run(c.name, func(t *testing.T) {
				h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.HeadData = true })
				if c.stored {
					h.store.serve(b)
				}
				g := h.holdHead(b.ref, true, layerTestAnswer{})
				u := h.goUpload(h.ctx, b.ref, b.plain)
				h.entered(g, what)
				mustFire(t, h.l.knowledge, b.ref, c.event)
				g.open()
				h.wantStored(what, u)
				if c.puts {
					h.wantCalls(what, 0, b.ref, layerTestHead, layerTestPut)
				} else {
					h.wantCalls(what, 0, b.ref, layerTestHead)
				}
				h.wantState(what, b.ref, blockKnown)
				h.wantStats(what, b.ref, c.stats)
				if c.event == blockVerifyFailed {
					h.wantRecords(what, layerTestLogged(layerTestMsgRepaired, b.ref))
				} else {
					h.wantRecords(what)
				}
			})
		}
	})
}

// T14 (a), by Close. Seal gets no ctx. But the context package registers the upload's ctx with
// the AfterFunc method of the caller's, and stops that registration only after it has ended the
// upload's ctx. So when no registration is left, Close has ended it.
func TestStoreSendsNothingAfterCloseInSeal(t *testing.T) {
	const what = "§8, before each request, §12, §15 property 59"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		for _, head := range []bool{false, true} {
			t.Run(fmt.Sprintf("head=%v", head), func(t *testing.T) {
				sealer := &layerTestSealer{Sealer: s}
				h := layerTestNew(t, sealer, layerTestHeadFor(seal.KindData, head))
				g := h.holdSeal(sealer, nil)
				ctx := &schedTestAfterCtx{Context: context.Background(), never: make(chan struct{})}
				u := h.goUpload(ctx, b.ref, b.plain)
				h.entered(g, what)
				if ctx.left() == 0 {
					t.Fatalf("ADR 0063 §9: %s: the ctx of the upload is not registered with that of its caller, so this test cannot see its end", what)
				}
				closed := schedTestDone(h.l.Close)
				h.until(what+": Close ends the ctx of the upload", func() bool { return ctx.left() == 0 })
				g.open()
				h.wantStoreError(what, b.ref, h.result(what, u), ErrClosed)
				h.within(closed, "§12: Close returns")
				h.wantCalls(what+", no request", 0, b.ref)
				h.wantState(what, b.ref, blockUnknown)
				h.wantNotCached(what, b.ref)
				h.wantStats(what, b.ref, PrefixStats{})
			})
		}
	})
}

// T14 (a), by the end of the caller's ctx.
func TestStoreSendsNothingAfterItsContextEndedInSeal(t *testing.T) {
	const what = "§8, before each request, §15 property 59"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		for _, head := range []bool{false, true} {
			t.Run(fmt.Sprintf("head=%v", head), func(t *testing.T) {
				sealer := &layerTestSealer{Sealer: s}
				h := layerTestNew(t, sealer, layerTestHeadFor(seal.KindData, head))
				ctx, cancel := context.WithCancel(h.ctx)
				defer cancel()
				sealer.seal = func(k seal.Kind, plaintext []byte, want seal.Name) ([]byte, error) {
					cancel()
					return s.Seal(k, plaintext, want)
				}
				h.wantEnded(what, h.result(what, h.goUpload(ctx, b.ref, b.plain)), context.Canceled)
				h.wantCalls(what+", no request", 0, b.ref)
				h.wantState(what, b.ref, blockUnknown)
				h.wantNotCached(what, b.ref)
				h.wantStats(what, b.ref, PrefixStats{})
			})
		}
	})
}

// T14 (b).
func TestStoreSendsNoPutAfterItsContextEndedInHead(t *testing.T) {
	const what = "§8, what the leader returns, §15 property 59"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		for _, c := range []struct {
			name    string
			stored  bool
			answer  layerTestAnswer
			suspect bool // damage is found while the HEAD is held
			skips   bool
			stats   PrefixStats
		}{
			{"it is cut", true, layerTestAnswer{ctxErr: true}, false, false, PrefixStats{Heads: 1}},
			{"it finds nothing", false, layerTestAnswer{}, false, false, PrefixStats{Heads: 1}},
			{"it matches, and damage was found", true, layerTestAnswer{}, true, false, PrefixStats{Heads: 1, HeadsFound: 1}},
			{"it matches", true, layerTestAnswer{}, false, true, PrefixStats{Heads: 1, HeadsFound: 1, SkippedHead: 1}},
		} {
			for _, byClose := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/byClose=%v", c.name, byClose), func(t *testing.T) {
					h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.HeadData = true })
					if c.stored {
						h.store.serve(b)
					}
					g := h.holdHead(b.ref, true, c.answer)
					ctx, cancel := context.WithCancel(h.ctx)
					defer cancel()
					u := h.goUpload(ctx, b.ref, b.plain)
					ended := h.cut(what, h.entered(g, what), cancel, byClose)
					if c.suspect {
						mustFire(t, h.l.knowledge, b.ref, blockVerifyFailed)
					}
					g.open()
					if c.skips {
						h.wantStored(what, u)
					} else {
						h.wantCut(what, b.ref, h.result(what, u), byClose)
					}
					h.within(ended, "§12: Close returns")
					h.wantCalls(what+", no PUT", 0, b.ref, layerTestHead)
					h.wantStats(what, b.ref, c.stats)
					h.wantRecords(what)
				})
			}
		}
	})
}

// T14 (c) and (d).
func TestStoreAPutThatOutlivesItsContext(t *testing.T) {
	const what = "§8, what the leader returns, §15 property 59"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		for _, c := range []struct {
			name   string
			answer layerTestAnswer
			stored bool
		}{
			{"it returns nil", layerTestAnswer{}, true},
			{"it returns the error of its ctx", layerTestAnswer{ctxErr: true}, false},
			{"it returns another error", layerTestAnswer{err: errors.New("the store answers 503")}, false},
		} {
			for _, byClose := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/byClose=%v", c.name, byClose), func(t *testing.T) {
					h := layerTestNew(t, s, layerTestWithTier)
					g := h.holdPut(b.ref, true, c.answer)
					ctx, cancel := context.WithCancel(h.ctx)
					defer cancel()
					u := h.goUpload(ctx, b.ref, b.plain)
					ended := h.cut(what, h.entered(g, what), cancel, byClose)
					g.open()
					err := h.result(what, u)
					h.within(ended, "§12: Close returns")
					h.wantRecords(what)
					if !c.stored {
						h.wantCut(what, b.ref, err, byClose)
						h.wantCalls(what, 0, b.ref, layerTestPut)
						h.wantState(what+", no event", b.ref, blockUnknown)
						h.wantNotCached(what, b.ref)
						h.wantStats(what, b.ref, PrefixStats{Puts: 1})
						return
					}
					h.wantEnded(what+", the block is stored", err, nil)
					h.wantCalls(what, 0, b.ref, layerTestPut, layerTestTierPut)
					h.wantState(what, b.ref, blockKnown)
					h.wantCached(what, b)
					h.wantStats(what, b.ref, PrefixStats{Puts: 1, PutBytes: int64(len(b.body))})
				})
			}
		}
	})
}

// T21. Each case runs with a log that works too, so the two results are the same.
func TestStoreALogThatPanicsChangesNothing(t *testing.T) {
	const what = "§10, §15 property 52"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, panics := range []bool{false, true} {
			t.Run(fmt.Sprintf("panics=%v", panics), func(t *testing.T) {
				h := layerTestNew(t, s, layerTestWithTier)
				h.log.panics = panics
				b := layerTestMake(t, s, seal.KindData, 1, 100)
				h.startIn(b.ref, blockSuspect)
				h.uploadBlock(what, b)
				h.wantCalls(what, 0, b.ref, layerTestPut, layerTestTierPut)
				h.wantState(what, b.ref, blockKnown)
				h.wantCached(what, b)
				h.wantStats(what, b.ref, PrefixStats{Puts: 1, PutBytes: int64(len(b.body))})
				h.wantRecords(what, layerTestLogged(layerTestMsgRepaired, b.ref))
				if got := h.uploads(); got != (poolCounts{}) {
					t.Errorf("ADR 0063 %s: after the Store the upload counts are %+v, want 0", what, got)
				}
			})
		}
	})
}
