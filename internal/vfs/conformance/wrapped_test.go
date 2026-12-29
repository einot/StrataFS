package conformance

import (
	"cmp"
	"context"
	"hash/fnv"
	"slices"
	"testing"

	"strata/internal/vfs"
)

// TestSuiteOnWrappedBlobfs is a check of the suite and not of a backend. blobfs
// declares neither a zero verifier, nor an exact max, nor a namespace that is
// durable on return, so TestBlobfs skips the tests of all three, and only another
// backend would run their bodies. Here two thin wrappers give blobfs the other
// values of ADR 0061 section 10, and the bodies run.
func TestSuiteOnWrappedBlobfs(t *testing.T) {
	t.Parallel()
	t.Run("KeyedHashListing", func(t *testing.T) {
		b := wrapped(func(fs vfs.FS) vfs.FS { return hashOrderFS{fs} })
		b.name = "blobfs listed in keyed-hash order"
		b.caps.readDirByName = false
		b.caps.readDirVerifier = verifierAlwaysZero
		b.caps.readDirMaxExact = true
		runGroupNamed(t, b, "ReadDir")
	})
	t.Run("CommitBeforeReturn", func(t *testing.T) {
		b := wrapped(func(fs vfs.FS) vfs.FS { return commitEachFS{fs} })
		b.name = "blobfs with a Commit in each namespace call"
		b.caps.namespaceDurableOnReturn = true
		runGroupNamed(t, b, "Durability")
	})
}

// openFunc is a backend's way to open a filesystem.
type openFunc = func(ctx context.Context, dir string) (vfs.FS, error)

// wrapped is the blobfs backend with every FS it opens passed through wrap.
func wrapped(wrap func(fs vfs.FS) vfs.FS) backend {
	b := blobfsBackend()
	opened := func(open openFunc) openFunc {
		return func(ctx context.Context, dir string) (vfs.FS, error) {
			fs, err := open(ctx, dir)
			if err != nil {
				return nil, err
			}
			return wrap(fs), nil
		}
	}
	closeInner, crashInner := b.closeFS, b.crash
	b.openWritable = opened(b.openWritable)
	b.openReadOnly = opened(b.openReadOnly)
	b.closeFS = func(ctx context.Context, fs vfs.FS) error { return closeInner(ctx, unwrap(fs)) }
	b.crash = func(t *testing.T, fs vfs.FS) { crashInner(t, unwrap(fs)) }
	return b
}

// unwrap returns the FS that a wrapper holds.
func unwrap(fs vfs.FS) vfs.FS {
	switch w := fs.(type) {
	case hashOrderFS:
		return w.FS
	case commitEachFS:
		return w.FS
	}
	return fs
}

// hashOrderFS lists a directory in the order of a keyed hash of its names. An
// entry's cookie is its hash, so it depends on no other entry, and the verifier
// is always zero. Its max is exact, by the size of the reply that replySize gives
// (ADR 0069 section 3).
type hashOrderFS struct{ vfs.FS }

// hashCookie is the cookie of a real entry, never 0, 1 or 2.
func hashCookie(name string) uint64 {
	h := fnv.New64a()
	h.Write([]byte("a fixed key"))
	h.Write([]byte(name))
	if v := h.Sum64(); v > 2 {
		return v
	}
	return 3
}

func (f hashOrderFS) ReadDir(ctx context.Context, c vfs.Caller, dir vfs.Handle, cookie uint64, _ [8]byte,
	limit uint32, plus bool) ([]vfs.DirEntry, bool, [8]byte, error) {
	var all []vfs.DirEntry
	var at uint64
	var verf [8]byte
	for {
		entries, eof, outVerf, err := f.FS.ReadDir(ctx, c, dir, at, verf, largeMax, plus)
		if err != nil {
			return nil, false, zeroVerf, err
		}
		all = append(all, entries...)
		if eof {
			break
		}
		if len(entries) == 0 {
			return nil, false, zeroVerf, vfs.ErrServerFault
		}
		at = entries[len(entries)-1].Cookie
		verf = outVerf
	}
	for i := range all {
		switch all[i].Name {
		case ".":
			all[i].Cookie = 1
		case "..":
			all[i].Cookie = 2
		default:
			all[i].Cookie = hashCookie(all[i].Name)
		}
	}
	slices.SortFunc(all, func(a, b vfs.DirEntry) int { return cmp.Compare(a.Cookie, b.Cookie) })

	var page []vfs.DirEntry
	size := replyBase
	for _, ent := range all {
		if ent.Cookie <= cookie {
			continue
		}
		size += entrySize(ent, plus)
		if size > int(limit) {
			if len(page) == 0 {
				return nil, false, zeroVerf, vfs.ErrTooSmall
			}
			return page, false, zeroVerf, nil
		}
		page = append(page, ent)
	}
	return page, true, zeroVerf, nil
}

// commitEachFS commits before each of the eight calls of ADR 0061 section 10's
// first row returns nil: SetAttr, and the seven that change a directory.
type commitEachFS struct{ vfs.FS }

// stored returns err, or what a Commit returns if err is nil. It commits through
// the commit file, which newEnv makes with its first call.
func (f commitEachFS) stored(ctx context.Context, err error) error {
	if err != nil {
		return err
	}
	h, _, err := f.FS.Lookup(ctx, callerRoot, f.FS.Root(), commitFileName)
	if err != nil {
		return err
	}
	return f.FS.Commit(ctx, h, 0, 0)
}

func (f commitEachFS) SetAttr(ctx context.Context, c vfs.Caller, h vfs.Handle, sa vfs.SetAttr) (vfs.Attr, error) {
	a, err := f.FS.SetAttr(ctx, c, h, sa)
	return a, f.stored(ctx, err)
}

func (f commitEachFS) Create(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string, sa vfs.SetAttr,
	excl bool) (vfs.Handle, vfs.Attr, error) {
	h, a, err := f.FS.Create(ctx, c, dir, name, sa, excl)
	return h, a, f.stored(ctx, err)
}

func (f commitEachFS) CreateExclusive(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string,
	verf [8]byte) (vfs.Handle, vfs.Attr, error) {
	h, a, err := f.FS.CreateExclusive(ctx, c, dir, name, verf)
	return h, a, f.stored(ctx, err)
}

func (f commitEachFS) Mkdir(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string,
	sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
	h, a, err := f.FS.Mkdir(ctx, c, dir, name, sa)
	return h, a, f.stored(ctx, err)
}

func (f commitEachFS) Symlink(ctx context.Context, c vfs.Caller, dir vfs.Handle, name, target string,
	sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
	h, a, err := f.FS.Symlink(ctx, c, dir, name, target, sa)
	return h, a, f.stored(ctx, err)
}

func (f commitEachFS) Remove(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string) error {
	return f.stored(ctx, f.FS.Remove(ctx, c, dir, name))
}

func (f commitEachFS) Rmdir(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string) error {
	return f.stored(ctx, f.FS.Rmdir(ctx, c, dir, name))
}

func (f commitEachFS) Rename(ctx context.Context, c vfs.Caller, fromDir vfs.Handle, fromName string,
	toDir vfs.Handle, toName string) error {
	return f.stored(ctx, f.FS.Rename(ctx, c, fromDir, fromName, toDir, toName))
}
