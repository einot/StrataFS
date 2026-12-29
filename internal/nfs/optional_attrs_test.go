package nfs

// The attributes that a reply carries beside its own answer, ADR 0069 test 16. While the store is away, they must
// not hold up a reply that is ready: the server waits 1 s for them, and then leaves them out. A GETATTR asks for
// nothing else, so it has no such limit.
//
// These tests use the real clock.

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"strata/internal/sunrpc"
	"strata/internal/vfs"
	"strata/internal/xdr"
)

// optionalAttrsProcAccess is NFSv3 ACCESS (RFC 1813 §3.3.4).
const optionalAttrsProcAccess uint32 = 4

// optionalAttrsFS is a filesystem of which only these methods may be called.
type optionalAttrsFS struct {
	vfs.FS
	getAttr func(ctx context.Context) (vfs.Attr, error)
}

func (f *optionalAttrsFS) Root() vfs.Handle    { return vfs.Handle("root") }
func (f *optionalAttrsFS) MaxFileSize() uint64 { return 1 << 40 }

func (f *optionalAttrsFS) GetAttr(ctx context.Context, _ vfs.Handle) (vfs.Attr, error) {
	return f.getAttr(ctx)
}

func (f *optionalAttrsFS) Access(_ context.Context, _ vfs.Caller, _ vfs.Handle, want uint32) (uint32, error) {
	return want, nil
}

func (f *optionalAttrsFS) Remove(context.Context, vfs.Caller, vfs.Handle, string) error { return nil }

func (f *optionalAttrsFS) Rename(context.Context, vfs.Caller, vfs.Handle, string, vfs.Handle, string) error {
	return nil
}

// optionalAttrsServe serves fs on a loopback port until the end of the test.
func optionalAttrsServe(t *testing.T, fs vfs.FS) string {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	rpc := sunrpc.NewServer(log)
	rpc.Register(ProgramNFS, VersionNFS, NewServer(fs, [8]byte{1}, log))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); ln.Close() })
	go rpc.Serve(ctx, ln)
	return ln.Addr().String()
}

// TestOptionalAttrs_EndAfterOneSecond covers ADR 0069 test 16: each GetAttr beside another answer ends after 1 s,
// and the reply then comes without those attributes.
func TestOptionalAttrs_EndAfterOneSecond(t *testing.T) {
	t.Parallel()
	addr := optionalAttrsServe(t, &optionalAttrsFS{getAttr: func(ctx context.Context) (vfs.Attr, error) {
		<-ctx.Done()
		return vfs.Attr{}, ctx.Err()
	}})
	for _, tc := range []struct {
		name  string
		proc  uint32
		calls int // of GetAttr
		args  func(w *xdr.Writer)
		dirs  int // the wcc_data in the reply
	}{
		{"ACCESS", optionalAttrsProcAccess, 1, func(w *xdr.Writer) {
			w.Opaque([]byte("file"))
			w.Uint32(vfs.AccessRead)
		}, 0},
		{"REMOVE", testProcRemove, 2, func(w *xdr.Writer) {
			w.Opaque([]byte("directory"))
			w.String("name")
		}, 1},
		{"RENAME", procRename, 4, func(w *xdr.Writer) {
			w.Opaque([]byte("directory"))
			w.String("name")
			w.Opaque([]byte("another"))
			w.String("name")
		}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := dial(t, addr)
			began := time.Now()
			r := c.call(ProgramNFS, VersionNFS, tc.proc, tc.args)
			took := time.Since(began)
			if status := r.Uint32(); status != uint32(vfs.OK) {
				t.Errorf("the status is %d, want 0, that of the call itself (ADR 0069 test 16)", status)
			}
			if tc.dirs == 0 {
				if r.Bool() {
					t.Error("the reply has attributes, want none (ADR 0069 test 16)")
				}
				if got := r.Uint32(); got != vfs.AccessRead {
					t.Errorf("ACCESS grants %#x, want %#x (ADR 0069 test 16)", got, vfs.AccessRead)
				}
			}
			for i := range tc.dirs {
				if before, after := r.Bool(), r.Bool(); before || after {
					t.Errorf("directory %d has attributes from before %v and from after %v, want neither (ADR 0069 test 16)", i, before, after)
				}
			}
			if err := r.Err(); err != nil {
				t.Errorf("the reply cannot be decoded: %v", err)
			}
			least := time.Duration(tc.calls) * 900 * time.Millisecond
			most := time.Duration(tc.calls)*time.Second + 3*time.Second
			if took < least || took >= most {
				t.Errorf("the reply took %v, want from %v to %v, with 1 s for each of %d calls (ADR 0069 test 16)", took, least, most, tc.calls)
			}
		})
	}
}

// TestOptionalAttrs_GetattrHasNoTimeout covers ADR 0069 test 16: a GETATTR waits for as long as the filesystem
// does.
func TestOptionalAttrs_GetattrHasNoTimeout(t *testing.T) {
	t.Parallel()
	const wait = 1500 * time.Millisecond
	begun, free := make(chan struct{}, 1), make(chan struct{})
	addr := optionalAttrsServe(t, &optionalAttrsFS{getAttr: func(ctx context.Context) (vfs.Attr, error) {
		select {
		case begun <- struct{}{}:
		default:
		}
		select {
		case <-free:
			return vfs.Attr{Type: vfs.TypeReg, Mode: 0o640, NLink: 1, Size: 12345}, nil
		case <-ctx.Done():
			return vfs.Attr{}, vfs.ErrJukebox
		}
	}})
	go func() {
		select {
		case <-begun:
			time.Sleep(wait)
		case <-t.Context().Done():
		}
		close(free)
	}()
	c := dial(t, addr)
	began := time.Now()
	r := c.call(ProgramNFS, VersionNFS, procGetAttr, func(w *xdr.Writer) { w.Opaque([]byte("file")) })
	if took := time.Since(began); took < wait {
		t.Errorf("the reply came after %v, want none before the filesystem answers after %v (ADR 0069 test 16)", took, wait)
	}
	if status := r.Uint32(); status != uint32(vfs.OK) {
		t.Fatalf("the status is %d, want 0 (ADR 0069 test 16)", status)
	}
	ftype, mode, nlink := r.Uint32(), r.Uint32(), r.Uint32()
	r.Uint32() // uid
	r.Uint32() // gid
	size := r.Uint64()
	if ftype != uint32(vfs.TypeReg) || mode != 0o640 || nlink != 1 || size != 12345 || r.Err() != nil {
		t.Errorf("the reply has the type %d, the mode %#o, %d links, the size %d and the error %v, want those of the filesystem (ADR 0069 test 16)",
			ftype, mode, nlink, size, r.Err())
	}
}
