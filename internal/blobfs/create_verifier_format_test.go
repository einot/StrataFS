package blobfs

// Clean-room tests for the inode's create verifier field, "cv", which ADR
// 0038 defines for #7 so that #7 adds no format version, written without
// reading the implementation, from ADR 0038
// (docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md)
// sections 1, 3 (step 8), 9, 12 (V6) and 13 (the format-2 fixture).
//
// ADR 0038 section 9's rule: "cv" is exactly sixteen lowercase hexadecimal
// digits, present only on a regular file, and is carried through a load and a
// commit unchanged; decodeSnapshot refuses a value of any other shape, and any
// "cv" on an inode that is not a regular file, through step 8's
// "decode snapshot <key>: %w", wrapping nothing.
//
// Covered: V6 of ADR 0038 section 12, TestACreateVerifierIsCarriedThroughACommit
// and TestAMalformedCreateVerifierIsRefused.
//
// The fixture, cv38Seed, is section 13's format-2 fixture: the format-1
// snapshot body of internal/blobfs/legacy_format_test.go (lf38Snap) with
// "version" 2 and "fsid" 12345, and "cv" set where a test says, gzipped, under
// the format-2 key at epoch 3 with the nonce 0123456789ab and the SHA-256 of
// the gzipped bytes, and a root pointer of version 2 naming it, written by
// fixture/1. The helpers si38* are in
// internal/blobfs/snapshot_integrity_test.go.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"strata/internal/store"
	"strata/internal/vfs"
)

// cv38Seed makes a fresh local bucket holding the format-2 fixture with the
// "cv" values cv, by inode number, and returns it and the snapshot key.
func cv38Seed(t *testing.T, ctx context.Context, cv map[string]string) (*store.Local, string) {
	t.Helper()
	m, err := si38JSON([]byte(lf38Snap))
	if err != nil {
		t.Fatalf("setup: decoding the fixture's snapshot body: %v", err)
	}
	m["version"] = json.Number("2")
	m["fsid"] = json.Number("12345")
	inodes, ok := si38Obj(m, "inodes")
	if !ok {
		t.Fatalf("setup: the fixture's snapshot body has no inodes object")
	}
	for id, v := range cv {
		ino, ok := si38Obj(inodes, id)
		if !ok {
			t.Fatalf("setup: the fixture has no inode %s", id)
		}
		ino["cv"] = v
	}
	plain, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("setup: marshalling the fixture's snapshot body: %v", err)
	}
	stored := si38Gzip(t, plain)
	key := si38SnapKey(3, "0123456789ab", si38Sum(stored))
	local := si38Local(t)
	if err := local.Put(ctx, key, stored); err != nil {
		t.Fatalf("setup: Put(%q): %v", key, err)
	}
	root := fmt.Sprintf(`{"version":2,"epoch":3,"snapshot":%q,"fsid":12345,"written":1700000000000000000,"writer":"fixture/1"}`,
		key)
	if err := local.Put(ctx, rootKey, []byte(root)); err != nil {
		t.Fatalf("setup: Put(%q): %v", rootKey, err)
	}
	return local, key
}

// TestACreateVerifierIsCarriedThroughACommit is V6's first half of ADR 0038
// section 12 (sections 1 and 9): over the format-2 fixture whose inode 2, a
// regular file, has "cv" "00000000000000ff", New succeeds; after a Mkdir of d
// and a Sync, the new snapshot's inode 2 has the same "cv" and inode 1 has no
// "cv" key. The same holds for the zero verifier, "0000000000000000", which is
// present and distinct from absent.
func TestACreateVerifierIsCarriedThroughACommit(t *testing.T) {
	for _, cv := range []string{"00000000000000ff", "0000000000000000"} {
		t.Run(cv, func(t *testing.T) {
			where := "ADR 0038 sections 1 and 9; section 12, V6, cv " + cv
			ctx := t.Context()
			local, key := cv38Seed(t, ctx, map[string]string{"2": cv})
			fs, err := New(ctx, si38Config(local, nil, false))
			if err != nil {
				t.Fatalf("New, writable, of the format-2 fixture with inode 2's cv %q = %v, want success (%s)", cv,
					err, where)
			}
			if _, _, err := fs.Mkdir(ctx, testCaller, fs.Root(), "d", vfs.SetAttr{}); err != nil {
				t.Fatalf("Mkdir(root, %q) = %v, want success (%s)", "d", err, where)
			}
			if err := fs.Sync(ctx); err != nil {
				t.Fatalf("Sync after the Mkdir = %v, want nil (%s)", err, where)
			}
			_, rp := si38ReadRoot(t, ctx, local)
			if rp.Snapshot == key {
				t.Fatalf("after the Sync the root pointer still names the fixture's snapshot %q, want a new one (%s)",
					key, where)
			}
			_, m := si38SnapJSON(t, ctx, local, rp.Snapshot)
			inodes, _ := si38Obj(m, "inodes")
			ino2, ok := si38Obj(inodes, "2")
			if !ok {
				t.Fatalf("the new snapshot %q has no inode 2 (%s)", rp.Snapshot, where)
			}
			if got, ok := ino2["cv"].(string); !ok || got != cv {
				t.Errorf("in the new snapshot inode 2's \"cv\" = %v, want %q: every build of format 2 carries the "+
					"field through a load and a commit unchanged (ADR 0038 section 9; %s)", ino2["cv"], cv, where)
			}
			ino1, ok := si38Obj(inodes, "1")
			if !ok {
				t.Fatalf("the new snapshot %q has no inode 1 (%s)", rp.Snapshot, where)
			}
			if v, has := ino1["cv"]; has {
				t.Errorf("in the new snapshot inode 1, the root directory, has \"cv\" %v, want no cv key: an inode "+
					"without a verifier omits the field (ADR 0038 section 1; %s)", v, where)
			}
		})
	}
}

// TestAMalformedCreateVerifierIsRefused is V6's second half of ADR 0038
// section 12 (sections 3 and 9): a "cv" that is not sixteen lowercase
// hexadecimal digits, or any "cv" on the root directory, makes a writable New
// fail with "decode snapshot <key>: " and section 9's text, an error that does
// not wrap ErrNamespaceIntegrity, and nothing is written. A malformed "cv" on
// the root directory breaks both of section 9's rules, and is named by the
// first, the shape error.
func TestAMalformedCreateVerifierIsRefused(t *testing.T) {
	cases := []struct {
		name string
		id   string
		cv   string
		want string
	}{
		{"upper case", "2", "00000000000000FF",
			`inode 2 has create verifier "00000000000000FF", which is not 16 lowercase hex digits`},
		{"three digits", "2", "0ff", `inode 2 has create verifier "0ff", which is not 16 lowercase hex digits`},
		{"seventeen digits", "2", "00000000000000ff0",
			`inode 2 has create verifier "00000000000000ff0", which is not 16 lowercase hex digits`},
		{"not hex", "2", "zzzzzzzzzzzzzzzz",
			`inode 2 has create verifier "zzzzzzzzzzzzzzzz", which is not 16 lowercase hex digits`},
		{"on the directory", "1", "00000000000000ff", `inode 1 is not a regular file but has a create verifier`},
		// Both rules broken on one inode: the shape error is the one
		// reported (ADR 0038 section 9).
		{"three digits on the directory", "1", "0ff",
			`inode 1 has create verifier "0ff", which is not 16 lowercase hex digits`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			where := "ADR 0038 sections 3 and 9; section 12, V6, " + tc.name
			ctx := t.Context()
			local, key := cv38Seed(t, ctx, map[string]string{tc.id: tc.cv})
			before := si38Objects(t, ctx, local)
			want := "decode snapshot " + key + ": " + tc.want
			_, err := New(ctx, si38Config(local, nil, false))
			switch {
			case err == nil:
				t.Errorf("New, writable, with inode %s's cv %q = success, want %q (%s)", tc.id, tc.cv, want, where)
			case err.Error() != want:
				t.Errorf("New, writable, with inode %s's cv %q = %q, want %q (%s)", tc.id, tc.cv, err.Error(), want,
					where)
			}
			if errors.Is(err, ErrNamespaceIntegrity) {
				t.Errorf("New = %v, which wraps ErrNamespaceIntegrity, want an error that does not: a decode "+
					"failure of verified bytes wraps nothing (ADR 0038 sections 3 and 9; %s)", err, where)
			}
			if d := si38Diff(before, si38Objects(t, ctx, local)); d != "" {
				t.Errorf("New, refusing the bucket, changed it: %s; want nothing written (ADR 0038 section 3; %s)", d,
					where)
			}
		})
	}
}
