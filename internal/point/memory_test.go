package point

// Tests that measure the live memory and the charge of the sets, part P6a of ADR 0068, stage 3.
//
// Spec: ADR 0068 §8 (what is charged, and what is outside the charge) and §14, test 13. The rule is that changes
// keep in memory at most the charge, what running steps have reserved, and a constant. Most cases run with n
// and with 2 × n changes. The live memory may grow by at most what the charge grows, so that the constant hides
// nothing.
//
// That has two exceptions (§8 and §14, test 13). The charge counts the bytes that were asked for, and Go gives
// more than 32,768 bytes in whole pages of 8,192. So right after End the memory may also grow by what the pages
// add to the new blocks. And in the case whose leaves are all a little above 32,768 bytes, it may grow by a
// quarter more than the charge at every moment.
//
// The live memory is that of /gc/heap/live:bytes after a collection. The blocks of the tests lie in a file, and
// each fetch gives a new copy. No test here runs beside another one, and none may keep something for each call.
// So most calls here go through testFS.call, and not through testFS.do, which keeps each Pass until the end of
// the test.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/budget"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

const (
	// testSlack is what two measurements can differ by without a cause, for all changes together.
	testSlack int64 = 64 * testKiB

	// The limits for each further file of the two SETATTR cases (ADR 0068 §14, test 13), in step 1 and at the
	// first Name of the last Splice.
	testRecordsLimit = 1750
	testEditLimit    = 1580

	// testBuildLimit is the limit for each further file of what build itself adds in step 1. By §8 that is at
	// most 736 bytes: 416 for a SealedRecord, 56 for the list of files, and 264 for Edit. An old block of
	// records that build keeps for longer adds 256. The limit lies between the two.
	testBuildLimit = 864

	// testConstant is the constant of §8 without the copies for the upload, since nothing is uploaded here: the
	// lists of 8 Splice and Check calls, what Missing decodes, one chunk that is copied, and the placer.
	testConstant int64 = (26 + 8 + 1 + 7) * testMiB

	// testFailures is how many points fail one after the other in TestLiveMemoryAfterFailedPoints.
	testFailures = 3
)

// testPlace says where in the file of a testDisk a block is. It has no pointer.
type testPlace struct {
	ref    block.Ref
	at     int64
	length int
	isUsed bool
}

// testDisk keeps blocks in a file. Its table has the same length in each test, however many blocks there are.
type testDisk struct {
	file   *os.File
	size   int64
	count  int
	places []testPlace // a block is at the first place that is free, from that which its name gives
}

func testNewDisk(t testing.TB) *testDisk {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "blocks"))
	if err != nil {
		t.Fatalf("the test itself failed: %v", err)
	}
	t.Cleanup(func() { file.Close() })
	return &testDisk{file: file, places: make([]testPlace, 1<<16)}
}

// place is the place of a block, or the free one where it would be.
func (d *testDisk) place(r block.Ref) *testPlace {
	i := binary.LittleEndian.Uint64(r.Name[:]) % uint64(len(d.places))
	for d.places[i].isUsed && d.places[i].ref != r {
		i = (i + 1) % uint64(len(d.places))
	}
	return &d.places[i]
}

func (d *testDisk) save(r block.Ref, p []byte) {
	at := d.place(r)
	if at.isUsed {
		return
	}
	if d.count++; d.count > len(d.places)/2 {
		panic("the table of the test has no room for so many blocks")
	}
	if _, err := d.file.WriteAt(p, d.size); err != nil {
		panic(err)
	}
	*at = testPlace{r, d.size, len(p), true}
	d.size += int64(len(p))
}

func (d *testDisk) load(r block.Ref) ([]byte, bool) {
	at := d.place(r)
	if !at.isUsed {
		return nil, false
	}
	p := make([]byte, at.length)
	if _, err := d.file.ReadAt(p, at.at); err != nil {
		panic(err)
	}
	return p, true
}

// testLiveBytes gives the least of three samples of the live memory. Each one collects twice, since a sync.Pool
// keeps things for one collection.
//
// One sample can be too high by some MB. A goroutine that Go interrupts at any place can have an old pointer in its
// stack, and the collector then keeps what that points to. It is gone at the next collection, once the goroutine
// has gone on. So there is a pause between two samples, in which goroutines that still run get to a place where
// they wait. What the sets, a build or a waiting call really keep is in each sample, so the least one hides none
// of it.
func testLiveBytes() int64 {
	least := int64(math.MaxInt64)
	sample := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	for i := range 3 {
		if i > 0 {
			time.Sleep(2 * time.Millisecond)
		}
		runtime.GC()
		runtime.GC()
		metrics.Read(sample)
		least = min(least, int64(sample[0].Value.Uint64()))
	}
	return least
}

// testRounding is what Go adds to a block of n bytes: above 32,768 bytes it gives whole pages of 8,192.
func testRounding(n int) int64 {
	const page = 8 * testKiB
	if over := n % page; n > 32*testKiB && over > 0 {
		return int64(page - over)
	}
	return 0
}

// testSample is the live memory above that before the steps, and the charge of both sets, at one time.
type testSample struct {
	live, charge int64
}

// testWantGrowth compares the samples of two runs, with n and with 2 × n changes. The memory may grow by what the
// charge grows, by extra, and by testSlack.
func testWantGrowth(t *testing.T, when string, n int, one, two testSample, extra int64) {
	t.Helper()
	grown, paid := two.live-one.live, two.charge-one.charge
	limit := paid + extra + testSlack
	says := fmt.Sprintf("%s, n = %d and %d: the live memory is %d and %d, the charges are %d and %d. So the memory grows by %d (%.1f for each change), "+
		"the charge by %d (%.1f), the pages of Go may add %d (%.1f), and the limit is %d", when, n, 2*n, one.live, two.live, one.charge, two.charge,
		grown, float64(grown)/float64(n), paid, float64(paid)/float64(n), extra, float64(extra)/float64(n), limit)
	t.Log(says)
	if grown > limit {
		t.Errorf("%s (ADR 0068 §8)", says)
	}
}

// wantBelowCharge measures the live memory above start, and gives it. It may be the charge of the sets, the rooms and testConstant. The
// higher one of the two readings before and after counts.
func (fs *testFS) wantBelowCharge(when string, start int64) int64 {
	fs.t.Helper()
	sum := func() int64 {
		live, sealed, rooms := fs.p.budget.Amounts()
		return live + sealed + rooms
	}
	before := sum()
	live := testLiveBytes() - start
	after := sum()
	limit := max(before, after) + testConstant
	says := fmt.Sprintf("%s: the live memory is %d, the sets and the rooms are %d before and %d after that, and the limit is %d", when, live, before,
		after, limit)
	fs.t.Log(says)
	if live > limit {
		fs.t.Errorf("%s (ADR 0068 §8)", says)
	}
	return live
}

// grow makes B at least so large, as points that a fast store takes do.
func (fs *testFS) grow(least int64) {
	fs.t.Helper()
	for range 20 {
		if fs.p.budget.Limit() >= least {
			return
		}
		fs.p.budget.Stored(1<<30, time.Second)
	}
	fs.t.Fatalf("B is %d after 20 fast points, and the test needs %d (ADR 0068 §8)", fs.p.budget.Limit(), least)
}

// call is one whole call that must succeed. It keeps nothing.
func (fs *testFS) call(room int64, step func(*change.Step) error) {
	fs.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testLimit)
	defer cancel()
	pass, err := fs.p.Enter(ctx, Call{Room: room})
	if err == nil {
		_, err = pass.Step(step)
		pass.End()
	}
	if err != nil {
		live, sealed, rooms := fs.p.budget.Amounts()
		fs.t.Fatalf("a call = %v, want nil. The sets are charged %d and %d, the rooms are %d, and B is %d (ADR 0068 §8)", err, live, sealed, rooms,
			fs.p.budget.Limit())
	}
}

// testAll is count steps as one. It goes on after one that lacks a block, so that a look asks for all blocks.
func testAll(count int, step func(i int, s *change.Step) error) func(*change.Step) error {
	return func(s *change.Step) error {
		var first error
		for i := range count {
			if err := step(i, s); err != nil && first == nil {
				first = err
			}
		}
		return first
	}
}

// testSpreadHasher takes the hash of a testSpreadName from the name itself.
type testSpreadHasher struct{}

func (testSpreadHasher) DirHash(name string) uint64 {
	if len(name) >= 15 && name[0] == '~' {
		if hash, err := strconv.ParseUint(name[1:15], 16, 64); err == nil {
			return hash
		}
	}
	return testHasher{}.DirHash(name)
}

// testSpreadName is a name of size bytes with this hash, which is above 0 and below 2^56.
func testSpreadName(hash uint64, size int) string {
	return fmt.Sprintf("~%014x%s", hash, strings.Repeat("n", size-15))
}

// testWide is a directory of one node over leaves with equal ranges, whose number is a power of two. Each leaf
// has so many entries, with names of size bytes. Two of them must not fit in one leaf (ADR 0066 §3).
type testWide struct {
	leaves, entries, size int
}

// hash is that of entry i of a leaf.
func (w testWide) hash(leaf, i int) uint64 {
	width := (1 << 56) / uint64(w.leaves)
	return uint64(leaf)*width + uint64(i+1)*(width/uint64(w.entries+1))
}

func (w testWide) name(leaf, i int) string {
	return testSpreadName(w.hash(leaf, i), w.size)
}

// other is a name in the range of a leaf that is not stored.
func (w testWide) other(leaf, k int) string {
	return testSpreadName(w.hash(leaf, 0)+uint64(k)+1, w.size)
}

// store stores the node and the first leaves, so many as exist says. The others are only names.
func (w testWide) store(t testing.TB, blocks *testBlocks, exist int) dir.Root {
	t.Helper()
	put := func(k seal.Kind, p []byte, err error) seal.Name {
		if err != nil {
			t.Fatalf("the test itself failed: %v", err)
		}
		r := testRefOf(k, p)
		blocks.put([]tree.Block{{Ref: r, Plaintext: p}})
		return r.Name
	}
	var children []dir.Child
	root := dir.Root{Depth: 1}
	for leaf, r := range testCut(dir.Whole(), w.leaves, 0) {
		c := dir.Child{Range: r, Sum: dir.Sum{Bytes: uint64(w.entries * (18 + w.size)), Count: uint32(w.entries)}}
		if leaf < exist {
			var entries []dir.Entry
			for i := range w.entries {
				number := uint64(testLinked) + uint64(leaf*w.entries+i)
				entries = append(entries, dir.Entry{Cookie: w.hash(leaf, i) << 7, Number: number, Type: vfs.TypeReg, Name: w.name(leaf, i)})
			}
			p, err := dir.EncodeLeaf(r, entries)
			c.Name = put(seal.KindDirent, p, err)
		} else {
			c.Name = seal.Name(sha256.Sum256(fmt.Appendf(nil, "leaf %d", leaf)))
		}
		children = append(children, c)
		root.Size += c.Sum.Bytes
		root.Count += c.Sum.Count
	}
	p, err := dir.EncodeNode(1, dir.Whole(), true, children)
	root.Name = put(seal.KindIndirect, p, err)
	return root
}

// scatter changes one name in each of the leaves from first on: a new one, and one that goes, in turn. Each
// round, which is below 100, has names of its own.
func (fs *testFS) scatter(d inode.Number, w testWide, first, count, round int) {
	fs.t.Helper()
	const each = 4
	for i := first; i < first+count; i += each {
		fs.call(2*testMiB, testAll(min(each, first+count-i), func(k int, s *change.Step) error {
			leaf := i + k
			if leaf%2 == 0 {
				return s.Link(d, w.other(leaf, round), testLinked+1<<24+inode.Number(round*w.leaves+leaf), vfs.TypeReg)
			}
			return s.Unlink(d, w.name(leaf, w.entries/2+round))
		}))
	}
}

// testMoment is a time at which a testMeter measures. testMomentNames says when each one is. testAtRecords is in
// step 1 of the point. testAtHalf and testAtNames count the calls of Name before File.Edit.
//
// Check names each new node again (ADR 0064 §6). So testAtCheck is the first time that a node of the contents is
// named again, and testAtChecked is the last time. The other two are the same for the inode file.
type testMoment int

const (
	testAtSteps testMoment = iota
	testAtSeal
	testAtRecords
	testAtName
	testAtHalf
	testAtNames
	testAtCheck
	testAtChecked
	testAtEdit
	testAtTop
	testAtInodeCheck
	testAtInodeChecked
	testAtBuilt
	testAtEnd
	testAtLetGo
	testMoments
)

var testMomentNames = [testMoments]string{"after the steps", "after the seal", "at the last old block of records", "at the first Name",
	"at Name n/2", "at Name n", "at the first Name of Check", "at the last Name of Check", "at the first Name of the inode file",
	"at the first node of the inode file", "at the first Name of the Check of the inode file", "at the last Name of the Check of the inode file",
	"after build", "after End", "after the letting go"}

// testRun is what was measured at each moment: the live memory above that before the steps, and the charge.
type testRun struct {
	isSeen       [testMoments]bool
	live, charge [testMoments]int64
	rounded      int64 // what the pages of Go add to all new blocks
}

func (r *testRun) sample(at testMoment) testSample {
	return testSample{r.live[at], r.charge[at]}
}

// testMeter measures one run.
type testMeter struct {
	fs     *testFS
	n      int
	blocks int   // how many old blocks of records build needs. 0 if testAtRecords is not measured
	start  int64 // the live memory before the steps

	mu       sync.Mutex // held while a function of build measures, so that the others wait in theirs
	names    int
	isEdited bool
	run      testRun

	// How often Check has named a node, first for the contents and then for the inode file. Each array has one
	// number for each of the two. A nil nodes says that the Check calls are not measured.
	nodes   map[block.Ref]bool // the nodes that have a name
	checked [2]int
	last    [2]int // checked at the end of the run that is not measured
	isDry   bool   // that run is on
}

func (m *testMeter) at(at testMoment) {
	if m.isDry || m.run.isSeen[at] {
		return
	}
	live, sealed, _ := m.fs.p.budget.Amounts()
	m.run.isSeen[at], m.run.live[at], m.run.charge[at] = true, testLiveBytes()-m.start, live+sealed
}

// dryRun runs build without a measurement, and counts how often each Check names a node. build changes no set, so
// it can run again after that.
func (m *testMeter) dryRun(z *change.Sealed) error {
	m.isDry = true
	m.fs.blocks.onName = m.name
	_, err := m.fs.p.build(context.Background(), z)
	m.fs.blocks.onName = nil
	m.last, m.checked = m.checked, [2]int{}
	m.names, m.isEdited, m.isDry = 0, false, false
	clear(m.nodes)
	return err
}

// again runs when a node gets its name again, which only Check does.
func (m *testMeter) again() {
	part, first, last := 0, testAtCheck, testAtChecked
	if m.isEdited {
		part, first, last = 1, testAtInodeCheck, testAtInodeChecked
	}
	m.checked[part]++
	if m.checked[part] == 1 {
		m.at(first)
	}
	if m.checked[part] == m.last[part] {
		m.at(last)
	}
}

// name runs in each Name.
func (m *testMeter) name(r block.Ref) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.nodes != nil && r.Kind == seal.KindIndirect {
		if m.nodes[r] {
			m.again()
			return
		}
		m.nodes[r] = true
	}
	switch {
	case r.Kind == seal.KindInodeFile:
		m.isEdited = true
		m.at(testAtEdit)
		return
	case m.isEdited:
		m.at(testAtTop)
		return
	}
	m.names++
	switch m.names {
	case 1:
		m.at(testAtName)
	case m.n / 2:
		m.at(testAtHalf)
	case m.n:
		m.at(testAtNames)
	}
}

// held is z.Held, and measures when the last of the old blocks of records is asked for the first time.
func (m *testMeter) held(z *change.Sealed) func(block.Ref) ([]byte, bool) {
	asked := make(map[block.Ref]bool, m.blocks)
	return func(r block.Ref) ([]byte, bool) {
		p, ok := z.Held(r)
		if m.blocks > 0 && r.Kind == seal.KindInodeFile {
			m.mu.Lock()
			defer m.mu.Unlock()
			if !asked[r] {
				asked[r] = true
				if len(asked) == m.blocks {
					m.at(testAtRecords)
				}
			}
		}
		return p, ok
	}
}

// testMemoryCase is one kind of change.
type testMemoryCase struct {
	name      string
	n         int
	chunk     uint32
	isSetattr bool // n files that fill whole blocks of the inode file, with the tighter limits
	isOneFile bool // one file has all changed chunks, so its Check can be measured
	isRounded bool // almost each leaf is a little above 32 KiB, so a quarter more than the charge is right (ADR 0068 §8)
	files     func(t testing.TB, blocks *testBlocks, n int) []testFile
	steps     func(fs *testFS, n int)
}

// open is a filesystem without a change, whose B is large enough for the case. Nothing keeps its files.
func (tc *testMemoryCase) open(t testing.TB, n int) *testFS {
	t.Helper()
	blocks := testNewBlocks(testNewDisk(t))
	fs := testStockedOn(t, blocks, tc.chunk, tc.files(t, blocks, n)...)
	fs.hasher = testSpreadHasher{}
	fs.clock.isIdle = true
	fs.open(nil)
	fs.grow(64 * testMiB)
	return fs
}

// measure makes n changes and one point.
func (tc *testMemoryCase) measure(t testing.TB, n int) testRun {
	t.Helper()
	testNoise() // it stays, so it must be there before the first measurement
	fs := tc.open(t, n)
	m := &testMeter{fs: fs, n: n}
	if tc.isSetattr {
		m.blocks = n / inode.PerBlock
	}
	if tc.isSetattr || tc.isOneFile {
		m.nodes = make(map[block.Ref]bool, 64) // it does not grow, since the cases have fewer nodes
	}
	m.start = testLiveBytes()
	tc.steps(fs, n)
	m.at(testAtSteps)

	z := fs.seal()
	m.at(testAtSeal)
	begun := fs.blocks.begun
	if m.nodes != nil {
		if err := m.dryRun(z); err != nil {
			t.Fatalf("build = %v, want nil (ADR 0068 §14, test 2)", err)
		}
	}
	fs.blocks.onName = m.name
	b, err := fs.p.buildFrom(context.Background(), z, m.held(z))
	fs.blocks.onName = nil
	if err != nil || fs.blocks.begun != begun {
		t.Fatalf("build = %v, and it fetches %d blocks, want nil and 0 (ADR 0068 §14, test 2)", err, fs.blocks.begun-begun)
	}
	m.at(testAtBuilt)

	fs.blocks.put(b.blocks)
	fs.store.root, fs.store.counter = b.root, b.change
	for _, made := range b.blocks {
		m.run.rounded += testRounding(len(made.Plaintext))
	}
	fs.p.budget.SetSpace(0)
	fs.p.sets.End(z, b.root, b.blocks)
	b, z = built{}, nil
	m.at(testAtEnd)
	fs.letGo()
	m.at(testAtLetGo)
	fs.p.budget.SetSpace(math.MaxInt64)
	return m.run
}

// check compares a run with n changes with one with 2 × n. At each moment the live memory may grow by what the
// charge grows. There are two exceptions, both for the pages of Go (ADR 0068 §8 and §14, test 13): after End what
// they add to the new blocks, and at every moment of a case with isRounded a quarter of what the charge grows.
func (tc *testMemoryCase) check(t *testing.T, one, two testRun) {
	t.Helper()
	n := int64(tc.n)
	for at := range testMoments {
		if !one.isSeen[at] || !two.isSeen[at] {
			if one.isSeen[at] != two.isSeen[at] {
				t.Logf("%s: measured in one run alone", testMomentNames[at])
			}
			continue
		}
		extra := int64(0)
		switch {
		case tc.isRounded:
			extra = (two.charge[at] - one.charge[at]) / 4
		case at == testAtEnd:
			extra = two.rounded - one.rounded
		}
		testWantGrowth(t, testMomentNames[at], tc.n, one.sample(at), two.sample(at), extra)
	}

	// seen checks that both runs were measured at these moments.
	seen := func(moments ...testMoment) {
		t.Helper()
		for _, at := range moments {
			if !one.isSeen[at] || !two.isSeen[at] {
				t.Fatalf("nothing was measured %s, and the test needs that (ADR 0068 §14, test 13)", testMomentNames[at])
			}
		}
	}
	if tc.isOneFile {
		seen(testAtCheck, testAtChecked)
	}
	if !tc.isSetattr {
		return
	}
	seen(testAtRecords, testAtEdit, testAtTop, testAtInodeCheck, testAtInodeChecked)

	// tight has the live memory of both runs, and the limit for each file.
	tight := func(what string, a, b, limit int64) {
		t.Helper()
		says := fmt.Sprintf("%s, n = %d and %d files: %d and %d bytes, so %.1f for each further file, and the limit is %d. The charges at the seal are %d and %d",
			what, n, 2*n, a, b, float64(b-a)/float64(n), limit, one.charge[testAtSeal], two.charge[testAtSeal])
		t.Log(says)
		if b-a > limit*n {
			t.Errorf("%s (ADR 0068 §14, test 13)", says)
		}
	}
	tight("live memory "+testMomentNames[testAtRecords], one.live[testAtRecords], two.live[testAtRecords], testRecordsLimit)
	tight("live memory "+testMomentNames[testAtEdit], one.live[testAtEdit], two.live[testAtEdit], testEditLimit)
	tight("what build adds in step 1", one.live[testAtRecords]-one.live[testAtSeal], two.live[testAtRecords]-two.live[testAtSeal], testBuildLimit)

	// The charge of the records would hide a copy of the new blocks of the inode file. But from the first node on,
	// only the lists of Splice and Check still grow. They need at most 1 KiB for each block (ADR 0068 §8).
	for _, at := range []testMoment{testAtInodeCheck, testAtInodeChecked} {
		a, b := one.live[at]-one.live[testAtTop], two.live[at]-two.live[testAtTop]
		limit := n/inode.PerBlock*testKiB + testSlack
		says := fmt.Sprintf("%s there are %d and %d bytes more than at the first node, with n = %d and %d files. So %d more, and the limit is %d",
			testMomentNames[at], a, b, n, 2*n, b-a, limit)
		t.Log(says)
		if b-a > limit {
			t.Errorf("%s (ADR 0068 §8)", says)
		}
	}
}

// testMemoryCases is the cases of ADR 0068 §14, test 13, for the live memory.
func testMemoryCases() []testMemoryCase {
	const (
		slot  = 8 * testKiB
		large = 16 * testKiB
	)
	first := testAt(0, 2)
	wide := testWide{leaves: 128, entries: 1724, size: 20}

	// A leaf has 16 bytes and 40 for each entry, so 32,856. With a name more it has 32,896, and with one less
	// 32,816. Go takes 40,960 for each of these. Two such leaves do not fit in one.
	above := testWide{leaves: 128, entries: 821, size: 22}

	// setattr is a step for each block of the inode file.
	setattr := func(fs *testFS, n int, step func(n inode.Number, s *change.Step) error) {
		for i := 0; i < n; i += inode.PerBlock {
			fs.call(testMiB, testAll(inode.PerBlock, func(k int, s *change.Step) error { return step(testAt(1, uint64(i+k)), s) }))
		}
	}
	return []testMemoryCase{
		{name: "4 KiB at the start of each slot", n: 4000, chunk: slot, isOneFile: true,
			files: func(testing.TB, *testBlocks, int) []testFile { return []testFile{{n: first}} },
			steps: func(fs *testFS, n int) {
				// The file has its whole size from the start, so no last slot has to grow.
				fs.call(testMiB, func(s *change.Step) error { return s.Resize(first, uint64(n)*slot) })
				for i := 0; i < n; i += 100 {
					fs.call(2*testMiB, testAll(min(100, n-i), func(k int, s *change.Step) error {
						return s.Write(first, uint64(i+k)*slot, testNoise()[8*(i+k):][:4*testKiB])
					}))
				}
			}},
		{name: "files with a short last chunk that grow", n: 400, chunk: large,
			files: func(_ testing.TB, _ *testBlocks, n int) []testFile {
				files := testFiles(1, 0, n)
				for i := range files {
					files[i].size = 1000
				}
				return files
			},
			steps: func(fs *testFS, n int) {
				for i := 0; i < n; i += 20 {
					fs.call(2*testMiB, testAll(min(20, n-i), func(k int, s *change.Step) error {
						file := testAt(1, uint64(i+k))
						if k%2 == 0 {
							return s.Write(file, 10*large, testNoise()[8*(i+k):][:100])
						}
						return s.Resize(file, 10*large)
					}))
				}
			}},
		{name: "empty files in a new directory", n: 2000, chunk: testSlot,
			files: func(testing.TB, *testBlocks, int) []testFile { return nil },
			steps: func(fs *testFS, n int) {
				var d, made inode.Number
				fs.call(256*testKiB, testCreate(inode.Root, "new directory", testDirRecord(inode.Root), &d, nil))
				for i := range n {
					fs.call(256*testKiB, testCreate(d, fmt.Sprintf("file %06d", i), testFileRecord(), &made, nil))
				}
			}},
		{name: "names scattered over a large directory", n: 60, chunk: testSlot,
			files: func(t testing.TB, blocks *testBlocks, _ int) []testFile {
				return []testFile{{n: first, isDir: true, root: wide.store(t, blocks, wide.leaves)}}
			},
			steps: func(fs *testFS, n int) { fs.scatter(first, wide, 0, n, 0) }},
		{name: "names scattered over leaves a little above 32 KiB", n: 60, chunk: testSlot, isRounded: true,
			files: func(t testing.TB, blocks *testBlocks, _ int) []testFile {
				return []testFile{{n: first, isDir: true, root: above.store(t, blocks, above.leaves)}}
			},
			steps: func(fs *testFS, n int) { fs.scatter(first, above, 0, n, 0) }},
		{name: "SETATTR of the attributes", n: 40 * inode.PerBlock, chunk: testSlot, isSetattr: true,
			files: func(_ testing.TB, _ *testBlocks, n int) []testFile { return testFiles(1, 0, n) },
			steps: func(fs *testFS, n int) {
				setattr(fs, n, func(n inode.Number, s *change.Step) error { return testChmod(n)(s) })
			}},
		{name: "SETATTR of the size 0", n: 40 * inode.PerBlock, chunk: testSlot, isSetattr: true,
			files: func(_ testing.TB, _ *testBlocks, n int) []testFile {
				files := testFiles(1, 0, n)
				for i := range files {
					files[i].size, files[i].ghost = testSlot, true
				}
				return files
			},
			steps: func(fs *testFS, n int) {
				setattr(fs, n, func(n inode.Number, s *change.Step) error {
					if err := s.Resize(n, 0); err != nil {
						return err
					}
					return testChmod(n)(s)
				})
			}},
	}
}

// TestLiveMemory covers ADR 0068 §8 and §14, test 13: from the steps to the end of the letting go, the live
// memory grows with the number of changes by at most what the charge grows. Go gives large blocks in whole pages,
// so there are two exceptions: what that adds to the new blocks after End, and a quarter of the charge at every
// moment of the case with isRounded.
func TestLiveMemory(t *testing.T) {
	for _, tc := range testMemoryCases() {
		t.Run(tc.name, func(t *testing.T) {
			one := tc.measure(t, tc.n)
			tc.check(t, one, tc.measure(t, 2*tc.n))
		})
	}
}

// testFailCase changes the same n places in each round, so that each set changes all that the one below it has.
// With 2 × n places too no block is above 32 KiB, but for the blocks of the inode file, which are whole pages. So
// Go adds no pages.
type testFailCase struct {
	name   string
	n      int
	file   testFile
	change func(fs *testFS, n, round int)
}

// testFailMoments is when testFailCase.measure measures in each point.
var testFailMoments = [4]string{"after the steps over the sealed set", "after build", "after GiveBack or End", "after the letting go"}

// measure lets testFailures points fail and stores one more. Each has a live set with changes of its own. The
// first sample is that after the first steps. Then come those of testFailMoments for each point.
func (tc *testFailCase) measure(t testing.TB, n int) []testSample {
	t.Helper()
	testNoise() // it stays, so it must be there before the first measurement
	fs := testStockedOn(t, testNewBlocks(testNewDisk(t)), 8*testKiB, tc.file)
	fs.hasher = testSpreadHasher{}
	fs.clock.isIdle = true
	fs.open(nil)
	fs.grow(64 * testMiB)
	samples := make([]testSample, 0, 1+len(testFailMoments)*(testFailures+1))
	start := testLiveBytes()
	sample := func() {
		live, sealed, _ := fs.p.budget.Amounts()
		samples = append(samples, testSample{testLiveBytes() - start, live + sealed})
	}

	tc.change(fs, n, 0)
	sample()
	for point := range testFailures + 1 {
		z := fs.seal()
		tc.change(fs, n, point+1)
		sample()
		begun := fs.blocks.begun
		b, err := fs.p.build(context.Background(), z)
		if err != nil || fs.blocks.begun != begun {
			t.Fatalf("build = %v, and it fetches %d blocks, want nil and 0 (ADR 0068 §14, test 2)", err, fs.blocks.begun-begun)
		}
		sample()
		runtime.KeepAlive(b)
		fs.p.budget.SetSpace(0)
		if point < testFailures {
			fs.p.sets.GiveBack(z)
		} else {
			fs.blocks.put(b.blocks)
			fs.store.root, fs.store.counter = b.root, b.change
			fs.p.sets.End(z, b.root, b.blocks)
		}
		b, z = built{}, nil
		sample()
		fs.letGo()
		sample()
		fs.p.budget.SetSpace(math.MaxInt64)
	}
	return samples
}

// TestLiveMemoryAfterFailedPoints covers ADR 0068 §5, §8 and §14, test 13: a sealed set that comes back leaves
// nothing in memory that is not charged, also if the live set had changed all the same places, and however many
// points fail. The same holds while both sets have changes, and after a point that is stored at last.
func TestLiveMemoryAfterFailedPoints(t *testing.T) {
	const slot = 8 * testKiB
	first := testAt(0, 2)
	for _, tc := range []testFailCase{
		{name: "4 KiB at the start of each slot", n: 400, file: testFile{n: first}, change: func(fs *testFS, n, round int) {
			if round == 0 {
				fs.call(testMiB, func(s *change.Step) error { return s.Resize(first, uint64(n)*slot) })
			}
			for i := 0; i < n; i += 100 {
				fs.call(2*testMiB, testAll(min(100, n-i), func(k int, s *change.Step) error {
					return s.Write(first, uint64(i+k)*slot, testNoise()[8*(i+k)+round:][:4*testKiB])
				}))
			}
		}},
		{name: "names that get another object", n: 400, file: testFile{n: first, isDir: true}, change: func(fs *testFS, n, round int) {
			for i := 0; i < n; i += 100 {
				fs.call(2*testMiB, testAll(min(100, n-i), func(k int, s *change.Step) error {
					name := testSpreadName(uint64(i+k+1)<<40, 20)
					if round > 0 {
						if err := s.Unlink(first, name); err != nil {
							return err
						}
					}
					return s.Link(first, name, testLinked+inode.Number(round*n+i+k), vfs.TypeReg)
				}))
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			one, two := tc.measure(t, tc.n), tc.measure(t, 2*tc.n)
			testWantGrowth(t, "after the first steps", tc.n, one[0], two[0], 0)
			each := len(testFailMoments)
			for i := range one[1:] {
				when := fmt.Sprintf("%s, point %d of %d", testFailMoments[i%each], i/each+1, testFailures+1)
				testWantGrowth(t, when, tc.n, one[i+1], two[i+1], 0)
			}

			// The points that fail change nothing in what is kept, so the memory must not grow from one to the next.
			for i, run := range [][]testSample{one, two} {
				early, late := run[each], run[each*testFailures]
				says := fmt.Sprintf("with %d changes the live memory is %d after the first failed point and %d after number %d, so %d more, and the limit is %d. "+
					"The charges are %d and %d", (i+1)*tc.n, early.live, late.live, testFailures, late.live-early.live, testSlack, early.charge, late.charge)
				t.Log(says)
				if late.live-early.live > testSlack {
					t.Errorf("%s (ADR 0068 §8)", says)
				}
			}
		})
	}
}

// testBound changes names of one directory, and checks the charge of both sets after each thing that can
// change it. One call at most waits for room.
//
// A name that is made and removed in one set leaves nothing in it. So a call removes only names that the stored
// root has, and each change stays in its set until a point has stored it.
type testBound struct {
	fs      *testFS
	limit   int64
	most    int64              // the highest charge of both sets so far
	name    func(i int) string // a new name for each i
	next    int                // the first i that no call has linked
	gone    int                // the first i that no call has removed
	ended   int                // the calls that have ended have linked all names below this i
	sealed  int                // ended, at the last seal
	stored  int                // the stored root has all names from gone to this i
	calls   int
	pending <-chan testResult
}

func (b *testBound) check(when string) {
	b.fs.t.Helper()
	live, sealed, _ := b.fs.p.budget.Amounts()
	b.most = max(b.most, live+sealed)
	if live+sealed > b.limit {
		b.fs.t.Fatalf("%s the sets are charged %d and %d, together %d, want at most %d, with B at %d (ADR 0068 §8)", when, live, sealed, live+sealed,
			b.limit, b.fs.p.budget.Limit())
	}
}

// begin starts a call that links 12 names, and removes the 4 oldest ones if the stored root has them. Each name
// can be in a leaf of its own, and 16 such leaves still fit in the least B.
func (b *testBound) begin() <-chan testResult {
	const links, removals = 12, 4
	first, old, d := b.next, b.gone, testAt(0, 2)
	b.next += links
	b.calls++
	count := links
	if old+removals <= b.stored {
		count += removals
		b.gone += removals
	}
	step := testAll(count, func(k int, s *change.Step) error {
		if k < links {
			return s.Link(d, b.name(first+k), testLinked+inode.Number(first+k), vfs.TypeReg)
		}
		return s.Unlink(d, b.name(old+k-links))
	})
	done := make(chan testResult, 1)
	go func() {
		pass, err := b.fs.p.Enter(context.Background(), Call{})
		if err == nil {
			_, err = pass.Step(step)
			pass.End()
		}
		done <- testResult{err: err}
	}()
	return done
}

// ends says whether the call that runs has ended. Else it waits for room.
func (b *testBound) ends() bool {
	b.fs.t.Helper()
	testUntil(b.fs.t, "the call ends or waits for room", func() bool { return len(b.pending) > 0 || b.fs.p.budget.Waiting() == 1 })
	if len(b.pending) == 0 {
		return false
	}
	if r := <-b.pending; r.err != nil {
		b.fs.t.Fatalf("a call that changes names = %v, want nil (ADR 0068 §8)", r.err)
	}
	b.pending, b.ended = nil, b.next
	b.check("after a step")
	return true
}

// fill makes calls until one waits for room.
func (b *testBound) fill() {
	b.fs.t.Helper()
	before := b.calls
	for range 2000 {
		if b.pending == nil {
			b.pending = b.begin()
		}
		if !b.ends() {
			live, sealed, _ := b.fs.p.budget.Amounts()
			b.fs.t.Logf("after %d more calls the sets are full, with charges of %d and %d and B at %d", b.calls-before, live, sealed, b.fs.p.budget.Limit())
			return
		}
	}
	live, sealed, _ := b.fs.p.budget.Amounts()
	b.fs.t.Fatalf("the sets are not full after 2,000 calls, with charges of %d and %d and B at %d, so the test shows nothing", live, sealed,
		b.fs.p.budget.Limit())
}

// seal seals the live set, which must have a change.
func (b *testBound) seal() *change.Sealed {
	b.fs.t.Helper()
	z := b.fs.seal()
	b.sealed = b.ended
	b.check("after a seal")
	return z
}

// letGo is that of testFS, with a check after each part.
func (b *testBound) letGo(after string) {
	b.fs.t.Helper()
	b.check(after)
	for b.fs.p.sets.LetGo() {
		b.check("during the letting go " + after)
	}
	b.check("when the letting go has ended " + after)
	b.fs.p.budget.SetSpace(math.MaxInt64)
}

// point stores a sealed set.
func (b *testBound) point(z *change.Sealed) {
	fs := b.fs
	fs.t.Helper()
	made, err := fs.p.build(context.Background(), z)
	if err != nil {
		fs.t.Fatalf("build = %v, want nil (ADR 0068 §14, test 2)", err)
	}
	fs.blocks.put(made.blocks)
	fs.p.budget.SetSpace(0)
	fs.p.sets.End(z, made.root, made.blocks)
	b.stored = b.sealed
	b.letGo("after End")
}

// giveBack ends a point that failed.
func (b *testBound) giveBack(z *change.Sealed) {
	b.fs.t.Helper()
	b.fs.p.budget.SetSpace(0)
	b.fs.p.sets.GiveBack(z)
	b.letGo("after GiveBack")
}

// TestChargeStaysBelowMaxDirty covers ADR 0068 §8 and §14, test 13: over points that are stored and points that
// fail, both sets are never charged more than --max-dirty and one node of the inode file, also after a slow
// point has made B smaller.
func TestChargeStaysBelowMaxDirty(t *testing.T) {
	const maxDirty = 16 * testMiB

	// A point that fails is tried again at once, and is then stored. So each round stores all that was sealed.
	// The second round begins with a live set above B, which the first one has made smaller.
	rounds := []struct{ isSlow, fails bool }{{isSlow: true}, {fails: true}, {isSlow: true, fails: true}}
	for _, tc := range []struct {
		name string
		of   func(i int) string
	}{
		{"names of 255 bytes", func(i int) string { return testSpreadName(testHasher{}.DirHash(fmt.Sprint(i)), 255) }},
		{"names that make many small leaves", func(i int) string {
			// 260 names with hashes side by side do not fit in one leaf. 40 more are at twice the distance each time,
			// so each has a leaf of its own.
			base := testHasher{}.DirHash(fmt.Sprint("group ", i/300)) &^ (1<<12 - 1)
			k := i % 300
			if k < 260 {
				return testSpreadName(base+uint64(k)+1, 255)
			}
			return testSpreadName(base^1<<(12+k-260), 255)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testStocked(t, testSlot, testFile{n: testAt(0, 2), isDir: true})
			fs.hasher, fs.maxDirty = testSpreadHasher{}, maxDirty
			fs.clock.isIdle = true
			fs.open(nil)
			b := &testBound{fs: fs, limit: maxDirty + 66_560, name: tc.of}
			for _, round := range rounds {
				if round.isSlow {
					fs.grow(maxDirty / 2)
				}
				b.fill()
				z := b.seal()
				b.fill()
				if round.isSlow {
					fs.p.budget.Stored(testMiB, 2*time.Minute)
					if got, want := fs.p.budget.Limit(), budget.LeastLimit(testSlot); got != want {
						t.Fatalf("B is %d after a slow point, want %d (ADR 0068 §8)", got, want)
					}
				}
				if round.fails {
					b.giveBack(z)
					z = b.seal()
				}
				b.point(z)
			}
			for range 10 {
				if b.ends() {
					break
				}
				b.point(b.seal())
			}
			if b.pending != nil {
				t.Fatal("the last call still waits for room after 10 more points (ADR 0068 §8)")
			}
			if b.gone == 0 {
				t.Error("no call has removed a name, so the test shows little")
			}
			t.Logf("%d calls made %d names and removed %d, and both sets were charged at most %d of %d", b.calls, b.next, b.gone, b.most, b.limit)
			if b.most < maxDirty*3/4 {
				t.Errorf("both sets were charged at most %d, far below %d, so the test shows little", b.most, maxDirty)
			}
		})
	}
}

// TestMemoryOfManyWrites covers ADR 0068 §8 and §14, test 13: many WRITEs at once, to a chunk each and without a
// guess, stay within the charge, the rooms and the constant. Each gets nil.
func TestMemoryOfManyWrites(t *testing.T) {
	const (
		workers  = 32
		each     = 3
		maxDirty = 64 * testMiB
	)
	files := testFiles(1, 0, workers*each)
	for i := range files {
		files[i].chunks = 1
	}
	fs := testStockedOn(t, testNewBlocks(testNewDisk(t)), testMiB, files...)
	fs.maxDirty = maxDirty
	fs.clock.isIdle = true
	runner := fs.runner()
	fs.open(nil)
	fs.grow(maxDirty / 2)

	// While one goroutine measures, the others stop at the next run of a function, at the next fetch and at the
	// next Name. So the charge moves little during that. The higher one of two readings counts.
	//
	// The live memory is the least of three samples between these readings. So what a WRITE frees on its way to
	// such a stop may not count, and what it keeps while it stands there or waits for room does.
	var pause sync.RWMutex
	pass := func() {
		pause.RLock()
		defer pause.RUnlock()
	}
	start := testLiveBytes()
	var measured, fetched, named atomic.Int64
	measure := func(when string, i int64) {
		pause.Lock()
		defer pause.Unlock()
		fs.wantBelowCharge(fmt.Sprintf("%s %d of %d WRITEs", when, i, workers*each), start)
		measured.Add(1)
	}
	fs.blocks.onFetch = func(r block.Ref) {
		if r.Kind == seal.KindData {
			if i := fetched.Add(1); i%30 == 15 {
				measure("at fetch", i)
				return
			}
		}
		pass()
	}
	fs.blocks.onName = func(block.Ref) {
		if i := named.Add(1); i%100 == 50 {
			measure("at Name", i)
			return
		}
		pass()
	}
	runner.start()

	done := make(chan error, workers*each)
	for w := range workers {
		go func() {
			for i := range each {
				write := testWrite(testAt(1, uint64(w*each+i)), testMiB/2, 4*testKiB)
				call, err := fs.p.Enter(context.Background(), Call{})
				if err == nil {
					_, err = call.Step(func(s *change.Step) error {
						pass()
						return write(s)
					})
					call.End()
				}
				done <- err
			}
		}()
	}
	for range workers * each {
		if err := testAwait(fs, "a WRITE returns", done); err != nil {
			t.Errorf("a WRITE = %v, want nil (ADR 0068 §14, test 13)", err)
		}
	}
	runner.stop()
	fs.wantRooms("after all WRITEs", 0)
	if n, points := measured.Load(), runner.points.Load(); n < 3 || points == 0 {
		t.Errorf("the memory was measured %d times over %d points, and the test needs 3 and 1", n, points)
	}
}

// TestMemoryOfManyWritesToCutChunks covers ADR 0068 §1, §8 and §14, test 13: full chunks are sealed, cut to 1 KiB and
// sealed again, so each has 1 KiB and the buffer of a full one. Many WRITEs of 1 byte look at them at once, to a
// chunk each and with a Room of 0. The point of the second seal ends before their next look. No set pays for the
// buffers then, so the rooms must. Each WRITE gets nil.
//
// Each step also writes 1 byte to a small stored file. That needs a chunk that nobody holds, so each call waits in
// the fetch of it, with the cut buffer that it copied. The test itself runs the points, so the second set stays
// sealed until all calls wait there.
func TestMemoryOfManyWritesToCutChunks(t *testing.T) {
	const (
		writes   = 24
		chunk    = 4 * testMiB
		maxDirty = 512 * testMiB
		size     = testKiB // after the cut
		off      = 100
	)
	cut, small := testFiles(1, 0, writes), testFiles(1, writes, writes)
	for i := range small {
		small[i].size = 2 * testKiB
	}
	fs := testStockedOn(t, testNewBlocks(testNewDisk(t)), chunk, append(slices.Clone(cut), small...)...)
	fs.maxDirty = maxDirty
	fs.clock.isIdle = true
	fs.open(nil)
	fs.grow(maxDirty / 2)
	start := testLiveBytes()

	// The first MiB of each file has bytes of its own, so no two chunks are one block.
	first := func(i int) []byte { return testNoise()[8*i:][:testMiB] }
	for i, file := range cut {
		for at := 0; at < chunk; at += testMiB {
			p := testNoise()[testMiB:]
			if at == 0 {
				p = first(i)
			}
			fs.call(chunk+testMiB, func(s *change.Step) error { return s.Write(file.n, uint64(at), p) })
		}
	}
	stores := func(z *change.Sealed) {
		t.Helper()
		r := fs.builds(context.Background(), z, nil)
		fs.must(r.err)
		fs.stored(z, r.built)
	}
	full := fs.seal()
	for _, file := range cut {
		fs.call(0, func(s *change.Step) error { return s.Resize(file.n, size) })
	}
	stores(full)
	again := fs.seal()

	fetch := testNewGate(t, false)
	fs.blocks.onFetch = func(r block.Ref) {
		if r.Kind == seal.KindData {
			fetch.wait(context.Background())
		}
	}
	done := make(chan error, writes)
	for i := range writes {
		go func() {
			call, err := fs.p.Enter(context.Background(), Call{})
			if err == nil {
				_, err = call.Step(testAll(2, func(k int, s *change.Step) error {
					if k == 0 {
						return s.Write(cut[i].n, off, []byte{first(i)[off] ^ 1})
					}
					return s.Write(small[i].n, off, []byte{1})
				}))
				call.End()
			}
			done <- err
		}()
	}
	testUntil(t, "each WRITE fetches the chunk of its small file, or one has ended", func() bool {
		return fetch.entered.Load() == writes || len(done) > 0
	})
	if len(done) > 0 {
		t.Fatalf("a WRITE = %v before its fetch has ended, and the test needs it there (ADR 0068 §3)", <-done)
	}
	if rooms := fs.rooms(); rooms < writes*chunk {
		t.Errorf("%d WRITEs that copied a buffer of %d bytes each have %d bytes of room, want at least %d (ADR 0068 §8)", writes, chunk, rooms,
			writes*chunk)
	}
	fs.wantBelowCharge("while the cut chunks are sealed", start)
	stores(again)
	if live := fs.wantBelowCharge("after the end of their point", start); live < writes*chunk*3/4 {
		t.Errorf("the live memory is %d, and %d calls refer to a buffer of %d bytes each until their next look. So the test shows little (ADR 0068 §1)",
			live, writes, chunk)
	}

	fetch.open()
	for range writes {
		if err := testAwait(fs, "a WRITE returns", done); err != nil {
			t.Errorf("a WRITE = %v, want nil (ADR 0068 §14, test 13)", err)
		}
	}
	fs.wantRooms("after all WRITEs", 0)
	fs.wantBelowCharge("after all WRITEs", start)
	for i, file := range cut {
		want := bytes.Clone(first(i)[:size])
		want[off] ^= 1
		got := make([]byte, size)
		for _, part := range fs.p.Sets().ViewFile(file.n, 0, size).Parts {
			copy(got[part.Off:], part.P)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("file %d does not have its old bytes with that of the WRITE (ADR 0068 §1)", file.n)
		}
	}
}

// TestSealBetweenTwoLooks covers ADR 0068 §3 and §14, test 13: a seal comes while many WRITEs fetch the chunks
// that they complete, so each needs more room. While they wait for that, they keep no old block and no buffer.
func TestSealBetweenTwoLooks(t *testing.T) {
	const (
		writes = 16
		off    = testMiB / 2
		size   = 4 * testKiB
		limit  = 4 * testMiB
	)
	files := testFiles(0, 2, writes+1)
	for i := range writes {
		files[i].chunks = 1
	}
	fs := testStockedOn(t, testNewBlocks(testNewDisk(t)), testMiB, files...)
	fs.clock.isIdle = true
	fs.open(nil)
	fs.grow(64 * testMiB)

	// The live set holds the block of the inode file, and pays for the new one.
	fs.do(Call{}, testChmod(files[writes].n))
	charge, before := fs.live(), testLiveBytes()

	var holds []*testHold
	var done []<-chan testResult
	for _, file := range files[:writes] {
		holds = append(holds, fs.hold(fs.data[file.n][0], false))
		done = append(done, testBegin(fs.enter(Call{}), testWrite(file.n, off, size)))
	}
	for _, h := range holds {
		testGet(t, "each WRITE fetches its old chunk", h.begun)
	}
	z := fs.seal()
	fs.p.budget.SetSpace(0)
	rooms := fs.rooms()
	for _, h := range holds {
		h.let()
	}
	fs.waiting(writes)
	after := testLiveBytes()
	says := fmt.Sprintf("%d WRITEs had %d bytes of room and wait for more: the live memory was %d before them and is %d, so %d more, and the limit is %d. "+
		"The sets are charged %d", writes, rooms, before, after, after-before, limit, charge)
	t.Log(says)
	if after-before > limit {
		t.Errorf("%s (ADR 0068 §3)", says)
	}
	fs.wantRooms("while all WRITEs wait", 0)

	r := fs.builds(context.Background(), z, nil)
	fs.must(r.err)
	fs.stored(z, r.built)
	for _, d := range done {
		fs.ends("a WRITE that waited", d)
	}
	for _, file := range files[:writes] {
		want := bytes.Clone(testNoise()[:testMiB])
		binary.LittleEndian.PutUint64(want, uint64(file.n))
		binary.LittleEndian.PutUint64(want[8:], 1)
		copy(want[off:], testNoise()[testMiB:][:size])
		got := make([]byte, testMiB)
		for _, part := range fs.p.Sets().ViewFile(file.n, 0, testMiB).Parts {
			copy(got[part.Off:], part.P)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("file %d does not have its old bytes with those of the WRITE (ADR 0068 §1)", file.n)
		}
	}
}
