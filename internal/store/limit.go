package store

// How much a read accepts. The bytes of an object are the choice of whoever can
// write the bucket, or answers for it, so a caller that knows how long an
// object can be says so, and a longer one is refused before it fills memory.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
)

// maxBytesKey is the context key of the limit that WithMaxBytes sets.
type maxBytesKey struct{}

// WithMaxBytes returns a context with which Get and GetWithETag refuse an object
// of more than n bytes, with an error that wraps a *TooLargeError. 0 allows only
// an empty object. A limit set later replaces the earlier one.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
func WithMaxBytes(ctx context.Context, n int64) context.Context {
	return context.WithValue(ctx, maxBytesKey{}, n)
}

// MaxBytes returns the limit that ctx carries, and false if it carries none.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
func MaxBytes(ctx context.Context) (n int64, ok bool) {
	n, ok = ctx.Value(maxBytesKey{}).(int64)
	return n, ok
}

// TooLargeError is what a read returns for an object that is longer than its
// limit.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
type TooLargeError struct {
	Size int64 // the object's length, or the least that it can be if the server did not say
	Max  int64 // the limit
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("at least %d bytes, which is more than the %d allowed", e.Size, e.Max)
}

// readWithin reads r to its end, and returns a *TooLargeError if that is more
// than limit bytes. It reads at most one byte more than limit.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
func readWithin(r io.Reader, limit int64) ([]byte, error) {
	// limit + 1 would overflow, and no object is longer.
	if limit == math.MaxInt64 {
		return io.ReadAll(r)
	}
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, &TooLargeError{Size: limit + 1, Max: limit}
	}
	return data, nil
}

// isTooLarge reports whether err is or wraps a *TooLargeError.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
func isTooLarge(err error) bool {
	var tooLarge *TooLargeError
	return errors.As(err, &tooLarge)
}
