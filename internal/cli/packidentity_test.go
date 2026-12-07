package cli

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/valise-dev/valise-cli/internal/packing"
)

// fakeToken is a fake GitHub token, built so that secret scanners do not
// flag this file.
var fakeToken = "ghp_" + strings.Repeat("a1B2", 9)

// identityDeps are packDeps for a user with a shell, a global git
// configuration with an include and a dotfiles clone whose origin holds
// credentials.
func identityDeps(gitconfig string) dependencies {
	deps := packDeps(trixieSystemd, packMachine)
	env := map[string]string{"HOME": "/home/jane", "SHELL": "/bin/bash"}
	deps.getenv = func(k string) string { return env[k] }
	deps.userName = func() string { return "jane" }
	deps.userFiles = fstest.MapFS{
		"home/jane/.gitconfig": &fstest.MapFile{Data: []byte(gitconfig)},
		"home/jane/.dotfiles/.git/config": &fstest.MapFile{Data: []byte(
			"[remote \"origin\"]\n\turl = https://jane:" + fakeToken + "@example.com/jane/dotfiles.git\n")},
	}
	return deps
}

const janeGitconfig = "[include]\n\tpath = ~/.gitconfig.local\n" +
	"[user]\n\tname = Jane Doe\n\temail = jane@example.com\n[init]\n\tdefaultBranch = main\n"

func TestPackIdentity(t *testing.T) {
	t.Parallel()
	const identity = "\n[shell]\ndefault = \"bash\"\n\n[git]\nname = \"Jane Doe\"\nemail = \"jane@example.com\"\ndefault_branch = \"main\"\n"
	const dotfiles = "\n[dotfiles]\nsource = \"https://example.com/jane/dotfiles.git\"\n"
	tests := []struct {
		name     string
		args     []string
		want     string
		wantNot  []string
		review   []string
		notInOut []string
	}{
		{
			name: "detected dotfiles not written",
			want: packedTools + identity,
			review: []string{
				"\nShell, git and dotfiles:\n  shell     bash\n  git       name \"Jane Doe\"\n",
				"  git       default_branch \"main\"\n",
				"  dotfiles  https://example.com/jane/dotfiles.git  (not written; pass --dotfiles to write it)\n",
				"git: ~/.gitconfig: include.path not followed",
				"dotfiles: credentials removed from the source URL; they are never written",
				"with 3 tools and [shell], [git].",
			},
		},
		{
			name:   "with --dotfiles",
			args:   []string{"--dotfiles"},
			want:   packedTools + identity + dotfiles,
			review: []string{"with 3 tools and [shell], [git], [dotfiles]."},
		},
		{
			name:     "explicit source",
			args:     []string{"--dotfiles=~/src/dotfiles"},
			want:     packedTools + identity + "\n[dotfiles]\nsource = \"~/src/dotfiles\"\n",
			wantNot:  []string{"jane/dotfiles.git"},
			notInOut: []string{"found ~/.dotfiles"},
		},
		{
			name:     "redact",
			args:     []string{"--redact", "--dotfiles"},
			want:     packedTools + "\n[shell]\ndefault = \"bash\"\n\n[git]\ndefault_branch = \"main\"\n",
			wantNot:  []string{"Jane", "jane@", "[dotfiles]"},
			review:   []string{"Redacted (--redact): git name, email, dotfiles source and env values with the user name or internal hosts left out.", "dotfiles: --dotfiles ignored because of --redact"},
			notInOut: []string{"Jane", "dotfiles  https"},
		},
		{
			name:    "no shell and no git",
			args:    []string{"--no-shell", "--no-git", "--exclude", "jq"},
			want:    "[tools]\nnode = \"20\"\nredis = { version = \"latest\", service = true }\n",
			wantNot: []string{"[shell]", "[git]"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "valise.toml")
			r := runWith(t, identityDeps(janeGitconfig), append([]string{"pack", "--yes", "-f", path}, tt.args...)...)
			if r.code != ExitOK {
				t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
			}
			got := readFile(t, path)
			if !strings.HasSuffix(got, tt.want) {
				t.Errorf("file =\n%s\nwant it to end with\n%s", got, tt.want)
			}
			for _, s := range append([]string{fakeToken, "jane:"}, tt.wantNot...) {
				if strings.Contains(got, s) {
					t.Errorf("file holds %q:\n%s", s, got)
				}
			}
			assertContains(t, "stdout", r.stdout, tt.review...)
			for _, s := range append([]string{fakeToken}, tt.notInOut...) {
				if strings.Contains(r.stdout+r.stderr, s) {
					t.Errorf("output holds %q:\n%s%s", s, r.stdout, r.stderr)
				}
			}
			if tt.name == "redact" && !strings.Contains(got, "# Redacted: git name, email, dotfiles source and env values with the user name or internal hosts left out.\n") {
				t.Errorf("file has no redacted line:\n%s", got)
			}
		})
	}
}

func TestPackIdentityLeavesOutSecrets(t *testing.T) {
	t.Parallel()
	r := runWith(t, identityDeps("[user]\n\tname = "+fakeToken+"\n\temail = jane@example.com\n"), "pack", "--stdout")
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	if strings.Contains(r.stdout+r.stderr, fakeToken) {
		t.Errorf("the token is shown or written:\n%s\n%s", r.stdout, r.stderr)
	}
	assertContains(t, "stderr", r.stderr, "\nLeft out:\n  git.name: looks like a GitHub token\n")
	assertContains(t, "stdout", r.stdout, "\n[git]\nemail = \"jane@example.com\"\n")
}

func TestPackDotfilesSourceInvalid(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"-x", "ext::sh", "file:///tmp/d", "https://example.com/" + fakeToken} {
		r := runWith(t, identityDeps(janeGitconfig), "pack", "--stdout", "--dotfiles="+source)
		if r.code != ExitError || r.stdout != "" || !strings.Contains(r.stderr, "valise: --dotfiles: ") {
			t.Errorf("--dotfiles=%s: exit code %d, stdout %q, stderr %q; want exit 1 with a --dotfiles error",
				source, r.code, r.stdout, r.stderr)
		}
		if strings.Contains(r.stderr, fakeToken) {
			t.Errorf("--dotfiles: the token is shown: %s", r.stderr)
		}
	}
}

func TestPackChecklistIdentity(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "valise.toml")
	reviewer := &fakeReviewer{
		uncheck: []string{"redis", "@git.email"}, check: []string{"@dotfiles.source"}, confirm: true,
	}
	deps := identityDeps(janeGitconfig)
	deps.reviewer = reviewer
	r := runWith(t, deps, "pack", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	wantIdentity := []toolOption{
		{ID: "@shell.default", Section: "shell", Label: "bash"},
		{ID: "@git.name", Section: "git", Label: `name "Jane Doe"`},
		{ID: "@git.email", Section: "git", Label: `email "jane@example.com"`},
		{ID: "@git.default_branch", Section: "git", Label: `default_branch "main"`},
		{ID: "@dotfiles.source", Section: "dotfiles", Label: "https://example.com/jane/dotfiles.git", Off: true},
	}
	if n := len(reviewer.options); n != 8 || !slices.Equal(reviewer.options[3:], wantIdentity) ||
		reviewer.options[0].Section != "tools" {
		t.Errorf("options = %+v, want 3 tools then %+v", reviewer.options, wantIdentity)
	}
	if want := []string{"What to write to " + path}; !slices.Equal(reviewer.titles, want) {
		t.Errorf("titles = %q, want %q", reviewer.titles, want)
	}
	want := "[tools]\njq = \"latest\"\nnode = \"20\"\n\n[shell]\ndefault = \"bash\"\n\n" +
		"[git]\nname = \"Jane Doe\"\ndefault_branch = \"main\"\n\n[dotfiles]\nsource = \"https://example.com/jane/dotfiles.git\"\n"
	if got := readFile(t, path); !strings.HasSuffix(got, want) {
		t.Errorf("file =\n%s\nwant it to end with\n%s", got, want)
	}
	assertContains(t, "stdout", r.stdout, "\nLeft out (unchecked): git.email\n", "\nExcluded (unchecked): redis\n")
}

func TestPackChecklistNothingSelected(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "valise.toml")
	reviewer := &fakeReviewer{uncheck: []string{
		"jq", "node", "redis", "@shell.default", "@git.name", "@git.email", "@git.default_branch",
	}}
	deps := identityDeps(janeGitconfig)
	deps.reviewer = reviewer
	r := runWith(t, deps, "pack", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	assertContains(t, "stdout", r.stdout, "\nNothing selected; nothing was written.\n")
	assertNoFile(t, path)
}

func TestDotfilesFlag(t *testing.T) {
	t.Parallel()
	var f dotfilesFlag
	for _, tt := range []struct {
		in     string
		set    bool
		source string
	}{{"true", true, ""}, {"false", false, ""}, {"~/d", true, "~/d"}} {
		if err := f.Set(tt.in); err != nil || f.set != tt.set || f.source != tt.source {
			t.Errorf("Set(%q) = %v, %+v", tt.in, err, f)
		}
	}
}

func TestPackDotfilesNotFound(t *testing.T) {
	t.Parallel()
	deps := identityDeps(janeGitconfig)
	deps.userFiles = fstest.MapFS{}
	r := runWith(t, deps, "pack", "--stdout", "--dotfiles")
	if r.code != ExitOK || strings.Contains(r.stdout, "[dotfiles]") {
		t.Fatalf("exit code = %d, stdout:\n%s", r.code, r.stdout)
	}
	assertContains(t, "stderr", r.stderr, "dotfiles: --dotfiles: no dotfiles repository found")
}

func TestPackDotfilesPositional(t *testing.T) {
	t.Parallel()
	r := runWith(t, identityDeps(janeGitconfig), "pack", "--stdout", "--dotfiles", "~/d")
	if r.code != ExitError || r.stdout != "" {
		t.Fatalf("exit code = %d, stdout %q; want 1 and nothing printed", r.code, r.stdout)
	}
	assertContains(t, "stderr", r.stderr, "hint: use --dotfiles=SOURCE to give the dotfiles source")
}

func TestWrittenSummary(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		r    packing.Result
		want string
	}{
		{packing.Result{}, "0 tools"},
		{packing.Result{Tools: []packing.Tool{{ID: "jq"}}, Identity: packing.Identity{Shell: "zsh"}}, "1 tool and [shell]"},
		{packing.Result{Identity: packing.Identity{Shell: "zsh"}}, "[shell]"},
		{packing.Result{Identity: packing.Identity{Shell: "zsh", GitName: "J", Dotfiles: "~/d"}}, "[shell], [git] and [dotfiles]"},
	} {
		if got := writtenSummary(tt.r); got != tt.want {
			t.Errorf("writtenSummary = %q, want %q", got, tt.want)
		}
	}
}
