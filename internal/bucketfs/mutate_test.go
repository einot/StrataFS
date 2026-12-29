package bucketfs

// Tests of the helper of ADR 0069 §6: apply, which makes every change, and lookAtName, the look before Enter.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime"
	"slices"
	"testing"
	"time"

	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/point"
	"strata/internal/policy"
	"strata/internal/vfs"
)

// The lines of the log that these tests look for.
const (
	testMutateLostLine       = "an object of the filesystem cannot be read"
	testMutateMatchLine      = "a name does not match its object"
	testMutateBrokenStepLine = "a step broke a contract inside strata and changed nothing"
	testMutateBrokenCallLine = "a call broke a contract inside strata and changed nothing"
	testMutateAwayLine       = "the store does not answer reads; programs that need it wait"
)

// testMutateAwayFault is what a store gives that is away.
var testMutateAwayFault = errors.New("503 Service Unavailable")

// testMutateBegin starts apply on its own goroutine.
func testMutateBegin(fs *testFS, n inode.Number, c point.Call, step func(*stepRun) error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- fs.apply(context.Background(), n, c, step) }()
	return done
}

// testMutateApply is apply with a limit. A call that waits for ever ends the test after testLimit.
func testMutateApply(fs *testFS, n inode.Number, c point.Call, step func(*stepRun) error) error {
	fs.t.Helper()
	return testGet(fs.t, "apply returns (ADR 0069 §6)", testMutateBegin(fs, n, c, step))
}

// testMutateBeginLook starts lookAtName on its own goroutine.
func testMutateBeginLook(ctx context.Context, fs *testFS, c vfs.Caller, h vfs.Handle, name string, op policy.Op) <-chan error {
	done := make(chan error, 1)
	go func() { done <- fs.lookAtName(ctx, c, h, name, op) }()
	return done
}

// testMutateLook is lookAtName with a limit.
func testMutateLook(fs *testFS, c vfs.Caller, h vfs.Handle, name string, op policy.Op) error {
	fs.t.Helper()
	return testGet(fs.t, "lookAtName returns (ADR 0069 §6)", testMutateBeginLook(context.Background(), fs, c, h, name, op))
}

// testMutateWant compares an error with ==, since the caller gets a bare vfs.Status or nil.
func testMutateWant(t testing.TB, what string, got, want error, section string) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %v (%T), want exactly %v (ADR 0069 %s)", what, got, got, want, section)
	}
}

// testMutateWantLine takes the lines with this message. It wants one, with this level and exactly these attributes.
func testMutateWantLine(t testing.TB, fs *testFS, message string, level slog.Level, attrs map[string]string, section string) {
	t.Helper()
	lines := fs.log.takeOnly(message)
	if len(lines) != 1 || lines[0].level != level || !maps.Equal(lines[0].attrs, attrs) {
		t.Errorf("the lines %q are %+v, want one of the level %v with %v (ADR 0069 %s)", message, lines, level, attrs, section)
	}
}

// testMutateWantNoLine takes the lines with this message, and wants none.
func testMutateWantNoLine(t testing.TB, fs *testFS, message, section string) {
	t.Helper()
	if lines := fs.log.takeOnly(message); len(lines) != 0 {
		t.Errorf("the lines %q are %+v, want none (ADR 0069 %s)", message, lines, section)
	}
}

// testMutateRoot gives the root directory these names. Each directory among them adds a link.
func testMutateRoot(s *testStock, entries ...dir.Entry) {
	s.t.Helper()
	root := s.record(inode.Root)
	root.Dir = s.names(entries...)
	for _, e := range entries {
		if e.Type == vfs.TypeDir {
			root.NLink++
		}
	}
	s.put(inode.Root, root)
}

// testMutateLongName is a name of 22 bytes. Four of them take 160 bytes in a directory, so they are in a leaf and
// not in the record, which has room for 96.
func testMutateLongName(i int) string { return fmt.Sprintf("a name that is long, %d", i) }

// testMutateLeaf is a bucket whose root directory has a leaf with four files, 5000 to 5003. Their records are in
// block 19 of the inode file, and that of the root directory in block 0.
func testMutateLeaf(t testing.TB) *testBucket {
	t.Helper()
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		var entries []dir.Entry
		for i := range 4 {
			n := 5000 + i
			s.put(inode.Number(n), testRecord(vfs.TypeReg, 0))
			entries = append(entries, dir.Entry{Number: uint64(n), Type: vfs.TypeReg, Name: testMutateLongName(i)})
		}
		testMutateRoot(s, entries...)
	})
	return b
}

// testMutateCreate is a step that makes an object with a name in the root directory. n gets its number.
func testMutateCreate(name string, r inode.Record, n *inode.Number) func(*stepRun) error {
	return func(s *stepRun) error {
		var err error
		if *n, err = s.Create(inode.Root, r); err != nil {
			return err
		}
		return s.Link(inode.Root, name, *n, r.Type)
	}
}

// testMutateName is the newest entry of a name in d. It changes nothing, and needs a writable mount.
func testMutateName(fs *testFS, d inode.Number, name string) (e dir.Entry, isThere bool) {
	fs.t.Helper()
	fs.step(func(s *change.Step) error {
		var err error
		e, isThere, err = s.Lookup(d, name)
		return err
	})
	return e, isThere
}

// testMutateStoredName is the entry of a name in the stored root that the mount has.
func testMutateStoredName(fs *testFS, d inode.Number, name string) (dir.Entry, bool) {
	fs.t.Helper()
	trace := fs.trace(d)
	defer trace.layer.Close()
	dirs, err := dir.New(trace, trace.sealer)
	testMust(fs.t, "dir.New", err)
	group, err := dirs.Group(context.Background(), trace.record(d).Dir, name)
	testMust(fs.t, "Group", err)
	i := slices.IndexFunc(group, func(e dir.Entry) bool { return e.Name == name })
	if i < 0 {
		return dir.Entry{}, false
	}
	return group[i], true
}

// ADR 0069 §6, the table of the calls and step 4: a change of the namespace waits until it is stored, unless
// AsyncNamespace is set.
func TestMutateChangesAndWaits(t *testing.T) {
	t.Run("waits", func(t *testing.T) {
		b := testMake(t, testChunk)
		fs := testOpen(t, b, nil)
		c := fs.namespaceCall()
		if want := (point.Call{Waits: true}); c != want {
			t.Errorf("namespaceCall = %+v, want %+v (ADR 0069 §6)", c, want)
		}
		var n inode.Number
		err := testMutateApply(fs, inode.Root, c, testMutateCreate("new", testRecord(vfs.TypeReg, 0), &n))
		testMutateWant(t, "apply that makes a file and waits", err, nil, "§6")
		// Nothing but the wait stores the change: the interval is 1 h, and the clock stands still.
		ro := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
		if e, ok := testMutateStoredName(ro, inode.Root, "new"); !ok || inode.Number(e.Number) != n {
			t.Fatalf("after apply, a second mount has the entry %+v, %v, want one of the number %d (ADR 0069 §6)", e, ok, n)
		}
		if r := ro.record(n); r.Type != vfs.TypeReg {
			t.Errorf("after apply, a second mount has the type %d for %d, want %d (ADR 0069 §6)", r.Type, n, vfs.TypeReg)
		}
	})
	t.Run("async", func(t *testing.T) {
		b := testMake(t, testChunk)
		fs := testOpen(t, b, func(o *Options) { o.AsyncNamespace = true })
		c := fs.namespaceCall()
		if want := (point.Call{}); c != want {
			t.Errorf("namespaceCall with AsyncNamespace = %+v, want %+v (ADR 0069 §6)", c, want)
		}
		before := b.puts(testAny)
		var n inode.Number
		err := testMutateApply(fs, inode.Root, c, testMutateCreate("new", testRecord(vfs.TypeReg, 0), &n))
		testMutateWant(t, "apply that makes a file and does not wait", err, nil, "§6")
		time.Sleep(testPause)
		if got := b.puts(testAny); got != before {
			t.Errorf("after apply with AsyncNamespace the bucket got %d writes, want %d as before (ADR 0069 §6)", got, before)
		}
		if e, ok := testMutateName(fs, inode.Root, "new"); !ok || inode.Number(e.Number) != n {
			t.Errorf("after apply the mount has the entry %+v, %v, want one of the number %d (ADR 0069 §6)", e, ok, n)
		}
	})
}

// ADR 0069 §6, step 3: the error of a step comes back as it is, nothing has changed, and nothing of the call stays.
func TestMutateErrorChangesNothing(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	// apply runs on the goroutine of the test here, since one of its own would disturb the count. The ctx ends after
	// testLimit if a call still runs then. Once the call has returned, the ctx stays alive until the end of the test:
	// else its end could free a goroutine that the call left behind, and the count would miss it.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	apply := func(step func(*stepRun) error) error {
		timer := time.AfterFunc(testLimit, cancel)
		defer timer.Stop()
		return fs.apply(ctx, inode.Root, point.Call{}, step)
	}
	var n inode.Number
	err := apply(testMutateCreate("first", testRecord(vfs.TypeReg, 0), &n))
	testMutateWant(t, "the first apply", err, nil, "§6")

	before := runtime.NumGoroutine()
	refused := testMutateCreate("refused", testRecord(vfs.TypeReg, 0), &n)
	err = apply(func(s *stepRun) error {
		if err := refused(s); err != nil {
			return err
		}
		return vfs.ErrNotEmpty
	})
	testMutateWant(t, "apply of a step that gives ErrNotEmpty", err, vfs.ErrNotEmpty, "§6")
	testWantGoroutines(t, "after a step that gave an error (ADR 0069 §6)", before)
	if e, ok := testMutateName(fs, inode.Root, "refused"); ok {
		t.Errorf("the step gave an error, and the name is there: %+v, want no name (ADR 0069 §6)", e)
	}

	err = apply(testMutateCreate("later", testRecord(vfs.TypeReg, 0), &n))
	testMutateWant(t, "apply after one that failed", err, nil, "§6")
	if e, ok := testMutateName(fs, inode.Root, "later"); !ok || inode.Number(e.Number) != n {
		t.Errorf("the later apply made the entry %+v, %v, want one of the number %d (ADR 0069 §6)", e, ok, n)
	}
}

// ADR 0069 §6, *The times*: each run has one reading of the clock, and a later run has a reading of its own.
func TestMutateOneClockPerRun(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	fs.clock.set(time.Minute)
	var first, later []int64
	err := testMutateApply(fs, inode.Root, point.Call{}, func(s *stepRun) error {
		if s.hasMoveLock {
			later = append(later, s.now)
			return nil
		}
		first = append(first, s.now)
		fs.clock.set(time.Minute + time.Second)
		return errMovesDirectory
	})
	testMutateWant(t, "apply", err, nil, "§6")
	// The step asks for no block, so its first run is the only one without the lock.
	want := testStart.Add(time.Minute).UnixNano()
	if !slices.Equal(first, []int64{want}) {
		t.Errorf("now in the runs at testStart + 1 min = %v, want one run with %d (ADR 0069 §6)", first, want)
	}
	want = testStart.Add(time.Minute + time.Second).UnixNano()
	if len(later) == 0 || slices.ContainsFunc(later, func(now int64) bool { return now != want }) {
		t.Errorf("now in the runs at testStart + 61 s = %v, want at least one run, and each with %d (ADR 0069 §6)", later, want)
	}
}

// ADR 0069 §6, step 2, and §8, step 5 of Rename: a step that asks for the move lock runs again with it. hasMoveLock
// is right in every run, also in those that lacked a block.
func TestMutateMoveRunsAgain(t *testing.T) {
	test := func(t *testing.T, fs *testFS, from, to, n inode.Number, leastRuns int) {
		type run struct{ hasLock, asked bool }
		var runs []run
		err := testMutateApply(fs, from, fs.namespaceCall(), func(s *stepRun) error {
			runs = append(runs, run{hasLock: s.hasMoveLock})
			moved, isThere, err := s.find(n)
			if err != nil {
				return err
			}
			if !isThere {
				return vfs.ErrNoEnt
			}
			if !s.hasMoveLock {
				runs[len(runs)-1].asked = true
				return errMovesDirectory
			}
			isBelow, err := s.IsBelow(to, n)
			if err != nil {
				return err
			}
			if isBelow {
				return vfs.ErrInval
			}
			if err := s.Unlink(from, "moved"); err != nil {
				return err
			}
			if err := s.Link(to, "moved", n, vfs.TypeDir); err != nil {
				return err
			}
			moved.record.Parent = to
			return s.save(&moved)
		})
		testMutateWant(t, "apply that moves a directory", err, nil, "§6")

		asked := slices.IndexFunc(runs, func(r run) bool { return r.asked })
		if asked < 0 || asked == len(runs)-1 {
			t.Fatalf("the runs are %+v, want one that asks for the move lock, and at least one after it (ADR 0069 §6)", runs)
		}
		for i, r := range runs {
			if want := i > asked; r.hasLock != want {
				t.Errorf("hasMoveLock in run %d of %d = %v, want %v, since run %d asked for it (ADR 0069 §6)", i, len(runs), r.hasLock, want, asked)
			}
		}
		if asked+1 < leastRuns {
			t.Errorf("the step ran %d times before it had its blocks, and the test needs at least %d", asked+1, leastRuns)
		}
		if e, ok := testMutateName(fs, from, "moved"); ok {
			t.Errorf("the old directory still has the entry %+v, want none (ADR 0069 §6)", e)
		}
		if e, ok := testMutateName(fs, to, "moved"); !ok || inode.Number(e.Number) != n {
			t.Errorf("the new directory has the entry %+v, %v, want one of the number %d (ADR 0069 §6)", e, ok, n)
		}
		if got := fs.record(n).Parent; got != to {
			t.Errorf("the parent of the moved directory = %d, want %d (ADR 0069 §6)", got, to)
		}
	}
	t.Run("in memory", func(t *testing.T) {
		fs := testOpen(t, testMake(t, testChunk), nil)
		from := fs.add(inode.Root, "from", testRecord(vfs.TypeDir, inode.Root))
		to := fs.add(inode.Root, "to", testRecord(vfs.TypeDir, inode.Root))
		test(t, fs, from, to, fs.add(from, "moved", testRecord(vfs.TypeDir, from)), 1)
	})
	t.Run("stored", func(t *testing.T) {
		b := testMake(t, testChunk)
		testStocked(t, b, func(s *testStock) {
			testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeDir, Name: "from"}, dir.Entry{Number: 600, Type: vfs.TypeDir, Name: "to"})
			from := testRecord(vfs.TypeDir, inode.Root)
			from.Dir = s.names(dir.Entry{Number: 900, Type: vfs.TypeDir, Name: "moved"})
			from.NLink = 3
			s.put(300, from)
			s.put(600, testRecord(vfs.TypeDir, inode.Root))
			s.put(900, testRecord(vfs.TypeDir, 300))
		})
		// Without a cache, the first run lacks the block of record 900.
		test(t, testOpen(t, b, nil), 300, 600, 900, 2)
	})
}

// ADR 0069 §6, step 2: a call has the move lock while its step runs, so no other step with the lock runs then.
func TestMutateMoveLockIsHeld(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	signal := make(chan struct{}, 1)
	second := make(chan error, 1)
	isStarted, cameEarly := false, false
	err := testMutateApply(fs, inode.Root, point.Call{}, func(s *stepRun) error {
		if !s.hasMoveLock {
			return errMovesDirectory
		}
		if !isStarted {
			isStarted = true
			go func() {
				second <- fs.apply(context.Background(), inode.Root, point.Call{}, func(s *stepRun) error {
					if !s.hasMoveLock {
						return errMovesDirectory
					}
					select {
					case signal <- struct{}{}:
					default:
					}
					return nil
				})
			}()
			time.Sleep(testPause)
		}
		cameEarly = cameEarly || len(signal) > 0
		return nil
	})
	testMutateWant(t, "the first apply", err, nil, "§6")
	if cameEarly {
		t.Error("a second step ran with the move lock while the first one had it, want it to wait (ADR 0069 §6)")
	}
	testGet(t, "the second step runs with the move lock, once the first call has given it back (ADR 0069 §6)", signal)
	testMutateWant(t, "the second apply", testGet(t, "the second apply returns (ADR 0069 §6)", second), nil, "§6")
}

// ADR 0069 §6: a step that asks for the lock that it has, or that gives vfs.OK as an error, is a fault of strata.
func TestMutateStepBreaksTheContract(t *testing.T) {
	t.Run("asks again", func(t *testing.T) {
		fs := testOpen(t, testMake(t, testChunk), nil)
		withLock := 0
		err := testMutateApply(fs, inode.Root, point.Call{}, func(s *stepRun) error {
			if s.hasMoveLock {
				withLock++
			}
			return errMovesDirectory
		})
		testMutateWant(t, "apply of a step that always asks for the lock", err, vfs.ErrIO, "§6")
		if withLock != 1 {
			t.Errorf("the step ran %d times with the move lock, want 1 (ADR 0069 §6)", withLock)
		}
		testMutateWantLine(t, fs, testMutateBrokenStepLine, slog.LevelError,
			map[string]string{"err": "bucketfs: the step asked for the move lock that it has"}, "§6")
	})
	t.Run("gives vfs.OK", func(t *testing.T) {
		fs := testOpen(t, testMake(t, testChunk), nil)
		var n inode.Number
		create := testMutateCreate("new", testRecord(vfs.TypeReg, 0), &n)
		err := testMutateApply(fs, inode.Root, point.Call{}, func(s *stepRun) error {
			if err := create(s); err != nil {
				return err
			}
			return vfs.OK
		})
		testMutateWant(t, "apply of a step that gives vfs.OK", err, vfs.ErrIO, "§6")
		testMutateWantLine(t, fs, testMutateBrokenStepLine, slog.LevelError,
			map[string]string{"err": "bucketfs: the step returned vfs.OK as an error"}, "§6")
		if e, ok := testMutateName(fs, inode.Root, "new"); ok {
			t.Errorf("the line says that nothing changed, and the name is there: %+v (ADR 0069 §6)", e)
		}
	})
}

// ADR 0069 §5, *What is lost is logged*: the line names the object whose record is lost, and not that of the call.
func TestMutateLineNamesTheObject(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 5000, Type: vfs.TypeReg, Name: "x"})
		s.put(5000, testRecord(vfs.TypeReg, 0))
	})
	fs := testOpen(t, b, nil)
	key := fs.inodeKey(5000)
	b.lose(key)
	runs := 0
	err := testMutateApply(fs, inode.Root, point.Call{}, func(s *stepRun) error {
		runs++
		e, _, err := s.Lookup(inode.Root, "x")
		if err != nil {
			return err
		}
		_, _, err = s.find(inode.Number(e.Number))
		return err
	})
	testMutateWant(t, "apply of a step that needs a lost record", err, vfs.ErrIO, "§5")
	if runs < 2 {
		t.Errorf("the step ran %d times, want at least 2: one lacks block 0 of the inode file, and one that of 5000 (ADR 0069 §6)", runs)
	}
	testMutateWantLine(t, fs, testMutateLostLine, slog.LevelError,
		map[string]string{"inode": "5000", "reason": "missing", "kind": "inode-file", "block": key}, "§5")
}

// ADR 0069 §5: for a lost leaf, the line names the directory. The call is about 5000, which the step found.
func TestMutateLineNamesTheDirectory(t *testing.T) {
	b := testMutateLeaf(t)
	fs := testOpen(t, b, nil)
	key := fs.leafKey(inode.Root, testMutateLongName(0))
	b.lose(key)
	err := testMutateApply(fs, 5000, point.Call{}, func(s *stepRun) error {
		if _, _, err := s.find(5000); err != nil {
			return err
		}
		_, _, err := s.Lookup(inode.Root, testMutateLongName(0))
		return err
	})
	testMutateWant(t, "apply of a step that needs a lost leaf", err, vfs.ErrIO, "§5")
	testMutateWantLine(t, fs, testMutateLostLine, slog.LevelError,
		map[string]string{"inode": "1", "reason": "missing", "kind": "dirent", "block": key}, "§5")
}

// ADR 0069 §5: a move walks up from its new parent. If a directory above that is lost, the line names the new parent, and
// not the directory that moves. The block is that of the lost record.
func TestMutateLineNamesTheNewParent(t *testing.T) {
	// The tree is a/to and from/moved. Each of the four records is in a block of its own: 1, 2, 3 and 4.
	const a, to, from, moved = 300, 600, 900, 1200
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: a, Type: vfs.TypeDir, Name: "a"}, dir.Entry{Number: from, Type: vfs.TypeDir, Name: "from"})
		r := testRecord(vfs.TypeDir, inode.Root)
		r.Dir, r.NLink = s.names(dir.Entry{Number: to, Type: vfs.TypeDir, Name: "to"}), 3
		s.put(a, r)
		r = testRecord(vfs.TypeDir, inode.Root)
		r.Dir, r.NLink = s.names(dir.Entry{Number: moved, Type: vfs.TypeDir, Name: "moved"}), 3
		s.put(from, r)
		s.put(to, testRecord(vfs.TypeDir, a))
		s.put(moved, testRecord(vfs.TypeDir, from))
	})
	fs := testOpen(t, b, nil)
	key := fs.inodeKey(a)
	b.lose(key)
	err := testMutateApply(fs, from, point.Call{}, func(s *stepRun) error {
		if _, _, err := s.find(moved); err != nil {
			return err
		}
		if !s.hasMoveLock {
			return errMovesDirectory
		}
		_, err := s.IsBelow(to, moved)
		return err
	})
	testMutateWant(t, "apply of a move below a lost directory", err, vfs.ErrIO, "§5")
	testMutateWantLine(t, fs, testMutateLostLine, slog.LevelError,
		map[string]string{"inode": "600", "reason": "missing", "kind": "inode-file", "block": key}, "§5")
}

// ADR 0069 §5: a write of part of a chunk needs the old chunk, and that shows only after the function of the step has
// returned nil. The line names the file, and not the object that the step looked at last.
func TestMutateLineAfterTheFunction(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeReg, Name: "f"})
		r := testRecord(vfs.TypeReg, 0)
		r.Tree = s.file(testBytes(1, 3*int(testChunk)))
		s.put(300, r)
	})
	fs := testOpen(t, b, nil)
	key := fs.chunkKey(300, 1)
	b.lose(key)
	err := testMutateApply(fs, 300, point.Call{}, func(s *stepRun) error {
		if err := s.Write(300, uint64(testChunk)+100, []byte{1}); err != nil {
			return err
		}
		_, _, err := s.find(inode.Root)
		return err
	})
	testMutateWant(t, "apply of a write into a lost chunk", err, vfs.ErrIO, "§5")
	testMutateWantLine(t, fs, testMutateLostLine, slog.LevelError,
		map[string]string{"inode": "300", "reason": "missing", "kind": "data", "block": key}, "§5")
}

// ADR 0069 §5: a damaged record is logged with its number and with the rule that it breaks.
func TestMutateDamagedRecord(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeReg, Name: "x"})
		s.put(300, testRecord(vfs.TypeReg, 0))
		s.patchRecord(300, func(raw []byte) { raw[10], raw[11] = 0xff, 0xff })
	})
	fs := testOpen(t, b, nil)
	err := testMutateApply(fs, inode.Root, point.Call{}, func(s *stepRun) error {
		_, _, err := s.find(300)
		return err
	})
	testMutateWant(t, "apply of a step that needs a damaged record", err, vfs.ErrIO, "§5")
	testMutateWantLine(t, fs, testMutateLostLine, slog.LevelError,
		map[string]string{"inode": "300", "reason": "record", "rule": "Mode"}, "§5")
}

// testMutateMatch looks up x in the root directory, and compares the entry with its object. between runs before the
// comparison.
func testMutateMatch(s *stepRun, between func()) error {
	d, isThere, err := s.find(inode.Root)
	if err != nil {
		return err
	}
	if !isThere {
		return vfs.ErrStale
	}
	e, isThere, err := s.Lookup(inode.Root, "x")
	if err != nil {
		return err
	}
	if !isThere {
		return vfs.ErrNoEnt
	}
	o, isThere, err := s.find(inode.Number(e.Number))
	if err != nil {
		return err
	}
	between()
	return s.match(&d, e, &o, isThere)
}

// ADR 0069 §5, the second line, and ADR 0066 §9: an entry whose object is free, of another type or in another
// directory. One call logs it once, however often its step ran.
func TestMutateMismatch(t *testing.T) {
	// 2 is the lowest free number of the block of the root directory, so a creation there gets it first (ADR 0065 §7).
	const free = 2
	for _, test := range []struct {
		reason string
		entry  dir.Entry
		put    func(*testStock)
	}{
		{"free", dir.Entry{Number: free, Type: vfs.TypeReg, Name: "x"}, func(*testStock) {}},
		{"type", dir.Entry{Number: 300, Type: vfs.TypeReg, Name: "x"}, func(s *testStock) { s.put(300, testRecord(vfs.TypeDir, inode.Root)) }},
		{"parent", dir.Entry{Number: 300, Type: vfs.TypeDir, Name: "x"}, func(s *testStock) { s.put(300, testRecord(vfs.TypeDir, 900)) }},
	} {
		t.Run(test.reason, func(t *testing.T) {
			stocked := func() *testBucket {
				b := testMake(t, testChunk)
				testStocked(t, b, func(s *testStock) {
					testMutateRoot(s, test.entry)
					test.put(s)
				})
				return b
			}
			fs := testOpen(t, stocked(), nil)
			runs := 0
			err := testMutateApply(fs, inode.Root, point.Call{}, func(s *stepRun) error {
				runs++
				return testMutateMatch(s, func() {})
			})
			testMutateWant(t, "apply of a step whose entry does not match", err, vfs.ErrIO, "§5")
			if runs < 2 {
				t.Errorf("the step ran %d times, and the test needs at least 2, since the first run lacks block 0 of the inode file", runs)
			}
			testMutateWantLine(t, fs, testMutateMatchLine, slog.LevelError,
				map[string]string{"directory": "1", "inode": fmt.Sprint(test.entry.Number), "reason": test.reason}, "§5")
			testMutateWantNoLine(t, fs, testMutateLostLine, "§5")
			if test.reason != "free" {
				return
			}

			// Where nobody has looked at the entry, the number is given out. So this shows what the look prevents.
			other := testOpen(t, stocked(), nil)
			if n := other.add(inode.Root, "new", testRecord(vfs.TypeReg, 0)); n != free {
				t.Fatalf("a creation in a bucket with the same state got the number %d, and the test needs %d there", n, free)
			}
			for i := range 3 {
				if n := fs.add(inode.Root, fmt.Sprintf("new %d", i), testRecord(vfs.TypeReg, 0)); n == free {
					t.Errorf("creation %d got the number %d, which an entry with a free record names (ADR 0066 §9, ADR 0068 §13)", i, n)
				}
			}
		})
	}
}

// ADR 0069 §6: a step runs in the hold of a lock. So match takes no lock, also if another change waits for the gate.
func TestMutateMismatchBesideAWriter(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeReg, Name: "x"})
	})
	fs := testOpen(t, b, nil)
	other := make(chan error, 1)
	write := func() error {
		pass, err := fs.points.Enter(context.Background(), point.Call{})
		if err != nil {
			return err
		}
		defer pass.End()
		_, err = pass.Step(func(s *change.Step) error {
			o, isThere, err := s.Object(inode.Root)
			if err != nil {
				return err
			}
			if !isThere {
				return vfs.ErrStale
			}
			o.Record.Change = s.Counter()
			return s.SetRecord(inode.Root, o.Record)
		})
		return err
	}
	isStarted := false
	done := testMutateBegin(fs, inode.Root, point.Call{}, func(s *stepRun) error {
		return testMutateMatch(s, func() {
			if isStarted {
				return
			}
			isStarted = true
			go func() { other <- write() }()
			time.Sleep(testPause)
		})
	})
	err := testGet(t, "apply returns while another change waits for the gate (ADR 0069 §6)", done)
	testMutateWant(t, "apply of a step whose entry has a free record", err, vfs.ErrIO, "§5")
	err = testGet(t, "the other change returns (ADR 0069 §6)", other)
	testMutateWant(t, "the other change", err, nil, "§6")
	testMutateWantLine(t, fs, testMutateMatchLine, slog.LevelError,
		map[string]string{"directory": "1", "inode": "300", "reason": "free"}, "§5")
}

// ADR 0069 §6, *In a step, a handle*, and the table of ADR 0065 §5.
func TestMutateResolve(t *testing.T) {
	b := testMake(t, testChunk)
	sound := testRecord(vfs.TypeReg, 0)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeReg, Name: "x"})
		s.put(300, sound)
	})
	fs := testOpen(t, b, nil)
	for _, test := range []struct {
		name string
		at   handle
		want error
	}{
		{"the object", handle{number: 300, generation: sound.Generation}, nil},
		{"another generation", handle{number: 300, generation: sound.Generation + 1}, vfs.ErrStale},
		{"a free number", handle{number: 301, generation: 1}, vfs.ErrStale},
		{"a number past the end of the inode file", handle{number: 1 << 30, generation: 1}, vfs.ErrStale},
	} {
		t.Run(test.name, func(t *testing.T) {
			fs.log.take()
			var o object
			err := testMutateApply(fs, inode.Root, point.Call{}, func(s *stepRun) error {
				var err error
				o, err = s.resolve(test.at)
				return err
			})
			testMutateWant(t, "resolve", err, test.want, "§6")
			if test.want == nil && (o.number != 300 || o.record.Generation != sound.Generation) {
				t.Errorf("resolve = the object %d with the generation %d, want 300 with %d (ADR 0069 §6)", o.number, o.record.Generation, sound.Generation)
			}
			for _, line := range fs.log.take() {
				if line.level >= slog.LevelWarn {
					t.Errorf("resolve logged %+v, want no line (ADR 0069 §6)", line)
				}
			}
		})
	}
}

// ADR 0069 §5, the row of ErrInvalid, and ADR 0068 §13: internal/point logs a fault of strata in a step, and this
// package adds no line of its own.
func TestMutateFault(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	err := testMutateApply(fs, inode.Root, point.Call{}, func(s *stepRun) error { return s.Free(0, 1) })
	testMutateWant(t, "apply of a step that frees number 0", err, vfs.ErrIO, "§5")
	if lines := fs.log.takeOnly(testMutateBrokenCallLine); len(lines) != 1 || lines[0].level != slog.LevelError || lines[0].attrs["err"] == "" {
		t.Errorf("the lines %q are %+v, want one at Error with err (ADR 0068 §13)", testMutateBrokenCallLine, lines)
	}
	testMutateWantNoLine(t, fs, testMutateBrokenStepLine, "§6")
	testMutateWantNoLine(t, fs, testMutateLostLine, "§5")
}

// ADR 0069 §5, O9: a store that is away gives ErrJukebox, and no line says that data is lost. When it is back, the
// same change works.
func TestMutateAway(t *testing.T) {
	b := testMutateLeaf(t)
	fs := testOpen(t, b, nil)
	step := func(s *stepRun) error {
		o, isThere, err := s.find(5000)
		if err != nil {
			return err
		}
		if !isThere {
			return vfs.ErrStale
		}
		return s.save(&o)
	}
	before := b.gets(testAny)
	b.fail(testAny, testMutateAwayFault)
	done := testMutateBegin(fs, 5000, point.Call{}, step)
	testUntil(t, "apply asks the store for a block", func() bool { return b.gets(testAny) > before })
	fs.clock.set(30 * time.Second)
	err := testGet(t, "apply returns, at the latest when its 30 s have ended (ADR 0068 §9)", done)
	testMutateWant(t, "apply while the store is away", err, vfs.ErrJukebox, "§5")
	testMutateWantNoLine(t, fs, testMutateLostLine, "§5")

	b.calm()
	testMutateWant(t, "apply when the store is back", testMutateApply(fs, 5000, point.Call{}, step), nil, "§5")
}

// ADR 0069 §6, the order of refusals, 2: a mount that is read-only refuses a change.
func TestMutateMayChange(t *testing.T) {
	mayChange := func(fs *testFS) error {
		done := make(chan error, 1)
		go func() { done <- fs.mayChange(context.Background()) }()
		return testGet(t, "mayChange returns (ADR 0069 §6)", done)
	}
	b := testMake(t, testChunk)
	testMutateWant(t, "mayChange in a writable mount", mayChange(testOpen(t, b, nil)), nil, "§6")
	ro := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
	testMutateWant(t, "mayChange in a read-only mount", mayChange(ro), vfs.ErrROFS, "§6")
}

// ADR 0069 §3 and §6, the order of refusals, 3: the largest file has 2^31 chunks, here of 2^12 bytes.
func TestMutateCheckSize(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	last := uint64(1) << (31 + 12)
	over := last + 1
	testMutateWant(t, "checkSize without a size", fs.checkSize(nil), nil, "§6")
	testMutateWant(t, "checkSize of the largest size", fs.checkSize(&last), nil, "§6")
	testMutateWant(t, "checkSize of the largest size + 1", fs.checkSize(&over), vfs.ErrFBig, "§6")
}

// ADR 0069 §6, *The look before Enter*, 1, 4 and 5: what a creation and a removal get for each name, with the changes
// of the sets over the stored names.
func TestMutateLookAtName(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeReg, Name: "stored"}, dir.Entry{Number: 301, Type: vfs.TypeReg, Name: "removed"})
		s.put(300, testRecord(vfs.TypeReg, 0))
		s.put(301, testRecord(vfs.TypeReg, 0))
	})
	fs := testOpen(t, b, nil)
	root := fs.handle(inode.Root)
	file := fs.handle(300)
	fs.add(inode.Root, "new", testRecord(vfs.TypeReg, 0))
	fs.step(func(s *change.Step) error {
		if err := s.Unlink(inode.Root, "removed"); err != nil {
			return err
		}
		return s.Free(301, inode.Root)
	})
	stale := inode.EncodeHandle(inode.Root, fs.record(inode.Root).Generation+1)
	tests := []struct {
		what           string
		h              vfs.Handle
		name           string
		create, remove error
	}{
		{"a stored name", root, "stored", vfs.ErrExist, nil},
		{"a name that the sets have made", root, "new", vfs.ErrExist, nil},
		{"a stored name that the sets have removed", root, "removed", nil, vfs.ErrNoEnt},
		{"a name that never was there", root, "nothing", nil, vfs.ErrNoEnt},
		{"a stale handle", stale, "stored", vfs.ErrStale, vfs.ErrStale},
		{"the handle of a free number", inode.EncodeHandle(40, 1), "stored", vfs.ErrStale, vfs.ErrStale},
		{"the handle of a file", file, "stored", vfs.ErrNotDir, vfs.ErrNotDir},
	}
	look := func(when string) {
		for _, test := range tests {
			err := testMutateLook(fs, testOwner, test.h, test.name, policy.OpAddEntry)
			testMutateWant(t, "the look of a creation, "+when+", "+test.what, err, test.create, "§6")
			err = testMutateLook(fs, testOwner, test.h, test.name, policy.OpRemoveEntry)
			testMutateWant(t, "the look of a removal, "+when+", "+test.what, err, test.remove, "§6")
		}
	}
	look("with changes in the sets")
	fs.flush()
	look("with everything stored")
}

// ADR 0069 §6, the look, 3 before 4: somebody who may not write in the directory does not learn if a name is there.
func TestMutateLookPermissionFirst(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	fs.add(inode.Root, "x", testRecord(vfs.TypeReg, 0))
	root := fs.handle(inode.Root)
	for _, name := range []string{"x", "nothing"} {
		err := testMutateLook(fs, testOther, root, name, policy.OpAddEntry)
		testMutateWant(t, "the look of a creation of "+name+" by somebody else", err, vfs.ErrAcces, "§6")
		err = testMutateLook(fs, testOther, root, name, policy.OpRemoveEntry)
		testMutateWant(t, "the look of a removal of "+name+" by somebody else", err, vfs.ErrAcces, "§6")
	}
}

// ADR 0069 §6, the look, 2, and ADR 0066 §7: nobody can create .snapshot in the root directory. Everywhere else, and
// for a removal, it is an ordinary name.
func TestMutateLookSnapshot(t *testing.T) {
	const name = ".snapshot"
	for _, test := range []struct {
		what    string
		isThere bool
		create  error // in a directory that is not the root directory
		remove  error
	}{
		{"not there", false, nil, vfs.ErrNoEnt},
		{"there", true, vfs.ErrExist, nil},
	} {
		t.Run(test.what, func(t *testing.T) {
			b := testMake(t, testChunk)
			testStocked(t, b, func(s *testStock) {
				entries := []dir.Entry{{Number: 300, Type: vfs.TypeDir, Name: "sub"}}
				sub := testRecord(vfs.TypeDir, inode.Root)
				if test.isThere {
					entries = append(entries, dir.Entry{Number: 301, Type: vfs.TypeReg, Name: name})
					s.put(301, testRecord(vfs.TypeReg, 0))
					sub.Dir = s.names(dir.Entry{Number: 302, Type: vfs.TypeReg, Name: name})
					s.put(302, testRecord(vfs.TypeReg, 0))
				}
				testMutateRoot(s, entries...)
				s.put(300, sub)
			})
			fs := testOpen(t, b, nil)
			root, sub := fs.handle(inode.Root), fs.handle(300)

			err := testMutateLook(fs, testOwner, root, name, policy.OpAddEntry)
			testMutateWant(t, "the look of a creation in the root directory by its owner", err, vfs.ErrInval, "§6")
			err = testMutateLook(fs, testOther, root, name, policy.OpAddEntry)
			testMutateWant(t, "the look of a creation in the root directory by somebody else", err, vfs.ErrInval, "§6")
			err = testMutateLook(fs, testOwner, root, name, policy.OpRemoveEntry)
			testMutateWant(t, "the look of a removal in the root directory by its owner", err, test.remove, "§6")
			err = testMutateLook(fs, testOther, root, name, policy.OpRemoveEntry)
			testMutateWant(t, "the look of a removal in the root directory by somebody else", err, vfs.ErrAcces, "§6")

			err = testMutateLook(fs, testOwner, sub, name, policy.OpAddEntry)
			testMutateWant(t, "the look of a creation in another directory by its owner", err, test.create, "§6")
			err = testMutateLook(fs, testOther, sub, name, policy.OpAddEntry)
			testMutateWant(t, "the look of a creation in another directory by somebody else", err, vfs.ErrAcces, "§6")
			err = testMutateLook(fs, testOwner, sub, name, policy.OpRemoveEntry)
			testMutateWant(t, "the look of a removal in another directory by its owner", err, test.remove, "§6")
		})
	}
}

// ADR 0069 §6 and §12, test 15: the look never reads the record that the entry names.
func TestMutateLookNeverReadsTheRecord(t *testing.T) {
	t.Run("lost", func(t *testing.T) {
		b := testMutateLeaf(t)
		fs := testOpen(t, b, nil)
		root := fs.handle(inode.Root)
		key := fs.inodeKey(5000)
		b.lose(key)
		before := b.gets(testKey(key))
		err := testMutateLook(fs, testOwner, root, testMutateLongName(0), policy.OpAddEntry)
		testMutateWant(t, "the look of a creation of a name whose record is lost", err, vfs.ErrExist, "§6")
		if got := b.gets(testKey(key)); got != before {
			t.Errorf("the look asked %d times for the record of the entry, want 0 (ADR 0069 §6)", got-before)
		}
		testMutateWantNoLine(t, fs, testMutateLostLine, "§5")
	})
	t.Run("the store is away", func(t *testing.T) {
		b := testMutateLeaf(t)
		fs := testOpen(t, b, func(o *Options) { o.CacheBytes = 8 * testMiB })
		root := fs.handle(inode.Root)
		err := testMutateLook(fs, testOwner, root, "nothing", policy.OpAddEntry)
		testMutateWant(t, "the look that fills the cache", err, nil, "§6")
		key := fs.inodeKey(5000)
		before := b.gets(testKey(key))
		b.fail(testAny, testMutateAwayFault)
		err = testMutateLook(fs, testOwner, root, testMutateLongName(0), policy.OpAddEntry)
		testMutateWant(t, "the look with a cached directory, while the store is away", err, vfs.ErrExist, "§6")
		if got := b.gets(testKey(key)); got != before {
			t.Errorf("the look asked %d times for the record of the entry, want 0 (ADR 0069 §6)", got-before)
		}
	})
}

// ADR 0069 §4: the look takes one permit that is not a bulk one, and has given it back when it returns.
func TestMutateLookGivesThePermitBack(t *testing.T) {
	for _, test := range []struct {
		what   string
		caller vfs.Caller
		name   string
		isLost bool
		want   error
	}{
		{"nil", testOwner, "nothing", false, nil},
		{"the name is there", testOwner, testMutateLongName(0), false, vfs.ErrExist},
		{"no permission", testOther, "nothing", false, vfs.ErrAcces},
		{"a lost leaf", testOwner, testMutateLongName(0), true, vfs.ErrIO},
	} {
		t.Run(test.what, func(t *testing.T) {
			b := testMutateLeaf(t)
			fs := testOpen(t, b, nil)
			root := fs.handle(inode.Root)
			key := fs.leafKey(inode.Root, testMutateLongName(0))
			if test.isLost {
				b.lose(key)
			}
			fs.permits.forget()
			err := testMutateLook(fs, test.caller, root, test.name, policy.OpAddEntry)
			asked, returned := fs.permits.seen()
			testMutateWant(t, "the look", err, test.want, "§6")
			if !slices.Equal(asked, []bool{false}) || returned != 1 {
				t.Errorf("the look asked for the permits %v and gave back %d, want [false] and 1 (ADR 0069 §4)", asked, returned)
			}
			if test.isLost {
				testMutateWantLine(t, fs, testMutateLostLine, slog.LevelError,
					map[string]string{"inode": "1", "reason": "missing", "kind": "dirent", "block": key}, "§5")
			} else {
				testMutateWantNoLine(t, fs, testMutateLostLine, "§5")
			}
		})
	}
}

// testMutateHang starts a look while the store hangs, and returns when the Get of the record of the root directory has
// begun. The clock then shows testStart.
func testMutateHang(ctx context.Context, fs *testFS) <-chan error {
	fs.t.Helper()
	root := fs.handle(inode.Root)
	isRoot := testKey(fs.inodeKey(inode.Root))
	fs.permits.forget()
	before := fs.bucket.gets(isRoot)
	fs.bucket.hang(isRoot)
	done := testMutateBeginLook(ctx, fs, testOwner, root, "nothing", policy.OpAddEntry)
	testUntil(fs.t, "the look asks the store for the record of the directory", func() bool { return fs.bucket.gets(isRoot) > before })
	return done
}

// ADR 0069 §6, *The look has a clock of 30 s*, and §5: a fetch that this clock cuts counts as a failure of the store.
func TestMutateLookThirtySeconds(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	done := testMutateHang(context.Background(), fs)
	fs.clock.set(30 * time.Second)
	err := testGet(t, "the look returns when its 30 s have ended (ADR 0069 §6)", done)
	asked, returned := fs.permits.seen()
	testMutateWant(t, "the look on a store that hangs", err, vfs.ErrJukebox, "§6")
	if !slices.Equal(asked, []bool{false}) || returned != 1 {
		t.Errorf("the look asked for the permits %v and gave back %d, want [false] and 1 (ADR 0069 §4)", asked, returned)
	}
	lines := fs.log.takeOnly(testMutateAwayLine)
	if len(lines) != 1 || lines[0].level != slog.LevelWarn || lines[0].attrs["failures"] != "1" ||
		lines[0].attrs["err"] != "a fetch got no answer before the time of its call ended" {
		t.Errorf("the lines %q are %+v, want one Warn with failures 1 and the text for a fetch that was cut (ADR 0069 §5)", testMutateAwayLine, lines)
	}
}

// ADR 0069 §5, *Only real answers count*: a caller that ends its call says nothing about the store. The clock is past
// the 10 s after which a cut fetch would count, and before the 30 s of the look.
func TestMutateLookEndedCaller(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := testMutateHang(ctx, fs)
	fs.clock.set(15 * time.Second)
	cancel()
	err := testGet(t, "the look returns when its caller has ended it (ADR 0069 §5)", done)
	testMutateWant(t, "the look of a caller that has ended", err, vfs.ErrJukebox, "§5")
	testMutateWantNoLine(t, fs, testMutateAwayLine, "§5")
}
