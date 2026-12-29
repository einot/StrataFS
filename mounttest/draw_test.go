package mounttest

// The draw: a seed gives a history. It looks at the model, so it knows which
// calls succeed, which fail, and which are not possible.
//
// Spec: ADR 0075 §7 (the bounds, the offsets, the share of errors), §12 (the
// restart after step 200 and the new mount at the end), §6 (what is covered)

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"stratafs.test/mounttest/harness"
)

const (
	historySteps = 400
	restartStep  = 200
	maxObjects   = 64
	maxLevels    = 4
)

// The rows of the table of errors in ADR 0075 §6. The last one is no error.
const (
	rowExists        = "make: the name exists"
	rowMissing       = "any: missing"
	rowThroughFile   = "any: a part of the path is a file"
	rowLongName      = "make: a name of 256 bytes"
	rowIsDir         = "open, truncate, unlink: a directory"
	rowNotDir        = "rmdir, list: a file"
	rowNotEmpty      = "rmdir: not empty"
	rowNoLink        = "readlink: no symbolic link"
	rowFileOntoDir   = "rename: a file onto a directory"
	rowDirOntoFile   = "rename: a directory onto a file"
	rowDirOntoFull   = "rename: a directory onto one that is not empty"
	rowDirIntoItself = "rename: a directory into itself"
	rowSameName      = "rename: onto the same name"
)

var errorRows = []string{
	rowExists, rowMissing, rowThroughFile, rowLongName, rowIsDir, rowNotDir, rowNotEmpty, rowNoLink,
	rowFileOntoDir, rowDirOntoFile, rowDirOntoFull, rowDirIntoItself, rowSameName,
}

// rowOf gives the row of the table of errors that a call belongs to, or "".
func rowOf(m *model, op harness.Op) string {
	want, ok := m.expect(op)
	if !ok {
		return ""
	}
	isRename := op.Kind == harness.OpRename
	switch want.Errno {
	case "":
		if isRename && op.Path == op.To {
			return rowSameName
		}
	case "EEXIST":
		return rowExists
	case "ENOENT":
		return rowMissing
	case "ENAMETOOLONG":
		return rowLongName
	case "EISDIR":
		if isRename {
			return rowFileOntoDir
		}
		return rowIsDir
	case "ENOTDIR":
		if isRename && m.at(op.Path) != nil && m.at(op.To) != nil {
			return rowDirOntoFile
		}
		if !isRename && m.at(op.Path) != nil {
			return rowNotDir
		}
		return rowThroughFile
	case "ENOTEMPTY":
		if isRename {
			return rowDirOntoFull
		}
		return rowNotEmpty
	case "EINVAL":
		if isRename {
			return rowDirIntoItself
		}
		return rowNoLink
	}
	return ""
}

type weight struct {
	kind   harness.OpKind
	weight int
}

// weights has every call of §6.
var weights = []weight{
	{harness.OpCreate, 9},
	{harness.OpOpen, 6},
	{harness.OpOpenTrunc, 4},
	{harness.OpClose, 14},
	{harness.OpWrite, 17},
	{harness.OpRead, 10},
	{harness.OpAppend, 5},
	{harness.OpFsync, 4},
	{harness.OpFtruncate, 5},
	{harness.OpTruncate, 5},
	{harness.OpMkdir, 7},
	{harness.OpRmdir, 2},
	{harness.OpUnlink, 5},
	{harness.OpRename, 7},
	{harness.OpSymlink, 3},
	{harness.OpReadlink, 3},
	{harness.OpChmod, 3},
	{harness.OpLstat, 8},
	{harness.OpList, 5},
	{harness.OpReadAll, 8},
}

// namePool never has "gone", which stands for a name that is missing.
var namePool = []string{
	"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "a b", ".hidden", "ö", "a.txt",
	strings.Repeat("n", maxName),
}

type drawer struct {
	pcg   *rand.PCG
	m     *model
	step  int
	kinds map[harness.OpKind]int
	rows  map[string]int

	// What there is now, as paths. dirs has the root, which is "".
	objects []object
	dirs    []string
	files   []string
	links   []string
}

// draw gives the history of a seed. It uses only PCG.Uint64, so a new version
// of Go draws the same.
func draw(seed uint64) []harness.Op {
	d := &drawer{
		pcg:   rand.NewPCG(seed, 0x5374726174614653),
		m:     newModel(),
		kinds: map[harness.OpKind]int{},
		rows:  map[string]int{},
	}
	ops := make([]harness.Op, 0, historySteps)
	for i := range historySteps {
		switch i {
		case restartStep:
			ops = append(ops, harness.Op{Kind: harness.OpRestart})
			continue
		case historySteps - 1:
			ops = append(ops, harness.Op{Kind: harness.OpRemount})
			continue
		}
		d.step = i
		op := d.next()
		if want, _ := d.m.expect(op); want.Errno == "" {
			d.m.apply(op)
		}
		ops = append(ops, op)
	}
	return ops
}

// n gives a number from 0 to n-1.
func (d *drawer) n(n int) int {
	return int(d.pcg.Uint64() % uint64(n))
}

func (d *drawer) pick(list []string) (string, bool) {
	if len(list) == 0 {
		return "", false
	}
	return list[d.n(len(list))], true
}

func (d *drawer) look() {
	d.objects = d.m.all()
	d.dirs, d.files, d.links = []string{""}, nil, nil
	for _, o := range d.objects {
		switch o.node.kind {
		case typeDir:
			d.dirs = append(d.dirs, o.path)
		case typeFile:
			d.files = append(d.files, o.path)
		default:
			d.links = append(d.links, o.path)
		}
	}
}

// next draws one call. About one in six is a row of the table of errors, and
// the rows and the calls that were drawn least come first at fixed places, so
// that every seed has nearly all of them.
func (d *drawer) next() harness.Op {
	const tries = 20
	d.look()
	if d.n(6) == 0 {
		for _, row := range leastFirst(errorRows, d.rows) {
			for range tries {
				if op, ok := d.drawRow(row); ok && d.isWithinBounds(op) && rowOf(d.m, op) == row {
					d.rows[row]++
					return op
				}
			}
		}
	}
	if d.step%10 == 7 {
		var all []harness.OpKind
		for _, w := range weights {
			all = append(all, w.kind)
		}
		for _, kind := range leastFirst(all, d.kinds) {
			for range tries {
				if op, ok := d.drawCall(kind); ok && d.isSuccess(op) {
					d.kinds[kind]++
					return op
				}
			}
		}
	}
	for range 1000 {
		kind := d.anyKind()
		if op, ok := d.drawCall(kind); ok && d.isSuccess(op) {
			d.kinds[kind]++
			return op
		}
	}
	return harness.Op{Kind: harness.OpList}
}

func leastFirst[T comparable](list []T, counts map[T]int) []T {
	list = slices.Clone(list)
	slices.SortStableFunc(list, func(a, b T) int { return counts[a] - counts[b] })
	return list
}

func (d *drawer) anyKind() harness.OpKind {
	sum := 0
	for _, w := range weights {
		sum += w.weight
	}
	at := d.n(sum)
	for _, w := range weights {
		if at < w.weight {
			return w.kind
		}
		at -= w.weight
	}
	return harness.OpList
}

func (d *drawer) isSuccess(op harness.Op) bool {
	want, ok := d.m.expect(op)
	return ok && want.Errno == "" && d.isWithinBounds(op) && !(op.Kind == harness.OpRename && op.Path == op.To)
}

// isWithinBounds judges a call by the model and by the bounds of §7. The model
// itself bounds the size of a file and the number of open files.
func (d *drawer) isWithinBounds(op harness.Op) bool {
	want, ok := d.m.expect(op)
	if !ok || want.Errno != "" {
		return ok
	}
	if makes(op.Kind) && d.m.at(op.Path) == nil && len(d.objects) >= maxObjects {
		return false
	}
	switch op.Kind {
	case harness.OpMkdir:
		return levelOf(op.Path) <= maxLevels
	case harness.OpRename:
		n := d.m.at(op.Path)
		return n.kind != typeDir || levelOf(op.To)+n.height() <= maxLevels
	}
	return true
}

func levelOf(path string) int {
	return strings.Count(path, "/") + 1
}

func join(dir, name string) string {
	return strings.TrimPrefix(dir+"/"+name, "/")
}

// anyDir gives the root more often than the others, so that paths stay short.
func (d *drawer) anyDir() string {
	if d.n(3) == 0 {
		return ""
	}
	dir, _ := d.pick(d.dirs)
	return dir
}

func (d *drawer) newPath() string {
	name, _ := d.pick(namePool)
	return join(d.anyDir(), name)
}

func (d *drawer) anyObject() (string, bool) {
	if len(d.objects) == 0 {
		return "", false
	}
	return d.objects[d.n(len(d.objects))].path, true
}

// slot gives a slot that is taken, or one that is empty.
func (d *drawer) slot(isTaken bool) (int, bool) {
	var list []int
	for i, n := range d.m.slots {
		if (n != nil) == isTaken {
			list = append(list, i)
		}
	}
	if len(list) == 0 {
		return 0, false
	}
	return list[d.n(len(list))], true
}

// spot gives an offset or a size. Most lie directly on both sides of 108 bytes,
// of a multiple of 4 KiB, or of a multiple of 64 KiB.
func (d *drawer) spot() int64 {
	base := 0
	switch d.n(8) {
	case 0, 1:
		base = 108
	case 2, 3, 4:
		base = 4096 * (1 + d.n(16))
	case 5:
		base = 65536 * (1 + d.n(3))
	case 6:
		return int64(d.n(300))
	default:
		return 0
	}
	return int64(base - 1 + d.n(3))
}

// span gives an offset and a length that is not 0. Often the end lies at a
// spot too.
func (d *drawer) span() (off, length int64) {
	off = d.spot()
	switch d.n(3) {
	case 0:
		if end := d.spot(); end > off {
			return off, end - off
		}
	case 1:
		return off, max(1, d.spot())
	}
	return off, int64(1 + d.n(300))
}

func (d *drawer) size() int64 {
	if d.n(24) == 0 {
		return int64(maxFile - d.n(2))
	}
	return d.spot()
}

func (d *drawer) mode(kind string) uint32 {
	if kind == typeDir {
		return 0o700 | uint32(d.n(0o100))
	}
	return 0o600 | uint32(d.n(0o200))
}

func (d *drawer) target() string {
	switch d.n(5) {
	case 0:
		return "../gone/x"
	case 1:
		return strings.Repeat("t", 107+d.n(3))
	case 2:
		return strings.Repeat("t", maxName)
	case 3:
		return "/"
	}
	name, _ := d.pick(namePool)
	return name
}

// call gives a call by a path, with arguments that are good.
func (d *drawer) call(kind harness.OpKind, path string) (harness.Op, bool) {
	op := harness.Op{Kind: kind, Path: path}
	ok := true
	switch kind {
	case harness.OpCreate, harness.OpOpenTrunc:
		op.Slot, ok = d.slot(false)
		op.Mode = d.mode(typeFile)
	case harness.OpOpen:
		op.Slot, ok = d.slot(false)
	case harness.OpMkdir:
		op.Mode = d.mode(typeDir)
	case harness.OpSymlink:
		op.To = d.target()
	case harness.OpChmod:
		op.Mode = d.mode(typeFile)
		if n := d.m.at(path); n != nil {
			op.Mode = d.mode(n.kind)
		}
	case harness.OpAppend:
		_, op.Len = d.span()
		op.Fill = uint64(d.step + 1)
	case harness.OpTruncate:
		op.Len = d.size()
	}
	return op, ok
}

// drawCall draws a call that is meant to succeed. The caller checks that.
func (d *drawer) drawCall(kind harness.OpKind) (harness.Op, bool) {
	if bySlot(kind) {
		return d.drawBySlot(kind)
	}
	path, ok := "", true
	switch kind {
	case harness.OpCreate, harness.OpMkdir, harness.OpSymlink:
		path = d.newPath()
	case harness.OpOpenTrunc:
		if path = d.newPath(); d.n(2) == 0 {
			path, ok = d.pick(d.files)
		}
	case harness.OpOpen, harness.OpAppend, harness.OpTruncate, harness.OpReadAll:
		path, ok = d.pick(d.files)
	case harness.OpReadlink:
		path, ok = d.pick(d.links)
	case harness.OpList, harness.OpRmdir:
		path, ok = d.pick(d.dirs)
	case harness.OpRename:
		path, ok = d.anyObject()
		to := d.newPath()
		if ok && d.n(2) == 0 {
			to, _ = d.anyObject()
		}
		return harness.Op{Kind: kind, Path: path, To: to}, ok
	default:
		path, ok = d.anyObject()
	}
	if !ok {
		return harness.Op{}, false
	}
	return d.call(kind, path)
}

func (d *drawer) drawBySlot(kind harness.OpKind) (harness.Op, bool) {
	slot, ok := d.slot(true)
	if !ok {
		return harness.Op{}, false
	}
	op := harness.Op{Kind: kind, Slot: slot}
	size := int64(len(d.m.slots[slot].data))
	switch kind {
	case harness.OpWrite:
		op.Off, op.Len = d.span()
		if d.n(4) == 0 {
			op.Off = size
		}
		op.Fill = uint64(d.step + 1)
	case harness.OpRead:
		op.Off, op.Len = d.span()
		switch d.n(4) {
		case 0:
			op.Off, op.Len = 0, max(1, size)
		case 1:
			op.Off = max(0, size-int64(d.n(300)))
		}
	case harness.OpFtruncate:
		op.Len = d.size()
	}
	return op, true
}

// drawRow draws a call for a row of the table of errors. The caller checks
// that the call belongs there.
func (d *drawer) drawRow(row string) (harness.Op, bool) {
	oneOf := func(kinds ...harness.OpKind) harness.OpKind { return kinds[d.n(len(kinds))] }
	byPath := func(kind harness.OpKind, list []string) (harness.Op, bool) {
		path, ok := d.pick(list)
		if !ok {
			return harness.Op{}, false
		}
		return d.call(kind, path)
	}
	rename := func(from, to []string) (harness.Op, bool) {
		a, ok1 := d.pick(from)
		b, ok2 := d.pick(to)
		return harness.Op{Kind: harness.OpRename, Path: a, To: b}, ok1 && ok2
	}
	// at draws any call on a path that fails, or a rename with it on one side.
	at := func(path string, isMissingObject bool) (harness.Op, bool) {
		kind := oneOf(harness.OpCreate, harness.OpOpen, harness.OpOpenTrunc, harness.OpAppend, harness.OpTruncate,
			harness.OpMkdir, harness.OpRmdir, harness.OpUnlink, harness.OpRename, harness.OpSymlink,
			harness.OpReadlink, harness.OpChmod, harness.OpLstat, harness.OpList, harness.OpReadAll)
		if kind != harness.OpRename {
			return d.call(kind, path)
		}
		if other, ok := d.anyObject(); ok && !isMissingObject && d.n(2) == 0 {
			return harness.Op{Kind: kind, Path: other, To: path}, true
		}
		return harness.Op{Kind: kind, Path: path, To: d.newPath()}, true
	}

	switch row {
	case rowExists:
		path, ok := d.anyObject()
		if !ok {
			return harness.Op{}, false
		}
		return d.call(oneOf(harness.OpCreate, harness.OpMkdir, harness.OpSymlink), path)
	case rowMissing:
		if d.n(2) == 0 {
			return at(join(d.anyDir(), "gone"), true)
		}
		return at(join(d.anyDir(), "gone/x"), false)
	case rowThroughFile:
		file, ok := d.pick(d.files)
		if !ok {
			return harness.Op{}, false
		}
		return at(join(file, "x"), false)
	case rowLongName:
		path := join(d.anyDir(), strings.Repeat("n", maxName+1))
		kind := oneOf(harness.OpCreate, harness.OpOpenTrunc, harness.OpMkdir, harness.OpSymlink, harness.OpRename)
		if kind != harness.OpRename {
			return d.call(kind, path)
		}
		from, ok := d.anyObject()
		return harness.Op{Kind: kind, Path: from, To: path}, ok
	case rowIsDir:
		return byPath(oneOf(harness.OpOpen, harness.OpTruncate, harness.OpUnlink, harness.OpAppend), d.dirs)
	case rowNotDir:
		return byPath(oneOf(harness.OpRmdir, harness.OpList), d.files)
	case rowNotEmpty:
		return byPath(harness.OpRmdir, d.dirs)
	case rowNoLink:
		return byPath(harness.OpReadlink, concat(d.files, d.dirs))
	case rowFileOntoDir:
		return rename(d.files, d.dirs)
	case rowDirOntoFile:
		return rename(d.dirs, d.files)
	case rowDirOntoFull:
		return rename(d.dirs, d.dirs)
	case rowDirIntoItself:
		from, ok := d.pick(d.dirs)
		return harness.Op{Kind: harness.OpRename, Path: from, To: join(from, "gone")}, ok
	case rowSameName:
		path, ok := d.anyObject()
		return harness.Op{Kind: harness.OpRename, Path: path, To: path}, ok
	}
	return harness.Op{}, false
}

// isAtBoundary says whether a place lies within one byte of 108 bytes, of a
// multiple of 4 KiB, or of a multiple of 64 KiB, but not at the start.
func isAtBoundary(at int64) bool {
	return (at >= 107 && at <= 109) || (at >= 4095 && (at+1)%4096 <= 2)
}

func TestTheDrawKeepsItsBounds(t *testing.T) {
	calls := map[harness.OpKind]int{}
	rows := map[string]int{}
	places, atBoundary := 0, 0
	sides := map[int64]bool{}
	for seed := uint64(1); seed <= 3; seed++ {
		ops := draw(seed)
		if len(ops) != historySteps {
			t.Fatalf("seed %d gives %d steps, want %d", seed, len(ops), historySteps)
		}
		m := newModel()
		inTable := 0
		for i, op := range ops {
			isRestart, isRemount := op.Kind == harness.OpRestart, op.Kind == harness.OpRemount
			if isRestart != (i == restartStep) || isRemount != (i == historySteps-1) {
				t.Errorf("seed %d, step %d is %s", seed, i, op.Kind)
			}
			if isRestart || isRemount {
				continue
			}
			want, ok := m.expect(op)
			if !ok {
				t.Fatalf("seed %d, step %d: the model skips a step that was drawn: %s", seed, i, show(op))
			}
			calls[op.Kind]++
			if row := rowOf(m, op); row != "" {
				rows[row]++
				inTable++
			} else if want.Errno != "" {
				t.Errorf("seed %d, step %d: %s gives %s, which is in no row of the table", seed, i, show(op), want.Errno)
			}
			var spots []int64
			switch op.Kind {
			case harness.OpWrite, harness.OpRead:
				spots = []int64{op.Off, op.Off + op.Len}
			case harness.OpTruncate, harness.OpFtruncate:
				spots = []int64{op.Len}
			}
			for _, at := range spots {
				places++
				sides[at] = true
				if isAtBoundary(at) {
					atBoundary++
				}
			}
			if f := m.take(op, want, want); f != nil {
				t.Fatalf("seed %d, step %d: the model refuses its own result: %s", seed, i, f.Text)
			}

			objects := m.all()
			if len(objects) > maxObjects {
				t.Fatalf("seed %d, step %d: %d objects, at most %d are allowed", seed, i, len(objects), maxObjects)
			}
			for _, o := range objects {
				if o.node.kind == typeDir && levelOf(o.path) > maxLevels {
					t.Fatalf("seed %d, step %d: %q is a directory at level %d", seed, i, o.path, levelOf(o.path))
				}
				if len(o.node.data) > 1<<20 {
					t.Fatalf("seed %d, step %d: %q has %d bytes", seed, i, o.path, len(o.node.data))
				}
			}
		}
		// About one in six, which is 66 of the 398 calls.
		if inTable < 40 || inTable > 100 {
			t.Errorf("seed %d: %d calls are in the table of errors, want about 66", seed, inTable)
		}
	}

	if len(weights) != 20 {
		t.Errorf("the draw knows %d calls, and §6 has 20", len(weights))
	}
	for _, w := range weights {
		if calls[w.kind] < 5 {
			t.Errorf("%s was drawn %d times, want at least 5", w.kind, calls[w.kind])
		}
	}
	for _, row := range errorRows {
		if rows[row] < 1 {
			t.Errorf("the row %q was never drawn", row)
		}
	}
	if atBoundary*4 < places {
		t.Errorf("%d of %d places lie at a boundary, want at least a quarter", atBoundary, places)
	}
	for _, at := range []int64{107, 109} {
		if !sides[at] {
			t.Errorf("the place %d was never drawn", at)
		}
	}
}

func TestTheSameSeedGivesTheSameHistory(t *testing.T) {
	for seed := uint64(1); seed <= 3; seed++ {
		if !reflect.DeepEqual(draw(seed), draw(seed)) {
			t.Errorf("seed %d gives two histories", seed)
		}
	}
	if reflect.DeepEqual(draw(1), draw(2)) {
		t.Error("the seeds 1 and 2 give the same history")
	}
}
