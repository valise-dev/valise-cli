package plan

import (
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// Configure adds to pl the configuration of the user's account that m
// asks for, planned for the user and the machine of ctx, which machine
// reads: the login shell of [shell] (a step run as root, after the
// packages of pl, which must be built first), the folders of [folders],
// the valise block of the rc file for [env_vars] and the values of [git].
// When [shell] is planned (the login shell of the account is known, from
// /etc/passwd, or the one it changes to), the rc file is the one of that
// shell; otherwise the one of $SHELL.
// It returns the plan and the problems found, each with the path of its
// section or entry, such as "folders.code", "env_vars" or
// "shell.default". Nothing is read when m has none of these sections.
func Configure(pl Plan, m *manifest.Manifest, ctx userconf.Context, machine userconf.Machine) (Plan, manifest.Issues) {
	var issues manifest.Issues
	shell, problems := planShell(m.Shell, pl.Packages, ctx, machine)
	pl.Shell = shell
	issues = append(issues, problems...)
	if len(m.Folders) > 0 {
		folders, problems := userconf.PlanFolders(m.Folders, ctx, machine)
		pl.Folders = folders
		issues = append(issues, problems...)
	}
	if len(m.EnvVars) > 0 {
		envCtx := ctx
		if shell != nil {
			// The login shell of the account, as it will be: $SHELL may
			// still name the shell of before the last unpack.
			envCtx.Rc.Shell = shell.Path
		}
		env, problems := userconf.PlanEnv(m.EnvVars, envCtx, machine)
		pl.Env = env
		issues = append(issues, problems...)
	}
	if m.Git != nil {
		git, problems := userconf.PlanGit(*m.Git, ctx, machine)
		pl.Git = git
		issues = append(issues, problems...)
	}
	return pl, issues
}
