# 57. A launch on another station runs there, and the order's station resolves it

Status: accepted

## Context

[ADR 0053](0053-stations-are-peers-in-one-paired-group.md) lets the engineer launch a ship on any station from any station's launch orders. Today every step of a launch reads the local Mac: tmux, the fleet's search roots and clone root, the executables, `gh`, the hook bundle and the autopilot probes. For an order, the server also ignores the text the browser sends. It re-reads the order's text, title, URL and repo from its own order sources and holds the order's claim, so the browser can't change what a ship is told and one order can't launch twice. The station a ship is sent to may not run that order source at all. [#1085](https://github.com/jbuffin/admiral/issues/1085) decided how a launch reaches another station.

## Decision

**The chosen station runs the whole launch from its own settings and owns the ship from its first second. The station the engineer opened only passes the engineer's choices on. For an order, the station that holds the order's source resolves the order and takes its claim, then sends the resolved order with the launch.**

- **The chosen station builds the launch** from its own fleet, the one linked to the launching fleet ([ADR 0055](0055-fleets-on-different-stations-correspond-through-a-link-the-engineer-confirms.md)): launch text, env, search roots, allow rules, crew, the cap and locked resources, and the autopilot gate. Nothing is copied between stations, and a checkout is never copied between Macs. A missing repo is cloned with that station's clone root and `gh`.
- **Launch orders reads every list from the chosen station**: directories and their preselect, the "last directory" for each dock, skills, crew, models, resources, and whether each dock's executable was found. Switching station reads them again.
- **The order's station resolves and claims the order.** That is the launching fleet's station, since a fleet's order sources stay on its own station ([ADR 0056](0056-each-station-keeps-its-own-fleets-and-a-link-only-lets-ships-cross.md)). It checks claims across the group as ADR 0056 says, takes its own claim, and sends the source, the order id, the text, title, URL, repo and panel. The chosen station trusts these because the two stations are paired ([ADR 0054](0054-stations-pair-with-a-device-code-and-hold-tokens-bound-to-their-mac.md)). The ship records its order and the order's station, so outcomes and held orders report back to the owner.
- **No fallback.** A refused or failed launch names the station that refused it, and it is never sent on to another station.

## Considered options

- **The order's station resolves and sends the order** (chosen). The claim and the read stay with the one station that can see the order, and the browser still never supplies an order's text.
- **The chosen station fetches the order from the order's station.** This splits the claim from the read across two stations, and the chosen station has to know where every source lives.
- **The browser sends the order's text.** This undoes the rule that the server, not the client, decides what a ship is told.
- **The opened station builds the whole launch and sends it over.** The ship would get another Mac's paths, env and probe results.

## Consequences

- A launch onto another station can involve three stations: the one the browser opened, the order's station, and the chosen station.
- `max_ships`, locked resources, crew members and allow rules count or apply per station. Crew members move between stations through crew sharing, not through pairing.
