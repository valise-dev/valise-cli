package platform

import (
	"errors"
	"io/fs"
	"reflect"
	"syscall"
	"testing"
)

const (
	etcOSRelease = "/etc/os-release"
	libOSRelease = "/usr/lib/os-release"
	procVersion  = "/proc/version"

	nativeKernel = "6.8.0-45-generic"
	wsl1Kernel   = "4.4.0-19041-Microsoft"
	wsl2Kernel   = "6.6.36.6-microsoft-standard-WSL2"

	swVersCommand = "/usr/bin/sw_vers -productVersion"
)

// fixtureLoader returns a function that reads os-release fixtures as strings.
func fixtureLoader(t *testing.T) func(name string) string {
	t.Helper()
	return func(name string) string { return string(readFixture(t, name)) }
}

func TestDetect(t *testing.T) {
	t.Parallel()
	fx := fixtureLoader(t)
	apt := PackageManager{Name: ManagerAPT, Path: "/usr/bin/apt-get", Supported: true}
	tests := []struct {
		name       string
		sys        fakeSystem
		wantDistro string
		wantWSL    bool
		wantPM     PackageManager
		wantOthers []PackageManager
		wantReason string
		wantString string
	}{
		{
			name: "ubuntu with apt",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("ubuntu-24.04"), kernelReleasePath: nativeKernel},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantDistro: "ubuntu",
			wantPM:     apt,
			wantString: "Ubuntu 24.04 (linux/amd64), package manager: apt",
		},
		{
			name: "ubuntu on WSL2",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("ubuntu-24.04"), kernelReleasePath: wsl2Kernel},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantDistro: "ubuntu",
			wantWSL:    true,
			wantPM:     apt,
			wantString: "Ubuntu 24.04 (linux/amd64, WSL), package manager: apt",
		},
		{
			name: "ubuntu on WSL1",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("ubuntu-24.04"), kernelReleasePath: wsl1Kernel},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantDistro: "ubuntu",
			wantWSL:    true,
			wantPM:     apt,
			wantString: "Ubuntu 24.04 (linux/amd64, WSL), package manager: apt",
		},
		{
			name: "/proc/version mentioning Microsoft is not WSL",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files: map[string]string{
					etcOSRelease:      fx("ubuntu-24.04"),
					kernelReleasePath: nativeKernel,
					procVersion:       "Linux version 6.8.0-45-generic (builder@microsoft-ci) (gcc 13.2.0)",
				},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantDistro: "ubuntu",
			wantPM:     apt,
			wantString: "Ubuntu 24.04 (linux/amd64), package manager: apt",
		},
		{
			name: "unreadable kernel release is not WSL",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:    map[string]string{etcOSRelease: fx("ubuntu-24.04")},
				fileErrs: map[string]error{kernelReleasePath: syscall.EACCES},
				onPath:   map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantDistro: "ubuntu",
			wantPM:     apt,
			wantString: "Ubuntu 24.04 (linux/amd64), package manager: apt",
		},
		{
			name: "debian without apt-get",
			sys: fakeSystem{
				goos: "linux", goarch: "arm64",
				files: map[string]string{etcOSRelease: fx("debian-12")},
			},
			wantDistro: "debian",
			wantReason: "apt not found on a Debian-based system",
			wantString: "Debian GNU/Linux 12 (linux/arm64), package manager: none",
		},
		{
			name: "fedora with dnf and yum",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("fedora-41")},
				onPath: map[string]string{"dnf": "/usr/bin/dnf", "yum": "/usr/bin/yum"},
			},
			wantDistro: "fedora",
			wantOthers: []PackageManager{
				{Name: ManagerDNF, Path: "/usr/bin/dnf"},
				{Name: ManagerYum, Path: "/usr/bin/yum"},
			},
			wantReason: "no supported package manager found (found: dnf, yum)",
			wantString: "Fedora Linux 41 (linux/amd64), package manager: none (found: dnf, yum, unsupported)",
		},
		{
			name: "apt-get on fedora is reported, not used",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("fedora-41")},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get", "dnf": "/usr/bin/dnf"},
			},
			wantDistro: "fedora",
			wantOthers: []PackageManager{
				{Name: ManagerAPT, Path: "/usr/bin/apt-get"},
				{Name: ManagerDNF, Path: "/usr/bin/dnf"},
			},
			wantReason: "no supported package manager found (found: apt, dnf)",
			wantString: "Fedora Linux 41 (linux/amd64), package manager: none (found: apt, dnf, unsupported)",
		},
		{
			name: "arch with pacman",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("arch")},
				onPath: map[string]string{"pacman": "/usr/bin/pacman"},
			},
			wantDistro: "arch",
			wantOthers: []PackageManager{{Name: ManagerPacman, Path: "/usr/bin/pacman"}},
			wantReason: "no supported package manager found (found: pacman)",
			wantString: "Arch Linux (linux/amd64), package manager: none (found: pacman, unsupported)",
		},
		{
			name: "alpine without package manager on PATH",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files: map[string]string{etcOSRelease: fx("alpine")},
			},
			wantDistro: "alpine",
			wantReason: "no supported package manager found",
			wantString: "Alpine Linux 3.20.3 (linux/amd64), package manager: none",
		},
		{
			name: "mint uses apt through ID_LIKE",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("linuxmint")},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantDistro: "linuxmint",
			wantPM:     apt,
			wantString: "Linux Mint 22 (linux/amd64), package manager: apt",
		},
		{
			name: "apt used and other managers listed",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("ubuntu-24.04")},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get", "apk": "/sbin/apk"},
			},
			wantDistro: "ubuntu",
			wantPM:     apt,
			wantOthers: []PackageManager{{Name: ManagerAPK, Path: "/sbin/apk"}},
			wantString: "Ubuntu 24.04 (linux/amd64), package manager: apt",
		},
		{
			name: "os-release only in /usr/lib",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{libOSRelease: fx("debian-12")},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantDistro: "debian",
			wantPM:     apt,
			wantString: "Debian GNU/Linux 12 (linux/amd64), package manager: apt",
		},
		{
			name: "/etc/os-release wins over /usr/lib",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files: map[string]string{
					etcOSRelease: fx("ubuntu-24.04"),
					libOSRelease: fx("debian-12"),
				},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantDistro: "ubuntu",
			wantPM:     apt,
			wantString: "Ubuntu 24.04 (linux/amd64), package manager: apt",
		},
		{
			name: "no os-release at all",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantOthers: []PackageManager{{Name: ManagerAPT, Path: "/usr/bin/apt-get"}},
			wantReason: "cannot identify the Linux distribution: no os-release file found (found: apt)",
			wantString: "linux/amd64, package manager: none (found: apt, unsupported)",
		},
		{
			name: "macOS arm64 with brew on PATH",
			sys: fakeSystem{
				goos: "darwin", goarch: "arm64",
				onPath:  map[string]string{"brew": "/opt/homebrew/bin/brew"},
				outputs: map[string]string{swVersCommand: "15.1\n"},
			},
			wantDistro: "macos",
			wantPM:     PackageManager{Name: ManagerBrew, Path: "/opt/homebrew/bin/brew", Supported: true},
			wantString: "macOS 15.1 (darwin/arm64), package manager: brew",
		},
		{
			name: "macOS arm64 with brew only at /opt/homebrew",
			sys: fakeSystem{
				goos: "darwin", goarch: "arm64",
				stats:   map[string]fs.FileMode{brewARM64Path: modeExecutable, brewAMD64Path: modeExecutable},
				outputs: map[string]string{swVersCommand: "14.6.1"},
			},
			wantDistro: "macos",
			wantPM:     PackageManager{Name: ManagerBrew, Path: brewARM64Path, Supported: true},
			wantString: "macOS 14.6.1 (darwin/arm64), package manager: brew",
		},
		{
			name: "macOS amd64 prefers /usr/local",
			sys: fakeSystem{
				goos: "darwin", goarch: "amd64",
				stats:   map[string]fs.FileMode{brewARM64Path: modeExecutable, brewAMD64Path: modeExecutable},
				outputs: map[string]string{swVersCommand: "13.7"},
			},
			wantDistro: "macos",
			wantPM:     PackageManager{Name: ManagerBrew, Path: brewAMD64Path, Supported: true},
			wantString: "macOS 13.7 (darwin/amd64), package manager: brew",
		},
		{
			name: "macOS skips a brew directory and a non-executable brew",
			sys: fakeSystem{
				goos: "darwin", goarch: "arm64",
				stats:   map[string]fs.FileMode{brewARM64Path: modeDir, brewAMD64Path: modeReadOnly},
				outputs: map[string]string{swVersCommand: "15.1"},
			},
			wantDistro: "macos",
			wantReason: "brew not found; install Homebrew from https://brew.sh",
			wantString: "macOS 15.1 (darwin/arm64), package manager: none",
		},
		{
			name: "macOS falls back past a brew directory",
			sys: fakeSystem{
				goos: "darwin", goarch: "arm64",
				stats:   map[string]fs.FileMode{brewARM64Path: modeDir, brewAMD64Path: modeExecutable},
				outputs: map[string]string{swVersCommand: "15.1"},
			},
			wantDistro: "macos",
			wantPM:     PackageManager{Name: ManagerBrew, Path: brewAMD64Path, Supported: true},
			wantString: "macOS 15.1 (darwin/arm64), package manager: brew",
		},
		{
			name: "macOS without brew nor sw_vers",
			sys: fakeSystem{
				goos: "darwin", goarch: "arm64",
			},
			wantDistro: "macos",
			wantReason: "brew not found; install Homebrew from https://brew.sh",
			wantString: "macOS (darwin/arm64), package manager: none",
		},
		{
			name: "windows",
			sys: fakeSystem{
				goos: "windows", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("ubuntu-24.04")},
				onPath: map[string]string{"apt-get": `C:\apt-get.exe`},
			},
			wantReason: `unsupported OS "windows"; valise supports linux and darwin`,
			wantString: "windows/amd64, package manager: none",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, err := Detect(tt.sys)
			if err != nil {
				t.Fatalf("Detect() error: %v", err)
			}
			if p.OS != tt.sys.goos || p.Arch != tt.sys.goarch {
				t.Errorf("OS/Arch = %s/%s, want %s/%s", p.OS, p.Arch, tt.sys.goos, tt.sys.goarch)
			}
			if p.Distro.ID != tt.wantDistro {
				t.Errorf("Distro.ID = %q, want %q", p.Distro.ID, tt.wantDistro)
			}
			if p.WSL != tt.wantWSL {
				t.Errorf("WSL = %v, want %v", p.WSL, tt.wantWSL)
			}
			if p.PackageManager != tt.wantPM {
				t.Errorf("PackageManager = %+v, want %+v", p.PackageManager, tt.wantPM)
			}
			if !reflect.DeepEqual(p.Others, tt.wantOthers) {
				t.Errorf("Others = %+v, want %+v", p.Others, tt.wantOthers)
			}
			ok, reason := p.Supported()
			if ok != (tt.wantReason == "") || reason != tt.wantReason {
				t.Errorf("Supported() = %v, %q, want reason %q", ok, reason, tt.wantReason)
			}
			if got := p.String(); got != tt.wantString {
				t.Errorf("String() = %q, want %q", got, tt.wantString)
			}
		})
	}
}

func TestDetectUnreadableOSRelease(t *testing.T) {
	t.Parallel()
	sys := fakeSystem{
		goos: "linux", goarch: "amd64",
		fileErrs: map[string]error{etcOSRelease: fs.ErrPermission},
		files:    map[string]string{libOSRelease: fixtureLoader(t)("debian-12")},
	}
	_, err := Detect(sys)
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("Detect() error = %v, want fs.ErrPermission", err)
	}
}

func TestDetectSystemd(t *testing.T) {
	t.Parallel()
	fx := fixtureLoader(t)
	debian := map[string]string{etcOSRelease: fx("debian-12"), kernelReleasePath: wsl2Kernel}
	tests := []struct {
		name string
		sys  fakeSystem
		want bool
	}{
		{
			name: "linux booted with systemd",
			sys:  fakeSystem{goos: "linux", goarch: "amd64", files: debian, stats: map[string]fs.FileMode{systemdRuntimeDir: modeDir}},
			want: true,
		},
		{
			name: "linux without systemd",
			sys:  fakeSystem{goos: "linux", goarch: "amd64", files: debian},
		},
		{
			name: "a file where the systemd directory should be",
			sys:  fakeSystem{goos: "linux", goarch: "amd64", files: debian, stats: map[string]fs.FileMode{systemdRuntimeDir: modeReadOnly}},
		},
		{
			name: "macOS never has systemd",
			sys: fakeSystem{
				goos: "darwin", goarch: "arm64",
				onPath: map[string]string{"brew": "/opt/homebrew/bin/brew"},
				stats:  map[string]fs.FileMode{systemdRuntimeDir: modeDir},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, err := Detect(tt.sys)
			if err != nil {
				t.Fatalf("Detect() error: %v", err)
			}
			if p.Systemd != tt.want {
				t.Errorf("Systemd = %v, want %v", p.Systemd, tt.want)
			}
		})
	}
}
