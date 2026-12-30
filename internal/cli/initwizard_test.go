package cli

import (
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/valise-dev/valise-cli/internal/catalog"
)

func wizardDeps(f *fakeReviewer) dependencies {
	deps := interactiveDeps(initDeps(), "")
	deps.reviewer = f
	return deps
}

func optionIDs(options []toolOption) (all, checked []string) {
	for _, o := range options {
		all = append(all, o.ID)
		if !o.Off {
			checked = append(checked, o.ID)
		}
	}
	return all, checked
}

func TestWizardWrites(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "valise.toml")
	// "node" checks the environment; the tool of that id starts checked.
	f := &fakeReviewer{check: []string{"node", "redis"}, uncheck: []string{"git"}, confirm: true}
	r := runWith(t, wizardDeps(f), "init", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	want := initHeader() + "\n[valise]\nschema = 1\n\n[envs]\ninclude = [\"node\"]\n\n[tools]\nnode = \"latest\"\nredis = \"latest\"\n"
	if got := readFile(t, path); got != want {
		t.Errorf("file =\n%s\nwant\n%s", got, want)
	}
	assertOnlyManifest(t, dir)
	if len(f.titles) != 2 || !slices.Equal(f.questions, []string{"Write " + path + "?"}) {
		t.Errorf("titles = %q, questions = %q; want two checklists and one question", f.titles, f.questions)
	}
	assertContains(t, "stdout", r.stdout, "redis = { service = true }")
	if strings.Contains(r.stdout, "Also suggested") {
		t.Errorf("stdout lists the tools the person left unchecked:\n%s", r.stdout)
	}
}

func TestWizardEnvFlagSkipsFirstQuestion(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", "old")
	f := &fakeReviewer{confirm: true}
	// The root shortcut opens the wizard too.
	r := runWith(t, wizardDeps(f), "--env=node", "--force", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	if len(f.titles) != 1 || !slices.Equal(f.questions, []string{"Replace " + path + "?"}) {
		t.Errorf("titles = %q, questions = %q; want one checklist and Replace", f.titles, f.questions)
	}
	if _, checked := optionIDs(f.options); !slices.Equal(checked, []string{"git", "node"}) {
		t.Errorf("checked at first = %q, want git and node", checked)
	}
}

func TestWizardWholeCatalog(t *testing.T) {
	t.Parallel()
	c, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "valise.toml")
	f := &fakeReviewer{confirm: true}
	if r := runWith(t, wizardDeps(f), "init", "-f", path); r.code != ExitOK {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", r.code, r.stderr)
	}
	all, checked := optionIDs(f.options)
	if slices.Sort(all); !slices.Equal(all, c.ToolIDs()) || !slices.Equal(checked, []string{"git"}) {
		t.Errorf("offered %q with %q checked, want the whole catalog with git checked", all, checked)
	}
	if got := readFile(t, path); strings.Contains(got, "[envs]") {
		t.Errorf("file has [envs] without environments:\n%s", got)
	}
}

func TestWizardHidesUnavailable(t *testing.T) {
	t.Parallel()
	f := &fakeReviewer{confirm: true}
	deps := wizardDeps(f)
	deps.platform = fixedPlatform(fedora45)
	r := runWith(t, deps, "init", "--env=python", "-f", filepath.Join(t.TempDir(), "valise.toml"))
	if all, _ := optionIDs(f.options); r.code != ExitOK || slices.Contains(all, "build-essential") {
		t.Errorf("exit code = %d, offered %q; want 0 without build-essential", r.code, all)
	}
	assertContains(t, "stdout", r.stdout, "Left out, not available")
}

func TestWizardWritesNothing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		reviewer fakeReviewer
		code     int
		stdout   string
	}{
		{"checklist cancelled", fakeReviewer{selectErr: errReviewCancelled}, ExitOK, "Cancelled. Nothing was written."},
		{"answered no", fakeReviewer{}, ExitOK, "Cancelled. Nothing was written."},
		{"question cancelled", fakeReviewer{confirmErr: errReviewCancelled}, ExitOK, "Cancelled. Nothing was written."},
		{"nothing checked", fakeReviewer{uncheck: []string{"git", "node"}, confirm: true}, ExitOK, "No tools selected"},
		{"terminal error", fakeReviewer{selectErr: errors.New("boom")}, ExitError, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "valise.toml")
			r := runWith(t, wizardDeps(&tt.reviewer), "init", "--env=node", "-f", path)
			if r.code != tt.code {
				t.Errorf("exit code = %d, want %d; stderr:\n%s", r.code, tt.code, r.stderr)
			}
			assertContains(t, "stdout", r.stdout, tt.stdout)
			assertNoFile(t, path)
		})
	}
}

// TestWizardNotUsed checks the runs that must not open the checklist, and
// that an error known beforehand is reported without asking.
func TestWizardNotUsed(t *testing.T) {
	t.Parallel()
	existing := writeManifest(t, "valise.toml", "old")
	tests := []struct {
		args []string
		code int
	}{
		{[]string{"init", "--env=node", "--yes", "-f", filepath.Join(t.TempDir(), "v.toml")}, ExitOK},
		{[]string{"init", "--env=node", "-f", "-"}, ExitOK},
		{[]string{"init", "--env=node", "--no-tui", "-f", filepath.Join(t.TempDir(), "v.toml")}, ExitOK},
		{[]string{"init", "-f", existing}, ExitError},
		{[]string{"init", "--env=nod", "-f", filepath.Join(t.TempDir(), "v.toml")}, ExitError},
	}
	for _, tt := range tests {
		f := &fakeReviewer{}
		r := runWith(t, wizardDeps(f), tt.args...)
		if r.code != tt.code || len(f.titles) > 0 {
			t.Errorf("%q: exit code = %d, %d checklists; want %d and none; stderr:\n%s", tt.args, r.code, len(f.titles), tt.code, r.stderr)
		}
	}
}

// TestWizardOnTerminalReviewer answers the three questions through one
// terminalReviewer, each key typed once its question is on screen.
func TestWizardOnTerminalReviewer(t *testing.T) {
	t.Parallel()
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	screen := &syncBuffer{}
	deps := interactiveDeps(initDeps(), "")
	deps.reviewer = &terminalReviewer{in: pr, out: screen}
	path := filepath.Join(t.TempDir(), "valise.toml")
	go func() {
		for _, step := range []struct{ shown, keys string }{
			{"What do you work with?", "j \r"}, // Go, then Node.js checked
			{"Tools to write to", "\r"},
			{"Write " + path + "?", "y"},
		} {
			for deadline := time.Now().Add(10 * time.Second); !strings.Contains(screen.String(), step.shown); {
				if time.Now().After(deadline) {
					// Ends the question, so that the test fails instead of hanging.
					_ = pw.Close()
					return
				}
				time.Sleep(time.Millisecond)
			}
			if _, err := pw.Write([]byte(step.keys)); err != nil {
				return
			}
		}
	}()
	if r := runWith(t, deps, "init", "-f", path); r.code != ExitOK {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s\nscreen:\n%q", r.code, r.stderr, screen.String())
	}
	assertContains(t, "file", readFile(t, path), "include = [\"node\"]")
}

// TestPickOneGroupsHaveOneItem fails when a group of the catalog that
// takes one tool gets a second one: the checklist of init lets both be
// checked, so it must learn about Pick first.
func TestPickOneGroupsHaveOneItem(t *testing.T) {
	t.Parallel()
	c, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range c.EnvIDs() {
		e, _ := c.Env(id)
		for _, g := range e.Groups {
			if g.Pick == catalog.PickOne && len(g.Items) > 1 {
				t.Errorf("env %s: group %q takes one tool and has %d; make the init checklist enforce it", id, g.Name, len(g.Items))
			}
		}
	}
}
