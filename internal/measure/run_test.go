package measure_test

// Tests of Run: docs/strata-measure.md §6, §7 and §8.3.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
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

var latencyOps = []string{"put", "put-over", "head", "head-absent", "get"}

// mustRun runs c and fails the test if Run returns an error.
func mustRun(t *testing.T, c measure.Config) measure.Report {
	t.Helper()
	report, err := measure.Run(context.Background(), c)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return report
}

// §7.1 and §7.4: the rows, the requests and the times of a run with no failure.
func TestRunLatency(t *testing.T) {
	const samples = 5
	sizes := []int64{4096, 65536}
	st := newFake()
	clock := &fakeClock{step: time.Millisecond}
	var out bytes.Buffer
	report := mustRun(t, config(st, &out, clock, measure.ProbeLatency, latencyPlan(samples, sizes...)))

	var want measure.Report
	var text strings.Builder
	text.WriteString("\nlatency: 5 requests each, one at a time, in milliseconds\n")
	text.WriteString("op             size   ok errors       p50       p90       p99\n")
	for _, size := range sizes {
		label := map[int64]string{4096: "4KiB", 65536: "64KiB"}[size]
		for _, op := range latencyOps {
			fmt.Fprintf(&text, "%-12s %6s    5      0     1.000     1.000     1.000\n", op, label)
			want.Latency = append(want.Latency, measure.Row{Op: op, Size: size, OK: samples,
				Samples: slices.Repeat([]time.Duration{time.Millisecond}, samples)})
		}
	}
	text.WriteString("o4: median get 4KiB=1.000ms 64KiB=1.000ms ratio=1.00 rule=holds\n")
	want.O4 = measure.O4{Small: time.Millisecond, Large: time.Millisecond, SmallOK: true, LargeOK: true}

	if !reflect.DeepEqual(report.Latency, want.Latency) {
		t.Errorf("Latency = %+v\nwant %+v", report.Latency, want.Latency)
	}
	if report.O4 != want.O4 {
		t.Errorf("O4 = %+v, want %+v", report.O4, want.O4)
	}
	if len(report.Throughput) != 0 {
		t.Errorf("Throughput = %+v, want none", report.Throughput)
	}
	if out.String() != text.String() {
		t.Errorf("wrote\n%s\nwant\n%s", out.String(), text.String())
	}

	calls := st.snapshot()
	checkCalls(t, calls)
	if want := 1 + len(sizes)*len(latencyOps)*samples; len(calls) != want {
		t.Fatalf("%d calls, want %d", len(calls), want)
	}
	if calls[0].method != "Head" {
		t.Errorf("the first call is a %s, want the untimed Head", calls[0].method)
	}
	// Two calls of the clock for each request of a row, and none for the first Head.
	if want := 2 * (len(calls) - 1); clock.calls != want {
		t.Errorf("Clock was called %d times, want %d", clock.calls, want)
	}
	put := make(map[string]bool)
	for _, c := range ofMethod(calls, "Put") {
		put[c.key] = true
	}
	if put[calls[0].key] {
		t.Errorf("the key %q of the untimed Head is written", calls[0].key)
	}
	methods := map[string]string{"put": "Put", "put-over": "Put", "head": "Head", "head-absent": "Head", "get": "Get"}
	var allStored []string // the keys of the put rows of every size
	for i, size := range sizes {
		var stored []string
		for j, op := range latencyOps {
			start := 1 + (i*len(latencyOps)+j)*samples
			row := calls[start : start+samples]
			for _, c := range row {
				if c.method != methods[op] {
					t.Fatalf("row %s of %d made a %s", op, size, c.method)
				}
				if c.method == "Put" && int64(c.n) != size {
					t.Errorf("row %s of %d put %d bytes", op, size, c.n)
				}
				if c.method == "Get" && c.limit != size {
					t.Errorf("row %s of %d has MaxBytes %d", op, size, c.limit)
				}
				if op == "head-absent" && put[c.key] {
					t.Errorf("the head-absent key %q is written", c.key)
				}
			}
			keys := keysOf(row)
			slices.Sort(keys)
			switch op {
			case "put":
				stored = keys
				allStored = append(allStored, keys...)
				if !distinct(allStored) {
					t.Errorf("the put keys up to size %d are not distinct: %q", size, allStored)
				}
			case "put-over", "head", "get":
				if !slices.Equal(keys, stored) {
					t.Errorf("the %s keys of %d are %q, want the put keys %q", op, size, keys, stored)
				}
			}
		}
	}
}

// §7.1 and §7.5: what is a failure of a row, its text, and that the later rows still run.
func TestRunLatencyFailures(t *testing.T) {
	const (
		samples   = 3
		noLarge   = "o4: cannot judge: no successful get at 64KiB\n"
		noneAtAll = "o4: cannot judge: no successful get at 4KiB and 64KiB\n"
	)
	// The calls of the run: 0 is the untimed Head, 1 to 3 put, 4 to 6 put-over, 7 to 9
	// head, 10 to 12 head-absent, 13 to 15 get.
	for _, tc := range []struct {
		name   string
		change func(*fakeStore)
		op     string // the row with failures, "" if none
		errs   int
		first  string
		o4     string
	}{
		{"a wrapped ErrNotFound is OK for head-absent", func(s *fakeStore) {
			s.absentErr = fmt.Errorf("fake: HEAD: %w", store.ErrNotFound)
		}, "", 0, "", noLarge},
		{"head-absent succeeds", func(s *fakeStore) { s.absentErr = nil },
			"head-absent", 3, "head of an absent key succeeded", noLarge},
		{"head-absent fails in another way", func(s *fakeStore) { s.absentErr = errors.New("denied") },
			"head-absent", 3, "denied", noLarge},
		{"head of the wrong size", func(s *fakeStore) {
			s.headSize = func(n int64) int64 { return n - 1 }
		}, "head", 3, "head returned size 4095, want 4096", noLarge},
		{"get of the wrong length", func(s *fakeStore) {
			s.getLen = func(n int) int { return n - 1 }
		}, "get", 3, "get returned 4095 bytes, want 4096", noneAtAll},
		{"every put fails", func(s *fakeStore) { s.hook = failAt(1, 2, 3) },
			"put", 3, "injected failure 1", noLarge},
		{"one head fails", func(s *fakeStore) { s.hook = failAt(8) },
			"head", 1, "injected failure 8", noLarge},
		{"two gets fail", func(s *fakeStore) { s.hook = failAt(14, 15) },
			"get", 2, "injected failure 14", noLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newFake()
			tc.change(st)
			var out bytes.Buffer
			clock := &fakeClock{step: time.Millisecond}
			report := mustRun(t, config(st, &out, clock, measure.ProbeLatency, latencyPlan(samples, 4096)))
			if len(report.Latency) != len(latencyOps) {
				t.Fatalf("%d rows, want %d: %+v", len(report.Latency), len(latencyOps), report.Latency)
			}
			for i, row := range report.Latency {
				errs, first := 0, ""
				if latencyOps[i] == tc.op {
					errs, first = tc.errs, tc.first
				}
				if row.Op != latencyOps[i] || row.OK != samples-errs || row.Errors != errs || row.FirstErr != first {
					t.Errorf("row %d = %+v; want %s with %d OK, %d errors and first error %q",
						i, row, latencyOps[i], samples-errs, errs, first)
				}
				if len(row.Samples) != samples-errs {
					t.Errorf("row %s has %d samples, want one for each OK request: %d", row.Op, len(row.Samples), samples-errs)
				}
			}
			if !strings.HasSuffix(out.String(), tc.o4) {
				t.Errorf("the output does not end with %q:\n%s", tc.o4, out.String())
			}
			if tc.op != "" && !strings.Contains(out.String(), fmt.Sprintf("  error op=%s size=4KiB count=%d first=%q\n", tc.op, tc.errs, tc.first)) {
				t.Errorf("the output has no error line for %s:\n%s", tc.op, out.String())
			}
		})
	}
}

// §7.3: the body of each Put is Body(key, n, size) for a number n of its own, and the
// numbers are 1 to N. A Put that fails uses up its number.
func TestRunBodies(t *testing.T) {
	known := make([]byte, 64)
	for i := range known {
		known[i] = byte(7*i + 3)
	}
	knownReader := bytes.NewReader(known)
	for _, tc := range []struct {
		name string
		rand io.Reader
		key  [32]byte
	}{
		{"known bytes", knownReader, [32]byte(known[:32])},
		{"only zeros", &zeroReader{}, [32]byte{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newFake()
			st.hook = failEvery("Put", 5)
			plan := measure.Plan{LatencySizes: []int64{512, 1024}, Samples: 3, ThroughputSizes: []int64{1024, 2048},
				Parallel: []int{1, 4}, StepTime: time.Second, StepBytes: 8192}
			c := config(st, io.Discard, &fakeClock{}, measure.ProbeAll, plan)
			c.Rand = tc.rand
			mustRun(t, c)

			// 2 sizes x 2 rows x 3 samples, and 2 steps each of 8192/1024 and 8192/2048.
			const puts = 12 + 16 + 8
			if got := len(ofMethod(st.snapshot(), "Put")); got != puts || len(st.bodies) != puts {
				t.Fatalf("%d Puts with %d bodies, want %d", got, len(st.bodies), puts)
			}
			used := make(map[uint64]bool)
			for i, b := range st.bodies {
				found := false
				for n := uint64(1); n <= puts && !found; n++ {
					if bytes.Equal(b.copied, wantBody(tc.key, n, len(b.copied))) {
						found = true
						if used[n] {
							t.Errorf("the number %d is used twice", n)
						}
						used[n] = true
					}
				}
				if !found {
					t.Errorf("body %d, of %d bytes, is not Body(key, n, size) for any n from 1 to %d", i, len(b.copied), puts)
				}
			}
			if len(used) != puts {
				t.Errorf("%d numbers are used, want each of 1 to %d", len(used), puts)
			}
		})
	}
	if knownReader.Len() != 32 {
		t.Errorf("Run left %d of 64 bytes in Rand, want 32", knownReader.Len())
	}
}

// §7.3: nothing writes to a body after its Put, and no two Puts share one.
func TestRunNeverReusesABody(t *testing.T) {
	st := newFake()
	st.hook = failEvery("Put", 3)
	plan := measure.Plan{LatencySizes: []int64{4096, 8192}, Samples: 6, ThroughputSizes: []int64{4096, 8192},
		Parallel: []int{1, 4}, StepTime: time.Second, StepBytes: 65536}
	mustRun(t, config(st, io.Discard, &fakeClock{}, measure.ProbeAll, plan))

	const puts = 24 + 32 + 16
	if len(st.bodies) != puts {
		t.Fatalf("%d Puts, want %d", len(st.bodies), puts)
	}
	first := make(map[*byte]int)
	for i, b := range st.bodies {
		if !bytes.Equal(b.kept, b.copied) {
			t.Errorf("the body of Put %d changed after the call", i)
		}
		if len(b.kept) == 0 {
			t.Errorf("the body of Put %d is empty", i)
			continue
		}
		if j, ok := first[&b.kept[0]]; ok {
			t.Errorf("Puts %d and %d got the same slice", j, i)
		}
		first[&b.kept[0]] = i
	}
}

// §6, Run: without a run key, no request is made.
func TestRunFailsWithoutARunKey(t *testing.T) {
	noEntropy := errors.New("no entropy")
	for _, tc := range []struct {
		name string
		rand io.Reader
		want error
	}{
		{"the read fails", failReader{noEntropy}, noEntropy},
		{"31 bytes only", bytes.NewReader(make([]byte, 31)), io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newFake()
			c := config(st, io.Discard, &fakeClock{}, measure.ProbeLatency, latencyPlan(1, 4096))
			c.Rand = tc.rand
			if _, err := measure.Run(context.Background(), c); !errors.Is(err, tc.want) {
				t.Errorf("Run: %v, want %v", err, tc.want)
			}
			if calls := st.snapshot(); len(calls) != 0 {
				t.Errorf("Run made %d calls", len(calls))
			}
		})
	}
}

// §7.2: with a clock that stands still, a step makes StepBytes / Size requests.
func TestRunThroughputStopsByBytes(t *testing.T) {
	const size = 1024
	for _, tc := range []struct {
		name      string
		parallel  []int
		stepBytes int64
		hook      func(context.Context, int, call) error
	}{
		{"1", []int{1}, 8 * size, nil},
		{"2", []int{2}, 8 * size, nil},
		{"4", []int{4}, 8 * size, nil},
		{"1, 2 and 4", []int{1, 2, 4}, 8 * size, nil},
		{"a rest below one request", []int{1, 2, 4}, 9*size - 1, nil},
		{"with failures", []int{1, 2, 4}, 8 * size, failEvery("Put", 3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newFake()
			st.hook = tc.hook
			report := mustRun(t, config(st, io.Discard, &fakeClock{}, measure.ProbeThroughput,
				throughputPlan(tc.stepBytes, tc.parallel, size)))
			if want := 2 * len(tc.parallel); len(report.Throughput) != want {
				t.Fatalf("%d steps, want %d", len(report.Throughput), want)
			}
			for _, s := range report.Throughput {
				if s.OK+s.Errors != 8 {
					t.Errorf("%s step with Parallel %d: %d OK and %d errors, want 8 in all", s.Op, s.Parallel, s.OK, s.Errors)
				}
				if tc.hook == nil && s.Errors != 0 {
					t.Errorf("%s step with Parallel %d: first error %q", s.Op, s.Parallel, s.FirstErr)
				}
				if s.Elapsed != 0 {
					t.Errorf("Elapsed = %v with a clock that stands still", s.Elapsed)
				}
			}
			if got, want := len(st.snapshot()), 16*len(tc.parallel); got != want {
				t.Errorf("%d calls, want %d", got, want)
			}
			if got, want := st.highest(""), slices.Max(tc.parallel); got > want {
				t.Errorf("%d requests in flight at once, want at most %d", got, want)
			}
		})
	}
}

// barrier holds the first want calls of a method until all of them are in flight. If they
// are not after a while, it lets them go and says so.
type barrier struct {
	method   string
	want     int64
	seen     atomic.Int64
	timedOut atomic.Bool
	once     sync.Once
	open     chan struct{}
}

func (b *barrier) hook(_ context.Context, _ int, c call) error {
	if c.method != b.method {
		return nil
	}
	n := b.seen.Add(1)
	if n == b.want {
		b.once.Do(func() { close(b.open) })
	}
	if n >= b.want {
		return nil
	}
	select {
	case <-b.open:
	case <-time.After(2 * time.Second):
		b.timedOut.Store(true)
		b.once.Do(func() { close(b.open) })
	}
	return nil
}

// §7.2: a step starts Parallel workers, and each makes its requests on its own.
func TestRunThroughputIsParallel(t *testing.T) {
	const parallel, size = 4, 1024
	for _, method := range []string{"Put", "Get"} {
		t.Run(method, func(t *testing.T) {
			b := &barrier{method: method, want: parallel, open: make(chan struct{})}
			st := newFake()
			st.hook = b.hook
			report := mustRun(t, config(st, io.Discard, &fakeClock{}, measure.ProbeThroughput,
				throughputPlan(2*parallel*size, []int{parallel}, size)))
			if b.timedOut.Load() {
				t.Errorf("the first %d calls of %s were never in flight at once", parallel, method)
			}
			if got := st.highest(method); got != parallel {
				t.Errorf("at most %d calls of %s in flight at once, want %d", got, method, parallel)
			}
			if len(report.Throughput) != 2 {
				t.Fatalf("%d steps, want 2", len(report.Throughput))
			}
			for _, s := range report.Throughput {
				if s.OK != 2*parallel || s.Errors != 0 {
					t.Errorf("%s step: %d OK and %d errors, want %d and 0", s.Op, s.OK, s.Errors, 2*parallel)
				}
			}
		})
	}
}

// straggler holds the first call of a method until the other calls of a step have come. If
// they do not come in a while, it lets the call go and says so.
type straggler struct {
	method   string
	total    int64 // calls of the step, with the one that is held
	seen     atomic.Int64
	timedOut atomic.Bool
	others   chan struct{} // closed at call number total
}

func (s *straggler) hook(_ context.Context, _ int, c call) error {
	if c.method != s.method {
		return nil
	}
	switch s.seen.Add(1) {
	case 1:
		select {
		case <-s.others:
		case <-time.After(2 * time.Second):
			s.timedOut.Store(true)
		}
	case s.total:
		close(s.others)
	}
	return nil
}

// §7.2: each worker loops on its own, and all of them claim from the one StepBytes of the
// step. So while one request hangs, the other workers make all the other requests.
func TestRunThroughputWorkersAreIndependent(t *testing.T) {
	const requests, size = 8, 1024
	for _, method := range []string{"Put", "Get"} {
		t.Run(method, func(t *testing.T) {
			h := &straggler{method: method, total: requests, others: make(chan struct{})}
			st := newFake()
			st.hook = h.hook
			report := mustRun(t, config(st, io.Discard, &fakeClock{}, measure.ProbeThroughput,
				throughputPlan(requests*size, []int{4}, size)))
			if h.timedOut.Load() {
				t.Errorf("while the first %s was held, the other %d were not all made", method, requests-1)
			}
			if len(report.Throughput) != 2 {
				t.Fatalf("%d steps, want 2", len(report.Throughput))
			}
			for _, s := range report.Throughput {
				if s.OK != requests || s.Errors != 0 {
					t.Errorf("%s step: %d OK and %d errors, want %d and 0", s.Op, s.OK, s.Errors, requests)
				}
			}
		})
	}
}

// §7.2: StepTime does not cut short a request in flight. Each request takes longer than
// StepTime in real time. The Clock of the Config stands still, so that a slow machine
// cannot end a step before its one request starts.
func TestRunStepTimeCutsNoRequestShort(t *testing.T) {
	st := newFake()
	st.hook = func(ctx context.Context, _ int, _ call) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
			return nil
		}
	}
	plan := throughputPlan(1024, []int{1}, 1024)
	plan.StepTime = 500 * time.Millisecond
	report := mustRun(t, config(st, io.Discard, &fakeClock{}, measure.ProbeThroughput, plan))
	if len(report.Throughput) != 2 {
		t.Fatalf("%d steps, want 2", len(report.Throughput))
	}
	for _, s := range report.Throughput {
		if s.OK != 1 || s.Errors != 0 {
			t.Errorf("%s step: %d OK and %d errors, first %q; want 1 and 0", s.Op, s.OK, s.Errors, s.FirstErr)
		}
	}
	checkCalls(t, st.snapshot())
}

// §7.1 and §7.2: a put row and a put step store new keys, over the whole run. Only the
// put-over rows write a key again.
func TestRunPutsNewKeysOverTheWholeRun(t *testing.T) {
	const samples = 3
	st := newFake()
	plan := measure.Plan{LatencySizes: []int64{1024, 2048}, Samples: samples, ThroughputSizes: []int64{2048, 1024},
		Parallel: []int{1, 2}, StepTime: time.Second, StepBytes: 8192}
	mustRun(t, config(st, io.Discard, &fakeClock{}, measure.ProbeAll, plan))
	calls := st.snapshot()
	checkCalls(t, calls)

	// The Puts of the latency probe come first: a put row and a put-over row of each size.
	var keys []string
	for i, key := range keysOf(ofMethod(calls, "Put")) {
		if i < 4*samples && (i/samples)%2 == 1 {
			continue // put-over
		}
		keys = append(keys, key)
	}
	// 2 rows of 3, and 2 steps each of 8192/2048 and 8192/1024.
	if want := 6 + 8 + 16; len(keys) != want {
		t.Fatalf("%d Puts that are not put-over, want %d", len(keys), want)
	}
	if !distinct(keys) {
		t.Errorf("a key is stored as new twice: %q", keys)
	}
}

// sizeStore is a measure.Store that keeps only the size of each object, so that a Put
// allocates almost nothing.
type sizeStore map[string]int

func (s sizeStore) Put(_ context.Context, key string, data []byte) error {
	s[key] = len(data)
	return nil
}

func (s sizeStore) Get(_ context.Context, key string) ([]byte, error) {
	n, ok := s[key]
	if !ok {
		return nil, store.ErrNotFound
	}
	return make([]byte, n), nil
}

func (s sizeStore) Head(_ context.Context, key string) (store.ObjectInfo, error) {
	n, ok := s[key]
	if !ok {
		return store.ObjectInfo{}, store.ErrNotFound
	}
	return store.ObjectInfo{Key: key, Size: int64(n)}, nil
}

func (s sizeStore) List(context.Context, string, string, int) ([]store.ObjectInfo, error) {
	return nil, errors.New("sizeStore: Run calls no List")
}

func (s sizeStore) PutIfMatch(context.Context, string, []byte, string) (string, error) {
	return "", errors.New("sizeStore: the latency probe calls no PutIfMatch")
}

// §7.1: the body of a Put is made before the Clock call that starts its timing. The clock
// here shows the bytes that the process has allocated so far, one nanosecond for each. So
// a body made inside the timed interval adds at least its size to the sample. The other
// rows are not judged, since a Get allocates its result.
func TestRunLatencyMakesTheBodyBeforeTheClock(t *testing.T) {
	const samples, size = 3, 1 << 20
	c := config(sizeStore{}, io.Discard, &fakeClock{}, measure.ProbeLatency, latencyPlan(samples, size))
	c.Clock = func() time.Time {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return time.Unix(0, 0).Add(time.Duration(m.TotalAlloc))
	}
	report := mustRun(t, c)
	if len(report.Latency) != len(latencyOps) {
		t.Fatalf("%d rows, want %d", len(report.Latency), len(latencyOps))
	}
	for i, row := range report.Latency[:2] {
		if row.Op != latencyOps[i] || row.OK != samples || len(row.Samples) != samples {
			t.Errorf("row %d = %+v; want %s with %d OK", i, row, latencyOps[i], samples)
		}
		for j, d := range row.Samples {
			if d >= size/2 {
				t.Errorf("row %s: %d bytes were allocated while Put %d of %d bytes was timed", row.Op, int64(d), j, size)
			}
		}
	}
	// The clock does count: an allocation of this size moves it by at least as much.
	before := c.Clock()
	allocated = make([]byte, size)
	if d := c.Clock().Sub(before); d < size {
		t.Errorf("the clock advanced by %d for an allocation of %d bytes", int64(d), size)
	}
	allocated = nil
}

// allocated keeps an allocation of a test from being optimised away.
var allocated []byte

// §7.2: a step that StepTime stops. The clock advances 1 s for each call, and there is one
// worker. A step calls Clock once for t0, once at each pass of the worker's loop, and once
// at the end. So pass k sees k seconds. Passes 1 to 9 see less than StepTime, 10 s, and
// make a request. Pass 10 sees 10 s and stops. The call at the end sees 11 s. That is 9
// requests, an Elapsed of 11 s, and 12 calls of Clock: t0, 10 passes and the end.
func TestRunThroughputStopsByTime(t *testing.T) {
	plan := throughputPlan(1<<20, []int{1}, 1024) // StepBytes allows 1024 requests
	st := newFake()
	clock := &fakeClock{step: time.Second}
	c := config(st, io.Discard, clock, measure.ProbeThroughput, plan)
	c.CPU = (&fakeCPU{step: 250 * time.Millisecond}).read
	report := mustRun(t, c)
	step := measure.Step{Op: "put", Size: 1024, Parallel: 1, OK: 9, Elapsed: 11 * time.Second,
		CPU: 250 * time.Millisecond, CPUKnown: true, Procs: runtime.GOMAXPROCS(0)}
	want := []measure.Step{step, step}
	want[1].Op = "get"
	if !slices.Equal(report.Throughput, want) {
		t.Errorf("Throughput = %+v\nwant %+v", report.Throughput, want)
	}
	if clock.calls != 2*12 {
		t.Errorf("Clock was called %d times, want 24", clock.calls)
	}
	if len(report.Latency) != 0 || report.O4 != (measure.O4{}) {
		t.Errorf("the latency probe did not run, but the report has %+v and %+v", report.Latency, report.O4)
	}

	var out bytes.Buffer
	report = mustRun(t, config(newFake(), &out, &fakeClock{step: time.Second}, measure.ProbeThroughput, plan))
	if len(report.Throughput) != 2 {
		t.Fatalf("%d steps, want 2", len(report.Throughput))
	}
	text := render(t, func(w io.Writer) error { return measure.WriteThroughputHeader(w, plan) })
	for _, s := range report.Throughput {
		if s.OK != 9 || s.CPUKnown {
			t.Errorf("with no CPU time: OK %d, CPUKnown %t; want 9, false", s.OK, s.CPUKnown)
		}
		text += render(t, func(w io.Writer) error { return measure.WriteStep(w, s) })
	}
	if out.String() != text {
		t.Errorf("wrote\n%s\nwant\n%s", out.String(), text)
	}
}

// §7.2 and §7.4: the order of the steps, and the keys and limits of their requests.
func TestRunThroughputRequests(t *testing.T) {
	sizes := []int64{1024, 4096}
	parallel := []int{1, 2, 4}
	const stepBytes = 32768
	st := newFake()
	report := mustRun(t, config(st, io.Discard, &fakeClock{}, measure.ProbeThroughput,
		throughputPlan(stepBytes, parallel, sizes...)))

	type shape struct {
		op       string
		size     int64
		parallel int
		ok, errs int
	}
	var got, want []shape
	for _, s := range report.Throughput {
		got = append(got, shape{s.Op, s.Size, s.Parallel, s.OK, s.Errors})
	}
	for _, size := range sizes {
		for _, op := range []string{"put", "get"} {
			for _, p := range parallel {
				want = append(want, shape{op, size, p, int(stepBytes / size), 0})
			}
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("steps %+v\nwant %+v", got, want)
	}

	calls := st.snapshot()
	checkCalls(t, calls)
	puts := ofMethod(calls, "Put")
	if !distinct(keysOf(puts)) {
		t.Error("a put step wrote a key twice")
	}
	sizeOf := make(map[string]int64)
	for _, c := range puts {
		sizeOf[c.key] = int64(c.n)
	}
	// The phases are: put and get of the first size, then put and get of the second.
	last := 0
	for i, c := range calls {
		phase := 2 * slices.Index(sizes, sizeOf[c.key])
		if c.method == "Get" {
			phase++
		}
		if phase < last {
			t.Fatalf("call %d, a %s of %d bytes, comes after a later phase began", i, c.method, sizeOf[c.key])
		}
		last = phase
	}
	if last != 3 {
		t.Errorf("the run ended in phase %d, want 3", last)
	}
}

// §7.5: a Get of another length fails, with the pinned text.
func TestRunThroughputGetOfTheWrongLength(t *testing.T) {
	st := newFake()
	st.getLen = func(n int) int { return n - 1 }
	report := mustRun(t, config(st, io.Discard, &fakeClock{}, measure.ProbeThroughput,
		throughputPlan(8192, []int{2}, 1024)))
	if len(report.Throughput) != 2 {
		t.Fatalf("%d steps, want 2", len(report.Throughput))
	}
	s := report.Throughput[1]
	if s.OK != 0 || s.Errors != 8 || s.FirstErr != "get returned 1023 bytes, want 1024" {
		t.Errorf("get step %+v; want 0 OK, 8 errors and the text on the length", s)
	}
}

// §7.2: which keys the get steps read.
func TestRunThroughputGetPool(t *testing.T) {
	for _, tc := range []struct {
		name     string
		parallel []int
		hook     func(context.Context, int, call) error
		stored   int // Puts that succeed
	}{
		{"one worker, as many gets as keys", []int{1, 1}, nil, 16},
		{"one worker, more gets than keys", []int{1, 1}, failEvery("Put", 3), 11},
		{"one worker, many more gets than keys", []int{1, 1}, failAt(0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10), 5},
		{"more workers", []int{1, 2, 4}, nil, 24},
		{"more workers, more gets than keys", []int{1, 2, 4}, failEvery("Put", 3), 16},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newFake()
			st.hook = tc.hook
			mustRun(t, config(st, io.Discard, &fakeClock{}, measure.ProbeThroughput,
				throughputPlan(8192, tc.parallel, 1024)))
			calls := st.snapshot()
			stored, gets := storedKeys(calls), keysOf(ofMethod(calls, "Get"))
			if len(stored) != tc.stored || len(gets) != 8*len(tc.parallel) {
				t.Fatalf("%d keys stored and %d gets, want %d and %d", len(stored), len(gets), tc.stored, 8*len(tc.parallel))
			}
			reads := make(map[string]int)
			for _, k := range stored {
				reads[k] = 0
			}
			for _, k := range gets {
				if _, ok := reads[k]; !ok {
					t.Errorf("a get read %q, which no put step stored", k)
				}
				reads[k]++
			}
			least, most := len(gets), 0
			for _, n := range reads {
				least, most = min(least, n), max(most, n)
			}
			if most-least > 1 {
				t.Errorf("one key was read %d times and another %d times", most, least)
			}
			// With one worker, the order of the calls is the order of the cursor.
			if slices.Max(tc.parallel) == 1 && !distinct(gets[:min(len(gets), len(stored))]) {
				t.Errorf("a key was read twice before every key was read once: %q", gets)
			}
		})
	}
}

// §7.2 and §7.5: with no key of a size stored, its gets fail and make no call.
func TestRunThroughputWithNothingStored(t *testing.T) {
	st := newFake()
	st.hook = func(_ context.Context, _ int, c call) error {
		if c.method == "Put" && c.n == 1024 {
			return errors.New("denied")
		}
		return nil
	}
	report := mustRun(t, config(st, io.Discard, &fakeClock{}, measure.ProbeThroughput,
		throughputPlan(8192, []int{1, 2}, 1024, 2048)))
	if len(report.Throughput) != 8 {
		t.Fatalf("%d steps, want 8", len(report.Throughput))
	}
	for i, s := range report.Throughput {
		ok, errs, first := 0, 8, "denied"
		switch {
		case i >= 4: // the second size, which can be stored
			ok, errs, first = 4, 0, ""
		case i >= 2:
			first = "no object of this size was stored"
		}
		if s.OK != ok || s.Errors != errs || s.FirstErr != first {
			t.Errorf("step %d = %+v; want %d OK, %d errors and first error %q", i, s, ok, errs, first)
		}
	}
	gets := ofMethod(st.snapshot(), "Get")
	if len(gets) != 8 {
		t.Errorf("%d calls of Get, want only the 8 of the second size", len(gets))
	}
	for _, c := range gets {
		if c.limit != 2048 {
			t.Errorf("a Get with MaxBytes %d, want only gets of 2048 bytes", c.limit)
		}
	}
}

// §7.5: failed requests are counted, and FirstErr is the failure recorded first.
func TestRunThroughputFirstError(t *testing.T) {
	t.Run("one worker", func(t *testing.T) {
		st := newFake()
		st.hook = failAt(2, 5, 11) // 0 to 7 are the Puts, 8 to 15 the Gets
		report := mustRun(t, config(st, io.Discard, &fakeClock{}, measure.ProbeThroughput,
			throughputPlan(8192, []int{1}, 1024)))
		if len(report.Throughput) != 2 {
			t.Fatalf("%d steps, want 2", len(report.Throughput))
		}
		put, get := report.Throughput[0], report.Throughput[1]
		if put.OK != 6 || put.Errors != 2 || put.FirstErr != "injected failure 2" {
			t.Errorf("put step %+v; want 6 OK, 2 errors and the first of them", put)
		}
		if get.OK != 7 || get.Errors != 1 || get.FirstErr != "injected failure 11" {
			t.Errorf("get step %+v; want 7 OK, 1 error and its text", get)
		}
	})
	t.Run("four workers", func(t *testing.T) {
		st := newFake()
		st.hook = func(_ context.Context, i int, _ call) error {
			if i%3 == 0 {
				return injected(i)
			}
			return nil
		}
		report := mustRun(t, config(st, io.Discard, &fakeClock{}, measure.ProbeThroughput,
			throughputPlan(32768, []int{4}, 1024)))
		if len(report.Throughput) != 2 {
			t.Fatalf("%d steps, want 2", len(report.Throughput))
		}
		for i, method := range []string{"Put", "Get"} {
			var texts []string
			for _, c := range ofMethod(st.snapshot(), method) {
				if c.err != nil {
					texts = append(texts, c.err.Error())
				}
			}
			s := report.Throughput[i]
			if s.Errors != len(texts) || s.OK != 32-len(texts) || !slices.Contains(texts, s.FirstErr) {
				t.Errorf("%s step %+v; want %d errors and one of %q", s.Op, s, len(texts), texts)
			}
		}
	})
}

// §6, "When Run returns nil", and §8.3: failures are no error of Run, and the text of an
// error cannot put a control character in the output.
func TestRunEscapesErrors(t *testing.T) {
	st := newFake()
	st.hook = func(_ context.Context, _ int, c call) error {
		if c.method == "Head" {
			return nil
		}
		return errors.New("denied\x1b[31m\u009b\xff\r\nnext")
	}
	plan := measure.Plan{LatencySizes: []int64{4096}, Samples: 2, ThroughputSizes: []int64{1024},
		Parallel: []int{1, 4}, StepTime: time.Second, StepBytes: 8192}
	var out bytes.Buffer
	mustRun(t, config(st, &out, &fakeClock{step: time.Microsecond}, measure.ProbeAll, plan))
	quoted := ` first="denied\x1b[31m\u009b\xff\r\nnext"` + "\n"
	// put, put-over and get, and the two put steps. The gets of the steps have no key.
	if got := strings.Count(out.String(), quoted); got != 5 {
		t.Errorf("%d error lines end with %q, want 5:\n%q", got, quoted, out.String())
	}
	for i, b := range out.Bytes() {
		if (b < 0x20 && b != '\n') || b >= 0x7F {
			t.Errorf("byte %#x at %d of the output", b, i)
		}
	}
}

// §6, "When a write to c.Out fails": no further request, the error, and a report that
// holds what was measured, with the row, the step or the O4 result whose write failed.
func TestRunOutputFailure(t *testing.T) {
	const samples, stepRequests = 2, 4
	plan := measure.Plan{LatencySizes: []int64{4096, 1024}, Samples: samples, ThroughputSizes: []int64{1024},
		Parallel: []int{1, 1}, StepTime: time.Second, StepBytes: stepRequests * 1024}
	run := func(st *fakeStore, out io.Writer) (measure.Report, error) {
		return measure.Run(context.Background(),
			config(st, out, &fakeClock{step: time.Millisecond}, measure.ProbeAll, plan))
	}
	var out bytes.Buffer
	full, err := run(newFake(), &out)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	// An empty line, 2 header lines, 10 rows, the O4 line, an empty line, 2 header lines
	// and 4 steps.
	const firstRow, o4Line, firstStep, lines = 3, 13, 17, 21
	text := out.String()
	if got := strings.Count(text, "\n"); got != lines {
		t.Fatalf("the output has %d lines, want %d:\n%s", got, lines, text)
	}
	if len(full.Latency) != 10 || !full.O4.SmallOK || len(full.Throughput) != 4 {
		t.Fatalf("the report of a whole run is %+v, want 10 rows, an O4 result and 4 steps", full)
	}

	errOut := errors.New("the output failed")
	offset := 0
	for line := range lines {
		st := newFake()
		callsThen := -1
		w := &limitWriter{limit: offset, err: errOut, onFail: func() { callsThen = len(st.snapshot()) }}
		report, err := run(st, w)
		if !errors.Is(err, errOut) {
			t.Errorf("line %d fails: Run returned %v, want %v", line, err, errOut)
		}
		if got := len(st.snapshot()); got != callsThen {
			t.Errorf("line %d fails: %d calls at the failure and %d at the end", line, callsThen, got)
		}
		if w.buf.String() != text[:offset] {
			t.Errorf("line %d fails: the output before it is %q, want %q", line, w.buf.String(), text[:offset])
		}
		// The report holds the row or step of this line too.
		rows := min(max(line-firstRow+1, 0), len(full.Latency))
		if len(report.Latency) != rows || (rows > 0 && !reflect.DeepEqual(report.Latency, full.Latency[:rows])) {
			t.Errorf("line %d fails: the report has rows %+v, want %+v", line, report.Latency, full.Latency[:rows])
		}
		var o4 measure.O4
		if line >= o4Line {
			o4 = full.O4
		}
		if report.O4 != o4 {
			t.Errorf("line %d fails: the report has O4 %+v, want %+v", line, report.O4, o4)
		}
		steps := max(line-firstStep+1, 0)
		if !slices.Equal(report.Throughput, full.Throughput[:steps]) {
			t.Errorf("line %d fails: the report has steps %+v, want %+v", line, report.Throughput, full.Throughput[:steps])
		}
		// The untimed Head, and the requests of those rows and steps.
		if want := 1 + rows*samples + steps*stepRequests; len(st.snapshot()) != want {
			t.Errorf("line %d fails: %d calls, want %d", line, len(st.snapshot()), want)
		}
		offset += strings.Index(text[offset:], "\n") + 1
	}
}

// §6, Run, and §7.6: after ctx ends, no request starts. The report and the output hold
// exactly the rows and steps that are finished, and the error is that of ctx.
func TestRunCancelled(t *testing.T) {
	// The calls: 0 is the untimed Head, 1 to 5 put, 6 to 10 put-over, 11 to 15 head, 16 to
	// 20 head-absent, 21 to 25 get.
	latency := latencyPlan(5, 4096)
	// The calls: 0 to 3 and 4 to 7 are the put steps, 8 to 11 and 12 to 15 the get steps.
	throughput := throughputPlan(4096, []int{1, 1}, 1024)
	for _, tc := range []struct {
		name       string
		probes     measure.Probes
		plan       measure.Plan
		at         int // the index of the call that cancels
		rows       int // finished latency rows, if that call returns no error of its own
		rowsFailed int // finished latency rows, if that call returns the error of ctx
		steps      int // finished steps, in both cases
	}{
		{"latency, the untimed Head", measure.ProbeLatency, latency, 0, 0, 0, 0},
		{"latency, in the first row", measure.ProbeLatency, latency, 2, 0, 0, 0},
		{"latency, the last of the first row", measure.ProbeLatency, latency, 5, 1, 0, 0},
		{"latency, in the second row", measure.ProbeLatency, latency, 8, 1, 1, 0},
		{"latency, in the last row", measure.ProbeLatency, latency, 22, 4, 4, 0},
		{"latency, the last of the run", measure.ProbeLatency, latency, 25, 5, 4, 0},
		{"throughput, in the first step", measure.ProbeThroughput, throughput, 1, 0, 0, 0},
		{"throughput, the last of the first step", measure.ProbeThroughput, throughput, 3, 0, 0, 0},
		{"throughput, in the second step", measure.ProbeThroughput, throughput, 5, 0, 0, 1},
		{"throughput, in a get step", measure.ProbeThroughput, throughput, 9, 0, 0, 2},
		{"throughput, the last of the run", measure.ProbeThroughput, throughput, 15, 0, 0, 3},
	} {
		for _, fails := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, fails=%t", tc.name, fails), func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				st := newFake()
				st.hook = func(ctx context.Context, i int, _ call) error {
					if i == tc.at {
						cancel()
						if fails {
							return ctx.Err()
						}
					}
					return nil
				}
				var out bytes.Buffer
				report, err := measure.Run(ctx, config(st, &out, &fakeClock{step: time.Millisecond}, tc.probes, tc.plan))
				if !errors.Is(err, context.Canceled) {
					t.Errorf("Run: %v, want %v", err, context.Canceled)
				}
				if got := len(st.snapshot()); got != tc.at+1 {
					t.Errorf("%d calls, want none after the %d that began before the end of ctx", got, tc.at+1)
				}
				if strings.Contains(out.String(), `first="context canceled"`) {
					t.Errorf("the end of ctx is counted as a failed request:\n%s", out.String())
				}
				rows := tc.rows
				if fails {
					rows = tc.rowsFailed
				}
				if len(report.Latency) != rows || len(report.Throughput) != tc.steps {
					t.Fatalf("the report has %d rows and %d steps, want %d and %d:\n%+v",
						len(report.Latency), len(report.Throughput), rows, tc.steps, report)
				}

				// The whole output: the header of the probe, unless ctx ended before it, then
				// a line for each finished row or step, and the O4 line after five rows.
				var want string
				switch {
				case tc.probes == measure.ProbeThroughput:
					want = render(t, func(w io.Writer) error { return measure.WriteThroughputHeader(w, tc.plan) })
				case tc.at > 0:
					want = render(t, func(w io.Writer) error { return measure.WriteLatencyHeader(w, 5) })
				}
				for i, r := range report.Latency {
					if r.Op != latencyOps[i] || r.OK != 5 || r.Errors != 0 {
						t.Errorf("row %d = %+v, want %s with 5 OK", i, r, latencyOps[i])
					}
					want += render(t, func(w io.Writer) error { return measure.WriteLatencyRow(w, r) })
				}
				for i, s := range report.Throughput {
					if op := []string{"put", "put", "get", "get"}[i]; s.Op != op || s.OK != 4 || s.Errors != 0 {
						t.Errorf("step %d = %+v, want %s with 4 OK", i, s, op)
					}
					want += render(t, func(w io.Writer) error { return measure.WriteStep(w, s) })
				}
				var o4 measure.O4
				if rows == len(latencyOps) {
					// The clock advances 1 ms for each call, so every sample is 1 ms.
					o4 = measure.O4{Small: time.Millisecond, SmallOK: true}
					want += "o4: cannot judge: no successful get at 64KiB\n"
				}
				if report.O4 != o4 {
					t.Errorf("O4 = %+v, want %+v", report.O4, o4)
				}
				if out.String() != want {
					t.Errorf("wrote\n%s\nwant\n%s", out.String(), want)
				}
			})
		}
	}

	// §7.6: a row is also cut short by a failure of §7.5 that is no error of the store.
	t.Run("latency, the last head returns the wrong size", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		st := newFake()
		st.hook = func(_ context.Context, i int, _ call) error {
			if i == 15 {
				cancel()
				st.headSize = func(n int64) int64 { return n - 1 } // read later in this same call
			}
			return nil
		}
		var out bytes.Buffer
		report, err := measure.Run(ctx, config(st, &out, &fakeClock{step: time.Millisecond}, measure.ProbeLatency, latency))
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run: %v, want %v", err, context.Canceled)
		}
		if got := len(st.snapshot()); got != 16 {
			t.Errorf("%d calls, want 16", got)
		}
		if strings.Contains(out.String(), "head returned size") {
			t.Errorf("the output holds the failure of the row that was cut short:\n%s", out.String())
		}
		if len(report.Latency) != 2 || report.O4 != (measure.O4{}) {
			t.Fatalf("the report is %+v, want the rows put and put-over only", report)
		}
		want := render(t, func(w io.Writer) error { return measure.WriteLatencyHeader(w, 5) })
		for i, r := range report.Latency {
			if r.Op != latencyOps[i] || r.OK != 5 || r.Errors != 0 {
				t.Errorf("row %d = %+v, want %s with 5 OK", i, r, latencyOps[i])
			}
			want += render(t, func(w io.Writer) error { return measure.WriteLatencyRow(w, r) })
		}
		if out.String() != want {
			t.Errorf("wrote\n%s\nwant\n%s", out.String(), want)
		}
	})

	t.Run("before Run", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		st := newFake()
		_, err := measure.Run(ctx, config(st, io.Discard, &fakeClock{}, measure.ProbeLatency, latency))
		if !errors.Is(err, context.Canceled) || len(st.snapshot()) != 0 {
			t.Errorf("Run: %v after %d calls; want %v and no call", err, len(st.snapshot()), context.Canceled)
		}
	})
}

// prefixWriter accepts every write until one whose bytes begin with prefix. It fails that
// write, and every later one, with err. With a nil err it never fails.
type prefixWriter struct {
	prefix string
	err    error
	failed bool
}

func (w *prefixWriter) Write(p []byte) (int, error) {
	if w.err != nil && (w.failed || bytes.HasPrefix(p, []byte(w.prefix))) {
		w.failed = true
		return 0, w.err
	}
	return len(p), nil
}

// §6, "The writer's error comes first": ctx ends during the last request of a row that is
// then finished, and the write that follows fails.
func TestRunReturnsTheWritersErrorFirst(t *testing.T) {
	errOut := errors.New("the output failed")
	for _, tc := range []struct {
		name   string
		at     int    // the index of the call that cancels, and is OK
		prefix string // of the write that fails
		rows   int
	}{
		{"the row", 5, "put ", 1},
		{"the O4 line", 25, "o4:", 5},
	} {
		// The control: with an Out that never fails, the error is that of ctx.
		for _, writeErr := range []error{errOut, nil} {
			t.Run(fmt.Sprintf("%s, write error %v", tc.name, writeErr), func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				st := newFake()
				st.hook = func(_ context.Context, i int, _ call) error {
					if i == tc.at {
						cancel()
					}
					return nil
				}
				w := &prefixWriter{prefix: tc.prefix, err: writeErr}
				report, err := measure.Run(ctx, config(st, w, &fakeClock{step: time.Millisecond},
					measure.ProbeLatency, latencyPlan(5, 4096)))
				if writeErr == nil {
					if !errors.Is(err, context.Canceled) {
						t.Errorf("Run: %v, want %v", err, context.Canceled)
					}
				} else if !errors.Is(err, errOut) || errors.Is(err, context.Canceled) {
					t.Errorf("Run: %v, want %v and not %v", err, errOut, context.Canceled)
				}
				if w.failed != (writeErr != nil) {
					t.Errorf("a write that begins with %q failed: %t, want %t", tc.prefix, w.failed, writeErr != nil)
				}
				if got := len(st.snapshot()); got != tc.at+1 {
					t.Errorf("%d calls, want %d", got, tc.at+1)
				}
				if len(report.Latency) != tc.rows {
					t.Fatalf("the report has rows %+v, want %d", report.Latency, tc.rows)
				}
				for i, r := range report.Latency {
					if r.Op != latencyOps[i] || r.OK != 5 || r.Errors != 0 {
						t.Errorf("row %d = %+v, want %s with 5 OK and no error", i, r, latencyOps[i])
					}
				}
				if want := tc.rows == len(latencyOps); report.O4.SmallOK != want {
					t.Errorf("O4 = %+v, want SmallOK %t", report.O4, want)
				}
			})
		}
	}
}

// §6, Run and Validate: what Run refuses, before any request and any read of Rand.
func TestRunRefuses(t *testing.T) {
	base := func(st *fakeStore, rand io.Reader) measure.Config {
		c := config(st, io.Discard, &fakeClock{}, measure.ProbeAll, measure.Plan{LatencySizes: []int64{1},
			Samples: 1, ThroughputSizes: []int64{1, 1024}, Parallel: []int{1}, StepTime: time.Second, StepBytes: 1024,
			Swaps: 1, SwapSize: 1, PointPuts: []int{1}, PointSize: 1})
		c.Rand = rand
		return c
	}
	// Without the changes below, the same Config is accepted, also with the swap probe. It
	// also has sizes of 1.
	for _, probes := range []measure.Probes{measure.ProbeAll, measure.ProbeAll | measure.ProbeSwap} {
		st, rand := newFake(), &zeroReader{}
		c := base(st, rand)
		c.Probes = probes
		mustRun(t, c)
		if len(st.snapshot()) == 0 || rand.reads == 0 {
			t.Fatalf("a run that is accepted made %d calls and %d reads of Rand", len(st.snapshot()), rand.reads)
		}
	}
	// The whole text for the Probes that hold an unknown bit.
	unknownBit := map[measure.Probes]string{
		8:  "measure: Probes 0x8 holds a bit outside ProbeAll and ProbeSwap",
		15: "measure: Probes 0xf holds a bit outside ProbeAll and ProbeSwap",
	}
	for _, tc := range []struct {
		name   string
		change func(*measure.Config)
	}{
		{"latency size 0", func(c *measure.Config) { c.Plan.LatencySizes = []int64{0} }},
		{"throughput size 0", func(c *measure.Config) { c.Plan.ThroughputSizes = []int64{0} }},
		{"Samples 0", func(c *measure.Config) { c.Plan.Samples = 0 }},
		{"Samples 0, throughput only", func(c *measure.Config) {
			c.Plan.Samples, c.Probes = 0, measure.ProbeThroughput
		}},
		{"Parallel 0", func(c *measure.Config) { c.Plan.Parallel = []int{0} }},
		{"StepTime 0", func(c *measure.Config) { c.Plan.StepTime = 0 }},
		{"StepTime 0, latency only", func(c *measure.Config) {
			c.Plan.StepTime, c.Probes = 0, measure.ProbeLatency
		}},
		{"StepBytes below the largest size", func(c *measure.Config) { c.Plan.StepBytes = 1023 }},
		{"no LatencySizes", func(c *measure.Config) { c.Plan.LatencySizes = nil }},
		{"no ThroughputSizes", func(c *measure.Config) { c.Plan.ThroughputSizes = nil }},
		{"no Parallel", func(c *measure.Config) { c.Plan.Parallel = nil }},
		{"a Prefix elsewhere", func(c *measure.Config) { c.Prefix = "other/x/" }},
		{"no Prefix", func(c *measure.Config) { c.Prefix = "" }},
		{"a Prefix without a final slash", func(c *measure.Config) { c.Prefix = "strata-measure/x" }},
		{"the root as Prefix", func(c *measure.Config) { c.Prefix = "strata-measure/" }},
		{"no Store", func(c *measure.Config) { c.Store = nil }},
		{"no Out", func(c *measure.Config) { c.Out = nil }},
		{"no probe", func(c *measure.Config) { c.Probes = 0 }},
		{"Swaps 0, with the swap probe", func(c *measure.Config) {
			c.Plan.Swaps, c.Probes = 0, measure.ProbeSwap
		}},
		{"every probe and an unknown one", func(c *measure.Config) {
			c.Probes = measure.ProbeAll | measure.ProbeSwap | 8
		}},
		{"only an unknown probe", func(c *measure.Config) { c.Probes = 8 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, rand := newFake(), &zeroReader{}
			c := base(st, rand)
			tc.change(&c)
			_, err := measure.Run(context.Background(), c)
			if err == nil {
				t.Error("Run returned nil, want an error")
			} else if want, ok := unknownBit[c.Probes]; ok && err.Error() != want {
				t.Errorf("Run: %q, want %q", err, want)
			}
			if calls := len(st.snapshot()); calls != 0 || rand.reads != 0 {
				t.Errorf("Run made %d calls and %d reads of Rand before it refused", calls, rand.reads)
			}
		})
	}

	// §6's table: the lists of a probe that is not selected may be empty.
	t.Run("accepts the empty lists of the other probe", func(t *testing.T) {
		report := mustRun(t, config(newFake(), io.Discard, &fakeClock{}, measure.ProbeLatency, latencyPlan(1, 1)))
		if len(report.Latency) != 5 {
			t.Errorf("%d rows, want 5", len(report.Latency))
		}
		report = mustRun(t, config(newFake(), io.Discard, &fakeClock{}, measure.ProbeThroughput,
			throughputPlan(1, []int{1}, 1)))
		if len(report.Throughput) != 2 {
			t.Errorf("%d steps, want 2", len(report.Throughput))
		}
	})
}
