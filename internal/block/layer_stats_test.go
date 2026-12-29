package block

// Clean-room tests of the counters. They are written from ADR 0063 §2, §4, §8, §10, §12, §15,
// §16 and §21, without reading the code.
//
// Of the properties of ADR 0063 §15, this file covers 44, whole. The other tests of Store
// compare counts too.

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"strata/internal/seal"
	"strata/internal/store"
)

// The length of each plaintext of the script, and what the cache charges for it.
const (
	statsTestLen    = 100
	statsTestCharge = statsTestLen + testOverhead
)

// runScript makes each count of the prefix of k but PrefetchRefused rise, each by another
// number, and returns a block that is cached. Its blocks are those from number first on. It
// needs a tier, and HEAD on for k.
//
// What it leaves: 27 blocks that are Known, 9 that are Suspect, and 33 that are cached.
func (h *layerTest) runScript(what string, k seal.Kind, first int) layerTestBlock {
	h.t.Helper()
	refused := errors.New("the store answers 503")
	number := first
	next := func() layerTestBlock {
		number++
		return layerTestMake(h.t, h.s, k, number, statsTestLen)
	}

	// 1 upload, and 10 skips of a Known block.
	stored := next()
	for range 11 {
		h.uploadBlock(what, stored)
	}
	// 11 skips by HEAD.
	found := next()
	h.store.serve(found)
	for range 11 {
		h.uploadBlock(what, found)
	}
	// 1 HEAD that finds an object of another length.
	longer := next()
	h.store.serve(longer)
	h.store.setHead(longer.ref, layerTestAnswer{longer: 1})
	h.uploadBlock(what, longer)
	// 1 PUT that fails.
	failing := next()
	h.store.setPut(failing.ref, layerTestAnswer{err: refused})
	h.wantStoreError(what, failing.ref, h.result(what, h.goUpload(h.ctx, failing.ref, failing.plain)), refused)
	// 12 uploads without a HEAD.
	for range 12 {
		suspect := next()
		h.startIn(suspect.ref, blockSuspect)
		h.uploadBlock(what, suspect)
	}
	// 1 upload that 2 calls join.
	shared := next()
	g := h.holdPut(shared.ref, true, layerTestAnswer{})
	uploads := []*layerTestUpload{h.goUpload(h.ctx, shared.ref, shared.plain)}
	h.entered(g, what)
	for range 2 {
		uploads = append(uploads, h.goJoin(h.ctx, what, shared.ref, shared.plain))
	}
	g.open()
	for _, u := range uploads {
		h.wantStored(what, u)
	}

	// 1 fetch that 8 calls join, 9 hits of its block, and 3 other fetches.
	cached := next()
	g = h.hold(cached)
	fetches := h.joined(what, cached.ref, g, 9)
	g.open()
	for _, call := range fetches {
		h.within(call.done, what+": each Fetch returns")
		h.wantBlock(what, call.data, call.err, cached)
	}
	for range 9 {
		h.fetchBlock(what, cached)
	}
	for range 3 {
		b := next()
		h.store.serve(b)
		h.fetchBlock(what, b)
	}
	// 6 hits of the tier, and 7 bodies of the tier that are damaged.
	for range 6 {
		b := next()
		h.tier.set(b.ref, layerTestReply{body: b.body})
		h.fetchBlock(what, b)
	}
	for range 7 {
		b := next()
		h.tier.set(b.ref, layerTestReply{body: layerTestFlip(b.body, 0)})
		h.store.serve(b)
		h.fetchBlock(what, b)
	}
	// 5 blocks that are missing, 4 that are damaged, and 3 failures of the store.
	for range 5 {
		b := next()
		data, err := h.fetch(what, b.ref)
		h.wantError(what, b.ref, data, err, ErrMissing, store.ErrNotFound)
	}
	for range 4 {
		b := next()
		h.store.set(b.ref.Key(), layerTestReply{body: layerTestFlip(b.body, 0)})
		data, err := h.fetch(what, b.ref)
		h.wantError(what, b.ref, data, err, ErrDamaged, seal.ErrCorrupt)
	}
	down := next()
	h.store.set(down.ref.Key(), layerTestReply{err: refused})
	for range 3 {
		data, err := h.fetch(what, down.ref)
		h.wantError(what, down.ref, data, err, refused)
	}
	// 1 prefetch that 12 others join.
	ahead := next()
	g = h.hold(ahead)
	h.prefetch(what, h.ctx, ahead.ref, true)
	h.entered(g, what)
	for range 12 {
		h.prefetch(what, h.ctx, ahead.ref, true)
	}
	g.open()
	h.idle(what)
	return cached
}

// layerTestSeen is what the fake store saw under one prefix.
type layerTestSeen struct {
	gets, getBytes, heads, headsFound, puts, putBytes int64
}

// seen returns what the fake store saw under each prefix.
func (h *layerTest) seen() (data, meta layerTestSeen) {
	for _, call := range h.calls.since(0) {
		seen := &meta
		if strings.HasPrefix(call.key, "b/") {
			seen = &data
		}
		switch call.method {
		case layerTestGet:
			seen.gets++
			if call.ok {
				seen.getBytes += int64(len(call.body))
			}
		case layerTestHead:
			seen.heads++
			if call.ok {
				seen.headsFound++
			}
		case layerTestPut:
			seen.puts++
			if call.ok {
				seen.putBytes += int64(len(call.body))
			}
		}
	}
	return data, meta
}

// T22. The script runs once for data and twice for dirent, so each count of m/ is twice that
// of b/. Within a prefix, no two counts are equal. So a count that is missing, or that is taken
// for another, changes the result.
func TestStatsOfAScript(t *testing.T) {
	const what = "§10, §15 property 44"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, func(h *layerTest, o *Options) {
			o.HeadData, o.HeadMeta, o.Tier = true, true, h.tier
			// Exactly the Suspect blocks of three scripts.
			o.SuspectEntries = 27
		})
		if got := h.l.Stats(); got != (Stats{}) {
			t.Errorf("ADR 0063 %s: Stats of a new layer is %+v, want 0", what, got)
		}
		data := h.runScript(what, seal.KindData, 1000)
		meta := h.runScript(what, seal.KindDirent, 2000)
		h.runScript(what, seal.KindDirent, 3000)

		// Once prefetch has stopped, a cached block is refused too.
		h.l.StopPrefetch()
		for range 14 {
			h.prefetch(what, h.ctx, data.ref, false)
		}
		for range 28 {
			h.prefetch(what, h.ctx, meta.ref, false)
		}
		// Three failures for which there is no room. No counter of a prefix sees them.
		for _, r := range testRefs(seal.KindData, 5000, 3) {
			mustFire(t, h.l.knowledge, r, blockVerifyFailed)
		}

		body := int64(statsTestLen)
		if s.Config().Encrypted {
			body += layerTestTag
		}
		want := Stats{
			Data: PrefixStats{
				Gets: 24, GetBytes: 16 * body,
				Heads: 15, HeadsFound: 12,
				Puts: 16, PutBytes: 15 * body,
				GetErrors: 3, PutErrors: 1,
				CacheHits: 9, CacheMisses: 37,
				FetchJoins: 8, StoreJoins: 2,
				SkippedKnown: 10, SkippedHead: 11,
				Damaged: 4, Missing: 5,
				Prefetches: 13, PrefetchRefused: 14,
				TierHits: 6, TierMisses: 17,
				TierDamaged: 7,
			},
			Meta: PrefixStats{
				Gets: 48, GetBytes: 32 * body,
				Heads: 30, HeadsFound: 24,
				Puts: 32, PutBytes: 30 * body,
				GetErrors: 6, PutErrors: 2,
				CacheHits: 18, CacheMisses: 74,
				FetchJoins: 16, StoreJoins: 4,
				SkippedKnown: 20, SkippedHead: 22,
				Damaged: 8, Missing: 10,
				Prefetches: 26, PrefetchRefused: 28,
				TierHits: 12, TierMisses: 34,
				TierDamaged: 14,
			},
			KnownEntries: 81, SuspectEntries: 27,
			SuspectUnrecorded: 3,
			CacheDataBytes:    33 * statsTestCharge,
			CacheMetaBytes:    66 * statsTestCharge,
		}
		if got := h.l.Stats(); got != want {
			t.Errorf("ADR 0063 %s: Stats is\n%+v, want\n%+v", what, got, want)
		}

		// The value above must itself show every field.
		seenBefore := make(map[int64]string)
		dataFields, metaFields := reflect.ValueOf(want.Data), reflect.ValueOf(want.Meta)
		for i := range dataFields.NumField() {
			name := dataFields.Type().Field(i).Name
			d, m := dataFields.Field(i).Int(), metaFields.Field(i).Int()
			if d <= 0 || m <= 0 || d == m {
				t.Errorf("ADR 0063 %s: the script gives %s the values %d and %d, want two that differ, above 0", what, name, d, m)
			}
			if other, ok := seenBefore[d]; ok {
				t.Errorf("the script gives %s and %s the same value, %d, so it cannot tell them apart", other, name, d)
			}
			seenBefore[d] = name
		}

		seenData, seenMeta := h.seen()
		for _, c := range []struct {
			prefix string
			stats  PrefixStats
			seen   layerTestSeen
		}{
			{"b/", h.l.Stats().Data, seenData},
			{"m/", h.l.Stats().Meta, seenMeta},
		} {
			got := layerTestSeen{c.stats.Gets, c.stats.GetBytes, c.stats.Heads, c.stats.HeadsFound, c.stats.Puts, c.stats.PutBytes}
			if got != c.seen {
				t.Errorf("ADR 0063 %s: under %s the counters say %+v, and the fake store saw %+v", what, c.prefix, got, c.seen)
			}
		}

		h.within(schedTestDone(h.l.Close), "§12: Close returns")
		if got := h.l.Stats(); got != want {
			t.Errorf("ADR 0063 §12: Stats after Close is\n%+v, want\n%+v", got, want)
		}
	})
}

// T22, the edges of a GET.
func TestStatsOfAGet(t *testing.T) {
	const what = "a GET"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, layerTestLimit(seal.KindData))
		n := int64(len(b.body))
		own := errors.New("Go refused to make a cipher")
		for _, c := range []struct {
			name  string
			reply layerTestReply
			fails bool // Open fails for another reason
			want  PrefixStats
		}{
			{"damaged", layerTestReply{body: layerTestFlip(b.body, 0)}, false, PrefixStats{Gets: 1, GetBytes: n, CacheMisses: 1, Damaged: 1}},
			{"too long", layerTestReply{body: layerTestLonger(b.body)}, false, PrefixStats{Gets: 1, CacheMisses: 1, Damaged: 1}},
			{
				"too long, and the store ignores the limit", layerTestReply{body: layerTestLonger(b.body), noLimit: true}, false,
				PrefixStats{Gets: 1, GetBytes: n + 1, CacheMisses: 1, Damaged: 1},
			},
			{"Open fails for another reason", layerTestReply{body: b.body}, true, PrefixStats{Gets: 1, GetBytes: n, CacheMisses: 1}},
		} {
			t.Run(c.name, func(t *testing.T) {
				sealer := &layerTestSealer{Sealer: s}
				if c.fails {
					sealer.open = func(seal.Kind, seal.Name, []byte) ([]byte, error) { return nil, own }
				}
				h := layerTestNew(t, sealer, nil)
				h.store.set(b.ref.Key(), c.reply)
				if _, err := h.fetch(what, b.ref); err == nil {
					t.Errorf("ADR 0063 §2: %s: Fetch gives no error", what)
				}
				h.wantStats(what, b.ref, c.want)
			})
		}

		t.Run("Open fails for a body of the tier", func(t *testing.T) {
			sealer := &layerTestSealer{Sealer: s, open: func(seal.Kind, seal.Name, []byte) ([]byte, error) { return nil, own }}
			h := layerTestNew(t, sealer, layerTestWithTier)
			h.tier.set(b.ref, layerTestReply{body: b.body})
			data, err := h.fetch(what, b.ref)
			h.wantError(what, b.ref, data, err, own, ErrFault)
			h.wantStats(what, b.ref, PrefixStats{CacheMisses: 1})
		})

		for _, byClose := range []bool{false, true} {
			name := "cut by ctx"
			if byClose {
				name = "cut by Close"
			}
			for _, c := range []struct {
				name  string
				reply layerTestReply
				want  PrefixStats
			}{
				{"an error", layerTestReply{ctxErr: true}, PrefixStats{Gets: 1, CacheMisses: 1}},
				{"another error", layerTestReply{err: errors.New("the store answers 503")}, PrefixStats{Gets: 1, CacheMisses: 1}},
				{"missing", layerTestReply{err: layerTestNotFound()}, PrefixStats{Gets: 1, CacheMisses: 1, Missing: 1}},
				{"too long", layerTestReply{body: layerTestLonger(b.body)}, PrefixStats{Gets: 1, CacheMisses: 1, Damaged: 1}},
				{"good", layerTestReply{body: b.body}, PrefixStats{Gets: 1, GetBytes: n, CacheMisses: 1}},
			} {
				t.Run(name+"/"+c.name, func(t *testing.T) {
					h := layerTestNew(t, s, nil)
					g := h.gate(true)
					c.reply.gate = g
					h.store.set(b.ref.Key(), c.reply)
					h.abandon(what, b.ref, g, byClose)
					h.wantStats(what, b.ref, c.want)
				})
			}
		}
	})
}

// T22, what counts nowhere.
func TestStatsOfCallsThatEndAtOnce(t *testing.T) {
	const what = "a call that ends at once"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, nil)
		b := layerTestMake(t, s, seal.KindDirent, 1, 100)
		fresh := testRef(seal.KindDirent, 2)
		h.store.serve(b)
		h.fetchBlock(what, b)
		want := PrefixStats{Gets: 1, GetBytes: int64(len(b.body)), CacheMisses: 1}
		h.wantStats(what, b.ref, want)

		h.prefetch(what+", a cached block", h.ctx, b.ref, false)
		h.prefetch(what+", an ended ctx", h.ended(), fresh, false)
		h.prefetch(what+", an invalid Ref", h.ctx, Ref{Kind: seal.KindDirent}, false)
		data, err := h.fetchWith(h.ended(), what, fresh)
		h.wantBare(what, data, err, context.Canceled)
		h.wantStats(what, b.ref, want)

		h.within(schedTestDone(h.l.Close), "§12: Close returns")
		data, err = h.fetch(what, b.ref)
		h.wantError(what, b.ref, data, err, ErrClosed)
		h.wantStoreError(what, b.ref, h.result(what, h.goUpload(h.ctx, b.ref, b.plain)), ErrClosed)
		h.prefetch(what+", an invalid Ref after Close", h.ctx, Ref{Kind: seal.KindDirent}, false)
		h.wantStats(what+", after Close", b.ref, want)

		h.prefetch(what+", a cached block after Close", h.ctx, b.ref, false)
		want.PrefetchRefused = 1
		h.wantStats(what+", a Prefetch that Close refuses", b.ref, want)
	})
}

// T22, the prefetches that are refused while prefetch still works.
func TestStatsOfRefusedPrefetches(t *testing.T) {
	const what = "§9, rule 5 of Prefetch"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range allKinds {
			b := layerTestMake(t, s, k.kind, 1, 100)
			fresh := testRef(k.kind, 1000)
			for _, c := range []struct {
				name       string
				fetches    int
				fetchBytes int64
			}{
				{"no slot", 1, 0},
				{"too large", 0, 4*s.MaxBody(k.kind) - 1},
			} {
				t.Run(k.name+"/"+c.name, func(t *testing.T) {
					h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.Fetches, o.FetchBytes = c.fetches, c.fetchBytes })
					h.prefetch(what, h.ctx, fresh, false)
					h.wantStats(what, fresh, PrefixStats{PrefetchRefused: 1})

					// One that joins a flight needs no slot and no memory.
					g := h.hold(b)
					call := h.goFetch(h.ctx, b.ref)
					h.entered(g, what)
					h.prefetch(what+", it joins", h.ctx, b.ref, true)
					h.prefetch(what, h.ctx, fresh, false)
					g.open()
					h.within(call.done, what+": Fetch returns")
					h.wantBlock(what, call.data, call.err, b)
					h.wantStats(what, b.ref, PrefixStats{
						Gets: 1, GetBytes: int64(len(b.body)), CacheMisses: 1, Prefetches: 1, PrefetchRefused: 2,
					})
				})
			}
			t.Run(k.name+"/the queue is full", func(t *testing.T) {
				h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.Fetches = 2 })
				g := h.hold(b)
				h.prefetch(what, h.ctx, b.ref, true)
				h.entered(g, what)
				waiting := testRefs(k.kind, 2000, 256)
				for _, r := range waiting {
					h.prefetch(what, h.ctx, r, true)
				}
				h.wantStats(what+", 256 wait", b.ref, PrefixStats{Gets: 1, Prefetches: 257})
				h.prefetch(what+", the 257th that waits", h.ctx, fresh, false)
				h.wantStats(what+", the 257th that waits", b.ref, PrefixStats{Gets: 1, Prefetches: 257, PrefetchRefused: 1})
				h.prefetch(what+", it joins one that waits", h.ctx, waiting[0], true)
				h.wantStats(what+", it joins one that waits", b.ref, PrefixStats{Gets: 1, Prefetches: 258, PrefetchRefused: 1})
			})
		}
	})
}

// T22, a call that joins again and again.
func TestStatsCountsACallThatJoinsAgainOnce(t *testing.T) {
	const (
		what    = "§8, §10, StoreJoins"
		callers = 6
	)
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, nil)
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		g := h.holdPut(b.ref, false, layerTestAnswer{})

		// The ctx of an upload comes from that of its caller (§9), so its value names the caller.
		var contexts []context.Context
		var cancels []context.CancelFunc
		for i := range callers {
			ctx, cancel := context.WithCancel(context.WithValue(h.ctx, schedTestKey{}, i))
			defer cancel()
			contexts, cancels = append(contexts, ctx), append(cancels, cancel)
		}
		leads := func(held context.Context) int {
			t.Helper()
			i, ok := held.Value(schedTestKey{}).(int)
			if !ok {
				t.Fatalf("ADR 0063 §9: the ctx of the PUT does not have the value of its caller's")
			}
			return i
		}

		uploads := []*layerTestUpload{h.goUpload(contexts[0], b.ref, b.plain)}
		held := h.entered(g, what)
		for _, ctx := range contexts[1:] {
			uploads = append(uploads, h.goJoin(ctx, what, b.ref, b.plain))
		}
		// Each leader is cut in turn. One of the others leads then, and the rest join it.
		for range callers - 1 {
			i := leads(held)
			cancels[i]()
			h.wantEnded(what, h.result(what, uploads[i]), context.Canceled)
			held = h.entered(g, what+", the next leader")
		}
		g.open()
		h.wantStored(what+", the last call", uploads[leads(held)])
		h.wantStats(what, b.ref, PrefixStats{Puts: callers, PutBytes: int64(len(b.body)), StoreJoins: callers - 1})
	})
}
