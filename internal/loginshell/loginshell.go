// Package loginshell reads what changing the login shell of a user
// depends on: the shells /etc/shells allows, the account of the user in
// /etc/passwd, and which path of a shell to set. It is pure: it reads the
// content of those files, given by the caller, and runs nothing; valise
// unpack changes the shell with usermod, run as root.
package loginshell

import (
	"bytes"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ParseShells returns the shells listed in data, the content of
// /etc/shells, in order: one absolute path per line; blank lines,
// comments and anything else are skipped.
func ParseShells(data []byte) []string {
	var shells []string
	for line := range strings.Lines(string(data)) {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") || !path.IsAbs(s) || path.Clean(s) != s || strings.ContainsAny(s, " \t") {
			continue
		}
		shells = append(shells, s)
	}
	return shells
}

// Account is the entry of a user in /etc/passwd.
type Account struct {
	Name string
	UID  int
	// Shell is the login shell, the seventh field; empty means /bin/sh.
	Shell string
}

// Passwd returns the first account named name in data, the content of
// /etc/passwd. ok is false when there is none: the user may come from a
// directory service (LDAP, sssd), which /etc/passwd does not list.
func Passwd(data []byte, name string) (Account, bool) {
	for line := range bytes.Lines(data) {
		fields := strings.Split(strings.TrimRight(string(line), "\r\n"), ":")
		if len(fields) != 7 || fields[0] != name {
			continue
		}
		uid, err := strconv.Atoi(fields[2])
		if err != nil || uid < 0 {
			continue
		}
		return Account{Name: name, UID: uid, Shell: fields[6]}, true
	}
	return Account{}, false
}

// Pick returns the path of the shell name to set, among shells, the
// shells of /etc/shells: the first of /usr/bin/<name>, /bin/<name> and
// /usr/local/bin/<name> that is listed, else the first listed path whose
// last element is name. ok is false when none is listed.
func Pick(shells []string, name string) (string, bool) {
	for _, dir := range []string{"/usr/bin", "/bin", "/usr/local/bin"} {
		if p := path.Join(dir, name); slices.Contains(shells, p) {
			return p, true
		}
	}
	for _, s := range shells {
		if path.Base(s) == name {
			return s, true
		}
	}
	return "", false
}

// userName is a user name valise passes to usermod: the portable user
// names of POSIX and shadow-utils, with an optional final $ (machine
// accounts). It never starts with "-", so usermod cannot read it as an
// option.
var userName = regexp.MustCompile(`^[a-z_][a-z0-9_.-]*\$?$`)

// maxUserName is the longest user name usermod accepts on Linux.
const maxUserName = 32

// ValidUser reports whether name is a user name valise may pass to
// usermod.
func ValidUser(name string) bool {
	return len(name) <= maxUserName && userName.MatchString(name)
}
