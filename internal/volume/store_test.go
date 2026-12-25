package volume_test

// The store in memory of ADR 0067 §13, for the tests of internal/volume. It is written
// from the ADR, without the implementation. It can lose a reply, delay a write, answer
// 501, 412, 409, 404 or no ETag, and give an old version. It is a whole store.Store,
// obeys store.WithMaxBytes, and records each request in order.
//
// Test 27 of §13 is here: Delete fails every test that uses this store.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/store"
	"strata/internal/volume"
)

var (
	_ store.Store    = (*fakeStore)(nil)
	_ volume.Objects = (*fakeStore)(nil)
)

// The methods of the store, as a request names them.
const (
	verbGet         = "Get"
	verbGetRange    = "GetRange"
	verbGetWithETag = "GetWithETag"
	verbHead        = "Head"
	verbList        = "List"
	verbPut         = "Put"
	verbPutIfMatch  = "PutIfMatch"
	verbDelete      = "Delete"
)

// noLimit is the limit of a request whose context carries none.
const noLimit int64 = -1

// waitBound is how long a test waits for something that must happen.
const waitBound = 10 * time.Second

// request is one call of the store. key is the prefix of a List. etag is the one that
// PutIfMatch was given.
type request struct {
	verb  string
	key   string
	after string
	max   int
	limit int64
	body  []byte
	etag  string
	ctx   context.Context
}

// String gives the parts of a read or a listing that a test compares. Of a write it
// gives the verb, the key and the ETag.
func (r request) String() string {
	s := fmt.Sprintf("%s %q", r.verb, r.key)
	switch r.verb {
	case verbList:
		s += fmt.Sprintf(" after %q, at most %d", r.after, r.max)
	case verbPutIfMatch:
		s += fmt.Sprintf(" if %q", r.etag)
	}
	if r.limit != noLimit {
		s += fmt.Sprintf(", limit %d", r.limit)
	}
	return s
}

// version is one state of an object. A removed object has a version that is gone.
type version struct {
	body []byte
	etag string
	gone bool
}

// landing says when a write takes effect.
type landing int

const (
	landsNow landing = iota
	landsNever
	landsLater
)

// writeScript is what the store does with the next Put or PutIfMatch. The zero value is
// a write as usual. If err is not nil, it is the reply, whatever the landing is. A
// PutIfMatch that lands is judged by its ETag at that moment.
type writeScript struct {
	landing landing
	err     error
	noETag  bool
}

var (
	errReplyLost = errors.New("the fake store sent no reply")
	errFailed    = errors.New("the fake store answers 500")
	err404       = fmt.Errorf("the fake store answers 404: %w", store.ErrNotFound)
	err409       = fmt.Errorf("the fake store answers 409: %w", store.ErrPrecondition)
	err412       = fmt.Errorf("the fake store answers 412: %w", store.ErrPrecondition)
	err501       = fmt.Errorf("the fake store answers 501: %w", store.ErrUnsupported)
)

// The scripts of a write that the tests of ADR 0067 §13 need.
var (
	writeStored    = writeScript{}
	writeLost      = writeScript{err: errReplyLost}
	writeFailed    = writeScript{landing: landsNever, err: errFailed}
	writeHeldBack  = writeScript{landing: landsLater, err: errReplyLost}
	write404       = writeScript{landing: landsNever, err: err404}
	write409       = writeScript{landing: landsNever, err: err409}
	write412       = writeScript{landing: landsNever, err: err412}
	write501       = writeScript{landing: landsNever, err: err501}
	write501Stored = writeScript{err: err501}
	writeNoETag    = writeScript{noETag: true}
)

// readScript is what the store does with the next read or listing. The zero value is a
// read as usual. back gives the version that is so many before the last one, with the
// ETag of that version.
type readScript struct {
	err    error
	back   int
	noETag bool
}

// heldWrite is a write that has not landed.
type heldWrite struct {
	r           request
	conditional bool
}

// gate holds one request until the test lets it go, or until its context ends.
type gate struct {
	arrived, open chan struct{}
	once          sync.Once
}

// release lets the request go. A second call does nothing.
func (g *gate) release() {
	g.once.Do(func() { close(g.open) })
}

// wait returns when the request has arrived.
func (g *gate) wait(t testing.TB) {
	t.Helper()
	select {
	case <-g.arrived:
	case <-time.After(waitBound):
		t.Fatalf("no request arrived at the fake store in %v", waitBound)
	}
}

// hook runs before or after a request, outside the lock of the store. n is 0 for the
// first request after begin.
type hook func(n int, r request)

// fakeStore is the store. Its zero value is not ready: use newFakeStore.
type fakeStore struct {
	t testing.TB

	mu       sync.Mutex
	name     string
	objects  map[string][]version
	etags    int
	requests []request
	writes   []writeScript
	reads    []readScript
	held     []heldWrite
	gate     *gate

	before, after hook

	// noBucket makes every request answer store.ErrNotFound. putAllowed says that Put
	// does not fail the test.
	noBucket, putAllowed bool

	// putUnder permits Put for the keys with this prefix, unless it is empty.
	putUnder string

	// heldStays says that a write may still be held back when the test ends.
	heldStays bool
}

// newFakeStore returns an empty store. When the test ends, each script that no request
// used and each write that did not land is a failure.
func newFakeStore(t testing.TB, name string) *fakeStore {
	s := &fakeStore{t: t, name: name, objects: make(map[string][]version)}
	t.Cleanup(func() {
		for _, what := range s.leftovers() {
			t.Errorf("at the end of the test, the fake store has %s", what)
		}
	})
	return s
}

// leftovers says what the test scripted and did not use.
func (s *fakeStore) leftovers() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var left []string
	if n := len(s.reads); n > 0 {
		left = append(left, fmt.Sprintf("%d scripted reads that no request used", n))
	}
	if n := len(s.writes); n > 0 {
		left = append(left, fmt.Sprintf("%d scripted writes that no request used", n))
	}
	if n := len(s.held); n > 0 && !s.heldStays {
		left = append(left, fmt.Sprintf("%d writes held back that did not land", n))
	}
	return left
}

// leaveHeld says that the writes that are held back need not land in this test.
func (s *fakeStore) leaveHeld() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heldStays = true
}

// Name is the name that the test gave.
func (s *fakeStore) Name() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.name
}

func (s *fakeStore) setName(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.name = name
}

// begin forgets the requests so far.
func (s *fakeStore) begin() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = nil
}

// recorded gives the requests since begin.
func (s *fakeStore) recorded() []request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// set stores body without a request, and returns its ETag.
func (s *fakeStore) set(key string, body []byte) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.add(key, body)
}

// remove takes an object away without a request.
func (s *fakeStore) remove(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = append(s.objects[key], version{gone: true})
}

// object gives what a read without a script would give, and no request is recorded.
func (s *fakeStore) object(key string) (body []byte, etag string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.current(key)
	if v == nil {
		return nil, "", false
	}
	return bytes.Clone(v.body), v.etag, true
}

// vanish makes the store one whose bucket does not exist.
func (s *fakeStore) vanish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noBucket = true
}

// allowPut permits Put.
func (s *fakeStore) allowPut() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.putAllowed = true
}

// allowPutUnder permits Put for the keys with this prefix. For every other key, Put still
// fails the test.
func (s *fakeStore) allowPutUnder(prefix string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.putUnder = prefix
}

// scriptWrites adds scripts for the next writes, one for each.
func (s *fakeStore) scriptWrites(scripts ...writeScript) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes = append(s.writes, scripts...)
}

// scriptRead adds the script of a read or listing, after those that are scripted already.
// So many others come between, and they are as usual.
func (s *fakeStore) scriptRead(others int, script readScript) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads = append(s.reads, make([]readScript, others)...)
	s.reads = append(s.reads, script)
}

// hooks sets what runs before and after each request. Each can be nil.
func (s *fakeStore) hooks(before, after hook) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.before, s.after = before, after
}

// holdNext holds the next request. The end of the test lets it go too.
func (s *fakeStore) holdNext() *gate {
	g := &gate{arrived: make(chan struct{}), open: make(chan struct{})}
	s.t.Cleanup(g.release)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gate = g
	return g
}

// land makes the oldest write that is held back take effect. The error says that its
// condition does not hold any more, and then nothing was stored.
func (s *fakeStore) land() (string, error) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.held) == 0 {
		s.t.Error("this test lands a write, and the fake store holds none back")
		return "", errFailed
	}
	w := s.held[0]
	s.held = s.held[1:]
	return s.keep(w.r, w.conditional)
}

// current is the last version of an object, or nil if there is none. The caller holds
// the lock, here and in add, keep and nextRead.
func (s *fakeStore) current(key string) *version {
	versions := s.objects[key]
	if len(versions) == 0 || versions[len(versions)-1].gone {
		return nil
	}
	return &versions[len(versions)-1]
}

func (s *fakeStore) add(key string, body []byte) string {
	s.etags++
	v := version{body: bytes.Clone(body), etag: fmt.Sprintf("etag-%d", s.etags)}
	s.objects[key] = append(s.objects[key], v)
	return v.etag
}

// keep stores the body of a write, if its condition holds. An empty ETag asks that no
// object is there (ADR 0020).
func (s *fakeStore) keep(r request, conditional bool) (string, error) {
	if conditional {
		now := s.current(r.key)
		switch {
		case now == nil && r.etag != "":
			return "", err404
		case now != nil && now.etag != r.etag:
			return "", err412
		}
	}
	return s.add(r.key, r.body), nil
}

func (s *fakeStore) nextRead() readScript {
	if len(s.reads) == 0 {
		return readScript{}
	}
	script := s.reads[0]
	s.reads = s.reads[1:]
	return script
}

func notFound(key string) error {
	return fmt.Errorf("the fake store has no %q: %w", key, store.ErrNotFound)
}

// enter records the request, holds it at the gate, and runs the hook. It returns the
// number of the request, and the error of the context if that has ended.
func (s *fakeStore) enter(ctx context.Context, r *request) (int, error) {
	r.ctx = ctx
	r.limit = noLimit
	if limit, ok := store.MaxBytes(ctx); ok {
		r.limit = limit
	}
	s.mu.Lock()
	n := len(s.requests)
	s.requests = append(s.requests, *r)
	g, before := s.gate, s.before
	s.gate = nil
	s.mu.Unlock()

	if g != nil {
		close(g.arrived)
		select {
		case <-g.open:
		case <-ctx.Done():
		}
	}
	if before != nil {
		before(n, *r)
	}
	return n, ctx.Err()
}

func (s *fakeStore) leave(n int, r request) {
	s.mu.Lock()
	after := s.after
	s.mu.Unlock()
	if after != nil {
		after(n, r)
	}
}

func (s *fakeStore) read(ctx context.Context, r request) (version, error) {
	n, err := s.enter(ctx, &r)
	var v version
	if err == nil {
		v, err = s.look(r)
	}
	s.leave(n, r)
	return v, err
}

// look answers a read of one object.
func (s *fakeStore) look(r request) (version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	script := s.nextRead()
	if script.err != nil {
		return version{}, script.err
	}
	versions := s.objects[r.key]
	at := len(versions) - 1 - script.back
	if s.noBucket || at < 0 || versions[at].gone {
		return version{}, notFound(r.key)
	}
	v := versions[at]
	whole := r.verb == verbGet || r.verb == verbGetWithETag
	if size := int64(len(v.body)); whole && r.limit != noLimit && size > r.limit {
		return version{}, fmt.Errorf("the fake store refuses %q: %w", r.key, &store.TooLargeError{Size: size, Max: r.limit})
	}
	v.body = bytes.Clone(v.body)
	if script.noETag {
		v.etag = ""
	}
	return v, nil
}

func (s *fakeStore) Get(ctx context.Context, key string) ([]byte, error) {
	v, err := s.read(ctx, request{verb: verbGet, key: key})
	return v.body, err
}

func (s *fakeStore) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	v, err := s.read(ctx, request{verb: verbGetWithETag, key: key})
	return v.body, v.etag, err
}

func (s *fakeStore) GetRange(ctx context.Context, key string, off int64, n int64) ([]byte, error) {
	v, err := s.read(ctx, request{verb: verbGetRange, key: key})
	if err != nil {
		return nil, err
	}
	size := int64(len(v.body))
	from := min(max(off, 0), size)
	return v.body[from : from+min(max(n, 0), size-from)], nil
}

func (s *fakeStore) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	v, err := s.read(ctx, request{verb: verbHead, key: key})
	if err != nil {
		return store.ObjectInfo{}, err
	}
	return store.ObjectInfo{Key: key, Size: int64(len(v.body)), ETag: v.etag}, nil
}

func (s *fakeStore) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	r := request{verb: verbList, key: prefix, after: after, max: max}
	n, err := s.enter(ctx, &r)
	var infos []store.ObjectInfo
	if err == nil {
		infos, err = s.list(r)
	}
	s.leave(n, r)
	return infos, err
}

// list answers a listing, in the order of the keys. A max of 0 or less is no bound.
func (s *fakeStore) list(r request) ([]store.ObjectInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if script := s.nextRead(); script.err != nil {
		return nil, script.err
	}
	if s.noBucket {
		return nil, notFound(r.key)
	}
	var keys []string
	for key := range s.objects {
		if strings.HasPrefix(key, r.key) && key > r.after && s.current(key) != nil {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	if r.max > 0 && len(keys) > r.max {
		keys = keys[:r.max]
	}
	var infos []store.ObjectInfo
	for _, key := range keys {
		v := s.current(key)
		infos = append(infos, store.ObjectInfo{Key: key, Size: int64(len(v.body)), ETag: v.etag})
	}
	return infos, nil
}

func (s *fakeStore) Put(ctx context.Context, key string, data []byte) error {
	s.mu.Lock()
	allowed := s.putAllowed || s.putUnder != "" && strings.HasPrefix(key, s.putUnder)
	s.mu.Unlock()
	if !allowed {
		s.t.Errorf("the store was asked to put %q unconditionally, want no such request here (ADR 0067 §7, §8)", key)
	}
	_, err := s.write(ctx, request{verb: verbPut, key: key, body: bytes.Clone(data)}, false)
	return err
}

func (s *fakeStore) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	return s.write(ctx, request{verb: verbPutIfMatch, key: key, body: bytes.Clone(data), etag: etag}, true)
}

func (s *fakeStore) write(ctx context.Context, r request, conditional bool) (string, error) {
	n, err := s.enter(ctx, &r)
	var etag string
	if err == nil {
		etag, err = s.perform(r, conditional)
	}
	s.leave(n, r)
	return etag, err
}

// perform does what the script of a write says.
func (s *fakeStore) perform(r request, conditional bool) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.noBucket {
		return "", notFound(r.key)
	}
	script := writeStored
	if len(s.writes) > 0 {
		script = s.writes[0]
		s.writes = s.writes[1:]
	}
	var etag string
	var err error
	switch script.landing {
	case landsNow:
		etag, err = s.keep(r, conditional)
	case landsLater:
		s.held = append(s.held, heldWrite{r, conditional})
	}
	switch {
	case script.err != nil:
		return "", script.err
	case err != nil:
		return "", err
	case script.noETag:
		return "", nil
	}
	return etag, nil
}

// Delete fails the test: strata deletes nothing (ADR 0067 §13, test 27).
func (s *fakeStore) Delete(ctx context.Context, key string) error {
	r := request{verb: verbDelete, key: key}
	n, _ := s.enter(ctx, &r)
	s.leave(n, r)
	s.t.Errorf("the store was asked to delete %q, want no Delete at all (ADR 0067 §12, §13 test 27)", key)
	return errors.New("the fake store deletes nothing")
}

// TestFakeStoreReportsLeftovers checks the fake itself: scripts are used in their order,
// and what stays is reported.
func TestFakeStoreReportsLeftovers(t *testing.T) {
	ctx := context.Background()
	s := &fakeStore{t: t, objects: make(map[string][]version)}
	want := func(what string, n int) {
		t.Helper()
		if left := s.leftovers(); len(left) != n {
			t.Errorf("%s: the fake store reports %q, want %d reports", what, left, n)
		}
	}
	want("nothing is scripted", 0)
	s.scriptRead(0, readScript{err: errFailed})
	s.scriptRead(1, readScript{err: errReplyLost})
	s.scriptWrites(writeHeldBack)
	want("reads and a write are scripted", 2)
	for i, expected := range []error{errFailed, store.ErrNotFound, errReplyLost} {
		if _, err := s.Get(ctx, "a"); !errors.Is(err, expected) {
			t.Errorf("read %d of the fake store = %v, want %v", i, err, expected)
		}
	}
	want("only the write is left", 1)
	if _, err := s.PutIfMatch(ctx, "a", nil, ""); err != errReplyLost {
		t.Errorf("a write that is held back = %v, want %v", err, errReplyLost)
	}
	want("the write is held back", 1)
	s.leaveHeld()
	want("the write stays held back", 0)
}
