package store

// Clean-room tests for ADR 0039 section 3, "A root that is a symbolic link to
// a directory is listed through the link", and section 8's tests in package
// store (docs/adr/0039-a-filesystem-is-created-only-in-an-empty-bucket.md),
// written without reading the implementation. Every path is under the test's
// temporary directory. A test that cannot make a symbolic link skips, naming
// why.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// ll39Link makes a directory and a symbolic link to it, both under a fresh
// temporary directory, and returns their paths. It skips the test if the link
// cannot be made.
func ll39Link(t *testing.T) (dir, link string) {
	t.Helper()
	base := t.TempDir()
	dir = filepath.Join(base, "dir")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("setup: MkdirAll(%q): %v", dir, err)
	}
	link = filepath.Join(base, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("cannot make a symbolic link here, so ADR 0039 section 3's case cannot be set up: %v", err)
	}
	return dir, link
}

// ll39List lists everything in l with List(ctx, "", "", 0) and fails the test
// on an error.
func ll39List(t *testing.T, l *Local, what string) []ObjectInfo {
	t.Helper()
	infos, err := l.List(context.Background(), "", "", 0)
	if err != nil {
		t.Fatalf("%s: List(\"\", \"\", 0) = %v, want success", what, err)
	}
	return infos
}

// ll39Keys returns the keys of infos, in the order listed.
func ll39Keys(infos []ObjectInfo) []string {
	keys := make([]string, 0, len(infos))
	for _, o := range infos {
		keys = append(keys, o.Key)
	}
	return keys
}

// ll39WantNoDot fails the test if infos holds the key ".".
func ll39WantNoDot(t *testing.T, infos []ObjectInfo, what string) {
	t.Helper()
	for _, o := range infos {
		if o.Key == "." {
			t.Errorf("%s listed the key \".\", want it never: List walks the directory the link names (ADR 0039 "+
				"section 3). Every key: %q", what, ll39Keys(infos))
		}
	}
}

// TestLocalListThroughASymbolicLinkRoot pins ADR 0039 section 3 and section 8:
// over NewLocal of a symbolic link to a directory, List(ctx, "", "", 0)
// returns exactly the objects it returns over NewLocal of the directory's own
// path, after the same Puts through either, and never a key ".".
func TestLocalListThroughASymbolicLinkRoot(t *testing.T) {
	dir, link := ll39Link(t)
	ctx := context.Background()
	viaDir, err := NewLocal(dir)
	if err != nil {
		t.Fatalf("setup: NewLocal(%q): %v", dir, err)
	}
	viaLink, err := NewLocal(link)
	if err != nil {
		t.Fatalf("setup: NewLocal(%q): %v", link, err)
	}
	puts := []struct {
		through *Local
		key     string
		data    string
	}{
		{viaDir, "a.txt", "a"},
		{viaLink, "sub/b.txt", "bb"},
		{viaDir, "snapshots/00000000000000000001-0123.json.gz", "snapshot"},
		{viaLink, "chunks/abc", "chunk bytes"},
		{viaLink, "z", ""},
	}
	for _, p := range puts {
		if err := p.through.Put(ctx, p.key, []byte(p.data)); err != nil {
			t.Fatalf("setup: Put(%q) through %s: %v", p.key, p.through.Name(), err)
		}
	}

	fromDir := ll39List(t, viaDir, "over NewLocal of the directory")
	fromLink := ll39List(t, viaLink, "over NewLocal of the symbolic link")
	ll39WantNoDot(t, fromLink, "List over NewLocal of the symbolic link")
	same := len(fromLink) == len(fromDir)
	for i := 0; same && i < len(fromDir); i++ {
		same = fromLink[i].Key == fromDir[i].Key && fromLink[i].Size == fromDir[i].Size
	}
	if !same {
		t.Errorf("List over NewLocal of the symbolic link = %+v, want exactly the keys and sizes it returns over "+
			"NewLocal of the directory, %+v (ADR 0039 section 3; section 8)", fromLink, fromDir)
	}
	want := []string{"a.txt", "chunks/abc", "snapshots/00000000000000000001-0123.json.gz", "sub/b.txt", "z"}
	if got := ll39Keys(fromDir); !slices.Equal(got, want) {
		t.Errorf("List over NewLocal of the directory listed %q, want %q: every file below the root, keyed by its "+
			"slash path, in key order (ADR 0039 section 3)", got, want)
	}
}

// TestLocalListThroughASymbolicLinkToAnEmptyDirectory pins ADR 0039 section 3
// and section 8: over a link to an empty directory, List returns an empty
// slice, so the directory is empty.
func TestLocalListThroughASymbolicLinkToAnEmptyDirectory(t *testing.T) {
	_, link := ll39Link(t)
	l, err := NewLocal(link)
	if err != nil {
		t.Fatalf("setup: NewLocal(%q): %v", link, err)
	}
	for _, max := range []int{0, 1} {
		infos, err := l.List(context.Background(), "", "", max)
		if err != nil {
			t.Fatalf("List(\"\", \"\", %d) over a symbolic link to an empty directory = %v, want success", max, err)
		}
		if len(infos) != 0 {
			t.Errorf("List(\"\", \"\", %d) over a symbolic link to an empty directory = %q, want an empty slice "+
				"(ADR 0039 section 3; section 8)", max, ll39Keys(infos))
		}
	}
}

// TestLocalListKeepsASymbolicLinkBelowTheRoot pins ADR 0039 section 3 and
// section 8: a symbolic link below the root, to a directory holding files, is
// listed as one object under its own key, and none of its target's files is
// listed under it.
func TestLocalListKeepsASymbolicLinkBelowTheRoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	target := filepath.Join(base, "target")
	for _, d := range []string{root, filepath.Join(target, "sub")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("setup: MkdirAll(%q): %v", d, err)
		}
	}
	for _, f := range []string{filepath.Join(target, "f1"), filepath.Join(target, "sub", "f2")} {
		if err := os.WriteFile(f, []byte("in the target"), 0o644); err != nil {
			t.Fatalf("setup: WriteFile(%q): %v", f, err)
		}
	}
	l, err := NewLocal(root)
	if err != nil {
		t.Fatalf("setup: NewLocal(%q): %v", root, err)
	}
	if err := l.Put(context.Background(), "plain.txt", []byte("plain")); err != nil {
		t.Fatalf("setup: Put(%q): %v", "plain.txt", err)
	}
	if err := os.Symlink(target, filepath.Join(root, "inner")); err != nil {
		t.Skipf("cannot make a symbolic link here, so ADR 0039 section 3's case cannot be set up: %v", err)
	}

	infos := ll39List(t, l, "over a root holding a symbolic link to a directory")
	got := ll39Keys(infos)
	for _, k := range got {
		if strings.HasPrefix(k, "inner/") {
			t.Errorf("List listed %q, under the symbolic link %q: a link below the root is not descended into "+
				"(ADR 0039 section 3; section 8). Every key: %q", k, "inner", got)
		}
	}
	if want := []string{"inner", "plain.txt"}; !slices.Equal(got, want) {
		t.Errorf("List listed %q, want exactly %q: a symbolic link below the root is listed as one object under its "+
			"own key (ADR 0039 section 3; section 8)", got, want)
	}
}
