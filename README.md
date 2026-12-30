# valise-cli

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/logo/svg/valise-logo-dark.svg">
    <img src="assets/logo/svg/valise-logo.svg" alt="valise-cli" width="420">
  </picture>
</p>

> **Pack your dev environment. Unpack it anywhere.**

`valise-cli` captures the tools and settings of a development machine in one `valise.toml` file, recreates them on another machine and checks that both still match. The command you type is `valise`.

Use it to:

- **Move to a new machine**, or rebuild one, without remembering what you had installed.
- **Share an environment** with your team as a file you can read, review and keep in git.
- **Check a machine** against that file and see what is missing or different.

It works on Debian, Ubuntu, Fedora, Arch Linux and WSL, and on macOS as an experiment (see [Supported platforms](docs/platforms.md)).

> **Beta.** valise installs packages and changes your configuration, with `sudo` for some steps. Try it first in a virtual machine or a container, and read the plan before you confirm it.

## Quick start

[Install valise](#install), then capture this machine. `pack` lets you choose what to include and writes `valise.toml`:

```bash
valise pack
```

Copy `valise.toml` to the other machine. There, `plan` shows what would change without touching anything, `unpack` asks for confirmation and applies it, and `check` compares the machine with the file:

```bash
valise plan
valise unpack
valise check
```

## The `valise.toml` file

`pack` writes it for you, and you can edit it by hand:

```toml
[valise]
schema = 1

[tools]                 # system packages: apt, dnf, pacman or Homebrew
git = "latest"
zsh = "latest"
mise = "latest"
postgresql = { version = "17", service = true }

[mise]                  # language runtimes and tools, installed with mise
tools = { node = "lts", pnpm = "latest" }

[shell]
default = "zsh"

[git]
name = "Jane Doe"
email = "jane@example.com"

[folders]
code = "~/code"

[env_vars]
EDITOR = "nano"
API_TOKEN = "${secret:API_TOKEN}"   # asked by unpack, never stored in the file
```

It can also hold `[dotfiles]` (a repository or a folder to link or copy into your home directory) and `[hooks]` (commands to run at the end). `[ports]`, `[firewall]` and `[network]` are validated but not applied yet. The [reference](docs/valise-toml.md) describes every section and key.

## Commands

| Command | What it does |
|---|---|
| [`valise init`](docs/init.md) | Writes a first `valise.toml` with the tools recommended for Node.js, Python or Go |
| [`valise pack`](docs/pack.md) | Scans this machine and writes `valise.toml` |
| [`valise plan`](docs/plan.md) | Shows what `unpack` would do, without changing anything |
| [`valise unpack`](docs/unpack.md) | Installs and configures what the file lists, after you confirm |
| [`valise check`](docs/check.md) | Validates the file and compares its tools and services with this machine |
| [`valise search`](docs/catalog.md#search-the-tool-catalog) | Searches the catalog of tools |
| [`valise envs`](docs/catalog.md#list-environment-packages) | Lists the environment packages (`node`, `python`, `go`) |

`add`, `remove` and `diff` are planned and not implemented yet. `valise <command> --help` explains each command, and the [documentation](docs/README.md) covers every detail.

## Safety

- **Nothing changes without your confirmation.** `unpack` shows the full plan first, with every command it runs as root, and asks; only `--yes` skips that question. Hooks, cloned dotfiles and variables that can change which programs run have their own question, which `--yes` does not skip.
- **Secrets stay out of the file.** `pack` leaves out values that look like a secret or writes a `${secret:NAME}` marker instead. The detection is not perfect: review the file before you share it.
- **Package sources are pinned.** The signing key of each apt repository valise adds must match a fingerprint built into valise.
- **No telemetry.** valise sends nothing about you or your machine.

A `valise.toml` can install software and run commands on your machine: only apply files you trust. See [SECURITY.md](SECURITY.md) for the details and to report a vulnerability.

## Install

**1. Download.** Set the [version](https://github.com/valise-dev/valise-cli/releases), the system (`linux` or `darwin`) and the architecture (`amd64` or `arm64`):

```bash
VERSION=0.7.0-beta.2
OS=linux
ARCH=amd64
URL=https://github.com/valise-dev/valise-cli/releases/download/v$VERSION
curl --proto '=https' -fLO "$URL/valise_${VERSION}_${OS}_${ARCH}.tar.gz" -O "$URL/checksums.txt"
```

**2. Verify the origin** (recommended). `checksums.txt` is published in the same release as the archives: it detects a corrupted download, not a tampered release. From `v0.7.0-beta.2` on, each archive also has a signed [attestation](https://docs.github.com/en/actions/concepts/security/artifact-attestations) that this repository built it for that version; older versions have none, so this check always fails for them. It needs the [GitHub CLI](https://cli.github.com/) 2.102 or later, with `gh auth login` done:

```bash
gh attestation verify "valise_${VERSION}_${OS}_${ARCH}.tar.gz" \
  --repo valise-dev/valise-cli \
  --signer-workflow valise-dev/valise-cli/.github/workflows/release.yml \
  --source-ref "refs/tags/v$VERSION"
```

If it fails for a version that has an attestation, do not use the file.

**3. Check the download and install it.** On macOS, use `shasum -a 256` instead of `sha256sum`:

```bash
sha256sum --check --ignore-missing checksums.txt &&
  tar -xzf "valise_${VERSION}_${OS}_${ARCH}.tar.gz" valise &&
  mkdir -p ~/.local/bin &&
  mv valise ~/.local/bin/ &&
  ~/.local/bin/valise --version
```

The checksum line must print `OK` for the archive; if it does not, nothing is installed: do not use the file. `~/.local/bin` must be in your `PATH`. The binaries are static and need no other runtime.

On macOS the binary is not signed or notarized. `curl` does not mark its downloads as quarantined, but if you downloaded the archive with a browser, Gatekeeper refuses to run it; after checking the checksum, remove the quarantine attribute:

```bash
xattr -d com.apple.quarantine ~/.local/bin/valise
```

### Build from source

You need the Go version pinned in [`mise.toml`](mise.toml); `mise install` is optional and installs it:

```bash
git clone https://github.com/valise-dev/valise-cli.git
cd valise-cli
mise install
make build
./bin/valise --version
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Please follow the [Code of Conduct](CODE_OF_CONDUCT.md) and report vulnerabilities as described in [SECURITY.md](SECURITY.md).

## Disclaimer

valise-cli installs software and can change system settings such as firewall rules and network configuration. Always review the plan before applying it. The software is provided "as is", without warranty of any kind, as stated in the [license](LICENSE). You are responsible for the changes you choose to apply to your systems.

## License and name

Open source under the [MIT License](LICENSE). The licenses of the Go runtime and the third-party modules compiled into `valise` are in [`THIRD_PARTY_NOTICES`](THIRD_PARTY_NOTICES), also included in every release archive.

The license covers the code, not the name. Forks are welcome, but a modified fork should not be called "valise-cli" or present itself as the original project.
