# Supported platforms

| Platform | Package manager | Notes |
|---|---|---|
| Debian, Ubuntu and their derivatives (`ID` or `ID_LIKE` `debian`/`ubuntu`) | apt | Third-party apt repositories (NodeSource, PGDG, Docker, Microsoft, GitHub CLI); minor versions pinned |
| Fedora (`ID=fedora`) | dnf (dnf5) | Fedora repositories only. Tested on Fedora 45 |
| Arch Linux and derivatives (`ID=arch` or `ID_LIKE` `arch`, such as Manjaro) | pacman | Official repositories only (no AUR). Tested on Arch Linux |
| macOS | Homebrew | Experimental. CI runs the unit tests and installs one formula on Apple silicon; Homebrew services and Intel Macs are not tested |

Linux is supported natively and on WSL. A container running on a WSL2 host is not WSL: valise reports WSL only when the kernel names Microsoft and there is no container marker (`/.dockerenv`, `/run/.containerenv`, the `container` environment variable or `/run/systemd/container`; a value of `wsl` in the last two, which systemd writes on WSL, is not a container). RHEL, CentOS, Rocky Linux and AlmaLinux (dnf with other repositories), openSUSE (zypper) and Alpine (apk) are not supported. Neither are image-based systems, whose read-only image the package manager does not change: Fedora Atomic desktops (Silverblue, Kinoite and the other `*-atomic` editions), Fedora CoreOS and IoT, any system booted from ostree (`/run/ostree-booted`), and SteamOS. There, run valise in a toolbox or distrobox container.

With dnf and pacman ([ADR 0003](adr/0003-fedora-and-arch.md)):

- **No repositories added.** A tool that needs a third-party repository is not available (`vscode` on both; Arch's `code` is Code - OSS, not Visual Studio Code). valise does not restrict the repositories the system already has enabled.
- **Other packages for some tools:**
  - `docker` is `moby-engine` on Fedora (Fedora's build of the Docker engine, not Docker CE), with the `docker` unit; `docker` on Arch.
  - `redis` installs Valkey (`valkey`, the Redis-compatible fork both distributions ship) with the `valkey` unit; the plan warns about it. On Fedora the `redis-server` and `redis-cli` names come with the `valkey-compat-redis` package, which valise does not install; on Arch `valkey` provides them.
  - `wget` is `wget2-wget` on Fedora: GNU Wget2, installed as `wget`.
  - `gh` is `github-cli` on Arch; `build-essential` is `base-devel` on Arch and not available on Fedora.
- **Notes in the plan.** A catalog entry may carry a note for one package manager, shown as a plan warning: Valkey instead of Redis, and on Fedora that `node = "latest"` installs the default `nodejs` package, which can be older than the LTS (`"lts"` or a major such as `"24"` installs `nodejs<major>-bin`).
- **No version pinning.** These package managers install the version their repositories have. `"latest"` and `"system"` install it; `"lts"`, `"22"` or `"16.4"` are checked against it by `plan` and `check`, and a version the repositories do not have is a plan error (`error: tools.postgresql.version: no 17 version of postgresql-server is available; dnf offers 18.3 and valise cannot pin another version with dnf`). When the package manager cannot be queried, a tool asked with a version is a plan error too, so it is never installed unchecked. On Fedora, `node` majors map to `nodejs<major>-bin` packages.
- **pacman.conf ignores.** A package that `IgnorePkg` or `IgnoreGroup` names (read with `pacman-conf`, wildcards included) is a plan error: `pacman --noconfirm` would install it anyway. With pacman, when it cannot be queried every tool is an error for the same reason. Only the packages valise asks for are checked, not their dependencies.
- **Package indexes.** `plan` reads the dnf metadata cache (`dnf -C`); without one, run `sudo dnf makecache`. On Arch, `plan` reads the local sync databases and `unpack` never runs `pacman -Sy`, because installing after refreshing them without a full upgrade is a partial upgrade, which Arch does not support. When a package is missing from the databases, or its download fails because they are old, run `sudo pacman -Syu` first.
- **Services** are systemd units as on apt. `postgresql` has no service with dnf and pacman: neither package creates the database cluster, so initialise it by hand (`postgresql-setup --initdb` on Fedora, `initdb` as user `postgres` on Arch) before enabling it; the plan error says how.
