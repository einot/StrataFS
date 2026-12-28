package point

// Whether the store answers a mount, as a machine over one table. The gate of gate.go
// reads it.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §9, §10; docs/vocabulary.md V17

import (
	"fmt"

	"strata/internal/fsm"
)

type storeHealth uint32

const (
	healthAnswering storeHealth = iota + 1 // a call may make its change and then wait for a point
	healthFailing                          // a call that would wait for a point is held before its change
)

type healthEvent uint8

const (
	healthPointFailed  healthEvent = iota + 1 // a point failed
	healthPointLate                           // a point has run for 30 s
	healthDoubtBegan                          // fsinfo is in doubt
	healthPointStored                         // a point is stored, also at the end of a doubt
	healthDoubtCleared                        // a doubt ended without a stored point, and both sets are empty
)

// The last two edges, PointStored and DoubtCleared from Failing to Answering, let calls do
// more than before and ask no policy: exemption E25 (docs/adr/exemptions.md). No caller
// causes them. A second failure is normal, so the three events to Failing can come again
// there.
var storeHealths = fsm.NewTable("health",
	fsm.Edge[storeHealth, healthEvent]{From: healthAnswering, On: healthPointFailed, To: healthFailing},
	fsm.Edge[storeHealth, healthEvent]{From: healthFailing, On: healthPointFailed, To: healthFailing},
	fsm.Edge[storeHealth, healthEvent]{From: healthAnswering, On: healthPointLate, To: healthFailing},
	fsm.Edge[storeHealth, healthEvent]{From: healthFailing, On: healthPointLate, To: healthFailing},
	fsm.Edge[storeHealth, healthEvent]{From: healthAnswering, On: healthDoubtBegan, To: healthFailing},
	fsm.Edge[storeHealth, healthEvent]{From: healthFailing, On: healthDoubtBegan, To: healthFailing},
	fsm.Edge[storeHealth, healthEvent]{From: healthAnswering, On: healthPointStored, To: healthAnswering},
	fsm.Edge[storeHealth, healthEvent]{From: healthFailing, On: healthPointStored, To: healthAnswering},
	fsm.Edge[storeHealth, healthEvent]{From: healthFailing, On: healthDoubtCleared, To: healthAnswering})

func (h storeHealth) String() string {
	switch h {
	case healthAnswering:
		return "Answering"
	case healthFailing:
		return "Failing"
	}
	return fmt.Sprintf("storeHealth(%d)", uint32(h))
}

func (e healthEvent) String() string {
	switch e {
	case healthPointFailed:
		return "PointFailed"
	case healthPointLate:
		return "PointLate"
	case healthDoubtBegan:
		return "DoubtBegan"
	case healthPointStored:
		return "PointStored"
	case healthDoubtCleared:
		return "DoubtCleared"
	}
	return fmt.Sprintf("healthEvent(%d)", uint8(e))
}
