# 66. The session host pipe protocol only adds operations

Status: accepted

## Context

On Windows the server, the CLI and `admiral hook` reach the `admiral host` process over `\\.\pipe\admiral-<hash>` (ADR 0062). The host outlives the server and its upgrades, so a newer server must keep talking to an older host, and the pipe protocol only adds operations. Its first form binds every later Admiral. [Grilling: what is the session host pipe protocol?](https://github.com/jbuffin/admiral/issues/1198) settled it on top of the `SessionHost` interface in ADR 0062's amendment.

## Decision

**The pipe carries length-prefixed frames, every connection opens with a handshake that exchanges one protocol integer, each join has its own connection, and the protocol grows only by adding operations, optional fields and error codes.**

- **Frames.** A 4-byte big-endian length, a 1-byte kind, then the payload, at most 1 MiB. Kind `J` is one JSON message. Kind `B` is raw pane output, prefixed by a 4-byte stream id.
- **Handshake.** The client sends `hello {protocol, version}` and the host answers `hello {protocol, version, pid}`. `protocol` is one integer, bumped whenever an operation, or an optional field that changes behavior, is added. The server knows which protocol introduced each operation it uses and keeps a `minHostProtocol`. A host below that minimum is outdated: its ships keep running, launches are refused and the page offers **Restart session host**. The minimum rises only when a server can no longer launch or watch ships through an older host. A host newer than the server is fine.
- **Only adding.** Requests and replies gain optional fields, and readers ignore fields they don't know. An operation never changes meaning: a new meaning takes a new name. A host answers an operation it doesn't know with `unknown_op`.
- **Control connections.** After the handshake, requests carry an `id` that the reply echoes, and several may be in flight. The server keeps one long-lived control connection, and `subscribe` on it adds pushed events: a full snapshot first, then the changes. The host's event queue is bounded: on overflow it sends `lagged` and a fresh snapshot. `Sync` sends `sync {id}`, and the host puts `synced {id}` into the event stream after every event caused so far, including writes made on other connections, so `Sync` returns once the server's view has caught up.
- **Join connections.** `join {pane}` turns a fresh connection into that pane's stream: the snapshot, then output and size frames, with the stream starting exactly where the snapshot ends. Closing the connection leaves the join. The pane's reader never waits. Each join has a bounded queue in the host, and a join that overflows it is closed with `lagged`, so the server joins again.
- **Errors.** An error reply is `{id, error: {code, message, …}}`. Codes are `no_session`, `pane_gone`, `pane_dead`, `limit`, `unknown_op` and `bad_request`, and they are only ever added. A client treats a code it doesn't know as a plain error with its message.
- **Who may connect.** The pipe's DACL allows only the user's SID, and it is created with `PIPE_REJECT_REMOTE_CLIENTS` and `FILE_FLAG_FIRST_PIPE_INSTANCE`. There is no token. The hook dials (waiting at most 2 s for an instance), says hello, sends one `setOptions` batch and closes, all within 5 s. When the host is missing or outdated, the hook logs it and lets the harness go on.
- **Testing.** The host core (sessions, options, events, join, the emulator) is platform-neutral and runs over any `net.Conn` with a pluggable pane spawner, and the client's codec is platform-neutral too. Only dialing and serving the named pipe and the ConPTY spawner are Windows-only. The conformance suite runs against the pipe client and host core with a plain-pipe spawner on every platform, and against the real ConPTY host on the Windows runner.

## Considered options

- **Length-prefixed frames with JSON control messages** (chosen). Uses only the standard library, keeps control messages readable, and sends output without base64.
- **Newline-delimited JSON.** The easiest to debug, but output grows by a third in base64 and costs CPU on a busy pane.
- **gRPC or protobuf.** Brings a dependency and a code generator to a protocol of about twenty operations.
- **Joins multiplexed on the control connection.** Fewer connections, but a busy pane's output and the options and events queue behind one another, and backpressure has to be built per stream.
- **The host lists its operations instead of a protocol integer.** More precise, but two sources of truth for what a host can do.

## Consequences

- Every Admiral after the first Windows release must speak protocol 1 to a host that only has it, until `minHostProtocol` is raised, which forces a **Restart session host** on every engineer still running an older host.
- The operation-by-operation message reference lives in `docs/session-host-protocol.md`, written by the slice that builds the protocol.
- `internal/conptyhost` is split into a platform-neutral core, a pane spawner and a transport, so protocol bugs show in `make check` and not only on the Windows runner.

## Amendment (2026-12-25)

The number is bumped for what is added after the first release that ships a host; anything added before it is protocol 1. So `shutdown`, with an optional `only_if_empty`, is part of protocol 1. With `only_if_empty` the host decides under its own lock and counts starts and kills under way, so a launch cannot slip between the check and the exit. A client sends `shutdown` to a host below `minHostProtocol` too.

`set_options_if` is protocol 2, and `minHostProtocol` is 2 from the start: no release shipped a host without it.

A hook may also read on its connection, and write more than once, within the same 5 s; a host never hangs up after a hook's first `setOptions` batch.
