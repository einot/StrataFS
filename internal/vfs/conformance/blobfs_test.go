package conformance

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"

	"strata/internal/blobfs"
	"strata/internal/store"
	"strata/internal/vfs"
)

// TestBlobfs runs the whole suite against blobfs over a local directory.
func TestBlobfs(t *testing.T) {
	t.Parallel()
	runConformance(t, blobfsBackend())
}

// blobfsBackend describes blobfs, with the capabilities that ADR 0061 section
// 10 gives it. It never calls Run, so nothing commits in the background.
func blobfsBackend() backend {
	var b backend
	b.name = "blobfs"
	b.caps.namespaceDurableOnReturn = false
	b.caps.readDirByName = true
	b.caps.readDirVerifier = verifierChangesOnModify
	b.caps.readDirMaxExact = false
	b.caps.snapshotNameRefused = false
	b.caps.createJudgesTheFile = false
	b.openWritable = openBlobfsWritable
	b.openReadOnly = openBlobfsReadOnly
	b.closeFS = closeBlobfs
	b.crash = crashBlobfs
	b.unstoredWrite = unstoredBlobfsWrite
	return b
}

// unstoredBlobfsWrite makes an Unstable Write. Its bytes stay in memory: Run is
// never called, so nothing commits by itself, and a few bytes are far below the
// 256 MiB of unwritten data that the default MaxDirtyBytes allows.
func unstoredBlobfsWrite(ctx context.Context, fs vfs.FS, h vfs.Handle, data []byte) error {
	return writeAll(ctx, fs, callerOwner, h, 0, data, vfs.Unstable)
}

// discardLog is a logger that writes nothing.
func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func openBlobfsWritable(ctx context.Context, dir string) (vfs.FS, error) {
	s, err := store.NewLocal(dir)
	if err != nil {
		return nil, err
	}
	cfg := blobfs.Config{Store: s, ChunkSize: blobfs.MinChunkSize, OwnerUID: 1000, OwnerGID: 1000, Log: discardLog()}
	fs, err := blobfs.New(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return fs, nil
}

func openBlobfsReadOnly(ctx context.Context, dir string) (vfs.FS, error) {
	s, err := store.OpenLocal(dir)
	if err != nil {
		return nil, err
	}
	cfg := blobfs.Config{Store: s, ChunkSize: blobfs.MinChunkSize, ReadOnly: true, Log: discardLog()}
	fs, err := blobfs.New(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return fs, nil
}

func closeBlobfs(ctx context.Context, fs vfs.FS) error {
	b, ok := fs.(*blobfs.FS)
	if !ok {
		return fmt.Errorf("not a *blobfs.FS: %T", fs)
	}
	return b.Close(ctx)
}

// crashBlobfs only stops using fs. Close makes a final commit, so it runs when
// the test ends, after every observation, and its error means nothing: another
// FS may have committed over it.
func crashBlobfs(t *testing.T, fs vfs.FS) {
	t.Cleanup(func() { _ = closeBlobfs(context.Background(), fs) })
}
