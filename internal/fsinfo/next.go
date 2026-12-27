package fsinfo

import "strata/internal/inode"

// What a new filesystem gets (ADR 0067 §6). Every later fsinfo copies it from its
// base, so a later release can change it in a filesystem that this one still writes.
const (
	firstLevel  = 1
	firstWindow = 86_400
	firstKeep   = 16
)

// Point is what a new fsinfo gets from the mount.
type Point struct {
	LastEpoch       uint64 // the highest that this mount has used or read
	Time            int64
	Change          uint64
	Writer, Attempt ID
	Label           string // cut and cleaned to what the format allows
	Active          inode.FileRecord
}

// Next makes the fsinfo that follows base, with the level of base (ADR 0067 §8). Its
// epoch is one above the higher of LastEpoch and that of base. First makes that of a
// new filesystem, of level 1 and epoch 1. It ignores LastEpoch, and stores Change as
// it is. Both return ErrInvalid in place of an Info that Encode refuses, so also for
// a base above KnownLevel. Next returns it too for a base that has a Reservation.
// Neither makes one.
func (base *Info) Next(p Point) (*Info, error) {
	// Only the holder of a reservation may write, and this release never is one. The
	// result would drop the reservation, so Encode could not see the fault.
	if base.Reservation != (Reservation{}) {
		return nil, ErrInvalid
	}
	last := max(base.Epoch, p.LastEpoch)
	// Both are judged before they are used: the epoch could wrap, and Keep is a length.
	if last >= maxEpoch || base.Keep < 1 {
		return nil, ErrInvalid
	}
	// The mount holds base beside the result, so the roots are copied. The copy stops
	// at the end of the new slice, and so drops the roots beyond Keep.
	retained := make([]Root, min(base.Keep, 1+len(base.Retained)))
	// The version goes along, so that Encode refuses a root that cannot be written.
	retained[0] = Root{Epoch: base.Epoch, Time: base.Time, File: base.Active, Version: base.ActiveVersion}
	copy(retained[1:], base.Retained)
	return storable(&Info{
		Level:     base.Level,
		Epoch:     last + 1,
		Time:      p.Time,
		Change:    max(p.Change, base.Change),
		Window:    base.Window,
		Keep:      base.Keep,
		Writer:    p.Writer,
		Attempt:   p.Attempt,
		Label:     cleanLabel(p.Label),
		Active:    p.Active,
		Snapshots: base.Snapshots,
		Retained:  retained,
	})
}

// First makes the fsinfo of a new filesystem. The comment of Next has its contract.
func First(p Point) (*Info, error) {
	return storable(&Info{
		Level:   firstLevel,
		Epoch:   1,
		Time:    p.Time,
		Change:  p.Change,
		Window:  firstWindow,
		Keep:    firstKeep,
		Writer:  p.Writer,
		Attempt: p.Attempt,
		Label:   cleanLabel(p.Label),
		Active:  p.Active,
	})
}

// storable returns i, or ErrInvalid if Encode refuses it.
func storable(i *Info) (*Info, error) {
	if _, err := i.Encode(); err != nil {
		return nil, ErrInvalid
	}
	return i, nil
}

// cleanLabel puts one "?" in place of each byte that a label cannot hold, and keeps
// the first 64 bytes. It cuts first, which gives the same result, so that a long
// label costs no more than a short one.
func cleanLabel(s string) string {
	b := []byte(s[:min(len(s), maxLabel)])
	for n, c := range b {
		if !inLabel(c) {
			b[n] = '?'
		}
	}
	return string(b)
}

// Verdict is what the fsinfo that a read gave means for a mount or a creation. ADR
// 0067 §8 says what each does then.
type Verdict uint8

const (
	Ours Verdict = iota + 1
	Unchanged
	Earlier
	Older
	Theirs
)

// Judge gives the verdict of the table in ADR 0067 §8, for a writable mount or a
// creation. got is what a read gave, and nil means that the read found no object. A
// read that failed or did not decode gives no verdict, so the caller does not call
// Judge. The caller asks PayloadLevel before Decode: a level above KnownLevel is
// Theirs, also if the rest does not decode. Judge gives the same for such a got,
// before it looks at anything else. attempt is nil if none is open, and base is nil
// for a creation. writer is this mount's.
func Judge(got, base, attempt *Info, writer ID) Verdict {
	switch {
	case got == nil && base != nil:
		return Theirs
	case got == nil:
		return Unchanged
	case got.Level > KnownLevel:
		return Theirs
	case attempt != nil && got.sameAttempt(attempt):
		return Ours
	case base == nil:
		return Theirs
	case got.sameAttempt(base):
		return Unchanged
	case got.Epoch < base.Epoch:
		return Older
	case got.Writer == writer && got.Epoch > base.Epoch:
		// An attempt of this mount that landed after the read that should settle it.
		return Earlier
	}
	return Theirs
}

// sameAttempt reports whether both come from one attempt of one writer.
func (i *Info) sameAttempt(o *Info) bool {
	return i.Writer == o.Writer && i.Attempt == o.Attempt
}
