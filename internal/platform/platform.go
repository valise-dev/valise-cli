// Package platform detects the machine valise runs on: operating system,
// architecture, Linux distribution, WSL, init system and package manager.
//
// Detection only reads the system through the System interface, so it can be
// tested with a fake. OSSystem is the implementation backed by the real
// machine.
package platform

import (
	"fmt"
	"slices"
	"strings"
)

// Operating systems supported by valise, as reported by runtime.GOOS.
const (
	OSLinux  = "linux"
	OSDarwin = "darwin"
)

// ManagerName identifies a package manager.
type ManagerName string

// Package managers valise supports: apt on Debian-based Linux and Homebrew on
// macOS.
const (
	ManagerAPT  ManagerName = "apt"
	ManagerBrew ManagerName = "brew"
)

// Package managers valise recognises but cannot use yet.
const (
	ManagerDNF    ManagerName = "dnf"
	ManagerYum    ManagerName = "yum"
	ManagerPacman ManagerName = "pacman"
	ManagerZypper ManagerName = "zypper"
	ManagerAPK    ManagerName = "apk"
)

// Platform describes the machine valise runs on.
type Platform struct {
	// OS is the operating system as reported by runtime.GOOS ("linux",
	// "darwin", "windows", ...).
	OS string
	// Arch is the architecture as reported by runtime.GOARCH ("amd64",
	// "arm64", ...): the one valise was built for.
	Arch string
	// DebArch is the Debian architecture of the machine, as dpkg
	// --print-architecture prints it ("amd64", "armhf", "i386", ...), on
	// Linux with apt; empty elsewhere. It names the packages apt installs,
	// which may differ from Arch, such as an armhf system running an arm64
	// kernel and valise build.
	DebArch string
	// DebArchFallback, when not empty, says why DebArch could not be
	// asked to dpkg and was derived from Arch instead.
	DebArchFallback string
	// Distro identifies the Linux distribution, or macOS. It is the zero value
	// when it cannot be identified.
	Distro Distro
	// WSL is true when Linux runs inside Windows Subsystem for Linux.
	WSL bool
	// Systemd is true when Linux was booted with systemd as its init
	// system, so services can be managed with systemctl. It is false on
	// macOS, and on Linux without systemd, such as WSL with systemd turned
	// off or most containers.
	Systemd bool
	// PackageManager is the package manager valise uses: apt on Debian-based
	// Linux or brew on macOS. It is the zero value when none is usable, so a
	// non-empty Name means valise can install packages with it.
	PackageManager PackageManager
	// Others lists the package managers found that valise does not use, all
	// with Supported false: dnf, yum, pacman, zypper, apk, or apt-get on a
	// distribution that is not Debian-based. They explain why the platform
	// is not supported.
	Others []PackageManager
}

// Distro identifies an operating system release. On Linux it comes from
// os-release; on macOS ID is "macos" and Name is "macOS".
type Distro struct {
	// ID is a lowercase identifier such as "ubuntu", "debian" or "fedora".
	ID string
	// IDLike lists the IDs of the distributions this one derives from, closest
	// first, such as ["ubuntu", "debian"] for Linux Mint.
	IDLike []string
	// Name is the distribution name without version, such as "Ubuntu".
	Name string
	// VersionID is the version number, such as "24.04". It may be empty on
	// rolling releases.
	VersionID string
	// VersionCodename is the release codename, such as "noble". It may be
	// empty.
	VersionCodename string
	// PrettyName is the full name for display, such as "Ubuntu 24.04.1 LTS".
	PrettyName string
}

// PackageManager is a package manager found on the machine.
type PackageManager struct {
	// Name identifies the package manager.
	Name ManagerName
	// Path is the absolute path of its executable. For apt it is the path of
	// apt-get, the command meant for scripts.
	Path string
	// Supported is true when valise can install packages with it.
	Supported bool
}

// debianFamily holds the IDs that make a distribution Debian-based.
var debianFamily = []string{"debian", "ubuntu"}

// IsDebianBased reports whether the distribution is Debian, Ubuntu or derives
// from one of them.
func (d Distro) IsDebianBased() bool {
	if slices.Contains(debianFamily, d.ID) {
		return true
	}
	return slices.ContainsFunc(d.IDLike, func(id string) bool {
		return slices.Contains(debianFamily, id)
	})
}

// label returns the name and version for display, such as "Ubuntu 24.04".
func (d Distro) label() string {
	return strings.TrimSpace(d.Name + " " + d.VersionID)
}

// Supported reports whether valise can manage this machine. When it cannot,
// the second value explains why.
func (p Platform) Supported() (bool, string) {
	if p.OS != OSLinux && p.OS != OSDarwin {
		return false, fmt.Sprintf("unsupported OS %q; valise supports %s and %s", p.OS, OSLinux, OSDarwin)
	}
	if p.PackageManager.Name != "" {
		return true, ""
	}
	var reason string
	switch {
	case p.OS == OSDarwin:
		reason = "brew not found; install Homebrew from https://brew.sh"
	case p.Distro.ID == "":
		reason = "cannot identify the Linux distribution: no os-release file found"
	case p.Distro.IsDebianBased():
		reason = "apt not found on a Debian-based system"
	default:
		reason = "no supported package manager found"
	}
	if len(p.Others) > 0 {
		reason += " (found: " + p.otherNames() + ")"
	}
	return false, reason
}

// otherNames lists the names of Others, comma-separated.
func (p Platform) otherNames() string {
	names := make([]string, len(p.Others))
	for i, m := range p.Others {
		names[i] = string(m.Name)
	}
	return strings.Join(names, ", ")
}

// String describes the platform in one line, such as
// "Ubuntu 24.04 (linux/amd64, WSL), package manager: apt" or
// "Fedora Linux 41 (linux/amd64), package manager: none (found: dnf, unsupported)".
func (p Platform) String() string {
	target := p.OS + "/" + p.Arch
	if p.WSL {
		target += ", WSL"
	}
	var b strings.Builder
	if label := p.Distro.label(); label != "" {
		b.WriteString(label + " (" + target + ")")
	} else {
		b.WriteString(target)
	}
	b.WriteString(", package manager: ")
	switch {
	case p.PackageManager.Name != "":
		b.WriteString(string(p.PackageManager.Name))
	case len(p.Others) > 0:
		b.WriteString("none (found: " + p.otherNames() + ", unsupported)")
	default:
		b.WriteString("none")
	}
	return b.String()
}
