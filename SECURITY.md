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

Planned features, in scope once released:

- `valise pack` writing a secret (key, token, password) to `valise.toml`.
- Firewall or network changes that bypass the confirmation, the current-session check or the automatic rollback.

## Accepted risks

These are by design and are not vulnerabilities:

- Hooks (`[hooks] post_unpack`) run the shell commands written in `valise.toml` as your user. Only apply files you trust. Hooks need their own confirmation; without a terminal they need `--allow-hooks`.
- When your sudo rule is `NOPASSWD`, hooks can use `sudo` even though `unpack` drops its credentials with `sudo -k` first: there are no credentials to drop.
- On Fedora, `dnf install -y` may import the GPG keys of repositories that were already configured on the machine, and replace packages that the new ones obsolete. valise adds no dnf repositories itself.
