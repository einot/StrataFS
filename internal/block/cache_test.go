package block

// Clean-room tests for the memory cache. They are written from ADR 0063 §6, §15, §16 and
// §18, without reading the code.
//
// Of the properties of ADR 0063 §15, this file covers:
//   - 13 and 14, whole: the charge and the budget, and the share of each class;
//   - 8, the cache's part: a block that is cached as one kind is a miss as every other;
//   - 11, the cache's part: a slice with spare capacity is copied;
//   - 12, the cache's part: every returned slice has equal length and capacity;
//   - 15, the cache's part: a budget of 0 holds nothing and still returns a usable slice.
//
// layer_test.go shows 8 again through Fetch, and layer_flight_test.go shows 11, 12 and 15.
// layer_store_test.go shows 11, 12 and 15 through Store.
//
// A get is a use of the entry, so a test that depends on the order of use looks at what is
// present only after its last put.

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"math/rand"
	"sync"
	"testing"

	"strata/internal/seal"
)

const (
	// testBudget gives a metadata share of 1,024 and a data share of 3,072.
	testBudget = 4096
	// testOverhead is what an entry costs beside its bytes.
	testOverhead = 256
)

// plaintext returns n bytes that depend on the kind and the name of r. The capacity of the
// slice is n, and each call returns a new array.
func plaintext(r Ref, n int) []byte {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%v/%x", r.Kind, r.Name)))
	b := make([]byte, n)
	for i := range b {
		b[i] = sum[i%len(sum)] + byte(i/len(sum))
	}
	return b
}

// spareCopy returns a copy of b in a new array, with capacity to spare.
func spareCopy(b []byte) []byte {
	s := make([]byte, len(b), len(b)+100)
	copy(s, b)
	return s
}

// checkSlice checks a slice that the cache returned for r, whose plaintext has n bytes.
func checkSlice(t *testing.T, call string, r Ref, got []byte, n int) {
	t.Helper()
	if cap(got) != len(got) {
		t.Errorf("ADR 0063 §6: %s of %s returned len %d and cap %d, want them equal", call, r.Key(), len(got), cap(got))
	}
	if !bytes.Equal(got, plaintext(r, n)) {
		t.Errorf("ADR 0063 §6: %s of %s returned %d bytes that are not its %d bytes", call, r.Key(), len(got), n)
	}
}

// putCharge puts the plaintext of r whose charge is the given one, and checks what put
// returns.
func putCharge(t *testing.T, c *cache, r Ref, charge int) {
	t.Helper()
	n := charge - testOverhead
	checkSlice(t, "put", r, c.put(r, plaintext(r, n)), n)
}

func putAll(t *testing.T, c *cache, refs []Ref, charge int) {
	t.Helper()
	for _, r := range refs {
		putCharge(t, c, r, charge)
	}
}

// wantPresent checks that r is cached with n bytes.
func wantPresent(t *testing.T, c *cache, r Ref, n int) {
	t.Helper()
	got, ok := c.get(r)
	if !ok {
		t.Errorf("ADR 0063 §6: get of %s (kind %v) is a miss, want a hit", r.Key(), r.Kind)
		return
	}
	checkSlice(t, "get", r, got, n)
}

func wantAllPresent(t *testing.T, c *cache, refs []Ref, charge int) {
	t.Helper()
	for _, r := range refs {
		wantPresent(t, c, r, charge-testOverhead)
	}
}

func wantAbsent(t *testing.T, c *cache, refs ...Ref) {
	t.Helper()
	for _, r := range refs {
		if got, ok := c.get(r); ok || got != nil {
			t.Errorf("ADR 0063 §6: get of %s (kind %v) = %d bytes, %v, want nil, false", r.Key(), r.Kind, len(got), ok)
		}
	}
}

func wantBytes(t *testing.T, c *cache, data, meta int64) {
	t.Helper()
	if d, m := c.bytes(); d != data || m != meta {
		t.Errorf("ADR 0063 §6: bytes() = (%d, %d), want (%d, %d)", d, m, data, meta)
	}
}

func TestCacheChargesLengthPlus256(t *testing.T) {
	c := newCache(testBudget)
	data := testRef(seal.KindData, 1)
	meta := testRef(seal.KindIndirect, 2)

	putCharge(t, c, data, 356)
	wantBytes(t, c, 356, 0)
	putCharge(t, c, meta, 316)
	wantBytes(t, c, 356, 316)

	wantPresent(t, c, data, 100)
	wantPresent(t, c, meta, 60)
	wantAbsent(t, c, testRef(seal.KindData, 3), testRef(seal.KindIndirect, 3))
}

func TestCacheHoldsEmptyPlaintexts(t *testing.T) {
	c := newCache(testBudget)
	fromNil := testRef(seal.KindData, 1)
	fromEmpty := testRef(seal.KindData, 2)

	checkSlice(t, "put", fromNil, c.put(fromNil, nil), 0)
	checkSlice(t, "put", fromEmpty, c.put(fromEmpty, []byte{}), 0)

	wantPresent(t, c, fromNil, 0)
	wantPresent(t, c, fromEmpty, 0)
	wantBytes(t, c, 512, 0)
}

func TestCacheMissesAsAnotherKind(t *testing.T) {
	c := newCache(testBudget)
	putCharge(t, c, testRef(seal.KindIndirect, 1), 356)

	wantAbsent(t, c,
		testRef(seal.KindInodeFile, 1),
		testRef(seal.KindDirent, 1),
		testRef(seal.KindData, 1))
	wantPresent(t, c, testRef(seal.KindIndirect, 1), 100)
}

func TestCacheHoldsOneNameUnderEveryKind(t *testing.T) {
	c := newCache(testBudget)
	for i, k := range allKinds {
		putCharge(t, c, testRef(k.kind, 1), 10*(i+1)+testOverhead)
	}
	for i, k := range allKinds {
		wantPresent(t, c, testRef(k.kind, 1), 10*(i+1))
	}
	wantBytes(t, c, 266, 858)
}

func TestCacheKeepsAnExactSliceAndCopiesAnother(t *testing.T) {
	r := testRef(seal.KindData, 1)

	t.Run("exact", func(t *testing.T) {
		c := newCache(testBudget)
		data := plaintext(r, 100)
		put := c.put(r, data)
		checkSlice(t, "put", r, put, 100)
		got, ok := c.get(r)
		if !ok || len(put) != 100 || len(got) != 100 {
			t.Fatalf("ADR 0063 §6: put returned %d bytes and get %d, %v, want 100 and 100, true", len(put), len(got), ok)
		}
		checkSlice(t, "get", r, got, 100)
		if &put[0] != &data[0] {
			t.Error("ADR 0063 §6: put copied a slice whose capacity equals its length")
		}
		if &got[0] != &data[0] {
			t.Error("ADR 0063 §6: get returned another array than the slice that put took")
		}
		wantBytes(t, c, 356, 0)
	})

	t.Run("spare capacity", func(t *testing.T) {
		c := newCache(testBudget)
		data := spareCopy(plaintext(r, 100))
		put := c.put(r, data)
		checkSlice(t, "put", r, put, 100)
		got, ok := c.get(r)
		if !ok || len(put) != 100 || len(got) != 100 {
			t.Fatalf("ADR 0063 §6: put returned %d bytes and get %d, %v, want 100 and 100, true", len(put), len(got), ok)
		}
		checkSlice(t, "get", r, got, 100)
		if &put[0] == &data[0] || &got[0] == &data[0] {
			t.Error("ADR 0063 §6, §15 property 11: an entry shares the array of a slice with spare capacity")
		}
		wantBytes(t, c, 356, 0)
	})
}

func TestCachePutOfAPresentBlockKeepsTheEntry(t *testing.T) {
	c := newCache(testBudget)
	r := testRef(seal.KindData, 1)
	a, b := plaintext(r, 100), plaintext(r, 100)

	checkSlice(t, "put", r, c.put(r, a), 100)
	wantBytes(t, c, 356, 0)

	second := c.put(r, b)
	checkSlice(t, "put", r, second, 100)
	if len(second) != 100 || &second[0] != &a[0] {
		t.Error("ADR 0063 §6: a put of a block that is present did not return the entry that was present")
	}
	wantBytes(t, c, 356, 0)
}

func TestCacheAtTheWholeBudget(t *testing.T) {
	c := newCache(1000)
	a := testRef(seal.KindData, 1)
	b := testRef(seal.KindData, 2)
	full := testRef(seal.KindData, 3)
	putCharge(t, c, a, 656)

	for _, data := range [][]byte{plaintext(b, 745), spareCopy(plaintext(b, 745))} {
		checkSlice(t, "put", b, c.put(b, data), 745)
		wantAbsent(t, c, b)
		wantPresent(t, c, a, 400)
		wantBytes(t, c, 656, 0)
	}

	putCharge(t, c, full, 1000)
	wantPresent(t, c, full, 744)
	wantAbsent(t, c, a)
	wantBytes(t, c, 1000, 0)
}

func TestCacheWithBudgetZeroHoldsNothing(t *testing.T) {
	c := newCache(0)
	for i, k := range allKinds {
		empty, short, spare := testRef(k.kind, 3*i), testRef(k.kind, 3*i+1), testRef(k.kind, 3*i+2)
		checkSlice(t, "put", empty, c.put(empty, plaintext(empty, 0)), 0)
		checkSlice(t, "put", short, c.put(short, plaintext(short, 10)), 10)
		checkSlice(t, "put", spare, c.put(spare, spareCopy(plaintext(spare, 10))), 10)
		wantAbsent(t, c, empty, short, spare)
		wantBytes(t, c, 0, 0)
	}
}

func TestCacheBoundsManyEmptyBlocks(t *testing.T) {
	c := newCache(testBudget)
	refs := testRefs(seal.KindData, 0, 100)
	for i, r := range refs {
		putCharge(t, c, r, testOverhead)
		if d, m := c.bytes(); d+m > testBudget {
			t.Fatalf("ADR 0063 §15 property 13: after %d empty blocks the charge is %d, above the budget of %d", i+1, d+m, testBudget)
		}
	}
	wantBytes(t, c, testBudget, 0)
	wantAbsent(t, c, refs[:84]...)
	wantAllPresent(t, c, refs[84:], testOverhead)
}

func TestCacheUsesMoveABlockToTheFront(t *testing.T) {
	uses := []struct {
		name string
		use  func(t *testing.T, c *cache, r Ref)
	}{
		{"get", func(t *testing.T, c *cache, r Ref) { wantPresent(t, c, r, 768) }},
		{"put", func(t *testing.T, c *cache, r Ref) { putCharge(t, c, r, 1024) }},
	}
	for _, u := range uses {
		t.Run(u.name, func(t *testing.T) {
			c := newCache(testBudget)
			refs := testRefs(seal.KindData, 0, 5)
			putAll(t, c, refs[:4], 1024)
			u.use(t, c, refs[0])
			putCharge(t, c, refs[4], 1024)

			wantAbsent(t, c, refs[1])
			wantPresent(t, c, refs[0], 768)
			wantAllPresent(t, c, refs[2:], 1024)
			wantBytes(t, c, 4096, 0)
		})
	}
}

func TestCacheEvictionCanLeaveAClassBelowItsShare(t *testing.T) {
	c := newCache(testBudget)
	meta := testRefs(seal.KindIndirect, 0, 2)
	data := testRefs(seal.KindData, 100, 4)
	putAll(t, c, meta, 600)
	putAll(t, c, data, 768)

	wantBytes(t, c, 3072, 600)
	wantAbsent(t, c, meta[0])
	wantPresent(t, c, meta[1], 344)
	wantAllPresent(t, c, data, 768)
}

func TestCacheMuchDataEvictsNoMetadataWithinItsShare(t *testing.T) {
	c := newCache(testBudget)
	meta := []Ref{
		testRef(seal.KindIndirect, 0),
		testRef(seal.KindInodeFile, 1),
		testRef(seal.KindDirent, 2),
		testRef(seal.KindIndirect, 3),
	}
	data := testRefs(seal.KindData, 100, 1000)
	putAll(t, c, meta, 256)
	putAll(t, c, data, 768)

	wantBytes(t, c, 3072, 1024)
	wantAllPresent(t, c, meta, 256)
	wantAllPresent(t, c, data[996:], 768)
}

func TestCacheMuchMetadataEvictsNoDataWithinItsShare(t *testing.T) {
	c := newCache(testBudget)
	data := testRefs(seal.KindData, 0, 4)
	meta := testRefs(seal.KindDirent, 100, 1000)
	putAll(t, c, data, 768)
	putAll(t, c, meta, 256)

	wantBytes(t, c, 3072, 1024)
	wantAllPresent(t, c, data, 768)
	wantAllPresent(t, c, meta[996:], 256)
}

func TestCacheMetadataUsesWhatDataLeavesFree(t *testing.T) {
	c := newCache(testBudget)
	meta := testRefs(seal.KindInodeFile, 0, 16)
	data := testRef(seal.KindData, 100)
	putAll(t, c, meta, 256)
	// The Refs are read in their order of insertion, so the order of use does not change.
	wantBytes(t, c, 0, 4096)
	wantAllPresent(t, c, meta, 256)

	putCharge(t, c, data, 1024)
	wantBytes(t, c, 1024, 3072)
	wantAbsent(t, c, meta[:4]...)
	wantAllPresent(t, c, meta[4:], 256)
	wantPresent(t, c, data, 768)
}

func TestCacheDataUsesWhatMetadataLeavesFree(t *testing.T) {
	c := newCache(testBudget)
	data := testRefs(seal.KindData, 0, 16)
	meta := testRef(seal.KindIndirect, 100)
	putAll(t, c, data, 256)
	putCharge(t, c, meta, 512)

	wantBytes(t, c, 3584, 512)
	wantAbsent(t, c, data[:2]...)
	wantAllPresent(t, c, data[2:], 256)
	wantPresent(t, c, meta, 256)
}

func TestCacheNewEntryHasNoProtection(t *testing.T) {
	c := newCache(testBudget)
	data := testRefs(seal.KindData, 0, 4)
	meta := testRef(seal.KindIndirect, 100)
	putAll(t, c, data, 768)
	putCharge(t, c, meta, 1256)

	wantBytes(t, c, 3072, 0)
	wantAbsent(t, c, meta)
	wantAllPresent(t, c, data, 768)
}

func TestCacheSharesUseIntegerDivision(t *testing.T) {
	// A budget of 1,027 gives a metadata share of 256 and a data share of 771.
	c := newCache(1027)
	data := testRefs(seal.KindData, 0, 3)
	meta := testRefs(seal.KindIndirect, 100, 2)
	putAll(t, c, data, 257)
	putAll(t, c, meta, 256)

	wantBytes(t, c, 771, 256)
	wantAllPresent(t, c, data, 257)
	wantAbsent(t, c, meta[0])
	wantPresent(t, c, meta[1], 0)
}

// modelEntry is one entry of modelCache.
type modelEntry struct {
	ref    Ref
	charge int64
}

// modelCache is ADR 0063 §6 written as plainly as possible. Each class is a slice of its
// entries, with the least recently used one first.
type modelCache struct {
	budget     int64
	data, meta []modelEntry
}

func modelSum(entries []modelEntry) int64 {
	var sum int64
	for _, e := range entries {
		sum += e.charge
	}
	return sum
}

func (m *modelCache) class(r Ref) *[]modelEntry {
	if r.Kind == seal.KindData {
		return &m.data
	}
	return &m.meta
}

// get reports whether r is present, and makes it the most recently used of its class.
func (m *modelCache) get(r Ref) bool {
	class := m.class(r)
	for i, e := range *class {
		if e.ref == r {
			rest := append([]modelEntry{}, (*class)[:i]...)
			rest = append(rest, (*class)[i+1:]...)
			*class = append(rest, e)
			return true
		}
	}
	return false
}

func (m *modelCache) put(r Ref, n int) {
	charge := int64(n) + testOverhead
	if m.get(r) || charge > m.budget {
		return
	}
	class := m.class(r)
	*class = append(*class, modelEntry{r, charge})
	for modelSum(m.data)+modelSum(m.meta) > m.budget {
		if modelSum(m.data) > m.budget-m.budget/4 {
			m.data = m.data[1:]
		} else {
			m.meta = m.meta[1:]
		}
	}
}

func TestCacheAgreesWithASlowModel(t *testing.T) {
	const (
		seed  = 63
		steps = 8000
		names = 8
	)
	rng := rand.New(rand.NewSource(seed))

	// Every name is used under every kind. Two lengths are fixed: the largest that can be
	// cached, and one more.
	var refs []Ref
	var lengths []int
	for i := range names {
		for _, k := range allKinds {
			refs = append(refs, testRef(k.kind, i))
			lengths = append(lengths, rng.Intn(1200))
		}
	}
	lengths[0] = testBudget - testOverhead
	lengths[1] = testBudget - testOverhead + 1

	c := newCache(testBudget)
	m := &modelCache{budget: testBudget}

	checkBytes := func(step int, call string, i int) {
		t.Helper()
		d, me := c.bytes()
		if wd, wm := modelSum(m.data), modelSum(m.meta); d != wd || me != wm {
			t.Fatalf("ADR 0063 §6: seed %d, step %d, after %s of ref %d: bytes() = (%d, %d), the model has (%d, %d)",
				seed, step, call, i, d, me, wd, wm)
		}
	}
	checkGet := func(step, i int) {
		t.Helper()
		got, ok := c.get(refs[i])
		if want := m.get(refs[i]); ok != want {
			t.Fatalf("ADR 0063 §6: seed %d, step %d: get of ref %d (kind %v, %d bytes) reports %v, the model %v",
				seed, step, i, refs[i].Kind, lengths[i], ok, want)
		}
		if ok {
			checkSlice(t, "get", refs[i], got, lengths[i])
		}
		checkBytes(step, "get", i)
	}

	for step := range steps {
		i := rng.Intn(len(refs))
		if rng.Intn(2) == 0 {
			checkGet(step, i)
		} else {
			data := plaintext(refs[i], lengths[i])
			if rng.Intn(4) == 0 {
				data = spareCopy(data)
			}
			checkSlice(t, "put", refs[i], c.put(refs[i], data), lengths[i])
			m.put(refs[i], lengths[i])
			checkBytes(step, "put", i)
		}
		// A get is a use, so a look at every Ref after each step would hide the order of
		// use that the random calls made. It is done now and then, in both alike.
		if step%50 == 49 {
			for _, j := range rng.Perm(len(refs)) {
				checkGet(step, j)
			}
		}
		if t.Failed() {
			t.Fatalf("ADR 0063 §6: seed %d, step %d: a returned slice was wrong", seed, step)
		}
	}
}

func TestCacheConcurrentUse(t *testing.T) {
	const (
		budget  = 16384
		workers = 8
		steps   = 2000
	)
	c := newCache(budget)
	refs := make([]Ref, 64)
	want := make([][]byte, len(refs))
	for i := range refs {
		refs[i] = testRef(allKinds[i%len(allKinds)].kind, i)
		want[i] = plaintext(refs[i], 8*i)
	}

	check := func(call string, i int, got []byte) {
		if cap(got) != len(got) || !bytes.Equal(got, want[i]) {
			t.Errorf("ADR 0063 §6: concurrent %s of ref %d returned len %d and cap %d, want its own %d bytes and equal capacity",
				call, i, len(got), cap(got), len(want[i]))
		}
	}

	var wg sync.WaitGroup
	for g := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewSource(int64(g)))
			for range steps {
				i := rng.Intn(len(refs))
				switch rng.Intn(4) {
				case 0:
					fresh := make([]byte, len(want[i]))
					copy(fresh, want[i])
					check("put", i, c.put(refs[i], fresh))
				case 1:
					check("put", i, c.put(refs[i], spareCopy(want[i])))
				default:
					if got, ok := c.get(refs[i]); ok {
						check("get", i, got)
					}
				}
				if d, m := c.bytes(); d+m > budget {
					t.Errorf("ADR 0063 §15 property 13: concurrent use: the charge is %d, above the budget of %d", d+m, budget)
				}
			}
		}()
	}
	wg.Wait()
}
