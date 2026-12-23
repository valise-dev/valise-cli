package catalogfile

import (
	"io/fs"
	"slices"
	"strings"
	"testing"

	catalogdata "github.com/valise-dev/valise-cli/catalog"
	"github.com/valise-dev/valise-cli/internal/platform"
)

// v01Tools is the initial tool list of the catalog spec (v0.1).
var v01Tools = []string{
	"git", "curl", "wget", "jq", "ripgrep", "fzf", "tmux", "htop", "zsh", "fish",
	"build-essential", "python", "node", "postgresql", "redis", "nginx", "docker", "gh", "vscode",
}

// TestEmbeddedCatalog validates the catalog shipped in the binary.
func TestEmbeddedCatalog(t *testing.T) {
	t.Parallel()
	c, err := Load(catalogdata.FS())
	if err != nil {
		t.Fatalf("embedded catalog is invalid:\n%v", err)
	}

	for _, id := range v01Tools {
		if _, ok := c.Tool(id); !ok {
			t.Errorf("tool %q is missing", id)
		}
	}
	for _, id := range c.ToolIDs() {
		tool, _ := c.Tool(id)
		if !tool.Supports(platform.ManagerAPT, platform.OSLinux) {
			t.Errorf("tool %q has no apt section; every v0.1 tool installs on Debian and Ubuntu", id)
		}
		if tool.APT != nil && tool.APT.Repo != "" {
			if _, ok := c.Repo(tool.APT.Repo); !ok {
				t.Errorf("tool %q references missing repository %q", id, tool.APT.Repo)
			}
		}
	}
	if _, ok := c.Tool("mise"); !ok {
		t.Error(`tool "mise" is missing; [mise] needs it`)
	}
	for _, id := range []string{"pgdg", "nodesource", "docker", "github-cli", "microsoft", "mise"} {
		if _, ok := c.Repo(id); !ok {
			t.Errorf("repository %q is missing", id)
		}
	}
	if got, want := c.EnvIDs(), []string{"go", "node", "python"}; !slices.Equal(got, want) {
		t.Errorf("EnvIDs() = %q, want %q", got, want)
	}
	if n := len(c.MiseNames()); n < 100 {
		t.Errorf("mise-names.txt lists %d names, want about 100", n)
	}
	commands := c.MiseCommands()
	for cmd, name := range map[string]string{"rg": "ripgrep", "gh": "github-cli", "tofu": "opentofu", "terraform": "terraform"} {
		if commands[cmd] != name {
			t.Errorf("MiseCommands()[%q] = %q, want %q", cmd, commands[cmd], name)
		}
	}
	for _, runtime := range []string{"mise", "node", "python", "go", "ruby", "java", "rust"} {
		if _, ok := commands[runtime]; ok {
			t.Errorf("mise-names.txt lists %q; runtimes and mise itself are read from their managers", runtime)
		}
	}
}

// TestEmbeddedCatalogHTTPS fails if any embedded file mentions an http://
// URL, even in a comment.
func TestEmbeddedCatalogHTTPS(t *testing.T) {
	t.Parallel()
	fsys := catalogdata.FS()
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		if strings.Contains(strings.ToLower(string(data)), "http://") {
			t.Errorf("%s contains http://; use https://", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
