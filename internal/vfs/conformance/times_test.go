package conformance

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"strata/internal/vfs"
)

// Group M: which call moves which time. "To move a time is to set it to the
// server's clock, as read in the step that makes the call's change." (the vfs.FS
// doc comment).
//
// No test depends on how fine the clock is. An mtime or an atime is set to a
// chosen past value before the call. A ctime cannot be chosen, so the server's
// clock is first seen to pass every ctime watched, and a time that moves is then
// after them.
//
// These tests assume that the clock is not set back while they run. Nothing here
// tests that it may be, or that two changes may get the same time: "a caller must
// allow for" both.
var timesTests = []conformanceTest{
	{"CreationMovesItsDirectory", testCreationMovesItsDirectory},
	{"RemovalMovesItsDirectory", testRemovalMovesItsDirectory},
	{"Rename", testRenameMovesTimes},
	{"Write", testWriteMovesTimes},
	{"SetAttrToPresentValues", testSetAttrToPresentValues},
	{"SetAttrOfASize", testSetAttrOfASizeMovesTimes},
	{"SetAttrOfOneTime", testSetAttrOfOneTime},
	{"CreateWithASize", testCreateWithASizeMovesTimes},
	{"NothingToChange", testNothingToChangeMovesNoTime},
	{"CallsThatChangeNothing", testReadingMovesNoTime},
	{"CommitAndRestart", testCommitAndRestartMoveNoTime},
}

// timeChange is what one call must do to the times of one object. The zero value
// is that it changes none of them.
type timeChange struct {
	ctime bool // the ctime moves
	mtime bool // the mtime moves
	atime bool // the atime moves

	// anyATime leaves the atime unchecked.
	anyATime bool

	// setATime and setMTime are the exact values that the call sets, if they
	// are not zero.
	setATime, setMTime time.Time
}

// timeWatched is one object whose times are watched.
type timeWatched struct {
	name string
	h    vfs.Handle
	want timeChange

	// asMade is set for an object that must not be given a SetAttr, so its mtime
	// and atime are those it was made with.
	asMade bool

	// before is the object's attributes before the call.
	before vfs.Attr
}

// timeWatch watches the times of objects across one call after another. All of
// them belong to callerOwner.
type timeWatch struct {
	e       *env
	probe   vfs.Handle
	objects []*timeWatched

	// latest is the latest ctime that arm recorded, which the clock has passed.
	latest time.Time

	// probed counts the changes to the probe file.
	probed int
}

// newTimeWatch makes a filesystem with a probe file, in a directory of its own,
// and a bystander, whose times no call may change.
func newTimeWatch(t *testing.T, b backend) *timeWatch {
	t.Helper()
	e := newEnv(t, b)
	probeDir := e.mkdir(callerOwner, e.root(), "probe-dir", 0o755)
	w := &timeWatch{e: e, probe: e.create(callerOwner, probeDir, "probe", 0o644)}
	w.watch("a bystander", e.create(callerOwner, e.root(), "bystander", 0o644), timeChange{})
	return w
}

// watch adds an object to which every later call must do want.
func (w *timeWatch) watch(name string, h vfs.Handle, want timeChange) *timeWatched {
	o := &timeWatched{name: name, h: h, want: want}
	w.objects = append(w.objects, o)
	return o
}

// arm sets the atime and mtime of each object to chosen values, records its
// attributes, and returns once the server's clock has passed every ctime.
func (w *timeWatch) arm() {
	w.e.t.Helper()
	w.latest = time.Time{}
	for _, o := range w.objects {
		if !o.asMade {
			sa := vfs.SetAttr{ATime: clientTime(chosenATime), MTime: clientTime(chosenMTime)}
			w.e.setAttr(callerOwner, o.h, sa)
		}
		o.before = w.e.getAttr(o.h)
		if o.before.CTime.After(w.latest) {
			w.latest = o.before.CTime
		}
	}
	w.waitPast(w.latest)
}

// waitPast returns once a change gets a ctime after t. It repeats a SetAttr on
// the probe file, which no test watches, and ends the test after about 10 s. The
// mode is a new one each time, so that a backend that wrongly leaves the ctime
// alone when nothing differs fails SetAttrToPresentValues and not every test.
func (w *timeWatch) waitPast(t time.Time) {
	w.e.t.Helper()
	modes := [2]uint32{0o600, 0o644}
	deadline := time.Now().Add(10 * time.Second)
	for {
		a := w.e.setAttr(callerOwner, w.probe, vfs.SetAttr{Mode: ptr(modes[w.probed%2])})
		w.probed++
		if a.CTime.After(t) {
			return
		}
		if time.Now().After(deadline) {
			w.e.t.Fatalf("for 10 s no SetAttr gave a ctime after %v; the last gave %v", t, a.CTime)
		}
	}
}

// check compares each object's times with those that arm recorded.
func (w *timeWatch) check(what string) {
	w.e.t.Helper()
	for _, o := range w.objects {
		got := w.e.getAttr(o.h)
		where := what + ": " + o.name

		if o.want.atime {
			if !got.ATime.After(w.latest) {
				w.e.t.Errorf("%s: atime is %v, want one after %v", where, got.ATime, w.latest)
			}
		} else if !o.want.anyATime {
			want := o.before.ATime
			if !o.want.setATime.IsZero() {
				want = o.want.setATime
			}
			if !got.ATime.Equal(want) {
				w.e.t.Errorf("%s: atime is %v, want %v", where, got.ATime, want)
			}
		}

		if o.want.mtime {
			if !got.MTime.After(w.latest) {
				w.e.t.Errorf("%s: mtime is %v, want one after %v", where, got.MTime, w.latest)
			}
		} else {
			want := o.before.MTime
			if !o.want.setMTime.IsZero() {
				want = o.want.setMTime
			}
			if !got.MTime.Equal(want) {
				w.e.t.Errorf("%s: mtime is %v, want %v", where, got.MTime, want)
			}
		}

		if o.want.ctime {
			if !got.CTime.After(o.before.CTime) {
				w.e.t.Errorf("%s: ctime is %v, want one after %v", where, got.CTime, o.before.CTime)
			}
		} else if !got.CTime.Equal(o.before.CTime) {
			w.e.t.Errorf("%s: ctime is %v, want %v", where, got.CTime, o.before.CTime)
		}
	}
}

// during arms the watch, makes one call, which must succeed, and checks.
func (w *timeWatch) during(what string, call func() error) {
	w.e.t.Helper()
	w.arm()
	w.e.must(what, call())
	w.check("after " + what)
}

// testCreationMovesItsDirectory: "Create, CreateExclusive, Mkdir and Symlink,
// when they make an object, set its three times, as Create says, and move the
// mtime and ctime of its directory."
//
// Source: the vfs.FS doc comment, on times.
func testCreationMovesItsDirectory(t *testing.T, b backend) {
	w := newTimeWatch(t, b)
	e := w.e
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o755)
	o := w.watch("the directory", dir, timeChange{ctime: true, mtime: true})

	calls := []struct {
		name string
		call func(name string) (vfs.Handle, vfs.Attr, error)
	}{
		{"Create with excl", func(name string) (vfs.Handle, vfs.Attr, error) {
			return e.fs.Create(e.ctx, callerOwner, dir, name, vfs.SetAttr{}, true)
		}},
		{"Create without excl", func(name string) (vfs.Handle, vfs.Attr, error) {
			return e.fs.Create(e.ctx, callerOwner, dir, name, vfs.SetAttr{}, false)
		}},
		{"CreateExclusive", func(name string) (vfs.Handle, vfs.Attr, error) {
			return e.fs.CreateExclusive(e.ctx, callerOwner, dir, name, verfA)
		}},
		{"Mkdir", func(name string) (vfs.Handle, vfs.Attr, error) {
			return e.fs.Mkdir(e.ctx, callerOwner, dir, name, vfs.SetAttr{})
		}},
		{"Symlink", func(name string) (vfs.Handle, vfs.Attr, error) {
			return e.fs.Symlink(e.ctx, callerOwner, dir, name, "target", vfs.SetAttr{})
		}},
	}
	for i, c := range calls {
		w.during(c.name, func() error {
			_, a, err := c.call(fmt.Sprintf("new-%d", i))
			if err == nil && (!a.ATime.Equal(a.CTime) || !a.MTime.Equal(a.CTime)) {
				t.Errorf("%s made an object with atime %v, mtime %v and ctime %v, which are not equal", c.name, a.ATime,
					a.MTime, a.CTime)
			}
			if err == nil && !a.CTime.After(o.before.CTime) {
				t.Errorf("%s made an object with ctime %v, want one after %v, the directory's before the call", c.name,
					a.CTime, o.before.CTime)
			}
			return err
		})
	}
}

// testRemovalMovesItsDirectory: "Remove and Rmdir move the mtime and ctime of the
// directory."
//
// Source: the vfs.FS doc comment, on times.
func testRemovalMovesItsDirectory(t *testing.T, b backend) {
	w := newTimeWatch(t, b)
	e := w.e
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o755)
	e.create(callerOwner, dir, "file", 0o644)
	e.symlink(callerOwner, dir, "link", "target")
	e.mkdir(callerOwner, dir, "sub", 0o755)
	w.watch("the directory", dir, timeChange{ctime: true, mtime: true})

	w.during("Remove of a file", func() error { return e.fs.Remove(e.ctx, callerOwner, dir, "file") })
	w.during("Remove of a link", func() error { return e.fs.Remove(e.ctx, callerOwner, dir, "link") })
	w.during("Rmdir", func() error { return e.fs.Rmdir(e.ctx, callerOwner, dir, "sub") })
}

// testRenameMovesTimes: "Rename moves those of both its directories, and the
// ctime of the object it moves, but not that object's mtime."
//
// Source: the vfs.FS doc comment, on times.
func testRenameMovesTimes(t *testing.T, b backend) {
	kinds := []struct {
		name string
		make func(e *env, dir vfs.Handle, name string) vfs.Handle
	}{
		{"file", func(e *env, dir vfs.Handle, name string) vfs.Handle {
			return e.create(callerOwner, dir, name, 0o644)
		}},
		{"directory", func(e *env, dir vfs.Handle, name string) vfs.Handle {
			return e.mkdir(callerOwner, dir, name, 0o755)
		}},
	}
	for _, kind := range kinds {
		for _, between := range []bool{false, true} {
			for _, onto := range []bool{false, true} {
				name := fmt.Sprintf("%s, between directories %v, onto another %v", kind.name, between, onto)
				t.Run(name, func(t *testing.T) {
					w := newTimeWatch(t, b)
					e := w.e
					from := e.mkdir(callerOwner, e.root(), "from", 0o755)
					w.watch("the source directory", from, timeChange{ctime: true, mtime: true})
					to := from
					if between {
						to = e.mkdir(callerOwner, e.root(), "to", 0o755)
						w.watch("the target directory", to, timeChange{ctime: true, mtime: true})
					}
					w.watch("the moved object", kind.make(e, from, "old"), timeChange{ctime: true})
					if onto {
						kind.make(e, to, "new")
					}
					w.during("Rename", func() error {
						return e.fs.Rename(e.ctx, callerOwner, from, "old", to, "new")
					})
				})
			}
		}
	}
}

// testWriteMovesTimes: "Write, of at least one byte, moves the mtime and ctime of
// the file", and "may move the file's atime too". That holds for the bytes that
// the file already has, since they are written all the same. "No other time
// changes", so the directory's do not.
//
// Source: the vfs.FS doc comment, on times.
func testWriteMovesTimes(t *testing.T, b backend) {
	w := newTimeWatch(t, b)
	e := w.e
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o755)
	file := e.createWith(callerOwner, dir, "file", 0o644, []byte("0123456789"))
	w.watch("the directory", dir, timeChange{})
	w.watch("the file", file, timeChange{ctime: true, mtime: true, anyATime: true})

	for _, how := range []vfs.Stability{vfs.Unstable, vfs.FileSync} {
		for _, data := range []string{"abc", "abc", "x"} {
			what := fmt.Sprintf("Write of %q with stability %d", data, how)
			w.during(what, func() error {
				_, _, err := e.fs.Write(e.ctx, callerOwner, file, 0, []byte(data), how)
				return err
			})
		}
	}
}

// testSetAttrToPresentValues: "SetAttr, if it sets at least one attribute, moves
// the ctime of the object [...] It does so even if each value it sets is the one
// the object had."
//
// Source: the vfs.FS doc comment, on times.
func testSetAttrToPresentValues(t *testing.T, b backend) {
	w := newTimeWatch(t, b)
	e := w.e
	objects := []struct {
		name string
		h    vfs.Handle
	}{
		{"a file", e.create(callerOwner, e.root(), "file", 0o644)},
		{"a directory", e.mkdir(callerOwner, e.root(), "dir", 0o755)},
	}
	for _, obj := range objects {
		a := e.getAttr(obj.h)
		sets := []struct {
			name string
			sa   vfs.SetAttr
		}{
			{"mode", vfs.SetAttr{Mode: ptr(a.Mode)}},
			{"owner", vfs.SetAttr{UID: ptr(a.UID)}},
			{"group", vfs.SetAttr{GID: ptr(a.GID)}},
		}
		o := w.watch(obj.name, obj.h, timeChange{ctime: true})
		for _, set := range sets {
			w.during(fmt.Sprintf("SetAttr of the %s that %s has", set.name, obj.name), func() error {
				_, err := e.fs.SetAttr(e.ctx, callerOwner, obj.h, set.sa)
				return err
			})
		}
		o.want = timeChange{}
	}
}

// testSetAttrOfASizeMovesTimes: SetAttr moves the ctime, "and if it sets a size,
// the mtime too, unless sa.MTime sets that. It does so even if each value it sets
// is the one the object had."
//
// Source: the vfs.FS doc comment, on times.
func testSetAttrOfASizeMovesTimes(t *testing.T, b backend) {
	w := newTimeWatch(t, b)
	e := w.e
	file := e.createWith(callerOwner, e.root(), "file", 0o644, []byte("0123456789"))
	o := w.watch("the file", file, timeChange{})
	clients := chosenMTime.Add(time.Hour)
	for _, size := range []uint64{4, 4, 20} {
		o.want = timeChange{ctime: true, mtime: true}
		w.during(fmt.Sprintf("SetAttr of size %d", size), func() error {
			_, err := e.fs.SetAttr(e.ctx, callerOwner, file, vfs.SetAttr{Size: &size})
			return err
		})
	}
	for _, size := range []uint64{20, 4, 10} {
		o.want = timeChange{ctime: true, setMTime: clients}
		w.during(fmt.Sprintf("SetAttr of size %d and a client's mtime", size), func() error {
			sa := vfs.SetAttr{Size: &size, MTime: clientTime(clients)}
			_, err := e.fs.SetAttr(e.ctx, callerOwner, file, sa)
			return err
		})
	}
}

// testSetAttrOfOneTime: a SetAttr of one time moves the ctime, and "No other time
// changes, except that SetAttr sets those that sa.ATime and sa.MTime ask for".
//
// Source: the vfs.FS doc comment, on times.
func testSetAttrOfOneTime(t *testing.T, b backend) {
	w := newTimeWatch(t, b)
	e := w.e
	file := e.create(callerOwner, e.root(), "file", 0o644)
	o := w.watch("the file", file, timeChange{})
	set := chosenMTime.Add(time.Hour)

	o.want = timeChange{ctime: true, setATime: set}
	w.during("SetAttr of the atime alone", func() error {
		_, err := e.fs.SetAttr(e.ctx, callerOwner, file, vfs.SetAttr{ATime: clientTime(set)})
		return err
	})
	o.want = timeChange{ctime: true, setMTime: set}
	w.during("SetAttr of the mtime alone", func() error {
		_, err := e.fs.SetAttr(e.ctx, callerOwner, file, vfs.SetAttr{MTime: clientTime(set)})
		return err
	})
	o.want = timeChange{ctime: true, atime: true}
	w.during("SetAttr of the atime alone to the server's time", func() error {
		_, err := e.fs.SetAttr(e.ctx, callerOwner, file, vfs.SetAttr{ATime: serverTime()})
		return err
	})
	o.want = timeChange{ctime: true, mtime: true}
	w.during("SetAttr of the mtime alone to the server's time", func() error {
		_, err := e.fs.SetAttr(e.ctx, callerOwner, file, vfs.SetAttr{MTime: serverTime()})
		return err
	})
}

// testCreateWithASizeMovesTimes: "Create, if it gives a size to a file that
// exists, moves the mtime and ctime of that file, even if it had that size, and no
// time of its directory." A time that the call asks for is not applied.
//
// Source: the vfs.FS doc comment, on times; the Create doc comment; ADR 0077
// section 1.
func testCreateWithASizeMovesTimes(t *testing.T, b backend) {
	w := newTimeWatch(t, b)
	e := w.e
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o777)
	file := e.createWith(callerOwner, dir, "file", 0o664, []byte("0123456789"))
	w.watch("the directory", dir, timeChange{})
	w.watch("the file", file, timeChange{ctime: true, mtime: true})
	for _, c := range []vfs.Caller{callerOwner, callerMember, callerRoot} {
		// The first 10, the second 4 and the second 0 are the size that the file has.
		for _, size := range []uint64{10, 4, 4, 0, 0, 10} {
			w.during(fmt.Sprintf("Create without excl by uid %d with size %d", c.UID, size), func() error {
				sa := vfs.SetAttr{Size: &size, MTime: clientTime(chosenMTime.Add(time.Hour))}
				_, a, err := e.fs.Create(e.ctx, c, dir, "file", sa, false)
				if err == nil && a.Size != size {
					t.Errorf("Create without excl by uid %d gave size %d, want %d", c.UID, a.Size, size)
				}
				return err
			})
		}
	}
}

// testNothingToChangeMovesNoTime: "Nor does a call change a time that returns nil
// and has nothing to change: a Write of no bytes, a SetAttr that sets no
// attribute, a Create without a size or a CreateExclusive that answers with a file
// that exists, and a Rename of a name onto itself. A call that fails changes no
// time either".
//
// A Create with a size has something to change, for a caller who may write the
// file. For any other, nothing moves: the call is refused, or a backend without
// createJudgesTheFile leaves the size out.
//
// Source: the vfs.FS doc comment, on times; ADR 0077 sections 1, 2 and 7.
func testNothingToChangeMovesNoTime(t *testing.T, b backend) {
	w := newTimeWatch(t, b)
	e := w.e
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o777)
	file := e.createWith(callerOwner, dir, "file", 0o644, []byte("0123456789"))
	sub := e.mkdir(callerOwner, dir, "sub", 0o755)
	exclusive, _ := e.createExclusive(callerOwner, dir, "exclusive", verfA)
	w.watch("the directory", dir, timeChange{})
	o := w.watch("the file", file, timeChange{})
	w.watch("the subdirectory", sub, timeChange{})
	// A SetAttr would clear its verifier.
	w.watch("the file with a verifier", exclusive, timeChange{}).asMade = true

	w.during("a Write of no bytes", func() error {
		_, _, err := e.fs.Write(e.ctx, callerOwner, file, 0, nil, vfs.Unstable)
		return err
	})
	w.during("a SetAttr that sets nothing", func() error {
		_, err := e.fs.SetAttr(e.ctx, callerOwner, file, vfs.SetAttr{})
		return err
	})
	w.during("CreateExclusive with the file's verifier", func() error {
		_, _, err := e.fs.CreateExclusive(e.ctx, callerOwner, dir, "exclusive", verfA)
		return err
	})
	w.during("a Rename of a file onto itself", func() error {
		return e.fs.Rename(e.ctx, callerOwner, dir, "file", dir, "file")
	})
	w.during("a Rename of a directory onto itself", func() error {
		return e.fs.Rename(e.ctx, callerOwner, dir, "sub", dir, "sub")
	})

	// Each of these callers may read the file.
	noSize := vfs.SetAttr{Mode: ptr(uint32(0o600)), MTime: serverTime()}
	for _, c := range []vfs.Caller{callerOwner, callerOther, callerRoot} {
		for _, sa := range []vfs.SetAttr{{}, noSize} {
			w.during(fmt.Sprintf("Create without excl and without a size of a file that exists, by uid %d", c.UID), func() error {
				_, _, err := e.fs.Create(e.ctx, c, dir, "file", sa, false)
				return err
			})
		}
	}

	truncating := vfs.SetAttr{Mode: ptr(uint32(0o600)), Size: ptr(uint64(0)), MTime: serverTime()}
	w.arm()
	_, _, err := e.fs.Create(e.ctx, callerOther, dir, "file", truncating, false)
	w.check(fmt.Sprintf("after Create with size 0 by a caller who may not write the file, which returned %v", err))
	for _, c := range []vfs.Caller{callerOwner, callerRoot} {
		o.want = timeChange{ctime: true, mtime: true}
		w.during(fmt.Sprintf("Create without excl and with size 0 of a file that exists, by uid %d", c.UID), func() error {
			_, _, err := e.fs.Create(e.ctx, c, dir, "file", truncating, false)
			return err
		})
	}
}

// testReadingMovesNoTime: "So GetAttr, Lookup, Access, Read, ReadDir, ReadLink,
// FSStat and Commit change no time, and reading an object leaves its atime as it
// was."
//
// Source: the vfs.FS doc comment, on times. Commit is in
// testCommitAndRestartMoveNoTime.
func testReadingMovesNoTime(t *testing.T, b backend) {
	w := newTimeWatch(t, b)
	e := w.e
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o755)
	data := []byte("0123456789")
	file := e.createWith(callerOwner, dir, "file", 0o644, data)
	link := e.symlink(callerOwner, dir, "link", "target")
	w.watch("the directory", dir, timeChange{})
	w.watch("the file", file, timeChange{})
	w.watch("the link", link, timeChange{})

	for _, h := range []vfs.Handle{dir, file, link} {
		w.during("GetAttr", func() error {
			_, err := e.fs.GetAttr(e.ctx, h)
			return err
		})
		w.during("Access", func() error {
			_, err := e.fs.Access(e.ctx, callerOwner, h, accessAll)
			return err
		})
	}
	for _, name := range []string{"file", "link"} {
		w.during("Lookup", func() error {
			_, _, err := e.fs.Lookup(e.ctx, callerOwner, dir, name)
			return err
		})
	}
	w.during("Read", func() error {
		_, err := readAll(e.ctx, e.fs, callerOwner, file, 0, len(data)+1)
		return err
	})
	for _, plus := range []bool{false, true} {
		w.during(fmt.Sprintf("ReadDir with plus %v", plus), func() error {
			_, err := e.tryReadDir(callerOwner, dir, 0, zeroVerf, largeMax, plus)
			return err
		})
	}
	w.during("ReadLink", func() error {
		_, err := e.fs.ReadLink(e.ctx, link)
		return err
	})
	w.during("FSStat", func() error {
		_, err := e.fs.FSStat(e.ctx, e.root())
		return err
	})
}

// timesDiff describes how the three times of got differ from those of want, and
// is empty if they do not.
func timesDiff(got, want vfs.Attr) string {
	var d []string
	for _, tm := range []struct {
		name      string
		got, want time.Time
	}{
		{"atime", got.ATime, want.ATime},
		{"mtime", got.MTime, want.MTime},
		{"ctime", got.CTime, want.CTime},
	} {
		if !tm.got.Equal(tm.want) {
			d = append(d, fmt.Sprintf("%s is %v, want %v", tm.name, tm.got, tm.want))
		}
	}
	return strings.Join(d, "; ")
}

// testCommitAndRestartMoveNoTime: "Commit change[s] no time", though it stores
// bytes that an Unstable Write left pending; and a Commit "has made durable every
// change", times included, so a crash after it gives back the times as they were.
//
// Source: the vfs.FS doc comment, on times; the Commit doc comment.
func testCommitAndRestartMoveNoTime(t *testing.T, b backend) {
	w := newTimeWatch(t, b)
	e := w.e
	file := e.create(callerOwner, e.root(), "file", 0o644)
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o755)
	link := e.symlink(callerOwner, e.root(), "link", "target")
	written := e.create(callerOwner, e.root(), "written", 0o644)
	w.watch("the file", file, timeChange{})
	w.watch("the directory", dir, timeChange{})
	w.watch("the link", link, timeChange{})
	w.watch("the file with the times of its Write", written, timeChange{}).asMade = true

	e.write(callerOwner, file, 0, []byte("pending"), vfs.Unstable)
	e.write(callerOwner, written, 0, []byte("pending"), vfs.Unstable)
	w.during("Commit", func() error { return e.fs.Commit(e.ctx, file, 0, 0) })

	names := []string{"file", "dir", "link", "written"}
	before := make(map[string]vfs.Attr)
	for _, name := range names {
		_, before[name] = e.lookup(e.root(), name)
	}
	e.commit()
	e.crash()
	e.openWritable()
	for _, name := range names {
		_, a, err := e.fs.Lookup(e.ctx, callerOwner, e.root(), name)
		if errors.Is(err, vfs.ErrNoEnt) {
			t.Errorf("after a Commit and a crash, %q is gone", name)
			continue
		}
		e.must("Lookup", err)
		if d := timesDiff(a, before[name]); d != "" {
			t.Errorf("after a Commit and a crash, %q: %s", name, d)
		}
	}
}
