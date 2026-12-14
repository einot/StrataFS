package main

// Clean-room tests of ADR 0051
// (docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md), written
// without reading the implementation: what the commands print for a bucket that
// is refused (section 5), that every error and every row of the --check report
// is one ASCII line (section 6), and that --check deletes nothing but its own
// probe objects (section 1).
//
// This file uses only names that exist without the fix. The helpers cmd46* are
// in commands_test.go, flags49* in flags_test.go and ck91* in check_test.go. As
// in flags_test.go, no command line here may be able to serve: the one mount is
// of a bucket whose snapshot is absent.

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"

	"strata/internal/store"
)

// bt51Edited is the fixture's snapshot at epoch with from replaced by to in its
// JSON: its key, which names the right digest, and its stored bytes.
func bt51Edited(t *testing.T, epoch uint64, from, to string) (string, []byte) {
	t.Helper()
	_, stored := cmd46Stored(t, epoch)
	zr, err := gzip.NewReader(bytes.NewReader(stored))
	if err != nil {
		t.Fatalf("setup: gunzip: %v", err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("setup: gunzip: %v", err)
	}
	if n := strings.Count(string(plain), from); n != 1 {
		t.Fatalf("setup: the fixture's JSON holds %q %d times, want once", from, n)
	}
	edited := cmd46Gzip(t, strings.Replace(string(plain), from, to, 1))
	return cmd46Key(epoch, edited), edited
}

// bt51WantCommands requires the status 3, the whole of stdout and one error that
// contains text of each of the three commands. verify prints nothing on stdout.
func bt51WantCommands(t *testing.T, dir, info, snapshots, text string) {
	t.Helper()
	for _, tc := range []struct{ name, stdout string }{
		{"info", info},
		{"snapshots", snapshots},
		{"verify", ""},
	} {
		what := "strata " + tc.name + " (ADR 0051 section 5)"
		got := cmd46Run(t, tc.name, dir)
		cmd46Want(t, what, got, 3, tc.stdout, text)
		cmd46WantASCII(t, what+" stdout", got.stdout)
		for _, line := range cmd46Errors(t, what, got.stderr) {
			cmd46WantASCII(t, what+" error", line)
		}
	}
}

// TestCommandsOnARefusedSnapshot is ADR 0051 section 5 for a current snapshot
// that section 4 refuses.
func TestCommandsOnARefusedSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name     string
		from, to string
		text     string
	}{
		{"a chunk size of 0", `"chunk_size":4096`, `"chunk_size":0`, "chunk size 0 is below the minimum of 4096"},
		{"a name that is a path", `"e":{"a":2,`, `"e":{"../../x":2,`,
			`inode 1 has the entry "../../x", which is not a file name`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, older := cmd46Bucket(t, 6)
			key, stored := bt51Edited(t, 7, tc.from, tc.to)
			cmd46Put(t, dir, key, stored)
			cmd46PutRoot(t, dir, 2, 7, 12345, key, "host/1")
			bt51WantCommands(t, dir,
				cmd46Head(dir, 2, 12345, 7, "host/1", key, "damaged"),
				cmd46Line(6, older[0], "no")+cmd46Bad(7, key, "damaged", "yes"),
				"decode snapshot "+key+": "+tc.text+": "+cmd46Integrity)
		})
	}
}

// TestCommandsOnARootPointerThatIsTooLong is ADR 0051 section 5: info and
// verify print no line, and snapshots prints every snapshot with current=no.
func TestCommandsOnARootPointerThatIsTooLong(t *testing.T) {
	dir, keys := cmd46Bucket(t, 6, 7)
	l, err := store.OpenLocal(dir)
	if err != nil {
		t.Fatalf("setup: store.OpenLocal(%q): %v", dir, err)
	}
	root, err := l.Get(context.Background(), "root")
	if err != nil || len(root) > 65537 {
		t.Fatalf("setup: Get of the root pointer = %d bytes and %v", len(root), err)
	}
	cmd46Put(t, dir, "root", append(bytes.Clone(root), bytes.Repeat([]byte(" "), 65537-len(root))...))
	bt51WantCommands(t, dir, "", cmd46Line(6, keys[0], "no")+cmd46Line(7, keys[1], "no"),
		"read root pointer: store: GET root: at least 65537 bytes, which is more than the 65536 allowed: "+cmd46Integrity)
}

// TestAMountThatFailsPrintsOneASCIILine is ADR 0051 section 6 for a mount: the
// key of a snapshot, which a format-1 root pointer can hold with any characters,
// reaches the terminal only as Go escapes. Log records are not judged here.
func TestAMountThatFailsPrintsOneASCIILine(t *testing.T) {
	odd := string(rune(0x1b)) + "[31m" + string(rune('\n')) + string(rune(0xe4))
	dir := cmd46Empty(t)
	cmd46PutRoot(t, dir, 1, 3, 12345, "snapshots/"+odd, "host/1")
	got := flags49Run(t, "--read-only", "--listen", "127.0.0.1:0", "--bucket", dir)
	const what = "a mount whose root pointer names an odd key (ADR 0051 section 6)"
	if got.status != 1 {
		t.Errorf("%s = %d, want 1. Its stderr:\n%q", what, got.status, got.stderr)
	}
	errs := cmd46Errors(t, what, got.stderr)
	if len(errs) != 1 {
		t.Fatalf("%s printed the errors %q, want exactly one. Its stderr:\n%q", what, errs, got.stderr)
	}
	cmd46WantASCII(t, what+" error", errs[0])
	if want := "snapshots/" + strings.Trim(strconv.QuoteToASCII(odd), `"`); !strings.Contains(errs[0], want) {
		t.Errorf("%s printed the error %q, want it to name the key as %s", what, errs[0], want)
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
			// --check makes a build that does not refuse end by itself.
			got := flags49Run(t, tc.flag, "--check")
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
// --check": the ETag is cut to its first 12 characters, where a byte that is not
// UTF-8 counts as one, and is then escaped. The text of an error is escaped too,
// and so stays on one line.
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
			what := "--check over a store with " + tc.name + " (ADR 0051 section 6)"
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

// TestCheckDeletesOnlyItsProbeObjects is ADR 0051 section 1: cleanup in --check
// deletes only keys that begin with its own prefix, also if the backend lists
// others. Whether --check passes on such a backend is not judged here.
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
			t.Errorf("after --check over a store whose List ignores its prefix, Get(%q) = %d bytes and %v, want the object as "+
				"it was (ADR 0051 section 1). The report:\n%s", key, len(got), err, out)
		}
	}
}
