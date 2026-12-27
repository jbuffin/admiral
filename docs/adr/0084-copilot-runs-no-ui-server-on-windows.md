# 84. Copilot runs no ui-server on Windows

Status: accepted. Amends [ADR 0030](0030-ship-conversations-come-from-a-first-party-adapter-per-harness.md) (the Copilot adapter), [ADR 0072](0072-admiral-answers-copilot-prompts-through-its-ui-server.md) (answering through the server), [ADR 0072](0072-allow-rules-also-answer-prompts-on-running-ships.md) (rules on running ships) and [ADR 0007](0007-needs-you-comes-from-harness-hooks.md) (its 2026-12-27 amendment).

## Context

Copilot's `--ui-server` asks for no password (ADR 0030), so on Windows it is not safe to run one.

## Decision

**On Windows, Admiral never starts Copilot with `--ui-server`, and refuses a launch whose arguments would.** This covers ships and crew boats, new and resumed. `--ui-server`, `--server`, `--headless` and `--acp` are refused anywhere in a dock's or order's arguments. There is no setting that turns the server back on. macOS and Linux are unchanged.

**A Copilot ship or boat without a server takes its permission prompts from `events.jsonl`.** A ship started without a server port gets this on any OS; one whose port is taken or unreachable is unchanged.

- A request is open from `permission.requested` until its `permission.completed`. Its call's `tool.execution_complete` and a session start, resume or shutdown also end it. A main-session `abort` or `session.error` ends the main agent's requests; a subagent's stays open until a line of its own ends it.
- The open requests are unknown after a line that can't be read (not JSON, a request that can't be used, a line too long to read that is not an attachment), after more open requests than Admiral keeps, and after the file is replaced or shortened under a running session. Only a resume or a rewind makes them known again: `/undo` cuts the file and ends it with a `session.info` line of type `rewind`, and either line means nothing is open there. After a replaced or shortened file only a resume or rewind line that was not read before counts. The file counts as replaced too when the last bytes read are no longer where they were, as when a new turn has grown it again after `/undo`. A rewind ends the turn, so a needs-you left from it becomes a stop.
- **Admiral answers none of these prompts; the engineer answers them in the terminal.** Admiral can't establish which prompt is in front, so a key it sent could answer another one. Every answer (a card, the Inbox, a notification, a stop answer, AdmiralBot, the CLI and the API) is refused with `answer_in_terminal`. A ship or boat with a server, and every other harness, is answered as before.
- While a permission or question is open the ship or boat needs you, and Admiral says it is waiting in its terminal: in the ship list, the conversation and the Inbox, with what is asked when known and a button that opens the Terminal tab, in one notification per prompt, and to AdmiralBot. An open permission is named first, even when a question waits too.
- A hook that writes `working` or an unrelated stop while a prompt is open doesn't clear it, and neither does a key the engineer types.
- **A doubtful case says something may be waiting rather than hiding a wait, and Admiral never calls a prompt answered on a guess.** A question no hook reported is raised after the grace period. When the transcript can't be read, a raised wait stays, across the turn's end and a restart, and says Copilot may be waiting; a read that keeps failing for 30 seconds raises that warning on its own, and so does a transcript missing that long from a ship that has had a turn. A transcript read that shows nothing open, or the ship ending, clears it. An elicitation dialog waits until the lead goes on.
- Each prompt is announced once. The pane remembers which one, so a prompt that opened while Admiral was down is announced when it starts again, and a restart repeats nothing.
- Interrupt sends Esc, which would reject a permission, so it is refused while a prompt is open or can't be ruled out, and pressed only when Copilot's message box is on the screen. Otherwise the engineer presses Esc in the terminal.
- A typed message is held while a request is open. When the requests are unknown the screen decides: the message goes only when Copilot's message box is on it. Turning the sandbox off always needs the message box on screen.
- Once no request is open, the transcript settles the needs-you a hook raised: an approval, or a refusal Copilot carries on from, is underway; an abort is a stop; a question still unanswered is needs-you with reason question.
- A prompt is left as it is for its first 2 seconds, since its request line may not be written yet, and the write happens only if no hook wrote to the pane since it was read.

## Considered options

- **No server on Windows** (chosen). Nothing is listening, so there is nothing to protect.
- **Keep the server and check who connects.** Admiral is one client of Copilot's server; it can't decide who else Copilot accepts.
- **A setting to turn the server on.** Left out until someone needs what it brings and accepts the risk.

## Consequences

On Windows:

- Copilot's text no longer appears word by word; the conversation updates per finished item.
- No prompt is answered from Admiral, so AdmiralBot can't unblock a Copilot ship and the engineer goes to the terminal for each one.
- A Copilot allow rule added while a ship runs can't answer that ship's prompts. Rules still pass to Copilot at launch.
- A ship already running when Admiral is updated keeps its server until it is relaunched.
- A transcript that goes unknown keeps a needs-you until the session resumes or is rewound, and refuses Interrupt meanwhile. A message still goes while the message box is on screen. The warning can be false.
- A second prompt that opens behind a known one, with no hook while the transcript can't be read, sends no second notification.
- A subagent's request whose end is never written keeps the ship needing the engineer and holds its messages until a resume or a rewind.
