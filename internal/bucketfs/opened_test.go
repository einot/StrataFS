package bucketfs

// Tests of the record "filesystem opened", part K9f of ADR 0069: Open logs it once at Info, as its last act before
// it returns without an error. An Open that fails never logs it.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/budget"
	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/vfs"
	"strata/internal/volume"
)

const testOpenedLine = "filesystem opened"

// testOpenedAt is when the filesystems of these tests are made. Its part of a second would round up, and the record
// cuts it off.
var testOpenedAt = testStart.Add(-time.Hour + 900*time.Millisecond)

// testOpenedRecord is one record of the log, with its attributes in their order and of their kinds.
type testOpenedRecord struct {
	level   slog.Level
	message string
	attrs   []slog.Attr
}

// testOpenedLog keeps the records. testLog loses the order and the kinds of the attributes.
type testOpenedLog struct {
	mu      sync.Mutex
	records []testOpenedRecord
}

func (l *testOpenedLog) all() []testOpenedRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.records)
}

// opened gives the records with the message of these tests.
func (l *testOpenedLog) opened() []testOpenedRecord {
	return slices.DeleteFunc(l.all(), func(r testOpenedRecord) bool { return r.message != testOpenedLine })
}

// testOpenedHandler is the slog.Handler of a testOpenedLog. An attribute in a group has the key "group.key".
type testOpenedHandler struct {
	log    *testOpenedLog
	prefix string
	attrs  []slog.Attr
}

func (h testOpenedHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h testOpenedHandler) WithGroup(name string) slog.Handler {
	h.prefix += name + "."
	return h
}

func (h testOpenedHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h.attrs = slices.Clone(h.attrs)
	for _, a := range attrs {
		h.attrs = append(h.attrs, slog.Attr{Key: h.prefix + a.Key, Value: a.Value})
	}
	return h
}

func (h testOpenedHandler) Handle(_ context.Context, r slog.Record) error {
	attrs := slices.Clone(h.attrs)
	r.Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, slog.Attr{Key: h.prefix + a.Key, Value: a.Value})
		return true
	})
	h.log.mu.Lock()
	defer h.log.mu.Unlock()
	h.log.records = append(h.log.records, testOpenedRecord{r.Level, r.Message, attrs})
	return nil
}

// testOpenedKey is a key that depends on the text alone.
func testOpenedKey(t testing.TB, text string) *seal.Key {
	t.Helper()
	secret := sha256.Sum256([]byte(text))
	key, err := seal.NewKey(secret[:])
	testMust(t, "NewKey", err)
	return key
}

// testOpenedMake is testMake with a label, the time testOpenedAt, and a key, which can be nil.
func testOpenedMake(t testing.TB, label string, key *seal.Key) *testBucket {
	t.Helper()
	ctx := context.Background()
	b := testNewBucket(t)
	c, err := volume.JudgeCreation(ctx, volume.CreateOptions{Objects: b.plain(), Encrypted: key != nil, MaxChunk: testChunk,
		UID: testOwner.UID, GID: testOwner.GID, Label: label, Now: func() time.Time { return testOpenedAt }}, key)
	testMust(t, "JudgeCreation", err)
	_, err = c.Run(ctx, key)
	testMust(t, "Creation.Run", err)
	return b
}

// testOpenedInfo is the fsinfo that the bucket has now.
func testOpenedInfo(t testing.TB, b *testBucket, key *seal.Key) *fsinfo.Info {
	t.Helper()
	v, err := volume.Open(context.Background(), volume.Options{Objects: b.plain(), Encrypted: key != nil, Key: key, ReadOnly: true,
		Log: slog.New(testHandler{log: &testLog{}})})
	testMust(t, "volume.Open", err)
	return v.Info()
}

// testOpenedOpen is testOpen with a testOpenedLog. change can be nil.
func testOpenedOpen(t testing.TB, b *testBucket, change func(*Options)) (*testFS, *testOpenedLog) {
	t.Helper()
	log := &testOpenedLog{}
	fs := testOpen(t, b, func(o *Options) {
		if change != nil {
			change(o)
		}
		o.Log = slog.New(testOpenedHandler{log: log})
	})
	return fs, log
}

// testOpenedOnly gives the attributes of the one record, which must be at Info and the last one of Open. The test
// calls it before it does anything else with the mount.
func testOpenedOnly(t testing.TB, log *testOpenedLog) []slog.Attr {
	t.Helper()
	opened := log.opened()
	if len(opened) != 1 {
		t.Fatalf("Open logged %d records %q, want 1 (ADR 0069)", len(opened), testOpenedLine)
	}
	if opened[0].level != slog.LevelInfo {
		t.Errorf("the record %q has the level %v, want %v (ADR 0069)", testOpenedLine, opened[0].level, slog.LevelInfo)
	}
	all := log.all()
	if last := all[len(all)-1]; last.message != testOpenedLine {
		t.Errorf("the last record of Open is %q, want %q (ADR 0069)", last.message, testOpenedLine)
	}
	return opened[0].attrs
}

// testOpenedOf is what the record has for this fsinfo.
func testOpenedOf(info *fsinfo.Info, isEncrypted, isReadOnly bool) []slog.Attr {
	return []slog.Attr{
		slog.Uint64("level", uint64(info.Level)),
		slog.Uint64("epoch", info.Epoch),
		slog.String("stored", time.Unix(0, info.Time).UTC().Format("2006-01-02T15:04:05Z")),
		slog.String("writer", info.Label),
		slog.Bool("encrypted", isEncrypted),
		slog.Bool("read_only", isReadOnly),
	}
}

// testOpenedText shows the attributes with their kinds.
func testOpenedText(attrs []slog.Attr) string {
	var parts []string
	for _, a := range attrs {
		parts = append(parts, fmt.Sprintf("%s=%q (%v)", a.Key, a.Value.String(), a.Value.Kind()))
	}
	return strings.Join(parts, ", ")
}

// testOpenedWant compares the attributes: their number, their order, and the key, the kind and the value of each.
func testOpenedWant(t testing.TB, got, want []slog.Attr) {
	t.Helper()
	if !slices.EqualFunc(got, want, slog.Attr.Equal) {
		t.Errorf("the record %q has\n%s\nwant exactly\n%s\n(ADR 0069)", testOpenedLine, testOpenedText(got), testOpenedText(want))
	}
}

// testOpenedFetched gives the keys of the blocks that f reads from the bucket, each once.
func testOpenedFetched(b *testBucket, f func()) []string {
	b.mu.Lock()
	before := len(b.getKeys)
	b.mu.Unlock()
	f()
	b.mu.Lock()
	defer b.mu.Unlock()
	var keys []string
	for _, key := range b.getKeys[before:] {
		if testBlockKey(key) && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// testOpenedRefused is an Open that must fail, and must not log the record.
func testOpenedRefused(t *testing.T, b *testBucket, change func(*Options)) {
	t.Helper()
	log := &testOpenedLog{}
	_, o := testPrepare(t, b)
	if change != nil {
		change(&o)
	}
	o.Log = slog.New(testOpenedHandler{log: log})
	err := testOpenRefused(t, o)
	if opened := log.opened(); len(opened) != 0 {
		t.Errorf("Open failed with %q and logged %d records %q, want none (ADR 0069)", err, len(opened), testOpenedLine)
	}
}

// A new filesystem has level 1, epoch 1, and the time and the label of its creation. The time is cut to whole
// seconds, and not rounded.
func TestOpened_NewFilesystem(t *testing.T) {
	b := testOpenedMake(t, "test", nil)
	fs, log := testOpenedOpen(t, b, func(o *Options) { o.Label = "the mount that opens" })
	testOpenedWant(t, testOpenedOnly(t, log), []slog.Attr{
		slog.Uint64("level", 1),
		slog.Uint64("epoch", 1),
		slog.String("stored", "2026-12-29T11:00:00Z"),
		slog.String("writer", "test"),
		slog.Bool("encrypted", false),
		slog.Bool("read_only", false),
	})

	testMust(t, "Close", fs.Close(context.Background()))
	if opened := log.opened(); len(opened) != 1 {
		t.Errorf("after Close the log has %d records %q, want the one of Open (ADR 0069)", len(opened), testOpenedLine)
	}
}

// After a change that was stored, the record has the epoch, the time and the writer of the last point. The writer
// is the mount that stored it, and not the one that opens.
func TestOpened_AfterAPoint(t *testing.T) {
	b := testOpenedMake(t, "creator", nil)
	fs, _ := testOpenedOpen(t, b, func(o *Options) { o.Label = "storer" })
	fs.clock.set(1900 * time.Millisecond)
	for i := range 2 {
		fs.add(inode.Root, fmt.Sprintf("file %d", i), testRecord(vfs.TypeReg, 0))
		fs.flush()
	}
	testMust(t, "Close of the mount that stores", fs.Close(context.Background()))

	info := testOpenedInfo(t, b, nil)
	if info.Epoch < 3 || info.Label != "storer" || info.Time == testOpenedAt.UnixNano() {
		t.Fatalf("after two points fsinfo has the epoch %d, the label %q and the time %d, and the test needs those of the last point",
			info.Epoch, info.Label, info.Time)
	}
	_, log := testOpenedOpen(t, b, func(o *Options) { o.Label = "opener" })
	testOpenedWant(t, testOpenedOnly(t, log), testOpenedOf(info, false, false))
}

// encrypted and read_only are those of the Options.
func TestOpened_Modes(t *testing.T) {
	for _, isEncrypted := range []bool{false, true} {
		for _, isReadOnly := range []bool{false, true} {
			t.Run(fmt.Sprintf("encrypted %v, read-only %v", isEncrypted, isReadOnly), func(t *testing.T) {
				var key *seal.Key
				if isEncrypted {
					key = testOpenedKey(t, "the key of the filesystem")
				}
				b := testOpenedMake(t, "test", key)
				info := testOpenedInfo(t, b, key)
				_, log := testOpenedOpen(t, b, func(o *Options) { o.Encrypted, o.Key, o.ReadOnly = isEncrypted, key, isReadOnly })
				testOpenedWant(t, testOpenedOnly(t, log), testOpenedOf(info, isEncrypted, isReadOnly))
			})
		}
	}
}

// The attribute has the label unchanged. Only the slog.TextHandler quotes it, once, and the record stays on one line.
func TestOpened_WriterNeedsQuotes(t *testing.T) {
	const label = `a "b" c=d`
	b := testOpenedMake(t, label, nil)
	info := testOpenedInfo(t, b, nil)
	if info.Label != label {
		t.Fatalf("fsinfo has the label %q, and the test needs %q", info.Label, label)
	}
	_, log := testOpenedOpen(t, b, nil)
	testOpenedWant(t, testOpenedOnly(t, log), testOpenedOf(info, false, false))

	var out bytes.Buffer
	fs := testOpen(t, b, func(o *Options) { o.Log = slog.New(slog.NewTextHandler(&out, nil)) })
	// Nothing writes to out once Close has returned.
	testMust(t, "Close", fs.Close(context.Background()))
	var lines []string
	for line := range strings.Lines(out.String()) {
		if strings.Contains(line, testOpenedLine) {
			lines = append(lines, line)
		}
	}
	const want = ` level=INFO msg="filesystem opened" level=1 epoch=1 stored=2026-12-29T11:00:00Z writer="a \"b\" c=d" encrypted=false read_only=false` + "\n"
	if len(lines) != 1 || !strings.HasSuffix(lines[0], want) {
		t.Errorf("the lines of the text log are %q, want one that ends with %q (ADR 0069)", lines, want)
	}
}

// An Open that fails logs no such record, whatever made it fail.
func TestOpened_NotAfterAFailure(t *testing.T) {
	t.Run("an empty bucket", func(t *testing.T) {
		testOpenedRefused(t, testNewBucket(t), nil)
	})
	t.Run("a damaged fsinfo", func(t *testing.T) {
		b := testMake(t, testChunk)
		b.damage("fsinfo")
		testOpenedRefused(t, b, nil)
	})
	t.Run("a wrong key", func(t *testing.T) {
		b := testOpenedMake(t, "test", testOpenedKey(t, "the key of the filesystem"))
		wrong := testOpenedKey(t, "another key")
		testOpenedRefused(t, b, func(o *Options) { o.Encrypted, o.Key = true, wrong })
	})
	t.Run("a MaxDirty that is too small", func(t *testing.T) {
		testOpenedRefused(t, testMake(t, testChunk), func(o *Options) { o.MaxDirty = budget.LeastMaxDirty(testChunk) - 1 })
	})
	t.Run("a lost block on the way to the root directory", func(t *testing.T) {
		// The inode file has the blocks 0 and 19, so a node leads to block 0, which has the root directory.
		b := testMutateLeaf(t)
		var fs *testFS
		keys := testOpenedFetched(b, func() { fs = testOpen(t, b, func(o *Options) { o.ReadOnly = true }) })
		if key := fs.inodeKey(inode.Root); len(keys) < 2 || !slices.Contains(keys, key) {
			t.Fatalf("Open fetched the blocks %q, and the test needs a node and the block %q", keys, key)
		}
		for _, key := range keys {
			for _, isReadOnly := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, read-only %v", key, isReadOnly), func(t *testing.T) {
					repair := b.lose(key)
					defer repair()
					testOpenedRefused(t, b, func(o *Options) { o.ReadOnly = isReadOnly })
				})
			}
		}
	})
}

// Open reads the active root alone. So the loss of a block that only a retained root names changes nothing: Open
// succeeds, and its record is the same.
func TestOpened_DamageInOlderStates(t *testing.T) {
	isMeta := func(key string) bool { return strings.HasPrefix(key, "m/") }
	b := testOpenedMake(t, "creator", nil)
	fs, _ := testOpenedOpen(t, b, func(o *Options) { o.Label = "storer" })
	fs.clock.set(1900 * time.Millisecond)
	// With the fourth name the root directory gets a leaf, so older states have leaves of their own too.
	const points = 6
	var names, older []string
	for i := range points {
		older = b.keys(isMeta)
		names = append(names, testMutateLongName(i))
		fs.add(inode.Root, names[i], testRecord(vfs.TypeReg, 0))
		fs.flush()
	}
	testMust(t, "Close of the mount that stores", fs.Close(context.Background()))
	info := testOpenedInfo(t, b, nil)
	if len(info.Retained) < points || len(info.Retained) >= info.Keep {
		t.Fatalf("fsinfo has %d retained roots of at most %d after %d points, and the test needs every older state", len(info.Retained), info.Keep,
			points)
	}

	// What a mount without a cache fetches to open and to read every name with its attributes is all metadata of the
	// active root.
	var entries []vfs.DirEntry
	active := testOpenedFetched(b, func() {
		reader := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
		for _, page := range testReadDirPages(t, reader, reader.Root(), 0, 65536, true) {
			entries = append(entries, page...)
		}
	})
	testReadDirWantNames(t, "the names of the active root", entries, append([]string{".", ".."}, names...))
	lost := slices.DeleteFunc(older, func(key string) bool { return slices.Contains(active, key) })
	if len(lost) == 0 {
		t.Fatal("no block belongs to older states alone, and the test needs one")
	}

	for _, isReadOnly := range []bool{false, true} {
		open := func(t *testing.T) []slog.Attr {
			_, log := testOpenedOpen(t, b, func(o *Options) { o.Label, o.ReadOnly = "opener", isReadOnly })
			return testOpenedOnly(t, log)
		}
		sound := open(t)
		testOpenedWant(t, sound, testOpenedOf(info, false, isReadOnly))
		for _, key := range lost {
			t.Run(fmt.Sprintf("%s, read-only %v", key, isReadOnly), func(t *testing.T) {
				repair := b.lose(key)
				defer repair()
				testOpenedWant(t, open(t), sound)
			})
		}
	}
}
