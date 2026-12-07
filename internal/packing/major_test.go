package packing

import (
	"testing"

	"github.com/valise-dev/valise-cli/internal/platform"
)

func TestMajorOf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		manager platform.ManagerName
		version string
		want    string
	}{
		{platform.ManagerAPT, "20.19.2+dfsg-1+deb13u3", "20"},
		{platform.ManagerAPT, "1:22.11.0-1nodesource1", "22"},
		{platform.ManagerAPT, "16+278", "16"},
		{platform.ManagerAPT, "16", "16"},
		{platform.ManagerAPT, "0.9-1", "0"},
		{platform.ManagerAPT, "016.1-1", ""},
		{platform.ManagerAPT, "9a-1", ""},
		{platform.ManagerAPT, "", ""},
		{platform.ManagerAPT, "not a version", ""},
		{platform.ManagerDNF, "1:22.11.0-1.fc45", "22"},
		{platform.ManagerDNF, "22.11.0", ""}, // rpm always prints a release
		{platform.ManagerPacman, "23.5.0-1", "23"},
		{platform.ManagerPacman, "2:1.0~rc1-1", "1"},
		{platform.ManagerBrew, "16.4_1", "16"},
		{platform.ManagerBrew, "22", "22"},
		{platform.ManagerBrew, "latest", ""},
		{platform.ManagerYum, "22.1-1", ""},
	}
	for _, tt := range tests {
		if got := majorOf(tt.version, tt.manager); got != tt.want {
			t.Errorf("majorOf(%q, %s) = %q, want %q", tt.version, tt.manager, got, tt.want)
		}
	}
}
