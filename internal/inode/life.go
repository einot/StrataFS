package inode

// The life of a record: Free, Used, Damaged and Newer, as a machine over one table.
// The state is what the bytes say, and is not stored beside them. Damaged and Newer
// have no edge, so no step overwrites or frees a damaged record, or one of a version
// that this release does not know.
//
// Spec: docs/adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md §6; docs/vocabulary.md V13

import (
	"fmt"

	"strata/internal/fsm"
)

// State is what the bytes of a record say it is. Judge returns it.
type State uint8

const (
	StateFree    State = iota + 1 // 256 zero bytes
	StateUsed                     // the record of an object, which passes every rule
	StateDamaged                  // of version 0, not zero, and breaks a rule

	// StateNewer is a record of a version that this release does not know. It is not
	// damage, and no step leaves it (ADR 0067 §3).
	StateNewer
)

type recordEvent uint8

const (
	recordAllocate recordEvent = iota + 1 // a new object takes the number
	recordChange                          // the record of an object changes
	recordRelease                         // the object is gone
)

var recordStates = fsm.NewTable("record",
	fsm.Edge[State, recordEvent]{From: StateFree, On: recordAllocate, To: StateUsed},
	fsm.Edge[State, recordEvent]{From: StateUsed, On: recordChange, To: StateUsed},
	fsm.Edge[State, recordEvent]{From: StateUsed, On: recordRelease, To: StateFree})

// String is the bare name of the state, and "State(N)" for another value.
func (s State) String() string {
	switch s {
	case StateFree:
		return "Free"
	case StateUsed:
		return "Used"
	case StateDamaged:
		return "Damaged"
	case StateNewer:
		return "Newer"
	}
	return fmt.Sprintf("State(%d)", uint8(s))
}

func (e recordEvent) String() string {
	switch e {
	case recordAllocate:
		return "Allocate"
	case recordChange:
		return "Change"
	case recordRelease:
		return "Release"
	}
	return fmt.Sprintf("recordEvent(%d)", uint8(e))
}

// Allocate returns the bytes of a new object's record. before is what the number
// has now, and must be free.
//
// Allocate, Change and Release make every step of a record's life. Each checks
// the number, then fires its event on the state of before, and then checks r. On
// an error the Raw is zero and must not be used. If r is no sound record of n, or
// no Raw can hold it, the error is ErrInvalid. The error for a damaged before
// matches both fsm.ErrIllegal and ErrDamaged. That for a newer before matches
// fsm.ErrIllegal and seal.ErrNewer, and holds the *VersionError.
func (c Codec) Allocate(n Number, before *Raw, r Record) (Raw, error) {
	if _, err := c.step(n, before, recordAllocate); err != nil {
		return Raw{}, err
	}
	return c.encode(n, r)
}

// Change returns the new bytes of an object's record. It also returns ErrInvalid
// for another generation, type or BTime, and for a verifier that before does not
// have. A verifier can only be cleared.
func (c Codec) Change(n Number, before *Raw, r Record) (Raw, error) {
	old, err := c.step(n, before, recordChange)
	if err != nil {
		return Raw{}, err
	}
	if r.Generation != old.Generation || r.Type != old.Type || r.BTime != old.BTime {
		return Raw{}, ErrInvalid
	}
	if r.Exclusive && (!old.Exclusive || r.Verifier != old.Verifier) {
		return Raw{}, ErrInvalid
	}
	return c.encode(n, r)
}

// Release returns the bytes of a free record, which are zero. The root directory
// always exists, so its number is ErrInvalid.
func (c Codec) Release(n Number, before *Raw) (Raw, error) {
	if n == Root {
		return Raw{}, ErrInvalid
	}
	_, err := c.step(n, before, recordRelease)
	return Raw{}, err
}

// step checks the number, fires the event on the state of before, and returns
// the record that before holds. That is the zero Record if before is free.
func (c Codec) step(n Number, before *Raw, on recordEvent) (Record, error) {
	if n == 0 {
		return Record{}, ErrInvalid
	}
	state, old, reason := c.Judge(n, before)
	if state == 0 {
		return Record{}, reason // ErrInvalid, for the number or the zero Codec
	}
	if _, _, err := fsm.NewMachine(recordStates, state).Fire(on); err != nil {
		// Only a damaged and a newer record have a reason.
		if reason != nil {
			err = fmt.Errorf("%w: %w", err, reason)
		}
		return Record{}, err
	}
	return old, nil
}

// encode returns the bytes of r, or ErrInvalid if they are not a sound record of
// n that says exactly r. So a field that would be cut or dropped is refused. The
// error does not say ErrDamaged, since the fault is not in the bucket.
func (c Codec) encode(n Number, r Record) (Raw, error) {
	raw := r.raw()
	if state, got, _ := c.Judge(n, &raw); state != StateUsed || got != r {
		return Raw{}, ErrInvalid
	}
	return raw, nil
}
