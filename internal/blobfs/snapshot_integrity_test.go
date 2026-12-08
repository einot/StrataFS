package blobfs

// Clean-room tests for #31, "a snapshot is loaded without any check of its
// bytes", written without reading the implementation, from ADR 0038
// (docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md)
// sections 1, 3, 6 and 12, and the facts of ADR 0022 section 3 (classifyRoot).
//
// ADR 0038's rule: a format-2 snapshot key ends in the SHA-256 of the stored
// gzip bytes, and a mount hashes the snapshot it loads, refuses one that does
// not match its key, and cross-checks the root pointer's version, epoch and
// fsid against the key and the snapshot, refusing any disagreement with an
// error that wraps ErrNamespaceIntegrity and writing nothing.
//
// Covered, with ADR 0038 section 12's names:
//   - the parseSnapshotKey table, TestParseSnapshotKeyTable;
//   - V1, TestASnapshotKeyNamesTheDigestOfItsBytes;
//   - V2, TestADamagedNamespaceIsRefusedAndNothingIsWritten;
//   - V5, TestClassifyRootReadsFormatVersionOne.
//
// V3 and V4 are in internal/blobfs/legacy_format_test.go and V6 in
// internal/blobfs/create_verifier_format_test.go; the helpers here (si38*)
// serve all three files.
//
// Every bucket is a *store.Local under the test's t.TempDir(). Every mount has
// SnapshotRetention -1 and MaxDirtyBytes -1, so no prune pass and no drain
// runs, and no test calls Run. A format is asserted on the raw object, gunzipped
// and decoded into map[string]any with json.Number, so that no assertion rests
// on a Go struct field of the snapshot. An *FS that New returned where it
// should have refused is never used.

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"strata/internal/store"
)

// si38Integrity is ErrNamespaceIntegrity's text (ADR 0038 section 3).
const si38Integrity = "blobfs: the namespace failed its integrity check"

// si38WarnMsg is the message of the record a format-1 load logs at Warn (ADR
// 0038 section 4).
const si38WarnMsg = "root pointer is format version 1: its snapshot carries no digest and was loaded unverified"

// The two values of that record's upgrade attribute (ADR 0038 section 4).
const (
	si38UpgradeRW = "the next commit writes format version 2"
	si38UpgradeRO = "none: a read-only mount writes nothing"
)

// si38VersionErr is the version error for a root pointer of version 3 (ADR
// 0038 section 3, step 3). It does not wrap ErrNamespaceIntegrity.
const si38VersionErr = "bucket holds format version 3; this build reads versions 1 and 2, and writes 2"

// si38Local makes a fresh local bucket under the test's temporary directory.
func si38Local(t *testing.T) *store.Local {
	t.Helper()
	local, err := store.NewLocal(filepath.Join(t.TempDir(), "bucket"))
	if err != nil {
		t.Fatalf("setup: store.NewLocal: %v", err)
	}
	return local
}

// si38Config is every mount's Config here: chunk size 4096, the root directory
// owned by 501:20, no pruning, no wait on the write budget, and log, or a
// discarding logger if log is nil.
func si38Config(st store.Store, log *slog.Logger, readOnly bool) Config {
	if log == nil {
		log = quietLog()
	}
	return Config{
		Store:             st,
		ChunkSize:         4096,
		OwnerUID:          501,
		OwnerGID:          20,
		ReadOnly:          readOnly,
		SnapshotRetention: -1,
		MaxDirtyBytes:     -1,
		Log:               log,
	}
}

// si38Gzip gzips b with compress/gzip at the default level.
func si38Gzip(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		t.Fatalf("setup: gzip: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("setup: gzip: %v", err)
	}
	return buf.Bytes()
}

// si38Gunzip gunzips b.
func si38Gunzip(b []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zr)
}

// si38Sum is the lowercase hexadecimal SHA-256 of b.
func si38Sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// si38JSON decodes b as a JSON object, numbers as json.Number.
func si38JSON(b []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

// si38Num returns m[k] as the text of a JSON number, and whether it is one.
func si38Num(m map[string]any, k string) (string, bool) {
	n, ok := m[k].(json.Number)
	return string(n), ok
}

// si38Obj returns m[k] as a JSON object, and whether it is one.
func si38Obj(m map[string]any, k string) (map[string]any, bool) {
	o, ok := m[k].(map[string]any)
	return o, ok
}

// si38SnapKey is the format-2 snapshot key for epoch, nonce and digest (ADR
// 0038 section 1).
func si38SnapKey(epoch uint64, nonce, digest string) string {
	return fmt.Sprintf("%s%020d-%s-%s.json.gz", snapshotPrefix, epoch, nonce, digest)
}

// si38Objects returns every object in the bucket, by key.
func si38Objects(t *testing.T, ctx context.Context, local *store.Local) map[string][]byte {
	t.Helper()
	infos, err := local.List(ctx, "", "", 0)
	if err != nil {
		t.Fatalf("List of the whole bucket: %v", err)
	}
	out := make(map[string][]byte, len(infos))
	for _, info := range infos {
		b, err := local.Get(ctx, info.Key)
		if err != nil {
			t.Fatalf("Get(%q): %v", info.Key, err)
		}
		out[info.Key] = b
	}
	return out
}

// si38Diff describes how after differs from before, or returns "".
func si38Diff(before, after map[string][]byte) string {
	var d []string
	for k, b := range before {
		a, ok := after[k]
		switch {
		case !ok:
			d = append(d, fmt.Sprintf("%q was removed", k))
		case !bytes.Equal(a, b):
			d = append(d, fmt.Sprintf("%q changed", k))
		}
	}
	for k := range after {
		if _, ok := before[k]; !ok {
			d = append(d, fmt.Sprintf("%q was added", k))
		}
	}
	sort.Strings(d)
	return strings.Join(d, "; ")
}

// si38Copy makes a fresh local bucket holding objs.
func si38Copy(t *testing.T, ctx context.Context, objs map[string][]byte) *store.Local {
	t.Helper()
	local := si38Local(t)
	for k, b := range objs {
		if err := local.Put(ctx, k, b); err != nil {
			t.Fatalf("setup: Put(%q) on the copy: %v", k, err)
		}
	}
	return local
}

// si38ReadRoot reads the root pointer and decodes it as rootPointer.
func si38ReadRoot(t *testing.T, ctx context.Context, local *store.Local) ([]byte, rootPointer) {
	t.Helper()
	raw, err := local.Get(ctx, rootKey)
	if err != nil {
		t.Fatalf("Get(%q): %v", rootKey, err)
	}
	var rp rootPointer
	if err := json.Unmarshal(raw, &rp); err != nil {
		t.Fatalf("the root pointer %q does not decode as rootPointer: %v", raw, err)
	}
	return raw, rp
}

// si38PutRoot marshals rp and puts it at rootKey.
func si38PutRoot(t *testing.T, ctx context.Context, local *store.Local, rp rootPointer) {
	t.Helper()
	raw, err := json.Marshal(rp)
	if err != nil {
		t.Fatalf("setup: marshalling a root pointer: %v", err)
	}
	if err := local.Put(ctx, rootKey, raw); err != nil {
		t.Fatalf("setup: Put(%q): %v", rootKey, err)
	}
}

// si38SnapJSON reads the object at key, gunzips it and decodes it.
func si38SnapJSON(t *testing.T, ctx context.Context, local *store.Local, key string) ([]byte, map[string]any) {
	t.Helper()
	stored, err := local.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get(%q), the snapshot the root pointer names: %v", key, err)
	}
	plain, err := si38Gunzip(stored)
	if err != nil {
		t.Fatalf("the snapshot %q does not gunzip: %v", key, err)
	}
	m, err := si38JSON(plain)
	if err != nil {
		t.Fatalf("the snapshot %q does not decode as a JSON object: %v", key, err)
	}
	return stored, m
}

// si38Reencode decodes the gzipped snapshot stored, applies mut to its JSON
// object, and returns the re-marshalled object gzipped.
func si38Reencode(t *testing.T, stored []byte, mut func(m map[string]any)) []byte {
	t.Helper()
	plain, err := si38Gunzip(stored)
	if err != nil {
		t.Fatalf("setup: gunzip: %v", err)
	}
	m, err := si38JSON(plain)
	if err != nil {
		t.Fatalf("setup: decoding a snapshot: %v", err)
	}
	mut(m)
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("setup: marshalling a snapshot: %v", err)
	}
	return si38Gzip(t, out)
}

// si38Rec is one captured record: its level, message and the record's own
// attributes, in order. Attributes preset with WithAttrs are not kept.
type si38Rec struct {
	level slog.Level
	msg   string
	attrs []slog.Attr
}

// si38Capture collects the records a mount logs (btCapture in
// internal/blobfs/budget_test.go; rk5Capture in
// internal/blobfs/root_knowledge_test.go).
type si38Capture struct {
	mu   sync.Mutex
	recs []si38Rec
}

func (c *si38Capture) logger() *slog.Logger { return slog.New(&si38Handler{c: c}) }

func (c *si38Capture) records() []si38Rec {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]si38Rec(nil), c.recs...)
}

// si38Handler is the slog.Handler behind si38Capture. An attribute under a
// group is keyed "group.key".
type si38Handler struct {
	c      *si38Capture
	prefix string
}

func (h *si38Handler) Enabled(context.Context, slog.Level) bool { return true }

func (h *si38Handler) Handle(_ context.Context, r slog.Record) error {
	rec := si38Rec{level: r.Level, msg: r.Message}
	r.Attrs(func(a slog.Attr) bool {
		rec.attrs = append(rec.attrs, slog.Attr{Key: h.prefix + a.Key, Value: a.Value.Resolve()})
		return true
	})
	h.c.mu.Lock()
	h.c.recs = append(h.c.recs, rec)
	h.c.mu.Unlock()
	return nil
}

func (h *si38Handler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *si38Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &si38Handler{c: h.c, prefix: h.prefix + name + "."}
}

// si38Warns returns the captured records whose message is si38WarnMsg, at any
// level.
func si38Warns(c *si38Capture) []si38Rec {
	var out []si38Rec
	for _, r := range c.records() {
		if r.msg == si38WarnMsg {
			out = append(out, r)
		}
	}
	return out
}

// si38CheckWarn requires c to hold exactly one record whose message is
// si38WarnMsg, at slog.LevelWarn, whose own attributes are exactly snapshot,
// the string key; epoch, the uint64 epoch; and upgrade, the string upgrade, in
// that order (ADR 0038 section 4).
func si38CheckWarn(t *testing.T, c *si38Capture, key string, epoch uint64, upgrade, where string) {
	t.Helper()
	hits := si38Warns(c)
	if len(hits) != 1 {
		t.Errorf("the mount logged %d records whose message is %q, want exactly one per New of a format-1 bucket "+
			"(ADR 0038 section 4; %s). Every record: %v", len(hits), si38WarnMsg, where, c.records())
		return
	}
	r := hits[0]
	if r.level != slog.LevelWarn {
		t.Errorf("the record %q is at %v, want %v (ADR 0038 section 4; %s)", si38WarnMsg, r.level, slog.LevelWarn,
			where)
	}
	var keys []string
	for _, a := range r.attrs {
		keys = append(keys, a.Key)
	}
	if len(r.attrs) != 3 || keys[0] != "snapshot" || keys[1] != "epoch" || keys[2] != "upgrade" {
		t.Errorf("the record %q has the attributes %v, want exactly snapshot, epoch and upgrade, in that order (ADR "+
			"0038 section 4; %s)", si38WarnMsg, r.attrs, where)
		return
	}
	if v := r.attrs[0].Value; v.Kind() != slog.KindString || v.String() != key {
		t.Errorf("the record's snapshot attribute = %v (kind %v), want the string %q (ADR 0038 section 4; %s)", v,
			v.Kind(), key, where)
	}
	if v := r.attrs[1].Value; v.Kind() != slog.KindUint64 || v.Uint64() != epoch {
		t.Errorf("the record's epoch attribute = %v (kind %v), want the uint64 %d (ADR 0038 section 4; %s)", v,
			v.Kind(), epoch, where)
	}
	if v := r.attrs[2].Value; v.Kind() != slog.KindString || v.String() != upgrade {
		t.Errorf("the record's upgrade attribute = %v (kind %v), want the string %q (ADR 0038 section 4; %s)", v,
			v.Kind(), upgrade, where)
	}
}

// si38CheckNoWarn requires c to hold no record whose message is si38WarnMsg.
func si38CheckNoWarn(t *testing.T, c *si38Capture, where string) {
	t.Helper()
	if hits := si38Warns(c); len(hits) != 0 {
		t.Errorf("the mount logged %v, want no record whose message is %q: the root pointer is format version 2 "+
			"(ADR 0038 sections 3 and 4; %s)", hits, si38WarnMsg, where)
	}
}

// The messages of the two records a load that succeeds may log, and a refused
// load must not (ADR 0038 section 3).
const (
	si38MountedMsg = "mounted existing filesystem"
	si38AdoptMsg   = "adopting chunk size from existing filesystem"
)

// si38RefusalChunk is the chunk size every refused mount asks for. It differs
// from si38Config's 4096, with which every bucket here is made, so that a load
// that wrongly ran on past its refusal would reach the chunk-size adoption and
// log si38AdoptMsg.
const si38RefusalChunk = 8192

// si38WantRefused runs New on st, which reads and writes local, writable or
// read-only, with chunk size si38RefusalChunk and a capturing logger, and
// requires it to fail with exactly want, to wrap ErrNamespaceIntegrity exactly
// when integrity is set, to log no record whose message is si38MountedMsg or
// si38AdoptMsg, and to leave every object in local, key and bytes, as it was.
func si38WantRefused(t *testing.T, ctx context.Context, st store.Store, local *store.Local, readOnly bool,
	want string, integrity bool, where string) {
	t.Helper()
	before := si38Objects(t, ctx, local)
	logs := &si38Capture{}
	cfg := si38Config(st, logs.logger(), readOnly)
	if cfg.ChunkSize == si38RefusalChunk {
		t.Fatalf("setup: si38RefusalChunk %d equals si38Config's chunk size, want them to differ", si38RefusalChunk)
	}
	cfg.ChunkSize = si38RefusalChunk
	_, err := New(ctx, cfg)
	for _, r := range logs.records() {
		if r.msg == si38MountedMsg || r.msg == si38AdoptMsg {
			t.Errorf("New (read-only %v), refusing the bucket, logged %q (attributes %v), want no such record: a "+
				"refused load logs neither %q nor %q (ADR 0038 section 3; %s)", readOnly, r.msg, r.attrs,
				si38MountedMsg, si38AdoptMsg, where)
		}
	}
	switch {
	case err == nil:
		t.Errorf("New (read-only %v) = success, want the error %q (%s)", readOnly, want, where)
	case err.Error() != want:
		t.Errorf("New (read-only %v) = %q, want %q (%s)", readOnly, err.Error(), want, where)
	}
	if got := errors.Is(err, ErrNamespaceIntegrity); got != integrity {
		t.Errorf("New (read-only %v) = %v: errors.Is(err, ErrNamespaceIntegrity) = %v, want %v (ADR 0038 section "+
			"3, the errors; %s)", readOnly, err, got, integrity, where)
	}
	if d := si38Diff(before, si38Objects(t, ctx, local)); d != "" {
		t.Errorf("New (read-only %v), refusing the bucket, changed it: %s; want nothing written (ADR 0038 section "+
			"3; %s)", readOnly, d, where)
	}
}

// TestParseSnapshotKeyTable is ADR 0038 section 12's parseSnapshotKey table:
// a format-2 key gives its epoch, its digest and true, and any other string
// gives 0, "" and false.
func TestParseSnapshotKeyTable(t *testing.T) {
	const where = "ADR 0038 sections 1 and 12, the parseSnapshotKey table"
	const D = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	key := func(prefix, epoch, nonce, digest, suffix string) string {
		return prefix + epoch + "-" + nonce + "-" + digest + suffix
	}
	const (
		pre   = "snapshots/"
		e7    = "00000000000000000007"
		nonce = "0123456789ab"
		suf   = ".json.gz"
	)
	first := key(pre, e7, nonce, D, suf)
	cases := []struct {
		name   string
		key    string
		epoch  uint64
		digest string
		ok     bool
	}{
		{"epoch 7", first, 7, D, true},
		{"epoch 0, nonce 000000000000", key(pre, "00000000000000000000", "000000000000", D, suf), 0, D, true},
		{"epoch 2^64-1", key(pre, "18446744073709551615", nonce, D, suf), 18446744073709551615, D, true},
		{"epoch 2^64", key(pre, "18446744073709551616", nonce, D, suf), 0, "", false},
		{"format 1", "snapshots/00000000000000000007-0123456789ab.json.gz", 0, "", false},
		{"D in upper case", key(pre, e7, nonce, strings.ToUpper(D), suf), 0, "", false},
		{"D with its last digit removed", key(pre, e7, nonce, D[:len(D)-1], suf), 0, "", false},
		{"D with one digit appended", key(pre, e7, nonce, D+"0", suf), 0, "", false},
		{"nonce 0123456789AB", key(pre, e7, "0123456789AB", D, suf), 0, "", false},
		{"nonce 0123456789a", key(pre, e7, "0123456789a", D, suf), 0, "", false},
		{"epoch of nineteen digits", key(pre, "0000000000000000007", nonce, D, suf), 0, "", false},
		{"epoch +0000000000000000007", key(pre, "+0000000000000000007", nonce, D, suf), 0, "", false},
		{"prefix snapshot/", key("snapshot/", e7, nonce, D, suf), 0, "", false},
		{"suffix .json", key(pre, e7, nonce, D, ".json"), 0, "", false},
		{"x appended", first + "x", 0, "", false},
		{"x prepended", "x" + first, 0, "", false},
		{"empty", "", 0, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			epoch, digest, ok := parseSnapshotKey(tc.key)
			if epoch != tc.epoch || digest != tc.digest || ok != tc.ok {
				t.Errorf("parseSnapshotKey(%q) = (%d, %q, %v), want (%d, %q, %v) (%s)", tc.key, epoch, digest, ok,
					tc.epoch, tc.digest, tc.ok, where)
			}
		})
	}
}

// TestASnapshotKeyNamesTheDigestOfItsBytes is V1 of ADR 0038 section 12
// (sections 1, 3 and 5): New over an empty bucket, a file created, Sync. The
// root pointer is version 2; its key parses, with the root pointer's epoch;
// the object at the key hashes to the key's digest and gunzips to JSON with
// "version" 2, the same "epoch" and "fsid" equal to the root pointer's. A
// second New succeeds, finds the file, logs no format-1 warning, and its Sync
// with no change leaves every object as it was.
func TestASnapshotKeyNamesTheDigestOfItsBytes(t *testing.T) {
	const where = "ADR 0038 section 12, V1"
	ctx := t.Context()
	local := si38Local(t)
	fs, err := New(ctx, si38Config(local, nil, false))
	if err != nil {
		t.Fatalf("New over an empty bucket = %v, want success (%s)", err, where)
	}
	mustCreate(t, fs, fs.Root(), "v1.txt")
	if err := fs.Sync(ctx); err != nil {
		t.Fatalf("Sync after a Create = %v, want nil (%s)", err, where)
	}

	_, rp := si38ReadRoot(t, ctx, local)
	if rp.Version != 2 {
		t.Errorf("the root pointer's version = %d, want 2 (ADR 0038 sections 1 and 5; %s)", rp.Version, where)
	}
	epoch, digest, ok := parseSnapshotKey(rp.Snapshot)
	if !ok {
		t.Fatalf("parseSnapshotKey(%q), the root pointer's snapshot, = not ok, want a format-2 key (ADR 0038 "+
			"section 1; %s)", rp.Snapshot, where)
	}
	if epoch != rp.Epoch {
		t.Errorf("the key %q carries epoch %d, want the root pointer's %d (ADR 0038 section 1; %s)", rp.Snapshot,
			epoch, rp.Epoch, where)
	}
	stored, m := si38SnapJSON(t, ctx, local, rp.Snapshot)
	if got := si38Sum(stored); got != digest {
		t.Errorf("the object at %q hashes to %s, want the key's digest %s (ADR 0038 section 1; %s)", rp.Snapshot, got,
			digest, where)
	}
	if v, ok := si38Num(m, "version"); !ok || v != "2" {
		t.Errorf("the snapshot's \"version\" = %v, want 2 (ADR 0038 section 1; %s)", m["version"], where)
	}
	if v, ok := si38Num(m, "epoch"); !ok || v != strconv.FormatUint(rp.Epoch, 10) {
		t.Errorf("the snapshot's \"epoch\" = %v, want %d, the root pointer's (ADR 0038 section 1; %s)", m["epoch"],
			rp.Epoch, where)
	}
	if v, ok := si38Num(m, "fsid"); !ok || v != strconv.FormatUint(rp.FSID, 10) {
		t.Errorf("the snapshot's \"fsid\" = %v, want %d, the root pointer's (ADR 0038 section 1; %s)", m["fsid"],
			rp.FSID, where)
	}

	logs := &si38Capture{}
	fs2, err := New(ctx, si38Config(local, logs.logger(), false))
	if err != nil {
		t.Fatalf("the second New over the bucket = %v, want success (ADR 0038 section 3; %s)", err, where)
	}
	if _, _, err := fs2.Lookup(ctx, testCaller, fs2.Root(), "v1.txt"); err != nil {
		t.Errorf("Lookup of %q on the second mount = %v, want success (%s)", "v1.txt", err, where)
	}
	si38CheckNoWarn(t, logs, where)

	before := si38Objects(t, ctx, local)
	if err := fs2.Sync(ctx); err != nil {
		t.Errorf("Sync with no change on the second mount = %v, want nil (%s)", err, where)
	}
	if d := si38Diff(before, si38Objects(t, ctx, local)); d != "" {
		t.Errorf("Sync with no change on the second mount changed the bucket: %s; want nothing written: a format-2 "+
			"load marks nothing dirty (ADR 0038 section 3, step 10; %s)", d, where)
	}
}

// TestADamagedNamespaceIsRefusedAndNothingIsWritten is V2 of ADR 0038 section
// 12 (sections 2 and 3): over a bucket with one committed file, each of nine
// kinds of damage makes New, writable and read-only, return exactly the error
// section 3 gives, wrapping ErrNamespaceIntegrity for the first eight and not
// for the ninth, log neither "mounted existing filesystem" nor "adopting chunk
// size from existing filesystem", and write nothing. Cases 3b and 4b are 3 and
// 4 with no object under the key the root pointer names, so that they pass
// only if the key's shape is checked before the snapshot's Get (sections 3,
// step 5, and 4).
func TestADamagedNamespaceIsRefusedAndNothingIsWritten(t *testing.T) {
	ctx := t.Context()
	base := si38Local(t)
	fs, err := New(ctx, si38Config(base, nil, false))
	if err != nil {
		t.Fatalf("setup: New over an empty bucket = %v, want success", err)
	}
	mustCreate(t, fs, fs.Root(), "f.txt")
	if err := fs.Sync(ctx); err != nil {
		t.Fatalf("setup: Sync after a Create = %v, want nil", err)
	}
	objs := si38Objects(t, ctx, base)
	_, rp := si38ReadRoot(t, ctx, base)
	K, E, F := rp.Snapshot, rp.Epoch, rp.FSID
	keyEpoch, D, ok := parseSnapshotKey(K)
	if !ok || keyEpoch != E {
		t.Fatalf("setup: parseSnapshotKey(%q) = (%d, %q, %v), want (%d, the digest, true) (ADR 0038 section 1)", K,
			keyEpoch, D, ok, E)
	}
	name := strings.TrimPrefix(K, snapshotPrefix)
	nonce := name[21:33]
	stored := objs[K]
	if stored == nil {
		t.Fatalf("setup: the bucket holds no object at %q", K)
	}
	integ := func(s string) string { return s + ": " + si38Integrity }
	e1 := func(b []byte) string {
		return integ(fmt.Sprintf("snapshot %s failed verification: the bucket returned %d bytes hashing to %s, and "+
			"its key names %s", K, len(b), si38Sum(b), D))
	}
	put := func(t *testing.T, local *store.Local, key string, b []byte) {
		t.Helper()
		if err := local.Put(ctx, key, b); err != nil {
			t.Fatalf("setup: Put(%q): %v", key, err)
		}
	}

	cases := []struct {
		name      string
		damage    func(t *testing.T, local *store.Local) string
		integrity bool
	}{
		{"1 every bit of the snapshot flipped, E1", func(t *testing.T, local *store.Local) string {
			b := append([]byte(nil), stored...)
			for i := range b {
				b[i] = ^b[i]
			}
			put(t, local, K, b)
			return e1(b)
		}, true},
		{"2 the snapshot cut to its first half, E1", func(t *testing.T, local *store.Local) string {
			b := append([]byte(nil), stored[:len(stored)/2]...)
			put(t, local, K, b)
			return e1(b)
		}, true},
		{"3 a format-1 key in a format-2 root pointer, E2", func(t *testing.T, local *store.Local) string {
			f1 := snapshotPrefix + name[:33] + ".json.gz"
			put(t, local, f1, stored)
			r := rp
			r.Snapshot = f1
			si38PutRoot(t, ctx, local, r)
			return integ(fmt.Sprintf("root pointer of format version 2 names snapshot %q, which carries no digest", f1))
		}, true},
		// 3b: the key's shape is checked before the snapshot's Get (ADR 0038
		// section 3, steps 5 and 6), so a format-1 key naming no object is
		// still E2, not a failed read.
		{"3b a format-1 key with no object in a format-2 root pointer, E2", func(t *testing.T, local *store.Local) string {
			f1 := snapshotPrefix + name[:33] + ".json.gz"
			r := rp
			r.Snapshot = f1
			si38PutRoot(t, ctx, local, r)
			return integ(fmt.Sprintf("root pointer of format version 2 names snapshot %q, which carries no digest", f1))
		}, true},
		{"4 version 1 naming a format-2 key, E3", func(t *testing.T, local *store.Local) string {
			r := rp
			r.Version = 1
			si38PutRoot(t, ctx, local, r)
			return integ(fmt.Sprintf("root pointer of format version 1 names snapshot %q, which has format 2's shape", K))
		}, true},
		// 4b: a format-1 load checks the key's shape before the Get (ADR 0038
		// section 4), so a format-2 key naming no object is still E3, not a
		// failed read.
		{"4b version 1 naming a format-2 key with no object, E3", func(t *testing.T, local *store.Local) string {
			r := rp
			r.Version = 1
			si38PutRoot(t, ctx, local, r)
			if err := local.Delete(ctx, K); err != nil {
				t.Fatalf("setup: Delete(%q): %v", K, err)
			}
			return integ(fmt.Sprintf("root pointer of format version 1 names snapshot %q, which has format 2's shape", K))
		}, true},
		{"5 the root pointer's epoch one higher, E5", func(t *testing.T, local *store.Local) string {
			r := rp
			r.Epoch = E + 1
			si38PutRoot(t, ctx, local, r)
			return integ(fmt.Sprintf("snapshot %s does not match the root pointer: epoch %d in the root pointer, %d in "+
				"the key, %d in the snapshot", K, E+1, E, E))
		}, true},
		{"6 the root pointer's fsid one higher, E6", func(t *testing.T, local *store.Local) string {
			r := rp
			r.FSID = F + 1
			si38PutRoot(t, ctx, local, r)
			return integ(fmt.Sprintf("snapshot %s does not match the root pointer: fsid %d in the root pointer, %d in "+
				"the snapshot", K, F+1, F))
		}, true},
		{"7 a snapshot of version 1 under its own format-2 key, E4", func(t *testing.T, local *store.Local) string {
			b := si38Reencode(t, stored, func(m map[string]any) { m["version"] = json.Number("1") })
			k2 := si38SnapKey(E, nonce, si38Sum(b))
			put(t, local, k2, b)
			r := rp
			r.Snapshot = k2
			si38PutRoot(t, ctx, local, r)
			return integ(fmt.Sprintf("snapshot %s holds format version 1, but the root pointer naming it is format "+
				"version 2", k2))
		}, true},
		{"8 a snapshot of epoch E+5 under its own key at epoch E, E5", func(t *testing.T, local *store.Local) string {
			b := si38Reencode(t, stored, func(m map[string]any) {
				m["epoch"] = json.Number(strconv.FormatUint(E+5, 10))
			})
			k2 := si38SnapKey(E, nonce, si38Sum(b))
			put(t, local, k2, b)
			r := rp
			r.Snapshot = k2
			si38PutRoot(t, ctx, local, r)
			return integ(fmt.Sprintf("snapshot %s does not match the root pointer: epoch %d in the root pointer, %d in "+
				"the key, %d in the snapshot", k2, E, E, E+5))
		}, true},
		{"9 version 3, the version error", func(t *testing.T, local *store.Local) string {
			r := rp
			r.Version = 3
			si38PutRoot(t, ctx, local, r)
			return si38VersionErr
		}, false},
	}
	for _, tc := range cases {
		for _, ro := range []bool{false, true} {
			mode := "writable"
			if ro {
				mode = "read-only"
			}
			t.Run(tc.name+", "+mode, func(t *testing.T) {
				where := "ADR 0038 section 12, V2, case " + tc.name + ", " + mode
				local := si38Copy(t, ctx, objs)
				want := tc.damage(t, local)
				si38WantRefused(t, ctx, local, local, ro, want, tc.integrity, where)
			})
		}
	}
}

// TestClassifyRootReadsFormatVersionOne is V5 of ADR 0038 section 12 (section
// 6): classifyRoot takes a root pointer of version 1 as one this build
// understands, and one of version 3 as one it does not.
func TestClassifyRootReadsFormatVersionOne(t *testing.T) {
	const where = "ADR 0038 section 6; section 12, V5"
	const (
		rootSnap = snapshotPrefix + "00000000000000000003-aaaaaaaaaaaa.json.gz"
		doubt    = snapshotPrefix + "00000000000000000004-bbbbbbbbbbbb.json.gz"
		third    = snapshotPrefix + "00000000000000000004-cccccccccccc.json.gz"
	)
	body := func(version int, key string, epoch uint64) []byte {
		b, err := json.Marshal(rootPointer{Version: version, Epoch: epoch, Snapshot: key, FSID: 12345,
			WrittenNS: 1700000000000000000, Writer: "legacy-host/1"})
		if err != nil {
			t.Fatalf("setup: marshalling a root pointer: %v", err)
		}
		return b
	}
	cases := []struct {
		name string
		raw  []byte
		want probeVerdict
	}{
		{"version 1 naming the attempt", body(1, doubt, 4), probeOurs},
		{"version 1 naming rootSnapshot", body(1, rootSnap, 3), probeUnchanged},
		{"version 1 naming a third key", body(1, third, 4), probeTheirs},
		{"version 3 naming the attempt", body(3, doubt, 4), probeFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, _ := classifyRoot(tc.raw, "e", nil, rootSnap, doubt)
			if v != tc.want {
				t.Errorf("classifyRoot(%s, %q, nil, %q, %q) = %v, want %v (%s)", tc.raw, "e", rootSnap, doubt, v,
					tc.want, where)
			}
		})
	}
}
