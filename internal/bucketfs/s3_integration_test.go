package bucketfs

// The test on a live store, part P7g of ADR 0069, §12, test 14.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"

	"strata/internal/store"
	"strata/internal/vfs"
	"strata/internal/volume"
)

const (
	testLiveChunk = 65536

	// testLiveClose is the limit of a clean stop (ADR 0068, O7).
	testLiveClose = 60 * time.Second
)

// testLiveError describes an error without its text, which can name the endpoint, the bucket or a key.
func testLiveError(err error) string {
	var status vfs.Status
	switch {
	case err == nil:
		return "nil"
	case errors.As(err, &status):
		return status.Error()
	default:
		return fmt.Sprintf("an error of the type %T", err)
	}
}

// testLiveWant ends the test if a call did not give nil.
func testLiveWant(t testing.TB, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s = %s, want nil (ADR 0069 §12, test 14)", what, testLiveError(err))
	}
}

// testLiveStore is the bucket of this test, which it EMPTIES. The bucket is no other test's, since packages run in
// parallel.
func testLiveStore(ctx context.Context, t testing.TB, endpoint string) *store.S3 {
	t.Helper()
	bucket := os.Getenv("STRATA_S3_BUCKETFS_BUCKET")
	if bucket == "" {
		bucket = "strata-test-bucketfs"
	}
	if !strings.Contains(bucket, "test") {
		t.Fatal("refusing to empty the bucket of STRATA_S3_BUCKETFS_BUCKET, since its name does not contain \"test\"")
	}
	// The buckets of the tests of internal/store and internal/blobfs, each with the name that it has by default.
	for _, other := range []struct{ variable, byDefault string }{
		{"STRATA_S3_BUCKET", "strata-test"},
		{"STRATA_S3_FS_BUCKET", "strata-test-fs"},
	} {
		used := os.Getenv(other.variable)
		if used == "" {
			used = other.byDefault
		}
		if bucket == used {
			t.Fatalf("refusing to empty the bucket of STRATA_S3_BUCKETFS_BUCKET, since the test with %s uses it too", other.variable)
		}
	}
	s, err := store.NewS3(store.S3Config{
		Endpoint: endpoint,
		Bucket:   bucket,
		Region:   "us-east-1",
		Creds: store.Credentials{
			AccessKeyID:     os.Getenv("AWS_ACCESS_KEY_ID"),
			SecretAccessKey: os.Getenv("AWS_SECRET_ACCESS_KEY"),
		},
		PathStyle: true,
		Timeout:   20 * time.Second,
	})
	testLiveWant(t, "NewS3", err)
	for {
		objects, err := s.List(ctx, "", "", 1000)
		testLiveWant(t, "List of the bucket to empty", err)
		for _, o := range objects {
			testLiveWant(t, "Delete of an old object", s.Delete(ctx, o.Key))
		}
		if len(objects) < 1000 {
			return s
		}
	}
}

// testLiveOpen opens the filesystem on the clock of the system.
func testLiveOpen(ctx context.Context, t testing.TB, s *store.S3, isReadOnly bool) *FS {
	t.Helper()
	fs, err := Open(ctx, Options{Objects: s, ReadOnly: isReadOnly, MaxDirty: 64 * testMiB, Interval: time.Hour, Log: slog.New(slog.DiscardHandler)})
	testLiveWant(t, "Open", err)
	// This is for a test that ends early. A second Close gives what the first did, and the test judges that.
	t.Cleanup(func() { testLiveEnd(fs) })
	return fs
}

// testLiveEnd closes a mount, with the limit of a clean stop.
func testLiveEnd(fs *FS) error {
	ctx, cancel := context.WithTimeout(context.Background(), testLiveClose)
	defer cancel()
	return fs.Close(ctx)
}

// TestBucketfsOverS3 covers ADR 0069 §12, test 14: a short case of the whole backend on a live store. It runs only if
// STRATA_S3_ENDPOINT is set. The log of the test has no endpoint, no bucket and no key of the store.
func TestBucketfsOverS3(t *testing.T) {
	endpoint := os.Getenv("STRATA_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("set STRATA_S3_ENDPOINT to run the test of the new backend on a live store")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	s := testLiveStore(ctx, t, endpoint)

	creation, err := volume.JudgeCreation(ctx, volume.CreateOptions{Objects: s, MaxChunk: testLiveChunk, UID: testOwner.UID, GID: testOwner.GID,
		Label: "test"}, nil)
	testLiveWant(t, "JudgeCreation", err)
	_, err = creation.Run(ctx, nil)
	testLiveWant(t, "Creation.Run", err)
	fs := testLiveOpen(ctx, t, s, false)

	docs, _, err := fs.Mkdir(ctx, testOwner, fs.Root(), "docs", vfs.SetAttr{})
	testLiveWant(t, "Mkdir", err)
	file, _, err := fs.Create(ctx, testOwner, docs, "draft", vfs.SetAttr{}, true)
	testLiveWant(t, "Create", err)

	// Random bytes, so that each chunk is a block of its own.
	content := make([]byte, 640*1024)
	rand.NewChaCha8([32]byte{69}).Read(content)
	const piece = 2 * testLiveChunk
	for off := 0; off < len(content); off += piece {
		p := content[off:min(off+piece, len(content))]
		count, _, err := fs.Write(ctx, testOwner, file, uint64(off), p, vfs.Unstable)
		testLiveWant(t, "Write", err)
		if int(count) != len(p) {
			t.Fatalf("Write at %d wrote %d bytes, want %d (ADR 0069 §7)", off, count, len(p))
		}
	}
	testLiveWant(t, "Commit", fs.Commit(ctx, file, 0, 0))

	link, _, err := fs.Symlink(ctx, testOwner, docs, "link", "../final", vfs.SetAttr{})
	testLiveWant(t, "Symlink", err)
	testLiveWant(t, "Rename", fs.Rename(ctx, testOwner, docs, "draft", fs.Root(), "final"))
	_, _, err = fs.Create(ctx, testOwner, docs, "removed", vfs.SetAttr{}, true)
	testLiveWant(t, "Create of the file to remove", err)
	testLiveWant(t, "Remove", fs.Remove(ctx, testOwner, docs, "removed"))

	// A second mount has nothing but what the bucket has.
	second := testLiveOpen(ctx, t, s, true)
	find := func(d vfs.Handle, name string, want vfs.Handle, kind vfs.FileType) vfs.Attr {
		t.Helper()
		h, attr, err := second.Lookup(ctx, testOwner, d, name)
		testLiveWant(t, fmt.Sprintf("Lookup of %q in a second mount", name), err)
		if !bytes.Equal(h, want) || attr.Type != kind {
			t.Errorf("Lookup of %q in a second mount = %x of the type %d, want %x of the type %d (ADR 0069 §3)", name, h, attr.Type, want, kind)
		}
		return attr
	}
	find(second.Root(), "docs", docs, vfs.TypeDir)
	if attr := find(second.Root(), "final", file, vfs.TypeReg); attr.Size != uint64(len(content)) {
		t.Errorf("the file has %d bytes in a second mount, want %d (ADR 0069 §3)", attr.Size, len(content))
	}
	find(docs, "link", link, vfs.TypeLnk)
	target, err := second.ReadLink(ctx, link)
	testLiveWant(t, "ReadLink in a second mount", err)
	if target != "../final" {
		t.Errorf("ReadLink in a second mount = %q, want %q (ADR 0069 §3)", target, "../final")
	}
	for _, name := range []string{"draft", "removed"} {
		if _, _, err := second.Lookup(ctx, testOwner, docs, name); err != vfs.ErrNoEnt {
			t.Errorf("Lookup of %q in a second mount = %s, want ErrNoEnt (ADR 0069 §8)", name, testLiveError(err))
		}
	}
	var got []byte
	for isEnd := false; !isEnd; {
		data, eof, err := second.Read(ctx, testOwner, file, uint64(len(got)), piece)
		testLiveWant(t, "Read in a second mount", err)
		if len(data) == 0 && !eof {
			t.Fatalf("Read at %d in a second mount gives no bytes and no eof (ADR 0069 §3)", len(got))
		}
		got, isEnd = append(got, data...), eof || len(got) > len(content)
	}
	if !bytes.Equal(got, content) {
		t.Errorf("the second mount reads %d bytes that differ from the %d written ones (ADR 0069 §3)", len(got), len(content))
	}

	testLiveWant(t, "Close of the second mount", testLiveEnd(second))
	testLiveWant(t, "Close of the first mount", testLiveEnd(fs))
}
