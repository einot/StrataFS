//go:build unix

package main

// Clean-room tests of the key file, written without reading the implementation, from
// docs/adr/0062-client-side-encryption-derives-every-key-from-one-key-file-and-a-configuration-object-says-how-to-open-the-bucket.md:
// section 8 (KF1 to KF12) and properties 18 and 19 of section 14, and
// docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md:
// section 12 (the functions) and test 45 of section 13.
//
// The helpers are in create_helpers_test.go. A test changes the umask of the process,
// so no test of this package may run in parallel with it.

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"strata/internal/seal"
)

const (
	cr67ReadRef = "ADR 0062 section 8, Reading it; ADR 0067 section 13, test 45"
	cr67MakeRef = "ADR 0062 section 8, Who makes the key file; ADR 0067 section 13, test 45"
)

// cr67NotRoot skips a test of a permission or an owner, which root ignores.
func cr67NotRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root may open every file, and may own every key file")
	}
}

// cr67Euid is the effective uid of the test.
func cr67Euid() uint32 { return uint32(os.Geteuid()) }

// cr67WantText requires an error with exactly the text.
func cr67WantText(t *testing.T, what, ref string, err error, want string) {
	t.Helper()
	if err == nil {
		t.Errorf("%s gave no error, want %q (%s)", what, want, ref)
	} else if err.Error() != want {
		t.Errorf("%s: the error\n  got  %s\n  want %s\n(%s)", what, err.Error(), want, ref)
	}
}

// cr67WantKey requires that key is live and is the one of the 32 bytes: a strata-config
// that was made with those bytes accepts it.
func cr67WantKey(t *testing.T, what, ref string, key *seal.Key, b []byte) {
	t.Helper()
	if key == nil {
		t.Errorf("%s gave a nil key and no error (%s)", what, ref)
		return
	}
	object, err := seal.NewKeyedConfig(1048576, seal.CompressionNone, cr67SealKey(t, b))
	if err != nil {
		t.Fatalf("setup: seal.NewKeyedConfig: %v", err)
	}
	if _, err := seal.UnlockKeyed(object, key); err != nil {
		t.Errorf("%s gave another key than the 32 bytes of the file: %v (%s)", what, err, ref)
	}
	if err := key.Destroy(); err != nil {
		t.Errorf("%s: Destroy of the key: %v (%s)", what, err, ref)
	}
}

// cr67Read calls readKeyFile under a time limit, since a FIFO must not block it.
func cr67Read(t *testing.T, path string, euid uint32, judge func([]byte) error) (*seal.Key, error) {
	t.Helper()
	type result struct {
		key *seal.Key
		err error
	}
	done := make(chan result, 1)
	go func() {
		key, err := readKeyFile(path, euid, judge)
		done <- result{key, err}
	}()
	select {
	case r := <-done:
		return r.key, r.err
	case <-time.After(10 * time.Second):
		t.Fatalf("readKeyFile(%q) has not returned after 10 s, want that nothing blocks it (%s)", path, cr67ReadRef)
	}
	return nil, nil
}

// TestReadKeyFile is KF1, KF2 and KF4 to KF8 of ADR 0062 section 8, each with its exact
// text, and the files that are accepted.
func TestReadKeyFile(t *testing.T) {
	good := cr67KeyOf("reading")
	text := []byte("a passphrase of 31 characters..\n")
	equal := bytes.Repeat([]byte{0x41}, 32)
	if len(text) != 32 {
		t.Fatalf("setup: the text has %d bytes, want 32", len(text))
	}
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, path string)
		judge func([]byte) error
		want  string // what follows "the key file PATH ", or "" for a file that is accepted
		key   []byte
	}{
		{"missing", func(*testing.T, string) {}, nil, "cannot be read: " + syscall.ENOENT.Error(), nil},
		{"a directory", func(t *testing.T, path string) { cr67Mkdir(t, path) }, nil,
			"is not a regular file, and a key file must be one", nil},
		{"a FIFO", func(t *testing.T, path string) {
			if err := syscall.Mkfifo(path, 0o600); err != nil {
				t.Fatalf("setup: Mkfifo(%q): %v", path, err)
			}
		}, nil, "is not a regular file, and a key file must be one", nil},
		{"0 bytes", func(t *testing.T, path string) { cr67WriteFile(t, path, nil, 0o600) }, nil,
			"has 0 bytes, and a key file has exactly 32", nil},
		{"31 bytes", func(t *testing.T, path string) { cr67WriteFile(t, path, good[:31], 0o600) }, nil,
			"has 31 bytes, and a key file has exactly 32", nil},
		{"33 bytes", func(t *testing.T, path string) { cr67WriteFile(t, path, append(bytes.Clone(good), 7), 0o600) }, nil,
			"has more than 32 bytes, and a key file has exactly 32", nil},
		{"5,000 bytes", func(t *testing.T, path string) { cr67WriteFile(t, path, bytes.Repeat(good, 157)[:5000], 0o600) }, nil,
			"has more than 32 bytes, and a key file has exactly 32", nil},
		{"32 equal bytes", func(t *testing.T, path string) { cr67WriteFile(t, path, equal, 0o600) }, judgeNewKey,
			"holds 32 equal bytes; a key is 32 random bytes", nil},
		{"32 bytes of text", func(t *testing.T, path string) { cr67WriteFile(t, path, text, 0o600) }, judgeNewKey,
			"holds only text; a key is 32 random bytes", nil},

		{"32 bytes", func(t *testing.T, path string) { cr67WriteFile(t, path, good, 0o600) }, nil, "", good},
		{"32 bytes, judged", func(t *testing.T, path string) { cr67WriteFile(t, path, good, 0o600) }, judgeNewKey, "", good},
		{"mode 0400", func(t *testing.T, path string) { cr67WriteFile(t, path, good, 0o400) }, nil, "", good},
		{"mode 0700", func(t *testing.T, path string) { cr67WriteFile(t, path, good, 0o700) }, nil, "", good},
		{"32 equal bytes, not judged", func(t *testing.T, path string) { cr67WriteFile(t, path, equal, 0o600) }, nil, "", equal},
		{"32 bytes of text, not judged", func(t *testing.T, path string) { cr67WriteFile(t, path, text, 0o600) }, nil, "", text},
		{"a link to a key file", func(t *testing.T, path string) {
			cr67WriteFile(t, path+".target", good, 0o600)
			cr67Link(t, path+".target", path)
		}, nil, "", good},

		// The file that is judged is the one that the link leads to.
		{"a link to a file with mode 0640", func(t *testing.T, path string) {
			cr67WriteFile(t, path+".target", good, 0o640)
			cr67Link(t, path+".target", path)
		}, nil, "has mode 0640, and only its owner may have access; run chmod 600 PATH", nil},

		// A file that breaks several rules gets the first text.
		{"a directory with mode 0755 and a judge", func(t *testing.T, path string) { cr67Mkdir(t, path) }, judgeNewKey,
			"is not a regular file, and a key file must be one", nil},
		{"mode 0644 and 5 bytes", func(t *testing.T, path string) { cr67WriteFile(t, path, good[:5], 0o644) }, nil,
			"has mode 0644, and only its owner may have access; run chmod 600 PATH", nil},
		{"mode 0644 and 33 bytes", func(t *testing.T, path string) { cr67WriteFile(t, path, append(bytes.Clone(good), 7), 0o644) }, nil,
			"has mode 0644, and only its owner may have access; run chmod 600 PATH", nil},
		{"31 equal bytes, judged", func(t *testing.T, path string) { cr67WriteFile(t, path, equal[:31], 0o600) }, judgeNewKey,
			"has 31 bytes, and a key file has exactly 32", nil},
		{"33 equal bytes, judged", func(t *testing.T, path string) { cr67WriteFile(t, path, append(bytes.Clone(equal), 0x41), 0o600) },
			judgeNewKey, "has more than 32 bytes, and a key file has exactly 32", nil},
		{"32 spaces, judged", func(t *testing.T, path string) { cr67WriteFile(t, path, bytes.Repeat([]byte(" "), 32), 0o600) },
			judgeNewKey, "holds 32 equal bytes; a key is 32 random bytes", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "key")
			tc.setup(t, path)
			key, err := cr67Read(t, path, cr67Euid(), tc.judge)
			what := "readKeyFile of " + tc.name
			if tc.want == "" {
				if err != nil {
					t.Fatalf("%s: %v, want the key (%s)", what, err, cr67ReadRef)
				}
				cr67WantKey(t, what, cr67ReadRef, key, tc.key)
				return
			}
			quoted := strconv.QuoteToASCII(path)
			cr67WantText(t, what, cr67ReadRef, err, "the key file "+quoted+" "+strings.Replace(tc.want, "chmod 600 PATH", "chmod 600 "+quoted, 1))
			if key != nil {
				t.Errorf("%s gave a key beside the error, want nil (%s)", what, cr67ReadRef)
			}
			if tc.name == "missing" && !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s: the error %v does not match fs.ErrNotExist, want KF1 to match the system's error (%s)", what, err, cr67ReadRef)
			}
		})
	}
}

// TestReadKeyFileModes is KF4 for each of the six bits of the group and of others, and
// for all at once: the mode is nine bits as four octal digits (ADR 0062 section 8).
func TestReadKeyFileModes(t *testing.T) {
	path := cr67PutKey(t, filepath.Join(t.TempDir(), "key"), "modes")
	quoted := strconv.QuoteToASCII(path)
	for _, mode := range []fs.FileMode{0o640, 0o620, 0o610, 0o604, 0o602, 0o601, 0o677, 0o777, 0o444} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatalf("setup: Chmod: %v", err)
		}
		key, err := cr67Read(t, path, cr67Euid(), nil)
		what := fmt.Sprintf("readKeyFile of a file with mode %04o", uint32(mode))
		cr67WantText(t, what, cr67ReadRef, err, fmt.Sprintf(
			"the key file %s has mode %04o, and only its owner may have access; run chmod 600 %s", quoted, uint32(mode), quoted))
		if key != nil {
			t.Errorf("%s gave a key beside the error, want nil (%s)", what, cr67ReadRef)
		}
	}
}

// TestReadKeyFileThatMayNotBeRead is KF1 for a file that strata may not open (ADR 0062
// section 8).
func TestReadKeyFileThatMayNotBeRead(t *testing.T) {
	cr67NotRoot(t)
	path := filepath.Join(t.TempDir(), "key")
	cr67WriteFile(t, path, cr67KeyOf("closed"), 0)
	_, err := cr67Read(t, path, cr67Euid(), nil)
	cr67WantText(t, "readKeyFile of a file with mode 0", cr67ReadRef, err,
		"the key file "+strconv.QuoteToASCII(path)+" cannot be read: "+syscall.EACCES.Error())
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("readKeyFile of a file with mode 0: %v does not match fs.ErrPermission (%s)", err, cr67ReadRef)
	}
}

// TestReadKeyFileOfAnotherOwner is KF3 for the open file, and that it comes before KF4
// and KF5 (ADR 0062 section 8). The test's own file belongs to another user for a
// strata that runs under another uid.
func TestReadKeyFileOfAnotherOwner(t *testing.T) {
	cr67NotRoot(t)
	path := filepath.Join(t.TempDir(), "key")
	other := cr67Euid() + 1
	want := fmt.Sprintf("the key file %s belongs to uid %d; it must belong to uid %d, which strata runs as, or to root",
		strconv.QuoteToASCII(path), cr67Euid(), other)
	for _, tc := range []struct {
		name string
		b    []byte
		mode fs.FileMode
	}{
		{"a sound file", cr67KeyOf("owner"), 0o600},
		{"mode 0644 and 5 bytes", cr67KeyOf("owner")[:5], 0o644},
	} {
		cr67WriteFile(t, path, tc.b, tc.mode)
		_, err := cr67Read(t, path, other, nil)
		cr67WantText(t, "readKeyFile of another owner's file, "+tc.name, cr67ReadRef, err, want)
	}
}

// TestJudgeKeyFile is KF2 to KF4 of ADR 0062 section 8 as a pure function: the owner is
// euid or root, and the first rule that is broken gives the text.
func TestJudgeKeyFile(t *testing.T) {
	const (
		path    = "/etc/strata key"
		regular = `the key file "/etc/strata key" is not a regular file, and a key file must be one`
		owner   = `the key file "/etc/strata key" belongs to uid 502; it must belong to uid 501, which strata runs as, or to root`
	)
	open := func(mode string) string {
		return `the key file "/etc/strata key" has mode ` + mode + `, and only its owner may have access; run chmod 600 "/etc/strata key"`
	}
	for _, tc := range []struct {
		name  string
		mode  fs.FileMode
		owner uint32
		want  string
	}{
		{"the owner is euid", 0o600, 501, ""},
		{"the owner is root", 0o600, 0, ""},
		{"the owner is another", 0o600, 502, owner},
		{"mode 0400", 0o400, 501, ""},
		{"mode 0700", 0o700, 501, ""},
		{"mode 0", 0, 501, ""},
		{"root's file, open to all", 0o644, 0, open("0644")},
		{"group may read", 0o640, 501, open("0640")},
		{"group may write", 0o620, 501, open("0620")},
		{"group may run", 0o610, 501, open("0610")},
		{"others may read", 0o604, 501, open("0604")},
		{"others may write", 0o602, 501, open("0602")},
		{"others may run", 0o601, 501, open("0601")},
		{"only others may read", 0o004, 501, open("0004")},
		{"nine bits, without setuid", fs.ModeSetuid | 0o755, 501, open("0755")},
		{"a directory", fs.ModeDir | 0o600, 501, regular},
		{"a FIFO", fs.ModeNamedPipe | 0o600, 501, regular},
		{"a socket", fs.ModeSocket | 0o600, 501, regular},
		{"a device", fs.ModeDevice | fs.ModeCharDevice | 0o600, 501, regular},
		{"a directory of another, open", fs.ModeDir | 0o755, 502, regular},
		{"another's file, open", 0o644, 502, owner},
	} {
		err := judgeKeyFile(path, tc.mode, tc.owner, 501)
		what := "judgeKeyFile, " + tc.name
		if tc.want != "" {
			cr67WantText(t, what, cr67ReadRef, err, tc.want)
		} else if err != nil {
			t.Errorf("%s: %v, want no error (%s)", what, err, cr67ReadRef)
		}
	}
}

// TestJudgeNewKey is KF7 and KF8 of ADR 0062 section 8: 32 equal bytes, and 32 bytes
// that are all 0x20 to 0x7e, 0x09, 0x0a or 0x0d. One byte that is no text is enough.
func TestJudgeNewKey(t *testing.T) {
	const (
		equal = "holds 32 equal bytes; a key is 32 random bytes"
		text  = "holds only text; a key is 32 random bytes"
	)
	with := func(last ...byte) []byte {
		b := []byte("0123456789abcdef0123456789abcdef")
		copy(b[32-len(last):], last)
		return b
	}
	for _, tc := range []struct {
		name string
		key  []byte
		want string
	}{
		{"32 zero bytes", make([]byte, 32), equal},
		{"32 bytes of 0xff", bytes.Repeat([]byte{0xff}, 32), equal},
		{"32 times the letter a", bytes.Repeat([]byte("a"), 32), equal},
		{"31 zero bytes and a 1", append(make([]byte, 31), 1), ""},
		{"hex", with(), text},
		{"a line feed at the end", with('\n'), text},
		{"a tab, a line feed and a carriage return", with('\t', '\n', '\r'), text},
		{"the lowest and the highest character", with(0x20, 0x7e), text},
		{"0x1f", with(0x1f), ""},
		{"0x7f", with(0x7f), ""},
		{"0x08", with(0x08), ""},
		{"0x0b", with(0x0b), ""},
		{"0x0c", with(0x0c), ""},
		{"0x0e", with(0x0e), ""},
		{"0x80", with(0x80), ""},
		{"0", with(0), ""},
		{"a random key", cr67KeyOf("judge"), ""},
	} {
		err := judgeNewKey(tc.key)
		what := "judgeNewKey of " + tc.name
		if tc.want != "" {
			cr67WantText(t, what, cr67ReadRef, err, tc.want)
		} else if err != nil {
			t.Errorf("%s: %v, want no error (%s)", what, err, cr67ReadRef)
		}
	}
}

// TestCreateJudgesTheContentOfTheKey is KF7 and KF8 through strata admin create, with and
// without --resume: status 1, and the bucket is not opened (ADR 0062 section 8; ADR
// 0067 section 12).
func TestCreateJudgesTheContentOfTheKey(t *testing.T) {
	for _, tc := range []struct {
		name string
		b    []byte
		want string
	}{
		{"31 printable characters and a line feed", []byte("0123456789 0123456789 012345678\n"), "holds only text; a key is 32 random bytes"},
		{"32 equal bytes", bytes.Repeat([]byte{0xa5}, 32), "holds 32 equal bytes; a key is 32 random bytes"},
	} {
		for _, extra := range [][]string{nil, {"--resume"}} {
			what := fmt.Sprintf("strata admin create %q with a key file of %s", extra, tc.name)
			base := t.TempDir()
			path := filepath.Join(base, "key")
			cr67WriteFile(t, path, tc.b, 0o600)
			before := cr67Tree(t, base)
			got := cr67Run(t, t.Context(), cr67NoOpen(t, what, cr67ReadRef), cr67Args(filepath.Join(base, "bucket"), path, extra...)...)
			cr67WantStop(t, what, cr67ReadRef, got, 1, "the key file "+strconv.QuoteToASCII(path)+" "+tc.want)
			cr67WantSame(t, what, cr67ReadRef, base, before)
		}
	}
}

// TestCreateAdvisesGenerateKey is the advice that strata admin create adds to KF1, only where
// --generate-key can help (ADR 0062 section 8; ADR 0067 section 13, test 45).
func TestCreateAdvisesGenerateKey(t *testing.T) {
	const advice = "; to make a new key file, give --generate-key"
	missing := syscall.ENOENT.Error()
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, base string) string // returns the path of the key file
		extra []string
		want  string // what follows "cannot be read: "
	}{
		{"a missing file", func(_ *testing.T, base string) string { return base + "/key" }, nil, missing + advice},
		{"a missing file in the working directory", func(t *testing.T, base string) string {
			t.Chdir(base)
			return "key"
		}, nil, missing + advice},
		{"a missing file, with --resume", func(_ *testing.T, base string) string { return base + "/key" }, []string{"--resume"}, missing},
		{"a missing directory", func(_ *testing.T, base string) string { return base + "/nothing/key" }, nil, missing},
		{"a link that leads nowhere", func(t *testing.T, base string) string {
			return cr67Link(t, base+"/nothing", base+"/key")
		}, nil, missing},
		{"a link to a missing file in the bucket", func(t *testing.T, base string) string {
			return cr67Link(t, base+"/bucket/key", base+"/key")
		}, nil, missing},
		{"a link in a loop", func(t *testing.T, base string) string {
			return cr67Link(t, base+"/key", base+"/key")
		}, nil, syscall.ELOOP.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			dir := cr67Mkdir(t, base+"/bucket")
			path := tc.setup(t, base)
			before := cr67Tree(t, base)
			what := "strata admin create with " + tc.name + " as the key file"
			got := cr67Run(t, t.Context(), cr67NoOpen(t, what, cr67ReadRef), cr67Args(dir, path, tc.extra...)...)
			cr67WantStop(t, what, cr67ReadRef, got, 1, "the key file "+strconv.QuoteToASCII(path)+" cannot be read: "+tc.want)
			cr67WantSame(t, what, cr67ReadRef, base, before)
		})
	}
}

// TestMakeKeyFile is property 19 of ADR 0062 section 14: a key file of 32 bytes that a
// reader accepts, with the key that makeKeyFile returns, and another key at each run.
func TestMakeKeyFile(t *testing.T) {
	base := t.TempDir()
	var made [][]byte
	for _, name := range []string{"one", "two"} {
		path := filepath.Join(base, name)
		var written [][]byte
		env := processCreateEnv()
		write := env.write
		env.write = func(f *os.File, b []byte) (int, error) {
			written = append(written, bytes.Clone(b))
			return write(f, b)
		}
		key, err := makeKeyFile(path, env)
		if err != nil {
			t.Fatalf("makeKeyFile(%q): %v (%s)", path, err, cr67MakeRef)
		}
		cr67WantKeyFile(t, "makeKeyFile", cr67MakeRef, path)
		b := cr67ReadFile(t, path)
		if len(written) != 1 || !bytes.Equal(written[0], b) {
			t.Errorf("makeKeyFile called env.write %d times, want once with the 32 bytes of the file (ADR 0067 section 12)", len(written))
		}
		cr67WantKey(t, "makeKeyFile", cr67MakeRef, key, b)
		again, err := cr67Read(t, path, cr67Euid(), judgeNewKey)
		if err != nil {
			t.Errorf("readKeyFile of what makeKeyFile made: %v, want that it accepts it (%s)", err, cr67MakeRef)
		} else {
			cr67WantKey(t, "readKeyFile of what makeKeyFile made", cr67MakeRef, again, b)
		}
		made = append(made, b)
	}
	if bytes.Equal(made[0], made[1]) {
		t.Errorf("makeKeyFile made the same key twice, want 32 new random bytes at each run (%s)", cr67MakeRef)
	}
}

// TestMakeKeyFileUnderEveryUmask is property 19 of ADR 0062 section 14: the mode is
// exactly 0600 under the umasks 0, 0077 and 0777. The directory exists before the umask
// changes, since a directory made under 0777 could not be used.
func TestMakeKeyFileUnderEveryUmask(t *testing.T) {
	base := t.TempDir()
	for _, umask := range []int{0, 0o077, 0o777} {
		what := fmt.Sprintf("makeKeyFile under the umask %04o", umask)
		path := filepath.Join(base, fmt.Sprintf("key-%04o", umask))
		key, err := func() (*seal.Key, error) {
			old := syscall.Umask(umask)
			defer syscall.Umask(old)
			return makeKeyFile(path, processCreateEnv())
		}()
		if err != nil {
			t.Errorf("%s: %v (%s)", what, err, cr67MakeRef)
			continue
		}
		cr67WantKeyFile(t, what, cr67MakeRef, path)
		cr67WantKey(t, what, cr67MakeRef, key, cr67ReadFile(t, path))
	}
}

// TestMakeKeyFileWhereSomethingIs is KF9 of ADR 0062 section 8, for makeKeyFile and for
// strata admin create --generate-key: whatever is at the path stays as it is, and the target
// of a link is not made. After KF9 nothing is said of a key file of this run.
func TestMakeKeyFileWhereSomethingIs(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, path string)
	}{
		{"a key file", func(t *testing.T, path string) { cr67PutKey(t, path, "there") }},
		{"an empty file", func(t *testing.T, path string) { cr67WriteFile(t, path, nil, 0o600) }},
		{"a directory", func(t *testing.T, path string) { cr67Mkdir(t, path) }},
		{"a link to a key file", func(t *testing.T, path string) { cr67Link(t, cr67PutKey(t, path+".target", "there"), path) }},
		{"a link to a missing file", func(t *testing.T, path string) { cr67Link(t, path+".target", path) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			path := base + "/key"
			tc.setup(t, path)
			before := cr67Tree(t, base)
			want := "something is already at " + strconv.QuoteToASCII(path) +
				", so no key file was made; to use a key file that is there, leave out --generate-key"

			key, err := makeKeyFile(path, processCreateEnv())
			cr67WantText(t, "makeKeyFile over "+tc.name, cr67MakeRef, err, want)
			if key != nil {
				t.Errorf("makeKeyFile over %s gave a key beside the error, want nil (%s)", tc.name, cr67MakeRef)
			}
			cr67WantSame(t, "makeKeyFile over "+tc.name, cr67MakeRef, base, before)

			what := "strata admin create --generate-key over " + tc.name
			got := cr67Run(t, t.Context(), processCreateEnv(), cr67Args(base+"/bucket", path, "--generate-key")...)
			cr67WantStop(t, what, cr67MakeRef, got, 1, want)
			cr67WantSame(t, what, cr67MakeRef, base, before)
		})
	}
}

// TestMakeKeyFileWithoutADirectory is KF10 of ADR 0062 section 8. The directory of the
// key file is not made, and neither is that of the bucket.
func TestMakeKeyFileWithoutADirectory(t *testing.T) {
	base := t.TempDir()
	path := base + "/nothing/key"
	before := cr67Tree(t, base)
	want := "the key file " + strconv.QuoteToASCII(path) + " could not be made: " + syscall.ENOENT.Error()
	_, err := makeKeyFile(path, processCreateEnv())
	cr67WantText(t, "makeKeyFile in a missing directory", cr67MakeRef, err, want)
	got := cr67Run(t, t.Context(), processCreateEnv(), cr67Args(base+"/bucket", path, "--generate-key")...)
	cr67WantStop(t, "strata admin create --generate-key in a missing directory", cr67MakeRef, got, 1, want)
	cr67WantSame(t, "strata admin create --generate-key in a missing directory", cr67MakeRef, base, before)
}

// TestMakeKeyFileThatFails is KF11 of ADR 0062 section 8: a write that fails or is
// short, and a sync of the file or of its directory that fails. The file is gone, no
// store was written, and the missing directory of the bucket is not made.
func TestMakeKeyFileThatFails(t *testing.T) {
	failure := errors.New("injected failure")
	failSync := func(env *createEnv, at int) {
		calls, sync := 0, env.sync
		env.sync = func(f *os.File) error {
			if calls++; calls == at {
				return failure
			}
			return sync(f)
		}
	}
	for _, tc := range []struct {
		name   string
		change func(env *createEnv)
		reason string
	}{
		{"a write that fails", func(env *createEnv) {
			env.write = func(*os.File, []byte) (int, error) { return 0, failure }
		}, "injected failure"},
		{"a write that fails after 10 bytes", func(env *createEnv) {
			write := env.write
			env.write = func(f *os.File, b []byte) (int, error) {
				n, err := write(f, b[:10])
				return n, errors.Join(err, failure)
			}
		}, "injected failure"},
		{"a write that fails with a path error", func(env *createEnv) {
			env.write = func(f *os.File, _ []byte) (int, error) {
				return 0, &fs.PathError{Op: "write", Path: f.Name(), Err: syscall.ENOSPC}
			}
		}, syscall.ENOSPC.Error()},
		{"a short write", func(env *createEnv) {
			write := env.write
			env.write = func(f *os.File, b []byte) (int, error) { return write(f, b[:31]) }
		}, "short write"},
		{"a sync of the file that fails", func(env *createEnv) { failSync(env, 1) }, "injected failure"},
		{"a sync of the directory that fails", func(env *createEnv) { failSync(env, 2) }, "injected failure"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			path := base + "/key"
			before := cr67Tree(t, base)
			want := "the key file " + strconv.QuoteToASCII(path) + " could not be made, and what was there of it was removed: " + tc.reason

			env := processCreateEnv()
			tc.change(&env)
			key, err := makeKeyFile(path, env)
			cr67WantText(t, "makeKeyFile after "+tc.name, cr67MakeRef, err, want)
			if key != nil {
				t.Errorf("makeKeyFile after %s gave a key beside the error, want nil (%s)", tc.name, cr67MakeRef)
			}
			cr67WantSame(t, "makeKeyFile after "+tc.name, cr67MakeRef, base, before)

			what := "strata admin create --generate-key after " + tc.name
			env = processCreateEnv()
			tc.change(&env)
			// The key that failed is in no file, so the run records it here.
			var drawn []byte
			write := env.write
			env.write = func(f *os.File, b []byte) (int, error) {
				drawn = bytes.Clone(b)
				return write(f, b)
			}
			args := cr67Args(base+"/bucket", path, "--generate-key")
			got := cr67Run(t, t.Context(), env, args...)
			cr67WantStop(t, what, cr67MakeRef, got, 1, want)
			cr67WantNoKey(t, args, got, drawn)
			cr67WantSame(t, what, cr67MakeRef, base, before)
		})
	}
}

// TestMakeKeyFileLeavesTheFileOfAnother is KF12 of ADR 0062 section 8, where another
// file is at the path at the moment of the failure: strata removes only its own.
func TestMakeKeyFileLeavesTheFileOfAnother(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	other := []byte("a file of somebody else")
	env := processCreateEnv()
	env.write = func(*os.File, []byte) (int, error) {
		if err := os.Remove(path); err != nil {
			t.Errorf("setup: Remove: %v", err)
		}
		if err := os.WriteFile(path, other, 0o600); err != nil {
			t.Errorf("setup: WriteFile: %v", err)
		}
		return 0, errors.New("injected failure")
	}
	_, err := makeKeyFile(path, env)
	cr67WantText(t, "makeKeyFile where another file took the place", cr67MakeRef, err, "the key file "+strconv.QuoteToASCII(path)+
		" could not be made, and a part of it can still be there; if it is, delete it before the next try: injected failure; "+
		"something else is there now")
	if got := cr67ReadFile(t, path); !bytes.Equal(got, other) {
		t.Errorf("makeKeyFile changed the file of another to %q, want %q (%s)", got, other, cr67MakeRef)
	}
}

// TestMakeKeyFileKeepsTheFileOpen is ADR 0062 section 8, strata removes only its own
// file: the new file is still open at the sync of its directory, since a file system can
// give the number of a closed and removed file to the next one. Another file that is at
// the path when that sync fails stays, with KF12.
func TestMakeKeyFileKeepsTheFileOpen(t *testing.T) {
	other := []byte("a file of somebody else")
	for _, replace := range []bool{false, true} {
		what := fmt.Sprintf("makeKeyFile, where another file takes the place before the second sync: %v", replace)
		path := filepath.Join(t.TempDir(), "key")
		var file *os.File
		calls := 0
		env := processCreateEnv()
		sync := env.sync
		env.sync = func(f *os.File) error {
			if calls++; calls == 1 {
				file = f
				return sync(f)
			}
			if _, err := file.Stat(); err != nil {
				t.Errorf("%s: at the sync of the directory, Stat of the open key file gives %v, want that it is still open (%s)", what, err,
					cr67MakeRef)
			}
			if !replace {
				return sync(f)
			}
			if err := os.Remove(path); err != nil {
				t.Errorf("setup: Remove: %v", err)
			}
			if err := os.WriteFile(path, other, 0o600); err != nil {
				t.Errorf("setup: WriteFile: %v", err)
			}
			return errors.New("injected failure")
		}
		key, err := makeKeyFile(path, env)
		if calls != 2 {
			t.Errorf("%s called env.sync %d times, want 2 (ADR 0067 section 12)", what, calls)
		}
		if !replace {
			if err != nil {
				t.Errorf("%s: %v (%s)", what, err, cr67MakeRef)
				continue
			}
			cr67WantKey(t, what, cr67MakeRef, key, cr67ReadFile(t, path))
			continue
		}
		cr67WantText(t, what, cr67MakeRef, err, "the key file "+strconv.QuoteToASCII(path)+
			" could not be made, and a part of it can still be there; if it is, delete it before the next try: injected failure; "+
			"something else is there now")
		if got := cr67ReadFile(t, path); !bytes.Equal(got, other) {
			t.Errorf("%s changed the file of another to %q, want %q (%s)", what, got, other, cr67MakeRef)
		}
	}
}

// cr67WantCleared requires that b, which is a buffer of strata and no copy, holds 32
// zero bytes.
func cr67WantCleared(t *testing.T, what string, b []byte) {
	t.Helper()
	if !bytes.Equal(b, make([]byte, 32)) {
		zero := bytes.Count(b, []byte{0})
		t.Errorf("%s: its buffer of the key has %d bytes, of which %d are zero, want 32 zero bytes (ADR 0067 section 12, No function "+
			"returns the bytes of a key)", what, len(b), zero)
	}
}

// TestKeyFileBuffersAreCleared is ADR 0067 section 12: readKeyFile and makeKeyFile clear
// their buffers, after a success and after a failure. The test keeps the very slice that
// judge and env.write get.
func TestKeyFileBuffersAreCleared(t *testing.T) {
	failure := errors.New("injected failure")
	for _, fails := range []error{nil, failure} {
		what := fmt.Sprintf("readKeyFile, where judge gives %v", fails)
		b := cr67KeyOf("cleared")
		path := cr67PutKey(t, filepath.Join(t.TempDir(), "key"), "cleared")
		var kept []byte
		key, err := readKeyFile(path, cr67Euid(), func(key []byte) error {
			if !bytes.Equal(key, b) {
				t.Errorf("%s: judge did not get the 32 bytes of the file (%s)", what, cr67ReadRef)
			}
			kept = key
			return fails
		})
		if (err != nil) != (fails != nil) {
			t.Errorf("%s: the error is %v (%s)", what, err, cr67ReadRef)
		}
		cr67WantCleared(t, what, kept)
		if err == nil {
			cr67WantKey(t, what, cr67ReadRef, key, b)
		}
	}
	for _, tc := range []struct {
		name          string
		write         error
		syncAt, syncs int // the sync that fails, or 0, and how many there are
	}{
		{"a success", nil, 0, 2},
		{"a write that fails", failure, 0, 0},
		{"a sync of the file that fails", nil, 1, 1},
		{"a sync of the directory that fails", nil, 2, 2},
	} {
		what := "makeKeyFile, " + tc.name
		path := filepath.Join(t.TempDir(), "key")
		env := processCreateEnv()
		write, sync := env.write, env.sync
		var kept []byte
		calls := 0
		env.write = func(f *os.File, b []byte) (int, error) {
			kept = b
			if tc.write != nil {
				return 0, tc.write
			}
			return write(f, b)
		}
		env.sync = func(f *os.File) error {
			if calls++; calls == tc.syncAt {
				return failure
			}
			return sync(f)
		}
		key, err := makeKeyFile(path, env)
		if calls != tc.syncs || (err != nil) != (tc.write != nil || tc.syncAt != 0) {
			t.Errorf("%s: %d syncs and the error %v, want %d syncs (%s)", what, calls, err, tc.syncs, cr67MakeRef)
		}
		cr67WantCleared(t, what, kept)
		if err == nil {
			cr67WantKey(t, what, cr67MakeRef, key, cr67ReadFile(t, path))
		}
	}
}

// TestProcessCreateEnvReportsAFailure is ADR 0067 section 12: the write and the sync of
// a real run return the error of the system, here that of a closed file.
func TestProcessCreateEnvReportsAFailure(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "file"))
	if err != nil {
		t.Fatalf("setup: Create: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("setup: Close: %v", err)
	}
	env := processCreateEnv()
	if err := env.sync(f); !errors.Is(err, os.ErrClosed) {
		t.Errorf("processCreateEnv().sync of a closed file gives %v, want an error that matches os.ErrClosed (ADR 0067 section 12)", err)
	}
	if _, err := env.write(f, cr67KeyOf("closed")); !errors.Is(err, os.ErrClosed) {
		t.Errorf("processCreateEnv().write to a closed file gives %v, want an error that matches os.ErrClosed (ADR 0067 section 12)", err)
	}
}

// TestMakeKeyFileThatCannotBeRemoved is KF12 of ADR 0062 section 8, where the removal
// itself fails: the error has both reasons.
func TestMakeKeyFileThatCannotBeRemoved(t *testing.T) {
	cr67NotRoot(t)
	dir := cr67Mkdir(t, filepath.Join(t.TempDir(), "keys"))
	path := filepath.Join(dir, "key")
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Errorf("cleanup: Chmod: %v", err)
		}
	})
	env := processCreateEnv()
	env.write = func(*os.File, []byte) (int, error) {
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Errorf("setup: Chmod: %v", err)
		}
		return 0, errors.New("injected failure")
	}
	_, err := makeKeyFile(path, env)
	cr67WantText(t, "makeKeyFile whose file cannot be removed", cr67MakeRef, err, "the key file "+strconv.QuoteToASCII(path)+
		" could not be made, and a part of it can still be there; if it is, delete it before the next try: injected failure; "+
		syscall.EACCES.Error())
}

// TestMakeKeyFileSyncsTheFileAndThenItsDirectory is property 19 of ADR 0062 section 14:
// env.sync gets the open key file, which is whole by then, and after it the open
// directory that parentDir names (ADR 0067 section 12). A path with ".." after a link
// shows that nothing is shortened as text.
func TestMakeKeyFileSyncsTheFileAndThenItsDirectory(t *testing.T) {
	base := t.TempDir()
	cr67Mkdir(t, base+"/other/sub")
	cr67Link(t, base+"/other/sub", base+"/link")
	for _, tc := range []struct{ name, path, dir string }{
		{"a plain path", base + "/key", base},
		{"a path with .. after a link", cr67Dots(t, base+"/link/../key"), base + "/other"},
	} {
		var synced []string
		env := processCreateEnv()
		sync := env.sync
		env.sync = func(f *os.File) error {
			info, err := f.Stat()
			if err != nil {
				t.Errorf("%s: Stat of what env.sync got: %v (%s)", tc.name, err, cr67MakeRef)
				return err
			}
			place := tc.dir
			if len(synced) == 0 {
				place = tc.dir + "/key"
				if info.Size() != 32 {
					t.Errorf("%s: the file has %d bytes at its sync, want 32 (%s)", tc.name, info.Size(), cr67MakeRef)
				}
			}
			at, err := os.Stat(place)
			if err != nil || !os.SameFile(info, at) {
				t.Errorf("%s: sync %d got %q, want %q (%v; %s)", tc.name, len(synced)+1, f.Name(), place, err, cr67MakeRef)
			}
			kind := "file"
			if info.IsDir() {
				kind = "directory"
			}
			synced = append(synced, kind)
			return sync(f)
		}
		key, err := makeKeyFile(tc.path, env)
		if err != nil {
			t.Errorf("%s: makeKeyFile: %v (%s)", tc.name, err, cr67MakeRef)
			continue
		}
		cr67WantKey(t, "makeKeyFile, "+tc.name, cr67MakeRef, key, cr67ReadFile(t, tc.dir+"/key"))
		if want := []string{"file", "directory"}; !slices.Equal(synced, want) {
			t.Errorf("%s: makeKeyFile synced %q, want %q (%s)", tc.name, synced, want, cr67MakeRef)
		}
	}
}
