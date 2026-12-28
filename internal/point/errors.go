package point

import (
	"errors"
	"fmt"

	"strata/internal/block"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// contracts are the errors for a broken contract, each with the package that it is of.
// Any of them is a fault of strata.
var contracts = []struct {
	name string
	err  error
}{
	{"change", change.ErrInvalid},
	{"dir", dir.ErrInvalid},
	{"inode", inode.ErrInvalid},
	{"tree", tree.ErrInvalid},
	{"block", block.ErrInvalid},
	{"point", ErrInvalid},
}

// withCause is an error that matches both a status and what caused it.
func withCause(status vfs.Status, cause error) error {
	return fmt.Errorf("%w: %w", status, cause)
}

// withStatus returns an error that matches a vfs.Status as it is, and adds one to every
// other (§13).
func (p *Points) withStatus(err error) error {
	var status vfs.Status
	if errors.As(err, &status) {
		return err
	}
	return p.classify(err)
}

// classify adds the status of §13 to an error that has none, and logs a broken contract.
func (p *Points) classify(err error) error {
	for _, c := range contracts {
		if errors.Is(err, c.err) {
			// Not err itself: a step can have put the name of a file in its text.
			p.log.Error("a call broke a contract inside strata and changed nothing",
				"err", c.name+": "+c.err.Error())
			return withCause(vfs.ErrIO, err)
		}
	}
	return withCause(statusOf(err), err)
}

func statusOf(err error) vfs.Status {
	var failed *block.Error
	switch {
	case isAny(err, inode.ErrFull, dir.ErrFull, dir.ErrTooDeep):
		return vfs.ErrNoSpc
	case errors.Is(err, inode.ErrTooMany):
		return vfs.ErrMLink
	case errors.Is(err, tree.ErrTooLarge):
		return vfs.ErrFBig
	case isLost(err):
		return vfs.ErrIO // it is no use to try again
	case errors.As(err, &failed):
		return vfs.ErrJukebox
	}
	return vfs.ErrIO
}

// isLost says whether err is about what a block holds, and not about the store.
func isLost(err error) bool {
	return isAny(err, block.ErrMissing, block.ErrDamaged, seal.ErrNewer, tree.ErrMalformed, dir.ErrMalformed)
}

func isAny(err error, targets ...error) bool {
	for _, target := range targets {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

// reasonOf says in the log why a block could not be read. The text of the error stays
// out of it, since that of a store can be in it.
func reasonOf(err error) string {
	switch {
	case errors.Is(err, block.ErrMissing):
		return "missing"
	case errors.Is(err, seal.ErrNewer):
		return "newer"
	case errors.Is(err, block.ErrDamaged):
		return "damaged"
	case isAny(err, tree.ErrMalformed, dir.ErrMalformed):
		return "malformed"
	}
	return "store failure"
}
