package blobfs

// Chunk knowledge: what this mount believes about the object under one chunk
// hash, as a machine over one table per hash, so that a fetch which failed
// verification, or found no object, makes the next write of that content
// upload it rather than trust an earlier belief, or a Head that shows only
// that some object exists. Only an upload by this mount leaves Suspect, since
// nothing else puts the right bytes under the key.
//
// Spec: docs/adr/0040-a-write-repairs-a-chunk-whose-fetch-failed-verification.md §1, §4
// Spec: docs/adr/0048-a-write-stores-again-a-chunk-that-a-fetch-found-missing.md §1

import (
	"fmt"

	"strata/internal/fsm"
)

type chunkState uint8

const (
	chunkUnknown chunkState = iota + 1 // the mount holds no belief about the hash's object; a hash absent from the map
	chunkKnown                         // stored by this mount, verified on fetch, or found by a Head; no fetch has failed verification or found no object since
	chunkSuspect                       // a fetch failed verification, or found no object, on this mount, and no upload of it by this mount has succeeded since
)

type chunkEvent uint8

const (
	chunkStored       chunkEvent = iota + 1 // putChunk's Put succeeded
	chunkVerified                           // loadChunk, verification on, bytes matched
	chunkHeadFound                          // putChunk's Head succeeded
	chunkVerifyFailed                       // loadChunk, verification on, bytes did not match
	chunkGetNotFound                        // loadChunk's Get answered store.ErrNotFound, verification on or off
)

var chunkStates = fsm.NewTable("chunkKnowledge",
	fsm.Edge[chunkState, chunkEvent]{From: chunkUnknown, On: chunkStored, To: chunkKnown},
	fsm.Edge[chunkState, chunkEvent]{From: chunkUnknown, On: chunkVerified, To: chunkKnown},
	fsm.Edge[chunkState, chunkEvent]{From: chunkUnknown, On: chunkHeadFound, To: chunkKnown},
	fsm.Edge[chunkState, chunkEvent]{From: chunkUnknown, On: chunkVerifyFailed, To: chunkSuspect},
	fsm.Edge[chunkState, chunkEvent]{From: chunkUnknown, On: chunkGetNotFound, To: chunkSuspect},
	fsm.Edge[chunkState, chunkEvent]{From: chunkKnown, On: chunkStored, To: chunkKnown},
	fsm.Edge[chunkState, chunkEvent]{From: chunkKnown, On: chunkVerified, To: chunkKnown},
	fsm.Edge[chunkState, chunkEvent]{From: chunkKnown, On: chunkHeadFound, To: chunkKnown},
	fsm.Edge[chunkState, chunkEvent]{From: chunkKnown, On: chunkVerifyFailed, To: chunkSuspect},
	fsm.Edge[chunkState, chunkEvent]{From: chunkKnown, On: chunkGetNotFound, To: chunkSuspect},
	fsm.Edge[chunkState, chunkEvent]{From: chunkSuspect, On: chunkStored, To: chunkKnown},
	fsm.Edge[chunkState, chunkEvent]{From: chunkSuspect, On: chunkVerified, To: chunkSuspect},
	fsm.Edge[chunkState, chunkEvent]{From: chunkSuspect, On: chunkHeadFound, To: chunkSuspect},
	fsm.Edge[chunkState, chunkEvent]{From: chunkSuspect, On: chunkVerifyFailed, To: chunkSuspect},
	fsm.Edge[chunkState, chunkEvent]{From: chunkSuspect, On: chunkGetNotFound, To: chunkSuspect})

func (s chunkState) String() string {
	switch s {
	case chunkUnknown:
		return "Unknown"
	case chunkKnown:
		return "Known"
	case chunkSuspect:
		return "Suspect"
	}
	return fmt.Sprintf("chunkState(%d)", uint8(s))
}

func (e chunkEvent) String() string {
	switch e {
	case chunkStored:
		return "Stored"
	case chunkVerified:
		return "Verified"
	case chunkHeadFound:
		return "HeadFound"
	case chunkVerifyFailed:
		return "VerifyFailed"
	case chunkGetNotFound:
		return "GetNotFound"
	}
	return fmt.Sprintf("chunkEvent(%d)", uint8(e))
}

// fireChunk is the only writer of chunkKnowledge (ADR 0040 §4).
//
// It builds a machine over the hash's current state for each event rather
// than keep one per hash, so a hash the mount knows nothing about costs no
// entry. knownMu is held only for the read, the step and the store, never
// across a store call, a log call or the cache's mutex.
func (f *FS) fireChunk(hash string, ev chunkEvent) (from, to chunkState, err error) {
	f.knownMu.Lock()
	defer f.knownMu.Unlock()
	cur, ok := f.chunkKnowledge[hash]
	if !ok {
		cur = chunkUnknown
	}
	from, to, err = fsm.NewMachine(chunkStates, cur).Fire(ev)
	if err == nil {
		f.chunkKnowledge[hash] = to
	}
	return from, to, err
}

// chunkStateOf returns what the mount believes about hash's object.
func (f *FS) chunkStateOf(hash string) chunkState {
	f.knownMu.Lock()
	defer f.knownMu.Unlock()
	if s, ok := f.chunkKnowledge[hash]; ok {
		return s
	}
	return chunkUnknown
}

// chunkFireFailed records an illegal chunk-knowledge transition and returns
// the error a caller fails with. It is called after fireChunk has returned,
// so knownMu is not held while it logs.
func (f *FS) chunkFireFailed(hash string, from chunkState, ev chunkEvent, err error) error {
	f.log.Error("chunk knowledge transition refused",
		"machine", chunkStates.Name(),
		"from", from.String(),
		"event", ev.String(),
		"err", err)
	return fmt.Errorf("chunk %s: %w", hash, err)
}
