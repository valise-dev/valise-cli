package catalog_test

import (
	"testing"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// TestPackageIndexEmbedded maps the packages of the embedded catalog back
// to their tools, including distribution substitutions and versioned
// package names.
func TestPackageIndexEmbedded(t *testing.T) {
	t.Parallel()
	c := embeddedCatalog(t)
	tests := []struct {
		manager platform.ManagerName
		os      string
		name    string
		cask    bool
		want    catalog.PackageMatch
		found   bool
	}{
		{platform.ManagerAPT, platform.OSLinux, "jq", false, catalog.PackageMatch{ToolID: "jq"}, true},
		{platform.ManagerAPT, platform.OSLinux, "golang-go", false, catalog.PackageMatch{ToolID: "go"}, true},
		{platform.ManagerAPT, platform.OSLinux, "python3", false, catalog.PackageMatch{ToolID: "python"}, true},
		{platform.ManagerAPT, platform.OSLinux, "redis-server", false, catalog.PackageMatch{ToolID: "redis"}, true},
		{platform.ManagerAPT, platform.OSLinux, "docker-ce", false, catalog.PackageMatch{ToolID: "docker"}, true},
		{platform.ManagerAPT, platform.OSLinux, "docker.io", false, catalog.PackageMatch{ToolID: "docker"}, true},
		{platform.ManagerAPT, platform.OSLinux, "postgresql", false, catalog.PackageMatch{ToolID: "postgresql"}, true},
		{platform.ManagerAPT, platform.OSLinux, "postgresql-16", false, catalog.PackageMatch{ToolID: "postgresql", Major: "16"}, true},
		{platform.ManagerAPT, platform.OSLinux, "postgresql-016", false, catalog.PackageMatch{}, false},
		{platform.ManagerAPT, platform.OSLinux, "postgresql-client-16", false, catalog.PackageMatch{}, false},
		{platform.ManagerAPT, platform.OSLinux, "nodejs", false, catalog.PackageMatch{ToolID: "node"}, true},
		{platform.ManagerAPT, platform.OSLinux, "build-essential", false, catalog.PackageMatch{ToolID: "build-essential"}, true},
		{platform.ManagerAPT, platform.OSLinux, "code", false, catalog.PackageMatch{ToolID: "vscode"}, true},
		{platform.ManagerAPT, platform.OSLinux, "libc6", false, catalog.PackageMatch{}, false},
		{platform.ManagerAPT, platform.OSLinux, "mise", false, catalog.PackageMatch{ToolID: "mise"}, true},
		{platform.ManagerPacman, platform.OSLinux, "mise", false, catalog.PackageMatch{ToolID: "mise"}, true},
		{platform.ManagerBrew, platform.OSDarwin, "mise", false, catalog.PackageMatch{ToolID: "mise"}, true},
		{platform.ManagerDNF, platform.OSLinux, "mise", false, catalog.PackageMatch{}, false},
		{platform.ManagerDNF, platform.OSLinux, "valkey", false, catalog.PackageMatch{ToolID: "redis"}, true},
		{platform.ManagerDNF, platform.OSLinux, "moby-engine", false, catalog.PackageMatch{ToolID: "docker"}, true},
		{platform.ManagerDNF, platform.OSLinux, "wget2-wget", false, catalog.PackageMatch{ToolID: "wget"}, true},
		{platform.ManagerDNF, platform.OSLinux, "golang", false, catalog.PackageMatch{ToolID: "go"}, true},
		{platform.ManagerDNF, platform.OSLinux, "nodejs22-bin", false, catalog.PackageMatch{ToolID: "node", Major: "22"}, true},
		{platform.ManagerDNF, platform.OSLinux, "nodejs", false, catalog.PackageMatch{ToolID: "node"}, true},
		{platform.ManagerDNF, platform.OSLinux, "postgresql-server", false, catalog.PackageMatch{ToolID: "postgresql"}, true},
		{platform.ManagerDNF, platform.OSLinux, "build-essential", false, catalog.PackageMatch{}, false},
		{platform.ManagerDNF, platform.OSLinux, "code", false, catalog.PackageMatch{}, false},
		{platform.ManagerPacman, platform.OSLinux, "base-devel", false, catalog.PackageMatch{ToolID: "build-essential"}, true},
		{platform.ManagerPacman, platform.OSLinux, "github-cli", false, catalog.PackageMatch{ToolID: "gh"}, true},
		{platform.ManagerPacman, platform.OSLinux, "python", false, catalog.PackageMatch{ToolID: "python"}, true},
		{platform.ManagerPacman, platform.OSLinux, "valkey", false, catalog.PackageMatch{ToolID: "redis"}, true},
		{platform.ManagerPacman, platform.OSLinux, "go", false, catalog.PackageMatch{ToolID: "go"}, true},
		{platform.ManagerBrew, platform.OSDarwin, "node@22", false, catalog.PackageMatch{ToolID: "node", Major: "22"}, true},
		{platform.ManagerBrew, platform.OSDarwin, "node", false, catalog.PackageMatch{ToolID: "node"}, true},
		{platform.ManagerBrew, platform.OSDarwin, "postgresql@18", false, catalog.PackageMatch{ToolID: "postgresql"}, true},
		{platform.ManagerBrew, platform.OSDarwin, "postgresql@16", false, catalog.PackageMatch{ToolID: "postgresql", Major: "16"}, true},
		{platform.ManagerBrew, platform.OSDarwin, "python@3.13", false, catalog.PackageMatch{ToolID: "python"}, true},
		{platform.ManagerBrew, platform.OSDarwin, "docker-desktop", true, catalog.PackageMatch{ToolID: "docker"}, true},
		{platform.ManagerBrew, platform.OSDarwin, "docker-desktop", false, catalog.PackageMatch{}, false},
		{platform.ManagerBrew, platform.OSDarwin, "visual-studio-code", true, catalog.PackageMatch{ToolID: "vscode"}, true},
		{platform.ManagerAPT, platform.OSLinux, "tree", false, catalog.PackageMatch{ToolID: "tree"}, true},
		{platform.ManagerAPT, platform.OSLinux, "unzip", false, catalog.PackageMatch{ToolID: "unzip"}, true},
		{platform.ManagerAPT, platform.OSLinux, "poppler-utils", false, catalog.PackageMatch{ToolID: "poppler"}, true},
		{platform.ManagerAPT, platform.OSLinux, "tesseract-ocr", false, catalog.PackageMatch{ToolID: "tesseract"}, true},
		{platform.ManagerAPT, platform.OSLinux, "tesseract-ocr-spa", false, catalog.PackageMatch{ToolID: "tesseract-spa"}, true},
		{platform.ManagerAPT, platform.OSLinux, "tesseract-ocr-fra", false, catalog.PackageMatch{}, false},
		{platform.ManagerDNF, platform.OSLinux, "poppler-utils", false, catalog.PackageMatch{ToolID: "poppler"}, true},
		{platform.ManagerDNF, platform.OSLinux, "tesseract", false, catalog.PackageMatch{ToolID: "tesseract"}, true},
		{platform.ManagerDNF, platform.OSLinux, "tesseract-langpack-spa", false, catalog.PackageMatch{ToolID: "tesseract-spa"}, true},
		{platform.ManagerPacman, platform.OSLinux, "poppler", false, catalog.PackageMatch{ToolID: "poppler"}, true},
		{platform.ManagerPacman, platform.OSLinux, "tesseract-data-spa", false, catalog.PackageMatch{ToolID: "tesseract-spa"}, true},
		{platform.ManagerBrew, platform.OSDarwin, "poppler", false, catalog.PackageMatch{ToolID: "poppler"}, true},
		{platform.ManagerBrew, platform.OSDarwin, "tesseract-lang", false, catalog.PackageMatch{ToolID: "tesseract-spa"}, true},
		// Casks are restricted to darwin.
		{platform.ManagerBrew, platform.OSLinux, "visual-studio-code", true, catalog.PackageMatch{}, false},
	}
	for _, tt := range tests {
		t.Run(string(tt.manager)+"/"+tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := c.PackageIndex(tt.manager, tt.os).Lookup(tt.name, tt.cask)
			if ok != tt.found || got != tt.want {
				t.Errorf("Lookup(%q, %t) = %+v, %t; want %+v, %t", tt.name, tt.cask, got, ok, tt.want, tt.found)
			}
		})
	}
}

// TestPackageIndexAmbiguous checks the deterministic choice when several
// tools install a package of the same name.
func TestPackageIndexAmbiguous(t *testing.T) {
	t.Parallel()
	c := &catalog.Catalog{Tools: map[string]catalog.Tool{
		"zeta":  {ID: "zeta", APT: &catalog.APTPackage{Package: "shared"}},
		"alpha": {ID: "alpha", APT: &catalog.APTPackage{Package: "shared"}},
		// A versioned template that also matches "tool-1".
		"beta":  {ID: "beta", APT: &catalog.APTPackage{Package: "beta", Versioned: "tool-{major}"}},
		"gamma": {ID: "gamma", APT: &catalog.APTPackage{Package: "tool-1"}},
		"aaa":   {ID: "aaa", APT: &catalog.APTPackage{Package: "aaa", Versioned: "tool-{major}"}},
	}}
	ix := c.PackageIndex(platform.ManagerAPT, platform.OSLinux)
	tests := []struct {
		name string
		want catalog.PackageMatch
	}{
		{"shared", catalog.PackageMatch{ToolID: "alpha"}},
		{"tool-1", catalog.PackageMatch{ToolID: "gamma"}},
		{"tool-2", catalog.PackageMatch{ToolID: "aaa", Major: "2"}},
	}
	for _, tt := range tests {
		if got, ok := ix.Lookup(tt.name, false); !ok || got != tt.want {
			t.Errorf("Lookup(%q) = %+v, %t; want %+v", tt.name, got, ok, tt.want)
		}
	}
}
