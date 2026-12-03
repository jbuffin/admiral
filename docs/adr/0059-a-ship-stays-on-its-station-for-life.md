# 59. A ship stays on its station for life

Status: accepted

## Context

[ADR 0057](0057-a-launch-on-another-station-runs-there-and-the-orders-station-resolves-it.md) makes the chosen station own a ship from its first second, and [#1084](https://github.com/jbuffin/admiral/issues/1084) keeps every follow-up (feedback rounds, Resume, crew boats, Hand to Commodore) on that station. A ship can outlast its session, though. A lost ship waits to be resumed ([ADR 0037](0037-a-lost-ship-is-recorded-and-resumable.md)), and a moored ship waits days for review ([ADR 0028](0028-a-ship-with-an-open-pr-moors-and-relaunches-for-each-feedback-round.md)). If its station goes offline, the engineer may want it back somewhere else. Resuming a lost ship needs its harness conversation, which lives in that Mac's harness store. A feedback round needs the ship's checkout, the skill's run directory and the moored record, all on that Mac, and only that station polls the PR. [#1100](https://github.com/jbuffin/admiral/issues/1100) decided whether a ship can move.

## Decision

**A ship never moves between stations. Its own station alone resumes, wakes, dismisses or marks it lost. When its station is offline, the only way to keep up with its PR is a new ship on another station, and the old ship then gives the PR up.**

- **No move.** Resume, Relaunch fresh, Wake and feedback rounds run only on the ship's station. Admiral never copies a harness conversation, a checkout, a skill's run directory or a moored record between Macs.
- **Offline is not lost.** Only a ship's own station marks it lost, through its startup check and ship poll. Seen from another station, a ship on an unreachable station keeps its last-known status and shows as offline. It offers no Resume, Wake or Dismiss until its station answers. A lost ship waits for its station.
- **A PR claim across the group.** A moored ship's PRs are claimed for the group, and soft from another station, as issue claims are ([ADR 0056](0056-each-station-keeps-its-own-fleets-and-a-link-only-lets-ships-cross.md)). Launching a ship on such a PR from My PRs names the ship and its station, and goes ahead only on **Launch anyway**. That launch makes a new ship with a new name on the chosen station, and that ship follows the PR from then on.
- **The old ship gives way.** When its station comes back and finds that another ship in the group now carries one of its PRs, the moored ship drops that PR without a round. It sails off when no PRs are left, and one Inbox line says which ship took over. Two ships never follow the same PR.
- **Dropping a gone station's ships** is done by unpairing that station, never by dismissing its ships from another station.

## Considered options

- **The ship stays on its station** (chosen). It keeps ADR 0057's single owner and needs no file copying between Macs.
- **Move a ship to another station**, copying its conversation, recreating its worktree from the pushed branch, and moving its record and claim. That means copying harness stores and run directories across Macs for each harness and each skill. It also brings back the checkout copying ADR 0057 rules out, and it fails just when it matters most, when the old station is offline.
- **Treat a ship on an unreachable station as lost**, so another station can offer Resume. That station can't tell a dead session from a broken link, and it doesn't hold the conversation anyway.

## Consequences

- A station that never comes back strands its lost ships. Their PRs are recovered with a new ship, and their issues stay softly claimed until the station is unpaired.
- A new ship on another station's PR starts without the old ship's conversation or run directory. It works from the PR as a fresh Commodore launch does.
