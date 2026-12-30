//go:build linux

package harness

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"syscall"
	"time"
)

// WorkerMain must be the first call of TestMain. It returns at once, unless
// this process was started as a worker. Then it never returns.
func WorkerMain() {
	root := os.Getenv(envRoot)
	if root == "" || len(os.Args) < 3 || os.Args[1] != workerMarker {
		return
	}
	syscall.Umask(0)

	c := &caller{root: root, local: os.Getenv(envLocal) != ""}
	for i := range c.slots {
		c.slots[i] = -1
	}
	in := bufio.NewReader(os.Stdin)
	out := os.NewFile(3, "answers")
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			os.Exit(0) // the input has ended
		}
		var op Op
		if err := json.Unmarshal(line, &op); err != nil {
			fmt.Fprintln(os.Stderr, "the worker got a line that is no call:", err)
			os.Exit(2)
		}
		a := c.do(op)
		a.Bytes = int64(len(a.Result.Data))
		head, err := json.Marshal(a)
		if err != nil {
			fmt.Fprintln(os.Stderr, "the worker cannot send its answer:", err)
			os.Exit(2)
		}
		if _, err := out.Write(append(append(head, '\n'), a.Result.Data...)); err != nil {
			fmt.Fprintln(os.Stderr, "the worker cannot send its answer:", err)
			os.Exit(2)
		}
	}
}

// caller makes the calls of a worker. It uses package syscall directly and
// repeats nothing after EINTR, so that no layer changes a result.
type caller struct {
	root  string
	local bool
	slots [Slots]int // descriptors, or -1
}

// refusal is an error of the worker itself, and not one of the mount.
type refusal string

func (r refusal) Error() string { return string(r) }

func (c *caller) do(op Op) answer {
	if err := c.check(op); err != nil {
		return answer{Refused: err.Error()}
	}
	var data []byte
	switch op.Kind {
	case OpWrite:
		data = make([]byte, op.Len)
		Fill(op.Fill, op.Off, data)
	case OpAppend:
		data = make([]byte, op.Len)
		Fill(op.Fill, 0, data)
	}

	began := time.Now()
	res, err := c.call(op, data)
	took := time.Since(began)

	if err != nil {
		var errno syscall.Errno
		if !errors.As(err, &errno) {
			return answer{Refused: err.Error()}
		}
		res = Result{Errno: errnoName(errno)}
	}
	res.Took = took
	return answer{Result: res}
}

// check refuses a call that the worker cannot make as it is written.
func (c *caller) check(op Op) error {
	switch op.Kind {
	case OpCreate, OpOpen, OpOpenTrunc, OpOpenCreate, OpClose, OpWrite, OpRead, OpFsync, OpFtruncate:
		if op.Slot < 0 || op.Slot >= Slots {
			return refusal(fmt.Sprintf("there is no slot %d", op.Slot))
		}
		opens := op.Kind == OpCreate || op.Kind == OpOpen || op.Kind == OpOpenTrunc || op.Kind == OpOpenCreate
		if taken := c.slots[op.Slot] >= 0; opens && taken {
			return refusal(fmt.Sprintf("slot %d is taken", op.Slot))
		} else if !opens && !taken {
			return refusal(fmt.Sprintf("slot %d is empty", op.Slot))
		}
	case OpAppend, OpTruncate, OpMkdir, OpRmdir, OpUnlink, OpRename, OpSymlink,
		OpReadlink, OpChmod, OpLstat, OpList, OpReadAll:
	default:
		return refusal(fmt.Sprintf("no worker knows the kind %q", op.Kind))
	}

	switch op.Kind {
	case OpWrite, OpAppend:
		if op.Len > maxData {
			return refusal(fmt.Sprintf("a write of %d bytes is too long", op.Len))
		}
		fallthrough
	case OpRead:
		if op.Len < 0 || op.Off < 0 {
			return refusal("a place and a length are not negative")
		}
	}

	if err := checkPath(op.Path); err != nil {
		return err
	}
	if op.Kind == OpRename {
		return checkPath(op.To)
	}
	if strings.Contains(op.To, "\x00") {
		return refusal("a target has no byte 0")
	}
	return nil
}

// checkPath keeps a call below the root of the worker.
func checkPath(path string) error {
	if strings.HasPrefix(path, "/") || strings.Contains(path, "\x00") {
		return refusal(fmt.Sprintf("the path %q is not below the root of the worker", path))
	}
	for _, part := range strings.Split(path, "/") {
		if part == ".." {
			return refusal(fmt.Sprintf("the path %q can lead out of the root of the worker", path))
		}
	}
	return nil
}

func (c *caller) at(path string) string {
	if path == "" {
		return c.root
	}
	return c.root + "/" + path
}

func (c *caller) call(op Op, data []byte) (Result, error) {
	path := c.at(op.Path)
	switch op.Kind {
	case OpCreate:
		return Result{}, c.open(op.Slot, path, syscall.O_RDWR|syscall.O_CREAT|syscall.O_EXCL, op.Mode)
	case OpOpen:
		return Result{}, c.open(op.Slot, path, syscall.O_RDWR, 0)
	case OpOpenTrunc:
		return Result{}, c.open(op.Slot, path, syscall.O_RDWR|syscall.O_CREAT|syscall.O_TRUNC, op.Mode)
	case OpOpenCreate:
		return Result{}, c.open(op.Slot, path, syscall.O_RDWR|syscall.O_CREAT, op.Mode)
	case OpClose:
		fd := c.slots[op.Slot]
		// Linux gives the descriptor back also if close fails.
		c.slots[op.Slot] = -1
		return Result{}, syscall.Close(fd)
	case OpWrite:
		n, err := syscall.Pwrite(c.slots[op.Slot], data, op.Off)
		return Result{N: int64(n)}, err
	case OpRead:
		return readAt(c.slots[op.Slot], op.Off, op.Len)
	case OpAppend:
		return appendTo(path, data)
	case OpFsync:
		return Result{}, syscall.Fsync(c.slots[op.Slot])
	case OpFtruncate:
		return Result{}, syscall.Ftruncate(c.slots[op.Slot], op.Len)
	case OpTruncate:
		return Result{}, syscall.Truncate(path, op.Len)
	case OpMkdir:
		return Result{}, syscall.Mkdir(path, op.Mode)
	case OpRmdir:
		return Result{}, syscall.Rmdir(path)
	case OpUnlink:
		return Result{}, syscall.Unlink(path)
	case OpRename:
		return Result{}, syscall.Rename(path, c.at(op.To))
	case OpSymlink:
		return Result{}, syscall.Symlink(op.To, path)
	case OpReadlink:
		return readlink(path)
	case OpChmod:
		return Result{}, syscall.Chmod(path, op.Mode)
	case OpLstat:
		return lstat(path)
	case OpList:
		return list(path)
	case OpReadAll:
		flags := syscall.O_RDONLY
		if !c.local {
			flags |= syscall.O_DIRECT
		}
		return readAll(path, flags)
	}
	return Result{}, refusal(fmt.Sprintf("no worker knows the kind %q", op.Kind))
}

func (c *caller) open(slot int, path string, flags int, mode uint32) error {
	fd, err := syscall.Open(path, flags, mode)
	if err != nil {
		return err
	}
	c.slots[slot] = fd
	return nil
}

// piece is how much one system call reads at most.
const piece = 1 << 20

var errTooLong = refusal(fmt.Sprintf("there are more than %d bytes to read", maxData))

func readAt(fd int, off, length int64) (Result, error) {
	var data []byte
	buf := make([]byte, min(length, piece))
	for int64(len(data)) < length {
		want := min(length-int64(len(data)), piece)
		n, err := syscall.Pread(fd, buf[:want], off+int64(len(data)))
		if err != nil {
			return Result{}, err
		}
		if n == 0 {
			break
		}
		if len(data)+n > maxData {
			return Result{}, errTooLong
		}
		data = append(data, buf[:n]...)
	}
	return Result{N: int64(len(data)), Data: data}, nil
}

func readAll(path string, flags int) (Result, error) {
	fd, err := syscall.Open(path, flags, 0)
	if err != nil {
		return Result{}, err
	}
	var data []byte
	buf := make([]byte, piece)
	for {
		n, err := syscall.Read(fd, buf)
		if err == nil && len(data)+n > maxData {
			err = errTooLong
		}
		if err != nil {
			_ = syscall.Close(fd) // the first error is the result
			return Result{}, err
		}
		if n == 0 {
			break
		}
		data = append(data, buf[:n]...)
	}
	if err := syscall.Close(fd); err != nil {
		return Result{}, err
	}
	return Result{N: int64(len(data)), Data: data}, nil
}

func appendTo(path string, data []byte) (Result, error) {
	fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_APPEND, 0)
	if err != nil {
		return Result{}, err
	}
	n, err := syscall.Write(fd, data)
	if closed := syscall.Close(fd); err == nil {
		err = closed
	}
	return Result{N: int64(n)}, err
}

func readlink(path string) (Result, error) {
	for size := 4096; ; size *= 2 {
		buf := make([]byte, size)
		n, err := syscall.Readlink(path, buf)
		if err != nil {
			return Result{}, err
		}
		if n < size {
			return Result{Target: string(buf[:n])}, nil
		}
	}
}

func lstat(path string) (Result, error) {
	var st syscall.Stat_t
	if err := syscall.Lstat(path, &st); err != nil {
		return Result{}, err
	}
	return Result{Type: typeOfMode(st.Mode), Size: st.Size, Mode: st.Mode & 0o7777}, nil
}

func typeOfMode(mode uint32) string {
	switch mode & syscall.S_IFMT {
	case syscall.S_IFREG:
		return "file"
	case syscall.S_IFDIR:
		return "dir"
	case syscall.S_IFLNK:
		return "symlink"
	}
	return "other"
}

// list reads the entries as the kernel gives them. syscall.ParseDirent would
// leave out one with the inode number 0, and gives no type.
func list(path string) (Result, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return Result{}, err
	}
	var entries []Entry
	buf := make([]byte, 64<<10)
	for {
		n, err := syscall.ReadDirent(fd, buf)
		if err == nil && n > 0 {
			entries, err = parseEntries(entries, buf[:n])
		}
		if err != nil {
			_ = syscall.Close(fd) // the first error is the result
			return Result{}, err
		}
		if n <= 0 {
			break
		}
	}
	if err := syscall.Close(fd); err != nil {
		return Result{}, err
	}
	for i := range entries {
		if entries[i].Type != "" {
			continue
		}
		res, err := lstat(path + "/" + entries[i].Name)
		if err != nil {
			return Result{}, err
		}
		entries[i].Type = res.Type
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return Result{Entries: entries}, nil
}

// parseEntries adds the entries of buf, which holds structs linux_dirent64
// (getdents(2)): the inode number and the offset with 8 bytes each, the length
// of the struct with 2, the type with 1, and the name with a 0 after it. The
// type is "" if the filesystem did not say it.
func parseEntries(entries []Entry, buf []byte) ([]Entry, error) {
	const header = 19
	for len(buf) > 0 {
		if len(buf) < header {
			return nil, refusal("the kernel gave a directory entry that is cut off")
		}
		length := int(binary.NativeEndian.Uint16(buf[16:]))
		if length < header || length > len(buf) {
			return nil, refusal("the kernel gave a directory entry with a wrong length")
		}
		name, _, _ := bytes.Cut(buf[header:length], []byte{0})
		kind := "other"
		switch buf[18] {
		case syscall.DT_REG:
			kind = "file"
		case syscall.DT_DIR:
			kind = "dir"
		case syscall.DT_LNK:
			kind = "symlink"
		case syscall.DT_UNKNOWN:
			kind = ""
		}
		if text := string(name); text != "." && text != ".." {
			entries = append(entries, Entry{Name: text, Type: kind})
		}
		buf = buf[length:]
	}
	return entries, nil
}

// errnoName gives the name of an error number, or "errno N" if it has none
// here.
func errnoName(e syscall.Errno) string {
	if name, ok := errnoNames[e]; ok {
		return name
	}
	return fmt.Sprintf("errno %d", int(e))
}

var errnoNames = map[syscall.Errno]string{
	syscall.EPERM:           "EPERM",
	syscall.ENOENT:          "ENOENT",
	syscall.ESRCH:           "ESRCH",
	syscall.EINTR:           "EINTR",
	syscall.EIO:             "EIO",
	syscall.ENXIO:           "ENXIO",
	syscall.E2BIG:           "E2BIG",
	syscall.EBADF:           "EBADF",
	syscall.EAGAIN:          "EAGAIN",
	syscall.ENOMEM:          "ENOMEM",
	syscall.EACCES:          "EACCES",
	syscall.EFAULT:          "EFAULT",
	syscall.ENOTBLK:         "ENOTBLK",
	syscall.EBUSY:           "EBUSY",
	syscall.EEXIST:          "EEXIST",
	syscall.EXDEV:           "EXDEV",
	syscall.ENODEV:          "ENODEV",
	syscall.ENOTDIR:         "ENOTDIR",
	syscall.EISDIR:          "EISDIR",
	syscall.EINVAL:          "EINVAL",
	syscall.ENFILE:          "ENFILE",
	syscall.EMFILE:          "EMFILE",
	syscall.ENOTTY:          "ENOTTY",
	syscall.ETXTBSY:         "ETXTBSY",
	syscall.EFBIG:           "EFBIG",
	syscall.ENOSPC:          "ENOSPC",
	syscall.ESPIPE:          "ESPIPE",
	syscall.EROFS:           "EROFS",
	syscall.EMLINK:          "EMLINK",
	syscall.EPIPE:           "EPIPE",
	syscall.EDOM:            "EDOM",
	syscall.ERANGE:          "ERANGE",
	syscall.EDEADLK:         "EDEADLK",
	syscall.ENAMETOOLONG:    "ENAMETOOLONG",
	syscall.ENOLCK:          "ENOLCK",
	syscall.ENOSYS:          "ENOSYS",
	syscall.ENOTEMPTY:       "ENOTEMPTY",
	syscall.ELOOP:           "ELOOP",
	syscall.ENODATA:         "ENODATA",
	syscall.ETIME:           "ETIME",
	syscall.EREMOTE:         "EREMOTE",
	syscall.ENOLINK:         "ENOLINK",
	syscall.EPROTO:          "EPROTO",
	syscall.EBADMSG:         "EBADMSG",
	syscall.EOVERFLOW:       "EOVERFLOW",
	syscall.EILSEQ:          "EILSEQ",
	syscall.EUSERS:          "EUSERS",
	syscall.EMSGSIZE:        "EMSGSIZE",
	syscall.EPROTONOSUPPORT: "EPROTONOSUPPORT",
	syscall.EOPNOTSUPP:      "EOPNOTSUPP",
	syscall.EADDRINUSE:      "EADDRINUSE",
	syscall.EADDRNOTAVAIL:   "EADDRNOTAVAIL",
	syscall.ENETDOWN:        "ENETDOWN",
	syscall.ENETUNREACH:     "ENETUNREACH",
	syscall.ENETRESET:       "ENETRESET",
	syscall.ECONNABORTED:    "ECONNABORTED",
	syscall.ECONNRESET:      "ECONNRESET",
	syscall.ENOBUFS:         "ENOBUFS",
	syscall.ENOTCONN:        "ENOTCONN",
	syscall.ESHUTDOWN:       "ESHUTDOWN",
	syscall.ETIMEDOUT:       "ETIMEDOUT",
	syscall.ECONNREFUSED:    "ECONNREFUSED",
	syscall.EHOSTDOWN:       "EHOSTDOWN",
	syscall.EHOSTUNREACH:    "EHOSTUNREACH",
	syscall.EALREADY:        "EALREADY",
	syscall.EINPROGRESS:     "EINPROGRESS",
	syscall.ESTALE:          "ESTALE",
	syscall.EUCLEAN:         "EUCLEAN",
	syscall.EREMOTEIO:       "EREMOTEIO",
	syscall.EDQUOT:          "EDQUOT",
	syscall.ECANCELED:       "ECANCELED",
	syscall.EKEYEXPIRED:     "EKEYEXPIRED",
}
