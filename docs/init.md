# `valise init`

Writes a first `valise.toml` with the tools recommended for one or more kinds of project. Use it when you start from nothing; to capture what a machine already has, use [`valise pack`](pack.md).

```bash
valise envs
valise init --env=node
valise init --env=node,python -f team.toml
```

It installs nothing. The next steps are [`valise plan`](plan.md), to see what the file would install, and [`valise unpack`](unpack.md), to install it.

- **Tools.** It writes the recommended tools of each [environment package](catalog.md#list-environment-packages), and `git`. The ones a package only suggests, such as its databases, are listed on screen but not written: add them to [`[tools]`](valise-toml.md#tools).
- **Versions.** Each tool gets the default of the catalog, `"latest"` or `"system"`. Change it in the file if you need another one.
- **Your system.** A tool that the package manager of this machine does not have, such as `build-essential` on Fedora or macOS, is left out and listed: `unpack` refuses a file with a tool it cannot install. If you share the file, check it with `valise plan` on the other systems too.
- **Services.** None is enabled. Add `service = true` to the tool if you want it.
- **Confirmation.** It asks `Write valise.toml? [y/N]`, or `Replace` when the file exists and you pass `--force`. Without a terminal it needs `--yes`.
- **Existing file.** It is only replaced with `--force`, and a symbolic link is never written through. `-f -` prints the file instead of writing it.

`valise --env=node` is a shortcut for `valise init --env=node`, and also takes `--yes` and `--force`.
