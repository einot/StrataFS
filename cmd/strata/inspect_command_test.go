//go:build unix

package main

// Clean-room tests of "strata admin info" and "strata admin check" on a filesystem of
// format 3, written without reading the implementation, from
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md:
// section 1 (the flags --key-file, --contents and --memory, and the end of --all),
// section 3 (what a finding and a result hold), section 4 (what is damage), section 7 (the
// lines and the exit status), section 8 (the memory limit) and part K9 of section 13; and
// from section 7 of
// docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md:
// the texts of a filesystem that does not open.
//
// What a check finds, and what it must not call damage, is tested in internal/inspect. The
// helpers cmd46* are in commands_test.go, flags49* in flags_test.go and cr67* in
// create_helpers_test.go. Every bucket is a local directory of the test.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/bucketfs"
	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/inspect"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/vfs"
	"strata/internal/volume"
)

// in70Chunk is the size of a chunk in the filesystems of these tests.
const in70Chunk = 4096

// in70FS is a filesystem of format 3 in a local directory, and what the commands say of it.
type in70FS struct {
	dir    string
	config seal.Config
	epoch  uint64
	info   string    // all lines of info while it is sound
	inode  uint64    // of its file
	chunks [3]string // the keys of the file's three chunks, in their order; empty if it is encrypted
}

// in70Local opens the bucket dir.
func in70Local(t *testing.T, dir string) *store.Local {
	t.Helper()
	l, err := store.OpenLocal(dir)
	if err != nil {
		t.Fatalf("setup: store.OpenLocal(%q): %v", dir, err)
	}
	return l
}

// in70Keys returns the keys of the bucket dir that begin with prefix.
func in70Keys(t *testing.T, dir, prefix string) []string {
	t.Helper()
	found, err := in70Local(t, dir).List(t.Context(), prefix, "", 1000)
	if err != nil {
		t.Fatalf("setup: List(%q) of %q: %v", prefix, dir, err)
	}
	var keys []string
	for _, o := range found {
		keys = append(keys, o.Key)
	}
	return keys
}

// in70Get reads an object that must be there.
func in70Get(t *testing.T, dir, key string) []byte {
	t.Helper()
	b, err := in70Local(t, dir).Get(t.Context(), key)
	if err != nil {
		t.Fatalf("setup: Get(%q) from %q: %v", key, dir, err)
	}
	return b
}

// in70FlipLast changes one bit of the last byte of an object.
func in70FlipLast(t *testing.T, dir, key string) {
	t.Helper()
	b := bytes.Clone(in70Get(t, dir, key))
	b[len(b)-1] ^= 1
	cmd46Put(t, dir, key, b)
}

// in70Content is a file of three different chunks.
func in70Content() []byte {
	return slices.Concat(bytes.Repeat([]byte("a"), in70Chunk), bytes.Repeat([]byte("b"), in70Chunk), bytes.Repeat([]byte("c"), in70Chunk))
}

// in70Write puts in70Content into the file name of the root directory, through the
// filesystem that a mount uses, and returns the file's inode number.
func in70Write(t *testing.T, dir string, key []byte, name string) uint64 {
	t.Helper()
	ctx := t.Context()
	o := bucketfs.Options{Objects: in70Local(t, dir), MaxDirty: 64 << 20, Interval: time.Hour, Log: slog.New(slog.DiscardHandler)}
	if key != nil {
		o.Encrypted, o.Key = true, cr67SealKey(t, key)
	}
	fs, err := bucketfs.Open(ctx, o)
	if err != nil {
		t.Fatalf("setup: bucketfs.Open of %q: %v", dir, err)
	}
	root := vfs.Caller{}
	h, attr, err := fs.Create(ctx, root, fs.Root(), name, vfs.SetAttr{}, true)
	if err != nil {
		t.Fatalf("setup: Create(%q): %v", name, err)
	}
	content := in70Content()
	if n, _, err := fs.Write(ctx, root, h, 0, content, vfs.FileSync); err != nil || int(n) != len(content) {
		t.Fatalf("setup: Write of %d bytes = %d and %v", len(content), n, err)
	}
	if err := fs.Close(ctx); err != nil {
		t.Fatalf("setup: Close: %v", err)
	}
	return attr.FileID
}

// in70ChunkKeys finds the object of each chunk of in70Content in a plain filesystem. Such
// an object has one version byte, 0, before the data.
func in70ChunkKeys(t *testing.T, dir string) [3]string {
	t.Helper()
	var chunks [3]string
	content := in70Content()
	keys := in70Keys(t, dir, "b/")
	for _, key := range keys {
		body := in70Get(t, dir, key)
		for i := range chunks {
			if len(body) == in70Chunk+1 && body[0] == 0 && bytes.Equal(body[1:], content[i*in70Chunk:(i+1)*in70Chunk]) {
				chunks[i] = key
			}
		}
	}
	if len(keys) != 3 || slices.Contains(chunks[:], "") {
		t.Fatalf("setup: the file has the chunks %q among the objects %q, want three, and no other object below b/", chunks, keys)
	}
	return chunks
}

// in70Make makes a filesystem with chunks of 4096 bytes in dir, or in a new directory if
// dir is "". It is plain if keyPath is "". If name is not "", the filesystem has a file of
// that name with three different chunks.
func in70Make(t *testing.T, dir, keyPath, name string) in70FS {
	t.Helper()
	if dir == "" {
		dir = filepath.Join(t.TempDir(), "bucket")
	}
	cr67Make(t, dir, keyPath, "--chunk-size", "4")
	f := in70FS{dir: dir}
	var key []byte
	verified := "digest"
	if keyPath != "" {
		var err error
		if key, err = os.ReadFile(keyPath); err != nil {
			t.Fatalf("setup: ReadFile(%q): %v", keyPath, err)
		}
		verified = "key"
	}
	if name != "" {
		f.inode = in70Write(t, dir, key, name)
		if key == nil {
			f.chunks = in70ChunkKeys(t, dir)
		}
	}
	v, err := cr67OpenWith(t, dir, key)
	if err != nil {
		t.Fatalf("setup: the filesystem in %q does not open: %v", dir, err)
	}
	info := v.Info()
	f.config, f.epoch = v.Sealer().Config(), info.Epoch
	f.info = f.head(verified) + in70Lines(info)
	return f
}

// head is the first two lines of info.
func (f in70FS) head(verified string) string {
	encryption := "none"
	if f.config.Encrypted {
		encryption = "aes-256-gcm"
	}
	return fmt.Sprintf("bucket=%s format=3 id=%x fsid=%d\nencryption=%s max-chunk=%d compression=%v verified=%s\n",
		strconv.QuoteToASCII(f.dir), f.config.ID[:], f.config.FilesystemID(), encryption, f.config.MaxChunk, f.config.Compression, verified)
}

// in70Lines is what info prints after its first two lines.
func in70Lines(info *fsinfo.Info) string {
	when := func(ns int64) string { return time.Unix(0, ns).UTC().Format("2006-01-02T15:04:05Z") }
	snapshots, reservation := "none", "none"
	if info.Snapshots != [256]byte{} {
		snapshots = "present"
	}
	if info.Reservation.Since != 0 {
		reservation = when(info.Reservation.Since)
	}
	var out strings.Builder
	fmt.Fprintf(&out, "level=%d epoch=%d stored=%s writer=%s\n", info.Level, info.Epoch, when(info.Time), strconv.QuoteToASCII(info.Label))
	fmt.Fprintf(&out, "inodes=%d used-bytes=%d\n", info.Active.Inodes, info.Active.Bytes)
	fmt.Fprintf(&out, "window=%d keep=%d retained=%d snapshots=%s reservation=%s\n", info.Window, info.Keep, len(info.Retained), snapshots,
		reservation)
	for _, r := range info.Retained {
		fmt.Fprintf(&out, "retained epoch=%d stored=%s inodes=%d used-bytes=%d\n", r.Epoch, when(r.Time), r.File.Inodes, r.File.Bytes)
	}
	return out.String()
}

// place is the line of a finding of kind about chunk i of the file, up to its place and
// without a newline.
func (f in70FS) place(kind string, i int) string {
	return fmt.Sprintf("%s epoch=%d kind=data block=%s inode=%d offset=%d length=%d", kind, f.epoch, f.chunks[i], f.inode, i*in70Chunk, in70Chunk)
}

// path is the line of the path of the file.
func (f in70FS) path(name string) string {
	return fmt.Sprintf("path inode=%d file=%s\n", f.inode, strconv.QuoteToASCII(name))
}

// in70Verdict is the last line of check. Its zero values say that the run was complete, that
// it read no contents and that nothing was found.
type in70Verdict struct {
	result                      string
	incomplete, contents        bool
	epoch, objects, chunks      uint64
	missing, damaged, unchecked int
}

func (v in70Verdict) line() string {
	yes := map[bool]string{true: "yes", false: "no"}
	return fmt.Sprintf("result=%s complete=%s epoch=%d contents=%s objects=%d chunks=%d missing=%d damaged=%d malformed=0 record=0 entry=0 "+
		"links=0 loop=0 newer=0 unchecked=%d totals=0 unreached=0 paths=all\n", v.result, yes[!v.incomplete], v.epoch, yes[v.contents],
		v.objects, v.chunks, v.missing, v.damaged, v.unchecked)
}

// in70Run runs a command on the bucket dir with more flags, and requires the directory to
// have the same names and bytes before and after it.
func in70Run(t *testing.T, name, dir string, flags ...string) flags49Result {
	t.Helper()
	before := cmd46Tree(t, dir)
	got := flags49Run(t, append([]string{"admin", name, "--bucket", dir}, flags...)...)
	if after := cmd46Tree(t, dir); !maps.Equal(after, before) {
		t.Errorf("strata admin %s %q changed the bucket, want nothing written (ADR 0070 section 3)", name, flags)
	}
	return got
}

// TestInfoAndCheckOnASoundFilesystem pins every line of info, and the verdict of check, for
// a plain and an encrypted filesystem, with a file and as strata admin create leaves it.
func TestInfoAndCheckOnASoundFilesystem(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		for _, name := range []string{"", "a.bin"} {
			t.Run(fmt.Sprintf("encrypted %v, file %q", encrypted, name), func(t *testing.T) {
				keyPath := ""
				var flags []string
				if encrypted {
					keyPath = cr67PutKey(t, filepath.Join(t.TempDir(), "key"), "sound")
					flags = []string{"--key-file", keyPath}
				}
				f := in70Make(t, "", keyPath, name)
				want := in70Verdict{result: "intact", epoch: f.epoch, objects: 1}
				if name != "" {
					want.objects, want.chunks = 2, 3
					if !strings.Contains(f.info, "\nretained epoch=") {
						t.Errorf("setup: the filesystem has no retained root, so this test does not show its line. info should print\n%s", f.info)
					}
				}
				cmd46Want(t, "strata admin info", in70Run(t, "info", f.dir, flags...), 0, f.info, "")
				cmd46Want(t, "strata admin check", in70Run(t, "check", f.dir, flags...), 0, want.line(), "")
				want.contents = true
				cmd46Want(t, "strata admin check --contents", in70Run(t, "check", f.dir, append(flags, "--contents")...), 0, want.line(), "")
			})
		}
	}
}

// in70WantSameErrors requires check to print exactly the errors of info, where neither can
// open the filesystem.
func in70WantSameErrors(t *testing.T, info, check flags49Result) {
	t.Helper()
	want, got := cmd46Errors(t, "strata admin info", info.stderr), cmd46Errors(t, "strata admin check", check.stderr)
	if !slices.Equal(got, want) {
		t.Errorf("strata admin check printed the errors\n  got  %q\n  want %q, those of strata admin info\n(ADR 0046 sections 4 and 5)", got, want)
	}
}

// TestInfoAndCheckWithoutTheRightKey pins ADR 0070 section 7: info prints its first two
// lines and the error, and check prints only the same error, with status 1 in each case.
func TestInfoAndCheckWithoutTheRightKey(t *testing.T) {
	base := t.TempDir()
	right, wrong := cr67PutKey(t, base+"/right", "right"), cr67PutKey(t, base+"/wrong", "wrong")
	plain, keyed := in70Make(t, "", "", "a.bin"), in70Make(t, "", right, "a.bin")
	for _, tc := range []struct {
		name         string
		fs           in70FS
		flags        []string
		verified     string
		text, suffix string
	}{
		{"encrypted, no key", keyed, nil, "no", "the filesystem is encrypted, and no key was given", "; give --key-file PATH"},
		{"encrypted, another key", keyed, []string{"--key-file", wrong}, "no", "the key is not this filesystem's key", ""},
		{"plain, with a key", plain, []string{"--key-file", right}, "digest", "a key was given, and the filesystem is not encrypted", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			results := map[string]flags49Result{}
			for name, stdout := range map[string]string{"info": tc.fs.head(tc.verified), "check": ""} {
				what := "strata admin " + name
				got := in70Run(t, name, tc.fs.dir, tc.flags...)
				results[name] = got
				cmd46Want(t, what, got, 1, stdout, tc.text)
				if !strings.HasSuffix(got.stderr, tc.suffix+"\n") {
					t.Errorf("%s: stderr = %q, want it to end with %q", what, got.stderr, tc.suffix)
				}
			}
			in70WantSameErrors(t, results["info"], results["check"])
		})
	}
}

// TestInfoLines pins the lines of info that no filesystem of this release can give: a
// retained root that cannot be read, a snapshot table and a reservation. It also has a
// description without fsinfo, and a label with characters that need escapes (ADR 0070
// section 7).
func TestInfoLines(t *testing.T) {
	id := [32]byte{0xa0, 0xa1}
	first := `bucket="s3://my-filesystem" format=3 id=a0a1` + strings.Repeat("0", 60) +
		" fsid=" + strconv.FormatUint(seal.Config{ID: id}.FilesystemID(), 10) + "\n"
	// A part of a second is cut.
	at := func(hour, minute, second int) int64 {
		return time.Date(2026, 12, 29, hour, minute, second, 700_000_000, time.UTC).UnixNano()
	}
	for _, tc := range []struct {
		name string
		d    inspect.Description
		want string
	}{
		{"everything", inspect.Description{
			Config:     &seal.UnverifiedConfig{Compression: seal.CompressionNone, MaxChunk: 1048576, ID: id},
			IsVerified: true,
			Info: &fsinfo.Info{
				Level:     2,
				Epoch:     4182,
				Time:      at(9, 14, 2),
				Change:    77,
				Window:    86400,
				Keep:      16,
				Writer:    fsinfo.ID{1},
				Attempt:   fsinfo.ID{2},
				Label:     "alder/5120",
				Active:    inode.FileRecord{Inodes: 11085, Bytes: 48318382080},
				Snapshots: [256]byte{255: 1},
				Retained: []fsinfo.Root{
					{Epoch: 4181, Time: at(9, 13, 57), File: inode.FileRecord{Inodes: 11084, Bytes: 48318380032}},
					{Epoch: 4180, Time: at(9, 13, 52), Version: 3},
				},
				Reservation: fsinfo.Reservation{ID: fsinfo.ID{3}, Since: at(8, 0, 1)},
			},
		}, first + `encryption=none max-chunk=1048576 compression=none verified=digest
level=2 epoch=4182 stored=2026-12-29T09:14:02Z writer="alder/5120"
inodes=11085 used-bytes=48318382080
window=86400 keep=16 retained=2 snapshots=present reservation=2026-12-29T08:00:01Z
retained epoch=4181 stored=2026-12-29T09:13:57Z inodes=11084 used-bytes=48318380032
retained epoch=4180 stored=2026-12-29T09:13:52Z unreadable=yes version=3
`},
		{"no fsinfo, encrypted and not verified", inspect.Description{
			Config: &seal.UnverifiedConfig{Encrypted: true, Compression: seal.CompressionNone, MaxChunk: 4096, ID: id},
		}, first + "encryption=aes-256-gcm max-chunk=4096 compression=none verified=no\n"},
		{"a label with a quote and a newline", inspect.Description{
			Config:     &seal.UnverifiedConfig{Encrypted: true, Compression: seal.CompressionNone, MaxChunk: 4096, ID: id},
			IsVerified: true,
			Info: &fsinfo.Info{
				Level:   1,
				Epoch:   5,
				Time:    at(9, 14, 2),
				Change:  77,
				Window:  3600,
				Keep:    8,
				Writer:  fsinfo.ID{1},
				Attempt: fsinfo.ID{2},
				Label:   "al\"der\n/1",
				Active:  inode.FileRecord{Inodes: 3, Bytes: 40},
			},
		}, first + `encryption=aes-256-gcm max-chunk=4096 compression=none verified=key
level=1 epoch=5 stored=2026-12-29T09:14:02Z writer="al\"der\n/1"
inodes=3 used-bytes=40
window=3600 keep=8 retained=0 snapshots=none reservation=none
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := infoLines("s3://my-filesystem", tc.d); got != tc.want {
				t.Errorf("infoLines\n  got\n%s\n  want\n%s\n(ADR 0070 section 7)", got, tc.want)
			}
		})
	}
}

// TestInfoAndCheckReadTheKeyFileFirst pins ADR 0070 section 1: the key file is read before
// the store is opened. So the error is that of the key file, and the bucket, which does not
// exist, is not named.
func TestInfoAndCheckReadTheKeyFileFirst(t *testing.T) {
	base := t.TempDir()
	key, missing := base+"/key", base+"/missing"
	if err := os.WriteFile(key, bytes.Repeat([]byte{7}, 31), 0o600); err != nil {
		t.Fatalf("setup: WriteFile(%q): %v", key, err)
	}
	want := "the key file " + strconv.QuoteToASCII(key) + " has 31 bytes, and a key file has exactly 32"
	for _, name := range cmd46Readers {
		args := []string{"admin", name, "--bucket", missing, "--key-file", key}
		got := flags49Run(t, args...)
		what := "strata admin " + name
		if got.status != 1 || got.stdout != "" {
			t.Errorf("%s = %d with stdout %q, want 1 and nothing (ADR 0070 section 1). Its stderr:\n%s", what, got.status, got.stdout, got.stderr)
		}
		if errs := cmd46Errors(t, what, got.stderr); len(errs) != 1 || errs[0] != want {
			t.Errorf("%s printed the errors\n  got  %q\n  want %q alone\n(ADR 0070 section 1)", what, errs, want)
		}
		flags49WantAbsent(t, args, missing)
	}
}

// TestInfoAndCheckOnABucketWithoutAFilesystem pins the row of an empty directory. A
// directory that does not exist is in TestCommandsOnAMissingDirectory.
func TestInfoAndCheckOnABucketWithoutAFilesystem(t *testing.T) {
	dir := cmd46Empty(t)
	want := "local:" + dir + ` holds no filesystem; make one with "strata admin create"`
	for _, name := range cmd46Readers {
		got := in70Run(t, name, dir)
		cmd46Want(t, "strata admin "+name, got, 1, "", want)
		if !strings.HasSuffix(got.stderr, "\nstrata: "+want+"\n") {
			t.Errorf("strata admin %s: stderr = %q, want its last line to be exactly %q (ADR 0067 section 7)", name, got.stderr, "strata: "+want)
		}
	}
}

// TestInfoAndCheckOnADamagedStart pins ADR 0070 sections 4 and 7 for a filesystem that does
// not open: info prints the lines that it can, check prints none, and only damage gives 3. If
// fsinfo is gone, a chunk shows that it was lost: without one, the creation can have been
// interrupted.
func TestInfoAndCheckOnADamagedStart(t *testing.T) {
	const noFsinfo = "holds strata-config and blocks but no fsinfo"
	lose := func(t *testing.T, f in70FS) { cmd46Delete(t, f.dir, "fsinfo") }
	for _, tc := range []struct {
		name   string
		file   string
		damage func(t *testing.T, f in70FS)
		stdout func(f in70FS) string
		status int
		text   string
	}{
		{"fsinfo lost, with a file", "a.bin", lose, func(f in70FS) string { return f.head("digest") }, 3, noFsinfo},
		{"fsinfo lost, no file", "", lose, func(f in70FS) string { return f.head("digest") }, 1, noFsinfo},
		{"a bit of the id in strata-config", "a.bin", func(t *testing.T, f in70FS) {
			b := bytes.Clone(in70Get(t, f.dir, "strata-config"))
			middle, id := len(b)/2, bytes.Index(b, []byte("\nid "))+len("\nid ")
			if middle < id || middle >= id+64 {
				t.Fatalf("setup: the middle of strata-config, %d, is not in the id, which begins at %d:\n%s", middle, id, b)
			}
			b[middle] ^= 1
			cmd46Put(t, f.dir, "strata-config", b)
		}, func(in70FS) string { return "" }, 3, "strata-config is damaged"},
		{"a bit of the last byte of fsinfo", "a.bin", func(t *testing.T, f in70FS) { in70FlipLast(t, f.dir, "fsinfo") },
			func(f in70FS) string { return f.head("digest") }, 3, "local:"},
		{"all metadata lost", "a.bin", func(t *testing.T, f in70FS) {
			for _, key := range in70Keys(t, f.dir, "m/") {
				cmd46Delete(t, f.dir, key)
			}
		}, func(f in70FS) string { return f.info }, 3, "the root directory cannot be read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := in70Make(t, "", "", tc.file)
			tc.damage(t, f)
			info, check := in70Run(t, "info", f.dir), in70Run(t, "check", f.dir)
			cmd46Want(t, "strata admin info", info, tc.status, tc.stdout(f), tc.text)
			cmd46Want(t, "strata admin check", check, tc.status, "", tc.text)
			in70WantSameErrors(t, info, check)
		})
	}
}

// TestCheckOnALostChunk pins the whole output of check for one chunk that is gone, with and
// without --contents. info does not look at chunks.
func TestCheckOnALostChunk(t *testing.T) {
	f := in70Make(t, "", "", "a.bin")
	cmd46Delete(t, f.dir, f.chunks[1])
	cmd46Want(t, "strata admin info", in70Run(t, "info", f.dir), 0, f.info, "")
	want := in70Verdict{result: "damaged", epoch: f.epoch, objects: 2, chunks: 3, missing: 1}
	lines := f.place("missing", 1) + "\n" + f.path("/a.bin")
	cmd46Want(t, "strata admin check", in70Run(t, "check", f.dir), 3, lines+want.line(), "")
	want.contents = true
	cmd46Want(t, "strata admin check --contents", in70Run(t, "check", f.dir, "--contents"), 3, lines+want.line(), "")
}

// TestCheckOnADamagedChunk pins that only --contents finds a chunk whose bytes changed.
func TestCheckOnADamagedChunk(t *testing.T) {
	f := in70Make(t, "", "", "a.bin")
	in70FlipLast(t, f.dir, f.chunks[2])
	cmd46Want(t, "strata admin check", in70Run(t, "check", f.dir), 0,
		in70Verdict{result: "intact", epoch: f.epoch, objects: 2, chunks: 3}.line(), "")
	cmd46Want(t, "strata admin check --contents", in70Run(t, "check", f.dir, "--contents"), 3,
		f.place("damaged", 2)+"\n"+f.path("/a.bin")+
			in70Verdict{result: "damaged", contents: true, epoch: f.epoch, objects: 2, chunks: 3, damaged: 1}.line(), "")
}

// in70CutError cuts the quoted value of error= out of the line that begins with place. The
// words of a store's error are not pinned.
func in70CutError(t *testing.T, what, place string, got flags49Result) flags49Result {
	t.Helper()
	before, rest, ok := strings.Cut(got.stdout, place+" error=")
	quoted, after, _ := strings.Cut(rest, "\n")
	text, err := strconv.Unquote(quoted)
	if !ok || err != nil || text == "" || quoted != strconv.QuoteToASCII(text) {
		t.Errorf("%s: stdout has no line %q with a quoted error (ADR 0070 section 7). It is:\n%s", what, place, got.stdout)
		return got
	}
	got.stdout = before + place + " error=\n" + after
	return got
}

// TestCheckThatIsNotComplete pins ADR 0070 sections 5 and 7: a chunk that cannot be read
// gives unchecked and status 1, and status 3 if damage was found too. A file of mode 0 gives
// the error of the store.
func TestCheckThatIsNotComplete(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of any mode")
	}
	f := in70Make(t, "", "", "a.bin")
	object := filepath.Join(f.dir, f.chunks[0])
	if err := os.Chmod(object, 0); err != nil {
		t.Fatalf("setup: Chmod(%q): %v", object, err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(object, 0o644); err != nil {
			t.Errorf("cleanup: Chmod(%q): %v", object, err)
		}
	})

	// in70Run would read the object, so these runs do without its check.
	args := []string{"admin", "check", "--bucket", f.dir, "--contents"}
	place := f.place("unchecked", 0)
	want := in70Verdict{result: "unknown", incomplete: true, contents: true, epoch: f.epoch, objects: 2, chunks: 3, unchecked: 1}
	what := "strata admin check --contents"
	cmd46Want(t, what, in70CutError(t, what, place, flags49Run(t, args...)), 1, place+" error=\n"+want.line(), inspect.ErrIncomplete.Error())

	cmd46Delete(t, f.dir, f.chunks[1])
	want.result, want.missing = "damaged", 1
	missing, unchecked := f.place("missing", 1)+"\n", place+" error=\n"
	tail := f.path("/a.bin") + want.line()
	what += " with another chunk deleted"
	got := in70CutError(t, what, place, flags49Run(t, args...))
	if got.stdout == missing+unchecked+tail { // the order of findings is not promised
		got.stdout = unchecked + missing + tail
	}
	cmd46Want(t, what, got, 3, unchecked+missing+tail, inspect.ErrIncomplete.Error())
}

// TestFindingLine pins ADR 0070 section 7: one line for each kind of finding.
func TestFindingLine(t *testing.T) {
	name := seal.Name{0x9f, 0x2c}
	hexName := "9f2c" + strings.Repeat("0", 60)
	ref := func(k seal.Kind) block.Ref { return block.Ref{Kind: k, Name: name} }
	odd := string(rune(0x1b)) + "[31m\n" + string(rune(0xe4))
	const quoted = `"\x1b[31m\n\u00e4"`
	fault := errors.New(odd)
	for _, tc := range []struct {
		name string
		f    inspect.Finding
		want string
	}{
		{"missing data", inspect.Finding{Kind: inspect.KindMissing, Epoch: 7, Ref: ref(seal.KindData), Inode: 77, Offset: 2097152, Length: 1048576},
			"missing epoch=7 kind=data block=b/" + hexName + " inode=77 offset=2097152 length=1048576"},
		{"damaged indirect", inspect.Finding{Kind: inspect.KindDamaged, Epoch: 7, Ref: ref(seal.KindIndirect), Inode: 80, Length: 1717567488},
			"damaged epoch=7 kind=indirect block=m/" + hexName + " inode=80 offset=0 length=1717567488"},
		{"missing dirent", inspect.Finding{Kind: inspect.KindMissing, Epoch: 7, Ref: ref(seal.KindDirent), Inode: 12},
			"missing epoch=7 kind=dirent block=m/" + hexName + " inode=12"},
		{"missing inode-file", inspect.Finding{Kind: inspect.KindMissing, Epoch: 7, Ref: ref(seal.KindInodeFile), Offset: 65536, Length: 65536},
			"missing epoch=7 kind=inode-file block=m/" + hexName + " first-inode=256 last-inode=511"},
		{"first block of the inode file", inspect.Finding{Kind: inspect.KindDamaged, Epoch: 7, Ref: ref(seal.KindInodeFile), Length: 65536},
			"damaged epoch=7 kind=inode-file block=m/" + hexName + " first-inode=0 last-inode=255"},
		{"indirect of the inode file", inspect.Finding{Kind: inspect.KindDamaged, Epoch: 7, Ref: ref(seal.KindIndirect), Offset: 1 << 24, Length: 1 << 24},
			"damaged epoch=7 kind=indirect block=m/" + hexName + " first-inode=65536 last-inode=131071"},
		{"malformed dirent", inspect.Finding{Kind: inspect.KindMalformed, Epoch: 7, Ref: ref(seal.KindDirent), Inode: 12, Err: fault},
			"malformed epoch=7 kind=dirent block=m/" + hexName + " inode=12 error=" + quoted},
		{"malformed hole of the inode file", inspect.Finding{Kind: inspect.KindMalformed, Epoch: 7, Offset: 65536, Length: 65792, Err: fault},
			"malformed epoch=7 first-inode=256 last-inode=512 error=" + quoted},
		{"malformed, in the record itself", inspect.Finding{Kind: inspect.KindMalformed, Epoch: 7, Inode: 80, Err: fault},
			"malformed epoch=7 inode=80 error=" + quoted},
		{"newer data", inspect.Finding{Kind: inspect.KindNewer, Epoch: 7, Ref: ref(seal.KindData), Inode: 82, Length: 4096, Err: fault},
			"newer epoch=7 kind=data block=b/" + hexName + " inode=82 offset=0 length=4096 error=" + quoted},
		{"newer, with no place", inspect.Finding{Kind: inspect.KindNewer, Epoch: 7, Err: fault}, "newer epoch=7 error=" + quoted},
		{"unchecked data", inspect.Finding{Kind: inspect.KindUnchecked, Epoch: 7, Ref: ref(seal.KindData), Inode: 83, Offset: 4096, Length: 100, Err: fault},
			"unchecked epoch=7 kind=data block=b/" + hexName + " inode=83 offset=4096 length=100 error=" + quoted},
		{"unchecked, with no place", inspect.Finding{Kind: inspect.KindUnchecked, Epoch: 7, Err: fault}, "unchecked epoch=7 error=" + quoted},
		{"record", inspect.Finding{Kind: inspect.KindRecord, Epoch: 7, Inode: 9, Err: fault}, "record epoch=7 inode=9 error=" + quoted},
		{"record 0", inspect.Finding{Kind: inspect.KindRecord, Epoch: 7, Err: fault}, "record epoch=7 inode=0 error=" + quoted},
		{"entry, free", inspect.Finding{Kind: inspect.KindEntry, Epoch: 7, Directory: 12, Name: "a.txt", Inode: 300, Reason: "free"},
			`entry epoch=7 directory=12 name="a.txt" inode=300 reason=free urgent=yes`},
		{"entry, type", inspect.Finding{Kind: inspect.KindEntry, Epoch: 7, Directory: 12, Name: odd, Inode: 300, Reason: "type"},
			"entry epoch=7 directory=12 name=" + quoted + " inode=300 reason=type"},
		{"entry, parent", inspect.Finding{Kind: inspect.KindEntry, Epoch: 7, Directory: 1, Name: "d", Inode: 300, Reason: "parent"},
			`entry epoch=7 directory=1 name="d" inode=300 reason=parent`},
		{"entry, twice", inspect.Finding{Kind: inspect.KindEntry, Epoch: 7, Directory: 1, Name: "d", Inode: 300, Reason: "twice"},
			`entry epoch=7 directory=1 name="d" inode=300 reason=twice`},
		{"links", inspect.Finding{Kind: inspect.KindLinks, Epoch: 7, Inode: 81, Want: 2, Got: 1}, "links epoch=7 inode=81 record=2 counted=1"},
		{"loop", inspect.Finding{Kind: inspect.KindLoop, Epoch: 7, Inode: 90}, "loop epoch=7 inode=90"},
		{"totals", inspect.Finding{Kind: inspect.KindTotals, Epoch: 7, Totals: [2][2]uint64{{11085, 100}, {11084, 96}}},
			"totals epoch=7 inodes=11085 counted-inodes=11084 used-bytes=100 counted-bytes=96"},
		{"path", inspect.Finding{Kind: inspect.KindPath, Inode: 12, Name: "/photos"}, `path inode=12 file="/photos"`},
		{"path, odd", inspect.Finding{Kind: inspect.KindPath, Inode: 12, Name: odd}, "path inode=12 file=" + quoted},
		{"path, none", inspect.Finding{Kind: inspect.KindPath, Inode: 90}, "path inode=90 file=none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := findingLine(tc.f); got != tc.want+"\n" {
				t.Errorf("findingLine(%+v)\n  got  %q\n  want %q\n(ADR 0070 section 7)", tc.f, got, tc.want+"\n")
			}
		})
	}
}

// in70Kinds are the kinds that the verdict counts, in its order.
var in70Kinds = []inspect.Kind{inspect.KindMissing, inspect.KindDamaged, inspect.KindMalformed, inspect.KindRecord, inspect.KindEntry,
	inspect.KindLinks, inspect.KindLoop, inspect.KindNewer, inspect.KindUnchecked, inspect.KindTotals}

// TestVerdictLine pins the last line of check (ADR 0070 section 7).
func TestVerdictLine(t *testing.T) {
	one := map[inspect.Kind]uint64{}
	for _, k := range in70Kinds {
		one[k] = 1
	}
	const example = "result=damaged complete=no epoch=4182 contents=no objects=11085 chunks=29702 missing=2 damaged=1 malformed=1 record=1 " +
		"entry=1 links=1 loop=1 newer=1 unchecked=1 totals=1 unreached=0 paths=all\n"
	all := maps.Clone(one)
	all[inspect.KindMissing] = 2
	result := inspect.Result{Epoch: 4182, Objects: 11085, Chunks: 29702, Found: all, IsCounted: true, HasAllPaths: true}
	if got := verdictLine(result, false, inspect.ErrIncomplete); got != example {
		t.Errorf("verdictLine of the example of ADR 0070 section 7\n  got  %q\n  want %q", got, example)
	}

	other := errors.New("injected failure")
	type verdict struct {
		name               string
		found              map[inspect.Kind]uint64
		unreached          uint64
		notCounted, noPath bool
		contents           bool
		err                error
		result, complete   string
	}
	cases := []verdict{
		{name: "nothing found", result: "intact", complete: "yes"},
		{name: "nothing found, contents", contents: true, result: "intact", complete: "yes"},
		{name: "totals alone", found: map[inspect.Kind]uint64{inspect.KindTotals: 1}, result: "intact", complete: "yes"},
		{name: "objects without a name", unreached: 5, result: "intact", complete: "yes"},
		{name: "newer", found: map[inspect.Kind]uint64{inspect.KindNewer: 3}, err: inspect.ErrIncomplete, result: "unknown", complete: "no"},
		{name: "unchecked", found: map[inspect.Kind]uint64{inspect.KindUnchecked: 2}, err: inspect.ErrIncomplete, result: "unknown", complete: "no"},
		{name: "not counted", notCounted: true, err: inspect.ErrIncomplete, result: "unknown", complete: "no"},
		{name: "not all paths", found: map[inspect.Kind]uint64{inspect.KindLoop: 1}, noPath: true, result: "damaged", complete: "yes"},
		{name: "another error", err: other, result: "unknown", complete: "no"},
		{name: "an error that is damage", err: fmt.Errorf("local:x: %w", volume.ErrLost), result: "damaged", complete: "no"},
	}
	for _, k := range []inspect.Kind{inspect.KindMissing, inspect.KindDamaged, inspect.KindMalformed, inspect.KindRecord, inspect.KindEntry,
		inspect.KindLinks, inspect.KindLoop} {
		found := map[inspect.Kind]uint64{k: 4}
		cases = append(cases,
			verdict{name: string(k), found: found, result: "damaged", complete: "yes"},
			verdict{name: string(k) + ", and an error", found: found, err: other, result: "damaged", complete: "no"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := inspect.Result{Epoch: 9, Objects: 8, Chunks: 7, Found: tc.found, IsCounted: !tc.notCounted, Unreached: tc.unreached, HasAllPaths: !tc.noPath}
			contents, unreached, paths := "no", strconv.FormatUint(tc.unreached, 10), "all"
			if tc.contents {
				contents = "yes"
			}
			if tc.notCounted {
				unreached = "unknown"
			}
			if tc.noPath {
				paths = "some"
			}
			want := "result=" + tc.result + " complete=" + tc.complete + " epoch=9 contents=" + contents + " objects=8 chunks=7"
			for _, k := range in70Kinds {
				want += fmt.Sprintf(" %s=%d", k, tc.found[k])
			}
			want += " unreached=" + unreached + " paths=" + paths + "\n"
			if got := verdictLine(r, tc.contents, tc.err); got != want {
				t.Errorf("verdictLine(%+v, %v, %v)\n  got  %q\n  want %q\n(ADR 0070 section 7)", r, tc.contents, tc.err, got, want)
			}
		})
	}
}

// TestCommandStatus pins the exit status of info and check (ADR 0070 section 7).
func TestCommandStatus(t *testing.T) {
	lost, other := fmt.Errorf("local:x: %w", volume.ErrLost), errors.New("injected failure")
	for _, tc := range []struct {
		damaged bool
		err     error
		want    int
	}{
		{false, nil, 0},
		{true, nil, 3},
		{false, other, 1},
		{false, inspect.ErrIncomplete, 1},
		{false, lost, 3},
		{true, other, 3},
		{true, inspect.ErrIncomplete, 3},
		{true, lost, 3},
	} {
		if got := commandStatus(tc.damaged, tc.err); got != tc.want {
			t.Errorf("commandStatus(%v, %v) = %d, want %d (ADR 0070 section 7)", tc.damaged, tc.err, got, tc.want)
		}
	}
}

// in70Records is a slog.Handler that keeps every record.
type in70Records struct{ records []slog.Record }

func (h *in70Records) Enabled(context.Context, slog.Level) bool { return true }

func (h *in70Records) Handle(_ context.Context, r slog.Record) error {
	h.records = append(h.records, r.Clone())
	return nil
}

func (h *in70Records) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *in70Records) WithGroup(string) slog.Handler      { return h }

// TestLogProgress pins ADR 0070 section 7, Progress: at most one record in 10 s, with its
// four fields.
func TestLogProgress(t *testing.T) {
	start := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	now := start
	h := &in70Records{}
	report := logProgress(slog.New(h), func() time.Time { return now })
	for _, step := range []struct {
		at   time.Duration
		want int // records so far
	}{
		{0, 0},
		{5 * time.Second, 0},
		{9999 * time.Millisecond, 0},
		{10001 * time.Millisecond, 1},
		{10002 * time.Millisecond, 1},
		{20 * time.Second, 1},
		{20002 * time.Millisecond, 2},
	} {
		now = start.Add(step.at)
		report(inspect.Progress{Step: inspect.StepFiles, Pass: 2, Done: uint64(step.at / time.Millisecond), Total: 1 << 40})
		if len(h.records) != step.want {
			t.Fatalf("%v after the start, logProgress has logged %d records, want %d (ADR 0070 section 7)", step.at, len(h.records), step.want)
		}
	}
	for i, done := range []uint64{10001, 20002} {
		r := h.records[i]
		got := map[string]slog.Value{}
		r.Attrs(func(a slog.Attr) bool {
			got[a.Key] = a.Value
			return true
		})
		want := map[string]slog.Value{"step": slog.StringValue("read files"), "pass": slog.Int64Value(2), "done": slog.Uint64Value(done),
			"of": slog.Uint64Value(1 << 40)}
		if r.Level != slog.LevelInfo || r.Message != "check is running" || !maps.EqualFunc(got, want, slog.Value.Equal) {
			t.Errorf("record %d is %v %q with %v, want INFO \"check is running\" with %v, each of the same kind (ADR 0070 section 7)", i, r.Level,
				r.Message, got, want)
		}
	}
}

// in70WantUsage requires a refused command line of the command name: status 2, nothing on
// stdout, exactly text as the only error, and the command's hint last.
func in70WantUsage(t *testing.T, name string, got flags49Result, text string) {
	t.Helper()
	what := "strata admin " + name
	if got.status != 2 || got.stdout != "" {
		t.Errorf("%s = %d with stdout %q, want 2 and nothing (ADR 0070 section 1)", what, got.status, got.stdout)
	}
	body, ok := strings.CutSuffix(got.stderr, cmd46Hint(name))
	if !ok {
		t.Errorf("%s: stderr = %q, want its last line to be %q (ADR 0070 section 1)", what, got.stderr, cmd46Hint(name))
		return
	}
	if errs := cmd46Errors(t, what, body); len(errs) != 1 || errs[0] != text {
		t.Errorf("%s printed the errors\n  got  %q\n  want %q alone\n(ADR 0070 section 1)", what, errs, text)
	}
}

// TestCheckJudgesMemory pins the two limits of --memory, and its place among the checks of
// the command line. Nothing is opened.
func TestCheckJudgesMemory(t *testing.T) {
	base := t.TempDir()
	missing := base + "/missing"
	const small = "--memory 511 is too small: give at least 512"
	for _, tc := range []struct {
		flags []string
		text  string
	}{
		{[]string{"--memory", "511"}, small},
		{[]string{"--memory", "65537"}, "--memory 65537 is too large: give at most 65536, which is 64 GiB"},
		{[]string{"--memory", "511", "--key-file", base + "/keys/"}, small},
		{[]string{"--key-file", base + "/keys/", "--memory", "511"}, small},
		{[]string{"--memory", "511", "--endpoint", "http://127.0.0.1:9"},
			"--bucket " + strconv.QuoteToASCII(missing) + " is a local directory, but --endpoint is only for an S3 bucket: leave out --endpoint"},
	} {
		args := append([]string{"admin", "check", "--bucket", missing}, tc.flags...)
		in70WantUsage(t, "check", flags49Run(t, args...), tc.text)
		flags49WantAbsent(t, args, missing)
	}
	// --memory comes before a bucket that is two directories.
	two := base + "/two"
	bucket := mt69TwoDirectories(t, two)
	before := cr67Tree(t, two)
	in70WantUsage(t, "check", flags49Run(t, "admin", "check", "--bucket", bucket, "--memory", "511"), small)
	cr67WantSame(t, "strata admin check --memory 511 of two directories", "ADR 0070 section 1", two, before)

	for _, memory := range []string{"512", "65536"} {
		args := []string{"admin", "check", "--bucket", missing, "--memory", memory}
		cmd46Want(t, "strata admin check --memory "+memory, flags49Run(t, args...), 1, "", "bucket: ")
		flags49WantAbsent(t, args, missing)
	}
}

// TestInfoAndCheckJudgeTheKeyFile pins the two rules on the path of --key-file. The file
// is sound, so only its place is wrong.
func TestInfoAndCheckJudgeTheKeyFile(t *testing.T) {
	dir := cmd46Empty(t)
	if err := os.Mkdir(dir+"/sub", 0o755); err != nil {
		t.Fatalf("setup: Mkdir: %v", err)
	}
	inside := []string{cr67PutKey(t, dir+"/key", "inside"), cr67PutKey(t, dir+"/sub/key", "inside")}
	directory := t.TempDir() + "/"
	for _, name := range cmd46Readers {
		for _, path := range inside {
			in70WantUsage(t, name, in70Run(t, name, dir, "--key-file", path), "--key-file "+strconv.QuoteToASCII(path)+
				" is inside the directory of the bucket, so whoever can read the bucket would have the key; choose another place")
		}
		in70WantUsage(t, name, in70Run(t, name, dir, "--key-file", directory),
			"--key-file "+strconv.QuoteToASCII(directory)+" names a directory; give the path of a file")
	}
}

// TestFlagsOfOneCommand pins which command has --contents, --memory and --key-file, and
// that --all is gone (ADR 0070 section 1).
func TestFlagsOfOneCommand(t *testing.T) {
	missing := t.TempDir() + "/missing"
	for _, tc := range []struct {
		name string
		flag []string
		text string
	}{
		{"info", []string{"--contents"}, `unknown flag "--contents"`},
		{"info", []string{"--memory", "1024"}, `unknown flag "--memory"`},
		{"info", []string{"--all"}, `unknown flag "--all"`},
		{"test-store", []string{"--contents"}, `unknown flag "--contents"`},
		{"test-store", []string{"--memory", "1024"}, `unknown flag "--memory"`},
		{"test-store", []string{"--key-file", "key"}, `unknown flag "--key-file"`},
		{"test-store", []string{"--all"}, `unknown flag "--all"`},
	} {
		for _, args := range [][]string{append([]string{"admin", tc.name}, tc.flag...),
			append([]string{"admin", tc.name, "--bucket", missing}, tc.flag...)} {
			cmd46WantRefusal(t, tc.name, args, flags49Run(t, args...), tc.text)
			flags49WantAbsent(t, args, missing)
		}
	}
	for _, all := range []string{"--all", "--all=true", "-all"} {
		args := []string{"admin", "check", "--bucket", missing, all}
		in70WantUsage(t, "check", flags49Run(t, args...), "--all is gone: strata admin check looks at the active state alone")
		flags49WantAbsent(t, args, missing)
	}
}

// in70LimitWriter is a stdout that notes the memory limit at its first Write. The buffer is
// not embedded: io.WriteString would then use its WriteString, and pass Write by.
type in70LimitWriter struct {
	out   bytes.Buffer
	limit int64
	wrote bool
}

func (w *in70LimitWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.limit, w.wrote = debug.SetMemoryLimit(-1), true
	}
	return w.out.Write(b)
}

var _ io.Writer = (*in70LimitWriter)(nil)

// TestCheckSetsTheMemoryLimit pins ADR 0070 section 8, The garbage collector: check runs
// under --memory, unless the operator has set GOMEMLIMIT, and puts the old limit back.
func TestCheckSetsTheMemoryLimit(t *testing.T) {
	f := in70Make(t, "", "", "a.bin")
	const old = int64(3) << 30
	before := debug.SetMemoryLimit(old)
	t.Cleanup(func() { debug.SetMemoryLimit(before) })
	for _, tc := range []struct {
		name, env string
		flags     []string
		want      int64
	}{
		{"the default", "", nil, 1024 << 20},
		{"--memory 600", "", []string{"--memory", "600"}, 600 << 20},
		{"GOMEMLIMIT is set", "2GiB", []string{"--memory", "600"}, old},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOMEMLIMIT", tc.env)
			var stdout in70LimitWriter
			var stderr bytes.Buffer
			args := append([]string{"admin", "check", "--bucket", f.dir}, tc.flags...)
			if status := runMain(args, &stdout, &stderr); status != 0 || !stdout.wrote {
				t.Fatalf("runMain(%q) = %d, wrote to stdout: %v, want 0 and true. Its stderr:\n%s", args, status, stdout.wrote, stderr.String())
			}
			if stdout.limit != tc.want {
				t.Errorf("runMain(%q): the memory limit at the first write is %d, want %d (ADR 0070 section 8)", args, stdout.limit, tc.want)
			}
			if after := debug.SetMemoryLimit(-1); after != old {
				t.Errorf("after runMain(%q) the memory limit is %d, want the old one, %d (ADR 0070 section 8)", args, after, old)
			}
		})
	}
}
