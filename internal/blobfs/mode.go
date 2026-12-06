package blobfs

// The mount mode: whether the mount accepts changes, as a machine over one
// table, so that its legal moves can be listed and every other one is
// refused. Writable moves to Diverged on Diverge, and every mode but Closed
// moves to Closed on Close, the final commit. ReadOnly and Diverged each have
// one edge out, to Closed, which refuses every change they refuse, so no
// transition widens what the mount may do.
//
// Spec: docs/adr/0014-state-machines-are-tables-and-permission-checks-are-policies.md §3, §7
// Spec: docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md §5

import (
	"fmt"

	"strata/internal/fsm"
)

type mountMode uint32

const (
	mountWritable mountMode = iota + 1 // accepts changes
	mountReadOnly                      // Config.ReadOnly; its one edge is to Closed
	mountDiverged                      // lost a swap to another writer; its one edge is to Closed
	mountClosed                        // the final commit is done; terminal
)

type mountEvent uint8

const (
	mountDiverge mountEvent = 1 // a read of the root pointer showed another writer's root pointer, or none (ADR 0022 §3)
	mountClose   mountEvent = 2 // FS.Close's final commit is done (ADR 0033 §5)
)

var mountModes = fsm.NewTable("mode",
	fsm.Edge[mountMode, mountEvent]{From: mountWritable, On: mountDiverge, To: mountDiverged},
	fsm.Edge[mountMode, mountEvent]{From: mountWritable, On: mountClose, To: mountClosed},
	fsm.Edge[mountMode, mountEvent]{From: mountReadOnly, On: mountClose, To: mountClosed},
	fsm.Edge[mountMode, mountEvent]{From: mountDiverged, On: mountClose, To: mountClosed})

func (m mountMode) String() string {
	switch m {
	case mountWritable:
		return "Writable"
	case mountReadOnly:
		return "ReadOnly"
	case mountDiverged:
		return "Diverged"
	case mountClosed:
		return "Closed"
	}
	return fmt.Sprintf("mountMode(%d)", uint32(m))
}

func (e mountEvent) String() string {
	switch e {
	case mountDiverge:
		return "Diverge"
	case mountClose:
		return "Close"
	}
	return fmt.Sprintf("mountEvent(%d)", uint8(e))
}
