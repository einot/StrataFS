package mounttest

// The model: a filesystem in memory that says for each call whether it is
// possible, and which one result is legal.
//
// Every expected result here comes from the documents that ADR 0075 §6 names,
// never from the code of strata. A case that no document settles is not
// possible, so it is skipped.
//
// Spec: ADR 0075 §6 (the rules M1 to M8, the table of errors, what is left out)

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"unicode/utf8"

	"stratafs.test/mounttest/harness"
)

const (
	typeFile = "file"
	typeDir  = "dir"
	typeLink = "symlink"
)

// maxName is the most bytes of a name (M6). maxFile is the most bytes of a
// file (ADR 0075 §7).
const (
	maxName = 255
	maxFile = 1 << 20
)

type node struct {
	kind   string
	mode   uint32
	data   []byte
	target string
	kids   map[string]*node
}

func (n *node) resize(size int64) {
	have := int64(len(n.data))
	if size <= have {
		n.data = n.data[:size]
		return
	}
	n.data = append(n.data, make([]byte, size-have)...)
}

func (n *node) writeAt(off int64, p []byte) {
	if end := off + int64(len(p)); end > int64(len(n.data)) {
		n.resize(end)
	}
	copy(n.data[off:], p)
}

func (n *node) names() []string {
	names := make([]string, 0, len(n.kids))
	for name := range n.kids {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// height is the number of levels of directories below a directory.
func (n *node) height() int {
	h := 0
	for _, kid := range n.kids {
		if kid.kind == typeDir {
			h = max(h, 1+kid.height())
		}
	}
	return h
}

type model struct {
	root  *node
	slots [harness.Slots]*node

	// event is the rule of the last restart (M7) or new mount (M8), or "".
	event string

	// calls counts the calls that can change something. changedAt and failedAt
	// have, for each path, the number of the last one that named it and that
	// succeeded or failed since the event.
	calls     int
	changedAt map[string]int
	failedAt  map[string]int

	// replaced has the paths whose last change was a rename onto an object (M5).
	replaced map[string]bool
}

func newModel() *model {
	return &model{
		root:      newDir(0o755),
		changedAt: map[string]int{},
		failedAt:  map[string]int{},
		replaced:  map[string]bool{},
	}
}

func newDir(mode uint32) *node {
	return &node{kind: typeDir, mode: mode, kids: map[string]*node{}}
}

// object is one object below the root.
type object struct {
	path string
	node *node
}

// all gives each object below the root, sorted by name in each directory, and
// a directory before what it holds.
func (m *model) all() []object {
	var list []object
	var walk func(prefix string, dir *node)
	walk = func(prefix string, dir *node) {
		for _, name := range dir.names() {
			kid := dir.kids[name]
			list = append(list, object{path: prefix + name, node: kid})
			if kid.kind == typeDir {
				walk(prefix+name+"/", kid)
			}
		}
	}
	walk("", m.root)
	return list
}

// at gives the object at path, or nil. It follows no symbolic link.
func (m *model) at(path string) *node {
	if path == "" {
		return m.root
	}
	cur := m.root
	for _, name := range strings.Split(path, "/") {
		if cur = cur.kids[name]; cur == nil {
			return nil
		}
	}
	return cur
}

func (m *model) pathOf(n *node) string {
	for _, o := range m.all() {
		if o.node == n {
			return o.path
		}
	}
	return ""
}

// fingerprint is equal for two models with the same state.
func (m *model) fingerprint() string {
	var b strings.Builder
	for _, o := range m.all() {
		h := fnv.New64a()
		h.Write(o.node.data)
		fmt.Fprintf(&b, "%q %s %o %d %x %q\n", o.path, o.node.kind, o.node.mode, len(o.node.data), h.Sum64(), o.node.target)
	}
	for i, n := range m.slots {
		if n != nil {
			fmt.Fprintf(&b, "slot %d %q\n", i, m.pathOf(n))
		}
	}
	return b.String()
}

func (m *model) isOpen(n *node) bool {
	return slices.Contains(m.slots[:], n)
}

// movesOpenFile says whether a call renames an open file, or a directory with an
// open file in it (ADR 0075 §8).
func (m *model) movesOpenFile(op harness.Op) bool {
	if op.Kind != harness.OpRename || op.Path == op.To {
		return false
	}
	return slices.ContainsFunc(m.slots[:], func(n *node) bool {
		if n == nil {
			return false
		}
		path := m.pathOf(n)
		return path == op.Path || strings.HasPrefix(path, op.Path+"/")
	})
}

func (m *model) isFree(slot int) bool {
	return slot >= 0 && slot < harness.Slots && m.slots[slot] == nil
}

// after says that strata was restarted ("M7") or mounted anew ("M8").
func (m *model) after(event string) {
	m.event = event
	clear(m.changedAt)
	clear(m.failedAt)
	clear(m.replaced)
}

func goodName(name string) bool {
	return name != "" && name != "." && name != ".." && utf8.ValidString(name) && !strings.Contains(name, "\x00")
}

func goodTarget(target string) bool {
	return target != "" && len(target) <= maxName && utf8.ValidString(target) && !strings.Contains(target, "\x00")
}

func goodMode(kind string, mode uint32) bool {
	if mode&^0o777 != 0 {
		return false
	}
	if kind == typeDir {
		return mode&0o700 == 0o700
	}
	return mode&0o600 == 0o600
}

// makes says whether a call may name a new object by its Path.
func makes(k harness.OpKind) bool {
	switch k {
	case harness.OpCreate, harness.OpOpenTrunc, harness.OpMkdir, harness.OpSymlink:
		return true
	}
	return false
}

// bySlot says whether a call names its file by a slot.
func bySlot(k harness.OpKind) bool {
	switch k {
	case harness.OpClose, harness.OpFsync, harness.OpWrite, harness.OpRead, harness.OpFtruncate:
		return true
	}
	return false
}

// changes says whether a call that succeeds changes the filesystem.
func changes(k harness.OpKind) bool {
	switch k {
	case harness.OpWrite, harness.OpAppend, harness.OpFtruncate, harness.OpTruncate, harness.OpUnlink,
		harness.OpRmdir, harness.OpRename, harness.OpChmod:
		return true
	}
	return makes(k)
}

// place is what a path leads to. If errno is set, the path itself is at fault.
type place struct {
	parent *node
	name   string
	node   *node
	errno  string
}

// find follows a path. It gives false if the model leaves the path out: a name
// that §6 excludes, a symbolic link on the way, or two errors that both fit.
func (m *model) find(path string, isNew bool) (place, bool) {
	parts := strings.Split(path, "/")
	for i, name := range parts {
		if !goodName(name) {
			return place{}, false
		}
		// No directory holds a name that is too long. So on the way, and for a call
		// that names no new object, ENOENT and ENAMETOOLONG both fit.
		if len(name) > maxName && (i < len(parts)-1 || !isNew) {
			return place{}, false
		}
	}
	last := parts[len(parts)-1]
	cur := m.root
	for _, name := range parts[:len(parts)-1] {
		next := cur.kids[name]
		errno := ""
		switch {
		case next == nil:
			errno = "ENOENT"
		case next.kind == typeFile:
			errno = "ENOTDIR"
		case next.kind == typeLink:
			return place{}, false
		}
		if errno != "" {
			return place{errno: errno}, len(last) <= maxName
		}
		cur = next
	}
	p := place{parent: cur, name: last, node: cur.kids[last]}
	if len(last) > maxName {
		p.errno = "ENAMETOOLONG"
	}
	return p, true
}

// leftOut is the answer for a call that is not possible.
func leftOut() (harness.Result, bool) {
	return harness.Result{}, false
}

func fails(errno string) (harness.Result, bool) {
	return harness.Result{Errno: errno}, true
}

func succeeds() (harness.Result, bool) {
	return harness.Result{}, true
}

func listing(dir *node) (harness.Result, bool) {
	entries := make([]harness.Entry, 0, len(dir.kids))
	for _, name := range dir.names() {
		entries = append(entries, harness.Entry{Name: name, Type: dir.kids[name].kind})
	}
	return harness.Result{Entries: entries}, true
}

// expect gives the one legal result of a call. It gives false if the call is
// not possible. It changes nothing.
func (m *model) expect(op harness.Op) (harness.Result, bool) {
	switch {
	case bySlot(op.Kind):
		return m.expectBySlot(op)
	case op.Kind == harness.OpRename:
		return m.expectRename(op)
	case op.Path == "" && op.Kind == harness.OpList:
		return listing(m.root)
	case op.Path == "" || !m.hasGoodArguments(op):
		return leftOut()
	}
	p, ok := m.find(op.Path, makes(op.Kind))
	switch {
	case !ok:
		return leftOut()
	case p.errno != "":
		return fails(p.errno)
	case p.node != nil:
		return m.expectOf(op, p.node)
	case makes(op.Kind):
		return succeeds()
	}
	return fails("ENOENT")
}

// hasGoodArguments judges all of a call but its path. It is false for a kind
// that is no call by a path.
func (m *model) hasGoodArguments(op harness.Op) bool {
	switch op.Kind {
	case harness.OpCreate, harness.OpOpenTrunc:
		return m.isFree(op.Slot) && goodMode(typeFile, op.Mode)
	case harness.OpOpen:
		return m.isFree(op.Slot)
	case harness.OpMkdir:
		return goodMode(typeDir, op.Mode)
	case harness.OpSymlink:
		return goodTarget(op.To)
	case harness.OpChmod:
		return op.Mode&^0o777 == 0
	case harness.OpAppend:
		return op.Len > 0 && op.Len <= maxFile
	case harness.OpTruncate:
		return op.Len >= 0 && op.Len <= maxFile
	case harness.OpRmdir, harness.OpUnlink, harness.OpReadlink, harness.OpLstat, harness.OpList, harness.OpReadAll:
		return true
	}
	return false
}

func (m *model) expectBySlot(op harness.Op) (harness.Result, bool) {
	if op.Slot < 0 || op.Slot >= harness.Slots || m.slots[op.Slot] == nil {
		return leftOut()
	}
	n := m.slots[op.Slot]
	if op.Off < 0 || op.Off > maxFile || op.Len < 0 || op.Len > maxFile {
		return leftOut()
	}
	switch op.Kind {
	case harness.OpWrite:
		if op.Len == 0 || op.Off+op.Len > maxFile {
			return leftOut()
		}
		return harness.Result{N: op.Len}, true
	case harness.OpRead:
		size := int64(len(n.data))
		data := n.data[min(op.Off, size):min(op.Off+op.Len, size)]
		return harness.Result{N: int64(len(data)), Data: data}, true
	}
	return succeeds()
}

// expectOf judges a call by a path that leads to n.
func (m *model) expectOf(op harness.Op, n *node) (harness.Result, bool) {
	switch op.Kind {
	case harness.OpCreate, harness.OpMkdir, harness.OpSymlink:
		return fails("EEXIST")
	case harness.OpUnlink:
		if n.kind == typeDir {
			return fails("EISDIR")
		}
		if m.isOpen(n) {
			return leftOut()
		}
		return succeeds()
	case harness.OpRmdir:
		if n.kind != typeDir {
			return fails("ENOTDIR")
		}
		if len(n.kids) > 0 {
			return fails("ENOTEMPTY")
		}
		return succeeds()
	case harness.OpReadlink:
		if n.kind != typeLink {
			return fails("EINVAL")
		}
		return harness.Result{Target: n.target}, true
	case harness.OpLstat:
		switch n.kind {
		case typeFile:
			return harness.Result{Type: typeFile, Mode: n.mode, Size: int64(len(n.data))}, true
		case typeDir:
			return harness.Result{Type: typeDir, Mode: n.mode}, true
		}
		return harness.Result{Type: typeLink}, true
	}

	// The calls below would go through a symbolic link, which §6 leaves out.
	if n.kind == typeLink {
		return leftOut()
	}
	isDir := n.kind == typeDir
	switch op.Kind {
	case harness.OpOpen, harness.OpTruncate:
		if isDir {
			return fails("EISDIR")
		}
		return succeeds()
	case harness.OpAppend:
		if isDir {
			return fails("EISDIR")
		}
		if int64(len(n.data))+op.Len > maxFile {
			return leftOut()
		}
		return harness.Result{N: op.Len}, true
	case harness.OpOpenTrunc:
		if isDir {
			return leftOut()
		}
		return succeeds()
	case harness.OpReadAll:
		if isDir {
			return leftOut()
		}
		return harness.Result{N: int64(len(n.data)), Data: n.data}, true
	case harness.OpChmod:
		if !goodMode(n.kind, op.Mode) {
			return leftOut()
		}
		return succeeds()
	case harness.OpList:
		if !isDir {
			return fails("ENOTDIR")
		}
		return listing(n)
	}
	return leftOut()
}

func (m *model) expectRename(op harness.Op) (harness.Result, bool) {
	if op.Path == "" || op.To == "" {
		return leftOut()
	}
	from, ok1 := m.find(op.Path, false)
	to, ok2 := m.find(op.To, true)
	if !ok1 || !ok2 {
		return leftOut()
	}
	src, dst := from.node, to.node
	if dst != nil && m.isOpen(dst) {
		return leftOut()
	}
	// A rename onto a directory that holds the old name has two errors.
	if dst != nil && dst.kind == typeDir && strings.HasPrefix(op.Path, op.To+"/") {
		return leftOut()
	}

	var errnos []string
	add := func(errno string) {
		if errno != "" && !slices.Contains(errnos, errno) {
			errnos = append(errnos, errno)
		}
	}
	add(from.errno)
	add(to.errno)
	if from.errno == "" && src == nil {
		add("ENOENT")
	}
	if src != nil && src.kind == typeDir && strings.HasPrefix(op.To, op.Path+"/") {
		add("EINVAL")
	}
	if src != nil && dst != nil && src != dst {
		switch {
		case src.kind == typeDir && dst.kind != typeDir:
			add("ENOTDIR")
		case src.kind == typeDir && len(dst.kids) > 0:
			add("ENOTEMPTY")
		case src.kind != typeDir && dst.kind == typeDir:
			add("EISDIR")
		}
	}
	switch len(errnos) {
	case 0:
		return succeeds()
	case 1:
		return fails(errnos[0])
	}
	return leftOut()
}

// apply makes the change of a call that expect says succeeds.
func (m *model) apply(op harness.Op) {
	if bySlot(op.Kind) {
		n := m.slots[op.Slot]
		switch op.Kind {
		case harness.OpClose:
			m.slots[op.Slot] = nil
		case harness.OpWrite:
			p := make([]byte, op.Len)
			harness.Fill(op.Fill, op.Off, p)
			n.writeAt(op.Off, p)
		case harness.OpFtruncate:
			n.resize(op.Len)
		}
		return
	}
	if op.Path == "" {
		return
	}
	p, _ := m.find(op.Path, true)
	switch op.Kind {
	case harness.OpCreate:
		n := &node{kind: typeFile, mode: op.Mode}
		p.parent.kids[p.name] = n
		m.slots[op.Slot] = n
	case harness.OpOpenTrunc:
		n := p.node
		if n == nil {
			n = &node{kind: typeFile, mode: op.Mode}
			p.parent.kids[p.name] = n
		}
		n.resize(0)
		m.slots[op.Slot] = n
	case harness.OpOpen:
		m.slots[op.Slot] = p.node
	case harness.OpAppend:
		b := make([]byte, op.Len)
		harness.Fill(op.Fill, 0, b)
		p.node.writeAt(int64(len(p.node.data)), b)
	case harness.OpTruncate:
		p.node.resize(op.Len)
	case harness.OpMkdir:
		p.parent.kids[p.name] = newDir(op.Mode)
	case harness.OpSymlink:
		p.parent.kids[p.name] = &node{kind: typeLink, target: op.To}
	case harness.OpRmdir, harness.OpUnlink:
		delete(p.parent.kids, p.name)
	case harness.OpChmod:
		p.node.mode = op.Mode
	case harness.OpRename:
		to, _ := m.find(op.To, true)
		delete(p.parent.kids, p.name)
		to.parent.kids[to.name] = p.node
	}
}

// take compares what came with what expect said. If they are equal, it changes
// the state of the model. Otherwise it gives the failure, with the rule.
func (m *model) take(op harness.Op, want, got harness.Result) *harness.Failure {
	if d := compare(op, want, got); d != nil {
		if d.path == "" {
			d.path = m.paths(op)[0]
		}
		return &harness.Failure{Class: harness.ClassWrong, Step: -1, Rule: m.rule(d), Text: show(op) + ": " + d.text}
	}
	m.learn(op, want)
	if want.Errno == "" {
		m.apply(op)
	}
	return nil
}

// paths gives the paths that a call names.
func (m *model) paths(op harness.Op) []string {
	switch {
	case bySlot(op.Kind):
		return []string{m.pathOf(m.slots[op.Slot])}
	case op.Kind == harness.OpRename:
		return []string{op.Path, op.To}
	}
	return []string{op.Path}
}

// learn keeps what the rules M3, M5, M7 and M8 need, before the change is made.
// A rename onto the same name changes nothing and is not counted.
func (m *model) learn(op harness.Op, want harness.Result) {
	if !changes(op.Kind) || (op.Kind == harness.OpRename && op.Path == op.To) {
		return
	}
	m.calls++
	paths := m.paths(op)
	if want.Errno != "" {
		for _, p := range paths {
			m.failedAt[p] = m.calls
		}
		return
	}
	for _, p := range paths {
		m.changedAt[p] = m.calls
		for old := range m.replaced {
			if old == p || strings.HasPrefix(old, p+"/") {
				delete(m.replaced, old)
			}
		}
	}
	if op.Kind == harness.OpRename && m.at(op.To) != nil {
		m.replaced[op.To] = true
	}
}

// lastAt gives the highest number of a path and of the directories above it.
func lastAt(numbers map[string]int, path string) int {
	last := 0
	for path != "" {
		last = max(last, numbers[path])
		path = path[:max(0, strings.LastIndexByte(path, '/'))]
	}
	return last
}

// rule names the rule of §6 that a difference breaks. The last thing that
// happened to the object names it: a failed call, a change, or a restart.
func (m *model) rule(d *difference) string {
	changed, failed := lastAt(m.changedAt, d.path), lastAt(m.failedAt, d.path)
	switch {
	case d.rule == "M6":
		return d.rule
	case failed > changed:
		return "M3"
	case m.replaced[d.path]:
		return "M5"
	case changed == 0 && m.event != "":
		return m.event
	}
	return d.rule
}

// difference is what compare found. path is "" if it is the path of the call.
type difference struct {
	rule string
	path string
	text string
}

// compare never looks at Took. Of a symbolic link it compares only the type,
// and of a directory not the size.
func compare(op harness.Op, want, got harness.Result) *difference {
	if want.Errno != got.Errno {
		return &difference{rule: ruleOfErrno(op, want.Errno, got.Errno),
			text: fmt.Sprintf("got %s, legal is %s", errnoText(got.Errno), errnoText(want.Errno))}
	}
	if want.Errno != "" {
		return nil
	}
	switch op.Kind {
	case harness.OpWrite, harness.OpAppend:
		if want.N != got.N {
			return &difference{rule: "M2", text: fmt.Sprintf("wrote %d bytes, legal is %d", got.N, want.N)}
		}
	case harness.OpRead, harness.OpReadAll:
		return compareData(op, want, got)
	case harness.OpLstat:
		switch {
		case want.Type != got.Type:
			return &difference{rule: "M1", text: fmt.Sprintf("got the type %q, legal is %q", got.Type, want.Type)}
		case want.Type != typeLink && want.Mode != got.Mode:
			return &difference{rule: "M1", text: fmt.Sprintf("got the mode %04o, legal is %04o", got.Mode, want.Mode)}
		case want.Type == typeFile && want.Size != got.Size:
			return &difference{rule: "M2", text: fmt.Sprintf("got the size %d, legal is %d", got.Size, want.Size)}
		}
	case harness.OpReadlink:
		if want.Target != got.Target {
			return &difference{rule: "M1", text: fmt.Sprintf("got the target %q, legal is %q", got.Target, want.Target)}
		}
	case harness.OpList:
		return compareEntries(op, want.Entries, got.Entries)
	}
	return nil
}

func compareData(op harness.Op, want, got harness.Result) *difference {
	both := min(len(want.Data), len(got.Data))
	if !bytes.Equal(want.Data[:both], got.Data[:both]) {
		i := 0
		for want.Data[i] == got.Data[i] {
			i++
		}
		return &difference{rule: "M2", text: fmt.Sprintf("at offset %d of the file got the byte 0x%02x, legal is 0x%02x; got %d bytes, legal are %d",
			op.Off+int64(i), got.Data[i], want.Data[i], len(got.Data), len(want.Data))}
	}
	if len(got.Data) != len(want.Data) || got.N != want.N {
		return &difference{rule: "M2", text: fmt.Sprintf("got %d bytes and the number %d, legal is %d", len(got.Data), got.N, want.N)}
	}
	return nil
}

func compareEntries(op harness.Op, want, got []harness.Entry) *difference {
	legal := map[string]string{}
	came := map[string][]string{}
	var names []string
	for _, e := range want {
		legal[e.Name] = e.Type
		names = append(names, e.Name)
	}
	for _, e := range got {
		came[e.Name] = append(came[e.Name], e.Type)
		names = append(names, e.Name)
	}
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		text := ""
		switch {
		case legal[name] == "":
			text = fmt.Sprintf("the listing has %q, which is not there", name)
		case len(came[name]) == 0:
			text = fmt.Sprintf("the listing does not have %q", name)
		case len(came[name]) > 1:
			text = fmt.Sprintf("the listing has %q %d times", name, len(came[name]))
		case came[name][0] != legal[name]:
			text = fmt.Sprintf("the listing gives %q the type %q, legal is %q", name, came[name][0], legal[name])
		}
		if text != "" {
			return &difference{rule: "M4", path: strings.TrimPrefix(op.Path+"/"+name, "/"), text: text}
		}
	}
	return nil
}

// ruleOfErrno names the rule if a call gave another error than the legal one,
// where "" is success. That one side knows a name and the other does not is M4.
func ruleOfErrno(op harness.Op, want, got string) string {
	switch {
	case want == "ENAMETOOLONG" || got == "ENAMETOOLONG":
		return "M6"
	case op.Kind == harness.OpRename:
		return "M5"
	case bySlot(op.Kind) || (want != "" && got != ""):
		return "M1"
	}
	// One of the two is "", so this is the other one.
	switch want + got {
	case "ENOENT", "EEXIST":
		return "M4"
	}
	return "M1"
}

func errnoText(errno string) string {
	if errno == "" {
		return "success"
	}
	return errno
}

func show(op harness.Op) string {
	b, err := json.Marshal(op)
	if err != nil {
		return fmt.Sprintf("%+v", op)
	}
	return string(b)
}
