# valise check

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

If the file has tools and this machine cannot be detected or is not supported (only Debian-based Linux with apt, Fedora with dnf, Arch-based Linux with pacman and macOS with Homebrew are; see [Supported platforms](platforms.md)), `check` prints `warning: cannot check tools against this platform: <reason>`, skips the machine-specific warnings and still reports the rest.

When the file is valid and this machine is supported, `check` then compares the machine with it. It only reads: it changes nothing and runs no `sudo`. Each tool maps to the same package and service as in `valise plan`. `check` asks the package manager which packages are installed, `dpkg-query -W` with apt (it reads the local dpkg database), `rpm -q` with dnf (the local RPM database), `pacman -Q` with pacman (the local database) and `brew list --versions` with Homebrew (it reads the Cellar; auto-update off), and prints one line per tool, sorted by id:

| Status | Meaning |
|---|---|
| `ok` | Installed with the version asked for. `"latest"` and `"system"` accept any version; `"lts"`, `"22"` or `"16.4"` need the installed version to start with that number (the epoch, the Debian, RPM or pacman release and the brew revision are ignored: `1:22.23.1-4.fc45` matches `22`) |
| `missing` | The package is not installed. When the tool was found under a version manager or installed by hand (see [Tools installed without mise](mise.md#tools-installed-without-mise)), the line says where: `missing (package nodejs; found via nvm at /home/me/.nvm/alias/default)` |
| `different version` | Installed with another version, shown next to the one requested |
| `not managed` | The package is not installed, but the program of the tool was found in `PATH`; `check` does not say how it got there. Only a warning; it does not change the exit status. Tools whose catalog entry has no `command` are never reported this way |
| `found via <manager>` | The package is not installed, but the program of the tool was found in `PATH` and the tool was found under a version manager (`found via nvm`, `found via pyenv`, ...) or installed by hand (`found installed by hand`), as `pack` finds them: `found via nvm (/home/me/.nvm/versions/node/v22.11.0/bin/node); [mise] would manage it after unpack` when `[mise]` declares the tool, else `...; package nodejs is not installed`. Only a warning, as `not managed`; it does not change the exit status |
| `managed by mise` | The package is not installed, but the program of the tool is in the installs or shims directory of mise and `[mise]` declares the tool |
| `skipped` | The tool's `platforms` leave out this system |
| `not available` | The tool cannot be installed on this machine; the warning above says why |

Services (`service = true`) are checked with `systemctl is-enabled` and `systemctl is-active` on Linux, and `brew services info --json` on macOS: `ok` when enabled and running, otherwise `not enabled`, `not running` or both, with what the service manager answered. When systemd is not running (common on WSL), one warning says so and services are not compared. `dpkg-query`, `rpm`, `pacman` and `systemctl` are taken only from `/usr/sbin`, `/usr/bin`, `/sbin` and `/bin`, never from `PATH`. With apt, dnf and pacman the comparison uses no network, and with Homebrew brew may download its formula index if it has none cached; on older Homebrew versions, where `brew services` comes from the `homebrew/services` tap, `brew services info` may first install that tap, which downloads it. The tools of `[mise]` are compared too, without running mise (see [Tools managed by mise](mise.md#tools-managed-by-mise)). The other sections present in the file (`shell`, `git`, `folders`, `env_vars`, `dotfiles`, `ports`, `firewall`, `network`) are listed as not compared yet; for `env_vars`, `check` still warns for each locale of `LANG`, `LC_ALL` or an `LC_` category that this machine does not have (`locale -a` does not list it and `locale charmap`, run with `LC_ALL=<name>`, does not answer with its codeset), and says that `unpack` generates it when the system supports it (see [Folders and environment variables](unpack.md#folders-and-environment-variables)), without changing the exit status.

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
