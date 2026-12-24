# 82. A paired station can start another station's update

Status: accepted. Extends [ADR 0053](0053-stations-are-peers-in-one-paired-group.md) (a station reaches the others for the browser).

## Context

Paired stations run their own Admiral, each on its own release. An older one is missing features the others show, and the only way to update it was to go to it: open its page, or run Homebrew there. The engineer wants to update it from the Stations view of the station in front of them. That request crosses the pairing boundary and ends in new code running on the other computer.

## Decision

**A paired station may ask another to run its own normal update: the same Homebrew upgrade and restart its update sheet runs.**

- **It is guarded as Merge is.** The station the engineer opened applies its merge guard (its own page's merge token and the origin check) and then relays. The owning station lets a paired station past its own, as for Merge. A paired station can't ask through a third, and AdmiralBot can't ask at all.
- **The request names nothing.** The relay sends no body and no query string, and the owning station reads neither. The formula, the commands and the restart path are fixed there, so no caller can choose a version, a download address, a file or a command.
- **The owning station decides whether it can.** It upgrades only a Homebrew install, and restarts only after its upgrade job succeeded. Its own update check says whether there is a newer release.
- **Ships survive.** They run in the Session host, outside Admiral's process ([ADR 0002](0002-sessions-run-in-a-headless-session-host.md), [ADR 0012](0012-ships-live-in-tmux-and-the-rest-in-admiral-home.md), [ADR 0062](0062-windows-ships-run-in-admirals-own-conpty-host.md)). The station is offline for the length of the restart and terminals reconnect.
- **The capability `station-update` says a station takes the request.** A station from before it refuses with its merge guard, which the opened station reports as needing an update. The page shows why, as for any missing capability ([ADR 0061](0061-an-offline-station-keeps-its-last-known-ships-and-a-missing-capability-disables-with-a-reason.md)).

## Considered options

- **Ask the other station to run its own update** (chosen). It adds no new updater and no new input.
- **Connect to a shell on the other station and run the upgrade there.** It opens far more than an update to every paired station, and a station token opens no shell today: its terminal sockets are those of ships, crew boats and a fleet's AdmiralBot.
- **Send the version or the binary to install.** The sending station would decide what runs on the other computer.
- **Update stations automatically.** A release would reach every computer with nobody deciding, in the middle of whatever its ships are doing.

## Consequences

- The owning station can't tell the engineer's press from any other call with a paired station's token. It relies on the relaying station's merge guard, as Merge does.
- The guard doesn't prove a person pressed anything. A process running as the engineer on a paired computer can use either that station's token or its page's merge token to start an update, as it can already merge. It still can't choose what gets installed: the most it can do is install the latest release the owning station's Homebrew finds, and restart Admiral.
- A station too old for this has to be updated on that station once.
