package bucketfs

// Tests of Read and ReadLink, stage T2 of part P7c of ADR 0069, §3.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/vfs"
)

// testReadAnswer is what Read returned.
type testReadAnswer struct {
	data []byte
	eof  bool
	err  error
}

// testReadCall is a Read with a limit. One that waits for ever ends the test after testLimit.
func testReadCall(fs *testFS, c vfs.Caller, h vfs.Handle, off uint64, count uint32) testReadAnswer {
	fs.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan testReadAnswer, 1)
	go func() {
		data, eof, err := fs.Read(ctx, c, h, off, count)
		done <- testReadAnswer{data, eof, err}
	}()
	return testGet(fs.t, fmt.Sprintf("Read of %d bytes at %d returns", count, off), done)
}

// testReadLinkCall is a ReadLink with a limit.
func testReadLinkCall(fs *testFS, h vfs.Handle) (string, error) {
	fs.t.Helper()
	return testReadLinkIn(context.Background(), fs, h)
}

// testReadLinkIn is testReadLinkCall with a ctx of the caller.
func testReadLinkIn(ctx context.Context, fs *testFS, h vfs.Handle) (string, error) {
	fs.t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type answer struct {
		target string
		err    error
	}
	done := make(chan answer, 1)
	go func() {
		target, err := fs.ReadLink(ctx, h)
		done <- answer{target, err}
	}()
	a := testGet(fs.t, "ReadLink returns", done)
	return a.target, a.err
}

// testReadWant reads a range as the owner, and compares it with content, which is the whole file.
func testReadWant(fs *testFS, when string, h vfs.Handle, content []byte, off uint64, count uint32) {
	fs.t.Helper()
	size := uint64(len(content))
	from := min(off, size)
	to := from + min(uint64(count), size-from)
	want, wantEOF := content[from:to], to == size
	got := testReadCall(fs, testOwner, h, off, count)
	if got.err != nil {
		fs.t.Fatalf("Read of %d bytes at %d of %d %s = %v, want nil (ADR 0069 §3)", count, off, size, when, got.err)
	}
	if got.eof != wantEOF {
		fs.t.Errorf("Read of %d bytes at %d of %d %s has eof %v, want %v (ADR 0069 §3)", count, off, size, when, got.eof, wantEOF)
	}
	if bytes.Equal(got.data, want) {
		return
	}
	at := 0
	for at < len(want) && at < len(got.data) && got.data[at] == want[at] {
		at++
	}
	fs.t.Fatalf("Read of %d bytes at %d of %d %s gives %d bytes, want %d; the first %d are right (ADR 0069 §3)", count, off, size, when,
		len(got.data), len(want), at)
}

// testReadContent is the content of the stored file n of testReadOpen: three chunks, the last one short.
func testReadContent(n inode.Number) []byte { return testBytes(int(n), 3*int(testChunk)-100) }

// testReadOpen has the files 2 and 3, for their owner alone.
func testReadOpen(t *testing.T, change func(*Options)) *testFS {
	t.Helper()
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		for n := inode.Number(2); n <= 3; n++ {
			r := testRecord(vfs.TypeReg, 0)
			r.Mode = 0o600
			r.Tree = s.file(testReadContent(n))
			s.put(n, r)
		}
	})
	return testOpen(t, b, change)
}

// testReadDataKey says whether a key is that of a block of data.
func testReadDataKey(key string) bool { return strings.HasPrefix(key, "b/") }

// TestRead_AgainstModel covers ADR 0069 §3: after any changes, points and mounts, a range has the bytes of the file,
// and eof is true if the range ends at the end of the file or after it.
func TestRead_AgainstModel(t *testing.T) {
	const (
		operations = 600
		files      = 3
		chunk      = int(testChunk)
	)
	b := testMake(t, testChunk)
	fs := testOpen(t, b, nil)
	var numbers [files]inode.Number
	var handles [files]vfs.Handle
	var model [files][]byte
	for i := range files {
		numbers[i] = fs.add(inode.Root, fmt.Sprintf("file %d", i), testRecord(vfs.TypeReg, 0))
		handles[i] = fs.handle(numbers[i])
	}
	rng := rand.New(rand.NewPCG(69, 3))
	resize := func(p []byte, size int) []byte {
		if size <= len(p) {
			return slices.Clone(p[:size])
		}
		return append(slices.Clone(p), make([]byte, size-len(p))...)
	}
	for i := range operations {
		k := rng.IntN(files)
		n, what := numbers[k], ""
		switch op := rng.IntN(20); {
		case op < 11:
			off, length := rng.IntN(9*chunk), 1+rng.IntN(3*chunk)
			if rng.IntN(4) == 0 {
				off, length = rng.IntN(100), 1+rng.IntN(60) // a small file has no block of its own
			}
			p := testBytes(i, length)
			fs.step(func(s *change.Step) error { return s.Write(n, uint64(off), p) })
			model[k] = resize(model[k], max(len(model[k]), off+length))
			copy(model[k][off:], p)
			what = fmt.Sprintf("a write of %d bytes at %d", length, off)
		case op < 16:
			size := rng.IntN(11 * chunk)
			if rng.IntN(2) == 0 {
				size = rng.IntN(len(model[k]) + 1)
			}
			fs.step(func(s *change.Step) error { return s.Resize(n, uint64(size)) })
			model[k] = resize(model[k], size)
			what = fmt.Sprintf("a change of the size to %d", size)
		case op < 19:
			fs.flush()
			what = "a point"
		default:
			if err := fs.Close(context.Background()); err != nil {
				t.Fatalf("Close = %v, want nil (ADR 0069 §1)", err)
			}
			fs = testOpen(t, b, nil)
			what = "a new mount"
		}
		when := fmt.Sprintf("in file %d after operation %d, %s", k, i, what)
		size := len(model[k])
		testReadWant(fs, when, handles[k], model[k], 0, uint32(12*chunk))
		testReadWant(fs, when, handles[k], model[k], uint64(rng.IntN(size+chunk)), uint32(rng.IntN(3*chunk)))
		// A range that ends one byte before the end, at the end, or one byte after it.
		off := rng.IntN(size + 1)
		testReadWant(fs, when, handles[k], model[k], uint64(off), uint32(max(0, size-off-1+rng.IntN(3))))
		// One of whole chunks.
		testReadWant(fs, when, handles[k], model[k], uint64(rng.IntN(10)*chunk), uint32((1+rng.IntN(2))*chunk))
	}
}

// TestRead_CutAndGrown covers ADR 0069 §3: what a cut took away does not come back from the stored tree when the file
// grows again.
func TestRead_CutAndGrown(t *testing.T) {
	const cut = 5000 // inside chunk 1
	fs := testReadOpen(t, nil)
	h := fs.handle(2)
	stored := testReadContent(2)
	fs.step(func(s *change.Step) error { return s.Resize(2, cut) })
	testReadWant(fs, "after the cut", h, stored[:cut], 0, uint32(len(stored)))
	fs.step(func(s *change.Step) error { return s.Resize(2, uint64(len(stored)+5000)) })
	want := make([]byte, len(stored)+5000)
	copy(want, stored[:cut])
	testReadWant(fs, "after the cut and the growth", h, want, 0, uint32(len(want)))
	testReadWant(fs, "above the cut", h, want, cut, 3000)
	fs.flush()
	testReadWant(fs, "after the point", h, want, 0, uint32(len(want)))
}

// TestRead_FetchesOnlyTheGaps covers ADR 0069 §3: a chunk that the changes cover whole is not fetched.
func TestRead_FetchesOnlyTheGaps(t *testing.T) {
	fs := testReadOpen(t, nil)
	h := fs.handle(2)
	want := testReadContent(2)
	p := testBytes(100, int(testChunk))
	fs.step(func(s *change.Step) error { return s.Write(2, uint64(testChunk), p) })
	copy(want[testChunk:], p)
	for _, tc := range []struct {
		name  string
		off   uint64
		count uint32
		gets  int
	}{
		{"of the changed chunk", uint64(testChunk), testChunk, 0},
		{"of a part of the changed chunk", uint64(testChunk) + 100, 1000, 0},
		{"of all three chunks", 0, 3 * testChunk, 2},
		{"of the first two chunks", 0, 2 * testChunk, 1},
	} {
		before := fs.bucket.gets(testReadDataKey)
		testReadWant(fs, tc.name, h, want, tc.off, tc.count)
		if gets := fs.bucket.gets(testReadDataKey) - before; gets != tc.gets {
			t.Errorf("a read %s fetched %d blocks of data, want %d (ADR 0069 §3)", tc.name, gets, tc.gets)
		}
	}
}

// TestRead_EmptyAndPastTheEnd covers ADR 0069 §3: an empty range gives no bytes and fetches none.
func TestRead_EmptyAndPastTheEnd(t *testing.T) {
	fs := testReadOpen(t, nil)
	h, content := fs.handle(2), testReadContent(2)
	size := uint64(len(content))
	before := fs.bucket.gets(testReadDataKey)
	testReadWant(fs, "with nothing asked for", h, content, 0, 0)
	testReadWant(fs, "with nothing asked for", h, content, 5000, 0)
	testReadWant(fs, "with nothing asked for, at the end", h, content, size, 0)
	testReadWant(fs, "at the end", h, content, size, 100)
	testReadWant(fs, "after the end", h, content, size+5000, 100)
	if gets := fs.bucket.gets(testReadDataKey) - before; gets != 0 {
		t.Errorf("ranges without a byte fetched %d blocks of data, want none (ADR 0069 §3)", gets)
	}
}

// TestRead_HugeRange covers ADR 0069 §3: no offset and no count wraps.
func TestRead_HugeRange(t *testing.T) {
	fs := testReadOpen(t, nil)
	h, content := fs.handle(2), testReadContent(2)
	for _, off := range []uint64{math.MaxUint64, math.MaxUint64 - 50, math.MaxUint64 - 5000, math.MaxInt64, math.MaxInt64 + 1} {
		for _, count := range []uint32{1, 100, 8192, math.MaxUint32} {
			testReadWant(fs, "far after the end", h, content, off, count)
		}
	}
	testReadWant(fs, "with the largest count", h, content, 100, math.MaxUint32)
}

// TestRead_Policy covers ADR 0069 §3 and the contract of vfs.FS.Read: which objects can be read, and by whom.
func TestRead_Policy(t *testing.T) {
	fs := testReadOpen(t, nil)
	link := fs.handle(fs.addLink(inode.Root, "link", "target"))
	n := fs.add(inode.Root, "removed", testRecord(vfs.TypeReg, 0))
	removed := fs.handle(n)
	fs.step(func(s *change.Step) error {
		if err := s.Unlink(inode.Root, "removed"); err != nil {
			return err
		}
		return s.Free(n, inode.Root)
	})
	for _, when := range []string{"before the point", "after the point"} {
		for _, tc := range []struct {
			name   string
			caller vfs.Caller
			h      vfs.Handle
			want   vfs.Status
		}{
			{"a directory", testOwner, fs.Root(), vfs.ErrIsDir},
			{"a symlink", testOwner, link, vfs.ErrInval},
			{"a file of 0600 by another", testOther, fs.handle(2), vfs.ErrAcces},
			{"a removed file", testOwner, removed, vfs.ErrStale},
		} {
			if got := testReadCall(fs, tc.caller, tc.h, 0, 100); got.err != tc.want || len(got.data) != 0 {
				t.Errorf("Read of %s %s = %d bytes, %v, want none and %v (vfs.FS.Read, ADR 0069 §3)", tc.name, when, len(got.data), got.err, tc.want)
			}
		}
		if when == "before the point" {
			fs.flush()
		}
	}
}

// TestRead_StoreAway covers ADR 0069 §4 and §5: a read waits while the store is away, a cached file stays readable, and
// a lost block is an error.
func TestRead_StoreAway(t *testing.T) {
	fs := testReadOpen(t, func(o *Options) { o.CacheBytes = 8 * testMiB })
	cached, other := fs.handle(2), fs.handle(3)
	testReadWant(fs, "that fills the cache", cached, testReadContent(2), 0, 3*testChunk)
	fs.bucket.fail(testBlockKey, errors.New("503 Slow Down"))
	if got := testReadCall(fs, testOwner, other, 0, 3*testChunk); got.err != vfs.ErrJukebox || len(got.data) != 0 {
		t.Errorf("Read while the store is away = %d bytes, %v, want none and ErrJukebox (ADR 0069 §5)", len(got.data), got.err)
	}
	testReadWant(fs, "of a cached file while the store is away", cached, testReadContent(2), 0, 3*testChunk)
	testErrorsNoLine(fs, "while the store is away")

	fs.bucket.fail(nil, nil)
	key := fs.chunkKey(3, 1)
	repair := fs.bucket.lose(key)
	if got := testReadCall(fs, testOwner, other, 0, 3*testChunk); got.err != vfs.ErrIO || len(got.data) != 0 {
		t.Errorf("Read of a lost block = %d bytes, %v, want none and ErrIO (ADR 0069 §5)", len(got.data), got.err)
	}
	testLookupWantLine(fs, "a lost block of data", testErrorsLines(fs), testErrorsLostLine,
		map[string]string{"inode": "3", "reason": "missing", "block": key, "kind": "data"})
	testReadWant(fs, "beside the lost block", other, testReadContent(3), 0, testChunk)
	repair()
	testReadWant(fs, "after the repair", other, testReadContent(3), 0, 3*testChunk)
}

// TestRead_HasNoClock covers ADR 0069 §3 and its Assumption 10: a fetch that is slow and goes on is not cut.
func TestRead_HasNoClock(t *testing.T) {
	fs := testReadOpen(t, nil)
	h, chunk := fs.handle(2), testKey(fs.chunkKey(2, 1))
	before := fs.bucket.gets(chunk)
	release := fs.bucket.hang(chunk)
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan testReadAnswer, 1)
	go func() {
		data, eof, err := fs.Read(ctx, testOwner, h, 0, 3*testChunk)
		done <- testReadAnswer{data, eof, err}
	}()
	testUntil(t, "Read fetches the chunk", func() bool { return fs.bucket.gets(chunk) > before })
	fs.clock.set(time.Hour)
	select {
	case got := <-done:
		t.Fatalf("Read = %d bytes, %v, %v while its fetch goes on, want it to wait (ADR 0069 §3)", len(got.data), got.eof, got.err)
	case <-time.After(testPause):
	}
	release()
	got := testGet(t, "Read returns when its chunk has come", done)
	if got.err != nil || !got.eof || !bytes.Equal(got.data, testReadContent(2)) {
		t.Errorf("Read with a fetch of an hour = %d bytes, %v, %v, want the whole file, true and nil (ADR 0069 §3)", len(got.data), got.eof, got.err)
	}
}

// TestRead_OneView covers ADR 0069 §2 and §3: a read takes the changed bytes and the stored ones of one view. The file
// has A in both chunks, and an unstored B in the second one. While the Read waits, both chunks get C, and a point
// stores that.
func TestRead_OneView(t *testing.T) {
	const n inode.Number = 300 // in another block of the inode file than the root directory
	fill := func(value byte, chunks int) []byte { return bytes.Repeat([]byte{value}, chunks*int(testChunk)) }
	before, after := append(fill('A', 1), fill('B', 1)...), fill('C', 2)
	for _, tc := range []struct {
		name  string
		key   func(fs *testFS) string
		wants [][]byte
	}{
		{"while it waits for the record", func(fs *testFS) string { return fs.inodeKey(n) }, [][]byte{before, after}},
		{"while it waits for a chunk", func(fs *testFS) string { return fs.chunkKey(n, 0) }, [][]byte{before}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := testMake(t, testChunk)
			testStocked(t, b, func(s *testStock) {
				r := testRecord(vfs.TypeReg, 0)
				r.Tree = s.file(fill('A', 2))
				s.put(n, r)
			})
			fs := testOpen(t, b, nil)
			h, key := fs.handle(n), testKey(tc.key(fs))
			// This step sets no attributes, so a Read still fetches the record.
			fs.step(func(s *change.Step) error { return s.Write(n, uint64(testChunk), fill('B', 1)) })
			gets := b.gets(key)
			release := b.hang(key)
			defer release()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan testReadAnswer, 1)
			go func() {
				data, eof, err := fs.Read(ctx, testOwner, h, 0, 2*testChunk)
				done <- testReadAnswer{data, eof, err}
			}()
			testUntil(t, "Read begins the fetch that waits", func() bool { return b.gets(key) > gets })
			fs.step(func(s *change.Step) error { return s.Write(n, 0, fill('C', 2)) })
			fs.flush()
			release()
			got := testGet(t, "Read returns when its fetch has ended", done)
			if got.err != nil || !got.eof || !slices.ContainsFunc(tc.wants, func(want []byte) bool { return bytes.Equal(got.data, want) }) {
				first, second := byte(0), byte(0)
				if len(got.data) == 2*int(testChunk) {
					first, second = got.data[0], got.data[testChunk]
				}
				t.Errorf("Read = %d bytes that begin with %q and %q in the two chunks, %v, %v, want one of %d states of the file, whole (ADR 0069 §2)",
					len(got.data), first, second, got.eof, got.err, len(tc.wants))
			}
			testReadWant(fs, "after the point", h, after, 0, 2*testChunk)
		})
	}
}

// TestRead_OneMoment covers ADR 0069 §2: a read gives the bytes of one moment during the call, also beside a point.
// Half of the steps write the whole file, and the others one chunk. A state is the value of each chunk.
func TestRead_OneMoment(t *testing.T) {
	const (
		steps = 500
		every = 25 // steps for each point
		chunk = int(testChunk)
		size  = 3*chunk - 100
	)
	fs := testOpen(t, testMake(t, testChunk), nil)
	n := fs.add(inode.Root, "a file", testRecord(vfs.TypeReg, 0))
	h := fs.handle(n)
	length := func(i int) int { return min(chunk, size-i*chunk) }
	write := func(off, length int, value byte) {
		p := bytes.Repeat([]byte{value}, length)
		fs.step(func(s *change.Step) error { return s.Write(n, uint64(off), p) })
	}
	write(0, size, 1)
	state := [3]byte{1, 1, 1}
	history := &testLookupHistory[[3]byte]{states: [][3]byte{state}}
	finish := testLookupRun(t, 4, func() error {
		from := history.now()
		data, eof, err := fs.Read(context.Background(), testOwner, h, 0, uint32(size))
		if err != nil || len(data) != size || !eof {
			return fmt.Errorf("Read beside steps and points = %d bytes, %v, %v, want %d, true and nil (ADR 0069 §2)", len(data), eof, err, size)
		}
		var got [3]byte
		for i := range got {
			part := data[i*chunk : i*chunk+length(i)]
			got[i] = part[0]
			if at := slices.IndexFunc(part, func(v byte) bool { return v != part[0] }); at >= 0 {
				return fmt.Errorf("Read gives in chunk %d the value %d at 0 and %d at %d, want one value (ADR 0069 §2)", i, part[0], part[at], at)
			}
		}
		if seen := history.since(from); !slices.Contains(seen, got) {
			return fmt.Errorf("Read gives the values %v, want one of %v, which the file had during the call (ADR 0069 §2)", got, seen)
		}
		return nil
	})
	rng := rand.New(rand.NewPCG(69, 4))
	for i := range steps {
		value := byte(2 + i%250)
		off, count := 0, size
		if i%2 == 0 {
			state = [3]byte{value, value, value}
		} else {
			c := rng.IntN(3)
			off, count, state[c] = c*chunk, length(c), value
		}
		history.begin(state)
		write(off, count, value)
		history.end()
		if i%every == every-1 {
			fs.flush()
		}
	}
	finish()
}

// TestRead_BulkPermit covers ADR 0069 §4: a READ asks for a bulk permit, and a READLINK for one that is not.
func TestRead_BulkPermit(t *testing.T) {
	fs := testReadOpen(t, nil)
	link := fs.handle(fs.addLink(inode.Root, "link", strings.Repeat("t", 1000)))
	fs.flush()
	fs.permits.forget()
	testReadWant(fs, "with fetches", fs.handle(2), testReadContent(2), 0, 3*testChunk)
	testFetchWantPermits(fs, "a Read with fetches", []bool{true}, 1)
	if _, err := testReadLinkCall(fs, link); err != nil {
		t.Errorf("ReadLink = %v, want nil (ADR 0069 §3)", err)
	}
	testFetchWantPermits(fs, "a ReadLink with fetches", []bool{false}, 1)
	if _, err := testReadLinkCall(fs, fs.handle(2)); err != vfs.ErrInval {
		t.Errorf("ReadLink of a file = %v, want ErrInval (ADR 0069 §3)", err)
	}
	testFetchWantPermits(fs, "a ReadLink of a file", []bool{false}, 1)
	fs.bucket.fail(testBlockKey, errors.New("503 Slow Down"))
	if _, err := testReadLinkCall(fs, link); err != vfs.ErrJukebox {
		t.Errorf("ReadLink while the store is away = %v, want ErrJukebox (ADR 0069 §5)", err)
	}
	testFetchWantPermits(fs, "a ReadLink whose fetch fails", []bool{false}, 1)
	if got := testReadCall(fs, testOwner, fs.handle(2), 0, 3*testChunk); got.err != vfs.ErrJukebox {
		t.Errorf("Read while the store is away = %v, want ErrJukebox (ADR 0069 §5)", got.err)
	}
	testFetchWantPermits(fs, "a Read whose fetch fails", []bool{true}, 1)
}

// TestReadLink_Store covers ADR 0069 §5 for a target with a block of its own: the store is away, the block is lost, and
// the call has ended.
func TestReadLink_Store(t *testing.T) {
	fs := testReadOpen(t, nil)
	target := strings.Repeat("0123456789abcde/", 60) // 960 bytes, too many for the record
	n := fs.addLink(inode.Root, "link", target)
	fs.flush()
	h, key := fs.handle(n), fs.chunkKey(n, 0)
	fs.log.take()

	fs.bucket.fail(testKey(key), errors.New("503 Slow Down"))
	if got, err := testReadLinkCall(fs, h); err != vfs.ErrJukebox || got != "" {
		t.Errorf("ReadLink while the store is away = %q, %v, want nothing and ErrJukebox (ADR 0069 §5)", got, err)
	}
	testErrorsNoLine(fs, "while the store is away")
	fs.bucket.fail(nil, nil)

	repair := fs.bucket.lose(key)
	if got, err := testReadLinkCall(fs, h); err != vfs.ErrIO || got != "" {
		t.Errorf("ReadLink of a lost target = %q, %v, want nothing and ErrIO (ADR 0069 §5)", got, err)
	}
	testLookupWantLine(fs, "a lost target", testErrorsLines(fs), testErrorsLostLine,
		map[string]string{"inode": fmt.Sprint(uint64(n)), "reason": "missing", "block": key, "kind": "data"})
	repair()

	if got, err := testReadLinkIn(testErrorsEnded(), fs, h); err != vfs.ErrJukebox || got != "" {
		t.Errorf("ReadLink with a ctx that has ended = %q, %v, want nothing and ErrJukebox (ADR 0069 §5)", got, err)
	}
	testErrorsNoLine(fs, "after a call that has ended")
	if got, err := testReadLinkCall(fs, h); err != nil || got != target {
		t.Errorf("ReadLink after the repair = %d bytes, %v, want the target of %d bytes (ADR 0069 §5)", len(got), err, len(target))
	}
}

// TestReadLink covers ADR 0069 §3 and ADR 0029: a target is read whole, no permission is asked for, and no other
// object has one.
func TestReadLink(t *testing.T) {
	fs := testReadOpen(t, nil)
	targets := map[string]string{
		"short": "a/target",
		"block": strings.Repeat("long/", 100),
		"most":  strings.Repeat("0123456789abcde/", 256), // 4,096 bytes
	}
	links := make(map[string]vfs.Handle)
	for name, target := range targets {
		n := fs.addLink(inode.Root, name, target)
		// Nobody has a permission on it, and its owner is none of the callers.
		fs.step(func(s *change.Step) error {
			o, _, err := s.Object(n)
			if err != nil {
				return err
			}
			o.Record.Mode, o.Record.UID, o.Record.GID, o.Record.Change = 0, 9, 9, s.Counter()
			return s.SetRecord(n, o.Record)
		})
		links[name] = fs.handle(n)
	}
	for _, when := range []string{"before the point", "after the point"} {
		for name, h := range links {
			if got, err := testReadLinkCall(fs, h); err != nil || got != targets[name] {
				t.Errorf("ReadLink of %s %s = %d bytes, %v, want the target of %d bytes (ADR 0069 §3)", name, when, len(got), err, len(targets[name]))
			}
		}
		for what, h := range map[string]vfs.Handle{"a file": fs.handle(2), "a directory": fs.Root()} {
			if got, err := testReadLinkCall(fs, h); err != vfs.ErrInval || got != "" {
				t.Errorf("ReadLink of %s %s = %q, %v, want ErrInval (ADR 0069 §3)", what, when, got, err)
			}
		}
		if when == "before the point" {
			fs.flush()
		}
	}
}
