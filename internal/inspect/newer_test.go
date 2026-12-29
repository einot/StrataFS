package inspect_test

import (
	"fmt"
	"testing"

	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/inspect"
	"strata/internal/seal"
	"strata/internal/vfs"
)

// offVersion is the version in the head of a node and of a leaf (ADR 0064 §2, ADR 0066 §2).
const offVersion = 4

// The parts of the payload of fsinfo (ADR 0067 §4), and of a record (its §3).
const (
	offLevel     = 0
	offRetained  = 644
	offInRoot    = 16 // the record of the inode file in a retained root
	offRecordVer = 60 // the version is in the upper 4 bits
)

func asNewerRecord(raw []byte) { raw[offRecordVer] |= 0x20 }

// wantNewer compares a run with one line of what is newer.
func wantNewer(t *testing.T, out outcome, want inspect.Finding) {
	t.Helper()
	out.wantErr(t, "what is newer", inspect.ErrIncomplete)
	out.wantDamaged(t, "what is newer", false)
	out.wantFindings(t, "what is newer", want)
}

// TestNewerInABlock is the part of test 4 of ADR 0070 §11 for a record, a node and a leaf of a newer version.
func TestNewerInABlock(t *testing.T) {
	t.Parallel()
	const n inode.Number = 20

	parallel(t, "a record", func(t *testing.T) {
		b := plainBucket(t, func(s *stock) {
			buildRich(s)
			s.patchRecord(richInline, asNewerRecord)
		})
		out := b.check(inspect.CheckOptions{})
		wantNewer(t, out, inspect.Finding{Kind: inspect.KindNewer, Epoch: b.epoch(), Inode: richInline, Err: seal.ErrNewer})
		out.wantCounted(t, "a newer record", false)
	})

	parallel(t, "a node of a file", func(t *testing.T) {
		b := plainBucket(t, buildMalformed("file", vfs.TypeReg, func(s *stock, n inode.Number) {
			root := s.tree(content(1, 5000))
			root.Name = s.patchBlock(seal.KindIndirect, root.Name, offVersion, 2)
			s.putFile(n, root, 1)
		}))
		root := b.view().record(n).Tree
		out := b.check(inspect.CheckOptions{})
		wantNewer(t, out, place{n, refOf(seal.KindIndirect, root.Name), 0, root.Size}.finding(inspect.KindNewer, b.epoch(), seal.ErrNewer))
		out.wantCounted(t, "a newer node", true)
	})

	parallel(t, "a leaf of a directory", func(t *testing.T) {
		b := plainBucket(t, buildMalformed("dir", vfs.TypeDir, func(s *stock, n inode.Number) {
			s.putFile(30, s.tree(content(1, 50)), 1)
			root := s.names(file(longName(1), 30))
			root.Name = s.patchBlock(seal.KindDirent, root.Name, offVersion, 2)
			s.putDir(n, inode.Root, root, 0)
		}))
		p := place{inode: n, ref: refOf(seal.KindDirent, b.view().record(n).Dir.Name)}
		out := b.check(inspect.CheckOptions{})
		wantNewer(t, out, p.finding(inspect.KindNewer, b.epoch(), seal.ErrNewer))
		out.wantCounted(t, "a newer leaf", false)
	})
}

// TestNewerBlockVersion is the part of test 4 of ADR 0070 §11 for the version of a stored body: a version that strata
// does not know is newer, and a sound body whose first byte was changed is damaged (ADR 0073 §5).
func TestNewerBlockVersion(t *testing.T) {
	t.Parallel()
	places := []metadata{{"a chunk", buildRich, func(v *view) place { return v.chunk(richChunks, 1) }, "/chunks", inspect.StepFiles, true}}
	places = append(places, kindsOfMetadata...)
	for _, secret := range [][]byte{nil, secretOf(1)} {
		for _, m := range places {
			parallel(t, fmt.Sprintf("encrypted %v, %s", secret != nil, m.name), func(t *testing.T) {
				b := newBucket(t, secret, seal.CompressionNone)
				b.edit(m.build)
				epoch, p := b.epoch(), m.place(b.view())
				isChunk := m.name == "a chunk"

				for _, version := range []byte{4, 255} {
					repair := b.change(p.key(), newerBody(version))
					out := b.check(inspect.CheckOptions{Contents: true})
					wantNewer(t, out, p.finding(inspect.KindNewer, epoch, seal.ErrNewer))
					out.wantCounted(t, "a newer block version", m.isCounted)
					repair()
				}

				// The version of the other kind of filesystem is known, and this one cannot hold it.
				foreign := byte(1)
				if secret != nil {
					foreign = 0
				}
				for name, change := range map[string]func([]byte) []byte{
					"only the first byte, to 4":           firstByte(4),
					"only the first byte, to 255":         firstByte(255),
					"the version of the other filesystem": firstByte(foreign),
				} {
					repair := b.change(p.key(), change)
					out := b.check(inspect.CheckOptions{Contents: true})
					want := []inspect.Finding{p.finding(inspect.KindDamaged, epoch, nil)}
					if m.path != "" {
						want = append(want, pathOf(p.inode, m.path))
					}
					out.wantFindings(t, name, want...)
					if isChunk {
						out.wantErr(t, name, nil)
					} else {
						out.wantErr(t, name, inspect.ErrIncomplete)
					}
					repair()
				}
			})
		}
	}
}

// TestNewerFsinfo is the part of test 4 of ADR 0070 §11 for a level, a retained root and the snapshot table.
func TestNewerFsinfo(t *testing.T) {
	t.Parallel()
	same := func(*fsinfo.Info) {}

	parallel(t, "a level", func(t *testing.T) {
		b := plainBucket(t, buildRich)
		epoch := b.epoch()
		b.putInfo(same, func(p []byte) { p[offLevel+3] = 2 })
		wantNewer(t, b.check(inspect.CheckOptions{}), inspect.Finding{Kind: inspect.KindNewer, Epoch: epoch, Err: newerLevel(2)})
	})

	parallel(t, "the snapshot table", func(t *testing.T) {
		b := plainBucket(t, buildRich)
		epoch := b.epoch()
		b.putInfo(func(i *fsinfo.Info) { i.Snapshots[200] = 1 }, nil)
		wantNewer(t, b.check(inspect.CheckOptions{}), inspect.Finding{Kind: inspect.KindNewer, Epoch: epoch, Err: tablesText})
	})

	parallel(t, "a level and the snapshot table", func(t *testing.T) {
		b := plainBucket(t, buildRich)
		epoch := b.epoch()
		b.putInfo(func(i *fsinfo.Info) { i.Snapshots[200] = 1 }, func(p []byte) { p[offLevel+3] = 2 })
		out := b.check(inspect.CheckOptions{})
		out.wantErr(t, "both", inspect.ErrIncomplete)
		out.wantFindings(t, "both", inspect.Finding{Kind: inspect.KindNewer, Epoch: epoch, Err: newerLevel(2)},
			inspect.Finding{Kind: inspect.KindNewer, Epoch: epoch, Err: tablesText})
	})

	// Only a level that is newer can have such a root. TestOpenRefusesAsAMount has the same at level 1.
	parallel(t, "a retained root", func(t *testing.T) {
		b := plainBucket(t, buildRich)
		epoch := b.epoch()
		b.putInfo(same, func(p []byte) {
			p[offLevel+3] = 2
			newerRetained(p)
		})
		_, d, err := openOn(t, reading{b}, nil)
		must(t, "Open", err)
		if d.Info == nil || len(d.Info.Retained) == 0 || d.Info.Retained[0].Version == 0 {
			t.Fatalf("fsinfo is %+v, and the test needs a retained root of a newer version", d.Info)
		}
		wantNewer(t, b.check(inspect.CheckOptions{}), inspect.Finding{Kind: inspect.KindNewer, Epoch: epoch, Err: newerLevel(2)})
	})
}

// newerRetained gives the newest retained root in a payload of fsinfo a newer version.
func newerRetained(payload []byte) { asNewerRecord(payload[offRetained+offInRoot:]) }
