# 69. Crew note proposals merge into one checked item per fleet

Status: superseded by [ADR 0087](0087-crew-notes-are-reviewed-as-one-merge-plan.md)

## Context

Each ship that ended with crew note proposals wrote its own Inbox item, and nothing compared a proposal with the crew notes already saved or with the ones still waiting, except an exact text match when an answer was saved. In one sweep a fleet had 39 waiting items with 319 proposals, of which 39 repeated or overlapped another note, and six scopes would have passed the cap of 30. Because an answer is all or none, every item that touched a full scope was refused until someone pruned the file by hand.

## Decision

**A fleet has one open crew notes item. Every run merges its proposals into it, and a background pass checks each proposal before the engineer answers.**

- When a ship ends, its proposals go into the fleet's open crew notes item immediately, shown as processing. Each proposal names the run it came from, and a duplicate adds its run to the waiting proposal it repeats rather than adding a row.
- A background job in Admiral's server checks proposals from a queue kept on disk for each fleet, so a restart resumes it. It first matches text after normalizing it, then sends each run's remaining proposals to one judge call on the small model, which labels each one covered, duplicate, extends or new. With no proven judge harness, or if the call fails, the item keeps the text-match result and marks the rest not checked. It never blocks the item.
- Answering closes the item, and the next run's proposals open a new one. The answer covers only the checked proposals. Ones still processing move to the next item.
- The answer stays all or none. A scope that would pass the cap shows its saved crew notes in the item with Remove and Replace controls, and those changes are part of the same answer.
- A saved line keeps its format, `- <date> (<ship>): <note>`, naming the earliest source run. The item alone lists every source.
- There is no list of dropped proposals. If a later ship proposes the same thing again, it goes through the same check.
- Ad hoc members' proposals stay in their own per-run items, because those items also carry the member's definition.

## Considered options

- **Check at ship end, before the item is written.** The item would be final when it appears, but every outcome write would wait on a model call.
- **Keep one item per run and only add the checks.** This is a smaller change, but the engineer still answers dozens of items, and a full scope still blocks each one.
- **Answer each scope separately.** This would unblock the scopes that fit, but it breaks the all-or-none rule that keeps an edit and its `replaces` consistent.
