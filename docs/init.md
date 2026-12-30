# `valise init`

Creates a first `valise.toml`: you choose on screen what you work with and which tools to write. Use it when you start from nothing; to capture what a machine already has, use [`valise pack`](pack.md).

```bash
valise init
```

1. **What you work with.** Check one or more [environment packages](catalog.md#list-environment-packages), such as Node.js or Python. Check none to choose from the whole catalog.
2. **Tools.** The recommended ones and `git` start checked; check or uncheck the rest.
3. **Confirmation.** It shows the result and asks before writing.

Space toggles a row, `a` toggles all, enter goes on and esc cancels without writing anything.

`--env` answers the first question. With `--yes` there are no questions and the recommended tools are written, for scripts:

```bash
valise init --env=node,python
valise init --env=node --yes -f team.toml
```

It installs nothing. The next steps are [`valise plan`](plan.md), to see what the file would install, and [`valise unpack`](unpack.md), to install it.

- **Without the checklist.** With `--yes`, `--no-tui`, `-f -`, `TERM=dumb` or when the input or the output is not a terminal, `--env` is required. The recommended tools are written, and the ones a package only suggests, such as its databases, are listed on screen: add them to [`[tools]`](valise-toml.md#tools).
- **Versions.** Each tool gets the default of the catalog, `"latest"` or `"system"`. Change it in the file if you need another one.
- **Your system.** A tool that the package manager of this machine does not have, such as `build-essential` on Fedora or macOS, is not offered or written, and is listed: `unpack` refuses a file with a tool it cannot install. If you share the file, check it with `valise plan` on the other systems too.
- **Services.** None is enabled. `init` shows, for each tool that has one, the line that replaces its own in the file, such as `redis = { service = true }`.
- **Confirmation.** It asks `Write valise.toml? [y/N]`, or `Replace` when the file exists and you pass `--force`. Without a terminal it needs `--yes`.
- **Existing file.** It is only replaced with `--force`, and a symbolic link is never written through. `-f -` prints the file instead of writing it.

`valise --env=node` is a shortcut for `valise init --env=node`, and also takes `--yes`, `--force` and `--no-tui`.
