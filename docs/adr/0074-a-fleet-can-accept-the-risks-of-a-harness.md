# 74. A fleet can accept the risks of a harness

Status: accepted. Amends [ADR 0063](0063-claude-ships-on-windows-run-bash-only-and-the-guard-reads-only-bash.md) (autopilot also runs on an accepted harness, and any future Codex or Copilot hook that denies a call has three constraints), [ADR 0034](0034-autopilot-is-a-launch-mode-not-a-view-setting.md) and [ADR 0035](0035-harness-features-follow-probed-capabilities.md) (the autopilot and crew-boat gates pass on an acceptance) and [ADR 0041](0041-admiralbot-sends-scouts-quick-ships-and-commodore-ships.md) (a scout also runs on an accepted harness).

## Context

Admiral refuses a harness where it is less safe: Codex and Copilot ships can't run autopilot, their crew boats are refused to an autopilot caller, and they can't run a scout ([ADR 0034](0034-autopilot-is-a-launch-mode-not-a-view-setting.md), [ADR 0035](0035-harness-features-follow-probed-capabilities.md), [ADR 0041](0041-admiralbot-sends-scouts-quick-ships-and-commodore-ships.md)). That has proved more cautious than the harnesses need. The map for [Copilot and Codex parity](https://github.com/jbuffin/admiral/issues/1190) decided that the engineer accepts a harness's risks once per fleet, after seeing them spelled out, and Admiral then stops refusing. [#1220](https://github.com/jbuffin/admiral/issues/1220) decided what the acceptance holds and when it stops counting, and [#1221](https://github.com/jbuffin/admiral/issues/1221) what it changes on Windows.

## Decision

**A recorded acceptance of a harness's risks passes the safety gates that would refuse that harness.**

### The record

- **One acceptance covers one (fleet, harness, platform).** Mac and Windows each have their own.
- **It holds the accepted risk ids, the harness version and the date.** It does not hold a hash of the risk list.
- **Each risk has a stable id.** A risk goes on a platform's list only if it was observed on that platform. A risk that is fixed or removed never asks again. A risk whose behavior gets worse gets a new id.
- **A passing guard probe removes its risk from the list.**

### What the lists hold

[#1222](https://github.com/jbuffin/admiral/issues/1222) words each risk, gives it its id and says which harnesses and platforms it applies to. Windows has its own list:

- **Codex on Windows:** no guard; no OS sandbox for writers; read-only crew boats run interactive without `--ignore-rules`.
- **Copilot on Windows:** no guard; no OS sandbox for writers. The Mac's `git --output=` write risk is not on it: a read-only teammate there uses the `powershell` tool, where Copilot's own parser refuses that flag.
- **Both, on Windows:** the advisor isn't consulted, and `--role` on a crew boat is only a label.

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
