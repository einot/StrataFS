package blobfs

// Clean-room tests for ADR 0048, "A write stores again a chunk that a fetch
// found missing" (#216), written from the ADR and the session's brief without
// reading the implementation.
//
// They use the recording store and the helpers of chunk_repair_test.go, and
// observe the same things: the store calls for the chunk's key, the object in
// the inner *store.Local, what Read returns, and chunkStateOf.
//
// This file does not name the event ADR 0048 adds, so that it compiles, and
// can be seen to fail, against code without the fix. The table itself is
// tested in chunk_knowledge_test.go.

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"strata/internal/store"
	"strata/internal/vfs"
)

// mc216SmallCache makes the mount's cache smaller than the chunk, so that it
// never holds it (ADR 0004: an entry longer than maxBytes is never stored) and
// every read of the chunk reaches the store.
func mc216SmallCache(c *Config) { c.CacheBytes = 1024 }

// mc216Sync requires a Sync of fs to succeed.
func mc216Sync(e *cr30Env, fs *FS, where string) {
	e.t.Helper()
	if err := fs.Sync(e.ctx); err != nil {
		e.t.Fatalf("%s: Sync = %v, want nil", where, err)
	}
}

// mc216WantAbsent requires the bucket to hold no object at the chunk's key.
func mc216WantAbsent(e *cr30Env, where string) {
	e.t.Helper()
	if _, err := e.local.Head(e.ctx, cr30Key()); !errors.Is(err, store.ErrNotFound) {
		e.t.Fatalf("%s: Head(%q) on the inner store = %v, want store.ErrNotFound", where, cr30Key(), err)
	}
}

// mc216Delete deletes the chunk's object behind every mount's back.
func mc216Delete(e *cr30Env, where string) {
	e.t.Helper()
	if err := e.local.Delete(e.ctx, cr30Key()); err != nil {
		e.t.Fatalf("%s: Delete(%q) on the inner store = %v", where, cr30Key(), err)
	}
	mc216WantAbsent(e, where+": after the deletion")
}

// mc216WantMissingRead requires a read of h to fail with vfs.ErrIO, after at
// least one fetch of the chunk that answered store.ErrNotFound.
func mc216WantMissingRead(e *cr30Env, fs *FS, h vfs.Handle, where string) {
	e.t.Helper()
	mark := e.st.mark()
	got, err := cr30ReadFile(e.ctx, fs, h)
	calls := e.st.since(mark)
	if !errors.Is(err, vfs.ErrIO) {
		e.t.Fatalf("%s: Read = (%d bytes, %v), want an error wrapping vfs.ErrIO: the fetch finds no object; calls: %v",
			where, len(got), err, calls)
	}
	for _, c := range cr30Fetches(calls) {
		if errors.Is(c.err, store.ErrNotFound) {
			return
		}
	}
	e.t.Fatalf("%s: the failed Read made no fetch of %q that answered store.ErrNotFound; calls: %v",
		where, cr30Key(), calls)
}

// mc216Setup stores cr30Chunk as cr30Victim, and returns a mount whose state
// for the chunk is from, which is chunkKnown or chunkUnknown, with the file's
// handle on it. A read of the file on that mount reaches the store.
func mc216Setup(e *cr30Env, from chunkState, skip bool, where string) (*FS, vfs.Handle) {
	e.t.Helper()
	var fs *FS
	var h vfs.Handle
	switch from {
	case chunkKnown:
		fs = e.mount(skip, where+", the mount", mc216SmallCache)
		h = e.writeNew(fs, cr30Victim)
		mc216Sync(e, fs, where+": setup")
	case chunkUnknown:
		a := e.mount(false, where+", mount A")
		e.writeNew(a, cr30Victim)
		mc216Sync(e, a, where+": setup, mount A")
		fs = e.mount(skip, where+", the fresh mount")
		h = e.lookup(fs, cr30Victim, where)
	default:
		e.t.Fatalf("mc216Setup: unexpected starting state %v", from)
	}
	e.wantState(fs, from, where+": before the read")
	e.wantObject(true, where+": before the read")
	return fs, h
}

// TestAWriteStoresAgainAChunkThatAReadFoundMissing is #216's done-when (ADR
// 0048 sections 1 and 3): a read whose fetch finds no object fails with
// vfs.ErrIO and makes the hash Suspect, from Known and from Unknown, with
// verification on or off. A write of the same bytes then uploads them with no
// Head, and every file that names the chunk reads back.
//
// Without the fix the write uploads nothing from Known, so the commit names an
// object that does not exist, and makes a Head first from Unknown.
func TestAWriteStoresAgainAChunkThatAReadFoundMissing(t *testing.T) {
	for _, from := range []chunkState{chunkKnown, chunkUnknown} {
		for _, skip := range []bool{false, true} {
			verify := map[bool]string{false: "VerificationOn", true: "VerificationOff"}[skip]
			t.Run(fmt.Sprintf("From%v/%s", from, verify), func(t *testing.T) {
				where := fmt.Sprintf("ADR 0048 section 1: a missing chunk, from %v, %s", from, verify)
				e := cr30NewEnv(t)
				fs, h := mc216Setup(e, from, skip, where)

				mc216Delete(e, where)
				mc216WantMissingRead(e, fs, h, where+": read after the deletion")
				e.wantState(fs, chunkSuspect, where+": after the read found no object (GetNotFound)")

				mark := e.st.mark()
				h2 := e.writeNew(fs, "again.bin")
				mc216Sync(e, fs, where+": the write of the same bytes")
				e.wantPutNoHead(e.st.since(mark), where+": the write of the same bytes and Sync")
				e.wantObject(true, where+": after the write and Sync")
				e.wantState(fs, chunkKnown, where+": after the upload (Stored)")
				e.wantRead(fs, h, cr30Chunk(), where+": the first file on the same mount")
				e.wantRead(fs, h2, cr30Chunk(), where+": the new file on the same mount")

				c := e.mount(false, where+", mount C")
				e.wantRead(c, e.lookup(c, cr30Victim, where), cr30Chunk(), where+": the first file on a fresh mount")
				e.wantRead(c, e.lookup(c, "again.bin", where), cr30Chunk(), where+": the new file on a fresh mount")
			})
		}
	}
}

// TestAMissingChunkStaysSuspectIfItWasSuspect pins ADR 0048 section 1's edge
// from Suspect, and section 2's reason for it: a fetch that finds no object
// does not clear the mark that a failed verification left. Only this mount's
// own upload does.
func TestAMissingChunkStaysSuspectIfItWasSuspect(t *testing.T) {
	const where = "ADR 0048 section 2: a missing chunk that was already Suspect"
	e := cr30NewEnv(t)
	a := e.mount(false, where+", mount A")
	e.writeNew(a, cr30Victim)
	mc216Sync(e, a, where+": setup, mount A")

	e.corrupt()
	b := e.mount(false, where+", mount B")
	h := e.lookup(b, cr30Victim, where)
	e.wantReadIO(b, h, where+": read of the corrupt chunk")
	e.wantState(b, chunkSuspect, where+": after the failed verification")

	mc216Delete(e, where)
	mc216WantMissingRead(e, b, h, where+": read after the deletion")
	e.wantState(b, chunkSuspect, where+": after the read found no object")

	mark := e.st.mark()
	e.writeNew(b, "again.bin")
	mc216Sync(e, b, where+": the write of the right bytes")
	e.wantPutNoHead(e.st.since(mark), where+": the write of the right bytes and Sync")
	e.wantObject(true, where+": after the write and Sync")
	e.wantState(b, chunkKnown, where+": after the upload (Stored)")
	e.wantRead(b, h, cr30Chunk(), where+": the first file after the repair")
}

// TestAWriteUploadsWhenTheGetMissedAnObjectThatAHeadFinds pins ADR 0048 section
// 2's first reason for Suspect and not Unknown: a Head can find an object that
// the Get did not. The object stays in place and only the fetch answers
// store.ErrNotFound. The next write must upload and not ask a Head, whose
// answer would make the hash Known and skip the upload.
func TestAWriteUploadsWhenTheGetMissedAnObjectThatAHeadFinds(t *testing.T) {
	for _, from := range []chunkState{chunkKnown, chunkUnknown} {
		t.Run(fmt.Sprintf("From%v", from), func(t *testing.T) {
			where := fmt.Sprintf("ADR 0048 section 2: the Get misses and a Head would find, from %v", from)
			e := cr30NewEnv(t)
			fs, h := mc216Setup(e, from, false, where)

			e.st.armFailGet(cr30Key(), store.ErrNotFound)
			mc216WantMissingRead(e, fs, h, where+": read while the fetch misses")
			e.wantState(fs, chunkSuspect, where+": after the read found no object (GetNotFound)")
			e.st.disarmFailGet()

			mark := e.st.mark()
			e.writeNew(fs, "again.bin")
			mc216Sync(e, fs, where+": the write of the same bytes")
			e.wantPutNoHead(e.st.since(mark), where+": the write of the same bytes and Sync")
			e.wantObject(true, where+": after the write and Sync")
			e.wantState(fs, chunkKnown, where+": after the upload (Stored)")
		})
	}
}

// TestADeletedChunkThatNoReadMissedIsStoredOnlyAfterARemount pins ADR 0048
// section 5. Its first half records a limit, not a wish: on a mount that has
// not seen the loss, because its cache still serves the chunk, the hash is
// Known, and a write of the bytes succeeds, uploads nothing, and leaves a file
// that a fresh mount cannot read. Its second half is the procedure README.md
// gives: a new mount holds no state, so its Head misses the object and it
// uploads, which makes every file that names the chunk readable.
func TestADeletedChunkThatNoReadMissedIsStoredOnlyAfterARemount(t *testing.T) {
	const where = "ADR 0048 section 5: a loss the mount has not seen"
	e := cr30NewEnv(t)
	m := e.mount(false, where+", mount M")
	h := e.writeNew(m, cr30Victim)
	mc216Sync(e, m, where+": setup")

	mc216Delete(e, where)
	mark := e.st.mark()
	e.wantRead(m, h, cr30Chunk(), where+": file one on M, served from the cache")
	if f := cr30Fetches(e.st.since(mark)); len(f) != 0 {
		t.Errorf("%s: fetches %v of %q, want none: M's cache holds the chunk", where, f, cr30Key())
	}

	mark = e.st.mark()
	e.writeNew(m, "two.bin")
	mc216Sync(e, m, where+": file two on M")
	calls := e.st.since(mark)
	if heads, puts := cr30Of(calls, "Head"), cr30Of(calls, "Put"); len(heads) != 0 || len(puts) != 0 {
		t.Errorf("%s: file two on M made Heads %v and Puts %v of %q, want neither: the hash is Known",
			where, heads, puts, cr30Key())
	}
	e.wantState(m, chunkKnown, where+": M after file two")
	mc216WantAbsent(e, where+": after file two on M")

	r1 := e.mount(false, where+", mount R1")
	mc216WantMissingRead(e, r1, e.lookup(r1, "two.bin", where), where+": file two on fresh mount R1")

	r2 := e.mount(false, where+", mount R2")
	e.wantState(r2, chunkUnknown, where+": fresh mount R2 before any write")
	mark = e.st.mark()
	e.writeNew(r2, "three.bin")
	mc216Sync(e, r2, where+": file three on R2")
	calls = e.st.since(mark)
	if heads := cr30Of(calls, "Head"); len(heads) != 1 || !errors.Is(heads[0].err, store.ErrNotFound) {
		t.Errorf("%s: file three on R2 made Heads %v of %q, want exactly one, answering store.ErrNotFound",
			where, heads, cr30Key())
	}
	if puts := cr30Of(calls, "Put"); len(puts) != 1 || puts[0].err != nil {
		t.Errorf("%s: file three on R2 made Puts %v of %q, want exactly one, succeeding", where, puts, cr30Key())
	}
	e.wantObject(true, where+": after file three on R2")
	for _, name := range []string{cr30Victim, "two.bin", "three.bin"} {
		e.wantRead(r2, e.lookup(r2, name, where), cr30Chunk(), where+": "+name+" on R2")
	}
}

// TestAnotherFileFreesATrimOfAMissingChunk pins ADR 0048 section 5's last
// paragraph: a pending trim of a missing chunk makes every commit fail, and the
// way out that ADR 0040 section 8 lists now works. The failed flush makes the
// hash Suspect, so a copy of the right contents in another file, and a COMMIT
// of that file, upload the chunk, and the trim can then be applied.
func TestAnotherFileFreesATrimOfAMissingChunk(t *testing.T) {
	const where = "ADR 0048 section 5: a pending trim of a missing chunk"
	const size = 100
	e := cr30NewEnv(t)
	m := e.mount(false, where+", the mount", mc216SmallCache)
	h := e.writeNew(m, cr30Victim)
	mc216Sync(e, m, where+": setup")

	mc216Delete(e, where)
	n := uint64(size)
	if _, err := m.SetAttr(e.ctx, testCaller, h, vfs.SetAttr{Size: &n}); err != nil {
		t.Fatalf("%s: SetAttr to %d bytes = %v, want nil", where, size, err)
	}
	if err := m.Sync(e.ctx); err == nil {
		t.Fatalf("%s: Sync with the trim pending = nil, want an error: the chunk to trim is missing", where)
	}

	mark := e.st.mark()
	h2 := e.writeNew(m, "copy.bin")
	if err := m.Commit(e.ctx, h2, 0, 0); err != nil {
		t.Fatalf("%s: Commit of the new file = %v, want nil: the failed flush made the hash Suspect, so the write "+
			"uploads the chunk that the trim needs; calls: %v", where, err, e.st.since(mark))
	}
	e.wantPutNoHead(e.st.since(mark), where+": the new file and its Commit")
	e.wantObject(true, where+": after the Commit")

	c := e.mount(false, where+", mount C")
	got, err := cr30ReadFile(e.ctx, c, e.lookup(c, cr30Victim, where))
	if err != nil || !bytes.Equal(got, cr30Chunk()[:size]) {
		t.Errorf("%s: the trimmed file on a fresh mount = (%d bytes, %v), want the chunk's first %d bytes",
			where, len(got), err, size)
	}
	e.wantRead(c, e.lookup(c, "copy.bin", where), cr30Chunk(), where+": the new file on a fresh mount")
}
