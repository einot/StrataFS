package volume_test

// The helpers of the tests of Run: a bucket in which filesystems are created, a store for
// each run, the texts 12 to 22 of ADR 0067 §6 with what they match, and what the reads of
// strata-config and of fsinfo can find.

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"strata/internal/block"
	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/policy"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/tree"
	"strata/internal/vfs"
	"strata/internal/volume"
)

// The writes of Run. Its reads are reqConfig and reqFsinfo, and reqPut is the Put of fsinfo.
const (
	reqPutConfig   = `PutIfMatch "strata-config" if ""`
	reqForceConfig = `Put "strata-config"`
	reqPutBlock    = `Put "m/<64 hex>"`
	reqPutFsinfo   = `PutIfMatch "fsinfo" if ""`
)

// The requests of a Run (ADR 0067 §6): without and with Resume, with the read of fsinfo in
// doubt, and with the flag on a store that answers 501.
var (
	createRequests  = []string{reqPutConfig, reqConfig, reqPutBlock, reqPutFsinfo}
	createInDoubt   = []string{reqPutConfig, reqConfig, reqPutBlock, reqPutFsinfo, reqFsinfo}
	resumeRequests  = []string{reqPutBlock, reqPutFsinfo}
	resumeInDoubt   = []string{reqPutBlock, reqPutFsinfo, reqFsinfo}
	flagRequests    = []string{reqPutConfig, reqConfig, reqForceConfig, reqConfig, reqPutBlock, reqPutFsinfo, reqFsinfo, reqPut, reqFsinfo}
	flagThenCreates = []string{reqPutConfig, reqConfig, reqForceConfig, reqConfig, reqPutBlock, reqPutFsinfo}
	flagResumes     = []string{reqPutBlock, reqPutFsinfo, reqFsinfo, reqPut, reqFsinfo}
)

// eachProtection runs a test for a plain and an encrypted filesystem.
func eachProtection(t *testing.T, run func(t *testing.T, encrypted bool)) {
	t.Helper()
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) { run(t, encrypted) })
}

// runStore is the store of one run. Several can share a fake store. Each has its own hooks,
// and its own scripts by the number of the request. The first request after restart is 1.
type runStore struct {
	*fakeStore

	lock           sync.Mutex
	sent           []request
	onStart, onEnd hook
	readAt         map[int]readScript
	writeAt        map[int]writeScript
}

func newRunStore(s *fakeStore) *runStore {
	return &runStore{fakeStore: s, readAt: make(map[int]readScript), writeAt: make(map[int]writeScript)}
}

// restart forgets the requests so far.
func (s *runStore) restart() {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.sent = nil
}

// beforeEach and afterEach set what runs before and after each request.
func (s *runStore) beforeEach(h hook) {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.onStart = h
}

func (s *runStore) afterEach(h hook) {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.onEnd = h
}

// afterNumber runs do after the request of this number.
func (s *runStore) afterNumber(number int, do func()) {
	s.afterEach(func(n int, _ request) {
		if n == number {
			do()
		}
	})
}

func (s *runStore) scriptReadAt(number int, script readScript) {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.readAt[number] = script
}

func (s *runStore) scriptWriteAt(number int, script writeScript) {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.writeAt[number] = script
}

// all gives the requests since restart, in order.
func (s *runStore) all() []request {
	s.lock.Lock()
	defer s.lock.Unlock()
	return slices.Clone(s.sent)
}

// writesOf gives the body of each write of this key since restart.
func (s *runStore) writesOf(key string) [][]byte {
	var bodies [][]byte
	for _, r := range s.all() {
		if r.key == key && (r.verb == verbPut || r.verb == verbPutIfMatch) {
			bodies = append(bodies, r.body)
		}
	}
	return bodies
}

// start records a request and runs the hook. Only then does the script go to the fake
// store, so another run that the hook starts cannot take it.
func (s *runStore) start(ctx context.Context, r request) (int, request) {
	r.ctx = ctx
	r.limit = noLimit
	if limit, ok := store.MaxBytes(ctx); ok {
		r.limit = limit
	}
	s.lock.Lock()
	s.sent = append(s.sent, r)
	n, before := len(s.sent), s.onStart
	s.lock.Unlock()
	if before != nil {
		before(n, r)
	}

	s.lock.Lock()
	read, isRead := s.readAt[n]
	write, isWrite := s.writeAt[n]
	delete(s.readAt, n)
	delete(s.writeAt, n)
	s.lock.Unlock()
	if isRead {
		s.fakeStore.scriptRead(0, read)
	}
	if isWrite {
		s.fakeStore.scriptWrites(write)
	}
	return n, r
}

func (s *runStore) finish(n int, r request) {
	s.lock.Lock()
	after := s.onEnd
	s.lock.Unlock()
	if after != nil {
		after(n, r)
	}
}

func (s *runStore) Get(ctx context.Context, key string) ([]byte, error) {
	n, r := s.start(ctx, request{verb: verbGet, key: key})
	defer s.finish(n, r)
	return s.fakeStore.Get(ctx, key)
}

func (s *runStore) GetRange(ctx context.Context, key string, off int64, size int64) ([]byte, error) {
	n, r := s.start(ctx, request{verb: verbGetRange, key: key})
	defer s.finish(n, r)
	return s.fakeStore.GetRange(ctx, key, off, size)
}

func (s *runStore) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	n, r := s.start(ctx, request{verb: verbGetWithETag, key: key})
	defer s.finish(n, r)
	return s.fakeStore.GetWithETag(ctx, key)
}

func (s *runStore) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	n, r := s.start(ctx, request{verb: verbHead, key: key})
	defer s.finish(n, r)
	return s.fakeStore.Head(ctx, key)
}

func (s *runStore) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	n, r := s.start(ctx, request{verb: verbList, key: prefix, after: after, max: max})
	defer s.finish(n, r)
	return s.fakeStore.List(ctx, prefix, after, max)
}

func (s *runStore) Put(ctx context.Context, key string, data []byte) error {
	n, r := s.start(ctx, request{verb: verbPut, key: key, body: bytes.Clone(data)})
	defer s.finish(n, r)
	return s.fakeStore.Put(ctx, key, data)
}

func (s *runStore) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	n, r := s.start(ctx, request{verb: verbPutIfMatch, key: key, body: bytes.Clone(data), etag: etag})
	defer s.finish(n, r)
	return s.fakeStore.PutIfMatch(ctx, key, data, etag)
}

// runBucket is a bucket in which a test creates a filesystem. A new one is empty. Of the
// unconditional writes, it permits only those of blocks.
type runBucket struct {
	t     *testing.T
	ctx   context.Context
	store *fakeStore
	clock *clock

	// key is nil for a plain filesystem.
	key []byte
}

func newRunBucket(t *testing.T, encrypted bool) *runBucket {
	t.Helper()
	b := &runBucket{t: t, store: newFakeStore(t, theName), clock: newClock()}
	b.ctx = context.WithValue(context.Background(), marker{}, true)
	b.store.allowPutUnder("m/")
	if encrypted {
		b.key = randomKey(t)
	}
	return b
}

// newConfig is a new strata-config with compression none, which nobody stored.
func (b *runBucket) newConfig(size uint32) []byte {
	b.t.Helper()
	return b.newConfigWith(size, seal.CompressionNone)
}

// newConfigWith is newConfig with this compression.
func (b *runBucket) newConfigWith(size uint32, compression seal.Compression) []byte {
	b.t.Helper()
	var object []byte
	var err error
	if b.key != nil {
		object, err = seal.NewKeyedConfig(size, compression, newKey(b.t, b.key))
	} else {
		object, err = seal.NewPlainConfig(size, compression)
	}
	if err != nil {
		b.t.Fatalf("a strata-config with a max-chunk of %d and compression %v: %v, want an object (ADR 0062 §6)", size, compression, err)
	}
	return object
}

// newResumable is a bucket that holds only a strata-config.
func newResumable(t *testing.T, encrypted bool) *runBucket {
	t.Helper()
	b := newRunBucket(t, encrypted)
	b.store.set(configKey, b.newConfig(maxChunk))
	return b
}

// unlocked is the sealer of a strata-config. key is nil for a plain one.
func unlocked(t *testing.T, object, key []byte) seal.Sealer {
	t.Helper()
	var s seal.Sealer
	var err error
	if key != nil {
		s, err = seal.UnlockKeyed(object, newKey(t, key))
	} else {
		s, err = seal.UnlockPlain(object)
	}
	if err != nil {
		t.Fatalf("a strata-config of this test does not open: %v (ADR 0062 §10)", err)
	}
	return s
}

// filesystem is the filesystem of the strata-config that is stored now.
func (b *runBucket) filesystem() *filesystem {
	b.t.Helper()
	object, _, ok := b.store.object(configKey)
	if !ok {
		b.t.Fatal("this test has no strata-config")
	}
	f := &filesystem{t: b.t, ctx: b.ctx, store: b.store, log: newKeeper(b.t), clock: b.clock, key: b.key}
	f.sealer = unlocked(b.t, object, b.key)
	id := f.sealer.Config().ID
	f.log.forbid("the id of the filesystem", id[:])
	if b.key != nil {
		f.log.forbid("the key", b.key)
	}
	return f
}

// has says whether an object is there now.
func (b *runBucket) has(key string) bool {
	_, _, ok := b.store.object(key)
	return ok
}

// timesStored is how often an object was stored.
func (b *runBucket) timesStored(key string) int {
	b.store.mu.Lock()
	defer b.store.mu.Unlock()
	n := 0
	for _, v := range b.store.objects[key] {
		if !v.gone {
			n++
		}
	}
	return n
}

// land makes the oldest write that is held back take effect. want is its error.
func (b *runBucket) land(what string, want error) {
	b.t.Helper()
	if _, err := b.store.land(); err != want {
		b.t.Errorf("%s: the late write gives %v, want %v", what, err, want)
	}
}

// wantOpens checks that a writable mount opens the filesystem of this Config.
func (b *runBucket) wantOpens(what string, want seal.Config) {
	b.t.Helper()
	f := b.filesystem()
	v, err := f.open(f.ctx, writable)
	if err != nil || v == nil {
		b.t.Errorf("%s: Open gives a Volume: %v, and the error %v, want one and nil (ADR 0067 §6, §7)", what, v != nil, err)
		return
	}
	if got := v.Sealer().Config(); got != want {
		b.t.Errorf("%s: the filesystem has the Config %+v, want %+v, that of the run that made it (ADR 0067 §12)", what, got, want)
	}
}

// creation is a run of strata create: its options, its own store, and the Creation once
// the bucket was accepted.
type creation struct {
	b    *runBucket
	what string
	s    *runStore
	o    volume.CreateOptions
	key  []byte
	made *volume.Creation

	// keyless says that JudgeCreation gets no key, as for --generate-key.
	keyless bool

	// f is what a runFound used for the fsinfo that it stored.
	f *filesystem
}

// allowUnconditional is the option of --allow-unconditional-root.
func allowUnconditional(o *volume.CreateOptions) { o.AllowUnconditional = true }

// prepare is a run that has not judged the bucket. change can be nil.
func (b *runBucket) prepare(what string, resume bool, change func(o *volume.CreateOptions)) *creation {
	c := &creation{b: b, what: what, s: newRunStore(b.store), key: b.key}
	c.o.Objects = c.s
	c.o.Encrypted = b.key != nil
	c.o.Resume = resume
	c.o.UID, c.o.GID = 501, 20
	c.o.Label = "host/1"
	c.o.Now = b.clock.Now
	if change != nil {
		change(&c.o)
	}
	return c
}

// newKey is a new Key with the bytes of the run, or nil for a plain filesystem.
func (c *creation) newKey() *seal.Key {
	c.b.t.Helper()
	if c.key == nil {
		return nil
	}
	return newKey(c.b.t, c.key)
}

// destroy destroys a key that strata was given, as the caller does. It must be live.
func (c *creation) destroy(key *seal.Key, after string) {
	c.b.t.Helper()
	if key == nil {
		return
	}
	if err := key.Destroy(); err != nil {
		c.b.t.Errorf("%s: Destroy of the key after %s: %v, want nil, since the caller destroys it (ADR 0067 §12)", c.what, after, err)
	}
}

// judge calls JudgeCreation with a key of its own, and forgets the requests of that.
func (c *creation) judge() error {
	c.b.t.Helper()
	var key *seal.Key
	if !c.keyless {
		key = c.newKey()
	}
	made, err := volume.JudgeCreation(c.b.ctx, c.o, key)
	c.destroy(key, "JudgeCreation")
	if (made != nil) == (err != nil) {
		c.b.t.Errorf("%s: JudgeCreation gives a Creation: %v, and the error %v, want exactly one (ADR 0067 §12)", c.what, made != nil, err)
	}
	c.made = made
	c.s.restart()
	return err
}

// mustJudge is judge for a bucket that must be accepted.
func (c *creation) mustJudge() *creation {
	c.b.t.Helper()
	if err := c.judge(); err != nil {
		c.b.t.Fatalf("%s: JudgeCreation = %v, want a Creation (ADR 0067 §6)", c.what, err)
	}
	return c
}

// judged is a run whose bucket was accepted.
func (b *runBucket) judged(what string, resume bool, change func(o *volume.CreateOptions)) *creation {
	b.t.Helper()
	return b.prepare(what, resume, change).mustJudge()
}

// run calls Run with a key of its own.
func (c *creation) run(ctx context.Context) (seal.Config, error) {
	c.b.t.Helper()
	return c.runWith(ctx, c.newKey())
}

// runWith calls Run and destroys the key. It can be called in any goroutine.
func (c *creation) runWith(ctx context.Context, key *seal.Key) (seal.Config, error) {
	c.b.t.Helper()
	config, err := c.made.Run(ctx, key)
	c.destroy(key, "Run")
	return config, err
}

// wantRequests checks every request since the judgement, in order, and that each has the
// context of the call.
func (c *creation) wantRequests(want ...string) {
	c.b.t.Helper()
	var got []string
	for _, r := range c.s.all() {
		text := r.String()
		if r.verb == verbPut && aBlockKey.MatchString(r.key) {
			text = reqPutBlock
		}
		got = append(got, text)
		if r.ctx.Value(marker{}) == nil {
			c.b.t.Errorf("%s: the request %v has another context, want that of the call (ADR 0067 §12)", c.what, r)
		}
	}
	if !slices.Equal(got, want) {
		c.b.t.Errorf("%s: the requests are\n%s\nwant\n%s\n(ADR 0067 §6)", c.what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

var aBlockKey = regexp.MustCompile(`^m/[0-9a-f]{64}$`)

// blockRef is the block that this run has put.
func (c *creation) blockRef() block.Ref {
	c.b.t.Helper()
	for _, r := range c.s.all() {
		if r.verb != verbPut || !aBlockKey.MatchString(r.key) {
			continue
		}
		name, err := hex.DecodeString(strings.TrimPrefix(r.key, "m/"))
		if err != nil {
			c.b.t.Fatalf("%s: the key %q: %v", c.what, r.key, err)
		}
		return block.Ref{Kind: seal.KindInodeFile, Name: seal.Name(name)}
	}
	c.b.t.Fatalf("%s: this run has put no block", c.what)
	return block.Ref{}
}

// wantSuccess checks a Run that made the filesystem, and that this opens.
func (c *creation) wantSuccess(config seal.Config, err error) {
	c.b.t.Helper()
	if err != nil {
		c.b.t.Errorf("%s: Run = %v, want nil (ADR 0067 §6)", c.what, err)
		return
	}
	c.b.wantOpens(c.what, config)
}

// wantCreated calls Run, which must make the filesystem with these requests.
func (c *creation) wantCreated(requests ...string) seal.Config {
	c.b.t.Helper()
	config, err := c.run(c.b.ctx)
	c.wantSuccess(config, err)
	c.wantRequests(requests...)
	return config
}

// runStop is a creation that stops: the whole text, and an error that matches all that the
// error must match.
type runStop struct {
	text    string
	matches error
}

// stopTexts are the texts 12 to 22 of ADR 0067 §6 without E.
var stopTexts = map[int]string{
	12: `: another run of strata create has written strata-config, so this run stopped and wrote nothing; if no other run is active, finish that creation with "strata create --resume", and for an encrypted filesystem with the key file of that run`,
	13: `: strata-config was not stored; run the command again`,
	14: `: it is not known whether strata-config was stored; run "strata create --resume", and if that finds nothing, run this command again`,
	15: `: it is not known whether strata-config was stored, and that write can still replace a later strata-config; make the filesystem in another, empty bucket`,
	16: `: the store does not support conditional writes, so nothing was written; see "strata --check" and --allow-unconditional-root`,
	17: `: the first block was not stored; run "strata create --resume" to finish the creation`,
	18: `: the filesystem was created, by this run or by another; mount it, and keep a copy of strata-config, and of the key file if the filesystem is encrypted`,
	19: `: fsinfo was not stored; run "strata create --resume" to finish the creation`,
	20: `: it is not known whether fsinfo was stored; run "strata create --resume", which finishes the creation or says to mount the filesystem`,
	21: `: it is not known whether fsinfo was stored, and that write can still replace a later fsinfo; make the filesystem in another, empty bucket`,
	22: `: the store does not support conditional writes, so fsinfo was not stored; to finish the creation, run "strata create --resume --allow-unconditional-root"`,
}

// stopMatches are the errors that each of these texts matches besides those in its E.
var stopMatches = map[int][]error{
	12: {volume.ErrConfigTaken},
	13: {volume.ErrNotStored},
	14: {volume.ErrInDoubt, volume.ErrConfigStored},
	15: {volume.ErrInDoubt},
	16: {volume.ErrNotStored, store.ErrUnsupported},
	17: {volume.ErrNotStored, volume.ErrConfigStored},
	18: {volume.ErrConfigStored},
	19: {volume.ErrNotStored, volume.ErrConfigStored},
	20: {volume.ErrInDoubt, volume.ErrConfigStored},
	21: {volume.ErrInDoubt},
	22: {volume.ErrNotStored, volume.ErrConfigStored, store.ErrUnsupported},
}

// stopped is the stop with the text of this number. why are the errors of its E, in order.
func stopped(number int, why ...error) runStop {
	text := theName + stopTexts[number]
	for _, err := range why {
		text += ": " + err.Error()
	}
	return runStop{text, errors.Join(slices.Concat(stopMatches[number], why)...)}
}

// afterAPut is the same stop for a run that has sent a Put. Only text 12 differs.
func (s runStop) afterAPut() runStop {
	s.text = strings.Replace(s.text, " and wrote nothing", "", 1)
	return s
}

// stopErrors are all the errors that a stop is compared with.
var stopErrors = slices.Concat(theFive, theOthers,
	[]error{volume.ErrConfigStored, volume.ErrConfigTaken, seal.ErrConfigDamaged, policy.ErrKeyMismatch})

// wantStop checks a Run that stopped: the whole text, a zero Config, what the error matches
// and what not, and that the text shows no secret.
func (c *creation) wantStop(config seal.Config, err error, want runStop) {
	c.b.t.Helper()
	if config != (seal.Config{}) {
		c.b.t.Errorf("%s: Run gives the Config %+v beside the error %v, want the zero one (ADR 0067 §12)", c.what, config, err)
	}
	if err == nil {
		c.b.t.Errorf("%s: Run = nil, want\n%q (ADR 0067 §6)", c.what, want.text)
		return
	}
	if err.Error() != want.text {
		c.b.t.Errorf("%s: Run says\n%q, want\n%q (ADR 0067 §6)", c.what, err, want.text)
	}
	for _, target := range stopErrors {
		if got, want := errors.Is(err, target), errors.Is(want.matches, target); got != want {
			c.b.t.Errorf("%s: Run = %v, which matches %q: %v, want %v (ADR 0067 §6)", c.what, err, target, got, want)
		}
	}
	var level *fsinfo.LevelError
	if errors.As(err, &level) {
		c.b.t.Errorf("%s: Run = %v, which has the LevelError %v, want none (ADR 0067 §6)", c.what, err, level)
	}
	for _, s := range c.secrets() {
		if form := shown(err.Error(), s.bytes); form != "" {
			c.b.t.Errorf("%s: the error %q holds %s as %q, want no byte of it (ADR 0067 §9)", c.what, err, s.what, form)
		}
	}
}

// secrets are the key, the id, the writer and the attempt of this run.
func (c *creation) secrets() []secret {
	c.b.t.Helper()
	var all []secret
	if c.key != nil {
		all = append(all, secret{"the key", c.key})
	}
	object, _, ok := c.b.store.object(configKey)
	if own := c.s.writesOf(configKey); len(own) > 0 {
		object, ok = own[0], true
	}
	if !ok {
		return all
	}
	sealer := unlocked(c.b.t, object, c.key)
	id := sealer.Config().ID
	all = append(all, secret{"the id of the filesystem", id[:]})
	for _, body := range c.s.writesOf(fsinfoKey) {
		payload, err := sealer.OpenFsinfo(body)
		if err != nil || len(payload) < offActive {
			c.b.t.Errorf("%s: the fsinfo that was sent opens as %d bytes, %v, want a payload (ADR 0067 §4)", c.what, len(payload), err)
			continue
		}
		writer, attempt := payload[offWriter:][:16], payload[offAttempt:][:16]
		all = append(all, secret{"the writer", writer}, secret{"the attempt", attempt})
	}
	return all
}

// wantStopped calls Run, which must stop so after these requests.
func (c *creation) wantStopped(ctx context.Context, want runStop, requests ...string) {
	c.b.t.Helper()
	config, err := c.run(ctx)
	c.wantStop(config, err, want)
	c.wantRequests(requests...)
}

// wantToMount checks that --resume says to mount the filesystem, and that it opens.
func (b *runBucket) wantToMount(what string) {
	b.t.Helper()
	err := b.prepare(what+", and then --resume", true, nil).judge()
	if err == nil || err.Error() != theName+finishedText {
		b.t.Errorf("%s: JudgeCreation with Resume = %v, want %q (ADR 0067 §6)", what, err, theName+finishedText)
	}
	b.wantOpens(what, b.filesystem().sealer.Config())
}

// wantWayOn takes the way on that the text of this number names, up to a filesystem that
// opens. Texts 15 and 21 name another bucket, so they have none here.
func (b *runBucket) wantWayOn(what string, number int, change func(o *volume.CreateOptions)) {
	b.t.Helper()
	finish := func(resume bool) {
		b.t.Helper()
		c := b.judged(what+", and then the way on", resume, change)
		c.wantSuccess(c.run(b.ctx))
	}
	switch number {
	case 13:
		finish(false)
	case 14:
		if b.has(configKey) {
			finish(true)
			return
		}
		err := b.prepare(what+", and then --resume", true, change).judge()
		if err == nil || err.Error() != theName+noResumeText {
			b.t.Errorf("%s: JudgeCreation with Resume = %v, want %q (ADR 0067 §6)", what, err, theName+noResumeText)
		}
		finish(false)
	case 17, 19, 20:
		if b.has(fsinfoKey) {
			b.wantToMount(what)
			return
		}
		finish(true)
	}
}

// wantContent checks all that a successful Run has stored (ADR 0067 §6), and returns the
// fsinfo and the root directory.
func (c *creation) wantContent(config seal.Config) (*fsinfo.Info, inode.Record) {
	c.b.t.Helper()
	f := c.b.filesystem()
	if got := f.sealer.Config(); got != config {
		c.b.t.Errorf("%s: Run gives the Config %+v, want %+v, that of the stored strata-config (ADR 0067 §12)", c.what, config, got)
	}

	got, _ := f.stored()
	var want fsinfo.Info
	want.Level = 1
	want.Epoch = 1
	want.Time = got.Time
	want.Change = 1
	want.Window = 86_400
	want.Keep = 16
	want.Writer = got.Writer
	want.Attempt = got.Attempt
	want.Label = "host/1"
	want.Active.Tree.Size = 65_536
	want.Active.Tree.Used = 65_536
	want.Active.Tree.Name = c.blockRef().Name
	want.Active.Inodes = 1
	f.wantInfo(c.what+": the first fsinfo", got, &want)
	if got.Writer == (fsinfo.ID{}) || got.Attempt == (fsinfo.ID{}) {
		c.b.t.Errorf("%s: the writer or the attempt of the first fsinfo is zero (ADR 0067 §4)", c.what)
	}

	root := f.rootDirectory(got.Active)
	var record inode.Record
	record.Generation = root.Generation
	record.Type = vfs.TypeDir
	record.Mode = 0o755
	record.UID = c.o.UID
	record.GID = c.o.GID
	record.ATime = got.Time
	record.MTime = got.Time
	record.CTime = got.Time
	record.BTime = got.Time
	record.Change = 1
	record.NLink = 2
	record.Parent = 1
	if root != record || root.Generation == 0 {
		c.b.t.Errorf("%s: the root directory is\n%+v, want\n%+v and a generation that is not 0 (ADR 0067 §6)", c.what, root, record)
	}
	return got, root
}

// rootDirectory reads record 1 as a mount does: through the block layer.
func (f *filesystem) rootDirectory(at inode.FileRecord) inode.Record {
	f.t.Helper()
	layer, err := block.New(block.Options{Objects: f.store, Sealer: f.sealer})
	if err != nil {
		f.t.Fatalf("a block layer for this test: %v (ADR 0063 §2)", err)
	}
	defer layer.Close()
	layout, err := tree.DataLayout(f.sealer.Config().MaxChunk)
	if err != nil {
		f.t.Fatalf("DataLayout = %v, want nil (ADR 0064 §9)", err)
	}
	codec, err := inode.NewCodec(layout)
	if err != nil {
		f.t.Fatalf("NewCodec = %v, want nil (ADR 0065 §12)", err)
	}
	file, err := inode.NewFile(layer, codec)
	if err != nil {
		f.t.Fatalf("NewFile = %v, want nil (ADR 0065 §12)", err)
	}
	record, err := volume.RootDirectory(f.ctx, file, codec, at)
	if err != nil {
		f.t.Fatalf("RootDirectory of a new filesystem = %v, want a record (ADR 0067 §6)", err)
	}
	return record
}

// outcome is what a read says about the write before it (ADR 0067 §6).
type outcome int

const (
	foundOurs outcome = iota
	foundAnother
	foundNothing
	foundNoAnswer
)

// runFound is what the read of number read finds. set runs after the write before it. err
// is the error of a read that decides nothing, once the run has ended.
type runFound struct {
	what string
	is   outcome
	set  func(c *creation, read int)
	err  func(c *creation) error
}

// lastWrite is the body of the last write of this key that the run has sent.
func (c *creation) lastWrite(key string) []byte {
	c.b.t.Helper()
	bodies := c.s.writesOf(key)
	if len(bodies) == 0 {
		c.b.t.Fatalf("%s: this run has not written %s", c.what, key)
	}
	return bodies[len(bodies)-1]
}

// configUnread is the error of a read of strata-config that failed.
func configUnread(cause error) error {
	return &readError{theName + ": strata-config cannot be read: " + cause.Error(), cause}
}

// configFinds are what a read of strata-config can find.
func configFinds() []runFound {
	return []runFound{
		{what: "the bytes of this run", is: foundOurs, set: func(c *creation, _ int) {
			c.b.store.set(configKey, c.lastWrite(configKey))
		}},
		{what: "another strata-config", is: foundAnother, set: func(c *creation, _ int) {
			c.b.store.set(configKey, c.b.newConfig(maxChunk))
		}},
		{what: "1,025 bytes", is: foundAnother, set: func(c *creation, _ int) {
			own := c.lastWrite(configKey)
			c.b.store.set(configKey, slices.Concat(own, make([]byte, 1025-len(own))))
		}},
		{what: "no object", is: foundNothing, set: func(c *creation, _ int) { c.b.store.remove(configKey) }},
		{what: "an error", is: foundNoAnswer, set: func(c *creation, read int) {
			c.s.scriptReadAt(read, readScript{err: errFailed})
		}, err: func(*creation) error { return configUnread(errFailed) }},
	}
}

// fsinfoFinds are what a read of fsinfo can find. strata-config must be stored.
func fsinfoFinds() []runFound {
	other := func(what string, payload func(c *creation) []byte) runFound {
		return runFound{what: what, is: foundAnother, set: func(c *creation, _ int) {
			c.f = c.b.filesystem()
			c.f.putPayload(payload(c))
		}}
	}
	all := []runFound{
		{what: "the attempt", is: foundOurs, set: func(c *creation, _ int) {
			c.b.store.set(fsinfoKey, c.lastWrite(fsinfoKey))
		}},
		other("another writer with epoch 1", func(c *creation) []byte { return c.f.encode(c.f.info(1)) }),
		other("another writer with epoch 7", func(c *creation) []byte { return c.f.encode(c.f.info(7)) }),
		other("level 2", func(c *creation) []byte { return atLevel(c.f.encode(c.f.info(1)), 2, 0xaa, 0xbb) }),
		other("level 2 with a rest that does not decode", func(c *creation) []byte {
			return atLevel(noWindow(c.f.encode(c.f.info(1))), 2, 0xaa)
		}),
		other("the attempt at level 2", func(c *creation) []byte {
			return atLevel(c.f.encode(c.f.opened(c.lastWrite(fsinfoKey))), 2)
		}),
		{what: "no object", is: foundNothing, set: func(c *creation, _ int) { c.b.store.remove(fsinfoKey) }},
	}
	for _, x := range faults() {
		all = append(all, runFound{what: x.what, is: foundNoAnswer, set: func(c *creation, _ int) {
			c.f = c.b.filesystem()
			x.set(c.f, c.f.info(5), 0)
		}, err: func(c *creation) error { return c.f.readErrorOf(&x) }})
	}
	return all
}

// runStep has the numbers of the texts for one of the two conditional writes (ADR 0067 §6).
type runStep struct {
	another, nothing, noAnswer, late, unsupported int
}

var (
	configStep = runStep{another: 12, nothing: 13, noAnswer: 14, late: 15, unsupported: 16}
	fsinfoStep = runStep{another: 18, nothing: 19, noAnswer: 20, late: 21, unsupported: 22}
)

// afterWrite is what follows the conditional write with this reply, if no Put does. It is
// false if the creation goes on.
func (s runStep) afterWrite(c *creation, w reply, x runFound) (runStop, bool) {
	switch {
	case x.is == foundOurs:
		return runStop{}, false
	case x.is == foundAnother:
		return stopped(s.another), true
	case x.is == foundNoAnswer:
		return stopped(s.noAnswer, slices.Concat(w.errs, []error{x.err(c)})...), true
	case slices.Contains(w.errs, err501):
		return stopped(s.unsupported), true
	}
	return stopped(s.nothing, w.errs...), true
}

// afterPut is what follows the Put of the flag with this reply.
func (s runStep) afterPut(c *creation, w reply, x runFound) (runStop, bool) {
	switch {
	case x.is == foundOurs:
		return runStop{}, false
	case x.is == foundAnother && len(w.errs) == 0:
		return stopped(s.another).afterAPut(), true
	}
	why := slices.Concat([]error{err501}, w.errs)
	if x.is == foundNoAnswer {
		why = append(why, x.err(c))
	}
	return stopped(s.late, why...), true
}
