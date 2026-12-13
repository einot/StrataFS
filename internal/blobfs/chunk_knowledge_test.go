package blobfs

// Clean-room tests for ADR 0040 section 1 (the chunk-knowledge table) and
// section 3 (chunkCache.replace), from the ADR and the session's brief, without
// reading the implementation. The names they use are ADR 0040 section 10's
// test surface and ADR 0004 section 7's.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// cr30Pat returns n bytes that depend on seed, so two patterns of different
// seeds differ.
func cr30Pat(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7) + seed
	}
	return b
}

// cr30Name returns a hash-shaped cache key for label.
func cr30Name(label string) string {
	sum := sha256.Sum256([]byte(label))
	return hex.EncodeToString(sum[:])
}

// cr30Charge returns the cache's charge, stats() bytes.
func cr30Charge(c *chunkCache) int64 {
	_, _, b := c.stats()
	return b
}

// cr30WantEntry requires get(hash) to return want.
func cr30WantEntry(t *testing.T, c *chunkCache, hash string, want []byte, what string) {
	t.Helper()
	got, ok := c.get(hash)
	if !ok {
		t.Errorf("%s: get = absent, want %d bytes", what, len(want))
		return
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s: get returned %d bytes that are not the %d wanted", what, len(got), len(want))
	}
}

// cr30WantAbsent requires get(hash) to miss.
func cr30WantAbsent(t *testing.T, c *chunkCache, hash, what string) {
	t.Helper()
	if got, ok := c.get(hash); ok {
		t.Errorf("%s: get = %d bytes, want absent", what, len(got))
	}
}

// TestChunkCacheReplaceStoresACopy pins ADR 0040 section 3: replace stores its
// own copy, so a caller's later change to data does not reach the cache.
func TestChunkCacheReplaceStoresACopy(t *testing.T) {
	c := newChunkCache(1 << 20)
	h := cr30Name("copy")
	want := cr30Pat(1000, 1)
	data := append([]byte(nil), want...)
	c.replace(h, data)
	for i := range data {
		data[i] ^= 0xff
	}
	cr30WantEntry(t, c, h, want, "ADR 0040 section 3: after the caller changed the slice it passed to replace")
}

// TestChunkCacheReplaceReplacesAPresentEntry pins ADR 0040 section 3: replace
// of a present hash makes get return the new bytes, and the charge drops by the
// old length and rises by the new one, whether the new entry is longer or
// shorter.
func TestChunkCacheReplaceReplacesAPresentEntry(t *testing.T) {
	c := newChunkCache(1 << 20)
	h, other := cr30Name("present"), cr30Name("other")
	c.put(other, cr30Pat(300, 9))
	c.put(h, cr30Pat(100, 1))
	if got := cr30Charge(c); got != 400 {
		t.Fatalf("setup: charge after two puts = %d, want 400", got)
	}

	longer := cr30Pat(200, 2)
	c.replace(h, longer)
	cr30WantEntry(t, c, h, longer, "ADR 0040 section 3: after replace with a longer entry")
	if got := cr30Charge(c); got != 500 {
		t.Errorf("ADR 0040 section 3: charge after replacing 100 bytes with 200 = %d, want 500", got)
	}

	shorter := cr30Pat(50, 3)
	c.replace(h, shorter)
	cr30WantEntry(t, c, h, shorter, "ADR 0040 section 3: after replace with a shorter entry")
	if got := cr30Charge(c); got != 350 {
		t.Errorf("ADR 0040 section 3: charge after replacing 200 bytes with 50 = %d, want 350", got)
	}
	cr30WantEntry(t, c, other, cr30Pat(300, 9), "ADR 0040 section 3: the other entry, untouched")
}

// TestChunkCacheReplaceMakesTheEntryMostRecentlyUsed pins ADR 0040 section 3:
// the replaced entry becomes the most recently used. X, Y and Z fill the cache
// in that order; X is replaced; W then needs one eviction, which must take Y,
// where without the refresh it would have taken X.
func TestChunkCacheReplaceMakesTheEntryMostRecentlyUsed(t *testing.T) {
	c := newChunkCache(300)
	x, y, z, w := cr30Name("x"), cr30Name("y"), cr30Name("z"), cr30Name("w")
	c.put(x, cr30Pat(100, 1))
	c.put(y, cr30Pat(100, 2))
	c.put(z, cr30Pat(100, 3))
	newX := cr30Pat(100, 4)
	c.replace(x, newX)
	c.put(w, cr30Pat(100, 5))

	cr30WantAbsent(t, c, y, "ADR 0040 section 3: Y, the least recently used after X was replaced")
	cr30WantEntry(t, c, x, newX, "ADR 0040 section 3: X, made most recently used by replace")
	cr30WantEntry(t, c, z, cr30Pat(100, 3), "Z")
	cr30WantEntry(t, c, w, cr30Pat(100, 5), "W")
	if got := cr30Charge(c); got != 300 {
		t.Errorf("ADR 0040 section 3: charge = %d, want 300", got)
	}
}

// TestChunkCacheReplaceEvictsWhileTheChargeExceedsMaxBytes pins ADR 0040
// section 3: after replace the cache evicts least recently used entries while
// the charge exceeds maxBytes.
func TestChunkCacheReplaceEvictsWhileTheChargeExceedsMaxBytes(t *testing.T) {
	c := newChunkCache(300)
	a, b := cr30Name("a"), cr30Name("b")
	c.put(a, cr30Pat(100, 1))
	c.put(b, cr30Pat(100, 2))
	bigA := cr30Pat(250, 3)
	c.replace(a, bigA)

	if got := cr30Charge(c); got > 300 {
		t.Errorf("ADR 0040 section 3: charge after replace = %d, want at most maxBytes, 300", got)
	}
	cr30WantEntry(t, c, a, bigA, "ADR 0040 section 3: A, replaced and most recently used")
	cr30WantAbsent(t, c, b, "ADR 0040 section 3: B, evicted to bring the charge within maxBytes")
	if got := cr30Charge(c); got != 250 {
		t.Errorf("ADR 0040 section 3: charge = %d, want 250, A alone", got)
	}
}

// TestChunkCacheReplaceCountsNoHitOrMiss pins ADR 0040 section 3: replace counts
// neither a hit nor a miss, of a present hash or an absent one.
func TestChunkCacheReplaceCountsNoHitOrMiss(t *testing.T) {
	c := newChunkCache(1 << 20)
	h := cr30Name("present")
	c.put(h, cr30Pat(100, 1))
	hits0, misses0, _ := c.stats()
	c.replace(h, cr30Pat(100, 2))
	c.replace(cr30Name("absent"), cr30Pat(100, 3))
	hits1, misses1, _ := c.stats()
	if hits1 != hits0 || misses1 != misses0 {
		t.Errorf("ADR 0040 section 3: replace changed stats() hits/misses from %d/%d to %d/%d, want no change",
			hits0, misses0, hits1, misses1)
	}
}

// TestChunkCacheReplaceLeavesAnEarlierGetUnchanged pins ADR 0040 section 3: a
// slice returned by an earlier get keeps its old bytes; the entry is replaced,
// not modified.
func TestChunkCacheReplaceLeavesAnEarlierGetUnchanged(t *testing.T) {
	c := newChunkCache(1 << 20)
	h := cr30Name("held")
	old := cr30Pat(100, 1)
	c.put(h, old)
	held, ok := c.get(h)
	if !ok {
		t.Fatal("setup: get after put = absent")
	}
	c.replace(h, cr30Pat(100, 2))
	if !bytes.Equal(held, old) {
		t.Error("ADR 0040 section 3: a slice from an earlier get changed when the entry was replaced, want its old bytes")
	}
	cr30WantEntry(t, c, h, cr30Pat(100, 2), "ADR 0040 section 3: after replace")
}

// TestChunkCacheReplaceOfAnOversizedEntryRemovesThePresentOne pins ADR 0040
// section 3 and its Assumption 14: if len(data) > maxBytes, replace stores
// nothing and removes any entry present for the hash, releasing its charge.
func TestChunkCacheReplaceOfAnOversizedEntryRemovesThePresentOne(t *testing.T) {
	c := newChunkCache(100)
	h, other := cr30Name("present"), cr30Name("other")
	c.put(h, cr30Pat(50, 1))
	c.put(other, cr30Pat(30, 2))

	c.replace(h, cr30Pat(150, 3))
	cr30WantAbsent(t, c, h, "ADR 0040 section 3: after an oversized replace of a present hash")
	if got := cr30Charge(c); got != 30 {
		t.Errorf("ADR 0040 section 3: charge after the oversized replace = %d, want 30, the other entry alone", got)
	}
	cr30WantEntry(t, c, other, cr30Pat(30, 2), "ADR 0040 section 3: the other entry")

	absent := cr30Name("absent")
	c.replace(absent, cr30Pat(101, 4))
	cr30WantAbsent(t, c, absent, "ADR 0040 section 3: an oversized replace of an absent hash stores nothing")
	if got := cr30Charge(c); got != 30 {
		t.Errorf("ADR 0040 section 3: charge after an oversized replace of an absent hash = %d, want 30", got)
	}
}

// TestChunkCachePutAfterReplaceKeepsTheReplacedEntry pins ADR 0040 section 3:
// put is unchanged, so a put after a replace keeps the replaced entry, charging
// nothing; and beside it, ADR 0004 section 2's rule that a put of a present
// hash keeps the entry.
func TestChunkCachePutAfterReplaceKeepsTheReplacedEntry(t *testing.T) {
	c := newChunkCache(1 << 20)
	h := cr30Name("replaced")
	c.put(h, cr30Pat(80, 1))
	kept := cr30Pat(100, 2)
	c.replace(h, kept)
	c.put(h, cr30Pat(60, 3))
	cr30WantEntry(t, c, h, kept, "ADR 0040 section 3: a put after a replace")
	if got := cr30Charge(c); got != 100 {
		t.Errorf("ADR 0040 section 3: charge after the put = %d, want 100: put of a present hash charges nothing", got)
	}

	k := cr30Name("put-only")
	first := cr30Pat(70, 4)
	c.put(k, first)
	c.put(k, cr30Pat(70, 5))
	cr30WantEntry(t, c, k, first, "ADR 0004 section 2: a put of a present hash keeps the entry")
}

// TestChunkKnowledgeTable pins ADR 0040 section 1 and section 10, and ADR 0048
// section 1, which adds GetNotFound: the table's name, its fifteen edges, every
// (state, event) pair legal, and the String values, with the ADR 0014 section 3
// fallback for an unnamed value.
func TestChunkKnowledgeTable(t *testing.T) {
	if got := chunkStates.Name(); got != "chunkKnowledge" {
		t.Errorf("ADR 0040 section 1: chunkStates.Name() = %q, want %q", got, "chunkKnowledge")
	}

	type edge struct {
		from chunkState
		on   chunkEvent
		to   chunkState
	}
	want := map[edge]bool{
		{chunkUnknown, chunkStored, chunkKnown}:         true,
		{chunkUnknown, chunkVerified, chunkKnown}:       true,
		{chunkUnknown, chunkHeadFound, chunkKnown}:      true,
		{chunkUnknown, chunkVerifyFailed, chunkSuspect}: true,
		{chunkUnknown, chunkGetNotFound, chunkSuspect}:  true,
		{chunkKnown, chunkStored, chunkKnown}:           true,
		{chunkKnown, chunkVerified, chunkKnown}:         true,
		{chunkKnown, chunkHeadFound, chunkKnown}:        true,
		{chunkKnown, chunkVerifyFailed, chunkSuspect}:   true,
		{chunkKnown, chunkGetNotFound, chunkSuspect}:    true,
		{chunkSuspect, chunkStored, chunkKnown}:         true,
		{chunkSuspect, chunkVerified, chunkSuspect}:     true,
		{chunkSuspect, chunkHeadFound, chunkSuspect}:    true,
		{chunkSuspect, chunkVerifyFailed, chunkSuspect}: true,
		{chunkSuspect, chunkGetNotFound, chunkSuspect}:  true,
	}

	got := map[edge]bool{}
	edges := chunkStates.Edges()
	for _, e := range edges {
		k := edge{e.From, e.On, e.To}
		if got[k] {
			t.Errorf("ADR 0040 section 1: Edges() lists %v --%v--> %v twice", e.From, e.On, e.To)
		}
		got[k] = true
		if !want[k] {
			t.Errorf("ADR 0040 section 1: Edges() has %v --%v--> %v, which is not in the table", e.From, e.On, e.To)
		}
	}
	for k := range want {
		if !got[k] {
			t.Errorf("ADR 0040 section 1: Edges() lacks %v --%v--> %v", k.from, k.on, k.to)
		}
	}
	if len(edges) != 15 {
		t.Errorf("ADR 0048 section 1: len(Edges()) = %d, want 15", len(edges))
	}

	for k := range want {
		to, ok := chunkStates.Next(k.from, k.on)
		if !ok {
			t.Errorf("ADR 0040 section 1: Next(%v, %v) is not ok, want every pair legal", k.from, k.on)
			continue
		}
		if to != k.to {
			t.Errorf("ADR 0040 section 1: Next(%v, %v) = %v, want %v", k.from, k.on, to, k.to)
		}
	}

	states := map[chunkState]string{
		chunkUnknown:   "Unknown",
		chunkKnown:     "Known",
		chunkSuspect:   "Suspect",
		chunkState(0):  "chunkState(0)",
		chunkState(42): "chunkState(42)",
	}
	for s, w := range states {
		if g := s.String(); g != w {
			t.Errorf("ADR 0040 section 10: chunkState(%d).String() = %q, want %q", uint8(s), g, w)
		}
	}
	events := map[chunkEvent]string{
		chunkStored:       "Stored",
		chunkVerified:     "Verified",
		chunkHeadFound:    "HeadFound",
		chunkVerifyFailed: "VerifyFailed",
		chunkGetNotFound:  "GetNotFound",
		chunkEvent(0):     "chunkEvent(0)",
		chunkEvent(42):    "chunkEvent(42)",
	}
	for ev, w := range events {
		if g := ev.String(); g != w {
			t.Errorf("ADR 0040 section 10: chunkEvent(%d).String() = %q, want %q", uint8(ev), g, w)
		}
	}
}
