package bucketfs

// Tests of the answers of a mount at the edges: a mount that takes no changes, the largest size, sticky directories, the
// order of refusals, the verifier of an exclusive creation, and what a bucket shows.
//
// Spec: ADR 0069 §1, §3, §5, §6, §7 and §8, and the comments of internal/vfs/vfs.go. Also ADR 0007 §1, §3 and §4,
// ADR 0014 §8, ADR 0026 §1 and §2, ADR 0029 §1, ADR 0032 §6, ADR 0061 §5, ADR 0062 §3, §5 and §6, ADR 0063 §7 and §8,
// ADR 0067 §9, ADR 0068 §6 and §9, ADR 0077 §1, and the README.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/point"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/vfs"
)

// testEdgeStabilities is every stability that a Write can ask for.
var testEdgeStabilities = []vfs.Stability{vfs.Unstable, vfs.DataSync, vfs.FileSync}

// testEdgeServer asks for the time of the server.
var testEdgeServer = vfs.SetTime{How: vfs.SetToServerTime}

// testEdgeClient asks for a time of the client, this long after testStart.
func testEdgeClient(d time.Duration) vfs.SetTime {
	return vfs.SetTime{How: vfs.SetToClientTime, Time: testStart.Add(d)}
}

// testEdgeCallers are the two callers that most tests here compare.
var testEdgeCallers = []struct {
	name   string
	caller vfs.Caller
}{
	{"the owner", testOwner},
	{"somebody else", testOther},
}

// testEdgeKind is the entry of testMakingKinds with this name.
func testEdgeKind(t testing.TB, name string) testMakingKind {
	t.Helper()
	i := slices.IndexFunc(testMakingKinds, func(k testMakingKind) bool { return k.name == name })
	if i < 0 {
		t.Fatalf("testMakingKinds has no %q, and the test needs it", name)
	}
	return testMakingKinds[i]
}

// testEdgeState is what a refused call must leave as it was: the attributes and the change counter of a file, its
// contents, and the writes that the bucket got.
type testEdgeState struct {
	n       inode.Number
	object  testSetAttrState
	content []byte
	puts    int
}

// testEdgeWatch notes the state of the file n, which has this content. It stores all changes first.
func testEdgeWatch(fs *testFS, n inode.Number, content []byte) testEdgeState {
	fs.t.Helper()
	fs.flush()
	return testEdgeState{n, testSetAttrStateOf(fs, n), content, fs.bucket.puts(testAny)}
}

// testEdgeUnchanged checks that the file still has the state before, and that a point has nothing to store.
func testEdgeUnchanged(fs *testFS, when string, before testEdgeState) {
	fs.t.Helper()
	testSetAttrUnchanged(fs, when, before.n, before.object)
	testReadWant(fs, when, fs.handle(before.n), before.content, 0, uint32(len(before.content))+testChunk)
	testEdgeNoWrite(fs, when, before.puts)
}

// testEdgeNoWrite checks that a flush sends no write, and that none came since the bucket had got before.
func testEdgeNoWrite(fs *testFS, when string, before int) {
	fs.t.Helper()
	fs.flush()
	if made := fs.bucket.puts(testAny) - before; made != 0 {
		fs.t.Errorf("the bucket got %d writes %s, want none (ADR 0069 §6, §7)", made, when)
	}
}

// testEdgeLost is a mount of b that has lost its bucket to another writer, as in TestRules_LostToAnotherWriter.
func testEdgeLost(t *testing.T, b *testBucket) *testFS {
	t.Helper()
	first, fs := testOpen(t, b, nil), testOpen(t, b, nil)
	testRulesAbandon(fs)
	mkdir := testEdgeKind(t, "Mkdir")
	if err := mkdir.do(first, testOwner, first.Root(), "of the first mount", vfs.SetAttr{}).err; err != nil {
		t.Fatalf("Mkdir in the first mount = %v, want nil (ADR 0068 §6)", err)
	}
	if err := mkdir.do(fs, testOwner, fs.Root(), "of the second mount", vfs.SetAttr{}).err; err != vfs.ErrIO {
		t.Fatalf("Mkdir whose point finds another writer = %v, want ErrIO (ADR 0068 §9)", err)
	}
	if !fs.log.has(testRulesTheirsLine) {
		t.Fatalf("the log has no line %q, and the test needs a mount that lost its bucket (ADR 0067 §9)", testRulesTheirsLine)
	}
	return fs
}

// testEdgeReadOnly is a read-only mount of b.
func testEdgeReadOnly(t *testing.T, b *testBucket) *testFS {
	t.Helper()
	return testOpen(t, b, func(o *Options) { o.ReadOnly = true })
}

// testEdgeAccess asks for every bit, with a limit.
func testEdgeAccess(fs *testFS, c vfs.Caller, h vfs.Handle) (uint32, error) {
	fs.t.Helper()
	const all = vfs.AccessRead | vfs.AccessLookup | vfs.AccessModify | vfs.AccessExtend | vfs.AccessDelete | vfs.AccessExecute
	type answer struct {
		bits uint32
		err  error
	}
	a := testRulesGet(fs.t, "Access", func() answer {
		bits, err := fs.Access(context.Background(), c, h, all)
		return answer{bits, err}
	})
	return a.bits, a.err
}

// testEdgeStat is the error of an FSStat, with a limit.
func testEdgeStat(fs *testFS, h vfs.Handle) error {
	fs.t.Helper()
	return testRulesGet(fs.t, "FSStat", func() error {
		_, err := fs.FSStat(context.Background(), h)
		return err
	})
}

// testEdgeClose closes a mount that has no fault.
func testEdgeClose(fs *testFS) {
	fs.t.Helper()
	if err := testRulesGet(fs.t, "Close", func() error { return fs.Close(context.Background()) }); err != nil {
		fs.t.Fatalf("Close = %v, want nil (ADR 0069 §1)", err)
	}
}

// TestEdge_NoPinner covers ADR 0069 §1: a mount is a vfs.FS "and no optional interface of internal/vfs". Pins would add
// states to an object (ADR 0014 §8).
func TestEdge_NoPinner(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	if _, ok := any(fs.FS).(vfs.Pinner); ok {
		t.Error("a mount is a vfs.Pinner, want no optional interface of internal/vfs (ADR 0069 §1): pins would add states to an object (ADR 0014 §8)")
	}
}

// testEdgeNoCondition is a store that answers 501 to each conditional write. Unlike testRulesNoCondition, it lets puts
// of the bucket count those writes too.
type testEdgeNoCondition struct{ *testBucket }

func (b testEdgeNoCondition) PutIfMatch(ctx context.Context, key string, _ []byte, _ string) (string, error) {
	if err := b.beginPut(ctx, key); err != nil {
		return "", err
	}
	return "", fmt.Errorf("put %s: %w", key, store.ErrUnsupported)
}

// TestEdge_ReadOnlyWritesNothing covers ADR 0069 §1 and §6: a read-only mount answers each read, refuses each change,
// and sends no write in its whole life, also if it may write without a condition.
func TestEdge_ReadOnlyWritesNothing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(b *testBucket, o *Options)
	}{
		{"a usual store", func(*testBucket, *Options) {}},
		{"AllowUnconditional and a store without conditional writes", func(b *testBucket, o *Options) {
			o.Objects = testEdgeNoCondition{b}
			o.AllowUnconditional = true
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := testRulesStock(t)
			before := b.puts(testAny)
			fs := testOpen(t, b, func(o *Options) {
				o.ReadOnly = true
				tc.change(b, o)
			})
			h := testRulesHandlesOf(fs)
			reads := func(when string) {
				t.Helper()
				for _, r := range testRulesReads(fs, h, testRulesContent()) {
					if err := testRulesGet(t, r.name+" "+when, r.call); err != nil {
						t.Errorf("%s %s: %v, want the right answer (ADR 0069 §3)", r.name, when, err)
					}
				}
			}
			reads("in a read-only mount")
			testRulesWantRefused(t, "in a read-only mount", testRulesChanges(fs, h), vfs.ErrROFS, "ADR 0069 §6")
			for _, who := range testEdgeCallers {
				for _, how := range testEdgeStabilities {
					if got := testWriteCall(fs, who.caller, h.file, 3, []byte("refused"), how); got.err != vfs.ErrROFS || got.count != 0 {
						t.Errorf("Write with %d by %s in a read-only mount = %d, %v, want 0 and ErrROFS (ADR 0069 §6)",
							how, who.name, got.count, got.err)
					}
				}
			}
			reads("after the refused changes")
			if err := testCommitCall(fs, h.file, 0, 0); err != nil {
				t.Errorf("Commit in a read-only mount = %v, want nil (ADR 0069 §7)", err)
			}
			testEdgeClose(fs)
			if made := b.puts(testAny) - before; made != 0 {
				t.Errorf("a read-only mount sent %d writes, want none (ADR 0069 §1)", made)
			}
		})
	}
}

// TestEdge_ReadOnlyLayerStoresNothing covers ADR 0069 §1, step 4: the block layer of a read-only mount cannot store a
// block, whatever the calls above it do.
func TestEdge_ReadOnlyLayerStoresNothing(t *testing.T) {
	for _, isReadOnly := range []bool{true, false} {
		t.Run(fmt.Sprintf("read-only: %v", isReadOnly), func(t *testing.T) {
			b := testMake(t, testChunk)
			fs := testOpen(t, b, func(o *Options) { o.ReadOnly = isReadOnly })
			p := testBytes(77, 1000)
			ref, err := fs.layer.Name(seal.KindData, p)
			testMust(t, "Name of a block", err)
			before := b.puts(testAny)
			err = testRulesGet(t, "Store", func() error { return fs.layer.Store(context.Background(), ref, p) })
			made := b.puts(testAny) - before
			if isReadOnly {
				if !errors.Is(err, store.ErrUnsupported) || made != 0 {
					t.Errorf("Store in a read-only mount = %v, with %d writes, want store.ErrUnsupported and none (ADR 0069 §1)", err, made)
				}
				return
			}
			if err != nil || made != 1 {
				t.Errorf("Store in a writable mount = %v, with %d writes, want nil and one (ADR 0069 §1)", err, made)
			}
		})
	}
}

// The files and the symlink of testEdgeModes, which testOwner owns.
const (
	testEdgeZero  = inode.Number(2) // of mode 0
	testEdgeOwned = inode.Number(3) // of mode 0600
	testEdgeLink  = inode.Number(4)
)

// testEdgeModes is a bucket with the files testEdgeZero and testEdgeOwned, which have the content of testReadContent,
// and with testEdgeLink.
func testEdgeModes(t *testing.T) *testBucket {
	t.Helper()
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s,
			dir.Entry{Number: uint64(testEdgeZero), Type: vfs.TypeReg, Name: "zero"},
			dir.Entry{Number: uint64(testEdgeOwned), Type: vfs.TypeReg, Name: "owned"},
			dir.Entry{Number: uint64(testEdgeLink), Type: vfs.TypeLnk, Name: "link"})
		for n, mode := range map[inode.Number]uint32{testEdgeZero: 0, testEdgeOwned: 0o600} {
			r := testRecord(vfs.TypeReg, 0)
			r.Mode = mode
			r.Tree = s.file(testReadContent(n))
			s.put(n, r)
		}
		link := testRecord(vfs.TypeLnk, 0)
		link.Tree = s.file([]byte("target"))
		s.put(testEdgeLink, link)
	})
	return b
}

// TestEdge_RightsOnReadOnlyAndLostMounts covers ADR 0069 §3 and §6: a mount that takes no changes judges a read as any
// other mount does, promises no write in Access, and refuses a change before it looks at the object.
func TestEdge_RightsOnReadOnlyAndLostMounts(t *testing.T) {
	size, mode := testSetAttrTo(uint64(1)), testSetAttrTo(uint32(0o644))
	for _, tc := range []struct {
		name string
		open func(t *testing.T, b *testBucket) *testFS
	}{
		{"a read-only mount", testEdgeReadOnly},
		{"a lost mount", testEdgeLost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := tc.open(t, testEdgeModes(t))
			for _, file := range []struct {
				n    inode.Number
				bits uint32 // of the owner
			}{
				{testEdgeZero, 0},
				{testEdgeOwned, vfs.AccessRead},
			} {
				h := fs.handle(file.n)
				testReadWant(fs, "by its owner in "+tc.name, h, testReadContent(file.n), 0, 3*testChunk)
				if got := testReadCall(fs, testOther, h, 0, 3*testChunk); got.err != vfs.ErrAcces || len(got.data) != 0 {
					t.Errorf("Read of the file %d by somebody else = %d bytes, %v, want none and ErrAcces (ADR 0069 §3)",
						file.n, len(got.data), got.err)
				}
				for i, who := range testEdgeCallers {
					want := file.bits
					if i > 0 {
						want = 0
					}
					if got, err := testEdgeAccess(fs, who.caller, h); err != nil || got != want {
						t.Errorf("Access of the file %d by %s = %#x, %v, want %#x and nil (ADR 0069 §3)", file.n, who.name, got, err, want)
					}
					if got := testWriteCall(fs, who.caller, h, 0, []byte{1}, vfs.Unstable); got.err != vfs.ErrROFS || got.count != 0 {
						t.Errorf("Write to the file %d by %s = %d, %v, want 0 and ErrROFS (ADR 0069 §6)", file.n, who.name, got.count, got.err)
					}
					_, err := testSetAttrCall(fs, who.caller, h, vfs.SetAttr{Mode: mode})
					testMutateWant(t, fmt.Sprintf("SetAttr of the file %d by %s", file.n, who.name), err, vfs.ErrROFS, "§6")
				}
			}
			if got := testReadCall(fs, testOwner, fs.handle(testEdgeLink), 0, 10); got.err != vfs.ErrInval || len(got.data) != 0 {
				t.Errorf("Read of a symlink = %d bytes, %v, want none and ErrInval (ADR 0069 §3)", len(got.data), got.err)
			}
		})
	}
	t.Run("a writable mount", func(t *testing.T) {
		fs := testOpen(t, testEdgeModes(t), nil)
		h := fs.handle(testEdgeLink)
		before := testSetAttrStateOf(fs, testEdgeLink)
		_, err := testSetAttrCall(fs, testOwner, h, vfs.SetAttr{Size: size, UID: testSetAttrTo(testOther.UID)})
		testMutateWant(t, "SetAttr of a size and a foreign owner of a symlink", err, vfs.ErrInval, "§7")
		testSetAttrUnchanged(fs, "after a refused SetAttr", testEdgeLink, before)

		testMutateWant(t, "Remove of the symlink", testRemoveFile(fs, testOwner, fs.Root(), "link"), nil, "§8")
		testMutateWant(t, "Read of a removed symlink", testReadCall(fs, testOwner, h, 0, 10).err, vfs.ErrStale, "§3")
		testMutateWant(t, "Write to a removed symlink", testWriteCall(fs, testOwner, h, 0, []byte{1}, vfs.Unstable).err, vfs.ErrStale, "§7")
		_, err = testSetAttrCall(fs, testOwner, h, vfs.SetAttr{Size: size})
		testMutateWant(t, "SetAttr of the size of a removed symlink", err, vfs.ErrStale, "§7")
	})
}

// TestEdge_LostMountComesFirst covers ADR 0068 §9 and ADR 0069 §6: a mount that lost its bucket says so before it looks
// at a guard or a size.
func TestEdge_LostMountComesFirst(t *testing.T) {
	fs := testEdgeLost(t, testRulesStock(t))
	h := testRulesHandlesOf(fs)
	limit := fs.MaxFileSize()
	over := vfs.SetAttr{Size: testSetAttrTo(limit + 1)}
	guarded := vfs.SetAttr{Mode: testSetAttrTo(uint32(0o600)), Guard: testSetAttrTo(testStart.Add(-time.Hour))}
	_, err := testSetAttrCall(fs, testOwner, h.file, guarded)
	testMutateWant(t, "SetAttr with a wrong guard in a lost mount", err, vfs.ErrROFS, "§6")
	_, err = testSetAttrCall(fs, testOwner, h.file, over)
	testMutateWant(t, "SetAttr with a size above the largest in a lost mount", err, vfs.ErrROFS, "§6")
	for _, k := range testMakingKinds {
		if k.hasSize {
			testMutateWant(t, k.name+" with a size above the largest in a lost mount", k.do(fs, testOwner, h.root, "new", over).err, vfs.ErrROFS, "§6")
		}
	}
	for _, how := range testEdgeStabilities {
		if got := testWriteCall(fs, testOwner, h.file, limit, []byte{1}, how); got.err != vfs.ErrROFS || got.count != 0 {
			t.Errorf("Write with %d at MaxFileSize in a lost mount = %d, %v, want 0 and ErrROFS (ADR 0069 §6)", how, got.count, got.err)
		}
	}
}

// TestEdge_WriteAtTheLimit covers ADR 0069 §7 and ADR 0007: no byte is written at MaxFileSize or after it, and no offset
// wraps.
func TestEdge_WriteAtTheLimit(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h, limit := fs.handle(2), fs.MaxFileSize()
	before := testEdgeWatch(fs, 2, testReadContent(2))
	fs.clock.set(time.Minute)
	for _, how := range testEdgeStabilities {
		for _, tc := range []struct {
			name   string
			off    uint64
			length int
		}{
			{"1 byte at MaxFileSize", limit, 1},
			{"1 byte at MaxFileSize + 1", limit + 1, 1},
			{"20 bytes at 2^64 - 20", math.MaxUint64 - 19, 20},
			{"1 byte at 2^64 - 1", math.MaxUint64, 1},
		} {
			if got := testWriteCall(fs, testOwner, h, tc.off, testBytes(9, tc.length), how); got.err != vfs.ErrFBig || got.count != 0 {
				t.Errorf("Write with %d of %s = %d, %v, want 0 and ErrFBig (ADR 0069 §7, ADR 0007)", how, tc.name, got.count, got.err)
			}
		}
		if got := testWriteCall(fs, testOwner, h, math.MaxUint64, nil, how); got != (testWriteAnswer{0, vfs.FileSync, nil}) {
			t.Errorf("an empty Write with %d at 2^64 - 1 = %+v, want 0, FileSync and nil (ADR 0069 §7)", how, got)
		}
	}
	testEdgeUnchanged(fs, "after the refused Writes", before)

	other, p := fs.handle(4), testBytes(9, 5)
	if got := testWriteCall(fs, testOwner, h, limit-2, p, vfs.FileSync); got != (testWriteAnswer{2, vfs.FileSync, nil}) {
		t.Errorf("Write of 5 bytes at MaxFileSize - 2 = %+v, want 2, FileSync and nil (ADR 0069 §7, ADR 0007)", got)
	}
	if got := testWriteCall(fs, testOwner, other, limit-2, p[3:], vfs.FileSync); got != (testWriteAnswer{2, vfs.FileSync, nil}) {
		t.Errorf("Write of 2 bytes at MaxFileSize - 2 = %+v, want 2, FileSync and nil (ADR 0069 §7, ADR 0007)", got)
	}
	second := testSetAttrSecond(fs)
	for _, tc := range []struct {
		name string
		h    vfs.Handle
		want []byte
	}{
		{"the file whose Write was cut", h, p[:2]},
		{"the file whose Write was whole", other, p[3:]},
	} {
		if size := testMakingAttr(second, tc.h).Size; size != limit {
			t.Errorf("in a second mount %s has the size %d, want MaxFileSize, %d (ADR 0069 §7)", tc.name, size, limit)
		}
		if got := testReadCall(second, testOwner, tc.h, limit-2, 10); got.err != nil || !got.eof || !bytes.Equal(got.data, tc.want) {
			t.Errorf("in a second mount the last bytes of %s are %v, %v, %v, want %v, true and nil (ADR 0069 §7)",
				tc.name, got.data, got.eof, got.err, tc.want)
		}
	}
	if got := testWriteCall(fs, testOwner, other, limit, []byte{1}, vfs.FileSync); got.err != vfs.ErrFBig || got.count != 0 {
		t.Errorf("Write after the last byte of the largest file = %d, %v, want 0 and ErrFBig (ADR 0069 §7, ADR 0007)", got.count, got.err)
	}
}

// TestEdge_CreateAtTheLimit covers ADR 0069 §7 and ADR 0007: a new file can have the largest size.
func TestEdge_CreateAtTheLimit(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	limit := fs.MaxFileSize()
	a := testEdgeKind(t, "Create with excl").do(fs, testOwner, fs.Root(), "largest", vfs.SetAttr{Size: &limit})
	if a.err != nil || a.attr.Size != limit {
		t.Fatalf("Create with the size MaxFileSize = the size %d, %v, want %d and nil (ADR 0069 §7, ADR 0007)", a.attr.Size, a.err, limit)
	}
	if size := testMakingAttr(fs, a.h).Size; size != limit {
		t.Errorf("GetAttr of a file made with the size MaxFileSize has the size %d, want %d (ADR 0069 §7)", size, limit)
	}
}

// TestEdge_StickyDirectory covers ADR 0069 §8 and ADR 0026 §1 and §2: the sticky bit speaks only of a name that is
// there, and only to somebody whom the mode lets change the directory.
func TestEdge_StickyDirectory(t *testing.T) {
	const (
		sticky     = inode.Number(300) // of 01777
		stickyFile = inode.Number(310)
		stickyLink = inode.Number(311)
		closed     = inode.Number(301) // of 01755
		closedFile = inode.Number(320)
		closedDir  = inode.Number(321)
		closedLink = inode.Number(322)
	)
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s,
			dir.Entry{Number: uint64(sticky), Type: vfs.TypeDir, Name: "sticky"},
			dir.Entry{Number: uint64(closed), Type: vfs.TypeDir, Name: "closed"})
		d := testRecord(vfs.TypeDir, inode.Root)
		d.Mode = 0o1777
		d.Dir = s.names(
			dir.Entry{Number: uint64(stickyFile), Type: vfs.TypeReg, Name: "file"},
			dir.Entry{Number: uint64(stickyLink), Type: vfs.TypeLnk, Name: "link"})
		s.put(sticky, d)
		d = testRecord(vfs.TypeDir, inode.Root)
		d.Mode, d.NLink = 0o1755, 3
		d.Dir = s.names(
			dir.Entry{Number: uint64(closedFile), Type: vfs.TypeReg, Name: "file"},
			dir.Entry{Number: uint64(closedDir), Type: vfs.TypeDir, Name: "directory"},
			dir.Entry{Number: uint64(closedLink), Type: vfs.TypeLnk, Name: "link"})
		s.put(closed, d)

		s.put(stickyFile, testRecord(vfs.TypeReg, 0))
		link := testRecord(vfs.TypeLnk, 0)
		link.Tree = s.file([]byte("target"))
		s.put(stickyLink, link)
		for n, r := range map[inode.Number]inode.Record{
			closedFile: testRecord(vfs.TypeReg, 0),
			closedDir:  testRecord(vfs.TypeDir, closed),
			closedLink: testRecord(vfs.TypeLnk, 0),
		} {
			r.UID, r.GID = testOther.UID, testOther.GID
			if r.Type == vfs.TypeLnk {
				r.Tree = s.file([]byte("target"))
			}
			s.put(n, r)
		}
	})
	fs := testOpen(t, b, nil)

	h := fs.handle(sticky)
	for _, k := range testRemoveKinds {
		testMutateWant(t, k.name+" of an absent name in a sticky directory", k.call(fs, testOther, h, "nothing"), vfs.ErrNoEnt, "§8")
	}
	for _, to := range []string{"file", "new"} {
		testMutateWant(t, fmt.Sprintf("Rename of an absent name to %q in a sticky directory", to),
			testRenameDo(fs, testOther, h, "nothing", h, to), vfs.ErrNoEnt, "§8")
	}
	testMutateWant(t, "Remove of a foreign symlink in a sticky directory", testRemoveFile(fs, testOther, h, "link"), vfs.ErrPerm, "§8")
	testRemoveWantName(t, fs, sticky, "file", stickyFile)
	testRemoveWantName(t, fs, sticky, "link", stickyLink)
	testRemoveWantName(t, fs, sticky, "new", 0)
	testMutateWant(t, "Remove of a symlink in a sticky directory by its owner", testRemoveFile(fs, testOwner, h, "link"), nil, "§8")
	testRemoveWantName(t, fs, sticky, "link", 0)

	h = fs.handle(closed)
	for name, n := range map[string]inode.Number{"file": closedFile, "directory": closedDir, "link": closedLink} {
		for _, k := range testRemoveKinds {
			testMutateWant(t, fmt.Sprintf("%s of the own %s in a directory of 01755", k.name, name), k.call(fs, testOther, h, name), vfs.ErrAcces, "§8")
			testRemoveWantName(t, fs, closed, name, n)
		}
	}
}

// TestEdge_StickyBitComesAndGoes covers ADR 0069 §8 and ADR 0026 §1 and §2: each removal is judged by the mode and the
// owner of that moment, also in a new mount.
func TestEdge_StickyBitComesAndGoes(t *testing.T) {
	const d = inode.Number(300)
	names := map[string]inode.Number{"first": 310, "second": 311, "third": 312, "fourth": 313}
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: uint64(d), Type: vfs.TypeDir, Name: "open"})
		r := testRecord(vfs.TypeDir, inode.Root)
		r.Mode = 0o777
		var entries []dir.Entry
		for name, n := range names {
			entries = append(entries, dir.Entry{Number: uint64(n), Type: vfs.TypeReg, Name: name})
			s.put(n, testRecord(vfs.TypeReg, 0))
		}
		r.Dir = s.names(entries...)
		s.put(d, r)
	})
	fs := testOpen(t, b, nil)
	h := fs.handle(d)
	setMode := func(mode uint32) {
		t.Helper()
		testSetAttrDo(fs, fmt.Sprintf("the mode %#o of the directory", mode), testOwner, h, vfs.SetAttr{Mode: &mode})
	}
	remove := func(when, name string, want error) {
		t.Helper()
		testMutateWant(t, "Remove by somebody else "+when, testRemoveFile(fs, testOther, h, name), want, "§8")
		n := names[name]
		if want == nil {
			n = 0
		}
		testRemoveWantName(t, fs, d, name, n)
	}

	remove("with the stored mode 0777", "first", nil)
	setMode(0o1777)
	remove("with the mode 01777", "second", vfs.ErrPerm)
	testMutateWant(t, "Rename by somebody else with the mode 01777", testRenameDo(fs, testOther, h, "second", h, "new"), vfs.ErrPerm, "§8")
	testRemoveWantName(t, fs, d, "second", names["second"])
	testRemoveWantName(t, fs, d, "new", 0)
	testSetAttrDo(fs, "root gives the file away", testSetAttrRoot, fs.handle(names["second"]), vfs.SetAttr{UID: testSetAttrTo(testOther.UID)})
	remove("who has got the file, with the mode 01777", "second", nil)
	setMode(0o777)
	remove("with the mode 0777 again", "third", nil)
	setMode(0o1777)
	testEdgeClose(fs)
	fs = testOpen(t, b, nil)
	remove("with the mode 01777 in a new mount", "fourth", vfs.ErrPerm)
}

// TestEdge_OwnersOfWhatIsMade covers ADR 0069 §8, step 4: a group that the caller may not give is left out and the mode
// stays, root gives any owner and group, and a point stores all of that.
func TestEdge_OwnersOfWhatIsMade(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	type made struct {
		what     string
		h        vfs.Handle
		uid, gid uint32
	}
	var all []made
	var mode uint32 = 0o2775
	a := testEdgeKind(t, "Mkdir").do(fs, testOwner, fs.Root(), "shared", vfs.SetAttr{Mode: &mode, GID: testSetAttrTo(testOther.GID)})
	if a.err != nil {
		t.Fatalf("Mkdir with a group that the caller is not in = %v, want nil (ADR 0069 §8)", a.err)
	}
	shared := a.h
	all = append(all, made{"the directory of the owner", a.h, testOwner.UID, testOwner.GID})
	for _, name := range []string{"Create", "Mkdir", "Symlink"} {
		sa := vfs.SetAttr{UID: testSetAttrTo(uint32(900)), GID: testSetAttrTo(uint32(901))}
		a := testEdgeKind(t, name).do(fs, testSetAttrRoot, fs.Root(), "by root with "+name, sa)
		if a.err != nil {
			t.Fatalf("%s by root with an owner and a group = %v, want nil (ADR 0069 §8)", name, a.err)
		}
		all = append(all, made{"what root made with " + name, a.h, 900, 901})
	}
	check := func(fs *testFS, when string) {
		t.Helper()
		for _, m := range all {
			if attr := testMakingAttr(fs, m.h); attr.UID != m.uid || attr.GID != m.gid {
				t.Errorf("%s has %s the owner and the group %d:%d, want %d:%d (ADR 0069 §8)", m.what, when, attr.UID, attr.GID, m.uid, m.gid)
			}
		}
		if got := testMakingAttr(fs, shared).Mode; got != mode {
			t.Errorf("the directory made with the mode %#o has %s the mode %#o (ADR 0069 §8)", mode, when, got)
		}
	}
	check(fs, "in the first mount")
	fs.flush()
	check(testSetAttrSecond(fs), "in a second mount")
}

// TestEdge_CreationOverAFreeRecord covers ADR 0069 §8, the last row of the table: the name is there, and the record that
// it names is free.
func TestEdge_CreationOverAFreeRecord(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) { testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeReg, Name: "x"}) })
	fs := testOpen(t, b, nil)
	puts := b.puts(testAny)
	for _, k := range testMakingKinds {
		a := k.do(fs, testOwner, fs.Root(), "x", vfs.SetAttr{})
		if k.isGiving || !k.hasAttrs {
			testMutateWant(t, k.name+" of a name whose record is free", a.err, vfs.ErrIO, "§8")
			testMutateWantLine(t, fs, testMutateMatchLine, slog.LevelError,
				map[string]string{"directory": "1", "inode": "300", "reason": "free"}, "§5")
		} else {
			testMutateWant(t, k.name+" of a name whose record is free", a.err, vfs.ErrExist, "§8")
			testMutateWantNoLine(t, fs, testMutateMatchLine, "§5")
		}
		testMutateWantNoLine(t, fs, testMutateLostLine, "§5")
	}
	testEdgeNoWrite(fs, "after the refused creations", puts)
	testRemoveWantName(t, fs, inode.Root, "x", 300)
}

// TestEdge_NamesOfCreations covers ADR 0069 §6 and §8: the mount is asked first, then the name, and then the size and the
// handles. ADR 0032 §6 has the mount first too, and ADR 0007 §4 has the name before the size, and the size before the
// handles.
func TestEdge_NamesOfCreations(t *testing.T) {
	const bad = "a\xff"
	b := testMake(t, testChunk)
	fs := testOpen(t, b, nil)
	readOnly := testEdgeReadOnly(t, b)
	malformed := testMakingMalformed
	for _, k := range testMakingKinds {
		a := k.do(fs, testOwner, malformed, bad, vfs.SetAttr{})
		testMutateWant(t, k.name+" of a name that is not UTF-8, with a malformed handle", a.err, vfs.ErrInval, "§6")
		if k.hasSize {
			a = k.do(fs, testOwner, malformed, bad, vfs.SetAttr{Size: testSetAttrTo(fs.MaxFileSize() + 1)})
			testMutateWant(t, k.name+" of a name that is not UTF-8, with a size above the largest", a.err, vfs.ErrInval, "§6")
		}
	}
	for _, tc := range []struct {
		what   string
		fs     *testFS
		h      vfs.Handle
		toName string
		want   error
	}{
		{"256 bytes that are not UTF-8", fs, fs.Root(), strings.Repeat("\xff", 256), vfs.ErrNameTooLong},
		{"a name that is not UTF-8, with malformed handles", fs, malformed, bad, vfs.ErrInval},
		{"a name that is not UTF-8, in a read-only mount", readOnly, readOnly.Root(), bad, vfs.ErrROFS},
	} {
		testMutateWant(t, "Rename to "+tc.what, testRenameDo(tc.fs, testOwner, tc.h, "nothing", tc.h, tc.toName), tc.want, "§6")
	}
	if got := testMakingCount(fs, inode.Root); got != 0 {
		t.Errorf("after the refused calls the root directory has %d names, want 0 (ADR 0069 §8)", got)
	}
}

// TestEdge_ModeZero covers ADR 0069 §7: the owner writes a file whatever its mode. FSStat and Commit look at no mode, and
// a Commit stores all changes, whatever object its handle names (vfs.FS.Commit).
func TestEdge_ModeZero(t *testing.T) {
	const file, d = inode.Number(300), inode.Number(600)
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s,
			dir.Entry{Number: uint64(file), Type: vfs.TypeReg, Name: "file"},
			dir.Entry{Number: uint64(d), Type: vfs.TypeDir, Name: "directory"})
		r := testRecord(vfs.TypeReg, 0)
		r.Mode = 0
		r.Tree = s.file(testReadContent(file))
		s.put(file, r)
		r = testRecord(vfs.TypeDir, inode.Root)
		r.Mode, r.UID, r.GID = 0, testOther.UID, testOther.GID
		s.put(d, r)
	})
	fs := testOpen(t, b, nil)
	h, want := fs.handle(file), testReadContent(file)
	for i, object := range []struct {
		name string
		h    vfs.Handle
	}{
		{"a file of mode 0", h},
		{"a directory of mode 0 of another owner", fs.handle(d)},
	} {
		testMutateWant(t, "FSStat with the handle of "+object.name, testEdgeStat(fs, object.h), nil, "§3")
		p, off := testBytes(100+i, 50), 1000*(i+1)
		testWriteDo(fs, h, uint64(off), p, vfs.Unstable, vfs.Unstable)
		want = testWriteOver(want, off, p)
		testMutateWant(t, "Commit with the handle of "+object.name, testCommitCall(fs, object.h, 0, 0), nil, "§7")
		testReadWant(testSetAttrSecond(fs), "in a second mount after a Commit with the handle of "+object.name, h, want, 0, 3*testChunk)
	}
}

// TestEdge_ServerTimesBesideAnother covers ADR 0069 §7: the times are judged last. So somebody who may not write the file
// gets the error of the mode, the owner or the group, and that of the times only if they are alone.
func TestEdge_ServerTimesBesideAnother(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h := fs.handle(2)
	before := testEdgeWatch(fs, 2, testReadContent(2))
	fs.clock.set(time.Minute)
	for _, tc := range []struct {
		name string
		sa   vfs.SetAttr
		want error
	}{
		{"a mode and both server times", vfs.SetAttr{Mode: testSetAttrTo(uint32(0o600))}, vfs.ErrPerm},
		{"an owner and both server times", vfs.SetAttr{UID: testSetAttrTo(testOther.UID)}, vfs.ErrPerm},
		{"a group and both server times", vfs.SetAttr{GID: testSetAttrTo(testOther.GID)}, vfs.ErrPerm},
		{"both server times alone", vfs.SetAttr{}, vfs.ErrAcces},
	} {
		tc.sa.ATime, tc.sa.MTime = testEdgeServer, testEdgeServer
		_, err := testSetAttrCall(fs, testOther, h, tc.sa)
		testMutateWant(t, "SetAttr by somebody else of "+tc.name, err, tc.want, "§7")
		testEdgeUnchanged(fs, "after a refused SetAttr of "+tc.name, before)
	}
}

// TestEdge_GuardRefusesAll covers ADR 0069 §7: a guard that does not match refuses each attribute, whatever time it has.
func TestEdge_GuardRefusesAll(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h := fs.handle(2)
	before := testEdgeWatch(fs, 2, testReadContent(2))
	fs.clock.set(time.Minute)
	size, mode, id := testSetAttrTo(uint64(10)), testSetAttrTo(uint32(0o600)), testSetAttrTo(uint32(900))
	client := testEdgeClient(-time.Hour)
	for _, tc := range []struct {
		name string
		sa   vfs.SetAttr
	}{
		{"a size", vfs.SetAttr{Size: size}},
		{"a mode", vfs.SetAttr{Mode: mode}},
		{"an owner", vfs.SetAttr{UID: id}},
		{"a group", vfs.SetAttr{GID: id}},
		{"an atime", vfs.SetAttr{ATime: client}},
		{"an mtime", vfs.SetAttr{MTime: client}},
		{"all attributes", vfs.SetAttr{Size: size, Mode: mode, UID: id, GID: id, ATime: client, MTime: client}},
	} {
		for _, guard := range []time.Time{{}, time.Unix(0, 0), before.object.attr.CTime.Add(time.Nanosecond)} {
			tc.sa.Guard = &guard
			_, err := testSetAttrCall(fs, testSetAttrRoot, h, tc.sa)
			testMutateWant(t, fmt.Sprintf("SetAttr of %s with the guard %v", tc.name, guard), err, vfs.ErrNotSync, "§7")
		}
		testEdgeUnchanged(fs, "after a SetAttr of "+tc.name+" with wrong guards", before)
	}
}

// TestEdge_AllAttributesInOneCall covers ADR 0069 §7: one call applies every attribute, and a point stores them all.
func TestEdge_AllAttributesInOneCall(t *testing.T) {
	const size = 5000 // inside chunk 1
	fs := testOpen(t, testSetAttrStock(t), nil)
	h := fs.handle(2)
	fs.clock.set(time.Minute)
	check := func(what string, attr vfs.Attr) {
		t.Helper()
		// The last bits let everybody read, so that testReadWant can.
		if attr.Size != size || attr.Mode != 0o604 || attr.UID != 900 || attr.GID != 901 {
			t.Errorf("%s has the size %d, the mode %#o and the owner and group %d:%d, want %d, 0604 and 900:901 (ADR 0069 §7)",
				what, attr.Size, attr.Mode, attr.UID, attr.GID, size)
		}
		testSetAttrTimes(t, what, attr, -time.Hour, -2*time.Hour, time.Minute)
	}
	check("the answer", testSetAttrDo(fs, "all attributes", testSetAttrRoot, h, vfs.SetAttr{
		Size:  testSetAttrTo(uint64(size)),
		Mode:  testSetAttrTo(uint32(0o604)),
		UID:   testSetAttrTo(uint32(900)),
		GID:   testSetAttrTo(uint32(901)),
		ATime: testEdgeClient(-time.Hour),
		MTime: testEdgeClient(-2 * time.Hour),
	}))
	check("GetAttr", testMakingAttr(fs, h))
	testReadWant(fs, "after the cut", h, testReadContent(2)[:size], 0, 3*testChunk)
	fs.flush()
	second := testSetAttrSecond(fs)
	check("GetAttr in a second mount", testMakingAttr(second, h))
	testReadWant(second, "in a second mount after the cut", h, testReadContent(2)[:size], 0, 3*testChunk)
}

// testEdgeMovingClock is a point.Clock that is 1 ns later at each reading. Its timers are those of the Clock in it.
type testEdgeMovingClock struct {
	point.Clock
	readings atomic.Int64
}

func (c *testEdgeMovingClock) Now() time.Time {
	return c.Clock.Now().Add(time.Duration(c.readings.Add(1)))
}

// TestEdge_ServerTimesInOneCall covers ADR 0069 §6 and §7, and vfs.FS.SetAttr: all times that one call sets are one
// reading of the clock. The clock that stands still shows which instant that is. The clock that moves shows that it is one
// reading, since two would differ.
func TestEdge_ServerTimesInOneCall(t *testing.T) {
	calls := []struct {
		name string
		sa   vfs.SetAttr
	}{
		{"a size and both server times", vfs.SetAttr{Size: testSetAttrTo(uint64(10)), ATime: testEdgeServer, MTime: testEdgeServer}},
		{"a mode and both server times", vfs.SetAttr{Mode: testSetAttrTo(uint32(0o600)), ATime: testEdgeServer, MTime: testEdgeServer}},
		{"a size and a server atime", vfs.SetAttr{Size: testSetAttrTo(uint64(5)), ATime: testEdgeServer}},
	}
	t.Run("a clock that stands still", func(t *testing.T) {
		fs := testOpen(t, testSetAttrStock(t), nil)
		h := fs.handle(2)
		for i, tc := range calls {
			now := time.Duration(i+1) * time.Minute
			fs.clock.set(now)
			attr := testSetAttrDo(fs, tc.name, testOwner, h, tc.sa)
			for what, got := range map[string]vfs.Attr{"the answer": attr, "GetAttr": testMakingAttr(fs, h)} {
				testSetAttrTimes(t, tc.name+", "+what, got, now, now, now)
			}
		}
	})
	t.Run("a clock that moves at each reading", func(t *testing.T) {
		fs := testOpen(t, testSetAttrStock(t), func(o *Options) { o.Clock = &testEdgeMovingClock{Clock: o.Clock} })
		h := fs.handle(2)
		last := testMakingAttr(fs, h).CTime
		for _, tc := range calls {
			attr := testSetAttrDo(fs, tc.name, testOwner, h, tc.sa)
			for what, got := range map[string]vfs.Attr{"the answer": attr, "GetAttr": testMakingAttr(fs, h)} {
				if !got.ATime.Equal(attr.CTime) || !got.MTime.Equal(attr.CTime) || !got.CTime.Equal(attr.CTime) {
					t.Errorf("%s, %s: the atime, mtime and ctime are %v, %v and %v after the start, want each to be %v, the ctime of the answer (vfs.FS.SetAttr, ADR 0069 §6)",
						tc.name, what, got.ATime.Sub(testStart), got.MTime.Sub(testStart), got.CTime.Sub(testStart), attr.CTime.Sub(testStart))
				}
			}
			if !attr.CTime.After(last) {
				t.Errorf("%s: the ctime is %v after the start, want it later than the %v before the call (ADR 0069 §6, §7)",
					tc.name, attr.CTime.Sub(testStart), last.Sub(testStart))
			}
			last = attr.CTime
		}
	})
}

// TestEdge_Verifier covers ADR 0069 §7 and §8, and vfs.FS.CreateExclusive: a CreateExclusive that is sent again changes
// and stores nothing, and no other object answers to a verifier. Of the calls of SetAttr, only one that is applied clears
// it. A Write of at least one byte and a Create that gives a size clear it too (ADR 0077 §1), which is not tested here.
func TestEdge_Verifier(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	made := testMakingExclusive(fs, "exclusive", testMakingVerf)
	if made.err != nil {
		t.Fatalf("CreateExclusive = %v, want nil (ADR 0069 §8)", made.err)
	}
	fs.flush()
	n := inode.Number(made.attr.FileID)
	file, parent, puts := testSetAttrStateOf(fs, n), testSetAttrStateOf(fs, inode.Root), fs.bucket.puts(testAny)
	fs.clock.set(time.Minute)
	if again := testMakingExclusive(fs, "exclusive", testMakingVerf); again.err != nil || !bytes.Equal(again.h, made.h) {
		t.Errorf("the same CreateExclusive again = %x, %v, want %x and nil (ADR 0069 §8)", again.h, again.err, made.h)
	}
	testEdgeNoWrite(fs, "after the same CreateExclusive again", puts)
	testSetAttrUnchanged(fs, "after the same CreateExclusive again", n, file)
	testSetAttrUnchanged(fs, "after the same CreateExclusive again", inode.Root, parent)

	for _, name := range []string{"Create", "Mkdir", "Symlink"} {
		a := testEdgeKind(t, name).do(fs, testOwner, fs.Root(), name, vfs.SetAttr{})
		testMutateWant(t, name, a.err, nil, "§8")
	}
	fs.flush()
	parent, puts = testSetAttrStateOf(fs, inode.Root), fs.bucket.puts(testAny)
	another := [8]byte{8, 7, 6, 5, 4, 3, 2, 1}
	for _, tc := range []struct {
		name string
		verf [8]byte
	}{
		{"exclusive", another},
		{"exclusive", [8]byte{}},
		{"Create", another},
		{"Create", [8]byte{}},
		{"Mkdir", another},
		{"Mkdir", [8]byte{}},
		{"Symlink", another},
		{"Symlink", [8]byte{}},
	} {
		what := fmt.Sprintf("CreateExclusive of %q with the verifier %v", tc.name, tc.verf)
		testMutateWant(t, what, testMakingExclusive(fs, tc.name, tc.verf).err, vfs.ErrExist, "§8")
	}
	testEdgeNoWrite(fs, "after the refused calls of CreateExclusive", puts)
	testSetAttrUnchanged(fs, "after the refused calls of CreateExclusive", n, file)
	testSetAttrUnchanged(fs, "after the refused calls of CreateExclusive", inode.Root, parent)

	client := testEdgeClient(-time.Hour)
	for name, sa := range map[string]vfs.SetAttr{"the atime alone": {ATime: client}, "the mtime alone": {MTime: client}} {
		a := testMakingExclusive(fs, name, testMakingVerf)
		if a.err != nil {
			t.Fatalf("CreateExclusive of %q = %v, want nil (ADR 0069 §8)", name, a.err)
		}
		testSetAttrDo(fs, name, testOwner, a.h, sa)
		testMutateWant(t, "the old CreateExclusive after a SetAttr of "+name, testMakingExclusive(fs, name, testMakingVerf).err, vfs.ErrExist, "§7")
	}

	h, before := fs.handle(4), testSetAttrStateOf(fs, 4)
	if !before.isExclusive || before.verifier != testSetAttrVerifier {
		t.Fatalf("the file 4 has %+v, and the test needs a verifier in it", before)
	}
	wrong := before.attr.CTime.Add(time.Nanosecond)
	for _, tc := range []struct {
		name   string
		caller vfs.Caller
		sa     vfs.SetAttr
		want   error
	}{
		{"a size without permission", testOther, vfs.SetAttr{Size: testSetAttrTo(uint64(10))}, vfs.ErrAcces},
		{"a size above the largest", testOwner, vfs.SetAttr{Size: testSetAttrTo(fs.MaxFileSize() + 1)}, vfs.ErrFBig},
		{"a mode with a wrong guard", testOwner, vfs.SetAttr{Mode: testSetAttrTo(uint32(0o600)), Guard: &wrong}, vfs.ErrNotSync},
	} {
		_, err := testSetAttrCall(fs, tc.caller, h, tc.sa)
		testMutateWant(t, "SetAttr of "+tc.name, err, tc.want, "§7")
		testSetAttrUnchanged(fs, "after a refused SetAttr of "+tc.name, 4, before)
	}
}

// TestEdge_SymlinkIsNoFile covers ADR 0069 §3 and §7, and ADR 0029 §1: the type is judged before the permission and
// before the range, for every caller. The symlink of mode 0 shows the first for Read: its mode lets neither the member of
// its group nor somebody else read, and a Read that asked for the permission first would give them ErrAcces.
func TestEdge_SymlinkIsNoFile(t *testing.T) {
	const target = "target"
	fs := testOpen(t, testMake(t, testChunk), nil)
	open, closed := fs.addLink(inode.Root, "open", target), fs.addLink(inode.Root, "closed", target)
	fs.step(testCallsEdit(closed, func(r *inode.Record) { r.Mode = 0 }))
	fs.flush()
	puts := fs.bucket.puts(testAny)
	fs.clock.set(time.Minute)
	member := vfs.Caller{UID: 900, GID: testOwner.GID}
	for _, link := range []struct {
		n    inode.Number
		mode uint32
	}{{open, 0o644}, {closed, 0}} {
		h, before := fs.handle(link.n), testSetAttrStateOf(fs, link.n)
		if before.attr.Mode != link.mode {
			t.Fatalf("the symlink has the mode %#o, and the test needs %#o", before.attr.Mode, link.mode)
		}
		for _, who := range []struct {
			name   string
			caller vfs.Caller
		}{
			{"its owner", testOwner},
			{"a member of its group", member},
			{"somebody else", testOther},
			{"root", testSetAttrRoot},
		} {
			for _, r := range []struct {
				off   uint64
				count uint32
			}{{0, 0}, {0, 10}, {uint64(len(target)) + 100, 10}} {
				if got := testReadCall(fs, who.caller, h, r.off, r.count); got.err != vfs.ErrInval || len(got.data) != 0 {
					t.Errorf("Read of %d bytes at %d of a symlink of mode %#o by %s = %d bytes, %v, want none and ErrInval (ADR 0029 §1, ADR 0069 §3)",
						r.count, r.off, link.mode, who.name, len(got.data), got.err)
				}
			}
		}
		_, err := testSetAttrCall(fs, member, h, vfs.SetAttr{Size: testSetAttrTo(uint64(1))})
		testMutateWant(t, fmt.Sprintf("SetAttr of the size of a symlink of mode %#o by a member of its group", link.mode), err, vfs.ErrInval, "§7")
		when := fmt.Sprintf("after the refused calls on the symlink of mode %#o", link.mode)
		testSetAttrUnchanged(fs, when, link.n, before)
		if got, err := testReadLinkCall(fs, h); err != nil || got != target {
			t.Errorf("ReadLink %s = %q, %v, want %q and nil (ADR 0069 §3)", when, got, err, target)
		}
		testEdgeNoWrite(fs, when, puts)
	}
}

// TestEdge_LostChunkComesBackAfterARestart covers ADR 0063 §7 and §8, and the README: "If blocks were deleted from the
// bucket, restart strata before you restore files." A mount does not store again a block that it has fetched. A new mount
// does, and that heals each file with the block.
func TestEdge_LostChunkComesBackAfterARestart(t *testing.T) {
	shared := testBytes(1, int(testChunk))
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		for n := inode.Number(2); n <= 4; n++ {
			r := testRecord(vfs.TypeReg, 0)
			if n < 4 {
				r.Tree = s.file(shared)
			}
			s.put(n, r)
		}
	})
	cached := func(o *Options) { o.CacheBytes = 8 * testMiB }
	fs := testOpen(t, b, cached)
	h := fs.handle(4)
	key := fs.chunkKey(2, 0)
	if other := fs.chunkKey(3, 0); other != key {
		t.Fatalf("the files 2 and 3 have the chunks %s and %s, and the test needs one", key, other)
	}
	testReadWant(fs, "that fetches the shared chunk", fs.handle(2), shared, 0, testChunk)
	b.lose(key)
	before := b.puts(testKey(key))
	testWriteDo(fs, h, 0, shared, vfs.FileSync, vfs.FileSync)
	if made := b.puts(testKey(key)) - before; made != 0 {
		t.Errorf("a mount that fetched the chunk stored it %d times, want 0, since it knows the chunk as stored (ADR 0063 §8)", made)
	}
	testEdgeClose(fs)

	fs = testOpen(t, b, cached)
	before = b.puts(testKey(key))
	testWriteDo(fs, h, 0, shared, vfs.FileSync, vfs.FileSync)
	if made := b.puts(testKey(key)) - before; made != 1 {
		t.Errorf("a new mount stored the lost chunk %d times, want 1 (ADR 0063 §8, README)", made)
	}
	third := testEdgeReadOnly(t, b)
	for n := inode.Number(2); n <= 4; n++ {
		testReadWant(third, fmt.Sprintf("of the file %d in a third mount", n), third.handle(n), shared, 0, 2*testChunk)
	}
}

// TestEdge_KeysAndBodiesSayNoNames covers ADR 0062 §3, §5 and §6, and the list of the keys in ADR 0061 §5: a key says
// nothing of a name or a content, and in an encrypted filesystem no object does.
func TestEdge_KeysAndBodiesSayNoNames(t *testing.T) {
	const (
		fileName   = "marker-name-of-the-file"
		dirName    = "marker-name-of-the-directory"
		linkName   = "marker-name-of-the-symlink"
		newName    = "marker-name-after-the-rename"
		target     = "marker-target-of-the-symlink"
		content    = "marker-content-of-the-file"
		configName = "strata-config"
	)
	markers := []string{fileName, dirName, linkName, newName, target, content}
	allowed := regexp.MustCompile(`^(` + configName + `|fsinfo|[bm]/[0-9a-f]{64})$`)
	ctx := context.Background()
	for _, isEncrypted := range []bool{false, true} {
		t.Run(fmt.Sprintf("encrypted: %v", isEncrypted), func(t *testing.T) {
			var key *seal.Key
			if isEncrypted {
				secret := sha256.Sum256([]byte("the key of an edge test of internal/bucketfs"))
				var err error
				key, err = seal.NewKey(secret[:])
				testMust(t, "NewKey", err)
			}
			b := testNewBucket(t)
			testCreate(t, b, testChunk, key)
			fs := testOpen(t, b, func(o *Options) { o.Encrypted, o.Key = isEncrypted, key })
			if isEncrypted {
				testMust(t, "Key.Destroy", key.Destroy())
			}

			file := testEdgeKind(t, "Create").do(fs, testOwner, fs.Root(), fileName, vfs.SetAttr{})
			testMutateWant(t, "Create", file.err, nil, "§8")
			// Enough for more than one chunk, so that the content has blocks of its own.
			testWriteDo(fs, file.h, 0, []byte(strings.Repeat(content, 300)), vfs.Unstable, vfs.Unstable)
			made := testEdgeKind(t, "Mkdir").do(fs, testOwner, fs.Root(), dirName, vfs.SetAttr{})
			testMutateWant(t, "Mkdir", made.err, nil, "§8")
			link := testMakingDo(fs, "Symlink", func() (vfs.Handle, vfs.Attr, error) {
				return fs.Symlink(ctx, testOwner, fs.Root(), linkName, strings.Repeat(target, 20), vfs.SetAttr{})
			})
			testMutateWant(t, "Symlink", link.err, nil, "§8")
			// The name has been stored before the Rename, so that both names have been in the bucket.
			testMutateWant(t, "Rename", testRenameDo(fs, testOwner, fs.Root(), fileName, fs.Root(), newName), nil, "§8")
			fs.flush()

			for _, prefix := range []string{"b/", "m/"} {
				if len(b.keys(func(key string) bool { return strings.HasPrefix(key, prefix) })) == 0 {
					t.Errorf("the bucket has no key with %q, and the test needs one", prefix)
				}
			}
			for _, key := range b.keys(testAny) {
				if !allowed.MatchString(key) {
					t.Errorf("the bucket has the key %q, want %s, fsinfo, or b/ or m/ with 64 hex digits (ADR 0061 §5, ADR 0062 §3, §6)", key, configName)
				}
				body, err := b.plain().Get(ctx, key)
				testMust(t, "Get of "+key, err)
				for _, marker := range markers {
					if strings.Contains(key, marker) {
						t.Errorf("the key %q has %q in it, want no name and no content in a key (ADR 0062 §3)", key, marker)
					}
					if isEncrypted && bytes.Contains(body, []byte(marker)) {
						t.Errorf("the object %s of an encrypted filesystem has %q in it, want it sealed (ADR 0062 §3, §5)", key, marker)
					}
				}
			}
		})
	}
}
