# 87. Crew notes are reviewed as one merge plan

Status: accepted

## Context

[ADR 0069](0069-crew-note-proposals-merge-into-one-checked-item-per-fleet.md) gave each fleet one crew notes item and labeled every proposal against the saved and waiting notes. The labels left the deciding to the engineer. Proposals piled up between answers, a scope already at 30 refused the whole answer, and nothing said which notes to keep or how to make room, so the items went unanswered.

## Decision

**New crew notes are a merge, not an addition. For each scope Admiral works out a merge plan, and one accept applies all of it.**

- A scope is one crew member's notes for the fleet or for one repo. Its plan says what the saved notes would become, as changes that add, combine, replace, drop or skip, each with a short reason.
- A text pass settles exact repeats after normalizing them. What needs judgment goes to one call on the fleet's judge per scope, with more only for a large backlog, to repair a bad reply or to split a batch that failed.
- The model answers with a partition of numbered notes: which ids make each resulting note and which are left out. Admiral derives the actions, and note text in the prompt is data, one line per id.
- Code checks every reply, whatever the model says. Each waiting proposal is in exactly one change, a saved note in at most one, a saved note in no change stays byte for byte, a scope with room and no tidy request loses no saved note unless another says it, and a ready plan ends at 30 notes or fewer.
- A reply that fails the check gets up to two repair calls, each shown what was wrong, and a batch of over 5 proposals that still fails, times out or spends its budget is split in half, within a limit on calls per scope. After that, and when the model can't run, a scope whose notes fit gets a plan that skips repeats, honors a named replacement and adds the rest, dropping repeats among the saved notes only when that is what makes them fit. A scope whose notes don't fit is failed, with the reason and a retry. Waiting notes are kept either way. Admiral then plans the scope again by itself a few times, further apart each time, and stops; it does not when the cause is size, which only the engineer can change.
- A plan is current only while the fingerprint of the scope's saved notes, waiting proposals and tidy request is unchanged. Changed scopes are planned again, and accepting a stale plan is refused with nothing written.
- The engineer can leave out or edit one change, never has to, and can undo an accept while the notes still read as it left them.
- Asking to tidy a scope uses the same plan, so sweeping saved notes and reviewing proposals are one flow.
- One crew notes item per fleet stays. Ad hoc members' notes stay in their own per-run items.

## Considered options

- **Keep the labels and add bulk actions.** The engineer would still work out what fits and what to combine.
- **Let the model write each scope's new list of notes.** A fact could vanish without any change naming it, and nothing could check that every proposal was accounted for.
- **Save the plan without asking.** Saved notes steer later runs, so nothing changes in them until the engineer accepts.
- **Answer each proposal on its own.** A replacement and the note it replaces would stop being one decision.

## Consequences

- A full scope is no longer a dead end: the plan includes the combining that makes room.
- Every new note can change the plan on screen, so accepting names the revision the engineer saw.
- A plan costs a model call for each scope that changed; a failed or slow judge leaves a plain text plan or a retry, and costs up to three more tries.
- A combined note's line names one ship, so the accept record keeps the rest.
- Consolidation items and the per-note labels are retired.
