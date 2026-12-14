package main

// Clean-room tests for the commands "strata info" and "strata snapshots", and
// for what every command shares, issue #10, written without reading the
// implementation, from
// docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md: section 1
// (the command line, the texts and the help), section 5 (the output, the exit
// status and the case table), section 7 (splitCommand) and section 8 (the test
// surface). What "strata verify" prints is in verify_command_test.go.
//
// As in flags_test.go, no command line here may be able to serve: a mount
// command line that a wrong build could accept carries --check.

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"strata/internal/store"
)

const (
	cmd46Time      = "2023-11-14T22:13:20Z" // 1700000000 seconds
	cmd46Integrity = "blobfs: the namespace failed its integrity check"

	// The format-1 fixture of ADR 0038 section 13.
	cmd46V1Key  = "snapshots/00000000000000000003-0123456789ab.json.gz"
	cmd46V1Root = `{"version":1,"epoch":3,"snapshot":"snapshots/00000000000000000003-0123456789ab.json.gz","fsid":12345,"written":1700000000000000000,"writer":"legacy-host/1"}`
	cmd46V1Snap = `{"version":1,"epoch":3,"next_ino":3,"chunk_size":4096,"inodes":{"1":{"id":1,"gen":1,"t":2,"m":493,"u":501,"g":20,"n":2,"sz":0,"at":1700000000000000000,"mt":1700000000000000000,"ct":1700000000000000000,"e":{"hello.txt":2}},"2":{"id":2,"gen":1,"t":1,"m":420,"u":501,"g":20,"n":1,"sz":0,"at":1700000000000000000,"mt":1700000000000000000,"ct":1700000000000000000,"p":1}},"created":1700000000000000000}`
)

// cmd46Names are the commands.
var cmd46Names = []string{"info", "snapshots", "verify"}

// cmd46Hint is the last line after a refused command line of a command (ADR
// 0046 section 1).
func cmd46Hint(name string) string {
	return "Run \"strata " + name + " --help\" to list the flags.\n"
}

// cmd46Put stores b at key in the bucket dir.
func cmd46Put(t *testing.T, dir, key string, b []byte) {
	t.Helper()
	l, err := store.NewLocal(dir)
	if err != nil {
		t.Fatalf("setup: store.NewLocal(%q): %v", dir, err)
	}
	if err := l.Put(context.Background(), key, b); err != nil {
		t.Fatalf("setup: Put(%q): %v", key, err)
	}
}

// cmd46Delete deletes key from the bucket dir.
func cmd46Delete(t *testing.T, dir, key string) {
	t.Helper()
	l, err := store.OpenLocal(dir)
	if err != nil {
		t.Fatalf("setup: store.OpenLocal(%q): %v", dir, err)
	}
	if err := l.Delete(context.Background(), key); err != nil {
		t.Fatalf("setup: Delete(%q): %v", key, err)
	}
}

// cmd46Gzip gzips s.
func cmd46Gzip(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatalf("setup: gzip: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("setup: gzip: %v", err)
	}
	return buf.Bytes()
}

// cmd46Stored is the format-2 fixture's snapshot at epoch: its key and its
// stored bytes.
func cmd46Stored(t *testing.T, epoch uint64) (string, []byte) {
	t.Helper()
	a, b := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	stored := cmd46Gzip(t, `{"version":2,"epoch":`+strconv.FormatUint(epoch, 10)+
		`,"next_ino":5,"chunk_size":4096,"fsid":12345,"created":1700000000000000000,"inodes":{`+
		`"1":{"id":1,"gen":1,"t":2,"m":493,"u":501,"g":20,"n":2,"sz":0,"at":1,"mt":1,"ct":1,"e":{"a":2,"b":3,"l":4}},`+
		`"2":{"id":2,"gen":1,"t":1,"m":420,"u":501,"g":20,"n":1,"sz":12288,"at":1,"mt":1,"ct":1,"p":1,`+
		`"c":[{"h":"`+a+`","s":4096},{"s":4096},{"h":"`+a+`","s":4096}]},`+
		`"3":{"id":3,"gen":1,"t":1,"m":420,"u":501,"g":20,"n":1,"sz":100,"at":1,"mt":1,"ct":1,"p":1,`+
		`"c":[{"h":"`+b+`","s":100}]},`+
		`"4":{"id":4,"gen":1,"t":5,"m":511,"u":501,"g":20,"n":1,"sz":1,"at":1,"mt":1,"ct":1,"p":1,"lt":"a"}}}`)
	return cmd46Key(epoch, stored), stored
}

// cmd46Key is the format-2 key of stored at epoch.
func cmd46Key(epoch uint64, stored []byte) string {
	sum := sha256.Sum256(stored)
	return fmt.Sprintf("snapshots/%020d-0123456789ab-%s.json.gz", epoch, hex.EncodeToString(sum[:]))
}

// cmd46PutRoot stores a root pointer.
func cmd46PutRoot(t *testing.T, dir string, version int, epoch, fsid uint64, key, writer string) {
	t.Helper()
	b, err := json.Marshal(map[string]any{"version": version, "epoch": epoch, "snapshot": key, "fsid": fsid,
		"written": int64(1700000000000000000), "writer": writer})
	if err != nil {
		t.Fatalf("setup: marshalling a root pointer: %v", err)
	}
	cmd46Put(t, dir, "root", b)
}

// cmd46Empty makes an empty bucket and returns its path.
func cmd46Empty(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "bucket")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("setup: Mkdir(%q): %v", dir, err)
	}
	return dir
}

// cmd46Bucket makes a bucket with the format-2 fixture at each epoch and a root
// pointer that names the last. It returns its path and the keys.
func cmd46Bucket(t *testing.T, epochs ...uint64) (string, []string) {
	t.Helper()
	dir := cmd46Empty(t)
	var keys []string
	for _, e := range epochs {
		key, stored := cmd46Stored(t, e)
		cmd46Put(t, dir, key, stored)
		keys = append(keys, key)
	}
	last := len(epochs) - 1
	cmd46PutRoot(t, dir, 2, epochs[last], 12345, keys[last], "host/1")
	return dir, keys
}

// cmd46V1 makes a bucket with the format-1 fixture.
func cmd46V1(t *testing.T) string {
	t.Helper()
	dir := cmd46Empty(t)
	cmd46Put(t, dir, cmd46V1Key, cmd46Gzip(t, cmd46V1Snap))
	cmd46Put(t, dir, "root", []byte(cmd46V1Root))
	return dir
}

// cmd46Damage flips a bit in the middle of the snapshot of epoch at key.
func cmd46Damage(t *testing.T, dir, key string, epoch uint64) {
	t.Helper()
	_, stored := cmd46Stored(t, epoch)
	stored[len(stored)/2] ^= 1
	cmd46Put(t, dir, key, stored)
}

// cmd46Head is the first three lines of info.
func cmd46Head(dir string, format int, fsid, epoch uint64, writer, key, check string) string {
	return fmt.Sprintf("bucket=%s format=%d fsid=%d\nepoch=%d committed=%s writer=%s\nsnapshot=%s snapshot-check=%s\n",
		strconv.QuoteToASCII(dir), format, fsid, epoch, cmd46Time, strconv.QuoteToASCII(writer),
		strconv.QuoteToASCII(key), check)
}

// cmd46Tail is the last three lines of info for the format-2 fixture.
func cmd46Tail(snapshots int) string {
	return fmt.Sprintf("files=2 directories=1 symlinks=1 file-bytes=12388\n"+
		"chunk-size=4096 chunks=2 chunk-bytes=4196\nsnapshots=%d\n", snapshots)
}

// cmd46Line is the line of snapshots for the format-2 fixture, sound.
func cmd46Line(epoch uint64, key, current string) string {
	return fmt.Sprintf("epoch=%d created=%s inodes=4 check=ok current=%s key=%s\n", epoch, cmd46Time, current,
		strconv.QuoteToASCII(key))
}

// cmd46Bad is the line of snapshots for a damaged or missing snapshot.
func cmd46Bad(epoch uint64, key, check, current string) string {
	return fmt.Sprintf("epoch=%d created=unknown inodes=unknown check=%s current=%s key=%s\n", epoch, check, current,
		strconv.QuoteToASCII(key))
}

// cmd46Tree returns every name below dir, and the bytes of each file.
func cmd46Tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			tree[path+"/"] = ""
			return nil
		}
		b, err := os.ReadFile(path)
		tree[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatalf("walking %q: %v", dir, err)
	}
	return tree
}

// cmd46Run runs a command on the bucket dir, and requires the directory to have
// the same names and bytes before and after it (ADR 0046 section 8).
func cmd46Run(t *testing.T, name, dir string) flags49Result {
	t.Helper()
	before := cmd46Tree(t, dir)
	got := flags49Run(t, name, "--bucket", dir)
	after := cmd46Tree(t, dir)
	for path, b := range before {
		if a, ok := after[path]; !ok || a != b {
			t.Errorf("strata %s changed or removed %q, want nothing written (ADR 0046 sections 3 and 8)", name, path)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			t.Errorf("strata %s created %q, want nothing written (ADR 0046 sections 3 and 8)", name, path)
		}
	}
	return got
}

// cmd46Errors returns the lines of stderr that begin with "strata: ", without
// it. Every other line must be a log record.
func cmd46Errors(t *testing.T, what, stderr string) []string {
	t.Helper()
	if stderr == "" {
		return nil
	}
	body, ok := strings.CutSuffix(stderr, "\n")
	if !ok {
		t.Errorf("%s: stderr %q does not end its last line", what, stderr)
	}
	var out []string
	for _, line := range strings.Split(body, "\n") {
		if text, ok := strings.CutPrefix(line, "strata: "); ok {
			out = append(out, text)
		} else if !strings.Contains(line, "level=") {
			t.Errorf("%s: stderr has the line %q, want only log records and one line for the error (ADR 0046 section 5)",
				what, line)
		}
	}
	return out
}

// cmd46Want requires a status, the whole of stdout, and on stderr one error
// that contains text, or no error if text is "". It never wants the hint.
func cmd46Want(t *testing.T, what string, got flags49Result, status int, stdout, text string) {
	t.Helper()
	if got.status != status {
		t.Errorf("%s = %d, want %d (ADR 0046 section 5). Its stderr:\n%s", what, got.status, status, got.stderr)
	}
	if got.stdout != stdout {
		t.Errorf("%s stdout\n  got\n%s\n  want\n%s\n(ADR 0046 section 5)", what, got.stdout, stdout)
	}
	if strings.Contains(got.stderr, "--help") {
		t.Errorf("%s stderr = %q, want no hint: the command line is not wrong (ADR 0046 section 1)", what, got.stderr)
	}
	errs := cmd46Errors(t, what, got.stderr)
	if text == "" {
		if len(errs) != 0 {
			t.Errorf("%s printed the errors %q, want none (ADR 0046 section 5)", what, errs)
		}
		return
	}
	if len(errs) != 1 || !strings.Contains(errs[0], text) {
		t.Errorf("%s printed the errors %q, want one that contains %q (ADR 0046 sections 5 and 7)", what, errs, text)
	}
}

// TestCommandsOnTheFixtures pins ADR 0046 section 5's output byte for byte, for
// a bucket of each format.
func TestCommandsOnTheFixtures(t *testing.T) {
	t.Run("format 2", func(t *testing.T) {
		dir, keys := cmd46Bucket(t, 7)
		q, k := strconv.QuoteToASCII(dir), strconv.QuoteToASCII(keys[0])
		cmd46Want(t, "strata info", cmd46Run(t, "info", dir), 0, "bucket="+q+" format=2 fsid=12345\n"+
			"epoch=7 committed=2023-11-14T22:13:20Z writer=\"host/1\"\n"+
			"snapshot="+k+" snapshot-check=ok\n"+
			"files=2 directories=1 symlinks=1 file-bytes=12388\n"+
			"chunk-size=4096 chunks=2 chunk-bytes=4196\n"+
			"snapshots=1\n", "")
		cmd46Want(t, "strata snapshots", cmd46Run(t, "snapshots", dir), 0,
			"epoch=7 created=2023-11-14T22:13:20Z inodes=4 check=ok current=yes key="+k+"\n", "")
	})
	t.Run("format 1", func(t *testing.T) {
		dir := cmd46V1(t)
		q, k := strconv.QuoteToASCII(dir), strconv.QuoteToASCII(cmd46V1Key)
		cmd46Want(t, "strata info", cmd46Run(t, "info", dir), 0, "bucket="+q+" format=1 fsid=12345\n"+
			"epoch=3 committed=2023-11-14T22:13:20Z writer=\"legacy-host/1\"\n"+
			"snapshot="+k+" snapshot-check=unverifiable\n"+
			"files=1 directories=1 symlinks=0 file-bytes=0\n"+
			"chunk-size=4096 chunks=0 chunk-bytes=0\n"+
			"snapshots=1\n", "")
		cmd46Want(t, "strata snapshots", cmd46Run(t, "snapshots", dir), 0,
			"epoch=3 created=2023-11-14T22:13:20Z inodes=2 check=unverifiable current=yes key="+k+"\n", "")
	})
}

// cmd46Case is a bucket and what the two commands give on it.
type cmd46Case struct {
	dir             string
	info            string // stdout
	infoStatus      int
	snapshots       string // stdout
	snapshotsStatus int
	text            string // what the error contains
}

// cmd46BelowOne is the case of a root pointer whose version, below 1, is read as
// version: the bytes root, or the fixture's with that version if root is nil.
func cmd46BelowOne(t *testing.T, root []byte, version int) cmd46Case {
	t.Helper()
	dir, k := cmd46Bucket(t, 6, 7)
	if root != nil {
		cmd46Put(t, dir, "root", root)
	} else {
		cmd46PutRoot(t, dir, version, 7, 12345, k[1], "host/1")
	}
	return cmd46Case{dir, "", 3, cmd46Line(6, k[0], "no") + cmd46Line(7, k[1], "no"), 3, fmt.Sprintf(
		"bucket holds format version %d; this build reads versions 1 and 2, and writes 2: %s", version, cmd46Integrity)}
}

// TestCommandsInEachCase pins each row of ADR 0046 section 5's case table that a
// directory can produce. A store error, a snapshot pruned during the run and a
// root pointer that moves need a store that a test controls: they are in
// internal/blobfs/inspect_test.go. Where the current snapshot does not load,
// strata verify prints nothing on stdout, and gives the error and the status of
// strata info.
func TestCommandsInEachCase(t *testing.T) {
	const missing = ", which is not in the bucket: " + cmd46Integrity
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T) cmd46Case
	}{
		{"healthy", func(t *testing.T) cmd46Case {
			dir, k := cmd46Bucket(t, 6, 7)
			return cmd46Case{dir, cmd46Head(dir, 2, 12345, 7, "host/1", k[1], "ok") + cmd46Tail(2), 0,
				cmd46Line(6, k[0], "no") + cmd46Line(7, k[1], "yes"), 0, ""}
		}},
		{"current snapshot damaged", func(t *testing.T) cmd46Case {
			dir, k := cmd46Bucket(t, 6, 7)
			cmd46Damage(t, dir, k[1], 7)
			return cmd46Case{dir, cmd46Head(dir, 2, 12345, 7, "host/1", k[1], "damaged"), 3,
				cmd46Line(6, k[0], "no") + cmd46Bad(7, k[1], "damaged", "yes"), 3, "failed verification"}
		}},
		{"current snapshot does not decode", func(t *testing.T) cmd46Case {
			dir, k := cmd46Bucket(t, 6)
			stored := []byte("not gzip")
			key := cmd46Key(7, stored)
			cmd46Put(t, dir, key, stored)
			cmd46PutRoot(t, dir, 2, 7, 12345, key, "host/1")
			return cmd46Case{dir, cmd46Head(dir, 2, 12345, 7, "host/1", key, "damaged"), 3,
				cmd46Line(6, k[0], "no") + cmd46Bad(7, key, "damaged", "yes"), 3, cmd46Integrity}
		}},
		{"current snapshot missing", func(t *testing.T) cmd46Case {
			dir, k := cmd46Bucket(t, 6, 7)
			cmd46Delete(t, dir, k[1])
			return cmd46Case{dir, cmd46Head(dir, 2, 12345, 7, "host/1", k[1], "missing"), 3,
				cmd46Line(6, k[0], "no") + cmd46Bad(7, k[1], "missing", "yes"), 3,
				"root pointer names snapshot \"" + k[1] + "\"" + missing}
		}},
		{"root pointer of another fsid", func(t *testing.T) cmd46Case {
			dir, k := cmd46Bucket(t, 7)
			cmd46PutRoot(t, dir, 2, 7, 12346, k[0], "host/1")
			return cmd46Case{dir, cmd46Head(dir, 2, 12346, 7, "host/1", k[0], "damaged"), 3,
				cmd46Line(7, k[0], "yes"), 3, "fsid 12346 in the root pointer, 12345 in the snapshot"}
		}},
		{"root pointer of another epoch", func(t *testing.T) cmd46Case {
			dir, k := cmd46Bucket(t, 7)
			cmd46PutRoot(t, dir, 2, 8, 12345, k[0], "host/1")
			return cmd46Case{dir, cmd46Head(dir, 2, 12345, 8, "host/1", k[0], "damaged"), 3,
				cmd46Line(7, k[0], "yes"), 3, "epoch 8 in the root pointer, 7 in the key, 7 in the snapshot"}
		}},
		{"root pointer lost", func(t *testing.T) cmd46Case {
			dir, k := cmd46Bucket(t, 6, 7)
			cmd46Delete(t, dir, "root")
			return cmd46Case{dir, "", 3, cmd46Line(6, k[0], "no") + cmd46Line(7, k[1], "no"), 3,
				"blobfs: the root pointer is gone, but the bucket holds a filesystem's snapshots or chunks"}
		}},
		{"root pointer lost, with only a chunk", func(t *testing.T) cmd46Case {
			dir := cmd46Empty(t)
			cmd46Put(t, dir, "chunks/"+strings.Repeat("ab", 32), []byte("x"))
			return cmd46Case{dir, "", 3, "", 3,
				"blobfs: the root pointer is gone, but the bucket holds a filesystem's snapshots or chunks"}
		}},
		{"root pointer not readable as one", func(t *testing.T) cmd46Case {
			dir, k := cmd46Bucket(t, 6, 7)
			cmd46Put(t, dir, "root", []byte("not a root pointer"))
			return cmd46Case{dir, "", 3, cmd46Line(6, k[0], "no") + cmd46Line(7, k[1], "no"), 3, cmd46Integrity}
		}},
		{"root pointer null", func(t *testing.T) cmd46Case {
			return cmd46BelowOne(t, []byte("null"), 0)
		}},
		{"root pointer an empty object", func(t *testing.T) cmd46Case {
			return cmd46BelowOne(t, []byte("{}"), 0)
		}},
		{"root pointer of version 0", func(t *testing.T) cmd46Case {
			return cmd46BelowOne(t, nil, 0)
		}},
		{"root pointer of version -1", func(t *testing.T) cmd46Case {
			return cmd46BelowOne(t, nil, -1)
		}},
		{"first run cut short", func(t *testing.T) cmd46Case {
			dir, k := cmd46Bucket(t, 1)
			cmd46Delete(t, dir, "root")
			return cmd46Case{dir, "", 1, cmd46Line(1, k[0], "no"), 1, "first run was cut short"}
		}},
		{"empty", func(t *testing.T) cmd46Case {
			return cmd46Case{cmd46Empty(t), "", 1, "", 1, "blobfs: the bucket holds no filesystem"}
		}},
		{"no object of strata's", func(t *testing.T) cmd46Case {
			dir := cmd46Empty(t)
			cmd46Put(t, dir, "unrelated/object", []byte("x"))
			return cmd46Case{dir, "", 1, "", 1, "blobfs: the bucket holds no filesystem"}
		}},
		{"unknown format", func(t *testing.T) cmd46Case {
			dir, k := cmd46Bucket(t, 7)
			cmd46PutRoot(t, dir, 3, 7, 12345, k[0], "host/1")
			return cmd46Case{dir, "", 1, "", 1, "bucket holds format version 3"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.setup(t)
			info := cmd46Run(t, "info", c.dir)
			cmd46Want(t, "strata info", info, c.infoStatus, c.info, c.text)
			cmd46Want(t, "strata snapshots", cmd46Run(t, "snapshots", c.dir), c.snapshotsStatus, c.snapshots, c.text)
			if c.text == "" { // the snapshot loads, but the fixture has no chunks
				return
			}
			verify := cmd46Run(t, "verify", c.dir)
			cmd46Want(t, "strata verify", verify, c.infoStatus, "", c.text)
			got, want := cmd46Errors(t, "strata verify", verify.stderr), cmd46Errors(t, "strata info", info.stderr)
			if !slices.Equal(got, want) {
				t.Errorf("strata verify printed the errors %q, want those of strata info, %q (ADR 0046 sections 4 and 5)", got, want)
			}
		})
	}
}

// TestCommandsOnADamagedOlderSnapshot pins the row "Only an older snapshot
// damaged" of ADR 0046 section 5: info does not read it, and snapshots exits 3
// with every line, and gives the reason on stderr. The table names no error
// line for it, so none is wanted or refused here.
func TestCommandsOnADamagedOlderSnapshot(t *testing.T) {
	dir, k := cmd46Bucket(t, 6, 7)
	cmd46Damage(t, dir, k[0], 6)
	cmd46Want(t, "strata info", cmd46Run(t, "info", dir), 0,
		cmd46Head(dir, 2, 12345, 7, "host/1", k[1], "ok")+cmd46Tail(2), "")

	got := cmd46Run(t, "snapshots", dir)
	if got.status != 3 {
		t.Errorf("strata snapshots = %d, want 3 (ADR 0046 section 5). Its stderr:\n%s", got.status, got.stderr)
	}
	if want := cmd46Bad(6, k[0], "damaged", "no") + cmd46Line(7, k[1], "yes"); got.stdout != want {
		t.Errorf("strata snapshots stdout\n  got\n%s\n  want\n%s\n(ADR 0046 section 5)", got.stdout, want)
	}
	if !strings.Contains(got.stderr, "failed verification") {
		t.Errorf("strata snapshots stderr = %q, want the reason for the damaged snapshot (ADR 0046 section 5)", got.stderr)
	}
	cmd46Errors(t, "strata snapshots", got.stderr)
}

// cmd46NoWriter is a stdout whose every Write fails.
type cmd46NoWriter struct{}

func (cmd46NoWriter) Write([]byte) (int, error) { return 0, errors.New("injected write failure") }

// TestCommandsWhenStdoutFails pins ADR 0046 sections 5 and 7: damage that was
// found gives status 3 also when stdout cannot be written, and without damage a
// failed write gives 1.
func TestCommandsWhenStdoutFails(t *testing.T) {
	healthy, _ := cmd46Bucket(t, 6, 7)
	lost, _ := cmd46Bucket(t, 6, 7)
	cmd46Delete(t, lost, "root")
	damaged, k := cmd46Bucket(t, 6, 7)
	cmd46Damage(t, damaged, k[1], 7)
	for _, tc := range []struct {
		name string
		args []string
		want int
	}{
		{"snapshots, the root pointer lost", []string{"snapshots", "--bucket", lost}, 3},
		{"snapshots, healthy", []string{"snapshots", "--bucket", healthy}, 1},
		{"info, the current snapshot damaged", []string{"info", "--bucket", damaged}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			if got := runMain(tc.args, cmd46NoWriter{}, &stderr); got != tc.want {
				t.Errorf("runMain(%q) with a stdout that cannot be written = %d, want %d (ADR 0046 section 7). Its stderr:\n%s",
					tc.args, got, tc.want, stderr.String())
			}
		})
	}
}

// cmd46WantRefusal requires a command line of the command name that parseFlags
// refuses: status 2, nothing on stdout, and only the error and the command's
// hint on stderr (ADR 0046 section 1).
func cmd46WantRefusal(t *testing.T, name string, args []string, got flags49Result, text string) {
	t.Helper()
	if got.status != 2 {
		t.Errorf("runMain(%q) = %d, want 2 (ADR 0046 section 1)", args, got.status)
	}
	if got.stdout != "" {
		t.Errorf("runMain(%q) stdout = %q, want it empty (ADR 0046 section 1)", args, got.stdout)
	}
	if want := "strata: " + text + "\n" + cmd46Hint(name); got.stderr != want {
		t.Errorf("runMain(%q) stderr\n  got  %q\n  want %q\n(ADR 0046 section 1)", args, got.stderr, want)
	}
}

// TestRunMainRefusesAnUnknownCommand pins ADR 0046 section 1: the first
// argument is the command if it does not begin with "-", the empty one
// included. The mount's hint follows.
func TestRunMainRefusesAnUnknownCommand(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	for _, word := range []string{"x", ""} {
		for _, args := range [][]string{
			{word},
			{word, "--bucket", missing, "--check"},
			{word, "--help", "--check"},
		} {
			flags49WantParserRefusal(t, args, flags49Run(t, args...),
				fmt.Sprintf("unknown command %q: the commands are info, snapshots and verify", word))
			flags49WantAbsent(t, args, missing)
		}
	}
}

// TestRunMainRefusesACommandAfterAFlag pins ADR 0046 section 1: a command name
// after a flag never starts a mount, and the text says where it goes.
func TestRunMainRefusesACommandAfterAFlag(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	for _, name := range cmd46Names {
		args := []string{"--bucket", missing, name, "--check"}
		flags49WantParserRefusal(t, args, flags49Run(t, args...), fmt.Sprintf(
			"unexpected argument %q: a command comes first, as in \"strata %s --bucket BUCKET\"", name, name))
		flags49WantAbsent(t, args, missing)
	}
}

// TestCommandsRefuseACommandLine pins ADR 0046 section 1's texts for a command's
// own command line that parseFlags refuses.
func TestCommandsRefuseACommandLine(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	for _, name := range cmd46Names {
		stray := func(word string) string {
			return fmt.Sprintf("unexpected argument %q: strata %s takes only flags", word, name)
		}
		for _, tc := range []struct {
			rest []string
			text string
		}{
			{[]string{"x"}, stray("x")},
			{[]string{"info"}, stray("info")},
			{[]string{"snapshots"}, stray("snapshots")},
			{[]string{"x", "--bucket", missing}, stray("x")},
			{[]string{"--bucket", missing, "x"}, stray("x")},
			{[]string{"--bucket", missing, "snapshots"}, stray("snapshots")},
			{[]string{"--listen", "X"}, `unknown flag "--listen"`},
			{[]string{"--bucket", missing, "--listen", "X"}, `unknown flag "--listen"`},
			{[]string{"--read-only"}, `unknown flag "--read-only"`},
			{[]string{"--bucket", missing, "--read-only"}, `unknown flag "--read-only"`},
			{[]string{"-bucket", missing}, `unknown flag -bucket; did you mean --bucket?`},
		} {
			args := append([]string{name}, tc.rest...)
			cmd46WantRefusal(t, name, args, flags49Run(t, args...), tc.text)
			flags49WantAbsent(t, args, missing)
		}
	}
}

// TestCommandsRefuseABucket pins ADR 0046 section 1's order: a missing --bucket
// and a wrong one are refused after the flags and the record "starting", with
// the command's hint last.
func TestCommandsRefuseABucket(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	for _, name := range cmd46Names {
		for _, tc := range []struct {
			rest  []string
			exact string // "" where only --bucket is pinned
		}{
			{nil, "--bucket is required"},
			{[]string{"--bucket", "s3://b/p"}, ""},
		} {
			args := append([]string{name}, tc.rest...)
			got := flags49Run(t, args...)
			if got.status != 2 || got.stdout != "" {
				t.Errorf("runMain(%q) = %d with stdout %q, want 2 and nothing (ADR 0046 section 1)", args, got.status, got.stdout)
			}
			body, ok := strings.CutSuffix(got.stderr, cmd46Hint(name))
			if !ok {
				t.Errorf("runMain(%q) stderr = %q, want its last line to be %q (ADR 0046 section 1)", args, got.stderr,
					cmd46Hint(name))
				continue
			}
			if first, _, _ := strings.Cut(body, "\n"); !strings.Contains(first, "msg=starting") {
				t.Errorf("runMain(%q) stderr = %q, want the record \"starting\" first (ADR 0046 section 1)", args, got.stderr)
			}
			errs := cmd46Errors(t, fmt.Sprintf("runMain(%q)", args), body)
			if len(errs) != 1 || !strings.Contains(errs[0], "--bucket") || (tc.exact != "" && errs[0] != tc.exact) {
				t.Errorf("runMain(%q) printed the errors %q, want one that names --bucket, and exactly %q if that is set "+
					"(ADR 0046 section 1)", args, errs, tc.exact)
			}
		}
	}
}

// TestCommandsOnAMissingDirectory pins ADR 0046 section 1, "Opening the
// bucket": status 1, no hint, a text that does not name --read-only, and
// nothing created.
func TestCommandsOnAMissingDirectory(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	for _, name := range cmd46Names {
		args := []string{name, "--bucket", missing}
		got := flags49Run(t, args...)
		cmd46Want(t, "strata "+name, got, 1, "", "bucket: store: stat "+missing+": no such file or directory")
		if strings.Contains(got.stderr, "--read-only") {
			t.Errorf("runMain(%q) stderr = %q, want it not to name --read-only, which a command does not have (ADR 0046 "+
				"section 1)", args, got.stderr)
		}
		flags49WantAbsent(t, args, missing)
	}
}

// cmd46WantHelp requires status 0 and nothing on stderr, and returns stdout.
func cmd46WantHelp(t *testing.T, args []string) string {
	t.Helper()
	got := flags49Run(t, args...)
	if got.status != 0 || got.stderr != "" {
		t.Errorf("runMain(%q) = %d with stderr %q, want 0 and nothing (ADR 0046 section 1, ADR 0049 section 4)", args,
			got.status, got.stderr)
	}
	return got.stdout
}

// TestMountHelpNamesTheCommands pins what ADR 0046 section 1 adds to
// "strata --help".
func TestMountHelpNamesTheCommands(t *testing.T) {
	const want = `Usage:
  strata --bucket BUCKET [flags]
  strata --version
  strata info --bucket BUCKET [flags]
  strata snapshots --bucket BUCKET [flags]
  strata verify --bucket BUCKET [flags]

Commands, which read the bucket and never write it:
  info        show the filesystem in the bucket
  snapshots   list the snapshots in the bucket
  verify      check the files in the bucket for lost or damaged chunks
Run "strata COMMAND --help" for a command's flags.
`
	for _, args := range [][]string{{"--help"}, {"-h"}} {
		help := cmd46WantHelp(t, args)
		if !strings.Contains(help, want) {
			t.Errorf("runMain(%q) stdout does not contain\n%s\n(ADR 0046 section 1). It is:\n%s", args, want, help)
		}
	}
}

// TestCommandHelp pins ADR 0046 section 1's help of each command: the text
// before the flags, and exactly the flags that the command has. Only verify has
// --all and --contents, and the others name neither them nor verify.
func TestCommandHelp(t *testing.T) {
	flagLine := regexp.MustCompile(`(?m)^(?:  -[A-Za-z],|     ) --([a-z-]+)`)
	shared := []string{"bucket", "endpoint", "help", "path-style", "region"}
	lines := []string{"\n  -b, --bucket BUCKET\n", "\n  -e, --endpoint ", "\n  -h, --help\n"}
	for _, tc := range []struct {
		name   string
		first  string
		status string // the line of status 3
		flags  []string
		lines  []string
		absent []string
	}{
		{"info", "strata info - show the filesystem in a bucket",
			"  3  the root pointer or a snapshot is lost or damaged",
			shared, lines, []string{"verify", "--all", "--contents", "--listen"}},
		{"snapshots", "strata snapshots - list the snapshots in a bucket",
			"  3  the root pointer or a snapshot is lost or damaged",
			shared, lines, []string{"verify", "--all", "--contents", "--listen"}},
		{"verify", "strata verify - check the files in a bucket for lost or damaged chunks",
			"  3  the root pointer, a snapshot or a chunk is lost or damaged",
			[]string{"all", "bucket", "contents", "endpoint", "help", "path-style", "region"},
			append([]string{
				"\n      --all\n        check the files of the older snapshots too\n",
				"\n      --contents\n        fetch every chunk and check its contents, which downloads all the data\n",
			}, lines...), []string{"--listen", "--verify-chunks"}},
	} {
		name := tc.name
		want := tc.first + `

It reads the bucket and writes nothing, so it can run beside a mount.

Usage:
  strata ` + name + ` --bucket BUCKET [flags]

Exit status:
  0  no damage was found
  1  strata cannot tell: no filesystem, an unknown format or an error
  2  the command line is wrong
` + tc.status + `

Flags:
A long flag takes two dashes and a one-letter flag takes one. Give a value as
--flag VALUE or --flag=VALUE, or as -f VALUE.

`
		help := cmd46WantHelp(t, []string{name, "--help"})
		if !strings.HasPrefix(help, want) {
			t.Errorf("strata %s --help does not begin with\n%s\n(ADR 0046 section 1). It is:\n%s", name, want, help)
		}
		var flags []string
		for _, m := range flagLine.FindAllStringSubmatch(help, -1) {
			flags = append(flags, m[1])
		}
		if !slices.Equal(flags, tc.flags) {
			t.Errorf("strata %s --help lists the flags %q, want exactly %q (ADR 0046 section 1). It is:\n%s", name, flags,
				tc.flags, help)
		}
		for _, line := range tc.lines {
			if !strings.Contains(help, line) {
				t.Errorf("strata %s --help does not contain %q (ADR 0046 section 1). It is:\n%s", name, line, help)
			}
		}
		for _, word := range tc.absent {
			if strings.Contains(help, word) {
				t.Errorf("strata %s --help contains %q, want it absent (ADR 0046 section 1). It is:\n%s", name, word, help)
			}
		}
		if short := cmd46WantHelp(t, []string{name, "-h"}); short != help {
			t.Errorf("strata %s -h printed\n%s\nwant what --help prints (ADR 0049 section 2)", name, short)
		}
	}
}

// TestCommandsTakeTheLetter pins ADR 0046 section 1: -b works in a command.
func TestCommandsTakeTheLetter(t *testing.T) {
	dir, k := cmd46Bucket(t, 7)
	cmd46Want(t, "strata info -b", flags49Run(t, "info", "-b", dir), 0,
		cmd46Head(dir, 2, 12345, 7, "host/1", k[0], "ok")+cmd46Tail(1), "")
	cmd46Want(t, "strata snapshots -b", flags49Run(t, "snapshots", "-b", dir), 0, cmd46Line(7, k[0], "yes"), "")
}

// cmd46WantASCII requires every byte of s to be printable ASCII or the end of a
// line.
func cmd46WantASCII(t *testing.T, what, s string) {
	t.Helper()
	for i := 0; i < len(s); i++ {
		if c := s[i]; c != '\n' && (c < 0x20 || c > 0x7e) {
			t.Errorf("%s holds the raw byte %#02x at %d, want only printable ASCII (ADR 0046 section 5): %q", what, c, i, s)
			return
		}
	}
}

// TestCommandsPrintOneASCIILine pins ADR 0046 section 5: what a root pointer
// holds reaches the terminal only as Go escapes, in the report and in the
// error, and the error is one line.
func TestCommandsPrintOneASCIILine(t *testing.T) {
	odd := string(rune(0x1b)) + "[31m" + string(rune('\n')) + string(rune(0xe4))
	t.Run("the snapshot's key and the writer", func(t *testing.T) {
		dir := cmd46Empty(t)
		key := "snapshots/" + odd + ".json.gz"
		cmd46PutRoot(t, dir, 1, 3, 12345, key, odd)
		for name, stdout := range map[string]string{
			"info":      cmd46Head(dir, 1, 12345, 3, odd, key, "missing"),
			"snapshots": cmd46Bad(3, key, "missing", "yes"),
		} {
			got := cmd46Run(t, name, dir)
			cmd46Want(t, "strata "+name, got, 3, stdout, strings.Trim(strconv.QuoteToASCII(odd), `"`)+".json.gz")
			cmd46WantASCII(t, "strata "+name+" stdout", got.stdout)
			cmd46WantASCII(t, "strata "+name+" stderr", got.stderr)
		}
	})
	t.Run("a root pointer that is not one", func(t *testing.T) {
		dir := cmd46Empty(t)
		cmd46Put(t, dir, "root", []byte(odd))
		for _, name := range cmd46Names {
			got := cmd46Run(t, name, dir)
			cmd46Want(t, "strata "+name, got, 3, "", cmd46Integrity)
			cmd46WantASCII(t, "strata "+name+" stderr", got.stderr)
		}
	})
}

// TestSplitCommand pins ADR 0046 sections 1 and 7: the first argument is the
// command if it does not begin with "-". The empty argument is
// TestRunMainRefusesAnUnknownCommand's, since section 7 does not say how
// splitCommand tells it from no command.
func TestSplitCommand(t *testing.T) {
	for _, tc := range []struct {
		args []string
		name string
		rest []string
	}{
		{nil, "", nil},
		{[]string{"info"}, "info", nil},
		{[]string{"info", "--bucket", "X"}, "info", []string{"--bucket", "X"}},
		{[]string{"x", "info"}, "x", []string{"info"}},
		{[]string{"--bucket", "X", "info"}, "", []string{"--bucket", "X", "info"}},
		{[]string{"-b", "X"}, "", []string{"-b", "X"}},
		{[]string{"--"}, "", []string{"--"}},
		{[]string{"-"}, "", []string{"-"}},
	} {
		name, rest := splitCommand(tc.args)
		if name != tc.name || !slices.Equal(rest, tc.rest) {
			t.Errorf("splitCommand(%q) = %q, %q, want %q, %q (ADR 0046 section 7)", tc.args, name, rest, tc.name, tc.rest)
		}
	}
}
