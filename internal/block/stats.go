package block

// The counters: what the layer asked of the bucket and of the local cache, and
// what its callers asked of the layer.
//
// Spec: docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §10

import (
	"sync/atomic"

	"strata/internal/seal"
)

// Stats is a snapshot of counts since New. It holds numbers only. While calls
// run, no relation between two of them is promised.
type Stats struct {
	Data, Meta PrefixStats // b/ and m/

	// The values of the moment. The cache's include its charge for each entry.
	KnownEntries, SuspectEntries int
	SuspectUnrecorded            int64
	CacheDataBytes               int64
	CacheMetaBytes               int64
}

// PrefixStats is the counts of one prefix. The bytes are stored bytes, of calls
// that succeeded.
type PrefixStats struct {
	Gets, GetBytes              int64
	Heads, HeadsFound           int64
	Puts, PutBytes              int64
	GetErrors, PutErrors        int64
	CacheHits, CacheMisses      int64
	FetchJoins, StoreJoins      int64
	SkippedKnown, SkippedHead   int64
	Damaged, Missing            int64
	Prefetches, PrefetchRefused int64
	TierHits, TierMisses        int64
	TierDamaged                 int64
}

// prefixCounters is what PrefixStats is a snapshot of. Each counter is an
// atomic.Int64, so a count takes no lock, and is whole on a 32-bit platform.
type prefixCounters struct {
	gets, getBytes              atomic.Int64
	heads, headsFound           atomic.Int64
	puts, putBytes              atomic.Int64
	getErrors, putErrors        atomic.Int64
	cacheHits, cacheMisses      atomic.Int64
	fetchJoins, storeJoins      atomic.Int64
	skippedKnown, skippedHead   atomic.Int64
	damaged, missing            atomic.Int64
	prefetches, prefetchRefused atomic.Int64
	tierHits, tierMisses        atomic.Int64
	tierDamaged                 atomic.Int64
}

func (c *prefixCounters) snapshot() PrefixStats {
	return PrefixStats{
		Gets:            c.gets.Load(),
		GetBytes:        c.getBytes.Load(),
		Heads:           c.heads.Load(),
		HeadsFound:      c.headsFound.Load(),
		Puts:            c.puts.Load(),
		PutBytes:        c.putBytes.Load(),
		GetErrors:       c.getErrors.Load(),
		PutErrors:       c.putErrors.Load(),
		CacheHits:       c.cacheHits.Load(),
		CacheMisses:     c.cacheMisses.Load(),
		FetchJoins:      c.fetchJoins.Load(),
		StoreJoins:      c.storeJoins.Load(),
		SkippedKnown:    c.skippedKnown.Load(),
		SkippedHead:     c.skippedHead.Load(),
		Damaged:         c.damaged.Load(),
		Missing:         c.missing.Load(),
		Prefetches:      c.prefetches.Load(),
		PrefetchRefused: c.prefetchRefused.Load(),
		TierHits:        c.tierHits.Load(),
		TierMisses:      c.tierMisses.Load(),
		TierDamaged:     c.tierDamaged.Load(),
	}
}

// layerCounters has one set for each prefix.
type layerCounters struct {
	data, meta prefixCounters
}

// of returns the counters for the prefix of the valid kind k.
func (c *layerCounters) of(k seal.Kind) *prefixCounters {
	if k == seal.KindData {
		return &c.data
	}
	return &c.meta
}

// countFetch counts how a call of Fetch began. A call that ended before it had a
// flight is neither a hit nor a miss.
func (c *prefixCounters) countFetch(outcome fetchOutcome) {
	switch outcome {
	case fetchHit:
		c.cacheHits.Add(1)
	case fetchJoined:
		c.cacheMisses.Add(1)
		c.fetchJoins.Add(1)
	case fetchStarted:
		c.cacheMisses.Add(1)
	}
}

// Stats returns the counts since New. It works on a closed layer too. What a
// request or the local cache answered is final once Close has returned.
func (l *Layer) Stats() Stats {
	known, suspect, unrecorded := l.knowledge.counts()
	dataBytes, metaBytes := l.cache.bytes()
	return Stats{
		Data:              l.counters.data.snapshot(),
		Meta:              l.counters.meta.snapshot(),
		KnownEntries:      known,
		SuspectEntries:    suspect,
		SuspectUnrecorded: unrecorded,
		CacheDataBytes:    dataBytes,
		CacheMetaBytes:    metaBytes,
	}
}
