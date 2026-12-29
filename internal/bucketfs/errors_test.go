package bucketfs

// Tests of the errors of a read, §5 of ADR 0069: which status each gives, and what is logged.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"strata/internal/inode"
	"strata/internal/store"
	"strata/internal/vfs"
	"strata/internal/volume"
)

const (
	testErrorsLostLine  = "an object of the filesystem cannot be read"
	testErrorsFaultLine = "a read broke a contract inside strata"

	// testErrorsObject is in another block of the inode file than the root directory.
	testErrorsObject inode.Number = 300

	// testErrorsSecret is in the error of the store, and must not be in the log line of lost data.
	testErrorsSecret = "a text of the store"
)

// testErrorsOpen has the files 300 and 301 in one block of the inode file. patch, if it is not nil, changes the
// stored bytes of record 300.
func testErrorsOpen(t *testing.T, patch func(raw []byte), change func(*Options)) *testFS {
	t.Helper()
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		for n := testErrorsObject; n <= testErrorsObject+1; n++ {
			r := testRecord(vfs.TypeReg, 0)
			r.Generation = uint64(n)
			s.put(n, r)
		}
		if patch != nil {
			s.patchRecord(testErrorsObject, patch)
		}
	})
	return testOpen(t, b, change)
}

// testErrorsHandle is the handle of an object of testErrorsOpen, also if its record is damaged.
func testErrorsHandle(n inode.Number) vfs.Handle { return inode.EncodeHandle(n, uint64(n)) }

// testErrorsLines takes the log, without the lines of the block layer and of the machine of §5.
func testErrorsLines(fs *testFS) []testLine {
	return slices.DeleteFunc(fs.log.take(), func(line testLine) bool {
		return line.message != testErrorsLostLine && line.message != testErrorsFaultLine
	})
}

// testErrorsNoLine checks that the log has no line of lost data and none of a fault.
func testErrorsNoLine(fs *testFS, when string) {
	fs.t.Helper()
	if lines := testErrorsLines(fs); len(lines) > 0 {
		fs.t.Errorf("the log has %+v %s, want no such line (ADR 0069 §5)", lines, when)
	}
}

// testErrorsEnded is a ctx that has ended.
func testErrorsEnded() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// TestErrors_Table covers the statuses of ADR 0069 §5. After the repair the same call succeeds, so nobody keeps
// a failure.
func TestErrors_Table(t *testing.T) {
	failing := func(err error) func(*testBucket, string) func() {
		return func(b *testBucket, key string) func() {
			b.fail(testKey(key), err)
			return func() { b.fail(nil, nil) }
		}
	}
	for _, cacheBytes := range []int64{0, 8 * testMiB} {
		for _, tc := range []struct {
			name  string
			spoil func(b *testBucket, key string) (repair func())
			ctx   context.Context
			want  vfs.Status
		}{
			{"a missing object", (*testBucket).lose, context.Background(), vfs.ErrIO},
			{"a damaged object", (*testBucket).damage, context.Background(), vfs.ErrIO},
			{"503", failing(errors.New("503 Slow Down")), context.Background(), vfs.ErrJukebox},
			{"403", failing(errors.New("403 Forbidden")), context.Background(), vfs.ErrJukebox},
			{"a time-out of the store", failing(context.DeadlineExceeded), context.Background(), vfs.ErrJukebox},
			{"a caller that has ended", func(*testBucket, string) func() { return func() {} }, testErrorsEnded(), vfs.ErrJukebox},
		} {
			t.Run(fmt.Sprintf("%s, a cache of %d bytes", tc.name, cacheBytes), func(t *testing.T) {
				fs := testErrorsOpen(t, nil, func(o *Options) { o.CacheBytes = cacheBytes })
				h := testErrorsHandle(testErrorsObject)
				repair := tc.spoil(fs.bucket, fs.inodeKey(testErrorsObject))
				for range 2 {
					if _, err := fs.getAttr(tc.ctx, h); err != tc.want {
						t.Errorf("GetAttr = %v, want %v (ADR 0069 §5)", err, tc.want)
					}
				}
				repair()
				if _, err := fs.getAttr(context.Background(), h); err != nil {
					t.Errorf("GetAttr after the repair = %v, want nil, since no failure is kept (ADR 0069 §5)", err)
				}
			})
		}
	}
}

// testErrorsBlockVersion gives an object the first byte version, and changes one more byte if isMore is set.
func testErrorsBlockVersion(version byte, isMore bool) func(b *testBucket, key string) (repair func()) {
	return func(b *testBucket, key string) func() {
		b.t.Helper()
		b.mu.Lock()
		defer b.mu.Unlock()
		p := slices.Clone(b.objects[key])
		if len(p) > 0 {
			p[0] = version
			if isMore {
				p[len(p)/2] ^= 0x40
			}
		}
		return b.swap(key, p)
	}
}

// TestErrors_LogOfLostData covers the line of ADR 0069 §5 for each kind of lost data. It also covers property 28 of
// ADR 0073 §16: the line has the block_version of a block if this release does not know it, and no other line has a
// block_version. The filesystem is plain, so it cannot hold version 1, and that is damage (ADR 0073 §5).
func TestErrors_LogOfLostData(t *testing.T) {
	wrongMode := func(raw []byte) { raw[10], raw[11] = 0xff, 0xff }
	newer := func(raw []byte) { raw[60] |= 0x10 }
	for _, tc := range []struct {
		name  string
		patch func(raw []byte)
		spoil func(b *testBucket, key string) (repair func())
		want  map[string]string // without inode, block and kind
	}{
		{"missing", nil, (*testBucket).lose, map[string]string{"reason": "missing"}},
		{"missing, by an error of the store with a text", nil, func(b *testBucket, key string) func() {
			b.fail(testKey(key), fmt.Errorf("%s: %w", testErrorsSecret, store.ErrNotFound))
			return func() { b.fail(nil, nil) }
		}, map[string]string{"reason": "missing"}},
		{"damaged", nil, (*testBucket).damage, map[string]string{"reason": "damaged"}},
		{"a wrong mode", wrongMode, nil, map[string]string{"reason": "record", "rule": "Mode"}},
		{"a newer record", newer, nil, map[string]string{"reason": "newer", "version": "1"}},
		{"a block version that is not known", nil, testErrorsBlockVersion(9, true), map[string]string{"reason": "newer", "block_version": "9"}},
		{"a block of which only the block version is wrong", nil, testErrorsBlockVersion(9, false), map[string]string{"reason": "damaged"}},
		{"the block version of an encrypted block", nil, testErrorsBlockVersion(1, true), map[string]string{"reason": "damaged"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testErrorsOpen(t, tc.patch, nil)
			tc.want["inode"] = fmt.Sprint(uint64(testErrorsObject))
			if tc.spoil != nil {
				key := fs.inodeKey(testErrorsObject)
				tc.want["block"], tc.want["kind"] = key, "inode-file"
				tc.spoil(fs.bucket, key)
			}
			testErrorsLines(fs)
			if _, err := fs.GetAttr(context.Background(), testErrorsHandle(testErrorsObject)); err != vfs.ErrIO {
				t.Errorf("GetAttr = %v, want ErrIO (ADR 0069 §5)", err)
			}
			lines := testErrorsLines(fs)
			if len(lines) != 1 || lines[0].message != testErrorsLostLine || lines[0].level != slog.LevelError {
				t.Fatalf("the log has %+v, want one line at Error, %q (ADR 0069 §5)", lines, testErrorsLostLine)
			}
			if !maps.Equal(lines[0].attrs, tc.want) {
				t.Errorf("the line has %v, want %v (ADR 0069 §5)", lines[0].attrs, tc.want)
			}
			for name, value := range lines[0].attrs {
				if strings.Contains(value, testErrorsSecret) {
					t.Errorf("the attribute %s is %q, want nothing of the text of the store (ADR 0069 §5)", name, value)
				}
			}
			if tc.patch != nil {
				if _, err := fs.GetAttr(context.Background(), testErrorsHandle(testErrorsObject+1)); err != nil {
					t.Errorf("GetAttr of the next record = %v, want nil, since each record is judged alone (ADR 0065 §2)", err)
				}
			}
		})
	}
	t.Run("a free record of the root directory", func(t *testing.T) {
		b := testMake(t, testChunk)
		fs := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
		root := testStocked(t, b, func(s *testStock) {
			s.put(2, testRecord(vfs.TypeReg, 0))
			s.patchRecord(inode.Root, func(raw []byte) { clear(raw) })
		})
		// The mount itself never moves to such a root.
		testMust(t, "Sets.Move", fs.points.Sets().Move(root))
		if _, err := fs.GetAttr(context.Background(), fs.Root()); err != vfs.ErrIO {
			t.Errorf("GetAttr of the root directory with a free record = %v, want ErrIO (ADR 0069 §5)", err)
		}
		lines := testErrorsLines(fs)
		if len(lines) != 1 || lines[0].message != testErrorsLostLine || lines[0].level != slog.LevelError ||
			lines[0].attrs["inode"] != "1" || lines[0].attrs["reason"] != "record" {
			t.Errorf("the log has %+v, want one line at Error, %q, with the inode 1 and the reason record (ADR 0069 §5)", lines, testErrorsLostLine)
		}
	})
}

// TestErrors_AwayAndEndedLogNoLostData covers ADR 0069 §5: a store that is away and a call that has ended say
// nothing about the data.
func TestErrors_AwayAndEndedLogNoLostData(t *testing.T) {
	h := testErrorsHandle(testErrorsObject)
	t.Run("away and ended", func(t *testing.T) {
		fs := testErrorsOpen(t, nil, nil)
		fs.bucket.fail(testBlockKey, errors.New("503 Slow Down"))
		if _, err := fs.GetAttr(context.Background(), h); err != vfs.ErrJukebox {
			t.Errorf("GetAttr while the store is away = %v, want ErrJukebox (ADR 0069 §5)", err)
		}
		testErrorsNoLine(fs, "after a store that is away")
		fs.bucket.fail(nil, nil)
		if _, err := fs.GetAttr(testErrorsEnded(), h); err != vfs.ErrJukebox {
			t.Errorf("GetAttr with a ctx that has ended = %v, want ErrJukebox (ADR 0069 §5)", err)
		}
		testErrorsNoLine(fs, "after a call that has ended")
	})
	t.Run("a damaged record in the cache", func(t *testing.T) {
		fs := testErrorsOpen(t, func(raw []byte) { raw[10], raw[11] = 0xff, 0xff }, func(o *Options) { o.CacheBytes = 8 * testMiB })
		if _, err := fs.getAttr(context.Background(), h); err != vfs.ErrIO {
			t.Errorf("GetAttr of a damaged record = %v, want ErrIO (ADR 0069 §5)", err)
		}
		if lines := testErrorsLines(fs); len(lines) != 1 || lines[0].message != testErrorsLostLine {
			t.Errorf("the log has %+v, want one line %q (ADR 0069 §5)", lines, testErrorsLostLine)
		}
		before := fs.bucket.gets(testBlockKey)
		if _, err := fs.getAttr(testErrorsEnded(), h); err != vfs.ErrJukebox {
			t.Errorf("GetAttr of a damaged record with a ctx that has ended = %v, want ErrJukebox (ADR 0069 §5)", err)
		}
		testErrorsNoLine(fs, "after a call that has ended, with the block in the cache")
		if gets := fs.bucket.gets(testBlockKey) - before; gets != 0 {
			t.Errorf("the second GetAttr sent %d reads, and the test needs its blocks in the cache", gets)
		}
	})
}

// testErrorsPanics is a volume.Objects whose Get of a block panics while isArmed is true.
type testErrorsPanics struct {
	volume.Objects
	isArmed atomic.Bool
}

func (p *testErrorsPanics) Get(ctx context.Context, key string) ([]byte, error) {
	if p.isArmed.Load() && testBlockKey(key) {
		panic("a panic of the test, in Get")
	}
	return p.Objects.Get(ctx, key)
}

// testErrorsPanicking is testErrorsOpen with a store whose Get panics from now to the end of the test.
func testErrorsPanicking(t *testing.T) *testFS {
	t.Helper()
	p := &testErrorsPanics{}
	fs := testErrorsOpen(t, nil, func(o *Options) {
		p.Objects = o.Objects
		o.Objects = p
	})
	t.Cleanup(func() { p.isArmed.Store(false) })
	p.isArmed.Store(true)
	return fs
}

// TestErrors_FaultOfStrata covers ADR 0069 §5: a fault of strata gives ErrIO and a line of its own, and says
// nothing about the data.
func TestErrors_FaultOfStrata(t *testing.T) {
	const want = "block: a fetch failed inside strata"
	fs := testErrorsPanicking(t)
	if _, err := fs.GetAttr(context.Background(), testErrorsHandle(testErrorsObject)); err != vfs.ErrIO {
		t.Errorf("GetAttr after a panic in the fetch = %v, want ErrIO (ADR 0069 §5)", err)
	}
	lines := testErrorsLines(fs)
	if len(lines) != 1 || lines[0].message != testErrorsFaultLine || lines[0].level != slog.LevelError || lines[0].attrs["err"] != want {
		t.Errorf("the log has %+v, want one line at Error, %q, with the err %q (ADR 0069 §5)", lines, testErrorsFaultLine, want)
	}
}
