package volume_test

// The helpers of the tests of JudgeCreation: the texts of ADR 0067 §6 and §7, the blocks
// that an interrupted creation leaves, and one run of the judgement with its checks.

import (
	"context"
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"strata/internal/block"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/volume"
)

// The requests of ADR 0067 §6 that Open does not send.
const (
	reqHeadConfig = `Head "strata-config"`
	reqListFirst  = `List "" after "", at most 18`
)

// The texts of ADR 0067 §6 and §7 after the name of the store.
const (
	manyText     = ` holds the blocks of more than 16 interrupted creations; use another bucket`
	noKeyText    = ` already holds a strata-config, so no key file was made; if a creation was interrupted here, finish it with "strata create --resume" and its key file, without --generate-key; if none was, strata-config was copied from another filesystem`
	existsText   = ` already holds a strata filesystem, so nothing was created; mount it to use it`
	finishedText = ` holds strata-config and fsinfo, so its creation finished; mount it`
	noResumeText = ` holds nothing, so there is no creation to resume; leave out --resume to make a filesystem`
	plainText    = ` already holds the strata-config of a filesystem that is not encrypted, so no key file was made`
	formatTwoAll = ` holds a strata filesystem of bucket format 2, and this release reads format 3; make a new filesystem in another, empty bucket with "strata create", and copy the files into it as the README says`
	noConfigText = ` holds strata data but no strata-config; restore strata-config from your copy`
)

// agreeing is C of ADR 0067 §6.
func agreeing(encrypted bool) string {
	if encrypted {
		return "a strata-config that was made with this key"
	}
	return "a strata-config of a filesystem that is not encrypted"
}

// configOnlyText is text 1.
func configOnlyText(encrypted bool) string {
	return " holds " + agreeing(encrypted) + `, and no other object; if a creation was interrupted here, finish it with "strata create --resume", or delete strata-config with a tool of the store and start again; if none was, strata-config was copied from another filesystem`
}

// startBlocksText is text 2.
func startBlocksText(encrypted bool) string {
	return " holds " + agreeing(encrypted) + `, and blocks of an interrupted creation, but no fsinfo; if a creation was interrupted here, finish it with "strata create --resume"; if none was, these objects were copied from another filesystem`
}

// quotedKey is KEY of ADR 0067 §6 and §7. Of a key longer than 1,024 bytes, only the first
// 1,024 bytes are quoted, and "..." follows.
func quotedKey(key string) string {
	if len(key) > 1024 {
		return strconv.QuoteToASCII(key[:1024]) + "..."
	}
	return strconv.QuoteToASCII(key)
}

// blockText is text 4.
func blockText(key string) string {
	return " holds strata-config and the block " + quotedKey(key) + ", which no interrupted creation leaves, but no fsinfo; it may be a filesystem that lost its fsinfo, so strata create does not write to it"
}

// fsinfoText is text 6, or text 7 with --resume.
func fsinfoText(resume bool) string {
	if resume {
		return finishedText
	}
	return existsText
}

// chunkText is text 9, for the size that strata-config has and the one that is asked for.
func chunkText(has, asked uint32) string {
	return fmt.Sprintf(": strata-config has a chunk size of %d KiB, and --chunk-size asks for %d KiB; leave out --chunk-size to finish this creation", has/1024, asked/1024)
}

// compressionText is text 23, for the word that strata-config has and the one that is asked
// for.
func compressionText(has, asked string) string {
	return ": strata-config has compression " + has + ", and --compression asks for " + asked + "; leave out --compression to finish this creation"
}

// changedText is text 11.
func changedText(key string) string {
	return ": one request found " + quotedKey(key) + ", and another did not; if something else is writing to the bucket, run the command again when it has ended; if not, look at that object"
}

// foreignText is the text of §7 for a foreign object without strata-config, and besideText
// the one with it.
func foreignText(key string) string {
	return " holds no strata filesystem, but it holds " + quotedKey(key) + ", which strata did not write"
}

func besideText(key string) string {
	return " holds strata-config but no fsinfo, and it holds " + quotedKey(key) + ", which strata did not write"
}

// eachCreation runs a test for a plain and an encrypted filesystem, without and with
// --resume.
func eachCreation(t *testing.T, run func(t *testing.T, encrypted, resume bool)) {
	t.Helper()
	for _, encrypted := range []bool{false, true} {
		for _, resume := range []bool{false, true} {
			t.Run(fmt.Sprintf("encrypted %v, resume %v", encrypted, resume), func(t *testing.T) { run(t, encrypted, resume) })
		}
	}
}

// newEmptyBucket is a filesystem whose strata-config is not stored.
func newEmptyBucket(t *testing.T, encrypted bool) *filesystem {
	t.Helper()
	f := newFilesystem(t, encrypted)
	f.store.remove(configKey)
	return f
}

// config is the strata-config that newFilesystem made, also if it is not stored.
func (f *filesystem) config() []byte {
	f.t.Helper()
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	return slices.Clone(f.store.objects[configKey][0].body)
}

// useChunk gives f a new strata-config with this max-chunk and compression none, and the
// sealer of it. The key stays.
func (f *filesystem) useChunk(size uint32) {
	f.t.Helper()
	f.useChunkAndCompression(size, seal.CompressionNone)
}

// useChunkAndCompression is useChunk with this compression.
func (f *filesystem) useChunkAndCompression(size uint32, compression seal.Compression) {
	f.t.Helper()
	var object []byte
	var err error
	if f.key != nil {
		object, err = seal.NewKeyedConfig(size, compression, newKey(f.t, f.key))
	} else {
		object, err = seal.NewPlainConfig(size, compression)
	}
	if err != nil {
		f.t.Fatalf("a strata-config with a max-chunk of %d and compression %v: %v, want an object (ADR 0062 §6)", size, compression, err)
	}
	if f.key != nil {
		f.sealer, err = seal.UnlockKeyed(object, newKey(f.t, f.key))
	} else {
		f.sealer, err = seal.UnlockPlain(object)
	}
	if err != nil {
		f.t.Fatalf("the strata-config with a max-chunk of %d does not open: %v (ADR 0062 §10)", size, err)
	}
	c := f.sealer.Config()
	if c.MaxChunk != size || c.Compression != compression {
		f.t.Fatalf("the strata-config of this test has a max-chunk of %d and compression %v, want %d and %v (ADR 0062 §6)",
			c.MaxChunk, c.Compression, size, compression)
	}
	f.log.forbid("the id of the filesystem", c.ID[:])
	f.store.set(configKey, object)
}

// setAll stores a byte under each of the keys.
func (f *filesystem) setAll(keys ...string) {
	for _, key := range keys {
		f.store.set(key, []byte("x"))
	}
}

// numbered gives the keys prefix01 to prefixN.
func numbered(prefix string, n int) []string {
	var keys []string
	for i := range n {
		keys = append(keys, fmt.Sprintf("%s%02d", prefix, i+1))
	}
	return keys
}

// blockObject is a block as it is stored.
type blockObject struct {
	key  string
	body []byte
}

func byKey(a, b blockObject) int { return strings.Compare(a.key, b.key) }

// blockOf seals a plaintext as a block of this kind.
func (f *filesystem) blockOf(kind seal.Kind, plaintext []byte) blockObject {
	f.t.Helper()
	name, err := f.sealer.Name(kind, plaintext)
	if err != nil {
		f.t.Fatalf("Name of %d bytes as %v: %v, want a name (ADR 0062 §13)", len(plaintext), kind, err)
	}
	body, err := f.sealer.Seal(kind, plaintext, name)
	if err != nil {
		f.t.Fatalf("Seal of %d bytes as %v: %v, want a body (ADR 0062 §13)", len(plaintext), kind, err)
	}
	return blockObject{block.Ref{Kind: kind, Name: name}.Key(), body}
}

// setBlocks stores blocks, and returns the fetches of them.
func (f *filesystem) setBlocks(blocks ...blockObject) []string {
	var fetches []string
	for _, b := range blocks {
		f.store.set(b.key, b.body)
		fetches = append(fetches, f.fetch(b.key))
	}
	return fetches
}

// fetch is the request for a block of metadata. Its limit is the longest body: the version byte
// and 65,536 bytes, and in an encrypted filesystem a tag of 16 bytes (ADR 0073 §3).
func (f *filesystem) fetch(key string) string {
	limit := 65_537
	if f.key != nil {
		limit += 16
	}
	return fmt.Sprintf("Get %q, limit %d", key, limit)
}

// directoryRaw is an empty root directory with this generation and change.
func directoryRaw(generation, change uint64) inode.Raw {
	r := rootRaw()
	binary.BigEndian.PutUint64(r[0:], generation)
	binary.BigEndian.PutUint64(r[96:], change)
	return r
}

// inlineRaw is directoryRaw with change 1 and these entries, which are in the record itself
// (ADR 0066 §2, the Inline form).
func inlineRaw(count uint32, entries []byte) inode.Raw {
	r := directoryRaw(1, 1)
	binary.BigEndian.PutUint64(r[20:], uint64(len(entries)))
	binary.BigEndian.PutUint64(r[28:], uint64(len(entries)))
	binary.BigEndian.PutUint32(r[156:], count)
	copy(r[160:], entries)
	return r
}

// leafRaw is directoryRaw with change 1 and one entry of 97 bytes, which is in a leaf
// (ADR 0066 §2, the Leaf form).
func leafRaw() inode.Raw {
	r := directoryRaw(1, 1)
	binary.BigEndian.PutUint64(r[20:], 97)
	binary.BigEndian.PutUint64(r[28:], 97)
	r[95] = 1
	binary.BigEndian.PutUint32(r[156:], 1)
	return r
}

// wantSoundDirectory checks a record of this test: it is a sound record 1 with change 1,
// and its directory has entries.
func wantSoundDirectory(t *testing.T, what string, r inode.Raw) {
	t.Helper()
	layout, err := tree.DataLayout(maxChunk)
	if err != nil {
		t.Fatalf("DataLayout = %v, want nil (ADR 0064 §9)", err)
	}
	codec, err := inode.NewCodec(layout)
	if err != nil {
		t.Fatalf("NewCodec = %v, want nil (ADR 0065 §12)", err)
	}
	state, got, err := codec.Judge(1, &r)
	if state != inode.StateUsed || err != nil || got.Change != 1 || got.Dir.Count == 0 {
		t.Fatalf("%s: Judge = %v, %+v, %v, want a used directory with change 1 and entries (ADR 0065 §2)", what, state, got, err)
	}
}

// inodeBlock is the plaintext of an inode-file block with these records.
func inodeBlock(records map[int]inode.Raw) []byte {
	plaintext := make([]byte, 65_536)
	for number, r := range records {
		copy(plaintext[256*number:], r[:])
	}
	return plaintext
}

// directoryBlock is an inode-file block whose record 1 is directoryRaw. With change 1 it is
// a start block (ADR 0067 §6), and with another one it is a root directory that was used.
func (f *filesystem) directoryBlock(generation, change uint64) blockObject {
	f.t.Helper()
	return f.blockOf(seal.KindInodeFile, inodeBlock(map[int]inode.Raw{1: directoryRaw(generation, change)}))
}

// directoryBlocks are n of them, each with its own generation, in the order of a listing.
func (f *filesystem) directoryBlocks(n int, change uint64) []blockObject {
	f.t.Helper()
	var blocks []blockObject
	for i := range n {
		blocks = append(blocks, f.directoryBlock(uint64(i+1), change))
	}
	slices.SortFunc(blocks, byKey)
	return blocks
}

// blocksAround gives a used block with so many start blocks before and after it in the
// order of a listing.
func (f *filesystem) blocksAround(before, after int) []blockObject {
	f.t.Helper()
	pool := f.directoryBlocks(40, 1)
	for generation := uint64(1); generation <= 1000; generation++ {
		used := f.directoryBlock(generation, 2)
		at, _ := slices.BinarySearchFunc(pool, used, byKey)
		if at >= before && len(pool)-at >= after {
			return slices.Concat(pool[at-before:at], []blockObject{used}, pool[at:at+after])
		}
	}
	f.t.Fatalf("no used block sorts after %d and before %d start blocks", before, after)
	return nil
}

// try is a run of JudgeCreation, and what stands before each text.
type try struct {
	f    *filesystem
	what string
	b    string
	ctx  context.Context
	o    volume.CreateOptions
	key  *seal.Key
}

// try is a run with options that fit the filesystem.
func (f *filesystem) try(what string, resume bool) *try {
	f.t.Helper()
	c := &try{f: f, what: what, b: theName, ctx: f.ctx}
	c.o.Objects = f.store
	c.o.Resume = resume
	c.o.Label = "host/1"
	c.o.Now = f.clock.Now
	if f.key != nil {
		c.o.Encrypted = true
		c.key = newKey(f.t, f.key)
	}
	return c
}

// wantRequests checks every request, in order. So it also shows that nothing was written.
// A fetch of a block does not carry the context of the caller.
func (c *try) wantRequests(want []string) {
	c.f.t.Helper()
	var got []string
	for _, r := range c.f.store.recorded() {
		got = append(got, r.String())
		if fetch := r.verb == verbGet && strings.HasPrefix(r.key, "m/"); !fetch && r.ctx.Value(marker{}) == nil {
			c.f.t.Errorf("%s: the request %v has another context, want that of the call (ADR 0067 §7)", c.what, r)
		}
	}
	if !slices.Equal(got, want) {
		c.f.t.Errorf("%s: the requests are\n%s\nwant\n%s\n(ADR 0067 §6)", c.what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// refused runs JudgeCreation, which must give this text after the name of the store, and a
// nil Creation.
func (c *try) refused(text string, want check, requests ...string) {
	c.f.t.Helper()
	c.f.store.begin()
	got, err := volume.JudgeCreation(c.ctx, c.o, c.key)
	if got != nil {
		c.f.t.Errorf("%s: JudgeCreation gives a Creation beside the error %v, want nil (ADR 0067 §12)", c.what, err)
	}
	c.f.wantError(c.what+": JudgeCreation", err, c.b+text, want)
	c.wantRequests(requests)
}

// accepted runs JudgeCreation, which must accept the bucket.
func (c *try) accepted(requests ...string) {
	c.f.t.Helper()
	c.f.store.begin()
	got, err := volume.JudgeCreation(c.ctx, c.o, c.key)
	if got == nil || err != nil {
		c.f.t.Errorf("%s: JudgeCreation gives a Creation: %v, and the error %v, want one and nil (ADR 0067 §6)", c.what, got != nil, err)
	}
	c.wantRequests(requests)
}

// after4 are the four requests of ADR 0067 §6 that need no block, and what follows them.
func after4(more ...string) []string {
	return append([]string{reqConfig, reqRoot, reqHeadFsinfo, reqListFirst}, more...)
}
