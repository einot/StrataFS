package policy_test

// Clean-room tests for ADR 0031, "Only the owner or root sets a time the client
// chooses; write permission sets both times to the server's own"
// (docs/adr/0031-only-the-owner-or-root-sets-a-time-the-client-chooses.md),
// written from its §11, the test surface, and §2, the OpSetTimes row, without
// reading the implementation. They use policy_test.go's fixtures and oracles:
// p2Callers, p2Modes, fileUID, fileGID, oraclePermits and limiter.
//
// T1 is here. T2, U6's rows by name, is in policy_test.go's unixCases(); T3,
// that Touch is read by OpSetTimes alone, is in policy_test.go's
// TestUnreadFieldsChangeNothing, sampleRequest, sameRequest and
// TestUnixRefusesAnUnknownOp.
//
// Every refusal is compared with == against the bare vfs.Status, since ADR
// 0014 §5 says Unix() never wraps one. Nothing sleeps and nothing is parallel.

import (
	"testing"

	"strata/internal/policy"
	"strata/internal/vfs"
)

// st31Types are T1's types: a regular file and a directory, which a touch may
// reach with write permission, and a symlink, a FIFO and a type that is not
// valid, which it may not (ADR 0031 §2, line 3; §5).
var st31Types = []vfs.FileType{vfs.TypeReg, vfs.TypeDir, vfs.TypeLnk, vfs.TypeFifo, vfs.FileType(0)}

// st31Oracle is ADR 0031 §2's OpSetTimes row, written from its five lines, the
// first that holds deciding:
//
//  1. nil, if root or the owner, whatever touch, the type and the mode;
//  2. vfs.ErrPerm, if touch is false;
//  3. vfs.ErrAcces, if the type is neither a regular file nor a directory;
//  4. nil, if Permits(c, o, PermWrite), by oraclePermits;
//  5. vfs.ErrAcces.
func st31Oracle(c vfs.Caller, o policy.Object, touch bool) error {
	if c.UID == 0 || c.UID == o.UID {
		return nil
	}
	if !touch {
		return vfs.ErrPerm
	}
	if o.Type != vfs.TypeReg && o.Type != vfs.TypeDir {
		return vfs.ErrAcces
	}
	if oraclePermits(c, o, policy.PermWrite) {
		return nil
	}
	return vfs.ErrAcces
}

// TestSetTimesRowExhaustively is T1 of ADR 0031 §11 (§2). For every caller of
// p2Callers(), every type of st31Types, every mode of p2Modes(), Touch false
// and true, and Advisory false and true, Unix().Check of an OpSetTimes of
// {Type, Mode, UID: fileUID, GID: fileGID} is, compared with ==, what
// st31Oracle, written from §2's five lines, answers. Advisory is asked both
// ways because §2 says the row does not read it.
func TestSetTimesRowExhaustively(t *testing.T) {
	u := policy.Unix()
	l := &limiter{t: t, limit: 20}
	defer l.done()
	modes := p2Modes()
	for _, nc := range p2Callers() {
		for _, typ := range st31Types {
			for _, mode := range modes {
				o := policy.Object{Type: typ, Mode: mode, UID: fileUID, GID: fileGID}
				for _, touch := range []bool{false, true} {
					want := st31Oracle(nc.c, o, touch)
					for _, advisory := range []bool{false, true} {
						r := policy.Request{Op: policy.OpSetTimes, Caller: nc.c, Object: o, Touch: touch,
							Advisory: advisory}
						if got := u.Check(r); got != want {
							l.errorf("Unix().Check(OpSetTimes by %s %+v, of {Type: %d, Mode: %#o}, Touch %v, "+
								"Advisory %v) = %#v (%v), want %v, compared with ==: root and the owner may set any "+
								"time; anyone else gets vfs.ErrPerm unless the call sets both times to the server's, "+
								"and then vfs.ErrAcces unless the object is a regular file or a directory whose mode "+
								"gives it write permission (ADR 0031 §2; §11 T1)",
								nc.name, nc.c, typ, mode, touch, advisory, got, got, want)
						}
					}
				}
			}
		}
	}
}
