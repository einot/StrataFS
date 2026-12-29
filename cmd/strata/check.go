package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"strata/internal/store"
)

// probesStay is the last line of a report whose probe objects could not all be
// removed. strata admin create refuses a bucket that holds one (ADR 0070 §2).
const probesStay = "Some probe objects could not be removed. Delete everything under strata-check/ before you create a filesystem here."

// runCheck is strata admin test-store after its flags were read: it probes an
// endpoint for the behaviour strata depends on and prints a report. It exists because "S3-compatible" is a spectrum: on-premise and
// third-party implementations vary most in exactly the places this filesystem
// is most sensitive to, and reading vendor documentation is a poor substitute
// for asking the cluster in front of you.
//
// Everything it writes is removed before it returns, unless the endpoint fails to
// list or to delete it, which the last line of the report then says.
//
// allowUnconditional is --allow-unconditional-root, so that the report and the
// exit status say what a mount with the same flags would do on this endpoint
// (ADR 0021 §2).
//
// A detail can hold text that the server chose, in an error or an ETag, so it
// is escaped where the row is printed.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §6;
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §2
func runCheck(ctx context.Context, s store.Store, out io.Writer, allowUnconditional bool) error {
	prefix := fmt.Sprintf("strata-check/%d/", time.Now().UnixNano())
	var results []result
	defer func() {
		if !cleanup(ctx, s, prefix) {
			fmt.Fprintln(out, probesStay)
		}
	}()

	fmt.Fprintf(out, "probing %s\n\n", s.Name())

	results = append(results,
		checkRoundTrip(ctx, s, prefix),
		checkAwkwardKeys(ctx, s, prefix),
		checkRange(ctx, s, prefix),
		checkHeadETag(ctx, s, prefix),
		checkMissingIsNotFound(ctx, s, prefix),
		checkList(ctx, s, prefix),
		checkDelete(ctx, s, prefix),
	)
	cond := checkConditionalWrites(ctx, s, prefix, allowUnconditional)
	results = append(results, cond...)

	var condRequired bool
	for _, r := range cond {
		if !r.ok && r.required {
			condRequired = true
		}
	}

	var failed, required int
	for _, r := range results {
		mark := "ok  "
		if !r.ok {
			mark = "FAIL"
			failed++
			if r.required {
				required++
			}
		}
		fmt.Fprintf(out, "  [%s] %-34s %s\n", mark, r.name, escapeText(r.detail))
	}

	fmt.Fprintln(out)
	switch {
	case failed == 0:
		fmt.Fprintln(out, "This endpoint supports everything strata needs.")
		return nil
	case required > 0:
		fmt.Fprintln(out, "This endpoint is missing behaviour strata requires. It will not work correctly.")
		if condRequired {
			fmt.Fprintln(out, "Without conditional writes strata cannot detect a second writer, so it refuses")
			fmt.Fprintln(out, "to commit here rather than overwrite another mount's commits unseen. To run on")
			fmt.Fprintln(out, "this endpoint anyway, guarantee a single writer yourself and pass")
			fmt.Fprintln(out, "--allow-unconditional-root.")
		}
		return errors.New("endpoint failed a required check")
	default:
		fmt.Fprintln(out, "This endpoint works, with the caveats noted above.")
		fmt.Fprintln(out, "Without conditional writes strata cannot detect a second writer:")
		fmt.Fprintln(out, "two mounts of the same bucket will silently overwrite each other.")
		fmt.Fprintln(out, "Run exactly one mount per bucket.")
		return nil
	}
}

type result struct {
	name     string
	ok       bool
	required bool
	detail   string
}

func pass(name, detail string) result {
	return result{name: name, ok: true, required: true, detail: detail}
}

func fail(name string, required bool, format string, args ...any) result {
	return result{name: name, ok: false, required: required, detail: fmt.Sprintf(format, args...)}
}

func checkRoundTrip(ctx context.Context, s store.Store, prefix string) result {
	const name = "put and get"
	key := prefix + "roundtrip"
	want := []byte("strata compatibility probe")
	if err := s.Put(ctx, key, want); err != nil {
		return fail(name, true, "put failed: %v", err)
	}
	got, err := s.Get(ctx, key)
	if err != nil {
		return fail(name, true, "get failed: %v", err)
	}
	if !bytes.Equal(got, want) {
		return fail(name, true, "returned %d bytes, wrote %d", len(got), len(want))
	}
	return pass(name, "objects round-trip intact")
}

func checkAwkwardKeys(ctx context.Context, s store.Store, prefix string) result {
	const name = "keys needing escaping"
	// Percent-encoding in the canonical URI is the usual cause of signature
	// mismatches against a non-AWS implementation.
	for _, n := range []string{"with space.txt", "plus+sign", "unicode-ünïcödé", "parens(1)"} {
		key := prefix + n
		if err := s.Put(ctx, key, []byte(n)); err != nil {
			return fail(name, true, "put %q failed: %v", n, err)
		}
		got, err := s.Get(ctx, key)
		if err != nil {
			return fail(name, true, "get %q failed: %v", n, err)
		}
		if string(got) != n {
			return fail(name, true, "%q round-tripped incorrectly", n)
		}
	}
	return pass(name, "signing handles spaces and non-ASCII")
}

func checkRange(ctx context.Context, s store.Store, prefix string) result {
	const name = "ranged reads"
	key := prefix + "range"
	if err := s.Put(ctx, key, []byte("0123456789abcdefghij")); err != nil {
		return fail(name, true, "put failed: %v", err)
	}
	got, err := s.GetRange(ctx, key, 5, 5)
	if err != nil {
		return fail(name, true, "range get failed: %v", err)
	}
	if string(got) != "56789" {
		return fail(name, true, "returned %q, want %q", got, "56789")
	}
	return pass(name, "partial reads work; chunks fetch individually")
}

func checkHeadETag(ctx context.Context, s store.Store, prefix string) result {
	const name = "head returns an etag"
	key := prefix + "head"
	if err := s.Put(ctx, key, []byte("abcdef")); err != nil {
		return fail(name, true, "put failed: %v", err)
	}
	info, err := s.Head(ctx, key)
	if err != nil {
		return fail(name, true, "head failed: %v", err)
	}
	if info.Size != 6 {
		return fail(name, true, "reported size %d, want 6", info.Size)
	}
	if info.ETag == "" {
		return fail(name, true, "no ETag returned; conditional writes cannot work")
	}
	return pass(name, "etag "+short(info.ETag))
}

func checkMissingIsNotFound(ctx context.Context, s store.Store, prefix string) result {
	const name = "missing key reports 404"
	if _, err := s.Get(ctx, prefix+"definitely-absent"); !errors.Is(err, store.ErrNotFound) {
		return fail(name, true, "got %v, want a not-found error", err)
	}
	return pass(name, "absent objects are distinguishable")
}

func checkList(ctx context.Context, s store.Store, prefix string) result {
	const name = "list with prefix"
	lp := prefix + "list/"
	for _, n := range []string{"a", "b", "c"} {
		if err := s.Put(ctx, lp+n, []byte(n)); err != nil {
			return fail(name, true, "put failed: %v", err)
		}
	}
	objs, err := s.List(ctx, lp, "", 100)
	if err != nil {
		return fail(name, true, "list failed: %v", err)
	}
	if len(objs) != 3 {
		return fail(name, true, "returned %d objects, want 3", len(objs))
	}
	return pass(name, "strata admin check compares what it lists with what the files name")
}

func checkDelete(ctx context.Context, s store.Store, prefix string) result {
	const name = "delete"
	key := prefix + "doomed"
	if err := s.Put(ctx, key, []byte("x")); err != nil {
		return fail(name, true, "put failed: %v", err)
	}
	if err := s.Delete(ctx, key); err != nil {
		return fail(name, true, "delete failed: %v", err)
	}
	if _, err := s.Get(ctx, key); !errors.Is(err, store.ErrNotFound) {
		return fail(name, true, "object still readable after delete")
	}
	return pass(name, "objects can be reclaimed")
}

// checkConditionalWrites probes the compare-and-swap that makes a commit
// atomic. A probe the endpoint answers as unsupported fails as required,
// whichever of the three it is, and so does every probe skipped after it,
// since a mount there refuses to commit, unless allowUnconditional says the
// operator allowed the unconditional write; then they are optional, but losing
// them means losing all protection against a second mount of the same bucket
// (ADR 0021 §1, §2). Only the severity turns on that: every row reads as it
// did, and every other outcome keeps the severity it had before.
func checkConditionalWrites(ctx context.Context, s store.Store, prefix string, allowUnconditional bool) []result {
	const (
		nCreate = "conditional create (If-None-Match)"
		nUpdate = "conditional update (If-Match)"
		nReject = "stale If-Match is REJECTED"
	)
	key := prefix + "cas"

	etag, err := s.PutIfMatch(ctx, key, []byte(`{"epoch":1}`), "")
	if err != nil {
		if errors.Is(err, store.ErrUnsupported) {
			required := !allowUnconditional
			return []result{
				fail(nCreate, required, "not supported by this endpoint"),
				fail(nUpdate, required, "not supported by this endpoint"),
				fail(nReject, required, "not supported by this endpoint"),
			}
		}
		return []result{
			fail(nCreate, false, "failed: %v", err),
			fail(nUpdate, false, "skipped"),
			fail(nReject, false, "skipped"),
		}
	}
	out := []result{pass(nCreate, "create-if-absent honoured")}

	if etag == "" {
		info, herr := s.Head(ctx, key)
		if herr != nil {
			return append(out, fail(nUpdate, false, "head failed: %v", herr), fail(nReject, false, "skipped"))
		}
		etag = info.ETag
	}

	if _, err := s.PutIfMatch(ctx, key, []byte(`{"epoch":2}`), etag); err != nil {
		required := errors.Is(err, store.ErrUnsupported) && !allowUnconditional
		return append(out, fail(nUpdate, required, "failed with a correct ETag: %v", err), fail(nReject, required, "skipped"))
	}
	out = append(out, pass(nUpdate, "update with the current etag succeeds"))

	// The one that actually matters: a write conditioned on a superseded ETag
	// must be refused. An endpoint that accepts it will silently let two mounts
	// overwrite each other's commits.
	_, err = s.PutIfMatch(ctx, key, []byte(`{"epoch":3}`), etag)
	switch {
	case errors.Is(err, store.ErrPrecondition):
		out = append(out, pass(nReject, "a second writer is detected, not silently lost"))
	case err == nil:
		out = append(out, fail(nReject, false, "ACCEPTED a stale ETag; concurrent mounts are unsafe"))
	case errors.Is(err, store.ErrUnsupported):
		out = append(out, fail(nReject, !allowUnconditional, "failed with an unexpected error: %v", err))
	default:
		out = append(out, fail(nReject, false, "failed with an unexpected error: %v", err))
	}
	return out
}

// cleanup deletes the probe objects, those whose keys begin with prefix. It
// checks that itself, so that a backend that lists other keys does not have
// them deleted. It returns false if the listing or a delete failed, and tries
// every delete whatever became of the others.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §1;
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §2
func cleanup(ctx context.Context, s store.Store, prefix string) (removed bool) {
	objs, err := s.List(ctx, prefix, "", 1000)
	if err != nil {
		return false
	}
	removed = true
	for _, o := range objs {
		if !strings.HasPrefix(o.Key, prefix) {
			continue
		}
		if err := s.Delete(ctx, o.Key); err != nil {
			removed = false
		}
	}
	return removed
}

// short returns s, cut to its first 12 characters and "..." if it has more. A
// byte that is not UTF-8 counts as one character and is kept as it is. The
// result is not escaped yet: whoever prints it does that.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §6
func short(s string) string {
	n := 0
	for i := range s {
		if n == 12 {
			return s[:i] + "..."
		}
		n++
	}
	return s
}
