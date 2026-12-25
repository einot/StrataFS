//go:build unix

package main

import (
	"io/fs"
	"os"
	"syscall"
)

// openKeyFile opens path for reading, and follows links. O_NONBLOCK keeps a FIFO
// from blocking, and O_NOCTTY keeps a terminal from becoming the controlling one.
//
// Spec: docs/adr/0062-client-side-encryption-derives-every-key-from-one-key-file-and-a-configuration-object-says-how-to-open-the-bucket.md §8
func openKeyFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
}

// fileOwner returns the uid of the owner of the file that info is about.
func fileOwner(info fs.FileInfo) (uint32, error) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, errNoOwner
	}
	return st.Uid, nil
}
