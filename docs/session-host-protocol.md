# Session host protocol

The messages between the session host process and what connects to it: the server, the CLI and `admiral hook`. The decision and its reasons are [ADR 0066](adr/0066-the-session-host-pipe-protocol-only-adds-operations.md). The frames and message shapes are in `internal/sessionhost/pipeproto`, the client in `internal/sessionhost/pipe_*.go` and the host in `internal/conptyhost`.

The protocol number is **1**. It has sessions, panes, options and events. Joins are added later. Nothing in Admiral connects to a host yet.

A host outlives the server that started it, and its upgrades, so what is written here binds every later Admiral. The protocol only grows.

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
{"op": "hello", "protocol": 1, "version": "1.2.3"}
```

and the host answers:

```json
{"op": "hello", "protocol": 1, "version": "1.2.3", "pid": 4242}
```

Neither carries an `id`. `version` is the sender's Admiral version and `pid` the host's process. A host answers a request sent before `hello` with `bad_request` and closes the connection.

`protocol` is one integer, bumped whenever an operation, or an optional field that changes behavior, is added. The server keeps `minHostProtocol`, today 1. A host below it is outdated (`ErrHostOutdated`). The minimum rises only when a server can no longer launch or watch ships through an older host. A host newer than the server is fine.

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
- An operation's own fields sit flat beside `id` and `op`, in requests and replies. `id`, `op`, `error` and `event` are reserved: no operation may use one of them for a field.
- A successful reply has no `error` field, not even `null`.
- A reply for an id the client no longer waits for is dropped, and so is a message with neither an `id` nor an `event`.
- A second `hello` gets `bad_request`.
- A request that is canceled or loses its connection may still have been applied.
- A request over a frame fails in the client as a `*LimitError`. A reply over a frame is replaced by a `limit` error for that `id`.

## Operations

A host is one server: every pane id is `%N@host`, `N` counts up and is never reused, and `host` is the socket of every row and event. Fields are omitted when empty. A target is `session`, or `pane` for one pane.

| `op` | Request fields | Reply fields |
| --- | --- | --- |
| `set_options` | target, `options` | |
| `set_pane_batches` | `batches`: each `pane`, `options`, `crew_only` | |
| `read_option`, `read_options` | target, `name` or `names` | `value` or `values` |
| `read_own_option` | `pane`, `name` | `value` |
| `read_session_option`, `read_session_env` | `session`, `name` | `value` |
| `read_pane_session` | `pane` | `pane_session` |
| `read_live_panes` | | `live_panes` |
| `read_pane_start_command`, `read_pane_pid` | `pane` | `value` or `pid` |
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
| `cancel` | `request`; no `id` | none |

An option is `name` with `value`, `if_unset` or `unset`; names have no `@admiral-` prefix. The nested shapes are the types in `pipeproto/wire.go`.

`start_session` takes `spec.fleet` and starts the session on this host all the same, because one server holds every fleet. A `spec.env` value over 15,000 bytes with its name is a `limit` error and starts nothing. A pane's environment is what the request carries, plus the session's `env` for `start_pane`, and `ADMIRAL_PANE`: nothing is taken from the host's own. `ADMIRAL_PANE` is the new pane's `%N`, with no `@host`, over any value the request carried; the session's stored `env` does not hold it. Options given to `start_session` or `start_pane` are checked as `set_options` checks them, before anything starts.

`read_pane_start_command`, and a live pane's start command, give the arguments as one line: an argument that is empty or holds anything but ASCII letters, digits and `-_./:=@%+,` is single-quoted, and `'` is written `'"'"'`, so splitting the line as a shell does gives the same arguments back, a Windows path included.

A paste carries no control character but newline and tab (U+0080 to U+009F are dropped too), so its text cannot end it early. `paste_message` keeps newlines; `paste` turns each into a carriage return unless `keep_lf`.

### Input

`end_harness`, the paste and send operations wait on a program, so later requests of the connection may be answered first.

Each pane has one queue of input and one writer, so the bytes of two requests never interleave and a program that reads nothing holds up only its own pane. Input is written in the order the host read it; a paste or send is answered once written. A pane holds at most 64 requests and 4 MiB, the one being written included; the next is refused with `failed`. `end_harness` and `kill_session` wait in no queue. A program that has ended or closed its input takes the request and does nothing.

`{"op": "cancel", "request": 7}` says the client no longer waits for request 7. It has no `id` and no reply of its own. Input still waiting leaves the queue and is never written; input whose bytes have started goes on. Request 7 is still answered once. A `cancel` for an id the host does not hold is ignored. Losing the connection cancels its waiting input the same way.

## Events

After `subscribe` is answered, the host pushes messages that carry `event`. A client ignores an `event` it does not know. None but `synced` carries an `id`. A host sends a session as it holds it (its options, and each pane with its own and its window's options), and the client derives rows and `Event`s from that.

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
| `limit` | the request or its reply is too big; `message` only | `*LimitError` |
| `unknown_op` | the host does not know the operation | `ErrHostOutdated` |
| `bad_request` | the request is wrong | an error with the message |
| `failed` | the host could not do it | an error with the message |

A client treats a code it does not know as a plain error with its message. It strips control and format characters from a message and caps its length.

A lost connection, during the handshake or after it, is `ErrHostUnavailable`.

The client always bounds the handshake, and bounds a call whose context has no deadline: 10 seconds, plus `grace_ms` for `end_harness`. A host that does not answer is `ErrNoAnswer`; a handshake that fails this way closes the connection, is also `ErrHostUnavailable`, and the next call dials again.

## Adding to the protocol

- Requests and replies gain optional fields, and readers ignore fields they do not know.
- An operation never changes meaning: a new meaning takes a new name.
- Error codes are only added.
- A new operation, or an optional field that changes behavior, bumps `protocol`. For an operation added after protocol 1, the server records which protocol introduced it.
