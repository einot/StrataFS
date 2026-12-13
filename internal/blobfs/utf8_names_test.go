package blobfs

// Clean-room tests for #215, where a restart changed a name that is not valid
// UTF-8, written without reading the implementation, from ADR 0047
// (docs/adr/0047-a-name-that-is-not-valid-utf-8-is-refused.md) section 1 (what
// is refused), section 3 (the definition) and section 4 (the order of the
// checks), and from the doc comment of vfs.FS.
//
// Covered:
//
//   - TestNonUTF8NameIsRefused (sections 1 and 3)
//   - TestNonUTF8LinkTargetIsRefused (section 1)
//   - TestNonUTF8LinkTargetIsRefusedFirst (section 4)
//   - TestNonUTF8NameIsOnlyRefusedWhereItWouldBeAdded (section 1)
//   - TestNonUTF8NameRefusalOrder (section 4)
//   - TestWhatIsConfirmedKeepsItsNameAfterARemount (the fault of #215)
//   - TestValidNamesSurviveARemount (section 3)
//
// The snapshot is JSON, whose encoder replaces a byte that is not valid UTF-8
// with U+FFFD, so before the fix such a name changed at a clean stop and a new
// mount. Each test's comment says what of it passes without the fix.
//
// Every character that is not printable ASCII is written as a Go escape. The
// helpers newTestFS, mustCreate, mustWrite, readAll, quietLog and testCaller
// are fs_test.go's; this file's own are prefixed un215.

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"strata/internal/store"
	"strata/internal/vfs"
)

// un215BadNames returns names that are not valid UTF-8, each for a reason of
// its own (ADR 0047 section 3).
func un215BadNames(t *testing.T) []string {
	t.Helper()
	bad := []string{
		"\xff",
		"r\xe9sum\xe9.txt",
		"caf\xc3",          // a sequence cut short
		"ok\x80",           // a stray continuation byte
		"\xc0\xaf",         // an overlong form
		"\xed\xa0\x80",     // an encoded surrogate
		"\xf4\x90\x80\x80", // above U+10FFFF
		"\U0000fffd\xe9",   // a genuine U+FFFD, then a bad byte
	}
	for _, name := range bad {
		if utf8.ValidString(name) {
			t.Fatalf("setup: %q is valid UTF-8, so it tests nothing here", name)
		}
	}
	return bad
}

// un215Adder is one way to add a name to a directory. A rename takes the file
// "file" or the directory "sub" from the directory from; the others ignore
// from.
type un215Adder struct {
	what string
	add  func(fs *FS, c vfs.Caller, from, dir vfs.Handle, name string) error
}

// un215Adders is every call that adds a name (ADR 0047 section 1).
var un215Adders = []un215Adder{
	{"Create with excl false", func(fs *FS, c vfs.Caller, from, dir vfs.Handle, name string) error {
		_, _, err := fs.Create(context.Background(), c, dir, name, vfs.SetAttr{}, false)
		return err
	}},
	{"Create with excl true", func(fs *FS, c vfs.Caller, from, dir vfs.Handle, name string) error {
		_, _, err := fs.Create(context.Background(), c, dir, name, vfs.SetAttr{}, true)
		return err
	}},
	{"CreateExclusive", func(fs *FS, c vfs.Caller, from, dir vfs.Handle, name string) error {
		_, _, err := fs.CreateExclusive(context.Background(), c, dir, name, [8]byte{1, 2, 3, 4, 5, 6, 7, 8})
		return err
	}},
	{"Mkdir", func(fs *FS, c vfs.Caller, from, dir vfs.Handle, name string) error {
		_, _, err := fs.Mkdir(context.Background(), c, dir, name, vfs.SetAttr{})
		return err
	}},
	{"Symlink", func(fs *FS, c vfs.Caller, from, dir vfs.Handle, name string) error {
		_, _, err := fs.Symlink(context.Background(), c, dir, name, "file", vfs.SetAttr{})
		return err
	}},
	{"Rename of a file", func(fs *FS, c vfs.Caller, from, dir vfs.Handle, name string) error {
		return fs.Rename(context.Background(), c, from, "file", dir, name)
	}},
	{"Rename of a directory", func(fs *FS, c vfs.Caller, from, dir vfs.Handle, name string) error {
		return fs.Rename(context.Background(), c, from, "sub", dir, name)
	}},
}

// un215Mkdir makes a directory of mode 0755 as testCaller.
func un215Mkdir(t *testing.T, fs *FS, parent vfs.Handle, name string) vfs.Handle {
	t.Helper()
	mode := uint32(0o755)
	h, _, err := fs.Mkdir(context.Background(), testCaller, parent, name, vfs.SetAttr{Mode: &mode})
	if err != nil {
		t.Fatalf("setup: Mkdir(%q) = %v", name, err)
	}
	return h
}

// un215Dir makes a directory of mode 0755 in the root that holds the file
// "file" and the directory "sub", the sources of un215Adders' renames.
func un215Dir(t *testing.T, fs *FS, name string) vfs.Handle {
	t.Helper()
	dir := un215Mkdir(t, fs, fs.Root(), name)
	mustCreate(t, fs, dir, "file")
	un215Mkdir(t, fs, dir, "sub")
	return dir
}

// un215List returns the names ReadDir lists in dir, sorted, without "." and
// "..". A name that is listed twice is returned twice.
func un215List(t *testing.T, fs *FS, dir vfs.Handle) []string {
	t.Helper()
	var listed []string
	var cookie uint64
	var verf [8]byte
	for page := 0; page < 1000; page++ {
		entries, eof, outVerf, err := fs.ReadDir(context.Background(), testCaller, dir, cookie, verf, 4096, false)
		if err != nil {
			t.Fatalf("ReadDir: %v", err)
		}
		for _, e := range entries {
			cookie = e.Cookie
			if e.Name != "." && e.Name != ".." {
				listed = append(listed, e.Name)
			}
		}
		if eof {
			slices.Sort(listed)
			return listed
		}
		if len(entries) == 0 {
			t.Fatal("ReadDir made no progress")
		}
		verf = outVerf
	}
	t.Fatal("ReadDir did not reach the end of the directory")
	return nil
}

// un215State is what a refused call must leave as it was.
type un215State struct {
	names        []string
	mtime, ctime time.Time
}

func un215StateOf(t *testing.T, fs *FS, dir vfs.Handle) un215State {
	t.Helper()
	attr, err := fs.GetAttr(context.Background(), dir)
	if err != nil {
		t.Fatalf("GetAttr of the directory: %v", err)
	}
	return un215State{names: un215List(t, fs, dir), mtime: attr.MTime, ctime: attr.CTime}
}

// un215WantUnchanged checks that dir's names and times are still before's.
func un215WantUnchanged(t *testing.T, fs *FS, dir vfs.Handle, before un215State, what string) {
	t.Helper()
	after := un215StateOf(t, fs, dir)
	if !slices.Equal(after.names, before.names) {
		t.Errorf("%s: the directory lists %q, want %q as before: a refused call changes nothing", what, after.names,
			before.names)
	}
	if !after.mtime.Equal(before.mtime) {
		t.Errorf("%s: the directory's mtime went from %v to %v: a refused call changes nothing", what, before.mtime,
			after.mtime)
	}
	if !after.ctime.Equal(before.ctime) {
		t.Errorf("%s: the directory's ctime went from %v to %v: a refused call changes nothing", what, before.ctime,
			after.ctime)
	}
}

// un215Entry is what a name in a directory must be: its type, and the contents
// of a file or the target of a link.
type un215Entry struct {
	typ    vfs.FileType
	body   string
	target string
}

// un215Check checks that dir holds exactly want: ReadDir lists its names and no
// other, and Lookup finds each by its exact bytes, with its type, and with its
// contents or its target.
func un215Check(t *testing.T, fs *FS, dir vfs.Handle, want map[string]un215Entry, when string) {
	t.Helper()
	ctx := context.Background()
	names := make([]string, 0, len(want))
	for name := range want {
		names = append(names, name)
	}
	slices.Sort(names)

	if got := un215List(t, fs, dir); !slices.Equal(got, names) {
		t.Errorf("%s: ReadDir lists %q, want exactly %q", when, got, names)
	}
	for _, name := range names {
		e := want[name]
		h, attr, err := fs.Lookup(ctx, testCaller, dir, name)
		if err != nil {
			t.Errorf("%s: Lookup(%q) = %v, want it found", when, name, err)
			continue
		}
		if attr.Type != e.typ {
			t.Errorf("%s: Lookup(%q) finds type %d, want %d", when, name, attr.Type, e.typ)
			continue
		}
		switch e.typ {
		case vfs.TypeReg:
			if got := string(readAll(t, fs, h, len(e.body))); got != e.body {
				t.Errorf("%s: the file %q holds %q, want %q", when, name, got, e.body)
			}
		case vfs.TypeLnk:
			got, err := fs.ReadLink(ctx, h)
			if err != nil {
				t.Errorf("%s: ReadLink of %q = %v, want its target", when, name, err)
			} else if got != e.target {
				t.Errorf("%s: the link %q has the target %q, want %q", when, name, got, e.target)
			}
		}
	}
}

// un215Remount closes fs, which makes the final commit, and mounts its bucket
// again.
func un215Remount(t *testing.T, fs *FS, st *store.Local, readOnly bool) *FS {
	t.Helper()
	ctx := context.Background()
	if err := fs.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	again, err := New(ctx, Config{
		Store:     st,
		ChunkSize: 4096,
		OwnerUID:  501,
		OwnerGID:  20,
		ReadOnly:  readOnly,
		Log:       quietLog(),
	})
	if err != nil {
		t.Fatalf("remount: %v", err)
	}
	return again
}

// un215Find looks up a directory that the test made under a plain name.
func un215Find(t *testing.T, fs *FS, name string) vfs.Handle {
	t.Helper()
	h, _, err := fs.Lookup(context.Background(), testCaller, fs.Root(), name)
	if err != nil {
		t.Fatalf("Lookup(%q) in the root = %v, want it found", name, err)
	}
	return h
}

// TestNonUTF8NameIsRefused pins ADR 0047 section 1 for the name, over section
// 3's kinds of invalid UTF-8: each call that would add such a name returns
// ErrInval and changes nothing. Each case has a directory of its own, so that
// one name accepted by mistake does not change the answer to the next call.
//
// It fails without the fix.
func TestNonUTF8NameIsRefused(t *testing.T) {
	ctx := context.Background()
	fs, _, _ := newTestFS(t)

	for i, bad := range un215BadNames(t) {
		for j, a := range un215Adders {
			dir := un215Dir(t, fs, fmt.Sprintf("case-%d-%d", i, j))
			before := un215StateOf(t, fs, dir)
			what := fmt.Sprintf("%s, new name %q", a.what, bad)

			if err := a.add(fs, testCaller, dir, dir, bad); err != vfs.ErrInval {
				t.Errorf("%s = %v, want ErrInval", what, err)
			}
			un215WantUnchanged(t, fs, dir, before, what)
			if _, _, err := fs.Lookup(ctx, testCaller, dir, bad); err != vfs.ErrNoEnt {
				t.Errorf("%s: Lookup of the name afterwards = %v, want ErrNoEnt", what, err)
			}
			for _, source := range []string{"file", "sub"} {
				if _, _, err := fs.Lookup(ctx, testCaller, dir, source); err != nil {
					t.Errorf("%s: Lookup(%q) afterwards = %v, want it still found", what, source, err)
				}
			}
		}
	}
}

// TestNonUTF8LinkTargetIsRefused pins ADR 0047 section 1 for a link's target:
// Symlink returns ErrInval and makes no link, though the link's name is valid.
//
// It fails without the fix.
func TestNonUTF8LinkTargetIsRefused(t *testing.T) {
	ctx := context.Background()
	fs, _, _ := newTestFS(t)

	for i, target := range []string{"t\xe9", "a/\xff/b"} {
		dir := un215Dir(t, fs, fmt.Sprintf("case-%d", i))
		before := un215StateOf(t, fs, dir)
		what := fmt.Sprintf("Symlink with the target %q", target)

		if _, _, err := fs.Symlink(ctx, testCaller, dir, "link", target, vfs.SetAttr{}); err != vfs.ErrInval {
			t.Errorf("%s = %v, want ErrInval", what, err)
		}
		un215WantUnchanged(t, fs, dir, before, what)
		if _, _, err := fs.Lookup(ctx, testCaller, dir, "link"); err != vfs.ErrNoEnt {
			t.Errorf("%s: Lookup of the link afterwards = %v, want ErrNoEnt", what, err)
		}
	}
}

// TestNonUTF8LinkTargetIsRefusedFirst pins ADR 0047 section 4 for a link's
// target: Symlink refuses one that is not valid UTF-8 ahead of everything else,
// so ahead of a read-only mount's refusal, of permission, of the directory
// handle and of the name's own checks. In each subtest a valid target shows the
// refusal that would otherwise answer.
//
// Without the fix every subtest fails.
func TestNonUTF8LinkTargetIsRefusedFirst(t *testing.T) {
	// check makes the same Symlink with a valid target, which must fail with
	// one of others, and with a target that is not valid UTF-8.
	check := func(t *testing.T, fs *FS, c vfs.Caller, dir vfs.Handle, name string, others ...error) {
		t.Helper()
		ctx := context.Background()
		const bad = "t\xe9"
		if _, _, err := fs.Symlink(ctx, c, dir, name, "file", vfs.SetAttr{}); !slices.Contains(others, err) {
			t.Errorf("control: Symlink with the target %q = %v, want one of %v", "file", err, others)
		}
		if _, _, err := fs.Symlink(ctx, c, dir, name, bad, vfs.SetAttr{}); err != vfs.ErrInval {
			t.Errorf("Symlink with the target %q = %v, want ErrInval", bad, err)
		}
	}

	t.Run("before a read-only mount", func(t *testing.T) {
		rw, st, _ := newTestFS(t)
		un215Dir(t, rw, "dir")
		fs := un215Remount(t, rw, st, true)
		check(t, fs, testCaller, un215Find(t, fs, "dir"), "link", vfs.ErrROFS)
	})

	t.Run("before permission", func(t *testing.T) {
		fs, _, _ := newTestFS(t)
		dir := un215Dir(t, fs, "dir") // 501:20, mode 0755
		check(t, fs, vfs.Caller{UID: 502, GID: 30}, dir, "link", vfs.ErrAcces)
	})

	t.Run("before the directory handle", func(t *testing.T) {
		fs, _, _ := newTestFS(t)
		check(t, fs, testCaller, vfs.Handle{1, 2, 3}, "link", vfs.ErrBadHandle, vfs.ErrStale)
	})

	t.Run("before a name that is too long", func(t *testing.T) {
		fs, _, _ := newTestFS(t)
		dir := un215Dir(t, fs, "dir")
		check(t, fs, testCaller, dir, strings.Repeat("a", 256), vfs.ErrNameTooLong)
	})
}

// TestNonUTF8NameIsOnlyRefusedWhereItWouldBeAdded pins ADR 0047 section 1's
// other half: Lookup, Remove, Rmdir and Rename's fromName do not refuse such a
// name, and answer ErrNoEnt, since no directory holds one. Rename refuses the
// toName whatever fromName is.
//
// Without the fix only the renames from a bad name to a bad name fail here. The
// rest pins behaviour that must not change, and is expected to pass there.
func TestNonUTF8NameIsOnlyRefusedWhereItWouldBeAdded(t *testing.T) {
	ctx := context.Background()
	fs, _, _ := newTestFS(t)
	dir := un215Dir(t, fs, "dir")
	before := un215StateOf(t, fs, dir)

	for _, bad := range un215BadNames(t) {
		if _, _, err := fs.Lookup(ctx, testCaller, dir, bad); err != vfs.ErrNoEnt {
			t.Errorf("Lookup(%q) = %v, want ErrNoEnt", bad, err)
		}
		if err := fs.Remove(ctx, testCaller, dir, bad); err != vfs.ErrNoEnt {
			t.Errorf("Remove(%q) = %v, want ErrNoEnt", bad, err)
		}
		if err := fs.Rmdir(ctx, testCaller, dir, bad); err != vfs.ErrNoEnt {
			t.Errorf("Rmdir(%q) = %v, want ErrNoEnt", bad, err)
		}
		if err := fs.Rename(ctx, testCaller, dir, bad, dir, "valid"); err != vfs.ErrNoEnt {
			t.Errorf("Rename(%q, %q) = %v, want ErrNoEnt", bad, "valid", err)
		}
		for _, to := range []string{"other\xe9", bad} {
			if err := fs.Rename(ctx, testCaller, dir, bad, dir, to); err != vfs.ErrInval {
				t.Errorf("Rename(%q, %q) = %v, want ErrInval for the new name", bad, to, err)
			}
		}
	}
	un215WantUnchanged(t, fs, dir, before, "after every call")
}

// TestNonUTF8NameRefusalOrder pins ADR 0047 section 4: a mount that takes no
// changes refuses first, then a name over 255 bytes is too long, then this
// refusal comes, ahead of the size, the directory and the permission. Where a
// later check is what would answer otherwise, a valid name shows that it does.
//
// Without the fix the last three subtests fail. The first two pin behaviour
// that must not change, and are expected to pass there.
func TestNonUTF8NameRefusalOrder(t *testing.T) {
	const bad = "r\xe9sum\xe9.txt"

	// Passes without the fix too.
	t.Run("a read-only mount refuses first", func(t *testing.T) {
		rw, st, _ := newTestFS(t)
		un215Dir(t, rw, "dir")
		fs := un215Remount(t, rw, st, true)
		dir := un215Find(t, fs, "dir")
		for _, a := range un215Adders {
			if err := a.add(fs, testCaller, dir, dir, bad); err != vfs.ErrROFS {
				t.Errorf("%s, new name %q, on a read-only mount = %v, want ErrROFS", a.what, bad, err)
			}
		}
	})

	// Passes without the fix too.
	t.Run("a name that is too long is too long", func(t *testing.T) {
		fs, _, _ := newTestFS(t)
		dir := un215Dir(t, fs, "dir")
		long := strings.Repeat("a", 255) + "\xff"
		for _, a := range un215Adders {
			if err := a.add(fs, testCaller, dir, dir, long); err != vfs.ErrNameTooLong {
				t.Errorf("%s, new name of %d bytes that ends in %q = %v, want ErrNameTooLong", a.what, len(long),
					"\xff", err)
			}
		}
	})

	t.Run("before permission", func(t *testing.T) {
		fs, _, _ := newTestFS(t)
		dir := un215Dir(t, fs, "dir") // 501:20, mode 0755
		other := vfs.Caller{UID: 502, GID: 30}
		for _, a := range un215Adders {
			if err := a.add(fs, other, dir, dir, "valid"); err != vfs.ErrAcces {
				t.Errorf("control: %s, new name %q, by a caller who may not write there = %v, want ErrAcces", a.what,
					"valid", err)
			}
			if err := a.add(fs, other, dir, dir, bad); err != vfs.ErrInval {
				t.Errorf("%s, new name %q, by a caller who may not write there = %v, want ErrInval", a.what, bad, err)
			}
		}
	})

	t.Run("before the directory handle", func(t *testing.T) {
		fs, _, _ := newTestFS(t)
		from := un215Dir(t, fs, "dir")
		noDir := vfs.Handle{1, 2, 3}
		for _, a := range un215Adders {
			if err := a.add(fs, testCaller, from, noDir, "valid"); err != vfs.ErrBadHandle && err != vfs.ErrStale {
				t.Errorf("control: %s, new name %q, in a directory whose handle is malformed = %v, want ErrBadHandle "+
					"or ErrStale", a.what, "valid", err)
			}
			if err := a.add(fs, testCaller, from, noDir, bad); err != vfs.ErrInval {
				t.Errorf("%s, new name %q, in a directory whose handle is malformed = %v, want ErrInval", a.what, bad,
					err)
			}
		}
	})

	t.Run("before a size above MaxFileSize", func(t *testing.T) {
		ctx := context.Background()
		fs, _, _ := newTestFS(t)
		dir := un215Dir(t, fs, "dir")
		size := fs.MaxFileSize() + 1
		for _, excl := range []bool{false, true} {
			_, _, err := fs.Create(ctx, testCaller, dir, "valid", vfs.SetAttr{Size: &size}, excl)
			if err != vfs.ErrFBig {
				t.Errorf("control: Create(%q) with excl %v and a size above MaxFileSize = %v, want ErrFBig", "valid",
					excl, err)
			}
			_, _, err = fs.Create(ctx, testCaller, dir, bad, vfs.SetAttr{Size: &size}, excl)
			if err != vfs.ErrInval {
				t.Errorf("Create(%q) with excl %v and a size above MaxFileSize = %v, want ErrInval", bad, excl, err)
			}
		}
	})
}

// TestWhatIsConfirmedKeepsItsNameAfterARemount is the fault #215 reports: a
// name or a target that a call returned nil for is the same, byte for byte,
// after a clean stop and a new mount (the doc comment of vfs.FS; ADR 0047,
// Context and Consequences). It tries names and a target that are not valid
// UTF-8, two of each kind that U+FFFD would make equal, and does not assume
// that any is refused: it records what was confirmed, and holds the filesystem
// to that.
//
// It fails without the fix, where every call is confirmed and the names then
// change.
func TestWhatIsConfirmedKeepsItsNameAfterARemount(t *testing.T) {
	ctx := context.Background()
	fs, st, _ := newTestFS(t)
	dir := un215Mkdir(t, fs, fs.Root(), "dir")
	made := map[string]un215Entry{}

	file := func(name, body string) {
		t.Helper()
		h, _, err := fs.Create(ctx, testCaller, dir, name, vfs.SetAttr{}, true)
		if err != nil {
			t.Logf("not confirmed: Create(%q) = %v", name, err)
			return
		}
		mustWrite(t, fs, h, 0, []byte(body))
		made[name] = un215Entry{typ: vfs.TypeReg, body: body}
	}
	mkdir := func(name string) {
		t.Helper()
		if _, _, err := fs.Mkdir(ctx, testCaller, dir, name, vfs.SetAttr{}); err != nil {
			t.Logf("not confirmed: Mkdir(%q) = %v", name, err)
			return
		}
		made[name] = un215Entry{typ: vfs.TypeDir}
	}
	link := func(name, target string) {
		t.Helper()
		if _, _, err := fs.Symlink(ctx, testCaller, dir, name, target, vfs.SetAttr{}); err != nil {
			t.Logf("not confirmed: Symlink(%q, target %q) = %v", name, target, err)
			return
		}
		made[name] = un215Entry{typ: vfs.TypeLnk, target: target}
	}

	// The controls, without which a filesystem that refuses everything passes.
	file("valid.txt", "the control's contents")
	mkdir("valid-dir")
	link("valid-link", "valid.txt")
	file("before-rename.txt", "the renamed file's contents")
	if len(made) != 4 {
		t.Fatalf("setup: %d of the 4 valid names were confirmed", len(made))
	}

	file("r\xe8sum\xe8.txt", "contents of the first")
	file("r\xe9sum\xe9.txt", "other contents, of the second")
	mkdir("d\xe8")
	mkdir("d\xe9")
	link("l\xe8", "valid.txt")
	link("l\xe9", "valid-dir")
	link("ln", "t\xe9")
	if err := fs.Rename(ctx, testCaller, dir, "before-rename.txt", dir, "n\xe9"); err != nil {
		t.Logf("not confirmed: Rename(%q, %q) = %v", "before-rename.txt", "n\xe9", err)
	} else {
		made["n\xe9"] = made["before-rename.txt"]
		delete(made, "before-rename.txt")
	}

	un215Check(t, fs, dir, made, "before the remount")
	again := un215Remount(t, fs, st, false)
	un215Check(t, again, un215Find(t, again, "dir"), made, "after the remount")
}

// un215OddNames returns valid names that an encoder could change or a check
// could refuse by mistake (ADR 0047 section 3).
func un215OddNames(t *testing.T) []string {
	t.Helper()
	var controls []byte
	for b := byte(0x01); b <= 0x1f; b++ {
		controls = append(controls, b)
	}
	controls = append(controls, 0x7f)
	const looksEscaped = `\` + `u0041` // six ASCII characters, not the letter A
	longest := strings.Repeat("\U000000e9", 127) + "a"

	odd := []string{
		"\U0001f600.txt", // an emoji
		"\U000000e9",     // e-acute, precomposed
		"e\U00000301",    // e-acute, decomposed: another name
		"r\U0000fffdsum\U0000fffd.txt",
		string(controls),
		"\u0085",
		"\"",
		"'",
		"\\",
		looksEscaped,
		"<a>&b",
		"\U00002028\U00002029",
		"\U0000feff",
		"\U0000ffff",
		"\U0010ffff",
		"id",
		"e",
		"E",
		" a leading and a trailing space ",
		longest,
	}

	if len(controls) != 32 {
		t.Fatalf("setup: the name of control characters has %d bytes, want 32", len(controls))
	}
	if len(looksEscaped) != 6 {
		t.Fatalf("setup: %q has %d bytes, want the 6 characters of an escape written out", looksEscaped,
			len(looksEscaped))
	}
	if len(longest) != 255 {
		t.Fatalf("setup: the longest name has %d bytes, want 255", len(longest))
	}
	seen := map[string]bool{}
	for _, name := range odd {
		if !utf8.ValidString(name) {
			t.Fatalf("setup: %q is not valid UTF-8", name)
		}
		if seen[name] {
			t.Fatalf("setup: %q is in the table twice", name)
		}
		seen[name] = true
	}
	return odd
}

// TestValidNamesSurviveARemount pins ADR 0047 section 3: every valid UTF-8
// string is taken as a name and as a target, and comes back from a snapshot
// byte for byte, U+FFFD included. Two forms of one character are two names.
//
// It pins behaviour that must not change, and is expected to pass without the
// fix.
func TestValidNamesSurviveARemount(t *testing.T) {
	ctx := context.Background()
	fs, st, _ := newTestFS(t)
	odd := un215OddNames(t)

	want := map[string]map[string]un215Entry{
		"files":   {},
		"dirs":    {},
		"links":   {},
		"targets": {},
		"renames": {},
	}
	parent := map[string]vfs.Handle{}
	for name := range want {
		parent[name] = un215Mkdir(t, fs, fs.Root(), name)
	}
	file := func(in, name, body string) {
		t.Helper()
		h, _, err := fs.Create(ctx, testCaller, parent[in], name, vfs.SetAttr{}, true)
		if err != nil {
			t.Errorf("Create(%q) in %s = %v, want it made", name, in, err)
			return
		}
		mustWrite(t, fs, h, 0, []byte(body))
		want[in][name] = un215Entry{typ: vfs.TypeReg, body: body}
	}
	link := func(in, name, target string) {
		t.Helper()
		if _, _, err := fs.Symlink(ctx, testCaller, parent[in], name, target, vfs.SetAttr{}); err != nil {
			t.Errorf("Symlink(%q, target %q) in %s = %v, want it made", name, target, in, err)
			return
		}
		want[in][name] = un215Entry{typ: vfs.TypeLnk, target: target}
	}
	rename := func(from, to string) {
		t.Helper()
		if err := fs.Rename(ctx, testCaller, parent["renames"], from, parent["renames"], to); err != nil {
			t.Errorf("Rename(%q, %q) = %v, want it done", from, to, err)
			return
		}
		want["renames"][to] = want["renames"][from]
		delete(want["renames"], from)
	}

	for i, name := range odd {
		file("files", name, fmt.Sprintf("contents of file %d", i))
		if _, _, err := fs.Mkdir(ctx, testCaller, parent["dirs"], name, vfs.SetAttr{}); err != nil {
			t.Errorf("Mkdir(%q) = %v, want it made", name, err)
		} else {
			want["dirs"][name] = un215Entry{typ: vfs.TypeDir}
		}
		link("links", name, fmt.Sprintf("target-%d", i))
		link("targets", fmt.Sprintf("link-%d", i), name)
		link("targets", fmt.Sprintf("link-%d-with-slashes", i), "../"+name+"/x")
	}

	// One rename to an odd name that is free, and one that replaces a file.
	file("renames", "first", "contents of the first")
	rename("first", "r\U0000fffdsum\U0000fffd.txt")
	file("renames", "second", "contents of the second")
	file("renames", "\U00002028\U00002029", "contents that the rename replaces")
	rename("second", "\U00002028\U00002029")

	for name := range want {
		un215Check(t, fs, parent[name], want[name], "before the remount, in "+name)
	}
	again := un215Remount(t, fs, st, false)
	for name := range want {
		un215Check(t, again, un215Find(t, again, name), want[name], "after the remount, in "+name)
	}
}
