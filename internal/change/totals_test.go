package change_test

// Tests of Totals, part P7b of ADR 0069: how many objects there are now, and an estimate of their bytes. The harness
// checks the number of objects after each step of every other test too.

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"

	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// totalsCreate is a step that creates an empty file. It gives its number.
func totalsCreate(f *filesystem) inode.Number {
	f.t.Helper()
	return doAndCreate(f, create(inode.Root, fileRecord(50, tree.Root{})))
}

func totalsWantInodes(f *filesystem, when string, want uint64) {
	f.t.Helper()
	if got := f.sets.Totals().Inodes; got != want {
		f.fatal("Totals has %d inodes %s, want %d (ADR 0069)", got, when, want)
	}
}

func totalsWantBytes(f *filesystem, when string, want uint64) {
	f.t.Helper()
	if got := f.sets.Totals().Bytes; got != want {
		f.fatal("Totals has %d bytes %s, want %d (ADR 0069)", got, when, want)
	}
}

// totalsWantRoot checks that Totals is what the stored root says.
func totalsWantRoot(f *filesystem, when string) {
	f.t.Helper()
	if got, want := f.sets.Totals(), (change.Totals{Inodes: f.root.Inodes, Bytes: f.root.Bytes}); got != want {
		f.fatal("Totals = %+v %s, want %+v, as the stored root says (ADR 0069)", got, when, want)
	}
}

// totalsFiles is a filesystem with the root directory and the files 2 and 3, so with 3 objects.
func totalsFiles(t *testing.T) *filesystem {
	t.Helper()
	b := build(t, fullModel(slot, slot+10))
	return newFilesystem(t, slot, map[inode.Number]*builtFile{2: b, 3: b})
}

// TestTotalsInodes covers ADR 0069: Inodes is the exact number of objects, by hand.
func TestTotalsInodes(t *testing.T) {
	t.Run("a creation", func(t *testing.T) {
		f := totalsFiles(t)
		totalsWantInodes(f, "at the start", 3)
		totalsCreate(f)
		totalsWantInodes(f, "after a creation", 4)
		f.settle()
		totalsWantInodes(f, "when it is stored", 4)
	})
	t.Run("a creation and its removal in one step", func(t *testing.T) {
		f := totalsFiles(t)
		f.do(create(inode.Root, fileRecord(50, tree.Root{})), free(created, inode.Root))
		totalsWantInodes(f, "after the step", 3)
		f.settle()
		totalsWantInodes(f, "when it is stored", 3)
	})
	t.Run("in two steps", func(t *testing.T) {
		f := totalsFiles(t)
		n := totalsCreate(f)
		totalsWantInodes(f, "after the creation", 4)
		f.do(free(n, inode.Root))
		totalsWantInodes(f, "after the removal", 3)
		f.settle()
		totalsWantInodes(f, "when it is stored", 3)
	})
	for _, isStored := range []bool{false, true} {
		t.Run(fmt.Sprintf("with a seal between them, and the point is stored: %v", isStored), func(t *testing.T) {
			f := totalsFiles(t)
			n := totalsCreate(f)
			p := f.seal()
			totalsWantInodes(f, "after the seal", 4)
			f.do(free(n, inode.Root))
			totalsWantInodes(f, "after the removal", 3)
			if isStored {
				p.end()
			} else {
				p.giveBack()
			}
			totalsWantInodes(f, "after the point", 3)
			f.settle()
			totalsWantInodes(f, "when all is stored", 3)
		})
	}
	t.Run("the removal of a stored file", func(t *testing.T) {
		f := totalsFiles(t)
		f.do(free(2, inode.Root))
		totalsWantInodes(f, "after the removal", 2)
		f.settle()
		totalsWantInodes(f, "when it is stored", 2)
	})
	t.Run("a number that is used again", func(t *testing.T) {
		f := totalsFiles(t)
		f.do(free(2, inode.Root))
		f.settle()
		f.quiet = true
		isAgain := false
		for i := uint64(1); i <= 254 && !isAgain; i++ {
			isAgain = totalsCreate(f) == 2
			totalsWantInodes(f, "after one more creation", 2+i)
		}
		if !isAgain {
			t.Fatal("254 creations did not get the number 2 again, and the test needs it (ADR 0065 §7)")
		}
		count := f.sets.Totals().Inodes
		p := f.seal()
		f.do(free(2, inode.Root))
		totalsWantInodes(f, "when the number is free again", count-1)
		p.giveBack()
		totalsWantInodes(f, "after GiveBack", count-1)
		f.quiet = false
		f.settle()
		totalsWantInodes(f, "when all is stored", count-1)
	})
	for _, isStored := range []bool{false, true} {
		for _, hasLive := range []bool{false, true} {
			t.Run(fmt.Sprintf("a point is stored: %v, with changes in the live set: %v", isStored, hasLive), func(t *testing.T) {
				f := totalsFiles(t)
				totalsCreate(f)
				f.do(free(3, inode.Root))
				totalsCreate(f)
				p, want := f.seal(), uint64(4)
				totalsWantInodes(f, "after the seal", want)
				if hasLive {
					f.do(free(2, inode.Root))
					totalsCreate(f)
					totalsCreate(f)
					want = 5
					totalsWantInodes(f, "with changes in both sets", want)
				}
				if isStored {
					p.end()
				} else {
					p.giveBack()
				}
				totalsWantInodes(f, "after the point", want)
				f.settle()
				totalsWantInodes(f, "when all is stored", want)
				totalsWantRoot(f, "when all is stored")
			})
		}
	}
}

// totalsUsed is the sum of Used that Object gives for these objects, each in a step of its own. One that is not there has 0.
func totalsUsed(f *filesystem, numbers []inode.Number) uint64 {
	f.t.Helper()
	sum := uint64(0)
	for _, n := range numbers {
		used := uint64(0)
		_, err := f.newCall(func(s *change.Step) error {
			o, ok, err := s.Object(n)
			if err != nil {
				return err
			}
			if used = 0; ok {
				used = o.Used
			}
			return nil
		}).run()
		f.must(err)
		sum += used
	}
	return sum
}

// TestTotalsBytesOfAStep covers ADR 0069: a step changes Bytes by what it changes Used of its objects. The file has a
// chunk, a hole, a chunk, and a short last chunk of 100 bytes.
func TestTotalsBytesOfAStep(t *testing.T) {
	const file inode.Number = 2
	symlink := fileRecord(50, tree.Root{})
	symlink.Type, symlink.Mode = vfs.TypeLnk, 0o777
	end := 3*slot + 100
	for _, tc := range []struct {
		name string
		ops  []op
	}{
		{"a write", []op{write(file, 10, someBytes(1, 50))}},
		{"a write that makes a chunk longer", []op{write(file, end, someBytes(2, 200))}},
		{"a write into a hole", []op{write(file, slot, someBytes(3, 100))}},
		{"growth", []op{resize(file, 6*slot)}},
		{"a cut", []op{resize(file, 10)}},
		{"a write and a cut in one step", []op{write(file, slot, someBytes(4, 100)), resize(file, slot+20)}},
		{"a cut and a write in one step", []op{resize(file, 0), write(file, 5*slot, someBytes(5, 100))}},
		{"a removal", []op{unlink(inode.Root, "file"), free(file, inode.Root)}},
		{"a symlink", []op{create(inode.Root, symlink), write(created, 0, someBytes(6, 200)), linkAs(inode.Root, "symlink", created, vfs.TypeLnk)}},
		{"a name that is added", []op{link(inode.Root, "another name of the file", file)}},
		{"a name that is removed", []op{unlink(inode.Root, "file")}},
	} {
		for _, state := range []string{"stored", "in the live set", "in the sealed set", "in both sets"} {
			t.Run(tc.name+", what it changes is "+state, func(t *testing.T) {
				f := newFilesystem(t, slot, map[inode.Number]*builtFile{file: build(t, newModel(slot, end, run{0, 1}, run{2, 4}))})
				f.do(link(inode.Root, "file", file))
				f.settle()
				if state != "stored" {
					f.do(write(file, 2*slot, someBytes(7, slot)), link(inode.Root, "other", f.newNumber()))
				}
				if state == "in the sealed set" || state == "in both sets" {
					f.seal()
				}
				if state == "in both sets" {
					f.do(write(file, 5, someBytes(8, 5)), unlink(inode.Root, "other"))
				}

				// Before the step nobody has the number of a new object.
				var numbers []inode.Number
				for _, o := range tc.ops {
					if o.n != created && !slices.Contains(numbers, o.n) {
						numbers = append(numbers, o.n)
					}
				}
				usedBefore, before := totalsUsed(f, numbers), f.sets.Totals().Bytes
				if made := doAndCreate(f, tc.ops...); made != 0 {
					numbers = append(numbers, made)
				}
				usedAfter, after := totalsUsed(f, numbers), f.sets.Totals().Bytes
				if got, want := int64(after)-int64(before), int64(usedAfter)-int64(usedBefore); got != want {
					f.fatal("the step changes Bytes by %d, from %d to %d, and Used of its objects by %d, from %d to %d (ADR 0069)", got, before, after, want,
						usedBefore, usedAfter)
				}
				if f.running != nil {
					f.running.giveBack()
				}
				f.settle()
				totalsWantRoot(f, "when all is stored")
			})
		}
	}
}

// TestTotalsOfAPoint covers ADR 0069: a seal and a giving back with an empty live set change no total. After End with
// an empty live set, Totals is what the new root says.
func TestTotalsOfAPoint(t *testing.T) {
	f := totalsFiles(t)
	totalsWantRoot(f, "without a change")
	totalsCreate(f)
	f.do(write(2, 10, someBytes(1, 50)), resize(3, 5*slot), link(inode.Root, "name", 2))
	want := f.sets.Totals()
	same := func(when string) {
		t.Helper()
		if got := f.sets.Totals(); got != want {
			f.fatal("Totals = %+v %s, want still %+v (ADR 0069)", got, when, want)
		}
	}
	p := f.seal()
	same("after Seal")
	f.seal()
	same("after a Seal of an empty live set")
	p.giveBack()
	same("after GiveBack")
	p = f.seal()
	same("after a second Seal")
	p.end()
	totalsWantRoot(f, "after End")
	f.seal()
	totalsWantRoot(f, "after a Seal of an empty live set")
	f.settle()
}

// TestTotalsEstimateEnds covers ADR 0069: the error of the estimate does not outlive the points. The file has one
// chunk and two holes, so its Used can rise above the true one. Each set counts the chunk that it changes again.
// The root directory has no names, so it has no bytes.
func TestTotalsEstimateEnds(t *testing.T) {
	b := build(t, newModel(slot, 3*slot, run{0, 1}))
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{2: b})
	for round := range uint64(3) {
		stored := f.root.Bytes
		f.do(write(2, 10, someBytes(round, 50)))
		totalsWantBytes(f, "after a write", stored+slot)
		p := f.seal()
		f.do(write(2, 20, someBytes(round+9, 50)))
		totalsWantBytes(f, "after a write to the same chunk in each set", stored+2*slot)
		p.end()
		totalsWantBytes(f, "after the first point", f.root.Bytes+slot)
		if p = f.seal(); p == nil {
			f.fatal("the second write is in no set, and the test needs it")
		}
		p.end()
		totalsWantRoot(f, "after both points")
	}
	f.settle()
}

// TestTotalsOfAFalseRoot covers ADR 0069: a changed bucket can claim any totals. Inodes is never below 0, and Bytes is
// from 0 to math.MaxInt64.
func TestTotalsOfAFalseRoot(t *testing.T) {
	t.Run("totals that are too low", func(t *testing.T) {
		b := build(t, fullModel(slot, slot+10))
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{2: b, 3: b, 4: b})
		f.root.Inodes, f.root.Bytes = 1, 0
		f.restart()
		totalsWantRoot(f, "without a change")
		for n := inode.Number(2); n <= 4; n++ {
			f.do(free(n, inode.Root))
			totalsWantInodes(f, "after a removal", 0)
			totalsWantBytes(f, "after a removal", 0)
		}
		// The sums are below 0 by more than this step adds. If one was cut at 0 before, this shows.
		f.do(create(inode.Root, fileRecord(50, tree.Root{})), write(created, 0, someBytes(1, 100)))
		totalsWantInodes(f, "after a creation, with a sum still below 0", 0)
		totalsWantBytes(f, "after a creation, with a sum still below 0", 0)
	})
	t.Run("bytes that cannot grow", func(t *testing.T) {
		f := totalsFiles(t)
		f.root.Bytes = math.MaxInt64
		f.restart()
		totalsWantRoot(f, "without a change")
		f.do(write(2, 5*slot, someBytes(1, 2*slot)))
		totalsWantBytes(f, "after a write that makes a file longer", math.MaxInt64)
		// The file has its old size again. If the sum was cut after the write, it is now too low.
		f.do(resize(2, slot+10))
		totalsWantBytes(f, "after a cut to the old size", math.MaxInt64)
		f.seal()
		f.do(write(3, 5*slot, someBytes(2, 2*slot)))
		totalsWantBytes(f, "after another such write, with both sets", math.MaxInt64)
	})
	t.Run("what New refuses", func(t *testing.T) {
		f := totalsFiles(t)
		config := change.Config{MaxChunk: uint32(slot), Hasher: hasher{}}
		for _, root := range []inode.FileRecord{
			{Tree: f.root.Tree, Inodes: f.root.Inodes, Bytes: math.MaxInt64 + 1},
			{Tree: f.root.Tree, Inodes: 0, Bytes: f.root.Bytes},
		} {
			if s, err := change.New(config, root, firstCounter); s != nil || !errors.Is(err, change.ErrInvalid) {
				t.Errorf("New with %d inodes and %d bytes = %p, %v, want nil and ErrInvalid (ADR 0069)", root.Inodes, root.Bytes, s, err)
			}
		}
		s, err := change.New(config, inode.FileRecord{}, firstCounter)
		if err != nil || s == nil {
			t.Fatalf("New with the zero FileRecord = %p, %v, want Sets and nil (ADR 0069)", s, err)
		}
		if got := s.Totals(); got != (change.Totals{}) {
			t.Errorf("Totals = %+v over the zero FileRecord, want zero (ADR 0069)", got)
		}
	})
}

// totalsClaim is the size, and the Used, that the files of totalsClaiming have.
const totalsClaim uint64 = 1 << 62

// totalsClaiming is a filesystem with files, from number 2 on, whose records claim 2^62 bytes each. No block of their trees
// is stored, so nobody may read them.
func totalsClaiming(t *testing.T, count int) *filesystem {
	t.Helper()
	f := newFilesystem(t, 1<<31, nil)
	f.quiet = true
	records := make(map[inode.Number]inode.Record)
	for i := range count {
		n := inode.Number(2 + i)
		root := tree.Root{Size: totalsClaim, Used: totalsClaim, Depth: 1, Name: seal.Name{1, byte(i)}}
		records[n] = fileRecord(n, root)
		f.objects[n] = object{record: plain(records[n])}
		f.models[n] = newModel(f.slot, totalsClaim)
	}
	f.stock(records)
	return f
}

// TestTotalsOfFalseClaims covers ADR 0069: no sum on the way to Totals wraps or is cut, whatever Used the records claim.
func TestTotalsOfFalseClaims(t *testing.T) {
	for _, isSealed := range []bool{false, true} {
		t.Run(fmt.Sprintf("three removals, with a seal after the second: %v", isSealed), func(t *testing.T) {
			f := totalsClaiming(t, 3)
			f.root.Bytes = 0
			f.restart()
			totalsWantRoot(f, "without a change")
			var p *point
			for i := range uint64(3) {
				f.do(free(inode.Number(2+i), inode.Root))
				totalsWantBytes(f, "after a removal", 0)
				totalsWantInodes(f, "after a removal", 3-i)
				if i == 1 && isSealed {
					p = f.seal()
					totalsWantBytes(f, "after the seal", 0)
				}
			}
			if p != nil {
				totalsWantBytes(f, "before GiveBack", 0)
				p.giveBack()
				totalsWantBytes(f, "after GiveBack", 0)
				totalsWantInodes(f, "after GiveBack", 1)
			}
		})
	}
	// Each set takes 2^63 away, and both together 2^64. If the two sums are added without their carry, nothing is
	// taken away after the fourth removal.
	t.Run("four removals, with a seal after the second", func(t *testing.T) {
		f := totalsClaiming(t, 4)
		f.root.Bytes = totalsClaim
		f.restart()
		totalsWantRoot(f, "without a change")
		f.do(free(2, inode.Root))
		totalsWantBytes(f, "after the first removal", 0)
		f.do(free(3, inode.Root))
		totalsWantBytes(f, "after the second removal", 0)
		p := f.seal()
		totalsWantBytes(f, "after the seal", 0)
		f.do(free(4, inode.Root))
		totalsWantBytes(f, "after the third removal", 0)
		f.do(free(5, inode.Root))
		totalsWantBytes(f, "after the fourth removal, before GiveBack", 0)
		totalsWantInodes(f, "after the fourth removal, before GiveBack", 1)
		p.giveBack()
		totalsWantBytes(f, "after GiveBack", 0)
		totalsWantInodes(f, "after GiveBack", 1)
	})
	t.Run("steps that change no byte", func(t *testing.T) {
		f := totalsClaiming(t, 1)
		if f.root.Bytes != totalsClaim {
			t.Fatalf("the stored root has %d bytes, and the test needs %d", f.root.Bytes, totalsClaim)
		}
		var p *point
		for i := range 5 {
			r := f.record(2)
			r.Mode ^= 0o100
			f.do(setRecord(2, r))
			totalsWantBytes(f, "after a change of the mode", totalsClaim)
			switch i {
			case 1:
				p = f.seal()
				totalsWantBytes(f, "after the seal", totalsClaim)
			case 3:
				p.giveBack()
				totalsWantBytes(f, "after GiveBack", totalsClaim)
			}
		}
	})
}
