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
			name: "ubuntu on WSL2 with systemd, which names WSL as its container",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files: map[string]string{
					etcOSRelease: fx("ubuntu-24.04"), kernelReleasePath: wsl2Kernel, "/run/systemd/container": "wsl\n",
				},
				stats:  map[string]fs.FileMode{systemdRuntimeDir: modeDir},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantDistro: "ubuntu",
			wantWSL:    true,
			wantPM:     apt,
			wantString: "Ubuntu 24.04 (linux/amd64, WSL), package manager: apt",
		},
		{
			name: "docker container on WSL2 is not WSL",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("ubuntu-24.04"), kernelReleasePath: wsl2Kernel},
				stats:  map[string]fs.FileMode{"/.dockerenv": modeReadOnly},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantDistro: "ubuntu",
			wantPM:     apt,
			wantString: "Ubuntu 24.04 (linux/amd64), package manager: apt",
		},
		{
			name: "podman container on WSL2 is not WSL",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("ubuntu-24.04"), kernelReleasePath: wsl2Kernel},
				stats:  map[string]fs.FileMode{"/run/.containerenv": modeReadOnly},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantDistro: "ubuntu",
			wantPM:     apt,
			wantString: "Ubuntu 24.04 (linux/amd64), package manager: apt",
		},
		{
			name: "systemd-nspawn container on WSL2 is not WSL",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files: map[string]string{
					etcOSRelease: fx("ubuntu-24.04"), kernelReleasePath: wsl2Kernel, "/run/systemd/container": "systemd-nspawn\n",
				},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantDistro: "ubuntu",
			wantPM:     apt,
			wantString: "Ubuntu 24.04 (linux/amd64), package manager: apt",
		},
		{
			name: "container variable on WSL2 is not WSL",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("ubuntu-24.04"), kernelReleasePath: wsl2Kernel},
				env:    map[string]string{"container": "podman"},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantDistro: "ubuntu",
			wantPM:     apt,
			wantString: "Ubuntu 24.04 (linux/amd64), package manager: apt",
		},
		{
			name: "container variable naming WSL is WSL",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("ubuntu-24.04"), kernelReleasePath: wsl2Kernel},
				env:    map[string]string{"container": "wsl"},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantDistro: "ubuntu",
			wantWSL:    true,
			wantPM:     apt,
			wantString: "Ubuntu 24.04 (linux/amd64, WSL), package manager: apt",
		},
		{
			name: "docker container on a native kernel is not WSL",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("ubuntu-24.04"), kernelReleasePath: nativeKernel},
				stats:  map[string]fs.FileMode{"/.dockerenv": modeReadOnly},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"},
			},
			wantDistro: "ubuntu",
			wantPM:     apt,
			wantString: "Ubuntu 24.04 (linux/amd64), package manager: apt",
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
			wantPM:     PackageManager{Name: ManagerDNF, Path: "/usr/bin/dnf", Supported: true},
			wantOthers: []PackageManager{{Name: ManagerYum, Path: "/usr/bin/yum"}},
			wantString: "Fedora Linux 41 (linux/amd64), package manager: dnf",
		},
		{
			name: "fedora on WSL2",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("fedora-41"), kernelReleasePath: wsl2Kernel},
				onPath: map[string]string{"dnf": "/usr/bin/dnf"},
			},
			wantDistro: "fedora",
			wantWSL:    true,
			wantPM:     PackageManager{Name: ManagerDNF, Path: "/usr/bin/dnf", Supported: true},
			wantString: "Fedora Linux 41 (linux/amd64, WSL), package manager: dnf",
		},
		{
			name: "apt-get on fedora is reported, not used",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("fedora-41")},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get", "dnf": "/usr/bin/dnf"},
			},
			wantDistro: "fedora",
			wantPM:     PackageManager{Name: ManagerDNF, Path: "/usr/bin/dnf", Supported: true},
			wantOthers: []PackageManager{{Name: ManagerAPT, Path: "/usr/bin/apt-get"}},
			wantString: "Fedora Linux 41 (linux/amd64), package manager: dnf",
		},
		{
			name: "fedora without dnf",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("fedora-41")},
				onPath: map[string]string{"yum": "/usr/bin/yum"},
			},
			wantDistro: "fedora",
			wantOthers: []PackageManager{{Name: ManagerYum, Path: "/usr/bin/yum"}},
			wantReason: "dnf not found on Fedora (found: yum)",
			wantString: "Fedora Linux 41 (linux/amd64), package manager: none (found: yum, unsupported)",
		},
		{
			name: "rocky with dnf stays unsupported",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("rocky-9")},
				onPath: map[string]string{"dnf": "/usr/bin/dnf", "yum": "/usr/bin/yum"},
			},
			wantDistro: "rocky",
			wantOthers: []PackageManager{
				{Name: ManagerDNF, Path: "/usr/bin/dnf"},
				{Name: ManagerYum, Path: "/usr/bin/yum"},
			},
			wantReason: "no supported package manager found (found: dnf, yum)",
			wantString: "Rocky Linux 9.5 (linux/amd64), package manager: none (found: dnf, yum, unsupported)",
		},
		{
			name: "arch with pacman",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("arch")},
				onPath: map[string]string{"pacman": "/usr/bin/pacman"},
			},
			wantDistro: "arch",
			wantPM:     PackageManager{Name: ManagerPacman, Path: "/usr/bin/pacman", Supported: true},
			wantString: "Arch Linux (linux/amd64), package manager: pacman",
		},
		{
			name: "fedora silverblue by its variant",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("fedora-silverblue-43")},
				onPath: map[string]string{"dnf": "/usr/bin/dnf"},
			},
			wantDistro: "fedora",
			wantOthers: []PackageManager{{Name: ManagerDNF, Path: "/usr/bin/dnf"}},
			wantReason: "this system runs from a read-only ostree image, such as Fedora Silverblue or CoreOS, which " +
				"valise does not change; use a container such as toolbox or distrobox instead (found: dnf)",
			wantString: "Fedora Linux 43 (linux/amd64), package manager: none (found: dnf, unsupported)",
		},
		{
			name: "fedora booted from ostree",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("fedora-41")},
				stats:  map[string]fs.FileMode{ostreeBootedPath: 0o644},
				onPath: map[string]string{"dnf": "/usr/bin/dnf"},
			},
			wantDistro: "fedora",
			wantOthers: []PackageManager{{Name: ManagerDNF, Path: "/usr/bin/dnf"}},
			wantReason: "this system runs from a read-only ostree image, such as Fedora Silverblue or CoreOS, which " +
				"valise does not change; use a container such as toolbox or distrobox instead (found: dnf)",
			wantString: "Fedora Linux 41 (linux/amd64), package manager: none (found: dnf, unsupported)",
		},
		{
			name: "steamos with pacman",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("steamos")},
				onPath: map[string]string{"pacman": "/usr/bin/pacman"},
			},
			wantDistro: "steamos",
			wantOthers: []PackageManager{{Name: ManagerPacman, Path: "/usr/bin/pacman"}},
			wantReason: "SteamOS runs from a read-only system image, which pacman does not change durably; " +
				"use a container such as toolbox or distrobox instead (found: pacman)",
			wantString: "SteamOS 3.7.13 (linux/amd64), package manager: none (found: pacman, unsupported)",
		},
		{
			name: "manjaro uses pacman through ID_LIKE",
			sys: fakeSystem{
				goos: "linux", goarch: "arm64",
				files:  map[string]string{etcOSRelease: fx("manjaro")},
				onPath: map[string]string{"pacman": "/usr/bin/pacman"},
			},
			wantDistro: "manjaro",
			wantPM:     PackageManager{Name: ManagerPacman, Path: "/usr/bin/pacman", Supported: true},
			wantString: "Manjaro Linux (linux/arm64), package manager: pacman",
		},
		{
			name: "pacman on debian is reported, not used",
			sys: fakeSystem{
				goos: "linux", goarch: "amd64",
				files:  map[string]string{etcOSRelease: fx("debian-12")},
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get", "pacman": "/usr/bin/pacman"},
			},
			wantDistro: "debian",
			wantPM:     apt,
			wantOthers: []PackageManager{{Name: ManagerPacman, Path: "/usr/bin/pacman"}},
			wantString: "Debian GNU/Linux 12 (linux/amd64), package manager: apt",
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

func TestDetectDebArch(t *testing.T) {
	t.Parallel()
	fx := fixtureLoader(t)
	debian := map[string]string{etcOSRelease: fx("debian-12")}
	withDpkg := map[string]string{"apt-get": "/usr/bin/apt-get", "dpkg": "/usr/bin/dpkg"}
	const printArch = "/usr/bin/dpkg --print-architecture"
	tests := []struct {
		name         string
		sys          fakeSystem
		want         string
		wantFallback string
	}{
		{
			name: "dpkg names the architecture of the system, not of valise",
			sys: fakeSystem{goos: "linux", goarch: "arm64", files: debian, onPath: withDpkg,
				outputs: map[string]string{printArch: "armhf\n"}},
			want: "armhf",
		},
		{
			name: "without dpkg, the architecture of valise",
			sys: fakeSystem{goos: "linux", goarch: "arm", files: debian,
				onPath: map[string]string{"apt-get": "/usr/bin/apt-get"}},
			want: "armhf", wantFallback: "dpkg --print-architecture: exec: \"dpkg\": executable file not found in $PATH",
		},
		{
			name: "dpkg fails",
			sys:  fakeSystem{goos: "linux", goarch: "mips64le", files: debian, onPath: withDpkg},
			want: "mips64el", wantFallback: "dpkg --print-architecture: exec: \"/usr/bin/dpkg\": executable file not found in $PATH",
		},
		{
			name: "dpkg prints something else",
			sys: fakeSystem{goos: "linux", goarch: "amd64", files: debian, onPath: withDpkg,
				outputs: map[string]string{printArch: "amd64\nSigned-By: /tmp/key\n"}},
			want: "amd64", wantFallback: `dpkg --print-architecture: unexpected output "amd64\nSigned-By: /tmp/key"`,
		},
		{
			name: "not asked without apt",
			sys: fakeSystem{goos: "linux", goarch: "amd64", files: map[string]string{etcOSRelease: fx("fedora-41")},
				onPath: map[string]string{"dnf": "/usr/bin/dnf", "dpkg": "/usr/bin/dpkg"}, outputs: map[string]string{printArch: "amd64"}},
		},
		{
			name: "not asked on macOS",
			sys: fakeSystem{goos: "darwin", goarch: "arm64",
				onPath: map[string]string{"brew": "/opt/homebrew/bin/brew", "dpkg": "/usr/bin/dpkg"}, outputs: map[string]string{printArch: "arm64"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, err := Detect(tt.sys)
			if err != nil {
				t.Fatalf("Detect() error: %v", err)
			}
			if p.DebArch != tt.want || p.DebArchFallback != tt.wantFallback {
				t.Errorf("DebArch, DebArchFallback = %q, %q; want %q, %q", p.DebArch, p.DebArchFallback, tt.want, tt.wantFallback)
			}
		})
	}
}

func TestDebianArch(t *testing.T) {
	t.Parallel()
	for goarch, want := range map[string]string{
		"amd64": "amd64", "arm64": "arm64", "arm": "armhf", "386": "i386", "ppc64le": "ppc64el",
		"mips64le": "mips64el", "mipsle": "mipsel", "riscv64": "riscv64", "s390x": "s390x", "": "",
	} {
		if got := DebianArch(goarch); got != want {
			t.Errorf("DebianArch(%q) = %q, want %q", goarch, got, want)
		}
	}
}
