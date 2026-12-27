package measure_test

// The fakes that the tests of docs/strata-measure.md use: a store in memory, clocks,
// readers for Rand, CPU functions, and writers that fail.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/measure"
	"strata/internal/store"
)

// testPrefix is a prefix of the form that NewRunPrefix returns.
const testPrefix = "strata-measure/20261222T131448Z-0a1b2c3d/"

// call is one call that a fakeStore received.
type call struct {
	method   string // "Put", "PutIfMatch", "Get", "Head" or "List"
	key      string // of every method but List
	prefix   string // of List
	after    string // of List
	max      int    // of List
	n        int    // len(data) of Put and PutIfMatch
	limit    int64  // store.MaxBytes of the call's ctx
	limited  bool   // whether the ctx had such a limit
	deadline bool   // whether the ctx had a deadline
	err      error  // what the call returned

	etag string    // the condition of PutIfMatch
	body *keptBody // of Put and PutIfMatch
}

// keptBody holds the slice that a Put or a PutIfMatch was given, and a copy made at the
// call.
type keptBody struct {
	kept   []byte
	copied []byte
}

// fakeStore is a measure.Store in memory. The fields down to headETag are set before use.
// The ETag of an object is etagOf the number of times that its key was written.
type fakeStore struct {
	// hook, if set, runs in every call, after the call is recorded and without the lock.
	// i is the call's index in calls. An error from it fails the call.
	hook      func(ctx context.Context, i int, c call) error
	absentErr error                  // what Head of a missing key returns
	headSize  func(size int64) int64 // if set, changes the size that Head returns
	getLen    func(n int) int        // if set, changes how many bytes Get returns; at most n

	// swapped, if set, changes what a PutIfMatch returns after it wrote the object. i is the
	// call's index in calls.
	swapped func(i int, etag string) (string, error)

	// headETag, if set, changes the ETag that Head returns.
	headETag func(etag string) string

	mu       sync.Mutex
	objects  map[string][]byte
	versions map[string]int
	calls    []call
	bodies   []keptBody
	inFlight map[string]int // by method, and "" for all
	peak     map[string]int // the highest value that inFlight had
}

func newFake(keys ...string) *fakeStore {
	s := &fakeStore{absentErr: store.ErrNotFound}
	s.objects = make(map[string][]byte)
	s.versions = make(map[string]int)
	s.inFlight = make(map[string]int)
	s.peak = make(map[string]int)
	for _, k := range keys {
		s.objects[k] = []byte("x")
	}
	return s
}

func (s *fakeStore) begin(ctx context.Context, c call) (int, error) {
	c.limit, c.limited = store.MaxBytes(ctx)
	_, c.deadline = ctx.Deadline()
	s.mu.Lock()
	i := len(s.calls)
	s.calls = append(s.calls, c)
	for _, m := range []string{"", c.method} {
		s.inFlight[m]++
		s.peak[m] = max(s.peak[m], s.inFlight[m])
	}
	s.mu.Unlock()
	if s.hook != nil {
		return i, s.hook(ctx, i, c)
	}
	return i, nil
}

func (s *fakeStore) end(i int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[i].err = err
	s.inFlight[""]--
	s.inFlight[s.calls[i].method]--
}

func (s *fakeStore) Put(ctx context.Context, key string, data []byte) (err error) {
	body := keptBody{kept: data, copied: bytes.Clone(data)}
	s.mu.Lock()
	s.bodies = append(s.bodies, body)
	s.mu.Unlock()
	i, err := s.begin(ctx, call{method: "Put", key: key, n: len(data), body: &body})
	defer func() { s.end(i, err) }()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = body.copied
	s.versions[key]++
	return nil
}

// etagOf returns the ETag of an object whose key was written n times.
func etagOf(n int) string { return fmt.Sprintf("v%d", n) }

func (s *fakeStore) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (got string, err error) {
	body := keptBody{kept: data, copied: bytes.Clone(data)}
	s.mu.Lock()
	s.bodies = append(s.bodies, body)
	s.mu.Unlock()
	i, err := s.begin(ctx, call{method: "PutIfMatch", key: key, n: len(data), etag: etag, body: &body})
	defer func() { s.end(i, err) }()
	if err != nil {
		return "", err
	}
	got, err = s.writeIf(key, body.copied, etag)
	if err == nil && s.swapped != nil {
		got, err = s.swapped(i, got)
	}
	return got, err
}

// writeIf writes the object as a store with conditions does: with an etag only over the
// object that has it, and with none only if there is no object.
func (s *fakeStore) writeIf(key string, data []byte, etag string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, exists := s.objects[key]
	switch {
	case etag == "" && exists, etag != "" && exists && etag != etagOf(s.versions[key]):
		return "", store.ErrPrecondition
	case etag != "" && !exists:
		return "", store.ErrNotFound
	}
	s.objects[key] = data
	s.versions[key]++
	return etagOf(s.versions[key]), nil
}

// remove deletes an object, as a person or a lifecycle rule can.
func (s *fakeStore) remove(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
}

func (s *fakeStore) Get(ctx context.Context, key string) (data []byte, err error) {
	i, err := s.begin(ctx, call{method: "Get", key: key})
	defer func() { s.end(i, err) }()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.objects[key]
	if !ok {
		return nil, store.ErrNotFound
	}
	if s.getLen != nil {
		b = b[:s.getLen(len(b))]
	}
	return bytes.Clone(b), nil
}

func (s *fakeStore) Head(ctx context.Context, key string) (info store.ObjectInfo, err error) {
	i, err := s.begin(ctx, call{method: "Head", key: key})
	defer func() { s.end(i, err) }()
	if err != nil {
		return store.ObjectInfo{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.objects[key]
	if !ok {
		return store.ObjectInfo{}, s.absentErr
	}
	size := int64(len(b))
	if s.headSize != nil {
		size = s.headSize(size)
	}
	etag := etagOf(s.versions[key])
	if s.headETag != nil {
		etag = s.headETag(etag)
	}
	return store.ObjectInfo{Key: key, Size: size, ETag: etag}, nil
}

func (s *fakeStore) List(ctx context.Context, prefix, after string, max int) (infos []store.ObjectInfo, err error) {
	i, err := s.begin(ctx, call{method: "List", prefix: prefix, after: after, max: max})
	defer func() { s.end(i, err) }()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range slices.Sorted(maps.Keys(s.objects)) {
		if len(infos) == max {
			break
		}
		if strings.HasPrefix(k, prefix) && k > after {
			infos = append(infos, store.ObjectInfo{Key: k, Size: int64(len(s.objects[k]))})
		}
	}
	return infos, nil
}

// snapshot returns the calls so far.
func (s *fakeStore) snapshot() []call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// highest returns the most calls of method that were in flight at once; "" is any method.
func (s *fakeStore) highest(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peak[method]
}

// flying returns the calls of method that are in flight now.
func (s *fakeStore) flying(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inFlight[method]
}

// ofMethod returns the calls of one method, in order.
func ofMethod(calls []call, method string) []call {
	var out []call
	for _, c := range calls {
		if c.method == method {
			out = append(out, c)
		}
	}
	return out
}

// keysOf returns the keys of calls, in order.
func keysOf(calls []call) []string {
	var out []string
	for _, c := range calls {
		out = append(out, c.key)
	}
	return out
}

// storedKeys returns the keys of the Puts that returned nil, in order.
func storedKeys(calls []call) []string {
	var out []string
	for _, c := range ofMethod(calls, "Put") {
		if c.err == nil {
			out = append(out, c.key)
		}
	}
	return out
}

// distinct tells whether no key occurs twice.
func distinct(keys []string) bool {
	seen := make(map[string]bool)
	for _, k := range keys {
		if seen[k] {
			return false
		}
		seen[k] = true
	}
	return true
}

// injected is the error with which failAt and failEvery fail call i.
func injected(i int) error { return fmt.Errorf("injected failure %d", i) }

// failAt returns a hook that fails the calls with the given indexes.
func failAt(indexes ...int) func(context.Context, int, call) error {
	return func(_ context.Context, i int, _ call) error {
		if slices.Contains(indexes, i) {
			return injected(i)
		}
		return nil
	}
}

// failEvery returns a hook that fails every n-th call of method.
func failEvery(method string, n int) func(context.Context, int, call) error {
	var mu sync.Mutex
	seen := 0
	return func(_ context.Context, i int, c call) error {
		if c.method != method {
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		seen++
		if seen%n == 0 {
			return injected(i)
		}
		return nil
	}
}

// The bounds of a fakeClock, so that a step that would never stop comes to an end. No
// correct run of these tests comes near them.
const (
	clockRunaway = 10_000  // after this many calls, each call adds an hour
	clockPanic   = 100_000 // this call panics
)

// fakeClock advances by step on each call. With step 0 it never advances, up to
// clockRunaway calls.
type fakeClock struct {
	step time.Duration

	mu    sync.Mutex
	calls int
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC).Add(time.Duration(c.calls) * c.step)
	c.calls++
	if c.calls >= clockPanic {
		panic(fmt.Sprintf("fakeClock: %d calls: a step of Run does not stop", c.calls))
	}
	if over := c.calls - clockRunaway; over > 0 {
		t = t.Add(time.Duration(over) * time.Hour)
	}
	return t
}

// fakeCPU advances by step on each call.
type fakeCPU struct {
	step time.Duration

	mu    sync.Mutex
	total time.Duration
}

func (c *fakeCPU) read() (time.Duration, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.total += c.step
	return c.total, true
}

func cpuUnknown() (time.Duration, bool) { return 0, false }

// zeroReader returns only zeros, and counts its calls.
type zeroReader struct{ reads int }

func (r *zeroReader) Read(p []byte) (int, error) {
	r.reads++
	clear(p)
	return len(p), nil
}

// failReader fails every read.
type failReader struct{ err error }

func (r failReader) Read([]byte) (int, error) { return 0, r.err }

// limitWriter accepts limit bytes and then fails every write with err. onFail, if set,
// runs at the first failure.
type limitWriter struct {
	limit  int
	err    error
	onFail func()

	buf    bytes.Buffer
	failed bool
}

func (w *limitWriter) Write(p []byte) (int, error) {
	room := w.limit - w.buf.Len()
	if len(p) <= room {
		return w.buf.Write(p)
	}
	w.buf.Write(p[:room])
	if !w.failed && w.onFail != nil {
		w.onFail()
	}
	w.failed = true
	return room, w.err
}

// failOnceWriter fails its first write only.
type failOnceWriter struct {
	err    error
	failed bool
}

func (w *failOnceWriter) Write(p []byte) (int, error) {
	if !w.failed {
		w.failed = true
		return 0, w.err
	}
	return len(p), nil
}

// config returns a Config that Run accepts, with no CPU time.
func config(st measure.Store, out io.Writer, clock *fakeClock, probes measure.Probes, plan measure.Plan) measure.Config {
	return measure.Config{Store: st, Out: out, Prefix: testPrefix, Plan: plan, Probes: probes,
		Clock: clock.now, Rand: &zeroReader{}, CPU: cpuUnknown}
}

// latencyPlan returns a plan for the latency probe alone.
func latencyPlan(samples int, sizes ...int64) measure.Plan {
	return measure.Plan{LatencySizes: sizes, Samples: samples, StepTime: time.Second}
}

// throughputPlan returns a plan for the throughput probe alone, with steps that stop at
// stepBytes when the clock does not advance.
func throughputPlan(stepBytes int64, parallel []int, sizes ...int64) measure.Plan {
	return measure.Plan{Samples: 1, ThroughputSizes: sizes, Parallel: parallel,
		StepTime: 10 * time.Second, StepBytes: stepBytes}
}

// render returns what a writer of §8.2 writes.
func render(t *testing.T, write func(io.Writer) error) string {
	t.Helper()
	var b bytes.Buffer
	if err := write(&b); err != nil {
		t.Fatalf("writer: %v", err)
	}
	return b.String()
}

// checkCalls checks §7.4 and the limit of §7.1 and §7.2 on every call that Run made. Run
// was given a ctx with no deadline, so no call has one: StepTime cuts no request short.
func checkCalls(t *testing.T, calls []call) {
	t.Helper()
	sizes := make(map[string]int)
	for i, c := range calls {
		if c.deadline {
			t.Errorf("call %d: the ctx of a %s has a deadline", i, c.method)
		}
		if c.method == "List" {
			t.Errorf("call %d is a List", i)
			continue
		}
		if !strings.HasPrefix(c.key, testPrefix) || c.key == testPrefix {
			t.Errorf("call %d: %s of key %q, which is not under %q", i, c.method, c.key, testPrefix)
		}
		switch c.method {
		case "Put":
			sizes[c.key] = c.n
		case "Get":
			if want := int64(sizes[c.key]); !c.limited || c.limit != want {
				t.Errorf("call %d: Get with MaxBytes %d, %t; want %d, true", i, c.limit, c.limited, want)
			}
		}
	}
}
