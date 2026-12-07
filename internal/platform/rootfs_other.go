//go:build !unix

package platform

import (
	"io/fs"
	"os"
)

// RootFS is the file system rooted at "/", for reading the configuration
// files of the user. valise pack does not run on these systems; this is
// os.DirFS("/").
type RootFS struct{}

// Open opens name, a path without its leading "/", read-only.
func (RootFS) Open(name string) (fs.File, error) { return os.DirFS("/").Open(name) }

// Stat returns the file information of name.
func (RootFS) Stat(name string) (fs.FileInfo, error) { return fs.Stat(os.DirFS("/"), name) }
