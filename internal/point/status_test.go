package point

// Tests of StatusOf and Fault, part P7b of ADR 0069.
//
// Spec: ADR 0069 (the statuses and the faults) and the table of errors of ADR 0068 §13. They need no filesystem.

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"strata/internal/block"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// testStatusFault is a fault of strata: the name of a package, and the error of that package.
type testStatusFault struct {
	in  string
	err error
}

// testStatusRow is an error, its status, and the fault of strata in it, or nil.
type testStatusRow struct {
	name  string
	err   error
	want  vfs.Status
	fault *testStatusFault
}

func testStatusRows() []testStatusRow {
	r := testRefOf(seal.KindData, []byte("a block"))
	secret := errors.New("the cause of the sealer")
	inChange, inDir := &testStatusFault{"change", change.ErrInvalid}, &testStatusFault{"dir", dir.ErrInvalid}
	inInode, inTree := &testStatusFault{"inode", inode.ErrInvalid}, &testStatusFault{"tree", tree.ErrInvalid}
	inBlock, inPoint := &testStatusFault{"block", block.ErrInvalid}, &testStatusFault{"point", ErrInvalid}
	inFetch := &testStatusFault{"block", block.ErrFault}
	return []testStatusRow{
		{"change.ErrInvalid", change.ErrInvalid, vfs.ErrIO, inChange},
		{"dir.ErrInvalid", dir.ErrInvalid, vfs.ErrIO, inDir},
		{"inode.ErrInvalid", inode.ErrInvalid, vfs.ErrIO, inInode},
		{"tree.ErrInvalid", tree.ErrInvalid, vfs.ErrIO, inTree},
		{"block.ErrInvalid", block.ErrInvalid, vfs.ErrIO, inBlock},
		{"point.ErrInvalid", ErrInvalid, vfs.ErrIO, inPoint},
		{"change.ErrInvalid in a *block.Error", testFetchError(r, change.ErrInvalid), vfs.ErrIO, inChange},
		{"dir.ErrInvalid in a *block.Error", testFetchError(r, dir.ErrInvalid), vfs.ErrIO, inDir},
		{"inode.ErrInvalid in a *block.Error", testFetchError(r, inode.ErrInvalid), vfs.ErrIO, inInode},
		{"tree.ErrInvalid in a *block.Error", testFetchError(r, tree.ErrInvalid), vfs.ErrIO, inTree},
		{"block.ErrInvalid in a *block.Error", testFetchError(r, block.ErrInvalid), vfs.ErrIO, inBlock},
		{"point.ErrInvalid in a *block.Error", testFetchError(r, ErrInvalid), vfs.ErrIO, inPoint},
		{"block.ErrFault", testFetchError(r, block.ErrFault), vfs.ErrIO, inFetch},
		{"block.ErrFault beside a cause", testFetchError(r, fmt.Errorf("%w: %w", block.ErrFault, secret)), vfs.ErrIO, inFetch},
		{"block.ErrFault after a cause", testFetchError(r, fmt.Errorf("%w: %w", secret, block.ErrFault)), vfs.ErrIO, inFetch},

		{"inode.ErrFull", inode.ErrFull, vfs.ErrNoSpc, nil},
		{"dir.ErrFull", dir.ErrFull, vfs.ErrNoSpc, nil},
		{"dir.ErrTooDeep", dir.ErrTooDeep, vfs.ErrNoSpc, nil},
		{"inode.ErrTooMany", inode.ErrTooMany, vfs.ErrMLink, nil},
		{"tree.ErrTooLarge", tree.ErrTooLarge, vfs.ErrFBig, nil},

		{"block.ErrMissing", testFetchError(r, block.ErrMissing), vfs.ErrIO, nil},
		{"block.ErrDamaged", testFetchError(r, block.ErrDamaged), vfs.ErrIO, nil},
		{"seal.ErrNewer", testFetchError(r, seal.ErrNewer), vfs.ErrIO, nil},
		{"seal.ErrNewer without a *block.Error", seal.ErrNewer, vfs.ErrIO, nil},
		{"tree.ErrMalformed", tree.ErrMalformed, vfs.ErrIO, nil},
		{"dir.ErrMalformed", dir.ErrMalformed, vfs.ErrIO, nil},
		{"tree.ErrLayout", tree.ErrLayout, vfs.ErrIO, nil},
		{"an *inode.RecordError", &inode.RecordError{Number: 7, Rule: inode.RuleType}, vfs.ErrIO, nil},
		{"an *inode.VersionError", &inode.VersionError{Number: 7, Version: 3}, vfs.ErrIO, nil},
		{"inode.ErrNoGrowth", inode.ErrNoGrowth, vfs.ErrIO, nil},

		{"a store failure", testFetchError(r, errors.New("503 from the store")), vfs.ErrJukebox, nil},
		{"block.ErrClosed", testFetchError(r, block.ErrClosed), vfs.ErrJukebox, nil},
		{"a time-out of the store", testFetchError(r, context.DeadlineExceeded), vfs.ErrJukebox, nil},
		{"an error of no package", testErrOwn, vfs.ErrIO, nil},

		{"a status", vfs.ErrNoEnt, vfs.ErrNoEnt, nil},
		{"a status beside change.ErrInvalid", fmt.Errorf("%w: %w", vfs.ErrAcces, change.ErrInvalid), vfs.ErrAcces, nil},
		{"a status after change.ErrInvalid", fmt.Errorf("%w: %w", change.ErrInvalid, vfs.ErrAcces), vfs.ErrAcces, nil},
		{"a status beside block.ErrFault", fmt.Errorf("%w: %w", vfs.ErrStale, testFetchError(r, block.ErrFault)), vfs.ErrStale, nil},
	}
}

// TestStatusOf covers the table of statuses of ADR 0069, with each error alone and in a text.
func TestStatusOf(t *testing.T) {
	if got := StatusOf(nil); got != vfs.OK {
		t.Errorf("StatusOf(nil) = %v, want vfs.OK (ADR 0069)", got)
	}
	for _, tc := range testStatusRows() {
		for _, err := range []error{tc.err, fmt.Errorf("in this step: %w", tc.err)} {
			if got := StatusOf(err); got != tc.want {
				t.Errorf("%s: StatusOf(%q) = %v, want %v (ADR 0069)", tc.name, err, got, tc.want)
			}
		}
	}
}

// TestFault covers ADR 0069: Fault gives the package of a fault of strata and the text of its error, and nothing
// of what stands around it. For every other error it is empty.
func TestFault(t *testing.T) {
	if got := Fault(nil); got != "" {
		t.Errorf("Fault(nil) = %q, want nothing (ADR 0069)", got)
	}
	for _, tc := range testStatusRows() {
		for _, err := range []error{tc.err, fmt.Errorf("the name secret.txt: %w", tc.err)} {
			want := ""
			if tc.fault != nil {
				want = tc.fault.in + ": " + tc.fault.err.Error()
			}
			if got := Fault(err); got != want {
				t.Errorf("%s: Fault(%q) = %q, want just %q (ADR 0069)", tc.name, err, got, want)
			}
		}
	}
}
