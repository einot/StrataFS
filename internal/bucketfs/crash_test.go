package bucketfs

// A crash at each write of a point, through vfs.FS, part P7g of ADR 0069: the test 12 of its §12, and ADR 0077 §9, item 7.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"strata/internal/vfs"
	"strata/internal/volume"
)

// testCrashFault is what each write gives from the crash on.
var testCrashFault = errors.New("the machine of the test has crashed")

// testCrashStore is a bucket that crashes at one write. The write is made and its answer is lost, or it is not made. No
// later write is made.
type testCrashStore struct {
	volume.Objects

	mu     sync.Mutex
	count  int                // the writes since arm
	at     int                // the write of the crash, or 0 for none
	isMade bool               // the write of the crash is made
	cancel context.CancelFunc // ends the calls of the script at the crash
	isDown bool
}

// arm begins the count, after the mount is open.
func (c *testCrashStore) arm(at int, isMade bool, cancel context.CancelFunc) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.count, c.at, c.isMade, c.cancel = 0, at, isMade, cancel
}

// seen gives the number of writes, and whether the crash has come.
func (c *testCrashStore) seen() (count int, isDown bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.count, c.isDown
}

// write makes one write at a time, so that nothing is stored after the crash.
func (c *testCrashStore) write(ctx context.Context, do func(ctx context.Context) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.isDown {
		return testCrashFault
	}
	c.count++
	if c.count != c.at {
		return do(ctx)
	}
	c.isDown = true
	if c.isMade {
		if err := do(context.WithoutCancel(ctx)); err != nil {
			return err
		}
	}
	c.cancel()
	return testCrashFault
}

func (c *testCrashStore) Put(ctx context.Context, key string, data []byte) error {
	return c.write(ctx, func(ctx context.Context) error { return c.Objects.Put(ctx, key, data) })
}

func (c *testCrashStore) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	var made string
	err := c.write(ctx, func(ctx context.Context) error {
		var err error
		made, err = c.Objects.PutIfMatch(ctx, key, data, etag)
		return err
	})
	if err != nil {
		return "", err
	}
	return made, nil
}

// testCrashNode is an object of the model. The content is that of a file, or the target of a symlink.
type testCrashNode struct {
	kind    vfs.FileType
	mode    uint32
	content string
}

// testCrashTree has each object by its path. That of the root directory is "".
type testCrashTree map[string]testCrashNode

// move gives an object, and all below it, another path. It replaces what is there.
func (tree testCrashTree) move(from, to string) {
	delete(tree, to)
	for _, path := range slices.Collect(maps.Keys(tree)) {
		if path == from || strings.HasPrefix(path, from+"/") {
			tree[to+strings.TrimPrefix(path, from)] = tree[path]
			delete(tree, path)
		}
	}
}

// testCrashDiff says in which paths two trees differ.
func testCrashDiff(got, want testCrashTree) string {
	paths := maps.Clone(got)
	maps.Copy(paths, want)
	show := func(tree testCrashTree, path string) string {
		n, ok := tree[path]
		if !ok {
			return "nothing"
		}
		return fmt.Sprintf("the type %d, the mode %#o and %d bytes", n.kind, n.mode, len(n.content))
	}
	var lines []string
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		g, isGot := got[path]
		w, isWanted := want[path]
		if g == w && isGot == isWanted {
			continue
		}
		line := fmt.Sprintf("%q has %s, want %s", path, show(got, path), show(want, path))
		if g.content != w.content && len(g.content) == len(w.content) {
			line += ", and the bytes differ"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "; ")
}

// testCrashRun is what the calls of one run of the script share.
type testCrashRun struct {
	fs      *testFS
	ctx     context.Context
	handles map[string]vfs.Handle // of each object, by the name that the script has for it
}

// testCrashCall is one call of the script.
type testCrashCall struct {
	what      string
	isDurable bool // if it gives nil, it promises to be durable
	do        func(r *testCrashRun) error
	apply     func(tree testCrashTree) // what it does to the model
}

func testCrashPointer[T any](v T) *T { return &v }

// testCrashMake is a call that makes an object.
func testCrashMake(what, object, path string, node testCrashNode, do func(r *testCrashRun) (vfs.Handle, vfs.Attr, error)) testCrashCall {
	return testCrashCall{what, true, func(r *testCrashRun) error {
		h, _, err := do(r)
		if err == nil {
			r.handles[object] = h
		}
		return err
	}, func(tree testCrashTree) { tree[path] = node }}
}

func testCrashWrite(object, path string, off int, p []byte, how vfs.Stability) testCrashCall {
	return testCrashCall{fmt.Sprintf("Write to %s with %d", object, how), how != vfs.Unstable, func(r *testCrashRun) error {
		count, _, err := r.fs.Write(r.ctx, testOwner, r.handles[object], uint64(off), p, how)
		if err == nil && int(count) != len(p) {
			return fmt.Errorf("%d bytes were written, want %d", count, len(p))
		}
		return err
	}, func(tree testCrashTree) {
		n := tree[path]
		n.content = string(testWriteOver([]byte(n.content), off, p))
		tree[path] = n
	}}
}

func testCrashCommit(object string) testCrashCall {
	return testCrashCall{"Commit of " + object, true, func(r *testCrashRun) error {
		return r.fs.Commit(r.ctx, r.handles[object], 0, 0)
	}, func(testCrashTree) {}}
}

func testCrashSetAttr(what, object, path string, sa vfs.SetAttr, change func(n *testCrashNode)) testCrashCall {
	return testCrashCall{what, true, func(r *testCrashRun) error {
		_, err := r.fs.SetAttr(r.ctx, testOwner, r.handles[object], sa)
		return err
	}, func(tree testCrashTree) {
		n := tree[path]
		change(&n)
		tree[path] = n
	}}
}

// testCrashRename moves fromName of the directory from, which is at fromPath, to toName of the directory to.
func testCrashRename(what, from, fromPath, fromName, to, toPath, toName string) testCrashCall {
	return testCrashCall{what, true, func(r *testCrashRun) error {
		return r.fs.Rename(r.ctx, testOwner, r.handles[from], fromName, r.handles[to], toName)
	}, func(tree testCrashTree) { tree.move(fromPath+"/"+fromName, toPath+"/"+toName) }}
}

// testCrashScript has each kind of change of names, and changes of attributes and bytes. The long names do not fit in the
// record of a directory, so that the points have blocks of names too.
func testCrashScript() []testCrashCall {
	link, long := strings.Repeat("l", 70), strings.Repeat("f", 70)
	return []testCrashCall{
		testCrashMake("Mkdir of a", "a", "/a", testCrashNode{vfs.TypeDir, 0o750, ""}, func(r *testCrashRun) (vfs.Handle, vfs.Attr, error) {
			return r.fs.Mkdir(r.ctx, testOwner, r.handles["root"], "a", vfs.SetAttr{Mode: testCrashPointer(uint32(0o750))})
		}),
		testCrashMake("Create of f", "f", "/a/f", testCrashNode{vfs.TypeReg, 0o640, ""}, func(r *testCrashRun) (vfs.Handle, vfs.Attr, error) {
			return r.fs.Create(r.ctx, testOwner, r.handles["a"], "f", vfs.SetAttr{Mode: testCrashPointer(uint32(0o640))}, true)
		}),
		testCrashWrite("f", "/a/f", 0, testBytes(1, 6000), vfs.Unstable),
		testCrashCommit("f"),
		testCrashMake("Symlink", "link", "/a/"+link, testCrashNode{vfs.TypeLnk, 0o777, "target"}, func(r *testCrashRun) (vfs.Handle, vfs.Attr, error) {
			return r.fs.Symlink(r.ctx, testOwner, r.handles["a"], link, "target", vfs.SetAttr{})
		}),
		testCrashMake("CreateExclusive of g", "g", "/a/g", testCrashNode{vfs.TypeReg, 0o644, ""}, func(r *testCrashRun) (vfs.Handle, vfs.Attr, error) {
			return r.fs.CreateExclusive(r.ctx, testOwner, r.handles["a"], "g", [8]byte{1, 2, 3})
		}),
		testCrashMake("Mkdir of b", "b", "/b", testCrashNode{vfs.TypeDir, 0o755, ""}, func(r *testCrashRun) (vfs.Handle, vfs.Attr, error) {
			return r.fs.Mkdir(r.ctx, testOwner, r.handles["root"], "b", vfs.SetAttr{})
		}),
		testCrashWrite("g", "/a/g", 0, testBytes(2, 300), vfs.Unstable),
		testCrashRename("Rename of f to another directory", "a", "/a", "f", "b", "/b", long),
		testCrashSetAttr("SetAttr of the mode of f", "f", "/b/"+long, vfs.SetAttr{Mode: testCrashPointer(uint32(0o600))},
			func(n *testCrashNode) { n.mode = 0o600 }),
		testCrashRename("Rename of the directory b into a", "root", "", "b", "a", "/a", "b"),
		testCrashSetAttr("SetAttr of the size of f", "f", "/a/b/"+long, vfs.SetAttr{Size: testCrashPointer(uint64(1000))},
			func(n *testCrashNode) { n.content = n.content[:1000] }),
		testCrashWrite("f", "/a/b/"+long, 5000, testBytes(3, 500), vfs.FileSync),
		testCrashRename("Rename of f onto g", "b", "/a/b", long, "a", "/a", "g"),
		{"Rmdir of b", true, func(r *testCrashRun) error { return r.fs.Rmdir(r.ctx, testOwner, r.handles["a"], "b") },
			func(tree testCrashTree) { delete(tree, "/a/b") }},
		{"Remove of the symlink", true, func(r *testCrashRun) error { return r.fs.Remove(r.ctx, testOwner, r.handles["a"], link) },
			func(tree testCrashTree) { delete(tree, "/a/"+link) }},
		// The next two calls each have a size, which comes with the file or not at all (ADR 0077 §1).
		testCrashMake("Create of h with a size", "h", "/a/h", testCrashNode{vfs.TypeReg, 0o644, string(make([]byte, 5000))},
			func(r *testCrashRun) (vfs.Handle, vfs.Attr, error) {
				return r.fs.Create(r.ctx, testOwner, r.handles["a"], "h", vfs.SetAttr{Size: testCrashPointer(uint64(5000))}, false)
			}),
		{"Create that cuts g", true, func(r *testCrashRun) error {
			// The name g is that of the file f since the last Rename.
			h, attr, err := r.fs.Create(r.ctx, testOwner, r.handles["a"], "g", vfs.SetAttr{Size: testCrashPointer(uint64(1000))}, false)
			if err == nil && (!bytes.Equal(h, r.handles["f"]) || attr.Size != 1000) {
				return fmt.Errorf("it gives %x with %d bytes, want the file that is there, %x, with 1000", h, attr.Size, r.handles["f"])
			}
			return err
		}, func(tree testCrashTree) {
			n := tree["/a/g"]
			n.content = n.content[:1000]
			tree["/a/g"] = n
		}},
		testCrashWrite("f", "/a/g", 100, testBytes(4, 50), vfs.Unstable),
		testCrashCommit("f"),
	}
}

// testCrashLoad reads the whole tree. testHistoryWalk judges the counts of links. It can run on any goroutine.
func testCrashLoad(fs *testFS) (testCrashTree, error) {
	found, err := testHistoryWalk(fs)
	if err != nil {
		return nil, err
	}
	tree := make(testCrashTree)
	for _, f := range found {
		n := testCrashNode{kind: f.attr.Type, mode: f.attr.Mode}
		switch f.attr.Type {
		case vfs.TypeReg:
			data, eof, err := fs.Read(context.Background(), testOwner, f.h, 0, uint32(f.attr.Size)+1)
			if err != nil || !eof {
				return nil, fmt.Errorf("Read of %q = %d bytes, eof %v, %v, want eof and nil (ADR 0069 §3)", f.path, len(data), eof, err)
			}
			n.content = string(data)
		case vfs.TypeLnk:
			if n.content, err = fs.ReadLink(context.Background(), f.h); err != nil {
				return nil, fmt.Errorf("ReadLink of %q = %v, want nil (ADR 0069 §3)", f.path, err)
			}
		}
		if f.attr.Type != vfs.TypeDir && f.attr.Size != uint64(len(n.content)) {
			return nil, fmt.Errorf("%q has the size %d and %d bytes, want the same (ADR 0069 §2)", f.path, f.attr.Size, len(n.content))
		}
		tree[f.path] = n
	}
	return tree, nil
}

// testCrashPlay runs the script until its end or the crash, and then opens the bucket again. states[i] is the tree after
// i calls. It gives the number of writes, and whether the crash came.
func testCrashPlay(t *testing.T, script []testCrashCall, states []testCrashTree, at int, isMade bool) (writes int, isDown bool) {
	t.Helper()
	b := testMake(t, testChunk)
	store := &testCrashStore{Objects: b}
	fs := testOpen(t, b, func(o *Options) { o.Objects = store })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store.arm(at, isMade, cancel)
	r := &testCrashRun{fs: fs, ctx: ctx, handles: map[string]vfs.Handle{"root": fs.Root()}}
	durable, begun := 0, 0
	for i, call := range script {
		if _, isDown = store.seen(); isDown {
			break
		}
		begun = i + 1
		err := testReadDirLimit(t, call.what+" returns", func() error { return call.do(r) })
		if err == nil && call.isDurable {
			durable = i + 1
		}
		// The crash is noted before any call can learn of it.
		if _, isDown = store.seen(); err != nil && !isDown {
			t.Fatalf("call %d, %s = %v before any crash, want nil (vfs.FS)", i+1, call.what, err)
		}
	}
	writes, isDown = store.seen()
	if isDown {
		// The crashed mount can store nothing more, so its error says nothing.
		ended, end := context.WithCancel(context.Background())
		end()
		_ = fs.Close(ended)
	}

	type answer struct {
		tree testCrashTree
		err  error
	}
	again := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
	got := testReadDirLimit(t, "the new mount is read", func() answer {
		tree, err := testCrashLoad(again)
		return answer{tree, err}
	})
	if got.err != nil {
		t.Fatalf("the new mount, after call %d had begun: %v", begun, got.err)
	}
	for i := durable; i <= begun; i++ {
		if maps.Equal(got.tree, states[i]) {
			return writes, isDown
		}
	}
	t.Errorf("call %d, %s, had begun, and call %d was the last one that promised to be durable. The new mount has the state after none of the calls %d to %d "+
		"(ADR 0069 §12, test 12).\nAgainst the first of them: %s.\nAgainst the last one: %s.", begun, script[begun-1].what, durable, durable, begun,
		testCrashDiff(got.tree, states[durable]), testCrashDiff(got.tree, states[begun]))
	return writes, isDown
}

// TestCrashAtEachWrite covers the test 12 of ADR 0069 §12: after a crash at any write of a point, a new mount has every
// change whose call had returned nil, and the tree is that after a whole number of calls.
func TestCrashAtEachWrite(t *testing.T) {
	script := testCrashScript()
	states := []testCrashTree{{"": {vfs.TypeDir, 0o755, ""}}}
	for i, call := range script {
		next := maps.Clone(states[i])
		call.apply(next)
		states = append(states, next)
	}

	writes := 0
	isSound := t.Run("no crash", func(t *testing.T) {
		writes, _ = testCrashPlay(t, script, states, 0, false)
		if writes < len(script) {
			t.Fatalf("the script made %d writes in %d calls, and the test needs more", writes, len(script))
		}
	})
	if !isSound {
		return
	}
	crashes := 0
	for at := 1; at <= writes; at++ {
		for _, isMade := range []bool{false, true} {
			what := "is not made"
			if isMade {
				what = "is made and its answer is lost"
			}
			t.Run(fmt.Sprintf("write %d of %d %s", at, writes, what), func(t *testing.T) {
				if _, isDown := testCrashPlay(t, script, states, at, isMade); isDown {
					crashes++
				}
			})
		}
	}
	// Two runs can differ by a write or two, so the last ones need not come.
	if !t.Failed() && crashes < 2*writes*9/10 {
		t.Errorf("only %d of %d runs crashed, and the test needs nearly all", crashes, 2*writes)
	}
}
