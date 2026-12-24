package inode_test

// Tests 17, 18, 26 and 28 of ADR 0065 §15: what Edit makes of changed records
// (§12), if every block that it needs can be read.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"

	"strata/internal/block"
	"strata/internal/inode"
	"strata/internal/tree"
)

// edited is what Edit returned.
type edited struct {
	e             tree.Edit
	inodes, total uint64
}

// edit calls Edit. It checks that changed stays as it was, and that every result
// is zero beside an error.
func (f *inodeFile) edit(t *testing.T, ctx context.Context, what string, changed []inode.Changed) (edited, error) {
	t.Helper()
	before := slices.Clone(changed)
	e, inodes, total, err := f.file.Edit(ctx, f.at, changed)
	if !slices.Equal(changed, before) {
		t.Errorf("%s: Edit changed its argument, want it as it was (ADR 0065 §12)", what)
	}
	if err != nil && (e.Keep != 0 || e.Size != 0 || e.Chunks != nil || inodes != 0 || total != 0) {
		t.Errorf("%s: Edit gives Keep %d, Size %d, %d chunks, %d inodes and %d bytes beside the error %v, want all zero (ADR 0065 §12)",
			what, e.Keep, e.Size, len(e.Chunks), inodes, total, err)
	}
	return edited{e, inodes, total}, err
}

// mustEdit is edit for a call that succeeds.
func (f *inodeFile) mustEdit(t *testing.T, what string, changed []inode.Changed) edited {
	t.Helper()
	got, err := f.edit(t, context.Background(), what, changed)
	if err != nil {
		t.Fatalf("%s: Edit = %v, want nil (ADR 0065 §12)", what, err)
	}
	return got
}

// wantEditInvalid checks that Edit refuses changed before any fetch.
func (f *inodeFile) wantEditInvalid(t *testing.T, what string, changed []inode.Changed) {
	t.Helper()
	f.fake.begin(nil)
	if _, err := f.edit(t, context.Background(), what, changed); !errors.Is(err, inode.ErrInvalid) || errors.Is(err, inode.ErrDamaged) {
		t.Errorf("%s: Edit = %v, want ErrInvalid, and not ErrDamaged (ADR 0065 §12)", what, err)
	}
	f.fake.wantFetches(t, what, 0, 0)
}

// wantEdit checks the sizes, in blocks, and that the chunks are exactly these.
func wantEdit(t *testing.T, what string, got tree.Edit, keep, size uint64, chunks map[uint64]*inode.Block) {
	t.Helper()
	if got.Keep != keep*blockSize || got.Size != size*blockSize {
		t.Errorf("%s: Edit gives Keep %d and Size %d, want %d and %d (ADR 0065 §12)", what, got.Keep, got.Size, keep*blockSize,
			size*blockSize)
	}
	var indexes []uint64
	for _, c := range got.Chunks {
		indexes = append(indexes, c.Index)
	}
	if want := slices.Sorted(maps.Keys(chunks)); !slices.Equal(indexes, want) {
		t.Errorf("%s: Edit gives the chunks %v, want %v (ADR 0065 §12)", what, indexes, want)
		return
	}
	for _, c := range got.Chunks {
		if len(c.Data) != blockSize {
			t.Errorf("%s: chunk %d has %d bytes, want 65536 (ADR 0065 §12)", what, c.Index, len(c.Data))
			continue
		}
		want := chunks[c.Index]
		for i := range want {
			if p := inode.Raw(c.Data[i*256 : i*256+256]); p != want[i] {
				t.Errorf("%s: record %d of chunk %d: %s (ADR 0065 §12)", what, i, c.Index, diff(p, want[i]))
				break
			}
		}
	}
}

// wantTotals checks the totals that Edit gave.
func wantTotals(t *testing.T, what string, got edited, inodes, total uint64) {
	t.Helper()
	if got.inodes != inodes || got.total != total {
		t.Errorf("%s: Edit gives %d inodes and %d bytes, want %d and %d (ADR 0065 §3, §12)", what, got.inodes, got.total, inodes, total)
	}
}

// changedBlock is b with other records at some places.
func changedBlock(b *inode.Block, records map[int]inode.Raw) *inode.Block {
	c := *b
	for i, raw := range records {
		c[i] = raw
	}
	return &c
}

// modelRecord is a record of the model, with the used that the test put into it.
// The zero one is a free record.
type modelRecord struct {
	raw  inode.Raw
	used uint64
}

// model is an inode file as a map.
type model struct {
	records map[inode.Number]modelRecord
	blocks  uint64
}

func (m *model) block(index uint64) *inode.Block {
	var b inode.Block
	for i := range b {
		b[i] = m.records[number(index, i)].raw
	}
	return &b
}

func (m *model) totals() (inodes, total uint64) {
	for _, r := range m.records {
		inodes++
		total += r.used
	}
	return inodes, total
}

// randomRecord is a sound record of any number but 0 and 1.
func randomRecord(rng *rand.Rand) modelRecord {
	generation := set(offGeneration, 8, 1+rng.Uint64N(math.MaxUint64))
	switch rng.IntN(5) {
	case 0:
		return modelRecord{with(vectorR1().raw, generation), 0}
	case 1:
		return modelRecord{with(vectorR3().raw, generation), 0}
	case 2:
		return modelRecord{with(vectorR4().raw, generation), 10}
	}
	used := 1 + rng.Uint64N(5_000_000)
	return modelRecord{with(fileRaw(1, used), generation), used}
}

// randomBatch is a set of changes, in which a free record is a removal, and the
// block that it empties, or 0.
func randomBatch(rng *rand.Rand, m *model) (map[inode.Number]modelRecord, uint64) {
	const mostBlocks = 24
	batch := make(map[inode.Number]modelRecord)
	root := func() modelRecord {
		return modelRecord{with(vectorR1().raw, set(offChange, 8, 1+rng.Uint64N(1<<62))), 0}
	}
	if m.blocks == 0 {
		batch[1] = root()
	}
	end := int(min(m.blocks+3, mostBlocks)) * 256
	for range rng.IntN(20) {
		n := inode.Number(2 + rng.IntN(end-2))
		switch rng.IntN(8) {
		case 0, 1:
			batch[n] = modelRecord{}
		case 2:
			batch[n] = m.records[n]
		case 3:
			batch[1] = root()
		default:
			batch[n] = randomRecord(rng)
		}
	}
	if m.blocks < 2 || rng.IntN(3) != 0 {
		return batch, 0
	}
	index, emptied := 1+rng.Uint64N(m.blocks-1), uint64(0)
	for i := range 256 {
		n := number(index, i)
		delete(batch, n)
		if _, ok := m.records[n]; ok {
			batch[n] = modelRecord{}
			emptied = index
		}
	}
	return batch, emptied
}

// inRange is old - minus + plus, or the nearest of low and high.
func inRange(old, minus, plus, low, high uint64) uint64 {
	big64 := func(v uint64) *big.Int { return new(big.Int).SetUint64(v) }
	sum := big64(old)
	sum.Sub(sum, big64(minus))
	sum.Add(sum, big64(plus))
	switch {
	case sum.Cmp(big64(low)) < 0:
		return low
	case sum.Cmp(big64(high)) > 0:
		return high
	}
	return sum.Uint64()
}

// runModel makes random batches of changes in an inode file and in the model. If
// wrong is set, the totals are often set to an end of their range before a batch.
func runModel(t *testing.T, seed uint64, batches int, wrong bool) {
	f := noFile(t)
	m := &model{records: make(map[inode.Number]modelRecord)}
	rng := rand.New(rand.NewPCG(65, seed))
	holes := 0
	for round := range batches {
		what := fmt.Sprintf("seed %d, batch %d", seed, round)
		if wrong && round > 0 {
			f.at.Inodes = []uint64{1, m.blocks*256 - 1, f.at.Inodes}[rng.IntN(3)]
			f.at.Bytes = []uint64{0, math.MaxInt64, f.at.Bytes}[rng.IntN(3)]
		}
		batch, emptied := randomBatch(rng, m)
		oldBlocks := m.blocks
		oldInodes, oldTotal := m.totals()

		var changed []inode.Changed
		touched := make(map[uint64]*inode.Block)
		for _, n := range slices.Sorted(maps.Keys(batch)) {
			r := batch[n]
			changed = append(changed, inode.Changed{Number: n, Raw: r.raw})
			if r.raw != m.records[n].raw {
				touched[uint64(n)/256] = nil
			}
			delete(m.records, n)
			if r.raw != (inode.Raw{}) {
				m.records[n] = r
				m.blocks = max(m.blocks, uint64(n)/256+1)
			}
		}
		for index := range touched {
			touched[index] = m.block(index)
		}

		got := f.mustEdit(t, what, changed)
		wantEdit(t, what, got.e, oldBlocks, m.blocks, touched)
		newInodes, newTotal := m.totals()
		wantTotals(t, what, got, inRange(f.at.Inodes, oldInodes, newInodes, 1, m.blocks*256-1),
			inRange(f.at.Bytes, oldTotal, newTotal, 0, math.MaxInt64))
		if !wrong {
			wantTotals(t, what+", against the model", got, newInodes, newTotal)
		}

		f.splice(t, got.e, got.inodes, got.total)
		if f.at.Tree.Size != m.blocks*blockSize {
			t.Errorf("%s: the file has %d bytes, want %d (ADR 0065 §1)", what, f.at.Tree.Size, m.blocks*blockSize)
		}
		raw, err := f.at.Encode()
		if err != nil {
			t.Fatalf("%s: Encode of the new FileRecord = %v, want nil (ADR 0065 §3)", what, err)
		}
		if back, err := inode.DecodeFile(&raw); err != nil || back != f.at {
			t.Errorf("%s: DecodeFile of the new FileRecord = %+v, %v, want %+v, nil (ADR 0065 §3)", what, back, err, f.at)
		}

		for index := range m.blocks {
			if _, ok := touched[index]; ok || round%10 == 0 || round == batches-1 {
				f.wantBlock(t, what, index, m.block(index))
			}
		}
		for _, c := range changed {
			f.wantRead(t, what, c.Number, c.Raw)
		}
		if emptied != 0 {
			f.fake.begin(nil)
			f.wantBlock(t, what+", an emptied block", emptied, new(inode.Block))
			if _, leaves := f.fake.fetched(); leaves != 0 {
				t.Errorf("%s: block %d has no used record, and %d leaves were fetched for it, want a hole (ADR 0065 §6)", what, emptied,
					leaves)
			}
			holes++
		}
		if t.Failed() {
			return
		}
	}
	if holes == 0 || m.blocks < 10 {
		t.Errorf("seed %d: %d blocks were emptied and the file has %d blocks: this test then shows too little", seed, holes, m.blocks)
	}
	f.fake.wantIntact(t)
}

// TestModel covers test 17 of ADR 0065 §15.
func TestModel(t *testing.T) {
	t.Run("right totals", func(t *testing.T) { runModel(t, 17, 100, false) })
	t.Run("wrong totals", func(t *testing.T) { runModel(t, 18, 60, true) })
}

// TestTotalsAreExactBeforeTheyAreCut covers ADR 0065 §12: the difference over all
// records is taken first, and then each total is put in its range once.
func TestTotalsAreExactBeforeTheyAreCut(t *testing.T) {
	var free inode.Raw
	for _, tc := range []struct {
		what          string
		inodes, total uint64
		changed       []inode.Changed
		wantInodes    uint64
		wantTotal     uint64
	}{
		{"bytes rise and fall at the upper end", someInodes, math.MaxInt64,
			[]inode.Changed{{Number: 10, Raw: fileRaw(1, 1100)}, {Number: 11, Raw: fileRaw(1, 4000)}}, someInodes, math.MaxInt64},
		{"bytes fall and rise at 0", someInodes, 0,
			[]inode.Changed{{Number: 10, Raw: fileRaw(1, 50)}, {Number: 11, Raw: fileRaw(1, 5050)}}, someInodes, 0},
		{"inodes rise and fall at the upper end", 255, someBytes,
			[]inode.Changed{{Number: 5, Raw: fileRaw(1, 100)}, {Number: 10, Raw: free}}, 255, someBytes},
		{"inodes fall and rise at 1", 1, someBytes,
			[]inode.Changed{{Number: 10, Raw: free}, {Number: 12, Raw: fileRaw(1, 100)}}, 1, someBytes},
		{"both rise above the upper end", 255, math.MaxInt64, []inode.Changed{{Number: 12, Raw: fileRaw(1, 100)}}, 255, math.MaxInt64},
		{"both fall below the lower end", 1, 0, []inode.Changed{{Number: 11, Raw: free}}, 1, 0},
		{"the range is that of the new size", 255, someBytes, []inode.Changed{{Number: 256, Raw: fileRaw(1, 100)}}, 256, someBytes + 100},
	} {
		f := makeFile(t, aBlock(0))
		f.at.Inodes, f.at.Bytes = tc.inodes, tc.total
		wantTotals(t, tc.what, f.mustEdit(t, tc.what, tc.changed), tc.wantInodes, tc.wantTotal)
	}

	// 8,192 files of 2^51 bytes are 2^64 bytes, which no 64-bit number holds.
	huge := with(vectorR2().raw, aRoot(maxData, maxData, 3, 0xff))
	f := makeFile(t, aBlock(0))
	var made, gone []inode.Changed
	for n := inode.Number(256); n < 256+8192; n++ {
		made = append(made, inode.Changed{Number: n, Raw: huge})
		gone = append(gone, inode.Changed{Number: n})
	}
	got := f.mustEdit(t, "2^64 bytes more", made)
	wantTotals(t, "2^64 bytes more", got, someInodes+8192, math.MaxInt64)
	f.splice(t, got.e, got.inodes, got.total)
	wantTotals(t, "2^64 bytes less", f.mustEdit(t, "2^64 bytes less", gone), someInodes, 0)
}

// TestEditBesideDamage covers test 18 of ADR 0065 §15.
func TestEditBesideDamage(t *testing.T) {
	flag := set(offFlags, 2, 1)
	blocks := []*inode.Block{aBlock(0), aBlock(1), aBlock(2)}
	blocks[0][0] = fileRaw(76, 6)
	blocks[0][5] = with(fileRaw(77, 7), flag)
	blocks[1][44] = with(fileRaw(78, 8), flag)
	f := makeFile(t, blocks...)
	next := fileRaw(9, 30)

	what := "another record of the block"
	got := f.mustEdit(t, what, []inode.Changed{{Number: 6, Raw: next}, {Number: 299, Raw: next}})
	want := map[uint64]*inode.Block{
		0: changedBlock(blocks[0], map[int]inode.Raw{6: next}),
		1: changedBlock(blocks[1], map[int]inode.Raw{43: next}),
	}
	wantEdit(t, what, got.e, 3, 3, want)
	wantTotals(t, what, got, someInodes+2, someBytes+60)

	for _, tc := range []struct {
		what    string
		changed []inode.Changed
		n       inode.Number
	}{
		{"a damaged record gets a sound one", []inode.Changed{{Number: 5, Raw: next}}, 5},
		{"a damaged record is removed", []inode.Changed{{Number: 5}}, 5},
		{"a damaged record beside a sound one", []inode.Changed{{Number: 2, Raw: next}, {Number: 300, Raw: next}}, 300},
		{"two damaged records", []inode.Changed{{Number: 5, Raw: next}, {Number: 300, Raw: next}}, 5},
	} {
		_, err := f.edit(t, context.Background(), tc.what, tc.changed)
		var re *inode.RecordError
		var be *inode.BlocksError
		if !errors.As(err, &re) || errors.As(err, &be) {
			t.Errorf("%s: Edit = %v, want a *RecordError and no *BlocksError (ADR 0065 §12)", tc.what, err)
			continue
		}
		if re.Number != tc.n || re.Rule != inode.RuleReserved || !errors.Is(err, inode.ErrDamaged) {
			t.Errorf("%s: Edit blames rule %v of record %d, want rule Reserved of record %d (ADR 0065 §12)", tc.what, re.Rule, re.Number,
				tc.n)
		}
	}

	what = "a damaged record, and a missing leaf"
	leaf := leafRef(blocks[2])
	f.fake.begin(func(_ context.Context, r block.Ref, _ int) error {
		if r == leaf {
			return missing(r)
		}
		return nil
	})
	_, err := f.edit(t, context.Background(), what, []inode.Changed{{Number: 5, Raw: next}, {Number: number(2, 5), Raw: next}})
	wantBlocksError(t, what, err, []uint64{2})
	if !errors.Is(err, block.ErrMissing) || errors.Is(err, inode.ErrDamaged) {
		t.Errorf("%s: Edit = %v, want one that matches block.ErrMissing and not inode.ErrDamaged (ADR 0065 §12)", what, err)
	}
	f.fake.wantIntact(t)
}

// TestEditRefuses covers test 26 of ADR 0065 §15: each ErrInvalid of §12.
func TestEditRefuses(t *testing.T) {
	next, root := fileRaw(9, 30), vectorR1().raw
	var free inode.Raw
	f := makeFile(t, aBlock(0), aBlock(1))
	none := noFile(t)
	for _, tc := range []struct {
		what    string
		f       *inodeFile
		changed []inode.Changed
	}{
		{"one number twice", f, []inode.Changed{{Number: 10, Raw: next}, {Number: 10, Raw: next}}},
		{"numbers that fall", f, []inode.Changed{{Number: 11, Raw: next}, {Number: 10, Raw: next}}},
		{"numbers that fall at the end", f, []inode.Changed{{Number: 2, Raw: next}, {Number: 300, Raw: next}, {Number: 299, Raw: next}}},
		{"number 0", f, []inode.Changed{{Number: 0, Raw: next}, {Number: 10, Raw: next}}},
		{"number 0 with a free record", f, []inode.Changed{{Number: 0, Raw: free}, {Number: 10, Raw: next}}},
		{"number 2^39", f, []inode.Changed{{Number: 10, Raw: next}, {Number: inode.MaxNumber + 1, Raw: next}}},
		{"number 2^39 with a free record", f, []inode.Changed{{Number: 10, Raw: next}, {Number: inode.MaxNumber + 1, Raw: free}}},
		{"number 2^56 + 10", f, []inode.Changed{{Number: 1<<56 + 10, Raw: next}}},
		{"number 2^64 - 1 with a free record", f, []inode.Changed{{Number: math.MaxUint64, Raw: free}}},
		{"a damaged Raw", f, []inode.Changed{{Number: 10, Raw: with(next, set(offFlags, 2, 1))}}},
		{"a damaged Raw after a sound one", f, []inode.Changed{{Number: 10, Raw: next}, {Number: 11, Raw: with(next, set(offMode, 2, 0xffff))}}},
		{"a damaged Raw past the end", f, []inode.Changed{{Number: 900, Raw: with(next, set(offType, 2, 0))}}},
		{"a directory that is its own parent", f, []inode.Changed{{Number: 5, Raw: with(root, set(offInline, 8, 5))}}},
		{"a file as record 1", f, []inode.Changed{{Number: 1, Raw: next}}},
		{"record 1 is removed", f, []inode.Changed{{Number: 1, Raw: free}}},
		{"no file, and nothing changed", none, nil},
		{"no file, and no record 1", none, []inode.Changed{{Number: 2, Raw: next}}},
		{"no file, and record 1 is removed", none, []inode.Changed{{Number: 1, Raw: free}, {Number: 2, Raw: next}}},
	} {
		tc.f.wantEditInvalid(t, tc.what, tc.changed)
	}
}

// TestEdit covers the other sentences of test 26 of ADR 0065 §15, and the size and
// the chunks of §12.
func TestEdit(t *testing.T) {
	next := fileRaw(9, 30)
	var free inode.Raw
	blocks := []*inode.Block{aBlock(0), nil, aBlock(2)}
	f := makeFile(t, blocks...)
	for _, tc := range []struct {
		what    string
		changed []inode.Changed
		size    uint64
		chunks  map[uint64]*inode.Block
		inodes  uint64
		total   uint64
		fetches bool
	}{
		{"nil", nil, 3, nil, someInodes, someBytes, false},
		{"nothing changed", []inode.Changed{}, 3, nil, someInodes, someBytes, false},
		{"free records past the end", []inode.Changed{{Number: number(3, 0)}, {Number: inode.MaxNumber}}, 3, nil, someInodes, someBytes,
			false},
		{"a new record in the next block, and a free one after it", []inode.Changed{{Number: number(3, 5), Raw: next}, {Number: number(9, 0)}},
			4, map[uint64]*inode.Block{3: changedBlock(new(inode.Block), map[int]inode.Raw{5: next})}, someInodes + 1, someBytes + 30, false},
		{"a new block with holes before it", []inode.Changed{{Number: number(9, 255), Raw: next}}, 10,
			map[uint64]*inode.Block{9: changedBlock(new(inode.Block), map[int]inode.Raw{255: next})}, someInodes + 1, someBytes + 30, false},
		{"the largest number", []inode.Changed{{Number: inode.MaxNumber, Raw: next}}, 1 << 31,
			map[uint64]*inode.Block{1<<31 - 1: changedBlock(new(inode.Block), map[int]inode.Raw{255: next})}, someInodes + 1, someBytes + 30,
			false},
		{"records that are equal", []inode.Changed{{Number: 1, Raw: blocks[0][1]}, {Number: 7, Raw: free}, {Number: 10, Raw: blocks[0][10]}},
			3, nil, someInodes, someBytes, true},
		{"equal records in one block, and a change in another", []inode.Changed{{Number: 10, Raw: blocks[0][10]},
			{Number: number(2, 10), Raw: blocks[2][10]}, {Number: number(2, 11), Raw: next}}, 3,
			map[uint64]*inode.Block{2: changedBlock(blocks[2], map[int]inode.Raw{11: next})}, someInodes, someBytes - 5000 + 30, true},
		{"a new record in a hole", []inode.Changed{{Number: number(1, 0), Raw: next}}, 3,
			map[uint64]*inode.Block{1: changedBlock(new(inode.Block), map[int]inode.Raw{0: next})}, someInodes + 1, someBytes + 30, true},
		{"the removal of a file", []inode.Changed{{Number: 11}}, 3,
			map[uint64]*inode.Block{0: changedBlock(blocks[0], map[int]inode.Raw{11: free})}, someInodes - 1, someBytes - 5000, true},
		{"the removal of a whole block", []inode.Changed{{Number: number(2, 10)}, {Number: number(2, 11)}}, 3,
			map[uint64]*inode.Block{2: new(inode.Block)}, someInodes - 2, someBytes - 5102, true},
		{"a file that becomes a symlink of another generation", []inode.Changed{{Number: 10, Raw: vectorR4().raw}}, 3,
			map[uint64]*inode.Block{0: changedBlock(blocks[0], map[int]inode.Raw{10: vectorR4().raw})}, someInodes, someBytes - 100 + 10,
			true},
	} {
		f.fake.begin(nil)
		got := f.mustEdit(t, tc.what, tc.changed)
		wantEdit(t, tc.what, got.e, 3, tc.size, tc.chunks)
		wantTotals(t, tc.what, got, tc.inodes, tc.total)
		if !tc.fetches {
			f.fake.wantFetches(t, tc.what, 0, 0)
		}
	}
	f.fake.wantIntact(t)
}

// TestEditOfTheFirstFile covers Edit from the zero FileRecord (ADR 0065 §12).
func TestEditOfTheFirstFile(t *testing.T) {
	root, next := vectorR1().raw, fileRaw(9, 30)
	f := noFile(t)
	got := f.mustEdit(t, "the root directory", []inode.Changed{{Number: 1, Raw: root}})
	first := changedBlock(new(inode.Block), map[int]inode.Raw{1: root})
	wantEdit(t, "the root directory", got.e, 0, 1, map[uint64]*inode.Block{0: first})
	wantTotals(t, "the root directory", got, 1, 0)

	got = f.mustEdit(t, "two blocks", []inode.Changed{{Number: 1, Raw: root}, {Number: number(4, 3), Raw: next}})
	wantEdit(t, "two blocks", got.e, 0, 5,
		map[uint64]*inode.Block{0: first, 4: changedBlock(new(inode.Block), map[int]inode.Raw{3: next})})
	wantTotals(t, "two blocks", got, 2, 30)
	f.fake.wantFetches(t, "no file", 0, 0)
}

// TestEditSharesNoMemory covers test 26 of ADR 0065 §15: a chunk is in memory that
// only the result holds.
func TestEditSharesNoMemory(t *testing.T) {
	next := fileRaw(9, 30)
	blocks := []*inode.Block{aBlock(0), aBlock(1)}
	f := makeFile(t, blocks...)
	changed := []inode.Changed{{Number: 5, Raw: next}, {Number: number(1, 5), Raw: next}, {Number: number(2, 5), Raw: next}}
	want := map[uint64]*inode.Block{
		0: changedBlock(blocks[0], map[int]inode.Raw{5: next}),
		1: changedBlock(blocks[1], map[int]inode.Raw{5: next}),
		2: changedBlock(new(inode.Block), map[int]inode.Raw{5: next}),
	}
	first, second := f.mustEdit(t, "first call", changed), f.mustEdit(t, "second call", changed)
	for i := range changed {
		changed[i] = inode.Changed{}
	}
	wantEdit(t, "after a change of the argument", first.e, 2, 3, want)
	for i, c := range first.e.Chunks {
		copy(c.Data, bytes.Repeat([]byte{0xee}, len(c.Data)))
		if i+1 < len(first.e.Chunks) && bytes.HasPrefix(first.e.Chunks[i+1].Data, []byte{0xee}) {
			t.Errorf("a change of chunk %d changes chunk %d too (ADR 0065 §12)", i, i+1)
		}
	}
	wantEdit(t, "after a change of the chunks of another call", second.e, 2, 3, want)
	f.wantBlock(t, "after a change of the chunks", 0, blocks[0])
	f.wantBlock(t, "after a change of the chunks", 1, blocks[1])
	f.fake.wantIntact(t)
}

// TestGrowthPastADamagedBlock covers test 28 of ADR 0065 §15.
func TestGrowthPastADamagedBlock(t *testing.T) {
	next := fileRaw(9, 30)
	f := makeFile(t, aBlock(0), aBlock(1), aBlock(2))
	last := leafRef(aBlock(2))
	f.fake.begin(func(_ context.Context, r block.Ref, _ int) error {
		if r == last {
			return damaged(r)
		}
		return nil
	})
	what := "a new block after a damaged one"
	got := f.mustEdit(t, what, []inode.Changed{{Number: number(3, 7), Raw: next}})
	added := changedBlock(new(inode.Block), map[int]inode.Raw{7: next})
	wantEdit(t, what, got.e, 3, 4, map[uint64]*inode.Block{3: added})
	f.splice(t, got.e, got.inodes, got.total)
	if n := f.fake.count(last); n != 0 {
		t.Errorf("%s: the old last block was fetched %d times, want never (ADR 0065 §15)", what, n)
	}
	f.wantBlock(t, what, 3, added)
	f.wantBlock(t, what, 1, aBlock(1))
}
