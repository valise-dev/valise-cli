# valise-cli

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/logo/svg/valise-logo-dark.svg">
    <img src="assets/logo/svg/valise-logo.svg" alt="valise-cli" width="420">
  </picture>
</p>

> **Pack your dev environment. Unpack it anywhere.**

`valise-cli` is an environment setup CLI. It captures, recreates and checks development or server environments from a single `valise.toml` file. The command you type is `valise`.

> **Status:** early development. Today `valise check` validates a `valise.toml` file (and its tools against the catalog) and compares this machine with its tools and services, `valise plan` shows what `unpack` would install on this machine, `valise unpack` adds the third-party apt repositories, installs the packages, enables the services, changes the login shell, places the dotfiles (cloning an https repository first), creates the folders, writes the environment variables and the git values and runs the hooks of that plan (not yet `[ports]`, `[firewall]` or `[network]`), `valise pack` writes a `valise.toml` with the tools and services of this machine and the shell, git identity and dotfiles repository of its user (not yet the other sections), `valise search` looks up the tool catalog and `valise envs` lists the environment packages; the other commands are planned and answer "not implemented yet".

## Commands

| Command | What it does |
|---|---|
| `valise init` | Interactive wizard to create a `valise.toml` (planned) |
| `valise pack` | Scan the current machine and write `valise.toml`, never capturing secrets. Today it captures the tools installed explicitly and their services, `[shell]`, `[git]` and `[dotfiles]`; the other sections are planned |
| `valise unpack` | Install and configure everything in `valise.toml`, after confirmation. Today it adds third-party apt repositories, installs packages, enables services, applies `[shell]`, `[dotfiles]`, `[folders]`, `[env_vars]` and `[git]` and runs hooks; the other sections are planned |
| `valise check` | Report what is missing or different on this machine. Today it validates `valise.toml`, including its tools against the catalog, and compares the tools and services with this machine; the other sections are not compared yet |

Run `valise --help` for the full list, including the advanced commands.

## Install

> **Beta.** valise installs packages and changes your configuration, with `sudo` for some steps. Try it first in a virtual machine or a container, and read the plan before you confirm it.

Each [release](https://github.com/valise-dev/valise-cli/releases) has prebuilt binaries for Linux and macOS on `amd64` (x86-64, Intel Macs) and `arm64` (Apple silicon, ARM servers), packed as `valise_<version>_<os>_<arch>.tar.gz` with `LICENSE`, `THIRD_PARTY_NOTICES` (the licenses of the Go runtime and the third-party modules linked into the binary), `README.md` and `CHANGELOG.md`, and a `checksums.txt` file with their SHA-256 sums. The binaries are static: no Go or other runtime is needed.

Set the [version](https://github.com/valise-dev/valise-cli/releases), the system (`linux` or `darwin`) and the architecture (`amd64` or `arm64`), then download the archive, check it and install it. On macOS, use `shasum -a 256` instead of `sha256sum`:

```bash
VERSION=0.6.0
OS=linux
ARCH=amd64
URL=https://github.com/valise-dev/valise-cli/releases/download/v$VERSION
curl --proto '=https' -fLO "$URL/valise_${VERSION}_${OS}_${ARCH}.tar.gz" -O "$URL/checksums.txt" &&
  sha256sum --check --ignore-missing checksums.txt &&
  tar -xzf "valise_${VERSION}_${OS}_${ARCH}.tar.gz" valise &&
  mkdir -p ~/.local/bin &&
  mv valise ~/.local/bin/ &&
  ~/.local/bin/valise --version
```

The checksum line must print `OK` for the archive; if it does not, nothing is installed: do not use the file. `~/.local/bin` must be in your `PATH`.

`checksums.txt` is published in the same release as the archives: it detects a corrupted download, not a tampered release. The binaries are not signed yet (see [Releasing](CONTRIBUTING.md#releasing)).

On macOS the binary is not signed or notarized. `curl` does not mark its downloads as quarantined, but if you downloaded the archive with a browser, Gatekeeper refuses to run it; after checking the checksum, remove the quarantine attribute:

```bash
xattr -d com.apple.quarantine ~/.local/bin/valise
```

## Usage

### Check a `valise.toml`

```bash
valise check                      # validates ./valise.toml
valise check -f path/to/other.toml
```

Each problem is printed as `file:line:column: path: message`. Warnings start with `warning: ` and do not make the file invalid. The `path: ` part is left out when the problem is not tied to a field, such as an unknown section:

```text
$ valise check
warning: valise.toml:5:1: firewall: incoming traffic is denied and port 22/tcp is not allowed; you may lose SSH access
valise.toml:14:1: tools.node: invalid version "22.x"; use "latest", "lts", "system" or a number like "22" or "22.11"
valise.toml:17:1: unknown section [tols]; did you mean [tools]?
valise.toml is invalid: 2 errors, 1 warning
```

A file name with non-printable characters is printed Go-quoted; normal paths are printed unchanged.

`check` also validates `[tools]` against the built-in catalog:

- **Errors**, on any machine: an unknown tool (with a "did you mean" suggestion), `"lts"` on a tool without an LTS release, a version number on a tool without versioned packages, and `service = true` on a tool that runs no service.
- **Warnings**, for this machine only: a tool that cannot be installed here, such as one not available with its package manager (`build-essential` with brew), a minor version with brew (`"16.4"`; brew only selects majors) or a third-party apt repository without packages for this release (for `"latest"` from such a repository, the fallback to the distribution's package, such as `docker.io` for `docker`), or `"system"` for a tool the distribution does not ship. The file may be meant for another machine, so these do not make it invalid. Tools whose `platforms` leave out this operating system are skipped.

```text
$ valise check
valise.toml:6:1: tools.nodejs: unknown tool "nodejs"; did you mean "node"?
warning: valise.toml:9:1: tools.postgresql.version: brew cannot pin minor versions; use "16"
valise.toml is invalid: 1 error, 1 warning
```

If the file has tools and this machine cannot be detected or is not supported (only Debian-based Linux with apt, Fedora with dnf, Arch-based Linux with pacman and macOS with Homebrew are; see [Supported platforms](#supported-platforms)), `check` prints `warning: cannot check tools against this platform: <reason>`, skips the machine-specific warnings and still reports the rest.

When the file is valid and this machine is supported, `check` then compares the machine with it. It only reads: it changes nothing and runs no `sudo`. Each tool maps to the same package and service as in `valise plan`. `check` asks the package manager which packages are installed, `dpkg-query -W` with apt (it reads the local dpkg database), `rpm -q` with dnf (the local RPM database), `pacman -Q` with pacman (the local database) and `brew list --versions` with Homebrew (it reads the Cellar; auto-update off), and prints one line per tool, sorted by id:

| Status | Meaning |
|---|---|
| `ok` | Installed with the version asked for. `"latest"` and `"system"` accept any version; `"lts"`, `"22"` or `"16.4"` need the installed version to start with that number (the epoch, the Debian, RPM or pacman release and the brew revision are ignored: `1:22.23.1-4.fc45` matches `22`) |
| `missing` | The package is not installed. When the tool was found under a version manager or installed by hand (see [Tools installed without mise](#tools-installed-without-mise)), the line says where: `missing (package nodejs; found via nvm at /home/me/.nvm/alias/default)` |
| `different version` | Installed with another version, shown next to the one requested |
| `not managed` | The package is not installed, but the program of the tool was found in `PATH`; `check` does not say how it got there. Only a warning; it does not change the exit status. Tools whose catalog entry has no `command` are never reported this way |
| `found via <manager>` | The package is not installed, but the program of the tool was found in `PATH` and the tool was found under a version manager (`found via nvm`, `found via pyenv`, ...) or installed by hand (`found installed by hand`), as `pack` finds them: `found via nvm (/home/me/.nvm/versions/node/v22.11.0/bin/node); [mise] would manage it after unpack` when `[mise]` declares the tool, else `...; package nodejs is not installed`. Only a warning, as `not managed`; it does not change the exit status |
| `managed by mise` | The package is not installed, but the program of the tool is in the installs or shims directory of mise and `[mise]` declares the tool |
| `skipped` | The tool's `platforms` leave out this system |
| `not available` | The tool cannot be installed on this machine; the warning above says why |

Services (`service = true`) are checked with `systemctl is-enabled` and `systemctl is-active` on Linux, and `brew services info --json` on macOS: `ok` when enabled and running, otherwise `not enabled`, `not running` or both, with what the service manager answered. When systemd is not running (common on WSL), one warning says so and services are not compared. `dpkg-query`, `rpm`, `pacman` and `systemctl` are taken only from `/usr/sbin`, `/usr/bin`, `/sbin` and `/bin`, never from `PATH`. With apt, dnf and pacman the comparison uses no network, and with Homebrew brew may download its formula index if it has none cached; on older Homebrew versions, where `brew services` comes from the `homebrew/services` tap, `brew services info` may first install that tap, which downloads it. The tools of `[mise]` are compared too, without running mise (see [Tools managed by mise](#tools-managed-by-mise)). The other sections present in the file (`shell`, `git`, `folders`, `env_vars`, `dotfiles`, `ports`, `firewall`, `network`) are listed as not compared yet; for `env_vars`, `check` still warns for each locale of `LANG`, `LC_ALL` or an `LC_` category that this machine does not have (`locale -a` does not list it and `locale charmap`, run with `LC_ALL=<name>`, does not answer with its codeset), and says that `unpack` generates it when the system supports it (see [Folders and environment variables](#folders-and-environment-variables)), without changing the exit status.

```text
$ valise check
valise.toml is valid

Tools:
  fzf      skipped (its platforms leave out linux)
  git      ok (1:2.47.3-0+deb13u1)
  jq       missing (package jq)
  node     different version: requested 22, installed 20.19.2+dfsg-1+deb13u2
  redis    ok (5:8.0.2-3)
  ripgrep  not managed (package ripgrep is not installed; rg found at /home/me/.cargo/bin/rg)

Services:
  redis  not running (redis-server: enabled, inactive)

Not compared yet: shell. This version of check only compares tools, services and mise tools.

This machine differs from the file: 2 tools, 1 service.
```

The warning for `ripgrep` goes to standard error: `warning: tools.ripgrep: package ripgrep is not installed, but rg was found at /home/me/.cargo/bin/rg`. When the installed packages or the state of a service cannot be read, an `error: ` line on standard error says why, the affected lines read `not checked (see the error)`, the summary still counts the differences found and `check` exits with `1`. When this machine cannot be detected or is not supported, nothing is compared.

Exit status: `0` valid (warnings allowed) and this machine matches it, or cannot be compared; `4` valid, but a tool is missing or has a different version, a service is not enabled or not running, or a `[mise]` tool is missing or not in the global mise configuration; `2` invalid file; `1` any other error (for example, the file cannot be read, the catalog cannot be loaded, or the installed packages or a service cannot be read).

### Show the plan

`valise plan` shows what `valise unpack` would do on this machine, without changing anything. It validates `valise.toml` like `check`, resolves its tools against the catalog for this machine and prints, in order: the third-party apt repositories to add (with the URL and pinned fingerprint of their signing key, and the two files `unpack` writes for each: `/etc/apt/keyrings/valise-<id>.gpg` and `/etc/apt/sources.list.d/valise-<id>.sources`) followed by one `apt-get update`, the repositories already configured on this machine, which are not added again, the command that installs the packages, the locales of `[env_vars]` that this machine does not have with the steps that generate them, the services to enable, what is installed already and is left as it is (see [Already installed](#already-installed)), the tools skipped because their `platforms` leave out this system, the login shell of `[shell]` and the `usermod` step that changes it, the dotfiles of `[dotfiles]` (see [Dotfiles](#dotfiles)), the folders of `[folders]` and the lines of the valise block that `[env_vars]` writes to your shell rc file, with the risky variables apart (see [Folders and environment variables](#folders-and-environment-variables)), the values of `[git]` with the ones they replace (see [Login shell and git](#login-shell-and-git)), the tools of `[mise]` with the `mise use` command that installs them (see [Tools managed by mise](#tools-managed-by-mise)), the hooks exactly as written (`unpack` asks a separate confirmation, or needs `--allow-hooks` without a terminal, before running them) and the sections `plan` does not handle yet. Steps that run as root are shown with `sudo`.

`plan` then checks each package with the package manager, without updating its package lists, and shows the version it would install: `apt-cache madison` with apt (it reads only the local lists: the versions of the last `apt-get update`), `dnf -C repoquery` with dnf (it reads only the metadata cache), `pacman -Si` with pacman (it reads only the local sync databases), `brew info --json=v2` with Homebrew (with auto-update and analytics turned off; brew may still download its formula index if it has none cached). A minor version such as `"16.4"` resolves to the newest matching version (`16.4`, `16.4.2` or `16.4-1`, never `16.40`) and is pinned in the install command (`postgresql-16=16.4-2.pgdg13+1`). Like apt by default, a version from a backports suite (such as `trixie-backports`) is chosen only when no other source offers the package, or a version of its minor. A package from a third-party repository that is not configured on this machine yet cannot be checked: `plan` notes that it is checked, and its minor version chosen, after `unpack` adds the repository. When apt already offers the packages of a repository from its URIs, the repository is already configured (by hand, or by an earlier `unpack`): `plan` lists it under `Repositories already configured on this machine, not added again`, and `unpack` writes nothing for it, since a second source with another `Signed-By` would make apt fail with "Conflicting values set for option Signed-By". `--no-verify` skips these checks, so every repository the packages to install need is listed to add.

```bash
valise plan                       # plans ./valise.toml
valise plan -f path/to/other.toml
valise plan --no-verify           # does not query the package manager
```

```text
$ valise plan
Plan for Debian GNU/Linux 13 (trixie) on WSL, apt, systemd

Repositories to add (sudo):
  nodesource: NodeSource Node.js, for node
    URIs:        https://deb.nodesource.com/node_26.x
    Suite:       nodistro
    Components:  main
    Key:         https://deb.nodesource.com/gpgkey/nodesource-repo.gpg.key
    Fingerprint: 6F71F525282841EEDAF851B42F59B5F99B1BE0B4
    Files:       /etc/apt/keyrings/valise-nodesource.gpg, /etc/apt/sources.list.d/valise-nodesource.sources
  pgdg: PostgreSQL Global Development Group, for postgresql
    URIs:        https://apt.postgresql.org/pub/repos/apt
    Suite:       trixie-pgdg
    Components:  main
    Key:         https://www.postgresql.org/media/keys/ACCC4CF8.asc
    Fingerprint: B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8
    Files:       /etc/apt/keyrings/valise-pgdg.gpg, /etc/apt/sources.list.d/valise-pgdg.sources
  sudo apt-get update

Packages:
  sudo apt-get install -y --no-remove --no-install-recommends git nodejs postgresql-16
  git            1:2.47.3-0+deb13u1
  nodejs         (checked after the repository is added)
  postgresql-16  (version 16.4.x chosen after the repository is added)

Services:
  sudo systemctl enable --now postgresql

Skipped (their platforms leave out linux):
  docker

Login shell (shell.default), with sudo:
  /bin/bash -> /usr/bin/zsh (sudo usermod --shell /usr/bin/zsh -- jane)

Hooks (hooks.post_unpack), shown as written; unpack asks a separate confirmation, or needs --allow-hooks without a terminal, before running them:
  docker ps --format '{{.Names}}'

Nothing was changed. Run 'valise unpack' to apply this plan.
```

That is the plan of this file:

```toml
[valise]
schema = 1

[shell]
default = "zsh"

[tools]
node = "lts"
git = "latest"

[tools.postgresql]
version = "16.4"
service = true

[tools.docker]
platforms = ["darwin"]

[hooks]
post_unpack = ["docker ps --format '{{.Names}}'"]
```

#### Already installed

`plan` and `unpack` leave out what this machine has already, with the criterion of [`check`](#check-a-valisetoml), and list it in one section. With everything of `[tools]` and `[mise]` installed:

```text
$ valise plan
Plan for Debian GNU/Linux 13 (trixie), apt, systemd

Nothing to change.

Already installed, left as they are:
  git    1:2.47.3-0+deb13u1
  node   26.1.0-1nodesource1
  redis  5:8.0.2-3
  redis  service redis-server, enabled and running
  jq     1.7.1 (mise)

Nothing was changed. 'valise unpack' has nothing to apply.
```

- **Packages** installed with the version asked for (`"latest"` and `"system"` accept any version; `"22"` or `"16.4"` need the installed version to start with that number). The third-party repositories that only they need are left out too, with `apt-get update` when none is left. Where the package came from is not compared: with the `gh` of Debian installed, `gh = "latest"` is satisfied and the GitHub CLI repository is not added.
- **Services** of those packages that are enabled and running. A service whose package is not installed yet stays in the plan.
- **Tools of `[mise]`** that are installed and in the global mise configuration with the version asked for (see [Tools managed by mise](#tools-managed-by-mise)).

**Versions are not upgraded.** Running `unpack` again keeps the installed version of a `"latest"` tool: upgrade with your package manager (`sudo apt-get upgrade`, `sudo dnf upgrade`, `sudo pacman -Syu`, `brew upgrade`) and with `mise upgrade`.

With apt and Homebrew, a package installed only as a dependency of another one (`apt-mark showmanual` does not list it, or `brew info` says it was not installed on request) stays in the plan once, with the note `(installed as a dependency; installing it marks it as chosen by you)`: `apt-get install` marks it as manually installed and `brew install` as installed on request, so that `apt-get autoremove` or `brew autoremove` keeps it, and the next run leaves it out. **This installation can upgrade it**, from any repository configured on this machine, but never out of the version the file asks for: `plan` shows both versions (`22.11.0 -> 22.12.0`), and with `"22"` or `"16.4"` the package is installed again only when the version offered was checked and satisfies it, as `valise check` decides (apt gets that exact version, `package=version`, which takes precedence over the priorities of `/etc/apt/preferences`). No third-party repository is added only to mark a package. In any other case (no such version is offered, only an older one with apt, apt has no package lists, or the versions were not checked, because the query failed or with `--no-verify`), the plan does not fail: the package is left as it is, with a warning that gives the command to mark it yourself (`sudo apt-mark manual <package>`, `brew tab --installed-on-request <formula>`). Casks are not told apart. `dnf install` and `pacman -S --needed` do not change that mark, so with them such a package is left out, and removing unused dependencies could remove it later; mark it yourself with `sudo dnf mark user <package>` or `sudo pacman -D --asexplicit <package>`.

What cannot be read (the installed packages, those marks, a service, the files of mise) is a warning, and stays in the plan.

#### Problems of a plan

Problems go to stderr as `error: <path>: <message>` or `warning: <path>: <message>`:

- **Errors** make the plan unusable on this machine: a tool not available with its package manager, a minor version with brew, a third-party repository the version needs (`"lts"`, `"16"`) without packages for this release or for the architecture of this machine (`error: tools.postgresql: pgdg has no packages for riscv64 (it publishes amd64, arm64)`), `"system"` for a tool the distribution does not ship (such as `vscode`, only in Microsoft's repository), a package the package manager does not offer (`error: tools.docker: package docker.io is not available in the configured apt repositories`) or a minor version it does not offer (`error: tools.postgresql.version: no 16.4 version of postgresql-16 is available; available: 16.2, 16.3`). With apt, when a package is not found and the package lists are empty (a fresh Debian or Ubuntu image, or after `rm -rf /var/lib/apt/lists/*`), one more error follows those of the packages, `the apt package lists are empty; run 'sudo apt-get update' first`; `plan` and `unpack` give it (not with `--no-verify`), `check` does not. A tool with an error is left out of the plan.
- **Warnings** do not: `"latest"` of a tool installed from its own repository falls back to the distribution's package when that repository does not publish this release or architecture (`docker` installs `docker.io` instead of `docker-ce`; without a distribution package it is an error), services are not enabled when systemd is not running (common on WSL), with the command to enable them by hand, and the package manager could not be queried (`warning: tools: could not check packages with apt-cache: <reason>`): the plan is then shown unchecked.

Only the platforms listed in [Supported platforms](#supported-platforms) are supported; on any other machine `plan` stops with an error.

Exit status: `0` the plan has no errors (warnings allowed), `3` the plan has errors, `2` invalid file, `1` any other error (the file cannot be read, the catalog cannot be loaded, or this machine cannot be detected or is not supported).

### Apply the plan

`valise unpack` makes the same plan as `valise plan` (`--no-verify` works the same way), shows it, lists the files it writes to add repositories and the steps that run as root with `sudo`, with the absolute path of each program as it will run (`sudo /usr/bin/apt-get install -y --no-remove --no-install-recommends git`), and asks `Apply this plan? [y/N]`; only `y` or `yes` goes on, and `--yes` skips the question. What is [installed already](#already-installed) is left out: when nothing is left to do, `unpack` asks nothing and ends with `Nothing was changed.` (with hooks, it goes on to them). It then runs the steps in order: the ones that add third-party repositories and `apt-get update`, the commands that install the packages, the ones that generate the missing locales of `[env_vars]`, the ones that enable services, then the one that changes the login shell. When a step needs root, `sudo -v` asks for your password once, before the first step, and `sudo -k` drops the cached credentials right after the last step that needs root, whether it succeeded or failed. When standard input is not a terminal (`--yes` in a script), `sudo` never asks: `unpack` checks it with `sudo -n true` and, when that fails, `sudo -n -v`, and runs every step with `sudo -n` (the list of steps that run as root shows it: `sudo -n /usr/bin/apt-get install ...`), so a step that would need a password fails at once. `sudo -n true` works when you may run any program without a password; `sudo -n -v` works when all your sudoers entries are `NOPASSWD`, such as rules that allow only `/usr/bin/apt-get` and `/usr/bin/systemctl`; `sudo -v` alone would need a password whenever any entry is not `NOPASSWD`. When a step runs `apt-get`, `sudo -n DEBIAN_FRONTEND=noninteractive true` is tried before both: when sudo accepts the variable, the check is done and `apt-get` runs as `sudo -n DEBIAN_FRONTEND=noninteractive /usr/bin/apt-get ...`, so that debconf uses no interactive front end; when it does not (rules that allow only some programs, without `SETENV`), the other two follow and `apt-get` runs without it. When `true` cannot run as root, only `sudo -n -v` is tried. When every check fails, `unpack` refuses before changing anything and exits with `1`: run it from a terminal, or allow the programs it lists to run with `sudo` without a password (`NOPASSWD` in sudoers). Each command runs without a shell, by absolute path, connected to your terminal, after a `==> <command>` line. At the first step that fails `unpack` stops, lists the steps done, skipped, failed and not run, and exits with `1`; nothing is rolled back.

`sudo` and the programs it runs as root (such as `apt-get`, `systemctl` and `install`, and `cp`, `mv` and `locale-gen` for the locales) are never taken from `PATH`: `unpack` looks for them only in `/usr/sbin`, `/usr/bin`, `/sbin` and `/bin`, in this order, and accepts the first one found only when root owns it, every symbolic link on the way to the program (followed one at a time, at most 40) and every directory from `/` down to the program and to each link, and none of them is writable by group or others. Programs that run as your user, such as `brew`, are found as `plan` finds them.

`apt-get install` runs with `--no-remove`, so apt stops instead of removing a package that conflicts with one to install. `unpack` runs `apt-get update` only when it adds repositories; when the package lists may be old, run `sudo apt-get update` first.

With dnf the install command is `sudo dnf install -y --setopt=install_weak_deps=False -- <packages>`: without `--allowerasing` dnf does not remove packages to solve a conflict, but `-y` answers yes to everything else, so dnf may replace packages that the new ones obsolete and imports the GPG key of an already configured repository when a package needs it. valise adds no dnf repository, but dnf installs from every repository the system has enabled. With pacman it is `sudo pacman -S --needed --noconfirm -- <packages>` (`--noconfirm` declines removing a conflicting package, so pacman stops). `unpack` never refreshes the pacman sync databases. When an install step fails, the hint says to run `sudo pacman -Syu`, or `sudo dnf makecache` to refresh the dnf metadata, before trying again. The programs run as root are `dnf` or `pacman`, `systemctl` and, with pacman, the ones that generate the locales, found and checked as above.

#### Third-party repositories

For each repository to add, `unpack` shows the two files it writes before asking:

```text
Files to write (sudo):
  /etc/apt/keyrings/valise-pgdg.gpg
    the key B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8 only, downloaded from https://www.postgresql.org/media/keys/ACCC4CF8.asc before the first step
  /etc/apt/sources.list.d/valise-pgdg.sources
    # Added by valise unpack: repository pgdg.
    Types: deb
    URIs: https://apt.postgresql.org/pub/repos/apt
    Suites: trixie-pgdg
    Components: main
    Architectures: amd64
    Signed-By: /etc/apt/keyrings/valise-pgdg.gpg
```

- **Key verification.** After you confirm (or with `--yes`), and before any step runs, `unpack` downloads each key over HTTPS only (a redirect to plain HTTP is refused), with a 30-second timeout and a 1 MiB limit, sending `User-Agent: valise/<version>`; proxies come from `HTTPS_PROXY`/`NO_PROXY`. The file may be armored or binary and may hold several keys: only the key whose primary fingerprint is the one pinned in the catalog is kept, exported alone as a binary keyring; the others are discarded. A file without that key, with that fingerprint in more than one key, with that key revoked or expired, with a private key or that is not an OpenPGP key is refused. When any download or check fails, nothing is changed and `unpack` exits with `1`.
- **Files written.** The keyring and the deb822 source never touch the disk as your user: `unpack` keeps them in memory and writes them as root with `sudo /usr/bin/install -d -m 0755 /etc/apt/keyrings`, then `sudo /usr/bin/install -m 0644 -o root -g root /dev/stdin <destination>` for each file, giving its content on the standard input of that step (the list of steps marks them `(content shown above)`; `sudo` reads a password from the terminal, never from that input). After the last file, `unpack` reads each one back: when one is not a regular file (a symbolic link, for example) or does not hold what `unpack` wrote, it removes the `valise-*` files it wrote with `sudo /usr/bin/rm -f -- <files>` before dropping the sudo credentials, stops before `apt-get update`, says whether they were removed and exits with `1`; when they could not be removed, the hint shows the `sudo rm -f -- /etc/apt/sources.list.d/valise-<id>.sources /etc/apt/keyrings/valise-<id>.gpg` command that removes them. The source lists only the architecture of this machine, as `dpkg --print-architecture` prints it, which the repository must publish; when `dpkg` cannot run and the plan adds repositories, `plan` and `unpack` use the architecture `valise` was built for and print a warning. These steps, and `apt-get update` after them, appear in the list of steps that run as root and in the summary when `unpack` stops. When writing the files or `apt-get update` fails or is interrupted, the files stay, and the hint shows the same `sudo rm` command.
- **Repositories already configured** are not added again (see `plan` above). When the packages were not checked (`--no-verify`, or the package manager could not be queried), `unpack` cannot tell, and warns before the confirmation that adding a repository already configured with another keyring can make `apt-get update` fail with conflicting `Signed-By` values.
- **Versions.** After `apt-get update`, `unpack` checks the packages that could not be checked before with the package manager, chooses the minor versions asked for (`"16.4"`) and pins them in the install command (`==> sudo apt-get install ... postgresql-16=16.4-2.pgdg13+1`). When a package or minor version is not offered even then, `unpack` stops before installing anything, lists what was done and exits with `3`; the repositories added stay configured. With `--no-verify` this check is skipped and packages install unpinned.

#### Dotfiles

`[dotfiles]` is applied first of the sections of your account, after the steps (and after `sudo -k`), as your user and never with `sudo`, so that the rc file and the git configuration the dotfiles place are the ones valise then edits:

```text
Dotfiles (dotfiles), from ~/src/dotfiles, symlink mode, placed as your user, without sudo:
  link  ~/.vimrc -> ~/src/dotfiles/.vimrc
  link  ~/.config/nvim/init.lua -> ~/src/dotfiles/.config/nvim/init.lua
  link  ~/.bashrc -> ~/src/dotfiles/.bashrc (replaces the file there)
  The files replaced are moved first to ~/.local/state/valise/backup/<timestamp>/ (mode 0700), under their path in the home directory.
  2 files already in place.
  Note: env_vars writes into the dotfiles repository: ~/.bashrc is ~/src/dotfiles/.bashrc.
```

- **Mapping: a mirror of your home directory, file by file.** The top-level entries of the dotfiles tree whose name starts with `.` mirror `~`, except `.git`, `.github`, `.gitignore`, `.gitmodules` and `.gitattributes`; other top-level entries (`README.md`, `install.sh`) are not placed. Every regular file below them goes to `~/<its path in the tree>`; the directories on the way are created as real directories (mode `0755` before the umask), so a whole directory such as `~/.config` is never replaced by a link. A tree with no top-level dot entry (a chezmoi `dot_bashrc` or stow layout) is a warning and nothing is placed. Special files (fifos, sockets, devices) are skipped with a warning. Limits: 32 levels, 10000 entries, 16 MiB per copied file.
- **Modes.** `mode = "symlink"` (the default) writes absolute symbolic links to the tree; `mode = "copy"` copies each file, with its permissions minus write for the group and others, setuid, setgid and sticky (a `0666` file is copied as `0644`, a `0777` one as `0755`). A link of the tree that resolves to a regular file inside the tree is placed like a file (in symlink mode the home link points to the tree entry, in copy mode the file it points to is copied); a link that leaves the tree, leads to nothing or to a directory is skipped with a warning, in both modes. A file already in place (the same link, or a copy with the same bytes and mode) is not written again.
- **Only a tree no other user can change.** As the `StrictModes` of ssh, in both modes: the tree, with its links resolved, and every directory above it up to `/` must be owned by you or root and not be writable by the group or by others (a sticky directory such as `/tmp` is no exception), or the plan has an error on `dotfiles.source` and nothing is applied. Inside the tree, every file and link placed, every directory walked and every file or directory a link goes through must follow the same rule (the permissions of a link itself do not count), or it is skipped with a warning (a directory with everything in it). Files from a Windows drive under WSL (`/mnt/c`, shown as `0777`), a tar archive with loose permissions or a tree you cloned yourself with umask `002` (group-writable files) are refused or skipped: `chmod -R go-w` the tree, or clone it into your home directory. The clone `unpack` makes of an `https://` source needs no such fix (see Clone).
- **Conflicts: back up and replace.** A file or link at a target that is not the one valise places is moved, before the link or copy is written, to `~/.local/state/valise/backup/<YYYYMMDD-HHMMSS>/<path>` (directories `0700`); `plan` lists every replacement. A directory at a target, or a parent that exists and is not a directory, is a plan error for that file (nothing is moved). Every target must resolve, once the links of its directory are resolved, inside your home directory and outside the system directories, and the deepest directory that exists must be yours.
- **Writes.** Each file is located and examined again right before it is written; when it changed since the plan, it is left alone with an error, and the others are still placed. A link is written under a temporary name in the same directory and renamed over the target; a copy is written atomically. A backup is a rename on the same file system; when the write then fails, the old file is moved back. When a dotfile cannot be placed, `unpack` stops before the folders, the variables and the hooks (exit `1`). Two `unpack` started in the same second that both replace the same file share one backup directory: the second finds the backup already there and fails for that file with `... already exists`, leaving it as it was; run it again.
- **Source.** A path relative to the directory of `valise.toml`, an absolute path, or `~/path`; the tree must be a directory no other user can change (see below), and its links that leave it are not followed. Or an `https://` URL without credentials (a URL with a user name or token before the host is invalid, and the message never quotes it), cloned into `~/.dotfiles`. A `git@` address is a warning and nothing is applied: it needs SSH keys, so clone it yourself and set `source` to its path. Other URL schemes, `::` transport syntax, white space in a URL or around the source, templates, secret markers and a leading `-` are invalid.
- **Clone.** The clone has its own confirmation, `Clone this repository? [y/N]`, which `--yes` does not skip; without a terminal it is made only with `--allow-dotfiles-clone`, otherwise the dotfiles are left out with a warning and `unpack` goes on with the other sections. git is taken only from the system directories, like the programs run as root (when `[tools]` installs it, it is looked for after the packages). It runs as you, without a shell, with your environment minus its `GIT_*` variables and `SSH_ASKPASS`, plus `GIT_CONFIG_NOSYSTEM=1`, `GIT_TERMINAL_PROMPT=0` and an empty `GIT_ASKPASS`, and `-c protocol.allow=never -c protocol.https.allow=always -c core.hooksPath=/dev/null -c submodule.recurse=false -c credential.helper= clone --no-recurse-submodules`: **only public https repositories clone**, no credential helper runs and git never prompts; a private repository fails with a hint to clone it yourself and set `source` to its path. git clones into a new directory next to `~/.dotfiles` (mode `0700`). Once its origin is checked, `unpack` removes the write permission of the group and of others from the directories and regular files in it that you own, as `chmod -R go-w` would but never through a symbolic link (links, files of other users and special files are left as they are; the umask is not changed), so that a clone made with umask `002` (the default of Fedora and RHEL) is not refused by the rule below; then the directory is renamed to `~/.dotfiles`. It is removed when git fails, is interrupted, the origin is another URL or a permission cannot be changed. Only a SIGKILL (or a crash) during the clone leaves that directory behind, named `~/..dotfiles.valise-*`: it is safe to delete. An existing `~/.dotfiles` is used as it is (no fetch, no pull, no permission changed) when it is a git repository of yours whose `origin` is the source URL (compared after removing a trailing `/` and a trailing `.git`; read from `.git/config`, never by running git); otherwise it is a plan error. After the clone, the dotfiles, folders, env_vars, git and which tools of `[mise]` to install are planned again, and the ones that changed are shown; in a terminal, without `--yes`, `unpack` asks `Place these dotfiles and apply the rest of the plan? [y/N]` (declining keeps the clone and changes nothing else).
- **Effect on env_vars and git.** Folders, `[env_vars]` and `[git]` are planned against the files as the dotfiles leave them. In symlink mode, an rc file or git configuration the dotfiles link is written inside the dotfiles tree, and the plan says so (`Note: env_vars writes into the dotfiles repository`). With a source outside your home directory, valise refuses to write the files it links (they resolve outside your home): the plan has an error with a warning that suggests `mode = "copy"` or a source inside your home. In copy mode, an rc file the dotfiles copy differs from its source once the valise block is added, so each `unpack` backs it up and copies it again before writing the block; keep the block out of copied files, or use symlink mode.
- **Not done yet.** `check` does not compare the dotfiles; chezmoi, yadm and stow layouts are not run; macOS specifics are not handled; the content of the dotfiles is not scanned for secrets (a dotfiles repository must not hold keys).

#### Folders and environment variables

`[folders]` and `[env_vars]` are applied after the steps (and after `sudo -k`) and the dotfiles, as your user and never with `sudo`:

```text
Folders (folders), created as your user, without sudo:
  create   /home/jane/code
  present  /home/jane/notes

Environment variables (env_vars), in the valise block of ~/.bashrc, written as your user:
  export API_TOKEN='${secret:API_TOKEN}'  (${secret:...} asked during unpack, never shown)
  export EDITOR='code --wait'
  export GOPATH='/home/jane/go'
  No longer set, removed from the block: OLD_VAR
  unpack replaces the valise block of ~/.bashrc, unless the secrets you enter leave it as it is; the rest of the file is kept as it is.

Risky variables (env_vars), shown as written; unpack asks a separate confirmation, or needs --allow-risky-env without a terminal, before writing them:
  export PATH='/opt/tools/bin:/usr/bin'  (changes which programs run, or where your home and temporary files are)
```

- **Folders.** `~` and the templates (`{{ user.home }}`, `{{ user.name }}`, `{{ host.name }}`, `{{ os }}`, `{{ arch }}`) are expanded with the values of this machine (`$HOME`, the user database, the host name), and symbolic links are resolved one at a time (at most 40). A folder that is, or resolves into, a system directory (the barrier of the schema: `/etc`, `/usr`, `/private`… and everything under them, `/` and `/var` themselves; on macOS `/private/var`, `/private/tmp` and `/private/etc` count as `/var`, `/tmp` and `/etc`), or that exists and is not a directory, is a plan error (exit `3`). `unpack` resolves and checks each folder again, then creates it with `mkdir -p` (mode `0755` before the umask) or says it is already present. When one cannot be created, the others still are, and `unpack` stops before the variables and the hooks (exit `1`).
- **Environment variables** go to the block between `# >>> valise >>>` and `# <<< valise <<<` of the rc file of your login shell: with `[shell]`, the shell your account has in `/etc/passwd`, or the one `unpack` changes it to (even when `$SHELL` still names the shell of before you logged in again); otherwise `$SHELL`: `~/.bashrc` for bash, `$ZDOTDIR/.zshrc` or `~/.zshrc` for zsh, `$XDG_CONFIG_HOME/fish/config.fish` or `~/.config/fish/config.fish` for fish, as `export NAME='value'` or `set -gx NAME 'value'`, every value quoted as one literal word. Another shell is a plan error. The rc file must be a regular file of yours, no larger than 1 MiB, inside your home directory once its symbolic links are resolved (a `~/.bashrc` linked into a dotfiles repository in your home is fine; one linked to `/nix/store` is not), or not exist yet; otherwise, or when it has more than one valise block, a block without its end line or an end line alone, the plan has an error and nothing is written. `unpack` replaces the block, or adds it at the end of the file, and keeps every other byte of the file as it was; the block is replaced as a whole, so variables no longer in `[env_vars]` are removed and lines of the block that valise did not write are dropped (`plan` warns how many). The file is read and checked again, then written atomically (a temporary file in the same directory, renamed over it), keeping its mode and, when it can, its group; it is not written when nothing changes. A new file is created with mode `0644`, or `0600` when it holds a secret; when an existing file that others may read will hold a secret, `plan` and `unpack` warn, and valise never changes its mode.
- **Secrets.** Each `${secret:NAME}` is asked once, in a terminal and without echo (`Value of secret NAME (not shown; empty keeps the current value):`), after the risky variables. An empty answer, or no terminal, leaves the variables that use it with the value they have in the block, if any (with a warning without a terminal). Values are at most 4096 bytes, without control characters, and never printed. The state of the terminal is saved before each secret is read; Ctrl-C at a question leaves the rc file unchanged (exit `130`, `143` after SIGTERM), and while a secret is read SIGQUIT and SIGHUP are caught too: the terminal is put back as it was and `unpack` stops (exit `131` and `129`). `plan` says that secrets are left out without a terminal, and `unpack` without one shows them as left out; when every variable is left out, nothing is written.
- **Risky variables** change which programs run or how they run, or where their code and trust come from: `PATH`, `HOME`, `SHELL`, `TMPDIR`; `LD_*`, `DYLD_*`, `GIT_CONFIG*`; shell start-up and prompt variables of bash and zsh (`BASH_ENV`, `ENV`, `PROMPT_COMMAND`, `PS0`–`PS4`, `PROMPT`, `PROMPT2`–`PROMPT4`, `RPROMPT`, `RPS1`, `RPS2`, `SPROMPT`, `IFS`, `ZDOTDIR`, `CDPATH`…); runtime options, paths and code loading (`NODE_OPTIONS`, `PYTHONPATH`, `PYTHONWARNINGS`, `PYTHONUSERBASE`, `PERL5OPT`, `RUBYOPT`, `JAVA_TOOL_OPTIONS`, `GOFLAGS`, `GCONV_PATH`, `NODE_REPL_EXTERNAL_MODULE`, `LUA_INIT*`, `LUA_PATH*`, `LUA_CPATH*`, `RUSTC`, `RUSTC_WRAPPER`, `RUSTC_WORKSPACE_WRAPPER`…); OpenSSL configuration and modules (`OPENSSL_CONF`, `OPENSSL_MODULES`, `OPENSSL_ENGINES`); the configuration and data directories (`XDG_CONFIG_HOME`, `XDG_CONFIG_DIRS`, `XDG_DATA_HOME`, `XDG_DATA_DIRS`); every setting of Homebrew (`HOMEBREW_*`); the directory of the locale data and messages (`LOCPATH`, `NLSPATH`, `PATH_LOCALE`); programs run for git, ssh or sudo (`GIT_SSH_COMMAND`, `GIT_ASKPASS`, `GIT_EXTERNAL_DIFF`, `GIT_PAGER`, `GIT_EDITOR`, `GIT_SEQUENCE_EDITOR`, `SSH_ASKPASS`, `SUDO_ASKPASS`, `SSH_AUTH_SOCK`…); `LESSOPEN`/`LESSCLOSE`; proxies and TLS trust (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY` in any case, `SSL_CERT_FILE`, `CURL_CA_BUNDLE`, `NODE_TLS_REJECT_UNAUTHORIZED`, `GIT_SSL_NO_VERIFY`, `GIT_SSL_CAINFO`, `GIT_SSL_CAPATH`…); package sources and integrity (`GOPROXY`, `GOSUMDB`, `GONOSUMDB`, `GONOSUMCHECK`, `GOINSECURE`, `GOTOOLCHAIN`, `NPM_CONFIG_*`, and every setting of pip and uv, `PIP_*` and `UV_*`). `GOPROXY`, `GOFLAGS` and `NPM_CONFIG_PREFIX`, which `pack` captures, are risky too. They are listed apart and need their own confirmation, `Write these risky variables? [y/N]`, which `--yes` and `--allow-risky-env` do not skip in a terminal. Without a terminal they are written only with `--allow-risky-env`; otherwise they are left out with a warning and keep the value they have in the block, if any.
- **Locales.** When `LANG`, `LC_ALL` or a locale category (`LC_CTYPE`, `LC_TIME`, `LC_MESSAGES`… the categories of POSIX and glibc, not `LC_TERMINAL`) names a locale this machine does not have, every new shell would warn `Cannot set LC_CTYPE to default locale`, so `plan` shows a `Locales (sudo)` section and `unpack` generates it with `sudo`, under the same confirmation as the packages. A machine has a locale when `locale -a` lists it (its codeset in any spelling) or when `locale charmap`, run with `LC_ALL=<name>`, answers with its codeset: Fedora lists only `vi_VN` for `vi_VN.UTF-8`. `locale` is taken from the system directories. `C`, `C.UTF-8` and `POSIX` need nothing; a value that is not a locale name (`en_US.UTF-8`, `es_CO.utf8`, `sr_RS@latin`) is a warning and is left alone. Debian and Ubuntu install the package `locales` when it is missing; then, as on Arch Linux, the line of the locale is enabled in `/etc/locale.gen` (the commented line is uncommented, or the entry of `/usr/share/i18n/SUPPORTED` is added at the end; every other byte is kept) and `locale-gen` runs. A line that names the locale without its codeset counts too (`vi_VN UTF-8` is `vi_VN.UTF-8`), but one with the exact name is preferred. Fedora installs `glibc-langpack-<language>` (`glibc-langpack-en`) with the packages, checked with `dnf -C repoquery`; when the langpack is already installed, or once it is, and it does not have the locale, that is a warning. A package that cannot be checked is a warning too, and stays in the plan. On macOS locales are part of the system: a missing one is only a warning. A locale the system does not support (not in `SUPPORTED`, or in `/etc/locale.gen` without it, or without its definition under `/usr/share/i18n/locales/`; no langpack offered) is a warning and nothing runs for it.

  ```text
  Locales (sudo):
    en_US.UTF-8, for LANG: enabled in /etc/locale.gen ("en_US.UTF-8 UTF-8"), then generated with locale-gen
    /etc/locale.gen is copied to /etc/locale.gen.valise-backup-20261223-091500, then replaced in one step, keeping its mode and owner:
    sudo cp -p -- /etc/locale.gen /etc/locale.gen.valise-backup-20261223-091500
    sudo install -m 0644 -o 0 -g 0 /dev/stdin /etc/locale.gen.valise-new
    sudo mv -f -T -- /etc/locale.gen.valise-new /etc/locale.gen
    sudo locale-gen
  ```

  These steps run after the packages are installed and before the services are enabled. Right before the first one, `unpack` reads `locale -a`, `SUPPORTED` and `/etc/locale.gen` again: a step with nothing left to do is skipped (`==> ... : skipped, <reason>`), a locale the system turns out not to support (on Debian and Ubuntu this is known only once `locales` is installed) is a warning, and the permission bits (`rwx`), user and group of `/etc/locale.gen` are taken again. When the locales or those files cannot be read then, `unpack` warns, skips these steps and goes on with the rest; it stops when `/etc/locale.gen` must be written and the plan did not show that. When the plan did, and another locale of `[env_vars]` has to be enabled since then, `unpack` adds its line and warns with it. valise computes the new file from the one it read as your user; the file written beside it is read back and must hold exactly that before it is renamed over `/etc/locale.gen`, so readers see the old file or the new one. The new file keeps the permission bits, user and group of the old one, not its ACLs or extended attributes. The backup `/etc/locale.gen.valise-backup-<date>-<time>` is never removed. `/etc/locale.gen` that is not a regular file, or that has the setuid, setgid or sticky bit, is a warning and is not edited. `locale-gen` is taken only from the system directories, after the packages are installed. The locales are read again after it: each one of `[env_vars]` that this machine does not have then is a warning, since `locale-gen` may end without an error when it cannot compile a locale; the next `unpack` then runs it again. When `unpack` stops after writing `/etc/locale.gen.valise-new` and before renaming it, the message says how to remove it. A second `unpack` finds the locale and does nothing. `check` warns for each missing locale too, without changing its exit status.

  `locale-gen` first removes the locales it generated before (the archive `/usr/lib/locale/locale-archive`; on Ubuntu also the directories beside it) and then generates only the ones `/etc/locale.gen` enables (on Ubuntu, also the ones in `/var/lib/locales/supported.d`). A locale made with `localedef` and not enabled there would stop working, so when `locale-gen` is going to run, and only then, `unpack` enables in the same edit the ones that `[env_vars]` names, and `plan` shows them:

  ```text
    en_GB.UTF-8, for LC_TIME: available, but locale-gen would remove it: enabled in /etc/locale.gen too ("en_GB.UTF-8 UTF-8")
  ```

  The others are left as they are, with one warning that lists them; enable them in `/etc/locale.gen` before `unpack` to keep them:

  ```text
  warning: env_vars: locale-gen removes these locales of this machine unless /etc/locale.gen enables them: en_CA.utf8
  ```

Open a new shell, or source the rc file, for the variables to take effect.

```bash
valise unpack                        # shows the plan and asks before changing anything
valise unpack --yes                  # no question for the plan; hooks still ask
valise unpack --yes --allow-hooks    # in a script (stdin not a terminal), hooks included
valise unpack --yes --allow-risky-env  # in a script, risky env_vars included
valise unpack --yes --allow-dotfiles-clone  # in a script, an https dotfiles source cloned
```

Hooks (`hooks.post_unpack`) run last, only when every step succeeded. They are shown exactly as written and need a separate confirmation, `Run these hooks? [y/N]`, which `--yes` does not skip. They run one by one with your shell (`$SHELL -c '<hook>'`, or `/bin/sh` when `SHELL` is not an absolute path), as your user and without `sudo`; a failing hook stops the ones after it. When standard input is not a terminal, hooks run only with `--allow-hooks`, and are otherwise skipped with a warning; in a terminal they are always confirmed, with or without `--allow-hooks`. Right before the first hook, `unpack` runs `sudo -k` (unless it has just run it after the last step, or `sudo` is not installed) to drop any sudo credentials cached before, by you or by a step such as `brew`; hooks never run when `sudo -k` failed or `sudo` fails the checks above, so they cannot reuse the sudo credentials. A plan with only hooks needs no `--yes`: the hooks have their own confirmation.

#### Login shell and git

`[shell]` is a step run as root, the last one, after the packages and services; `[git]` is written after the rc file, as your user and never with `sudo`:

```text
Login shell (shell.default), with sudo, after installing zsh:
  /bin/bash -> /usr/bin/zsh (sudo usermod --shell /usr/bin/zsh -- jane)
  The path is read again from /etc/shells once zsh is installed; unpack stops if it is not listed there.

Git (git), in ~/.gitconfig, written as your user, without sudo:
  user.name: "Old Name" -> "Jane Doe"
  user.email: (not set) -> "jane@example.com"
  init.defaultBranch: "main" (unchanged)
  unpack changes only these lines of ~/.gitconfig; the rest of the file is kept as it is.
```

- **Login shell.** `default` is changed with `sudo usermod --shell <path> -- <user>`, through the same `sudo` checks as the other steps (`usermod` is taken only from the system directories). The path is the one `/etc/shells` lists: `/usr/bin/<name>`, `/bin/<name>` or `/usr/local/bin/<name>` first, else any listed path ending in the name; once its links are resolved, it must be an executable regular file. A shell `/etc/shells` does not list (or lists but that is missing or not executable) is a plan error, also when its package is [installed already](#already-installed), which is then not installed again: add its path to `/etc/shells` as root, or install the package again yourself. When the plan installs the shell, it is not an error: the path is read from `/etc/shells` right before the step runs, and `unpack` stops there (exit `1`, `sudo -k` done, the folders, variables and git values not applied) when it is still not listed. A shell already listed is checked again the same way (`Not done: shell, …` when it no longer is). Your account must be in `/etc/passwd` with the user id `unpack` runs as; otherwise (LDAP, sssd) the plan warns and changes nothing, and on macOS the login shell is not changed yet (warning). When the shell is already the one asked for, nothing runs. Log out and back in for a new login shell to take effect; the `[env_vars]` go to its rc file (`~/.zshrc` for zsh), also on a second `unpack` before you log in again.
- **Git.** `name`, `email` and `default_branch` set `user.name`, `user.email` and `init.defaultBranch` in your global git configuration file, which valise edits itself and never by running `git`: `~/.gitconfig` when it exists, else `$XDG_CONFIG_HOME/git/config` (default `~/.config/git/config`) when it exists, else a new `~/.gitconfig` (mode `0644`), as `git config --global` chooses. Only the lines of those values change: a value already set is left as it is, another one is replaced from its key to the end of its line (keeping the indentation and the line end; a comment after the old value is lost), and a missing one is added after the last value of its section, or in a new section at the end of the file; comments, other sections, `[include]` lines and every other byte stay as they were. A value with `#`, `;`, `"`, `\` or spaces at its ends is written between double quotes. The file follows the rules of the rc file (a regular file of yours inside your home directory once its links are resolved, at most 1 MiB, written atomically keeping its mode, not written when nothing changes), and it must be a file git can read in which each of these values is set at most once; otherwise the plan has an error. `[include]` and `[includeIf]` are not followed: the plan warns that included files may set the values again. When `GIT_CONFIG_GLOBAL` is set, git reads that file instead: the plan warns, and valise still writes the file above.

#### Tools managed by mise

`[mise]` lists tools that [mise](https://mise.jdx.dev/) installs as your user, such as language runtimes, next to the system packages of `[tools]`:

```toml
[tools]
mise = "latest"   # mise itself, a system package

[mise]
tools = { node = "lts", pnpm = "latest", opentofu = "latest" }
```

- **Names and versions.** Only mise registry short names are installed (`node`, `pnpm`, `opentofu`, `go`, `python`: lowercase letters and digits separated by single `-`, `_` or `.`, at most 64 characters). An entry with an explicit backend (`npm:prettier`, `cargo:ripgrep`, `aqua:…`, `ubi:…`, `github:…`, anything with `:` or `/`) is a warning and is skipped. Versions are `"latest"`, `"lts"` or a version or prefix (`"22"`, `"1.9.0"`; letters, digits and `. + _ -`); `ref:`, `path:`, `prefix:` and `sub-` versions are refused. A tool both in `[tools]` and in `[mise]` is a warning: it would be installed twice.
- **mise itself.** `unpack` runs only a mise from the system directories (`/usr/sbin`, `/usr/bin`, `/sbin`, `/bin`, owned and writable by root alone; with Homebrew, the one next to `brew`), never one from `PATH` or `~/.local/bin`; with Homebrew, the one next to `brew` must be, or link to, a regular executable file. When none is installed, `[tools]` must have `mise`, otherwise the plan has an error with the hint `add mise = "latest" to [tools]`; when a mise is found only in `PATH` (such as `~/.local/bin/mise` from the mise installer), the error names it and says that it is not used. With Homebrew, when the path of `brew` is not known, the plan cannot tell where `brew` installs mise and has an error. With apt, `mise` comes from the mise apt repository (`https://mise.jdx.dev/deb`, suite `stable`, key fingerprint `24853EC9F655CE80B48E6C3A8B81C9D17413A06D`, the key that expires in 2028-01), with pacman from `extra`, with Homebrew the `mise` formula. **Fedora:** dnf cannot install mise (it is only in the COPR repository `jdxcode/mise`, and valise adds no dnf repositories), so `mise` in `[tools]` is a plan error; run `sudo dnf copr enable jdxcode/mise && sudo dnf install mise` yourself and leave it out of `[tools]`.
- **Plan.** `plan` shows the command exactly as `unpack` runs it, the mise program (or that it is found after installing it with the packages), the global mise configuration file it writes (`~/.config/mise/config.toml`, or under `$XDG_CONFIG_HOME`) and the entries skipped:

  ```text
  mise tools (mise), installed as your user with mise, without sudo, after the packages; unpack asks a separate confirmation, or needs --allow-mise-install without a terminal, before running it:
    /usr/bin/mise use --global node@lts opentofu@latest pnpm@latest
    mise: /usr/bin/mise, after installing mise with the packages above
    mise writes the tools to ~/.config/mise/config.toml (its global configuration), and downloads and installs them as your user.
    Run in your home directory, without your MISE_ environment variables.
  ```

- **Activation.** The valise block of the rc file of your login shell (see [Folders and environment variables](#folders-and-environment-variables)) also gets the line that activates mise, after the variables, with the absolute path of the mise found, shell-quoted: `eval "$('/usr/bin/mise' activate bash)"` for bash, the same with `zsh` for zsh, `'/usr/bin/mise' activate fish | source` for fish. The text is fixed by valise, never taken from the file; the block may hold only this line, and keeps it when the tools are installed already. When the rest of the rc file already activates mise (for example `eval "$(~/.local/bin/mise activate bash)"`), the plan warns `already activates mise (line N) … remove one of them`; valise never edits outside its block. With another login shell, the line is not written and the plan warns.
- **Unpack order.** The steps run as root (mise is installed with the other packages), then `sudo -k`, the dotfiles, the folders, the rc file with the activation line, git, then mise, then the hooks. After the packages, mise is looked for again in the system directories. When every tool of `[mise]` is installed already, mise is not run and nothing is asked; otherwise `unpack` shows the command, with only the tools that are missing, and asks `Install these tools with mise? [y/N]`, a question `--yes` does not skip; without a terminal it runs mise only with `--allow-mise-install`, else it leaves the tools out with a warning and goes on. `mise use --global <tool>@<version>…` runs as your user, connected to your terminal, in your home directory (not the directory you run `valise` from, so that mise reads no `mise.toml`, `.tool-versions` or `[env]` of a project there and asks no trust question), with your environment minus every `MISE_` variable, plus `MISE_CEILING_PATHS=<your home directory>` so that mise does not look for project configuration above it either; mise downloads the tools from their publishers and runs their installers. When it fails, `unpack` stops with `Not done: mise, hooks.` and exit `1`; SIGINT and SIGTERM stop it as for a step (exit `130` or `143`).
- **Already installed.** `plan` and `unpack` leave out the tools with an installed version that matches and that the global mise configuration has with the version asked for, as `check` does below, but read the files without your `MISE_` variables, since `unpack` runs mise without them. When `[dotfiles]` writes the global mise configuration, the tools stay in the plan; with a clone this is known only after it, and `unpack` then shows them again. `"latest"` is not upgraded: run `mise upgrade`.
- **Check.** `check` reads the `[tools]` of the global mise configuration and the names under `<data dir>/installs/<tool>/` (`$MISE_DATA_DIR`, else `$XDG_DATA_HOME/mise`, else `~/.local/share/mise`), never running mise, and prints one line per tool under `mise tools:`: `ok (<version>)`; `missing (requested <version>)`, no installed version matches; `not in the mise config (…)`, installed but the global configuration does not have it, or has another version. `"latest"` and `"lts"` accept any installed version; a number matches a version that starts with it (`22` matches `22.11.0`, never `220`). Missing and not-in-config tools make `check` exit `4`. A tool missing in mise but found installed without it says where, and still counts as a difference: `missing (requested 22; found via nvm at /home/me/.nvm/alias/default)`. A `[tools]` entry whose program is found in the installs or shims directory of mise, for a tool that `[mise]` declares, is shown as `managed by mise` instead of `not managed`; one found under a version manager or installed by hand, as `found via <manager>`. To tell where a tool comes from, `check` reads the same files as `pack` (see [Tools installed without mise](#tools-installed-without-mise)), read-only, but not the loose programs nor the npm and pipx globals.
- **Pack.** `pack` writes `[mise]` from the `[tools]` of the global mise configuration (`$MISE_GLOBAL_CONFIG_FILE`, else `$MISE_CONFIG_DIR/config.toml`, else `${XDG_CONFIG_HOME:-~/.config}/mise/config.toml`), read as a file, without running mise; `config.local.toml`, the system configuration and project files are not read. An array writes its first version and a table its `version`, with a note; backends and other versions are listed as not captured. When it writes `[mise]` and mise is not installed from the packages, it adds `mise = "latest"` to `[tools]`. Each tool is a checklist row of the `mise` section, checked by default; `--no-mise` leaves `[mise]` out; `--redact` does not change it.
- **Tools installed without mise.** `pack` also proposes for `[mise]` the development tools installed without mise: see [Tools installed without mise](#tools-installed-without-mise).
- **Environment.** `MISE_` variables in `[env_vars]` are risky: they need their own confirmation, or `--allow-risky-env` without a terminal.

```bash
valise unpack --yes --allow-mise-install   # in a script, [mise] tools installed
```

Standard input counts as a terminal only when it really is one (`/dev/null`, pipes and files are not). Before each question, what was typed ahead in the terminal is discarded, so only what you type after the question answers it.

Ctrl-C (SIGINT) and SIGTERM do not kill `unpack` itself. At a question, they cancel: nothing is changed. During the key downloads, they cancel them: nothing is changed. While a step or a hook runs, the program receives Ctrl-C from the terminal, and `unpack` passes SIGTERM on to it (`sudo` passes it on to the program it runs); `unpack` waits for the program to end, then stops: it lists the steps done, the one interrupted and the ones not run, runs `sudo -k` when a step used `sudo`, and runs nothing else. A hook gets SIGTERM through its shell only: programs the hook started in the background, or that the shell does not pass the signal on to, may keep running. The exit status is `130` after SIGINT and `143` after SIGTERM.

`unpack` refuses, before changing anything, when:

- it runs as root (run it as your normal user: steps that need root use `sudo`, and hooks would otherwise run as root);
- `valise.toml` is invalid (exit `2`) or the plan has errors (exit `3`);
- a repository key cannot be downloaded or does not hold the pinned key (exit `1`, after the confirmation);
- `sudo` or a program to run as root is not in the system directories or fails the ownership checks above (exit `1`);
- the plan changes anything (steps to run, a clone or a dotfile, a folder to create, the rc file or the git configuration file to write, tools to install with mise), standard input is not a terminal and `--yes` is not given (exit `1`).

Tools skipped by `platforms` and services that cannot be enabled without systemd are reported as in `plan`. Sections other than tools, mise, shell, git, folders, env_vars, dotfiles and hooks are listed as `Not applied yet`. `--security` is accepted for the server security checkpoint but not used yet.

Exit status: `0` the plan was applied or a confirmation declined, `3` the plan has errors (also a package of an added repository that is not offered after `apt-get update`, or the plan made again after the clone of the dotfiles), `2` invalid file, `130` interrupted by Ctrl-C (SIGINT), `143` stopped by SIGTERM, `131` and `129` stopped by SIGQUIT and SIGHUP while a secret was read, `1` a step, the login shell, the clone, a dotfile, a folder, the rc file, the git configuration file, `mise use` or a hook failed or `unpack` cannot run (running as root, no terminal without `--yes`, `sudo` needs a password without a terminal, a program not found or not safe to run as root, `sudo -k` failed, a repository key that cannot be downloaded or verified, the file cannot be read, unsupported machine).

#### Tools installed without mise

`pack` also finds development tools installed without mise and proposes them for `[mise]`, so that `unpack` installs them with mise on the new machine. It only reads files and directories, never runs these managers or the programs, and uses no network. Every read is bounded: files of at most 64 KiB, directories of at most a few thousand entries, symbolic links read but not followed (except a link to a directory or to a regular file it reads). Project files (`.nvmrc`, `.python-version`, a project's `.tool-versions`) and git repositories are never read.

| Source | What is read | Written to `[mise]` |
|---|---|---|
| nvm | `$NVM_DIR` or `~/.nvm`: `alias/default` (aliases followed inside `alias/`) and the names in `versions/node/` | `node` |
| fnm | `$FNM_DIR`, else `${XDG_DATA_HOME:-~/.local/share}/fnm`, else the older `~/.fnm`: the target of `aliases/default` and `node-versions/` | `node` |
| volta | `$VOLTA_HOME` or `~/.volta`: `tools/user/platform.json` and `tools/image/{node,pnpm,yarn}/` | `node`, `pnpm`, `yarn` |
| pyenv, rbenv, goenv | `$PYENV_ROOT`, `$RBENV_ROOT`, `$GOENV_ROOT` or `~/.pyenv`, `~/.rbenv`, `~/.goenv`: the global `version` file and the names in `versions/` | `python`, `ruby`, `go` |
| asdf | `~/.tool-versions` (the global one only; asdf plugin names such as `nodejs` and `golang` become `node` and `go`) | each entry; **unchecked** when it is neither a runtime (`node`, `python`, `go`, `ruby`, `rust`, `java`, `deno`, `bun`, ...) nor in `catalog/mise-names.txt`, since an asdf plugin may share its name with another tool in mise |
| SDKMAN | `$SDKMAN_DIR` or `~/.sdkman`: the target of `candidates/<tool>/current`, read but not followed | `java`, `gradle`, `maven`, `kotlin` |
| rustup | `$RUSTUP_HOME` or `~/.rustup`: `default_toolchain` of `settings.toml` | `rust` |
| installed by hand | `/usr/local/go/VERSION` (first line, `go1.27.5`); `/usr/local/bin/node` with `/usr/local/include/node/node_version.h` (`NODE_MAJOR_VERSION`) | `go`, `node` |
| loose programs | the names in `~/.local/bin`, `$CARGO_HOME/bin` (`~/.cargo/bin`), `$GOBIN` (else `$GOPATH/bin`, else `~/go/bin`) and `/usr/local/bin`, in that order, matched against the curated list `catalog/mise-names.txt` (`terraform`, `kubectl`, `rg` for `ripgrep`, `aws` for `aws-cli`, ...); a link into a version manager, the npm globals, a package manager directory (Homebrew's `/usr/local/Cellar` included) or `/Applications` is skipped, while a link that stays under `/usr/local` (`/usr/local/bin/aws` into `/usr/local/aws-cli`) is loose. Files in `/usr/local/bin` are not checked against the package databases: distribution packages never install there | the tool, `"latest"`, **unchecked** |
| uv tools | a loose program of the list that is a link into `$UV_TOOL_DIR`, else `${XDG_DATA_HOME:-~/.local/share}/uv/tools` (`uv tool install`) | nothing: listed as not captured (`installed with uv tool; uv tools are not translated to [mise]`) |
| WSL | a loose program of the list that is a link into `/mnt/wsl` (the Docker Desktop integration links `/usr/local/bin/kubectl` into `/mnt/wsl/docker-desktop/cli-tools`) or a Windows drive (`/mnt/c`, any `/mnt/<letter>`) | nothing: listed as not captured (`provided by Docker Desktop or Windows through WSL; not translated to [mise]`) |
| npm and pipx globals | the names in `lib/node_modules` of `$NPM_CONFIG_PREFIX`, `~/.npm-global` and `/usr/local`, and in `~/.local/share/pipx/venvs` (or `$PIPX_HOME/venvs`) | nothing: listed as not captured, since `[mise]` does not take the `npm:` and `pipx:` backends |

- **Versions.** Reduced to the major (`22`), or the major and minor for python, ruby, go and rust (`3.12`); `lts/*` becomes `lts`; an nvm LTS codename (`lts/jod`) becomes its major, from the file nvm wrote for it or else from a fixed table of codenames (`jod` is `22`); loose programs get `latest`. A version that cannot be translated is listed as not captured, with the reason.
- **Priority.** Each tool is written once: the global mise configuration wins, then version managers, then installs by hand, then loose programs. The others are shown as notes under the row (`also found via pyenv (3.11)`). A tool that `[tools]` already installs from the packages (node from apt and from nvm, or gh from apt and `github-cli` in `~/.local/bin`, the same tool through the curated list) stays in `[tools]` only, with a note; unchecking its `[tools]` row in the checklist does not bring the detection back to `[mise]`.
- **Review.** The rows say where each tool comes from (`node  "22"  from nvm → mise`, `go  "1.27"  /usr/local/go/VERSION → mise`, `ripgrep  "latest"  ~/.cargo/bin/rg → mise`), with their notes under them (in the checklist, under the row with the cursor), and a summary counts them by source (`Found 5 tools installed without mise: 1 from asdf, 1 from nvm, 1 from pyenv, 1 installed by hand, 1 loose program`). They start checked, except the unchecked entries: loose programs, whose name may be a false positive, and asdf entries not known to be the same tool in mise (with the note `not in valise's list of mise registry names; check it is the same tool before including it`). In the checklist they start unchecked, and without the checklist (`--yes`, `--no-tui`, `--stdout`, no terminal) they are listed with `[ ]` and not written. `--include-loose` starts them checked in the checklist and writes them without it.
- **Flags.** `--exclude <id>` leaves the tool out of `[mise]` too, whether it comes from the global mise configuration or was detected. It also takes a mise registry short name that is not a catalog tool id (`--exclude opentofu`), which then applies to `[mise]` only; one that leaves nothing out gets a note in the review. `--no-detect` skips this search (the global mise configuration is still read); `--no-mise` skips both.
- **Environment.** To find these directories, `pack` reads these variables of its environment only to find where tools are installed: `NVM_DIR`, `FNM_DIR`, `XDG_DATA_HOME`, `VOLTA_HOME`, `PYENV_ROOT`, `RBENV_ROOT`, `GOENV_ROOT`, `ASDF_DATA_DIR`, `SDKMAN_DIR`, `RUSTUP_HOME`, `CARGO_HOME`, `GOBIN`, `GOPATH`, `NPM_CONFIG_PREFIX`, `npm_config_prefix`, `PIPX_HOME`, `UV_TOOL_DIR` and `MISE_DATA_DIR`. The detection never writes them to the file. [`[env_vars]`](#capture-this-machine) reads its own list and still captures, as always, the ones that are also on it: `PYENV_ROOT`, `RUSTUP_HOME`, `CARGO_HOME`, `GOBIN`, `GOPATH`, `NPM_CONFIG_PREFIX` and `PIPX_HOME`. A value that is not an absolute path is ignored.
- **Check.** `check` reads the same files (but the loose programs and the globals) to say where a tool comes from: `found via nvm` instead of `not managed` when the program found in `PATH` is under the directories of that manager or install (`~/.nvm`, `/usr/local/bin/node`, ...; another `node` in `PATH` stays `not managed`), and `missing (…; found via nvm at …)` for a `[mise]` tool not installed with mise (see [Check a `valise.toml`](#check-a-valisetoml)).

The design and its trade-offs are in [ADR 0009](docs/adr/0009-pack-detects-tools.md).

### Capture this machine

`valise pack` writes a `valise.toml` with the tools of this machine and the shell, git identity and dotfiles repository of its user, so that `valise unpack` can install them elsewhere and `valise check` can compare a machine with them:

```bash
valise pack                          # checklist of the tools, shell, git and dotfiles, then "Write valise.toml?"
valise pack --no-tui                 # plain-text review, then "Write valise.toml? [y/N]"
valise pack --exclude docker,vscode -f dev.toml
valise pack --stdout > valise.toml   # print the file; the review goes to stderr
valise pack --yes --force            # in a script: no question, replace the file
valise pack --yes --dotfiles         # also write the dotfiles repository detected
valise pack --redact --stdout        # to share: no git name, email or dotfiles
valise pack --yes --include-loose    # also write the loose programs found (~/.local/bin, ...)
```

What it captures today:

- **Tools**: the packages installed explicitly, not those installed as dependencies, that the catalog knows. They are read without network and without `sudo`: `apt-mark showmanual` and `dpkg-query -W` with apt, `dnf -C repoquery --userinstalled` with dnf, `pacman -Qe` with pacman, and `brew leaves --installed-on-request`, `brew list --versions` and `brew list --cask --versions` with Homebrew (brew may download its formula index if it has none cached). `apt-mark`, `dpkg-query`, `dnf`, `pacman` and `systemctl` are taken only from `/usr/sbin`, `/usr/bin`, `/sbin` and `/bin`, never from `PATH`; output that does not have the expected form stops `pack` instead of being guessed. A package maps back to its tool also when the distribution names it differently (`valkey` is `redis` on Fedora and Arch, `moby-engine` is `docker` on Fedora, `wget2-wget` is `wget`, `base-devel` is `build-essential`, `python3` is `python`, `golang` is `go`, `github-cli` is `gh`) or when its name holds the major version (`postgresql-16`, `nodejs22-bin`, `node@22`). When a package name belongs to several tools, a fixed name wins over a versioned one, then the smallest tool id; when several packages belong to one tool, the one with the highest major in its name wins and the others are shown as "also installed".
- **Versions**: for tools with majors, the major of the installed version, without the Debian or RPM epoch and revision (`node = "22"`); otherwise `"latest"`. The version written is always one that installs that very package again on this machine, so `check` finds it: when the major would select another package (`nodejs22-bin` instead of the `nodejs` installed on Fedora, `node@22` instead of `node` with Homebrew) `"latest"` is written, and `"system"` when only that installs it (`docker.io` on Debian, where `"latest"` is `docker-ce` from Docker's repository). A package no version installs again, such as `postgresql-16` on a release the PostgreSQL repository does not publish, is listed as not captured, with the reason. `"lts"` is never written.
- **Services**: for a captured tool with a service, `service = true` when the service is enabled (`systemctl is-enabled`; `brew services info` on macOS). When systemd is not running (common on WSL and in containers), no service is captured and `pack` says so; a service whose state cannot be read is a warning and is not captured.

Before writing, `pack` shows the tools with the version it writes and the package (and installed version) each comes from, why the major was not written for a tool with majors (`node  latest  from node 23.1.0_1 ("23" would install node@23)`), the tools left out with `--exclude`, and the packages it does not capture: those no version installs again, and the packages installed explicitly that are not in the catalog: by name those you chose (the first 40, then how many more), then how many belong to the base system or are shared libraries (`90 base system packages and libraries not listed`). A package counts as base when the package manager says so: with apt, `Priority` `required` or `important`, or `Section` `libs` or `oldlibs` (also under `contrib/` or `non-free/`); with pacman, the `base` meta package. Name patterns such as `lib*` or `*-common` are not used, since they also match programs you choose (`nfs-common`); dnf and Homebrew mark none. This changes only the review: matching to the catalog is the same. It then asks `Write <file>? [y/N]`; only `y` or `yes` writes it, anything else prints `Cancelled. Nothing was written.` and exits `0`. Without a terminal it needs `--yes`. `--exclude` takes catalog tool ids; an unknown id is an error with a "did you mean" suggestion.

On a terminal (standard input and output both terminals, `TERM` not `dumb`), the tools are shown instead as an interactive checklist, all checked (the shell, git, dotfiles, env and folders rows follow them, each with its section, such as `git  email "jane@example.com"`; the dotfiles row starts unchecked, unless `--dotfiles` is given, and so do the folders detected, unless `--folders` is given; an unchecked row is not written), one line per tool with the version written and the package it comes from (`[x] node  "22"  (nodejs 22.11.0)`, plus why the major was not written when that applies); the machine, the tools left out with `--exclude`, the packages not captured and the warnings are printed above it as plain text. Keys: **↑/↓** or `k`/`j` move, **space** or `x` toggles a tool, `a` checks or unchecks them all, **enter** confirms, **esc**, `q` or **Ctrl-C** cancel (in the checklist Ctrl-C is a key, not a signal). The list scrolls when it does not fit the terminal, and lines longer than the terminal are cut with `…` (counting characters, so a line with wide characters such as CJK may still wrap). The size is read again after each key, so a resized terminal is redrawn on the next key. An unchecked tool is left out exactly as with `--exclude`, its service too, and is listed as `Excluded (unchecked)` with the tools that remain. A one-key question `Write <file>? [y/N]` follows: `y` writes at once, without enter; `n` or enter answer no; esc, `q` or Ctrl-C cancel; arrows, other keys and pasted text are ignored. Cancelling either one, or answering no, prints `Cancelled. Nothing was written.` and exits `0`. When the scan captures no tool there is no checklist and the plain-text question is asked. Unchecking every tool prints `No tools selected; nothing was written.` and exits `0` without asking. The checklist has no text filter and uses no colours: with `NO_COLOR` unset the row under the cursor is shown in reverse video. It is built on `golang.org/x/term` alone and runs no program. `--no-tui` keeps the plain-text review on a terminal; `--yes`, `--stdout` (or `-f -`) and the absence of a terminal never show the checklist.

The file goes to `-f`/`--file` (default `./valise.toml`). It starts with a comment naming the valise version, the date and the machine (`# Generated by valise pack <version> on 2026-12-07 from Debian GNU/Linux 13 (trixie).`) and has `[valise]` with `schema = 1` and `[tools]` sorted by id, with an inline table for services (`redis = { version = "latest", service = true }`). Before writing, `pack` loads the generated file with the same checks as `valise check` on this machine and refuses to write one that is invalid. It writes atomically with mode `0644`: a temporary file in the same directory, then put in place with a hard link that fails if a file appeared at the destination meanwhile (on file systems without hard links, the destination is checked again and the file renamed), or renamed over the old file with `--force`. An existing file is only replaced with `--force`; a symbolic link at the destination is always refused, never written through. Ctrl-C (SIGINT) or SIGTERM while the file is being written removes the temporary file and exits `130` or `143`. `--stdout` (or `-f -`) prints the file instead of writing it, with the review on stderr.

Shell, git and dotfiles:

- **`[shell]`** `default` is the name of `$SHELL` when it is `bash`, `zsh` or `fish`; any other shell is not captured, with a note.
- **`[git]`** `name`, `email` and `default_branch` come from `user.name`, `user.email` and `init.defaultBranch` of the global git configuration: `$XDG_CONFIG_HOME/git/config` (default `~/.config/git/config`), then `~/.gitconfig`, which wins as with git. `pack` reads these files itself and runs no `git` (nor any other program from `PATH`). `[include]` and `[includeIf]` are **not followed**: the review says `include.path not followed`, and values set only in included files are not captured. A file that is not a regular file (a link is followed only to a regular file), is larger than 1 MiB or has a syntax error is not used at all and `[git]` is not captured, with a note; `pack` still writes the rest.
- **`[dotfiles]`** `source`: `pack` looks for a git repository at `~/.dotfiles`, `~/dotfiles`, `~/.config/dotfiles`, `~/.local/share/chezmoi` and the bare repository of yadm (`~/.local/share/yadm/repo.git`) and proposes the URL of its remote `origin` when it is an `https://` URL or a `git@` address. Credentials in the URL (a user name and password or token before the host) are removed and never written; a URL with a query, a fragment or an `@` in its path is left out, since it may hide credentials. It is written only when checked in the checklist (it starts unchecked) or, without the checklist, with `--dotfiles`; `--dotfiles=SOURCE` writes SOURCE instead (a path relative to the file, an absolute path or an `https://`/`git@` URL; an invalid one exits `1`). `mode` is not written, so it stays `symlink`.
- `--no-shell` and `--no-git` leave out those sections (`--exclude git` still means the `git` tool). `--redact` leaves out the git name and email and `[dotfiles]`, the `[env_vars]` values that still hold the user name (as a word, such as `/srv/jane/data`, after the home directory became `{{ user.home }}`), and those that may reveal internal hosts: `GOPRIVATE`, and a `GOPROXY` or `NPM_CONFIG_PREFIX` naming a host other than `proxy.golang.org` or `registry.npmjs.org` (`direct`, `off` and paths are kept). It keeps the shell, the default branch, the folders and the tools, and adds `# Redacted: git name, email, dotfiles source and env values with the user name or internal hosts left out.` to the header; when the user name cannot be found, the header says so (`the user name is unknown, so env values were not checked for it`) and the review adds the note `user name unknown: values were not checked for it`; it works with the checklist, `--no-tui`, `--yes` and `--stdout`.

Environment variables and folders:

- **`[env_vars]`** comes from two places, and nothing else. From the environment of `pack`, only a fixed list of variables that describe preferences and where toolchains keep their files, not secrets or hosts: `EDITOR`, `VISUAL`, `PAGER`, `MANPAGER`, `LANG`, `LANGUAGE`, `LC_ALL`, `LC_CTYPE`, `LC_MESSAGES`, `LC_TIME`, `LC_NUMERIC`, `LC_COLLATE`, `LC_MONETARY`, `TZ`, `GOPATH`, `GOBIN`, `GOPROXY`, `GOPRIVATE`, `GOFLAGS`, `PNPM_HOME`, `NPM_CONFIG_PREFIX`, `PYENV_ROOT`, `PIPX_HOME`, `CARGO_HOME`, `RUSTUP_HOME` and `JAVA_HOME` (empty ones are skipped). `PATH`, `DOCKER_HOST`, `*_TOKEN` and any other variable are never read for `[env_vars]`; the only other list of variables `pack` reads holds paths it looks in to find tools installed without mise, and the detection writes none of them; those that are also on the list above (`PYENV_ROOT`, `RUSTUP_HOME`, `CARGO_HOME`, `GOBIN`, `GOPATH`, `NPM_CONFIG_PREFIX`, `PIPX_HOME`) are still captured here (see [Tools installed without mise](#tools-installed-without-mise)). Variables of your own go in the valise block of the rc file of the shell in `$SHELL` (`~/.bashrc` for bash, `${ZDOTDIR:-~}/.zshrc` for zsh, `${XDG_CONFIG_HOME:-~/.config}/fish/config.fish` for fish), which `pack` reads (regular file, at most 1 MiB, a link followed only to a regular file) and whose values win over the environment:

  ```sh
  # >>> valise >>>
  export EDITOR='nvim'
  export MSG='it'\''s here'
  # <<< valise <<<
  ```

  Only lines `export NAME='value'` (fish: `set -gx NAME 'value'`), quoted exactly as valise quotes them (`'\''` for a single quote in sh; `\'` and `\\` in fish), blank lines and comments are read; any other line is skipped with the note `line N of the valise block not understood; skipped` (N counts from the first line inside the block), without showing it. Only the first block is read, and one without its end line is not read at all. valise does not write this block yet.
- In each value, the home directory as a whole path (at the start, after `:`, `=`, `,`, a space or the `file://` of a URL; followed by the end, `/`, `:`, `,` or a space) becomes `{{ user.home }}`, so neither the user name nor the home path of this machine is written (`GOPATH = "{{ user.home }}/go"`). A value that looks like a secret, a value that is a URL with user information (`scheme://user@host` or `scheme://user:password@host`), and the value of any variable whose name says it is a secret (it holds `TOKEN`, `SECRET`, `PASSWORD`, `PASSWD`, `PASSPHRASE`, `CREDENTIAL`, `PRIVATE`, `AUTH`, `API_KEY`, `APIKEY` or `ACCESS_KEY`, in any case, or ends with `_KEY`, `_PASS` or `_PWD`; `GOPRIVATE` is the exception), whatever it looks like, is written as the marker `${secret:NAME}`, which `unpack` asks for, and the review says `API_TOKEN: looks like a GitHub token; written as ${secret:API_TOKEN}` without the value. A value with a line break, a tab or another control character, invalid UTF-8, or the text `{{` or `${secret:` (which valise would read as a template or a marker) is left out with the reason. The rows (`env  EDITOR "vim"`) start checked; an unchecked row is not written, and `--no-env` leaves `[env_vars]` out.
- **`[folders]`**: `pack` proposes the work folders it finds in the home directory, as directories or symbolic links to one: `~/code`, `~/projects`, `~/Projects`, `~/src`, `~/dev`, `~/work`, `~/repos`, `~/go`, written as `~/<folder>` and named in lower case. When two have the same name (`~/projects` and `~/Projects`), the second is skipped if it is the same directory (a file system that ignores case) and named `projects-2` otherwise. Their rows (`folders  code "~/code"`) start unchecked; `--folders` writes them all, and without the checklist they are written only with `--folders`. `--folder NAME=PATH` (repeatable) adds a folder of your own, checked, with the rules of `[folders]` (an absolute path or one starting with `~`, no `..`, no system directory; an absolute path under the home directory is written as `~/…`; an invalid one exits `1`); it replaces a detected folder of the same name. `--no-folders` detects none.

**Secrets are never written.** Every value `pack` is about to write (the git values, the dotfiles source, the tool versions, the header lines, the folders and the `[env_vars]` values, which become `${secret:NAME}` instead of being left out) is checked for private key blocks, AWS access keys, GitHub, GitLab, Slack, Google API and Stripe tokens, JSON Web Tokens, passwords in URLs and long random-looking strings. A value that looks like a secret is left out and listed in the review as `Left out: git.name: looks like a GitHub token`, without showing it; a URL only loses its credentials. Values that `valise check` would reject (an invalid email or branch name) are left out the same way, with the reason. The detection is a heuristic: review the file before sharing it anyway.

Not captured yet: ports, firewall, network and hooks.

Only the platforms listed in [Supported platforms](#supported-platforms) are supported; on any other machine `pack` stops with an error.

Exit status: `0` the file was written or printed, or the confirmation declined or cancelled; `1` any error (this machine is not supported, the packages installed cannot be read, the file exists without `--force` or is a symbolic link, no terminal without `--yes`, an invalid `--dotfiles=SOURCE` or `--folder`); `130` or `143` when the process gets SIGINT or SIGTERM (for example from `kill`) in the checklist or while writing (the terminal is restored first); Ctrl-C typed in the checklist cancels it and exits `0`.

### Supported platforms

| Platform | Package manager | Notes |
|---|---|---|
| Debian, Ubuntu and their derivatives (`ID` or `ID_LIKE` `debian`/`ubuntu`) | apt | Third-party apt repositories (NodeSource, PGDG, Docker, Microsoft, GitHub CLI); minor versions pinned |
| Fedora (`ID=fedora`) | dnf (dnf5) | Fedora repositories only. Tested on Fedora 45 |
| Arch Linux and derivatives (`ID=arch` or `ID_LIKE` `arch`, such as Manjaro) | pacman | Official repositories only (no AUR). Tested on Arch Linux |
| macOS | Homebrew | Experimental. CI runs the unit tests and installs one formula on Apple silicon; Homebrew services and Intel Macs are not tested |

Linux is supported natively and on WSL. A container running on a WSL2 host is not WSL: valise reports WSL only when the kernel names Microsoft and there is no container marker (`/.dockerenv`, `/run/.containerenv`, the `container` environment variable or `/run/systemd/container`; a value of `wsl` in the last two, which systemd writes on WSL, is not a container). RHEL, CentOS, Rocky Linux and AlmaLinux (dnf with other repositories), openSUSE (zypper) and Alpine (apk) are not supported. Neither are image-based systems, whose read-only image the package manager does not change: Fedora Atomic desktops (Silverblue, Kinoite and the other `*-atomic` editions), Fedora CoreOS and IoT, any system booted from ostree (`/run/ostree-booted`), and SteamOS. There, run valise in a toolbox or distrobox container.

With dnf and pacman ([ADR 0003](docs/adr/0003-fedora-and-arch.md)):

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

### Search the tool catalog

`valise search` looks for a text in the id, name, description and category of the tools in the built-in catalog, ignoring case. `--category` keeps only one category (`runtime`, `database`, `editor`, `container`, `vcs`, `shell`, `utility`, `build`, `web-server`); on its own it lists the whole category.

```bash
valise search node
valise search --category database
valise search --category runtime python
```

```text
$ valise search --category database
ID          CATEGORY  DESCRIPTION
postgresql  database  Relational database
redis       database  In-memory key-value database
```

When nothing matches, stdout stays empty and a note such as `no tools match "xyz"` goes to stderr.

Exit status: `0` the search ran (even with no matches), `1` usage error (no text and no `--category`, unknown category, more than one text) or the catalog cannot be loaded.

### List environment packages

`valise envs` lists the environment packages of the built-in catalog, sorted by id. Each one suggests the tools for a kind of project, and `valise init --env=<id>` will start from them.

```text
$ valise envs
ID      TITLE    DESCRIPTION
go      Go       Go services, CLIs and tooling
node    Node.js  JavaScript and TypeScript on the server
python  Python   Python applications, scripts and data work
```

Exit status: `0` the list was printed, `1` usage error (any argument) or the catalog cannot be loaded.

## Build from source

You can also build `valise` from source. It requires the Go version pinned in [`mise.toml`](mise.toml) (also the `toolchain` line of `go.mod`).

```bash
git clone git@github.com:valise-dev/valise-cli.git
cd valise-cli
mise install   # optional: installs the pinned toolchain
make build
./bin/valise --version
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Please follow the [Code of Conduct](CODE_OF_CONDUCT.md) and report vulnerabilities as described in [SECURITY.md](SECURITY.md).

## Disclaimer

valise-cli installs software and can change system settings such as firewall rules and network configuration. Always review the plan before applying it. The software is provided "as is", without warranty of any kind, as stated in the [license](LICENSE). You are responsible for the changes you choose to apply to your systems.

## License and name

Open source under the [MIT License](LICENSE). The licenses of the Go runtime and the third-party modules compiled into `valise` are in [`THIRD_PARTY_NOTICES`](THIRD_PARTY_NOTICES), also included in every release archive.

The license covers the code, not the name. Forks are welcome, but a modified fork should not be called "valise-cli" or present itself as the original project.
