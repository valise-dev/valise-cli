# 0002. Third-party apt repositories and signals in `valise unpack`

- Status: Accepted
- Date: 2026-11-25
- Deciders: project maintainer (+ Claude Opus 5.5 as assistant)
- Related: [ADR 0001](0001-unpack-execution-model.md) (its follow-ups: repositories and signal handling); branch `feat/unpack-repos`

## Context

ADR 0001 made `unpack` refuse plans that add third-party apt repositories (NodeSource, PGDG, Docker, Microsoft, GitHub CLI). Adding one gives a new software source root permissions on the machine, so it must be done carefully:

- The catalog pins each repository key by its fingerprint (`catalog.RepoKey`). Vendors publish key files that may be armored or binary, and may hold more than one key (for example an expired key next to the current one). Only the pinned key may be trusted.
- apt reads a repository from a deb822 file in `/etc/apt/sources.list.d/`. With `Signed-By`, the key applies only to that repository and not to every source.
- Both files must be written as root. ADR 0001 runs only plan commands through `sudo`, by absolute path and without a shell.
- A repository may already be configured on the machine, by hand or by an earlier `unpack`. If the same URI and suite appear twice with different `Signed-By` values, apt fails with "Conflicting values set for option Signed-By".
- A minor version such as `"16.4"` from a repository can only be chosen after the repository is added and the package lists are updated.
- ADR 0001 accepted that Ctrl-C kills `unpack` with no summary and no `sudo -k`. That is worse when root steps write files.

## Options considered

**Reading the key and checking its fingerprint**

1. **`github.com/ProtonMail/go-crypto`** (chosen). This is the maintained fork of the deprecated `golang.org/x/crypto/openpgp`.
   - Pros: parses armored and binary keyrings and exposes the primary fingerprint, revocations and private key material. Runs in-process with no external program and is testable with generated keys.
   - Cons: a new direct dependency. It also pulls in `github.com/cloudflare/circl`, `golang.org/x/crypto` and `golang.org/x/sys`.
2. **Run `gpg`** (`gpg --show-keys`, `--export` with a temporary home).
   - Pros: no Go dependency, and the reference implementation.
   - Cons: `gpg` is not installed everywhere. Its output and exit codes vary between versions. It needs a temporary keyring and agent handling, and it is one more program to resolve safely.
3. **Our own OpenPGP packet parser.**
   - Pros: no dependency.
   - Cons: parsing untrusted binary input by hand is easy to get wrong. Fingerprints of v4, v5 and v6 keys, armor checksums and revocation rules would all be ours to maintain.

**Writing the files as root**

1. **`sudo install -m 0644 -o root -g root /dev/stdin <dest>`, with the content from memory on the standard input of that step** (chosen).
   - Pros: no file of the user is ever read as root, so nothing of the user can be swapped in between. Each write is still an ordinary plan command with an absolute program path, shown in the confirmation list and in the summary like any other step, and the same on every run. `install` sets the owner and mode from root's side.
   - Cons: the content is not part of the command line, so the list marks these steps `(content shown above)`. The step runner must give a step its own stdin instead of the terminal; `sudo` still reads a password from the terminal (`/dev/tty`), and `unpack` has already validated the credentials with `sudo -v` or `sudo -n`.
2. **Write to a private temporary directory as the user, then `sudo install … <tmp> <dest>`** (chosen first, then dropped after the security review).
   - Pros: the source path is part of the command.
   - Cons: another program running as the same user can replace a staged file with a symbolic link between the write and the copy. `install` follows a symbolic link in its source, so root would copy, for example, `/etc/shadow` into a file everyone can read; or it could change the content, which then stays in `/etc/apt` even when the read-back catches it. The temporary directory must also be cleaned up, and its paths change on every run.
3. **`sudo tee <dest>` with the content on stdin.**
   - Pros: no temporary files.
   - Cons: tee leaves the mode and owner to the umask and the existing file, and writes the content to its stdout too.
4. **`sudo sh -c 'cat > …'`.**
   - Rejected for the reasons of ADR 0001: it needs a shell and quoting.

**Repositories already configured**

1. **Skip them** (chosen). When `Verify` finds a repository's packages offered from its URIs, the repository is already configured. It is listed apart and nothing is written for it.
   - Pros: no conflicting `Signed-By` value, and running `unpack` again is idempotent.
   - Cons: with `--no-verify`, or when the package manager cannot be queried, there is no way to tell, so every repository is written; `unpack` warns about it before the confirmation.
2. **Always write them.**
   - Pros: simpler.
   - Cons: apt breaks on machines where the user already added the repository with another keyring path.

## Decision

- `unpack` accepts plans with repositories. Repositories that are already configured are left out (`Plan.WithoutConfiguredRepos`) and shown as such in both `plan` and `unpack`.
- A repository must publish the Debian architecture of the machine, as `dpkg --print-architecture` prints it: an `armhf` system may run an `arm64` kernel and `valise` build. When `dpkg` cannot run, the architecture `valise` was built for is used (`runtime.GOARCH` mapped to its Debian name), with a warning. Otherwise the tool has a plan error, or `latest` falls back to the distribution package with a warning.
- The plan shows the paths of the files. Before confirmation, `unpack` shows the full deb822 content and the key URL and fingerprint.
- After confirmation, and before any `sudo` step, each key is downloaded with `internal/fetch`:
  - HTTPS only, including redirects;
  - 30-second timeout;
  - 1 MiB limit;
  - `User-Agent: valise/<version>`;
  - proxies from the environment.
- Each key is then reduced to the pinned key alone by `internal/repokey`, which uses go-crypto and does no I/O. It refuses the file when the pinned fingerprint appears in more than one key, and the key when it is revoked or its primary key has expired (from the key lifetime of its primary self-signature). If a download or a check fails, nothing is changed (exit 1).
- The keyring (`/etc/apt/keyrings/valise-<id>.gpg`) and the source (`/etc/apt/sources.list.d/valise-<id>.sources`, with only the host architecture and `Signed-By`) are kept in memory and never written as the user. They are written with `sudo install -d` and `sudo install -m 0644 -o root -g root /dev/stdin <dest>`, each step reading the content of its file on its standard input; these are plan steps that run before `apt-get update`. After the last one, `unpack` reads each destination back (`Lstat`, then the content). When one is not a regular file or differs from what it holds in memory, it removes the `valise-*` files it wrote with `sudo rm -f --` (resolved like every root program), before `sudo -k`, stops before `apt-get update`, says whether the removal worked and exits 1. Two repositories with the same files are refused before anything is changed.
- When writing the files or `apt-get update` fails or is interrupted, or the removal above fails, the files stay, and the hint gives the `sudo rm -f --` command that removes them. A failed `sudo -k` adds its own hint to that one.
- After `apt-get update`, `plan.VerifyAdded` checks the packages that could not be checked before. It pins their minor versions in the install command. If any package is not offered, `unpack` stops before installing (exit 3), and the repositories added stay.
- `unpack` handles SIGINT and SIGTERM with `signal.Notify`, so the process is not killed:
  - At a question, a signal cancels: nothing is changed.
  - During the downloads, a signal cancels them.
  - While a step or hook runs, the program gets Ctrl-C from the terminal itself. SIGTERM does not reach it that way, so `unpack` passes it on: `Run` takes a context and, when it is cancelled, sends SIGTERM to the program (`sudo` relays it to the program it runs) and still waits; the program is never killed, so `apt-get` and `dpkg` can clean up. A program that handles SIGTERM and exits 0 finished: `Run` reports no error, although `os/exec` reports the cancelled context. A hook gets SIGTERM through its shell only. When it ends, `unpack` prints the done, interrupted and not-run summary, runs `sudo -k` if a step used sudo, and exits 130 (SIGINT) or 143 (SIGTERM).

## Consequences

- **Positive:**
  - Every tool in the catalog can be installed by `unpack`.
  - Only the pinned key is ever trusted, and only for its own repository (`Signed-By`).
  - What runs as root is still a list of plan commands shown before confirmation.
  - Running `unpack` again does not break apt.
  - Ctrl-C leaves a summary and drops the sudo credentials.
- **Negative / accepted costs:**
  - One new direct dependency (go-crypto) and three indirect modules. `govulncheck` watches them in CI.
  - The content of the repository files is not on the command line of the steps that write them; it is shown above the list of steps instead.
  - SIGTERM reaches the shell of a hook, not the programs the hook started: they may keep running after `unpack` stops.
  - A key that has expired is refused, and nothing is changed, until the catalog pins the vendor's new key.
  - With `--no-verify`, already-configured repositories cannot be detected (only a warning), and minor versions are not pinned.
  - A program that ignores SIGTERM keeps `unpack` waiting; a second signal does not kill it.
  - A failure after `apt-get update` leaves the repositories added. There is no rollback, as in ADR 0001.
  - After a signal at a question, the read of standard input is abandoned in a goroutine until the process exits right after.
- **Follow-up:**
  - Reuse an existing keyring when a repository is configured with valise's own file names but an old key.

## Notes

- 2026-11-25: written with the implementation on `feat/unpack-repos`; status stays Proposed until the maintainer accepts it.
- 2026-11-26: after review, expired and duplicated keys are refused, the files copied as root are read back before `apt-get update`, the architecture comes from `dpkg`, and SIGTERM is passed on to the running program.
- 2026-11-26: after the security review, the staged temporary files are dropped: a program of the same user could swap one for a symbolic link that `install` follows as root, or leave changed content in `/etc/apt`. The files are written from memory through the standard input of `install`, and a file read back that differs makes `unpack` remove the files it wrote.
- 2026-11-26: accepted risk from the last security review: a program running as the same user could open the write end of the pipe that feeds `install` (through `/proc/<pid>/fd`) and add bytes to a file while root writes it. The read-back compares every byte and removes the files before `apt-get update`, so only a short window remains, and such a program already has easier ways to attack a sudo user (for example an alias in the shell rc file). Marking the process non-dumpable (`PR_SET_DUMPABLE`) while writing would close it; revisit if the threat model changes.
- 2026-11-26: accepted by the maintainer.
