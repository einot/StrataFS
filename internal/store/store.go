// Package store abstracts the object storage that holds the filesystem. Two
// backends exist: a real S3 client and a local directory backend used for
// tests and for running the demo without cloud credentials.
package store

import (
	"context"
	"errors"
)

var (
	// ErrNotFound means the key does not exist.
	ErrNotFound = errors.New("store: object not found")
	// ErrPrecondition means a conditional write lost the race: the object was
	// modified by someone else. This is what makes the root-pointer swap safe.
	ErrPrecondition = errors.New("store: precondition failed")
	// ErrUnsupported means the backend cannot do conditional writes at all.
	ErrUnsupported = errors.New("store: operation not supported by backend")
	// ErrForbidden means the server refused the request with HTTP status 403. The
	// cause can be a wrong key, a missing permission or a wrong clock. S3 also
	// answers so for a missing object if the caller may not list the bucket.
	//
	// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §20
	ErrForbidden = errors.New("store: access denied")
)

// ObjectInfo describes one listed object.
type ObjectInfo struct {
	Key  string
	Size int64
	ETag string
}

// Store is a minimal object store: the five verbs strata actually needs.
//
// Implementations must be safe for concurrent use.
type Store interface {
	// Get returns the whole object. A backend obeys WithMaxBytes: it refuses an
	// object above the limit with an error that wraps a *TooLargeError.
	//
	// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
	Get(ctx context.Context, key string) ([]byte, error)
	// GetRange returns bytes [off, off+n). Backends map this to an HTTP Range
	// request so reading one chunk never transfers the whole object.
	GetRange(ctx context.Context, key string, off int64, n int64) ([]byte, error)
	// Head returns size and ETag without transferring the body.
	Head(ctx context.Context, key string) (ObjectInfo, error)
	// Put writes an object unconditionally.
	Put(ctx context.Context, key string, data []byte) error
	// Delete removes an object. Deleting a missing key is not an error.
	Delete(ctx context.Context, key string) error
	// List returns the objects whose keys begin with prefix and sort after
	// after, in ascending byte order of key: the first max of them when max
	// is positive, and all of them otherwise. It returns fewer than max only
	// when fewer exist, so an empty slice with a nil error means that no key
	// under prefix sorts after after. A backend whose server answers a
	// listing in pages follows the pages until it holds max objects or the
	// server says the listing has ended; a listing it cannot complete is an
	// error, never a shorter result. So is a listing that holds a key that was
	// not asked for, one that does not begin with prefix or does not sort after
	// after: a caller may delete what is listed. With a non-nil error the
	// returned slice is empty.
	//
	// Spec: docs/adr/0039-a-filesystem-is-created-only-in-an-empty-bucket.md §10
	// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §1
	List(ctx context.Context, prefix, after string, max int) ([]ObjectInfo, error)

	// PutIfMatch writes only if the object's current ETag equals etag. An empty
	// etag means "only if the object does not exist" (If-None-Match: *).
	// Returns ErrPrecondition if the condition fails.
	PutIfMatch(ctx context.Context, key string, data []byte, etag string) (newETag string, err error)

	// Name identifies the backend in logs and errors.
	Name() string

	// GetWithETag returns the whole object together with the ETag of the body it
	// returns, both taken from one response, so that the pair is consistent
	// however the object is being replaced meanwhile: the ETag is the one a later
	// PutIfMatch of the key compares against for exactly this body. A missing key
	// is ErrNotFound. A backend that gives no ETag returns "" and no error. It
	// obeys WithMaxBytes as Get does.
	//
	// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
	GetWithETag(ctx context.Context, key string) (data []byte, etag string, err error)
}

// Reader is the part of Store that reads. Every Store is one.
//
// Code that takes a Reader cannot write: a write does not compile.
//
// Spec: docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §3, §7
type Reader interface {
	Get(ctx context.Context, key string) ([]byte, error)
	Head(ctx context.Context, key string) (ObjectInfo, error)
	List(ctx context.Context, prefix, after string, max int) ([]ObjectInfo, error)
}

// ReadOnly wraps a Store and rejects every mutation. A filesystem opened
// through this can be inspected or recovered with no risk of modifying the
// bucket, because the refusal sits below the filesystem rather than relying on
// every write path remembering to check a flag.
type ReadOnly struct{ Store }

// TLA+: docs/tla/CommitProtocol.tla PutSnapshot, FallbackPut
func (r ReadOnly) Put(ctx context.Context, key string, data []byte) error {
	return ErrUnsupported
}
func (r ReadOnly) Delete(ctx context.Context, key string) error { return ErrUnsupported }

// TLA+: docs/tla/CommitProtocol.tla SwapUnsupported
func (r ReadOnly) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	return "", ErrUnsupported
}
func (r ReadOnly) Name() string { return r.Store.Name() + " (read-only)" }
