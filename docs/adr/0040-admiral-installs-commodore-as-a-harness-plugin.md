# 40. Admiral installs Commodore as a harness plugin

Status: accepted, amended 2026-12-03 for Windows (a separate Windows minimum, below which Commodore is disabled), amended by [ADR 0069](0069-the-commodore-sheet-fixes-what-it-finds.md) (a loose copy is moved into a backup and switched to the harness plugin, and AdmiralBot may fix its fleet's Commodore), amended 2026-12-15 (Admiral compares each plugin install with the latest version and offers Update), amended 2026-12-23 (the Windows minimum is 3.10.0, and every harness may lead Commodore there from it)

## Context

Admiral needs Commodore: built-in crew members come from the installed Commodore skill's `crew/`, and Commodore is the default skill on every launch. Until now the engineer installed it by hand, and a fleet without it showed "Commodore not found". [#584](https://github.com/jbuffin/admiral/issues/584) decided how Admiral offers to install it while Commodore stays its own package that works without Admiral.

## Decision

**Admiral installs the `jbuffin/skills` package as the `jasonbuffin@jbuffinskills` plugin, through each harness's own plugin commands, and reads its version from the installed plugin's `.claude-plugin/plugin.json`.**

- **What installs.** The whole package, not Commodore alone: Commodore runs its sibling skills' scripts by relative path, and `crew` ships beside it.
- **How.** `claude plugin`, `codex plugin` and `copilot plugin`: add the `jbuffin/skills` marketplace, then install the plugin, with the fleet's environment so it lands in that fleet's identity at user level. All three harnesses read the package's `.claude-plugin/` manifest. Admiral never runs `npx skills add` and never writes skill files itself.
- **Detected** means a user-level copy or an enabled plugin. A copy in one repo's skills folder doesn't stop the offer.
- **Where it's offered.** In `admiral setup` for each fleet and harness without Commodore, as **Install Commodore** where the launch dialog said "Commodore not found", and in the shell's Commodore badge and sheet beside the version. Nothing is remembered on decline. The setup answers file's `install_commodore` defaults to `false`.
- **Versions.** Admiral carries a minimum Commodore version. Below it, Admiral warns and offers **Update**, and never refuses a launch. The latest version is the `version` in the `plugin.json` of the `jasonbuffin` plugin on the default branch of `jbuffin/skills`; Admiral reads it while the update check is on. A plugin at or above the minimum and below it has an update available, and Admiral offers **Update**. A loose `commodore` skill (from `npx skills` or copied in) has no version Admiral can read: Admiral says so and how to switch, offers no Update and deletes nothing.
- **Updating.** No harness can be relied on to update the `jbuffinskills` marketplace, so Admiral compares each plugin install with the latest version and offers **Update** when it is behind. On all three harnesses **Update** refreshes the marketplace first, then runs the harness's update command; ships already running keep the version they started with. On Claude Code and Copilot, Admiral turns on auto-update for the marketplace it added. Admiral never changes the update setting of a Commodore it didn't install.
- **Engineer only.** Only an engineer's click or setup answer installs or updates. AdmiralBot, routines and ships cannot ([ADR 0023](0023-admiralbot-is-a-coordinator-fenced-to-an-admiral-mcp-server.md)).

## Considered options

- **Each harness's plugin commands** (chosen). Versioned on every harness, updated by the harness, and Admiral owns no files in the identity.
- **`npx skills add`.** Needs Node, records only a folder hash, and Codex and Copilot would have no version to read.
- **A pinned copy shipped with Admiral.** Works offline with a known version, but Admiral would own files in skill folders and Commodore's updates would ride Admiral's releases.
- **An Agent Plugins `plugin.json` at the package root.** Open and versioned, but it only looks one level under `skills/`, so `jbuffin/skills` would have to restructure, and no harness needs it: all three already read `.claude-plugin/`.
- **`metadata.version` in Commodore's `SKILL.md`.** Readable however Commodore was installed, but a second copy of the version to keep in step, and unnecessary once every install is a plugin.

## Consequences

- `skillindex` reads Codex and Copilot plugins, not only Claude's, and a project can't stand in for a user's disabled Commodore plugin on any harness ([ADR 0010](0010-fleets-are-set-up-by-admiral-setup-in-a-json-config.md)).
- Plugin skills are namespaced, so the launch prompt is `$jasonbuffin:commodore` on Codex and `/jasonbuffin:commodore` on Claude Code and Copilot.
- Codex also reads `~/.agents/skills`, so a loose `commodore` there still wins over the plugin until the engineer removes it.

Amended 2026-12-03 ([Windows port spec](https://github.com/jbuffin/admiral/issues/1150)): the `jbuffin/skills` package doesn't run on native Windows yet; its port is [Map: Windows support for the team skills](https://github.com/jbuffin/skills/issues/93), and Admiral's Windows release doesn't wait for it. Admiral carries a **separate Windows minimum Commodore version**. Below it, on a Windows station, Admiral refuses where the Mac only warns: Commodore is disabled with the reason "This Commodore doesn't run on Windows yet", the launch dialog defaults to no skill, and Hand to Commodore, AdmiralBot's Commodore ships, campaign stack launches and Add crew are disabled with the same reason. Install Commodore and Update still run. Only a Claude ship leads Commodore on Windows; Codex and Copilot ships can't take it there. Both are parity exceptions, shown as missing capabilities, and the first lifts once a meeting version exists. The package fixes its own line endings; Admiral adds no install-time workaround.

Amended 2026-12-09 ([ADR 0069](0069-the-commodore-sheet-fixes-what-it-finds.md)): Admiral still deletes nothing, but a switch the engineer or AdmiralBot starts moves a loose copy of the package's skills into a backup under `$ADMIRAL_HOME` and installs the harness plugin. AdmiralBot may install, update or switch its own fleet's Commodore on the engineer's instruction; routines and ships still can't. Copilot also reads `~/.agents/skills`, not only Codex.

Amended 2026-12-15: Admiral no longer leaves updates to the harness. A newer version than the installed one raises an offer to update, and Update refreshes the marketplace before updating the plugin.

Amended 2026-12-23: the Windows minimum is 3.10.0, and from it Claude, Codex and Copilot ships may all lead Commodore on Windows; this replaces the 2026-12-03 rule that only a Claude ship does. Below it the refusal is the same on every harness. A Commodore whose version Admiral can't read is refused on Windows too, and Update runs for it. Requiring Python on Windows for Commodore is separate work ([#1256](https://github.com/jbuffin/admiral/issues/1256)).
