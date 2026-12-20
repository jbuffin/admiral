# 65. Admiral merges a ship's ready PR when the engineer turns auto-merge on

Status: accepted, amended by [ADR 0071](0071-no-merge-over-a-failing-or-running-check.md) (what counts as ready)

## Context

Until now every merge was the engineer's click, or their word to AdmiralBot ([ADR 0034](0034-autopilot-is-a-launch-mode-not-a-view-setting.md)). A moored ship whose PR GitHub would accept still waited for them. The engineer asked for a PR to merge on its own when GitHub allows it, chosen per ship or per campaign, without ever getting around the repository's merge requirements.

## Decision

**The engineer turns auto-merge on, and the Admiral server merges a ready PR by the same path as the Merge act. Agents never merge.**

- **Switches.** Per ship, on its PR tab or at an Autopilot + auto-merge launch, and per campaign. Both routes for a ship need the merge token.
- **Campaigns.** The switch is on the open commitment by which AdmiralBot works the campaign, recorded in the ledger and off by default. The engineer turns it on or off on the campaign page (`PUT /api/chat/<fleet>/commitments/<id>/auto-merge`, behind the merge token). A child ship auto-merges when its own switch or its campaign commitment's is on. The poll reads the commitments' switches once for each fleet in a pass, and reads them again before each merge, so turning one off covers children already moored and an ended commitment merges nothing. A child still passes the ownership check below. The server records in `state.json` which commitment launched each ship, since a ship can rewrite the tmux option that also names it. Only a first launch writes that record and the first-launch time. A wake or a hand relaunch is the launch for which the server's own request names the session to reuse, and it writes neither, whatever the ship's options say; a negative or unreadable `round` reads as 0.
- **Who merges.** The moored poll. It merges only what GitHub reports ready (open, mergeable, and a merge state that allows it) (*superseded by [ADR 0071](0071-no-merge-over-a-failing-or-running-check.md): and no check failing or running*), re-reads it first, and uses the repository's merge method ([ADR 0076](0076-the-merge-method-is-chosen-per-repository.md); its GitHub default until one is chosen) with no `--auto` and no `--admin`. A GitHub stack merges whole, independent PRs one at a time, chained PRs and sets that are neither never.
- **Reviewed PRs.** Neither auto-merge nor Merge merges a PR Admiral has marked as one the ship reviews. A ship with PRs of its own and reviewed ones can have auto-merge on, and both act on its own PRs only; a stack that holds a reviewed layer is not merged. A ship whose PRs are all reviewed is refused.
- **Never what the ship was launched or ordered on.** The server records in `state.json`, by session, every PR and GitHub stack it launched or ordered the ship on: the launch's own URL on every launch (and the PR it is a page of), every PR URL in a first launch's note, order text, event text and template, what the order check resolves (stack layers included), and a moored record's URL, on each poll. A wake's or hand's prompt text is not read, since it names the ship's own PRs. A first launch replaces a reused name's record; everything later only adds. Auto-merge leaves a recorded PR, and every layer of a recorded stack or of a stack holding a recorded PR, so a ship launched on a stack auto-merges no layer of it, not even one it opened. It checks when the poll picks a PR and on the fresh read before merging. Stacks are read only when the record holds a PR or stack URL, and a PR whose stack it then cannot read is not merged. The switch cannot be turned on for a ship whose PRs are all recorded or reviewed, a check by URL that does not read stacks. The record is set before the first-launch time, and each write saves the whole store, so a restart finds both or neither. The Merge act ignores the record.
- **Only PRs the ship opened.** The ship's PR list and the list it reviews are agent-influenced: they come from its report and from tmux options it can rewrite. So auto-merge lands a PR only when GitHub says the fleet's `gh` user wrote it and opened it no earlier than the ship's first launch, a time the server records in `state.json`. It checks this when the poll picks a PR and again on the fresh read before merging, and a stack with one layer that fails is not merged. A ship the server has no first launch for (launched before this was recorded) gets no auto-merge. The Merge act does not apply this check: the engineer sees the list and clicks.
- **Where the switch lives.** In a store only the server writes: `state.json`, keyed by the ship's session, and the moored record. Only a launch and the switch route set it, both with the merge token; the server carries it through wakes, hand relaunches and mooring. A commitment's stored launch has it stripped, since an agent writes that.
- **Failure.** A PR that can't merge waits for the engineer as before. A merge `gh` ran and failed is tried again only once GitHub's answer about the PR changes. A refusal before `gh` merges (an unreadable stack, a PR that stopped being ready) is checked again by a later poll and logged once until its reason changes.
- **AdmiralBot** may turn a campaign's switch on only on the engineer's word, in an engineer turn, by calling `work_on_campaign` with `auto_merge`; `false` turns it off, and leaving it out changes nothing. It needs no merge token: what gates it is the refusal of writes in a turn the engineer did not start, and the prompt, which tells it to act only on the engineer's own words, say that it turned auto-merge on, and point to the campaign page. There is no per-fleet master switch.
- **Record.** The `merged` outcome carries `auto: true`.

ADR 0034 said that if auto-merge were ever wanted, it would come back as a per-fleet Limit that AdmiralBot can't turn on. This departs from that: the engineer asked for a choice per ship and per campaign that they can also make by telling AdmiralBot.

## Considered options

- **The server merges on a per-ship or per-campaign switch** (chosen). One merge path, and the agent guard stays as it is.
- **GitHub's own auto-merge (`--auto`).** It needs a repository setting, does not cover stacks, and keeps going after the engineer turns Admiral's switch off.
- **A per-fleet Limit.** Too coarse for the PRs the engineer wants to hand off.

## Consequences

- In an engineer turn, nothing but the prompt stops AdmiralBot from turning a campaign's auto-merge on because of text it read in an issue, pull request or comment. The campaign page shows the switch, and the ownership check and GitHub's requirements still apply.
- A merge can happen with no one watching. What guards it is what GitHub requires of the PR, so a repository with no required reviews or checks merges as soon as the PR is mergeable. *Superseded by [ADR 0071](0071-no-merge-over-a-failing-or-running-check.md): a check that has registered and is failing or running holds the merge.*
- A ready PR merges before a feedback round it was also due.
- A switch can be on with nothing ever landing: a PR the ship was launched or ordered on, one opened before its first launch, or any PR of a ship with no recorded first launch waits for the engineer, with one log line.
- A campaign child first launched before its commitment was recorded in `state.json` lands only through its own switch.
- An agent can run `tmux set-option` on its own session, so no tmux option is read as the switch.
- A PR the same `gh` user opened after the ship's first launch still passes if the ship names it and was never launched or ordered on it: for example one named only in a message typed into its session, or in a wake's or hand's prompt text. A first launch that names a PR only as `#N`, `owner/repo#N` or a URL without a scheme records nothing of it either.
- A ship first launched before the server kept this record gets back only part of it: while it runs, what the order check reads from its tmux options (its launch URL if that is a PR or a stack, the stack's layers, and the launch PRs listed there); once moored, the poll adds the moored record's URL. Anything else that first launch named stays unrecorded, so only the ownership check bounds it.
- A first launch's text is read without a cap, so a URL it merely mentions, or guesses ahead of the PR, keeps that PR from auto-merging.
- The store is files under `$ADMIRAL_HOME`, which a ship's user account can write. The running server holds both in memory, so an edit would count only after a restart; the next write by the server replaces it.

## Amendment (2026-12-04, extended 2026-12-05)

With paired stations, eight routes accept a paired station's token without the owner's own merge guard, because the station the engineer opened has already applied its guard before forwarding: a ship's merge, auto-merge, update-branch, ready-for-review and stack write; a campaign commitment's auto-merge; a source's stack write; and a launch with `auto_merge`. The owner admits a station's `auto_merge` launch only as a fleet launch (`?fleet_launch=1`), and a launch that crosses to another station refuses `auto_merge` at the opened station. The stored peer token is therefore a merge credential on the owner. This is accepted. The best-effort check against a ship using it is the autopilot guard hook, which refuses a write to the first seven (`admiral_merge`) but cannot see `auto_merge` in a launch; its gaps are listed in `docs/agents/codebase/hooks-and-guard.md`.

## Amendment (2026-12-20)

AdmiralBot may set a ship's switch at launch (`launch_ship` with `auto_merge`) and on a running ship (`set_ship_auto_merge`) without the merge token, fenced to its own fleet's ships and only on the engineer's own words, as it sets a campaign's.

2026-12-20: a launch that crosses to another station now carries `auto_merge`, behind the launching station's merge token, and the owner admits it only from a fleet launch or a launch the station marks as checked (`merge_checked`), so an older station that relays it unchecked gets the owner's own merge-guard 403.

2026-12-20: the ship page shows the switch on every ship that can merge, on the ship head's first line when it has no PR of its own yet and on every paired station's ship, and on the PR tab once it has one; a review-only ship shows none.
