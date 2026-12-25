package dir

// Group, Place and After: the tests 13, 15, 16, 19, 20 and 29 of ADR 0066 §12, the part of
// test 22 for these methods, and the numbers of fetches.
//
// Spec: ADR 0066 §1 (the cookie), §5 (a listing), §9 (damage, RuleHash and the bounds),
// §11 (Group, Place, After, Page) and §12, in
// docs/adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md,
// and ADR 0064 §12 for ctx and panics, in
// docs/adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md.

import (
	"context"
	"encoding/hex"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"weak"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/vfs"
)

// readGroup is the entries with hash.
func readGroup(entries []Entry, hash uint64) []Entry {
	var group []Entry
	for _, e := range entries {
		if e.Cookie>>7 == hash {
			group = append(group, e)
		}
	}
	return group
}

// readPage is the page that After must give, by the comment on Page in ADR 0066 §11.
// Through is "LastCookie if no leaf comes after the one of the page, if Entries is empty,
// and for an inline directory".
func readPage(d *fakeDir, cookie uint64) Page {
	above := func(entries []Entry) []Entry {
		var in []Entry
		for _, e := range entries {
			if e.Cookie > cookie {
				in = append(in, e)
			}
		}
		return in
	}
	leaves := d.leaves()
	if len(leaves) == 0 {
		return Page{Entries: above(d.entries), Through: 1<<63 - 1}
	}
	for i, b := range leaves {
		if in := above(b.entries); len(in) > 0 {
			if i == len(leaves)-1 {
				return Page{Entries: in, Through: 1<<63 - 1}
			}
			return Page{Entries: in, Through: fakeLast(b.r)}
		}
	}
	return Page{Through: 1<<63 - 1}
}

// readNeeds is the blocks that no reader of the page above cookie can do without. It goes
// down to the first leaf whose range reaches above cookie, and on to the next one if that
// has no entry above it. A block whose range ends at or before cookie is never in it.
func readNeeds(d *fakeDir, cookie uint64) map[block.Ref]bool {
	at := make(map[seal.Name]fakeBlock)
	for _, b := range d.list {
		at[b.ref.Name] = b
	}
	needs := make(map[block.Ref]bool)
	var look func(b fakeBlock) bool
	look = func(b fakeBlock) bool {
		if fakeLast(b.r) <= cookie {
			return false
		}
		needs[b.ref] = true
		if b.level == 0 {
			return b.entries[len(b.entries)-1].Cookie > cookie
		}
		for _, c := range b.children {
			if look(at[c.Name]) {
				return true
			}
		}
		return false
	}
	if len(d.list) > 0 {
		look(d.list[0])
	}
	return needs
}

// readHashes is hashes to look for: every stored one, those at and beside the ends of
// every leaf's range, which are in gaps if there are any, and random ones.
func readHashes(d *fakeDir, rng *rand.Rand) []uint64 {
	hashes := []uint64{1, 1<<56 - 1}
	for _, e := range d.entries {
		hashes = append(hashes, e.Cookie>>7)
	}
	for _, b := range d.leaves() {
		last := fakeLast(b.r) >> 7
		for _, h := range []uint64{b.r.Start - 1, b.r.Start, last, last + 1} {
			if h >= 1 && h < 1<<56 {
				hashes = append(hashes, h)
			}
		}
	}
	for range 20 {
		hashes = append(hashes, max(rng.Uint64N(1<<56), 1))
	}
	slices.Sort(hashes)
	return slices.Compact(hashes)
}

// readCookies is cookies to list from: those of test 15, every stored one and its
// neighbours, those at and beside the ends of every leaf's range, and random ones.
func readCookies(d *fakeDir, rng *rand.Rand) []uint64 {
	cookies := []uint64{0, 1, 2, 127, 128, 1<<63 - 2, 1<<63 - 1, 1 << 63, 1<<63 + 1, math.MaxUint64}
	for _, e := range d.entries {
		cookies = append(cookies, e.Cookie-1, e.Cookie, e.Cookie+1)
	}
	for _, b := range d.leaves() {
		first, last := b.r.Start<<7, fakeLast(b.r)
		if first > 0 {
			cookies = append(cookies, first-1)
		}
		cookies = append(cookies, first, last-1, last, last+1)
	}
	for range 20 {
		cookies = append(cookies, rng.Uint64())
	}
	slices.Sort(cookies)
	return slices.Compact(cookies)
}

// readWantPage checks a page.
func readWantPage(t *testing.T, what string, got Page, err error, want Page) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s = %v, want %d entries (ADR 0066 §11)", what, err, len(want.Entries))
	}
	if !slices.Equal(got.Entries, want.Entries) {
		t.Fatalf("%s gives the entries\n%+v\nwant\n%+v (ADR 0066 §11)", what, got.Entries, want.Entries)
	}
	if got.Through != want.Through {
		t.Fatalf("%s gives Through %#x, want %#x (ADR 0066 §11, §12 test 16)", what, got.Through, want.Through)
	}
}

// TestReadVectors covers ADR 0066 §12, D1 and D2: the second builder makes both, and
// Group and After read them with the real limits.
func TestReadVectors(t *testing.T) {
	for _, tc := range []struct {
		vector, format string
		size           uint64
		count, depth   uint32
		name           string
		blocks         int
	}{
		{"D1", "f%04d", 46000, 2000, 0, "4170b8cde9079314b307cb39cc92b86f2f157e5948260e67842b56e2cb9984a5", 1},
		{"D2", "f%05d", 480000, 20000, 1, "53613bcd7dd16d63c6e58f60112415da2bdac6db3010ee4d7bf5529612089b90", 9},
	} {
		var entries []Entry
		for i := range uint64(tc.count) {
			name := fmt.Sprintf(tc.format, i)
			entries = append(entries, Entry{Cookie: fakePlain().DirHash(name) << 7, Number: 2 + i, Type: vfs.TypeReg, Name: name})
		}
		slices.SortFunc(entries, func(a, b Entry) int {
			if a.Cookie < b.Cookie {
				return -1
			}
			return 1
		})
		root, blocks := build(entries, realLimits())
		got := hex.EncodeToString(root.Name[:])
		if root.Size != tc.size || root.Count != tc.count || root.Depth != tc.depth || got != tc.name || len(blocks) != tc.blocks {
			t.Errorf("%s: the second builder gives size %d, count %d, depth %d, name %s and %d blocks, want %d, %d, %d, %s and %d (ADR 0066 "+
				"§12)", tc.vector, root.Size, root.Count, root.Depth, got, len(blocks), tc.size, tc.count, tc.depth, tc.name, tc.blocks)
		}
		if p := blocks[block.Ref{Kind: seal.KindIndirect, Name: root.Name}]; tc.depth == 1 && len(p) != 432 {
			t.Errorf("%s: the node has %d bytes, want 432 (ADR 0066 §12)", tc.vector, len(p))
		}

		fake := newFakeBlocks()
		fake.put(blocks)
		dirs, err := New(fake, fakePlain())
		if err != nil {
			t.Fatalf("New = %v, want a *Dirs (ADR 0066 §11)", err)
		}
		for i := 0; i < len(entries); i += 97 {
			e := entries[i]
			group, err := dirs.Group(context.Background(), root, e.Name)
			if want := readGroup(entries, e.Cookie>>7); err != nil || !slices.Equal(group, want) {
				t.Fatalf("%s: Group of %q = %+v, %v, want %+v (ADR 0066 §11)", tc.vector, e.Name, group, err, want)
			}
		}
		var found []Entry
		for cookie := uint64(0); cookie != LastCookie; {
			page, err := dirs.After(context.Background(), root, cookie)
			if err != nil || page.Through <= cookie {
				t.Fatalf("%s: After %#x gives Through %#x and %v, want one above the cookie and nil (ADR 0066 §11)", tc.vector, cookie,
					page.Through, err)
			}
			found = append(found, page.Entries...)
			cookie = page.Through
		}
		if !slices.Equal(found, entries) {
			t.Errorf("%s: the pages have %d entries, want the %d of the directory, each once (ADR 0066 §5)", tc.vector, len(found), len(entries))
		}
	}
}

// TestReadGroup covers Group of ADR 0066 §11 in the four forms: for each name that is
// there, and for a name that is not, with a hash that is there, one that is not, and one
// that no leaf covers. It fetches exactly the way to the leaf, and at most 4 blocks (§9).
func TestReadGroup(t *testing.T) {
	for _, d := range fakeForms(t) {
		what := d.what + ", random hashes of seed 66, 1"
		check := func(name string, hash uint64) {
			t.Helper()
			d.fake.reset()
			got, err := d.dirs.Group(context.Background(), d.root, name)
			if want := readGroup(d.entries, hash); err != nil || !slices.Equal(got, want) {
				t.Fatalf("%s: Group of %q with the hash %#x = %+v, %v, want %+v (ADR 0066 §11)", what, name, hash, got, err, want)
			}
			way := make(map[block.Ref]int)
			for _, b := range d.list {
				if fakeIn(b.r, hash) {
					way[b.ref] = 1
				}
			}
			fetched := d.fake.fetched()
			if !maps.Equal(fetched, way) || len(fetched) > 4 {
				t.Fatalf("%s: Group of the hash %#x fetches %v, want each block on its way once, %v, and at most 4 (ADR 0066 §9)", what,
					hash, fetched, way)
			}
		}
		for _, e := range d.entries {
			check(e.Name, e.Cookie>>7)
		}
		for _, hash := range readHashes(d, rand.New(rand.NewPCG(66, 1))) {
			d.hasher["not there"] = hash
			check("not there", hash)
		}
	}
}

// readKept is a fake that remembers what it gave.
type readKept struct {
	*fakeBlocks
	mu    sync.Mutex
	keeps bool
	given [][]byte
	weak  []weak.Pointer[byte]
}

func (k *readKept) Fetch(ctx context.Context, r block.Ref) ([]byte, error) {
	p, err := k.fakeBlocks.Fetch(ctx, r)
	if err != nil {
		return nil, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.keeps {
		k.given = append(k.given, p)
	} else {
		k.weak = append(k.weak, weak.Make(&p[0]))
	}
	return p, nil
}

// TestReadGroupKeepsNoBlock covers ADR 0066 §11: a result that is kept keeps no block
// alive, and does not change with the bytes of one.
func TestReadGroupKeepsNoBlock(t *testing.T) {
	for _, d := range []*fakeDir{fakeRandomDir(t, 100, 0, false), fakeRandomDir(t, 200, 2, false)} {
		e := d.entries[len(d.entries)/2]
		want := readGroup(d.entries, e.Cookie>>7)

		// The result does not change with the bytes of the blocks.
		k := &readKept{fakeBlocks: d.fake, keeps: true}
		got, err := d.over(t, k).Group(context.Background(), d.root, e.Name)
		if err != nil {
			t.Fatalf("%s: Group = %v, want nil (ADR 0066 §11)", d.what, err)
		}
		for _, p := range k.given {
			clear(p)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: after the blocks were cleared, the result of Group is %+v, want %+v as before (ADR 0066 §11)", d.what, got, want)
		}

		// The blocks can be collected while the result is held.
		k = &readKept{fakeBlocks: d.fake}
		got, err = d.over(t, k).Group(context.Background(), d.root, e.Name)
		if err != nil {
			t.Fatalf("%s: Group = %v, want nil (ADR 0066 §11)", d.what, err)
		}
		runtime.GC()
		runtime.GC()
		for i, p := range k.weak {
			if p.Value() != nil {
				t.Errorf("%s: block %d that Group fetched is still held, want none (ADR 0066 §11)", d.what, i)
			}
		}
		if len(k.weak) != int(d.root.Depth)+1 || !slices.Equal(got, want) {
			t.Errorf("%s: Group fetched %d blocks and gave %+v, want %d and %+v (ADR 0066 §11)", d.what, len(k.weak), got, d.root.Depth+1, want)
		}
	}
}

// readHeap is the bytes of the heap that are in use after a collection.
func readHeap() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// TestReadGroupKeepsNoText covers ADR 0066 §11 and §12, test 29: "Each name in the result
// is a copy of its own, so a result that is kept keeps neither a block nor the text of a
// leaf alive." 1,000 results of one name each, from a full leaf, hold less than 1 MiB. If
// each held the text or the decoded entries of its leaf, they would hold over 30 MB.
func TestReadGroupKeepsNoText(t *testing.T) {
	const results, limit = 1000, 1 << 20

	// 1,724 entries of 38 bytes are 65,512 bytes.
	h := make(fakeHasher)
	entries := make([]Entry, 1724)
	for i := range entries {
		hash := uint64(i+1) << 40
		name := fmt.Sprintf("%020d", i)
		h[name] = hash
		entries[i] = rootEntry(hash, 0, name)
	}
	d := fakeNewDir(t, "a full leaf", entries, h, realLimits())
	if d.root.Size != 65512 || len(d.list) != 1 {
		t.Fatalf("the test made %d bytes of entries in %d blocks, want 65,512 in one", d.root.Size, len(d.list))
	}

	// All that the test itself needs is there before the first look at the heap. The first
	// call can make what lives as long as the process.
	kept := make([][]Entry, results)
	if _, err := d.dirs.Group(context.Background(), d.root, entries[0].Name); err != nil {
		t.Fatalf("%s: Group = %v, want nil (ADR 0066 §11)", d.what, err)
	}
	before := readHeap()
	for i := range kept {
		group, err := d.dirs.Group(context.Background(), d.root, entries[i].Name)
		if err != nil || len(group) != 1 || group[0] != entries[i] {
			t.Fatalf("%s: Group of %q = %+v, %v, want %+v (ADR 0066 §11)", d.what, entries[i].Name, group, err, entries[i])
		}
		kept[i] = group
	}
	after := readHeap()
	if after >= before+limit {
		t.Errorf("%s: %d results of Group with one name each hold %d bytes, want less than %d (ADR 0066 §11, §12 test 29)", d.what, results,
			after-before, limit)
	}
	runtime.KeepAlive(kept)
	runtime.KeepAlive(entries)
	runtime.KeepAlive(d)
}

// readNames is the names of a group, in its order.
func readNames(group []Entry) []string {
	names := make([]string, len(group))
	for i, e := range group {
		names[i] = e.Name
	}
	return names
}

// TestReadPlace covers ADR 0066 §1, §11 and §12, test 13: a new name gets the lowest c that
// no entry with its hash has, and a full group gives ErrFull. A group with the name, another
// hash, or one cookie twice gives ErrInvalid, also if it is full. In each of these, nothing
// else is wrong.
func TestReadPlace(t *testing.T) {
	const hash = 77
	h := fakeHasher{"new": hash, "other": hash + 1}
	for c := range 128 {
		h[fmt.Sprintf("m%d", c)] = hash
	}
	groupOf := func(places ...int) []Entry {
		var group []Entry
		for _, c := range places {
			group = append(group, rootEntry(hash, uint64(c), fmt.Sprintf("m%d", c)))
		}
		return group
	}
	allBut := func(n, gap int) []Entry {
		var places []int
		for c := range n {
			if c != gap {
				places = append(places, c)
			}
		}
		return groupOf(places...)
	}
	small := fakeSmall
	small.group = 4
	for _, tc := range []struct {
		what  string
		l     limits
		group []Entry
		c     uint64
		err   error
	}{
		{"no entry", realLimits(), nil, 0, nil},
		{"c 0", realLimits(), groupOf(0), 1, nil},
		{"c 1, after the first was removed", realLimits(), groupOf(1), 0, nil},
		{"c 0, 1 and 3", realLimits(), groupOf(0, 1, 3), 2, nil},
		{"c 127", realLimits(), groupOf(127), 0, nil},
		{"127 entries without c 0", realLimits(), allBut(128, 0), 0, nil},
		{"127 entries without c 60", realLimits(), allBut(128, 60), 60, nil},
		{"127 entries without c 127", realLimits(), allBut(128, 127), 127, nil},
		{"128 entries", realLimits(), allBut(128, -1), 0, ErrFull},

		{"3 of 4 entries, without c 3", small, allBut(4, 3), 3, nil},
		{"3 of 4 entries, without c 1", small, allBut(4, 1), 1, nil},
		{"4 of 4 entries", small, allBut(4, -1), 0, ErrFull},

		{"the name itself", realLimits(), append(groupOf(0), rootEntry(hash, 1, "new")), 0, ErrInvalid},
		{"an entry of another hash", realLimits(), append(groupOf(0), rootEntry(hash+1, 1, "other")), 0, ErrInvalid},
		{"one cookie twice", realLimits(), []Entry{rootEntry(hash, 5, "m0"), rootEntry(hash, 5, "m1")}, 0, ErrInvalid},

		{"128 entries with the name itself", realLimits(), append(allBut(128, 60), rootEntry(hash, 60, "new")), 0, ErrInvalid},
		{"128 entries with one of another hash", realLimits(), append(allBut(128, 60), rootEntry(hash+1, 60, "other")), 0, ErrInvalid},
		{"128 entries with one cookie twice", realLimits(), append(allBut(128, 60), rootEntry(hash, 59, "m60")), 0, ErrInvalid},
	} {
		dirs, err := newDirs(newFakeBlocks(), h, tc.l)
		if err != nil {
			t.Fatalf("newDirs with %+v = %v, want a *Dirs (ADR 0066 §12)", tc.l, err)
		}
		rng := rand.New(rand.NewPCG(66, 13))
		for round := range 5 {
			group := slices.Clone(tc.group)
			if round > 0 {
				rng.Shuffle(len(group), func(i, j int) { group[i], group[j] = group[j], group[i] })
			}
			before := slices.Clone(group)
			what := fmt.Sprintf("seed 66, 13, round %d: Place beside %s, in the order %v", round, tc.what, readNames(before))
			cookie, err := dirs.Place("new", group)
			if err != tc.err {
				t.Errorf("%s = %v, want %v (ADR 0066 §11, §12 test 13)", what, err, tc.err)
				continue
			}
			if want := uint64(hash)<<7 | tc.c; err == nil && cookie != want {
				t.Errorf("%s = %#x, want %#x, the lowest free c (ADR 0066 §1), for any order of the group", what, cookie, want)
			}
			if !slices.Equal(group, before) {
				t.Errorf("%s changed the group that it was given", what)
			}
		}
	}
}

// TestReadAfter covers ADR 0066 §12, tests 15 and 16, in the four forms: a page has every
// stored entry above the cookie up to Through, for any cookie. It costs at most 7 fetches
// (§9), and no block is fetched twice. No block is fetched whose range ends at or before the
// cookie, and none at all from LastCookie on (§11).
func TestReadAfter(t *testing.T) {
	for _, d := range fakeForms(t) {
		for _, cookie := range readCookies(d, rand.New(rand.NewPCG(66, 15))) {
			what := fmt.Sprintf("%s, random cookies of seed 66, 15: After %#x", d.what, cookie)
			d.fake.reset()
			got, err := d.dirs.After(context.Background(), d.root, cookie)
			readWantPage(t, what, got, err, readPage(d, cookie))

			fetched := d.fake.fetched()
			most := 0
			if len(d.list) > 0 {
				most = 2*int(d.root.Depth) + 1
			}
			if len(fetched) > most {
				t.Fatalf("%s fetches %d blocks, want at most %d: the way to two leaves (ADR 0066 §9)", what, len(fetched), most)
			}
			if cookie >= LastCookie && len(fetched) != 0 {
				t.Fatalf("%s fetches %d blocks, want none from LastCookie on (ADR 0066 §11)", what, len(fetched))
			}
			for ref, n := range fetched {
				if n != 1 {
					t.Fatalf("%s fetches %v %d times, want once", what, ref, n)
				}
			}
			for _, b := range d.list {
				if fakeLast(b.r) <= cookie && fetched[b.ref] != 0 {
					t.Fatalf("%s fetches the block of level %d for %+v, want no block whose range ends at or before the cookie (ADR 0066 §11)",
						what, b.level, b.r)
				}
			}
		}
	}
}

// TestReadListing covers ADR 0066 §5: a listing from 0 gives every entry once, if it goes
// on from Through, and if it goes on from the last entry, as a client does.
func TestReadListing(t *testing.T) {
	for _, d := range fakeForms(t) {
		for _, byThrough := range []bool{true, false} {
			var found []Entry
			cookie, pages := uint64(0), 0
			for {
				page, err := d.dirs.After(context.Background(), d.root, cookie)
				if err != nil {
					t.Fatalf("%s: After %#x = %v, want nil (ADR 0066 §11)", d.what, cookie, err)
				}
				found = append(found, page.Entries...)
				pages++
				if pages > len(d.entries)+1 {
					t.Fatalf("%s: a listing by Through %v does not end after %d pages (ADR 0066 §5)", d.what, byThrough, pages)
				}
				if byThrough {
					if page.Through == LastCookie {
						break
					}
					cookie = page.Through
					continue
				}
				if len(page.Entries) == 0 {
					break
				}
				cookie = page.Entries[len(page.Entries)-1].Cookie
			}
			if !slices.Equal(found, d.entries) {
				t.Errorf("%s: a listing by Through %v gives %d entries\n%+v\nwant each of the %d once, ascending\n%+v (ADR 0066 §5)", d.what,
					byThrough, len(found), found, len(d.entries), d.entries)
			}
		}
	}
}

// TestReadDamage covers ADR 0066 §9 and §12, test 19: each block of a tree in turn is bad.
// Every look and every page that needs it fails with its error, and all others are as if
// it were sound. So damage never looks like a name that is not there. A block whose range
// ends at or before the cookie is not fetched, so its damage is no error of the page (§11).
func TestReadDamage(t *testing.T) {
	for _, d := range []*fakeDir{fakeRandomDir(t, 100, 0, false), fakeRandomDir(t, 400, 2, false), fakeRandomDir(t, 500, 2, true)} {
		hashes := readHashes(d, rand.New(rand.NewPCG(66, 19)))
		cookies := readCookies(d, rand.New(rand.NewPCG(66, 19)))
		needs := make(map[uint64]map[block.Ref]bool)
		for _, cookie := range cookies {
			needs[cookie] = readNeeds(d, cookie)
		}
		for _, b := range d.list {
			for _, how := range fakeDamages {
				what := fmt.Sprintf("%s, random hashes and cookies of seed 66, 19, with the block of level %d for %+v %s", d.what, b.level,
					b.r, how)
				fake, right := d.damaged(b.ref, how)
				dirs := d.over(t, fake)

				for _, hash := range hashes {
					d.hasher["not there"] = hash
					got, err := dirs.Group(context.Background(), d.root, "not there")
					if fakeIn(b.r, hash) {
						if !right(err) {
							t.Fatalf("%s: Group of the hash %#x = %+v, %v, want the error of that block (ADR 0066 §9)", what, hash, got, err)
						}
						continue
					}
					if want := readGroup(d.entries, hash); err != nil || !slices.Equal(got, want) {
						t.Fatalf("%s: Group of the hash %#x = %+v, %v, want %+v: the block is not on its way (ADR 0066 §9)", what, hash, got, err,
							want)
					}
				}

				for _, cookie := range cookies {
					fake.reset()
					got, err := dirs.After(context.Background(), d.root, cookie)
					if n := fake.fetched()[b.ref]; fakeLast(b.r) <= cookie && n != 0 {
						t.Fatalf("%s: After %#x fetches that block %d times, want none: its range ends at or before the cookie (ADR 0066 §11)",
							what, cookie, n)
					}
					if needs[cookie][b.ref] {
						if !right(err) {
							t.Fatalf("%s: After %#x = %+v, %v, want the error of that block (ADR 0066 §9)", what, cookie, got, err)
						}
						continue
					}
					readWantPage(t, fmt.Sprintf("%s: After %#x", what, cookie), got, err, readPage(d, cookie))
				}

				readDamagedListing(t, what, d, dirs, b, right)
			}
		}
	}
}

// readDamagedListing checks a listing from 0 past the bad block b: the entries of the
// leaves before it, and then its error.
func readDamagedListing(t *testing.T, what string, d *fakeDir, dirs *Dirs, b fakeBlock, right func(error) bool) {
	t.Helper()
	var want, found []Entry
	for _, e := range d.entries {
		if e.Cookie>>7 < b.r.Start {
			want = append(want, e)
		}
	}
	cookie := uint64(0)
	for range len(d.entries) + 1 {
		page, err := dirs.After(context.Background(), d.root, cookie)
		if err != nil {
			if !right(err) {
				t.Fatalf("%s: a listing ends with %v, want the error of that block (ADR 0066 §9)", what, err)
			}
			if !slices.Equal(found, want) {
				t.Fatalf("%s: a listing gives %d entries before the error, want the %d before the block (ADR 0066 §9)", what, len(found),
					len(want))
			}
			return
		}
		found = append(found, page.Entries...)
		if page.Through == LastCookie {
			break
		}
		cookie = page.Through
	}
	t.Fatalf("%s: a listing gives %d entries and no error, want the error of that block (ADR 0066 §9)", what, len(found))
}

// TestReadMalformedRoot covers ADR 0066 §9 and §11: a root that breaks a rule gives its
// error, with a zero Ref, and nothing is fetched. This holds with an ended ctx too.
func TestReadMalformedRoot(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for _, d := range fakeForms(t) {
		d.hasher["not there"] = 1
		deep, size, set := d.root, d.root, d.root
		deep.Depth = 4
		size.Size = 273*uint64(size.Count) + 1
		for _, tc := range []struct {
			root Root
			rule Rule
		}{
			{deep, RuleRootDepth},
			{size, RuleRootSize},
			{rootSet(set, 95, 1), RuleRootInline},
		} {
			for _, ctx := range []context.Context{context.Background(), ended} {
				d.fake.reset()
				group, err := d.dirs.Group(ctx, tc.root, "not there")
				if !fakeMalformed(err, block.Ref{}, tc.rule) || len(group) != 0 {
					t.Errorf("%s: Group with a root that breaks %v = %+v, %v, want that rule (ADR 0066 §9)", d.what, tc.rule, group, err)
				}
				page, err := d.dirs.After(ctx, tc.root, 0)
				if !fakeMalformed(err, block.Ref{}, tc.rule) || len(page.Entries) != 0 {
					t.Errorf("%s: After with a root that breaks %v = %+v, %v, want that rule (ADR 0066 §9)", d.what, tc.rule, page, err)
				}
				if n := len(d.fake.fetched()); n != 0 {
					t.Errorf("%s: a root that breaks %v costs %d fetches, want none", d.what, tc.rule, n)
				}
			}
		}
	}
}

// TestReadHash covers RuleHash of ADR 0066 §9 and §12, test 20. In turn each entry has a
// name with another hash. Group finds it in the group, as the first or the last entry of
// the leaf, and anywhere in an inline directory. After finds it in every page that has it.
// "A wrong name in the same leaf, at or below the given cookie, is no error of that page"
// (§11), and this holds for an inline directory too.
func TestReadHash(t *testing.T) {
	for _, d := range fakeForms(t) {
		rng := rand.New(rand.NewPCG(66, 20))
		all := readCookies(d, rng)
		leaves := d.leaves()
		inline := len(leaves) == 0
		if inline {
			leaves = []fakeBlock{{entries: d.entries}}
		}
		for _, b := range leaves {
			for i, victim := range b.entries {
				hash := victim.Cookie >> 7
				d.hasher[victim.Name] = fakeOtherHash(hash)
				what := fmt.Sprintf("%s, random cookies of seed 66, 20, with a wrong name in entry %d of the %d of a leaf for %+v", d.what, i,
					len(b.entries), b.r)

				for _, e := range d.entries {
					if e.Name == victim.Name {
						continue
					}
					got, err := d.dirs.Group(context.Background(), d.root, e.Name)
					ends := i == 0 || i == len(b.entries)-1
					if inline || fakeIn(b.r, e.Cookie>>7) && (ends || e.Cookie>>7 == hash) {
						if !fakeMalformed(err, b.ref, RuleHash) {
							t.Fatalf("%s: Group of %q = %+v, %v, want RuleHash with the Ref %v (ADR 0066 §9)", what, e.Name, got, err, b.ref)
						}
						continue
					}
					if want := readGroup(d.entries, e.Cookie>>7); err != nil || !slices.Equal(got, want) {
						t.Fatalf("%s: Group of %q = %+v, %v, want %+v (ADR 0066 §9)", what, e.Name, got, err, want)
					}
				}

				// The pages around the entry, and some others.
				cookies := []uint64{0, victim.Cookie - 1, victim.Cookie, b.entries[0].Cookie - 1}
				for range 8 {
					cookies = append(cookies, all[rng.IntN(len(all))])
				}
				for _, cookie := range cookies {
					want := readPage(d, cookie)
					got, err := d.dirs.After(context.Background(), d.root, cookie)
					if slices.Contains(want.Entries, victim) {
						if !fakeMalformed(err, b.ref, RuleHash) {
							t.Fatalf("%s: After %#x = %+v, %v, want RuleHash with the Ref %v (ADR 0066 §9)", what, cookie, got, err, b.ref)
						}
						continue
					}
					readWantPage(t, fmt.Sprintf("%s: After %#x", what, cookie), got, err, want)
				}
				d.hasher[victim.Name] = hash
			}
		}
	}
}

// TestReadOtherKey covers ADR 0066 §9 and §12, test 20: a hasher with another key gives
// RuleHash at the first Group, whatever name it looks for, and at the first page.
func TestReadOtherKey(t *testing.T) {
	for _, d := range fakeForms(t) {
		var covered uint64
		for _, b := range d.leaves() {
			covered += uint64(1) << b.r.Bits
		}
		if len(d.entries) == 0 || len(d.list) > 0 && covered != 1<<56 {
			// There is no entry, or the wrong hash could fall between two leaves, so
			// that no leaf is read.
			continue
		}
		other := maps.Clone(d.hasher)
		for name, hash := range other {
			other[name] = max(hash^(1<<55|1<<20), 1)
		}
		dirs, err := newDirs(d.fake, other, d.l)
		if err != nil {
			t.Fatalf("%s: newDirs = %v, want a *Dirs (ADR 0066 §12)", d.what, err)
		}
		for _, e := range d.entries {
			var ref block.Ref
			for _, b := range d.leaves() {
				if fakeIn(b.r, other[e.Name]) {
					ref = b.ref
				}
			}
			if got, err := dirs.Group(context.Background(), d.root, e.Name); !fakeMalformed(err, ref, RuleHash) {
				t.Fatalf("%s: Group of %q with another key = %+v, %v, want RuleHash with the Ref %v (ADR 0066 §9)", d.what, e.Name, got, err, ref)
			}
		}
		var ref block.Ref
		if leaves := d.leaves(); len(leaves) > 0 {
			ref = leaves[0].ref
		}
		if got, err := dirs.After(context.Background(), d.root, 0); !fakeMalformed(err, ref, RuleHash) {
			t.Fatalf("%s: After 0 with another key = %+v, %v, want RuleHash with the Ref %v (ADR 0066 §9)", d.what, got, err, ref)
		}
	}
}

// readCall is one call of Group or After, for the tests of ctx and of panics.
type readCall struct {
	what string
	call func(ctx context.Context) (int, error)
	want int
}

// readCalls is a look at the last name of d, and the page above 0. Each gives the number
// of entries.
func readCalls(d *fakeDir) []readCall {
	name, hash := "not there", uint64(1)
	if n := len(d.entries); n > 0 {
		name, hash = d.entries[n-1].Name, d.entries[n-1].Cookie>>7
	}
	d.hasher["not there"] = 1
	return []readCall{
		{"Group", func(ctx context.Context) (int, error) {
			group, err := d.dirs.Group(ctx, d.root, name)
			return len(group), err
		}, len(readGroup(d.entries, hash))},
		{"After", func(ctx context.Context) (int, error) {
			page, err := d.dirs.After(ctx, d.root, 0)
			return len(page.Entries), err
		}, len(readPage(d, 0).Entries)},
	}
}

// TestReadContext covers ADR 0066 §12, test 22, by ADR 0064 §12: the end of ctx gives the
// bare ctx.Err(), before the call and at each fetch of it. A call that needs no block
// succeeds.
func TestReadContext(t *testing.T) {
	for _, d := range fakeForms(t) {
		for _, c := range readCalls(d) {
			before := runtime.NumGoroutine()
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			n, err := c.call(ctx)
			if len(d.list) == 0 {
				if err != nil || n != c.want {
					t.Errorf("%s: %s with an ended ctx gives %d entries and %v, want %d and nil: it needs no block (ADR 0064 §12)", d.what, c.what,
						n, err, c.want)
				}
				continue
			}
			if err != context.Canceled || n != 0 {
				t.Errorf("%s: %s with an ended ctx gives %d entries and %v, want none and context.Canceled itself (ADR 0064 §12)", d.what,
					c.what, n, err)
			}

			for at := 1; at <= int(d.root.Depth)+1; at++ {
				ctx, cancel := context.WithCancel(context.Background())
				readAtFetch(d.fake, at, cancel)
				n, err := c.call(ctx)
				d.fake.onFetch(nil)
				cancel()
				if err != context.Canceled || n != 0 {
					t.Errorf("%s: %s with a ctx that ends in fetch %d gives %d entries and %v, want none and context.Canceled itself (ADR 0064 "+
						"§12)", d.what, c.what, at, n, err)
				}
			}
			fakeNoGoroutines(t, d.what+": "+c.what, before)
		}
	}
}

// readAtFetch runs do in the fetch with the number at, counted from 1.
func readAtFetch(f *fakeBlocks, at int, do func()) {
	var mu sync.Mutex
	n := 0
	f.onFetch(func(context.Context, block.Ref) {
		mu.Lock()
		n++
		now := n == at
		mu.Unlock()
		if now {
			do()
		}
	})
}

// TestReadPanic covers ADR 0066 §12, test 22, by ADR 0064 §12: the panic of a Fetch reaches
// the caller with its value, and no goroutine is left. The Dirs can be used after it.
func TestReadPanic(t *testing.T) {
	for _, d := range fakeForms(t) {
		if len(d.list) == 0 {
			continue
		}
		for _, c := range readCalls(d) {
			for at := 1; at <= int(d.root.Depth)+1; at++ {
				before := runtime.NumGoroutine()
				value := new(int)
				readAtFetch(d.fake, at, func() { panic(value) })
				got := fakeCaught(func() {
					n, err := c.call(context.Background())
					t.Errorf("%s: %s returned %d entries and %v, want the panic of fetch %d (ADR 0064 §12)", d.what, c.what, n, err, at)
				})
				d.fake.onFetch(nil)
				if got != any(value) {
					t.Errorf("%s: %s panics with %v, want the value of the panic in fetch %d (ADR 0064 §12)", d.what, c.what, got, at)
				}
				fakeNoGoroutines(t, d.what+": "+c.what, before)
			}
			if n, err := c.call(context.Background()); err != nil || n != c.want {
				t.Errorf("%s: %s after a panic gives %d entries and %v, want %d and nil", d.what, c.what, n, err, c.want)
			}
		}
	}
}

// TestReadLongNames covers ADR 0066 §2 and §11: names of 255 bytes, 128 with one hash, with
// the real limits. Group gives them all.
func TestReadLongNames(t *testing.T) {
	h := make(fakeHasher)
	var entries []Entry
	for hash := uint64(1); hash <= 3; hash++ {
		for c := range uint64(128) {
			name := fmt.Sprintf("%d-%03d-", hash, c) + strings.Repeat("x", 249)
			h[name] = hash
			entries = append(entries, rootEntry(hash, c, name))
		}
	}
	d := fakeNewDir(t, "three full groups of the longest names", entries, h, realLimits())
	for _, e := range []Entry{entries[0], entries[200], entries[383]} {
		got, err := d.dirs.Group(context.Background(), d.root, e.Name)
		if want := readGroup(entries, e.Cookie>>7); err != nil || len(want) != 128 || !slices.Equal(got, want) {
			t.Errorf("%s: Group of the hash %d gives %d entries and %v, want its 128 (ADR 0066 §1)", d.what, e.Cookie>>7, len(got), err)
		}
	}
}
