package bucketfs

// Tests of Open, Close and the identity of a mount, stage T1 of part P7c of ADR 0069.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode"

	"strata/internal/block"
	"strata/internal/budget"
	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
	"strata/internal/volume"
)

// testOpenRefused is an Open that must fail, and leave no goroutine.
func testOpenRefused(t *testing.T, o Options) error {
	t.Helper()
	before := runtime.NumGoroutine()
	f, err := Open(context.Background(), o)
	if err == nil || f != nil {
		if f != nil {
			f.Close(context.Background())
		}
		t.Fatalf("Open = %p, %v, want nil and an error (ADR 0069)", f, err)
	}
	testWantGoroutines(t, "after a refused Open (ADR 0069)", before)
	return err
}

// TestOpen_RefusesWrongOptions covers ADR 0069: Open judges its Options before the first request.
func TestOpen_RefusesWrongOptions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Options)
	}{
		{"nil Objects", func(o *Options) { o.Objects = nil }},
		{"nil Log", func(o *Options) { o.Log = nil }},
		{"TakePermit alone", func(o *Options) { o.ReturnPermit = nil }},
		{"ReturnPermit alone", func(o *Options) { o.TakePermit = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := testMake(t, testChunk)
			_, o := testPrepare(t, b)
			tc.change(&o)
			testOpenRefused(t, o)
			if gets, puts := b.gets(testAny), b.puts(testAny); gets != 0 || puts != 0 {
				t.Errorf("Open sent %d reads and %d writes, want none before it refuses its Options (ADR 0069)", gets, puts)
			}
		})
	}
}

// TestOpen_KeepsTheErrorOfVolume covers ADR 0069: the errors of internal/volume come unchanged.
func TestOpen_KeepsTheErrorOfVolume(t *testing.T) {
	b := testNewBucket(t)
	fs, o := testPrepare(t, b)
	_, want := volume.Open(context.Background(), volume.Options{Objects: b, Log: slog.New(testHandler{log: fs.log})})
	if want == nil {
		t.Fatal("volume.Open of an empty bucket = nil, and the test needs its error")
	}
	if err := testOpenRefused(t, o); err.Error() != want.Error() {
		t.Errorf("Open of an empty bucket = %q, want the text of volume.Open, %q (ADR 0069)", err, want)
	}
}

// TestOpen_Refuses403ForMissingKeys covers ADR 0069: a store that says 403 for a key that is not there cannot
// show that the bucket has no root of an older format.
func TestOpen_Refuses403ForMissingKeys(t *testing.T) {
	const want = "test:bucket: root cannot be read: "
	b := testMake(t, testChunk)
	b.fail(testKey("root"), errors.New("403 Forbidden"))
	_, o := testPrepare(t, b)
	if err := testOpenRefused(t, o); !strings.HasPrefix(err.Error(), want) {
		t.Errorf("Open = %q, want a text that begins with %q (ADR 0069)", err, want)
	}
}

// TestOpen_MaxDirty covers ADR 0069: the least MaxDirty works, and one byte less gives both numbers, for a
// read-only mount too.
func TestOpen_MaxDirty(t *testing.T) {
	least := budget.LeastMaxDirty(testChunk)
	for _, isReadOnly := range []bool{false, true} {
		t.Run(fmt.Sprintf("read-only: %v", isReadOnly), func(t *testing.T) {
			b := testMake(t, testChunk)
			_, o := testPrepare(t, b)
			o.ReadOnly, o.MaxDirty = isReadOnly, least-1
			err := testOpenRefused(t, o)
			var tooSmall *MaxDirtyError
			if !errors.As(err, &tooSmall) {
				t.Fatalf("Open with MaxDirty %d = %v, want a *MaxDirtyError (ADR 0069)", least-1, err)
			}
			if tooSmall.Given != least-1 || tooSmall.Least != least {
				t.Errorf("the error has Given %d and Least %d, want %d and %d (ADR 0069)", tooSmall.Given, tooSmall.Least, least-1, least)
			}
			fs := testOpen(t, b, func(o *Options) { o.ReadOnly, o.MaxDirty = isReadOnly, least })
			if _, err := fs.GetAttr(context.Background(), fs.Root()); err != nil {
				t.Errorf("GetAttr with the least MaxDirty = %v, want nil (ADR 0069)", err)
			}
		})
	}
}

// TestOpen_LostRootDirectory covers ADR 0069 and ADR 0067 §7: a mount without its root directory does not begin, and
// writes nothing. A mount that made a new root directory in its place would hide every file.
func TestOpen_LostRootDirectory(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(t *testing.T) *testBucket
	}{
		{"every block of a new filesystem", func(t *testing.T) *testBucket {
			b := testMake(t, testChunk)
			for _, key := range b.keys(testBlockKey) {
				b.lose(key)
			}
			return b
		}},
		{"the block of the inode file with the root directory", func(t *testing.T) *testBucket {
			b := testMutateLeaf(t)
			fs := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
			key := fs.inodeKey(inode.Root)
			testMust(t, "Close of the mount that finds the block", fs.Close(context.Background()))
			b.lose(key)
			return b
		}},
	} {
		for _, isReadOnly := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, read-only: %v", tc.name, isReadOnly), func(t *testing.T) {
				b := tc.make(t)
				_, o := testPrepare(t, b)
				o.ReadOnly = isReadOnly
				before := b.puts(testAny)
				err := testOpenRefused(t, o)
				if !errors.Is(err, block.ErrMissing) {
					t.Errorf("Open = %v, want an error that matches block.ErrMissing (ADR 0069)", err)
				}
				if text := err.Error(); !strings.HasPrefix(text, "test:bucket: ") ||
					!strings.Contains(text, "the root directory cannot be read") {
					t.Errorf("Open = %q, want the name of the bucket, and that the root directory cannot be read (ADR 0069)", text)
				}
				if puts := b.puts(testAny); before != 0 || puts != 0 {
					t.Errorf("the bucket got %d writes before Open and %d with it, want none (ADR 0067 §7)", before, puts)
				}
			})
		}
	}
}

// TestOpen_IdentityOfAMount covers ADR 0069: the root handle and the FSID belong to the filesystem, and the
// write verifier belongs to the mount.
func TestOpen_IdentityOfAMount(t *testing.T) {
	ctx := context.Background()
	b := testNewBucket(t)
	config := testCreate(t, b, testChunk, nil)
	layout, err := tree.DataLayout(testChunk)
	testMust(t, "DataLayout", err)

	var roots []vfs.Handle
	var verifiers [][8]byte
	for range 2 {
		fs := testOpen(t, b, nil)
		root := fs.Root()
		if n, _, ok := inode.DecodeHandle(root); !ok || n != inode.Root {
			t.Errorf("Root decodes to %d, %v, want %d (ADR 0069)", n, ok, inode.Root)
		}
		attr, err := fs.GetAttr(ctx, root)
		if err != nil {
			t.Fatalf("GetAttr of the root directory = %v, want nil (ADR 0069)", err)
		}
		if attr.FSID != config.FilesystemID() {
			t.Errorf("FSID = %#x, want %#x, that of the configuration (ADR 0067 §7, ADR 0069)", attr.FSID, config.FilesystemID())
		}
		if got := fs.MaxFileSize(); got != layout.MaxSize() {
			t.Errorf("MaxFileSize = %d, want %d, that of the data layout (ADR 0069)", got, layout.MaxSize())
		}
		roots, verifiers = append(roots, root), append(verifiers, fs.WriteVerf())
		if again := fs.WriteVerf(); again != verifiers[len(verifiers)-1] {
			t.Errorf("WriteVerf = %x and then %x in one mount, want one value (ADR 0069)", verifiers[len(verifiers)-1], again)
		}
		if err := fs.Close(ctx); err != nil {
			t.Fatalf("Close = %v, want nil (ADR 0069)", err)
		}
	}
	if !bytes.Equal(roots[0], roots[1]) {
		t.Errorf("two mounts have the root handles %x and %x, want one handle (vfs.Handle, ADR 0069)", roots[0], roots[1])
	}
	if verifiers[0] == verifiers[1] {
		t.Errorf("two mounts have the write verifier %x, want one for each mount (ADR 0069)", verifiers[0])
	}
}

// TestOpen_RootIsACopy covers ADR 0069 §3: the caller can change the bytes that Root gave, and the next Root is
// still the right handle.
func TestOpen_RootIsACopy(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	root := fs.Root()
	want := bytes.Clone(root)
	for i := range root {
		root[i] ^= 0xff
	}
	again := fs.Root()
	if !bytes.Equal(again, want) {
		t.Errorf("Root = %x after its first result was changed, want %x as before (ADR 0069 §3)", again, want)
	}
	if _, err := fs.GetAttr(context.Background(), again); err != nil {
		t.Errorf("GetAttr of the second Root = %v, want nil (ADR 0069 §3)", err)
	}
}

// TestOpen_Encrypted covers ADR 0069: a mount needs the key only while Open runs.
func TestOpen_Encrypted(t *testing.T) {
	ctx := context.Background()
	secret := sha256.Sum256([]byte("the key of a test of internal/bucketfs"))
	key, err := seal.NewKey(secret[:])
	testMust(t, "NewKey", err)
	b := testNewBucket(t)
	testCreate(t, b, testChunk, key)

	fs := testOpen(t, b, func(o *Options) { o.Encrypted, o.Key = true, key })
	testMust(t, "Key.Destroy", key.Destroy())
	if _, err := fs.GetAttr(ctx, fs.Root()); err != nil {
		t.Errorf("GetAttr of the root directory = %v after the key was destroyed, want nil (ADR 0069)", err)
	}
	n := fs.add(inode.Root, "a file", testRecord(vfs.TypeReg, 0))
	h := fs.handle(n)
	fs.flush()
	if attr, err := fs.GetAttr(ctx, h); err != nil || attr.FileID != uint64(n) {
		t.Errorf("GetAttr of a stored file = %+v, %v after the key was destroyed, want the file %d (ADR 0069)", attr, err, n)
	}
}

// TestClose_StoresTheChanges covers ADR 0069: Close makes the last point, and a closed mount answers no read.
func TestClose_StoresTheChanges(t *testing.T) {
	ctx := context.Background()
	b := testMake(t, testChunk)
	fs := testOpen(t, b, nil)
	r := testRecord(vfs.TypeReg, 0)
	r.Mode = 0o640
	h := fs.handle(fs.add(inode.Root, "a file", r))
	for _, which := range []string{"the first", "the second"} {
		if err := fs.Close(ctx); err != nil {
			t.Errorf("%s Close = %v, want nil (ADR 0069)", which, err)
		}
	}
	if _, err := fs.GetAttr(ctx, h); err != vfs.ErrJukebox {
		t.Errorf("GetAttr after Close = %v, want ErrJukebox (ADR 0069)", err)
	}
	if attr, err := testOpen(t, b, nil).GetAttr(ctx, h); err != nil || attr.Mode != 0o640 {
		t.Errorf("GetAttr in a new mount = %+v, %v, want the file that was made before Close (ADR 0069)", attr, err)
	}
}

// TestClose_KeepsItsError covers ADR 0069 §1: a Close that cannot store the changes says so, and a second one gives
// the same error.
func TestClose_KeepsItsError(t *testing.T) {
	b := testMake(t, testChunk)
	fs := testOpen(t, b, nil)
	fs.add(inode.Root, "a file", testRecord(vfs.TypeReg, 0))
	b.failPuts(testBlockKey, errors.New("503 for an upload"))
	before := b.puts(testBlockKey)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- fs.Close(ctx) }()
	// Close would try again until its ctx ends, with pauses on the clock of the test.
	testUntil(t, "Close tries to upload a block", func() bool { return b.puts(testBlockKey) > before })
	cancel()
	first := testGet(t, "Close returns after the end of its ctx", done)
	if first == nil {
		t.Fatal("Close = nil while no block can be uploaded, want an error (ADR 0069 §1)")
	}
	go func() { done <- fs.Close(context.Background()) }()
	if second := testGet(t, "the second Close returns", done); second != first {
		t.Errorf("the second Close = %v, want the error of the first one, %v (ADR 0069 §1)", second, first)
	}
}

// testOpenSnake is the name of a field in snake_case.
func testOpenSnake(name string) string {
	var out []rune
	for i, r := range name {
		if unicode.IsUpper(r) && i > 0 {
			out = append(out, '_')
		}
		out = append(out, unicode.ToLower(r))
	}
	return string(out)
}

// testOpenCounters adds each number in v, a struct of counters, to into. A struct in it is a group.
func testOpenCounters(into map[string]string, prefix string, v reflect.Value) {
	for i := range v.NumField() {
		name := prefix + testOpenSnake(v.Type().Field(i).Name)
		if f := v.Field(i); f.Kind() == reflect.Struct {
			testOpenCounters(into, name+".", f)
		} else {
			into[name] = fmt.Sprint(f.Interface())
		}
	}
}

// TestCounters_Attributes covers ADR 0063 §10 and ADR 0069 §1: the record at Close has every field of block.Stats,
// under its own name.
func TestCounters_Attributes(t *testing.T) {
	numbers := []inode.Number{300, 600, 900, 1200, 1500, 1800} // each in a block of its own
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		for _, n := range numbers {
			r := testRecord(vfs.TypeReg, 0)
			r.Tree = s.file(testBytes(int(n), int(testChunk)))
			s.put(n, r)
		}
	})
	fs := testOpen(t, b, func(o *Options) { o.CacheBytes = 8 * testMiB })
	for _, n := range numbers {
		if _, err := fs.getAttr(context.Background(), fs.handle(n)); err != nil {
			t.Fatalf("GetAttr of %d = %v, want nil (ADR 0069)", n, err)
		}
	}
	// One chunk is fetched, since it changes in part. Eight more are new, so nine are stored.
	fs.step(func(s *change.Step) error { return s.Write(300, 10, []byte("changed")) })
	fs.step(func(s *change.Step) error { return s.Write(300, uint64(testChunk), testBytes(1, 8*int(testChunk))) })
	fs.flush()
	if err := fs.Close(context.Background()); err != nil {
		t.Errorf("Close = %v, want nil (ADR 0069)", err)
	}

	stats := fs.Stats()
	d, m := stats.Data, stats.Meta
	if d.Gets == 0 || d.Puts == 0 || d.Gets == m.Gets || d.Puts == m.Puts || d.Gets == d.Puts || m.Gets == m.Puts || d.GetBytes == m.GetBytes ||
		d.PutBytes == m.PutBytes {
		t.Errorf("the counters are %+v, and the test needs others for data than for meta, and for gets than for puts", stats)
	}
	want := make(map[string]string)
	testOpenCounters(want, "", reflect.ValueOf(stats))
	lines := fs.log.takeOnly("block layer counters")
	if len(lines) != 1 {
		t.Fatalf("the log has %d records of the counters, want the one at Close (ADR 0069 §1)", len(lines))
	}
	got := lines[0].attrs
	for name, value := range want {
		if logged, ok := got[name]; !ok || logged != value {
			t.Errorf("the record has %s = %q, %v, want %q, that of Stats (ADR 0063 §10, ADR 0069 §1)", name, logged, ok, value)
		}
	}
	for name, value := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("the record has %s = %q, which is no field of block.Stats (ADR 0063 §10, ADR 0069 §1)", name, value)
		}
	}
}

// TestCounters covers ADR 0069: the counters of the block layer are logged every 5 minutes if they changed, and
// at the end.
func TestCounters(t *testing.T) {
	const (
		message = "block layer counters"
		every   = 5 * time.Minute
	)
	ctx := context.Background()
	fs := testOpen(t, testMake(t, testChunk), nil)
	if _, err := fs.GetAttr(ctx, fs.Root()); err != nil {
		t.Fatalf("GetAttr of the root directory = %v, want nil (ADR 0069)", err)
	}
	want := func(when string, levels ...slog.Level) {
		t.Helper()
		var got []slog.Level
		for _, line := range fs.log.takeOnly(message) {
			got = append(got, line.level)
		}
		if fmt.Sprint(got) != fmt.Sprint(levels) {
			t.Errorf("the log has %q at %v %s, want it at %v (ADR 0069)", message, got, when, levels)
		}
	}
	for i := range 2 {
		testUntil(t, fmt.Sprintf("timer %d of 5 minutes begins", i+1), func() bool { return fs.clock.timersOf(every) > i })
		if i == 1 {
			testUntil(t, "the counters are logged after 5 minutes", func() bool { return fs.log.has(message) })
			want("after 5 minutes, with a fetch", slog.LevelDebug)
		}
		fs.clock.set(time.Duration(i+1) * every)
	}
	testUntil(t, "timer 3 of 5 minutes begins", func() bool { return fs.clock.timersOf(every) > 2 })
	time.Sleep(testPause)
	want("after 10 minutes, without a fetch since the last line")
	if err := fs.Close(ctx); err != nil {
		t.Errorf("Close = %v, want nil (ADR 0069)", err)
	}
	want("after Close", slog.LevelInfo)
}
