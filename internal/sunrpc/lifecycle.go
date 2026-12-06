package sunrpc

// The server's lifecycle and each connection's, as machines over tables, so
// that a clean shutdown's moves can be listed and every other one is refused.
// The server admits a record only while Serving; StopDispatch begins the
// drain, and Halt ends it. A connection reads records while Open, answers
// what it admitted while Draining, and writes nothing once Closed. Every edge
// only narrows what the server or the connection does.
//
// Spec: docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md §4

import (
	"fmt"

	"strata/internal/fsm"
)

type serverPhase uint8

const (
	serverServing  serverPhase = iota + 1 // admits each record it reads
	serverDraining                        // shutdown has begun: admits none
	serverStopped                         // the drain has ended
)

type serverEvent uint8

const (
	serverStopDispatch serverEvent = iota + 1 // Shutdown begins
	serverHalt                                // the drain ends
)

var serverPhases = fsm.NewTable("serverState",
	fsm.Edge[serverPhase, serverEvent]{From: serverServing, On: serverStopDispatch, To: serverDraining},
	fsm.Edge[serverPhase, serverEvent]{From: serverDraining, On: serverHalt, To: serverStopped})

type connPhase uint8

const (
	connOpen     connPhase = iota + 1 // reading records
	connDraining                      // reads no more; answers what it admitted
	connClosed                        // its socket is closed; no reply is written
)

type connEvent uint8

const (
	connStopRead connEvent = iota + 1 // its read loop has ended
	connHangup                        // it is closed
)

var connPhases = fsm.NewTable("connState",
	fsm.Edge[connPhase, connEvent]{From: connOpen, On: connStopRead, To: connDraining},
	fsm.Edge[connPhase, connEvent]{From: connDraining, On: connHangup, To: connClosed},
	fsm.Edge[connPhase, connEvent]{From: connOpen, On: connHangup, To: connClosed})

func (p serverPhase) String() string {
	switch p {
	case serverServing:
		return "Serving"
	case serverDraining:
		return "Draining"
	case serverStopped:
		return "Stopped"
	}
	return fmt.Sprintf("serverPhase(%d)", uint8(p))
}

func (e serverEvent) String() string {
	switch e {
	case serverStopDispatch:
		return "StopDispatch"
	case serverHalt:
		return "Halt"
	}
	return fmt.Sprintf("serverEvent(%d)", uint8(e))
}

func (p connPhase) String() string {
	switch p {
	case connOpen:
		return "Open"
	case connDraining:
		return "Draining"
	case connClosed:
		return "Closed"
	}
	return fmt.Sprintf("connPhase(%d)", uint8(p))
}

func (e connEvent) String() string {
	switch e {
	case connStopRead:
		return "StopRead"
	case connHangup:
		return "Hangup"
	}
	return fmt.Sprintf("connEvent(%d)", uint8(e))
}
