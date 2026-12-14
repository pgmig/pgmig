// This file holds a filesystem backend.
// So pgmig can use native filesystem (by default) or embedded filesystem (which can be set in New).

package pgmig

import (
	"io"
	"io/fs"
	"os"
)

// FileSystem holds all of used filesystem access methods
type FileSystem interface {
	Open(name string) (fs.File, error)
}

// defaultFS is a FileSystem implementation using the OS filesystem
type defaultFS struct{}

// Open opens the named file from the OS filesystem
func (defaultFS) Open(name string) (fs.File, error) { return os.Open(name) }

// File is an interface for os.File struct
type File interface {
	io.Closer
	io.Reader
	io.Seeker
	Readdir(count int) ([]os.FileInfo, error)
	Stat() (os.FileInfo, error)
}
