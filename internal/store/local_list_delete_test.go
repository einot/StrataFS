package store

// Clean-room tests for ADR 0046 section 7
// (docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md),
// written without reading the implementation: "Local.List also skips an entry
// that disappears during the walk. ... If the root directory itself is missing,
// List still fails."

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The size of TestLocalListWhileAnotherGoroutineDeletes: each round deletes
// ld46Many entries while List runs in a loop.
const (
	ld46Rounds = 3
	ld46Many   = 2000
)

// TestLocalListWhileAnotherGoroutineDeletes pins ADR 0046 section 7: while
// another goroutine deletes, List never fails, and always shows the objects
// that stay in directories where nothing is deleted.
//
// The deletes run from the last name to the first. A walk reads a directory's
// names and then visits them from the first, so it comes to the last names
// after they were deleted: a List that fails on a vanished entry fails here
// almost surely, in the first List that overlaps the deletes.
func TestLocalListWhileAnotherGoroutineDeletes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		key    func(i int) string
		remove func(l *Local, root string, i int) error
	}{
		{
			"objects",
			func(i int) string { return fmt.Sprintf("many/%05d", i) },
			func(l *Local, _ string, i int) error {
				return l.Delete(context.Background(), fmt.Sprintf("many/%05d", i))
			},
		},
		{
			"directories",
			func(i int) string { return fmt.Sprintf("many/%05d/object", i) },
			func(_ *Local, root string, i int) error {
				return os.RemoveAll(filepath.Join(root, "many", fmt.Sprintf("%05d", i)))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "bucket")
			l, err := NewLocal(root)
			if err != nil {
				t.Fatalf("setup: NewLocal(%q): %v", root, err)
			}
			// In key order. Only deleted entries are under many/, because the
			// operating system may reorder a directory when entries are removed
			// from it, and a reader can then miss a neighbour that stays.
			stay := []string{"a-stays", "kept/one", "z/stays"}
			for _, k := range stay {
				ld46Write(t, root, k)
			}
			for round := 0; round < ld46Rounds; round++ {
				for i := 0; i < ld46Many; i++ {
					ld46Write(t, root, tc.key(i))
				}
				ld46Round(t, l, stay, func() error {
					for i := ld46Many - 1; i >= 0; i-- {
						if err := tc.remove(l, root, i); err != nil {
							return fmt.Errorf("removing %q: %w", tc.key(i), err)
						}
					}
					return nil
				})
				if t.Failed() {
					return
				}
				if got := ll39Keys(ll39List(t, l, "after the deletes")); !slices.Equal(got, stay) {
					t.Fatalf("after the deletes List listed %q, want exactly %q", got, stay)
				}
			}
		})
	}
}

// ld46Write writes a small file at key's path below root.
func ld46Write(t *testing.T, root, key string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("setup: MkdirAll for %q: %v", key, err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatalf("setup: WriteFile for %q: %v", key, err)
	}
}

// ld46Round runs remove in a goroutine and List in a loop until remove has
// returned. It stops at the first List that fails or lacks a key of stay, and
// returns only after remove has.
func ld46Round(t *testing.T, l *Local, stay []string, remove func() error) {
	t.Helper()
	start := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		<-start
		done <- remove()
	}()
	close(start)
	for n := 1; ; n++ {
		infos, err := l.List(context.Background(), "", "", 0)
		bad := false
		if err != nil {
			t.Errorf("List %d, while another goroutine deletes, = %v, want success: an entry that disappears during "+
				"the walk is skipped (ADR 0046 section 7)", n, err)
			bad = true
		} else {
			got := ll39Keys(infos)
			for _, k := range stay {
				if !slices.Contains(got, k) {
					t.Errorf("List %d, while another goroutine deletes other objects, lacks %q, which was there all the "+
						"time (ADR 0046 section 7)", n, k)
					bad = true
				}
			}
		}
		if bad {
			if err := <-done; err != nil {
				t.Errorf("setup: %v", err)
			}
			return
		}
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("setup: %v", err)
			}
			return
		default:
		}
	}
}

// TestLocalListFailsWithoutItsRoot pins ADR 0046 section 7: "If the root
// directory itself is missing, List still fails."
func TestLocalListFailsWithoutItsRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "bucket")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatalf("setup: Mkdir(%q): %v", root, err)
	}
	l, err := OpenLocal(root)
	if err != nil {
		t.Fatalf("setup: OpenLocal(%q): %v", root, err)
	}
	if err := os.Remove(root); err != nil {
		t.Fatalf("setup: Remove(%q): %v", root, err)
	}
	for _, prefix := range []string{"", "snapshots/"} {
		if infos, err := l.List(context.Background(), prefix, "", 0); err == nil {
			t.Errorf("List(%q) over a root directory that is gone = %q and no error, want an error (ADR 0046 section 7)",
				prefix, ll39Keys(infos))
		}
	}
}
