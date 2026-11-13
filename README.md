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

## License

Open source under the [MIT License](LICENSE).
