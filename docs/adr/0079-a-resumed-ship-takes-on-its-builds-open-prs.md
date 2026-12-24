# 79. A resumed ship takes on its build's open PRs

Status: accepted.

## Context

A running ship carries the PRs its tool results name that GitHub confirms the fleet's user opened after the ship launched. A ship launched to resume a Commodore run opens few PRs of its own: the PRs it is there to finish were opened by an earlier ship of the same build, before this one launched, so it showed none and could not moor on them.

## Decision

**A ship launched to resume a build inherits the open PRs that Admiral itself confirmed for the earlier ships of that build that are over.**

- **A build record**, which is not ADR 0037's launch record. Each fresh launch writes to `state.json` what it was asked to build, taken from the launch request: fleet, skill, order issues and the Commodore run named. It is keyed by session and first launch and outlives the ship. Admiral adds the PRs it confirmed: a transcript candidate accepted for a running ship, or one the ship inherited. A ship whose fleet option no longer matches its record adds nothing to it and inherits nothing.
- **A resume** is a Commodore launch whose first line is `resume <run-name>`, alone or after the Commodore skill token. Prose that mentions resuming is not one.
- **The same build** is an earlier launch in the same fleet that names the same run (with a repository in common when both have issues), or that names no run and has the same non-empty set of issues.
- **Only from a ship that is over**, and never a PR another ship that is not over holds. An anchored ship is over. A lost ship is not until it is dismissed, since it can still be resumed. When Admiral cannot read every session, it takes nothing and the next poll tries again.
- **Joining** takes an open PR the fleet's user opened, on the fleet's host and route. From then on it is an ordinary carried PR, moored with the ship, and the ship's own record passes it on to a third ship.

The created-after-launch rule stays for transcript candidates. A tool result naming a PR does not show the ship opened it: the engineer's own PRs are opened by the same login, so the author check alone cannot tell printed from opened. An inherited PR already passed that rule on the ship that opened it.

## Considered options

- **Drop created-after for resumed ships.** Rejected: a resumed ship would carry, and moor on, any of the engineer's open PRs it only read.
- **Inherit from the earlier ship's `prs` session option.** Rejected: a ship can write it, and it goes when the session does.
- **Inherit from moored records only.** Rejected: the earlier ship of a resumed build is often one that was stopped or lost.

## Consequences

- Ships launched before this have no record, so a resume of their build inherits nothing.
- A resume is not linked to earlier ships of another fleet, or to ones that named no run and have other issues or none.
- Two Commodore runs on the same issues, neither naming its run, cannot be told apart.
- Only a Commodore launch without an order source is recognized (a source order replaces the launch text). Commodore added as a custom skill is not.
- An inherited PR is never auto-merged: auto-merge keeps its stricter rule that the ship opened the PR.
- A lost ship keeps its first launch until it is dismissed ([ADR 0080](0080-launch-records-say-which-ships-are-lost.md)), so one resumed under its own session still inherits PRs and records the ones it opens.
- A ship launched without Commodore and handed to it later is never linked.
- A PR opened just before the ship died, before Admiral's next GitHub poll confirmed it, is not inherited, and nor is one only a ship's report listed.
- A record goes 30 days after its ship is gone, or sooner when it holds no PRs.
