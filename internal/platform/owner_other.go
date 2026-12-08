//go:build !linux && !darwin

package platform

import "io/fs"

// fileOwner does not know the owner of files on this operating system, so
// no program is accepted to run as root.
func fileOwner(fs.FileInfo) (uid uint32, ok bool) { return 0, false }

// fileGroup does not know the group of files on this operating system.
func fileGroup(fs.FileInfo) (gid uint32, ok bool) { return 0, false }
