# 60. Removing a station ends its membership and nothing else

Status: accepted

## Context

[ADR 0054](0054-stations-pair-with-a-device-code-and-hold-tokens-bound-to-their-mac.md) gives each station row a Remove action and `admiral stations remove`, but leaves open what removal does. By then a station has ships the other stations show, issue and PR claims the group respects ([ADR 0056](0056-each-station-keeps-its-own-fleets-and-a-link-only-lets-ships-cross.md), [ADR 0059](0059-a-ship-stays-on-its-station-for-life.md)), links to fleets on other stations, ships that crossed those links in both directions, tokens on every other station, and devices that hear the group's pushes through it ([ADR 0058](0058-a-station-delivers-the-groups-pushes-to-its-own-devices.md)). ADR 0059 makes unpairing the only way to drop the ships of a station that never comes back. [#1105](https://github.com/jbuffin/admiral/issues/1105) decided what removal does.

## Decision

**Removing a station takes it out of the group and changes nothing on it. Each side stops seeing and honoring the other. The removed Mac keeps running its own ships alone, and no ship is stopped, dismissed or moved.**

- **Who removes.** Any station can remove any other with **Remove** on the Stations page or `admiral stations remove`. A station can also leave with **Leave group** on its own Stations page. Removal is never refused, even for the home station or an offline Mac, and there is no undo. The confirmation names what stops showing ("12 ships, 3 moored, stop showing here; they keep running on MacBook Pro").
- **It spreads.** Removal is a change to the group's membership. A member that is unreachable at the time applies it when it comes back. A removed Mac that was offline learns of it when its station tokens are refused, and from then on it runs alone. Each member that applies a removal passes it on, so a station that joined through a member who had not heard still learns of it.
- **Its ships.** Every remaining station drops the removed station's ships from its dashboard and Inbox at once, moored, lost and offline ones included. On the removed Mac they run on untouched.
- **Claims end with membership.** The removed station's issue claims and moored-PR claims stop counting for the group, so a launch no longer asks for **Launch anyway**. If the removed Mac is still running, its moored ships keep following their PRs. A ship in the group may then follow the same PR, and Admiral allows that across a group boundary.
- **Links and crossed ships.** Its fleets leave every link they are in. A link left with fewer than two fleets is deleted; one that still joins two or more remaining fleets stays.
  - A ship launched from a remaining fleet onto the removed station runs there, so it drops out with that station's other ships. The launching fleet treats it as dismissed. Commitments drop it, and a campaign child it held goes back to unclaimed unless it already has a PR.
  - A ship launched from the removed station's fleet onto a remaining station keeps running where it is. The fleet it is docked in on that station takes it over for automation.
- **Tokens.** Each side deletes the station tokens it minted for the other and the ones it holds. When the removed Mac is offline, the group deletes its side alone.
- **Devices.** A device paired with the removed Mac stays paired with it, and it sees and hears only that Mac from then on. Devices on remaining stations stop getting its pushes. No device is warned.
- **On the removed Mac.** Its Stations page shows only This Mac and one line: "Removed from the group by Mac Studio on 3 Dec". Its home station clears, so its launches run on it ([#1084](https://github.com/jbuffin/admiral/issues/1084)).
- **Pairing again** is a fresh join. Nothing is restored: links are offered again at the first launch across, and the station's name starts again as the Mac's computer name. Adding a station its sponsor still lists refreshes the pairing and keeps its links; in every other case the station clears its old group before it joins.

## Considered options

- **End membership only** (chosen). The removed Mac is a whole Admiral before and after, so removing it, even by mistake, loses no work. A second pairing repairs it.
- **Stop or dismiss its ships on removal.** Dismissing them ends sessions the engineer may still want on that Mac. An offline Mac can't be reached to do it anyway.
- **Keep its ships listed as offline after removal.** That leaves the ships of a Mac that is gone for good on the dashboard indefinitely, and ADR 0059 makes removal the way to clear them.
- **Keep its claims until it acknowledges removal.** A Mac that never comes back would then hold its issues and PRs forever.
- **Restore links and names on a second pairing.** Each station would have to remember a removed station, and a Mac returning after months would bring back links the engineer no longer means.

## Consequences

- Completes [ADR 0054](0054-stations-pair-with-a-device-code-and-hold-tokens-bound-to-their-mac.md)'s Remove. Amends [ADR 0056](0056-each-station-keeps-its-own-fleets-and-a-link-only-lets-ships-cross.md): a crossed ship's owning fleet can change, when the station of the fleet that launched it is removed.
- Across a group boundary, two ships can follow the same issue or PR. The engineer removed the station that would have caught it.
