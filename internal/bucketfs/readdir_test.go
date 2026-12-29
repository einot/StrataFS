package bucketfs

// The tests of ReadDir, part P7d of ADR 0069: its §3 and §5, and ADR 0066 §5 and §9.

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/vfs"
)

// The two lines of ADR 0069 §5 for an object that a listing cannot give.
const (
	testReadDirLostLine  = "an object of the filesystem cannot be read"
	testReadDirMatchLine = "a name does not match its object"
)

// testReadDirReply is what one call gave.
type testReadDirReply struct {
	entries []vfs.DirEntry
	eof     bool
	verf    [8]byte
	err     error
}

// testReadDirRun is one call of testOwner. It can run on any goroutine.
func testReadDirRun(fs *testFS, h vfs.Handle, cookie uint64, most uint32, plus bool) testReadDirReply {
	entries, eof, verf, err := fs.ReadDir(context.Background(), testOwner, h, cookie, [8]byte{}, most, plus)
	return testReadDirReply{entries, eof, verf, err}
}

// testReadDirLimit runs f on a goroutine, and fails the test if f does not return in testLimit.
func testReadDirLimit[T any](t testing.TB, what string, f func() T) T {
	t.Helper()
	done := make(chan T, 1)
	go func() { done <- f() }()
	return testGet(t, what, done)
}

// testReadDirSize is the size of a reply by the formula of ADR 0069 §3.
func testReadDirSize(entries []vfs.DirEntry, plus bool) int {
	size := 104
	for _, e := range entries {
		size += 24 + (len(e.Name)+3)/4*4
		switch {
		case plus && e.Attr != nil:
			size += 116
		case plus:
			size += 8
		}
	}
	return size
}

// testReadDirJudge checks what holds for every reply without an error. It can run on any goroutine.
func testReadDirJudge(r testReadDirReply, cookie uint64, most uint32, plus bool) error {
	if r.verf != [8]byte{} {
		return fmt.Errorf("the verifier is %x, want zeros (ADR 0069 §3)", r.verf)
	}
	if len(r.entries) == 0 {
		if !r.eof {
			return fmt.Errorf("the reply from cookie %d has no entry and no eof, want an entry or eof (ADR 0069 §3)", cookie)
		}
		return nil
	}
	if size := testReadDirSize(r.entries, plus); size > int(most) {
		return fmt.Errorf("the reply has %d entries and takes %d bytes, want at most %d (ADR 0069 §3)", len(r.entries), size, most)
	}
	last := cookie
	for _, e := range r.entries {
		if e.Cookie <= last {
			return fmt.Errorf("%q has the cookie %d after %d, want ascending cookies (ADR 0066 §5)", e.Name, e.Cookie, last)
		}
		last = e.Cookie
		isRight := e.Cookie >= 128 && e.Cookie < 1<<63
		switch e.Name {
		case ".":
			isRight = e.Cookie == 1
		case "..":
			isRight = e.Cookie == 2
		}
		if !isRight {
			return fmt.Errorf("%q has the cookie %d, want 1 for \".\", 2 for \"..\", and else 128 to 1<<63-1 (ADR 0066 §5)", e.Name, e.Cookie)
		}
		if (e.Attr == nil) != (e.Handle == nil) {
			return fmt.Errorf("%q has the Attr %v and the Handle %x, want both or neither (ADR 0069 §3)", e.Name, e.Attr, e.Handle)
		}
		if !plus && e.Attr != nil {
			return fmt.Errorf("%q has an Attr and a Handle without plus, want neither (ADR 0069 §3)", e.Name)
		}
	}
	return nil
}

// testReadDirWalk follows the cookies from cookie to eof, and gives the entries of each call. It can run on any
// goroutine.
func testReadDirWalk(fs *testFS, h vfs.Handle, cookie uint64, most uint32, plus bool) ([][]vfs.DirEntry, error) {
	var pages [][]vfs.DirEntry
	for range 5000 {
		r := testReadDirRun(fs, h, cookie, most, plus)
		if r.err != nil {
			return nil, fmt.Errorf("ReadDir from cookie %d with max %d and plus %v = %v, want nil (ADR 0069 §3)", cookie, most, plus, r.err)
		}
		if err := testReadDirJudge(r, cookie, most, plus); err != nil {
			return nil, err
		}
		pages = append(pages, r.entries)
		if r.eof {
			return pages, nil
		}
		cookie = r.entries[len(r.entries)-1].Cookie
	}
	return nil, errors.New("a listing has no eof after 5,000 calls (ADR 0069 §3)")
}

// testReadDirPages is testReadDirWalk for the goroutine of the test.
func testReadDirPages(t testing.TB, fs *testFS, h vfs.Handle, cookie uint64, most uint32, plus bool) [][]vfs.DirEntry {
	t.Helper()
	type answer struct {
		pages [][]vfs.DirEntry
		err   error
	}
	a := testReadDirLimit(t, "a listing ends", func() answer {
		pages, err := testReadDirWalk(fs, h, cookie, most, plus)
		return answer{pages, err}
	})
	if a.err != nil {
		t.Fatal(a.err)
	}
	return a.pages
}

// testReadDirPage is one call that must succeed.
func testReadDirPage(t testing.TB, fs *testFS, h vfs.Handle, cookie uint64, most uint32, plus bool) ([]vfs.DirEntry, bool) {
	t.Helper()
	r := testReadDirLimit(t, "ReadDir returns", func() testReadDirReply { return testReadDirRun(fs, h, cookie, most, plus) })
	if r.err != nil {
		t.Fatalf("ReadDir from cookie %d with max %d and plus %v = %v, want nil (ADR 0069 §3)", cookie, most, plus, r.err)
	}
	if err := testReadDirJudge(r, cookie, most, plus); err != nil {
		t.Fatal(err)
	}
	return r.entries, r.eof
}

// testReadDirRefused is one call of c that must give this status and no entries.
func testReadDirRefused(t testing.TB, fs *testFS, c vfs.Caller, h vfs.Handle, cookie uint64, most uint32, plus bool, want vfs.Status, section string) {
	t.Helper()
	r := testReadDirLimit(t, "ReadDir returns", func() testReadDirReply {
		entries, eof, verf, err := fs.ReadDir(context.Background(), c, h, cookie, [8]byte{}, most, plus)
		return testReadDirReply{entries, eof, verf, err}
	})
	if r.err != want || len(r.entries) != 0 {
		t.Fatalf("ReadDir from cookie %d with max %d and plus %v = %d entries, %v, want none, %v (%s)", cookie, most, plus, len(r.entries), r.err,
			want, section)
	}
}

// testReadDirWantNames checks that the entries have just these names, each once.
func testReadDirWantNames(t testing.TB, what string, entries []vfs.DirEntry, want []string) {
	t.Helper()
	var got []string
	for _, e := range entries {
		got = append(got, e.Name)
	}
	slices.Sort(got)
	want = slices.Sorted(slices.Values(want))
	if slices.Equal(got, want) {
		return
	}
	at := 0
	for at < len(got) && at < len(want) && got[at] == want[at] {
		at++
	}
	t.Fatalf("%s: %d names, want %d, each once. In byte order the first difference is at %d: %.20q, want %.20q (ADR 0069 §3)", what, len(got),
		len(want), at, got[at:min(at+1, len(got))], want[at:min(at+1, len(want))])
}

// testReadDirSameAttr compares two Attr. Two equal times can have different forms.
func testReadDirSameAttr(a, b vfs.Attr) bool {
	isSame := a.ATime.Equal(b.ATime) && a.MTime.Equal(b.MTime) && a.CTime.Equal(b.CTime)
	a.ATime, a.MTime, a.CTime = time.Time{}, time.Time{}, time.Time{}
	b.ATime, b.MTime, b.CTime = time.Time{}, time.Time{}, time.Time{}
	return isSame && a == b
}

// testReadDirSame compares two lists of entries whole.
func testReadDirSame(a, b []vfs.DirEntry) bool {
	return slices.EqualFunc(a, b, func(a, b vfs.DirEntry) bool {
		if a.FileID != b.FileID || a.Name != b.Name || a.Cookie != b.Cookie || !bytes.Equal(a.Handle, b.Handle) {
			return false
		}
		if a.Attr == nil || b.Attr == nil {
			return a.Attr == b.Attr
		}
		return testReadDirSameAttr(*a.Attr, *b.Attr)
	})
}

// testReadDirWantSound checks that an entry has the Handle of its object and the Attr of GetAttr.
func testReadDirWantSound(t testing.TB, fs *testFS, e vfs.DirEntry) {
	t.Helper()
	h := fs.handle(inode.Number(e.FileID))
	if e.Attr == nil || !bytes.Equal(e.Handle, h) {
		t.Fatalf("%q has the Handle %x and the Attr %v, want %x and an Attr (ADR 0069 §3)", e.Name, e.Handle, e.Attr, h)
	}
	attr, err := fs.getAttr(context.Background(), h)
	if err != nil {
		t.Fatalf("GetAttr of %q = %v, want nil (ADR 0069 §3)", e.Name, err)
	}
	if !testReadDirSameAttr(*e.Attr, attr) {
		t.Fatalf("%q has the Attr %+v, want that of GetAttr, %+v (ADR 0069 §2)", e.Name, *e.Attr, attr)
	}
}

// testReadDirWantBad checks that the entries with these names have no Attr and no Handle, and that all others have
// theirs.
func testReadDirWantBad(t testing.TB, fs *testFS, entries []vfs.DirEntry, bad ...string) {
	t.Helper()
	for _, e := range entries {
		if !slices.Contains(bad, e.Name) {
			testReadDirWantSound(t, fs, e)
		} else if e.Attr != nil || e.Handle != nil {
			t.Fatalf("%q, which has no sound object, has the Attr %v and the Handle %x, want neither (ADR 0066 §9)", e.Name, e.Attr, e.Handle)
		}
	}
}

// testReadDirWantLine checks that the log has exactly one line with this message, at Error and with these attributes,
// and none with the other message of ADR 0069 §5. An empty message stands for no line. It forgets the lines.
func testReadDirWantLine(t testing.TB, fs *testFS, message string, attrs map[string]string) {
	t.Helper()
	for _, m := range []string{testReadDirLostLine, testReadDirMatchLine} {
		want := 0
		if m == message {
			want = 1
		}
		lines := fs.log.takeOnly(m)
		if len(lines) != want {
			t.Fatalf("the log has %d lines %q, want %d: %+v (ADR 0069 §5)", len(lines), m, want, lines)
		}
		for _, line := range lines {
			if line.level != slog.LevelError {
				t.Errorf("the line %q has the level %v, want %v (ADR 0069 §5)", m, line.level, slog.LevelError)
			}
			for key, value := range attrs {
				if got, ok := line.attrs[key]; !ok || got != value {
					t.Errorf("the line %q has %s = %q, want %q. All its attributes: %v (ADR 0069 §5)", m, key, got, value, line.attrs)
				}
			}
		}
	}
}

// testReadDirEntry is the entry of a name that is the only one with its hash.
func testReadDirEntry(s *testStock, n inode.Number, t vfs.FileType, name string) dir.Entry {
	return dir.Entry{Cookie: s.sealer.DirHash(name) << 7, Number: uint64(n), Type: t, Name: name}
}

// testReadDirFill gives the directory d, which has a record already, these names.
func testReadDirFill(s *testStock, d inode.Number, entries ...dir.Entry) {
	s.t.Helper()
	r := s.record(d)
	r.Dir = s.names(entries...)
	s.put(d, r)
}

// testReadDirMake is a filesystem with a file for each name, all in the root directory. File i has the number
// first + i*apart. It also gives the entries, ascending by cookie.
func testReadDirMake(t testing.TB, names []string, first, apart inode.Number) (*testBucket, []dir.Entry) {
	t.Helper()
	b := testMake(t, testChunk)
	var entries []dir.Entry
	testStocked(t, b, func(s *testStock) {
		for i, name := range names {
			n := first + inode.Number(i)*apart
			s.put(n, testRecord(vfs.TypeReg, 0))
			entries = append(entries, testReadDirEntry(s, n, vfs.TypeReg, name))
		}
		testReadDirFill(s, inode.Root, entries...)
	})
	testReadDirSort(entries)
	return b, entries
}

func testReadDirSort(entries []dir.Entry) {
	slices.SortFunc(entries, func(a, b dir.Entry) int { return cmp.Compare(a.Cookie, b.Cookie) })
}

// testReadDirLong is n names of 241 bytes. Each takes 24 + 244 = 268 bytes in a reply, and 384 with plus.
func testReadDirLong(n int) []string {
	var names []string
	for i := range n {
		names = append(names, fmt.Sprintf("%04d", i)+strings.Repeat("n", 237))
	}
	return names
}

// testReadDirFind is the entry with this name.
func testReadDirFind(t testing.TB, entries []vfs.DirEntry, name string) vfs.DirEntry {
	t.Helper()
	i := slices.IndexFunc(entries, func(e vfs.DirEntry) bool { return e.Name == name })
	if i < 0 {
		t.Fatalf("the listing does not have %q (ADR 0069 §3)", name)
	}
	return entries[i]
}

// "." has the cookie 1 and ".." the cookie 2, and the root directory is its own parent (ADR 0069 §3, ADR 0066 §5).
func TestReadDirDots(t *testing.T) {
	cases := []struct {
		name      string
		isStocked bool
		d, parent inode.Number
		others    []string
	}{
		{"an empty root directory", false, inode.Root, inode.Root, nil},
		{"a directory in the root directory", true, 300, inode.Root, []string{"low"}},
		{"an empty directory below it", true, 600, 300, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := testMake(t, testChunk)
			if c.isStocked {
				testStocked(t, b, func(s *testStock) {
					root := s.record(inode.Root)
					root.NLink = 3
					s.put(inode.Root, root)
					top := testRecord(vfs.TypeDir, inode.Root)
					top.NLink = 3
					s.put(300, top)
					s.put(600, testRecord(vfs.TypeDir, 300))
					testReadDirFill(s, inode.Root, testReadDirEntry(s, 300, vfs.TypeDir, "top"))
					testReadDirFill(s, 300, testReadDirEntry(s, 600, vfs.TypeDir, "low"))
				})
			}
			fs := testOpen(t, b, nil)
			h := fs.handle(c.d)
			fs.log.take()
			for _, plus := range []bool{false, true} {
				entries, eof := testReadDirPage(t, fs, h, 0, 65536, plus)
				testReadDirWantNames(t, "from cookie 0", entries, append([]string{".", ".."}, c.others...))
				if !eof {
					t.Errorf("a whole listing with plus %v has no eof, want eof (ADR 0069 §3)", plus)
				}
				if entries[0].FileID != uint64(c.d) || entries[1].FileID != uint64(c.parent) {
					t.Errorf("with plus %v, \".\" has the FileID %d and \"..\" has %d, want %d and %d (ADR 0069 §3)", plus, entries[0].FileID,
						entries[1].FileID, c.d, c.parent)
				}
				after, eof := testReadDirPage(t, fs, h, 1, 65536, plus)
				if !eof || !testReadDirSame(after, entries[1:]) {
					t.Errorf("from cookie 1 with plus %v: %+v and eof %v, want all but \".\", %+v, and eof (ADR 0066 §5)", plus, after, eof, entries[1:])
				}
				if plus {
					testReadDirWantBad(t, fs, entries)
				}
			}
			if lines := fs.log.take(); len(lines) != 0 {
				t.Errorf("the log has %+v, want no line for a sound directory (ADR 0069 §5)", lines)
			}
		})
	}
}

// The entries come by ascending cookie, each once. With plus they have the Handle of Lookup and the Attr of GetAttr. The
// verifier that comes in is not looked at (ADR 0069 §3, ADR 0066 §5).
func TestReadDirOrder(t *testing.T) {
	b := testMake(t, testChunk)
	var stored []dir.Entry
	testStocked(t, b, func(s *testStock) {
		for i := range 40 {
			n := inode.Number(300 + i)
			r := testRecord(vfs.TypeReg, 0)
			switch i {
			case 38:
				r = testRecord(vfs.TypeLnk, 0)
				r.Tree = s.file([]byte("target"))
			case 39:
				r = testRecord(vfs.TypeDir, inode.Root)
			default:
				r.Mode = 0o600 | uint32(i%8)
				r.UID = uint32(1000 + i)
				if i%5 == 0 {
					r.Tree = s.file(testBytes(i, 100*i+1))
				}
			}
			s.put(n, r)
			stored = append(stored, testReadDirEntry(s, n, r.Type, fmt.Sprintf("%s%02d", strings.Repeat("n", i), i)))
		}
		root := s.record(inode.Root)
		root.NLink = 3
		s.put(inode.Root, root)
		testReadDirFill(s, inode.Root, stored...)
	})
	testReadDirSort(stored)
	fs := testOpen(t, b, nil)

	for _, plus := range []bool{false, true} {
		entries, eof := testReadDirPage(t, fs, fs.Root(), 2, 65536, plus)
		if len(entries) != 40 || !eof {
			t.Fatalf("with plus %v: %d entries and eof %v, want 40 and eof (ADR 0069 §3)", plus, len(entries), eof)
		}
		for i, e := range entries {
			want := stored[i]
			if e.Name != want.Name || e.FileID != want.Number || e.Cookie != want.Cookie {
				t.Errorf("entry %d with plus %v is %q with the FileID %d and the cookie %d, want %q, %d and %d (ADR 0066 §5)", i, plus, e.Name,
					e.FileID, e.Cookie, want.Name, want.Number, want.Cookie)
			}
			if !plus {
				continue
			}
			testReadDirWantSound(t, fs, e)
			type answer struct {
				h    vfs.Handle
				attr vfs.Attr
				err  error
			}
			a := testReadDirLimit(t, "Lookup returns", func() answer {
				h, attr, err := fs.Lookup(context.Background(), testOwner, fs.Root(), e.Name)
				return answer{h, attr, err}
			})
			if a.err != nil || !bytes.Equal(a.h, e.Handle) || !testReadDirSameAttr(a.attr, *e.Attr) {
				t.Errorf("Lookup of %q = %x, %+v, %v, want what the listing has, %x and %+v (ADR 0069 §3)", e.Name, a.h, a.attr, a.err, e.Handle,
					*e.Attr)
			}
		}
		other := testReadDirLimit(t, "ReadDir returns", func() testReadDirReply {
			verf := [8]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
			entries, eof, out, err := fs.ReadDir(context.Background(), testOwner, fs.Root(), 2, verf, 65536, plus)
			return testReadDirReply{entries, eof, out, err}
		})
		if other.err != nil || other.verf != [8]byte{} || !other.eof || !testReadDirSame(other.entries, entries) {
			t.Errorf("with plus %v and a verifier of 0xff bytes: %d entries, eof %v, the verifier %x and %v, want the same 40, eof, zeros and nil "+
				"(ADR 0069 §3)", plus, len(other.entries), other.eof, other.verf, other.err)
		}
	}
}

// max is exact. A reply takes 104 bytes, and each name of 241 bytes 268, or 384 with plus. The dots take 28 each, or 144
// with plus (ADR 0069 §3).
func TestReadDirMax(t *testing.T) {
	names := testReadDirLong(40)
	b, _ := testReadDirMake(t, names, 300, 1)
	fs := testOpen(t, b, nil)
	cases := []struct {
		most   uint32
		cookie uint64
		plus   bool
		want   int
		eof    bool
	}{
		{512, 2, false, 1, false},
		{1024, 2, false, 3, false},
		{4096, 2, false, 14, false},
		{8192, 2, false, 30, false},
		{65536, 2, false, 40, true},
		{512, 2, true, 1, false},
		{1024, 2, true, 2, false},
		{4096, 2, true, 10, false},
		{8192, 2, true, 21, false},
		{65536, 2, true, 40, true},
		// 104 + 3*268 = 908 and 104 + 2*384 = 872 are full to the last byte.
		{908, 2, false, 3, false},
		{907, 2, false, 2, false},
		{872, 2, true, 2, false},
		{871, 2, true, 1, false},
		// 104 + 2*28 + 3*268 = 964, and one more would be 1,232.
		{1024, 0, false, 5, false},
		// 104 + 2*144 + 384 = 776, and one more would be 1,160.
		{1024, 0, true, 3, false},
	}
	for _, c := range cases {
		entries, eof := testReadDirPage(t, fs, fs.Root(), c.cookie, c.most, c.plus)
		if len(entries) != c.want || eof != c.eof {
			t.Errorf("max %d from cookie %d with plus %v: %d entries and eof %v, want %d and %v (ADR 0069 §3)", c.most, c.cookie, c.plus, len(entries),
				eof, c.want, c.eof)
		}
	}
	for _, most := range []uint32{512, 1024, 4096, 8192, 65536} {
		for _, plus := range []bool{false, true} {
			pages := testReadDirPages(t, fs, fs.Root(), 0, most, plus)
			testReadDirWantNames(t, fmt.Sprintf("a listing with max %d and plus %v", most, plus), slices.Concat(pages...),
				append([]string{".", ".."}, names...))
		}
	}
}

// If the first entry does not fit, the call gives ErrTooSmall. It needs 104 + 268 = 372 bytes, and 104 + 384 = 488 with
// plus (ADR 0069 §3).
func TestReadDirTooSmall(t *testing.T) {
	b, stored := testReadDirMake(t, testReadDirLong(40), 300, 1)
	fs := testOpen(t, b, nil)
	for _, c := range []struct {
		plus bool
		need uint32
	}{{false, 372}, {true, 488}} {
		for _, most := range []uint32{0, 1, c.need - 1} {
			testReadDirRefused(t, fs, testOwner, fs.Root(), 2, most, c.plus, vfs.ErrTooSmall, "ADR 0069 §3")
		}
		entries, eof := testReadDirPage(t, fs, fs.Root(), 2, c.need, c.plus)
		if len(entries) != 1 || eof || entries[0].Name != stored[0].Name {
			t.Errorf("max %d with plus %v: %d entries and eof %v, want just the one with the lowest cookie and no eof (ADR 0069 §3)", c.need, c.plus,
				len(entries), eof)
		}
	}
}

// Any number is a valid cookie. If nothing is left, the call gives no entries and eof, whatever max is (ADR 0069 §3, ADR
// 0066 §5).
func TestReadDirNothingLeft(t *testing.T) {
	b, stored := testReadDirMake(t, testReadDirLong(40), 300, 1)
	fs := testOpen(t, b, nil)
	for _, plus := range []bool{false, true} {
		for _, cookie := range []uint64{stored[39].Cookie, 1 << 63, math.MaxUint64} {
			entries, eof := testReadDirPage(t, fs, fs.Root(), cookie, 0, plus)
			if len(entries) != 0 || !eof {
				t.Errorf("from cookie %d with max 0 and plus %v: %d entries and eof %v, want none and eof (ADR 0069 §3)", cookie, plus, len(entries), eof)
			}
		}
		// Nobody issued 77, nor the number after the cookie of a name that is alone with its hash.
		for _, c := range []struct {
			cookie uint64
			first  int
		}{{77, 0}, {stored[4].Cookie + 1, 5}} {
			entries, eof := testReadDirPage(t, fs, fs.Root(), c.cookie, 65536, plus)
			if len(entries) != 40-c.first || !eof || entries[0].Cookie != stored[c.first].Cookie {
				t.Errorf("from cookie %d with plus %v: %d entries and eof %v, want the %d above that cookie and eof (ADR 0066 §5)", c.cookie, plus,
					len(entries), eof, 40-c.first)
			}
		}
	}
}

// The changes that no point has stored are part of a listing, also after a point and after one that failed (ADR 0069 §2,
// ADR 0066 §5).
func TestReadDirChanges(t *testing.T) {
	for _, isFailed := range []bool{false, true} {
		t.Run(fmt.Sprintf("a point fails: %v", isFailed), func(t *testing.T) {
			// a, b, c and e are 300 to 303.
			b, _ := testReadDirMake(t, []string{"a", "b", "c", "e"}, 300, 1)
			fs := testOpen(t, b, nil)
			var made inode.Number
			fs.step(func(s *change.Step) error {
				if err := s.Unlink(inode.Root, "b"); err != nil {
					return err
				}
				if err := s.Link(inode.Root, "c", 303, vfs.TypeReg); err != nil {
					return err
				}
				var err error
				if made, err = s.Create(inode.Root, testRecord(vfs.TypeReg, 0)); err != nil {
					return err
				}
				return s.Link(inode.Root, "d", made, vfs.TypeReg)
			})
			check := func(when string) {
				t.Helper()
				for _, plus := range []bool{false, true} {
					entries := slices.Concat(testReadDirPages(t, fs, fs.Root(), 0, 512, plus)...)
					testReadDirWantNames(t, when, entries, []string{".", "..", "a", "c", "d", "e"})
					for name, want := range map[string]inode.Number{"a": 300, "c": 303, "d": made, "e": 303} {
						if got := testReadDirFind(t, entries, name).FileID; got != uint64(want) {
							t.Errorf("%s, %q has the FileID %d, want the newest one, %d (ADR 0069 §2)", when, name, got, want)
						}
					}
					if plus {
						testReadDirWantBad(t, fs, entries)
					}
				}
			}
			check("before a point")
			if isFailed {
				fs.failPoint()
				check("after a point that failed")
				fs.flushAfterFailure()
			} else {
				fs.flush()
			}
			check("after a point")
		})
	}
}

// One call takes at most 1,024 changed names. With the dots, the first call has 1,026 entries, and 1,100 - 1,024 = 76 are
// left (ADR 0069 §3).
func TestReadDirManyChanges(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) { s.put(300, testRecord(vfs.TypeReg, 0)) })
	fs := testOpen(t, b, nil)
	var names []string
	for i := range 1100 {
		names = append(names, fmt.Sprintf("f%04d", i))
	}
	testReadDirLink(fs, names)
	first, eof := testReadDirPage(t, fs, fs.Root(), 0, testMiB, false)
	if len(first) != 1026 || eof {
		t.Fatalf("the first call gives %d entries and eof %v, want 1,026 and no eof (ADR 0069 §3)", len(first), eof)
	}
	second, eof := testReadDirPage(t, fs, fs.Root(), first[1025].Cookie, testMiB, false)
	if len(second) != 76 || !eof {
		t.Fatalf("the second call gives %d entries and eof %v, want 76 and eof (ADR 0069 §3)", len(second), eof)
	}
	testReadDirWantNames(t, "both calls", slices.Concat(first, second), append([]string{".", ".."}, names...))
}

// The range of a call ends at its 1,024th changed name, so no stored name above that is in the answer. Else the next call
// would begin above the changed names between, and nobody would see them (ADR 0069 §3).
func TestReadDirCutByChanges(t *testing.T) {
	b := testMake(t, testChunk)
	var stored, linked []dir.Entry
	var limit uint64
	testStocked(t, b, func(s *testStock) {
		s.put(300, testRecord(vfs.TypeReg, 0))
		for i := range 1100 {
			linked = append(linked, testReadDirEntry(s, 300, vfs.TypeReg, fmt.Sprintf("f%04d", i)))
		}
		testReadDirSort(linked)
		limit = linked[1023].Cookie
		// 20 stored names are below the 1,024th change, and 20 above it.
		below, above := 0, 0
		for i := 0; len(stored) < 40; i++ {
			n := inode.Number(1000 + len(stored))
			e := testReadDirEntry(s, n, vfs.TypeReg, fmt.Sprintf("s%05d", i))
			switch {
			case e.Cookie < limit && below < 20:
				below++
			case e.Cookie > limit && above < 20:
				above++
			default:
				continue
			}
			s.put(n, testRecord(vfs.TypeReg, 0))
			stored = append(stored, e)
		}
		testReadDirFill(s, inode.Root, stored...)
	})
	fs := testOpen(t, b, nil)
	var names []string
	for _, e := range linked {
		names = append(names, e.Name)
	}
	testReadDirLink(fs, names)

	all := []string{".", ".."}
	first := []string{".", ".."}
	for _, e := range slices.Concat(stored, linked) {
		all = append(all, e.Name)
		if e.Cookie <= limit {
			first = append(first, e.Name)
		}
	}
	entries, eof := testReadDirPage(t, fs, fs.Root(), 0, testMiB, false)
	if last := entries[len(entries)-1].Cookie; last > limit || eof {
		t.Errorf("the first call ends at cookie %d with eof %v, want at most the 1,024th changed one, %d, and no eof (ADR 0069 §3)", last, eof, limit)
	}
	testReadDirWantNames(t, "the first call, with 1,024 changed names, 20 stored ones and the dots", entries, first)
	testReadDirWantNames(t, "before a point", slices.Concat(testReadDirPages(t, fs, fs.Root(), 0, testMiB, false)...), all)
	fs.flush()
	testReadDirWantNames(t, "after a point", slices.Concat(testReadDirPages(t, fs, fs.Root(), 0, testMiB, false)...), all)
}

// testReadDirLink gives the file 300 these names in the root directory, 100 in a step.
func testReadDirLink(fs *testFS, names []string) {
	fs.t.Helper()
	for part := range slices.Chunk(names, 100) {
		fs.step(func(s *change.Step) error {
			for _, name := range part {
				if err := s.Link(inode.Root, name, 300, vfs.TypeReg); err != nil {
					return err
				}
			}
			return nil
		})
	}
}

// The range of a call ends with its leaf too, so a changed name of a later leaf is not in the answer. Else the next call
// would begin above the stored names below it (ADR 0069 §3, ADR 0066 §5).
func TestReadDirCutByLeaf(t *testing.T) {
	names := testReadDirLong(400)
	var links []string
	for i := range 50 {
		links = append(links, fmt.Sprintf("new-%02d", i))
	}
	b := testMake(t, testChunk)
	var linked []dir.Entry
	testStocked(t, b, func(s *testStock) {
		var stored []dir.Entry
		for i, name := range names {
			n := inode.Number(300 + i)
			s.put(n, testRecord(vfs.TypeReg, 0))
			stored = append(stored, testReadDirEntry(s, n, vfs.TypeReg, name))
		}
		testReadDirFill(s, inode.Root, stored...)
		for _, name := range links {
			linked = append(linked, testReadDirEntry(s, 300, vfs.TypeReg, name))
		}
	})
	fs := testOpen(t, b, nil)

	// The premise: new names are inside the first leaf, and above the first stored name of the second one.
	leaves := testReadDirPages(t, fs, fs.Root(), 2, testMiB, false)
	if len(leaves) < 2 {
		t.Fatalf("400 long names came in %d call, want at least 2 (ADR 0069 §3)", len(leaves))
	}
	end, start := leaves[0][len(leaves[0])-1].Cookie, leaves[1][0].Cookie
	inFirst, inLater := 0, 0
	for _, e := range linked {
		if e.Cookie < end {
			inFirst++
		}
		if e.Cookie > start {
			inLater++
		}
	}
	if inFirst == 0 || inLater == 0 {
		t.Fatalf("%d new names are in the first leaf and %d in later ones, and the test needs some in each", inFirst, inLater)
	}

	testReadDirLink(fs, links)
	all := slices.Concat([]string{".", ".."}, names, links)
	for _, when := range []string{"before a point", "after a point"} {
		if when == "after a point" {
			fs.flush()
		}
		for _, plus := range []bool{false, true} {
			pages := testReadDirPages(t, fs, fs.Root(), 0, testMiB, plus)
			testReadDirWantNames(t, fmt.Sprintf("%s with plus %v", when, plus), slices.Concat(pages...), all)
		}
	}
}

// If nothing of the first leaf is left, the call takes the next one. The 400 names have 400*259 = 103,600 bytes of
// entries, and a leaf has at most 65,520 (ADR 0069 §3).
func TestReadDirPageWithNothingLeft(t *testing.T) {
	names := testReadDirLong(400)
	b, _ := testReadDirMake(t, names, 300, 1)
	fs := testOpen(t, b, nil)
	first, eof := testReadDirPage(t, fs, fs.Root(), 2, testMiB, false)
	if len(first) == 0 || len(first) >= 400 || eof {
		t.Fatalf("the first call gives %d entries and eof %v, want those of one leaf, so 1 to 399, and no eof (ADR 0069 §3)", len(first), eof)
	}
	isGone := make(map[string]bool)
	for part := range slices.Chunk(first, 100) {
		fs.step(func(s *change.Step) error {
			for _, e := range part {
				if err := s.Unlink(inode.Root, e.Name); err != nil {
					return err
				}
			}
			return nil
		})
		for _, e := range part {
			isGone[e.Name] = true
		}
	}
	var left []string
	for _, name := range names {
		if !isGone[name] {
			left = append(left, name)
		}
	}
	if again, _ := testReadDirPage(t, fs, fs.Root(), 2, testMiB, false); len(again) == 0 {
		t.Fatalf("with the names of the first leaf removed, the same call gives no entry, and %d names are left (ADR 0069 §3)", len(left))
	}
	pages := testReadDirPages(t, fs, fs.Root(), 2, testMiB, false)
	testReadDirWantNames(t, "with the names of the first leaf removed", slices.Concat(pages...), left)
}

// One call takes one leaf, so a directory with several needs several calls, and only the last one has eof (ADR 0069 §3).
func TestReadDirLeaves(t *testing.T) {
	names := testReadDirLong(400)
	b, _ := testReadDirMake(t, names, 300, 1)
	fs := testOpen(t, b, nil)
	pages := testReadDirPages(t, fs, fs.Root(), 0, testMiB, false)
	if len(pages) < 2 {
		t.Errorf("103,600 bytes of entries came in %d call, want at least 2 (ADR 0069 §3)", len(pages))
	}
	testReadDirWantNames(t, "all leaves", slices.Concat(pages...), append([]string{".", ".."}, names...))
}

// testReadDirSpread is a mount with 130 files, each in a block of the inode file of its own, 1 to 130. It also gives the
// keys of these blocks.
func testReadDirSpread(t testing.TB) (*testFS, []string, map[string]bool) {
	t.Helper()
	var names []string
	for i := range 130 {
		names = append(names, fmt.Sprintf("f%03d", i+1))
	}
	b, _ := testReadDirMake(t, names, 256, 256)
	fs := testOpen(t, b, nil)
	keys := make(map[string]bool)
	for i := range 130 {
		keys[fs.inodeKey(inode.Number(256*(i+1)))] = true
	}
	if len(keys) != 130 {
		t.Fatalf("the 130 files are in %d blocks, and the test needs 130", len(keys))
	}
	return fs, names, keys
}

// With plus, one call asks for at most 128 blocks of the inode file. The dots of the root directory need none, so the
// first call has 130 entries. No block is fetched twice (ADR 0069 §3, ADR 0066 §5).
func TestReadDirManyBlocks(t *testing.T) {
	fs, names, keys := testReadDirSpread(t)
	first, eof := testReadDirPage(t, fs, fs.Root(), 0, testMiB, true)
	if len(first) != 130 || eof {
		t.Fatalf("the first call gives %d entries and eof %v, want 130, the dots among them, and no eof (ADR 0069 §3)", len(first), eof)
	}
	second, eof := testReadDirPage(t, fs, fs.Root(), first[129].Cookie, testMiB, true)
	if len(second) != 2 || !eof {
		t.Fatalf("the second call gives %d entries and eof %v, want 2 and eof (ADR 0069 §3)", len(second), eof)
	}
	all := slices.Concat(first, second)
	testReadDirWantNames(t, "both calls", all, append([]string{".", ".."}, names...))
	for _, e := range all {
		if e.Attr == nil {
			t.Errorf("%q has no Attr, want one (ADR 0069 §3)", e.Name)
		}
	}
	for key := range keys {
		if got := fs.bucket.gets(testKey(key)); got != 1 {
			t.Errorf("the block %s was fetched %d times, want once (ADR 0066 §5)", key, got)
		}
	}
}

// With plus, a call has at most 8 blocks of the inode file at once (ADR 0069 §3).
func TestReadDirEightAtOnce(t *testing.T) {
	fs, _, keys := testReadDirSpread(t)
	isFile := func(key string) bool { return keys[key] }
	release := fs.bucket.hang(isFile)
	done := make(chan testReadDirReply, 1)
	root := fs.Root()
	go func() { done <- testReadDirRun(fs, root, 0, testMiB, true) }()
	testUntil(t, "the listing asks for 8 blocks of the inode file (ADR 0069 §3)", func() bool { return fs.bucket.gets(isFile) >= 8 })
	time.Sleep(testPause)
	if got := fs.bucket.gets(isFile); got != 8 {
		t.Errorf("%d blocks of the inode file are asked for at once, want 8 (ADR 0069 §3)", got)
	}
	release()
	r := testGet(t, "ReadDir returns when the store answers", done)
	if r.err != nil {
		t.Fatalf("ReadDir = %v, want nil (ADR 0069 §3)", r.err)
	}
	if err := testReadDirJudge(r, 0, testMiB, true); err != nil {
		t.Fatal(err)
	}
	if len(r.entries) != 130 || r.eof {
		t.Errorf("ReadDir gives %d entries and eof %v, want 130 and no eof (ADR 0069 §3)", len(r.entries), r.eof)
	}
}

// 64 listings with plus wait for the store at the same moment, and all of them end when it answers (ADR 0066 §14).
//
// This test does not show the bound there, of at most 512 blocks that were not let go of. The bucket sees which Gets are
// open, and not which blocks a listing still holds. Of open Gets there are never near 512: the block layer has 32 at
// once, and calls that want one block share its Get (ADR 0063 §9, §13).
func TestReadDirManyListings(t *testing.T) {
	const listings = 64
	var names []string
	for i := range 40 {
		names = append(names, fmt.Sprintf("f%03d", i+1))
	}
	// File i is alone in the block i + 1 of the inode file.
	b, _ := testReadDirMake(t, names, 256, 256)
	fs := testOpen(t, b, nil)
	keys := make(map[string]bool)
	for i := range names {
		n := inode.Number(i+1) * 256
		keys[fs.inodeKey(n)] = true
	}
	isFile := func(key string) bool { return keys[key] }
	root := fs.Root()
	release := b.hang(isFile)
	fs.permits.forget()
	done := make(chan testReadDirReply, listings)
	for range listings {
		go func() { done <- testReadDirRun(fs, root, 0, testMiB, true) }()
	}
	testUntil(t, "64 listings have begun to fetch, and some wait for records", func() bool {
		asked, _ := fs.permits.seen()
		return len(asked) >= listings && b.gets(isFile) >= 8
	})
	release()
	for range listings {
		r := testGet(t, "each of 64 listings returns when the store answers", done)
		if r.err != nil {
			t.Fatalf("ReadDir beside 63 others = %v, want nil (ADR 0069 §3)", r.err)
		}
		if err := testReadDirJudge(r, 0, testMiB, true); err != nil {
			t.Fatal(err)
		}
		testReadDirWantNames(t, "beside 63 other listings", r.entries, append([]string{".", ".."}, names...))
		if !r.eof {
			t.Error("a whole listing beside 63 others has no eof (ADR 0069 §3)")
		}
		for _, e := range r.entries {
			if e.Attr == nil {
				t.Errorf("%q has no Attr beside 63 other listings, want one (ADR 0069 §3)", e.Name)
			}
		}
	}
}

// A listing has no clock of its own, so a slow fetch that goes on is not cut (ADR 0069 §3, Assumption 10).
func TestReadDirHasNoClock(t *testing.T) {
	for _, plus := range []bool{false, true} {
		t.Run(fmt.Sprintf("plus %v", plus), func(t *testing.T) {
			b, names := testReadDirMoved(t)
			fs := testOpen(t, b, nil)
			h := fs.handle(300)
			leaf := testKey(fs.leafKey(300, "x"))
			before := b.gets(leaf)
			release := b.hang(leaf)
			done := make(chan testReadDirReply, 1)
			go func() { done <- testReadDirRun(fs, h, 0, testMiB, plus) }()
			testUntil(t, "the listing asks for the leaf", func() bool { return b.gets(leaf) > before })
			fs.clock.set(time.Hour)
			time.Sleep(testPause)
			select {
			case r := <-done:
				t.Fatalf("after an hour on the clock ReadDir = %d entries, %v, and its leaf has not come, want no answer yet (ADR 0069 §3)",
					len(r.entries), r.err)
			default:
			}
			release()
			r := testGet(t, "ReadDir returns when the leaf has come", done)
			if r.err != nil {
				t.Fatalf("ReadDir after a slow fetch = %v, want nil (ADR 0069 §3)", r.err)
			}
			if err := testReadDirJudge(r, 0, testMiB, plus); err != nil {
				t.Fatal(err)
			}
			testReadDirWantNames(t, "after a slow fetch", r.entries, slices.Concat([]string{".", ".."}, names))
			if !r.eof {
				t.Error("the whole listing has no eof after a slow fetch (ADR 0069 §3)")
			}
		})
	}
}

// The attributes are the newest ones, and an object that is not stored needs no Get (ADR 0069 §2). The directory 600 and
// its parent 900 are in the blocks 2 and 3 of the inode file, the stored files in block 5, and the new ones near the root
// directory, in block 0. So nothing but a needless fetch asks for block 0.
func TestReadDirOtherTurns(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		root := s.record(inode.Root)
		root.NLink = 3
		s.put(inode.Root, root)
		parent := testRecord(vfs.TypeDir, inode.Root)
		parent.NLink = 3
		s.put(900, parent)
		s.put(600, testRecord(vfs.TypeDir, 900))
		s.put(1300, testRecord(vfs.TypeReg, 0))
		s.put(1301, testRecord(vfs.TypeReg, 0))
		testReadDirFill(s, inode.Root, testReadDirEntry(s, 900, vfs.TypeDir, "parent"))
		testReadDirFill(s, 900, testReadDirEntry(s, 600, vfs.TypeDir, "dir"))
		testReadDirFill(s, 600, testReadDirEntry(s, 1300, vfs.TypeReg, "stored0"), testReadDirEntry(s, 1301, vfs.TypeReg, "stored1"))
	})
	fs := testOpen(t, b, nil)

	// The size of each file, and its mode.
	type values struct {
		size uint64
		mode uint32
	}
	want := map[string]values{"stored0": {0, 0o640}, "stored1": {0, 0o644}}
	fs.step(func(s *change.Step) error {
		at, ok, err := s.Object(1300)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("the test changes 1300, which is not there")
		}
		at.Record.Mode = 0o640
		return s.SetRecord(1300, at.Record)
	})
	for i := range 3 {
		name := fmt.Sprintf("new%d", i)
		r := testRecord(vfs.TypeReg, 0)
		r.Mode = 0o600 | uint32(i)
		var n inode.Number
		fs.step(func(s *change.Step) error {
			var err error
			if n, err = s.Create(inode.Root, r); err != nil {
				return err
			}
			if err := s.Write(n, 0, testBytes(i, i+1)); err != nil {
				return err
			}
			return s.Link(600, name, n, vfs.TypeReg)
		})
		if n >= inode.PerBlock {
			t.Fatalf("the new object has the number %d, and the test needs one in block 0 (ADR 0065 §7)", n)
		}
		want[name] = values{uint64(i + 1), r.Mode}
	}

	block := testKey(fs.inodeKey(inode.Root))
	before := b.gets(block)
	entries, eof := testReadDirPage(t, fs, fs.handle(600), 0, 65536, true)
	if got := b.gets(block) - before; got != 0 {
		t.Errorf("the listing asked %d times for the block of the objects that only the sets have, want 0 (ADR 0069 §2)", got)
	}
	if !eof {
		t.Error("the whole listing has no eof (ADR 0069 §3)")
	}
	testReadDirWantNames(t, "stored and new files", entries, []string{".", "..", "new0", "new1", "new2", "stored0", "stored1"})
	for name, v := range want {
		e := testReadDirFind(t, entries, name)
		if e.Attr == nil || e.Attr.Mode != v.mode || e.Attr.Size != v.size {
			t.Errorf("%q has the Attr %+v, want the mode %#o and the size %d (ADR 0069 §2)", name, e.Attr, v.mode, v.size)
		}
	}
	testReadDirWantBad(t, fs, entries)
}

// The number of an entry with a free record is given to no creation, once a listing with plus has met it (ADR 0069 §3, ADR
// 0066 §9). Two other buckets show which number fs.add gives without a listing.
//
// The Gets without plus are not counted here, as they are in TestReadDirDamage. A new object in the root directory gets a
// number in the block of that directory's own record (ADR 0065 §7), and each listing of the root directory reads that block.
func TestReadDirFreeRecord(t *testing.T) {
	// made is the numbers of three new files in a filesystem in which the name "bad" has the number n and no record.
	made := func(name string, n inode.Number, isListed bool) []inode.Number {
		var numbers []inode.Number
		ok := t.Run(name, func(t *testing.T) {
			b := testMake(t, testChunk)
			testStocked(t, b, func(s *testStock) {
				s.put(1000, testRecord(vfs.TypeReg, 0))
				s.put(1001, testRecord(vfs.TypeReg, 0))
				testReadDirFill(s, inode.Root, testReadDirEntry(s, 1000, vfs.TypeReg, "good0"), testReadDirEntry(s, n, vfs.TypeReg, "bad"),
					testReadDirEntry(s, 1001, vfs.TypeReg, "good1"))
			})
			fs := testOpen(t, b, nil)
			if isListed {
				names := []string{".", "..", "bad", "good0", "good1"}
				entries, _ := testReadDirPage(t, fs, fs.Root(), 0, 65536, false)
				testReadDirWantNames(t, "without plus", entries, names)
				testReadDirWantLine(t, fs, "", nil)

				entries, eof := testReadDirPage(t, fs, fs.Root(), 0, 65536, true)
				testReadDirWantNames(t, "with plus", entries, names)
				if got := testReadDirFind(t, entries, "bad").FileID; got != uint64(n) || !eof {
					t.Errorf("the name with a free record has the FileID %d, and eof is %v, want %d and eof (ADR 0066 §9)", got, eof, n)
				}
				testReadDirWantBad(t, fs, entries, "bad")
				testReadDirWantLine(t, fs, testReadDirMatchLine, map[string]string{"directory": "1", "inode": fmt.Sprint(n), "reason": "free"})
			}
			for i := range 3 {
				numbers = append(numbers, fs.add(inode.Root, fmt.Sprintf("new%d", i), testRecord(vfs.TypeReg, 0)))
			}
		})
		if !ok {
			t.FailNow()
		}
		return numbers
	}
	next := made("which number comes next", 4000, false)[0]
	if got := made("the number without a listing", next, false)[0]; got != next {
		t.Fatalf("without a listing the first creation gets %d, and the test needs %d", got, next)
	}
	if got := made("the number after a listing", next, true); slices.Contains(got, next) {
		t.Errorf("after the listing three creations get %v, want none of them to get %d, which an entry names (ADR 0066 §9)", got, next)
	}
}

// An entry whose object is damaged, newer or another one than it says is listed without Attr and Handle, and its
// neighbours come with them (ADR 0066 §9, ADR 0069 §5).
func TestReadDirDamage(t *testing.T) {
	// stock makes the record of 1500, and gives the type of its entry.
	cases := []struct {
		name  string
		stock func(s *testStock) vfs.FileType
		line  string
		attrs map[string]string
	}{
		{"another type", func(s *testStock) vfs.FileType {
			s.put(1500, testRecord(vfs.TypeReg, 0))
			return vfs.TypeLnk
		}, testReadDirMatchLine, map[string]string{"directory": "1", "inode": "1500", "reason": "type"}},
		{"another parent", func(s *testStock) vfs.FileType {
			s.put(900, testRecord(vfs.TypeDir, inode.Root))
			s.put(1500, testRecord(vfs.TypeDir, 900))
			return vfs.TypeDir
		}, testReadDirMatchLine, map[string]string{"directory": "1", "inode": "1500", "reason": "parent"}},
		{"a wrong mode", func(s *testStock) vfs.FileType {
			s.put(1500, testRecord(vfs.TypeReg, 0))
			s.patchRecord(1500, func(raw []byte) { raw[10], raw[11] = 0xff, 0xff })
			return vfs.TypeReg
		}, testReadDirLostLine, map[string]string{"inode": "1500", "reason": "record", "rule": "Mode"}},
		{"a newer record", func(s *testStock) vfs.FileType {
			s.put(1500, testRecord(vfs.TypeReg, 0))
			s.patchRecord(1500, func(raw []byte) { raw[60] |= 0x10 })
			return vfs.TypeReg
		}, testReadDirLostLine, map[string]string{"inode": "1500", "reason": "newer", "version": "1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := testMake(t, testChunk)
			testStocked(t, b, func(s *testStock) {
				s.put(1000, testRecord(vfs.TypeReg, 0))
				s.put(1001, testRecord(vfs.TypeReg, 0))
				kind := c.stock(s)
				testReadDirFill(s, inode.Root, testReadDirEntry(s, 1000, vfs.TypeReg, "good0"), testReadDirEntry(s, 1500, kind, "bad"),
					testReadDirEntry(s, 1001, vfs.TypeReg, "good1"))
			})
			fs := testOpen(t, b, nil)
			testReadDirWithoutPlus(t, fs, testKey(fs.inodeKey(1500)), []string{".", "..", "bad", "good0", "good1"})

			entries, eof := testReadDirPage(t, fs, fs.Root(), 0, 65536, true)
			testReadDirWantNames(t, "with plus", entries, []string{".", "..", "bad", "good0", "good1"})
			if got := testReadDirFind(t, entries, "bad").FileID; got != 1500 || !eof {
				t.Errorf("the damaged name has the FileID %d, and eof is %v, want 1500 and eof (ADR 0066 §9)", got, eof)
			}
			testReadDirWantBad(t, fs, entries, "bad")
			testReadDirWantLine(t, fs, c.line, c.attrs)
		})
	}
}

// testReadDirWithoutPlus lists the root directory without plus. That reads no object, so it logs nothing and gets no block
// that match accepts.
func testReadDirWithoutPlus(t testing.TB, fs *testFS, match func(string) bool, names []string) {
	t.Helper()
	before := fs.bucket.gets(match)
	entries, eof := testReadDirPage(t, fs, fs.Root(), 0, 65536, false)
	testReadDirWantNames(t, "without plus", entries, names)
	if !eof {
		t.Error("the listing without plus has no eof (ADR 0069 §3)")
	}
	if got := fs.bucket.gets(match) - before; got != 0 {
		t.Errorf("the listing without plus fetched the block of an object %d times, want 0 (ADR 0069 §3)", got)
	}
	testReadDirWantLine(t, fs, "", nil)
}

// A lost block of the inode file takes the attributes of each entry in it, and gives one line. That has the entry with the
// lower cookie (ADR 0069 §3, §5).
func TestReadDirLostBlock(t *testing.T) {
	for _, reason := range []string{"missing", "damaged"} {
		t.Run(reason, func(t *testing.T) {
			b := testMake(t, testChunk)
			var bad []dir.Entry
			testStocked(t, b, func(s *testStock) {
				for _, n := range []inode.Number{1000, 1001, 1500, 1501} {
					s.put(n, testRecord(vfs.TypeReg, 0))
				}
				bad = []dir.Entry{testReadDirEntry(s, 1500, vfs.TypeReg, "bad0"), testReadDirEntry(s, 1501, vfs.TypeReg, "bad1")}
				testReadDirFill(s, inode.Root, testReadDirEntry(s, 1000, vfs.TypeReg, "good0"), bad[0], bad[1],
					testReadDirEntry(s, 1001, vfs.TypeReg, "good1"))
			})
			testReadDirSort(bad)
			fs := testOpen(t, b, nil)
			key := fs.inodeKey(1500)
			if reason == "missing" {
				b.lose(key)
			} else {
				b.damage(key)
			}
			names := []string{".", "..", "bad0", "bad1", "good0", "good1"}
			testReadDirWithoutPlus(t, fs, testKey(key), names)

			entries, eof := testReadDirPage(t, fs, fs.Root(), 0, 65536, true)
			testReadDirWantNames(t, "with plus", entries, names)
			if !eof {
				t.Error("the whole listing has no eof (ADR 0069 §3)")
			}
			testReadDirWantBad(t, fs, entries, "bad0", "bad1")
			testReadDirWantLine(t, fs, testReadDirLostLine,
				map[string]string{"inode": fmt.Sprint(bad[0].Number), "reason": reason, "kind": "inode-file", "block": key})
		})
	}
}

// The first entry is judged by its real size. "x" takes 24 + 4 bytes, 8 more without attributes and 116 more with them. So
// the reply has 104 + 36 = 140 bytes, or 104 + 144 = 248 (ADR 0069 §3).
func TestReadDirDamageAndSize(t *testing.T) {
	for _, c := range []struct {
		name    string
		isSound bool
		need    uint32
	}{{"a free record", false, 140}, {"a sound record", true, 248}} {
		t.Run(c.name, func(t *testing.T) {
			b := testMake(t, testChunk)
			testStocked(t, b, func(s *testStock) {
				if c.isSound {
					s.put(300, testRecord(vfs.TypeReg, 0))
				}
				testReadDirFill(s, inode.Root, testReadDirEntry(s, 300, vfs.TypeReg, "x"))
			})
			fs := testOpen(t, b, nil)
			testReadDirRefused(t, fs, testOwner, fs.Root(), 2, c.need-1, true, vfs.ErrTooSmall, "ADR 0069 §3")
			entries, eof := testReadDirPage(t, fs, fs.Root(), 2, c.need, true)
			testReadDirWantNames(t, fmt.Sprintf("max %d", c.need), entries, []string{"x"})
			if !eof || (entries[0].Attr != nil) != c.isSound {
				t.Errorf("max %d gives \"x\" with the Attr %v and eof %v, want an Attr: %v, and eof (ADR 0069 §3)", c.need, entries[0].Attr, eof, c.isSound)
			}
		})
	}
}

// A parent that is lost, free or no directory leaves ".." without attributes and handle, and all else is listed (ADR 0069
// §3, §12 test 17). The directory 600 is in block 2 of the inode file, its parent 900 in block 3, and the files in block 5.
func TestReadDirParent(t *testing.T) {
	cases := []struct {
		name   string
		parent vfs.FileType
		isLost bool
		line   string
		attrs  map[string]string
	}{
		{"lost", vfs.TypeDir, true, testReadDirLostLine, map[string]string{"inode": "900", "reason": "missing", "kind": "inode-file"}},
		{"free", 0, false, testReadDirMatchLine, map[string]string{"directory": "600", "inode": "900", "reason": "free"}},
		{"a file", vfs.TypeReg, false, testReadDirMatchLine, map[string]string{"directory": "600", "inode": "900", "reason": "type"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := testMake(t, testChunk)
			r := testRecord(vfs.TypeDir, 900)
			testStocked(t, b, func(s *testStock) {
				if c.parent != 0 {
					s.put(900, testRecord(c.parent, inode.Root))
				}
				s.put(1300, testRecord(vfs.TypeReg, 0))
				s.put(1301, testRecord(vfs.TypeReg, 0))
				r.Dir = s.names(testReadDirEntry(s, 1300, vfs.TypeReg, "f0"), testReadDirEntry(s, 1301, vfs.TypeReg, "f1"))
				s.put(600, r)
			})
			fs := testOpen(t, b, nil)
			h := inode.EncodeHandle(600, r.Generation)
			if c.isLost {
				key := fs.inodeKey(900)
				b.lose(key)
				c.attrs["block"] = key
			}
			for _, plus := range []bool{false, true} {
				entries, eof := testReadDirPage(t, fs, h, 0, 65536, plus)
				testReadDirWantNames(t, fmt.Sprintf("plus %v", plus), entries, []string{".", "..", "f0", "f1"})
				if got := entries[1].FileID; got != 900 || !eof {
					t.Errorf("with plus %v, \"..\" has the FileID %d, and eof is %v, want 900 and eof (ADR 0069 §3)", plus, got, eof)
				}
				if plus {
					testReadDirWantBad(t, fs, entries, "..")
					testReadDirWantLine(t, fs, c.line, c.attrs)
				} else {
					testReadDirWantLine(t, fs, "", nil)
				}
			}
		})
	}
}

// testReadDirBelow puts the directory 300 into the root directory, and into that these many files and the entries of
// others. File i has the number 1000 + i. It gives the names of all entries. Four names are enough for a leaf.
func testReadDirBelow(s *testStock, files int, others ...dir.Entry) []string {
	s.t.Helper()
	root := s.record(inode.Root)
	root.NLink = 3
	s.put(inode.Root, root)
	testReadDirFill(s, inode.Root, testReadDirEntry(s, 300, vfs.TypeDir, "dir"))
	entries := slices.Clone(others)
	for i := range files {
		n := inode.Number(1000 + i)
		s.put(n, testRecord(vfs.TypeReg, 0))
		entries = append(entries, testReadDirEntry(s, n, vfs.TypeReg, fmt.Sprintf("name-%05d", i)))
	}
	s.put(300, testRecord(vfs.TypeDir, inode.Root))
	testReadDirFill(s, 300, entries...)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name)
	}
	return names
}

// A lost leaf ends the call with ErrIO, and gives one line with the directory. A call answers whole or not at all, so the
// dots do not come either (ADR 0069 §5, ADR 0066 §9).
func TestReadDirLostLeaf(t *testing.T) {
	b := testMake(t, testChunk)
	var names []string
	testStocked(t, b, func(s *testStock) { names = testReadDirBelow(s, 40) })
	fs := testOpen(t, b, nil)
	h := fs.handle(300)
	key := fs.leafKey(300, names[0])
	repair := b.lose(key)
	for _, plus := range []bool{false, true} {
		for _, cookie := range []uint64{0, 2} {
			testReadDirRefused(t, fs, testOwner, h, cookie, 65536, plus, vfs.ErrIO, "ADR 0069 §5")
			testReadDirWantLine(t, fs, testReadDirLostLine, map[string]string{"inode": "300", "reason": "missing", "kind": "dirent", "block": key})
		}
	}
	repair()
	entries, _ := testReadDirPage(t, fs, h, 2, 65536, true)
	testReadDirWantNames(t, "after the repair", entries, names)
}

// testReadDirMoved is a filesystem whose directory 300 has 40 names. "x" among them names the file 5000 of testOwner. The
// file 6000 of testOther has no name yet. It gives the names too.
func testReadDirMoved(t testing.TB) (*testBucket, []string) {
	t.Helper()
	b := testMake(t, testChunk)
	var names []string
	testStocked(t, b, func(s *testStock) {
		r := testRecord(vfs.TypeReg, 0)
		r.Mode = 0o640
		s.put(5000, r)
		r = testRecord(vfs.TypeReg, 0)
		r.Mode, r.UID, r.GID = 0o600, testOther.UID, testOther.GID
		s.put(6000, r)
		names = testReadDirBelow(s, 39, testReadDirEntry(s, 5000, vfs.TypeReg, "x"))
	})
	return b, names
}

// The whole answer comes from the last turn (ADR 0069 §2). While the first turn waits for the leaf, "x" gets another
// object, the old one is freed, and a point stores that. So the leaf that then comes is one of the old stored root, and a
// call that kept it would list the freed object.
func TestReadDirTurnsOfOneMoment(t *testing.T) {
	b, names := testReadDirMoved(t)
	fs := testOpen(t, b, nil)
	// This change makes the set hold the leaf, so the next step does not wait for the hanging Get.
	fs.step(func(s *change.Step) error { return s.Link(300, "held", 1000, vfs.TypeReg) })

	h := fs.handle(300)
	leaf := testKey(fs.leafKey(300, "x"))
	before := b.gets(leaf)
	release := b.hang(leaf)
	done := make(chan testReadDirReply, 1)
	go func() { done <- testReadDirRun(fs, h, 0, testMiB, true) }()
	testUntil(t, "the first turn asks for the leaf", func() bool { return b.gets(leaf) > before })
	fs.step(func(s *change.Step) error {
		if err := s.Unlink(300, "x"); err != nil {
			return err
		}
		if err := s.Free(5000, 300); err != nil {
			return err
		}
		return s.Link(300, "x", 6000, vfs.TypeReg)
	})
	fs.flush()
	release()

	r := testGet(t, "ReadDir returns when the leaf has come", done)
	if r.err != nil {
		t.Fatalf("ReadDir = %v, want nil (ADR 0069 §2)", r.err)
	}
	if err := testReadDirJudge(r, 0, testMiB, true); err != nil {
		t.Fatal(err)
	}
	testReadDirWantLine(t, fs, "", nil)
	testReadDirWantNames(t, "beside a change", r.entries, slices.Concat([]string{".", "..", "held"}, names))
	x := testReadDirFind(t, r.entries, "x")
	if x.FileID != 6000 || x.Attr == nil || x.Attr.UID != testOther.UID {
		t.Fatalf("\"x\" has the FileID %d and the Attr %+v, want 6000 and the owner %d (ADR 0069 §2)", x.FileID, x.Attr, testOther.UID)
	}
	testReadDirWantBad(t, fs, r.entries)
}

// The same between any two moments of a call. In one step "x" moves to the other file, and that one gets the mode 0o640
// and the old one 0o600. So at each moment the file that "x" names has 0o640, and an answer that mixes two moments can show
// 0o600 (ADR 0069 §2).
func TestReadDirBesideMoves(t *testing.T) {
	b, _ := testReadDirMoved(t)
	fs := testOpen(t, b, nil)
	h := fs.handle(300)
	handles := map[uint64]vfs.Handle{5000: fs.handle(5000), 6000: fs.handle(6000)}
	owners := map[uint64]uint32{5000: testOwner.UID, 6000: testOther.UID}

	list := func() error {
		for i := range 200 {
			r := testReadDirRun(fs, h, 0, testMiB, true)
			if r.err != nil {
				return fmt.Errorf("listing %d = %w, want nil (ADR 0069 §2)", i, r.err)
			}
			if err := testReadDirJudge(r, 0, testMiB, true); err != nil {
				return fmt.Errorf("listing %d: %w", i, err)
			}
			count := 0
			for _, e := range r.entries {
				if e.Name != "x" {
					continue
				}
				count++
				if e.Attr == nil || handles[e.FileID] == nil || !bytes.Equal(e.Handle, handles[e.FileID]) || e.Attr.FileID != e.FileID ||
					e.Attr.UID != owners[e.FileID] || e.Attr.Mode != 0o640 {
					return fmt.Errorf("listing %d has \"x\" with the FileID %d, the Handle %x and the Attr %+v, want 5000 or 6000 with its own handle "+
						"and owner, and the mode 0o640 (ADR 0069 §2)", i, e.FileID, e.Handle, e.Attr)
				}
			}
			if count != 1 || len(r.entries) != 42 || !r.eof {
				return fmt.Errorf("listing %d has \"x\" %d times among %d entries and eof %v, want once among 42 and eof (ADR 0069 §2)", i, count,
					len(r.entries), r.eof)
			}
		}
		return nil
	}
	done := make(chan error, 1)
	go func() { done <- list() }()

	var err error
	isDone := false
	from, to := inode.Number(5000), inode.Number(6000)
	// The limit bounds the memory of the bucket, which keeps every block.
	for round := 0; round < 400 && !isDone; round++ {
		fs.step(func(s *change.Step) error {
			for _, c := range []struct {
				n    inode.Number
				mode uint32
			}{{from, 0o600}, {to, 0o640}} {
				at, ok, err := s.Object(c.n)
				if err != nil {
					return err
				}
				if !ok {
					return fmt.Errorf("the test changes %d, which is not there", c.n)
				}
				at.Record.Mode = c.mode
				if err := s.SetRecord(c.n, at.Record); err != nil {
					return err
				}
			}
			return s.Link(300, "x", to, vfs.TypeReg)
		})
		from, to = to, from
		fs.flush()
		select {
		case err = <-done:
			isDone = true
		default:
		}
	}
	if !isDone {
		err = testGet(t, "200 listings end beside the moves", done)
	}
	if err != nil {
		t.Fatal(err)
	}
	testReadDirWantLine(t, fs, "", nil)
}

// The turns of one call share the page, if the stored root stays the same. So a listing with plus fetches a leaf once,
// also without a cache (ADR 0069 §2).
func TestReadDirOneFetchOfLeaf(t *testing.T) {
	b, names := testReadDirMoved(t)
	fs := testOpen(t, b, nil)
	h := fs.handle(300)
	leaf := testKey(fs.leafKey(300, "x"))
	before := b.gets(leaf)
	entries, _ := testReadDirPage(t, fs, h, 0, testMiB, true)
	if got := b.gets(leaf) - before; got != 1 {
		t.Errorf("a listing with plus fetched its leaf %d times, want once (ADR 0069 §2)", got)
	}
	testReadDirWantNames(t, "with plus", entries, slices.Concat([]string{".", ".."}, names))
	testReadDirWantBad(t, fs, entries)
}

// A call whose ctx has ended gives ErrJukebox, also if everything is cached, and logs nothing (ADR 0069 §2, §5).
func TestReadDirEndedCall(t *testing.T) {
	b, _ := testReadDirMoved(t)
	fs := testOpen(t, b, func(o *Options) { o.CacheBytes = 8 * testMiB })
	h := fs.handle(300)
	testReadDirPage(t, fs, h, 0, testMiB, true)
	before := b.gets(testAny)
	testReadDirPage(t, fs, h, 0, testMiB, true)
	if got := b.gets(testAny) - before; got != 0 {
		t.Fatalf("a second listing made %d Gets, and the test needs one that is cached whole", got)
	}
	fs.log.take()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, plus := range []bool{false, true} {
		r := testReadDirLimit(t, "ReadDir with an ended ctx returns", func() testReadDirReply {
			entries, eof, verf, err := fs.ReadDir(ctx, testOwner, h, 0, [8]byte{}, testMiB, plus)
			return testReadDirReply{entries, eof, verf, err}
		})
		if r.err != vfs.ErrJukebox || len(r.entries) != 0 {
			t.Errorf("ReadDir with an ended ctx and plus %v = %d entries, %v, want none, %v (ADR 0069 §5)", plus, len(r.entries), r.err,
				vfs.ErrJukebox)
		}
	}
	if lines := fs.log.take(); len(lines) != 0 {
		t.Errorf("the log has %+v, want no line for a call that has ended (ADR 0069 §5)", lines)
	}
}

// If the store is away, the whole call gives ErrJukebox, and nothing counts as lost (ADR 0069 §3, §5).
func TestReadDirAway(t *testing.T) {
	// The files are 1000, 1300 and 1600, in the blocks 3, 5 and 6 of the inode file.
	names := []string{"f0", "f1", "f2"}
	b, _ := testReadDirMake(t, names, 1000, 300)
	fs := testOpen(t, b, nil)
	b.fail(testKey(fs.inodeKey(1300)), errors.New("503 for one block"))
	testReadDirRefused(t, fs, testOwner, fs.Root(), 0, 65536, true, vfs.ErrJukebox, "ADR 0069 §3")
	testReadDirWantLine(t, fs, "", nil)
	b.fail(nil, nil)
	entries, eof := testReadDirPage(t, fs, fs.Root(), 0, 65536, true)
	testReadDirWantNames(t, "when the store is back", entries, append([]string{".", ".."}, names...))
	if !eof {
		t.Error("the whole listing has no eof (ADR 0069 §3)")
	}
	testReadDirWantBad(t, fs, entries)
}

// testReadDirSubs is a filesystem with two directories in the root directory. 300 has the files 600 and 900, so with plus
// it needs three blocks of the inode file and that of the root directory. 301 is empty and has the mode 0o711.
func testReadDirSubs(t testing.TB) *testBucket {
	t.Helper()
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		root := s.record(inode.Root)
		root.NLink = 4
		s.put(inode.Root, root)
		s.put(300, testRecord(vfs.TypeDir, inode.Root))
		closed := testRecord(vfs.TypeDir, inode.Root)
		closed.Mode = 0o711
		s.put(301, closed)
		s.put(600, testRecord(vfs.TypeReg, 0))
		s.put(900, testRecord(vfs.TypeReg, 0))
		testReadDirFill(s, inode.Root, testReadDirEntry(s, 300, vfs.TypeDir, "open"), testReadDirEntry(s, 301, vfs.TypeDir, "closed"))
		testReadDirFill(s, 300, testReadDirEntry(s, 600, vfs.TypeReg, "f0"), testReadDirEntry(s, 900, vfs.TypeReg, "f1"))
	})
	return b
}

// The handle and the permission are judged as for each read (ADR 0069 §2, §3).
func TestReadDirRefusals(t *testing.T) {
	fs := testOpen(t, testReadDirSubs(t), nil)
	cases := []struct {
		name   string
		caller vfs.Caller
		h      vfs.Handle
		want   vfs.Status
	}{
		{"a malformed handle", testOwner, vfs.Handle{1, 2, 3}, vfs.ErrBadHandle},
		{"another generation", testOwner, inode.EncodeHandle(300, fs.record(300).Generation+1), vfs.ErrStale},
		{"a file", testOwner, fs.handle(600), vfs.ErrNotDir},
		{"no permission", testOther, fs.handle(301), vfs.ErrAcces},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, plus := range []bool{false, true} {
				testReadDirRefused(t, fs, c.caller, c.h, 0, 65536, plus, c.want, "ADR 0069 §2")
			}
		})
	}
}

// A listing takes one permit, however many blocks it fetches. It is not a bulk one, and the call gives it back, also after
// a refusal (ADR 0069 §4).
func TestReadDirPermits(t *testing.T) {
	fs := testOpen(t, testReadDirSubs(t), nil)
	check := func(what string) {
		t.Helper()
		if asked, returned := fs.permits.seen(); !slices.Equal(asked, []bool{false}) || returned != 1 {
			t.Errorf("%s: TakePermit was called with bulk %v, and ReturnPermit %d times, want [false] and 1 (ADR 0069 §4)", what, asked, returned)
		}
	}
	h, closed := fs.handle(300), fs.handle(301)
	fs.permits.forget()
	testReadDirPage(t, fs, h, 0, 65536, true)
	check("a listing with plus")
	fs.permits.forget()
	testReadDirRefused(t, fs, testOther, closed, 0, 65536, true, vfs.ErrAcces, "ADR 0069 §3")
	check("a refusal by the policy")
}

// A name that is there from the start of a listing to its end comes exactly once, whatever happens to other names (ADR 0066
// §5, ADR 0069 §2).
func TestReadDirBesideRenames(t *testing.T) {
	const stay, move = 30, 10
	var names []string
	for i := range stay {
		names = append(names, fmt.Sprintf("stay-%02d", i))
	}
	var moving []string
	for i := range move {
		moving = append(moving, fmt.Sprintf("move-%d-start", i))
	}
	b, _ := testReadDirMake(t, slices.Concat(names, moving), 300, 1)
	fs := testOpen(t, b, nil)
	root := fs.Root()

	list := func() error {
		for i := range 50 {
			// Nine names of 7 bytes fit in 400 bytes, and with plus four in 700.
			plus, most := i%2 == 1, uint32(400)
			if plus {
				most = 700
			}
			pages, err := testReadDirWalk(fs, root, 0, most, plus)
			if err != nil {
				return fmt.Errorf("listing %d: %w", i, err)
			}
			seen := make(map[string]int)
			for _, e := range slices.Concat(pages...) {
				seen[e.Name]++
				if plus && e.Attr == nil {
					return fmt.Errorf("listing %d has %q without an Attr, want one, since its object is sound (ADR 0069 §3)", i, e.Name)
				}
			}
			for _, name := range names {
				if seen[name] != 1 {
					return fmt.Errorf("listing %d with plus %v has %q %d times, want once (ADR 0066 §5)", i, plus, name, seen[name])
				}
			}
		}
		return nil
	}
	done := make(chan error, 1)
	go func() { done <- list() }()

	for round := range 200 {
		next := make([]string, move)
		for i := range next {
			next[i] = fmt.Sprintf("move-%d-%03d", i, round)
		}
		fs.step(func(s *change.Step) error {
			for i, name := range moving {
				if err := s.Unlink(inode.Root, name); err != nil {
					return err
				}
				if err := s.Link(inode.Root, next[i], inode.Number(300+stay+i), vfs.TypeReg); err != nil {
					return err
				}
			}
			return nil
		})
		moving = next
		// A new stored root between two turns, or between two calls.
		if round%50 == 49 {
			fs.flush()
		}
	}
	if err := testGet(t, "50 listings end beside the renames", done); err != nil {
		t.Fatal(err)
	}
	entries := slices.Concat(testReadDirPages(t, fs, root, 0, 700, true)...)
	testReadDirWantNames(t, "after the renames", entries, slices.Concat([]string{".", ".."}, names, moving))
}
