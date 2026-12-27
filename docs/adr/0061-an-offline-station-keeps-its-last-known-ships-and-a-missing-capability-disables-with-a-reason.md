# 61. An offline station keeps its last-known ships, and a missing capability disables with a reason

Status: accepted

## Context

[ADR 0053](0053-stations-are-peers-in-one-paired-group.md) has the station you opened relay every other station's ships. [ADR 0054](0054-stations-pair-with-a-device-code-and-hold-tokens-bound-to-their-mac.md) gates pairing on a shared API version and gates features on capabilities, and it left open what the group shows while a station is offline or has drifted to another version. [ADR 0059](0059-a-ship-stays-on-its-station-for-life.md) settled that a ship on an offline station is never lost and offers no Resume, Wake or Dismiss. The label and load-picker prototypes ([#1083](https://github.com/jbuffin/admiral/issues/1083), [#1088](https://github.com/jbuffin/admiral/issues/1088)) gave an offline station a dashed `offline` pill, dimmed rows and a card that can't be picked. [#1104](https://github.com/jbuffin/admiral/issues/1104) decided the rest.

## Decision

**A station is offline after 30 s without its subscription or a version probe. Every station keeps the offline station's last-known ships and fleets on disk until the station comes back or is unpaired. Anything that needs the offline station, or a capability it lacks, shows disabled with its reason and is never hidden.**

- **One word.** *Offline* everywhere: the pill, the launch-orders card (`Offline · seen 14 min ago`), the Stations page and the banner. "Seen" is the last time a message arrived from that station.
- **When.** A station is offline once its subscription has been down and a version probe has failed for 30 s. Until then its rows look live while the subscription reconnects with backoff.
- **Last-known state.** Each station keeps the others' last-known ships and fleet list on disk, so a restart of the opened station doesn't empty the dashboard. They stay until the station returns or is unpaired, with no time limit.
- **The bridge.** Opening an offline station's ship shows a banner, `Mac Studio is offline · seen 14 min ago`, with what's last known (status, title, PRs, last Needs you) and no conversation or terminal. Admiral never caches a conversation from another station.
- **Inbox.** Needs you items from an offline station stay, dimmed, with answering and approving turned off and the reason shown. They don't count toward the attention count while the station is offline. When it returns they count again, and nothing pushes them again.
- **Fleet switcher.** A fleet that lives only on an offline station stays listed with a dashed station chip and can still be picked. It shows its last-known ships, dimmed, and its chat, sources, campaigns and routines read `Mac Studio is offline` instead of loading.
- **Saying so.** A station going offline adds one Inbox line, `Mac Studio went offline`, the same way for every station, with no push. Each station has at most one such line: another drop updates it (`went offline · 5 times since 12:02`), and if the station comes back first, the line reads `was offline 12:02–1:10`. Tapping the line clears it, and the next drop after that starts a new one.
- **A failed name lookup.** A station whose tailnet name can't be looked up, and that `tailscale status` gives no address for, shows offline with `can't look up <DNS name> · check Tailscale on this computer`. The fault is on this computer, so it adds no `went offline` line. If the name is then looked up and the station still does not answer, the line is added then.
- **A missing capability.** A feature that needs a capability the other station lacks is disabled with its reason, never hidden. On the launch-orders card the figures still show, but the card can't be picked and reads `Update Admiral to launch here`. A relayed action on that station's ships is turned off with `Mac Studio needs an update for this`. The Stations page row gets a `Needs update` badge listing what's missing.
- **No load.** A station whose build reports no load shows `—` for CPU, RAM and SSD with a muted `update to show load`. It can still be picked if it can launch.
- **Another API version.** A station on a different API version counts as offline, with no partial relay. Instead of a seen time, the reason reads `on a different API version · update <the older station>`, and the Stations page says which Mac to update.

## Considered options

- **Keep last-known ships on disk until return or unpairing** (chosen). The dashboard tells the truth about what was running, and unpairing is the one way to drop a gone station's ships, as ADR 0059 already requires.
- **Hide them after a time limit**, behind a "N ships on Mac Studio" stub. A sleeping MacBook's ships would come and go with no change on that Mac.
- **Hold them in memory only.** Restarting the opened station would make the other stations' ships vanish until each one answers again.
- **Hide features a station can't do.** The engineer couldn't tell a missing action from a bug, or learn that an update would bring it back.
- **Relay partially across API versions.** Within one API version every change is additive, and capabilities cover that. Across versions there's no shared protocol to fall back to.

## Consequences

- Each station writes a small store of the others' last-known ships and fleets, and unpairing ([ADR 0060](0060-removing-a-station-ends-its-membership-and-nothing-else.md)) clears a station's entries from it.
- The attention count can drop when a station goes offline and rise again when it returns, with no push.
- A station that drops often produces one Inbox line, not one per drop.
