# Session host protocol

The messages between the session host process and what connects to it: the server, the CLI and `admiral hook`. The decision and its reasons are [ADR 0066](adr/0066-the-session-host-pipe-protocol-only-adds-operations.md). The frames and message shapes are in `internal/sessionhost/pipeproto`, the client in `internal/sessionhost/pipe_*.go`, the host in `internal/conptyhost`, and the named pipe and the `admiral host` process in `internal/hostpipe`.

The protocol number is **2**. It has sessions, panes, options, events, joins and `shutdown`. On Windows the server runs its ships on the host; `admiral ships`, `admiral crew` and `admiral hook` connect to it and start none.

A host outlives the server that started it, and its upgrades, so what is written here binds every later Admiral. The protocol only grows.

## The pipe

A home's host serves `\\.\pipe\admiral-<id>`, `<id>` being 16 hex digits from the SHA-256 of the home's absolute path with symlinks resolved. Its access list is protected and has one entry, the user's SID, and the user is its owner. It refuses remote clients and a second listener. A client dials with anonymous impersonation. Before it sends a byte it requires the pipe's owner to be its own user, and the pipe's integrity label to be at its own token's level or above; a pipe with no label counts as medium.

No pipe is `ErrNoHost`, and only then may a host be started. A pipe owned by another account, one the client may not open, or one labeled below the client is `ErrNotOurHost`.

## Frames

The connection is a byte stream of frames.

| Bytes | Field |
| --- | --- |
| 4 | payload length, big-endian. It counts the payload only, not the kind byte |
| 1 | kind |
| length | payload, at most 1 MiB (1,048,576 bytes) |

| Kind | Payload |
| --- | --- |
| `J` | one JSON object |
| `B` | raw pane output: a 4-byte big-endian stream id, then the bytes. The id counts toward the 1 MiB |

A reader skips a frame of a kind it does not know. A frame over the cap, or a `J` frame that is not one JSON object, closes the connection. A reader checks the length before it allocates anything for the payload.

A writer sends each frame whole: frames from concurrent requests never interleave.

## Handshake

The client speaks first:

```json
{"op": "hello", "protocol": 2, "version": "1.2.3"}
```

and the host answers:

```json
{"op": "hello", "protocol": 2, "version": "1.2.3", "pid": 4242}
```

Neither carries an `id`. `version` is the sender's Admiral version and `pid` the host's process. A host answers a request sent before `hello` with `bad_request` and closes the connection.

`protocol` is one integer, bumped whenever an operation, or an optional field that changes behavior, is added after the first release that ships a host; what was added before it, `shutdown` included, is protocol 1. The server keeps `minHostProtocol`, today 2. A host below it is outdated (`ErrHostOutdated`). The minimum rises only when a server can no longer launch or watch ships through an older host: without `set_options_if` a gone Copilot prompt would never settle. A host newer than the server is fine.

## Requests and replies

After the handshake, a request names its operation in `op` and carries an `id`:

```json
{"id": 7, "op": "some_op", "pane": "p"}
```

The reply echoes the `id`:

```json
{"id": 7, "value": "v"}
```

- `id` is a plain integer from 0 to 2^64-1, with no fraction or exponent, that the client chooses and never uses twice on one connection.
- Several requests may be in flight, and replies may come in any order.
- `start_session`, `start_pane`, `kill_session`, `kill_pane`, `resize`, `grow` and `restore_size` wait on the system without holding up other sessions. On one session they, and every later operation on that session that is not input, reads and `reset_size` included, take effect in the order the host read them (`end_harness` waits for what is ahead of it but takes no turn, so nothing waits for it): a kill sent while a pane is starting ends it once it has started, and a read by name sent after a `start_session` is answered once the session is there. Input waits for no turn, so what is typed at a pane that is still starting gets `pane_gone`.
- An operation's own fields sit flat beside `id` and `op`, in requests and replies. `id`, `op`, `error` and `event` are reserved: no operation may use one of them for a field.
- A successful reply has no `error` field, not even `null`.
- A reply for an id the client no longer waits for is dropped, and so is a message with neither an `id` nor an `event`.
- A second `hello` gets `bad_request`.
- A request that is canceled or loses its connection may still have been applied.
- A request over a frame fails in the client as a `*LimitError`. A `sessions` reply over a frame comes as `part` messages that carry its `id`; join their `data` up to the one marked `last` to get the reply. Any other reply over a frame is replaced by a `limit` error for that `id`.
- A connection with more than 1,024 input and waiting calls not yet answered is closed. An `end_harness` the host already took still happens.

## Operations

A host is one server: every pane id is `%N@host`, `N` counts up and is never reused, and `host` is the socket of every row and event. Fields are omitted when empty. A target is `session`, or `pane` for one pane.

| `op` | Request fields | Reply fields |
| --- | --- | --- |
| `set_options` | target, `options` | |
| `set_options_if` | `pane`, `held` (each name and the value it must read, `""` for unset), `options` | `wrote`, omitted when a held value differed |
| `set_pane_batches` | `batches`: each `pane`, `options`, `crew_only` | |
| `read_option`, `read_options` | target, `name` or `names` | `value` or `values` |
| `read_own_option` | `pane`, `name` | `value` |
| `read_session_option`, `read_session_env` | `session`, `name` | `value` |
| `read_pane_session` | `pane` | `pane_session` |
| `read_live_panes` | | `live_panes` |
| `read_pane_start_command`, `read_pane_pid` | `pane` | `value` or `pid` |
| `read_pane_started` | `pane` | `started`, the creation time of the process `read_pane_pid` names in Unix nanoseconds, left out where the host cannot say |
| `read_session`, `read_sessions` | `session` for the first | `sessions` |
| `start_session` | `spec` | `pane` |
| `start_pane` | `session`, `pane_spec` | `pane` |
| `kill_session`, `kill_pane` | `session` or `pane` | |
| `has_session` | `session` | `found` |
| `end_harness` | `session`, `reason`, `grace_ms` | |
| `resize`, `reset_size`, `grow`, `restore_size` | `pane`, then `cols` and `rows`, or `memo` | `cols`, `rows`, and `memo` for `grow` |
| `paste`, `paste_message`, `send_text` | `pane`, `text`, and `keep_lf` for `paste` | |
| `send_bytes` | `pane`, `bytes` (base64) | |
| `send_key` | `pane`, `key` | |
| `capture` | `pane` | `value` |
| `subscribe`, `sync` | | |
| `join` | `pane` | the pane's stream, see [Joins](#joins) |
| `cancel` | `request`; no `id` | none |
| `shutdown` | `only_if_empty` | the host then exits, see [Shutdown](#shutdown) |

An option is `name` with `value`, `if_unset` or `unset`; names have no `@admiral-` prefix. The nested shapes are the types in `pipeproto/wire.go`.

`start_session` takes `spec.fleet` and starts the session on this host all the same, because one server holds every fleet. A `spec.env` value over 15,000 bytes with its name is a `limit` error and starts nothing. A pane's environment is what the request carries, plus the session's `env` for `start_pane`, and `ADMIRAL_PANE`, `ADMIRAL_SESSION_HOST` and `ADMIRAL_HOME`: nothing is taken from the host's own. `spec.unset` and `pane_spec.unset` list names to remove from the new pane's copy, after the request's `env` is laid over it; an empty value is not a removal, and the session's stored `env` keeps the names a pane unset. `ADMIRAL_PANE` is the new pane's `%N`, with no `@host`, `ADMIRAL_SESSION_HOST` is the host's own pipe as `pipe:<name>` and `ADMIRAL_HOME` is the absolute path of the host's home, each over any value the request carried, in any case of the name, and whatever `unset` says; what the host adds is not stored in the session's `env`. Options given to `start_session` or `start_pane` are checked as `set_options` checks them, before anything starts.

A host on Windows takes an environment name in any case: it merges, unsets, requires `PATH` and reads `session` `env` that way, and a pane gets one value per name. A ConPTY host looks a bare program name up with the pane's `PATH` and `PATHEXT`, and refuses a batch file.

`read_pane_start_command`, and a live pane's start command, give the arguments as one line: an argument that is empty or holds anything but ASCII letters, digits and `-_./:=@%+,` is single-quoted, and `'` is written `'"'"'`, so splitting the line as a shell does gives the same arguments back, a Windows path included.

`capture` gives the rows the pane shows, as plain text joined by newlines.

A paste carries no control character but newline and tab (U+0080 to U+009F are dropped too), so its text cannot end it early. A carriage return, alone or before a newline, counts as a newline. `paste_message` keeps newlines; `paste` turns each into a carriage return unless `keep_lf`.

### Input

`end_harness`, the paste and send operations wait on a program, so later requests of the connection may be answered first.

Each pane has one queue of input and one writer, so the bytes of two requests never interleave and a program that reads nothing holds up only its own pane. Input is written in the order the host read it; a paste or send is answered once written. A pane holds at most 64 requests and 4 MiB, the one being written included; the next is refused with `failed`. What the host types itself, answers to terminal queries and focus reports, has separate room for 64 entries and 64 KiB: past that it is dropped, and it never takes a request's room. `end_harness` and `kill_session` wait behind no input. A program that has ended or closed its input takes the request and does nothing. Any other failure to write to it is answered with `failed`.

`paste_message` writes the bracketed paste, waits about 400 ms counted from the end of that write, then writes the carriage return by itself, because a program can take an Enter that arrives with the paste as part of it. No other request's input goes in between; the host's answers to terminal queries and its focus reports do. The request is answered after the carriage return. Once the paste has started the carriage return follows, after a `cancel` or a lost connection too, so a client that stopped waiting cannot take the message back. A pane whose program ends during the wait gets no carriage return, and the request is answered at once. Each queued message adds its own wait.

`end_harness` sets the session option `stopped-by` to `reason`, and the pane option `stopped-how` to `closed` when the program ended within `grace_ms` of being asked to close, or to `terminated` when the host had to terminate it, a close that failed included. The option is there by the time the pane reads as dead. A program that ends by itself, `kill_pane` and `kill_session` leave none.

`{"op": "cancel", "request": 7}` says the client no longer waits for request 7. It has no `id` and no reply of its own. Input still waiting leaves the queue and is never written; input whose bytes have started goes on. Request 7 is still answered once. A `cancel` for an id the host does not hold is ignored. Losing the connection cancels its waiting input the same way.

## Shutdown

`{"id": 1, "op": "shutdown", "only_if_empty": true}` ends the host and every pane in it. The host answers first, then closes. With `only_if_empty` it stays, and answers `not_empty`, when it holds a session or has a start or a kill under way. It decides under the lock its starts take, and refuses every start after agreeing.

A client may send `shutdown` to a host below `minHostProtocol`, on the connection whose `hello` showed it to be outdated. A client that replaces or restarts a host then waits for the process that serves the pipe, which it asks Windows for, to exit.

## Events

After `subscribe` is answered, the host pushes messages that carry `event`. A client ignores an `event` it does not know. Of these, only `synced` carries an `id`; the `part` messages of a reply carry their request's. A host sends a session as it holds it (its options, and each pane with its own and its window's options), and the client derives rows and `Event`s from that.

| `event` | Meaning |
| --- | --- |
| `snapshot` | a snapshot begins |
| `change` | `sessions` as they now are, and the names `removed`. One write is one message, so a batch is never seen half done |
| `ready` | the snapshot is whole: drop any session it did not name |
| `lagged` | changes were dropped. A new snapshot follows |
| `synced` | the answer to `sync`, with its `id` |
| `part` | `data` (base64) is a slice of one message too big for a frame; join slices up to the one marked `last` |

A snapshot is `snapshot`, one `change` for each session, then `ready`.

`sync` returns after every change caused before it, by any connection, has been sent: `synced` is queued behind those changes. On a connection that has not subscribed it is answered as any request is.

The host never waits for a subscriber. It queues at most 256 messages and 8 MiB for one; past that it discards the queue, keeps the waiting `sync` ids, and sends `lagged` and a new snapshot on the same connection. A connection with 1,024 messages and calls still waiting in that queue is closed. Closing with `lagged`, as [ADR 0066](adr/0066-the-session-host-pipe-protocol-only-adds-operations.md) has it for a slow consumer, is for joins.

## Errors

An error reply carries `error` in place of a result:

```json
{"id": 7, "error": {"code": "unknown_op", "message": "this host does not know the operation"}}
```

A request the host cannot give an id to is refused without one.

| Code | Meaning | The client gives |
| --- | --- | --- |
| `no_session` | no session has that name | `ErrNoSession` |
| `pane_gone` | no such pane | `ErrPaneGone` |
| `pane_dead` | the pane's program has ended | `ErrPaneDead` |
| `session_exists` | the host already holds a session of that name | `ErrSessionExists` |
| `not_empty` | `shutdown` with `only_if_empty` found the host in use | `ErrHostNotEmpty` |
| `limit` | the request or its reply is too big; `message` only | `*LimitError` |
| `unknown_op` | the host does not know the operation | `ErrHostOutdated`, or `ErrNoShutdown` for `shutdown` |
| `bad_request` | the request is wrong | an error with the message |
| `failed` | the host could not do it | an error with the message |

A client treats a code it does not know as a plain error with its message. It strips control and format characters from a message and caps its length.

A lost connection, during the handshake or after it, is `ErrHostUnavailable`.

The client always bounds the handshake, and bounds a call whose context has no deadline: 10 seconds, plus `grace_ms` for `end_harness`. That one bound covers the whole call, the wait behind another call's dial included; a call whose bound ends in that wait is also `ErrHostUnavailable`. A host that does not answer is `ErrNoAnswer`; a handshake that fails this way closes the connection, is also `ErrHostUnavailable`, and the next call dials again.

## Joins

`join {pane}` turns a connection into one pane's stream. It has to be the first request after the handshake, and nothing else is asked of the connection afterwards: a `join` on a connection already in use gets `bad_request`, and whatever the client sends after a `join` is ignored. A client opens one connection for each join and leaves by closing it. A missing pane gets `pane_gone` and the connection stays usable for another request, though no longer for a join.

The host replies `{"id": 1}`, then sends:

1. A `screen` message, split into `part` messages when it is over a frame.
2. Output frames (`B`, stream id 1) and `size` messages, in the order they happened. The output starts exactly where the screen ends. When the screen was taken in the middle of a character or an escape sequence, the output starts with the part already read.

| `event` | Fields | Meaning |
| --- | --- | --- |
| `screen` | `screen`, `scrollback`, `cursor` (`x`, `y`, `visible`), `cols`, `rows`, `modes` (`alternate`, `application_cursor`, `bracketed_paste`, `mouse`, `focus`) | the pane as it stands. A false field may be left out |
| `size` | `cols`, `rows` | the pane was resized |
| `gone` | | the pane was removed. The host closes the connection |
| `lagged` | | the client read too slowly. The host closes the connection, and the client joins again |

`screen` and `scrollback` are rows with SGR styling joined by newlines, without the padding after each row's text. The host keeps 10,000 lines of scrollback and sends at most the last 2,000, and none in the alternate screen. `cursor.x` equals `cols` when the next character wraps.

A pane whose program has exited and which is kept can still be joined: it shows the last screen, and the join stays open.

The host reads a pane whether or not anyone keeps up. It queues at most 16 MiB of output for one join; past that it discards the queue and sends `lagged`. A client that has still not taken it 10 seconds later is disconnected.

While a pane has a join it counts as viewed:

- A pane that turned on focus reporting (`?1004`) is sent `ESC [ I` when its first viewer joins and `ESC [ O` when its last one leaves, or when it turns reporting on with no viewer.

The host answers the program's terminal queries, joined or not. A client that shows the output in a terminal must not send that terminal's own replies as input. The host never opens a path named in a pane's output.

A BEL sets the pane's `bell` option to a new value, which subscribers see as a `change`. In a window with a `crew-name` whose `harness` is `codex`, it also sets the pane's `reason` to `bell` and `state` to `needs_you`, unless the state is already `needs_you` or `idle`.

## Adding to the protocol

- Requests and replies gain optional fields, and readers ignore fields they do not know.
- An operation never changes meaning: a new meaning takes a new name.
- Error codes are only added.
- A new operation, or an optional field that changes behavior, added after the first release that ships a host bumps `protocol`; what was added before it, `shutdown` included, is protocol 1. For an operation added after protocol 1, the server records which protocol introduced it: `set_options_if` is protocol 2. It is below `minHostProtocol`, so an older host is never asked for it.
