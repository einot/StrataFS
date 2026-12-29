package block

// Block knowledge: what this mount believes about the object under one key, as
// a machine over one table per key. A fetch that found damage, a block version that
// this release does not know, or no object, makes the next store of that block
// upload it. Only an upload by this mount leaves Suspect, since nothing else puts
// the right bytes under the key.
//
// Both sets are bounded. Forgetting a Known block costs at most an upload that
// was not needed. Forgetting a Suspect block could lose its repair, so none is
// forgotten: failures that find no room are counted instead, and from then on
// every key without an entry is Suspect.
//
// Spec: docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §7, §18;
// docs/adr/0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md §5

import (
	"container/list"
	"fmt"
	"sync"

	"strata/internal/fsm"
	"strata/internal/seal"
)

type blockState uint8

const (
	blockUnknown blockState = iota + 1 // the mount holds no belief about the object
	blockKnown                         // this mount stored the block, or fetched and verified it, and no fetch has failed since
	blockSuspect                       // a fetch found damage, an unknown block version or no object, or may have done so without a record, and this mount has not stored the block since
)

type blockEvent uint8

const (
	blockStored       blockEvent = iota + 1 // this mount's upload succeeded
	blockVerified                           // a fetch from the store passed every check
	blockVerifyFailed                       // a fetch from the store found damage, or a block version that this release does not know (ADR 0073 §5)
	blockGetNotFound                        // a fetch from the store found no object
	blockForgotten                          // the Known entry is removed; fired only here
	blockOverflowed                         // the key has no entry, and failures went unrecorded; fired only here
)

var blockStates = fsm.NewTable("blockKnowledge",
	fsm.Edge[blockState, blockEvent]{From: blockUnknown, On: blockStored, To: blockKnown},
	fsm.Edge[blockState, blockEvent]{From: blockUnknown, On: blockVerified, To: blockKnown},
	fsm.Edge[blockState, blockEvent]{From: blockUnknown, On: blockVerifyFailed, To: blockSuspect},
	fsm.Edge[blockState, blockEvent]{From: blockUnknown, On: blockGetNotFound, To: blockSuspect},
	fsm.Edge[blockState, blockEvent]{From: blockUnknown, On: blockOverflowed, To: blockSuspect},
	fsm.Edge[blockState, blockEvent]{From: blockKnown, On: blockStored, To: blockKnown},
	fsm.Edge[blockState, blockEvent]{From: blockKnown, On: blockVerified, To: blockKnown},
	fsm.Edge[blockState, blockEvent]{From: blockKnown, On: blockVerifyFailed, To: blockSuspect},
	fsm.Edge[blockState, blockEvent]{From: blockKnown, On: blockGetNotFound, To: blockSuspect},
	fsm.Edge[blockState, blockEvent]{From: blockKnown, On: blockForgotten, To: blockUnknown},
	fsm.Edge[blockState, blockEvent]{From: blockSuspect, On: blockStored, To: blockKnown},
	fsm.Edge[blockState, blockEvent]{From: blockSuspect, On: blockVerified, To: blockSuspect},
	fsm.Edge[blockState, blockEvent]{From: blockSuspect, On: blockVerifyFailed, To: blockSuspect},
	fsm.Edge[blockState, blockEvent]{From: blockSuspect, On: blockGetNotFound, To: blockSuspect})

func (s blockState) String() string {
	switch s {
	case blockUnknown:
		return "Unknown"
	case blockKnown:
		return "Known"
	case blockSuspect:
		return "Suspect"
	}
	return fmt.Sprintf("blockState(%d)", uint8(s))
}

func (e blockEvent) String() string {
	switch e {
	case blockStored:
		return "Stored"
	case blockVerified:
		return "Verified"
	case blockVerifyFailed:
		return "VerifyFailed"
	case blockGetNotFound:
		return "GetNotFound"
	case blockForgotten:
		return "Forgotten"
	case blockOverflowed:
		return "Overflowed"
	}
	return fmt.Sprintf("blockEvent(%d)", uint8(e))
}

// blockChange is what one event did to one key. The caller logs from it, after
// the lock is released.
type blockChange struct {
	From, To      blockState
	Repaired      bool // Stored removed a recorded Suspect entry
	FirstOverflow bool // this event moved the unrecorded count from 0 to 1
}

// knowledgeKey stands for the object key. Knowledge is about an object, and the
// metadata kinds of one name are one object, so damage seen through one kind
// must be known for the others. It is not the text of Ref.Key, which takes more
// memory for each entry.
type knowledgeKey struct {
	data bool // the prefix class: data, or metadata
	name seal.Name
}

func knowledgeKeyOf(r Ref) knowledgeKey {
	return knowledgeKey{data: r.Kind == seal.KindData, name: r.Name}
}

// knowledge holds the entries. A key is in known, in suspect or in neither.
//
// The table holds every edge that the methods use, so no Fire here can fail.
// The methods still act on an error, in the direction that loses no repair:
// fire takes every step before it changes anything, so a refused event leaves
// the entries whole; lookup answers Suspect, the state that always uploads; and
// forget keeps the entry.
//
// mu is a leaf lock: nothing is acquired and nothing is logged while it is held.
type knowledge struct {
	mu         sync.Mutex
	maxKnown   int
	maxSuspect int
	known      map[knowledgeKey]*list.Element
	order      *list.List // the keys of known, the most recently used in front
	suspect    map[knowledgeKey]struct{}
	unrecorded int64 // failures that found no room in suspect; it only grows
}

// newKnowledge returns an empty knowledge. Both bounds are 1 or more.
func newKnowledge(maxKnown, maxSuspect int) *knowledge {
	return &knowledge{
		maxKnown:   maxKnown,
		maxSuspect: maxSuspect,
		known:      make(map[knowledgeKey]*list.Element),
		order:      list.New(),
		suspect:    make(map[knowledgeKey]struct{}),
	}
}

// blockStep takes one step from a state. A machine is built for each step
// rather than kept for each key, so that a key without an entry costs nothing.
func blockStep(from blockState, ev blockEvent) (blockState, error) {
	_, to, err := fsm.NewMachine(blockStates, from).Fire(ev)
	return to, err
}

// stateLocked returns the state of key before an event. The Suspect of a key
// without an entry is computed each time and never stored: stored, it would
// fill the places that real failures need. k.mu must be held.
func (k *knowledge) stateLocked(key knowledgeKey) (blockState, error) {
	if _, ok := k.known[key]; ok {
		return blockKnown, nil
	}
	if _, ok := k.suspect[key]; ok {
		return blockSuspect, nil
	}
	if k.unrecorded > 0 {
		return blockStep(blockUnknown, blockOverflowed)
	}
	return blockUnknown, nil
}

// lookup returns the state of r. A Known entry is refreshed in the same hold,
// since a second call for that could bring back an entry that was forgotten in
// between.
func (k *knowledge) lookup(r Ref) blockState {
	key := knowledgeKeyOf(r)
	k.mu.Lock()
	defer k.mu.Unlock()
	state, err := k.stateLocked(key)
	if err != nil {
		return blockSuspect
	}
	if el, ok := k.known[key]; ok {
		k.order.MoveToFront(el)
	}
	return state
}

// fire applies ev to r, whole, in one hold of the lock. It refuses the events
// that only the knowledge itself fires, and every value that is no event.
func (k *knowledge) fire(r Ref, ev blockEvent) (blockChange, error) {
	switch ev {
	case blockStored, blockVerified, blockVerifyFailed, blockGetNotFound:
	default:
		return blockChange{}, fmt.Errorf("blockKnowledge: %s is not an event that a caller fires: %w", ev, fsm.ErrIllegal)
	}

	key := knowledgeKeyOf(r)
	k.mu.Lock()
	defer k.mu.Unlock()
	from, err := k.stateLocked(key)
	if err != nil {
		return blockChange{}, err
	}
	to, err := blockStep(from, ev)
	if err != nil {
		return blockChange{}, err
	}
	change := blockChange{From: from, To: to}

	if to == blockKnown {
		change.Repaired, err = k.setKnownLocked(key)
		if err != nil {
			return blockChange{}, err
		}
		return change, nil
	}
	// A Verified that leaves the block Suspect is no failure: it records and
	// counts nothing.
	if ev != blockVerified {
		change.FirstOverflow = k.setSuspectLocked(key)
	}
	return change, nil
}

// setKnownLocked makes key the most recently used Known entry, and reports
// whether that removed a Suspect entry. At the bound, an insertion forgets the
// entry that was used longest ago. On an error it has changed nothing. k.mu
// must be held.
func (k *knowledge) setKnownLocked(key knowledgeKey) (repaired bool, err error) {
	if el, ok := k.known[key]; ok {
		k.order.MoveToFront(el)
		return false, nil
	}
	if k.order.Len() >= k.maxKnown {
		if _, err := blockStep(blockKnown, blockForgotten); err != nil {
			return false, err
		}
		k.removeKnownLocked(k.order.Back())
	}
	_, repaired = k.suspect[key]
	delete(k.suspect, key)
	k.known[key] = k.order.PushFront(key)
	return repaired, nil
}

// setSuspectLocked records a failure of key, and reports whether it is the
// first that found no room. The Known entry goes even then: if it stayed, the
// block would not be uploaded, and its repair would be lost. k.mu must be held.
func (k *knowledge) setSuspectLocked(key knowledgeKey) (firstOverflow bool) {
	if _, ok := k.suspect[key]; ok {
		return false
	}
	if el, ok := k.known[key]; ok {
		k.removeKnownLocked(el)
	}
	if len(k.suspect) < k.maxSuspect {
		k.suspect[key] = struct{}{}
		return false
	}
	k.unrecorded++
	return k.unrecorded == 1
}

// removeKnownLocked removes one Known entry. k.mu must be held.
func (k *knowledge) removeKnownLocked(el *list.Element) {
	k.order.Remove(el)
	delete(k.known, el.Value.(knowledgeKey))
}

// forget removes the Known entry of r, if it has one. A Suspect entry stays,
// since only an upload may end it.
func (k *knowledge) forget(r Ref) {
	key := knowledgeKeyOf(r)
	k.mu.Lock()
	defer k.mu.Unlock()
	el, ok := k.known[key]
	if !ok {
		return
	}
	if _, err := blockStep(blockKnown, blockForgotten); err != nil {
		return
	}
	k.removeKnownLocked(el)
}

// counts returns the number of entries of each kind, and the number of failures
// that found no room.
func (k *knowledge) counts() (known, suspect int, unrecorded int64) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.known), len(k.suspect), k.unrecorded
}
