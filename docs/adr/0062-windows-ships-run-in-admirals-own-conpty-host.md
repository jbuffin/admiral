# 62. Windows ships run in Admiral's own ConPTY host

Status: accepted

## Context

Admiral runs natively on Windows 11, with no WSL and no tmux ([Map: Admiral runs natively on Windows](https://github.com/jbuffin/admiral/issues/872)). On the Mac a ship lives in a tmux session on Admiral's own socket, outlives the server, and is the only record of a live ship (ADRs 0002 and 0012). Windows has no tmux, so something else has to own the pseudoconsoles, outlive the server and its upgrades, and give the web terminal a join snapshot. The research on Go building blocks ([#875](https://github.com/jbuffin/admiral/issues/875)) and a prototype on the engineer's x64 PC ([#876](https://github.com/jbuffin/admiral/issues/876)) showed that Claude Code and Codex work through inbox ConPTY to xterm.js, and that a host started with `CREATE_BREAKAWAY_FROM_JOB` outlives its starter. [#877](https://github.com/jbuffin/admiral/issues/877) decided the shape.

## Decision

**On Windows a separate `admiral host` process owns every ship's pseudoconsole. It meets the same pane-level `SessionHost` interface as tmux, keeps its options in memory only, and is still the only record of a live ship.**

- **One interface, two hosts.** `SessionHost` works at the pane level, the shape today's callers use: sessions hold windows (the ship and its crew boats), each window has one pane, and sessions and panes carry key/value options. Operations: start a session or window, kill, end the harness, read and set options, send bytes, paste a message, Enter and Escape, capture screen and scrollback, resize, and **join** (a snapshot plus a live output stream). Events: bell, pane died, sessions changed, pushed behind `Subscribe()` and `Snapshot()`. tmux's command strings and control-mode client become private to the tmux side. The bridge moves to join and keeps the sizing rule (ADR 0011).
- **The process.** The server starts `admiral host` on demand, as it starts tmux on the Mac, with `DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP | CREATE_BREAKAWAY_FROM_JOB`. CLI commands never start a host. There is one host per `$ADMIRAL_HOME`, on the pipe `\\.\pipe\admiral-<hash of the absolute home>`, locked to the user's SID. The host only owns panes: it never restarts the server.
- **Building blocks.** Admiral's own small `internal/conpty` on `golang.org/x/sys/windows` (seeded from `charmbracelet/x/conpty`), one kill-on-close job object per pane, a `go-winio` pipe, and `tuios.dev/vt` as the emulator (not the fork first planned; see the 2026-12-23 amendment). Scrollback is 10,000 lines. Windows 11 24H2 (build 26100) is the floor.
- **Upgrades.** The host runs from a copy, `$ADMIRAL_HOME\host\admiral-<version>.exe`, removed once no host runs it. Host and server speak a versioned pipe protocol that only adds operations, and a server talks to an older host down to a minimum version. Below it the host keeps its ships but launches are refused, and the page offers **Restart session host**, which ends every ship as lost so Resume all brings them back (ADR 0037).
- **Panes.** A pane gets a fresh user environment block (`CreateEnvironmentBlock`) plus exactly what the launcher hands it, never the host's own environment. A BEL stamps `@admiral-bell` and pushes a bell event. A pane whose harness exits stays with its exit status and last screen (remain-on-exit), so anchored still works (ADR 0008). Ending a harness is `ClosePseudoConsole`, then the grace period, then `TerminateJobObject` on the pane's job.
- **Prompts.** The host's paste sends a bracketed paste, waits about 400 ms (a measured, tunable constant), then sends CR as its own write, for every harness. Codex submits only that way. Callers don't change.
- **Focus.** A pane is focused while at least one browser is joined to it. The host sends `ESC [ O` at spawn and when the last viewer leaves, and `ESC [ I` when the first joins, only to a pane that turned on `?1004`, and `join` carries the focus mode. Codex rings only when unfocused, so without this an unattended Codex ship never needs you. tmux on the Mac gets the same fix by turning on `focus-events`.
- **Testing.** One conformance suite in `sessionhost` runs every interface behavior against both hosts: tmux on the Mac outside `-short`, and the ConPTY host on a `windows-2025` CI runner.

## Considered options

- **Admiral's own ConPTY host** (chosen). Ships outlive the server and its upgrades, and the browser gets the same join as on the Mac.
- **A PTY owned by the server.** Simplest, but every ship dies with the server, as ADR 0002 already rejected.
- **tmux under WSL or MSYS2.** No new host to write, but it brings WSL or a Unix layer back, which the destination rules out.
- **A bundled Windows Terminal `conpty.dll` and `OpenConsole.exe`.** Fixes some inbox ConPTY quirks, but the prototype needed none of them. It stays an option behind `internal/conpty`.
- **A second logon task for the host.** Survives the server's task too, but the prototype showed breakaway is enough, and one task is simpler to install and remove.
- **Persisting the host's options to disk.** Would let a restarted host restore its ships' records, but the panes die with it anyway, and a second record could disagree with the live one.

## Consequences

- Amends ADR 0002 (two hosts behind one interface), ADR 0012 (the session host, not tmux, is the only record of a live ship) and ADR 0019 (`ADMIRAL_PANE`, and the hook writes through the host on Windows).
- A dead host ends every Windows ship, as a dead tmux server does on the Mac, and ADR 0037's launch records turn them into lost ships with Resume.
- Ships don't survive logoff, on either platform.
- Anything running as the user can drive ships through the pipe, as with the tmux socket. The trust domain is unchanged.
- `admiral attach` has no Windows form for the first release, a parity exception that shows as a missing capability (ADR 0061).
- Admiral depends on `tuios.dev/vt` as published; the 2026-12-23 amendment replaces the fork first planned.

## Amendment (2026-12-09)

[Grilling: what is the Go shape of the SessionHost interface?](https://github.com/jbuffin/admiral/issues/1197) fixed the parts of the interface that the pipe protocol will mirror. Because that protocol only adds operations, these are hard to undo once a host ships.

- **The pane is the only address below a session.** Callers address a session by Admiral's name and anything inside it by an opaque, host-assigned pane id. Each window has one pane, so window ids and target strings stay inside the tmux side.
- **Two layers.** `Ops` holds the operations, and any process can use it: the server, the CLI and `admiral hook`. `SessionHost` is `Ops` plus the watcher (`Snapshot`, `Subscribe`, `Sync`), which only the server runs.
- **Join is per pane.** It returns a snapshot and the output that follows it, with no bytes missing or repeated. The pane counts as focused while at least one join is open, and the bridge leaves when its last browser on that pane is gone or hidden. Input and resize are `Ops` calls by pane, so the bridge alone keeps ADR 0011's sizing rule.

The rest of that ticket's answer is easy to change and lives in its resolution.

## Amendment (2026-12-23)

- **The emulator is `tuios.dev/vt` as published, not a fork.** The host grows a main-screen pane the way conhost does with a step of its own: when the cursor is on the last row and the pane gets taller or wider, it moves the cursor up one, makes the pane at least one row taller, puts the cursor back, then sets the size. What the program printed for the old height and the host reads after that is scrolled off when the repaint first positions the cursor, so those lines are normally kept. History is still lost in these cases:
  - A one-row pane, or a pane grown while the alternate screen is active, loses up to as many lines as it grew by.
  - A pane widened while the alternate screen is active loses at most the lines its screen held.
  - A widened pane loses the wrapped line that the top of its screen cut in two, because conhost repaints only the end of it.
  - Lines still on their way when a pane grows can be lost if the output that holds them positions the cursor, if the pane grows again before its repaint, or if it gets narrower as it gets taller. One grow loses at most as many lines as the rows it grew by. Before the host scrolled them off, real conhost lost 1 line in each of 10 grows made while its program printed; these remaining cases are not measured.
  - A viewer attached while its pane grows can miss, in its own scrollback, the lines still on their way, because the new size reaches it before them. Joining again gets them.
- **A pane's input and output are UTF-8.** Windows gives a program U+FFFD for input that is not UTF-8, so such sequences are lost. The oldest mouse encoding past column 95 is one.

## Amendment (2026-12-25)

Building the host process changed these points of the decision.

- **The copy is named for its content.** The host runs from `$ADMIRAL_HOME\host\admiral-<version>-<hash>.exe`, the hash being the first 8 hex digits of the executable's SHA-256, so two builds that report one version never share a file. The copy is a real file, not a link. Admiral tries to delete every other copy when it makes one and after it replaces a host, and ignores the ones Windows still holds.
- **Breakaway is asked for, not required.** A job that allows no breakaway refuses the whole start, and Task Scheduler's is one, so the server then starts the host without the flag. The host gets null standard handles.
- **The host never exits for being idle.** When the server starts and the running host was started from a different executable than the server's own copy, the server sends `shutdown` with `only_if_empty` and starts its own host when one is next needed. A host that holds sessions is kept.
- **The pipe's owner is checked.** A client requires the pipe to be owned by its own user. A pipe owned by another account, or one the user may not open, means the client can't tell what is running; it is never read as no host.
- **Two starts may race.** The host that does not get the pipe exits, and both starters use the one that did.

## Amendment (2026-12-25): a closing host

A host told to stop gives up its pipe before it ends its programs, so for a while there is no pipe and the process still runs.

- The server that was connected to it reads that as closing, not as no host: nothing is started beside it, and a start is refused with a message that says to try again.
- A hand to Commodore stops the ship before it starts it again. If the relaunch is refused for a closing host, it waits for the host to go and tries once more, and if that fails the ship is lost and can be resumed.
- A server that first starts while another process's old host is still closing holds no handle to it, so it sees no host and can start a second one beside it. This stays: the gap lasts as long as the old host takes to end its programs.
