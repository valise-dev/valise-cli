package misecfg

import "testing"

// envOf returns a lookup function over kv, pairs of names and values.
func envOf(kv ...string) func(string) string {
	vars := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		vars[kv[i]] = kv[i+1]
	}
	return func(name string) string { return vars[name] }
}

func TestGlobalConfigPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		env  func(string) string
		home string
		want string
	}{
		{"default", envOf(), "/home/me", "/home/me/.config/mise/config.toml"},
		{"home is cleaned", envOf(), "/home/me/", "/home/me/.config/mise/config.toml"},
		{"xdg config home", envOf(EnvXDGConfigHome, "/xdg"), "/home/me", "/xdg/mise/config.toml"},
		{"config dir wins over xdg", envOf(EnvConfigDir, "/cfg/mise", EnvXDGConfigHome, "/xdg"), "/home/me", "/cfg/mise/config.toml"},
		{"global file wins over everything", envOf(EnvGlobalConfigFile, "/etc/../g.toml", EnvConfigDir, "/cfg", EnvXDGConfigHome, "/xdg"),
			"/home/me", "/g.toml"},
		{"relative global file is ignored", envOf(EnvGlobalConfigFile, "g.toml", EnvConfigDir, "/cfg"), "/home/me", "/cfg/config.toml"},
		{"relative config dir is ignored", envOf(EnvConfigDir, "cfg", EnvXDGConfigHome, "/xdg"), "/home/me", "/xdg/mise/config.toml"},
		{"relative xdg is ignored", envOf(EnvXDGConfigHome, "xdg"), "/home/me", "/home/me/.config/mise/config.toml"},
		{"tilde is not expanded", envOf(EnvXDGConfigHome, "~/xdg"), "/home/me", "/home/me/.config/mise/config.toml"},
		{"no home", envOf(), "", ""},
		{"relative home", envOf(), "home/me", ""},
		{"no home but a variable", envOf(EnvXDGConfigHome, "/xdg"), "", "/xdg/mise/config.toml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := GlobalConfigPath(tt.env, tt.home); got != tt.want {
				t.Errorf("GlobalConfigPath() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDataDir(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		env  func(string) string
		home string
		want string
	}{
		{"default", envOf(), "/home/me", "/home/me/.local/share/mise"},
		{"xdg data home", envOf(EnvXDGDataHome, "/xdg/data/"), "/home/me", "/xdg/data/mise"},
		{"data dir wins", envOf(EnvDataDir, "/opt/mise", EnvXDGDataHome, "/xdg"), "/home/me", "/opt/mise"},
		{"relative data dir is ignored", envOf(EnvDataDir, "mise", EnvXDGDataHome, "/xdg"), "/home/me", "/xdg/mise"},
		{"relative xdg is ignored", envOf(EnvXDGDataHome, "data"), "/home/me", "/home/me/.local/share/mise"},
		{"no home", envOf(), "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := DataDir(tt.env, tt.home); got != tt.want {
				t.Errorf("DataDir() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestInstallsAndShimsDir(t *testing.T) {
	t.Parallel()
	if got := InstallsDir("/d/mise", "node"); got != "/d/mise/installs/node" {
		t.Errorf("InstallsDir() = %q", got)
	}
	if got := ShimsDir("/d/mise"); got != "/d/mise/shims" {
		t.Errorf("ShimsDir() = %q", got)
	}
}
