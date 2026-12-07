package cli

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/valise-dev/valise-cli/internal/packing"
	"github.com/valise-dev/valise-cli/internal/termsafe"
)

// This file holds what valise pack does with the [env_vars] and [folders]
// sections: the flags --no-env, --folders, --folder and --no-folders, and
// their rows in the review.

// envAndFolders is what pack read for [env_vars] and [folders].
type envAndFolders struct {
	vars    map[string]string
	home    string
	folders []packing.Folder
	notes   []packing.Note
}

// readEnvAndFolders reads the variables and folders of the user of deps
// as opts asks: --no-env reads no variable, --no-folders detects no
// folder, and each --folder NAME=PATH is added after those detected. A
// --folder that valise.toml would reject is an error.
func readEnvAndFolders(opts packOptions, deps dependencies) (envAndFolders, error) {
	getenv := deps.getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	read := envAndFolders{home: getenv("HOME")}
	for _, arg := range opts.folderArgs {
		f, err := packing.ParseFolder(arg, read.home)
		if err != nil {
			return envAndFolders{}, &failure{
				code: ExitError,
				err:  fmt.Errorf("--folder %s: %s; nothing was written", termsafe.String(arg), termsafe.Escape(err.Error())),
				hint: "use --folder NAME=PATH with an absolute path or one starting with ~, such as --folder code=~/code",
			}
		}
		read.folders = append(read.folders, f)
	}
	if !opts.noFolders {
		read.folders = append(packing.ReadFolders(deps.userFiles, read.home), read.folders...)
	}
	if !opts.noEnv {
		// Only the variables of the allowlist are taken from the
		// environment; ReadEnvVars checks it again.
		environ := map[string]string{}
		for _, name := range packing.KnownEnvVars {
			environ[name] = getenv(name)
		}
		read.vars, read.notes = packing.ReadEnvVars(deps.userFiles, packing.Env{
			Home: read.home, XDGConfigHome: getenv("XDG_CONFIG_HOME"), Shell: getenv("SHELL"), ZDotDir: getenv("ZDOTDIR"),
		}, environ)
	}
	return read, nil
}

// redactUser returns the user name whose env values --redact leaves out,
// or empty without --redact.
func redactUser(opts packOptions, deps dependencies) string {
	if !opts.redact || deps.userName == nil {
		return ""
	}
	return deps.userName()
}

// envFolderRow is a variable or a folder as the review shows it, escaped.
type envFolderRow struct {
	id      string
	section string
	label   string
}

// envOptionID and folderOptionID are the checklist ids of a variable and
// a folder: "@" and their path, which no tool id can be.
func envOptionID(name string) string    { return "@env_vars." + name }
func folderOptionID(name string) string { return "@folders." + name }

// envRows returns a row per variable, `EDITOR "vim"`, or `API_TOKEN
// ${secret:API_TOKEN}` for a secret written as its marker.
func envRows(vars []packing.EnvVar) []envFolderRow {
	rows := make([]envFolderRow, 0, len(vars))
	for _, v := range vars {
		label := termsafe.Escape(v.Name) + ` "` + termsafe.Escape(v.Value) + `"`
		if v.Secret != "" {
			label = termsafe.Escape(v.Name) + " " + termsafe.Escape(v.Value)
		}
		rows = append(rows, envFolderRow{id: envOptionID(v.Name), section: "env", label: label})
	}
	return rows
}

// folderRows returns a row per folder, `code "~/code"`.
func folderRows(folders []packing.Folder) []envFolderRow {
	rows := make([]envFolderRow, 0, len(folders))
	for _, f := range folders {
		label := termsafe.Escape(f.Name) + ` "` + termsafe.Escape(f.Path) + `"`
		rows = append(rows, envFolderRow{id: folderOptionID(f.Name), section: "folders", label: label})
	}
	return rows
}

// envFolderOptions returns the checklist options of the variables and
// folders of r: the variables checked, the folders detected unchecked
// unless checkFolders (--folders), those given with --folder checked.
func envFolderOptions(r packing.Result, checkFolders bool) []toolOption {
	var options []toolOption
	for _, row := range envRows(r.EnvVars) {
		options = append(options, toolOption{ID: row.id, Section: row.section, Label: row.label})
	}
	for i, row := range folderRows(r.Folders) {
		options = append(options, toolOption{
			ID: row.id, Section: row.section, Label: row.label, Off: r.Folders[i].Detected && !checkFolders,
		})
	}
	return options
}

// uncheckedEnvFolders returns the variables and folders of r whose
// options are not in kept.
func uncheckedEnvFolders(r packing.Result, kept []string) (vars, folders []string) {
	for _, v := range r.EnvVars {
		if !slices.Contains(kept, envOptionID(v.Name)) {
			vars = append(vars, v.Name)
		}
	}
	for _, f := range r.Folders {
		if !slices.Contains(kept, folderOptionID(f.Name)) {
			folders = append(folders, f.Name)
		}
	}
	return vars, folders
}

// detectedFolders returns the names of the folders of r that were
// detected rather than given with --folder.
func detectedFolders(r packing.Result) []string {
	var names []string
	for _, f := range r.Folders {
		if f.Detected {
			names = append(names, f.Name)
		}
	}
	return names
}

// printEnvAndFolders writes the variables and folders of r, then the
// folders found but not written (notWritten), with the reason.
func printEnvAndFolders(review *lineWriter, r packing.Result, notWritten []packing.Folder, reason string) {
	rows := slices.Concat(envRows(r.EnvVars), folderRows(r.Folders))
	extra := folderRows(notWritten)
	if len(rows)+len(extra) == 0 {
		return
	}
	width := 0
	for _, row := range slices.Concat(rows, extra) {
		width = max(width, utf8.RuneCountInString(row.section))
	}
	review.printf("\nEnvironment variables and folders:\n")
	for _, row := range rows {
		review.printf("  %-*s  %s\n", width, row.section, row.label)
	}
	for _, row := range extra {
		review.printf("  %-*s  %s  (%s)\n", width, row.section, row.label, reason)
	}
}

// uncheckedPaths returns the paths in valise.toml of the variables and
// folders names, such as env_vars.EDITOR and folders.code.
func uncheckedPaths(vars, folders []string) []string {
	var paths []string
	for _, v := range vars {
		paths = append(paths, packing.FieldPath("env_vars", v))
	}
	for _, f := range folders {
		paths = append(paths, packing.FieldPath("folders", f))
	}
	return paths
}

// envFolderSections returns the sections r writes of [folders] and
// [env_vars], in the order of the file.
func envFolderSections(r packing.Result) []string {
	var sections []string
	if len(r.Folders) > 0 {
		sections = append(sections, "[folders]")
	}
	if len(r.EnvVars) > 0 {
		sections = append(sections, "[env_vars]")
	}
	return sections
}

// joinFields joins paths for the review, escaped.
func joinFields(paths []string) string { return termsafe.Escape(strings.Join(paths, ", ")) }
