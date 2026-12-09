# 2. Sessions run in tmux sessions Admiral owns

Status: accepted, amended by [ADR 0062](0062-windows-ships-run-in-admirals-own-conpty-host.md) (on Windows ships run in Admiral's own ConPTY host, and both hosts meet one `SessionHost` interface) and [ADR 0068](0068-each-fleet-runs-on-its-own-tmux-server.md) (ships run on the Fleet tmux server of their fleet, not one socket)

## Context

A dashboard can only show and type into a terminal it can attach to. Sessions must keep running in the background, survive the Admiral server restarting, and let several browsers (the Mac and an iPad) attach to the same session. Admiral launches sessions itself (ADR 0003), so it chooses its own session host.

## Decision

Each ship runs in its own tmux session on a tmux socket that belongs to Admiral. The tmux session is named after the ship (`saltpaw` for Saltpaw), and the ship's display name is kept in the session option `@admiral-name`, so Admiral finds its sessions and their names again after a restart ([Ship names: stable per ship](https://github.com/jbuffin/admiral/issues/8)). The terminal bridge attaches to the session's pane, streams its output to the browser and sends keystrokes back. A ship is alive while its tmux session and harness process are.

## Considered options

- **Admiral owns a PTY per session.** Needs no tmux, but sessions die with the Admiral server and nothing else can attach to them.
- **tmux on Admiral's own socket** (chosen). Sessions survive Admiral restarts and can also be attached from any terminal (`tmux -S <socket> attach`).

## Consequences

Admiral depends on tmux on the Mac. Using its own socket keeps Admiral's sessions apart from the engineer's own tmux and avoids the quirks of running inside an existing tmux session. Admiral, not tmux, decides what counts as needs-you (ADR 0007) or anchored (ADR 0008).

Revised by ADR 0003: this ADR first proposed a tmux host inside Commodore Launcher, with an Admiral-owned PTY or tmux session as the fallback.

The socket is `$ADMIRAL_HOME/tmux.sock`, and each ship's settings are session options (ADR 0012).

Amended 2026-12-03 ([Windows port spec](https://github.com/jbuffin/admiral/issues/1150)): this holds on the Mac. On Windows each ship runs in Admiral's own ConPTY host, `admiral host`, which outlives the server as tmux does ([ADR 0062](0062-windows-ships-run-in-admirals-own-conpty-host.md)). Both hosts meet one pane-level `SessionHost` interface, and the bridge joins a pane (a snapshot plus a live stream) instead of attaching to it. "Session host" names either one.

Amended 2026-12-09 ([ADR 0068](0068-each-fleet-runs-on-its-own-tmux-server.md)): Admiral has more than one tmux socket. Each fleet's ships run on that fleet's Fleet tmux server, on the fleet's socket under `tmux/` (ADR 0068), and the Station tmux server on `tmux.sock` holds `_admiral`, `_setup` and ships launched before the change. All of them are Admiral's, apart from the engineer's own tmux, and `tmux -S <socket> attach` works on any of them.
