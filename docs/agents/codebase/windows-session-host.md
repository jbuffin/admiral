# The Windows session host

`admiral host` holds a home's sessions on Windows, and the server runs ships, chats, crew and the setup terminal on it. The pipe and its messages are in [the protocol](../../session-host-protocol.md), the decisions in [ADR 0062](../../adr/0062-windows-ships-run-in-admirals-own-conpty-host.md).

- `internal/conptyhost`: sessions, panes, events, joins and `shutdown`. It runs on every platform over any `net.Conn`; only its ConPTY spawner is Windows-only.
- `internal/hostpipe`: the named pipe, the process's own run loop, and the server's `Client` (`Dial`, `DialOrStart`, `Retire`, `Restart`) with the executable copy. The policy takes a `System`, so it is tested everywhere; the files named `_windows.go` hold the calls to Windows.

Rules that a change has to keep:

- The server's choice is `shipHost` in `cmd/admiral`: one client, `Retire` once at start, then `Run`, which never starts a host. `EnsureFleet` starts one when a launch, chat or setup terminal asks.
- Callers ask whether there is a host (`Launcher.HasHost`), not whether tmux is installed. On Windows there is one even while no host runs.
- No host running reads as known and empty. A host that exits takes its ships, and they turn lost by the rule in [ADR 0080](../../adr/0080-launch-records-say-which-ships-are-lost.md).
- A pane gets what its request carries, never the host's own environment. The server builds it from `childenv.Base()`, so a user variable changed after the host started reaches the next ship or chat. A crew boat runs on its ship's session environment and does not see the change.
- The host tells every pane its own home as an absolute `ADMIRAL_HOME`. `admiral crew` and `admiral ships` in a pane refuse an absolute `ADMIRAL_HOME` whose pipe is not the pane's (`ownHome` in `internal/cli`). An unset or relative one passes, since a pane started by an earlier host may have either, and so does an absolute one that can't be resolved. `admiral ships` refuses only when it reads the session host itself: when a server answers on the port, it prints the server's list.
- A host is outdated only when its hello gives a protocol below `minHostProtocol`. An `unknown_op` answer also returns `ErrHostOutdated`, and means one missing operation on a usable host.
- A host found outdated stays so through dials that get no answer; only a good hello or `ErrNoHost` clears it, or the host that most needs a restart could not get one.
- Whatever needs the host asks `Launcher.Outdated` first, before it writes anything or waits for a read, which an outdated host never gives. A new way to start something on the host asks it too.
- A refusal that a restart clears keeps its `Wait` (`WaitHostOutdated`): automatic launches are held by `Wait`, and event launches by `Cause`.
- `ships.HostReport` tells the page the host's state ([API](../../api.md#the-session-host)).
- A CLI command connects only; it never starts a host.
- The page restarts an outdated host through `POST /api/session-host/restart` ([API](../../api.md#the-session-host)), and nothing else ends one that is in use. Its check and `Restart` share a lock, so a second call never ends the new host.
- `Outdated` wakes the watcher when it finds no host, so the state the page shows does not wait out a redial backoff.
- A new host removes `<home>/permissions/.open`, since its pane numbers start over.
- Only `DialOrStart` starts a host. Everything else, a watcher that redials included, takes `Dial`.
- Only `ErrNoHost` means no host. `ErrNotOurHost` and any other failure mean it cannot be told.
- `Retire` and `Restart` allow 10 seconds, the dial included. `Retire` then fails with `ErrHostStayed`; `Restart` terminates the host.
- A host that gave up its pipe and has not exited is `ErrHostClosing`, not `ErrNoHost`: nothing starts beside it, and a launch refused for it has `WaitHostClosing`. A hand-over waits for it. `hosttest`'s `Closing` fakes one.
- A hand-over's stop ends the session on a pipe host, so any relaunch failure after it leaves the ship lost, unless the session started after all.
- `Restart` can end a host that lets no new connection in only by the process the client kept from an earlier dial. A client that never reached that host fails with `ErrHostUnreached`, and the host has to be ended by hand.
- `<home>\host` holds what gets run, so `Prepare` closes it with `home.Private`. A removed copy is made again before a start, unless the installed executable has since changed.
- The host is not started through the child-process helper, whose job would end it with the server.
- A Windows test that starts a host ends it, and waits for its exit before the home is removed (`testHome` in `internal/hostpipe`).
