package store

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Local is a directory-backed Store. It exists so the filesystem can be
// demonstrated and tested with no credentials and no network, and so the S3
// backend has something to be differentially tested against.
type Local struct {
	root string
	mu   sync.RWMutex // serializes conditional writes
}

// NewLocal returns a Local over root, creating root and its parents if they
// do not exist.
func NewLocal(root string) (*Local, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	return &Local{root: root}, nil
}

// OpenLocal returns a Local over root, which must already exist and be a
// directory, following symbolic links. It creates nothing, so that a
// read-only mount leaves no directory behind for a mistyped path; its one
// os.Stat is the only system call it makes (ADR 0036 §3).
func OpenLocal(root string) (*Local, error) {
	st, err := os.Stat(root)
	if err != nil {
		// The *fs.PathError already names root, and %w keeps fs.ErrNotExist.
		return nil, fmt.Errorf("store: %w", err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("store: %s is not a directory", root)
	}
	return &Local{root: root}, nil
}

func (l *Local) Name() string { return "local:" + l.root }

// path maps an object key to a file path. Keys are escaped so that a key
// containing "/" nests, but ".." and absolute paths cannot escape the root.
func (l *Local) path(key string) (string, error) {
	if key == "" {
		return "", fmt.Errorf("store: empty key")
	}
	clean := filepath.Clean("/" + key)
	if strings.Contains(clean, "..") {
		return "", fmt.Errorf("store: invalid key %q", key)
	}
	return filepath.Join(l.root, filepath.FromSlash(clean)), nil
}

// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
func (l *Local) Get(ctx context.Context, key string) ([]byte, error) {
	return l.read(ctx, key)
}

// read returns the whole object, and refuses one above the limit that ctx
// carries, if it carries one.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
func (l *Local) read(ctx context.Context, key string) ([]byte, error) {
	p, err := l.path(key)
	if err != nil {
		return nil, err
	}
	limit, limited := MaxBytes(ctx)
	if !limited {
		b, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return b, err
	}

	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	// Only a regular file's size is an object's length. Anything else fails, or
	// meets the limit, in the read.
	if st.Mode().IsRegular() && st.Size() > limit {
		return nil, fmt.Errorf("store: GET %s: %w", key, &TooLargeError{Size: st.Size(), Max: limit})
	}
	b, err := readWithin(f, limit)
	if isTooLarge(err) {
		return nil, fmt.Errorf("store: GET %s: %w", key, err)
	}
	return b, err
}

// GetWithETag hashes the bytes it returns rather than reading the file again,
// as Head does, so the ETag is always that of this body. It needs no lock:
// Put renames a whole file into place, so one read sees one whole body.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
//
// TLA+: docs/tla/CommitProtocol.tla GetRoot, ProbeOurs, ProbeUnchanged, ProbeTheirs, ProbeFailed
func (l *Local) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	b, err := l.read(ctx, key)
	if err != nil {
		return nil, "", err
	}
	s := md5.Sum(b)
	return b, hex.EncodeToString(s[:]), nil
}

func (l *Local) GetRange(ctx context.Context, key string, off, n int64) ([]byte, error) {
	p, err := l.path(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	got, err := f.ReadAt(buf, off)
	if err != nil && err != io.EOF {
		return nil, err
	}
	return buf[:got], nil
}

func (l *Local) Head(ctx context.Context, key string) (ObjectInfo, error) {
	p, err := l.path(key)
	if err != nil {
		return ObjectInfo{}, err
	}
	st, err := os.Stat(p)
	if errors.Is(err, os.ErrNotExist) {
		return ObjectInfo{}, ErrNotFound
	} else if err != nil {
		return ObjectInfo{}, err
	}
	et, err := l.etag(p)
	if err != nil {
		return ObjectInfo{}, err
	}
	return ObjectInfo{Key: key, Size: st.Size(), ETag: et}, nil
}

func (l *Local) etag(p string) (string, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	s := md5.Sum(b)
	return hex.EncodeToString(s[:]), nil
}

func (l *Local) Put(ctx context.Context, key string, data []byte) error {
	p, err := l.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	// Write via a temp file and rename so a reader never sees a partial object,
	// matching S3's atomic-object semantics.
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

func (l *Local) Delete(ctx context.Context, key string) error {
	p, err := l.path(key)
	if err != nil {
		return err
	}
	err = os.Remove(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// TLA+: docs/tla/CommitProtocol.tla SwapOK, SwapFailed, SwapConflict
func (l *Local) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, err := l.Head(ctx, key)
	switch {
	case errors.Is(err, ErrNotFound):
		if etag != "" {
			return "", ErrPrecondition
		}
	case err != nil:
		return "", err
	default:
		if etag == "" || cur.ETag != etag {
			return "", ErrPrecondition
		}
	}
	if err := l.Put(ctx, key, data); err != nil {
		return "", err
	}
	s := md5.Sum(data)
	return hex.EncodeToString(s[:]), nil
}

// List returns the objects whose keys start with prefix and sort after after,
// in key order, at most max of them when max is positive. The whole tree is
// walked before it is sorted and truncated.
//
// The root may be a symbolic link to a directory, and then its target is
// listed under the same keys as the directory's own path would give.
// WalkDir Lstats the path it is given, so a linked root would otherwise reach
// the callback as one non-directory keyed ".": an empty bucket would look as
// if it held an object, and a full one would hide its keys. A trailing
// separator makes that Lstat resolve the link. Links below the root are still
// listed as entries, not followed.
//
// An entry that disappears during the walk, as a snapshot that a mount prunes
// at that moment does, is left out: the object is gone, so that is the true
// answer. If the root itself is missing, List fails, and so it does on any
// other error.
//
// Spec: docs/adr/0039-a-filesystem-is-created-only-in-an-empty-bucket.md §3; docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §7
func (l *Local) List(ctx context.Context, prefix, after string, max int) ([]ObjectInfo, error) {
	var out []ObjectInfo
	gone := false
	base := l.root
	walkRoot := base
	if !strings.HasSuffix(walkRoot, string(filepath.Separator)) {
		walkRoot += string(filepath.Separator)
	}
	err := filepath.WalkDir(walkRoot, func(p string, d os.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && p != walkRoot {
			gone = true
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() || strings.HasPrefix(d.Name(), ".tmp-") {
			return nil
		}
		rel, err := filepath.Rel(base, p)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if !strings.HasPrefix(key, prefix) || key <= after {
			return nil
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			gone = true
			return nil
		}
		if err != nil {
			return err
		}
		out = append(out, ObjectInfo{Key: key, Size: info.Size()})
		return nil
	})
	if err == nil && gone {
		// If the root went too, every entry looks pruned, and the listing
		// would be short or empty with no error.
		_, err = os.Stat(walkRoot)
	}
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	if max > 0 && len(out) > max {
		out = out[:max]
	}
	return out, nil
}
