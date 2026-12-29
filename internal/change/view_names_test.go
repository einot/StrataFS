package change_test

// Tests of ViewNames and ViewName, part P7b of ADR 0069: a directory and the objects that it names, all of one
// moment.

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"

	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// doAndCreate is a step with one Create. It gives the number of the new object.
func doAndCreate(f *filesystem, ops ...op) inode.Number {
	f.t.Helper()
	f.note("a step: %v", ops)
	c := f.call(ops...)
	f.finish(c)
	return c.made
}

// viewHashName is a name with this hash.
func viewHashName(hash uint64, text string) string {
	return fmt.Sprintf("#%014x %s", hash, text)
}

// wantOneView compares a view of a directory and of objects with ViewDir, or with what stands for it, and with
// ViewObject of each number.
func wantOneView(f *filesystem, what string, got change.DirView, objects []change.ObjectView, want change.DirView, numbers []inode.Number) {
	f.t.Helper()
	if got.ObjectView != want.ObjectView || got.More != want.More || !slices.Equal(got.Changes, want.Changes) {
		f.fatal("%s gives the directory %+v, want %+v (ADR 0069)", what, got, want)
	}
	if len(objects) != len(numbers) {
		f.fatal("%s gives %d objects, want the %d that were asked for (ADR 0069)", what, len(objects), len(numbers))
	}
	for i, n := range numbers {
		if want := f.sets.ViewObject(n); objects[i] != want {
			f.fatal("%s gives %+v as object %d, which is %d, want %+v (ADR 0069)", what, objects[i], i, n, want)
		}
	}
}

// wantViewNames compares ViewNames with ViewDir and ViewObject, from the start, from each cookie of a change and
// from the end, with pages of several lengths.
func wantViewNames(f *filesystem, when string, d inode.Number, lists ...[]inode.Number) {
	f.t.Helper()
	after := []uint64{0, 1<<63 - 1}
	for _, c := range f.sets.ViewDir(d, 0, 1000).Changes {
		after = append(after, c.Cookie-1, c.Cookie)
	}
	for _, numbers := range lists {
		for _, from := range after {
			for _, most := range []int{1, 2, 1000} {
				got, objects := f.sets.ViewNames(d, from, most, numbers)
				what := fmt.Sprintf("%s: ViewNames of %d after %#x with at most %d and the numbers %v", when, d, from, most, numbers)
				wantOneView(f, what, got, objects, f.sets.ViewDir(d, from, most), numbers)
			}
		}
	}
}

// TestViewNamesIsViewDirAndViewObject covers ADR 0069: in each state of the sets, ViewNames gives what ViewDir and
// ViewObject give.
func TestViewNamesIsViewDirAndViewObject(t *testing.T) {
	const (
		file   inode.Number = 2
		freed  inode.Number = 3
		nobody inode.Number = 5000
	)
	b := fullModel(slot, 2*slot)
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{file: build(t, b), freed: build(t, b)})
	f.do(link(inode.Root, "file", file), link(inode.Root, "freed", freed), link(inode.Root, "stays", f.newNumber()))
	f.settle()
	numbers := []inode.Number{file, freed, nobody}
	check := func(when string) {
		t.Helper()
		f.note("the views %s", when)
		wantViewNames(f, when, inode.Root, nil, []inode.Number{file}, []inode.Number{file, inode.Root, file}, numbers)
	}
	check("without a change")

	made := doAndCreate(f, create(inode.Root, fileRecord(50, tree.Root{})), link(inode.Root, "new", created), write(created, 0, someBytes(1, 200)))
	numbers = append(numbers, made)
	f.do(unlink(inode.Root, "freed"), free(freed, inode.Root))
	f.do(write(file, 3*slot, someBytes(2, 100)))
	check("with a live set")

	p := f.seal()
	check("with a sealed set")

	r := f.record(file)
	r.UID = 77
	f.do(setRecord(file, r), unlink(inode.Root, "stays"), link(inode.Root, "later", file))
	numbers = append(numbers, doAndCreate(f, create(inode.Root, newDir(inode.Root)), linkAs(inode.Root, "directory", created, vfs.TypeDir)))
	check("with both sets")

	p.end()
	check("after End")

	p = f.seal()
	f.do(link(inode.Root, "during the point", f.newNumber()), resize(made, 10))
	p.giveBack()
	check("after GiveBack")
	f.settle()
	check("after all is stored")
}

// TestViewsOfAFreedDirectory covers ADR 0069: the views of a directory that is gone have no change, and the objects
// are there all the same.
func TestViewsOfAFreedDirectory(t *testing.T) {
	const file inode.Number = 2
	for _, isStored := range []bool{false, true} {
		t.Run(fmt.Sprintf("the directory was stored: %v", isStored), func(t *testing.T) {
			f := newFilesystem(t, slot, map[inode.Number]*builtFile{file: build(t, fullModel(slot, slot))})
			d := doAndCreate(f, create(inode.Root, newDir(inode.Root)), linkAs(inode.Root, "directory", created, vfs.TypeDir))
			f.do(link(d, "name", file))
			if isStored {
				f.settle()
			}
			r := f.record(file)
			r.UID = 77
			f.do(unlink(d, "name"), unlink(inode.Root, "directory"), free(d, inode.Root), setRecord(file, r))
			numbers := []inode.Number{file, d, inode.Root}
			check := func(when string) {
				t.Helper()
				for name, view := range map[string]func() (change.DirView, []change.ObjectView){
					"ViewNames": func() (change.DirView, []change.ObjectView) { return f.sets.ViewNames(d, 0, 100, numbers) },
					"ViewName":  func() (change.DirView, []change.ObjectView) { return f.sets.ViewName(d, "name", numbers) },
				} {
					got, objects := view()
					if !got.IsGone || got.More || len(got.Changes) != 0 {
						f.fatal("%s of a freed directory %s gives %+v, want IsGone and no change (ADR 0069)", name, when, got)
					}
					wantOneView(f, name+" of a freed directory "+when, got, objects, change.DirView{ObjectView: f.sets.ViewObject(d)}, numbers)
					if o := objects[0]; o.IsGone || !o.HasRecord || o.Record.UID != 77 {
						f.fatal("%s of a freed directory %s gives the file %+v, want it with the UID 77 (ADR 0069)", name, when, o)
					}
				}
			}
			check("in the live set")
			p := f.seal()
			check("in the sealed set")
			p.giveBack()
			check("after GiveBack")
			f.settle()
		})
	}
}

// TestViewNameHasOneHash covers ADR 0069: ViewName gives each changed name with the hash of its name, ascending, and
// none of another hash, the hashes beside it included.
func TestViewNameHasOneHash(t *testing.T) {
	const (
		full    = 1000 // this hash has as many names as one can have
		highest = 1<<56 - 1
	)
	hashes := []uint64{1, 2, 500, 501, 502, highest - 1, highest}
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{2: build(t, fullModel(slot, slot))})
	var ops []op
	for _, h := range append(slices.Clone(hashes), full-1, full+1) {
		for _, text := range []string{"a", "b"} {
			ops = append(ops, link(inode.Root, viewHashName(h, text), f.newNumber()))
		}
	}
	for i := range 127 {
		ops = append(ops, link(inode.Root, viewHashName(full, fmt.Sprint(i)), f.newNumber()))
	}
	for some := range slices.Chunk(ops, 32) {
		f.do(some...)
	}
	f.settle()

	numbers := []inode.Number{2, 3, inode.Root}
	all := append(slices.Clone(hashes), full-1, full, full+1, 7777)
	check := func(when string) map[uint64][]dir.Change {
		t.Helper()
		f.note("the views %s", when)
		want := make(map[uint64][]dir.Change)
		for _, c := range differences(f.below[inode.Root], f.names[inode.Root]) {
			want[c.Cookie>>7] = append(want[c.Cookie>>7], c)
		}
		for _, h := range all {
			for _, text := range []string{"a", "is not there"} {
				got, objects := f.sets.ViewName(inode.Root, viewHashName(h, text), numbers)
				v := change.DirView{ObjectView: f.sets.ViewObject(inode.Root), Changes: want[h]}
				wantOneView(f, fmt.Sprintf("%s: ViewName of a name with the hash %#x", when, h), got, objects, v, numbers)
			}
		}
		return want
	}
	check("without a change")

	for _, h := range hashes {
		f.do(link(inode.Root, viewHashName(h, "a"), f.newNumber()), unlink(inode.Root, viewHashName(h, "b")), link(inode.Root, viewHashName(h, "c"), f.newNumber()),
			link(inode.Root, viewHashName(h, "d"), f.newNumber()))
	}
	f.do(link(inode.Root, viewHashName(full-1, "c"), f.newNumber()), link(inode.Root, viewHashName(full, "0"), f.newNumber()),
		link(inode.Root, viewHashName(full, "the last"), f.newNumber()), link(inode.Root, viewHashName(full+1, "c"), f.newNumber()))
	want := check("with a live set")
	if c := want[full]; len(c) != 2 || c[0].Cookie != full<<7 || c[1].Cookie != full<<7+127 {
		t.Errorf("the changes of the hash %d are %+v, and the test needs its lowest and its highest cookie", full, c)
	}
	for _, h := range hashes {
		if len(want[h]) != 3 {
			t.Errorf("the hash %#x has %d changes, and the test needs 3, since c takes the cookie of b", h, len(want[h]))
		}
	}

	p := f.seal()
	check("with a sealed set")

	// What the sealed set added goes, so that cookie is as in the stored root. The one of c is not.
	f.do(unlink(inode.Root, viewHashName(501, "d")), link(inode.Root, viewHashName(502, "e"), f.newNumber()))
	if want := check("with both sets"); len(want[501]) != 2 || len(want[502]) != 4 {
		t.Errorf("the hashes 501 and 502 have %d and %d changes, and the test needs 2 and 4", len(want[501]), len(want[502]))
	}
	p.giveBack()
	check("after GiveBack")
	p = f.seal()
	f.do(link(inode.Root, viewHashName(highest, "e"), f.newNumber()))
	p.end()
	check("after End")
	f.settle()
	check("after all is stored")
}

// momentHash is the one hash of the names of TestViewsAreOfOneMoment.
const momentHash uint64 = 0xabc

// momentOf reads which step a view shows: that of the name, and that of the record. Raw.
func momentOf(f *filesystem, v change.DirView, object change.ObjectView, n inode.Number) (name string, uid uint32, err error) {
	ctx := context.Background()
	stored := func(n inode.Number) (inode.Record, error) {
		raw, err := f.file.Read(ctx, v.Root, n)
		if err != nil {
			return inode.Record{}, err
		}
		_, r, err := f.codec.Judge(n, &raw)
		return r, err
	}
	var entries []dir.Entry
	switch len(v.Changes) {
	case 0:
		r, err := stored(inode.Root)
		if err != nil {
			return "", 0, err
		}
		err = f.dirs.Walk(ctx, r.Dir, func(i dir.Item) (bool, error) {
			entries = append(entries, i.Entries...)
			return true, i.Err
		})
		if err != nil {
			return "", 0, err
		}
	case 1:
		entries = append(entries, v.Changes[0].New)
	default:
		return "", 0, fmt.Errorf("the view has the changes %+v, want at most one, since each new name takes the cookie of the old one", v.Changes)
	}
	if len(entries) != 1 || entries[0].Number != uint64(n) {
		return "", 0, fmt.Errorf("the view shows the names %+v, want one of the file %d", entries, n)
	}
	r := object.Record
	if !object.HasRecord {
		if r, err = stored(n); err != nil {
			return "", 0, err
		}
	}
	return entries[0].Name, r.UID, nil
}

// TestViewsAreOfOneMoment covers ADR 0069 under the race detector. Each step renames a file and changes its owner,
// beside seals, points that are stored and points that are given back. Each view shows both changes of a step or
// neither, and one stored root everywhere.
func TestViewsAreOfOneMoment(t *testing.T) {
	const (
		n       inode.Number = 2
		steps                = 240 // a multiple of 6
		readers              = 4
	)
	name := func(i uint32) string { return viewHashName(momentHash, fmt.Sprintf("step %d", i)) }
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{n: build(t, fullModel(slot, slot))})
	r := f.record(n)
	r.UID = 0
	f.do(link(inode.Root, name(0), n), setRecord(n, r))
	f.settle()

	var isOver atomic.Bool
	defer isOver.Store(true)
	numbers := []inode.Number{n, inode.Root, n}
	read := func(byName bool) error {
		last := uint32(0)
		for isLast := false; !isLast; {
			isLast = isOver.Load()
			var v change.DirView
			var objects []change.ObjectView
			if byName {
				v, objects = f.sets.ViewName(inode.Root, name(0), numbers)
			} else {
				v, objects = f.sets.ViewNames(inode.Root, 0, 10, numbers)
			}
			if len(objects) != len(numbers) {
				return fmt.Errorf("a view has %d objects, want %d", len(objects), len(numbers))
			}
			for _, o := range objects {
				if o.Root != v.Root {
					return fmt.Errorf("a view has the root %+v for the directory and %+v for an object", v.Root, o.Root)
				}
			}
			if objects[0] != objects[2] || objects[1] != v.ObjectView {
				return fmt.Errorf("one view has one object twice, as %+v and %+v, or as %+v and %+v", objects[0], objects[2], objects[1], v.ObjectView)
			}
			got, uid, err := momentOf(f, v, objects[0], n)
			if err != nil {
				return err
			}
			if got != name(uid) || uid < last {
				return fmt.Errorf("a view shows the name %q and the record of step %d, after one of step %d, want both of one step", got, uid, last)
			}
			last = uid
		}
		if last != steps {
			return fmt.Errorf("the last view shows step %d, want %d", last, steps)
		}
		return nil
	}
	ended := make(chan error, readers)
	for k := range readers {
		go func() { ended <- read(k%2 == 0) }()
	}

	f.note("%d raw steps, with seals and points", steps)
	var z *change.Sealed
	for i := uint32(1); i <= steps; i++ {
		r.UID = i
		_, err := f.newCall(stepOf(unlink(inode.Root, name(i-1)), link(inode.Root, name(i), n), setRecord(n, r))).run()
		f.must(err)
		runtime.Gosched()
		switch i % 6 {
		case 2:
			if z = f.sets.Seal(); z == nil {
				f.fatal("Seal gives no set after step %d (ADR 0068 §13)", i)
			}
		case 5:
			if i%12 == 5 {
				f.sets.GiveBack(z)
				continue
			}
			p := f.pointOf(z)
			f.must(p.build())
			f.must(p.commit())
			f.must(drain(f.sets))
		}
	}
	isOver.Store(true)
	for range readers {
		if err := <-ended; err != nil {
			t.Errorf("%v (ADR 0069)", err)
		}
	}
	if live, sealed := f.sets.Counts(); live == 0 || sealed != 0 {
		t.Errorf("Counts = %d, %d at the end, want changes in the live set alone (ADR 0068 §13)", live, sealed)
	}
}
