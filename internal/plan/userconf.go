package plan

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// Configure adds to pl the configuration of the user's account that m
// asks for, planned for the user and the machine of ctx, which machine
// reads, finder looking for the git program that clones the dotfiles and
// mise finding the mise program: the login shell of [shell] (a step run
// as root, after the packages of pl, which must be built first), the
// tools of [mise], then, in the order unpack applies them, the dotfiles
// of [dotfiles], the folders of [folders], the valise block of the rc
// file for [env_vars] (with the line that activates mise when [mise] has
// tools) and the values of [git].
// When [shell] is planned (the login shell of the account is known, from
// /etc/passwd, or the one it changes to), the rc file is the one of that
// shell; otherwise the one of $SHELL.
//
// Folders, env_vars and git are planned against the files as the
// dotfiles leave them (userconf.Dotfiles.Overlay): the rc file or the git
// configuration a dotfile links or copies is the one valise then edits.
// When the dotfiles are cloned first, they are planned against the files
// as they are, and unpack plans them again after the clone (see
// ConfigureAfterClone).
//
// The tools of [mise] that pl.WithoutPresent was told are installed are
// left out, in Mise.Installed, unless the dotfiles write the global mise
// configuration they were found in; the line that activates mise stays.
//
// It returns the plan and the problems found, each with the path of its
// section or entry, such as "folders.code", "env_vars" or
// "shell.default". Nothing is read when m has none of these sections.
func Configure(pl Plan, m *manifest.Manifest, ctx userconf.Context, machine userconf.DotfilesMachine,
	finder userconf.ProgramFinder, mise MiseFinder,
) (Plan, manifest.Issues) {
	var issues manifest.Issues
	shell, problems := planShell(m.Shell, pl, ctx, machine)
	pl.Shell = shell
	issues = append(issues, problems...)
	pl.Mise, problems = planMise(m, pl, ctx, mise)
	issues = append(issues, problems...)
	pl, problems = configureFiles(pl, m, ctx, machine, finder)
	return pl, append(issues, problems...)
}

// ConfigureAfterClone plans again, after the clone of the dotfiles, the
// sections of pl that depend on the files of the account: dotfiles,
// folders, env_vars and git, as Configure does, and which [mise] tools are
// left out. The login shell and the mise program are not planned again: the
// rc file is still the one of pl.Shell.
func ConfigureAfterClone(pl Plan, m *manifest.Manifest, ctx userconf.Context, machine userconf.DotfilesMachine,
	finder userconf.ProgramFinder,
) (Plan, manifest.Issues) {
	pl.Dotfiles, pl.Folders, pl.Env, pl.Git = nil, nil, nil, nil
	return configureFiles(pl, m, ctx, machine, finder)
}

// configureFiles plans dotfiles, folders, env_vars and git into pl, and
// leaves out of pl.Mise the tools installed already.
func configureFiles(pl Plan, m *manifest.Manifest, ctx userconf.Context, machine userconf.DotfilesMachine,
	finder userconf.ProgramFinder,
) (Plan, manifest.Issues) {
	var issues manifest.Issues
	var files userconf.Machine = machine
	if m.Dotfiles != nil {
		d, problems := userconf.PlanDotfiles(*m.Dotfiles, ctx, machine)
		issues = append(issues, problems...)
		issues = append(issues, d.PlanClone(finder, gitPackage(pl))...)
		pl.Dotfiles = d
		files = d.Overlay(machine, ctx.UID)
	}
	installed := pl.miseInstalled
	if pl.Mise != nil && pl.Dotfiles.Writes(pl.Mise.ConfigFile, ctx.Home) {
		// They were found with the configuration of before the dotfiles.
		installed = nil
	}
	pl.Mise = pl.Mise.withoutInstalled(installed)
	if len(m.Folders) > 0 {
		folders, problems := userconf.PlanFolders(m.Folders, ctx, files)
		pl.Folders = folders
		issues = append(issues, problems...)
	}
	misePath := ""
	if pl.Mise.Activates() {
		misePath = pl.Mise.Path
	}
	if len(m.EnvVars) > 0 || misePath != "" {
		envCtx := ctx
		if pl.Shell != nil {
			// The login shell of the account, as it will be: $SHELL may
			// still name the shell of before the last unpack.
			envCtx.Rc.Shell = pl.Shell.Path
		}
		env, problems := userconf.PlanEnv(m.EnvVars, misePath, envCtx, files)
		pl.Env = env
		issues = append(issues, problems...)
		if env != nil && env.Target == "" && problems.HasErrors() {
			issues = append(issues, linkedOutsideHome(pl.Dotfiles, env.File, envCtx.Rc.Home, "env_vars")...)
		}
	}
	if m.Git != nil {
		git, problems := userconf.PlanGit(*m.Git, ctx, files)
		pl.Git = git
		issues = append(issues, problems...)
		if git != nil && git.Target == "" && problems.HasErrors() {
			issues = append(issues, linkedOutsideHome(pl.Dotfiles, git.File, ctx.Home, "git")...)
		}
	}
	return pl, issues
}

// gitPackage returns what pl does with the package of the tool git.
func gitPackage(pl Plan) userconf.GitPackage {
	pkg := userconf.GitPackage{Planned: installsTool(pl.Packages, "git")}
	if installed, ok := pl.installedTool("git"); ok {
		pkg.Installed = fmt.Sprintf("%s (%s)", installed.Name, installed.Version)
	}
	return pkg
}

// installsTool reports whether packages install the tool id.
func installsTool(packages []Package, id string) bool {
	return slices.ContainsFunc(packages, func(p Package) bool { return p.ToolID == id })
}

// linkedOutsideHome explains, with a warning at section, why the file of
// section (the rc file or the git configuration, under home) cannot be
// written when d links it, in symlink mode, from a tree outside the home
// directory: valise writes only inside the home directory. It returns
// nothing in any other case.
func linkedOutsideHome(d *userconf.Dotfiles, file, home, section string) manifest.Issues {
	if d == nil || d.Mode != manifest.DotfilesSymlink || d.Root == "" || d.Home == "" ||
		d.Root == d.Home || strings.HasPrefix(d.Root, d.Home+"/") || file == "" || home == "" {
		return nil
	}
	rel, ok := strings.CutPrefix(path.Clean(file), path.Clean(home)+"/")
	if !ok {
		return nil
	}
	for _, it := range d.Items {
		if it.Rel == rel {
			return manifest.Issues{{
				Severity: manifest.Warning, Path: section,
				Message: it.Shown + " is linked to the dotfiles source " + d.Shown + ", outside your home directory, " +
					"where valise does not write: set [dotfiles] mode = \"copy\", or use a source inside your home directory",
			}}
		}
	}
	return nil
}
