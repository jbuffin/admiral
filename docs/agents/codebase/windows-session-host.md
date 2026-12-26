# The Windows session host

`admiral host` holds a home's sessions on Windows. The server does not use it yet. The pipe and its messages are in [the protocol](../../session-host-protocol.md), the decisions in [ADR 0062](../../adr/0062-windows-ships-run-in-admirals-own-conpty-host.md).

- `internal/conptyhost`: sessions, panes, events, joins and `shutdown`. It runs on every platform over any `net.Conn`; only its ConPTY spawner is Windows-only.
- `internal/hostpipe`: the named pipe, the process's own run loop, and the server's `Client` (`Dial`, `DialOrStart`, `Retire`, `Restart`) with the executable copy. The policy takes a `System`, so it is tested everywhere; the files named `_windows.go` hold the calls to Windows.

Rules that a change has to keep:

- Only `DialOrStart` starts a host. Everything else, a watcher that redials included, takes `Dial`.
- Only `ErrNoHost` means no host. `ErrNotOurHost` and any other failure mean it cannot be told.
- `Retire` and `Restart` allow 10 seconds, the dial included. `Retire` then fails with `ErrHostStayed`; `Restart` terminates the host.
- `Restart` can end a host that lets no new connection in only by the process the client kept from an earlier dial. A client that never reached that host fails with `ErrHostUnreached`, and the host has to be ended by hand.
- `<home>\host` holds what gets run, so `Prepare` closes it with `home.Private`. A removed copy is made again before a start, unless the installed executable has since changed.
- The host is not started through the child-process helper, whose job would end it with the server.
- A Windows test that starts a host ends it, and waits for its exit before the home is removed (`testHome` in `internal/hostpipe`).
