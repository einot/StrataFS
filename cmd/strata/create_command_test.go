//go:build unix

package main

// Clean-room tests of the command "strata create", written without reading the
// implementation, from
// docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md:
// section 6 (the command, its texts and its steps), section 12 (the functions) and
// tests 29 to 31, 33 and 46 to 48 of section 13;
// docs/adr/0062-client-side-encryption-derives-every-key-from-one-key-file-and-a-configuration-object-says-how-to-open-the-bucket.md:
// properties 9, 10, 19 and 20 of section 14; and
// docs/adr/0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md:
// section 6 (the warning). The key file itself is in keyfile_test.go, and the helpers
// are in create_helpers_test.go.
//
// Every run looks for the key in what it printed: see cr67Run.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/fsinfo"
	"strata/internal/policy"
	"strata/internal/seal"
	"strata/internal/store"
)

const (
	cr67LineRef      = "ADR 0067 section 6, The errors of the command line; section 13, test 29"
	cr67InsideRef    = "ADR 0067 section 6, A key file inside the bucket is refused; section 13, test 29"
	cr67DotsRef      = "ADR 0067 section 6, A --bucket that leads to two directories is refused; section 13, test 29"
	cr67ChunkRef     = "ADR 0067 section 6, The largest --chunk-size; section 13, test 30"
	cr67ResultRef    = "ADR 0067 section 6, What it prints; section 13, test 31"
	cr67WarningRef   = "ADR 0067 section 6; ADR 0073 section 6; ADR 0067 section 13, test 31"
	cr67StaysRef     = "ADR 0067 section 6, A key file is never called useless; section 13, test 31"
	cr67JudgeRef     = "ADR 0067 section 6, How step 2 judges the bucket; section 13, test 33; ADR 0062 section 14, property 9"
	cr67ResumeRef    = "ADR 0067 section 6; section 13, test 33; ADR 0062 section 14, property 20"
	cr67SubstRef     = "ADR 0067 section 13, test 33; ADR 0062 section 14, property 10"
	cr67InterruptRef = "ADR 0067 section 6, An interrupt; section 13, test 46"
	cr67PipeRef      = "ADR 0067 section 6, A pipe that nobody reads; section 13, test 46"
	cr67HelpRef      = "ADR 0067 section 6, The help; section 13, test 48"

	cr67Unprinted = ": the filesystem was created, but the result could not be printed; mount it, and keep a copy of " +
		"strata-config, and of the key file if the filesystem is encrypted: "
	cr67BlockLost  = `: the first block was not stored; run "strata create --resume" to finish the creation: `
	cr67FsinfoLost = `: fsinfo was not stored; run "strata create --resume" to finish the creation: `
)

// TestParentDir is ADR 0067 section 12: everything up to and with the last separator,
// and nothing is shortened.
func TestParentDir(t *testing.T) {
	for _, tc := range []struct{ path, want string }{
		{"/key", "/"},
		{"key", "."},
		{"a/key", "a/"},
		{"a//key", "a//"},
		{"link/../key", "link/../"},
		{"a/", "a/"},
	} {
		if got := parentDir(tc.path); got != tc.want {
			t.Errorf("parentDir(%q) = %q, want %q (ADR 0067 section 12; section 13, test 29)", tc.path, got, tc.want)
		}
	}
}

// cr67InBucket is the text of case 13 (ADR 0067 section 6).
func cr67InBucket(path string) string {
	return "--key-file " + strconv.QuoteToASCII(path) +
		" is inside the directory of the bucket, so whoever can read the bucket would have the key; choose another place"
}

// cr67TwoDirectories is the text of case 12 (ADR 0067 section 6).
func cr67TwoDirectories(bucket string) string {
	return "--bucket " + strconv.QuoteToASCII(bucket) +
		` has a ".." that can lead to two different directories; give the path of the directory without ".."`
}

// TestCreateRefusesWhatParseFlagsRefuses is case 1 of ADR 0067 section 6: the text of
// ADR 0049 section 3 and the hint, with no record "starting" before them.
func TestCreateRefusesWhatParseFlagsRefuses(t *testing.T) {
	base := t.TempDir()
	t.Chdir(base)
	for _, tc := range []struct {
		args []string
		text string
	}{
		{[]string{"--foo"}, `unknown flag "--foo"`},
		{[]string{"--bucket", "b", "--no-encryption", "--foo"}, `unknown flag "--foo"`},
		{[]string{"--bucket", "b", "--no-encryption", "--read-only"}, `unknown flag "--read-only"`},
		{[]string{"-bucket", "b"}, `unknown flag -bucket; did you mean --bucket?`},
		{[]string{"--bucket", "b", "--no-encryption", "x"}, `unexpected argument "x": strata create takes only flags`},
		{[]string{"--bucket", "b", "--key-file="}, `--key-file has an empty value`},
		{[]string{"--bucket", "b", "--no-encryption", "--chunk-size", "x"}, `invalid value "x" for --chunk-size: parse error`},
	} {
		what := fmt.Sprintf("strata create %q", tc.args)
		got := cr67Run(t, t.Context(), cr67NoOpen(t, what, cr67LineRef), tc.args...)
		if want := "strata: " + tc.text + "\n" + cr67Hint; got.status != 2 || got.stdout != "" || got.stderr != want {
			t.Errorf("%s = %d with stdout %q and stderr\n  %q\nwant 2, nothing and\n  %q\n(%s)", what, got.status, got.stdout,
				got.stderr, want, cr67LineRef)
		}
	}
	cr67WantSame(t, "a command line that parseFlags refuses", cr67LineRef, base, map[string]string{base: cr67Tree(t, base)[base]})
}

// TestCreateRefusesTheCommandLine is cases 2 to 13 of ADR 0067 section 6: status 2, the
// exact text, the hint, no bucket opened and nothing made. Where two neighbouring cases
// hold at once, the earlier one is reported.
func TestCreateRefusesTheCommandLine(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	base := t.TempDir()
	t.Chdir(base)
	cr67Mkdir(t, base+"/b")
	bucket, key := base+"/bucket", base+"/key"
	dots := cr67Dots(t, base+"/missing/../b")

	uid, gid := currentIDs()
	_, badUID := ownerID("--uid", -2, uid)
	_, badGID := ownerID("--gid", -2, gid)
	_, badSpec := parseBucketSpec("s3://b/p")
	if badUID == nil || badGID == nil || badSpec == nil {
		t.Fatalf("setup: ownerID and parseBucketSpec gave %v, %v and %v, want three errors", badUID, badGID, badSpec)
	}
	const (
		neither  = "give --key-file PATH to make an encrypted filesystem, or --no-encryption to make one that is not encrypted"
		both     = "--key-file and --no-encryption cannot be given together"
		needs    = "--generate-key needs --key-file, which says where to make the key file"
		resumed  = "--generate-key cannot be given with --resume: a creation that is resumed has its key file already"
		plain    = " is out of range: for a plain filesystem it cannot be negative or more than 16384 KiB"
		keyed    = " is out of range: for an encrypted filesystem it cannot be negative or more than 32768 KiB"
		tooSmall = " is too small: give at least 4 KiB, or 0 for the default"
	)
	unknown := func(word string) string {
		return "--compression " + strconv.QuoteToASCII(word) + " is not known; give none or deflate"
	}
	aDirectory := func(path string) string {
		return "--key-file " + strconv.QuoteToASCII(path) + " names a directory; give the path of a file"
	}
	for _, tc := range []struct {
		name string
		args []string
		text string
	}{
		{"2, no bucket", []string{"--no-encryption"}, "--bucket is required"},
		{"2, another scheme", []string{"--bucket", "S3://b", "--no-encryption"}, bs67Text("S3://b")},
		{"2, a key prefix", []string{"--bucket", "s3://b/p", "--no-encryption"}, badSpec.Error()},
		{"3, neither", []string{"--bucket", bucket}, neither},
		{"3, --generate-key alone", []string{"--bucket", bucket, "--generate-key"}, neither},
		{"3, --no-encryption=false", []string{"--bucket", bucket, "--no-encryption=false"}, neither},
		{"4, both", []string{"--bucket", bucket, "--key-file", key, "--no-encryption"}, both},
		{"5, --generate-key without a path", cr67Args(bucket, "", "--generate-key"), needs},
		{"6, --generate-key with --resume", cr67Args(bucket, key, "--generate-key", "--resume"), resumed},
		{"7, gzip", cr67Args(bucket, "", "--compression", "gzip"), unknown("gzip")},
		{"7, a capital letter", cr67Args(bucket, "", "--compression", "Deflate"), unknown("Deflate")},
		{"7, not ASCII", cr67Args(bucket, "", "--compression", "z\u00e4\n"), unknown("z\u00e4\n")},
		{"8, plain, below 0", cr67Args(bucket, "", "--chunk-size", "-1"), "--chunk-size -1" + plain},
		{"8, plain, above", cr67Args(bucket, "", "--chunk-size", "16385"), "--chunk-size 16385" + plain},
		{"8, encrypted, below 0", cr67Args(bucket, key, "--chunk-size", "-1"), "--chunk-size -1" + keyed},
		{"8, encrypted, above", cr67Args(bucket, key, "--chunk-size", "32769"), "--chunk-size 32769" + keyed},
		{"9, 1", cr67Args(bucket, "", "--chunk-size", "1"), "--chunk-size 1" + tooSmall},
		{"9, 3", cr67Args(bucket, key, "--chunk-size", "3"), "--chunk-size 3" + tooSmall},
		{"10, --uid", cr67Args(bucket, "", "--uid", "-2"), badUID.Error()},
		{"10, --gid", cr67Args(bucket, "", "--gid", "-2"), badGID.Error()},
		{"11, a separator", cr67Args(bucket, base+"/keys/"), aDirectory(base + "/keys/")},
		{"11, a separator, --generate-key", cr67Args(bucket, "keys//", "--generate-key"), aDirectory("keys//")},
		{"12, two directories", cr67Args(dots, ""), cr67TwoDirectories(dots)},
		{"13, inside the bucket", cr67Args(base+"/b", base+"/b/key"), cr67InBucket(base + "/b/key")},

		{"2 before 3", nil, "--bucket is required"},
		{"2 before 4", []string{"--key-file", key, "--no-encryption"}, "--bucket is required"},
		{"3 before 6", []string{"--bucket", bucket, "--generate-key", "--resume"}, neither},
		{"4 before 6", []string{"--bucket", bucket, "--key-file", key, "--no-encryption", "--generate-key", "--resume"}, both},
		{"5 before 6", cr67Args(bucket, "", "--generate-key", "--resume"), needs},
		{"6 before 7", cr67Args(bucket, key, "--generate-key", "--resume", "--compression", "gzip"), resumed},
		{"7 before 8", cr67Args(bucket, "", "--chunk-size", "-1", "--compression", "gzip"), unknown("gzip")},
		{"8 before 10", cr67Args(bucket, "", "--uid", "-2", "--chunk-size", "16385"), "--chunk-size 16385" + plain},
		{"9 before 10", cr67Args(bucket, "", "--uid", "-2", "--chunk-size", "3"), "--chunk-size 3" + tooSmall},
		{"--uid before --gid", cr67Args(bucket, "", "--gid", "-2", "--uid", "-2"), badUID.Error()},
		{"10 before 11", cr67Args(bucket, base+"/keys/", "--gid", "-2"), badGID.Error()},
		{"11 before 12", cr67Args(dots, base+"/keys/"), aDirectory(base + "/keys/")},
		{"12 before 13", cr67Args(dots, base+"/b/key"), cr67TwoDirectories(dots)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			what := fmt.Sprintf("strata create %q", tc.args)
			before := cr67Tree(t, base)
			got := cr67Run(t, t.Context(), cr67NoOpen(t, what, cr67LineRef), tc.args...)
			cr67WantStop(t, what, cr67LineRef, got, 2, "", tc.text)
			cr67WantSame(t, what, cr67LineRef, base, before)
		})
	}
}

// TestCreateRefusesAKeyFileInTheBucket is case 13 of ADR 0067 section 6: the parent
// directory of the key file is the bucket's directory or is below it, however it is
// reached, and nothing is made.
func TestCreateRefusesAKeyFileInTheBucket(t *testing.T) {
	for _, tc := range []struct {
		name string
		// setup returns --bucket, --key-file, and where that key file really is.
		setup func(t *testing.T, base string) (bucket, path, place string)
	}{
		{"in the directory of the bucket", func(_ *testing.T, base string) (string, string, string) {
			return base + "/bucket", base + "/bucket/key", base + "/bucket/key"
		}},
		{"below it", func(_ *testing.T, base string) (string, string, string) {
			return base + "/bucket", base + "/bucket/sub/key", base + "/bucket/sub/key"
		}},
		{"through a link to the bucket", func(t *testing.T, base string) (string, string, string) {
			cr67Link(t, base+"/bucket", base+"/alias")
			return base + "/bucket", base + "/alias/key", base + "/bucket/key"
		}},
		{"in a bucket that is given through a link", func(t *testing.T, base string) (string, string, string) {
			cr67Link(t, base+"/bucket", base+"/alias")
			return base + "/alias", base + "/bucket/sub/key", base + "/bucket/sub/key"
		}},
		{"in a working directory that was reached through a link", func(t *testing.T, base string) (string, string, string) {
			t.Chdir(cr67Link(t, base+"/bucket", base+"/alias"))
			return base + "/bucket", "key", base + "/bucket/key"
		}},
		{"with .. after a link into the bucket", func(t *testing.T, base string) (string, string, string) {
			cr67Link(t, base+"/bucket/sub", base+"/in")
			return base + "/bucket", cr67Dots(t, base+"/in/../key"), base + "/bucket/key"
		}},
	} {
		for _, generate := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, generate %v", tc.name, generate), func(t *testing.T) {
				base := t.TempDir()
				cr67Mkdir(t, base+"/bucket/sub")
				bucket, path, place := tc.setup(t, base)
				args := cr67Args(bucket, path)
				if generate {
					args = append(args, "--generate-key")
				} else {
					cr67PutKey(t, place, "inside")
				}
				before := cr67Tree(t, base)
				what := "a key file " + tc.name
				got := cr67Run(t, t.Context(), cr67NoOpen(t, what, cr67InsideRef), args...)
				cr67WantStop(t, what, cr67InsideRef, got, 2, "", cr67InBucket(path))
				cr67WantSame(t, what, cr67InsideRef, base, before)
			})
		}
	}
	for _, tc := range []struct {
		name string
		link func(t *testing.T, base string) string // makes a link outside the bucket that leads to base/bucket/key
	}{
		{"a link outside the bucket to a key inside it", func(t *testing.T, base string) string {
			return cr67Link(t, base+"/bucket/key", base+"/key")
		}},
		{"a chain of two links to a key inside the bucket", func(t *testing.T, base string) string {
			return cr67Link(t, cr67Link(t, base+"/bucket/key", base+"/second"), base+"/key")
		}},
		{"a relative link that the working directory does not explain", func(t *testing.T, base string) string {
			cr67Mkdir(t, base+"/links")
			t.Chdir(cr67Mkdir(t, base+"/elsewhere/deep"))
			const target = "../bucket/key"
			cr67WantGone(t, "setup: the target as seen from the working directory", cr67InsideRef, target)
			return cr67Link(t, target, base+"/links/key")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			dir := cr67Mkdir(t, base+"/bucket")
			cr67PutKey(t, dir+"/key", "inside")
			path := tc.link(t, base)
			if len(cr67ReadFile(t, path)) != 32 {
				t.Fatalf("setup: %q does not lead to the key file", path)
			}
			before := cr67Tree(t, base)
			got := cr67Run(t, t.Context(), cr67NoOpen(t, tc.name, cr67InsideRef), cr67Args(dir, path)...)
			cr67WantStop(t, tc.name, cr67InsideRef, got, 2, "", cr67InBucket(path))
			cr67WantSame(t, tc.name, cr67InsideRef, base, before)
		})
	}
}

// TestCreateAcceptsAKeyFileOutsideTheBucket is the other side of case 13 of ADR 0067
// section 6. The path is taken as the system takes it: T/link/../bucket/key is beside
// where the link leads to, although it looks like a path into the bucket.
func TestCreateAcceptsAKeyFileOutsideTheBucket(t *testing.T) {
	for _, generate := range []bool{false, true} {
		for _, tc := range []struct{ name, path, place string }{
			{"beside the bucket", "/key", "/key"},
			{"in a directory whose name begins like the bucket's", "/bucket-keys/key", "/bucket-keys/key"},
			{"with .. after a link", "/link/../bucket/key", "/other/bucket/key"},
		} {
			t.Run(fmt.Sprintf("%s, generate %v", tc.name, generate), func(t *testing.T) {
				base := t.TempDir()
				for _, dir := range []string{"/bucket", "/bucket-keys", "/other/sub", "/other/bucket"} {
					cr67Mkdir(t, base+dir)
				}
				cr67Link(t, base+"/other/sub", base+"/link")
				args := cr67Args(base+"/bucket", base+tc.path)
				if generate {
					args = append(args, "--generate-key")
				} else {
					cr67PutKey(t, base+tc.place, "outside")
				}
				what := "a key file " + tc.name
				got := cr67Run(t, t.Context(), processCreateEnv(), args...)
				cr67WantCreated(t, what, cr67InsideRef, got, cr67Defaults(base+"/bucket", base+tc.path))
				cr67WantKeyFile(t, what, cr67InsideRef, base+tc.place)
				cr67WantGone(t, what, cr67InsideRef, base+"/bucket/key")
			})
		}
	}
}

// TestCreateCannotLookAtTheDirectoryOfTheKeyFile is text 28 of ADR 0067 section 6: the
// check of case 13 gets another error than that nothing is there.
func TestCreateCannotLookAtTheDirectoryOfTheKeyFile(t *testing.T) {
	cr67NotRoot(t)
	for _, extra := range [][]string{nil, {"--generate-key"}} {
		base := t.TempDir()
		dir := cr67Mkdir(t, base+"/bucket")
		closed := cr67Mkdir(t, base+"/closed")
		if err := os.Chmod(closed, 0); err != nil {
			t.Fatalf("setup: Chmod: %v", err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(closed, 0o755); err != nil {
				t.Errorf("cleanup: Chmod: %v", err)
			}
		})
		before := cr67Tree(t, dir)
		what := fmt.Sprintf("a key file in a directory with mode 0, with %q", extra)
		got := cr67Run(t, t.Context(), cr67NoOpen(t, what, cr67InsideRef), cr67Args(dir, closed+"/key", extra...)...)
		cr67WantStopLike(t, what, cr67InsideRef, got, "strata cannot tell whether --key-file "+strconv.QuoteToASCII(closed+"/key")+
			" is inside the directory of the bucket, so nothing was created: ", "")
		cr67WantSame(t, what, cr67InsideRef, dir, before)
	}
}

// TestCreateRefusesABucketThatIsTwoDirectories is case 12 of ADR 0067 section 6. T/link
// leads to T/other/sub, so T/link/../b is T/other/b for the system and T/b as text.
func TestCreateRefusesABucketThatIsTwoDirectories(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
		dirs []string
	}{
		{"both exist", "/link/../b", []string{"/b", "/other/b"}},
		{"only the one of the text exists", "/link/../b", []string{"/b"}},
		{"only the one of the system exists", "/link/../b", []string{"/other/b"}},
		{"neither exists", "/link/../b", nil},
		{"a missing directory before ..", "/missing/../b", nil},
		{"a missing directory before .., and the bucket exists", "/missing/../b", []string{"/b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			cr67Mkdir(t, base+"/other/sub")
			cr67Link(t, base+"/other/sub", base+"/link")
			for _, dir := range tc.dirs {
				cr67Mkdir(t, base+dir)
			}
			before := cr67Tree(t, base)
			bucket := cr67Dots(t, base+tc.path)
			what := "--bucket T" + tc.path + " where " + tc.name
			got := cr67Run(t, t.Context(), cr67NoOpen(t, what, cr67DotsRef), cr67Args(bucket, "")...)
			cr67WantStop(t, what, cr67DotsRef, got, 2, "", cr67TwoDirectories(bucket))
			cr67WantSame(t, what, cr67DotsRef, base, before)
		})
	}
}

// TestCreateAcceptsABucketWithDotsThatIsOneDirectory is the other side of case 12 of
// ADR 0067 section 6: T/real/../b passes if T/real is a directory, whether T/b exists
// or not. A path at which the system cannot look passes too, and opening it gives the
// error, with status 1.
func TestCreateAcceptsABucketWithDotsThatIsOneDirectory(t *testing.T) {
	for _, exists := range []bool{true, false} {
		t.Run(fmt.Sprintf("the bucket exists: %v", exists), func(t *testing.T) {
			base := t.TempDir()
			cr67Mkdir(t, base+"/real")
			if exists {
				cr67Mkdir(t, base+"/b")
			}
			c := cr67Defaults(base+"/b", "")
			c.bucket = cr67Dots(t, base+"/real/../b")
			got := cr67Run(t, t.Context(), processCreateEnv(), cr67Args(c.bucket, "")...)
			cr67WantCreated(t, "--bucket T/real/../b", cr67DotsRef, got, c)
		})
	}
	t.Run("a loop of links", func(t *testing.T) {
		base := t.TempDir()
		cr67Link(t, base+"/loop", base+"/loop")
		before := cr67Tree(t, base)
		const what = "--bucket T/loop/../b, where T/loop leads to itself"
		got := cr67Run(t, t.Context(), processCreateEnv(), cr67Args(cr67Dots(t, base+"/loop/../b"), "")...)
		cr67WantStopLike(t, what, cr67DotsRef, got, "bucket: ", syscall.ELOOP.Error())
		cr67WantSame(t, what, cr67DotsRef, base, before)
	})
}

// TestCreateAcceptsARelativeBucketWithDots is the same for a relative --bucket, with
// and without a name before the "..": the directory is made if it is missing.
func TestCreateAcceptsARelativeBucketWithDots(t *testing.T) {
	for _, tc := range []struct{ bucket, place string }{
		{"real/../b", "/work/b"},
		{"../b", "/b"},
	} {
		for _, exists := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, the bucket exists: %v", tc.bucket, exists), func(t *testing.T) {
				base := t.TempDir()
				cr67Mkdir(t, base+"/work/real")
				if exists {
					cr67Mkdir(t, base+tc.place)
				}
				t.Chdir(base + "/work")
				c := cr67Defaults(base+tc.place, "")
				c.bucket = tc.bucket
				got := cr67Run(t, t.Context(), processCreateEnv(), cr67Args(tc.bucket, "")...)
				cr67WantCreated(t, "--bucket "+tc.bucket, cr67DotsRef, got, c)
			})
		}
	}
}

// TestCreateMakesAFilesystem is test 31 of ADR 0067 section 13 for the result, and test
// 30 for the sizes that are accepted: the whole output, and the same id, owner,
// max-chunk and compression in the filesystem that opens. The directory of the bucket
// does not exist before, so step 5 makes it with its parent.
func TestCreateMakesAFilesystem(t *testing.T) {
	const (
		plain = iota
		keyed
		generated
	)
	none, deflate := seal.CompressionNone, seal.CompressionDeflate
	for _, tc := range []struct {
		name  string
		mode  int
		extra []string
		want  func(c *cr67Created) // what differs from the defaults
		ref   string
	}{
		{"plain", plain, nil, func(*cr67Created) {}, cr67ResultRef},
		{"plain, none", plain, []string{"--compression", "none"}, func(c *cr67Created) { c.compression = none }, cr67ResultRef},
		{"plain, deflate", plain, []string{"--compression", "deflate"}, func(c *cr67Created) { c.compression = deflate }, cr67ResultRef},
		{"plain, flags that are off", plain, []string{"--generate-key=false", "--resume=false"}, func(*cr67Created) {}, cr67ResultRef},
		{"a key file", keyed, nil, func(*cr67Created) {}, cr67ResultRef},
		{"a key file, none", keyed, []string{"--compression", "none"}, func(c *cr67Created) { c.compression = none }, cr67ResultRef},
		{"a key file, deflate", keyed, []string{"--compression", "deflate"}, func(c *cr67Created) {
			c.compression, c.warning = deflate, true
		}, cr67WarningRef},
		{"a new key file", generated, nil, func(*cr67Created) {}, cr67ResultRef},
		{"a new key file, deflate", generated, []string{"--compression", "deflate"}, func(c *cr67Created) {
			c.compression, c.warning = deflate, true
		}, cr67WarningRef},
		{"an owner", keyed, []string{"--uid", "7", "--gid", "8"}, func(c *cr67Created) { c.uid, c.gid = 7, 8 }, cr67ResultRef},
		{"root as the owner", plain, []string{"--uid", "0", "--gid", "0"}, func(c *cr67Created) { c.uid, c.gid = 0, 0 }, cr67ResultRef},
		{"plain, 0 KiB", plain, []string{"--chunk-size", "0"}, func(*cr67Created) {}, cr67ChunkRef},
		{"plain, 4 KiB", plain, []string{"--chunk-size", "4"}, func(c *cr67Created) { c.maxChunk = 4096 }, cr67ChunkRef},
		{"plain, 16384 KiB", plain, []string{"--chunk-size", "16384"}, func(c *cr67Created) { c.maxChunk = 16777216 }, cr67ChunkRef},
		{"a key file, 0 KiB", keyed, []string{"--chunk-size", "0"}, func(*cr67Created) {}, cr67ChunkRef},
		{"a key file, 4 KiB", keyed, []string{"--chunk-size", "4"}, func(c *cr67Created) { c.maxChunk = 4096 }, cr67ChunkRef},
		{"a key file, 16385 KiB", keyed, []string{"--chunk-size", "16385"}, func(c *cr67Created) { c.maxChunk = 16778240 }, cr67ChunkRef},
		{"a key file, 32768 KiB", keyed, []string{"--chunk-size", "32768"}, func(c *cr67Created) { c.maxChunk = 33554432 }, cr67ChunkRef},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			dir, path := base+"/parent/bucket", ""
			extra := tc.extra
			switch tc.mode {
			case keyed:
				path = cr67PutKey(t, base+"/key", "result")
			case generated:
				path = base + "/key"
				extra = append([]string{"--generate-key"}, extra...)
			}
			c := cr67Defaults(dir, path)
			tc.want(&c)
			got := cr67Run(t, t.Context(), processCreateEnv(), cr67Args(dir, path, extra...)...)
			cr67WantCreated(t, "strata create, "+tc.name, tc.ref, got, c)
			if path != "" {
				cr67WantKeyFile(t, "strata create, "+tc.name, tc.ref, path)
			}
		})
	}
}

// TestCreateQuotesWhatWasGiven is ADR 0067 section 6, What it prints: bucket and
// key-file are the values as given, by strconv.QuoteToASCII, and the name of the store
// is not used for them. env.open gets the flags as they were given.
func TestCreateQuotesWhatWasGiven(t *testing.T) {
	t.Run("not ASCII", func(t *testing.T) {
		base := t.TempDir()
		dir, path := base+"/b\u00fccket", base+"/a \"key\" \u20ac"
		got := cr67Run(t, t.Context(), processCreateEnv(), cr67Args(dir, path, "--generate-key")...)
		cr67WantCreated(t, "strata create with paths that are not ASCII", cr67ResultRef, got, cr67Defaults(dir, path))
		cmd46WantASCII(t, "the result (ADR 0067 section 6)", got.stdout)
	})
	t.Run("s3", func(t *testing.T) {
		base := t.TempDir()
		dir, path := base+"/bucket", cr67PutKey(t, base+"/key", "s3")
		env := processCreateEnv()
		env.open = func(ref bucketRef, source bucketFlags) (store.Store, error) {
			if want := (bucketRef{s3Bucket: "b"}); ref != want {
				t.Errorf("env.open got the bucket %+v, want %+v (ADR 0067 section 12)", ref, want)
			}
			if source.endpoint == nil || *source.endpoint != "http://127.0.0.1:9" || source.region == nil || *source.region != "here" ||
				source.pathStyle == nil || !*source.pathStyle {
				t.Errorf("env.open got other values than --endpoint, --region and --path-style have (ADR 0067 section 6, The flags)")
			}
			st, err := store.NewLocal(dir)
			if err != nil {
				return nil, err
			}
			return cr67Hooks{Store: st, name: "s3:b"}, nil
		}
		args := cr67Args("s3://b", path, "--endpoint", "http://127.0.0.1:9", "--region", "here", "--path-style")
		c := cr67Defaults(dir, path)
		c.bucket = "s3://b"
		cr67WantCreated(t, "strata create --bucket s3://b", cr67ResultRef, cr67Run(t, t.Context(), env, args...), c)
		cr67WantStop(t, "a second strata create --bucket s3://b", cr67JudgeRef, cr67Run(t, t.Context(), env, args...), 1, "",
			"s3:b already holds a strata filesystem, so nothing was created; mount it to use it")
	})
}

// TestCreateSaysWhenAndWho is ADR 0067 sections 6 and 12: the time of the first fsinfo
// is env.now, and its label is the name of the host, "/" and the process id, in the form
// that fsinfo.First gives it.
func TestCreateSaysWhenAndWho(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bucket")
	now := time.Unix(1700000000, 123456789)
	env := processCreateEnv()
	env.now = func() time.Time { return now }
	v := cr67WantCreated(t, "strata create", cr67ResultRef, cr67Run(t, t.Context(), env, cr67Args(dir, "")...), cr67Defaults(dir, ""))
	info := v.Info()
	if info.Time != now.UnixNano() {
		t.Errorf("the first fsinfo has the time %d, want that of env.now, %d (ADR 0067 section 6, What the first fsinfo holds)",
			info.Time, now.UnixNano())
	}
	if info.Epoch != 1 {
		t.Errorf("the first fsinfo has the epoch %d, want 1 (ADR 0067 section 6, What the first fsinfo holds)", info.Epoch)
	}
	host, err := os.Hostname()
	if err != nil {
		t.Skipf("the system does not say the name of the host: %v", err)
	}
	want, err := fsinfo.First(fsinfo.Point{Time: info.Time, Change: 1, Writer: fsinfo.NewID(), Attempt: fsinfo.NewID(),
		Label: host + "/" + strconv.Itoa(os.Getpid()), Active: info.Active})
	if err != nil {
		t.Fatalf("setup: fsinfo.First: %v", err)
	}
	if info.Label != want.Label {
		t.Errorf("the first fsinfo has the label %q, want %q (ADR 0067 section 12, The label)", info.Label, want.Label)
	}
}

// TestCreateNeverShowsTheKey is test 31 of ADR 0067 section 13 and ADR 0062 section 8:
// after a success and after a failure at each step that follows the key file, neither
// output holds the key in any form. cr67Run looks after every other run of these tests.
func TestCreateNeverShowsTheKey(t *testing.T) {
	for _, tc := range []struct {
		name   string
		env    createEnv
		status int
	}{
		{"success", processCreateEnv(), 0},
		{"no strata-config", cr67FailAt(cr67Config), 1},
		{"no block", cr67FailAt("m/"), 1},
		{"no fsinfo", cr67FailAt(cr67Fsinfo), 1},
	} {
		for _, generate := range []bool{false, true} {
			base := t.TempDir()
			path := base + "/key"
			args := cr67Args(base+"/bucket", path)
			if generate {
				args = append(args, "--generate-key")
			} else {
				cr67PutKey(t, path, "shown")
			}
			got := cr67Run(t, t.Context(), tc.env, args...)
			if got.status != tc.status {
				t.Errorf("%s, generate %v = %d, want %d (%s). Its stderr:\n%s", tc.name, generate, got.status, tc.status, cr67StaysRef,
					got.stderr)
			}
			key := cr67KeyBytes(args)
			if len(key) != 32 {
				t.Errorf("%s, generate %v: the key file has %d bytes, want 32 (%s)", tc.name, generate, len(key), cr67StaysRef)
			}
			cr67WantNoKey(t, args, got, key)
		}
	}
}

// cr67Events is a list of what happened, in order, that several goroutines may write.
type cr67Events struct {
	mu   sync.Mutex
	list []string
}

func (e *cr67Events) add(what string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.list = append(e.list, what)
}

func (e *cr67Events) all() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.list)
}

// cr67Record is an env that records each write of the key file, each sync and each
// write to the store. onSync runs at each sync.
func cr67Record(events *cr67Events, onSync func()) createEnv {
	env := cr67EnvWith(cr67Hooks{onWrite: func(_ context.Context, key string) error {
		if strings.HasPrefix(key, "m/") {
			key = "the block"
		}
		events.add("store " + key)
		return nil
	}})
	write, sync := env.write, env.sync
	env.write = func(f *os.File, b []byte) (int, error) {
		events.add("write the key file")
		return write(f, b)
	}
	env.sync = func(f *os.File) error {
		info, err := f.Stat()
		switch {
		case err != nil:
			return err
		case info.IsDir():
			events.add("sync the directory")
		default:
			events.add("sync the key file")
		}
		onSync()
		return sync(f)
	}
	return env
}

// TestCreateWarnsBeforeItMakesAnything is ADR 0067 section 6 and ADR 0073 section 6:
// the warning is exact, is one Write, and comes before the key file, before a missing
// directory of the bucket and before the first write to the store. That it is not due
// for a plain filesystem, for none and without the flag is in TestCreateMakesAFilesystem.
func TestCreateWarnsBeforeItMakesAnything(t *testing.T) {
	for _, generate := range []bool{false, true} {
		t.Run(fmt.Sprintf("generate %v", generate), func(t *testing.T) {
			base := t.TempDir()
			dir, path := base+"/bucket", base+"/key"
			args := cr67Args(dir, path, "--compression", "deflate")
			if generate {
				args = append(args, "--generate-key")
			} else {
				cr67PutKey(t, path, "warned")
			}
			before := cr67Tree(t, base)
			events := &cr67Events{}
			var stdout bytes.Buffer
			stderr := &cr67Writer{on: func(p []byte) error {
				if !strings.Contains(string(p), "Without compression") {
					return nil
				}
				events.add("warn")
				if string(p) != cr67Warning {
					t.Errorf("the Write of the warning holds\n  %q\nwant it alone and whole\n  %q\n(%s)", p, cr67Warning, cr67WarningRef)
				}
				if now := cr67Tree(t, base); len(now) != len(before) {
					t.Errorf("at the warning, the files are %q, want nothing made yet (%s)", now, cr67WarningRef)
				}
				return nil
			}}
			status := cr67RunTo(t, t.Context(), cr67Record(events, func() {}), &stdout, stderr, args...)
			got := flags49Result{status, stdout.String(), stderr.buf.String()}
			c := cr67Defaults(dir, path)
			c.compression, c.warning = seal.CompressionDeflate, true
			cr67WantCreated(t, "strata create --compression deflate", cr67WarningRef, got, c)
			cr67WantNoKey(t, args, got, cr67ReadFile(t, path))
			want := []string{"warn", "store strata-config", "store the block", "store fsinfo"}
			if generate {
				want = slices.Insert(want, 1, "write the key file", "sync the key file", "sync the directory")
			}
			if all := events.all(); !slices.Equal(all, want) {
				t.Errorf("the run did %q, want %q (%s)", all, want, cr67WarningRef)
			}
		})
	}
}

// TestCreateWarnsWithResume is ADR 0067 section 6: with --resume the warning is due if
// --compression deflate is given, and not without the flag, although the filesystem
// that is finished compresses.
func TestCreateWarnsWithResume(t *testing.T) {
	base := t.TempDir()
	dir, path := base+"/bucket", cr67PutKey(t, base+"/key", "warned")
	cr67Make(t, dir, path, "--compression", "deflate")
	c := cr67Defaults(dir, path)
	c.compression = seal.CompressionDeflate
	for _, due := range []bool{true, false} {
		cr67Remove(t, dir+"/"+cr67Fsinfo)
		c.warning = due
		args := cr67Args(dir, path, "--resume")
		if due {
			args = append(args, "--compression", "deflate")
		}
		cr67WantCreated(t, fmt.Sprintf("strata create %q", args[4:]), cr67WarningRef, cr67Run(t, t.Context(), processCreateEnv(), args...), c)
	}
}

// TestCreateStopsIfTheWarningCannotBePrinted is text 27 of ADR 0067 section 6: standard
// error fails only for the write that holds the warning, and nothing is made.
func TestCreateStopsIfTheWarningCannotBePrinted(t *testing.T) {
	for _, generate := range []bool{false, true} {
		base := t.TempDir()
		path := base + "/key"
		args := cr67Args(base+"/bucket", path, "--compression", "deflate")
		if generate {
			args = append(args, "--generate-key")
		} else {
			cr67PutKey(t, path, "warned")
		}
		before := cr67Tree(t, base)
		var stdout bytes.Buffer
		stderr := &cr67Writer{on: func(p []byte) error {
			if strings.Contains(string(p), "Without compression") {
				return errors.New("injected write failure")
			}
			return nil
		}}
		status := cr67RunTo(t, t.Context(), processCreateEnv(), &stdout, stderr, args...)
		got := flags49Result{status, stdout.String(), stderr.buf.String()}
		what := fmt.Sprintf("a warning that cannot be printed, generate %v", generate)
		cr67WantStop(t, what, cr67WarningRef, got, 1, "",
			"the warning about compression could not be printed, so nothing was created: injected write failure")
		cr67WantSame(t, what, cr67WarningRef, base, before)
	}
}

// TestCreateSyncsTheKeyFileBeforeItMakesAnythingElse is property 19 of ADR 0062 section
// 14: the key file is synced, then its directory, and only then the missing directory
// of the bucket is made and the store is written.
func TestCreateSyncsTheKeyFileBeforeItMakesAnythingElse(t *testing.T) {
	const ref = "ADR 0062 section 14, property 19; ADR 0067 section 6, The order of steps"
	base := t.TempDir()
	dir, path := base+"/bucket", base+"/key"
	events := &cr67Events{}
	env := cr67Record(events, func() {
		if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("at a sync of step 4, Lstat of the directory of the bucket gives %v, want that it is not made yet (%s)", err, ref)
		}
	})
	got := cr67Run(t, t.Context(), env, cr67Args(dir, path, "--generate-key")...)
	cr67WantCreated(t, "strata create --generate-key", ref, got, cr67Defaults(dir, path))
	want := []string{"write the key file", "sync the key file", "sync the directory", "store strata-config", "store the block",
		"store fsinfo"}
	if all := events.all(); !slices.Equal(all, want) {
		t.Errorf("the run did %q, want %q (%s)", all, want, ref)
	}
}

// TestCreateSaysThatTheKeyFileStays is ADR 0067 section 6, A key file is never called
// useless: what follows an error after this run made its key file, for the errors that
// match neither ErrConfigStored nor ErrConfigTaken. The way on is the same command
// without --generate-key. TestCreateInterrupted has the errors that match the first.
func TestCreateSaysThatTheKeyFileStays(t *testing.T) {
	t.Run("the directory cannot be made", func(t *testing.T) {
		base := t.TempDir()
		dir, path := cr67Link(t, base+"/nowhere", base+"/bucket"), base+"/key"
		const what = "strata create --generate-key in a link that leads nowhere"
		got := cr67Run(t, t.Context(), processCreateEnv(), cr67Args(dir, path, "--generate-key")...)
		cr67WantStopLike(t, what, cr67StaysRef, got, "local:"+dir+": the directory could not be made: ", cr67Stays(path)+cr67UseAgain)
		cr67WantKeyFile(t, what, cr67StaysRef, path)
		cr67WantGone(t, what, cr67StaysRef, base+"/nowhere")
	})
	// second changes what the second env.open does, which is the one after step 5.
	second := func(open func(st store.Store) (store.Store, error)) createEnv {
		env := processCreateEnv()
		first, calls := env.open, 0
		env.open = func(ref bucketRef, source bucketFlags) (store.Store, error) {
			calls++
			st, err := first(ref, source)
			if calls != 2 || err != nil {
				return st, err
			}
			return open(st)
		}
		return env
	}
	t.Run("a refusal after step 5", func(t *testing.T) {
		base := t.TempDir()
		dir, path := base+"/bucket", base+"/key"
		env := second(func(st store.Store) (store.Store, error) {
			return st, st.Put(context.Background(), "notes.txt", []byte("x"))
		})
		const what = "strata create --generate-key in a directory that somebody uses at once"
		got := cr67Run(t, t.Context(), env, cr67Args(dir, path, "--generate-key")...)
		cr67WantStop(t, what, cr67StaysRef, got, 1, "", "local:"+dir+
			` holds no strata filesystem, but it holds "notes.txt", which strata did not write`+cr67Stays(path)+cr67UseAgain)
		cr67WantKeyFile(t, what, cr67StaysRef, path)
		cr67WantGone(t, what, cr67StaysRef, dir+"/"+cr67Config)
	})
	t.Run("the strata-config of another key after step 5", func(t *testing.T) {
		base := t.TempDir()
		dir, path := base+"/bucket", base+"/key"
		other, err := seal.NewKeyedConfig(1048576, seal.CompressionNone, cr67SealKey(t, cr67KeyOf("another run")))
		if err != nil {
			t.Fatalf("setup: seal.NewKeyedConfig: %v", err)
		}
		env := second(func(st store.Store) (store.Store, error) {
			return st, st.Put(context.Background(), cr67Config, other)
		})
		// The judgement after step 5 has the key, so it compares it, and does not say that
		// no key file was made.
		const what = "strata create --generate-key where a strata-config of another key appears before step 5 ends"
		got := cr67Run(t, t.Context(), env, cr67Args(dir, path, "--generate-key")...)
		cr67WantStop(t, what, cr67StaysRef, got, 1, "", "local:"+dir+": "+policy.ErrKeyMismatch.Error()+cr67Stays(path)+cr67UseAgain)
		cr67WantKeyFile(t, what, cr67StaysRef, path)
		if b := cr67ReadFile(t, dir+"/"+cr67Config); !bytes.Equal(b, other) {
			t.Errorf("%s changed the strata-config that is there (%s)", what, cr67StaysRef)
		}
	})
	t.Run("a second open that fails", func(t *testing.T) {
		base := t.TempDir()
		dir, path := base+"/bucket", base+"/key"
		env := second(func(store.Store) (store.Store, error) { return nil, errors.New("injected open failure") })
		const what = "strata create --generate-key whose second open fails"
		got := cr67Run(t, t.Context(), env, cr67Args(dir, path, "--generate-key")...)
		cr67WantStop(t, what, cr67StaysRef, got, 1, "", "bucket: injected open failure"+cr67Stays(path)+cr67UseAgain)
		cr67WantKeyFile(t, what, cr67StaysRef, path)
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Errorf("%s: the directory of step 5 is gone (%v), want that it stays (ADR 0067 section 6)", what, err)
		}
		got = cr67Run(t, t.Context(), processCreateEnv(), cr67Args(dir, path)...)
		cr67WantCreated(t, "the way on after "+what, cr67StaysRef, got, cr67Defaults(dir, path))
	})
	t.Run("a store without conditional writes", func(t *testing.T) {
		base := t.TempDir()
		dir, path := base+"/bucket", base+"/key"
		env := cr67EnvWith(cr67Hooks{conditional: store.ErrUnsupported})
		const what = "strata create --generate-key on a store that answers 501"
		got := cr67Run(t, t.Context(), env, cr67Args(dir, path, "--generate-key")...)
		cr67WantStop(t, what, cr67StaysRef, got, 1, "", "local:"+dir+": the store does not support conditional writes, so nothing was "+
			`written; see "strata --check" and --allow-unconditional-root`+cr67Stays(path)+cr67UseAgain)
		cr67WantKeyFile(t, what, cr67StaysRef, path)
		got = cr67Run(t, t.Context(), env, cr67Args(dir, path, "--allow-unconditional-root")...)
		cr67WantCreated(t, "strata create --allow-unconditional-root on a store that answers 501", cr67StaysRef, got, cr67Defaults(dir, path))
	})
	t.Run("the strata-config of another run", func(t *testing.T) {
		base := t.TempDir()
		dir, path := base+"/bucket", base+"/key"
		other, err := seal.NewKeyedConfig(1048576, seal.CompressionNone, cr67SealKey(t, cr67KeyOf("another run")))
		if err != nil {
			t.Fatalf("setup: seal.NewKeyedConfig: %v", err)
		}
		env := cr67EnvWith(cr67Hooks{onWrite: func(_ context.Context, key string) error {
			if key == cr67Config {
				if err := os.WriteFile(dir+"/"+key, other, 0o644); err != nil {
					t.Errorf("setup: WriteFile: %v", err)
				}
			}
			return nil
		}})
		const what = "strata create --generate-key beside another run"
		got := cr67Run(t, t.Context(), env, cr67Args(dir, path, "--generate-key")...)
		cr67WantStop(t, what, cr67StaysRef, got, 1, "", "local:"+dir+": another run of strata create has written strata-config, so this "+
			`run stopped and wrote nothing; if no other run is active, finish that creation with "strata create --resume", and for an `+
			"encrypted filesystem with the key file of that run"+cr67Stays(path))
		cr67WantKeyFile(t, what, cr67StaysRef, path)
		if b := cr67ReadFile(t, dir+"/"+cr67Config); !bytes.Equal(b, other) {
			t.Errorf("%s changed the strata-config of the other run (%s)", what, cr67StaysRef)
		}
	})
}

// TestCreateRefusesABucketThatIsNotEmpty is property 9 of ADR 0062 section 14: status
// 1, the exact text of ADR 0067 section 6, an unchanged bucket, and no key file.
func TestCreateRefusesABucketThatIsNotEmpty(t *testing.T) {
	const (
		foreign = ` holds no strata filesystem, but it holds "photos/a.jpg", which strata did not write`
		format2 = ` holds a strata filesystem of bucket format 2, and this release reads format 3; make a new filesystem in another, ` +
			`empty bucket with "strata create", and copy the files into it as the README says`
		whole = ` already holds a strata filesystem, so nothing was created; mount it to use it`
		keyed = ` already holds a strata-config, so no key file was made; if a creation was interrupted here, finish it with ` +
			`"strata create --resume" and its key file, without --generate-key; if none was, strata-config was copied from another filesystem`
		plain = ` already holds the strata-config of a filesystem that is not encrypted, so no key file was made`
	)
	alone := func(t *testing.T, dir string) {
		for _, name := range []string{"/m", "/" + cr67Fsinfo} {
			cr67Remove(t, dir+name)
		}
	}
	for _, tc := range []struct {
		name      string
		setup     func(t *testing.T, dir, key string)
		text      string
		onlyNewer bool // the text is only for --generate-key
	}{
		{"a foreign object", func(t *testing.T, dir, _ string) { cmd46Put(t, dir, "photos/a.jpg", []byte("x")) }, foreign, false},
		{"a root pointer", func(t *testing.T, dir, _ string) { cmd46Put(t, dir, "root", []byte("x")) }, format2, false},
		{"a whole encrypted filesystem", func(t *testing.T, dir, key string) { cr67Make(t, dir, key) }, whole, false},
		{"a whole plain filesystem", func(t *testing.T, dir, _ string) { cr67Make(t, dir, "") }, whole, false},
		{"an encrypted strata-config alone", func(t *testing.T, dir, key string) {
			cr67Make(t, dir, key)
			alone(t, dir)
		}, keyed, true},
		{"a plain strata-config alone", func(t *testing.T, dir, _ string) {
			cr67Make(t, dir, "")
			alone(t, dir)
		}, plain, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			dir, key := base+"/bucket", cr67PutKey(t, base+"/key", "refused")
			tc.setup(t, dir, key)
			before := cr67Tree(t, base)
			runs := [][]string{cr67Args(dir, base+"/new", "--generate-key")}
			if !tc.onlyNewer {
				runs = append(runs, cr67Args(dir, key), cr67Args(dir, ""))
			}
			for _, args := range runs {
				what := fmt.Sprintf("strata create %q in a bucket with %s", args[2:], tc.name)
				got := cr67Run(t, t.Context(), processCreateEnv(), args...)
				cr67WantStop(t, what, cr67JudgeRef, got, 1, "", "local:"+dir+tc.text)
				cr67WantSame(t, what, cr67JudgeRef, base, before)
			}
		})
	}
}

// TestCreateResumes is property 20 of ADR 0062 section 14: --resume finishes a creation
// that was cut before its block or before its fsinfo, with the strata-config that is
// there. The owner is that of the run with --resume (ADR 0067 section 6).
func TestCreateResumes(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		for _, cut := range []string{"m/", cr67Fsinfo} {
			t.Run(fmt.Sprintf("encrypted %v, cut before %s", encrypted, cut), func(t *testing.T) {
				base := t.TempDir()
				dir, path := base+"/bucket", ""
				if encrypted {
					path = cr67PutKey(t, base+"/key", "resumed")
				}
				what := "a creation that is cut before " + cut
				got := cr67Run(t, t.Context(), cr67FailAt(cut), cr67Args(dir, path, "--chunk-size", "64")...)
				if cut == cr67Fsinfo {
					cr67WantStop(t, what, cr67ResumeRef, got, 1, "", "local:"+dir+cr67FsinfoLost+"injected store failure")
				} else {
					cr67WantStopLike(t, what, cr67ResumeRef, got, "local:"+dir+cr67BlockLost, "")
				}
				config := cr67ReadFile(t, dir+"/"+cr67Config)

				c := cr67Defaults(dir, path)
				c.maxChunk, c.uid, c.gid = 65536, 7, 8
				got = cr67Run(t, t.Context(), processCreateEnv(), cr67Args(dir, path, "--resume", "--uid", "7", "--gid", "8")...)
				cr67WantCreated(t, "--resume after "+what, cr67ResumeRef, got, c)
				if !bytes.Equal(cr67ReadFile(t, dir+"/"+cr67Config), config) {
					t.Errorf("--resume after %s changed strata-config, want the one that was there (%s)", what, cr67ResumeRef)
				}
			})
		}
	}
}

// TestCreateResumesNothing is text 8 of ADR 0067 section 6: an empty bucket, and a
// directory that does not exist and is not made.
func TestCreateResumesNothing(t *testing.T) {
	for _, exists := range []bool{true, false} {
		base := t.TempDir()
		dir, path := base+"/bucket", cr67PutKey(t, base+"/key", "nothing")
		if exists {
			cr67Mkdir(t, dir)
		}
		before := cr67Tree(t, base)
		for _, args := range [][]string{cr67Args(dir, "", "--resume"), cr67Args(dir, path, "--resume")} {
			what := fmt.Sprintf("strata create %q, where the directory exists: %v", args[2:], exists)
			got := cr67Run(t, t.Context(), processCreateEnv(), args...)
			cr67WantStop(t, what, cr67ResumeRef, got, 1, "",
				"local:"+dir+" holds nothing, so there is no creation to resume; leave out --resume to make a filesystem")
			cr67WantSame(t, what, cr67ResumeRef, base, before)
		}
	}
}

// TestCreateEscapesItsErrors is ADR 0051 section 6 and ADR 0067 section 6, The log: the
// name of the store stands in an error without quotes, and a character outside
// printable ASCII in it reaches standard error only as a Go escape, on one line.
func TestCreateEscapesItsErrors(t *testing.T) {
	const ref = "ADR 0051 section 6; ADR 0067 section 6, The log"
	for _, exists := range []bool{false, true} {
		base := t.TempDir()
		dir := base + "/b\u00fccket\nstrata: " + string(rune(0x1b)) + "[31m"
		if exists {
			cr67Mkdir(t, dir)
		}
		before := cr67Tree(t, base)
		what := fmt.Sprintf("--resume with a bucket whose name is not ASCII, where the directory exists: %v", exists)
		got := cr67Run(t, t.Context(), processCreateEnv(), cr67Args(dir, "", "--resume")...)
		cr67WantStop(t, what, ref, got, 1, "", "local:"+base+`/b\u00fccket\nstrata: \x1b[31m`+
			" holds nothing, so there is no creation to resume; leave out --resume to make a filesystem")
		cr67WantSame(t, what, ref, base, before)
	}
}

// cr67StdLogMark is a text that no output of a run may hold.
const cr67StdLogMark = "CR67MARKER-h4Lm"

// TestCreateRoutesTheStandardLogger is ADR 0067 section 6, The log, and ADR 0059
// sections 2 and 3: a line that a Go library logs during a run becomes the warning that
// shows none of its text, and after the run the standard logger is as it was, whether
// the run made a filesystem or not.
func TestCreateRoutesTheStandardLogger(t *testing.T) {
	const ref = "ADR 0067 section 6, The log; ADR 0059 sections 2 and 3"
	s059SaveStdLog(t)
	var own bytes.Buffer
	const flags, prefix = log.LstdFlags | log.Lmicroseconds, "own: "
	log.SetOutput(&own)
	log.SetFlags(flags)
	log.SetPrefix(prefix)

	source := regexp.MustCompile(` source=create_command_test\.go:[0-9]+$`)
	for _, status := range []int{0, 1} {
		dir := cr67Mkdir(t, t.TempDir()+"/bucket")
		env := processCreateEnv()
		open := env.open
		env.open = func(ref bucketRef, flags bucketFlags) (store.Store, error) {
			log.Print(cr67StdLogMark)
			if status == 1 {
				return nil, errors.New("injected open failure")
			}
			return open(ref, flags)
		}
		what := fmt.Sprintf("a run with status %d in which a library logs a line", status)
		got := cr67Run(t, t.Context(), env, cr67Args(dir, "")...)
		if got.status != status {
			t.Errorf("%s = %d (%s). Its stderr:\n%s", what, got.status, ref, got.stderr)
		}
		if strings.Contains(got.stdout+got.stderr, cr67StdLogMark) {
			t.Errorf("%s printed the text of that line, want none of it shown (%s). Its stderr:\n%s", what, ref, got.stderr)
		}
		var warnings []string
		for _, line := range strings.Split(got.stderr, "\n") {
			if strings.Contains(line, `msg="`+s059Message+`"`) {
				warnings = append(warnings, line)
			}
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "level=WARN") || !source.MatchString(warnings[0]) {
			t.Errorf("%s: the warnings are %q, want one with level=WARN and the source in this file (%s). Its stderr:\n%s", what, warnings,
				ref, got.stderr)
		}
		if log.Writer() != &own || log.Flags() != flags || log.Prefix() != prefix {
			t.Errorf("%s: after it the standard logger has another output, or the flags %d and the prefix %q, want it as before with %d and %q (%s)",
				what, log.Flags(), log.Prefix(), flags, prefix, ref)
		}
		if own.Len() != 0 {
			t.Errorf("%s wrote %q to the output that the standard logger had before, want nothing (%s)", what, own.String(), ref)
		}
	}
}

// TestCreateWithAPlantedConfig is property 20 of ADR 0062 section 14: a strata-config
// of another filesystem alone in the bucket. With its key file it is refused without
// --resume, and --resume accepts it. With another key file both are refused.
func TestCreateWithAPlantedConfig(t *testing.T) {
	base := t.TempDir()
	key, other := cr67PutKey(t, base+"/key", "planted"), cr67PutKey(t, base+"/other", "not planted")
	cr67Make(t, base+"/from", key)
	config := cr67ReadFile(t, base+"/from/"+cr67Config)
	dir := cr67Mkdir(t, base+"/bucket")
	cr67WriteFile(t, dir+"/"+cr67Config, config, 0o644)
	before := cr67Tree(t, base)
	for _, tc := range []struct {
		args []string
		text string
	}{
		{cr67Args(dir, key), "local:" + dir + " holds a strata-config that was made with this key, and no other object; if a creation was " +
			`interrupted here, finish it with "strata create --resume", or delete strata-config with a tool of the store and start again; ` +
			"if none was, strata-config was copied from another filesystem"},
		{cr67Args(dir, other), "local:" + dir + ": " + policy.ErrKeyMismatch.Error()},
		{cr67Args(dir, other, "--resume"), "local:" + dir + ": " + policy.ErrKeyMismatch.Error()},
	} {
		what := fmt.Sprintf("strata create %q beside a planted strata-config", tc.args[2:])
		cr67WantStop(t, what, cr67ResumeRef, cr67Run(t, t.Context(), processCreateEnv(), tc.args...), 1, "", tc.text)
		cr67WantSame(t, what, cr67ResumeRef, base, before)
	}
	got := cr67Run(t, t.Context(), processCreateEnv(), cr67Args(dir, key, "--resume")...)
	cr67WantCreated(t, "--resume with a planted strata-config and its key", cr67ResumeRef, got, cr67Defaults(dir, key))
	if !bytes.Equal(cr67ReadFile(t, dir+"/"+cr67Config), config) {
		t.Errorf("--resume changed the planted strata-config (%s)", cr67ResumeRef)
	}
}

// TestCreateResumesWithOtherFlags is texts 9 and 23 of ADR 0067 section 6: a
// --chunk-size or a --compression that differs from strata-config is refused, and one
// that is not given is not compared. One that is given with the value of the default is
// compared all the same. A refusal comes before the warning.
func TestCreateResumesWithOtherFlags(t *testing.T) {
	const (
		size = ": strata-config has a chunk size of 64 KiB, and --chunk-size asks for %d KiB; leave out --chunk-size to finish this creation"
		word = ": strata-config has compression %s, and --compression asks for %s; leave out --compression to finish this creation"
	)
	for _, tc := range []struct {
		name        string
		encrypted   bool
		made, asked string // the words of --compression
		compression seal.Compression
	}{
		{"plain, deflate", false, "deflate", "none", seal.CompressionDeflate},
		{"plain, none", false, "none", "deflate", seal.CompressionNone},
		{"encrypted, none", true, "none", "deflate", seal.CompressionNone},
		{"encrypted, deflate", true, "deflate", "none", seal.CompressionDeflate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			dir, path := base+"/bucket", ""
			if tc.encrypted {
				path = cr67PutKey(t, base+"/key", "flags")
			}
			cr67Make(t, dir, path, "--chunk-size", "64", "--compression", tc.made)
			cr67Remove(t, dir+"/"+cr67Fsinfo)
			before := cr67Tree(t, base)
			for _, run := range []struct {
				extra []string
				text  string
			}{
				{[]string{"--chunk-size", "128"}, fmt.Sprintf(size, 128)},
				{[]string{"--chunk-size", "1024"}, fmt.Sprintf(size, 1024)},
				{[]string{"--compression", tc.asked}, fmt.Sprintf(word, tc.made, tc.asked)},
				{[]string{"--chunk-size", "128", "--compression", tc.asked}, fmt.Sprintf(size, 128)},
			} {
				what := fmt.Sprintf("strata create --resume %q", run.extra)
				got := cr67Run(t, t.Context(), processCreateEnv(), append(cr67Args(dir, path, "--resume"), run.extra...)...)
				cr67WantStop(t, what, cr67ResumeRef, got, 1, "", "local:"+dir+run.text)
				cr67WantSame(t, what, cr67ResumeRef, base, before)
			}
			c := cr67Defaults(dir, path)
			c.maxChunk, c.compression = 65536, tc.compression
			for i, extra := range [][]string{nil, {"--chunk-size", "0"}, {"--chunk-size", "64", "--compression", tc.made}} {
				if i > 0 {
					cr67Remove(t, dir+"/"+cr67Fsinfo)
				}
				c.warning = tc.encrypted && slices.Contains(extra, "deflate")
				got := cr67Run(t, t.Context(), processCreateEnv(), append(cr67Args(dir, path, "--resume"), extra...)...)
				cr67WantCreated(t, fmt.Sprintf("strata create --resume %q", extra), cr67ResumeRef, got, c)
			}
		})
	}
}

// cr67Put copies one object from a bucket to another.
func cr67Put(t *testing.T, name, from, to string) {
	t.Helper()
	cr67WriteFile(t, to+"/"+name, cr67ReadFile(t, from+"/"+name), 0o644)
}

// cr67Swap stores one more point in the filesystem in dir.
func cr67Swap(t *testing.T, dir string, key []byte) {
	t.Helper()
	v, err := cr67OpenWith(t, dir, key)
	if err != nil {
		t.Fatalf("setup: Open of %q: %v", dir, err)
	}
	if err := v.Swap(t.Context(), v.Info().Active, 2); err != nil {
		t.Fatalf("setup: Swap in %q: %v", dir, err)
	}
}

// TestSubstitutedObjects is property 10 of ADR 0062 section 14, on filesystems that
// strata create made: what volume.Open gives after objects of the bucket were replaced.
// ours and mate have the same key file, theirs has another one, and plain has none.
func TestSubstitutedObjects(t *testing.T) {
	ourKey, theirKey := cr67KeyOf("ours"), cr67KeyOf("theirs")
	type open struct {
		name string
		key  []byte
		err  error // nil if Open must succeed
	}
	for _, tc := range []struct {
		name    string
		change  func(t *testing.T, base string) // changes the bucket base/ours
		opens   []open
		epoch   uint64 // of what opens
		missing bool   // the root directory is not in the bucket
	}{
		{"strata-config of a plain one", func(t *testing.T, base string) { cr67Put(t, cr67Config, base+"/plain", base+"/ours") }, []open{
			{"with the key", ourKey, policy.ErrKeyNotUsed},
			{"without a key", nil, seal.ErrOtherConfig},
		}, 1, false},
		{"the whole bucket, by a plain one", func(t *testing.T, base string) {
			cr67Remove(t, base+"/ours")
			if err := os.CopyFS(base+"/ours", os.DirFS(base+"/plain")); err != nil {
				t.Fatalf("setup: CopyFS: %v", err)
			}
		}, []open{
			{"with the key", ourKey, policy.ErrKeyNotUsed},
			{"without a key", nil, nil},
		}, 1, false},
		{"max-chunk", func(t *testing.T, base string) {
			config := cr67ReadFile(t, base+"/ours/"+cr67Config)
			from, to := []byte("max-chunk 1048576\n"), []byte("max-chunk 2097152\n")
			if n := bytes.Count(config, from); n != 1 {
				t.Fatalf("setup: strata-config holds %q %d times, want once", from, n)
			}
			cr67WriteFile(t, base+"/ours/"+cr67Config, bytes.Replace(config, from, to, 1), 0o644)
		}, []open{{"with the key", ourKey, policy.ErrKeyMismatch}}, 1, false},
		{"strata-config of another one with the same key", func(t *testing.T, base string) {
			cr67Put(t, cr67Config, base+"/mate", base+"/ours")
		}, []open{{"with the key", ourKey, seal.ErrOtherConfig}}, 1, false},
		{"fsinfo of another one with the same key", func(t *testing.T, base string) {
			cr67Put(t, cr67Fsinfo, base+"/mate", base+"/ours")
		}, []open{{"with the key", ourKey, seal.ErrOtherConfig}}, 1, false},
		{"both of another one with the same key", func(t *testing.T, base string) {
			cr67Put(t, cr67Config, base+"/mate", base+"/ours")
			cr67Put(t, cr67Fsinfo, base+"/mate", base+"/ours")
		}, []open{{"with the key", ourKey, nil}}, 1, true},
		{"both of another one with another key", func(t *testing.T, base string) {
			cr67Put(t, cr67Config, base+"/theirs", base+"/ours")
			cr67Put(t, cr67Fsinfo, base+"/theirs", base+"/ours")
		}, []open{
			{"with the key of the other", theirKey, nil},
			{"with the key", ourKey, policy.ErrKeyMismatch},
		}, 1, true},
		// The last two are not found, which ADR 0062 section 7 says.
		{"fsinfo, by an earlier one", func(t *testing.T, base string) {
			earlier := cr67ReadFile(t, base+"/ours/"+cr67Fsinfo)
			cr67Swap(t, base+"/ours", ourKey)
			if bytes.Equal(cr67ReadFile(t, base+"/ours/"+cr67Fsinfo), earlier) {
				t.Fatal("setup: Swap changed no fsinfo")
			}
			cr67WriteFile(t, base+"/ours/"+cr67Fsinfo, earlier, 0o644)
		}, []open{{"with the key", ourKey, nil}}, 1, false},
		{"fsinfo of a copy that went on", func(t *testing.T, base string) {
			if err := os.CopyFS(base+"/copy", os.DirFS(base+"/ours")); err != nil {
				t.Fatalf("setup: CopyFS: %v", err)
			}
			cr67Swap(t, base+"/copy", ourKey)
			cr67Put(t, cr67Fsinfo, base+"/copy", base+"/ours")
		}, []open{{"with the key", ourKey, nil}}, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			cr67WriteFile(t, base+"/our-key", ourKey, 0o600)
			cr67WriteFile(t, base+"/their-key", theirKey, 0o600)
			cr67Make(t, base+"/ours", base+"/our-key")
			cr67Make(t, base+"/mate", base+"/our-key")
			cr67Make(t, base+"/theirs", base+"/their-key")
			cr67Make(t, base+"/plain", "")
			tc.change(t, base)
			for _, o := range tc.opens {
				what := "Open " + o.name + " after a change of " + tc.name
				v, err := cr67OpenWith(t, base+"/ours", o.key)
				if o.err != nil {
					if !errors.Is(err, o.err) {
						t.Errorf("%s: %v, want an error that matches %q (%s)", what, err, o.err, cr67SubstRef)
					}
					continue
				}
				if err != nil {
					t.Errorf("%s: %v, want success (%s)", what, err, cr67SubstRef)
					continue
				}
				if v.Info().Epoch != tc.epoch {
					t.Errorf("%s: the epoch is %d, want %d (%s)", what, v.Info().Epoch, tc.epoch, cr67SubstRef)
				}
				_, err = cr67Root(t, base+"/ours", v)
				if tc.missing && !errors.Is(err, block.ErrMissing) {
					t.Errorf("%s: RootDirectory gives %v, want an error that matches block.ErrMissing (%s)", what, err, cr67SubstRef)
				} else if !tc.missing && err != nil {
					t.Errorf("%s: RootDirectory gives %v, want the root directory (%s)", what, err, cr67SubstRef)
				}
			}
		})
	}
}

// TestCreateInterrupted is test 46 of ADR 0067 section 13: the context ends at each
// step of a run with --generate-key. The status is 1, the text is the one of section 6,
// the key file is there and whole or was never made, and the way on that the text names
// makes a filesystem that opens.
func TestCreateInterrupted(t *testing.T) {
	const (
		nothing    = ": the creation was interrupted, and nothing was written; run the command again: context canceled"
		notStored  = ": strata-config was not stored; run the command again: context canceled"
		fsinfoText = cr67FsinfoLost + "context canceled"
	)
	atWrite := func(prefix string) func(cancel context.CancelFunc) createEnv {
		return func(cancel context.CancelFunc) createEnv {
			return cr67EnvWith(cr67Hooks{onWrite: func(ctx context.Context, key string) error {
				if !strings.HasPrefix(key, prefix) {
					return nil
				}
				cancel()
				if err := ctx.Err(); err != nil {
					return err
				}
				return context.Canceled // a block can have a context of its own (ADR 0063 section 9)
			}})
		}
	}
	atSync := func(cancel context.CancelFunc) createEnv {
		env := processCreateEnv()
		sync := env.sync
		env.sync = func(f *os.File) error {
			cancel()
			return sync(f)
		}
		return env
	}
	untouched := func(context.CancelFunc) createEnv { return processCreateEnv() }
	for _, tc := range []struct {
		name     string
		exists   bool // the directory of the bucket
		deflate  bool
		first    bool // the context has ended before the run
		warning  bool // it ends in the Write of the warning
		env      func(cancel context.CancelFunc) createEnv
		text     string // after the name of the store
		sentence string // what is said of the key file after its first part
		made     bool   // the key file is made
		next     []string
	}{
		{"before the run", false, false, true, false, untouched, nothing, "", false, []string{"--generate-key"}},
		{"in the judgement", true, false, false, false, func(cancel context.CancelFunc) createEnv {
			return cr67EnvWith(cr67Hooks{onList: cancel})
		}, nothing, "", false, []string{"--generate-key"}},
		{"in the warning", false, true, false, true, untouched, nothing, "", false, []string{"--generate-key"}},
		{"in the sync of the key file", true, false, false, false, atSync, notStored, cr67UseAgain, true, nil},
		{"in the sync of the key file, without a directory", false, false, false, false, atSync, notStored, cr67UseAgain, true, nil},
		{"at strata-config", true, false, false, false, atWrite(cr67Config), notStored, cr67UseAgain, true, nil},
		{"at the block", true, false, false, false, atWrite("m/"), cr67BlockLost, cr67UseResume, true, []string{"--resume"}},
		{"at fsinfo", true, false, false, false, atWrite(cr67Fsinfo), fsinfoText, cr67UseResume, true, []string{"--resume"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			dir, path := base+"/bucket", base+"/key"
			if tc.exists {
				cr67Mkdir(t, dir)
			}
			c := cr67Defaults(dir, path)
			var extra []string
			warning := ""
			if tc.deflate {
				extra, warning = []string{"--compression", "deflate"}, cr67Warning
				c.compression, c.warning = seal.CompressionDeflate, true
			}
			before := cr67Tree(t, base)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.first {
				cancel()
			}
			var stdout bytes.Buffer
			stderr := &cr67Writer{on: func(p []byte) error {
				if tc.warning && strings.Contains(string(p), "Without compression") {
					cancel()
				}
				return nil
			}}
			what := "strata create --generate-key whose context ends " + tc.name
			args := cr67Args(dir, path, append([]string{"--generate-key"}, extra...)...)
			status := cr67RunTo(t, ctx, tc.env(cancel), &stdout, stderr, args...)
			got := flags49Result{status, stdout.String(), stderr.buf.String()}
			cr67WantNoKey(t, args, got, cr67KeyBytes(args))

			said := ""
			if tc.made {
				said = cr67Stays(path) + tc.sentence
				cr67WantKeyFile(t, what, cr67InterruptRef, path)
			} else {
				cr67WantSame(t, what, cr67InterruptRef, base, before)
			}
			if tc.text == cr67BlockLost {
				cr67WantStopLike(t, what, cr67InterruptRef, got, "local:"+dir+tc.text, said)
			} else {
				cr67WantStop(t, what, cr67InterruptRef, got, 1, warning, "local:"+dir+tc.text+said)
			}

			got = cr67Run(t, t.Context(), processCreateEnv(), cr67Args(dir, path, append(slices.Clone(tc.next), extra...)...)...)
			cr67WantCreated(t, "the way on after "+what, cr67InterruptRef, got, c)
		})
	}
}

// TestCreateFinishesStep5AfterAnInterrupt is ADR 0067 section 6, An interrupt: steps 4
// and 5 are not interrupted. The context ends in the sync of the key file, and the store
// that step 5 opens refuses every read whose context has ended. The judgement of step 5
// ends all the same, and the next step says text 13.
func TestCreateFinishesStep5AfterAnInterrupt(t *testing.T) {
	base := t.TempDir()
	dir, path := base+"/bucket", base+"/key"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	env := processCreateEnv()
	open, sync := env.open, env.sync
	opened := 0
	env.open = func(ref bucketRef, source bucketFlags) (store.Store, error) {
		st, err := open(ref, source)
		if err != nil {
			return nil, err
		}
		opened++
		return cr67CtxStore{st}, nil
	}
	env.sync = func(f *os.File) error {
		cancel()
		return sync(f)
	}
	const what = "strata create --generate-key whose context ends before a judgement on a store that obeys it"
	got := cr67Run(t, ctx, env, cr67Args(dir, path, "--generate-key")...)
	cr67WantStop(t, what, cr67InterruptRef, got, 1, "", "local:"+dir+
		": strata-config was not stored; run the command again: context canceled"+cr67Stays(path)+cr67UseAgain)
	if opened != 1 {
		t.Errorf("%s opened the bucket %d times after it existed, want once (ADR 0067 section 12)", what, opened)
	}
	cr67WantKeyFile(t, what, cr67InterruptRef, path)
	got = cr67Run(t, t.Context(), processCreateEnv(), cr67Args(dir, path)...)
	cr67WantCreated(t, "the way on after "+what, cr67InterruptRef, got, cr67Defaults(dir, path))
}

// TestCreateStopsAtASignal is test 46 of ADR 0067 section 13: SIGINT and SIGTERM to the
// process end the context of the run. The test asks for both signals first, so that a
// build that does not take them does not end the test program.
func TestCreateStopsAtASignal(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			taken := make(chan os.Signal, 4)
			signal.Notify(taken, syscall.SIGINT, syscall.SIGTERM)
			defer signal.Stop(taken)

			base := t.TempDir()
			dir, path := base+"/bucket", base+"/key"
			what := "strata create that gets " + sig.String()
			env := cr67EnvWith(cr67Hooks{onWrite: func(ctx context.Context, key string) error {
				if key != cr67Config {
					t.Errorf("%s wrote %q after the signal, want no write (%s)", what, key, cr67InterruptRef)
					return errors.New("a write after the signal")
				}
				if err := syscall.Kill(os.Getpid(), sig); err != nil {
					t.Errorf("setup: Kill: %v", err)
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(10 * time.Second):
					t.Errorf("%s: the context has not ended after 10 s (%s)", what, cr67InterruptRef)
					return errors.New("no signal arrived")
				}
			}})
			got := cr67Run(t, t.Context(), env, cr67Args(dir, path, "--generate-key")...)
			cr67WantStop(t, what, cr67InterruptRef, got, 1, "", "local:"+dir+
				": strata-config was not stored; run the command again: context canceled"+cr67Stays(path)+cr67UseAgain)
			cr67WantKeyFile(t, what, cr67InterruptRef, path)
		})
	}
}

// TestCreateWhoseResultCannotBePrinted is text 26 of ADR 0067 section 6: status 1, and
// the filesystem opens. After a new key file only the part that is always there follows.
func TestCreateWhoseResultCannotBePrinted(t *testing.T) {
	const ref = "ADR 0067 section 6, text 26; section 13, test 46"
	for _, mode := range []string{"plain", "a key file", "a new key file"} {
		t.Run(mode, func(t *testing.T) {
			base := t.TempDir()
			dir, path, said := base+"/bucket", base+"/key", ""
			var extra []string
			switch mode {
			case "plain":
				path = ""
			case "a key file":
				cr67PutKey(t, path, "unprinted")
			default:
				extra, said = []string{"--generate-key"}, cr67Stays(path)
			}
			args := cr67Args(dir, path, extra...)
			var stderr bytes.Buffer
			status := cr67RunTo(t, t.Context(), processCreateEnv(), cmd46NoWriter{}, &stderr, args...)
			got := flags49Result{status, "", stderr.String()}
			what := "strata create, " + mode + ", whose result cannot be printed"
			cr67WantStop(t, what, ref, got, 1, "", "local:"+dir+cr67Unprinted+"injected write failure"+said)
			cr67WantNoKey(t, args, got, cr67KeyBytes(args))
			cr67WantOpens(t, what, ref, dir, path)
		})
	}
}

// cr67ChildArgs is the environment variable that holds the arguments of runCreate, as
// JSON, for a child process of a test.
const cr67ChildArgs = "STRATA_CR67_CHILD_ARGS"

// cr67IfChild runs strata create and ends the process, if this is the child of a test.
// 10 is added to the status, so that the parent can tell a return of runCreate from the
// statuses 0, 1 and 2 of the test program itself.
func cr67IfChild(t *testing.T) {
	t.Helper()
	given := os.Getenv(cr67ChildArgs)
	if given == "" {
		return
	}
	var args []string
	if err := json.Unmarshal([]byte(given), &args); err != nil {
		t.Fatalf("setup: the arguments of the child: %v", err)
	}
	os.Exit(10 + runCreate(context.Background(), args, os.Stdout, os.Stderr, processCreateEnv()))
}

// cr67Child runs the calling test again as a child process, which runs strata create
// with args. A broken output is a pipe that nobody reads.
func cr67Child(t *testing.T, stdoutBroken, stderrBroken bool, args ...string) flags49Result {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("setup: os.Executable: %v", err)
	}
	given, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("setup: the arguments of the child: %v", err)
	}
	broken := func() *os.File {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatalf("setup: os.Pipe: %v", err)
		}
		t.Cleanup(func() { w.Close() })
		if err := r.Close(); err != nil {
			t.Fatalf("setup: closing the read end: %v", err)
		}
		return w
	}
	ctx, cancel := context.WithTimeout(t.Context(), flags49Bound)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), cr67ChildArgs+"="+string(given))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if stdoutBroken {
		cmd.Stdout = broken()
	}
	if stderrBroken {
		cmd.Stderr = broken()
	}
	err = cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() < 10 {
		t.Fatalf("the child that ran strata create %q ended with %v, want that runCreate returned, and no signal ended it (%s). Its "+
			"stderr:\n%s", args, err, cr67PipeRef, stderr.String())
	}
	got := flags49Result{exit.ExitCode() - 10, stdout.String(), stderr.String()}
	cr67WantNoKey(t, args, got, cr67KeyBytes(args))
	return got
}

// TestCreateIntoABrokenStdout is ADR 0067 section 6, A pipe that nobody reads: text 26
// on standard error with what is said of the key file, and the filesystem opens.
func TestCreateIntoABrokenStdout(t *testing.T) {
	cr67IfChild(t)
	base := t.TempDir()
	dir, path := base+"/bucket", base+"/key"
	got := cr67Child(t, true, false, cr67Args(dir, path, "--generate-key")...)
	const what = "strata create with a broken standard output"
	cr67WantStopLike(t, what, cr67PipeRef, got, "local:"+dir+cr67Unprinted, cr67Stays(path))
	cr67WantOpens(t, what, cr67PipeRef, dir, path)
}

// TestCreateIntoTwoBrokenPipes is ADR 0067 section 6, A pipe that nobody reads: only
// the status says that something went wrong, and the filesystem opens with its key file.
func TestCreateIntoTwoBrokenPipes(t *testing.T) {
	cr67IfChild(t)
	base := t.TempDir()
	dir, path := base+"/bucket", base+"/key"
	got := cr67Child(t, true, true, cr67Args(dir, path, "--generate-key")...)
	const what = "strata create with both outputs broken"
	if got.status != 1 {
		t.Errorf("%s = %d, want 1 (%s)", what, got.status, cr67PipeRef)
	}
	cr67WantOpens(t, what, cr67PipeRef, dir, path)
}

// TestCreateWarnsIntoABrokenStderr is ADR 0067 section 6, A pipe that nobody reads: a
// warning that is due cannot be printed, so nothing is created.
func TestCreateWarnsIntoABrokenStderr(t *testing.T) {
	cr67IfChild(t)
	base := t.TempDir()
	before := cr67Tree(t, base)
	got := cr67Child(t, false, true, cr67Args(base+"/bucket", base+"/key", "--generate-key", "--compression", "deflate")...)
	const what = "strata create --compression deflate with a broken standard error"
	if got.status != 1 || got.stdout != "" {
		t.Errorf("%s = %d with stdout %q, want 1 and nothing (%s)", what, got.status, got.stdout, cr67PipeRef)
	}
	cr67WantSame(t, what, cr67PipeRef, base, before)
}

// TestCreateIntoABrokenStderr is ADR 0067 section 6, A pipe that nobody reads: without
// a warning only the log is lost. The status is 0, and the result is whole.
func TestCreateIntoABrokenStderr(t *testing.T) {
	cr67IfChild(t)
	base := t.TempDir()
	dir, path := base+"/bucket", base+"/key"
	got := cr67Child(t, false, true, cr67Args(dir, path, "--generate-key")...)
	const what = "strata create with a broken standard error"
	if got.status != 0 {
		t.Errorf("%s = %d, want 0 (%s)", what, got.status, cr67PipeRef)
	}
	v := cr67WantOpens(t, what, cr67PipeRef, dir, path)
	if want := cr67Result(cr67Defaults(dir, path), v.Sealer().Config().ID); got.stdout != want {
		t.Errorf("%s: stdout\n  got\n%s\n  want\n%s\n(%s)", what, got.stdout, want, cr67PipeRef)
	}
}

// TestCreateIsHidden is test 47 of ADR 0067 section 13: no command line reaches strata
// create, since no release can mount what it makes. ADR 0069 adds create to the list of
// commands, and changes this test.
func TestCreateIsHidden(t *testing.T) {
	base := t.TempDir()
	dir := base + "/bucket"
	before := cr67Tree(t, base)
	for _, args := range [][]string{
		{"create"},
		{"create", "-h"},
		{"create", "--bucket", dir, "--no-encryption"},
		{"help"},
		{"help", "-h"},
	} {
		got := flags49Run(t, args...)
		want := "strata: unknown command \"" + args[0] + "\": the commands are info, snapshots and verify\n" +
			"Run \"strata --help\" to list the flags.\n"
		if got.status != 2 || got.stdout != "" || got.stderr != want {
			t.Errorf("runMain(%q) = %d with stdout %q and stderr\n  %q\nwant 2, nothing and\n  %q\n(ADR 0067 section 6; section 13, test 47)",
				args, got.status, got.stdout, got.stderr, want)
		}
		flags49WantAbsent(t, args, dir)
	}
	cr67WantSame(t, "a command that is unknown", "ADR 0067 section 13, test 47", base, before)

	help := flags49Run(t, "--help").stdout
	if !strings.Contains(help, "\n  strata info --bucket BUCKET [flags]\n") {
		t.Fatalf("strata --help has no line of Usage for info, so this test looks at the wrong place. It is:\n%s", help)
	}
	if line := regexp.MustCompile(`(?m)^  (?:strata )?create\b.*$`).FindString(help); line != "" {
		t.Errorf("strata --help has the line %q, want create named in no line of Usage or Commands (ADR 0067 section 13, test 47)", line)
	}
}

// cr67Help is the help up to the list of the flags: the text of ADR 0067 section 6, the
// warning of ADR 0073 section 6, and what stands above the flags of every command (ADR
// 0049 section 5).
const cr67Help = `strata create - make a filesystem in an empty bucket

It writes to the bucket, and refuses one that already holds something.

Usage:
  strata create --bucket BUCKET --key-file PATH [--generate-key] [flags]
  strata create --bucket BUCKET --no-encryption [flags]
  strata create --bucket BUCKET --resume --key-file PATH [flags]
  strata create --bucket BUCKET --resume --no-encryption [flags]

The key file holds the key of an encrypted filesystem. If you lose it, you lose
the data: nothing in the bucket helps, and nobody can help. Keep a copy of the
key file, and a copy of the object strata-config.

If a creation was interrupted, --resume finishes it. Give the same --key-file or
--no-encryption, and the same --uid and --gid.

Do not run two creations in one local directory at once.

Exit status:
  0  the filesystem was created
  1  the bucket was refused, or the creation failed
  2  the command line is wrong

With --key-file and --compression deflate:

` + cr67Warning + `
Flags:
A long flag takes two dashes and a one-letter flag takes one. Give a value as
--flag VALUE or --flag=VALUE, or as -f VALUE.

`

// TestCreateHelpThatCannotBePrinted is ADR 0067 section 6: a help that standard output
// does not take is a failure, with status 1 and the error of the writer on standard
// error. The command line is not wrong, so no hint follows.
func TestCreateHelpThatCannotBePrinted(t *testing.T) {
	for _, arg := range []string{"--help", "-h"} {
		what := "strata create " + arg + " into a standard output that fails"
		var stderr bytes.Buffer
		status := cr67RunTo(t, t.Context(), cr67NoOpen(t, what, cr67HelpRef), cmd46NoWriter{}, &stderr, arg)
		if status != 1 {
			t.Errorf("%s = %d, want 1 (%s)", what, status, cr67HelpRef)
		}
		got := stderr.String()
		if strings.Count(got, "\n") != 1 || !strings.HasPrefix(got, "strata: ") || !strings.HasSuffix(got, "injected write failure\n") {
			t.Errorf("%s: stderr = %q, want one line that begins with \"strata: \" and ends with the error of the writer (%s)", what, got,
				cr67HelpRef)
		}
	}
}

// TestCreateHelp is test 48 of ADR 0067 section 13: status 0, nothing on standard
// error, no bucket opened, the exact text, and exactly the flags of section 6 with their
// descriptions and defaults.
func TestCreateHelp(t *testing.T) {
	flagLine := regexp.MustCompile(`(?m)^(?:  -[A-Za-z],|     ) --([a-z-]+)`)
	names := []string{"allow-unconditional-root", "bucket", "chunk-size", "compression", "endpoint", "generate-key", "gid", "help",
		"key-file", "no-encryption", "path-style", "region", "resume", "uid"}
	for _, args := range [][]string{{"--help"}, {"-h"}} {
		what := "strata create " + args[0]
		got := cr67Run(t, t.Context(), cr67NoOpen(t, what, cr67HelpRef), args...)
		if got.status != 0 || got.stderr != "" {
			t.Errorf("%s = %d with stderr %q, want 0 and nothing (%s)", what, got.status, got.stderr, cr67HelpRef)
		}
		if !strings.HasPrefix(got.stdout, cr67Help) {
			t.Errorf("%s does not begin with\n%s\n(%s). It is:\n%s", what, cr67Help, cr67HelpRef, got.stdout)
		}
		cmd46WantASCII(t, what+" (ADR 0067 section 6)", got.stdout)
		var listed []string
		for _, m := range flagLine.FindAllStringSubmatch(got.stdout, -1) {
			listed = append(listed, m[1])
		}
		if !slices.Equal(listed, names) {
			t.Errorf("%s lists the flags %q, want exactly %q (%s)", what, listed, names, cr67HelpRef)
		}
		for _, f := range []struct{ line, usage string }{
			{"      --allow-unconditional-root", "if the store answers a conditional write with HTTP 501, write strata-config and fsinfo " +
				"without a condition; nothing else may then write to the bucket. A write that got no reply can still land later, and can " +
				"replace a later strata-config or fsinfo. A saved copy of strata-config repairs the first"},
			{"      --chunk-size KiB", "chunk size in KiB, at most 16384 for a plain filesystem and 32768 for an encrypted one; 0 means " +
				"the default (default 1024)"},
			{"      --compression METHOD", "METHOD to compress the data with: none or deflate. The default is deflate for a plain " +
				"filesystem and none for an encrypted one, for which the text above says what deflate gives away"},
			{"      --generate-key", "make the key file first; there must be nothing at its path"},
			{"      --gid GID", "owner GID of the root directory (-1: the group strata runs as) (default -1)"},
			{"  -h, --help", "print this help, then exit"},
			{"      --key-file PATH", "encrypt the filesystem with the key in the file at PATH, which holds exactly 32 random bytes"},
			{"      --no-encryption", "make a filesystem that is not encrypted"},
			{"      --resume", "finish a creation that was interrupted"},
			{"      --uid UID", "owner UID of the root directory (-1: the user strata runs as) (default -1)"},
		} {
			if want := "\n" + f.line + "\n        " + f.usage + "\n"; !strings.Contains(got.stdout, want) {
				t.Errorf("%s does not contain\n%s\n(%s). It is:\n%s", what, want, cr67HelpRef, got.stdout)
			}
		}
	}
}
