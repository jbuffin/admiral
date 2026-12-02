# 53. Stations are peers in one paired group

Status: accepted

## Context

The engineer wants to run Admiral on more than one Mac on the same tailnet (say a Mac Studio and a MacBook Pro), see every ship from all of them on one dashboard, and launch onto any of them. T3 Code, the engineer's reference, runs a full server on each machine and makes the client the hub. In Admiral the browser can't hold another server's token and gets no CORS from it ([#1079](https://github.com/jbuffin/admiral/issues/1079)), so the Admiral whose interface is open has to reach the others for it.

## Decision

**Every Mac running Admiral is a station, and stations are peers in one paired group. Pairing a Mac with any station joins it to the whole group. The dashboard of any station shows the ships of every station, and that station reaches the others for the browser. The home station is only where launches go unless launch orders picks another; it is one value shared by the group, not a hub.**

- Any number of stations, Macs only for now. A Windows station waits on Admiral running natively on Windows.
- Each ship is marked with the short, editable name of the station it runs on.

## Considered options

- **Peers in one group** (chosen). Opening any station shows everything, and the dashboard keeps working while the home station is off.
- **One hub.** Only the home station shows everything, and the others show their own ships. It needs less coordination, but the dashboard is gone whenever that one Mac is asleep, and "home" would mean two things.
- **Pairing two at a time.** Each pairing links only those two Macs. Peers would show different sets of ships, and N stations would need N×(N−1)/2 pairings.

## Consequences

- Extends ADR 0032: a station pairs much as a device does, and the group must spread membership to every station.
- Amends ADRs 0002 and 0012 only in reach: tmux stays the record of a ship on its own station, and ships are known by (station, session).
