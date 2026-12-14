# 73. Admiral answers Codex prompts over its app-server

Status: accepted. Amends [ADR 0030](0030-ship-conversations-come-from-a-first-party-adapter-per-harness.md) (Codex's client may reply) and [ADR 0029](0029-the-bridge-answers-simple-prompts-by-sending-the-harness-keys.md) (keys become Codex's fallback, not its only path). Follows [ADR 0072](0072-admiral-answers-copilot-prompts-through-its-ui-server.md), which made the same change for Copilot.

Amended: Codex's MCP tool-call approvals are answered over the server too ([#1438](https://github.com/jbuffin/admiral/issues/1438)).

## Context

ADR 0030 attached an observing client to each Codex ship's app-server that "registers no handlers and never answers over the protocol". Admiral answers Codex by sending keys, and keys can answer only one single-choice question or a plain command or patch approval. Codex ships now ask with `request_user_input` ([#1392](https://github.com/jbuffin/admiral/issues/1392)), which can hold up to three questions with Other text, and Codex has no whole-call key plan ([#1389](https://github.com/jbuffin/admiral/issues/1389)).

[#1389](https://github.com/jbuffin/admiral/issues/1389) found that `item/tool/requestUserInput` reaches every client on the thread, that the first reply wins, and that `serverRequest/resolved` then reaches every client and moves the TUI on. [#1429](https://github.com/jbuffin/admiral/issues/1429) decided to answer over the app-server under ADR 0072's rules, and decided what differs on Codex.

## Decision

**Admiral's Codex client answers questions and approvals over the ship's app-server, under ADR 0072's rules: only with an answer the engineer chose in Admiral, the server first, then keys, then the terminal, and a capability check instead of a version gate.** What differs on Codex:

- **The socket's owner is checked by its peer process.** The socket has no auth. ADR 0030's checks stay: the start command names the socket, which resolves into Codex's own socket directory and is a socket of this user's. Before it answers, Admiral also checks that the process at the other end of the socket (`LOCAL_PEERPID` on macOS, `SO_PEERCRED` on Linux) is the pane's process or one of its descendants. If the check fails or can't tell, the client still reads but never answers, and the item falls back to keys.
- **Approvals: Allow once and Reject.** Allow once sends `accept`. Reject sends `decline`: Codex tells the model it was refused and the turn goes on. Reject with feedback text sends `cancel`, which interrupts the turn, then sends the text as the next prompt, as Codex's own "No, and tell Codex what to do differently" does. Admiral never offers `acceptForSession`, `acceptWithExecpolicyAmendment` or `applyNetworkPolicyAmendment`, because allow rules come only through Admiral's proposals ([#803](https://github.com/jbuffin/admiral/issues/803)). Codex's `decline` is a plain "no", unlike the Copilot `decline` that ADR 0072 rules out, which tells the model the person is unavailable.
- **Questions are never sent empty.** Empty answers are what an expired question returns, and the model reads them as "the engineer wasn't reached" ([#1392](https://github.com/jbuffin/admiral/issues/1392)). That is Codex's version of ADR 0072's "never decline".
- **Which approvals go over the server.** Every command and file-change approval, including a script's subcommand (`approvalId`) and write access to a root (`grantRoot`), which keys can't answer because their menus differ. Also every MCP tool-call approval: an `mcpServer/elicitation/request` whose `_meta.codex_approval_kind` is `mcp_tool_call`, which ships raise on connector writes ([#1436](https://github.com/jbuffin/admiral/issues/1436)). Its card names the connector, the tool and its parameters. Allow once sends `accept` with no `content` or `_meta`, Reject sends `decline` (Codex's TUI has no Deny there, but the model hears a plain "no" and the turn goes on), and Reject with feedback sends `cancel` and then the text as the next prompt. Admiral never sends `_meta.persist`, because remembering writes Codex's own config. Allow rules never cover an MCP tool call, as on Claude and Copilot: the never list can't judge what the tool does, so none is proposed and none answers a running ship. Every other elicitation (a server's own form, a URL, a connector sign-in) and `permissions/requestApproval` stay in the terminal, and the card names the server and its message instead of showing a bare "needs you".
- **Fallback.** When the client can't complete `initialize` or `thread/resume`, or the ownership check doesn't pass, keys answer a single-choice question and a plain command or patch approval as in ADR 0029, and everything else shows "answer in the terminal". An MCP tool-call approval gets no keys: in its box Esc cancels the turn, so it shows read-only with the call named. There is no Codex whole-call key plan.
- **Racing the TUI.** A `serverRequest/resolved` for the item's request clears it. If Admiral's reply loses the race, the item shows "Answered in the terminal" and Admiral sends nothing more. The TUI's 120 s question countdown is still stopped with a key press when a question arrives ([#1392](https://github.com/jbuffin/admiral/issues/1392)), because answering over the server doesn't stop the TUI's timer.
- **Crew boats follow ships.** Once a Codex crew boat runs behind an app-server ([#1382](https://github.com/jbuffin/admiral/issues/1382)), its questions and approvals are answered by the same rules, with no boat-only behavior.

## Considered options

- **Answer over the app-server, with keys as the fallback** (chosen). It is the only route that answers several questions and Other text from Admiral, and it matches Copilot.
- **Keep the observe-only client, and build a Codex whole-call key plan.** ADR 0072 rejected key sequences for forms as brittle, and the same holds for Codex's question box.
- **Trust the existing socket checks without the peer check.** They show the socket is this user's in Codex's directory, but not that it is this ship's server. Answering raises the stakes enough to check.

## Consequences

- A Reject without text no longer ends the turn, as the Esc key did. The model hears "no" and carries on.
- The permission log records that the engineer answered through Admiral, as it does for Copilot.
- Windows is unchecked until the port runs ships, and ADR 0030's `ws://` alternative would need its own ownership check.
