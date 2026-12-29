package inspect

// How a block is fetched: at most twice, and what counts then.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §6

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/seal"
	"strata/internal/tree"
)

// The limits of a row of fetches that stay unchecked for an error of the store. One object
// that the store cannot give must not end the run, however many places name it, so the first
// limit counts different blocks. The second ends a run in which nothing else is fetched. It
// is above the 1,638 chunks that one node can name.
const (
	maxFailures = 64   // different blocks
	maxSilent   = 2048 // fetches, whatever they fetch
)

// reply is what one fetch said.
type reply uint8

const (
	replyFinal   reply = iota + 1 // the store has answered, and no second fetch is needed
	replyDamaged                  // the store has answered, with other bytes
	replyFailed                   // an error of the store
	replyNone                     // the fetch says nothing about the store: ctx has ended, or strata has a fault
)

// replyOf is for an error of the block layer.
func replyOf(err *block.Error) reply {
	switch {
	case errors.Is(err, block.ErrFault), errors.Is(err, block.ErrInvalid), errors.Is(err, block.ErrClosed):
		return replyNone
	case errors.Is(err, block.ErrMissing), errors.Is(err, seal.ErrNewer):
		return replyFinal
	case errors.Is(err, block.ErrDamaged):
		return replyDamaged
	}
	return replyFailed
}

// fetcher is tree.Blocks with the table of fetches of ADR 0070 §6. It returns the
// *block.Error itself, because a walk tells a fault of a block by that type. Several
// fetchers can share one layer, and each counts the failures on its own.
type fetcher struct {
	layer *block.Layer

	// The row since the last answer. Once it has reached a limit, it does not change.
	mu     sync.Mutex
	failed map[block.Ref]struct{} // the different blocks in it, at most maxFailures
	inRow  int                    // fetches in it
	last   error                  // of the last fetch in it
}

var _ tree.Blocks = (*fetcher)(nil)

func (f *fetcher) Name(k seal.Kind, plaintext []byte) (block.Ref, error) {
	return f.layer.Name(k, plaintext)
}

func (f *fetcher) Fetch(ctx context.Context, ref block.Ref) ([]byte, error) {
	plaintext, first, err := f.try(ctx, ref)
	if first == replyFinal || first == replyNone {
		return plaintext, err
	}
	plaintext, second, again := f.try(ctx, ref)
	if second == replyFinal || second == replyNone {
		return plaintext, again
	}
	if second == replyFailed {
		f.addFailure(ref, again)
	}
	if first == replyDamaged {
		return nil, again
	}
	return nil, err
}

// try is one fetch. An answer of any sort ends a row of failures.
func (f *fetcher) try(ctx context.Context, ref block.Ref) ([]byte, reply, error) {
	plaintext, err := f.layer.Fetch(ctx, ref)
	what := replyFinal
	if err != nil {
		// The type decides. A timeout of the store matches an error of context too.
		of, ok := err.(*block.Error)
		if !ok {
			return nil, replyNone, err
		}
		what = replyOf(of)
	}
	if what == replyFinal || what == replyDamaged {
		f.answered()
	}
	return plaintext, what, err
}

// isAtLimit reports whether the store has stopped answering. The caller holds mu.
func (f *fetcher) isAtLimit() bool {
	return len(f.failed) >= maxFailures || f.inRow >= maxSilent
}

func (f *fetcher) answered() {
	f.mu.Lock()
	defer f.mu.Unlock()
	// The end of a run is not taken back by an answer that comes late.
	if !f.isAtLimit() {
		clear(f.failed)
		f.inRow = 0
	}
}

// addFailure counts one call of Fetch, with both of its tries.
func (f *fetcher) addFailure(ref block.Ref, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.isAtLimit() {
		return
	}
	if f.failed == nil {
		f.failed = make(map[block.Ref]struct{})
	}
	f.failed[ref] = struct{}{}
	f.inRow++
	f.last = err
}

// noAnswer is the end of the run if the store has stopped answering, and else nil.
func (f *fetcher) noAnswer() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.isAtLimit() {
		return nil
	}
	return &ending{err: fmt.Errorf("%w: %w", ErrNoAnswer, f.last), canSettle: true}
}

// stepBlocks is the fetcher of the steps. It fetches nothing more once the store has stopped
// answering, and nothing while a pass of the listing runs.
type stepBlocks struct {
	*fetcher
	gate *sync.RWMutex
}

func (b stepBlocks) Fetch(ctx context.Context, ref block.Ref) ([]byte, error) {
	b.gate.RLock()
	defer b.gate.RUnlock()
	if err := b.noAnswer(); err != nil {
		return nil, err
	}
	return b.fetcher.Fetch(ctx, ref)
}

// isOfBlock reports whether an error of a fetch or a decoder is about a block. Any other
// ends the run. It is what internal/tree and internal/dir tell their visitors apart by.
func isOfBlock(err error) bool {
	switch e := err.(type) {
	case *block.Error:
		return !errors.Is(e, block.ErrClosed)
	case *tree.MalformedError, *dir.MalformedError:
		return true
	}
	return false
}

// kindOf is the kind of the finding for an error that is about a block.
func kindOf(err error) Kind {
	switch {
	case errors.Is(err, seal.ErrNewer):
		return KindNewer
	case errors.Is(err, block.ErrMissing):
		return KindMissing
	case errors.Is(err, block.ErrDamaged):
		return KindDamaged
	case errors.Is(err, tree.ErrMalformed), errors.Is(err, dir.ErrMalformed):
		return KindMalformed
	}
	return KindUnchecked
}
