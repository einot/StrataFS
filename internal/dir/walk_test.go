package dir

// Walk: test 18 of ADR 0066 §12, the rest of its paragraph in §11, and the part of test 22
// for this method.
//
// Spec: ADR 0066 §9 (RuleHash), §11 (Item and Walk) and §12 (tests 18, 20 and 22), in
// docs/adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md,
// and ADR 0064 §11 and §12 for ctx, block.ErrClosed, an error of visit and panics, in
// docs/adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"runtime"
	"slices"
	"testing"

	"strata/internal/block"
)

// walkTrees is a directory in the Leaf form, and trees of each depth.
func walkTrees(t testing.TB) []*fakeDir {
	t.Helper()
	return slices.DeleteFunc(fakeForms(t), func(d *fakeDir) bool { return len(d.list) == 0 })
}

// walkStep is one call of visit that a walk must make.
type walkStep struct {
	b fakeBlock

	// read is true for the second item of a leaf, with its entries, and bad for the
	// second item of a bad block.
	read, bad bool
}

// walkWant is the calls of visit for the tree of d, and the blocks that are fetched. bad is
// the bad block, or the zero Ref. What is below a refused or a bad node is left out.
func walkWant(d *fakeDir, descend func(fakeBlock) bool, bad block.Ref) (steps []walkStep, fetched map[block.Ref]int) {
	fetched = make(map[block.Ref]int)
	var closed []fakeBlock
	for _, b := range d.list {
		if slices.ContainsFunc(closed, func(c fakeBlock) bool { return b.level < c.level && fakeIn(c.r, b.r.Start) }) {
			continue
		}
		steps = append(steps, walkStep{b: b})
		if !descend(b) {
			closed = append(closed, b)
			continue
		}
		fetched[b.ref] = 1
		switch {
		case b.ref == bad:
			steps = append(steps, walkStep{b: b, bad: true})
			closed = append(closed, b)
		case b.level == 0:
			steps = append(steps, walkStep{b: b, read: true})
		}
	}
	return steps, fetched
}

// walkAll descends everywhere.
func walkAll(fakeBlock) bool {
	return true
}

// walkRun walks d with dirs, and gives all items. visit says what is to be done for the
// call with this number, counted from 0.
func walkRun(ctx context.Context, d *fakeDir, dirs *Dirs, visit func(n int, item Item) (bool, error)) ([]Item, error) {
	var items []Item
	err := dirs.Walk(ctx, d.root, func(item Item) (bool, error) {
		items = append(items, item)
		return visit(len(items)-1, item)
	})
	return items, err
}

// walkFollow makes the visit of walkRun that descends as descend says.
func walkFollow(d *fakeDir, descend func(fakeBlock) bool) func(int, Item) (bool, error) {
	at := make(map[block.Ref]fakeBlock)
	for _, b := range d.list {
		at[b.ref] = b
	}
	return func(_ int, item Item) (bool, error) {
		b, ok := at[item.Ref]
		return ok && descend(b), nil
	}
}

// walkCheck compares the items of a walk with the steps that it must make. right judges the
// Err of a bad block.
func walkCheck(t *testing.T, what string, items []Item, steps []walkStep, right func(error) bool) {
	t.Helper()
	for i, item := range items {
		if i >= len(steps) {
			t.Fatalf("%s: the walk gives %d items, want %d. The first one too many is %+v (ADR 0066 §11)", what, len(items), len(steps), item)
		}
		s := steps[i]
		sum := item.Sum
		if s.b.top {
			// The record does not hold the number of children of a top node, so this
			// test does not compare it.
			sum.Nodes = s.b.sum.Nodes
		}
		if item.Ref != s.b.ref || item.Level != s.b.level || item.Range != s.b.r || sum != s.b.sum {
			t.Fatalf("%s: item %d has the Ref %v, the level %d, the range %+v and the sum %+v, want %v, %d, %+v and %+v (ADR 0066 §11)", what, i,
				item.Ref, item.Level, item.Range, item.Sum, s.b.ref, s.b.level, s.b.r, s.b.sum)
		}
		if s.bad {
			if !right(item.Err) {
				t.Fatalf("%s: item %d has the Err %v, want that of the bad block %v (ADR 0066 §11)", what, i, item.Err, s.b.ref)
			}
			if len(item.Entries) != 0 {
				t.Fatalf("%s: item %d has %d entries beside its Err, want none: the leaf is bad as a whole (ADR 0066 §11)", what, i,
					len(item.Entries))
			}
			continue
		}
		if item.Err != nil {
			t.Fatalf("%s: item %d, a sound block of level %d, has the Err %v, want nil (ADR 0066 §11)", what, i, item.Level, item.Err)
		}
		var entries []Entry
		if s.read {
			entries = s.b.entries
		}
		if !slices.Equal(item.Entries, entries) {
			t.Fatalf("%s: item %d has the entries %+v, want %+v: an item comes first without its content (ADR 0066 §11)", what, i,
				item.Entries, entries)
		}
	}
	if len(items) < len(steps) {
		t.Fatalf("%s: the walk gives %d items, want %d. The next one is a block of level %d for %+v (ADR 0066 §11)", what, len(items),
			len(steps), steps[len(items)].b.level, steps[len(items)].b.r)
	}
}

// walkFetched checks which blocks were fetched, each once, and one at a time.
func walkFetched(t *testing.T, what string, f *fakeBlocks, want map[block.Ref]int) {
	t.Helper()
	if got := f.fetched(); !maps.Equal(got, want) {
		t.Fatalf("%s: the walk fetches %v, want each of these once: %v (ADR 0066 §11)", what, got, want)
	}
	if n := f.most(); n > 1 {
		t.Fatalf("%s: the walk has %d fetches at one time, want 1 (ADR 0064 §11)", what, n)
	}
}

// TestWalk covers ADR 0066 §12, test 18: every block once, a node before what is below it,
// ascending. A block that visit refuses is not fetched, and hides what is below it.
func TestWalk(t *testing.T) {
	for _, d := range walkTrees(t) {
		run := func(what string, descend func(fakeBlock) bool) {
			t.Helper()
			what = d.what + ", " + what
			d.fake.reset()
			items, err := walkRun(context.Background(), d, d.dirs, walkFollow(d, descend))
			if err != nil {
				t.Fatalf("%s: Walk = %v, want nil (ADR 0066 §11)", what, err)
			}
			steps, fetched := walkWant(d, descend, block.Ref{})
			walkCheck(t, what, items, steps, nil)
			walkFetched(t, what, d.fake, fetched)
		}
		run("everything", walkAll)
		run("nothing", func(fakeBlock) bool { return false })
		run("no leaf, as the mark of v0.4", func(b fakeBlock) bool { return b.level > 0 })
		for seed := range uint64(20) {
			rng := rand.New(rand.NewPCG(18, seed))
			refused := make(map[block.Ref]bool)
			for _, b := range d.list {
				refused[b.ref] = rng.IntN(4) == 0
			}
			run(fmt.Sprintf("a random part, seed 18, %d", seed), func(b fakeBlock) bool { return !refused[b.ref] })
		}
	}
}

// TestWalkAgain covers ADR 0066 §11: "When an item comes again, descend is not looked at."
// visit returns false for each item that comes again, with entries or with Err, and the
// walk goes on as if it had returned true.
func TestWalkAgain(t *testing.T) {
	first := func(_ int, item Item) (bool, error) { return len(item.Entries) == 0 && item.Err == nil, nil }
	for _, d := range walkTrees(t) {
		items, err := walkRun(context.Background(), d, d.dirs, first)
		if err != nil {
			t.Fatalf("%s: Walk = %v, want nil (ADR 0066 §11)", d.what, err)
		}
		steps, _ := walkWant(d, walkAll, block.Ref{})
		walkCheck(t, d.what, items, steps, nil)

		for _, b := range d.list {
			what := fmt.Sprintf("%s, with the block of level %d for %+v spoiled", d.what, b.level, b.r)
			f, right := d.damaged(b.ref, fakeSpoiled)
			items, err := walkRun(context.Background(), d, d.over(t, f), first)
			if err != nil {
				t.Fatalf("%s: Walk = %v, want nil after visit took the Err (ADR 0066 §11)", what, err)
			}
			steps, _ := walkWant(d, walkAll, b.ref)
			walkCheck(t, what, items, steps, right)
		}
	}
}

// walkInlineSteps is the two items of an inline directory: like those of a leaf, with the
// zero Ref and the range Ω.
func walkInlineSteps(d *fakeDir, bad bool) []walkStep {
	b := fakeBlock{r: tripOmega, sum: tripSumOf(d.entries), entries: d.entries}
	return []walkStep{{b: b}, {b: b, read: !bad, bad: bad}}
}

// TestWalkInline covers ADR 0066 §11: "An inline directory gives an item as a leaf does,
// first without Entries and then with them or with Err, but nothing is fetched."
func TestWalkInline(t *testing.T) {
	d := fakeForms(t)[1]
	steps := walkInlineSteps(d, false)
	for _, tc := range []struct {
		what   string
		visits []bool // what visit returns for the first and the second item
		items  int
	}{
		{"descend twice", []bool{true, true}, 2},
		{"descend, and not again", []bool{true, false}, 2},
		{"no descend", []bool{false, true}, 1},
	} {
		what := d.what + ", " + tc.what
		// An item too many gets false, and walkCheck reports it.
		items, err := walkRun(context.Background(), d, d.dirs, func(n int, _ Item) (bool, error) {
			return n < len(tc.visits) && tc.visits[n], nil
		})
		if err != nil {
			t.Fatalf("%s: Walk = %v, want nil (ADR 0066 §11)", what, err)
		}
		walkCheck(t, what, items, steps[:tc.items], nil)
	}

	// ctx is looked at before each call of visit (ADR 0064 §11), so also before the second.
	for at, want := range []error{context.Canceled, nil} {
		ctx, cancel := context.WithCancel(context.Background())
		items, err := walkRun(ctx, d, d.dirs, func(n int, _ Item) (bool, error) {
			if n == at {
				cancel()
			}
			return true, nil
		})
		cancel()
		what := fmt.Sprintf("%s, with a ctx that ends in call %d of visit", d.what, at)
		if err != want {
			t.Fatalf("%s: Walk = %v, want %v itself (ADR 0064 §11)", what, err, want)
		}
		walkCheck(t, what, items, steps[:at+1], nil)
	}

	// A wrong name comes with Err, wherever it is. The walk has no error of its own, unless
	// visit gives one.
	right := func(err error) bool { return fakeMalformed(err, block.Ref{}, RuleHash) }
	stop := errors.New("visit stops at the wrong name")
	for i, victim := range d.entries {
		hash := d.hasher[victim.Name]
		d.hasher[victim.Name] = fakeOtherHash(hash)
		for _, want := range []error{nil, stop} {
			what := fmt.Sprintf("%s, with a wrong name in entry %d, and visit returns %v for the Err", d.what, i, want)
			items, err := walkRun(context.Background(), d, d.dirs, func(_ int, item Item) (bool, error) {
				if item.Err != nil {
					return true, want
				}
				return true, nil
			})
			if err != want {
				t.Fatalf("%s: Walk = %v, want %v itself (ADR 0066 §11)", what, err, want)
			}
			walkCheck(t, what, items, walkInlineSteps(d, true), right)
		}
		d.hasher[victim.Name] = hash
	}
	walkFetched(t, d.what, d.fake, map[block.Ref]int{})
}

// TestWalkEmpty covers ADR 0066 §11: "An empty directory gives no item, and Walk returns
// nil, also if ctx has ended."
func TestWalkEmpty(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	d := fakeForms(t)[0]
	for _, ctx := range []context.Context{context.Background(), ended} {
		items, err := walkRun(ctx, d, d.dirs, func(int, Item) (bool, error) { return true, nil })
		if err != nil || len(items) != 0 {
			t.Errorf("%s: Walk with a ctx whose Err is %v gives the items %+v and %v, want none and nil (ADR 0066 §11)", d.what, ctx.Err(),
				items, err)
		}
	}
	walkFetched(t, d.what, d.fake, map[block.Ref]int{})
}

// TestWalkMalformedRoot covers ADR 0064 §11, to which ADR 0066 §11 refers: a malformed root
// ends the call before any item, also with an ended ctx.
func TestWalkMalformedRoot(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for _, d := range fakeForms(t) {
		for _, ctx := range []context.Context{context.Background(), ended} {
			bad := *d
			bad.root.Depth = 4
			items, err := walkRun(ctx, &bad, d.dirs, func(int, Item) (bool, error) { return true, nil })
			if !fakeMalformed(err, block.Ref{}, RuleRootDepth) || len(items) != 0 {
				t.Errorf("%s: Walk of a root with the depth 4 gives %d items and %v, want none and RuleRootDepth (ADR 0064 §11)", d.what,
					len(items), err)
			}
		}
		walkFetched(t, d.what, d.fake, map[block.Ref]int{})
	}
}

// walkDamaged walks d with the bad block b. First visit takes the Err, and all others still
// come. Then it returns an error for it, which ends the walk.
func walkDamaged(t *testing.T, what string, d *fakeDir, dirs *Dirs, f *fakeBlocks, b fakeBlock, right func(error) bool) {
	t.Helper()
	steps, fetched := walkWant(d, walkAll, b.ref)
	f.reset()
	items, err := walkRun(context.Background(), d, dirs, walkFollow(d, walkAll))
	if err != nil {
		t.Fatalf("%s: Walk = %v, want nil after visit took the Err (ADR 0066 §11)", what, err)
	}
	walkCheck(t, what, items, steps, right)
	walkFetched(t, what, f, fetched)

	stop := errors.New("visit stops at the bad block")
	items, err = walkRun(context.Background(), d, dirs, func(_ int, item Item) (bool, error) {
		if item.Err != nil {
			return true, stop
		}
		return true, nil
	})
	if err != stop {
		t.Fatalf("%s: Walk = %v, want the error of visit itself (ADR 0064 §11)", what, err)
	}
	last := slices.IndexFunc(steps, func(s walkStep) bool { return s.bad })
	walkCheck(t, what+", with an error of visit", items, steps[:last+1], right)
}

// TestWalkDamage covers ADR 0066 §11 and §12, test 18: one bad block among many comes with
// Err, and all others still come.
func TestWalkDamage(t *testing.T) {
	for _, d := range walkTrees(t) {
		for _, b := range d.list {
			for _, how := range fakeDamages {
				what := fmt.Sprintf("%s, with the block of level %d for %+v %s", d.what, b.level, b.r, how)
				f, right := d.damaged(b.ref, how)
				walkDamaged(t, what, d, d.over(t, f), f, b, right)
			}
		}
	}
}

// TestWalkHash covers ADR 0066 §9, §11 and §12, test 20: Walk checks the hash of every entry.
// In turn each entry has a name with another hash. "A leaf with a wrong name is bad as a
// whole", so its second item has Err and no entries.
func TestWalkHash(t *testing.T) {
	for _, d := range walkTrees(t) {
		for _, b := range d.leaves() {
			for i, victim := range b.entries {
				hash := d.hasher[victim.Name]
				d.hasher[victim.Name] = fakeOtherHash(hash)
				what := fmt.Sprintf("%s, with a wrong name in entry %d of the leaf for %+v", d.what, i, b.r)
				walkDamaged(t, what, d, d.dirs, d.fake, b, func(err error) bool { return fakeMalformed(err, b.ref, RuleHash) })
				d.hasher[victim.Name] = hash
			}
		}
	}
}

// TestWalkVisitError covers ADR 0064 §11: an error of visit ends the walk at each call, and
// Walk returns it unchanged. descend is then not looked at.
func TestWalkVisitError(t *testing.T) {
	stop := errors.New("visit stops")
	for _, d := range walkTrees(t) {
		steps, _ := walkWant(d, walkAll, block.Ref{})
		for at := range steps {
			d.fake.reset()
			before := 0
			items, err := walkRun(context.Background(), d, d.dirs, func(n int, _ Item) (bool, error) {
				if n == at {
					before = len(d.fake.fetched())
					return true, stop
				}
				return true, nil
			})
			what := fmt.Sprintf("%s, with an error of visit in call %d", d.what, at)
			if err != stop {
				t.Fatalf("%s: Walk = %v, want that error itself (ADR 0064 §11)", what, err)
			}
			walkCheck(t, what, items, steps[:at+1], nil)
			if after := len(d.fake.fetched()); after != before {
				t.Fatalf("%s: Walk fetches %d blocks after it, want none (ADR 0064 §11)", what, after-before)
			}
		}
	}
}

// TestWalkEndingErrors covers ADR 0064 §11: a *block.Error goes to visit, unless it matches
// block.ErrClosed. Any other error of Fetch ends the walk. The type decides, so a timeout of
// the store goes to visit.
func TestWalkEndingErrors(t *testing.T) {
	for _, d := range walkTrees(t) {
		for _, b := range d.list {
			for _, tc := range []struct {
				what string
				err  error
				ends bool
			}{
				{"a *block.Error for a closed layer", &block.Error{Op: "fetch", Ref: b.ref, Err: fmt.Errorf("%w: gone", block.ErrClosed)}, true},
				{"block.ErrClosed itself", block.ErrClosed, true},
				{"an error of no known type", errors.New("no *block.Error"), true},
				{"a timeout of the store", &block.Error{Op: "fetch", Ref: b.ref, Err: context.DeadlineExceeded}, false},
			} {
				what := fmt.Sprintf("%s, with %s for the block of level %d for %+v", d.what, tc.what, b.level, b.r)
				f := newFakeBlocks()
				f.put(d.blocks)
				f.fail(b.ref, tc.err)
				right := func(err error) bool { return err == tc.err }
				dirs := d.over(t, f)
				if !tc.ends {
					walkDamaged(t, what, d, dirs, f, b, right)
					continue
				}
				items, err := walkRun(context.Background(), d, dirs, walkFollow(d, walkAll))
				if err != tc.err {
					t.Fatalf("%s: Walk = %v, want that error itself (ADR 0064 §11)", what, err)
				}
				steps, _ := walkWant(d, walkAll, b.ref)
				last := slices.IndexFunc(steps, func(s walkStep) bool { return s.bad })
				walkCheck(t, what, items, steps[:last], nil)
			}
		}
	}
}

// walkDeaf is a fake whose Fetch does not look at ctx, as a hit in the cache of the block
// layer (ADR 0063). It ends the ctx of the walk in the fetch of one block.
type walkDeaf struct {
	*fakeBlocks
	ref    block.Ref
	cancel context.CancelFunc
}

func (w walkDeaf) Fetch(_ context.Context, r block.Ref) ([]byte, error) {
	if r == w.ref {
		w.cancel()
	}
	return w.fakeBlocks.Fetch(context.Background(), r)
}

// TestWalkContext covers ADR 0066 §12, test 22, by ADR 0064 §11: ctx is looked at directly
// before each call of visit, and an ended one gives the bare ctx.Err().
func TestWalkContext(t *testing.T) {
	for _, d := range fakeForms(t)[1:] {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		d.fake.reset()
		items, err := walkRun(ctx, d, d.dirs, func(int, Item) (bool, error) { return true, nil })
		if err != context.Canceled || len(items) != 0 {
			t.Errorf("%s: Walk with an ended ctx gives %d items and %v, want none and context.Canceled itself (ADR 0064 §11)", d.what,
				len(items), err)
		}
		walkFetched(t, d.what, d.fake, map[block.Ref]int{})
	}

	for _, d := range walkTrees(t) {
		before := runtime.NumGoroutine()
		steps, _ := walkWant(d, walkAll, block.Ref{})

		// It ends in a call of visit. In the last one, it changes nothing.
		for at := range steps {
			ctx, cancel := context.WithCancel(context.Background())
			items, err := walkRun(ctx, d, d.dirs, func(n int, _ Item) (bool, error) {
				if n == at {
					cancel()
				}
				return true, nil
			})
			cancel()
			what := fmt.Sprintf("%s, with a ctx that ends in call %d of %d of visit", d.what, at, len(steps))
			want := context.Canceled
			if at == len(steps)-1 {
				want = nil
			}
			if err != want {
				t.Fatalf("%s: Walk = %v, want %v itself (ADR 0064 §11)", what, err, want)
			}
			walkCheck(t, what, items, steps[:at+1], nil)
		}

		// It ends in a fetch: one that gives ctx.Err(), one that gives the block all the
		// same, and one that gives a bad block. The damage is then not given.
		for _, b := range d.list {
			last := slices.IndexFunc(steps, func(s walkStep) bool { return s.b.ref == b.ref })
			spoiled, _ := d.damaged(b.ref, fakeSpoiled)
			for _, how := range []string{"a fetch that heeds it", "a fetch that does not", "a fetch of a bad block"} {
				ctx, cancel := context.WithCancel(context.Background())
				dirs := d.dirs
				switch how {
				case "a fetch that heeds it":
					d.fake.onFetch(func(_ context.Context, r block.Ref) {
						if r == b.ref {
							cancel()
						}
					})
				case "a fetch that does not":
					dirs = d.over(t, walkDeaf{fakeBlocks: d.fake, ref: b.ref, cancel: cancel})
				default:
					dirs = d.over(t, walkDeaf{fakeBlocks: spoiled, ref: b.ref, cancel: cancel})
				}
				items, err := walkRun(ctx, d, dirs, func(int, Item) (bool, error) { return true, nil })
				d.fake.onFetch(nil)
				cancel()
				what := fmt.Sprintf("%s, with a ctx that ends in %s, of level %d for %+v", d.what, how, b.level, b.r)
				if err != context.Canceled {
					t.Fatalf("%s: Walk = %v, want context.Canceled itself (ADR 0064 §11)", what, err)
				}
				walkCheck(t, what, items, steps[:last+1], nil)
			}
		}
		fakeNoGoroutines(t, d.what, before)
	}
}

// TestWalkPanic covers ADR 0066 §12, test 22, by ADR 0064 §11: a panic of Fetch or of visit
// reaches the caller with its value, and no goroutine is left.
func TestWalkPanic(t *testing.T) {
	for _, d := range walkTrees(t) {
		before := runtime.NumGoroutine()
		steps, _ := walkWant(d, walkAll, block.Ref{})
		for _, b := range d.list {
			value := new(int)
			d.fake.onFetch(func(_ context.Context, r block.Ref) {
				if r == b.ref {
					panic(value)
				}
			})
			got := fakeCaught(func() {
				items, err := walkRun(context.Background(), d, d.dirs, walkFollow(d, walkAll))
				t.Errorf("%s: Walk returned %d items and %v, want the panic of a fetch (ADR 0064 §11)", d.what, len(items), err)
			})
			d.fake.onFetch(nil)
			if got != any(value) {
				t.Errorf("%s: Walk panics with %v, want the value of the panic of Fetch (ADR 0064 §11)", d.what, got)
			}
		}
		for at := range steps {
			value := new(int)
			got := fakeCaught(func() {
				items, err := walkRun(context.Background(), d, d.dirs, func(n int, _ Item) (bool, error) {
					if n == at {
						panic(value)
					}
					return true, nil
				})
				t.Errorf("%s: Walk returned %d items and %v, want the panic of visit (ADR 0064 §11)", d.what, len(items), err)
			})
			if got != any(value) {
				t.Errorf("%s: Walk panics with %v, want the value of the panic of visit (ADR 0064 §11)", d.what, got)
			}
		}
		fakeNoGoroutines(t, d.what, before)
	}
}
