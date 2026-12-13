package nfs

// Clean-room wire test for #215, where a restart changed a name that is not
// valid UTF-8, written without reading the implementation, from ADR 0047
// (docs/adr/0047-a-name-that-is-not-valid-utf-8-is-refused.md) section 1 (what
// is refused, and the table of answers) and section 2 (why NFS3ERR_INVAL).
//
// Covered: TestNFSNonUTF8NameIsNFS3ERRINVAL.
//
// It drives the server over a real TCP socket, and reuses startServer, dial,
// mountRoot and nfsCreate (integration_test.go), cgDial and cgMake
// (create_group_test.go), ev7CreateExcl (exclusive_create_test.go), stkRename
// and stkUnlink (sticky_test.go) and nmfsLookup (max_file_size_test.go). This
// file's own names are prefixed un215.

import "testing"

// The nfsstat3 values this test expects (RFC 1813 section 2.6), spelled out
// here so that it pins what is on the wire.
const (
	un215OK    uint32 = 0
	un215NoEnt uint32 = 2
	un215Inval uint32 = 22
)

// TestNFSNonUTF8NameIsNFS3ERRINVAL pins ADR 0047 section 1's table as a client
// sees it: each call that would store a name or a target that is not valid
// UTF-8 answers NFS3ERR_INVAL, and each that only looks for such a name answers
// NFS3ERR_NOENT. The LOOKUP comes after the refused calls, so it also shows
// that none of them made the name.
//
// It fails without the fix.
func TestNFSNonUTF8NameIsNFS3ERRINVAL(t *testing.T) {
	const bad = "r\xe9sum\xe9.txt"

	addr, _, _ := startServer(t)
	c := dial(t, addr)
	root := mountRoot(t, c)
	cg := cgDial(t, addr, 501, 20, []uint32{20}, "the owner")
	nfsCreate(t, c, root, "file.txt")

	want := func(what string, got, status uint32) {
		t.Helper()
		if got != status {
			t.Errorf("%s answered status %d, want %d", what, got, status)
		}
	}

	what := "CREATE UNCHECKED of a name that is not valid UTF-8"
	want(what, cgMake(t, cg, procCreate, createUnchecked, root, bad, "", 0o644, 20, what).status, un215Inval)
	what = "CREATE GUARDED of a name that is not valid UTF-8"
	want(what, cgMake(t, cg, procCreate, createGuarded, root, bad, "", 0o644, 20, what).status, un215Inval)
	what = "CREATE EXCLUSIVE of a name that is not valid UTF-8"
	want(what, ev7CreateExcl(t, c, root, bad, [8]byte{1, 2, 3, 4, 5, 6, 7, 8}).status, un215Inval)
	what = "MKDIR of a name that is not valid UTF-8"
	want(what, cgMake(t, cg, procMkdir, 0, root, bad, "", 0o755, 20, what).status, un215Inval)
	what = "SYMLINK of a name that is not valid UTF-8"
	want(what, cgMake(t, cg, procSymlink, 0, root, bad, "file.txt", 0o777, 20, what).status, un215Inval)
	what = "SYMLINK to a target that is not valid UTF-8"
	want(what, cgMake(t, cg, procSymlink, 0, root, "link", "t\xe9", 0o777, 20, what).status, un215Inval)
	what = "RENAME of a file to a name that is not valid UTF-8"
	want(what, stkRename(t, c, root, "file.txt", root, bad, what), un215Inval)

	st, _ := nmfsLookup(t, c, root, bad)
	want("LOOKUP of the name that is not valid UTF-8, after the refused calls", st, un215NoEnt)
	st, _ = nmfsLookup(t, c, root, "link")
	want("LOOKUP of the link whose target was refused", st, un215NoEnt)
	st, _ = nmfsLookup(t, c, root, "file.txt")
	want("LOOKUP of the file whose rename was refused", st, un215OK)

	what = "REMOVE of a name that is not valid UTF-8"
	want(what, stkUnlink(t, c, procRemove, root, bad, what), un215NoEnt)
	what = "RMDIR of a name that is not valid UTF-8"
	want(what, stkUnlink(t, c, procRmdir, root, bad, what), un215NoEnt)
	what = "RENAME from a name that is not valid UTF-8 to a valid one"
	want(what, stkRename(t, c, root, bad, root, "valid.txt", what), un215NoEnt)
}
