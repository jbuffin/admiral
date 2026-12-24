# 83. A pull request merges only when its branch is up to date with main

Status: accepted

## Context

A `pull_request` run tests the pull request merged with `main` as it was when the run started. The ruleset let a pull request merge on those checks however far `main` had moved since, so two changes that each passed could fail together. That broke `main` twice on 2026-12-24:

- [#1682](https://github.com/jbuffin/admiral/pull/1682) merged 31 commits behind `main` and landed as `2dae4329c`. It started `gh` in a way that guard tests added after its checks ran refuse, and its fake `gh` had no `.exe` name for the package's newly added Windows run. `ubuntu`, `windows` and `linux-e2e` failed ([CI](https://github.com/jbuffin/admiral/actions/runs/51610501539), [Linux](https://github.com/jbuffin/admiral/actions/runs/51610501523)).
- The stack of [#1680](https://github.com/jbuffin/admiral/pull/1680) and [#1683](https://github.com/jbuffin/admiral/pull/1683) merged behind `main` and landed as `dd7a301fb` and `f84794572`. #1683 added a test without a field that [#1686](https://github.com/jbuffin/admiral/pull/1686) had just made required, and the typecheck in `ubuntu` failed ([CI](https://github.com/jbuffin/admiral/actions/runs/51610726380)). The other failures on that commit were #1682's, already on `main`.

It had happened before: on 2026-12-21 [#1598](https://github.com/jbuffin/admiral/pull/1598) passed with `docs/agents/testing/fakes.md` just under its size limit, one commit behind `main`, and landed over it as `d8ba3334a` ([CI](https://github.com/jbuffin/admiral/actions/runs/50853943893)). In all three, the tree that failed on `main` is the one an updated branch would have checked.

Not every failure on `main` is this one. Those at `cee948774` (2026-12-22) and `7d6ac9a43` (2026-12-14) were not caused by a stale branch, and this decision doesn't prevent their like.

## Decision

**The ruleset on `main` requires a branch to be up to date before it merges** ("Require branches to be up to date before merging"). The engineer turns it on; nothing in the repository can. "The merge gate" in [`AGENTS.md`](../../AGENTS.md#the-merge-gate) has the order to work in.

## Considered options

- **Require up-to-date branches** (chosen). GitHub enforces it for every way of merging.
- **Leave it off.** `main` keeps breaking this way, and every pull request whose checks run meanwhile is red until it is fixed.
- **A cheaper required check that re-runs `make check` on each open pull request merged with the new `main`.** It would have caught the guard tests, the missing field and the size limit, but not the Windows-only failures, and it is another workflow to keep, with a run for each open pull request after each merge.
- **A refusal in Admiral's own merge action.** It doesn't cover GitHub's merge button or `gh pr merge`.
- **A merge queue.** GitHub offers it to organization-owned repositories only.

## Consequences

- After each merge into `main`, every other open pull request into it is behind. Before it can merge it needs an update, new checks and a new macOS run: by recent job times about 15 minutes, then about 20, before any queueing.
- One that loses that race to another merge does it again. With many open pull requests, if each is updated after every merge, the runs grow roughly with the square of their number. Admiral's wake, below, pushes moored ships toward that.
- This weakens what [ADR 0081](0081-the-macos-checks-start-from-a-label.md) set out to get, one macOS run per pull request. Its decision stands.
- A GitHub stack doesn't avoid the cost: a rebase onto `main` gives every layer a new head, and every layer needs its own macOS run.
- Admiral wakes a moored ship that can resume when GitHub reports its pull request `BEHIND`, after the wake debounce, and again after a later merge only if a poll of the moored ship saw the pull request not behind in between. A ship with no resume text is not woken for this. An upper layer of a stack is likely not woken either, since Admiral reads the rule from that layer's own base branch; the bottom layer is.
- Admiral's **Update branch** makes a head with no macOS checks, and Admiral neither starts them nor wakes a ship for them, so the pull request stays held until someone adds the label. It refuses a stack layer.
- A pull request that is behind and also lacks its macOS checks may be reported as `BLOCKED` rather than `BEHIND`; which one GitHub gives is not confirmed. If it is `BLOCKED`, Admiral does not wake a ship for it and Update branch refuses it.
- Auto-merge waits while a pull request is behind.
