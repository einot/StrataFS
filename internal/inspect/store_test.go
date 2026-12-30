package inspect_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/inspect"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/tree"
	"strata/internal/volume"
)

// TestFetchTable is the first table of ADR 0070 §6, for test 7 of its §11. A row "a fault of strata" is not here:
// no bucket can make one.
func TestFetchTable(t *testing.T) {
	t.Parallel()
	// A block that is longer than the limit of its read is damaged (ADR 0063 §2).
	tooLarge := asError(fmt.Errorf("a store: %w", &store.TooLargeError{Size: 1 << 30, Max: 1 << 20}))
	for _, c := range []struct {
		name    string
		answers []answer // the last one stays
		kind    inspect.Kind
		err     error // of the finding
		gets    int   // with those that settle the place
	}{
		{"sound", []answer{asSound}, "", nil, 1},
		{"missing", []answer{asMissing}, inspect.KindMissing, nil, 2},
		{"newer", []answer{asNewer}, inspect.KindNewer, seal.ErrNewer, 1},
		{"damaged, then sound", []answer{asDamaged, asSound}, "", nil, 2},
		{"damaged, then missing", []answer{asDamaged, asMissing}, inspect.KindMissing, nil, 3},
		{"damaged, then newer", []answer{asDamaged, asNewer}, inspect.KindNewer, seal.ErrNewer, 2},
		{"an error, then sound", []answer{asError(errStore), asSound}, "", nil, 2},
		{"an error, then missing", []answer{asError(errStore), asMissing}, inspect.KindMissing, nil, 3},
		{"an error, then newer", []answer{asError(errStore), asNewer}, inspect.KindNewer, seal.ErrNewer, 2},
		{"damaged twice", []answer{asDamaged}, inspect.KindDamaged, nil, 4},
		{"too large, then sound", []answer{tooLarge, asSound}, "", nil, 2},
		{"too large twice", []answer{tooLarge}, inspect.KindDamaged, nil, 4},
		{"damaged, then an error", []answer{asDamaged, asError(errStore)}, inspect.KindUnchecked, errStore, 2},
		{"an error, then damaged", []answer{asError(errStore), asDamaged}, inspect.KindUnchecked, errStore, 2},
		{"two errors", []answer{asError(errStore), asError(errOther)}, inspect.KindUnchecked, errStore, 2},
	} {
		parallel(t, c.name, func(t *testing.T) {
			b := plainBucket(t, buildRich)
			epoch, v := b.epoch(), b.view()
			for _, isChunk := range []bool{true, false} {
				p, path, step := v.chunk(richChunks, 1), "/chunks", inspect.StepFiles
				if !isChunk {
					p, path, step = v.leaf(richSub, 0), "/sub", inspect.StepNames
				}
				what := fmt.Sprintf("a chunk %v", isChunk)
				f := b.open()
				b.script(p.key(), c.answers...)
				made := 0
				out := run(t, context.Background(), f, inspect.CheckOptions{Contents: true, Progress: func(now inspect.Progress) {
					// The gets count up to the begin of the next step. After it the block is sound again.
					if now.Step != step && now.Done == 0 && made == 0 {
						if made = gets(b.seen(), p.key()); made > 0 {
							b.script(p.key())
						}
					}
				}}, nil)
				b.script(p.key())
				if made == 0 {
					made = gets(b.seen(), p.key())
				}

				var want []inspect.Finding
				if c.kind != "" {
					want = append(want, p.finding(c.kind, epoch, c.err))
				}
				isDamage := c.kind == inspect.KindMissing || c.kind == inspect.KindDamaged
				if isDamage {
					want = append(want, pathOf(p.inode, path))
				}
				out.wantFindings(t, what, want...)
				if c.kind == "" || isDamage && isChunk {
					out.wantErr(t, what, nil)
				} else {
					out.wantErr(t, what, inspect.ErrIncomplete)
				}
				if made != c.gets {
					t.Errorf("%s: it was fetched %d times, want %d (ADR 0070 §6)", what, made, c.gets)
				}
			}
		})
	}
}

// refreshCase is a row of the table on Refresh in ADR 0070 §6.
type refreshCase struct {
	name    string
	answers []answer

	// err is what the run returns. isLine says that a batch still gives its line, and unchecked is
	// then the error of that line, or nil if it is that of the block.
	err       error
	isDamage  bool
	isLine    bool
	unchecked error
}

var refreshCases = []refreshCase{
	{name: "not found once", answers: []answer{asMissing, asSound}, isLine: true},
	{name: "damaged once", answers: []answer{asDamaged, asSound}, isLine: true},
	{name: "not found twice", answers: []answer{asMissing, asMissing, asSound}, err: store.ErrNotFound},
	{name: "damaged", answers: []answer{asDamaged}, isDamage: true},
}

// TestRefreshAtABatch is the table on Refresh in ADR 0070 §6 for a batch, for test 7 of its §11.
func TestRefreshAtABatch(t *testing.T) {
	t.Parallel()
	cases := append(slices.Clone(refreshCases), refreshCase{name: "an error of the store", answers: []answer{asError(errStore), asSound},
		err: inspect.ErrIncomplete, isLine: true, unchecked: errStore})
	for _, c := range cases {
		parallel(t, c.name, func(t *testing.T) {
			b := plainBucket(t, buildRich)
			epoch, p := b.epoch(), b.view().chunk(richChunks, 1)
			f := b.open()
			b.lose(p.key())
			b.script(fsinfoKey, c.answers...)
			out := run(t, context.Background(), f, inspect.CheckOptions{Contents: true}, nil)
			switch {
			case !c.isLine:
				// If the run ends in this way, the places of the batch give no line.
				out.wantFindings(t, c.name)
			case c.unchecked != nil:
				out.wantFindings(t, c.name, p.finding(inspect.KindUnchecked, anyEpoch, c.unchecked))
			default:
				out.wantFindings(t, c.name, p.finding(inspect.KindMissing, epoch, nil), pathOf(richChunks, "/chunks"))
			}
			if c.isDamage {
				if out.err == nil || !inspect.IsDamage(out.err) {
					t.Errorf("Check = %v, want an error that is damage (ADR 0070 §6)", out.err)
				}
				return
			}
			out.wantErr(t, c.name, c.err)
		})
	}

	parallel(t, "older", func(t *testing.T) {
		b := plainBucket(t, buildRich)
		old, err := b.object(fsinfoKey)
		must(t, "fsinfo", err)
		b.advance(1)
		p := b.view().chunk(richChunks, 1)
		f := b.open()
		b.lose(p.key())
		b.put(fsinfoKey, old)
		out := run(t, context.Background(), f, inspect.CheckOptions{Contents: true}, nil)
		out.wantErr(t, "an older fsinfo", inspect.ErrReplaced)
		out.wantFindings(t, "an older fsinfo")
	})
}

// TestRefreshAtTheLastLook is the same table for the last look.
func TestRefreshAtTheLastLook(t *testing.T) {
	t.Parallel()
	cases := append(slices.Clone(refreshCases[:2]), refreshCase{name: "damaged", answers: []answer{asDamaged}, isDamage: true},
		refreshCase{name: "an error of the store", answers: []answer{asError(errStore)}, err: errStore})
	for _, c := range cases {
		parallel(t, c.name, func(t *testing.T) {
			b := plainBucket(t, buildRich)
			f := b.open()
			b.script(fsinfoKey, c.answers...)
			out := run(t, context.Background(), f, inspect.CheckOptions{}, nil)
			out.wantFindings(t, c.name)
			if c.isDamage {
				if out.err == nil || !inspect.IsDamage(out.err) {
					t.Errorf("Check = %v, want an error that is damage (ADR 0070 §6)", out.err)
				}
				return
			}
			out.wantErr(t, c.name, c.err)
		})
	}

	parallel(t, "older", func(t *testing.T) {
		b := plainBucket(t, buildRich)
		old, err := b.object(fsinfoKey)
		must(t, "fsinfo", err)
		b.advance(1)
		f := b.open()
		b.put(fsinfoKey, old)
		out := run(t, context.Background(), f, inspect.CheckOptions{}, nil)
		out.wantErr(t, "an older fsinfo", inspect.ErrReplaced)
	})
}

// TestOneErrorAtEachRequest is the part of test 7 of ADR 0070 §11 with an error at each read of Open and at each
// later one.
func TestOneErrorAtEachRequest(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildRich)
	var count, failing atomic.Int64
	var failed atomic.Pointer[request]
	b.hook(func(_ context.Context, r request) error {
		if count.Add(1) != failing.Load() {
			return nil
		}
		failed.Store(&r)
		return errStore
	})
	fail := func(n int64) { count.Store(0); failing.Store(n); failed.Store(nil) }

	for n := int64(1); ; n++ {
		fail(n)
		_, d, err := openOn(t, reading{b}, nil)
		if failed.Load() == nil {
			must(t, "Open without an error", err)
			break
		}
		if n == 1 {
			// This read is for the Description alone. volume.Open reads the object again.
			if r := failed.Load(); r.verb != verbGet || r.key != configKey {
				t.Errorf("the first request of Open is %v, want a Get of strata-config (ADR 0070 §4)", *r)
			}
			if err != nil || d.Config == nil || !d.IsVerified || d.Info == nil {
				t.Errorf("the first request of Open failed: Open = %+v, %v, want all of the description and nil (ADR 0070 §4)", d, err)
			}
			continue
		}
		if !errors.Is(err, errStore) || inspect.IsDamage(err) {
			t.Errorf("the request %d of Open, %v, failed: Open = %v, want the error of the store and no damage (ADR 0070 §4)", n,
				*failed.Load(), err)
		}
	}

	fail(0)
	f := b.open()
	for _, contents := range []bool{false, true} {
		for n := int64(1); ; n++ {
			fail(n)
			out := run(t, context.Background(), f, inspect.CheckOptions{Contents: contents, Workers: 1}, nil)
			r := failed.Load()
			if r == nil {
				out.wantErr(t, "a run without an error", nil)
				break
			}
			what := fmt.Sprintf("Contents %v, an error at the request %d, %v", contents, n, *r)
			out.wantFindings(t, what)
			if r.isBlock() {
				// A second fetch finds the block sound.
				out.wantErr(t, what, nil)
			} else {
				out.wantErr(t, what, errStore)
			}
		}
	}
}

// buildLong makes a file of 100 chunks.
func buildLong(s *stock) {
	s.putFile(2, s.tree(content(1, 100*chunkSize)), 1)
	s.root(file("long", 2))
}

// TestStoreStopsAnswering is the part of test 7 of ADR 0070 §11 on 64 failures in a row.
func TestStoreStopsAnswering(t *testing.T) {
	t.Parallel()
	parallel(t, "64 in a row", func(t *testing.T) {
		b := plainBucket(t, buildLong)
		epoch, v := b.epoch(), b.view()
		f := b.open()
		// The damage is found before the store stops.
		b.lose(v.chunk(2, 0).key())
		b.hook(func(_ context.Context, r request) error {
			if strings.HasPrefix(r.key, "b/") && r.key != v.chunk(2, 0).key() {
				return errStore
			}
			return nil
		})
		out := run(t, context.Background(), f, inspect.CheckOptions{Contents: true, Workers: 1}, nil)
		out.wantErr(t, "64 failures", inspect.ErrNoAnswer)
		out.wantErr(t, "64 failures", errStore)
		out.wantFinding(t, "64 failures", v.chunk(2, 0).finding(inspect.KindMissing, epoch, nil))
		out.wantDamaged(t, "64 failures", true)
		if n := len(out.only(inspect.KindUnchecked)); n < 64 || n == 99 {
			t.Errorf("%d chunks are unchecked, want at least 64, and not all: the run ends then (ADR 0070 §6)", n)
		}
	})

	for _, c := range []struct {
		name string
		kind inspect.Kind
	}{{"a success between them", ""}, {"a chunk that is not found between them", inspect.KindMissing}} {
		parallel(t, c.name, func(t *testing.T) {
			b := plainBucket(t, buildLong)
			_, chunks := b.view().file(2)
			answered := map[string]bool{}
			for i := 0; i < len(chunks); i += 30 {
				answered[chunks[i].key()] = true
			}
			f := b.open()
			b.hook(func(_ context.Context, r request) error {
				if strings.HasPrefix(r.key, "b/") && r.isGet() {
					if !answered[r.key] {
						return errStore
					}
					if c.kind == inspect.KindMissing {
						return store.ErrNotFound
					}
				}
				return nil
			})
			out := run(t, context.Background(), f, inspect.CheckOptions{Contents: true, Workers: 1}, nil)
			out.wantErr(t, c.name, inspect.ErrIncomplete)
			if errors.Is(out.err, inspect.ErrNoAnswer) {
				t.Errorf("%s: Check = %v, want no ErrNoAnswer (ADR 0070 §6)", c.name, out.err)
			}
			if n, want := len(out.only(inspect.KindUnchecked)), len(chunks)-len(answered); n != want {
				t.Errorf("%s: %d chunks are unchecked, want %d (ADR 0070 §6)", c.name, n, want)
			}
		})
	}

	parallel(t, "a listing that fails", func(t *testing.T) {
		b := plainBucket(t, buildRich)
		epoch, node := b.epoch(), b.view().node(richChunks)
		f := b.open()
		b.lose(node.key())
		b.hook(func(_ context.Context, r request) error {
			if r.verb == verbList {
				return errStore
			}
			return nil
		})
		out := run(t, context.Background(), f, inspect.CheckOptions{}, nil)
		out.wantErr(t, "a listing that fails", errStore)
		// What was collected is settled first.
		out.wantFinding(t, "a listing that fails", node.finding(inspect.KindMissing, epoch, nil))
	})
}

// TestOneFailingObject has 1,500 places that name one chunk, and that chunk always fails. That is one failing block, and
// not a store that stops answering.
func TestOneFailingObject(t *testing.T) {
	t.Parallel()
	const places = 1500
	b := plainBucket(t, func(s *stock) {
		s.putFile(2, s.tree(bytes.Repeat(content(1, chunkSize), places)), 1)
		s.root(file("one", 2))
	})
	epoch, p := b.epoch(), b.view().chunk(2, 0)
	f := b.open()
	b.script(p.key(), asError(errStore))
	out := run(t, context.Background(), f, inspect.CheckOptions{Contents: true}, nil)
	out.wantErr(t, "one failing object", inspect.ErrIncomplete)
	if errors.Is(out.err, inspect.ErrNoAnswer) {
		t.Errorf("Check = %v, want no ErrNoAnswer (ADR 0070 §6)", out.err)
	}
	seen := map[uint64]bool{}
	for _, found := range out.findings {
		want := p.finding(inspect.KindUnchecked, epoch, errStore)
		want.Offset = found.Offset
		if !matches(found, want) || found.Offset%chunkSize != 0 || found.Offset >= places*chunkSize || seen[found.Offset] {
			t.Fatalf("there is the finding %+v, want one unchecked for each place (ADR 0070 §6)", found)
		}
		seen[found.Offset] = true
	}
	if len(seen) != places {
		t.Errorf("%d places are unchecked, want %d (ADR 0070 §6)", len(seen), places)
	}
}

// TestManyFetchesWithoutAnAnswer has fewer than 64 different blocks that fail, and more than 2,048 fetches in a row without
// an answer. The run ends then too (ADR 0070 §6).
//
// Two nodes are answered, and each answer ends the row. If the second one came when most places of the first file had
// failed, too few would be left for a row of 2,048. So no node is answered before two were asked for.
func TestManyFetchesWithoutAnAnswer(t *testing.T) {
	t.Parallel()
	const files = 4
	b := plainBucket(t, func(s *stock) {
		var names []dir.Entry
		for i := range files {
			n := inode.Number(2 + i)
			s.putFile(n, s.tree(bytes.Repeat(content(1, chunkSize), 1600+i)), 1)
			names = append(names, file(fmt.Sprint("file", i), n))
		}
		s.root(names...)
	})
	v := b.view()
	chunk := v.chunk(2, 0).key()
	nodes := map[string]bool{}
	for i := range files {
		nodes[v.node(inode.Number(2+i)).key()] = true
	}
	if len(nodes) != files {
		t.Fatalf("the files have %d different nodes, and the test needs %d", len(nodes), files)
	}

	f := b.open()
	var mu sync.Mutex
	answered, failed := 0, map[string]bool{}
	asked, twoAsked := map[string]bool{}, make(chan struct{})
	b.hook(func(ctx context.Context, r request) error {
		if !r.isBlock() {
			return nil
		}
		if nodes[r.key] {
			mu.Lock()
			if !asked[r.key] {
				asked[r.key] = true
				if len(asked) == 2 {
					close(twoAsked)
				}
			}
			mu.Unlock()
			select {
			case <-twoAsked:
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(limit / 4):
				t.Error("the nodes of two files were not asked for at the same time, and the test needs it")
			}
		}
		if r.key == chunk {
			select {
			case <-time.After(time.Millisecond):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		mu.Lock()
		defer mu.Unlock()
		if r.key != chunk && answered < 2 {
			if nodes[r.key] {
				answered++
			}
			return nil
		}
		failed[r.key] = true
		return errStore
	})
	out := run(t, context.Background(), f, inspect.CheckOptions{Contents: true, Workers: 32}, nil)
	out.wantErr(t, "no answer", inspect.ErrNoAnswer)
	out.wantErr(t, "no answer", errStore)
	mu.Lock()
	defer mu.Unlock()
	if answered != 2 || !failed[chunk] || len(failed) >= 64 {
		t.Errorf("%d nodes were answered and %d different blocks failed, and the test needs 2 and fewer than 64", answered, len(failed))
	}
}

// TestAnswerBetweenTwoRows has more than 2,048 fetches without an answer in all, and fewer in a row: the node of the
// second file is answered between them. So the run does not end early (ADR 0070 §6).
func TestAnswerBetweenTwoRows(t *testing.T) {
	t.Parallel()
	const first, second = 1500, 1501
	b := plainBucket(t, func(s *stock) {
		s.putFile(2, s.tree(bytes.Repeat(content(1, chunkSize), first)), 1)
		s.putFile(3, s.tree(bytes.Repeat(content(1, chunkSize), second)), 1)
		s.root(file("first", 2), file("second", 3))
	})
	epoch, v := b.epoch(), b.view()
	p := v.chunk(2, 0)
	if v.node(2).key() == v.node(3).key() || v.chunk(3, 0).key() != p.key() {
		t.Fatal("the test needs two files with different nodes and one chunk")
	}
	f := b.open()
	b.script(p.key(), asError(errStore))
	out := run(t, context.Background(), f, inspect.CheckOptions{Contents: true, Workers: 1}, nil)
	out.wantErr(t, "two rows", inspect.ErrIncomplete)
	if errors.Is(out.err, inspect.ErrNoAnswer) {
		t.Errorf("Check = %v, want no ErrNoAnswer (ADR 0070 §6)", out.err)
	}
	places := map[inode.Number]int{}
	for _, found := range out.findings {
		want := p.finding(inspect.KindUnchecked, epoch, errStore)
		want.Inode, want.Offset = found.Inode, found.Offset
		if !matches(found, want) {
			t.Fatalf("there is the finding %+v, want only an unchecked for each place (ADR 0070 §6)", found)
		}
		places[found.Inode]++
	}
	if places[2] != first || places[3] != second || len(places) != 2 {
		t.Errorf("the places that are unchecked are %v, want %d of the file 2 and %d of the file 3 (ADR 0070 §6)", places, first, second)
	}
}

// buildMalformedAndLong makes a file with a malformed node, which gives its line at once, and a file with this many
// different chunks.
func buildMalformedAndLong(chunks int) func(*stock) {
	return func(s *stock) {
		root := s.tree(content(2, 5000))
		root.Name = s.patchBlock(seal.KindIndirect, root.Name, offReserved, 1)
		s.putFile(2, root, 1)
		s.putFile(3, s.tree(content(1, chunks*chunkSize)), 1)
		s.root(file("malformed", 2), file("long", 3))
	}
}

// TestReportFailsAsTheStoreStops holds the first call of report until the step has ended with ErrNoAnswer. The error of
// report goes before that one, and after it there is no last look (ADR 0070 §6).
//
// The node of one file hangs, and the end of its context shows that the step has ended. So no chunk fails before that node
// was asked for and report is held.
//
// The step ends when a worker begins a fetch after 64 different blocks have failed. A worker that starts late with a chunk
// of the long file can be that one. But if all chunks were asked for before, none is left: a worker that met a failure
// waits for report, and begins no further fetch. For this case there is the late file. Its node is answered only after the
// failures, and the fetch of its first chunk then ends the step.
//
// A worker that had looked at its context before the step ended can still send its get of a block after the error of report.
// The context of that request ends too, so a get of a block counts only if its context stays alive. Every other request
// counts, also if its context has ended: a last look begins with fsinfo. No worker of the step sends one. Nothing is listed
// with Contents, only the last look asks with Head, and fsinfo is read before the last look only to settle a place that is
// missing or damaged. Here there is none: the chunks fail with an error of the store, and a malformed node is not settled.
func TestReportFailsAsTheStoreStops(t *testing.T) {
	t.Parallel()
	// The files are handed out by their numbers, so the long one comes last.
	const hanging, late, malformed, long inode.Number = 2, 3, 4, 5
	b := plainBucket(t, func(s *stock) {
		root := s.tree(content(2, 5000))
		root.Name = s.patchBlock(seal.KindIndirect, root.Name, offReserved, 1)
		s.putFile(malformed, root, 1)
		s.putFile(long, s.tree(content(1, 100*chunkSize)), 1)
		s.putFile(late, s.tree(content(3, 5000)), 1)
		s.putFile(hanging, s.tree(content(4, 5000)), 1)
		s.root(file("malformed", malformed), file("long", long), file("late", late), file("hanging", hanging))
	})
	v := b.view()
	lateNode, hangingNode := v.node(late).key(), v.node(hanging).key()
	isFailing := map[string]bool{}
	_, chunks := v.file(long)
	for _, p := range chunks {
		isFailing[p.key()] = true
	}

	f := b.open()
	reporting, asked, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var onceAsked, onceEnded sync.Once
	var isOver atomic.Bool // report is about to return its error
	var mu sync.Mutex
	var after []request // those that came after the error of report, without the gets of blocks whose context ended
	failures := map[string]int{}
	events := 0 // the requests that came, and the failures that were given
	// state gives how many different chunks failed twice, and the events.
	state := func() (failed, n int) {
		mu.Lock()
		defer mu.Unlock()
		for _, times := range failures {
			if times >= 2 {
				failed++
			}
		}
		return failed, events
	}
	b.hook(func(ctx context.Context, r request) error {
		if isOver.Load() {
			mu.Lock()
			isFirst := len(after) == 0
			mu.Unlock()
			if r.isBlock() && isFirst {
				// The context of a get that the ended step still sends can end a moment later.
				select {
				case <-ctx.Done():
				case <-time.After(limit / 12):
				}
			}
			if !r.isBlock() || ctx.Err() == nil {
				mu.Lock()
				after = append(after, r)
				mu.Unlock()
			}
			return ctx.Err()
		}
		mu.Lock()
		events++
		mu.Unlock()
		switch {
		case isFailing[r.key]:
			timer := time.NewTimer(limit / 2)
			defer timer.Stop()
			for _, first := range []<-chan struct{}{reporting, asked} {
				select {
				case <-first:
				case <-ctx.Done():
					return ctx.Err()
				case <-timer.C:
					return errStore
				}
			}
			mu.Lock()
			defer mu.Unlock()
			failures[r.key]++
			events++
			return errStore
		case r.key == lateNode:
			// The 64 failures must be counted before this answer, since an answer ends the row. No request shows that. So this
			// waits until nothing has happened in 200 looks. It counts looks and not the time, since on a busy machine this
			// goroutine then waits for its turn as the workers do.
			deadline := time.Now().Add(limit / 3)
			for quiet, before := 0, 0; quiet < 200; time.Sleep(time.Millisecond) {
				if ctx.Err() != nil || time.Now().After(deadline) {
					return ctx.Err()
				}
				failed, now := state()
				if failed < 64 || now != before {
					quiet, before = 0, now
				} else {
					quiet++
				}
			}
		case r.key == hangingNode:
			onceAsked.Do(func() { close(asked) })
			select {
			case <-ctx.Done():
				onceEnded.Do(func() { close(ended) })
				return ctx.Err()
			case <-time.After(limit * 3 / 4):
				return errStore
			}
		}
		return nil
	})

	errReport := errors.New("the report of this test fails")
	calls := 0
	// Each of the 100 chunks, and each of the other files, needs a worker of its own.
	out := run(t, context.Background(), f, inspect.CheckOptions{Contents: true, Workers: 128}, func(found inspect.Finding) error {
		calls++
		if calls > 1 {
			return errReport
		}
		if found.Kind != inspect.KindMalformed {
			t.Errorf("the first finding is %+v, and the test needs the malformed node", found)
		}
		close(reporting)
		select {
		case <-ended:
		case <-time.After(limit / 2):
			failed, _ := state()
			t.Errorf("the step did not end while report was held, and %d different chunks failed twice. The test needs 64 that are "+
				"counted before the late node is answered, a fetch after that, and the end of the context of the node that hangs", failed)
		}
		isOver.Store(true)
		return errReport
	})
	if out.err != errReport {
		t.Errorf("Check = %v, want the error of report as it is (ADR 0070 §6)", out.err)
	}
	if calls != 1 {
		t.Errorf("report was called %d times, want never again after its error (ADR 0070 §3)", calls)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(after) != 0 {
		t.Errorf("after the error of report there are the requests %v, want none but gets of blocks whose context has ended: no last "+
			"look, and no further step (ADR 0070 §6)", after)
	}
}

// The objects of buildOutside.
const (
	outside     inode.Number = 20
	itsParent   inode.Number = 21
	firstLater  inode.Number = 30
	laterPlaces              = 100
)

// buildOutside makes a directory whose only name is outside its parent, in the root directory. later makes what is
// read after that.
func buildOutside(later func(*stock) []dir.Entry) func(*stock) {
	return func(s *stock) {
		s.directory(outside, itsParent)
		s.directory(itsParent, inode.Root)
		s.root(append(later(s), folder("outside", outside), folder("parent", itsParent))...)
	}
}

// TestEntryBeforeAnEarlyEnd reads the name of a directory outside its parent, and then the store stops. The run ends in
// StepNames, before all names are known, and the entry still has its line (ADR 0070 §5).
func TestEntryBeforeAnEarlyEnd(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildOutside(func(s *stock) []dir.Entry {
		var names []dir.Entry
		for i := range laterPlaces {
			n := firstLater + inode.Number(i)
			s.directory(n, inode.Root, file(longName(i), 2))
			names = append(names, folder(fmt.Sprint("later", i), n))
		}
		s.putFile(2, tree.Root{}, laterPlaces)
		return names
	}))
	epoch, v := b.epoch(), b.view()
	f := b.open()
	for i := range laterPlaces {
		b.script(v.leaf(firstLater+inode.Number(i), 0).key(), asError(errStore))
	}
	// One worker reads the root directory first.
	out := run(t, context.Background(), f, inspect.CheckOptions{Workers: 1}, nil)
	out.wantErr(t, "an early end", inspect.ErrNoAnswer)
	out.wantFinding(t, "an early end", entryOf(epoch, inode.Root, "outside", outside, "parent"))
	if n := out.ran(inspect.StepFiles); n != 0 {
		t.Errorf("the step %q ran, and the test needs an end in %q", inspect.StepFiles, inspect.StepNames)
	}
}

// TestEntryBeforeAFullTable is the same with a table of objects that is full in StepNames. An object with more than 30
// names takes more of it (ADR 0070 §8), and that is not known before its names are read. So the least MaxTable with
// which each object has one name is too small for the same objects if some have 31.
func TestEntryBeforeAFullTable(t *testing.T) {
	t.Parallel()
	const shared, names = 20, 31
	build := func(isShared bool) func(*stock) {
		return buildOutside(func(s *stock) []dir.Entry {
			var entries []dir.Entry
			for i := range shared * names {
				n := firstLater + 1 + inode.Number(i)
				s.putFile(n, tree.Root{}, 1)
				if isShared {
					n = firstLater + 1 + inode.Number(i/names)
				}
				entries = append(entries, file(fmt.Sprint("name", i), n))
			}
			s.directory(firstLater, inode.Root, entries...)
			return []dir.Entry{folder("later", firstLater)}
		})
	}
	isFull := func(out outcome) bool {
		return slices.ContainsFunc(out.findings, func(found inspect.Finding) bool { return matches(found, unchecked(tableText)) })
	}
	b := plainBucket(t, build(false))
	f := b.open()
	least, enough := int64(0), int64(1<<20)
	for enough-least > 1 {
		middle := (least + enough) / 2
		if isFull(run(t, context.Background(), f, inspect.CheckOptions{Workers: 1, MaxTable: middle}, nil)) {
			least = middle
		} else {
			enough = middle
		}
	}

	b = plainBucket(t, build(true))
	out := b.check(inspect.CheckOptions{Workers: 1, MaxTable: enough})
	if !isFull(out) {
		t.Fatalf("a MaxTable of %d is not full in %q, and the test needs it", enough, inspect.StepNames)
	}
	out.wantErr(t, "a full table", inspect.ErrIncomplete)
	out.wantCounted(t, "a full table", false)
	out.lines().wantFindings(t, "a full table", unchecked(tableText), entryOf(b.epoch(), inode.Root, "outside", outside, "parent"))
}

// buildHalves makes a large directory with two leaves. The second leaf has one of the two names of a file, and the
// only name of a directory in which there is a further one.
func buildHalves(s *stock) {
	const both, below, inner inode.Number = 20, 21, 22
	var entries []dir.Entry
	hasFirst, hasSecond, hasBelow := false, false, false
	others := uint32(0)
	for i := range bigNames {
		name := longName(i)
		isSecond := s.sealer.DirHash(name)>>55 == 1
		switch {
		case !isSecond && !hasFirst:
			hasFirst = true
			entries = append(entries, file(name, both))
		case isSecond && !hasSecond:
			hasSecond = true
			entries = append(entries, file(name, both))
		case isSecond && !hasBelow:
			hasBelow = true
			entries = append(entries, folder(name, below))
		default:
			others++
			entries = append(entries, file(name, richMany))
		}
	}
	if !hasFirst || !hasSecond || !hasBelow {
		s.t.Fatal("the names do not lie in both halves of the hashes, and the test needs it")
	}
	s.putFile(both, s.tree(content(1, 50)), 2)
	s.putFile(richMany, s.tree(content(2, 50)), others)
	s.directory(below, richBig, folder("inner", inner))
	s.directory(inner, below)
	s.directory(richBig, inode.Root, entries...)
	s.root(folder("big", richBig))
}

// TestUnreadLeaf is the part of test 7 of ADR 0070 §11 on the counts: what is below a leaf that was not read is a guess,
// and gives no line.
func TestUnreadLeaf(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildHalves)
	sound := b.check(inspect.CheckOptions{})
	sound.wantErr(t, "before the fault", nil)
	sound.wantFindings(t, "before the fault")
	sound.wantCounted(t, "before the fault", true)
	epoch, p := b.epoch(), b.view().leaf(richBig, 1)
	want := func(what string, out outcome, err error) {
		t.Helper()
		out.wantErr(t, what, inspect.ErrIncomplete)
		out.wantFindings(t, what, p.finding(inspect.KindUnchecked, epoch, err))
		out.wantCounted(t, what, false)
		out.wantDamaged(t, what, false)
	}

	b.script(p.key(), asError(errStore))
	want("only errors of the store", b.check(inspect.CheckOptions{}), errStore)
	b.script(p.key())

	// The leaf is gone when StepNames reads it, and is back at the GET of fsinfo that Refresh makes.
	repair := func() {}
	b.hook(func(_ context.Context, r request) error {
		if r.key == fsinfoKey {
			repair()
		}
		return nil
	})
	out := b.check(inspect.CheckOptions{Progress: atBegin(inspect.StepNames, func() { repair = b.lose(p.key()) })})
	want("gone, and back before it is settled", out, soundText)
}

// TestUncheckedAndThenGone is the part of test 7 of ADR 0070 §11 on a later step: a place that was unchecked gives a second
// line once it is gone.
func TestUncheckedAndThenGone(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildRich)
	epoch, p := b.epoch(), b.view().inodeBlock(1)
	f := b.open()
	b.script(p.key(), asError(errStore))
	out := run(t, context.Background(), f, inspect.CheckOptions{Progress: atBegin(inspect.StepNames, func() {
		b.script(p.key())
		b.lose(p.key())
	})}, nil)
	out.wantErr(t, "unchecked, and then gone", inspect.ErrIncomplete)
	out.wantFindings(t, "unchecked, and then gone", p.finding(inspect.KindUnchecked, epoch, errStore),
		p.finding(inspect.KindMissing, epoch, nil))
	out.wantDamaged(t, "unchecked, and then gone", true)
	out.wantCounted(t, "unchecked, and then gone", false)
}

// TestBucketGoesAway is test 8 of ADR 0070 §11: the bucket, fsinfo or strata-config goes away in each step.
func TestBucketGoesAway(t *testing.T) {
	t.Parallel()
	const (
		allGone = bucketName + ": the filesystem was in the bucket when the check began, and is gone now"
		oneGone = " was in the bucket when the check began, and is gone now; restore it from a copy"
	)
	for _, c := range []struct {
		name   string
		remove func(*bucket)
		text   string
		isLost bool
	}{
		{"the objects", (*bucket).empty, allGone, false},
		{"the bucket", func(b *bucket) {
			b.empty()
			b.hook(func(context.Context, request) error { return store.ErrNotFound })
		}, allGone, false},
		{"all but a foreign object", func(b *bucket) {
			b.empty()
			b.put("b/photo.jpg", []byte("x"))
		}, allGone, false},
		{"fsinfo", func(b *bucket) { b.lose(fsinfoKey) }, bucketName + ": " + fsinfoKey + oneGone, true},
		{"strata-config", func(b *bucket) { b.lose(configKey) }, bucketName + ": " + configKey + oneGone, true},
	} {
		for _, step := range []inspect.Step{inspect.StepRecords, inspect.StepNames, inspect.StepFiles, inspect.StepList, inspect.StepLook,
			inspect.StepPaths} {
			parallel(t, fmt.Sprintf("%s in %q", c.name, step), func(t *testing.T) {
				b := plainBucket(t, buildRich)
				// With a chunk that is gone, every step runs.
				b.lose(b.view().chunk(richChunks, 1).key())
				isGone := false
				out := b.check(inspect.CheckOptions{Progress: atBegin(step, func() {
					isGone = true
					c.remove(b)
				})})
				if !isGone {
					t.Fatalf("the step %q did not run, and the test needs it", step)
				}
				if c.name == "the bucket" && (step == inspect.StepFiles || step == inspect.StepList) {
					// The listing of StepList fails too, and its error can go first.
					if out.err == nil {
						t.Error("Check = nil, want an error (ADR 0070 §6)")
					}
					return
				}
				if out.err == nil || out.err.Error() != c.text {
					t.Errorf("Check = %v, want %q (ADR 0070 §6)", out.err, c.text)
				}
				if errors.Is(out.err, volume.ErrLost) != c.isLost || inspect.IsDamage(out.err) != c.isLost {
					t.Errorf("Check = %v, want it to match volume.ErrLost: %v (ADR 0070 §6)", out.err, c.isLost)
				}
			})
		}
	}

	// A block under m/ shows as well that the filesystem is still there.
	for _, step := range []inspect.Step{inspect.StepRecords, inspect.StepNames, inspect.StepFiles} {
		parallel(t, fmt.Sprintf("strata-config in %q, with no block under b/", step), func(t *testing.T) {
			b := plainBucket(t, func(s *stock) {
				s.putFile(2, s.tree(content(1, 50)), 1)
				s.root(file("inline", 2))
			})
			hasMetadata := false
			for key := range b.snapshot() {
				if strings.HasPrefix(key, "b/") {
					t.Fatalf("there is the block %s, and the test needs none under b/", key)
				}
				hasMetadata = hasMetadata || strings.HasPrefix(key, "m/")
			}
			if !hasMetadata {
				t.Fatal("there is no block under m/, and the test needs one")
			}
			out := b.check(inspect.CheckOptions{Progress: atBegin(step, func() { b.lose(configKey) })})
			if want := bucketName + ": " + configKey + oneGone; out.err == nil || out.err.Error() != want {
				t.Errorf("Check = %v, want %q (ADR 0070 §6)", out.err, want)
			}
			if !errors.Is(out.err, volume.ErrLost) {
				t.Errorf("Check = %v, want it to match volume.ErrLost (ADR 0070 §6)", out.err)
			}
		})
	}

	// The third row: the listing of the last look fails.
	parallel(t, "another error of the listing", func(t *testing.T) {
		b := plainBucket(t, buildRich)
		out := b.check(inspect.CheckOptions{Contents: true, Progress: atBegin(inspect.StepFiles, func() {
			b.lose(configKey)
			b.hook(func(_ context.Context, r request) error {
				if r.verb == verbList {
					return errStore
				}
				return nil
			})
		})})
		out.wantErr(t, "a listing that fails", errStore)
		if errors.Is(out.err, volume.ErrLost) {
			t.Errorf("Check = %v, want it not to match volume.ErrLost (ADR 0070 §6)", out.err)
		}
	})

	// An object that is not found once has not gone away.
	parallel(t, "strata-config is not found once", func(t *testing.T) {
		b := plainBucket(t, buildRich)
		f := b.open()
		var isAsked atomic.Bool
		b.hook(func(_ context.Context, r request) error {
			if r.key == configKey && !isAsked.Swap(true) {
				return store.ErrNotFound
			}
			return nil
		})
		out := run(t, context.Background(), f, inspect.CheckOptions{}, nil)
		out.wantErr(t, "not found once", nil)
		if !isAsked.Load() {
			t.Error("the last look did not ask for strata-config (ADR 0070 §6)")
		}
	})
}
