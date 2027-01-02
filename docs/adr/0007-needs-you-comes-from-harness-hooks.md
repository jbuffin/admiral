# 7. Needs-you comes from harness hooks

Status: accepted

## Context

A ship must flip to needs-you within a couple of seconds of its session waiting on the engineer, and back once answered. Needs-you covers a question, an approval, and a finished turn waiting for the next prompt. Claude Code, Codex CLI and Copilot CLI all have documented lifecycle hooks for these moments ([How each harness signals it is waiting on the engineer](https://github.com/jbuffin/admiral/issues/22)). Their transcripts hold the same events in undocumented formats, and the terminal screen changes with every harness release. Admiral starts each harness itself in a tmux session it owns (ADRs 0002 and 0003), so it can add hooks to each launch.

## Decision

Admiral learns a ship's state only from the harness's own hooks, added to each launch the way the harness expects: `--settings` for Claude Code, `--plugin-dir` for Copilot CLI, `-c hooks.…` for Codex CLI.

- **Waiting hooks** (approval, question, turn over) set needs-you. **Working hooks** (prompt submitted, tool use) clear it. A keystroke the engineer sends to the ship through the bridge also clears it at once, so a long command after an approval does not keep the ship shaking. The next waiting hook sets it again.
- **Each hook writes the state to a tmux pane option** on Admiral's socket (`tmux set -p @admiral-state …`). Admiral follows the option through tmux control mode. The state lives with the session, so a restarted Admiral reads it back.
- **Codex hooks are trusted once per fleet** through Codex's own "Hooks need review" dialog, which stores the trust in that fleet's `CODEX_HOME`. Admiral never bypasses trust or writes the trust hash itself, and keeps the hook command identical across launches so the trust holds.
- **Codex questions ring the bell.** Codex has no hook for its in-terminal questions, so Admiral launches it with `tui.notification_method="bel"`, and a bell in a Codex pane (tmux `alert-bell`) sets needs-you. This exception applies to Codex only.
- **No first hook within about 10 seconds of launch means needs-you.** Folder trust, workspace trust and Codex's hook review come before any hook can fire. Every launch passes the order's text as the prompt, so a healthy session fires a hook almost at once.

A crash fires no hook. The pane dying is the exit signal, and what that means for the ship is decided in ADR 0008 ([When a ship counts as docked](https://github.com/jbuffin/admiral/issues/7)).

## Considered options

- **Harness hooks** (chosen). Documented and fast, and all three harnesses take them per launch without changes to the engineer's own settings, apart from Codex's one-time trust.
- **Transcripts.** They hold turn and tool events, but their formats are undocumented and differ per harness.
- **Terminal idle plus a prompt pattern.** It needs no harness support, but screen reading breaks whenever a harness changes its UI.
- **Hooks that call Admiral's server, or write marker files.** Hooks that call the server lose any state change sent while it is down, and marker files add a directory to watch and clean up. A tmux pane option needs nothing but `tmux`, which the hook already runs inside.

## Consequences

- Each harness needs its own hook bundle that Admiral writes and passes at launch, which must keep pace with each harness's hook names.
- The first Codex launch in each fleet stops on the hook review dialog. The 10-second rule shows that launch as needs-you.
- A startup dialog that clears in under 10 seconds is never flagged, and a slow first hook can flag a ship briefly. Both are accepted.
- A harness that drops or renames a hook event breaks needs-you for that harness until the bundle is updated. Admiral never falls back to screen reading.

Amended 2026-11-24: a ship or crew boat with no `@admiral-activity` stamp at or after `@admiral-launched`, 10 seconds on, needs you with reason `not_started` (usually a folder-trust prompt only the engineer may answer); Admiral writes no trust into any config, and the message box and Interrupt send it no key (409). Claude's `SessionStart` (`admiral ship-note`, which stamps on the pane alone, so crew boats too) and Codex's and Copilot's (`admiral hook`) write the stamp, and the engineer's first key in the Terminal tab clears the state and stamps a boat. The push waits 30 seconds past launch, so a slow start does not buzz the phone.

Amended 2026-12-21: a finished turn is no longer needs-you on the wire. A ship whose session is needs-you with reason `stop` shows `standing_by`, unless its current report says `partial` or `failed` or one of its crew boats needs you; then it stays `needs_you`. The hooks, the pane options and the ship's own status are unchanged, so autoMoor, the stall check, Nudge and every decision keyed to a stop still see `needs_you` with reason `stop`. Only the ship Admiral serves (`GET /api/ships`, the sockets, and `admiral ships` with the server down) carries the new status, with `reason`, `stop_id`, `stop_since` and `seen` kept. A `standing_by` ship counts as live where a ship is asked to be live. It is left out of the attention count and the push, and the Inbox lists it under To review. Admiral never reads the message text to decide it.

Amended 2026-12-27: one exception to hooks being the only source. A Copilot ship can show several permission prompts at once and no working hook names the one it answers, so Admiral sets the permission stop again from the `--ui-server` connection while a prompt is still open. A ship without that server, which is every Copilot ship on Windows, is read from `events.jsonl` instead ([ADR 0084](0084-copilot-runs-no-ui-server-on-windows.md)).

Amended 2027-01-02: a `partial` report stops keeping a ship at `needs_you` once its `inbox` lists at least one item and every listed item has an answer newer than the report file, an item removed from the Inbox included. A ship that took its answer and worked on rarely rewrites its report, so every later stop asked for attention with nothing left to do. The ship note also tells such a ship to remove `result`, and not to say `done` early, since that moors it (ADR 0028). `failed`, a crew boat that needs you, and a `partial` with no list or with an item unanswered or answered before the report still need you. A new turn or a background shell does not expire a `partial`, because Admiral's own nudges start turns. Accepted risk: a second need named only in the report's `why` shows as `standing_by` until the ship reports again.
