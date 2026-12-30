# 0004. Interactive review of `valise pack` without a third-party TUI library

- Status: Accepted
- Date: 2026-12-07
- Deciders: project maintainer (+ Claude Opus 5.5 as assistant)
- Related: issue #29 (dependency request); [ADR 0001](0001-unpack-execution-model.md) (programs run by absolute path from system directories); branch `feat/pack-review-tui`

## Context

`valise pack` shows the tools it captured and asks `Write <path>? [y/N]`. The maintainer wants a checklist instead: every captured tool preselected, and unchecking a tool leaves it out of the file, as `--exclude` does. The plain-text review stays for runs without a terminal (stdin and stdout must both be terminals), with `TERM=dumb`, `--yes`, `--stdout` / `-f -` and `--no-tui`.

valise runs root steps through `sudo`. Every program it runs is resolved from system directories and run without a shell (ADR 0001, `LookRootProgram`). A dependency that runs programs on its own, or does work when the binary starts, sits outside that rule. That code runs in every command, including `unpack`, which runs with sudo credentials. A code injection there could become a privilege escalation.

## Options considered

1. **`charm.land/huh/v2` v2.0.3 (Bubble Tea, Bubbles, Lip Gloss)**. Implemented first, reviewed and audited, then dropped.
   - Pros:
     - polished forms;
     - also usable for the future `init` wizard;
     - little code of our own.
   - Cons:
     - It links about 25 modules and adds 2.2 MB.
     - `atotto/clipboard` looks up its clipboard programs (`xclip`, `xsel`, `wl-copy` / `wl-paste`, termux) in `PATH` in its `init`, so on every valise command.
     - Lip Gloss's package-level `Writer` detects the color profile before `main`. Inside tmux that detection runs `tmux info` from `PATH` and reads terminfo, and valise cannot turn it off.
     - Charm releases often, so more dependency updates to review.
2. **Own checklist on `golang.org/x/term`** (chosen).
   - Pros:
     - one module from the Go team, which needs only `golang.org/x/sys` (already used);
     - no work at init, no programs run, no network or files;
     - the binary size barely changes.
   - Cons:
     - a few hundred lines of our own code: key parsing, rendering, scrolling, terminal restore;
     - plainer look;
     - width handling counts runes, so wide characters may misalign.
3. **Raw `ioctl` calls in `internal/platform`, no dependency.**
   - Pros: no new module.
   - Cons: we would re-implement raw mode for each OS. x/term already does it correctly, including Windows.

## Decision

- The `pack` review is a checklist written in `internal/cli/tui.go` on `golang.org/x/term`. It is the only file that uses the terminal in raw mode.
- The core is a pure state machine (items, cursor, scroll, checked; update by key; view by size), unit-tested without a terminal. The terminal I/O around it is thin.
- The terminal is always restored: on return, on SIGINT/SIGTERM (exit 130/143, nothing written) and on panic.
- In raw mode Ctrl-C is a key: it cancels (exit 0) like Esc and `q`.
- Colors: none; only reverse video on the cursor row, and not even that with `NO_COLOR`. With `TERM=dumb` there is no checklist at all (plain-text review).
- The confirmation `Write <path>? [y/N]` is a single key in raw mode; the default is No. With 0 tools captured, the plain-text question of before is kept.
- Once the checklist has read the standard input, nothing else in the process reads it; later prompts go through the same reviewer.
- If every tool is unchecked, `pack` prints "No tools selected; nothing was written." and exits 0 without asking.
- **Rule for future dependencies of valise:**
  - A linked package must not run external programs or do I/O at init.
  - When a dependency is evaluated, check its init-time work and its use of `os/exec` (`go list -deps`), not only its licenses and known vulnerabilities.

## Consequences

- **Positive:**
  - Only valise's own adapters run programs.
  - Start-up does no hidden work.
  - The binary keeps its size, and there are fewer modules to watch.
- **Negative / accepted costs:**
  - We maintain the checklist code, including terminal quirks we find later.
  - It looks plainer than a Charm form.
  - No SIGWINCH handling: after a resize, the list redraws at the next key.
  - Wide characters may misalign.
- **Follow-up:**
  - The `init` wizard (milestone 4) reuses this checklist and adds small text and select prompts in the same style. A TUI library would need a new ADR that passes the rule above.

## Notes

- 2026-12-07: huh v2 was implemented and passed review (APTO) and the security audit (NO BLOQUEA, one Low finding about `tmux info`). Fixing that finding showed that Lip Gloss still runs `tmux info` at init in every command. The maintainer chose the own checklist: "hay que evitar ejecuciones de este tipo, una inyección en el código puede escalar privilegios".
- 2026-12-22: rows may carry a note, shown on one line under the row with the cursor (`toolOption.Note`; the layout keeps one line free for it, cut with `…` like the rows). `pack` uses it for the notes of the tools found installed without mise (`also found via pyenv (3.11)`, `found as the program rg`). Rows may also start unchecked (`toolOption.Off`): the loose programs, unless `--include-loose`. See [ADR 0009](0009-pack-detects-tools.md).
- 2026-12-30: the `init` wizard (`internal/cli/initwizard.go`) reuses this checklist, once for the environment packages and once for the tools. It needed no text or select prompts.
