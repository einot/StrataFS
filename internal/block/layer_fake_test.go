package block

// The fakes and the helpers of the clean-room tests of the Layer. They are written from
// ADR 0063 §2, §4, §8, §10, §15, §20 and §21 and ADR 0062 §12 and §13, without reading the
// code.
//
// This file has no test. layer_test.go, layer_flight_test.go, layer_store_test.go,
// layer_join_test.go and layer_stats_test.go list the properties of ADR 0063 §15 that they
// cover.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/seal"
	"strata/internal/store"
)

const (
	// layerTestMaxChunk is the smallest max-chunk that a configuration object may have.
	layerTestMaxChunk = 4096
	// layerTestMetaLimit is the limit of a plaintext of every kind but data.
	layerTestMetaLimit = 65536
	// layerTestVersion is the length of the block version, the first byte of each body (ADR
	// 0073 §3).
	layerTestVersion = 1
	// layerTestTag is what an encrypted body has beside its block version and its plaintext.
	layerTestTag = 16
)

// The methods of the two fakes, as the list of calls names them.
const (
	layerTestGet     = "Get"
	layerTestHead    = "Head"
	layerTestPut     = "Put"
	layerTestTierGet = "Tier.Get"
	layerTestTierPut = "Tier.Put"
	layerTestDrop    = "Tier.Drop"
)

// The messages of ADR 0063 §10.
const (
	layerTestMsgDamaged  = "block failed verification"
	layerTestMsgMissing  = "block missing"
	layerTestMsgRepaired = "block repaired"
	layerTestMsgOverflow = "too many damaged blocks to remember"
	layerTestMsgBadTier  = "local cache entry failed verification"
	layerTestMsgPanicked = "block fetch panicked"
)

// layerTestKey returns the key K of ADR 0062 §14: the bytes 0 to 31.
func layerTestKey(t *testing.T) *seal.Key {
	t.Helper()
	b := make([]byte, 32)
	for i := range b {
		b[i] = byte(i)
	}
	key, err := seal.NewKey(b)
	if err != nil {
		t.Fatalf("ADR 0062 §13: NewKey gives the error %v", err)
	}
	return key
}

func layerTestUnlockPlain(t *testing.T, object []byte) seal.Sealer {
	t.Helper()
	s, err := seal.UnlockPlain(object)
	if err != nil {
		t.Fatalf("ADR 0062 §13: UnlockPlain gives the error %v", err)
	}
	return s
}

func layerTestUnlockKeyed(t *testing.T, object []byte) seal.Sealer {
	t.Helper()
	s, err := seal.UnlockKeyed(object, layerTestKey(t))
	if err != nil {
		t.Fatalf("ADR 0062 §13: UnlockKeyed gives the error %v", err)
	}
	return s
}

func layerTestPlainSealer(t *testing.T) seal.Sealer {
	t.Helper()
	object, err := seal.NewPlainConfig(layerTestMaxChunk, seal.CompressionNone)
	if err != nil {
		t.Fatalf("ADR 0062 §13: NewPlainConfig gives the error %v", err)
	}
	return layerTestUnlockPlain(t, object)
}

func layerTestKeyedSealer(t *testing.T) seal.Sealer {
	t.Helper()
	object, err := seal.NewKeyedConfig(layerTestMaxChunk, seal.CompressionNone, layerTestKey(t))
	if err != nil {
		t.Fatalf("ADR 0062 §13: NewKeyedConfig gives the error %v", err)
	}
	return layerTestUnlockKeyed(t, object)
}

// layerTestEach runs f with a plain and with an encrypted sealer.
func layerTestEach(t *testing.T, f func(t *testing.T, s seal.Sealer)) {
	t.Helper()
	t.Run("plain", func(t *testing.T) { f(t, layerTestPlainSealer(t)) })
	t.Run("encrypted", func(t *testing.T) { f(t, layerTestKeyedSealer(t)) })
}

// layerTestSealer is a real sealer of which a test can change Name, Seal or Open. A test
// changes a field only while no call runs.
type layerTestSealer struct {
	seal.Sealer

	name func(k seal.Kind, plaintext []byte) (seal.Name, error)
	seal func(k seal.Kind, plaintext []byte, want seal.Name) ([]byte, error)
	open func(k seal.Kind, name seal.Name, body []byte) ([]byte, error)
}

func (s *layerTestSealer) Seal(k seal.Kind, plaintext []byte, want seal.Name) ([]byte, error) {
	if s.seal != nil {
		return s.seal(k, plaintext, want)
	}
	return s.Sealer.Seal(k, plaintext, want)
}

func (s *layerTestSealer) Name(k seal.Kind, plaintext []byte) (seal.Name, error) {
	if s.name != nil {
		return s.name(k, plaintext)
	}
	return s.Sealer.Name(k, plaintext)
}

func (s *layerTestSealer) Open(k seal.Kind, name seal.Name, body []byte) ([]byte, error) {
	if s.open != nil {
		return s.open(k, name, body)
	}
	return s.Sealer.Open(k, name, body)
}

// layerTestLimit is the longest plaintext of kind k, with a max-chunk of 4096.
func layerTestLimit(k seal.Kind) int {
	if k == seal.KindData {
		return layerTestMaxChunk
	}
	return layerTestMetaLimit
}

// layerTestMaxBody is the longest body of kind k in the filesystem of s, with a max-chunk
// of 4096.
func layerTestMaxBody(s seal.Sealer, k seal.Kind) int64 {
	limit := int64(layerTestLimit(k)) + layerTestVersion
	if s.Config().Encrypted {
		limit += layerTestTag
	}
	return limit
}

// layerTestOver is how many bytes a body can have beside its plaintext. They are no room for
// a longer plaintext.
func layerTestOver(s seal.Sealer) int {
	if s.Config().Encrypted {
		return layerTestVersion + layerTestTag
	}
	return layerTestVersion
}

// layerTestBlock is a block that a sealer made.
type layerTestBlock struct {
	ref   Ref
	plain []byte
	body  []byte
}

// layerTestSeal seals plain as kind k.
func layerTestSeal(t *testing.T, s seal.Sealer, k seal.Kind, plain []byte) layerTestBlock {
	t.Helper()
	name, err := s.Name(k, plain)
	if err != nil {
		t.Fatalf("ADR 0062 §13: Name of %d bytes as %v gives the error %v", len(plain), k, err)
	}
	body, err := s.Seal(k, plain, name)
	if err != nil {
		t.Fatalf("ADR 0062 §13: Seal of %d bytes as %v gives the error %v", len(plain), k, err)
	}
	return layerTestBlock{ref: Ref{Kind: k, Name: name}, plain: plain, body: body}
}

// layerTestMake returns block number i of kind k, with n bytes of plaintext.
func layerTestMake(t *testing.T, s seal.Sealer, k seal.Kind, i, n int) layerTestBlock {
	t.Helper()
	return layerTestSeal(t, s, k, plaintext(testRef(k, i), n))
}

// layerTestMakeAll returns count blocks of kind k, with n bytes of plaintext each.
func layerTestMakeAll(t *testing.T, s seal.Sealer, k seal.Kind, count, n int) []layerTestBlock {
	t.Helper()
	blocks := make([]layerTestBlock, count)
	for i := range blocks {
		blocks[i] = layerTestMake(t, s, k, i+1, n)
	}
	return blocks
}

// layerTestFlip returns a copy of b in which byte i is another one. A change of byte 0 gives the
// other known block version: 1 in a plain filesystem, and 0 in an encrypted one. The filesystem
// cannot hold it, so that is damage too, in both modes (ADR 0073 §5).
func layerTestFlip(b []byte, i int) []byte {
	c := bytes.Clone(b)
	c[i] ^= 0x01
	return c
}

// layerTestNewer returns a copy of a body that a real sealer calls newer: it has block version 4,
// and its last byte is another one too (ADR 0073 §5).
func layerTestNewer(b []byte) []byte {
	c := layerTestFlip(b, len(b)-1)
	c[0] = 4
	return c
}

// layerTestLonger returns a copy of b with one byte more.
func layerTestLonger(b []byte) []byte {
	c := make([]byte, len(b)+1)
	copy(c, b)
	return c
}

// layerTestOverwrite changes every byte of b, those between its length and its capacity
// included.
func layerTestOverwrite(b []byte) {
	b = b[:cap(b)]
	for i := range b {
		b[i] ^= 0xff
	}
}

// layerTestCall is one call of a fake.
type layerTestCall struct {
	method string
	key    string
	ref    Ref // of the tier's methods only
	ctx    context.Context

	// limit is store.MaxBytes of the ctx, or the max that Tier.Get got.
	limit   int64
	limited bool

	// body is the slice that Get returned, or that Put or Tier.Put was given.
	body []byte

	// ok says that Get, Head or Put returned a nil error, or that Tier.Get returned true.
	ok bool
}

// layerTestCalls is the one list of the calls of both fakes, in order.
type layerTestCalls struct {
	mu   sync.Mutex
	list []*layerTestCall
}

func (c *layerTestCalls) add(call *layerTestCall) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.list = append(c.list, call)
}

// returned notes that call succeeded, and its body.
func (c *layerTestCalls) returned(call *layerTestCall, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	call.body, call.ok = body, true
}

func (c *layerTestCalls) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.list)
}

// since returns the calls from number first on.
func (c *layerTestCalls) since(first int) []layerTestCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	var calls []layerTestCall
	for _, call := range c.list[first:] {
		calls = append(calls, *call)
	}
	return calls
}

// layerTestGate holds each call that waits for it, until the test opens it.
type layerTestGate struct {
	ignoresCtx bool // set before the first call

	entered chan context.Context
	opened  chan struct{}
	once    sync.Once
}

func (g *layerTestGate) open() {
	g.once.Do(func() { close(g.opened) })
}

func (g *layerTestGate) wait(ctx context.Context) error {
	select {
	case g.entered <- ctx:
	default:
	}
	if g.ignoresCtx {
		<-g.opened
		return nil
	}
	select {
	case <-g.opened:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// hold waits for the gate in a call that has no ctx.
func (g *layerTestGate) hold() {
	select {
	case g.entered <- context.Background():
	default:
	}
	<-g.opened
}

// layerTestReply is what a fake answers for one key. The zero value is an empty body.
type layerTestReply struct {
	body  []byte
	spare bool // the body has spare capacity

	gate *layerTestGate // nil holds nothing
	end  func()         // called after the gate, if it is not nil

	err     error // of the store: returned instead of the body
	ctxErr  bool  // of the store: it returns the error of its ctx
	noLimit bool  // of the store: it ignores store.WithMaxBytes

	miss bool // of the tier: it has no body
}

// copied returns the body in a new array.
func (r layerTestReply) copied() []byte {
	if r.spare {
		return spareCopy(r.body)
	}
	b := make([]byte, len(r.body))
	copy(b, r.body)
	return b
}

// layerTestAnswer is what the fake store answers to each HEAD, or to each PUT, of one key. The
// zero value is a success: HEAD answers from the stored body, and PUT stores a copy of the body.
type layerTestAnswer struct {
	gate *layerTestGate // nil holds nothing
	end  func()         // called after the gate, if it is not nil

	err    error // returned
	ctxErr bool  // it returns the error of its ctx, wrapped

	longer int64 // of HEAD: added to the length of the stored body
	stores bool  // of PUT: it stores the body although it returns an error
}

// finish waits for the gate, calls end, and returns the error of the answer. An error of the
// ctx is wrapped, as a real store may do. So a test sees whether Store returns ctx.Err() itself.
func (a layerTestAnswer) finish(ctx context.Context) error {
	if a.gate != nil {
		if err := a.gate.wait(ctx); err != nil {
			return fmt.Errorf("the request of the fake store was cut: %w", err)
		}
	}
	if a.end != nil {
		a.end()
	}
	if err := ctx.Err(); err != nil && a.ctxErr {
		return fmt.Errorf("the request of the fake store was cut: %w", err)
	}
	return a.err
}

// layerTestStore is the fake of Objects. A key without a reply has no object.
type layerTestStore struct {
	t         *testing.T
	calls     *layerTestCalls
	yields    int // if above 0, Get gives way up to so many times. Set before the first call
	putYields int // the same for Put

	mu                    sync.Mutex
	replies               map[string]layerTestReply
	heads, puts           map[string]layerTestAnswer
	running, most         int // of Get
	putRunning, putAtMost int
}

// setHead sets the answer to each HEAD of the object of r.
func (s *layerTestStore) setHead(r Ref, answer layerTestAnswer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.heads == nil {
		s.heads = make(map[string]layerTestAnswer)
	}
	s.heads[r.Key()] = answer
}

// setPut sets the answer to each PUT of the object of r.
func (s *layerTestStore) setPut(r Ref, answer layerTestAnswer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.puts == nil {
		s.puts = make(map[string]layerTestAnswer)
	}
	s.puts[r.Key()] = answer
}

func (s *layerTestStore) set(key string, reply layerTestReply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replies[key] = reply
}

// serve stores the good body of b.
func (s *layerTestStore) serve(blocks ...layerTestBlock) {
	for _, b := range blocks {
		s.set(b.ref.Key(), layerTestReply{body: b.body})
	}
}

// atOnce returns how many Gets run, and how many ran at once at most.
func (s *layerTestStore) atOnce() (running, most int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running, s.most
}

func (s *layerTestStore) enter(key string) (layerTestReply, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running++
	s.most = max(s.most, s.running)
	reply, ok := s.replies[key]
	return reply, ok
}

func (s *layerTestStore) leave() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running--
}

func (s *layerTestStore) Get(ctx context.Context, key string) ([]byte, error) {
	limit, limited := store.MaxBytes(ctx)
	call := &layerTestCall{method: layerTestGet, key: key, ctx: ctx, limit: limit, limited: limited}
	s.calls.add(call)
	reply, ok := s.enter(key)
	defer s.leave()

	if s.yields > 0 {
		for range rand.Intn(s.yields) {
			runtime.Gosched()
		}
		if err := ctx.Err(); err != nil && rand.Intn(2) == 0 {
			return nil, err
		}
	}
	if reply.gate != nil {
		if err := reply.gate.wait(ctx); err != nil {
			return nil, err
		}
	}
	if reply.end != nil {
		reply.end()
	}
	switch {
	case !ok:
		return nil, layerTestNotFound()
	case reply.ctxErr:
		return nil, ctx.Err()
	case reply.err != nil:
		return nil, reply.err
	case limited && !reply.noLimit && int64(len(reply.body)) > limit:
		return nil, fmt.Errorf("the fake store refuses: %w", &store.TooLargeError{Size: int64(len(reply.body)), Max: limit})
	}
	body := reply.copied()
	s.calls.returned(call, body)
	return body, nil
}

// object returns the reply of key, and the answer to a HEAD of it.
func (s *layerTestStore) object(key string) (reply layerTestReply, ok bool, answer layerTestAnswer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reply, ok = s.replies[key]
	return reply, ok, s.heads[key]
}

// Head answers from the object as it is after the gate. An error of the answer comes with the
// size of the object, so that a caller which looks at the size alone is found.
func (s *layerTestStore) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	call := &layerTestCall{method: layerTestHead, key: key, ctx: ctx}
	s.calls.add(call)
	_, _, answer := s.object(key)
	err := answer.finish(ctx)
	reply, ok, _ := s.object(key)
	info := store.ObjectInfo{Key: key, Size: int64(len(reply.body)) + answer.longer}
	switch {
	case err != nil:
		return info, err
	case !ok:
		return store.ObjectInfo{}, layerTestNotFound()
	case reply.err != nil:
		return store.ObjectInfo{}, reply.err
	}
	s.calls.returned(call, nil)
	return info, nil
}

func (s *layerTestStore) enterPut(key string) layerTestAnswer {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.putRunning++
	s.putAtMost = max(s.putAtMost, s.putRunning)
	return s.puts[key]
}

func (s *layerTestStore) leavePut() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.putRunning--
}

// putsAtOnce returns how many Puts run, and how many ran at once at most.
func (s *layerTestStore) putsAtOnce() (running, most int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.putRunning, s.putAtMost
}

func (s *layerTestStore) Put(ctx context.Context, key string, data []byte) error {
	call := &layerTestCall{method: layerTestPut, key: key, ctx: ctx, body: data}
	s.calls.add(call)
	answer := s.enterPut(key)
	defer s.leavePut()

	if s.putYields > 0 {
		for range rand.Intn(s.putYields) {
			runtime.Gosched()
		}
	}
	err := answer.finish(ctx)
	if err == nil || answer.stores {
		s.set(key, layerTestReply{body: bytes.Clone(data)})
	}
	if err != nil {
		return err
	}
	s.calls.returned(call, data)
	return nil
}

// layerTestReader is a store.Reader over the fake store, for ReadOnly. The reader of a mount can
// be a whole store. So this one has Put and Delete too, and each of them fails the test.
type layerTestReader struct{ objects *layerTestStore }

var _ Objects = layerTestReader{}

func (r layerTestReader) Put(_ context.Context, key string, _ []byte) error {
	r.objects.t.Errorf("ADR 0063 §2, §15 property 40: ReadOnly asks the reader nothing for a PUT, but it was asked to put %s", key)
	return errors.New("no Put in these tests")
}

func (r layerTestReader) Delete(_ context.Context, key string) error {
	r.objects.t.Errorf("ADR 0063 §2, §15 property 40: the layer deletes nothing, but the reader was asked to delete %s", key)
	return errors.New("no Delete in these tests")
}

func (r layerTestReader) Get(ctx context.Context, key string) ([]byte, error) {
	return r.objects.Get(ctx, key)
}

func (r layerTestReader) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	return r.objects.Head(ctx, key)
}

func (r layerTestReader) List(_ context.Context, prefix, _ string, _ int) ([]store.ObjectInfo, error) {
	r.objects.t.Errorf("ADR 0063 §2: Objects has no List, but the reader was asked to list %q", prefix)
	return nil, errors.New("no List in these tests")
}

// layerTestNotFound is the error of a store that has no object under a key.
func layerTestNotFound() error {
	return fmt.Errorf("the fake store has nothing: %w", store.ErrNotFound)
}

// layerTestTier is the fake of Tier. It returns a body that is longer than max as it is.
type layerTestTier struct {
	calls *layerTestCalls
	keeps bool // Put adds an entry. Set before the first call

	mu      sync.Mutex
	entries map[Ref]layerTestReply
	offers  map[Ref]layerTestOffer
}

// layerTestOffer is what each Tier.Put of one Ref does before it returns.
type layerTestOffer struct {
	gate *layerTestGate // nil holds nothing
	end  func()         // called after the gate, if it is not nil
}

func (c *layerTestTier) setOffer(r Ref, offer layerTestOffer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.offers == nil {
		c.offers = make(map[Ref]layerTestOffer)
	}
	c.offers[r] = offer
}

func (c *layerTestTier) offer(r Ref) layerTestOffer {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.offers[r]
}

func (c *layerTestTier) set(r Ref, reply layerTestReply) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[r] = reply
}

func (c *layerTestTier) remove(r Ref) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, r)
}

func (c *layerTestTier) entry(r Ref) (layerTestReply, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	reply, ok := c.entries[r]
	return reply, ok
}

func (c *layerTestTier) Get(ctx context.Context, r Ref, maxBytes int64) ([]byte, bool) {
	call := &layerTestCall{method: layerTestTierGet, key: r.Key(), ref: r, ctx: ctx, limit: maxBytes, limited: true}
	c.calls.add(call)
	reply, ok := c.entry(r)
	if reply.gate != nil {
		if err := reply.gate.wait(ctx); err != nil {
			return nil, false
		}
	}
	if reply.end != nil {
		reply.end()
	}
	if !ok || reply.miss {
		return nil, false
	}
	body := reply.copied()
	c.calls.returned(call, body)
	return body, true
}

func (c *layerTestTier) Put(r Ref, body []byte) {
	c.calls.add(&layerTestCall{method: layerTestTierPut, key: r.Key(), ref: r, body: body})
	if c.keeps {
		c.set(r, layerTestReply{body: body})
	}
	offer := c.offer(r)
	if offer.gate != nil {
		offer.gate.hold()
	}
	if offer.end != nil {
		offer.end()
	}
}

func (c *layerTestTier) Drop(r Ref) {
	c.calls.add(&layerTestCall{method: layerTestDrop, key: r.Key(), ref: r})
	c.remove(r)
}

// layerTestFetch is one call of Fetch. Its results may be read once done is closed.
type layerTestFetch struct {
	done chan struct{}
	data []byte
	err  error
}

// layerTestUpload is one call of Store. Its results may be read once done is closed.
type layerTestUpload struct {
	done     chan struct{}
	err      error
	returned bool // it returned, so it neither panicked nor called runtime.Goexit
	panicked any  // the value of its panic. nil if it returned or called runtime.Goexit
}

// layerTestSlot is one call of acquire. Its results may be read once done is closed.
type layerTestSlot struct {
	done    chan struct{}
	release func()
	err     error
}

// layerTest is a Layer over the two fakes, with everything that must end when the test does.
type layerTest struct {
	t     *testing.T
	l     *Layer
	s     seal.Sealer
	calls *layerTestCalls
	store *layerTestStore
	tier  *layerTestTier // in use only if the options name it
	log   *schedTestLog
	ctx   context.Context

	// panics says that the test expects a record of a panic.
	panics bool

	pending  sync.WaitGroup
	mu       sync.Mutex
	gates    []*layerTestGate
	releases []func()
}

// layerTestNew returns a Layer with a cache of 1 MiB, no tier and the defaults, or as change
// makes it. Its cleanup ends every call, opens every gate and closes the layer.
func layerTestNew(t *testing.T, s seal.Sealer, change func(h *layerTest, o *Options)) *layerTest {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	calls := &layerTestCalls{}
	h := &layerTest{t: t, s: s, calls: calls, ctx: ctx, log: &schedTestLog{}}
	h.store = &layerTestStore{t: t, calls: calls, replies: make(map[string]layerTestReply)}
	h.tier = &layerTestTier{calls: calls, entries: make(map[Ref]layerTestReply)}
	o := Options{Objects: h.store, Sealer: s, Log: slog.New(&schedTestHandler{log: h.log}), CacheBytes: 1 << 20}
	if change != nil {
		change(h, &o)
	}
	l, err := New(o)
	if err != nil || l == nil {
		cancel()
		t.Fatalf("ADR 0063 §2: New gives a layer: %v, and the error %v", l != nil, err)
	}
	h.l = l
	t.Cleanup(func() {
		cancel()
		h.mu.Lock()
		for _, g := range h.gates {
			g.open()
		}
		h.mu.Unlock()
		if !schedTestEnds(schedTestDone(h.pending.Wait)) {
			t.Error("ADR 0063 §9: a call did not return after its context had ended")
		}
		h.mu.Lock()
		for _, release := range h.releases {
			release()
		}
		h.mu.Unlock()
		if !schedTestEnds(schedTestDone(l.Close)) {
			t.Error("ADR 0063 §12: Close did not return after every request had ended")
		}
		for _, record := range h.records() {
			if record.message == layerTestMsgPanicked && !h.panics {
				t.Errorf("ADR 0063 §9: a flight panicked: %s", record.text)
			}
		}
	})
	return h
}

// layerTestWithTier is a change of the options that sets the tier only.
func layerTestWithTier(h *layerTest, o *Options) { o.Tier = h.tier }

// gate returns a new gate, which the cleanup opens.
func (h *layerTest) gate(ignoresCtx bool) *layerTestGate {
	g := &layerTestGate{ignoresCtx: ignoresCtx, entered: make(chan context.Context, 1024), opened: make(chan struct{})}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.gates = append(h.gates, g)
	return g
}

// hold stores the good body of b, and holds each Get of it until the gate opens. The Get
// ends with its ctx too.
func (h *layerTest) hold(b layerTestBlock) *layerTestGate {
	g := h.gate(false)
	h.store.set(b.ref.Key(), layerTestReply{body: b.body, gate: g})
	return g
}

// holdFirmly does the same, but the Get does not end with its ctx.
func (h *layerTest) holdFirmly(b layerTestBlock) *layerTestGate {
	g := h.gate(true)
	h.store.set(b.ref.Key(), layerTestReply{body: b.body, gate: g})
	return g
}

func (h *layerTest) fetches() poolCounts {
	fetches, _ := h.l.scheduler.counts()
	return fetches
}

func (h *layerTest) uploads() poolCounts {
	_, uploads := h.l.scheduler.counts()
	return uploads
}

// within waits for done. what names the section and what should happen.
func (h *layerTest) within(done <-chan struct{}, what string) {
	h.t.Helper()
	if !schedTestEnds(done) {
		h.t.Fatalf("ADR 0063 %s: it did not happen in %v; fetches %+v, uploads %+v", what, schedTestWait, h.fetches(), h.uploads())
	}
}

// until polls ok.
func (h *layerTest) until(what string, ok func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(schedTestWait)
	for !ok() {
		if time.Now().After(deadline) {
			h.t.Fatalf("ADR 0063 %s: it did not happen in %v; fetches %+v, uploads %+v", what, schedTestWait, h.fetches(), h.uploads())
		}
		runtime.Gosched()
	}
}

func (h *layerTest) untilUploads(what string, ok func(c poolCounts) bool) {
	h.t.Helper()
	h.until(what, func() bool { return ok(h.uploads()) })
}

func (h *layerTest) untilFetches(what string, ok func(c poolCounts) bool) {
	h.t.Helper()
	h.until(what, func() bool { return ok(h.fetches()) })
}

// idle waits until no flight is left.
func (h *layerTest) idle(what string) {
	h.t.Helper()
	h.untilFetches(what+": every flight has ended", func(c poolCounts) bool { return c == poolCounts{} })
}

// entered waits until a call is held at g, and returns the ctx of the call.
func (h *layerTest) entered(g *layerTestGate, what string) context.Context {
	h.t.Helper()
	select {
	case ctx := <-g.entered:
		return ctx
	case <-time.After(schedTestWait):
		h.t.Fatalf("ADR 0063 %s: the call of the fake did not come in %v; fetches %+v, uploads %+v", what, schedTestWait, h.fetches(), h.uploads())
		return nil
	}
}

// ended returns a context that has ended.
func (h *layerTest) ended() context.Context {
	ctx, cancel := context.WithCancel(h.ctx)
	cancel()
	return ctx
}

// goFetch calls Fetch in a goroutine.
func (h *layerTest) goFetch(ctx context.Context, r Ref) *layerTestFetch {
	call := &layerTestFetch{done: make(chan struct{})}
	h.pending.Add(1)
	go func() {
		defer h.pending.Done()
		defer close(call.done)
		call.data, call.err = h.l.Fetch(ctx, r)
	}()
	return call
}

// fetchWith calls Fetch, and waits for it.
func (h *layerTest) fetchWith(ctx context.Context, what string, r Ref) ([]byte, error) {
	h.t.Helper()
	call := h.goFetch(ctx, r)
	h.within(call.done, what+": Fetch returns")
	return call.data, call.err
}

func (h *layerTest) fetch(what string, r Ref) ([]byte, error) {
	h.t.Helper()
	return h.fetchWith(h.ctx, what, r)
}

// fetchBlock fetches b, which must succeed, and returns the slice.
func (h *layerTest) fetchBlock(what string, b layerTestBlock) []byte {
	h.t.Helper()
	data, err := h.fetch(what, b.ref)
	h.wantBlock(what, data, err, b)
	return data
}

// goUpload calls Store in a goroutine.
func (h *layerTest) goUpload(ctx context.Context, want Ref, p []byte) *layerTestUpload {
	u := &layerTestUpload{done: make(chan struct{})}
	h.pending.Add(1)
	go func() {
		defer h.pending.Done()
		defer close(u.done)
		defer func() { u.panicked = recover() }()
		u.err = h.l.Store(ctx, want, p)
		u.returned = true
	}()
	return u
}

// result waits for u, which must return, and gives its error.
func (h *layerTest) result(what string, u *layerTestUpload) error {
	h.t.Helper()
	h.within(u.done, what+": Store returns")
	if !u.returned {
		h.t.Fatalf("ADR 0063 %s: Store did not return. The value of its panic is %v, and nil is a Goexit", what, u.panicked)
	}
	return u.err
}

// wantStored waits for u, which must return nil.
func (h *layerTest) wantStored(what string, u *layerTestUpload) {
	h.t.Helper()
	if err := h.result(what, u); err != nil {
		h.t.Errorf("ADR 0063 %s: Store gives the error %v, want nil", what, err)
	}
}

// uploadBlock stores b, which must succeed.
func (h *layerTest) uploadBlock(what string, b layerTestBlock) {
	h.t.Helper()
	h.wantStored(what, h.goUpload(h.ctx, b.ref, b.plain))
}

// wantAborted waits for u, which must end with the panic of schedTestEndByPanic, or with a
// Goexit.
func (h *layerTest) wantAborted(what string, u *layerTestUpload, goexit bool) {
	h.t.Helper()
	h.within(u.done, what+": Store ends")
	var want any
	if !goexit {
		want = schedTestPanic{schedTestSecret}
	}
	if u.returned || u.panicked != want {
		h.t.Errorf("ADR 0063 %s: Store returned: %v, with the error %v, and the value of its panic is %v, want no return and %v",
			what, u.returned, u.err, u.panicked, want)
	}
}

// wantEnded checks that a Store returned exactly want, the error of its caller's ctx.
func (h *layerTest) wantEnded(what string, err, want error) {
	h.t.Helper()
	if err != want {
		h.t.Errorf("ADR 0063 %s: Store gives the error %v, want exactly %v", what, err, want)
	}
}

// prefixStats returns the counts of the prefix of r.
func (h *layerTest) prefixStats(r Ref) PrefixStats {
	stats := h.l.Stats()
	if r.Kind == seal.KindData {
		return stats.Data
	}
	return stats.Meta
}

// wantStats checks the counts of the prefix of r. Those of the other prefix must be 0.
func (h *layerTest) wantStats(what string, r Ref, want PrefixStats) {
	h.t.Helper()
	stats := h.l.Stats()
	got, other := stats.Data, stats.Meta
	if r.Kind != seal.KindData {
		got, other = other, got
	}
	if got != want {
		h.t.Errorf("ADR 0063 §10: %s: the counts are %+v, want %+v", what, got, want)
	}
	if other != (PrefixStats{}) {
		h.t.Errorf("ADR 0063 §10: %s: the counts of the other prefix are %+v, want 0", what, other)
	}
}

// goJoin calls Store in a goroutine, and waits until it has joined another.
func (h *layerTest) goJoin(ctx context.Context, what string, want Ref, p []byte) *layerTestUpload {
	h.t.Helper()
	before := h.prefixStats(want).StoreJoins
	u := h.goUpload(ctx, want, p)
	h.until(what+": the Store joins another", func() bool { return h.prefixStats(want).StoreJoins > before })
	return u
}

// holdHead holds each HEAD of the object of r until the gate opens, and then gives answer.
func (h *layerTest) holdHead(r Ref, ignoresCtx bool, answer layerTestAnswer) *layerTestGate {
	answer.gate = h.gate(ignoresCtx)
	h.store.setHead(r, answer)
	return answer.gate
}

// holdPut does the same for each PUT.
func (h *layerTest) holdPut(r Ref, ignoresCtx bool, answer layerTestAnswer) *layerTestGate {
	answer.gate = h.gate(ignoresCtx)
	h.store.setPut(r, answer)
	return answer.gate
}

// holdSeal holds the first Seal of sealer, and no later one, until the gate opens. Then end
// runs, if it is not nil, and an error of it is the error of Seal.
func (h *layerTest) holdSeal(sealer *layerTestSealer, end func() error) *layerTestGate {
	g := h.gate(true)
	var later atomic.Bool
	sealer.seal = func(k seal.Kind, plaintext []byte, want seal.Name) ([]byte, error) {
		if !later.Swap(true) {
			g.hold()
			if end != nil {
				if err := end(); err != nil {
					return nil, err
				}
			}
		}
		return sealer.Sealer.Seal(k, plaintext, want)
	}
	return g
}

// cut ends a Store whose request is held, by cancel or by Close. held is the ctx that the fake
// got, and cut returns only when it has ended. The channel closes when Close has returned.
func (h *layerTest) cut(what string, held context.Context, cancel func(), byClose bool) <-chan struct{} {
	h.t.Helper()
	ends := cancel
	if byClose {
		ends = h.l.Close
	}
	done := schedTestDone(ends)
	h.within(held.Done(), what+": the ctx of the request ends")
	return done
}

// wantCut checks the error of a Store of r that cut has ended.
func (h *layerTest) wantCut(what string, r Ref, err error, byClose bool) {
	h.t.Helper()
	if byClose {
		h.wantStoreError(what, r, err, ErrClosed)
	} else {
		h.wantEnded(what, err, context.Canceled)
	}
}

// another returns a second Layer over the same fake store, with a cache and a knowledge of its
// own. Both add to one list of calls.
func (h *layerTest) another() *layerTest {
	h.t.Helper()
	return layerTestNew(h.t, h.s, func(n *layerTest, o *Options) {
		n.store, n.calls = h.store, h.calls
		o.Objects = h.store
	})
}

// startIn brings r into the state s, without a request.
func (h *layerTest) startIn(r Ref, s blockState) {
	h.t.Helper()
	switch s {
	case blockKnown:
		mustFire(h.t, h.l.knowledge, r, blockStored)
	case blockSuspect:
		mustFire(h.t, h.l.knowledge, r, blockGetNotFound)
	}
}

// layerTestHeadFor is a change of the options that turns HEAD on or off for kind k, and sets
// the option of the other prefix the other way.
func layerTestHeadFor(k seal.Kind, on bool) func(h *layerTest, o *Options) {
	return func(_ *layerTest, o *Options) {
		o.HeadData, o.HeadMeta = on, !on
		if k != seal.KindData {
			o.HeadData, o.HeadMeta = !on, on
		}
	}
}

// goAcquire asks the scheduler for an upload slot in a goroutine.
func (h *layerTest) goAcquire(need int64) *layerTestSlot {
	call := &layerTestSlot{done: make(chan struct{})}
	h.pending.Add(1)
	go func() {
		defer h.pending.Done()
		defer close(call.done)
		_, call.release, call.err = h.l.scheduler.acquire(h.ctx, need)
		if call.release != nil {
			h.mu.Lock()
			h.releases = append(h.releases, call.release)
			h.mu.Unlock()
		}
	}()
	return call
}

// wantSlot waits for call, which must have got its slot.
func (h *layerTest) wantSlot(what string, call *layerTestSlot) {
	h.t.Helper()
	h.within(call.done, what+": acquire returns")
	if call.err != nil || call.release == nil {
		h.t.Fatalf("ADR 0063 %s: acquire gives the error %v, want a slot", what, call.err)
	}
}

// all calls every f at the same time, and waits for all.
func (h *layerTest) all(what string, fs ...func()) {
	h.t.Helper()
	h.pending.Add(1)
	h.within(schedTestDone(func() {
		defer h.pending.Done()
		schedTestAtOnce(fs...)
	}), what)
}

// prefetch calls Prefetch, and checks its answer.
func (h *layerTest) prefetch(what string, ctx context.Context, r Ref, want bool) {
	h.t.Helper()
	if got := h.l.Prefetch(ctx, r); got != want {
		h.t.Fatalf("ADR 0063 %s: Prefetch of %s = %v, want %v", what, r.Key(), got, want)
	}
}

// wantBlock checks that a Fetch returned the plaintext of b.
func (h *layerTest) wantBlock(what string, data []byte, err error, b layerTestBlock) {
	h.t.Helper()
	if err != nil || !bytes.Equal(data, b.plain) {
		h.t.Errorf("ADR 0063 %s: Fetch of %s returned %d bytes and the error %v, want the %d bytes of the block",
			what, b.ref.Key(), len(data), err, len(b.plain))
		return
	}
	if cap(data) != len(data) {
		h.t.Errorf("ADR 0063 §2, §15 property 12: Fetch of %s returned len %d and cap %d, want them equal", b.ref.Key(), len(data), cap(data))
	}
}

// wantBare checks that a Fetch returned exactly want, and not an *Error.
func (h *layerTest) wantBare(what string, data []byte, err, want error) {
	h.t.Helper()
	if err != want || data != nil {
		h.t.Errorf("ADR 0063 %s: Fetch returned %d bytes and the error %v, want a nil slice and exactly %v", what, len(data), err, want)
	}
}

// layerTestSentinels are the errors that say what happened. An error may match only those
// that its row of ADR 0063 §2 names.
var layerTestSentinels = []error{
	ErrMissing, ErrDamaged, ErrInvalid, ErrChanged, ErrClosed, ErrFault,
	seal.ErrCorrupt, seal.ErrNewer, seal.ErrNameMismatch, store.ErrNotFound, store.ErrUnsupported,
}

// wantError checks that a Fetch of r returned a nil slice and an *Error. The error must match
// each of want, and no other of layerTestSentinels.
func (h *layerTest) wantError(what string, r Ref, data []byte, err error, want ...error) {
	h.t.Helper()
	if data != nil {
		h.t.Errorf("ADR 0063 §2: %s: Fetch returned %d bytes with the error %v, want a nil slice", what, len(data), err)
	}
	h.wantErrorOf(what, "fetch", r, err, want...)
}

// wantStoreError does the same for the error of a Store of r.
func (h *layerTest) wantStoreError(what string, r Ref, err error, want ...error) {
	h.t.Helper()
	h.wantErrorOf(what, "store", r, err, want...)
}

// wantCause checks that err is an *Error whose Err is cause itself, with nothing in between.
func (h *layerTest) wantCause(what string, err, cause error) {
	h.t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Err != cause {
		h.t.Errorf("ADR 0063 §2: %s: Store gives the error %#v, want an *Error whose Err is exactly %v", what, err, cause)
	}
}

// wantErrorOf checks the *Error of a call. op is its Op.
func (h *layerTest) wantErrorOf(what, op string, r Ref, err error, want ...error) {
	h.t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		h.t.Errorf("ADR 0063 %s: %s of %s returned the error %v, want an *Error", what, op, r.Key(), err)
		return
	}
	if e.Op != op || e.Ref != r || e.Err == nil {
		h.t.Errorf("ADR 0063 §2: %s: the *Error is %+v, want Op %q, the Ref %+v and an Err", what, *e, op, r)
		return
	}
	for _, s := range []string{r.Key(), r.Kind.String(), e.Err.Error()} {
		if !strings.Contains(e.Error(), s) {
			h.t.Errorf("ADR 0063 §2: %s: the text %q does not hold %q", what, e.Error(), s)
		}
	}
	for _, w := range want {
		if !errors.Is(err, w) {
			h.t.Errorf("ADR 0063 %s: %s of %s returned the error %v, which does not match %q", what, op, r.Key(), err, w)
		}
	}
	for _, s := range layerTestSentinels {
		if errors.Is(err, s) && !slices.Contains(want, s) {
			h.t.Errorf("ADR 0063 %s: %s of %s returned the error %v, which matches %q too", what, op, r.Key(), err, s)
		}
	}
}

// layerTestTooLarge says whether err holds a *store.TooLargeError.
func layerTestTooLarge(err error) bool {
	var tooLarge *store.TooLargeError
	return errors.As(err, &tooLarge)
}

func (h *layerTest) wantState(what string, r Ref, want blockState) {
	h.t.Helper()
	if got := h.l.knowledge.lookup(r); got != want {
		h.t.Errorf("ADR 0063 %s: %s (kind %v) is %v, want %v", what, r.Key(), r.Kind, got, want)
	}
}

func (h *layerTest) wantCached(what string, b layerTestBlock) {
	h.t.Helper()
	if got, ok := h.l.cache.get(b.ref); !ok || !bytes.Equal(got, b.plain) {
		h.t.Errorf("ADR 0063 %s: the cache has %s: %v, with %d bytes, want its %d bytes", what, b.ref.Key(), ok, len(got), len(b.plain))
	}
}

func (h *layerTest) wantNotCached(what string, r Ref) {
	h.t.Helper()
	if got, ok := h.l.cache.get(r); ok {
		h.t.Errorf("ADR 0063 %s: the cache has %d bytes for %s, want nothing", what, len(got), r.Key())
	}
}

// wantCalls checks that the calls of both fakes from number first on are those of want, all
// for r, and returns them.
func (h *layerTest) wantCalls(what string, first int, r Ref, want ...string) []layerTestCall {
	h.t.Helper()
	calls := h.calls.since(first)
	var got []string
	for _, call := range calls {
		got = append(got, call.method)
		// The store's methods get a key, and no Ref.
		ofStore := call.method == layerTestGet || call.method == layerTestHead || call.method == layerTestPut
		if call.key != r.Key() || (!ofStore && call.ref != r) {
			h.t.Errorf("ADR 0063 %s: %s was called for %s, want %s (kind %v)", what, call.method, call.key, r.Key(), r.Kind)
		}
	}
	if !slices.Equal(got, want) {
		h.t.Fatalf("ADR 0063 %s: the calls of the store and the tier are %v, want %v", what, got, want)
	}
	return calls
}

func (h *layerTest) records() []schedTestRecord {
	h.log.mu.Lock()
	defer h.log.mu.Unlock()
	return slices.Clone(h.log.records)
}

// layerTestRecord is a record that a test expects. With a zero Ref, it has no key.
type layerTestRecord struct {
	level   slog.Level
	message string
	ref     Ref
	cause   string // the text of err holds it. A record of a repair has no err
}

// layerTestLogged is the record of message for r. Its cause is the error that ADR 0063 §2
// names for the message, for a body that is not too long for the store.
func layerTestLogged(message string, r Ref) layerTestRecord {
	switch message {
	case layerTestMsgMissing:
		return layerTestRecord{slog.LevelError, message, r, store.ErrNotFound.Error()}
	case layerTestMsgBadTier:
		return layerTestRecord{slog.LevelWarn, message, r, seal.ErrCorrupt.Error()}
	case layerTestMsgRepaired:
		return layerTestRecord{slog.LevelInfo, message, r, ""}
	default:
		return layerTestRecord{slog.LevelError, message, r, seal.ErrCorrupt.Error()}
	}
}

// layerTestLoggedTooLong is the record of an object that is one byte above the limit, and
// that the store refused.
func layerTestLoggedTooLong(s seal.Sealer, r Ref) layerTestRecord {
	limit := layerTestMaxBody(s, r.Kind)
	cause := &store.TooLargeError{Size: limit + 1, Max: limit}
	return layerTestRecord{slog.LevelError, layerTestMsgDamaged, r, cause.Error()}
}

// wantRecords checks that the log holds exactly want.
func (h *layerTest) wantRecords(what string, want ...layerTestRecord) {
	h.t.Helper()
	got := h.records()
	if len(got) != len(want) {
		h.t.Errorf("ADR 0063 %s: the log has %d records, want %d: %+v", what, len(got), len(want), got)
		return
	}
	for i, w := range want {
		g := got[i]
		if g.level != w.level || g.message != w.message {
			h.t.Errorf("ADR 0063 %s: record %d is %v %q, want %v %q", what, i, g.level, g.message, w.level, w.message)
			continue
		}
		if w.ref == (Ref{}) {
			if g.text != g.message {
				h.t.Errorf("ADR 0063 §10: %s: the record %q has keys, want none", what, g.text)
			}
			continue
		}
		// The handler writes a space after each value, and neither a key nor a kind holds one.
		// So the first two are the exact values.
		holds := []string{"\nkey=" + w.ref.Key() + " ", "\nkind=" + w.ref.Kind.String() + " "}
		if w.message != layerTestMsgRepaired {
			holds = append(holds, "\nerr=")
		}
		for _, s := range holds {
			if !strings.Contains(g.text, s) {
				h.t.Errorf("ADR 0063 §10: %s: the record %q does not hold %q", what, g.text, s)
			}
		}
		if w.message == layerTestMsgRepaired {
			// The handler begins a line for each key.
			if n := strings.Count(g.text, "\n"); n != len(holds) {
				h.t.Errorf("ADR 0063 §10: %s: the record %q has %d keys, want key and kind only", what, g.text, n)
			}
			continue
		}
		if _, value, _ := strings.Cut(g.text, "\nerr="); !strings.Contains(value, w.cause) {
			h.t.Errorf("ADR 0063 §10: %s: the err of the record %q does not hold the cause %q", what, g.text, w.cause)
		}
	}
}
