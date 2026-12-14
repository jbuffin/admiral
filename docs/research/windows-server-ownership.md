# How Copilot's --ui-server and Codex's app-server listen on Windows, and how Admiral can check their owner

Research for [#1437](https://github.com/jbuffin/admiral/issues/1437), under the harness questions map [#1372](https://github.com/jbuffin/admiral/issues/1372). It feeds the Windows port's answer paths for [ADR 0072](../adr/0072-admiral-answers-copilot-prompts-through-its-ui-server.md) and [ADR 0073](../adr/0073-admiral-answers-codex-prompts-over-its-app-server.md). This note lists what each harness does and what Windows offers; it does not pick a design.

Versions: GitHub Copilot CLI 1.0.126 (its `win32-arm64` package was read as well as the macOS one), codex-cli 0.175.0 on this Mac, and the openai/codex source at commit `e238de1b` (2026-12-08). "Observed" means a probe was run on this Mac. The Windows 11 VM could not be reached (SSH timed out), so nothing here was run on Windows.

## Short answer

- **Copilot `--ui-server` listens on loopback TCP on Windows too.** It is the same native runtime on every platform. It binds `127.0.0.1:<--port>`, and it has no named-pipe or AF_UNIX option for this server. Its connection token doesn't cover `--ui-server`.
- **Codex's app-server on Windows listens on a real AF_UNIX socket** for `--listen unix://PATH`. It uses the `uds_windows` crate, and `codex --remote unix://PATH` connects to it the same way. `ws://IP:PORT` is the only other transport. Codex puts the socket in a directory that only the current user can open, and refuses a directory with any other ACL.
- **Windows can tell Admiral which process is at the other end of either kind of connection, without elevation:**
  - **AF_UNIX:** `WSAIoctl(SIO_AF_UNIX_GETPEERPID)` on Admiral's connected socket returns the server's PID. It is the Windows counterpart of `LOCAL_PEERPID` and `SO_PEERCRED`, and Codex already uses it for its own client.
  - **Loopback TCP:** `GetExtendedTcpTable` with `TCP_TABLE_OWNER_PID_*` gives the owning PID of every listener and connection. Matching the server end of Admiral's own connection (local `127.0.0.1:<port>`, remote Admiral's ephemeral port) names the process that accepted it. That works like a peer PID and avoids the race between "check the listener" and "connect".
- **The named-pipe calls (`GetNamedPipeClientProcessId` and `GetNamedPipeServerProcessId`) don't apply here**, because neither harness serves these protocols over a named pipe.
- **The "is it the pane's descendant" half has to be rebuilt for Windows.** Parent PIDs come from a Toolhelp snapshot. Windows reuses PIDs, so each parent link should also check that the parent started before the child.

## 1. Copilot `--ui-server`

### How it listens

- **The `--ui-server` option is handled by Copilot's native runtime.** The flag is hidden from `copilot --help`. Its help text lives in `prebuilds/<platform>/cli-native.node`, and the Windows build has the same strings as the macOS one: "Enable TUI with embedded JSON-RPC server", and for `--host`, "Host address to bind server to (default: 127.0.0.1)… a non-loopback host (for example 0.0.0.0) requires COPILOT_CONNECTION_TOKEN to be set to a non-empty value, or the server refuses to start." Source: `github-copilot-1.0.126-win32-arm64.tgz` from the [v1.0.126 release](https://github.com/github/copilot-cli/releases/tag/v1.0.126), `package/prebuilds/win32-arm64/cli-native.node`.
- **The server is TCP.** The SDK that ships in the package (`copilot-sdk/types.d.ts`) describes connecting to a running runtime as `TcpRuntimeConnection`, "Connects to an already-running runtime over plaintext TCP". Its other options are a spawned child over stdio or an in-process runtime over FFI. None of them is a pipe or a socket path.
- **The Windows build uses named pipes only for internal channels.** The `\\.\pipe\` names in the Windows binaries are `copilot-command-`, `copilot-askpass-`, `copilot-taskbar-` and `copilot-voice-`. None of them is the JSON-RPC server.
- **Observed on macOS:** `copilot --ui-server --port 47311` listens on `127.0.0.1:47311` (IPv4 only), owned by the `copilot` process.
- **Conclusion:** on Windows, Admiral's Copilot client connects to `127.0.0.1:<port>` exactly as it does on macOS, and the ownership check has to work on loopback TCP.

### Copilot's connection token doesn't help

- The runtime supports a shared-secret token, which a client sends as `token` in the first `connect` call. The SDK sets it in `COPILOT_CONNECTION_TOKEN` for a runtime it spawns (`copilot-sdk/index.js`, `verifyProtocolVersion` and the spawn environment).
- **Observed:** `COPILOT_CONNECTION_TOKEN=… copilot --ui-server --port N` accepts a `connect` with no token (`{"ok":true,"protocolVersion":4,"version":"1.0.126"}`). It answers any token with `AUTHENTICATION_NOT_CONFIGURED`. `--connection-token` is not a flag in this mode either ("unexpected argument"). So `--ui-server` has no auth on any platform.
- Even where it applies, a token proves the client to the server. Admiral's risk is the other direction: a foreign process holding the port and answering for a session it doesn't own (ADR 0030, ADR 0072). Only a check on the server's process covers that.

## 2. Codex app-server

### How it listens

- **Transports.** `codex app-server --listen` accepts `stdio://` (the default), `unix://`, `unix://PATH`, `ws://IP:PORT` and `off`. Sources: `codex app-server --help` and `AppServerTransport::from_listen_url` in [`codex-rs/app-server-transport/src/transport/mod.rs`](https://github.com/openai/codex/blob/e238de1bcd1053af0d24da373a37391f5dd4df63/codex-rs/app-server-transport/src/transport/mod.rs). None of them is gated by platform. A bare `unix://` uses `$CODEX_HOME/app-server-control/…`.
- **`unix://` on Windows is AF_UNIX.** In [`codex-rs/uds/src/lib.rs`](https://github.com/openai/codex/blob/e238de1bcd1053af0d24da373a37391f5dd4df63/codex-rs/uds/src/lib.rs), the `#[cfg(windows)]` platform binds and connects with `uds_windows::UnixListener` and `uds_windows::UnixStream`. It is not a named pipe.
- **The same socket carries WebSocket frames.** As on Unix, the control socket upgrades each connection to WebSocket (`run_control_socket_acceptor` in `transport/unix_socket.rs`). Admiral's client already speaks this.
- **The TUI's `--remote` accepts `unix://PATH` on every platform** ("Accepted forms: `ws://host:port`, `wss://host:port`, `unix://`, or `unix://PATH`", in [`codex-rs/cli/src/main.rs`](https://github.com/openai/codex/blob/e238de1bcd1053af0d24da373a37391f5dd4df63/codex-rs/cli/src/main.rs)). So ADR 0030's wrapper (`codex app-server --listen unix://…` as a child, then `codex --remote unix://…`) carries over to Windows unchanged.

### Windows rules for the socket directory

From [`bind_private_daemon_socket`](https://github.com/openai/codex/blob/e238de1bcd1053af0d24da373a37391f5dd4df63/codex-rs/app-server-transport/src/transport/unix_socket.rs), [`windows_security.rs`](https://github.com/openai/codex/blob/e238de1bcd1053af0d24da373a37391f5dd4df63/codex-rs/uds/src/windows_security.rs) and [`windows_socket_validation.rs`](https://github.com/openai/codex/blob/e238de1bcd1053af0d24da373a37391f5dd4df63/codex-rs/uds/src/windows_socket_validation.rs), added in [openai/codex#42326](https://github.com/openai/codex/pull/42326) (September 2026):

- **Codex creates the socket's parent directory** with the descriptor `O:<user SID>D:P(A;OICI;FA;;;<user SID>)`: owned by the user, protected, with one inheritable full-access entry for the user.
- **Codex rejects an existing directory** unless its owner and DACL match that descriptor exactly and it is not a reparse point. "Reject unsafe existing directories instead of repairing them."
- **Admiral should let Codex create the directory,** or create it with exactly that descriptor. A directory made with default inherited ACLs will make the server fail to start.
- **There is no alias symlink on Windows.** The path Admiral passes is the socket's real path. Today's Unix layout, where the advertised path is a symlink to `/tmp/codex-daemon-<uid>/…`, doesn't exist on Windows.
- **The path has a length limit.** AF_UNIX's `sun_path` is `UNIX_PATH_MAX` 108 bytes on Windows (`afunix.h`; [GLib's fallback copy](https://github.com/GNOME/glib/blob/main/gio/giowin32-afunix.h)). A short per-user directory such as `%LOCALAPPDATA%\admiral\c\<short-hash>.sock` fits.
- **AF_UNIX needs Windows 10 build 17063 or later,** stream sockets only, with no ancillary data such as `SCM_CREDENTIALS` ([Microsoft: AF_UNIX comes to Windows](https://devblogs.microsoft.com/commandline/af_unix-comes-to-windows/)).

### Codex already checks its peer on Windows

[`codex-rs/uds/src/windows_peer.rs`](https://github.com/openai/codex/blob/e238de1bcd1053af0d24da373a37391f5dd4df63/codex-rs/uds/src/windows_peer.rs) ("The socket's kernel-reported PID, rather than a PID file, identifies the token"):

1. **Gets the peer's PID:** `WSAIoctl(socket, SIO_AF_UNIX_GETPEERPID, …)` into a `u32`.
2. **Treats a PID of 0 as unknown.** "Older Windows versions can return a valid PID with zero bytes reported", which is [microsoft/WSL#4676](https://github.com/microsoft/WSL/issues/4676). GLib notes the same bug ([`gio/gsocket.c`](https://github.com/GNOME/glib/blob/main/gio/gsocket.c)). Read the PID itself and ignore the byte count.
3. **Checks the peer's account:** `OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION)` and `OpenProcessToken`, then requires the same user SID as the caller and neither token elevated.

The Codex TUI runs this check only when it finds the default daemon socket on its own (`SocketPeerPolicy::NonElevatedCurrentUser` in `app-server-remote-client/src/remote.rs`). An explicit `--remote unix://PATH` skips it. Admiral would run the same call from its own client, then add ADR 0073's "pane's process or a descendant" test.

### The `ws://` alternative

`ws://IP:PORT` is loopback TCP, with the same ownership check as Copilot (section 3). Codex refuses a non-loopback WebSocket listener without auth, and offers `--ws-auth capability-token` with `--ws-token-file` or `--ws-token-sha256`. The TUI then sends `--remote-auth-token-env` (source: `websocket.rs`, `websocket-auth/src/lib.rs`, `cli/src/main.rs`). As with Copilot, that token authenticates the client, not the server, so it doesn't replace the owner check. There's no reason to move Codex off `unix://` on Windows.

## 3. What Windows offers to name the peer process

| Need | Windows call | Notes |
| --- | --- | --- |
| PID at the other end of an AF_UNIX connection | `WSAIoctl` with `SIO_AF_UNIX_GETPEERPID` = `_WSAIOR(IOC_VENDOR, 256)` = `0x58000100` | Defined in `afunix.h` ([mingw-w64 copy](https://mingw.googlesource.com/mingw-w64/+/refs/heads/v14.x/mingw-w64-headers/include/afunix.h)). It has no page on Microsoft Learn: the [Winsock IOCTLs](https://learn.microsoft.com/en-us/windows/win32/winsock/winsock-ioctls) list doesn't include it, but Codex and GLib both rely on it. The byte count can come back 0 (WSL#4676). |
| PID that owns a loopback TCP listener or connection | [`GetExtendedTcpTable`](https://learn.microsoft.com/en-us/windows/win32/api/iphlpapi/nf-iphlpapi-getextendedtcptable) with `AF_INET` and `TCP_TABLE_OWNER_PID_LISTENER`, `_CONNECTIONS` or `_ALL` | Rows are [`MIB_TCPROW_OWNER_PID`](https://learn.microsoft.com/en-us/windows/win32/api/tcpmib/ns-tcpmib-mib_tcprow_owner_pid). `dwOwningPid` is "the PID of the process that issued a context bind for this TCP connection". Ports are in network byte order. Use `AF_INET6` with `MIB_TCP6ROW_OWNER_PID` for `::1`. Copilot binds IPv4 `127.0.0.1`. |
| Named-pipe peer | [`GetNamedPipeClientProcessId`](https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-getnamedpipeclientprocessid), [`GetNamedPipeServerProcessId`](https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-getnamedpipeserverprocessid) | Not used: neither server listens on a pipe. Relevant only to Admiral's own host pipe in [windows-and-native-apps.md](windows-and-native-apps.md). |
| Parent of a PID, for the descendant test | `CreateToolhelp32Snapshot` with [`PROCESSENTRY32`](https://learn.microsoft.com/en-us/windows/win32/api/tlhelp32/ns-tlhelp32-processentry32)`.th32ParentProcessID`, "the process that created this process" | Windows reuses PIDs, and a parent can exit before its child, so a recorded parent PID can name an unrelated newer process. Compare `GetProcessTimes` creation times along the chain: a real parent was created before its child. |

### For loopback TCP, check the connection, not just the listener

Today's macOS check (`listenerBelongsTo` in `internal/shipconv/uiserver.go`) asks `lsof` who listens on the port, then connects. On Windows, `GetExtendedTcpTable(TCP_TABLE_OWNER_PID_CONNECTIONS)` after `connect` returns two `ESTABLISHED` rows for Admiral's connection:

- **Admiral's end:** local is Admiral's ephemeral port, and the owner is Admiral.
- **The server's end:** local is `127.0.0.1:<port>`, remote is Admiral's ephemeral port, and the owner is the server.

The second row's `dwOwningPid` is the process that accepted this exact connection. That is as strong as a peer-PID call and leaves no window between check and connect. The listener-table check still works as a cheap pre-check before connecting.

### Calling these from Go

- **Go's `net` package dials `unix` on Windows 10 and later** ([golang/go#26072](https://github.com/golang/go/issues/26072)). `(*net.UnixConn).SyscallConn().Control` exposes the socket handle for `windows.WSAIoctl` (present in `golang.org/x/sys/windows`). `x/sys/windows` has no `SIO_AF_UNIX_GETPEERPID` constant, so Admiral would define `0x58000100` itself.
- **`x/sys/windows` doesn't wrap `GetExtendedTcpTable`.** It needs `windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")` and a small row decoder.
- **Toolhelp32 is wrapped** (`CreateToolhelp32Snapshot`, `Process32First`, `Process32Next`), and so are `OpenProcess` and `GetProcessTimes`. None of these calls needs elevation for the user's own processes. That should be confirmed on the VM, along with `SIO_AF_UNIX_GETPEERPID` on Windows 11 arm64.

## 4. What this means for the Windows port

- **Copilot:** keep the loopback port. Replace `lsof` and `ps` with `GetExtendedTcpTable`, ideally on the server end of the connected socket, and with a Toolhelp descendant walk that checks creation times. The port's lack of auth stays the accepted risk from ADR 0030 and ADR 0072.
- **Codex:** keep `unix://PATH`. Replace `LOCAL_PEERPID` and `SO_PEERCRED` with `SIO_AF_UNIX_GETPEERPID`, treat PID 0 as "can't tell" (the client reads but never answers, as ADR 0073 says), and run the same descendant walk. Checking the same user and no elevation, as Codex does, is cheap and could be added.
- **Codex's socket directory is a new rule on Windows.** Codex must create it, or Admiral must create it with Codex's exact protected user-only DACL. The path has to fit in 108 bytes. The `/tmp/admiral-<uid>` directory with mode 0700 from ADR 0030 has no Windows meaning.
- **"The pane's process" depends on the Windows session host,** which is still undecided (windows-and-native-apps.md §2). The host must report the PID of the process it started in the ConPTY. Copilot's `copilot.exe` launcher may run the runtime as a child process, so the descendant walk must allow more than one hop, as it does today.

## Not verified

- No probe ran on Windows (the VM was unreachable). Still to check there:
  - Copilot `--ui-server` binds `127.0.0.1` and the listener's `dwOwningPid` is a descendant of the pane's process.
  - `SIO_AF_UNIX_GETPEERPID` returns the app-server's PID on Windows 11 arm64.
  - Codex accepts the socket directory Admiral chooses.
  - None of the calls needs elevation.
