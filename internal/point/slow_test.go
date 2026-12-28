package point

// Tests of a store that is slow and works, part P6c of ADR 0068, stage 5.
//
// Spec: ADR 0068 §7, §8 (the bounds), §9 and §14, test 10. The Store is a script, since NewBucket measures with the clock of the
// system. The clock of the test stands still, but while the test moves it by the time that a held Put needs at the rate of the case. So
// no result here depends on how fast the machine is. The order of the timers does not matter.
//
//   - testSlow is a mount on such a link, with what runs on it.

import (
	"bytes"
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/budget"
	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// testSlow is a mount on a slow link.
type testSlow struct {
	t     *testing.T
	fs    *testFS
	d     *testDriven
	chunk uint32
	ctx   context.Context // of every call

	entered chan int64    // the bytes of a Put that is held
	open    chan Report   // lets it go
	free    chan struct{} // closed when no Put is held any more

	copying atomic.Int64 // the writers that still run
	calls   atomic.Int64 // the other calls that still run
	isOver  atomic.Bool  // no writer begins another WRITE
	refused atomic.Int64 // how often a MKDIR got vfs.ErrJukebox
	wrong   chan error   // what no call may get

	want int64 // what B must be when the next Put is held
	dirs int
}

func testSlowOf(t *testing.T, chunk uint32) *testSlow {
	t.Helper()
	fs := testStocked(t, chunk, testFiles(0, 2, 8)...)
	s := &testSlow{t: t, fs: fs, d: testNewDriven(t, fs), chunk: chunk, want: budget.LeastLimit(chunk)}
	s.entered, s.open, s.free, s.wrong = make(chan int64, 1), make(chan Report), make(chan struct{}), make(chan error, 100)
	s.d.set(func(p *testPlan) { p.put = s.put })
	s.d.start(nil)
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx = ctx
	t.Cleanup(func() {
		s.isOver.Store(true)
		cancel()
	})
	return s
}

// put holds each Put. The test says what it reports.
func (s *testSlow) put(ctx context.Context) (Report, error) {
	calls := s.d.script.take()
	select {
	case s.entered <- testBytes(calls[len(calls)-1].blocks):
	case <-s.free:
		return Report{}, nil
	case <-ctx.Done():
		return Report{}, ctx.Err()
	}
	select {
	case r := <-s.open:
		return r, nil
	case <-s.free:
		return Report{}, nil
	case <-ctx.Done():
		return Report{}, ctx.Err()
	}
}

// fails notes what no call may get.
func (s *testSlow) fails(what string, err error) {
	select {
	case s.wrong <- fmt.Errorf("%s: %w", what, err):
	default:
	}
}

// copies starts so many writers, each to the end of a file of its own. A WRITE that gets vfs.ErrJukebox is sent again.
func (s *testSlow) copies(writers int) {
	for w := range writers {
		s.copying.Add(1)
		n := testAt(0, 2+uint64(w))
		go func() {
			defer s.copying.Add(-1)
			for i := 0; !s.isOver.Load(); {
				p := testNoise()[(w*64+i%64)*8:][:testMiB]
				err := testWholeCall(s.ctx, s.fs.p, Call{Bulk: true, Room: int64(s.chunk) + 512*testKiB}, func(c *change.Step) error {
					return c.Write(n, uint64(i)*testMiB, p)
				})
				if err == nil {
					i++
				} else if !testIsStatus(err, vfs.ErrJukebox) {
					s.fails("a WRITE", err)
					return
				}
			}
		}()
	}
}

// arrives starts a MKDIR and a COMMIT. The COMMIT must get nil at its first try, and the MKDIR too if isPrompt.
func (s *testSlow) arrives(isPrompt bool) {
	s.calls.Add(2)
	s.dirs++
	name := fmt.Sprintf("directory %d", s.dirs)
	go func() {
		defer s.calls.Add(-1)
		for s.ctx.Err() == nil {
			var n inode.Number
			err := testWholeCall(s.ctx, s.fs.p, Call{Waits: true}, testCreate(inode.Root, name, testDirRecord(inode.Root), &n, nil))
			if err == nil {
				return
			}
			if isPrompt || !testIsStatus(err, vfs.ErrJukebox) {
				s.fails("a MKDIR", err)
				return
			}
			s.refused.Add(1)
		}
	}()
	go func() {
		defer s.calls.Add(-1)
		if err := s.fs.p.Flush(s.ctx); err != nil {
			s.fails("a COMMIT", err)
		}
	}()
}

// held waits until a Put is held and every writer waits for room, so that the next set is full. It gives the bytes of the Put. It is
// false if every writer and every call has ended, and no Put is held.
func (s *testSlow) held() (int64, bool) {
	s.t.Helper()
	testUntil(s.t, "a Put is held and every writer waits for room, or all have ended (ADR 0068 §8)", func() bool {
		if len(s.entered) > 0 {
			return int64(s.fs.p.budget.Waiting()) >= s.copying.Load()
		}
		return s.copying.Load() == 0 && s.calls.Load() == 0
	})
	select {
	case n := <-s.entered:
		if got := s.fs.p.budget.Limit(); got != s.want {
			s.t.Fatalf("B is %d when a Put begins, want %d (ADR 0068 §8)", got, s.want)
		}
		return n, true
	default:
		return 0, false
	}
}

// testLimitAfter is B after a stored point that sent so many bytes in this time (ADR 0068 §8).
func testLimitAfter(limit, least, most, sent int64, took time.Duration) int64 {
	could := sent * int64(12*time.Second) / int64(took)
	if took > 12*time.Second {
		limit = could
	} else if could >= 2*limit {
		limit *= 2
	}
	return min(max(limit, least), most)
}

// sends moves the clock by the time of a held Put at this rate in bits per second, and lets it go. If the Put takes more than 31 s, late
// runs at that time. It can be nil.
func (s *testSlow) sends(sent, rate int64, late func()) {
	s.t.Helper()
	took := time.Duration(sent * 8 * int64(time.Second) / rate)
	for moved := time.Duration(0); moved < took; {
		step := min(time.Second, took-moved)
		moved += step
		s.fs.clock.set(s.fs.clock.Now().Sub(testStart) + step)
		if moved >= 31*time.Second && late != nil {
			late()
			late = nil
		}
	}
	s.want = testLimitAfter(s.want, budget.LeastLimit(s.chunk), s.fs.maxDirty/2, sent, took)
	timer := time.NewTimer(testLimit)
	defer timer.Stop()
	select {
	case s.open <- Report{Sent: sent, Took: took}:
	case <-timer.C:
		s.t.Fatalf("the Put that was held has gone in %v (ADR 0068 §13)", testLimit)
	}
}

// ends stops the writers, sends what is left at this rate, and checks what the calls got.
func (s *testSlow) ends(rate int64) {
	s.t.Helper()
	s.isOver.Store(true)
	for {
		sent, ok := s.held()
		if !ok {
			break
		}
		s.sends(sent, rate, nil)
	}
	close(s.free)
	s.d.stops()
	for len(s.wrong) > 0 {
		s.t.Errorf("%v (ADR 0068 §9 and §14, test 10)", <-s.wrong)
	}
	for _, line := range s.fs.log.take() {
		if line.message != testLateLine {
			s.t.Errorf("the log has %+v, want at most that a point is late (ADR 0068 §13)", line)
		}
	}
}

// TestSlowStore covers ADR 0068 §8, §9 and §14, test 10: a large copy on a slow link, with a MKDIR and a COMMIT beside each point. B
// follows §8, and no call gets an error but vfs.ErrJukebox. Each COMMIT gets nil at its first try.
func TestSlowStore(t *testing.T) {
	const mega = 1_000_000
	type run struct {
		points int
		rate   int64 // in bits per second
		part   int64 // so many bytes of the set are sent as one: 4 for text
	}
	for _, tc := range []struct {
		name     string
		chunk    uint32
		runs     []run
		most     int64 // what B reaches
		isPrompt bool  // no point is late, so a MKDIR gets nil at its first try
	}{
		{"10 Mbit/s, first text", testMiB, []run{{3, 10 * mega, 4}, {3, 10 * mega, 1}}, 10 * testMiB, true},
		{"1 Mbit/s", testMiB, []run{{4, mega, 1}}, 5 * testMiB, false},
		{"20 Mbit/s, and then a third", testMiB, []run{{5, 20 * mega, 1}, {2, 20 * mega / 3, 1}}, 20 * testMiB, false},
		{"10 Mbit/s with chunks of 16 MiB", 16 * testMiB, []run{{3, 10 * mega, 1}}, 35 * testMiB, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testSlowOf(t, tc.chunk)
			s.copies(4)
			most, rate := int64(0), int64(0)
			for _, r := range tc.runs {
				rate = r.rate
				for range r.points {
					sent, ok := s.held()
					if !ok {
						t.Fatalf("no writer runs: %d errors, the first is %v (ADR 0068 §9)", len(s.wrong), <-s.wrong)
					}
					s.arrives(tc.isPrompt)
					s.sends(sent/r.part, r.rate, func() { s.arrives(false) })
					most = max(most, s.want)
				}
			}
			last := s.want
			s.ends(rate)
			t.Logf("B reached %d and was %d at the end of the copy, and a MKDIR got vfs.ErrJukebox %d times", most, last, s.refused.Load())
			if most != tc.most {
				t.Errorf("B reached %d, want %d (ADR 0068 §8)", most, tc.most)
			}
			if len(tc.runs) > 1 && tc.runs[1].rate < tc.runs[0].rate && last >= most {
				t.Errorf("B is %d after the rate has fallen, want less than %d (ADR 0068 §8)", last, most)
			}
		})
	}
}

// TestWorstCallOnASlowLink covers ADR 0068 §8, §9 and §14, test 10, at 1 Mbit/s: a MKDIR and a COMMIT come just after the seal of a full
// set, and a copy fills their own set too. Both wait for two whole points, and get nil at their first try, before their 2 minutes.
func TestWorstCallOnASlowLink(t *testing.T) {
	const rate = 1_000_000
	s := testSlowOf(t, testMiB)
	fs := s.fs
	for i := range uint64(4) {
		// Equal chunks would be one block. The writers of copies begin at most (3*64+63)*8 bytes into the noise, so these four differ
		// from theirs too, and the second set is as large as the first one.
		p := testNoise()[(4*64+i)*8:][:testMiB]
		fs.do(Call{Bulk: true, Room: 1536 * testKiB}, func(c *change.Step) error { return c.Write(testAt(0, 9), i*testMiB, p) })
	}
	s.d.wantMade("while the first set fills")
	first := fs.beginFlush(context.Background())
	testWaits(fs, "the first Flush", 1, first)
	testUntil(t, "the first Put is held", func() bool { return len(s.entered) == 1 })

	var n inode.Number
	made := s.d.begin(context.Background(), testCreate(inode.Root, "a directory", testDirRecord(inode.Root), &n, nil))
	testWaits(fs, "the MKDIR", 2, made)
	second := fs.beginFlush(context.Background())
	testWaits(fs, "the second Flush", 3, second)
	s.copies(4)
	for i := range 2 {
		sent, ok := s.held()
		if !ok || sent < 3*testMiB {
			t.Fatalf("point %d has %d bytes, and the test needs a full set (ADR 0068 §8)", i+1, sent)
		}
		s.sends(sent, rate, nil)
		if i == 0 {
			s.d.wantAnswer("the first Flush", first)
			testStillWaits(fs, "the MKDIR after the first point", 2, made)
		}
	}
	s.d.wantAnswer("the MKDIR", made)
	s.d.wantAnswer("the second Flush", second)
	if waited := fs.clock.Now().Sub(testStart); waited > 84*time.Second {
		t.Errorf("the MKDIR has waited for %v, want at most 84 s, two points of the least B (ADR 0068 §8)", waited)
	}
	if got, want := fs.p.budget.Limit(), testLeast; got != want {
		t.Errorf("B is %d at 1 Mbit/s, want still %d (ADR 0068 §8)", got, want)
	}
	s.ends(rate)
}

// TestLargestWriteAtTheLeastB covers ADR 0068 §8 and §14, test 10: at the least B, the largest WRITE gets room beside other WRITEs after
// one seal. It begins past the old end, in the last byte of a slot, so the old last chunk and that slot are made whole. Then a WRITE of
// 1 MiB of zeros goes over it. The clock stands still.
func TestLargestWriteAtTheLeastB(t *testing.T) {
	n, other := testAt(0, 2), testAt(0, 3)
	for _, chunk := range []uint32{4 * testKiB, 700 * testKiB, testMiB, 16 * testMiB, 32 * testMiB} {
		t.Run(fmt.Sprintf("chunks of %d KiB", chunk/testKiB), func(t *testing.T) {
			fs := testStocked(t, chunk, testFiles(0, 2, 2)...)
			fs.maxDirty = budget.LeastMaxDirty(chunk)
			d := testNewDriven(t, fs)
			d.set(func(p *testPlan) {
				p.put = func(context.Context) (Report, error) {
					d.script.take() // else the script keeps the blocks of each point
					return Report{}, nil
				}
			})
			d.start(nil)
			stores := func() {
				t.Helper()
				d.wantAnswer("a Flush", fs.beginFlush(context.Background()))
				d.idle("after a Flush")
			}
			slot, limit := uint64(chunk), budget.LeastLimit(chunk)
			fs.do(Call{}, func(s *change.Step) error { return s.Write(n, slot-2, []byte{1}) })
			stores()

			off := 3*slot - 1
			touched := (off+testMiB-1)/slot - off/slot + 1
			room := int64(touched*slot) + 512*testKiB
			at := uint64(0) // the end of the other file
			for _, p := range [][]byte{testNoise()[testMiB:][:testMiB], make([]byte, testMiB)} {
				for isFull := false; !isFull; isFull = fs.live()+room > limit {
					for fs.live()+room <= limit {
						fs.do(Call{Bulk: true, Room: 512 * testKiB}, testWrite(other, at, 256*testKiB))
						at += 256 * testKiB
					}
					// One of these WRITEs can have needed a point too.
					testUntil(t, "no point runs", func() bool { return fs.phaseNow() == phaseIdle && !d.isRunning() })
				}
				before := d.made()
				fs.do(Call{Bulk: true, Room: room}, func(s *change.Step) error { return s.Write(n, off, p) })
				testUntil(t, "no point runs after the largest WRITE", func() bool { return fs.phaseNow() == phaseIdle && !d.isRunning() })
				d.wantMade("after the largest WRITE, which needs one point", append(before, testMethodPut, testMethodSwap)...)
				stores()

				r, _ := fs.record(n)
				got, old := make([]byte, testMiB), make([]byte, 1)
				fs.must(fs.trees.ReadAt(context.Background(), r.Tree, []tree.Part{{Off: slot - 2, P: old}, {Off: off, P: got}}))
				if r.Tree.Size != off+testMiB || old[0] != 1 || !bytes.Equal(got, p) {
					t.Errorf("the file has %d bytes, its old last byte is %d, and the bytes of the WRITE are there: %v. Want %d, 1 and true (ADR 0068 §8)",
						r.Tree.Size, old[0], bytes.Equal(got, p), off+testMiB)
				}
			}
			if got := fs.p.budget.Limit(); got != limit {
				t.Errorf("B is %d, want still %d", got, limit)
			}
		})
	}
}
