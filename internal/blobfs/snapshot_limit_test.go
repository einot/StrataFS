package blobfs

// Clean-room tests of ADR 0051
// (docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md), sections
// 2 and 3, written without reading the implementation: the limit on what a
// snapshot decompresses to, with a small floor (decodeSnapshotWithin and
// encodeSnapshotWithin), the limit that each read carries (store.MaxBytes), and
// what Verify makes of a chunk that the store refuses as too long
// (store.TooLargeError).
//
// The helpers ins46* are in inspect_test.go, vb46* in verify_bucket_test.go,
// and si38* in snapshot_integrity_test.go.

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"strata/internal/store"
	"strata/internal/vfs"
)

// bt51GzipLevel gzips b at level, with extra in the header if it is not empty.
func bt51GzipLevel(t *testing.T, b []byte, level int, extra []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, level)
	if err != nil {
		t.Fatalf("setup: gzip: %v", err)
	}
	zw.Extra = extra
	if _, err := zw.Write(b); err != nil {
		t.Fatalf("setup: gzip: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("setup: gzip: %v", err)
	}
	return buf.Bytes()
}

// bt51GzipTo gzips b into exactly n bytes, with a header that has the length
// that this takes.
func bt51GzipTo(t *testing.T, b []byte, n int) []byte {
	t.Helper()
	one := len(bt51GzipLevel(t, b, gzip.DefaultCompression, []byte{0}))
	if n < one {
		t.Fatalf("setup: the gzip has at least %d bytes, want %d", one, n)
	}
	out := bt51GzipLevel(t, b, gzip.DefaultCompression, make([]byte, n-one+1))
	if len(out) != n {
		t.Fatalf("setup: the gzip has %d bytes, want %d", len(out), n)
	}
	return out
}

// bt51Padded is ins46Body at epoch 7 with spaces after it, n bytes in all.
func bt51Padded(t *testing.T, n int) []byte {
	t.Helper()
	body := ins46Body(7)
	if len(body) > n {
		t.Fatalf("setup: the body has %d bytes, want at most %d", len(body), n)
	}
	return append(body, bytes.Repeat([]byte(" "), n-len(body))...)
}

// TestDecodeSnapshotWithinItsLimit is ADR 0051 section 3: a snapshot of n
// stored bytes may hold the floor or 100 times n, whichever is more. A snapshot
// with exactly that is accepted, and one with a byte more is refused.
func TestDecodeSnapshotWithinItsLimit(t *testing.T) {
	const (
		mib     = 1 << 20
		million = 1000000
	)
	def := func(b []byte) []byte { return bt51GzipLevel(t, b, gzip.DefaultCompression, nil) }
	for _, tc := range []struct {
		name    string
		plain   []byte
		pack    func(b []byte) []byte
		floor   int64
		refused bool
	}{
		{"above the floor and above 100 times", bt51Padded(t, mib), def, 4096, true},
		{"above 100 times and above a floor that is more", bt51Padded(t, mib), def, 500000, true},
		{"above the floor and below 100 times", ins46Body(7), def, 100, false},
		{"above 100 times and below the floor", bt51Padded(t, mib), def, 2 * mib, false},
		{"exactly the floor", bt51Padded(t, mib), def, mib, false},
		{"one byte above the floor", bt51Padded(t, mib+1), def, mib, true},
		{"exactly 100 times", bt51Padded(t, million),
			func(b []byte) []byte { return bt51GzipTo(t, b, million/100) }, 4096, false},
		{"one byte above 100 times", bt51Padded(t, million+1),
			func(b []byte) []byte { return bt51GzipTo(t, b, million/100) }, 4096, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stored := tc.pack(tc.plain)
			limit := max(tc.floor, 100*int64(len(stored)))
			if refused := int64(len(tc.plain)) > limit; refused != tc.refused {
				t.Fatalf("setup: %d bytes in %d stored ones, with the limit %d: to refuse it is %v, want %v", len(tc.plain),
					len(stored), limit, refused, tc.refused)
			}
			what := fmt.Sprintf("decodeSnapshotWithin of %d bytes in %d stored ones, with the floor %d", len(tc.plain),
				len(stored), tc.floor)
			got, err := decodeSnapshotWithin(stored, tc.floor)
			if tc.refused {
				want := fmt.Sprintf("%d stored bytes decompress to more than the %d allowed", len(stored), limit)
				if err == nil || err.Error() != want {
					t.Errorf("%s error\n  got  %v\n  want %s\n(ADR 0051 section 3)", what, err, want)
				}
				return
			}
			if err != nil {
				t.Fatalf("%s = %v, want success (ADR 0051 section 3)", what, err)
			}
			if got.Epoch != 7 || len(got.Inodes) != 4 {
				t.Errorf("%s gave epoch %d and %d inodes, want 7 and 4 (ADR 0051 section 3)", what, got.Epoch, len(got.Inodes))
			}
		})
	}
}

// bt51Snapshot is a snapshot with one file, whose contents are chunks.
func bt51Snapshot(chunks []chunkRef) *snapshot {
	var size uint64
	for _, c := range chunks {
		size += uint64(c.Size)
	}
	return &snapshot{
		Version:   2,
		Epoch:     7,
		NextIno:   3,
		ChunkSize: 4096,
		FSID:      ins46FSID,
		CreatedNS: ins46Time,
		Inodes: map[uint64]*inode{
			1: {ID: 1, Gen: 1, Type: vfs.TypeDir, Mode: 0o755, UID: 501, GID: 20, NLink: 2, ATimeNS: 1, MTimeNS: 1, CTimeNS: 1,
				Entries: map[string]uint64{"file": 2}},
			2: {ID: 2, Gen: 1, Type: vfs.TypeReg, Mode: 0o644, UID: 501, GID: 20, NLink: 1, Size: size, ATimeNS: 1, MTimeNS: 1,
				CTimeNS: 1, Parent: 1, Chunks: chunks},
		},
	}
}

// bt51Encoded is what a json.Encoder writes for s.
func bt51Encoded(t *testing.T, s *snapshot) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(s); err != nil {
		t.Fatalf("encoding a snapshot as JSON: %v", err)
	}
	return buf.Bytes()
}

// bt51Repeated is a snapshot with one file that has n references equal to c.
func bt51Repeated(n int, c chunkRef) *snapshot {
	chunks := make([]chunkRef, n)
	for i := range chunks {
		chunks[i] = c
	}
	return bt51Snapshot(chunks)
}

// bt51Link is a snapshot with one symbolic link, whose target is n equal
// letters.
func bt51Link(n int) *snapshot {
	s := bt51Snapshot(nil)
	s.Inodes[2].Type = vfs.TypeLnk
	s.Inodes[2].Size = uint64(n)
	s.Inodes[2].Target = strings.Repeat("a", n)
	return s
}

// bt51WantTwoMembers requires stored to be the two gzip members of ADR 0051
// section 3 and nothing more: the first 1/100 of plain, rounded up to a whole
// byte, and the rest.
func bt51WantTwoMembers(t *testing.T, stored, plain []byte) {
	t.Helper()
	cut := (len(plain) + 99) / 100
	// A bytes.Reader is an io.ByteReader, so gzip reads nothing after a member.
	src := bytes.NewReader(stored)
	zr, err := gzip.NewReader(src)
	if err != nil {
		t.Fatalf("gzip.NewReader of the stored snapshot = %v, want success (ADR 0051 section 3)", err)
	}
	for i, want := range [][]byte{plain[:cut], plain[cut:]} {
		if i > 0 {
			if err := zr.Reset(src); err != nil {
				t.Fatalf("the header of gzip member %d = %v, want two members (ADR 0051 section 3)", i+1, err)
			}
		}
		zr.Multistream(false)
		got, err := io.ReadAll(zr)
		if err != nil {
			t.Fatalf("reading gzip member %d = %v, want success (ADR 0051 section 3)", i+1, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("gzip member %d holds %d bytes, want %d: the first member holds the first %d of the JSON's %d bytes, and "+
				"the second the rest (ADR 0051 section 3)", i+1, len(got), len(want), cut, len(plain))
		}
	}
	if err := zr.Reset(src); err != io.EOF {
		t.Errorf("after the second gzip member, Reset = %v, want io.EOF: there are exactly two (ADR 0051 section 3)", err)
	}
}

// TestACommitWritesWhatAStartAccepts is ADR 0051 section 3, "A commit never
// writes what a start refuses": a snapshot that compresses more than 100 times
// is encoded as two gzip members, so that the decoder takes it with the same
// floor, and nothing in it changes. It stays small enough to upload, and a plain
// gzip.Reader, which is what v0.1 has, reads all of it.
func TestACommitWritesWhatAStartAccepts(t *testing.T) {
	const floor = 4096
	hole := chunkRef{Size: 4096}
	for _, tc := range []struct {
		name string
		s    *snapshot
	}{
		{"200000 holes", bt51Repeated(200000, hole)},
		{"200001 holes", bt51Repeated(200001, hole)},
		{"200037 holes", bt51Repeated(200037, hole)},
		{"200000 references to one chunk", bt51Repeated(200000, chunkRef{Hash: vb46A.hash, Size: 4096})},
		{"a symbolic link to 2000000 equal letters", bt51Link(2000000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plain := bt51Encoded(t, tc.s)
			if fast := bt51GzipLevel(t, plain, gzip.BestSpeed, nil); len(plain) <= 100*len(fast) {
				t.Fatalf("setup: gzip.BestSpeed makes %d bytes of the JSON's %d, want it more than 100 times smaller", len(fast),
					len(plain))
			}
			stored, err := encodeSnapshotWithin(tc.s, floor)
			if err != nil {
				t.Fatalf("encodeSnapshotWithin = %v, want success (ADR 0051 section 3)", err)
			}
			if 100*len(stored) < len(plain) {
				t.Errorf("encodeSnapshotWithin gave %d bytes for %d of JSON, want at least 1/100 as many: a start refuses less "+
					"(ADR 0051 section 3)", len(stored), len(plain))
			}
			if most := len(plain)/50 + 1024; len(stored) > most {
				t.Errorf("encodeSnapshotWithin gave %d bytes for %d of JSON, want at most %d: a commit must stay small enough to "+
					"upload (ADR 0051 section 3)", len(stored), len(plain), most)
			}
			zr, err := gzip.NewReader(bytes.NewReader(stored))
			if err != nil {
				t.Fatalf("gzip.NewReader of the stored snapshot = %v, want success (ADR 0051 section 3)", err)
			}
			if whole, err := io.ReadAll(zr); err != nil || !bytes.Equal(whole, plain) {
				t.Errorf("a plain gzip.Reader, as v0.1 has, gave %d bytes and %v, want the %d bytes of the JSON and nil (ADR 0051 "+
					"section 3)", len(whole), err, len(plain))
			}
			got, err := decodeSnapshotWithin(stored, floor)
			if err != nil {
				t.Fatalf("decodeSnapshotWithin of what encodeSnapshotWithin gave, %d bytes for %d of JSON, = %v, want success "+
					"(ADR 0051 section 3)", len(stored), len(plain), err)
			}
			if !bytes.Equal(bt51Encoded(t, got), plain) {
				t.Error("the decoded snapshot is not the one that was encoded (ADR 0051 section 3)")
			}
			bt51WantTwoMembers(t, stored, plain)
		})
	}
}

// TestAnOrdinarySnapshotIsEncodedAsBefore is ADR 0051 section 3: only a result
// that breaks the rule is encoded again, so an ordinary snapshot has the bytes
// of gzip.BestSpeed, as before.
func TestAnOrdinarySnapshotIsEncodedAsBefore(t *testing.T) {
	s := bt51Snapshot([]chunkRef{{Hash: vb46A.hash, Size: 4096}, {Size: 4096}, {Hash: vb46B.hash, Size: 100}})
	want := bt51GzipLevel(t, bt51Encoded(t, s), gzip.BestSpeed, nil)
	got, err := encodeSnapshot(s)
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("encodeSnapshot gave %d bytes and %v, want the %d bytes of gzip.BestSpeed over the JSON (ADR 0051 section 3)",
			len(got), err, len(want))
	}
	for _, floor := range []int64{1, 4096, 64 << 20} {
		got, err := encodeSnapshotWithin(s, floor)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("encodeSnapshotWithin with the floor %d gave %d bytes and %v, want the %d bytes of encodeSnapshot (ADR "+
				"0051 section 3)", floor, len(got), err, len(want))
		}
	}
}

// bt51Get is one Get or GetWithETag, and the limit that its context carried.
type bt51Get struct {
	key     string
	limit   int64
	limited bool
}

// bt51Recorder is a store that records the limit of each Get and GetWithETag.
// If swapErr is set, every PutIfMatch fails with it and does nothing.
type bt51Recorder struct {
	*store.Local

	mu      sync.Mutex
	gets    []bt51Get
	swapErr error
}

var _ store.Store = (*bt51Recorder)(nil)

func (r *bt51Recorder) record(ctx context.Context, key string) {
	n, ok := store.MaxBytes(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gets = append(r.gets, bt51Get{key: key, limit: n, limited: ok})
}

func (r *bt51Recorder) Get(ctx context.Context, key string) ([]byte, error) {
	r.record(ctx, key)
	return r.Local.Get(ctx, key)
}

func (r *bt51Recorder) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	r.record(ctx, key)
	return r.Local.GetWithETag(ctx, key)
}

func (r *bt51Recorder) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	r.mu.Lock()
	err := r.swapErr
	r.mu.Unlock()
	if err != nil {
		return "", err
	}
	return r.Local.PutIfMatch(ctx, key, data, etag)
}

// failSwaps makes every later PutIfMatch fail with err.
func (r *bt51Recorder) failSwaps(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.swapErr = err
}

// take returns the reads since the last take.
func (r *bt51Recorder) take() []bt51Get {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.gets
	r.gets = nil
	return out
}

// bt51WantLimits requires each read of gets to carry the limit of ADR 0051
// section 2's table: 65536 for the root pointer, none for a snapshot, and the
// one that chunks gives for a chunk. Each key of must, or a key that begins with
// it, must have been read.
func bt51WantLimits(t *testing.T, what string, gets []bt51Get, chunks map[string]int64, must ...string) {
	t.Helper()
	for _, g := range gets {
		want := bt51Get{key: g.key}
		switch {
		case g.key == rootKey:
			want.limit, want.limited = 65536, true
		case strings.HasPrefix(g.key, snapshotPrefix):
			want.limit = g.limit // no limit, so the number says nothing
		default:
			n, ok := chunks[g.key]
			if !ok {
				t.Errorf("%s read %q, want no read of it", what, g.key)
				continue
			}
			want.limit, want.limited = n, true
		}
		if g != want {
			t.Errorf("%s read with the limit\n  got  %+v\n  want %+v\n(ADR 0051 section 2)", what, g, want)
		}
	}
	for _, m := range must {
		read := false
		for _, g := range gets {
			read = read || strings.HasPrefix(g.key, m)
		}
		if !read {
			t.Errorf("%s did not read %q with a Get or a GetWithETag, so its limit is not shown (ADR 0051 section 2): %+v", what,
				m, gets)
		}
	}
}

// TestEachReadCarriesItsLimit is ADR 0051 section 2's table, for the commands
// and for a mount.
func TestEachReadCarriesItsLimit(t *testing.T) {
	ctx := t.Context()
	local, _ := vb46Older(t, ctx)
	r := &bt51Recorder{Local: local}
	sizes := map[string]int64{}
	for _, c := range []vb46Chunk{vb46A, vb46B, vb46C, vb46D} {
		sizes[c.key()] = int64(len(c.data))
	}

	if _, err := Inspect(ctx, r); err != nil {
		t.Fatalf("setup: Inspect = %v, want success", err)
	}
	bt51WantLimits(t, "Inspect", r.take(), nil, rootKey, snapshotPrefix)

	if run := ins46Snapshots(ctx, r); run.err != nil {
		t.Fatalf("setup: Snapshots = %v, want success", run.err)
	}
	bt51WantLimits(t, "Snapshots", r.take(), nil, rootKey, snapshotPrefix)

	for _, opts := range vb46Options {
		what := vb46Name(opts)
		if got := vb46Verify(ctx, r, opts); got.err != nil || len(got.found) != 0 {
			t.Fatalf("setup: %s gave %v and the findings %+v, want nil and none", what, got.err, got.found)
		}
		must := []string{rootKey, snapshotPrefix}
		if opts.Contents {
			must = append(must, vb46A.key(), vb46B.key(), vb46C.key())
		}
		bt51WantLimits(t, what, r.take(), sizes, must...)
	}

	// A mount gives the chunk size, also for the chunk B, which is shorter.
	whole := map[string]int64{}
	for key := range sizes {
		whole[key] = 4096
	}
	for _, skip := range []bool{false, true} {
		what := fmt.Sprintf("a mount with SkipChunkVerification %v", skip)
		cfg := si38Config(r, nil, true)
		cfg.SkipChunkVerification = skip
		fs, err := New(ctx, cfg)
		if err != nil {
			t.Fatalf("setup: New = %v, want success", err)
		}
		bt51WantLimits(t, what+", New", r.take(), nil, rootKey, snapshotPrefix)
		h, _, err := fs.Lookup(ctx, testCaller, fs.Root(), "b")
		if err != nil {
			t.Fatalf("setup: Lookup: %v", err)
		}
		if got := readAll(t, fs, h, 4196); !bytes.Equal(got, append(bytes.Clone(vb46A.data), vb46B.data...)) {
			t.Errorf("%s read %d bytes of /b that are not its contents", what, len(got))
		}
		bt51WantLimits(t, what+", Read", r.take(), whole, vb46A.key(), vb46B.key())
	}
}

// TestALaterReadOfTheRootPointerCarriesItsLimit is ADR 0051 section 2, "The root
// pointer, at every read of it": a command that finds the current snapshot or
// the root pointer missing reads the root pointer again before it says so, and
// that read carries the limit too.
func TestALaterReadOfTheRootPointerCarriesItsLimit(t *testing.T) {
	sizes := map[string]int64{}
	for _, c := range []vb46Chunk{vb46A, vb46B, vb46C} {
		sizes[c.key()] = int64(len(c.data))
	}
	for _, tc := range []struct {
		name string
		root bool // delete the root pointer, and not the current snapshot
		want error
	}{
		{"the current snapshot is missing", false, ErrNamespaceIntegrity},
		{"the root pointer is missing", true, ErrRootLost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			local, key := vb46Bucket(t, ctx)
			if tc.root {
				key = rootKey
			}
			ins46Delete(t, ctx, local, key)
			r := &bt51Recorder{Local: local}
			check := func(what string, err error) {
				t.Helper()
				what += " where " + tc.name
				gets := r.take()
				ins46WantWraps(t, what, err, tc.want)
				bt51WantLimits(t, what, gets, sizes, rootKey)
				n := 0
				for _, g := range gets {
					if g.key == rootKey {
						n++
					}
				}
				if n < 2 {
					t.Errorf("%s read the root pointer %d time(s), want at least 2, so that the limit of the later read is shown "+
						"(ADR 0051 section 2): %+v", what, n, gets)
				}
			}

			_, err := Inspect(ctx, r)
			check("Inspect", err)
			check("Snapshots", ins46Snapshots(ctx, r).err)
			for _, opts := range vb46Options {
				check(vb46Name(opts), vb46Verify(ctx, r, opts).err)
			}
		})
	}
}

// TestACommitReadsTheRootPointerWithItsLimit is ADR 0051 section 2, "The root
// pointer, at every read of it": the read that settles a doubt after a swap
// failed (ADR 0022 section 3), and the one of the reclaim after the store
// answered that it has no conditional writes (ADR 0021 section 2).
func TestACommitReadsTheRootPointerWithItsLimit(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"a swap that failed", errors.New("injected failure of the swap")},
		{"a swap that is not supported", store.ErrUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			r := &bt51Recorder{Local: si38Local(t)}
			fs, err := New(ctx, si38Config(r, nil, false))
			if err != nil {
				t.Fatalf("setup: New = %v, want success", err)
			}
			mustCreate(t, fs, fs.Root(), "file")
			r.take()
			r.failSwaps(tc.err)
			if err := fs.Sync(ctx); err == nil {
				t.Fatal("setup: Sync = nil, want the failure of the swap")
			}
			bt51WantLimits(t, "Sync after "+tc.name, r.take(), nil, rootKey)
		})
	}
}

// TestVerifyOfAChunkThatTheStoreRefuses is ADR 0051 section 2, "For verify":
// the refusal of a chunk as too long counts as other bytes. The chunk is fetched
// twice and is then wrong-size, with the refusal's Size as found. A second fetch
// that gives the right bytes shows a sound chunk.
func TestVerifyOfAChunkThatTheStoreRefuses(t *testing.T) {
	ctx := t.Context()
	refuse := func(size, max int64) error {
		return fmt.Errorf("store: GET x: %w", &store.TooLargeError{Size: size, Max: max})
	}
	for _, contents := range []bool{false, true} {
		for _, both := range []bool{true, false} {
			what := fmt.Sprintf("Verify with Contents %v, refused on both Gets %v (ADR 0051 section 2)", contents, both)
			local, _ := vb46Bucket(t, ctx)
			r, opts := vb46Fetching(local, vb46A, contents)
			r.onGet = func(key string, nth int) ([]byte, bool, error) {
				return nil, key == vb46A.key() && (nth == 1 || both), refuse(9000, 4096)
			}
			want := VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 3}
			var findings []Finding
			if both {
				want.WrongSize = 1
				findings = vb46InA(FindingWrongSize, 9000)
			}
			vb46Want(t, what, "section 4", vb46Verify(ctx, r, opts), want, findings, "")
			if n := len(r.calls("get " + vb46A.key())); n != 2 {
				t.Errorf("%s fetched the chunk %d times, want exactly twice", what, n)
			}
		}

		// A refused chunk gives no bytes, and no bytes are what this reference
		// names. The refusal must still not pass for a sound chunk.
		what := fmt.Sprintf("Verify with Contents %v of a chunk of no bytes that is refused (ADR 0051 section 2)", contents)
		empty := vb46Chunk{data: []byte{}, hash: si38Sum(nil)}
		local := si38Local(t)
		vb46Commit(t, ctx, local, 7, vb46NS{
			1: vb46Dir(1, 0, map[string]uint64{"empty": 2}),
			2: vb46File(2, 1, empty.ref()),
		})
		r, opts := vb46Fetching(local, empty, contents)
		r.onGet = func(key string, _ int) ([]byte, bool, error) { return nil, key == empty.key(), refuse(1, 0) }
		finding := vb46Place(FindingWrongSize, 7, empty, "/empty", 2, 0, 1)
		finding.Found = 1
		vb46Want(t, what, "section 4", vb46Verify(ctx, r, opts),
			VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 1, WrongSize: 1}, []Finding{finding}, "")
		if n := len(r.calls("get " + empty.key())); n != 2 {
			t.Errorf("%s: the chunk was fetched %d times, want exactly twice", what, n)
		}
	}
}
