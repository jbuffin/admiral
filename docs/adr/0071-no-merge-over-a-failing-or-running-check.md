# 71. Admiral merges no pull request with a failing or running check

Status: accepted, supersedes the `UNSTABLE` part of [ADR 0028](0028-a-ship-with-an-open-pr-moors-and-relaunches-for-each-feedback-round.md) and the "merges as soon as the PR is mergeable" consequence of [ADR 0065](0065-auto-merge.md)

## Context

Admiral called a PR ready when GitHub would let the engineer press Merge: `CLEAN`, `HAS_HOOKS` or `UNSTABLE`. GitHub allows that merge with a check the base does not require still failing or running, so auto-merge could land a PR that then failed on `main`. The engineer asked that ships which build features never merge such a PR.

## Decision

**A PR is ready only when it is open and `MERGEABLE`, its merge state is `CLEAN` or `HAS_HOOKS`, and its check rollup is `SUCCESS` or empty.**

- Every check on the head counts, required or not. The bar is stricter than GitHub's.
- `merge_reasons` names `checks_failing` or `checks_pending` whatever the merge state. An `UNSTABLE` PR with a green or empty rollup is `held`.
- Everything that reads readiness follows: Merge, auto-merge, Ready to merge in the Inbox and push, stack readiness, the routine digest and sources.

## Considered options

- **Hold on any failing or running check** (chosen).
- **Hold only on required checks.** That is GitHub's own bar, which let the failures through.

## Consequences

- A check that has not yet registered on the head is not in the rollup, so Admiral cannot see it. A required check on the base covers this.
- A check that fails or never finishes and is not required now holds the merge until it passes or leaves the head. The engineer can still merge on GitHub.
- A hand wake's list of a PR's problems now includes a running check on an `UNSTABLE` PR. What wakes a ship is unchanged.
