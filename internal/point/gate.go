package point

// The gate for changes: what the mount mode and the store health let a call do.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §9, §10; docs/vocabulary.md V7

import "fmt"

type gateVerdict uint8

const (
	gateOpen     gateVerdict = iota + 1 // the call goes on
	gateHeld                            // it goes on only if it will not wait for a point
	gateReadOnly                        // it gets vfs.ErrROFS
	gateClosed                          // it gets vfs.ErrJukebox
)

func (v gateVerdict) String() string {
	switch v {
	case gateOpen:
		return "Open"
	case gateHeld:
		return "Held"
	case gateReadOnly:
		return "ReadOnly"
	case gateClosed:
		return "Closed"
	}
	return fmt.Sprintf("gateVerdict(%d)", uint8(v))
}

// mayChange says whether a call may change something now.
//
// It is here and not in internal/policy by exemption E24 (docs/adr/exemptions.md): it
// judges the mount and not the caller. It refuses every state that it does not know.
func mayChange(m mountMode, h storeHealth) gateVerdict {
	switch m {
	case mountWritable:
		switch h {
		case healthAnswering:
			return gateOpen
		case healthFailing:
			return gateHeld
		}
	case mountClosed:
		return gateClosed
	}
	return gateReadOnly
}
