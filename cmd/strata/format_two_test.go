//go:build unix

package main

// Clean-room tests of the safety of a bucket of format 2 (and of format 1), written without
// reading the implementation, from
// docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md:
// sections 6 and 7, the refusal of format 2 and of a key of format 2 without root; and from
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md:
// section 2, on test-store.
//
// The rule: nothing that strata does may write, change or delete an object of such a
// bucket, whatever command and flag it gets. Each test is of one command, so that a failure
// names it. The buckets are those of cmd46Bucket and cmd46V1 in commands_test.go, in local
// directories. No mount here can serve, since strata refuses each of these buckets.

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// ft69Chunks are the keys of more objects of format 2, in the order of their bytes.
var ft69Chunks = []string{"chunks/" + strings.Repeat("ab", 32), "chunks/" + strings.Repeat("cd", 32), "chunks/" + strings.Repeat("ef", 32)}

// ft69Bucket is a bucket that strata must leave alone.
type ft69Bucket struct {
	name string
	make func(t *testing.T) string // makes it, and returns its directory
	text func(dir string) string   // the whole error
}

// ft69Buckets are the three buckets of these tests. One of format 1 has an object root, and
// so gets the text of format 2.
func ft69Buckets() []ft69Bucket {
	withRoot := func(dir string) string {
		return "local:" + dir + ` holds a strata filesystem of bucket format 2, and this release reads format 3; make a new filesystem in ` +
			`another, empty bucket with "strata admin create", and copy the files into it as the README says`
	}
	chunks := func(t *testing.T, dir string) string {
		t.Helper()
		for _, key := range ft69Chunks {
			cmd46Put(t, dir, key, []byte("the chunk "+key))
		}
		return dir
	}
	return []ft69Bucket{
		{"format 2", func(t *testing.T) string {
			t.Helper()
			dir, _ := cmd46Bucket(t, 6, 7)
			return chunks(t, dir)
		}, withRoot},
		{"format 2 without root", func(t *testing.T) string {
			t.Helper()
			dir, _ := cmd46Bucket(t, 6, 7)
			cmd46Delete(t, dir, "root")
			return chunks(t, dir)
		}, func(dir string) string {
			return "local:" + dir + " holds " + strconv.QuoteToASCII(ft69Chunks[0]) + ", a key that strata used in bucket format 2, but no root; " +
				"do not empty this bucket: it can be a filesystem that lost its object root; restore root from a backup or an older version"
		}},
		{"format 1", func(t *testing.T) string {
			t.Helper()
			return chunks(t, cmd46V1(t))
		}, withRoot},
	}
}

// ft69Refused runs each command line on a fresh copy of each bucket, and requires status 1,
// the text of the bucket, also with a key, and a bucket that did not change. The words of
// first come first, then --bucket, then the flags. In the flags, KEY stands for the path of
// a sound key file outside the bucket, and NEWKEY for a path with no file.
func ft69Refused(t *testing.T, first []string, lines ...[]string) {
	t.Helper()
	for _, bucket := range ft69Buckets() {
		for _, flags := range lines {
			t.Run(fmt.Sprintf("%s/%q", bucket.name, flags), func(t *testing.T) {
				dir, keys := bucket.make(t), t.TempDir()
				key, newKey := cr67PutKey(t, keys+"/key", "format 2"), keys+"/new-key"
				args := slices.Concat(first, []string{"--bucket", dir}, flags)
				for i, arg := range args {
					switch arg {
					case "KEY":
						args[i] = key
					case "NEWKEY":
						args[i] = newKey
					}
				}
				before := cmd46Tree(t, dir)
				got := flags49Run(t, args...)
				if after := cmd46Tree(t, dir); !maps.Equal(after, before) {
					t.Errorf("runMain(%q) changed the bucket\n  from %q\n  to   %q\nwant nothing written, changed or deleted (ADR 0067 section 7)", args,
						before, after)
				}
				if got.status != 1 || got.stdout != "" {
					t.Errorf("runMain(%q) = %d with stdout %q, want 1 and nothing (ADR 0067 section 7). Its stderr:\n%s", args, got.status, got.stdout,
						got.stderr)
				}
				want := bucket.text(dir)
				if errs := cmd46Errors(t, fmt.Sprintf("runMain(%q)", args), got.stderr); len(errs) != 1 || errs[0] != want {
					t.Errorf("runMain(%q) printed the errors\n  got  %q\n  want %q alone\n(ADR 0067 section 7)", args, errs, want)
				}
			})
		}
	}
}

// TestMountLeavesFormat2Alone is the rule for the mount.
func TestMountLeavesFormat2Alone(t *testing.T) {
	ft69Refused(t, []string{"--listen", "127.0.0.1:0"},
		nil,
		[]string{"--read-only"},
		[]string{"--allow-unconditional-root"},
		[]string{"--async-namespace"},
		[]string{"--allow-root"},
		[]string{"--key-file", "KEY"})
}

// TestCreateLeavesFormat2Alone is the rule for strata admin create.
func TestCreateLeavesFormat2Alone(t *testing.T) {
	ft69Refused(t, []string{"admin", "create"},
		[]string{"--no-encryption"},
		[]string{"--key-file", "NEWKEY", "--generate-key"},
		[]string{"--key-file", "KEY"},
		[]string{"--key-file", "KEY", "--resume"},
		[]string{"--no-encryption", "--resume"},
		[]string{"--no-encryption", "--allow-unconditional-root"})
}

// TestInfoLeavesFormat2Alone is the rule for strata admin info.
func TestInfoLeavesFormat2Alone(t *testing.T) {
	ft69Refused(t, []string{"admin", "info"}, nil, []string{"--key-file", "KEY"})
}

// TestCheckLeavesFormat2Alone is the rule for strata admin check.
func TestCheckLeavesFormat2Alone(t *testing.T) {
	ft69Refused(t, []string{"admin", "check"}, nil, []string{"--key-file", "KEY"}, []string{"--contents"})
}

// TestTestStoreLeavesFormat2Alone is the rule for strata admin test-store, which writes only
// below strata-check/ and removes what it wrote. An empty directory may stay there.
func TestTestStoreLeavesFormat2Alone(t *testing.T) {
	for _, bucket := range ft69Buckets() {
		for _, flags := range [][]string{nil, {"--allow-unconditional-root"}} {
			t.Run(fmt.Sprintf("%s/%q", bucket.name, flags), func(t *testing.T) {
				dir := bucket.make(t)
				args := append([]string{"admin", "test-store", "--bucket", dir}, flags...)
				before := cmd46Tree(t, dir)
				got := flags49Run(t, args...)
				if got.status != 0 {
					t.Errorf("runMain(%q) = %d, want 0: a local directory passes every probe (ADR 0070 section 2). Its outputs:\n%s\n%s", args,
						got.status, got.stdout, got.stderr)
				}
				after := cmd46Tree(t, dir)
				for path, b := range before {
					if a, ok := after[path]; !ok || a != b {
						t.Errorf("runMain(%q) changed or removed %q, want each object as it was (ADR 0070 section 2)", args, path)
					}
				}
				for path := range after {
					if _, ok := before[path]; !ok && !strings.HasSuffix(path, "/") {
						t.Errorf("runMain(%q) left the file %q, want none (ADR 0070 section 2)", args, path)
					}
				}
			})
		}
	}
}

// TestCreateMakesNoKeyForFormat2: the bucket is judged before a key file is made (ADR 0067
// section 6, the order of steps), so a refused creation leaves no key behind.
func TestCreateMakesNoKeyForFormat2(t *testing.T) {
	for _, bucket := range ft69Buckets() {
		t.Run(bucket.name, func(t *testing.T) {
			dir, key := bucket.make(t), t.TempDir()+"/key"
			args := []string{"admin", "create", "--bucket", dir, "--key-file", key, "--generate-key"}
			if got := flags49Run(t, args...); got.status != 1 {
				t.Errorf("runMain(%q) = %d, want 1 (ADR 0067 section 6). Its stderr:\n%s", args, got.status, got.stderr)
			}
			if _, err := os.Lstat(key); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("after runMain(%q), Lstat of the key file gives %v, want that no key file was made (ADR 0067 section 6)", args, err)
			}
		})
	}
}
