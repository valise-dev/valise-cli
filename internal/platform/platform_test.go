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
			name:       "fedora without dnf",
			p:          Platform{OS: "linux", Distro: Distro{ID: "fedora"}},
			wantReason: "dnf not found on Fedora",
		},
		{
			name:       "manjaro without pacman",
			p:          Platform{OS: "linux", Distro: Distro{ID: "manjaro", IDLike: []string{"arch"}}},
			wantReason: "pacman not found on an Arch-based system",
		},
		{
			name: "rocky with dnf",
			p: Platform{
				OS: "linux", Distro: Distro{ID: "rocky", IDLike: []string{"rhel", "centos", "fedora"}},
				Others: []PackageManager{{Name: ManagerDNF}},
			},
			wantReason: "no supported package manager found (found: dnf)",
		},
		{
			name:       "linux with dnf",
			p:          Platform{OS: "linux", Distro: Distro{ID: "fedora"}, PackageManager: PackageManager{Name: ManagerDNF, Supported: true}},
			wantOK:     true,
			wantReason: "",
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
				Distro:         Distro{Name: "Arch Linux"},
				PackageManager: PackageManager{Name: ManagerPacman, Supported: true},
			},
			want: "Arch Linux (linux/arm64), package manager: pacman",
		},
		{
			name: "unsupported manager listed",
			p: Platform{
				OS: "linux", Arch: "amd64",
				Distro: Distro{Name: "Rocky Linux", VersionID: "9.5"},
				Others: []PackageManager{{Name: ManagerDNF}},
			},
			want: "Rocky Linux 9.5 (linux/amd64), package manager: none (found: dnf, unsupported)",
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

func TestDistroIsUbuntuBased(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		d    Distro
		want bool
	}{
		{Distro{ID: "ubuntu", IDLike: []string{"debian"}}, true},
		{Distro{ID: "linuxmint", IDLike: []string{"ubuntu", "debian"}}, true},
		{Distro{ID: "debian"}, false},
		{Distro{ID: "arch"}, false},
		{Distro{}, false},
	} {
		if got := tt.d.IsUbuntuBased(); got != tt.want {
			t.Errorf("%+v.IsUbuntuBased() = %v, want %v", tt.d, got, tt.want)
		}
	}
}

func TestDistroFamilies(t *testing.T) {
	t.Parallel()
	tests := []struct {
		d            Distro
		fedora, arch bool
	}{
		{d: Distro{ID: "fedora"}, fedora: true},
		{d: Distro{ID: "rocky", IDLike: []string{"rhel", "centos", "fedora"}}},
		{d: Distro{ID: "almalinux", IDLike: []string{"rhel", "centos", "fedora"}}},
		{d: Distro{ID: "nobara", IDLike: []string{"fedora"}}},
		{d: Distro{ID: "arch"}, arch: true},
		{d: Distro{ID: "manjaro", IDLike: []string{"arch"}}, arch: true},
		{d: Distro{ID: "endeavouros", IDLike: []string{"arch"}}, arch: true},
		{d: Distro{ID: "archarm"}},
		{d: Distro{ID: "debian"}},
		{d: Distro{}},
	}
	for _, tt := range tests {
		if got := tt.d.IsFedora(); got != tt.fedora {
			t.Errorf("%+v.IsFedora() = %v, want %v", tt.d, got, tt.fedora)
		}
		if got := tt.d.IsArchBased(); got != tt.arch {
			t.Errorf("%+v.IsArchBased() = %v, want %v", tt.d, got, tt.arch)
		}
	}
}

func TestImageBasedDistros(t *testing.T) {
	t.Parallel()
	tests := []struct {
		d                     Distro
		fedoraAtomic, steamOS bool
	}{
		{d: Distro{ID: "fedora", VariantID: "silverblue"}, fedoraAtomic: true},
		{d: Distro{ID: "fedora", VariantID: "kinoite"}, fedoraAtomic: true},
		{d: Distro{ID: "fedora", VariantID: "coreos"}, fedoraAtomic: true},
		{d: Distro{ID: "fedora", VariantID: "iot"}, fedoraAtomic: true},
		{d: Distro{ID: "fedora", VariantID: "budgie-atomic"}, fedoraAtomic: true},
		{d: Distro{ID: "fedora", VariantID: "workstation"}},
		{d: Distro{ID: "fedora", VariantID: "container"}},
		{d: Distro{ID: "fedora"}},
		{d: Distro{ID: "bazzite", IDLike: []string{"fedora"}, VariantID: "kinoite"}},
		{d: Distro{ID: "steamos", IDLike: []string{"arch"}}, steamOS: true},
		{d: Distro{ID: "arch"}},
	}
	for _, tt := range tests {
		if got := tt.d.IsFedoraAtomic(); got != tt.fedoraAtomic {
			t.Errorf("%+v.IsFedoraAtomic() = %v, want %v", tt.d, got, tt.fedoraAtomic)
		}
		if got := tt.d.IsSteamOS(); got != tt.steamOS {
			t.Errorf("%+v.IsSteamOS() = %v, want %v", tt.d, got, tt.steamOS)
		}
	}
}

func TestManagesSystemdUnits(t *testing.T) {
	t.Parallel()
	for _, m := range []ManagerName{ManagerAPT, ManagerDNF, ManagerPacman} {
		if !m.ManagesSystemdUnits() {
			t.Errorf("%s.ManagesSystemdUnits() = false, want true", m)
		}
	}
	for _, m := range []ManagerName{ManagerBrew, ManagerYum, ManagerZypper, ManagerAPK, ""} {
		if m.ManagesSystemdUnits() {
			t.Errorf("%q.ManagesSystemdUnits() = true, want false", m)
		}
	}
}

func TestRPMArch(t *testing.T) {
	t.Parallel()
	for goarch, want := range map[string]string{
		"amd64": "x86_64", "arm64": "aarch64", "386": "i686", "arm": "armv7hl",
		"ppc64le": "ppc64le", "s390x": "s390x", "riscv64": "riscv64", "": "",
	} {
		if got := RPMArch(goarch); got != want {
			t.Errorf("RPMArch(%q) = %q, want %q", goarch, got, want)
		}
	}
}
