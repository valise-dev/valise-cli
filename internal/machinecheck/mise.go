package machinecheck

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/misecfg"
)

// MiseFiles reads the files of mise for check: its global configuration
// and the names in its installs directory. It only reads, and never runs
// mise.
type MiseFiles interface {
	// ReadFile returns the content of the regular file at the absolute
	// path file; found is false when it does not exist.
	ReadFile(file string) (data []byte, found bool, err error)
	// ReadDirNames returns the names of the entries of the directory at
	// the absolute path dir, sorted; found is false when it does not
	// exist.
	ReadDirNames(dir string) (names []string, found bool, err error)
}

// MisePaths are where mise keeps its files for the user running check, as
// misecfg.GlobalConfigPath and misecfg.DataDir find them. An empty path is
// not known.
type MisePaths struct {
	// Config is the global configuration file.
	Config string
	// DataDir holds installs/ and shims/.
	DataDir string
}

// ErrMisePathsUnknown is the error of MiseState when the files of mise
// cannot be found: $HOME is not an absolute path.
var ErrMisePathsUnknown = errors.New("the mise config and data directory are not known: $HOME is not an absolute path")

// errNoMiseFiles is the error of MiseState when there is no MiseFiles to
// read them with.
var errNoMiseFiles = errors.New("the mise files cannot be read")

// MiseState is what InspectMise read from the files of mise.
type MiseState struct {
	Paths MisePaths
	// Err is why the global configuration could not be read, or why the
	// files of mise cannot be found. When set, the [mise] tools are not
	// compared.
	Err error
	// ConfigFound is true when the global configuration file exists.
	ConfigFound bool
	// Config holds the entries of the [tools] of the global
	// configuration, by name.
	Config map[string]misecfg.Tool
	// Installs holds, for each [mise] tool whose installs directory
	// exists, the names of its entries: the versions installed and the
	// aliases mise keeps next to them.
	Installs map[string][]string
	// InstallErrs holds why the installs directory of a tool could not be
	// read.
	InstallErrs map[string]error
}

// InspectMise reads from files what Compare needs for the [mise] tools of
// e: the [tools] of the global mise configuration at paths.Config and the
// names in <paths.DataDir>/installs/<tool> for each tool. It reads nothing
// when e has no [mise] tool.
func InspectMise(e Expected, paths MisePaths, files MiseFiles) MiseState {
	s := MiseState{Paths: paths}
	if len(e.Mise) == 0 {
		return s
	}
	switch {
	case paths.Config == "" || paths.DataDir == "":
		s.Err = ErrMisePathsUnknown
		return s
	case files == nil:
		s.Err = errNoMiseFiles
		return s
	}
	data, found, err := files.ReadFile(paths.Config)
	if err != nil {
		s.Err = fmt.Errorf("read %s: %w", paths.Config, err)
		return s
	}
	s.ConfigFound = found
	if found {
		tools, err := misecfg.ParseTools(data)
		if err != nil {
			s.Err = fmt.Errorf("%s: %w", paths.Config, err)
			return s
		}
		s.Config = make(map[string]misecfg.Tool, len(tools))
		for _, t := range tools {
			s.Config[t.Name] = t
		}
	}
	s.Installs, s.InstallErrs = map[string][]string{}, map[string]error{}
	for _, t := range e.Mise {
		dir := misecfg.InstallsDir(paths.DataDir, t.Name)
		names, found, err := files.ReadDirNames(dir)
		switch {
		case err != nil:
			s.InstallErrs[t.Name] = fmt.Errorf("read %s: %w", dir, err)
		case found:
			s.Installs[t.Name] = names
		}
	}
	return s
}

// MiseStatus is the result of comparing one [mise] tool.
type MiseStatus int

// Results of comparing a [mise] tool. MiseMissing and MiseNotInConfig make
// the machine differ from the file.
const (
	// MiseOK means a version that satisfies the one asked for is
	// installed, and the global configuration asks for the same version.
	MiseOK MiseStatus = iota
	// MiseMissing means no version that satisfies the one asked for is
	// installed.
	MiseMissing
	// MiseNotInConfig means a version is installed, but the global
	// configuration does not have the tool, or asks for another version.
	MiseNotInConfig
	// MiseUnknown means the files of mise could not be read.
	MiseUnknown
)

// MiseResult is the result of comparing one [mise] tool.
type MiseResult struct {
	Tool   manifest.MiseTool
	Status MiseStatus
	// Installed is the highest installed version that satisfies the one
	// asked for, when there is one.
	Installed string
	// InConfig is true when the global configuration has the tool, and
	// Configured is then the version it asks for, empty when it has none
	// valise can read.
	InConfig   bool
	Configured string
	// Err is why the installs of the tool could not be read, when Status
	// is MiseUnknown and the configuration could be read.
	Err error
	// Via is where the tool was found installed without mise, when Status
	// is MiseMissing; the zero value when it was not.
	Via FoundVia
}

// compareMise compares the [mise] tools of e with s, and with where the
// tools missing in mise were found installed without it, via.
func compareMise(e Expected, s MiseState, via map[string][]Install) []MiseResult {
	results := make([]MiseResult, 0, len(e.Mise))
	for _, t := range e.Mise {
		res := MiseResult{Tool: t}
		if cfg, ok := s.Config[t.Name]; ok {
			res.InConfig, res.Configured = true, cfg.Version
		}
		installed, found := misecfg.Match(t.Version, s.Installs[t.Name])
		switch {
		case s.Err != nil:
			res.Status = MiseUnknown
		case s.InstallErrs[t.Name] != nil:
			res.Status, res.Err = MiseUnknown, s.InstallErrs[t.Name]
		case !found:
			res.Status, res.Via = MiseMissing, firstVia(via[t.Name])
		case !res.InConfig || res.Configured != t.Version:
			res.Status, res.Installed = MiseNotInConfig, installed
		default:
			res.Status, res.Installed = MiseOK, installed
		}
		results = append(results, res)
	}
	return results
}

// MiseDifferences counts the [mise] tools that are missing or not in the
// global mise configuration.
func (r Report) MiseDifferences() int {
	n := 0
	for _, m := range r.Mise {
		if m.Status == MiseMissing || m.Status == MiseNotInConfig {
			n++
		}
	}
	return n
}

// managedByMise reports whether the command of t, found at commandPath,
// comes from mise: it is under the installs or shims directory of
// dataDir, and the [mise] tools mise declare the tool, by its id or by its
// command.
func managedByMise(t Tool, commandPath string, mise []manifest.MiseTool, dataDir string) bool {
	if dataDir == "" || !path.IsAbs(commandPath) {
		return false
	}
	p := path.Clean(commandPath)
	under := strings.HasPrefix(p, path.Join(dataDir, "installs")+"/") || strings.HasPrefix(p, misecfg.ShimsDir(dataDir)+"/")
	return under && slices.ContainsFunc(mise, func(m manifest.MiseTool) bool {
		return m.Name == t.ID || (t.Command != "" && m.Name == t.Command)
	})
}
