# Tool catalog

The tools and environment packages built into valise. To add one, see [CONTRIBUTING](../CONTRIBUTING.md#adding-a-tool-to-the-catalog).

## Search the tool catalog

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

## List environment packages

`valise envs` lists the environment packages of the built-in catalog, sorted by id. Each one suggests the tools for a kind of project, and [`valise init --env=<id>`](init.md) writes a `valise.toml` with the ones it recommends.

```text
$ valise envs
ID      TITLE    DESCRIPTION
go      Go       Go services, CLIs and tooling
node    Node.js  JavaScript and TypeScript on the server
python  Python   Python applications, scripts and data work
```

Exit status: `0` the list was printed, `1` usage error (any argument) or the catalog cannot be loaded.
