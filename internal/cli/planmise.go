package cli

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/valise-dev/valise-cli/internal/plan"
	"github.com/valise-dev/valise-cli/internal/platform"
	"github.com/valise-dev/valise-cli/internal/termsafe"
)

// miseProgram is the name of the mise program.
const miseProgram = "mise"

// linuxMisePath is where the apt and pacman packages install mise.
const linuxMisePath = "/usr/bin/mise"

// miseLocator finds the mise program unpack runs (plan.MiseFinder): on
// Linux only in the system directories, never in PATH, with the rules of
// LookRootProgram (owned and writable by root alone); with Homebrew the
// one next to brew, in the Homebrew prefix, when it is (or links to) a
// regular executable file.
type miseLocator struct {
	runner commandRunner
	files  fileReader
	pm     platform.PackageManager
}

// FindMise returns the absolute path of mise; an error wrapping
// fs.ErrNotExist when it is not installed.
func (l miseLocator) FindMise() (string, error) {
	if l.pm.Name != platform.ManagerBrew {
		if l.runner == nil {
			return "", fs.ErrNotExist
		}
		return l.runner.LookRootProgram(miseProgram)
	}
	p := l.MiseInstallPath()
	if p == "" || l.files == nil {
		return "", fmt.Errorf("mise: %w", fs.ErrNotExist)
	}
	// Stat follows the link Homebrew puts there: a dangling link, or one
	// to something that is not an executable file, is no mise.
	info, err := l.files.Stat(p)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("%s is not an executable file: %w", p, fs.ErrNotExist)
	}
	return p, nil
}

// MiseInPath returns the mise found in PATH, empty when there is none or
// when its path is not absolute. It is never run: the plan only names it
// to explain why mise is not found.
func (l miseLocator) MiseInPath() string {
	if l.runner == nil {
		return ""
	}
	p, err := l.runner.LookPath(miseProgram)
	if err != nil || !filepath.IsAbs(p) {
		return ""
	}
	return p
}

// MiseInstallPath returns where the package installs mise: /usr/bin/mise
// on Linux, <brew prefix>/bin/mise with Homebrew (empty when brew's path
// is not known).
func (l miseLocator) MiseInstallPath() string {
	if l.pm.Name != platform.ManagerBrew {
		return linuxMisePath
	}
	if !filepath.IsAbs(l.pm.Path) {
		return ""
	}
	return filepath.Join(filepath.Dir(l.pm.Path), miseProgram)
}

// miseFinder returns the mise locator of the machine p.
func miseFinder(deps dependencies, p platform.Platform) miseLocator {
	return miseLocator{runner: deps.runner, files: deps.files, pm: p.PackageManager}
}

// printMisePlan writes the plan of [mise]: the command unpack runs as the
// user, the mise program, the configuration file mise writes and the
// entries skipped. Everything is escaped: tool names and versions come
// from the manifest, paths from the machine.
func printMisePlan(out *lineWriter, m *plan.Mise) {
	if m == nil {
		return
	}
	if !m.HasChanges() {
		if len(m.Skipped) > 0 {
			out.printf("\nmise tools (mise): nothing to install; skipped (explicit backends): %s\n",
				termsafe.Escape(strings.Join(m.Skipped, ", ")))
		}
		return
	}
	out.printf("\nmise tools (mise), installed as your user with mise, without sudo, after the packages; " +
		"unpack asks a separate confirmation, or needs --allow-mise-install without a terminal, before running it:\n")
	out.printf("  %s\n", termsafe.Escape(m.Command.String()))
	if m.AfterInstall {
		out.printf("  mise: %s, after installing mise with the packages above\n", termsafe.Escape(m.Path))
	} else {
		out.printf("  mise: %s\n", termsafe.Escape(m.Path))
	}
	if m.ConfigShown != "" {
		out.printf("  mise writes the tools to %s (its global configuration), and downloads and installs them as your user.\n",
			termsafe.Escape(m.ConfigShown))
	}
	out.printf("  Run in your home directory, without your MISE_ environment variables.\n")
	if len(m.Skipped) > 0 {
		out.printf("  Skipped (explicit backends, not installed): %s\n", termsafe.Escape(strings.Join(m.Skipped, ", ")))
	}
}
