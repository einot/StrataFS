package fsinfo_test

// Tests 6 and 8 of ADR 0067 §13 for Encode: it refuses every Info that Decode would
// not give back, and every level above KnownLevel (§12). TestDecodeAcceptsTheLimits
// has the sound side of each bound.

import (
	"math"
	"strings"
	"testing"

	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/seal"
)

func TestEncodeRefuses(t *testing.T) {
	wantEncode(t, "the Info without a fault", anInfo(9, 8, 6, 2), aPayload(9, 8, 6, 2))

	for _, tc := range []struct {
		what   string
		change func(i *fsinfo.Info)
	}{
		{"level 0", func(i *fsinfo.Info) { i.Level = 0 }},
		{"level 2", func(i *fsinfo.Info) { i.Level = 2 }},
		{"level 257", func(i *fsinfo.Info) { i.Level = 257 }},
		{"level 2^32 - 1", func(i *fsinfo.Info) { i.Level = math.MaxUint32 }},
		{"epoch 0", func(i *fsinfo.Info) { i.Epoch, i.Retained = 0, nil }},
		{"epoch 2^63", func(i *fsinfo.Info) { i.Epoch = 1 << 63 }},
		{"epoch 2^64 - 1", func(i *fsinfo.Info) { i.Epoch = math.MaxUint64 }},
		{"change 0", func(i *fsinfo.Info) { i.Change = 0 }},
		{"change 2^63", func(i *fsinfo.Info) { i.Change = 1 << 63 }},
		{"change 2^64 - 1", func(i *fsinfo.Info) { i.Change = math.MaxUint64 }},
		{"window 0", func(i *fsinfo.Info) { i.Window = 0 }},
		{"window 3599", func(i *fsinfo.Info) { i.Window = 3599 }},
		{"keep 0", func(i *fsinfo.Info) { i.Keep, i.Retained = 0, nil }},
		{"keep -1", func(i *fsinfo.Info) { i.Keep = -1 }},
		{"keep 65", func(i *fsinfo.Info) { i.Keep = 65 }},
		{"keep 272, whose low byte is 16", func(i *fsinfo.Info) { i.Keep = 272 }},
		{"three roots and keep 2", func(i *fsinfo.Info) { i.Keep = 2 }},
		{"65 roots and keep 64", func(i *fsinfo.Info) { *i = *anInfo(100, descending(99, 65)...); i.Keep = 64 }},
		{"257 roots and keep 64", func(i *fsinfo.Info) { *i = *anInfo(1000, descending(900, 257)...); i.Keep = 64 }},
		{"a zero writer", func(i *fsinfo.Info) { i.Writer = fsinfo.ID{} }},
		{"a zero attempt", func(i *fsinfo.Info) { i.Attempt = fsinfo.ID{} }},

		{"a label of 65 bytes", func(i *fsinfo.Info) { i.Label = strings.Repeat("a", 65) }},
		{"a label of 262 bytes", func(i *fsinfo.Info) { i.Label = strings.Repeat("a", 262) }},
		{"a label with 0x1f", func(i *fsinfo.Info) { i.Label = "a\x1fb" }},
		{"a label with 0x7f", func(i *fsinfo.Info) { i.Label = "a\x7fb" }},
		{"a label with 0x80", func(i *fsinfo.Info) { i.Label = "a\x80b" }},
		{"a label with 0xff", func(i *fsinfo.Info) { i.Label = "\xff" }},
		{"a label that ends with a zero byte", func(i *fsinfo.Info) { i.Label = "host/1\x00" }},

		{"the zero active root", func(i *fsinfo.Info) { i.Active = inode.FileRecord{} }},
		{"an active root of 0 inodes", func(i *fsinfo.Info) { i.Active.Inodes = 0 }},
		{"an active root of 2^63 bytes", func(i *fsinfo.Info) { i.Active.Bytes = 1 << 63 }},
		{"an active root of depth 0x10001", func(i *fsinfo.Info) { i.Active.Tree.Depth = 0x10001 }},
		{"an active root without a name", func(i *fsinfo.Info) { i.Active.Tree.Name = seal.Name{} }},
		{"an active root with inline bytes", func(i *fsinfo.Info) { i.Active.Tree.Inline[107] = 1 }},
		{"a newer active root", func(i *fsinfo.Info) { i.Active, i.ActiveVersion = inode.FileRecord{}, 1 }},
		{"a sound active root and a version", func(i *fsinfo.Info) { i.ActiveVersion = 1 }},
		{"a sound active root and version 16", func(i *fsinfo.Info) { i.ActiveVersion = 16 }},

		{"a zero retained root", func(i *fsinfo.Info) { i.Retained[1].File = inode.FileRecord{} }},
		{"a retained root of 0 inodes", func(i *fsinfo.Info) { i.Retained[2].File.Inodes = 0 }},
		{"a newer retained root", func(i *fsinfo.Info) { i.Retained[1] = fsinfo.Root{Epoch: 6, Time: 1, Version: 1} }},
		{"a sound retained root and a version", func(i *fsinfo.Info) { i.Retained[2].Version = 1 }},
		{"a sound retained root and version 16", func(i *fsinfo.Info) { i.Retained[0].Version = 16 }},
		{"a retained root of the epoch of the fsinfo", func(i *fsinfo.Info) { i.Retained[0].Epoch = 9 }},
		{"a retained root above the epoch of the fsinfo", func(i *fsinfo.Info) { i.Retained[0].Epoch = 10 }},
		{"roots 0 and 1 of one epoch", func(i *fsinfo.Info) { i.Retained[1].Epoch = 8 }},
		{"root 2 newer than root 1", func(i *fsinfo.Info) { i.Retained[2].Epoch = 7 }},
		{"a last root of epoch 0", func(i *fsinfo.Info) { i.Retained[2].Epoch = 0 }},
	} {
		i := anInfo(9, 8, 6, 2)
		tc.change(i)
		wantEncodeInvalid(t, tc.what, i)
	}
}

// TestHigherLevelIsNeverWritten covers test 8 of ADR 0067 §13: what Decode gives for a
// higher level goes into no Encode and no Next.
func TestHigherLevelIsNeverWritten(t *testing.T) {
	for _, tc := range []struct {
		what    string
		payload []byte
	}{
		{"V2", vectorV2()},
		{"V1 at level 2", atLevel(vectorV1(), 2, nil)},
		{"V1 at level 2^32 - 1", atLevel(vectorV1(), math.MaxUint32, nil)},
		{"no retained root, at level 2", atLevel(aPayload(9), 2, nil)},
		{"a newer active root", atLevel(with(vectorV1(), newer(offActive, 1, nil)), 2, nil)},
	} {
		i, err := fsinfo.Decode(tc.payload)
		if err != nil {
			t.Errorf("%s: Decode = %v, want nil (ADR 0067 §4)", tc.what, err)
			continue
		}
		wantEncodeInvalid(t, tc.what, i)
		wantNextInvalid(t, tc.what, i, aPoint(i.Epoch))
	}
}
