package inspect_test

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"strings"
	"testing"

	"strata/internal/inspect"
	"strata/internal/seal"
	"strata/internal/store"
)

// kindsOfFilesystem are those that a sound one can be.
var kindsOfFilesystem = []struct {
	name        string
	secret      []byte
	compression seal.Compression
}{
	{"plain", nil, seal.CompressionNone},
	{"plain with deflate", nil, seal.CompressionDeflate},
	{"encrypted", secretOf(1), seal.CompressionNone},
	{"encrypted with deflate", secretOf(1), seal.CompressionDeflate},
}

// TestSoundFilesystem is test 1 of ADR 0070 §11: a sound filesystem gives no finding and nil.
func TestSoundFilesystem(t *testing.T) {
	t.Parallel()
	for _, kind := range kindsOfFilesystem {
		for _, isRich := range []bool{false, true} {
			parallel(t, fmt.Sprintf("%s, with files %v", kind.name, isRich), func(t *testing.T) {
				b := newBucket(t, kind.secret, kind.compression)
				want := inspect.Result{Objects: 1, IsCounted: true, HasAllPaths: true}
				if isRich {
					b.edit(buildRich)
					want.Objects, want.Chunks = richObjects, richPlaces
				}
				want.Epoch = b.epoch()
				for _, contents := range []bool{false, true} {
					what := fmt.Sprintf("Contents %v", contents)
					out := b.check(inspect.CheckOptions{Contents: contents})
					out.wantErr(t, what, nil)
					out.wantFindings(t, what)
					out.wantResult(t, what, want)
				}
			})
		}
	}
}

// TestDefaultMaxNames has the default of MaxNames, which run else makes small.
func TestDefaultMaxNames(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildRich)
	want := inspect.Result{Epoch: b.epoch(), Objects: richObjects, Chunks: richPlaces, IsCounted: true, HasAllPaths: true}
	out := b.check(inspect.CheckOptions{MaxNames: -1})
	out.wantErr(t, "the default", nil)
	out.wantFindings(t, "the default")
	out.wantResult(t, "the default", want)
}

// TestSecondCheck checks one Filesystem more than once, also after the state has moved on (ADR 0070 §5).
func TestSecondCheck(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildRich)
	epoch, gone := b.epoch(), b.view().chunk(richChunks, 1)
	want := inspect.Result{Epoch: epoch, Objects: richObjects, Chunks: richPlaces, IsCounted: true, HasAllPaths: true}
	f := b.open()
	check := func(what string, findings ...inspect.Finding) {
		t.Helper()
		out := run(t, context.Background(), f, inspect.CheckOptions{}, nil)
		out.wantErr(t, what, nil)
		out.wantFindings(t, what, findings...)
		out.wantResult(t, what, want)
	}
	check("the first check")
	check("the second check")
	repair := b.lose(gone.key())
	check("without a chunk", gone.finding(inspect.KindMissing, epoch, nil), pathOf(richChunks, "/chunks"))
	check("without a chunk, again", gone.finding(inspect.KindMissing, epoch, nil), pathOf(richChunks, "/chunks"))

	// The state that Open found leaves fsinfo, and the newest one still names the chunk.
	b.edit(func(s *stock) { s.putLink(richLink, "another target") })
	b.advance(moved)
	check("after a move", gone.finding(inspect.KindMissing, b.epoch(), nil), pathOf(richChunks, "/chunks"))
	repair()
	check("after a move, and sound again")
}

// localCopy puts the objects in a new directory.
func localCopy(t testing.TB, objects map[string][]byte) *store.Local {
	t.Helper()
	s, err := store.NewLocal(t.TempDir())
	must(t, "NewLocal", err)
	for key, p := range objects {
		must(t, "Put of "+key, s.Put(context.Background(), key, p))
	}
	return s
}

// TestSoundDirectory is the case of test 1 of ADR 0070 §11 over a local bucket, which §8 lists in another way.
// A chunk that is gone shows that the listing is looked at.
func TestSoundDirectory(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildRich)
	epoch, gone := b.epoch(), b.view().chunk(richChunks, 1)
	sound := b.snapshot()
	b.lose(gone.key())
	broken := b.snapshot()

	for _, isReadOnly := range []bool{false, true} {
		parallel(t, fmt.Sprintf("read-only %v", isReadOnly), func(t *testing.T) {
			open := func(objects map[string][]byte) *inspect.Filesystem {
				var bk inspect.Bucket = localCopy(t, objects)
				if isReadOnly {
					bk = store.ReadOnly{Store: localCopy(t, objects)}
				}
				return mustOpenOn(t, bk, nil)
			}
			for _, contents := range []bool{false, true} {
				o := inspect.CheckOptions{Contents: contents}
				out := run(t, context.Background(), open(sound), o, nil)
				out.wantErr(t, "a sound directory", nil)
				out.wantFindings(t, "a sound directory")
				out.wantResult(t, "a sound directory",
					inspect.Result{Epoch: epoch, Objects: richObjects, Chunks: richPlaces, IsCounted: true, HasAllPaths: true})

				out = run(t, context.Background(), open(broken), o, nil)
				out.wantErr(t, "a directory without a chunk", nil)
				out.wantFindings(t, "a directory without a chunk", gone.finding(inspect.KindMissing, epoch, nil),
					pathOf(richChunks, "/chunks"))
			}
		})
	}
}

// TestRequests is test 12 of ADR 0070 §11: what a check without a finding asks the bucket.
func TestRequests(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildRich)
	v := b.view()
	nodes := map[string]bool{}
	for _, n := range []place{v.node(richChunks), v.node(richHoles), v.node(richBelow)} {
		nodes[n.key()] = true
	}

	mustOpenOn(t, reading{b}, nil)
	if made := b.seen(); len(made) > 8 {
		t.Errorf("Open made %d requests, %v, want at most 8 (ADR 0070 §7)", len(made), made)
	}

	for _, o := range []inspect.CheckOptions{{}, {MaxNames: 1, MaxLists: 100}, {Contents: true}} {
		what := fmt.Sprintf("Contents %v, MaxNames %d", o.Contents, o.MaxNames)
		// The requests of each step. StepList runs within StepFiles, and its requests are listings.
		steps := map[inspect.Step][]request{}
		var step inspect.Step
		o.Progress = func(p inspect.Progress) {
			if p.Done != 0 || p.Step == step {
				return
			}
			steps[step] = append(steps[step], b.seen()...)
			if p.Step != inspect.StepList {
				step = p.Step
			}
		}
		out := b.check(o)
		steps[step] = append(steps[step], b.seen()...)
		out.wantErr(t, what, nil)
		out.wantFindings(t, what)

		all := map[string]int{}
		lists := 0
		for step, requests := range steps {
			metadata := map[string]int{}
			for _, r := range requests {
				switch {
				case r.verb == verbList:
					lists++
				case r.isGet() && strings.HasPrefix(r.key, "b/") && !o.Contents:
					t.Errorf("%s: %v fetched the chunk %s, want none fetched (ADR 0070 §5)", what, step, r.key)
				case r.isGet() && strings.HasPrefix(r.key, "m/"):
					metadata[r.key]++
					all[r.key]++
				}
			}
			for key, n := range metadata {
				if n > 1 {
					t.Errorf("%s: %q fetched %s %d times, want once (ADR 0070 §11)", what, step, key, n)
				}
			}
		}
		if len(steps[inspect.StepFiles]) == 0 {
			t.Errorf("%s: %q made no request, so this test shows nothing", what, inspect.StepFiles)
		}
		for key := range nodes {
			if all[key] != 1 {
				t.Errorf("%s: the node %s of a file was fetched %d times, want once (ADR 0070 §5)", what, key, all[key])
			}
		}
		if (lists == 0) != o.Contents {
			t.Errorf("%s: %d listings, want them only without Contents (ADR 0070 §5)", what, lists)
		}
	}
}

// TestNothingIsWritten is test 13 of ADR 0070 §11. reading has only the methods of inspect.Bucket, and every test
// here gives it. The objects are the same before and after.
func TestNothingIsWritten(t *testing.T) {
	t.Parallel()
	for _, isSound := range []bool{true, false} {
		b := plainBucket(t, buildRich)
		if !isSound {
			v := b.view()
			b.lose(v.chunk(richChunks, 0).key())
			b.lose(v.node(richBelow).key())
			b.change(v.leaf(richSub, 0).key(), damaged)
		}
		before := b.snapshot()
		for _, contents := range []bool{false, true} {
			out := b.check(inspect.CheckOptions{Contents: contents})
			out.wantDamaged(t, "a check", !isSound)
			if !maps.EqualFunc(before, b.snapshot(), bytes.Equal) {
				t.Errorf("sound %v, Contents %v: the check changed the objects (ADR 0070 §3)", isSound, contents)
			}
		}
	}
}
