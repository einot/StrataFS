package bucketfs

// How a name is found in a directory: the stored entries, with the changes of a view over
// them.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §2, §6

import (
	"context"

	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
)

// storedNames is the stored entries with the hash of one name in one directory, and the
// stored root that they are from. A call keeps it from one view to the next, and fetches them
// again only if a point was stored in between. The zero FileRecord is never a stored root, so
// the zero storedNames is that of no view.
type storedNames struct {
	root    inode.FileRecord
	entries []dir.Entry
}

// entry returns the newest entry of directory d that has exactly these bytes as its name, or
// false. v is the view of d for this name, by ViewName, and d is made from it.
func (r *reader) entry(ctx context.Context, d *object, v *change.DirView, name string, kept *storedNames) (dir.Entry, bool, error) {
	if kept.root != v.Root {
		entries, err := r.dirs.Group(ctx, d.record.Dir, name)
		if err != nil {
			return dir.Entry{}, false, err
		}
		*kept = storedNames{root: v.Root, entries: entries}
	}
	// kept has to stay what is stored, for the next view. So the changes are only looked at
	// beside it.
	isChanged := make(map[uint64]bool, len(v.Changes))
	for _, c := range v.Changes {
		if c.New != (dir.Entry{}) && c.New.Name == name {
			return c.New, true, nil
		}
		isChanged[c.Cookie] = true
	}
	for _, e := range kept.entries {
		if e.Name == name && !isChanged[e.Cookie] {
			return e, true, nil
		}
	}
	return dir.Entry{}, false, nil
}
