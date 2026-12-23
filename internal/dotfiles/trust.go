package dotfiles

import (
	"fmt"
	"io/fs"
)

// UnsafePerm are the permission bits that let a user other than the
// owner change a file or the names in a directory: write for the group
// and for others.
const UnsafePerm fs.FileMode = 0o022

// OwnerFunc returns the user id of the owner of the file described by
// info; ok is false when it cannot be known.
type OwnerFunc func(info fs.FileInfo) (uid uint32, ok bool)

// Distrust returns why the file described by info may not be part of the
// dotfiles of the user uid, as a phrase that follows "is" ("owned by
// another user (uid 1001)"), or "" when it may. Like the StrictModes of
// ssh, the file must be owned by uid or by root and, unless it is a
// symbolic link (whose permissions mean nothing), not be writable by its
// group or by others: another user who can change a file of the tree, or
// a directory on its way, chooses what unpack links or copies into the
// home directory. A directory with the sticky bit, such as /tmp, is no
// exception.
func Distrust(info fs.FileInfo, owner OwnerFunc, uid int) string {
	id, ok := owner(info)
	switch {
	case !ok:
		return "owned by a user that cannot be known"
	case id != 0 && int64(id) != int64(uid):
		return fmt.Sprintf("owned by another user (uid %d)", id)
	case info.Mode()&fs.ModeSymlink == 0 && info.Mode()&UnsafePerm != 0:
		return fmt.Sprintf("writable by its group or by others (mode %04o)", uint32(info.Mode().Perm()))
	}
	return ""
}
