package bucketfs

// Tests of Write, part P7e of ADR 0069, §6 and §7. The contract is the comment of vfs.FS.Write.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/vfs"
)

// testWriteAnswer is what Write returned.
type testWriteAnswer struct {
	count uint32
	how   vfs.Stability
	err   error
}

// testWriteBegin starts a Write on its own goroutine. Its ctx ends with the test.
func testWriteBegin(fs *testFS, c vfs.Caller, h vfs.Handle, off uint64, p []byte, how vfs.Stability) <-chan testWriteAnswer {
	ctx, cancel := context.WithCancel(context.Background())
	fs.t.Cleanup(cancel)
	done := make(chan testWriteAnswer, 1)
	go func() {
		count, how, err := fs.Write(ctx, c, h, off, p, how)
		done <- testWriteAnswer{count, how, err}
	}()
	return done
}

// testWriteCall is a Write with a limit. One that waits for ever ends the test after testLimit.
func testWriteCall(fs *testFS, c vfs.Caller, h vfs.Handle, off uint64, p []byte, how vfs.Stability) testWriteAnswer {
	fs.t.Helper()
	return testGet(fs.t, fmt.Sprintf("Write of %d bytes at %d returns", len(p), off), testWriteBegin(fs, c, h, off, p, how))
}

// testWriteDo is a Write by the owner that must write all its bytes.
func testWriteDo(fs *testFS, h vfs.Handle, off uint64, p []byte, how, wantHow vfs.Stability) {
	fs.t.Helper()
	if got := testWriteCall(fs, testOwner, h, off, p, how); got != (testWriteAnswer{uint32(len(p)), wantHow, nil}) {
		fs.t.Fatalf("Write of %d bytes at %d with %d = %d, %d, %v, want %d, %d and nil (ADR 0069 §7)", len(p), off, how, got.count, got.how, got.err,
			len(p), wantHow)
	}
}

// testWriteOver is content after a write of p at off, by the rules of a file: a gap is zero.
func testWriteOver(content []byte, off int, p []byte) []byte {
	over := make([]byte, max(len(content), off+len(p)))
	copy(over, content)
	copy(over[off:], p)
	return over
}

// TestWrite_Empty covers ADR 0069 §7: a write of no bytes looks at the mount alone.
func TestWrite_Empty(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	readOnly := testSetAttrSecond(fs)
	malformed := vfs.Handle{1, 2, 3}
	before := testSetAttrStateOf(fs, 4)
	fs.clock.set(time.Minute)
	for _, h := range []vfs.Handle{fs.handle(4), malformed} {
		for _, off := range []uint64{0, 1 << 63} {
			if got := testWriteCall(fs, testOwner, h, off, nil, vfs.Unstable); got != (testWriteAnswer{0, vfs.FileSync, nil}) {
				t.Errorf("an empty Write to %x at %d = %+v, want 0, FileSync and nil (ADR 0069 §7)", h, off, got)
			}
		}
	}
	testSetAttrUnchanged(fs, "after an empty Write", 4, before)
	for _, p := range [][]byte{nil, {1}} {
		if got := testWriteCall(readOnly, testOwner, malformed, 1<<63, p, vfs.Unstable); got.err != vfs.ErrROFS {
			t.Errorf("Write of %d bytes in a read-only mount = %v, want ErrROFS (ADR 0069 §6, §7)", len(p), got.err)
		}
	}
}

// TestWrite_Limit covers vfs.FS.Write and ADR 0069 §7: nothing is written at MaxFileSize or after it.
func TestWrite_Limit(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h, limit, p := fs.handle(4), fs.MaxFileSize(), testBytes(1, 5)
	before := testSetAttrStateOf(fs, 4)
	for _, h := range []vfs.Handle{h, {1, 2, 3}} {
		if got := testWriteCall(fs, testOwner, h, limit, p, vfs.Unstable); got.err != vfs.ErrFBig {
			t.Errorf("Write to %x at MaxFileSize = %v, want ErrFBig (vfs.FS.Write, ADR 0069 §7)", h, got.err)
		}
	}
	testSetAttrUnchanged(fs, "after a Write at MaxFileSize", 4, before)
	if got := testWriteCall(fs, testOwner, h, limit-2, p, vfs.Unstable); got != (testWriteAnswer{2, vfs.Unstable, nil}) {
		t.Errorf("Write of 5 bytes at MaxFileSize - 2 = %+v, want 2, Unstable and nil (vfs.FS.Write, ADR 0069 §7)", got)
	}
	if size := testSetAttrStateOf(fs, 4).attr.Size; size != limit {
		t.Errorf("the size after a Write up to MaxFileSize is %d, want %d (ADR 0069 §7)", size, limit)
	}
	if got := testReadCall(fs, testOwner, h, limit-2, 10); got.err != nil || !got.eof || !bytes.Equal(got.data, p[:2]) {
		t.Errorf("Read of the last 2 bytes = %v, %v, %v, want %v, true and nil (ADR 0069 §7)", got.data, got.eof, got.err, p[:2])
	}
}

// TestWrite_Refusals covers vfs.FS.Write and ADR 0069 §7: a refused write changes nothing and stores nothing.
func TestWrite_Refusals(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	link := fs.addLink(inode.Root, "link", "target")
	fs.flush()
	stale := inode.EncodeHandle(2, fs.record(2).Generation+1)
	fs.clock.set(time.Minute)
	for _, tc := range []struct {
		name   string
		caller vfs.Caller
		n      inode.Number // whose state must stay
		h      vfs.Handle
		want   vfs.Status
	}{
		{"a directory", testOwner, inode.Root, fs.Root(), vfs.ErrIsDir},
		{"a symlink", testOwner, link, fs.handle(link), vfs.ErrInval},
		{"a file of 0644 by another", testOther, 2, fs.handle(2), vfs.ErrAcces},
		{"a stale handle", testOwner, 2, stale, vfs.ErrStale},
	} {
		for _, how := range []vfs.Stability{vfs.Unstable, vfs.FileSync} {
			before, puts := testSetAttrStateOf(fs, tc.n), fs.bucket.puts(testAny)
			if got := testWriteCall(fs, tc.caller, tc.h, 0, []byte{1}, how); got.err != tc.want || got.count != 0 {
				t.Errorf("Write with %d to %s = %d, %v, want 0 and %v (vfs.FS.Write, ADR 0069 §7)", how, tc.name, got.count, got.err, tc.want)
			}
			testSetAttrUnchanged(fs, "after a refused Write to "+tc.name, tc.n, before)
			if made := fs.bucket.puts(testAny) - puts; made != 0 {
				t.Errorf("a refused Write to %s made %d uploads, want none (ADR 0069 §6)", tc.name, made)
			}
		}
	}
	testReadWant(fs, "after the refusals", fs.handle(2), testReadContent(2), 0, 3*testChunk)
}

// TestWrite_Bytes covers ADR 0069 §7: the bytes around a write stay, and a gap before it is zero.
func TestWrite_Bytes(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h, want := fs.handle(2), testReadContent(2)
	for _, tc := range []struct {
		name        string
		off, length int
	}{
		{"over the end of chunk 0, chunk 1 and the start of chunk 2", 4000, 4300},
		{"after the end, with a gap", 5*int(testChunk) + 10, 100},
	} {
		p := testBytes(100, tc.length)
		testWriteDo(fs, h, uint64(tc.off), p, vfs.Unstable, vfs.Unstable)
		want = testWriteOver(want, tc.off, p)
		testReadWant(fs, "after a Write "+tc.name, h, want, 0, 6*testChunk)
	}
	fs.flush()
	testReadWant(fs, "after the point", h, want, 0, 6*testChunk)
}

// TestWrite_Attributes covers ADR 0069 §7: a write moves the mtime and the ctime, and takes the verifier away.
func TestWrite_Attributes(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	before := testSetAttrStateOf(fs, 4)
	if !before.isExclusive {
		t.Fatal("the file 4 has no verifier, and the test needs one")
	}
	fs.clock.set(time.Minute)
	testWriteDo(fs, fs.handle(4), 0, testBytes(1, 10), vfs.Unstable, vfs.Unstable)
	now := testSetAttrStateOf(fs, 4)
	testSetAttrTimes(t, "a Write", now.attr, 0, time.Minute, time.Minute)
	if now.attr.Size != 10 || now.isExclusive || now.verifier != [8]byte{} || now.change <= before.change {
		t.Errorf("after a Write of 10 bytes the file has %+v, want the size 10, no verifier and a change above %d (ADR 0069 §7)", now, before.change)
	}
}

// TestWrite_Stability covers ADR 0069 §7: an unstable write stores nothing, and any other is stored when it returns.
func TestWrite_Stability(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h, want := fs.handle(2), testReadContent(2)
	before := fs.bucket.puts(testAny)
	p := testBytes(100, 50)
	testWriteDo(fs, h, 10, p, vfs.Unstable, vfs.Unstable)
	want = testWriteOver(want, 10, p)
	if puts := fs.bucket.puts(testAny) - before; puts != 0 {
		t.Errorf("an unstable Write made %d uploads, want none (ADR 0069 §7)", puts)
	}
	for i, how := range []vfs.Stability{vfs.DataSync, vfs.FileSync} {
		p, off := testBytes(101+i, 50), 1000*(i+1)
		testWriteDo(fs, h, uint64(off), p, how, vfs.FileSync)
		want = testWriteOver(want, off, p)
		testReadWant(testSetAttrSecond(fs), fmt.Sprintf("in a second mount after a Write with %d", how), h, want, 0, 3*testChunk)
	}
}

// TestWrite_AsyncNamespace covers ADR 0069 §6: AsyncNamespace frees only the calls on names and attributes from the
// wait. A stable write still waits, and a Commit stores what such a call left.
func TestWrite_AsyncNamespace(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), func(o *Options) { o.AsyncNamespace = true })
	h, want := fs.handle(2), testReadContent(2)
	for i, how := range []vfs.Stability{vfs.DataSync, vfs.FileSync} {
		p, off := testBytes(101+i, 50), 1000*(i+1)
		testWriteDo(fs, h, uint64(off), p, how, vfs.FileSync)
		want = testWriteOver(want, off, p)
		testReadWant(testSetAttrSecond(fs), fmt.Sprintf("in a second mount after a Write with %d", how), h, want, 0, 3*testChunk)
	}
	before := fs.bucket.puts(testAny)
	testSetAttrDo(fs, "a mode", testOwner, h, vfs.SetAttr{Mode: testSetAttrTo(uint32(0o600))})
	if puts := fs.bucket.puts(testAny) - before; puts != 0 {
		t.Errorf("SetAttr with AsyncNamespace made %d uploads, want none (ADR 0069 §6)", puts)
	}
	if err := testCommitCall(fs, h, 0, 0); err != nil {
		t.Errorf("Commit after a SetAttr = %v, want nil (ADR 0069 §7)", err)
	}
	if attr, err := testSetAttrSecond(fs).getAttr(context.Background(), h); err != nil || attr.Mode != 0o600 {
		t.Errorf("a second mount after the Commit has the mode %#o, %v, want 0600 and nil (vfs.FS.Commit, ADR 0069 §7)", attr.Mode, err)
	}
}

// TestWrite_WaitEnds covers ADR 0068 §9 and ADR 0069 §6: a stable write whose wait for a point ends gets ErrJukebox,
// since the client can send it again, and a change of attributes gets ErrIO. Both changes stay, and are stored later.
// After a failed point, a call that would wait for the next one is held before it changes anything.
func TestWrite_WaitEnds(t *testing.T) {
	p := testBytes(100, int(testChunk))
	failing := errors.New("503 for every upload")
	mode := vfs.SetAttr{Mode: testSetAttrTo(uint32(0o600))}
	hasFailed := func(fs *testFS) {
		fs.t.Helper()
		testUntil(fs.t, "the log says that a point failed", func() bool { return fs.log.has(testNotStoredLine) })
	}
	// repaired lets the uploads work again, stores all changes, and gives a second mount.
	repaired := func(fs *testFS) *testFS {
		fs.t.Helper()
		hasFailed(fs)
		fs.bucket.failPuts(nil, nil)
		fs.flushAfterFailure()
		return testSetAttrSecond(fs)
	}
	wantMode := func(fs *testFS, h vfs.Handle, want uint32) {
		fs.t.Helper()
		if attr, err := fs.getAttr(context.Background(), h); err != nil || attr.Mode != want {
			fs.t.Errorf("a second mount has the mode %#o, %v, want %#o and nil (ADR 0068 §9)", attr.Mode, err, want)
		}
	}
	beginSetAttr := func(ctx context.Context, fs *testFS, h vfs.Handle) <-chan error {
		done := make(chan error, 1)
		go func() {
			_, err := fs.SetAttr(ctx, testOwner, h, mode)
			done <- err
		}()
		return done
	}

	t.Run("a stable Write", func(t *testing.T) {
		fs := testOpen(t, testSetAttrStock(t), nil)
		h := fs.handle(2)
		fs.bucket.failPuts(testAny, failing)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		before := fs.bucket.puts(testAny)
		done := make(chan testWriteAnswer, 1)
		go func() {
			count, how, err := fs.Write(ctx, testOwner, h, 0, p, vfs.FileSync)
			done <- testWriteAnswer{count, how, err}
		}()
		testUntil(t, "a point uploads the bytes of the Write", func() bool { return fs.bucket.puts(testAny) > before })
		cancel()
		if got := testGet(t, "Write returns after the end of its ctx", done); got.err != vfs.ErrJukebox || got.count != 0 {
			t.Errorf("a stable Write whose wait ended = %d, %v, want 0 and ErrJukebox (ADR 0068 §9)", got.count, got.err)
		}
		testReadWant(repaired(fs), "in a second mount", h, testWriteOver(testReadContent(2), 0, p), 0, 3*testChunk)
	})
	t.Run("a SetAttr", func(t *testing.T) {
		fs := testOpen(t, testSetAttrStock(t), nil)
		h := fs.handle(3)
		fs.bucket.failPuts(testAny, failing)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		before := fs.bucket.puts(testAny)
		done := beginSetAttr(ctx, fs, h)
		testUntil(t, "a point uploads the change of the SetAttr", func() bool { return fs.bucket.puts(testAny) > before })
		cancel()
		if err := testGet(t, "SetAttr returns after the end of its ctx", done); err != vfs.ErrIO {
			t.Errorf("a SetAttr whose wait ended = %v, want ErrIO (ADR 0068 §9)", err)
		}
		wantMode(repaired(fs), h, 0o600)
	})
	t.Run("a SetAttr that is held at the gate", func(t *testing.T) {
		fs := testOpen(t, testSetAttrStock(t), nil)
		first, h, second := fs.handle(2), fs.handle(3), fs.handle(300)
		testWriteDo(fs, first, 0, p, vfs.Unstable, vfs.Unstable)
		// failPoint would let the uploads work again.
		fs.bucket.failPuts(testAny, failing)
		flushCtx, endFlush := context.WithCancel(context.Background())
		defer endFlush()
		flushed := fs.beginFlush(flushCtx)
		hasFailed(fs)
		endFlush()
		testGet(t, "Flush returns after the end of its ctx", flushed)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := beginSetAttr(ctx, fs, h)
		select {
		case err := <-done:
			t.Fatalf("SetAttr after a failed point = %v at once, want it to be held (ADR 0068)", err)
		case <-time.After(testPause):
		}
		if got := fs.record(3).Mode; got != 0o666 {
			t.Errorf("the mode while the SetAttr is held is %#o, want 0666 as before (ADR 0068)", got)
		}
		cancel()
		if err := testGet(t, "SetAttr returns after the end of its ctx", done); err != vfs.ErrJukebox {
			t.Errorf("a SetAttr that was held = %v, want ErrJukebox, since it changed nothing (ADR 0068 §9)", err)
		}
		if got := fs.record(3).Mode; got != 0o666 {
			t.Errorf("the mode after a SetAttr that was held is %#o, want 0666 as before (ADR 0068)", got)
		}
		testWriteDo(fs, second, 0, p, vfs.Unstable, vfs.Unstable)

		other := repaired(fs)
		testReadWant(other, "in a second mount, the Write before the failure", first, testWriteOver(testReadContent(2), 0, p), 0, 3*testChunk)
		testReadWant(other, "in a second mount, the Write after the failure", second, testWriteOver(testReadContent(300), 0, p), 0, 3*testChunk)
		wantMode(other, h, 0o666)
	})
}

// TestWrite_CallerKeepsItsBuffer covers ADR 0069 §7: the caller can use its slice again after an unstable write.
func TestWrite_CallerKeepsItsBuffer(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h := fs.handle(4)
	p := testBytes(1, 2*int(testChunk)+100)
	want := bytes.Clone(p)
	testWriteDo(fs, h, 0, p, vfs.Unstable, vfs.Unstable)
	clear(p)
	testReadWant(fs, "after the caller used its slice again", h, want, 0, 3*testChunk)
	fs.flush()
	testReadWant(fs, "after the point", h, want, 0, 3*testChunk)
}

// TestWrite_AllOrNothing covers ADR 0069 §7 and §5: a write that cannot fetch one of its chunks writes no byte.
func TestWrite_AllOrNothing(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h, key := fs.handle(2), fs.chunkKey(2, 1)
	before := testSetAttrStateOf(fs, 2)
	fs.clock.set(time.Minute)
	fs.bucket.lose(key)
	fs.log.take()
	if got := testWriteCall(fs, testOwner, h, 4000, testBytes(100, 200), vfs.Unstable); got.err != vfs.ErrIO {
		t.Errorf("Write over a lost chunk = %v, want ErrIO (ADR 0069 §5)", got.err)
	}
	testLookupWantLine(fs, "Write over a lost chunk", fs.log.takeOnly(testErrorsLostLine), testErrorsLostLine,
		map[string]string{"inode": "2", "reason": "missing", "block": key, "kind": "data"})
	testSetAttrUnchanged(fs, "after a Write over a lost chunk", 2, before)
	testReadWant(fs, "of the chunk before the lost one", h, testReadContent(2), 0, testChunk)
}

// TestWrite_Permits covers ADR 0069 §4 and §7: the look gives its permit back, and that of Enter stays with the call.
// Both are bulk ones for an unstable write alone.
func TestWrite_Permits(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h := fs.handle(300)
	fs.permits.forget()
	if got := testWriteCall(fs, testOther, h, 0, []byte{1}, vfs.Unstable); got.err != vfs.ErrAcces {
		t.Errorf("Write to a file of 0644 by another = %v, want ErrAcces (ADR 0069 §7)", got.err)
	}
	testFetchWantPermits(fs, "a Write that the policy refuses", []bool{true}, 1)
	testWriteDo(fs, h, 0, []byte{1}, vfs.Unstable, vfs.Unstable)
	testFetchWantPermits(fs, "an unstable Write", []bool{true, true}, 1)
	// A flush leaves no change of the record in a set, so the next look fetches again.
	fs.flush()
	fs.permits.forget()
	testWriteDo(fs, h, 0, []byte{2}, vfs.FileSync, vfs.FileSync)
	testFetchWantPermits(fs, "a stable Write", []bool{false, false}, 1)
}

// testWriteMeanwhile begins a Write of 1 byte into chunk 0 of the file 2, makes a step while the Write waits for that
// chunk, and checks what the Write then gives. after gets the mount between the step and the release.
func testWriteMeanwhile(t *testing.T, step func(*change.Step) error, after func(fs *testFS), want vfs.Status) *testFS {
	t.Helper()
	fs := testOpen(t, testSetAttrStock(t), func(o *Options) { o.CacheBytes = 8 * testMiB })
	h, chunk := fs.handle(2), testKey(fs.chunkKey(2, 0))
	if _, err := fs.getAttr(context.Background(), h); err != nil {
		t.Fatalf("GetAttr = %v, want nil (ADR 0069 §3)", err)
	}
	before := fs.bucket.gets(chunk)
	release := fs.bucket.hang(chunk)
	defer release()
	done := testWriteBegin(fs, testOwner, h, 5, []byte{1}, vfs.Unstable)
	testUntil(t, "Write fetches the chunk", func() bool { return fs.bucket.gets(chunk) > before })
	fs.step(step)
	if after != nil {
		after(fs)
	}
	release()
	if got := testGet(t, "Write returns when its chunk has come", done); got.err != want {
		t.Errorf("Write = %+v, want %v (vfs.FS.Write, ADR 0069 §7)", got, want)
	}
	return fs
}

// TestWrite_RemovedMeanwhile covers ADR 0069 §7: a file that is removed while the call waits is not written.
func TestWrite_RemovedMeanwhile(t *testing.T) {
	var h vfs.Handle
	fs := testWriteMeanwhile(t, func(s *change.Step) error {
		o, _, err := s.Object(2)
		if err != nil {
			return err
		}
		h = inode.EncodeHandle(2, o.Record.Generation)
		if err := s.Unlink(inode.Root, "file"); err != nil {
			return err
		}
		return s.Free(2, inode.Root)
	}, nil, vfs.ErrStale)
	if _, err := fs.getAttr(context.Background(), h); err != vfs.ErrStale {
		t.Errorf("GetAttr of the removed file after the Write = %v, want ErrStale (ADR 0069 §3)", err)
	}
}

// TestWrite_PermissionLostMeanwhile covers vfs.FS.Write, ADR 0032 and ADR 0069 §7: the policy is asked in the step
// too, and that answer counts.
func TestWrite_PermissionLostMeanwhile(t *testing.T) {
	var before testSetAttrState
	fs := testWriteMeanwhile(t, func(s *change.Step) error {
		o, _, err := s.Object(2)
		if err != nil {
			return err
		}
		o.Record.Mode, o.Record.UID, o.Record.GID, o.Record.Change = 0o600, testOther.UID, testOther.GID, s.Counter()
		return s.SetRecord(2, o.Record)
	}, func(fs *testFS) {
		before = testSetAttrStateOf(fs, 2)
		fs.clock.set(time.Second)
	}, vfs.ErrAcces)
	testSetAttrUnchanged(fs, "after a Write that lost its permission", 2, before)
	if got := testReadCall(fs, testOther, fs.handle(2), 0, 3*testChunk); got.err != nil || !bytes.Equal(got.data, testReadContent(2)) {
		t.Errorf("Read by the new owner = %d bytes, %v, want the stored bytes and nil (ADR 0069 §7)", len(got.data), got.err)
	}
}

// TestWrite_ThirtySeconds covers ADR 0069 §6 and §7: the look before Enter ends after 30 s.
func TestWrite_ThirtySeconds(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h, block := fs.handle(300), testKey(fs.inodeKey(300))
	state := testSetAttrStateOf(fs, 300)
	fs.permits.forget()
	before := fs.bucket.gets(block)
	release := fs.bucket.hang(block)
	defer release()
	done := testWriteBegin(fs, testOwner, h, 0, []byte{1}, vfs.Unstable)
	testUntil(t, "Write fetches the record", func() bool { return fs.bucket.gets(block) > before })
	fs.clock.set(30 * time.Second)
	if got := testGet(t, "Write returns after 30 s", done); got.err != vfs.ErrJukebox {
		t.Errorf("Write whose look lasts 30 s = %v, want ErrJukebox (ADR 0069 §6)", got.err)
	}
	testFetchWantPermits(fs, "a Write whose look lasts 30 s", []bool{true}, 1)
	release()
	testSetAttrUnchanged(fs, "after a Write whose look lasted 30 s", 300, state)
	testReadWant(fs, "after a Write whose look lasted 30 s", h, testReadContent(300), 0, 3*testChunk)
}

// TestWrite_Room covers ADR 0069 §7: the room is the length of each chunk that a write touches, 1 KiB more for each,
// and 512 KiB.
func TestWrite_Room(t *testing.T) {
	for _, tc := range []struct {
		off    uint64
		length int
		chunk  uint32
		want   int64
	}{
		// They touch 1, 2, 1, 3 and 2 chunks.
		{0, 1, 4096, 529408},
		{4095, 2, 4096, 534528},
		{4096, 4096, 4096, 529408},
		{1, 8192, 4096, 539648},
		{524288, 1048576, 1048576, 2623488},
	} {
		if got := writeRoom(tc.off, tc.length, tc.chunk); got != tc.want {
			t.Errorf("writeRoom(%d, %d, %d) = %d, want %d (ADR 0069 §7)", tc.off, tc.length, tc.chunk, got, tc.want)
		}
	}
}

// TestWrite_Parallel covers ADR 0069 §6: writes to one file at the same time lose no bytes of each other.
func TestWrite_Parallel(t *testing.T) {
	const (
		writers = 16
		rounds  = 20
	)
	fs := testOpen(t, testSetAttrStock(t), nil)
	h := fs.handle(4)
	content := func(writer, round int) []byte { return testBytes(writer*rounds+round, int(testChunk)) }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, writers)
	for writer := range writers {
		go func() {
			for round := range rounds {
				// The last one is stable, so that points run beside the writes of the others.
				how := vfs.Unstable
				if round == rounds-1 {
					how = vfs.FileSync
				}
				count, answered, err := fs.Write(ctx, testOwner, h, uint64(writer)*uint64(testChunk), content(writer, round), how)
				if err != nil || count != testChunk || answered != how {
					done <- fmt.Errorf("round %d of writer %d: Write = %d, %d, %v, want %d, %d and nil (ADR 0069 §7)", round, writer, count, answered, err, testChunk, how)
					return
				}
			}
			done <- nil
		}()
	}
	for range writers {
		if err := testGet(t, "a writer ends", done); err != nil {
			t.Error(err)
		}
	}
	var want []byte
	for writer := range writers {
		want = append(want, content(writer, rounds-1)...)
	}
	testReadWant(fs, "after the writers", h, want, 0, writers*testChunk)
	testReadWant(testSetAttrSecond(fs), "in a second mount after the writers", h, want, 0, writers*testChunk)
}
