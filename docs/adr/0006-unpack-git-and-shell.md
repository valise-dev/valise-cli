# 0006. `[git]` and `[shell]` in `valise plan` and `valise unpack`

- Status: Accepted
- Date: 2026-12-08
- Deciders: project maintainer (+ Claude Opus 5.5 as assistant)
- Related: schema v1 sections 3.4 and 3.5; [ADR 0001](0001-unpack-execution-model.md) (execution model); [ADR 0005](0005-unpack-user-configuration.md) (user configuration); branch `feat/unpack-git-shell`

## Context

`valise pack` writes `[shell]` (the login shell) and `[git]` (user name, email, default branch); `plan` and `unpack` listed them as "not planned yet". Applying them raises two different problems:

- the git values live in the user's global git configuration file, which may be a dotfiles link, include other files, or hold credentials and aliases that must survive byte for byte;
- the login shell is stored in `/etc/passwd`: changing it needs root (`chsh` asks for the user's password, which an unattended `unpack` cannot give), the shell must be listed in `/etc/shells`, and the shell may only be installed by the same plan.

`SECURITY.md` keeps "unpack applying something different from what the plan showed" in scope.

## Options considered

For `[git]`:

1. **Run `git config --global`.** Exact semantics, but git may not be installed yet (it may be a tool of the same plan), reads `[include]` files and environment variables (`GIT_CONFIG_GLOBAL`), and runs as a program valise would have to find in `PATH`.
2. **Rewrite the file from a parsed model.** Simple, but loses comments, layout and anything the parser does not model.
3. **Edit the file in place, changing only the lines of the three values** (chosen). A pure editor over the strict parser of `internal/gitconfig`, checked by parsing the result again.

For `[shell]`:

1. **`chsh -s`.** Asks the user's password through PAM; with `--yes` and no terminal it cannot work, and it is not a step valise can list in advance.
2. **Edit `/etc/passwd`.** Bypasses the system tools and their locking.
3. **`sudo usermod --shell <path> -- <user>` as a step of the plan** (chosen), with the machinery of ADR 0001: program from the system directories only, `sudo -v` / `sudo -n`, `sudo -k` after the last root step.

## Decision

- `internal/gitconfig` records byte offsets of entries and sections and gains `Set(data, edits)`: a value set once is replaced from its key to its line end (indentation, key spelling and `\r\n` kept), or left untouched when it already has the value; a missing one is added after the last variable of the last `[section]` without subsection, or in a new section at the end. A value set more than once is an error (`ErrMultiple`: valise does not choose). The result is parsed again and must set each value once, keep every other variable and `[include]` as they were; `Quote` wraps values with `#`, `;`, `"`, `\` or edge spaces, and refuses control characters. `FuzzSet` checks these properties.
- File choice, as `git config --global` writes: `~/.gitconfig` if it exists (a link counts), else `$XDG_CONFIG_HOME/git/config` (or `~/.config/git/config`) if it exists, else a new `~/.gitconfig` (`0644`). The file policy of the rc file applies (ADR 0005, now `userconf.readUserFile`): inside the resolved home once resolved, regular, owned by the user, at most 1 MiB, a dangling link refused; atomic write, mode kept, no write when unchanged. A file git would not read is a plan error; `[include]`/`[includeIf]` is a warning, since included files may set the values again.
- New pure package `internal/loginshell`: `ParseShells`, `Passwd` (account by name, with its uid), `Pick` (`/usr/bin/<name>`, `/bin/<name>`, `/usr/local/bin/<name>` first, else any listed path ending in the name) and `ValidUser` (never starts with `-`; `--` before the user name as well).
- `plan.Configure` plans the shell before `[env_vars]`, reading `/etc/passwd` and `/etc/shells` through the `userconf.Machine` port: already that shell → nothing; listed → `ShellChange`; not listed but installed by `[tools]` → `ShellAfterInstall`; otherwise a plan error. macOS, an unknown or invalid user name, a user not in `/etc/passwd` (LDAP, sssd) or whose uid is not the one valise runs as → a warning and no step.
- The `usermod` command is the last of `Plan.Steps()`, after installs and services. Right before it runs, `unpack` reads `/etc/shells` again: the planned path must still be listed; for `ShellAfterInstall` the path is picked now. Otherwise it stops (`Not run` lists the step, exit 1) after `sudo -k`.
- Whenever `[shell]` is planned and the login shell of the account is known (`ShellChange`, `ShellAfterInstall`, or `ShellUnchanged` with the shell of `/etc/passwd`), `[env_vars]` are planned for the rc file of that shell, so that a second `unpack` before logging in again (`$SHELL` still names the old shell) finds the block it wrote. Without `[shell]`, or when it plans nothing (macOS, account not in `/etc/passwd`), `$SHELL` as before.
- The shell path must resolve, through the `userconf.Machine` port, to a regular file with an execute bit, both in the plan (a stale `/etc/shells` entry is a plan error, unless `[tools]` installs the shell) and right before `usermod` runs (otherwise `unpack` stops with `Not done: shell, …`).
- `$GIT_CONFIG_GLOBAL` makes git read another file instead of the global ones: the plan warns and valise still writes the file chosen above.
- Order in `unpack`: root steps (shell last), `sudo -k`, folders, rc file, git file, hooks. `check` still lists `shell` and `git` as not compared.

## Consequences

- **Positive:** `unpack` never runs git and needs no git installed to set the values; comments, aliases, includes and credentials in the git file stay byte for byte; a re-run writes nothing; the shell change is one listed root step with the existing sudo guarantees.
- **Negative / accepted costs:**
  - Values set again by included files or by `GIT_CONFIG_GLOBAL` are not seen (both warned).
  - A value set twice in the git file stops the plan until the user fixes it.
  - A replaced line loses its trailing comment.
  - Directory-service users and macOS keep their shell (warning); `chsh` on macOS is a follow-up.
  - `ShellAfterInstall` assumes the package adds itself to `/etc/shells` (Debian, Ubuntu, Fedora and Arch do); otherwise `unpack` stops after installing it.
- **Follow-up:** compare `[shell]` and `[git]` in `valise check`; macOS login shell; `[dotfiles]`.
