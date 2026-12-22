package seal

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"sync"

	"strata/internal/fsm"
)

// keyText is all that a Key prints.
const keyText = "key"

// keyLen is the length in bytes of a key file and of every key derived from it
// (ADR 0062 §2, §8).
const keyLen = 32

// ErrNoKey is the error of a function that needs a key and is given a nil *Key,
// or a Key that NewKey did not make. It is about the caller's key, and says
// nothing about the bucket (ADR 0062 §13).
var ErrNoKey = errors.New("no key was given to a function that needs one")

// ErrKeySpent is the error of a function that is given a Key after its Destroy.
// It is about the caller's key, and says nothing about the bucket (ADR 0062 §8,
// §13).
var ErrKeySpent = errors.New("the key was already destroyed")

// keyState is where a Key is in its life (ADR 0062 §10).
type keyState uint8

const (
	keyLive  keyState = iota + 1 // K holds the key file's bytes
	keySpent                     // Destroy cleared K; every use returns ErrKeySpent
)

func (s keyState) String() string {
	switch s {
	case keyLive:
		return "Live"
	case keySpent:
		return "Spent"
	}
	return "keyState(" + strconv.FormatUint(uint64(s), 10) + ")"
}

// keyEvent is what moves a Key (ADR 0062 §10).
type keyEvent uint8

const (
	keyDestroy keyEvent = iota + 1 // Destroy: Live to Spent
)

func (e keyEvent) String() string {
	if e == keyDestroy {
		return "Destroy"
	}
	return "keyEvent(" + strconv.FormatUint(uint64(e), 10) + ")"
}

// keyStates is the life of a Key. No policy guards its edge: no caller of the
// filesystem causes it, and it only narrows what can be done (ADR 0062 §10, ADR
// 0014 §3).
var keyStates = fsm.NewTable("key",
	fsm.Edge[keyState, keyEvent]{From: keyLive, On: keyDestroy, To: keySpent})

// heldKey is the state that every copy of a Key shares. mu guards the machine in
// key and the bytes in k. A reader of k holds it for reading from its check that
// the machine is live to its last read of k, so nothing is computed from bytes
// that are being cleared.
type heldKey struct {
	mu  sync.RWMutex
	key *fsm.Machine[keyState, keyEvent]
	k   [keyLen]byte
}

// Key is the content of a key file. It is live until Destroy, and spent after. A
// copy of it shares its state (ADR 0062 §8, §13).
//
// Its field is a function and not a pointer, because Format is not always asked:
// fmt cannot call a method on a value in an unexported field, and it skips the
// methods for a verb that it finds wrong, such as %w. It then prints through a
// pointer, bytes and all, but it never looks behind a function.
type Key struct {
	held func() *heldKey
}

var (
	_ fmt.Formatter  = Key{}
	_ slog.LogValuer = Key{}
)

// Format writes the fixed text for every verb and flag, in every state (ADR 0062
// §8).
func (k Key) Format(f fmt.State, _ rune) {
	io.WriteString(f, keyText)
}

// LogValue is the fixed text (ADR 0062 §8).
func (k Key) LogValue() slog.Value {
	return slog.StringValue(keyText)
}

// NewKey returns a live Key with a copy of b, which must have exactly 32 bytes.
// It does not judge them (ADR 0062 §8, §13).
func NewKey(b []byte) (*Key, error) {
	if len(b) != keyLen {
		return nil, fmt.Errorf("seal: a key is exactly %d bytes, and this one has %d", keyLen, len(b))
	}
	h := &heldKey{key: fsm.NewMachine(keyStates, keyLive)}
	copy(h.k[:], b)
	return &Key{held: func() *heldKey { return h }}, nil
}

// Destroy clears the key's bytes and makes the Key, and every copy of it, spent.
// It waits for the functions that are reading the key. A second Destroy returns
// an error that matches fsm.ErrIllegal, and changes nothing. A sealer made from
// the key stays usable (ADR 0062 §8, §10).
//
// Go promises nothing about other copies of the bytes, such as in memory that was
// moved, so clearing is an effort and not a claim.
func (k *Key) Destroy() error {
	h, err := k.state()
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, _, err := h.key.Fire(keyDestroy); err != nil {
		return err
	}
	clear(h.k[:])
	return nil
}

// state returns the shared state of k, or ErrNoKey if there is none.
func (k *Key) state() (*heldKey, error) {
	if k == nil || k.held == nil {
		return nil, ErrNoKey
	}
	return k.held(), nil
}

// lockLive returns the state of a live key with its lock held for reading, and
// the caller releases it. With an error, no lock is held. A caller must not call
// it again before the release: a Destroy that waits in between would deadlock
// both.
func (k *Key) lockLive() (*heldKey, error) {
	h, err := k.state()
	if err != nil {
		return nil, err
	}
	h.mu.RLock()
	if h.key.State() != keyLive {
		h.mu.RUnlock()
		return nil, ErrKeySpent
	}
	return h, nil
}
