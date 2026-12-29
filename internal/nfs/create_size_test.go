package nfs

// CREATE with a size is one call of the filesystem, ADR 0077 §1, §6 and §9 item 8: the handler gives the size to
// Create, sends no SetAttr after it, and passes the answer of Create on, an error included.

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"strata/internal/vfs"
	"strata/internal/xdr"
)

// The createmode3 of RFC 1813 §3.3.8, spelled out here so that these tests pin the wire.
const (
	createSizeUnchecked uint32 = 0
	createSizeGuarded   uint32 = 1
)

// createSizeCall is what one call of Create was given.
type createSizeCall struct {
	dir     string
	name    string
	hasSize bool
	size    uint64
	mode    uint32
	excl    bool
}

// createSizeFS is a filesystem of which only these methods may be called. It counts the calls that change something.
type createSizeFS struct {
	vfs.FS
	attr vfs.Attr // what Create returns
	err  error

	mu       sync.Mutex
	creates  []createSizeCall
	setAttrs int
}

func (f *createSizeFS) Root() vfs.Handle    { return vfs.Handle("root") }
func (f *createSizeFS) MaxFileSize() uint64 { return 1 << 40 }

// createSizeDir are the attributes of the directory of each CREATE here.
var createSizeDir = vfs.Attr{Type: vfs.TypeDir, Mode: 0o755, NLink: 2, UID: 501, GID: 20, Size: 4096, FileID: 1,
	ATime: time.Unix(1600000000, 4), MTime: time.Unix(1600000001, 5), CTime: time.Unix(1600000002, 6)}

// GetAttr gives createSizeDir for the handle "directory" alone. Any other handle gets values that differ from those and
// from what Create returns, so a reply that has them shows that the handler asked about the wrong object.
func (f *createSizeFS) GetAttr(_ context.Context, h vfs.Handle) (vfs.Attr, error) {
	if string(h) == "directory" {
		return createSizeDir, nil
	}
	return vfs.Attr{Type: vfs.TypeFifo, Mode: 0o111, NLink: 7, UID: 7, GID: 7, Size: 888, FileID: 888,
		ATime: time.Unix(1500000000, 7), MTime: time.Unix(1500000001, 8), CTime: time.Unix(1500000002, 9)}, nil
}

func (f *createSizeFS) Create(_ context.Context, _ vfs.Caller, dir vfs.Handle, name string, sa vfs.SetAttr,
	excl bool) (vfs.Handle, vfs.Attr, error) {
	call := createSizeCall{dir: string(dir), name: name, excl: excl}
	if sa.Size != nil {
		call.hasSize, call.size = true, *sa.Size
	}
	if sa.Mode != nil {
		call.mode = *sa.Mode
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates = append(f.creates, call)
	if f.err != nil {
		return nil, vfs.Attr{}, f.err
	}
	return vfs.Handle("file"), f.attr, nil
}

// SetAttr succeeds, with other attributes than Create, so that a handler which calls it shows that in the count and in
// the reply.
func (f *createSizeFS) SetAttr(context.Context, vfs.Caller, vfs.Handle, vfs.SetAttr) (vfs.Attr, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setAttrs++
	return vfs.Attr{Type: vfs.TypeReg, Mode: 0o600, NLink: 1, Size: 999, FileID: 999}, nil
}

// seen gives the calls so far.
func (f *createSizeFS) seen() (creates []createSizeCall, setAttrs int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]createSizeCall(nil), f.creates...), f.setAttrs
}

// createSizeSend sends a CREATE of "name" in the directory "directory", with the mode 0640 and with size, if that is
// not nil. The reader is at the status.
func createSizeSend(t *testing.T, fs vfs.FS, mode uint32, size *uint64) *xdr.Reader {
	t.Helper()
	c := dial(t, optionalAttrsServe(t, fs))
	return c.call(ProgramNFS, VersionNFS, procCreate, func(w *xdr.Writer) {
		w.Opaque([]byte("directory"))
		w.String("name")
		w.Uint32(mode)
		w.Bool(true) // mode
		w.Uint32(0o640)
		w.Bool(false) // uid
		w.Bool(false) // gid
		w.Bool(size != nil)
		if size != nil {
			w.Uint64(*size)
		}
		w.Uint32(0) // atime: DONT_CHANGE
		w.Uint32(0) // mtime: DONT_CHANGE
	})
}

// createSizeWantEnd wants that the reply could be decoded so far, and that nothing is left of it.
func createSizeWantEnd(t *testing.T, r *xdr.Reader) {
	t.Helper()
	if err := r.Err(); err != nil {
		t.Fatalf("the reply cannot be decoded: %v", err)
	}
	if r.Uint32(); r.Err() == nil {
		t.Error("the reply goes on after its wcc_data, want its end (RFC 1813 §3.3.8)")
	}
}

// createSizeTime reads an nfstime3.
func createSizeTime(r *xdr.Reader) time.Time {
	sec, nsec := r.Uint32(), r.Uint32()
	return time.Unix(int64(sec), int64(nsec))
}

// createSizeAttr reads a fattr3. It leaves out used, rdev and fsid, which these tests do not judge.
func createSizeAttr(r *xdr.Reader) vfs.Attr {
	var a vfs.Attr
	a.Type, a.Mode, a.NLink, a.UID, a.GID = vfs.FileType(r.Uint32()), r.Uint32(), r.Uint32(), r.Uint32(), r.Uint32()
	a.Size = r.Uint64()
	r.Uint64() // used
	r.Uint32() // rdev major
	r.Uint32() // rdev minor
	r.Uint64() // fsid
	a.FileID = r.Uint64()
	a.ATime, a.MTime, a.CTime = createSizeTime(r), createSizeTime(r), createSizeTime(r)
	return a
}

// createSizeWantWcc reads a wcc_data, RFC 1813 §2.6, and wants both of its parts, each with the values of createSizeDir.
func createSizeWantWcc(t *testing.T, r *xdr.Reader) {
	t.Helper()
	if !r.Bool() {
		t.Error("the wcc_data has no pre_op_attr, want that of the directory (ADR 0077 §6)")
	} else {
		size, mtime, ctime := r.Uint64(), createSizeTime(r), createSizeTime(r)
		if size != createSizeDir.Size || mtime != createSizeDir.MTime || ctime != createSizeDir.CTime {
			t.Errorf("the pre_op_attr has the size %d, the mtime %v and the ctime %v, want those of the directory, %d, %v and %v (ADR 0077 §6)",
				size, mtime, ctime, createSizeDir.Size, createSizeDir.MTime, createSizeDir.CTime)
		}
	}
	if !r.Bool() {
		t.Error("the wcc_data has no post_op_attr, want that of the directory (ADR 0077 §6)")
	} else if a := createSizeAttr(r); a != createSizeDir {
		t.Errorf("the post_op_attr is %+v, want that of the directory, %+v (ADR 0077 §6)", a, createSizeDir)
	}
}

// createSizeModes are the two modes of a CREATE that carry attributes.
var createSizeModes = []struct {
	name string
	mode uint32
	excl bool
}{
	{"UNCHECKED", createSizeUnchecked, false},
	{"GUARDED", createSizeGuarded, true},
}

// TestCreateSize_OneCall covers ADR 0077 §9 item 8: a CREATE makes one call of Create, with the size that it carries,
// and none of SetAttr. The reply has the handle and the attributes that Create returned, and the wcc_data of the
// directory.
func TestCreateSize_OneCall(t *testing.T) {
	zero, some := uint64(0), uint64(12345)
	for _, m := range createSizeModes {
		for _, size := range []*uint64{nil, &zero, &some} {
			want := createSizeCall{dir: "directory", name: "name", mode: 0o640, excl: m.excl}
			name := m.name + " without a size"
			if size != nil {
				want.hasSize, want.size = true, *size
				name = fmt.Sprintf("%s with the size %d", m.name, *size)
			}
			t.Run(name, func(t *testing.T) {
				// The size is one that no call asked for, so the reply can have it from Create alone.
				attr := vfs.Attr{Type: vfs.TypeReg, Mode: 0o640, NLink: 1, UID: 501, GID: 20, Size: 777, FileID: 42,
					ATime: time.Unix(1700000000, 1), MTime: time.Unix(1700000001, 2), CTime: time.Unix(1700000002, 3)}
				fs := &createSizeFS{attr: attr}
				r := createSizeSend(t, fs, m.mode, size)

				creates, setAttrs := fs.seen()
				if len(creates) != 1 || creates[0] != want {
					t.Errorf("the calls of Create are %+v, want one: %+v (ADR 0077 §1)", creates, want)
				}
				if setAttrs != 0 {
					t.Errorf("the handler made %d calls of SetAttr, want 0 (ADR 0077 §1)", setAttrs)
				}

				if status := r.Uint32(); status != uint32(vfs.OK) {
					t.Fatalf("the status is %d, want 0 (ADR 0077 §6)", status)
				}
				if !r.Bool() {
					t.Fatal("the reply has no handle, want that of Create (ADR 0077 §6)")
				}
				if h := r.Opaque(); string(h) != "file" {
					t.Errorf("the reply has the handle %q, want %q, that of Create (ADR 0077 §6)", h, "file")
				}
				if !r.Bool() {
					t.Fatal("the reply has no attributes of the file, want those of Create (ADR 0077 §6)")
				}
				if got := createSizeAttr(r); got != attr {
					t.Errorf("the reply has the attributes %+v, want those of Create, %+v (ADR 0077 §6)", got, attr)
				}
				createSizeWantWcc(t, r)
				createSizeWantEnd(t, r)
			})
		}
	}
}

// TestCreateSize_Refused covers ADR 0077 §6 and §9 item 8: if Create refuses the call, the reply has its status and the
// wcc_data of the directory, and nothing else. No other call changes anything.
func TestCreateSize_Refused(t *testing.T) {
	size := uint64(0)
	for _, m := range createSizeModes {
		t.Run(m.name, func(t *testing.T) {
			fs := &createSizeFS{err: vfs.ErrAcces}
			r := createSizeSend(t, fs, m.mode, &size)
			if creates, setAttrs := fs.seen(); len(creates) != 1 || setAttrs != 0 {
				t.Errorf("the handler made %d calls of Create and %d of SetAttr, want 1 and 0 (ADR 0077 §9 item 8)", len(creates), setAttrs)
			}
			if status := r.Uint32(); status != 13 {
				t.Errorf("the status is %d, want 13, NFS3ERR_ACCES (ADR 0077 §6)", status)
			}
			createSizeWantWcc(t, r)
			createSizeWantEnd(t, r)
		})
	}
}
