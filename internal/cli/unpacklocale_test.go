package cli

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/valise-dev/valise-cli/internal/locale"
	"github.com/valise-dev/valise-cli/internal/plan"
)

// localeRootPrograms are the programs unpack runs as root on Debian to
// generate the locales, with linuxRootPrograms.
var localeRootPrograms = func() map[string]string {
	m := maps.Clone(linuxRootPrograms)
	m["cp"], m["mv"], m["locale-gen"] = "/usr/bin/cp", "/usr/bin/mv", "/usr/sbin/locale-gen"
	return m
}()

const (
	localeSupported = "de_DE.UTF-8 UTF-8\nen_US.UTF-8 UTF-8\n"
	localeGenFile   = "# header\n# de_DE.UTF-8 UTF-8\n# en_US.UTF-8 UTF-8\n"
	localeEnUSDef   = plan.LocaleDefinitions + "/en_US"
	localeDeDEDef   = plan.LocaleDefinitions + "/de_DE"
)

// fakeLocaleMachine is a Debian machine whose package locales is
// installed by apt-get install, as runner records it: SUPPORTED,
// /etc/locale.gen and the definitions exist after it (or before, with
// installed), /etc/locale.gen is the file mv renamed into place, and
// locale -a lists en_US.utf8 once locale-gen ran.
type fakeLocaleMachine struct {
	runner    *fakeRunner
	installed bool
	// supported replaces SUPPORTED when not empty.
	supported string
}

func (f *fakeLocaleMachine) ran(program string) bool {
	return slices.ContainsFunc(f.runner.ran, func(line string) bool { return strings.Contains(line, program) })
}

func (f *fakeLocaleMachine) files() map[string]string {
	if !f.installed && !f.ran("/usr/bin/apt-get install") {
		return map[string]string{}
	}
	supported := f.supported
	if supported == "" {
		supported = localeSupported
	}
	files := map[string]string{plan.SupportedPath: supported, plan.LocaleGenPath: localeGenFile, localeEnUSDef: "", localeDeDEDef: ""}
	if f.ran("/usr/bin/mv -f -T") {
		files[plan.LocaleGenPath] = string(f.runner.installed[plan.LocaleGenTemp])
	}
	return files
}

func (f *fakeLocaleMachine) AvailableLocales() ([]byte, error) {
	if f.ran("/usr/sbin/locale-gen") {
		return []byte("C\nC.utf8\nPOSIX\nen_US.utf8\n"), nil
	}
	return []byte("C\nC.utf8\nPOSIX\n"), nil
}

// LocaleCharmap is the character set of the C locale: locale -a lists
// every locale this machine has.
func (*fakeLocaleMachine) LocaleCharmap(locale.Name) ([]byte, error) {
	return []byte("ANSI_X3.4-1968\n"), nil
}

func (f *fakeLocaleMachine) ReadFile(p string) ([]byte, error) {
	data, ok := f.files()[p]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
	}
	return []byte(data), nil
}

func (f *fakeLocaleMachine) Lstat(p string) (fs.FileInfo, error) {
	if _, ok := f.files()[p]; !ok {
		return nil, &fs.PathError{Op: "lstat", Path: p, Err: fs.ErrNotExist}
	}
	return fakeFileInfo{name: p, mode: 0o644}, nil
}

// ReadDir finds no directory: every locale is in the archive.
func (*fakeLocaleMachine) ReadDir(p string) ([]fs.DirEntry, error) {
	return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
}

func (*fakeLocaleMachine) Ownership(fs.FileInfo) (uid, gid uint32, ok bool) { return 0, 0, true }

const localeManifest = "[valise]\nschema = 1\n[tools]\ngit = \"latest\"\n[env_vars]\nLANG = \"en_US.UTF-8\"\nLC_COLLATE = \"C.UTF-8\"\n"

// localeEnv is a fresh Debian trixie without the package locales.
func localeEnv(runner *fakeRunner, m plan.LocaleMachine) dependencies {
	offered := maps.Clone(trixiePackages)
	offered[plan.Query{Name: "locales"}] = []plan.Available{{Version: "2.41-12", Source: debianURI}}
	e := userEnv{unpackEnv: unpackEnv{runner: runner, packages: fakePackages{offered: offered}}, files: newUserFiles(nil)}
	d := e.deps()
	d.locales = m
	d.now = func() time.Time { return time.Date(2026, 12, 23, 10, 15, 0, 0, time.UTC) }
	return d
}

const (
	localeBackupCmd   = "/usr/bin/sudo -n /usr/bin/cp -p -- /etc/locale.gen /etc/locale.gen.valise-backup-20261223-101500"
	localeWriteCmd    = "/usr/bin/sudo -n /usr/bin/install -m 0644 -o 0 -g 0 /dev/stdin /etc/locale.gen.valise-new"
	localeRenameCmd   = "/usr/bin/sudo -n /usr/bin/mv -f -T -- /etc/locale.gen.valise-new /etc/locale.gen"
	localeGenerateCmd = "/usr/bin/sudo -n /usr/sbin/locale-gen"
	aptInstallLocale  = "/usr/bin/sudo -n DEBIAN_FRONTEND=noninteractive /usr/bin/apt-get install -y --no-remove --no-install-recommends git locales"
)

func TestPlanShowsLocales(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", localeManifest)
	runner := &fakeRunner{root: localeRootPrograms}
	r := runWith(t, localeEnv(runner, &fakeLocaleMachine{runner: runner}), "plan", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
	want := "\nPackages:\n  sudo apt-get install -y --no-remove --no-install-recommends git locales\n" +
		"  git  1:2.47.3-0+deb13u1\n" +
		"\nLocales (sudo):\n" +
		"  en_US.UTF-8, for LANG: enabled in /etc/locale.gen after the package locales is installed, then generated with locale-gen\n" +
		"  /etc/locale.gen is copied to /etc/locale.gen.valise-backup-20261223-101500, then replaced in one step, keeping its mode and owner:\n" +
		"  sudo cp -p -- /etc/locale.gen /etc/locale.gen.valise-backup-20261223-101500\n" +
		"  sudo install -m 0644 -o 0 -g 0 /dev/stdin /etc/locale.gen.valise-new\n" +
		"  sudo mv -f -T -- /etc/locale.gen.valise-new /etc/locale.gen\n" +
		"  sudo locale-gen\n"
	if !strings.Contains(r.stdout, want) {
		t.Errorf("stdout does not contain %q:\n%s", want, r.stdout)
	}
	if len(runner.ran) > 0 {
		t.Errorf("plan ran %q", runner.ran)
	}

	// The package installed and the locale enabled from SUPPORTED.
	runner = &fakeRunner{root: localeRootPrograms}
	r = runWith(t, localeEnv(runner, &fakeLocaleMachine{runner: runner, installed: true}), "plan", "-f", path)
	want = "  en_US.UTF-8, for LANG: enabled in /etc/locale.gen (\"en_US.UTF-8 UTF-8\"), then generated with locale-gen\n"
	if r.code != ExitOK || !strings.Contains(r.stdout, want) || strings.Contains(r.stdout, "git locales") {
		t.Errorf("installed: code %d, stdout:\n%s", r.code, r.stdout)
	}
}

func TestUnpackLocales(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", localeManifest)
	runner := &fakeRunner{root: localeRootPrograms}
	m := &fakeLocaleMachine{runner: runner}
	r := runWith(t, localeEnv(runner, m), "unpack", "--yes", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stderr:\n%s\nstdout:\n%s", r.code, r.stderr, r.stdout)
	}
	want := []string{sudoTrueNoPrompt, aptInstallLocale, localeBackupCmd, localeWriteCmd, localeRenameCmd, localeGenerateCmd, sudoDrop}
	if !slices.Equal(runner.ran, want) {
		t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(runner.ran, "\n"), strings.Join(want, "\n"))
	}
	if got, want := string(runner.installed[plan.LocaleGenTemp]), "# header\n# de_DE.UTF-8 UTF-8\nen_US.UTF-8 UTF-8\n"; got != want {
		t.Errorf("/etc/locale.gen written = %q, want %q", got, want)
	}
	if !strings.Contains(r.stdout, "==> sudo -n locale-gen\n") || !strings.Contains(r.stdout, "Plan applied.") {
		t.Errorf("stdout:\n%s", r.stdout)
	}

	// A second unpack has nothing to do for the locales.
	again := &fakeRunner{root: localeRootPrograms, installed: runner.installed}
	r = runWith(t, localeEnv(again, &fakeLocaleMachine{runner: runner, installed: true}), "plan", "-f", path)
	if r.code != ExitOK || strings.Contains(r.stdout, "Locales") || strings.Contains(r.stdout, "locales") {
		t.Errorf("second plan: code %d, stdout:\n%s", r.code, r.stdout)
	}
}

func TestUnpackLocalesNotSupportedAfterInstall(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", localeManifest)
	runner := &fakeRunner{root: localeRootPrograms}
	m := &fakeLocaleMachine{runner: runner, supported: "de_DE.UTF-8 UTF-8\n"}
	r := runWith(t, localeEnv(runner, m), "unpack", "--yes", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
	if want := []string{sudoTrueNoPrompt, aptInstallLocale, sudoDrop}; !slices.Equal(runner.ran, want) {
		t.Errorf("ran %q, want %q", runner.ran, want)
	}
	wantErr := "warning: env_vars.LANG: the locale en_US.UTF-8 is not generated: this machine does not support it " +
		"(/usr/share/i18n/SUPPORTED does not list it)\n"
	if !strings.Contains(r.stderr, wantErr) {
		t.Errorf("stderr does not contain %q:\n%s", wantErr, r.stderr)
	}
	if strings.Contains(r.stdout, "the locales are available") {
		t.Errorf("stdout says the locales are available:\n%s", r.stdout)
	}
	for _, s := range []string{
		"==> sudo -n cp -p -- /etc/locale.gen /etc/locale.gen.valise-backup-20261223-101500: skipped, no line of /etc/locale.gen changes\n",
		"==> sudo -n locale-gen: skipped, none of the missing locales can be generated on this machine\n",
		"Plan applied.",
	} {
		if !strings.Contains(r.stdout, s) {
			t.Errorf("stdout does not contain %q:\n%s", s, r.stdout)
		}
	}
}

func TestUnpackLocalesWrittenFileDiffers(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", localeManifest)
	runner := &fakeRunner{root: localeRootPrograms, onDisk: map[string][]byte{plan.LocaleGenTemp: []byte("other\n")}}
	r := runWith(t, localeEnv(runner, &fakeLocaleMachine{runner: runner}), "unpack", "--yes", "-f", path)
	if r.code != ExitError {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitError, r.stderr)
	}
	if want := []string{sudoTrueNoPrompt, aptInstallLocale, localeBackupCmd, localeWriteCmd, sudoDrop}; !slices.Equal(runner.ran, want) {
		t.Errorf("ran %q, want %q", runner.ran, want)
	}
	for _, s := range []string{
		"valise: /etc/locale.gen.valise-new: differs from what valise wrote; /etc/locale.gen was not changed\n",
		"hint: check this machine, remove /etc/locale.gen.valise-new with 'sudo rm -f -- /etc/locale.gen.valise-new'",
	} {
		if !strings.Contains(r.stderr, s) {
			t.Errorf("stderr does not contain %q:\n%s", s, r.stderr)
		}
	}
	if !strings.Contains(r.stdout, "Stopped before replacing /etc/locale.gen") || !strings.Contains(r.stdout, "Not run:\n  sudo mv -f -T") {
		t.Errorf("stdout:\n%s", r.stdout)
	}
}

// localeServiceManifest is localeManifest with a service, enabled after
// the locale steps.
const localeServiceManifest = localeManifest + "[tools.redis]\nservice = true\n"

const aptInstallLocaleRedis = "/usr/bin/sudo -n DEBIAN_FRONTEND=noninteractive /usr/bin/apt-get install -y --no-remove --no-install-recommends git locales redis-server"

// TestUnpackLocalesNotListed checks that unpack goes on without the
// locales when they cannot be listed after the packages are installed.
func TestUnpackLocalesNotListed(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", localeServiceManifest)
	runner := &fakeRunner{root: localeRootPrograms}
	m := &failingLocales{fakeLocaleMachine{runner: runner}}
	r := runWith(t, localeEnv(runner, m), "unpack", "--yes", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitOK, r.stderr)
	}
	if want := []string{sudoTrueNoPrompt, aptInstallLocaleRedis, enableRedisNoPrompt, sudoDrop}; !slices.Equal(runner.ran, want) {
		t.Errorf("ran %q, want %q", runner.ran, want)
	}
	const warning = "warning: env_vars: cannot list the locales of this machine with locale -a: boom, so the locales are not generated\n"
	if strings.Count(r.stderr, warning) != 1 {
		t.Errorf("stderr does not hold %q once:\n%s", warning, r.stderr)
	}
	assertContains(t, "stdout", r.stdout,
		"==> sudo -n cp -p -- /etc/locale.gen /etc/locale.gen.valise-backup-20261223-101500: skipped, the locales of this machine could not be checked\n",
		"==> sudo -n locale-gen: skipped, the locales of this machine could not be checked\n",
		"==> write the valise block of ~/.bashrc\n", "Plan applied.\n")
	if strings.Contains(r.stdout, "the locales are available") {
		t.Errorf("stdout says the locales are available:\n%s", r.stdout)
	}
}

// TestUnpackLocaleGenWithoutLocale checks the warning about a locale that
// locale-gen did not generate although it ended with status 0.
func TestUnpackLocaleGenWithoutLocale(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", localeManifest)
	runner := &fakeRunner{root: localeRootPrograms}
	m := &listedAfterInstall{fakeLocaleMachine: fakeLocaleMachine{runner: runner}, program: "/usr/sbin/locale-gen", listed: "C\n"}
	r := runWith(t, localeEnv(runner, m), "unpack", "--yes", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
	if want := []string{sudoTrueNoPrompt, aptInstallLocale, localeBackupCmd, localeWriteCmd, localeRenameCmd, localeGenerateCmd, sudoDrop}; !slices.Equal(runner.ran, want) {
		t.Errorf("ran %q, want %q", runner.ran, want)
	}
	const warning = "warning: env_vars.LANG: the locale en_US.UTF-8 is not generated: " +
		"locale-gen ran and this machine still does not have it (see its output)\n"
	if strings.Count(r.stderr, warning) != 1 {
		t.Errorf("stderr does not hold %q once:\n%s", warning, r.stderr)
	}
}

// failingLocales cannot list the locales once the packages are
// installed.
type failingLocales struct{ fakeLocaleMachine }

func (f *failingLocales) AvailableLocales() ([]byte, error) {
	if f.ran("/usr/bin/apt-get install") {
		return nil, errors.New("boom")
	}
	return f.fakeLocaleMachine.AvailableLocales()
}

// TestUnpackLocalesAvailableAfterInstall checks the reason of the steps
// skipped when the packages installed bring the locale.
func TestUnpackLocalesAvailableAfterInstall(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", localeManifest)
	runner := &fakeRunner{root: localeRootPrograms}
	m := &listedAfterInstall{fakeLocaleMachine: fakeLocaleMachine{runner: runner}, program: "/usr/bin/apt-get install", listed: "en_US.utf8\n"}
	r := runWith(t, localeEnv(runner, m), "unpack", "--yes", "-f", path)
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
	}
	if want := []string{sudoTrueNoPrompt, aptInstallLocale, sudoDrop}; !slices.Equal(runner.ran, want) {
		t.Errorf("ran %q, want %q", runner.ran, want)
	}
	assertContains(t, "stdout", r.stdout, "==> sudo -n locale-gen: skipped, the locales are available\n")
	if strings.Contains(r.stderr, "locale") {
		t.Errorf("stderr:\n%s", r.stderr)
	}
}

// listedAfterInstall lists only listed once program ran, and no locale
// before.
type listedAfterInstall struct {
	fakeLocaleMachine
	program, listed string
	// err, when set, is returned instead of listed.
	err error
}

func (f *listedAfterInstall) AvailableLocales() ([]byte, error) {
	if f.ran(f.program) {
		return []byte(f.listed), f.err
	}
	return []byte("C\nC.utf8\nPOSIX\n"), nil
}

// TestUnpackLocaleGenChanged checks that unpack stops when /etc/locale.gen
// must be written and the plan did not say so.
func TestUnpackLocaleGenChanged(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", localeManifest)
	runner := &fakeRunner{root: localeRootPrograms}
	m := &enabledBeforeInstall{fakeLocaleMachine{runner: runner, installed: true}}
	r := runWith(t, localeEnv(runner, m), "unpack", "--yes", "-f", path)
	if r.code != ExitError {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitError, r.stderr)
	}
	const install = "/usr/bin/sudo -n DEBIAN_FRONTEND=noninteractive /usr/bin/apt-get install -y --no-remove --no-install-recommends git"
	if want := []string{sudoTrueNoPrompt, install, sudoDrop}; !slices.Equal(runner.ran, want) {
		t.Errorf("ran %q, want %q", runner.ran, want)
	}
	assertContains(t, "stderr", r.stderr,
		"valise: locales: /etc/locale.gen changed since the plan; the locales were not generated\n"+
			"hint: run 'valise unpack' again to see the new plan")
	assertContains(t, "stdout", r.stdout, "Stopped before generating the locales. Nothing was rolled back.\n", "Not run:\n  sudo locale-gen\n")
}

// enabledBeforeInstall has the locale enabled in /etc/locale.gen until
// apt-get install runs.
type enabledBeforeInstall struct{ fakeLocaleMachine }

func (f *enabledBeforeInstall) ReadFile(p string) ([]byte, error) {
	if p == plan.LocaleGenPath && !f.ran("/usr/bin/apt-get install") {
		return []byte("en_US.UTF-8 UTF-8\n"), nil
	}
	return f.fakeLocaleMachine.ReadFile(p)
}

// TestUnpackStoppedAfterSkippedSteps checks that the summary of a stop
// never lists as done a step that was skipped.
func TestUnpackStoppedAfterSkippedSteps(t *testing.T) {
	t.Parallel()
	const (
		noLine = "no line of /etc/locale.gen changes"
		none   = "none of the missing locales can be generated on this machine"
	)
	path := writeManifest(t, "valise.toml", localeServiceManifest)
	run := func(t *testing.T, failing string) result {
		t.Helper()
		runner := &fakeRunner{root: localeRootPrograms, fail: map[string]error{failing: errors.New("exit status 1")}}
		m := &fakeLocaleMachine{runner: runner, supported: "de_DE.UTF-8 UTF-8\n"}
		r := runWith(t, localeEnv(runner, m), "unpack", "--yes", "-f", path)
		if r.code != ExitError {
			t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitError, r.stderr)
		}
		return r
	}
	t.Run("failed step", func(t *testing.T) {
		t.Parallel()
		r := run(t, enableRedisNoPrompt)
		assertContains(t, "stdout", r.stdout, "Stopped at a failed step. Nothing was rolled back.\n"+
			"Done:\n  sudo apt-get install -y --no-remove --no-install-recommends git locales redis-server\n"+
			"Skipped:\n  sudo cp -p -- /etc/locale.gen /etc/locale.gen.valise-backup-20261223-101500: "+noLine+"\n"+
			"  sudo install -m 0644 -o 0 -g 0 /dev/stdin /etc/locale.gen.valise-new: "+noLine+"\n"+
			"  sudo mv -f -T -- /etc/locale.gen.valise-new /etc/locale.gen: "+noLine+"\n"+
			"  sudo locale-gen: "+none+"\n"+
			"Failed:\n  sudo systemctl enable --now redis-server\n")
	})
	t.Run("failed sudo -k", func(t *testing.T) {
		t.Parallel()
		r := run(t, sudoDrop)
		assertContains(t, "stderr", r.stderr, "the steps up to sudo systemctl enable --now redis-server were applied, "+
			"except the ones skipped, but the sudo credentials may still be cached")
	})
}

// TestUnpackLangpackWithoutLocale checks the warning about a locale that
// the langpack dnf installed does not have.
func TestUnpackLangpackWithoutLocale(t *testing.T) {
	t.Parallel()
	const (
		locales = "[valise]\nschema = 1\n[env_vars]\nLANG = \"en_XX.UTF-8\"\n"
		service = locales + "[tools.redis]\nservice = true\n"
		install = "/usr/bin/sudo -n /usr/bin/dnf install -y --setopt=install_weak_deps=False -- glibc-langpack-en"
		enable  = "/usr/bin/sudo -n /usr/bin/systemctl enable --now valkey"
		missing = "warning: env_vars.LANG: the locale en_XX.UTF-8 is not supported: glibc-langpack-en is installed and does not have it\n"
	)
	errExit := errors.New("exit status 1")
	for _, tt := range []struct {
		name, manifest string
		listed         string
		err            error
		fail           map[string]error
		wantCode       int
		wantRan        []string
		// warning is printed once; empty wants none about the locales.
		warning string
	}{
		{name: "install is the last step", manifest: locales, listed: "en_US.utf8\n",
			wantRan: []string{sudoTrueNoEnv, install, sudoDrop}, warning: missing},
		{name: "a service follows", manifest: service, listed: "en_US.utf8\n",
			wantRan: []string{sudoTrueNoEnv, install + " valkey", enable, sudoDrop}, warning: missing},
		{name: "a service that fails follows", manifest: service, listed: "en_US.utf8\n", fail: map[string]error{enable: errExit}, wantCode: ExitError,
			wantRan: []string{sudoTrueNoEnv, install + " valkey", enable, sudoDrop}, warning: missing},
		{name: "the langpack has it", manifest: locales, listed: "en_XX.utf8\n",
			wantRan: []string{sudoTrueNoEnv, install, sudoDrop}},
		{name: "the locales cannot be listed", manifest: locales, err: errors.New("boom"),
			wantRan: []string{sudoTrueNoEnv, install, sudoDrop},
			warning: "warning: env_vars: cannot list the locales of this machine with locale -a: boom, so the locales installed are not checked\n"},
		{name: "the install fails", manifest: locales, listed: "en_US.utf8\n", fail: map[string]error{install: errExit}, wantCode: ExitError,
			wantRan: []string{sudoTrueNoEnv, install, sudoDrop}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, "valise.toml", tt.manifest)
			root := maps.Clone(linuxRootPrograms)
			root["dnf"] = "/usr/bin/dnf"
			runner := &fakeRunner{root: root, fail: tt.fail}
			offered := map[plan.Query][]plan.Available{
				{Name: "glibc-langpack-en"}: {{Version: "2.44-1.fc45", Source: "fedora"}},
				{Name: "valkey"}:            {{Version: "9.0.1-1.fc45", Source: "fedora"}},
			}
			d := userEnv{
				unpackEnv: unpackEnv{platform: fedora45, runner: runner, packages: fakePackages{offered: offered}}, files: newUserFiles(nil),
			}.deps()
			d.machine = machineOf(fakeMachine{})
			d.locales = &listedAfterInstall{
				fakeLocaleMachine: fakeLocaleMachine{runner: runner}, program: "/usr/bin/dnf install", listed: tt.listed, err: tt.err,
			}
			r := runWith(t, d, "unpack", "--yes", "-f", path)
			if r.code != tt.wantCode {
				t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, tt.wantCode, r.stderr)
			}
			if !slices.Equal(runner.ran, tt.wantRan) {
				t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(runner.ran, "\n"), strings.Join(tt.wantRan, "\n"))
			}
			if tt.warning == "" && strings.Contains(r.stderr, "warning: env_vars") || strings.Count(r.stderr, tt.warning) != 1 && tt.warning != "" {
				t.Errorf("stderr, want %q once:\n%s", tt.warning, r.stderr)
			}
			if strings.Contains(r.stdout, "DEBIAN_FRONTEND") {
				t.Errorf("DEBIAN_FRONTEND without apt-get:\n%s", r.stdout)
			}
		})
	}
}

// TestUnpackLocalesWithRepository checks the locale steps after the ones
// that add a repository, and that the install command made again once it
// is added keeps the package locales.
func TestUnpackLocalesWithRepository(t *testing.T) {
	t.Parallel()
	withLocales := func(offered map[plan.Query][]plan.Available) map[plan.Query][]plan.Available {
		offered = maps.Clone(offered)
		offered[plan.Query{Name: "locales"}] = []plan.Available{{Version: "2.41-12", Source: debianURI}}
		return offered
	}
	before, after := withLocales(beforeRepo), withLocales(afterRepo)
	run := runRepoUnpack(t, repoCase{
		content: repoManifest + "\n[env_vars]\nLANG = \"en_US.UTF-8\"\n",
		args:    []string{"--yes"},
		// The packages of the plan, the package of the locales, and the
		// packages of the repository once it is added.
		responses: []map[plan.Query][]plan.Available{before, before, after},
		root:      localeRootPrograms,
		setup: func(d *dependencies, runner *fakeRunner) {
			u := userEnv{unpackEnv: unpackEnv{runner: runner}, files: newUserFiles(nil)}.deps()
			d.userMachine, d.userWriter, d.getenv, d.userName, d.hostname = u.userMachine, u.userWriter, u.getenv, u.userName, u.hostname
			l := localeEnv(runner, &fakeLocaleMachine{runner: runner})
			d.locales, d.now = l.locales, l.now
		},
	})
	r := run.result
	if r.code != ExitOK {
		t.Fatalf("exit code = %d; stderr:\n%s\nstdout:\n%s", r.code, r.stderr, r.stdout)
	}
	install := strings.Replace(noPrompt(aptInstallPinned), " git ", " git locales ", 1)
	want := []string{
		fetchPGDGKey, sudoTrueNoPrompt, noPrompt(keyringDir), noPrompt(installKeyring), noPrompt(installSources), noPrompt(aptUpdate),
		install, localeBackupCmd, localeWriteCmd, localeRenameCmd, localeGenerateCmd, noPrompt(enablePostgres), sudoDrop,
	}
	if !slices.Equal(run.runner.ran, want) {
		t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(run.runner.ran, "\n"), strings.Join(want, "\n"))
	}
	if got, want := string(run.runner.installed[plan.LocaleGenTemp]), "# header\n# de_DE.UTF-8 UTF-8\nen_US.UTF-8 UTF-8\n"; got != want {
		t.Errorf("/etc/locale.gen written = %q, want %q", got, want)
	}
}

func TestCheckWarnsMissingLocales(t *testing.T) {
	t.Parallel()
	const content = "[valise]\nschema = 1\n\n[tools]\ngit = \"latest\"\n\n[env_vars]\nLANG = \"en_US.UTF-8\"\nLC_ALL = \"C.UTF-8\"\nLC_TIME = \"bad value\"\n"
	path := writeManifest(t, "valise.toml", content)
	machine := fakeMachine{installed: map[plan.Query]string{{Name: "git"}: "1:2.47.3-0+deb13u1"}}
	runner := &fakeRunner{}
	for _, tt := range []struct {
		name    string
		locales plan.LocaleMachine
		want    string
	}{
		{"missing", &fakeLocaleMachine{runner: runner},
			"warning: env_vars.LC_TIME: \"bad value\" is not checked or generated: it is not a locale name such as en_US.UTF-8 " +
				"(language[_TERRITORY][.codeset][@modifier])\n" +
				"warning: env_vars.LANG: the locale en_US.UTF-8 is not available on this machine (locale -a does not list it), " +
				"so programs warn that they cannot set it; 'valise unpack' generates it when this system supports it\n"},
		{"available", &fakeLocaleMachine{runner: &fakeRunner{ran: []string{"/usr/sbin/locale-gen"}}},
			"warning: env_vars.LC_TIME: \"bad value\" is not checked or generated: it is not a locale name such as en_US.UTF-8 " +
				"(language[_TERRITORY][.codeset][@modifier])\n"},
		{"not read", nil, ""},
	} {
		deps := dependencies{catalog: fakeCatalog, platform: fixedPlatform(trixieSystemd), machine: machineOf(machine), locales: tt.locales}
		r := runWith(t, deps, "check", "-f", path)
		if r.code != ExitOK {
			t.Errorf("%s: exit code = %d, want %d", tt.name, r.code, ExitOK)
		}
		if r.stderr != tt.want {
			t.Errorf("%s: stderr:\n%s\nwant:\n%s", tt.name, r.stderr, tt.want)
		}
		if !strings.Contains(r.stdout, "Not compared yet: env_vars.") || !strings.Contains(r.stdout, "This machine matches the file.") {
			t.Errorf("%s: stdout:\n%s", tt.name, r.stdout)
		}
	}
}

func TestUnpackLocaleGenLookedForAfterInstall(t *testing.T) {
	t.Parallel()
	path := writeManifest(t, "valise.toml", localeManifest)
	root := maps.Clone(localeRootPrograms)
	delete(root, "locale-gen")
	runner := &fakeRunner{root: root}
	r := runWith(t, localeEnv(runner, &fakeLocaleMachine{runner: runner}), "unpack", "--yes", "-f", path)
	if r.code != ExitError {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, ExitError, r.stderr)
	}
	if !strings.Contains(r.stdout, "  sudo -n locale-gen  (looked for in the system directories after the packages are installed)\n") {
		t.Errorf("stdout:\n%s", r.stdout)
	}
	if want := []string{sudoTrueNoPrompt, aptInstallLocale, sudoDrop}; !slices.Equal(runner.ran, want) {
		t.Errorf("ran %q, want %q", runner.ran, want)
	}
	if !strings.Contains(r.stderr, "valise: cannot run locale-gen as root: locale-gen is not in /usr/sbin, /usr/bin, /sbin, /bin; the locales were not generated") {
		t.Errorf("stderr:\n%s", r.stderr)
	}
}

// madeLocales has locales made with localedef: de_DE.utf8 and fr_FR.utf8
// until locale-gen runs, then after besides en_US.utf8.
type madeLocales struct {
	fakeLocaleMachine
	after string
}

func (f *madeLocales) AvailableLocales() ([]byte, error) {
	if f.ran("/usr/sbin/locale-gen") {
		return []byte("C\nC.utf8\nPOSIX\nen_US.utf8\n" + f.after), nil
	}
	return []byte("C\nC.utf8\nPOSIX\nde_DE.utf8\nfr_FR.utf8\n"), nil
}

// TestUnpackKeepsLocales checks that unpack does not break a locale of
// [env_vars] that worked, and says which others locale-gen removes.
func TestUnpackKeepsLocales(t *testing.T) {
	t.Parallel()
	const (
		install = "/usr/bin/sudo -n DEBIAN_FRONTEND=noninteractive /usr/bin/apt-get install -y --no-remove --no-install-recommends git"
		removed = "warning: env_vars: locale-gen removes these locales of this machine unless /etc/locale.gen enables them: fr_FR.utf8\n"
		gone    = "warning: env_vars.LC_TIME: the locale de_DE.UTF-8 was available, but locale-gen ran and this machine does not have it now (see its output)\n"
	)
	path := writeManifest(t, "valise.toml", localeManifest+"LC_TIME = \"de_DE.UTF-8\"\n")
	for _, tt := range []struct {
		name, after string
		installed   bool
		detail      string
		install     string
		wantGone    int
	}{
		{name: "locales installed", installed: true, after: "de_DE.utf8\n", install: install,
			detail: "  de_DE.UTF-8, for LC_TIME: available, but locale-gen would remove it: enabled in /etc/locale.gen too (\"de_DE.UTF-8 UTF-8\")\n"},
		{name: "locales not installed", after: "de_DE.utf8\n", install: aptInstallLocale,
			detail: "  de_DE.UTF-8, for LC_TIME: available, but locale-gen would remove it: enabled in /etc/locale.gen too, after the package locales is installed\n"},
		{name: "not generated again", installed: true, install: install, wantGone: 1,
			detail: "  de_DE.UTF-8, for LC_TIME: available, "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runner := &fakeRunner{root: localeRootPrograms}
			m := &madeLocales{fakeLocaleMachine: fakeLocaleMachine{runner: runner, installed: tt.installed}, after: tt.after}
			r := runWith(t, localeEnv(runner, m), "unpack", "--yes", "-f", path)
			if r.code != ExitOK {
				t.Fatalf("exit code = %d; stderr:\n%s", r.code, r.stderr)
			}
			want := []string{sudoTrueNoPrompt, tt.install, localeBackupCmd, localeWriteCmd, localeRenameCmd, localeGenerateCmd, sudoDrop}
			if !slices.Equal(runner.ran, want) {
				t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(runner.ran, "\n"), strings.Join(want, "\n"))
			}
			if got, want := string(runner.installed[plan.LocaleGenTemp]), "# header\nde_DE.UTF-8 UTF-8\nen_US.UTF-8 UTF-8\n"; got != want {
				t.Errorf("/etc/locale.gen written = %q, want %q", got, want)
			}
			assertContains(t, "stdout", r.stdout, tt.detail)
			if strings.Count(r.stderr, removed) != 1 || strings.Count(r.stderr, gone) != tt.wantGone {
				t.Errorf("stderr, want %q once and %q %d times:\n%s", removed, gone, tt.wantGone, r.stderr)
			}
		})
	}
}

// TestUnpackLocaleTempLeft checks the hint about the file written beside
// /etc/locale.gen when unpack stops before it is renamed.
func TestUnpackLocaleTempLeft(t *testing.T) {
	t.Parallel()
	const hint = "check this machine, remove /etc/locale.gen.valise-new with 'sudo rm -f -- /etc/locale.gen.valise-new', then run 'valise unpack' again"
	path := writeManifest(t, "valise.toml", localeManifest)
	errExit := errors.New("exit status 1")
	for _, tt := range []struct {
		name     string
		fail     string
		signalOn string
		left     bool
		wantCode int
	}{
		{name: "the rename fails", fail: localeRenameCmd, left: true, wantCode: ExitError},
		{name: "a signal while it is written", signalOn: localeWriteCmd, left: true, wantCode: ExitInterrupted},
		{name: "a signal stops the rename", fail: localeRenameCmd, signalOn: localeRenameCmd, left: true, wantCode: ExitInterrupted},
		{name: "a signal before it is written", signalOn: localeBackupCmd, wantCode: ExitInterrupted},
		{name: "the write fails and leaves nothing", fail: localeWriteCmd, wantCode: ExitError},
		{name: "a signal once it is renamed", signalOn: localeRenameCmd, wantCode: ExitInterrupted},
		{name: "locale-gen fails", fail: localeGenerateCmd, wantCode: ExitError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			signals := make(chan os.Signal, 1)
			runner := &fakeRunner{root: localeRootPrograms, signals: signals}
			if tt.fail != "" {
				runner.fail = map[string]error{tt.fail: errExit}
			}
			if tt.signalOn != "" {
				runner.signalOn = map[string]os.Signal{tt.signalOn: os.Interrupt}
			}
			d := localeEnv(runner, &fakeLocaleMachine{runner: runner})
			d.signals = func() (<-chan os.Signal, func()) { return signals, func() {} }
			r := runWith(t, d, "unpack", "--yes", "-f", path)
			if r.code != tt.wantCode {
				t.Fatalf("exit code = %d, want %d; stderr:\n%s", r.code, tt.wantCode, r.stderr)
			}
			if strings.Contains(r.stderr, hint) != tt.left {
				t.Errorf("stderr, want the hint %v:\n%s", tt.left, r.stderr)
			}
		})
	}
}
