//go:build unix

package main

// Clean-room tests of the group "strata admin", of the old forms that it replaces, and
// of "strata admin test-store", written without reading the implementation, from
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md:
// sections 1 and 2, and part K9 of section 13, with which every list names create.
//
// The helpers flags49* are in flags_test.go, cmd46* in commands_test.go, ck91* in
// check_test.go, bs67* in bucket_scheme_test.go and cr67* in create_helpers_test.go. That
// last file is only for unix, and so is this one.
//
// No command line here may be able to serve: a mount carries --read-only with a directory
// that does not exist.

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	// ad70Hint follows a fault that is no fault of the flags of one command.
	ad70Hint = "Run \"strata admin --help\" to list the commands.\n"

	ad70First     = `a command comes first, as in "strata admin info --bucket BUCKET"`
	ad70Snapshots = `"strata snapshots" is gone; "strata admin info" lists the older roots that the bucket still holds`
	ad70Check     = `--check is now "strata admin test-store"`
	ad70Required  = "endpoint failed a required check"
)

// ad70WantRefusal runs strata in the working directory, and requires a refused command
// line: status 2, nothing on stdout, nothing but the text and the hint on stderr, and
// nothing created.
func ad70WantRefusal(t *testing.T, args []string, text, hint string) {
	t.Helper()
	const ref = "ADR 0070 section 1"
	before := cmd46Tree(t, ".")
	got := flags49Run(t, args...)
	if after := cmd46Tree(t, "."); !maps.Equal(after, before) {
		t.Errorf("runMain(%q) changed the working directory\n  from %q\n  to   %q\nwant nothing created (%s)", args, before, after, ref)
	}
	if got.status != 2 || got.stdout != "" {
		t.Errorf("runMain(%q) = %d with stdout %q, want 2 and nothing (%s)", args, got.status, got.stdout, ref)
	}
	if want := "strata: " + text + "\n" + hint; got.stderr != want {
		t.Errorf("runMain(%q) stderr\n  got  %q\n  want %q\n(%s)", args, got.stderr, want, ref)
	}
}

// TestRefusedForms pins each row of ADR 0070 section 1's table, as part K9 has it. An
// old form is judged before anything else, so what follows it changes nothing.
func TestRefusedForms(t *testing.T) {
	type form struct {
		args       []string
		text, hint string
	}
	var forms []form
	add := func(text, hint string, args ...string) {
		forms = append(forms, form{args, text, hint})
	}
	tails := [][]string{nil, {"--help"}, {"-h"}, {"--read-only", "--bucket", "missing"}, {"--read-only", "--bucket", "missing", "--check"}, {"x"}, {"--foo"}}
	mount := []string{"--read-only", "--bucket", "missing"}
	odd := "z\u00e4\n"

	for _, tail := range tails {
		first := func(text string, words ...string) { add(text, ad70Hint, slices.Concat(words, tail)...) }
		first(`"strata info" is now "strata admin info"`, "info")
		first(`"strata verify" is now "strata admin check"`, "verify")
		first(`"strata create" is now "strata admin create"`, "create")
		first(ad70Snapshots, "snapshots")
		for _, word := range []string{"x", "", "check", "test-store", "help", "Info", "Create", odd} {
			first("unknown command "+strconv.QuoteToASCII(word)+
				`: strata mounts a bucket, and all other commands are under "strata admin"`, word)
		}
		for _, word := range []string{"x", "", "verify", "snapshots", "help", "admin", "Info", "Create", odd} {
			first("unknown command "+strconv.QuoteToASCII("admin "+word)+": the commands are create, info, check and test-store", "admin", word)
		}

		// After a flag of the mount.
		after := func(text, hint, word string) { add(text, hint, slices.Concat(mount, []string{word}, tail)...) }
		for word, command := range map[string]string{
			"info":       "info",
			"admin":      "info",
			"verify":     "check",
			"create":     "create",
			"check":      "check",
			"test-store": "test-store",
		} {
			after(`unexpected argument "`+word+`": a command comes first, as in "strata admin `+command+` --bucket BUCKET"`, ad70Hint, word)
		}
		after(`unexpected argument "snapshots": `+ad70Snapshots, ad70Hint, "snapshots")
		for _, word := range []string{"x", "help", "", "Info", "Create", odd} {
			after("unexpected argument "+strconv.QuoteToASCII(word)+": strata takes only flags", flags49Hint, word)
		}
	}

	add(`"strata admin" needs a command: create, info, check or test-store`, ad70Hint, "admin")
	for _, rest := range [][]string{
		{"--bucket", "missing", "--read-only", "info"},
		{"-b", "missing", "--read-only", "info"},
		{"--read-only", "info"},
		{"--version"},
		{"--check"},
		{"--foo"},
		{"--help=true"},
		{"--help=false"},
		{"-help"},
		{"-hx"},
		{"-"},
		{"--"},
		{"--", "info"},
		{"--bucket", "missing", "--read-only", "--help"},
	} {
		add(ad70First, ad70Hint, append([]string{"admin"}, rest...)...)
	}

	for _, check := range []string{"--check", "--check=true", "--check=false", "--check="} {
		add(ad70Check, ad70Hint, check)
		add(ad70Check, ad70Hint, append(slices.Clone(mount), check)...)
		add(ad70Check, ad70Hint, append([]string{check}, mount...)...)
	}
	add(ad70Check, ad70Hint, "--read-only", "--check")
	add(`unknown flag "-check": a long flag takes two dashes`, flags49Hint, append([]string{"-check"}, mount...)...)
	add(`unknown flag "-check": a long flag takes two dashes`, flags49Hint, append(slices.Clone(mount), "-check")...)

	// Faults are found from left to right.
	add(`unknown flag "--foo"`, flags49Hint, "--foo", "--check")
	add(ad70Check, ad70Hint, "--check", "--foo")
	add(ad70Check, ad70Hint, "--check", "--help")
	add(ad70Check, ad70Hint, "--check", "info")
	add(ad70Check, ad70Hint, "--check", "x")
	add(`unexpected argument "x": strata takes only flags`, flags49Hint, append(slices.Clone(mount), "x", "info")...)
	add(`--bucket needs a value, but the next argument is "--check": write --bucket=VALUE for a value that begins with -`, flags49Hint,
		"--read-only", "--bucket", "--check")

	for _, f := range forms {
		t.Run(fmt.Sprintf("%q", f.args), func(t *testing.T) {
			bs67Workdir(t)
			ad70WantRefusal(t, f.args, f.text, f.hint)
		})
	}
}

// TestHelpBeforeAnOldForm pins ADR 0070 section 1 beside ADR 0049 section 4: --help acts
// as soon as it is read, so nothing after it is a fault.
func TestHelpBeforeAnOldForm(t *testing.T) {
	want := cmd46WantHelp(t, []string{"--help"})
	for _, args := range [][]string{
		{"--help", "--check"},
		{"-h", "--check"},
		{"--read-only", "--help", "--check=true"},
		{"--help", "info"},
		{"--help", "snapshots"},
	} {
		if got := cmd46WantHelp(t, args); got != want {
			t.Errorf("runMain(%q) printed\n%s\nwant what --help prints (ADR 0070 section 1)", args, got)
		}
	}
}

// TestAdminCreateIsACommand: strata admin create is reached from the command line. It
// refuses a command line with its own hint, and makes a filesystem that info describes.
func TestAdminCreateIsACommand(t *testing.T) {
	const ref = "ADR 0070 section 1; section 13, part K9"
	args := []string{"admin", "create", "--no-encryption"}
	got := flags49Run(t, args...)
	if got.status != 2 || got.stdout != "" || !strings.HasSuffix(got.stderr, "\nstrata: --bucket is required\n"+cmd46Hint("create")) {
		t.Errorf("runMain(%q) = %d with stdout %q and stderr\n%s\nwant 2, nothing, and at the end that --bucket is required, with the hint of "+
			"create (%s)", args, got.status, got.stdout, got.stderr, ref)
	}
	if help := cmd46WantHelp(t, []string{"admin", "create", "--help"}); !strings.HasPrefix(help, "strata admin create - ") {
		t.Errorf("strata admin create --help printed\n%s\nwant the help of create (%s)", help, ref)
	}

	dir := t.TempDir() + "/bucket"
	args = []string{"admin", "create", "--bucket", dir, "--no-encryption"}
	got = flags49Run(t, args...)
	if want := "created bucket=" + strconv.QuoteToASCII(dir) + " format=3 "; got.status != 0 || !strings.HasPrefix(got.stdout, want) {
		t.Fatalf("runMain(%q) = %d with stdout %q, want 0 and a line that begins with %q (%s). Its stderr:\n%s", args, got.status, got.stdout,
			want, ref, got.stderr)
	}
	if info := cmd46Run(t, "info", dir); info.status != 0 {
		t.Errorf("strata admin info of the filesystem that create made = %d, want 0 (%s). Its stderr:\n%s", info.status, ref, info.stderr)
	}
}

// TestAValueIsNoOldForm: a value that has the name of a command is a value. Such a mount
// comes as far as its directory, which does not exist.
func TestAValueIsNoOldForm(t *testing.T) {
	for _, tc := range []struct {
		dir  string
		args []string
	}{
		{"info", []string{"--read-only", "--bucket", "info"}},
		{"admin", []string{"--read-only", "-b", "admin"}},
		{"--check", []string{"--read-only", "--bucket=--check"}},
	} {
		bs67Workdir(t)
		got := flags49Run(t, tc.args...)
		cmd46Want(t, fmt.Sprintf("runMain(%q)", tc.args), got, 1, "", `the directory "`+tc.dir+
			`" of the bucket does not exist; check the path, or make a filesystem there with "strata admin create"`)
		flags49WantAbsent(t, tc.args, tc.dir)
	}
}

// TestAdminHelp pins the whole help of the group, whatever follows, and status 1 if it
// cannot be printed.
func TestAdminHelp(t *testing.T) {
	const want = `strata admin - make, describe and check a filesystem, and test a store

Usage:
  strata admin COMMAND --bucket BUCKET [flags]

Commands:
  create       make a filesystem in an empty bucket
  info         show the filesystem in a bucket
  check        check a filesystem for lost or damaged blocks
  test-store   test whether a store supports what strata needs

create writes a new filesystem, and refuses a bucket that already holds
something. info and check read the bucket and write nothing. test-store writes
probe objects under strata-check/, and deletes them at the end.
Run "strata admin COMMAND --help" for a command's flags.
`
	for _, help := range []string{"--help", "-h"} {
		for _, rest := range [][]string{nil, {"info"}, {"x"}, {"--check"}, {"--foo", "--bucket"}} {
			args := append([]string{"admin", help}, rest...)
			if got := cmd46WantHelp(t, args); got != want {
				t.Errorf("runMain(%q) stdout\n  got\n%s\n  want\n%s\n(ADR 0070 section 1)", args, got, want)
			}
		}
		var stderr bytes.Buffer
		if status := runMain([]string{"admin", help}, cmd46NoWriter{}, &stderr); status != 1 {
			t.Errorf("strata admin %s with a stdout that cannot be written = %d, want 1 (ADR 0070 section 1). Its stderr:\n%s", help, status,
				stderr.String())
		}
	}
}

// ad70WantReport requires what a run of test-store that got as far as its report prints:
// the record "starting" first, the status, and errs as the only errors, with no hint.
func ad70WantReport(t *testing.T, what string, got flags49Result, status int, errs ...string) {
	t.Helper()
	const ref = "ADR 0070 section 2"
	if got.status != status {
		t.Errorf("%s = %d, want %d (%s). Its outputs:\n%s\n%s", what, got.status, status, ref, got.stdout, got.stderr)
	}
	if first, _, _ := strings.Cut(got.stderr, "\n"); !strings.Contains(first, "msg=starting") {
		t.Errorf("%s: stderr = %q, want the record \"starting\" first (%s)", what, got.stderr, ref)
	}
	if strings.Contains(got.stderr, "--help") {
		t.Errorf("%s: stderr = %q, want no hint: the command line is not wrong (%s)", what, got.stderr, ref)
	}
	var found []string
	for _, line := range strings.Split(got.stderr, "\n") {
		if text, ok := strings.CutPrefix(line, "strata: "); ok {
			found = append(found, text)
		}
	}
	if !slices.Equal(found, errs) {
		t.Errorf("%s printed the errors %q, want %q (%s)", what, found, errs, ref)
	}
}

// TestTestStoreOnALocalDirectory pins ADR 0070 section 2 for a directory, with the long
// flag and the letter, and with and without --allow-unconditional-root: status 0, the
// report, and nothing left in the directory but what was there.
func TestTestStoreOnALocalDirectory(t *testing.T) {
	dir := cr67Mkdir(t, t.TempDir()+"/bucket")
	cr67WriteFile(t, dir+"/notes.txt", []byte("mine"), 0o644)
	for _, args := range [][]string{
		{"admin", "test-store", "--bucket", dir},
		{"admin", "test-store", "-b", dir},
		{"admin", "test-store", "--bucket", dir, "--allow-unconditional-root"},
		{"admin", "test-store", "--allow-unconditional-root=false", "--bucket=" + dir},
	} {
		what := fmt.Sprintf("runMain(%q)", args)
		got := flags49Run(t, args...)
		ad70WantReport(t, what, got, 0)
		for _, want := range []string{"list with prefix", "This endpoint supports everything strata needs."} {
			if !strings.Contains(got.stdout+got.stderr, want) {
				t.Errorf("%s: the report does not contain %q (ADR 0070 section 2). The outputs:\n%s\n%s", what, want, got.stdout, got.stderr)
			}
		}
		for path, b := range cmd46Tree(t, dir) {
			if !strings.HasSuffix(path, "/") && (path != dir+"/notes.txt" || b != "mine") {
				t.Errorf("after %s the directory holds %q with %q, want only what was there before (ADR 0070 section 2)", what, path, b)
			}
		}
		if b := cr67ReadFile(t, dir+"/notes.txt"); string(b) != "mine" {
			t.Errorf("%s changed the file that was there to %q (ADR 0070 section 2)", what, b)
		}
	}
}

// TestTestStoreMakesNoDirectory pins ADR 0070 section 1, "No command creates a directory":
// neither the directory nor its missing parent is made.
func TestTestStoreMakesNoDirectory(t *testing.T) {
	base := t.TempDir()
	for _, path := range []string{"/missing", "/missing/deeper"} {
		args := []string{"admin", "test-store", "--bucket", base + path}
		got := flags49Run(t, args...)
		if got.status != 1 || !strings.Contains(got.stderr, "\nstrata: bucket: ") {
			t.Errorf("runMain(%q) = %d, want 1 and an error that begins \"strata: bucket: \" (ADR 0070 section 1). Its stderr:\n%s", args,
				got.status, got.stderr)
		}
		entries, err := os.ReadDir(base)
		if err != nil {
			t.Fatalf("ReadDir(%q): %v", base, err)
		}
		if len(entries) != 0 {
			t.Errorf("after runMain(%q), %q holds %v, want it empty (ADR 0070 section 1)", args, base, entries)
		}
	}
}

// TestCommandsRefuseABucketThatIsTwoDirectories pins ADR 0070 section 1: info, check and
// test-store refuse a --bucket whose ".." can lead to two directories, also without a key
// file. T/link leads to T/other/sub, so T/link/../b is T/other/b for the system and T/b as
// text. Nothing is made: without the rule, test-store makes T/b where only T/other/b
// exists. A flag for the store is judged before the directory.
func TestCommandsRefuseABucketThatIsTwoDirectories(t *testing.T) {
	const ref = "ADR 0070 section 1"
	for _, name := range cmd46Names {
		for _, tc := range []struct {
			name string
			dirs []string
		}{
			{"both exist", []string{"/b", "/other/b"}},
			{"only the one of the text exists", []string{"/b"}},
			{"only the one of the system exists", []string{"/other/b"}},
			{"neither exists", nil},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				base := t.TempDir()
				cr67Link(t, cr67Mkdir(t, base+"/other/sub"), base+"/link")
				for _, dir := range tc.dirs {
					cr67Mkdir(t, base+dir)
				}
				bucket := cr67Dots(t, base+"/link/../b")
				before := cr67Tree(t, base)
				in70WantUsage(t, name, flags49Run(t, "admin", name, "--bucket", bucket), cr67TwoDirectories(bucket))
				cr67WantSame(t, "strata admin "+name+" of T/link/../b where "+tc.name, ref, base, before)
			})
		}
	}

	t.Run("test-store, a flag for the store first", func(t *testing.T) {
		base := t.TempDir()
		bucket := mt69TwoDirectories(t, base)
		before := cr67Tree(t, base)
		got := flags49Run(t, "admin", "test-store", "--bucket", bucket, "--region", "x")
		in70WantUsage(t, "test-store", got, sf76Text(bucket, false, "--region"))
		cr67WantSame(t, "strata admin test-store --region x of T/link/../b", ref, base, before)
	})
}

// TestCommandsAcceptABucketWithDotsThatIsOneDirectory is the other side of that rule: T/real
// is a directory, so T/real/../b is T/b for the system and as text.
func TestCommandsAcceptABucketWithDotsThatIsOneDirectory(t *testing.T) {
	base := t.TempDir()
	cr67Mkdir(t, base+"/real")
	bucket := cr67Dots(t, base+"/real/../b")

	cr67Mkdir(t, base+"/b")
	ad70WantReport(t, "strata admin test-store of T/real/../b", flags49Run(t, "admin", "test-store", "--bucket", bucket), 0)

	// A new directory, so that nothing of test-store is in the way of the creation.
	cr67Remove(t, base+"/b")
	cr67Make(t, base+"/b", "")
	sf76WantSound(t, bucket) // info and check
}

// ad70S3 is an S3 endpoint with the bucket strata-test, which answers each conditional
// write with HTTP 501.
type ad70S3 struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func ad70ETag(b []byte) string {
	sum := md5.Sum(b)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

func (s *ad70S3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/strata-test"), "/")
	fail := func(status int, code string) {
		w.WriteHeader(status)
		fmt.Fprintf(w, "<Error><Code>%s</Code></Error>", code)
	}
	body, err := io.ReadAll(r.Body)
	switch {
	case err != nil:
		fail(http.StatusBadRequest, "IncompleteBody")
	case r.Method == http.MethodPut && (r.Header.Get("If-Match") != "" || r.Header.Get("If-None-Match") != ""):
		fail(http.StatusNotImplemented, "NotImplemented")
	case r.Method == http.MethodPut:
		s.objects[key] = body
		w.Header().Set("ETag", ad70ETag(body))
	case r.Method == http.MethodDelete:
		delete(s.objects, key)
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && key == "":
		s.list(w, r)
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		b, ok := s.objects[key]
		if !ok {
			fail(http.StatusNotFound, "NoSuchKey")
			return
		}
		w.Header().Set("ETag", ad70ETag(b))
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b)) // with a Range too
	default:
		fail(http.StatusMethodNotAllowed, "MethodNotAllowed")
	}
}

// list answers ListObjectsV2. The token for the next page is the last key of this one.
func (s *ad70S3) list(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	limit, err := strconv.Atoi(query.Get("max-keys"))
	if err != nil {
		limit = 1000
	}
	after := max(query.Get("start-after"), query.Get("continuation-token"))
	count, last, truncated := 0, "", false
	var contents strings.Builder
	for _, key := range slices.Sorted(maps.Keys(s.objects)) {
		if !strings.HasPrefix(key, query.Get("prefix")) || key <= after {
			continue
		}
		if count == limit {
			truncated = true
			break
		}
		count, last = count+1, key
		b := s.objects[key]
		fmt.Fprintf(&contents, "<Contents><Key>%s</Key><Size>%d</Size><ETag>%s</ETag></Contents>", key, len(b),
			strings.ReplaceAll(ad70ETag(b), `"`, "&quot;"))
	}
	next := ""
	if truncated {
		next = "<NextContinuationToken>" + last + "</NextContinuationToken>"
	}
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprintf(w, "<ListBucketResult><Name>strata-test</Name><KeyCount>%d</KeyCount><IsTruncated>%v</IsTruncated>%s%s</ListBucketResult>",
		count, truncated, next, contents.String())
}

// TestTestStoreTakesTheOptIn pins ADR 0070 section 2 beside ADR 0021 section 2: on an
// endpoint that answers a conditional write with HTTP 501, the flag decides the status, so
// it reaches the probes. In both cases nothing is left in the bucket.
func TestTestStoreTakesTheOptIn(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIDEXAMPLE")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "not-a-key")
	for _, tc := range []struct {
		extra  []string
		status int
		errs   []string
		says   string
	}{
		{nil, 1, []string{ad70Required}, "It will not work correctly."},
		{[]string{"--allow-unconditional-root=false"}, 1, []string{ad70Required}, "It will not work correctly."},
		{[]string{"--allow-unconditional-root"}, 0, nil, "with the caveats noted above"},
	} {
		t.Run(fmt.Sprintf("%q", tc.extra), func(t *testing.T) {
			s3 := &ad70S3{objects: map[string][]byte{}}
			server := httptest.NewServer(s3)
			defer server.Close()
			args := append([]string{"admin", "test-store", "--bucket", "s3://strata-test", "--endpoint", server.URL, "--path-style"}, tc.extra...)
			what := fmt.Sprintf("strata admin test-store %q on an endpoint that answers a conditional write with 501", tc.extra)
			got := flags49Run(t, args...)
			ad70WantReport(t, what, got, tc.status, tc.errs...)
			ck91Contains(t, got.stdout+got.stderr, append(slices.Clone(ck91FailRows), tc.says), what, "ADR 0021 section 2")
			s3.mu.Lock()
			defer s3.mu.Unlock()
			if len(s3.objects) != 0 {
				t.Errorf("%s left %q in the bucket, want nothing (ADR 0070 section 2)", what, slices.Sorted(maps.Keys(s3.objects)))
			}
		})
	}
}
