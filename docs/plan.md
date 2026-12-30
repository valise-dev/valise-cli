# valise plan

`valise plan` shows what `valise unpack` would do on this machine, without changing anything. It validates `valise.toml` like `check`, resolves its tools against the catalog for this machine and prints, in order: the third-party apt repositories to add (with the URL and pinned fingerprint of their signing key, and the two files `unpack` writes for each: `/etc/apt/keyrings/valise-<id>.gpg` and `/etc/apt/sources.list.d/valise-<id>.sources`) followed by one `apt-get update`, the repositories already configured on this machine, which are not added again, the command that installs the packages, the locales of `[env_vars]` that this machine does not have with the steps that generate them, the services to enable, what is installed already and is left as it is (see [Already installed](#already-installed)), the tools skipped because their `platforms` leave out this system, the login shell of `[shell]` and the `usermod` step that changes it, the dotfiles of `[dotfiles]` (see [Dotfiles](unpack.md#dotfiles)), the folders of `[folders]` and the lines of the valise block that `[env_vars]` writes to your shell rc file, with the risky variables apart (see [Folders and environment variables](unpack.md#folders-and-environment-variables)), the values of `[git]` with the ones they replace (see [Login shell and git](unpack.md#login-shell-and-git)), the tools of `[mise]` with the `mise use` command that installs them (see [Tools managed by mise](mise.md#tools-managed-by-mise)), the hooks exactly as written (`unpack` asks a separate confirmation, or needs `--allow-hooks` without a terminal, before running them) and the sections `plan` does not handle yet. Steps that run as root are shown with `sudo`.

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

## Already installed

`plan` and `unpack` leave out what this machine has already, with the criterion of [`check`](check.md), and list it in one section. With everything of `[tools]` and `[mise]` installed:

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
- **Tools of `[mise]`** that are installed and in the global mise configuration with the version asked for (see [Tools managed by mise](mise.md#tools-managed-by-mise)).

**Versions are not upgraded.** Running `unpack` again keeps the installed version of a `"latest"` tool: upgrade with your package manager (`sudo apt-get upgrade`, `sudo dnf upgrade`, `sudo pacman -Syu`, `brew upgrade`) and with `mise upgrade`.

With apt and Homebrew, a package installed only as a dependency of another one (`apt-mark showmanual` does not list it, or `brew info` says it was not installed on request) stays in the plan once, with the note `(installed as a dependency; installing it marks it as chosen by you)`: `apt-get install` marks it as manually installed and `brew install` as installed on request, so that `apt-get autoremove` or `brew autoremove` keeps it, and the next run leaves it out. **This installation can upgrade it**, from any repository configured on this machine, but never out of the version the file asks for: `plan` shows both versions (`22.11.0 -> 22.12.0`), and with `"22"` or `"16.4"` the package is installed again only when the version offered was checked and satisfies it, as `valise check` decides (apt gets that exact version, `package=version`, which takes precedence over the priorities of `/etc/apt/preferences`). No third-party repository is added only to mark a package. In any other case (no such version is offered, only an older one with apt, apt has no package lists, or the versions were not checked, because the query failed or with `--no-verify`), the plan does not fail: the package is left as it is, with a warning that gives the command to mark it yourself (`sudo apt-mark manual <package>`, `brew tab --installed-on-request <formula>`). Casks are not told apart. `dnf install` and `pacman -S --needed` do not change that mark, so with them such a package is left out, and removing unused dependencies could remove it later; mark it yourself with `sudo dnf mark user <package>` or `sudo pacman -D --asexplicit <package>`.

What cannot be read (the installed packages, those marks, a service, the files of mise) is a warning, and stays in the plan.

## Problems of a plan

Problems go to stderr as `error: <path>: <message>` or `warning: <path>: <message>`:

- **Errors** make the plan unusable on this machine: a tool not available with its package manager, a minor version with brew, a third-party repository the version needs (`"lts"`, `"16"`) without packages for this release or for the architecture of this machine (`error: tools.postgresql: pgdg has no packages for riscv64 (it publishes amd64, arm64)`), `"system"` for a tool the distribution does not ship (such as `vscode`, only in Microsoft's repository), a package the package manager does not offer (`error: tools.docker: package docker.io is not available in the configured apt repositories`) or a minor version it does not offer (`error: tools.postgresql.version: no 16.4 version of postgresql-16 is available; available: 16.2, 16.3`). With apt, when a package is not found and the package lists are empty (a fresh Debian or Ubuntu image, or after `rm -rf /var/lib/apt/lists/*`), one more error follows those of the packages, `the apt package lists are empty; run 'sudo apt-get update' first`; `plan` and `unpack` give it (not with `--no-verify`), `check` does not. A tool with an error is left out of the plan.
- **Warnings** do not: `"latest"` of a tool installed from its own repository falls back to the distribution's package when that repository does not publish this release or architecture (`docker` installs `docker.io` instead of `docker-ce`; without a distribution package it is an error), services are not enabled when systemd is not running (common on WSL), with the command to enable them by hand, and the package manager could not be queried (`warning: tools: could not check packages with apt-cache: <reason>`): the plan is then shown unchecked.

Only the platforms listed in [Supported platforms](platforms.md) are supported; on any other machine `plan` stops with an error.

Exit status: `0` the plan has no errors (warnings allowed), `3` the plan has errors, `2` invalid file, `1` any other error (the file cannot be read, the catalog cannot be loaded, or this machine cannot be detected or is not supported).
