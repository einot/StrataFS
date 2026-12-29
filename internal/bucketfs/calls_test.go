package bucketfs

// Tests of promises that single calls keep: the comments of internal/vfs/vfs.go, ADR 0069 §5 to §8, and the ADRs
// that each test names. Each package-level name here that is no test begins with testCalls.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/vfs"
)

// testCallsEdit is a step that changes the record of n, and moves its ctime to 1 s after testStart.
func testCallsEdit(n inode.Number, edit func(r *inode.Record)) func(*change.Step) error {
	return func(s *change.Step) error {
		o, isThere, err := s.Object(n)
		if err != nil {
			return err
		}
		if !isThere {
			return fmt.Errorf("the test changes the object %d, which is not there", n)
		}
		edit(&o.Record)
		o.Record.CTime, o.Record.Change = testStart.Add(time.Second).UnixNano(), s.Counter()
		return s.SetRecord(n, o.Record)
	}
}

// testCallsCut begins a SetAttr by the owner that cuts the file 2 inside its chunk 0, with a guard that matches if
// hasGuard is set. While the call waits for that chunk, it makes a step and calls after. Then the call goes on, and must
// give want.
func testCallsCut(t *testing.T, hasGuard bool, step func(*change.Step) error, after func(*testFS), want vfs.Status) {
	t.Helper()
	fs := testOpen(t, testSetAttrStock(t), func(o *Options) { o.CacheBytes = 8 * testMiB })
	h, chunk := fs.handle(2), testKey(fs.chunkKey(2, 0))
	attr, err := fs.getAttr(context.Background(), h)
	if err != nil {
		t.Fatalf("GetAttr = %v, want nil (ADR 0069 §3)", err)
	}
	sa := vfs.SetAttr{Size: testSetAttrTo(uint64(1000))}
	if hasGuard {
		sa.Guard = &attr.CTime
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	before := fs.bucket.gets(chunk)
	release := fs.bucket.hang(chunk)
	defer release()
	done := make(chan error, 1)
	go func() {
		_, err := fs.SetAttr(ctx, testOwner, h, sa)
		done <- err
	}()
	testUntil(t, "SetAttr fetches the chunk", func() bool { return fs.bucket.gets(chunk) > before })
	fs.step(step)
	// A call that moved the times would now give them another value than the step did.
	fs.clock.set(2 * time.Second)
	state := func() (s testSetAttrState) {
		if want != vfs.ErrStale {
			s = testSetAttrStateOf(fs, 2)
		}
		return s
	}
	left := state()
	release()
	err = testGet(t, "SetAttr returns when its chunk has come", done)
	testMutateWant(t, "SetAttr of a file that changed while the call waited", err, want, "§6")
	if want == vfs.ErrStale {
		_, err := fs.getAttr(context.Background(), h)
		testMutateWant(t, "GetAttr of the removed file", err, vfs.ErrStale, "§8")
	} else {
		testSetAttrUnchanged(fs, "after a refused SetAttr", 2, left)
	}
	after(fs)
}

// testCallsWantWhole wants that c reads the stored content of the file 2, with no byte cut off.
func testCallsWantWhole(fs *testFS, c vfs.Caller) {
	fs.t.Helper()
	got := testReadCall(fs, c, fs.handle(2), 0, 3*testChunk)
	if got.err != nil || !got.eof || !bytes.Equal(got.data, testReadContent(2)) {
		fs.t.Errorf("Read after a refused SetAttr = %d bytes, %v, %v, want the %d bytes of the file, true and nil (ADR 0069 §7)",
			len(got.data), got.eof, got.err, len(testReadContent(2)))
	}
}

// vfs.FS.SetAttr, ADR 0030 §2, ADR 0069 §6: the guard, the policy and the handle are judged in the step that applies the
// call. Code that judges them once, before the wait for a block, cuts the file here.
func TestCallsSetAttrJudgesInItsStep(t *testing.T) {
	t.Run("the ctime moves", func(t *testing.T) {
		step := testCallsEdit(2, func(r *inode.Record) { r.Mode = 0o600 })
		testCallsCut(t, true, step, func(fs *testFS) { testCallsWantWhole(fs, testOwner) }, vfs.ErrNotSync)
	})
	t.Run("the caller loses the permission", func(t *testing.T) {
		step := testCallsEdit(2, func(r *inode.Record) { r.Mode, r.UID, r.GID = 0o600, testOther.UID, testOther.GID })
		testCallsCut(t, false, step, func(fs *testFS) { testCallsWantWhole(fs, testOther) }, vfs.ErrAcces)
	})
	t.Run("the file is removed", func(t *testing.T) {
		step := func(s *change.Step) error {
			if err := s.Unlink(inode.Root, "file"); err != nil {
				return err
			}
			return s.Free(2, inode.Root)
		}
		testCallsCut(t, true, step, func(fs *testFS) { testRemoveWantName(t, fs, inode.Root, "file", 0) }, vfs.ErrStale)
	})
}

// ADR 0026 §2 and ADR 0069 §8: the sticky bit refuses a call before anything looks at the kind of an entry, or at what
// is in it. The owner of the directory gets the other status for the same call, so the entries are as the test needs.
func TestCallsStickyComesFirst(t *testing.T) {
	const own, foreign = 700, 800 // testOther is 700, and the directory is of testOwner
	fs := testOpen(t, testMake(t, testChunk), nil)
	r := testRecord(vfs.TypeDir, inode.Root)
	r.Mode = 0o1777
	d := fs.add(inode.Root, "sticky", r)
	h := fs.handle(d)
	numbers := make(map[string]inode.Number)
	for _, e := range []struct {
		name string
		kind vfs.FileType
		uid  uint32
	}{
		{"file", vfs.TypeReg, foreign},
		{"empty", vfs.TypeDir, foreign},
		{"full", vfs.TypeDir, foreign},
		{"own file", vfs.TypeReg, own},
		{"own directory", vfs.TypeDir, own},
	} {
		r := testRecord(e.kind, d)
		r.UID, r.GID = e.uid, e.uid
		numbers[e.name] = fs.add(d, e.name, r)
	}
	in := fs.add(numbers["full"], "in", testRecord(vfs.TypeReg, 0))

	remove := func(name string) func(vfs.Caller) error {
		return func(c vfs.Caller) error { return testRemoveFile(fs, c, h, name) }
	}
	rmdir := func(name string) func(vfs.Caller) error {
		return func(c vfs.Caller) error { return testRemoveDir(fs, c, h, name) }
	}
	rename := func(from, to string) func(vfs.Caller) error {
		return func(c vfs.Caller) error { return testRenameDo(fs, c, h, from, h, to) }
	}
	for _, test := range []struct {
		what      string
		call      func(vfs.Caller) error
		otherwise vfs.Status // for the owner of the directory
	}{
		{"Rmdir of a file", rmdir("file"), vfs.ErrNotDir},
		{"Remove of an empty directory", remove("empty"), vfs.ErrIsDir},
		{"Remove of a full directory", remove("full"), vfs.ErrIsDir},
		{"Rmdir of a full directory", rmdir("full"), vfs.ErrNotEmpty},
		{"Rename of a foreign file onto a directory", rename("file", "empty"), vfs.ErrIsDir},
		{"Rename of an own file onto a foreign directory", rename("own file", "empty"), vfs.ErrIsDir},
		{"Rename of an own directory onto a foreign file", rename("own directory", "file"), vfs.ErrNotDir},
		{"Rename of an own directory onto a foreign full one", rename("own directory", "full"), vfs.ErrNotEmpty},
	} {
		testMutateWant(t, test.what+" by somebody else", test.call(testOther), vfs.ErrPerm, "§8")
		testMutateWant(t, test.what+" by the owner of the directory", test.call(testOwner), test.otherwise, "§8")
		for name, n := range numbers {
			testRemoveWantName(t, fs, d, name, n)
		}
		testRemoveWantName(t, fs, numbers["full"], "in", in)
	}
}

// testCallsMade is what a call that makes an object returned.
type testCallsMade struct {
	h    vfs.Handle
	attr vfs.Attr
	err  error
}

// testCallsMake makes such a call with a limit.
func testCallsMake(fs *testFS, what string, call func(context.Context) (vfs.Handle, vfs.Attr, error)) testCallsMade {
	fs.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan testCallsMade, 1)
	go func() {
		h, attr, err := call(ctx)
		done <- testCallsMade{h, attr, err}
	}()
	return testGet(fs.t, what+" returns", done)
}

// testCallsExclusive is CreateExclusive in the root directory by its owner, with a limit.
func testCallsExclusive(fs *testFS, name string, verf [8]byte) testCallsMade {
	fs.t.Helper()
	return testCallsMake(fs, "CreateExclusive", func(ctx context.Context) (vfs.Handle, vfs.Attr, error) {
		return fs.CreateExclusive(ctx, testOwner, fs.Root(), name, verf)
	})
}

// vfs.SetTime and ADR 0031: the Time beside DontChange is not read. Code that looks at Time and not at How sets it,
// refuses the call of somebody who may set no time, or takes the verifier away.
func TestCallsDontChangeIgnoresItsTime(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	verf := [8]byte{1, 2, 3, 4, 5, 6, 7, 8}
	made := testCallsExclusive(fs, "new", verf)
	if made.err != nil {
		t.Fatalf("CreateExclusive = %v, want nil (ADR 0069 §8)", made.err)
	}
	n := inode.Number(made.attr.FileID)
	before := testSetAttrStateOf(fs, n)
	fs.clock.set(time.Minute)
	sa := vfs.SetAttr{
		ATime: vfs.SetTime{How: vfs.DontChange, Time: testStart.Add(-time.Hour)},
		MTime: vfs.SetTime{How: vfs.DontChange, Time: testStart.Add(time.Hour)},
	}
	for _, test := range []struct {
		what string
		c    vfs.Caller
	}{
		{"the owner", testOwner},
		{"somebody who may set no time", testOther},
	} {
		attr, err := testSetAttrCall(fs, test.c, made.h, sa)
		testMutateWant(t, "SetAttr of two times with DontChange by "+test.what, err, nil, "§7")
		if err == nil && !testLookupSame(attr, before.attr) {
			t.Errorf("SetAttr with DontChange by %s gives %+v, want %+v as before (vfs.SetTime)", test.what, attr, before.attr)
		}
		testSetAttrUnchanged(fs, "after a SetAttr with DontChange by "+test.what, n, before)
		if again := testCallsExclusive(fs, "new", verf); again.err != nil || !bytes.Equal(again.h, made.h) {
			t.Errorf("CreateExclusive after a SetAttr with DontChange by %s = %x, %v, want the file %x and nil (vfs.FS)",
				test.what, again.h, again.err, made.h)
		}
	}
}

// ADR 0007 §3 and §7: Mkdir and Symlink do not look at the size, so none is too large, and none is applied.
func TestCallsMakingIgnoresTheSize(t *testing.T) {
	const target = "a/target"
	fs := testOpen(t, testMake(t, testChunk), nil)
	for _, kind := range []struct {
		name string
		made vfs.FileType
		call func(ctx context.Context, name string, sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error)
	}{
		{"Mkdir", vfs.TypeDir, func(ctx context.Context, name string, sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
			return fs.Mkdir(ctx, testOwner, fs.Root(), name, sa)
		}},
		{"Symlink", vfs.TypeLnk, func(ctx context.Context, name string, sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
			return fs.Symlink(ctx, testOwner, fs.Root(), name, target, sa)
		}},
	} {
		do := func(name string, sa vfs.SetAttr) testCallsMade {
			return testCallsMake(fs, kind.name, func(ctx context.Context) (vfs.Handle, vfs.Attr, error) {
				return kind.call(ctx, name, sa)
			})
		}
		plain := do(kind.name, vfs.SetAttr{})
		if plain.err != nil {
			t.Fatalf("%s without a size = %v, want nil (ADR 0069 §8)", kind.name, plain.err)
		}
		for _, size := range []uint64{0, 1, fs.MaxFileSize(), fs.MaxFileSize() + 1, math.MaxUint64} {
			what := fmt.Sprintf("%s with the size %d", kind.name, size)
			made := do(what, vfs.SetAttr{Size: &size})
			if made.err != nil {
				t.Errorf("%s = %v, want nil (ADR 0007 §3)", what, made.err)
				continue
			}
			testRemoveWantName(t, fs, inode.Root, what, inode.Number(made.attr.FileID))
			attr, err := fs.getAttr(context.Background(), made.h)
			if err != nil || attr.Type != kind.made || attr.Size != plain.attr.Size || made.attr.Size != plain.attr.Size {
				t.Errorf("%s made the size %d, and GetAttr = type %d, size %d, %v, want type %d and size %d (ADR 0007 §3)",
					what, made.attr.Size, attr.Type, attr.Size, err, kind.made, plain.attr.Size)
			}
		}
	}
}

// testCallsCount is the number of names in the root directory.
func testCallsCount(fs *testFS) uint64 {
	fs.t.Helper()
	var count uint64
	fs.step(func(s *change.Step) error {
		o, _, err := s.Object(inode.Root)
		count = uint64(o.Count)
		return err
	})
	return count
}

// testCallsTogether makes one CreateExclusive of a name for each verifier, all at the same time. The answers have the
// order of the verifiers.
func testCallsTogether(fs *testFS, name string, verifiers [][8]byte) []testCallsMade {
	fs.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := make(chan struct{})
	done := make([]chan testCallsMade, len(verifiers))
	for i, verf := range verifiers {
		done[i] = make(chan testCallsMade, 1)
		go func() {
			<-start
			h, attr, err := fs.CreateExclusive(ctx, testOwner, fs.Root(), name, verf)
			done[i] <- testCallsMade{h, attr, err}
		}()
	}
	close(start)
	made := make([]testCallsMade, len(verifiers))
	for i := range made {
		made[i] = testGet(fs.t, "each CreateExclusive returns", done[i])
	}
	return made
}

// vfs.FS.CreateExclusive, ADR 0041 §7: many calls for one name at once. Code that looks for the name in one step and
// makes the file in another one makes two files, or refuses a call that has the verifier of the file.
func TestCallsExclusiveTogether(t *testing.T) {
	const (
		calls = 16
		names = 30
	)
	// verifier is another one for each i.
	verifier := func(i int) (verf [8]byte) {
		binary.BigEndian.PutUint64(verf[:], uint64(i)+1)
		return verf
	}
	// open gives a mount in which no call waits for a point, so the rounds are quick.
	open := func(t *testing.T) *testFS {
		return testOpen(t, testMake(t, testChunk), func(o *Options) { o.AsyncNamespace = true })
	}
	// wantFile wants that the name leads to this file, that it has the verifier, and that it is the only new entry.
	wantFile := func(fs *testFS, name string, made testCallsMade, verf [8]byte, before uint64) {
		fs.t.Helper()
		n := inode.Number(made.attr.FileID)
		testRemoveWantName(fs.t, fs, inode.Root, name, n)
		if h := fs.handle(n); !bytes.Equal(h, made.h) {
			fs.t.Errorf("the file %q has the handle %x, want %x, which the call gave (vfs.FS.CreateExclusive)", name, h, made.h)
		}
		if r := fs.record(n); !r.Exclusive || r.Verifier != verf {
			fs.t.Errorf("the file %q has the verifier %v, %v, want %v (vfs.FS.CreateExclusive)", name, r.Exclusive, r.Verifier, verf)
		}
		if got := testCallsCount(fs); got != before+1 {
			fs.t.Errorf("after %d calls for %q the directory has %d names, want %d (ADR 0041 §7)", calls, name, got, before+1)
		}
	}

	t.Run("one verifier", func(t *testing.T) {
		fs := open(t)
		for i := range names {
			name, before := fmt.Sprintf("new %d", i), testCallsCount(fs)
			made := testCallsTogether(fs, name, slices.Repeat([][8]byte{verifier(i)}, calls))
			for k, a := range made {
				if a.err != nil || !bytes.Equal(a.h, made[0].h) {
					t.Fatalf("call %d of %d for %q with one verifier = %x, %v, want %x as the first one, and nil (vfs.FS)",
						k, calls, name, a.h, a.err, made[0].h)
				}
			}
			wantFile(fs, name, made[0], verifier(i), before)
		}
	})
	t.Run("a verifier each", func(t *testing.T) {
		fs := open(t)
		var verifiers [][8]byte
		for k := range calls {
			verifiers = append(verifiers, verifier(k))
		}
		for i := range names {
			name, before := fmt.Sprintf("new %d", i), testCallsCount(fs)
			made := testCallsTogether(fs, name, verifiers)
			winner := -1
			for k, a := range made {
				switch {
				case a.err == nil && winner < 0:
					winner = k
				case a.err != vfs.ErrExist:
					t.Fatalf("call %d of %d for %q with a verifier each = %v, want one nil, and else ErrExist (ADR 0041 §7)",
						k, calls, name, a.err)
				}
			}
			if winner < 0 {
				t.Fatalf("none of the %d calls for %q made the file, want one (ADR 0041 §7)", calls, name)
			}
			wantFile(fs, name, made[winner], verifiers[winner], before)
		}
	})
}

// ADR 0069 §6: writers that share each chunk lose no byte of each other, beside points that take the chunks away from
// under them. Code that reads a chunk, waits, and writes the whole chunk back would lose the ranges of the others.
func TestCallsWritersShareChunks(t *testing.T) {
	const (
		part    = 512
		chunks  = 4
		size    = chunks * int(testChunk)
		parts   = size / part
		writers = int(testChunk) / part // so each writer has one part of each chunk
		rounds  = 7                     // with 32 parts, testBytes gives other bytes for each part and round
	)
	fs := testOpen(t, testSetAttrStock(t), nil)
	h := fs.handle(4) // It is empty.
	content := func(i, round int) []byte { return testBytes(i*rounds+round, part) }
	// The parts take turns: a stable one, and an unstable one.
	stability := func(i int) vfs.Stability {
		if i%2 == 0 {
			return vfs.FileSync
		}
		return vfs.Unstable
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	written := make(chan error, writers)
	for writer := range writers {
		go func() {
			for round := range rounds {
				for i := writer; i < parts; i += writers {
					how := stability(i)
					count, answered, err := fs.Write(ctx, testOwner, h, uint64(i*part), content(i, round), how)
					if err != nil || count != part || answered != how {
						written <- fmt.Errorf("round %d of part %d: Write = %d, %d, %v, want %d, %d and nil (ADR 0069 §7)",
							round, i, count, answered, err, part, how)
						return
					}
				}
			}
			written <- nil
		}()
	}
	stop := make(chan struct{})
	committed := make(chan error, 1)
	go func() {
		for {
			if err := fs.Commit(ctx, h, 0, 0); err != nil {
				committed <- fmt.Errorf("Commit beside the writers = %v, want nil (ADR 0069 §7)", err)
				return
			}
			select {
			case <-stop:
				committed <- nil
				return
			default:
			}
		}
	}()
	for range writers {
		if err := testGet(t, "a writer ends", written); err != nil {
			t.Error(err)
		}
	}
	close(stop)
	if err := testGet(t, "the loop of Commit ends", committed); err != nil {
		t.Error(err)
	}
	if t.Failed() {
		return
	}

	var want []byte
	for i := range parts {
		want = append(want, content(i, rounds-1)...)
	}
	testReadWant(fs, "after the writers", h, want, 0, uint32(size))

	// The first mount still runs, and has not stored its last changes for this one. So it is as after a crash.
	got := testReadCall(testSetAttrSecond(fs), testOwner, h, 0, uint32(size))
	if got.err != nil || len(got.data) > size {
		t.Fatalf("Read in a second mount = %d bytes, %v, want at most %d and nil (ADR 0069 §3)", len(got.data), got.err, size)
	}
	// The end of the file can be an unstable part that was never stored.
	stored := make([]byte, size)
	copy(stored, got.data)
	for i := range parts {
		p := stored[i*part : (i+1)*part]
		if stability(i) == vfs.FileSync {
			if !bytes.Equal(p, content(i, rounds-1)) {
				t.Errorf("in a second mount part %d has not the last bytes of its FileSync writes (vfs.FS.Commit, ADR 0069 §6)", i)
			}
			continue
		}
		isKnown := bytes.Equal(p, make([]byte, part))
		for round := range rounds {
			isKnown = isKnown || bytes.Equal(p, content(i, round))
		}
		if !isKnown {
			t.Errorf("in a second mount part %d has neither zeros nor the bytes of one of its unstable writes (ADR 0069 §6)", i)
		}
	}
}

// testCallsBroken is a mount in which the chunk 1 of the files 2 and 3 is broken, and a Read has found that. Both files
// have the same bytes there. The file 4 has others.
type testCallsBroken struct {
	fs      *testFS
	key     string // of the broken object
	sound   []byte // what it had
	shared  []byte // the bytes of the chunk
	content map[inode.Number][]byte
}

// testCallsBreak makes a testCallsBroken. break1 breaks an object of the bucket.
func testCallsBreak(t *testing.T, break1 func(b *testBucket, key string) (repair func())) *testCallsBroken {
	t.Helper()
	const chunk = int(testChunk)
	shared := testBytes(50, chunk)
	x := &testCallsBroken{shared: shared, content: map[inode.Number][]byte{
		2: slices.Concat(testBytes(2, chunk), shared),
		3: slices.Concat(testBytes(3, chunk), shared),
		4: slices.Concat(testBytes(4, chunk), testBytes(60, chunk)),
	}}
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		for n, p := range x.content {
			r := testRecord(vfs.TypeReg, 0)
			r.Tree = s.file(p)
			s.put(n, r)
		}
	})
	// The mount has no cache, so each Read asks the bucket.
	x.fs = testOpen(t, b, nil)
	x.key = x.fs.chunkKey(2, 1)
	if second, third := x.fs.chunkKey(3, 1), x.fs.chunkKey(4, 1); second != x.key || third == x.key {
		t.Fatalf("the chunks have the keys %q, %q and %q, and the test needs only the first two alike", x.key, second, third)
	}
	var err error
	x.sound, err = b.plain().Get(context.Background(), x.key)
	testMust(t, "Get of the sound object", err)

	// This Read verifies the block. From now on the mount would not upload it, if the next Read told it nothing.
	testReadWant(x.fs, "before the damage", x.fs.handle(2), x.content[2], 0, 2*testChunk)
	break1(b, x.key)
	got := testReadCall(x.fs, testOwner, x.fs.handle(2), uint64(testChunk), testChunk)
	testMutateWant(t, "Read of the broken chunk", got.err, vfs.ErrIO, "§5")
	return x
}

// written notes that the chunk 1 of the file n now has the shared bytes.
func (x *testCallsBroken) written(n inode.Number) {
	x.content[n] = slices.Concat(x.content[n][:testChunk], x.shared)
}

// wantRepaired wants the right object in the bucket, and that every file can be read in this mount and in a new one.
func (x *testCallsBroken) wantRepaired() {
	x.fs.t.Helper()
	got, err := x.fs.bucket.plain().Get(context.Background(), x.key)
	if err != nil || !bytes.Equal(got, x.sound) {
		x.fs.t.Errorf("after the Write the object has %d bytes, %v, want the %d bytes that it had before the damage (ADR 0061)",
			len(got), err, len(x.sound))
	}
	second := testSetAttrSecond(x.fs)
	for _, n := range []inode.Number{2, 3, 4} {
		h := x.fs.handle(n)
		testReadWant(x.fs, fmt.Sprintf("of the file %d after the repair", n), h, x.content[n], 0, 2*testChunk)
		testReadWant(second, fmt.Sprintf("of the file %d in a new mount", n), h, x.content[n], 0, 2*testChunk)
	}
}

// ADR 0061 and ADR 0064: a write of the same bytes uploads a block again that a fetch found broken, and that repairs
// each file that has it. Code that skips a block that the mount has verified once, or whose name the file has already,
// leaves it broken and still returns nil.
func TestCallsWriteRepairsAChunk(t *testing.T) {
	for _, broken := range []struct {
		name   string
		break1 func(b *testBucket, key string) (repair func())
	}{
		{"damaged", (*testBucket).damage},
		{"lost", (*testBucket).lose},
	} {
		for _, to := range []struct {
			name string
			n    inode.Number
		}{
			{"the first file", 2},
			{"a third file", 4},
		} {
			t.Run(broken.name+", with a Write to "+to.name, func(t *testing.T) {
				x := testCallsBreak(t, broken.break1)
				testWriteDo(x.fs, x.fs.handle(to.n), uint64(testChunk), x.shared, vfs.FileSync, vfs.FileSync)
				x.written(to.n)
				x.wantRepaired()
			})
		}
		// ADR 0068 §9: the Write waits while the upload fails, and gives ErrJukebox if its wait ends. The change stays, and
		// so does the need for the upload. Code that forgets that need with the first try never repairs the chunk.
		t.Run(broken.name+", and the first upload fails", func(t *testing.T) {
			x := testCallsBreak(t, broken.break1)
			fs, h := x.fs, x.fs.handle(4)
			before := fs.bucket.puts(testKey(x.key))
			fs.bucket.failPuts(testKey(x.key), errors.New("503 for the repair"))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan testWriteAnswer, 1)
			go func() {
				count, how, err := fs.Write(ctx, testOwner, h, uint64(testChunk), x.shared, vfs.FileSync)
				done <- testWriteAnswer{count, how, err}
			}()
			testUntil(t, "the log says that a point failed", func() bool { return fs.log.has(testNotStoredLine) })
			if fs.bucket.puts(testKey(x.key)) == before {
				t.Error("the point failed without an upload of the broken chunk, want one (ADR 0061)")
			}
			select {
			case got := <-done:
				t.Fatalf("Write = %+v while its upload fails, want it to wait (ADR 0068 §9)", got)
			default:
			}
			cancel()
			if got := testGet(t, "Write returns after the end of its ctx", done); got.err != vfs.ErrJukebox || got.count != 0 {
				t.Errorf("Write whose upload failed = %d, %v, want 0 and ErrJukebox (ADR 0068 §9)", got.count, got.err)
			}
			fs.bucket.failPuts(nil, nil)
			fs.flushAfterFailure()
			x.written(4)
			x.wantRepaired()
		})
	}
}
