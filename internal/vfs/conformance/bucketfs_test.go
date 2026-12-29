package conformance

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"strata/internal/bucketfs"
	"strata/internal/store"
	"strata/internal/vfs"
	"strata/internal/volume"
)

// TestBucketfs runs the whole suite against bucketfs over a local directory (ADR
// 0069 section 12, test 1).
func TestBucketfs(t *testing.T) {
	t.Parallel()
	runConformance(t, bucketfsBackend(false))
}

// TestBucketfsAsyncNamespace runs the group on durability against a bucketfs that
// was told not to wait for a namespace change (ADR 0069 section 12, test 1).
func TestBucketfsAsyncNamespace(t *testing.T) {
	t.Parallel()
	runGroupNamed(t, bucketfsBackend(true), "Durability")
}

// bucketfsBackend describes bucketfs, with the capabilities that ADR 0061 section
// 10 gives the new backend. asyncNamespace is Options.AsyncNamespace.
func bucketfsBackend(asyncNamespace bool) backend {
	var b backend
	b.name = "bucketfs"
	if asyncNamespace {
		b.name = "bucketfs with AsyncNamespace"
	}
	b.caps.namespaceDurableOnReturn = !asyncNamespace
	b.caps.readDirByName = false
	b.caps.readDirVerifier = verifierAlwaysZero
	b.caps.readDirMaxExact = true
	b.caps.snapshotNameRefused = true
	b.caps.createJudgesTheFile = true
	b.openWritable = func(ctx context.Context, dir string) (vfs.FS, error) {
		return openBucketfsWritable(ctx, dir, asyncNamespace)
	}
	b.openReadOnly = func(ctx context.Context, dir string) (vfs.FS, error) {
		return openBucketfsReadOnly(ctx, dir, asyncNamespace)
	}
	b.closeFS = closeBucketfs
	b.crash = crashBucketfs
	b.unstoredWrite = unstoredBucketfsWrite
	return b
}

// errCrashed is what a write to the store gives after the crash.
var errCrashed = errors.New("the process that writes has crashed")

// crashableObjects is the store of one mount, which takes no write once the mount
// has crashed.
type crashableObjects struct {
	volume.Objects

	// mu is held for reading by each write for its whole run, so that no write is
	// under way once crash has set crashed.
	mu      sync.RWMutex
	crashed bool
}

func (o *crashableObjects) Put(ctx context.Context, key string, data []byte) error {
	o.mu.RLock()
	defer o.mu.RUnlock()
	if o.crashed {
		return errCrashed
	}
	return o.Objects.Put(ctx, key, data)
}

func (o *crashableObjects) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	if o.crashed {
		return "", errCrashed
	}
	return o.Objects.PutIfMatch(ctx, key, data, etag)
}

// crash waits for the writes that are under way, and refuses all later ones.
func (o *crashableObjects) crash() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.crashed = true
}

// bucketfsMount is a bucketfs with the store that it writes to.
type bucketfsMount struct {
	*bucketfs.FS
	objects *crashableObjects
}

// openBucketfsWritable opens the filesystem in dir, and first creates it if dir is
// empty.
func openBucketfsWritable(ctx context.Context, dir string, asyncNamespace bool) (vfs.FS, error) {
	found, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	s, err := store.NewLocal(dir)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		o := volume.CreateOptions{Objects: s, MaxChunk: 65536, UID: 1000, GID: 1000}
		creation, err := volume.JudgeCreation(ctx, o, nil)
		if err != nil {
			return nil, fmt.Errorf("judging the creation: %w", err)
		}
		if _, err := creation.Run(ctx, nil); err != nil {
			return nil, fmt.Errorf("creating the filesystem: %w", err)
		}
	}
	return mountBucketfs(ctx, s, bucketfs.Options{AsyncNamespace: asyncNamespace})
}

func openBucketfsReadOnly(ctx context.Context, dir string, asyncNamespace bool) (vfs.FS, error) {
	s, err := store.OpenLocal(dir)
	if err != nil {
		return nil, err
	}
	return mountBucketfs(ctx, s, bucketfs.Options{ReadOnly: true, AsyncNamespace: asyncNamespace})
}

// mountBucketfs opens the filesystem in s with o and the options that every mount
// here has. With an interval of one hour nothing is stored in the background.
func mountBucketfs(ctx context.Context, s *store.Local, o bucketfs.Options) (vfs.FS, error) {
	objects := &crashableObjects{Objects: s}
	o.Objects = objects
	o.MaxDirty = 64 << 20
	o.Interval = time.Hour
	o.Log = discardLog()
	fs, err := bucketfs.Open(ctx, o)
	if err != nil {
		return nil, err
	}
	return &bucketfsMount{FS: fs, objects: objects}, nil
}

// closeBucketfs gives Close the deadline that it needs.
func closeBucketfs(ctx context.Context, fs vfs.FS) error {
	m, ok := fs.(*bucketfsMount)
	if !ok {
		return fmt.Errorf("not a *bucketfsMount: %T", fs)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return m.Close(ctx)
}

// crashBucketfs cuts fs off from its store and then ends its goroutines. The
// error of Close means nothing, since Close can store nothing any more.
func crashBucketfs(t *testing.T, fs vfs.FS) {
	t.Helper()
	m, ok := fs.(*bucketfsMount)
	if !ok {
		t.Fatalf("not a *bucketfsMount: %T", fs)
	}
	m.objects.crash()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = m.Close(ctx)
}

// unstoredBucketfsWrite makes an Unstable Write. Its bytes stay in memory: the
// interval is one hour, and a few bytes are far below the 64 MiB of MaxDirty.
func unstoredBucketfsWrite(ctx context.Context, fs vfs.FS, h vfs.Handle, data []byte) error {
	return writeAll(ctx, fs, callerOwner, h, 0, data, vfs.Unstable)
}
