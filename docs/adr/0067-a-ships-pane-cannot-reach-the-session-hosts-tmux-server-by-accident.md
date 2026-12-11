# 67. A ship's pane cannot reach the session host's tmux server by accident

Status: accepted

## Context

A tmux client picks its server from `-S` or `-L`, then from `$TMUX`, then from `$TMUX_TMPDIR/tmux-<uid>/default`. tmux sets `TMUX` and `TMUX_PANE` in every pane it starts, after it applies the session environment and any `-e` values, so `shipEnv` dropping them from the environment it passes protected nothing. Inside a ship's pane, a bare `tmux kill-server` and `TMUX_TMPDIR=x tmux kill-server` both reached the session host's tmux server at `$ADMIRAL_HOME/tmux.sock`. On 2026-12-09 a teammate's `TMUX_TMPDIR=$S/tmux tmux kill-server` killed that server and every ship on it.

## Decision

**A pane's process starts without `TMUX` and `TMUX_PANE`, with a private `TMUX_TMPDIR`, and Admiral's own in-pane commands name the server and the pane through `ADMIRAL_TMUX_SOCKET` and `ADMIRAL_PANE`.**

- **Unset on the exec side.** `Server.StartSession` (ships, wakes, Hand to Commodore's relaunch and the chat), `Server.StartCrew` (crew boats of every harness) and `Server.StartDetached` (the setup terminal) start the pane's command as `/bin/sh -c 'unset TMUX TMUX_PANE; exec "$0" "$@"' <argv>`. It is `sh`, not `env -u`, because `env` reads a leading argument with an `=` in it (a home path can hold one) as an assignment. The argv travels as positional parameters, so no shell string re-parses it. Only the exec side can remove the two variables, since tmux sets them last.
- **A private `TMUX_TMPDIR`.** Each tmux session Admiral starts gets a short directory of its own beside the server's socket (`tp/<8 hex digits of the session name's hash>`, mode 0700), and its crew boats share it. A bare `tmux` then reaches a private default socket where no server runs, and `TMUX_TMPDIR=x tmux` reaches only `x`. It is never the directory that holds Admiral's socket and never the engineer's own `TMUX_TMPDIR`.
- **Named explicitly.** `respawn-pane -e` sets `ADMIRAL_TMUX_SOCKET` (the socket the `sessionhost.Server` was given, never a constant) and `ADMIRAL_PANE` (the pane id the session host just created), and `TMUX_TMPDIR`. `sessionhost.ReadCurrent`, `WriteCurrent` and `WriteCurrentWithin` pass `-S` to tmux and take the socket from `ADMIRAL_TMUX_SOCKET`, else from `$TMUX` for a ship launched before this change. With neither set they make no call, never reaching tmux's default server. `admiral hook`, `ship-note` and `statusline` take the pane from `ADMIRAL_PANE`, else `TMUX_PANE`, and only a `%<digits>` id is used. This makes the 2026-12-03 amendment of ADR 0019 true on the Mac.
- **Guarded.** The scout guard's `scout_env_override` also protects `TMUX_TMPDIR`, `ADMIRAL_TMUX_SOCKET` and `ADMIRAL_PANE`, and `capabilities.ScrubbedEnv` scrubs the last two.

## Considered options

- **A dummy `$TMUX` pointing at a dead socket.** Rejected: programs that check `$TMUX` would still believe they are in tmux and act on it (Claude Code's agent teams split panes), and `TMUX_TMPDIR=x tmux kill-server` would silently miss the server the caller meant.
- **A guard rule alone, refusing `tmux kill-server` without `-S` or `-L`.** Deferred as defense in depth: the guard is installed only for Claude under autopilot or scout and reads only the bash the agent types, not child processes or scripts, and Codex and Copilot have none.
- **A named socket (`-L admiral`).** Still reachable through `$TMUX`, and ADR 0012 rejected it for other reasons.
- **`env -u TMUX -u TMUX_PANE` in front of the argv.** Rejected for the `=` reading above.

## Consequences

- A tool that needs the ship's tmux server from inside a pane must name it with `-S "$ADMIRAL_TMUX_SOCKET"`. Skills' scripts that read `$TMUX` (the agent-teammates tmux viewer, a bare `tmux kill-pane`) skip or fail harmlessly until they follow.
- A harness that checks `$TMUX` sees no tmux. Claude Code's agent teams are expected to fall back to in-process mode; that, and clipboard passthrough, can only be checked on a real harness.
- A tmux server a ship starts under its private `TMUX_TMPDIR` is not cleaned up when the ship ends.
- The values come from the server and pane the process actually runs in, so a later move of fleets onto their own sockets only changes what `ADMIRAL_TMUX_SOCKET` holds.
- Windows is unchanged: the ConPTY host has no tmux.

Amended 2026-12-10 ([#1265](https://github.com/jbuffin/admiral/issues/1265)): **a pane also carries its session host, and `admiral hook` runs the tmux that host runs, not the first `tmux` on the pane's `PATH`.** This replaces what "Named explicitly" says about `ReadCurrent`, `WriteCurrent` and `WriteCurrentWithin`.

- All three pane starts also set `ADMIRAL_SESSION_HOST` to `tmux:<binary>:<socket>`, with `%` written `%25` and `:` written `%3A` in both fields. The binary is the path the host holds, with symlinks unresolved, so a package upgrade that moves the real file keeps it valid. A host whose binary or socket path is not absolute sets it empty, so an inherited value cannot reach the pane; empty reads as unset.
- `sessionhost.OpenFromEnv`, which `admiral hook`, `statusline` and `ship-note` write through, uses the locator's binary on the locator's socket, even when `ADMIRAL_TMUX_SOCKET` differs. A binary that no longer exists is replaced by the `tmux` on `PATH`, on the same socket. A locator it cannot read is an error: no tmux runs, nothing is written to the pane, and `hook`, `statusline` and `ship-note` say why in one line on stderr, without the value, and still exit 0. Without a locator it uses the `tmux` on `PATH` on `ADMIRAL_TMUX_SOCKET`, else on the socket in `$TMUX`, for a ship launched before this change.
- `ADMIRAL_TMUX_SOCKET` and `ADMIRAL_PANE` stay as they were, for `admiral crew`, scripts and other tools. The scout guard and `capabilities.ScrubbedEnv` cover `ADMIRAL_SESSION_HOST` too.
- `admiral crew` picks its tmux binary from the locator by the same order (`sessionhost.OpenHomeFromEnv`), so a crew boat's locator names its lead's tmux. It still finds the ship's socket from the home.
