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

// Package managers valise supports: apt on Debian-based Linux, dnf on
// Fedora, pacman on Arch-based Linux and Homebrew on macOS.
const (
	ManagerAPT    ManagerName = "apt"
	ManagerDNF    ManagerName = "dnf"
	ManagerPacman ManagerName = "pacman"
	ManagerBrew   ManagerName = "brew"
)

// Package managers valise recognises but cannot use yet.
const (
	ManagerYum    ManagerName = "yum"
	ManagerZypper ManagerName = "zypper"
	ManagerAPK    ManagerName = "apk"
)

// ManagesSystemdUnits reports whether m is a Linux package manager whose
// tools run as systemd units (apt, dnf, pacman), managed with systemctl.
// Homebrew services are managed with brew services instead.
func (m ManagerName) ManagesSystemdUnits() bool {
	return m == ManagerAPT || m == ManagerDNF || m == ManagerPacman
}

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
	// WSL is true when Linux runs inside Windows Subsystem for Linux, and
	// not in a container running on its kernel.
	WSL bool
	// ImageBased is true when Linux runs from a read-only system image that
	// its package manager does not change in place: an ostree deployment
	// (Fedora Atomic desktops such as Silverblue, Fedora CoreOS and IoT) or
	// SteamOS. valise installs nothing there.
	ImageBased bool
	// Systemd is true when Linux was booted with systemd as its init
	// system, so services can be managed with systemctl. It is false on
	// macOS, and on Linux without systemd, such as WSL with systemd turned
	// off or most containers.
	Systemd bool
	// PackageManager is the package manager valise uses: apt on Debian-based
	// Linux, dnf on Fedora, pacman on Arch-based Linux or brew on macOS. It
	// is the zero value when none is usable, so a non-empty Name means valise
	// can install packages with it.
	PackageManager PackageManager
	// Others lists the package managers found that valise does not use, all
	// with Supported false: yum, zypper, apk, or apt-get, dnf or pacman on a
	// distribution of another family (such as dnf on Rocky Linux). They
	// explain why the platform is not supported.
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
	// VariantID is the lowercase edition or variant, such as "workstation"
	// or "silverblue" on Fedora. It may be empty.
	VariantID string
}

// PackageManager is a package manager found on the machine.
type PackageManager struct {
	// Name identifies the package manager.
	Name ManagerName
	// Path is the absolute path of its executable. For apt it is the path of
	// apt-get, the command meant for scripts; for dnf the path of dnf, which
	// is dnf5 on current Fedora releases.
	Path string
	// Supported is true when valise can install packages with it.
	Supported bool
}

// debianFamily holds the IDs that make a distribution Debian-based.
var debianFamily = []string{"debian", "ubuntu"}

// IsDebianBased reports whether the distribution is Debian, Ubuntu or derives
// from one of them.
func (d Distro) IsDebianBased() bool {
	return d.isOrDerivesFrom(debianFamily)
}

// ubuntuFamily holds the IDs that make a distribution Ubuntu-based.
var ubuntuFamily = []string{"ubuntu"}

// IsUbuntuBased reports whether the distribution is Ubuntu or derives from
// it.
func (d Distro) IsUbuntuBased() bool {
	return d.isOrDerivesFrom(ubuntuFamily)
}

// fedoraID is the os-release ID of Fedora Linux.
const fedoraID = "fedora"

// IsFedora reports whether the distribution is Fedora Linux itself. Its
// derivatives are not: RHEL, CentOS, Rocky Linux and AlmaLinux name fedora
// in ID_LIKE but have other repositories (and EPEL), with other package
// names and versions.
func (d Distro) IsFedora() bool {
	return d.ID == fedoraID
}

// steamOSID is the os-release ID of SteamOS, which derives from Arch Linux.
const steamOSID = "steamos"

// IsSteamOS reports whether the distribution is SteamOS, whose system image
// is read-only: pacman cannot install packages there durably.
func (d Distro) IsSteamOS() bool {
	return d.ID == steamOSID
}

// fedoraAtomicVariants are the VARIANT_ID values of the Fedora editions
// that run from an ostree image; others end in "-atomic", such as
// "budgie-atomic".
var fedoraAtomicVariants = []string{"silverblue", "kinoite", "sericea", "onyx", "coreos", "iot"}

// IsFedoraAtomic reports whether the distribution is an image-based
// edition of Fedora, by its VARIANT_ID, such as Silverblue or CoreOS. dnf
// cannot install packages there; rpm-ostree layers them into the image.
func (d Distro) IsFedoraAtomic() bool {
	return d.IsFedora() && (slices.Contains(fedoraAtomicVariants, d.VariantID) || strings.HasSuffix(d.VariantID, "-atomic"))
}

// imageBasedReason says why valise does not support an image-based system.
func imageBasedReason(d Distro) string {
	const container = "; use a container such as toolbox or distrobox instead"
	if d.IsSteamOS() {
		return "SteamOS runs from a read-only system image, which pacman does not change durably" + container
	}
	return "this system runs from a read-only ostree image, such as Fedora Silverblue or CoreOS, which valise " +
		"does not change" + container
}

// archFamily holds the IDs that make a distribution Arch-based.
var archFamily = []string{"arch"}

// IsArchBased reports whether the distribution is Arch Linux or derives
// from it, such as Manjaro or EndeavourOS (ID_LIKE=arch).
func (d Distro) IsArchBased() bool {
	return d.isOrDerivesFrom(archFamily)
}

// isOrDerivesFrom reports whether the ID of the distribution, or one of
// its ID_LIKE, is in family.
func (d Distro) isOrDerivesFrom(family []string) bool {
	if slices.Contains(family, d.ID) {
		return true
	}
	return slices.ContainsFunc(d.IDLike, func(id string) bool {
		return slices.Contains(family, id)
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
	case p.ImageBased:
		reason = imageBasedReason(p.Distro)
	case p.Distro.IsDebianBased():
		reason = "apt not found on a Debian-based system"
	case p.Distro.IsFedora():
		reason = "dnf not found on Fedora"
	case p.Distro.IsArchBased():
		reason = "pacman not found on an Arch-based system"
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
// "Rocky Linux 9.5 (linux/amd64), package manager: none (found: dnf, unsupported)".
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
