package volume

// The vector V6 of ADR 0067 §13, for test 17: the first block of a new inode file and the
// active root that names it (§6, step 7), with R1 of ADR 0065 §15 as record 1. Also what
// isStartBlock says of such a block, for test 18. It is written from the ADR, without
// reading the code.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"strata/internal/block"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// v6Blocks names a block by SHA-256, or with a key by HMAC-SHA-256. It fetches none.
type v6Blocks struct {
	t   *testing.T
	key []byte
	err error
}

func (b v6Blocks) Name(k seal.Kind, plaintext []byte) (block.Ref, error) {
	if b.err != nil {
		return block.Ref{}, b.err
	}
	h := sha256.New()
	if b.key != nil {
		h = hmac.New(sha256.New, b.key)
	}
	h.Write(plaintext)
	return block.Ref{Kind: k, Name: seal.Name(h.Sum(nil))}, nil
}

func (b v6Blocks) Fetch(context.Context, block.Ref) ([]byte, error) {
	b.t.Error("firstBlock fetches a block, want none (ADR 0067 §6)")
	return nil, errors.New("this test has no block to fetch")
}

func v6Bytes(t *testing.T, digits string) []byte {
	t.Helper()
	b, err := hex.DecodeString(digits)
	if err != nil || len(b) != 32 {
		t.Fatalf("%q has %d bytes, %v, want 32", digits, len(b), err)
	}
	return b
}

func v6Codec(t *testing.T) inode.Codec {
	t.Helper()
	layout, err := tree.DataLayout(1_048_576)
	if err != nil {
		t.Fatalf("DataLayout = %v, want nil (ADR 0064 §9)", err)
	}
	c, err := inode.NewCodec(layout)
	if err != nil {
		t.Fatalf("NewCodec = %v, want nil (ADR 0065 §12)", err)
	}
	return c
}

// v6Record is R1 of ADR 0065 §15.
func v6Record() inode.Record {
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

// v6Raw is the same record as ADR 0065 §15 has its bytes.
func v6Raw() []byte {
	r := make([]byte, 256)
	copy(r[0:], []byte{1, 2, 3, 4, 5, 6, 7, 8})
	copy(r[8:], []byte{0, 2, 0x01, 0xed})
	copy(r[12:], []byte{0, 0, 0x01, 0xf5, 0, 0, 0, 20})
	r[43], r[51], r[59] = 1, 2, 3
	r[103], r[107], r[115], r[155] = 4, 2, 9, 1
	return r
}

// TestFirstBlock covers the vector V6 of ADR 0067 §13, for test 17.
func TestFirstBlock(t *testing.T) {
	for _, tc := range []struct{ what, key, name string }{
		{"plain", "", "89ae71d9115d5b506900407815f1245ec8f44eed33b3d1b3cad7741be6f32159"},
		{"encrypted", "547f4f6fca40e6d950cc274aabacc40ec162c22c896ffa1dd39d79660b2072a2",
			"d59d2d9c15bfe3ea9665a36ec9bf2b8de83ff668d75f05c7008d9a2113d77a43"},
	} {
		blocks := v6Blocks{t: t}
		if tc.key != "" {
			blocks.key = v6Bytes(t, tc.key)
		}
		name := seal.Name(v6Bytes(t, tc.name))
		ref, plaintext, active, err := firstBlock(blocks, v6Codec(t), v6Record())
		if err != nil {
			t.Errorf("%s: firstBlock = %v, want nil (ADR 0067 §6)", tc.what, err)
			continue
		}
		if want := (block.Ref{Kind: seal.KindInodeFile, Name: name}); ref != want {
			t.Errorf("%s: firstBlock gives the block %v, want %v (ADR 0067 §13, V6)", tc.what, ref, want)
		}
		want := make([]byte, 65_536)
		copy(want[256:], v6Raw())
		if !bytes.Equal(plaintext, want) {
			t.Errorf("%s: firstBlock gives %d bytes that are not R1 at byte 256 of 65,536, and zeros (ADR 0067 §6)", tc.what, len(plaintext))
		}

		var file inode.FileRecord
		file.Tree.Size = 65_536
		file.Tree.Used = 65_536
		file.Tree.Name = name
		file.Inodes = 1
		if active != file {
			t.Errorf("%s: firstBlock gives the active root\n%+v, want\n%+v (ADR 0067 §6)", tc.what, active, file)
		}
		got, err := active.Encode()
		if err != nil {
			t.Errorf("%s: Encode of the active root = %v, want nil (ADR 0065 §12)", tc.what, err)
			continue
		}
		var raw inode.Raw
		raw[8] = 1
		raw[25] = 1
		raw[33] = 1
		copy(raw[64:], name[:])
		raw[155] = 1
		if got != raw {
			t.Errorf("%s: the active root is\n%x, want\n%x (ADR 0067 §13, V6)", tc.what, got, raw)
		}
	}
}

// TestIsStartBlock covers "a start block" of ADR 0067 §6, for test 18 of §13: change is 1,
// and the directory is empty.
func TestIsStartBlock(t *testing.T) {
	c := v6Codec(t)
	for _, tc := range []struct {
		change uint64
		want   bool
	}{{4, false}, {1, true}} {
		r := v6Record()
		r.Change = tc.change
		_, plaintext, _, err := firstBlock(v6Blocks{t: t}, c, r)
		if err != nil {
			t.Errorf("firstBlock with change %d = %v, want nil (ADR 0067 §6)", tc.change, err)
			continue
		}
		if got := isStartBlock(c, plaintext); got != tc.want {
			t.Errorf("isStartBlock with change %d = %v, want %v (ADR 0067 §6)", tc.change, got, tc.want)
		}
	}

	// A sound directory with change 1 that is not empty: the two entries of the vector L1 of
	// ADR 0066 §12, in the record (ADR 0066 §2).
	entries, err := hex.DecodeString("0081018202830380" + "00000000000002bc" + "010161" +
		"0081018202830381" + "0000000000000003" + "05046c696e6b")
	if err != nil || len(entries) != 41 {
		t.Fatalf("the entries of L1 have %d bytes, %v, want 41 (ADR 0066 §12)", len(entries), err)
	}
	raw := inode.Raw(v6Raw())
	raw[27], raw[35] = 41, 41
	raw[103] = 1
	raw[159] = 2
	copy(raw[160:], entries)
	given := raw
	state, record, err := c.Judge(1, &given)
	if state != inode.StateUsed || err != nil || record.Change != 1 || record.Dir.Count != 2 {
		t.Fatalf("Judge of the record of this test = %v, %+v, %v, want a used directory with change 1 and 2 entries (ADR 0065 §2)", state, record, err)
	}
	plaintext := make([]byte, 65_536)
	copy(plaintext[256:], raw[:])
	if isStartBlock(c, plaintext) {
		t.Error("isStartBlock of a directory with 2 entries and change 1 = true, want false (ADR 0067 §6)")
	}
}

// TestFirstBlockFails covers step 7 of ADR 0067 §6 for a block that cannot be made: the
// error, and nothing beside it.
func TestFirstBlockFails(t *testing.T) {
	errName := errors.New("no name")
	noChange := v6Record()
	noChange.Change = 0
	for _, tc := range []struct {
		what   string
		blocks v6Blocks
		record inode.Record
		want   error
	}{
		{"a record with change 0", v6Blocks{t: t}, noChange, inode.ErrInvalid},
		{"a Name that fails", v6Blocks{t: t, err: errName}, v6Record(), errName},
	} {
		ref, plaintext, active, err := firstBlock(tc.blocks, v6Codec(t), tc.record)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: firstBlock = %v, want an error that matches %q (ADR 0067 §6)", tc.what, err, tc.want)
		}
		if ref != (block.Ref{}) || plaintext != nil || active != (inode.FileRecord{}) {
			t.Errorf("%s: firstBlock gives %v, %d bytes and %+v beside the error, want nothing", tc.what, ref, len(plaintext), active)
		}
	}
}
