# 0003. Fedora (dnf) and Arch Linux (pacman)

- Status: Accepted
- Date: 2026-12-05
- Deciders: project maintainer (+ Claude Opus 5.5 as assistant)
- Related: [ADR 0001](0001-unpack-execution-model.md) (execution model), [ADR 0002](0002-third-party-repositories.md) (third-party repositories); branch `feat/fedora-arch`

## Context

valise supported apt on Debian-based Linux and Homebrew on macOS. dnf and pacman were detected but reported as unsupported. Fedora and Arch Linux differ from Debian in ways that matter to `plan`, `unpack` and `check`:

- **Versions.** Fedora repositories normally carry one version of each package, sometimes with versioned package names (`nodejs24-bin`, `postgresql17-server`). Arch is rolling: the sync databases carry one version, and older majors only exist under other names (`nodejs-lts-jod`) or in the AUR. Neither can pin a version the way `apt-get install pkg=version` does.
- **Package indexes.** dnf refreshes expired metadata on its own, and can read its cache offline with `-C`. On Arch, refreshing the sync databases and then installing without a full upgrade (`pacman -Sy <pkg>`) is a partial upgrade, which Arch does not support.
- **Third-party repositories.** ADR 0002 only covers apt (deb822 sources, keyrings). Fedora has COPR and vendor `.repo` files with their own key handling; Arch has the AUR, which builds packages from user-submitted scripts.
- **Package names and services** differ: `moby-engine` instead of `docker.io`, `valkey` instead of `redis-server` (Fedora and Arch replaced Redis with its fork), `github-cli` instead of `gh` on Arch. PostgreSQL on Fedora and Arch does not create its database cluster, so its unit fails to start until it is initialised by hand.
- **Derivatives.** RHEL, CentOS Stream, Rocky Linux and AlmaLinux name `fedora` in `ID_LIKE` but use other repositories (and EPEL), with other names and versions. Manjaro and EndeavourOS name `arch` in `ID_LIKE` and use pacman with Arch-compatible repositories.

## Options considered

**Which distributions**

1. **Fedora by exact os-release `ID`, Arch by `ID` or `ID_LIKE` (chosen).**
   - Pros: the catalog is verified against the Fedora and Arch repositories. Arch derivatives share the package names.
   - Cons: Fedora derivatives (Nobara, Ultramarine) are not supported even though most names would match.
2. **Every distribution with dnf** (`ID_LIKE` contains `fedora`).
   - Pros: more machines.
   - Cons: on RHEL-family systems many catalog packages do not exist or need EPEL, so plans would fail in ways the catalog cannot describe.

**Versions with dnf and pacman**

1. **Install by name; check the version, never pin it (chosen).** `"latest"` and `"system"` install what the repositories have. A numeric version or `"lts"` is checked by `plan` against the version the package manager would install (after stripping the epoch and the release, `1:22.23.1-4.fc45` → `22.23.1`) and compared by `check` the same way. When it does not match, it is a plan error.
   - Pros: honest about what the package manager can do; no partial upgrades; no version lock plugins.
   - Cons: a version other than the one in the repositories cannot be installed, even when it exists in an older release.
2. **Pin with `dnf install pkg-version` / `pacman -U <archive URL>`.**
   - Pros: closer to apt.
   - Cons: dnf would downgrade or fail on dependencies; on Arch it means installing packages from the Arch Linux Archive, outside the sync databases — a partial upgrade.

Where Fedora ships one package per major and it installs the program under its usual name, the catalog maps majors to it (`versioned = "nodejs{major}-bin"`); otherwise it does not (`postgresql17-server` exists but conflicts with `postgresql-server`, and there is no `postgresql18-server`).

**Package indexes**

1. **Read only what is on the machine (chosen).** `plan` runs `dnf -C repoquery` (cache only; any user can read the cache root's dnf runs filled) and `pacman -Si` (local sync databases). With no dnf cache it says to run `sudo dnf makecache`; with no sync databases, or a package missing from them, it says to run `sudo pacman -Syu`. `unpack` runs `pacman -S --needed --noconfirm --`, never `-Sy`.
   - Pros: same rule as apt (`unpack` runs `apt-get update` only after adding repositories); no partial upgrades.
   - Cons: on Arch, stale databases make the download of a package fail; the user must upgrade first.
2. **Run `pacman -Syu` or `dnf makecache` in `unpack`.**
   - Pros: always fresh.
   - Cons: a full system upgrade is far more than the plan shows; valise would be upgrading the whole machine.

**Third-party repositories on dnf and pacman**

1. **Not supported; a tool that needs one is "not available" (chosen).** The catalog has no `[dnf]` or `[pacman]` section for it. Like any tool not available with the package manager, it is a warning in `check` and an error in `plan`.
2. **Add `.repo` files and COPR / AUR helpers.**
   - Cons: a second trust model to design and review (ADR 0002 took a whole change for apt); the AUR runs user-submitted build scripts.

**Catalog schema for services**

1. **A `service` key inside `[dnf]` and `[pacman]`, with no inheritance from `[service].systemd` (chosen).** `[service].systemd` stays the apt unit.
   - Pros: unit names and readiness differ per distribution (`redis-server` / `valkey`; PostgreSQL needs initialisation), and each one is verified against that distribution. No section means no service with that manager (`ErrNoService`).
   - Cons: units are repeated when they are the same (`nginx`, `docker`).
2. **Inherit `[service].systemd`, override per manager.**
   - Cons: a unit verified on Debian would be assumed on Fedora and Arch, and "no service here" needs a special value.

**Code structure**

The per-manager switches stay small: `catalog.Tool.Native(manager)` returns the `[dnf]` or `[pacman]` section (one `NativePackage` type for both), `plan` keeps a map from manager to its install command, `platform.ManagerName.ManagesSystemdUnits()` replaces the apt-only checks for services, and `pkgquery` has one adapter per package manager. A strategy interface per manager was not introduced: apt's repositories and minor pinning have no counterpart in the others, so it would mostly hold no-ops.

## Decision

- **Detection.** dnf is used when the os-release `ID` is `fedora`; pacman when `ID` is `arch` or `ID_LIKE` contains `arch`. Both native and on WSL. dnf on another distribution (Rocky, Alma, RHEL) and yum, zypper and apk stay unsupported. Image-based systems are unsupported with their own reason, even with dnf or pacman found: an ostree deployment (`/run/ostree-booted` exists, or a Fedora `VARIANT_ID` such as `silverblue`, `kinoite`, `sericea`, `onyx`, `coreos`, `iot` or `*-atomic`) and SteamOS (`ID=steamos`), whose read-only image the package manager does not change durably; the hint points to a toolbox or distrobox container. Tested with dnf5 (Fedora 45, `dnf` is dnf5 since Fedora 41) and pacman 7.1; dnf4 is not tested.
- **Catalog.** Optional `[dnf]` and `[pacman]` sections with `package`, `versioned` (with `{major}`), `service` (a systemd unit; needs a `[service]` section), `no_service_reason` (plain text, at most 200 characters, only with a `[service]` section and without `service`: why there is no unit, appended to the `ErrNoService` error, such as `postgresql-setup --initdb` first) and `note` (plain text, at most 200 characters, shown as a plan warning when `package`, not the versioned one, is installed: Valkey instead of Redis, Fedora's default `nodejs` being older than the LTS). Only packages of the official repositories, verified with `dnf repoquery` on Fedora 45 and `pacman -Si` on Arch Linux; a tool without a section is not available with that manager. Names are validated: dnf `^[A-Za-z0-9][A-Za-z0-9+._-]*$` and not ending in `.rpm` in any case (no globs, `@` groups, `/` paths or package files), pacman `^[a-z0-9_+][a-z0-9@._+-]*$` (Arch package guidelines, no `repo/` prefix, no leading `@`). The query adapters reject the same names again.
- **plan.** `Step.VersionPrefix` / `Package.VersionPrefix` carry the version asked for with dnf and pacman; `plan.Verify` takes the first version offered (`--latest-limit=1` with dnf, the first repository in `pacman.conf` order with pacman) and reports `no <prefix> version of <pkg> is available; <manager> offers <version> ...` when it does not start with the prefix. Nothing is pinned. When the query itself fails (no dnf cache, no sync databases), a package asked with a version is a plan **error**, not the usual warning: `unpack` never installs it without the check. With pacman every package is, because of the next point. `--no-verify` skips both checks, as it skips every package check.
- **Ignored packages (pacman).** `pacman -S --noconfirm` answers yes to "X is in IgnorePkg/IgnoreGroup. Install anyway?", so it would override the user's `pacman.conf`. `plan` reads `pacman-conf IgnorePkg` and `pacman-conf IgnoreGroup` (resolved with `LookRootProgram`, no shell, `LC_ALL=C`, a 10 s timeout; `pacman-conf` follows the `Include` files) and the `Groups` field of `pacman -Si`; a package whose name matches an `IgnorePkg` pattern, or one of whose groups matches an `IgnoreGroup` pattern (fnmatch wildcards, as pacman), is a plan error, so `plan` and `unpack` refuse it. Limit: only the packages valise asks for are checked; an ignored **dependency** that pacman pulls in is not, and `--noconfirm` may install it.
- **Install commands**, run through sudo exactly as in ADR 0001 (programs from the system directories, absolute paths, no shell, `sudo -n` without a terminal, `sudo -k` before hooks, signals as in ADR 0002):
  - `dnf install -y --setopt=install_weak_deps=False -- <packages>` — installs no weak dependencies (as `--no-install-recommends` with apt), and without `--allowerasing` dnf does not remove packages to solve conflicts. `-y` still answers yes to what dnf asks: it may replace packages that the new ones obsolete (RPM `Obsoletes`), and it imports the GPG key of a repository that is already configured when a package from it needs one. "Distribution repositories only" means valise adds no repository; it does not restrict the sources the system already has, and dnf installs from any enabled repository;
  - `pacman -S --needed --noconfirm -- <packages>` — `--noconfirm` declines removing a conflicting package, so pacman stops (as `--no-remove` with apt).
- **Services.** `systemctl enable --now <unit>`, and the no-systemd warning, for every manager whose services are systemd units (apt, dnf, pacman).
- **Queries**, all with `LC_ALL=C`, a timeout, `--` before the names and the programs resolved only from the system directories (`LookRootProgram`): `dnf -C repoquery --latest-limit=1 --qf=<name, arch, evr, repo>` (only the RPM architecture of the machine and `noarch` are kept, not multilib `i686`), `rpm -q --qf=<name, arch, evr>` for `check` (`package X is not installed` lines mean missing; with several architectures installed, the machine's or `noarch` is preferred), `pacman -Si` and `pacman -Q` (`error: package 'x' was not found` means unknown). Every name asked must get an answer, and a line about a name not asked for fails the query, with rpm and with pacman. Any other output fails closed. Versions are parsed by `internal/evr` (`[epoch:]version-release`).

## Consequences

- **Positive:**
  - `plan`, `unpack` and `check` work on Fedora and Arch Linux (and Manjaro-like derivatives) with the same execution model and the same safety checks as on Debian.
  - valise never causes a partial upgrade on Arch, and never pins a version the repositories cannot provide.
  - No new dependencies.
- **Negative / accepted costs:**
  - Versions other than the one in the repositories cannot be installed with dnf or pacman (`node = "24"` on Arch is a plan error while Arch ships 26).
  - Tools that need a third-party repository (VS Code on both; Docker's own packages on Fedora, which uses Fedora's `moby-engine` instead) are not available with dnf and pacman. Arch's `code` package is Code - OSS, not Visual Studio Code, so it is not used.
  - `redis` installs Valkey, a Redis-compatible fork, on Fedora and Arch, because that is what both distributions ship; the plan says so (`note`). On Fedora the `redis-server` and `redis-cli` names come with `valkey-compat-redis`, which valise does not install (one package per section).
  - On Fedora, `node = "latest"` installs the default `nodejs` package, which can be older than the LTS (22 against 26 on Fedora 45); the plan says so and `"lts"` or a major installs `nodejs<major>-bin`.
  - `postgresql` has no service with dnf and pacman: the cluster must be initialised by hand before `systemctl enable --now postgresql`; the error says how (`no_service_reason`).
  - `build-essential` has no dnf equivalent (Fedora only has package groups); on Arch it installs `base-devel`.
  - dnf refreshes expired metadata on its own during `dnf install`, so the version installed may be newer than the one `plan` read from the cache.
  - On a stale Arch system, `unpack` fails at the download; when a `pacman -S` step fails the hint says to run `sudo pacman -Syu` first, and when a `dnf install` step fails it says to refresh the metadata with `sudo dnf makecache`.
  - With a package installed only for another architecture (multilib), `check` takes that version.
  - Only the packages valise asks for are checked against `IgnorePkg` / `IgnoreGroup`, not their dependencies.
- **Follow-up:**
  - Third-party repositories on dnf (vendor `.repo` files with pinned keys), if users ask for them.
  - Test dnf4 if older Fedora releases matter (they are end of life).

## Notes

- 2026-12-06: review fixes — `pacman.conf` ignores, version check required on query failure, `.rpm` names, `-y` wording, `note` and `no_service_reason`, image-based systems, failure hints.
- 2026-12-05: written with the implementation on `feat/fedora-arch`; container tests pass on `fedora:45` and `archlinux:latest` (and still on Debian 12, Debian 13 and Ubuntu 24.04). Accepted by the maintainer on 2026-12-06, including the catalog substitutions (Valkey for redis, moby-engine for docker on Fedora, postgresql without a service, node "latest" on Fedora, no VS Code).
