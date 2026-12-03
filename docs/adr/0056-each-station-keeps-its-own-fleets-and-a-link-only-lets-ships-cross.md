# 56. Each station keeps its own fleets, and a link only lets ships cross

Status: accepted

## Context

[ADR 0055](0055-fleets-on-different-stations-correspond-through-a-link-the-engineer-confirms.md) linked fleets on different stations and showed a linked set as one fleet. That left open which station's order sources, campaigns, routines and AdmiralBot chat speak for the set, and how to keep two stations from launching the same order. Options considered were one lead fleet per set, merging both stations' items, or keeping them apart under one heading. The engineer chose none of them: each Admiral stays autonomous, and linking is a permission, not a merge.

## Decision

**A fleet's order sources, campaigns, routines, commitments and AdmiralBot chat stay on its own station, and nothing is shared or merged between stations. Linked fleets stay separate fleets. A link only lets a ship launched from one of them run in the other, in either direction. Issue claims span the group, and a claim from another station is soft.**

- **Shown apart.** The fleet switcher lists every fleet on every station separately, and fleets from other stations carry a station chip. A linked set is no longer shown as one fleet.
- **Both ways.** A link lets either fleet launch onto the other's station, into the other fleet's docks.
- **Crossed ships.** A ship launched across a link shows under both fleets, with its station pill, and counts once in any total across the whole group. The fleet it was launched from owns it for automation: its commitments, its campaign, its routine's undo and dedupe, and its AdmiralBot. The other fleet's AdmiralBot sees it but acts on it only when the engineer says so. The engineer can act on it by hand from either fleet.
- **Unlinking** stops new launches across the link. Ships already across stay listed under both fleets, still driven by the launching fleet, until they are dismissed.
- **Claims across stations.** Before a launch, a station checks the claims of every station in the group, counting an unreachable station's last-known claims. A claim on its own station is still hard. A claim from another station is soft: a hand launch shows which ship and station hold the issue and goes ahead only on **Launch anyway**. An automated launch can't override, so it treats the issue as held: a routine event is skipped, a campaign child counts as claimed, and AdmiralBot asks the engineer in its chat.
- Unchanged from ADR 0055: a link is confirmed by the engineer at the first launch across (preselected from `owners`), holds at most one fleet per station, copies no configuration, and is edited on Settings → Stations.

## Considered options

- **Autonomous stations, a link as a permission** (chosen). No question of ownership arises, and two stations can't double-launch an issue without the engineer saying so.
- **One lead fleet per linked set** whose sources, routines, campaigns and chat speak for the set. A single orders list and chat, but one station's automation drives ships on another, and the other members' automation has to be paused.
- **Merging both stations' items**, de-duplicated by URL. Two AdmiralBots and two sets of routines for one fleet, still able to fire on the same event.
- **Hard claims across stations.** Blocks a launch when another station's state is stale or offline, with no way through.

## Consequences

- Amends ADR 0055: its display of a linked set as one fleet, under the home station's fleet's name and color, no longer holds.
- A station keeps the last claims it read from each other station, so soft claims still work while that station is unreachable.
