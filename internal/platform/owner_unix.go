//go:build linux || darwin

package platform

import (
	"io/fs"
	"syscall"
)

// fileOwner returns the user id of the owner of the file described by
// info.
func fileOwner(info fs.FileInfo) (uid uint32, ok bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

// fileGroup returns the group id of the file described by info.
func fileGroup(info fs.FileInfo) (gid uint32, ok bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Gid, true
}
