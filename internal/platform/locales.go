package platform

import (
	"io/fs"

	"github.com/valise-dev/valise-cli/internal/locale"
)

// AvailableLocales returns the output of locale -a, the locales this
// machine has, one per line. locale is taken only from the system
// directories, as LookRootProgram finds it, never from PATH, and runs with
// LC_ALL=C so that a locale missing from this machine adds no warning.
func (s OSSystem) AvailableLocales() ([]byte, error) {
	program, err := s.LookRootProgram("locale")
	if err != nil {
		return nil, err
	}
	return s.OutputWith(CommandOptions{Env: []string{"LC_ALL=C"}}, program, "-a")
}

// LocaleCharmap returns the output of locale charmap run with the locale n
// as LC_ALL: the character set programs get when they set n, "UTF-8" for
// en_US.UTF-8, or the one of the C locale when this machine does not have
// n. locale is found as for AvailableLocales.
func (s OSSystem) LocaleCharmap(n locale.Name) ([]byte, error) {
	program, err := s.LookRootProgram("locale")
	if err != nil {
		return nil, err
	}
	return s.OutputWith(CommandOptions{Env: []string{"LC_ALL=" + n.String()}}, program, "charmap")
}

// Ownership returns the user and group ids of the file described by info;
// ok is false when the system does not tell them.
func (OSSystem) Ownership(info fs.FileInfo) (uid, gid uint32, ok bool) {
	uid, ok = fileOwner(info)
	if !ok {
		return 0, 0, false
	}
	gid, ok = fileGroup(info)
	return uid, gid, ok
}
