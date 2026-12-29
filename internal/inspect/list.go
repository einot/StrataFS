package inspect

// StepList: the names of chunks that the files give, against those that the bucket lists.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §5, §8

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"strata/internal/seal"
	"strata/internal/store"
)

const (
	pageKeys  = 10_000 // keys that the first look asks for
	listParts = 256    // by the first two digits of a name

	// keyBytes is about what a listing holds for a key of 1,024 bytes, the longest of S3. A
	// hostile bucket can have only such keys.
	keyBytes = 1200

	// firstDigits is how many digits of a name firstBytes takes.
	firstDigits = 16
)

// firstBytes is what the run keeps of the name of a chunk.
func firstBytes(name seal.Name) uint64 {
	return binary.BigEndian.Uint64(name[:])
}

// blockDigits returns the digits of the name in the key of a block of kind. ok is false if
// the key is not exactly one that block.Ref.Key can give.
func blockDigits(key string, kind seal.Kind) (digits string, ok bool) {
	digits, ok = strings.CutPrefix(key, kind.Prefix())
	if !ok || len(digits) != hex.EncodedLen(len(seal.Name{})) || strings.Trim(digits, "0123456789abcdef") != "" {
		return "", false
	}
	return digits, true
}

// nameTable holds the names that the next pass of StepList compares.
type nameTable struct {
	// mu is held during a pass, so no worker goes on with a name before it has ended.
	mu     sync.Mutex
	held   []uint64 // its room never grows
	seen   []uint64 // one bit for each name in held, written atomically during a pass
	passes int
	isOver bool // MaxLists passes have run, and there was one more name

	suspects    []uint64 // its room never grows
	hasTooMany  bool     // more suspects than there is room for
	maxSuspects int
}

// reset makes the room for the names, once. It is MaxNames, or less if the records show that
// the files cannot name as many.
func (t *nameTable) reset(r *run) {
	room := uint64(r.o.MaxNames)
	if len(r.lost.ranges) == 0 && !r.lost.isCut {
		room = max(1, min(room, r.mostChunks))
	}
	t.held = make([]uint64, 0, room)
	t.seen = make([]uint64, (room+63)/64)
	t.maxSuspects = int(r.o.Memory / 512)
}

// collect takes the first bytes of names. If there is no room, it runs a pass.
func (r *run) collect(ctx context.Context, names []uint64) error {
	t := &r.names
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, name := range names {
		if t.isOver {
			return nil
		}
		if len(t.held) == cap(t.held) {
			t.sort()
			// With a few free places, nearly every name would sort all of them again.
			if len(t.held) > cap(t.held)*3/4 {
				if err := r.compare(ctx); err != nil {
					return err
				}
			}
		}
		if t.passes == r.o.MaxLists {
			t.isOver = true
			return r.emit(Finding{Kind: KindUnchecked, Epoch: r.fs.state.Epoch, Err: errManyNames})
		}
		t.held = append(t.held, name)
	}
	return nil
}

// compareRest is the last pass, if there is a name for it.
func (r *run) compareRest() error {
	t := &r.names
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.held) == 0 {
		return nil
	}
	t.sort()
	return r.compare(r.ctx)
}

// sort also removes equal names.
func (t *nameTable) sort() {
	slices.Sort(t.held)
	t.held = slices.Compact(t.held)
}

// takeSuspects ends the use of t, and lets go of its memory.
func (t *nameTable) takeSuspects() []uint64 {
	slices.Sort(t.suspects)
	suspects := slices.Compact(t.suspects)
	t.held, t.seen, t.suspects = nil, nil, nil
	return suspects
}

func (r *run) isSuspect(name uint64) bool {
	_, ok := slices.BinarySearch(r.suspects, name)
	return ok
}

// compare is one pass of StepList. The caller holds the lock of the names, which are sorted.
// Every request of the other workers has ended before the pass begins, and none begins
// before it has ended.
func (r *run) compare(ctx context.Context) error {
	t := &r.names
	r.gate.Lock()
	defer r.gate.Unlock()
	t.passes++
	clear(t.seen)
	if err := r.list(ctx); err != nil {
		return err
	}
	for i, name := range t.held {
		if t.seen[i/64]&(1<<(i%64)) != 0 {
			continue
		}
		if err := r.addSuspect(name); err != nil {
			return err
		}
	}
	t.held = t.held[:0]
	return nil
}

func (r *run) addSuspect(name uint64) error {
	t := &r.names
	if t.hasTooMany {
		return nil
	}
	if t.suspects == nil {
		t.suspects = make([]uint64, 0, t.maxSuspects)
	}
	if len(t.suspects) == cap(t.suspects) {
		// Two passes can have the same name.
		slices.Sort(t.suspects)
		t.suspects = slices.Compact(t.suspects)
	}
	if len(t.suspects) == cap(t.suspects) {
		t.hasTooMany = true
		return r.emit(Finding{Kind: KindUnchecked, Epoch: r.fs.state.Epoch, Err: errManySuspects})
	}
	t.suspects = append(t.suspects, name)
	return nil
}

// mark notes which of the names are in a listing. Several workers do this at once.
func (t *nameTable) mark(objects []store.ObjectInfo) {
	for i := range objects {
		digits, ok := blockDigits(objects[i].Key, seal.KindData)
		if !ok {
			continue // such as b/<64 digits>.bad, which does not stand for a chunk
		}
		name, err := strconv.ParseUint(digits[:firstDigits], 16, 64)
		if err != nil {
			continue // cannot happen
		}
		if at, ok := slices.BinarySearch(t.held, name); ok {
			atomic.OrUint64(&t.seen[at/64], 1<<(at%64))
		}
	}
}

// list reads the whole listing of the chunks.
func (r *run) list(ctx context.Context) error {
	prefix := seal.KindData.Prefix()
	if r.fs.isLocal {
		// Each listing of a local directory reads all of it, so there is one.
		m := r.begin(StepList, r.names.passes, 1)
		objects, err := r.listPage(ctx, prefix, "", 0)
		if err != nil {
			return err
		}
		r.names.mark(objects)
		m.advance(1)
		return nil
	}

	m := r.begin(StepList, r.names.passes, listParts)
	objects, err := r.listPage(ctx, prefix, "", pageKeys)
	if err != nil {
		return err
	}
	if len(objects) < pageKeys {
		r.names.mark(objects)
		m.advance(listParts)
		return nil
	}
	c := r.newCrew(ctx)
	return c.run(func() error {
		for part := range listParts {
			err := c.give(func(ctx context.Context) error {
				if err := r.listPart(ctx, fmt.Sprintf("%s%02x", prefix, part)); err != nil {
					return err
				}
				m.advance(1)
				return nil
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// partKeys is how many keys one part asks for at once: whole pages of S3, so many that the
// pages of all workers together fit in a quarter of the memory, and at least one page.
func (o CheckOptions) partKeys() int {
	pages := o.Memory / 4 / int64(o.Workers) / keyBytes / 1000
	return 1000 * int(min(10, max(1, pages)))
}

func (r *run) listPart(ctx context.Context, prefix string) error {
	most := r.o.partKeys()
	after := ""
	for {
		objects, err := r.listPage(ctx, prefix, after, most)
		if err != nil {
			return err
		}
		r.names.mark(objects)
		if len(objects) < most {
			return nil
		}
		last := objects[len(objects)-1].Key
		if last <= after {
			return r.listFailed(errors.New("the listing does not go on"))
		}
		after = last
	}
}

func (r *run) listPage(ctx context.Context, prefix, after string, most int) ([]store.ObjectInfo, error) {
	objects, err := r.fs.bucket.List(ctx, prefix, after, most)
	if err == nil {
		return objects, nil
	}
	if ended := ctx.Err(); ended != nil {
		return nil, ended
	}
	return nil, r.listFailed(err)
}

// listFailed ends the run. What was found before is still settled.
func (r *run) listFailed(err error) error {
	return &ending{err: fmt.Errorf("%s: the chunks cannot be listed: %w", r.fs.bucket.name, err), canSettle: true}
}
