# Architecture decision records

| # | Decision | Status | Date |
|---|---|---|---|
| [0001](0001-unpack-execution-model.md) | Execution model of `valise unpack` | Accepted | 2026-11-25 |
| [0002](0002-third-party-repositories.md) | Third-party apt repositories and signals in `valise unpack` | Accepted | 2026-11-25 |
| [0003](0003-fedora-and-arch.md) | Fedora (dnf) and Arch Linux (pacman) | Accepted | 2026-12-05 |
| [0004](0004-pack-review-checklist.md) | Interactive review of `valise pack` without a third-party TUI library | Accepted | 2026-12-07 |
| [0005](0005-unpack-user-configuration.md) | `[folders]` and `[env_vars]` in `valise plan` and `valise unpack` | Accepted | 2026-12-08 |
| [0006](0006-unpack-git-and-shell.md) | `[git]` and `[shell]` in `valise plan` and `valise unpack` | Accepted | 2026-12-08 |
| [0007](0007-unpack-dotfiles.md) | `[dotfiles]` in `valise plan` and `valise unpack` | Proposed | 2026-12-22 |
| [0008](0008-mise-tools.md) | `[mise]`: tools managed by mise in `pack`, `plan`, `unpack` and `check` | Proposed | 2026-12-22 |
| [0009](0009-pack-detects-tools.md) | `valise pack` detects tools installed without mise and translates them to `[mise]` | Proposed | 2026-12-22 |
| [0010](0010-unpack-locales.md) | Locales of `[env_vars]` in `valise plan` and `valise unpack` | Proposed | 2026-12-23 |
| [0011](0011-skip-installed.md) | `valise plan` and `valise unpack` leave out what is installed already | Proposed | 2026-12-29 |
