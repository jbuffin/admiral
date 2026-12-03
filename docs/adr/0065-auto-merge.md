# 65. Admiral merges a ship's ready PR when the engineer turns auto-merge on

Status: accepted

## Context

Until now every merge was the engineer's click, or their word to AdmiralBot ([ADR 0034](0034-autopilot-is-a-launch-mode-not-a-view-setting.md)). A moored ship whose PR GitHub would accept still waited for them. The engineer asked for a PR to merge on its own when GitHub allows it, chosen per ship or per campaign, without ever getting around the repository's merge requirements.

## Decision

**The engineer turns auto-merge on, and the Admiral server merges a ready PR by the same path as the Merge act. Agents never merge.**

- **Switches.** Per ship, on its PR tab or at an Autopilot + auto-merge launch, and per campaign. Both routes for a ship need the merge token. The campaign switch is not built yet.
- **Who merges.** The moored poll. It merges only what GitHub reports ready (open, mergeable, and a merge state that allows it), re-reads it first, and uses the repository's default method with no `--auto` and no `--admin`. A GitHub stack merges whole, independent PRs one at a time, chained or mixed PRs never. A review ship never.
- **Failure.** A PR that can't merge waits for the engineer as before. A failed attempt is tried again only once GitHub's answer about the PR changes.
- **AdmiralBot** may turn it on only on the engineer's word, in an engineer turn (not built yet). There is no per-fleet master switch.
- **Record.** The `merged` outcome carries `auto: true`.

ADR 0034 said that if auto-merge were ever wanted, it would come back as a per-fleet Limit that AdmiralBot can't turn on. This departs from that: the engineer asked for a choice per ship and per campaign that they can also make by telling AdmiralBot.

## Considered options

- **The server merges on a per-ship or per-campaign switch** (chosen). One merge path, and the agent guard stays as it is.
- **GitHub's own auto-merge (`--auto`).** It needs a repository setting, does not cover stacks, and keeps going after the engineer turns Admiral's switch off.
- **A per-fleet Limit.** Too coarse for the PRs the engineer wants to hand off.

## Consequences

- A merge can happen with no one watching. What guards it is what GitHub requires of the PR, so a repository with no required reviews or checks merges as soon as the PR is mergeable.
- A ready PR merges before a feedback round it was also due.
- A live ship's switch is a tmux option, which a process in the ship could write. The guard does not refuse that today.
