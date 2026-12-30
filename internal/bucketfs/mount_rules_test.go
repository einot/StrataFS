package bucketfs

// Tests of what a whole mount promises, over all its calls (part K6 of the cutover): the choice of unconditional
// writes, a bucket that another writer has taken, the time after Close, and calls beside a write that is under way.
// The rules are in ADR 0021, ADR 0023, ADR 0067 §8, ADR 0068 §9, §10 and §13, and ADR 0069 §1 to §6.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/store"
	"strata/internal/vfs"
)

const (
	testRulesFsinfo = "fsinfo"

	// The objects of testRulesStock. The record of each is in a block of its own.
	testRulesFile = inode.Number(300)
	testRulesDir  = inode.Number(600)
	testRulesLink = inode.Number(900)

	testRulesTarget = "a target that is not there"

	// testRulesTheirsLine is the line of internal/volume for an fsinfo of another writer (ADR 0067 §9).
	testRulesTheirsLine = "another writer has written this bucket; copy what this mount has not stored before you stop it, and stop the other writer before you mount again"
)

// testRulesContent is the stored content of the file: three chunks, the last one short.
func testRulesContent() []byte { return testBytes(7, 2*int(testChunk)+500) }

// testRulesOver is p with q written at off.
func testRulesOver(p []byte, off int, q []byte) []byte {
	p = bytes.Clone(p)
	copy(p[off:], q)
	return p
}

// testRulesStock is a bucket whose root directory has a file of 0644, an empty directory of 0755 and a symlink. All
// belong to testOwner.
func testRulesStock(t testing.TB) *testBucket {
	t.Helper()
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s,
			dir.Entry{Number: uint64(testRulesFile), Type: vfs.TypeReg, Name: "file"},
			dir.Entry{Number: uint64(testRulesDir), Type: vfs.TypeDir, Name: "directory"},
			dir.Entry{Number: uint64(testRulesLink), Type: vfs.TypeLnk, Name: "link"})
		file := testRecord(vfs.TypeReg, 0)
		file.Tree = s.file(testRulesContent())
		s.put(testRulesFile, file)
		s.put(testRulesDir, testRecord(vfs.TypeDir, inode.Root))
		link := testRecord(vfs.TypeLnk, 0)
		link.Tree = s.file([]byte(testRulesTarget))
		s.put(testRulesLink, link)
	})
	return b
}

// testRulesNames is what a listing of the root directory of testRulesStock has, with these names beside it.
func testRulesNames(more ...string) []string {
	return slices.Sorted(slices.Values(append([]string{".", "..", "file", "directory", "link"}, more...)))
}

// testRulesHandles has the handles of testRulesStock.
type testRulesHandles struct{ root, file, dir, link vfs.Handle }

func testRulesHandlesOf(fs *testFS) testRulesHandles {
	fs.t.Helper()
	return testRulesHandles{
		root: fs.Root(),
		file: fs.handle(testRulesFile),
		dir:  fs.handle(testRulesDir),
		link: fs.handle(testRulesLink),
	}
}

// testRulesGet makes a call on its own goroutine. One that waits for ever ends the test after testLimit.
func testRulesGet[T any](t testing.TB, what string, call func() T) T {
	t.Helper()
	done := make(chan T, 1)
	go func() { done <- call() }()
	return testGet(t, what+" returns", done)
}

// testRulesList is the names in the root directory, sorted.
func testRulesList(fs *testFS, h testRulesHandles) ([]string, error) {
	entries, eof, _, err := fs.ReadDir(context.Background(), testOwner, h.root, 0, [8]byte{}, 65536, true)
	if err != nil {
		return nil, err
	}
	if !eof {
		return nil, errors.New("the listing has no eof")
	}
	var names []string
	for _, e := range entries {
		if e.Attr == nil || e.Handle == nil {
			return nil, fmt.Errorf("the entry %q has no attributes or no handle", e.Name)
		}
		names = append(names, e.Name)
	}
	slices.Sort(names)
	return names, nil
}

// testRulesState compares the names in the root directory and the content of the file.
func testRulesState(fs *testFS, when string, h testRulesHandles, names []string, content []byte) {
	fs.t.Helper()
	err := testRulesGet(fs.t, "ReadDir "+when, func() error {
		got, err := testRulesList(fs, h)
		if err == nil && !slices.Equal(got, names) {
			err = fmt.Errorf("the names %q", got)
		}
		return err
	})
	if err != nil {
		fs.t.Errorf("ReadDir %s = %v, want the names %q", when, err, names)
	}
	err = testRulesGet(fs.t, "Read "+when, func() error { return testRulesRead(fs, h, content) })
	if err != nil {
		fs.t.Errorf("Read %s = %v, want the right bytes", when, err)
	}
}

// testRulesRead reads the whole file, and gives an error if that is not content.
func testRulesRead(fs *testFS, h testRulesHandles, content []byte) error {
	p, eof, err := fs.Read(context.Background(), testOwner, h.file, 0, 4*testChunk)
	if err != nil {
		return err
	}
	if !eof || !bytes.Equal(p, content) {
		return fmt.Errorf("%d bytes and eof %v, which are not the %d bytes of the file", len(p), eof, len(content))
	}
	return nil
}

// testRulesAbandon closes a mount at the end of the test with a ctx that has ended, since its changes can never be
// stored. The Close of testOpen would try for testLimit.
func testRulesAbandon(fs *testFS) {
	fs.t.Cleanup(func() {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := testRulesGet(fs.t, "Close with a ctx that has ended", func() error { return fs.Close(ctx) })
		if err == nil && !fs.t.Failed() {
			fs.t.Error("Close = nil with changes that are not stored, want an error (ADR 0068 §13)")
		}
	})
}

// testRulesNoCondition is a store without conditional writes: it answers each with 501, and stores nothing. So puts
// of the bucket counts the unconditional writes alone.
type testRulesNoCondition struct{ *testBucket }

func (b testRulesNoCondition) PutIfMatch(ctx context.Context, key string, _ []byte, _ string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("put %s: %w", key, store.ErrUnsupported)
}

// TestRules_AllowUnconditional covers ADR 0021 and ADR 0067 §8: only a mount that was told so writes fsinfo without a
// condition. It fails if Open drops the option, or sets it always.
func TestRules_AllowUnconditional(t *testing.T) {
	ctx := context.Background()
	p := []byte("written without a condition")
	over := testRulesOver(testRulesContent(), 10, p)
	write := func(fs *testFS, h testRulesHandles, how vfs.Stability) error {
		_, _, err := fs.Write(ctx, testOwner, h.file, 10, p, how)
		return err
	}
	for _, tc := range []struct {
		name    string
		call    func(fs *testFS, h testRulesHandles) error
		failed  error // ADR 0068 §9, 2 minutes after the call came
		names   []string
		content []byte
	}{
		{"Mkdir", func(fs *testFS, h testRulesHandles) error {
			_, _, err := fs.Mkdir(ctx, testOwner, h.root, "new", vfs.SetAttr{})
			return err
		}, vfs.ErrIO, testRulesNames("new"), testRulesContent()},
		{"a stable Write", func(fs *testFS, h testRulesHandles) error {
			return write(fs, h, vfs.FileSync)
		}, vfs.ErrJukebox, testRulesNames(), over},
		{"an unstable Write and a Commit", func(fs *testFS, h testRulesHandles) error {
			if err := write(fs, h, vfs.Unstable); err != nil {
				return fmt.Errorf("the unstable Write: %w", err)
			}
			return fs.Commit(ctx, h.file, 0, 0)
		}, vfs.ErrJukebox, testRulesNames(), over},
	} {
		t.Run(tc.name+", without the option", func(t *testing.T) {
			b := testRulesStock(t)
			before, err := b.plain().Get(ctx, testRulesFsinfo)
			testMust(t, "Get of fsinfo", err)
			fs := testOpen(t, b, func(o *Options) { o.Objects = testRulesNoCondition{b} })
			testRulesAbandon(fs)
			h := testRulesHandlesOf(fs)
			done := make(chan error, 1)
			go func() { done <- tc.call(fs, h) }()
			testUntil(t, "the log says that a point failed", func() bool { return fs.log.has(testNotStoredLine) })
			fs.clock.set(2*time.Minute + time.Second)
			if err := testGet(t, "the call returns after 2 minutes", done); err != tc.failed {
				t.Errorf("the call = %v, want exactly %v (ADR 0068 §9)", err, tc.failed)
			}
			after, err := b.plain().Get(ctx, testRulesFsinfo)
			testMust(t, "Get of fsinfo", err)
			if puts := b.puts(testKey(testRulesFsinfo)); puts != 0 || !bytes.Equal(before, after) {
				t.Errorf("fsinfo got %d writes without a condition, and is the same: %v; want none, and true (ADR 0067 §8)",
					puts, bytes.Equal(before, after))
			}
		})
		t.Run(tc.name+", with the option", func(t *testing.T) {
			b := testRulesStock(t)
			fs := testOpen(t, b, func(o *Options) {
				o.Objects = testRulesNoCondition{b}
				o.AllowUnconditional = true
			})
			h := testRulesHandlesOf(fs)
			if err := testRulesGet(t, "the call", func() error { return tc.call(fs, h) }); err != nil {
				t.Fatalf("the call = %v, want nil (ADR 0067 §8)", err)
			}
			second := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
			testRulesState(second, "in a second mount", h, tc.names, tc.content)
		})
	}
}

// testRulesChange is a call that changes something.
type testRulesChange struct {
	name string
	call func(c vfs.Caller) error
}

// testRulesChanges is every kind of call that changes something. Each would succeed for testOwner in a mount of
// testRulesStock that takes changes, and the mode refuses each to testOther.
func testRulesChanges(fs *testFS, h testRulesHandles) []testRulesChange {
	ctx := context.Background()
	mode := uint32(0o600)
	write := func(how vfs.Stability) func(vfs.Caller) error {
		return func(c vfs.Caller) error {
			_, _, err := fs.Write(ctx, c, h.file, 3, []byte("refused"), how)
			return err
		}
	}
	create := func(excl bool) func(vfs.Caller) error {
		return func(c vfs.Caller) error {
			_, _, err := fs.Create(ctx, c, h.root, "refused", vfs.SetAttr{}, excl)
			return err
		}
	}
	return []testRulesChange{
		{"SetAttr", func(c vfs.Caller) error {
			_, err := fs.SetAttr(ctx, c, h.file, vfs.SetAttr{Mode: &mode})
			return err
		}},
		{"Write with Unstable", write(vfs.Unstable)},
		{"Write with DataSync", write(vfs.DataSync)},
		{"Write with FileSync", write(vfs.FileSync)},
		{"Create", create(false)},
		{"Create with excl", create(true)},
		{"CreateExclusive", func(c vfs.Caller) error {
			_, _, err := fs.CreateExclusive(ctx, c, h.root, "refused", [8]byte{1, 2, 3})
			return err
		}},
		{"Mkdir", func(c vfs.Caller) error {
			_, _, err := fs.Mkdir(ctx, c, h.root, "refused", vfs.SetAttr{})
			return err
		}},
		{"Symlink", func(c vfs.Caller) error {
			_, _, err := fs.Symlink(ctx, c, h.root, "refused", testRulesTarget, vfs.SetAttr{})
			return err
		}},
		{"Remove", func(c vfs.Caller) error {
			return fs.Remove(ctx, c, h.root, "file")
		}},
		{"Rmdir", func(c vfs.Caller) error {
			return fs.Rmdir(ctx, c, h.root, "directory")
		}},
		{"Rename", func(c vfs.Caller) error {
			return fs.Rename(ctx, c, h.root, "file", h.root, "refused")
		}},
	}
}

// testRulesWantRefused makes each of these calls for the owner and for somebody else, and wants exactly this error.
func testRulesWantRefused(t *testing.T, when string, changes []testRulesChange, want error, section string) {
	t.Helper()
	for _, change := range changes {
		for _, who := range []struct {
			name   string
			caller vfs.Caller
		}{
			{"the owner", testOwner},
			{"somebody else", testOther},
		} {
			what := fmt.Sprintf("%s by %s %s", change.name, who.name, when)
			err := testRulesGet(t, what, func() error { return change.call(who.caller) })
			if err != want {
				t.Errorf("%s = %v (%T), want exactly %v (%s)", what, err, err, want, section)
			}
		}
	}
}

// testRulesWantAccess asks for every bit, for the owner, for somebody else and for root.
func testRulesWantAccess(fs *testFS, when string, h testRulesHandles, takesChanges bool) {
	fs.t.Helper()
	const (
		read   = vfs.AccessRead
		lookup = vfs.AccessLookup
		change = vfs.AccessModify | vfs.AccessExtend
		remove = vfs.AccessDelete
		all    = read | lookup | change | remove | vfs.AccessExecute
	)
	for _, object := range []struct {
		name          string
		h             vfs.Handle
		reads, writes uint32
	}{
		{"the file", h.file, read, change},
		{"the directory", h.dir, read | lookup, change | remove},
		{"the root directory", h.root, read | lookup, change | remove},
	} {
		for _, who := range []struct {
			name     string
			caller   vfs.Caller
			mayWrite bool
		}{
			{"the owner", testOwner, true},
			{"somebody else", testOther, false},
			{"root", vfs.Caller{}, true},
		} {
			want := object.reads
			if takesChanges && who.mayWrite {
				want |= object.writes
			}
			what := fmt.Sprintf("Access of %s by %s %s", object.name, who.name, when)
			err := testRulesGet(fs.t, what, func() error {
				got, err := fs.Access(context.Background(), who.caller, object.h, all)
				if err == nil && got != want {
					err = fmt.Errorf("the bits %#x", got)
				}
				return err
			})
			if err != nil {
				fs.t.Errorf("%s = %v, want the bits %#x (vfs.FS.Access, ADR 0068 §9)", what, err, want)
			}
		}
	}
}

// TestRules_LostToAnotherWriter covers ADR 0068 §9 and §10, and ADR 0061 §10: a mount whose bucket another writer has
// taken stores nothing more, says so to each call, and goes on to show what it has.
func TestRules_LostToAnotherWriter(t *testing.T) {
	ctx := context.Background()
	b := testRulesStock(t)
	// Neither mount has ReadOnly. So a refusal of the second one comes from the loss of the bucket alone.
	first, fs := testOpen(t, b, nil), testOpen(t, b, nil)
	testRulesAbandon(fs)
	h := testRulesHandlesOf(fs)
	testRulesWantAccess(fs, "before the loss", h, true)

	mkdir := func(fs *testFS, name string) error {
		_, _, err := fs.Mkdir(ctx, testOwner, h.root, name, vfs.SetAttr{})
		return err
	}
	if err := testRulesGet(t, "Mkdir in the first mount", func() error { return mkdir(first, "first") }); err != nil {
		t.Fatalf("Mkdir in the first mount = %v, want nil (ADR 0068 §6)", err)
	}

	// The writers of the second mount. The write of fsinfo hangs until each of them waits for a point, so none can come
	// too late and be refused before its change.
	release := b.hangPuts(testKey(testRulesFsinfo))
	before := b.puts(testKey(testRulesFsinfo))
	p, moved := []byte("of the second mount"), testStart.Add(-time.Hour)
	writers := []testRulesChange{
		{"Mkdir", func(vfs.Caller) error {
			return mkdir(fs, "second directory")
		}},
		{"Create", func(c vfs.Caller) error {
			_, _, err := fs.Create(ctx, c, h.root, "second file", vfs.SetAttr{}, true)
			return err
		}},
		{"a stable Write", func(c vfs.Caller) error {
			_, _, err := fs.Write(ctx, c, h.file, 10, p, vfs.FileSync)
			return err
		}},
		{"SetAttr", func(c vfs.Caller) error {
			_, err := fs.SetAttr(ctx, c, h.dir, vfs.SetAttr{MTime: vfs.SetTime{How: vfs.SetToClientTime, Time: moved}})
			return err
		}},
	}
	var done []<-chan error
	for _, w := range writers {
		c := make(chan error, 1)
		go func() { c <- w.call(testOwner) }()
		done = append(done, c)
	}
	// A call that waits for a point asks for what is left of its 2 minutes, and this clock stands still (ADR 0068 §13).
	testUntil(t, "each writer waits for a point", func() bool { return fs.clock.timersOf(2*time.Minute) >= len(writers) })
	testUntil(t, "a point writes fsinfo", func() bool { return b.puts(testKey(testRulesFsinfo)) > before })
	release()
	for i, w := range writers {
		if err := testGet(t, w.name+" returns when its point finds another writer", done[i]); err != vfs.ErrIO {
			t.Errorf("%s that waits when its point finds another writer = %v, want exactly ErrIO (ADR 0068 §9)", w.name, err)
		}
	}
	if !fs.log.has(testRulesTheirsLine) {
		t.Errorf("the log has no line %q, and the test needs a mount that lost its bucket (ADR 0067 §9)", testRulesTheirsLine)
	}

	puts := b.puts(testAny)
	commit := func() error { return fs.Commit(ctx, h.file, 0, 0) }
	if err := testRulesGet(t, "Commit after the loss", commit); err != vfs.ErrIO {
		t.Errorf("Commit after the loss = %v, want exactly ErrIO (ADR 0068 §9)", err)
	}
	// The mode of each object refuses somebody else with ErrAcces or ErrPerm. The mount is asked first (ADR 0069 §6).
	testRulesWantRefused(t, "after the loss", testRulesChanges(fs, h), vfs.ErrROFS, "ADR 0068 §9, ADR 0069 §6")
	testRulesWantAccess(fs, "after the loss", h, false)

	// The reads go on, and show the changes that were not stored.
	names, content := testRulesNames("second directory", "second file"), testRulesOver(testRulesContent(), 10, p)
	testRulesState(fs, "after the loss", h, names, content)
	if attr, err := fs.getAttr(ctx, h.dir); err != nil || !attr.MTime.Equal(moved) {
		t.Errorf("GetAttr of the directory after the loss = %+v, %v, want the mtime %v, which was not stored (ADR 0068 §9)",
			attr, err, moved)
	}
	for _, tc := range []struct {
		name string
		want error
	}{
		{"file", nil},
		{"second directory", nil},
		{"second file", nil},
		{"first", vfs.ErrNoEnt},
	} {
		err := testRulesGet(t, "Lookup of "+tc.name, func() error {
			_, _, err := fs.Lookup(ctx, testOwner, h.root, tc.name)
			return err
		})
		if err != tc.want {
			t.Errorf("Lookup of %q after the loss = %v, want %v (ADR 0068 §9)", tc.name, err, tc.want)
		}
	}

	// Each timer that could still start a point is over then. Close waits for all that runs, and makes no last point.
	fs.clock.set(2 * time.Hour)
	if err := testRulesGet(t, "Close after the loss", func() error { return fs.Close(ctx) }); err == nil {
		t.Error("Close after the loss = nil, want an error, since changes are not stored (ADR 0068 §13)")
	}
	if made := b.puts(testAny) - puts; made != 0 {
		t.Errorf("the mount sent %d writes after the loss, want none (ADR 0068 §9)", made)
	}

	third := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
	testRulesState(third, "in a third mount", h, testRulesNames("first"), testRulesContent())
	if attr, err := third.getAttr(ctx, h.dir); err != nil || !attr.MTime.Equal(testStart) {
		t.Errorf("GetAttr of the directory in a third mount = %+v, %v, want the stored mtime %v (ADR 0068 §9)",
			attr, err, testStart)
	}
}

// TestRules_AfterClose covers ADR 0068 §10 and §13: a closed mount answers each change, and Commit, with ErrJukebox, so
// that a client asks the next mount. ErrROFS or ErrIO would tell a program that its write has failed for good.
func TestRules_AfterClose(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name       string
		isReadOnly bool
		close      func(t *testing.T, fs *testFS, h testRulesHandles)
	}{
		{"a clean Close", false, func(t *testing.T, fs *testFS, _ testRulesHandles) {
			if err := testRulesGet(t, "Close", func() error { return fs.Close(ctx) }); err != nil {
				t.Fatalf("Close = %v, want nil (ADR 0069 §1)", err)
			}
		}},
		{"a Close that failed", false, func(t *testing.T, fs *testFS, h testRulesHandles) {
			err := testRulesGet(t, "an unstable Write", func() error {
				_, _, err := fs.Write(ctx, testOwner, h.file, 0, []byte("never stored"), vfs.Unstable)
				return err
			})
			if err != nil {
				t.Fatalf("an unstable Write = %v, want nil (ADR 0068 §6)", err)
			}
			fs.bucket.failPuts(testBlockKey, errors.New("503 for an upload"))
			closing, cancel := context.WithCancel(ctx)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- fs.Close(closing) }()
			// Close tries again until its ctx ends, with pauses on the clock of the test.
			testUntil(t, "the store refuses the last point", func() bool { return fs.log.has(testNotStoredLine) })
			cancel()
			if err := testGet(t, "Close returns after the end of its ctx", done); err == nil {
				t.Fatal("Close = nil while no block can be uploaded, want an error (ADR 0069 §1)")
			}
			// From now on a write would succeed, so nothing but the mount prevents it.
			fs.bucket.failPuts(nil, nil)
		}},
		{"the Close of a read-only mount", true, func(t *testing.T, fs *testFS, _ testRulesHandles) {
			if err := testRulesGet(t, "Close", func() error { return fs.Close(ctx) }); err != nil {
				t.Fatalf("Close = %v, want nil (ADR 0069 §1)", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := testRulesStock(t)
			fs := testOpen(t, b, func(o *Options) { o.ReadOnly = tc.isReadOnly })
			h := testRulesHandlesOf(fs)
			tc.close(t, fs, h)
			puts := b.puts(testAny)
			changes := append(testRulesChanges(fs, h), testRulesChange{"Commit", func(vfs.Caller) error {
				return fs.Commit(ctx, h.file, 0, 0)
			}})
			testRulesWantRefused(t, "after "+tc.name, changes, vfs.ErrJukebox, "ADR 0068 §10, §13")
			if made := b.puts(testAny) - puts; made != 0 {
				t.Errorf("the closed mount sent %d writes, want none (ADR 0068 §13)", made)
			}
		})
	}
}

// testRulesReads is each call that reads. Each gives an error if its answer is not the right one for testRulesStock
// with this content of the file.
func testRulesReads(fs *testFS, h testRulesHandles, content []byte) []struct {
	name string
	call func() error
} {
	ctx := context.Background()
	return []struct {
		name string
		call func() error
	}{
		{"GetAttr", func() error {
			attr, err := fs.GetAttr(ctx, h.file)
			if err == nil && (attr.FileID != uint64(testRulesFile) || attr.Size != uint64(len(content))) {
				err = fmt.Errorf("the wrong attributes %+v", attr)
			}
			return err
		}},
		{"Access", func() error {
			got, err := fs.Access(ctx, testOwner, h.file, vfs.AccessRead|vfs.AccessExecute)
			if err == nil && got != vfs.AccessRead {
				err = fmt.Errorf("the wrong bits %#x", got)
			}
			return err
		}},
		{"Lookup", func() error {
			got, attr, err := fs.Lookup(ctx, testOwner, h.root, "directory")
			if err == nil && (!bytes.Equal(got, h.dir) || attr.FileID != uint64(testRulesDir)) {
				err = fmt.Errorf("the wrong object %x, %+v", got, attr)
			}
			return err
		}},
		{"ReadLink", func() error {
			got, err := fs.ReadLink(ctx, h.link)
			if err == nil && got != testRulesTarget {
				err = fmt.Errorf("the wrong target %q", got)
			}
			return err
		}},
		{"ReadDir", func() error {
			got, err := testRulesList(fs, h)
			if err == nil && !slices.Equal(got, testRulesNames()) {
				err = fmt.Errorf("the wrong names %q", got)
			}
			return err
		}},
		{"Read", func() error {
			return testRulesRead(fs, h, content)
		}},
		{"FSStat", func() error {
			got, err := fs.FSStat(ctx, h.root)
			if err == nil && got.TotalFiles-got.FreeFiles != 4 {
				err = fmt.Errorf("the wrong number of objects in %+v", got)
			}
			return err
		}},
	}
}

// TestRules_NoCallWaitsForAWrite covers ADR 0023 and ADR 0068 §4: a point holds no lock that a call of a client needs
// while it uploads a block or writes fsinfo. A lock held over either write would let each call here hang with it.
func TestRules_NoCallWaitsForAWrite(t *testing.T) {
	ctx := context.Background()
	for _, write := range []struct {
		name  string
		match func(key string) bool
	}{
		{"the upload of a block", testBlockKey},
		{"the write of fsinfo", testKey(testRulesFsinfo)},
	} {
		for _, isClose := range []bool{false, true} {
			ending := "Commit"
			if isClose {
				ending = "Close"
			}
			t.Run(write.name+" in a "+ending, func(t *testing.T) {
				b := testRulesStock(t)
				fs := testOpen(t, b, func(o *Options) { o.CacheBytes = 8 * testMiB })
				h := testRulesHandlesOf(fs)
				unstable := func(off int, p []byte) error {
					return testRulesGet(t, "an unstable Write", func() error {
						_, _, err := fs.Write(ctx, testOwner, h.file, uint64(off), p, vfs.Unstable)
						return err
					})
				}
				read := func(when string, content []byte) {
					t.Helper()
					for _, r := range testRulesReads(fs, h, content) {
						if err := testRulesGet(t, r.name+" "+when, r.call); err != nil {
							t.Errorf("%s %s: %v, want the right answer (ADR 0068 §4)", r.name, when, err)
						}
					}
				}

				waiting, later := []byte("waits for the point"), []byte("comes beside the point")
				if err := unstable(10, waiting); err != nil {
					t.Fatalf("an unstable Write = %v, want nil (ADR 0068 §6)", err)
				}
				content := testRulesOver(testRulesContent(), 10, waiting)
				read("before the point, which fills the cache", content)

				release := b.hangPuts(write.match)
				before := b.puts(write.match)
				done := make(chan error, 1)
				go func() {
					if isClose {
						done <- fs.Close(ctx)
					} else {
						done <- fs.Commit(ctx, h.file, 0, 0)
					}
				}()
				testUntil(t, write.name+" begins", func() bool { return b.puts(write.match) > before })
				when := "during " + write.name + " in a " + ending
				read(when, content)
				off := int(testChunk) + 20
				switch err := unstable(off, later); {
				case err == nil:
					content = testRulesOver(content, off, later)
				case !isClose || err != vfs.ErrJukebox:
					t.Errorf("an unstable Write %s = %v, want nil, or in a Close also ErrJukebox (ADR 0068 §6, §10)",
						when, err)
				}
				read(when+", after a Write", content)
				select {
				case err := <-done:
					t.Fatalf("%s = %v while %s hangs, and the test needs it to wait", ending, err, write.name)
				default:
				}

				release()
				if err := testGet(t, ending+" returns when the write goes on", done); err != nil {
					t.Fatalf("%s = %v, want nil (ADR 0068 §13)", ending, err)
				}
				// A Commit promises only what came before it. A Close stores each change that it did not refuse.
				if !isClose {
					again := func() error { return fs.Commit(ctx, h.file, 0, 0) }
					if err := testRulesGet(t, "a second Commit", again); err != nil {
						t.Fatalf("a second Commit = %v, want nil (ADR 0068 §13)", err)
					}
				}
				second := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
				testRulesState(second, "in a second mount", h, testRulesNames(), content)
			})
		}
	}
}
