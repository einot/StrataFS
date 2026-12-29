// Package vfs defines the filesystem contract the NFS server talks to.
//
// It is deliberately narrow and NFS-shaped: every method maps to one or two
// NFSv3 procedures, handles are opaque, and errors are NFS status codes. That
// keeps the protocol layer free of storage concerns and lets a backend be
// swapped without touching the wire code.
package vfs

import (
	"context"
	"fmt"
	"time"
)

// Status is an NFSv3 error code (RFC 1813 nfsstat3).
type Status uint32

const (
	OK             Status = 0
	ErrPerm        Status = 1
	ErrNoEnt       Status = 2
	ErrIO          Status = 5
	ErrNXIO        Status = 6
	ErrAcces       Status = 13
	ErrExist       Status = 17
	ErrXDev        Status = 18
	ErrNoDev       Status = 19
	ErrNotDir      Status = 20
	ErrIsDir       Status = 21
	ErrInval       Status = 22
	ErrFBig        Status = 27
	ErrNoSpc       Status = 28
	ErrROFS        Status = 30
	ErrMLink       Status = 31
	ErrNameTooLong Status = 63
	ErrNotEmpty    Status = 66
	ErrDQuot       Status = 69
	ErrStale       Status = 70
	ErrRemote      Status = 71
	ErrBadHandle   Status = 10001
	ErrNotSync     Status = 10002
	ErrBadCookie   Status = 10003
	ErrNotSupp     Status = 10004
	ErrTooSmall    Status = 10005
	ErrServerFault Status = 10006
	ErrBadType     Status = 10007
	ErrJukebox     Status = 10008
)

func (s Status) Error() string { return fmt.Sprintf("nfs status %d", uint32(s)) }

// FileType is the NFSv3 ftype3 enumeration.
type FileType uint32

const (
	TypeReg  FileType = 1
	TypeDir  FileType = 2
	TypeBlk  FileType = 3
	TypeChr  FileType = 4
	TypeLnk  FileType = 5
	TypeSock FileType = 6
	TypeFifo FileType = 7
)

// Attr is a file's metadata, mirroring NFSv3 fattr3.
//
// NFSv4 additionally requires a change attribute — a value that differs
// whenever the object's data or metadata changes — and this struct
// deliberately does not carry one yet. It could not be an optional interface:
// it has to be read in the same snapshot as the fields below, or a client can
// pair a change value from before a mutation with a size from after it, which
// is exactly the tearing the attribute exists to prevent. And a field here that
// no backend populates would report zero for every object, indistinguishable
// from a real value, where a missing optional interface is unambiguous. So it
// arrives in the same change that teaches a backend to populate it. The
// on-disk field is already reserved: see docs/DESIGN.md section 4, and
// docs/nfsv4-assessment.md section 4 for why it was reserved early.
type Attr struct {
	Type   FileType
	Mode   uint32 // permission bits only, no type bits
	NLink  uint32
	UID    uint32
	GID    uint32
	Size   uint64
	Used   uint64 // bytes actually consumed by storage
	RDev   [2]uint32
	FSID   uint64
	FileID uint64
	ATime  time.Time
	MTime  time.Time
	CTime  time.Time
}

// TimeHow says what a SetAttr does with one of an object's times. It is RFC
// 1813's time_how (§2.5), whose three values it shares; any other value is
// out of range.
type TimeHow uint32

const (
	// DontChange leaves the time as it is. It is SetTime's zero value.
	DontChange TimeHow = 0

	// SetToServerTime sets the time to the server's clock, as read in the
	// step that applies the call.
	SetToServerTime TimeHow = 1

	// SetToClientTime sets the time to SetTime.Time, a value the caller
	// chose.
	SetToClientTime TimeHow = 2
)

// SetTime is one time a SetAttr may set: RFC 1813's set_atime or set_mtime
// (§2.5). Its zero value sets nothing. Time is the value to set; it is read
// only when How is SetToClientTime, and ignored otherwise.
type SetTime struct {
	How  TimeHow
	Time time.Time
}

// SetAttr carries an NFSv3 sattr3, every field of which is optional, and
// SETATTR's guard, which a sattr3 does not carry. ATime and MTime are the
// object's access and modification times, each set as its How says.
type SetAttr struct {
	Mode  *uint32
	UID   *uint32
	GID   *uint32
	Size  *uint64
	ATime SetTime
	MTime SetTime

	// Guard is SETATTR's sattrguard3 (RFC 1813 §3.3.2): when it is set,
	// FS.SetAttr applies the call only if the object's ctime is *Guard. Nil
	// means no guard. Only FS.SetAttr takes one; Create, Mkdir and Symlink
	// refuse it.
	Guard *time.Time
}

// DirEntry is one entry returned by ReadDir.
type DirEntry struct {
	FileID uint64
	Name   string
	// Cookie identifies this entry's position for a follow-up ReadDir, and is
	// opaque to the client. If the verifier returned beside it is not zero, it
	// is valid only while that verifier still matches. If the verifier is
	// zero, it is valid for good, as ReadDir says.
	//
	// Values 0, 1 and 2 are reserved and must never be issued for a real
	// entry. 0 means "start of directory" in both protocol versions, and
	// NFSv4's READDIR reserves 1 and 2 as well (RFC 8881 — recalled, not
	// verified against the section text). A backend that synthesises "." and
	// ".." gives them cookies 1 and 2 and returns them first, because NFSv4
	// does not list them and a caller serving it drops them. Satisfying this
	// by accident is not the same as satisfying it, which is why it is written
	// here.
	Cookie uint64
	// Handle and Attr are filled for READDIRPLUS; Handle is nil when the
	// backend cannot cheaply produce one, which clients tolerate. Both can be
	// nil for an object that the backend cannot read.
	Handle Handle
	Attr   *Attr
}

// Handle is an opaque NFS file handle. NFSv3 caps these at 64 bytes.
//
// A handle names one object of its filesystem for good: no call given it ever
// reaches another object, not even one that has taken over the first one's
// FileID. That holds once the object is gone, after a restart, and after a
// crash that undid the call that made the object, whatever is made afterwards.
// A call given the handle of an object that a crash undid fails as one given
// the handle of an object that is gone, as FS.Remove describes. RFC 1813 §2.5
// requires it: "If two file handles from the same server are equal, they must
// refer to the same file". So a backend that gives an object's number out again
// must tell the two objects apart by something that a crash does not take back.
// A random value of at least 64 bits is enough. The chance that a handle ever
// reaches another object is then k / 2^64, for k later objects that get the same
// number.
//
// A handle goes on naming its object for as long as the object exists. Once the
// object's creation is durable, that holds after a restart and after a crash
// too: no call fails because it is given the old handle. It holds as well
// for an object whose removal a crash undid. An object has one handle, so every
// call that returns it returns the same bytes, before a restart and after it. The
// root directory exists for as long as its filesystem does, so FS.Root always
// returns the same handle. A handle must therefore hold nothing that a restart
// changes. This rule is the contract's own. RFC 1813 §2.5 lets a server revoke a
// handle at any time, but a client would then get NFS3ERR_STALE for an object
// that is still there.
type Handle []byte

// Stat is the filesystem-wide information behind FSSTAT.
type Stat struct {
	TotalBytes uint64
	FreeBytes  uint64
	AvailBytes uint64
	TotalFiles uint64
	FreeFiles  uint64
}

// Stability is the NFSv3 stable_how a client requests for a WRITE.
type Stability uint32

const (
	Unstable Stability = 0
	DataSync Stability = 1
	FileSync Stability = 2
)

// Caller is the identity an FS judges a request by. The NFS server makes it
// from the call's AUTH_SYS credential, which is the client's claim and not
// proof of who is calling. Uid 0 is root to an FS. Unless strata runs with
// --allow-root, the server first replaces every uid and gid of 0 in the claim
// with 65534, so no call it passes on comes from root (ADR 0043).
type Caller struct {
	UID, GID uint32
	GIDs     []uint32
}

// Access permission bits (NFSv3 ACCESS3).
const (
	AccessRead    uint32 = 0x0001
	AccessLookup  uint32 = 0x0002
	AccessModify  uint32 = 0x0004
	AccessExtend  uint32 = 0x0008
	AccessDelete  uint32 = 0x0010
	AccessExecute uint32 = 0x0020
)

// MaxSymlinkTarget is the most bytes that the target of a symbolic link may
// have. It is Linux's NFS3_MAXPATHLEN, so it refuses no target that a Linux
// client sends (ADR 0052 §1).
const MaxSymlinkTarget = 4096

// FS is a mountable filesystem. Implementations must be safe for concurrent use.
//
// A name that a call adds to a directory, and the target of a symbolic link,
// must be valid UTF-8, as utf8.ValidString judges it. Create, CreateExclusive,
// Mkdir, Symlink and Rename's toName otherwise fail with ErrInval and change
// nothing, and so does Symlink for its target. Such a name is one that is not
// valid, where the methods below speak of one, so the caller's permission is
// not looked at first; one that is also too long fails with ErrNameTooLong. A
// mount that takes no changes refuses the call before it looks at a name, but
// Symlink refuses its target before everything else. No valid UTF-8 is refused
// for this reason, U+FFFD included.
//
// A name that one of those calls returned nil for is, byte for byte, the name
// that Lookup finds and ReadDir lists, and a target is the one that ReadLink
// returns. Once the change is durable, that holds after a restart too. A method
// added later that adds a name or stores a target keeps both rules (ADR 0047).
//
// A target of more than MaxSymlinkTarget bytes is refused too: Symlink fails
// with ErrNameTooLong and changes nothing. Symlink checks its target in this
// order, before everything else: an empty target fails with ErrInval, then one
// that is too long with ErrNameTooLong, then one that is not valid UTF-8 with
// ErrInval. So a target that is too long and not valid UTF-8 fails with
// ErrNameTooLong, as such a name does. A link whose target is already longer,
// left by a build that allowed it, is still read whole by ReadLink, and
// renamed and removed. A method added later that stores a target keeps this
// limit too (ADR 0052).
//
// Lookup, Remove, Rmdir and Rename's fromName add no name, and do not refuse
// one for not being valid UTF-8. No directory holds such a name, so unless the
// call is refused for another reason first it fails with ErrNoEnt.
//
// A backend may keep the name .snapshot in the root directory for itself.
// Create, CreateExclusive, Mkdir, Symlink and Rename's toName then fail there
// with ErrInval for that name, and change nothing (ADR 0066 §7).
//
// A client judges by an object's times whether what it has cached is stale, so
// which call moves which time is part of the contract. To move a time is to set
// it to the server's clock, as read in the step that makes the call's change.
// These calls move times, each when it returns nil:
//
//   - Create, CreateExclusive, Mkdir and Symlink, when they make an object, set
//     its three times, as Create says, and move the mtime and ctime of its
//     directory.
//   - Remove and Rmdir move the mtime and ctime of the directory. Rename moves
//     those of both its directories, and the ctime of the object it moves, but
//     not that object's mtime.
//   - Write, of at least one byte, moves the mtime and ctime of the file.
//   - SetAttr, if it sets at least one attribute, moves the ctime of the object,
//     and if it sets a size, the mtime too, unless sa.MTime sets that. It does so
//     even if each value it sets is the one the object had.
//   - Create, if it gives a size to a file that exists, moves the mtime and ctime
//     of that file, even if it had that size, and no time of its directory. ADR
//     0077 §7 says which backend does so until the cutover of ADR 0069 §15, and
//     which gives a new file with a size three equal times.
//
// No other time changes, except that SetAttr sets those that sa.ATime and
// sa.MTime ask for, and that a Write of at least one byte may move the file's
// atime too. So GetAttr, Lookup, Access, Read, ReadDir, ReadLink, FSStat and
// Commit change no time, and reading an object leaves its atime as it was. That
// rule is this contract's own. ADR 0014, Assumption 52, infers it for Read and
// lets a later ADR change it; docs/DESIGN.md section 15 gives the reason.
//
// Nor does a call change a time that returns nil and has nothing to change: a
// Write of no bytes, a SetAttr that sets no attribute, a Create without a size
// or a CreateExclusive that answers with a file that exists, and a Rename of a
// name onto itself. A call that fails changes no time either, unless it fails
// because its change could not be made durable. Any call that changes something
// can fail so. What it then leaves changed, Commit says.
//
// A call that changes nothing may fail with ErrJukebox while the backend cannot
// reach what it stores. The client then sends the same call again (ADR 0069, O9).
//
// The server's clock is a wall clock. Whether a change must move ctime to a
// value that it never had before is open (ADR 0030, "What this does not
// decide"), and this contract does not answer it. So a caller must allow for
// two changes that get the same time, and for a change made after the clock was
// set back that gets an earlier time than the one before it. A time that
// differs from one seen before shows that something changed, but one that is
// the same does not show that nothing did (RFC 1813 §2.5, of wcc_attr;
// docs/DESIGN.md section 4).
//
// Spec: docs/adr/0047-a-name-that-is-not-valid-utf-8-is-refused.md §1, §3, §4
// Spec: docs/adr/0052-a-symbolic-links-target-is-at-most-4096-bytes.md §1, §2, §4
type FS interface {
	Root() Handle

	// MaxFileSize is the largest size, in bytes, that a regular file may
	// reach, which the NFS server advertises as FSINFO's maxfilesize (RFC
	// 1813 §3.3.19). It is fixed for the life of the FS value.
	//
	// No method writes a byte at an offset at or past MaxFileSize, or sets a
	// size above it; SetAttr, Create and Write say what each does instead,
	// and a method added later that can extend a file must say the same. A
	// file already larger, left by a build that allowed more, can still be
	// read whole, written below the limit, shrunk to it, renamed and removed.
	MaxFileSize() uint64

	GetAttr(ctx context.Context, h Handle) (Attr, error)

	// SetAttr changes the attributes sa sets. If sa.Size is above
	// MaxFileSize it fails with ErrFBig, whatever the file's current size,
	// and applies none of sa, unless a mount that takes no changes or a time
	// whose How is out of range refuses the call first, as said below.
	// SetAttr applies every attribute sa sets or none of them: a call that
	// returns an error has changed nothing, unless it could not make the change
	// durable, and one that returns nil has applied all of sa. Whether c may
	// make each change is judged against the object as it stands in the step
	// that applies sa.
	//
	// Of the mode that sa.Mode sets, only the bits in 0o7777 are kept, and a call
	// is not refused for the others.
	//
	// A SetAttr that sets a size is for a regular file. Given a directory it
	// fails with ErrIsDir, and given any other object, a symbolic link
	// included, with ErrInval, unless it refuses the call for another reason
	// first.
	//
	// A SetAttr sets a time whose How is SetToClientTime to its Time, and one
	// whose How is SetToServerTime to the ctime the same call gives the
	// object, which is the server's clock as read in the step that applies
	// sa. If sa.ATime.How or sa.MTime.How is out of range it fails with
	// ErrInval and applies none of sa; only a mount that takes no changes
	// refuses the call first.
	//
	// The object's owner and root may set either time to any value. Any other
	// caller may set the times only by setting both of them to the server's
	// time, and only where the object's mode gives it write permission and
	// the object is a regular file or a directory. Unless SetAttr refuses the
	// call for another reason first, a call by such a caller fails with
	// ErrPerm if it sets either time with SetToClientTime, or sets one time
	// and leaves the other as it is, whatever the mode; and with ErrAcces if
	// it sets both to the server's time where it may not.
	//
	// A SetAttr with sa.Guard set applies sa only if the object's ctime is
	// *sa.Guard, as time.Time.Equal compares them. It reads the CTime that
	// GetAttr would report in the same step that applies sa, so no change to
	// the object can come between the comparison and the change. If the two
	// differ it fails with ErrNotSync. That error comes after every other
	// refusal: a call that the mount, a size above MaxFileSize, the handle,
	// the object's type or the caller's permission refuses fails with that
	// refusal's error, whatever sa.Guard holds. A SetAttr that cannot read
	// the object's ctime fails and applies nothing; it never applies sa
	// unguarded. A guard that matches, on a call that sets nothing else,
	// changes nothing.
	//
	// A SetAttr that has set at least one attribute also clears any verifier
	// CreateExclusive stored with the object. One that sets nothing, a guard
	// alone included, clears nothing.
	SetAttr(ctx context.Context, c Caller, h Handle, sa SetAttr) (Attr, error)
	Lookup(ctx context.Context, c Caller, dir Handle, name string) (Handle, Attr, error)

	// Access returns the bits of want that it grants c on the object, judged
	// at one moment during the call. A bit it withholds is not an error. It
	// grants each bit of want that this list grants, and no other:
	//
	//   - On a directory, AccessRead if c has read permission, AccessLookup if c
	//     has search permission, and AccessModify, AccessExtend and AccessDelete
	//     if c has both write and search permission and the mount takes changes.
	//     AccessExecute is never granted.
	//   - On any other object, a symbolic link included, AccessRead if c has read
	//     permission, AccessModify and AccessExtend if c has write permission and
	//     the mount takes changes, and AccessExecute if c has execute permission.
	//     AccessLookup and AccessDelete are never granted.
	//
	// The permissions are those that the object's mode gives c: the owner's bits
	// if c owns the object, else the group's if c is in its group, else the
	// others'. Root has every permission on a directory, whatever its mode. On
	// any other object root has read and write permission, whatever the mode, and
	// execute permission only if at least one of the mode's three execute bits is
	// set. The answer is advice and promises nothing about a later call, which
	// may be refused for the sticky bit or the object's type, or allowed because
	// c owns the file or may execute it (ADR 0014 §5; ADR 0027 §1, §3, §5; ADR
	// 0029 §3; RFC 1813 §3.3.4, §4.4).
	Access(ctx context.Context, c Caller, h Handle, want uint32) (uint32, error)

	// Read reads a regular file. Given a directory it fails with ErrIsDir,
	// and given any other object, a symbolic link included, with ErrInval,
	// unless it refuses the call for another reason first. ReadLink returns a
	// symbolic link's target.
	Read(ctx context.Context, c Caller, h Handle, off uint64, count uint32) (data []byte, eof bool, err error)

	// Write writes a regular file. A Write of at least one byte given a
	// directory fails with ErrIsDir, and given any other object, a symbolic
	// link included, with ErrInval, unless it refuses the call for another
	// reason first, and changes nothing.
	//
	// Write judges whether c may write the file against the file as it stands
	// in the step that applies the write, not only as it stood when the call
	// began. A Write that waits, for buffer space or for the file's stored
	// contents, and meanwhile loses permission to write the file, by a change
	// to its mode, owner or group, fails as a call made after that change
	// would, with ErrAcces where its mode excludes c, and writes no byte and
	// changes neither the file's size nor its times. A Write that c may not
	// make when it begins fails without waiting.
	//
	// Write may delay its return as backpressure when the implementation is
	// holding more unwritten data than it is willing to buffer. NFSv3 permits
	// this: an UNSTABLE write need not reach stable storage before the server
	// replies, and nothing bounds how long the server may take to answer, so
	// holding the reply is a legitimate way to slow a client down. A caller
	// must therefore not impose its own per-call deadline on Write, and an
	// implementation that delays must return promptly once ctx is done.
	//
	// Write never writes a byte at an offset at or past MaxFileSize. A write
	// of at least one byte that starts there fails with ErrFBig and changes
	// nothing. One that starts below MaxFileSize and would run past it
	// writes only the bytes below MaxFileSize and returns how many that was:
	// a short write, which RFC 1813 §3.3.7 permits, after which a client
	// sends the rest in another WRITE and is refused. An empty write is not
	// refused for its offset.
	//
	// A Write that has written at least one byte also clears any verifier
	// CreateExclusive stored with the file.
	Write(ctx context.Context, c Caller, h Handle, off uint64, data []byte, how Stability) (uint32, Stability, error)

	// Commit makes changes durable. A SetAttr, Create, CreateExclusive, Mkdir,
	// Symlink, Remove, Rmdir or Rename that returns nil has made its change
	// durable, unless the backend was told not to wait for them. Then a crash can
	// undo a change whose call returned nil, and no later call reports that. A
	// Write that reports Unstable may return before its bytes are durable, but a
	// client learns of their loss from the write verifier in a later WRITE or
	// COMMIT reply (RFC 1813 §3.3.7), and sends them again.
	//
	// A Commit that returns nil has made durable every change, to any object,
	// whose call returned nil before the Commit began, whatever h, off and
	// count name. So has a Write of at least one byte asked for with DataSync
	// or FileSync that returns nil, its own bytes included. One of either that
	// fails promises nothing about those changes, which stay in effect and may
	// still become durable later.
	//
	// A call that changed something and could not make it durable in time fails
	// with ErrIO. A Write can fail with ErrJukebox instead. The change stays in
	// effect, its times and a verifier that it cleared included, and may still
	// become durable later. ErrJukebox says that the client should send the same
	// call again, and that this is safe: the call changed nothing, or it is a
	// Commit or a Write.
	Commit(ctx context.Context, h Handle, off uint64, count uint32) error

	// Create serves RFC 1813's UNCHECKED creation, with excl false, and
	// GUARDED creation, with excl true, and stores no verifier;
	// CreateExclusive serves EXCLUSIVE.
	//
	// Create fails with ErrFBig, before it creates or changes anything and
	// whether or not name exists, if sa.Size is set and above MaxFileSize. A
	// size that it accepts belongs to the call: a file that Create makes has it
	// from the step that makes the file, with excl true or false, and its bytes
	// are zeros. ADR 0077 §7 says which backend does what this comment says of a
	// size and of a name that exists, until the cutover of ADR 0069 §15.
	//
	// If name names an object, whatever its type, Create with excl true, Mkdir
	// and Symlink fail with ErrExist, unless they refuse the call for another
	// reason first (RFC 1813 §3.3.8, of GUARDED).
	//
	// If name names a regular file, Create with excl false opens that file. It
	// returns the file's handle, and its attributes as GetAttr would report them
	// after the call. If sa.Size is set, it gives the file that size as a SetAttr
	// that sets only this size would. It applies nothing else of sa, and without
	// a size it changes nothing. A client sends such a call for an open that may
	// create the file, and does not ask for a permission then. So Create judges c
	// as an open would, by the mode of the file as it stands in the step that
	// answers, and fails with ErrAcces and changes nothing if c may not have the
	// file (ADR 0077 §2):
	//
	//   - If sa.Size is not set, c needs read or write permission, or must own the
	//     file.
	//   - If sa.Size is set, c needs write permission. The owner needs none for the
	//     size that the file has, since the call can be the one that made the file,
	//     sent again. For another size the owner needs it too, unlike in SetAttr.
	//
	// Root has both permissions. If name names an object that is not a regular
	// file, a symbolic link included, Create with excl false fails with ErrExist
	// and changes nothing, whatever sa holds (ADR 0077 §5).
	//
	// Create, Mkdir and Symlink fail with ErrInval if sa.Guard is set, which
	// only SetAttr takes, and create and change nothing. Of the other
	// refusals, only a mount that takes no changes, a name that is not valid,
	// Create's size above MaxFileSize, and a Symlink target that is empty,
	// longer than MaxSymlinkTarget or not valid UTF-8 come first. Of these,
	// that target is refused first, then any call on a mount that takes no
	// changes, then the name.
	//
	// Create, Mkdir and Symlink each leave unapplied an owner or group that
	// sa sets and c may not give to the object they make, and do not fail for
	// it. The object a call makes has the owner sa sets if c may give it that
	// owner, and otherwise c.UID; it has the group sa sets if c may give it
	// that group, and otherwise c.GID. A call that would make an object fails
	// if c may not add name to dir. SetAttr differs: given an owner or group
	// that c may not set, it fails and applies none of sa.
	//
	// To make an object in dir, c needs write and search permission on dir, by
	// dir's mode. The mode binds dir's owner too, but not root, who has every
	// permission on a directory whatever its mode. A call that would make an
	// object for a caller without them fails with ErrAcces, unless it is refused
	// for another reason first (ADR 0027 §1; ADR 0028 §3). A Create with excl
	// false of a name that exists needs only search permission on dir, and fails
	// with ErrAcces without it, before it says what name names (ADR 0077 §4).
	// This paragraph says nothing of another call that makes no object.
	//
	// A regular file or a directory that a call makes has the mode sa.Mode sets,
	// of which only the bits in 0o7777 are kept. If sa sets no mode, a regular
	// file gets 0o644, a directory 0o755 and a symbolic link 0o777 (ADR 0028 §6,
	// §8; ADR 0041 §2). Two questions are open: whether a symbolic link takes the
	// mode that sa.Mode sets (ADR 0029), and what the set-group-ID bit in dir's
	// mode does to the mode of an object made there (ADR 0028).
	//
	// Create, Mkdir and Symlink do not apply sa.ATime or sa.MTime, and do not
	// fail for anything either holds: the object a call makes has an access,
	// modification and change time all equal to the server's clock at its
	// making. For a file that Create makes with a size, ADR 0077 §7 says which
	// backend does so until the cutover.
	Create(ctx context.Context, c Caller, dir Handle, name string, sa SetAttr, excl bool) (Handle, Attr, error)
	Mkdir(ctx context.Context, c Caller, dir Handle, name string, sa SetAttr) (Handle, Attr, error)
	Symlink(ctx context.Context, c Caller, dir Handle, name, target string, sa SetAttr) (Handle, Attr, error)

	// CreateExclusive is RFC 1813's EXCLUSIVE CREATE (§3.3.8). It makes a
	// regular file named name in dir and stores verf with it, or, if name
	// already names a regular file that holds verf, answers with that file.
	//
	// EXCLUSIVE carries no attributes, so CreateExclusive takes none. It
	// refuses a call as Create would refuse Create(ctx, c, dir, name,
	// SetAttr{}, true), with the same errors in the same order, and asks the
	// same permission to add name to dir, before it looks at what name holds:
	// a mount that takes no changes, a name that is not valid, a dir that is
	// not a directory, and a caller that may not add name to dir each fail the
	// call whatever name holds, a file that holds verf included.
	//
	// If dir does not hold name, CreateExclusive makes the file that Create
	// would make given an empty SetAttr, owned by c.UID and c.GID, and stores
	// verf with it. If name names a regular file that holds a verifier equal
	// to verf, it returns that file's handle and its attributes as GetAttr
	// would report them, and changes nothing. If name names anything else, a
	// regular file that holds no verifier or another one included, it fails
	// with ErrExist and changes nothing. Every eight bytes are a verifier,
	// all zeros included.
	//
	// A file holds the verifier it was made with until the first SetAttr that
	// has set at least one attribute, the first Write that has written at least
	// one byte, or the first Create that has given it a size, whichever comes
	// first. From then on it holds none, and no verifier matches it. No other call
	// clears it, a call that changes only the file's ctime included. The
	// verifier belongs to the file, not to the name: Rename, which sets the
	// file's ctime, neither clears it nor leaves it behind. Create, Mkdir and
	// Symlink store none. A method added later that, as SetAttr or Write does,
	// sets an attribute of a regular file or writes its contents clears it
	// too, and says so. ADR 0077 §7 says from when on a Create that gives a size
	// clears it itself.
	//
	// The verifier is stored in the same change that makes the file, so it
	// lasts exactly as long as the file does, across a restart included.
	// CreateExclusive waits for that change to be durable as Create does.
	CreateExclusive(ctx context.Context, c Caller, dir Handle, name string, verf [8]byte) (Handle, Attr, error)

	ReadLink(ctx context.Context, h Handle) (string, error)

	// Remove, Rmdir and Rename each take a name away: Remove and Rmdir the
	// one they are given, and Rename the target name it replaces, if one
	// exists. An object left with no name is gone, and a directory always
	// is once its name goes, since it has no other. From then on every
	// method given the object's handle fails, with ErrStale unless it
	// refuses the call for another reason first, except that a Write of no
	// bytes may succeed without looking at the handle. A Pinner can hold an
	// object back from going; nothing else does. The object Rename moves
	// keeps its handle. If a crash undoes the call, as Commit says it may, but
	// not the creation of the object that lost its name, that object is not
	// gone, and its handle names it as before, as Handle says.
	//
	// To take a name away or move one, the caller needs write and search
	// permission on the directory, and for Rename on both of its directories, by
	// the directory's mode. The mode binds the directory's owner too, but not
	// root, who has every permission on a directory whatever its mode. A caller
	// without them gets ErrAcces, unless the call is refused for another reason
	// first (ADR 0026 §1; ADR 0027 §1). Two questions are open (ADR 0026, "What
	// this does not decide"): whether a Rename of a name onto itself needs these
	// permissions, and whether a Rename that gives a directory another parent
	// needs write permission on that directory too.
	//
	// If a directory's mode has the sticky bit, 0o1000, set, only root, the
	// directory's owner and the owner of the object may take that object's name
	// out of it, and so may move or replace it. Any other caller whom the mode
	// lets change the directory gets ErrPerm (ADR 0026 §1, §3). A Rename of a
	// name onto itself takes no name out, so the sticky bit does not refuse it,
	// whoever asks (ADR 0026 §2).
	//
	// Remove is for an object that is not a directory, and Rmdir is for a
	// directory. Remove of a directory, empty or not, fails with ErrIsDir, and
	// Rmdir of any other object, a symbolic link included, fails with ErrNotDir.
	// Each changes nothing, and either may be refused for another reason first
	// (ADR 0026 §2; RFC 1813 §3.3.12 lets a server restrict REMOVE so).
	//
	// Rmdir of a directory that has entries, and a Rename of a directory onto
	// one, fail with ErrNotEmpty and change nothing, unless the call is refused
	// for another reason first (ADR 0017 §1; ADR 0026, as revised on
	// 2026-12-18). A Rename of a directory onto an object that is not one, or of
	// such an object onto a directory, empty or not, fails and changes nothing.
	// Its status is open (ADR 0026, "What this does not decide").
	//
	// A Rename that would move a directory into that directory itself, or into
	// one below it at any depth, fails and changes nothing (ADR 0026 §2). It would
	// otherwise cut the directory off from the root. Its status is open (ADR 0017,
	// "What this does not decide" and Assumption 9).
	//
	// A Rename of a name onto itself that is not refused returns nil and changes
	// nothing (RFC 1813 §3.3.14; ADR 0026 §2).
	Remove(ctx context.Context, c Caller, dir Handle, name string) error
	Rmdir(ctx context.Context, c Caller, dir Handle, name string) error
	Rename(ctx context.Context, c Caller, fromDir Handle, fromName string, toDir Handle, toName string) error

	// ReadDir lists dir. With cookie 0 it starts at the beginning, and with the
	// cookie of an entry and the verifier returned beside it, directly after that
	// entry. The order is the backend's own. See DirEntry.Cookie for the cookie
	// values a backend may and may not issue.
	//
	// A backend has one of two kinds of verifier (ADR 0061 §10, ADR 0066 §6):
	//
	//   - One that is not zero, and changes when the set of names in dir changes. A
	//     call with a cookie other than 0 and an old verifier that is not zero then
	//     fails with ErrBadCookie, and the caller has to start again from cookie 0.
	//   - One that is always zero. A cookie that the backend issued then never
	//     fails with ErrBadCookie, also if its entry is gone, and whatever else
	//     was added or removed since (RFC 1813 §3.3.16).
	//
	// With either, a caller that follows the cookies from 0, passes each verifier
	// back and reaches eof without an error has got every entry that was in dir
	// throughout and named an object, each exactly once. An entry that was added,
	// removed or renamed meanwhile may be among them or not. A backend that cannot
	// read a part of dir fails the call. It never returns a shorter listing as if
	// it were the whole.
	//
	// max is in bytes. It is READDIR's count or, with plus set, READDIRPLUS's
	// maxcount: the most that the READDIR3resok or READDIRPLUS3resok which
	// carries the entries may take, its other fields and all XDR overhead
	// included (RFC 1813 §3.3.16, §3.3.17). ReadDir never returns more entries
	// than fit in max, and may return fewer, but it returns at least one if any
	// is left to list. If the first of those does not fit in max, it fails with
	// ErrTooSmall. If none is left, it returns none and eof, whatever max is.
	ReadDir(ctx context.Context, c Caller, dir Handle, cookie uint64, verf [8]byte, max uint32, plus bool) (entries []DirEntry, eof bool, outVerf [8]byte, err error)

	FSStat(ctx context.Context, h Handle) (Stat, error)
}

// WeakCache is implemented by backends that can report the pre-operation
// attributes NFS uses for weak cache consistency. It is optional.
type WeakCache interface {
	PreOp(ctx context.Context, h Handle) (size uint64, mtime, ctime time.Time, ok bool)
}

// ---- optional NFSv4.2 capabilities ----
//
// The interfaces below are optional in the same sense as WeakCache: a caller
// discovers one with a type assertion, and a backend that does not implement it
// is simply a backend whose server answers NFS4ERR_NOTSUPP for the operation it
// serves. Nothing in this repository implements them and no NFSv4 server exists
// yet. They are here because the filesystem that will have to satisfy them is
// being written now, and a backend shaped without them in view forecloses them
// cheaply and silently; docs/nfsv4-assessment.md records that reasoning and what
// else an NFSv4 server would need.
//
// On the citations: the operation numbers and the XDR enumerations come from
// RFC 7863, which was read directly. RFC 7862 section 15, which fixes each
// operation's exact error conventions, could not be retrieved when these were
// written — so every "returns X" below is a reading of the protocol rather than
// a quote from it, and must be checked against the RFC before the first
// implementation ships.

// Extent is one run of a file that is either stored data or a hole.
//
// Extents describing a range are ordered by Off, do not overlap, leave no gap
// between them, and never place two extents of the same kind side by side.
type Extent struct {
	Off  uint64
	Len  uint64
	Hole bool
}

// Sparse is implemented by backends that know where a file's holes are. It
// serves NFSv4.2 SEEK (operation 69) and READ_PLUS (operation 68), which let a
// client skip a sparse region instead of transferring zeros for it.
//
// Every method must answer from metadata alone and perform no data I/O. A
// backend that would have to fetch file contents to answer must not implement
// this interface at all: the caller's fallback, treating the whole file as
// data, is cheaper than the fetch and no less correct.
//
// Reporting data where there is in fact a hole is always permitted, because a
// server may return data in place of a hole. Reporting a hole where there is
// data is not: the client would read zeros in place of bytes that exist. A
// backend tracking holes at a coarse granularity therefore rounds towards data,
// and a run of zeros that was explicitly written need not be reported as a hole.
type Sparse interface {
	// SeekData returns the offset of the first byte of data at or after off.
	// ErrNXIO reports that there is none before the end of the file, which is
	// also the answer when off is at or past the end of the file.
	SeekData(ctx context.Context, h Handle, off uint64) (uint64, error)

	// SeekHole returns the offset of the first hole at or after off. A file
	// always ends in a virtual hole, so this succeeds for any off inside the
	// file; ErrNXIO reports that off is at or past the end of the file.
	SeekHole(ctx context.Context, h Handle, off uint64) (uint64, error)

	// Extents describes [off, off+length) as an ordered run of data and hole
	// extents, clipped to the end of the file. A range that is empty after
	// clipping yields no extents and no error.
	Extents(ctx context.Context, h Handle, off, length uint64) ([]Extent, error)
}

// Deallocator punches a hole in a file, serving NFSv4.2 DEALLOCATE
// (operation 62).
//
// Afterwards the range reads back as zeros and Attr.Used no longer counts it.
// The file's size must not change, which is what separates this from a
// truncate: deallocating the tail of a file leaves the file the same length. A
// backend that can only release storage in whole blocks zero-fills the
// remainder, and one that releases nothing at all still satisfies the contract,
// pointlessly — the observable behaviour is identical in every case.
type Deallocator interface {
	Deallocate(ctx context.Context, c Caller, h Handle, off, length uint64) error
}

// Cloner copies a range between files without moving the bytes through the
// caller. It serves NFSv4.2 CLONE (operation 71) and the intra-server,
// synchronous form of COPY (operation 60).
//
// A backend implements this only if the copy really is a metadata operation —
// splicing references in a content-addressed store, say. One that would read
// and rewrite the data must not implement it, because the caller's
// read-then-write fallback does the same work without claiming otherwise, and
// the claim is the whole value of the operation.
type Cloner interface {
	// CloneRange makes dst's [dstOff, dstOff+length) hold what src's
	// [srcOff, srcOff+length) holds, extending dst if it is shorter. It either
	// applies to the whole range or returns an error having applied nothing,
	// and it is atomic with respect to other operations on this server;
	// durability remains whatever the backend's commit contract already says.
	//
	// Any offsets are accepted, aligned or not: CloneBlockSize is advice, not
	// a precondition. ErrInval reports overlapping ranges within one file, a
	// source range running past the end of src, or a handle that is not a
	// regular file.
	CloneRange(ctx context.Context, c Caller, src Handle, srcOff uint64, dst Handle, dstOff, length uint64) error

	// CloneBlockSize is the alignment at which CloneRange moves no data at
	// all; an unaligned range costs a rewrite of the partial block at each
	// end. It is reported to clients as NFSv4.2's clone_blksize attribute so
	// that they can align their requests, and must be a power of two.
	CloneBlockSize() uint32
}

// Pinner keeps an inode addressable after its last name is removed. It serves
// NFSv4's OPEN and CLOSE: a file that is open when it is unlinked must stay
// readable and writable through the handles already held, until the last open
// is closed. An NFSv3 client fakes this for itself by renaming the file aside
// before unlinking it; an NFSv4 server owes it.
//
// This is the only part of open state that reaches the filesystem. Share
// reservations, stateids, lock owners and byte-range locks are protocol
// bookkeeping and stay in the NFS layer, where no storage backend has to
// reimplement them and nothing outside this server can violate them.
type Pinner interface {
	// Pin holds the inode that h names until the returned function is called.
	// While it is pinned, removing every name for that inode must not make h
	// stale: GetAttr, Read and Write keep working, and the attributes report
	// the true link count, which may be zero. The backend reclaims the inode
	// once the last pin is released and no name refers to it.
	//
	// Pin fails with ErrStale if h is already stale. The returned function is
	// idempotent, so a caller may release from more than one error path.
	Pin(ctx context.Context, h Handle) (release func(), err error)
}
