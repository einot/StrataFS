package mounttest

// The model accepts the right results and refuses false ones, by the right
// rule, and it skips what is not possible. These tests need no mount.
//
// Spec: ADR 0075 §6 (the rules, the table of errors, what is left out)

import (
	"strings"
	"testing"

	"stratafs.test/mounttest/harness"
)

func doCreate(path string, slot int) harness.Op {
	return harness.Op{Kind: harness.OpCreate, Path: path, Slot: slot, Mode: 0o644}
}

func doMkdir(path string) harness.Op {
	return harness.Op{Kind: harness.OpMkdir, Path: path, Mode: 0o755}
}

func doSymlink(path, target string) harness.Op {
	return harness.Op{Kind: harness.OpSymlink, Path: path, To: target}
}

func doRename(from, to string) harness.Op {
	return harness.Op{Kind: harness.OpRename, Path: from, To: to}
}

func doWrite(slot int, off, length int64, fill uint64) harness.Op {
	return harness.Op{Kind: harness.OpWrite, Slot: slot, Off: off, Len: length, Fill: fill}
}

func doRead(slot int, off, length int64) harness.Op {
	return harness.Op{Kind: harness.OpRead, Slot: slot, Off: off, Len: length}
}

// doPath is a call that needs only a path.
func doPath(kind harness.OpKind, path string) harness.Op {
	return harness.Op{Kind: kind, Path: path}
}

func doChmod(path string, mode uint32) harness.Op {
	return harness.Op{Kind: harness.OpChmod, Path: path, Mode: mode}
}

func doTruncate(path string, size int64) harness.Op {
	return harness.Op{Kind: harness.OpTruncate, Path: path, Len: size}
}

func doFtruncate(slot int, size int64) harness.Op {
	return harness.Op{Kind: harness.OpFtruncate, Slot: slot, Len: size}
}

func doClose(slot int) harness.Op {
	return harness.Op{Kind: harness.OpClose, Slot: slot}
}

// touch makes an empty file that is closed.
func touch(path string) []harness.Op {
	return []harness.Op{doCreate(path, 7), doClose(7)}
}

// store makes a closed file with bytes of fill.
func store(path string, length int64, fill uint64) []harness.Op {
	return []harness.Op{doCreate(path, 7), doWrite(7, 0, length, fill), doClose(7)}
}

func ops(list ...harness.Op) []harness.Op { return list }

func filled(fill uint64, off, length int64) []byte {
	p := make([]byte, length)
	harness.Fill(fill, off, p)
	return p
}

func dataOf(parts ...[]byte) harness.Result {
	data := concat(parts...)
	return harness.Result{N: int64(len(data)), Data: data}
}

func withByte(data []byte, at int, b byte) []byte {
	data = concat(data)
	data[at] = b
	return data
}

func errno(name string) harness.Result { return harness.Result{Errno: name} }

func entries(pairs ...string) harness.Result {
	var res harness.Result
	for i := 0; i < len(pairs); i += 2 {
		res.Entries = append(res.Entries, harness.Entry{Name: pairs[i], Type: pairs[i+1]})
	}
	return res
}

func fileOf(mode uint32, size int64) harness.Result {
	return harness.Result{Type: typeFile, Mode: mode, Size: size}
}

// played gives a model on which the steps have run with their right results.
// A step "restart" or "remount" only tells the model of it.
func played(t *testing.T, steps []harness.Op) *model {
	t.Helper()
	m := newModel()
	for _, op := range steps {
		switch op.Kind {
		case harness.OpRestart:
			m.after("M7")
			continue
		case harness.OpRemount:
			m.after("M8")
			continue
		}
		want, ok := m.expect(op)
		if !ok {
			t.Fatalf("the test needs a step that the model skips: %s", show(op))
		}
		if f := m.take(op, want, want); f != nil {
			t.Fatalf("the model refuses its own result: %s", f.Text)
		}
	}
	return m
}

type falseResult struct {
	why  string
	res  harness.Result
	rule string
}

type judgement struct {
	name   string
	before []harness.Op
	op     harness.Op
	right  harness.Result
	wrong  []falseResult
}

func (j judgement) check(t *testing.T) {
	t.Helper()
	m := played(t, j.before)
	want, ok := m.expect(j.op)
	if !ok {
		t.Fatalf("the model skips %s", show(j.op))
	}
	if f := m.take(j.op, want, j.right); f != nil {
		t.Errorf("the right result is refused: %s: %s", f.Rule, f.Text)
	}
	for _, w := range j.wrong {
		m := played(t, j.before)
		want, _ := m.expect(j.op)
		f := m.take(j.op, want, w.res)
		if f == nil {
			t.Errorf("%s: the false result is accepted", w.why)
			continue
		}
		if f.Class != harness.ClassWrong || f.Rule != w.rule {
			t.Errorf("%s: got %s by %s, want %s by %s: %s", w.why, f.Class, f.Rule, harness.ClassWrong, w.rule, f.Text)
		}
	}
}

func TestTheModelRefusesFalseResults(t *testing.T) {
	const (
		lstat   = harness.OpLstat
		readAll = harness.OpReadAll
		list    = harness.OpList
	)
	name255, name256 := strings.Repeat("n", 255), strings.Repeat("n", 256)
	restart, remount := harness.Op{Kind: harness.OpRestart}, harness.Op{Kind: harness.OpRemount}

	cases := []judgement{
		// M1: each call gives what a local filesystem gives.
		{"a mode", concat(touch("f"), ops(doChmod("f", 0o640))), doPath(lstat, "f"), fileOf(0o640, 0), []falseResult{
			{"the old mode", fileOf(0o644, 0), "M1"},
			{"another type", harness.Result{Type: typeDir, Mode: 0o640}, "M1"},
		}},
		{"a mode with every other bit", ops(doCreate("f", 0), doChmod("f", 0o777)), doPath(lstat, "f"), fileOf(0o777, 0), []falseResult{
			{"a mode that lost a bit", fileOf(0o775, 0), "M1"},
		}},
		{"a write", ops(doCreate("f", 0)), doWrite(0, 0, 10, 1), harness.Result{N: 10}, []falseResult{
			{"an error", errno("EIO"), "M1"},
			{"a short write", harness.Result{N: 9}, "M2"},
		}},
		{"a target", ops(doSymlink("l", "a/b")), doPath(harness.OpReadlink, "l"), harness.Result{Target: "a/b"}, []falseResult{
			{"another target", harness.Result{Target: "a"}, "M1"},
		}},
		{"a symbolic link", ops(doSymlink("l", "a/b")), doPath(lstat, "l"), harness.Result{Type: typeLink, Mode: 0o777, Size: 3}, []falseResult{
			{"a file", harness.Result{Type: typeFile}, "M1"},
		}},
		{"a directory", ops(doMkdir("d")), doPath(lstat, "d"), harness.Result{Type: typeDir, Mode: 0o755, Size: 4096}, []falseResult{
			{"another mode", harness.Result{Type: typeDir, Mode: 0o700}, "M1"},
		}},

		// M2: a read gives the bytes of the last write.
		{"a write over a write", ops(doCreate("f", 0), doWrite(0, 0, 10, 1), doWrite(0, 4, 3, 2)), doRead(0, 0, 10),
			dataOf(filled(1, 0, 4), filled(2, 4, 3), filled(1, 7, 3)), []falseResult{
				{"the old bytes", dataOf(filled(1, 0, 10)), "M2"},
				{"two old bytes", dataOf(filled(1, 0, 6), filled(2, 6, 1), filled(1, 7, 3)), "M2"},
				{"one byte too few", dataOf(filled(1, 0, 4), filled(2, 4, 3), filled(1, 7, 2)), "M2"},
				{"one byte too many", dataOf(filled(1, 0, 4), filled(2, 4, 3), filled(1, 7, 4)), "M2"},
				{"nothing", harness.Result{}, "M2"},
			}},
		{"an append", concat(store("f", 5, 1), ops(harness.Op{Kind: harness.OpAppend, Path: "f", Len: 6, Fill: 2})), doPath(readAll, "f"),
			dataOf(filled(1, 0, 5), filled(2, 0, 6)), []falseResult{
				{"bytes that count from the start of the file", dataOf(filled(1, 0, 5), filled(2, 5, 6)), "M2"},
				{"no append", dataOf(filled(1, 0, 5)), "M2"},
			}},
		{"a cut and a longer size", ops(doCreate("f", 0), doWrite(0, 0, 100, 1), doFtruncate(0, 40), doFtruncate(0, 100)), doRead(0, 0, 200),
			dataOf(filled(1, 0, 40), make([]byte, 60)), []falseResult{
				{"the old bytes", dataOf(filled(1, 0, 100)), "M2"},
				{"one old byte", dataOf(filled(1, 0, 41), make([]byte, 59)), "M2"},
				{"the short size", dataOf(filled(1, 0, 40)), "M2"},
			}},
		{"a cut", concat(store("f", 100, 1), ops(doTruncate("f", 40))), doPath(lstat, "f"), fileOf(0o644, 40), []falseResult{
			{"the old size", fileOf(0o644, 100), "M2"},
		}},
		{"a gap", ops(doCreate("f", 0), doWrite(0, 5000, 10, 1)), doPath(readAll, "f"),
			dataOf(make([]byte, 5000), filled(1, 5000, 10)), []falseResult{
				{"one byte wrong in the gap", dataOf(withByte(make([]byte, 5000), 4096, 7), filled(1, 5000, 10)), "M2"},
				{"no gap", dataOf(filled(1, 5000, 10)), "M2"},
			}},
		{"a read behind the end", ops(doCreate("f", 0), doWrite(0, 0, 10, 1)), doRead(0, 10, 5), harness.Result{}, []falseResult{
			{"a byte", dataOf(make([]byte, 1)), "M2"},
		}},
		{"open with O_TRUNC", concat(store("f", 10, 1), ops(harness.Op{Kind: harness.OpOpenTrunc, Path: "f", Mode: 0o600})), doPath(lstat, "f"),
			fileOf(0o644, 0), []falseResult{
				{"the old size", fileOf(0o644, 10), "M2"},
			}},

		// M3: a failed call changes nothing. No earlier look at the object is needed.
		{"after a failed call, without an earlier look", concat(store("f", 10, 1), ops(doCreate("f", 0))), doPath(lstat, "f"), fileOf(0o644, 10), []falseResult{
			{"the file was cut", fileOf(0o644, 0), "M3"},
			{"the file is gone", errno("ENOENT"), "M3"},
		}},
		{"below a directory after rmdir failed", concat(ops(doMkdir("d")), store("d/f", 10, 1), ops(doPath(harness.OpRmdir, "d"))), doPath(lstat, "d/f"), fileOf(0o644, 10), []falseResult{
			{"the file is gone", errno("ENOENT"), "M3"},
		}},
		{"below a directory after rename onto it failed", concat(ops(doMkdir("d"), doMkdir("e")), store("d/f", 10, 1), ops(doRename("e", "d"))), doPath(lstat, "d/f"), fileOf(0o644, 10), []falseResult{
			{"the file is gone", errno("ENOENT"), "M3"},
		}},
		{"a change after a failed call", concat(ops(doMkdir("d")), store("d/f", 10, 1), ops(doPath(harness.OpRmdir, "d"), doTruncate("d/f", 4))), doPath(lstat, "d/f"), fileOf(0o644, 4), []falseResult{
			{"the old size", fileOf(0o644, 10), "M2"},
			{"the file is gone", errno("ENOENT"), "M4"},
		}},
		{"after rmdir failed", ops(doMkdir("d"), doMkdir("d/e"), doPath(lstat, "d"), doPath(harness.OpRmdir, "d")), doPath(lstat, "d"),
			harness.Result{Type: typeDir, Mode: 0o755}, []falseResult{
				{"the directory is gone", errno("ENOENT"), "M3"},
			}},
		{"after a file could not be made", concat(store("f", 10, 1), ops(doPath(lstat, "f"), doCreate("f", 0))), doPath(lstat, "f"), fileOf(0o644, 10), []falseResult{
			{"the file was cut", fileOf(0o644, 0), "M3"},
		}},
		{"after rename failed", concat(store("f", 10, 1), ops(doMkdir("d"), doPath(readAll, "f"), doRename("f", "d"))), doPath(readAll, "f"),
			dataOf(filled(1, 0, 10)), []falseResult{
				{"the file is gone", errno("ENOENT"), "M3"},
				{"other bytes", dataOf(filled(2, 0, 10)), "M3"},
			}},

		// M4: a new name is there at once, an old one is gone.
		{"the old name after rename", concat(touch("a"), ops(doRename("a", "b"))), doPath(lstat, "a"), errno("ENOENT"), []falseResult{
			{"it stayed", fileOf(0o644, 0), "M4"},
		}},
		{"a new name", touch("a"), doPath(lstat, "a"), fileOf(0o644, 0), []falseResult{
			{"it is not there", errno("ENOENT"), "M4"},
		}},
		{"a removed name", concat(touch("a"), ops(doPath(harness.OpUnlink, "a"))), doPath(harness.OpOpen, "a"), errno("ENOENT"), []falseResult{
			{"it is still there", harness.Result{}, "M4"},
		}},
		{"a listing", concat(touch("a"), ops(doMkdir("c"), doSymlink("d", "x"), doRename("a", "b"))), doPath(list, ""),
			entries("b", typeFile, "c", typeDir, "d", typeLink), []falseResult{
				{"the old name stayed", entries("a", typeFile, "b", typeFile, "c", typeDir, "d", typeLink), "M4"},
				{"a name twice", entries("b", typeFile, "b", typeFile, "c", typeDir, "d", typeLink), "M4"},
				{"a name is missing", entries("b", typeFile, "d", typeLink), "M4"},
				{"another type", entries("b", typeFile, "c", typeFile, "d", typeLink), "M4"},
				{"nothing", harness.Result{}, "M4"},
			}},

		// M5: rename replaces its target in one step.
		{"the bytes after rename", concat(store("a", 10, 1), store("b", 20, 2), ops(doRename("a", "b"))), doPath(readAll, "b"),
			dataOf(filled(1, 0, 10)), []falseResult{
				{"the bytes of the old target", dataOf(filled(2, 0, 20)), "M5"},
				{"no name at all", errno("ENOENT"), "M5"},
			}},
		{"rename", concat(touch("a"), touch("b")), doRename("a", "b"), harness.Result{}, []falseResult{
			{"an error", errno("EEXIST"), "M5"},
		}},
		{"rename onto an empty directory", ops(doMkdir("a"), doMkdir("a/x"), doMkdir("b")), doRename("a", "b"), harness.Result{}, []falseResult{
			{"an error", errno("ENOTEMPTY"), "M5"},
		}},

		// M6: a name has at most 255 bytes.
		{"a name of 255 bytes", nil, doMkdir(name255), harness.Result{}, []falseResult{
			{"it is refused", errno("ENAMETOOLONG"), "M6"},
		}},
		{"a name of 256 bytes", nil, doMkdir(name256), errno("ENAMETOOLONG"), []falseResult{
			{"it is accepted", harness.Result{}, "M6"},
			{"another error", errno("EINVAL"), "M6"},
		}},

		// M7 and M8: what no call has named since is as it was.
		{"after a restart", concat(store("f", 10, 1), ops(restart)), doPath(lstat, "f"), fileOf(0o644, 10), []falseResult{
			{"the size is lost", fileOf(0o644, 0), "M7"},
			{"the file is lost", errno("ENOENT"), "M7"},
		}},
		{"an open file after a restart", ops(doCreate("f", 0), doWrite(0, 0, 10, 1), restart), doRead(0, 0, 10), dataOf(filled(1, 0, 10)), []falseResult{
			{"the file is stale", errno("ESTALE"), "M7"},
		}},
		{"a cut after a restart", concat(store("f", 10, 1), ops(restart, doTruncate("f", 4))), doPath(lstat, "f"), fileOf(0o644, 4), []falseResult{
			{"the old size", fileOf(0o644, 10), "M2"},
		}},
		{"a change of the directory above after a restart", concat(ops(doMkdir("d")), store("d/f", 10, 1), ops(restart, doChmod("d", 0o700))), doPath(lstat, "d/f"), fileOf(0o644, 10), []falseResult{
			{"another size", fileOf(0o644, 0), "M2"},
			{"the file is lost", errno("ENOENT"), "M4"},
		}},
		{"a failed call and then a restart", concat(store("f", 10, 1), ops(doCreate("f", 0), restart)), doPath(lstat, "f"), fileOf(0o644, 10), []falseResult{
			{"the size is lost", fileOf(0o644, 0), "M7"},
		}},
		{"a restart and then a failed call", concat(store("f", 10, 1), ops(restart, doCreate("f", 0))), doPath(lstat, "f"), fileOf(0o644, 10), []falseResult{
			{"the size is lost", fileOf(0o644, 0), "M3"},
		}},
		{"a rename onto an object and then a restart", concat(store("a", 10, 1), store("b", 20, 2), ops(doRename("a", "b"), restart)), doPath(readAll, "b"),
			dataOf(filled(1, 0, 10)), []falseResult{
				{"the bytes of the old target", dataOf(filled(2, 0, 20)), "M7"},
			}},
		{"a restart and then a rename onto the same name", concat(store("f", 10, 1), ops(restart, doRename("f", "f"))), doPath(lstat, "f"), fileOf(0o644, 10), []falseResult{
			{"the size is lost", fileOf(0o644, 0), "M7"},
		}},
		{"after a new mount", concat(store("f", 10, 1), ops(remount)), doPath(readAll, "f"), dataOf(filled(1, 0, 10)), []falseResult{
			{"other bytes", dataOf(make([]byte, 10)), "M8"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, c.check)
	}
}

func TestTheModelKnowsTheTableOfErrors(t *testing.T) {
	name256 := strings.Repeat("n", 256)
	// d holds f, e is empty, f is a file, l is a symbolic link.
	before := concat(ops(doMkdir("d"), doMkdir("e"), doSymlink("l", "x")), touch("d/f"), touch("f"))
	openTrunc := harness.Op{Kind: harness.OpOpenTrunc, Mode: 0o600}
	openTruncAt := func(path string) harness.Op {
		op := openTrunc
		op.Path = path
		return op
	}
	appendTo := func(path string) harness.Op { return harness.Op{Kind: harness.OpAppend, Path: path, Len: 1} }

	cases := []struct {
		row   string
		op    harness.Op
		errno string
		// other is a false error. The rules are those for a false success and for it.
		other     string
		ifSuccess string
		ifOther   string
	}{
		{rowExists, doCreate("f", 0), "EEXIST", "EISDIR", "M4", "M1"},
		{rowExists, doCreate("l", 0), "EEXIST", "ENOENT", "M4", "M1"},
		{rowExists, doMkdir("f"), "EEXIST", "ENOTDIR", "M4", "M1"},
		{rowExists, doMkdir("d"), "EEXIST", "ENOTEMPTY", "M4", "M1"},
		{rowExists, doSymlink("d", "x"), "EEXIST", "EISDIR", "M4", "M1"},
		{rowMissing, doPath(harness.OpOpen, "x"), "ENOENT", "EIO", "M4", "M1"},
		{rowMissing, doPath(harness.OpLstat, "x/y"), "ENOENT", "ENOTDIR", "M4", "M1"},
		{rowMissing, doMkdir("x/y"), "ENOENT", "ENOTDIR", "M4", "M1"},
		{rowMissing, openTruncAt("x/y"), "ENOENT", "EIO", "M4", "M1"},
		{rowMissing, doRename("x", "y"), "ENOENT", "EIO", "M5", "M5"},
		{rowMissing, doRename("f", "x/y"), "ENOENT", "EIO", "M5", "M5"},
		{rowThroughFile, doPath(harness.OpLstat, "f/x"), "ENOTDIR", "ENOENT", "M1", "M1"},
		{rowThroughFile, doCreate("f/x", 0), "ENOTDIR", "ENOENT", "M1", "M1"},
		{rowThroughFile, doRename("e", "f/x"), "ENOTDIR", "ENOENT", "M5", "M5"},
		{rowLongName, doCreate(name256, 0), "ENAMETOOLONG", "ENOENT", "M6", "M6"},
		{rowLongName, openTruncAt("d/" + name256), "ENAMETOOLONG", "EINVAL", "M6", "M6"},
		{rowLongName, doMkdir("d/" + name256), "ENAMETOOLONG", "ENOENT", "M6", "M6"},
		{rowLongName, doSymlink(name256, "x"), "ENAMETOOLONG", "EINVAL", "M6", "M6"},
		{rowLongName, doRename("f", name256), "ENAMETOOLONG", "EINVAL", "M6", "M6"},
		{rowIsDir, doPath(harness.OpOpen, "d"), "EISDIR", "EACCES", "M1", "M1"},
		{rowIsDir, appendTo("d"), "EISDIR", "EACCES", "M1", "M1"},
		{rowIsDir, doTruncate("d", 0), "EISDIR", "EINVAL", "M1", "M1"},
		{rowIsDir, doPath(harness.OpUnlink, "e"), "EISDIR", "EPERM", "M1", "M1"},
		{rowNotDir, doPath(harness.OpRmdir, "f"), "ENOTDIR", "EINVAL", "M1", "M1"},
		{rowNotDir, doPath(harness.OpRmdir, "l"), "ENOTDIR", "EINVAL", "M1", "M1"},
		{rowNotDir, doPath(harness.OpList, "f"), "ENOTDIR", "EINVAL", "M1", "M1"},
		{rowNotEmpty, doPath(harness.OpRmdir, "d"), "ENOTEMPTY", "EEXIST", "M1", "M1"},
		{rowNoLink, doPath(harness.OpReadlink, "f"), "EINVAL", "ENOENT", "M1", "M1"},
		{rowNoLink, doPath(harness.OpReadlink, "d"), "EINVAL", "EISDIR", "M1", "M1"},
		{rowFileOntoDir, doRename("f", "e"), "EISDIR", "EEXIST", "M5", "M5"},
		{rowFileOntoDir, doRename("f", "d"), "EISDIR", "ENOTEMPTY", "M5", "M5"},
		{rowDirOntoFile, doRename("e", "f"), "ENOTDIR", "EEXIST", "M5", "M5"},
		{rowDirOntoFull, doRename("e", "d"), "ENOTEMPTY", "EEXIST", "M5", "M5"},
		{rowDirIntoItself, doRename("e", "e/x"), "EINVAL", "ENOENT", "M5", "M5"},
		{rowSameName, doRename("f", "f"), "", "EEXIST", "", "M5"},
		{rowSameName, doRename("d", "d"), "", "ENOTEMPTY", "", "M5"},
	}
	rows := map[string]bool{}
	for _, c := range cases {
		rows[c.row] = true
		t.Run(string(c.op.Kind)+" "+c.row, func(t *testing.T) {
			m := played(t, before)
			if got := rowOf(m, c.op); got != c.row {
				t.Errorf("%s belongs to the row %q, want %q", show(c.op), got, c.row)
			}
			j := judgement{before: before, op: c.op, right: errno(c.errno)}
			j.wrong = []falseResult{{"another error", errno(c.other), c.ifOther}}
			if c.errno != "" {
				j.wrong = append(j.wrong, falseResult{"a success", harness.Result{}, c.ifSuccess})
			}
			j.check(t)

			was := m.fingerprint()
			want, _ := m.expect(c.op)
			if f := m.take(c.op, want, errno(c.errno)); f != nil {
				t.Fatal(f.Text)
			}
			if is := m.fingerprint(); is != was {
				t.Errorf("the call changed the model:\n%s\nbefore:\n%s", is, was)
			}
		})
	}
	for _, row := range errorRows {
		if !rows[row] {
			t.Errorf("no case for the row %q", row)
		}
	}
}

func TestWhatIsNotPossibleIsSkipped(t *testing.T) {
	name256 := strings.Repeat("n", 256)
	// d holds f and the empty directory e, open is a file in slot 0, l and dl are
	// symbolic links, the second one to a directory.
	before := concat(ops(doMkdir("d"), doMkdir("d/e"), doSymlink("l", "f"), doSymlink("dl", "d")), touch("d/f"), touch("f"), ops(doCreate("open", 0)))
	at := func(kind harness.OpKind, path string, slot int, mode uint32) harness.Op {
		return harness.Op{Kind: kind, Path: path, Slot: slot, Mode: mode}
	}
	const (
		create    = harness.OpCreate
		open      = harness.OpOpen
		openTrunc = harness.OpOpenTrunc
		lstat     = harness.OpLstat
	)
	appended := func(path string, length int64) harness.Op {
		return harness.Op{Kind: harness.OpAppend, Path: path, Len: length}
	}
	cases := []struct {
		why string
		ops []harness.Op
	}{
		{"the slot is empty", ops(doRead(3, 0, 1), doWrite(3, 0, 1, 1), doClose(3), doFtruncate(3, 0), harness.Op{Kind: harness.OpFsync, Slot: 3})},
		{"the slot is taken", ops(doCreate("new", 0), at(open, "f", 0, 0), at(openTrunc, "f", 0, 0o600))},
		{"there is no such slot", ops(doCreate("new", harness.Slots), at(open, "f", -1, 0), doRead(harness.Slots, 0, 1), doRead(-1, 0, 1))},
		{"it removes an open file", ops(doPath(harness.OpUnlink, "open"))},
		{"it renames onto an open file", ops(doRename("f", "open"), doRename("l", "open"))},
		{"two errors fit", ops(doRename("x", name256), doRename("d/f", "d"), doRename("d/e", "d"), doMkdir("x/"+name256), doMkdir("f/"+name256),
			doRename("d", "d/f"), doRename("d", "d/"+name256), doPath(lstat, name256), doPath(lstat, name256+"/x"))},
		{"a part of the path is a symbolic link", ops(doPath(lstat, "dl/f"), doMkdir("dl/new"), doRename("f", "dl/new"), doRename("dl/f", "new"))},
		{"the object is a symbolic link", ops(at(open, "l", 1, 0), at(openTrunc, "l", 1, 0o600), doTruncate("l", 0), doChmod("l", 0o600),
			doPath(harness.OpList, "dl"), doPath(harness.OpReadAll, "l"), appended("l", 1))},
		{"the mode has a bit above 0777", ops(at(create, "new", 1, 0o4600), at(openTrunc, "new", 1, 0o2600), harness.Op{Kind: harness.OpMkdir, Path: "new", Mode: 0o1700},
			doChmod("f", 0o4755), doChmod("d", 0o2755))},
		{"the mode lacks a bit of the owner", ops(at(create, "new", 1, 0o400), at(openTrunc, "new", 1, 0o277), harness.Op{Kind: harness.OpMkdir, Path: "new", Mode: 0o677},
			doChmod("f", 0o477), doChmod("d", 0o677))},
		{"the path is the root", ops(doPath(lstat, ""), doChmod("", 0o755), doMkdir(""), doPath(harness.OpRmdir, ""), doRename("", "new"), doRename("d", ""),
			doPath(harness.OpReadAll, ""), doPath(harness.OpUnlink, ""))},
		{"open with O_TRUNC of a directory", ops(at(openTrunc, "d", 1, 0o600))},
		{"a directory is read as a file", ops(doPath(harness.OpReadAll, "d"))},
		{"nothing is written", ops(doWrite(0, 0, 0, 1), appended("f", 0))},
		{"a part of the path has no meaning", ops(doPath(lstat, "d/./f"), doPath(lstat, "d/../f"), doPath(lstat, "d//f"), doPath(lstat, "/f"), doPath(lstat, "d/"),
			doMkdir("."), doRename("f", "d/.."), doRename("./f", "new"))},
		{"a name is not UTF-8", ops(doMkdir("a\xff"), doPath(lstat, "a\xff"), doRename("f", "a\xff"))},
		{"the target is refused", ops(doSymlink("new", ""), doSymlink("new", "a\xff"), doSymlink("new", name256))},
		// The bounds of §7 are bounds of every history, also of one from a file.
		{"it is out of bounds", ops(doWrite(0, 1<<20, 1, 1), doWrite(0, -1, 1, 1), doTruncate("f", 1<<20+1), doTruncate("f", -1), doRead(0, 0, -1), appended("f", 1<<20+1))},
		{"it is no call", ops(harness.Op{Kind: harness.OpRestart}, harness.Op{Kind: harness.OpRemount}, harness.Op{Kind: "mknod", Path: "new"}, harness.Op{})},
	}
	for _, c := range cases {
		t.Run(c.why, func(t *testing.T) {
			m := played(t, before)
			was := m.fingerprint()
			for _, op := range c.ops {
				if want, ok := m.expect(op); ok {
					t.Errorf("%s is possible, with %s", show(op), errnoText(want.Errno))
				}
				if m.fingerprint() != was {
					t.Fatalf("%s changed the model", show(op))
				}
			}
		})
	}
}

// What is next to the cases above is possible. So a model that skips too much
// is found too.
func TestWhatIsPossibleIsNotSkipped(t *testing.T) {
	before := concat(ops(doMkdir("d"), doMkdir("d/e"), doSymlink("l", "f")), touch("f"), ops(doCreate("open", 0)))
	possible := ops(
		doRename("open", "moved"),
		doRename("l", "f"),
		doPath(harness.OpUnlink, "l"),
		doPath(harness.OpReadlink, "l"),
		doPath(harness.OpList, ""),
		doChmod("f", 0o600),
		doChmod("d", 0o700),
		doCreate("new", harness.Slots-1),
		doWrite(0, 1<<20-1, 1, 1),
		doTruncate("f", 1<<20),
		doRead(0, 0, 0),
		doSymlink("new", strings.Repeat("t", 255)),
		doRename("d", "d/e"),
	)
	for _, op := range possible {
		m := played(t, before)
		if _, ok := m.expect(op); !ok {
			t.Errorf("the model skips %s", show(op))
		}
	}
}
