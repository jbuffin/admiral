# 85. A pull request merges up to date with main, and macOS runs on every push

Status: accepted, amended by [ADR 0088](0088-a-pull-request-may-merge-behind-main.md) (a branch needn't be up to date to merge; macOS still runs on every push). Supersedes [ADR 0081](0081-the-macos-checks-start-from-a-label.md)

## Context

A `pull_request` run tests the pull request merged with `main` as it was when the run started. The ruleset let a pull request merge on those checks however far `main` had moved since, so two changes that each passed could fail together. That broke `main` twice on 2026-12-24:

- [#1682](https://github.com/jbuffin/admiral/pull/1682) merged 31 commits behind `main` and landed as `2dae4329c`. It started `gh` in a way that guard tests added after its checks ran refuse, and its fake `gh` had no `.exe` name for the package's newly added Windows run. `ubuntu`, `windows` and `linux-e2e` failed ([CI](https://github.com/jbuffin/admiral/actions/runs/51610501539), [Linux](https://github.com/jbuffin/admiral/actions/runs/51610501523)).
- The stack of [#1680](https://github.com/jbuffin/admiral/pull/1680) and [#1683](https://github.com/jbuffin/admiral/pull/1683) merged behind `main` and landed as `dd7a301fb` and `f84794572`. #1683 added a test without a field that [#1686](https://github.com/jbuffin/admiral/pull/1686) had just made required, and the typecheck in `ubuntu` failed ([CI](https://github.com/jbuffin/admiral/actions/runs/51610726380)). The other failures on that commit were #1682's, already on `main`.

It had happened before: on 2026-12-21 [#1598](https://github.com/jbuffin/admiral/pull/1598) passed with `docs/agents/testing/fakes.md` just under its size limit, one commit behind `main`, and landed over it as `d8ba3334a` ([CI](https://github.com/jbuffin/admiral/actions/runs/50853943893)). In all three, the tree that failed on `main` is the one an updated branch would have checked.

[ADR 0081](0081-the-macos-checks-start-from-a-label.md) had moved the macOS checks from every push to a label added just before the merge. That made the gate depend on a step someone must remember, and the `run-macos` label did not exist in the repository when this was decided, so its documented commands failed. It did not cause the two breaks: `ubuntu`, `windows` and `linux-e2e`, which failed on `main`, run on every push.

The engineer requires a gate with no label to add and no step to remember.

Not every failure on `main` is this one. Those at `cee948774` (2026-12-22) and `7d6ac9a43` (2026-12-14) were not caused by a stale branch, and this decision doesn't prevent their like.

## Decision

**A pull request into `main` merges only when its branch is up to date with `main` and every check, macOS included, passed on that commit.**

- **The ruleset on `main` is to require branches to be up to date before merging.** The engineer turns it on after this change merges; nothing in the repository can. "The merge gate" in [`AGENTS.md`](../../AGENTS.md#the-merge-gate) states the rule for whoever finishes a pull request.
- **A pull request runs `macos.yml` on every push**, like the other checks. Neither job has a job-level `if:`, since a skipped job counts as passed.

## Considered options

- **Require up-to-date branches and run macOS on every push** (chosen). GitHub enforces the first for every way of merging, and nothing has to be started by hand.
- **A merge queue.** It tests each pull request against what `main` will be, without the author updating branches. GitHub offers it to public repositories that an organization owns, so this user-owned repository can't have one today. Moving it to a free organization would allow it; the engineer chose not to for now.
- **Run macOS on every push and nothing else.** A branch behind `main` could still merge.
- **Require up-to-date branches and keep the label.** Every update would need the label again.
- **Leave the up-to-date rule off.** `main` keeps breaking this way, and every pull request whose checks run meanwhile is red until it is fixed.
- **A cheaper required check that re-runs `make check` on each open pull request merged with the new `main`.** It would have caught the guard tests, the missing field and the size limit, but not the Windows-only failures, and it is another workflow to keep, with a run for each open pull request after each merge.
- **A refusal in Admiral's own merge action.** It doesn't cover GitHub's merge button or `gh pr merge`.

## Consequences

- macOS is slow again. GitHub runs 5 macOS jobs at once on this kind of account and each push uses 2. Before the label, from 2026-12-20 to 2026-12-24, the latest 40 successful macOS runs typically waited 35 to 45 minutes for a runner, at the longest over 3 hours, then ran each job in 16 to 19. The latest 100 took a median of 72 minutes from start to finish and 165 at the 90th percentile.
- After each merge into `main`, every other open pull request into it is behind. Before it can merge it needs an update and every check again, macOS wait included.
- One that loses that race to another merge does it again. With many open pull requests, if each is updated after every merge, the runs grow roughly with the square of their number. Admiral's wake, below, pushes moored ships toward that.
- A GitHub stack doesn't avoid the cost: a rebase onto `main` gives every layer a new head, and every layer runs its own checks, two macOS jobs included.
- Admiral's **Update branch** starts every check, macOS included: it pushes with the token of the fleet's `gh` sign-in, so GitHub's limits on events made with a workflow's `GITHUB_TOKEN` don't apply. It refuses a stack layer.
- Admiral wakes a moored ship that can resume when GitHub reports its pull request `BEHIND`, after the wake debounce, and again after a later merge only if a poll of the moored ship saw the pull request not behind in between. A ship with no resume text is not woken for this. An upper layer of a stack is likely not woken either, since Admiral reads the rule from that layer's own base branch; the bottom layer is.
- A pull request that is behind while its checks are still running may be reported as `BLOCKED` rather than `BEHIND`; which one GitHub gives is not confirmed. While it is `BLOCKED`, Admiral does not wake a ship for it and Update branch refuses it.
- Auto-merge waits while a pull request is behind.
