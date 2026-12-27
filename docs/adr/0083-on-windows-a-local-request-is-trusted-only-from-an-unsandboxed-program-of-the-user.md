# 83. On Windows a local request is trusted only from an unsandboxed program of the user

Status: accepted. On Windows it narrows what [ADR 0071](0071-a-ship-sends-admiralbot-a-message-that-is-only-data.md) calls trusted loopback, what [ADR 0031](0031-remote-access-goes-through-tailscale-serve.md) counts as local and what [ADR 0032](0032-devices-pair-for-their-own-tokens-and-the-api-is-versioned.md) lets in from loopback with no token, and it adds a risk to [ADR 0074](0074-a-fleet-can-accept-the-risks-of-a-harness.md)'s lists.

## Context

Admiral gives a request from this computer everything without a token: it reads every ship, changes state, mints pairing codes and gets the page that holds the merge token. That rests on whoever reaches loopback being the engineer. On Windows, Codex runs a ship's commands in a sandbox of its own, as another account or with a restricted token, and those commands can still reach loopback. So a sandboxed command could control Admiral, and nothing in Admiral stopped it.

## Decision

**On Windows, a loopback request with no proxy header is local only when Admiral found the program holding the client's end of the connection and that program is the user's own, unsandboxed one.** That is: the same user as Admiral's, no restricting SIDs, not in an AppContainer, and at least medium integrity. An elevated program of the same user passes when Admiral can open it. A process made after the connection is not its holder: Windows reuses the id of one that has exited, so Admiral compares the process's creation time with the connection's. macOS and Linux are unchanged.

- **Anything else is what an unpaired device on the LAN is:** `401`, the pairing page, and no merge token in the page. A lookup that can't tell refuses that request and is asked again at the next one; a program Admiral may not open is refused for that connection.
- **It can still pair,** with a code from `admiral pair` or from a trusted browser. A device paired over the LAN or this way works on both.
- **One lookup a connection,** made only for a request that would otherwise be local. Proxied requests are never looked up, so Tailscale behaves as before.
- **`admiral` commands say so.** On a `401` they say Admiral likely doesn't trust the program, to try again, and in a Codex ship to approve the command to run outside the sandbox.
- **The fleet accepts what is left.** Codex on Windows carries the risk `codex-reads-home`: its sandbox can read Admiral's home.

## Considered options

- **Judge the program at the other end** (chosen). No client changes: the browser, the CLI and hooks keep working without a credential.
- **A credential for local clients.** A sandbox that can read the home can read the credential, and every client would have to hold one.
- **Keep the home from the sandbox.** Codex grants its sandbox accounts read access to it; taking that away is Codex's to do, and Admiral does not fight its access lists.
- **Ask for pairing on every local request.** It would cost the engineer a pairing for every browser to stop one kind of program.

## Consequences

- It does not stop a command the engineer approves to run outside the sandbox, a harness that has no sandbox or has it off, a program of the same user that proxies a sandboxed one's requests to Admiral, or what the readable home gives away.
- `admiral` commands in Codex's unelevated sandbox are refused until approved, as they already mostly are in the elevated one. A Codex ship on autopilot has nobody to approve them.
- A sandboxed program that needs to reach Admiral on purpose pairs as a device, and is listed and revocable like one.
