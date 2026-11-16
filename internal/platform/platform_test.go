package platform

import "testing"

func TestPlatformSupported(t *testing.T) {
	t.Parallel()
	ubuntu := Distro{ID: "ubuntu", IDLike: []string{"debian"}, Name: "Ubuntu", VersionID: "24.04"}
	tests := []struct {
		name       string
		p          Platform
		wantOK     bool
		wantReason string
	}{
		{
			name:   "linux with apt",
			p:      Platform{OS: "linux", Distro: ubuntu, PackageManager: PackageManager{Name: "apt", Supported: true}},
			wantOK: true,
		},
		{
			name:   "darwin with brew",
			p:      Platform{OS: "darwin", PackageManager: PackageManager{Name: "brew", Supported: true}},
			wantOK: true,
		},
		{
			name:       "windows",
			p:          Platform{OS: "windows"},
			wantReason: `unsupported OS "windows"; valise supports linux and darwin`,
		},
		{
			name:       "freebsd even with a package manager",
			p:          Platform{OS: "freebsd", PackageManager: PackageManager{Name: "pkg", Supported: true}},
			wantReason: `unsupported OS "freebsd"; valise supports linux and darwin`,
		},
		{
			name:       "debian-based without apt but with another manager",
			p:          Platform{OS: "linux", Distro: ubuntu, Others: []PackageManager{{Name: ManagerAPK}}},
			wantReason: "apt not found on a Debian-based system (found: apk)",
		},
		{
			name: "unsupported managers",
			p: Platform{
				OS: "linux", Distro: Distro{ID: "opensuse-tumbleweed"},
				Others: []PackageManager{{Name: ManagerZypper}, {Name: ManagerDNF}},
			},
			wantReason: "no supported package manager found (found: zypper, dnf)",
		},
		{
			name:       "darwin without brew",
			p:          Platform{OS: "darwin", Distro: Distro{ID: "macos"}},
			wantReason: "brew not found; install Homebrew from https://brew.sh",
		},
		{
			name:       "linux without os-release",
			p:          Platform{OS: "linux"},
			wantReason: "cannot identify the Linux distribution: no os-release file found",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ok, reason := tt.p.Supported()
			if ok != tt.wantOK || reason != tt.wantReason {
				t.Errorf("Supported() = %v, %q, want %v, %q", ok, reason, tt.wantOK, tt.wantReason)
			}
		})
	}
}

func TestPlatformString(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		p    Platform
		want string
	}{
		{
			name: "ubuntu on WSL",
			p: Platform{
				OS: "linux", Arch: "amd64", WSL: true,
				Distro:         Distro{Name: "Ubuntu", VersionID: "24.04"},
				PackageManager: PackageManager{Name: "apt", Supported: true},
			},
			want: "Ubuntu 24.04 (linux/amd64, WSL), package manager: apt",
		},
		{
			name: "rolling release without version",
			p: Platform{
				OS: "linux", Arch: "arm64",
				Distro: Distro{Name: "Arch Linux"},
				Others: []PackageManager{{Name: ManagerPacman}},
			},
			want: "Arch Linux (linux/arm64), package manager: none (found: pacman, unsupported)",
		},
		{
			name: "used manager hides the others",
			p: Platform{
				OS: "linux", Arch: "amd64",
				Distro:         Distro{Name: "Ubuntu", VersionID: "24.04"},
				PackageManager: PackageManager{Name: ManagerAPT, Supported: true},
				Others:         []PackageManager{{Name: ManagerAPK}},
			},
			want: "Ubuntu 24.04 (linux/amd64), package manager: apt",
		},
		{
			name: "unknown distribution on WSL",
			p:    Platform{OS: "linux", Arch: "amd64", WSL: true},
			want: "linux/amd64, WSL, package manager: none",
		},
		{
			name: "macOS",
			p: Platform{
				OS: "darwin", Arch: "arm64",
				Distro:         Distro{ID: "macos", Name: "macOS", VersionID: "15.1"},
				PackageManager: PackageManager{Name: "brew", Supported: true},
			},
			want: "macOS 15.1 (darwin/arm64), package manager: brew",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.p.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDistroIsDebianBased(t *testing.T) {
	t.Parallel()
	tests := []struct {
		d    Distro
		want bool
	}{
		{Distro{ID: "debian"}, true},
		{Distro{ID: "ubuntu", IDLike: []string{"debian"}}, true},
		{Distro{ID: "linuxmint", IDLike: []string{"ubuntu", "debian"}}, true},
		{Distro{ID: "pop", IDLike: []string{"ubuntu"}}, true},
		{Distro{ID: "fedora"}, false},
		{Distro{ID: "rocky", IDLike: []string{"rhel", "centos", "fedora"}}, false},
		{Distro{}, false},
	}
	for _, tt := range tests {
		if got := tt.d.IsDebianBased(); got != tt.want {
			t.Errorf("%+v.IsDebianBased() = %v, want %v", tt.d, got, tt.want)
		}
	}
}
