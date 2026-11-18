# valise-cli

> **Pack your dev environment. Unpack it anywhere.**

`valise-cli` is an environment setup CLI. It captures, recreates and checks development or server environments from a single `valise.toml` file. The command you type is `valise`.

> **Status:** early development. Today `valise check` validates a `valise.toml` file, `valise search` looks up the tool catalog and `valise envs` lists the environment packages; the other commands are planned and answer "not implemented yet".

## Commands

| Command | What it does |
|---|---|
| `valise init` | Interactive wizard to create a `valise.toml` (planned) |
| `valise pack` | Scan the current machine and write `valise.toml`, never capturing secrets (planned) |
| `valise unpack` | Install and configure everything in `valise.toml`, after confirmation (planned) |
| `valise check` | Report what is missing or different on this machine. Today it validates `valise.toml` |

Run `valise --help` for the full list, including the advanced commands.

## Usage

### Check a `valise.toml`

```bash
valise check                      # validates ./valise.toml
valise check -f path/to/other.toml
```

Each problem is printed as `file:line:column: path: message`. Warnings start with `warning: ` and do not make the file invalid. The `path: ` part is left out when the problem is not tied to a field, such as an unknown section:

```text
$ valise check
warning: valise.toml:5:1: firewall: incoming traffic is denied and port 22/tcp is not allowed; you may lose SSH access
valise.toml:14:1: tools.node: invalid version "22.x"; use "latest", "lts", "system" or a number like "22" or "22.11"
valise.toml:17:1: unknown section [tols]; did you mean [tools]?
valise.toml is invalid: 2 errors, 1 warning
```

A file name with non-printable characters is printed Go-quoted; normal paths are printed unchanged.

Exit status: `0` valid (warnings allowed), `2` invalid file, `1` any other error (for example, the file cannot be read).

### Search the tool catalog

`valise search` looks for a text in the id, name, description and category of the tools in the built-in catalog, ignoring case. `--category` keeps only one category (`runtime`, `database`, `editor`, `container`, `vcs`, `shell`, `utility`, `build`, `web-server`); on its own it lists the whole category.

```bash
valise search node
valise search --category database
valise search --category runtime python
```

```text
$ valise search --category database
ID          CATEGORY  DESCRIPTION
postgresql  database  Relational database
redis       database  In-memory key-value database
```

When nothing matches, stdout stays empty and a note such as `no tools match "xyz"` goes to stderr.

Exit status: `0` the search ran (even with no matches), `1` usage error (no text and no `--category`, unknown category, more than one text) or the catalog cannot be loaded.

### List environment packages

`valise envs` lists the environment packages of the built-in catalog, sorted by id. Each one suggests the tools for a kind of project, and `valise init --env=<id>` will start from them.

```text
$ valise envs
ID      TITLE    DESCRIPTION
go      Go       Go services, CLIs and tooling
node    Node.js  JavaScript and TypeScript on the server
python  Python   Python applications, scripts and data work
```

Exit status: `0` the list was printed, `1` usage error (any argument) or the catalog cannot be loaded.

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
