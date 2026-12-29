package block

// Clean-room tests of the Layer: its memory, its knowledge, its flights, its tier, and its
// end. They are written from ADR 0063 §2, §4, §6, §7, §9, §10, §12, §15, §16 and §18 to §20,
// without reading the code.
//
// Of the properties of ADR 0063 §15, this file covers:
//   - 11, 12 and 15, for a Fetch;
//   - 17 to 21, the state after fetches;
//   - 23, 24, 26 to 32 and 34, through the Layer;
//   - 41 to 43, for a Fetch;
//   - 45 and 46, what Fetch and Prefetch do;
//   - 51 and 52.
//
// It also covers property 22 of ADR 0073 §16: what Open gets, and what Fetch returns.
//
// layer_test.go covers the rest of what P6 shows. layer_store_test.go, layer_join_test.go and
// layer_stats_test.go cover what P7 shows.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"strata/internal/seal"
	"strata/internal/store"
)

// L12.
func TestLayerSharesNoMemoryWithAReply(t *testing.T) {
	const what = "§6, §15 properties 11, 12 and 15"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, n := range []int{100, layerTestLimit(seal.KindData)} {
			b := layerTestMake(t, s, seal.KindData, 1, n)
			for _, fromTier := range []bool{false, true} {
				for _, cacheBytes := range []int64{1 << 20, 0} {
					for _, spare := range []bool{false, true} {
						t.Run(fmt.Sprintf("%d bytes/tier=%v/cache=%d/spare=%v", n, fromTier, cacheBytes, spare), func(t *testing.T) {
							h := layerTestNew(t, s, func(h *layerTest, o *Options) {
								o.CacheBytes = cacheBytes
								if fromTier {
									o.Tier = h.tier
								}
							})
							method := layerTestGet
							if fromTier {
								method = layerTestTierGet
								h.tier.set(b.ref, layerTestReply{body: b.body, spare: spare})
							} else {
								h.store.set(b.ref.Key(), layerTestReply{body: b.body, spare: spare})
							}

							first := h.fetchBlock(what, b)
							layerTestOverwrite(h.wantCalls(what, 0, b.ref, method)[0].body)
							h.wantBlock(what+", the reply was changed after Fetch returned", first, nil, b)

							h.fetchBlock(what+", the second Fetch", b)
							if cacheBytes == 0 {
								h.wantCalls(what+", nothing is cached", 0, b.ref, method, method)
							} else {
								h.wantCalls(what+", the second Fetch is a hit", 0, b.ref, method)
							}
							h.wantBlock(what, first, nil, b)
						})
					}
				}
			}
		}
	})
}

// L12, and property 22 of ADR 0073 §16. The layer copies no body, whatever its length: Open
// gets each reply itself, and returns new memory.
func TestLayerOpenGetsTheReplyItself(t *testing.T) {
	const what = "§6, ADR 0073 §16 property 22"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range allKinds {
			b := layerTestMake(t, s, k.kind, 1, layerTestLimit(k.kind))
			for _, tooLong := range []bool{false, true} {
				for _, fromTier := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/tooLong=%v/tier=%v", k.name, tooLong, fromTier), func(t *testing.T) {
						// The flight's goroutine writes opened, and the test reads it after Fetch.
						var opened [][]byte
						sealer := &layerTestSealer{Sealer: s, open: func(k seal.Kind, name seal.Name, body []byte) ([]byte, error) {
							opened = append(opened, body)
							return s.Open(k, name, body)
						}}
						h := layerTestNew(t, sealer, layerTestWithTier)
						body := b.body
						if tooLong {
							body = layerTestLonger(body)
						}
						if fromTier {
							h.tier.set(b.ref, layerTestReply{body: body})
							h.store.serve(b)
						} else {
							h.store.set(b.ref.Key(), layerTestReply{body: body, noLimit: true})
						}

						data, err := h.fetch(what, b.ref)
						good := !tooLong || fromTier
						if good {
							h.wantBlock(what, data, err, b)
						} else {
							h.wantError(what, b.ref, data, err, ErrDamaged, seal.ErrCorrupt)
						}

						// Each reply that has a body was opened, in the same order.
						var replies, others [][]byte
						for _, call := range h.calls.since(0) {
							switch {
							case call.method == layerTestTierPut:
								others = append(others, call.body)
							case call.ok:
								replies = append(replies, call.body)
							}
						}
						if len(replies) == 0 || len(replies) != len(opened) || len(replies[0]) != len(body) {
							t.Fatalf("ADR 0063 %s: %d replies and %d calls of Open, want as many, and the body of %d bytes first", what, len(replies), len(opened), len(body))
						}
						for i, reply := range replies {
							if len(opened[i]) != len(reply) || &opened[i][0] != &reply[0] {
								t.Errorf("ADR 0063 %s: Open number %d got %d bytes in another array than the reply of %d bytes", what, i+1, len(opened[i]), len(reply))
							}
						}
						if !good {
							return
						}

						// A change of what Fetch returned shows in no reply, and in nothing that the
						// tier was offered. No call runs any more, so the cached entry harms nobody.
						all := append(replies, others...)
						var before [][]byte
						for _, body := range all {
							before = append(before, bytes.Clone(body))
						}
						layerTestOverwrite(data)
						for i, body := range all {
							if !bytes.Equal(body, before[i]) {
								t.Errorf("ADR 0063 %s: a change of what Fetch returned changed a body of the store or of the tier", what)
							}
						}
						layerTestOverwrite(data)
						// The other way round. The tier can have been offered the array of a reply, and a
						// second change would undo the first.
						for _, body := range all {
							clear(body[:cap(body)])
						}
						h.wantBlock(what+", every body was changed after Fetch returned", data, nil, b)
					})
				}
			}
		}
	})
}

// L13.
func TestLayerKnownIsBounded(t *testing.T) {
	const what = "§7, §15 properties 17 and 18"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.KnownEntries = 8 })
		blocks := layerTestMakeAll(t, s, seal.KindData, 40, 100)
		h.store.serve(blocks...)
		for _, b := range blocks {
			h.fetchBlock(what, b)
		}
		wantCounts(t, h.l.knowledge, 8, 0, 0)
		for _, b := range blocks[36:] {
			h.wantState(what+", one of the last 4", b.ref, blockKnown)
		}
	})
}

// L14, property 19.
func TestLayerAGoodFetchDoesNotClearSuspect(t *testing.T) {
	const what = "§7, §15 property 19"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, nil)
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		h.store.set(b.ref.Key(), layerTestReply{body: layerTestFlip(b.body, 0)})
		h.wantDamaged(what, b.ref)
		h.store.serve(b)
		h.fetchBlock(what, b)
		h.wantState(what+", after a good fetch", b.ref, blockSuspect)
		h.wantRecords(what, layerTestLogged(layerTestMsgDamaged, b.ref))
	})
}

// L14, property 20.
func TestLayerAnOverflowKeepsEachBlockSuspect(t *testing.T) {
	const what = "§7, §10, §15 property 20"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.SuspectEntries = 2 })
		blocks := layerTestMakeAll(t, s, seal.KindData, 4, 100)
		for _, b := range blocks {
			h.store.set(b.ref.Key(), layerTestReply{body: layerTestFlip(b.body, 0)})
			h.wantDamaged(what, b.ref)
		}
		h.wantRecords(what,
			layerTestLogged(layerTestMsgDamaged, blocks[0].ref),
			layerTestLogged(layerTestMsgDamaged, blocks[1].ref),
			layerTestLogged(layerTestMsgDamaged, blocks[2].ref),
			layerTestLogged(layerTestMsgOverflow, Ref{}),
			layerTestLogged(layerTestMsgDamaged, blocks[3].ref),
		)
		h.store.serve(blocks...)
		for _, b := range blocks {
			h.fetchBlock(what, b)
		}
		for _, b := range blocks {
			h.wantState(what+", after a good fetch", b.ref, blockSuspect)
		}
		h.wantState(what+", a block never seen", testRef(seal.KindData, 99), blockSuspect)
	})
}

// L14, property 21.
func TestLayerPlainDamageIsKnownForEveryKindOfMetadata(t *testing.T) {
	const what = "§7, §15 property 21"
	s := layerTestPlainSealer(t)
	h := layerTestNew(t, s, nil)
	b := layerTestMake(t, s, seal.KindIndirect, 1, 100)
	h.store.set(b.ref.Key(), layerTestReply{body: layerTestFlip(b.body, 0)})
	h.wantDamaged(what, b.ref)
	h.wantState(what+", the same object as another kind", Ref{Kind: seal.KindDirent, Name: b.ref.Name}, blockSuspect)
	h.wantState(what+", the same name under b/", Ref{Kind: seal.KindData, Name: b.ref.Name}, blockUnknown)
}

// joined starts count calls of Fetch of r, whose GET is held at g, and waits until all of them
// wait for it.
func (h *layerTest) joined(what string, r Ref, g *layerTestGate, count int) []*layerTestFetch {
	h.t.Helper()
	calls := []*layerTestFetch{h.goFetch(h.ctx, r)}
	h.entered(g, what)
	for range count - 1 {
		calls = append(calls, h.goFetch(h.ctx, r))
	}
	h.untilFetches(fmt.Sprintf("%s: %d waiters", what, count), func(c poolCounts) bool { return c.Waiters == count })
	return calls
}

// L15.
func TestLayerOneBurstMakesOneGet(t *testing.T) {
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 1000)
		t.Run("good", func(t *testing.T) {
			const what = "§9, §15 property 23"
			h := layerTestNew(t, s, nil)
			g := h.hold(b)
			calls := h.joined(what, b.ref, g, 32)
			g.open()
			for _, call := range calls {
				h.within(call.done, what+": each Fetch returns")
				h.wantBlock(what, call.data, call.err, b)
			}
			h.wantCalls(what, 0, b.ref, layerTestGet)
			h.wantState(what, b.ref, blockKnown)
			h.wantRecords(what)
		})
		t.Run("missing", func(t *testing.T) {
			const what = "§4, §9, §15 property 30"
			// A second event for a Suspect block changes nothing. So the one record is what shows
			// that the flight took its steps once, and not once for each waiter.
			h := layerTestNew(t, s, nil)
			g := h.gate(false)
			h.store.set(b.ref.Key(), layerTestReply{err: layerTestNotFound(), gate: g})
			calls := h.joined(what, b.ref, g, 8)
			g.open()
			for _, call := range calls {
				h.within(call.done, what+": each Fetch returns")
				h.wantError(what, b.ref, call.data, call.err, ErrMissing, store.ErrNotFound)
			}
			h.wantCalls(what, 0, b.ref, layerTestGet)
			h.wantState(what, b.ref, blockSuspect)
			h.wantRecords(what, layerTestLogged(layerTestMsgMissing, b.ref))
		})
	})
}

// L16, property 24.
func TestLayerTheLimitsOfFetches(t *testing.T) {
	const what = "§9, §15 property 24"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		t.Run("the memory of one flight", func(t *testing.T) {
			for _, k := range allKinds {
				h := layerTestNew(t, s, nil)
				b := layerTestMake(t, s, k.kind, 1, 100)
				g := h.hold(b)
				h.goFetch(h.ctx, b.ref)
				h.entered(g, what)
				want := int64(8194)
				if k.kind != seal.KindData {
					want = 131074
				}
				if s.Config().Encrypted {
					want += 32
				}
				if got := h.fetches(); got.Running != 1 || got.Bytes != want {
					t.Errorf("ADR 0063 %s: one %s flight has the counts %+v, want 1 running with %d bytes", what, k.name, got, want)
				}
			}
		})

		blocks := layerTestMakeAll(t, s, seal.KindData, 12, 100)
		held := func(t *testing.T) (*layerTest, *layerTestGate) {
			t.Helper()
			h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.Fetches = 4 })
			g := h.gate(false)
			for _, b := range blocks {
				h.store.set(b.ref.Key(), layerTestReply{body: b.body, gate: g})
			}
			return h, g
		}
		wantMost := func(h *layerTest, want int) {
			h.t.Helper()
			if _, most := h.store.atOnce(); most != want {
				h.t.Errorf("ADR 0063 %s: up to %d GETs ran at once, want %d", what, most, want)
			}
			if got := h.calls.count(); got != len(blocks) {
				h.t.Errorf("ADR 0063 %s: the store got %d calls, want %d", what, got, len(blocks))
			}
		}
		t.Run("demand", func(t *testing.T) {
			h, g := held(t)
			var calls []*layerTestFetch
			for _, b := range blocks {
				calls = append(calls, h.goFetch(h.ctx, b.ref))
			}
			for range 4 {
				h.entered(g, what)
			}
			h.untilFetches(what+": 4 run and 8 wait", func(c poolCounts) bool { return c.Running == 4 && c.WaitingDemand == 8 })
			g.open()
			for i, call := range calls {
				h.within(call.done, what+": each Fetch returns")
				h.wantBlock(what, call.data, call.err, blocks[i])
			}
			wantMost(h, 4)
		})
		t.Run("prefetches alone", func(t *testing.T) {
			h, g := held(t)
			for _, b := range blocks {
				h.prefetch(what, h.ctx, b.ref, true)
			}
			for range 2 {
				h.entered(g, what)
			}
			if got := h.fetches(); got.RunningPrefetch != 2 || got.Running != 2 || got.WaitingPrefetch != 10 {
				t.Errorf("ADR 0063 %s: the counts are %+v, want 2 prefetches that run and 10 that wait", what, got)
			}
			g.open()
			h.idle(what)
			wantMost(h, 2)
			for _, b := range blocks {
				h.wantCached("§9, a prefetch", b)
			}
		})
	})
}

// wantNoCallFor checks that no fake was asked for r.
func (h *layerTest) wantNoCallFor(what string, r Ref) {
	h.t.Helper()
	for _, call := range h.calls.since(0) {
		if call.key == r.Key() {
			h.t.Errorf("ADR 0063 %s: %s was called for %s, want no call yet", what, call.method, call.key)
		}
	}
}

// L16, property 24, the memory of prefetches.
func TestLayerTheMemoryOfPrefetches(t *testing.T) {
	const what = "§9, §20, §15 property 24, the memory of a prefetch"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range allKinds {
			t.Run(k.name, func(t *testing.T) {
				h := layerTestNew(t, s, nil)
				b := layerTestMake(t, s, k.kind, 1, 100)
				g := h.hold(b)
				h.prefetch(what, h.ctx, b.ref, true)
				h.entered(g, what)
				need := 2 * s.MaxBody(k.kind)
				want := poolCounts{Running: 1, RunningPrefetch: 1, Bytes: need, PrefetchBytes: need, Requests: 1}
				if got := h.fetches(); got != want {
					t.Errorf("ADR 0063 %s: one held prefetch has the counts %+v, want %+v", what, got, want)
				}
			})
		}
		t.Run("half of FetchBytes binds", func(t *testing.T) {
			need := 2 * s.MaxBody(seal.KindData)
			h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.Fetches, o.FetchBytes = 64, 4*need })
			blocks := layerTestMakeAll(t, s, seal.KindData, 3, 100)
			var gates []*layerTestGate
			for _, b := range blocks {
				gates = append(gates, h.hold(b))
				h.prefetch(what, h.ctx, b.ref, true)
			}
			h.entered(gates[0], what)
			h.entered(gates[1], what)
			want := poolCounts{Running: 2, RunningPrefetch: 2, Bytes: 2 * need, PrefetchBytes: 2 * need, WaitingPrefetch: 1, Requests: 3}
			if got := h.fetches(); got != want {
				t.Errorf("ADR 0063 %s: three prefetches have the counts %+v, want %+v", what, got, want)
			}
			h.wantNoCallFor(what, blocks[2].ref)
			gates[0].open()
			h.entered(gates[2], what+", the third starts when one has ended")
			gates[1].open()
			gates[2].open()
			h.idle(what)
			if _, most := h.store.atOnce(); most != 2 {
				t.Errorf("ADR 0063 %s: up to %d GETs ran at once, want 2", what, most)
			}
		})
	})
}

// L16, a Prefetch that joins.
func TestLayerAPrefetchThatJoinsIsTrue(t *testing.T) {
	const what = "§2, §9, rule 4 of Prefetch"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		need := 2 * s.MaxBody(seal.KindData)
		t.Run("a Fetch", func(t *testing.T) {
			h := layerTestNew(t, s, nil)
			g := h.hold(b)
			call := h.goFetch(h.ctx, b.ref)
			h.entered(g, what)
			h.prefetch(what, h.ctx, b.ref, true)
			want := poolCounts{Running: 1, Bytes: need, Waiters: 1, Requests: 1}
			if got := h.fetches(); got != want {
				t.Errorf("ADR 0063 %s: the counts are %+v, want %+v", what, got, want)
			}
			g.open()
			h.within(call.done, what+": Fetch returns")
			h.wantBlock(what, call.data, call.err, b)
			h.idle(what)
			h.wantCalls(what+", no second GET", 0, b.ref, layerTestGet)
		})
		t.Run("a Prefetch", func(t *testing.T) {
			h := layerTestNew(t, s, nil)
			g := h.hold(b)
			h.prefetch(what, h.ctx, b.ref, true)
			h.entered(g, what)
			h.prefetch(what, h.ctx, b.ref, true)
			want := poolCounts{Running: 1, RunningPrefetch: 1, Bytes: need, PrefetchBytes: need, Requests: 2}
			if got := h.fetches(); got != want {
				t.Errorf("ADR 0063 %s: the counts are %+v, want %+v", what, got, want)
			}
			g.open()
			h.idle(what)
			h.wantCalls(what+", no second GET", 0, b.ref, layerTestGet)
			h.wantCached(what, b)
		})
	})
}

// L16, the prefetches that are refused at once.
func TestLayerRefusesAPrefetchThatCouldNeverStart(t *testing.T) {
	const what = "§2, §9, rule 5 of Prefetch"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range allKinds {
			b := layerTestMake(t, s, k.kind, 1, 100)
			need := 2 * s.MaxBody(k.kind)
			for _, c := range []struct {
				name       string
				fetches    int
				fetchBytes int64
			}{
				{"no slot", 1, 0},
				{"above half of FetchBytes", 0, 2*need - 1},
			} {
				t.Run(k.name+"/"+c.name, func(t *testing.T) {
					h := layerTestNew(t, s, func(h *layerTest, o *Options) {
						o.Fetches, o.FetchBytes, o.Tier = c.fetches, c.fetchBytes, h.tier
					})
					h.store.serve(b)
					h.prefetch(what, h.ctx, b.ref, false)
					if got := h.fetches(); got != (poolCounts{}) {
						t.Errorf("ADR 0063 %s: after a refusal the counts are %+v, want 0", what, got)
					}
					h.wantCalls(what+", no call", 0, b.ref)
					h.fetchBlock(what+", a Fetch still works", b)
					h.wantCalls(what, 0, b.ref, layerTestTierGet, layerTestGet, layerTestTierPut)
				})
			}
			t.Run(k.name+"/exactly half of FetchBytes", func(t *testing.T) {
				h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.FetchBytes = 2 * need })
				h.store.serve(b)
				h.prefetch(what, h.ctx, b.ref, true)
				h.idle(what)
				h.wantCached(what, b)
			})
		}
	})
}

// L16, property 26.
func TestLayerNoPrefetchStartsWhileDemandWaits(t *testing.T) {
	const what = "§9, §15 property 26"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.Fetches = 2 })
		blocks := layerTestMakeAll(t, s, seal.KindData, 4, 100)
		a, b, c, p := blocks[0], blocks[1], blocks[2], blocks[3]
		gateA, gateB, gateC, gateP := h.hold(a), h.hold(b), h.hold(c), h.hold(p)
		callA, callB := h.goFetch(h.ctx, a.ref), h.goFetch(h.ctx, b.ref)
		h.entered(gateA, what)
		h.entered(gateB, what)
		h.prefetch(what, h.ctx, p.ref, true)
		callC := h.goFetch(h.ctx, c.ref)
		h.untilFetches(what+": both wait", func(c poolCounts) bool { return c.WaitingDemand == 1 && c.WaitingPrefetch == 1 })

		gateA.open()
		h.within(callA.done, what)
		h.wantBlock(what, callA.data, callA.err, a)
		h.entered(gateC, what+", the third Fetch starts")
		if got := h.fetches(); got.WaitingPrefetch != 1 {
			t.Errorf("ADR 0063 %s: %d prefetches wait after demand took the slot, want 1", what, got.WaitingPrefetch)
		}
		h.wantNoCallFor(what, p.ref)

		gateB.open()
		h.within(callB.done, what)
		h.wantBlock(what, callB.data, callB.err, b)
		h.entered(gateP, what+", the prefetch starts when no demand waits")
		gateC.open()
		h.within(callC.done, what)
		h.wantBlock(what, callC.data, callC.err, c)
	})
}

// L16, property 27.
func TestLayerDemandPromotesAPrefetch(t *testing.T) {
	const what = "§9, §15 property 27"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		blocks := layerTestMakeAll(t, s, seal.KindData, 3, 100)
		start := func(t *testing.T, fetches int) (*layerTest, []*layerTestGate) {
			t.Helper()
			h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.Fetches = fetches })
			var gates []*layerTestGate
			for i, b := range blocks {
				gates = append(gates, h.hold(b))
				h.prefetch(what, h.ctx, b.ref, true)
				if i < fetches/2 {
					h.entered(gates[i], what)
				}
			}
			return h, gates
		}
		t.Run("waiting", func(t *testing.T) {
			h, gates := start(t, 2)
			call := h.goFetch(h.ctx, blocks[2].ref)
			h.entered(gates[2], what+", it overtakes the other prefetch")
			h.wantNoCallFor(what, blocks[1].ref)
			gates[2].open()
			h.within(call.done, what)
			h.wantBlock(what, call.data, call.err, blocks[2])
		})
		t.Run("running", func(t *testing.T) {
			h, gates := start(t, 4)
			h.wantNoCallFor(what, blocks[2].ref)
			call := h.goFetch(h.ctx, blocks[0].ref)
			h.entered(gates[2], what+", the promotion frees a share")
			gates[0].open()
			h.within(call.done, what)
			h.wantBlock(what, call.data, call.err, blocks[0])
			if got := h.calls.count(); got != 3 {
				t.Errorf("ADR 0063 %s: the store got %d calls, want 3, so no second GET", what, got)
			}
		})
	})
}

// L17, property 28.
func TestLayerOneWaiterThatCancelsLeavesTheOthers(t *testing.T) {
	const what = "§9, §15 property 28"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, starterLeaves := range []bool{false, true} {
			t.Run(fmt.Sprintf("starterLeaves=%v", starterLeaves), func(t *testing.T) {
				h := layerTestNew(t, s, nil)
				b := layerTestMake(t, s, seal.KindData, 1, 100)
				g := h.hold(b)
				ctx, cancel := context.WithCancel(h.ctx)
				defer cancel()
				contexts := []context.Context{h.ctx, ctx}
				if starterLeaves {
					contexts = []context.Context{ctx, h.ctx}
				}
				starter := h.goFetch(contexts[0], b.ref)
				getCtx := h.entered(g, what)
				joiner := h.goFetch(contexts[1], b.ref)
				h.untilFetches(what+": 2 waiters", func(c poolCounts) bool { return c.Waiters == 2 })
				leaves, stays := joiner, starter
				if starterLeaves {
					leaves, stays = starter, joiner
				}

				cancel()
				h.within(leaves.done, what+": the waiter returns while the GET is held")
				h.wantBare(what, leaves.data, leaves.err, context.Canceled)
				if err := getCtx.Err(); err != nil {
					t.Errorf("ADR 0063 %s: the ctx of the GET has ended with %v while a waiter is left", what, err)
				}
				g.open()
				h.within(stays.done, what)
				h.wantBlock(what, stays.data, stays.err, b)
				h.wantCalls(what, 0, b.ref, layerTestGet)
			})
		}
	})
}

// L17, property 29.
func TestLayerANewcomerGetsTheBlockAfterAllCancelled(t *testing.T) {
	const what = "§9, §15 property 29"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, nil)
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		dead := h.holdFirmly(b)
		ctx, cancel := context.WithCancel(h.ctx)
		defer cancel()
		calls := []*layerTestFetch{h.goFetch(ctx, b.ref)}
		getCtx := h.entered(dead, what)
		calls = append(calls, h.goFetch(ctx, b.ref))
		h.untilFetches(what+": 2 waiters", func(c poolCounts) bool { return c.Waiters == 2 })

		cancel()
		for _, call := range calls {
			h.within(call.done, what+": each waiter returns while the GET is held")
			h.wantBare(what, call.data, call.err, context.Canceled)
		}
		h.within(getCtx.Done(), what+": the ctx of the GET ends")

		h.store.serve(b)
		h.fetchBlock(what+", the newcomer", b)
		h.wantCalls(what, 0, b.ref, layerTestGet, layerTestGet)
	})
}

// L18, property 31.
func TestLayerWalksThatHoldBlocksAllEnd(t *testing.T) {
	const what = "§9, §15 property 31"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, func(_ *layerTest, o *Options) {
			o.Fetches, o.FetchBytes = 1, 2*layerTestMaxBody(s, seal.KindIndirect)
		})
		blocks := layerTestMakeAll(t, s, seal.KindIndirect, 24, 100)
		h.store.serve(blocks...)
		walks := make([]func(), 8)
		for i := range walks {
			walks[i] = func() {
				path := blocks[3*i : 3*i+3]
				var kept [][]byte
				for _, b := range path {
					data, err := h.l.Fetch(h.ctx, b.ref)
					if err != nil {
						t.Errorf("ADR 0063 %s: walk %d gets the error %v", what, i, err)
						return
					}
					kept = append(kept, data)
				}
				for j, b := range path {
					h.wantBlock(what, kept[j], nil, b)
				}
			}
		}
		h.all(what+": all walks end", walks...)
	})
}

// L18, property 32.
func TestLayerABlockAboveFetchBytesIsFetched(t *testing.T) {
	const what = "§9, §15 property 32"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.FetchBytes = 1 })
		for _, k := range allKinds {
			b := layerTestMake(t, s, k.kind, 1, 100)
			h.store.serve(b)
			h.fetchBlock(what, b)
		}
	})
}

// L18, property 32, alone.
func TestLayerABlockAboveFetchBytesIsFetchedAlone(t *testing.T) {
	const what = "§9, §15 property 32, alone"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		// With a max-chunk of 4096, a data block needs less memory than a dirent block.
		data := layerTestMakeAll(t, s, seal.KindData, 2, 100)
		dirent := layerTestMake(t, s, seal.KindDirent, 1, 100)
		whole := 2 * s.MaxBody(seal.KindDirent)
		for _, c := range []struct {
			name          string
			fetchBytes    int64
			first, second layerTestBlock
		}{
			{"both are above", 1, data[0], data[1]},
			{"the larger one needs all, and a small one runs", whole, data[0], dirent},
			{"the larger one needs more than all, and a small one runs", whole - 1, data[0], dirent},
			{"the larger one needs more than all, and runs", whole - 1, dirent, data[0]},
		} {
			t.Run(c.name, func(t *testing.T) {
				h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.Fetches, o.FetchBytes = 4, c.fetchBytes })
				firstGate, secondGate := h.hold(c.first), h.hold(c.second)
				first := h.goFetch(h.ctx, c.first.ref)
				h.entered(firstGate, what)
				second := h.goFetch(h.ctx, c.second.ref)
				h.untilFetches(what+": the second block waits", func(c poolCounts) bool { return c.WaitingDemand == 1 })
				want := poolCounts{Running: 1, Bytes: 2 * s.MaxBody(c.first.ref.Kind), WaitingDemand: 1, Waiters: 2}
				if got := h.fetches(); got != want {
					t.Errorf("ADR 0063 %s: the counts are %+v, want %+v", what, got, want)
				}
				h.wantNoCallFor(what, c.second.ref)

				firstGate.open()
				h.within(first.done, what+": the first Fetch returns")
				h.wantBlock(what, first.data, first.err, c.first)
				h.entered(secondGate, what+", the second starts when the first has ended")
				secondGate.open()
				h.within(second.done, what+": the second Fetch returns")
				h.wantBlock(what, second.data, second.err, c.second)
				if _, most := h.store.atOnce(); most != 1 {
					t.Errorf("ADR 0063 %s: up to %d GETs ran at once, want 1", what, most)
				}
			})
		}
	})
}

// L19.
func TestLayerAFlightThatPanicsHangsNobody(t *testing.T) {
	const what = "§2, §9, §10, §15 property 34"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindIndirect, 1, 100)
		for _, c := range []struct {
			name     string
			end      func()
			fromTier bool
			calls    []string
		}{
			{"Open panics", schedTestEndByPanic, false, []string{layerTestTierGet, layerTestGet}},
			{"Open calls Goexit", schedTestEndByGoexit, false, []string{layerTestTierGet, layerTestGet}},
			{"Tier.Get panics", schedTestEndByPanic, true, []string{layerTestTierGet}},
		} {
			t.Run(c.name, func(t *testing.T) {
				var armed atomic.Bool
				armed.Store(!c.fromTier)
				sealer := &layerTestSealer{Sealer: s, open: func(k seal.Kind, name seal.Name, body []byte) ([]byte, error) {
					if armed.CompareAndSwap(true, false) {
						c.end()
					}
					return s.Open(k, name, body)
				}}
				h := layerTestNew(t, sealer, func(h *layerTest, o *Options) { o.Fetches, o.Tier = 1, h.tier })
				h.panics = true
				g := h.gate(false)
				if c.fromTier {
					h.store.serve(b)
					h.tier.set(b.ref, layerTestReply{gate: g, end: c.end})
				} else {
					h.store.set(b.ref.Key(), layerTestReply{body: b.body, gate: g})
				}

				calls := h.joined(what, b.ref, g, 2)
				g.open()
				for _, call := range calls {
					h.within(call.done, what+": each waiter returns")
				}
				if got := h.fetches(); got != (poolCounts{}) {
					t.Errorf("ADR 0063 %s: when the waiters have returned, the counts are %+v, want 0", what, got)
				}
				for _, call := range calls {
					h.wantError(what, b.ref, call.data, call.err, errFetchPanicked, ErrFault)
				}
				h.wantCalls(what, 0, b.ref, c.calls...)
				h.wantState(what+", no event", b.ref, blockUnknown)
				h.wantNotCached(what, b.ref)

				records := h.records()
				if len(records) != 1 || records[0].message != layerTestMsgPanicked {
					t.Errorf("ADR 0063 %s: the log has the records %d, want one %q", what, len(records), layerTestMsgPanicked)
				}
				for _, record := range records {
					if strings.Contains(record.text, schedTestSecret) {
						t.Errorf("ADR 0063 %s: the record %q holds the value of the panic", what, record.message)
					}
				}

				h.tier.remove(b.ref)
				h.store.serve(b)
				h.fetchBlock(what+", the next Fetch works", b)
			})
		}
	})
}

// L20, a hit.
func TestLayerATierHitIsNoEvidence(t *testing.T) {
	const what = "§4, §10, §15 property 41"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range allKinds {
			t.Run(k.name, func(t *testing.T) {
				h := layerTestNew(t, s, layerTestWithTier)
				b := layerTestMake(t, s, k.kind, 1, 100)
				h.store.serve(b)
				h.tier.set(b.ref, layerTestReply{body: b.body})
				h.fetchBlock(what, b)
				get := h.wantCalls(what, 0, b.ref, layerTestTierGet)[0]
				if want := layerTestMaxBody(s, k.kind); get.limit != want {
					t.Errorf("ADR 0063 §10: Tier.Get got max %d, want the MaxBody of the kind, %d", get.limit, want)
				}
				h.wantState(what, b.ref, blockUnknown)
				h.wantRecords(what)
				h.fetchBlock(what, b)
				h.wantCalls(what+", the second Fetch is a hit in memory", 0, b.ref, layerTestTierGet)
			})
		}
	})
}

// L20, a miss.
func TestLayerOffersTheTierTheStoredBody(t *testing.T) {
	const what = "§4, §10, §15 property 43"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, spare := range []bool{false, true} {
			t.Run(fmt.Sprintf("spare=%v", spare), func(t *testing.T) {
				h := layerTestNew(t, s, layerTestWithTier)
				b := layerTestMake(t, s, seal.KindDirent, 1, 100)
				h.store.set(b.ref.Key(), layerTestReply{body: b.body, spare: spare})
				h.fetchBlock(what, b)
				h.wantState(what, b.ref, blockKnown)

				calls := h.wantCalls(what, 0, b.ref, layerTestTierGet, layerTestGet, layerTestTierPut)
				got, offered := calls[1].body, calls[2].body
				if !bytes.Equal(offered, b.body) {
					t.Fatalf("ADR 0063 %s: the tier is offered %d bytes that are not the %d bytes of the stored body", what, len(offered), len(b.body))
				}
				if &offered[0] != &got[0] {
					t.Errorf("ADR 0063 §10: the tier is offered another array than the one that Objects.Get returned")
				}
				if s.Config().Encrypted && bytes.Contains(offered, b.plain) {
					t.Errorf("ADR 0063 %s: the tier is offered plaintext", what)
				}

				layerTestOverwrite(offered)
				h.fetchBlock(what+", the offered slice was changed", b)
				h.wantCalls(what, 3, b.ref)
			})
		}
	})
}

// L20, a failure.
func TestLayerOffersNothingAfterAFailure(t *testing.T) {
	const what = "§4, §10, the layer offers a verified body only"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindDirent, 1, 100)
		for name, reply := range map[string]layerTestReply{
			"missing":         {err: layerTestNotFound()},
			"damaged":         {body: layerTestFlip(b.body, 0)},
			"the store fails": {err: errors.New("the store answers 503")},
		} {
			t.Run(name, func(t *testing.T) {
				h := layerTestNew(t, s, layerTestWithTier)
				h.store.set(b.ref.Key(), reply)
				if data, err := h.fetch(what, b.ref); err == nil || data != nil {
					t.Errorf("ADR 0063 %s: Fetch returned %d bytes and the error %v, want an error", what, len(data), err)
				}
				h.wantCalls(what, 0, b.ref, layerTestTierGet, layerTestGet)
			})
		}
	})
}

// L21.
func TestLayerABadTierDoesNoHarm(t *testing.T) {
	const what = "§4, §10, §15 property 42"
	refused := errors.New("the store answers 503")
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, layerTestLimit(seal.KindData))
		for _, c := range []struct {
			name string
			body []byte
		}{
			{"a changed byte", layerTestFlip(b.body, len(b.body)/2)},
			{"cut", b.body[:len(b.body)-1]},
			{"empty", nil},
			{"one byte over the limit", layerTestLonger(b.body)},
		} {
			t.Run(c.name+"/the store has it", func(t *testing.T) {
				h := layerTestNew(t, s, layerTestWithTier)
				h.tier.set(b.ref, layerTestReply{body: c.body})
				h.store.serve(b)
				h.fetchBlock(what, b)
				h.wantCalls(what, 0, b.ref, layerTestTierGet, layerTestDrop, layerTestGet, layerTestTierPut)
				h.wantRecords(what, layerTestLogged(layerTestMsgBadTier, b.ref))
				h.wantState(what, b.ref, blockKnown)
			})
			t.Run(c.name+"/the store fails", func(t *testing.T) {
				h := layerTestNew(t, s, layerTestWithTier)
				h.tier.set(b.ref, layerTestReply{body: c.body})
				h.store.set(b.ref.Key(), layerTestReply{err: refused})
				data, err := h.fetch(what, b.ref)
				h.wantError(what, b.ref, data, err, refused)
				h.wantCalls(what, 0, b.ref, layerTestTierGet, layerTestDrop, layerTestGet)
				h.wantRecords(what, layerTestLogged(layerTestMsgBadTier, b.ref))
				h.wantState(what+", a bad tier fires no event", b.ref, blockUnknown)
				h.wantNotCached(what, b.ref)
			})
		}
	})
}

// abandon starts a Fetch of r that is held at g, and leaves its flight without a waiter: by
// the end of the caller's ctx, or by Close. Then it opens g and waits for the end.
func (h *layerTest) abandon(what string, r Ref, g *layerTestGate, byClose bool) {
	h.t.Helper()
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	call := h.goFetch(ctx, r)
	heldCtx := h.entered(g, what)
	if !byClose {
		cancel()
		h.within(call.done, what+": Fetch returns while the call is held")
		h.wantBare(what, call.data, call.err, context.Canceled)
		h.within(heldCtx.Done(), what+": the ctx of the flight ends")
		g.open()
		h.idle(what)
		return
	}
	closed := schedTestDone(h.l.Close)
	h.within(call.done, what+": Fetch returns while the call is held")
	h.wantError(what, r, call.data, call.err, ErrClosed)
	h.within(heldCtx.Done(), what+": the ctx of the flight ends")
	g.open()
	h.within(closed, "§12: Close returns")
}

// L24, before the GET.
func TestLayerAFlightAbandonedBeforeItsGetMakesNone(t *testing.T) {
	const what = "§4, step 4, §15 property 51"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		for _, byClose := range []bool{false, true} {
			t.Run(fmt.Sprintf("the tier has nothing/byClose=%v", byClose), func(t *testing.T) {
				h := layerTestNew(t, s, layerTestWithTier)
				h.store.serve(b)
				g := h.gate(true)
				h.tier.set(b.ref, layerTestReply{miss: true, gate: g})
				h.abandon(what, b.ref, g, byClose)
				h.wantCalls(what, 0, b.ref, layerTestTierGet)
				h.wantRecords(what)
				h.wantState(what, b.ref, blockUnknown)
			})
			t.Run(fmt.Sprintf("the tier is damaged/byClose=%v", byClose), func(t *testing.T) {
				h := layerTestNew(t, s, layerTestWithTier)
				h.store.serve(b)
				g := h.gate(true)
				h.tier.set(b.ref, layerTestReply{body: layerTestFlip(b.body, 0), gate: g})
				h.abandon(what, b.ref, g, byClose)
				h.wantCalls(what, 0, b.ref, layerTestTierGet, layerTestDrop)
				h.wantRecords(what, layerTestLogged(layerTestMsgBadTier, b.ref))
				h.wantState(what, b.ref, blockUnknown)
			})
		}
	})
}

// L24, during the GET.
func TestLayerAnAbandonedGetStillCounts(t *testing.T) {
	const what = "§4, after step 4, §15 property 51"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, layerTestLimit(seal.KindData))
		for _, c := range []struct {
			name   string
			reply  layerTestReply
			state  blockState
			record string
		}{
			{"good", layerTestReply{body: b.body}, blockKnown, ""},
			{"damaged", layerTestReply{body: layerTestFlip(b.body, 0)}, blockSuspect, layerTestMsgDamaged},
			{"too long", layerTestReply{body: layerTestLonger(b.body)}, blockSuspect, layerTestMsgDamaged},
			{"missing", layerTestReply{err: layerTestNotFound()}, blockSuspect, layerTestMsgMissing},
			{"cancelled", layerTestReply{ctxErr: true}, blockUnknown, ""},
		} {
			for _, byClose := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/byClose=%v", c.name, byClose), func(t *testing.T) {
					h := layerTestNew(t, s, layerTestWithTier)
					g := h.gate(true)
					reply := c.reply
					reply.gate = g
					h.store.set(b.ref.Key(), reply)
					h.abandon(what, b.ref, g, byClose)

					h.wantState(what, b.ref, c.state)
					if c.state == blockKnown {
						h.wantCalls(what, 0, b.ref, layerTestTierGet, layerTestGet, layerTestTierPut)
						h.wantCached(what, b)
					} else {
						h.wantCalls(what, 0, b.ref, layerTestTierGet, layerTestGet)
						h.wantNotCached(what, b.ref)
					}
					switch {
					case c.record == "":
						h.wantRecords(what)
					case c.name == "too long":
						h.wantRecords(what, layerTestLoggedTooLong(s, b.ref))
					default:
						h.wantRecords(what, layerTestLogged(c.record, b.ref))
					}
				})
			}
		}
	})
}

// L25. Each case runs with a log that works too, so the two results are the same.
func TestLayerALogThatPanicsChangesNothing(t *testing.T) {
	const what = "§10, §15 property 52"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		blocks := layerTestMakeAll(t, s, seal.KindData, 3, 100)
		b := blocks[0]
		for _, panics := range []bool{false, true} {
			start := func(t *testing.T, change func(h *layerTest, o *Options)) *layerTest {
				t.Helper()
				h := layerTestNew(t, s, change)
				h.log.panics = panics
				return h
			}
			t.Run(fmt.Sprintf("missing/panics=%v", panics), func(t *testing.T) {
				h := start(t, nil)
				data, err := h.fetch(what, b.ref)
				h.wantError(what, b.ref, data, err, ErrMissing, store.ErrNotFound)
				h.wantState(what, b.ref, blockSuspect)
				h.wantRecords(what, layerTestLogged(layerTestMsgMissing, b.ref))
			})
			t.Run(fmt.Sprintf("damaged/panics=%v", panics), func(t *testing.T) {
				h := start(t, nil)
				h.store.set(b.ref.Key(), layerTestReply{body: layerTestFlip(b.body, 0)})
				h.wantDamaged(what, b.ref)
				h.wantRecords(what, layerTestLogged(layerTestMsgDamaged, b.ref))
			})
			t.Run(fmt.Sprintf("bad tier/panics=%v", panics), func(t *testing.T) {
				h := start(t, layerTestWithTier)
				h.tier.set(b.ref, layerTestReply{body: layerTestFlip(b.body, 0)})
				h.store.serve(b)
				h.fetchBlock(what, b)
				h.wantCalls(what, 0, b.ref, layerTestTierGet, layerTestDrop, layerTestGet, layerTestTierPut)
				h.wantState(what, b.ref, blockKnown)
				h.wantRecords(what, layerTestLogged(layerTestMsgBadTier, b.ref))
			})
			t.Run(fmt.Sprintf("overflow/panics=%v", panics), func(t *testing.T) {
				h := start(t, func(_ *layerTest, o *Options) { o.SuspectEntries = 1 })
				for _, b := range blocks[:2] {
					h.store.set(b.ref.Key(), layerTestReply{body: layerTestFlip(b.body, 0)})
					h.wantDamaged(what, b.ref)
				}
				h.wantRecords(what,
					layerTestLogged(layerTestMsgDamaged, blocks[0].ref),
					layerTestLogged(layerTestMsgDamaged, blocks[1].ref),
					layerTestLogged(layerTestMsgOverflow, Ref{}),
				)
				h.store.serve(blocks[2])
				h.fetchBlock(what, blocks[2])
				h.wantState(what+", after an overflow", blocks[2].ref, blockSuspect)
			})
		}
	})
}

// L26.
func TestLayerStopPrefetch(t *testing.T) {
	const what = "§12, §15 property 45"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.Fetches = 6 })
		blocks := layerTestMakeAll(t, s, seal.KindData, 5, 100)
		var gates []*layerTestGate
		var contexts []context.Context
		for i, b := range blocks[:3] {
			gates = append(gates, h.holdFirmly(b))
			h.prefetch(what, h.ctx, b.ref, true)
			contexts = append(contexts, h.entered(gates[i], what))
		}

		stays := h.goFetch(h.ctx, blocks[1].ref)
		h.untilFetches(what+": a Fetch joined the second", func(c poolCounts) bool { return c.Waiters == 1 })
		ctx, cancel := context.WithCancel(h.ctx)
		defer cancel()
		leaves := h.goFetch(ctx, blocks[2].ref)
		h.untilFetches(what+": a Fetch joined the third", func(c poolCounts) bool { return c.Waiters == 2 })
		cancel()
		h.within(leaves.done, what)
		h.wantBare(what, leaves.data, leaves.err, context.Canceled)
		if err := contexts[2].Err(); err != nil {
			t.Errorf("ADR 0063 §9: the third GET has ended with %v while its prefetch wants it", err)
		}

		h.within(schedTestDone(h.l.StopPrefetch), what+": StopPrefetch returns while the GETs are held")
		h.within(contexts[0].Done(), what+": the ctx of the first GET ends")
		h.within(contexts[2].Done(), what+": the ctx of the third GET ends")
		if err := contexts[1].Err(); err != nil {
			t.Errorf("ADR 0063 %s: the second GET has ended with %v, and a Fetch wants it", what, err)
		}
		gates[1].open()
		h.within(stays.done, what)
		h.wantBlock(what, stays.data, stays.err, blocks[1])

		h.store.serve(blocks[3], blocks[4])
		h.fetchBlock(what+", Fetch still works", blocks[3])
		h.prefetch(what, h.ctx, blocks[4].ref, false)
		h.prefetch(what+", also to join a flight", h.ctx, blocks[0].ref, false)
		gates[0].open()
		gates[2].open()
		h.idle(what)
		h.wantNoCallFor(what, blocks[4].ref)
	})
}

// L27.
func TestLayerClose(t *testing.T) {
	const what = "§12, §15 property 46"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		goroutines := runtime.NumGoroutine()
		h := layerTestNew(t, s, func(h *layerTest, o *Options) { o.Fetches, o.Tier = 1, h.tier })
		blocks := layerTestMakeAll(t, s, seal.KindData, 3, 100)
		held, waits, fresh := blocks[0], blocks[1], blocks[2]
		h.store.serve(waits, fresh)
		g := h.holdFirmly(held)

		calls := h.joined(what, held.ref, g, 2)
		waiter := h.goFetch(h.ctx, waits.ref)
		h.untilFetches(what+": the second block waits", func(c poolCounts) bool { return c.WaitingDemand == 1 })

		var released, early atomic.Bool
		closeOnce := func() {
			h.l.Close()
			if !released.Load() {
				early.Store(true)
			}
		}
		bothClosed := schedTestDone(func() { schedTestAtOnce(closeOnce, closeOnce) })
		for _, call := range calls {
			h.within(call.done, what+": each waiter returns while the GET is held")
			h.wantError(what, held.ref, call.data, call.err, ErrClosed)
		}
		h.within(waiter.done, what+": the Fetch that waited returns while the GET is held")
		h.wantError(what, waits.ref, waiter.data, waiter.err, ErrClosed)

		released.Store(true)
		g.open()
		h.within(bothClosed, what+": both calls of Close return")
		if early.Load() {
			t.Errorf("ADR 0063 %s: Close returned while the GET was held", what)
		}
		if got := h.fetches(); got != (poolCounts{}) {
			t.Errorf("ADR 0063 %s: after Close the counts are %+v, want 0", what, got)
		}
		h.wantCalls(what, 0, held.ref, layerTestTierGet, layerTestGet, layerTestTierPut)

		for _, b := range blocks {
			data, err := h.fetch(what, b.ref)
			h.wantError(what+", after Close", b.ref, data, err, ErrClosed)
			h.prefetch(what+", after Close", h.ctx, b.ref, false)
		}
		if got, err := h.l.Name(fresh.ref.Kind, fresh.plain); err != nil || got != fresh.ref {
			t.Errorf("ADR 0063 §12: Name after Close = %+v, %v, want %+v", got, err, fresh.ref)
		}
		h.until(what+": no goroutine is left", func() bool { return runtime.NumGoroutine() <= goroutines })
		h.wantCalls(what+", no call follows Close", 3, held.ref)
	})
}

// layerTestTarget is one block of the stress test, and the error that a Fetch of it gives.
type layerTestTarget struct {
	layerTestBlock

	want error // nil for a block that is good in the store
}

// L28.
func TestLayerStress(t *testing.T) {
	const (
		what    = "§4, §9, §12, §15 properties 23 to 32, 45 and 46"
		fetches = 4
		workers = 12
		steps   = 300
	)
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, func(h *layerTest, o *Options) {
			// The cache holds few of the blocks, so most are fetched many times.
			o.CacheBytes, o.Fetches, o.Tier = 5*(100+256), fetches, h.tier
		})
		h.store.yields = 20
		h.tier.keeps = true

		var targets []layerTestTarget
		for _, k := range allKinds {
			blocks := layerTestMakeAll(t, s, k.kind, 6, 100)
			h.store.serve(blocks[:4]...)
			h.tier.set(blocks[2].ref, layerTestReply{body: blocks[2].body})
			h.tier.set(blocks[3].ref, layerTestReply{body: layerTestFlip(blocks[3].body, 0)})
			h.store.set(blocks[4].ref.Key(), layerTestReply{body: layerTestFlip(blocks[4].body, 0)})
			for i, b := range blocks {
				want := []error{nil, nil, nil, nil, ErrDamaged, ErrMissing}[i]
				targets = append(targets, layerTestTarget{b, want})
			}
		}

		var progress atomic.Int64
		var stopped, closing atomic.Bool
		check := func(ctx context.Context, target layerTestTarget, data []byte, err error) {
			switch {
			case err == nil:
				if target.want != nil {
					t.Errorf("ADR 0063 %s: Fetch of %s returned %d bytes, want %v", what, target.ref.Key(), len(data), target.want)
					return
				}
				h.wantBlock(what, data, nil, target.layerTestBlock)
			case err == ctx.Err():
				h.wantBare(what, data, err, context.Canceled)
			case errors.Is(err, ErrClosed):
				h.wantError(what, target.ref, data, err, ErrClosed)
				if !closing.Load() {
					t.Errorf("ADR 0063 %s: Fetch gives ErrClosed before Close", what)
				}
			case target.want == ErrDamaged:
				h.wantError(what, target.ref, data, err, ErrDamaged, seal.ErrCorrupt)
			case target.want == ErrMissing:
				h.wantError(what, target.ref, data, err, ErrMissing, store.ErrNotFound)
			default:
				t.Errorf("ADR 0063 %s: Fetch of the good block %s gives the error %v", what, target.ref.Key(), err)
			}
		}
		step := func() {
			target := targets[rand.Intn(len(targets))]
			ctx, cancel := context.WithCancel(h.ctx)
			defer cancel()
			if rand.Intn(2) == 0 {
				pauses := rand.Intn(100)
				cancelled := schedTestDone(func() {
					for range pauses {
						runtime.Gosched()
					}
					cancel()
				})
				defer func() { <-cancelled }()
			}
			if rand.Intn(4) == 0 {
				wasStopped := stopped.Load()
				if h.l.Prefetch(ctx, target.ref) && wasStopped {
					t.Errorf("ADR 0063 §12: Prefetch gives true after StopPrefetch")
				}
				for range rand.Intn(20) {
					runtime.Gosched()
				}
				return
			}
			data, err := h.l.Fetch(ctx, target.ref)
			check(ctx, target, data, err)
		}
		all := make([]func(), workers)
		for i := range all {
			all[i] = func() {
				for range steps {
					step()
					progress.Add(1)
				}
			}
		}
		h.pending.Add(1)
		workersDone := schedTestDone(func() {
			defer h.pending.Done()
			schedTestAtOnce(all...)
		})
		h.until(what+": half of the steps", func() bool { return progress.Load() >= workers*steps/2 })
		h.within(schedTestDone(h.l.StopPrefetch), what+": StopPrefetch returns")
		stopped.Store(true)
		h.until(what+": three quarters of the steps", func() bool { return progress.Load() >= workers*steps*3/4 })
		closing.Store(true)
		h.within(schedTestDone(h.l.Close), what+": Close returns")
		after := h.calls.count()
		if got, uploads := h.l.scheduler.counts(); got != (poolCounts{}) || uploads != (poolCounts{}) {
			t.Errorf("ADR 0063 %s: after Close the counts are %+v and %+v, want 0", what, got, uploads)
		}
		running, most := h.store.atOnce()
		if running != 0 || most > fetches {
			t.Errorf("ADR 0063 %s: after Close %d GETs run, and up to %d ran at once, want 0 and at most %d", what, running, most, fetches)
		}
		h.within(workersDone, what+": every call returns")
		if got := h.calls.count(); got != after {
			t.Errorf("ADR 0063 §12: the fakes got %d calls after Close had returned", got-after)
		}

		for _, target := range targets {
			got := h.l.knowledge.lookup(target.ref)
			if target.want == nil && got == blockSuspect {
				t.Errorf("ADR 0063 §7: the good block %s is Suspect", target.ref.Key())
			}
			if target.want != nil && got == blockKnown {
				t.Errorf("ADR 0063 §7: the block %s is Known, and a Fetch of it gives %v", target.ref.Key(), target.want)
			}
		}
		for _, record := range h.records() {
			switch record.message {
			case layerTestMsgDamaged, layerTestMsgMissing, layerTestMsgBadTier:
			default:
				t.Errorf("ADR 0063 §10: the log has the record %q", record.message)
			}
		}
	})
}
