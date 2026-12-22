package block

// The memory cache: a byte-bounded LRU of plaintexts, in which data and
// metadata each have a share that the other cannot take.
//
// Spec: docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §6, §18

import (
	"container/list"
	"sync"

	"strata/internal/seal"
)

// entryOverhead is charged for each entry on top of its bytes. A small dirent
// block costs less than its map entry and list element, so the length alone
// would let small blocks pass the budget unseen.
const entryOverhead = 256

// cache is a byte-bounded LRU over immutable plaintexts.
//
// The key is the whole Ref. With the name alone, a reference of the wrong kind
// would be served whenever the right kind was read first, and the error would
// show only on a cold cache.
//
// An entry is never invalidated and never verified again, which is sound only
// while nobody writes to its bytes. Readers may hold a slice long after its
// entry is gone, so an evicted slice is dropped, never written or reused.
//
// mu is a leaf lock: nothing is acquired, copied or logged while it is held.
type cache struct {
	mu        sync.Mutex
	budget    int64
	dataShare int64
	items     map[Ref]*list.Element
	data      cacheClass
	meta      cacheClass
}

// cacheClass is one of the two classes: its own LRU order, and what its
// entries are charged together.
type cacheClass struct {
	lru    *list.List // of *cacheEntry, the most recently used in front
	charge int64
}

type cacheEntry struct {
	ref  Ref
	data []byte
}

func (e *cacheEntry) charge() int64 {
	return int64(len(e.data)) + entryOverhead
}

// newCache returns an empty cache. A budget of 0 caches nothing, with no
// special case, since every charge is above 0.
func newCache(budget int64) *cache {
	return &cache{
		budget:    budget,
		dataShare: budget - budget/4,
		items:     make(map[Ref]*list.Element),
		data:      cacheClass{lru: list.New()},
		meta:      cacheClass{lru: list.New()},
	}
}

// class returns the class that a block of kind k is charged to.
func (c *cache) class(k seal.Kind) *cacheClass {
	if k == seal.KindData {
		return &c.data
	}
	return &c.meta
}

// get returns the entry of r, and whether there is one. The slice is shared
// with every other caller, so nobody may write to it. An empty plaintext is an
// entry too: only the bool says whether r is present.
func (c *cache) get(r Ref) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[r]
	if !ok {
		return nil, false
	}
	c.class(r.Kind).lru.MoveToFront(el)
	return el.Value.(*cacheEntry).data, true
}

// put takes ownership of data as the plaintext of r: the caller promises that
// nobody writes to its array afterwards. It returns a slice of the same bytes
// with cap == len, whether or not the block is cached when it returns.
//
// A slice with spare capacity is copied, since the charge would otherwise be
// less than the memory that the entry keeps alive. make and copy give an exact
// capacity, which bytes.Clone and append do not promise. The copy is made
// before mu is taken, so that no other caller waits for it.
func (c *cache) put(r Ref, data []byte) []byte {
	if cap(data) != len(data) {
		exact := make([]byte, len(data))
		copy(exact, data)
		data = exact
	}
	ent := &cacheEntry{ref: r, data: data}

	c.mu.Lock()
	defer c.mu.Unlock()
	cl := c.class(r.Kind)
	if el, ok := c.items[r]; ok {
		cl.lru.MoveToFront(el)
		return el.Value.(*cacheEntry).data
	}
	if ent.charge() > c.budget {
		return data // one block is not worth evicting everything for
	}
	c.items[r] = cl.lru.PushFront(ent)
	cl.charge += ent.charge()
	c.evictLocked()
	return data
}

// evictLocked brings the total back within the budget. It takes from a class
// only while that class is above its share, so the most recently used entries
// that fit in a share stay, whatever the other class does. A new entry is not
// protected, so a put can evict its own block. c.mu must be held.
func (c *cache) evictLocked() {
	for c.data.charge+c.meta.charge > c.budget {
		// If data is within its share, then metadata is above its own. So
		// the class that is chosen always has an entry.
		cl := &c.meta
		if c.data.charge > c.dataShare {
			cl = &c.data
		}
		back := cl.lru.Back()
		ent := back.Value.(*cacheEntry)
		cl.lru.Remove(back)
		delete(c.items, ent.ref)
		cl.charge -= ent.charge()
	}
}

// bytes returns the charge of each class, the overhead of each entry included.
func (c *cache) bytes() (data, meta int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.data.charge, c.meta.charge
}
