package main

// Clean-room tests for the command "strata admin check" on a filesystem of format
// 2, issue #10, written without reading the implementation, from
// docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md: section 1
// (its two flags), section 5 (the lines, the verdict, the exit status and the
// case table) and section 8 (the test surface). The command was "strata verify"
// there, and has its name from part K8 of
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md.
//
// The helpers cmd46* are in commands_test.go and flags49* in flags_test.go.
// What check shares with the other commands, and the buckets whose current
// snapshot does not load, are in commands_test.go too. What check finds, and
// what it must not call damage, is in internal/blobfs/verify_bucket_test.go.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// vc46Chunk is a chunk of real bytes, so that they hash to its name.
type vc46Chunk struct {
	data []byte
	hash string
}

// vc46Make makes the chunk of n bytes that name stands for.
func vc46Make(name string, n int) vc46Chunk {
	b := bytes.Repeat([]byte(name+";"), n/(len(name)+1)+1)[:n]
	sum := sha256.Sum256(b)
	return vc46Chunk{data: b, hash: hex.EncodeToString(sum[:])}
}

func (c vc46Chunk) key() string { return "chunks/" + c.hash }

func (c vc46Chunk) ref() map[string]any { return map[string]any{"h": c.hash, "s": len(c.data)} }

// The chunks of the fixture. D is in the older snapshot alone.
var (
	vc46A = vc46Make("A", 4096)
	vc46B = vc46Make("B", 100)
	vc46C = vc46Make("C", 4096)
	vc46D = vc46Make("D", 4096)
)

// vc46NS is a namespace: its inodes by number.
type vc46NS map[string]map[string]any

// vc46Inode is an inode of type typ, 1 for a file and 2 for a directory.
func vc46Inode(id, typ int) map[string]any {
	return map[string]any{"id": id, "gen": 1, "t": typ, "m": 0o755, "u": 501, "g": 20, "n": 1, "sz": 0, "at": 1, "mt": 1,
		"ct": 1}
}

// vc46Dir is a directory inode, in the root directory if it is not that itself.
func vc46Dir(id int, entries map[string]int) map[string]any {
	i := vc46Inode(id, 2)
	i["e"] = entries
	if id != 1 {
		i["p"] = 1
	}
	return i
}

// vc46File is a file inode in the root directory with refs as its contents.
func vc46File(id int, refs ...map[string]any) map[string]any {
	i := vc46Inode(id, 1)
	size := 0
	for _, r := range refs {
		size += r["s"].(int)
	}
	i["p"], i["sz"], i["c"] = 1, size, refs
	return i
}

// vc46Base is a fresh copy of the fixture's namespace: /a has a hole, A, a hole
// and A, /b has A and B, and /d/c has C.
func vc46Base() vc46NS {
	hole := map[string]any{"s": 4096}
	c := vc46File(5, vc46C.ref())
	c["p"] = 4
	return vc46NS{
		"1": vc46Dir(1, map[string]int{"a": 2, "b": 3, "d": 4}),
		"2": vc46File(2, hole, vc46A.ref(), hole, vc46A.ref()),
		"3": vc46File(3, vc46A.ref(), vc46B.ref()),
		"4": vc46Dir(4, map[string]int{"c": 5}),
		"5": c,
	}
}

// vc46Commit stores ns as the snapshot of epoch and a root pointer that names
// it, and returns the snapshot's key.
func vc46Commit(t *testing.T, dir string, epoch uint64, ns vc46NS) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{"version": 2, "epoch": epoch, "next_ino": 100, "chunk_size": 4096,
		"fsid": 12345, "created": int64(1700000000000000000), "inodes": ns})
	if err != nil {
		t.Fatalf("setup: marshalling a snapshot: %v", err)
	}
	stored := cmd46Gzip(t, string(body))
	key := cmd46Key(epoch, stored)
	cmd46Put(t, dir, key, stored)
	cmd46PutRoot(t, dir, 2, epoch, 12345, key, "host/1")
	return key
}

// vc46Bucket makes a healthy bucket: at epoch 6 a namespace whose file /old has
// D, and at epoch 7 ns. It returns its path and the key of the older snapshot.
func vc46Bucket(t *testing.T, ns vc46NS) (dir, older string) {
	t.Helper()
	dir = cmd46Empty(t)
	for _, c := range []vc46Chunk{vc46A, vc46B, vc46C, vc46D} {
		cmd46Put(t, dir, c.key(), c.data)
	}
	older = vc46Commit(t, dir, 6, vc46NS{
		"1": vc46Dir(1, map[string]int{"old": 2}),
		"2": vc46File(2, vc46D.ref()),
	})
	vc46Commit(t, dir, 7, ns)
	return dir, older
}

// vc46Flip stores c with one bit of its middle byte flipped.
func vc46Flip(t *testing.T, dir string, c vc46Chunk) {
	t.Helper()
	b := slices.Clone(c.data)
	b[len(b)/2] ^= 1
	cmd46Put(t, dir, c.key(), b)
}

// vc46Run runs strata admin check on the bucket dir with more flags, and requires
// the directory to have the same names and bytes before and after it.
func vc46Run(t *testing.T, dir string, flags ...string) flags49Result {
	t.Helper()
	before := cmd46Tree(t, dir)
	got := flags49Run(t, append([]string{"admin", "check", "--bucket", dir}, flags...)...)
	after := cmd46Tree(t, dir)
	for path, b := range before {
		if a, ok := after[path]; !ok || a != b {
			t.Errorf("strata admin check %q changed or removed %q, want nothing written (ADR 0046 sections 3 and 8)", flags, path)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			t.Errorf("strata admin check %q created %q, want nothing written (ADR 0046 sections 3 and 8)", flags, path)
		}
	}
	return got
}

// vc46Verdict is the last line of a run at epoch 7. Its zero values say that
// everything was checked and nothing found.
type vc46Verdict struct {
	result        string
	incomplete    bool
	all, contents bool

	snapshots, chunks           int
	missing, wrongSize, corrupt int
	namespace, damagedSnapshots int
	unchecked                   int
}

func (v vc46Verdict) line() string {
	yes := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	return fmt.Sprintf("result=%s complete=%s epoch=7 all=%s contents=%s snapshots=%d chunks=%d missing=%d wrong-size=%d "+
		"corrupt=%d namespace=%d damaged-snapshots=%d unchecked=%d\n", v.result, yes(!v.incomplete), yes(v.all),
		yes(v.contents), v.snapshots, v.chunks, v.missing, v.wrongSize, v.corrupt, v.namespace, v.damagedSnapshots,
		v.unchecked)
}

// vc46Sorted is stdout with the lines before the last one sorted, since the
// order of the findings is not promised (ADR 0046 section 5).
func vc46Sorted(stdout string) string {
	lines := strings.SplitAfter(stdout, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > 1 {
		slices.Sort(lines[:len(lines)-1])
	}
	return strings.Join(lines, "")
}

// vc46Want requires a status and the whole of stdout: findings in any order,
// and then the verdict. An error of a run that is incomplete must contain text.
// Whether damage in a complete run gives an error line too is not said, so none
// is wanted or refused there.
func vc46Want(t *testing.T, what string, got flags49Result, status int, findings []string, v vc46Verdict, text string) {
	t.Helper()
	if got.status != status {
		t.Errorf("%s = %d, want %d (ADR 0046 section 5). Its stderr:\n%s", what, got.status, status, got.stderr)
	}
	if g, w := vc46Sorted(got.stdout), vc46Sorted(strings.Join(findings, "")+v.line()); g != w {
		t.Errorf("%s stdout, with the findings sorted\n  got\n%s\n  want\n%s\n(ADR 0046 section 5)", what, g, w)
	}
	if strings.Contains(got.stderr, "--help") {
		t.Errorf("%s stderr = %q, want no hint: the command line is not wrong (ADR 0046 section 1)", what, got.stderr)
	}
	errs := cmd46Errors(t, what, got.stderr)
	switch {
	case v.incomplete && (len(errs) != 1 || !strings.Contains(errs[0], text)):
		t.Errorf("%s printed the errors %q, want one that contains %q (ADR 0046 section 5)", what, errs, text)
	case !v.incomplete && status == 0 && len(errs) != 0:
		t.Errorf("%s printed the errors %q, want none (ADR 0046 section 5)", what, errs)
	}
}

// vc46Intact is the verdict on the healthy fixture without flags.
var vc46Intact = vc46Verdict{result: "intact", snapshots: 1, chunks: 3}

// TestVerifyCommandOnAnIntactBucket pins ADR 0046 section 5's report of an
// intact bucket byte for byte, with each choice of flags.
func TestVerifyCommandOnAnIntactBucket(t *testing.T) {
	dir, _ := vc46Bucket(t, vc46Base())
	cmd46Want(t, "strata admin check", cmd46Run(t, "check", dir), 0, "result=intact complete=yes epoch=7 all=no contents=no "+
		"snapshots=1 chunks=3 missing=0 wrong-size=0 corrupt=0 namespace=0 damaged-snapshots=0 unchecked=0\n", "")
	cmd46Want(t, "strata admin check -b", flags49Run(t, "admin", "check", "-b", dir), 0, vc46Intact.line(), "")
	for _, tc := range []struct {
		flags []string
		want  vc46Verdict
	}{
		{[]string{"--contents"}, vc46Verdict{result: "intact", contents: true, snapshots: 1, chunks: 3}},
		{[]string{"--all"}, vc46Verdict{result: "intact", all: true, snapshots: 2, chunks: 4}},
		{[]string{"--all", "--contents"}, vc46Verdict{result: "intact", all: true, contents: true, snapshots: 2, chunks: 4}},
	} {
		cmd46Want(t, fmt.Sprintf("strata admin check %q", tc.flags), vc46Run(t, dir, tc.flags...), 0, tc.want.line(), "")
	}

	v1 := cmd46V1(t)
	cmd46Want(t, "strata admin check on a format-1 bucket", vc46Run(t, v1), 0, "result=intact complete=yes epoch=3 all=no "+
		"contents=no snapshots=1 chunks=0 missing=0 wrong-size=0 corrupt=0 namespace=0 damaged-snapshots=0 unchecked=0\n", "")
}

// TestVerifyCommandOnADamagedBucket pins ADR 0046 section 5's lines for the
// findings, the verdict and status 3.
func TestVerifyCommandOnADamagedBucket(t *testing.T) {
	t.Run("missing, wrong-size and corrupt", func(t *testing.T) {
		dir, _ := vc46Bucket(t, vc46Base())
		cmd46Delete(t, dir, vc46A.key())
		cmd46Put(t, dir, vc46B.key(), vc46B.data[:50])
		vc46Flip(t, dir, vc46C)
		findings := []string{
			"missing epoch=7 chunk=" + vc46A.hash + " size=4096 file=\"/a\" offset=4096 places=2\n",
			"missing epoch=7 chunk=" + vc46A.hash + " size=4096 file=\"/b\" offset=0 places=1\n",
			"wrong-size epoch=7 chunk=" + vc46B.hash + " size=100 found=50 file=\"/b\" offset=4096 places=1\n",
		}
		want := vc46Verdict{result: "damaged", snapshots: 1, chunks: 3, missing: 1, wrongSize: 1}
		vc46Want(t, "strata admin check", vc46Run(t, dir), 3, findings, want, "")
		want.contents, want.corrupt = true, 1
		vc46Want(t, "strata admin check --contents", vc46Run(t, dir, "--contents"), 3, append(findings,
			"corrupt epoch=7 chunk="+vc46C.hash+" size=4096 file=\"/d/c\" offset=0 places=1\n"), want, "")
	})

	t.Run("one chunk flipped", func(t *testing.T) {
		dir, _ := vc46Bucket(t, vc46Base())
		vc46Flip(t, dir, vc46C)
		vc46Want(t, "strata admin check", vc46Run(t, dir), 0, nil, vc46Intact, "")
		vc46Want(t, "strata admin check --contents", vc46Run(t, dir, "--contents"), 3,
			[]string{"corrupt epoch=7 chunk=" + vc46C.hash + " size=4096 file=\"/d/c\" offset=0 places=1\n"},
			vc46Verdict{result: "damaged", contents: true, snapshots: 1, chunks: 3, corrupt: 1}, "")
	})

	t.Run("an inode that no path reaches", func(t *testing.T) {
		ns := vc46Base()
		ns["4"] = vc46Dir(4, map[string]int{})
		dir, _ := vc46Bucket(t, ns)
		cmd46Delete(t, dir, vc46C.key())
		vc46Want(t, "strata admin check", vc46Run(t, dir), 3,
			[]string{"missing epoch=7 chunk=" + vc46C.hash + " size=4096 inode=5 offset=0 places=1\n"},
			vc46Verdict{result: "damaged", snapshots: 1, chunks: 3, missing: 1}, "")
	})

	t.Run("a namespace fault", func(t *testing.T) {
		ns := vc46Base()
		delete(ns, "2")
		dir, _ := vc46Bucket(t, ns)
		vc46Want(t, "strata admin check", vc46Run(t, dir), 3,
			[]string{`namespace epoch=7 error="directory inode 1 has the entry \"a\", which names no inode"` + "\n"},
			vc46Verdict{result: "damaged", snapshots: 1, chunks: 3, namespace: 1}, "")
	})

	t.Run("a chunk of an older snapshot", func(t *testing.T) {
		dir, _ := vc46Bucket(t, vc46Base())
		cmd46Delete(t, dir, vc46D.key())
		vc46Want(t, "strata admin check", vc46Run(t, dir), 0, nil, vc46Intact, "")
		vc46Want(t, "strata admin check --all", vc46Run(t, dir, "--all"), 3,
			[]string{"missing epoch=6 chunk=" + vc46D.hash + " size=4096 file=\"/old\" offset=0 places=1\n"},
			vc46Verdict{result: "damaged", all: true, snapshots: 2, chunks: 4, missing: 1}, "")
	})
}

// vc46CutError cuts the quoted value of the last key, error, out of the first
// line of stdout, and requires it to be quoted and not empty. The error's words
// are not pinned where this is used.
func vc46CutError(t *testing.T, what string, got flags49Result) flags49Result {
	t.Helper()
	first, rest, _ := strings.Cut(got.stdout, "\n")
	head, quoted, ok := strings.Cut(first, " error=")
	text, err := strconv.Unquote(quoted)
	if !ok || err != nil || text == "" || quoted != strconv.QuoteToASCII(text) {
		t.Errorf("%s printed the line %q, want it to end in error= and a quoted text (ADR 0046 section 5)", what, first)
		return got
	}
	got.stdout = head + " error=\n" + rest
	return got
}

// TestVerifyCommandOnADamagedOlderSnapshot pins the two rows of ADR 0046
// section 5's table on verify for an older snapshot.
func TestVerifyCommandOnADamagedOlderSnapshot(t *testing.T) {
	dir, older := vc46Bucket(t, vc46Base())
	cmd46Put(t, dir, older, []byte("not the snapshot"))
	vc46Want(t, "strata admin check", vc46Run(t, dir), 0, nil, vc46Intact, "")
	got := vc46CutError(t, "strata admin check --all", vc46Run(t, dir, "--all"))
	vc46Want(t, "strata admin check --all", got, 3, []string{"snapshot epoch=6 key=" + strconv.QuoteToASCII(older) + " error=\n"},
		vc46Verdict{result: "damaged", all: true, snapshots: 1, chunks: 3, damagedSnapshots: 1}, "")
}

// TestVerifyCommandOnAnUnreadableChunk pins ADR 0046 section 5's row "A store
// error later", and the line of an unchecked chunk: status 1 and result=unknown,
// or status 3 if damage was found too. A chunk's file that nobody may read gives
// the store error, so root, who may read it, skips this test.
func TestVerifyCommandOnAnUnreadableChunk(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of any mode")
	}
	dir, _ := vc46Bucket(t, vc46Base())
	file := ""
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, vc46A.hash) {
			file = path
		}
		return err
	})
	if err != nil || file == "" {
		t.Fatalf("setup: looking for the file of chunk %s gave %q and %v", vc46A.hash, file, err)
	}
	if err := os.Chmod(file, 0); err != nil {
		t.Fatalf("setup: Chmod(%q): %v", file, err)
	}

	// vc46Run would read the file, so these runs do without its check.
	const text = "blobfs: chunks that could not be checked: 1"
	line := "unchecked epoch=7 chunk=" + vc46A.hash + " size=4096 error=\n"
	want := vc46Verdict{result: "unknown", incomplete: true, contents: true, snapshots: 1, chunks: 3, unchecked: 1}
	got := flags49Run(t, "admin", "check", "--bucket", dir, "--contents")
	vc46Want(t, "strata admin check --contents", vc46CutError(t, "strata admin check --contents", got), 1, []string{line}, want, text)

	cmd46Delete(t, dir, vc46C.key())
	want.result, want.missing = "damaged", 1
	missing := "missing epoch=7 chunk=" + vc46C.hash + " size=4096 file=\"/d/c\" offset=0 places=1\n"
	got = flags49Run(t, "admin", "check", "--bucket", dir, "--contents")
	if strings.HasPrefix(got.stdout, missing) { // the unchecked line is to be the first
		rest := strings.TrimPrefix(got.stdout, missing)
		first, last, _ := strings.Cut(rest, "\n")
		got.stdout = first + "\n" + missing + last
	}
	vc46Want(t, "strata admin check --contents with a chunk deleted too",
		vc46CutError(t, "strata admin check --contents with a chunk deleted too", got), 3, []string{line, missing}, want, text)
}

// TestVerifyCommandWhenStdoutFails pins the last row of ADR 0046 section 5's
// table on verify: status 3 if damage was found, and 1 if not.
func TestVerifyCommandWhenStdoutFails(t *testing.T) {
	healthy, _ := vc46Bucket(t, vc46Base())
	damaged, _ := vc46Bucket(t, vc46Base())
	cmd46Delete(t, damaged, vc46A.key())
	for _, tc := range []struct {
		name string
		dir  string
		want int
	}{
		{"healthy", healthy, 1},
		{"a chunk deleted", damaged, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			if got := runMain([]string{"admin", "check", "--bucket", tc.dir}, cmd46NoWriter{}, &stderr); got != tc.want {
				t.Errorf("strata admin check with a stdout that cannot be written = %d, want %d (ADR 0046 sections 5 and 7). Its "+
					"stderr:\n%s", got, tc.want, stderr.String())
			}
		})
	}
}

// TestVerifyCommandPrintsAFileNameAsASCII pins ADR 0046 sections 5 and 8: a
// file name with an escape sequence and a newline prints as one ASCII line.
func TestVerifyCommandPrintsAFileNameAsASCII(t *testing.T) {
	name := "x" + string(rune(0x1b)) + "[31m" + string(rune('\n')) + string(rune(0xe4))
	ns := vc46Base()
	ns["4"] = vc46Dir(4, map[string]int{name: 5})
	dir, _ := vc46Bucket(t, ns)
	cmd46Delete(t, dir, vc46C.key())
	got := vc46Run(t, dir)
	vc46Want(t, "strata admin check", got, 3, []string{"missing epoch=7 chunk=" + vc46C.hash + " size=4096 file=" +
		strconv.QuoteToASCII("/d/"+name) + " offset=0 places=1\n"},
		vc46Verdict{result: "damaged", snapshots: 1, chunks: 3, missing: 1}, "")
	cmd46WantASCII(t, "strata admin check stdout", got.stdout)
	cmd46WantASCII(t, "strata admin check stderr", got.stderr)
}

// TestOnlyCheckHasItsFlags pins ADR 0046 section 1: --all and --contents are
// flags of check alone.
func TestOnlyCheckHasItsFlags(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	for _, name := range []string{"info", "test-store"} {
		for _, flag := range []string{"--all", "--contents"} {
			for _, args := range [][]string{{"admin", name, flag}, {"admin", name, "--bucket", missing, flag}} {
				cmd46WantRefusal(t, name, args, flags49Run(t, args...), fmt.Sprintf("unknown flag %q", flag))
				flags49WantAbsent(t, args, missing)
			}
		}
	}
}
