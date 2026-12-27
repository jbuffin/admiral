# 72. Admiral answers Copilot prompts through its --ui-server

Status: accepted. Amends [ADR 0030](0030-ship-conversations-come-from-a-first-party-adapter-per-harness.md) (Copilot's client may reply) and [ADR 0029](0029-the-bridge-answers-simple-prompts-by-sending-the-harness-keys.md) (keys become Copilot's fallback, not its only path). Amended by [ADR 0084](0084-copilot-runs-no-ui-server-on-windows.md): no `--ui-server` on Windows.

## Context

ADR 0030 attached a Copilot client to the ship's `--ui-server` that "has no code to reply to the server, so it can never answer for the engineer". Admiral answers Copilot by sending keys (ADR 0029), and keys can pick only one option from one list. Copilot sends every `ask_user` question as a form, and 46% of recent Copilot questions had several fields, so they were left to the terminal ([#1372](https://github.com/jbuffin/admiral/issues/1372)).

[#1373](https://github.com/jbuffin/admiral/issues/1373) found that on Copilot 1.0.124 a second client on the port can answer questions, forms and permissions. It uses `session.ui.handlePendingElicitation` and `session.permissions.handlePendingPermissionRequest`. The TUI drops its dialog and moves on, and a second answer returns `success: false`. [#1391](https://github.com/jbuffin/admiral/issues/1391) decided to use these calls.

## Decision

**Admiral's Copilot client answers through the `--ui-server`, but only with an answer the engineer chose in Admiral, and only after the port-ownership check passes. Keys stay the fallback for what keys can do, and the terminal stays the fallback for the rest.**

- **Only the engineer's answer.** The client never answers on its own. It sends nothing for an item the engineer dismisses or snoozes, or for a ship that stops. It never sends `decline` or `cancel`, because Copilot tells the model that a `decline` means "the user is not available… work autonomously".
- **Port ownership first.** ADR 0030 attaches only when the listener is the pane's process or one of its descendants. That check must hold before any answer is sent. The port's lack of auth stays an accepted risk.
  - **On Windows** the owner is the process that accepted Admiral's own connection: after connecting, the `GetExtendedTcpTable` row whose local end is `127.0.0.1:<port>` and whose remote end is Admiral's ephemeral port. A check of the listener before connecting is only a shortcut. The descendant walk uses Toolhelp parent PIDs and accepts a link only when the parent was created before the child, because Windows reuses PIDs. The pane's process must match by PID and creation time. A PID of 0, no matching row, a process Admiral can't open or a broken chain is "can't tell": the client reads but never answers. There is no same-user or elevation check, because the descendant walk is the stronger test ([#1439](https://github.com/jbuffin/admiral/issues/1439)).
- **Two paths.** When the server is attached and the item has a handle, Admiral answers through the server, and the keys path is never used for that item. Without a server (a taken port, a Copilot without `--ui-server`, or no handle), a single-choice question or a permission goes by keys as in ADR 0029. A form with several fields goes to the terminal, because `events.jsonl` has no `requestId` to answer with.
- **A capability check, not a version gate.** The methods are `@experimental`. If a call fails with method-not-found or any error other than "already answered", the item falls back to keys or the terminal and says why. Admiral keeps no minimum Copilot version for this.
- **Hooks keep the state** (ADR 0007). The `notification` hook still says the ship needs the engineer. The server only adds the answer handle (`requestId`, the form's schema and the permission's details), matched to the item by `toolCallId`. On attach, or after an Admiral restart, `session.ui.snapshot` and `session.permissions.pendingRequests` recover open handles.
- **Racing the terminal.** An `elicitation.completed` or `permission.completed` for the item's `requestId` clears it. If Admiral's answer loses the race (`success: false`), the item shows "Answered in the terminal" and Admiral sends nothing more.
- **Permissions.** Admiral offers **Allow once** and **Reject**, with optional feedback text. It never offers approve-for-session, because allow rules come only through Admiral's proposals ([#803](https://github.com/jbuffin/admiral/issues/803)).
- **The permission mode is left alone.** Admiral never calls `session.permissions.setMode`. It answers only the prompts that reach the engineer, not the ones Assisted Permissions settles itself.
- **Scope.** This covers elicitations and permissions. The older `user_input.requested` is answered through `handlePendingUserInput` if it appears. Exit-plan-mode requests stay with keys or the terminal.

## Considered options

- **Answer through the server, with keys as the fallback** (chosen). It is the only route that answers forms and typed text from Admiral.
- **Keep the observe-only client, and extend keys to forms.** Key sequences for a multi-field form are brittle, change with each TUI release, and can land as text.
- **Change the ship to manual permissions so that every prompt reaches Admiral.** That would override the reviewer, which settles most prompts (543 of 590 in December).

## Consequences

- An answer from Admiral applies, but Copilot doesn't record it as the person's own decision (`decisionContext`, `human_response`), because Admiral's connection isn't the session's owning one. Accepted: Admiral's permission log records that the engineer answered through Admiral.
- The no-auth port now carries answers as well as reads, which raises the stakes of ADR 0030's accepted risk. The ownership check is what holds it.
- Codex's app-server client keeps ADR 0030's observe-only rule until its own decision is made ([#1372](https://github.com/jbuffin/admiral/issues/1372)).
- Windows is decided (the Windows bullet under port ownership) and is confirmed on Windows once the port runs ships.
