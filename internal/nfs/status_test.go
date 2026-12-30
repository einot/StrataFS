package nfs

// Clean-room test for statusOf, which turns an error of the filesystem into the
// nfsstat3 of a reply, written without reading the implementation. An error of
// internal/vfs is a Status, which statusOf also finds when other errors wrap
// it. An error with no Status in its chain is NFS3ERR_IO (ADR 0003 §5).

import (
	"errors"
	"fmt"
	"testing"

	"strata/internal/vfs"
)

// TestStatusOf gives statusOf no error, a bare Status, a wrapped one and an
// error that has none.
func TestStatusOf(t *testing.T) {
	wrapped := fmt.Errorf("a cause: %w", vfs.ErrROFS)
	for _, tc := range []struct {
		name string
		err  error
		want vfs.Status
		why  string
	}{
		{"nil", nil, vfs.OK, "a client would see a call fail that succeeded"},
		{"ErrROFS", vfs.ErrROFS, vfs.ErrROFS,
			"a client would not see that the filesystem takes no changes"},
		{"ErrJukebox", vfs.ErrJukebox, vfs.ErrJukebox,
			"a client would give the program an error, and not send the call again later"},
		{"wrapped once", wrapped, vfs.ErrROFS,
			"a client would not see that the filesystem takes no changes, only because the error has a cause added"},
		{"wrapped twice", fmt.Errorf("another cause: %w", wrapped), vfs.ErrROFS,
			"a client would not see that the filesystem takes no changes, only because the error has two causes added"},
		{"no status", errors.New("no status"), vfs.ErrIO,
			"a client would not see an I/O error for a failure that has no status of its own"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := statusOf(tc.err); got != tc.want {
				t.Errorf("statusOf(%v) = %d, want %d: %s", tc.err, uint32(got), uint32(tc.want), tc.why)
			}
		})
	}
}
