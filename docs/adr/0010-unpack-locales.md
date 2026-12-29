# 0010. Locales of `[env_vars]` in `valise plan` and `valise unpack`

- Status: Proposed
- Date: 2026-12-23
- Deciders: project maintainer (+ Claude Opus 5.5 as assistant)
- Related: [ADR 0001](0001-unpack-execution-model.md) (execution model); [ADR 0002](0002-third-party-repositories.md) (files written as root); [ADR 0005](0005-unpack-user-configuration.md) (`[env_vars]`); branch `feat/unpack-locale`

## Context

A rehearsal (pack on a Debian WSL, unpack in a clean `debian:trixie` container) exported `LANG = "en_US.UTF-8"` from `[env_vars]`, but the new machine had no such locale: every new shell printed `locale: Cannot set LC_CTYPE to default locale`. Stock images have only `C`, `C.UTF-8` and `POSIX`. What each system needs, checked in the e2e images:

- **Debian 13 and Ubuntu 24.04:** the package `locales` (not installed) brings `/usr/sbin/locale-gen`, `/usr/share/i18n/SUPPORTED` and the definitions, and its postinst writes `/etc/locale.gen` with every supported locale commented out (`# en_US.UTF-8 UTF-8`). `locale-gen` without arguments compiles the lines enabled there, on both (Ubuntu's script also reads `/etc/locale.gen`; its arguments are not needed).
- **Fedora 45:** `glibc-minimal-langpack` only; each language is a package, `glibc-langpack-<language>` (`glibc-langpack-en`). No `locale-gen`.
- **Arch Linux:** glibc ships `/etc/locale.gen` (`#en_US.UTF-8 UTF-8  `) and `locale-gen`. The Docker image drops `/usr/share/i18n/*` but a few files with `NoExtract`, so it has no `SUPPORTED` and only the `en_??` definitions.
- **macOS:** locales are part of the system.

The user decided that `unpack` generates the missing locales, with sudo, shown in the plan and confirmed like the packages.

## Options considered

1. **Only warn.** No root step, but the rehearsal's noise stays on every new machine.
2. **`localedef` per locale.** Works everywhere glibc is, but bypasses the system's list: the next `locale-gen` (run by a glibc upgrade on Debian and Arch) deletes the archive and rebuilds only what `/etc/locale.gen` enables, so the locale disappears.
3. **`dpkg-reconfigure locales` / `localectl`.** Debian-only, interactive (debconf), or a systemd service the containers do not run.
4. **The system's own mechanism** (chosen): enable the line in `/etc/locale.gen` and run `locale-gen` (apt, pacman); install the langpack (dnf); nothing on macOS.
5. **Capture the locales as an entry of the manifest.** `pack` would write the generated locales of the machine and `unpack` generate them all. It needs a change of the schema and repeats what `[env_vars]` already says: a locale no variable names causes no warning, and one that a variable names is needed whether or not it was captured.

For the edit of `/etc/locale.gen`:

1. **`sed -i` as root.** A shell-free argv is possible, but the edit is a regular expression on a system file, hard to test, and not atomic.
2. **`install /dev/stdin /etc/locale.gen`.** Content from memory as with the repository files (ADR 0002), but `install` replaces the file in two steps and sets a fixed mode and owner.
3. **Backup, write beside, rename** (chosen): `cp -p -- /etc/locale.gen /etc/locale.gen.valise-backup-<YYYYMMDD-HHMMSS>`, `install -m <mode> -o <uid> -g <gid> /dev/stdin /etc/locale.gen.valise-new` with the permission bits, user and group the file has, then `mv -f -T -- /etc/locale.gen.valise-new /etc/locale.gen`. The new content is computed by valise from the file read as the user.

## Decision

- New pure package `internal/locale`: strict locale names (`^[A-Za-z]{2,3}(_[A-Z]{2})?(\.[A-Za-z0-9-]+)?(@[A-Za-z0-9]+)?$`), glibc's normalization of the codeset (`UTF-8` = `utf8`), the output of `locale -a`, `SUPPORTED`, and `Enable`, which uncomments the commented line of the locale or adds the entry of `SUPPORTED` at the end, keeping every other byte. `FuzzEnable` and `FuzzParse` guard it.
- `SUPPORTED` and `/etc/locale.gen` name some UTF-8 locales without their codeset (`vi_VN UTF-8`, `en_IN UTF-8`), and glibc finds them by both names once generated. An entry without a codeset therefore fits a name whose codeset is the entry's charset: `vi_VN UTF-8` is `vi_VN.UTF-8`, and `en_US ISO-8859-1` is never `en_US.UTF-8`. Among several, an entry with the name asked for (its codeset in any spelling) wins, then one whose charset is that codeset, then the first.
- Only `LANG`, `LC_ALL` and the categories of POSIX and glibc (`LC_CTYPE`, `LC_TIME`… not `LC_TERMINAL`) are locales. `C`, `C.UTF-8` and `POSIX` need nothing. A value that is not a strict name is a warning and is not touched.
- `plan.AddLocales` runs after `plan.Verify`, through a `LocaleMachine` port (`locale -a` and `locale charmap`, taken from the system directories like the other programs; `ReadFile`; `ReadDir`; `Lstat`; user and group), implemented by `platform.OSSystem`. A machine has a locale when `locale -a`, run with `LC_ALL=C`, lists it, or when `locale charmap`, run with the locale as `LC_ALL`, prints its codeset. The second check is needed because Fedora's langpacks list only `vi_VN` although `vi_VN.UTF-8` works: without it, every run would find it missing. A missing locale falls back to `C`, whose charset is ASCII, so ASCII never counts. Missing locales become `Plan.Locales`, section "Locales (sudo)" of the plan:
  - apt without `SUPPORTED`: package `locales` added to the install command; which line to enable, and whether the locale is supported, is decided after the packages.
  - apt with `locales`, and pacman: the entry of `SUPPORTED` (or, without it, a line of `/etc/locale.gen`) and the definition `/usr/share/i18n/locales/<lang_TERRITORY>` must exist; otherwise a warning and nothing.
  - dnf: `glibc-langpack-<language>` added to the install command, checked with `dnf -C repoquery` when packages are verified; not offered → warning. `rpm` tells which langpacks are installed already: one that is, and does not have the locale, is a warning instead of an install command that would change nothing at every run. dnf does not tell which locales a langpack has, so they are read again after the install, with a warning for each one still missing.
  - brew: warning only.
  - A package that cannot be checked (`apt-cache`, `dnf` or `rpm` failed) is a warning and stays in the plan.
- Steps, after the install command and before the services: backup, write, rename (only when a line changes) and `locale-gen`. Right before the first one, `unpack` reads `locale -a`, `SUPPORTED` and `/etc/locale.gen` again: a step with nothing left to do is skipped (`==> … : skipped, …`), an unsupported locale is a warning, and the permission bits, user and group of the file are taken again. When the locales or the files cannot be read, `unpack` warns, skips these steps and goes on, as the plan leaves them out; it stops when `/etc/locale.gen` must be written and the plan did not show that, or when the file written beside it is not the one valise wrote. The summary of a stop lists the skipped steps apart from the done ones. The file written beside is read back and must hold what valise wrote before it is renamed. `locale-gen`, installed by `locales`, is looked for in the system directories only after the packages are installed. The locales are read once more after it, with a warning for each one the machine does not have: `locale-gen` ends with status 0 when a definition includes one that is not installed (`en_IN` copies `hi_IN`, which the Arch image lacks). `/etc/locale.gen` that is not a regular file, or that has the setuid, setgid or sticky bit, is a warning, not edited: the new file would not be the same kind of file.
- `check` keeps `[env_vars]` as not compared, but warns for each locale this machine does not have, and says that `unpack` generates it when the system supports it.
- Without a terminal, and only when a step runs `apt-get`, the check of sudo starts with `sudo -n DEBIAN_FRONTEND=noninteractive true`. When sudo accepts it, `apt-get` runs as `sudo -n DEBIAN_FRONTEND=noninteractive apt-get …`, to stop debconf's front-end noise. When it does not (a rule that is not `ALL` and has no `SETENV`), the check goes on with `sudo -n true` and `sudo -n -v` as in ADR 0001, and `apt-get` runs without the variable. The list of steps run as root, printed before the check, says that the variable depends on sudo.

- `locale-gen` without arguments removes `/usr/lib/locale/locale-archive` and generates only what its lists enable, with status 0: a locale made with `localedef` and not enabled is lost. Read in the scripts and checked in the images: Debian 12 and 13 and Arch leave the directories of `/usr/lib/locale` alone (where `locales-all` puts its locales) and read only `/etc/locale.gen`; Ubuntu 24.04 removes the directories too, except `C.utf8`, and also reads `/var/lib/locales/supported.d/*`, which the language packs write. So, only when `locale-gen` is going to run because a locale is missing:
  - the available locales of `[env_vars]` it would remove are enabled in the same edit and shown in the plan; one that cannot be enabled (not in `SUPPORTED`, or without its definition) is a warning of its own;
  - the others are not enabled: one warning lists them. valise writes in a system file only what the manifest asks for: it cannot tell a locale that a service uses from a leftover, and enabling them all would also change what every later `locale-gen` generates. Names are compared as glibc gives them (`vi_VN UTF-8` gives `vi_VN` and `vi_VN.utf8`; `ja_JP` is an alias of `ja_JP.eucjp` in `locale.alias`), so that an enabled locale is never listed;
  - both are decided again right before the steps, with a warning for what the plan did not say. With apt and no package `locales`, the plan takes every locale as not enabled. `/etc/locale.gen` is still never written when the plan did not announce it.
- After `locale-gen`, every locale of `[env_vars]` is checked, not only the missing ones.
- `locale-gen --keep-existing` was not used: Arch's script does not have it.

## Consequences

- **Positive:** the locale survives glibc upgrades; Debian, Ubuntu and Arch share one path; a second `unpack` does nothing; the file is replaced atomically and leaves a backup; every root step is listed before the confirmation.
- **Negative / accepted costs:**
  - valise now replaces a system file, as root, by an edited copy renamed over it; `SECURITY.md` lists it. The new file keeps the permission bits (`rwx`), user and group, not ACLs or extended attributes.
  - On fresh Debian and Ubuntu the plan cannot tell whether a locale is supported until `locales` is installed: a rare unsupported name installs the package and is then only warned about.
  - Each edit leaves `/etc/locale.gen.valise-backup-<stamp>`; valise never removes it.
  - A locale whose definition exists but does not compile stays enabled in `/etc/locale.gen` and missing: each `unpack` runs `locale-gen` again and warns.
  - `locale-gen` on Debian rebuilds every enabled locale, which takes some seconds.
  - Locales that `[env_vars]` does not name, such as those of other users or services, are lost when `unpack` runs `locale-gen` unless `/etc/locale.gen` enables them; valise only warns, before the confirmation. On apt without `locales`, installing that package already runs `locale-gen`.
  - Which distributions remove directories is known from their scripts, by family (Ubuntu and derivatives, or not): a script that changes makes the warning wrong until valise follows.
  - A langpack installed for a codeset glibc does not ship for that language leaves the locale missing: `unpack` warns after installing it, and `check`, `plan` and `unpack` do from then on.
  - The variable is checked with `true`, not with `apt-get`: with `SETENV` in the rule of `true` alone, sudo would accept the check and refuse the install step, which then fails.
  - Where sudo refuses the variable, its message about it is in the output before the checks that follow.
- **Follow-up:** `LANGUAGE` lists; locales on macOS; compare `[env_vars]` in `check`.
