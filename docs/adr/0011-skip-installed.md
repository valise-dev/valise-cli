# 0011. `valise plan` and `valise unpack` leave out what is installed already

- Status: Proposed
- Date: 2026-12-29
- Deciders: project maintainer (+ Claude Opus 5.6 as assistant)
- Related: [ADR 0001](0001-unpack-execution-model.md) (execution model); [ADR 0002](0002-third-party-repositories.md) (third-party apt repositories); [ADR 0003](0003-fedora-and-arch.md) (Fedora and Arch); [ADR 0008](0008-mise-tools.md) (`[mise]`, whose "Idempotence" consequence this changes); branch `feat/skip-installed`

## Context

A real migration to a new Debian WSL: after a first `unpack`, a second one proposed every package of `[tools]` and every tool of `[mise]` again, asked for the confirmation and for the sudo password, and ran `apt-get install` and `mise use` with nothing to install. `check`, on the same machine and the same file, said that everything matched. The plan did not say what the machine already had, so it could not be told from a plan with real work.

Folders, `[env_vars]`, `[git]`, `[dotfiles]`, `[shell]` and the locales already compare the machine first and do nothing the second time. Only packages, services and mise tools did not.

How the package managers treat a package installed only as a dependency, checked in containers of the e2e images:

- **apt:** `apt-get install <package>` marks it as manually installed (also with `<package>=<version>`), so `apt-get autoremove` keeps it afterwards.
- **Homebrew** (4.6.20, image `homebrew/brew`): `brew install <formula>` of a formula installed as a dependency sets `installed_on_request` in its receipt ("already installed and up-to-date"), so `brew autoremove` keeps it afterwards.
- **dnf5 and pacman:** `dnf install` and `pacman -S --needed` leave the reason of an installed package as it is.

## Options considered

1. **As before.** The package managers do nothing for what is installed, but every run asks for sudo, adds third-party repositories for packages that are there, and `mise use` may install a newer `latest`: a run meant to repeat a setup also upgrades part of it.
2. **Leave out what is installed, with the criterion of `check`** (chosen). `check` and `unpack` then agree: a machine that matches the file has nothing to apply.
3. **A flag** (`--skip-installed`, or `--upgrade` for the opposite). The default would stay noisy, or valise would take on upgrades, which the package manager and mise already do.

## Decision

- `machinecheck.FindPresent` reads the machine with the comparison of `check` (`Expect`, `Inspect`, `Compare`), and `plan.Plan.WithoutPresent` takes out of the plan, before the packages are checked with the package manager:
  - the packages installed with the version asked for (`"latest"` and `"system"` accept any), the third-party repositories that only they need and, when no repository is left, `apt-get update`;
  - the services of those tools that are enabled and running. A service whose package is not installed yet stays;
  - the `[mise]` tools with an installed version that matches and that the global mise configuration has with the version asked for. `mise use` gets only the others.
- **Installed counts as `latest`.** `unpack` never upgrades: the maintainer decided that repeating it must not change versions. The package manager and `mise upgrade` do that.
- **apt and Homebrew, dependencies.** A package installed only as a dependency (not in `apt-mark showmanual`; without `installed_on_request` in `brew info --json=v2 --formula --installed`) stays in the plan, with a note, so that installing it marks it as chosen by the user. The next run leaves it out. `brew leaves --installed-on-request` was discarded: it omits the formulae others depend on, which would stay in the plan forever; `brew list --installed-on-request` was too, because Homebrew before April 2024 does not have it (the JSON has had the field since 2017). Casks are not told apart.
- **A dependency never makes the plan fail, nor adds a repository.** It is installed and `check` accepts it. Its third-party repository is not added only to mark it: what the configured ones offer is enough. When they do not offer it, or there are no package lists, it goes to the section of what is installed, with a warning that gives the command to mark it by hand (`sudo apt-mark manual`, `brew tab --installed-on-request`; the second one was checked with Homebrew 4.6.20, also for a formula that brew no longer has).
- **Marking a dependency never takes it out of the version asked for.** With a version (`"22"`, `"lts"`, `"16.4"`), it is installed again only when the version offered was checked and satisfies it, with the comparison of `check` (`plan.VersionMatches`); apt then gets that exact version, also for a major, whose package name may not have it (`nodejs`). Otherwise it is left as it is, with the same warning: another version is offered, apt only offers an older one (it does not downgrade), the query failed, or `--no-verify`. It is checked again after `apt-get update`, when `unpack` adds the repository of another tool. `"latest"` and `"system"` accept any version, so they need no check.
- **Output.** One section, `Already installed, left as they are:`, with the version of each tool, the services and the mise tools. When nothing is left, `plan` and `unpack` print `Nothing to change.`, and `unpack` ends with `Nothing was changed.` without asking. Hooks are not affected: they run on every `unpack`, with their own confirmation.
- **What cannot be read** (the package database, the apt marks, a service, the files of mise) is a warning, and stays in the plan as before.
- The line of the rc file that activates mise depends on `[mise]` declaring tools, not on having some to install, so that a second run does not remove it.
- The files of mise are read where the mise that `unpack` runs keeps them, without the `MISE_` variables of the user (ADR 0008).

## Consequences

- **Positive:** a second `unpack` asks nothing, needs no sudo and downloads no package (see the exception of Homebrew below); the plan shows only real work; an installed package that its repository no longer offers is not a plan error; `check` and `unpack` agree on what is missing.
- **Negative / accepted costs:**
  - `"latest"` is not upgraded by `unpack`, neither for packages nor for mise tools.
  - The origin of an installed package is not compared: the third-party repository of a tool that was installed from the distribution with a version that matches is not added (`gh = "latest"` with the `gh` of Debian installed keeps it, and the GitHub CLI repository is not added).
  - On apt and Homebrew, installing a package installed as a dependency, to mark it, also upgrades it when a newer version is offered, as before, within the version asked for and from any configured repository. An offered version older than the installed one is not installed, and `plan` does not show it.
  - On dnf and pacman, installing again does not change the reason, so packages installed as dependencies are left out too, and `dnf autoremove` or the removal of orphans with pacman could remove them later. Mark them by hand (`dnf mark user`, `pacman -D --asexplicit`).
  - When the dotfiles write the global mise configuration, its tools go back in the plan: they were found with the configuration of before. With a clone, this is known only after it: `unpack` then shows the mise tools again.
  - With `MISE_` variables that move the files of mise, `check` reads the ones of the user and `plan` and `unpack` the default ones: they may not agree, as in ADR 0008.
  - `plan` and `unpack` run more read-only queries (`dpkg-query`, `apt-mark`, `rpm`, `pacman -Q`, `brew list`, `systemctl`), also with `--no-verify`.
  - With Homebrew, these queries may use the network although auto-update is off: `brew info` may download the formula index when none is cached, and with an old Homebrew (before 2025), whose `brew services` lived in the tap `homebrew/services`, `brew services info` may download that tap. This happens in `plan` too.
