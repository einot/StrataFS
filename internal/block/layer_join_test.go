package block

// Clean-room tests of several Stores of one block at a time, and of the end of the layer. They
// are written from ADR 0063 §2, §7 to §10, §12, §15, §16 and §18 to §21, without reading the
// code.
//
// Of the properties of ADR 0063 §15, this file covers:
//   - 36, 54 to 56, 58 and 60, whole. Property 60 finds a fault only by chance;
//   - what wakes a call that joined (§8), its own ctx included;
//   - 45 and 46, what a Store does.
//
// A Store that has joined another is seen by StoreJoins, which rises before the call waits
// (§21).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/seal"
	"strata/internal/store"
)

// T15.
func TestStoreThatJoinedTakesTheAnswerOfThePut(t *testing.T) {
	const what = "§8, a call that joined, §15 properties 36 and 55"
	refused := errors.New("the store answers 503")
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		pairs := [][2]seal.Kind{{seal.KindData, seal.KindData}, {seal.KindDirent, seal.KindDirent}}
		if !s.Config().Encrypted {
			// Equal bytes are one object under m/, whatever the kind.
			pairs = append(pairs, [2]seal.Kind{seal.KindIndirect, seal.KindDirent})
		}
		for _, pair := range pairs {
			b := layerTestMake(t, s, pair[0], 1, 100)
			joined := Ref{Kind: pair[1], Name: b.ref.Name}
			for _, fails := range []bool{false, true} {
				for _, wrong := range []bool{false, true} {
					t.Run(fmt.Sprintf("%v leads, %v joins/fails=%v/wrong plaintext=%v", pair[0], pair[1], fails, wrong), func(t *testing.T) {
						h := layerTestNew(t, s, layerTestWithTier)
						var answer layerTestAnswer
						if fails {
							answer.err = refused
						}
						g := h.holdPut(b.ref, true, answer)
						leader := h.goUpload(h.ctx, b.ref, b.plain)
						h.entered(g, what)
						p := b.plain
						if wrong {
							p = layerTestFlip(p, 0)
						}
						joiner := h.goJoin(h.ctx, what, joined, p)
						if got := h.uploads(); got.Waiters != 1 || got.Running != 1 {
							t.Errorf("ADR 0063 §8: a call that joined holds nothing, but the upload counts are %+v, want those of the leader", got)
						}
						g.open()

						joinerErr := h.result(what, joiner)
						// The join ends last. So all of this holds as soon as the joined call returns.
						if got := h.uploads(); got != (poolCounts{}) {
							t.Errorf("ADR 0063 §8, step 7: when the joined call has returned, the upload counts are %+v, want 0", got)
						}
						if fails {
							h.wantCalls(what, 0, b.ref, layerTestPut)
							leaderErr := h.result(what, leader)
							h.wantStoreError(what+", the joined call", joined, joinerErr, refused)
							h.wantStoreError(what+", the leader", b.ref, leaderErr, refused)
							h.wantCause(what+", the joined call", joinerErr, refused)
							h.wantCause(what+", the leader", leaderErr, refused)
							h.wantNotCached(what, b.ref)
							h.wantState(what+", no event", b.ref, blockUnknown)
							h.wantStats(what, b.ref, PrefixStats{Puts: 1, PutErrors: 1, StoreJoins: 1})
						} else {
							h.wantCalls(what, 0, b.ref, layerTestPut, layerTestTierPut)
							h.wantCached(what, b)
							h.wantEnded(what+", the joined call", joinerErr, nil)
							h.wantStored(what+", the leader", leader)
							h.wantState(what, b.ref, blockKnown)
							h.wantStats(what, b.ref, PrefixStats{Puts: 1, PutBytes: int64(len(b.body)), StoreJoins: 1})
						}
						if joined != b.ref {
							h.wantNotCached(what+", the Ref of the joined call", joined)
						}
						h.wantRecords(what)
					})
				}
			}
		}
	})
}

// T15, a joined call whose own ctx ends while the leader runs.
func TestStoreThatJoinedReturnsWhenItsOwnContextEnds(t *testing.T) {
	const what = "§8, what wakes a joined call"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		for _, want := range []error{context.Canceled, context.DeadlineExceeded} {
			t.Run(want.Error(), func(t *testing.T) {
				h := layerTestNew(t, s, nil)
				g := h.holdPut(b.ref, true, layerTestAnswer{})
				leader := h.goUpload(h.ctx, b.ref, b.plain)
				putCtx := h.entered(g, what)

				ctx, end := context.WithCancel(h.ctx)
				defer end()
				if want == context.DeadlineExceeded {
					late := &layerTestLateCtx{Context: context.Background(), passed: make(chan struct{})}
					ctx, end = late, func() { close(late.passed) }
				}
				leaves := h.goJoin(ctx, what, b.ref, b.plain)
				stays := h.goJoin(h.ctx, what, b.ref, b.plain)

				end()
				h.wantEnded(what+", while the PUT is held", h.result(what, leaves), want)
				select {
				case <-leader.done:
					t.Errorf("ADR 0063 %s: the leader returned when the ctx of a joined call ended", what)
				case <-stays.done:
					t.Errorf("ADR 0063 %s: the other joined call returned when the ctx of the first ended", what)
				default:
				}
				if err := putCtx.Err(); err != nil {
					t.Errorf("ADR 0063 %s: the ctx of the PUT has ended with %v when that of a joined call did", what, err)
				}
				g.open()
				h.wantStored(what+", the leader", leader)
				h.wantStored(what+", the other joined call", stays)
				h.wantCalls(what, 0, b.ref, layerTestPut)
				h.wantStats(what, b.ref, PrefixStats{Puts: 1, PutBytes: int64(len(b.body)), StoreJoins: 2})
			})
		}
	})
}

// T16.
func TestStoreThatJoinedStartsAgain(t *testing.T) {
	const (
		what    = "§8, the leader ended in another way, §15 properties 36 and 54"
		forSlot = "slot"
		inSeal  = "Seal"
	)
	own := errors.New("Go refused to make a cipher")
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		n := int64(len(b.body))
		for _, c := range []struct {
			name    string
			held    string // where the leader is when the other call joins
			cancels bool   // the ctx of the leader ends there
			stored  bool   // the object is in the bucket, so with HEAD on it is found
			wrong   bool   // the leader has another plaintext
			end     func() error
			check   func(h *layerTest, leader *layerTestUpload)
			calls   []string
			stats   PrefixStats
		}{
			{
				name: "its ctx ends while it waits for a slot", held: forSlot, cancels: true,
				calls: []string{layerTestPut},
				stats: PrefixStats{Puts: 1, PutBytes: n, StoreJoins: 1},
			},
			{
				name: "its ctx ends during its HEAD", held: layerTestHead, cancels: true,
				calls: []string{layerTestHead, layerTestHead, layerTestPut},
				stats: PrefixStats{Heads: 2, Puts: 1, PutBytes: n, StoreJoins: 1},
			},
			{
				name: "its ctx ends during its PUT", held: layerTestPut, cancels: true,
				calls: []string{layerTestPut, layerTestPut},
				stats: PrefixStats{Puts: 2, PutBytes: n, StoreJoins: 1},
			},
			{
				name: "its HEAD matches", held: layerTestHead, stored: true,
				check: func(h *layerTest, leader *layerTestUpload) { h.wantStored(what+", the leader", leader) },
				calls: []string{layerTestHead, layerTestHead},
				stats: PrefixStats{Heads: 2, HeadsFound: 2, SkippedHead: 2, StoreJoins: 1},
			},
			{
				name: "ErrChanged", held: inSeal, wrong: true,
				check: func(h *layerTest, leader *layerTestUpload) {
					h.wantStoreError(what+", the leader", b.ref, h.result(what, leader), ErrChanged, seal.ErrNameMismatch)
				},
				calls: []string{layerTestPut},
				stats: PrefixStats{Puts: 1, PutBytes: n, StoreJoins: 1},
			},
			{
				name: "another error of Seal", held: inSeal, end: func() error { return own },
				check: func(h *layerTest, leader *layerTestUpload) {
					h.wantStoreError(what+", the leader", b.ref, h.result(what, leader), own)
				},
				calls: []string{layerTestPut},
				stats: PrefixStats{Puts: 1, PutBytes: n, StoreJoins: 1},
			},
			{
				name: "a panic", held: inSeal, end: func() error { schedTestEndByPanic(); return nil },
				check: func(h *layerTest, leader *layerTestUpload) { h.wantAborted(what+", the leader", leader, false) },
				calls: []string{layerTestPut},
				stats: PrefixStats{Puts: 1, PutBytes: n, StoreJoins: 1},
			},
			{
				name: "a Goexit", held: inSeal, end: func() error { schedTestEndByGoexit(); return nil },
				check: func(h *layerTest, leader *layerTestUpload) { h.wantAborted(what+", the leader", leader, true) },
				calls: []string{layerTestPut},
				stats: PrefixStats{Puts: 1, PutBytes: n, StoreJoins: 1},
			},
		} {
			t.Run(c.name, func(t *testing.T) {
				sealer := &layerTestSealer{Sealer: s}
				h := layerTestNew(t, sealer, func(_ *layerTest, o *Options) {
					o.Uploads, o.HeadData = 1, c.held == layerTestHead
				})
				if c.stored {
					h.store.serve(b)
				}
				var g *layerTestGate
				var slot *layerTestSlot
				switch c.held {
				case forSlot:
					slot = h.goAcquire(1)
					h.wantSlot(what, slot)
				case inSeal:
					g = h.holdSeal(sealer, c.end)
				case layerTestHead:
					g = h.holdHead(b.ref, false, layerTestAnswer{})
				case layerTestPut:
					g = h.holdPut(b.ref, false, layerTestAnswer{})
				}
				oneWaits := func(c poolCounts) bool { return c.WaitingDemand == 1 }

				ctx, cancel := context.WithCancel(h.ctx)
				defer cancel()
				p := b.plain
				if c.wrong {
					p = layerTestFlip(p, 0)
				}
				leader := h.goUpload(ctx, b.ref, p)
				if slot != nil {
					h.untilUploads(what+": the leader waits for a slot", oneWaits)
				} else {
					h.entered(g, what)
				}
				joiner := h.goJoin(h.ctx, what, b.ref, b.plain)

				if c.cancels {
					cancel()
					h.wantEnded(what+", the leader", h.result(what, leader), context.Canceled)
					if slot != nil {
						h.untilUploads(what+": the joined call waits for a slot of its own", oneWaits)
						slot.release()
					} else {
						h.entered(g, what+", the joined call makes a request of its own")
						g.open()
					}
				} else {
					g.open()
					c.check(h, leader)
				}
				h.wantStored(what+", the joined call", joiner)
				h.wantCalls(what, 0, b.ref, c.calls...)
				h.wantStats(what, b.ref, c.stats)
				if c.stored {
					h.wantState(what, b.ref, blockUnknown)
				} else {
					h.wantState(what, b.ref, blockKnown)
					h.wantCached(what, b)
				}
				h.wantRecords(what)
				if got := h.uploads(); got != (poolCounts{}) {
					t.Errorf("ADR 0063 %s: at the end the upload counts are %+v, want 0", what, got)
				}
			})
		}
	})
}

// T17.
func TestStoreThatJoinedLooksAtTheKnowledge(t *testing.T) {
	const what = "§8, why it looks at the knowledge, §15 property 56"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		for _, c := range []struct {
			name        string
			joinsBefore bool // it joins while the PUT is held, and so before the failure
			fetches     bool // a real Fetch finds the block missing
		}{
			{"it joined during the PUT", true, false},
			{"it calls after the failure", false, false},
			{"it calls after a Fetch that failed", false, true},
		} {
			t.Run(c.name, func(t *testing.T) {
				h := layerTestNew(t, s, func(h *layerTest, o *Options) {
					o.Tier = h.tier
					if c.fetches {
						o.CacheBytes = 0
					}
				})
				offer := h.gate(true)
				h.tier.setOffer(b.ref, layerTestOffer{gate: offer})
				first := h.holdPut(b.ref, true, layerTestAnswer{})
				leader := h.goUpload(h.ctx, b.ref, b.plain)
				h.entered(first, what)
				var joiner *layerTestUpload
				if c.joinsBefore {
					joiner = h.goJoin(h.ctx, what, b.ref, b.plain)
				}
				first.open()
				h.entered(offer, what+", the leader offers the body")
				h.wantState(what+", the PUT has answered", b.ref, blockKnown)

				calls := []string{layerTestPut, layerTestTierPut}
				records := []layerTestRecord{layerTestLogged(layerTestMsgRepaired, b.ref)}
				if c.fetches {
					h.store.set(b.ref.Key(), layerTestReply{err: layerTestNotFound()})
					data, err := h.fetch(what, b.ref)
					h.wantError(what, b.ref, data, err, ErrMissing, store.ErrNotFound)
					calls = append(calls, layerTestTierGet, layerTestGet)
					records = append([]layerTestRecord{layerTestLogged(layerTestMsgMissing, b.ref)}, records...)
				} else {
					mustFire(t, h.l.knowledge, b.ref, blockGetNotFound)
				}
				if joiner == nil {
					joiner = h.goJoin(h.ctx, what, b.ref, b.plain)
				}
				second := h.holdPut(b.ref, true, layerTestAnswer{})
				offer.open()
				h.wantStored(what+", the leader", leader)
				h.entered(second, what+", the joined call makes a second PUT")
				select {
				case <-joiner.done:
					t.Errorf("ADR 0063 %s: the joined call returned before the second PUT did", what)
				default:
				}
				second.open()
				h.wantStored(what+", the joined call", joiner)
				h.wantCalls(what, 0, b.ref, append(calls, layerTestPut, layerTestTierPut)...)
				h.wantState(what, b.ref, blockKnown)
				h.wantRecords(what, records...)
				if got := h.prefixStats(b.ref).StoreJoins; got != 1 {
					t.Errorf("ADR 0063 §10: StoreJoins is %d, want 1", got)
				}
			})
		}
	})
}

// T18.
func TestStoreALeaderThatPanicsHangsNobody(t *testing.T) {
	const (
		what   = "§8, a panic in the leader, §15 property 58"
		inSeal = "Seal"
	)
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindDirent, 1, 100)
		for _, goexit := range []bool{false, true} {
			end := schedTestEndByPanic
			if goexit {
				end = schedTestEndByGoexit
			}
			// Each method in the order in which a Store calls it.
			for i, place := range []string{inSeal, layerTestHead, layerTestPut, layerTestTierPut} {
				t.Run(fmt.Sprintf("%s/goexit=%v", place, goexit), func(t *testing.T) {
					sealer := &layerTestSealer{Sealer: s}
					h := layerTestNew(t, sealer, func(h *layerTest, o *Options) { o.Uploads, o.HeadMeta, o.Tier = 1, true, h.tier })
					switch place {
					case inSeal:
						sealer.seal = func(seal.Kind, []byte, seal.Name) ([]byte, error) {
							end()
							return nil, errors.New("this is not reached")
						}
					case layerTestHead:
						h.store.setHead(b.ref, layerTestAnswer{end: end})
					case layerTestPut:
						h.store.setPut(b.ref, layerTestAnswer{end: end})
					case layerTestTierPut:
						h.tier.setOffer(b.ref, layerTestOffer{end: end})
					}
					all := []string{layerTestHead, layerTestPut, layerTestTierPut}

					u := h.goUpload(h.ctx, b.ref, b.plain)
					h.wantAborted(what, u, goexit)
					if got := h.uploads(); got != (poolCounts{}) {
						t.Errorf("ADR 0063 %s: when the Store has ended, the upload counts are %+v, want 0", what, got)
					}
					h.wantCalls(what, 0, b.ref, all[:i]...)
					h.wantRecords(what + ", nothing is logged")

					sealer.seal = nil
					h.store.setHead(b.ref, layerTestAnswer{})
					h.store.setPut(b.ref, layerTestAnswer{})
					h.tier.setOffer(b.ref, layerTestOffer{})
					h.uploadBlock(what+", the next Store works", b)
					if place == layerTestTierPut {
						h.wantCalls(what+", the block was stored", i, b.ref)
						h.wantCached(what, b)
					} else {
						h.wantCalls(what+", the next Store", i, b.ref, all...)
					}
					h.wantState(what, b.ref, blockKnown)
				})
			}
			t.Run(fmt.Sprintf("a joined call after Tier.Put/goexit=%v", goexit), func(t *testing.T) {
				h := layerTestNew(t, s, layerTestWithTier)
				g := h.gate(true)
				h.tier.setOffer(b.ref, layerTestOffer{gate: g, end: end})
				put := h.holdPut(b.ref, true, layerTestAnswer{})
				leader := h.goUpload(h.ctx, b.ref, b.plain)
				h.entered(put, what)
				// Once the PUT has answered, the block is Known, and a new call would not join.
				joiner := h.goJoin(h.ctx, what, b.ref, b.plain)
				put.open()
				h.entered(g, what+", the leader offers the body")
				g.open()
				h.wantAborted(what, leader, goexit)
				h.wantStored(what+", the joined call", joiner)
				h.wantCalls(what+", no second PUT", 0, b.ref, layerTestPut, layerTestTierPut)
				h.wantStats(what, b.ref, PrefixStats{Puts: 1, PutBytes: int64(len(b.body)), StoreJoins: 1})
				h.wantRecords(what + ", nothing is logged")
			})
		}
	})
}

// slowJoin starts a Store of b that joins another, and whose ctx has ended for it only once
// finish is called. Until then, Done of the ctx does not return. So everything that can wake
// the call is ready when it looks.
//
// This needs that a Store does not call Done of its ctx before it has joined, nor with a mutex
// held. ADR 0063 does not promise the first, but there is no other way to make two reasons
// ready together. A change that calls Done earlier fails the tests that use this and is not a
// defect by itself. The tests must then be adapted.
func (h *layerTest) slowJoin(what string, b layerTestBlock) (u *layerTestUpload, finish func()) {
	h.t.Helper()
	const hint = "if Store now calls ctx.Done() before it joins, that is no defect by itself, and this test must be adapted"
	ctx := &schedTestSlowCtx{Context: context.Background(), gate: make(chan struct{})}
	end := sync.OnceFunc(func() { close(ctx.gate) })
	h.t.Cleanup(end)
	// If Store calls Done too early, nothing moves until Done returns. So it returns in the end.
	var late atomic.Bool
	watchdog := time.AfterFunc(schedTestWait/2, func() {
		late.Store(true)
		end()
	})
	u = h.goJoin(ctx, what+" ("+hint+")", b.ref, b.plain)
	return u, func() {
		h.t.Helper()
		watchdog.Stop()
		if late.Load() {
			h.t.Fatalf("ADR 0063 %s: the round did not end in %v while Done of the ctx waited; %s", what, schedTestWait/2, hint)
		}
		end()
	}
}

// T19 (a).
func TestStoreThatJoinedPrefersTheAnswerToItsEndedContext(t *testing.T) {
	const what = "§8, what wakes a joined call, 1 before 3"
	refused := errors.New("the store answers 503")
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, fails := range []bool{false, true} {
			t.Run(fmt.Sprintf("fails=%v", fails), func(t *testing.T) {
				h := layerTestNew(t, s, nil)
				for _, b := range layerTestMakeAll(t, s, seal.KindData, 50, 100) {
					var answer layerTestAnswer
					if fails {
						answer.err = refused
					}
					g := h.holdPut(b.ref, true, answer)
					leader := h.goUpload(h.ctx, b.ref, b.plain)
					h.entered(g, what)
					joiner, finish := h.slowJoin(what, b)
					g.open()
					// The leader ends the join before it returns.
					leaderErr := h.result(what+", the leader", leader)
					finish()
					err := h.result(what+", the joined call", joiner)
					if fails {
						h.wantStoreError(what, b.ref, leaderErr, refused)
						h.wantStoreError(what, b.ref, err, refused)
					} else {
						h.wantEnded(what, leaderErr, nil)
						h.wantEnded(what, err, nil)
					}
					if t.Failed() {
						return
					}
				}
			})
		}
	})
}

// T19 (b), and the answer of the PUT before the close.
func TestStoreThatJoinedAndTheCloseOfTheLayer(t *testing.T) {
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		start := func(t *testing.T, what string) (h *layerTest, g *layerTestGate, leader, joiner *layerTestUpload, finish func()) {
			t.Helper()
			h = layerTestNew(t, s, nil)
			g = h.holdPut(b.ref, true, layerTestAnswer{})
			leader = h.goUpload(h.ctx, b.ref, b.plain)
			h.entered(g, what)
			joiner, finish = h.slowJoin(what, b)
			return h, g, leader, joiner, finish
		}
		t.Run("the close before its ended ctx", func(t *testing.T) {
			const what = "§8, what wakes a joined call, 2 before 3"
			for range 50 {
				h, g, leader, joiner, finish := start(t, what)
				closed := schedTestDone(h.l.Close)
				h.until(what+": the layer is closed", h.l.scheduler.closed)
				// The phase changes in a hold of the scheduler's mutex, and closed takes no lock.
				// counts takes it, so that hold has ended after this.
				h.uploads()
				finish()
				h.wantStoreError(what, b.ref, h.result(what, joiner), ErrClosed)
				g.open()
				h.wantStored(what+", the leader", leader)
				h.within(closed, "§12: Close returns")
				if t.Failed() {
					return
				}
			}
		})
		t.Run("the answer before the close", func(t *testing.T) {
			const what = "§8, what wakes a joined call, 1 before 2 and 3"
			for range 50 {
				h, g, leader, joiner, finish := start(t, what)
				g.open()
				h.wantStored(what+", the leader", leader)
				h.within(schedTestDone(h.l.Close), "§12: Close returns, and does not wait for a joined call")
				finish()
				h.wantStored(what+", the joined call", joiner)
				if t.Failed() {
					return
				}
			}
		})
	})
}

// T20, property 45.
func TestStoreGoesOnAfterStopPrefetch(t *testing.T) {
	const what = "§12, §15 property 45"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, nil)
		blocks := layerTestMakeAll(t, s, seal.KindData, 2, 100)
		b := blocks[0]
		g := h.holdPut(b.ref, true, layerTestAnswer{})
		leader := h.goUpload(h.ctx, b.ref, b.plain)
		putCtx := h.entered(g, what)
		joiner := h.goJoin(h.ctx, what, b.ref, b.plain)
		h.within(schedTestDone(h.l.StopPrefetch), what+": StopPrefetch returns while the PUT is held")
		if err := putCtx.Err(); err != nil {
			t.Errorf("ADR 0063 %s: the ctx of the PUT has ended with %v", what, err)
		}
		g.open()
		h.wantStored(what+", the leader", leader)
		h.wantStored(what+", the joined call", joiner)
		h.wantCalls(what, 0, b.ref, layerTestPut)
		h.uploadBlock(what+", a later Store", blocks[1])
		h.wantCalls(what, 1, blocks[1].ref, layerTestPut)
	})
}

// T20, property 46.
func TestStoreAndClose(t *testing.T) {
	const what = "§12, §15 property 46"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		goroutines := runtime.NumGoroutine()
		h := layerTestNew(t, s, func(h *layerTest, o *Options) { o.Uploads, o.Tier = 1, h.tier })
		blocks := layerTestMakeAll(t, s, seal.KindData, 4, 100)
		stored, waits, fetched, fresh := blocks[0], blocks[1], blocks[2], blocks[3]
		put, get := h.holdPut(stored.ref, true, layerTestAnswer{}), h.hold(fetched)

		leader := h.goUpload(h.ctx, stored.ref, stored.plain)
		putCtx := h.entered(put, what)
		joiner := h.goJoin(h.ctx, what, stored.ref, stored.plain)
		waiter := h.goUpload(h.ctx, waits.ref, waits.plain)
		h.untilUploads(what+": the second upload waits", func(c poolCounts) bool { return c.WaitingDemand == 1 })
		fetch := h.goFetch(h.ctx, fetched.ref)
		h.entered(get, what)

		var released, early atomic.Bool
		closed := schedTestDone(func() {
			h.l.Close()
			if !released.Load() {
				early.Store(true)
			}
		})
		h.wantStoreError(what+", a joined call, while the PUT is held", stored.ref, h.result(what, joiner), ErrClosed)
		h.wantStoreError(what+", an upload that waits, while the PUT is held", waits.ref, h.result(what, waiter), ErrClosed)
		h.within(fetch.done, what+": a Fetch that waits returns while the PUT is held")
		h.wantError(what, fetched.ref, fetch.data, fetch.err, ErrClosed)
		h.within(putCtx.Done(), what+": the ctx of the PUT ends")
		select {
		case <-leader.done:
			t.Errorf("ADR 0063 §2, rule 7: the Store returned while its own PUT was held")
		default:
		}

		released.Store(true)
		put.open()
		h.wantStored(what+", the leader, whose PUT succeeded", leader)
		h.within(closed, what+": Close returns")
		if early.Load() {
			t.Errorf("ADR 0063 %s: Close returned while the PUT was held", what)
		}
		if got := h.uploads(); got != (poolCounts{}) {
			t.Errorf("ADR 0063 %s: after Close the upload counts are %+v, want 0", what, got)
		}
		h.wantState(what, stored.ref, blockKnown)
		h.wantNoCallFor(what+", the upload that waited", waits.ref)

		after := h.calls.count()
		for _, b := range []layerTestBlock{stored, waits, fresh} {
			h.wantStoreError(what+", after Close", b.ref, h.result(what, h.goUpload(h.ctx, b.ref, b.plain)), ErrClosed)
		}
		want := PrefixStats{Puts: 1, PutBytes: int64(len(stored.body)), StoreJoins: 1, Gets: 1, CacheMisses: 1, TierMisses: 1}
		h.wantStats(what+", after Close", stored.ref, want)
		h.until(what+": no goroutine is left", func() bool { return runtime.NumGoroutine() <= goroutines })
		if got := h.calls.count(); got != after {
			t.Errorf("ADR 0063 %s: the fakes got %d calls after Close had returned", what, got-after)
		}
	})
}

// T20, the offer to the tier.
func TestCloseWaitsForTheOfferToTheTier(t *testing.T) {
	const what = "§8, step 7, §12, §15 property 46"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, layerTestWithTier)
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		g := h.gate(true)
		h.tier.setOffer(b.ref, layerTestOffer{gate: g})
		u := h.goUpload(h.ctx, b.ref, b.plain)
		h.entered(g, what)
		if got := h.uploads(); got.Running != 1 {
			t.Errorf("ADR 0063 %s: while Tier.Put runs, the upload counts are %+v, want 1 running", what, got)
		}
		var released, early atomic.Bool
		closed := schedTestDone(func() {
			h.l.Close()
			if !released.Load() {
				early.Store(true)
			}
		})
		h.until(what+": the layer is closed", h.l.scheduler.closed)
		// A Close that does not wait gets a chance to return.
		for range 1000 {
			runtime.Gosched()
		}
		released.Store(true)
		g.open()
		h.wantStored(what, u)
		h.within(closed, what+": Close returns")
		if early.Load() {
			t.Errorf("ADR 0063 %s: Close returned while Tier.Put was held", what)
		}
	})
}

// T23. This finds a leader that does not ask the knowledge again, or that ends its join before
// Stored has fired, but only by chance.
func TestStoreOneBurstMakesOnePut(t *testing.T) {
	const (
		what    = "§8, §15 property 60"
		rounds  = 300
		callers = 8
	)
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, nil)
		h.store.putYields = 20
		for i := range rounds {
			b := layerTestMake(t, s, seal.KindData, i, 100)
			fs := make([]func(), callers)
			for g := range fs {
				fs[g] = func() {
					// Each caller comes a little later than the one before it. How much later
					// changes from round to round. So some meet the end of the leader.
					for range g * (i % 8) {
						runtime.Gosched()
					}
					if err := h.l.Store(h.ctx, b.ref, b.plain); err != nil {
						t.Errorf("ADR 0063 %s: round %d, caller %d: Store gives the error %v, want nil", what, i, g, err)
					}
				}
			}
			h.all(what+": every caller returns", fs...)
			calls := h.calls.since(i)
			if len(calls) != 1 || calls[0].method != layerTestPut || calls[0].key != b.ref.Key() || !bytes.Equal(calls[0].body, b.body) {
				t.Fatalf("ADR 0063 %s: round %d made %d calls, want one PUT of the block", what, i, len(calls))
			}
			if t.Failed() {
				return
			}
		}
		// Each call but the one that made the PUT joined, or found the block Known. One call can
		// do both: it joins a leader whose own look then says Known, starts again, and skips. So
		// the sum can be higher, but neither count alone can.
		const others = rounds * (callers - 1)
		got := h.prefixStats(testRef(seal.KindData, 0))
		if got.Puts != rounds {
			t.Errorf("ADR 0063 §10: %s: Puts is %d, want %d", what, got.Puts, rounds)
		}
		if got.StoreJoins+got.SkippedKnown < others || got.StoreJoins > others || got.SkippedKnown > others {
			t.Errorf("ADR 0063 §10: %s: StoreJoins is %d and SkippedKnown %d, want at most %d each, and at least that together",
				what, got.StoreJoins, got.SkippedKnown, others)
		}
	})
}
