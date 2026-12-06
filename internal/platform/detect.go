package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
)

// osReleasePaths are the os-release locations, in order of precedence.
var osReleasePaths = []string{"/etc/os-release", "/usr/lib/os-release"}

// kernelReleasePath holds the kernel release, which names Microsoft on WSL.
const kernelReleasePath = "/proc/sys/kernel/osrelease"

// systemdRuntimeDir exists, as a directory, only when systemd is the running
// init system: this is the check sd_booted(3) documents.
const systemdRuntimeDir = "/run/systemd/system"

// linuxManager is a Linux package manager valise can use, on the
// distributions of one family.
type linuxManager struct {
	name ManagerName
	// command is the executable looked up in PATH: apt-get, the apt
	// executable meant for scripts, for apt; the name of the manager
	// otherwise.
	command string
	// supports reports whether the manager is the one of the distribution.
	supports func(Distro) bool
}

// linuxManagers are the Linux package managers valise can use, in the
// order they are looked up and reported.
var linuxManagers = []linuxManager{
	{name: ManagerAPT, command: "apt-get", supports: Distro.IsDebianBased},
	{name: ManagerDNF, command: string(ManagerDNF), supports: Distro.IsFedora},
	{name: ManagerPacman, command: string(ManagerPacman), supports: Distro.IsArchBased},
}

// unsupportedLinuxManagers are the Linux package managers valise recognises
// but cannot use yet, in the order they are reported.
var unsupportedLinuxManagers = []ManagerName{ManagerYum, ManagerZypper, ManagerAPK}

// swVers prints the macOS version.
const swVers = "/usr/bin/sw_vers"

// Detect describes the machine seen through sys. A missing file or executable
// is a normal outcome; the error is only for unexpected failures, such as an
// os-release file that exists but cannot be read.
func Detect(sys System) (Platform, error) {
	p := Platform{OS: sys.GOOS(), Arch: sys.GOARCH()}
	switch p.OS {
	case OSLinux:
		distro, err := readOSRelease(sys)
		if err != nil {
			return Platform{}, err
		}
		p.Distro = distro
		p.WSL = isWSL(sys)
		p.Systemd = isSystemdBooted(sys)
		p.PackageManager, p.Others = linuxPackageManagers(sys, distro)
		p.ImageBased = isImageBased(sys, distro)
		if p.ImageBased && p.PackageManager.Name != "" {
			// Found, but not usable: reported with the others.
			pm := p.PackageManager
			pm.Supported = false
			p.PackageManager, p.Others = PackageManager{}, append([]PackageManager{pm}, p.Others...)
		}
		if p.PackageManager.Name == ManagerAPT {
			p.DebArch, p.DebArchFallback = debianArchitecture(sys, p.Arch)
		}
	case OSDarwin:
		p.Distro = macOSDistro(sys)
		p.PackageManager = findBrew(sys, p.Arch)
	}
	return p, nil
}

// readOSRelease parses the first os-release file found. It returns the zero
// Distro when there is none.
func readOSRelease(sys System) (Distro, error) {
	for _, path := range osReleasePaths {
		data, err := sys.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return Distro{}, fmt.Errorf("read %s: %w", path, err)
		}
		d, err := ParseOSRelease(data)
		if err != nil {
			return Distro{}, fmt.Errorf("%s: %w", path, err)
		}
		return d, nil
	}
	return Distro{}, nil
}

// isWSL reports whether Linux runs inside Windows Subsystem for Linux: the
// kernel is the one WSL ships, whose release names Microsoft
// ("4.4.0-19041-Microsoft" on WSL1, "6.6.36.6-microsoft-standard-WSL2" on
// WSL2), and the process is not in a container. Containers share the kernel
// of their host, so a Docker or Podman container on WSL2, such as Docker
// Desktop on Windows, sees the same release, but it is not the WSL
// distribution: it has no /etc/wsl.conf that WSL reads, nor its systemd
// setting.
//
// Markers only WSL sets, such as WSL_DISTRO_NAME, /run/WSL or the
// WSLInterop binfmt entry, are not required: the variable is missing in
// SSH sessions, sudo and services, and interop can be turned off, so real
// WSL would be missed. The markers of a container are more reliable.
//
// /proc/version is not used: it also names the user and host that built the
// kernel, which could mention Microsoft on other systems. Any read error means
// it is not WSL, so detection never fails because of /proc.
func isWSL(sys System) bool {
	data, err := sys.ReadFile(kernelReleasePath)
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(data)), "microsoft") && !inContainer(sys)
}

// containerMarkers are files that only exist inside a container: Docker
// creates /.dockerenv and Podman /run/.containerenv.
var containerMarkers = []string{"/.dockerenv", "/run/.containerenv"}

// systemdContainerPath holds, when systemd runs in a container, the name
// of the container manager that started it ("systemd-nspawn", "lxc"...).
// systemd also writes "wsl" there on WSL, which it treats as a container.
const systemdContainerPath = "/run/systemd/container"

// containerEnv is the variable container managers set to their name
// ("podman", "systemd-nspawn", "lxc"...), as the Container Interface of
// systemd documents. "wsl", the name systemd gives WSL, is not a
// container.
const containerEnv = "container"

// inContainer reports whether the process runs in a container other than
// WSL itself, from the marker files and variable container managers set.
// /proc/1/cgroup is not used: with cgroup v2 it reads "0::/" both inside a
// container and on the host. /proc/self/mountinfo is not used either: an
// overlay root is only a guess, also found on live systems. A marker that
// cannot be read counts as missing, so detection never fails because of
// it.
func inContainer(sys System) bool {
	if v := sys.Getenv(containerEnv); v != "" && v != "wsl" {
		return true
	}
	for _, path := range containerMarkers {
		if _, err := sys.Stat(path); err == nil {
			return true
		}
	}
	data, err := sys.ReadFile(systemdContainerPath)
	if err != nil {
		return false
	}
	manager := strings.TrimSpace(string(data))
	return manager != "" && manager != "wsl"
}

// isSystemdBooted reports whether systemd is the running init system: its
// runtime directory exists. Any error, a missing directory included, means
// it is not, so detection never fails because of /run.
// ostreeBootedPath exists when Linux was booted from an ostree deployment,
// such as Fedora Silverblue or Fedora CoreOS.
const ostreeBootedPath = "/run/ostree-booted"

// isImageBased reports whether Linux runs from a read-only system image:
// an ostree deployment, a Fedora Atomic edition or SteamOS.
func isImageBased(sys System, d Distro) bool {
	if d.IsSteamOS() || d.IsFedoraAtomic() {
		return true
	}
	_, err := sys.Stat(ostreeBootedPath)
	return err == nil
}

func isSystemdBooted(sys System) bool {
	info, err := sys.Stat(systemdRuntimeDir)
	return err == nil && info.IsDir()
}

// linuxPackageManagers returns the package manager valise uses, if any, and
// the other ones found. Each manager is only used on the distributions of
// its family: apt on Debian-based ones, dnf on Fedora, pacman on Arch-based
// ones. One found on any other distribution, such as dnf on Rocky Linux, is
// reported in others.
func linuxPackageManagers(sys System, d Distro) (use PackageManager, others []PackageManager) {
	for _, m := range linuxManagers {
		path, err := sys.LookPath(m.command)
		if err != nil {
			continue
		}
		pm := PackageManager{Name: m.name, Path: path}
		if use.Name == "" && m.supports(d) {
			pm.Supported = true
			use = pm
		} else {
			others = append(others, pm)
		}
	}
	for _, name := range unsupportedLinuxManagers {
		if path, err := sys.LookPath(string(name)); err == nil {
			others = append(others, PackageManager{Name: name, Path: path})
		}
	}
	return use, others
}

// dpkgCommand prints the Debian architecture of the machine.
const dpkgCommand = "dpkg"

// debArchPattern is a Debian architecture name, such as "amd64",
// "ppc64el" or "hurd-i386".
var debArchPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// debianArchitecture returns the Debian architecture of the machine from
// dpkg --print-architecture. When dpkg is not found, fails or prints
// something that is not an architecture name, it returns the Debian name
// of goarch, the architecture valise was built for, and why in fallback.
func debianArchitecture(sys System, goarch string) (arch, fallback string) {
	reason := func(err error) (string, string) {
		return DebianArch(goarch), fmt.Sprintf("%s --print-architecture: %s", dpkgCommand, err)
	}
	path, err := sys.LookPath(dpkgCommand)
	if err != nil {
		return reason(err)
	}
	out, err := sys.Output(path, "--print-architecture")
	if err != nil {
		return reason(err)
	}
	arch = strings.TrimSpace(string(out))
	if !debArchPattern.MatchString(arch) {
		return reason(fmt.Errorf("unexpected output %q", arch))
	}
	return arch, ""
}

// debianArchOfGo maps the Go architectures (runtime.GOARCH) whose Debian
// name differs.
var debianArchOfGo = map[string]string{
	"386":      "i386",
	"arm":      "armhf",
	"mips64le": "mips64el",
	"mipsle":   "mipsel",
	"ppc64le":  "ppc64el",
}

// DebianArch returns the Debian architecture name, as dpkg prints it, of
// the Go architecture goarch: "armhf" for "arm", "i386" for "386",
// "ppc64el" for "ppc64le", "mips64el" for "mips64le", "mipsel" for
// "mipsle", and goarch itself otherwise ("amd64", "arm64", "riscv64",
// "s390x"...). Empty stays empty. It is a guess: an armhf system may run
// an arm64 kernel, and dpkg knows better.
func DebianArch(goarch string) string {
	if a, ok := debianArchOfGo[goarch]; ok {
		return a
	}
	return goarch
}

// rpmArchOfGo maps the Go architectures (runtime.GOARCH) whose RPM name
// differs.
var rpmArchOfGo = map[string]string{
	"386":   "i686",
	"amd64": "x86_64",
	"arm":   "armv7hl",
	"arm64": "aarch64",
}

// RPMArch returns the RPM architecture name, as dnf shows it, of the Go
// architecture goarch: "x86_64" for "amd64", "aarch64" for "arm64",
// "i686" for "386", "armv7hl" for "arm", and goarch itself otherwise
// ("ppc64le", "s390x", "riscv64"...). Empty stays empty.
func RPMArch(goarch string) string {
	if a, ok := rpmArchOfGo[goarch]; ok {
		return a
	}
	return goarch
}

// macOSDistro describes macOS. The version is left empty when sw_vers fails:
// it is informative and valise does not depend on it.
func macOSDistro(sys System) Distro {
	d := Distro{ID: "macos", Name: "macOS", PrettyName: "macOS"}
	out, err := sys.Output(swVers, "-productVersion")
	if err != nil {
		return d
	}
	if v := strings.TrimSpace(string(out)); v != "" {
		d.VersionID = v
		d.PrettyName = "macOS " + v
	}
	return d
}

// Default Homebrew locations by architecture. Non-interactive shells may not
// have them on PATH.
const (
	brewARM64Path = "/opt/homebrew/bin/brew"
	brewAMD64Path = "/usr/local/bin/brew"
)

// findBrew looks for brew on PATH, then at the default locations, the one of
// the architecture valise was built for first. It returns the zero value when
// brew is not found.
//
// Arch is the architecture of the valise binary, not of the machine: an amd64
// build running under Rosetta on an Apple silicon Mac prefers
// /usr/local/bin/brew, which may be an old Intel Homebrew left next to the
// native one in /opt/homebrew.
func findBrew(sys System, arch string) PackageManager {
	if path, err := sys.LookPath(string(ManagerBrew)); err == nil {
		return PackageManager{Name: ManagerBrew, Path: path, Supported: true}
	}
	candidates := []string{brewARM64Path, brewAMD64Path}
	if arch == "amd64" {
		candidates = []string{brewAMD64Path, brewARM64Path}
	}
	for _, path := range candidates {
		if isExecutableFile(sys, path) {
			return PackageManager{Name: ManagerBrew, Path: path, Supported: true}
		}
	}
	return PackageManager{}
}

// isExecutableFile reports whether path is a regular file with an execute
// permission bit set.
func isExecutableFile(sys System, path string) bool {
	info, err := sys.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}
