//go:build unix

package main

// Helpers of the clean-room tests of "strata create", part P7 of ADR 0067, which are
// in create_command_test.go and keyfile_test.go. They are written without reading the
// implementation, from
// docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md
// sections 6, 12 and 13, and
// docs/adr/0062-client-side-encryption-derives-every-key-from-one-key-file-and-a-configuration-object-says-how-to-open-the-bucket.md
// section 8.
//
// No command line reaches strata create yet, so the tests call runCreate. Every bucket
// is a local directory of the test, and no test uses a network.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/tree"
	"strata/internal/volume"
)

const (
	// cr67Hint is the line after an error of the command line (ADR 0067 section 6).
	cr67Hint = "Run \"strata create --help\" to list the flags.\n"

	// cr67Warning is the owner's text of ADR 0073 section 6, as it is printed.
	cr67Warning = `Without compression, someone who can read the bucket but has no key can already see roughly how large your files are. With compression, that person also sees how well each part of a file shrinks. This can show what kind of data it holds and where it changes, and makes known files easier to recognise.

If a file holds a secret near text that comes from outsiders, as logs, mailboxes and databases often do, it can help them to guess the secret. They need no access to this filesystem to do that.

If this matters, do not use compression. This cannot be changed later.
`

	// What is said of a key file that this run made (ADR 0067 section 6): after
	// cr67Stays comes one of the other two, or nothing.
	cr67UseAgain  = "; for another try, use it without --generate-key"
	cr67UseResume = "; to finish a creation here, use it with --resume and without --generate-key"

	cr67Config = "strata-config"
	cr67Fsinfo = "fsinfo"
)

// cr67Stays is the part of the sentence about the key file that is always there.
func cr67Stays(path string) string {
	return "; the key file " + strconv.QuoteToASCII(path) +
		" stays; keep it, since it can be the key of a filesystem in this bucket"
}

// cr67KeyOf returns 32 bytes that look random, and are the same for the same name.
func cr67KeyOf(name string) []byte {
	sum := sha256.Sum256([]byte("a key of the tests of strata create: " + name))
	return sum[:]
}

// cr67WriteFile makes a file with exactly the mode.
func cr67WriteFile(t *testing.T, path string, b []byte, mode fs.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatalf("setup: WriteFile(%q): %v", path, err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("setup: Chmod(%q): %v", path, err)
	}
}

// cr67PutKey makes a sound key file with the key of name, and returns its path.
func cr67PutKey(t *testing.T, path, name string) string {
	t.Helper()
	cr67WriteFile(t, path, cr67KeyOf(name), 0o600)
	return path
}

// cr67ReadFile reads a file that must be there.
func cr67ReadFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", path, err)
	}
	return b
}

// cr67Mkdir makes a directory and its parents, and returns its path.
func cr67Mkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("setup: MkdirAll(%q): %v", path, err)
	}
	return path
}

// cr67Link makes a symbolic link at path.
func cr67Link(t *testing.T, target, path string) string {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatalf("setup: Symlink(%q, %q): %v", target, path, err)
	}
	return path
}

// cr67Remove removes a file or a tree that must be there.
func cr67Remove(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("setup: nothing to remove: %v", err)
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatalf("setup: RemoveAll(%q): %v", path, err)
	}
}

// cr67Dots returns path as it is, and fails the test if it no longer has a ".." in
// its middle: filepath.Join and its friends take that away before strata sees it.
func cr67Dots(t *testing.T, path string) string {
	t.Helper()
	if !strings.Contains(path, "/../") {
		t.Fatalf("setup: the path %q holds no \"/../\", so the test would prove nothing", path)
	}
	return path
}

// cr67Tree returns every name below dir with its mode, and with the bytes of a file
// or the target of a link. It follows no link.
func cr67Tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		what := info.Mode().String()
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			what += " to " + target
		case info.Mode().IsRegular():
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			what += " " + string(b)
		}
		found[path] = what
		return nil
	})
	if err != nil {
		t.Fatalf("walking %q: %v", dir, err)
	}
	return found
}

// cr67WantSame requires that nothing below dir changed since before.
func cr67WantSame(t *testing.T, what, ref, dir string, before map[string]string) {
	t.Helper()
	if after := cr67Tree(t, dir); !maps.Equal(before, after) {
		t.Errorf("%s changed the files\n  from %q\n  to   %q\nwant nothing made or changed (%s)", what, before, after, ref)
	}
}

// cr67WantGone requires that nothing at all is at path.
func cr67WantGone(t *testing.T, what, ref, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: Lstat(%q) gives %v, want that nothing is there (%s)", what, path, err, ref)
	}
}

// cr67WantKeyFile requires a whole key file at path: 32 bytes, and mode 0600.
func cr67WantKeyFile(t *testing.T, what, ref, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Errorf("%s: the key file is not there: %v (%s)", what, err, ref)
		return
	}
	if info.Mode() != 0o600 || info.Size() != 32 {
		t.Errorf("%s: the key file has the mode %v and %d bytes, want a regular file with mode 0600 and 32 bytes (%s)", what,
			info.Mode(), info.Size(), ref)
	}
}

// cr67Hooks is a store that a test changes. The functions run before the request.
type cr67Hooks struct {
	store.Store
	name        string                                      // in place of the store's own, unless it is ""
	conditional error                                       // what every PutIfMatch gives, unless it is nil
	onList      func()                                      // before each List
	onWrite     func(ctx context.Context, key string) error // an error stops the write
}

func (s cr67Hooks) Name() string {
	if s.name != "" {
		return s.name
	}
	return s.Store.Name()
}

func (s cr67Hooks) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	if s.onList != nil {
		s.onList()
	}
	return s.Store.List(ctx, prefix, after, max)
}

func (s cr67Hooks) Put(ctx context.Context, key string, data []byte) error {
	if s.onWrite != nil {
		if err := s.onWrite(ctx, key); err != nil {
			return err
		}
	}
	return s.Store.Put(ctx, key, data)
}

func (s cr67Hooks) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	if s.conditional != nil {
		return "", s.conditional
	}
	if s.onWrite != nil {
		if err := s.onWrite(ctx, key); err != nil {
			return "", err
		}
	}
	return s.Store.PutIfMatch(ctx, key, data, etag)
}

// cr67CtxStore is a store whose reads fail once their context has ended, as those of an
// S3 store do. A local one ignores its context.
type cr67CtxStore struct {
	store.Store
}

func (s cr67CtxStore) Get(ctx context.Context, key string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.Store.Get(ctx, key)
}

func (s cr67CtxStore) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	return s.Store.GetWithETag(ctx, key)
}

func (s cr67CtxStore) GetRange(ctx context.Context, key string, off, n int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.Store.GetRange(ctx, key, off, n)
}

func (s cr67CtxStore) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return store.ObjectInfo{}, err
	}
	return s.Store.Head(ctx, key)
}

func (s cr67CtxStore) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.Store.List(ctx, prefix, after, max)
}

// cr67EnvWith is the env of a real run, with the hooks around each store that it opens.
func cr67EnvWith(hooks cr67Hooks) createEnv {
	env := processCreateEnv()
	open := env.open
	env.open = func(ref bucketRef, source bucketFlags) (store.Store, error) {
		st, err := open(ref, source)
		if err != nil {
			return nil, err
		}
		h := hooks
		h.Store = st
		return h, nil
	}
	return env
}

// cr67FailAt is an env whose store refuses each write that begins with prefix.
func cr67FailAt(prefix string) createEnv {
	return cr67EnvWith(cr67Hooks{onWrite: func(_ context.Context, key string) error {
		if strings.HasPrefix(key, prefix) {
			return errors.New("injected store failure")
		}
		return nil
	}})
}

// cr67NoOpen is an env that fails the test if the bucket is opened, or a key file is
// written.
func cr67NoOpen(t *testing.T, what, ref string) createEnv {
	env := processCreateEnv()
	env.open = func(bucket bucketRef, _ bucketFlags) (store.Store, error) {
		t.Errorf("%s opened the bucket %+v, want no bucket opened (%s)", what, bucket, ref)
		return nil, errors.New("the test opens no bucket")
	}
	env.write = func(*os.File, []byte) (int, error) {
		t.Errorf("%s wrote a key file, want none made (%s)", what, ref)
		return 0, errors.New("the test makes no key file")
	}
	return env
}

// cr67Writer keeps what is written. on runs first, and an error stops the write.
type cr67Writer struct {
	buf bytes.Buffer
	on  func(p []byte) error
}

func (w *cr67Writer) Write(p []byte) (int, error) {
	if w.on != nil {
		if err := w.on(p); err != nil {
			return 0, err
		}
	}
	return w.buf.Write(p)
}

// cr67RunTo runs runCreate in its own goroutine, which recovers a panic, and waits for
// it under flags49Bound.
func cr67RunTo(t *testing.T, ctx context.Context, env createEnv, stdout, stderr io.Writer, args ...string) int {
	t.Helper()
	done := make(chan int, 1)
	panicked := make(chan any, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				panicked <- p
			}
		}()
		done <- runCreate(ctx, args, stdout, stderr, env)
	}()
	select {
	case status := <-done:
		return status
	case p := <-panicked:
		t.Fatalf("runCreate(%q) panicked with %v", args, p)
	case <-time.After(flags49Bound):
		t.Fatalf("runCreate(%q) has not returned after %v", args, flags49Bound)
	}
	return -1
}

// cr67KeyBytes returns what the key file of the command line holds, if it can hold a
// key, and else nil. It opens nothing but a regular file.
func cr67KeyBytes(args []string) []byte {
	for i, arg := range args {
		if arg != "--key-file" || i+1 == len(args) {
			continue
		}
		info, err := os.Stat(args[i+1])
		if err != nil || !info.Mode().IsRegular() || info.Size() < 31 {
			return nil
		}
		b, err := os.ReadFile(args[i+1])
		if err != nil {
			return nil
		}
		return b
	}
	return nil
}

// cr67WantNoKey requires that neither output holds one of the keys: not the bytes, not
// their hex in either case, and not their base64 (ADR 0067 section 13, test 31; ADR
// 0062 section 8).
func cr67WantNoKey(t *testing.T, args []string, got flags49Result, keys ...[]byte) {
	t.Helper()
	for _, key := range keys {
		if len(key) == 0 {
			continue
		}
		for form, text := range map[string]string{
			"the bytes":       string(key),
			"lowercase hex":   hex.EncodeToString(key),
			"uppercase hex":   strings.ToUpper(hex.EncodeToString(key)),
			"base64":          base64.RawStdEncoding.EncodeToString(key),
			"base64 for URLs": base64.RawURLEncoding.EncodeToString(key),
		} {
			if strings.Contains(got.stdout, text) || strings.Contains(got.stderr, text) {
				t.Errorf("runCreate(%q) printed the key as %s, want no byte of it shown (ADR 0067 section 13, test 31; ADR 0062 "+
					"section 8)", args, form)
			}
		}
	}
}

// cr67Run runs runCreate and keeps both outputs. After every run it looks for the key
// in them, with the key file as it was before the run and as it is after it.
func cr67Run(t *testing.T, ctx context.Context, env createEnv, args ...string) flags49Result {
	t.Helper()
	before := cr67KeyBytes(args)
	var stdout, stderr bytes.Buffer
	status := cr67RunTo(t, ctx, env, &stdout, &stderr, args...)
	got := flags49Result{status, stdout.String(), stderr.String()}
	cr67WantNoKey(t, args, got, before, cr67KeyBytes(args))
	return got
}

// cr67Args is the command line for the bucket. Without a keyPath it is a plain one.
func cr67Args(bucket, keyPath string, extra ...string) []string {
	args := []string{"--bucket", bucket}
	if keyPath == "" {
		args = append(args, "--no-encryption")
	} else {
		args = append(args, "--key-file", keyPath)
	}
	return append(args, extra...)
}

// cr67Make makes a filesystem that a test needs.
func cr67Make(t *testing.T, dir, keyPath string, extra ...string) {
	t.Helper()
	args := cr67Args(dir, keyPath, extra...)
	if got := cr67Run(t, t.Context(), processCreateEnv(), args...); got.status != 0 {
		t.Fatalf("setup: runCreate(%q) = %d, want 0 (ADR 0067 section 6). Its stderr:\n%s", args, got.status, got.stderr)
	}
}

// cr67Rest requires that stderr begins with the record "starting" (ADR 0067 section
// 6), and returns what follows that line.
func cr67Rest(t *testing.T, what, stderr string) string {
	t.Helper()
	first, rest, _ := strings.Cut(stderr, "\n")
	if !strings.Contains(first, "msg=starting") {
		t.Errorf("%s: stderr = %q, want the record \"starting\" first (ADR 0067 section 6, The log)", what, stderr)
		return stderr
	}
	return rest
}

// cr67WantStop requires a run that stopped: the status, nothing on stdout, and on
// stderr after the record "starting" exactly before, the error, and for status 2 the
// hint. before is "" or the warning.
func cr67WantStop(t *testing.T, what, ref string, got flags49Result, status int, before, text string) {
	t.Helper()
	if got.status != status {
		t.Errorf("%s = %d, want %d (%s). Its stderr:\n%s", what, got.status, status, ref, got.stderr)
	}
	if got.stdout != "" {
		t.Errorf("%s: stdout = %q, want it empty (%s)", what, got.stdout, ref)
	}
	want := before + "strata: " + text + "\n"
	if status == 2 {
		want += cr67Hint
	}
	if rest := cr67Rest(t, what, got.stderr); rest != want {
		t.Errorf("%s: stderr after the first record\n  got  %q\n  want %q\n(%s)", what, rest, want, ref)
	}
	cmd46WantASCII(t, what+": stderr", got.stderr)
}

// cr67WantStopLike is cr67WantStop with status 1 for a text that holds the words of
// the system in its middle.
func cr67WantStopLike(t *testing.T, what, ref string, got flags49Result, prefix, suffix string) {
	t.Helper()
	if got.status != 1 {
		t.Errorf("%s = %d, want 1 (%s). Its stderr:\n%s", what, got.status, ref, got.stderr)
	}
	if got.stdout != "" {
		t.Errorf("%s: stdout = %q, want it empty (%s)", what, got.stdout, ref)
	}
	cr67WantLine(t, what, ref, cr67Rest(t, what, got.stderr), prefix, suffix)
}

// cr67WantLine requires one line of an error that begins with prefix, ends with
// suffix, and has something between them.
func cr67WantLine(t *testing.T, what, ref, line, prefix, suffix string) {
	t.Helper()
	cmd46WantASCII(t, what+": the error", line)
	if strings.Count(line, "\n") != 1 || !strings.HasPrefix(line, "strata: "+prefix) || !strings.HasSuffix(line, suffix+"\n") ||
		len(line) <= len("strata: ")+len(prefix)+len(suffix)+1 {
		t.Errorf("%s: the error\n  got  %q\n  want one line that begins with %q\n  and ends with %q\n(%s)", what, line,
			"strata: "+prefix, suffix, ref)
	}
}

// cr67SealKey is the seal.Key of 32 bytes. The end of the test destroys it.
func cr67SealKey(t *testing.T, b []byte) *seal.Key {
	t.Helper()
	key, err := seal.NewKey(bytes.Clone(b))
	if err != nil {
		t.Fatalf("setup: seal.NewKey of %d bytes: %v", len(b), err)
	}
	t.Cleanup(func() {
		if err := key.Destroy(); err != nil {
			t.Errorf("cleanup: Destroy of a key: %v", err)
		}
	})
	return key
}

// cr67OpenWith opens the filesystem in dir for writing, with the 32 bytes of a key, or
// as a plain one if key is nil.
func cr67OpenWith(t *testing.T, dir string, key []byte) (*volume.Volume, error) {
	t.Helper()
	st, err := store.OpenLocal(dir)
	if err != nil {
		t.Fatalf("store.OpenLocal(%q): %v", dir, err)
	}
	o := volume.Options{Objects: st, Label: "test/1", Log: slog.New(slog.DiscardHandler), Now: time.Now}
	if key != nil {
		o.Encrypted, o.Key = true, cr67SealKey(t, key)
	}
	return volume.Open(t.Context(), o)
}

// cr67Root reads the root directory of an open filesystem in dir.
func cr67Root(t *testing.T, dir string, v *volume.Volume) (inode.Record, error) {
	t.Helper()
	st, err := store.OpenLocal(dir)
	if err != nil {
		t.Fatalf("store.OpenLocal(%q): %v", dir, err)
	}
	layer, err := block.New(block.Options{Objects: st, Sealer: v.Sealer()})
	if err != nil {
		t.Fatalf("setup: block.New: %v", err)
	}
	defer layer.Close()
	layout, err := tree.DataLayout(v.Sealer().Config().MaxChunk)
	if err != nil {
		t.Fatalf("setup: tree.DataLayout: %v", err)
	}
	codec, err := inode.NewCodec(layout)
	if err != nil {
		t.Fatalf("setup: inode.NewCodec: %v", err)
	}
	file, err := inode.NewFile(layer, codec)
	if err != nil {
		t.Fatalf("setup: inode.NewFile: %v", err)
	}
	return volume.RootDirectory(t.Context(), file, codec, v.Info().Active)
}

// cr67WantOpens requires a whole filesystem in dir: volume.Open accepts it, and its
// root directory can be read. keyPath is "" for a plain one.
func cr67WantOpens(t *testing.T, what, ref, dir, keyPath string) *volume.Volume {
	t.Helper()
	var key []byte
	if keyPath != "" {
		key = cr67ReadFile(t, keyPath)
	}
	v, err := cr67OpenWith(t, dir, key)
	if err != nil {
		t.Fatalf("%s: the filesystem in %q does not open: %v (%s)", what, dir, err, ref)
	}
	if _, err := cr67Root(t, dir, v); err != nil {
		t.Errorf("%s: the root directory of the filesystem in %q: %v (%s)", what, dir, err, ref)
	}
	return v
}

// cr67Created is what a run that made a filesystem must have made.
type cr67Created struct {
	bucket      string // as given
	dir         string // where the filesystem is
	keyPath     string // as given, or "" for a plain one
	maxChunk    uint32
	compression seal.Compression
	uid, gid    uint32
	warning     bool // the warning is due
}

// cr67Defaults is a filesystem that was made in the local bucket dir with no flag but
// those of cr67Args (ADR 0067 section 6).
func cr67Defaults(dir, keyPath string) cr67Created {
	uid, gid := currentIDs()
	c := cr67Created{bucket: dir, dir: dir, keyPath: keyPath, maxChunk: 1048576, compression: seal.CompressionDeflate, uid: uid, gid: gid}
	if keyPath != "" {
		c.compression = seal.CompressionNone
	}
	return c
}

// cr67Result is the whole of standard output for c and the id (ADR 0067 section 6,
// What it prints).
func cr67Result(c cr67Created, id [32]byte) string {
	encryption, last := "none", "Keep a copy of strata-config. Without it, strata does not open the filesystem.\n"
	if c.keyPath != "" {
		encryption = "aes-256-gcm"
		last = "key-file=" + strconv.QuoteToASCII(c.keyPath) + "\n" +
			"Keep a copy of the key file and of strata-config. Without both, nobody can read the data.\n"
	}
	word := map[seal.Compression]string{seal.CompressionNone: "none", seal.CompressionDeflate: "deflate"}[c.compression]
	return fmt.Sprintf("created bucket=%s format=3 id=%s\nencryption=%s max-chunk=%d compression=%s root-uid=%d root-gid=%d\n",
		strconv.QuoteToASCII(c.bucket), hex.EncodeToString(id[:]), encryption, c.maxChunk, word, c.uid, c.gid) + last
}

// cr67WantCreated requires a run that made c: status 0, exactly the result on stdout,
// nothing but the record "starting" and a due warning on stderr, and a filesystem that
// opens and says the same.
func cr67WantCreated(t *testing.T, what, ref string, got flags49Result, c cr67Created) *volume.Volume {
	t.Helper()
	if got.status != 0 {
		t.Fatalf("%s = %d, want 0 (%s). Its stderr:\n%s", what, got.status, ref, got.stderr)
	}
	want := ""
	if c.warning {
		want = cr67Warning
	}
	if rest := cr67Rest(t, what, got.stderr); rest != want {
		t.Errorf("%s: stderr after the first record\n  got  %q\n  want %q\n(%s)", what, rest, want, ref)
	}
	v := cr67WantOpens(t, what, ref, c.dir, c.keyPath)
	config := v.Sealer().Config()
	if config.Encrypted != (c.keyPath != "") || config.MaxChunk != c.maxChunk || config.Compression != c.compression {
		t.Errorf("%s: strata-config says encrypted %v, max-chunk %d and compression %v, want %v, %d and %v (%s)", what,
			config.Encrypted, config.MaxChunk, config.Compression, c.keyPath != "", c.maxChunk, c.compression, ref)
	}
	if want := cr67Result(c, config.ID); got.stdout != want {
		t.Errorf("%s: stdout\n  got\n%s\n  want\n%s\n(%s)", what, got.stdout, want, ref)
	}
	root, err := cr67Root(t, c.dir, v)
	if err != nil {
		t.Fatalf("%s: the root directory: %v (%s)", what, err, ref)
	}
	if uint32(root.UID) != c.uid || uint32(root.GID) != c.gid {
		t.Errorf("%s: the root directory belongs to %d:%d, want %d:%d (%s)", what, root.UID, root.GID, c.uid, c.gid, ref)
	}
	return v
}
