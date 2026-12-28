package change_test

// Tests of the errors, the order of the results, the limit of looks, and the numbers, part P5a of
// ADR 0068: §3, §5 and §13, and of §14 the tests 2, 3 and 6 for files.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
)

// errOwn is an error that only a step of a test returns.
var errOwn = errors.New("the step's own error")

// refused runs a step to its end. It must give an error that matches want, and change nothing.
// Then a step on fileB succeeds.
func (f *filesystem) refused(what string, step func(*change.Step) error, want error) {
	f.t.Helper()
	f.note("a step that is refused: %s", what)
	f.still(what, func() {
		if _, err := f.newCall(step).run(); !errors.Is(err, want) {
			f.fatal("%s = %v, want %v (ADR 0068 §13)", what, err, want)
		}
	})
	f.do(write(fileB, f.counter%100, someBytes(f.counter, 10)))
}

// lookUp is a step that asks for one object. A free record is an error.
func lookUp(n inode.Number) func(*change.Step) error {
	return func(s *change.Step) error {
		_, ok, err := s.Object(n)
		if err == nil && !ok {
			return errOwn
		}
		return err
	}
}

// badRoots are records of the inode file that New and Move refuse.
func badRoots(sound inode.FileRecord) map[string]inode.FileRecord {
	short, empty := sound, sound
	short.Tree.Size--
	empty.Inodes = 0
	return map[string]inode.FileRecord{"a size that is no whole block": short, "0 inodes": empty, "totals without a tree": {Inodes: 1}}
}

// TestNewRefuses covers the first row of the errors of ADR 0068 §13.
func TestNewRefuses(t *testing.T) {
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileB: build(t, fullModel(slot, slot))})
	sound := change.Config{MaxChunk: uint32(slot), Hasher: hasher{}}
	refuse := func(what string, c change.Config, root inode.FileRecord) {
		t.Helper()
		if s, err := change.New(c, root, 1); s != nil || !errors.Is(err, change.ErrInvalid) {
			t.Errorf("%s: New = %p, %v, want nil, ErrInvalid (ADR 0068 §13)", what, s, err)
		}
	}
	refuse("a nil Hasher", change.Config{MaxChunk: uint32(slot)}, f.root)
	for _, chunk := range []uint32{0, 1024, 4095, 5000} {
		refuse(fmt.Sprintf("a MaxChunk of %d", chunk), change.Config{MaxChunk: chunk, Hasher: hasher{}}, f.root)
	}
	for what, root := range badRoots(f.root) {
		refuse(what, sound, root)
	}
	for what, root := range map[string]inode.FileRecord{"a sound root": f.root, "the zero root": {}} {
		if s, err := change.New(sound, root, 1); s == nil || err != nil {
			t.Errorf("%s, and a nil Charged: New = %p, %v, want Sets and nil (ADR 0068 §13)", what, s, err)
		}
	}
}

// TestRefusedSteps covers the errors of a step by its arguments (ADR 0068 §13).
func TestRefusedSteps(t *testing.T) {
	const size = 3*slot + 5
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, size)), fileB: build(t, fullModel(slot, 200))})
	largest := f.layout.MaxSize()
	one := []byte{1}

	// With the block of the record not held, the size is not judged yet.
	c := f.newCall(stepOf(resize(fileA, largest+1)))
	if err := c.look(); !errors.Is(err, change.ErrRoom) && !errors.Is(err, change.ErrAgain) {
		f.fatal("the first Look of a Resize that is too large = %v, want ErrRoom or ErrAgain, since the record comes first (ADR 0068 §13)", err)
	}
	if _, err := c.run(); !errors.Is(err, tree.ErrTooLarge) {
		f.fatal("a Resize that is too large = %v, want tree.ErrTooLarge (ADR 0068 §13)", err)
	}

	for _, n := range []inode.Number{0, inode.MaxNumber + 1, math.MaxUint64} {
		f.refused(fmt.Sprintf("Object of number %d", n), lookUp(n), change.ErrInvalid)
	}
	f.refused("Object of a free record", lookUp(50), errOwn)
	f.refused("Object of a number past the end of the inode file", lookUp(inode.MaxNumber), errOwn)
	for _, n := range []inode.Number{0, inode.MaxNumber + 1, math.MaxUint64, 50, inode.MaxNumber, inode.Root} {
		for _, o := range []op{write(n, 5, one), resize(n, 5), resize(n, largest+1), write(n, math.MaxUint64, one)} {
			f.refused(o.String(), stepOf(o), change.ErrInvalid)
		}
	}
	for _, o := range []op{
		resize(fileA, largest+1),
		resize(fileA, math.MaxUint64),
		write(fileA, largest, one),
		write(fileA, largest-1, []byte{1, 2}),
		write(fileA, math.MaxUint64, one),
		write(fileA, math.MaxUint64, []byte{1, 2, 3}),
	} {
		f.refused(o.String(), stepOf(o), tree.ErrTooLarge)
		f.refused("a sound write, and then "+o.String(), stepOf(write(fileA, 0, one), o), tree.ErrTooLarge)
	}

	// The harness checks that these change nothing.
	f.do(write(fileA, math.MaxUint64, nil))
	f.do(write(fileA, largest, nil))
	f.settle()
}

// spoil changes the record of n in the stored root, in a way that the inode file itself would
// refuse, and makes new Sets on that. It returns the new record. The models forget the file.
func (f *filesystem) spoil(n inode.Number, change func(raw *inode.Raw)) inode.Raw {
	f.t.Helper()
	ctx := context.Background()
	index := uint64(n) / inode.PerBlock
	b, err := f.file.ReadBlock(ctx, f.root, index)
	f.must(err)
	change(&b[n%inode.PerBlock])
	var p []byte
	for i := range b {
		p = append(p, b[i][:]...)
	}
	trees, err := tree.New(f.store, tree.InodeFileLayout())
	f.must(err)
	size := f.root.Tree.Size
	root, blocks, err := trees.Splice(ctx, f.root.Tree, tree.Edit{Keep: size, Size: size, Chunks: []tree.Chunk{{Index: index, Data: p}}})
	f.must(err)
	for _, made := range blocks {
		f.store.put(made.Ref, made.Plaintext)
	}
	f.root.Tree = root
	f.sets = f.newSets(f.root, f.counter, f.setCharge)
	delete(f.models, n)
	return b[n%inode.PerBlock]
}

// TestBadRecords covers ADR 0068 §13: the error of Codec.Judge comes back unchanged, and a file
// beside the bad record is not touched by it.
func TestBadRecords(t *testing.T) {
	file := build(t, fullModel(slot, 3*slot))
	for what, change := range map[string]func(raw *inode.Raw){
		"a damaged record": func(raw *inode.Raw) { raw[61] = 1 },
		"a newer record":   func(raw *inode.Raw) { raw[60] = 0x10 },
	} {
		t.Run(what, func(t *testing.T) {
			f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file, fileB: file})
			raw := f.spoil(fileA, change)
			_, _, want := f.codec.Judge(fileA, &raw)
			if want == nil {
				f.fatal("Judge accepts the record, so the case shows nothing (ADR 0065 §2)")
			}
			for name, step := range map[string]func(s *changeStep) error{
				"Object":      lookUp(fileA),
				"Write":       stepOf(write(fileA, 0, []byte{1})),
				"Resize to 0": stepOf(resize(fileA, 0)),
			} {
				f.still(name, func() {
					if _, err := f.newCall(step).run(); !reflect.DeepEqual(err, want) {
						f.fatal("%s = %v, want the error of Codec.Judge, %v (ADR 0068 §13)", name, err, want)
					}
				})
				f.do(write(fileB, slot, someBytes(f.counter, 100)))
			}
			f.settle()
		})
	}
}

// changeStep is change.Step, for a place where a parameter is named change.
type changeStep = change.Step

// TestStepAfterItsRun covers ADR 0068 §13: a Step is good only during its run.
func TestStepAfterItsRun(t *testing.T) {
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileB: build(t, fullModel(slot, 2*slot))})
	var kept *change.Step
	c := f.call(write(fileB, 5, []byte{1}))
	inner := c.step
	c.step = func(s *change.Step) error {
		kept = s
		return inner(s)
	}
	check := func(when string) {
		t.Helper()
		f.still("a Step "+when, func() {
			_, _, errObject := kept.Object(fileB)
			errWrite, errResize := kept.Write(fileB, 0, []byte{2}), kept.Resize(fileB, 0)
			for name, err := range map[string]error{"Object": errObject, "Write": errWrite, "Resize": errResize} {
				if !errors.Is(err, change.ErrInvalid) {
					f.fatal("%s of a Step %s = %v, want ErrInvalid (ADR 0068 §13)", name, when, err)
				}
			}
			if got := kept.Counter(); got != 0 {
				f.fatal("Counter of a Step %s = %d, want 0 (ADR 0068 §13)", when, got)
			}
		})
	}
	f.must(c.prepare())
	check("after its Look")
	f.finish(c)
	check("after its Apply")
	f.settle()
}

// wantMalformed checks that err is a *tree.MalformedError that blames this block.
func (f *filesystem) wantMalformed(what string, err error, r block.Ref) {
	f.t.Helper()
	var bad *tree.MalformedError
	if !errors.As(err, &bad) || bad.Ref != r {
		f.fatal("%s: the call ends with %v, want a *tree.MalformedError for %v (ADR 0068 §3, §13)", what, err, r)
	}
}

// brokenCase is a step, and an old block that it needs.
type brokenCase struct {
	name string
	file *builtFile
	step op
	ref  func(f *filesystem) block.Ref
}

// brokenCases are the blocks of ADR 0068 §14, test 3, for files.
func brokenCases(t *testing.T) []brokenCase {
	t.Helper()
	small := build(t, fullModel(slot, 4*slot+100))

	// One chunk is in no other slot, so its name finds the second node of the file.
	m := halves()
	mark := someBytes(12_345, slot)
	m.write(2460*slot, mark)
	joined := build(t, m)
	name := refOf(seal.KindData, mark).Name
	var neighbour block.Ref
	for _, b := range joined.blocks {
		if b.Ref.Kind == seal.KindIndirect && bytes.Contains(b.Plaintext, name[:]) {
			neighbour = b.Ref
		}
	}
	if neighbour == (block.Ref{}) {
		t.Fatalf("no node of the file has the name of its chunk in slot 2,460 (ADR 0064 §1)")
	}
	return []brokenCase{
		{"a node on the way", small, write(fileA, slot, someBytes(1, slot)),
			func(*filesystem) block.Ref { return block.Ref{Kind: seal.KindIndirect, Name: small.root.Name} }},
		{"a neighbour of a join", joined, write(fileA, 818*slot, make([]byte, slot)),
			func(*filesystem) block.Ref { return neighbour }},
		{"the old last chunk", small, resize(fileA, 6*slot),
			func(*filesystem) block.Ref { return refOf(seal.KindData, small.model.slots[4][:100]) }},
		{"a block of the inode file", small, write(fileA, slot, someBytes(1, slot)),
			func(f *filesystem) block.Ref { return block.Ref{Kind: seal.KindInodeFile, Name: f.root.Tree.Name} }},
	}
}

// TestBrokenBeforeTheCall covers ADR 0068 §3 and §14, tests 2 and 3: a block that is lost, empty
// or wrong ends the call with its error, nothing has changed, and other files are not touched.
func TestBrokenBeforeTheCall(t *testing.T) {
	for _, tc := range brokenCases(t) {
		for _, fault := range []string{"lost", "one byte short", "empty", "a wrong magic", "a damaged record"} {
			t.Run(tc.name+", "+fault, func(t *testing.T) {
				f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: tc.file, fileB: build(t, fullModel(slot, 200))})
				r := tc.ref(f)
				if fault == "a wrong magic" && r.Kind != seal.KindIndirect || fault == "a damaged record" && r.Kind != seal.KindInodeFile {
					t.Skip("this fault is not one of a block of this kind")
				}
				sound, err := f.store.Fetch(context.Background(), r)
				f.must(err)
				lost := missing(r)
				spoil := func() {
					other := bytes.Clone(sound)
					switch fault {
					case "lost":
						f.store.fail(r, lost)
						return
					case "one byte short":
						other = other[:len(other)-1]
					case "empty":
						other = nil
					case "a wrong magic":
						other[0] ^= 0xff
					case "a damaged record":
						// The generation of fileA becomes 0.
						clear(other[fileA*inode.Size : fileA*inode.Size+8])
					}
					f.store.replace(r, other)
				}
				repair := func() {
					f.store.fail(r, nil)
					f.store.replace(r, sound)
				}

				// The reads of still need the block, so it is whole again at the end of try.
				f.still(tc.name+", "+fault, func() {
					spoil()
					c := f.call(tc.step)
					_, err := c.run()
					repair()
					if c.fetches == 0 {
						f.fatal("the call fetches nothing, so the case shows nothing")
					}
					switch fault {
					case "lost":
						if err != lost {
							f.fatal("the call ends with %v, want the error that Lost was given, unchanged (ADR 0068 §13)", err)
						}
					case "a damaged record":
						if !errors.Is(err, inode.ErrDamaged) {
							f.fatal("the call ends with %v, want one that matches inode.ErrDamaged (ADR 0068 §13)", err)
						}
					default:
						f.wantMalformed(fault, err, r)
					}
				})

				// The record of fileB is in the same block of the inode file, so that one must be whole.
				f.quiet = true
				if r.Kind != seal.KindInodeFile {
					spoil()
				}
				f.do(write(fileB, 10, someBytes(3, 20)))
				repair()
				f.quiet = false

				// The same step succeeds when the block is there again.
				f.do(tc.step)
				f.settle()
			})
		}
	}
}

// TestWrongPartOfAChunk covers ADR 0068 §3 for the old bytes of a write to a part of a chunk: an
// empty chunk and a short one are named in the error.
func TestWrongPartOfAChunk(t *testing.T) {
	file := build(t, fullModel(slot, 3*slot))
	r := refOf(seal.KindData, content(slot, 1))
	for what, p := range map[string][]byte{"an empty chunk": nil, "a short chunk": content(slot, 1)[:slot-1]} {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file})
		f.still(what, func() {
			f.store.replace(r, p)
			_, err := f.call(write(fileA, slot+10, []byte{1})).run()
			f.store.replace(r, content(slot, 1))
			f.wantMalformed(what, err, r)
		})
	}
}

// TestRepairs covers ADR 0068 §3 and §14, test 6: a Resize to 0 repairs a file whose tree is lost,
// and a write over a whole chunk one whose chunk is damaged. The blocks stay lost.
func TestRepairs(t *testing.T) {
	file := build(t, fullModel(slot, 3*slot))
	for _, tc := range []struct {
		name string
		r    block.Ref
		step op
	}{
		{"a lost node, and a Resize to 0", block.Ref{Kind: seal.KindIndirect, Name: file.root.Name}, resize(fileA, 0)},
		{"a lost chunk, and a write over it", refOf(seal.KindData, content(slot, 1)), write(fileA, slot, someBytes(1, slot))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file})
			f.store.fail(tc.r, missing(tc.r))
			f.do(tc.step)
			f.point()
			f.do(write(fileA, 100, someBytes(2, 50)))
			f.settle()
		})
	}
}

// inOrder checks a Look and an Apply of a step that must end with want if the room is enough. It
// learns what is enough from a room of 0. For a nil want it does not make the change.
func (f *filesystem) inOrder(what string, c *call, want error) {
	f.t.Helper()
	f.looksWith(what, c, 0, change.ErrRoom)
	enough := c.need.Charge()
	f.looksWith(what, c, enough-1, change.ErrRoom)
	f.looksWith(what, c, enough, want)
	f.still(what, func() {
		f.appliesWith(what, c, 0, change.ErrRoom)
		enoughNow := c.need.Charge()
		f.appliesWith(what, c, enoughNow-1, change.ErrRoom)
		if want != nil {
			f.appliesWith(what, c, enoughNow, want)
		}
	})

	// The last thing is a Look with enough room again, so that Refs is that of a Look.
	f.looksWith(what, c, enough, want)
}

// TestOrderOfTheResults covers ADR 0068 §3 and §13: the error of step if nothing is missing, then
// ErrRoom, then ErrAgain. It is the same for Look and Apply.
func TestOrderOfTheResults(t *testing.T) {
	file := build(t, fullModel(slot, 4*slot))
	t.Run("a step with an error of its own", func(t *testing.T) {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file})
		c := f.call(write(fileA, slot, someBytes(1, slot)))
		inner := c.step
		lacked := false
		c.step = func(s *change.Step) error {
			lacked = errors.Is(inner(s), change.ErrAgain)
			return errOwn
		}
		f.inOrder("the block of the record is missing", c, change.ErrAgain)
		if !lacked {
			f.fatal("the step lacks nothing at its first look, so the case shows nothing (ADR 0068 §3)")
		}
		// A block can also be missing after the step has run to its end: one of those of §3.
		for {
			f.must(c.fetch())
			c.room = muchRoom
			err := c.look()
			if err == errOwn && !lacked {
				break
			}
			if !errors.Is(err, change.ErrAgain) {
				f.fatal("Look with enough room = %v, and the step lacks a block: %v, want ErrAgain, or its own error at the end (ADR 0068 §13)", err,
					lacked)
			}
		}
		for _, size := range []int64{0, muchRoom} {
			f.looksWith("nothing is missing", c, size, errOwn)
			f.still("nothing is missing", func() { f.appliesWith("nothing is missing", c, size, errOwn) })
		}
	})
	t.Run("a step without an error of its own", func(t *testing.T) {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file})
		c := f.call(write(fileA, slot, someBytes(1, slot)))
		inner := c.step
		var gave error
		c.step = func(s *change.Step) error {
			gave = inner(s)
			return gave
		}
		// How many looks the step needs is not fixed.
		stepAgain, stepNil := false, false
		for {
			c.room = muchRoom
			err := c.look()
			if err == nil {
				break
			}
			if !errors.Is(err, change.ErrAgain) {
				f.fatal("Look with enough room = %v, want nil or ErrAgain (ADR 0068 §13)", err)
			}
			if gave == nil {
				stepNil = true
			} else {
				stepAgain = true
			}
			f.inOrder(fmt.Sprintf("something is missing, and the step gives %v", gave), c, change.ErrAgain)
			f.must(c.fetch())
		}
		if !stepAgain || !stepNil {
			f.fatal("the step gave ErrAgain at a look that missed something: %v, and nil: %v, want both, or the case shows too little (ADR 0068 §3)",
				stepAgain, stepNil)
		}
		f.inOrder("nothing is missing", c, nil)
		f.finish(c)
		f.settle()
	})
}

// waitFor ends the test if ch gives nothing for a long time.
func waitFor[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(20 * time.Second):
		t.Fatalf("%s: nothing came in 20 s (ADR 0068 §3)", what)
	}
	panic("not reached")
}

// TestEightLooks covers ADR 0068 §3 and §8: at most 8 first looks work at once. A ninth waits for
// its place, not longer than ctx, and holds up no view.
func TestEightLooks(t *testing.T) {
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, 2*slot))})
	ended, cancel := context.WithCancel(context.Background())
	cancel()

	// With a free place, an ended ctx changes nothing.
	if err := f.sets.Look(ended, f.sets.NewNeed(), 0, func(*change.Step) error { return errOwn }); err != errOwn {
		t.Errorf("Look with a free place and an ended ctx = %v, want the error of step (ADR 0068 §13)", err)
	}

	entered, release, results := make(chan bool, 8), make(chan bool), make(chan error, 9)
	for range 8 {
		go func() {
			results <- f.sets.Look(context.Background(), f.sets.NewNeed(), 0, func(*change.Step) error {
				entered <- true
				<-release
				return nil
			})
		}()
	}
	for range 8 {
		waitFor(t, "8 looks at once", entered)
	}
	never := func(*change.Step) error {
		return errors.New("a ninth step runs beside 8 others")
	}
	ninth := make(chan error, 1)
	go func() { ninth <- f.sets.Look(ended, f.sets.NewNeed(), 0, never) }()
	if err := waitFor(t, "a ninth Look with an ended ctx", ninth); err != context.Canceled {
		t.Errorf("a ninth Look with an ended ctx = %v, want ctx.Err() (ADR 0068 §13)", err)
	}
	soon, stop := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer stop()
	go func() { ninth <- f.sets.Look(soon, f.sets.NewNeed(), 0, never) }()
	if err := waitFor(t, "a ninth Look whose ctx ends", ninth); err != context.DeadlineExceeded {
		t.Errorf("a ninth Look whose ctx ends while it waits = %v, want ctx.Err() (ADR 0068 §13)", err)
	}
	views := make(chan change.ObjectView, 1)
	go func() { views <- f.sets.ViewObject(fileA) }()
	if v := waitFor(t, "ViewObject beside 8 looks", views); v.Root != f.root {
		t.Errorf("ViewObject beside 8 looks has the Root %+v, want %+v (ADR 0068 §1)", v.Root, f.root)
	}

	// One that waits gets its place when the others end.
	go func() {
		results <- f.sets.Look(context.Background(), f.sets.NewNeed(), 0, func(*change.Step) error { return nil })
	}()
	close(release)
	for range 9 {
		if err := waitFor(t, "the end of the looks", results); err != nil {
			t.Errorf("a Look of a step that asks for nothing = %v, want nil (ADR 0068 §13)", err)
		}
	}
	f.do(write(fileA, 0, []byte{1}))
	f.settle()
}

// TestPanicInAStep covers ADR 0068 §2 and §3: a step that panics leaves no lock and no place taken.
func TestPanicInAStep(t *testing.T) {
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, 2*slot))})
	panics := func(what string, call func(step func(*change.Step) error)) {
		t.Helper()
		defer func() {
			if got := recover(); got != errOwn {
				t.Errorf("%s of a step that panics: recover gives %v, want the value of the step", what, got)
			}
		}()
		call(func(*change.Step) error { panic(errOwn) })
	}
	done := make(chan bool, 1)
	go func() {
		defer close(done)
		for range 9 {
			panics("Look", func(step func(*change.Step) error) {
				_ = f.sets.Look(context.Background(), f.sets.NewNeed(), 0, step)
			})
			panics("Apply", func(step func(*change.Step) error) {
				_, _ = f.sets.Apply(f.sets.NewNeed(), &room{f: f, size: muchRoom}, step)
			})
		}
		f.sets.ViewObject(fileA)
		f.sets.LetGo()
	}()
	waitFor(t, "Look, Apply, ViewObject and LetGo after panics", done)
	f.verify(true)
	f.do(write(fileA, 0, []byte{1}))
	f.settle()
}

// wantCounts checks Counts exactly: each changed chunk, and each object with a change.
func (f *filesystem) wantCounts(when string, live, sealed int) {
	f.t.Helper()
	if l, s := f.sets.Counts(); l != live || s != sealed {
		f.fatal("%s, Counts = %d, %d, want %d, %d (ADR 0068 §13)", when, l, s, live, sealed)
	}
}

// TestNumbersAndCounts covers ADR 0068 §2, §5 and §13. The harness checks Newest, the numbers of
// Apply and Seal, and the counter at each step.
func TestNumbersAndCounts(t *testing.T) {
	file := build(t, fullModel(slot, 4*slot))
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file, fileB: file})
	if n := f.sets.Newest(); n != 0 {
		f.fatal("Newest of two empty sets = %d, want 0 (ADR 0068 §13)", n)
	}
	f.wantCounts("at the beginning", 0, 0)
	if n := f.do(write(fileA, 10, []byte{1})); n != 1 {
		f.fatal("the first set has the number %d, want 1 (ADR 0068 §13)", n)
	}
	f.wantCounts("after a write to a chunk", 2, 0)
	f.do(write(fileA, slot-1, []byte{1, 2}), write(fileB, 0, []byte{1}))
	f.wantCounts("after writes to three chunks of two files", 5, 0)
	first := f.seal()
	f.wantCounts("after the seal", 0, 5)
	if n := f.do(write(fileA, 20, []byte{1})); n != 2 {
		f.fatal("the set after the first seal has the number %d, want 2 (ADR 0068 §13)", n)
	}
	f.wantCounts("after a write to a sealed chunk", 2, 5)
	if f.seal() != nil {
		f.fatal("Seal gives a set beside a sealed one, want nil (ADR 0068 §13)")
	}
	first.giveBack()
	f.wantCounts("after the giving back", 5, 0)
	if n := f.do(write(fileA, 30, []byte{1})); n != 2 {
		f.fatal("the live set has the number %d after a giving back, want 2 as before (ADR 0068 §13)", n)
	}

	second := f.seal()
	second.make()
	again := func(what string, p *point) {
		t.Helper()
		f.still(what, func() {
			f.sets.GiveBack(p.z)
			f.sets.End(p.z, inode.FileRecord{}, nil)
			f.sets.End(p.z, p.root, p.made)
		})
		if got := f.sets.ViewObject(fileA).Root; got != f.root {
			f.fatal("%s: the stored root is %+v, want %+v (ADR 0068 §13)", what, got, f.root)
		}
	}
	again("End and GiveBack of a set that was given back, beside a sealed set", first)
	f.do(write(fileB, slot, []byte{1}))
	second.end()
	f.wantCounts("after the end of the point", 2, 0)
	again("End and GiveBack of a set that was stored", second)
	third := f.seal()
	again("End and GiveBack of a stored set, beside a sealed set", second)
	third.end()
	f.wantCounts("after the last point", 0, 0)
	f.settle()
	if n := f.sets.Newest(); n != 0 {
		f.fatal("Newest of two empty sets = %d, want 0 (ADR 0068 §13)", n)
	}
}

// treeOf is the tree of n in the stored root.
func (f *filesystem) treeOf(n inode.Number) tree.Root {
	f.t.Helper()
	raw, err := f.file.Read(context.Background(), f.root, n)
	f.must(err)
	_, record, err := f.codec.Judge(n, &raw)
	f.must(err)
	return record.Tree
}

// TestGrowthAndBack covers ADR 0068 §13: a step that ends at the size at which it began is a
// change, takes a number of the counter, and leaves the file as it was.
func TestGrowthAndBack(t *testing.T) {
	for _, size := range []uint64{0, 50, slot, 3*slot + 500} {
		t.Run(fmt.Sprintf("a file of %d bytes", size), func(t *testing.T) {
			f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, size))})
			before, counter := f.treeOf(fileA), f.counter
			f.do(write(fileA, 5*slot, someBytes(1, 100)), resize(fileA, size))
			f.wantCounts("after growth and back in one step", 1, 0)
			p := f.seal()
			if got := p.z.Counter(); got != counter+1 {
				f.fatal("the counter is %d after one step, and was %d, want one more (ADR 0068 §13)", got, counter)
			}
			p.end()
			if after := f.treeOf(fileA); after != before {
				f.fatal("the tree of the file is %+v after the point, want %+v as before (ADR 0068 §4)", after, before)
			}
			f.settle()
		})
	}
}

// TestMove covers ADR 0068 §13: Move changes the stored root only if neither set has a change.
func TestMove(t *testing.T) {
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, 4*slot))})
	old := f.root
	f.do(write(fileA, slot+5, someBytes(1, 2*slot)))
	refuse := func(what string, sets *change.Sets, to, stays inode.FileRecord) {
		t.Helper()
		if err := sets.Move(to); !errors.Is(err, change.ErrInvalid) {
			f.fatal("%s: Move = %v, want ErrInvalid (ADR 0068 §13)", what, err)
		}
		if got := sets.ViewObject(fileA).Root; got != stays {
			f.fatal("%s: the stored root is %+v after Move, want %+v as before (ADR 0068 §13)", what, got, stays)
		}
	}
	other := f.stored(f.root, []inode.Changed{{Number: 50, Raw: f.newRecord(50)}})
	refuse("a change in the live set", f.sets, other, f.root)
	p := f.seal()
	refuse("a change in the sealed set", f.sets, other, f.root)
	f.verify(true)
	p.end()
	f.letGoAll()

	// Sets of a read-only mount follow the root.
	sets := f.newSets(old, firstCounter, nil)
	for what, root := range badRoots(f.root) {
		refuse(what, sets, root, old)
	}
	if err := sets.Move(f.root); err != nil {
		f.fatal("Move without a change = %v, want nil (ADR 0068 §13)", err)
	}
	if got := sets.ViewObject(fileA).Root; got != f.root {
		f.fatal("the stored root is %+v after Move, want %+v (ADR 0068 §13)", got, f.root)
	}
	f.must(f.reads(sets, f.models, true))
	f.settle()
}

// newRecord is the record of a new empty file.
func (f *filesystem) newRecord(n inode.Number) inode.Raw {
	f.t.Helper()
	raw, err := f.codec.Allocate(n, new(inode.Raw), fileRecord(n, tree.Root{}))
	f.must(err)
	return raw
}
