// Package dotfiles holds the rules of the [dotfiles] section that valise
// unpack applies: what the source names, which files of the dotfiles
// tree go to the home directory and where, and what to do at each place.
//
// The tree mirrors the home directory, file by file: the entries at its
// top level whose name starts with "." (but those of git, such as .git
// and .gitignore) stand for the same names in the home directory, and
// every regular file below them gets its own symbolic link, or copy, at
// ~/<relative path>; directories are never replaced by a link.
//
// It is pure: it reads the tree through the TreeReader port, given by the
// caller, and changes nothing; package userconf plans and applies the
// section with it.
package dotfiles

import (
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

// Kind is what a dotfiles source names.
type Kind int

// Source kinds.
const (
	// Relative is a path relative to the directory of the valise.toml.
	Relative Kind = iota + 1
	// Absolute is an absolute path.
	Absolute
	// Home is ~ or ~/path, a path in the home directory of the user.
	Home
	// HTTPS is an https:// URL of a git repository, which unpack clones.
	HTTPS
	// SSH is a git@host:path address, which unpack does not clone: it
	// needs SSH keys.
	SSH
)

// String returns the name of the kind, for messages and tests.
func (k Kind) String() string {
	switch k {
	case Relative:
		return "relative path"
	case Absolute:
		return "absolute path"
	case Home:
		return "home path"
	case HTTPS:
		return "https URL"
	case SSH:
		return "git@ address"
	default:
		return "unknown"
	}
}

// Classify returns what the source s of [dotfiles] names, or the error of
// manifest.CheckDotfilesSource when s is not a valid source.
func Classify(s string) (Kind, error) {
	if err := manifest.CheckDotfilesSource(s); err != nil {
		return 0, err
	}
	switch {
	case strings.HasPrefix(s, manifest.DotfilesHTTPSPrefix):
		return HTTPS, nil
	case strings.HasPrefix(s, manifest.DotfilesSSHPrefix):
		return SSH, nil
	case strings.HasPrefix(s, "/"):
		return Absolute, nil
	case s == "~" || strings.HasPrefix(s, "~/"):
		return Home, nil
	default:
		return Relative, nil
	}
}
