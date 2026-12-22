# 78. Admiral adds reviewer instructions to Copilot's settings when the engineer clicks Add

Status: accepted, amends [ADR 0046](0046-allow-rules-are-admirals-added-to-ships-at-launch.md) (a second exception to never writing a harness's own config)

## Context

Copilot's reviewer, the judge behind its assisted permissions, caused 65 of the 75 shell prompts a person answered on the engineer's Mac from December 1 to 22, 2026 ([#1603](https://github.com/jbuffin/admiral/issues/1603)). Many were routine reads in another checkout, such as `git -C <dir> remote get-url origin`. An allow rule can't answer those: on Copilot 1.0.129 `shell(git ls-tree)` doesn't match `git -C <dir> ls-tree`, and `shell(git -C)`, which does, allows every git command.

The reviewer takes custom instructions, but only from `assistedApprovalInstructions` in the user's `settings.json`. There is no launch flag or environment variable for them, and a repository's settings can't supply them.

## Decision

**Admiral offers fixed reviewer instructions for each Copilot home, and writes them to its `settings.json` only when the engineer clicks Add in the fleet's Preferences.**

- **What they allow:** routine inspection in any local checkout or repo: `git status`, `log`, `diff`, `show`, `ls-tree`, `rev-parse`, `fetch` from an existing remote and `remote get-url`, and `gh pr view` and `gh issue view`. They say that pushes, creating PRs, merges, deletes, publishing and secret reads still need a person.
- **What the engineer confirms:** the text states that remote URLs on this machine hold no credentials. Preferences shows the exact text, and says it affects every Copilot session that uses that home, before Add.
- **What Admiral touches:** one marked block inside `assistedApprovalInstructions`. The engineer's own text and every other setting stay as they are, and Remove takes out only the block.
- **When:** only on Add or Remove. A launch never writes it, and AdmiralBot and ships can't.

## Considered options

- **Write on a click** (chosen). It reaches the only place Copilot reads, and the engineer sees the text and its reach first.
- **Write at launch.** No setup, but it would change sessions outside Admiral without asking.
- **Show the text to copy by hand.** It keeps ADR 0046 whole, but Admiral couldn't tell whether the text is there, is out of date or was removed.
- **A Copilot home per ship.** It would keep the change to ships, but splits sign-in, sessions and plugins from the engineer's own.

## Consequences

- The reviewer is a model, so the instructions make a prompt less likely but promise nothing, and they are not a security boundary. In a small test the remote URL read went from asked 3 of 3 times to approved 3 of 3, and a push was asked 2 of 2 times with and without them. Repeat the test before changing the text.
- Fleets that share a Copilot home share the instructions, so Add or Remove in one shows in the others.
- They do nothing in a session that isn't in assisted mode.
