# 58. A station delivers the group's pushes to its own devices

Status: accepted; amended 2026-12-31 (a window holds a push only while its station is connected both ways, and a received push carries no counts); amended 2027-01-01 (each station counts its own Badge count); amended 2027-01-02 (a fleet's Usage page shows the station the fleet is on)

## Context

A device, the AdmiralBot app included, pairs with one station ([ADR 0032](0032-devices-pair-for-their-own-tokens-and-the-api-is-versioned.md)), while the dashboard and the Inbox show the ships of every station ([ADR 0053](0053-stations-are-peers-in-one-paired-group.md)). A Web Push subscription takes pushes signed only with the VAPID key it was made with, and each station has its own key ([ADR 0033](0033-pushes-are-web-push-from-the-mac-with-no-hosted-relay.md)), so no station can push to another station's devices. Each station also sees only its own windows when it decides whether the engineer is watching, and only its own sessions' usage and quota. It knows a harness login by its directory, not by the account behind it.

## Decision

**The station where an event happens decides whether it pushes; each station delivers every push of the group to its own paired devices. Usage, quota and worker spend stay per station.**

- **Deciding.** The ship's or fleet's own station applies ADR 0033's rules and its fleet's **Notify** switch, then sends the push over the station link. A crossed ship's report turn belongs to the fleet it was launched from ([ADR 0056](0056-each-station-keeps-its-own-fleets-and-a-link-only-lets-ships-cross.md)), so that fleet's station pushes AdmiralBot's reply.
- **Delivering.** Each station sends every push it decides or receives to its own subscribed devices and followers. No VAPID key or subscription leaves its station.
- **Watching.** Presence spans the group: a visible window used in the last ~2 minutes on any station holds every push, and that window plays the chime and shows the toast.
- **Attention count.** One count for the group, the same on every station; a crossed ship counts once.
- **Tapping a push** opens the device's own station at that item or ship, keyed by (station, session), and an answer goes through the relay.
- **The AdmiralBot app** reaches every fleet's chat and voice calls through its own station.
- **A device paired with two stations** gets every push twice. Admiral allows it and does not warn.
- **A device's station offline.** The device gets no pushes from the group until its station is back; nothing delivers in its place.
- **Usage.** A ship's usage stays with the ship. The usage page and its quota show only the station the engineer opened, as Preferences does, with no totals across the group. Logins are not matched by account across stations, so a shared login is never counted twice, and a fleet's quota hold reads its own station's quota. _Amended below: a fleet's Usage page shows the station the fleet is on._
- **Worker spend** stays per fleet on its own station, with no total or cap across the group. (Amended 2026-12-09: the daily worker spend cap was removed, see [ADR 0025](0025-outside-events-are-quarantined.md).)

## Considered options

- **The deciding station pushes to its own devices only.** A phone paired with one Mac would never hear about another Mac's ships.
- **One VAPID key and every subscription shared across the group.** The origin station could push to any device, but push secrets would be copied between Macs, and the watching rule would still need presence across the group.
- **Each station delivers to its own devices** (chosen). Delivery reuses the relay every station already keeps to the others, and the decision stays with the one station that sees the event.
- **Quota matched by the harness account ID** across stations. It shows one plan per account, but adds reading account files and merging readings for a figure that is not critical; per station is enough for now.

## Consequences

- Amends ADR 0033: delivery and the watching rule span the group, and a station may deliver a push another station decided.
- A station keeps its link to every other station open while no browser is open, so pushes reach its devices.
- The engineer pairs a phone with the station that stays on; a sleeping station silences its devices.
- The same account on two stations shows two quotas, each from its own sessions, and one station's quota hold does not see the other's use.

Amended 2026-12-31 ([Pushes reach every station's devices](https://github.com/jbuffin/admiral/issues/1133)): a station sends its decision on the socket each other station holds to it, so two limits narrow the above. A window on another station holds a push only while that station is connected both ways, and a received push carries no attention or badge count, since each station counts the group itself. A paired station can hold or flood another's pushes; removing it ends that.

Amended 2027-01-01 ([Record that the unread badge is kept per station](https://github.com/jbuffin/admiral/issues/1815)): the attention count is the same on every station while they're connected, but the Badge count, the number shown, counts what hasn't been viewed on the station the device opened, so it can differ between stations. Viewed marks don't spread: a device uses one station, and sharing them would add another group-wide store to keep in step. This also narrows ADR 0033's amendment of 2026-12-09. Details are in [`docs/api.md`](../api.md) under `POST /api/inbox/viewed` and **The badge**.

Amended 2027-01-02 ([Record that a fleet's Usage page shows the station the fleet is on](https://github.com/jbuffin/admiral/issues/1839)): there are two usage pages, and only the all-fleets Usage page is limited to the station the engineer opened. A fleet's Usage page, quota included, shows the station that fleet is on, read through the relay when that is another station, and that fleet's Preferences work the same way. No figure is added across stations. Viewing another station's fleet should be the same as being connected to that station, and [#1574](https://github.com/jbuffin/admiral/pull/1574) made it so after this record was written.
