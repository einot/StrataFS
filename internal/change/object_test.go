package change_test

// Tests of records and numbers, part P5b of ADR 0068, stage 2: SetRecord, Create, Free and Avoid,
// what Lost does for a creation, and the inode file that grows and gets holes. §13 there has the
// contract, and ADR 0065 §6 and §7 say which numbers can be given out.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

const (
	// firstCharge is that of the first change of an object in an inode file of one block, with
	// nothing held: the object, the old block and the new one.
	firstCharge = objectCharge + 2*inodeCharge

	// mostLooks is how many looks right code needs for a creation at most, also with a lost block.
	mostLooks = 10
)

// at is record i of a block of the inode file.
func at(index, i uint64) inode.Number {
	return inode.Number(index*inode.PerBlock + i)
}

// blockOf is the block of the inode file with the record of n.
func blockOf(n inode.Number) uint64 {
	return uint64(n) / inode.PerBlock
}

// newFile is the record of a new file. Each has another generation.
func newFile() inode.Record {
	return inode.Record{Generation: inode.NewGeneration(), Type: vfs.TypeReg, Mode: 0o600, UID: 7, GID: 8, ATime: 4, MTime: 5, CTime: 6, BTime: 6,
		Change: 9, NLink: 1}
}

// newLink is the record of a new symlink.
func newLink() inode.Record {
	r := newFile()
	r.Type = vfs.TypeLnk
	return r
}

// newDir is the record of a new directory in parent.
func newDir(parent inode.Number) inode.Record {
	r := newFile()
	r.Type, r.NLink, r.Parent = vfs.TypeDir, 2, parent
	return r
}

// newVerified is the record of a new file with a create verifier.
func newVerified() inode.Record {
	r := newFile()
	r.Exclusive, r.Verifier = true, [8]byte{1, 2, 3}
	return r
}

// withMode is r with another mode and a later change.
func withMode(r inode.Record, mode uint32) inode.Record {
	r.Mode = mode
	r.Change++
	return r
}

// fill gives the records from first to end of a block an empty file each, but for those that are
// there already and for the numbers 0 and 1.
func fill(records map[inode.Number]inode.Record, index, first, end uint64) {
	for i := first; i < end; i++ {
		n := at(index, i)
		if _, ok := records[n]; !ok && n > inode.Root {
			records[n] = fileRecord(n, tree.Root{})
		}
	}
}

// stocked is a filesystem with these records and new Sets.
func stocked(t testing.TB, records map[inode.Number]inode.Record) *filesystem {
	t.Helper()
	f := newFilesystem(t, slot, nil)
	f.stock(records)
	return f
}

// spread is an inode file of 8 blocks. The directory d has the first record of block 3, which is
// full. Block 5 has 48 files, and block 7 has as many as last says. Block 0 has the root alone.
func spread(last uint64) (records map[inode.Number]inode.Record, d inode.Number) {
	d = at(3, 0)
	records = map[inode.Number]inode.Record{d: newDir(inode.Root)}
	fill(records, 3, 0, inode.PerBlock)
	fill(records, 5, 0, 48)
	fill(records, 7, 0, last)
	return records, d
}

// freeEight frees the first 8 files of a block in one step.
func freeEight(index uint64, d inode.Number) []op {
	var ops []op
	for i := range uint64(8) {
		ops = append(ops, free(at(index, i), d))
	}
	return ops
}

// creation is a call that makes a file in d, and has much room from its first look on.
func (f *filesystem) creation(d inode.Number, more ...op) *call {
	f.t.Helper()
	c := f.call(append([]op{create(d, newFile())}, more...)...)
	c.room = muchRoom
	f.note("a creation in %d, with %d more ops", d, len(more))
	return c
}

// born makes a file in d in one step, and returns its number.
func (f *filesystem) born(d inode.Number, more ...op) inode.Number {
	f.t.Helper()
	c := f.creation(d, more...)
	f.finish(c)
	f.note("the new number is %d", c.made)
	return c.made
}

// wantNumber checks a number that is fixed by the placer's rule.
func (f *filesystem) wantNumber(when string, got, want inode.Number) {
	f.t.Helper()
	if got != want {
		f.fatal("%s, the creation gets %d, want %d, the lowest number that can be given out in the block of the directory (ADR 0065 §7, "+
			"ADR 0068 §13)", when, got, want)
	}
}

// inodeRef is the Ref of a block of the inode file in the stored root.
func (f *filesystem) inodeRef(index uint64) block.Ref {
	f.t.Helper()
	b, err := f.file.ReadBlock(context.Background(), f.root, index)
	f.must(err)
	var p []byte
	for i := range b {
		p = append(p, b[i][:]...)
	}
	return refOf(seal.KindInodeFile, p)
}

// child is one entry of a node of level 1, as ADR 0064 §1 has it.
type child struct {
	ref     block.Ref
	blocks  uint64 // its span, in blocks of the inode file
	entries uint64
}

// children are the entries of the top node of the inode file, which must have level 1.
func (f *filesystem) children() []child {
	f.t.Helper()
	if f.root.Tree.Depth != 2 {
		f.fatal("the inode file has the depth %d, and the case needs 2 (ADR 0064 §2)", f.root.Tree.Depth)
	}
	p, err := f.store.Fetch(context.Background(), block.Ref{Kind: seal.KindIndirect, Name: f.root.Tree.Name})
	f.must(err)
	var all []child
	for e := p[16:]; len(e) >= 50; e = e[50:] {
		var name seal.Name
		copy(name[:], e)
		all = append(all, child{block.Ref{Kind: seal.KindIndirect, Name: name}, binary.BigEndian.Uint64(e[32:]) / 65_536,
			uint64(binary.BigEndian.Uint16(e[48:]) & 0x7ff)})
	}
	return all
}

// lengthOf is the length of a block in the store.
func (f *filesystem) lengthOf(r block.Ref) int64 {
	f.t.Helper()
	p, err := f.store.Fetch(context.Background(), r)
	f.must(err)
	return int64(len(p))
}

// TestWhatIsAChange covers ADR 0068 §13, What a change is. The harness checks that each step takes
// a number of the counter, gives the number of the live set, and calls Spend one time.
func TestWhatIsAChange(t *testing.T) {
	files := map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, 2*slot))}

	t.Run("SetRecord with the values that are there", func(t *testing.T) {
		f := newFilesystem(t, slot, files)
		f.do(setRecord(fileA, f.record(fileA)))
		f.wantCounts("after a SetRecord with equal values", 1, 0)
		f.do(setRecord(fileA, f.record(fileA)), setRecord(fileA, f.record(fileA)))
		f.wantCounts("after two more", 1, 0)
		f.settle()
	})
	t.Run("a look-up", func(t *testing.T) {
		f := newFilesystem(t, slot, files)
		f.still("Object and Counter", func() {
			c := f.newCall(func(s *change.Step) error {
				s.Counter()
				_, _, err := s.Object(fileA)
				return err
			})
			set, err := c.run()
			if err != nil || set != 0 || c.spends != 0 {
				f.fatal("a step that only looks gives %d, %v and calls Spend %d times, want 0, nil and no call (ADR 0068 §13)", set, err, c.spends)
			}
		})
		f.settle()
	})
	for _, steps := range []int{1, 2} {
		t.Run(fmt.Sprintf("Create and Free in %d steps", steps), func(t *testing.T) {
			f := newFilesystem(t, slot, files)
			var n inode.Number
			if steps == 1 {
				c := f.call(create(inode.Root, newFile()), free(created, inode.Root))
				f.finish(c)
				n = c.made
			} else {
				n = f.born(inode.Root)
				f.do(free(n, inode.Root))
			}
			f.wantCounts("after a Create and its Free", 1, 0)
			if v := f.sets.ViewObject(n); !v.IsGone || !v.IsNew {
				f.fatal("the view of an object that was made and freed has IsGone %v and IsNew %v, want true for both (ADR 0068 §13)", v.IsGone, v.IsNew)
			}
			p := f.seal()
			records := p.z.Records()
			if len(records) != 1 || records[0].Number != n || !records[0].IsFree || records[0].HasRecord || len(p.z.Files()) != 0 {
				f.fatal("the sealed set has the records %+v and %d files, want only %d with IsFree (ADR 0068 §13)", records, len(p.z.Files()), n)
			}
			before := f.root
			p.end()
			if f.root != before {
				f.fatal("the stored inode file is %+v after an object was made and freed, want %+v as before (ADR 0065 §12)", f.root, before)
			}
			f.settle()
		})
	}
	t.Run("a stored object is freed", func(t *testing.T) {
		f := newFilesystem(t, slot, files)
		f.do(free(fileA, inode.Root))
		f.wantCounts("after a Free", 1, 0)
		f.settle()
		if f.root.Inodes != 1 {
			f.fatal("the inode file has %d used records after its only file was freed, want 1, the root (ADR 0065 §3)", f.root.Inodes)
		}
	})
}

// TestSymlinks covers ADR 0068 §13: a symlink is judged by Create without its target, and at the
// end of the step with it. A target has 1 to 4,096 bytes (ADR 0065 §2).
func TestSymlinks(t *testing.T) {
	stored := build(t, fullModel(slot, 300))
	setup := func(t *testing.T) *filesystem {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileB: build(t, fullModel(slot, 200))})
		link, inline := newLink(), newLink()
		link.Tree = stored.root
		short := build(t, fullModel(slot, 5))
		inline.Tree = short.root
		f.stock(map[inode.Number]inode.Record{10: link, 11: inline}, stored.blocks...)
		f.models[10], f.models[11] = stored.model.clone(), short.model.clone()
		return f
	}
	for _, size := range []uint64{1, 108, 109, 4096} {
		for _, content := range []string{"data", "zeros"} {
			t.Run(fmt.Sprintf("a target of %d bytes of %s", size, content), func(t *testing.T) {
				f := setup(t)
				target := someBytes(size, size)
				if content == "zeros" {
					clear(target)
				}
				c := f.call(create(inode.Root, newLink()), write(created, 0, target))
				f.finish(c)
				f.point()
				f.do(setRecord(c.made, withMode(f.record(c.made), 0o777)))
				f.settle()
			})
		}
	}
	t.Run("SetRecord of a stored one", func(t *testing.T) {
		f := setup(t)
		f.do(setRecord(10, withMode(f.record(10), 0o711)))
		f.do(setRecord(11, withMode(f.record(11), 0o711)), setRecord(11, withMode(f.record(11), 0o712)))
		f.settle()
	})
	t.Run("a target that is not legal", func(t *testing.T) {
		f := setup(t)
		long := someBytes(1, 4097)
		f.refused("a symlink without a target", stepOf(create(inode.Root, newLink())), change.ErrInvalid)
		f.refused("a symlink with an empty Write", stepOf(create(inode.Root, newLink()), write(created, 0, nil)), change.ErrInvalid)
		f.refused("a symlink with 4,097 bytes", stepOf(create(inode.Root, newLink()), write(created, 0, long)), change.ErrInvalid)
		f.refused("a stored symlink cut to 0", stepOf(resize(10, 0)), change.ErrInvalid)
		f.refused("a stored symlink that becomes too long", stepOf(write(11, 0, long)), change.ErrInvalid)
		f.do(create(inode.Root, newLink()), write(created, 0, long), resize(created, 4096))
		f.settle()
	})
}

// TestDirectoriesAndVerifiers covers ADR 0068 §13: Create judges a directory without its number,
// so its parent can be the directory in which it is made. A verifier is only for an empty file.
func TestDirectoriesAndVerifiers(t *testing.T) {
	const d inode.Number = 2
	setup := func(t *testing.T) *filesystem {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileB: build(t, fullModel(slot, 200))})
		f.stock(map[inode.Number]inode.Record{d: newDir(inode.Root), 20: newVerified()})
		return f
	}
	t.Run("a directory in directory 2", func(t *testing.T) {
		f := setup(t)
		c := f.call(create(d, newDir(d)))
		f.finish(c)
		inner := f.call(create(c.made, newDir(c.made)))
		f.finish(inner)
		f.point()
		f.do(setRecord(inner.made, withMode(f.record(inner.made), 0o700)), free(c.made, d))
		f.settle()
	})
	cleared := func(r inode.Record) inode.Record {
		r.ClearVerifier()
		return r
	}
	t.Run("a verifier", func(t *testing.T) {
		f := setup(t)
		r := newVerified()
		withData := []op{create(d, r), write(created, 0, []byte{1})}
		f.refused("Create with a verifier, and a Write", stepOf(withData...), change.ErrInvalid)
		f.refused("a Write to a stored file with a verifier", stepOf(write(20, 0, []byte{1})), change.ErrInvalid)
		f.refused("a Resize of a stored file with a verifier", stepOf(resize(20, 5)), change.ErrInvalid)
		f.do(append(withData, setRecord(created, cleared(r)))...)
		c := f.call(create(d, r))
		f.finish(c)
		f.refused("a Write to a new file with a verifier", stepOf(write(c.made, 0, []byte{1})), change.ErrInvalid)
		f.point()
		f.do(write(c.made, 0, []byte{1}), setRecord(c.made, cleared(r)))
		f.do(setRecord(20, cleared(f.record(20))), write(20, 5, []byte{1}))
		f.settle()
	})
	t.Run("a Write that a Resize takes back", func(t *testing.T) {
		f := setup(t)
		f.do(create(d, newVerified()), write(created, 0, []byte{1}), resize(created, 0))
		f.settle()
	})
}

// TestErrorsOfRecords covers the errors of SetRecord, Create and Free (ADR 0068 §13), and which
// comes first where two hold.
func TestErrorsOfRecords(t *testing.T) {
	const (
		emptyDir inode.Number = 4
		fullDir  inode.Number = 5
		freed    inode.Number = 6
		none     inode.Number = 50
	)
	setup := func(t *testing.T) *filesystem {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, 3*slot)), fileB: build(t, fullModel(slot, 200))})
		names := newDir(inode.Root)
		names.Dir.Size, names.Dir.Count, names.Dir.Name = 500, 10, seal.Name{1}
		f.stock(map[inode.Number]inode.Record{emptyDir: newDir(inode.Root), fullDir: names, freed: newFile()})
		return f
	}
	with := func(r inode.Record, edit func(r *inode.Record)) inode.Record {
		edit(&r)
		return r
	}
	badMode := func(r inode.Record) inode.Record { return withMode(r, 0o10000) }

	t.Run("wrong numbers need no block", func(t *testing.T) {
		f := setup(t)
		for _, n := range []inode.Number{0, inode.MaxNumber + 1, math.MaxUint64} {
			for _, o := range []op{setRecord(n, newFile()), setRecord(n, badMode(newFile())), create(n, newFile()), free(n, inode.Root), free(n, 0)} {
				c := f.newCall(o.do)
				f.still(o.String(), func() {
					if _, err := c.run(); !errors.Is(err, change.ErrInvalid) || c.fetches != 0 {
						f.fatal("%v = %v after %d fetches, want ErrInvalid at the first look (ADR 0068 §13)", o, err, c.fetches)
					}
				})
			}
		}
		f.settle()
	})
	t.Run("the block of the record comes before the rest", func(t *testing.T) {
		f := setup(t)
		for _, o := range []op{
			setRecord(none, badMode(newFile())),
			setRecord(fileA, badMode(newFile())),
			create(none, newFile()),
			create(fileA, badMode(newFile())),
			create(emptyDir, badMode(newFile())),
			free(none, inode.Root),
			free(inode.Root, inode.Root),
			free(fileA, 0),
			free(fullDir, inode.Root),
		} {
			c := f.newCall(o.do)
			c.room = muchRoom
			f.still(o.String(), func() {
				if err := c.look(); !errors.Is(err, change.ErrAgain) || len(c.need.Refs()) == 0 {
					f.fatal("the first Look of %v = %v with %d Refs, want ErrAgain for the block of the record (ADR 0068 §13)", o, err, len(c.need.Refs()))
				}
				if _, err := c.run(); !errors.Is(err, change.ErrInvalid) {
					f.fatal("%v = %v, want ErrInvalid (ADR 0068 §13)", o, err)
				}
			})
		}
		f.settle()
	})
	t.Run("ErrInvalid", func(t *testing.T) {
		f := setup(t)
		a, d := f.record(fileA), f.record(emptyDir)
		f.do(free(freed, inode.Root))
		for _, tc := range []struct {
			name string
			ops  []op
		}{
			{"SetRecord with another Generation", []op{setRecord(fileA, with(a, func(r *inode.Record) { r.Generation++ }))}},
			{"SetRecord with another BTime", []op{setRecord(fileA, with(a, func(r *inode.Record) { r.BTime++ }))}},
			{"SetRecord with another Type", []op{setRecord(fileA, with(newLink(), func(r *inode.Record) { r.Generation, r.BTime = a.Generation, a.BTime }))}},
			{"SetRecord with a wrong Mode", []op{setRecord(fileA, badMode(a))}},
			{"SetRecord with no link", []op{setRecord(fileA, with(a, func(r *inode.Record) { r.NLink = 0 }))}},
			{"SetRecord with a Change of 0", []op{setRecord(fileA, with(a, func(r *inode.Record) { r.Change = 0 }))}},
			{"SetRecord with a Parent for a file", []op{setRecord(fileA, with(a, func(r *inode.Record) { r.Parent = 1 }))}},
			{"SetRecord that adds a verifier", []op{setRecord(fileA, with(a, func(r *inode.Record) { r.Exclusive = true }))}},
			{"SetRecord of a directory that is its own Parent", []op{setRecord(emptyDir, with(d, func(r *inode.Record) { r.Parent = emptyDir }))}},
			{"SetRecord of a directory with 1 link", []op{setRecord(emptyDir, with(d, func(r *inode.Record) { r.NLink = 1 }))}},
			{"SetRecord of the root with another Parent",
				[]op{setRecord(inode.Root, with(f.record(inode.Root), func(r *inode.Record) { r.Parent = emptyDir }))}},
			{"SetRecord of a free record", []op{setRecord(none, a)}},
			{"SetRecord of an object that the live set freed", []op{setRecord(freed, newFile())}},
			{"SetRecord after a Free in the step", []op{free(fileA, 1), setRecord(fileA, a)}},
			{"Write after a Free in the step", []op{free(fileA, 1), write(fileA, 0, []byte{1})}},
			{"Resize after a Free in the step", []op{free(fileA, 1), resize(fileA, 0)}},
			{"Free after a Free in the step", []op{free(fileA, 1), free(fileA, 1)}},
			{"Create in a file", []op{create(fileA, newFile())}},
			{"Create in a free record", []op{create(none, newFile())}},
			{"Create in a directory that the step freed", []op{free(emptyDir, 1), create(emptyDir, newFile())}},
			{"Create without a Generation", []op{create(1, with(newFile(), func(r *inode.Record) { r.Generation = 0 }))}},
			{"Create with a wrong Type", []op{create(1, with(newFile(), func(r *inode.Record) { r.Type = 3 }))}},
			{"Create with a wrong Mode", []op{create(1, badMode(newFile()))}},
			{"Create of a directory with 1 link", []op{create(1, with(newDir(1), func(r *inode.Record) { r.NLink = 1 }))}},
			{"Create of a directory without a Parent", []op{create(1, newDir(0))}},
			{"Create of a file with a Parent", []op{create(1, with(newFile(), func(r *inode.Record) { r.Parent = 1 }))}},
			{"a verifier that is not set", []op{create(1, with(newFile(), func(r *inode.Record) { r.Verifier[0] = 1 }))}},
			{"a second Create", []op{create(1, newFile()), create(emptyDir, newFile())}},
			{"a second Create after a Free", []op{create(1, newFile()), free(created, 1), create(1, newFile())}},
			{"a second Create with a wrong record", []op{create(1, newFile()), create(1, badMode(newFile()))}},
			{"Free of the root", []op{free(1, 1)}},
			{"Free of the root, with a wrong directory", []op{free(1, 0)}},
			{"Free with directory 0", []op{free(fileA, 0)}},
			{"Free with a directory above the largest number", []op{free(fileA, inode.MaxNumber+1)}},
			{"Free of a free record", []op{free(none, 1)}},
			{"Free of an object that the live set freed", []op{free(freed, 1)}},
			{"Free of a directory with names", []op{free(fullDir, 1)}},
			{"a sound SetRecord, and then a wrong one", []op{setRecord(fileA, withMode(a, 0o700)), setRecord(fileA, badMode(a))}},
		} {
			f.refused(tc.name, stepOf(tc.ops...), change.ErrInvalid)
		}

		// The directory of a Free is only a hint, so any number is right. What is judged is judged
		// at each call: the directory with names can still have its record changed.
		f.do(free(emptyDir, inode.MaxNumber), setRecord(fullDir, withMode(f.record(fullDir), 0o711)))
		f.settle()
	})
	t.Run("Object after a Create and a Free", func(t *testing.T) {
		f := setup(t)
		f.refused("Object of a freed number", stepThen(lookUp(fileA), free(fileA, 1)), errOwn)
		f.settle()
	})
	for what, damage := range map[string]func(raw *inode.Raw){
		"a damaged record": func(raw *inode.Raw) { raw[61] = 1 },
		"a newer record":   func(raw *inode.Raw) { raw[60] = 0x10 },
	} {
		t.Run(what, func(t *testing.T) {
			f := setup(t)
			raw := f.spoil(fileA, damage)
			_, _, want := f.codec.Judge(fileA, &raw)
			for _, o := range []op{
				setRecord(fileA, newFile()),
				setRecord(fileA, badMode(newFile())),
				create(fileA, newFile()),
				create(fileA, badMode(newFile())),
				free(fileA, inode.Root),
				free(fileA, 0),
			} {
				f.still(o.String(), func() {
					if _, err := f.newCall(o.do).run(); err == nil || !reflect.DeepEqual(err, want) {
						f.fatal("%v = %v, want the error of Codec.Judge, %v (ADR 0068 §13)", o, err, want)
					}
				})
			}

			// A creation takes a number beside the damaged record.
			f.born(inode.Root)
			f.settle()
		})
	}
}

// TestSecondCreate covers ADR 0068 §13: a second Create in one run gives ErrInvalid, also if the
// first one was refused. A step that ignores both errors changes nothing and takes no number.
func TestSecondCreate(t *testing.T) {
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, slot)), fileB: build(t, fullModel(slot, 200))})
	for _, tc := range []struct {
		name string
		d    inode.Number
		r    inode.Record
	}{
		{"a Create in a regular file", fileA, newFile()},
		{"a Create in a free number", 50, newFile()},
		{"a Create in number 0", 0, newFile()},
		{"a Create with a wrong Mode", inode.Root, withMode(newFile(), 0o10000)},
	} {
		sound := newFile()
		var first, second error
		both := func(s *change.Step) {
			_, first = s.Create(tc.d, tc.r)
			_, second = s.Create(inode.Root, sound)
		}
		check := func() {
			t.Helper()
			if !errors.Is(first, change.ErrInvalid) || !errors.Is(second, change.ErrInvalid) {
				f.fatal("%s, and then a sound one, give %v and %v, want ErrInvalid for both (ADR 0068 §13)", tc.name, first, second)
			}
		}
		f.refused(tc.name+", and then a sound one", func(s *change.Step) error {
			both(s)
			return second
		}, change.ErrInvalid)
		check()
		f.still(tc.name+", and a step that ignores both errors", func() {
			c := f.newCall(func(s *change.Step) error {
				both(s)
				return nil
			})
			c.room = muchRoom
			set, err := c.run()
			check()
			if err != nil || set != f.newest() || c.spends != 0 {
				f.fatal("the step gives the set %d and %v, and calls Spend %d times, want %d, nil and no call (ADR 0068 §13)", set, err, c.spends,
					f.newest())
			}
		})
	}
	f.wantNumber("after the refused ones", f.born(inode.Root), 4)
	f.settle()
}

// TestAttributesAreNoData covers ADR 0068 §13: Files leaves out a file and a symlink of which only
// the attributes changed. A Write of 0 bytes and a Resize to the same size change no data.
func TestAttributesAreNoData(t *testing.T) {
	const link inode.Number = 10
	file, target := build(t, fullModel(slot, 2*slot)), build(t, fullModel(slot, 300))
	for _, withEmpty := range []bool{false, true} {
		t.Run(fmt.Sprintf("with a Write of 0 bytes and a Resize to the same size: %v", withEmpty), func(t *testing.T) {
			f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file})
			r := newLink()
			r.Tree = target.root
			f.stock(map[inode.Number]inode.Record{link: r}, target.blocks...)
			f.models[link] = target.model.clone()
			ops := []op{setRecord(fileA, withMode(f.record(fileA), 0o700)), setRecord(link, withMode(f.record(link), 0o711))}
			if withEmpty {
				ops = append(ops, write(fileA, 100, nil), resize(fileA, 2*slot), write(link, 0, nil), resize(link, 300))
			}
			f.do(ops...)
			check := func(when string) {
				t.Helper()
				for _, n := range []inode.Number{fileA, link} {
					if v := f.sets.ViewObject(n); !v.HasRecord || v.HasSize || v.IsNew || v.IsGone {
						f.fatal("%s, the view of %d has HasRecord %v, HasSize %v, IsNew %v and IsGone %v, want only HasRecord (ADR 0068 §13)", when, n,
							v.HasRecord, v.HasSize, v.IsNew, v.IsGone)
					}
				}
			}
			check("after the step")
			p := f.seal()
			check("after the seal")
			records := p.z.Records()
			if len(p.z.Files()) != 0 || len(records) != 2 || records[0].Number != fileA || records[1].Number != link || !records[0].HasRecord ||
				!records[1].HasRecord {
				f.fatal("the sealed set has %d files and the records %+v, want no file, and %d and %d with HasRecord (ADR 0068 §13)", len(p.z.Files()),
					records, fileA, link)
			}
			p.make()
			p.giveBack()
			check("after the giving back")
			f.settle()
		})
	}
}

// TestUsedAndCount covers Size, Used and Count of Object by hand (ADR 0068 §13). Used is an estimate:
// the stored value and the bytes of the chunks that each set changed, and at most the size.
func TestUsedAndCount(t *testing.T) {
	compare := func(f *filesystem, when string, got change.Object, size, used uint64, count uint32) {
		f.t.Helper()
		if got.Size != size || got.Used != used || got.Count != count {
			f.fatal("%s, Object has Size %d, Used %d and Count %d, want %d, %d and %d (ADR 0068 §13)", when, got.Size, got.Used, got.Count, size, used,
				count)
		}
	}

	// later asks in a step of its own.
	later := func(f *filesystem, when string, n inode.Number, size, used uint64, count uint32) {
		f.t.Helper()
		var got change.Object
		_, err := f.newCall(func(s *change.Step) (err error) {
			got, _, err = s.Object(n)
			return err
		}).run()
		f.must(err)
		compare(f, when, got, size, used, count)
	}

	// within does a step, and asks for the object of its first op at the end of the same run.
	within := func(f *filesystem, when string, size, used uint64, ops ...op) inode.Number {
		f.t.Helper()
		f.note("a step: %v", ops)
		c := f.call(ops...)
		inner := c.step
		var got change.Object
		c.step = func(s *change.Step) error {
			err := inner(s)
			if err == nil {
				got, _, err = s.Object(ops[0].with(c.made).n)
			}
			return err
		}
		f.finish(c)
		compare(f, when+", in the same step", got, size, used, 0)
		return ops[0].with(c.made).n
	}

	t.Run("a new file", func(t *testing.T) {
		f := stocked(t, used20())
		n := within(f, "after a Create", 0, 0, create(inode.Root, newFile()))
		later(f, "after a Create", n, 0, 0, 0)
		within(f, "after a Write", 5000, 5000, write(n, 0, someBytes(1, 5000)))
		later(f, "after a Write", n, 5000, 5000, 0)

		// Inside this step the second chunk still counts with its old length.
		f.do(write(n, 5000, someBytes(2, 1000)))
		later(f, "after a Write that makes a chunk longer", n, 6000, 6000, 0)

		n = within(f, "after a Create and a Write", 5000, 5000, create(inode.Root, newFile()), write(created, 0, someBytes(3, 5000)))
		later(f, "after a Create and a Write", n, 5000, 5000, 0)
		f.settle()
		later(f, "after a stored point", n, 5000, 5000, 0)
	})
	t.Run("a stored file with holes", func(t *testing.T) {
		const size = 8 * slot
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, newModel(slot, size, run{0, 2}))})
		later(f, "without a change", fileA, size, 2*slot, 0)
		within(f, "after a Write into a hole", size, 3*slot, write(fileA, 4*slot, someBytes(1, slot)))
		later(f, "after a Write into a hole", fileA, size, 3*slot, 0)

		// The chunk counts one time for each set.
		p := f.seal()
		later(f, "after the seal", fileA, size, 3*slot, 0)
		f.do(write(fileA, 4*slot, someBytes(2, slot)))
		later(f, "after a Write to the sealed chunk", fileA, size, 4*slot, 0)
		p.end()
		later(f, "after the end of the point", fileA, size, 4*slot, 0)
		f.settle()
		later(f, "after both points", fileA, size, 3*slot, 0)
	})
	t.Run("never more than the size", func(t *testing.T) {
		const size = 2 * slot
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, size))})
		within(f, "after a Write over a chunk", size, size, write(fileA, 0, someBytes(1, slot)))
		f.seal()
		f.do(write(fileA, 0, someBytes(2, slot)))
		later(f, "after a Write to the sealed chunk", fileA, size, size, 0)
		f.settle()
	})
	t.Run("a number that is used again", func(t *testing.T) {
		f := stocked(t, used20())
		n := f.born(inode.Root, write(created, 0, someBytes(1, 5000)))
		f.point()
		f.do(free(n, inode.Root))
		f.point()
		again := within(f, "after a Create with an old number", 0, 0, create(inode.Root, newFile()))
		f.wantNumber("after the removal was stored", again, n)
		later(f, "after a Create with an old number", n, 0, 0, 0)
		f.do(write(n, 0, someBytes(2, 100)))
		later(f, "after a Write to the second object", n, 100, 100, 0)
		f.settle()
	})
	t.Run("a stored directory with names", func(t *testing.T) {
		const d inode.Number = 5
		names := newDir(inode.Root)
		names.Dir.Size, names.Dir.Count, names.Dir.Name = 500, 10, seal.Name{1}
		f := stocked(t, map[inode.Number]inode.Record{d: names})
		later(f, "without a change", d, 500, 500, 10)
		f.do(setRecord(d, withMode(f.record(d), 0o711)))
		later(f, "after a SetRecord", d, 500, 500, 10)
		f.settle()
		later(f, "after a stored point", d, 500, 500, 10)
		later(f, "without a name", inode.Root, 0, 0, 0)
	})
}

// stepThen is a step that does these ops, and then last.
func stepThen(last func(*change.Step) error, ops ...op) func(*change.Step) error {
	first := stepOf(ops...)
	return func(s *change.Step) error {
		if err := first(s); err != nil {
			return err
		}
		return last(s)
	}
}

// TestChargeOfRecords covers the charge of records, by hand (ADR 0068 §8). The inode file has one
// block, so no node.
func TestChargeOfRecords(t *testing.T) {
	files := map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, slot))}
	if firstCharge != 134_144 {
		t.Fatalf("the first change of an object is %d by the formula of the test, want 134,144 (ADR 0068 §8)", firstCharge)
	}
	t.Run("SetRecord", func(t *testing.T) {
		f := newFilesystem(t, slot, files)
		f.costs(firstCharge, setRecord(fileA, withMode(f.record(fileA), 0o700)))
		f.costs(0, setRecord(fileA, withMode(f.record(fileA), 0o711)))
		f.costs(objectCharge, setRecord(inode.Root, withMode(f.record(inode.Root), 0o711)))
		f.costs(objectCharge, create(inode.Root, newFile()))
		f.costs(objectCharge, create(inode.Root, newFile()), free(created, inode.Root))
		p := f.seal()

		// The sealed set holds the old block. Each set pays for its object.
		live := objectCharge + inodeCharge
		f.costs(live, setRecord(fileA, withMode(f.record(fileA), 0o722)))
		f.wantCharges("after a SetRecord during the point", live, firstCharge+3*objectCharge)
		p.giveBack()
		f.wantCharges("after the giving back", firstCharge+3*objectCharge, 0)
		f.settle()
	})
	t.Run("Create and Free in one step", func(t *testing.T) {
		f := newFilesystem(t, slot, files)
		f.costs(firstCharge, create(inode.Root, newFile()), free(created, inode.Root))
		f.settle()
	})
	t.Run("Free", func(t *testing.T) {
		f := newFilesystem(t, slot, files)
		f.costs(firstCharge, free(fileA, inode.Root))
		f.settle()
	})
}

// near is an inode file of 3,276 blocks with two nodes. The first half has a used record in each
// second block up to 818, so 820 entries. The second half has the same up to block last of it,
// and its last block is used. With last 818 both have 1,641 entries together, and with 816 they
// have 1,639. A block that becomes all zeros takes 2 away, and the two nodes join at 1,638.
func near(last uint64) map[inode.Number]inode.Record {
	records := make(map[inode.Number]inode.Record)
	for b := uint64(0); b <= 818; b += 2 {
		fill(records, b, 5, 6)
	}
	for b := uint64(0); b <= last; b += 2 {
		fill(records, nodeSlots+b, 5, 6)
	}
	fill(records, 2*nodeSlots-1, 5, 6)
	return records
}

// TestZeroBlocksJoin covers ADR 0068 §3 and §13: the blocks of the inode file in which no record
// is in use count in Zeros, of both sets and of the step. Two of them together allow a join of the
// two nodes, and one alone does not. The point must find the second node held.
func TestZeroBlocksJoin(t *testing.T) {
	records := near(818)
	fill(records, 100, 5, 7)
	x1, x2, y := at(100, 5), at(100, 6), at(200, 5)
	frees := func(numbers ...inode.Number) [][]op {
		var steps [][]op
		for _, n := range numbers {
			steps = append(steps, []op{free(n, inode.Root)})
		}
		return steps
	}
	together := [][]op{{free(x1, inode.Root), free(x2, inode.Root), free(y, inode.Root)}}
	for _, tc := range []struct {
		name           string
		before, during [][]op
		fails          bool
		after          [][]op
	}{
		{"in one step", nil, nil, false, together},
		{"in three steps", nil, nil, false, frees(x1, x2, y)},
		{"one block before a seal, and one after it", frees(x1, x2), frees(y), false, nil},
		{"one block before a seal, and one after the point failed", frees(x1, x2), nil, true, frees(y)},
		{"one block in both sets, and a point that fails", frees(x1), frees(x2), true, frees(y)},
		{"one block in both sets, and a stored point", frees(x1), frees(x2), false, frees(y)},
		{"both blocks after the seal", frees(x1), frees(x2, y), false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := stocked(t, records)
			f.quiet = true
			if all := f.children(); len(all) != 2 || all[0].entries+all[1].entries != 1641 {
				f.fatal("the inode file has the nodes %+v, want two with 1,641 entries together (ADR 0064 §2)", all)
			}
			do := func(steps [][]op) {
				for _, ops := range steps {
					f.do(ops...)
				}
			}
			do(tc.before)
			if len(tc.before) > 0 {
				p := f.seal()
				do(tc.during)
				p.make()
				if tc.fails {
					p.giveBack()
				} else {
					p.end()
					f.letGoAll()
				}
			}
			do(tc.after)
			if f.root.Tree.Depth != 2 {
				f.fatal("the nodes have joined before the last point, so the case shows nothing (ADR 0064 §2)")
			}
			f.point()
			if f.root.Tree.Depth != 1 {
				f.fatal("the inode file has the depth %d after the last point, want 1, since its nodes join (ADR 0064 §2)", f.root.Tree.Depth)
			}
			f.settle()
		})
	}
}

// TestBlockIsUsedAgain covers ADR 0068 §13: the sealed set takes the last record out of a block, and
// the live set makes one in it. The stored file is right after a point that fails and one that is
// stored.
func TestBlockIsUsedAgain(t *testing.T) {
	for _, fails := range []bool{false, true} {
		t.Run(fmt.Sprintf("the point fails: %v", fails), func(t *testing.T) {
			d := at(3, 0)
			records := map[inode.Number]inode.Record{d: newDir(inode.Root), at(9, 0): newFile()}
			fill(records, 3, 0, inode.PerBlock)
			f := stocked(t, records)
			f.do(free(at(9, 0), inode.Root))
			p := f.seal()
			if n := f.born(d); blockOf(n) != 9 {
				f.fatal("the creation gets %d in block %d, want block 9, which the Free taught (ADR 0065 §7, ADR 0068 §13)", n, blockOf(n))
			}
			p.make()
			if fails {
				p.giveBack()
			} else {
				p.end()
			}
			f.born(d)
			f.settle()
		})
	}
}

// TestTwoCallsGetTwoNumbers covers ADR 0065 §6: no number is given to two running calls.
func TestTwoCallsGetTwoNumbers(t *testing.T) {
	f := stocked(t, nil)
	var calls []*call
	for range 5 {
		c := f.creation(inode.Root)
		f.must(c.prepare())
		calls = append(calls, c)
	}

	// The placer learns the block anew, and the numbers are still held.
	f.avoid(200)
	calls = append(calls, f.creation(inode.Root))
	seen := make(map[inode.Number]bool)
	for _, c := range calls {
		f.finish(c)
		seen[c.made] = true
	}
	if len(seen) != len(calls) {
		f.fatal("%d creations got the numbers %v (ADR 0065 §6)", len(calls), seen)
	}
	f.settle()
}

// TestCreationsAtOnce covers ADR 0065 §6 and ADR 0068 §2 under the race detector: many creations,
// points that fail and that are stored, and LetGo. No number comes two times.
func TestCreationsAtOnce(t *testing.T) {
	const writers, each = 8, 40
	f := stocked(t, map[inode.Number]inode.Record{2: newDir(inode.Root), at(1, 0): newDir(inode.Root)})
	inodes := f.root.Inodes
	dirs := []inode.Number{inode.Root, 2, at(1, 0)}
	var made [writers][]inode.Number
	var errs [writers]error
	var all sync.WaitGroup
	var left atomic.Int64
	left.Store(writers)
	for w := range writers {
		all.Add(1)
		go func() {
			defer all.Done()
			defer left.Add(-1)
			for i := range each {
				var n inode.Number
				r := newFile()
				c := f.newCall(func(s *change.Step) (err error) {
					n, err = s.Create(dirs[(w+i)%len(dirs)], r)
					return err
				})
				c.room = muchRoom
				if _, err := c.run(); err != nil {
					errs[w] = fmt.Errorf("creation %d of writer %d: %w", i, w, err)
					return
				}
				made[w] = append(made[w], n)
			}
		}()
	}
	points := 0
	var last *point
	var failed error
	for failed == nil {
		done := left.Load() == 0
		z := f.sets.Seal()
		if z == nil {
			if done {
				break
			}
			time.Sleep(20 * time.Microsecond)
			continue
		}
		p := f.pointOf(z)
		if failed = p.build(); failed != nil {
			break
		}
		if points++; points%3 == 1 {
			f.sets.GiveBack(z)
			continue
		}
		failed = p.commit()
		last = p
	}
	all.Wait()
	if err := errors.Join(append(errs[:], failed)...); err != nil {
		t.Fatalf("%v", err)
	}
	seen := make(map[inode.Number]bool)
	for _, numbers := range made {
		for _, n := range numbers {
			if seen[n] {
				t.Errorf("two creations got the number %d (ADR 0065 §6)", n)
			}
			seen[n] = true
		}
	}
	if want := inodes + writers*each; last == nil || last.root.Inodes != want {
		t.Errorf("the last of %d points has not the %d used records that the calls made (ADR 0065 §3)", points, want)
	}
}

// used20 is an inode file of one block, in which 21 is the lowest free number.
func used20() map[inode.Number]inode.Record {
	records := make(map[inode.Number]inode.Record)
	fill(records, 0, 0, 21)
	return records
}

// TestFreedNumberWaits covers ADR 0065 §6: a number that was freed does not come before the end of
// the point that stores its removal. The harness checks each number that a creation gets.
func TestFreedNumberWaits(t *testing.T) {
	f := stocked(t, used20())
	f.do(free(5, inode.Root))
	f.avoid(200)
	f.wantNumber("before the seal", f.born(inode.Root), 21)
	p := f.seal()
	f.wantNumber("during the point", f.born(inode.Root), 22)
	p.make()
	p.giveBack()
	f.avoid(201)
	f.wantNumber("after a point that failed", f.born(inode.Root), 23)
	p = f.seal()
	f.avoid(202)
	f.wantNumber("during the next point", f.born(inode.Root), 24)
	p.end()
	f.wantNumber("after the end of the point", f.born(inode.Root), 5)
	f.settle()
}

// TestFreedNumberComesBack covers ADR 0068 §13: Free teaches the block of the object. So the
// numbers come back after the End, also from another block than that of the directory.
func TestFreedNumberComesBack(t *testing.T) {
	records, d := spread(1)
	f := stocked(t, records)
	f.do(freeEight(5, d)...)
	f.point()
	f.letGoAll()
	if n := f.born(d); n < at(5, 0) || n > at(5, 7) {
		f.fatal("a creation in %d gets %d, want one of the 8 numbers from %d on, which it freed (ADR 0065 §7, ADR 0068 §13)", d, n, at(5, 0))
	}
	f.settle()
}

// TestNumberOfASealedCreation covers ADR 0068 §13: a number that is new in the sealed set, or that
// a failed point had sealed as new, is not given out before the next End. Avoid of another number
// makes the placer learn the block anew, so only the list of §13 keeps the number back.
func TestNumberOfASealedCreation(t *testing.T) {
	t.Run("freed during the point", func(t *testing.T) {
		f := stocked(t, used20())
		n := f.born(inode.Root)
		p := f.seal()
		f.do(free(n, inode.Root))
		f.avoid(200)
		f.wantNumber("during the point", f.born(inode.Root), n+1)
		p.end()
		f.avoid(201)
		f.wantNumber("after the end, with the object in the stored root", f.born(inode.Root), n+2)
		f.point()
		f.wantNumber("after the end of the set that freed it", f.born(inode.Root), n)
		f.settle()
	})
	t.Run("made and freed before the seal", func(t *testing.T) {
		f := stocked(t, used20())
		n := f.born(inode.Root)
		f.do(free(n, inode.Root))
		p := f.seal()
		f.avoid(200)
		f.wantNumber("during the point", f.born(inode.Root), n+1)
		p.end()
		f.wantNumber("after the end", f.born(inode.Root), n)
		f.settle()
	})
	t.Run("freed after a point that failed", func(t *testing.T) {
		f := stocked(t, used20())
		n := f.born(inode.Root)
		p := f.seal()
		p.make()
		p.giveBack()
		f.do(free(n, inode.Root))
		f.avoid(200)
		f.wantNumber("after the point failed", f.born(inode.Root), n+1)
		f.point()
		f.wantNumber("after the next End", f.born(inode.Root), n)
		f.settle()
	})
	t.Run("made and freed before the seal of a point that failed", func(t *testing.T) {
		f := stocked(t, used20())
		n := f.born(inode.Root)
		f.do(free(n, inode.Root))
		p := f.seal()
		p.make()
		p.giveBack()
		f.avoid(200)

		// The point had no such object as present, so its number can be used again at once.
		f.wantNumber("after the point failed", f.born(inode.Root), n)
		f.point()
		f.wantNumber("after the next End", f.born(inode.Root), n+1)
		f.settle()
	})
}

// TestNumberUsedAgainInOneSet covers ADR 0068 §13: an object is made and freed, and its number is
// used again before the seal. After the End no other call gets it.
func TestNumberUsedAgainInOneSet(t *testing.T) {
	f := stocked(t, used20())
	n := f.born(inode.Root)
	f.do(write(n, 10, someBytes(1, 5000)))
	f.do(free(n, inode.Root))
	f.avoid(200)
	f.wantNumber("after the Free in the same set", f.born(inode.Root), n)

	// The second object begins without data. The harness reads it.
	f.point()
	f.wantNumber("after the end of the point", f.born(inode.Root), n+1)
	f.avoid(201)
	f.wantNumber("with the block learned anew", f.born(inode.Root), n+2)
	f.settle()
}

// TestSealTakesAHeldNumber covers ADR 0068 §13: a call holds a number that was made and freed in
// the live set, and a seal makes it unusable. Apply gives it up, and the call takes another one.
func TestSealTakesAHeldNumber(t *testing.T) {
	const n, other inode.Number = 254, 255
	records := make(map[inode.Number]inode.Record)
	fill(records, 0, 0, uint64(n))
	f := stocked(t, records)
	f.wantNumber("at the beginning", f.born(inode.Root), n)
	f.do(free(n, inode.Root))
	f.avoid(other)

	c := f.creation(inode.Root)
	f.must(c.prepare())
	f.wantNumber("in a look before the seal", c.made, n)
	p := f.seal()
	f.still("an Apply whose number is new in the sealed set", func() {
		if _, err := c.apply(); !errors.Is(err, change.ErrAgain) {
			f.fatal("Apply = %v, want ErrAgain, since the sealed set has the object %d as new (ADR 0068 §13)", err, n)
		}
	})
	c.rounds = 0
	f.finish(c)
	if c.rounds > mostLooks {
		f.fatal("the creation needs %d more looks, want at most %d (ADR 0068 §13)", c.rounds, mostLooks)
	}
	p.end()
	f.wantNumber("after the end of the point", f.born(inode.Root), n)
	f.settle()
}

// TestAvoid covers ADR 0068 §13: no creation gets a number that Avoid was given, and Avoid changes
// neither set.
func TestAvoid(t *testing.T) {
	t.Run("a free number and one that is freed later", func(t *testing.T) {
		f := stocked(t, used20())
		f.do(setRecord(3, withMode(f.record(3), 0o700)))
		f.still("Avoid", func() {
			f.avoid(21)
			f.avoid(7)
			f.avoid(7)
		})
		f.do(free(7, inode.Root))
		f.wantNumber("after an Avoid", f.born(inode.Root), 22)
		f.point()
		f.wantNumber("after a point", f.born(inode.Root), 23)
		f.settle()
		f.wantNumber("after another point", f.born(inode.Root), 24)
		f.settle()
	})
	t.Run("a number that is held, between two looks", func(t *testing.T) {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, 2*slot))})
		c := f.creation(inode.Root, write(fileA, 100, someBytes(1, 50)))
		held := inode.Number(0)
		for held == 0 {
			err := c.look()
			if !errors.Is(err, change.ErrAgain) {
				f.fatal("Look = %v before a look that holds a number and misses a block, want ErrAgain, or the case shows nothing (ADR 0068 §3)", err)
			}
			held = c.made
			if held != 0 {
				f.avoid(held)
			}
			f.must(c.handle(err))
		}
		f.finish(c)
		if c.made == held {
			f.fatal("the creation gets %d, which was given to Avoid between two looks (ADR 0068 §13)", held)
		}
		f.settle()
	})
	t.Run("a number that is held, before the Apply", func(t *testing.T) {
		f := stocked(t, used20())
		c := f.creation(inode.Root)
		f.must(c.prepare())
		held := c.made
		f.avoid(held)
		f.still("an Apply whose number is avoided", func() {
			if _, err := c.apply(); !errors.Is(err, change.ErrAgain) {
				f.fatal("Apply = %v, want ErrAgain, since its number %d was given to Avoid (ADR 0068 §13)", err, held)
			}
		})
		f.finish(c)
		if c.made == held {
			f.fatal("the creation gets %d, which was given to Avoid before its Apply (ADR 0068 §13)", held)
		}
		f.settle()
	})
}

// TestAvoidListIsFull covers ADR 0068 §3 and §13: the list of Avoid has at most 65,536 numbers. When
// it is full, new objects get numbers past every block, no freed number comes back until a restart,
// and no creation asks for the last block.
func TestAvoidListIsFull(t *testing.T) {
	const last = 7
	d := at(3, 0)
	setup := func(t *testing.T) *filesystem {
		records := map[inode.Number]inode.Record{d: newDir(inode.Root)}
		fill(records, 3, 0, 20)
		fill(records, 5, 0, 48)
		fill(records, last, 0, 1)
		return stocked(t, records)
	}
	fillList := func(f *filesystem) {
		f.t.Helper()
		f.still("Avoid of many numbers", func() {
			f.note("Avoid of 65,600 numbers far past the end")
			for i := range uint64(65_600) {
				n := at(1_000_000, i)
				f.avoided[n] = true
				f.sets.Avoid(n)
			}
		})
	}
	wantPast := func(f *filesystem, n inode.Number) {
		f.t.Helper()
		if blockOf(n) <= last {
			f.fatal("with a full list, a creation gets %d in block %d, want one past block %d, the last of the stored root (ADR 0068 §13)", n,
				blockOf(n), last)
		}
	}
	t.Run("a call holds a number", func(t *testing.T) {
		f := setup(t)
		c := f.creation(d)
		f.must(c.prepare())
		f.wantNumber("before the list is full", c.made, at(3, 20))
		fillList(f)
		f.finish(c)
		wantPast(f, c.made)
		f.settle()
	})
	t.Run("the first creation", func(t *testing.T) {
		f := setup(t)
		hint := f.inodeRef(last)
		fillList(f)
		for range 2 {
			c := f.creation(d)
			f.finish(c)
			wantPast(f, c.made)
			if c.asks[hint] != 0 || c.rounds > mostLooks {
				f.fatal("with a full list, a creation asks %d times for the last block, and needs %d looks, want 0 and at most %d (ADR 0068 §13)",
					c.asks[hint], c.rounds, mostLooks)
			}
		}
		f.settle()
	})
	t.Run("freed numbers", func(t *testing.T) {
		f := setup(t)
		f.do(free(at(3, 5), d))
		fillList(f)
		f.do(free(at(3, 6), d))
		n := f.born(d)
		wantPast(f, n)
		f.do(free(n, d))
		for range 2 {
			f.point()
			f.letGoAll()
			for range 3 {
				got := f.born(d)
				wantPast(f, got)
				if got == n {
					f.fatal("with a full list, a creation gets %d, which was freed, want no such number until a restart (ADR 0068 §3)", got)
				}
			}
		}
		f.settle()
		f.restart()
		f.wantNumber("after a restart", f.born(d), at(3, 5))
		f.settle()
	})
}

// TestNumberGoesBack covers ADR 0068 §13: a number goes back at Drop, and when a run ends without
// a Create or with another directory.
func TestNumberGoesBack(t *testing.T) {
	d := at(1, 5)
	records := used20()
	records[d] = newDir(inode.Root)
	f := stocked(t, records)
	c := f.creation(inode.Root)
	f.must(c.prepare())
	f.wantNumber("in the first look", c.made, 21)
	c.drop()
	f.wantNumber("after the Drop of the other call", f.born(inode.Root), 21)

	// The first call goes on, and gets another number.
	f.finish(c)
	f.wantNumber("after its own Drop", c.made, 22)

	// A run without a Create.
	c = f.creation(inode.Root)
	f.must(c.prepare())
	step := c.step
	c.step = lookUp(inode.Root)
	f.must(c.look())
	c.release()
	f.wantNumber("after a run of the other call without a Create", f.born(inode.Root), 23)
	c.step = step
	f.finish(c)
	f.wantNumber("when the other call goes on", c.made, 24)

	// A run whose Create names another directory, with a record in another block.
	c = f.creation(inode.Root)
	f.must(c.prepare())
	f.wantNumber("in the last call", c.made, 25)
	c.release()
	c.step = stepOf(create(d, newFile()))
	f.must(c.prepare())
	f.wantNumber("after a run of the other call with another directory", f.born(inode.Root), 25)
	c.drop()
	f.settle()
}

// TestFreeBetweenTwoPartsOfLetGo covers ADR 0068 §3: Apply marks what its step asks for. So a Free
// or a Create between two parts of the letting go loses no block that the next point needs.
func TestFreeBetweenTwoPartsOfLetGo(t *testing.T) {
	records, d := spread(1)
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, 0))})
	f.stock(records)
	f.do(free(at(5, 10), d), setRecord(at(7, 0), withMode(f.record(at(7, 0)), 0o700)))
	p := f.seal()
	f.born(d)

	// The file is stored, so each of its slots is a place. A new object needs only its record.
	f.do(write(fileA, 0, someBytes(1, 1100*slot)))
	p.end()
	if !f.letGo() {
		f.fatal("the first LetGo gives false, and the live set has more than 1,100 places, want true (ADR 0068 §3)")
	}
	f.do(free(at(5, 11), d))
	f.born(d)
	f.do(free(at(7, 0), d))
	f.letGoAll()
	f.point()
	f.settle()
}

// lossOf is a fault of one block: breaks puts it in place, and repair takes it away.
type lossOf struct {
	f     *filesystem
	r     block.Ref
	sound []byte
	err   error
}

// loss prepares a fault of a block of the store.
func (f *filesystem) loss(r block.Ref) *lossOf {
	f.t.Helper()
	sound, err := f.store.Fetch(context.Background(), r)
	f.must(err)
	return &lossOf{f: f, r: r, sound: sound}
}

// The faults of a block.
const (
	isWhole    = "whole" // no fault
	isMissing  = "missing"
	storeFails = "behind a store failure"
	isEmpty    = "empty"
	isShort    = "one byte short"
)

func (l *lossOf) breaks(fault string) {
	l.f.note("%v is now %s", l.r, fault)
	switch fault {
	case isMissing:
		l.err = missing(l.r)
		l.f.store.fail(l.r, l.err)
	case storeFails:
		l.err = &block.Error{Op: "fetch", Ref: l.r, Err: errors.New("503 from the store")}
		l.f.store.fail(l.r, l.err)
	case isEmpty:
		l.f.store.replace(l.r, nil)
	case isShort:
		l.f.store.replace(l.r, l.sound[:len(l.sound)-1])
	}
}

func (l *lossOf) repair() {
	l.f.note("%v is whole again", l.r)
	l.f.store.fail(l.r, nil)
	l.f.store.replace(l.r, l.sound)
}

// wantFewLooks checks how often a call looked, and how often it asked for a block.
func (f *filesystem) wantFewLooks(c *call, r block.Ref, asks int) {
	f.t.Helper()
	if c.asks[r] != asks || c.rounds > mostLooks {
		f.fatal("the creation asks %d times for the broken block, and needs %d looks, want %d and at most %d (ADR 0068 §13)", c.asks[r], c.rounds,
			asks, mostLooks)
	}
}

// fiveIsNext is a filesystem in which the next creation in d gets a number in block 5. The loss is
// that of this block.
func fiveIsNext(t *testing.T) (*filesystem, inode.Number, *lossOf) {
	t.Helper()
	records, d := spread(1)
	f := stocked(t, records)

	// Block 5 has 216 free records then, and d freed 8 of them.
	f.do(freeEight(5, d)...)
	f.know(at(5, 20))
	f.point()
	f.letGoAll()
	f.quiet = true
	return f, d, f.loss(f.inodeRef(5))
}

// TestLostBlockOfTheNumberAndARecord covers ADR 0068 §3 and §13: one look asks for a block for the
// number of a creation, and also for a record that the step names. Lost gives the error at once.
func TestLostBlockOfTheNumberAndARecord(t *testing.T) {
	const other = 5*inode.PerBlock + 20
	for _, name := range []string{"SetRecord", "Object"} {
		for _, isFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, before the Create: %v", name, isFirst), func(t *testing.T) {
				f, d, l := fiveIsNext(t)
				changed := withMode(f.record(other), 0o700)
				ask := func(s *change.Step) error {
					if name == "SetRecord" {
						return s.SetRecord(other, changed)
					}
					_, _, err := s.Object(other)
					return err
				}

				// reach looks until Refs has block 5, and does not fetch that.
				reach := func(c *call) {
					t.Helper()
					for {
						err := c.look()
						if !errors.Is(err, change.ErrAgain) {
							f.fatal("Look = %v before a look that asks for block 5, want ErrAgain, or the case shows nothing (ADR 0068 §3)", err)
						}
						if slices.Contains(c.need.Refs(), l.r) {
							return
						}
						f.must(c.handle(err))
					}
				}

				// The first creation settles the hint. The second shows at which look a Create alone
				// asks for the block. After each Drop the number is there for the next call.
				probe := f.creation(d)
				f.must(probe.prepare())
				if blockOf(probe.made) != 5 {
					f.fatal("the creation gets %d in block %d, want block 5, where its directory freed 8 files (ADR 0065 §7)", probe.made, blockOf(probe.made))
				}
				probe.drop()
				alone := f.creation(d)
				reach(alone)
				alone.drop()

				f.still("a step that needs block 5 two times", func() {
					var c *call
					made := newFile()
					c = f.newCall(func(s *change.Step) error {
						var errRecord error
						hasBoth := c.rounds >= alone.rounds
						if hasBoth && isFirst {
							errRecord = ask(s)
						}
						_, err := s.Create(d, made)
						if hasBoth && !isFirst {
							errRecord = ask(s)
						}
						if err != nil {
							return err
						}
						return errRecord
					})
					c.room = muchRoom
					reach(c)
					if c.rounds != alone.rounds {
						f.fatal("look %d asks for block 5, and a Create alone does that at look %d, so the case shows nothing", c.rounds, alone.rounds)
					}
					l.breaks(isMissing)
					err := c.handle(change.ErrAgain)
					c.drop()
					l.repair()
					if err != l.err {
						f.fatal("the fetch after the look with both ends with %v, want the error that Lost was given, unchanged (ADR 0068 §13)", err)
					}
				})
				f.born(d)
				f.settle()
			})
		}
	}
}

// TestLostBlockOfTheNumber covers ADR 0068 §3 and §13: only the number of a creation needs the
// block. The creation takes another number after a loss, and gets the error of a store failure.
func TestLostBlockOfTheNumber(t *testing.T) {
	setup := fiveIsNext
	for _, fault := range []string{isMissing, isShort, isEmpty} {
		t.Run(fault, func(t *testing.T) {
			f, d, l := setup(t)
			l.breaks(fault)
			c := f.creation(d)
			f.finish(c)
			if blockOf(c.made) == 5 {
				f.fatal("the creation gets %d, in the block that cannot be read (ADR 0068 §13)", c.made)
			}
			f.wantFewLooks(c, l.r, 1)
			second := f.creation(d)
			f.finish(second)
			f.wantFewLooks(second, l.r, 0)
			l.repair()
			f.settle()
		})
	}
	t.Run(storeFails, func(t *testing.T) {
		f, d, l := setup(t)
		f.still("a creation while the store fails", func() {
			l.breaks(storeFails)
			_, err := f.creation(d).run()
			l.repair()
			if err != l.err {
				f.fatal("the creation = %v, want the error of the store, unchanged (ADR 0068 §13)", err)
			}
		})
		if n := f.born(d); blockOf(n) != 5 {
			f.fatal("when the store works again, the creation gets %d, want a number in block 5 (ADR 0065 §7)", n)
		}
		f.settle()
	})
	for _, fault := range []string{isMissing, storeFails} {
		t.Run("another record needs the block too, "+fault, func(t *testing.T) {
			f, d, l := setup(t)
			set := setRecord(at(5, 20), withMode(f.record(at(5, 20)), 0o700))
			f.still("a creation with a SetRecord", func() {
				l.breaks(fault)
				_, err := f.creation(d, set).run()
				l.repair()
				if err != l.err {
					f.fatal("the step = %v, want the error that Lost was given, unchanged (ADR 0068 §13)", err)
				}
			})
			f.settle()
		})
	}
}

// TestLostBlockOfTheDirectory covers ADR 0068 §13: the record of the directory needs its block, so
// the creation gets the error.
func TestLostBlockOfTheDirectory(t *testing.T) {
	records, d := spread(1)
	for _, tc := range []struct {
		name string
		d    inode.Number
	}{{"a full block", d}, {"a block with free records", at(5, 47)}} {
		for _, fault := range []string{isMissing, storeFails, isShort, isEmpty} {
			t.Run(tc.name+", "+fault, func(t *testing.T) {
				records := maps.Clone(records)
				records[tc.d] = newDir(inode.Root)
				f := stocked(t, records)

				// The placer knows the block already, and it is not held any more.
				f.born(tc.d)
				f.point()
				f.letGoAll()
				l := f.loss(f.inodeRef(blockOf(tc.d)))
				f.still("a creation in the directory", func() {
					l.breaks(fault)
					_, err := f.creation(tc.d).run()
					l.repair()
					if l.err != nil && err != l.err {
						f.fatal("the creation = %v, want the error that Lost was given, unchanged (ADR 0068 §13)", err)
					}
					if l.err == nil {
						f.wantMalformed("a creation in a directory whose block is "+fault, err, l.r)
					}
				})
				f.born(tc.d)
				f.settle()
			})
		}
	}
}

// TestHint covers ADR 0068 §13: the first creation asks for the last block of the inode file. It
// goes on without it after any error, and no later creation asks for it again.
func TestHint(t *testing.T) {
	for _, fault := range []string{isWhole, isMissing, storeFails, isEmpty, isShort} {
		t.Run("the last block is "+fault, func(t *testing.T) {
			f := stocked(t, map[inode.Number]inode.Record{at(7, 0): newFile()})
			l := f.loss(f.inodeRef(7))
			l.breaks(fault)
			first := f.creation(inode.Root)
			f.finish(first)
			f.wantFewLooks(first, l.r, 1)
			second := f.creation(inode.Root)
			f.finish(second)
			f.wantFewLooks(second, l.r, 0)
			if blockOf(first.made) != 0 || blockOf(second.made) != 0 {
				f.fatal("the creations get %d and %d, want numbers in the block of the directory, which has free ones (ADR 0065 §7)", first.made,
					second.made)
			}
			l.repair()
			f.settle()
		})
	}
}

// wideHalf is the number of blocks under each of the two nodes of wide.
const wideHalf = 2 * nodeSlots

// wide is an inode file of 6,552 blocks with two nodes. In each half, used blocks and blocks of
// zeros take turns for 900 blocks, block 2,000 of the half is used, and the last block of all is
// used. Of block 0, only the records 254 and 255 are free. The directory d has the first record of
// a full block in the second half. The blocks 500 and 2,000 have 20 files each.
func wide(t testing.TB) (f *filesystem, d inode.Number) {
	t.Helper()
	d = at(wideHalf+10, 0)
	records := map[inode.Number]inode.Record{d: newDir(inode.Root)}
	fill(records, 0, 0, 254)
	fill(records, 500, 0, 20)
	fill(records, 2000, 0, 20)
	fill(records, blockOf(d), 0, inode.PerBlock)
	for _, half := range []uint64{0, wideHalf} {
		for b := uint64(0); b < 900; b += 2 {
			fill(records, half+b, 5, 6)
		}
		fill(records, half+2000, 5, 6)
	}
	fill(records, 2*wideHalf-1, 5, 6)
	f = stocked(t, records)
	f.quiet = true
	all := f.children()
	for i, want := range []uint64{902, 903} {
		if len(all) != 2 || all[i].blocks != wideHalf || all[i].entries != want {
			f.fatal("the inode file has the nodes %+v, want two over 3,276 blocks each, with 902 and 903 entries (ADR 0064 §2)", all)
		}
	}
	return f, d
}

// TestLostNodeOfTheNumber covers ADR 0068 §13: a lost node covers more than 1,638 blocks, since
// blocks of zeros let ranges join. The placer forgets all of them, and asks for the node once.
func TestLostNodeOfTheNumber(t *testing.T) {
	for _, order := range [][]uint64{{500, 2000}, {2000, 500}} {
		t.Run(fmt.Sprintf("files freed in the blocks %v", order), func(t *testing.T) {
			f, d := wide(t)
			for _, index := range order {
				f.do(freeEight(index, d)...)
				f.point()
				f.letGoAll()
			}
			l := f.loss(f.children()[0].ref)
			l.breaks(isMissing)
			c := f.creation(d)
			f.finish(c)
			if blockOf(c.made) < wideHalf {
				f.fatal("the creation gets %d in block %d, which is under the lost node of 3,276 blocks (ADR 0068 §13)", c.made, blockOf(c.made))
			}
			f.wantFewLooks(c, l.r, 1)
			l.repair()
			f.settle()
		})
	}
}

// TestLostWayToTheEnd covers ADR 0068 §3 and §13: a number past the end needs the way to the old
// end. If that is lost, creations go on in known blocks, and then get ErrNoGrowth. After a store
// failure the file can grow later.
func TestLostWayToTheEnd(t *testing.T) {
	for _, fault := range []string{isMissing, storeFails} {
		t.Run(fault, func(t *testing.T) {
			f, _ := wide(t)
			l := f.loss(f.children()[1].ref)
			l.breaks(fault)
			for _, want := range []inode.Number{254, 255} {
				c := f.creation(inode.Root)
				f.finish(c)
				f.wantNumber("in a known block", c.made, want)
			}
			f.still("a creation that needs a new block", func() {
				_, err := f.creation(inode.Root).run()
				if fault == storeFails && err != l.err {
					f.fatal("the creation = %v, want the error of the store, unchanged (ADR 0068 §13)", err)
				}
				if fault == isMissing && !errors.Is(err, inode.ErrNoGrowth) {
					f.fatal("the creation = %v, want inode.ErrNoGrowth (ADR 0068 §3)", err)
				}
			})
			l.repair()
			if fault == storeFails {
				if n := f.born(inode.Root); blockOf(n) < 2*wideHalf {
					f.fatal("when the store works again, the creation gets %d in block %d, want one past the old end (ADR 0065 §7)", n, blockOf(n))
				}
			}
			f.settle()
		})
	}
}

// TestGrowth covers the inode file that gets longer (ADR 0068 §13), with creations before and
// after seals, stored points and points that fail.
func TestGrowth(t *testing.T) {
	full := make(map[inode.Number]inode.Record)
	fill(full, 0, 0, inode.PerBlock)
	t.Run("creations past the end", func(t *testing.T) {
		f := stocked(t, full)
		inodes, size := f.root.Inodes, f.root.Tree.Size
		made := 0
		for round := range 3 {
			for b := range boundaries {
				for range 1 + round {
					n := f.born(inode.Root)
					made++
					if blockOf(n) == 0 {
						f.fatal("a creation gets %d in a full block (ADR 0065 §6)", n)
					}
				}
				f.cross(b)
			}
		}
		f.settle()
		if f.root.Inodes != inodes+uint64(made) || f.root.Tree.Size <= size {
			f.fatal("the inode file has %d used records and %d bytes, want %d and more than %d (ADR 0065 §3)", f.root.Inodes, f.root.Tree.Size,
				inodes+uint64(made), size)
		}
	})
	t.Run("all new objects are freed before the seal", func(t *testing.T) {
		f := stocked(t, full)
		before := f.root
		a, b := f.born(inode.Root), f.born(inode.Root)
		if blockOf(a) == 0 || blockOf(b) == 0 {
			f.fatal("the creations get %d and %d, want numbers in a new block (ADR 0065 §7)", a, b)
		}
		f.do(free(a, inode.Root), free(b, inode.Root))
		f.point()
		if f.root != before {
			f.fatal("the stored inode file is %+v, want %+v as before (ADR 0065 §12)", f.root, before)
		}
		f.settle()
	})
}

// TestChargeOfGrowth covers ADR 0068 §8 and §13: the nodes of the inode file count with the size
// that both sets give it for the live set, and with its own size for the sealed one.
func TestChargeOfGrowth(t *testing.T) {
	full := make(map[inode.Number]inode.Record)
	fill(full, 0, 0, inode.PerBlock)

	// The live set pays for its object, for the new block, and for the node over two blocks. The
	// sealed set has the old block.
	live := objectCharge + inodeCharge + nodeCharge(2)
	if nodeCharge(2) != 1120 {
		t.Fatalf("a node with two entries is %d by the formula of the test, want 1,120 (ADR 0068 §8)", nodeCharge(2))
	}
	t.Run("the live set makes the second block", func(t *testing.T) {
		f := stocked(t, full)
		f.do(setRecord(2, withMode(f.record(2), 0o700)))
		p := f.seal()
		f.costs(live, create(inode.Root, newFile()))
		f.wantCharges("after a creation in block 1", live, firstCharge)
		p.end()
		f.settle()
	})
	t.Run("the sealed set makes the second block", func(t *testing.T) {
		f := stocked(t, full)
		f.do(create(inode.Root, newFile()))
		p := f.seal()
		f.costs(live, setRecord(2, withMode(f.record(2), 0o700)))
		f.wantCharges("after a change in block 0", live, firstCharge+nodeCharge(2))
		p.end()
		f.settle()
	})
	for _, freed := range []bool{false, true} {
		t.Run(fmt.Sprintf("the last block before the old end, a sealed object that is gone: %v", freed), func(t *testing.T) {
			const last = 3274
			d := at(last, 0)
			records := map[inode.Number]inode.Record{d: newDir(inode.Root)}
			fill(records, last, 0, inode.PerBlock)
			f := stocked(t, records)
			f.quiet = true
			top := block.Ref{Kind: seal.KindIndirect, Name: f.root.Tree.Name}
			if f.root.Tree.Depth != 1 || f.lengthOf(top) != 16+3*40 {
				f.fatal("the inode file has the depth %d and a top node of %d bytes, want one node with three entries (ADR 0064 §2)", f.root.Tree.Depth,
					f.lengthOf(top))
			}
			var calls []*call
			for range 32 {
				c := f.creation(d)
				f.must(c.prepare())
				if blockOf(c.made) != last+1 {
					f.fatal("one of the first 32 creations holds %d in block %d, want block %d (ADR 0065 §7)", c.made, blockOf(c.made), last+1)
				}
				calls = append(calls, c)
			}
			n := f.born(d)
			if blockOf(n) != last+2 {
				f.fatal("the next creation gets %d in block %d, want block %d (ADR 0065 §7)", n, blockOf(n), last+2)
			}
			full := nodeCharge(int64(nodeSlots))
			nodes := 2*full + upperCharge(3)
			want := objectCharge + inodeCharge + nodes + inodeCharge + nodeCharge(3)
			if nodes != 134_310 || want != 269_614 {
				f.fatal("the charge is %d, and the nodes %d, by the formula of the test, want 269,614 and 134,310 (ADR 0068 §8)", want, nodes)
			}
			f.wantCharges("after the creation two blocks past the end", want, 0)
			for _, c := range calls {
				c.drop()
			}
			f.wantCharges("after the Drop of the other calls", want, 0)
			if freed {
				f.do(free(n, d))
				f.seal()
				_, sealed := f.charge()
				again := f.born(d)
				if blockOf(again) != last+2 {
					f.fatal("the creation during the point gets %d in block %d, want block %d (ADR 0065 §7)", again, blockOf(again), last+2)
				}
				f.wantCharges("after a creation during the point", objectCharge+inodeCharge+nodes, sealed)
			}
			f.settle()
		})
	}
}

// TestFreedFileHasNoData covers ADR 0068 §13 and #42: a freed object keeps no data. That falls out
// of the live set, and the sealed set still has it.
func TestFreedFileHasNoData(t *testing.T) {
	file := build(t, fullModel(slot, 4*slot))
	written := 3*chunkCharge + firstCharge + 2*nodeCharge(4)
	setup := func(t *testing.T) *filesystem {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file})
		f.costs(written, write(fileA, slot, someBytes(1, 3*slot)))
		return f
	}
	t.Run("in the live set", func(t *testing.T) {
		f := setup(t)
		c := f.call(free(fileA, inode.Root))
		f.finish(c)

		// The old node can stay held until the next letting go.
		if live, _ := f.charge(); live > firstCharge+nodeCharge(4) || c.need.Charge() != 0 {
			f.fatal("after the Free, the live charge is %d and Charge is %d, want at most %d, without the chunks, and 0 (ADR 0068 §8)", live,
				c.need.Charge(), firstCharge+nodeCharge(4))
		}
		f.wantCounts("after the Free", 1, 0)
		p := f.seal()
		if files := p.z.Files(); len(files) != 0 {
			f.fatal("Files has %d files after the only one was freed, want none (ADR 0068 §13)", len(files))
		}
		f.settle()
	})
	for _, fails := range []bool{false, true} {
		t.Run(fmt.Sprintf("in the sealed set, and the point fails: %v", fails), func(t *testing.T) {
			f := setup(t)
			p := f.seal()
			live := objectCharge + inodeCharge
			f.costs(live, free(fileA, inode.Root))
			f.wantCharges("after a Free during the point", live, written)
			f.wantCounts("after a Free during the point", 1, 4)
			if files := p.z.Files(); len(files) != 1 || len(files[0].Edit.Chunks) != 3 {
				f.fatal("Files of the sealed set is %+v, want the file with its 3 chunks (ADR 0068 §1)", files)
			}
			p.make()
			if !fails {
				p.end()
				f.settle()
				return
			}
			p.giveBack()
			f.wantCounts("after the giving back", 1, 0)
			if live, sealed := f.charge(); live > firstCharge+nodeCharge(4) || sealed != 0 {
				f.fatal("after the giving back, the sets are charged %d and %d, want at most %d, without the chunks, and 0 (ADR 0068 §13)", live, sealed,
					firstCharge+nodeCharge(4))
			}
			f.settle()
		})
	}
}

// TestDataAndRecordInTwoSets covers ADR 0068 §14, test 15: data is sealed, the record changes
// during the point, and two points are stored. Both changes are there.
func TestDataAndRecordInTwoSets(t *testing.T) {
	file := build(t, fullModel(slot, 3*slot))
	for _, fails := range []bool{false, true} {
		for _, dataFirst := range []bool{true, false} {
			t.Run(fmt.Sprintf("the first point fails: %v, the data comes first: %v", fails, dataFirst), func(t *testing.T) {
				f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file})
				ops := []op{write(fileA, slot+5, someBytes(1, 9000)), setRecord(fileA, withMode(f.record(fileA), 0o640))}
				if !dataFirst {
					slices.Reverse(ops)
				}
				f.do(ops[0])
				p := f.seal()
				f.do(ops[1])
				if fails {
					p.make()
					p.giveBack()
				} else {
					p.end()
				}
				f.point()
				sets := f.newSets(f.root, f.counter, nil)
				f.must(f.reads(sets, f.models, true))
				f.must(f.checkObjects(sets, f.objects, f.models, true))
				f.settle()
			})
		}
	}
}

// TestChargeOfEachLook covers ADR 0068 §8 for a creation: a look whose step lacks a block counts
// the old blocks alone. A block of Refs counts as its parent claims, and the top node as a full one.
func TestChargeOfEachLook(t *testing.T) {
	// looks takes a creation to its last look, and checks Charge at each look whose step lacked a
	// block. It says how many of these had r in Refs.
	looks := func(f *filesystem, c *call, r block.Ref) int {
		f.t.Helper()
		var gave error
		step := c.step
		c.step = func(s *change.Step) error {
			gave = step(s)
			return gave
		}
		top := block.Ref{Kind: seal.KindIndirect, Name: f.root.Tree.Name}
		had, held := 0, int64(0)
		f.eachLook(c, func() {
			want := held
			for _, ref := range c.need.Refs() {
				length := f.lengthOf(ref)
				held += length + kib
				if ref == top {
					length = 65_536
				}
				want += length + kib
			}
			if gave == nil {
				return
			}
			if got := c.need.Charge(); got != want {
				f.fatal("Charge = %d at look %d, whose step lacks a block, want %d, the old blocks alone (ADR 0068 §8)", got, c.rounds, want)
			}
			if slices.Contains(c.need.Refs(), r) {
				had++
				if c.made != 0 {
					f.fatal("the step got the number %d at a look that lacks %v (ADR 0068 §13)", c.made, r)
				}
			}
		})
		return had
	}

	t.Run("the number needs another node", func(t *testing.T) {
		f, d := wide(t)

		// The first creation asks for the hint.
		f.born(d)
		f.do(freeEight(500, d)...)
		f.point()
		f.letGoAll()
		nodes := f.children()
		c := f.creation(d)
		looks(f, c, block.Ref{})
		if blockOf(c.made) != 500 {
			f.fatal("the creation gets %d in block %d, want block 500, where its directory freed 8 files (ADR 0065 §7)", c.made, blockOf(c.made))
		}

		// The new block and nodes, the old top node, both nodes below it, and the blocks of d and of
		// the number.
		want := objectCharge + inodeCharge + nodeCharge(int64(nodeSlots)) + upperCharge(4) + upperCharge(2) +
			nodeCharge(int64(nodes[0].entries)) + nodeCharge(int64(nodes[1].entries)) + 2*inodeCharge
		if got := c.need.Charge(); got != want {
			f.fatal("Charge = %d at the last look, want %d (ADR 0068 §8)", got, want)
		}
		f.finish(c)
		f.settle()
	})
	t.Run("the hint is lacked, and gives the number", func(t *testing.T) {
		records, d := spread(56)
		f := stocked(t, records)
		hint := f.inodeRef(7)
		c := f.creation(d)
		if had := looks(f, c, hint); had != 1 || c.asks[hint] != 1 {
			f.fatal("%d looks lack the last block, and the call asks %d times for it, want 1 and 1 (ADR 0068 §13)", had, c.asks[hint])
		}
		if blockOf(c.made) != 7 {
			f.fatal("the creation gets %d in block %d, want the last block, which has 200 free records (ADR 0065 §7, ADR 0068 §13)", c.made,
				blockOf(c.made))
		}

		// The last block counts one time, as the old block of the number. The old node has 7 entries:
		// the blocks 0, 3, 5 and 7, and the holes between them.
		want := objectCharge + inodeCharge + nodeCharge(8) + nodeCharge(7) + 2*inodeCharge
		if got := c.need.Charge(); got != want {
			f.fatal("Charge = %d at the last look, want %d (ADR 0068 §8)", got, want)
		}
		f.finish(c)
		f.settle()
	})
	t.Run("the hint is not counted when it is there", func(t *testing.T) {
		f := stocked(t, map[inode.Number]inode.Record{at(7, 0): newFile()})
		c := f.creation(inode.Root)
		if had := looks(f, c, f.inodeRef(7)); had != 1 {
			f.fatal("%d looks lack the last block, want 1 (ADR 0068 §13)", had)
		}

		// The old node has 3 entries: a block, a hole and a block. The number is in block 0.
		want := objectCharge + inodeCharge + nodeCharge(8) + nodeCharge(3) + inodeCharge
		if got := c.need.Charge(); got != want {
			f.fatal("Charge = %d at the last look, want %d, without the last block (ADR 0068 §8, §13)", got, want)
		}
		f.finish(c)
		f.settle()
	})
}

// objectSeed is the seed of the random histories of objects.
const objectSeed = 68_052

// objectHistory is one random history of all ops of this stage.
type objectHistory struct {
	f   *filesystem
	rng *rand.Rand

	// dirs are the directories that stay. lone are files of the stored root that no step named yet.
	dirs, lone []inode.Number

	// waiting is a call that stopped between two looks. No other step names an object of it.
	waiting  *call
	reserved map[inode.Number]bool

	seen *objectSeen
}

// objectSeen counts what the histories had.
type objectSeen struct {
	points, back, joins, growth, again atomic.Int64
}

// pick is a random object that is present and that no other op may name, and marks it, or 0.
func (h *objectHistory) pick(busy map[inode.Number]bool, fits func(n inode.Number, o object) bool) inode.Number {
	var some []inode.Number
	for _, n := range slices.Sorted(maps.Keys(h.f.objects)) {
		if o := h.f.objects[n]; !o.isGone && !busy[n] && !h.reserved[n] && fits(n, o) {
			some = append(some, n)
		}
	}
	if len(some) == 0 {
		return 0
	}
	n := some[h.rng.IntN(len(some))]
	busy[n] = true
	return n
}

// data is a random Write or Resize that leaves a symlink legal.
func (h *objectHistory) data(n inode.Number, size uint64, isLink bool) op {
	rng := h.rng
	switch {
	case isLink:
		return write(n, 0, someBytes(rng.Uint64(), 1+rng.Uint64N(slot)))
	case rng.IntN(3) == 0:
		return resize(n, rng.Uint64N(size+2*slot))
	}
	return write(n, rng.Uint64N(size+slot), someBytes(rng.Uint64(), 1+rng.Uint64N(6000)))
}

// ops is a random step of 1 to 3 parts, each on other objects. Create comes at most one time.
func (h *objectHistory) ops() []op {
	rng := h.rng
	busy := make(map[inode.Number]bool)
	hasCreate := false
	isDir := func(_ inode.Number, o object) bool { return o.record.Type == vfs.TypeDir }
	any := func(inode.Number, object) bool { return true }
	mode := func() uint32 { return rng.Uint32N(0o10000) }
	var ops []op
	for range 1 + rng.IntN(3) {
		parent := h.dirs[rng.IntN(len(h.dirs))]
		switch k := rng.IntN(12); {
		case k < 4 && !hasCreate:
			hasCreate = true
			if rng.IntN(3) == 0 {
				if d := h.pick(busy, isDir); d != 0 {
					parent = d
				}
			}
			kind := rng.IntN(6)
			switch kind {
			case 0:
				ops = append(ops, create(parent, newDir(parent)))
			case 1:
				ops = append(ops, create(parent, newLink()), h.data(created, 0, true))
			default:
				r := newFile()
				ops = append(ops, create(parent, r))
				if rng.IntN(2) == 0 {
					ops = append(ops, h.data(created, 0, false))
				}
				if rng.IntN(4) == 0 {
					ops = append(ops, setRecord(created, withMode(r, mode())))
				}
			}
			if rng.IntN(6) == 0 {
				ops = append(ops, free(created, parent))
			}
		case k < 6:
			if n := h.pick(busy, any); n != 0 {
				ops = append(ops, setRecord(n, withMode(h.f.objects[n].record, mode())))
			}
		case k < 8 && len(h.lone) > 0:
			i := rng.IntN(len(h.lone))
			ops = append(ops, free(h.lone[i], parent))
			h.lone = slices.Delete(h.lone, i, i+1)
		case k < 9:
			n := h.pick(busy, func(n inode.Number, _ object) bool { return !slices.Contains(h.dirs, n) })
			if n != 0 {
				ops = append(ops, free(n, parent))
			}
		default:
			if n := h.pick(busy, func(_ inode.Number, o object) bool { return o.hasData() }); n != 0 {
				ops = append(ops, h.data(n, h.f.models[n].size, h.f.objects[n].record.Type == vfs.TypeLnk))
			}
		}
	}
	return ops
}

// finish ends a call, and counts a number that comes a second time.
func (h *objectHistory) finish(c *call) {
	h.f.t.Helper()
	gone := make(map[inode.Number]bool)
	for n, o := range h.f.objects {
		gone[n] = o.isGone
	}
	h.f.finish(c)
	if gone[c.made] {
		h.seen.again.Add(1)
	}
}

// callInParts begins a call and stops it after a few looks, or takes the waiting one to its end.
func (h *objectHistory) callInParts() {
	f := h.f
	f.t.Helper()
	if c := h.waiting; c != nil {
		h.waiting = nil
		clear(h.reserved)
		f.note("the waiting step goes on: %v", c.ops)
		h.finish(c)
		return
	}
	c := f.call(h.ops()...)
	looks := 1 + h.rng.IntN(6)
	f.note("a step that stops after at most %d looks: %v", looks, c.ops)
	for range looks {
		err := c.look()
		if err == nil {
			break
		}
		f.must(c.handle(err))
	}
	for _, o := range c.ops {
		h.reserved[o.n], h.reserved[o.dir] = true, true
	}
	h.waiting = c
}

// movePoint takes the point one step on.
func (h *objectHistory) movePoint() {
	f := h.f
	f.t.Helper()
	p := f.running
	switch {
	case p == nil:
		if p = f.seal(); p == nil {
			return
		}
		p.between = func() {
			if h.rng.IntN(8) == 0 {
				h.do()
			}
			if h.rng.IntN(4) == 0 {
				f.letGo()
			}
		}
	case !p.built && h.rng.IntN(8) != 0:
		p.make()
		h.seen.points.Add(1)
		if p.z.Root().Tree.Depth == 2 && p.root.Tree.Depth == 1 {
			h.seen.joins.Add(1)
		}
		if p.root.Tree.Size > p.z.Root().Tree.Size {
			h.seen.growth.Add(1)
		}
	case !p.built || h.rng.IntN(4) == 0:
		p.giveBack()
		h.seen.back.Add(1)
	default:
		p.end()
	}
}

// do is one whole random step.
func (h *objectHistory) do() {
	h.f.t.Helper()
	c := h.f.call(h.ops()...)
	h.f.note("a step: %v", c.ops)
	h.finish(c)
}

// TestRandomObjects covers ADR 0068 §1, §3, §13 and §14, test 2, for records and numbers. The
// inode file has two nodes with 1,639 entries together, so a block of zeros can join them, and a
// new object can make two of them again. The harness judges each number, and each point gets only
// held blocks.
func TestRandomObjects(t *testing.T) {
	const groups = 4
	count := 48
	if testing.Short() {
		count = 12
	}
	records := near(816)

	// The last block is full, so a creation can need one past the end.
	fill(records, 2*nodeSlots-1, 0, inode.PerBlock)
	dirs := []inode.Number{inode.Root, at(2, 0), at(nodeSlots, 0)}
	for _, d := range dirs[1:] {
		records[d] = newDir(inode.Root)
		fill(records, blockOf(d), 0, inode.PerBlock)
	}
	base := stocked(t, records)
	if entries := base.children(); len(entries) != 2 {
		t.Fatalf("the inode file has the nodes %+v, want two (ADR 0064 §2)", entries)
	}
	var all objectSeen
	t.Run("all", func(t *testing.T) {
		for group := range groups {
			t.Run(fmt.Sprintf("group %d", group), func(t *testing.T) {
				t.Parallel()
				for id := group; id < count; id += groups {
					rng := rand.New(rand.NewPCG(objectSeed, uint64(id)))
					f := newFilesystem(t, slot, nil)
					f.name = fmt.Sprintf("seed %d, history %d", objectSeed, id)

					// The histories share the blocks, which nobody changes.
					f.store.blocks = maps.Clone(base.store.blocks)
					f.root = base.root
					f.restart()
					h := &objectHistory{f: f, rng: rng, dirs: dirs, reserved: make(map[inode.Number]bool), seen: &all}
					for range 24 {
						h.lone = append(h.lone, at(4+2*rng.Uint64N(400), 5), at(2, 10+rng.Uint64N(200)), at(nodeSlots+2+2*rng.Uint64N(400), 5))
					}
					slices.Sort(h.lone)
					h.lone = slices.Compact(h.lone)

					// All reads after each step would take most of the time.
					f.quiet = true
					for i := range 50 {
						if i%4 == 3 {
							f.verify(false)
						}
						switch k := rng.IntN(20); {
						case k < 8:
							h.do()
						case k < 11:
							h.callInParts()
						case k < 18:
							h.movePoint()
						default:
							f.letGo()
						}
					}
					if h.waiting != nil {
						h.callInParts()
					}
					f.settle()
				}
			})
		}
	})
	t.Logf("seed %d, %d histories: %d points, %d given back, %d joins of two nodes, %d points that let the file grow, %d numbers used again",
		objectSeed, count, all.points.Load(), all.back.Load(), all.joins.Load(), all.growth.Load(), all.again.Load())
	for what, n := range map[string]*atomic.Int64{"a point": &all.points, "a point that is given back": &all.back,
		"a join of two nodes": &all.joins, "growth": &all.growth, "a number that is used again": &all.again} {
		if n.Load() == 0 && !t.Failed() {
			t.Errorf("seed %d: no history had %s, so the test shows too little (ADR 0068 §14, test 2)", objectSeed, what)
		}
	}
}

// TestDataOfANewObject covers ADR 0068 §13: the tree of a new object begins with the zero root, in
// one step, over a seal, and after a number is used again.
func TestDataOfANewObject(t *testing.T) {
	for _, b := range []boundary{nothing, sealOnly, storedPoint, failedPoint} {
		t.Run(fmt.Sprintf("a creation, %v, and a Write", b), func(t *testing.T) {
			f := stocked(t, used20())
			n := f.born(inode.Root, write(created, 10, someBytes(1, 6000)))
			if v := f.sets.ViewFile(n, 0, 3*slot); !v.IsNew || !v.HasRecord || !v.HasSize || v.Keep != 0 {
				f.fatal("the view of a new file has IsNew %v, HasRecord %v, HasSize %v and Keep %d, want true three times and 0 (ADR 0068 §13)", v.IsNew,
					v.HasRecord, v.HasSize, v.Keep)
			}
			f.cross(b)
			f.do(write(n, 5000, someBytes(2, 5000)), setRecord(n, withMode(f.record(n), 0o640)))
			f.do(resize(n, 7000))
			f.settle()
			f.do(free(n, inode.Root))
			f.point()
			f.wantNumber("after its removal was stored", f.born(inode.Root), n)
			f.settle()

			raw, err := f.file.Read(context.Background(), f.root, n)
			f.must(err)
			if state, r, err := f.codec.Judge(n, &raw); err != nil || state != inode.StateUsed || r.Tree != (tree.Root{}) {
				f.fatal("the second object with number %d has the state %v, the tree %+v and the error %v, want a used record, an empty tree and nil "+
					"(ADR 0068 §13)", n, state, r.Tree, err)
			}
		})
	}
}
