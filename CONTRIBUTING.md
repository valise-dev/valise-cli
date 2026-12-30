# Contributing to valise-cli

Thanks for your interest in valise-cli. This guide explains how to set up the project, how changes are proposed and how to add an environment package to the catalog.

By participating you agree to follow the [Code of Conduct](CODE_OF_CONDUCT.md). To report a vulnerability, read [SECURITY.md](SECURITY.md) instead of opening an issue.

## Development setup

Tool versions are pinned in [`mise.toml`](mise.toml) (Go, golangci-lint, gitleaks, govulncheck and GoReleaser), and [`mise.lock`](mise.lock) records the download URL and SHA-256 checksum of each one for Linux and macOS on x64 and arm64, so `mise install` refuses a download that does not match. CI installs in locked mode (`MISE_LOCKED=1`): a tool missing from `mise.lock` fails the job. After changing a version in `mise.toml`, refresh the lockfile and commit both:

```bash
mise lock --platform linux-x64,linux-arm64,macos-x64,macos-arm64
```

```bash
git clone git@github.com:valise-dev/valise-cli.git
cd valise-cli
mise install        # installs the pinned Go, golangci-lint, gitleaks, govulncheck and GoReleaser
make help           # list available targets
```

Without mise, install the Go, golangci-lint, gitleaks, govulncheck and GoReleaser versions listed in `mise.toml` manually.

| Command | What it does |
|---|---|
| `make build` | Build `bin/valise` |
| `make test` | Unit tests |
| `make test-race` | Unit tests with the race detector (needs a C compiler; used in CI) |
| `make vet` | `go vet` |
| `make lint` | `golangci-lint` (config in `.golangci.yml`) |
| `make vuln` | `govulncheck`: known vulnerabilities in dependencies and the Go toolchain (needs `mise install`) |
| `make secrets` | `gitleaks`: scans the git history for committed secrets (needs `mise install`) |
| `make e2e` | Container tests of `check`, `plan` and `unpack` (needs Docker; see below) |
| `make release-check` | `goreleaser check`: validates `.goreleaser.yaml` (needs `mise install`) |
| `make release-snapshot` | Builds every release archive into `dist/` with a snapshot version, without publishing (needs `mise install`; see [Releasing](#releasing)) |
| `make notices` | Regenerates `THIRD_PARTY_NOTICES`: the license texts of the Go distribution and of every third-party module linked into `valise` for the release targets (`internal/tools/notices`) |
| `make notices-check` | Fails if `THIRD_PARTY_NOTICES` is out of date |
| `make fmt` | Format the code |

CI runs `go mod tidy -diff`, `notices-check`, `vet`, `test-race`, `lint`, `secrets`, `vuln`, `build` and `release-check` on every pull request, and the container tests on every pull request and push to `main`.

### Container tests

`test/e2e/run.sh` runs a static `valise` binary inside a fresh container of a stock image, as a user `tester` that has no password and whose only sudo rule is `NOPASSWD: ALL`, and checks exit codes and key output lines. It prints `PASS` or `FAIL` per scenario and exits 1 when any fails (2 on a usage or setup error). The container is removed at the end; nothing runs on your machine outside Docker.

```bash
make e2e                               # debian:trixie, distro suite
make e2e IMAGE=ubuntu:24.04
make e2e IMAGE=fedora:45
make e2e IMAGE=archlinux:latest
make e2e IMAGE=debian:trixie SUITE=repos
```

`make e2e` builds `bin/valise-e2e` (`CGO_ENABLED=0 GOOS=linux`, `-trimpath`) and calls `test/e2e/run.sh [--suite distro|repos] <image> <binary>`. The manifests are in `test/e2e/manifests/`. `run.sh` finds the package manager of the image (apt, dnf or pacman), installs `sudo` with it (on Arch with `pacman -Syu`, a full upgrade inside the throwaway container) and expects that manager's install line and messages; the `repos` suite needs an apt image.

| Suite | Scenarios | In CI |
|---|---|---|
| `distro` | invalid file (exit 2); `unpack` as root refused (exit 1); a plan error, `vscode = "system"`, in `plan` and `unpack` (exit 3); `check` before `unpack` (exit 4); `plan` lists the packages; `unpack --yes --allow-hooks` installs jq, tmux, htop and redis (valkey on Fedora and Arch) and runs a hook; `check` after it (exit 0, "This machine matches the file."); `pack --yes -f /tmp/packed.toml` writes jq, tmux, htop and redis, a second run without `--force` is refused (exit 1), and `check` of the packed file exits 0; the `installed_suite` (see below); a hooks-only file runs its hook as the user; the `userconf_suite`, the `detect_suite` and the `locale_suite` (see below); on apt images, last, with the package lists removed, `plan` of a package that is not installed (`not-installed.toml`) exits 3 with the empty-lists hint, and of installed ones (`packages.toml`) exits 0, also when one is only a dependency (`apt-mark auto`), with a warning | `ci.yml`, job `e2e`: `debian:trixie`, `debian:bookworm`, `ubuntu:24.04`, `fedora:45`, `archlinux:latest` (fail-fast off), on every pull request and push to `main`; blocks |
| `repos` | `unpack --yes` with node LTS (NodeSource), gh (GitHub CLI) and git, then `check` (exit 0) and a second `unpack` that adds no repository and runs nothing; mise from its repository and jq with `mise use` (`mise.toml`), then `check` and a second `unpack` that runs no `mise use` and keeps `~/.bashrc` as it was; `mise-partial.toml`, run from a directory with an untrusted `mise.toml`, installs only yq | `e2e-repos.yml`: `debian:trixie`, on push to `main` and by hand (`workflow_dispatch`); never runs on pull requests |

**macOS.** `test/e2e/macos.sh` runs without a container: `check`, `plan`, `unpack` (the formula `tree`, a folder and a variable in `~/.zshrc` of a temporary home), a second `unpack` that changes nothing, and `pack`. It removes and installs `tree` on the machine, so it only runs with `CI=true`. `macos.yml` runs it, with `make vet test-race build`, on pull requests that touch code and by hand (`workflow_dispatch`); it is not a required check.

The `installed_suite` of the `distro` suite runs `unpack` again on the machine where `happy.toml` was applied, without `--yes` when nothing must be left to do (without a terminal, a plan with changes is refused): `packages.toml` (its packages, without service or hook) changes nothing, `partial.toml` installs only `tree`, and on apt, after `apt-mark auto jq`, jq is installed once, which marks it as manual, and then left out.

The `userconf_suite` of the `distro` suite creates a user `uconf` without sudo and runs `plan` and `unpack --yes --no-verify` as that user with the manifests `userconf.toml`, `userconf2.toml` and `userconf-conflict.toml`: folders created, the valise block written to `~/.bashrc` with the risky variable (`PATH`) and the `${secret:...}` skipped, a re-run that writes nothing, a second file that replaces the block in place, `--allow-risky-env`, fish (`config.fish`, read back by `pack`), a plan error that changes nothing (exit 3) and an rc file linked outside the home directory, refused (exit 3). The `gitshell_suite` then creates a user `gshell` allowed to run sudo without a password and runs `plan` and `unpack --yes --no-verify` with `gitshell.toml` (installs git and zsh; zsh is not in `/etc/shells` before) and `gitshell-again.toml` (the same without `[tools]`): the login shell changed with `usermod` (`getent passwd`), a `~/.gitconfig` with comments, `[alias]` and `[include]` edited in place to exactly `gitshell-expected.gitconfig` and read back with `git config --global`, `[env_vars]` in `~/.zshrc`, a re-run with nothing to change and the same sha256, a `~/.gitconfig` linked outside the home directory refused (exit 3) and an XDG-only `~/.config/git/config` edited in place.

The `detect_suite` of the `distro` suite creates a user `detect` without mise and writes fake layouts of version managers, without network and running none of them: `~/.nvm/alias/default` (`22`) with an empty executable `~/.nvm/versions/node/v22.11.0/bin/node`, `~/.pyenv/version` (`3.12.4`) with `versions/3.12.4`, `~/.tool-versions` with `terraform 1.9.0` and `my-plugin 1.0.0`, an empty executable `~/.cargo/bin/rg`, a link `~/.local/bin/ruff` into `~/.local/share/uv/tools` and, as root, `/usr/local/go/VERSION` (`go1.27.5`) and an empty executable `/usr/local/bin/kubectl` (both removed at the end). `pack --yes --stdout` must write `node = "22"`, `python = "3.12"`, `terraform = "1"` and `go = "1.27"` to `[mise.tools]`, list ripgrep, kubectl and my-plugin unchecked, not written, and ruff as a uv tool not captured; `--include-loose` adds `ripgrep`, `kubectl` and `my-plugin`; `--exclude node,terraform` leaves both out of `[mise]` (terraform is a mise name, not a catalog id); `--no-detect` writes none of them; and `check` of a file with `[mise]` node exits 4 with `missing (requested 22; found via nvm at /home/detect/.nvm/alias/default)`.

The `init_suite` of the `distro` suite runs `init` without a terminal: refused without `--env`, then `--env=node,python,go --yes` writes a file that `plan` must accept on that distribution (Fedora leaves out `build-essential`), and a second run without `--force` is refused. The wizard needs a terminal, so it is covered by unit tests.

The `locale_suite` of the `distro` suite creates a user `loc` allowed to run sudo without a password. With `locale.toml` (`en_US.UTF-8`), `check` warns about the missing locale, `plan` shows the steps of the image's package manager, `unpack --yes` generates it without debconf's front end warnings, a login shell sets it without `Cannot set`, `/etc/locale.gen` keeps its mode and owner and has a backup (apt and pacman), and a second `unpack` changes nothing. With `locale-codeset.toml` (`vi_VN.UTF-8`, which the system lists as `vi_VN UTF-8`), `unpack` generates it, `LC_ALL=vi_VN.UTF-8 locale charmap` prints `UTF-8` and a second run changes nothing. The Arch image has no definition of `vi_VN` (`NoExtract` in its `pacman.conf`): there `unpack` must only warn, and `locale-codeset-arch.toml` (`en_AG.UTF-8`) takes its place. On apt and pacman, with three locales made with `localedef` and `locale-kept.toml` (`LANG` missing, `LC_TIME` one of the three), `unpack` keeps the one of `LC_TIME`, warns only about the ones `locale-gen` removes (the one in a directory only on Ubuntu), and a second run changes nothing. With `locale-unsupported.toml` (`en_XX.UTF-8`), `unpack` only warns, exits 0 and does not run `locale-gen`.

The containers run no systemd, so services are not enabled or compared. The sudo credentials check before hooks (`sudo -k`) is not tested: with `NOPASSWD` there are no credentials to drop. In CI the images are pinned by digest; update them with `docker buildx imagetools inspect <image>:<tag>`.

## Project layout

| Path | Content |
|---|---|
| `catalog/` | Tool catalog data embedded in the binary with `go:embed`: `catalog.toml` (catalog release), `tools/<id>.toml`, `repos/<id>.toml`, `envs/<id>.toml` and `mise-names.txt` (see [Catalog files](#catalog-files)) |
| `cmd/valise/` | Entry point of the `valise` binary |
| `internal/` | Application code, not importable by other modules |
| `internal/catalog/` | Domain model of the tool catalog and environment packages, and their validation (`Build`), search (`Search`, `Query`, `Categories`) and offline version resolution (`Resolve` turns a `Request` and a `Target` into a `Step`; `CheckRequest` checks the request alone; failures are `*ResolveError` wrapping sentinels such as `ErrUnknownTool`, `ErrUnavailable`, `ErrNoDistroPackage`, `ErrRepoRelease` or `ErrRepoArch`). A `Target` carries the Debian architecture of the machine (`TargetOf` takes `platform.Platform.DebArch`), which a repository must publish. A `Step` may carry `Warnings`, for example when `latest` falls back to the distribution package (`apt.distro`) because the repository has no packages for the release or architecture. No TOML or filesystem dependencies. Errors read `file: key: message` |
| `internal/catalog/` (packages) | `Catalog.PackageIndex(manager, os)` is the reverse of `Resolve` for `valise pack`: `PackageIndex.Lookup(name, cask)` returns the tool of an installed package (`PackageMatch`), from its apt package, `apt.distro` and versioned package, its dnf or pacman package and versioned package, or its brew formula (or cask) and versioned formula, honouring `Tool.Supports`. Versioned names with `{major}` match any major and return it (`postgresql-16` → postgresql, 16). A fixed name wins over a versioned one; among equals the smallest tool id wins |
| `internal/catalog/catalogfile/` | Reads the catalog files (tools, repos and envs) from an `fs.FS` with go-toml v2 (`Load`, unknown keys are errors); tests run against `fstest.MapFS` and the embedded catalog |
| `internal/catalogcheck/` | Checks the `[tools]` of a manifest against the catalog (`Checker`) and returns `manifest.Issues`: errors that do not depend on the machine, warnings for the current platform. Exports `Request`, `RunsOn` and `IssuePath` so that other packages translate manifest entries the same way. Used by `valise check` through a `tomlfile` check (which also shows `Step.Warnings`) and by `internal/plan` |
| `internal/cli/` | Cobra commands; adapter between the terminal and the domain. The catalog and the platform detector reach the commands as injected `dependencies`, so tests replace them. `valise plan` checks packages through a `packages` dependency (a `plan.Querier` for the detected package manager; `--no-verify` skips the check). `valise check` compares the machine through a `machine` dependency (a `machinecheck.Machine` for the detected package manager, `pkgquery.MachineFor`), only when the file is valid and the platform is supported. `valise pack` (`pack.go`) reads the machine through a `packer` dependency (a `packing.Machine`, `pkgquery.PackerFor`) and a `now` clock for the header of the file; it checks the generated file with `tomlfile.Decode` and `catalogcheck` before writing it atomically (temporary file in the same directory, mode 0644, then `os.Link` without `--force`, which refuses an existing destination, falling back to a re-check and `os.Rename` on file systems without hard links, or `os.Rename` with `--force`), with SIGINT and SIGTERM caught through the `signals` dependency while it writes so that the temporary file is removed, and with real file-system calls, which its tests run in `t.TempDir()`; it shares stdin, `interactive` and `flushInput` with `unpack` for its plain-text confirmation. On a terminal it reviews through the `reviewer` dependency instead, a `packReviewer` (`SelectTools`, `Confirm`; nil without a terminal, with `TERM=dumb`, and in tests unless a fake is set). Its implementation is split in two: `checklist.go` is pure (the `checklist` state machine: items, checked, cursor, scroll offset, `update(key, window)` and `view(title, width, window, styled)`; the `keyDecoder`, a byte-at-a-time state machine that turns raw-mode bytes into key events: arrows, escape sequences split across reads, CSI sequences skipped whole, abandoned at any byte outside 0x20-0x3f before their final byte and dropped past 32 bytes, a lone Esc after 50 ms; and `confirmAnswer`, for which a read of several bytes, such as pasted text, is never an answer), and `tui.go` is the thin terminal shell, `terminalReviewer`: raw mode with `golang.org/x/term` (`MakeRaw`/`Restore`, always restored by a `defer`, also on a signal or a panic), the terminal input flushed before each question, keys read by one goroutine for the life of the process, each read stamped with its time so that what was read before a question is dropped (the end of input cancels, any other read error fails with exit 1). Invariant: once the reviewer has read stdin, nothing else in the process may read stdin; any later prompt must go through the reviewer. With no tool captured, pack keeps the plain-text `confirmLine` question; plain ANSI drawing (`\r\n` line ends, redraw in place, cursor hidden while it runs) and SIGINT/SIGTERM through `signals` while a question runs (a signal ends it with exit 130/143, also one caught as the question completes). Labels reach it already escaped with `termsafe`; unchecked tools are left out with `packing.Result.Without`. `checklist_test.go` covers the state machine and the decoder; `tui_test.go` drives the real reviewer through a pipe, without a terminal, and sends it real signals. `valise unpack` (`unpack.go`) applies the same plan: it also receives stdin, whether stdin is a terminal (`platform.IsTerminal`), a best-effort flush of the terminal input before each question (`platform.FlushInput`), the effective user id, a `commandRunner` (`LookPath` for programs run as the user, `LookRootProgram` for `sudo` and the programs it runs, and a passthrough `Run` that takes a `context.Context` and sends SIGTERM to the program when it is done, with no error when the program still exits 0, implemented by `platform.OSSystem`), the environment (`SHELL` for hooks), a `keyFetcher` for repository keys (`fetch.Client`), a `fileReader` (`Lstat`, `ReadFile`, implemented by `platform.OSSystem`) to read back the files written as root and `signals`, which delivers SIGINT and SIGTERM to a channel (`signal.Notify`) instead of ending the process, so tests never touch the terminal, the network, the signals or `/etc`, and never run programs. While a program runs, `unpack` passes SIGTERM on to it by cancelling the context of `Run`; SIGINT reaches it from the terminal. Repository files are kept in memory and written as root with `sudo install ... /dev/stdin <dest>`, as plan steps whose `Run` stdin is the content (every other step gets the stdin of valise); after the last one each file is read back and must be a regular file with that content, or `unpack` removes the `valise-*` files with `sudo rm -f --` before `sudo -k` and stops before `apt-get update`; a failure or interruption while writing them or at `apt-get update` keeps the `sudo rm` hint, and a failed `sudo -k` adds its hint to the others; after `apt-get update` the packages are checked again (`plan.VerifyAdded`). Exit codes: 0 ok, 1 runtime or usage error (for `check`, also installed packages or a service that cannot be read), 2 invalid `valise.toml`, 3 the plan of `valise plan` or `valise unpack` has errors in an otherwise valid file (for `unpack`, also after adding repositories), 4 `valise check` found this machine different from the valid file (a tool missing or with another version, a service not enabled or not running), 130 interrupted by SIGINT, 143 by SIGTERM. `planuser.go` prints the `[shell]`, `[folders]`, `[env_vars]` and `[git]` of a plan (never the value of a `${secret:...}`), `unpackuser.go` applies the folders, variables and git values after the steps (the `usermod` step of `[shell]` runs with the other root steps, after `/etc/shells` is read again: `recheckShell`) through `internal/userconf` with `platform.UserFiles` (`unpack --allow-risky-env` writes the risky variables when stdin is not a terminal), and `secret.go` reads a secret typed for `env_vars` from the terminal without echo |
| `internal/packing/` | Application logic of `valise pack`. `Build` is pure: from the catalog, a `catalog.Target` and an `Input` (the `Package`s installed explicitly, whether services were read, the enabled services, the excluded ids) it returns a `Result`: the `Tool`s to write (version, the package it comes from, other packages of the tool, its service and whether it is enabled), the excluded ids and the `Uncaptured` packages (not in the catalog, or no version installs them again, also when another package of the same tool is captured); a `Tool.VersionNote` says why the major was not written for a tool with majors. The version is the first of the major (tools with majors; from the package name or the installed version without epoch and revision), `latest`, `system` that `catalog.Resolve` turns into the very package installed, so `check` finds it. `Capture` reads the machine through the `Machine` port (defined here, implemented by `pkgquery.PackerFor`) and calls `Build`; `Result.Without` leaves out more tools afterwards as `Input.Exclude` would (the checklist of `pack`), without reading the machine again; `Result.Manifest` returns the `manifest.Manifest` to write. `ReadIdentity` reads the shell (`$SHELL`), the global git configuration (`internal/gitconfig`) and the origin of a dotfiles repository through an `fs.FS` rooted at `/` (`os.DirFS("/")` in production, `fstest.MapFS` in tests, the `userFiles` dependency of `internal/cli`), runs no program and never fails: what cannot be read becomes a `Note`. `Input.Identity`, `Input.Notes` and `Input.Header` go through the policy of `policy.go` in `Build`: the credentials of a dotfiles URL are removed, and any identity value, tool version or header line that `internal/secrets` flags, or that `manifest.Validate` rejects, is left out as a `LeftOut` (field and reason, never the value). `Result.Omit` leaves out identity `Field`s afterwards (`--no-shell`, `--no-git`, `--redact`, unchecked rows). `envread.go` holds `KnownEnvVars`, the variables of the process environment that `[env_vars]` reads (`LocatorEnvVars`, in `detect.go`, are read only to locate tools installed without mise, and the detection never writes them; `TestDocsListLocatorEnvVars` ties them to `docs/mise.md`), and next to it `IsSecretName` with the name words that force a `${secret:NAME}` marker (the one place to change either list; `TestDocsListKnownEnvVars` fails when the list of `docs/pack.md` drifts from `KnownEnvVars`; the environment comes in as a map, `packing` never calls `os.Getenv`), and `ReadEnvVars`, which also reads the `# >>> valise >>>` block of the rc file with a strict parser built on `shellquote.Unquote`/`UnquoteFish`. `envvars.go` is the policy of `[env_vars]` and `[folders]`: the home directory becomes `{{ user.home }}`, a value `internal/secrets` flags is written as `${secret:NAME}` (`EnvVar.Secret` holds the kind, a `Note` says so), invalid values are a `LeftOut`, and `Input.RedactUser` leaves out values holding the user name; `ReadFolders` detects `CommonFolders` and `ParseFolder` checks `--folder NAME=PATH`. `Result.WithoutEnvVars` and `Result.WithoutFolders` leave out unchecked rows |
| `internal/toolscan/` | Pure detectors of the tools installed without mise, for `valise pack` and `valise check`: nvm, fnm, volta, pyenv, rbenv, goenv, asdf (`~/.tool-versions`), SDKMAN, rustup, go and node installed by hand in `/usr/local`, loose programs of the curated list (`catalog.MiseCommands`) in `~/.local/bin`, `~/.cargo/bin` and `~/go/bin`, and the uv tools and the npm and pipx globals (report only). `Options.Names` (`catalog.MiseNames`) and `Runtimes` are the asdf entries proposed checked; any other is `Unchecked`. `Scan` reads only through the read-only `FS` port (bounded `ReadFile`, `ReadDir` with a limit, `Lstat`, `Readlink`; never follows a link it reads), takes the environment as `Env` (home and a `Getenv`), runs nothing and returns `Detection`s whose names and versions pass `manifest.CheckMiseTool`/`CheckMiseVersion`, or carry a `Problem`. Each `Detection` carries `Dirs`, the directories (or programs) its programs live under, which `check` compares with the program found in `PATH` before it says `found via <manager>`. `Merge` keeps one per tool by `Source.Class` (mise config, version managers, installs by hand, loose programs) and turns the others into notes. `internal/packing/detect.go` is the adapter: `ToolFiles` implements `FS` over an `fs.FS` rooted at `/` (needs `fs.ReadLinkFS`, as `platform.RootFS`), `DetectTools` passes only `LocatorEnvVars` to it, and `Build` merges the detections into `[mise]`, matching a catalog tool and a mise name of another spelling through the curated list (`gh` and `github-cli`). Fuzz targets in `fuzz_test.go` |
| `internal/evr/` | Parses rpm and pacman versions (`[epoch:]version-release`): `Parse`, `Valid`, and `Upstream`, the version without epoch and release that a numeric prefix is matched against. It does not order versions: dnf and pacman choose what they install. No dependencies |
| `internal/debversion/` | Parses and compares Debian versions (`[epoch:]upstream[-revision]`) in dpkg order: `Parse`, `Valid`, `Version.Compare`. Parsing is strict, so a valid version is safe to pass as a program argument. No dependencies |
| `internal/fetch/` | Downloads small files over HTTPS for `unpack` (`Client.Get`): https URLs only, redirects included, 30-second timeout, 1 MiB limit, `User-Agent: valise/<version>`, proxies from the environment. Tests use an `httptest` TLS server |
| `internal/machinecheck/` | Compares this machine with a manifest for `valise check`, and tells `valise plan` and `valise unpack` what to leave out: `Expect` turns the manifest, the catalog (`command` of each tool) and the `plan.Plan` that `plan.Build` makes for this machine into what is expected (each tool's package as plan resolves it, the version prefix asked for, its command; tools skipped by platform or not available; services; sections not compared). `Inspect` reads the machine through the `Machine` port (defined here, implemented by `internal/pkgquery`): installed versions in one query, the commands of the tools whose package is missing, the state of each service. `Compare` is pure and returns a `Report`: tools `OK`, `Missing`, `DifferentVersion` (prefix matched with `plan.VersionMatches`, ignoring the Debian epoch and the brew revision), `NotManaged`, `ManagedByMise`, `FoundElsewhere` (the program is in `PATH` and `State.FoundVia`, filled by `internal/cli` from `toolscan`, found the tool under a version manager or installed by hand), `Skipped`, `NotAvailable` or `Unknown`, and services enabled and running or not; `[mise]` tools `MiseOK`, `MiseMissing` (with `Via` when found installed without mise), `MiseNotInConfig` or `MiseUnknown`. `FindPresent` (`present.go`) uses the same comparison to return the `plan.Present` of a machine (packages, services and mise tools that are `OK`), with a warning for what cannot be read; the `ChosenReader` port tells the packages installed only as dependencies, which stay in the plan |
| `internal/manifest/` | Domain model of `valise.toml` (schema v1) and its validation. No TOML or filesystem dependencies |
| `internal/manifest/tomlfile/` | Reads `valise.toml` with go-toml v2 and reports `file:line:column` diagnostics. Accepts extra `Check` hooks in `Load`/`Decode` whose issues are positioned like the rest. Golden tests in `testdata/` (`go test ./internal/manifest/tomlfile -update` regenerates them). `Encode` writes the `[valise]` and `[tools]` of a manifest (the only sections `pack` writes; others are an error) with header comment lines, tools sorted by id, an inline table for a service, and no control characters |
| `internal/pkgquery/` | Adapter that implements `plan.Querier` by asking the package manager which versions it offers: `apt-cache madison` for apt (`APT`), `dnf -C repoquery --latest-limit=1` for dnf (`DNF`, cache only, keeping the RPM architecture of the machine and `noarch`), `pacman -Si` for pacman (`Pacman`, local sync databases; first repository first) and `brew info --json=v2` for Homebrew (`Brew`, with auto-update and analytics off). `For(sys, platform)` picks the adapter; `sys` is a `QuerySystem` (a `SystemRunner` plus a `DirReader`). `APT.IndexEmpty` implements `plan.IndexChecker`: true when `/var/lib/apt/lists` has no `*_Packages*` file. It also implements `machinecheck.Machine` (`MachineFor(runner, pm)`): installed packages with `dpkg-query -W` (`DPKG`; names it does not know are not installed, held packages are), `rpm -q` (`RPM`; `package X is not installed` lines), `pacman -Q` (`Pacman.Installed`) or `brew list --versions` (`Brew.Installed`, `brewlist.go`; a name is not installed only when brew says so, any other failure fails the query), services with `systemctl is-enabled`/`is-active` (`Systemd`, reading the answer whatever the exit status) or `brew services info --json` (`BrewServices`), and commands with `LookPath` (plain names only). For `valise pack` it implements `packing.Machine` (`PackerFor(runner, platform)`, `explicit.go`): the packages installed explicitly with `apt-mark showmanual` and `dpkg-query -W` (`APTMark`), `dnf -C repoquery --userinstalled` (`DNFUserInstalled`), `pacman -Qe` (`Pacman.Explicit`) or `brew leaves --installed-on-request` with `brew list --versions --formula` and `--cask` (`Brew.Explicit`), every line checked (a plain name that is not an option or a glob; with apt, dnf and pacman a valid Debian or RPM/pacman version; brew versions, free-form for casks, are taken as listed, one field without white space) or the read fails, and services with `Systemd` or `BrewServices`. `ChosenFor` (`chosen.go`) returns the `machinecheck.ChosenReader` of apt (`apt-mark showmanual`) and brew (`installed_on_request` in `brew info --json=v2 --formula --installed`; `brew leaves` leaves out the formulae others depend on), and none for dnf and pacman, whose install command does not change the reason a package was installed for. `apt-mark`, `dpkg-query`, `dnf`, `rpm`, `pacman` and `systemctl` are resolved with `LookRootProgram` (a `SystemRunner`), only from the system directories, never from `PATH`; unit names with glob characters are rejected. Programs run through `platform.OSSystem` by absolute path, without a shell and with a timeout; package and service names that look like options are rejected |
| `internal/plan/` | Plan for `valise plan` and `valise unpack`: `Build` turns a manifest, the catalog, a `Target` and `Facts` (systemd, WSL) into a `Plan` (repositories, `apt-get update`, one install command per manager (`apt-get install`, `dnf install ... --`, `pacman -S --needed --noconfirm --`), services or a warning when systemd is not running, tools skipped by platform, hooks, sections not planned) plus `manifest.Issues`; it runs nothing. `Verify` then checks the packages of a `Plan` against the package manager through the `Querier` port (defined here, implemented by `internal/pkgquery`): each `Package` gets a `Check` (`Verified` with the version to install, or `AfterRepo` when it comes from a repository not added yet), a minor version such as `16.4` is resolved to the newest matching version, and `Plan.Checked` is set. When apt does not offer a package and the `IndexChecker` port (optional, implemented by `APT`) says the lists are empty, `Verify` reports one error asking to run `sudo apt-get update`. With dnf and pacman nothing is pinned: a `Package.VersionPrefix` is checked against the version offered (`internal/evr`). `Plan.WithoutPresent` (`present.go`), called before `Verify`, leaves out what a `Present` says the machine has already (`Plan.Installed`, `Plan.Running`, and `Mise.Installed` once `Configure` plans `[mise]`), with the repositories only it needs. A `Package.Dependency` (`Present.Dependencies`) stays, without its repository, to be marked as chosen; `Verify` moves it to `Plan.Installed` with a warning when it cannot be installed again, or when it was asked with a version (`Package.Requested`) that the version offered does not satisfy (`VersionMatches`); `LeaveUnchecked` does it for every one asked with a version when the packages are not checked (the query failed, or `--no-verify`). `Plan.WithoutConfiguredRepos` leaves out the repositories whose packages apt already offers from their URIs (`Plan.Configured`), so they are not written twice. `Plan.RepoFiles` returns the keyring and deb822 source of each repository to add (`/etc/apt/keyrings/valise-<id>.gpg`, `/etc/apt/sources.list.d/valise-<id>.sources`, the source for the architecture of the target, rejecting values with white space or control characters); it rejects two repositories with the same files. `KeyringDirCommand` and `InstallFileCommand` are the commands that write them as root (`install` reading `/dev/stdin`, `StdinPath`), and `RemoveFilesCommand` the `sudo rm -f --` that `unpack` runs when a file read back differs, or suggests to remove them. `VerifyAdded` checks again, after `apt-get update`, the packages `Verify` left unchecked. `Configure` (`userconf.go`, `shell.go`) adds the user configuration: `Plan.Shell` (a `LoginShell` read from `/etc/passwd` and `/etc/shells` through the `userconf.Machine` port, whose `usermod` command, `ShellCommand`, is the last step; `Recheck` checks `/etc/shells` again before it runs), `Plan.Folders`, `Plan.Env` (planned for the rc file of the new shell when the login shell changes) and `Plan.Git`. `Plan.Steps` lists the commands in the order `unpack` runs them |
| `internal/platform/` | Detects OS, architecture, Linux distribution, WSL (the kernel names Microsoft and no container marker: `/.dockerenv`, `/run/.containerenv`, env `container`, `/run/systemd/container`; the value `wsl` of the last two is ignored), init system (`Systemd`, from `/run/systemd/system`), package manager (apt on Debian-based distributions, dnf on Fedora by exact `ID`, pacman on Arch by `ID` or `ID_LIKE`; `ManagerName.ManagesSystemdUnits` for apt, dnf and pacman; `RPMArch` maps `runtime.GOARCH` to the RPM name) and, with apt, the Debian architecture (`DebArch`, from `dpkg --print-architecture`; when dpkg cannot run, `DebianArch` maps `runtime.GOARCH`, such as `arm` to `armhf`, and `DebArchFallback` says why); system access behind an interface for tests (`System` includes `Getenv`; `OSSystem` also offers `ReadDir`). `OSSystem.OutputWith` runs a program by absolute path with extra environment variables and a timeout (`CommandOptions`; `ErrTimeout` when it runs out of time); `OSSystem.Run` runs a program by absolute path, without a shell or timeout, connected to the given stdin, stdout and stderr, and sends it SIGTERM, without killing it, when its context is done; a program that still exits 0 is no error (used by `valise unpack`). `OSSystem.LookRootProgram` resolves a program to run as root only in `/usr/sbin`, `/usr/bin`, `/sbin` and `/bin` resolving symbolic links one at a time (`Readlink`, at most 40), and refuses it unless the program, every link on the way and every directory from `/` down to the program and to each link are owned by root and not writable by group or others (`rootprogram.go`, owner from `syscall.Stat_t` in `owner_unix.go`); a program in none of those directories gives a `*RootProgramNotFoundError`, which `unpack` treats as "no sudo to drop credentials with" before running hooks. `ExitSignal` tells the signal that ended a program run by `OSSystem.Run` (`exitsignal_unix.go`). Terminal helpers `IsTerminal` and `FlushInput` use `ioctl` through the standard `syscall` package, in build-tagged files (`tty_linux*.go`, `tty_darwin.go`, `tty_other.go` reporting no terminal elsewhere). `UserFiles` (`userfiles.go`, with `userfiles_unix.go` and `userfiles_other.go` for the file read that must not follow links) implements `userconf.Machine` and `userconf.Writer`: it reads and writes the user's files as the user, with atomic replacement |
| `internal/rcblock/` | The valise block of a shell rc file, pure (strings and bytes, no file system), shared by `valise pack` and `valise unpack`: `Locate` picks the rc file and `Syntax` of the login shell from an `Env`, `Parse` reads a block back strictly, `Line` and `Render` write `export NAME='value'` (sh, bash, zsh) or `set -gx NAME 'value'` (fish) with values quoted by `internal/shellquote`, and `Splice` replaces the block of a file leaving every byte outside it as it was |
| `internal/userconf/` | Application logic of what `valise unpack` does to the user's own account without sudo. `PlanFolders` and `PlanEnv` turn `[folders]` and `[env_vars]` into plans (data that `plan` shows) plus `manifest.Issues`; `PlanGit` plans `[git]` (the git configuration file `git config --global` would write, edited with `gitconfig.Set`) and `ApplyGit` applies it. `ApplyFolders`, `ApplyEnv` and `ApplyGit` check the machine again and then apply them; `readUserFile` holds the file policy shared by the rc file and the git file. It defines the `Machine` (read) and `Writer` (change) ports and `Resolve`, which follows symbolic links one at a time; the rc file must belong to the user and must not be a link leading outside the home directory. `RiskyReason` names the risky variables (such as `PATH`) that `unpack` confirms in a terminal and, without one, writes only with `--allow-risky-env`. Tests use fakes (`fake_test.go`) |
| `internal/repokey/` | Selects the signing key of a repository by its pinned fingerprint (`Select`): reads armored or binary OpenPGP data with `github.com/ProtonMail/go-crypto`, keeps only the key whose primary fingerprint matches exactly, refuses the fingerprint in more than one key, revoked keys, expired keys (`SelectAt` takes the time), private keys and data without the key, and returns it alone as a binary keyring. No I/O |
| `internal/shellquote/` | Quotes a string as one shell word: `Quote` for sh, bash and zsh, `QuoteFish` for fish; `ErrNUL` for strings with a NUL. Any code that writes `env_vars` values into a shell rc file must use it. `Unquote` and `UnquoteFish` are their exact inverses: they accept only the words `Quote`/`QuoteFish` write (`ErrNotQuoted` for anything else, so `Quote(Unquote(w)) == w`), which keeps the reader of the valise block from interpreting shell syntax; round-trip and fuzz tests (`FuzzUnquote`) guard that |
| `internal/starter/` | Pure logic of `valise init`: `Choices` lists the tools the environment packages offer (base tools first, repeated ones merged), `AllChoices` those of the whole catalog, and `Manifest` builds the file with the default version of each tool |
| `internal/suggest/` | `Closest`: "did you mean" suggestions by edit distance, shared by the catalog and the manifest reader |
| `internal/gitconfig/` | Strict parser of git configuration files, pure over bytes: sections, quoted and old-style subsections, case-insensitive section and key names, quoted values, the escapes `\"` `\\` `\n` `\t` `\b`, `#`/`;` comments and continued lines; anything else is a `SyntaxError` with its line. `Config.Get` returns the last value as git does; `[include]`/`[includeIf]` are only reported (`Config.Includes`), never followed. Entries and sections carry their byte offsets. `Set` (`edit.go`) sets values without subsection by changing only their lines (or adding them), refuses a value set more than once (`ErrMultiple`) and parses the result again; `Quote` writes a value as git reads it back. Files over `MaxSize` (1 MiB) are refused. It never runs `git` |
| `internal/loginshell/` | Pure helpers for the login shell, over the content of `/etc/shells` and `/etc/passwd`: `ParseShells`, `Passwd` (account by name, with its uid), `Pick` (the path of a shell to set) and `ValidUser` (a user name `usermod` cannot read as an option). It runs nothing; `internal/plan` (`shell.go`) plans the `usermod` step with it |
| `internal/locale/` | Pure helpers for the locales of `[env_vars]`: `Parse` (strict locale names), `IsVariable` and `IsBuiltin`, `ParseList` (the output of `locale -a`, compared with the codeset normalized as glibc does), `CharmapMatches` (whether the output of `locale charmap` shows that a locale is available), `Supported` (the entry of `/usr/share/i18n/SUPPORTED` that fits a locale best, also one without the codeset in its name), `GenStatus` and `Candidate` (the line of `/etc/locale.gen` for a locale) and `Enable`, which enables a locale in the content of `/etc/locale.gen` keeping every other byte, and `Removed`, the locales of `locale -a` that `locale-gen` would remove (`ParseAliases` reads `locale.alias`, so that other names of a locale do not count). It runs nothing: `internal/plan` (`locales.go`, and `localekeep.go` for what `locale-gen` removes) plans the steps and `internal/cli` runs them (see [ADR 0010](docs/adr/0010-unpack-locales.md)) |
| `internal/secrets/` | Pure secrets detector: `Scan` returns the `Kind`s found in a string (private key blocks, AWS, GitHub, GitLab, Slack, Google, Stripe, JWT, a password in a URL, and a random token: a run of base64 characters of at least 20 that mixes cases and digits, switches class often and has high entropy), never the text itself; `StripUserinfo` removes `user:password@` from a URL. Tests build fake secrets by concatenation (see below) |
| `internal/termsafe/` | Makes text safe to print: `String` returns printable file names unchanged and Go-quotes the others; `Escape` escapes control characters in any text |
| `internal/tools/notices/` | Development tool, not linked into `valise`: generates `THIRD_PARTY_NOTICES` (`make notices`). It lists the modules with `go list -deps` for each release target and fails if a module has no license file |
| `internal/version/` | Build version injected with `-ldflags` |
| `test/e2e/` | Container tests: `run.sh` and the manifests it uses, and the macOS test `macos.sh` (see [Container tests](#container-tests)) |

Direct dependencies are kept to a minimum: cobra (commands), go-toml (TOML), `github.com/ProtonMail/go-crypto` (OpenPGP parsing in `internal/repokey`, chosen over running `gpg` and over an own parser; see [ADR 0002](docs/adr/0002-third-party-repositories.md)) and `golang.org/x/term` (raw mode and terminal size for the checklist of `pack`). The checklist is written in valise on purpose, not with a third-party TUI library: no dependency may run programs from `PATH` or do work when valise starts ; ADR 0004 records the libraries considered and why they were left out. Outside valise's own `internal/platform` and `internal/pkgquery`, no linked package imports `os/exec` (`go list -deps -f '{{.ImportPath}} {{.Imports}}' ./cmd/valise | grep os/exec`). Adding a dependency needs an issue first. When a module linked into `valise` is added or removed, or a dependency update changes a module's license text, run `make notices` and commit `THIRD_PARTY_NOTICES` with the change: the release archives ship that file. It holds no versions, so other dependency or Go updates leave it unchanged; CI (`make notices-check`) tells you when it is out of date. The release targets the generator lists are hard-coded in `internal/tools/notices` and must match the `goos`/`goarch` of `.goreleaser.yaml`; a unit test fails when they differ.

Keep the domain (`internal/manifest`) free of infrastructure: parsers, the filesystem and package managers live in their own packages that depend on it, never the other way around. `internal/catalog` and `internal/manifest` never import each other; the application packages `internal/catalogcheck`, `internal/plan` and `internal/machinecheck` are the only ones that connect them. `internal/plan` defines the `Querier` port and does not run package managers; `internal/pkgquery` is the adapter that implements it and depends on `internal/plan` and `internal/platform`, never the other way around. Likewise `internal/machinecheck` defines the `Machine` port that `internal/pkgquery` implements, and runs nothing itself, and `internal/packing` defines its own `Machine` port (packages installed explicitly, service states), also implemented by `internal/pkgquery`. `internal/userconf` defines the `Machine` and `Writer` ports that `internal/platform` (`UserFiles`) implements, and `internal/rcblock` is pure and imported by both `internal/userconf` and `internal/packing`.

## Proposing a change

1. For anything beyond a small fix, open an issue first to agree on the approach.
2. Create a branch named `<type>/<slug>` or `<type>/<issue>--<slug>`, e.g. `feat/42--init-wizard`.
   Types: `feat fix docs refactor test chore ci build perf`.
3. Write commits as `<type>(<scope>): <description>`, imperative mood, first line ≤ 72 characters.
4. Add or update tests next to the code you change.
5. Run `make vet test lint vuln secrets build` before opening the pull request.
6. Open the pull request against `main` and fill in the template.

### Developer Certificate of Origin (DCO)

Every commit must be signed off, certifying that you have the right to submit it under the project's license ([developercertificate.org](https://developercertificate.org/)):

```bash
git commit -s -m "feat(catalog): add elixir package"
```

This adds a `Signed-off-by: Your Name <you@example.com>` line. To fix the last commit, use `git commit --amend -s --no-edit`. The `DCO` workflow checks every commit of a pull request: the sign-off must have the email of the author or the committer.

## Releasing

Versions follow [Semantic Versioning](https://semver.org/). The release archives are built by [`.github/workflows/release.yml`](.github/workflows/release.yml) with [GoReleaser](https://goreleaser.com/) (configuration in [`.goreleaser.yaml`](.goreleaser.yaml), version pinned in `mise.toml` and `mise.lock`): `valise_<version>_<os>_<arch>.tar.gz` for `linux` and `darwin` on `amd64` and `arm64` (static binary with `CGO_ENABLED=0`, `-trimpath`, version and commit as in `make build`, plus `LICENSE`, `README.md` and `CHANGELOG.md`) and `checksums.txt` (SHA-256). Builds are reproducible: file times come from the commit and every file in the archives is owned by `root:root` with mode `0755` (binary) or `0644`, so the same commit and Go version give the same archives on any machine.

1. Open a release pull request (`chore/release-vX.Y.Z`) that moves the `[Unreleased]` entries of `CHANGELOG.md` to a `## [X.Y.Z] - YYYY-MM-DD` section and updates the comparison links at the bottom. Run `make release-check` and `make release-snapshot` to try the build locally.
2. Merge it into `main`.
3. A maintainer creates an annotated tag on the merge commit in `main` and pushes it:

   ```bash
   git switch main && git pull --ff-only
   git tag -a vX.Y.Z -m "vX.Y.Z"
   git push origin vX.Y.Z
   ```

4. The tag push starts the Release workflow:
   - job `verify` (read-only token) refuses a tag that is not `vX.Y.Z` or `vX.Y.Z-beta.N`, or not on `main`, and runs `make vet test-race vuln` at the tag. govulncheck also checks the Go toolchain, so rebuilding an older tag fails when a vulnerability published since then affects it: release a fixed version instead;
   - job `release`, the only one with `contents: write` (the `GITHUB_TOKEN`, no other secrets), builds exactly the commit that `verify` checked (it stops if the tag was moved in between) and creates the GitHub release with the `## [X.Y.Z]` section of `CHANGELOG.md` as its notes. A tag without that section fails;
   - job `attest` signs the attestation of the published files (see below).

**Betas.** A beta follows the same steps with the version `X.Y.Z-beta.N` (`N` from 1): branch `chore/release-vX.Y.Z-beta.N`, section `## [X.Y.Z-beta.N] - YYYY-MM-DD` and tag `vX.Y.Z-beta.N`. GitHub shows it as a pre-release and it never becomes the latest release. No other suffix is accepted.

To build the archives of an existing tag again, or of a tag released before the workflow existed (`v0.1.0`), run the workflow by hand from `main` (**Actions → Release → Run workflow**, or `gh workflow run release.yml --ref main -f tag=vX.Y.Z`). The configuration and tools of `main` build the code of the tag. The archives are added to the existing release, whose notes are kept. If the release already has an asset with the same name, the upload fails: to replace the published assets, check **replace_assets** (`-f replace_assets=true`). Rebuilding `v0.1.0` for the first time does not need it, since that release has no assets. The release becomes the latest one only when its tag is the highest version. A tag without `THIRD_PARTY_NOTICES` (`v0.2.0` and older) gets one generated by the `release` job with the generator of `main` (`go run ./internal/tools/notices -dir <tag worktree>`), from the modules of that tag; a tag that has the file ships it as is. A tag pushed on a commit older than this change runs that commit's workflow and configuration, which do not know the file: its archives are published without `THIRD_PARTY_NOTICES`, so add them afterwards by running the workflow by hand from `main` with **replace_assets**.

mise in the `release` job receives no GitHub token (`github_token: ""`): every tool comes from the URLs pinned in `mise.lock`, so the write token is only given to GoReleaser.

**Attestations.** On a tag push, the `attest` job signs a [build provenance attestation](https://docs.github.com/en/actions/concepts/security/artifact-attestations) for the archives and `checksums.txt` with `actions/attest`, from the digests the `release` job hands over. It uses no stored key: `id-token: write` gets a short-lived certificate for that run, and `attestations: write` stores the result in the repository. Only this job has those permissions, so no build step can get the certificate; it signs the digests it receives, so the attestation is as good as the `release` job. The README explains how users verify it. If the job fails, the release is already public: use **Re-run failed jobs**, which does not publish again. If the `release` job fails after uploading some files, delete those files from the release and then use **Re-run failed jobs**, or release a new version.

A run by hand attests nothing, since the attestation would name `main` and not the tag. Do not use **replace_assets** on a version that has an attestation: if `main` has another version of Go or GoReleaser, or another GoReleaser configuration, the new archives differ and their verification fails. Releases up to `v0.7.0-beta.1` have no attestation.

## Security-sensitive areas

valise touches firewall rules, network settings and secret detection. Changes in these areas need tests and a clear explanation of the risk in the pull request. Never include real secrets, private IPs or real hostnames in code, tests or fixtures: use obviously fake values.

Fake secrets in tests (for `internal/secrets` and anything that checks that `pack` leaves a secret out) are built by concatenation, such as `"ghp_" + strings.Repeat("a1B2", 9)` or `"-----BEGIN RSA " + "PRIVATE KEY-----"`, never written whole in a literal, so that `make secrets` (gitleaks, which scans the test files too) and the secret hooks do not flag the repository. The e2e script does the same in shell. Every new string `pack` writes must go through the policy of `internal/packing/policy.go`.

Limits of the detector (`internal/secrets`): it finds the known token shapes listed above, passwords in URLs (also with an unescaped `/`), runs of 32 or more hexadecimal digits in one case, and random-looking runs of base64 characters (20 or more mixing both cases and digits, or 32 or more of lower case letters and digits). It does not find short secrets (passwords, PINs, tokens under 20 characters), secrets made of words, base64 runs that happen to switch case and digits rarely (about 5% of random 20-character mixed-case tokens and about 13% of random 40-character lower case tokens are missed), nor secrets in an encoding it does not split on. It also flags any long hexadecimal string, such as a commit hash. `pack` therefore also refuses URL queries and fragments in a dotfiles source and removes any user information from it, and the README asks to review the file before sharing it.

## Adding a tool to the catalog

Each tool is one file, `catalog/tools/<id>.toml`, where `<id>` matches `[tool].id`:

```toml
[tool]
id = "postgresql"
name = "PostgreSQL"                    # ≤ 80 characters
description = "Relational database"    # ≤ 80 characters
homepage = "https://www.postgresql.org/"
category = "database"   # runtime | database | editor | container | vcs | shell | utility | build | web-server
# command = "rg"        # optional: the program the tool puts in PATH, a plain name (no path, never starting with "-");
                        # valise check looks for it to report a tool installed without the package manager ("not managed")

[versions]
default = "latest"      # latest | system
majors = true           # accepts "16"; needs a versioned package
lts = ""                # current LTS major, e.g. "22"; needs versioned in [apt] and [brew] when present

[service]               # only if the tool runs as a service
systemd = "postgresql"  # never starts with "-"
brew = "{formula}"      # a fixed name, or exactly {formula}: the formula installed (postgresql@18)

[apt]
package = "postgresql"
latest = "distro"       # distro (default) | repo: where "latest" comes from; "repo" needs repo
# distro = "docker.io"  # only with latest = "repo": the package in the distribution repositories
versioned = "postgresql-{major}"
repo = "pgdg"           # third-party apt repository, catalog/repos/pgdg.toml

[dnf]                   # Fedora repositories only; omit when the package is not there
package = "postgresql-server"
# versioned = "nodejs{major}-bin"   # optional: one package per major, only if real and simple
# service = "postgresql"            # optional: the systemd unit with dnf; none means no service with dnf
no_service_reason = "initialise the cluster with 'sudo postgresql-setup --initdb' first, then enable postgresql with systemctl"
                        # optional, without service and with [service]: appended to the "no service" error
# note = "..."                      # optional: plan warning when package (not versioned) is installed

[pacman]                # official Arch repositories only (no AUR); same keys as [dnf]
package = "postgresql"

[brew]
formula = "postgresql@18"
versioned = "postgresql@{major}"
# cask = true           # brew install --cask; requires platforms = ["darwin"]
# platforms = ["darwin"]
```

Names are passed to the package managers as arguments, so the format is strict. apt packages follow the Debian policy, `^[a-z0-9][a-z0-9+.-]*[a-z0-9+]$`, and **never end in `-`** (`apt-get install pkg-` removes `pkg`). Brew formulae, casks and services match `^[a-z0-9][a-z0-9+._@-]*[a-z0-9]$`. dnf packages match `^[A-Za-z0-9][A-Za-z0-9+._-]*$` and do not end in `.rpm` in any case (no globs, `@` groups, `/` paths or package files) and pacman packages `^[a-z0-9_+][a-z0-9@._+-]*$` (no `repo/` prefix, no leading `@`). `note` and `no_service_reason` in `[dnf]` and `[pacman]` are plain text of at most 200 characters without control characters: `note` is a plan warning shown when `package` (not the versioned one) is installed, for a difference users must know about (Valkey instead of Redis, an old default version); `no_service_reason` says why there is no `service` and how to set it up by hand, and needs a `[service]` section and no `service`. Templated names are checked after expanding `{major}`. `[service].systemd` is the apt unit only: dnf and pacman use the `service` of their own section, verified on that distribution, and a tool whose package needs manual setup before its unit starts (PostgreSQL on Fedora and Arch) has none. dnf and pacman never pin versions: a numeric version or `lts` is checked against the version in the repositories, so `majors` does not need a versioned package there. Third-party repositories are apt-only ([ADR 0003](docs/adr/0003-fedora-and-arch.md)). Use `latest = "repo"` when the distribution does not ship the package (`docker-ce`, `code`, `gh`). With `latest = "repo"`, `distro` is optional and follows the same name pattern: it is what `system` installs, and what `latest` falls back to (with a warning) when the repository has no packages for the release. Without it, `system` is an error (`ErrNoDistroPackage`) and so is a release the repository does not support. `latest = "repo"` is rejected when the repository selects the major version in its URIs (`{major}`), since there is no single "latest" tree.

Third-party apt repositories go in `catalog/repos/<id>.toml` (`[repo]`, `[key]` with `url` and `fingerprint`, `[source]` with `uris`, `suite`, `components`, `architectures`, `codenames`). Only `https://` URLs are accepted. `{codename}` may appear in the suite; `{distro}` (`debian`/`ubuntu`) and `{major}` may appear in the URIs. Only the key with the pinned fingerprint is trusted: when the downloaded file holds several keys, `unpack` exports only that one to the keyring and discards the rest. `architectures` lists the Debian architectures the repository publishes (`amd64`, `arm64`, `armhf`): the source `unpack` writes names only the architecture of the machine, and a machine whose architecture is not listed cannot use the repository (an error, or the `apt.distro` fallback for `latest`).

Verification is required in the pull request and as comments in the file:

- **Package names checked**: apt packages with `apt-cache policy` on a supported release (or the repository's `Packages` index for third-party packages); dnf packages with `dnf repoquery` on a current Fedora release and pacman packages with `pacman -Si` on Arch Linux (units from the file lists: `dnf repoquery -l`, `pacman -Fl`); brew formulae and casks with `https://formulae.brew.sh/api/formula/<name>.json` or `/api/cask/<name>.json`.
- **Fingerprints cross-checked and cited**: download the key from the vendor's https URL, compute the fingerprint with `gpg --show-keys --with-colons`, compare it with a value published independently (vendor docs, or Debian extrepo-data when the vendor publishes none) and cite the URL and date in a comment. Never copy a fingerprint you have not checked.
- **Codenames**: list only releases whose `dists/<suite>/Release` exists.
- `go test ./internal/catalog/...` must pass; it validates the embedded catalog.

## Catalog files

| File | Format | Checked by |
|---|---|---|
| `catalog/catalog.toml` | `version = "YEAR.MONTH.PATCH"`; bump it whenever a file under `catalog/` changes | `go test ./internal/catalog/...` |
| `catalog/tools/<id>.toml` | One tool (see [Adding a tool to the catalog](#adding-a-tool-to-the-catalog)) | `go test ./internal/catalog/...` |
| `catalog/repos/<id>.toml` | One third-party apt repository, with its pinned key fingerprint | `go test ./internal/catalog/...` |
| `catalog/envs/<id>.toml` | One environment package (see [Adding an environment package](#adding-an-environment-package)) | `go test ./internal/catalog/...` |
| `catalog/mise-names.txt` | The curated list of mise registry short names that `valise pack` looks for as loose programs in `~/.local/bin`, `~/.cargo/bin`, `~/go/bin` and `/usr/local/bin`: one tool per line, the mise registry short name and then, separated by spaces, the programs it puts in `PATH` when they differ from the name (`ripgrep rg`, `aws-cli aws`); `#` starts a comment; lines sorted by name; a program belongs to one tool only | `go test ./internal/catalog/...` (format, order, names valid for `manifest.CheckMiseTool`, programs unique) |

To add a name to `catalog/mise-names.txt`:

1. Check that it is a mise registry short name in the [mise registry](https://mise.jdx.dev/registry.html) (the `registry/` files of `jdx/mise`), and that the programs you list are the ones the tool installs. A name pack would find by mistake, such as a generic program name, does not belong in the list: rows of loose programs start unchecked, but a false positive still costs the user a decision.
2. Leave out language runtimes (`node`, `python`, `go`, `ruby`, `java`, `rust`): `pack` reads their version managers instead.
3. Keep the lines sorted, update the verification date in the header comment of the file when you check the whole list again, and bump `catalog/catalog.toml`.
4. Run `go test ./internal/catalog/...` and say in the pull request how you checked the name.

## Adding an environment package

Environment packages (`valise --env=<id>`) are plain TOML files in the catalog, so you can propose one without writing Go. Each one is a file, `catalog/envs/<id>.toml`, where `<id>` matches `[env].id`. This is the shipped `node` package:

```toml
# catalog/envs/node.toml
[env]
id = "node"
title = "Node.js"
description = "JavaScript and TypeScript on the server"

[[group]]
name = "Runtime"
pick = "one"
items = [
  { id = "node", default = true },
]

[[group]]
name = "Databases"
pick = "any"
items = [
  { id = "postgresql" },
  { id = "redis" },
]

[[group]]
name = "Web server"
pick = "any"
items = [
  { id = "nginx" },
]

[[group]]
name = "Containers"
pick = "any"
items = [
  { id = "docker" },
]
```

Rules, checked by the catalog validation:

- `id` is lowercase letters and digits separated by single hyphens, and equals the file name without `.toml`.
- `title`, `description` and each group `name` are required, at most 80 characters, with no control characters.
- At least one `[[group]]`; group names are unique within the package.
- `pick` is required: `"one"` (single choice) or `"any"` (multiple choice).
- `items` is not empty. Each item `id` must exist in `catalog/tools/`; if it does not, add `catalog/tools/<id>.toml` first. An item appears once per group, but the same tool may appear in different groups.
- `pick = "one"` needs exactly one item with `default = true`; `"any"` allows zero or more.
- `note` is optional on an item, with the same limits as `title`.
- Unknown keys are errors.

Guidelines:

- Keep it curated: a few well-known options per category, with a sensible default first.
- Explain your defaults in the pull request. You can start with the "New environment package" issue template.

Before opening the pull request:

1. Bump `version` in `catalog/catalog.toml`.
2. Run `go test ./internal/catalog/...`; it validates the embedded environment packages.
3. Check the result with `go run ./cmd/valise envs`.

## License

By contributing, you agree that your contributions are licensed under the [MIT License](LICENSE).
