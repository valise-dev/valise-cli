package userconf

import (
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/valise-dev/valise-cli/internal/rcblock"
)

// maxUserFile is the largest file of the user valise reads or rewrites, in
// bytes. gitconfig.Parse has the same limit, gitconfig.MaxSize.
const maxUserFile = rcblock.MaxSize

// userFile is a file of the user's account as read: where it is and what
// it holds.
type userFile struct {
	target string
	// info is nil when the file does not exist.
	info    fs.FileInfo
	content []byte
}

// readUserFile resolves and reads file, shown as shown, which must be a
// regular file of the user (ctx.UID) inside the home directory home once
// its symbolic links are resolved, not larger than maxUserFile, or not
// exist yet; a symbolic link to nothing is refused. refuse ends the
// errors about a file valise does not write.
func readUserFile(home, file, shown, refuse string, ctx Context, m Machine) (userFile, error) {
	resolvedHome, homeInfo, err := Resolve(m, path.Clean(home))
	switch {
	case err != nil:
		return userFile{}, fmt.Errorf("cannot resolve the home directory %s: %w", home, err)
	case homeInfo == nil:
		return userFile{}, fmt.Errorf("the home directory %s does not exist", home)
	case !homeInfo.IsDir():
		return userFile{}, fmt.Errorf("the home directory %s is not a directory", home)
	}
	target, info, err := Resolve(m, file)
	if err != nil {
		return userFile{}, fmt.Errorf("cannot resolve %s: %w", shown, err)
	}
	via := ""
	if li, err := m.Lstat(file); err == nil && li.Mode()&fs.ModeSymlink != 0 {
		via = " is a symbolic link to " + target + ","
	} else if target != file {
		via = " resolves to " + target + ","
	}
	if !under(resolvedHome, target) {
		return userFile{}, fmt.Errorf("%s%s outside your home directory; %s", shown, cond(via != "", via, " is"), refuse)
	}
	if info == nil {
		if strings.HasPrefix(via, " is a symbolic link") {
			return userFile{}, fmt.Errorf("%s which does not exist; %s", shown+via, refuse)
		}
		return userFile{target: target}, nil
	}
	if !info.Mode().IsRegular() {
		return userFile{}, fmt.Errorf("%s%s not a regular file; %s", shown, cond(via != "", via+" which is", " is"), refuse)
	}
	if uid, ok := m.Owner(info); !ok || int64(uid) != int64(ctx.UID) {
		return userFile{}, fmt.Errorf("%s%s owned by another user; %s", shown, cond(via != "", via+" which is", " is"), refuse)
	}
	if info.Size() > maxUserFile {
		return userFile{}, fmt.Errorf("%s is larger than %d bytes; valise does not rewrite it", shown, maxUserFile)
	}
	content, err := m.ReadFile(target)
	if err != nil {
		return userFile{}, fmt.Errorf("cannot read %s: %w", shown, err)
	}
	if len(content) > maxUserFile {
		return userFile{}, fmt.Errorf("%s is larger than %d bytes; valise does not rewrite it", shown, maxUserFile)
	}
	return userFile{target: target, info: info, content: content}, nil
}
