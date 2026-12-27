package main

// The fakes that the tests of docs/strata-measure.md §3, §4, §5, §8.1 and §9 use.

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

// testCall is one call that a testStore received.
type testCall struct{ method, key string }

// testStore is a measure.Store in memory.
type testStore struct {
	// hook, if set, runs in every call, after the call is recorded and without the lock.
	// An error from it fails the call.
	hook func(c testCall) error

	mu       sync.Mutex
	objects  map[string][]byte
	versions map[string]int
	calls    []testCall
}

func newTestStore(keys ...string) *testStore {
	s := &testStore{objects: make(map[string][]byte), versions: make(map[string]int)}
	for _, k := range keys {
		s.objects[k] = []byte("x")
	}
	return s
}

func (s *testStore) record(method, key string) error {
	c := testCall{method, key}
	s.mu.Lock()
	s.calls = append(s.calls, c)
	n := len(s.calls)
	s.mu.Unlock()
	// A run with the plan of testRun.do makes fewer than 100 calls. The bound stops a step
	// that never claims its bytes, which would otherwise go on for all of StepTime.
	if n >= 10_000 {
		panic("testStore: 10000 calls: a step of the run does not stop")
	}
	if s.hook != nil {
		return s.hook(c)
	}
	return nil
}

func (s *testStore) Put(_ context.Context, key string, data []byte) error {
	if err := s.record("Put", key); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = bytes.Clone(data)
	s.versions[key]++
	return nil
}

// etag returns the ETag of the object at key, which is new after each write, or "" if there
// is none. The caller holds the lock.
func (s *testStore) etag(key string) string {
	if _, ok := s.objects[key]; !ok {
		return ""
	}
	return fmt.Sprintf("v%d", s.versions[key])
}

func (s *testStore) PutIfMatch(_ context.Context, key string, data []byte, etag string) (string, error) {
	if err := s.record("PutIfMatch", key); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if etag != s.etag(key) {
		return "", store.ErrPrecondition
	}
	s.objects[key] = bytes.Clone(data)
	s.versions[key]++
	return s.etag(key), nil
}

func (s *testStore) Get(_ context.Context, key string) ([]byte, error) {
	if err := s.record("Get", key); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.objects[key]
	if !ok {
		return nil, store.ErrNotFound
	}
	return bytes.Clone(b), nil
}

func (s *testStore) Head(_ context.Context, key string) (store.ObjectInfo, error) {
	if err := s.record("Head", key); err != nil {
		return store.ObjectInfo{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.objects[key]
	if !ok {
		return store.ObjectInfo{}, store.ErrNotFound
	}
	return store.ObjectInfo{Key: key, Size: int64(len(b)), ETag: s.etag(key)}, nil
}

func (s *testStore) List(_ context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	if err := s.record("List", ""); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var infos []store.ObjectInfo
	for _, k := range slices.Sorted(maps.Keys(s.objects)) {
		if len(infos) < max && strings.HasPrefix(k, prefix) && k > after {
			infos = append(infos, store.ObjectInfo{Key: k, Size: int64(len(s.objects[k]))})
		}
	}
	return infos, nil
}

// keys returns the keys that the store received in calls of method, in order.
func (s *testStore) keys(method string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, c := range s.calls {
		if c.method == method {
			out = append(out, c.key)
		}
	}
	return out
}

// testRun is one call of run. Its zero value, but for args, is a run that succeeds.
type testRun struct {
	args    []string
	env     map[string]string // nil: testEnv
	store   *testStore        // nil: an empty one
	openErr error
	ctx     context.Context // nil: context.Background()
	out     io.Writer       // nil: a buffer, whose text is in testResult.stdout
}

type testResult struct {
	status         int
	stdout, stderr string
	opened         []store.S3Config
	store          *testStore
}

var testEnv = map[string]string{
	"AWS_ACCESS_KEY_ID":     "test-id",
	"AWS_SECRET_ACCESS_KEY": "test-secret",
	"AWS_SESSION_TOKEN":     "test-token",
}

func (r testRun) do(t *testing.T) testResult {
	t.Helper()
	if r.env == nil {
		r.env = testEnv
	}
	if r.store == nil {
		r.store = newTestStore()
	}
	if r.ctx == nil {
		r.ctx = context.Background()
	}
	var stdout, stderr bytes.Buffer
	if r.out == nil {
		r.out = &stdout
	}
	res := testResult{store: r.store}
	open := func(cfg store.S3Config) (measure.Store, error) {
		res.opened = append(res.opened, cfg)
		if r.openErr != nil {
			return nil, r.openErr
		}
		return r.store, nil
	}
	plan := measure.Plan{LatencySizes: []int64{4096}, Samples: 2, ThroughputSizes: []int64{4096},
		Parallel: []int{1, 2}, StepTime: time.Minute, StepBytes: 4 * 4096,
		Swaps: 2, SwapSize: 5100, PointPuts: []int{1, 3}, PointSize: 1024}
	getenv := func(name string) string { return r.env[name] }
	res.status = run(r.ctx, r.args, getenv, r.out, &stderr, open, plan)
	res.stdout, res.stderr = stdout.String(), stderr.String()
	return res
}

// checkUsage checks §3.6: status 2, nothing opened, nothing on standard output, and text,
// which is given here as Escape leaves it.
func checkUsage(t *testing.T, res testResult, text string) {
	t.Helper()
	want := "strata-measure: " + text + "\nRun \"strata-measure --help\" to list the flags.\n"
	if res.status != 2 || res.stderr != want {
		t.Errorf("status %d, standard error\n%q\nwant 2,\n%q", res.status, res.stderr, want)
	}
	if res.stdout != "" {
		t.Errorf("standard output holds %q, want nothing", res.stdout)
	}
	if len(res.opened) != 0 {
		t.Errorf("open was called with %+v", res.opened)
	}
}

// checkFailed checks §4: status 1 and exactly text, as Escape leaves it, on standard error.
func checkFailed(t *testing.T, res testResult, text string) {
	t.Helper()
	if want := "strata-measure: " + text + "\n"; res.status != 1 || res.stderr != want {
		t.Errorf("status %d, standard error\n%q\nwant 1,\n%q", res.status, res.stderr, want)
	}
}

// checkRan checks that a run came to its end, and returns the one config that open got.
func checkRan(t *testing.T, res testResult) store.S3Config {
	t.Helper()
	if res.status != 0 || res.stderr != "" {
		t.Fatalf("status %d, standard error %q; want 0 and nothing", res.status, res.stderr)
	}
	if !strings.Contains(res.stdout, "\n\ndone in ") {
		t.Errorf("standard output has no last line:\n%s", res.stdout)
	}
	if len(res.opened) != 1 {
		t.Fatalf("open was called %d times, want once", len(res.opened))
	}
	return res.opened[0]
}
