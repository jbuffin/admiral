# 88. A pull request may merge behind main

Status: accepted. Amends [ADR 0085](0085-a-pull-request-merges-up-to-date-with-main-and-macos-runs-on-every-push.md) (the up-to-date half; macOS still runs on every push)

## Context

ADR 0085 had the ruleset on `main` require branches to be up to date before merging. The engineer turned that on on 2026-12-28 and off again the same day. Every merge put every other open pull request behind, and each update restarted every check, macOS included, so merging a handful of pull requests took hours.

The rule prevents one kind of failure: two changes that each pass and fail together. Of the last 60 completed runs of each workflow on `main` (2026-12-22 to 2026-12-28), nine commits failed a check, and two of those were this kind: `2dae4329c` and `f84794572`, the two breaks ADR 0085 describes. The others were flaky tests or bugs that an updated branch would not have ruled out.

## Decision

**A pull request into `main` merges when every check passed on its head commit, however far `main` has moved since. `main` may break now and then, and its fix goes in right away.**

- The ruleset's "Require branches to be up to date before merging" stays off.
- A branch is updated only when it conflicts with `main`, or when `main` was broken as its checks ran and has since been fixed.
- When a check fails on `main`, a small pull request with only the fix, or a revert, merges ahead of other work.
- macOS checks still run on every push, with no label.

"The merge gate" in [`AGENTS.md`](../../AGENTS.md#the-merge-gate) states these rules for whoever finishes a pull request.

## Considered options

- **Leave the rule off and fix `main` when it breaks** (chosen).
- **Keep the rule on.** `main` breaks less, and every merge costs every other open pull request a full run.
- **A merge queue.** It tests each pull request on what `main` will be without anyone updating branches, but GitHub offers it only for repositories an organization owns, and this one is a user's.

## Consequences

- Two pull requests that pass apart can still break `main` together. Pull request checks run on the branch merged with `main`, so until the fix lands, checks that start meanwhile can fail for the same reason.
- A pull request whose checks ran while `main` was broken needs one update after the fix.
- With the rule off, GitHub doesn't report a pull request as `BEHIND`, so Admiral doesn't wake moored ships to update their branches.
