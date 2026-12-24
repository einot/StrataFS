package inode_test

// Tests 14, 15, 16 and 19 of ADR 0065 §15: the inode file's own record (§3), and
// the reads of the inode file (§12). This file also has what the tests of Edit
// share: a fake of tree.Blocks, and files that Splice makes on it.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"

	"strata/internal/block"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
)

// blockSize is the length of a block of the inode file (ADR 0065 §1).
const blockSize = 65_536

// stored is a block of the fake. given is what every fetch returns, without a
// copy, as a cache would. want is a copy that nobody else has.
type stored struct{ given, want []byte }

// fetchHook runs in each fetch, outside the lock. nth is 1 for the first fetch of
// r. An error of it is what the fetch returns.
type fetchHook func(ctx context.Context, r block.Ref, nth int) error

// fakeBlocks is a tree.Blocks over a map. It caches nothing, so each fetch counts.
type fakeBlocks struct {
	mu     sync.Mutex
	blocks map[block.Ref]stored
	counts map[block.Ref]int
	hook   fetchHook
}

func refOf(k seal.Kind, plaintext []byte) block.Ref {
	return block.Ref{Kind: k, Name: seal.Name(sha256.Sum256(plaintext))}
}

func (f *fakeBlocks) Name(k seal.Kind, plaintext []byte) (block.Ref, error) {
	return refOf(k, plaintext), nil
}

func (f *fakeBlocks) Fetch(ctx context.Context, r block.Ref) ([]byte, error) {
	f.mu.Lock()
	f.counts[r]++
	nth, hook := f.counts[r], f.hook
	b, ok := f.blocks[r]
	f.mu.Unlock()
	if hook != nil {
		if err := hook(ctx, r, nth); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !ok {
		return nil, missing(r)
	}
	return b.given, nil
}

// put stores plaintext under r, whatever its true name is.
func (f *fakeBlocks) put(r block.Ref, plaintext []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blocks[r] = stored{bytes.Clone(plaintext), bytes.Clone(plaintext)}
}

// add stores plaintext under its true name.
func (f *fakeBlocks) add(k seal.Kind, plaintext []byte) block.Ref {
	r := refOf(k, plaintext)
	f.put(r, plaintext)
	return r
}

// begin forgets all fetches, and sets the hook for the next ones.
func (f *fakeBlocks) begin(hook fetchHook) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counts = make(map[block.Ref]int)
	f.hook = hook
}

// count is the number of fetches of r since begin.
func (f *fakeBlocks) count(r block.Ref) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counts[r]
}

// fetched is the number of fetches of nodes and of leaves since begin.
func (f *fakeBlocks) fetched() (nodes, leaves int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for r, n := range f.counts {
		if r.Kind == seal.KindIndirect {
			nodes += n
		} else {
			leaves += n
		}
	}
	return nodes, leaves
}

// wantFetches checks the number of fetches since begin.
func (f *fakeBlocks) wantFetches(t *testing.T, what string, nodes, leaves int) {
	t.Helper()
	if n, l := f.fetched(); n != nodes || l != leaves {
		t.Errorf("%s: %d nodes and %d leaves were fetched, want %d and %d (ADR 0065 §12)", what, n, l, nodes, leaves)
	}
}

// wantIntact checks that nobody wrote into a block that a fetch returned.
func (f *fakeBlocks) wantIntact(t *testing.T) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for r, b := range f.blocks {
		if !bytes.Equal(b.given, b.want) {
			t.Errorf("the block %v was changed in the memory that Fetch returned, which a cache can hold (ADR 0064 §6)", r)
		}
	}
}

// The errors of a fetch. A store failure matches no error value of internal/block.
func missing(r block.Ref) error {
	return &block.Error{Op: "fetch", Ref: r, Err: fmt.Errorf("%w: gone", block.ErrMissing)}
}

func damaged(r block.Ref) error {
	return &block.Error{Op: "fetch", Ref: r, Err: fmt.Errorf("%w: wrong bytes", block.ErrDamaged)}
}

func closed(r block.Ref) error {
	return &block.Error{Op: "fetch", Ref: r, Err: block.ErrClosed}
}

func storeFailure(r block.Ref) error {
	return &block.Error{Op: "fetch", Ref: r, Err: errors.New("the store answers 500")}
}

// blockBytes is the plaintext of a block.
func blockBytes(b *inode.Block) []byte {
	p := make([]byte, 0, blockSize)
	for i := range b {
		p = append(p, b[i][:]...)
	}
	return p
}

func leafRef(b *inode.Block) block.Ref {
	return refOf(seal.KindInodeFile, blockBytes(b))
}

// number is that of a record in a block.
func number(index uint64, record int) inode.Number {
	return inode.Number(index*256) + inode.Number(record)
}

// fileRaw is a sound file. used is from 1 to 5,000,000.
func fileRaw(generation, used uint64) inode.Raw {
	return with(vectorR2().raw, set(offGeneration, 8, generation), aRoot(5_000_000, used, 1, 0xff))
}

// aBlock is a block that differs from that of each other index. Record 10 is a
// file with a used of 100 + index, and record 11 one with 5,000. Block 0 also has
// the root directory.
func aBlock(index uint64) *inode.Block {
	var b inode.Block
	b[10] = fileRaw(1000+index, 100+index)
	b[11] = fileRaw(2000+index, 5000)
	if index == 0 {
		b[1] = vectorR1().raw
	}
	return &b
}

// inodeFile is an inode file on a fake.
type inodeFile struct {
	fake  *fakeBlocks
	file  *inode.File
	trees *tree.Trees
	at    inode.FileRecord
}

// noFile is an inode file without a block.
func noFile(t testing.TB) *inodeFile {
	t.Helper()
	fake := &fakeBlocks{blocks: make(map[block.Ref]stored), counts: make(map[block.Ref]int)}
	file, err := inode.NewFile(fake, newCodec(t))
	if err != nil {
		t.Fatalf("NewFile = %v, want nil (ADR 0065 §12)", err)
	}
	trees, err := tree.New(fake, tree.InodeFileLayout())
	if err != nil {
		t.Fatalf("tree.New = %v, want nil (ADR 0064 §10)", err)
	}
	return &inodeFile{fake: fake, file: file, trees: trees}
}

// The totals that makeFile gives each file. They are not those of its records,
// and Edit only takes the difference from them (ADR 0065 §3).
const (
	someInodes uint64 = 100
	someBytes  uint64 = 1_000_000_000
)

// makeFile is an inode file of these blocks. A nil one is a hole.
func makeFile(t testing.TB, blocks ...*inode.Block) *inodeFile {
	t.Helper()
	f := noFile(t)
	e := tree.Edit{Size: uint64(len(blocks)) * blockSize}
	for i, b := range blocks {
		if b != nil {
			e.Chunks = append(e.Chunks, tree.Chunk{Index: uint64(i), Data: blockBytes(b)})
		}
	}
	f.splice(t, e, someInodes, someBytes)
	f.fake.begin(nil)
	return f
}

// splice makes the new tree of e, checks it, stores it, and takes it with the new
// totals as the file's record.
func (f *inodeFile) splice(t testing.TB, e tree.Edit, inodes, total uint64) {
	t.Helper()
	ctx := context.Background()
	root, blocks, err := f.trees.Splice(ctx, f.at.Tree, e)
	if err != nil {
		t.Fatalf("Splice of an Edit with Keep %d, Size %d and %d chunks = %v, want nil (ADR 0064 §6)", e.Keep, e.Size, len(e.Chunks), err)
	}
	if err := f.trees.Check(ctx, f.at.Tree, e, root, blocks); err != nil {
		t.Fatalf("Check of an Edit with Keep %d, Size %d and %d chunks = %v, want nil (ADR 0064 §6)", e.Keep, e.Size, len(e.Chunks), err)
	}
	for _, b := range blocks {
		f.fake.put(b.Ref, b.Plaintext)
	}
	f.at = inode.FileRecord{Tree: root, Inodes: inodes, Bytes: total}
}

// node is the Ref of the top node.
func (f *inodeFile) node() block.Ref {
	return block.Ref{Kind: seal.KindIndirect, Name: f.at.Tree.Name}
}

// wantRead checks what Read gives.
func (f *inodeFile) wantRead(t *testing.T, what string, n inode.Number, want inode.Raw) {
	t.Helper()
	got, err := f.file.Read(context.Background(), f.at, n)
	if err != nil || got != want {
		t.Errorf("%s: Read of %d: error %v, %s (ADR 0065 §12)", what, n, err, diff(got, want))
	}
}

// wantBlock checks what ReadBlock gives, and returns it.
func (f *inodeFile) wantBlock(t *testing.T, what string, index uint64, want *inode.Block) *inode.Block {
	t.Helper()
	got, err := f.file.ReadBlock(context.Background(), f.at, index)
	if err != nil || got == nil {
		t.Errorf("%s: ReadBlock of %d = %p, %v, want a block and nil (ADR 0065 §12)", what, index, got, err)
		return nil
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("%s: ReadBlock of %d, record %d: %s (ADR 0065 §12)", what, index, i, diff(got[i], want[i]))
			break
		}
	}
	return got
}

// vectorF1 is the vector of ADR 0065 §15 for the inode file's own record.
func vectorF1() (inode.Raw, inode.FileRecord) {
	var r inode.FileRecord
	r.Tree.Size = 196_608
	r.Tree.Used = 131_072
	r.Tree.Depth = 1
	r.Tree.Name = seal.Name{
		0x40, 0x41, 0x42, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48, 0x49, 0x4a, 0x4b, 0x4c, 0x4d, 0x4e, 0x4f,
		0x50, 0x51, 0x52, 0x53, 0x54, 0x55, 0x56, 0x57, 0x58, 0x59, 0x5a, 0x5b, 0x5c, 0x5d, 0x5e, 0x5f,
	}
	r.Inodes = 300
	r.Bytes = 3_145_738
	return rawOf(
		piece{8, "01 00"},
		piece{20, "00 00 00 00 00 03 00 00"},
		piece{28, "00 00 00 00 00 02 00 00"},
		piece{60, "00 00 00 01"},
		piece{64, "40 41 42 43 44 45 46 47 48 49 4a 4b 4c 4d 4e 4f"},
		piece{80, "50 51 52 53 54 55 56 57 58 59 5a 5b 5c 5d 5e 5f"},
		piece{148, "00 00 00 00 00 00 01 2c"},
		piece{156, "00 00 00 00 00 30 00 0a"},
	), r
}

// wantFileDamaged checks that DecodeFile refuses raw by this rule, and returns
// the Err of the *RecordError.
func wantFileDamaged(t *testing.T, what string, raw inode.Raw, rule inode.Rule) error {
	t.Helper()
	given := raw
	got, err := inode.DecodeFile(&given)
	var re *inode.RecordError
	if !errors.As(err, &re) {
		t.Errorf("%s: DecodeFile = %v, want a *RecordError with rule %v (ADR 0065 §3)", what, err, rule)
		return nil
	}
	if re.Rule != rule || re.Number != 0 {
		t.Errorf("%s: DecodeFile blames rule %v of record %d, want rule %v of record 0 (ADR 0065 §3, §12)", what, re.Rule, re.Number, rule)
	}
	if !errors.Is(err, inode.ErrDamaged) {
		t.Errorf("%s: the error %v does not match ErrDamaged (ADR 0065 §12)", what, err)
	}
	if re.Err != nil && re.Rule != inode.RuleFileTree {
		t.Errorf("%s: Err with rule %v is %v, want nil (ADR 0065 §12)", what, re.Rule, re.Err)
	}
	if got != (inode.FileRecord{}) {
		t.Errorf("%s: DecodeFile gives %+v beside the error, want the zero FileRecord (ADR 0065 §12)", what, got)
	}
	if given != raw {
		t.Errorf("%s: DecodeFile changed the bytes: %s", what, diff(given, raw))
	}
	return re.Err
}

// TestFileRecordBothWays covers test 14 of ADR 0065 §15: F1, and the sound side
// of each limit of §3.
func TestFileRecordBothWays(t *testing.T) {
	f1, record := vectorF1()
	got, err := inode.DecodeFile(&f1)
	if err != nil || got != record {
		t.Errorf("DecodeFile of F1 = %+v, %v, want %+v, nil (ADR 0065 §15)", got, err, record)
	}
	inodes := func(n uint64) edit { return set(offInline, 8, n) }
	for _, tc := range []struct {
		what string
		raw  inode.Raw
	}{
		{"F1", f1},
		{"one block", with(f1, aRoot(65_536, 65_536, 0, 0xff), inodes(255))},
		{"the largest size", with(f1, aRoot(1<<47, 1<<47, 3, 0xff), inodes(1<<39-1))},
		{"1 inode", with(f1, inodes(1))},
		{"767 inodes in three blocks", with(f1, inodes(767))},
		{"0 bytes", with(f1, set(offMark, 8, 0))},
		{"2^63 - 1 bytes", with(f1, set(offMark, 8, math.MaxInt64))},
	} {
		raw := tc.raw
		r, err := inode.DecodeFile(&raw)
		if err != nil {
			t.Errorf("%s: DecodeFile = %v, want nil (ADR 0065 §3)", tc.what, err)
			continue
		}
		if back, err := r.Encode(); err != nil || back != tc.raw {
			t.Errorf("%s: Encode after DecodeFile: error %v, %s (ADR 0065 §3)", tc.what, err, diff(back, tc.raw))
		}
	}
}

// TestDecodeFileRules covers test 14 of ADR 0065 §15: one fault, and its rule.
func TestDecodeFileRules(t *testing.T) {
	f1, _ := vectorF1()
	for _, tc := range []struct {
		what string
		raw  inode.Raw
		rule inode.Rule
	}{
		{"256 zero bytes", inode.Raw{}, inode.RuleFileType},
		{"type 0", with(f1, set(offType, 2, 0)), inode.RuleFileType},
		{"type 1", with(f1, set(offType, 2, 1)), inode.RuleFileType},
		{"type 0x0101", with(f1, set(offType, 2, 0x0101)), inode.RuleFileType},
		{"type 0x0200", with(f1, set(offType, 2, 0x0200)), inode.RuleFileType},
		{"R1", vectorR1().raw, inode.RuleFileType},
		{"R2", vectorR2().raw, inode.RuleFileType},
		{"R3", vectorR3().raw, inode.RuleFileType},
		{"R4", vectorR4().raw, inode.RuleFileType},

		{"size 0", with(f1, set(offSize, 8, 0)), inode.RuleFileSize},
		{"size 256", with(f1, set(offSize, 8, 256)), inode.RuleFileSize},
		{"size 65535", with(f1, set(offSize, 8, 65_535)), inode.RuleFileSize},
		{"size 196609", with(f1, set(offSize, 8, 196_609)), inode.RuleFileSize},
		{"size 2^47 + 65536", with(f1, set(offSize, 8, 1<<47+65_536)), inode.RuleFileSize},
		{"size 2^64 - 65536", with(f1, set(offSize, 8, math.MaxUint64-65_535)), inode.RuleFileSize},

		{"0 inodes", with(f1, set(offInline, 8, 0)), inode.RuleFileInodes},
		{"768 inodes in three blocks", with(f1, set(offInline, 8, 768)), inode.RuleFileInodes},
		{"2^64 - 1 inodes", with(f1, set(offInline, 8, math.MaxUint64)), inode.RuleFileInodes},
		{"2^63 bytes", with(f1, set(offMark, 8, 1<<63)), inode.RuleFileBytes},
		{"2^64 - 1 bytes", with(f1, set(offMark, 8, math.MaxUint64)), inode.RuleFileBytes},
	} {
		wantFileDamaged(t, tc.what, tc.raw, tc.rule)
	}

	// Every byte of the fields of FileZero, alone. The upper 4 bits of the first byte
	// of flags are the version (ADR 0067 §3), so that byte gets another bit.
	for _, field := range []struct {
		what      string
		off, size int
	}{
		{"generation", offGeneration, 8},
		{"mode", offMode, 2},
		{"uid", offUID, 4},
		{"gid", offGID, 4},
		{"atime", offATime, 8},
		{"mtime", offMTime, 8},
		{"ctime", offCTime, 8},
		{"flags", offFlags, 2},
		{"change", offChange, 8},
		{"nlink", offNLink, 4},
		{"btime", offBTime, 8},
		{"attrs", offAttrs, 32},
		{"inline from byte 16", offInline + 16, 92},
	} {
		for i := range field.size {
			what := fmt.Sprintf("byte %d of %s", i, field.what)
			bit := uint64(0x80)
			if field.off+i == offFlags {
				bit = 0x08
			}
			wantFileDamaged(t, what, with(f1, set(field.off+i, 1, bit)), inode.RuleFileZero)
		}
	}
}

// TestDecodeFileRuleFileTree covers test 14 of ADR 0065 §15: Err is the error of
// CheckRoot, or nil if only used is 0.
func TestDecodeFileRuleFileTree(t *testing.T) {
	f1, _ := vectorF1()
	for _, tc := range []struct {
		what string
		raw  inode.Raw
		rule tree.Rule
	}{
		{"depth 4", with(f1, set(offDepth, 2, 4)), tree.RuleRootDepth},
		{"depth 1 without a root", with(f1, fill(offRoot, 32, 0)), tree.RuleRootShape},
		{"three blocks as one chunk", with(f1, aRoot(196_608, 196_608, 0, 0xff)), tree.RuleRootShape},
		{"used 0 in a tree", with(f1, set(offUsed, 8, 0)), tree.RuleRootUsed},
		{"used above the size", with(f1, set(offUsed, 8, 196_609)), tree.RuleRootUsed},
	} {
		err := wantFileDamaged(t, tc.what, tc.raw, inode.RuleFileTree)
		var me *tree.MalformedError
		if !errors.As(err, &me) || me.Rule != tc.rule {
			t.Errorf("%s: Err of the *RecordError is %v, want the *tree.MalformedError of CheckRoot with rule %v (ADR 0065 §12)", tc.what,
				err, tc.rule)
		}
	}
	what := "a hole, whose used is 0"
	if err := wantFileDamaged(t, what, with(f1, aRoot(196_608, 0, 0, 0)), inode.RuleFileTree); err != nil {
		t.Errorf("%s: Err of the *RecordError is %v, want nil, since CheckRoot accepts it (ADR 0065 §12)", what, err)
	}
}

// TestDecodeFileNamesTheFirstFault covers test 14 of ADR 0065 §15 for two faults.
func TestDecodeFileNamesTheFirstFault(t *testing.T) {
	f1, _ := vectorF1()
	faults := []struct {
		rule inode.Rule
		edit edit
	}{
		{inode.RuleFileType, set(offType, 2, 1)},
		{inode.RuleFileZero, set(offChange, 8, 1)},
		{inode.RuleFileSize, set(offSize, 8, 196_609)},
		{inode.RuleFileTree, set(offDepth, 2, 4)},
		{inode.RuleFileInodes, set(offInline, 8, 0)},
		{inode.RuleFileBytes, set(offMark, 8, 1<<63)},
	}
	for i, first := range faults {
		wantFileDamaged(t, fmt.Sprintf("%v alone", first.rule), with(f1, first.edit), first.rule)
		for _, second := range faults[i+1:] {
			what := fmt.Sprintf("%v and %v", first.rule, second.rule)
			wantFileDamaged(t, what, with(f1, second.edit, first.edit), first.rule)
		}
	}
}

// badFileRecords are FileRecords that Encode refuses. None is the zero one.
func badFileRecords() map[string]inode.FileRecord {
	bad := make(map[string]inode.FileRecord)
	add := func(what string, change func(r *inode.FileRecord)) {
		_, r := vectorF1()
		change(&r)
		bad[what] = r
	}
	add("size 0", func(r *inode.FileRecord) { r.Tree.Size = 0 })
	add("size 196609", func(r *inode.FileRecord) { r.Tree.Size = 196_609 })
	add("size 2^47 + 65536", func(r *inode.FileRecord) { r.Tree.Size = 1<<47 + 65_536 })
	add("depth 4", func(r *inode.FileRecord) { r.Tree.Depth = 4 })
	add("depth 0x10001", func(r *inode.FileRecord) { r.Tree.Depth = 0x10001 })
	add("no root", func(r *inode.FileRecord) { r.Tree.Name = seal.Name{} })
	add("used 0", func(r *inode.FileRecord) { r.Tree.Used = 0 })
	add("used above the size", func(r *inode.FileRecord) { r.Tree.Used = 196_609 })
	add("a hole", func(r *inode.FileRecord) { r.Tree = tree.Root{Size: 196_608} })
	add("0 inodes", func(r *inode.FileRecord) { r.Inodes = 0 })
	add("768 inodes", func(r *inode.FileRecord) { r.Inodes = 768 })
	add("2^63 bytes", func(r *inode.FileRecord) { r.Bytes = 1 << 63 })
	add("byte 0 of Inline", func(r *inode.FileRecord) { r.Tree.Inline[0] = 1 })
	add("byte 7 of Inline", func(r *inode.FileRecord) { r.Tree.Inline[7] = 1 })
	add("byte 107 of Inline", func(r *inode.FileRecord) { r.Tree.Inline[107] = 1 })
	add("only totals", func(r *inode.FileRecord) { r.Tree = tree.Root{} })
	return bad
}

// TestFileRecordEncodeRefuses covers test 14 of ADR 0065 §15 for Encode.
func TestFileRecordEncodeRefuses(t *testing.T) {
	bad := badFileRecords()
	bad["the zero FileRecord"] = inode.FileRecord{}
	for what, r := range bad {
		raw, err := r.Encode()
		if !errors.Is(err, inode.ErrInvalid) || errors.Is(err, inode.ErrDamaged) {
			t.Errorf("%s: Encode = %v, want ErrInvalid, and not ErrDamaged (ADR 0065 §12)", what, err)
		}
		if raw != (inode.Raw{}) {
			t.Errorf("%s: Encode gives a Raw that is not zero beside the error %v (ADR 0065 §12)", what, err)
		}
	}
}

// TestJudgeRefusesTheFileRecord covers test 14 of ADR 0065 §15: the two kinds of
// record are never taken for each other. TestDecodeFileRules has the other way.
func TestJudgeRefusesTheFileRecord(t *testing.T) {
	c := newCodec(t)
	_, record := vectorF1()
	raw, err := record.Encode()
	if err != nil {
		t.Fatalf("Encode of F1 = %v, want nil (ADR 0065 §15)", err)
	}
	wantDamaged(t, c, "F1", 0, raw, inode.RuleZero)
	wantDamaged(t, c, "F1", 1, raw, inode.RuleType)
	wantDamaged(t, c, "F1", 700, raw, inode.RuleType)
}

// checkDecodeFile checks what holds for any bytes, and says if they are sound. The
// bytes say if a *VersionError is due, and with which version (ADR 0067 §3).
func checkDecodeFile(t *testing.T, raw inode.Raw) bool {
	t.Helper()
	if version := versionIn(raw); version != 0 {
		wantNewerFile(t, "a newer record", raw, version)
		if t.Failed() {
			t.Fatalf("DecodeFile does not judge the version of these bytes as ADR 0067 §3 says\n% x", raw)
		}
		return false
	}
	given := raw
	r, err := inode.DecodeFile(&given)
	if given != raw {
		t.Fatalf("DecodeFile changed the bytes: %s", diff(given, raw))
	}
	if err != nil {
		var re *inode.RecordError
		if !errors.As(err, &re) || re.Number != 0 || re.Rule < inode.RuleFileType || re.Rule > inode.RuleFileBytes {
			t.Fatalf("DecodeFile = %v, want a *RecordError with number 0 and a rule of ADR 0065 §3\n% x", err, raw)
		}
		if r != (inode.FileRecord{}) {
			t.Fatalf("DecodeFile gives %+v beside the error %v, want the zero FileRecord (ADR 0065 §12)\n% x", r, err, raw)
		}
		return false
	}
	if back, err := r.Encode(); err != nil || back != raw {
		t.Fatalf("Encode after DecodeFile: error %v, %s (ADR 0065 §3)\n% x", err, diff(back, raw), raw)
	}
	return true
}

// FuzzDecodeFile covers test 19 of ADR 0065 §15.
func FuzzDecodeFile(f *testing.F) {
	f1, _ := vectorF1()
	newer := with(f1, ofVersion(1))
	f.Add(f1[:])
	f.Add(newer[:])
	f.Add(make([]byte, inode.Size))
	for _, v := range vectors() {
		f.Add(v.raw[:])
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		var raw inode.Raw
		copy(raw[:], b)
		checkDecodeFile(t, raw)
	})
}

// TestDecodeFileOfChangedRecords makes the checks of FuzzDecodeFile on F1 with
// other bytes in its fields.
func TestDecodeFileOfChangedRecords(t *testing.T) {
	f1, _ := vectorF1()
	rng := rand.New(rand.NewPCG(65, 19))
	const rounds = 20_000
	sound := 0
	for range rounds {
		raw := f1
		for range 1 + rng.IntN(3) {
			raw[rng.IntN(len(raw))] ^= 1 << rng.IntN(8)
		}
		if checkDecodeFile(t, raw) {
			sound++
		}
	}
	if sound < rounds/100 || sound > rounds-rounds/100 {
		t.Errorf("%d of %d changed records were sound: this test then shows too little", sound, rounds)
	}
}

// TestNewFile covers ADR 0065 §12: a nil Blocks and the zero Codec are refused.
func TestNewFile(t *testing.T) {
	if f, err := inode.NewFile(nil, newCodec(t)); f != nil || !errors.Is(err, inode.ErrInvalid) {
		t.Errorf("NewFile of a nil Blocks = %p, %v, want nil, ErrInvalid (ADR 0065 §12)", f, err)
	}
	if f, err := inode.NewFile(noFile(t).fake, inode.Codec{}); f != nil || !errors.Is(err, inode.ErrInvalid) {
		t.Errorf("NewFile of the zero Codec = %p, %v, want nil, ErrInvalid (ADR 0065 §12)", f, err)
	}
}

// TestReads covers test 15 of ADR 0065 §15: records as they are, holes, and what
// is past the end.
func TestReads(t *testing.T) {
	first, last := aBlock(0), aBlock(2)
	first[0] = fileRaw(77, 7)
	first[5] = with(fileRaw(78, 8), set(offFlags, 2, 1))
	last[255] = fileRaw(79, 9)
	f := makeFile(t, first, nil, last)
	var free inode.Raw
	var hole inode.Block

	f.wantRead(t, "the root directory", 1, vectorR1().raw)
	f.wantRead(t, "a record 0 that is not zero", 0, first[0])
	f.wantRead(t, "a damaged record", 5, first[5])
	f.wantRead(t, "a free record", 7, free)
	f.wantRead(t, "a file", 10, first[10])
	f.wantRead(t, "a record of the last block", number(2, 11), last[11])
	f.wantRead(t, "the last record", number(2, 255), last[255])
	f.fake.begin(nil)
	f.wantBlock(t, "the first block", 0, first)
	f.wantBlock(t, "the last block", 2, last)
	f.fake.wantFetches(t, "two blocks", 2, 2)

	f.fake.begin(nil)
	f.wantRead(t, "a hole", number(1, 0), free)
	f.wantRead(t, "a hole", number(1, 255), free)
	f.wantBlock(t, "a hole", 1, &hole)
	if _, leaves := f.fake.fetched(); leaves != 0 {
		t.Errorf("reads of a hole fetched %d leaves, want 0 (ADR 0065 §15)", leaves)
	}

	for _, g := range []struct {
		what string
		f    *inodeFile
		n    inode.Number
	}{
		{"past the end", f, number(3, 0)},
		{"the zero FileRecord", noFile(t), 0},
		{"the zero FileRecord", noFile(t), 1},
	} {
		g.f.fake.begin(nil)
		for _, n := range []inode.Number{g.n, number(3, 1), number(1_000_000, 9), inode.MaxNumber} {
			g.f.wantRead(t, g.what, n, free)
			g.f.wantBlock(t, g.what, uint64(n)/256, &hole)
		}
		g.f.fake.wantFetches(t, g.what, 0, 0)
	}
}

// TestReadBlockGivesItsMemory covers ADR 0065 §12: the caller owns the *Block.
func TestReadBlockGivesItsMemory(t *testing.T) {
	f := makeFile(t, aBlock(0), nil)
	for _, tc := range []struct {
		index uint64
		want  *inode.Block
	}{{0, aBlock(0)}, {1, new(inode.Block)}, {2, new(inode.Block)}} {
		got := f.wantBlock(t, "before a change", tc.index, tc.want)
		if got == nil {
			continue
		}
		for i := range got {
			got[i] = fileRaw(1, 1)
		}
		f.wantBlock(t, "after a change of the block of an earlier read", tc.index, tc.want)
	}
	f.fake.wantIntact(t)
}

// wantReadError checks that Read and ReadBlock give exactly err and nothing else.
func (f *inodeFile) wantReadError(t *testing.T, what string, ctx context.Context, n inode.Number, want error) {
	t.Helper()
	if raw, err := f.file.Read(ctx, f.at, n); err != want || raw != (inode.Raw{}) {
		t.Errorf("%s: Read of %d = %v, and a Raw that is zero: %v, want %v unchanged and true (ADR 0065 §12)", what, n, err,
			raw == (inode.Raw{}), want)
	}
	if b, err := f.file.ReadBlock(ctx, f.at, uint64(n)/256); err != want || b != nil {
		t.Errorf("%s: ReadBlock of %d = %p, %v, want nil and %v unchanged (ADR 0065 §12)", what, uint64(n)/256, b, err, want)
	}
}

// TestReadErrors covers ADR 0065 §12: an error of ReadAt comes back unchanged,
// and a read that needs no block succeeds also after ctx has ended.
func TestReadErrors(t *testing.T) {
	f := makeFile(t, aBlock(0), nil, aBlock(2))
	leaf := leafRef(aBlock(2))
	for _, tc := range []struct {
		what string
		r    block.Ref
		err  error
	}{
		{"a store failure of the node", f.node(), storeFailure(f.node())},
		{"a missing leaf", leaf, missing(leaf)},
		{"a damaged leaf", leaf, damaged(leaf)},
		{"a closed layer", f.node(), closed(f.node())},
	} {
		f.fake.begin(func(_ context.Context, r block.Ref, _ int) error {
			if r == tc.r {
				return tc.err
			}
			return nil
		})
		f.wantReadError(t, tc.what, context.Background(), number(2, 10), tc.err)
	}

	ended, cancel := context.WithCancel(context.Background())
	cancel()
	f.fake.begin(nil)
	f.wantReadError(t, "ctx has ended", ended, 1, context.Canceled)
	f.fake.begin(nil)
	if raw, err := f.file.Read(ended, f.at, number(3, 0)); err != nil || raw != (inode.Raw{}) {
		t.Errorf("Read past the end after ctx has ended: error %v, want nil and a zero Raw (ADR 0065 §12)", err)
	}
	if b, err := f.file.ReadBlock(ended, f.at, 3); err != nil || b == nil || *b != (inode.Block{}) {
		t.Errorf("ReadBlock past the end after ctx has ended = %p, %v, want a block of zeros and nil (ADR 0065 §12)", b, err)
	}
}

// TestFree covers test 15 of ADR 0065 §15, and the bits of a Mask (§12).
func TestFree(t *testing.T) {
	var b inode.Block
	for i := range b {
		b[i] = fileRaw(uint64(i)+1, 1)
	}
	// Damaged, so not free: only its last byte is not zero.
	b[9] = with(inode.Raw{}, set(255, 1, 1))
	for _, i := range []int{0, 1, 63, 64, 130, 255} {
		b[i] = inode.Raw{}
	}
	used := b
	used[0] = fileRaw(1, 1)
	rest := inode.Mask{1<<1 | 1<<63, 1, 1 << 2, 1 << 63}
	all := rest
	all[0] |= 1
	for _, tc := range []struct {
		what  string
		b     *inode.Block
		index uint64
		want  inode.Mask
	}{
		{"free records 0 and 1 in block 0", &b, 0, rest},
		{"free records 0 and 1 in block 1", &b, 1, all},
		{"free records 0 and 1 in a block above every number", &b, math.MaxUint64, all},
		{"a record 0 that is not zero in block 0", &used, 0, rest},
		{"a record 0 that is not zero in block 1", &used, 1, rest},
		{"a block of zeros as block 0", new(inode.Block), 0,
			inode.Mask{math.MaxUint64 - 1, math.MaxUint64, math.MaxUint64, math.MaxUint64}},
		{"a block of zeros as block 7", new(inode.Block), 7,
			inode.Mask{math.MaxUint64, math.MaxUint64, math.MaxUint64, math.MaxUint64}},
	} {
		if got := tc.b.Free(tc.index); got != tc.want {
			t.Errorf("%s: Free(%d) = %#x, want %#x (ADR 0065 §12)", tc.what, tc.index, got, tc.want)
		}
	}
}

// wantReadInvalid checks that a read is refused before any fetch.
func (f *inodeFile) wantReadInvalid(t *testing.T, what string, at inode.FileRecord, n inode.Number, index uint64) {
	t.Helper()
	f.fake.begin(nil)
	if raw, err := f.file.Read(context.Background(), at, n); !errors.Is(err, inode.ErrInvalid) || raw != (inode.Raw{}) {
		t.Errorf("%s: Read of %d = %v, want ErrInvalid and a zero Raw (ADR 0065 §12)", what, n, err)
	}
	if b, err := f.file.ReadBlock(context.Background(), at, index); !errors.Is(err, inode.ErrInvalid) || b != nil {
		t.Errorf("%s: ReadBlock of %d = %p, %v, want nil, ErrInvalid (ADR 0065 §12)", what, index, b, err)
	}
	f.fake.wantFetches(t, what, 0, 0)
}

// TestInvalidReads covers test 16 of ADR 0065 §15.
func TestInvalidReads(t *testing.T) {
	f := makeFile(t, aBlock(0), aBlock(1), aBlock(2))
	for _, tc := range []struct {
		n     inode.Number
		index uint64
	}{
		{inode.MaxNumber + 1, 1 << 31},
		{1<<56 + 1, 1<<48 + 1},
		{math.MaxUint64, math.MaxUint64},
	} {
		f.wantReadInvalid(t, "a number above the largest", f.at, tc.n, tc.index)
		f.wantReadInvalid(t, "a number above the largest, in the zero FileRecord", inode.FileRecord{}, tc.n, tc.index)
	}
	for what, at := range badFileRecords() {
		f.wantReadInvalid(t, what, at, 1, 0)
		f.wantReadInvalid(t, what+", past the end", at, inode.MaxNumber, 1<<31-1)
		f.at = at
		f.wantEditInvalid(t, what, []inode.Changed{{Number: 10, Raw: fileRaw(1, 1)}})
		f.wantEditInvalid(t, what+", and nothing changed", nil)
	}
}

// TestNodeAsABlock covers test 19 of ADR 0065 §15: a full node of level 0, read as
// a block of the inode file. No record is used or free. A part whose byte 60 says a
// version is newer, and every other one is damaged (ADR 0067 §3).
func TestNodeAsABlock(t *testing.T) {
	c := newCodec(t)
	entries := make([]tree.Entry, tree.LeafEntries)
	for i := range entries {
		entries[i] = tree.Entry{Name: seal.Name(sha256.Sum256([]byte{byte(i), byte(i >> 8)})), Span: blockSize}
	}
	node, err := tree.EncodeNode(0, entries)
	if err != nil || len(node) != blockSize {
		t.Fatalf("EncodeNode of %d leaves gives %d bytes and %v, want 65536 and nil (ADR 0064 §1)", len(entries), len(node), err)
	}
	f := noFile(t)
	f.splice(t, tree.Edit{Size: 2 * blockSize, Chunks: []tree.Chunk{{Index: 0, Data: node}, {Index: 1, Data: slices.Clone(node)}}},
		someInodes, someBytes)
	for index := range uint64(2) {
		b, err := f.file.ReadBlock(context.Background(), f.at, index)
		if err != nil {
			t.Fatalf("ReadBlock of %d = %v, want nil, since it judges no record (ADR 0065 §12)", index, err)
		}
		if !bytes.Equal(blockBytes(b), node) {
			t.Errorf("ReadBlock of %d does not give the bytes of the node (ADR 0065 §12)", index)
		}
		for i := range b {
			want := inode.StateDamaged
			if versionIn(b[i]) != 0 {
				want = inode.StateNewer
			}
			if state, _, err := c.Judge(number(index, i), &b[i]); state != want {
				t.Errorf("a part of a node as record %d is %v, %v, want %v (ADR 0065 §2, ADR 0067 §3)", number(index, i), state, err, want)
			}
		}
	}
}
