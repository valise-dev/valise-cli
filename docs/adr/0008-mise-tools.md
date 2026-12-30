# 0008. `[mise]`: tools managed by mise in `pack`, `plan`, `unpack` and `check`

- Status: Proposed
- Date: 2026-12-22
- Deciders: project maintainer (+ Claude Opus 5.5 as assistant)
- Related: [ADR 0001](0001-unpack-execution-model.md) (execution model); [ADR 0002](0002-third-party-repositories.md) (third-party apt repositories); [ADR 0003](0003-fedora-and-arch.md) (Fedora and Arch); [ADR 0005](0005-unpack-user-configuration.md) (rc block, risky variables); [ADR 0007](0007-unpack-dotfiles.md) (clone with a system git); branch `feat/mise-tools`

## Context

Many developers install language runtimes and CLIs with [mise](https://mise.jdx.dev/) instead of the system package manager: a global configuration (`~/.config/mise/config.toml`) with `[tools] node = "lts"`, `opentofu = "latest"`, `pnpm = "latest"`, activated from the shell rc file with `eval "$(mise activate bash)"`. valise captured and installed only system packages, so `pack` lost those tools, `check` reported their programs as "not managed" and `unpack` could not set up a new machine the same way.

mise is itself a program that downloads and runs code (installers, plugins, backends such as npm, cargo, aqua or GitHub releases), configurable through many `MISE_*` variables, and its activation runs on every new shell. `SECURITY.md` keeps "unpack applying something different from what the plan showed" in scope.

## Options considered

How mise itself gets installed:

1. **`curl https://mise.run | sh`** into `~/.local/bin`. The installer the mise docs show first; but a download-and-execute step, a binary the user (or anything running as the user) can replace, and no package manager to update it.
2. **A mise from `PATH`**, whatever installed it. Simple, but valise would run a program it cannot vouch for, as with git for the dotfiles clone (ADR 0007).
3. **A system package from the catalog** (chosen): tool `mise`, apt from the mise repository (`https://mise.jdx.dev/deb`, suite `stable`, key `24853EC9F655CE80B48E6C3A8B81C9D17413A06D`, the same key Debian's extrepo-data pins; it expires in 2028-01), pacman from `extra`, Homebrew formula `mise`. Fedora has mise only in the COPR repository `jdxcode/mise`, and valise adds no dnf repositories (ADR 0003): no dnf entry; the plan explains how to install it by hand.

How mise is activated:

1. **Leave it to the user.** Tools installed but not on `PATH` in new shells; confusing right after `unpack`.
2. **Shims directory on `PATH`** through `[env_vars]`. Works without `eval`, but `PATH` is a risky variable and shims miss part of mise's behaviour (environment, hooks).
3. **A line in the valise block** (chosen): fixed text with the absolute path of the mise found, shell-quoted: `eval "$('/usr/bin/mise' activate bash)"` (zsh likewise), `'/usr/bin/mise' activate fish | source`. Never taken from the manifest; parsed back strictly (`misecfg.ParseActivation`), so a hand-edited line is "not understood" and dropped like any other.

Which tools:

1. **Any mise tool specification**, backends included (`npm:prettier`, `cargo:ripgrep`, `ubi:owner/repo`, `ref:`/`path:` versions). Maximal fidelity, but a shared file could make mise build from arbitrary sources or local paths.
2. **Registry short names only** (chosen): `^[a-z0-9]+([-_.][a-z0-9]+)*$`, at most 64 bytes, versions `latest`, `lts` or `[0-9A-Za-z.+_-]` without `:`. Entries with a backend are a validation warning and skipped (`pack` lists them as not captured).

How `check` compares:

1. **Run `mise ls --json`.** Exact, but `check` would run a program that may download plugins and reads every `MISE_*` variable.
2. **Read the files** (chosen): the `[tools]` of the global configuration and the directory names under `<data dir>/installs/<tool>/`, never running mise.

## Decision

- **Manifest.** New section `[mise]` with `tools`, a table of registry names to versions (validation above; empty `tools` is an error, a tool also in `[tools]` a warning). Pure helpers in `internal/misecfg`: lenient parse of a mise configuration's `[tools]` (string, array → first element, table → `version`), version matching for `check` (`latest`/`lts` any version, a number a version that starts with it at a dot boundary), the activation line (`Activation`, `ParseActivation`) and the paths mise uses (`GlobalConfigPath`, `DataDir`).
- **pack** reads the global configuration file (`$MISE_GLOBAL_CONFIG_FILE`, `$MISE_CONFIG_DIR/config.toml`, `${XDG_CONFIG_HOME:-~/.config}/mise/config.toml`) with the read-only file policy of the other sections (regular file, 1 MiB), writes `[mise]` with checklist rows and `--no-mise`, and adds `mise = "latest"` to `[tools]` when mise is not captured from the package manager. It never runs mise.
- **plan** (`plan.Configure`, new `plan.Mise`): mise is found through a `plan.MiseFinder` port, implemented in `internal/cli` with `LookRootProgram` on Linux (system directories, root-owned, never `PATH`) and next to `brew` with Homebrew; when it is not installed and `[tools]` installs it, its path is the one the package installs (`/usr/bin/mise`) and it is looked for again after the packages. Neither → plan error with the hint `add mise = "latest" to [tools]` (dnf: the COPR hint); a mise found in `PATH` (`MiseInPath`, through `LookPath`, only for the message) is named as not used. With Homebrew the mise next to `brew` must resolve (`Stat`) to a regular executable file, a dangling link is no mise, and an unknown `brew` path with `mise` in `[tools]` is a plan error (where it installs mise cannot be told). The plan shows the command `mise use --global <tool>@<version>...` exactly as it runs, the global configuration file mise writes (computed without `MISE_` variables, as `unpack` runs it), and the entries skipped. `userconf.PlanEnv` takes the mise path: the valise block may now exist with only the activation line (`rcblock.RenderWith`, after the variables so that it sees `PATH`); without a supported shell the activation is a warning, not an error, when there are no variables. A line outside the block that already runs `mise activate` is a warning (`rcblock.ActivationOutside`); valise never edits outside its block.
- **unpack** order: root steps (mise installed with the packages), `sudo -k`, dotfiles, folders, rc block (with the activation line of the mise found again after the packages; when none is found the line is left out with a warning), git, **mise**, hooks. mise has its own confirmation, `Install these tools with mise?`, which `--yes` does not skip; without a terminal it needs the new flag `--allow-mise-install`, otherwise the tools are left out with a warning (as the dotfiles clone and the hooks). It runs through `execEnv` (SIGTERM passed on, SIGINT from the terminal; exit 130/143) in the home directory (new `dir` of `execEnv` and `RunEnvDir` of the command runner, replacing `RunEnv`), with valise's environment minus every inherited `MISE_*` variable plus `MISE_CEILING_PATHS=<home>`, set by valise. Run from the current directory, mise would load the `mise.toml`/`.tool-versions` of the project valise is run from, and may ask to trust it or evaluate its `[env]`; the home directory and the ceiling keep project files of the current directory and of the directories above the home directory out. A non-zero exit stops `unpack` before the hooks (`Not done: mise, hooks`).
- **check** compares each `[mise]` tool: `ok`, `missing`, `not in the mise config`; the last two make the machine differ (exit 4). A `[tools]` entry whose program lives under mise's installs or shims directory, for a tool `[mise]` declares, is `managed by mise` instead of `not managed`.
- **Risky variables.** `MISE_` is a risky prefix: such `[env_vars]` need their own confirmation (ADR 0005).

## Consequences

- **Positive:** a machine set up with mise round-trips through `pack`, `unpack` and `check`; mise itself comes from a signed package repository and is updated with the system; the program `unpack` runs and the line every shell runs both use a root-owned mise with a fixed command line; nothing from the manifest reaches the activation line or the mise options; `check` stays read-only and offline.
- **Negative / accepted costs:**
  - **Code from the network.** `mise use` downloads tools through mise's backends and runs their installers as the user; valise does not verify them (mise checks what its backends support). Hence the separate confirmation and flag.
  - **Fedora gap.** dnf cannot install mise; users install it from COPR by hand (or another root-owned way) and leave it out of `[tools]`.
  - **Key expiry.** The mise repository key expires in 2028-01; the catalog must be updated before then, or `unpack` refuses the key as expired (ADR 0002).
  - **Users' `MISE_*` variables.** `unpack` drops them, so with `MISE_GLOBAL_CONFIG_FILE` or `MISE_DATA_DIR` set, `mise use` writes the default locations while `check` and the user's shells read the configured ones.
  - **Existing installs.** A mise in `~/.local/bin` (the curl installer) is not used: the plan names it and asks for `mise` in `[tools]`, and the rc file may then activate two mise binaries; the plan warns about the existing activation line, but does not remove it.
  - **Registry names only.** Backends, `ref:` and `path:` versions are not migrated; `pack` lists them.
  - **Home configuration.** mise runs in the home directory, so a `mise.toml` or `.tool-versions` the user keeps in the home directory itself is still read, as in the user's shells.
  - **Idempotence.** `mise use --global` runs on every `unpack` with `[mise]` (behind its confirmation): it updates the configuration and may install a newer `latest`. Changed by [ADR 0011](0011-skip-installed.md): the tools installed already are left out, and `mise use` runs only for the others.
