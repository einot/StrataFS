package measure_test

// Tests of the swap probe: docs/strata-measure.md §6, §7.3 to §7.7 and §8.2.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/measure"
	"strata/internal/store"
)

const (
	swapKey   = testPrefix + "swap/fsinfo"
	swapSize  = 100
	pointSize = 1024
)

// swapPlan returns a plan for the swap probe alone.
func swapPlan(swaps int, pointPuts ...int) measure.Plan {
	return measure.Plan{Samples: 1, StepTime: time.Second, Swaps: swaps, SwapSize: swapSize,
		PointPuts: pointPuts, PointSize: pointSize}
}

// swapTrace returns the calls of a run of the swap probe alone, in order: "swap:" and the
// ETag that it gave, "head", or "put". It checks the key and the size of each.
func swapTrace(t *testing.T, calls []call) []string {
	t.Helper()
	checkCalls(t, calls)
	var trace []string
	for i, c := range calls {
		key, size := swapKey, 0
		switch c.method {
		case "PutIfMatch":
			trace = append(trace, "swap:"+c.etag)
			size = swapSize
		case "Head":
			trace = append(trace, "head")
		case "Put":
			trace = append(trace, "put")
			key, size = c.key, pointSize
			if c.key == swapKey {
				t.Errorf("call %d is a Put of the key of the swaps", i)
			}
		default:
			t.Errorf("call %d is a %s", i, c.method)
			continue
		}
		if c.key != key || c.n != size {
			t.Errorf("call %d: %s of %q with %d bytes, want %q with %d", i, c.method, c.key, c.n, key, size)
		}
	}
	if uploads := keysOf(ofMethod(calls, "Put")); !distinct(uploads) {
		t.Errorf("a key is uploaded twice: %q", uploads)
	}
	return trace
}

// numberOf returns the sequence number of a body made with the all-zero run key of config,
// or 0 if it is no such body for a number up to 100.
func numberOf(body []byte) uint64 {
	for n := uint64(1); n <= 100; n++ {
		if bytes.Equal(body, wantBody([32]byte{}, n, len(body))) {
			return n
		}
	}
	return 0
}

// bodyNumbers returns the sequence numbers of the bodies of calls, in the order of the
// calls. Puts that follow each other can arrive in any order, so their numbers are sorted.
func bodyNumbers(calls []call) []uint64 {
	var numbers []uint64
	puts := 0 // how many numbers at the end are of Puts that follow each other
	for _, c := range calls {
		if c.body != nil {
			numbers = append(numbers, numberOf(c.body.copied))
		}
		if c.method != "Put" {
			puts = 0
			continue
		}
		puts++
		slices.Sort(numbers[len(numbers)-puts:])
	}
	return numbers
}

// upTo returns 1 to n.
func upTo(n int) []uint64 {
	var numbers []uint64
	for i := range n {
		numbers = append(numbers, uint64(i+1))
	}
	return numbers
}

// swapRow is what a test expects of a row.
type swapRow struct {
	op       string
	ok, errs int
	first    string
}

// checkSwapRows checks the rows of the report, and that text is the header, if there is one,
// and those rows. The clock of the run advanced 1 ms for each call, so each sample is 1 ms.
func checkSwapRows(t *testing.T, report measure.Report, text string, header bool, swaps int, want []swapRow) {
	t.Helper()
	if len(report.Swap) != len(want) {
		t.Fatalf("the report has rows %+v, want %+v", report.Swap, want)
	}
	var output string
	if header {
		output = render(t, func(w io.Writer) error { return measure.WriteSwapHeader(w, swaps) })
	}
	for i, r := range report.Swap {
		size := int64(pointSize)
		if want[i].op == "swap" {
			size = swapSize
		}
		if r.Op != want[i].op || r.Size != size || r.OK != want[i].ok || r.Errors != want[i].errs ||
			r.FirstErr != want[i].first {
			t.Errorf("row %d = %+v, want %+v of size %d", i, r, want[i], size)
		}
		if samples := slices.Repeat([]time.Duration{time.Millisecond}, want[i].ok); !slices.Equal(r.Samples, samples) {
			t.Errorf("row %s has the samples %v, want %v", r.Op, r.Samples, samples)
		}
		output += render(t, func(w io.Writer) error { return measure.WriteLatencyRow(w, r) })
	}
	if text != output {
		t.Errorf("wrote\n%s\nwant\n%s", text, output)
	}
}

// await waits for ch to be closed, and fails the test if it is not after a while.
func await(t *testing.T, ch <-chan struct{}, what string) {
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Errorf("%s did not happen", what)
	}
}

// §7.3, §7.4, §7.7 and §8.2: the requests, the rows, the times and the output of a run with
// no failure.
func TestRunSwap(t *testing.T) {
	st := newFake()
	clock := &fakeClock{step: time.Millisecond}
	var out bytes.Buffer
	report := mustRun(t, config(st, &out, clock, measure.ProbeSwap, swapPlan(3, 1, 3)))

	calls := st.snapshot()
	want := []string{
		"swap:",
		"swap:v1", "swap:v2", "swap:v3",
		"put", "swap:v4", "put", "swap:v5", "put", "swap:v6",
		"put", "put", "put", "swap:v7", "put", "put", "put", "swap:v8", "put", "put", "put", "swap:v9",
	}
	if got := swapTrace(t, calls); !slices.Equal(got, want) {
		t.Errorf("calls %q\nwant  %q", got, want)
	}
	if got := bodyNumbers(calls); !slices.Equal(got, upTo(len(want))) {
		t.Errorf("the bodies have the numbers %d, want 1 to %d", got, len(want))
	}
	// Two calls of the clock for each of the 9 samples, and none for the first swap.
	if clock.calls != 18 {
		t.Errorf("Clock was called %d times, want 18", clock.calls)
	}
	checkSwapRows(t, report, out.String(), true, 3, []swapRow{{"swap", 3, 0, ""}, {"point-1", 3, 0, ""}, {"point-3", 3, 0, ""}})
	text := `
swap: 3 samples each, one at a time, in milliseconds
op             size   ok errors       p50       p90       p99
swap           100B    3      0     1.000     1.000     1.000
point-1        1KiB    3      0     1.000     1.000     1.000
point-3        1KiB    3      0     1.000     1.000     1.000
`
	if out.String() != text {
		t.Errorf("wrote\n%s\nwant\n%s", out.String(), text)
	}
	if len(report.Latency) != 0 || len(report.Throughput) != 0 || report.O4 != (measure.O4{}) {
		t.Errorf("only the swap probe ran, but the report is %+v", report)
	}
}

// §7.7, step 6: the uploads of a sample are all in flight at once, and the swap starts only
// after the last of them has returned.
func TestRunSwapUploadsAtOnce(t *testing.T) {
	const uploads = 7
	b := &barrier{method: "Put", want: uploads, open: make(chan struct{})}
	var held atomic.Bool
	st := newFake()
	st.hook = func(ctx context.Context, i int, c call) error {
		switch c.method {
		case "Put":
			if err := b.hook(ctx, i, c); err != nil {
				return err
			}
			if !held.CompareAndSwap(false, true) {
				return nil
			}
			// This upload returns after all the others. It then lets other goroutines run,
			// so that a swap that does not wait for it can start.
			for end := time.Now().Add(2 * time.Second); st.flying("Put") > 1; runtime.Gosched() {
				if time.Now().After(end) {
					t.Error("the other uploads did not return")
					break
				}
			}
			for range 1000 {
				runtime.Gosched()
			}
		case "PutIfMatch":
			if n := st.flying("Put"); n != 0 {
				t.Errorf("call %d, a swap, started with %d uploads in flight", i, n)
			}
		}
		return nil
	}
	var out bytes.Buffer
	report := mustRun(t, config(st, &out, &fakeClock{step: time.Millisecond}, measure.ProbeSwap, swapPlan(1, uploads)))
	if b.timedOut.Load() {
		t.Errorf("the %d uploads were never in flight at once", uploads)
	}
	if got := st.highest("Put"); got != uploads {
		t.Errorf("at most %d uploads in flight at once, want %d", got, uploads)
	}
	want := slices.Concat([]string{"swap:", "swap:v1"}, slices.Repeat([]string{"put"}, uploads), []string{"swap:v2"})
	if got := swapTrace(t, st.snapshot()); !slices.Equal(got, want) {
		t.Errorf("calls %q\nwant  %q", got, want)
	}
	checkSwapRows(t, report, out.String(), true, 1, []swapRow{{"swap", 1, 0, ""}, {"point-7", 1, 0, ""}})
}

// §7.3 and §7.7, step 6: after a failed upload, Run waits for the others and makes no swap.
// The sample fails once, with the error of the failed upload that has the lowest number,
// here the one that fails last in time. The held ETag stays, and the number of the swap that
// was not made stays unused.
func TestRunSwapFailedUpload(t *testing.T) {
	// The numbers: 1 is the first swap, 2 to 4 the row swap, 5 to 8 the first sample of
	// point-3, 9 to 11 the uploads of the second, and 13 to 16 the third.
	tenth, eleventh := make(chan struct{}), make(chan struct{})
	closeTenth := sync.OnceFunc(func() { close(tenth) })
	closeEleventh := sync.OnceFunc(func() { close(eleventh) })
	var ninthDone atomic.Bool
	st := newFake()
	st.hook = func(_ context.Context, _ int, c call) error {
		if c.body == nil {
			return nil
		}
		switch n := numberOf(c.body.copied); {
		case n == 9:
			await(t, tenth, "the failure of upload 10")
			ninthDone.Store(true)
		case n == 10:
			await(t, eleventh, "the failure of upload 11")
			closeTenth()
			return errors.New("upload 10 failed")
		case n == 11:
			closeEleventh()
			return errors.New("upload 11 failed")
		case n > 11 && !ninthDone.Load():
			t.Errorf("the %s with number %d started before upload 9 returned", c.method, n)
		}
		return nil
	}
	clock := &fakeClock{step: time.Millisecond}
	var out bytes.Buffer
	report := mustRun(t, config(st, &out, clock, measure.ProbeSwap, swapPlan(3, 3)))

	calls := st.snapshot()
	want := []string{
		"swap:", "swap:v1", "swap:v2", "swap:v3",
		"put", "put", "put", "swap:v4",
		"put", "put", "put",
		"put", "put", "put", "swap:v5",
	}
	if got := swapTrace(t, calls); !slices.Equal(got, want) {
		t.Errorf("calls %q\nwant  %q", got, want)
	}
	if got, want := bodyNumbers(calls), append(upTo(11), 13, 14, 15, 16); !slices.Equal(got, want) {
		t.Errorf("the bodies have the numbers %d, want %d", got, want)
	}
	if clock.calls != 12 {
		t.Errorf("Clock was called %d times, want 12", clock.calls)
	}
	checkSwapRows(t, report, out.String(), true, 3, []swapRow{{"swap", 3, 0, ""}, {"point-3", 2, 1, "upload 10 failed"}})
}

// §7.5 and §7.7: what happens after a swap that failed. Every call but a Head takes the next
// number, and Clock is called twice for each sample, so not for a Head.
func TestRunSwapRecovers(t *testing.T) {
	const (
		precondition = "store: precondition failed"
		notFound     = "store: object not found"
		noETag       = "swap returned no ETag"
	)
	for _, tc := range []struct {
		name   string
		keys   []string // in the bucket before the run
		swaps  int
		points []int
		change func(*fakeStore)
		trace  []string
		rows   []swapRow
	}{
		{"a swap fails and has no effect", nil, 4, nil, func(s *fakeStore) { s.hook = failAt(2) },
			[]string{"swap:", "swap:v1", "swap:v2", "head", "swap:v2", "swap:v3"},
			[]swapRow{{"swap", 3, 1, "injected failure 2"}}},
		{"a swap fails and has taken effect", nil, 4, nil, func(s *fakeStore) {
			s.swapped = func(i int, etag string) (string, error) {
				if i == 2 {
					return "not to be held", errors.New("the reply was lost")
				}
				return etag, nil
			}
		}, []string{"swap:", "swap:v1", "swap:v2", "head", "swap:v3", "swap:v4"},
			[]swapRow{{"swap", 3, 1, "the reply was lost"}}},
		{"the Head fails too", nil, 4, nil, func(s *fakeStore) { s.hook = failAt(2, 3) },
			[]string{"swap:", "swap:v1", "swap:v2", "head", "swap:", "head", "swap:v2"},
			[]swapRow{{"swap", 2, 2, "injected failure 2"}}},
		{"the Head gives no ETag", nil, 4, nil, func(s *fakeStore) {
			s.hook = failAt(1)
			s.headETag = func(string) string { return "" }
		}, []string{"swap:", "swap:v1", "head", "swap:", "head", "swap:", "head", "swap:"},
			[]swapRow{{"swap", 0, 4, "injected failure 1"}}},
		{"no swap returns an ETag", nil, 3, nil, func(s *fakeStore) {
			s.swapped = func(int, string) (string, error) { return "", nil }
		}, []string{"swap:", "head", "swap:v1", "head", "swap:v2", "head", "swap:v3"},
			[]swapRow{{"swap", 0, 3, noETag}}},
		{"the first swap fails", nil, 3, nil, func(s *fakeStore) { s.hook = failAt(0) },
			[]string{"swap:", "head", "swap:", "swap:v1", "swap:v2"},
			[]swapRow{{"swap", 3, 0, ""}}},
		{"the first swap fails and has taken effect", nil, 3, nil, func(s *fakeStore) {
			s.swapped = func(i int, etag string) (string, error) {
				if i == 0 {
					return "", errors.New("the reply was lost")
				}
				return etag, nil
			}
		}, []string{"swap:", "head", "swap:v1", "swap:v2", "swap:v3"},
			[]swapRow{{"swap", 3, 0, ""}}},
		{"the prefix was used before", []string{swapKey}, 3, nil, func(*fakeStore) {},
			[]string{"swap:", "head", "swap:v0", "swap:v1", "swap:v2"},
			[]swapRow{{"swap", 3, 0, ""}}},
		{"the prefix was used before, and no Head succeeds", []string{swapKey}, 2, nil, func(s *fakeStore) {
			s.hook = failEvery("Head", 1)
		}, []string{"swap:", "head", "swap:", "head", "swap:"},
			[]swapRow{{"swap", 0, 2, precondition}}},
		{"the object is deleted", nil, 4, nil, func(s *fakeStore) {
			s.hook = func(_ context.Context, i int, _ call) error {
				if i == 2 {
					s.remove(swapKey)
				}
				return nil
			}
		}, []string{"swap:", "swap:v1", "swap:v2", "head", "swap:", "swap:v3"},
			[]swapRow{{"swap", 3, 1, notFound}}},
		{"the last swap of a row fails", nil, 2, []int{2}, func(s *fakeStore) { s.hook = failAt(2) },
			[]string{"swap:", "swap:v1", "swap:v2", "head", "put", "put", "swap:v2", "put", "put", "swap:v3"},
			[]swapRow{{"swap", 1, 1, "injected failure 2"}, {"point-2", 2, 0, ""}}},
		{"the swap after uploads fails", nil, 2, []int{2}, func(s *fakeStore) { s.hook = failAt(5) },
			[]string{"swap:", "swap:v1", "swap:v2", "put", "put", "swap:v3", "head", "put", "put", "swap:v3"},
			[]swapRow{{"swap", 2, 0, ""}, {"point-2", 1, 1, "injected failure 5"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newFake(tc.keys...)
			tc.change(st)
			clock := &fakeClock{step: time.Millisecond}
			var out bytes.Buffer
			report := mustRun(t, config(st, &out, clock, measure.ProbeSwap, swapPlan(tc.swaps, tc.points...)))
			calls := st.snapshot()
			if got := swapTrace(t, calls); !slices.Equal(got, tc.trace) {
				t.Errorf("calls %q\nwant  %q", got, tc.trace)
			}
			if got, want := bodyNumbers(calls), upTo(len(calls)-len(ofMethod(calls, "Head"))); !slices.Equal(got, want) {
				t.Errorf("the bodies have the numbers %d, want %d", got, want)
			}
			if want := 2 * tc.swaps * len(tc.rows); clock.calls != want {
				t.Errorf("Clock was called %d times, want %d", clock.calls, want)
			}
			checkSwapRows(t, report, out.String(), true, tc.swaps, tc.rows)
		})
	}
}

// §7.6 and §7.7: after ctx ends, no request starts, and a row that is cut short is neither
// written nor in the report.
func TestRunSwapCancelled(t *testing.T) {
	// The calls without a failure: 0 is the first swap, 1 and 2 the row swap, 3 to 5 and 6 to
	// 8 the two samples of point-2, each with its swap last.
	for _, tc := range []struct {
		name       string
		at         int // the index of the call that cancels
		failed     int // the index of an earlier call that fails, 0 for none
		rows       int // finished rows, if the call that cancels is OK
		rowsFailed int // finished rows, if it fails
	}{
		{"the first swap", 0, 0, 0, 0},
		{"a swap", 1, 0, 0, 0},
		{"the last swap of a row", 2, 0, 1, 0},
		{"the Head before a swap", 2, 1, 0, 0},
		{"the Head before uploads", 3, 2, 1, 1},
		{"the last upload of a sample", 4, 0, 1, 1},
		{"the swap after uploads", 5, 0, 1, 1},
		{"the last upload of the run", 7, 0, 1, 1},
		{"the last swap of the run", 8, 0, 2, 1},
	} {
		for _, result := range []string{"OK", "the error of ctx", "another error"} {
			t.Run(tc.name+", "+result, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				st := newFake()
				st.hook = func(ctx context.Context, i int, _ call) error {
					switch {
					case i == tc.failed && i > 0:
						return injected(i)
					case i != tc.at:
						return nil
					}
					cancel()
					switch result {
					case "the error of ctx":
						return ctx.Err()
					case "another error":
						return errors.New("denied")
					}
					return nil
				}
				var out bytes.Buffer
				report, err := measure.Run(ctx, config(st, &out, &fakeClock{step: time.Millisecond}, measure.ProbeSwap, swapPlan(2, 2)))
				if !errors.Is(err, context.Canceled) {
					t.Errorf("Run: %v, want %v", err, context.Canceled)
				}
				if got := len(st.snapshot()); got != tc.at+1 {
					t.Errorf("%d calls, want none after the %d that began before the end of ctx", got, tc.at+1)
				}
				want := []swapRow{{"swap", 2, 0, ""}, {"point-2", 2, 0, ""}}
				if tc.failed == 2 {
					want[0] = swapRow{"swap", 1, 1, "injected failure 2"}
				}
				rows := tc.rows
				if result != "OK" {
					rows = tc.rowsFailed
				}
				checkSwapRows(t, report, out.String(), tc.at > 0, 2, want[:rows])
			})
		}
	}

	// A swap with no ETag is a failure with no error of the store.
	t.Run("the last swap of a row returns no ETag", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		st := newFake()
		st.swapped = func(i int, etag string) (string, error) {
			if i == 2 {
				cancel()
				return "", nil
			}
			return etag, nil
		}
		var out bytes.Buffer
		report, err := measure.Run(ctx, config(st, &out, &fakeClock{step: time.Millisecond}, measure.ProbeSwap, swapPlan(2, 2)))
		if !errors.Is(err, context.Canceled) || len(st.snapshot()) != 3 {
			t.Errorf("Run: %v after %d calls; want %v after 3", err, len(st.snapshot()), context.Canceled)
		}
		checkSwapRows(t, report, out.String(), true, 2, nil)
	})

	t.Run("before Run", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		st := newFake()
		var out bytes.Buffer
		report, err := measure.Run(ctx, config(st, &out, &fakeClock{}, measure.ProbeSwap, swapPlan(2, 2)))
		if !errors.Is(err, context.Canceled) || len(st.snapshot()) != 0 {
			t.Errorf("Run: %v after %d calls; want %v and no call", err, len(st.snapshot()), context.Canceled)
		}
		checkSwapRows(t, report, out.String(), false, 2, nil)
	})

	// The calls of the probe before it: the untimed Head and five rows of 2, or two steps of 2.
	for _, tc := range []struct {
		name   string
		probes measure.Probes
		last   int // the index of the last call of the earlier probe, which cancels
	}{
		{"in the last request of the latency probe", measure.ProbeLatency | measure.ProbeSwap, 10},
		{"in the last request of the throughput probe", measure.ProbeThroughput | measure.ProbeSwap, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			st := newFake()
			st.hook = func(_ context.Context, i int, _ call) error {
				if i == tc.last {
					cancel()
				}
				return nil
			}
			var out bytes.Buffer
			report, err := measure.Run(ctx, config(st, &out, &fakeClock{step: time.Millisecond}, tc.probes, everyPlan()))
			if !errors.Is(err, context.Canceled) || len(st.snapshot()) != tc.last+1 {
				t.Errorf("Run: %v after %d calls; want %v after %d", err, len(st.snapshot()), context.Canceled, tc.last+1)
			}
			if len(report.Swap) != 0 || strings.Contains(out.String(), "swap") {
				t.Errorf("the swap probe ran: rows %+v, output\n%s", report.Swap, out.String())
			}
		})
	}
}

// §7.3: no two bodies are equal or share memory, and nothing writes to one after its call.
func TestRunSwapNeverReusesABody(t *testing.T) {
	st := newFake()
	st.hook = func(_ context.Context, i int, c call) error {
		if c.method != "Head" && i%4 == 3 {
			return injected(i)
		}
		return nil
	}
	mustRun(t, config(st, io.Discard, &fakeClock{}, measure.ProbeSwap, swapPlan(6, 1, 3)))
	if len(st.bodies) < 30 {
		t.Fatalf("%d bodies, want at least the first swap, 6 swaps and 24 uploads but for the failures", len(st.bodies))
	}
	seen := make(map[string]int)
	for i, b := range st.bodies {
		// Every earlier body was overwritten below. So a body that shares memory with one of
		// them has changed too.
		if !bytes.Equal(b.kept, b.copied) {
			t.Errorf("body %d changed after its call, or shares memory with an earlier one", i)
		}
		// Two bodies of different sizes must not begin alike either.
		start := string(b.copied[:32])
		if j, ok := seen[start]; ok {
			t.Errorf("bodies %d and %d begin with the same 32 bytes", j, i)
		}
		seen[start] = i
		for j := range b.kept {
			b.kept[j] = ^b.kept[j]
		}
	}
}

// discardStore accepts every Put and every swap, and allocates nothing. The swap probe calls
// no other method if none of them fails.
type discardStore struct{ measure.Store }

func (discardStore) Put(context.Context, string, []byte) error { return nil }

func (discardStore) PutIfMatch(context.Context, string, []byte, string) (string, error) {
	return "etag", nil
}

// §7.7, step 3: all the bodies of a sample are made before the Clock call that starts its
// timing. As in TestRunLatencyMakesTheBodyBeforeTheClock, the clock shows the bytes that the
// process has allocated so far, one nanosecond for each.
func TestRunSwapMakesTheBodiesBeforeTheClock(t *testing.T) {
	const swaps, size = 3, 1 << 20
	plan := swapPlan(swaps, 1, 2)
	plan.SwapSize, plan.PointSize = size, size
	c := config(discardStore{}, io.Discard, &fakeClock{}, measure.ProbeSwap, plan)
	c.Clock = func() time.Time {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return time.Unix(0, 0).Add(time.Duration(m.TotalAlloc))
	}
	report := mustRun(t, c)
	if len(report.Swap) != 3 {
		t.Fatalf("rows %+v, want 3", report.Swap)
	}
	for _, row := range report.Swap {
		if row.OK != swaps || len(row.Samples) != swaps {
			t.Errorf("row %+v, want %d OK", row, swaps)
		}
		for i, d := range row.Samples {
			if d >= size/2 {
				t.Errorf("row %s: %d bytes were allocated while sample %d was timed", row.Op, int64(d), i)
			}
		}
	}
}

// everyPlan returns a plan for every probe, whose requests come in a fixed order but for the
// two uploads of a point-2 sample.
func everyPlan() measure.Plan {
	return measure.Plan{LatencySizes: []int64{512}, Samples: 2, ThroughputSizes: []int64{1024}, Parallel: []int{1},
		StepTime: time.Second, StepBytes: 2048, Swaps: 2, SwapSize: swapSize, PointPuts: []int{2}, PointSize: pointSize}
}

// §3.1, §6 and §7: ProbeAll leaves the swap probe out. With all three probes, the swap probe
// runs last and changes nothing in the others.
func TestRunSwapComesLast(t *testing.T) {
	type shape struct {
		method string
		n      int
	}
	run := func(probes measure.Probes) (shapes []shape, text string, report measure.Report) {
		st := newFake()
		var out bytes.Buffer
		report = mustRun(t, config(st, &out, &fakeClock{step: time.Millisecond}, probes, everyPlan()))
		calls := st.snapshot()
		checkCalls(t, calls)
		for _, c := range calls {
			shapes = append(shapes, shape{c.method, c.n})
		}
		if got := bodyNumbers(calls); !slices.Equal(got, upTo(len(st.bodies))) {
			t.Errorf("Probes %d: the bodies have the numbers %d, want 1 to %d", probes, got, len(st.bodies))
		}
		return shapes, out.String(), report
	}
	latency, latencyText, _ := run(measure.ProbeLatency)
	throughput, throughputText, _ := run(measure.ProbeThroughput)
	swap, swapText, _ := run(measure.ProbeSwap)
	if len(latency) != 11 || len(throughput) != 4 || len(swap) != 9 {
		t.Fatalf("%d, %d and %d calls of the three probes, want 11, 4 and 9", len(latency), len(throughput), len(swap))
	}

	all, allText, report := run(measure.ProbeAll)
	if want := slices.Concat(latency, throughput); !slices.Equal(all, want) {
		t.Errorf("ProbeAll: calls %v\nwant %v", all, want)
	}
	if allText != latencyText+throughputText {
		t.Errorf("ProbeAll wrote\n%s\nwant\n%s", allText, latencyText+throughputText)
	}
	if len(report.Swap) != 0 || slices.ContainsFunc(all, func(s shape) bool { return s.method == "PutIfMatch" }) {
		t.Errorf("ProbeAll ran the swap probe: rows %+v, calls %v", report.Swap, all)
	}

	three, threeText, report := run(measure.ProbeAll | measure.ProbeSwap)
	if want := slices.Concat(all, swap); !slices.Equal(three, want) {
		t.Errorf("all three probes: calls %v\nwant %v", three, want)
	}
	if threeText != allText+swapText {
		t.Errorf("all three probes wrote\n%s\nwant\n%s", threeText, allText+swapText)
	}
	if len(report.Latency) != 5 || len(report.Throughput) != 2 || len(report.Swap) != 2 {
		t.Errorf("all three probes: the report is %+v, want 5 rows, 2 steps and 2 rows", report)
	}
}

// §6, "When a write to c.Out fails", for the swap probe: no further request, the error, and
// a report with the row whose write failed.
func TestRunSwapOutputFailure(t *testing.T) {
	var full bytes.Buffer
	mustRun(t, config(newFake(), &full, &fakeClock{step: time.Millisecond}, measure.ProbeSwap, swapPlan(2, 1)))
	text := full.String()
	errOut := errors.New("the output failed")
	offset := 0
	// An empty line and two header lines, after the first swap, and then the two rows.
	for line, want := range []struct{ calls, rows int }{{1, 0}, {1, 0}, {1, 0}, {3, 1}, {7, 2}} {
		st := newFake()
		w := &limitWriter{limit: offset, err: errOut}
		report, err := measure.Run(context.Background(),
			config(st, w, &fakeClock{step: time.Millisecond}, measure.ProbeSwap, swapPlan(2, 1)))
		if !errors.Is(err, errOut) {
			t.Errorf("line %d fails: Run returned %v, want %v", line, err, errOut)
		}
		if len(st.snapshot()) != want.calls || len(report.Swap) != want.rows {
			t.Errorf("line %d fails: %d calls and rows %+v, want %d calls and %d rows",
				line, len(st.snapshot()), report.Swap, want.calls, want.rows)
		}
		offset += strings.Index(text[offset:], "\n") + 1
	}
	if offset != len(text) {
		t.Errorf("the output has more than 5 lines:\n%s", text)
	}
}

// §7.7, the table of stores: with no support for a condition, every sample is still made and
// counted, with all its uploads, and Run returns nil.
func TestRunSwapUnsupported(t *testing.T) {
	st := newFake()
	st.hook = func(_ context.Context, _ int, c call) error {
		if c.method == "PutIfMatch" {
			return store.ErrUnsupported
		}
		return nil
	}
	var out bytes.Buffer
	report := mustRun(t, config(st, &out, &fakeClock{step: time.Millisecond}, measure.ProbeSwap, swapPlan(2, 2)))
	want := []string{"swap:", "head", "swap:", "head", "swap:", "head", "put", "put", "swap:", "head", "put", "put", "swap:"}
	if got := swapTrace(t, st.snapshot()); !slices.Equal(got, want) {
		t.Errorf("calls %q\nwant  %q", got, want)
	}
	const text = "store: operation not supported by backend"
	checkSwapRows(t, report, out.String(), true, 2, []swapRow{{"swap", 0, 2, text}, {"point-2", 0, 2, text}})
}

// The sentinel errors that the fake returns read as §7.7 shows them.
func TestSwapErrorTexts(t *testing.T) {
	for err, want := range map[error]string{
		store.ErrPrecondition: "store: precondition failed",
		store.ErrUnsupported:  "store: operation not supported by backend",
	} {
		if got := fmt.Sprint(err); got != want {
			t.Errorf("error %q, want %q", got, want)
		}
	}
}
