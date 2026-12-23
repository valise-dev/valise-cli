package manifest

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// Forms of a [dotfiles] source that are not a local path.
const (
	// DotfilesHTTPSPrefix starts a source that is an https:// URL, the
	// only URL scheme allowed.
	DotfilesHTTPSPrefix = "https://"
	// DotfilesSSHPrefix starts a source that is a git@host:path address.
	DotfilesSSHPrefix = "git@"
)

// CheckDotfilesSource returns why s may not be the source of [dotfiles],
// or nil when it may: a path (absolute, relative to the valise.toml, or
// ~ and ~/path for the home directory), an https://host/path URL or a
// git@host:path address. Every rule of the source but the placeholders
// and the unsafe characters, which the validator reports first with its
// own messages, lives here, so that the validator and what plans the
// dotfiles apply the same rules.
func CheckDotfilesSource(s string) error {
	trimmed := strings.TrimSpace(s)
	switch {
	case strings.ContainsFunc(s, isUnsafe):
		return ErrUnsafeValue
	case strings.Contains(s, templateOpen) || strings.Contains(s, secretOpen):
		return errors.New("templates and secret markers are not allowed in the source")
	case trimmed == "":
		return errors.New("must not be empty")
	case strings.HasPrefix(trimmed, "-"):
		return errors.New(`source must not start with "-"`)
	case trimmed != s:
		return errors.New("must not have leading or trailing spaces")
	case strings.Contains(s, "::"):
		return fmt.Errorf("unsupported source %q; git transport syntax (\"::\") is not allowed", s)
	case strings.Contains(s, "://"):
		return checkHTTPSSource(s)
	case strings.HasPrefix(s, DotfilesSSHPrefix):
		return checkSSHSource(s)
	case strings.HasPrefix(s, "~") && s != "~" && !strings.HasPrefix(s, "~/"):
		return fmt.Errorf("unsupported source %q; ~ stands only for your home directory: use ~/path, an absolute path or a path relative to valise.toml", s)
	}
	return nil
}

// errSourceCredentials is the error of an https:// source with a user
// name or a password: the URL is not quoted, since it holds them.
var errSourceCredentials = errors.New("URL must not contain credentials (user@ or user:token@ before the host); " +
	"unpack clones public repositories only: remove them, or clone the repository yourself and set source to its path")

// checkHTTPSSource checks a source holding "://": an https:// URL with a
// host, no credentials and no white space. Credentials are looked for
// first, so that no message quotes them.
func checkHTTPSSource(s string) error {
	rest, ok := strings.CutPrefix(s, DotfilesHTTPSPrefix)
	switch {
	case !ok:
		return fmt.Errorf("unsupported URL %q; use a path, an https:// URL or a git@ address", s)
	case hasUserinfo(rest):
		return errSourceCredentials
	case strings.ContainsFunc(s, unicode.IsSpace):
		return fmt.Errorf("URL %q must not contain white space", s)
	case rest == "" || strings.ContainsAny(rest[:1], "/?#@:"):
		return fmt.Errorf("URL %q has no host", s)
	}
	return nil
}

// hasUserinfo reports whether rest, an URL after "scheme://", has an "@"
// in its authority, before the first "/", "?" or "#": user@host or
// user:password@host. An "@" further on with none in the authority, as
// in https://user:pa/ss@host/, is taken as credentials too: a password
// may hold an unescaped "/", and a repository path needs no "@" before
// its query.
func hasUserinfo(rest string) bool {
	end := strings.IndexAny(rest, "?#")
	if end < 0 {
		end = len(rest)
	}
	return strings.Contains(rest[:end], "@")
}

// checkSSHSource checks a git@host:path address: a host without "/" and a
// path, no white space.
func checkSSHSource(s string) error {
	if strings.ContainsFunc(s, unicode.IsSpace) {
		return fmt.Errorf("address %q must not contain white space", s)
	}
	host, repo, ok := strings.Cut(strings.TrimPrefix(s, DotfilesSSHPrefix), ":")
	if !ok || host == "" || repo == "" || strings.ContainsAny(host, "/@") {
		return fmt.Errorf("invalid git address %q; use git@host:path", s)
	}
	return nil
}
