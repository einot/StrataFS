package mounttest

// A simulated client and a simulated strata, for many seeds. The judgement must
// accept everything that a right strata can leave after a crash, and must refuse
// it once something durable is taken away. This is the guard against false
// alarms.
//
// What the two share is the model of model_test.go. The simulation takes from it
// the answers before the crash, and whether the call in flight succeeds. The
// judgement in lost_test.go uses it to know which calls succeed and what they
// change. So a fault of the model in that can stay hidden here.
//
// Both also take the written bytes from harness.Fill, and the runner of
// run_test.go calls both. They share nothing else: what strata and the client
// have, what is stored, sent, lost and sent again, and what must be durable is
// written here a second time.
//
// The client keeps what was written in pages. It sends them in any order, at any
// time, or never. strata keeps what it has in memory, and a point stores all of
// it. A COMMIT makes a point, and one can come at any other moment too.
//
// Spec: ADR 0075 §5 (what each kind promises), §8 (C1, C2, C3), and the ADRs
// 0042 and 0068 §6 that they name

import (
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"stratafs.test/mounttest/harness"
)

// simObject is one object that strata has. Its data is never changed in place.
type simObject struct {
	kind   string
	mode   uint32
	target string
	data   []byte
}

// simState is all that strata has at one moment.
type simState struct {
	names   map[string]int
	objects map[int]simObject
}

func (s simState) clone() simState {
	return simState{names: maps.Clone(s.names), objects: maps.Clone(s.objects)}
}

// simSpan is a part of a page, by offsets in the file.
type simSpan struct{ lo, hi int64 }

// simFile is what the client knows of a file.
type simFile struct {
	data []byte
	// sure says of each byte that a call confirmed it and no write came after.
	sure []bool
	// dirty has what the client did not send, and unstable what it sent and must
	// send again if strata starts anew. Both go by the number of the page.
	dirty, unstable map[int64]simSpan
	wasCut          bool
}

// simName is what a name leads to, and since when.
type simName struct {
	id    int
	mode  uint32
	since int
}

// simCut ends a call in the middle, because strata has ended.
type simCut struct{}

type sim struct {
	rng     *rand.Rand
	page    int64
	isAsync bool
	// isLazy says that strata makes no point between two calls, and none after a
	// change that need not be durable at once. So more can be lost.
	isLazy bool
	// answers gives the results of a filesystem that never crashes.
	answers *memory

	live, stored simState
	files        map[int]*simFile
	slots        [harness.Slots]int
	lastID       int

	// step is the number of the last answered step, and counts from 1.
	step int
	// left is the number of requests until strata ends, or -1.
	left       int
	isInFlight bool
	hasCrashed bool

	// safe is the last step whose changes of names and modes must be durable.
	safe      int
	names     map[string]simName
	lastWrite map[int]int

	// used has each value that was ever written at an offset, and largest is the
	// largest size of any file. used is nil if nobody needs it.
	used    map[int64]map[byte]bool
	largest int64

	// spoil changes what is there after a crash with a lost client.
	spoil func(s *sim, call *harness.Op)
}

func newSim(seed uint64, page int64, isAsync bool) *sim {
	empty := simState{names: map[string]int{}, objects: map[int]simObject{}}
	s := &sim{
		rng:       rand.New(rand.NewPCG(seed, 7)),
		page:      page,
		isAsync:   isAsync,
		answers:   &memory{m: newModel()},
		live:      empty,
		stored:    empty.clone(),
		files:     map[int]*simFile{},
		left:      -1,
		names:     map[string]simName{},
		lastWrite: map[int]int{},
	}
	s.isLazy = s.oneIn(2)
	return s
}

// oneIn is true one time in n.
func (s *sim) oneIn(n int) bool { return s.rng.IntN(n) == 0 }

// request is the moment at which a request reaches strata.
func (s *sim) request() {
	if s.left == 0 {
		panic(simCut{})
	}
	if s.left > 0 {
		s.left--
	}
}

// point stores all that strata has.
func (s *sim) point() { s.stored = s.live.clone() }

// change is a request that changes a name or an attribute.
func (s *sim) change(do func(st simState)) {
	s.request()
	do(s.live)
	if !s.isAsync || (!s.isLazy && s.oneIn(6)) {
		s.point()
	}
}

func simWrite(old []byte, at int64, p []byte) []byte {
	b := make([]byte, max(int64(len(old)), at+int64(len(p))))
	copy(b, old)
	copy(b[at:], p)
	return b
}

func simResize(old []byte, size int64) []byte {
	b := make([]byte, size)
	copy(b, old)
	return b
}

func addSpan(pages map[int64]simSpan, page int64, add simSpan) {
	if have, isThere := pages[page]; isThere {
		add = simSpan{min(have.lo, add.lo), max(have.hi, add.hi)}
	}
	pages[page] = add
}

func clipSpans(pages map[int64]simSpan, size int64) {
	for page, part := range pages {
		if part.lo >= size {
			delete(pages, page)
		} else {
			pages[page] = simSpan{part.lo, min(part.hi, size)}
		}
	}
}

// send sends what is dirty in one page, as the client has it now.
func (s *sim) send(id int, page int64) {
	f := s.files[id]
	part := f.dirty[page]
	s.request()
	o := s.live.objects[id]
	o.data = simWrite(o.data, part.lo, f.data[part.lo:part.hi])
	s.live.objects[id] = o
	delete(f.dirty, page)
	switch s.rng.IntN(8) {
	case 0:
		s.point() // a stable WRITE, for which no COMMIT comes
		return
	case 1:
		s.point()
	}
	addSpan(f.unstable, page, part)
}

func (s *sim) dirtyPages(id int) []int64 {
	pages := slices.Sorted(maps.Keys(s.files[id].dirty))
	s.rng.Shuffle(len(pages), func(i, j int) { pages[i], pages[j] = pages[j], pages[i] })
	return pages
}

func (s *sim) sendSome(id int) {
	for _, page := range s.dirtyPages(id) {
		if s.oneIn(2) {
			s.send(id, page)
		}
	}
}

func (s *sim) sendAll(id int) {
	for _, page := range s.dirtyPages(id) {
		s.send(id, page)
	}
}

// flush sends all, and then a COMMIT if anything needs one. So it sends nothing
// if all was sent and committed before.
func (s *sim) flush(id int) {
	s.sendAll(id)
	if f := s.files[id]; len(f.unstable) > 0 {
		s.request()
		s.point()
		clear(f.unstable)
	}
}

// idle is what happens between two calls.
func (s *sim) idle() {
	for _, id := range slices.Sorted(maps.Keys(s.files)) {
		f := s.files[id]
		if len(f.dirty) == 0 && len(f.unstable) == 0 {
			continue
		}
		switch s.rng.IntN(8) {
		case 0, 1:
			s.sendSome(id)
		case 2:
			s.flush(id)
		}
	}
	if !s.isLazy && s.oneIn(12) {
		s.point()
	}
}

func (s *sim) newFile() int {
	s.lastID++
	s.files[s.lastID] = &simFile{dirty: map[int64]simSpan{}, unstable: map[int64]simSpan{}}
	return s.lastID
}

func (s *sim) write(id int, at int64, fill uint64, from, length int64) {
	p := make([]byte, length)
	harness.Fill(fill, from, p)
	f := s.files[id]
	f.data = simWrite(f.data, at, p)
	f.sure = append(f.sure, make([]bool, len(f.data)-len(f.sure))...)
	clear(f.sure[at : at+length])
	s.largest = max(s.largest, int64(len(f.data)))
	if s.used != nil {
		for i, b := range p {
			offset := at + int64(i)
			if s.used[offset] == nil {
				s.used[offset] = map[byte]bool{}
			}
			s.used[offset][b] = true
		}
	}
	for page := at / s.page; page*s.page < at+length; page++ {
		addSpan(f.dirty, page, simSpan{max(at, page*s.page), min(at+length, (page+1)*s.page)})
	}
	if !s.isInFlight {
		s.lastWrite[id] = s.step
	}
}

// confirm is a call that has succeeded after a flush. Nobody knows that of a
// call in flight.
func (s *sim) confirm(id int) {
	if s.isInFlight {
		return
	}
	f := s.files[id]
	for i := range f.sure {
		f.sure[i] = true
	}
	s.safe = max(s.safe, s.lastWrite[id])
}

func (s *sim) cut(id int, size int64) {
	f := s.files[id]
	if size == int64(len(f.data)) {
		return
	}
	f.wasCut = true
	delete(s.lastWrite, id)
	switch s.rng.IntN(3) {
	case 0:
		s.flush(id)
	case 1:
		s.sendSome(id)
	}
	s.change(func(st simState) {
		o := st.objects[id]
		o.data = simResize(o.data, size)
		st.objects[id] = o
	})
	f.data = simResize(f.data, size)
	sure := make([]bool, size)
	copy(sure, f.sure)
	f.sure = sure
	clipSpans(f.dirty, size)
	clipSpans(f.unstable, size)
	s.largest = max(s.largest, size)
}

// put is a request that makes one object.
func (s *sim) put(path string, id int, o simObject) {
	s.change(func(st simState) {
		st.names[path] = id
		st.objects[id] = o
	})
}

func (s *sim) chmod(id int, mode uint32) {
	s.change(func(st simState) {
		o := st.objects[id]
		o.mode = mode
		st.objects[id] = o
	})
}

// isAtOrBelow says whether path is top or is in it.
func isAtOrBelow(path, top string) bool {
	return path == top || strings.HasPrefix(path, top+"/")
}

// effect makes a call that succeeds. strata can end at each request.
func (s *sim) effect(op harness.Op) {
	switch op.Kind {
	case harness.OpCreate:
		// The mode comes in a second request.
		id := s.newFile()
		s.put(op.Path, id, simObject{kind: typeFile, mode: s.rng.Uint32N(0o1000)})
		s.chmod(id, op.Mode)
		s.slots[op.Slot] = id
	case harness.OpOpenTrunc:
		id, isThere := s.live.names[op.Path]
		if isThere {
			s.cut(id, 0)
		} else {
			id = s.newFile()
			s.put(op.Path, id, simObject{kind: typeFile, mode: op.Mode})
		}
		s.slots[op.Slot] = id
	case harness.OpOpen:
		s.slots[op.Slot] = s.live.names[op.Path]
	case harness.OpClose:
		s.flush(s.slots[op.Slot])
		s.confirm(s.slots[op.Slot])
		s.slots[op.Slot] = 0
	case harness.OpFsync:
		s.flush(s.slots[op.Slot])
		s.confirm(s.slots[op.Slot])
	case harness.OpWrite:
		s.write(s.slots[op.Slot], op.Off, op.Fill, op.Off, op.Len)
	case harness.OpAppend:
		id := s.live.names[op.Path]
		s.write(id, int64(len(s.files[id].data)), op.Fill, 0, op.Len)
		s.flush(id)
		s.confirm(id)
	case harness.OpTruncate:
		s.cut(s.live.names[op.Path], op.Len)
	case harness.OpFtruncate:
		s.cut(s.slots[op.Slot], op.Len)
	case harness.OpReadAll:
		s.sendAll(s.live.names[op.Path])
	case harness.OpMkdir:
		s.lastID++
		s.put(op.Path, s.lastID, simObject{kind: typeDir, mode: op.Mode})
	case harness.OpSymlink:
		s.lastID++
		s.put(op.Path, s.lastID, simObject{kind: typeLink, mode: 0o777, target: op.To})
	case harness.OpRmdir, harness.OpUnlink:
		s.change(func(st simState) { delete(st.names, op.Path) })
	case harness.OpChmod:
		s.chmod(s.live.names[op.Path], op.Mode)
	case harness.OpRename:
		if op.Path == op.To {
			return
		}
		s.change(func(st simState) {
			delete(st.names, op.To)
			for _, path := range slices.Collect(maps.Keys(st.names)) {
				if isAtOrBelow(path, op.Path) {
					id := st.names[path]
					delete(st.names, path)
					st.names[op.To+strings.TrimPrefix(path, op.Path)] = id
				}
			}
		})
	}
}

// note keeps since when each name is as it is.
func (s *sim) note() {
	for path, id := range s.live.names {
		mode := s.live.objects[id].mode
		if have, isThere := s.names[path]; !isThere || have.id != id || have.mode != mode {
			s.names[path] = simName{id: id, mode: mode, since: s.step}
		}
	}
	for path := range s.names {
		if _, isThere := s.live.names[path]; !isThere {
			delete(s.names, path)
		}
	}
}

// read answers from what strata has.
func (s *sim) read(op harness.Op) harness.Result {
	if op.Kind == harness.OpList {
		var res harness.Result
		for _, path := range slices.Sorted(maps.Keys(s.live.names)) {
			dir, name := "", path
			if i := strings.LastIndexByte(path, '/'); i >= 0 {
				dir, name = path[:i], path[i+1:]
			}
			if dir == op.Path {
				res.Entries = append(res.Entries, harness.Entry{Name: name, Type: s.live.objects[s.live.names[path]].kind})
			}
		}
		return res
	}
	id, isThere := s.live.names[op.Path]
	if !isThere {
		return harness.Result{Errno: "ENOENT"}
	}
	o := s.live.objects[id]
	switch op.Kind {
	case harness.OpLstat:
		return harness.Result{Type: o.kind, Mode: o.mode, Size: int64(len(o.data))}
	case harness.OpReadlink:
		return harness.Result{Target: o.target}
	case harness.OpReadAll:
		if o.mode&0o400 == 0 {
			return harness.Result{Errno: "EACCES"}
		}
		return harness.Result{N: int64(len(o.data)), Data: o.data}
	}
	return harness.Result{Errno: "the simulation has no such read"}
}

func (s *sim) Do(op harness.Op) (harness.Result, error) {
	if s.hasCrashed {
		return s.read(op), nil
	}
	s.step++
	s.idle()
	res, err := s.answers.Do(op)
	if err != nil || res.Errno != "" {
		return res, err
	}
	s.effect(op)
	s.note()
	// What strata has is what the model says, if the client has sent all. So each
	// of these reads also checks the simulation.
	switch op.Kind {
	case harness.OpList, harness.OpReadlink, harness.OpReadAll:
		return s.read(op), nil
	case harness.OpLstat:
		if f := s.files[s.live.names[op.Path]]; f == nil || len(f.dirty) == 0 {
			return s.read(op), nil
		}
	}
	return res, nil
}

// startAnew is a new start after an end. The client sends again what was not
// committed.
func (s *sim) startAnew() {
	s.live = s.stored.clone()
	for _, f := range s.files {
		for page, part := range f.unstable {
			addSpan(f.dirty, page, part)
		}
		clear(f.unstable)
	}
}

func (s *sim) Restart() error {
	s.step++
	s.idle()
	s.point()
	s.startAnew()
	s.safe = s.step
	return nil
}

// Remount finds every file closed, so the client has nothing left to send.
// strata does not stop, so this is no point, and a crash can still take names
// and modes from before it.
func (s *sim) Remount() error {
	s.step++
	return nil
}

// tillTheEnd runs do until strata ends.
func (s *sim) tillTheEnd(do func()) {
	defer func() {
		s.left = -1
		if r := recover(); r != nil {
			if _, isCut := r.(simCut); !isCut {
				panic(r)
			}
		}
	}()
	do()
}

func (s *sim) Crash(op harness.Op, call *harness.Op) (harness.Result, error) {
	isClean := op.Signal == "TERM" || op.Signal == "INT"
	s.idle()
	if op.Lost {
		s.isInFlight = true
		if call != nil {
			res, err := s.answers.Do(*call)
			if err != nil {
				return res, err
			}
			if res.Errno == "" {
				if !s.oneIn(4) {
					s.left = s.rng.IntN(6)
				}
				s.tillTheEnd(func() {
					s.effect(*call)
					s.idle()
				})
			}
		}
		if isClean {
			s.point()
		}
		if isClean || !s.isAsync {
			s.safe = s.step
		}
		s.live = s.stored.clone()
		s.hasCrashed = true
		if s.spoil != nil {
			s.spoil(s, call)
		}
		return harness.Result{}, nil
	}

	s.step++ // the crash is a step too
	end := func() {
		if isClean {
			s.point()
		}
		s.startAnew()
	}
	if call == nil {
		end()
		return harness.Result{}, nil
	}
	s.step++
	res, err := s.answers.Do(*call)
	if err != nil || res.Errno != "" {
		end()
		return res, err
	}
	// strata got the call before it ended, or only after the new start.
	isBefore := s.oneIn(2)
	if isBefore {
		s.effect(*call)
	}
	end()
	if !isBefore {
		s.effect(*call)
	}
	s.note()
	if isBefore {
		switch call.Kind {
		case harness.OpMkdir, harness.OpSymlink:
			return harness.Result{Errno: "EEXIST"}, nil
		case harness.OpUnlink, harness.OpRmdir:
			return harness.Result{Errno: "ENOENT"}, nil
		case harness.OpRename:
			if call.Path != call.To {
				return harness.Result{Errno: "ENOENT"}, nil
			}
		}
	}
	return res, nil
}

// durable gives the names that must be there after the crash, whatever the
// client and strata did, and that the call in flight does not touch.
func (s *sim) durable(call *harness.Op) []string {
	var list []string
	for _, path := range slices.Sorted(maps.Keys(s.names)) {
		isTouched := false
		if call != nil {
			for _, other := range []string{call.Path, call.To} {
				if other != "" && (isAtOrBelow(path, other) || isAtOrBelow(other, path)) {
					isTouched = true
				}
			}
		}
		if s.names[path].since <= s.safe && !isTouched {
			list = append(list, path)
		}
	}
	return list
}

func (s *sim) kindOf(path string) string { return s.live.objects[s.live.names[path]].kind }

// spoiler takes something durable away, or adds what nobody made. It gives
// false if there is nothing that it can change.
type spoiler struct {
	name string
	rule string
	do   func(s *sim, rng *rand.Rand, call *harness.Op) bool
}

func pickOne[T any](rng *rand.Rand, list []T) (T, bool) {
	if len(list) == 0 {
		var none T
		return none, false
	}
	return list[rng.IntN(len(list))], true
}

var spoilers = []spoiler{
	{"a durable name is gone", "C2", func(s *sim, rng *rand.Rand, call *harness.Op) bool {
		top, ok := pickOne(rng, s.durable(call))
		if ok {
			maps.DeleteFunc(s.live.names, func(path string, _ int) bool { return isAtOrBelow(path, top) })
		}
		return ok
	}},
	{"a durable name has another mode", "C2", func(s *sim, rng *rand.Rand, call *harness.Op) bool {
		path, ok := pickOne(rng, slices.DeleteFunc(s.durable(call), func(path string) bool { return s.kindOf(path) == typeLink }))
		if ok {
			id := s.live.names[path]
			o := s.live.objects[id]
			o.mode ^= 0o011
			s.live.objects[id] = o
		}
		return ok
	}},
	{"a durable symbolic link has another target", "C2", func(s *sim, rng *rand.Rand, call *harness.Op) bool {
		path, ok := pickOne(rng, slices.DeleteFunc(s.durable(call), func(path string) bool { return s.kindOf(path) != typeLink }))
		if ok {
			id := s.live.names[path]
			o := s.live.objects[id]
			o.target += "?"
			s.live.objects[id] = o
		}
		return ok
	}},
	{"there is a name that nobody made", "C2", func(s *sim, _ *rand.Rand, _ *harness.Op) bool {
		s.live.names["zz"] = -1
		s.live.objects[-1] = simObject{kind: typeFile, mode: 0o644}
		return true
	}},
	{"a confirmed byte is another one", "C3", func(s *sim, rng *rand.Rand, _ *harness.Op) bool {
		type spot struct {
			id int
			at int
		}
		var spots []spot
		for _, path := range slices.Sorted(maps.Keys(s.live.names)) {
			id := s.live.names[path]
			f, o := s.files[id], s.live.objects[id]
			if f == nil || o.mode&0o400 == 0 {
				continue
			}
			for i := range min(len(f.sure), len(o.data)) {
				if f.sure[i] {
					spots = append(spots, spot{id, i})
				}
			}
		}
		one, ok := pickOne(rng, spots)
		if !ok {
			return false
		}
		// A value that no write ever put there is legal in no state.
		bad := byte(1)
		for s.used[int64(one.at)][bad] {
			bad++
		}
		o := s.live.objects[one.id]
		o.data = simWrite(o.data, int64(one.at), []byte{bad})
		s.live.objects[one.id] = o
		return true
	}},
	{"a file is larger than any was", "C3", func(s *sim, rng *rand.Rand, _ *harness.Op) bool {
		var ids []int
		for _, path := range slices.Sorted(maps.Keys(s.live.names)) {
			if s.kindOf(path) == typeFile {
				ids = append(ids, s.live.names[path])
			}
		}
		id, ok := pickOne(rng, ids)
		if ok {
			o := s.live.objects[id]
			o.data = simResize(o.data, s.largest+1)
			s.live.objects[id] = o
		}
		return ok
	}},
	{"the last confirmed byte is gone", "C3", func(s *sim, rng *rand.Rand, call *harness.Op) bool {
		path, ok := pickOne(rng, slices.DeleteFunc(s.durable(call), func(path string) bool {
			f := s.files[s.live.names[path]]
			return f == nil || f.wasCut || len(f.data) == 0 || slices.Contains(f.sure, false)
		}))
		if ok {
			id := s.live.names[path]
			o := s.live.objects[id]
			o.data = simResize(o.data, int64(len(o.data))-1)
			s.live.objects[id] = o
		}
		return ok
	}},
}

// smallCall gives any call on a few names. Many are not possible, and the runner
// skips those.
func smallCall(rng *rand.Rand, fill uint64) harness.Op {
	paths := []string{"a", "b", "d", "e", "d/a", "d/b", "e/d"}
	path := func() string { return paths[rng.IntN(len(paths))] }
	slot := rng.IntN(3)
	size := int64(rng.IntN(28))
	fileMode := []uint32{0o600, 0o644, 0o666}[rng.IntN(3)]
	switch rng.IntN(48) {
	case 0, 1, 2, 3, 4:
		return harness.Op{Kind: harness.OpCreate, Path: path(), Slot: slot, Mode: fileMode}
	case 5, 6, 7:
		return doOpen(path(), slot)
	case 8, 9:
		return harness.Op{Kind: harness.OpOpenTrunc, Path: path(), Slot: slot, Mode: fileMode}
	case 10, 11, 12:
		return doClose(slot)
	case 13, 14, 15, 16:
		return doFsync(slot)
	case 17, 18, 19, 20:
		return doFtruncate(slot, size)
	case 21, 22:
		return doTruncate(path(), size)
	case 23, 24:
		return doAppend(path(), int64(1+rng.IntN(6)), fill)
	case 25, 26, 27, 28:
		return harness.Op{Kind: harness.OpMkdir, Path: path(), Mode: []uint32{0o700, 0o755}[rng.IntN(2)]}
	case 29:
		return doPath(harness.OpRmdir, path())
	case 30, 31:
		return doPath(harness.OpUnlink, path())
	case 32, 33, 34:
		return doRename(path(), path())
	case 35, 36:
		return doSymlink(path(), []string{"x", "y"}[rng.IntN(2)])
	case 37:
		return doChmod(path(), fileMode|0o100)
	case 38:
		return doPath(harness.OpReadAll, path())
	case 39:
		return doPath(harness.OpLstat, path())
	}
	return doWrite(slot, int64(rng.IntN(20)), int64(1+rng.IntN(10)), fill)
}

// smallHistory has a crash, and after it calls that run only if the client
// stays.
func smallHistory(rng *rand.Rand, row crashRow) []harness.Op {
	var list []harness.Op
	add := func(n int) {
		for range n {
			list = append(list, smallCall(rng, uint64(len(list)+1)))
		}
	}
	add(5 + rng.IntN(30))
	if rng.IntN(4) == 0 {
		list = append(list, harness.Op{Kind: harness.OpRestart})
		add(rng.IntN(20))
	}
	if rng.IntN(4) == 0 {
		list = append(list, harness.Op{Kind: harness.OpRemount})
		add(1 + rng.IntN(8))
	}
	list = append(list, doCrash(row.signal, row.isLost, row.isDuring))
	add(12)
	return append(list, harness.Op{Kind: harness.OpRemount})
}

func logSteps(t *testing.T, list []harness.Op) {
	t.Helper()
	for i, op := range list {
		t.Logf("%d %s", i, show(op))
	}
}

func TestTheJudgementAcceptsARightStrata(t *testing.T) {
	const seeds = 1500
	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			spoiled := map[string]int{}
			for seed := uint64(1); seed <= seeds; seed++ {
				rng := rand.New(rand.NewPCG(seed, 1))
				row, _ := pickOne(rng, crashRows[k.name])
				history := smallHistory(rng, row)
				run := func(spoil func(s *sim, call *harness.Op)) attempt {
					s := newSim(seed, 4, k.isAsync())
					s.used = map[int64]map[byte]bool{}
					s.spoil = spoil
					return runHistoryOf(s, history, k.isAsync(), never)
				}
				if a := run(nil); a.Failure != nil {
					logSteps(t, a.Ran)
					t.Fatalf("seed %d, %s: a right strata is refused: %s %s: %s", seed, row.name(), a.Failure.Class, a.Failure.Rule, a.Failure.Text)
				}
				if !row.isLost {
					continue
				}
				for range 2 {
					bad, _ := pickOne(rng, spoilers)
					isSpoiled := false
					a := run(func(s *sim, call *harness.Op) { isSpoiled = bad.do(s, rng, call) })
					if !isSpoiled {
						continue
					}
					spoiled[bad.name]++
					if !a.isWrong() || a.Failure.Rule != bad.rule {
						logSteps(t, a.Ran)
						t.Fatalf("seed %d, %s: %s: got %v, want a wrong result by %s", seed, row.name(), bad.name, a.Failure, bad.rule)
					}
				}
			}
			for _, bad := range spoilers {
				if spoiled[bad.name] < 5 {
					t.Errorf("%s: only %d times, so this showed too little", bad.name, spoiled[bad.name])
				}
			}
		})
	}
}

// The histories that TestCrash runs, with their many objects and large files.
func TestTheJudgementAcceptsTheDrawnCrashes(t *testing.T) {
	for _, k := range kinds {
		for _, row := range crashRows[k.name] {
			a := runHistoryOf(newSim(row.seed, 1<<14, k.isAsync()), drawCrash(row.seed, row), k.isAsync(), never)
			if a.Failure != nil {
				t.Errorf("%s, %s: a right strata is refused at step %d: %s %s: %s", k.name, row.name(), a.Failure.Step, a.Failure.Class, a.Failure.Rule, a.Failure.Text)
			}
		}
	}
}
