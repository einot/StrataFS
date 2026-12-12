package nfs

// Tests for the MOUNT program keeping no client list and bounding the path it
// takes, written against
// docs/adr/0044-a-credential-past-rfc-5531s-bounds-is-refused-and-mount-keeps-no-table.md
// sections 2 and 3, with the test numbers of its section 5 (B4 and B5).

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"strata/internal/sunrpc"
	"strata/internal/xdr"
)

// RFC 1813 Appendix I procedure numbers.
const (
	msProcMnt     uint32 = 1
	msProcDump    uint32 = 2
	msProcUmnt    uint32 = 3
	msProcUmntAll uint32 = 4
)

// msExpectEmptyDump sends a DUMP and checks that its body is an empty list: one
// FALSE and nothing after it.
func msExpectEmptyDump(t *testing.T, c *rpcClient, when string) {
	t.Helper()
	r := c.call(ProgramMount, VersionMount, msProcDump, nil)
	if r.Bool() {
		t.Errorf("DUMP %s lists an entry, want an empty list: ADR 0044 section 2 keeps no table", when)
	}
	if err := r.Err(); err != nil {
		t.Errorf("DUMP %s: decoding the reply: %v", when, err)
	}
	if n := r.Remaining(); n != 0 {
		t.Errorf("DUMP %s has %d bytes after the first word, want 0", when, n)
	}
}

// TestMountDumpListsNoClient is B4: whatever a client has mounted or unmounted,
// DUMP answers an empty list, and UMNT and UMNTALL answer void.
func TestMountDumpListsNoClient(t *testing.T) {
	addr, _, _ := startServer(t)
	c := dial(t, addr)

	mountRoot(t, c)
	msExpectEmptyDump(t, c, "after MNT")

	r := c.call(ProgramMount, VersionMount, msProcUmnt, func(w *xdr.Writer) { w.String("/") })
	if n := r.Remaining(); n != 0 {
		t.Errorf("the UMNT reply has a body of %d bytes, want none", n)
	}
	msExpectEmptyDump(t, c, "after UMNT")

	r = c.call(ProgramMount, VersionMount, msProcUmntAll, nil)
	if n := r.Remaining(); n != 0 {
		t.Errorf("the UMNTALL reply has a body of %d bytes, want none", n)
	}
	msExpectEmptyDump(t, c, "after UMNTALL")
}

// msCallPath calls proc with path as its only argument, on a MountServer that
// exports "/" and has no filesystem. It returns the result, the log and the
// error.
func msCallPath(proc uint32, path string) (res []byte, logged string, err error) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	args := xdr.NewWriter()
	args.String(path)
	w := xdr.NewWriter()
	cred := sunrpc.Cred{UID: 501, GID: 20, Machine: "test-client"}
	err = NewMountServer(nil, "/", log).Call(context.Background(), proc, cred, xdr.NewReader(args.Bytes()), w)
	return w.Bytes(), buf.String(), err
}

// TestMountPathIsBounded is B5: a path of MNTPATHLEN, 1024 bytes, is answered
// and logged whole, and one byte more is GARBAGE_ARGS and leaves no record.
func TestMountPathIsBounded(t *testing.T) {
	procs := []struct {
		name   string
		proc   uint32
		result []byte   // for a path at the bound
		texts  []string // in the log line for a path at the bound
		attr   string   // the log attribute that holds the path
		fields []string // whole space-separated fields of that line
	}{
		{"MNT", msProcMnt, []byte{0, 0, 0, 2}, []string{"level=WARN", `msg="mount refused for unknown export"`}, "requested=", nil},
		{"UMNT", msProcUmnt, nil, nil, "path=", []string{"msg=unmounted", "client=test-client"}},
	}
	atBound := "/" + strings.Repeat("a", 1023)
	pastBound := "/" + strings.Repeat("a", 1024)

	for _, tc := range procs {
		t.Run(tc.name+" of 1024 bytes", func(t *testing.T) {
			res, logged, err := msCallPath(tc.proc, atBound)
			if err != nil {
				t.Errorf("error = %v, want nil: the bound is inclusive (ADR 0044 section 3)", err)
			}
			if !bytes.Equal(res, tc.result) {
				t.Errorf("result = %x, want %x", res, tc.result)
			}
			if strings.Count(logged, "\n") != 1 || !strings.HasSuffix(logged, "\n") {
				t.Fatalf("log = %q, want exactly one line", logged)
			}
			for _, want := range tc.texts {
				if !strings.Contains(logged, want) {
					t.Errorf("the log line does not hold %s: %q", want, logged)
				}
			}
			fields := strings.Fields(logged)
			for _, want := range append([]string{tc.attr + atBound}, tc.fields...) {
				if !slices.Contains(fields, want) {
					t.Errorf("the log line has no field %s: %q", want, logged)
				}
			}
		})

		t.Run(tc.name+" of 1025 bytes", func(t *testing.T) {
			res, logged, err := msCallPath(tc.proc, pastBound)
			if !errors.Is(err, sunrpc.ErrGarbageArgs) {
				t.Errorf("error = %v, want sunrpc.ErrGarbageArgs (ADR 0044 section 3)", err)
			}
			if len(res) != 0 {
				t.Errorf("result = %x, want nothing written", res)
			}
			if logged != "" {
				t.Errorf("log = %q, want nothing: ADR 0044 section 3 does not log a path past the bound", logged)
			}
		})
	}
}

// TestMountedIsLogged is B6: with no table, the log is the only record of who
// mounted, so a MNT and a UMNT that succeed leave one line each (ADR 0044
// section 2).
func TestMountedIsLogged(t *testing.T) {
	// Only the filesystem is used, for the root's handle. The MountServer under
	// test is this goroutine's own, so its log needs no lock.
	_, _, fs := startServer(t)
	var buf bytes.Buffer
	s := NewMountServer(fs, "/", slog.New(slog.NewTextHandler(&buf, nil)))
	cred := sunrpc.Cred{UID: 501, GID: 20, Machine: "test-client"}

	call := func(name string, proc uint32, wantFields ...string) []byte {
		t.Helper()
		buf.Reset()
		args := xdr.NewWriter()
		args.String("/")
		w := xdr.NewWriter()
		if err := s.Call(context.Background(), proc, cred, xdr.NewReader(args.Bytes()), w); err != nil {
			t.Fatalf("%s: error = %v, want nil", name, err)
		}
		logged := buf.String()
		if strings.Count(logged, "\n") != 1 || !strings.HasSuffix(logged, "\n") {
			t.Fatalf("%s: log = %q, want exactly one line", name, logged)
		}
		fields := strings.Fields(logged)
		for _, want := range wantFields {
			if !slices.Contains(fields, want) {
				t.Errorf("%s: the log line has no field %s: %q", name, want, logged)
			}
		}
		return w.Bytes()
	}

	r := xdr.NewReader(call("MNT", msProcMnt, "level=INFO", "msg=mounted", "path=/", "client=test-client", "uid=501"))
	if stat := r.Uint32(); stat != 0 || r.Err() != nil {
		t.Errorf("MNT status = %d (decoding error %v), want 0 (MNT3_OK)", stat, r.Err())
	}
	call("UMNT", msProcUmnt, "msg=unmounted", "path=/", "client=test-client")
}
