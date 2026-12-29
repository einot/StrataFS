package bucketfs

// Tests of Commit, part P7e of ADR 0069, §7. The contract is the comment of vfs.FS.Commit.

import (
	"context"
	"errors"
	"testing"
	"time"

	"strata/internal/inode"
	"strata/internal/vfs"
)

// testCommitBegin starts a Commit on its own goroutine. Its ctx ends with the test.
func testCommitBegin(fs *testFS, h vfs.Handle, off uint64, count uint32) <-chan error {
	ctx, cancel := context.WithCancel(context.Background())
	fs.t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- fs.Commit(ctx, h, off, count) }()
	return done
}

// testCommitCall is a Commit with a limit. One that waits for ever ends the test after testLimit.
func testCommitCall(fs *testFS, h vfs.Handle, off uint64, count uint32) error {
	fs.t.Helper()
	return testGet(fs.t, "Commit returns", testCommitBegin(fs, h, off, count))
}

// testCommitWaiting is a mount in which an unstable Write of the file 2 waits for a point. want is the content of the
// file after it.
func testCommitWaiting(t *testing.T) (fs *testFS, want []byte) {
	t.Helper()
	fs = testOpen(t, testSetAttrStock(t), nil)
	p := testBytes(100, 50)
	testWriteDo(fs, fs.handle(2), 10, p, vfs.Unstable, vfs.Unstable)
	return fs, testWriteOver(testReadContent(2), 10, p)
}

// TestCommit_Stores covers vfs.FS.Commit and ADR 0069 §7: the file, the offset and the count do not matter.
func TestCommit_Stores(t *testing.T) {
	fs, want := testCommitWaiting(t)
	h := fs.handle(2)
	if err := testCommitCall(fs, fs.handle(300), 1<<60, 7); err != nil {
		t.Errorf("Commit with the handle of another file = %v, want nil (ADR 0069 §7)", err)
	}
	testReadWant(testSetAttrSecond(fs), "in a second mount after a Commit", h, want, 0, 3*testChunk)
}

// TestCommit_Refusals covers ADR 0069 §7: an error of the look ends the call, and nothing is stored.
func TestCommit_Refusals(t *testing.T) {
	fs, _ := testCommitWaiting(t)
	h := fs.handle(2)
	before := fs.bucket.puts(testAny)
	if err := testCommitCall(fs, vfs.Handle{1, 2, 3}, 0, 0); err != vfs.ErrBadHandle {
		t.Errorf("Commit with a malformed handle = %v, want ErrBadHandle (ADR 0069 §7)", err)
	}
	if err := testCommitCall(fs, inode.EncodeHandle(300, fs.record(300).Generation+1), 0, 0); err != vfs.ErrStale {
		t.Errorf("Commit with a stale handle = %v, want ErrStale (ADR 0069 §7)", err)
	}
	if puts := fs.bucket.puts(testAny) - before; puts != 0 {
		t.Errorf("refused Commits made %d uploads, want none (ADR 0069 §7)", puts)
	}
	testReadWant(testSetAttrSecond(fs), "in a second mount after refused Commits", h, testReadContent(2), 0, 3*testChunk)
}

// TestCommit_Permits covers ADR 0069 §4 and §7: the look gives its permit back, and Flush takes its own if it has
// something to store. Neither is a bulk one.
func TestCommit_Permits(t *testing.T) {
	fs, _ := testCommitWaiting(t)
	h := fs.handle(300) // Its record is in a block that the waiting change does not hold.
	fs.permits.forget()
	if err := testCommitCall(fs, h, 0, 0); err != nil {
		t.Errorf("Commit with a change waiting = %v, want nil (ADR 0069 §7)", err)
	}
	testFetchWantPermits(fs, "a Commit with a change waiting", []bool{false, false}, 1)
	if err := testCommitCall(fs, h, 0, 0); err != nil {
		t.Errorf("Commit without a change = %v, want nil (ADR 0069 §7)", err)
	}
	testFetchWantPermits(fs, "a Commit without a change", []bool{false}, 1)

	readOnly := testSetAttrSecond(fs)
	readOnly.permits.forget()
	if err := testCommitCall(readOnly, h, 0, 0); err != nil {
		t.Errorf("Commit in a read-only mount = %v, want nil (ADR 0069 §7)", err)
	}
	testFetchWantPermits(readOnly, "a Commit in a read-only mount", []bool{false}, 1)
}

// TestCommit_NoPermit covers ADR 0069 §4: a look that gets no permit ends after 1 s.
func TestCommit_NoPermit(t *testing.T) {
	fs, _ := testCommitWaiting(t)
	h := fs.handle(300)
	puts := fs.bucket.puts(testAny)
	fs.permits.forget()
	fs.permits.refuse(true)
	timers := fs.clock.timersOf(time.Second)
	done := testCommitBegin(fs, h, 0, 0)
	testUntil(t, "Commit asks for a permit, with a limit of 1 s", func() bool {
		asked, _ := fs.permits.seen()
		return len(asked) == 1 && fs.clock.timersOf(time.Second) > timers
	})
	fs.clock.set(time.Second)
	if err := testGet(t, "Commit returns after 1 s without a permit", done); err != vfs.ErrJukebox {
		t.Errorf("Commit without a permit = %v, want ErrJukebox (ADR 0069 §4)", err)
	}
	if made := fs.bucket.puts(testAny) - puts; made != 0 {
		t.Errorf("a Commit without a permit made %d uploads, want none (ADR 0069 §7)", made)
	}
}

// TestCommit_ThirtySeconds covers ADR 0069 §7: the look ends after 30 s, and asking again is safe.
func TestCommit_ThirtySeconds(t *testing.T) {
	fs, want := testCommitWaiting(t)
	h, file, block := fs.handle(300), fs.handle(2), testKey(fs.inodeKey(300))
	fs.permits.forget()
	puts, before := fs.bucket.puts(testAny), fs.bucket.gets(block)
	release := fs.bucket.hang(block)
	defer release()
	done := testCommitBegin(fs, h, 0, 0)
	testUntil(t, "Commit fetches the record", func() bool { return fs.bucket.gets(block) > before })
	fs.clock.set(30 * time.Second)
	if err := testGet(t, "Commit returns after 30 s", done); err != vfs.ErrJukebox {
		t.Errorf("Commit whose look lasts 30 s = %v, want ErrJukebox (ADR 0069 §7)", err)
	}
	testFetchWantPermits(fs, "a Commit whose look lasts 30 s", []bool{false}, 1)
	if made := fs.bucket.puts(testAny) - puts; made != 0 {
		t.Errorf("a Commit whose look lasts 30 s made %d uploads, want none (ADR 0069 §7)", made)
	}
	release()
	if err := testCommitCall(fs, h, 0, 0); err != nil {
		t.Errorf("Commit when the store answers again = %v, want nil (ADR 0069 §7)", err)
	}
	testReadWant(testSetAttrSecond(fs), "in a second mount after the second Commit", file, want, 0, 3*testChunk)
}

// TestCommit_FlushFails covers ADR 0069 §7 and ADR 0068 §9: a Commit whose changes are not stored in 2 minutes, or
// before its caller ends it, says so with the bare ErrJukebox. The client can send it again.
func TestCommit_FlushFails(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(fs *testFS, cancel context.CancelFunc)
	}{
		{"after 2 minutes", func(fs *testFS, _ context.CancelFunc) { fs.clock.set(2*time.Minute + time.Second) }},
		{"the caller ends it", func(_ *testFS, cancel context.CancelFunc) { cancel() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs, want := testCommitWaiting(t)
			h := fs.handle(2)
			fs.bucket.failPuts(testAny, errors.New("503 for every upload"))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- fs.Commit(ctx, h, 0, 0) }()
			testUntil(t, "the log says that a point failed", func() bool { return fs.log.has(testNotStoredLine) })
			tc.end(fs, cancel)
			if err := testGet(t, "Commit returns when its time has ended", done); err != vfs.ErrJukebox {
				t.Errorf("Commit whose changes were not stored = %v, want ErrJukebox itself (ADR 0068 §9)", err)
			}
			fs.bucket.failPuts(nil, nil)
			fs.flushAfterFailure()
			if err := testCommitCall(fs, h, 0, 0); err != nil {
				t.Errorf("Commit when the uploads work again = %v, want nil (ADR 0069 §7)", err)
			}
			testReadWant(testSetAttrSecond(fs), "in a second mount after the second Commit", h, want, 0, 3*testChunk)
		})
	}
}

// TestCommit_Lost covers ADR 0069 §5 and §7: a look that meets a lost record gives ErrIO and one line.
func TestCommit_Lost(t *testing.T) {
	fs, _ := testCommitWaiting(t)
	h, key := fs.handle(300), fs.inodeKey(300)
	fs.bucket.lose(key)
	fs.log.take()
	if err := testCommitCall(fs, h, 0, 0); err != vfs.ErrIO {
		t.Errorf("Commit with the handle of a lost record = %v, want ErrIO (ADR 0069 §5)", err)
	}
	testLookupWantLine(fs, "Commit with a lost record", fs.log.takeOnly(testErrorsLostLine), testErrorsLostLine,
		map[string]string{"inode": "300", "reason": "missing", "block": key, "kind": "inode-file"})
}
