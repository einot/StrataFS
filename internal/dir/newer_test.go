package dir

// Test 35 of ADR 0067 §13, and the half of test 36 that is about a directory: a block of a
// version that strata does not know (§3, §12). Here that block has the right name of its new
// bytes, and so has each node above it. The tests over fakeDamages and cutLosses have such a
// block under its old name, beside missing and damaged ones.
//
// Spec also: ADR 0066 §8 and §9 (a lost block), and §11 (Group, After, Walk, Splice, Check).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/tree"
)

// newerDir is d with block i of its list in the version fakeLater. All names above that
// block are made again.
func newerDir(t *testing.T, d *fakeDir, i int) *fakeDir {
	t.Helper()
	n := *d
	n.what = fmt.Sprintf("%s, and the block of level %d for %+v is newer", d.what, d.list[i].level, d.list[i].r)
	n.list = slices.Clone(d.list)
	n.blocks = make(map[block.Ref][]byte)
	names := make(map[seal.Name]seal.Name)

	// The list has each node before what is below it.
	for j := len(n.list) - 1; j >= 0; j-- {
		b := &n.list[j]
		var p []byte
		var err error
		if b.level == 0 {
			p, err = encodeLeaf(b.r, b.entries, d.l)
		} else {
			b.children = slices.Clone(b.children)
			for k := range b.children {
				b.children[k].Name = names[b.children[k].Name]
			}
			p, err = encodeNode(b.level, b.r, b.top, b.children, d.l)
		}
		if err != nil {
			t.Fatalf("%s: the encoder refuses the block of level %d for %+v: %v", n.what, b.level, b.r, err)
		}
		if j == i {
			p[4] = fakeLater
		}
		ref, err := fakeRef(b.ref.Kind, p)
		if err != nil {
			t.Fatalf("%s: a block has no name: %v", n.what, err)
		}
		names[b.ref.Name] = ref.Name
		b.ref = ref
		n.blocks[ref] = p
	}
	n.root.Name = n.list[0].ref.Name
	n.fake = newFakeBlocks()
	n.fake.put(n.blocks)
	n.dirs = n.over(t, n.fake)
	return &n
}

// newerPlaces is the places in the list of the first, a middle and the last block of each
// level, the top node included.
func newerPlaces(d *fakeDir) []int {
	var places []int
	for level := 0; level <= int(d.root.Depth); level++ {
		var at []int
		for i, b := range d.list {
			if b.level == level {
				at = append(at, i)
			}
		}
		places = append(places, at[0], at[len(at)/2], at[len(at)-1])
	}
	slices.Sort(places)
	return slices.Compact(places)
}

// newerEach runs f for a leaf alone, and for trees of the depths 2 and 3, with each of
// newerPlaces in turn in a later version. b is that block, and right judges an error.
func newerEach(t *testing.T, f func(t *testing.T, d *fakeDir, b fakeBlock, right func(error) bool)) {
	t.Helper()
	for _, sound := range []*fakeDir{
		fakeRandomDir(t, 100, 0, false),
		fakeRandomDir(t, 400, 2, false),
		fakeRandomDir(t, 500, 2, true),
		fakeRandomDir(t, 200, 3, false),
	} {
		for _, i := range newerPlaces(sound) {
			d := newerDir(t, sound, i)
			b := d.list[i]
			t.Run(d.what, func(t *testing.T) {
				f(t, d, b, func(err error) bool { return fakeMalformed(err, b.ref, RuleVersion) })
			})
		}
	}
}

// TestNewerGroup covers ADR 0067 §13, test 35, for Group: a name in the range of the newer
// block gives its error and no group, so it never looks like a name that is not there.
// Every other name is found.
func TestNewerGroup(t *testing.T) {
	newerEach(t, func(t *testing.T, d *fakeDir, b fakeBlock, right func(error) bool) {
		for _, hash := range readHashes(d, rand.New(rand.NewPCG(67, 35))) {
			d.hasher["not there"] = hash
			got, err := d.dirs.Group(context.Background(), d.root, "not there")
			if fakeIn(b.r, hash) {
				if !right(err) || len(got) != 0 {
					t.Fatalf("Group of the hash %#x = %+v, %v, want only the error of the newer block (ADR 0067 §3)", hash, got, err)
				}
				continue
			}
			if want := readGroup(d.entries, hash); err != nil || !slices.Equal(got, want) {
				t.Fatalf("Group of the hash %#x = %+v, %v, want %+v: the newer block is not on its way (ADR 0066 §9)", hash, got, err, want)
			}
		}
	})
}

// TestNewerAfter covers ADR 0067 §13, test 35, for After: a page that needs the newer block
// gives its error and no short page. Every other page is right, and so is a listing up to
// that block.
func TestNewerAfter(t *testing.T) {
	newerEach(t, func(t *testing.T, d *fakeDir, b fakeBlock, right func(error) bool) {
		for _, cookie := range readCookies(d, rand.New(rand.NewPCG(67, 35))) {
			got, err := d.dirs.After(context.Background(), d.root, cookie)
			if readNeeds(d, cookie)[b.ref] {
				if !right(err) || len(got.Entries) != 0 {
					t.Fatalf("After %#x = %+v, %v, want only the error of the newer block (ADR 0067 §3)", cookie, got, err)
				}
				continue
			}
			readWantPage(t, fmt.Sprintf("After %#x", cookie), got, err, readPage(d, cookie))
		}
		readDamagedListing(t, "a newer block", d, d.dirs, b, right)
	})
}

// TestNewerWalk covers ADR 0067 §13, test 35, for Walk: the newer block comes a second time
// with its error, and all blocks that are not below it still come.
func TestNewerWalk(t *testing.T) {
	newerEach(t, func(t *testing.T, d *fakeDir, b fakeBlock, right func(error) bool) {
		walkDamaged(t, "a newer block", d, d.dirs, d.fake, b, right)
	})
}

// newerNumbers replaces the numbers of the entries whose hash is in r, or of those whose
// hash is not. No such change needs a block that is not on its way (ADR 0066 §11).
func newerNumbers(entries []Entry, r Range, inside bool) []Change {
	var changes []Change
	for _, e := range entries {
		if fakeIn(r, e.Cookie>>7) == inside {
			changes = append(changes, cutSwap(e, cutNumber(e))...)
		}
	}
	return changes
}

// TestNewerSplice covers ADR 0067 §13, test 36, for a directory: changes in the range of the
// newer block give a *LostError with that range, and nothing to store. All other changes
// get through without a fetch of that block, and Check accepts the result.
func TestNewerSplice(t *testing.T) {
	newerEach(t, func(t *testing.T, d *fakeDir, b fakeBlock, right func(error) bool) {
		in, out := newerNumbers(d.entries, b.r, true), newerNumbers(d.entries, b.r, false)
		if len(in) == 0 {
			t.Fatalf("the newer block has no entry in its range %+v", b.r)
		}
		for _, tc := range []struct {
			what    string
			changes []Change
		}{
			{"one change in the range", in[:1]},
			{"all entries change", cutBatch(in, out)},
		} {
			root, list, err := d.dirs.Splice(context.Background(), d.root, tc.changes)
			var lost *LostError
			if !errors.As(err, &lost) {
				t.Fatalf("%s: Splice = %v, want a *LostError (ADR 0067 §3)", tc.what, err)
			}
			if lost.Join || !slices.Equal(lost.Ranges, []Range{b.r}) {
				t.Errorf("%s: Join is %v and Ranges are %+v, want false and only %+v (ADR 0066 §11)", tc.what, lost.Join, lost.Ranges, b.r)
			}
			if !right(lost.Err) || !right(err) {
				t.Errorf("%s: Splice = %v, want the error of the newer block (ADR 0067 §12)", tc.what, err)
			}
			if root != (Root{}) || len(list) != 0 {
				t.Errorf("%s: after the error there are %d blocks and the root %s, want none and the zero Root (ADR 0066 §11)", tc.what,
					len(list), cutShow(root))
			}
		}
		if len(out) == 0 {
			return
		}

		d.fake.reset()
		root, list, err := d.dirs.Splice(context.Background(), d.root, out)
		if err != nil {
			t.Fatalf("changes outside the range: Splice = %v, want nil (ADR 0066 §11)", err)
		}
		if err := d.dirs.Check(context.Background(), d.root, out, root, list); err != nil {
			t.Errorf("changes outside the range: Check = %v, want nil (ADR 0066 §11)", err)
		}
		if n := d.fake.fetched()[b.ref]; n != 0 {
			t.Errorf("changes outside the range: the newer block is fetched %d times, want never (ADR 0066 §11)", n)
		}
		d.fake.store(list)
		after := cutApply(d.entries, out)
		for _, c := range out {
			d.hasher["not there"] = c.Cookie >> 7
			got, err := d.dirs.Group(context.Background(), root, "not there")
			if want := readGroup(after, c.Cookie>>7); err != nil || !slices.Equal(got, want) {
				t.Fatalf("Group of the hash %#x after the changes = %+v, %v, want %+v (ADR 0066 §11)", c.Cookie>>7, got, err, want)
			}
		}
	})
}

// TestNewerCheck covers ADR 0067 §13, test 35, for Check: the new tree is right, and the
// newer block of the old tree is on the way to the change. Check gives the plain error of
// that block. It blames the bucket and not strata, so it is not ErrMismatch.
func TestNewerCheck(t *testing.T) {
	newerEach(t, func(t *testing.T, d *fakeDir, b fakeBlock, right func(error) bool) {
		changes := newerNumbers(d.entries, b.r, true)[:1]
		next, blocks := build(cutApply(d.entries, changes), d.l)
		var list []tree.Block
		for _, l := range blocksOf(t, next, blocks, d.l) {
			if p, there := d.blocks[l.ref]; !there {
				list = append(list, tree.Block{Ref: l.ref, Plaintext: blocks[l.ref]})
			} else if !bytes.Equal(p, blocks[l.ref]) {
				t.Fatalf("the old and the new tree have other bytes for %v", l.ref)
			}
		}
		slices.Reverse(list)

		err := d.dirs.Check(context.Background(), d.root, changes, next, list)
		var lost *LostError
		if !right(err) || errors.Is(err, ErrMismatch) || errors.As(err, &lost) {
			t.Errorf("Check = %v, want the plain error of the newer block (ADR 0066 §11, ADR 0067 §3)", err)
		}
	})
}
