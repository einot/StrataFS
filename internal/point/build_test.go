package point

// Tests of build, part P6a of ADR 0068, stage 2: steps 2 and 3 of a point, which make the new trees, the
// new records and the new inode file of a sealed set.
//
// Spec: ADR 0068 §4 (the point), §5 (what can fail), §13 (the contract of internal/point, Steps 2 and 3 of
// §4) and §14 (tests 2, 4 and 15). Every test also ends with the checks of testFS.finish: no line in the
// log that the test did not expect, and no goroutine that outlives build.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// testSlot is the length of a chunk in the tests of build.
const testSlot = 4 * testKiB

// testObject is an object as plain values. slots has each slot of a file that is not all zeros, with its
// full length and zeros past the end of the file. Nobody changes such a slice, so clones share it.
type testObject struct {
	record inode.Record // Tree and Dir are zero
	size   uint64
	slots  map[uint64][]byte
	names  map[string]inode.Number
}

func (o *testObject) clone() *testObject {
	return &testObject{record: o.record, size: o.size, slots: maps.Clone(o.slots), names: maps.Clone(o.names)}
}

func testIsZero(p []byte) bool {
	return len(bytes.TrimLeft(p, "\x00")) == 0
}

func (o *testObject) put(i uint64, p []byte) {
	if testIsZero(p) {
		delete(o.slots, i)
	} else {
		o.slots[i] = p
	}
}

func (o *testObject) write(off uint64, p []byte) {
	for done := 0; done < len(p); {
		at := off + uint64(done)
		i := at / testSlot
		full := make([]byte, testSlot)
		copy(full, o.slots[i])
		done += copy(full[at-i*testSlot:], p[done:])
		o.put(i, full)
	}
	o.size = max(o.size, off+uint64(len(p)))
}

func (o *testObject) resize(size uint64) {
	maps.DeleteFunc(o.slots, func(i uint64, _ []byte) bool { return i*testSlot >= size })
	i := size / testSlot
	if old := o.slots[i]; old != nil {
		full := make([]byte, testSlot)
		copy(full, old[:size-i*testSlot])
		o.put(i, full)
	}
	o.size = size
}

// read reads an object from the stored root that p has: the first 64 slots of a file, and these. It gives
// nil for a free record.
func (fs *testFS) read(p *Points, n inode.Number, slots ...uint64) *testObject {
	fs.t.Helper()
	ctx := context.Background()
	raw, err := fs.file.Read(ctx, p.Sets().ViewObject(n).Root, n)
	if err != nil {
		fs.t.Fatalf("the record of %d in the stored root cannot be read: %v (ADR 0068 §4)", n, err)
	}
	state, r, err := fs.codec.Judge(n, &raw)
	if err != nil {
		fs.t.Fatalf("the record of %d in the stored root is wrong: %v (ADR 0068 §4)", n, err)
	}
	if state != inode.StateUsed {
		return nil
	}
	o := &testObject{record: r, size: r.Tree.Size, slots: make(map[uint64][]byte), names: make(map[string]inode.Number)}
	o.record.Tree, o.record.Dir = tree.Root{}, dir.Root{}

	count := (o.size + testSlot - 1) / testSlot
	for i := range min(count, 64) {
		slots = append(slots, i)
	}
	slices.Sort(slots)
	var parts []tree.Part
	for _, i := range slices.Compact(slots) {
		if i < count {
			full := make([]byte, testSlot)
			o.slots[i] = full
			parts = append(parts, tree.Part{Off: i * testSlot, P: full[:min(testSlot, o.size-i*testSlot)]})
		}
	}
	if len(parts) > 0 {
		if err := fs.trees.ReadAt(ctx, r.Tree, parts); err != nil {
			fs.t.Fatalf("the data of %d below the stored root cannot be read: %v (ADR 0068 §4)", n, err)
		}
	}
	maps.DeleteFunc(o.slots, func(_ uint64, p []byte) bool { return testIsZero(p) })

	if r.Dir != (dir.Root{}) {
		err := fs.dirs.Walk(ctx, r.Dir, func(i dir.Item) (bool, error) {
			for _, e := range i.Entries {
				o.names[e.Name] = inode.Number(e.Number)
			}
			return true, i.Err
		})
		if err != nil {
			fs.t.Fatalf("the names of %d below the stored root cannot be read: %v (ADR 0068 §4)", n, err)
		}
	}
	return o
}

// wantObject compares an object below the stored root that p has with want, which is nil for a free record.
func (fs *testFS) wantObject(p *Points, n inode.Number, want *testObject) {
	fs.t.Helper()
	var slots []uint64
	if want != nil {
		for i := range want.slots {
			slots = append(slots, i-1, i, i+1)
		}
		slots = append(slots, want.size/testSlot)
	}
	got := fs.read(p, n, slots...)
	switch {
	case got == nil && want == nil:
	case got == nil || want == nil:
		fs.t.Fatalf("the record of %d in the stored root is free: %v, want %v (ADR 0068 §13)", n, got == nil, want == nil)
	case got.record != want.record:
		fs.t.Fatalf("the stored record of %d is %+v, want %+v, that at the seal (ADR 0068 §13)", n, got.record, want.record)
	case got.size != want.size || !maps.EqualFunc(got.slots, want.slots, bytes.Equal):
		fs.t.Fatalf("the stored file %d has %d bytes with data in the slots %v, want %d with the data at the seal in %v (ADR 0068 §4)", n, got.size,
			slices.Sorted(maps.Keys(got.slots)), want.size, slices.Sorted(maps.Keys(want.slots)))
	case !maps.Equal(got.names, want.names):
		fs.t.Fatalf("the stored directory %d has %d names, want the %d that it had at the seal (ADR 0068 §4)", n, len(got.names), len(want.names))
	}
}

// testLong is so many names of 255 bytes.
func testLong(prefix string, count int) []string {
	var names []string
	for i := range count {
		s := fmt.Sprintf("%s %d ", prefix, i)
		names = append(names, s+strings.Repeat("n", 255-len(s)))
	}
	return names
}

// testModel is what a test knows of a filesystem: its objects now, and those at the seal of the set that a
// point works on. Each change goes through Enter and Step.
type testModel struct {
	fs     *testFS
	now    map[inode.Number]*testObject
	then   map[inode.Number]*testObject // at the seal of z
	stored int                          // how many objects the stored root has
	used   uint64                       // the sum of used over their records
	z      *change.Sealed               // nil if no point runs

	all    map[inode.Number]bool // each number that an object ever had
	parent map[inode.Number]inode.Number
	name   map[inode.Number]string
	count  uint64 // makes each name, number and generation another one
}

// testModelOf knows the root directory and these objects.
func testModelOf(fs *testFS, numbers ...inode.Number) *testModel {
	fs.t.Helper()
	m := &testModel{fs: fs, now: make(map[inode.Number]*testObject), all: make(map[inode.Number]bool),
		parent: make(map[inode.Number]inode.Number), name: make(map[inode.Number]string)}
	for _, n := range append(numbers, inode.Root) {
		r, _ := fs.record(n)
		count := (r.Tree.Size + testSlot - 1) / testSlot
		var slots []uint64
		for i := range count {
			slots = append(slots, i)
		}
		o := fs.read(fs.p, n, slots...)
		if o == nil {
			fs.t.Fatalf("the test has not stored the object %d", n)
		}
		m.now[n], m.all[n] = o, true
	}
	m.stored, m.used = len(m.now), m.usedBytes()
	fs.blocks.forget()
	return m
}

// usedBytes is the sum of used over the stored records of the objects that the test knows.
func (m *testModel) usedBytes() uint64 {
	m.fs.t.Helper()
	sum := uint64(0)
	for n := range m.all {
		if r, ok := m.fs.record(n); ok {
			sum += r.Used()
		}
	}
	return sum
}

func (m *testModel) do(step func(*change.Step) error) {
	m.fs.t.Helper()
	m.fs.do(Call{}, step)
}

func (m *testModel) chmod(n inode.Number) {
	m.fs.t.Helper()
	var r inode.Record
	m.do(func(s *change.Step) error {
		o, ok, err := s.Object(n)
		if err != nil {
			return err
		}
		if !ok {
			return testErrGone
		}
		r = o.Record
		r.Mode ^= 0o100
		r.Change = s.Counter()
		return s.SetRecord(n, r)
	})
	m.now[n].record = r
}

func (m *testModel) write(n inode.Number, off uint64, p []byte) {
	m.fs.t.Helper()
	m.do(func(s *change.Step) error { return s.Write(n, off, p) })
	m.now[n].write(off, p)
}

func (m *testModel) resize(n inode.Number, size uint64) {
	m.fs.t.Helper()
	m.do(func(s *change.Step) error { return s.Resize(n, size) })
	m.now[n].resize(size)
}

// create makes an empty file or an empty directory in d.
func (m *testModel) create(d inode.Number, isDir bool) inode.Number {
	m.fs.t.Helper()
	m.count++
	r := testFileRecord()
	if isDir {
		r = testDirRecord(d)
	}
	r.Generation = 1<<20 + m.count
	name := fmt.Sprintf("object %d", m.count)
	var n inode.Number
	m.do(testCreate(d, name, r, &n, nil))
	m.now[n] = &testObject{record: r, slots: make(map[uint64][]byte), names: make(map[string]inode.Number)}
	m.now[d].names[name] = n
	m.all[n], m.parent[n], m.name[n] = true, d, name
	return n
}

// remove removes an object, and its name if it has one here.
func (m *testModel) remove(n inode.Number) {
	m.fs.t.Helper()
	d, name := m.parent[n], m.name[n]
	if name == "" {
		d = inode.Root
	}
	m.do(func(s *change.Step) error {
		if name != "" {
			if err := s.Unlink(d, name); err != nil {
				return err
			}
		}
		return s.Free(n, d)
	})
	delete(m.now[d].names, name)
	delete(m.now, n)
	delete(m.parent, n)
	delete(m.name, n)
}

// move gives a file a new name in another directory.
func (m *testModel) move(n, to inode.Number) {
	m.fs.t.Helper()
	m.count++
	from, old, name := m.parent[n], m.name[n], fmt.Sprintf("moved %d", m.count)
	m.do(func(s *change.Step) error {
		if err := s.Unlink(from, old); err != nil {
			return err
		}
		return s.Link(to, name, n, vfs.TypeReg)
	})
	delete(m.now[from].names, old)
	m.now[to].names[name] = n
	m.parent[n], m.name[n] = to, name
}

// link adds names, each for an object that no test makes.
func (m *testModel) link(d inode.Number, names ...string) {
	m.fs.t.Helper()
	var numbers []inode.Number
	for range names {
		m.count++
		numbers = append(numbers, testLinked+1<<28+inode.Number(m.count))
	}
	m.do(func(s *change.Step) error {
		var first error
		for i, name := range names {
			if err := s.Link(d, name, numbers[i], vfs.TypeReg); err != nil && first == nil {
				first = err
			}
		}
		return first
	})
	for i, name := range names {
		m.now[d].names[name] = numbers[i]
	}
}

func (m *testModel) unlink(d inode.Number, names ...string) {
	m.fs.t.Helper()
	m.do(func(s *change.Step) error {
		var first error
		for _, name := range names {
			if err := s.Unlink(d, name); err != nil && first == nil {
				first = err
			}
		}
		return first
	})
	for _, name := range names {
		delete(m.now[d].names, name)
	}
}

// seal begins a point. It is false if the live set is empty.
func (m *testModel) seal() bool {
	m.fs.t.Helper()
	if m.z = m.fs.p.sets.Seal(); m.z == nil {
		return false
	}
	m.then = make(map[inode.Number]*testObject)
	for n, o := range m.now {
		m.then[n] = o.clone()
	}
	return true
}

// build runs build while each fetch fails. It must fetch nothing, log nothing and change no set.
func (m *testModel) build() built {
	fs := m.fs
	fs.t.Helper()
	before := fs.counts()
	fs.blocks.refuse(errors.New("the point fetches a block"))
	r := fs.builds(context.Background(), m.z, nil)
	fs.blocks.refuse(nil)
	if asked := fs.blocks.fetches(); r.err != nil || len(asked) > 0 {
		fs.t.Fatalf("build = %v, and it fetches %v, want nil and no fetch, since the set holds all that it needs (ADR 0068 §14, test 2)", r.err,
			asked)
	}
	fs.wantNoLine("after build")
	fs.wantCounts("after build", before)
	if r.built.change != m.z.Counter() {
		fs.t.Fatalf("build gives the counter %d, want %d, that of the set (ADR 0068 §13)", r.built.change, m.z.Counter())
	}
	if want := int(m.z.Root().Inodes) + len(m.then) - m.stored; int(r.built.root.Inodes) != want {
		fs.t.Fatalf("the new root counts %d inodes, want %d (ADR 0068 §13)", r.built.root.Inodes, want)
	}
	seen := make(map[block.Ref]bool)
	for _, made := range r.built.blocks {
		if seen[made.Ref] || made.Ref != testRefOf(made.Ref.Kind, made.Plaintext) {
			fs.t.Fatalf("the list has %v twice, or with the bytes of another block (ADR 0068 §13)", made.Ref)
		}
		seen[made.Ref] = true
	}
	return r.built
}

// store ends the point as a stored one. New Points on the new root must read the state at the seal.
func (m *testModel) store(b built) {
	m.fs.t.Helper()
	before := m.z.Root().Bytes
	m.fs.stored(m.z, b)
	used := m.usedBytes()
	if want := before + used - m.used; b.root.Bytes != want {
		m.fs.t.Fatalf("the new root counts %d bytes, want %d, the sum of used over all records (ADR 0065 §3, ADR 0068 §13)", b.root.Bytes, want)
	}
	m.stored, m.used = len(m.then), used
	m.wantThen()
	m.z = nil
}

func (m *testModel) wantThen() {
	m.fs.t.Helper()
	p := m.fs.fresh()
	for _, n := range slices.Sorted(maps.Keys(m.all)) {
		m.fs.wantObject(p, n, m.then[n])
	}
}

// fail ends the point as a failed one.
func (m *testModel) fail() {
	m.fs.givenBack(m.z)
	m.z = nil
}

// point is a whole point that is stored. The live set must have a change.
func (m *testModel) point() {
	m.fs.t.Helper()
	if !m.seal() {
		m.fs.t.Fatal("Seal = nil after a change (ADR 0068 §13)")
	}
	m.store(m.build())
}

// TestHeldIsEnough covers ADR 0068 §14, test 2, for build: random calls, and points that are stored and
// that fail. Every fetch fails while build runs, and build needs none. New Points on each new root read the
// state at the seal, whatever came after it.
//
// Only a file with more than 1,638 entries has two levels of nodes (ADR 0064 §2). In seed 0 the file long is
// one, and four fixed calls change it.
func TestHeldIsEnough(t *testing.T) {
	const (
		seeds  = 5
		rounds = 160
	)
	big, long := testAt(0, 4), testAt(2, 0)
	seen := map[string]int{"points that were stored": 0, "points that failed": 0, "files with a node": 0, "files with two levels of nodes": 0,
		"files that kept two levels when a point changed them": 0, "files that lost their second level": 0, "files in their record": 0,
		"directories in their record": 0, "directories with one leaf": 0, "directories with a node": 0, "objects that were made and freed": 0}
	least := map[string]int{"files with two levels of nodes": 3, "files that kept two levels when a point changed them": 3}
	for seed := range uint64(seeds) {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			chunks := 1
			if seed == 0 {
				chunks = 1700
			}
			fs := testNew(t, testSlot, testFile{n: testAt(0, 2), chunks: 3}, testFile{n: testAt(0, 3)},
				testFile{n: big, isDir: true, names: testLong("stored", 200)}, testFile{n: long, chunks: chunks})
			m := testModelOf(fs, testAt(0, 2), testAt(0, 3), big, long)
			rng := rand.New(rand.NewPCG(68, seed))

			// store stores the point that runs, and counts what it has made.
			store := func() {
				t.Helper()
				wasDeep, isChanged := make(map[inode.Number]bool), make(map[inode.Number]bool)
				for n := range m.then {
					r, _ := fs.record(n)
					wasDeep[n] = r.Tree.Depth > 1
				}
				for _, f := range m.z.Files() {
					isChanged[f.Number] = true
				}
				m.store(m.build())
				seen["points that were stored"]++
				for n := range m.then {
					r, _ := fs.record(n)
					if wasDeep[n] && r.Tree.Depth <= 1 {
						seen["files that lost their second level"]++
					}
					if wasDeep[n] && r.Tree.Depth > 1 && isChanged[n] {
						seen["files that kept two levels when a point changed them"]++
					}
					switch {
					case r.Tree.Depth > 1:
						seen["files with two levels of nodes"]++
					case r.Tree.Depth == 1:
						seen["files with a node"]++
					case r.Tree.Size > 0 && r.Tree.Size <= 108:
						seen["files in their record"]++
					case r.Dir.Depth > 0:
						seen["directories with a node"]++
					case r.Dir.Size > dir.InlineSize:
						seen["directories with one leaf"]++
					case r.Dir.Size > 0:
						seen["directories in their record"]++
					}
				}
			}

			// settle stores all changes, and ends the point that runs before that.
			settle := func() {
				t.Helper()
				if m.z != nil {
					store()
				}
				if m.seal() {
					store()
				}
			}

			// pick gives an object that is right, or 0.
			pick := func(isRight func(n inode.Number, o *testObject) bool) inode.Number {
				var some []inode.Number
				for _, n := range slices.Sorted(maps.Keys(m.now)) {
					if isRight(n, m.now[n]) {
						some = append(some, n)
					}
				}
				if len(some) == 0 {
					return 0
				}
				return some[rng.IntN(len(some))]
			}
			isDir := func(_ inode.Number, o *testObject) bool { return o.record.Type == vfs.TypeDir }
			isFile := func(_ inode.Number, o *testObject) bool { return o.record.Type == vfs.TypeReg }

			for round := range rounds {
				// Nobody runs a point while a call waits here. So the sets must have room for each call.
				if live, sealed, _ := fs.p.budget.Amounts(); live+sealed > testMiB {
					settle()
				}
				if seed == 0 {
					// Two writes, a cut that keeps two levels, and one that does not. Each is in a point of its own
					// or with the calls just before it. All data of the file is there but for a few holes.
					isFixed := true
					switch round {
					case 10:
						m.write(long, 5*testSlot+100, testNoise()[:3000])
					case 30:
						m.write(long, 1660*testSlot+50, testNoise()[:2*testSlot])
					case 50:
						m.resize(long, 1680*testSlot+500)
					case 70:
						m.resize(long, 20*testSlot+500)
					default:
						isFixed = false
					}
					if isFixed {
						settle()
					}
				}
				switch kind := rng.IntN(20); {
				case kind < 2:
					m.chmod(pick(func(inode.Number, *testObject) bool { return true }))
				case kind < 6:
					n := pick(isFile)
					if n == 0 {
						continue
					}
					off := rng.Uint64N(min(m.now[n].size, 20*testSlot) + 2*testSlot)
					if rng.IntN(8) == 0 {
						off = 1637*testSlot + rng.Uint64N(3*testSlot)
					}
					size := 1 + rng.IntN(3*testSlot)
					p := testNoise()[rng.IntN(testMiB):][:size]
					if rng.IntN(4) == 0 {
						p = make([]byte, size)
					}
					m.write(n, off, p)
				case kind < 8:
					// The fixed calls alone cut the file with two levels.
					isFixed := seed == 0 && round <= 70
					n := pick(func(n inode.Number, o *testObject) bool { return isFile(n, o) && !(isFixed && n == long) })
					if n != 0 {
						m.resize(n, []uint64{0, 100, 5000, rng.Uint64N(m.now[n].size + 1), m.now[n].size + 5000}[rng.IntN(5)])
					}
				case kind < 10:
					m.create(pick(isDir), rng.IntN(3) == 0)
				case kind < 11:
					m.remove(m.create(pick(isDir), rng.IntN(3) == 0))
					seen["objects that were made and freed"]++
				case kind < 12:
					n := pick(func(n inode.Number, o *testObject) bool { return m.name[n] != "" && len(o.names) == 0 })
					if n != 0 {
						m.remove(n)
					}
				case kind < 13:
					n := pick(func(n inode.Number, o *testObject) bool { return m.name[n] != "" && isFile(n, o) })
					if n != 0 {
						m.move(n, pick(isDir))
					}
				case kind < 15:
					d := big
					if rng.IntN(2) == 0 {
						d = pick(isDir)
					}
					if len(m.now[d].names) < 420 {
						m.link(d, testLong(fmt.Sprintf("round %d", m.count), 1+rng.IntN(80))...)
					}
				case kind < 16:
					d := pick(func(_ inode.Number, o *testObject) bool { return o.record.Type == vfs.TypeDir && len(o.names) > 0 })
					if d == 0 {
						continue
					}
					var names []string
					for _, name := range slices.Sorted(maps.Keys(m.now[d].names)) {
						if m.now[d].names[name] >= testLinked {
							names = append(names, name)
						}
					}
					rng.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
					if names = names[:min(len(names), 1+rng.IntN(150))]; len(names) > 0 {
						m.unlink(d, names...)
					}
				case m.z == nil:
					m.seal()
				case rng.IntN(3) == 0:
					if rng.IntN(2) == 0 {
						m.build()
					}
					m.fail()
					seen["points that failed"]++
				default:
					store()
				}
			}
			settle()
		})
	}
	if t.Failed() {
		return
	}
	for what, count := range seen {
		want := max(1, least[what])
		if t.Logf("%s: %d", what, count); count < want {
			t.Errorf("the histories had %d %s, want at least %d, or they do not show what they must (ADR 0068 §14, test 2)", count, what, want)
		}
	}
}

// TestLostAfterTheCall covers ADR 0068 §14, test 4: each old block that a change has fetched is lost before
// the point. The change is stored.
func TestLostAfterTheCall(t *testing.T) {
	file, full, large := testAt(1, 0), testAt(1, 1), testAt(1, 2)
	names := testLong("stored", 500)
	for _, tc := range []struct {
		name string
		call func(m *testModel)
	}{
		{"a write into a chunk", func(m *testModel) { m.write(file, 5000, testNoise()[:100]) }},
		{"a write of zeros over a chunk", func(m *testModel) { m.write(file, 0, make([]byte, testSlot)) }},
		{"a cut inside a chunk", func(m *testModel) { m.resize(file, 5000) }},
		{"a cut that puts the data into the record", func(m *testModel) { m.resize(file, 100) }},
		{"attributes", func(m *testModel) { m.chmod(file) }},
		{"names that split a full leaf", func(m *testModel) { m.link(full, testLong("new", 20)...) }},
		{"names that go, so that leaves join", func(m *testModel) { m.unlink(large, names[3:]...) }},
		{"a file that goes", func(m *testModel) { m.remove(file) }},
		{"a new file", func(m *testModel) { m.create(large, false) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testNew(t, testSlot, testFile{n: file, chunks: 3}, testFile{n: full, isDir: true, names: testLong("stored", 239)},
				testFile{n: large, isDir: true, names: names})
			m := testModelOf(fs, file, full, large)
			tc.call(m)
			asked := fs.blocks.fetches()
			if len(asked) == 0 {
				t.Fatal("the call has fetched nothing, so nothing can be lost")
			}
			repair := fs.blocks.lose(asked...)
			if !m.seal() {
				t.Fatal("Seal = nil after a change (ADR 0068 §13)")
			}
			r := fs.builds(context.Background(), m.z, nil)
			if got := fs.blocks.fetches(); r.err != nil || len(got) > 0 {
				t.Fatalf("build = %v, and it fetches %v, want nil and no fetch, since the set holds the old blocks (ADR 0068 §3)", r.err, got)
			}

			// The new tree still has some of these blocks, which the change only looked at.
			repair()
			m.store(r.built)
		})
	}
}

// TestTreeInALiveRecord covers ADR 0068 §14, test 15: the contents are sealed, a chmod comes before the end
// of that point, and the next point stores it. The record has the tree of the first point and the new mode.
func TestTreeInALiveRecord(t *testing.T) {
	for _, tc := range []struct {
		name  string
		isDir bool
		fill  func(m *testModel, n inode.Number)
		is    func(r inode.Record) bool
	}{
		{"a file with a node", false, func(m *testModel, n inode.Number) { m.write(n, 0, testNoise()[:3*testSlot]) },
			func(r inode.Record) bool { return r.Tree.Depth == 1 }},
		{"a file of one chunk", false, func(m *testModel, n inode.Number) { m.write(n, 0, testNoise()[:1000]) },
			func(r inode.Record) bool { return r.Tree.Depth == 0 && r.Tree.Name != (seal.Name{}) }},
		{"a file in its record", false, func(m *testModel, n inode.Number) { m.write(n, 0, testNoise()[:100]) },
			func(r inode.Record) bool { return r.Tree.Size == 100 && r.Tree.Name == (seal.Name{}) }},
		{"a directory with a node", true, func(m *testModel, n inode.Number) {
			for i := range 3 {
				m.link(n, testLong(fmt.Sprintf("part %d", i), 100)...)
			}
		}, func(r inode.Record) bool { return r.Dir.Depth > 0 }},
		{"a directory with a leaf", true, func(m *testModel, n inode.Number) { m.link(n, testLong("name", 10)...) },
			func(r inode.Record) bool { return r.Dir.Depth == 0 && r.Dir.Name != (seal.Name{}) }},
		{"a directory in its record", true, func(m *testModel, n inode.Number) { m.link(n, "alpha") },
			func(r inode.Record) bool { return r.Dir.Size > 0 && r.Dir.Name == (seal.Name{}) }},
	} {
		for _, isNew := range []bool{false, true} {
			for _, fails := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, new: %v, the first point fails: %v", tc.name, isNew, fails), func(t *testing.T) {
					n := testAt(0, 2)
					fs := testNew(t, testSlot, testFile{n: n, isDir: tc.isDir}, testFile{n: testAt(1, 0)})
					m := testModelOf(fs, n, testAt(1, 0))
					if isNew {
						n = m.create(inode.Root, tc.isDir)
					}
					tc.fill(m, n)
					if !m.seal() {
						t.Fatal("Seal = nil after a change (ADR 0068 §13)")
					}
					b := m.build()
					m.chmod(n)
					if fails {
						m.fail()
					} else {
						m.store(b)
					}
					m.point()
					if r, ok := fs.record(n); !ok || !tc.is(r) {
						t.Fatalf("the stored record of %d is %+v, which is not the case of the test", n, r)
					}
					m.chmod(n)
					m.point()
				})
			}
		}
	}
}

// TestRowsOfTheRecords covers the table of ADR 0068 §13: how the stored record and the set make the new
// record.
func TestRowsOfTheRecords(t *testing.T) {
	file, d, empty := testAt(0, 2), testAt(0, 3), testAt(1, 0)
	some := testNoise()[:2*testSlot]
	for _, tc := range []struct {
		name string
		call func(m *testModel)
	}{
		{"used and freed", func(m *testModel) { m.remove(file) }},
		{"used, changed and freed", func(m *testModel) { m.write(file, 0, some); m.chmod(file); m.remove(file) }},
		{"the only record of its block, freed", func(m *testModel) { m.remove(empty) }},
		{"used, attributes of a file", func(m *testModel) { m.chmod(file) }},
		{"used, attributes of a directory", func(m *testModel) { m.chmod(d) }},
		{"used, data alone", func(m *testModel) { m.write(file, 100, some) }},
		{"used, names alone", func(m *testModel) { m.link(d, "alpha") }},
		{"used, data and attributes", func(m *testModel) { m.write(file, 100, some); m.chmod(file) }},
		{"used, names and attributes", func(m *testModel) { m.link(d, "alpha"); m.chmod(d) }},
		{"used, a file that loses its data", func(m *testModel) { m.resize(file, 0) }},
		{"used, a directory that loses its names", func(m *testModel) { m.unlink(d, testLong("stored", 10)...) }},
		{"free, a new file", func(m *testModel) { m.create(inode.Root, false) }},
		{"free, a new file with data", func(m *testModel) { m.write(m.create(inode.Root, false), 0, some) }},
		{"free, a new directory", func(m *testModel) { m.create(inode.Root, true) }},
		{"free, a new directory with names", func(m *testModel) { m.link(m.create(d, true), testLong("new", 5)...) }},
		{"free, made and freed beside other changes", func(m *testModel) {
			n := m.create(inode.Root, false)
			m.write(n, 0, some)
			m.remove(n)
			m.chmod(file)
			m.create(inode.Root, false)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testNew(t, testSlot, testFile{n: file, chunks: 3}, testFile{n: d, isDir: true, names: testLong("stored", 10)}, testFile{n: empty})
			m := testModelOf(fs, file, d, empty)
			tc.call(m)
			m.point()
		})
	}

	t.Run("free, made and freed, and nothing else", func(t *testing.T) {
		fs := testNew(t, testSlot, testFile{n: file, chunks: 3})
		m := testModelOf(fs, file)
		n := m.create(inode.Root, false)
		m.write(n, 0, some)
		m.remove(n)
		if !m.seal() {
			t.Fatal("Seal = nil after a creation and a removal, want a set (ADR 0068 §13)")
		}
		b := m.build()
		if b.root != m.z.Root() || len(b.blocks) != 0 {
			t.Fatalf("build gives %d blocks and the root %+v, want none and the old root %+v, since nothing changes (ADR 0068 §13)", len(b.blocks),
				b.root, m.z.Root())
		}
		m.store(b)
	})
}

// TestNewObjectsPastTheEnd covers ADR 0065 §12 and ADR 0068 §13: the last block of the stored inode file is
// full, so new objects get records past its end. build needs no block for them, and stores their contents.
func TestNewObjectsPastTheEnd(t *testing.T) {
	for _, tc := range []struct {
		name         string
		index, first uint64 // the first record of the last block that can have a file
	}{
		{"one block", 0, 2},
		{"two blocks", 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := testFiles(tc.index, tc.first, int(inode.PerBlock-tc.first))
			files[0].isDir = true
			d := files[0].n
			fs := testNew(t, testSlot, files...)
			m := testModelOf(fs, d)
			size := fs.store.root.Tree.Size
			if want := (tc.index + 1) * inode.PerBlock * inode.Size; size != want {
				t.Fatalf("the stored inode file has %d bytes, and the test needs %d", size, want)
			}
			file, sub := m.create(d, false), m.create(d, true)
			for _, n := range []inode.Number{file, sub} {
				if uint64(n)*inode.Size < size {
					t.Fatalf("a new object gets the number %d, and the test needs one past the old end of %d bytes (ADR 0065 §7)", n, size)
				}
			}
			m.write(file, 0, testNoise()[:3*testSlot])
			m.link(sub, "alpha", "bravo")
			m.point()
			if got := fs.store.root.Tree.Size; got <= size {
				t.Errorf("the new inode file has %d bytes, want more than %d (ADR 0065 §12)", got, size)
			}
		})
	}
}

// testSame checks that two runs of build gave the same.
func testSame(t *testing.T, what string, got, want built) {
	t.Helper()
	isEqual := func(a, b tree.Block) bool { return a.Ref == b.Ref && bytes.Equal(a.Plaintext, b.Plaintext) }
	if got.root != want.root || got.change != want.change || !slices.EqualFunc(got.blocks, want.blocks, isEqual) {
		t.Fatalf("%s: build gives %d blocks and the root %+v, want the same %d blocks in the same order and the root %+v (ADR 0068 §13)", what,
			len(got.blocks), got.root, len(want.blocks), want.root)
	}
}

// TestListOfBlocks covers ADR 0068 §13: the blocks of the objects by ascending number, files and directories
// in one order, then those of the inode file, children first. A Ref that comes twice stays at its first
// place, and the list does not depend on which object is ready first.
func TestListOfBlocks(t *testing.T) {
	first, d, second, third, other := testAt(0, 2), testAt(0, 3), testAt(0, 4), testAt(0, 5), testAt(1, 0)
	fs := testNew(t, testSlot, testFile{n: first, chunks: 3}, testFile{n: d, isDir: true, names: testLong("stored", 3)}, testFile{n: second},
		testFile{n: third}, testFile{n: other})

	// The first chunk of second and third is that which first gets, and all else of third is as in second.
	fs.do(Call{}, testWrite(third, 0, 2*testSlot))
	fs.do(Call{}, testWrite(second, 0, 2*testSlot))
	fs.do(Call{}, testWrite(first, 0, testSlot))
	fs.do(Call{}, func(s *change.Step) error { return s.Link(d, "alpha", testLinked, vfs.TypeReg) })
	fs.do(Call{}, testChmod(other))
	z := fs.seal()

	// What Splice gives for each object alone.
	ctx := context.Background()
	made := make(map[inode.Number][]tree.Block)
	for _, f := range z.Files() {
		r, _ := fs.record(f.Number)
		_, blocks, err := fs.trees.Splice(ctx, r.Tree, f.Edit)
		fs.must(err)
		made[f.Number] = blocks
	}
	for _, c := range z.Dirs() {
		r, _ := fs.record(c.Number)
		_, blocks, err := fs.dirs.Splice(ctx, r.Dir, c.Changes)
		fs.must(err)
		made[c.Number] = blocks
	}
	var want []block.Ref
	repeats := 0
	for _, n := range []inode.Number{first, d, second, third} {
		for _, b := range made[n] {
			if slices.Contains(want, b.Ref) {
				repeats++
			} else {
				want = append(want, b.Ref)
			}
		}
	}
	if len(made) != 4 || repeats != 4 || len(want) != 5 {
		t.Fatalf("the test has %d objects, %d blocks and %d repeats, want 4, 5 and 4", len(made), len(want), repeats)
	}

	whole := fs.builds(ctx, z, nil)
	fs.must(whole.err)
	var refs []block.Ref
	for i, b := range whole.built.blocks {
		refs = append(refs, b.Ref)
		for _, later := range whole.built.blocks[i+1:] {
			if bytes.Contains(b.Plaintext, later.Ref.Name[:]) {
				t.Errorf("block %d of the list names a block that comes later, want children first (ADR 0068 §13)", i)
			}
		}
	}
	if len(refs) != len(want)+3 || !slices.Equal(refs[:len(want)], want) {
		t.Fatalf("the list is %v, want %v, then two blocks and the top node of the inode file (ADR 0068 §13)", refs, want)
	}
	rest := refs[len(want):]
	if top := (block.Ref{Kind: seal.KindIndirect, Name: whole.built.root.Tree.Name}); rest[0].Kind != seal.KindInodeFile ||
		rest[1].Kind != seal.KindInodeFile || rest[2] != top {
		t.Fatalf("the list ends with %v, want two blocks of the inode file and then its top node %v (ADR 0068 §13)", rest, top)
	}

	again := fs.builds(ctx, z, nil)
	fs.must(again.err)
	testSame(t, "a second run", again.built, whole.built)

	// The object with the lowest number is ready last.
	node := fs.topOf(first)
	h := fs.hold(node, false)
	done := fs.beginBuild(ctx, z, testHide(z, node))
	testGet(t, "build fetches the node", h.begun)
	time.Sleep(testPause)
	h.let()
	slow := fs.endsBuild(done)
	fs.must(slow.err)
	fs.wantWarned("after a block that was not held", z)
	testSame(t, "a run in which the first object is the last to be ready", slow.built, whole.built)
}

// testSet is a sealed set that changes objects of each kind, and the old blocks that build needs for it.
type testSet struct {
	fs *testFS
	z  *change.Sealed

	// Two files with a node, a directory with a leaf, an empty file whose record is in block 1 of the
	// inode file, and a file and a directory with a name that are new.
	a, b, d, other, newFile, newDir inode.Number

	nodeA, nodeB, leaf     block.Ref
	top, records, records1 block.Ref // of the inode file: its top node, and the blocks 0 and 1
}

// testNewSet makes the set. The steps of more come last before the seal.
func testNewSet(t *testing.T, more ...func(*change.Step) error) *testSet {
	t.Helper()
	s := &testSet{a: testAt(0, 2), b: testAt(0, 3), d: testAt(0, 4), other: testAt(1, 0)}
	fs := testNew(t, testSlot, testFile{n: s.a, chunks: 3}, testFile{n: s.b, chunks: 3},
		testFile{n: s.d, isDir: true, names: testLong("stored", 3)}, testFile{n: s.other})
	s.fs = fs
	s.nodeA, s.nodeB, s.leaf = fs.topOf(s.a), fs.topOf(s.b), fs.topOf(s.d)
	s.top, s.records, s.records1 = fs.inodeTop(), fs.inodes[0], fs.inodes[1]
	fs.do(Call{}, testWrite(s.a, 0, testSlot))
	fs.do(Call{}, testWrite(s.b, testSlot, testSlot))
	fs.do(Call{}, func(c *change.Step) error { return c.Link(s.d, "alpha", testLinked, vfs.TypeReg) })
	fs.do(Call{}, testChmod(s.other))
	s.newFile = fs.create(inode.Root, "new file")
	s.newDir = fs.mkdir(inode.Root, "new directory")
	fs.do(Call{}, func(c *change.Step) error { return c.Link(s.newDir, "bravo", testLinked+1, vfs.TypeReg) })
	if s.newFile >= inode.PerBlock || s.newDir >= inode.PerBlock {
		t.Fatalf("the new objects have the numbers %d and %d, and the test needs them in block 0 (ADR 0065 §7)", s.newFile, s.newDir)
	}
	for _, step := range more {
		fs.do(Call{}, step)
	}
	s.z = fs.seal()
	return s
}

// testWantFault checks that err is a *faultError with this number and, if it is not nil, this cause.
func testWantFault(t *testing.T, err error, number inode.Number, cause error) {
	t.Helper()
	var fault *faultError
	if !errors.As(err, &fault) {
		t.Fatalf("build = %v, want a *faultError with the number %d (ADR 0068 §13)", err, number)
	}
	if fault.number != number {
		t.Fatalf("build = %v with the number %d, want %d (ADR 0068 §13)", err, fault.number, number)
	}
	if fault.Unwrap() == nil || cause != nil && !errors.Is(err, cause) {
		t.Fatalf("build = %v with the cause %v, want one that matches %v (ADR 0068 §13)", err, fault.Unwrap(), cause)
	}
}

// testWantFailure checks that err is a store failure with this cause.
func testWantFailure(t *testing.T, err, cause error) {
	t.Helper()
	var fault *faultError
	var failure *block.Error
	if errors.As(err, &fault) || !errors.As(err, &failure) || !errors.Is(err, cause) {
		t.Fatalf("build = %v, want a *block.Error that matches %v, and no *faultError (ADR 0068 §13)", err, cause)
	}
	for _, wrong := range []error{block.ErrMissing, block.ErrDamaged, block.ErrInvalid, seal.ErrNewer, tree.ErrMalformed, dir.ErrMalformed} {
		if errors.Is(err, wrong) {
			t.Fatalf("build = %v, which matches %v, want a store failure that does not (ADR 0068 §13)", err, wrong)
		}
	}
}

// testWantEnd checks that err is the error of ctx itself.
func testWantEnd(t *testing.T, ctx context.Context, err error) {
	t.Helper()
	if err == nil || err != ctx.Err() {
		t.Fatalf("build = %v, want %v itself, the error of its ctx (ADR 0068 §13)", err, ctx.Err())
	}
}

// TestBlockThatIsNotHeld covers ADR 0068 §5 and §13: build logs one Warn for a block that is not held,
// however often it needs that block, fetches it, and gives the same as with the block.
func TestBlockThatIsNotHeld(t *testing.T) {
	for _, tc := range []struct {
		name   string
		hidden func(s *testSet) []block.Ref
	}{
		{"the node of a file", func(s *testSet) []block.Ref { return []block.Ref{s.nodeA} }},
		{"the leaf of a directory", func(s *testSet) []block.Ref { return []block.Ref{s.leaf} }},
		{"a block of the inode file", func(s *testSet) []block.Ref { return []block.Ref{s.records} }},
		{"the top node of the inode file", func(s *testSet) []block.Ref { return []block.Ref{s.top} }},
		{"all of them", func(s *testSet) []block.Ref {
			return []block.Ref{s.nodeA, s.nodeB, s.leaf, s.records, s.records1, s.top}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testNewSet(t)
			hidden := tc.hidden(s)
			whole := s.fs.builds(context.Background(), s.z, nil)
			s.fs.must(whole.err)
			before := s.fs.counts()
			for range 2 {
				// A second run is another build, so it logs again.
				r := s.fs.builds(context.Background(), s.z, testHide(s.z, hidden...))
				if r.err != nil {
					t.Fatalf("build = %v without a block that the store has, want nil (ADR 0068 §5)", r.err)
				}
				for _, ref := range hidden {
					if !slices.Contains(s.fs.blocks.fetches(), ref) {
						t.Fatalf("build has not fetched %v, which is not held (ADR 0068 §13)", ref)
					}
				}
				s.fs.wantWarned("after a run without held blocks", s.z)
				testSame(t, "a run without held blocks", r.built, whole.built)
			}
			s.fs.wantCounts("after build", before)
		})
	}
}

// TestLostBlockAtThePoint covers ADR 0068 §13, What an error of build says: a block that is lost or wrong is
// a fault with the number of its object, and with 0 for a block or a node of the inode file.
func TestLostBlockAtThePoint(t *testing.T) {
	places := []struct {
		name string
		at   func(s *testSet) (block.Ref, inode.Number)
	}{
		{"the node of a file", func(s *testSet) (block.Ref, inode.Number) { return s.nodeB, s.b }},
		{"the leaf of a directory", func(s *testSet) (block.Ref, inode.Number) { return s.leaf, s.d }},
		{"block 0 of the inode file", func(s *testSet) (block.Ref, inode.Number) { return s.records, 0 }},
		{"block 1 of the inode file", func(s *testSet) (block.Ref, inode.Number) { return s.records1, 0 }},
		{"the top node of the inode file", func(s *testSet) (block.Ref, inode.Number) { return s.top, 0 }},
	}
	for _, place := range places {
		for _, cause := range []error{block.ErrMissing, block.ErrDamaged, block.ErrInvalid, seal.ErrNewer} {
			t.Run(fmt.Sprintf("%s: %v", place.name, cause), func(t *testing.T) {
				s := testNewSet(t)
				ref, number := place.at(s)
				s.fs.blocks.fail(ref, testFetchError(ref, fmt.Errorf("%w: by the test", cause)))
				r := s.fs.builds(context.Background(), s.z, testHide(s.z, ref))
				testWantFault(t, r.err, number, cause)
				s.fs.wantWarned("after a lost block", s.z)
			})
		}
		t.Run(place.name+": other bytes from the store", func(t *testing.T) {
			s := testNewSet(t)
			ref, number := place.at(s)
			s.fs.blocks.shorten(ref)
			r := s.fs.builds(context.Background(), s.z, testHide(s.z, ref))
			testWantFault(t, r.err, number, nil)
			s.fs.wantWarned("after a wrong block", s.z)
		})
		t.Run(place.name+": other bytes that are held", func(t *testing.T) {
			s := testNewSet(t)
			ref, number := place.at(s)
			r := s.fs.builds(context.Background(), s.z, func(r block.Ref) ([]byte, bool) {
				p, ok := s.z.Held(r)
				if r == ref && ok {
					p = p[:len(p)-1]
				}
				return p, ok
			})
			testWantFault(t, r.err, number, nil)
			s.fs.wantNoLine("after a held block that is wrong")
		})
		for _, cause := range []error{errors.New("503 from the store"), context.DeadlineExceeded, context.Canceled} {
			t.Run(fmt.Sprintf("%s: a store failure, %v", place.name, cause), func(t *testing.T) {
				s := testNewSet(t)
				ref, _ := place.at(s)
				s.fs.blocks.fail(ref, testFetchError(ref, cause))
				r := s.fs.builds(context.Background(), s.z, testHide(s.z, ref))
				testWantFailure(t, r.err, cause)
				s.fs.wantWarned("after a store failure", s.z)

				// The point is tried again, and the store is back.
				s.fs.blocks.fail(ref, nil)
				if r := s.fs.builds(context.Background(), s.z, testHide(s.z, ref)); r.err != nil {
					t.Fatalf("build = %v when the store is back, want nil (ADR 0068 §5)", r.err)
				}
				s.fs.wantWarned("after the second try", s.z)
			})
		}
	}
}

// TestLostBlockOfTheInodeFile covers ADR 0068 §13: the inode file has the number 0 in each step of build. A
// block of it is held for the first times that build asks for it, and is not held from then on. So its loss
// shows in the pass over the objects, in Edit, in Splice or in Check, one after the other.
func TestLostBlockOfTheInodeFile(t *testing.T) {
	failure := errors.New("503 from the store")
	for _, isTop := range []bool{false, true} {
		for _, cause := range []error{block.ErrMissing, failure} {
			t.Run(fmt.Sprintf("the top node: %v, %v", isTop, cause), func(t *testing.T) {
				s := testNewSet(t)
				ref := s.records
				if isTop {
					ref = s.top
				}
				s.fs.blocks.fail(ref, testFetchError(ref, cause))
				for stop := 1; ; stop++ {
					var mu sync.Mutex
					asked := 0
					r := s.fs.builds(context.Background(), s.z, func(r block.Ref) ([]byte, bool) {
						mu.Lock()
						defer mu.Unlock()
						if r == ref {
							if asked++; asked >= stop {
								return nil, false
							}
						}
						return s.z.Held(r)
					})
					if asked < stop {
						if r.err != nil || stop == 1 {
							t.Fatalf("build = %v, and it asked %d times for the block, want nil and at least 1 (ADR 0068 §13)", r.err, asked)
						}
						return
					}
					if cause == failure {
						testWantFailure(t, r.err, cause)
					} else {
						testWantFault(t, r.err, 0, cause)
					}
					s.fs.wantWarned(fmt.Sprintf("when the block is lost at time %d", stop), s.z)
				}
			})
		}
	}
}

// TestWrongRecord covers ADR 0068 §13: a stored record that is damaged or newer, or whose state does not
// agree with IsNew, is a fault with the number of its object.
func TestWrongRecord(t *testing.T) {
	free := func(raw []byte) { clear(raw) }

	// With these the set has all that a new object needs: the attributes, and contents that also fit an empty
	// file or an empty directory. So only IsNew says that the object was stored. A file has to be cut to 0 for
	// that, since Keep would else be above the size of an empty one.
	a, d := testAt(0, 2), testAt(0, 4)
	wholeFile := []func(*change.Step) error{func(s *change.Step) error { return s.Resize(a, 0) }, testWrite(a, 0, testSlot), testChmod(a)}
	wholeDir := []func(*change.Step) error{testChmod(d)}
	for _, tc := range []struct {
		name  string
		of    func(s *testSet) inode.Number
		edit  func(raw []byte) // nil for a sound record
		isDir bool
		cause error
		more  []func(*change.Step) error
	}{
		{"a damaged record of a file", func(s *testSet) inode.Number { return s.b }, func(raw []byte) { raw[61] = 1 }, false, inode.ErrDamaged, nil},
		{"a damaged record of a directory", func(s *testSet) inode.Number { return s.d }, func(raw []byte) { raw[61] = 1 }, true, inode.ErrDamaged, nil},
		{"a newer record", func(s *testSet) inode.Number { return s.b }, func(raw []byte) { raw[60] = 0x10 }, false, nil, nil},
		{"a file that is not new, with a free record", func(s *testSet) inode.Number { return s.a }, free, false, nil, wholeFile},
		{"a directory that is not new, with a free record", func(s *testSet) inode.Number { return s.d }, free, true, nil, wholeDir},
		{"a file without attributes, with a free record", func(s *testSet) inode.Number { return s.a }, free, false, nil, nil},
		{"a new file with a used record", func(s *testSet) inode.Number { return s.newFile }, nil, false, nil, nil},
		{"a new directory with a used record", func(s *testSet) inode.Number { return s.newDir }, nil, true, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testNewSet(t, tc.more...)
			n := tc.of(s)
			p, ok := s.z.Held(s.records)
			if !ok {
				t.Fatal("the set does not hold block 0 of the inode file, which it changes (ADR 0068 §3)")
			}
			wrong := bytes.Clone(p)
			raw := wrong[int(n)*inode.Size:][:inode.Size]
			if tc.edit != nil {
				tc.edit(raw)
			} else {
				r := testFileRecord()
				if tc.isDir {
					r = testDirRecord(inode.Root)
				}
				sound, err := s.fs.codec.Allocate(n, new(inode.Raw), r)
				s.fs.must(err)
				copy(raw, sound[:])
			}
			r := s.fs.builds(context.Background(), s.z, func(ref block.Ref) ([]byte, bool) {
				if ref == s.records {
					return wrong, true
				}
				return s.z.Held(ref)
			})
			testWantFault(t, r.err, n, tc.cause)
			s.fs.wantNoLine("after a wrong record")
		})
	}
}

// TestNewTreesAreChecked covers ADR 0068 §4: build calls Check for each new tree. Here one name of a new
// block is wrong, so that Splice makes a tree that names a block which nobody stores. Only Check, which makes
// the name again, can find that (ADR 0064 §6, ADR 0066 §11).
func TestNewTreesAreChecked(t *testing.T) {
	file, d := testAt(0, 2), testAt(0, 3)
	for _, tc := range []struct {
		name   string
		step   func(*change.Step) error
		kind   seal.Kind
		number inode.Number
		cause  error
	}{
		{"a file", testWrite(file, 0, testSlot), seal.KindIndirect, file, tree.ErrMismatch},
		{"a directory", func(s *change.Step) error { return s.Link(d, "alpha", testLinked, vfs.TypeReg) }, seal.KindDirent, d, dir.ErrMismatch},
		{"the inode file", testChmod(file), seal.KindIndirect, 0, tree.ErrMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testNew(t, testSlot, testFile{n: file, chunks: 3}, testFile{n: d, isDir: true, names: testLong("stored", 3)},
				testFile{n: testAt(1, 0)})
			fs.do(Call{}, tc.step)
			z := fs.seal()
			fs.blocks.lie(tc.kind)
			r := fs.builds(context.Background(), z, nil)
			testWantFault(t, r.err, tc.number, tc.cause)
			if r := fs.builds(context.Background(), z, nil); r.err != nil {
				t.Fatalf("build = %v when all names are right, want nil (ADR 0068 §13)", r.err)
			}
		})
	}
}

// stillRuns waits until one fetch is left, and then checks that build waits for it.
func (s *testSet) stillRuns(t *testing.T, done <-chan testBuilt) {
	t.Helper()
	testUntil(t, "one fetch of build has ended, and the other one runs", func() bool {
		running, _ := s.fs.blocks.atOnce()
		return running == 1
	})
	time.Sleep(testPause)
	select {
	case r := <-done:
		t.Fatalf("build = %v while a fetch of another object still runs, want it to wait for that (ADR 0068 §13)", r.err)
	default:
	}
}

// TestWhichErrorCounts covers ADR 0068 §13: of what two objects find at the same time, a fault counts before a
// store failure, and the fault with the lowest number before the others, whatever comes first. The error of
// one object does not cancel the other one.
func TestWhichErrorCounts(t *testing.T) {
	failure := errors.New("503 from the store")
	for _, tc := range []struct {
		name   string
		faults func(s *testSet) (first, second block.Ref, number inode.Number)
		causes [2]error
		want   error
	}{
		{"a fault, and a store failure in a later object",
			func(s *testSet) (block.Ref, block.Ref, inode.Number) { return s.nodeA, s.nodeB, s.a }, [2]error{block.ErrMissing, failure}, block.ErrMissing},
		{"a store failure, and a fault in a later object",
			func(s *testSet) (block.Ref, block.Ref, inode.Number) { return s.nodeA, s.nodeB, s.b }, [2]error{failure, block.ErrMissing}, block.ErrMissing},
		{"a store failure in a file, and a fault in a directory",
			func(s *testSet) (block.Ref, block.Ref, inode.Number) { return s.nodeA, s.leaf, s.d }, [2]error{failure, block.ErrDamaged}, block.ErrDamaged},
		{"two faults",
			func(s *testSet) (block.Ref, block.Ref, inode.Number) { return s.nodeA, s.nodeB, s.a }, [2]error{block.ErrMissing, block.ErrDamaged}, block.ErrMissing},
		{"a fault, and one of the inode file",
			func(s *testSet) (block.Ref, block.Ref, inode.Number) { return s.nodeA, s.records1, 0 }, [2]error{block.ErrMissing, block.ErrDamaged}, block.ErrDamaged},
	} {
		for _, isSwapped := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, the second one ends first: %v", tc.name, isSwapped), func(t *testing.T) {
				s := testNewSet(t)
				first, second, number := tc.faults(s)
				s.fs.blocks.fail(first, testFetchError(first, tc.causes[0]))
				s.fs.blocks.fail(second, testFetchError(second, tc.causes[1]))
				holds := []*testHold{s.fs.hold(first, false), s.fs.hold(second, false)}
				done := s.fs.beginBuild(context.Background(), s.z, testHide(s.z, first, second))
				for _, h := range holds {
					testGet(t, "both objects fetch", h.begun)
				}
				if isSwapped {
					slices.Reverse(holds)
				}
				holds[0].let()
				s.stillRuns(t, done)
				holds[1].let()
				r := s.fs.endsBuild(done)
				if holds[0].isCut.Load() || holds[1].isCut.Load() {
					t.Error("the error of one object canceled the fetch of the other one (ADR 0068 §13)")
				}
				testWantFault(t, r.err, number, tc.want)
				s.fs.wantWarned("after two lost blocks", s.z)
			})
		}
	}
}

// TestEndOfTheContext covers ADR 0068 §13: the end of ctx gives ctx.Err() itself. It counts before a store
// failure, and a fault counts before it.
func TestEndOfTheContext(t *testing.T) {
	failure := errors.New("503 from the store")
	t.Run("before build", func(t *testing.T) {
		s := testNewSet(t)
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		late, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		for _, ctx := range []context.Context{canceled, late} {
			var calls atomic.Int64
			r := s.fs.builds(ctx, s.z, func(ref block.Ref) ([]byte, bool) {
				calls.Add(1)
				return s.z.Held(ref)
			})
			testWantEnd(t, ctx, r.err)
			if n := calls.Load(); n != 0 {
				t.Errorf("build has asked for %d held blocks after the end of its ctx, want 0, since it looks before each object (ADR 0068 §13)", n)
			}
			if asked := s.fs.blocks.fetches(); len(asked) > 0 {
				t.Errorf("build has fetched %v after the end of its ctx, want nothing (ADR 0068 §13)", asked)
			}
		}
	})

	for _, tc := range []struct {
		name   string
		isDeaf bool
		cause  error // nil if the fetch gives the block
	}{
		{"a fetch that ends with its ctx", false, nil},
		{"a store failure after it", true, failure},
		{"a block that comes after it", true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testNewSet(t)
			if tc.cause != nil {
				s.fs.blocks.fail(s.nodeA, testFetchError(s.nodeA, tc.cause))
			}
			h := s.fs.hold(s.nodeA, tc.isDeaf)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := s.fs.beginBuild(ctx, s.z, testHide(s.z, s.nodeA))
			testGet(t, "build fetches", h.begun)
			cancel()
			if tc.isDeaf {
				h.let()
			}
			testWantEnd(t, ctx, s.fs.endsBuild(done).err)
			s.fs.wantWarned("after the end of ctx", s.z)
		})
	}

	t.Run("a store failure before it", func(t *testing.T) {
		s := testNewSet(t)
		s.fs.blocks.fail(s.nodeA, testFetchError(s.nodeA, failure))
		failing, waiting := s.fs.hold(s.nodeA, false), s.fs.hold(s.nodeB, true)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := s.fs.beginBuild(ctx, s.z, testHide(s.z, s.nodeA, s.nodeB))
		testGet(t, "the first object fetches", failing.begun)
		testGet(t, "the second object fetches", waiting.begun)
		failing.let()
		s.stillRuns(t, done)
		cancel()
		waiting.let()
		testWantEnd(t, ctx, s.fs.endsBuild(done).err)
		s.fs.wantWarned("after the end of ctx", s.z)
	})

	for _, isSwapped := range []bool{false, true} {
		t.Run(fmt.Sprintf("a fault and a store failure after it, the failure first: %v", isSwapped), func(t *testing.T) {
			s := testNewSet(t)
			s.fs.blocks.fail(s.nodeA, testFetchError(s.nodeA, block.ErrMissing))
			s.fs.blocks.fail(s.nodeB, testFetchError(s.nodeB, failure))
			holds := []*testHold{s.fs.hold(s.nodeA, true), s.fs.hold(s.nodeB, true)}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := s.fs.beginBuild(ctx, s.z, testHide(s.z, s.nodeA, s.nodeB))
			for _, h := range holds {
				testGet(t, "both objects fetch", h.begun)
			}
			cancel()
			if isSwapped {
				slices.Reverse(holds)
			}
			holds[0].let()
			s.stillRuns(t, done)
			holds[1].let()
			testWantFault(t, s.fs.endsBuild(done).err, s.a, block.ErrMissing)
			s.fs.wantWarned("after a fault and the end of ctx", s.z)
		})
	}
}

// TestEndAtEachBlock covers ADR 0068 §13: build looks at ctx itself, since a sound set needs no fetch. ctx ends
// when build asks for a held block, at each such place in turn. While an object is made, that is before the
// look before Edit, so build must fail. After the last look it can still succeed.
func TestEndAtEachBlock(t *testing.T) {
	file := testAt(0, 2)
	fs := testNew(t, testSlot, testFile{n: file, chunks: 3}, testFile{n: testAt(1, 0)})
	node := fs.topOf(file)
	fs.do(Call{}, testWrite(file, 0, testSlot))
	z := fs.seal()
	whole := fs.builds(context.Background(), z, nil)
	fs.must(whole.err)
	ends := 0
	for stop := 1; ; stop++ {
		ctx, cancel := context.WithCancel(context.Background())
		var mu sync.Mutex
		asked, isEarly := 0, false
		r := fs.builds(ctx, z, func(ref block.Ref) ([]byte, bool) {
			mu.Lock()
			defer mu.Unlock()
			if asked++; asked == stop {
				cancel()
			}
			if asked >= stop && ref == node {
				isEarly = true
			}
			return z.Held(ref)
		})
		cancel()
		if asked < stop {
			break
		}
		if r.err != nil {
			testWantEnd(t, ctx, r.err)
			ends++
			continue
		}
		if isEarly {
			t.Fatalf("build = nil, and its ctx has ended at block %d, before Edit, want %v (ADR 0068 §13)", stop, ctx.Err())
		}
		testSame(t, "a run whose ctx ends after the last look", r.built, whole.built)
	}
	if ends == 0 {
		t.Error("no end of ctx during build made it fail (ADR 0068 §13)")
	}
}

// TestLooksAtTheContext covers ADR 0068 §13: build looks at ctx before each object, and before the last Splice.
// All blocks are held, so no fetch can find the end of ctx.
func TestLooksAtTheContext(t *testing.T) {
	t.Run("before each object", func(t *testing.T) {
		var files []testFile
		for i := range uint64(20) {
			files = append(files, testFile{n: testAt(0, 2+i), chunks: 2})
		}
		fs := testNew(t, testSlot, files...)
		isNode := make(map[block.Ref]bool)
		for _, file := range files {
			isNode[fs.topOf(file.n)] = true
		}
		for _, file := range files {
			fs.do(Call{}, testWrite(file.n, 0, testSlot))
		}
		z := fs.seal()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		// An object asks for its node before it ends. So ctx has ended when the first object has, and only the
		// 8 that run at once can ask.
		var mu sync.Mutex
		asked := make(map[block.Ref]bool)
		r := fs.builds(ctx, z, func(ref block.Ref) ([]byte, bool) {
			if isNode[ref] {
				mu.Lock()
				asked[ref] = true
				mu.Unlock()
				cancel()
			}
			return z.Held(ref)
		})
		testWantEnd(t, ctx, r.err)
		if len(isNode) != len(files) || len(asked) == 0 || len(asked) > 8 {
			t.Errorf("build has asked for %d of %d nodes, and ctx ended at the first one, want at most 8 of %d (ADR 0068 §13)", len(asked),
				len(isNode), len(files))
		}
	})

	t.Run("before the last Splice", func(t *testing.T) {
		file := testAt(0, 2)
		fs := testNew(t, testSlot, testFile{n: file, chunks: 3}, testFile{n: testAt(1, 0)})
		node, records := fs.topOf(file), fs.inodes[0]
		fs.do(Call{}, testWrite(file, 0, testSlot))
		z := fs.seal()

		// Only the pass over the objects asks for the node. What asks for the records after that is Edit.
		var mu sync.Mutex
		times := 0
		whole := fs.builds(context.Background(), z, func(ref block.Ref) ([]byte, bool) {
			mu.Lock()
			defer mu.Unlock()
			if ref == node {
				times++
			}
			return z.Held(ref)
		})
		if whole.err != nil || times == 0 {
			t.Fatalf("build = %v, and it asks %d times for the node, want nil and at least 1 (ADR 0068 §13)", whole.err, times)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r := fs.builds(ctx, z, func(ref block.Ref) ([]byte, bool) {
			mu.Lock()
			defer mu.Unlock()
			switch {
			case ref == node:
				times--
			case ref == records && times == 0:
				cancel()
			}
			return z.Held(ref)
		})
		if ctx.Err() == nil {
			t.Fatal("Edit has not asked for the block of the inode file, so the case shows nothing")
		}
		testWantEnd(t, ctx, r.err)
	})
}

// TestObjectsAtOnce covers ADR 0068 §13: build works on 8 objects at once. After the first error no new one
// starts, and build returns when those that run have ended.
func TestObjectsAtOnce(t *testing.T) {
	var files []testFile
	for i := range uint64(12) {
		files = append(files, testFile{n: testAt(0, 2+i), chunks: 2})
	}
	fs := testNew(t, testSlot, files...)
	var nodes []block.Ref
	holds := make(map[block.Ref]*testHold)
	for _, file := range files {
		nodes = append(nodes, fs.topOf(file.n))
	}
	for _, file := range files {
		fs.do(Call{}, testWrite(file.n, 0, testSlot))
	}
	z := fs.seal()
	for _, node := range nodes {
		holds[node] = fs.hold(node, false)
	}
	done := fs.beginBuild(context.Background(), z, testHide(z, nodes...))

	// wantRunning waits until so many fetches run, and checks that no more objects have begun than 8.
	wantRunning := func(want int) {
		t.Helper()
		testUntil(t, fmt.Sprintf("%d fetches run", want), func() bool {
			running, _ := fs.blocks.atOnce()
			return running == want
		})
		time.Sleep(testPause)
		begun := make(map[block.Ref]bool)
		for _, r := range fs.blocks.fetches() {
			begun[r] = true
		}
		if running, _ := fs.blocks.atOnce(); running != want || len(begun) != 8 {
			t.Fatalf("%d fetches run, for %d objects so far, want %d for 8 (ADR 0068 §13)", running, len(begun), want)
		}
	}
	wantRunning(8)
	bad := fs.blocks.fetches()[3]
	failure := errors.New("503 from the store")
	fs.blocks.fail(bad, testFetchError(bad, failure))
	holds[bad].let()
	wantRunning(7)
	select {
	case r := <-done:
		t.Fatalf("build = %v while 7 objects still run, want it to wait for them (ADR 0068 §13)", r.err)
	default:
	}
	begun := fs.blocks.fetches()
	for _, r := range begun {
		holds[r].let()
	}
	r := fs.endsBuild(done)
	testWantFailure(t, r.err, failure)
	for _, r := range fs.blocks.fetches() {
		if !slices.Contains(begun, r) {
			t.Errorf("build has begun with another object after the first error, and fetches %v (ADR 0068 §13)", r)
		}
	}
	for _, r := range begun {
		if holds[r].isCut.Load() {
			t.Errorf("the error of one object canceled the fetch of %v (ADR 0068 §13)", r)
		}
	}
	if running, _ := fs.blocks.atOnce(); running != 0 {
		t.Errorf("%d fetches run after build, want 0 (ADR 0068 §13)", running)
	}
	fs.wantWarned("after the first error", z)
}

// TestPanicInBuild covers ADR 0068 §13: a panic goes on in the goroutine that called build, and only when the
// other objects have ended.
func TestPanicInBuild(t *testing.T) {
	s := testNewSet(t)
	h := s.fs.hold(s.nodeB, false)
	hidden := testHide(s.z, s.nodeB)
	done := s.fs.beginBuild(context.Background(), s.z, func(r block.Ref) ([]byte, bool) {
		if r == s.nodeA {
			// The other object runs by now, so build has to wait for it.
			<-h.begun
			panic(testErrOwn)
		}
		return hidden(r)
	})
	testGet(t, "the second object fetches", h.begun)
	s.stillRuns(t, done)
	h.let()
	r := testGet(t, "build ends", done)
	if r.panicked == nil || !strings.Contains(fmt.Sprint(r.panicked), testErrOwn.Error()) {
		t.Fatalf("build = %v and panics with %v, want the panic %q (ADR 0068 §13)", r.err, r.panicked, testErrOwn)
	}
	if running, _ := s.fs.blocks.atOnce(); running != 0 {
		t.Errorf("%d fetches run after the panic, want 0 (ADR 0068 §13)", running)
	}
	s.fs.wantWarned("after a panic", s.z)
}
