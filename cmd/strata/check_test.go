package main

// Clean-room tests for runCheck's handling of an endpoint without conditional
// writes, written without reading the implementation, from ADR 0021
// (docs/adr/0021-the-unconditional-root-write-needs-the-operators-opt-in.md)
// sections 2, 3 and 6 and Assumption 10, as revised on 2026-10-25: C1 to C3
// of section 6, and C4 and C1's last assertion, added on review.
//
// ADR 0021 section 2: runCheck(ctx, s, out, allowUnconditional). A
// conditional-write probe whose PutIfMatch answers store.ErrUnsupported, and
// every probe skipped after it, fails with required equal to
// !allowUnconditional, whichever of the three it is; every row keeps the name
// and detail it has at 247a276.
// Without the opt-in runCheck prints guidance that names
// --allow-unconditional-root after "It will not work correctly." and returns
// an error; with it the probes are optional, the summary is the existing
// caveat text, and it returns nil. An endpoint that honours conditional
// writes passes either way.
//
// Each case runs over its own *store.Local under t.TempDir(), since runCheck
// writes and deletes probe objects under strata-check/ (ADR 0021 section 6).
// The output is captured in a bytes.Buffer and asserted only by containment of
// the strings section 6 lists; the rest of it is not pinned.
//
// The command is "strata admin test-store", which was --check, since part K8 of
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md.
// The three tests at the end are of section 2 of that ADR: the row "list with
// prefix", that every probe object lies below strata-check/, and what the report
// says of objects that stay. That the flag reaches
// runCheck is in admin_command_test.go.
//
// Not covered here, on purpose: that the mount passes --allow-unconditional-root
// to bucketfs.Options, which mount_flags_test.go tests, and that runCheck's
// severity turns on store.ErrUnsupported from any of the three probes, with the
// probes skipped after it, and on nothing else, which ADR 0021 section 6 leaves
// to review.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"strata/internal/store"
)

// ck91Bound is how long a test waits for runCheck before it reports it as
// hung.
const ck91Bound = 30 * time.Second

// ck91FailRows are the three conditional-write probes' rows when they fail
// (ADR 0021 section 6, C1 and C2).
var ck91FailRows = []string{
	"[FAIL] conditional create (If-None-Match)",
	"[FAIL] conditional update (If-Match)",
	"[FAIL] stale If-Match is REJECTED",
}

// ck91NoCAS is ADR 0021 section 6's fake: a store.Store that passes every
// call through to a *store.Local and answers every PutIfMatch with
// store.ErrUnsupported without calling the inner store. It does not embed
// store.Store, so that every method it has is one written here.
type ck91NoCAS struct {
	inner *store.Local
}

var _ store.Store = (*ck91NoCAS)(nil)

func (s *ck91NoCAS) Get(ctx context.Context, key string) ([]byte, error) {
	return s.inner.Get(ctx, key)
}

func (s *ck91NoCAS) GetRange(ctx context.Context, key string, off int64, n int64) ([]byte, error) {
	return s.inner.GetRange(ctx, key, off, n)
}

func (s *ck91NoCAS) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	return s.inner.Head(ctx, key)
}

func (s *ck91NoCAS) Put(ctx context.Context, key string, data []byte) error {
	return s.inner.Put(ctx, key, data)
}

func (s *ck91NoCAS) Delete(ctx context.Context, key string) error {
	return s.inner.Delete(ctx, key)
}

func (s *ck91NoCAS) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	return s.inner.List(ctx, prefix, after, max)
}

// PutIfMatch answers store.ErrUnsupported, as an S3 endpoint does when it
// answers a conditional PUT with HTTP 501, without calling the inner store.
func (s *ck91NoCAS) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	return "", store.ErrUnsupported
}

func (s *ck91NoCAS) Name() string {
	return s.inner.Name()
}

func (s *ck91NoCAS) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	return s.inner.GetWithETag(ctx, key)
}

// ck91CreateOnly is C4's fake (ADR 0021 section 6): a store.Store over a
// *store.Local that passes every call through, except that it answers every
// PutIfMatch whose etag is not "" with store.ErrUnsupported without calling
// the inner store, and passes one whose etag is "" through: an endpoint that
// honours If-None-Match but answers If-Match 501, the Swift shape of ADR
// 0021's Context. Every other method is ck91NoCAS's pass-through.
type ck91CreateOnly struct {
	ck91NoCAS
}

var _ store.Store = (*ck91CreateOnly)(nil)

func (s *ck91CreateOnly) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	if etag != "" {
		return "", store.ErrUnsupported
	}
	return s.inner.PutIfMatch(ctx, key, data, etag)
}

// ck91Local makes a fresh local bucket under the test's temporary directory.
func ck91Local(t *testing.T) *store.Local {
	t.Helper()
	local, err := store.NewLocal(filepath.Join(t.TempDir(), "bucket"))
	if err != nil {
		t.Fatalf("setup: store.NewLocal: %v", err)
	}
	return local
}

// ck91Run runs runCheck(ctx, s, &out, allow) in its own goroutine, which
// recovers a panic, waits for it under ck91Bound, and returns what it wrote
// and its error. A hang or a panic fails the test.
func ck91Run(t *testing.T, s store.Store, allow bool) (string, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	var out bytes.Buffer
	done := make(chan struct{})
	var err error
	var panicked bool
	var pval any
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				panicked = true
				pval = r
			}
		}()
		err = runCheck(ctx, s, &out, allow)
	}()

	what := fmt.Sprintf("runCheck with allowUnconditional %v", allow)
	select {
	case <-done:
	case <-time.After(ck91Bound):
		t.Fatalf("%s has not returned after %v, so it is hung", what, ck91Bound)
	}
	if panicked {
		t.Fatalf("%s panicked with %v", what, pval)
	}
	return out.String(), err
}

// ck91Line returns the first line of out that contains marker, and whether
// there is one.
func ck91Line(out, marker string) (string, bool) {
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, marker) {
			return line, true
		}
	}
	return "", false
}

// ck91LineHolds requires the first line of out that contains marker to
// contain every string in want too.
func ck91LineHolds(t *testing.T, out, marker string, want []string, what, where string) {
	t.Helper()
	line, ok := ck91Line(out, marker)
	if !ok {
		t.Errorf("%s: the report has no line containing %q (%s). The report:\n%s", what, marker, where, out)
		return
	}
	for _, w := range want {
		if !strings.Contains(line, w) {
			t.Errorf("%s: the line %q does not contain %q: the row keeps the detail it has at 247a276 (%s). "+
				"The report:\n%s", what, line, w, where, out)
		}
	}
}

// ck91Contains requires out to contain every string in want.
func ck91Contains(t *testing.T, out string, want []string, what, where string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("%s: the report does not contain %q (%s). The report:\n%s", what, w, where, out)
		}
	}
}

// TestCheckRefusesAnEndpointWithoutConditionalWrites is C1 of ADR 0021
// section 6: on an endpoint that answers every conditional write
// store.ErrUnsupported, runCheck without the opt-in reports the three
// conditional-write probes as failed and required, says the endpoint will not
// work, names --allow-unconditional-root, and returns an error (ADR 0021
// section 2; section 3, the first case).
func TestCheckRefusesAnEndpointWithoutConditionalWrites(t *testing.T) {
	out, err := ck91Run(t, &ck91NoCAS{inner: ck91Local(t)}, false)
	what := "runCheck(ctx, fake, &out, false) on an endpoint without conditional writes"
	if err == nil {
		t.Errorf("%s = nil, want an error: without the opt-in the conditional-write probes are required, and "+
			"a required failure makes runCheck return an error (ADR 0021 section 2; section 6, C1). The "+
			"report:\n%s", what, out)
	}
	want := append(append([]string(nil), ck91FailRows...), "It will not work correctly.", "--allow-unconditional-root")
	ck91Contains(t, out, want, what, "ADR 0021 section 2; section 6, C1")
	for _, row := range ck91FailRows {
		ck91LineHolds(t, out, row, []string{"not supported by this endpoint"}, what,
			"ADR 0021 section 2, Assumption 10; section 6, C1, added on review")
	}
}

// TestCheckAllowsAnEndpointWithoutConditionalWritesWithTheOptIn is C2 of ADR
// 0021 section 6: on the same endpoint, runCheck with the opt-in reports the
// three conditional-write probes as failed but optional, prints the existing
// caveat text, and returns nil (ADR 0021 section 2; section 3, the second
// case).
func TestCheckAllowsAnEndpointWithoutConditionalWritesWithTheOptIn(t *testing.T) {
	out, err := ck91Run(t, &ck91NoCAS{inner: ck91Local(t)}, true)
	what := "runCheck(ctx, fake, &out, true) on an endpoint without conditional writes"
	if err != nil {
		t.Errorf("%s = %v, want nil: with the opt-in the conditional-write probes are optional, and the "+
			"summary is the caveat text with a nil return (ADR 0021 section 2; section 6, C2). The report:\n%s",
			what, err, out)
	}
	want := append(append([]string(nil), ck91FailRows...), "with the caveats noted above", "Run exactly one mount per bucket.")
	ck91Contains(t, out, want, what, "ADR 0021 section 2; section 6, C2")
}

// TestCheckPassesAnEndpointWithConditionalWritesEitherWay is C3 of ADR 0021
// section 6: on a plain *store.Local, whose PutIfMatch honours its condition
// and never answers store.ErrUnsupported, runCheck passes with the opt-in and
// without it: it returns nil, says the endpoint supports everything strata
// needs, and reports no failed probe (ADR 0021 section 2; section 3, a local
// directory).
func TestCheckPassesAnEndpointWithConditionalWritesEitherWay(t *testing.T) {
	for _, allow := range []bool{false, true} {
		t.Run(fmt.Sprintf("allowUnconditional=%v", allow), func(t *testing.T) {
			out, err := ck91Run(t, ck91Local(t), allow)
			what := fmt.Sprintf("runCheck(ctx, local, &out, %v) on a plain *store.Local", allow)
			if err != nil {
				t.Errorf("%s = %v, want nil: the endpoint honours conditional writes (ADR 0021 section 2; "+
					"section 6, C3). The report:\n%s", what, err, out)
			}
			ck91Contains(t, out, []string{"This endpoint supports everything strata needs."}, what,
				"ADR 0021 section 2; section 6, C3")
			if strings.Contains(out, "[FAIL]") {
				t.Errorf("%s: the report contains %q, want no failed probe (ADR 0021 section 6, C3). The "+
					"report:\n%s", what, "[FAIL]", out)
			}
		})
	}
}

// TestCheckRefusesAnEndpointHonouringOnlyIfNoneMatch is C4 of ADR 0021
// section 6, added on review: runCheck's severity turns on a 501 from any
// conditional-write probe, not only the first, and so does every probe
// skipped after it (ADR 0021 section 2; Assumption 10). On an endpoint that
// honours If-None-Match but answers If-Match 501, the create probe passes,
// the update probe fails with today's detail, and the stale probe fails as
// skipped. Without the opt-in runCheck says the endpoint will not work,
// names --allow-unconditional-root, and returns an error, as the mount there
// creates the filesystem and then commits nothing (section 3, the second
// case); with it runCheck prints the caveat text and returns nil. Each call
// runs over its own *store.Local.
//
// At 53abeb7 the rows read the same, and the first call returns nil with
// "with the caveats noted above" in its output.
func TestCheckRefusesAnEndpointHonouringOnlyIfNoneMatch(t *testing.T) {
	const (
		okCreate  = "[ok  ] conditional create (If-None-Match)"
		failUpd   = "[FAIL] conditional update (If-Match)"
		failStale = "[FAIL] stale If-Match is REJECTED"
	)
	checkRows := func(t *testing.T, out, what, where string) {
		t.Helper()
		ck91Contains(t, out, []string{okCreate}, what, where)
		ck91LineHolds(t, out, failUpd, []string{"failed with a correct ETag", "not supported"}, what, where)
		ck91LineHolds(t, out, failStale, []string{"skipped"}, what, where)
	}

	t.Run("allowUnconditional=false", func(t *testing.T) {
		out, err := ck91Run(t, &ck91CreateOnly{ck91NoCAS{inner: ck91Local(t)}}, false)
		what := "runCheck(ctx, fake, &out, false) on an endpoint that honours only If-None-Match"
		where := "ADR 0021 section 2, Assumption 10; section 6, C4"
		if err == nil {
			t.Errorf("%s = nil, want an error: without the opt-in a probe answered store.ErrUnsupported is "+
				"required, whichever of the three it is, and so is every probe skipped after it (%s). The "+
				"report:\n%s", what, where, out)
		}
		checkRows(t, out, what, where)
		ck91Contains(t, out, []string{"It will not work correctly.", "--allow-unconditional-root"}, what, where)
	})

	t.Run("allowUnconditional=true", func(t *testing.T) {
		out, err := ck91Run(t, &ck91CreateOnly{ck91NoCAS{inner: ck91Local(t)}}, true)
		what := "runCheck(ctx, fake, &out, true) on an endpoint that honours only If-None-Match"
		where := "ADR 0021 section 2; section 6, C4"
		if err != nil {
			t.Errorf("%s = %v, want nil: with the opt-in the conditional-write probes are optional (%s). The "+
				"report:\n%s", what, err, where, out)
		}
		checkRows(t, out, what, where)
		ck91Contains(t, out, []string{"with the caveats noted above", "Run exactly one mount per bucket."}, what,
			where)
	})
}

// TestCheckSaysWhatComparesTheListing pins the one text that ADR 0070 section 2
// changes in the rows of the report.
func TestCheckSaysWhatComparesTheListing(t *testing.T) {
	out, err := ck91Run(t, ck91Local(t), false)
	if err != nil {
		t.Errorf("runCheck of a plain *store.Local = %v, want nil. The report:\n%s", err, out)
	}
	want := fmt.Sprintf("  [ok  ] %-34s %s", "list with prefix", "strata admin check compares what it lists with what the files name")
	if got, _ := ck91Line(out, "list with prefix"); got != want {
		t.Errorf("the row of the listing\n  got  %q\n  want %q\n(ADR 0070 section 2). The report:\n%s", got, want, out)
	}
}

// ck70Keys is a store that notes the key of each write and each removal, whether it
// succeeds or not, and the prefix of each listing.
type ck70Keys struct {
	store.Store
	writes, deletes, lists []string
}

func (s *ck70Keys) Put(ctx context.Context, key string, data []byte) error {
	s.writes = append(s.writes, key)
	return s.Store.Put(ctx, key, data)
}

func (s *ck70Keys) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	s.writes = append(s.writes, key)
	return s.Store.PutIfMatch(ctx, key, data, etag)
}

func (s *ck70Keys) Delete(ctx context.Context, key string) error {
	s.deletes = append(s.deletes, key)
	return s.Store.Delete(ctx, key)
}

func (s *ck70Keys) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	s.lists = append(s.lists, prefix)
	return s.Store.List(ctx, prefix, after, max)
}

// TestCheckStaysBelowItsPrefix pins ADR 0070 sections 2 and 10, and ADR 0069 section
// 25: everything that runCheck writes, deletes or lists lies below strata-check/. The
// command also runs on a bucket that holds a filesystem, whose objects are elsewhere.
func TestCheckStaysBelowItsPrefix(t *testing.T) {
	const (
		ref    = "ADR 0070 sections 2 and 10; ADR 0069 section 25"
		prefix = "strata-check/"
	)
	for _, tc := range []struct {
		name  string
		noCAS bool // the store has no conditional writes, so a required probe fails
	}{
		{"every probe succeeds", false},
		{"a required probe fails", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := ck91Local(t)
			s := &ck70Keys{Store: local}
			if tc.noCAS {
				s.Store = &ck91NoCAS{inner: local}
			}
			out, err := ck91Run(t, s, false)
			if (err != nil) != tc.noCAS {
				t.Errorf("runCheck = %v, want an error: %v (ADR 0021 section 2). The report:\n%s", err, tc.noCAS, out)
			}
			for _, calls := range []struct {
				what string
				keys []string
			}{
				{"wrote", s.writes},
				{"deleted", s.deletes},
				{"listed", s.lists},
			} {
				if len(calls.keys) == 0 {
					t.Errorf("runCheck %s nothing, want at least one call, or this test proves nothing (%s). The report:\n%s", calls.what, ref, out)
				}
				for _, key := range calls.keys {
					if !strings.HasPrefix(key, prefix) {
						t.Errorf("runCheck %s %q, want only what begins with %q (%s)", calls.what, key, prefix, ref)
					}
				}
			}
		})
	}
}

// ck70Leftover is the last line of a report whose probe objects could not all be
// removed (ADR 0070 section 2).
const ck70Leftover = "Some probe objects could not be removed. Delete everything under strata-check/ before you create a filesystem here."

// ck70Store is a store whose requests can fail at the end of runCheck. In a run
// on a working store, the listing probe makes the first List, and the probe
// "delete" makes the first Delete. Every later call is of the removal at the end.
// Before the second List it stores two objects more under the prefix of that List,
// so that there are always several to remove.
type ck70Store struct {
	store.Store
	failList   bool             // the second List fails
	failDelete func(n int) bool // whether the removal n fails, counted from 1; nil for none

	lists, deletes int
	failed         []string // the keys whose removal failed
}

func (s *ck70Store) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	if s.lists++; s.lists == 2 {
		if s.failList {
			return nil, errors.New("injected list failure")
		}
		for _, name := range []string{"/one-more", "/and-another"} {
			if err := s.Store.Put(ctx, strings.TrimSuffix(prefix, "/")+name, []byte("x")); err != nil {
				return nil, err
			}
		}
	}
	return s.Store.List(ctx, prefix, after, max)
}

func (s *ck70Store) Delete(ctx context.Context, key string) error {
	if s.deletes++; s.deletes > 1 && s.failDelete != nil && s.failDelete(s.deletes-1) {
		s.failed = append(s.failed, key)
		return errors.New("injected delete failure")
	}
	return s.Store.Delete(ctx, key)
}

// TestCheckSaysWhatItLeavesBehind pins ADR 0070 section 2: if the listing at the
// end or a removal fails, the report says so once, in its last line. The result
// is that of the probes, and one failed removal does not stop the others.
func TestCheckSaysWhatItLeavesBehind(t *testing.T) {
	const ref = "ADR 0070 section 2"
	all := func(int) bool { return true }
	for _, tc := range []struct {
		name       string
		noCAS      bool // the store has no conditional writes, so a required probe fails
		failList   bool
		failDelete func(n int) bool
		leaves     bool
	}{
		{"everything is removed", false, false, nil, false},
		{"everything is removed, and a required probe failed", true, false, nil, false},
		{"the listing fails", false, true, nil, true},
		{"the listing fails, and a required probe failed", true, true, nil, true},
		{"the first removal fails", false, false, func(n int) bool { return n == 1 }, true},
		{"the second removal fails", false, false, func(n int) bool { return n == 2 }, true},
		{"every removal fails", false, false, all, true},
		{"every removal fails, and a required probe failed", true, false, all, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := ck91Local(t)
			s := &ck70Store{Store: local, failList: tc.failList, failDelete: tc.failDelete}
			if tc.noCAS {
				s.Store = &ck91NoCAS{inner: local}
			}
			out, err := ck91Run(t, s, false)
			if (err != nil) != tc.noCAS {
				t.Errorf("runCheck = %v, want an error: %v, since only the probes decide (%s). The report:\n%s", err, tc.noCAS, ref, out)
			}
			if s.lists < 2 {
				t.Fatalf("runCheck listed %d times, want a listing at the end too (%s). The report:\n%s", s.lists, ref, out)
			}

			want := 0
			if tc.leaves {
				want = 1
				if !strings.HasSuffix(out, "\n"+ck70Leftover+"\n") {
					t.Errorf("the report does not end with the line\n  %s\n(%s). It is:\n%s", ck70Leftover, ref, out)
				}
			}
			if n := strings.Count(out, "could not be removed"); n != want {
				t.Errorf("the report says %d times that objects could not be removed, want %d (%s). It is:\n%s", n, want, ref, out)
			}
			if tc.failList {
				return
			}

			left, lerr := local.List(t.Context(), "", "", 1000)
			if lerr != nil {
				t.Fatalf("listing the bucket after the run: %v", lerr)
			}
			for _, o := range left {
				if !slices.Contains(s.failed, o.Key) {
					t.Errorf("%q is still in the bucket, and its removal did not fail, want it removed (%s). The report:\n%s", o.Key, ref, out)
				}
			}
			if tc.leaves && len(s.failed) == 0 {
				t.Errorf("runCheck tried to remove nothing at the end, want every probe object removed (%s). The report:\n%s", ref, out)
			}
		})
	}
}
