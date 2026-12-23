package misecfg

import "path"

// The environment variables that move mise's files, read by
// GlobalConfigPath and DataDir.
const (
	EnvGlobalConfigFile = "MISE_GLOBAL_CONFIG_FILE"
	EnvConfigDir        = "MISE_CONFIG_DIR"
	EnvDataDir          = "MISE_DATA_DIR"
	EnvXDGConfigHome    = "XDG_CONFIG_HOME"
	EnvXDGDataHome      = "XDG_DATA_HOME"
)

// EnvCeilingPaths lists the directories above which mise does not look for
// project configuration files (mise.toml, .tool-versions).
const EnvCeilingPaths = "MISE_CEILING_PATHS"

// GlobalConfigPath returns the path of the global mise configuration file
// as mise finds it, given env (such as os.Getenv) and home, the home
// directory of the user. The first of these wins:
//
//   - $MISE_GLOBAL_CONFIG_FILE;
//   - $MISE_CONFIG_DIR/config.toml;
//   - $XDG_CONFIG_HOME/mise/config.toml;
//   - ~/.config/mise/config.toml.
//
// Empty and relative values of the variables are ignored, as mise and the
// XDG base directory specification do. The result is clean; it is empty
// when no candidate is absolute (home is empty or relative and no
// variable is set).
func GlobalConfigPath(env func(string) string, home string) string {
	if file := absolute(env(EnvGlobalConfigFile)); file != "" {
		return file
	}
	if dir := absolute(env(EnvConfigDir)); dir != "" {
		return path.Join(dir, "config.toml")
	}
	if dir := base(env, EnvXDGConfigHome, home, ".config"); dir != "" {
		return path.Join(dir, "mise", "config.toml")
	}
	return ""
}

// DataDir returns mise's data directory, which holds installs/ and shims/,
// given env (such as os.Getenv) and home, the home directory of the user.
// The first of these wins:
//
//   - $MISE_DATA_DIR;
//   - $XDG_DATA_HOME/mise;
//   - ~/.local/share/mise.
//
// Empty and relative values are ignored, as in GlobalConfigPath. The
// result is clean, or empty when no candidate is absolute.
func DataDir(env func(string) string, home string) string {
	if dir := absolute(env(EnvDataDir)); dir != "" {
		return dir
	}
	if dir := base(env, EnvXDGDataHome, home, ".local/share"); dir != "" {
		return path.Join(dir, "mise")
	}
	return ""
}

// InstallsDir returns the directory under dataDir where mise installs the
// versions of tool: <data dir>/installs/<tool>.
func InstallsDir(dataDir, tool string) string {
	return path.Join(dataDir, "installs", tool)
}

// ShimsDir returns the directory of mise's shims under dataDir.
func ShimsDir(dataDir string) string {
	return path.Join(dataDir, "shims")
}

// base returns the XDG base directory named by the variable xdg, or
// home/fallback when it is unset or relative, or empty when neither is
// absolute.
func base(env func(string) string, xdg, home, fallback string) string {
	if dir := absolute(env(xdg)); dir != "" {
		return dir
	}
	if home := absolute(home); home != "" {
		return path.Join(home, fallback)
	}
	return ""
}

// absolute returns p cleaned when it is an absolute path, else empty.
func absolute(p string) string {
	if !path.IsAbs(p) {
		return ""
	}
	return path.Clean(p)
}
