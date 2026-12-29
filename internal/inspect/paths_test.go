package inspect_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/inspect"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// checkLost loses the chunk that the files share, and checks.
func checkLost(b *bucket, n inode.Number) outcome {
	b.t.Helper()
	b.lose(b.view().chunk(n, 0).key())
	return b.check(inspect.CheckOptions{})
}

// wantPaths compares only the paths.
func (out outcome) wantPaths(t *testing.T, what string, want ...inspect.Finding) {
	t.Helper()
	paths := out
	paths.findings = out.only(inspect.KindPath)
	paths.wantFindings(t, what, want...)
}

// TestPaths is the first part of test 17 of ADR 0070 §11: a file, a file in a directory below others, and an object without a
// name.
func TestPaths(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, func(s *stock) {
		shared := s.tree(content(1, 200))
		for n := inode.Number(2); n <= 4; n++ {
			s.putFile(n, shared, 1)
		}
		s.directory(10, inode.Root, folder("b", 11))
		s.directory(11, 10, file("deep file", 3))
		s.root(file("top", 2), folder("a", 10))
	})
	out := checkLost(b, 2)
	out.wantErr(t, "paths", nil)
	out.wantPaths(t, "paths", pathOf(2, "/top"), pathOf(3, "/a/b/deep file"), pathOf(4, ""))
	out.wantAllPaths(t, "paths", true)
	if out.result.Unreached != 1 {
		t.Errorf("Unreached = %d, want 1 (ADR 0070 §5)", out.result.Unreached)
	}
}

// TestManyPaths is the part of test 17 of ADR 0070 §11 with 10,001 inodes: the first 10,000 have a path.
func TestManyPaths(t *testing.T) {
	t.Parallel()
	const files = 10_001
	b := plainBucket(t, func(s *stock) {
		shared := s.tree(content(1, 200))
		var names []dir.Entry
		for i := range files {
			n := inode.Number(2 + i)
			s.putFile(n, shared, 1)
			names = append(names, file(fmt.Sprintf("file %d", n), n))
		}
		s.root(names...)
	})
	out := checkLost(b, 2)
	out.wantErr(t, "many paths", nil)
	if n := len(out.only(inspect.KindMissing)); n != files {
		t.Errorf("%d files have a missing chunk, want %d", n, files)
	}
	paths := out.only(inspect.KindPath)
	if len(paths) != 10_000 {
		t.Errorf("there are %d paths, want 10,000 (ADR 0070 §7)", len(paths))
	}
	seen := map[inode.Number]bool{}
	for _, p := range paths {
		if want := fmt.Sprintf("/file %d", p.Inode); p.Name != want || seen[p.Inode] {
			t.Fatalf("the path of %d is %q, and came before: %v, want %q once (ADR 0070 §7)", p.Inode, p.Name, seen[p.Inode], want)
		}
		seen[p.Inode] = true
	}
	out.wantAllPaths(t, "many paths", false)
}

// nestedFile is the file of buildNested.
const nestedFile inode.Number = 2

// buildNested makes a file below this number of directories, each in the one before. Every name has 255 bytes.
func buildNested(directories int) func(*stock) {
	return func(s *stock) {
		s.putFile(nestedFile, s.tree(content(1, 200)), 1)
		parent := inode.Number(inode.Root)
		for i := range directories {
			n := inode.Number(10 + i)
			if i == directories-1 {
				s.directory(n, parent, file(longName(0), nestedFile))
			} else {
				s.directory(n, parent, folder(longName(0), n+1))
			}
			parent = n
		}
		s.root(folder(longName(0), 10))
	}
}

// TestLongestPath is the part of test 17 of ADR 0070 §11 with a path of 65,536 bytes, and with one that is longer.
func TestLongestPath(t *testing.T) {
	t.Parallel()
	for _, directories := range []int{255, 256} {
		parallel(t, fmt.Sprint(directories, " directories"), func(t *testing.T) {
			b := plainBucket(t, buildNested(directories))
			out := checkLost(b, nestedFile)
			out.wantErr(t, "a long path", nil)
			out.wantDamaged(t, "a long path", true)
			if directories == 256 {
				out.wantPaths(t, "a path that is too long")
				out.wantAllPaths(t, "a path that is too long", false)
				return
			}
			path := strings.Repeat("/"+longName(0), directories+1)
			if len(path) != 65536 {
				t.Fatalf("the path has %d bytes, and the test needs 65,536", len(path))
			}
			if paths := out.only(inspect.KindPath); len(paths) != 1 || paths[0].Inode != nestedFile || paths[0].Name != path {
				t.Errorf("there are %d paths, want the one of 65,536 bytes (ADR 0070 §7)", len(paths))
			}
			out.wantAllPaths(t, "the longest path", true)
		})
	}
}

// TestPathsInALoop is the last part of test 17 of ADR 0070 §11: two directories that are each the parent of the other, and
// a damaged file in a directory below them.
func TestPathsInALoop(t *testing.T) {
	t.Parallel()
	const loop, below, damagedFile, chain inode.Number = 20, 22, 23, 30
	for _, hasSecond := range []bool{false, true} {
		parallel(t, fmt.Sprintf("a second name %v", hasSecond), func(t *testing.T) {
			b := plainBucket(t, func(s *stock) {
				buildLoop(s, loop, folder("below", below))
				s.directory(below, loop, file("file", damagedFile))
				// A sound chain of directories beside the loop.
				s.directory(chain, inode.Root, folder("b", chain+1))
				s.directory(chain+1, chain, folder("c", chain+2))
				s.directory(chain+2, chain+1, folder("d", chain+3))
				s.directory(chain+3, chain+2)
				root := []dir.Entry{folder("a", chain)}
				names := uint32(1)
				if hasSecond {
					root = append(root, file("second", damagedFile))
					names++
				}
				s.putFile(damagedFile, s.tree(content(1, 200)), names)
				s.root(root...)
			})
			epoch, gone := b.epoch(), b.view().chunk(damagedFile, 0)
			out := checkLost(b, damagedFile)
			out.wantErr(t, "a loop", nil)
			out.wantCounted(t, "a loop", true)
			// The file has a path only by its second name. No name leads to a directory in or below the loop.
			path := ""
			if hasSecond {
				path = "/second"
			}
			want := []inspect.Finding{gone.finding(inspect.KindMissing, epoch, nil), pathOf(damagedFile, path)}
			for _, n := range []inode.Number{loop, loop + 1, below} {
				want = append(want, inspect.Finding{Kind: inspect.KindLoop, Epoch: epoch, Inode: n}, pathOf(n, ""))
			}
			out.wantFindings(t, "a loop", want...)
			out.wantAllPaths(t, "a loop", true)
		})
	}
}

// TestPathByABadName has objects with a name that does not fit them. Such a name leads nowhere (ADR 0070 §7).
func TestPathByABadName(t *testing.T) {
	t.Parallel()
	const n, other, inside inode.Number = 20, 21, 22

	parallel(t, "a directory whose only name is outside its parent", func(t *testing.T) {
		b := plainBucket(t, func(s *stock) {
			// Its record says 3 links, and it has no directory in it. That is its own damage.
			s.putDir(n, other, s.names(file("file", inside)), 1)
			s.putFile(inside, s.tree(content(1, 200)), 1)
			s.directory(other, inode.Root)
			s.root(folder("wrong", n), folder("other", other))
		})
		epoch, gone := b.epoch(), b.view().chunk(inside, 0)
		out := checkLost(b, inside)
		out.wantErr(t, "a name outside the parent", nil)
		out.wantFindings(t, "a name outside the parent",
			entryOf(epoch, inode.Root, "wrong", n, "parent"), pathOf(inode.Root, "/"),
			inspect.Finding{Kind: inspect.KindLinks, Epoch: epoch, Inode: n, Want: 3, Got: 2}, pathOf(n, ""),
			gone.finding(inspect.KindMissing, epoch, nil), pathOf(inside, ""))
		out.wantAllPaths(t, "a name outside the parent", true)
	})

	// The name of the wrong type alone, and beside a right one that comes before or after it.
	for _, right := range []int{-1, 0, 1} {
		parallel(t, fmt.Sprintf("a file with a name of the type of a symlink, the right one at %d", right), func(t *testing.T) {
			b := plainBucket(t, func(s *stock) {
				names := s.byCookie("one", "two")
				if right < 0 {
					s.putFile(n, s.tree(content(1, 200)), 1)
					s.root(entry(names[0], n, vfs.TypeLnk))
					return
				}
				s.putFile(n, s.tree(content(1, 200)), 2)
				s.root(file(names[right], n), entry(names[1-right], n, vfs.TypeLnk))
			})
			epoch, v := b.epoch(), b.view()
			names, gone := v.byCookie("one", "two"), v.chunk(n, 0)
			wrong, path := names[0], ""
			if right >= 0 {
				wrong, path = names[1-right], "/"+names[right]
			}
			out := checkLost(b, n)
			out.wantErr(t, "a name of the wrong type", nil)
			out.wantFindings(t, "a name of the wrong type",
				entryOf(epoch, inode.Root, wrong, n, "type"), pathOf(inode.Root, "/"),
				gone.finding(inspect.KindMissing, epoch, nil), pathOf(n, path))
			out.wantAllPaths(t, "a name of the wrong type", true)
		})
	}

	// The type of an object with a damaged record is not known, so its name leads to it whatever it says.
	for _, kind := range []vfs.FileType{vfs.TypeReg, vfs.TypeDir, vfs.TypeLnk} {
		parallel(t, fmt.Sprintf("a damaged record and a name of the type %d", kind), func(t *testing.T) {
			b := plainBucket(t, func(s *stock) {
				s.putFile(n, tree.Root{}, 1)
				s.patchRecord(n, func(raw []byte) { raw[9] = 9 })
				s.root(entry("name", n, kind))
			})
			out := b.check(inspect.CheckOptions{})
			out.wantErr(t, "a damaged record", inspect.ErrIncomplete)
			out.wantFindings(t, "a damaged record", inspect.Finding{Kind: inspect.KindRecord, Epoch: b.epoch(), Inode: n,
				Err: rule{record: inode.RuleType}}, pathOf(n, "/name"))
			out.wantAllPaths(t, "a damaged record", true)
		})
	}
}

// TestNoPathAfterAnUnreadDirectory has a damaged file that is named only in a directory that cannot be read, or below it.
// Nobody knows that it has no name, so it has no path at all (ADR 0070 §7).
func TestNoPathAfterAnUnreadDirectory(t *testing.T) {
	t.Parallel()
	const directory, below, inIt, belowIt inode.Number = 20, 21, 22, 23
	for _, n := range []inode.Number{inIt, belowIt} {
		for _, isLate := range []bool{false, true} {
			parallel(t, fmt.Sprintf("the file %d, lost in %q: %v", n, inspect.StepPaths, isLate), func(t *testing.T) {
				b := plainBucket(t, func(s *stock) {
					s.putFile(inIt, s.tree(content(1, 200)), 1)
					s.putFile(belowIt, s.tree(content(2, 200)), 1)
					s.directory(below, directory, file("file", belowIt))
					s.directory(directory, inode.Root, file(longName(1), inIt), folder("below", below))
					s.root(folder("directory", directory))
				})
				epoch, v := b.epoch(), b.view()
				gone, leaf := v.chunk(n, 0), v.leaf(directory, 0)
				b.lose(gone.key())
				f := b.open()
				step := inspect.StepRecords
				if isLate {
					step = inspect.StepPaths
				}
				out := run(t, context.Background(), f, inspect.CheckOptions{Progress: atBegin(step, func() { b.lose(leaf.key()) })}, nil)
				out.wantErr(t, "an unread directory", inspect.ErrIncomplete)
				want := []inspect.Finding{gone.finding(inspect.KindMissing, epoch, nil), leaf.finding(inspect.KindMissing, epoch, nil)}
				if !isLate {
					// Damage that shows only while the paths are read gives no path.
					want = append(want, pathOf(directory, "/directory"))
				}
				out.wantFindings(t, "an unread directory", want...)
				out.wantAllPaths(t, "an unread directory", false)
			})
		}
	}
}

// TestPathByTheNameBelowTheRoot has a damaged file with two good names. The one in the directory with the lower number is in
// a loop, or below one, so the path is the other one (ADR 0070 §7).
func TestPathByTheNameBelowTheRoot(t *testing.T) {
	t.Parallel()
	const loop, below, good, damagedFile inode.Number = 20, 22, 30, 40
	for _, isBelow := range []bool{false, true} {
		for _, c := range []struct {
			name    string
			workers int
			step    inspect.Step // in which the directory with the higher number is read first, or empty
		}{
			{"one worker", 1, ""},
			{"the default", 0, ""},
			{"the higher one first in StepNames", 0, inspect.StepNames},
			{"the higher one first in StepPaths", 0, inspect.StepPaths},
		} {
			parallel(t, fmt.Sprintf("below the loop %v, %s", isBelow, c.name), func(t *testing.T) {
				lower := loop
				if isBelow {
					lower = below
				}
				b := plainBucket(t, func(s *stock) {
					// The long names give each directory a leaf of its own.
					first := file(longName(1), damagedFile)
					if isBelow {
						buildLoop(s, loop, folder("below", below))
						s.directory(below, loop, first)
					} else {
						buildLoop(s, loop, first)
					}
					s.directory(good, inode.Root, file(longName(2), damagedFile))
					s.putFile(damagedFile, s.tree(content(1, 200)), 2)
					s.root(folder("good", good))
				})
				epoch, v := b.epoch(), b.view()
				gone := v.chunk(damagedFile, 0)
				b.lose(gone.key())
				o := inspect.CheckOptions{Workers: c.workers}
				if c.step != "" {
					// If the step reads one directory after the other, the wait ends by itself, and the case is as the default.
					on, _ := higherFirst(v.leaf(lower, 0).key(), v.leaf(good, 0).key(), 200*time.Millisecond)
					o.Progress = atBegin(c.step, func() { b.hook(on) })
				}
				out := b.check(o)
				out.wantErr(t, c.name, nil)
				want := []inspect.Finding{gone.finding(inspect.KindMissing, epoch, nil), pathOf(damagedFile, "/good/"+longName(2))}
				looped := []inode.Number{loop, loop + 1}
				if isBelow {
					looped = append(looped, below)
				}
				for _, n := range looped {
					want = append(want, inspect.Finding{Kind: inspect.KindLoop, Epoch: epoch, Inode: n}, pathOf(n, ""))
				}
				out.wantFindings(t, c.name, want...)
				out.wantAllPaths(t, c.name, true)
			})
		}
	}
}

// TestNamelessDirectoryAboveAName has a file with a name in a directory that no entry names. If the file has a further
// name, it has no path, and not a false one (ADR 0070 §7).
func TestNamelessDirectoryAboveAName(t *testing.T) {
	t.Parallel()
	const nameless, named, damagedFile inode.Number = 20, 21, 40
	for _, hasSecond := range []bool{true, false} {
		parallel(t, fmt.Sprintf("a second name %v", hasSecond), func(t *testing.T) {
			b := plainBucket(t, func(s *stock) {
				names := uint32(1)
				s.directory(nameless, inode.Root, file("first", damagedFile))
				if hasSecond {
					names = 2
					s.directory(named, inode.Root, file("second", damagedFile))
					s.root(folder("named", named))
				}
				s.putFile(damagedFile, s.tree(content(1, 200)), names)
			})
			epoch, gone := b.epoch(), b.view().chunk(damagedFile, 0)
			want := []inspect.Finding{gone.finding(inspect.KindMissing, epoch, nil)}
			if !hasSecond {
				want = append(want, pathOf(damagedFile, ""))
			}
			out := checkLost(b, damagedFile)
			out.wantErr(t, "a nameless directory", nil)
			out.wantFindings(t, "a nameless directory", want...)
			out.wantAllPaths(t, "a nameless directory", !hasSecond)
			out.wantCounted(t, "a nameless directory", true)
			if out.result.Unreached != 1 {
				t.Errorf("Unreached = %d, want 1, the directory without a name (ADR 0070 §5)", out.result.Unreached)
			}
		})
	}
}

// TestNoRoomForTheNamesAbove covers ADR 0070 §8: the table has room for the objects, and not for the names of the
// directories above a finding.
func TestNoRoomForTheNamesAbove(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildNested(255))
	epoch, gone := b.epoch(), b.view().chunk(nestedFile, 0)
	b.lose(gone.key())
	out := b.check(inspect.CheckOptions{MaxTable: 40_000})
	out.wantErr(t, "no room for the names", nil)
	out.wantCounted(t, "no room for the names", true)
	out.wantFindings(t, "no room for the names", gone.finding(inspect.KindMissing, epoch, nil))
	out.wantAllPaths(t, "no room for the names", false)
}

// TestNoPathsWithoutDamage covers ADR 0070 §5: StepPaths runs only if there is damage in an object.
func TestNoPathsWithoutDamage(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, func(s *stock) {
		s.putFile(2, tree.Root{}, 1)
		s.root(file("name", 2))
		s.total = func(r *inode.FileRecord) { r.Inodes++ }
	})
	out := b.check(inspect.CheckOptions{})
	out.wantPaths(t, "only wrong totals")
	out.wantAllPaths(t, "only wrong totals", true)
	for _, p := range out.progress {
		if p.Step == inspect.StepPaths {
			t.Fatalf("the step %q ran, want it only for damage in an object (ADR 0070 §5)", p.Step)
		}
	}
}
