# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.7.0-beta.3] - 2026-12-30

`valise init` creates your first `valise.toml` without writing it by hand.

### Added

- `valise init` creates a first `valise.toml`: it asks what you work with
  (Node.js, Python, Go) and which tools to write, or offers the whole
  catalog. `--env=node,python` (or `valise --env=...`) skips the first
  question, and `--yes` writes the recommended tools without asking. It
  installs nothing and never replaces a file without `--force`. See
  [docs/init.md](https://github.com/valise-dev/valise-cli/blob/v0.7.0-beta.3/docs/init.md).

### Known limitations

- `add`, `remove` and `diff` are not implemented yet.
- `[ports]`, `[firewall]` and `[network]` are validated but not applied,
  and `type = "server"` changes nothing yet.
- macOS is experimental: Homebrew services and Intel Macs are not tested,
  the checklist of `init` has not been used by hand on a Mac, and the
  binaries are not notarized by Apple.

## [0.7.0-beta.2] - 2026-12-29

First release with signed archives. The program does not change since
`0.7.0-beta.1`.

### Security

- The release archives and `checksums.txt` have a signed build provenance
  attestation: `gh attestation verify` checks that this repository built
  them. See
  [Install](https://github.com/valise-dev/valise-cli/blob/v0.7.0-beta.2/README.md#install).

### Documentation

- The install steps of the README are download, verify and install, so
  that the archive can be verified before anything runs.

### Known limitations

- Those of `0.7.0-beta.1`, except that the archives are now signed. The
  macOS binaries are not notarized by Apple.

## [0.7.0-beta.1] - 2026-12-29

First public beta. Try it first in a virtual machine or a container.

### Added

- Reference of every section and key of `valise.toml` in
  [docs/valise-toml.md](https://github.com/valise-dev/valise-cli/blob/v0.7.0-beta.1/docs/valise-toml.md).
- Logo and brand assets in `assets/logo/`.

### Changed

- `LOCPATH`, `NLSPATH` and `PATH_LOCALE` in `[env_vars]` are risky
  variables: they change where every program loads its locale data and
  messages from, so `unpack` asks for a separate confirmation before
  writing them.
- More variables of `[env_vars]` are risky: `OPENSSL_CONF`,
  `OPENSSL_MODULES`, `OPENSSL_ENGINES`, `HOMEBREW_*`, `PIP_*`, `UV_*`,
  `XDG_CONFIG_HOME`, `XDG_CONFIG_DIRS`, `XDG_DATA_HOME`, `XDG_DATA_DIRS`,
  `LUA_PATH*`, `LUA_CPATH*`, `LUA_INIT_*`, `RUSTC`,
  `RUSTC_WORKSPACE_WRAPPER`, `CARGO_BUILD_RUSTC` and
  `CARGO_BUILD_RUSTC_WRAPPER`.
- `valise plan` and `valise unpack` leave out what this machine has
  already, with the criterion of `valise check`: the packages of
  `[tools]` installed with the version asked for (and the third-party
  repositories only they need), their services enabled and running, and
  the `[mise]` tools installed and in the global mise configuration. They
  are listed under `Already installed, left as they are`. A second
  `unpack` with nothing left to do asks nothing and ends with `Nothing
  was changed.`; hooks still run, with their own confirmation.
- `unpack` no longer upgrades `"latest"` when it is run again: any
  installed version satisfies it. Upgrade with your package manager and
  `mise upgrade`. With apt and Homebrew, a package installed only as a
  dependency is installed once, which marks it as chosen by you and can
  upgrade it, never out of the version asked for; when it cannot be
  installed again within it, or that was not checked (`--no-verify`), the
  plan warns and leaves it as it is. See
  [ADR 0011](https://github.com/valise-dev/valise-cli/blob/v0.7.0-beta.1/docs/adr/0011-skip-installed.md).

### Fixed

- `valise check` no longer fails on a Mac whose Homebrew cache is empty,
  where brew downloads its index first and reports the progress as if it
  were an error.

### Documentation

- The README is a short introduction, and the details of each command
  are in [docs/](https://github.com/valise-dev/valise-cli/blob/v0.7.0-beta.1/docs/README.md).

### Known limitations

- `init`, `add`, `remove` and `diff` are not implemented yet.
- `[ports]`, `[firewall]` and `[network]` are validated but not applied,
  and `type = "server"` changes nothing yet.
- macOS is experimental: Homebrew services and Intel Macs are not
  tested.
- The binaries are not signed: `checksums.txt` detects a corrupted
  download, not a tampered release.

## [0.6.0] - 2026-12-28

### Added

- `valise unpack` generates the locales that `LANG`, `LC_ALL` and the
  `LC_` categories of `[env_vars]` name and this machine does not have,
  with `sudo` and under the main confirmation, after the packages.
  Debian and Ubuntu (package `locales`, installed when missing) and Arch
  Linux enable the line in `/etc/locale.gen`, after a backup copy and in
  one step, and run `locale-gen`; Fedora installs
  `glibc-langpack-<language>`. A locale the system does not support, and
  any missing one on macOS, is only a warning, and so are locales that
  cannot be read after the packages are installed and a locale still
  missing after these steps. `locale-gen` removes the locales that
  `/etc/locale.gen` does not enable: the ones of `[env_vars]` are enabled
  there too, and a warning lists the others.
- `valise plan` shows those steps in a `Locales (sudo)` section, and
  `valise check` warns for each missing locale without changing its exit
  status. The summary of an `unpack` that stops lists the steps skipped
  apart from the ones done. See [ADR 0010](docs/adr/0010-unpack-locales.md).

### Changed

- Without a terminal, `valise unpack` runs `apt-get` with
  `DEBIAN_FRONTEND=noninteractive` when sudo accepts that variable, which
  it checks first with `true`, so that debconf no longer fills the output
  with front end warnings.

## [0.5.1] - 2026-12-23

### Added

- Catalog 2026.12.5: tools `tree`, `unzip`, `poppler` (the PDF
  utilities: `poppler-utils` with apt and dnf, `poppler` with pacman and
  brew), `tesseract` (`tesseract-ocr` with apt) and `tesseract-spa`, the
  Spanish data of Tesseract (`tesseract-ocr-spa`, `tesseract-langpack-spa`,
  `tesseract-data-spa`; brew `tesseract-lang`, which holds every
  language), checked on Debian 13 and 12, Ubuntu 24.04, Fedora 45, Arch
  Linux and the Homebrew API on 2026-12-23.

### Changed

- The `valise pack` review lists the packages not in the catalog that you
  chose first and by name, and only counts those of the base system and
  the shared libraries (`90 base system packages and libraries not
  listed`), which used to fill the list: with apt, `Priority` `required`
  or `important` and `Section` `libs` or `oldlibs` (read with the same
  `dpkg-query` run); with pacman, the `base` meta package. What is
  captured to `[tools]` does not change.
- `valise pack` also looks for loose programs of `catalog/mise-names.txt`
  in `/usr/local/bin`, after the directories of the user: the AWS CLI v2
  installer's link `/usr/local/bin/aws` and a `kubectl` copied there are
  proposed, unchecked, as `aws-cli` and `kubectl`. Links into Homebrew's
  directories under `/usr/local`, `/Applications` or the npm globals of
  `/usr/local/lib/node_modules` are not loose programs. On WSL, links
  into `/mnt/wsl` (Docker Desktop's `kubectl`) or a Windows drive
  (`/mnt/c`) are listed as not captured (`provided by Docker Desktop or
  Windows through WSL`). See
  [ADR 0009](docs/adr/0009-pack-detects-tools.md).
- With apt, a multi-arch package installed for several architectures
  (such as `libc6` for amd64 and i386) now takes the first installed
  record of `dpkg-query`; there is no practical effect, as `Multi-Arch:
  same` packages share the version.

## [0.5.0] - 2026-12-23

### Added

- New `[mise]` section: tools that [mise](https://mise.jdx.dev/)
  installs as your user (`tools = { node = "lts", pnpm = "latest" }`).
  Only mise registry short names are installed; entries with an explicit
  backend (`npm:`, `cargo:`, `owner/repo`...) are a warning and skipped,
  and `ref:`, `path:`, `prefix:` and `sub-` versions are refused.
- `valise plan` shows the `mise use --global <tool>@<version>...` command
  exactly as `unpack` runs it, the mise program and the global mise
  configuration file it writes. mise must be in the system directories
  (never `PATH`) or installed by `[tools]`; otherwise the plan has an
  error with the hint `add mise = "latest" to [tools]` (on Fedora, a hint
  to install it from the COPR repository `jdxcode/mise`).
- `valise unpack` runs `mise use --global` as your user after git and
  before the hooks, with the mise found again after the packages, after
  its own confirmation (`Install these tools with mise?`, not skipped by
  `--yes`) or with the new flag `--allow-mise-install` without a
  terminal, and without your `MISE_` variables. The valise block of the
  rc file gets the line that activates mise
  (`eval "$('/usr/bin/mise' activate bash)"`, zsh and fish too), fixed
  text with the absolute path of mise; the block may now hold only this
  line. The plan warns when the rest of the rc file already activates
  mise.
- `valise check` compares the `[mise]` tools with the global mise
  configuration and the installs directory of mise, without running it
  (`ok`, `missing`, `not in the mise config`; exit `4` when they differ),
  and shows `[tools]` programs found under mise as `managed by mise`.
- `valise pack` writes `[mise]` from the `[tools]` of the global mise
  configuration, read as a file, with `mise = "latest"` in `[tools]` when
  mise is not installed from the packages; checklist rows and the new
  flag `--no-mise`.
- Catalog 2026.12.3: tool `mise` (apt from the mise repository, pacman
  from `extra`, brew; not available with dnf) and repository `mise`
  (`https://mise.jdx.dev/deb`, suite `stable`, key fingerprint
  `24853EC9F655CE80B48E6C3A8B81C9D17413A06D`). See
  [ADR 0008](docs/adr/0008-mise-tools.md).
- `valise pack` finds tools installed without mise and proposes them for
  `[mise]`, reading files only and running none of them: node from nvm,
  fnm or volta (with pnpm and yarn), python from pyenv, ruby from rbenv,
  go from goenv, the global `~/.tool-versions` of asdf, java, gradle,
  maven and kotlin from SDKMAN, rust from rustup, go and node installed
  by hand in `/usr/local`, and programs of a curated list of mise names in
  `~/.local/bin`, `~/.cargo/bin` and `~/go/bin`. Versions are reduced to
  the major (`3.12` for python, ruby, go and rust); each tool is written
  once (the mise config, then version managers, installs by hand and
  loose programs), and rows say where it comes from
  (`node  "22"  from nvm → mise`). Loose programs, and asdf entries that
  are neither a runtime nor in the curated list, start unchecked and are
  written without the checklist only with the new flag `--include-loose`;
  uv tools and npm and pipx globals are listed as not captured. New flag
  `--no-detect`; `--exclude` now also leaves a tool out of `[mise]`, and
  takes a mise name that is not a catalog tool id. See
  [ADR 0009](docs/adr/0009-pack-detects-tools.md).
- `valise check` says where a tool installed without mise comes from:
  `found via nvm (...)` instead of `not managed` for a `[tools]` program
  in `PATH` under the directories of a version manager or of an install
  by hand (a warning, as before), and
  `missing (requested 22; found via nvm at ...)` for a `[mise]` tool not installed with mise (still a difference, exit `4`).
- Catalog 2026.12.4: `catalog/mise-names.txt`, the curated list of mise
  registry short names (and the programs they put in `PATH`) that `pack`
  looks for as loose programs, checked against the mise registry on
  2026-12-22.

### Security

- `MISE_*` variables in `[env_vars]` are risky: they need their own
  confirmation, or `--allow-risky-env` without a terminal.
- `unpack` runs only a mise from the system directories (owned and
  writable by root alone; with Homebrew, next to `brew`), and the
  activation line is written by valise with that path shell-quoted,
  never taken from the file. `mise use` runs without the inherited
  `MISE_` variables, so they cannot redirect its configuration, data or
  the programs it runs, and in your home directory with
  `MISE_CEILING_PATHS` set to it, so it does not read the `mise.toml`,
  `.tool-versions` or `[env]` of the project you run `valise` from.
- The detection of tools installed without mise only reads: bounded files
  (64 KiB) and directories, symbolic links read without following them
  (but to a directory or a regular file read), never a project file or a
  git repository, never `~/.npmrc`. It reads only a fixed list of
  environment variables, which hold the paths to look in, and never
  writes them; names and versions that look like a secret are not shown
  nor written.

## [0.4.0] - 2026-12-22

### Added

- `valise plan` and `valise unpack` handle `[dotfiles]`, first of the
  sections of your account: every file under the top-level dot entries
  of the dotfiles tree (but `.git`, `.github`, `.gitignore`,
  `.gitmodules`, `.gitattributes`) is linked (`mode = "symlink"`) or
  copied (`mode = "copy"`) to `~/<its path>`, file by file, with the
  directories on the way created. A file already there that differs is
  moved first to `~/.local/state/valise/backup/<timestamp>/` (`0700`),
  and the plan lists it. Folders, `[env_vars]` and `[git]` are planned
  against the files as the dotfiles leave them; the plan notes when they
  write into the dotfiles repository. A relative source starts from the
  directory of `valise.toml`. An `https://` source is cloned into
  `~/.dotfiles` by the git of the system directories, after its own
  confirmation (not skipped by `--yes`) or with the new flag
  `--allow-dotfiles-clone` without a terminal; only public repositories
  clone (no credential helper, no prompt, no hooks, no submodules, https
  only), into a temporary directory renamed into place once its origin
  is checked and the write permission of the group and others is
  removed from what it cloned, so that a clone made with umask `002`
  (Fedora, RHEL) is placed whole. After the clone the plan of the account is made again,
  shown and, in a terminal, confirmed again. An existing `~/.dotfiles`
  whose origin is the source URL is used as it is. A `git@` source is a
  warning. See [ADR 0007](docs/adr/0007-unpack-dotfiles.md).
- `valise plan` and `valise unpack` handle `[shell]`: the login shell is
  changed with `sudo usermod --shell <path> -- <user>`, the last step run
  as root, with the path `/etc/shells` lists (read again right before
  the step; a shell installed by `[tools]` is looked up there after
  installing it). Users not in `/etc/passwd` and macOS get a warning and
  no step. When the login shell changes, `[env_vars]` go to the rc file
  of the new shell.
- `valise plan` and `valise unpack` handle `[git]`: `user.name`,
  `user.email` and `init.defaultBranch` are set in `~/.gitconfig` (or the
  XDG git configuration file when only that one exists) by editing only
  their lines, never running git; the file is checked like the rc file
  and written atomically, keeping its mode. See ADR 0006.

- `valise pack` writes `[env_vars]`: from the environment only a fixed
  list (`EDITOR`, `VISUAL`, `PAGER`, `MANPAGER`, `LANG`, `LANGUAGE`, the
  `LC_` variables, `TZ`, `GOPATH`, `GOBIN`, `GOPROXY`, `GOPRIVATE`,
  `GOFLAGS`, `PNPM_HOME`, `NPM_CONFIG_PREFIX`, `PYENV_ROOT`, `PIPX_HOME`,
  `CARGO_HOME`, `RUSTUP_HOME`, `JAVA_HOME`), plus the variables of the
  `# >>> valise >>>` block of `~/.bashrc`, `${ZDOTDIR:-~}/.zshrc` or
  `config.fish`, read strictly (`export NAME='value'`, `set -gx NAME
  'value'`). The home directory is written as `{{ user.home }}`, and a
  value that looks like a secret, a URL with user information or the
  value of a variable whose name says it is a secret (`*TOKEN*`,
  `*PASSWORD*`, `*_KEY`, ...) as `${secret:NAME}`. `--no-env` leaves
  the section out.
- `valise pack` proposes `[folders]` for `~/code`, `~/projects`,
  `~/Projects`, `~/src`, `~/dev`, `~/work`, `~/repos` and `~/go`,
  unchecked; `--folders` writes them, `--folder NAME=PATH` adds one of
  your own and `--no-folders` detects none.
- `valise pack --redact` also leaves out the env values that hold the
  user name, `GOPRIVATE`, and a `GOPROXY` or `NPM_CONFIG_PREFIX` naming
  a non-public host.
- `shellquote.Unquote` and `UnquoteFish`, the exact inverses of `Quote`
  and `QuoteFish`.
- `valise plan` and `valise unpack` handle `[folders]` and `[env_vars]`,
  as your user and never with sudo, after the steps. Folders are expanded
  (`~`, templates), resolved through symbolic links and checked against
  the system directories again before `mkdir -p`; a folder that exists
  and is not a directory is a plan error. Variables go to the
  `# >>> valise >>>` block of `~/.bashrc`, `${ZDOTDIR:-~}/.zshrc` or
  `config.fish`, which is replaced as a whole (or added at the end)
  keeping the rest of the file byte for byte, written atomically with its
  mode kept (new files `0644`, `0600` with a secret). The rc file must be
  a regular file of yours inside your home directory once its links are
  resolved. `${secret:NAME}` values are asked once each in a terminal,
  without echo, and never printed. Risky variables (`PATH`, `LD_*`,
  `PS1`, `NODE_OPTIONS`, proxies, TLS trust, package sources such as
  `GOPROXY` or `PIP_INDEX_URL`, ...) need their own
  confirmation, or `--allow-risky-env` without a terminal. See
  [ADR 0005](docs/adr/0005-unpack-user-configuration.md).

### Security

- A `[dotfiles]` source that is an `https://` URL with credentials (a
  user name or token before the host) is invalid, and the message never
  quotes the URL; the clone of `unpack` disables every git credential
  helper and prompt, so a token is never asked for nor stored.
- `[dotfiles]` only reads a tree that no other user can change, as the
  `StrictModes` of ssh: the tree and every directory above it up to `/`
  must be owned by you or root and not be writable by the group or by
  others, or nothing is applied; a file, link or directory inside the
  tree that breaks the rule is skipped with a warning (fix a local tree
  with `chmod -R go-w`). Copies never keep the group or other write bits
  of the file copied. The clone `unpack` makes loses those bits before
  it is kept, never through a symbolic link and only on your own files
  inside its `0700` directory; local trees and an existing
  `~/.dotfiles` are never changed.
- Built with Go 1.27.5, which fixes vulnerabilities in the standard
  library that the binary reaches: `net/http` and HTTP/2 (GO-2026-7049,
  GO-2026-7051, GO-2026-7052), used to download the signing keys of
  third-party repositories, and `encoding/json` (GO-2026-7038), used to
  read `brew services`. Releases up to 0.3.0 were built with Go 1.27.4.

## [0.3.0] - 2026-12-07

### Added

- `valise pack` writes `[shell]` (from `$SHELL`: bash, zsh or fish),
  `[git]` `name`, `email` and `default_branch` (from the global git
  configuration, read by its own parser without running git; `[include]`
  is not followed and the review says so) and, when checked or with
  `--dotfiles`, `[dotfiles]` `source` from the origin of a dotfiles
  repository found at `~/.dotfiles`, `~/dotfiles`, `~/.config/dotfiles`,
  chezmoi or yadm, without the credentials of its URL.
  `--dotfiles=SOURCE` writes a source of your own. The checklist shows
  these rows with their section; the dotfiles row starts unchecked.
  `--no-shell` and `--no-git` leave those sections out.
- `valise pack --redact` leaves out the git name and email and
  `[dotfiles]`, and says so in the header of the file. It no longer exits
  with "not implemented yet".
- `valise pack` checks every value it writes for secrets (private keys,
  AWS, GitHub, GitLab, Slack, Google and Stripe tokens, JWTs, passwords in
  URLs, long random strings) and leaves out the ones that look like one,
  listed in the review by kind, never shown.

- Release archives include `THIRD_PARTY_NOTICES`, the license texts of
  the Go runtime and standard library and of every third-party module
  linked into `valise`. `make notices` regenerates it and CI checks that
  it is up to date.
- `valise pack` on a terminal reviews the captured tools as an interactive
  checklist, all checked: arrows or j/k move, space toggles a tool, a
  toggles all, enter confirms, esc, q or Ctrl-C cancel. Unchecked tools
  are left out as with `--exclude`, services included, then a one-key
  question `Write <file>? [y/N]` asks before writing; unchecking every
  tool writes nothing. The machine, excluded tools, packages not captured
  and warnings are still printed as plain text above it. `--no-tui` keeps
  the plain-text review; `--yes`, `--stdout` and runs without a terminal
  never show the checklist. Cancelling exits 0 with nothing written; a
  SIGINT or SIGTERM sent to the process restores the terminal and exits
  130 or 143. Built on `golang.org/x/term` alone: it runs no program and
  uses no colours (reverse video for the cursor row unless `NO_COLOR`).

## [0.2.0] - 2026-12-07

### Added

- `valise pack` captures the tools of this machine into a `valise.toml`:
  the packages installed explicitly (`apt-mark showmanual`, `dnf
  repoquery --userinstalled`, `pacman -Qe`, `brew leaves`) that the catalog
  knows, including distribution substitutions (valkey, moby-engine,
  base-devel...) and versioned package names (postgresql-16, nodejs22-bin,
  node@22). It writes the major of the installed version for tools with
  majors, else "latest" (or "system" when only that installs the same
  package), and `service = true` for enabled services. It shows a review
  (tools, excluded tools, packages not captured) and asks before writing;
  `--yes`, `--exclude`, `--force` and `--stdout` (or `-f -`). The file is
  checked like `valise check` does before it is written atomically with
  mode 0644; a symbolic link at the destination is refused. Other sections
  and `--redact` (which exits 1 for now) come later.

### Fixed

- Releases built by the release workflow now carry their CHANGELOG
  section as release notes (v0.1.1 was published without them).

## [0.1.1] - 2026-12-07

### Added

- Prebuilt binaries for Linux and macOS (amd64 and arm64) attached to each
  GitHub release, with SHA-256 checksums (`checksums.txt`). See "Install"
  in the README.
- Release workflow: a `vX.Y.Z` tag on `main` builds the archives with
  GoReleaser and publishes them with the CHANGELOG section as release notes.
- `make release-check` and `make release-snapshot` to validate and try the
  release build locally.

### Fixed

- A container running on a WSL2 host (Docker, Podman, systemd-nspawn) is no
  longer reported as WSL, so the plan no longer says "on WSL" nor suggests
  editing `/etc/wsl.conf` there.
- When the apt package lists are empty, as on a fresh Debian or Ubuntu image
  or after `rm -rf /var/lib/apt/lists/*`, `valise plan` and `valise unpack`
  now add one error saying so: "the apt package lists are empty; run
  'sudo apt-get update' first".

### Security

- `mise.lock` pins the download URL and SHA-256 checksum of every
  development tool; CI installs them with `--locked`.

## [0.1.0] - 2026-12-06

First release: the minimum useful product. `valise` reads a `valise.toml`,
shows what it would install, installs it after confirmation and checks the
machine against the file.

### Added

- `valise.toml` schema version 1, validated with clear `file:line:column`
  messages for every problem.
- Platform detection: operating system, distribution, WSL, systemd and
  package manager.
- Supported platforms:
  - Debian and Ubuntu (and derivatives) with apt.
  - Fedora with dnf.
  - Arch Linux and derivatives with pacman.
  - macOS with Homebrew.
  - All Linux platforms work natively or under WSL.
- Embedded tool catalog: curated tools with their package for each package
  manager, systemd unit, versions and LTS. Fedora and Arch use their own
  packages: Valkey for `redis`, `moby-engine` for `docker` on Fedora.
- `valise check`:
  - validates the file and its tools against the catalog;
  - compares this machine with the file: each tool is `ok`, `missing`,
    `different version`, `not managed`, `skipped` or `not available`;
  - reports whether each service is enabled and running;
  - exits with 4 when the machine differs from the file.
- `valise plan`: shows what `unpack` would do without changing anything, and
  verifies packages and versions with the package manager offline.
- `valise unpack`:
  - applies the plan after confirmation, or with `--yes`;
  - lists root steps apart and runs them with `sudo`;
  - enables services;
  - runs hooks after dropping sudo credentials, with their own confirmation
    or `--allow-hooks`.
- Third-party apt repositories (for example NodeSource and GitHub CLI): the
  key is downloaded over HTTPS only and must match a pinned fingerprint.
- `valise search` (with `--category`) to look up the catalog, and
  `valise envs` to list the environment packages.
- Exit codes:
  - 0: success;
  - 1: error;
  - 2: invalid file;
  - 3: the plan has errors;
  - 4: the machine differs from the file;
  - 130/143: interrupted.

### Security

- `unpack` refuses to run as root.
- `sudo` and every program run as root are taken only from system
  directories, with root ownership checked along the whole symlink chain.
- No shell is used and package names are never taken as options.
- apt never removes packages.
- On Arch:
  - `valise` never runs `pacman -Sy`;
  - packages in `IgnorePkg`/`IgnoreGroup` are refused.
- Everything printed from files or programs is escaped for the terminal.
- CI scans for secrets (gitleaks) and vulnerable dependencies (govulncheck).
- Actions and tools are pinned.

### Known issues

- Inside a Docker container on a WSL host, the platform is reported as WSL.
- `valise plan` does not suggest `apt-get update` when the apt lists are
  empty.
- apt preferences (pins) are not taken into account.
- macOS support is covered by unit tests only, not yet on a real Mac.
- No prebuilt binaries yet: build from source (see the README).

[Unreleased]: https://github.com/valise-dev/valise-cli/compare/v0.7.0-beta.3...HEAD
[0.7.0-beta.3]: https://github.com/valise-dev/valise-cli/compare/v0.7.0-beta.2...v0.7.0-beta.3
[0.7.0-beta.2]: https://github.com/valise-dev/valise-cli/compare/v0.7.0-beta.1...v0.7.0-beta.2
[0.7.0-beta.1]: https://github.com/valise-dev/valise-cli/compare/v0.6.0...v0.7.0-beta.1
[0.6.0]: https://github.com/valise-dev/valise-cli/compare/v0.5.1...v0.6.0
[0.5.1]: https://github.com/valise-dev/valise-cli/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/valise-dev/valise-cli/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/valise-dev/valise-cli/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/valise-dev/valise-cli/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/valise-dev/valise-cli/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/valise-dev/valise-cli/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/valise-dev/valise-cli/releases/tag/v0.1.0
