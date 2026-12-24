package main

// Clean-room tests for cmd/strata's reading of --bucket, its refusal of
// --read-only together with --check, and its opening of the store, written from
// docs/adr/0036-bucket-names-a-whole-bucket-and-read-only-creates-nothing.md:
// §1 (parseBucketSpec), §2 (modeConflict), §3 (openStore) and §7 (the test
// surface).
//
// ADR 0049 writes long flags with two dashes. A comment that quotes ADR 0036
// keeps its one dash.
//
// No case here sends a request: the S3 cases call nothing on the store but
// Name, and store.NewS3 sends no request (ADR 0036 §3, §7).

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"strata/internal/store"
)

// bsEntryNames lists dir's entries, each as its name and type, in the order
// os.ReadDir returns them, which is sorted by name.
func bsEntryNames(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("os.ReadDir(%q): %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name()+" "+e.Type().String())
	}
	return strings.Join(names, "\n")
}

// bsCaseDir makes a fresh, empty subdirectory of base for one case.
func bsCaseDir(t *testing.T, base, name string) string {
	t.Helper()
	dir := filepath.Join(base, name)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("os.Mkdir(%q): %v", dir, err)
	}
	return dir
}

// TestBucketSpecParse pins every row of ADR 0036 §1's table, compared as whole
// bucketRef values. An s3:// spec names a bucket, and is refused if the name
// is empty or contains a / anywhere; any other spec names a local directory,
// with one leading file:// removed, verbatim, and is refused if that is empty.
// "A refusal returns the zero bucketRef and a non-nil error whose text
// contains -bucket and the spec as strconv.Quote writes it." (ADR 0036 §1, §7)
//
// A spec with another scheme or a misspelt s3:// is refused by ADR 0067 §6, which
// replaces that part of ADR 0036 §1. Its rows, with their exact text, are in
// bucket_scheme_test.go. A refused case whose error comes back nil is reported
// and skipped.
func TestBucketSpecParse(t *testing.T) {
	cases := []struct {
		spec    string
		want    bucketRef
		refused bool
		why     string
	}{
		{"s3://my-filesystem", bucketRef{s3Bucket: "my-filesystem"}, false, "an s3:// spec names the bucket after s3:// (row s3://my-filesystem)"},
		{"s3://b", bucketRef{s3Bucket: "b"}, false, "a one-character bucket name is not otherwise checked (row s3://b)"},
		{"s3://data/fs1", bucketRef{}, true, "a key prefix is refused, not dropped (row s3://data/fs1, #78)"},
		{"s3://data/fs1/", bucketRef{}, true, "a key prefix with a trailing slash is refused (row s3://data/fs1/)"},
		{"s3://data/a/b", bucketRef{}, true, "a key prefix of two levels is refused (row s3://data/a/b)"},
		{"s3://data/", bucketRef{}, true, "a trailing slash alone is something after the name, and is refused (row s3://data/, Assumption 2)"},
		{"s3://data//", bucketRef{}, true, "two trailing slashes are refused (row s3://data//)"},
		{"s3://", bucketRef{}, true, "an s3:// spec with no bucket name is refused (row s3://)"},
		{"s3:///", bucketRef{}, true, "an s3:// spec of a slash alone is refused (row s3:///)"},
		{"s3:///fs1", bucketRef{}, true, "an s3:// spec with an empty name before a slash is refused (row s3:///fs1)"},
		{"/tmp/strata-demo", bucketRef{localDir: "/tmp/strata-demo"}, false, "an absolute path names a local directory (row /tmp/strata-demo)"},
		{"/tmp/strata-demo/", bucketRef{localDir: "/tmp/strata-demo/"}, false, "a local path is kept verbatim, trailing slash included (row /tmp/strata-demo/)"},
		{"relative/dir", bucketRef{localDir: "relative/dir"}, false, "a relative path is kept as given, not resolved (row relative/dir)"},
		{"my-fs", bucketRef{localDir: "my-fs"}, false, "a bare name with no scheme is a local directory (row my-fs)"},
		{"file:///tmp/strata-demo", bucketRef{localDir: "/tmp/strata-demo"}, false, "one leading file:// is removed (row file:///tmp/strata-demo)"},
		{"file://relative", bucketRef{localDir: "relative"}, false, "file:// before a relative path is removed (row file://relative)"},
		{"file://", bucketRef{}, true, "file:// alone names no directory, and is refused (row file://, Assumption 3)"},
		{"", bucketRef{}, true, "the empty string is refused (row the empty string)"},
	}
	for _, tc := range cases {
		got, err := parseBucketSpec(tc.spec)
		if !tc.refused {
			if err != nil {
				t.Errorf("parseBucketSpec(%q) = %+v, error %q; want %+v and a nil error: %s (ADR 0036 §1)", tc.spec, got, err.Error(), tc.want, tc.why)
			} else if got != tc.want {
				t.Errorf("parseBucketSpec(%q) = %+v, want %+v: %s (ADR 0036 §1)", tc.spec, got, tc.want, tc.why)
			}
			continue
		}
		if err == nil {
			t.Errorf("parseBucketSpec(%q) = %+v and a nil error, want the zero bucketRef and a non-nil error: %s (ADR 0036 §1)", tc.spec, got, tc.why)
			continue
		}
		if got != (bucketRef{}) {
			t.Errorf("parseBucketSpec(%q) = %+v with error %q, want the zero bucketRef with the error: %s (ADR 0036 §1, §7)", tc.spec, got, err.Error(), tc.why)
		}
		msg := err.Error()
		if !strings.Contains(msg, "--bucket") {
			t.Errorf("parseBucketSpec(%q) error %q, want it to contain %q: %s (ADR 0036 §1, §7)", tc.spec, msg, "--bucket", tc.why)
		}
		if quoted := strconv.Quote(tc.spec); !strings.Contains(msg, quoted) {
			t.Errorf("parseBucketSpec(%q) error %q, want it to contain the spec as strconv.Quote writes it, %s: %s (ADR 0036 §1, §7)", tc.spec, msg, quoted, tc.why)
		}
	}
}

// TestModeConflictReadOnlyCheck pins every row of ADR 0036 §2's table:
// modeConflict returns nil unless readOnly and check are both true, and then
// a non-nil error whose text contains --check and --read-only (ADR 0036 §2, §7).
func TestModeConflictReadOnlyCheck(t *testing.T) {
	cases := []struct {
		readOnly bool
		check    bool
		refused  bool
		why      string
	}{
		{false, false, false, "neither flag is no conflict (row false, false)"},
		{true, false, false, "--read-only alone is no conflict (row true, false)"},
		{false, true, false, "--check alone is no conflict (row false, true)"},
		{true, true, true, "--check writes and deletes probe objects, which --read-only forbids (row true, true)"},
	}
	for _, tc := range cases {
		err := modeConflict(tc.readOnly, tc.check)
		if !tc.refused {
			if err != nil {
				t.Errorf("modeConflict(%v, %v) = %q, want nil: %s (ADR 0036 §2)", tc.readOnly, tc.check, err.Error(), tc.why)
			}
			continue
		}
		if err == nil {
			t.Errorf("modeConflict(%v, %v) = nil, want a non-nil error: %s (ADR 0036 §2)", tc.readOnly, tc.check, tc.why)
			continue
		}
		msg := err.Error()
		for _, flagName := range []string{"--check", "--read-only"} {
			if !strings.Contains(msg, flagName) {
				t.Errorf("modeConflict(%v, %v) error %q, want it to contain %q: %s (ADR 0036 §2, §7)", tc.readOnly, tc.check, msg, flagName, tc.why)
			}
		}
	}
}

// TestOpenStoreReadOnlyMissingDirectoryCreatesNothing pins ADR 0036 §3's
// openStore row for a local directory under readOnly, for a directory that
// does not exist and for one whose parent does not exist either: "a nil
// store.Store (s == nil), an error for which errors.Is(err, fs.ErrNotExist)
// holds and whose text contains -read-only and the path; and afterwards,
// neither the path nor its missing parent exists, and the temporary directory
// holds exactly the entries it held before" (ADR 0036 §3, §7).
func TestOpenStoreReadOnlyMissingDirectoryCreatesNothing(t *testing.T) {
	base := t.TempDir()
	cases := []struct {
		name    string
		rel     string // the path below the case's directory
		missing string // a missing parent below the case's directory, or ""
		why     string
	}{
		{"missing", "missing", "", "a missing directory is refused, not created (§3, Assumption 6)"},
		{"missing-parent", filepath.Join("a", "b"), "a", "a directory whose parent is missing is refused, and neither is created (§3)"},
	}
	for _, tc := range cases {
		dir := bsCaseDir(t, base, tc.name)
		path := filepath.Join(dir, tc.rel)
		before := bsEntryNames(t, dir)

		s, err := openStore(bucketRef{localDir: path}, true, "", "", store.Credentials{}, false)
		if s != nil {
			t.Errorf("openStore(localDir %q, readOnly) store = %v, want a nil store.Store: %s (ADR 0036 §3)", path, s, tc.why)
		}
		if err == nil {
			t.Errorf("openStore(localDir %q, readOnly) error = nil, want a non-nil error: %s (ADR 0036 §3)", path, tc.why)
		} else {
			if !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("openStore(localDir %q, readOnly) error %q, want errors.Is(err, fs.ErrNotExist): %s (ADR 0036 §3, §7)", path, err.Error(), tc.why)
			}
			msg := err.Error()
			if !strings.Contains(msg, "--read-only") {
				t.Errorf("openStore(localDir %q, readOnly) error %q, want it to contain %q: %s (ADR 0036 §3, §7)", path, msg, "--read-only", tc.why)
			}
			if !strings.Contains(msg, path) {
				t.Errorf("openStore(localDir %q, readOnly) error %q, want it to contain the path: %s (ADR 0036 §3, §7)", path, msg, tc.why)
			}
		}

		if _, lerr := os.Lstat(path); !errors.Is(lerr, fs.ErrNotExist) {
			t.Errorf("after openStore(localDir %q, readOnly), os.Lstat of the path = %v, want it not to exist: %s (ADR 0036 §3, §7)", path, lerr, tc.why)
		}
		if tc.missing != "" {
			parent := filepath.Join(dir, tc.missing)
			if _, lerr := os.Lstat(parent); !errors.Is(lerr, fs.ErrNotExist) {
				t.Errorf("after openStore(localDir %q, readOnly), os.Lstat of the missing parent %q = %v, want it not to exist: %s (ADR 0036 §3, §7)", path, parent, lerr, tc.why)
			}
		}
		if after := bsEntryNames(t, dir); after != before {
			t.Errorf("after openStore(localDir %q, readOnly), %q holds %q, want %q as before: %s (ADR 0036 §3, §7)", path, dir, after, before, tc.why)
		}
	}
}

// TestOpenStoreReadOnlyRegularFileIsRefused pins ADR 0036 §3 and §7: under
// readOnly, for a path that is a regular file, "a nil store.Store, an error
// whose text contains -read-only and the path, for which errors.Is(err,
// fs.ErrNotExist) does not hold; and afterwards the file is still a regular
// file with the same bytes".
func TestOpenStoreReadOnlyRegularFileIsRefused(t *testing.T) {
	dir := bsCaseDir(t, t.TempDir(), "file-case")
	path := filepath.Join(dir, "not-a-directory")
	data := []byte("strata ADR 0036 regular file\n")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("os.WriteFile(%q): %v", path, err)
	}
	before := bsEntryNames(t, dir)

	s, err := openStore(bucketRef{localDir: path}, true, "", "", store.Credentials{}, false)
	if s != nil {
		t.Errorf("openStore(localDir %q, readOnly) store = %v, want a nil store.Store for a regular file (ADR 0036 §3)", path, s)
	}
	if err == nil {
		t.Errorf("openStore(localDir %q, readOnly) error = nil, want a non-nil error for a regular file (ADR 0036 §3)", path)
	} else {
		if errors.Is(err, fs.ErrNotExist) {
			t.Errorf("openStore(localDir %q, readOnly) error %q, want errors.Is(err, fs.ErrNotExist) not to hold for an existing file (ADR 0036 §3, §7)", path, err.Error())
		}
		msg := err.Error()
		if !strings.Contains(msg, "--read-only") {
			t.Errorf("openStore(localDir %q, readOnly) error %q, want it to contain %q (ADR 0036 §3, §7)", path, msg, "--read-only")
		}
		if !strings.Contains(msg, path) {
			t.Errorf("openStore(localDir %q, readOnly) error %q, want it to contain the path (ADR 0036 §3, §7)", path, msg)
		}
	}

	info, lerr := os.Lstat(path)
	if lerr != nil {
		t.Fatalf("after openStore(localDir %q, readOnly), os.Lstat: %v; want the file still there (ADR 0036 §3, §7)", path, lerr)
	}
	if !info.Mode().IsRegular() {
		t.Errorf("after openStore(localDir %q, readOnly), the path's mode is %v, want a regular file (ADR 0036 §3, §7)", path, info.Mode())
	}
	got, rerr := os.ReadFile(path)
	if rerr != nil {
		t.Fatalf("after openStore(localDir %q, readOnly), os.ReadFile: %v (ADR 0036 §3, §7)", path, rerr)
	}
	if !bytes.Equal(got, data) {
		t.Errorf("after openStore(localDir %q, readOnly), the file holds %q, want %q unchanged (ADR 0036 §3, §7)", path, got, data)
	}
	if after := bsEntryNames(t, dir); after != before {
		t.Errorf("after openStore(localDir %q, readOnly), %q holds %q, want %q as before (ADR 0036 §3, §7)", path, dir, after, before)
	}
}

// TestOpenStoreReadOnlyExistingDirectory pins ADR 0036 §3 and §7: under
// readOnly, for an existing directory, "a non-nil store, a nil error, Name()
// equal to "local:" and the path, and the directory's entries unchanged".
// openStore does not wrap the store in store.ReadOnly, so its Name is
// "local:" + b.localDir whatever readOnly says (ADR 0036 §3).
func TestOpenStoreReadOnlyExistingDirectory(t *testing.T) {
	dir := bsCaseDir(t, t.TempDir(), "dir-case")
	path := filepath.Join(dir, "existing")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatalf("os.Mkdir(%q): %v", path, err)
	}
	obj := filepath.Join(path, "obj")
	if err := os.WriteFile(obj, []byte("held"), 0o644); err != nil {
		t.Fatalf("os.WriteFile(%q): %v", obj, err)
	}
	beforeCase := bsEntryNames(t, dir)
	beforeDir := bsEntryNames(t, path)

	s, err := openStore(bucketRef{localDir: path}, true, "", "", store.Credentials{}, false)
	if err != nil {
		t.Fatalf("openStore(localDir %q, readOnly) error %q, want nil for an existing directory (ADR 0036 §3, §7)", path, err.Error())
	}
	if s == nil {
		t.Fatalf("openStore(localDir %q, readOnly) store = nil, want a non-nil store for an existing directory (ADR 0036 §3, §7)", path)
	}
	if got, want := s.Name(), "local:"+path; got != want {
		t.Errorf("openStore(localDir %q, readOnly).Name() = %q, want %q (ADR 0036 §3, §7)", path, got, want)
	}
	if after := bsEntryNames(t, path); after != beforeDir {
		t.Errorf("after openStore(localDir %q, readOnly), the directory holds %q, want %q as before (ADR 0036 §3, §7)", path, after, beforeDir)
	}
	if after := bsEntryNames(t, dir); after != beforeCase {
		t.Errorf("after openStore(localDir %q, readOnly), %q holds %q, want %q as before (ADR 0036 §3, §7)", path, dir, after, beforeCase)
	}
}

// TestOpenStoreWritableCreatesMissingDirectory pins ADR 0036 §3's row for a
// local directory without readOnly, which is unchanged: store.NewLocal, so a
// missing directory and its parents are created. §7: "a non-nil store, a nil
// error, Name() equal to "local:" and the path, and the path now a
// directory" (Assumption 8).
func TestOpenStoreWritableCreatesMissingDirectory(t *testing.T) {
	dir := bsCaseDir(t, t.TempDir(), "writable-case")
	path := filepath.Join(dir, "new", "sub")

	s, err := openStore(bucketRef{localDir: path}, false, "", "", store.Credentials{}, false)
	if err != nil {
		t.Fatalf("openStore(localDir %q, writable) error %q, want nil (ADR 0036 §3, §7)", path, err.Error())
	}
	if s == nil {
		t.Fatalf("openStore(localDir %q, writable) store = nil, want a non-nil store (ADR 0036 §3, §7)", path)
	}
	if got, want := s.Name(), "local:"+path; got != want {
		t.Errorf("openStore(localDir %q, writable).Name() = %q, want %q (ADR 0036 §3, §7)", path, got, want)
	}
	info, serr := os.Stat(path)
	if serr != nil {
		t.Fatalf("after openStore(localDir %q, writable), os.Stat: %v; want the directory created with its parent (ADR 0036 §3, §7)", path, serr)
	}
	if !info.IsDir() {
		t.Errorf("after openStore(localDir %q, writable), the path's mode is %v, want a directory (ADR 0036 §3, §7)", path, info.Mode())
	}
}

// TestOpenStoreS3 pins ADR 0036 §3's two S3 rows, in either mode. With both
// keys non-empty: store.NewS3's result, "a store whose Name is "s3://" +
// b.s3Bucket, and nil; no request is sent". With AccessKeyID or
// SecretAccessKey empty: "nil, and a non-nil error", the nil compared as an
// interface (ADR 0036 §3, §7).
//
// The endpoint is http://127.0.0.1:9, and nothing but Name is called on a
// returned store, so no case contacts anything.
func TestOpenStoreS3(t *testing.T) {
	const (
		endpoint = "http://127.0.0.1:9"
		region   = "us-east-1"
	)
	b := bucketRef{s3Bucket: "b"}
	cases := []struct {
		creds   store.Credentials
		refused bool
		why     string
	}{
		{store.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret"}, false, "both keys set opens the bucket without a request (row both keys non-empty)"},
		{store.Credentials{AccessKeyID: "", SecretAccessKey: "secret"}, true, "an empty access key id is refused (row a key empty)"},
		{store.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: ""}, true, "an empty secret access key is refused (row a key empty)"},
	}
	for _, tc := range cases {
		for _, readOnly := range []bool{false, true} {
			for _, pathStyle := range []bool{false, true} {
				s, err := openStore(b, readOnly, endpoint, region, tc.creds, pathStyle)
				if !tc.refused {
					if err != nil {
						t.Errorf("openStore(s3Bucket %q, readOnly %v, pathStyle %v) error %q, want nil: %s (ADR 0036 §3)", b.s3Bucket, readOnly, pathStyle, err.Error(), tc.why)
						continue
					}
					if s == nil {
						t.Errorf("openStore(s3Bucket %q, readOnly %v, pathStyle %v) store = nil, want a non-nil store: %s (ADR 0036 §3)", b.s3Bucket, readOnly, pathStyle, tc.why)
						continue
					}
					if got, want := s.Name(), "s3://"+b.s3Bucket; got != want {
						t.Errorf("openStore(s3Bucket %q, readOnly %v, pathStyle %v).Name() = %q, want %q: %s (ADR 0036 §3, §7)", b.s3Bucket, readOnly, pathStyle, got, want, tc.why)
					}
					continue
				}
				if s != nil {
					t.Errorf("openStore(s3Bucket %q, readOnly %v, pathStyle %v) store = %v, want a nil store.Store: %s (ADR 0036 §3)", b.s3Bucket, readOnly, pathStyle, s, tc.why)
				}
				if err == nil {
					t.Errorf("openStore(s3Bucket %q, readOnly %v, pathStyle %v) error = nil, want a non-nil error: %s (ADR 0036 §3)", b.s3Bucket, readOnly, pathStyle, tc.why)
				}
			}
		}
	}
}
