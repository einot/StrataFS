package nfs

// Clean-room wire test for #172, "SYMLINK accepts a target of any length an
// RPC record carries", written without reading the implementation, from ADR
// 0052 (docs/adr/0052-a-symbolic-links-target-is-at-most-4096-bytes.md)
// section 1 (the limit), section 3 (no check of the NFS handler's own),
// section 5 (what a client sees) and section 7 (T8).
//
// Covered: T8, TestNFSSymlinkTargetOverTheLimitIsNFS3ERRNAMETOOLONG.
//
// It drives the server over a real TCP socket, and reuses startServer, dial
// and mountRoot (integration_test.go), cgDial and cgMake (create_group_test.go)
// and nmfsLookup (max_file_size_test.go). This file's own names are prefixed
// stl172.

import (
	"strings"
	"testing"
)

// The nfsstat3 values this test expects (RFC 1813 section 2.6), spelled out
// here so that it pins what is on the wire.
const (
	stl172OK          uint32 = 0
	stl172NoEnt       uint32 = 2
	stl172NameTooLong uint32 = 63
)

// TestNFSSymlinkTargetOverTheLimitIsNFS3ERRNAMETOOLONG is T8 of ADR 0052
// section 7, and pins section 5's table as a client sees it: a SYMLINK whose
// target has 4097 bytes answers NFS3ERR_NAMETOOLONG and makes nothing, so a
// later LOOKUP of its name answers NFS3ERR_NOENT; one whose target has 4096
// bytes answers NFS3_OK, and its name is then found.
//
// Without the fix the 4097-byte case fails. The 4096-byte case pins behaviour
// that must not change, and passes there.
func TestNFSSymlinkTargetOverTheLimitIsNFS3ERRNAMETOOLONG(t *testing.T) {
	addr, _, _ := startServer(t)
	c := dial(t, addr)
	root := mountRoot(t, c)
	cg := cgDial(t, addr, 501, 20, []uint32{20}, "the owner")

	want := func(what string, got, status uint32) {
		t.Helper()
		if got != status {
			t.Errorf("%s answered status %d, want %d", what, got, status)
		}
	}

	tooLong := strings.Repeat("a", 4097)
	what := "SYMLINK with a target of 4097 bytes"
	want(what, cgMake(t, cg, procSymlink, 0, root, "long", tooLong, 0o777, 20, what).status, stl172NameTooLong)
	st, _ := nmfsLookup(t, c, root, "long")
	want("LOOKUP of the link whose target of 4097 bytes was refused", st, stl172NoEnt)

	most := strings.Repeat("a", 4096)
	what = "SYMLINK with a target of 4096 bytes"
	want(what, cgMake(t, cg, procSymlink, 0, root, "max", most, 0o777, 20, what).status, stl172OK)
	st, _ = nmfsLookup(t, c, root, "max")
	want("LOOKUP of the link whose target has 4096 bytes", st, stl172OK)
}
