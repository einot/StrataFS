package bucketfs

// How a directory is listed: the stored entries with the changes of a view over them, cut to
// what the client takes, and with what each name leads to if the client asks for it. As a
// look-up, a listing goes in turns, and answers from the last one alone.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §2, §3, §5

import (
	"context"

	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/policy"
	"strata/internal/tree"
	"strata/internal/vfs"
)

const (
	// The cookies of the two entries that no directory stores. The least stored one is 128.
	selfCookie   = 1 // "."
	parentCookie = 2 // ".."

	// listedChanges is the most changed names of one turn. It bounds the hold of the gate.
	listedChanges = 1024

	// listedBlocks is the most blocks of the inode file that one listing asks for.
	listedBlocks = 128
)

// The bytes of a READDIR or READDIRPLUS reply (RFC 1813 §3.3.16, §3.3.17).
const (
	listingSize    = 104 // the attributes of the directory, the verifier, the end of the list and eof
	entrySize      = 24  // without the name
	entryAttrSize  = 88
	entryNoAttr    = 4
	entryHandle    = 8 // without the bytes of the handle
	entryNoHandle  = 4
	handleByteSize = 17 // what inode.EncodeHandle makes
)

// ReadDir lists a directory by ascending cookie. A cookie stays valid for good, so the
// verifier is always zero, and the one that comes in is not looked at.
func (f *FS) ReadDir(ctx context.Context, c vfs.Caller, h vfs.Handle, cookie uint64, verf [8]byte, max uint32, plus bool) (entries []vfs.DirEntry, eof bool, outVerf [8]byte, err error) {
	at, err := decodeHandle(h)
	if err != nil {
		return nil, false, outVerf, err
	}
	r := f.newReader(ctx, false)
	defer r.close()

	from := cookie
	var want []inode.Number // what the turn before asked for
	var kept storedPage
	// There is no limit on the turns. Another one comes only if a range has nothing left to
	// list, if another call changed the names, or if a point was stored in between.
	for {
		if ctx.Err() != nil {
			return nil, false, outVerf, vfs.ErrJukebox
		}
		v, others := f.points.Sets().ViewNames(at.number, from, listedChanges, want)
		d, err := r.resolve(ctx, at, v.ObjectView)
		if err == nil {
			err = policy.Unix().Check(policy.Request{Op: policy.OpReadDir, Caller: c, Object: d.policyObject()})
		}
		if err == nil {
			err = r.readPage(ctx, d.record.Dir, from, &kept)
		}
		if err != nil {
			return nil, false, outVerf, f.judge(ctx, at.number, err)
		}

		list, end := mergeNames(dotEntries(&d, from), kept.page, &v)
		if len(list) == 0 {
			if end == dir.LastCookie {
				return nil, true, outVerf, nil
			}
			from = end
			continue
		}
		fits := cutToMax(list, max, plus)
		if plus {
			views := viewsByNumber(want, others)
			numbers := objectsOf(&d, fits)
			if !hasViews(views, numbers) {
				// An object of another turn could be one that has the number since then.
				want = numbers
				continue
			}
			items, blocks := cutToBlocks(&d, fits, views)
			if err := r.fetchRecords(ctx, v.Root, blocks); err != nil {
				return nil, false, outVerf, f.judge(ctx, at.number, err)
			}
			entries = f.describe(&d, items)
		} else {
			entries = make([]vfs.DirEntry, len(fits))
			for i, e := range fits {
				entries[i] = plainEntry(e)
			}
		}
		if listingSize+sizeOf(&entries[0], plus) > uint64(max) {
			return nil, false, outVerf, vfs.ErrTooSmall
		}
		return entries, end == dir.LastCookie && len(entries) == len(list), outVerf, nil
	}
}

// storedPage is one page of a directory, and what it was asked by. A call keeps it from one
// turn to the next, and fetches again only if one of the two changed.
type storedPage struct {
	isRead bool // the zero root is that of an empty directory, so it cannot say this
	root   dir.Root
	from   uint64
	page   dir.Page
}

// readPage makes kept the first page of root above from.
func (r *reader) readPage(ctx context.Context, root dir.Root, from uint64, kept *storedPage) error {
	if kept.isRead && kept.root == root && kept.from == from {
		return nil
	}
	page, err := r.dirs.After(ctx, root, from)
	if err != nil {
		return err
	}
	*kept = storedPage{isRead: true, root: root, from: from, page: page}
	return nil
}

// dotEntries returns those of "." and ".." that are above the cookie from. A range after the
// first one of a call begins above both.
func dotEntries(d *object, from uint64) []dir.Entry {
	var dots []dir.Entry
	if from < selfCookie {
		dots = append(dots, dir.Entry{Cookie: selfCookie, Number: uint64(d.number), Type: vfs.TypeDir, Name: "."})
	}
	if from < parentCookie {
		parent := d.record.Parent
		if d.number == inode.Root {
			parent = inode.Root // it has nothing above it
		}
		dots = append(dots, dir.Entry{Cookie: parentCookie, Number: uint64(parent), Type: vfs.TypeDir, Name: ".."})
	}
	return dots
}

// mergeNames appends to list the stored entries of page with the changes of v over them,
// ascending. end is the last cookie that both of them know everything up to, and no entry is
// above it.
func mergeNames(list []dir.Entry, page dir.Page, v *change.DirView) (merged []dir.Entry, end uint64) {
	end = page.Through
	if v.More {
		end = min(end, v.Changes[len(v.Changes)-1].Cookie)
	}
	stored := page.Entries
	for _, c := range v.Changes {
		if c.Cookie > end {
			break
		}
		for len(stored) > 0 && stored[0].Cookie < c.Cookie {
			list = append(list, stored[0])
			stored = stored[1:]
		}
		if len(stored) > 0 && stored[0].Cookie == c.Cookie {
			stored = stored[1:]
		}
		if c.New != (dir.Entry{}) {
			list = append(list, c.New)
		}
	}
	for _, e := range stored {
		if e.Cookie > end {
			break
		}
		list = append(list, e)
	}
	return list, end
}

// cutToMax returns the first entries of list that fit into a reply of max bytes. With plus it
// takes each for one with attributes and a handle, since it is not known yet which has none.
// The first entry is always there: the caller judges it by its real size.
func cutToMax(list []dir.Entry, max uint32, plus bool) []dir.Entry {
	size := uint64(listingSize)
	for i, e := range list {
		size += entrySize + padded(len(e.Name))
		if plus {
			size += entryAttrSize + entryHandle + padded(handleByteSize)
		}
		if i > 0 && size > uint64(max) {
			return list[:i]
		}
	}
	return list
}

// sizeOf is the bytes that e takes in a reply.
func sizeOf(e *vfs.DirEntry, plus bool) uint64 {
	size := entrySize + padded(len(e.Name))
	if !plus {
		return size
	}
	if e.Attr != nil {
		size += entryAttrSize
	} else {
		size += entryNoAttr
	}
	if e.Handle != nil {
		size += entryHandle + padded(len(e.Handle))
	} else {
		size += entryNoHandle
	}
	return size
}

// padded is n rounded up to a multiple of 4, as XDR stores so many bytes.
func padded(n int) uint64 {
	return (uint64(n) + 3) &^ 3
}

// isSelf says whether e, an entry of the listing of d, is d itself: ".", and ".." in the root
// directory. Such an entry is answered from d, which its turn has resolved already.
func isSelf(d *object, e dir.Entry) bool {
	return e.Cookie == selfCookie || e.Cookie == parentCookie && d.number == inode.Root
}

// objectsOf returns the numbers of the entries that need a view of their own.
func objectsOf(d *object, list []dir.Entry) []inode.Number {
	numbers := make([]inode.Number, 0, len(list))
	for _, e := range list {
		if !isSelf(d, e) {
			numbers = append(numbers, inode.Number(e.Number))
		}
	}
	return numbers
}

// viewsByNumber finds the views of one turn by the numbers that it was asked for.
func viewsByNumber(numbers []inode.Number, views []change.ObjectView) map[inode.Number]*change.ObjectView {
	byNumber := make(map[inode.Number]*change.ObjectView, len(numbers))
	for i, n := range numbers {
		byNumber[n] = &views[i]
	}
	return byNumber
}

// hasViews says whether each of numbers has its view.
func hasViews(views map[inode.Number]*change.ObjectView, numbers []inode.Number) bool {
	for _, n := range numbers {
		if views[n] == nil {
			return false
		}
	}
	return true
}

// listedItem is an entry on its way into a listing with attributes.
type listedItem struct {
	entry dir.Entry
	view  *change.ObjectView // nil for an entry that is the directory itself
	block *recordBlock       // nil if no stored record is needed
	raw   inode.Raw          // the stored record, if block is not nil and not lost
}

// recordBlock is a block of the inode file that a listing needs.
type recordBlock struct {
	index uint64
	items []*listedItem // those with a record in it, in the order of the listing. At least one
	lost  error         // why it cannot be read, if it is lost
}

// cutToBlocks returns the first entries of list that need no more than listedBlocks blocks of
// the inode file, and these blocks.
func cutToBlocks(d *object, list []dir.Entry, views map[inode.Number]*change.ObjectView) ([]listedItem, []*recordBlock) {
	items := make([]listedItem, len(list)) // never grown, since the blocks point into it
	var blocks []*recordBlock
	byIndex := make(map[uint64]*recordBlock)
	for i, e := range list {
		item := &items[i]
		item.entry = e
		if isSelf(d, e) {
			continue
		}
		item.view = views[inode.Number(e.Number)]
		if item.view.IsNew || item.view.IsGone {
			continue
		}
		index := e.Number / inode.PerBlock
		b := byIndex[index]
		if b == nil {
			if len(blocks) == listedBlocks {
				return items[:i], blocks
			}
			b = &recordBlock{index: index}
			byIndex[index] = b
			blocks = append(blocks, b)
		}
		b.items = append(b.items, item)
		item.block = b
	}
	return items, blocks
}

// fetchRecords gives each item of blocks its record in the inode file at. A block that is lost
// is only noted, since the names in the other blocks can still be answered. Every other error
// ends the call: a listing without attributes would look finished while the store is away.
func (r *reader) fetchRecords(ctx context.Context, at inode.FileRecord, blocks []*recordBlock) error {
	return tree.Each(ctx, len(blocks), func(ctx context.Context, i int) error {
		// No two blocks share an item, so these calls write to different memory.
		b := blocks[i]
		records, err := r.records.ReadBlock(ctx, at, b.index)
		if err != nil {
			if reasonOf(err) == "" {
				return err
			}
			b.lost = err
			return nil
		}
		// The records are copied, so that at most 8 blocks are in memory at once.
		for _, item := range b.items {
			item.raw = records[item.entry.Number%inode.PerBlock]
		}
		return nil
	})
}

// describe makes the entries of a listing of d with attributes and handles. It is called only
// in the last turn of a call, since it logs each fault that it meets.
func (f *FS) describe(d *object, items []listedItem) []vfs.DirEntry {
	entries := make([]vfs.DirEntry, len(items))
	for i := range items {
		item := &items[i]
		entries[i] = plainEntry(item.entry)
		o := d
		if item.view != nil {
			if o = f.listedObject(d, item); o == nil {
				continue
			}
		}
		attr := f.attr(o)
		entries[i].Attr = &attr
		entries[i].Handle = inode.EncodeHandle(o.number, o.record.Generation)
	}
	return entries
}

// listedObject returns the object that an entry of d names. If there is no sound one, it logs
// that and returns nil: the name is listed all the same, so that a sound directory stays
// listable.
func (f *FS) listedObject(d *object, item *listedItem) *object {
	n := inode.Number(item.entry.Number)
	if b := item.block; b != nil && b.lost != nil {
		if b.items[0] == item { // one line for each block
			f.logLost(n, b.lost)
		}
		return nil
	}
	o, isThere, err := f.objectOf(n, *item.view, &item.raw)
	if err != nil {
		f.logLost(n, err)
		return nil
	}
	if f.compare(d, item.entry, &o, isThere, item.entry.Cookie == parentCookie) != nil {
		return nil // compare has logged it
	}
	return &o
}

// plainEntry is e without attributes and handle.
func plainEntry(e dir.Entry) vfs.DirEntry {
	return vfs.DirEntry{FileID: e.Number, Name: e.Name, Cookie: e.Cookie}
}
