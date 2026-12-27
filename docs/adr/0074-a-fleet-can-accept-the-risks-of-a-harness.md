# 74. A fleet can accept the risks of a harness

Status: accepted, amended by [ADR 0075](0075-a-risk-acceptance-can-be-recorded-from-any-station-in-the-group.md) (the engineer can record an acceptance from any station in the paired group), amended 2026-12-17 (a `linux` platform). Amends [ADR 0034](0034-autopilot-is-a-launch-mode-not-a-view-setting.md), [ADR 0035](0035-harness-features-follow-probed-capabilities.md), [ADR 0041](0041-admiralbot-sends-scouts-quick-ships-and-commodore-ships.md) and [ADR 0063](0063-claude-ships-on-windows-run-bash-only-and-the-guard-reads-only-bash.md) (the autopilot, crew-boat and scout gates also pass on a fleet's accepted risks), and ADR 0063 again for any future Codex or Copilot hook that denies a call, which has three constraints.

## Context

Admiral refuses a harness where it is less safe: Codex and Copilot ships can't run autopilot, their crew boats are refused to an autopilot caller, and they can't run a scout ([ADR 0034](0034-autopilot-is-a-launch-mode-not-a-view-setting.md), [ADR 0035](0035-harness-features-follow-probed-capabilities.md), [ADR 0041](0041-admiralbot-sends-scouts-quick-ships-and-commodore-ships.md)). That has proved more cautious than the harnesses need. The map for [Copilot and Codex parity](https://github.com/jbuffin/admiral/issues/1190) decided that the engineer accepts a harness's risks once per fleet, after seeing them spelled out, and Admiral then stops refusing. [#1220](https://github.com/jbuffin/admiral/issues/1220) decided what the acceptance holds and when it stops counting, and [#1221](https://github.com/jbuffin/admiral/issues/1221) what it changes on Windows.

## Decision

**A recorded acceptance of a harness's risks passes the safety gates that would refuse that harness.**

### Which gates it passes

**A Codex or Copilot ship launches or resumes only while its fleet's acceptance for that harness and platform counts, and the first hand launch without one opens the Accept screen.** An acceptance also passes these gates:

- **Autopilot mode.** It stands in for the guard probe only.
- **Crew boats under autopilot.** A caller in autopilot mode can launch a boat whose harness has a passing guard probe or the fleet's acceptance, checked against the boat's own harness and platform.
- **Scouts.** A scout runs on an accepted harness. With no guard there, only its prompt holds it to changing nothing.

The fleet's advisor check (a judge-capable harness in the fleet), the args allowlist and restricted ships are unchanged. Accepting `advisor-not-consulted` means the ship itself doesn't consult the advisor. It never waives the fleet's check.

### The record

- **One acceptance covers one (fleet, harness, platform).** Mac and Windows each have their own.
- **Only the engineer records one, by their own action on the Accept screen.** AdmiralBot, a ship, a paired station and an unattended launch can't record, extend or re-accept one. They can only leave the Inbox item.
- **The platform is the one the ship or crew boat runs on,** including a launch relayed from another station.
- **It holds the accepted risk ids, the harness version and the date.** It does not hold a hash of the risk list.
- **Each risk has a stable id.** A risk goes on a platform's list only if it was observed on that platform. A risk that is fixed or removed never asks again. A risk whose behavior gets worse gets a new id.
- **A passing guard probe removes its risk from the list.**

### What the lists hold

[#1222](https://github.com/jbuffin/admiral/issues/1222) words each risk, gives it its id and says which harnesses and platforms it applies to:

| id | What it is | Applies to |
| --- | --- | --- |
| `guard-unchecked` | Admiral's guard doesn't check its calls | Codex and Copilot, Mac and Windows |
| `writer-no-sandbox` | Writers run without an OS sandbox | Copilot on Mac and Windows |
| `writer-no-sandbox` | Admiral doesn't make sure writers are sandboxed | Codex on Windows, which has a sandbox of its own that Admiral neither turns on nor checks |
| `codex-reads-home` | Codex's sandbox can read Admiral's home ([ADR 0083](0083-on-windows-a-local-request-is-trusted-only-from-an-unsandboxed-program-of-the-user.md)) | Codex on Windows |
| `readonly-git-output` | A read-only teammate can still write a file | Copilot on the Mac |
| `readonly-codex-rules` | Your Codex allow rules run outside a read-only boat | Codex on Mac and Windows |
| `advisor-not-consulted` | The advisor isn't consulted | Codex and Copilot, Mac and Windows |
| `role-is-label` | A crew member's role is only a label | Codex and Copilot, Mac and Windows |

`readonly-git-output` isn't on the Windows list because a read-only Copilot teammate there uses the `powershell` tool, where Copilot's own parser refuses `git --output=`.

A hook that fails open is not on either list, because no Admiral hook denies a Codex or Copilot call today. It is a constraint on any such hook ([ADR 0063](0063-claude-ships-on-windows-run-bash-only-and-the-guard-reads-only-bash.md)).

### When it stops counting

- **Only on two things:** the engineer withdraws it in Settings, or the list gains a risk it doesn't cover.
- **Nothing else asks again.** A harness upgrade alone doesn't; a new version asks only when it adds a risk, such as a probe that passed on the old version failing on the new one. A Windows station joining doesn't, and there is no expiry. The date is for the engineer to read.
- **A new platform asks at the first launch that needs it.** The first hand launch of that harness on that platform in that fleet opens the Accept screen.

### What happens without one

The same applies whether there never was an acceptance or it stopped counting. It gates launches only.

- **Running ships and crew boats keep running unchanged.** Their flags were set at launch.
- **New launches, resumes and a running ship's new crew boats are refused, and each says why.**
- **A crew boat is checked against its own harness and platform.** A Claude ship's Copilot crew boat on Windows needs the fleet's Copilot-on-Windows acceptance.
- **A lead whose crew boat is refused stops its run and says why.** It never downgrades quietly.
- **An unattended launch (autopilot, routine, order source or AdmiralBot) doesn't launch.** It says why in the Inbox, with an Accept action, and never falls back to a quieter launch.
- **Before a withdrawal, the Settings row shows how many ships are running under the acceptance,** so the engineer can stop them by hand.

### What it doesn't lift

**Acceptance lifts safety refusals only.** What Admiral can't do on a harness stays disabled with its reason, even on an accepted fleet: restricted ships, attach, Commodore on Codex and Copilot ships, and the Codex chat without Developer Mode. Restricted ships stay Claude-only on the Mac until another harness's sandbox probe passes ([ADR 0026](0026-untrusted-work-runs-on-a-restricted-ship.md)), and no harness runs one on Windows ([ADR 0063](0063-claude-ships-on-windows-run-bash-only-and-the-guard-reads-only-bash.md)).

## Considered options

- **Accept a harness's risks once per fleet and platform** (chosen). The engineer decides, and can answer differently for a work fleet and a personal one.
- **Keep refusing the harness until its probes pass.** Nothing new to build, but Admiral stays more cautious than the harnesses need.
- **Keep a hash of the risk list.** Any change to the list would ask again, including a fix that removes a risk.
- **Ask again on every harness upgrade, or expire the acceptance.** It would ask with no new risk to show.
- **Stop running ships when an acceptance stops counting.** Their flags were set at launch, and the engineer can stop them by hand.

## Consequences

- On an accepted harness with no proven guard, an autopilot ship and a scout run with no guard that checks their calls. What a scout may not change, and that an autopilot ship never merges, rest on the prompt.
- Adding a risk to a list stops every acceptance that doesn't cover it, so the next launch in each of those fleets asks again.

Amended 2026-12-17 ([Linux port spec](https://github.com/jbuffin/admiral/issues/1512)): **risk acceptance gains a `linux` platform.** Its id is the GOOS value, as `darwin` and `windows` are in code. It has its own Codex and Copilot lists. Claude stays ungated. Each list holds the three risks that come from Admiral itself: the unchecked guard, the missing advisor and a role being a label. Three more are included because their cause doesn't depend on the OS, until a Linux probe proves otherwise: writers running without an OS sandbox and a read-only teammate's `git log --output` on Copilot, and Codex allow rules running outside a read-only boat. Decided 2026-12-19. A fleet that had accepted the earlier Linux list is asked again for those, since the record counts only while it covers every risk on the list. A platform with no list at all, which only a future GOOS would be, has nothing to accept and counts as accepted. This supersedes three lines above: "Mac and Windows each have their own" means each platform has its own, including Linux; "either list" means any platform's list; and "A Windows station joining doesn't" means no station joining asks, whatever its platform. The first hand launch of a harness on a new platform still asks.
