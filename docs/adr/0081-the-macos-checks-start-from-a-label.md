# 81. The macOS checks start from a label

Status: accepted, amended 2026-12-28 (no label is named `run-macos`; any existing label starts the checks)

## Context

Every push to a pull request started `macos-test` and `macos-e2e`. GitHub runs only a few macOS jobs at once on this kind of account, and on busy days a pull request waited tens of minutes for a macOS runner, much of it behind runs of commits that would never merge. The engineer chose to run the macOS checks once, just before the merge, and accepts that a failure only macOS shows is found later.

The ruleset on `main` already requires both checks from GitHub Actions, with no bypass. What GitHub does limits the ways to start them:

- A required check whose workflow never started stays pending and blocks the merge. A job skipped by a job-level `if:` reports success.
- Required checks from a `pull_request` run count; those from `workflow_dispatch` don't.
- `labeled` is a `pull_request` activity type. No `pull_request` workflow runs while the PR has a merge conflict, and a label added with a workflow's `GITHUB_TOKEN` starts no run.
- A required check must have passed within the last seven days.

## Decision

**A pull request runs `macos.yml` only when a label is added to it.** Its trigger is `pull_request` with `types: [labeled]`. The label is `run-macos` (*amended 2026-12-28: that label does not exist; use any existing one*), but any label starts both jobs, and neither job has a job-level `if:`: a run too many is safe, a skipped job would count as passed. Pushes to `main`, `workflow_dispatch` and the release's `workflow_call` are unchanged.

Whoever finishes a pull request adds the label, removing it first; "The merge gate" in [`AGENTS.md`](../../AGENTS.md#the-merge-gate) has the steps. The ruleset needs no change.

Since a push no longer starts a macOS run, `scripts/cancel-superseded-runs.sh` takes the pull request's head from its newest CI or Linux run, which every push starts, and cancels the unfinished runs of any other commit in all three workflows.

## Considered options

- **A label** (chosen).
- **A merge queue.** GitHub offers it to organization-owned repositories only.
- **`workflow_dispatch`.** Its checks don't satisfy a required check.
- **A dispatched run that posts commit statuses.** The ruleset pins the checks to GitHub Actions, and a hand-posted status isn't a check that really ran.
- **Starting macOS after Linux passes.** It is still a run for each push.
- **`ready_for_review`.** Ships open pull requests ready or draft alike, a push after it would need another way to start, and toggling draft hides the pull request from review.
- **A job-level `if:` on the label's name.** Another label's run would report both jobs skipped, which counts as passed.

## Consequences

- A failure only macOS shows is found when the pull request is about to merge.
- Until the run is started, GitHub holds the pull request as `BLOCKED`, so Admiral neither merges nor auto-merges it and shows it held. The missing checks aren't in the check rollup, so Admiral can't name them or wake a ship for them.
- A push, an update from `main` or a rebased stack leaves a head with no macOS checks, and a pass older than seven days no longer counts: the run is started again.
- Every layer of a GitHub stack has the requirements of the bottom PR's base, so each needs its own run. A chain of pull requests without a GitHub stack requires the checks only of the one that targets `main`.
- For pull requests already open when this lands: a head whose macOS checks passed keeps them for the seven days; one into `main` needs the label after its next push; one whose base and own branch both lack the new `macos.yml` still runs macOS on every push and ignores the label until either has the change.

Amended 2026-12-28: the repository has no `run-macos` label, so `gh pr edit --add-label run-macos` fails with `'run-macos' not found`. The engineer chose to correct the instructions rather than create it. `macos.yml` never reads the label's name, so whoever finishes a pull request adds any label the repository already has that fits it, such as `bug`, `enhancement` or `documentation`, removing it first if the pull request has it. The trigger is unchanged.
