# 68. Checks failed events are tiered by the red commit

Status: accepted, amends [ADR 0025](0025-outside-events-are-quarantined.md)

## Context

Routines on the built-in GitHub source could fire on only three kinds: review requested, assigned and mentioned. The engineer wants a routine to launch a ship that triages failing CI: on a watched branch such as `main`, or on one of their own pull requests. A failing check has no human sender, so it fits the trigger tiers awkwardly. ADR 0025 once had T4 (monitor alerts), with a restricted Investigate ceiling, for machine-reported events, but T4 was removed on 2026-12-09 because nothing used it.

## Decision

**A Checks failed event takes its tier from the red commit, by the same rule as every other GitHub event: the less trusted of the actor (who pushed or merged the commit) and the author (who wrote it).**

- A commit the engineer wrote and pushed is T1, so the routine can go as far as its T1 ceiling allows. A stranger's pull request the engineer merged is T3, so the event becomes a proposal. A bot is T2 only if it is on Allowed senders.
- The event carries metadata only: repo, ref, failing check names, commit SHA, pusher and run links. No log text goes into the event or to the Lookout. The ship reads the logs itself, as a moored ship already does in its feedback rounds ([ADR 0028](0028-a-ship-with-an-open-pr-moors-and-relaunches-for-each-feedback-round.md)).
- Go sets the dedupe key (`repo + ref + check name`), never the Lookout, so mute rules and the hold stay deterministic.
- A red caused by an Admiral ship's commit still fires. The event fires only on the green-to-red edge of each watched ref, and the dedupe hold together guard against loops, so ADR 0025's "events written by Admiral's own ships are ignored" does not apply to it.
- Another person's pull request is never watched, whatever the routine says.

## Considered options

- **Tier by the red commit** (chosen). It adds no tier, uses the ceilings the engineer already sets, and matches how moored ships already read CI logs.
- **Bring T4 back for Checks failed.** It is safe by default (restricted Investigate), but it brings back a tier that was just removed and puts a second ceiling on the Limits screen for one kind of event.
- **Always T3.** It is safe, but every red branch only proposes, which defeats automatic triage.
