package fsinfo

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"

	"strata/internal/inode"
)

// Where the fields of a payload begin (ADR 0067 §4). Every integer is big-endian.
const (
	levelAt       = 0
	epochAt       = 4
	timeAt        = 12
	changeAt      = 20
	windowAt      = 28
	keepAt        = 32
	retainedAt    = 33
	labelLenAt    = 34
	reservationAt = 35 // whether there is a reservation, which follows the retained roots
	writerAt      = 36
	attemptAt     = 52
	labelAt       = 68
	activeAt      = 132
	snapshotsAt   = 388
	rootsAt       = 644 // also the length of the fixed part

	// In a retained root, whose epoch is at 0.
	rootTimeAt = 8
	rootFileAt = 16
	rootSize   = rootFileAt + inode.Size

	// In a reservation, whose id is at 0.
	sinceAt         = 16
	reservationSize = sinceAt + 8

	levelSize = epochAt - levelAt
	maxLabel  = activeAt - labelAt
)

// The bounds of ADR 0067 §4. They are the same at every level.
const (
	minWindow = 3600
	maxKeep   = 64
	maxEpoch  = math.MaxInt64
	maxChange = math.MaxInt64
)

// PayloadLevel returns the level of a payload, and looks at nothing after it. The
// error wraps ErrDamaged for fewer than 4 bytes and for level 0.
func PayloadLevel(payload []byte) (uint32, error) {
	if len(payload) < levelSize {
		return 0, fmt.Errorf("%w: it has %d bytes, too few for the level", ErrDamaged, len(payload))
	}
	level := binary.BigEndian.Uint32(payload[levelAt:])
	if level == 0 {
		return 0, fmt.Errorf("%w: the level is 0", ErrDamaged)
	}
	return level, nil
}

// Decode reads a payload of any level. Above KnownLevel it does not judge the byte
// reservation and what follows the retained roots, and an Info says nothing of
// them. At a level that is known, a newer record gives its *inode.VersionError. A
// damaged record gives an error that wraps ErrDamaged and its *inode.RecordError.
func Decode(payload []byte) (*Info, error) {
	level, err := PayloadLevel(payload)
	if err != nil {
		return nil, err
	}
	known := level <= KnownLevel

	if len(payload) < rootsAt {
		return nil, fmt.Errorf("%w: it has %d bytes, and the least is %d", ErrDamaged, len(payload), rootsAt)
	}
	// The count is one byte, so the product cannot wrap.
	retained := int(payload[retainedAt])
	rootsEnd := rootsAt + retained*rootSize
	size, with := rootsEnd, ""
	// A later level can give the byte another meaning, so there it says nothing. A value
	// that no level knows adds no bytes here, and brokenField refuses it.
	reserved := known && payload[reservationAt] == 1
	if reserved {
		size, with = rootsEnd+reservationSize, " and a reservation"
	}
	if len(payload) < size || known && len(payload) > size {
		return nil, fmt.Errorf("%w: it has %d bytes, and %d retained roots%s need %d", ErrDamaged, len(payload), retained, with, size)
	}

	if err := brokenField(payload, known); err != nil {
		return nil, err
	}
	be := binary.BigEndian
	label := payload[labelAt:activeAt]
	i := &Info{
		Level:     level,
		Epoch:     be.Uint64(payload[epochAt:]),
		Time:      int64(be.Uint64(payload[timeAt:])),
		Change:    be.Uint64(payload[changeAt:]),
		Window:    be.Uint32(payload[windowAt:]),
		Keep:      int(payload[keepAt]),
		Writer:    ID(payload[writerAt:]),
		Attempt:   ID(payload[attemptAt:]),
		Label:     string(label[:payload[labelLenAt]]),
		Snapshots: [256]byte(payload[snapshotsAt:]),
	}

	i.Active, i.ActiveVersion, err = decodeRecord(payload[activeAt:])
	switch {
	case err == nil:
	case i.ActiveVersion == 0:
		return nil, fmt.Errorf("%w: the active root: %w", ErrDamaged, err)
	case known:
		return nil, err
	}

	i.Retained = make([]Root, retained)
	above := i.Epoch
	for n := range i.Retained {
		b := payload[rootsAt+n*rootSize:]
		root := &i.Retained[n]
		root.Epoch = be.Uint64(b)
		root.Time = int64(be.Uint64(b[rootTimeAt:]))
		if root.Epoch == 0 || root.Epoch >= above {
			return nil, fmt.Errorf("%w: retained root %d has epoch %d, which is not from 1 to below %d", ErrDamaged, n, root.Epoch, above)
		}
		above = root.Epoch

		root.File, root.Version, err = decodeRecord(b[rootFileAt:])
		switch {
		case err == nil:
		case root.Version == 0:
			return nil, fmt.Errorf("%w: the retained root of epoch %d: %w", ErrDamaged, root.Epoch, err)
		case known:
			return nil, fmt.Errorf("the retained root of epoch %d: %w", root.Epoch, err)
		}
	}

	if reserved {
		b := payload[rootsEnd:]
		i.Reservation = Reservation{ID: ID(b), Since: int64(be.Uint64(b[sinceAt:]))}
		// The zero ID means that there is none, so it must not hide one that is there.
		if i.Reservation.ID == (ID{}) {
			return nil, fmt.Errorf("%w: the id of the reservation is zero", ErrDamaged)
		}
	}
	return i, nil
}

// brokenField returns the error for the first field before active that breaks a rule
// of ADR 0067 §4, or nil. The payload has at least its fixed part. The error holds no
// byte of the label, since the text goes into a log.
func brokenField(payload []byte, known bool) error {
	be := binary.BigEndian
	epoch, change := be.Uint64(payload[epochAt:]), be.Uint64(payload[changeAt:])
	window := be.Uint32(payload[windowAt:])
	keep, retained := payload[keepAt], payload[retainedAt]
	labelLen := payload[labelLenAt]
	switch {
	case epoch == 0 || epoch > maxEpoch:
		return fmt.Errorf("%w: the epoch is %d", ErrDamaged, epoch)
	case change == 0 || change > maxChange:
		return fmt.Errorf("%w: the change counter is %d", ErrDamaged, change)
	case window < minWindow:
		return fmt.Errorf("%w: the window is %d seconds, and the least is %d", ErrDamaged, window, minWindow)
	case keep == 0 || keep > maxKeep:
		return fmt.Errorf("%w: keep is %d", ErrDamaged, keep)
	case retained > keep:
		return fmt.Errorf("%w: it has %d retained roots, and keep is %d", ErrDamaged, retained, keep)
	case labelLen > maxLabel:
		return fmt.Errorf("%w: the length of the label is %d", ErrDamaged, labelLen)
	case known && payload[reservationAt] > 1:
		return fmt.Errorf("%w: the byte reservation is %d", ErrDamaged, payload[reservationAt])
	case ID(payload[writerAt:]) == ID{}:
		return fmt.Errorf("%w: the writer is zero", ErrDamaged)
	case ID(payload[attemptAt:]) == ID{}:
		return fmt.Errorf("%w: the attempt is zero", ErrDamaged)
	}
	for n, c := range payload[labelAt:activeAt] {
		if n < int(labelLen) && !inLabel(c) {
			return fmt.Errorf("%w: byte %d of the label is not from 0x20 to 0x7e", ErrDamaged, n)
		}
		if n >= int(labelLen) && c != 0 {
			return fmt.Errorf("%w: byte %d after the label is not 0", ErrDamaged, n)
		}
	}
	return nil
}

// inLabel reports whether a label can hold c.
func inLabel(c byte) bool {
	return c >= 0x20 && c <= 0x7e
}

// decodeRecord reads the record that b begins with. The version is not 0 only for a
// newer record, and then the error is its *inode.VersionError. So the caller can tell
// it from damage, and can accept it.
func decodeRecord(b []byte) (inode.FileRecord, uint8, error) {
	raw := inode.Raw(b[:inode.Size])
	file, err := inode.DecodeFile(&raw)
	var newer *inode.VersionError
	if errors.As(err, &newer) {
		return inode.FileRecord{}, newer.Version, err
	}
	return file, 0, err
}

// Encode returns ErrInvalid for an Info that Decode would not give back, and for a
// level above KnownLevel. So no release writes a level that it does not know.
func (i *Info) Encode() ([]byte, error) {
	// Decode accepts a higher level. The other values would be cut or would not fit,
	// and Decode could then not see what is wrong.
	if i.Level > KnownLevel || i.Keep < 0 || i.Keep > maxKeep || len(i.Retained) > maxKeep || len(i.Label) > maxLabel {
		return nil, ErrInvalid
	}
	be := binary.BigEndian
	rootsEnd := rootsAt + len(i.Retained)*rootSize
	size := rootsEnd
	reserved := i.Reservation.ID != ID{}
	if reserved {
		size += reservationSize
	}
	p := make([]byte, size)
	be.PutUint32(p[levelAt:], i.Level)
	be.PutUint64(p[epochAt:], i.Epoch)
	be.PutUint64(p[timeAt:], uint64(i.Time))
	be.PutUint64(p[changeAt:], i.Change)
	be.PutUint32(p[windowAt:], i.Window)
	p[keepAt] = uint8(i.Keep)
	p[retainedAt] = uint8(len(i.Retained))
	p[labelLenAt] = uint8(len(i.Label))
	copy(p[writerAt:attemptAt], i.Writer[:])
	copy(p[attemptAt:labelAt], i.Attempt[:])
	copy(p[labelAt:activeAt], i.Label)
	copy(p[snapshotsAt:rootsAt], i.Snapshots[:])

	raw, err := i.Active.Encode()
	if err != nil {
		return nil, ErrInvalid
	}
	copy(p[activeAt:snapshotsAt], raw[:])
	for n := range i.Retained {
		root, b := &i.Retained[n], p[rootsAt+n*rootSize:]
		be.PutUint64(b, root.Epoch)
		be.PutUint64(b[rootTimeAt:], uint64(root.Time))
		raw, err := root.File.Encode()
		if err != nil {
			return nil, ErrInvalid
		}
		copy(b[rootFileAt:rootSize], raw[:])
	}
	if reserved {
		p[reservationAt] = 1
		b := p[rootsEnd:]
		copy(b[:sinceAt], i.Reservation.ID[:])
		be.PutUint64(b[sinceAt:], uint64(i.Reservation.Since))
	}

	// Decode has the rules, so they are in one place. Its error is not wrapped: it
	// would match ErrDamaged, and the fault is not in the bucket. What was not written,
	// such as a Since without an ID, shows as a difference.
	if got, err := Decode(p); err != nil || !got.equal(i) {
		return nil, ErrInvalid
	}
	return p, nil
}

// equal reports whether both say the same. A nil and an empty Retained do.
func (i *Info) equal(o *Info) bool {
	a, b := *i, *o
	a.Retained, b.Retained = nil, nil
	// No field is named here, so a new one cannot be forgotten.
	return slices.Equal(i.Retained, o.Retained) && reflect.DeepEqual(a, b)
}
