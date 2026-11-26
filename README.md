# valise-cli

> **Pack your dev environment. Unpack it anywhere.**

`valise-cli` is an environment setup CLI. It captures, recreates and checks development or server environments from a single `valise.toml` file. The command you type is `valise`.

> **Status:** early development. Today `valise check` validates a `valise.toml` file (and its tools against the catalog), `valise plan` shows what `unpack` would install on this machine, `valise unpack` installs the packages, enables the services and runs the hooks of that plan (not yet third-party apt repositories or the other sections), `valise search` looks up the tool catalog and `valise envs` lists the environment packages; the other commands are planned and answer "not implemented yet".

## Commands

| Command | What it does |
|---|---|
| `valise init` | Interactive wizard to create a `valise.toml` (planned) |
| `valise pack` | Scan the current machine and write `valise.toml`, never capturing secrets (planned) |
| `valise unpack` | Install and configure everything in `valise.toml`, after confirmation. Today it installs packages, enables services and runs hooks; third-party repositories and the other sections are planned |
| `valise check` | Report what is missing or different on this machine. Today it validates `valise.toml`, including its tools against the catalog |

Run `valise --help` for the full list, including the advanced commands.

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

If the file has tools and this machine cannot be detected or is not supported (only Debian-based Linux with apt and macOS with Homebrew are), `check` prints `warning: cannot check tools against this platform: <reason>`, skips the machine-specific warnings and still reports the rest.

Exit status: `0` valid (warnings allowed), `2` invalid file, `1` any other error (for example, the file cannot be read or the catalog cannot be loaded).

### Show the plan

`valise plan` shows what `valise unpack` would do on this machine, without changing anything. It validates `valise.toml` like `check`, resolves its tools against the catalog for this machine and prints, in order: the third-party apt repositories to add (with the URL and pinned fingerprint of their signing key) followed by one `apt-get update`, the command that installs the packages, the services to enable, the tools skipped because their `platforms` leave out this system, the hooks exactly as written (`unpack` asks a separate confirmation, or needs `--allow-hooks` without a terminal, before running them) and the sections `plan` does not handle yet. Steps that run as root are shown with `sudo`.

`plan` then checks each package with the package manager, without updating its package lists, and shows the version it would install: `apt-cache madison` with apt (it reads only the local lists: the versions of the last `apt-get update`), `brew info --json=v2` with Homebrew (with auto-update and analytics turned off; brew may still download its formula index if it has none cached). A minor version such as `"16.4"` resolves to the newest matching version (`16.4`, `16.4.2` or `16.4-1`, never `16.40`) and is pinned in the install command (`postgresql-16=16.4-2.pgdg13+1`). Like apt by default, a version from a backports suite (such as `trixie-backports`) is chosen only when no other source offers the package, or a version of its minor. A package from a third-party repository that is not configured on this machine yet cannot be checked: `plan` notes that it is checked, and its minor version chosen, after `unpack` adds the repository. `--no-verify` skips these checks.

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
  pgdg: PostgreSQL Global Development Group, for postgresql
    URIs:        https://apt.postgresql.org/pub/repos/apt
    Suite:       trixie-pgdg
    Components:  main
    Key:         https://www.postgresql.org/media/keys/ACCC4CF8.asc
    Fingerprint: B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8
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

Hooks (hooks.post_unpack), shown as written; unpack asks a separate confirmation, or needs --allow-hooks without a terminal, before running them:
  docker ps --format '{{.Names}}'

Not planned yet: shell. This version of plan only handles tools and hooks.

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

Problems go to stderr as `error: <path>: <message>` or `warning: <path>: <message>`:

- **Errors** make the plan unusable on this machine: a tool not available with its package manager, a minor version with brew, a third-party repository the version needs (`"lts"`, `"16"`) without packages for this release, `"system"` for a tool the distribution does not ship (such as `vscode`, only in Microsoft's repository), a package the package manager does not offer (`error: tools.docker: package docker.io is not available in the configured apt repositories`) or a minor version it does not offer (`error: tools.postgresql.version: no 16.4 version of postgresql-16 is available; available: 16.2, 16.3`). A tool with an error is left out of the plan.
- **Warnings** do not: `"latest"` of a tool installed from its own repository falls back to the distribution's package when that repository does not publish this release (`docker` installs `docker.io` instead of `docker-ce`; without a distribution package it is an error), services are not enabled when systemd is not running (common on WSL), with the command to enable them by hand, and the package manager could not be queried (`warning: tools: could not check packages with apt-cache: <reason>`): the plan is then shown unchecked.

Only Debian-based Linux with apt and macOS with Homebrew are supported; on any other machine `plan` stops with an error.

Exit status: `0` the plan has no errors (warnings allowed), `3` the plan has errors, `2` invalid file, `1` any other error (the file cannot be read, the catalog cannot be loaded, or this machine cannot be detected or is not supported).

### Apply the plan

`valise unpack` makes the same plan as `valise plan` (`--no-verify` works the same way), shows it, lists the steps that run as root with `sudo`, with the absolute path of each program as it will run (`sudo /usr/bin/apt-get install -y --no-remove --no-install-recommends git`), and asks `Apply this plan? [y/N]`; only `y` or `yes` goes on, and `--yes` skips the question. It then runs the steps in order: the commands that install the packages, then the ones that enable services. When a step needs root, `sudo -v` asks for your password once, before the first step, and `sudo -k` drops the cached credentials right after the last step that needs root, whether it succeeded or failed. When standard input is not a terminal (`--yes` in a script), `sudo` never asks: `unpack` checks it with `sudo -n true` and, when that fails, `sudo -n -v`, and runs every step with `sudo -n` (the list of steps that run as root shows it: `sudo -n /usr/bin/apt-get install ...`), so a step that would need a password fails at once. `sudo -n true` works when you may run any program without a password; `sudo -n -v` works when all your sudoers entries are `NOPASSWD`, such as rules that allow only `/usr/bin/apt-get` and `/usr/bin/systemctl`; `sudo -v` alone would need a password whenever any entry is not `NOPASSWD`. When `true` cannot run as root, only `sudo -n -v` is tried. When both fail, `unpack` refuses before changing anything and exits with `1`: run it from a terminal, or allow the programs it lists to run with `sudo` without a password (`NOPASSWD` in sudoers). Each command runs without a shell, by absolute path, connected to your terminal, after a `==> <command>` line. At the first step that fails `unpack` stops, lists the steps done, failed and not run, and exits with `1`; nothing is rolled back.

`sudo` and the programs it runs as root (`apt-get`, `systemctl`) are never taken from `PATH`: `unpack` looks for them only in `/usr/sbin`, `/usr/bin`, `/sbin` and `/bin`, in this order, and accepts the first one found only when root owns it, every symbolic link on the way to the program (followed one at a time, at most 40) and every directory from `/` down to the program and to each link, and none of them is writable by group or others. Programs that run as your user, such as `brew`, are found as `plan` finds them.

`apt-get install` runs with `--no-remove`, so apt stops instead of removing a package that conflicts with one to install. `unpack` runs `apt-get update` only when it adds repositories; when the package lists may be old, run `sudo apt-get update` first.

```bash
valise unpack                        # shows the plan and asks before changing anything
valise unpack --yes                  # no question for the plan; hooks still ask
valise unpack --yes --allow-hooks    # in a script (stdin not a terminal), hooks included
```

Hooks (`hooks.post_unpack`) run last, only when every step succeeded. They are shown exactly as written and need a separate confirmation, `Run these hooks? [y/N]`, which `--yes` does not skip. They run one by one with your shell (`$SHELL -c '<hook>'`, or `/bin/sh` when `SHELL` is not an absolute path), as your user and without `sudo`; a failing hook stops the ones after it. When standard input is not a terminal, hooks run only with `--allow-hooks`, and are otherwise skipped with a warning; in a terminal they are always confirmed, with or without `--allow-hooks`. Right before the first hook, `unpack` runs `sudo -k` (unless it has just run it after the last step, or `sudo` is not installed) to drop any sudo credentials cached before, by you or by a step such as `brew`; hooks never run when `sudo -k` failed or `sudo` fails the checks above, so they cannot reuse the sudo credentials. A plan with only hooks needs no `--yes`: the hooks have their own confirmation.

Standard input counts as a terminal only when it really is one (`/dev/null`, pipes and files are not). Before each question, what was typed ahead in the terminal is discarded, so only what you type after the question answers it.

Ctrl-C stops `unpack` and the program it is running at once: this version does not print the summary of the steps done, and does not run `sudo -k`; run it yourself.

`unpack` refuses, before changing anything, when:

- it runs as root (run it as your normal user: steps that need root use `sudo`, and hooks would otherwise run as root);
- `valise.toml` is invalid (exit `2`) or the plan has errors (exit `3`);
- the plan adds third-party apt repositories (exit `3`, naming the tools that need them): this version cannot add them yet, so use `"system"` or remove the tool;
- `sudo` or a program to run as root is not in the system directories or fails the ownership checks above (exit `1`);
- there are steps to run, standard input is not a terminal and `--yes` is not given (exit `1`).

Tools skipped by `platforms` and services that cannot be enabled without systemd are reported as in `plan`. Sections other than tools and hooks are listed as `Not applied yet`. `--security` is accepted for the server security checkpoint but not used yet.

Exit status: `0` the plan was applied or a confirmation declined, `3` the plan has errors or adds repositories, `2` invalid file, `1` a step or hook failed or `unpack` cannot run (running as root, no terminal without `--yes`, `sudo` needs a password without a terminal, a program not found or not safe to run as root, `sudo -k` failed, the file cannot be read, unsupported machine).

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

Requires the Go version pinned in [`mise.toml`](mise.toml).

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

Open source under the [MIT License](LICENSE).

The license covers the code, not the name. Forks are welcome, but a modified fork should not be called "valise-cli" or present itself as the original project.
