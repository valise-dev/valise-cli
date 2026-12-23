# 0005. `[folders]` and `[env_vars]` in `valise plan` and `valise unpack`

- Status: Accepted
- Date: 2026-12-08
- Deciders: project maintainer (+ Claude Opus 5.5 as assistant)
- Related: schema v1 sections 3.6, 3.7, 4 and 5; [ADR 0001](0001-unpack-execution-model.md) (execution model); branch `feat/unpack-env-folders`

## Context

`valise pack` already writes `[folders]` and `[env_vars]`, and reads back the `# >>> valise >>>` block of the shell rc file. `plan` and `unpack` listed both sections as "not planned yet". Applying them is the first time `unpack` writes files of the user's own account instead of running programs:

- a folder path comes from a shared file, holds templates and `~`, and may lead through symbolic links into a system directory;
- the rc file is run by every new shell: a value written raw would inject commands, and a variable such as `PATH`, `LD_PRELOAD` or `PS1` changes what runs even when quoted;
- `${secret:NAME}` values are typed by the user and must never be shown;
- the rc file may be a symbolic link (dotfiles repositories, Nix home-manager into `/nix/store`), owned by someone else, or a FIFO.

`SECURITY.md` treats "unpack applying something different from what the plan showed" as in scope, so `plan` must show exactly what `unpack` writes.

## Options considered

1. **Write the rc file with a shell (`echo ... >> ~/.bashrc`) or through `sudo`.** Simple, but quoting bugs become injection, and root is not needed for the user's own files (ADR 0001 keeps root to plan steps).
2. **Append a new block on every run.** Never loses a line, but the file grows and old values win or lose depending on order.
3. **Replace one managed block, as a whole, with every value quoted by `internal/shellquote`; leave every other byte alone** (chosen). The block is data valise owns; the rest of the file is the user's.
4. **Follow the rc file wherever its links lead.** Works with dotfiles managers, but writes outside the home directory (`/nix/store`, another user's files).
5. **Refuse any symbolic link.** Safe, but breaks the common dotfiles layout with links inside the home directory.

For risky variables: refuse them (breaks legitimate files that set `PATH`), write them like any other (a shared file could set `LD_PRELOAD`), or ask a separate confirmation like hooks (chosen).

## Decision

- New pure package `internal/rcblock`: `Locate` (the rc file of bash, zsh, fish, as `pack` reads it), `Parse` (strict, moved from `internal/packing`), `Render` (sorted, `export NAME='…'` / `set -gx NAME '…'`), `Splice` (replace the block or append it; refuse two blocks, a block without end or a stray end).
- New application package `internal/userconf` with its own ports, `Machine` (Lstat, Readlink, ReadFile, Owner) and `Writer` (MkdirAll, WriteFileAtomic), implemented by `platform.UserFiles`. `plan.Configure` adds `Plan.Folders` and `Plan.Env`; `HasChanges` replaces `HasSteps` where "anything to do" is meant.
- Templates and secret markers are split once (`manifest.Segments`); a template value is never searched for markers. Template values and typed secrets must pass `manifest.CheckEnvValue`.
- Folders: expanded, cleaned, resolved one link at a time (at most 40), and the system-directory barrier of the schema applied to the resolved path (on macOS `/private/{var,tmp,etc}` mapped back first). An existing non-directory is a plan error. `unpack` resolves and checks again, then `mkdir -p` as the user; a failure stops before the variables and hooks.
- Rc file: allowed only when, once resolved, it is inside the resolved home directory and is a regular file owned by the user, at most 1 MiB, or does not exist (a dangling link is refused). `unpack` reads and checks it again, writes atomically (temporary file in the same directory, rename), keeps its mode and, best effort, its group; a new file is `0644`, or `0600` with a secret. An existing file readable by others only gets a warning: valise never changes its mode.
- The block is replaced as a whole: variables no longer in the manifest disappear, and lines valise did not write inside it are dropped, with a count-only warning in the plan.
- Risky variables (one table in `userconf.RiskyReason`, by group: code loaded into every program, git configuration, shell start-up and bash/zsh prompts, which programs run, language runtimes and code loading, programs run by git, ssh or sudo, `less`, proxies and TLS trust, package sources and integrity) are listed apart and need their own confirmation in a terminal, which `--yes` and `--allow-risky-env` do not skip; without a terminal they need `--allow-risky-env`, otherwise they are left out with a warning.
- Secrets are asked once per name, in a terminal, without echo (`golang.org/x/term`, already a dependency), capped at 4096 bytes. The terminal state is saved on the calling goroutine before the read starts, and restored from it on SIGINT, SIGTERM, SIGQUIT or SIGHUP (the last two caught only while a secret is read; exit 131 and 129); nothing is written. `plan` without a terminal says that secrets are left out, and `unpack` says when every variable was left out instead of writing an empty block. Without a terminal, or with an empty answer, the variables keep their current value in the block. Secret values never reach output, errors or logs.
- Order in `unpack`: steps (root), `sudo -k`, folders, rc file, hooks. A failed step lists `Not done: folders, env_vars`.
- `check` keeps listing both sections as not compared (`plan.PresentSections`); comparing them is a follow-up.

## Consequences

- **Positive:** what `plan` shows is what `unpack` writes; no root, no shell, no new dependency; a re-run with the same file writes nothing; dotfiles links inside the home directory keep working.
- **Negative / accepted costs:**
  - Lines the user adds inside the block are lost on the next `unpack` (warned).
  - An rc file managed outside the home directory (home-manager) cannot be written: the user adds the variables there.
  - The risky list catches well-known variables only; other variables can still change program behaviour.
  - Secrets are stored in clear text in the rc file, as any shell variable.
  - The atomic rename replaces the rc file with a new inode: hard links to it keep the old content.
  - Between the re-check and the rename the user's own processes could still swap files: valise checks twice and writes with a rename, but does not use `openat`-style descriptors.
- **Follow-up:** compare folders and variables in `valise check`; read secrets from a password manager; `[shell]`, `[git]` and `[dotfiles]`.
