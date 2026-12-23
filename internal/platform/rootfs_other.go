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

// Lstat returns the file information of name without following a
// symbolic link.
func (RootFS) Lstat(name string) (fs.FileInfo, error) { return fs.Lstat(os.DirFS("/"), name) }

// ReadLink returns the target of the symbolic link name.
func (RootFS) ReadLink(name string) (string, error) { return fs.ReadLink(os.DirFS("/"), name) }
