# 53. Stations are peers in one paired group

Status: accepted, amended 2026-12-03 (a Windows PC can be a station), amended 2026-12-17 (a Linux computer can be a station)

## Context

The engineer wants to run Admiral on more than one Mac on the same tailnet (say a Mac Studio and a MacBook Pro), see every ship from all of them on one dashboard, and launch onto any of them. T3 Code, the engineer's reference, runs a full server on each machine and makes the client the hub. In Admiral the browser can't hold another server's token and gets no CORS from it ([#1079](https://github.com/jbuffin/admiral/issues/1079)), so the Admiral whose interface is open has to reach the others for it.

## Decision

**Every Mac running Admiral is a station, and stations are peers in one paired group. Pairing a Mac with any station joins it to the whole group. The dashboard of any station shows the ships of every station, and that station reaches the others for the browser. The home station is only where launches go unless launch orders picks another; it is one value shared by the group, not a hub.**

- Any number of stations. _Amended below: a Windows PC or a Linux computer can be one too._
- Each ship is marked with the short, editable name of the station it runs on.

## Considered options

- **Peers in one group** (chosen). Opening any station shows everything, and the dashboard keeps working while the home station is off.
- **One hub.** Only the home station shows everything, and the others show their own ships. It needs less coordination, but the dashboard is gone whenever that one Mac is asleep, and "home" would mean two things.
- **Pairing two at a time.** Each pairing links only those two Macs. Peers would show different sets of ships, and N stations would need N×(N−1)/2 pairings.

## Consequences

- Extends ADR 0032: a station pairs much as a device does, and the group must spread membership to every station.
- Amends ADRs 0002 and 0012 only in reach: tmux stays the record of a ship on its own station, and ships are known by (station, session).

Amended 2026-12-03 ([Windows port spec](https://github.com/jbuffin/admiral/issues/1150)), from [#1144](https://github.com/jbuffin/admiral/issues/1144)): **a station is a computer running Admiral, a Mac or a Windows PC, and groups may mix them.** A Windows station pairs with the same checks as a Mac, and can be the home station and either end of a fleet link. Windows parity exceptions are missing capabilities, computed live per station and shown disabled with a reason (ADR 0061). The station's own row reads This PC on Windows. Its default name is the PC's computer name, except a generated `DESKTOP-…` or `LAPTOP-…` name, which becomes PC. Its load line has no load averages. The terminal relay is byte-for-byte whichever host runs the ship.

Amended 2026-12-17 ([Linux port spec](https://github.com/jbuffin/admiral/issues/1512)): **a station is a computer running Admiral, a Mac, a Windows PC or a Linux computer, and groups may mix all three.** This supersedes "a Mac or a Windows PC" above. A Linux station pairs with the same checks as a Mac or a PC. The station's own row reads This computer on Linux, and its default name is the computer's pretty hostname.
