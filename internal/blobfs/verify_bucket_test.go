package blobfs

// Clean-room tests for Verify, issue #10, written without reading the
// implementation, from ADR 0046
// (docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md) sections
// 3, 4, 5, 7 and 8. Chunk verification on a read is another subject: it is in
// internal/blobfs/verify_test.go.
//
// The first eight tests have the names that section 4's table on false alarms
// cites. The helpers ins46* are in internal/blobfs/inspect_test.go, si38* in
// internal/blobfs/snapshot_integrity_test.go and lf38* in
// internal/blobfs/legacy_format_test.go.
//
// The fixture vb46Base has real chunks, so that their bytes hash to their
// names:
//
//	/a    inode 2  a hole, A, a hole, A
//	/b    inode 3  A, B
//	/d    inode 4
//	/d/c  inode 5  C
//
// Findings are compared without regard to order, which section 5 does not
// promise. A hook of a reader runs on a goroutine of Verify, so it calls
// t.Errorf and never t.Fatalf.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/store"
)

// vb46Pruned is the error of a chunk whose snapshot was gone after each try
// (ADR 0046 section 7).
const vb46Pruned = "each snapshot that names the chunk was pruned while it was checked"

// vb46Chunk is a chunk of real bytes.
type vb46Chunk struct {
	data []byte
	hash string
}

// vb46Make makes the chunk of n bytes that name stands for.
func vb46Make(name string, n int) vb46Chunk {
	b := bytes.Repeat([]byte(name+";"), n/(len(name)+1)+1)[:n]
	return vb46Chunk{data: b, hash: si38Sum(b)}
}

func (c vb46Chunk) key() string { return chunkPrefix + c.hash }

func (c vb46Chunk) ref() vb46Ref { return vb46Ref{Hash: c.hash, Size: uint32(len(c.data))} }

// The chunks of the fixtures. D is in the older snapshots alone.
var (
	vb46A = vb46Make("A", 4096)
	vb46B = vb46Make("B", 100)
	vb46C = vb46Make("C", 4096)
	vb46D = vb46Make("D", 4096)
)

// vb46Ref is one chunk of a file as a snapshot stores it. Without a hash it is
// a hole.
type vb46Ref struct {
	Hash string `json:"h,omitempty"`
	Size uint32 `json:"s"`
}

// vb46Inode is an inode as a snapshot stores it.
type vb46Inode struct {
	ID      uint64            `json:"id"`
	Gen     uint64            `json:"gen"`
	Type    int               `json:"t"`
	Mode    uint32            `json:"m"`
	UID     uint32            `json:"u"`
	GID     uint32            `json:"g"`
	Nlink   uint32            `json:"n"`
	Size    uint64            `json:"sz"`
	Atime   int64             `json:"at"`
	Mtime   int64             `json:"mt"`
	Ctime   int64             `json:"ct"`
	Parent  uint64            `json:"p,omitempty"`
	Entries map[string]uint64 `json:"e,omitempty"`
	Chunks  []vb46Ref         `json:"c,omitempty"`
}

// vb46NS is a namespace: its inodes by number.
type vb46NS map[uint64]*vb46Inode

// vb46Dir is a directory inode.
func vb46Dir(id, parent uint64, entries map[string]uint64) *vb46Inode {
	return &vb46Inode{ID: id, Gen: 1, Type: 2, Mode: 0o755, UID: 501, GID: 20, Nlink: 2, Atime: 1, Mtime: 1, Ctime: 1,
		Parent: parent, Entries: entries}
}

// vb46File is a file inode with refs as its contents.
func vb46File(id, parent uint64, refs ...vb46Ref) *vb46Inode {
	i := &vb46Inode{ID: id, Gen: 1, Type: 1, Mode: 0o644, UID: 501, GID: 20, Nlink: 1, Atime: 1, Mtime: 1, Ctime: 1,
		Parent: parent, Chunks: refs}
	for _, r := range refs {
		i.Size += uint64(r.Size)
	}
	return i
}

// vb46Base is a fresh copy of the fixture's namespace.
func vb46Base() vb46NS {
	hole := vb46Ref{Size: 4096}
	return vb46NS{
		1: vb46Dir(1, 0, map[string]uint64{"a": 2, "b": 3, "d": 4}),
		2: vb46File(2, 1, hole, vb46A.ref(), hole, vb46A.ref()),
		3: vb46File(3, 1, vb46A.ref(), vb46B.ref()),
		4: vb46Dir(4, 1, map[string]uint64{"c": 5}),
		5: vb46File(5, 4, vb46C.ref()),
	}
}

// vb46OldNS is the namespace of the older snapshots: /old holds D, and /a
// holds A.
func vb46OldNS() vb46NS {
	return vb46NS{
		1: vb46Dir(1, 0, map[string]uint64{"old": 2, "a": 3}),
		2: vb46File(2, 1, vb46D.ref()),
		3: vb46File(3, 1, vb46A.ref()),
	}
}

// vb46Next is a commit that is ready to be stored, also from a hook.
type vb46Next struct {
	key    string
	stored []byte
	root   []byte
}

// vb46Prepare makes the commit of ns at epoch.
func vb46Prepare(t *testing.T, epoch uint64, ns vb46NS) vb46Next {
	t.Helper()
	body, err := json.Marshal(map[string]any{"version": 2, "epoch": epoch, "next_ino": 100, "chunk_size": 4096,
		"fsid": ins46FSID, "created": int64(ins46Time), "inodes": ns})
	if err != nil {
		t.Fatalf("setup: marshalling a snapshot: %v", err)
	}
	stored := si38Gzip(t, body)
	key := si38SnapKey(epoch, ins46Nonce, si38Sum(stored))
	return vb46Next{key: key, stored: stored, root: ins46RootBytes(t, ins46Root(epoch, key))}
}

// put stores the snapshot, and then the root pointer.
func (n vb46Next) put(ctx context.Context, local *store.Local) error {
	if err := local.Put(ctx, n.key, n.stored); err != nil {
		return err
	}
	return local.Put(ctx, rootKey, n.root)
}

// vb46Commit commits ns at epoch, and returns the snapshot's key.
func vb46Commit(t *testing.T, ctx context.Context, local *store.Local, epoch uint64, ns vb46NS) string {
	t.Helper()
	n := vb46Prepare(t, epoch, ns)
	if err := n.put(ctx, local); err != nil {
		t.Fatalf("setup: storing the commit of epoch %d: %v", epoch, err)
	}
	return n.key
}

// vb46Store stores chunks.
func vb46Store(t *testing.T, ctx context.Context, local *store.Local, chunks ...vb46Chunk) {
	t.Helper()
	for _, c := range chunks {
		ins46Put(t, ctx, local, c.key(), c.data)
	}
}

// vb46Bucket makes a healthy bucket with the fixture at epoch 7, and returns the
// snapshot's key.
func vb46Bucket(t *testing.T, ctx context.Context) (*store.Local, string) {
	t.Helper()
	local := si38Local(t)
	vb46Store(t, ctx, local, vb46A, vb46B, vb46C)
	return local, vb46Commit(t, ctx, local, 7, vb46Base())
}

// vb46Older makes a healthy bucket with vb46OldNS at epochs 5 and 6 and the
// fixture at epoch 7, and returns the keys of the snapshots.
func vb46Older(t *testing.T, ctx context.Context) (*store.Local, []string) {
	t.Helper()
	local := si38Local(t)
	vb46Store(t, ctx, local, vb46A, vb46B, vb46C, vb46D)
	return local, []string{
		vb46Commit(t, ctx, local, 5, vb46OldNS()),
		vb46Commit(t, ctx, local, 6, vb46OldNS()),
		vb46Commit(t, ctx, local, 7, vb46Base()),
	}
}

// vb46Many makes a bucket at epoch 7 whose one file, /big, inode 2, has n
// distinct chunks. It stores them if stored is set.
func vb46Many(t *testing.T, ctx context.Context, n int, stored bool) (*store.Local, []vb46Chunk) {
	t.Helper()
	local := si38Local(t)
	var chunks []vb46Chunk
	var refs []vb46Ref
	for i := range n {
		c := vb46Make(fmt.Sprintf("chunk %d", i), 4096)
		chunks = append(chunks, c)
		refs = append(refs, c.ref())
	}
	if stored {
		vb46Store(t, ctx, local, chunks...)
	}
	vb46Commit(t, ctx, local, 7, vb46NS{
		1: vb46Dir(1, 0, map[string]uint64{"big": 2}),
		2: vb46File(2, 1, refs...),
	})
	return local, chunks
}

// vb46Reader is an ins46Reader that also keeps the order of all its calls, as
// "get KEY", "head KEY" and "list PREFIX", and the number of Gets that run now.
// If onHead is set and handles a Head, the Head fails with its error.
type vb46Reader struct {
	*ins46Reader
	onHead func(key string) (handled bool, err error)

	running atomic.Int32
	logMu   sync.Mutex
	log     []string
	paged   bool // a List of chunks had an after or a max
}

var _ store.Reader = (*vb46Reader)(nil)

// vb46Over makes a reader over local.
func vb46Over(local *store.Local) *vb46Reader {
	return &vb46Reader{ins46Reader: &ins46Reader{inner: local}}
}

func (r *vb46Reader) note(call string) {
	r.logMu.Lock()
	defer r.logMu.Unlock()
	r.log = append(r.log, call)
}

func (r *vb46Reader) Get(ctx context.Context, key string) ([]byte, error) {
	r.running.Add(1)
	defer r.running.Add(-1)
	r.note("get " + key)
	return r.ins46Reader.Get(ctx, key)
}

func (r *vb46Reader) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	r.note("head " + key)
	if r.onHead != nil {
		if handled, err := r.onHead(key); handled {
			return store.ObjectInfo{}, err
		}
	}
	return r.ins46Reader.Head(ctx, key)
}

func (r *vb46Reader) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	r.note("list " + prefix)
	if strings.HasPrefix(prefix, chunkPrefix) && (after != "" || max != 0) {
		r.logMu.Lock()
		r.paged = true
		r.logMu.Unlock()
	}
	return r.ins46Reader.List(ctx, prefix, after, max)
}

// calls returns the calls so far that begin with prefix.
func (r *vb46Reader) calls(prefix string) []string {
	r.logMu.Lock()
	defer r.logMu.Unlock()
	var out []string
	for _, c := range r.log {
		if strings.HasPrefix(c, prefix) {
			out = append(out, c)
		}
	}
	return out
}

// vb46Run is what one Verify gave.
type vb46Run struct {
	res   VerifyResult
	err   error
	found []Finding
}

// vb46Verify runs Verify over r and keeps every finding.
func vb46Verify(ctx context.Context, r store.Reader, opts VerifyOptions) vb46Run {
	var run vb46Run
	run.res, run.err = Verify(ctx, r, opts, func(f Finding) error {
		run.found = append(run.found, f)
		return nil
	})
	return run
}

// vb46Options are the four ways to call Verify.
var vb46Options = []VerifyOptions{{}, {All: true}, {Contents: true}, {All: true, Contents: true}}

// vb46Name names opts in a message.
func vb46Name(opts VerifyOptions) string {
	return fmt.Sprintf("Verify with All %v and Contents %v", opts.All, opts.Contents)
}

// vb46Line is f as text, for a comparison. An error that wraps ins46Err counts
// as ins46Err, since the words around it are not pinned.
func vb46Line(f Finding) string {
	text := ""
	switch {
	case f.Err == nil:
	case errors.Is(f.Err, ins46Err):
		text = ins46Err.Error()
	default:
		text = f.Err.Error()
	}
	f.Err = nil
	return fmt.Sprintf("%+v Err=%q", f, text)
}

// vb46WantFindings requires got to hold exactly want, in any order.
func vb46WantFindings(t *testing.T, what, section string, got, want []Finding) {
	t.Helper()
	lines := func(findings []Finding) []string {
		var out []string
		for _, f := range findings {
			out = append(out, vb46Line(f))
		}
		slices.Sort(out)
		return out
	}
	g, w := lines(got), lines(want)
	if !slices.Equal(g, w) {
		t.Errorf("%s reported %d findings, want %d\n  got\n    %s\n  want\n    %s\n(ADR 0046 %s)", what, len(g), len(w),
			strings.Join(g, "\n    "), strings.Join(w, "\n    "), section)
	}
}

// vb46Want requires a whole run: the result, the findings, and the error's
// text, or a nil error if text is "".
func vb46Want(t *testing.T, what, section string, got vb46Run, res VerifyResult, findings []Finding, text string) {
	t.Helper()
	if got.res != res {
		t.Errorf("%s gave\n  got  %+v\n  want %+v\n(ADR 0046 %s)", what, got.res, res, section)
	}
	vb46WantFindings(t, what, section, got.found, findings)
	switch {
	case text == "" && got.err != nil:
		t.Errorf("%s = %v, want nil: everything was checked (ADR 0046 %s)", what, got.err, section)
	case text != "" && (got.err == nil || got.err.Error() != text):
		t.Errorf("%s error\n  got  %v\n  want %s\n(ADR 0046 %s)", what, got.err, text, section)
	}
}

// vb46Unchecked is the error of a run that left n chunks unchecked (ADR 0046
// section 7).
func vb46Unchecked(n int) string {
	return fmt.Sprintf("blobfs: chunks that could not be checked: %d", n)
}

// vb46Place is the finding of kind for c at one file.
func vb46Place(kind FindingKind, epoch uint64, c vb46Chunk, file string, inode, offset uint64, places int) Finding {
	return Finding{Kind: kind, Epoch: epoch, Chunk: c.hash, Size: uint32(len(c.data)), File: file, Inode: inode,
		Offset: offset, Places: places}
}

// vb46InA, vb46InB and vb46InC are the findings of kind for the chunks A, B and
// C of the fixture at epoch 7, each with found.
func vb46InA(kind FindingKind, found int) []Finding {
	out := []Finding{
		vb46Place(kind, 7, vb46A, "/a", 2, 4096, 2),
		vb46Place(kind, 7, vb46A, "/b", 3, 0, 1),
	}
	for i := range out {
		out[i].Found = found
	}
	return out
}

func vb46InB(kind FindingKind, found int) []Finding {
	f := vb46Place(kind, 7, vb46B, "/b", 3, 4096, 1)
	f.Found = found
	return []Finding{f}
}

func vb46InC(kind FindingKind, found int) []Finding {
	f := vb46Place(kind, 7, vb46C, "/d/c", 5, 0, 1)
	f.Found = found
	return []Finding{f}
}

// vb46Open is the unchecked finding of c, which names no file (ADR 0046 section
// 5).
func vb46Open(epoch uint64, c vb46Chunk, err error) Finding {
	return Finding{Kind: FindingUnchecked, Epoch: epoch, Chunk: c.hash, Size: uint32(len(c.data)), Err: err}
}

// vb46Fetching makes a reader and options with which Verify fetches c: with
// Contents, or without it and a listing that lacks c.
func vb46Fetching(local *store.Local, c vb46Chunk, contents bool) (*vb46Reader, VerifyOptions) {
	r := vb46Over(local)
	if !contents {
		r.onList = ins46Hide(c.key())
	}
	return r, VerifyOptions{Contents: contents}
}

// vb46Change runs a change of the bucket inside a hook.
func vb46Change(t *testing.T, steps ...func() error) {
	for _, step := range steps {
		if err := step(); err != nil {
			t.Errorf("setup: changing the bucket during the run: %v", err)
		}
	}
}

// TestVerifyListsChunksAfterTheSnapshots pins rule R1 of ADR 0046 section 3 and
// the cost of a healthy run in sections 4 and 8.
func TestVerifyListsChunksAfterTheSnapshots(t *testing.T) {
	ctx := t.Context()
	local, keys := vb46Older(t, ctx)
	var parts []string
	for _, d := range "0123456789abcdef" {
		parts = append(parts, "list "+chunkPrefix+string(d))
	}
	for _, opts := range vb46Options {
		what := vb46Name(opts)
		r := vb46Over(local)
		want, chunks := VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 3}, []vb46Chunk{vb46A, vb46B, vb46C}
		if opts.All {
			want.Snapshots, want.Chunks = 3, 4
			chunks = append(chunks, vb46D)
		}
		vb46Want(t, what, "sections 4 and 7", vb46Verify(ctx, r, opts), want, nil, "")

		for i, key := range keys {
			n := len(r.calls("get " + key))
			if read := opts.All || i == 2; (n > 0) != read {
				t.Errorf("%s made %d Gets of the snapshot %q, want it read: %v (ADR 0046 section 4)", what, n, key, read)
			}
		}
		if heads := r.calls("head " + chunkPrefix); len(heads) != 0 {
			t.Errorf("%s made the calls %q, want no Head of a chunk (ADR 0046 section 4)", what, heads)
		}
		lists, gets := r.calls("list "+chunkPrefix), r.calls("get "+chunkPrefix)
		if opts.Contents {
			if len(lists) != 0 {
				t.Errorf("%s made the calls %q, want no List of chunks (ADR 0046 section 4)", what, lists)
			}
			var once []string
			for _, c := range chunks {
				once = append(once, "get "+c.key())
			}
			slices.Sort(once)
			slices.Sort(gets)
			if !slices.Equal(gets, once) {
				t.Errorf("%s fetched\n  got  %q\n  want %q, each distinct chunk once (ADR 0046 sections 4 and 8)", what, gets, once)
			}
			continue
		}
		if len(gets) != 0 {
			t.Errorf("%s made the calls %q, want no Get of a chunk on a healthy bucket (ADR 0046 section 8)", what, gets)
		}
		if !slices.Equal(lists, parts) || r.paged {
			t.Errorf("%s listed\n  got  %q\n  want %q, each whole and once (ADR 0046 section 4)", what, lists, parts)
		}
		lastSnapshot, firstPart := -1, -1
		for i, call := range r.calls("") {
			if strings.HasPrefix(call, "get "+snapshotPrefix) {
				lastSnapshot = i
			}
			if firstPart < 0 && strings.HasPrefix(call, "list "+chunkPrefix) {
				firstPart = i
			}
		}
		if firstPart < lastSnapshot {
			t.Errorf("%s made the calls %q, want every Get of a snapshot before the first List of chunks (ADR 0046 section "+
				"3, R1)", what, r.calls(""))
		}
	}
}

// TestVerifyLooksAgainBeforeAFinding pins rule R4 of ADR 0046 section 3: a
// listing that lacks a chunk, or shows it with another size, gives no finding
// by itself. A chunk that is really gone is found beside it, and when it is the
// chunk that the listing is wrong about.
func TestVerifyLooksAgainBeforeAFinding(t *testing.T) {
	ctx := t.Context()
	size := func(n int64) func(string, []store.ObjectInfo) ([]store.ObjectInfo, error) {
		return func(_ string, infos []store.ObjectInfo) ([]store.ObjectInfo, error) {
			infos = slices.Clone(infos)
			for i := range infos {
				if infos[i].Key == vb46A.key() {
					infos[i].Size = n
				}
			}
			return infos, nil
		}
	}
	for _, tc := range []struct {
		name   string
		onList func(string, []store.ObjectInfo) ([]store.ObjectInfo, error)
	}{
		{"the listing lacks the chunk", ins46Hide(vb46A.key())},
		{"the listing shows a smaller size", size(100)},
		{"the listing shows a larger size", size(4097)},
		{"the listing shows the size 0", size(0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, _ := vb46Bucket(t, ctx)
			healthy := VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 3}

			r := vb46Over(local)
			r.onList = tc.onList
			vb46Want(t, "Verify", "section 3, R4", vb46Verify(ctx, r, VerifyOptions{}), healthy, nil, "")
			if gets := r.calls("get " + chunkPrefix); !slices.Equal(gets, []string{"get " + vb46A.key()}) {
				t.Errorf("Verify fetched %q, want the suspected chunk alone, once (ADR 0046 sections 4 and 8)", gets)
			}
			if heads := r.calls("head " + chunkPrefix); len(heads) != 0 {
				t.Errorf("Verify made the calls %q, want no Head of a chunk (ADR 0046 section 4)", heads)
			}

			ins46Delete(t, ctx, local, vb46C.key())
			r = vb46Over(local)
			r.onList = tc.onList
			one := healthy
			one.Missing = 1
			vb46Want(t, "Verify with another chunk deleted", "sections 3 and 8", vb46Verify(ctx, r, VerifyOptions{}), one,
				vb46InC(FindingMissing, 0), "")

			ins46Delete(t, ctx, local, vb46A.key())
			r = vb46Over(local)
			r.onList = tc.onList
			two := healthy
			two.Missing = 2
			vb46Want(t, "Verify with the chunk deleted", "sections 3 and 8", vb46Verify(ctx, r, VerifyOptions{}), two,
				append(vb46InA(FindingMissing, 0), vb46InC(FindingMissing, 0)...), "")
			if gets := r.calls("get " + vb46A.key()); len(gets) != 1 {
				t.Errorf("Verify fetched the deleted chunk %d times, want once (ADR 0046 section 8)", len(gets))
			}
		})
	}
}

// TestVerifyFetchesAMismatchTwice pins ADR 0046 section 4, "Fetching a chunk":
// other bytes are damage only if a second Get gives other bytes too.
func TestVerifyFetchesAMismatchTwice(t *testing.T) {
	ctx := t.Context()
	local, _ := vb46Bucket(t, ctx)
	flipped := slices.Clone(vb46A.data)
	flipped[2000] ^= 1
	for _, tc := range []struct {
		name string
		bad  []byte
		kind FindingKind
	}{
		{"a flipped bit", flipped, FindingCorrupt},
		{"too short", vb46A.data[:100], FindingWrongSize},
		{"too long", append(slices.Clone(vb46A.data), 0), FindingWrongSize},
		{"empty", []byte{}, FindingWrongSize},
	} {
		for _, contents := range []bool{false, true} {
			for _, both := range []bool{false, true} {
				what := fmt.Sprintf("Verify with Contents %v, %s, on both Gets %v", contents, tc.name, both)
				r, opts := vb46Fetching(local, vb46A, contents)
				r.onGet = func(key string, nth int) ([]byte, bool, error) {
					return slices.Clone(tc.bad), key == vb46A.key() && (nth == 1 || both), nil
				}
				want := VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 3}
				var findings []Finding
				switch {
				case both && tc.kind == FindingCorrupt:
					want.Corrupt = 1
					findings = vb46InA(FindingCorrupt, 0)
				case both:
					want.WrongSize = 1
					findings = vb46InA(FindingWrongSize, len(tc.bad))
				}
				vb46Want(t, what, "section 4", vb46Verify(ctx, r, opts), want, findings, "")
				if n := len(r.calls("get " + vb46A.key())); n != 2 {
					t.Errorf("%s fetched the chunk %d times, want exactly twice (ADR 0046 section 4)", what, n)
				}
			}
		}
	}
}

// TestVerifyOfAChunkDeletedWithItsSnapshot pins ADR 0046 section 4, "An absent
// chunk is damage only if its snapshot is still there", for the current
// snapshot: a mount commits, and the old snapshot and its chunk are deleted,
// while the chunk is fetched.
func TestVerifyOfAChunkDeletedWithItsSnapshot(t *testing.T) {
	ctx := t.Context()
	healthy := VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 3}
	without := func() vb46NS {
		ns := vb46Base()
		delete(ns[4].Entries, "c")
		delete(ns, 5)
		return ns
	}
	moved := func() vb46NS {
		ns := without()
		ns[1].Entries["moved"] = 6
		ns[6] = vb46File(6, 1, vb46C.ref())
		return ns
	}
	for _, contents := range []bool{false, true} {
		for _, tc := range []struct {
			name  string
			ns    vb46NS
			named bool // the new snapshot names the chunk
		}{
			{"the new snapshot does not name it", without(), false},
			{"the new snapshot names it", moved(), true},
		} {
			t.Run(fmt.Sprintf("%s, Contents %v", tc.name, contents), func(t *testing.T) {
				local, old := vb46Bucket(t, ctx)
				next := vb46Prepare(t, 8, tc.ns)
				r, opts := vb46Fetching(local, vb46C, contents)
				r.onGet = func(key string, nth int) ([]byte, bool, error) {
					if key == vb46C.key() && nth == 1 {
						vb46Change(t,
							func() error { return next.put(ctx, local) },
							func() error { return local.Delete(ctx, old) },
							func() error { return local.Delete(ctx, vb46C.key()) })
					}
					return nil, false, nil
				}
				want := healthy
				var findings []Finding
				if tc.named {
					want.Missing = 1
					findings = []Finding{vb46Place(FindingMissing, 8, vb46C, "/moved", 6, 0, 1)}
				}
				vb46Want(t, "Verify", "section 4", vb46Verify(ctx, r, opts), want, findings, "")
			})
		}

		t.Run(fmt.Sprintf("each snapshot is gone, Contents %v", contents), func(t *testing.T) {
			local, current := vb46Bucket(t, ctx)
			var nexts []vb46Next
			for epoch := uint64(8); epoch < 16; epoch++ {
				nexts = append(nexts, vb46Prepare(t, epoch, vb46Base()))
			}
			ins46Delete(t, ctx, local, vb46C.key())
			r, opts := vb46Fetching(local, vb46C, contents)
			// Each try fetches the chunk once, and one try ends before the next
			// begins, so current needs no lock.
			r.onGet = func(key string, nth int) ([]byte, bool, error) {
				if key == vb46C.key() && nth <= len(nexts) {
					next, gone := nexts[nth-1], current
					current = next.key
					vb46Change(t,
						func() error { return next.put(ctx, local) },
						func() error { return local.Delete(ctx, gone) })
				}
				return nil, false, nil
			}
			got := vb46Verify(ctx, r, opts)
			// Which of the three snapshots gives the epoch is not said.
			for i := range got.found {
				if e := got.found[i].Epoch; e < 7 || e > 10 {
					t.Errorf("the finding has the epoch %d, want that of a snapshot that named the chunk (ADR 0046 section 5)", e)
				}
				got.found[i].Epoch = 0
			}
			want := healthy
			want.Unchecked = 1
			vb46Want(t, "Verify", "sections 4 and 7", got, want, []Finding{vb46Open(0, vb46C, errors.New(vb46Pruned))},
				vb46Unchecked(1))
			if got.res.Damaged() {
				t.Error("Damaged() = true, want false: nothing is known about the chunk (ADR 0046 section 4)")
			}
			if n := len(r.calls("get " + vb46C.key())); n != 3 {
				t.Errorf("Verify fetched the chunk %d times, want three tries (ADR 0046 section 4)", n)
			}
		})
	}
}

// TestVerifyErrorsAreNotDamage pins ADR 0046 section 4, "Fetching a chunk" and
// "An error is never missing", and section 8, "Errors are not damage". A second
// Get follows an error, and damage needs wrong bytes twice. A store error that
// stays gives an error and no damage, and damage elsewhere is still found. The
// run stops when all 64 chunks of one batch are unchecked, and not when that
// many are unchecked in several batches.
func TestVerifyErrorsAreNotDamage(t *testing.T) {
	ctx := t.Context()
	healthy := VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 3}
	failGet := func(nth int) func(string, int) ([]byte, bool, error) {
		return func(key string, n int) ([]byte, bool, error) {
			if key != vb46A.key() {
				return nil, false, nil
			}
			if n < nth {
				return []byte("other bytes"), true, nil
			}
			return nil, true, ins46Err
		}
	}

	// An answer is what the hook gives to one Get of the chunk A.
	type answer func(key string) ([]byte, bool, error)
	fails := func(err error) answer {
		return func(string) ([]byte, bool, error) { return nil, true, err }
	}
	other := fails(errors.New("another store failure"))
	wrong := func(string) ([]byte, bool, error) { return []byte("other bytes"), true, nil }
	gone := func(key string) ([]byte, bool, error) { return nil, true, ins46Gone(key) }
	sound := func(string) ([]byte, bool, error) { return nil, false, nil }

	for _, contents := range []bool{false, true} {
		for _, tc := range []struct {
			name          string
			first, second answer
			missing       int
			unchecked     int
			found         []Finding
		}{
			{"an error and then the chunk", other, sound, 0, 0, nil},
			{"an error and then another one", other, fails(ins46Err), 0, 1, []Finding{vb46Open(7, vb46A, ins46Err)}},
			{"an error and then other bytes", fails(ins46Err), wrong, 0, 1, []Finding{vb46Open(7, vb46A, ins46Err)}},
			{"an error and then no chunk", fails(ins46Err), gone, 1, 0, vb46InA(FindingMissing, 0)},
		} {
			t.Run(fmt.Sprintf("%s, Contents %v", tc.name, contents), func(t *testing.T) {
				local, _ := vb46Bucket(t, ctx)
				r, opts := vb46Fetching(local, vb46A, contents)
				r.onGet = func(key string, nth int) ([]byte, bool, error) {
					switch {
					case key != vb46A.key():
						return nil, false, nil
					case nth == 1:
						return tc.first(key)
					}
					return tc.second(key)
				}
				want, text := healthy, ""
				want.Missing, want.Unchecked = tc.missing, tc.unchecked
				if tc.unchecked != 0 {
					text = vb46Unchecked(tc.unchecked)
				}
				got := vb46Verify(ctx, r, opts)
				vb46Want(t, "Verify", "section 4, Fetching a chunk", got, want, tc.found, text)
				if got.res.Damaged() != (tc.missing != 0) {
					t.Errorf("Damaged() = %v, want %v: a store error is not damage (ADR 0046 section 4)", got.res.Damaged(),
						tc.missing != 0)
				}
				if n := len(r.calls("get " + vb46A.key())); n != 2 {
					t.Errorf("Verify fetched the chunk %d times, want exactly twice (ADR 0046 section 4)", n)
				}
			})
		}

		for _, tc := range []struct {
			name  string
			onGet func(string, int) ([]byte, bool, error)
		}{
			{"the Get of a chunk fails", failGet(1)},
			{"the second Get of a mismatch fails", failGet(2)},
		} {
			t.Run(fmt.Sprintf("%s, Contents %v", tc.name, contents), func(t *testing.T) {
				local, _ := vb46Bucket(t, ctx)
				want := healthy
				want.Unchecked = 1
				r, opts := vb46Fetching(local, vb46A, contents)
				r.onGet = tc.onGet
				got := vb46Verify(ctx, r, opts)
				vb46Want(t, "Verify", "sections 4 and 7", got, want, []Finding{vb46Open(7, vb46A, ins46Err)}, vb46Unchecked(1))
				if got.res.Damaged() {
					t.Error("Damaged() = true, want false: a store error is not damage (ADR 0046 section 4)")
				}

				ins46Delete(t, ctx, local, vb46C.key())
				want.Missing = 1
				r, opts = vb46Fetching(local, vb46A, contents)
				r.onGet = tc.onGet
				got = vb46Verify(ctx, r, opts)
				vb46Want(t, "Verify with another chunk deleted", "sections 4 and 8", got, want,
					append(vb46InC(FindingMissing, 0), vb46Open(7, vb46A, ins46Err)), vb46Unchecked(1))
				if !got.res.Damaged() {
					t.Error("Damaged() = false, want true: another chunk is missing (ADR 0046 section 7)")
				}
			})
		}

		t.Run(fmt.Sprintf("the Head of the snapshot fails, Contents %v", contents), func(t *testing.T) {
			local, snap := vb46Bucket(t, ctx)
			ins46Delete(t, ctx, local, vb46C.key())
			ins46Flip(t, ctx, local, vb46A.key())
			r := vb46Over(local)
			r.onHead = func(key string) (bool, error) { return key == snap, ins46Err }
			want := healthy
			want.Unchecked = 1
			var findings []Finding
			if contents { // the flipped chunk is damage that does not rest on the Head
				want.Corrupt = 1
				findings = vb46InA(FindingCorrupt, 0)
			}
			got := vb46Verify(ctx, r, VerifyOptions{Contents: contents})
			vb46Want(t, "Verify", "sections 4 and 7", got, want, append(findings, vb46Open(7, vb46C, ins46Err)),
				vb46Unchecked(1))
			if got.res.Damaged() != contents {
				t.Errorf("Damaged() = %v, want %v (ADR 0046 section 7)", got.res.Damaged(), contents)
			}
		})

		t.Run(fmt.Sprintf("every Get of 200 chunks fails, Contents %v", contents), func(t *testing.T) {
			local, _ := vb46Many(t, ctx, 200, false)
			r := vb46Over(local)
			r.onGet = func(key string, _ int) ([]byte, bool, error) {
				return nil, strings.HasPrefix(key, chunkPrefix), ins46Err
			}
			got := vb46Verify(ctx, r, VerifyOptions{Contents: contents})
			if got.res.Damaged() {
				t.Errorf("Verify gave %+v, which is Damaged, want none: a store error is not damage (ADR 0046 section 4)", got.res)
			}
			if got.err == nil || got.err.Error() != vb46Unchecked(got.res.Unchecked) {
				t.Errorf("Verify = %v, want %q (ADR 0046 section 7)", got.err, vb46Unchecked(got.res.Unchecked))
			}
			if got.res.Unchecked != 64 || len(got.found) != 64 {
				t.Errorf("Verify left %d chunks unchecked with %d findings, want 64, the first batch, and one finding for each "+
					"(ADR 0046 section 4)", got.res.Unchecked, len(got.found))
			}
			gets := r.calls("get " + chunkPrefix)
			slices.Sort(gets)
			if n := len(slices.Compact(gets)); n != 64 {
				t.Errorf("Verify fetched %d distinct chunks of 200, want it to stop after the first 64 (ADR 0046 section 4)", n)
			}
		})
	}

	t.Run("every second chunk of 200 fails", func(t *testing.T) {
		local, chunks := vb46Many(t, ctx, 200, true)
		bad := map[string]bool{}
		var findings []Finding
		for i := 0; i < len(chunks); i += 2 {
			bad[chunks[i].key()] = true
			findings = append(findings, vb46Open(7, chunks[i], ins46Err))
		}
		r := vb46Over(local)
		r.onGet = func(key string, _ int) ([]byte, bool, error) { return nil, bad[key], ins46Err }
		got := vb46Verify(ctx, r, VerifyOptions{Contents: true})
		vb46Want(t, "Verify", "section 4: the number does not add up over batches", got,
			VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 200, Unchecked: 100}, findings, vb46Unchecked(100))
		if got.res.Damaged() {
			t.Error("Damaged() = true, want false: a store error is not damage (ADR 0046 section 4)")
		}
		gets := r.calls("get " + chunkPrefix)
		slices.Sort(gets)
		if n := len(slices.Compact(gets)); n != 200 {
			t.Errorf("Verify fetched %d distinct chunks, want all 200: no batch failed as a whole (ADR 0046 section 4)", n)
		}
	})

	t.Run("a listing part fails", func(t *testing.T) {
		local, _ := vb46Bucket(t, ctx)
		ins46Delete(t, ctx, local, vb46C.key())
		r := vb46Over(local)
		r.onList = func(prefix string, infos []store.ObjectInfo) ([]store.ObjectInfo, error) {
			if prefix == chunkPrefix+"7" {
				return nil, ins46Err
			}
			return infos, nil
		}
		got := vb46Verify(ctx, r, VerifyOptions{})
		vb46Want(t, "Verify", "sections 4 and 7", got, healthy, nil, "list chunks: "+ins46Err.Error())
		if !errors.Is(got.err, ins46Err) {
			t.Errorf("Verify = %v, want it to wrap the store's error (ADR 0046 section 7)", got.err)
		}
	})

	// A store error about the older snapshots, with the texts of section 7.
	older, keys := vb46Older(t, ctx)
	for _, tc := range []struct {
		name string
		set  func(r *vb46Reader)
		text string
	}{
		{"the Get of an older snapshot fails", func(r *vb46Reader) { r.onGet = ins46FailGet(keys[0], ins46Err) },
			"read snapshot " + keys[0] + ": "},
		{"the listing of the snapshots fails", func(r *vb46Reader) {
			r.onList = func(prefix string, infos []store.ObjectInfo) ([]store.ObjectInfo, error) {
				if prefix == snapshotPrefix {
					return nil, ins46Err
				}
				return infos, nil
			}
		}, "list snapshots: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := vb46Over(older)
			tc.set(r)
			got := vb46Verify(ctx, r, VerifyOptions{All: true})
			vb46WantFindings(t, "Verify", "section 8", got.found, nil)
			if got.res.Damaged() {
				t.Errorf("Verify gave %+v, which is Damaged, want none (ADR 0046 section 8)", got.res)
			}
			if !errors.Is(got.err, ins46Err) || got.err.Error() != tc.text+ins46Err.Error() {
				t.Errorf("Verify error\n  got  %v\n  want %s, wrapped\n(ADR 0046 section 7)", got.err, tc.text+ins46Err.Error())
			}
		})
	}
}

// TestVerifyWhenSnapshotsArePruned pins rules R2 and R3 of ADR 0046 section 3
// and, for an older snapshot, section 4's "It was pruned, and its absent chunks
// are dropped". A pass prunes the oldest first, so both older snapshots go.
func TestVerifyWhenSnapshotsArePruned(t *testing.T) {
	ctx := t.Context()
	whole := VerifyResult{Epoch: 7, Snapshots: 3, Chunks: 4}
	// prune deletes the older snapshots, and the chunk that only they name.
	prune := func(t *testing.T, local *store.Local, keys []string) {
		vb46Change(t,
			func() error { return local.Delete(ctx, keys[0]) },
			func() error { return local.Delete(ctx, keys[1]) },
			func() error { return local.Delete(ctx, vb46D.key()) })
	}

	for _, contents := range []bool{false, true} {
		opts := VerifyOptions{All: true, Contents: contents}
		t.Run(fmt.Sprintf("listed and gone when it is read, Contents %v", contents), func(t *testing.T) {
			local, keys := vb46Older(t, ctx)
			r := vb46Over(local)
			r.onGet = ins46FailGet(keys[0], ins46Gone(keys[0]))
			want := whole
			want.Snapshots = 2
			vb46Want(t, "Verify", "section 3, R3", vb46Verify(ctx, r, opts), want, nil, "")

			ins46Delete(t, ctx, local, vb46D.key())
			r = vb46Over(local)
			r.onGet = ins46FailGet(keys[0], ins46Gone(keys[0]))
			want.Missing = 1
			vb46Want(t, "Verify with a chunk deleted", "sections 3 and 8", vb46Verify(ctx, r, opts), want,
				[]Finding{vb46Place(FindingMissing, 6, vb46D, "/old", 2, 0, 1)}, "")
		})
		t.Run(fmt.Sprintf("gone when its chunk is settled, Contents %v", contents), func(t *testing.T) {
			local, keys := vb46Older(t, ctx)
			r := vb46Over(local)
			if !contents {
				r.onList = ins46Hide(vb46D.key())
			}
			r.onGet = func(key string, nth int) ([]byte, bool, error) {
				if key == vb46D.key() && nth == 1 {
					prune(t, local, keys)
				}
				return nil, false, nil
			}
			vb46Want(t, "Verify", "section 4", vb46Verify(ctx, r, opts), whole, nil, "")
			if n := len(r.calls("get " + vb46D.key())); n != 1 {
				t.Errorf("Verify fetched the chunk %d times, want once (ADR 0046 sections 4 and 8)", n)
			}
		})
	}

	t.Run("gone when its chunks are to be fetched", func(t *testing.T) {
		local, keys := vb46Older(t, ctx)
		r := vb46Over(local)
		var once sync.Once
		r.onList = func(prefix string, infos []store.ObjectInfo) ([]store.ObjectInfo, error) {
			if !strings.HasPrefix(prefix, chunkPrefix) {
				return infos, nil
			}
			once.Do(func() { prune(t, local, keys) })
			return ins46Hide(vb46D.key())(prefix, infos)
		}
		vb46Want(t, "Verify", "section 4, Batches", vb46Verify(ctx, r, VerifyOptions{All: true}), whole, nil, "")
	})

	t.Run("the root pointer moves during the load", func(t *testing.T) {
		local, _ := vb46Bucket(t, ctx)
		old := ins46RootBytes(t, ins46Root(6, si38SnapKey(6, ins46Nonce, si38Sum([]byte("pruned")))))
		for _, opts := range vb46Options {
			r := vb46Over(local)
			r.onGet = func(key string, nth int) ([]byte, bool, error) { return old, key == rootKey && nth == 1, nil }
			vb46Want(t, vb46Name(opts), "section 3, R2", vb46Verify(ctx, r, opts),
				VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 3}, nil, "")
		}
	})
}

// TestVerifyAcceptsWhatOlderBuildsLeft pins ADR 0046 section 4: an inode that
// no path reaches is no damage, and neither is a format-1 bucket (assumption
// 21). The chunks of such an inode are checked all the same (assumption 10).
func TestVerifyAcceptsWhatOlderBuildsLeft(t *testing.T) {
	ctx := t.Context()
	lone := vb46Make("lone", 4096)
	local := si38Local(t)
	vb46Store(t, ctx, local, vb46A, vb46B, vb46C, lone)
	ns := vb46Base()
	ns[9] = vb46File(9, 1, vb46Ref{Size: 4096}, lone.ref())
	vb46Commit(t, ctx, local, 7, ns)
	v1 := lf38Seed(t, ctx)
	for _, opts := range vb46Options {
		vb46Want(t, vb46Name(opts)+", an inode that no entry names", "section 4", vb46Verify(ctx, vb46Over(local), opts),
			VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 4}, nil, "")
		vb46Want(t, vb46Name(opts)+", format 1", "section 5", vb46Verify(ctx, vb46Over(v1), opts),
			VerifyResult{Epoch: 3, Snapshots: 1}, nil, "")
	}
	ins46Delete(t, ctx, local, lone.key())
	for _, opts := range vb46Options {
		vb46Want(t, vb46Name(opts)+", the chunk of an inode that no entry names", "sections 4 and 7",
			vb46Verify(ctx, vb46Over(local), opts), VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 4, Missing: 1},
			[]Finding{vb46Place(FindingMissing, 7, lone, "", 9, 4096, 1)}, "")
	}
}

// TestVerifyBesideAMount pins ADR 0046 section 4, "False alarms", all rules
// together: beside a mount that commits and prunes, Verify reports nothing, and
// its error is nil or the one of a root pointer that moved at each start.
//
// The runs alternate between All alone and All with Contents. A run counts for
// its kind if its error is nil and the mount finished a commit during it, and
// each kind must have one that counts. The mount first commits at full speed,
// and then pauses after each commit, so that a run can finish.
func TestVerifyBesideAMount(t *testing.T) {
	const (
		fullSpeed = time.Second
		pause     = 20 * time.Millisecond
		limit     = 30 * time.Second
	)
	ctx := t.Context()
	local := si38Local(t)
	fs, err := New(ctx, Config{Store: local, ChunkSize: 4096, OwnerUID: 501, OwnerGID: 20, SnapshotRetention: 1,
		Log: quietLog()})
	if err != nil {
		t.Fatalf("setup: New over an empty bucket: %v", err)
	}
	kinds := []VerifyOptions{{All: true}, {All: true, Contents: true}}
	// The commits that the mount finished.
	var commits atomic.Int64
	// The runs of each kind: all, those with a nil error, and those that count.
	var made, whole, counted [2]atomic.Int64

	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for run := 0; ; run++ {
			select {
			case <-stop:
				return
			default:
			}
			kind := run % len(kinds)
			before := commits.Load()
			got := vb46Verify(ctx, local, kinds[kind])
			after := commits.Load()
			made[kind].Add(1)
			if len(got.found) != 0 || got.res.Damaged() || (got.err != nil && got.err.Error() != ins46Moved) {
				t.Errorf("%s beside a mount, run %d, gave %+v, %v and the findings %+v, want no finding, and nil or %q (ADR "+
					"0046 section 4)", vb46Name(kinds[kind]), run, got.res, got.err, got.found, ins46Moved)
				return
			}
			if got.err == nil {
				whole[kind].Add(1)
				if after != before {
					counted[kind].Add(1)
				}
			}
		}
	}()
	end := sync.OnceFunc(func() {
		close(stop)
		<-done
	})
	defer end()
	gaveUp := func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	}

	name := func(i int) string { return fmt.Sprintf("file-%d", i) }
	start := time.Now()
	commit := func() {
		t.Helper()
		if err := fs.Sync(ctx); err != nil {
			t.Fatalf("setup: Sync: %v", err)
		}
		commits.Add(1)
		if time.Since(start) >= fullSpeed {
			time.Sleep(pause)
		}
	}
	late := false
	for i := 0; !gaveUp(); i++ {
		took := time.Since(start)
		if took >= fullSpeed && counted[0].Load() > 0 && counted[1].Load() > 0 {
			break
		}
		if took >= limit {
			late = true
			break
		}
		h := mustCreate(t, fs, fs.Root(), name(i))
		mustWrite(t, fs, h, 0, vb46Make(name(i), 10000).data)
		commit()
		if i >= 3 {
			if err := fs.Remove(ctx, testCaller, fs.Root(), name(i-3)); err != nil {
				t.Fatalf("setup: Remove(%q): %v", name(i-3), err)
			}
			commit()
		}
	}
	end()
	for kind, opts := range kinds {
		t.Logf("%s beside %d commits: %d runs, %d with a nil error, %d that count", vb46Name(opts), commits.Load(),
			made[kind].Load(), whole[kind].Load(), counted[kind].Load())
	}
	if late {
		for kind, opts := range kinds {
			t.Errorf("after %v, %s was run %d times, had a nil error %d times, and counted %d times, want each kind to have a "+
				"run with a nil error during which the mount committed (ADR 0046 section 4)", limit, vb46Name(opts),
				made[kind].Load(), whole[kind].Load(), counted[kind].Load())
		}
	}

	if err := fs.Close(ctx); err != nil {
		t.Fatalf("setup: Close: %v", err)
	}
	for _, opts := range kinds {
		got := vb46Verify(ctx, local, opts)
		if got.err != nil || len(got.found) != 0 || got.res.Damaged() || got.res.Chunks == 0 {
			t.Errorf("%s after Close gave %+v, %v and the findings %+v, want chunks, no finding and nil (ADR 0046 section 4)",
				vb46Name(opts), got.res, got.err, got.found)
		}
	}
}

// TestVerifyFetchesAgainForAnotherSnapshot pins ADR 0046 section 4, "A chunk
// whose snapshot is gone": with All, a chunk that is not sound, and whose
// snapshot was pruned during the run, is fetched again for each snapshot still
// to come that names it. Section 7 says what Progress of StepFetch gives then.
//
// The chunk X is deleted before each run, and the bucket changes on the first
// Get of X. The first three rows and the subtest "every kind, in a later batch"
// fail without the rule. The rows "no snapshot is left that names it" and
// "without All" pass with and without it: they guard against a rule that goes
// too far.
//
// The last table pins section 4, "An error is never missing", for such a
// bucket: Verify stops if all 64 chunks of a full batch are unchecked, also if
// the new snapshot does not name them, and then counts and reports each of them.
// Its first three rows fail if Verify goes on to the end instead. Its other rows
// pass with and without that rule, and guard against one that goes too far. In
// "one chunk of each is sound" no full batch is unchecked as a whole. In "every
// chunk is damaged" and "every chunk is absent" nothing is unchecked, because
// the bucket did answer, and no current file uses any of the chunks.
func TestVerifyFetchesAgainForAnotherSnapshot(t *testing.T) {
	ctx := t.Context()
	x := vb46Make("X", 4096)
	empty := func() vb46NS { return vb46NS{1: vb46Dir(1, 0, nil)} }
	names := func() vb46NS {
		return vb46NS{1: vb46Dir(1, 0, map[string]uint64{"x": 2}), 2: vb46File(2, 1, x.ref())}
	}

	// run runs Verify over r, and calls change on the first Get of X, before that
	// Get finds nothing. It requires every call of Progress with StepFetch to have
	// the same total, the number of chunks, and a done that does not pass it. If
	// whole is set, the last call must have them equal.
	run := func(t *testing.T, r *vb46Reader, opts VerifyOptions, chunks int, whole bool, change func()) vb46Run {
		t.Helper()
		others := r.onGet
		r.onGet = func(key string, nth int) ([]byte, bool, error) {
			if key == x.key() && nth == 1 {
				change()
				return nil, true, ins46Gone(key)
			}
			if others != nil {
				return others(key, nth)
			}
			return nil, false, nil
		}
		type call struct{ done, total int }
		var fetch []call
		opts.Progress = func(step VerifyStep, done, total int) {
			if step == StepFetch {
				fetch = append(fetch, call{done, total})
			}
		}
		got := vb46Verify(ctx, r, opts)
		for i, c := range fetch {
			if c.total != chunks || c.done > c.total {
				t.Errorf("Progress of %q: call %d is %v, want the total %d and a done that does not pass it (ADR 0046 section "+
					"7): %v", StepFetch, i, c, chunks, fetch)
			}
		}
		if whole && (len(fetch) == 0 || fetch[len(fetch)-1].done != fetch[len(fetch)-1].total) {
			t.Errorf("Progress of %q gave %v, want the last call at total of total (ADR 0046 section 7)", StepFetch, fetch)
		}
		return got
	}

	type commit struct {
		epoch uint64
		ns    vb46NS
	}
	for _, tc := range []struct {
		name    string
		commits []commit // the root pointer names the last
		next    uint64   // the epoch of the snapshot D, or 0 for none
		gone    []int    // the commits whose snapshots are deleted
		all     bool
		want    VerifyResult
		epoch   uint64 // of the finding, or 0 for no finding
		gets    int    // of X
	}{
		{"the current snapshot is replaced", []commit{{6, names()}, {7, names()}}, 8, []int{1}, true,
			VerifyResult{Epoch: 7, Snapshots: 2, Chunks: 1, Missing: 1}, 6, 2},
		{"a newer snapshot still names it", []commit{{8, names()}, {7, names()}}, 9, []int{1}, true,
			VerifyResult{Epoch: 7, Snapshots: 2, Chunks: 1, Missing: 1}, 8, 2},
		{"an older snapshot is pruned", []commit{{6, names()}, {7, names()}, {8, empty()}}, 0, []int{1}, true,
			VerifyResult{Epoch: 8, Snapshots: 3, Chunks: 1, Missing: 1}, 6, 2},
		{"no snapshot is left that names it", []commit{{6, names()}, {7, names()}}, 8, []int{1, 0}, true,
			VerifyResult{Epoch: 7, Snapshots: 2, Chunks: 1}, 0, 1},
		{"without All", []commit{{6, names()}, {7, names()}}, 8, []int{1}, false,
			VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 1}, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := si38Local(t)
			var keys []string
			for _, c := range tc.commits {
				keys = append(keys, vb46Commit(t, ctx, local, c.epoch, c.ns))
			}
			var steps []func() error
			if tc.next != 0 {
				d := vb46Prepare(t, tc.next, empty())
				steps = append(steps, func() error { return d.put(ctx, local) })
			}
			for _, i := range tc.gone {
				steps = append(steps, func() error { return local.Delete(ctx, keys[i]) })
			}
			var findings []Finding
			if tc.epoch != 0 {
				findings = []Finding{vb46Place(FindingMissing, tc.epoch, x, "/x", 2, 0, 1)}
			}
			r := vb46Over(local)
			got := run(t, r, VerifyOptions{All: tc.all}, 1, tc.epoch != 0, func() { vb46Change(t, steps...) })
			vb46Want(t, "Verify", "section 4, A chunk whose snapshot is gone", got, tc.want, findings, "")
			if n := len(r.calls("get " + x.key())); n != tc.gets {
				t.Errorf("Verify fetched the chunk %d times, want %d (ADR 0046 section 4)", n, tc.gets)
			}
		})
	}

	// The chunks of /first fill one batch, so those of /second are in a later
	// one, after the current snapshot was replaced.
	t.Run("every kind, in a later batch", func(t *testing.T) {
		local := si38Local(t)
		first := []vb46Ref{x.ref()}
		var sound []vb46Chunk
		for i := range 63 {
			c := vb46Make(fmt.Sprintf("sound %d", i), 4096)
			sound = append(sound, c)
			first = append(first, c.ref())
		}
		vb46Store(t, ctx, local, sound...)
		m, w, k, u := vb46Make("M", 4096), vb46Make("W", 4096), vb46Make("K", 4096), vb46Make("U", 4096)
		vb46Store(t, ctx, local, k, u)
		ins46Put(t, ctx, local, w.key(), w.data[:100])
		ins46Flip(t, ctx, local, k.key())
		ns := vb46NS{
			1: vb46Dir(1, 0, map[string]uint64{"first": 2, "second": 3}),
			2: vb46File(2, 1, first...),
			3: vb46File(3, 1, m.ref(), w.ref(), k.ref(), u.ref()),
		}
		vb46Commit(t, ctx, local, 6, ns)
		current := vb46Commit(t, ctx, local, 7, ns)
		d := vb46Prepare(t, 8, empty())

		r := vb46Over(local)
		r.onGet = ins46FailGet(u.key(), ins46Err)
		got := run(t, r, VerifyOptions{All: true, Contents: true}, 68, true, func() {
			vb46Change(t,
				func() error { return d.put(ctx, local) },
				func() error { return local.Delete(ctx, current) })
		})
		wrong := vb46Place(FindingWrongSize, 6, w, "/second", 3, 4096, 1)
		wrong.Found = 100
		vb46Want(t, "Verify", "section 4, A chunk whose snapshot is gone", got,
			VerifyResult{Epoch: 7, Snapshots: 2, Chunks: 68, Missing: 2, WrongSize: 1, Corrupt: 1, Unchecked: 1},
			[]Finding{
				vb46Place(FindingMissing, 6, x, "/first", 2, 0, 1),
				vb46Place(FindingMissing, 6, m, "/second", 3, 0, 1),
				wrong,
				vb46Place(FindingCorrupt, 6, k, "/second", 3, 8192, 1),
				vb46Open(6, u, ins46Err),
			}, "blobfs: chunks that could not be checked: 1")
		for i, c := range sound {
			if n := len(r.calls("get " + c.key())); n != 1 {
				t.Errorf("Verify fetched the sound chunk %d of /first %d times, want once: a sound chunk is never put back (ADR "+
					"0046 section 4)", i, n)
			}
		}
		if n := len(r.calls("get " + x.key())); n != 2 {
			t.Errorf("Verify fetched the chunk X %d times, want twice (ADR 0046 section 4)", n)
		}
	})

	// Here too /first fills the first batch. /second takes three full batches
	// and a part of one.
	first := []vb46Ref{x.ref()}
	var stored, second []vb46Chunk
	for i := range 63 {
		c := vb46Make(fmt.Sprintf("first %d", i), 4096)
		stored = append(stored, c)
		first = append(first, c.ref())
	}
	var refs []vb46Ref
	for i := range 200 {
		c := vb46Make(fmt.Sprintf("second %d", i), 4096)
		second = append(second, c)
		refs = append(refs, c.ref())
	}
	for _, tc := range []struct {
		name    string
		next    vb46NS // of the snapshot D
		fails   string // "Get" of the chunks of /second that are not sound, "Head" of D, or "" for neither
		sound   []int  // the chunks of /second that are stored and can be read
		damaged bool   // the other chunks of /second are stored with a flipped bit, and not absent
		keep    bool   // D names the first chunk of /second
		stops   bool
	}{
		{"no file is left", empty(), "Get", nil, false, false, true},
		{"one file is left", vb46NS{1: vb46Dir(1, 0, map[string]uint64{"keep": 2}), 2: vb46File(2, 1, second[0].ref())},
			"Get", nil, false, true, true},
		{"the Head fails", empty(), "Head", nil, false, false, true},
		{"one chunk of each is sound", empty(), "Get", []int{0, 64, 128}, false, false, false},
		{"every chunk is damaged", empty(), "", nil, true, false, false},
		{"every chunk is absent", empty(), "", nil, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := si38Local(t)
			vb46Store(t, ctx, local, stored...)
			bad := map[string]bool{}
			for i, c := range second {
				sound := slices.Contains(tc.sound, i)
				if sound || tc.damaged {
					vb46Store(t, ctx, local, c)
				}
				if !sound {
					bad[c.key()] = true
					if tc.damaged {
						ins46Flip(t, ctx, local, c.key())
					}
				}
			}
			current := vb46Commit(t, ctx, local, 7, vb46NS{
				1: vb46Dir(1, 0, map[string]uint64{"first": 2, "second": 3}),
				2: vb46File(2, 1, first...),
				3: vb46File(3, 1, refs...),
			})
			d := vb46Prepare(t, 8, tc.next)

			r := vb46Over(local)
			switch tc.fails {
			case "Head":
				r.onHead = func(key string) (bool, error) { return key == d.key, ins46Err }
			case "Get":
				r.onGet = func(key string, _ int) ([]byte, bool, error) { return nil, bad[key], ins46Err }
			}
			got := run(t, r, VerifyOptions{Contents: true}, 264, false, func() {
				vb46Change(t,
					func() error { return d.put(ctx, local) },
					func() error { return local.Delete(ctx, current) })
			})

			want, text, fetched := VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 264}, "", second
			var findings []Finding
			if tc.stops {
				want.Unchecked = 64
				text = "blobfs: chunks that could not be checked: 64"
				fetched = second[:64]
				for _, c := range fetched {
					findings = append(findings, vb46Open(7, c, ins46Err))
				}
				if tc.keep {
					findings[0].Epoch = 8
				}
			}
			vb46Want(t, "Verify", "section 4, An error is never missing", got, want, findings, text)
			if got.res.Damaged() {
				t.Error("Damaged() = true, want false: no current file has a chunk that is known to be damaged (ADR 0046 section 4)")
			}
			for i, c := range second {
				if n := len(r.calls("get " + c.key())); (n > 0) != (i < len(fetched)) {
					t.Errorf("Verify fetched the chunk %d of /second %d times, want the first %d of them fetched and no other "+
						"(ADR 0046 section 4)", i, n, len(fetched))
				}
			}
		})
	}
}

// vb46GoneFrom makes the bucket of r disappear. trigger sees each call, as "get
// KEY" with the number of that Get of the key, or as "list PREFIX" with 0. From
// the first call for which it is true, and that call included, every Get and
// Head finds nothing, and every List gives no entries and listErr.
func vb46GoneFrom(r *vb46Reader, listErr error, trigger func(call string, nth int) bool) {
	var gone atomic.Bool
	r.onGet = func(key string, nth int) ([]byte, bool, error) {
		if trigger("get "+key, nth) {
			gone.Store(true)
		}
		return nil, gone.Load(), ins46Gone(key)
	}
	r.onHead = func(key string) (bool, error) { return gone.Load(), ins46Gone(key) }
	r.onList = func(prefix string, infos []store.ObjectInfo) ([]store.ObjectInfo, error) {
		if trigger("list "+prefix, 0) {
			gone.Store(true)
		}
		if gone.Load() {
			return nil, listErr
		}
		return infos, nil
	}
}

// TestVerifyWhenTheBucketIsGone pins ADR 0046 section 4, "A bucket that is gone
// is never intact": as its last step before a nil error, Verify reads the root
// pointer once more. If it is not found, the error is the one that Inspect
// gives for such a bucket, and any other error ends the run too.
func TestVerifyWhenTheBucketIsGone(t *testing.T) {
	ctx := t.Context()
	whole := VerifyResult{Epoch: 7, Snapshots: 3, Chunks: 4}
	healthy := VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 3}
	// from is the trigger of the nth call, where a List has the number 0.
	from := func(call string, nth int) func(string, int) bool {
		return func(c string, n int) bool { return c == call && n == nth }
	}

	missing := whole
	missing.Missing = 1
	for _, tc := range []struct {
		name     string
		contents bool
		delete   bool // the chunk C, before the run
		trigger  func(keys []string) func(string, int) bool
		listErr  error
		want     VerifyResult
		found    []Finding
		text     string
		wraps    error
	}{
		{"before an older snapshot is loaded again", true, false,
			func(keys []string) func(string, int) bool { return from("get "+keys[1], 2) },
			nil, whole, nil, ins46NoFilesystem, ErrNoFilesystem},
		{"when a chunk of an older snapshot is fetched", true, false,
			func([]string) func(string, int) bool { return from("get "+vb46D.key(), 1) },
			nil, whole, nil, ins46NoFilesystem, ErrNoFilesystem},
		// This row guards the listings: without the last step it passes too.
		{"when the chunks are listed", false, false,
			func([]string) func(string, int) bool { return from("list "+chunkPrefix+"0", 0) },
			nil, whole, nil, ins46NoFilesystem, ErrNoFilesystem},
		{"and a List fails, as on S3", true, false,
			func(keys []string) func(string, int) bool { return from("get "+keys[1], 2) },
			store.ErrNotFound, whole, nil,
			"the bucket holds no root pointer, and listing it failed: " + store.ErrNotFound.Error(), nil},
		{"after damage was found", true, true,
			func(keys []string) func(string, int) bool { return from("get "+keys[1], 2) },
			nil, missing, vb46InC(FindingMissing, 0), ins46NoFilesystem, ErrNoFilesystem},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, keys := vb46Older(t, ctx)
			if tc.delete {
				ins46Delete(t, ctx, local, vb46C.key())
			}
			r := vb46Over(local)
			vb46GoneFrom(r, tc.listErr, tc.trigger(keys))
			got := vb46Verify(ctx, r, VerifyOptions{All: true, Contents: tc.contents})
			vb46Want(t, "Verify", "section 4", got, tc.want, tc.found, tc.text)
			ins46WantWraps(t, "Verify", got.err, tc.wraps)
			if got.res.Damaged() != tc.delete {
				t.Errorf("Damaged() = %v, want %v (ADR 0046 section 7)", got.res.Damaged(), tc.delete)
			}
		})
	}

	for _, contents := range []bool{false, true} {
		t.Run(fmt.Sprintf("when the older snapshots are read, Contents %v", contents), func(t *testing.T) {
			local := si38Local(t)
			vb46Store(t, ctx, local, vb46A, vb46D)
			vb46Commit(t, ctx, local, 5, vb46OldNS())
			key := vb46Commit(t, ctx, local, 6, vb46OldNS())
			vb46Commit(t, ctx, local, 7, vb46NS{1: vb46Dir(1, 0, nil)})
			r := vb46Over(local)
			vb46GoneFrom(r, nil, from("get "+key, 1))
			got := vb46Verify(ctx, r, VerifyOptions{All: true, Contents: contents})
			// The newest of the older snapshots is read first, so neither of them
			// is collected.
			vb46Want(t, "Verify", "section 4", got, VerifyResult{Epoch: 7, Snapshots: 1}, nil, ins46NoFilesystem)
			ins46WantWraps(t, "Verify", got.err, ErrNoFilesystem)
		})
	}

	t.Run("only the root pointer is gone", func(t *testing.T) {
		local, _ := vb46Bucket(t, ctx)
		r := vb46Over(local)
		r.onGet = func(key string, nth int) ([]byte, bool, error) {
			if key == vb46A.key() && nth == 1 {
				vb46Change(t, func() error { return local.Delete(ctx, rootKey) })
			}
			return nil, false, nil
		}
		got := vb46Verify(ctx, r, VerifyOptions{Contents: true})
		vb46Want(t, "Verify", "section 4", got, healthy, nil, ErrRootLost.Error())
		ins46WantWraps(t, "Verify", got.err, ErrRootLost)
	})

	t.Run("the last read of the root pointer fails", func(t *testing.T) {
		local, _ := vb46Bucket(t, ctx)
		for _, opts := range vb46Options {
			what := vb46Name(opts)
			r := vb46Over(local)
			r.onGet = func(key string, nth int) ([]byte, bool, error) { return nil, key == rootKey && nth >= 2, ins46Err }
			got := vb46Verify(ctx, r, opts)
			vb46Want(t, what, "section 4", got, healthy, nil, "read root pointer: "+ins46Err.Error())
			ins46WantWraps(t, what, got.err, nil)
			if !errors.Is(got.err, ins46Err) {
				t.Errorf("%s = %v, want it to wrap the store's error (ADR 0046 section 7)", what, got.err)
			}
		}
	})
}

// TestVerifyNamesEachFile pins ADR 0046 sections 5 and 7: one finding for each
// file that uses a damaged chunk, with its whole path, its first place and the
// number of places, and counts of distinct chunks.
func TestVerifyNamesEachFile(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name   string
		damage func(t *testing.T, local *store.Local)
		plain  VerifyResult // without Contents; with it, Corrupt is added
		found  []Finding
		hidden []Finding // found with Contents alone
	}{
		{"a chunk of two files deleted", func(t *testing.T, local *store.Local) {
			ins46Delete(t, ctx, local, vb46A.key())
		}, VerifyResult{Missing: 1}, vb46InA(FindingMissing, 0), nil},
		{"every chunk deleted", func(t *testing.T, local *store.Local) {
			for _, c := range []vb46Chunk{vb46A, vb46B, vb46C} {
				ins46Delete(t, ctx, local, c.key())
			}
		}, VerifyResult{Missing: 3}, slices.Concat(vb46InA(FindingMissing, 0), vb46InB(FindingMissing, 0),
			vb46InC(FindingMissing, 0)), nil},
		{"one chunk short, one long and one flipped", func(t *testing.T, local *store.Local) {
			ins46Put(t, ctx, local, vb46A.key(), vb46A.data[:100])
			ins46Put(t, ctx, local, vb46B.key(), append(slices.Clone(vb46B.data), 0))
			ins46Flip(t, ctx, local, vb46C.key())
		}, VerifyResult{WrongSize: 2}, append(vb46InA(FindingWrongSize, 100), vb46InB(FindingWrongSize, 101)...),
			vb46InC(FindingCorrupt, 0)},
		{"one chunk empty", func(t *testing.T, local *store.Local) {
			ins46Put(t, ctx, local, vb46C.key(), nil)
		}, VerifyResult{WrongSize: 1}, vb46InC(FindingWrongSize, 0), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, _ := vb46Bucket(t, ctx)
			tc.damage(t, local)
			want := tc.plain
			want.Epoch, want.Snapshots, want.Chunks = 7, 1, 3
			vb46Want(t, "Verify", "sections 5 and 7", vb46Verify(ctx, vb46Over(local), VerifyOptions{}), want, tc.found, "")
			if tc.hidden != nil {
				want.Corrupt = 1
			}
			vb46Want(t, "Verify with Contents", "sections 5 and 7",
				vb46Verify(ctx, vb46Over(local), VerifyOptions{Contents: true}), want, slices.Concat(tc.found, tc.hidden), "")
		})
	}
}

// TestVerifyAcrossBatches pins ADR 0046 section 4, "Batches": each damaged
// chunk of a file that takes more than one batch is found at its own place.
func TestVerifyAcrossBatches(t *testing.T) {
	ctx := t.Context()
	local, chunks := vb46Many(t, ctx, 200, true)
	var findings []Finding
	for _, i := range []int{0, 63, 64, 130, 199} {
		ins46Delete(t, ctx, local, chunks[i].key())
		findings = append(findings, vb46Place(FindingMissing, 7, chunks[i], "/big", 2, uint64(i)*4096, 1))
	}
	for _, contents := range []bool{false, true} {
		opts := VerifyOptions{Contents: contents}
		vb46Want(t, vb46Name(opts), "section 4", vb46Verify(ctx, vb46Over(local), opts),
			VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 200, Missing: 5}, findings, "")
	}
}

// TestVerifyAllChecksTheOlderSnapshots pins ADR 0046 section 4's scope: damage
// that only an older snapshot holds is found with All alone, under the epoch of
// the newest snapshot that names the chunk. An older snapshot that fails its
// checks only when it is loaded again ends the run with that error.
func TestVerifyAllChecksTheOlderSnapshots(t *testing.T) {
	ctx := t.Context()
	current := VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 3}
	whole := VerifyResult{Epoch: 7, Snapshots: 3, Chunks: 4}
	oldD := func(kind FindingKind, epoch uint64) []Finding {
		return []Finding{vb46Place(kind, epoch, vb46D, "/old", 2, 0, 1)}
	}

	t.Run("a chunk of older snapshots", func(t *testing.T) {
		local, _ := vb46Older(t, ctx)
		ins46Flip(t, ctx, local, vb46D.key())
		corrupt := whole
		corrupt.Corrupt = 1
		vb46Want(t, "Verify with All and Contents", "section 4",
			vb46Verify(ctx, vb46Over(local), VerifyOptions{All: true, Contents: true}), corrupt, oldD(FindingCorrupt, 6), "")
		ins46Delete(t, ctx, local, vb46D.key())
		missing := whole
		missing.Missing = 1
		for _, opts := range vb46Options {
			if opts.All {
				vb46Want(t, vb46Name(opts), "section 4", vb46Verify(ctx, vb46Over(local), opts), missing,
					oldD(FindingMissing, 6), "")
			} else {
				vb46Want(t, vb46Name(opts), "section 4", vb46Verify(ctx, vb46Over(local), opts), current, nil, "")
			}
		}
	})

	t.Run("a chunk of every snapshot", func(t *testing.T) {
		local, _ := vb46Older(t, ctx)
		ins46Delete(t, ctx, local, vb46A.key())
		missing := whole
		missing.Missing = 1
		vb46Want(t, "Verify with All", "section 4, Batches", vb46Verify(ctx, vb46Over(local), VerifyOptions{All: true}),
			missing, vb46InA(FindingMissing, 0), "")
	})

	t.Run("a damaged older snapshot", func(t *testing.T) {
		local, keys := vb46Older(t, ctx)
		ins46Flip(t, ctx, local, keys[1])
		ins46Delete(t, ctx, local, vb46D.key())
		for _, opts := range vb46Options {
			got := vb46Verify(ctx, vb46Over(local), opts)
			if !opts.All {
				vb46Want(t, vb46Name(opts), "section 5", got, current, nil, "")
				continue
			}
			for i, f := range got.found {
				if f.Kind != FindingSnapshot {
					continue
				}
				if f.Err == nil {
					t.Errorf("%s reported the damaged snapshot with a nil Err, want the reason (ADR 0046 section 7)", vb46Name(opts))
				}
				got.found[i].Err = nil // its text is not pinned
			}
			vb46Want(t, vb46Name(opts), "sections 4 and 7", got,
				VerifyResult{Epoch: 7, Snapshots: 2, Chunks: 4, Missing: 1, DamagedSnapshots: 1},
				append(oldD(FindingMissing, 5), Finding{Kind: FindingSnapshot, Epoch: 6, Key: keys[1]}), "")
		}
	})

	t.Run("an older snapshot is damaged when it is loaded again", func(t *testing.T) {
		local, keys := vb46Older(t, ctx)
		bad, err := local.Get(ctx, keys[1])
		if err != nil {
			t.Fatalf("setup: Get(%q): %v", keys[1], err)
		}
		bad = slices.Clone(bad)
		bad[len(bad)/2] ^= 1
		r := vb46Over(local)
		r.onGet = func(key string, nth int) ([]byte, bool, error) { return bad, key == keys[1] && nth == 2, nil }
		got := vb46Verify(ctx, r, VerifyOptions{All: true, Contents: true})
		if got.res != whole || got.res.Damaged() {
			t.Errorf("Verify gave %+v, want %+v and no damage counted (ADR 0046 section 4, Batches)", got.res, whole)
		}
		vb46WantFindings(t, "Verify", "section 4, Batches", got.found, nil)
		ins46WantWraps(t, "Verify", got.err, ErrNamespaceIntegrity)
	})

	t.Run("a namespace fault of an older snapshot", func(t *testing.T) {
		local := si38Local(t)
		vb46Store(t, ctx, local, vb46A, vb46B, vb46C, vb46D)
		ns := vb46OldNS()
		ns[1].Entries["lost"] = 77
		vb46Commit(t, ctx, local, 6, ns)
		vb46Commit(t, ctx, local, 7, vb46Base())
		vb46Want(t, "Verify", "section 4", vb46Verify(ctx, vb46Over(local), VerifyOptions{}), current, nil, "")
		vb46Want(t, "Verify with All", "section 4", vb46Verify(ctx, vb46Over(local), VerifyOptions{All: true}),
			VerifyResult{Epoch: 7, Snapshots: 2, Chunks: 4, Namespace: 1},
			[]Finding{{Kind: FindingNamespace, Epoch: 6,
				Err: errors.New(`directory inode 1 has the entry "lost", which names no inode`)}}, "")
	})
}

// TestVerifyFindsANamespaceFault pins check 3 of ADR 0046 section 4, with
// section 7's texts. Each fault gives exactly one finding.
func TestVerifyFindsANamespaceFault(t *testing.T) {
	ctx := t.Context()
	upper := strings.ToUpper(vb46D.hash)
	if upper == vb46D.hash {
		t.Fatal("setup: the hash of chunk D has no letter")
	}
	for _, tc := range []struct {
		name string
		mut  func(ns vb46NS)
		text string
	}{
		{"the root inode is a file", func(ns vb46NS) { ns[1] = vb46File(1, 0) }, "the root inode is not a directory"},
		{"an entry names no inode", func(ns vb46NS) { delete(ns, 2) },
			`directory inode 1 has the entry "a", which names no inode`},
		{"a directory has two names", func(ns vb46NS) { ns[1].Entries["x"] = 4 },
			"directory inode 4 has more than one name"},
		{"a directory has two names and the number 5", func(ns vb46NS) {
			ns[5] = vb46Dir(5, 4, nil)
			ns[6] = vb46File(6, 1, vb46C.ref())
			ns[1].Entries["c"] = 6
			ns[1].Entries["x"] = 5
		}, "directory inode 5 has more than one name"},
		{"the root directory has a name", func(ns vb46NS) { ns[4].Entries["up"] = 1 },
			"directory inode 1 has more than one name"},
		{"a chunk is not a hash", func(ns vb46NS) { ns[2] = vb46File(2, 1, vb46Ref{Hash: "xyz", Size: 4096}) },
			`inode 2 names a chunk "xyz", which is not a hash`},
		{"a chunk is a hash in capitals", func(ns vb46NS) { ns[2] = vb46File(2, 1, vb46Ref{Hash: upper, Size: 4096}) },
			`inode 2 names a chunk "` + upper + `", which is not a hash`},
		{"two inodes give a chunk different sizes", func(ns vb46NS) {
			ns[3] = vb46File(3, 1, vb46Ref{Hash: vb46A.hash, Size: 100})
		}, "chunk " + vb46A.hash + " has the size 100 in inode 3, and another size elsewhere"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := si38Local(t)
			vb46Store(t, ctx, local, vb46A, vb46B, vb46C)
			ns := vb46Base()
			tc.mut(ns)
			vb46Commit(t, ctx, local, 7, ns)
			for _, opts := range vb46Options {
				got := vb46Verify(ctx, vb46Over(local), opts)
				// Whether Chunks counts a name that is no hash is not said.
				want := VerifyResult{Epoch: 7, Snapshots: 1, Chunks: got.res.Chunks, Namespace: 1}
				vb46Want(t, vb46Name(opts), "sections 4 and 7", got, want,
					[]Finding{{Kind: FindingNamespace, Epoch: 7, Err: errors.New(tc.text)}}, "")
				if !got.res.Damaged() {
					t.Errorf("%s: Damaged() = false, want true (ADR 0046 section 7)", vb46Name(opts))
				}
			}

			// The search for a file's path ends also in such a namespace.
			ins46Delete(t, ctx, local, vb46C.key())
			got := vb46Verify(ctx, vb46Over(local), VerifyOptions{})
			if got.err != nil || got.res.Namespace != 1 || got.res.Missing != 1 {
				t.Errorf("Verify with a chunk deleted too gave %+v and %v, want Namespace 1, Missing 1 and nil (ADR 0046 "+
					"section 4)", got.res, got.err)
			}
		})
	}
}

// TestVerifyReturnsTheLoadErrorsOfInspect pins ADR 0046 sections 4, 5 and 7:
// what is wrong with the root pointer or the current snapshot is returned as
// Inspect returns it, with the zero result and no finding.
func TestVerifyReturnsTheLoadErrorsOfInspect(t *testing.T) {
	ctx := t.Context()
	// over makes a bucket, changes it, and makes readers of it with onGet.
	over := func(change func(t *testing.T, local *store.Local, key string),
		onGet func(key string) func(string, int) ([]byte, bool, error)) func(t *testing.T) func() *ins46Reader {
		return func(t *testing.T) func() *ins46Reader {
			local, key := vb46Bucket(t, ctx)
			if change != nil {
				change(t, local, key)
			}
			return func() *ins46Reader {
				r := &ins46Reader{inner: local}
				if onGet != nil {
					r.onGet = onGet(key)
				}
				return r
			}
		}
	}
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T) func() *ins46Reader
		wraps error // of the three sentinels
	}{
		{"an empty bucket", func(t *testing.T) func() *ins46Reader {
			local := si38Local(t)
			return func() *ins46Reader { return &ins46Reader{inner: local} }
		}, ErrNoFilesystem},
		{"a first run cut short", func(t *testing.T) func() *ins46Reader {
			local := si38Local(t)
			ins46PutSnap(t, ctx, local, 1)
			return func() *ins46Reader { return &ins46Reader{inner: local} }
		}, ErrNoFilesystem},
		{"a lost root pointer", over(func(t *testing.T, local *store.Local, _ string) {
			ins46Delete(t, ctx, local, rootKey)
		}, nil), ErrRootLost},
		{"a root pointer that is not JSON", over(func(t *testing.T, local *store.Local, _ string) {
			ins46Put(t, ctx, local, rootKey, []byte("not a root pointer"))
		}, nil), ErrNamespaceIntegrity},
		{"a root pointer of another fsid", over(func(t *testing.T, local *store.Local, key string) {
			rp := ins46Root(7, key)
			rp.FSID++
			si38PutRoot(t, ctx, local, rp)
		}, nil), ErrNamespaceIntegrity},
		{"a damaged current snapshot", over(func(t *testing.T, local *store.Local, key string) {
			ins46Flip(t, ctx, local, key)
		}, nil), ErrNamespaceIntegrity},
		{"a missing current snapshot", over(func(t *testing.T, local *store.Local, key string) {
			ins46Delete(t, ctx, local, key)
		}, nil), ErrNamespaceIntegrity},
		{"an unknown format", over(func(t *testing.T, local *store.Local, key string) {
			rp := ins46Root(7, key)
			rp.Version = 3
			si38PutRoot(t, ctx, local, rp)
		}, nil), nil},
		{"a root pointer that moves each time", over(nil, func(string) func(string, int) ([]byte, bool, error) {
			return func(key string, nth int) ([]byte, bool, error) {
				if key != rootKey {
					return nil, false, nil
				}
				epoch := uint64(100 + nth)
				b, err := json.Marshal(ins46Root(epoch, si38SnapKey(epoch, ins46Nonce, si38Sum([]byte("pruned")))))
				return b, true, err
			}
		}), nil},
		{"a failing Get of the root pointer", over(nil, func(string) func(string, int) ([]byte, bool, error) {
			return ins46FailGet(rootKey, ins46Err)
		}), nil},
		{"a failing Get of the current snapshot", over(nil, func(key string) func(string, int) ([]byte, bool, error) {
			return ins46FailGet(key, ins46Err)
		}), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := tc.setup(t)
			_, want := Inspect(ctx, reader())
			if want == nil {
				t.Fatal("setup: Inspect = nil, want an error")
			}
			for _, opts := range vb46Options {
				what := vb46Name(opts)
				got := vb46Verify(ctx, reader(), opts)
				vb46Want(t, what, "sections 4 and 7", got, VerifyResult{}, nil, want.Error())
				ins46WantWraps(t, what, got.err, tc.wraps)
				if errors.Is(want, ins46Err) && !errors.Is(got.err, ins46Err) {
					t.Errorf("%s = %v, want it to wrap the store's error (ADR 0046 section 7)", what, got.err)
				}
			}
		})
	}
}

// TestVerifyReturnsTheErrorOfReport pins ADR 0046 section 7: an error from
// report ends the run and is returned unchanged, and the finding is counted
// before report is called.
func TestVerifyReturnsTheErrorOfReport(t *testing.T) {
	ctx := t.Context()
	stop := errors.New("stop")
	for _, tc := range []struct {
		name    string
		setup   func(t *testing.T) *vb46Reader
		count   func(res VerifyResult) int
		damaged bool
	}{
		{"missing", func(t *testing.T) *vb46Reader {
			local, _ := vb46Bucket(t, ctx)
			ins46Delete(t, ctx, local, vb46A.key())
			return vb46Over(local)
		}, func(res VerifyResult) int { return res.Missing }, true},
		{"corrupt", func(t *testing.T) *vb46Reader {
			local, _ := vb46Bucket(t, ctx)
			ins46Flip(t, ctx, local, vb46A.key())
			return vb46Over(local)
		}, func(res VerifyResult) int { return res.Corrupt }, true},
		{"wrong-size", func(t *testing.T) *vb46Reader {
			local, _ := vb46Bucket(t, ctx)
			ins46Put(t, ctx, local, vb46A.key(), []byte("x"))
			return vb46Over(local)
		}, func(res VerifyResult) int { return res.WrongSize }, true},
		{"namespace", func(t *testing.T) *vb46Reader {
			local, _ := vb46Bucket(t, ctx)
			ns := vb46Base()
			delete(ns, 2)
			vb46Commit(t, ctx, local, 8, ns)
			return vb46Over(local)
		}, func(res VerifyResult) int { return res.Namespace }, true},
		{"snapshot", func(t *testing.T) *vb46Reader {
			local, keys := vb46Older(t, ctx)
			ins46Flip(t, ctx, local, keys[1])
			return vb46Over(local)
		}, func(res VerifyResult) int { return res.DamagedSnapshots }, true},
		{"unchecked", func(t *testing.T) *vb46Reader {
			local, _ := vb46Bucket(t, ctx)
			r := vb46Over(local)
			r.onGet = ins46FailGet(vb46A.key(), ins46Err)
			return r
		}, func(res VerifyResult) int { return res.Unchecked }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			res, err := Verify(ctx, tc.setup(t), VerifyOptions{All: true, Contents: true}, func(f Finding) error {
				calls++
				if string(f.Kind) != tc.name {
					t.Errorf("Verify reported the kind %q, want %q (ADR 0046 section 7)", f.Kind, tc.name)
				}
				return stop
			})
			if err != stop {
				t.Errorf("Verify = %v, want the error of report, unchanged (ADR 0046 section 7)", err)
			}
			if calls == 0 || tc.count(res) != 1 || res.Damaged() != tc.damaged {
				t.Errorf("Verify called report %d times and gave %+v, want a call, the finding counted once, and Damaged() %v "+
					"(ADR 0046 section 7)", calls, res, tc.damaged)
			}
		})
	}
}

// TestVerifyStopsAndLeavesNothingRunning pins ADR 0046 section 4,
// "Concurrency", and section 8: a cancelled context and an error from report
// end the run between batches, and no Get runs or starts after Verify has
// returned.
func TestVerifyStopsAndLeavesNothingRunning(t *testing.T) {
	// wantStill requires no Get to run or to start now.
	wantStill := func(t *testing.T, r *vb46Reader) {
		t.Helper()
		running, before := r.running.Load(), len(r.calls("get "))
		time.Sleep(50 * time.Millisecond)
		if after := len(r.calls("get ")); running != 0 || after != before {
			t.Errorf("after Verify returned, %d Gets ran and %d started, want none (ADR 0046 section 8)", running, after-before)
		}
	}
	// slow makes each Get of a chunk take some time, after it calls f.
	slow := func(f func()) func(string, int) ([]byte, bool, error) {
		return func(key string, _ int) ([]byte, bool, error) {
			if strings.HasPrefix(key, chunkPrefix) {
				f()
				time.Sleep(2 * time.Millisecond)
			}
			return nil, false, nil
		}
	}

	t.Run("a context that was cancelled before", func(t *testing.T) {
		local, _ := vb46Bucket(t, t.Context())
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		for _, opts := range vb46Options {
			r := vb46Over(local)
			got := vb46Verify(ctx, r, opts)
			if !errors.Is(got.err, context.Canceled) || got.res.Damaged() {
				t.Errorf("%s = %+v, %v, want the context's error and no damage (ADR 0046 section 4)", vb46Name(opts), got.res,
					got.err)
			}
			wantStill(t, r)
		}
	})
	t.Run("a context cancelled while chunks are fetched", func(t *testing.T) {
		local, _ := vb46Many(t, t.Context(), 200, true)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := vb46Over(local)
		r.onGet = slow(cancel)
		got := vb46Verify(ctx, r, VerifyOptions{Contents: true})
		if !errors.Is(got.err, context.Canceled) || got.res.Damaged() {
			t.Errorf("Verify = %+v, %v, want the context's error and no damage (ADR 0046 section 4)", got.res, got.err)
		}
		if n := len(r.calls("get " + chunkPrefix)); n >= 200 {
			t.Errorf("Verify made %d Gets of 200 chunks, want it to stop after a batch (ADR 0046 section 4)", n)
		}
		wantStill(t, r)
	})
	// The store of the case above ignores the context, so its Gets still give the
	// chunks. An S3 store gives the context's error instead. What a cancelled
	// batch showed says nothing about the bucket, so it is not reported. A
	// cancelled Get is also not followed by a second one.
	t.Run("a store that gives the context's error", func(t *testing.T) {
		local, _ := vb46Many(t, t.Context(), 200, true)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := vb46Over(local)
		r.onGet = func(key string, _ int) ([]byte, bool, error) {
			if !strings.HasPrefix(key, chunkPrefix) {
				return nil, false, nil
			}
			cancel() // the first call cancels, and the later ones do nothing
			return nil, true, ctx.Err()
		}
		got := vb46Verify(ctx, r, VerifyOptions{Contents: true})
		if !errors.Is(got.err, context.Canceled) {
			t.Errorf("Verify = %v, want it to wrap the context's error (ADR 0046 section 4)", got.err)
		}
		vb46WantFindings(t, "Verify", "section 4", got.found, nil)
		if got.res.Unchecked != 0 || got.res.Damaged() {
			t.Errorf("Verify gave %+v, want Unchecked 0 and no damage: a cancelled batch says nothing about the bucket (ADR "+
				"0046 section 4)", got.res)
		}
		gets := r.calls("get " + chunkPrefix)
		slices.Sort(gets)
		if n, distinct := len(gets), len(slices.Compact(gets)); n != distinct {
			t.Errorf("Verify made %d Gets of %d chunks, want no second Get after the context was cancelled (ADR 0046 section "+
				"4)", n, distinct)
		}
		wantStill(t, r)
	})
	t.Run("a context cancelled while chunks are listed", func(t *testing.T) {
		local, _ := vb46Bucket(t, t.Context())
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := vb46Over(local)
		r.onList = func(prefix string, infos []store.ObjectInfo) ([]store.ObjectInfo, error) {
			if prefix == chunkPrefix+"0" {
				cancel()
			}
			return infos, nil
		}
		got := vb46Verify(ctx, r, VerifyOptions{})
		if !errors.Is(got.err, context.Canceled) || got.res.Damaged() {
			t.Errorf("Verify = %+v, %v, want the context's error and no damage (ADR 0046 section 4)", got.res, got.err)
		}
		wantStill(t, r)
	})
	t.Run("an error from report", func(t *testing.T) {
		ctx := t.Context()
		local, _ := vb46Many(t, ctx, 200, false)
		r := vb46Over(local)
		r.onGet = slow(func() {})
		stop := errors.New("stop")
		res, err := Verify(ctx, r, VerifyOptions{Contents: true}, func(Finding) error { return stop })
		if err != stop || !res.Damaged() {
			t.Errorf("Verify = %+v, %v, want damage and the error of report (ADR 0046 section 7)", res, err)
		}
		if n := len(r.calls("get " + chunkPrefix)); n >= 200 {
			t.Errorf("Verify made %d Gets of 200 chunks, want it to stop after a batch (ADR 0046 section 4)", n)
		}
		wantStill(t, r)
	})
	t.Run("a whole run", func(t *testing.T) {
		ctx := t.Context()
		local, _ := vb46Many(t, ctx, 200, true)
		r := vb46Over(local)
		r.onGet = slow(func() {})
		vb46Want(t, "Verify with Contents", "section 4", vb46Verify(ctx, r, VerifyOptions{Contents: true}),
			VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 200}, nil, "")
		wantStill(t, r)
	})
}

// TestVerifyReportsProgress pins VerifyOptions.Progress (ADR 0046 sections 4 and
// 7): a call after each of the sixteen listing parts, and after each batch, with
// the last call at total of total.
func TestVerifyReportsProgress(t *testing.T) {
	ctx := t.Context()
	older, _ := vb46Older(t, ctx)
	many, _ := vb46Many(t, ctx, 200, true)
	damaged, _ := vb46Bucket(t, ctx)
	ins46Delete(t, ctx, damaged, vb46C.key())
	for _, tc := range []struct {
		name  string
		local *store.Local
		opts  VerifyOptions
		fetch int // the total of the fetches, or 0 if nothing is to fetch
	}{
		{"healthy", older, VerifyOptions{}, 0},
		{"healthy, All", older, VerifyOptions{All: true}, 0},
		{"a chunk deleted", damaged, VerifyOptions{}, 1},
		{"Contents", older, VerifyOptions{Contents: true}, 3},
		{"All and Contents", older, VerifyOptions{All: true, Contents: true}, 4},
		{"200 chunks, Contents", many, VerifyOptions{Contents: true}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type call struct{ done, total int }
			var list, fetch []call
			opts := tc.opts
			opts.Progress = func(step VerifyStep, done, total int) {
				switch step {
				case StepList:
					list = append(list, call{done, total})
				case StepFetch:
					fetch = append(fetch, call{done, total})
				default:
					t.Errorf("Progress was called with the step %q (ADR 0046 section 7)", step)
				}
			}
			if got := vb46Verify(ctx, vb46Over(tc.local), opts); got.err != nil {
				t.Errorf("Verify = %v, want nil: everything was checked (ADR 0046 section 7)", got.err)
			}
			var parts []call
			if !opts.Contents {
				for i := 1; i <= 16; i++ {
					parts = append(parts, call{i, 16})
				}
			}
			if !slices.Equal(list, parts) {
				t.Errorf("Progress of %q: got %v, want %v (ADR 0046 section 7)", StepList, list, parts)
			}
			for i, c := range fetch {
				if c.total != tc.fetch || c.done > c.total || (i > 0 && c.done < fetch[i-1].done) {
					t.Errorf("Progress of %q: call %d is %v, want a rising count of %d (ADR 0046 section 7): %v", StepFetch, i, c,
						tc.fetch, fetch)
				}
			}
			if len(fetch) == 0 {
				if tc.fetch != 0 {
					t.Errorf("Progress of %q was never called, want it to end at %d of %d (ADR 0046 section 7)", StepFetch,
						tc.fetch, tc.fetch)
				}
			} else if last := fetch[len(fetch)-1]; last.done != last.total {
				t.Errorf("Progress of %q ends at %d of %d, want total of total (ADR 0046 section 7)", StepFetch, last.done,
					last.total)
			}
			if tc.fetch == 200 && len(fetch) < 2 {
				t.Errorf("Progress of %q was called %d times for 200 chunks, want a call for each batch (ADR 0046 section 7)",
					StepFetch, len(fetch))
			}
		})
	}
}

// TestVerifyWritesNothing pins ADR 0046 sections 3 and 8: the bucket holds the
// same names and bytes before and after a run.
func TestVerifyWritesNothing(t *testing.T) {
	ctx := t.Context()
	healthy, _ := vb46Older(t, ctx)
	damaged, keys := vb46Older(t, ctx)
	ins46Delete(t, ctx, damaged, vb46A.key())
	ins46Flip(t, ctx, damaged, vb46C.key())
	ins46Flip(t, ctx, damaged, keys[0])
	for _, tc := range []struct {
		name  string
		local *store.Local
	}{
		{"empty", si38Local(t)},
		{"healthy", healthy},
		{"format 1", lf38Seed(t, ctx)},
		{"damaged", damaged},
	} {
		for _, opts := range vb46Options {
			before := si38Objects(t, ctx, tc.local)
			vb46Verify(ctx, vb46Over(tc.local), opts)
			if d := si38Diff(before, si38Objects(t, ctx, tc.local)); d != "" {
				t.Errorf("%s changed the %s bucket: %s; want nothing written (ADR 0046 sections 3 and 8)", vb46Name(opts),
					tc.name, d)
			}
		}
	}
}

// TestVerifyResultDamaged pins ADR 0046 section 7: Damaged says whether a
// finding other than unchecked was made.
func TestVerifyResultDamaged(t *testing.T) {
	for _, tc := range []struct {
		res  VerifyResult
		want bool
	}{
		{VerifyResult{}, false},
		{VerifyResult{Epoch: 7, Snapshots: 3, Chunks: 4}, false},
		{VerifyResult{Unchecked: 1}, false},
		{VerifyResult{Missing: 1}, true},
		{VerifyResult{WrongSize: 1}, true},
		{VerifyResult{Corrupt: 1}, true},
		{VerifyResult{Namespace: 1}, true},
		{VerifyResult{DamagedSnapshots: 1}, true},
		{VerifyResult{Missing: 1, Unchecked: 1}, true},
	} {
		if got := tc.res.Damaged(); got != tc.want {
			t.Errorf("%+v.Damaged() = %v, want %v (ADR 0046 section 7)", tc.res, got, tc.want)
		}
	}
}
