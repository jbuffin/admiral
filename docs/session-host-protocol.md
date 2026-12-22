# Session host protocol

The messages between the session host process and what connects to it: the server, the CLI and `admiral hook`. The decision and its reasons are [ADR 0066](adr/0066-the-session-host-pipe-protocol-only-adds-operations.md). The framing is in `internal/sessionhost/pipeproto`, the client in `internal/sessionhost/pipe_client.go` and the host in `internal/conptyhost`.

The protocol number is **1**. It has the frames, `hello` and the error replies below. Sessions, panes, options, events and joins are added later. Nothing in Admiral connects to a host yet.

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

- `id` is a JSON number (a non-negative integer) that the client chooses and never uses twice on one connection.
- Several requests may be in flight, and replies may come in any order.
- An operation's own fields sit flat beside `id` and `op`, in requests and replies. `id`, `op` and `error` are reserved: no operation may use one of them for a field.
- A reply for an id the client no longer waits for is dropped.

This protocol has no operations besides `hello`, which is sent once.

## Errors

An error reply carries `error` in place of a result:

```json
{"id": 7, "error": {"code": "unknown_op", "message": "this host does not know the operation"}}
```

A request the host cannot give an id to is refused without one.

| Code | Meaning | The client gives | Sent by a protocol 1 host |
| --- | --- | --- | --- |
| `no_session` | no session has that name | `ErrNoSession` | no |
| `pane_gone` | no such pane | `ErrPaneGone` | no |
| `pane_dead` | the pane's program has ended | `ErrPaneDead` | no |
| `limit` | the request is too big to apply; `message` only | `*LimitError` | no |
| `unknown_op` | the host does not know the operation | `ErrHostOutdated` | yes |
| `bad_request` | the request is wrong | an error with the message | yes |
| `session_exists` | reserved for a session name the host already holds | not yet mapped | no |

A client treats a code it does not know as a plain error with its message.

A lost connection, during the handshake or after it, is `ErrHostUnavailable`.

## Adding to the protocol

- Requests and replies gain optional fields, and readers ignore fields they do not know.
- An operation never changes meaning: a new meaning takes a new name.
- Error codes are only added.
- A new operation, or an optional field that changes behavior, bumps `protocol`. The server records which protocol introduced each operation it uses.
