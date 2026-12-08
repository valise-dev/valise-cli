package plan

import (
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/userconf"
)

// Configure adds to pl the configuration of the user's account that m
// asks for: the folders of [folders] and the valise block of the rc file
// for [env_vars], planned for the user and the machine of ctx, which
// machine reads. It returns the plan and the problems found, each with
// the path of its section or entry, such as "folders.code" or "env_vars".
// Nothing is read when m has neither section.
func Configure(pl Plan, m *manifest.Manifest, ctx userconf.Context, machine userconf.Machine) (Plan, manifest.Issues) {
	var issues manifest.Issues
	if len(m.Folders) > 0 {
		folders, problems := userconf.PlanFolders(m.Folders, ctx, machine)
		pl.Folders = folders
		issues = append(issues, problems...)
	}
	if len(m.EnvVars) > 0 {
		env, problems := userconf.PlanEnv(m.EnvVars, ctx, machine)
		pl.Env = env
		issues = append(issues, problems...)
	}
	return pl, issues
}
