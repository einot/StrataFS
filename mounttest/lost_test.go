package mounttest

// What is legal after a crash that took the client with it: the judgement, and
// its tables of legal and illegal states, which need no mount.
//
// A candidate is a state of the tree at one moment: the state after a step k,
// or one of the call in flight. The names, types, modes and targets must be
// those of one candidate (C2). The bytes and the size of each file must be
// those that were confirmed, or later ones (C3).
//
// Spec: ADR 0075 §8 (the client is lost), §5 (what each kind promises), §14
// (what is not covered)

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"stratafs.test/mounttest/harness"
)

// maxSeen is the most objects that are read after a lost client. A history has
// at most 64.
const maxSeen = 200

// seen is what the new client saw of one object.
type seen struct {
	stat     harness.Result
	statStep int
	// body is the result of readlink or readall. A directory has none.
	body     harness.Result
	bodyStep int
}

// sighting is the whole tree that the new client saw.
type sighting struct {
	objects map[string]seen
	// lists has the step at which each directory was listed.
	lists map[string]int
	// broken is what is wrong at every moment: an error of list, lstat or
	// readlink, or two calls that differ. It is nil if there is nothing.
	broken *harness.Failure
}

// lost gives a wrong result of a read after a lost client.
func lost(rule string, step int, op harness.Op, format string, args ...any) *harness.Failure {
	return &harness.Failure{Class: harness.ClassWrong, Step: step, Rule: rule, Text: show(op) + ": " + fmt.Sprintf(format, args...)}
}

// look makes one call that the model does not judge. It gives false if the run
// is over.
func (r *runner) look(op harness.Op) (harness.Result, int, bool) {
	if r.isOver() {
		return harness.Result{}, 0, false
	}
	n := r.n
	r.n++
	res, err := r.d.Do(op)
	if err != nil {
		return res, n, r.fail(asFailure(err))
	}
	return res, n, true
}

// lookAround reads the whole tree by what the listings show. It gives false if
// the run is over.
func (r *runner) lookAround() (sighting, bool) {
	s := sighting{objects: map[string]seen{}, lists: map[string]int{}}
	for dirs := []string{""}; len(dirs) > 0; dirs = dirs[1:] {
		dir := dirs[0]
		op := harness.Op{Kind: harness.OpList, Path: dir}
		listing, step, ok := r.look(op)
		if !ok {
			return s, false
		}
		s.lists[dir] = step
		if listing.Errno != "" {
			s.broken = lost("C2", step, op, "got %s, and a listing must succeed", listing.Errno)
			return s, true
		}
		for _, e := range listing.Entries {
			path := join(dir, e.Name)
			if _, isTwice := s.objects[path]; isTwice {
				s.broken = lost("C2", step, op, "the listing has %q more than one time", e.Name)
				return s, true
			}
			if len(s.objects) == maxSeen {
				s.broken = lost("C2", step, op, "there are more than %d objects", maxSeen)
				return s, true
			}
			var o seen
			stat := harness.Op{Kind: harness.OpLstat, Path: path}
			if o.stat, o.statStep, ok = r.look(stat); !ok {
				return s, false
			}
			switch {
			case o.stat.Errno != "":
				s.broken = lost("C2", o.statStep, stat, "got %s for a name that the listing has", o.stat.Errno)
				return s, true
			case o.stat.Type != e.Type:
				s.broken = lost("C2", o.statStep, stat, "got the type %q, and the listing has %q", o.stat.Type, e.Type)
				return s, true
			}
			switch o.stat.Type {
			case typeDir:
				dirs = append(dirs, path)
			case typeFile:
				if o.body, o.bodyStep, ok = r.look(harness.Op{Kind: harness.OpReadAll, Path: path}); !ok {
					return s, false
				}
			case typeLink:
				link := harness.Op{Kind: harness.OpReadlink, Path: path}
				if o.body, o.bodyStep, ok = r.look(link); !ok {
					return s, false
				}
				if o.body.Errno != "" {
					s.broken = lost("C2", o.bodyStep, link, "got %s, and a symbolic link must have a target", o.body.Errno)
					return s, true
				}
			}
			s.objects[path] = o
		}
	}
	return s, true
}

// entry is one name at one moment. The node says which object it is, so that
// its bytes can be followed over a rename.
type entry struct {
	node   *node
	kind   string
	mode   uint32
	target string
}

func namespaceOf(m *model) map[string]entry {
	names := map[string]entry{}
	for _, o := range m.all() {
		names[o.path] = entry{node: o.node, kind: o.node.kind, mode: o.node.mode, target: o.node.target}
	}
	return names
}

type deedKind int

const (
	didWrite deedKind = iota
	didCut
	didConfirm
)

// deed is what one step did to the bytes of a file.
type deed struct {
	step int
	kind deedKind
	// at is the offset of a write, or the size of a cut.
	at   int64
	data []byte
}

// world is what a history has done, for the judgement after a lost client. Its
// steps count from 1, and the state 0 is that before the first one.
type world struct {
	// states has the names after each step. The last one is that of the call in
	// flight, if there was one.
	states []map[string]entry
	// moved says whether a step made another candidate than the step before it: it
	// changed a name, a mode or a size by a cut.
	moved []bool
	// made has the path of each file that a create made.
	made  map[int]string
	deeds map[*node][]deed
	// lastWrite has the last write of a file since its last cut.
	lastWrite map[*node]int
	// n is the last answered step, and low is the first candidate, which ADR 0075
	// calls b.
	n, low int
}

// newWorld follows the answered steps of a history and the call in flight, if
// there was one. isAtOnce says that every answered change is durable.
func newWorld(steps []harness.Op, inFlight *harness.Op, isAtOnce bool) *world {
	w := &world{
		states:    []map[string]entry{{}},
		moved:     []bool{false},
		made:      map[int]string{},
		deeds:     map[*node][]deed{},
		lastWrite: map[*node]int{},
		n:         len(steps),
	}
	if inFlight != nil {
		steps = concat(steps, []harness.Op{*inFlight})
	}
	m := newModel()
	for i, op := range steps {
		w.add(m, i+1, op)
	}
	if isAtOnce {
		w.low = w.n
	}
	return w
}

func (w *world) add(m *model, step int, op harness.Op) {
	isMoved := false
	switch op.Kind {
	case harness.OpRestart:
		w.low = step
	case harness.OpRemount:
		// strata does not stop for a new mount, so it need not store anything. The
		// closes before it have confirmed what was written.
	case harness.OpCrash:
		if isCleanStop(op.Signal) {
			w.low = step
		}
	default:
		if want, ok := m.expect(op); ok && want.Errno == "" {
			isMoved = w.learn(m, step, op)
			m.apply(op)
		}
	}
	state := w.states[step-1]
	if isMoved {
		state = namespaceOf(m)
	}
	w.states = append(w.states, state)
	w.moved = append(w.moved, isMoved)
}

// learn keeps what a call does that succeeds, before m has made it. It says
// whether the call makes another candidate.
func (w *world) learn(m *model, step int, op harness.Op) bool {
	var n *node
	if bySlot(op.Kind) {
		n = m.slots[op.Slot]
	} else {
		n = m.at(op.Path)
	}
	switch op.Kind {
	case harness.OpWrite:
		w.write(n, step, op.Off, op.Fill, op.Off, op.Len)
	case harness.OpAppend:
		w.write(n, step, int64(len(n.data)), op.Fill, 0, op.Len)
		w.confirm(n, step)
	case harness.OpFsync, harness.OpClose:
		w.confirm(n, step)
	case harness.OpTruncate, harness.OpFtruncate:
		return w.cut(n, step, op.Len)
	case harness.OpOpenTrunc:
		return n == nil || w.cut(n, step, 0)
	case harness.OpCreate:
		w.made[step] = op.Path
		return true
	case harness.OpRename:
		return op.Path != op.To
	case harness.OpMkdir, harness.OpSymlink, harness.OpRmdir, harness.OpUnlink, harness.OpChmod:
		return true
	}
	return false
}

func (w *world) write(n *node, step int, at int64, fill uint64, from, length int64) {
	p := make([]byte, length)
	harness.Fill(fill, from, p)
	w.deeds[n] = append(w.deeds[n], deed{step: step, kind: didWrite, at: at, data: p})
	w.lastWrite[n] = step
}

// confirm is a successful fsync, close or append. If it was in flight, nobody
// knows that it succeeded. The client can have sent the data and the COMMIT
// before it, so the step that is durable is that of the write.
func (w *world) confirm(n *node, step int) {
	if step > w.n {
		return
	}
	w.low = max(w.low, w.lastWrite[n])
	w.deeds[n] = append(w.deeds[n], deed{step: step, kind: didConfirm})
}

// cut says whether the file gets another size. The client sends nothing for a
// cut to the size that the file has.
func (w *world) cut(n *node, step int, size int64) bool {
	if size == int64(len(n.data)) {
		return false
	}
	delete(w.lastWrite, n)
	w.deeds[n] = append(w.deeds[n], deed{step: step, kind: didCut, at: size})
	return true
}

// layer is a write that was not confirmed.
type layer struct {
	at   int64
	data []byte
}

// legal is what the bytes and the size of a file may be.
type legal struct {
	// confirmed has the bytes that are confirmed, so its length is the confirmed
	// size.
	confirmed []byte
	layers    []layer
	min, max  int64
}

func resized(p []byte, size int64) []byte {
	if have := int64(len(p)); size > have {
		return append(p, make([]byte, size-have)...)
	}
	return p[:size]
}

func (l *legal) write(at int64, data []byte) {
	l.layers = append(l.layers, layer{at: at, data: data})
	l.max = max(l.max, at+int64(len(data)))
}

// cut takes what is at or beyond size from the layers. Below it, each byte
// stays as it was judged.
func (l *legal) cut(size int64) {
	l.confirmed = resized(l.confirmed, size)
	var left []layer
	for _, y := range l.layers {
		if y.at < size {
			left = append(left, layer{at: y.at, data: y.data[:min(int64(len(y.data)), size-y.at)]})
		}
	}
	l.layers = left
	l.min, l.max = size, size
}

// confirm confirms the content data. If a cut was left out, limit is the
// smallest size of such a cut, and only what is below it is confirmed.
// Otherwise limit is -1.
func (l *legal) confirm(data []byte, limit int64) {
	if limit < 0 {
		size := int64(len(data))
		*l = legal{confirmed: slices.Clone(data), min: size, max: size}
		return
	}
	if int64(len(l.confirmed)) < limit {
		l.confirmed = resized(l.confirmed, limit)
	}
	copy(l.confirmed[:limit], data)
	var left []layer
	for _, y := range l.layers {
		if gone := max(0, limit-y.at); gone < int64(len(y.data)) {
			left = append(left, layer{at: y.at + gone, data: y.data[gone:]})
		}
	}
	l.layers = left
}

// firstWrong gives the first offset with a byte that is not legal, or -1.
func (l *legal) firstWrong(data []byte) int64 {
	isLegal := make([]bool, len(data))
	for i, b := range data {
		if i < len(l.confirmed) {
			isLegal[i] = b == l.confirmed[i]
		} else {
			isLegal[i] = b == 0
		}
	}
	for _, y := range l.layers {
		for i, b := range y.data {
			at := y.at + int64(i)
			if at >= int64(len(data)) {
				break
			}
			if data[at] == b {
				isLegal[at] = true
			}
		}
	}
	return int64(slices.Index(isLegal, false))
}

// contentOf walks through all steps of a file, also those after k, and leaves
// out the cuts after k.
func (w *world) contentOf(n *node, k int) *legal {
	l := &legal{}
	file := &node{}
	limit := int64(-1)
	for _, d := range w.deeds[n] {
		switch d.kind {
		case didWrite:
			file.writeAt(d.at, d.data)
			l.write(d.at, d.data)
		case didCut:
			file.resize(d.at)
			if d.step <= k {
				l.cut(d.at)
			} else if limit < 0 || d.at < limit {
				limit = d.at
			}
		case didConfirm:
			l.confirm(file.data, limit)
		}
	}
	return l
}

// candidate is a state that the tree may have.
type candidate struct {
	k int
	// step is the number of the step k in the history that the harness keeps. That
	// one counts from 0, and has the crash before the call in flight.
	step  int
	state map[string]entry
	// half is the path of a file that a create has made, but whose mode did not
	// come yet. It is "" if there is none.
	half string
}

func (c candidate) String() string {
	switch {
	case c.k == 0:
		return "the state before the first step"
	case c.half != "":
		return fmt.Sprintf("the state in the middle of the step %d", c.step)
	}
	return fmt.Sprintf("the state after the step %d", c.step)
}

// candidates gives the legal states, the latest first.
func (w *world) candidates() []candidate {
	var list []candidate
	last := len(w.states) - 1 // the call in flight, if there was one
	for k := last; k >= w.low; k-- {
		step := k - 1
		if k > w.n {
			step = k // the crash comes before the call in flight
		}
		// If the step after k moved nothing, that state is the same one.
		if k == last || w.moved[k+1] {
			list = append(list, candidate{k: k, step: step, state: w.states[k]})
		}
		if path, isMade := w.made[k]; isMade && k > w.low {
			list = append(list, candidate{k: k, step: step, state: w.states[k], half: path})
		}
	}
	return list
}

// judge gives nil if what was seen fits one candidate. Otherwise it is C3 if
// the names of a candidate fit, and C2 if none do.
func (w *world) judge(s sighting) *harness.Failure {
	if s.broken != nil {
		return s.broken
	}
	var names, content *harness.Failure
	for _, c := range w.candidates() {
		if f := s.namesFault(c); f != nil {
			if names == nil {
				names = f
			}
			continue
		}
		f := w.contentFault(c, s)
		if f == nil {
			return nil
		}
		if content == nil {
			content = f
		}
	}
	if content != nil {
		return content
	}
	return names
}

// namesFault compares the names, types, modes and targets with a candidate.
func (s sighting) namesFault(c candidate) *harness.Failure {
	paths := slices.AppendSeq(slices.Collect(maps.Keys(s.objects)), maps.Keys(c.state))
	slices.Sort(paths)
	for _, path := range slices.Compact(paths) {
		o, isSeen := s.objects[path]
		e, isLegal := c.state[path]
		if !isSeen || !isLegal {
			// A directory comes before what it holds, so the one above is good.
			dir := path[:max(0, strings.LastIndexByte(path, '/'))]
			text := "the listing has"
			if !isSeen {
				text = "the listing does not have"
			}
			return lost("C2", s.lists[dir], harness.Op{Kind: harness.OpList, Path: dir}, "%s %q, and %s differs", text, path, c)
		}
		stat := harness.Op{Kind: harness.OpLstat, Path: path}
		switch {
		case o.stat.Type != e.kind:
			return lost("C2", o.statStep, stat, "got the type %q, and %s has %q", o.stat.Type, c, e.kind)
		case e.kind != typeLink && o.stat.Mode != e.mode && path != c.half:
			return lost("C2", o.statStep, stat, "got the mode %04o, and %s has %04o", o.stat.Mode, c, e.mode)
		case e.kind == typeLink && o.body.Target != e.target:
			return lost("C2", o.bodyStep, harness.Op{Kind: harness.OpReadlink, Path: path}, "got the target %q, and %s has %q", o.body.Target, c, e.target)
		}
	}
	return nil
}

// contentFault judges the bytes and the size of each file. The names must fit.
func (w *world) contentFault(c candidate, s sighting) *harness.Failure {
	for _, path := range slices.Sorted(maps.Keys(c.state)) {
		e := c.state[path]
		if e.kind != typeFile {
			continue
		}
		o := s.objects[path]
		stat, read := harness.Op{Kind: harness.OpLstat, Path: path}, harness.Op{Kind: harness.OpReadAll, Path: path}
		l := w.contentOf(e.node, c.k)
		size := int64(len(o.body.Data))
		switch {
		case o.stat.Size < l.min || o.stat.Size > l.max:
			return lost("C3", o.statStep, stat, "got the size %d, and with %s it is %d to %d", o.stat.Size, c, l.min, l.max)
		case path == c.half && o.stat.Mode&0o400 == 0 && o.body.Errno == "EACCES":
			// The mode of the owner did not come yet, so nobody may read the file.
			continue
		case o.body.Errno != "":
			return lost("C3", o.bodyStep, read, "got %s, and a read must succeed", o.body.Errno)
		case size != o.stat.Size || o.body.N != size:
			return lost("C3", o.bodyStep, read, "got %d bytes and the number %d, and lstat gave the size %d", size, o.body.N, o.stat.Size)
		}
		if at := l.firstWrong(o.body.Data); at >= 0 {
			confirmed := byte(0)
			if at < int64(len(l.confirmed)) {
				confirmed = l.confirmed[at]
			}
			return lost("C3", o.bodyStep, read, "at offset %d of the file got the byte 0x%02x, and with %s it is 0x%02x or that of a later write, of which there are %d",
				at, o.body.Data[at], c, confirmed, len(l.layers))
		}
	}
	return nil
}

// wreck is a device whose client is lost by a crash. onCrash puts what is there
// afterwards in its place.
type wreck struct {
	device
	onCrash func()
	// errnos has the errors of reads after the crash, by the call and the path.
	errnos     map[string]string
	hasCrashed bool
}

func (d *wreck) Crash(harness.Op, *harness.Op) (harness.Result, error) {
	d.hasCrashed = true
	d.onCrash()
	return harness.Result{}, nil
}

func (d *wreck) Do(op harness.Op) (harness.Result, error) {
	if e := d.errnos[string(op.Kind)+" "+op.Path]; d.hasCrashed && e != "" {
		return errno(e), nil
	}
	return d.device.Do(op)
}

func doFsync(slot int) harness.Op { return harness.Op{Kind: harness.OpFsync, Slot: slot} }

func doOpen(path string, slot int) harness.Op {
	return harness.Op{Kind: harness.OpOpen, Path: path, Slot: slot}
}

func doOpenTrunc(path string, slot int) harness.Op {
	return harness.Op{Kind: harness.OpOpenTrunc, Path: path, Slot: slot, Mode: 0o644}
}

func doAppend(path string, length int64, fill uint64) harness.Op {
	return harness.Op{Kind: harness.OpAppend, Path: path, Len: length, Fill: fill}
}

func inFlight(op harness.Op) *harness.Op { return &op }

// after is a tree that is there after the crash.
type after struct {
	why string
	// tree makes it. modes sets modes that no call of a history can give.
	tree  []harness.Op
	modes map[string]uint32
	// errnos has reads that fail.
	errnos map[string]string
	// rule is that which the tree breaks, or "" if it is legal.
	rule string
}

type lostCase struct {
	name    string
	isAsync bool
	// signal is KILL if it is "".
	signal string
	before []harness.Op
	call   *harness.Op
	trees  []after
}

func (c lostCase) check(t *testing.T) {
	signal := c.signal
	if signal == "" {
		signal = "KILL"
	}
	history := concat(c.before, ops(doCrash(signal, true, c.call != nil)))
	if c.call != nil {
		history = append(history, *c.call)
	}
	for _, a := range c.trees {
		tree := played(t, a.tree)
		for path, mode := range a.modes {
			tree.at(path).mode = mode
		}
		d := &wreck{device: &memory{m: newModel()}, errnos: a.errnos}
		d.onCrash = func() { d.device = &memory{m: tree} }
		got := runHistoryOf(d, history, c.isAsync, never)
		switch {
		case !equal(got.Ran, history):
			t.Fatalf("the test needs a step that did not run: got %+v, want %+v", got.Ran, history)
		case a.rule == "" && got.Failure != nil:
			t.Errorf("%s: it is legal, and is refused by %s: %s", a.why, got.Failure.Rule, got.Failure.Text)
		case a.rule != "" && got.Failure == nil:
			t.Errorf("%s: it is accepted, want a wrong result by %s", a.why, a.rule)
		case a.rule != "" && (!got.isWrong() || got.Failure.Rule != a.rule):
			t.Errorf("%s: got %s by %s, want a wrong result by %s: %s", a.why, got.Failure.Class, got.Failure.Rule, a.rule, got.Failure.Text)
		case a.rule != "" && got.Failure.Step < len(history):
			t.Errorf("%s: the failure has the step %d, want that of a read, which is at least %d", a.why, got.Failure.Step, len(history))
		}
	}
}

func TestTheNamesAfterALostClient(t *testing.T) {
	mkdirMode := func(path string, mode uint32) harness.Op {
		return harness.Op{Kind: harness.OpMkdir, Path: path, Mode: mode}
	}
	createMode := func(path string, mode uint32) harness.Op {
		return harness.Op{Kind: harness.OpCreate, Path: path, Slot: 0, Mode: mode}
	}
	restart, remount := harness.Op{Kind: harness.OpRestart}, harness.Op{Kind: harness.OpRemount}
	written := ops(doCreate("f", 0), doWrite(0, 0, 10, 1))
	unreadable := map[string]uint32{"f": 0}

	cases := []lostCase{
		{name: "an answered mkdir", before: ops(doMkdir("d")), trees: []after{
			{why: "it is there", tree: ops(doMkdir("d"))},
			{why: "it is gone", rule: "C2"},
			{why: "it has another mode", tree: ops(mkdirMode("d", 0o700)), rule: "C2"},
			{why: "it is a file", tree: touch("d"), rule: "C2"},
			{why: "there is another name", tree: ops(doMkdir("d"), doMkdir("e")), rule: "C2"},
			{why: "there is a name in it", tree: ops(doMkdir("d"), doMkdir("d/e")), rule: "C2"},
			{why: "it cannot be listed", tree: ops(doMkdir("d")), errnos: map[string]string{"list d": "EIO"}, rule: "C2"},
			{why: "it has no attributes", tree: ops(doMkdir("d")), errnos: map[string]string{"lstat d": "ENOENT"}, rule: "C2"},
			{why: "the root cannot be listed", tree: ops(doMkdir("d")), errnos: map[string]string{"list ": "ESTALE"}, rule: "C2"},
		}},
		{name: "an answered symlink", before: ops(doSymlink("l", "x")), trees: []after{
			{why: "it is there", tree: ops(doSymlink("l", "x"))},
			{why: "it has another target", tree: ops(doSymlink("l", "y")), rule: "C2"},
			{why: "it cannot be read", tree: ops(doSymlink("l", "x")), errnos: map[string]string{"readlink l": "EIO"}, rule: "C2"},
		}},
		{name: "an answered rename onto a file", before: concat(store("a", 10, 1), store("b", 20, 2), ops(doRename("a", "b"))), trees: []after{
			{why: "it was made", tree: store("b", 10, 1)},
			{why: "it is lost", tree: concat(store("a", 10, 1), store("b", 20, 2)), rule: "C2"},
			{why: "both names are gone", rule: "C2"},
			{why: "only the old name is there", tree: store("a", 10, 1), rule: "C2"},
			{why: "the new name has the bytes of the old target", tree: store("b", 20, 2), rule: "C3"},
		}},
		{name: "an answered unlink", before: concat(touch("a"), ops(doPath(harness.OpUnlink, "a"))), trees: []after{
			{why: "it is gone"},
			{why: "it is still there", tree: touch("a"), rule: "C2"},
		}},
		{name: "an answered chmod", before: concat(touch("a"), ops(doChmod("a", 0o600))), trees: []after{
			{why: "it was made", tree: ops(createMode("a", 0o600))},
			{why: "it is lost", tree: touch("a"), rule: "C2"},
		}},
		{name: "an answered create", before: ops(doCreate("f", 0)), trees: []after{
			{why: "it is there", tree: touch("f")},
			{why: "it is gone", rule: "C2"},
			{why: "its mode did not come", tree: ops(createMode("f", 0o600)), rule: "C2"},
		}},

		{name: "a mkdir in flight", before: ops(doMkdir("a")), call: inFlight(doMkdir("d")), trees: []after{
			{why: "it was not made", tree: ops(doMkdir("a"))},
			{why: "it was made", tree: ops(doMkdir("a"), doMkdir("d"))},
			{why: "it has another mode", tree: ops(doMkdir("a"), mkdirMode("d", 0o700)), rule: "C2"},
			{why: "it was made, and an answered one is gone", tree: ops(doMkdir("d")), rule: "C2"},
		}},
		{name: "a mkdir in flight that fails", before: ops(doMkdir("a")), call: inFlight(doMkdir("a")), trees: []after{
			{why: "nothing changed", tree: ops(doMkdir("a"))},
			{why: "it is gone", rule: "C2"},
		}},
		{name: "a create in flight", call: inFlight(doCreate("f", 0)), trees: []after{
			{why: "it was not made"},
			{why: "it was made", tree: touch("f")},
			{why: "it was made without its mode", tree: ops(createMode("f", 0o600))},
			{why: "it was made without any mode", tree: touch("f"), modes: unreadable, errnos: map[string]string{"readall f": "EACCES"}},
			{why: "it can be read, and gives EACCES", tree: ops(createMode("f", 0o600)), errnos: map[string]string{"readall f": "EACCES"}, rule: "C3"},
			{why: "it gives EIO", tree: touch("f"), modes: unreadable, errnos: map[string]string{"readall f": "EIO"}, rule: "C3"},
			{why: "it has bytes", tree: ops(createMode("f", 0o600), doWrite(0, 0, 3, 1)), rule: "C3"},
			{why: "another name was made", tree: touch("g"), rule: "C2"},
		}},
		{name: "a rename in flight onto a file", before: concat(store("a", 10, 1), store("b", 20, 2)), call: inFlight(doRename("a", "b")), trees: []after{
			{why: "it was not made", tree: concat(store("a", 10, 1), store("b", 20, 2))},
			{why: "it was made", tree: store("b", 10, 1)},
			{why: "both names are gone", rule: "C2"},
			{why: "only the target is gone", tree: store("a", 10, 1), rule: "C2"},
			{why: "both names have the same bytes", tree: concat(store("a", 10, 1), store("b", 10, 1)), rule: "C3"},
		}},
		{name: "an unlink in flight", before: touch("a"), call: inFlight(doPath(harness.OpUnlink, "a")), trees: []after{
			{why: "it was not made", tree: touch("a")},
			{why: "it was made"},
		}},

		{name: "a clean stop of format3-async", isAsync: true, signal: "TERM", before: ops(doMkdir("d")), trees: []after{
			{why: "it is there", tree: ops(doMkdir("d"))},
			{why: "it is gone", rule: "C2"},
		}},
		{name: "a clean stop by INT of format3-async", isAsync: true, signal: "INT", before: ops(doMkdir("d")), trees: []after{
			{why: "it is gone", rule: "C2"},
		}},
		{name: "a clean stop of format3-async with a call in flight", isAsync: true, signal: "TERM", before: ops(doMkdir("d")), call: inFlight(doMkdir("e")), trees: []after{
			{why: "it was not made", tree: ops(doMkdir("d"))},
			{why: "it was made", tree: ops(doMkdir("d"), doMkdir("e"))},
			{why: "the answered one is gone", rule: "C2"},
		}},

		{name: "async: names of one moment", isAsync: true, before: ops(doMkdir("d"), doMkdir("e"), doRename("d", "g")), trees: []after{
			{why: "nothing"},
			{why: "the first", tree: ops(doMkdir("d"))},
			{why: "the first two", tree: ops(doMkdir("d"), doMkdir("e"))},
			{why: "all", tree: ops(doMkdir("g"), doMkdir("e"))},
			{why: "only the second", tree: ops(doMkdir("e")), rule: "C2"},
			{why: "both names of the rename", tree: ops(doMkdir("d"), doMkdir("e"), doMkdir("g")), rule: "C2"},
		}},
		{name: "async: a create in the middle", isAsync: true, before: ops(doMkdir("d"), doCreate("f", 0), doMkdir("e")), trees: []after{
			{why: "before its mode came", tree: ops(doMkdir("d"), createMode("f", 0o600))},
			{why: "without any mode", tree: concat(ops(doMkdir("d")), touch("f")), modes: unreadable, errnos: map[string]string{"readall f": "EACCES"}},
			{why: "a later name without the mode", tree: ops(doMkdir("d"), createMode("f", 0o600), doMkdir("e")), rule: "C2"},
		}},
		{name: "async: a write that fsync confirmed", isAsync: true, before: concat(ops(doMkdir("d")), written, ops(doMkdir("e"), doFsync(0), doMkdir("g"))), trees: []after{
			{why: "all", tree: concat(ops(doMkdir("d"), doMkdir("e"), doMkdir("g")), store("f", 10, 1))},
			{why: "without the last", tree: concat(ops(doMkdir("d"), doMkdir("e")), store("f", 10, 1))},
			{why: "without what came between the write and its fsync", tree: concat(ops(doMkdir("d")), store("f", 10, 1))},
			{why: "without what came before the write", tree: concat(ops(doMkdir("e")), store("f", 10, 1)), rule: "C2"},
			{why: "without the file", tree: ops(doMkdir("d")), rule: "C2"},
			{why: "nothing", rule: "C2"},
			{why: "the mode of the file did not come", tree: ops(doMkdir("d"), createMode("f", 0o600), doWrite(0, 0, 10, 1)), rule: "C2"},
			{why: "without the bytes", tree: concat(ops(doMkdir("d")), touch("f")), rule: "C3"},
		}},
		{name: "async: a write that close confirmed", isAsync: true, before: concat(written, ops(doClose(0))), trees: []after{
			{why: "it is there", tree: store("f", 10, 1)},
			{why: "nothing", rule: "C2"},
		}},
		{name: "async: a write that the close of another slot confirmed", isAsync: true, before: concat(written, ops(doOpen("f", 1), doClose(1))), trees: []after{
			{why: "nothing", rule: "C2"},
		}},
		{name: "async: an fsync of another file", isAsync: true, before: concat(written, ops(doCreate("g", 1), doFsync(1))), trees: []after{
			{why: "nothing"},
			{why: "the file without its bytes", tree: touch("f")},
			{why: "only the other file", tree: touch("g"), rule: "C2"},
		}},
		{name: "async: an append", isAsync: true, before: concat(touch("f"), ops(doMkdir("d"), doAppend("f", 10, 1), doMkdir("e"))), trees: []after{
			{why: "all", tree: concat(ops(doMkdir("d"), doMkdir("e"), doCreate("f", 0)), ops(doClose(0), doAppend("f", 10, 1)))},
			{why: "without the last", tree: concat(ops(doMkdir("d")), touch("f"), ops(doAppend("f", 10, 1)))},
			{why: "without what came before it", tree: concat(touch("f"), ops(doAppend("f", 10, 1))), rule: "C2"},
		}},
		{name: "async: an fsync in flight", isAsync: true, before: written, call: inFlight(doFsync(0)), trees: []after{
			{why: "nothing"},
			{why: "it is there", tree: store("f", 10, 1)},
		}},
		{name: "async: a cut between a write and its fsync", isAsync: true, before: concat(written, ops(doFtruncate(0, 4), doFsync(0))), trees: []after{
			{why: "nothing"},
			{why: "the cut", tree: store("f", 4, 1)},
		}},
		{name: "async: a cut to the same size between a write and its fsync", isAsync: true, before: concat(written, ops(doFtruncate(0, 10), doFsync(0))), trees: []after{
			{why: "it is there", tree: store("f", 10, 1)},
			{why: "nothing", rule: "C2"},
		}},
		{name: "async: a restart", isAsync: true, before: ops(doMkdir("d"), restart, doMkdir("e")), trees: []after{
			{why: "all", tree: ops(doMkdir("d"), doMkdir("e"))},
			{why: "without what came after it", tree: ops(doMkdir("d"))},
			{why: "nothing", rule: "C2"},
		}},
		// strata does not stop for a new mount, so that is no moment to store.
		{name: "async: a new mount", isAsync: true, before: ops(doMkdir("d"), remount, doMkdir("e")), trees: []after{
			{why: "all", tree: ops(doMkdir("d"), doMkdir("e"))},
			{why: "without what came after it", tree: ops(doMkdir("d"))},
			{why: "nothing"},
			{why: "without what came before it", tree: ops(doMkdir("e")), rule: "C2"},
		}},
		{name: "async: a new mount after a write", isAsync: true, before: concat(written, ops(doClose(0), remount, doMkdir("e"))), trees: []after{
			{why: "all", tree: concat(store("f", 10, 1), ops(doMkdir("e")))},
			{why: "without what came after it", tree: store("f", 10, 1)},
			{why: "nothing", rule: "C2"},
			{why: "without the bytes", tree: touch("f"), rule: "C3"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, c.check)
	}
}

func TestTheBytesAfterALostClient(t *testing.T) {
	create := doCreate("f", 0)
	write := func(off, length int64, fill uint64) harness.Op { return doWrite(0, off, length, fill) }
	stored := concat(store("f", 10, 1), ops(doOpen("f", 0)))
	size := func(n int64) harness.Op { return doFtruncate(0, n) }

	// confirmed is what must be there after each way to confirm 10 bytes.
	confirmed := []after{
		{why: "all is there", tree: store("f", 10, 1)},
		{why: "nothing is there", tree: touch("f"), rule: "C3"},
		{why: "the last byte is gone", tree: store("f", 9, 1), rule: "C3"},
		{why: "there is one byte more", tree: ops(create, write(0, 10, 1), size(11)), rule: "C3"},
		{why: "it has other bytes in the middle", tree: ops(create, write(0, 10, 1), write(3, 4, 2)), rule: "C3"},
		{why: "it has zeros in the middle", tree: ops(create, write(0, 3, 1), write(7, 3, 1)), rule: "C3"},
		{why: "readall fails", tree: store("f", 10, 1), errnos: map[string]string{"readall f": "EIO"}, rule: "C3"},
		{why: "readall gives EACCES", tree: store("f", 10, 1), errnos: map[string]string{"readall f": "EACCES"}, rule: "C3"},
		{why: "the file is gone", rule: "C2"},
	}

	cases := []lostCase{
		{name: "confirmed by fsync", before: ops(create, write(0, 10, 1), doFsync(0)), trees: confirmed},
		{name: "confirmed by close", before: ops(create, write(0, 10, 1), doClose(0)), trees: confirmed},
		{name: "confirmed by fsync of another slot", before: ops(create, write(0, 10, 1), doOpen("f", 1), doFsync(1)), trees: confirmed},
		{name: "confirmed by append", before: concat(touch("f"), ops(doAppend("f", 10, 1))), trees: []after{
			{why: "all is there", tree: concat(touch("f"), ops(doAppend("f", 10, 1)))},
			{why: "nothing is there", tree: touch("f"), rule: "C3"},
		}},
		{name: "an append confirms an earlier write", before: ops(create, write(0, 10, 1), doAppend("f", 5, 2)), trees: []after{
			{why: "all is there", tree: concat(store("f", 10, 1), ops(doAppend("f", 5, 2)))},
			{why: "the write has zeros", tree: concat(ops(create, size(10)), ops(doAppend("f", 5, 2))), rule: "C3"},
		}},
		{name: "confirmed and then renamed", before: concat(store("a", 10, 1), ops(doRename("a", "f"))), trees: confirmed},

		{name: "a write that nothing confirmed", before: ops(create, write(0, 10, 1)), trees: []after{
			{why: "nothing came", tree: touch("f")},
			{why: "all came", tree: store("f", 10, 1)},
			{why: "the start came", tree: store("f", 5, 1)},
			{why: "only the end came", tree: ops(create, write(6, 4, 1))},
			{why: "a part in the middle came", tree: ops(create, write(3, 2, 1))},
			{why: "it is too long", tree: ops(create, write(0, 10, 1), size(11)), rule: "C3"},
			{why: "it has bytes that nobody wrote", tree: store("f", 10, 2), rule: "C3"},
			{why: "readall fails", tree: touch("f"), errnos: map[string]string{"readall f": "EIO"}, rule: "C3"},
		}},
		{name: "two writes over confirmed bytes", before: concat(stored, ops(write(2, 6, 2), write(4, 3, 3))), trees: []after{
			{why: "none came", tree: store("f", 10, 1)},
			{why: "both came", tree: concat(stored, ops(write(2, 6, 2), write(4, 3, 3)))},
			{why: "only the first came", tree: concat(stored, ops(write(2, 6, 2)))},
			{why: "only the second came", tree: concat(stored, ops(write(4, 3, 3)))},
			{why: "a part of each came", tree: concat(stored, ops(write(2, 2, 2), write(5, 1, 3)))},
			{why: "the confirmed bytes are zeros", tree: ops(create, size(10)), rule: "C3"},
			{why: "it is shorter", tree: store("f", 9, 1), rule: "C3"},
			{why: "it is longer", tree: concat(stored, ops(size(11))), rule: "C3"},
			{why: "a write is at another place", tree: concat(stored, ops(write(0, 2, 2))), rule: "C3"},
		}},
		{name: "a write beyond the confirmed size", before: concat(stored, ops(write(20, 5, 2))), trees: []after{
			{why: "it did not come", tree: store("f", 10, 1)},
			{why: "it came", tree: concat(stored, ops(write(20, 5, 2)))},
			{why: "a part came", tree: concat(stored, ops(write(20, 2, 2)))},
			{why: "only the size came", tree: concat(stored, ops(size(25)))},
			{why: "the size is in the gap", tree: concat(stored, ops(size(17)))},
			{why: "the gap has bytes", tree: concat(stored, ops(write(12, 3, 9), write(20, 5, 2))), rule: "C3"},
			{why: "it is too long", tree: concat(stored, ops(write(20, 5, 2), size(26))), rule: "C3"},
			{why: "it is too short", tree: store("f", 9, 1), rule: "C3"},
			{why: "the confirmed bytes are zeros", tree: ops(create, write(20, 5, 2)), rule: "C3"},
		}},
		{name: "a cut", before: concat(stored, ops(doTruncate("f", 4))), trees: []after{
			{why: "it was made", tree: store("f", 4, 1)},
			{why: "it is lost", tree: store("f", 10, 1), rule: "C3"},
			{why: "it took too much", tree: store("f", 3, 1), rule: "C3"},
			{why: "it took the bytes below it", tree: ops(create, size(4)), rule: "C3"},
		}},
		{name: "a cut of what nothing confirmed", before: ops(create, write(0, 10, 1), size(4)), trees: []after{
			{why: "the bytes came", tree: store("f", 4, 1)},
			{why: "the bytes did not come", tree: ops(create, size(4))},
			{why: "a part of the bytes came", tree: ops(create, write(2, 1, 1), size(4))},
			{why: "it is shorter", tree: store("f", 3, 1), rule: "C3"},
			{why: "it is empty", tree: touch("f"), rule: "C3"},
			{why: "it is lost", tree: store("f", 10, 1), rule: "C3"},
		}},
		{name: "a cut to a longer size", before: concat(store("f", 4, 1), ops(doTruncate("f", 10))), trees: []after{
			{why: "it was made", tree: concat(store("f", 4, 1), ops(doTruncate("f", 10)))},
			{why: "it is lost", tree: store("f", 4, 1), rule: "C3"},
			{why: "the new bytes are no zeros", tree: store("f", 10, 1), rule: "C3"},
		}},
		{name: "a cut, and then a longer size", before: ops(create, write(0, 10, 1), size(4), size(10)), trees: []after{
			{why: "the bytes came", tree: ops(create, write(0, 4, 1), size(10))},
			{why: "the bytes did not come", tree: ops(create, size(10))},
			{why: "the bytes that were cut are back", tree: store("f", 10, 1), rule: "C3"},
			{why: "it is shorter", tree: store("f", 4, 1), rule: "C3"},
		}},
		{name: "open with O_TRUNC", before: concat(store("f", 10, 1), ops(doOpenTrunc("f", 0))), trees: []after{
			{why: "it was made", tree: touch("f")},
			{why: "it is lost", tree: store("f", 10, 1), rule: "C3"},
		}},
		{name: "a cut to the size that the file has", before: ops(create, write(0, 10, 1), size(10)), trees: []after{
			{why: "nothing came", tree: touch("f")},
			{why: "a part came", tree: store("f", 5, 1)},
			{why: "all came", tree: store("f", 10, 1)},
			{why: "it is too long", tree: ops(create, write(0, 10, 1), size(11)), rule: "C3"},
		}},
		{name: "a write after a cut", before: concat(stored, ops(size(4), write(6, 2, 2))), trees: []after{
			{why: "it did not come", tree: store("f", 4, 1)},
			{why: "it came", tree: concat(stored, ops(size(4), write(6, 2, 2)))},
			{why: "a part came", tree: concat(stored, ops(size(4), write(6, 1, 2)))},
			{why: "the cut is lost", tree: store("f", 10, 1), rule: "C3"},
			{why: "the gap has the old bytes", tree: concat(stored, ops(size(6), write(6, 2, 2))), rule: "C3"},
			{why: "it is too short", tree: store("f", 3, 1), rule: "C3"},
		}},

		{name: "a cut in flight", before: store("f", 10, 1), call: inFlight(doTruncate("f", 4)), trees: []after{
			{why: "it was not made", tree: store("f", 10, 1)},
			{why: "it was made", tree: store("f", 4, 1)},
			{why: "it was made at another place", tree: store("f", 7, 1), rule: "C3"},
			{why: "there are zeros in place of a cut", tree: ops(create, write(0, 4, 1), size(10)), rule: "C3"},
		}},
		{name: "a write in flight", before: stored, call: inFlight(write(5, 10, 2)), trees: []after{
			{why: "it did not come", tree: store("f", 10, 1)},
			{why: "it came", tree: concat(stored, ops(write(5, 10, 2)))},
			{why: "a part inside the old size came", tree: concat(stored, ops(write(5, 3, 2)))},
			{why: "the start came", tree: concat(stored, ops(write(5, 7, 2)))},
			{why: "only the end came", tree: concat(stored, ops(write(12, 3, 2)))},
			{why: "it is at another place", tree: concat(stored, ops(write(1, 4, 2))), rule: "C3"},
			{why: "it is too long", tree: concat(stored, ops(write(5, 10, 2), size(16))), rule: "C3"},
		}},
		{name: "an append in flight", before: store("f", 10, 1), call: inFlight(doAppend("f", 6, 2)), trees: []after{
			{why: "it did not come", tree: store("f", 10, 1)},
			{why: "it came", tree: concat(store("f", 10, 1), ops(doAppend("f", 6, 2)))},
			{why: "a part came", tree: concat(store("f", 10, 1), ops(doAppend("f", 3, 2)))},
			{why: "the old bytes are gone", tree: store("f", 6, 2), rule: "C3"},
		}},
		{name: "an fsync in flight", before: ops(create, write(0, 10, 1)), call: inFlight(doFsync(0)), trees: []after{
			{why: "nothing came", tree: touch("f")},
			{why: "all came", tree: store("f", 10, 1)},
		}},
		{name: "a clean stop", isAsync: true, signal: "TERM", before: ops(create, write(0, 10, 1)), trees: []after{
			{why: "the client had not sent the bytes", tree: touch("f")},
			{why: "all came", tree: store("f", 10, 1)},
		}},

		// A cut that is later than the state is left out.
		{name: "async: a cut that was not stored", isAsync: true, before: concat(store("f", 10, 1), ops(doTruncate("f", 4), doMkdir("d"))), trees: []after{
			{why: "all", tree: concat(store("f", 4, 1), ops(doMkdir("d")))},
			{why: "without the last", tree: store("f", 4, 1)},
			{why: "without the cut", tree: store("f", 10, 1)},
			{why: "a later name without the cut", tree: concat(store("f", 10, 1), ops(doMkdir("d"))), rule: "C3"},
			{why: "a size that it never had", tree: store("f", 7, 1), rule: "C3"},
			{why: "without the cut, but with zeros", tree: ops(create, write(0, 4, 1), size(10)), rule: "C3"},
		}},
		{name: "async: a longer size that was not stored, and an fsync", isAsync: true, before: ops(create, write(0, 4, 1), doFsync(0), size(10), doFsync(0)), trees: []after{
			{why: "all", tree: ops(create, write(0, 4, 1), size(10))},
			{why: "without the longer size", tree: store("f", 4, 1)},
			{why: "another size", tree: ops(create, write(0, 4, 1), size(7)), rule: "C3"},
		}},
		{name: "async: an fsync after a cut that was not stored", isAsync: true, before: ops(create, write(0, 10, 1), size(4), doFsync(0)), trees: []after{
			{why: "all", tree: store("f", 4, 1)},
			{why: "without the cut", tree: store("f", 10, 1)},
			{why: "without the cut, and a part came", tree: store("f", 7, 1)},
			{why: "without the cut, and only the bytes above it are missing", tree: ops(create, write(0, 4, 1), write(8, 2, 1))},
			{why: "without the cut, and the confirmed bytes are missing", tree: ops(create, write(3, 7, 1)), rule: "C3"},
			{why: "it is too long", tree: ops(create, write(0, 10, 1), size(11)), rule: "C3"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, c.check)
	}
}

func TestATreeThatIsTooLargeIsNotReadToItsEnd(t *testing.T) {
	tree := newModel()
	for i := range maxSeen + 50 {
		tree.apply(doMkdir(fmt.Sprintf("d%d", i)))
	}
	d := &wreck{device: &memory{m: newModel()}}
	d.onCrash = func() { d.device = &memory{m: tree} }
	r := &recorder{device: d}
	a := runHistory(r, ops(doMkdir("d0"), doCrash("KILL", true, false)), never)
	if !a.isWrong() || a.Failure.Rule != "C2" {
		t.Errorf("got %v, want a wrong result by C2", a.Failure)
	}
	// mkdir, the crash, the listing of the root, and an lstat of each object.
	if len(r.calls) > 3+maxSeen {
		t.Errorf("%d calls were made, want at most %d", len(r.calls), 3+maxSeen)
	}
}

func TestTheTextIsThatOfTheLatestState(t *testing.T) {
	// The latest state that can be is after step 2, where e is there and d is too.
	before := ops(doMkdir("d"), doMkdir("e"), doChmod("e", 0o700))
	d := &wreck{device: &memory{m: newModel()}}
	tree := played(t, ops(doMkdir("e")))
	d.onCrash = func() { d.device = &memory{m: tree} }
	a := runHistoryOf(d, concat(before, ops(doCrash("KILL", true, false))), true, never)
	if !a.isWrong() || a.Failure.Rule != "C2" {
		t.Fatalf("got %v, want a wrong result by C2", a.Failure)
	}
	if !strings.Contains(a.Failure.Text, "after the step 2") {
		t.Errorf("the text is not that of the state after the step 2: %s", a.Failure.Text)
	}

	// The crash is step 1, so the call in flight is step 2.
	cases := []struct {
		call harness.Op
		tree []harness.Op
		rule string
		text string
	}{
		{doMkdir("d"), ops(doMkdir("a"), harness.Op{Kind: harness.OpMkdir, Path: "d", Mode: 0o700}), "C2", "after the step 2"},
		// Only the state without the mode has these names, and there the file is empty.
		{doCreate("f", 0), ops(doMkdir("a"), harness.Op{Kind: harness.OpCreate, Path: "f", Mode: 0o600}, doWrite(0, 0, 3, 1)), "C3", "in the middle of the step 2"},
	}
	for _, c := range cases {
		d := &wreck{device: &memory{m: newModel()}}
		tree := played(t, c.tree)
		d.onCrash = func() { d.device = &memory{m: tree} }
		a := runHistory(d, ops(doMkdir("a"), doCrash("KILL", true, true), c.call), never)
		if !a.isWrong() || a.Failure.Rule != c.rule {
			t.Errorf("%s in flight: got %v, want a wrong result by %s", show(c.call), a.Failure, c.rule)
			continue
		}
		if !strings.Contains(a.Failure.Text, c.text) {
			t.Errorf("%s in flight: the text does not have %q: %s", show(c.call), c.text, a.Failure.Text)
		}
	}
}
