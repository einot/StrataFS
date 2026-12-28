package point

// Whether a mount takes changes, as a machine over one table. The gate of gate.go reads
// it. No edge lets a call do more than before.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §5, §10; docs/vocabulary.md V1

import (
	"fmt"

	"strata/internal/fsm"
)

type mountMode uint32

const (
	mountWritable mountMode = iota + 1 // takes changes
	mountReadOnly                      // Config.ReadOnly
	mountDiverged                      // another writer has written the bucket
	mountHalted                        // strata does not trust what it was about to store, or can store nothing more
	mountClosed                        // the mount has ended
)

type mountEvent uint8

const (
	mountDiverge mountEvent = iota + 1 // an error matches volume.ErrDiverged
	mountFault                         // a fault of strata, or volume.ErrNoEpoch
	mountClose                         // the mount ends
)

var mountModes = fsm.NewTable("mode",
	fsm.Edge[mountMode, mountEvent]{From: mountWritable, On: mountDiverge, To: mountDiverged},
	fsm.Edge[mountMode, mountEvent]{From: mountWritable, On: mountFault, To: mountHalted},
	fsm.Edge[mountMode, mountEvent]{From: mountWritable, On: mountClose, To: mountClosed},
	fsm.Edge[mountMode, mountEvent]{From: mountReadOnly, On: mountClose, To: mountClosed},
	fsm.Edge[mountMode, mountEvent]{From: mountDiverged, On: mountClose, To: mountClosed},
	fsm.Edge[mountMode, mountEvent]{From: mountHalted, On: mountClose, To: mountClosed})

func (m mountMode) String() string {
	switch m {
	case mountWritable:
		return "Writable"
	case mountReadOnly:
		return "ReadOnly"
	case mountDiverged:
		return "Diverged"
	case mountHalted:
		return "Halted"
	case mountClosed:
		return "Closed"
	}
	return fmt.Sprintf("mountMode(%d)", uint32(m))
}

func (e mountEvent) String() string {
	switch e {
	case mountDiverge:
		return "Diverge"
	case mountFault:
		return "Fault"
	case mountClose:
		return "Close"
	}
	return fmt.Sprintf("mountEvent(%d)", uint8(e))
}
