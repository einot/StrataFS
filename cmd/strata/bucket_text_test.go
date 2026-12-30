//go:build unix

package main

// Clean-room tests of ADR 0051
// (docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md), written
// without reading the implementation: that every error and every row of the
// report of strata admin test-store is one ASCII line (section 6), and that
// test-store deletes nothing but its own probe objects (section 1). ADR 0070 has
// the names of the commands, and ADR 0067 section 7 what is said of a bucket that
// holds a key which strata did not write.
//
// The helpers cmd46* are in commands_test.go, flags49* in flags_test.go and ck91*
// in check_test.go. As in flags_test.go, no command line here may be able to
// serve: the one mount is of a bucket that holds no filesystem.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"strata/internal/store"
)

// TestAMountThatFailsPrintsOneASCIILine is ADR 0051 section 6 for the mount and for
// each command that names a key of the bucket: a key with any characters reaches the
// terminal only as Go escapes, and nothing in the bucket changes. Log records are not
// judged here.
func TestAMountThatFailsPrintsOneASCIILine(t *testing.T) {
	odd := string(rune(0x1b)) + "[31m" + string(rune('\n')) + string(rune(0xe4))
	dir := cmd46Empty(t)
	if err := os.WriteFile(filepath.Join(dir, odd), []byte("x"), 0o644); err != nil {
		t.Fatalf("setup: WriteFile: %v", err)
	}
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"a mount", []string{"--read-only", "--listen", "127.0.0.1:0", "--bucket", dir}},
		{"create", []string{"admin", "create", "--bucket", dir, "--no-encryption"}},
		{"info", []string{"admin", "info", "--bucket", dir}},
		{"check", []string{"admin", "check", "--bucket", dir}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := cmd46Tree(t, dir)
			got := flags49Run(t, tc.args...)
			what := tc.name + " of a bucket that holds an odd key (ADR 0051 section 6)"
			if after := cmd46Tree(t, dir); !maps.Equal(after, before) {
				t.Errorf("%s changed the bucket\n  from %q\n  to   %q\nwant nothing changed", what, before, after)
			}
			if got.status != 1 || got.stdout != "" {
				t.Errorf("%s = %d with stdout %q, want 1 and nothing. Its stderr:\n%q", what, got.status, got.stdout, got.stderr)
			}
			errs := cmd46Errors(t, what, got.stderr)
			if len(errs) != 1 {
				t.Fatalf("%s printed the errors %q, want exactly one. Its stderr:\n%q", what, errs, got.stderr)
			}
			cmd46WantASCII(t, what+" error", errs[0])
			if want := strconv.QuoteToASCII(odd); !strings.Contains(errs[0], want) {
				t.Errorf("%s printed the error %q, want it to name the key as %s", what, errs[0], want)
			}
		})
	}
}

// TestARefusedCommandLinePrintsOneASCIILine is ADR 0051 section 6 for a command
// line that is refused: the error is one ASCII line, and the hint follows.
func TestARefusedCommandLinePrintsOneASCIILine(t *testing.T) {
	for _, tc := range []struct{ name, flag string }{
		{"a newline and an escape character", "--x\n" + string(rune(0x1b)) + "[31my"},
		{"a letter that is not ASCII", "--x" + string(rune(0xe4))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// --version makes a build that does not refuse end by itself.
			got := flags49Run(t, tc.flag, "--version")
			what := "an unknown flag with " + tc.name + " (ADR 0051 section 6)"
			if got.status != 2 || got.stdout != "" {
				t.Errorf("%s = %d with stdout %q, want 2 and nothing", what, got.status, got.stdout)
			}
			if want := "strata: unknown flag " + strconv.QuoteToASCII(tc.flag) + "\n" + flags49Hint; got.stderr != want {
				t.Errorf("%s: stderr\n  got  %q\n  want %q", what, got.stderr, want)
			}
			cmd46WantASCII(t, what+" stderr", got.stderr)
		})
	}
}

// bt51Head is a store whose Head gives etag as the ETag, or fails with err if it
// is set.
type bt51Head struct {
	*store.Local
	etag string
	err  error
}

var _ store.Store = bt51Head{}

func (s bt51Head) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	if s.err != nil {
		return store.ObjectInfo{}, s.err
	}
	info, err := s.Local.Head(ctx, key)
	info.ETag = s.etag
	return info, err
}

// bt51Quoted is s with Go's escapes, without the quotes around it.
func bt51Quoted(s string) string {
	q := strconv.QuoteToASCII(s)
	return q[1 : len(q)-1]
}

// TestCheckPrintsTheServersTextInASCII is ADR 0051 section 6, "The report of
// --check", which is now that of strata admin test-store: the ETag is cut to its
// first 12 characters, where a byte that is not UTF-8 counts as one, and is then
// escaped. The text of an error is escaped too, and so stays on one line.
func TestCheckPrintsTheServersTextInASCII(t *testing.T) {
	const row = "head returns an etag"
	letters := strings.Repeat("a", 11)
	failure := errors.New("injected \u009b\nfailure")
	for _, tc := range []struct {
		name string
		etag string
		err  error
		want string
	}{
		{"an ETag of 18 characters", "e80b50170989abcdef", nil,
			fmt.Sprintf("  [ok  ] %-34s etag %s", row, "e80b50170989...")},
		{"an ETag of 12 characters", "e80b50170989", nil,
			fmt.Sprintf("  [ok  ] %-34s etag %s", row, "e80b50170989")},
		{"an ETag with U+009B at the cut", letters + "\u009b" + "bcd", nil,
			fmt.Sprintf("  [ok  ] %-34s etag %s", row, letters+bt51Quoted("\u009b")+"...")},
		{"an ETag with the byte 0x9B at the cut", letters + "\x9b" + "bcd", nil,
			fmt.Sprintf("  [ok  ] %-34s etag %s", row, letters+bt51Quoted("\x9b")+"...")},
		{"a short ETag with U+202E", "\U0000202e" + "abc", nil,
			fmt.Sprintf("  [ok  ] %-34s etag %s", row, bt51Quoted("\U0000202e")+"abc")},
		{"a Head that fails", "", failure,
			fmt.Sprintf("  [FAIL] %-34s head failed: %s", row, bt51Quoted(failure.Error()))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			what := "runCheck over a store with " + tc.name + " (ADR 0051 section 6)"
			out, err := ck91Run(t, bt51Head{Local: ck91Local(t), etag: tc.etag, err: tc.err}, false)
			if failed := err != nil; failed != (tc.err != nil) {
				t.Errorf("%s = %v, want an error: %v. The report:\n%q", what, err, tc.err != nil, out)
			}
			got, ok := ck91Line(out, row)
			if !ok {
				t.Fatalf("%s: the report has no row %q. The report:\n%q", what, row, out)
			}
			if got != tc.want {
				t.Errorf("%s: the row\n  got  %q\n  want %q", what, got, tc.want)
			}
			cmd46WantASCII(t, what+" row", got)
		})
	}
}

// bt51AnyPrefix is a store whose List ignores its prefix.
type bt51AnyPrefix struct {
	*store.Local
}

var _ store.Store = bt51AnyPrefix{}

func (s bt51AnyPrefix) List(ctx context.Context, _, after string, max int) ([]store.ObjectInfo, error) {
	return s.Local.List(ctx, "", after, max)
}

// TestCheckDeletesOnlyItsProbeObjects is ADR 0051 section 1: the removal at the
// end of runCheck deletes only keys that begin with its own prefix, also if the
// backend lists others. Whether runCheck passes on such a backend is not judged
// here.
func TestCheckDeletesOnlyItsProbeObjects(t *testing.T) {
	ctx := t.Context()
	local := ck91Local(t)
	key6, stored6 := cmd46Stored(t, 6)
	key7, stored7 := cmd46Stored(t, 7)
	objects := map[string][]byte{key6: stored6, key7: stored7}
	objects["root"] = []byte(`{"version":2,"epoch":7,"snapshot":"` + key7 +
		`","fsid":12345,"written":1700000000000000000,"writer":"host/1"}`)
	for _, digit := range []string{"a", "b", "c"} {
		objects["chunks/"+strings.Repeat(digit, 64)] = []byte("a chunk " + digit)
	}
	for key, b := range objects {
		if err := local.Put(ctx, key, b); err != nil {
			t.Fatalf("setup: Put(%q): %v", key, err)
		}
	}
	out, _ := ck91Run(t, bt51AnyPrefix{local}, false)
	for key, want := range objects {
		if got, err := local.Get(ctx, key); err != nil || !bytes.Equal(got, want) {
			t.Errorf("after runCheck over a store whose List ignores its prefix, Get(%q) = %d bytes and %v, want the object as "+
				"it was (ADR 0051 section 1). The report:\n%s", key, len(got), err, out)
		}
	}
}
