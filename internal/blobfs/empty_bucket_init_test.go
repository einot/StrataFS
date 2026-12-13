package blobfs

// Clean-room tests for ADR 0039, "A filesystem is created only in an empty
// bucket" (docs/adr/0039-a-filesystem-is-created-only-in-an-empty-bucket.md),
// which are the tests for #79 and #80 in package blobfs. They are written from
// sections 1 to 4 and section 8 of that ADR, without reading the
// implementation. They cover section 8's items 1 to 10:
//
//   - section 1's rule: when the read of the root pointer answers
//     store.ErrNotFound, a writable New makes exactly one List(ctx, "", "", 1)
//     after that read and before any write, and creates a filesystem only if
//     it returns nothing; a read-only New makes no List;
//   - section 2's refusals: ErrBucketNotEmpty, the store's name and the first
//     listed key quoted with strconv.QuoteToASCII; a failed List wrapped with
//     %w and not as ErrBucketNotEmpty; nothing written, nothing logged as
//     "initializing new filesystem", the bucket byte-identical;
//   - section 3: a missing directory is still created and gets a filesystem;
//     .DS_Store counts as an object; a root that is a symbolic link to a
//     directory is listed through the link;
//   - section 4: two first mounts of one empty bucket.
//
// Not covered, on purpose, because ADR 0039 section 8 leaves them to review:
// that the List is on loadOrInit's writable not-found branch and nowhere else,
// the TLA+ line, New's doc comment and README.md. Nothing here pins any part of
// an error's text beyond what section 2 pins.
//
// Safety, as the other files of this package do it: every New, Close and FS
// call runs in bpGo or a bp* helper and is waited for under btHangBound;
// every hold the harness takes selects on the test's context, which a cleanup
// cancels, and a cleanup releases every hold; every bucket is a local
// directory under the test's t.TempDir(); every mount has SnapshotRetention -1
// except item 2's run with 1, which section 8 asks for. The harness's records
// are read before the bucket is inspected, and the bucket is inspected through
// the *store.Local beneath the harness, never through it.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/store"
)

// eb39InitMsg is the message of the record initEmpty logs (ADR 0039 section 2).
const eb39InitMsg = "initializing new filesystem"

// eb39ErrInjected is the harness's injected error. It is not typed: it is none
// of store.ErrNotFound, store.ErrPrecondition and store.ErrUnsupported.
var eb39ErrInjected = errors.New("eb39: injected store fault")

// eb39Call is one call the harness received: its method, its key (or a List's
// prefix), and a List's after and max.
type eb39Call struct {
	op    string
	key   string
	after string
	max   int
}

func (c eb39Call) String() string {
	if c.op == "List" {
		return fmt.Sprintf("List(%q, %q, %d)", c.key, c.after, c.max)
	}
	return fmt.Sprintf("%s(%q)", c.op, c.key)
}

// eb39IsWrite reports whether c is a call of Put, Delete or PutIfMatch.
func eb39IsWrite(c eb39Call) bool {
	return c.op == "Put" || c.op == "Delete" || c.op == "PutIfMatch"
}

// eb39Hold is one held call. entered is closed when the call is held.
type eb39Hold struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func eb39NewHold() *eb39Hold {
	return &eb39Hold{entered: make(chan struct{}), release: make(chan struct{})}
}

// Release lets the held call go on. It may be called more than once.
func (h *eb39Hold) Release() { h.once.Do(func() { close(h.release) }) }

// hold signals entered, then waits until the hold is released or ctx ends.
func (h *eb39Hold) hold(ctx context.Context) {
	close(h.entered)
	select {
	case <-h.release:
	case <-ctx.Done():
	}
}

// eb39Store is a store.Store over another that records every call, in call
// order, and passes each through, except for the one-shot faults and holds it
// is armed with. It does not embed store.Store, so every method it has is one
// written here.
type eb39Store struct {
	inner   store.Store
	testCtx context.Context

	mu          sync.Mutex
	calls       []eb39Call
	listErr     error
	failSwap    bool
	snapPutHold *eb39Hold
	swapHold    *eb39Hold
	holds       []*eb39Hold

	// snapPutDone is closed once the first Put under snapshotPrefix has
	// returned from the inner store.
	snapPutDone chan struct{}
	snapOnce    sync.Once
}

var _ store.Store = (*eb39Store)(nil)

// eb39NewStore makes a harness over inner. A cleanup cancels its context and,
// before that, releases every hold.
func eb39NewStore(t *testing.T, inner store.Store) *eb39Store {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s := &eb39Store{inner: inner, testCtx: ctx, snapPutDone: make(chan struct{})}
	t.Cleanup(s.releaseAll)
	return s
}

// armListErr makes every List return err without calling the inner store.
func (s *eb39Store) armListErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listErr = err
}

// armFailSwap makes the next PutIfMatch of rootKey return eb39ErrInjected
// without calling the inner store.
func (s *eb39Store) armFailSwap() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failSwap = true
}

// armHoldSnapPut holds the next Put under snapshotPrefix, then passes it
// through.
func (s *eb39Store) armHoldSnapPut() *eb39Hold {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapPutHold = eb39NewHold()
	s.holds = append(s.holds, s.snapPutHold)
	return s.snapPutHold
}

// armHoldSwap holds the next PutIfMatch of rootKey, then passes it through.
func (s *eb39Store) armHoldSwap() *eb39Hold {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.swapHold = eb39NewHold()
	s.holds = append(s.holds, s.swapHold)
	return s.swapHold
}

func (s *eb39Store) releaseAll() {
	s.mu.Lock()
	holds := append([]*eb39Hold(nil), s.holds...)
	s.mu.Unlock()
	for _, h := range holds {
		h.Release()
	}
}

func (s *eb39Store) record(c eb39Call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, c)
}

// records returns a copy of every call so far, in call order.
func (s *eb39Store) records() []eb39Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]eb39Call(nil), s.calls...)
}

// firstSnapshotPut returns the key of the first Put under snapshotPrefix the
// harness received, or "".
func (s *eb39Store) firstSnapshotPut() string {
	for _, c := range s.records() {
		if c.op == "Put" && strings.HasPrefix(c.key, snapshotPrefix) {
			return c.key
		}
	}
	return ""
}

func (s *eb39Store) Get(ctx context.Context, key string) ([]byte, error) {
	s.record(eb39Call{op: "Get", key: key})
	return s.inner.Get(ctx, key)
}

func (s *eb39Store) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	s.record(eb39Call{op: "GetWithETag", key: key})
	return s.inner.GetWithETag(ctx, key)
}

func (s *eb39Store) GetRange(ctx context.Context, key string, off int64, n int64) ([]byte, error) {
	s.record(eb39Call{op: "GetRange", key: key})
	return s.inner.GetRange(ctx, key, off, n)
}

func (s *eb39Store) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	s.record(eb39Call{op: "Head", key: key})
	return s.inner.Head(ctx, key)
}

func (s *eb39Store) Put(ctx context.Context, key string, data []byte) error {
	s.record(eb39Call{op: "Put", key: key})
	isSnap := strings.HasPrefix(key, snapshotPrefix)
	var hold *eb39Hold
	if isSnap {
		s.mu.Lock()
		hold, s.snapPutHold = s.snapPutHold, nil
		s.mu.Unlock()
	}
	if hold != nil {
		hold.hold(s.testCtx)
	}
	err := s.inner.Put(ctx, key, data)
	if isSnap {
		s.snapOnce.Do(func() { close(s.snapPutDone) })
	}
	return err
}

func (s *eb39Store) Delete(ctx context.Context, key string) error {
	s.record(eb39Call{op: "Delete", key: key})
	return s.inner.Delete(ctx, key)
}

func (s *eb39Store) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	s.record(eb39Call{op: "List", key: prefix, after: after, max: max})
	s.mu.Lock()
	err := s.listErr
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return s.inner.List(ctx, prefix, after, max)
}

func (s *eb39Store) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	s.record(eb39Call{op: "PutIfMatch", key: key})
	if key != rootKey {
		return s.inner.PutIfMatch(ctx, key, data, etag)
	}
	s.mu.Lock()
	fail := s.failSwap
	s.failSwap = false
	var hold *eb39Hold
	if !fail {
		hold, s.swapHold = s.swapHold, nil
	}
	s.mu.Unlock()
	if fail {
		return "", eb39ErrInjected
	}
	if hold != nil {
		hold.hold(s.testCtx)
	}
	return s.inner.PutIfMatch(ctx, key, data, etag)
}

func (s *eb39Store) Name() string { return s.inner.Name() }

// eb39Config is every mount's Config here.
func eb39Config(st store.Store, readOnly bool, retention int, lg *slog.Logger) Config {
	return Config{
		Store:             st,
		ChunkSize:         bpCS,
		OwnerUID:          501,
		OwnerGID:          20,
		ReadOnly:          readOnly,
		SnapshotRetention: retention,
		Log:               lg,
	}
}

// eb39Result is what one New returned.
type eb39Result struct {
	fs  *FS
	err error
}

// eb39New runs New with cfg in bpGo and waits for it under btHangBound.
func eb39New(t *testing.T, what string, cfg Config) eb39Result {
	t.Helper()
	return bpGo(func() eb39Result {
		fs, err := New(context.Background(), cfg)
		return eb39Result{fs, err}
	}).wait(t, what)
}

// eb39MustNew is eb39New for a New that must succeed.
func eb39MustNew(t *testing.T, what string, cfg Config) *FS {
	t.Helper()
	r := eb39New(t, what, cfg)
	if r.err != nil {
		t.Fatalf("%s = %v, want success", what, r.err)
	}
	if r.fs == nil {
		t.Fatalf("%s returned a nil *FS and a nil error", what)
	}
	return r.fs
}

// eb39Close closes fs under the hang bound and reports an error from it.
func eb39Close(t *testing.T, fs *FS, what string) {
	t.Helper()
	if err := bpDo(t, what, func() error { return fs.Close(context.Background()) }); err != nil {
		t.Errorf("%s = %v, want nil", what, err)
	}
}

// eb39Read returns every object st lists, by key, with its bytes.
func eb39Read(t *testing.T, st *store.Local, when string) map[string][]byte {
	t.Helper()
	ctx := context.Background()
	objs, err := st.List(ctx, "", "", 0)
	if err != nil {
		t.Fatalf("%s: List(\"\", \"\", 0) on the bucket: %v", when, err)
	}
	out := make(map[string][]byte, len(objs))
	for _, o := range objs {
		data, err := st.Get(ctx, o.Key)
		if err != nil {
			t.Fatalf("%s: Get(%q) on the bucket: %v", when, o.Key, err)
		}
		out[o.Key] = data
	}
	return out
}

// eb39Keys returns b's keys in byte order.
func eb39Keys(b map[string][]byte) []string {
	keys := make([]string, 0, len(b))
	for k := range b {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// eb39Diff describes every way after differs from before, by key and bytes.
func eb39Diff(before, after map[string][]byte) []string {
	seen := make(map[string]bool, len(before)+len(after))
	var keys []string
	for _, m := range []map[string][]byte{before, after} {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		was, inBefore := before[k]
		is, inAfter := after[k]
		switch {
		case !inBefore:
			out = append(out, fmt.Sprintf("object %q (%d bytes) appeared", k, len(is)))
		case !inAfter:
			out = append(out, fmt.Sprintf("object %q (%d bytes) was deleted", k, len(was)))
		case !bytes.Equal(was, is):
			out = append(out, fmt.Sprintf("object %q changed from %d to %d bytes, or in its bytes", k, len(was), len(is)))
		}
	}
	return out
}

// eb39WantOneEmptinessList requires calls to hold exactly one List, with the
// arguments "", "" and 1 (ADR 0039 section 1, rule 2).
func eb39WantOneEmptinessList(t *testing.T, what string, calls []eb39Call) {
	t.Helper()
	var lists []eb39Call
	for _, c := range calls {
		if c.op == "List" {
			lists = append(lists, c)
		}
	}
	want := eb39Call{op: "List", key: "", after: "", max: 1}
	if len(lists) != 1 || lists[0] != want {
		t.Errorf("%s made the List calls %v, want exactly one, %v: a writable New that finds no root pointer "+
			"makes exactly one call, List(ctx, \"\", \"\", 1) (ADR 0039 section 1, rule 2). Every call: %v",
			what, lists, want, calls)
	}
}

// eb39WantNoWrites requires calls to hold no Put, Delete or PutIfMatch.
func eb39WantNoWrites(t *testing.T, what string, calls []eb39Call, why string) {
	t.Helper()
	var writes []eb39Call
	for _, c := range calls {
		if eb39IsWrite(c) {
			writes = append(writes, c)
		}
	}
	if len(writes) != 0 {
		t.Errorf("%s made the writes %v, want none: %s", what, writes, why)
	}
}

// eb39WantBucket requires inspect to hold exactly before, byte for byte, and
// no root pointer.
func eb39WantBucket(t *testing.T, what string, inspect *store.Local, before map[string][]byte, why string) {
	t.Helper()
	after := eb39Read(t, inspect, what+": after")
	for _, d := range eb39Diff(before, after) {
		t.Errorf("%s: %s, want the bucket byte-identical: %s", what, d, why)
	}
	if _, ok := after[rootKey]; ok {
		t.Errorf("%s: the bucket holds a root pointer %q afterwards, want none (%s)", what, rootKey, why)
	}
}

// eb39WantNotEmpty pins ADR 0039 section 1, rule 4, and section 2, for a
// writable New that found no root pointer and a bucket that is not empty:
// a nil *FS; an error for which errors.Is(err, ErrBucketNotEmpty) holds and
// whose text contains name and strconv.QuoteToASCII(key); exactly one List,
// ("", "", 1); no Put, Delete or PutIfMatch; no record "initializing new
// filesystem"; and the bucket, read through inspect, byte-identical to before
// and holding no root pointer. h's records are read before the bucket is.
func eb39WantNotEmpty(t *testing.T, what string, r eb39Result, h *eb39Store, logs *btCapture,
	name string, inspect *store.Local, before map[string][]byte, key string) {
	t.Helper()
	calls := h.records()
	if r.fs != nil {
		t.Errorf("%s returned a non-nil *FS, want nil: a writable New refuses a bucket that holds no root pointer "+
			"but holds an object (ADR 0039 section 1, rule 4; section 1: a refusal returns a nil *FS)", what)
	}
	if r.err == nil {
		t.Errorf("%s returned a nil error, want ADR 0039 section 2's refusal", what)
	} else {
		msg := r.err.Error()
		if !errors.Is(r.err, ErrBucketNotEmpty) {
			t.Errorf("%s = %v, want an error for which errors.Is(err, ErrBucketNotEmpty) holds (ADR 0039 section 2)",
				what, r.err)
		}
		if !strings.Contains(msg, name) {
			t.Errorf("%s: error %q, want it to contain cfg.Store.Name(), %q (ADR 0039 section 2)", what, msg, name)
		}
		if q := strconv.QuoteToASCII(key); !strings.Contains(msg, q) {
			t.Errorf("%s: error %q, want it to contain %s, strconv.QuoteToASCII of the first key the List returned, "+
				"%q (ADR 0039 section 2; Assumption 6)", what, msg, q, key)
		}
	}
	eb39WantOneEmptinessList(t, what, calls)
	eb39WantNoWrites(t, what, calls, "a refusal makes no call of Put, Delete or PutIfMatch (ADR 0039 section 1)")
	if recs := logs.withMessage(eb39InitMsg); len(recs) != 0 {
		t.Errorf("%s logged %d record(s) with the message %q, want none: a refusal creates no filesystem and logs "+
			"no such record (ADR 0039 section 2, What is logged)", what, len(recs), eb39InitMsg)
	}
	eb39WantBucket(t, what, inspect, before, "a refusal changes nothing in the bucket (ADR 0039 section 1)")
	if r.fs != nil {
		eb39Close(t, r.fs, what+": closing the *FS a refusal should not have returned")
	}
}

// eb39Seed puts a filesystem into the empty bucket st through a writable
// mount: three files, each written and committed by its own Sync, then Close.
func eb39Seed(t *testing.T, st *store.Local) {
	t.Helper()
	fs := eb39MustNew(t, "setup: New, writable, over an empty bucket", eb39Config(st, false, -1, quietLog()))
	for i, name := range []string{"one.bin", "two.bin", "three.bin"} {
		h, _ := bpCreate(t, fs, name, 0)
		bpMustWrite(t, fs, "setup: Write of "+name, h, 0, bpUnique(3000+1500*i))
		bpMustSync(t, fs, "setup: Sync after "+name)
	}
	eb39Close(t, fs, "setup: Close of the seeding mount")
}

// eb39LostRoot returns a bucket that held a filesystem, made by eb39Seed,
// whose root pointer has then been deleted directly on the bucket (#79).
func eb39LostRoot(t *testing.T) *store.Local {
	t.Helper()
	st := bpLocal(t)
	eb39Seed(t, st)
	if err := st.Delete(context.Background(), rootKey); err != nil {
		t.Fatalf("setup: Delete(%q) directly on the bucket: %v", rootKey, err)
	}
	b := eb39Read(t, st, "setup: after deleting the root pointer")
	if _, ok := b[rootKey]; ok {
		t.Fatalf("setup: the bucket still holds %q after it was deleted", rootKey)
	}
	snaps, chunks := 0, 0
	for k := range b {
		if strings.HasPrefix(k, snapshotPrefix) {
			snaps++
		}
		if strings.HasPrefix(k, chunkPrefix) {
			chunks++
		}
	}
	if snaps == 0 || chunks == 0 {
		t.Fatalf("setup: the bucket holds %d snapshot(s) and %d chunk(s), want at least one of each, so that it "+
			"stands for a filesystem whose root pointer is lost. It holds %q", snaps, chunks, eb39Keys(b))
	}
	return st
}

// eb39OneObject is a bucket of ADR 0039 section 8, item 3: one object, and
// nothing else.
type eb39OneObject struct {
	name string
	key  string
}

// eb39OneObjects are item 3's buckets.
func eb39OneObjects() []eb39OneObject {
	sum := sha256.Sum256([]byte("eb39 chunk"))
	return []eb39OneObject{
		{"one unrelated object", "unrelated/object"},
		{"one --check probe under strata-check/", "strata-check/probe-0123456789abcdef"},
		{"one chunk", chunkPrefix + fmt.Sprintf("%x", sum)},
		{"one file named .DS_Store", ".DS_Store"},
	}
}

// eb39PutOne makes a fresh bucket holding only key.
func eb39PutOne(t *testing.T, key string) *store.Local {
	t.Helper()
	st := bpLocal(t)
	if err := st.Put(context.Background(), key, []byte("not strata's: "+key)); err != nil {
		t.Fatalf("setup: Put(%q) directly on the bucket: %v", key, err)
	}
	return st
}

// eb39WaitFor waits under btHangBound for ch to close, failing the test if c
// returns first or the bound passes.
func eb39WaitFor[T any](t *testing.T, ch <-chan struct{}, c *bpCall[T], what string) {
	t.Helper()
	select {
	case <-ch:
	case <-c.done:
		select {
		case <-ch:
			return
		default:
		}
		t.Fatalf("the call returned (value %+v, panicked %v with %v) before %s", c.val, c.panicked, c.pval, what)
	case <-time.After(btHangBound):
		t.Fatalf("waited %v for %s, which never came", btHangBound, what)
	}
}

// TestNewCreatesAFilesystemInAnEmptyBucket is ADR 0039 section 8, item 1, and
// section 3's first bullet: a writable New over store.NewLocal of a fresh
// directory, and of a path that did not exist, returns a non-nil *FS and a nil
// error, logs "initializing new filesystem", and the bucket then holds an
// object at rootKey. Through a harness that records calls, the calls before
// the first write include exactly one List, List("", "", 1), and it comes
// after a read of the root pointer (section 1, rule 2).
func TestNewCreatesAFilesystemInAnEmptyBucket(t *testing.T) {
	cases := []struct {
		name string
		path func(t *testing.T) string
	}{
		{"a fresh directory", func(t *testing.T) string { return t.TempDir() }},
		{"a path that did not exist", func(t *testing.T) string {
			return filepath.Join(t.TempDir(), "missing", "deeper", "bucket")
		}},
	}
	for _, tc := range cases {
		for _, through := range []bool{false, true} {
			name := tc.name
			if through {
				name += ", through a recording store"
			}
			t.Run(name, func(t *testing.T) {
				st, err := store.NewLocal(tc.path(t))
				if err != nil {
					t.Fatalf("setup: store.NewLocal: %v", err)
				}
				var cfgStore store.Store = st
				var h *eb39Store
				if through {
					h = eb39NewStore(t, st)
					cfgStore = h
				}
				logs := newBTCapture(false)
				what := "New, writable, over " + name
				r := eb39New(t, what, eb39Config(cfgStore, false, -1, logs.logger()))
				var calls []eb39Call
				if h != nil {
					calls = h.records()
				}
				if r.err != nil {
					t.Fatalf("%s = %v, want success: a bucket that lists nothing gets a filesystem (ADR 0039 section "+
						"1, rule 5; section 3; section 8, item 1)", what, r.err)
				}
				if r.fs == nil {
					t.Fatalf("%s returned a nil *FS and a nil error, want a non-nil *FS (ADR 0039 section 8, item 1)", what)
				}
				defer eb39Close(t, r.fs, what+": Close")
				if recs := logs.withMessage(eb39InitMsg); len(recs) == 0 {
					t.Errorf("%s logged no record with the message %q, want one (ADR 0039 section 8, item 1)", what,
						eb39InitMsg)
				}
				if _, err := st.Get(context.Background(), rootKey); err != nil {
					t.Errorf("%s: Get(%q) on the bucket afterwards = %v, want the root pointer (ADR 0039 section 8, "+
						"item 1)", what, rootKey, err)
				}
				if h == nil {
					return
				}
				first := len(calls)
				for i, c := range calls {
					if eb39IsWrite(c) {
						first = i
						break
					}
				}
				before := calls[:first]
				eb39WantOneEmptinessList(t, what+", before its first write,", before)
				listAt, readAt := -1, -1
				for i, c := range before {
					if c.op == "List" && listAt < 0 {
						listAt = i
					}
					if (c.op == "GetWithETag" || c.op == "Get") && c.key == rootKey && readAt < 0 {
						readAt = i
					}
				}
				if listAt >= 0 && (readAt < 0 || readAt > listAt) {
					t.Errorf("%s made its List at call %d and its first read of %q at call %d, want the read first: "+
						"the List comes after the read of the root pointer (ADR 0039 section 1, rule 2). Every call: %v",
						what, listAt, rootKey, readAt, calls)
				}
			})
		}
	}
}

// TestNewRefusesABucketWhoseRootPointerIsLost is ADR 0039 section 8, item 2
// (#79): a bucket that held a filesystem, made by a writable New, files
// created, several Syncs and a Close, with rootKey then deleted. A writable
// New, with SnapshotRetention -1 and with 1, is refused as section 2 says,
// naming the bucket's lowest key in byte order; it writes nothing, logs no
// "initializing new filesystem", and the bucket keeps every object, byte for
// byte, and no root pointer (section 1, rule 4; section 5).
func TestNewRefusesABucketWhoseRootPointerIsLost(t *testing.T) {
	st := eb39LostRoot(t)
	before := eb39Read(t, st, "before the writable New")
	lowest := eb39Keys(before)[0]
	for _, retention := range []int{-1, 1} {
		t.Run(fmt.Sprintf("SnapshotRetention %d", retention), func(t *testing.T) {
			h := eb39NewStore(t, st)
			logs := newBTCapture(false)
			what := fmt.Sprintf("New, writable, SnapshotRetention %d, over a bucket whose root pointer is lost", retention)
			r := eb39New(t, what, eb39Config(h, false, retention, logs.logger()))
			eb39WantNotEmpty(t, what, r, h, logs, st.Name(), st, before, lowest)
		})
	}
}

// TestNewRefusesABucketHoldingAnythingElse is ADR 0039 section 8, item 3, and
// Assumption 1: a bucket that holds only one unrelated object, only a --check
// probe under strata-check/, only a chunk, or only a file .DS_Store (section
// 3), is refused as in item 2, naming that object.
func TestNewRefusesABucketHoldingAnythingElse(t *testing.T) {
	for _, tc := range eb39OneObjects() {
		t.Run(tc.name, func(t *testing.T) {
			st := eb39PutOne(t, tc.key)
			before := eb39Read(t, st, "before the writable New")
			h := eb39NewStore(t, st)
			logs := newBTCapture(false)
			what := "New, writable, over a bucket holding " + tc.name
			r := eb39New(t, what, eb39Config(h, false, -1, logs.logger()))
			eb39WantNotEmpty(t, what, r, h, logs, st.Name(), st, before, tc.key)
		})
	}
}

// TestNewRefusesWhatACutShortFirstMountLeft is ADR 0039 section 8, item 4, and
// Assumption 8: a writable New over an empty bucket whose first PutIfMatch of
// rootKey fails with an error that is not typed, and is not applied, returns
// an error, and leaves its snapshot as the bucket's only object; a second
// writable New over the same directory, through a store that does not fail,
// is then refused as in item 2, naming that snapshot key.
func TestNewRefusesWhatACutShortFirstMountLeft(t *testing.T) {
	st := bpLocal(t)
	first := eb39NewStore(t, st)
	first.armFailSwap()
	what := "the first New, writable, over an empty bucket, whose first PutIfMatch of " + rootKey + " fails"
	r := eb39New(t, what, eb39Config(first, false, -1, quietLog()))
	if r.err == nil {
		t.Errorf("%s returned a nil error, want an error: its first commit failed (ADR 0039 section 8, item 4)", what)
	}
	if r.fs != nil {
		eb39Close(t, r.fs, what+": closing the *FS it should not have returned")
		t.Fatalf("%s returned a non-nil *FS, want nil (ADR 0039 section 8, item 4)", what)
	}
	snap := first.firstSnapshotPut()
	if snap == "" {
		t.Fatalf("%s made no Put under %q, so it left no snapshot to be named. Every call: %v", what, snapshotPrefix,
			first.records())
	}
	before := eb39Read(t, st, "after the first New")
	if keys := eb39Keys(before); len(keys) != 1 || keys[0] != snap {
		t.Fatalf("after %s the bucket holds %q, want only the snapshot it put, %q: a failed first commit leaves "+
			"a snapshot at epoch 1 and no root pointer (ADR 0039 Assumption 8)", what, keys, snap)
	}

	h := eb39NewStore(t, st)
	logs := newBTCapture(false)
	what = "the second New, writable, over the bucket the first left, through a store that does not fail"
	r = eb39New(t, what, eb39Config(h, false, -1, logs.logger()))
	eb39WantNotEmpty(t, what, r, h, logs, st.Name(), st, before, snap)
}

// TestNewNamesTheFirstListedKey is ADR 0039 section 8, item 5, section 2 and
// Assumption 6: the key named is the first the List returned, so with b.txt
// and a.txt in the bucket the text contains "a.txt"; and a key is quoted with
// strconv.QuoteToASCII, so one holding a tab appears with the escape \t and
// the text holds no raw tab.
func TestNewNamesTheFirstListedKey(t *testing.T) {
	t.Run("b.txt and a.txt", func(t *testing.T) {
		st := bpLocal(t)
		for _, k := range []string{"b.txt", "a.txt"} {
			if err := st.Put(context.Background(), k, []byte("not strata's: "+k)); err != nil {
				t.Fatalf("setup: Put(%q) directly on the bucket: %v", k, err)
			}
		}
		before := eb39Read(t, st, "before the writable New")
		h := eb39NewStore(t, st)
		logs := newBTCapture(false)
		what := "New, writable, over a bucket holding b.txt and a.txt"
		r := eb39New(t, what, eb39Config(h, false, -1, logs.logger()))
		eb39WantNotEmpty(t, what, r, h, logs, st.Name(), st, before, "a.txt")
		if r.err != nil && !strings.Contains(r.err.Error(), `"a.txt"`) {
			t.Errorf("%s: error %q, want it to contain %s (ADR 0039 section 8, item 5)", what, r.err.Error(), `"a.txt"`)
		}
	})
	t.Run("a key holding a tab", func(t *testing.T) {
		const key = "tab\there"
		st := eb39PutOne(t, key)
		before := eb39Read(t, st, "before the writable New")
		h := eb39NewStore(t, st)
		logs := newBTCapture(false)
		what := "New, writable, over a bucket holding one key with a tab"
		r := eb39New(t, what, eb39Config(h, false, -1, logs.logger()))
		eb39WantNotEmpty(t, what, r, h, logs, st.Name(), st, before, key)
		if r.err != nil {
			msg := r.err.Error()
			if want := `"tab\there"`; !strings.Contains(msg, want) {
				t.Errorf("%s: error %q, want it to contain %s, the key with the tab escaped as \\t (ADR 0039 section "+
					"8, item 5)", what, msg, want)
			}
			if strings.ContainsRune(msg, '\t') {
				t.Errorf("%s: error %q holds a raw tab, want none: the key is quoted with strconv.QuoteToASCII (ADR "+
					"0039 section 2; section 8, item 5)", what, msg)
			}
		}
	})
}

// TestNewRefusesWhenTheEmptinessListFails is ADR 0039 section 8, item 6,
// section 1 rule 3, section 2 and Assumption 4: over a store whose List
// returns an injected error, a writable New of an empty bucket returns a nil
// *FS and an error that wraps the injected one with %w, does not wrap
// ErrBucketNotEmpty and contains cfg.Store.Name(); it makes no write, and the
// bucket holds no root pointer.
func TestNewRefusesWhenTheEmptinessListFails(t *testing.T) {
	st := bpLocal(t)
	before := eb39Read(t, st, "before the writable New")
	injected := fmt.Errorf("eb39: the List fails: %w", eb39ErrInjected)
	h := eb39NewStore(t, st)
	h.armListErr(injected)
	logs := newBTCapture(false)
	what := "New, writable, over an empty bucket whose List fails"
	r := eb39New(t, what, eb39Config(h, false, -1, logs.logger()))
	calls := h.records()
	if r.fs != nil {
		eb39Close(t, r.fs, what+": closing the *FS it should not have returned")
		t.Errorf("%s returned a non-nil *FS, want nil (ADR 0039 section 1, rule 3)", what)
	}
	if r.err == nil {
		t.Errorf("%s returned a nil error, want a refusal (ADR 0039 section 1, rule 3; section 2)", what)
	} else {
		if !errors.Is(r.err, injected) {
			t.Errorf("%s = %v, want an error for which errors.Is(err, injected) holds: it wraps the List's error "+
				"with %%w (ADR 0039 section 2)", what, r.err)
		}
		if errors.Is(r.err, ErrBucketNotEmpty) {
			t.Errorf("%s = %v, want an error that does not wrap ErrBucketNotEmpty (ADR 0039 section 2)", what, r.err)
		}
		if name := st.Name(); !strings.Contains(r.err.Error(), name) {
			t.Errorf("%s: error %q, want it to contain cfg.Store.Name(), %q (ADR 0039 section 2)", what,
				r.err.Error(), name)
		}
	}
	eb39WantOneEmptinessList(t, what, calls)
	eb39WantNoWrites(t, what, calls, "a refusal makes no call of Put, Delete or PutIfMatch (ADR 0039 section 1)")
	eb39WantBucket(t, what, st, before, "a refusal changes nothing in the bucket (ADR 0039 section 1; section 8, "+
		"item 6)")
}

// TestReadOnlyNewIsUnchanged is ADR 0039 section 8, item 7, and section 1,
// rule 1: a read-only New over each bucket of items 1 to 3 returns ADR 0011
// section 2's refusal, whose text contains "no filesystem" and
// cfg.Store.Name(), and for which errors.Is(err, ErrBucketNotEmpty) does not
// hold; it makes no List and no write, and the bucket is left as it was.
func TestReadOnlyNewIsUnchanged(t *testing.T) {
	type bucket struct {
		name string
		make func(t *testing.T) *store.Local
	}
	buckets := []bucket{
		{"an empty bucket", bpLocal},
		{"a bucket whose root pointer is lost", eb39LostRoot},
	}
	for _, o := range eb39OneObjects() {
		key := o.key
		buckets = append(buckets, bucket{"a bucket holding " + o.name, func(t *testing.T) *store.Local {
			return eb39PutOne(t, key)
		}})
	}
	for _, b := range buckets {
		t.Run(b.name, func(t *testing.T) {
			st := b.make(t)
			before := eb39Read(t, st, "before the read-only New")
			h := eb39NewStore(t, st)
			what := "New, read-only, over " + b.name
			r := eb39New(t, what, eb39Config(h, true, -1, quietLog()))
			calls := h.records()
			if r.fs != nil {
				eb39Close(t, r.fs, what+": closing the *FS it should not have returned")
				t.Errorf("%s returned a non-nil *FS, want nil (ADR 0011 section 2; ADR 0039 section 1, rule 1)", what)
			}
			if r.err == nil {
				t.Errorf("%s returned a nil error, want ADR 0011 section 2's refusal (ADR 0039 section 8, item 7)", what)
			} else {
				msg := r.err.Error()
				if !strings.Contains(msg, "no filesystem") {
					t.Errorf("%s: error %q, want it to contain %q (ADR 0011 section 2; ADR 0039 section 8, item 7)",
						what, msg, "no filesystem")
				}
				if name := st.Name(); !strings.Contains(msg, name) {
					t.Errorf("%s: error %q, want it to contain cfg.Store.Name(), %q (ADR 0039 section 8, item 7)",
						what, msg, name)
				}
				if errors.Is(r.err, ErrBucketNotEmpty) {
					t.Errorf("%s = %v, want an error that does not wrap ErrBucketNotEmpty (ADR 0039 section 8, item 7)",
						what, r.err)
				}
			}
			for _, c := range calls {
				if c.op == "List" {
					t.Errorf("%s made %v, want no List: a read-only New makes no List (ADR 0039 section 1, rule 1; "+
						"Assumption 3)", what, c)
				}
			}
			eb39WantNoWrites(t, what, calls, "a read-only New writes nothing (ADR 0011 section 2)")
			eb39WantBucket(t, what, st, before, "a read-only New changes nothing (ADR 0011 section 2)")
		})
	}
}

// TestNewOfAFilesystemMakesNoList is ADR 0039 section 8, item 8, and section
// 1's table: a writable New over a bucket that holds a filesystem, a root
// pointer and the snapshot it names, makes no List before it returns.
func TestNewOfAFilesystemMakesNoList(t *testing.T) {
	st := bpLocal(t)
	eb39Seed(t, st)
	h := eb39NewStore(t, st)
	what := "New, writable, over a bucket that holds a filesystem"
	fs := eb39MustNew(t, what, eb39Config(h, false, -1, quietLog()))
	calls := h.records()
	defer eb39Close(t, fs, what+": Close")
	for _, c := range calls {
		if c.op == "List" {
			t.Errorf("%s made %v before it returned, want no List: a mount of a bucket that holds a root pointer "+
				"makes no List in New (ADR 0039 section 1; section 8, item 8)", what, c)
		}
	}
}

// TestNewThroughASymbolicLinkRoot is ADR 0039 section 8, item 9, and section 3's
// third bullet: a writable New over store.NewLocal of a symbolic link to an
// empty directory creates a filesystem; over a link to a directory holding one
// file, it is refused, naming that file's key and not ".".
func TestNewThroughASymbolicLinkRoot(t *testing.T) {
	mkLink := func(t *testing.T) (target, link string) {
		t.Helper()
		base := t.TempDir()
		target = filepath.Join(base, "target")
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatalf("setup: MkdirAll(%q): %v", target, err)
		}
		link = filepath.Join(base, "link")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("cannot make a symbolic link here, so the case cannot be set up: %v", err)
		}
		return target, link
	}

	t.Run("a link to an empty directory", func(t *testing.T) {
		target, link := mkLink(t)
		st, err := store.NewLocal(link)
		if err != nil {
			t.Fatalf("setup: store.NewLocal(%q): %v", link, err)
		}
		logs := newBTCapture(false)
		what := "New, writable, over a symbolic link to an empty directory"
		r := eb39New(t, what, eb39Config(st, false, -1, logs.logger()))
		if r.err != nil {
			t.Fatalf("%s = %v, want success: an empty directory reached through a link is empty (ADR 0039 section "+
				"3; section 8, item 9)", what, r.err)
		}
		if r.fs == nil {
			t.Fatalf("%s returned a nil *FS and a nil error", what)
		}
		defer eb39Close(t, r.fs, what+": Close")
		if recs := logs.withMessage(eb39InitMsg); len(recs) == 0 {
			t.Errorf("%s logged no record with the message %q, want one (ADR 0039 section 8, item 9)", what, eb39InitMsg)
		}
		inspect, err := store.NewLocal(target)
		if err != nil {
			t.Fatalf("store.NewLocal(%q): %v", target, err)
		}
		if _, err := inspect.Get(context.Background(), rootKey); err != nil {
			t.Errorf("%s: Get(%q) on the target directory afterwards = %v, want the root pointer (ADR 0039 section "+
				"8, item 9)", what, rootKey, err)
		}
	})

	t.Run("a link to a directory holding one file", func(t *testing.T) {
		const key = "only.txt"
		target, link := mkLink(t)
		if err := os.WriteFile(filepath.Join(target, key), []byte("not strata's"), 0o644); err != nil {
			t.Fatalf("setup: WriteFile: %v", err)
		}
		inspect, err := store.NewLocal(target)
		if err != nil {
			t.Fatalf("setup: store.NewLocal(%q): %v", target, err)
		}
		st, err := store.NewLocal(link)
		if err != nil {
			t.Fatalf("setup: store.NewLocal(%q): %v", link, err)
		}
		before := eb39Read(t, inspect, "before the writable New")
		h := eb39NewStore(t, st)
		logs := newBTCapture(false)
		what := "New, writable, over a symbolic link to a directory holding one file"
		r := eb39New(t, what, eb39Config(h, false, -1, logs.logger()))
		eb39WantNotEmpty(t, what, r, h, logs, st.Name(), inspect, before, key)
		if r.err != nil {
			if dot := strconv.QuoteToASCII("."); strings.Contains(r.err.Error(), dot) {
				t.Errorf("%s: error %q names %s, want the file's key and never \".\": List walks the directory the "+
					"link names (ADR 0039 section 3; section 8, item 9)", what, r.err.Error(), dot)
			}
		}
	})
}

// TestTwoFirstMountsOfOneEmptyBucket is ADR 0039 section 8, item 10, and
// section 4: two writable first mounts of one empty directory, each through
// its own harness.
//
// (a) B's New runs wholly after A's snapshot Put has returned and before A's
// swap is let through: B is refused with ErrBucketNotEmpty, naming A's
// snapshot key, and A's New then succeeds.
//
// (b) Both Lists have returned before either snapshot Put, and B's swap is
// held until A's New has returned: A succeeds, and B fails with an error that
// does not wrap ErrBucketNotEmpty.
//
// In both, the root pointer then names A's snapshot, and a third writable New
// mounts it.
func TestTwoFirstMountsOfOneEmptyBucket(t *testing.T) {
	type newCall = *bpCall[eb39Result]
	start := func(cfg Config) newCall {
		return bpGo(func() eb39Result {
			fs, err := New(context.Background(), cfg)
			return eb39Result{fs, err}
		})
	}
	wantEnd := func(t *testing.T, st *store.Local, a *eb39Store, where string) {
		t.Helper()
		snap := a.firstSnapshotPut()
		if snap == "" {
			t.Fatalf("%s: A made no Put under %q. Every call: %v", where, snapshotPrefix, a.records())
		}
		raw, err := st.Get(context.Background(), rootKey)
		if err != nil {
			t.Fatalf("%s: Get(%q) on the bucket = %v, want A's root pointer", where, rootKey, err)
		}
		if !strings.Contains(string(raw), snap) {
			t.Errorf("%s: the root pointer %q does not contain A's snapshot key %q: the bucket holds one root "+
				"pointer, naming A's snapshot (ADR 0039 section 4; section 8, item 10)", where, raw, snap)
		}
		third := eb39MustNew(t, where+": a third New, writable, over the bucket", eb39Config(st, false, -1, quietLog()))
		eb39Close(t, third, where+": Close of the third mount")
	}

	t.Run("(a) B runs while A's swap is held", func(t *testing.T) {
		where := "ADR 0039 section 8, item 10 (a)"
		st := bpLocal(t)
		a := eb39NewStore(t, st)
		swapA := a.armHoldSwap()
		aCall := start(eb39Config(a, false, -1, quietLog()))
		eb39WaitFor(t, a.snapPutDone, aCall, "A's snapshot Put to return")
		eb39WaitFor(t, swapA.entered, aCall, "A's PutIfMatch of "+rootKey+" to be held")
		aSnap := a.firstSnapshotPut()

		before := eb39Read(t, st, where+": before B's New")
		b := eb39NewStore(t, st)
		logs := newBTCapture(false)
		what := where + ": B's New, writable, while A's swap is held"
		r := eb39New(t, what, eb39Config(b, false, -1, logs.logger()))
		eb39WantNotEmpty(t, what, r, b, logs, st.Name(), st, before, aSnap)

		swapA.Release()
		rA := aCall.wait(t, where+": A's New, once its swap is let through")
		if rA.err != nil || rA.fs == nil {
			t.Fatalf("%s: A's New = (%v, %v), want success (ADR 0039 section 4)", where, rA.fs != nil, rA.err)
		}
		eb39Close(t, rA.fs, where+": Close of A")
		wantEnd(t, st, a, where)
	})

	t.Run("(b) both List before either snapshot Put", func(t *testing.T) {
		where := "ADR 0039 section 8, item 10 (b)"
		st := bpLocal(t)
		a := eb39NewStore(t, st)
		snapA := a.armHoldSnapPut()
		b := eb39NewStore(t, st)
		snapB := b.armHoldSnapPut()
		swapB := b.armHoldSwap()

		aCall := start(eb39Config(a, false, -1, quietLog()))
		eb39WaitFor(t, snapA.entered, aCall, "A's snapshot Put to be held")
		bCall := start(eb39Config(b, false, -1, quietLog()))
		eb39WaitFor(t, snapB.entered, bCall, "B's snapshot Put to be held")

		snapA.Release()
		snapB.Release()
		rA := aCall.wait(t, where+": A's New")
		if rA.err != nil || rA.fs == nil {
			t.Fatalf("%s: A's New = (%v, %v), want success (ADR 0039 section 4)", where, rA.fs != nil, rA.err)
		}
		eb39WaitFor(t, swapB.entered, bCall, "B's PutIfMatch of "+rootKey+" to be held")
		swapB.Release()
		rB := bCall.wait(t, where+": B's New, once its swap is let through")
		if rB.fs != nil {
			eb39Close(t, rB.fs, where+": closing the *FS B should not have returned")
			t.Errorf("%s: B's New returned a non-nil *FS, want nil: its swap loses to A's root pointer (ADR 0039 "+
				"section 4)", where)
		}
		if rB.err == nil {
			t.Errorf("%s: B's New returned a nil error, want an error (ADR 0039 section 4)", where)
		} else if errors.Is(rB.err, ErrBucketNotEmpty) {
			t.Errorf("%s: B's New = %v, want an error that does not wrap ErrBucketNotEmpty: its List found the bucket "+
				"empty (ADR 0039 section 4; section 8, item 10)", where, rB.err)
		}
		eb39Close(t, rA.fs, where+": Close of A")
		wantEnd(t, st, a, where)
	})
}
