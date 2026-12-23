# 0009. `valise pack` detects tools installed without mise and translates them to `[mise]`

- Status: Proposed
- Date: 2026-12-22
- Deciders: project maintainer (+ Claude Opus 5.5 as assistant)
- Related: [ADR 0004](0004-pack-review-checklist.md) (checklist: notes under the cursor, rows that start unchecked); [ADR 0008](0008-mise-tools.md) (`[mise]`); branch `feat/pack-detect-tools`

## Context

ADR 0008 lets `pack` write `[mise]` from the global mise configuration. Many machines do not use mise at all: node comes from nvm, fnm or volta, python from pyenv, ruby from rbenv, java from SDKMAN, rust from rustup, the asdf `~/.tool-versions` lists the rest, go and node are unpacked by hand into `/usr/local`, and CLIs such as terraform, kubectl or ripgrep are dropped into `~/.local/bin`, `~/.cargo/bin` or `~/go/bin`. On those machines `pack` captured none of these tools, so `unpack` set up a new machine without them, and `check` reported their programs only as "not managed".

`pack` reads the machine without running programs (ADR 0004 and the rule that no dependency may run programs) and writes a file meant to be shared. Detecting tools must keep both properties: no manager, shim or program is run, and nothing read ends up in the file unless it is a valid `[mise]` name and version that does not look like a secret.

## Options considered

1. **Native support per manager**: new sections (`[nvm]`, `[pyenv]`, ...) that `unpack` installs with each manager. Faithful, but every manager needs its own installer, plan and check, most install through download-and-execute scripts, and the file would carry several ways to install the same runtime.
2. **Translate to `[mise]`** (chosen): read what each manager has installed and propose the equivalent mise registry short name and version. `unpack` installs them with mise (ADR 0008), one installer for all, behind its own confirmation; mise reads `.tool-versions` natively, so asdf users lose nothing.
3. **Ignore them**: keep `pack` to packages and the mise configuration. No new risk, but the point of `pack` (set up the next machine the same way) fails for most developers who do not use mise yet.

## Decision

Decided by the maintainer on 2026-12-22.

- **Sources, all four.**
  1. Version managers: nvm (`$NVM_DIR` or `~/.nvm`: `alias/default`, aliases followed inside `alias/`, `versions/node/`), fnm (`$FNM_DIR`, `${XDG_DATA_HOME:-~/.local/share}/fnm` or the older `~/.fnm`), volta (`tools/user/platform.json`, `tools/image/{node,pnpm,yarn}`), pyenv, rbenv and goenv (the global `version` file and `versions/`), asdf (`~/.tool-versions`, the global file only), SDKMAN (`candidates/<tool>/current`, a link read but not followed) and rustup (`default_toolchain` of `settings.toml`).
  2. Installs by hand: Go from `/usr/local/go/VERSION` (first line, `go1.27.5`) and Node from the release archive in `/usr/local` (`/usr/local/bin/node` with `NODE_MAJOR_VERSION` of `/usr/local/include/node/node_version.h`). `/opt/*` is out of scope.
  3. Loose programs in `~/.local/bin`, `$CARGO_HOME/bin` and `$GOBIN` (else `$GOPATH/bin`, else `~/go/bin`), matched by file name against a **curated list** embedded in the catalog, `catalog/mise-names.txt`: about 100 popular mise registry names with the programs they put in `PATH` (`ripgrep rg`), maintained by hand and checked against the mise registry with a date. A link into a version manager or a package manager directory is not a loose program.
  4. npm and pipx globals, **report only**: listed as "not captured" because `[mise]` refuses the `npm:` and `pipx:` backends (ADR 0008). So are the uv tools: a loose program that is a link into `$UV_TOOL_DIR` or `${XDG_DATA_HOME:-~/.local/share}/uv/tools`.
- **Versions** are reduced to the major (`22`), or the major and minor for python, ruby, go and rust (`3.12`); `lts/*` becomes `lts` and an nvm LTS codename (`lts/jod`) its major, from the alias file nvm wrote or else from a fixed table of codenames; loose programs get `latest`. Each name and version must pass `manifest.CheckMiseTool` and `CheckMiseVersion`, and the secret detector; otherwise the tool is listed as not captured with the reason, never shown as read.
- **Priority.** One row per tool: the mise configuration wins, then version managers, then installs by hand, then loose programs; the others become notes under the row (`also found via pyenv (3.11)`). A tool `[tools]` already installs from the packages stays there, with a note; a catalog id and a mise name of another spelling are the same tool when the curated list maps the catalog tool's command to that name (`gh` and `github-cli`). Unchecking that `[tools]` entry in the checklist does not bring back the detection that was dropped for it.
- **Review.** Rows say where the tool comes from (`node  "22"  from nvm → mise`, `ripgrep  "latest"  ~/.cargo/bin/rg → mise`) and start checked, except loose programs, which start **unchecked** (a file name is weak evidence), and asdf entries that are neither a known runtime nor in the curated list (an asdf plugin may share its name with another tool in the mise registry). Without the checklist these unchecked entries are written only with `--include-loose`, which also starts them checked in the checklist. `--exclude <id>` leaves the tool out of `[mise]` too, and also takes a valid mise name that is not a catalog id, which then applies to `[mise]` only. `--no-detect` skips the detection; `--no-mise` skips it and the mise configuration. `mise = "latest"` is added to `[tools]` whenever `[mise]` is not empty and mise is not installed from the packages.
- **check** reads the same files (but loose programs and globals) to say where a tool comes from: a `[tools]` program in `PATH` that lies under the directories of a version manager or install by hand that has the tool (`Detection.Dirs`) is `found via <manager>` instead of `not managed` (a warning, as before), with `[mise] would manage it after unpack` when `[mise]` declares it; a `[mise]` tool missing in mise says `missing (…; found via nvm at …)` and still makes the machine differ (exit 4).
- **Never read**: project files (`.nvmrc`, `.python-version`, a project's `.tool-versions`, `package.json`), git repositories, `~/.npmrc` (it may hold tokens).

### Read-only rules

- `internal/toolscan` is pure and reads only through its `FS` port: `ReadFile` of a regular file of at most 64 KiB (a link followed only to a regular file), `ReadDir` with a limit on entries (1024 versions, 4096 programs), `Lstat` and `Readlink`, which read a link without following it. It runs nothing, uses no network and never writes. The adapter, `packing.ToolFiles`, implements the port over the file system rooted at `/` (`platform.RootFS`).
- The environment reaches it only through `packing.LocatorEnvVars`, a fixed list of variables that hold the paths to look in (`NVM_DIR`, `FNM_DIR`, `XDG_DATA_HOME`, `VOLTA_HOME`, `PYENV_ROOT`, `RBENV_ROOT`, `GOENV_ROOT`, `ASDF_DATA_DIR`, `SDKMAN_DIR`, `RUSTUP_HOME`, `CARGO_HOME`, `GOBIN`, `GOPATH`, `NPM_CONFIG_PREFIX`, `npm_config_prefix`, `PIPX_HOME`, `UV_TOOL_DIR`, `MISE_DATA_DIR`); values that are not absolute paths are ignored, and the detection writes none of them to the file. `[env_vars]` still reads only `KnownEnvVars`, which also holds `PYENV_ROOT`, `RUSTUP_HOME`, `CARGO_HOME`, `GOBIN`, `GOPATH`, `NPM_CONFIG_PREFIX` and `PIPX_HOME` and captures them as before.
- Paths and notes shown in the review go through the secret detector and `termsafe`; a path that looks like a secret is hidden.
- The parsers of nvm aliases, `.tool-versions` and `node_version.h` have fuzz targets. nvm aliases are followed only to regular files inside `alias/`, and no message quotes what an alias file holds.

## Consequences

- **Positive:** a machine without mise still gets its development tools captured, and `unpack` installs them with mise on the next machine; one installer instead of one per manager; `check` explains where a tool comes from instead of "not managed"; `pack` and `check` still run no program.
- **Negative / accepted costs:**
  - **False positives.** A loose program may share its name with an unrelated tool; rows start unchecked, and without the checklist need `--include-loose`. A manager's directory may outlive its use (an old `~/.nvm` with a default alias the shell no longer loads).
  - **Version reduced to the major.** `22` instead of `22.11.0`, `1` for terraform `1.9.0`: `unpack` installs the newest of that line, which may differ from the machine packed.
  - **LTS codename table.** nvm writes `lts/<codename>` aliases; when the file for it is missing, the major comes from a fixed table that ages with each new Node LTS line (`krypton` is the last one listed) and must be updated by hand.
  - **Curated list upkeep.** `catalog/mise-names.txt` must be checked against the mise registry when names are added; a renamed registry entry would propose a name mise no longer knows.
  - **Globals not migrated.** npm and pipx globals are listed only, until `[mise]` accepts their backends.
  - **More reads.** `pack` and `check` read more files in the home directory and `/usr/local`, bounded as above.

## Notes

- 2026-12-23: loose programs are also looked for in `/usr/local/bin`, after the directories of the user, where installers for every user put their programs (the AWS CLI v2 installer links `/usr/local/bin/aws` into `/usr/local/aws-cli/v2/current/bin`; `kubectl` is often copied there). A link that stays under `/usr/local` is loose; a link into Homebrew's directories under `/usr/local` (`Cellar`, `Caskroom`, `Homebrew`: its prefix on Intel Macs), into `/Applications` (Docker Desktop links `kubectl` from its bundle) or into the npm globals of `/usr/local/lib/node_modules` is not. The files are not checked against the package databases: Debian, Fedora and Arch Linux packages never install into `/usr/local` (FHS 4.9, Debian policy 9.1.2). `check` is unchanged: it never takes loose programs as "found via". Rows start unchecked as before.
- 2026-12-23: on WSL, a link of a directory of loose programs into `/mnt/wsl` (Docker Desktop's integration: `/usr/local/bin/kubectl` into `/mnt/wsl/docker-desktop/cli-tools`) or into a Windows drive (`/mnt/<letter>`) is not loose, like `/Applications` on macOS: it is listed as not captured (`provided by Docker Desktop or Windows through WSL; not translated to [mise]`), since the program belongs to Windows, not to the distribution.
