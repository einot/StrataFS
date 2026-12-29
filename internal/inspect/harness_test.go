package inspect_test

// Tests of internal/inspect, written from ADR 0070 without the implementation. This file has the
// harness:
//
//   - bucket, the objects of a filesystem in memory, with faults and a record of the requests;
//   - reading and writing, the two ways to it. inspect gets a reading, which has only the methods of
//     inspect.Bucket. What a test writes goes through a writing, which has no faults and no record;
//   - view, the stored state as a test reads it;
//   - stock, which changes the stored state by hand, also to one that strata never makes;
//   - run, which runs a check and judges what holds for every check.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/inspect"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/tree"
	"strata/internal/vfs"
	"strata/internal/volume"
)

const (
	// chunkSize is the length of a chunk in every filesystem here, the least that one can have.
	chunkSize = 4096

	// limit ends each wait for something that must happen.
	limit = 60 * time.Second

	bucketName = "test:bucket"
	configKey  = "strata-config"
	fsinfoKey  = "fsinfo"

	ownerUID = 501
	ownerGID = 20
)

// The texts that ADR 0070 pins.
const (
	goneText    = text("the block is gone, and the filesystem has changed here since the check began; run it again")
	changedText = text("the block is damaged, and the filesystem has changed here since the check began; run it again")
	soundText   = text("this block could not be read at first, and can be read now, so what is below it was not checked; run it again")
	listsText   = text("the filesystem names more chunks than this check can compare; with more memory it can compare more")
	tableText   = text("the filesystem has more objects than this check can hold, so their names were not judged; with more memory it can judge them")
	tablesText  = text("the filesystem has snapshots, which this release of strata does not know")
)

// text is an error that a finding must have word by word.
type text string

func (t text) Error() string { return string(t) }

// rule is an error that a finding must have by the rule that is broken. One field is set.
type rule struct {
	tree   tree.Rule
	dir    dir.Rule
	record inode.Rule
}

func (r rule) Error() string {
	return fmt.Sprintf("the broken rule %+v", struct{ T, D, R any }{r.tree, r.dir, r.record})
}

func (r rule) fits(err error) bool {
	var inTree *tree.MalformedError
	var inDir *dir.MalformedError
	var inRecord *inode.RecordError
	switch {
	case r.tree != 0:
		return errors.Is(err, tree.ErrMalformed) && errors.As(err, &inTree) && inTree.Rule == r.tree
	case r.dir != 0:
		return errors.Is(err, dir.ErrMalformed) && errors.As(err, &inDir) && inDir.Rule == r.dir
	}
	return errors.Is(err, inode.ErrDamaged) && errors.As(err, &inRecord) && inRecord.Rule == r.record
}

// newerLevel is an error that a finding must have as a *fsinfo.LevelError of this level.
type newerLevel uint32

func (l newerLevel) Error() string {
	return fmt.Sprintf("a *fsinfo.LevelError of the level %d", uint32(l))
}

func (l newerLevel) fits(err error) bool {
	var level *fsinfo.LevelError
	return errors.As(err, &level) && level.Level == uint32(l)
}

var (
	errStore = errors.New("the store of this test fails")
	errOther = errors.New("the store of this test fails in another way")
)

// anyEpoch is for a finding whose epoch the ADR does not settle.
const anyEpoch = math.MaxUint64

func must(t testing.TB, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("the test itself failed, in %s: %v", what, err)
	}
}

func quiet() *slog.Logger { return slog.New(slog.DiscardHandler) }

// content is n bytes of which none is 0. Another seed gives other bytes, and no two chunks are equal.
func content(seed uint64, n int) []byte {
	r := rand.New(rand.NewPCG(seed, 70))
	p := make([]byte, n)
	for i := range p {
		p[i] = byte(r.IntN(255)) + 1
	}
	return p
}

// The verbs of a request.
const (
	verbGet  = "Get"
	verbETag = "GetWithETag"
	verbHead = "Head"
	verbList = "List"
)

// request is a request of inspect. key is the prefix for a List, and after and max are only for one.
type request struct {
	verb, key string
	after     string
	max       int
}

func (r request) isGet() bool { return r.verb == verbGet || r.verb == verbETag }

func (r request) isBlock() bool {
	return r.isGet() && (strings.HasPrefix(r.key, "b/") || strings.HasPrefix(r.key, "m/"))
}

// answer changes what the bucket would answer to a Get or a GetWithETag.
type answer func(p []byte, err error) ([]byte, error)

func asSound(p []byte, err error) ([]byte, error) { return p, err }

func asMissing([]byte, error) ([]byte, error) { return nil, store.ErrNotFound }

func asDamaged(p []byte, err error) ([]byte, error) { return damaged(p), err }

func asNewer(p []byte, err error) ([]byte, error) { return newerBody(4)(p), err }

func asError(e error) answer {
	return func([]byte, error) ([]byte, error) { return nil, e }
}

// damaged changes one byte in the middle. The first byte stays, unless there is only one.
func damaged(p []byte) []byte {
	q := bytes.Clone(p)
	if len(q) > 0 {
		q[len(q)/2] ^= 0x40
	}
	return q
}

// newerBody gives a body this block version, and changes a byte of the rest too (ADR 0073 §5).
func newerBody(version byte) func([]byte) []byte {
	return func(p []byte) []byte {
		q := bytes.Clone(p)
		q[0] = version
		q[len(q)-1] ^= 1
		return q
	}
}

// firstByte changes only the first byte of a body.
func firstByte(version byte) func([]byte) []byte {
	return func(p []byte) []byte {
		q := bytes.Clone(p)
		q[0] = version
		return q
	}
}

// bucket is the objects of a filesystem in memory.
type bucket struct {
	t testing.TB

	// secret is the key of the filesystem, or nil.
	secret []byte

	// noETag says that a GetWithETag gives no ETag. hidden are keys that a List of inspect leaves out, and a
	// Get still finds. A test sets both before it opens the filesystem.
	noETag bool
	hidden map[string]bool

	mu       sync.Mutex
	objects  map[string][]byte
	requests []request
	on       func(ctx context.Context, r request) error
	scripts  map[string][]answer
}

// hook makes each request of inspect call on before it is answered, with no lock held. An error of on is the
// answer. nil ends that.
func (b *bucket) hook(on func(ctx context.Context, r request) error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.on = on
}

// higherFirst gives a hook that holds the first get of low until high was asked for and a short time has passed, so that
// high is answered first. It holds it no longer than wait. isFirst says that high came first.
func higherFirst(low, high string, wait time.Duration) (on func(ctx context.Context, r request) error, isFirst func() bool) {
	asked := make(chan struct{})
	var once sync.Once
	var isHeld, first atomic.Bool
	on = func(ctx context.Context, r request) error {
		switch {
		case !r.isGet():
		case r.key == high:
			once.Do(func() { close(asked) })
		case r.key == low && !isHeld.Swap(true):
			select {
			case <-asked:
				first.Store(true)
				time.Sleep(20 * time.Millisecond)
			case <-time.After(wait):
			case <-ctx.Done():
			}
		}
		return nil
	}
	return on, first.Load
}

// script gives the answers to the next gets of a key, one after the other. The last one stays.
func (b *bucket) script(key string, answers ...answer) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.scripts == nil {
		b.scripts = make(map[string][]answer)
	}
	b.scripts[key] = answers
}

// begin notes a request, and gives the error that is its answer.
func (b *bucket) begin(ctx context.Context, r request) error {
	b.mu.Lock()
	b.requests = append(b.requests, r)
	on := b.on
	b.mu.Unlock()
	if on != nil {
		if err := on(ctx, r); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// scripted is the next answer for a key.
func (b *bucket) scripted(key string) answer {
	b.mu.Lock()
	defer b.mu.Unlock()
	answers := b.scripts[key]
	if len(answers) == 0 {
		return asSound
	}
	if len(answers) > 1 {
		b.scripts[key] = answers[1:]
	}
	return answers[0]
}

// seen gives the requests since the last call.
func (b *bucket) seen() []request {
	b.mu.Lock()
	defer b.mu.Unlock()
	requests := b.requests
	b.requests = nil
	return requests
}

// gets is how many gets of this key are among the requests.
func gets(requests []request, key string) int {
	n := 0
	for _, r := range requests {
		if r.isGet() && r.key == key {
			n++
		}
	}
	return n
}

func (b *bucket) object(key string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p, ok := b.objects[key]
	if !ok {
		return nil, fmt.Errorf("get %s: %w", key, store.ErrNotFound)
	}
	return bytes.Clone(p), nil
}

func (b *bucket) put(key string, p []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.objects[key] = append([]byte{}, p...)
}

// change gives an object other bytes, or removes it for nil. repair puts the old ones back.
func (b *bucket) change(key string, change func([]byte) []byte) (repair func()) {
	b.t.Helper()
	old, err := b.object(key)
	must(b.t, "a change of the object "+key, err)
	if p := change(old); p != nil {
		b.put(key, p)
	} else {
		b.mu.Lock()
		delete(b.objects, key)
		b.mu.Unlock()
	}
	return func() { b.put(key, old) }
}

// lose removes an object.
func (b *bucket) lose(key string) (repair func()) {
	b.t.Helper()
	return b.change(key, func([]byte) []byte { return nil })
}

// empty removes every object.
func (b *bucket) empty() {
	b.mu.Lock()
	defer b.mu.Unlock()
	clear(b.objects)
}

// snapshot is a copy of all objects.
func (b *bucket) snapshot() map[string][]byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return maps.Clone(b.objects)
}

func etagOf(p []byte) string {
	sum := sha256.Sum256(p)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// etag is what a GetWithETag gives for this body.
func (b *bucket) etag(p []byte) string {
	if b.noETag {
		return ""
	}
	return etagOf(p)
}

func (b *bucket) head(key string) (store.ObjectInfo, error) {
	p, err := b.object(key)
	if err != nil {
		return store.ObjectInfo{}, err
	}
	return store.ObjectInfo{Key: key, Size: int64(len(p)), ETag: etagOf(p)}, nil
}

func (b *bucket) list(prefix, after string, max int) []store.ObjectInfo {
	b.mu.Lock()
	defer b.mu.Unlock()
	var infos []store.ObjectInfo
	for key, p := range b.objects {
		if strings.HasPrefix(key, prefix) && key > after {
			infos = append(infos, store.ObjectInfo{Key: key, Size: int64(len(p))})
		}
	}
	slices.SortFunc(infos, func(x, y store.ObjectInfo) int { return strings.Compare(x.Key, y.Key) })
	if max > 0 && len(infos) > max {
		infos = infos[:max]
	}
	for i := range infos {
		infos[i].ETag = etagOf(b.objects[infos[i].Key])
	}
	return infos
}

// reading has only the methods of inspect.Bucket (ADR 0070 §11, test 13).
type reading struct{ b *bucket }

var _ inspect.Bucket = reading{}

func (r reading) Name() string { return bucketName }

func (r reading) read(ctx context.Context, verb, key string) ([]byte, error) {
	if err := r.b.begin(ctx, request{verb: verb, key: key}); err != nil {
		return nil, err
	}
	return r.b.scripted(key)(r.b.object(key))
}

func (r reading) Get(ctx context.Context, key string) ([]byte, error) {
	return r.read(ctx, verbGet, key)
}

func (r reading) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	p, err := r.read(ctx, verbETag, key)
	if err != nil {
		return nil, "", err
	}
	return p, r.b.etag(p), nil
}

func (r reading) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	if err := r.b.begin(ctx, request{verb: verbHead, key: key}); err != nil {
		return store.ObjectInfo{}, err
	}
	return r.b.head(key)
}

func (r reading) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	if err := r.b.begin(ctx, request{verb: verbList, key: prefix, after: after, max: max}); err != nil {
		return nil, err
	}
	infos := r.b.list(prefix, after, max)
	return slices.DeleteFunc(infos, func(i store.ObjectInfo) bool { return r.b.hidden[i.Key] }), nil
}

// writing is a volume.Objects over the same objects.
type writing struct{ b *bucket }

var _ volume.Objects = writing{}

func (w writing) Name() string { return bucketName }

func (w writing) Get(ctx context.Context, key string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return w.b.object(key)
}

func (w writing) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	p, err := w.Get(ctx, key)
	if err != nil {
		return nil, "", err
	}
	return p, w.b.etag(p), nil
}

func (w writing) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return store.ObjectInfo{}, err
	}
	return w.b.head(key)
}

func (w writing) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return w.b.list(prefix, after, max), nil
}

func (w writing) Put(ctx context.Context, key string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w.b.put(key, data)
	return nil
}

func (w writing) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	w.b.mu.Lock()
	defer w.b.mu.Unlock()
	old, ok := w.b.objects[key]
	if ok != (etag != "") || ok && etagOf(old) != etag {
		return "", fmt.Errorf("put %s: %w", key, store.ErrPrecondition)
	}
	w.b.objects[key] = append([]byte{}, data...)
	return etagOf(data), nil
}

func newKey(t testing.TB, secret []byte) *seal.Key {
	t.Helper()
	key, err := seal.NewKey(secret)
	must(t, "NewKey", err)
	return key
}

// secretOf is a key of 32 bytes.
func secretOf(first byte) []byte {
	p := bytes.Repeat([]byte{7}, 32)
	p[0] = first
	return p
}

// newBucket is a bucket with a new filesystem, encrypted if secret is not nil. A creation gives only compression
// none (ADR 0073 §19), so sealAgain makes one with deflate.
func newBucket(t testing.TB, secret []byte, compression seal.Compression) *bucket {
	t.Helper()
	b := &bucket{t: t, secret: secret, objects: make(map[string][]byte)}
	o := volume.CreateOptions{Objects: writing{b}, Encrypted: secret != nil, MaxChunk: chunkSize,
		UID: ownerUID, GID: ownerGID, Label: "test"}
	var key *seal.Key
	if secret != nil {
		key = newKey(t, secret)
	}
	ctx := context.Background()
	c, err := volume.JudgeCreation(ctx, o, key)
	must(t, "JudgeCreation", err)
	_, err = c.Run(ctx, key)
	must(t, "Creation.Run", err)
	if compression == seal.CompressionDeflate {
		b.sealAgain(compression)
	}
	return b
}

// sealAgain gives a new filesystem a strata-config with this compression, and seals its fsinfo and its one block for
// that. The compression of a filesystem never changes, so its strata-config is another one, with another id.
func (b *bucket) sealAgain(compression seal.Compression) {
	b.t.Helper()
	b.wantThree("before it was sealed again")
	v := b.volume()
	info, old := *v.Info(), v.Sealer()

	var config []byte
	var sealer seal.Sealer
	var err error
	if b.secret != nil {
		config, err = seal.NewKeyedConfig(chunkSize, compression, newKey(b.t, b.secret))
		must(b.t, "NewKeyedConfig", err)
		sealer, err = seal.UnlockKeyed(config, newKey(b.t, b.secret))
		must(b.t, "UnlockKeyed", err)
	} else {
		config, err = seal.NewPlainConfig(chunkSize, compression)
		must(b.t, "NewPlainConfig", err)
		sealer, err = seal.UnlockPlain(config)
		must(b.t, "UnlockPlain", err)
	}

	was := refOf(seal.KindInodeFile, info.Active.Tree.Name)
	stored, err := b.object(was.Key())
	must(b.t, "the block of the inode file", err)
	plaintext, err := old.Open(was.Kind, was.Name, stored)
	must(b.t, "Open of the block of the inode file", err)
	name, err := sealer.Name(was.Kind, plaintext)
	must(b.t, "Name of the block of the inode file", err)
	body, err := sealer.Seal(was.Kind, plaintext, name)
	must(b.t, "Seal of the block of the inode file", err)
	info.Active.Tree.Name = name
	payload, err := info.Encode()
	must(b.t, "Encode of an fsinfo", err)
	object, err := sealer.SealFsinfo(payload)
	must(b.t, "SealFsinfo", err)

	// In a plain filesystem the block keeps its name, so the old object goes before the new one comes.
	b.lose(was.Key())
	b.put(refOf(was.Kind, name).Key(), body)
	b.put(fsinfoKey, object)
	b.put(configKey, config)
	b.wantThree("after it was sealed again")
	if got := b.volume().Sealer().Config().Compression; got != compression {
		b.t.Fatalf("the test itself failed: the filesystem has the compression %v, want %v", got, compression)
	}
}

// wantThree checks that the bucket holds what a new filesystem has: strata-config, one block and fsinfo.
func (b *bucket) wantThree(when string) {
	b.t.Helper()
	if n := len(b.snapshot()); n != 3 {
		b.t.Fatalf("the test itself failed: a new filesystem has %d objects %s, want 3", n, when)
	}
}

// plainBucket is a plain filesystem that build has changed once.
func plainBucket(t testing.TB, build func(*stock)) *bucket {
	t.Helper()
	b := newBucket(t, nil, seal.CompressionNone)
	b.edit(build)
	return b
}

// volume opens the filesystem as a mount does, past all faults.
func (b *bucket) volume() *volume.Volume {
	b.t.Helper()
	o := volume.Options{Objects: writing{b}, Label: "test", Log: quiet()}
	if b.secret != nil {
		o.Encrypted, o.Key = true, newKey(b.t, b.secret)
	}
	v, err := volume.Open(context.Background(), o)
	must(b.t, "volume.Open", err)
	return v
}

func (b *bucket) epoch() uint64 {
	b.t.Helper()
	return b.volume().Info().Epoch
}

// advance stores the same root n times. With more than 16, the root that was active leaves fsinfo.
func (b *bucket) advance(n int) {
	b.t.Helper()
	v := b.volume()
	for range n {
		must(b.t, "Swap", v.Swap(context.Background(), v.Info().Active, v.Info().Change+1))
	}
}

// putInfo stores an fsinfo with this change. patch can be nil, and changes the payload.
func (b *bucket) putInfo(change func(*fsinfo.Info), patch func(payload []byte)) {
	b.t.Helper()
	v := b.volume()
	i := *v.Info()
	i.Retained = slices.Clone(i.Retained)
	change(&i)
	payload, err := i.Encode()
	must(b.t, "Encode of an fsinfo", err)
	if patch != nil {
		patch(payload)
	}
	object, err := v.Sealer().SealFsinfo(payload)
	must(b.t, "SealFsinfo", err)
	b.put(fsinfoKey, object)
}

// view reads the active state of the filesystem, past all faults.
type view struct {
	t          testing.TB
	ctx        context.Context
	sealer     seal.Sealer
	layer      *block.Layer
	codec      inode.Codec
	inodes     *inode.File
	trees      *tree.Trees
	inodeTrees *tree.Trees
	dirs       *dir.Dirs
	at         inode.FileRecord
}

func (b *bucket) viewOf(v *volume.Volume) *view {
	b.t.Helper()
	w := &view{t: b.t, ctx: context.Background(), sealer: v.Sealer(), at: v.Info().Active}
	var err error
	w.layer, err = block.New(block.Options{Objects: writing{b}, Sealer: w.sealer})
	must(b.t, "block.New", err)
	b.t.Cleanup(w.layer.Close)
	layout, err := tree.DataLayout(chunkSize)
	must(b.t, "DataLayout", err)
	w.trees, err = tree.New(w.layer, layout)
	must(b.t, "tree.New", err)
	w.inodeTrees, err = tree.New(w.layer, tree.InodeFileLayout())
	must(b.t, "tree.New for the inode file", err)
	w.dirs, err = dir.New(w.layer, w.sealer)
	must(b.t, "dir.New", err)
	w.codec, err = inode.NewCodec(layout)
	must(b.t, "NewCodec", err)
	w.inodes, err = inode.NewFile(w.layer, w.codec)
	must(b.t, "NewFile", err)
	return w
}

func (b *bucket) view() *view {
	b.t.Helper()
	return b.viewOf(b.volume())
}

func (v *view) record(n inode.Number) inode.Record {
	v.t.Helper()
	raw, err := v.inodes.Read(v.ctx, v.at, n)
	must(v.t, "File.Read", err)
	state, r, err := v.codec.Judge(n, &raw)
	must(v.t, "Judge", err)
	if state != inode.StateUsed {
		v.t.Fatalf("the stored state has no object %d, and the test needs it", n)
	}
	return r
}

// place is a block with where it is.
type place struct {
	inode       inode.Number // 0 for the inode file
	ref         block.Ref
	off, length uint64 // both 0 for a directory
}

func (p place) key() string { return p.ref.Key() }

// finding is the finding of this place.
func (p place) finding(kind inspect.Kind, epoch uint64, err error) inspect.Finding {
	return inspect.Finding{Kind: kind, Epoch: epoch, Inode: p.inode, Ref: p.ref, Offset: p.off, Length: p.length, Err: err}
}

func (v *view) walk(n inode.Number, trees *tree.Trees, root tree.Root) (nodes, leaves []place) {
	v.t.Helper()
	err := trees.Walk(v.ctx, root, 0, func(i tree.Item) (bool, error) {
		p := place{n, i.Ref, i.Off, i.Span}
		switch {
		case i.Err != nil:
			return false, i.Err
		case i.Node:
			nodes = append(nodes, p)
		case i.Ref != block.Ref{}:
			leaves = append(leaves, p)
		}
		return true, nil
	})
	must(v.t, "Walk of a file", err)
	return nodes, leaves
}

// file gives the nodes and the chunks of a file or a symlink, in the order of the file.
func (v *view) file(n inode.Number) (nodes, chunks []place) {
	v.t.Helper()
	return v.walk(n, v.trees, v.record(n).Tree)
}

// inodeFile gives the nodes and the blocks of the inode file.
func (v *view) inodeFile() (nodes, blocks []place) {
	v.t.Helper()
	return v.walk(0, v.inodeTrees, v.at.Tree)
}

func refOf(kind seal.Kind, name seal.Name) block.Ref { return block.Ref{Kind: kind, Name: name} }

// topEntry is the child with this index of the top node of the inode file, read without a judgement of the child.
func (v *view) topEntry(index int) place {
	v.t.Helper()
	root := v.at.Tree
	p, err := v.layer.Fetch(v.ctx, refOf(seal.KindIndirect, root.Name))
	must(v.t, "Fetch of the top node of the inode file", err)
	top, err := tree.InodeFileLayout().DecodeNode(p, tree.Expect{Level: int(root.Depth) - 1, Span: root.Size, Last: true, Top: true})
	must(v.t, "DecodeNode of the inode file", err)
	kind, off := seal.KindIndirect, uint64(0)
	if root.Depth == 1 {
		kind = seal.KindInodeFile
	}
	for i := range index {
		off += top.Entry(i).Span
	}
	return place{0, refOf(kind, top.Entry(index).Name), off, top.Entry(index).Span}
}

// directory gives the nodes and the leaves of a directory.
func (v *view) directory(n inode.Number) (nodes, leaves []place) {
	v.t.Helper()
	err := v.dirs.Walk(v.ctx, v.record(n).Dir, func(i dir.Item) (bool, error) {
		if i.Err != nil {
			return false, i.Err
		}
		p := place{inode: n, ref: i.Ref}
		if i.Level == 0 {
			leaves = append(leaves, p)
			return false, nil
		}
		nodes = append(nodes, p)
		return true, nil
	})
	must(v.t, "Walk of a directory", err)
	return nodes, leaves
}

func (v *view) node(n inode.Number) place {
	v.t.Helper()
	nodes, _ := v.file(n)
	return at(v.t, "a node of a file", nodes, 0)
}

func (v *view) chunk(n inode.Number, i int) place {
	v.t.Helper()
	_, chunks := v.file(n)
	return at(v.t, "a chunk", chunks, i)
}

func (v *view) dirNode(n inode.Number) place {
	v.t.Helper()
	nodes, _ := v.directory(n)
	return at(v.t, "a node of a directory", nodes, 0)
}

func (v *view) leaf(n inode.Number, i int) place {
	v.t.Helper()
	_, leaves := v.directory(n)
	return at(v.t, "a leaf of a directory", leaves, i)
}

func (v *view) inodeBlock(i int) place {
	v.t.Helper()
	_, blocks := v.inodeFile()
	return at(v.t, "a block of the inode file", blocks, i)
}

func at(t testing.TB, what string, places []place, i int) place {
	t.Helper()
	if i >= len(places) {
		t.Fatalf("the test needs %s with the index %d, and there are %d", what, i, len(places))
	}
	return places[i]
}

// stock is the stored state while a test changes it by hand.
type stock struct {
	*view
	raws    map[inode.Number]inode.Raw
	patches []patch
	blocks  []tree.Block

	// reshape can give the inode file another tree, and total other totals. Both can be nil. A state
	// with reshape cannot be edited again.
	reshape func(top tree.Root) tree.Root
	total   func(*inode.FileRecord)
}

// patch changes the bytes of a record after Edit. Nothing judges the result.
type patch struct {
	n     inode.Number
	patch func(raw []byte)
}

// edit changes the stored state, and stores a point.
func (b *bucket) edit(change func(*stock)) {
	b.t.Helper()
	v := b.volume()
	s := &stock{view: b.viewOf(v), raws: make(map[inode.Number]inode.Raw)}
	change(s)

	var changed []inode.Changed
	for _, n := range slices.Sorted(maps.Keys(s.raws)) {
		changed = append(changed, inode.Changed{Number: n, Raw: s.raws[n]})
	}
	e, objects, total, err := s.inodes.Edit(s.ctx, s.at, changed)
	must(b.t, "File.Edit", err)
	for _, p := range s.patches {
		off := uint64(p.n) % inode.PerBlock * inode.Size
		p.patch(s.blockOf(&e, uint64(p.n)/inode.PerBlock)[off : off+inode.Size])
	}
	top, blocks, err := s.inodeTrees.Splice(s.ctx, s.at.Tree, e)
	must(b.t, "Splice of the inode file", err)
	s.blocks = append(s.blocks, blocks...)
	if s.reshape != nil {
		top = s.reshape(top)
	}
	for _, made := range s.blocks {
		must(b.t, "Store of a block", s.layer.Store(s.ctx, made.Ref, made.Plaintext))
	}
	root := inode.FileRecord{Tree: top, Inodes: objects, Bytes: total}
	if s.total != nil {
		s.total(&root)
	}
	must(b.t, "Swap", v.Swap(s.ctx, root, v.Info().Change+1))
}

// blockOf is the content of a block of the inode file in e, which changes it from now on.
func (s *stock) blockOf(e *tree.Edit, index uint64) []byte {
	s.t.Helper()
	i, ok := slices.BinarySearchFunc(e.Chunks, index, func(c tree.Chunk, index uint64) int { return cmp.Compare(c.Index, index) })
	if !ok {
		stored, err := s.inodes.ReadBlock(s.ctx, s.at, index)
		must(s.t, "ReadBlock", err)
		var p []byte
		for i := range stored {
			p = append(p, stored[i][:]...)
		}
		e.Chunks = slices.Insert(e.Chunks, i, tree.Chunk{Index: index, Data: p})
	}
	return e.Chunks[i].Data
}

// put gives n this record, whatever it had.
func (s *stock) put(n inode.Number, r inode.Record) {
	s.t.Helper()
	raw, err := s.codec.Allocate(n, new(inode.Raw), r)
	must(s.t, fmt.Sprintf("Allocate of %d", n), err)
	s.raws[n] = raw
}

// free makes the record of n free.
func (s *stock) free(n inode.Number) { s.raws[n] = inode.Raw{} }

func (s *stock) patchRecord(n inode.Number, change func(raw []byte)) {
	s.patches = append(s.patches, patch{n, change})
}

// newRecord is a sound record of an object with one name, or of an empty directory.
func newRecord(t vfs.FileType) inode.Record {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC).UnixNano()
	r := inode.Record{Generation: inode.NewGeneration(), Type: t, Mode: 0o644, UID: ownerUID, GID: ownerGID, ATime: at, MTime: at,
		CTime: at, BTime: at, Change: 1, NLink: 1}
	if t == vfs.TypeDir {
		r.Mode, r.NLink = 0o755, 2
	}
	return r
}

// add makes a block of this plaintext, which nothing judges.
func (s *stock) add(kind seal.Kind, plaintext []byte) block.Ref {
	s.t.Helper()
	r, err := s.layer.Name(kind, plaintext)
	must(s.t, "Name of a block", err)
	s.blocks = append(s.blocks, tree.Block{Ref: r, Plaintext: plaintext})
	return r
}

// plaintext is that of a block that this edit made.
func (s *stock) plaintext(r block.Ref) []byte {
	s.t.Helper()
	i := slices.IndexFunc(s.blocks, func(b tree.Block) bool { return b.Ref == r })
	if i < 0 {
		s.t.Fatalf("this edit did not make the block %s, and the test needs it", r.Key())
	}
	return bytes.Clone(s.blocks[i].Plaintext)
}

// patchBlock makes a block like one of this edit with another byte, and gives its name.
func (s *stock) patchBlock(kind seal.Kind, name seal.Name, offset int, value byte) seal.Name {
	s.t.Helper()
	p := s.plaintext(block.Ref{Kind: kind, Name: name})
	p[offset] = value
	return s.add(kind, p).Name
}

// tree makes the tree of a file or a symlink with this content.
func (s *stock) tree(p []byte) tree.Root {
	s.t.Helper()
	if len(p) == 0 {
		return tree.Root{}
	}
	e := tree.Edit{Size: uint64(len(p))}
	for part := range slices.Chunk(bytes.Clone(p), chunkSize) {
		e.Chunks = append(e.Chunks, tree.Chunk{Index: uint64(len(e.Chunks)), Data: part})
	}
	root, blocks, err := s.trees.Splice(s.ctx, tree.Root{}, e)
	must(s.t, "Splice of a file", err)
	s.blocks = append(s.blocks, blocks...)
	return root
}

// putFile makes a regular file with this tree and this number of names.
func (s *stock) putFile(n inode.Number, root tree.Root, names uint32) {
	s.t.Helper()
	r := newRecord(vfs.TypeReg)
	r.Tree, r.NLink = root, names
	s.put(n, r)
}

func (s *stock) putLink(n inode.Number, target string) {
	s.t.Helper()
	r := newRecord(vfs.TypeLnk)
	r.Tree = s.tree([]byte(target))
	s.put(n, r)
}

// entry is an entry without a cookie, which names gives it.
func entry(name string, n inode.Number, t vfs.FileType) dir.Entry {
	return dir.Entry{Number: uint64(n), Type: t, Name: name}
}

func file(name string, n inode.Number) dir.Entry { return entry(name, n, vfs.TypeReg) }

func folder(name string, n inode.Number) dir.Entry { return entry(name, n, vfs.TypeDir) }

// byCookie sorts names by the cookies that they get in a directory.
func (v *view) byCookie(names ...string) []string {
	slices.SortFunc(names, func(x, y string) int { return cmp.Compare(v.sealer.DirHash(x), v.sealer.DirHash(y)) })
	return names
}

// names makes the tree of a directory.
func (s *stock) names(entries ...dir.Entry) dir.Root {
	s.t.Helper()
	if len(entries) == 0 {
		return dir.Root{}
	}
	var changes []dir.Change
	for _, e := range entries {
		e.Cookie = s.sealer.DirHash(e.Name) << 7
		changes = append(changes, dir.Change{Cookie: e.Cookie, New: e})
	}
	slices.SortFunc(changes, func(x, y dir.Change) int { return cmp.Compare(x.Cookie, y.Cookie) })
	root, blocks, err := s.dirs.Splice(s.ctx, dir.Root{}, changes)
	must(s.t, "Splice of a directory", err)
	s.blocks = append(s.blocks, blocks...)
	return root
}

// rawLeaf makes a directory of one leaf, by ADR 0066 §2. Nothing judges the entries, which have cookies.
func (s *stock) rawLeaf(entries ...dir.Entry) dir.Root {
	s.t.Helper()
	p := []byte{'S', 'D', 'I', 'R', 1, 0, 0, byte(len(entries)), 0, 0, 0, 0, 0, 0, 0, 0}
	var size uint64
	for _, e := range entries {
		p = append(p, rawEntry(e)...)
		size += uint64(e.Size())
	}
	return dir.Root{Size: size, Count: uint32(len(entries)), Name: s.add(seal.KindDirent, p).Name}
}

// rawEntry is an entry as ADR 0066 §2 stores it.
func rawEntry(e dir.Entry) []byte {
	var p []byte
	for shift := 56; shift >= 0; shift -= 8 {
		p = append(p, byte(e.Cookie>>shift))
	}
	for shift := 56; shift >= 0; shift -= 8 {
		p = append(p, byte(e.Number>>shift))
	}
	p = append(p, byte(e.Type), byte(len(e.Name)))
	return append(p, e.Name...)
}

// putDir makes a directory with this content. subdirectories is how many of its entries are directories.
func (s *stock) putDir(n, parent inode.Number, root dir.Root, subdirectories int) {
	s.t.Helper()
	r := newRecord(vfs.TypeDir)
	r.Parent, r.Dir, r.NLink = parent, root, 2+uint32(subdirectories)
	s.put(n, r)
}

func subdirectories(entries []dir.Entry) int {
	n := 0
	for _, e := range entries {
		if e.Type == vfs.TypeDir {
			n++
		}
	}
	return n
}

// directory makes a directory with these entries.
func (s *stock) directory(n, parent inode.Number, entries ...dir.Entry) {
	s.t.Helper()
	s.putDir(n, parent, s.names(entries...), subdirectories(entries))
}

// root gives the root directory these entries, in place of those that it had.
func (s *stock) root(entries ...dir.Entry) {
	s.t.Helper()
	s.rootOf(s.names(entries...), subdirectories(entries))
}

func (s *stock) rootOf(root dir.Root, subdirectories int) {
	s.t.Helper()
	r := s.record(inode.Root)
	r.Dir, r.NLink = root, 2+uint32(subdirectories)
	s.put(inode.Root, r)
}

// entries gives those of the top node of the inode file, which this edit made.
func (s *stock) entries(top tree.Root) []tree.Entry {
	s.t.Helper()
	if top.Depth != 1 {
		s.t.Fatalf("the inode file has the depth %d, and the test needs 1", top.Depth)
	}
	p := s.plaintext(block.Ref{Kind: seal.KindIndirect, Name: top.Name})
	node, err := tree.InodeFileLayout().DecodeNode(p, tree.Expect{Span: top.Size, Last: true, Top: true})
	must(s.t, "DecodeNode of the inode file", err)
	var entries []tree.Entry
	for i := range node.Len() {
		entries = append(entries, node.Entry(i))
	}
	return entries
}

func (s *stock) encode(level int, entries []tree.Entry) seal.Name {
	s.t.Helper()
	p, err := tree.EncodeNode(level, entries)
	must(s.t, "EncodeNode", err)
	return s.add(seal.KindIndirect, p).Name
}

// deepen gives each block of the inode file a node of its own, below one top node. Such a tree is sound, and is
// not on the grid (ADR 0064 §3). So a node of the inode file can go without record 1. The node of the
// block shorts, if there is one, has fewer entries than its parent says.
func (s *stock) deepen(shorts int) func(tree.Root) tree.Root {
	return func(top tree.Root) tree.Root {
		s.t.Helper()
		var above []tree.Entry
		for i, e := range s.entries(top) {
			if e.Hole() {
				s.t.Fatal("the inode file of this test has a hole")
			}
			child := tree.Shape{Used: e.Span, Entries: 1}
			if i == shorts {
				child.Entries = 2
			}
			above = append(above, tree.Entry{Name: s.encode(0, []tree.Entry{e}), Span: e.Span, Child: child})
		}
		top.Name, top.Depth = s.encode(1, above), 2
		return top
	}
}

// cutInodeBlock makes the block with this index one byte too short.
func (s *stock) cutInodeBlock(index int) func(tree.Root) tree.Root {
	return func(top tree.Root) tree.Root {
		s.t.Helper()
		entries := s.entries(top)
		p := s.plaintext(block.Ref{Kind: seal.KindInodeFile, Name: entries[index].Name})
		entries[index].Name = s.add(seal.KindInodeFile, p[:len(p)-1]).Name
		top.Name = s.encode(0, entries)
		return top
	}
}

// longName is a name of 255 bytes.
func longName(i int) string { return fmt.Sprintf("%0255d", i) }

// The objects of rich. bigNames is the least number of names of 255 bytes that need two leaves and a node.
const (
	bigNames = 241

	richInline  inode.Number = 2
	richChunks  inode.Number = 3 // three chunks and a node
	richHoles   inode.Number = 4 // a chunk, a hole and a chunk
	richLink    inode.Number = 5
	richTarget  inode.Number = 6 // a symlink with a chunk
	richEmpty   inode.Number = 7
	richOne     inode.Number = 8 // one chunk, and two names
	richSub     inode.Number = 9 // a directory with one leaf
	richZeros   inode.Number = 10
	richCopy    inode.Number = 11 // the content of richOne
	richInner   inode.Number = 12 // an inline directory in richSub
	richBelow   inode.Number = 13 // two chunks and a node, in richInner
	richBig     inode.Number = 300
	richMany    inode.Number = 301 // all names of richBig
	richObjects              = 15
	richPlaces               = 12 // where a file names a chunk
)

// buildRich makes one of each: the content of test 1 of ADR 0070 §11. The inode file has two blocks.
func buildRich(s *stock) {
	s.t.Helper()
	s.putFile(richInline, s.tree(content(2, 50)), 1)
	s.putFile(richChunks, s.tree(content(3, 2*chunkSize+100)), 1)
	s.putFile(richHoles, s.tree(slices.Concat(content(4, chunkSize), make([]byte, 2*chunkSize), content(5, 100))), 1)
	s.putLink(richLink, "inline")
	s.putLink(richTarget, strings.Repeat("t", 200))
	s.putFile(richEmpty, tree.Root{}, 1)
	s.putFile(richOne, s.tree(content(8, 200)), 2)
	s.putFile(richZeros, tree.Root{Size: chunkSize, Used: chunkSize, Name: s.add(seal.KindData, make([]byte, chunkSize)).Name}, 1)
	s.putFile(richCopy, s.tree(content(8, 200)), 1)
	s.putFile(richBelow, s.tree(content(13, 5000)), 1)
	s.putFile(richMany, s.tree(content(14, 300)), bigNames)
	s.directory(richInner, richSub, file("below", richBelow))
	s.directory(richSub, inode.Root, file("again-"+strings.Repeat("x", 90), richOne), folder("inner", richInner))
	var many []dir.Entry
	for i := range bigNames {
		many = append(many, file(longName(i), richMany))
	}
	s.directory(richBig, inode.Root, many...)
	s.root(richEntries()...)
}

// richEntries are those of the root directory of buildRich.
func richEntries() []dir.Entry {
	return []dir.Entry{file("inline", richInline), file("chunks", richChunks), file("holes", richHoles),
		entry("link", richLink, vfs.TypeLnk), entry("long-link", richTarget, vfs.TypeLnk), file("empty", richEmpty),
		file("one", richOne), folder("sub", richSub), file("zeros", richZeros), file("copy", richCopy), folder("big", richBig)}
}

// openOn opens the filesystem of any inspect.Bucket.
func openOn(t testing.TB, bk inspect.Bucket, secret []byte) (*inspect.Filesystem, inspect.Description, error) {
	t.Helper()
	o := inspect.Options{Bucket: bk, Log: quiet()}
	if secret != nil {
		o.Encrypted, o.Key = true, newKey(t, secret)
		defer func() { must(t, "Destroy of a key", o.Key.Destroy()) }()
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	return inspect.Open(ctx, o)
}

func mustOpenOn(t testing.TB, bk inspect.Bucket, secret []byte) *inspect.Filesystem {
	t.Helper()
	f, _, err := openOn(t, bk, secret)
	if err != nil || f == nil {
		t.Fatalf("Open = %p, %v, want a filesystem and nil (ADR 0070 §4)", f, err)
	}
	return f
}

// open opens the filesystem, and forgets the requests of that.
func (b *bucket) open() *inspect.Filesystem {
	b.t.Helper()
	f := mustOpenOn(b.t, reading{b}, b.secret)
	b.seen()
	return f
}

// outcome is what a check gave.
type outcome struct {
	findings []inspect.Finding
	result   inspect.Result
	err      error
	progress []inspect.Progress
}

// atBegin calls do at the first begin of a step (ADR 0070 §3, Progress).
func atBegin(step inspect.Step, do func()) func(inspect.Progress) {
	return func(p inspect.Progress) {
		if p.Step == step && p.Pass == 1 && p.Done == 0 {
			do()
		}
	}
}

// check opens the filesystem and checks it.
func (b *bucket) check(o inspect.CheckOptions) outcome {
	b.t.Helper()
	return run(b.t, context.Background(), b.open(), o, nil)
}

// smallNames is the MaxNames of a check that names none. The default takes room for 512 MiB, and many checks run
// at the same time.
const smallNames = 1 << 14

// run checks f, and judges what holds for every check. report can be nil. If the check does not end, the test
// fails and does not hang. A MaxNames of 0 is smallNames, and one below 0 asks for the default.
func run(t testing.TB, ctx context.Context, f *inspect.Filesystem, o inspect.CheckOptions, report func(inspect.Finding) error) outcome {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var out outcome
	var reporting, progressing atomic.Int32
	if o.MaxNames == 0 {
		o.MaxNames = smallNames
	}
	outer := o.Progress
	o.Progress = func(p inspect.Progress) {
		if progressing.Add(1) != 1 {
			t.Error("Progress is called twice at once (ADR 0070 §3)")
		}
		defer progressing.Add(-1)
		out.progress = append(out.progress, p)
		if outer != nil {
			outer(p)
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		out.result, out.err = f.Check(ctx, o, func(found inspect.Finding) error {
			if reporting.Add(1) != 1 {
				t.Error("report is called twice at once (ADR 0070 §3)")
			}
			defer reporting.Add(-1)
			out.findings = append(out.findings, found)
			if report != nil {
				return report(found)
			}
			return nil
		})
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		cancel()
		t.Fatalf("Check did not return in %v (ADR 0070 §5)", limit)
	}
	out.judge(t)
	return out
}

// judge checks what ADR 0070 §3 and §5 say of every run.
func (out outcome) judge(t testing.TB) {
	t.Helper()
	found := make(map[inspect.Kind]uint64)
	isPath, isDamaged := false, false
	for _, f := range out.findings {
		switch f.Kind {
		case inspect.KindPath:
			isPath = true
			continue
		case inspect.KindMissing, inspect.KindDamaged, inspect.KindMalformed, inspect.KindRecord, inspect.KindEntry, inspect.KindLinks,
			inspect.KindLoop:
			isDamaged = true
		}
		found[f.Kind]++
		if isPath {
			t.Errorf("the finding %+v comes after a path, want the paths last (ADR 0070 §7)", f)
		}
	}
	for kind, n := range out.result.Found {
		if n != found[kind] {
			t.Errorf("Found[%s] = %d, and report got %d (ADR 0070 §3)", kind, n, found[kind])
		}
	}
	for kind, n := range found {
		if out.result.Found[kind] != n {
			t.Errorf("Found[%s] = %d, and report got %d (ADR 0070 §3)", kind, out.result.Found[kind], n)
		}
	}
	if out.result.Damaged() != isDamaged {
		t.Errorf("Damaged() = %v beside the findings %+v (ADR 0070 §3)", out.result.Damaged(), out.findings)
	}
	if out.err == nil && found[inspect.KindNewer]+found[inspect.KindUnchecked] > 0 {
		t.Errorf("Check = nil beside the findings %+v, want ErrIncomplete (ADR 0070 §5)", out.findings)
	}
	last := make(map[inspect.Step]inspect.Progress)
	for _, p := range out.progress {
		before, ok := last[p.Step]
		switch {
		case !ok && (p.Pass != 1 || p.Done != 0):
			t.Errorf("the step %q begins with %+v, want pass 1 and Done 0 (ADR 0070 §3)", p.Step, p)
		case ok && p.Pass == before.Pass+1 && p.Done != 0:
			t.Errorf("a pass begins with %+v, want Done 0 (ADR 0070 §3)", p)
		case ok && p.Pass != before.Pass && p.Pass != before.Pass+1:
			t.Errorf("%+v follows %+v, want each pass to be one more (ADR 0070 §3)", p, before)
		case ok && p.Pass == before.Pass && p.Done < before.Done:
			t.Errorf("%+v follows %+v, want a Done that does not fall (ADR 0070 §3)", p, before)
		}
		last[p.Step] = p
	}
}

// matches compares a finding with what a test wants. An Err of the type text is compared word by word, a rule or a
// newerLevel by its method fits, and every other one with errors.Is.
func matches(got, want inspect.Finding) bool {
	switch wanted := want.Err.(type) {
	case nil:
		if got.Err != nil {
			return false
		}
	case text:
		if got.Err == nil || got.Err.Error() != string(wanted) {
			return false
		}
	case interface{ fits(error) bool }:
		if !wanted.fits(got.Err) {
			return false
		}
	default:
		if got.Err == nil || !errors.Is(got.Err, wanted) {
			return false
		}
	}
	if want.Epoch == anyEpoch {
		got.Epoch = anyEpoch
	}
	got.Err, want.Err = nil, nil
	return got == want
}

// wantFindings compares the findings as sets.
func (out outcome) wantFindings(t testing.TB, what string, want ...inspect.Finding) {
	t.Helper()
	rest := slices.Clone(out.findings)
	for _, w := range want {
		i := slices.IndexFunc(rest, func(got inspect.Finding) bool { return matches(got, w) })
		if i < 0 {
			t.Errorf("%s: there is no finding %+v among %+v (ADR 0070 §5 to §7)", what, w, out.findings)
			continue
		}
		rest = slices.Delete(rest, i, i+1)
	}
	for _, got := range rest {
		t.Errorf("%s: the finding %+v is not wanted (ADR 0070 §5 to §7)", what, got)
	}
}

// wantFinding looks for one finding, whatever the others are.
func (out outcome) wantFinding(t testing.TB, what string, want inspect.Finding) {
	t.Helper()
	if !slices.ContainsFunc(out.findings, func(got inspect.Finding) bool { return matches(got, want) }) {
		t.Errorf("%s: there is no finding %+v among %+v (ADR 0070 §5 to §7)", what, want, out.findings)
	}
}

// wantErr compares the error of Check. nil means nil.
func (out outcome) wantErr(t testing.TB, what string, want error) {
	t.Helper()
	if !errors.Is(out.err, want) {
		t.Errorf("%s: Check = %v, want %v (ADR 0070 §5, §6)", what, out.err, want)
	}
}

// only gives the findings of one kind.
func (out outcome) only(kind inspect.Kind) []inspect.Finding {
	var findings []inspect.Finding
	for _, f := range out.findings {
		if f.Kind == kind {
			findings = append(findings, f)
		}
	}
	return findings
}

// lines is the outcome without its paths.
func (out outcome) lines() outcome {
	out.findings = slices.DeleteFunc(slices.Clone(out.findings), func(f inspect.Finding) bool { return f.Kind == inspect.KindPath })
	return out
}

// wantResult compares all of the result but Found, which judge compares.
func (out outcome) wantResult(t testing.TB, what string, want inspect.Result) {
	t.Helper()
	got := out.result
	if got.Epoch != want.Epoch || got.Objects != want.Objects || got.Chunks != want.Chunks || got.IsCounted != want.IsCounted ||
		got.Unreached != want.Unreached || got.HasAllPaths != want.HasAllPaths {
		t.Errorf("%s: the result is %+v, want %+v (ADR 0070 §3)", what, got, want)
	}
}

// wantCounted compares IsCounted.
func (out outcome) wantCounted(t testing.TB, what string, want bool) {
	t.Helper()
	if out.result.IsCounted != want {
		t.Errorf("%s: IsCounted = %v, want %v (ADR 0070 §5)", what, out.result.IsCounted, want)
	}
}

// wantDamaged compares Damaged().
func (out outcome) wantDamaged(t testing.TB, what string, want bool) {
	t.Helper()
	if out.result.Damaged() != want {
		t.Errorf("%s: Damaged() = %v, want %v (ADR 0070 §3)", what, out.result.Damaged(), want)
	}
}

// wantAllPaths compares HasAllPaths.
func (out outcome) wantAllPaths(t testing.TB, what string, want bool) {
	t.Helper()
	if out.result.HasAllPaths != want {
		t.Errorf("%s: HasAllPaths = %v, want %v (ADR 0070 §7)", what, out.result.HasAllPaths, want)
	}
}

// pathOf is the path of an object. It has no epoch.
func pathOf(n inode.Number, name string) inspect.Finding {
	return inspect.Finding{Kind: inspect.KindPath, Inode: n, Name: name}
}

// entryOf is the finding of a name in a directory.
func entryOf(epoch uint64, directory inode.Number, name string, n inode.Number, reason string) inspect.Finding {
	return inspect.Finding{Kind: inspect.KindEntry, Epoch: epoch, Inode: n, Directory: directory, Name: name, Reason: reason}
}

// ran is the last pass of a step, or 0.
func (out outcome) ran(step inspect.Step) int {
	pass := 0
	for _, p := range out.progress {
		if p.Step == step {
			pass = max(pass, p.Pass)
		}
	}
	return pass
}

func unchecked(err error) inspect.Finding {
	return inspect.Finding{Kind: inspect.KindUnchecked, Epoch: anyEpoch, Err: err}
}

// parallel runs a subtest beside others.
func parallel(t *testing.T, name string, test func(t *testing.T)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		t.Parallel()
		test(t)
	})
}
