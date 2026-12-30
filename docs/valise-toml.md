# The `valise.toml` file

Every section and key of `valise.toml`, schema 1. For an overview, see the [README](../README.md#the-valisetoml-file); to validate a file, run [`valise check`](check.md).

| Section | What it describes | Applied by `unpack` |
|---|---|---|
| [`[valise]`](#valise) | Version of the file format; the only required section | – |
| [`[envs]`](#envs) | Environment packages the file started from | No, informative |
| [`[tools]`](#tools) | System packages and their services | Yes |
| [`[mise]`](#mise) | Tools installed with mise | Yes, with its own question |
| [`[shell]`](#shell) | Login shell | Yes (Linux) |
| [`[git]`](#git) | Global git identity | Yes |
| [`[folders]`](#folders) | Folders to create | Yes |
| [`[env_vars]`](#env_vars) | Environment variables of your shell | Yes |
| [`[dotfiles]`](#dotfiles) | Configuration files to link or copy | Yes |
| [`[hooks]`](#hooks) | Commands to run at the end | Yes, with its own question |
| [`[ports]`](#ports) | Ports expected to be listening | Not yet, only validated |
| [`[firewall]`](#firewall) | Firewall rules | Not yet, only validated |
| [`[network]`](#network) | DNS, host name and extra hosts | Not yet, only validated |

## General rules

- The file is TOML, in UTF-8. An unknown section or key is an error, so a typing mistake is never ignored.
- Strings cannot hold line breaks, control characters or invisible characters: they would make what you see differ from what the file says. Values of `[env_vars]` may hold tabs.
- [Templates](#templates) work only in `[folders]`, `[env_vars]` and `network.hostname`, and [secret markers](#secrets) only in `[env_vars]`.

## `[valise]`

```toml
[valise]
schema = 1
type = "dev"
name = "my-laptop"
```

| Key | Type | Default | Description |
|---|---|---|---|
| `schema` | integer | required | Version of the file format: `1` |
| `type` | string | `"dev"` | `"dev"` or `"server"`. It changes nothing yet |
| `name` | string | – | Name to show, 1 to 64 characters |

## `[envs]`

```toml
[envs]
include = ["node"]
```

| Key | Type | Default | Description |
|---|---|---|---|
| `include` | list of strings | – | Ids of [environment packages](catalog.md#list-environment-packages), without repeats |

It only records where the file came from: `unpack` installs what `[tools]` lists.

## `[tools]`

System packages, installed with the package manager of the machine. Each key is the id of a tool of the [catalog](catalog.md), such as `git` or `postgresql`. The value is a version, or a table with more options:

```toml
[tools]
git = "latest"
node = "22"
redis = { service = true }

[tools.postgresql]
version = "17"
service = true

[tools.docker]
platforms = ["darwin"]
```

| Key | Type | Default | Description |
|---|---|---|---|
| `version` | string | `"latest"` | Version to install, see below |
| `service` | boolean | `false` | Enable and start the service of the tool. Only for tools with a service in the catalog |
| `platforms` | list of strings | all | `"linux"`, `"darwin"` (macOS). On other platforms the tool is skipped |

| Version | Meaning |
|---|---|
| `"latest"` | The newest one the package manager offers. Any version already installed is accepted |
| `"lts"` | The long-term support version. Only for tools that have one in the catalog |
| `"system"` | The one of the distribution, without adding a third-party repository |
| `"22"`, `"22.11"`, `"22.11.0"` | The newest one that starts with those numbers |

Ranges (`>=22`), wildcards (`22.x`) and leading zeros (`16.04`) are not accepted. Not every package manager can install every version: see [Platforms](platforms.md).

Dotted keys (`postgresql.service = true`) and `[[tools.postgresql]]` are errors: use one of the forms above.

## `[mise]`

Tools that [mise](https://mise.jdx.dev/) installs as your user, such as language runtimes. See [mise](mise.md).

```toml
[mise]
tools = { node = "lts", pnpm = "latest", python = "3.13" }
```

| Key | Type | Default | Description |
|---|---|---|---|
| `tools` | table | required | Short name in the mise registry and version: `"latest"`, `"lts"`, or a version or the start of one |

- Entries with a backend (`"npm:prettier"`, `"owner/repo"`) are skipped with a warning, and versions such as `ref:` or `path:` are errors.
- A tool that is also in `[tools]` gives a warning: it would be installed twice.

## `[shell]`

```toml
[shell]
default = "zsh"
```

| Key | Type | Default | Description |
|---|---|---|---|
| `default` | string | – | `"bash"`, `"zsh"` or `"fish"` |

The shell must be installed or listed in `[tools]`. See [Login shell and git](unpack.md#login-shell-and-git).

## `[git]`

```toml
[git]
name = "Jane Doe"
email = "jane@example.com"
default_branch = "main"
```

| Key | Type | Default | Description |
|---|---|---|---|
| `name` | string | – | `user.name`, 1 to 100 characters |
| `email` | string | – | `user.email` |
| `default_branch` | string | – | `init.defaultBranch` |

No other git setting is accepted, so that a shared file cannot change how git authenticates or what it runs.

## `[folders]`

Folders to create, empty. The key is a name of your choice:

```toml
[folders]
code = "~/code"
work = "{{ user.home }}/work"
```

The path is absolute or starts with `~`, holds no `..`, and is not a system directory (`/etc`, `/usr`…). See [Folders and environment variables](unpack.md#folders-and-environment-variables).

## `[env_vars]`

Variables written to a block that valise manages in the configuration file of your shell:

```toml
[env_vars]
EDITOR = "code --wait"
GOPATH = "{{ user.home }}/go"
API_TOKEN = "${secret:API_TOKEN}"
```

- Names use uppercase letters, digits and `_`, and do not start with a digit.
- Values are taken literally: `$HOME` is not expanded. Use a [template](#templates) instead.
- Never write a secret here: use a [secret marker](#secrets).
- Variables that change which programs run, such as `PATH`, need a separate confirmation. See the [list](unpack.md#folders-and-environment-variables).

## `[dotfiles]`

```toml
[dotfiles]
source = "https://github.com/jane/dotfiles"
mode = "symlink"
```

| Key | Type | Default | Description |
|---|---|---|---|
| `source` | string | required | A folder (absolute, starting with `~/`, or relative to `valise.toml`), an `https://` URL or a `git@host:path` address |
| `mode` | string | `"symlink"` | `"symlink"` links each file; `"copy"` copies it |

`unpack` clones only public `https://` repositories, and the URL cannot hold credentials. For a private one, or a `git@` address, clone it yourself and set `source` to its folder. See [Dotfiles](unpack.md#dotfiles).

## `[hooks]`

```toml
[hooks]
post_unpack = ["git --version", "docker ps --format '{{.Names}}'"]
```

| Key | Type | Default | Description |
|---|---|---|---|
| `post_unpack` | list of strings | – | Commands to run, in order, when `unpack` ends without errors |

They run with your shell, as your user, and are shown exactly as written: templates are not replaced in them. A file with hooks runs code on your machine, so they have their own confirmation, which `--yes` does not skip.

## `[ports]`

Not used yet, only validated.

```toml
[ports]
listen = [
  { port = 5432, service = "postgresql" },
  { port = 3000, service = "web", bind = "127.0.0.1" },
]
```

Keys of each entry of `listen`:

| Key | Type | Default | Description |
|---|---|---|---|
| `port` | integer | required | 1 to 65535. A port and protocol cannot be repeated |
| `protocol` | string | `"tcp"` | `"tcp"` or `"udp"` |
| `service` | string | – | Label, 1 to 64 characters |
| `bind` | string | – | IP address it listens on |

## `[firewall]`

Not applied yet, only validated.

```toml
[firewall]
tool = "ufw"
default_incoming = "deny"
rules = [
  { action = "allow", port = 22, comment = "ssh" },
  { action = "allow", port = 5432, from = "192.0.2.0/24" },
]
```

| Key | Type | Default | Description |
|---|---|---|---|
| `tool` | string | required | `"ufw"` |
| `default_incoming` | string | `"deny"` | `"allow"` or `"deny"` |
| `rules` | list of tables | – | Rules, with the keys below |

Keys of each entry of `rules`:

| Key | Type | Default | Description |
|---|---|---|---|
| `action` | string | required | `"allow"` or `"deny"` |
| `port` | integer | required | 1 to 65535 |
| `protocol` | string | `"tcp"` | `"tcp"` or `"udp"` |
| `from` | string | any source | `"any"`, an IP address or a range such as `192.0.2.0/24` |
| `comment` | string | – | Free text |

When incoming traffic is denied and no rule allows port 22/tcp, `check` warns that you may lose SSH access.

## `[network]`

Not applied yet, only validated.

```toml
[network]
dns = ["192.0.2.53"]
hostname = "{{ user.name }}-laptop"
hosts = [{ ip = "192.0.2.10", names = ["db.example.com"] }]
```

| Key | Type | Default | Description |
|---|---|---|---|
| `dns` | list of strings | – | IP addresses of up to 3 DNS servers |
| `hostname` | string | – | Host name; accepts [templates](#templates) |
| `hosts` | list of tables | – | Extra lines of `/etc/hosts`: `ip` and `names`, a list with at least one name |

## Templates

`{{ name }}` is replaced with a value of the machine where the file is applied:

| Template | Value |
|---|---|
| `{{ user.name }}` | Your user name |
| `{{ user.home }}` | Your home directory |
| `{{ host.name }}` | Name of the machine |
| `{{ os }}` | `linux` or `darwin` |
| `{{ arch }}` | `amd64` or `arm64` |

## Secrets

`${secret:NAME}` stands for a value that is not in the file. `unpack` asks for it in the terminal, without showing it, and writes it only to the configuration file of your shell. `NAME` follows the rules of the names of `[env_vars]`.
