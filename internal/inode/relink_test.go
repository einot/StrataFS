package inode_test

// Test 9 of ADR 0065 §15: Relink, which makes every change of a link count (§8).

import (
	"errors"
	"math"
	"testing"

	"strata/internal/inode"
	"strata/internal/vfs"
)

// Records with n links: a file, a symlink and a directory.
func fileOf(n uint32) inode.Record { return linksOf(vectorR2(), n) }
func linkOf(n uint32) inode.Record { return linksOf(vectorR4(), n) }

// dirOf returns a pointer, since the same pointer twice means one directory.
func dirOf(n uint32) *inode.Record {
	r := linksOf(vectorR1(), n)
	return &r
}

func linksOf(v vector, n uint32) inode.Record {
	v.record.NLink = n
	return v.record
}

// links is a count after a call for each of the three records. The count of a
// record that is nil is not looked at.
type links struct{ r, from, to uint32 }

// checkRelink calls Relink on copies, where from and to stay one record if they
// are one, and compares all three with the originals and the counts of want.
func checkRelink(t *testing.T, what string, r inode.Record, from, to *inode.Record, want links) (gone bool, err error) {
	t.Helper()
	wantR, gotR := r, r
	wantR.NLink = want.r
	var wantFrom, wantTo inode.Record
	var gotFrom, gotTo *inode.Record
	if from != nil {
		c := *from
		gotFrom, wantFrom = &c, *from
		wantFrom.NLink = want.from
	}
	if to != nil {
		c := *to
		gotTo, wantTo = &c, *to
		wantTo.NLink = want.to
		if from == to {
			gotTo = gotFrom
		}
	}
	gone, err = inode.Relink(&gotR, gotFrom, gotTo)
	if gotR != wantR {
		t.Errorf("%s: after Relink, with error %v, r is\n%+v, want\n%+v (ADR 0065 §8)", what, err, gotR, wantR)
	}
	if gotFrom != nil && *gotFrom != wantFrom {
		t.Errorf("%s: after Relink, with error %v, from is\n%+v, want\n%+v (ADR 0065 §8)", what, err, *gotFrom, wantFrom)
	}
	if gotTo != nil && *gotTo != wantTo {
		t.Errorf("%s: after Relink, with error %v, to is\n%+v, want\n%+v (ADR 0065 §8)", what, err, *gotTo, wantTo)
	}
	return gone, err
}

// TestRelink covers each cell of the table of ADR 0065 §8, the lower limit of a
// directory, and the counts just below the upper limit.
func TestRelink(t *testing.T) {
	const most = math.MaxUint32
	same, full, low := dirOf(5), dirOf(most), dirOf(2)
	for _, tc := range []struct {
		what     string
		r        inode.Record
		from, to *inode.Record
		want     links
		gone     bool
	}{
		{"a new file", fileOf(0), nil, dirOf(5), links{1, 0, 5}, false},
		{"a new symlink", linkOf(0), nil, dirOf(5), links{1, 0, 5}, false},
		{"a second name of a file", fileOf(1), nil, dirOf(5), links{2, 0, 5}, false},
		{"the last name that a file can get", fileOf(most - 1), nil, dirOf(5), links{most, 0, 5}, false},
		{"a new file in a full directory", fileOf(0), nil, dirOf(most), links{1, 0, most}, false},
		{"a new directory", *dirOf(0), nil, dirOf(5), links{2, 0, 6}, false},
		{"a new directory in an empty one", *dirOf(0), nil, dirOf(2), links{2, 0, 3}, false},
		{"the last directory that fits", *dirOf(0), nil, dirOf(most - 1), links{2, 0, most}, false},

		{"the removal of a file", fileOf(1), dirOf(5), nil, links{0, 5, 0}, true},
		{"the removal of a symlink", linkOf(1), dirOf(5), nil, links{0, 5, 0}, true},
		{"the removal of one of two names", fileOf(2), dirOf(5), nil, links{1, 5, 0}, false},
		{"the removal of one of 2^32 - 1 names", fileOf(most), dirOf(5), nil, links{most - 1, 5, 0}, false},
		{"the removal of a directory", *dirOf(2), dirOf(5), nil, links{0, 4, 0}, true},
		{"the removal of the last directory", *dirOf(2), dirOf(3), nil, links{0, 2, 0}, true},
		{"the removal of a directory with a count of 7", *dirOf(7), dirOf(5), nil, links{0, 4, 0}, true},
		{"the removal of a directory from one with 2 links", *dirOf(2), dirOf(2), nil, links{0, 2, 0}, true},
		{"the removal of a directory from a full one", *dirOf(2), dirOf(most), nil, links{0, most - 1, 0}, true},

		{"a file that moves", fileOf(1), dirOf(5), dirOf(9), links{1, 5, 9}, false},
		{"a symlink that moves", linkOf(1), dirOf(5), dirOf(9), links{1, 5, 9}, false},
		{"a file with all its links that moves to a full directory", fileOf(most), dirOf(5), dirOf(most), links{most, 5, most}, false},
		{"a directory that moves", *dirOf(4), dirOf(5), dirOf(9), links{4, 4, 10}, false},
		{"a directory that moves between equal ones", *dirOf(2), dirOf(5), dirOf(5), links{2, 4, 6}, false},
		{"a directory that moves from one with 2 links", *dirOf(2), dirOf(2), dirOf(9), links{2, 2, 10}, false},
		{"a directory that moves, and fills the other", *dirOf(2), dirOf(5), dirOf(most - 1), links{2, 4, most}, false},

		{"a file that moves inside a directory", fileOf(1), same, same, links{1, 5, 5}, false},
		{"a symlink that moves inside a directory", linkOf(1), same, same, links{1, 5, 5}, false},
		{"a directory that moves inside a directory", *dirOf(3), same, same, links{3, 5, 5}, false},
		{"a directory that moves inside a full one", *dirOf(3), full, full, links{3, most, most}, false},
		{"a directory that moves inside one with 2 links", *dirOf(3), low, low, links{3, 2, 2}, false},
	} {
		t.Run(tc.what, func(t *testing.T) {
			gone, err := checkRelink(t, tc.what, tc.r, tc.from, tc.to, tc.want)
			if gone != tc.gone || err != nil {
				t.Errorf("%s: Relink = %v, %v, want %v, nil (ADR 0065 §8)", tc.what, gone, err, tc.gone)
			}
		})
	}
}

// TestRelinkRefuses covers test 9 of ADR 0065 §15: the upper limit and each
// invalid argument of §12. No record has changed.
func TestRelinkRefuses(t *testing.T) {
	const most = math.MaxUint32
	notDir := func(r inode.Record) *inode.Record { return &r }
	aFile, aLink := notDir(fileOf(1)), notDir(linkOf(1))
	same := dirOf(5)
	device := func(n uint32) inode.Record {
		r := fileOf(n)
		r.Type = vfs.TypeBlk
		return r
	}
	for _, tc := range []struct {
		what     string
		r        inode.Record
		from, to *inode.Record
		want     error
	}{
		{"a new name of a file with 2^32 - 1 links", fileOf(most), nil, dirOf(5), inode.ErrTooMany},
		{"a new name of a symlink with 2^32 - 1 links", linkOf(most), nil, dirOf(5), inode.ErrTooMany},
		{"a new directory in a full one", *dirOf(0), nil, dirOf(most), inode.ErrTooMany},
		{"a directory that moves to a full one", *dirOf(2), dirOf(5), dirOf(most), inode.ErrTooMany},

		{"a file, with nil and nil", fileOf(1), nil, nil, inode.ErrInvalid},
		{"a directory, with nil and nil", *dirOf(2), nil, nil, inode.ErrInvalid},
		{"a new file in a file", fileOf(0), nil, aFile, inode.ErrInvalid},
		{"a new file in a symlink", fileOf(0), nil, aLink, inode.ErrInvalid},
		{"a new directory in a file", *dirOf(0), nil, aFile, inode.ErrInvalid},
		{"the removal of a file from a file", fileOf(1), aFile, nil, inode.ErrInvalid},
		{"the removal of a directory from a symlink", *dirOf(2), aLink, nil, inode.ErrInvalid},
		{"a file that moves from a file", fileOf(1), aFile, dirOf(5), inode.ErrInvalid},
		{"a file that moves to a file", fileOf(1), dirOf(5), aFile, inode.ErrInvalid},
		{"a directory that moves from a symlink", *dirOf(2), aLink, dirOf(5), inode.ErrInvalid},
		{"a directory that moves to a symlink", *dirOf(2), dirOf(5), aLink, inode.ErrInvalid},
		{"a file that moves inside a file", fileOf(1), aFile, aFile, inode.ErrInvalid},
		{"a directory that moves inside a file", *dirOf(2), aFile, aFile, inode.ErrInvalid},
		{"the removal of a file with 0 links", fileOf(0), dirOf(5), nil, inode.ErrInvalid},
		{"the removal of a symlink with 0 links", linkOf(0), dirOf(5), nil, inode.ErrInvalid},
		{"the removal of a directory with 0 links", *dirOf(0), dirOf(5), nil, inode.ErrInvalid},
		{"a new name of a directory with 1 link", *dirOf(1), nil, dirOf(5), inode.ErrInvalid},
		{"a new name of a directory with 2 links", *dirOf(2), nil, dirOf(5), inode.ErrInvalid},
		{"a new name of a directory with 2^32 - 1 links", *dirOf(most), nil, dirOf(5), inode.ErrInvalid},
		{"a new block device", device(0), nil, dirOf(5), inode.ErrInvalid},
		{"the removal of a block device", device(1), dirOf(5), nil, inode.ErrInvalid},
		{"a file with 0 links that moves", fileOf(0), dirOf(5), dirOf(9), inode.ErrInvalid},
		{"a directory with 0 links that moves", *dirOf(0), dirOf(5), dirOf(9), inode.ErrInvalid},
		{"a file with 0 links that moves inside a directory", fileOf(0), same, same, inode.ErrInvalid},
		{"a directory with 0 links that moves inside a directory", *dirOf(0), same, same, inode.ErrInvalid},
	} {
		t.Run(tc.what, func(t *testing.T) {
			before := links{r: tc.r.NLink}
			if tc.from != nil {
				before.from = tc.from.NLink
			}
			if tc.to != nil {
				before.to = tc.to.NLink
			}
			_, err := checkRelink(t, tc.what, tc.r, tc.from, tc.to, before)
			other := inode.ErrInvalid
			if tc.want == inode.ErrInvalid {
				other = inode.ErrTooMany
			}
			if !errors.Is(err, tc.want) || errors.Is(err, other) {
				t.Errorf("%s: Relink = %v, want %v, and not %v (ADR 0065 §8, §12)", tc.what, err, tc.want, other)
			}
		})
	}
}

// TestRelinkRefusesPointers covers test 9 of ADR 0065 §15 for a nil r, and for an
// r that is its own parent. It calls Relink with the pointers of the row, since
// checkRelink gives it copies. No record has changed.
func TestRelinkRefusesPointers(t *testing.T) {
	fresh, inUse, moving := dirOf(0), dirOf(5), dirOf(5)
	for _, tc := range []struct {
		what        string
		r, from, to *inode.Record
	}{
		{"a nil r with a new name", nil, nil, dirOf(5)},
		{"a nil r that is removed", nil, dirOf(5), nil},
		{"a nil r that moves", nil, dirOf(5), dirOf(9)},
		{"a new directory in itself", fresh, nil, fresh},
		{"the removal of a directory from itself", inUse, inUse, nil},
		{"a directory that moves out of itself", moving, moving, dirOf(9)},
	} {
		t.Run(tc.what, func(t *testing.T) {
			records := []struct {
				name string
				p    *inode.Record
			}{{"r", tc.r}, {"from", tc.from}, {"to", tc.to}}
			var before [3]inode.Record
			for i, rec := range records {
				if rec.p != nil {
					before[i] = *rec.p
				}
			}

			err := func() (err error) {
				defer func() {
					if p := recover(); p != nil {
						t.Errorf("%s: Relink panics with %v, want ErrInvalid (ADR 0065 §12)", tc.what, p)
					}
				}()
				_, err = inode.Relink(tc.r, tc.from, tc.to)
				return err
			}()

			if !errors.Is(err, inode.ErrInvalid) || errors.Is(err, inode.ErrTooMany) {
				t.Errorf("%s: Relink = %v, want ErrInvalid, and not ErrTooMany (ADR 0065 §12)", tc.what, err)
			}
			for i, rec := range records {
				if rec.p == nil {
					continue
				}
				if rec.p.NLink != before[i].NLink {
					t.Errorf("%s: after Relink, with error %v, %s has %d links, want %d (ADR 0065 §12)", tc.what, err, rec.name,
						rec.p.NLink, before[i].NLink)
				}
				if *rec.p != before[i] {
					t.Errorf("%s: after Relink, with error %v, %s is\n%+v, want\n%+v (ADR 0065 §12)", tc.what, err, rec.name, *rec.p,
						before[i])
				}
			}
		})
	}
}

// TestRelinkMakesSoundRecords covers ADR 0065 §8 with §2: Allocate takes the
// counts that Relink gives to a new file and to a new directory.
func TestRelinkMakesSoundRecords(t *testing.T) {
	c := newCodec(t)
	for _, tc := range []struct {
		r inode.Record
		n inode.Number
	}{
		{fileOf(0), 700},
		{linkOf(0), 3},
		{*dirOf(0), 5},
	} {
		if _, err := inode.Relink(&tc.r, nil, dirOf(2)); err != nil {
			t.Errorf("Relink of a new object of type %d = %v, want nil (ADR 0065 §8)", tc.r.Type, err)
			continue
		}
		var free inode.Raw
		if _, err := c.Allocate(tc.n, &free, tc.r); err != nil {
			t.Errorf("Allocate of a new object of type %d after Relink = %v, want nil (ADR 0065 §8)", tc.r.Type, err)
		}
		if want := uint32(1); tc.r.Type != vfs.TypeDir && tc.r.NLink != want {
			t.Errorf("a new object of type %d has %d links, want %d (ADR 0065 §8)", tc.r.Type, tc.r.NLink, want)
		}
	}
}
