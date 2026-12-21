# 26. Work from untrusted text runs on a restricted ship that cannot push

Status: accepted, amended by [ADR 0038](0038-a-restricted-clone-is-scanned-for-planted-git-before-admiral-runs-git-in-it.md) (a kept clone is scanned for a git carrier at any depth, and Promote refuses one; the profile denies creating a `.git` below any writable root) and [ADR 0063](0063-claude-ships-on-windows-run-bash-only-and-the-guard-reads-only-bash.md) (no restricted ships on Windows) and ADR 0038's 2026-12-21 amendment (on Linux a nested `.git` can land, so a git guard refuses every git Claude Code runs outside the sandbox)

## Context

[ADR 0025](0025-outside-events-are-quarantined.md) keeps the Lookout away from tools, but the ship it leads to still has to read the event to act on it. A ship holds the repo, which is private data, so the event's text could steer it into sending that data out. The research in [#219](https://github.com/jbuffin/admiral/issues/219) ([note](../research/worker-guardrails.md)) proposed cutting the send-out leg instead of the data, and [#224](https://github.com/jbuffin/admiral/issues/224) decided how far.

## Decision

**A ship launched from untrusted text (A3) runs on a restricted profile that cannot send anything out, in any fleet. Pushing and PRs start only from a new normal ship the engineer promotes.**

- **The untrusted text is a file.** Go builds the ship's prompt from the routine's template, which names `.admiral/untrusted/event.md` as text written by others, to be treated as data. The raw event goes in that file, never on the command line.
- **Two levels.**
  - **Investigate**: read-only, ending in a report.
  - **Draft fix**: writes inside its worktree and commits locally only.
- **No way out.** On both levels the network is limited to package registries, there is no GitHub token, and web tools, MCP, `git push` and `gh` writes are denied. The sandbox fails closed. A restricted ship never pushes, in any fleet, so Home has no draft PR either.
- **Claude Code only, for now.** On Claude Code the profile is `--permission-mode dontAsk` with Edit allowed in the worktree (Claude Code ignores `Write(...)` rules), `--setting-sources project`, a sandbox that fails if unavailable with no unsandboxed commands, `network.allowedDomains` limited to package registries, and `WebFetch`, `WebSearch`, `mcp__*`, `Bash(git push *)` and `gh` writes denied. Never `auto` or `bypassPermissions`. Codex comes once its `workspace-write` diff-only ending has been tried, a build task. Copilot stays out until a sandbox flag is confirmed.
- **Autopilot mode too.** A restricted ship is an unattended launch, so it runs in autopilot mode ([ADR 0034](0034-autopilot-is-a-launch-mode-not-a-view-setting.md)) with the restricted profile on top: the guard and the advisor run, and every restriction above still holds. Decided by the engineer while this was recorded (2026-11-10).
- **Without a capable harness.** Where no harness in the fleet can run a restricted ship, A3 drops to A1 (propose) and never rises to A4. A Draft fix routine shows as reduced to Propose ([#241](https://github.com/jbuffin/admiral/issues/241)).
- **Promote** starts a new normal ship from the trigger-log record, and counts as a T0 act. It takes the restricted ship's local commits or diff as its starting point and never continues the tainted session. Pushing and PRs start here. The reviewer doesn't run on it.

## Considered options

- **No push in any fleet** (chosen). A push is a way to send data out, so allowing one only at Home would leave the leg open where it is easiest to forget.
- **A draft PR at Home from an `admiral/*` branch.** Convenient, but it needs a push rule in the guard and reopens the way out.
- **Promote continues the same session.** Faster, but its context already holds the untrusted text.

## Consequences

- Amends [ADR 0013](0013-each-harness-starts-with-the-prompt-on-its-command-line.md): a worker-launched ship's prompt is built by Go from a template, and the outside text it acts on goes in a file in the checkout, not on its command line.
- A Draft fix ends in local commits. Someone has to Promote it before anything reaches GitHub.
- The registry allowlist still lets a determined ship upload to a registry with a token it was given, and the deny rules on `npm publish`, `cargo publish` and `gem push` raise the cost but are not a boundary. A restricted ship is given no token, so the exposure is a token an injected instruction finds in the checkout.
- A fleet whose only harnesses are Codex or Copilot gets proposals, not restricted ships, until those harnesses are proven.

Amended 2026-12-03 ([Windows port spec](https://github.com/jbuffin/admiral/issues/1150)): Claude Code has no sandbox on native Windows, so the restricted profile can't fail closed there ([ADR 0063](0063-claude-ships-on-windows-run-bash-only-and-the-guard-reads-only-bash.md)). On a Windows station no harness can run a restricted ship, so every fleet takes the fallback above: A3 drops to A1 (propose), and a Draft fix routine shows as reduced to Propose. The restricted temp link has no Windows form and stays out of the Windows build. This is a parity exception, shown as a missing capability.

Amended 2026-12-21 ([ADR 0038](0038-a-restricted-clone-is-scanned-for-planted-git-before-admiral-runs-git-in-it.md)): Claude Code's sandbox on Linux does not apply the profile's `**` glob deny paths, so a restricted ship there can create a nested `.git`. A restricted Claude launch on Linux therefore puts a git guard, a `git` that refuses every call, first on the ship's `PATH`, and the restricted probe passes on Linux when Claude Code's own git went through it. Restricted ships run on Linux, as on macOS; a failed probe still makes a fleet fall back to Propose. Claude Code on Linux loses the git context in its system prompt: the ship's own sandboxed git still works.
