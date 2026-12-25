package volume_test

// Test 28 of ADR 0067 §13: RootDirectory over a sound directory, and over each row of its
// table in §12.

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"testing"

	"strata/internal/block"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
	"strata/internal/volume"
)

const rootPrefix = "the root directory cannot be read: "

// fakeBlocks is a tree.Blocks over a map. It counts the fetches.
type fakeBlocks struct {
	blocks  map[block.Ref][]byte
	fetches int
	err     error
}

func (b *fakeBlocks) Name(k seal.Kind, plaintext []byte) (block.Ref, error) {
	return block.Ref{Kind: k, Name: seal.Name(sha256.Sum256(plaintext))}, nil
}

func (b *fakeBlocks) Fetch(ctx context.Context, r block.Ref) ([]byte, error) {
	b.fetches++
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b.err != nil {
		return nil, b.err
	}
	plaintext, ok := b.blocks[r]
	if !ok {
		return nil, missing(r)
	}
	return plaintext, nil
}

func missing(r block.Ref) error {
	return &block.Error{Op: "fetch", Ref: r, Err: block.ErrMissing}
}

// rootFile is an inode file of one block that holds record 1.
type rootFile struct {
	blocks *fakeBlocks
	codec  inode.Codec
	file   *inode.File
	at     inode.FileRecord
	ref    block.Ref
}

func newRootFile(t *testing.T, one inode.Raw) *rootFile {
	t.Helper()
	layout, err := tree.DataLayout(maxChunk)
	if err != nil {
		t.Fatalf("DataLayout = %v, want nil (ADR 0064 §9)", err)
	}
	f := &rootFile{blocks: &fakeBlocks{blocks: make(map[block.Ref][]byte)}}
	if f.codec, err = inode.NewCodec(layout); err != nil {
		t.Fatalf("NewCodec = %v, want nil (ADR 0065 §12)", err)
	}
	if f.file, err = inode.NewFile(f.blocks, f.codec); err != nil {
		t.Fatalf("NewFile = %v, want nil (ADR 0065 §12)", err)
	}
	plaintext := make([]byte, 65_536)
	copy(plaintext[256:], one[:])
	f.ref, _ = f.blocks.Name(seal.KindInodeFile, plaintext)
	f.blocks.blocks[f.ref] = plaintext
	f.at = activeRoot(1)
	f.at.Tree.Name = f.ref.Name
	return f
}

// The vector R1 of ADR 0065 §15: the root directory.
func rootRaw() inode.Raw {
	var r inode.Raw
	binary.BigEndian.PutUint64(r[0:], 0x0102030405060708)
	binary.BigEndian.PutUint16(r[8:], 2)
	binary.BigEndian.PutUint16(r[10:], 0o755)
	binary.BigEndian.PutUint32(r[12:], 501)
	binary.BigEndian.PutUint32(r[16:], 20)
	binary.BigEndian.PutUint64(r[36:], 1)
	binary.BigEndian.PutUint64(r[44:], 2)
	binary.BigEndian.PutUint64(r[52:], 3)
	binary.BigEndian.PutUint64(r[96:], 4)
	binary.BigEndian.PutUint32(r[104:], 2)
	binary.BigEndian.PutUint64(r[108:], 9)
	binary.BigEndian.PutUint64(r[148:], 1)
	return r
}

func rootDirectory() inode.Record {
	var r inode.Record
	r.Generation = 0x0102030405060708
	r.Type = vfs.TypeDir
	r.Mode = 0o755
	r.UID = 501
	r.GID = 20
	r.ATime = 1
	r.MTime = 2
	r.CTime = 3
	r.BTime = 9
	r.Change = 4
	r.NLink = 2
	r.Parent = 1
	return r
}

// emptyFileRaw is a sound regular file of 0 bytes.
func emptyFileRaw() inode.Raw {
	var r inode.Raw
	binary.BigEndian.PutUint64(r[0:], 7)
	binary.BigEndian.PutUint16(r[8:], 1)
	binary.BigEndian.PutUint16(r[10:], 0o644)
	binary.BigEndian.PutUint64(r[96:], 1)
	binary.BigEndian.PutUint32(r[104:], 1)
	return r
}

// wantRootError checks the error of RootDirectory for f, and the zero Record beside it.
// reason is what follows the prefix of §12. An empty reason is not compared.
func (f *rootFile) wantRootError(t *testing.T, ctx context.Context, what, reason string) error {
	t.Helper()
	got, err := volume.RootDirectory(ctx, f.file, f.codec, f.at)
	if got != (inode.Record{}) {
		t.Errorf("%s: RootDirectory gives\n%+v beside the error %v, want the zero Record (ADR 0067 §12)", what, got, err)
	}
	if err == nil {
		t.Fatalf("%s: RootDirectory gives no error, want one (ADR 0067 §12)", what)
	}
	if reason != "" && err.Error() != rootPrefix+reason {
		t.Errorf("%s: RootDirectory says\n%q, want\n%q (ADR 0067 §12)", what, err, rootPrefix+reason)
	}
	return err
}

func TestRootDirectory(t *testing.T) {
	f := newRootFile(t, rootRaw())
	got, err := volume.RootDirectory(context.Background(), f.file, f.codec, f.at)
	if err != nil || got != rootDirectory() {
		t.Errorf("RootDirectory =\n%+v, %v, want\n%+v and nil (ADR 0067 §12)", got, err, rootDirectory())
	}
}

func TestRootDirectoryThatIsFree(t *testing.T) {
	const reason = "inode record 1 is free: damaged inode record"
	f := newRootFile(t, inode.Raw{})
	if err := f.wantRootError(t, context.Background(), "a free record 1", reason); !errors.Is(err, inode.ErrDamaged) {
		t.Errorf("a free record 1: the error %v does not match inode.ErrDamaged (ADR 0067 §12)", err)
	}

	// inode.File accepts the zero FileRecord, and reads every record of it as free.
	f.at = inode.FileRecord{}
	if err := f.wantRootError(t, context.Background(), "an inode file without a block", reason); !errors.Is(err, inode.ErrDamaged) {
		t.Errorf("an inode file without a block: the error %v does not match inode.ErrDamaged (ADR 0067 §12)", err)
	}
}

func TestRootDirectoryThatIsDamagedOrNoDirectory(t *testing.T) {
	flag := rootRaw()
	flag[61] = 1
	for _, tc := range []struct {
		what string
		raw  inode.Raw
		rule inode.Rule
	}{
		{"a flag", flag, inode.RuleReserved},
		{"a regular file", emptyFileRaw(), inode.RuleRoot},
	} {
		f := newRootFile(t, tc.raw)
		err := f.wantRootError(t, context.Background(), tc.what, "")
		var re *inode.RecordError
		if !errors.As(err, &re) || !errors.Is(err, inode.ErrDamaged) {
			t.Errorf("%s: RootDirectory = %v, want an *inode.RecordError that matches inode.ErrDamaged (ADR 0067 §12)", tc.what, err)
			continue
		}
		if re.Number != inode.Root || re.Rule != tc.rule {
			t.Errorf("%s: the *RecordError has rule %v of record %d, want %v of record 1 (ADR 0067 §12)", tc.what, re.Rule, re.Number, tc.rule)
		}
		if want := rootPrefix + re.Error(); err.Error() != want {
			t.Errorf("%s: RootDirectory says\n%q, want\n%q (ADR 0067 §12)", tc.what, err, want)
		}
	}
}

func TestRootDirectoryThatIsNewer(t *testing.T) {
	raw := rootRaw()
	raw[60] = 0x10
	f := newRootFile(t, raw)
	err := f.wantRootError(t, context.Background(), "a newer record 1",
		"inode record 1 has version 1, which this release of strata does not know")
	var ve *inode.VersionError
	if !errors.As(err, &ve) || *ve != (inode.VersionError{Number: 1, Version: 1}) {
		t.Errorf("a newer record 1: RootDirectory = %v, want the *inode.VersionError of record 1 and version 1 (ADR 0067 §12)", err)
	}
	if !errors.Is(err, seal.ErrNewer) || errors.Is(err, inode.ErrDamaged) {
		t.Errorf("a newer record 1: the error is %v, want one that matches seal.ErrNewer and not inode.ErrDamaged (ADR 0067 §3)", err)
	}
}

func TestRootDirectoryThatCannotBeFetched(t *testing.T) {
	f := newRootFile(t, rootRaw())
	delete(f.blocks.blocks, f.ref)
	if err := f.wantRootError(t, context.Background(), "a missing block", missing(f.ref).Error()); !errors.Is(err, block.ErrMissing) {
		t.Errorf("a missing block: the error %v does not match block.ErrMissing (ADR 0067 §12)", err)
	}

	f = newRootFile(t, rootRaw())
	f.blocks.err = &block.Error{Op: "fetch", Ref: f.ref, Err: errFailed}
	if err := f.wantRootError(t, context.Background(), "a failing store", f.blocks.err.Error()); !errors.Is(err, errFailed) {
		t.Errorf("a failing store: the error %v does not match that of the store (ADR 0067 §12)", err)
	}

	f = newRootFile(t, rootRaw())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.wantRootError(t, ctx, "an ended context", context.Canceled.Error()); !errors.Is(err, context.Canceled) {
		t.Errorf("an ended context: the error %v does not match context.Canceled (ADR 0067 §12)", err)
	}
}

// TestRootDirectoryArguments covers ADR 0067 §12: ErrInvalid as it is, for a nil File, a
// zero Codec, and a FileRecord that inode.File refuses.
func TestRootDirectoryArguments(t *testing.T) {
	for _, tc := range []struct {
		what   string
		change func(f *rootFile)
	}{
		{"a nil File", func(f *rootFile) { f.file = nil }},
		{"a zero Codec", func(f *rootFile) { f.codec = inode.Codec{} }},
		{"a nil File and a zero Codec", func(f *rootFile) { f.file, f.codec = nil, inode.Codec{} }},
		{"a size of 65,537", func(f *rootFile) { f.at.Tree.Size = 65_537 }},
		{"a depth of 4", func(f *rootFile) { f.at.Tree.Depth = 4 }},
		{"no name", func(f *rootFile) { f.at.Tree.Name = seal.Name{} }},
		{"a used of 0", func(f *rootFile) { f.at.Tree.Used = 0 }},
		{"0 inodes", func(f *rootFile) { f.at.Inodes = 0 }},
		{"256 inodes in one block", func(f *rootFile) { f.at.Inodes = 256 }},
		{"2^63 bytes", func(f *rootFile) { f.at.Bytes = 1 << 63 }},
	} {
		f := newRootFile(t, rootRaw())
		tc.change(f)
		got, err := volume.RootDirectory(context.Background(), f.file, f.codec, f.at)
		if err != volume.ErrInvalid || got != (inode.Record{}) {
			t.Errorf("%s: RootDirectory =\n%+v, %v, want the zero Record and ErrInvalid itself (ADR 0067 §12)", tc.what, got, err)
		}
		if f.blocks.fetches != 0 {
			t.Errorf("%s: RootDirectory fetched %d blocks, want none (ADR 0067 §12)", tc.what, f.blocks.fetches)
		}
	}
}
