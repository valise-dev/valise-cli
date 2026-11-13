# valise-cli

> **Pack your dev environment. Unpack it anywhere.**

`valise-cli` is an environment setup CLI. It captures, recreates and checks development or server environments from a single `valise.toml` file. The command you type is `valise`.

> **Status:** early development. Nothing is usable yet.

## Planned commands

| Command | What it does |
|---|---|
| `valise init` | Interactive wizard to create a `valise.toml` |
| `valise pack` | Scan the current machine and write `valise.toml` (never captures secrets) |
| `valise unpack` | Install and configure everything in `valise.toml`, after confirmation |
| `valise check` | Report what is missing or different on this machine |

## Build from source

Requires the Go version pinned in [`mise.toml`](mise.toml).

```bash
git clone git@github.com:valise-dev/valise-cli.git
cd valise-cli
mise install   # optional: installs the pinned toolchain
make build
./bin/valise --version
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Please follow the [Code of Conduct](CODE_OF_CONDUCT.md) and report vulnerabilities as described in [SECURITY.md](SECURITY.md).

## Disclaimer

valise-cli installs software and can change system settings such as firewall rules and network configuration. Always review the plan before applying it. The software is provided "as is", without warranty of any kind, as stated in the [license](LICENSE). You are responsible for the changes you choose to apply to your systems.

## License and name

Open source under the [MIT License](LICENSE).

The license covers the code, not the name. Forks are welcome, but a modified fork should not be called "valise-cli" or present itself as the original project.
