# 65. A campaign runs a capped number of ships at once

Status: accepted

## Context

A campaign commitment launched every ready Without-you child at once ([ADR 0027](0027-campaigns-are-read-from-githubs-issue-tree.md)). The only brake was the station's `max_ships` ([ADR 0034](0034-autopilot-is-a-launch-mode-not-a-view-setting.md)), so one wide campaign could take every autopilot slot. This amends 0027's "Working a campaign" rule.

## Decision

**A campaign commitment launches a child only while fewer of that campaign's ships are running than its cap.**

- **The default** is the top-level `campaign_max_ships` (3, from 1 to 100), "Ships per campaign" in Preferences.
- **The campaign's own Ships per campaign**, from 1 to 100, replaces the default for that campaign, above or below it. It is stored with the followed campaign; clearing it returns to the default.
- **Running** is a child the commitment launched, With-you ones included, whose ship is underway, needs you or is still launching. A held child is marked waiting and launches when one of those ships stops running.
- **Commitment launches only.** A hand launch from the campaign page is neither counted nor blocked.
- **`max_ships` still applies on top**, unchanged. Preferences calls it "Autopilot ships at once".
- With-you children count and wait like the rest: nothing is proposed while the campaign is at its cap, and a yes that arrives at the cap is kept until a slot frees. A campaign never runs more ships than its cap.

The cap is a station setting, not a Limit. Limits govern work started by outside events, fleet by fleet; a campaign is the engineer's own work, and the cap shares out the station's slots beside `max_ships`. The per-routine cap that 0034 left to a later Limit is a different thing and stays open.

## Considered options

- **A station default with the campaign's own Ships per campaign** (chosen).
- **A per-fleet Limit.** It would sit among rules for outside events, and a fleet is not what competes for slots.
- **Only `max_ships`.** One campaign could still fill every slot.

## Consequences

- A campaign now works through its ready children in tree order, a few at a time.
- Lowering a cap stops nothing already running; it only holds later launches.
