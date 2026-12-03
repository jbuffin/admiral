# 65. Admiral merges a ship's ready PR when the engineer turns auto-merge on

Status: accepted

## Context

Until now every merge was the engineer's click, or their word to AdmiralBot ([ADR 0034](0034-autopilot-is-a-launch-mode-not-a-view-setting.md)). A moored ship whose PR GitHub would accept still waited for them. The engineer asked for a PR to merge on its own when GitHub allows it, chosen per ship or per campaign, without ever getting around the repository's merge requirements.

## Decision

**The engineer turns auto-merge on, and the Admiral server merges a ready PR by the same path as the Merge act. Agents never merge.**

- **Switches.** Per ship, on its PR tab or at an Autopilot + auto-merge launch, and per campaign. Both routes for a ship need the merge token. The campaign switch is not built yet.
- **Who merges.** The moored poll. It merges only what GitHub reports ready (open, mergeable, and a merge state that allows it), re-reads it first, and uses the repository's default method with no `--auto` and no `--admin`. A GitHub stack merges whole, independent PRs one at a time, chained PRs and sets that are neither never.
- **Reviewed PRs.** Neither auto-merge nor Merge merges a PR Admiral has marked as one the ship reviews. A ship with PRs of its own and reviewed ones can have auto-merge on, and both act on its own PRs only; a stack that holds a reviewed layer is not merged. A ship whose PRs are all reviewed is refused.
- **Only PRs the ship opened.** The ship's PR list and the list it reviews are agent-influenced: they come from its report and from tmux options it can rewrite. So auto-merge lands a PR only when GitHub says the fleet's `gh` user wrote it and opened it no earlier than the ship's first launch, a time the server records in `state.json`. It checks this when the poll picks a PR and again on the fresh read before merging, and a stack with one layer that fails is not merged. A ship the server has no first launch for (launched before this was recorded) gets no auto-merge. The Merge act does not apply this check: the engineer sees the list and clicks.
- **Where the switch lives.** In a store only the server writes: `state.json`, keyed by the ship's session, and the moored record. Only a launch and the switch route set it, both with the merge token; the server carries it through wakes, hand relaunches and mooring. A commitment's stored launch has it stripped, since an agent writes that.
- **Failure.** A PR that can't merge waits for the engineer as before. A merge `gh` ran and failed is tried again only once GitHub's answer about the PR changes. A refusal before `gh` merges (an unreadable stack, a PR that stopped being ready) is checked again by a later poll and logged once until its reason changes.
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
- A switch can be on with nothing ever landing: a PR opened before the ship's first launch (one it was launched on), or any PR of a ship with no recorded first launch, waits for the engineer, with one log line.
- An agent can run `tmux set-option` on its own session, so no tmux option is read as the switch.
- A PR the same `gh` user opened after the ship's first launch, by the engineer or by another ship, still passes the check if the ship names it.
- The store is files under `$ADMIRAL_HOME`, which a ship's user account can write. The running server holds both in memory, so an edit would count only after a restart; the next write by the server replaces it.
