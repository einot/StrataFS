package nfs

import (
	"context"
	"log/slog"
	"strings"

	"strata/internal/sunrpc"
	"strata/internal/vfs"
	"strata/internal/xdr"
)

// MOUNT version 3 procedure numbers.
const (
	mountProcNull = iota
	mountProcMnt
	mountProcDump
	mountProcUmnt
	mountProcUmntAll
	mountProcExport
	mountProcCount
)

// mountstat3 values.
const (
	mnt3OK          = 0
	mnt3ErrNoEnt    = 2
	mnt3ErrAccess   = 13
	mnt3ErrNotDir   = 20
	mnt3ErrInval    = 22
	mnt3ErrNameLong = 63
	mnt3ErrNotSupp  = 10004
)

// Auth flavors we advertise as acceptable.
const (
	authFlavorNone = 0
	authFlavorSys  = 1
)

const maxMountPath = 1024 // MNTPATHLEN, RFC 1813 Appendix I

// MountServer implements the MOUNT version 3 program, which exists only to
// hand a client the root file handle for an exported path. It keeps no state
// and no list of clients (ADR 0044 §2).
type MountServer struct {
	fs     vfs.FS
	export string
	log    *slog.Logger
}

func NewMountServer(fs vfs.FS, export string, log *slog.Logger) *MountServer {
	if export == "" {
		export = "/"
	}
	return &MountServer{
		fs:     fs,
		export: export,
		log:    log,
	}
}

func (m *MountServer) HasProc(proc uint32) bool { return proc < mountProcCount }

// Idempotent is true for every procedure: MOUNT keeps no state, so a replay
// changes nothing but the log (ADR 0002 §4, ADR 0044 §2).
func (m *MountServer) Idempotent(proc uint32) bool { return true }

// mountPath reads a dirpath, and refuses one longer than its type allows
// before anything can log it (ADR 0044 §3).
func mountPath(r *xdr.Reader) (string, error) {
	path := r.String()
	if r.Err() != nil || len(path) > maxMountPath {
		return "", sunrpc.ErrGarbageArgs
	}
	return path, nil
}

func (m *MountServer) Call(ctx context.Context, proc uint32, cred sunrpc.Cred, r *xdr.Reader, w *xdr.Writer) error {
	switch proc {
	case mountProcNull:
		return nil

	case mountProcMnt:
		path, err := mountPath(r)
		if err != nil {
			return err
		}
		if !m.accepts(path) {
			m.log.Warn("mount refused for unknown export", "requested", path, "export", m.export)
			w.Uint32(mnt3ErrNoEnt)
			return nil
		}

		// The uid is the one claimed, before any squash, since a claim to be
		// root is what an operator would look for here (ADR 0043 §2).
		m.log.Info("mounted", "path", path, "client", cred.Machine, "uid", cred.UID)
		w.Uint32(mnt3OK)
		w.Opaque(m.fs.Root())
		// Acceptable auth flavors, most preferred first.
		w.Uint32(2)
		w.Uint32(authFlavorSys)
		w.Uint32(authFlavorNone)
		return nil

	case mountProcUmnt:
		path, err := mountPath(r)
		if err != nil {
			return err
		}
		m.log.Info("unmounted", "path", path, "client", cred.Machine)
		return nil

	case mountProcUmntAll:
		// No list of mounts is kept, so there is nothing to remove.
		return nil

	case mountProcDump:
		// The list is always empty (ADR 0044 §2).
		w.Bool(false)
		return nil

	case mountProcExport:
		// One export, offered to everyone that can reach the socket. Nothing
		// here checks who asks: the default loopback binding keeps other
		// machines out, but no local user (ADR 0043 §5).
		w.Bool(true)
		w.String(m.export)
		w.Bool(false) // no group restrictions
		w.Bool(false) // end of export list
		return nil
	}
	return sunrpc.ErrGarbageArgs
}

// accepts reports whether a requested mount path matches the export. Clients
// vary in whether they send a trailing slash.
func (m *MountServer) accepts(path string) bool {
	norm := func(s string) string {
		s = strings.TrimSuffix(s, "/")
		if s == "" {
			s = "/"
		}
		return s
	}
	return norm(path) == norm(m.export)
}
