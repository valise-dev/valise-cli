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
- `valise unpack` placing dotfiles other than as the plan showed: a link or a copy written outside your home directory once the links of its directory are resolved, into a system directory or into the dotfiles tree; a file replaced without being moved to the backup directory first; a file changed since the plan written over; a dotfiles tree read when it, a directory above it or a file, link or directory placed or walked inside it is owned by another user than you and root, or writable by the group or by others (the `StrictModes` rule of ssh); a copy that keeps the group or other write bits of its source; the clone of an `https://` source run without its own confirmation (or `--allow-dotfiles-clone` without a terminal), with a git from outside the system directories, with a protocol other than https, with hooks, submodules, a credential helper or a prompt, or kept when its origin is not the source URL; a permission changed outside the directory of the clone, through a symbolic link, on a file of another user, or on an existing `~/.dotfiles` or a local tree; credentials of a source URL shown or stored.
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
- `[dotfiles]` places the files of the dotfiles repository the file names, as shown in the plan, and in symlink mode `[env_vars]` and `[git]` then write into that repository. Their content is not checked: a shared file can point to a repository whose `.bashrc` runs anything in every new shell. Only apply files you trust. The clone of an `https://` source runs git as your user with the network; it never uses your credentials, so only public repositories clone. Between the check and the rename of the clone into `~/.dotfiles`, another program running as you could change the directory (it is created `0700`); valise checks the origin of the clone and that `~/.dotfiles` still does not exist right before the rename. Before that rename it removes the write permission of the group and others from what it cloned (only what you own, inside its `0700` directory, never through a symbolic link), so that a clone made with umask `002` is not refused by the ownership rule; a tree you cloned or extracted yourself, and an existing `~/.dotfiles`, are never changed: fix those with `chmod -R go-w`. A SIGKILL during the clone leaves `~/..dotfiles.valise-*` behind (mode `0700`); it is safe to delete. The ownership and permission rule of the tree is checked when the plan is made and again for each file right before it is placed, not atomically with the write: another program running as you can still change the tree in between, as it can change any of your files.
- Secrets typed during `unpack` are written in clear text to the rc file, like any shell variable; a new rc file holding one is created with mode `0600`.
- On Fedora, `dnf install -y` may import the GPG keys of repositories that were already configured on the machine, and replace packages that the new ones obsolete. valise adds no dnf repositories itself.
