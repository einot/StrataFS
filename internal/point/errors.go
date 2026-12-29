package point

// The status of each error, and what of it goes to the log.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §13;
// docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §5, §9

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

// contracts are the errors for a broken contract and the one for a fetch that failed
// inside strata, each with the package that it is of. Any of them is a fault of strata.
var contracts = []struct {
	name string
	err  error
}{
	{"change", change.ErrInvalid},
	{"dir", dir.ErrInvalid},
	{"inode", inode.ErrInvalid},
	{"tree", tree.ErrInvalid},
	{"block", block.ErrInvalid},
	{"block", block.ErrFault},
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

// classify adds the status of §13 to an error that has none, and logs a fault of strata.
func (p *Points) classify(err error) error {
	if fault := Fault(err); fault != "" {
		p.log.Error("a call broke a contract inside strata and changed nothing", "err", fault)
	}
	return withCause(StatusOf(err), err)
}

// Fault is the text for the log if err matches an ErrInvalid that says that strata broke a contract, or
// block.ErrFault, and else "". It is "" too for an err that matches a vfs.Status, as each error of a Points does.
// The text names the package and has nothing of err itself, which can have the name of a file in it.
func Fault(err error) string {
	var status vfs.Status
	if errors.As(err, &status) {
		return ""
	}
	return faultText(err)
}

// faultText is the text of the first row of contracts that err matches, or "".
func faultText(err error) string {
	for _, c := range contracts {
		if errors.Is(err, c.err) {
			return c.name + ": " + c.err.Error()
		}
	}
	return ""
}

// StatusOf is the status that a call gets for err, by ADR 0068 §13 and ADR 0069 §5. An error that matches a
// vfs.Status gives that one, and nil gives vfs.OK. It does not know why a ctx has ended, so the caller looks at
// its own ctx first.
func StatusOf(err error) vfs.Status {
	var status vfs.Status
	var failed *block.Error
	switch {
	case err == nil:
		return vfs.OK
	case errors.As(err, &status):
		return status
	case faultText(err) != "":
		return vfs.ErrIO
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
	case errors.Is(err, block.ErrFault):
		return "fault"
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
