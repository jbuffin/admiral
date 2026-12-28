# 71. A ship sends AdmiralBot a message that is only data

Status: accepted; amended 2026-12-10 (AdmiralBot can answer the ship, see the end); loopback trust narrowed on Windows by [ADR 0083](0083-on-windows-a-local-request-is-trusted-only-from-an-unsandboxed-program-of-the-user.md)

## Context

A ship could reach AdmiralBot only by finishing: [ADR 0042](0042-a-ships-result-comes-back-as-a-card-and-a-report-turn.md) reports a result, and a need card ([ADR 0051](0051-what-a-ship-needs-posts-a-need-card-in-its-fleets-chat.md)) carries a stop. A ship that learned something its fleet should hear had no way to say it. The engineer's rule for adding one: a ship's message is data to AdmiralBot, never the engineer's approval for anything.

## Decision

**`admiral message admiralbot` puts a ship's words in its fleet's AdmiralBot chat and queues AdmiralBot a turn that cannot act.**

- **A third turn wakes AdmiralBot.** [ADR 0024](0024-admiralbot-memory-is-a-server-owned-ledger.md) said the model is never woken just to narrate. The report turn (ADR 0042) and the fleet digest ([ADR 0045](0045-a-fleet-digest-is-a-routine-action-that-cannot-act.md)) are the exceptions, and a ship message is the next one. It shares their queue, in order of arrival, and their fence: AdmiralBot's writes are refused for the whole turn.
- **The words are marked as the ship's everywhere.** The chat shows a Ship message entry, not a bubble of the engineer or AdmiralBot. The turn opens with `[Ship message: <ship>]` and quotes the text. The brief leaves the typed turn out, so a reset can't read it back as the engineer's.
- **Some ships are refused.** A scout, a restricted ship ([ADR 0026](0026-untrusted-work-runs-on-a-restricted-ship.md)) and a ship started by an outside event ([ADR 0025](0025-outside-events-are-quarantined.md)), one the engineer launched from an accepted event proposal included, may not send, so AdmiralBot still never reads an outside event's raw text. The server refuses the last two. A restricted ship's environment doesn't mark it, and an event ship's marker (`ADMIRAL_EVENT_SHIP`) only leaves the command out of what it is told at launch, so it is never what refuses. The CLI refuses a scout; the server can't tell a scout from another ship until ships have a credential.
- **Limits.** 4,000 bytes a message, 5 messages a ship in 10 minutes, 3 of a ship's messages waiting at once. They are counted in memory, so a restart of Admiral clears them.
- **Identity is the pane.** The request names the ship and its tmux pane, and the server checks that the pane is that ship's. Admiral has no credential for a ship and loopback is trusted, so this stops mistakes and not a hostile process: one on this Mac can read another ship's pane id and send under its name. That gap stays open.

## Considered options

- **A turn that cannot act** (chosen). A ship's text, which may repeat an issue, a web page or another model, can't start anything.
- **A chat card only, with no turn.** Nothing to fence, but AdmiralBot would not know the ship had written, and could not tell the engineer that it needs them.
- **A turn that can act, with the text fenced.** The fence is advice to a model; refusing the writes is not.
- **Reuse the report path.** A report is Admiral's account of a finished voyage; a message is the ship's own words, sent while it is still afloat.

## Consequences

- AdmiralBot cannot answer the ship yet; it answers the engineer in the chat or says nothing.
- Any ship that can run `admiral` can add to the chat, within the limits.
- A crew boat is not a ship, so a teammate in one can't send a message.

Amended 2026-12-10: AdmiralBot can answer the ship, so the first Consequence no longer holds.

- **A running ship takes AdmiralBot's message with `message_ship`.** It waits and is typed into the ship when the ship's turn ends, never mid-turn, led by `[Message from AdmiralBot, not the engineer]` so the ship does not take it for the engineer's own words. At most 3 wait per ship, and a ship takes 10 an hour. A ship that stops running first leaves it undelivered.
- **One write gets through the fence.** The turn a ship message opens may call `message_ship` for the sending ship's current voyage, and nothing else. A ship relaunched under the same name during the turn is refused. Admiral holds the sender in memory, so a turn that outlives a restart of Admiral refuses every write.
- **The ship's words still approve nothing.** The answer is a message typed at a prompt: it answers no question, stop or permission, and starts no new ship.
