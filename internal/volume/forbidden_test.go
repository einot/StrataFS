package volume_test

// Tests of the hint of ADR 0069 §20: after a 403 of the store, the texts of ADR 0067 §7 for
// a read and for a listing that fails name the permissions that strata needs.

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"strata/internal/store"
)

// forbiddenHint follows the error of the store, if that matches store.ErrForbidden.
const forbiddenHint = "; the keys may be wrong or lack a permission: strata needs s3:GetObject and s3:ListBucket, and s3:PutObject to write"

var (
	errStoreForbidden = fmt.Errorf("the fake store says 403: %w", store.ErrForbidden)

	// errOnlySays403 has the text of a 403, and matches nothing.
	errOnlySays403 = errors.New("403 Forbidden")
)

// TestOpenGivesTheForbiddenHint covers ADR 0069 §20 for Open: each request in turn gets a
// 403. No request follows it.
func TestOpenGivesTheForbiddenHint(t *testing.T) {
	for _, c := range chains() {
		t.Run(c.what, func(t *testing.T) {
			each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
				for n, req := range c.requests {
					until := c.requests[:n+1]

					f := newFilesystem(t, encrypted)
					c.set(f)
					f.store.scriptRead(n, readScript{err: errStoreForbidden})
					f.wantRefused(f.ctx, req+" gives 403", m, unreadable(req, errStoreForbidden)+forbiddenHint,
						is(errStoreForbidden, store.ErrForbidden), until...)

					f = newFilesystem(t, encrypted)
					c.set(f)
					f.store.scriptRead(n, readScript{err: errOnlySays403})
					f.wantRefused(f.ctx, req+" gives an error that only says 403", m, unreadable(req, errOnlySays403), is(errOnlySays403), until...)

					if objectOf(req) != "" {
						continue
					}
					f = newFilesystem(t, encrypted)
					c.set(f)
					f.store.scriptRead(n, readScript{err: err404})
					f.wantRefused(f.ctx, req+" gives not found", m, theName+listNotFoundText, is(store.ErrNotFound), until...)
				}
			})
		})
	}
}

// TestJudgeGivesTheForbiddenHint covers ADR 0069 §20 for JudgeCreation, also for the fetch of
// a start block.
func TestJudgeGivesTheForbiddenHint(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		for _, chain := range creationChains {
			for n := 0; ; n++ {
				f := newFilesystem(t, encrypted)
				requests := chain.set(f)
				if n == len(requests) {
					break
				}
				what, req := fmt.Sprintf("%s, request %d", chain.what, n+1), requests[n]
				f.store.scriptRead(n, readScript{err: errStoreForbidden})
				f.try(what+" gives 403", resume).refused(failedText(t, req, errStoreForbidden)+forbiddenHint,
					is(errStoreForbidden, store.ErrForbidden), requests[:n+1]...)

				f = newFilesystem(t, encrypted)
				requests = chain.set(f)
				req = requests[n]
				f.store.scriptRead(n, readScript{err: errOnlySays403})
				f.try(what+" gives an error that only says 403", resume).
					refused(failedText(t, req, errOnlySays403), is(errOnlySays403), requests[:n+1]...)

				if !strings.HasPrefix(req, verbList+" ") {
					continue
				}
				f = newFilesystem(t, encrypted)
				requests = chain.set(f)
				f.store.scriptRead(n, readScript{err: err404})
				f.try(what+" gives not found", resume).refused(listNotFoundText, is(store.ErrNotFound), requests[:n+1]...)
			}
		}
	})
}

// TestRefreshLogsTheForbiddenHint covers ADR 0069 §20 for a read-only mount that runs:
// wantKept compares err of the log record with the error, whose whole text is given here.
func TestRefreshLogsTheForbiddenHint(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		ours := f.info(5)
		f.put(ours)
		v := f.mustOpen(m)
		f.wantLog("Open")
		payload := f.put(f.info(6))
		f.store.scriptRead(0, readScript{err: errStoreForbidden})
		f.wantKept(f.ctx, "a 403 for fsinfo", v, unreadable(reqFsinfo, errStoreForbidden)+forbiddenHint,
			is(errStoreForbidden, store.ErrForbidden), notUsed(ours))
		f.wantMove("the next read", v, payload)
	})
}
