package point

// How far the consistency point of a mount is, as a machine over one table. No gate and
// no policy reads it, so no edge needs one.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §4, §5, §10; docs/vocabulary.md V16

import (
	"fmt"

	"strata/internal/fsm"
)

type pointPhase uint8

const (
	phaseIdle     pointPhase = iota + 1 // no point runs, and fsinfo is not in doubt
	phaseBuilding                       // the seal, and the new trees
	phaseStoring                        // the blocks are uploaded
	phaseSwapping                       // the swap runs
	phaseDoubt                          // fsinfo is in doubt, with a sealed set or without one; no point starts
	phaseStopped                        // no point starts again
)

type phaseEvent uint8

const (
	phaseSeal      phaseEvent = iota + 1 // a point starts
	phaseUpload                          // the list of blocks is complete
	phaseAttempt                         // every block is stored
	phaseEnd                             // the point is stored
	phaseGiveBack                        // the point is not stored, and its set goes back
	phaseSwapDoubt                       // the swap ended in doubt
	phaseIdleDoubt                       // a Refresh ended in doubt
	phaseDoubtOver                       // a doubt without a sealed set ended
	phaseStop                            // the mount becomes Diverged or Halted, or a clean stop, which comes only in Idle and in Doubt
)

var pointPhases = fsm.NewTable("phase",
	fsm.Edge[pointPhase, phaseEvent]{From: phaseIdle, On: phaseSeal, To: phaseBuilding},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseBuilding, On: phaseUpload, To: phaseStoring},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseStoring, On: phaseAttempt, To: phaseSwapping},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseSwapping, On: phaseEnd, To: phaseIdle},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseDoubt, On: phaseEnd, To: phaseIdle},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseBuilding, On: phaseGiveBack, To: phaseIdle},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseStoring, On: phaseGiveBack, To: phaseIdle},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseSwapping, On: phaseGiveBack, To: phaseIdle},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseDoubt, On: phaseGiveBack, To: phaseIdle},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseSwapping, On: phaseSwapDoubt, To: phaseDoubt},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseIdle, On: phaseIdleDoubt, To: phaseDoubt},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseDoubt, On: phaseDoubtOver, To: phaseIdle},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseIdle, On: phaseStop, To: phaseStopped},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseBuilding, On: phaseStop, To: phaseStopped},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseStoring, On: phaseStop, To: phaseStopped},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseSwapping, On: phaseStop, To: phaseStopped},
	fsm.Edge[pointPhase, phaseEvent]{From: phaseDoubt, On: phaseStop, To: phaseStopped})

func (p pointPhase) String() string {
	switch p {
	case phaseIdle:
		return "Idle"
	case phaseBuilding:
		return "Building"
	case phaseStoring:
		return "Storing"
	case phaseSwapping:
		return "Swapping"
	case phaseDoubt:
		return "Doubt"
	case phaseStopped:
		return "Stopped"
	}
	return fmt.Sprintf("pointPhase(%d)", uint8(p))
}

func (e phaseEvent) String() string {
	switch e {
	case phaseSeal:
		return "Seal"
	case phaseUpload:
		return "Upload"
	case phaseAttempt:
		return "Attempt"
	case phaseEnd:
		return "End"
	case phaseGiveBack:
		return "GiveBack"
	case phaseSwapDoubt:
		return "SwapDoubt"
	case phaseIdleDoubt:
		return "IdleDoubt"
	case phaseDoubtOver:
		return "DoubtOver"
	case phaseStop:
		return "Stop"
	}
	return fmt.Sprintf("phaseEvent(%d)", uint8(e))
}
