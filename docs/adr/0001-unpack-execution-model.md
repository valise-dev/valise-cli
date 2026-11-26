# 0001. Execution model of `valise unpack`

- Status: Accepted
- Date: 2026-11-25
- Deciders: project maintainer (+ Claude Opus 5.5 as assistant)
- Related: roadmap milestone 2; `valise plan` (#12, #14); branch `feat/unpack`

## Context

`valise unpack` is the first command that changes the machine. It installs system packages, so some steps need root. It also runs `hooks.post_unpack` from `valise.toml`. A shared `valise.toml` can come from someone else, so hooks are arbitrary code by design (see the schema, section 3.12).

`SECURITY.md` treats "unpack applying something different from what the plan showed" as in scope. The plan already models every step as data: an argument vector plus a `Sudo` flag (`internal/plan/plan.go`).

There are also some constraints:

- The binary has two direct dependencies (cobra and go-toml) and should stay small.
- Third-party apt repositories also need key download, fingerprint checks and deb822 files. That work is large enough for a separate change.

## Options considered

1. **Run the whole of valise as root** (`sudo valise unpack`).
   - Pros: no per-step sudo, and a single password prompt.
   - Cons: hooks and every code path run as root, and files are created as root in the user's home.
2. **Run each root step through `sudo`, as the user** (chosen).
   - Pros: only the steps marked `Sudo` in the plan run as root, and hooks run as the user.
   - Cons: valise must resolve programs safely and manage the sudo credential cache.
3. **Join commands into shell strings** (`sh -c "sudo apt-get install …"`).
   - Pros: simple.
   - Cons: quoting bugs and injection risk, and what runs could differ from what was shown.
4. **Pass bare program names to sudo** and let sudo's `secure_path` resolve them.
   - Pros: no lookup code in valise.
   - Cons: the path that runs is not shown before confirming, and the behaviour depends on the sudoers configuration.
5. **Resolve root programs from the user's `PATH`** (`exec.LookPath`).
   - Pros: consistent with how `plan` finds tools.
   - Cons: this bypasses `secure_path`. Something like `~/.local/bin/apt-get` would run as root.
6. **Detect the terminal with `golang.org/x/term`.**
   - Pros: well-tested.
   - Cons: a new dependency for one ioctl.
   - The alternative, checking `os.ModeCharDevice`, treats `/dev/null` as a terminal. Scripts would then get a false "cancelled, exit 0".
7. **Roll back on failure.**
   - Pros: leaves the machine as it was.
   - Cons: package managers cannot undo an install reliably, so a rollback would be partial and misleading.

## Decision

**Before anything changes:**

- `unpack` builds and shows the same plan as `plan`, and asks for confirmation. `--yes` skips the question.
- Without a real terminal (checked with an ioctl through the standard `syscall` package, with no new modules), `unpack` refuses to proceed unless `--yes` is given.
- `unpack` refuses to run as root.
- `unpack` refuses plans that have errors or that need third-party repositories (those come in a later change).

**Running the steps:**

- Each root step runs through `sudo` with absolute paths and without a shell. The steps run in the plan's order: update, install, services.
- `sudo` itself and every program it runs are looked up only in `/usr/sbin`, `/usr/bin`, `/sbin` and `/bin`. Each one must be owned by root and must not be writable by group or others, and the same check applies along its symlink chain and parent directories.
- The resolved paths are shown before the user confirms.
- `sudo -v` runs once, up front.
- `apt-get install` gets `--no-remove`, so apt aborts instead of silently removing conflicting packages.
- The run stops at the first failing step and prints a summary of what was done, what failed and what did not run. There is no rollback.

**Hooks:**

- Hooks run only after every step has succeeded.
- They are shown literally and need their own confirmation, which `--yes` does not skip. Without a terminal they need `--allow-hooks`; otherwise they are skipped with a warning.
- Before any hook runs, `sudo -k` drops cached sudo credentials. Hooks then run as the user with `$SHELL -c` (if `$SHELL` is an absolute path) or with `/bin/sh -c`.

## Consequences

- **Positive:**
  - What is confirmed is what runs.
  - Only plan steps marked `Sudo` gain root.
  - Hooks cannot reuse sudo credentials from the user's terminal session, because `sudo -k` runs before them.
  - No new dependencies.
- **Negative / accepted costs:**
  - Programs installed outside the system directories cannot be used as root steps.
  - A failure leaves the machine partially changed, and the summary says how far it got.
  - Ctrl-C interrupts without the summary and without `sudo -k`, because there is no signal handling yet.
  - `unpack` does not run `apt-get update` when no repositories are added, so stale package lists can make an install fail.
  - The terminal code is per-OS (Linux and macOS ioctl numbers) and has not been run on macOS yet.
- **Follow-up:**
  - Third-party repositories (key fetch and fingerprint check, keyring, deb822 file, `apt-get update`, choosing the minor version after the repository is added).
  - Signal handling that still prints the summary and runs `sudo -k`.
  - Test the terminal code on macOS.
  - Revisit this ADR if valise ever needs to run unattended as root, for example for server provisioning in milestone 5.

## Notes

- 2026-11-25: without a terminal, unpack checks sudo with `sudo -n true` instead of `sudo -v`, because `sudo -v` needs a password whenever any matching sudoers entry is not NOPASSWD (verifypw=all). When `sudo -n true` fails it tries `sudo -n -v`, which works with least-privilege rules that allow only the programs unpack runs, all NOPASSWD, and that do not allow `true`; it refuses only when both fail, and skips `sudo -n true` when `true` cannot run as root. Every step then runs with `sudo -n`, so a step whose rule needs a password fails at once instead of trying to ask.
- 2026-11-25: [ADR 0002](0002-third-party-repositories.md) (Proposed) covers the first two follow-ups: unpack adds third-party repositories, and handles SIGINT and SIGTERM with a summary and `sudo -k`, so the Ctrl-C limitation above no longer applies once it is accepted. The refusal of plans with repositories is removed.
