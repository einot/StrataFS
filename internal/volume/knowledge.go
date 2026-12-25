package volume

// Whether a mount knows what fsinfo holds, as a machine over one table. A write of
// fsinfo whose reply has no ETag leaves the mount in doubt, and only a read ends that. A
// read that shows another writer fires no event of its own: that the mount diverged is in
// Volume.diverged (exemption E20).
//
// Spec: docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §10; docs/adr/0014-state-machines-are-tables-and-permission-checks-are-policies.md §3

import (
	"fmt"

	"strata/internal/fsm"
)

type fsinfoState uint8

const (
	fsinfoKnown   fsinfoState = iota + 1 // the mount holds its base and the ETag of it, as the last reply or read gave them
	fsinfoInDoubt                        // a write left its outcome unknown, or a read did not show the base; no attempt is sent
)

type fsinfoEvent uint8

const (
	fsinfoSwapOK         fsinfoEvent = iota + 1 // the reply of a write gave an ETag: Known to Known
	fsinfoSwapUnknown                           // any other reply, or an idle read with a verdict other than Unchanged: Known to InDoubt
	fsinfoProbeOurs                             // the read showed the open attempt: InDoubt to Known
	fsinfoProbeUnchanged                        // the read showed the base: InDoubt to Known
	fsinfoProbeEarlier                          // the read showed an earlier attempt of this mount: InDoubt to Known
)

var fsinfoStates = fsm.NewTable("fsinfoKnowledge",
	fsm.Edge[fsinfoState, fsinfoEvent]{From: fsinfoKnown, On: fsinfoSwapOK, To: fsinfoKnown},
	fsm.Edge[fsinfoState, fsinfoEvent]{From: fsinfoKnown, On: fsinfoSwapUnknown, To: fsinfoInDoubt},
	fsm.Edge[fsinfoState, fsinfoEvent]{From: fsinfoInDoubt, On: fsinfoProbeOurs, To: fsinfoKnown},
	fsm.Edge[fsinfoState, fsinfoEvent]{From: fsinfoInDoubt, On: fsinfoProbeUnchanged, To: fsinfoKnown},
	fsm.Edge[fsinfoState, fsinfoEvent]{From: fsinfoInDoubt, On: fsinfoProbeEarlier, To: fsinfoKnown})

func (s fsinfoState) String() string {
	switch s {
	case fsinfoKnown:
		return "Known"
	case fsinfoInDoubt:
		return "InDoubt"
	}
	return fmt.Sprintf("fsinfoState(%d)", uint8(s))
}

func (e fsinfoEvent) String() string {
	switch e {
	case fsinfoSwapOK:
		return "SwapOK"
	case fsinfoSwapUnknown:
		return "SwapUnknown"
	case fsinfoProbeOurs:
		return "ProbeOurs"
	case fsinfoProbeUnchanged:
		return "ProbeUnchanged"
	case fsinfoProbeEarlier:
		return "ProbeEarlier"
	}
	return fmt.Sprintf("fsinfoEvent(%d)", uint8(e))
}

// inDoubt reports whether the mount is in doubt. The caller holds turn.
func (v *Volume) inDoubt() bool {
	return v.fsinfoKnowledge.State() == fsinfoInDoubt
}

// fire moves the machine, and logs an event that the table refuses, which is a fault of
// strata. The caller holds turn, and not mu.
func (v *Volume) fire(on fsinfoEvent) error {
	v.mu.Lock()
	from, _, err := v.fsinfoKnowledge.Fire(on)
	v.mu.Unlock()
	if err != nil {
		v.log.Error("fsinfo knowledge: illegal transition",
			"machine", fsinfoStates.Name(), "from", from.String(), "event", on.String(), "err", err)
	}
	return err
}
