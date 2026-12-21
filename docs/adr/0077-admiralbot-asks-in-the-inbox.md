# 77. AdmiralBot asks in the Inbox

Status: accepted. Amends [ADR 0023](0023-admiralbot-is-a-coordinator-fenced-to-an-admiral-mcp-server.md) (`ask_question`, and the turns that cannot act) and [ADR 0020](0020-admiralbot-reaches-admiral-only-through-the-admiral-cli.md) (what ends a waiting question).

## Context

`ask_question` held AdmiralBot's turn until the engineer answered. A question asked while the engineer was away blocked the chat, and a New chat, a restart or an interrupt withdrew it. A report, digest or scout turn could not ask at all: it was told to offer follow-up work in plain text, where the offer had no buttons and nothing carried the answer back.

## Decision

**A question AdmiralBot asks waits in the engineer's Inbox, not in AdmiralBot's turn. The answer comes back as a turn.**

- **`ask_question` returns at once** with the question's id and says the question is in the Inbox and the answer arrives as an `[Answer: <id>]` turn. AdmiralBot ends its turn. `wait: true` keeps the long poll, and `wait_id` still resumes one; AdmiralBot waits only on a `[Voice call]` turn, where the engineer answers now, and never on a `[Siri]` turn.
- **Context.** A question may carry `context`, markdown of at most 2,000 bytes, stored on the question item and shown in the Inbox, in the chat and in the answer turn.
- **The Answer turn.** When the engineer answers a chat question (not a `campaign-` proposal, which the runner acts on) from the Inbox or the chat card, Admiral queues the turn `answer-<id>` on the fleet's turn queue. It starts `[Answer: <id>]` and holds the title, the context, each question with the chosen labels and the engineer's own words, and the note. A call that was waiting and returns `answered` drops the queued turn, so the answer is told once.
- **An Answer turn acts.** It carries the engineer's own answer, so the guard does not refuse AdmiralBot's writes in it. The flag is Admiral's, persisted with the queued turn, and the turn's text grants nothing. A turn that cannot act (report, scout group, ship message, digest) may make one write, `POST /api/chat/questions`; the refusal for the rest points at `ask_question`.
- **Waiting is narrower.** Only a question an `ask_question` call is waiting on right now makes the chat `waiting`, holds a scheduled reset and ends a flush early. The set is in memory and is dropped on New chat, a fresh session and Interrupt.
- **Questions outlive the chat.** New chat, a fresh session and Interrupt keep unanswered questions and remove answered ones. The brief lists each unanswered question with its id.
- **Dismiss and expiry.** The engineer dismisses a question with `POST /api/inbox/_chat-<fleet>/<id>/remove`; AdmiralBot has no route for it, and no turn is sent. An unanswered question expires 7 days after it was asked, an answered one 7 days after its answer, with no turn. An expired answered question keeps its answer in the chat's log. Expiry runs whenever the fleet's questions are read or broadcast, not on a timer, and it covers answered questions the listing's newest-20 cap leaves out.
- **A cap.** At most 20 unanswered questions per fleet, enforced where the file is written, so `admiral chat ask` is held to it too. Proposals are exempt, and answered questions never crowd out unanswered ones in the listing.

## Considered options

- **Keep the wait and add the Inbox.** Rejected: the turn stays blocked for as long as the engineer is away, and the reset hold and the flush stay stuck behind it.
- **Send a turn on expiry.** Rejected: a turn nobody asked for, days later, with nothing to answer.
- **Let AdmiralBot dismiss its own question.** Rejected: dismissing is the engineer's call, as answering is.

## Consequences

- A question asked in a report turn has buttons and a record, and the answer finds AdmiralBot again whichever chat session is running.
- A question's answer can arrive after a New chat; the Answer turn carries everything needed, and the brief lists the open ids.
- The Playwright journeys that expected New chat to withdraw a question now expect it to stay.
