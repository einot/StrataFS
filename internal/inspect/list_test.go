package inspect_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"strata/internal/inode"
	"strata/internal/inspect"
	"strata/internal/tree"
)

// listings gives the requests that list chunks. The last look at the bucket asks for one key, and is none of them.
func listings(requests []request) []request {
	var lists []request
	for _, r := range requests {
		if r.verb == verbList && strings.HasPrefix(r.key, "b/") && r.max != 1 {
			lists = append(lists, r)
		}
	}
	return lists
}

// addForeign puts n small objects in the bucket that have the key of a chunk, and that no file names. With an empty
// prefix they are spread over all parts of the listing.
func addForeign(b *bucket, prefix string, n int) {
	for i := range n {
		part := prefix
		if part == "" {
			part = fmt.Sprintf("%02x", i%256)
		}
		// The names begin with zeros after the prefix, so a real chunk of the part comes after them.
		b.put(fmt.Sprintf("b/%s%062x", part, i), []byte{0})
	}
}

// TestPageSize covers ADR 0070 §8, a listing: how many keys each call asks for.
func TestPageSize(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		objects int
		memory  int64
		workers int
		page    int // of the parts, or 0 if the first call has all
	}{
		{10_001, 1 << 29, 32, 3_000},
		{10_001, 1 << 30, 32, 6_000},
		{10_001, 1 << 29, 1, 10_000},
		{5_000, 1 << 30, 32, 0},
		{5_000, 1 << 29, 32, 0},
	} {
		parallel(t, fmt.Sprintf("%d objects, Memory %d, Workers %d", c.objects, c.memory, c.workers), func(t *testing.T) {
			b := plainBucket(t, buildRich)
			addForeign(b, "", c.objects)
			out := b.check(inspect.CheckOptions{Memory: c.memory, Workers: c.workers})
			out.wantErr(t, "a listing", nil)
			out.wantFindings(t, "a listing")

			lists := listings(b.seen())
			if len(lists) == 0 {
				t.Fatal("there is no listing of the chunks (ADR 0070 §5)")
			}
			if first := lists[0]; first.key != "b/" || first.after != "" || first.max != 10_000 {
				t.Errorf("the first listing is %+v, want 10,000 keys under b/ (ADR 0070 §8)", first)
			}
			parts := map[string]bool{}
			for _, r := range lists[1:] {
				if len(r.key) != len("b/00") || r.max != c.page {
					t.Errorf("there is the listing %+v, want one of a part with %d keys (ADR 0070 §8)", r, c.page)
				}
				parts[r.key] = true
			}
			want := 256
			if c.page == 0 {
				want = 0
			}
			if len(parts) != want {
				t.Errorf("%d parts were listed, want %d (ADR 0070 §8)", len(parts), want)
			}
		})
	}
}

// TestListingInParts has more objects than the first call gives, and a part of the listing with two pages. The chunk of
// that part is on its second page.
func TestListingInParts(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildRich)
	epoch, gone := b.epoch(), b.view().chunk(richChunks, 1)
	part := gone.key()[:len("b/00")]
	addForeign(b, "", 7_000)
	addForeign(b, part[len("b/"):], 3_100)
	// With this memory a page of a part has 3,000 keys.
	o := inspect.CheckOptions{Memory: 1 << 29}

	out := b.check(o)
	out.wantErr(t, "all chunks", nil)
	out.wantFindings(t, "all chunks")
	hasSecond := false
	for _, r := range listings(b.seen()) {
		hasSecond = hasSecond || r.key == part && r.after != ""
	}
	if !hasSecond {
		t.Errorf("the part %s has no second page, and the test needs one", part)
	}
	last := inspect.Progress{}
	for _, p := range out.progress {
		if p.Step == inspect.StepList {
			last = p
		}
	}
	if last.Pass != 1 || last.Done != 256 {
		t.Errorf("the last progress of %q is %+v, want 256 parts in the pass 1 (ADR 0070 §3)", inspect.StepList, last)
	}

	repair := b.lose(gone.key())
	out = b.check(o)
	out.wantErr(t, "a lost chunk", nil)
	out.wantFindings(t, "a lost chunk", gone.finding(inspect.KindMissing, epoch, nil), pathOf(richChunks, "/chunks"))
	repair()

	f := b.open()
	b.hook(func(_ context.Context, r request) error {
		if r.verb == verbList && r.key == part {
			return errStore
		}
		return nil
	})
	out = run(t, context.Background(), f, o, nil)
	out.wantErr(t, "an error of one part", errStore)
	out.wantFindings(t, "an error of one part")
}

// TestSuspectThatIsSound has a chunk that the listing does not have and that a GET finds (ADR 0070 §5).
func TestSuspectThatIsSound(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		build func(*stock)
		n     inode.Number
		index int
		want  func(p place, epoch uint64) []inspect.Finding
	}{
		{"with the right length", buildRich, richChunks, 1, func(place, uint64) []inspect.Finding { return nil }},
		{"with the wrong length", buildWrongLength, wrongLength, 0, func(p place, epoch uint64) []inspect.Finding {
			return []inspect.Finding{p.finding(inspect.KindMalformed, epoch, rule{tree: tree.RuleLeaf}), pathOf(p.inode, "/wrong")}
		}},
	} {
		parallel(t, c.name, func(t *testing.T) {
			b := plainBucket(t, c.build)
			p := b.view().chunk(c.n, c.index)
			b.hidden = map[string]bool{p.key(): true}
			out := b.check(inspect.CheckOptions{})
			out.wantErr(t, c.name, nil)
			out.wantFindings(t, c.name, c.want(p, b.epoch())...)
			if out.ran(inspect.StepLook) == 0 {
				t.Errorf("the step %q did not run (ADR 0070 §5)", inspect.StepLook)
			}
			if n := gets(b.seen(), p.key()); n == 0 || n > 1 && c.n == richChunks {
				t.Errorf("the chunk was fetched %d times, want once (ADR 0070 §6)", n)
			}
		})
	}
}
