package inspect

// StepPaths: the paths of the objects that had a finding of damage.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §5, §7, §8

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"

	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/vfs"
)

const (
	maxPath = 1 << 16 // bytes of a path, before it is quoted

	// nameBytes is about what a kept name takes beside its text.
	nameBytes = 80
)

// wantedName is the name of an object whose path is wanted.
type wantedName struct {
	// What the record says. fileType is 0 if it is damaged or newer, or was not read.
	fileType vfs.FileType
	parent   inode.Number // of a directory

	names     uint64 // how many were found that isName accepts
	directory inode.Number
	name      string
	isBelow   bool // the directory is below the root directory, or is it
}

// isName reports whether a mount follows the entry e of the directory in to the object: it
// goes only by one of the type of the record, and to a directory only from its parent. If
// the record is not known, every name counts.
func (w *wantedName) isName(in inode.Number, e *dir.Entry) bool {
	if w.fileType == 0 {
		return true
	}
	return e.Type == w.fileType && (w.fileType != vfs.TypeDir || w.parent == in)
}

// pathFinder is what StepPaths holds.
type pathFinder struct {
	table *table // of directories only

	// mu guards the marks in table, and the fields below. The keys of wanted do not change
	// once the step has begun, so a look for one needs no lock.
	mu     sync.Mutex
	wanted map[inode.Number]*wantedName
	above  map[inode.Number]string // the names of the directories above the wanted ones
	isCut  bool                    // there was no room for all names in above
}

// findPaths is StepPaths. It runs only if there is damage in an object. Damage that this step
// is the first to find comes too late for a path, and HasAllPaths is then false.
func (r *run) findPaths() error {
	if len(r.wanted) == 0 {
		return nil
	}
	f := &pathFinder{
		table:  newTable(r.o.MaxTable),
		wanted: make(map[inode.Number]*wantedName),
		above:  make(map[inode.Number]string),
	}
	for n := range r.wanted {
		f.wanted[n] = new(wantedName)
	}
	before := r.losses.Load()
	if err := r.endStep(r.readPaths(f)); err != nil {
		return err
	}
	if f.table.isFull {
		return nil
	}
	hasAll := r.losses.Load() == before
	for _, n := range slices.Sorted(maps.Keys(f.wanted)) {
		path, isKnown := f.path(n, hasAll)
		if !isKnown {
			continue
		}
		if err := r.emit(Finding{Kind: KindPath, Inode: n, Name: path}); err != nil {
			return err
		}
	}
	return nil
}

// readPaths reads the parents of all directories, then all names, and then the names of
// the directories above a wanted object.
func (r *run) readPaths(f *pathFinder) error {
	total := r.fs.state.Active.Inodes
	m := r.begin(StepPaths, 1, total)
	if err := r.readParents(f); err != nil || f.table.isFull {
		return err
	}
	f.table.findLoops()
	all := func(inode.Number) bool { return true }
	if err := r.eachDirectory(m, all, f.takeWanted); err != nil {
		return err
	}
	if !f.markAbove() {
		return nil
	}
	m = r.begin(StepPaths, 2, total)
	return r.eachDirectory(m, f.isAbove, f.takeAbove)
}

// readParents reads every record, for the parents of the directories and for what the records
// of the wanted objects say.
func (r *run) readParents(f *pathFinder) error {
	c := r.newCrew(r.ctx)
	return c.run(func() error {
		return r.eachBlock(c, func(_ context.Context, index uint64, records []byte) error {
			p := new(piece)
			err := r.eachRecord(index, records, func(n inode.Number, record *inode.Record) error {
				if record == nil {
					return nil
				}
				f.noteRecord(n, record)
				if record.Type == vfs.TypeDir {
					_, slot := split(n)
					p.addDir(slot, record)
				}
				return nil
			})
			if err == nil && p.extra != nil {
				f.table.put(index, p)
			}
			return err
		})
	})
}

func (f *pathFinder) noteRecord(n inode.Number, record *inode.Record) {
	w := f.wanted[n]
	if w == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	w.fileType, w.parent = record.Type, record.Parent
}

// takeWanted keeps one name of each wanted object: one that leads to the root directory if
// there is one, and else any.
func (f *pathFinder) takeWanted(in inode.Number, entries []dir.Entry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	isBelow := f.table.leadsToRoot(in)
	for i := range entries {
		e := &entries[i]
		w := f.wanted[inode.Number(e.Number)]
		if w == nil || !w.isName(in, e) {
			continue
		}
		w.names++
		if w.names == 1 || isBelow && !w.isBelow || isBelow == w.isBelow &&
			cmp.Or(cmp.Compare(in, w.directory), cmp.Compare(e.Name, w.name)) < 0 {
			w.directory, w.name, w.isBelow = in, strings.Clone(e.Name), isBelow
		}
	}
	return nil
}

// markAbove marks every directory whose name is part of a path, and reports whether there
// is one. No worker runs.
func (f *pathFinder) markAbove() bool {
	hasAny := false
	for _, w := range f.wanted {
		if w.names == 0 || !w.isBelow {
			continue
		}
		for at := w.directory; at != inode.Root; {
			d := f.table.dir(at)
			if d == nil || d.marks&dirAbove != 0 {
				break
			}
			d.marks |= dirAbove
			hasAny = true
			at = d.parent
		}
	}
	return hasAny
}

// isAbove reports whether a directory can hold the name of a marked one.
func (f *pathFinder) isAbove(n inode.Number) bool {
	if n == inode.Root {
		return true
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.table.dir(n)
	return d != nil && d.marks&dirAbove != 0
}

func (f *pathFinder) takeAbove(in inode.Number, entries []dir.Entry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range entries {
		e := &entries[i]
		n := inode.Number(e.Number)
		if f.isCut || e.Type != vfs.TypeDir {
			continue
		}
		d := f.table.dir(n)
		if d == nil || d.marks&dirAbove == 0 || d.parent != in {
			continue
		}
		if _, ok := f.above[n]; ok {
			continue
		}
		size := int64(len(e.Name)) + nameBytes
		if size > f.table.limit-f.table.used {
			f.isCut = true
			continue
		}
		f.table.used += size
		f.above[n] = strings.Clone(e.Name)
	}
	return nil
}

// path returns the path of n, and an empty one if no name leads to it. isKnown is false if
// neither can be said. hasAll says that every directory was read.
func (f *pathFinder) path(n inode.Number, hasAll bool) (path string, isKnown bool) {
	if n == inode.Root {
		return "/", true
	}
	w := f.wanted[n]
	if w.names == 0 || !w.isBelow {
		return "", hasAll
	}

	size := 1 + len(w.name)
	parts := []string{w.name}
	for at := w.directory; at != inode.Root; {
		if size > maxPath {
			return "", false
		}
		d := f.table.dir(at)
		if d == nil {
			return "", false // cannot happen: the chain leads to the root directory
		}
		name, ok := f.above[at]
		if !ok {
			// The directory has no name in its parent, so nothing leads to n by this name.
			// Another name of n can, and a name can be in a part that was not read.
			return "", hasAll && !f.isCut && w.names == 1
		}
		size += 1 + len(name)
		parts = append(parts, name)
		at = d.parent
	}
	if size > maxPath {
		return "", false
	}
	slices.Reverse(parts)
	return "/" + strings.Join(parts, "/"), true
}
