package inspect_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/bucketfs"
	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/inspect"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// TestCheckBesideAMount is test 5 of ADR 0070 §11: a mount writes and removes, and each check gives nil and no
// finding.
func TestCheckBesideAMount(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildRich)
	ctx := context.Background()
	fs, err := bucketfs.Open(ctx, bucketfs.Options{Objects: writing{b}, MaxDirty: 64 << 20, Interval: time.Hour, Log: quiet()})
	must(t, "bucketfs.Open", err)

	caller := vfs.Caller{UID: ownerUID, GID: ownerGID}
	root := fs.Root()
	// round makes a directory with a file. Every second one goes again.
	round := func(i int) error {
		name := fmt.Sprint("new", i)
		d, _, err := fs.Mkdir(ctx, caller, root, name, vfs.SetAttr{})
		if err != nil {
			return fmt.Errorf("Mkdir: %w", err)
		}
		f, _, err := fs.Create(ctx, caller, d, "file", vfs.SetAttr{}, true)
		if err != nil {
			return fmt.Errorf("Create: %w", err)
		}
		if _, _, err := fs.Write(ctx, caller, f, 0, content(uint64(i), 9000), vfs.FileSync); err != nil {
			return fmt.Errorf("Write: %w", err)
		}
		if i%2 != 0 {
			return nil
		}
		if err := fs.Remove(ctx, caller, d, "file"); err != nil {
			return fmt.Errorf("Remove: %w", err)
		}
		if err := fs.Rmdir(ctx, caller, root, name); err != nil {
			return fmt.Errorf("Rmdir: %w", err)
		}
		return nil
	}

	const checks, rounds = 10, 8
	for i := range checks {
		// One round goes before each check, so the states differ. The begin of each step lets two more run beside the
		// check, and its end lets the rest run.
		must(t, "the mount", round(i*rounds))
		permits, written := make(chan struct{}, rounds), make(chan error, 1)
		go func() {
			var err error
			for j := 1; j < rounds && err == nil; j++ {
				<-permits
				err = round(i*rounds + j)
			}
			written <- err
		}()
		permit := func() {
			for range 2 {
				select {
				case permits <- struct{}{}:
				default:
				}
			}
		}
		out := b.check(inspect.CheckOptions{Contents: i%2 == 0, Progress: func(p inspect.Progress) {
			if p.Done == 0 {
				permit()
			}
		}})
		close(permits)
		must(t, "the mount", <-written)
		out.wantErr(t, "beside a mount", nil)
		out.wantFindings(t, "beside a mount")
	}
	ending, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	must(t, "Close of the mount", fs.Close(ending))
	out := b.check(inspect.CheckOptions{Contents: true})
	out.wantErr(t, "after the mount", nil)
	out.wantFindings(t, "after the mount")
}

// moved is more points than fsinfo retains.
const moved = 17

// The two files of buildMoving. They have the same content.
const (
	movingFile inode.Number = 2
	movingCopy inode.Number = 3
	movingDir  inode.Number = 4
	movingLast inode.Number = 300
)

// buildMoving makes a file, a copy of it, a directory with a leaf, and an object in the second block of the inode
// file.
func buildMoving(s *stock) {
	s.putFile(movingFile, s.tree(content(1, 5000)), 1)
	s.putFile(movingCopy, s.tree(content(1, 5000)), 1)
	s.directory(movingDir, inode.Root, file(longName(1), movingLast))
	s.putFile(movingLast, s.tree(content(2, 50)), 1)
	s.root(file("file", movingFile), file("copy", movingCopy), folder("dir", movingDir))
}

// The changes of the file and of the directory.
func otherContent(s *stock) {
	r := s.record(movingFile)
	r.Tree = s.tree(content(9, 5000))
	s.put(movingFile, r)
}

func removeFile(s *stock) {
	s.free(movingFile)
	s.root(file("copy", movingCopy), folder("dir", movingDir))
}

func otherNames(s *stock) {
	s.directory(movingDir, inode.Root, file(longName(2), movingLast))
}

func removeDirectory(s *stock) {
	s.free(movingDir)
	s.root(file("file", movingFile), file("copy", movingCopy), file("last", movingLast))
}

// movingPlace is a block of an object that a test can take away between two steps.
type movingPlace struct {
	name  string
	place func(*view) place
	step  inspect.Step // the one that reads the place first
	path  string

	// hasCopy says that another file names the same block.
	hasCopy bool

	// other gives the place another block, and nothing removes it.
	other, nothing func(*stock)
}

var movingPlaces = []movingPlace{
	{"a chunk", func(v *view) place { return v.chunk(movingFile, 0) }, inspect.StepFiles, "/file", true, otherContent, removeFile},
	{"a node of a file", func(v *view) place { return v.node(movingFile) }, inspect.StepFiles, "/file", true, otherContent, removeFile},
	{"a leaf of a directory", func(v *view) place { return v.leaf(movingDir, 0) }, inspect.StepNames, "/dir", false, otherNames,
		removeDirectory},
}

func (m movingPlace) isChunk() bool { return m.step == inspect.StepFiles && m.name == "a chunk" }

// wantRun compares the error that a missing block of this place gives.
func (m movingPlace) wantRun(t *testing.T, what string, out outcome) {
	t.Helper()
	if m.isChunk() {
		out.wantErr(t, what, nil)
		return
	}
	out.wantErr(t, what, inspect.ErrIncomplete)
}

// copyPlace is the same place in the copy of the file.
func (m movingPlace) copyPlace(p place) place {
	p.inode = movingCopy
	return p
}

// TestGoneBlock is test 6 of ADR 0070 §11: a block is at fault, and the state has moved on meanwhile.
func TestGoneBlock(t *testing.T) {
	t.Parallel()
	for _, m := range movingPlaces {
		// Each case changes the bucket at the begin of the step that reads the place. The epochs are those of the
		// state that the check began with, and of the newest one.
		test := func(name string, contents bool, change func(b *bucket, p place), want func(p place, begun, newest uint64) []inspect.Finding,
			wantErr func(t *testing.T, out outcome)) {
			parallel(t, m.name+", "+name, func(t *testing.T) {
				b := plainBucket(t, buildMoving)
				begun, p := b.epoch(), m.place(b.view())
				var newest uint64
				out := b.check(inspect.CheckOptions{Contents: contents, Progress: atBegin(m.step, func() {
					change(b, p)
					newest = b.epoch()
				})})
				out.wantFindings(t, name, want(p, begun, newest)...)
				wantErr(t, out)
			})
		}
		complete := func(t *testing.T, out outcome) { t.Helper(); m.wantRun(t, "a block that is gone", out) }
		incomplete := func(t *testing.T, out outcome) {
			t.Helper()
			out.wantErr(t, "a place that is not checked", inspect.ErrIncomplete)
			out.wantCounted(t, "a place that is not checked", m.step == inspect.StepFiles)
		}
		// both adds the same place of the copy, if there is one.
		both := func(p place, kind inspect.Kind, epoch uint64) []inspect.Finding {
			found := []inspect.Finding{p.finding(kind, epoch, nil), pathOf(p.inode, m.path)}
			if m.hasCopy {
				found = append(found, m.copyPlace(p).finding(kind, epoch, nil), pathOf(movingCopy, "/copy"))
			}
			return found
		}

		// Without Contents, a chunk is looked at only if the listing does not have it.
		for _, contents := range []bool{false, true} {
			test(fmt.Sprintf("the newest state still names it, Contents %v", contents), contents, func(b *bucket, p place) {
				b.lose(p.key())
				b.advance(moved)
			}, func(p place, _, newest uint64) []inspect.Finding {
				return both(p, inspect.KindMissing, newest)
			}, complete)
		}
		test("damaged, and the newest state still names it", true, func(b *bucket, p place) {
			b.change(p.key(), damaged)
			b.advance(moved)
		}, func(p place, _, newest uint64) []inspect.Finding {
			return both(p, inspect.KindDamaged, newest)
		}, complete)

		test("the state is still retained", true, func(b *bucket, p place) {
			b.edit(m.other)
			b.advance(moved - 5)
			b.lose(p.key())
		}, func(p place, begun, _ uint64) []inspect.Finding {
			return both(p, inspect.KindMissing, begun)
		}, complete)

		for name, change := range map[string]func(*stock){"names another block": m.other, "names nothing": m.nothing} {
			for _, isDamaged := range []bool{false, true} {
				kind, gone, fault := inspect.KindMissing, goneText, func([]byte) []byte { return nil }
				if isDamaged {
					kind, gone, fault = inspect.KindDamaged, changedText, damaged
				}
				test(fmt.Sprintf("the newest state %s, damaged %v", name, isDamaged), true, func(b *bucket, p place) {
					b.edit(change)
					b.advance(moved)
					b.change(p.key(), fault)
				}, func(p place, begun, newest uint64) []inspect.Finding {
					found := []inspect.Finding{p.finding(inspect.KindUnchecked, begun, gone)}
					if m.hasCopy {
						// The copy of the file still names the block.
						found = append(found, m.copyPlace(p).finding(kind, newest, nil), pathOf(movingCopy, "/copy"))
					}
					return found
				}, incomplete)
			}
		}

		test("a state with the same epoch and another root", true, func(b *bucket, p place) {
			begun := b.epoch()
			b.edit(m.other)
			b.putInfo(func(i *fsinfo.Info) {
				for j := range i.Retained {
					if i.Retained[j].Epoch == begun {
						i.Retained[j].File = i.Active
					}
				}
			}, nil)
			b.lose(p.key())
		}, func(p place, begun, newest uint64) []inspect.Finding {
			found := []inspect.Finding{p.finding(inspect.KindUnchecked, begun, goneText)}
			if m.hasCopy {
				found = append(found, m.copyPlace(p).finding(inspect.KindMissing, newest, nil), pathOf(movingCopy, "/copy"))
			}
			return found
		}, incomplete)

		test("the way to it cannot be read", true, func(b *bucket, p place) {
			// The newest state has another first block of the inode file, and that one is gone too.
			b.edit(func(s *stock) {
				r := s.record(movingCopy)
				r.Mode = 0o600
				s.put(movingCopy, r)
			})
			b.advance(moved)
			b.lose(p.key())
			b.lose(b.view().inodeBlock(0).key())
		}, func(p place, begun, _ uint64) []inspect.Finding {
			found := []inspect.Finding{p.finding(inspect.KindUnchecked, begun, block.ErrMissing)}
			if m.hasCopy {
				found = append(found, m.copyPlace(p).finding(inspect.KindUnchecked, begun, block.ErrMissing))
			}
			return found
		}, incomplete)
	}
}

// TestSettledPlace is the table of step 4 in ADR 0070 §6, for test 6 of its §11: what a block is when it is fetched
// again.
func TestSettledPlace(t *testing.T) {
	t.Parallel()
	for _, isMoved := range []bool{false, true} {
		// change gives the epoch of the state in which the block is fetched again: the newest one, which still names it.
		change := func(b *bucket) uint64 {
			if isMoved {
				b.advance(moved)
			}
			return b.epoch()
		}
		parallel(t, fmt.Sprintf("a chunk, moved %v", isMoved), func(t *testing.T) {
			b := plainBucket(t, buildRich)
			p := b.view().chunk(richChunks, 1)
			f := b.open()
			var epoch uint64
			begin := func(answers ...answer) inspect.CheckOptions {
				return inspect.CheckOptions{Contents: true, Progress: atBegin(inspect.StepFiles, func() {
					epoch = change(b)
					b.script(p.key(), answers...)
				})}
			}
			out := run(t, context.Background(), f, begin(asMissing, asSound), nil)
			out.wantErr(t, "sound again", nil)
			out.wantFindings(t, "sound again")

			out = run(t, context.Background(), f, begin(asDamaged, asDamaged, asSound), nil)
			out.wantErr(t, "damaged, and sound again", nil)
			out.wantFindings(t, "damaged, and sound again")

			out = run(t, context.Background(), f, begin(asMissing, asError(errStore)), nil)
			out.wantErr(t, "not known", inspect.ErrIncomplete)
			out.wantFindings(t, "not known", p.finding(inspect.KindUnchecked, epoch, errStore))
		})
		for _, m := range kindsOfMetadata {
			parallel(t, fmt.Sprintf("%s, moved %v", m.name, isMoved), func(t *testing.T) {
				b := plainBucket(t, m.build)
				p := m.place(b.view())
				f := b.open()
				for _, c := range []struct {
					name    string
					answers []answer
					err     error
				}{
					{"missing, and sound again", []answer{asMissing, asSound}, soundText},
					{"damaged, and sound again", []answer{asDamaged, asDamaged, asSound}, soundText},
					{"not known", []answer{asMissing, asError(errStore), asError(errStore), asSound}, errStore},
				} {
					var epoch uint64
					out := run(t, context.Background(), f, inspect.CheckOptions{Progress: atBegin(m.step, func() {
						epoch = change(b)
						b.script(p.key(), c.answers...)
					})}, nil)
					out.wantErr(t, c.name, inspect.ErrIncomplete)
					out.wantFindings(t, c.name, p.finding(inspect.KindUnchecked, epoch, c.err))
					out.wantCounted(t, c.name, m.isCounted)
					out.wantDamaged(t, c.name, false)
				}
			})
		}
	}

	// The length of a chunk is compared with its span also when it is found sound here.
	parallel(t, "a chunk with the wrong length", func(t *testing.T) {
		b := plainBucket(t, buildWrongLength)
		epoch, p := b.epoch(), b.view().chunk(wrongLength, 0)
		f := b.open()
		for name, answers := range map[string][]answer{
			"missing, and sound again": {asMissing, asSound},
			"damaged, and sound again": {asDamaged, asDamaged, asSound},
		} {
			b.script(p.key(), answers...)
			out := run(t, context.Background(), f, inspect.CheckOptions{Contents: true}, nil)
			out.wantErr(t, name, nil)
			out.wantFindings(t, name, p.finding(inspect.KindMalformed, epoch, rule{tree: tree.RuleLeaf}), pathOf(wrongLength, "/wrong"))
		}
	})
}

// wrongLength is a file with one chunk of 200 bytes, and its record says 300.
const wrongLength inode.Number = 2

func buildWrongLength(s *stock) {
	root := s.tree(content(1, 200))
	root.Size, root.Used = 300, 300
	s.putFile(wrongLength, root, 1)
	s.root(file("wrong", wrongLength))
}
