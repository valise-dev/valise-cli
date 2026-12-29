package plan

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"

	"github.com/valise-dev/valise-cli/internal/loginshell"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// The files the login shell is planned from.
const (
	// EtcShells lists the shells a user may have as login shell.
	EtcShells = "/etc/shells"
	// EtcPasswd holds the login shell of each local user.
	EtcPasswd = "/etc/passwd"
)

// ShellState is what unpack does with the login shell.
type ShellState int

// Shell states.
const (
	// ShellChange means unpack changes the login shell to Path, which
	// /etc/shells lists.
	ShellChange ShellState = iota
	// ShellUnchanged means the login shell already is the one asked for.
	ShellUnchanged
	// ShellAfterInstall means the shell is installed by the plan and not
	// in /etc/shells yet: unpack takes its path from /etc/shells after
	// installing it, and stops when it is not listed.
	ShellAfterInstall
)

// LoginShell is the plan of [shell]: the login shell of the user.
type LoginShell struct {
	// Name is the shell asked for, such as "zsh".
	Name string
	// Path is the shell to set: the one picked from /etc/shells, for
	// ShellAfterInstall the one expected there (/usr/bin/<name>), for
	// ShellUnchanged the current one.
	Path string
	// Current is the login shell of the user in /etc/passwd.
	Current string
	// User is the name of the user whose shell changes.
	User  string
	State ShellState
	// Command changes the login shell, as root; the zero value for
	// ShellUnchanged.
	Command Command
}

// Changes reports whether s changes the login shell: a step of the plan.
func (s *LoginShell) Changes() bool {
	return s != nil && s.State != ShellUnchanged
}

// ShellCommand returns the command that sets the login shell of user to
// shellPath, as root: usermod --shell <path> -- <user>. The user name,
// checked with loginshell.ValidUser, comes after "--" so that it is never
// read as an option.
func ShellCommand(shellPath, user string) Command {
	return Command{Sudo: true, Argv: []string{"usermod", "--shell", shellPath, "--", user}}
}

// shellPath is where problems about the login shell point.
const shellPath = "shell.default"

// planShell returns the plan of [shell] for the user of ctx, reading
// /etc/passwd and /etc/shells with machine, nil when there is nothing to
// do, and its problems. pl is the plan built: a shell its packages install
// may not be in /etc/shells yet. Warnings, without a
// step: macOS, a user name that is not known or not valid, a user not in
// /etc/passwd or not the one valise runs as. Error: a shell /etc/shells
// does not list that the plan does not install.
func planShell(sh *manifest.Shell, pl Plan, ctx userconf.Context, machine userconf.Machine) (*LoginShell, manifest.Issues) {
	if sh == nil || sh.Default == nil {
		return nil, nil
	}
	name := string(*sh.Default)
	warn := func(format string, args ...any) (*LoginShell, manifest.Issues) {
		return nil, manifest.Issues{{Severity: manifest.Warning, Path: shellPath, Message: fmt.Sprintf(format, args...)}}
	}
	fail := func(format string, args ...any) (*LoginShell, manifest.Issues) {
		return nil, manifest.Issues{{Severity: manifest.Error, Path: shellPath, Message: fmt.Sprintf(format, args...)}}
	}
	if ctx.GOOS == "darwin" {
		return warn("changing the login shell is not supported on macOS yet; run 'chsh -s %s' yourself", name)
	}
	user := ctx.Templates.UserName
	if !loginshell.ValidUser(user) {
		return warn("the login shell is not changed: your user name (%q) is not known or is not one usermod accepts", user)
	}
	passwd, err := machine.ReadFile(EtcPasswd)
	if err != nil {
		return warn("the login shell is not changed: cannot read %s: %s", EtcPasswd, err)
	}
	account, ok := loginshell.Passwd(passwd, user)
	switch {
	case !ok:
		return warn("the login shell is not changed: %s is not in %s; change it with the tools of your directory service", user, EtcPasswd)
	case account.UID != ctx.UID:
		return warn("the login shell is not changed: %s in %s is not the user valise runs as", user, EtcPasswd)
	}
	current := account.Shell
	if current == "" {
		current = "/bin/sh"
	}
	if path.Base(current) == name {
		return &LoginShell{Name: name, Path: current, Current: current, User: user, State: ShellUnchanged}, nil
	}
	data, err := machine.ReadFile(EtcShells)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail("cannot read %s: %s", EtcShells, err)
	}
	p, listed := loginshell.Pick(loginshell.ParseShells(data), name)
	var notExecutable error
	if listed {
		if notExecutable = executable(machine, p); notExecutable == nil {
			return &LoginShell{Name: name, Path: p, Current: current, User: user, State: ShellChange, Command: ShellCommand(p, user)}, nil
		}
	}
	if installsTool(pl.Packages, name) {
		p := path.Join("/usr/bin", name)
		return &LoginShell{Name: name, Path: p, Current: current, User: user, State: ShellAfterInstall, Command: ShellCommand(p, user)}, nil
	}
	installed, packaged := pl.installedTool(name)
	switch {
	case packaged && notExecutable != nil:
		return fail("%s lists %s, but %s, although the package %s of [tools] is installed (%s); install it again yourself",
			EtcShells, p, notExecutable, installed.Name, installed.Version)
	case packaged:
		return fail("the package %s of [tools] is installed (%s), but %s does not list %s; add its path there as root",
			installed.Name, installed.Version, EtcShells, name)
	}
	if notExecutable != nil {
		return fail("%s lists %s, but %s; add %s to [tools], or install it first", EtcShells, p, notExecutable, name)
	}
	return fail("%s is not in %s; add it to [tools], or install it first", name, EtcShells)
}

// ErrNotListed is returned by Recheck when /etc/shells does not list the
// shell.
var ErrNotListed = errors.New("is not in " + EtcShells)

// executable returns why the shell at p, read through m with its links
// resolved, cannot be set: it must be a regular file with an execute bit.
func executable(m userconf.Machine, p string) error {
	_, info, err := userconf.Resolve(m, p)
	switch {
	case err != nil:
		return fmt.Errorf("cannot resolve it: %w", err)
	case info == nil:
		return errors.New("it does not exist")
	case !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0:
		return errors.New("it is not an executable file")
	}
	return nil
}

// Recheck returns the path of the shell of s to set now, from data, the
// content of /etc/shells read again right before the step runs, and m,
// which reads the shell: for ShellChange the path planned, which must
// still be listed; for ShellAfterInstall the one Pick chooses now. The
// shell must resolve to an executable regular file. The error wraps
// ErrNotListed when /etc/shells does not list it.
func (s *LoginShell) Recheck(data []byte, m userconf.Machine) (string, error) {
	shells := loginshell.ParseShells(data)
	p, ok := s.Path, slices.Contains(shells, s.Path)
	if s.State != ShellChange {
		p, ok = loginshell.Pick(shells, s.Name)
	}
	if !ok {
		return "", fmt.Errorf("%s %w", s.Name, ErrNotListed)
	}
	if err := executable(m, p); err != nil {
		return "", fmt.Errorf("%s lists %s, but %w", EtcShells, p, err)
	}
	return p, nil
}
