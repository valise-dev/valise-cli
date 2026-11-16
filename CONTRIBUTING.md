# Contributing to valise-cli

Thanks for your interest in valise-cli. This guide explains how to set up the project, how changes are proposed and how to add an environment package to the catalog.

By participating you agree to follow the [Code of Conduct](CODE_OF_CONDUCT.md). To report a vulnerability, read [SECURITY.md](SECURITY.md) instead of opening an issue.

## Development setup

Tool versions are pinned in [`mise.toml`](mise.toml) (Go and golangci-lint).

```bash
git clone git@github.com:valise-dev/valise-cli.git
cd valise-cli
mise install        # installs the pinned Go and golangci-lint
make help           # list available targets
```

Without mise, install the Go and golangci-lint versions listed in `mise.toml` manually.

| Command | What it does |
|---|---|
| `make build` | Build `bin/valise` |
| `make test` | Unit tests |
| `make test-race` | Unit tests with the race detector (needs a C compiler; used in CI) |
| `make vet` | `go vet` |
| `make lint` | `golangci-lint` (config in `.golangci.yml`) |
| `make fmt` | Format the code |

CI runs `go mod tidy -diff`, `vet`, `test-race`, `lint` and `build` on every pull request.

## Project layout

| Path | Content |
|---|---|
| `cmd/valise/` | Entry point of the `valise` binary |
| `internal/` | Application code, not importable by other modules |
| `internal/cli/` | Cobra commands; adapter between the terminal and the domain. Exit codes: 0 ok, 1 runtime or usage error, 2 invalid `valise.toml` |
| `internal/manifest/` | Domain model of `valise.toml` (schema v1) and its validation. No TOML or filesystem dependencies |
| `internal/manifest/tomlfile/` | Reads `valise.toml` with go-toml v2 and reports `file:line:column` diagnostics. Golden tests in `testdata/` (`go test ./internal/manifest/tomlfile -update` regenerates them) |
| `internal/platform/` | Detects OS, architecture, Linux distribution, WSL and package manager; system access behind an interface for tests |
| `internal/version/` | Build version injected with `-ldflags` |

Keep the domain (`internal/manifest`) free of infrastructure: parsers, the filesystem and package managers live in their own packages that depend on it, never the other way around.

## Proposing a change

1. For anything beyond a small fix, open an issue first to agree on the approach.
2. Create a branch named `<type>/<slug>` or `<type>/<issue>--<slug>`, e.g. `feat/42--init-wizard`.
   Types: `feat fix docs refactor test chore ci build perf`.
3. Write commits as `<type>(<scope>): <description>`, imperative mood, first line ≤ 72 characters.
4. Add or update tests next to the code you change.
5. Run `make vet test lint build` before opening the pull request.
6. Open the pull request against `main` and fill in the template.

### Developer Certificate of Origin (DCO)

Every commit must be signed off, certifying that you have the right to submit it under the project's license ([developercertificate.org](https://developercertificate.org/)):

```bash
git commit -s -m "feat(catalog): add elixir package"
```

This adds a `Signed-off-by: Your Name <you@example.com>` line. To fix the last commit, use `git commit --amend -s --no-edit`.

## Security-sensitive areas

valise touches firewall rules, network settings and secret detection. Changes in these areas need tests and a clear explanation of the risk in the pull request. Never include real secrets, private IPs or real hostnames in code, tests or fixtures: use obviously fake values.

## Adding an environment package

Environment packages (`valise --env=<id>`) are plain TOML files in the catalog, so you can propose one without writing Go.

> The catalog is not implemented yet (milestone 4). The format below is the current design and may change.

```toml
# catalog/envs/<id>.toml
[env]
id = "node"
title = "Node.js"
description = "JavaScript/TypeScript on the server and web tooling"

[[group]]
name = "Package manager"
pick = "one"          # "one" = single choice, "any" = multiple choice
items = [
  { id = "npm", default = true, note = "bundled with Node" },
  { id = "pnpm" },
]
```

Guidelines:

- Keep it curated: a few well-known options per category, with a sensible default first.
- Every tool `id` must exist in the tool catalog.
- Explain your defaults in the pull request. You can start with the "New environment package" issue template.

## License

By contributing, you agree that your contributions are licensed under the [MIT License](LICENSE).
