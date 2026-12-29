package policy_test

// Tests of the OpOpenByCreate row, ADR 0077 §2 and §9 item 1,
// docs/adr/0077-a-create-that-opens-an-existing-file-is-judged-as-that-open.md.
// The oracle, openByCreateOracle, is the table of §2 that says the result in
// words. It does not use policy.Permits: each caller here says which three
// bits of the mode are its own.

import (
	"testing"

	"strata/internal/policy"
	"strata/internal/vfs"
)

// mkOpenByCreate is an OpOpenByCreate request of o, which asks size of its
// size.
func mkOpenByCreate(c vfs.Caller, o policy.Object, size policy.SizeAsk) policy.Request {
	return policy.Request{Op: policy.OpOpenByCreate, Caller: c, Object: o, Size: size}
}

// openByCreateCaller is a caller of an object that mkObj makes. shift moves the
// three bits of the mode that count for it to the lowest place.
type openByCreateCaller struct {
	name    string
	c       vfs.Caller
	isRoot  bool
	isOwner bool
	shift   uint
}

// openByCreateCallers are root, the owner, a member of the group by either way,
// and other. An owner who is in the group too has the owner's bits.
func openByCreateCallers() []openByCreateCaller {
	return []openByCreateCaller{
		{name: "root", c: callerRoot(), isRoot: true},
		{name: "the owner", c: callerOwner(), isOwner: true, shift: 6},
		{name: "the owner, also in the group", c: callerOwnerInGroup(), isOwner: true, shift: 6},
		{name: "a primary-group member", c: callerGroup(), shift: 3},
		{name: "a supplementary-group member", c: callerSupp(), shift: 3},
		{name: "other", c: callerOther(), shift: 0},
	}
}

// openByCreatePasses is one row of the table of ADR 0077 §2: whether the caller
// passes with no size, with the size that the file has, and with another size.
type openByCreatePasses struct{ none, same, another bool }

// openByCreateOracle is the row of the table for a regular file of this mode.
func openByCreateOracle(nc openByCreateCaller, mode uint32) openByCreatePasses {
	bits := mode >> nc.shift
	canRead, canWrite := bits&0o4 != 0, bits&0o2 != 0
	switch {
	case nc.isRoot:
		return openByCreatePasses{true, true, true}
	case nc.isOwner && canWrite:
		return openByCreatePasses{true, true, true}
	case nc.isOwner:
		return openByCreatePasses{true, true, false}
	case canWrite:
		return openByCreatePasses{true, true, true}
	case canRead:
		return openByCreatePasses{true, false, false}
	default:
		return openByCreatePasses{false, false, false}
	}
}

// openByCreateSizes are the three values of Size, and three that are unknown.
var openByCreateSizes = []policy.SizeAsk{policy.SizeNotAsked, policy.SizeSame, policy.SizeOther, 3, 4, 255}

// openByCreateWant is the pinned answer to a request for an object of type typ:
// the type first, then the value of Size, and then the table.
func openByCreateWant(nc openByCreateCaller, typ vfs.FileType, mode uint32, size policy.SizeAsk) error {
	if typ == vfs.TypeDir {
		return vfs.ErrIsDir
	}
	if typ != vfs.TypeReg {
		return vfs.ErrInval
	}
	passes, isAllowed := openByCreateOracle(nc, mode), false
	switch size {
	case policy.SizeNotAsked:
		isAllowed = passes.none
	case policy.SizeSame:
		isAllowed = passes.same
	case policy.SizeOther:
		isAllowed = passes.another
	default:
		return vfs.ErrServerFault
	}
	if isAllowed {
		return nil
	}
	return vfs.ErrAcces
}

// TestSizeAsksArePinned: ADR 0077 §2 has the three values in this order from
// iota, so the zero value of Request.Size is that of a call without a size.
func TestSizeAsksArePinned(t *testing.T) {
	if policy.SizeNotAsked != 0 || policy.SizeSame != 1 || policy.SizeOther != 2 {
		t.Errorf("SizeNotAsked, SizeSame, SizeOther = %d, %d, %d, want 0, 1, 2 (ADR 0077 §2)", policy.SizeNotAsked, policy.SizeSame,
			policy.SizeOther)
	}
}

// TestTheOpenByCreateRowExhaustively covers ADR 0077 §9 item 1: each mode of 9
// bits, also with higher bits set, each type and one that is none, each kind of
// caller, and each Size, unknown ones included, against the table of §2.
// Advisory changes nothing. Each refusal is the bare vfs.Status.
func TestTheOpenByCreateRowExhaustively(t *testing.T) {
	types := []vfs.FileType{vfs.TypeReg, vfs.TypeDir, vfs.TypeBlk, vfs.TypeChr, vfs.TypeLnk, vfs.TypeSock, vfs.TypeFifo,
		vfs.FileType(0), vfs.FileType(99)}
	u := policy.Unix()
	l := &limiter{t: t, limit: 20}
	defer l.done()
	modes := p2Modes()
	for _, nc := range openByCreateCallers() {
		for _, typ := range types {
			for _, mode := range modes {
				for _, size := range openByCreateSizes {
					want := openByCreateWant(nc, typ, mode, size)
					r := mkOpenByCreate(nc.c, mkObj(typ, mode), size)
					for _, advisory := range []bool{false, true} {
						r.Advisory = advisory
						if err := u.Check(r); err != want {
							l.errorf("Unix().Check(OpOpenByCreate, by %s, of a type %d, mode %#o, Size %d, Advisory %v) = %#v (%v), "+
								"want %v, compared with == (ADR 0077 §2)", nc.name, typ, mode, size, advisory, err, err, want)
						}
					}
				}
			}
		}
	}
}

// TestSizeChangesNoOtherRow covers ADR 0077 §2, "Only the OpOpenByCreate row
// reads it": every other request of P4, P5 and P6 has the same answer whatever
// Size holds, an unknown value included.
func TestSizeChangesNoOtherRow(t *testing.T) {
	u := policy.Unix()
	asked := 0
	for _, r := range allRequests() {
		if r.Op == policy.OpOpenByCreate {
			continue
		}
		asked++
		r.Size = policy.SizeNotAsked
		base := u.Check(r)
		for _, size := range openByCreateSizes {
			r.Size = size
			if err := u.Check(r); err != base {
				t.Errorf("with Size %d, Unix().Check(%+v) = %v, want %v as without it: %s does not read Size (ADR 0077 §2)", size, r, err,
					base, opName(r.Op))
			}
		}
	}
	if asked == 0 {
		t.Fatal("no request of another row was asked, and the test needs some")
	}
}
