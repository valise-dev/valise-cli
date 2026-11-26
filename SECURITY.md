# Security policy

valise-cli changes system configuration (packages, firewall, network, SSH settings) and scans machines for secrets, so security reports are taken seriously.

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

In scope, for example:

- `valise pack` writing a secret (key, token, password) to `valise.toml`.
- `valise unpack` applying something different from what the plan showed.
- `valise unpack` trusting a third-party apt repository through a key other than the one whose fingerprint is pinned in the catalog.
- Firewall or network changes that bypass the confirmation, the current-session check or the automatic rollback.
- Command injection through `valise.toml` or catalog files.
