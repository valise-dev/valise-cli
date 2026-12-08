# Security policy

valise-cli installs packages, adds package repositories and enables services with `sudo`, so security reports are taken seriously. Later versions will also capture machines (`pack`) and change firewall, network and SSH settings.

## Reporting a vulnerability

**Do not open a public issue.** Report it privately through GitHub:

1. Go to the [Security tab](https://github.com/valise-dev/valise-cli/security) of the repository.
2. Click **Report a vulnerability** and fill in the form.

Please include the affected version (`valise --version`), the operating system, steps to reproduce and the impact you expect. Redact any secrets, IPs or hostnames.

## What to expect

- Acknowledgement within 7 days.
- An assessment and, if confirmed, a plan for a fix.
- Credit in the release notes, unless you prefer to stay anonymous.

This is a personal open source project maintained in spare time, so timelines are best effort.

## Supported versions

valise-cli is in early development. Only the latest release receives security fixes.

## Scope

In scope for the current release (`check`, `plan`, `unpack`), for example:

- `valise unpack` applying something different from what the plan showed, or running a root step without the confirmation (or `--yes`).
- `valise unpack` trusting a third-party apt repository through a key other than the one whose fingerprint is pinned in the catalog.
- A root step running a program from outside the system directories (`/usr/sbin`, `/usr/bin`, `/sbin`, `/bin`), or with arguments taken from `valise.toml` as options.
- Hooks running with the sudo credentials of `unpack` when sudo asks for a password.
- `valise check` or `valise plan` changing the machine, or output from a file or a program reaching the terminal without escaping.
- `valise unpack` creating a folder or writing an rc file other than what the plan showed: a folder inside a system directory (also through a symbolic link), an rc file outside your home directory once its links are resolved, not yours or not a regular file, changes outside the `# >>> valise >>>` block, or a variable value that is not quoted as one shell word.
- `valise unpack` changing the login shell or the git configuration other than as the plan showed: `usermod` run for another user, with a user name it reads as an option, or with a shell `/etc/shells` does not list right before it runs; a git configuration file written outside your home directory once its links are resolved, not yours or not a regular file, `git` run to write it, or bytes changed outside the lines of `user.name`, `user.email` and `init.defaultBranch`.
- A secret value (`${secret:NAME}`) printed to the terminal or a log, kept in an error message, or written anywhere but the rc file; a risky variable (such as `PATH` or `LD_PRELOAD`) written without its own confirmation, or without `--allow-risky-env` when there is no terminal.

Planned features, in scope once released:

- `valise pack` writing a secret (key, token, password) to `valise.toml`.
- Firewall or network changes that bypass the confirmation, the current-session check or the automatic rollback.

## Accepted risks

These are by design and are not vulnerabilities:

- Hooks (`[hooks] post_unpack`) run the shell commands written in `valise.toml` as your user. Only apply files you trust. Hooks need their own confirmation; without a terminal they need `--allow-hooks`.
- When your sudo rule is `NOPASSWD`, hooks can use `sudo` even though `unpack` drops its credentials with `sudo -k` first: there are no credentials to drop.
- `[env_vars]` changes your shell for every new session: a shared file can set variables such as `EDITOR` or `GOPATH` that change how programs behave, and the risky list (`PATH`, `LD_*`, bash and zsh prompts, runtime options and code loading, programs run by git, ssh or sudo, proxies, TLS trust, package sources such as `GOPROXY`, `GOSUMDB`, `NPM_CONFIG_*` or `PIP_INDEX_URL`...) only catches the well-known ones. Only apply files you trust, and read the variables in the plan.
- The valise block of the rc file is replaced as a whole: lines you added inside it are dropped (the plan warns how many). valise never changes the mode of an existing rc file: when others may read it and a secret will be written, it only warns.
- `[shell]` changes your login shell as root (`sudo usermod`), and `[git]` sets the name and email of your commits: a shared file decides both, as shown in the plan. Values that files included by your git configuration (`[include]`, `[includeIf]`) set again are not read, and a replaced git line loses its trailing comment.
- Secrets typed during `unpack` are written in clear text to the rc file, like any shell variable; a new rc file holding one is created with mode `0600`.
- On Fedora, `dnf install -y` may import the GPG keys of repositories that were already configured on the machine, and replace packages that the new ones obsolete. valise adds no dnf repositories itself.
