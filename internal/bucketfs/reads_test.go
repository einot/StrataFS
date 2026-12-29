package bucketfs

// Tests of the machine of the reads, §5 of ADR 0069: what it says in the log while the store is away.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/point"
	"strata/internal/vfs"
)

const (
	testReadsAwayLine  = "the store does not answer reads; programs that need it wait"
	testReadsAgainLine = "the store answers reads again"
	testReadsLeast     = 5 * time.Minute // between two Warns

	// testReadsObject is in the block of the root directory, which is the only block of the inode file. So a
	// GetAttr of it is one fetch.
	testReadsObject inode.Number = 2
)

var testReadsErrAway = errors.New("503 Slow Down")

// testReadsOpen has the file 2 and the directory 3, whose 40 names of 60 bytes are in one leaf.
func testReadsOpen(t *testing.T, change func(*Options)) *testFS {
	t.Helper()
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		s.put(testReadsObject, testRecord(vfs.TypeReg, 0))
		d := testRecord(vfs.TypeDir, inode.Root)
		var names []dir.Entry
		for i := range 40 {
			names = append(names, dir.Entry{Number: 1000 + uint64(i), Type: vfs.TypeReg, Name: testReadsName(i)})
		}
		d.Dir = s.names(names...)
		s.put(3, d)
	})
	return testOpen(t, b, change)
}

func testReadsName(i int) string { return fmt.Sprintf("%02d%s", i, strings.Repeat("n", 58)) }

// testReadsCount takes the log, and counts the Warns and the Infos of the machine. It checks their levels.
func testReadsCount(fs *testFS) (warns, infos []testLine) {
	fs.t.Helper()
	for _, line := range fs.log.take() {
		want := slog.LevelWarn
		switch line.message {
		case testReadsAwayLine:
			warns = append(warns, line)
		case testReadsAgainLine:
			infos, want = append(infos, line), slog.LevelInfo
		default:
			continue
		}
		if line.level != want {
			fs.t.Errorf("the log has %q at %v, want %v (ADR 0069 §5)", line.message, line.level, want)
		}
	}
	return warns, infos
}

// testReadsWant takes the log, which must have so many Warns and Infos of the machine.
func testReadsWant(fs *testFS, when string, wantWarns, wantInfos int) {
	fs.t.Helper()
	if warns, infos := testReadsCount(fs); len(warns) != wantWarns || len(infos) != wantInfos {
		fs.t.Errorf("the log has the Warns %+v and the Infos %+v %s, want %d and %d (ADR 0069 §5)", warns, infos, when, wantWarns, wantInfos)
	}
}

// testReadsGet is a GetAttr that must give want.
func testReadsGet(fs *testFS, when string, h vfs.Handle, want error) {
	fs.t.Helper()
	if _, err := fs.getAttr(context.Background(), h); err != want {
		fs.t.Fatalf("GetAttr %s = %v, want %v (ADR 0069 §5)", when, err, want)
	}
}

// TestReads_Table covers the table of ADR 0069 §5. Two of its three edges change the state, and the third one
// does not.
func TestReads_Table(t *testing.T) {
	if got := readHealths.Name(); got != "reads" {
		t.Errorf("the name of the table is %q, want reads (ADR 0069 §5)", got)
	}
	if to, ok := readHealths.Next(readsAnswered, readsFetchFailed); !ok || to != readsAway {
		t.Errorf("FetchFailed in Answered goes to %v, %v, want Away (ADR 0069 §5)", to, ok)
	}
	if to, ok := readHealths.Next(readsAway, readsFetchDone); !ok || to != readsAnswered {
		t.Errorf("FetchDone in Away goes to %v, %v, want Answered (ADR 0069 §5)", to, ok)
	}
	edges, stays := readHealths.Edges(), 0
	for _, e := range edges {
		if e.From == e.To {
			stays++
		}
	}
	if len(edges) != 3 || stays != 1 {
		t.Errorf("the table has the edges %v, want three, of which one keeps the state (ADR 0069 §5)", edges)
	}
	got := fmt.Sprint(readsAnswered, " ", readsAway, " ", readsFetchFailed, " ", readsFetchDone)
	if want := "Answered Away FetchFailed FetchDone"; got != want {
		t.Errorf("the states and the events are %q, want %q (ADR 0069 §5)", got, want)
	}
}

// testReadsWarns says how many Warns a failure at a time must give: one if it is the first of the mount, or if 5
// minutes have passed since the last Warn, and else none.
type testReadsWarns struct {
	last  time.Duration
	total int
}

func (w *testReadsWarns) of(at time.Duration) int {
	if w.total > 0 && at-w.last < testReadsLeast {
		return 0
	}
	w.last = at
	w.total++
	return 1
}

// TestOutage_AtMostOneWarnInFiveMinutes covers ADR 0069 §5: a long outage gives a Warn at its first failure and then
// one in 5 minutes. Each has the time of the first failure, and counts from there.
func TestOutage_AtMostOneWarnInFiveMinutes(t *testing.T) {
	const (
		calls = 1000
		first = 7 * time.Second // the first failure, on the clock
		again = 11 * time.Minute
	)
	fs := testReadsOpen(t, nil)
	h := fs.handle(testReadsObject)
	fs.log.take()
	fs.bucket.fail(testBlockKey, testReadsErrAway)
	since := testStart.Add(first).String()
	var rule testReadsWarns
	for i := range calls {
		at := first + time.Duration(i)*10*time.Minute/calls
		fs.clock.set(at)
		testReadsGet(fs, "while the store is away", h, vfs.ErrJukebox)
		warns, infos := testReadsCount(fs)
		if want := rule.of(at); len(warns) != want || len(infos) != 0 {
			t.Fatalf("the log has the Warns %+v and the Infos %+v at %v, want %d and none (ADR 0069 §5)", warns, infos, at, want)
		}
		for _, warn := range warns {
			a := warn.attrs
			if len(a) != 3 || !strings.Contains(a["err"], testReadsErrAway.Error()) || a["failures"] != fmt.Sprint(i+1) || a["since"] != since {
				t.Errorf("the Warn at %v has %v, want an err with %q, %d failures and since %s (ADR 0069 §5)", at, a, testReadsErrAway, i+1, since)
			}
		}
	}
	if rule.total != 2 {
		t.Errorf("the times of the calls ask for %d Warns, and the test needs 2", rule.total)
	}

	fs.clock.set(again)
	fs.bucket.fail(nil, nil)
	testReadsGet(fs, "when the store answers again", h, nil)
	warns, infos := testReadsCount(fs)
	if len(warns) != 0 || len(infos) != 1 {
		t.Fatalf("the log has the Warns %+v and the Infos %+v when the store answers again, want one Info (ADR 0069 §5)", warns, infos)
	}
	if a := infos[0].attrs; len(a) != 2 || a["after"] != (again-first).String() || a["failures"] != fmt.Sprint(calls) {
		t.Errorf("the Info has %v, want after %v and %d failures (ADR 0069 §5)", a, again-first, calls)
	}
}

// TestOutage_EachKindOfAway covers ADR 0069 §5: a refusal and a time-out of the store are an outage as a 503 is.
func TestOutage_EachKindOfAway(t *testing.T) {
	for _, away := range []error{
		errors.New("503 Slow Down"),
		errors.New("403 Forbidden"),
		fmt.Errorf("a time-out of the store: %w", context.DeadlineExceeded),
	} {
		t.Run(away.Error(), func(t *testing.T) {
			fs := testReadsOpen(t, nil)
			h := fs.handle(testReadsObject)
			fs.log.take()
			fs.bucket.fail(testBlockKey, away)
			testReadsGet(fs, "while the store is away", h, vfs.ErrJukebox)
			warns, infos := testReadsCount(fs)
			if len(warns) != 1 || len(infos) != 0 || !strings.Contains(warns[0].attrs["err"], away.Error()) {
				t.Errorf("the log has the Warns %+v and the Infos %+v, want one Warn with the err %q (ADR 0069 §5)", warns, infos, away)
			}
			fs.bucket.fail(nil, nil)
			testReadsGet(fs, "when the store answers again", h, nil)
			testReadsWant(fs, "after the first answer", 0, 1)
		})
	}
}

// TestOutage_StoreThatComesAndGoes covers ADR 0069 §5: the 5 minutes hold across outages, and an outage without a
// Warn ends without an Info.
func TestOutage_StoreThatComesAndGoes(t *testing.T) {
	fs := testReadsOpen(t, nil)
	h := fs.handle(testReadsObject)
	fs.log.take()
	var rule testReadsWarns
	for i := range 600 {
		at := time.Duration(i) * time.Second
		fs.clock.set(at)
		fs.bucket.fail(testBlockKey, testReadsErrAway)
		testReadsGet(fs, "while the store is away", h, vfs.ErrJukebox)
		warns, infos := testReadsCount(fs)
		if want := rule.of(at); len(warns) != want || len(infos) != 0 {
			t.Fatalf("the log has the Warns %+v and the Infos %+v at %v, want %d and none (ADR 0069 §5)", warns, infos, at, want)
		}
		fs.bucket.fail(nil, nil)
		testReadsGet(fs, "when the store answers again", h, nil)
		testReadsWant(fs, fmt.Sprintf("after an outage at %v with %d Warns", at, len(warns)), 0, len(warns))
	}
	if rule.total != 2 {
		t.Errorf("the times of the outages ask for %d Warns, and the test needs 2", rule.total)
	}
}

// TestOutage_LostDataIsAnAnswer covers ADR 0069 §5: a store that says that an object is missing has answered.
func TestOutage_LostDataIsAnAnswer(t *testing.T) {
	fs := testReadsOpen(t, nil)
	h, key := fs.handle(testReadsObject), fs.inodeKey(testReadsObject)
	fs.log.take()
	fs.bucket.fail(testBlockKey, testReadsErrAway)
	testReadsGet(fs, "while the store is away", h, vfs.ErrJukebox)
	testReadsWant(fs, "after the first failure", 1, 0)
	fs.bucket.fail(nil, nil)
	before := fs.bucket.gets(testBlockKey)
	repair := fs.bucket.lose(key)
	defer repair()
	testReadsGet(fs, "of a missing object", h, vfs.ErrIO)
	testReadsWant(fs, "after the answer that an object is missing", 0, 1)
	if gets := fs.bucket.gets(testBlockKey) - before; gets != 1 {
		t.Errorf("GetAttr sent %d reads, and the test needs the missing object to be the only answer", gets)
	}
}

// TestOutage_CachedBlocksSayNothing covers ADR 0069 §5: a call that fetches nothing says nothing about the store.
func TestOutage_CachedBlocksSayNothing(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		for _, n := range []inode.Number{300, 600} {
			s.put(n, testRecord(vfs.TypeReg, 0))
		}
	})
	fs := testOpen(t, b, func(o *Options) { o.CacheBytes = 8 * testMiB })
	cached, other := fs.handle(300), fs.handle(600)
	testReadsGet(fs, "that fills the cache", cached, nil)
	fs.log.take()
	fs.bucket.fail(testBlockKey, testReadsErrAway)
	testReadsGet(fs, "while the store is away", other, vfs.ErrJukebox)
	testReadsWant(fs, "after the first failure", 1, 0)

	before := fs.bucket.gets(testBlockKey)
	testReadsGet(fs, "of a cached record", cached, nil)
	testReadsWant(fs, "after a GetAttr of a cached record", 0, 0)
	fs.step(func(s *change.Step) error {
		o, _, err := s.Object(300)
		if err != nil {
			return err
		}
		o.Record.Mode, o.Record.Change = 0o600, s.Counter()
		return s.SetRecord(300, o.Record)
	})
	testReadsWant(fs, "after a step on a cached record", 0, 0)
	if gets := fs.bucket.gets(testBlockKey) - before; gets != 0 {
		t.Errorf("the two calls sent %d reads, and the test needs their blocks in the cache", gets)
	}

	fs.bucket.fail(nil, nil)
	testReadsGet(fs, "when the store answers again", other, nil)
	testReadsWant(fs, "after the first answer", 0, 1)
}

// TestOutage_NotCounted covers ADR 0069 §5: what ends a read without an answer of the store, and is no fault of
// the store, is no outage.
func TestOutage_NotCounted(t *testing.T) {
	ctx := context.Background()
	t.Run("a cancelled caller", func(t *testing.T) {
		fs := testReadsOpen(t, nil)
		h := fs.handle(testReadsObject)
		fs.log.take()
		before := fs.bucket.gets(testBlockKey)
		release := fs.bucket.hang(testBlockKey)
		defer release()
		called, cancel := context.WithCancel(ctx)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := fs.GetAttr(called, h)
			done <- err
		}()
		testUntil(t, "the fetch begins", func() bool { return fs.bucket.gets(testBlockKey) > before })
		// The fetch has run for more than 10 s, so only the reason why its ctx ended can keep the Warn away.
		fs.clock.set(11 * time.Second)
		cancel()
		if err := testGet(t, "GetAttr returns after the end of its ctx", done); err != vfs.ErrJukebox {
			t.Errorf("GetAttr of a caller that has ended = %v, want ErrJukebox (ADR 0069 §5)", err)
		}
		testReadsWant(fs, "after a caller that has ended", 0, 0)
	})
	t.Run("a closed mount", func(t *testing.T) {
		fs := testReadsOpen(t, nil)
		h := fs.handle(testReadsObject)
		if err := fs.Close(ctx); err != nil {
			t.Errorf("Close = %v, want nil (ADR 0069)", err)
		}
		testReadsGet(fs, "of a closed mount", h, vfs.ErrJukebox)
		testReadsWant(fs, "after a read of a closed mount", 0, 0)
	})
	t.Run("no permit", func(t *testing.T) {
		fs := testErrorsOpen(t, nil, nil)
		done := testFetchBegun(fs, ctx)
		fs.clock.set(time.Second)
		if err := testGet(t, "GetAttr returns after 1 s without a permit", done); err != vfs.ErrJukebox {
			t.Errorf("GetAttr without a permit = %v, want ErrJukebox (ADR 0069 §4)", err)
		}
		testReadsWant(fs, "after a read without a permit", 0, 0)
	})
	t.Run("a fault of strata", func(t *testing.T) {
		fs := testErrorsPanicking(t)
		testReadsGet(fs, "after a panic in the fetch", testErrorsHandle(testErrorsObject), vfs.ErrIO)
		testReadsWant(fs, "after a fault of strata", 0, 0)
	})
}

// TestOutage_WarnBeforeInfo covers ADR 0069 §5: with many calls at once, each Info follows its own Warn in the
// log.
func TestOutage_WarnBeforeInfo(t *testing.T) {
	const (
		readers = 8
		rounds  = 200
	)
	fs := testReadsOpen(t, nil)
	h := fs.handle(testReadsObject)
	fs.log.take()
	stop := make(chan struct{})
	wrong := make(chan error, readers)
	var wg sync.WaitGroup
	for range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if _, err := fs.GetAttr(context.Background(), h); err != nil && err != vfs.ErrJukebox {
					wrong <- err
					return
				}
			}
		}()
	}
	for i := range rounds {
		fs.clock.set(time.Duration(i+1) * testReadsLeast)
		fs.bucket.fail(testBlockKey, testReadsErrAway)
		if _, err := fs.GetAttr(context.Background(), h); err != nil && err != vfs.ErrJukebox {
			t.Errorf("GetAttr while the store is away = %v, want ErrJukebox (ADR 0069 §5)", err)
		}
		fs.bucket.fail(nil, nil)
		if _, err := fs.GetAttr(context.Background(), h); err != nil && err != vfs.ErrJukebox {
			t.Errorf("GetAttr when the store answers again = %v, want nil or ErrJukebox (ADR 0069 §5)", err)
		}
	}
	close(stop)
	wg.Wait()
	close(wrong)
	for err := range wrong {
		t.Errorf("GetAttr of a reader = %v, want nil or ErrJukebox (ADR 0069 §5)", err)
	}

	warns, infos, isWarned := 0, 0, false
	for _, line := range fs.log.take() {
		switch line.message {
		case testReadsAwayLine:
			isWarned = true
			warns++
		case testReadsAgainLine:
			if !isWarned {
				t.Errorf("Info number %d has no Warn after the Info before it (ADR 0069 §5)", infos+1)
			}
			isWarned = false
			infos++
		}
	}
	if warns == 0 || infos == 0 {
		t.Errorf("the log has %d Warns and %d Infos, and the test needs some of each", warns, infos)
	}
}

// testReadsBegin starts a Step on its own goroutine, in a Pass whose clock begins now.
func testReadsBegin(fs *testFS, step func(*change.Step) error) <-chan error {
	fs.t.Helper()
	pass, err := fs.points.Enter(context.Background(), point.Call{})
	if err != nil {
		fs.t.Fatalf("Enter = %v, want nil (ADR 0068 §13)", err)
	}
	done := make(chan error, 1)
	go func() {
		defer pass.End()
		_, err := pass.Step(step)
		done <- err
	}()
	return done
}

// TestOutage_HangingStoreAndChanges covers ADR 0069 §5: the clock of a change ends after 30 s. A fetch that ran for
// 10 s of them or more got no answer from the store, and one that began later says nothing.
func TestOutage_HangingStoreAndChanges(t *testing.T) {
	const wantErr = "a fetch got no answer before the time of its call ended"
	t.Run("a fetch of 30 s", func(t *testing.T) {
		fs := testReadsOpen(t, nil)
		fs.log.take()
		before := fs.bucket.gets(testBlockKey)
		release := fs.bucket.hang(testBlockKey)
		defer release()
		done := testReadsBegin(fs, func(s *change.Step) error {
			_, _, err := s.Object(testReadsObject)
			return err
		})
		testUntil(t, "the step fetches a block", func() bool { return fs.bucket.gets(testBlockKey) > before })
		fs.clock.set(30 * time.Second)
		if err := testGet(t, "Step returns at the end of its clock", done); !errors.Is(err, vfs.ErrJukebox) {
			t.Errorf("Step = %v, want an error that matches ErrJukebox (ADR 0068 §13)", err)
		}
		warns, infos := testReadsCount(fs)
		if len(warns) != 1 || len(infos) != 0 || warns[0].attrs["err"] != wantErr {
			t.Errorf("the log has the Warns %+v and the Infos %+v, want one Warn with the err %q (ADR 0069 §5)", warns, infos, wantErr)
		}
	})
	t.Run("a fetch of 9 s", func(t *testing.T) {
		fs := testReadsOpen(t, nil)
		name := testReadsName(7)
		inodeKey, leafKey := testKey(fs.inodeKey(3)), testKey(fs.leafKey(3, name))
		fs.log.take()
		inodes, leaves := fs.bucket.gets(inodeKey), fs.bucket.gets(leafKey)
		releaseInode, releaseLeaf := fs.bucket.hang(inodeKey), fs.bucket.hang(leafKey)
		defer releaseLeaf()
		defer releaseInode()
		done := testReadsBegin(fs, func(s *change.Step) error {
			_, _, err := s.Lookup(3, name)
			return err
		})
		testUntil(t, "the step fetches the block of the inode file", func() bool { return fs.bucket.gets(inodeKey) > inodes })
		fs.clock.set(21 * time.Second)
		releaseInode()
		testUntil(t, "the step fetches the leaf", func() bool { return fs.bucket.gets(leafKey) > leaves })
		fs.clock.set(30 * time.Second)
		if err := testGet(t, "Step returns at the end of its clock", done); !errors.Is(err, vfs.ErrJukebox) {
			t.Errorf("Step = %v, want an error that matches ErrJukebox (ADR 0068 §13)", err)
		}
		testReadsWant(fs, "after a fetch that ran for 9 s", 0, 0)
	})
}
