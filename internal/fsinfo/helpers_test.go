package fsinfo_test

// Tests of internal/fsinfo, written from ADR 0067 without the implementation. This
// file has the helpers that all of them use. No helper encodes an Info: a payload is
// made from the bytes of the vector V1, and a field is put in at the offset that the
// table of ADR 0067 §4 gives.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/seal"
)

// The offsets of the table of ADR 0067 §4. A retained root has its epoch at 0, its
// time at 8 and its record at rootRecord.
const (
	offLevel     = 0
	offEpoch     = 4
	offTime      = 12
	offChange    = 20
	offWindow    = 28
	offKeep      = 32
	offRetained  = 33
	offLabelLen  = 34
	offReserved  = 35
	offWriter    = 36
	offAttempt   = 52
	offLabel     = 68
	offActive    = 132
	offSnapshots = 388
	offRoots     = 644
	rootSize     = 272
	rootRecord   = 16
)

// The offsets in the inode file's own record that a test changes (ADR 0065 §2, §3).
// The upper 4 bits of byte 60 are its version (ADR 0067 §3).
const (
	recType    = 8
	recSize    = 20
	recVersion = 60
	recInodes  = 148
	recBytes   = 156
)

const maxEpoch uint64 = 1<<63 - 1

// rootAt is the offset of retained root i.
func rootAt(i int) int { return offRoots + i*rootSize }

// edit is one change of the bytes of a payload.
type edit func(p []byte)

// put puts v at off as a big-endian number of size bytes.
func put(off, size int, v uint64) edit {
	return func(p []byte) {
		for i := range size {
			p[off+size-1-i] = byte(v >> (8 * i))
		}
	}
}

// fill gives each of the size bytes at off the value b.
func fill(off, size int, b byte) edit {
	return func(p []byte) {
		for i := range size {
			p[off+i] = b
		}
	}
}

// with returns a copy of base after the edits.
func with(base []byte, edits ...edit) []byte {
	p := bytes.Clone(base)
	for _, e := range edits {
		e(p)
	}
	return p
}

// atLevel is a payload of a level that no Encode of v0.3 can make (ADR 0067 §13): a
// copy of p with this level, and with extra after the last retained root.
func atLevel(p []byte, level uint32, extra []byte) []byte {
	return append(with(p, put(offLevel, 4, uint64(level))), extra...)
}

// id is the ID of the bytes first, first+1 and so on.
func id(first byte) fsinfo.ID {
	var x fsinfo.ID
	for i := range x {
		x[i] = first + byte(i)
	}
	return x
}

// fileRaw is F1 with n as its total bytes, so that two roots differ. n is at most
// 2^63 - 1.
func fileRaw(n uint64) inode.Raw {
	raw := f1Raw()
	binary.BigEndian.PutUint64(raw[recBytes:], n)
	return raw
}

// fileRecord is fileRaw(n) as DecodeFile gives it.
func fileRecord(n uint64) inode.FileRecord {
	r := f1Record()
	r.Bytes = n
	return r
}

// rootTime is the time of the retained root of this epoch. It falls while the epochs
// rise, since no rule compares two times.
func rootTime(epoch uint64) int64 { return 1000 - int64(epoch) }

// aPayload is a sound payload of level 1: V1 with this epoch, and with a retained
// root for each of epochs. It has K 16.
func aPayload(epoch uint64, epochs ...uint64) []byte {
	p := with(vectorV1()[:offRoots], put(offEpoch, 8, epoch), put(offRetained, 1, uint64(len(epochs))))
	for _, e := range epochs {
		root := make([]byte, rootSize)
		put(0, 8, e)(root)
		put(8, 8, uint64(rootTime(e)))(root)
		raw := fileRaw(e)
		copy(root[rootRecord:], raw[:])
		p = append(p, root...)
	}
	return p
}

// anInfo is what aPayload says.
func anInfo(epoch uint64, epochs ...uint64) *fsinfo.Info {
	i := v1Info()
	i.Epoch = epoch
	i.Retained = nil
	for _, e := range epochs {
		i.Retained = append(i.Retained, fsinfo.Root{Epoch: e, Time: rootTime(e), File: fileRecord(e)})
	}
	return i
}

// descending is n epochs from first down.
func descending(first uint64, n int) []uint64 {
	epochs := make([]uint64, n)
	for i := range epochs {
		epochs[i] = first - uint64(i)
	}
	return epochs
}

// cloneInfo is a copy that shares no memory with i.
func cloneInfo(i *fsinfo.Info) *fsinfo.Info {
	c := *i
	c.Retained = slices.Clone(i.Retained)
	return &c
}

func randomBytes(rng *rand.Rand, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(rng.Uint32())
	}
	return b
}

// wantInfo checks that two Infos say the same. A nil and an empty Retained do.
func wantInfo(t *testing.T, what string, got, want *fsinfo.Info) {
	t.Helper()
	if got == nil {
		t.Errorf("%s: the Info is nil, want %+v", what, want)
		return
	}
	g, w := *got, *want
	if len(g.Retained) == 0 && len(w.Retained) == 0 {
		g.Retained, w.Retained = nil, nil
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s: the Info is\n%+v, want\n%+v", what, g, w)
	}
}

// wantDecode checks that Decode gives want.
func wantDecode(t *testing.T, what string, payload []byte, want *fsinfo.Info) {
	t.Helper()
	got, err := fsinfo.Decode(payload)
	if err != nil {
		t.Errorf("%s: Decode = %v, want nil (ADR 0067 §4)", what, err)
		return
	}
	wantInfo(t, what+": Decode (ADR 0067 §4)", got, want)
}

// wantEncode checks that Encode gives want.
func wantEncode(t *testing.T, what string, i *fsinfo.Info, want []byte) {
	t.Helper()
	got, err := i.Encode()
	if err != nil {
		t.Errorf("%s: Encode = %v, want nil (ADR 0067 §4)", what, err)
		return
	}
	if len(got) != len(want) {
		t.Errorf("%s: Encode gives %d bytes, want %d (ADR 0067 §4)", what, len(got), len(want))
		return
	}
	for at := range got {
		if got[at] != want[at] {
			t.Errorf("%s: Encode gives %#02x at byte %d, want %#02x (ADR 0067 §4)", what, got[at], at, want[at])
			return
		}
	}
}

// wantDamaged checks that Decode calls the payload damaged, and not newer. It returns
// the error.
func wantDamaged(t *testing.T, what string, payload []byte) error {
	t.Helper()
	i, err := fsinfo.Decode(payload)
	if !errors.Is(err, fsinfo.ErrDamaged) {
		t.Errorf("%s: Decode = %v, want an error that matches ErrDamaged (ADR 0067 §4, §12)", what, err)
	}
	if errors.Is(err, seal.ErrNewer) {
		t.Errorf("%s: the error %v matches seal.ErrNewer, want damage only (ADR 0067 §3)", what, err)
	}
	if err != nil && i != nil {
		t.Errorf("%s: Decode gives an Info beside the error %v, want nil (ADR 0067 §12)", what, err)
	}
	return err
}

// wantNewer checks that Decode gives the *VersionError of a newer record, and does
// not call it damaged. It returns the error.
func wantNewer(t *testing.T, what string, payload []byte, version uint8) error {
	t.Helper()
	i, err := fsinfo.Decode(payload)
	if err != nil && i != nil {
		t.Errorf("%s: Decode gives an Info beside the error %v, want nil (ADR 0067 §12)", what, err)
	}
	var ve *inode.VersionError
	if !errors.As(err, &ve) {
		t.Errorf("%s: Decode = %v, want an *inode.VersionError (ADR 0067 §4, §12)", what, err)
		return err
	}
	if ve.Version != version || !ve.File || ve.Number != 0 {
		t.Errorf("%s: Decode blames %+v, want version %d of the inode file's own record (ADR 0067 §12)", what, *ve, version)
	}
	if !errors.Is(err, seal.ErrNewer) {
		t.Errorf("%s: the error %v does not match seal.ErrNewer (ADR 0067 §3)", what, err)
	}
	if errors.Is(err, fsinfo.ErrDamaged) || errors.Is(err, inode.ErrDamaged) {
		t.Errorf("%s: the error %v matches an error for damage, want none (ADR 0067 §3)", what, err)
	}
	return err
}

// wantEncodeInvalid checks that Encode refuses i. The error is ErrInvalid itself and
// wraps nothing, so that a fault of the caller never matches ErrDamaged,
// inode.ErrInvalid, inode.ErrDamaged or seal.ErrNewer.
func wantEncodeInvalid(t *testing.T, what string, i *fsinfo.Info) {
	t.Helper()
	p, err := i.Encode()
	if err != fsinfo.ErrInvalid {
		t.Errorf("%s: Encode = %v, want ErrInvalid itself (ADR 0067 §12)", what, err)
	}
	if err != nil && p != nil {
		t.Errorf("%s: Encode gives %d bytes beside the error %v, want a nil slice (ADR 0067 §12)", what, len(p), err)
	}
}
