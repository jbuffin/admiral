# 52. A ship finds a second repo in its fleet's search roots

Status: accepted

## Context

A quick ship works in a worktree Admiral made under `$ADMIRAL_HOME/worktrees/` ([ADR 0043](0043-an-idea-in-the-chat-becomes-a-pr-with-no-questions-on-the-way.md)). When its work needed a second repository, it looked beside its working directory, found nothing there and cloned into Admiral's worktrees directory, though its fleet already held a clone in a search root. Admiral told the ship nothing about its fleet's search roots or clone root.

## Decision

**Admiral gives every ship (a restricted ship excepted) its fleet's roots in its environment, and the launch that makes a worktree carries a rule in its launch text for reaching a second repository: look in the search roots, make a worktree of an existing checkout, clone into the clone root only when none exists.**

- `ADMIRAL_SEARCH_ROOTS` and `ADMIRAL_CLONE_ROOT` are Admiral's names, and a crew boat keeps its ship's values.
- The launch text's `## Other repositories` section names the worktree and its session, so the second repo's worktree is `<worktrees dir>/<session>-<repo>` on `admiral/<session>`.
- A restricted ship gets neither name and no section.

## Considered options

- **Env and a launch-text rule** (chosen). The engineer chose it. The repository isn't known at launch, so Admiral can't make the second worktree itself, and the ship already has git.
- **An `admiral repo` command** that finds or clones a repository and makes the worktree. More to build and keep, and the ship still has to learn to call it.
- **Admiral makes the second worktree at launch.** It can't: only the work shows which repository is needed.

## Consequences

- ADR 0043 preferred an Admiral worktree to "the launch text asking the ship to make one", because that is a prompt rule on an unattended ship. This rule is that kind, accepted for the second repository only, where Admiral can't know the repository in advance. The ship's own worktree stays Admiral's.
- The second repo's worktree isn't removed at return to port, and nothing else removes it. A follow-up can.
- A relaunch gets no new section. A woken ship starts a fresh session without its earlier conversation, so it has the two env names but not the section. Adding the rule to wake launches is a follow-up.
