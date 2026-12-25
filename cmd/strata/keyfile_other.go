//go:build !unix

package main

import (
	"io/fs"
	"os"
)

// openKeyFile opens path for reading. fileOwner then refuses every file.
func openKeyFile(path string) (*os.File, error) {
	return os.Open(path)
}

// fileOwner always fails, so that no key file is used whose owner cannot be
// judged.
//
// Spec: docs/adr/0062-client-side-encryption-derives-every-key-from-one-key-file-and-a-configuration-object-says-how-to-open-the-bucket.md §8
func fileOwner(fs.FileInfo) (uint32, error) {
	return 0, errNoOwner
}
