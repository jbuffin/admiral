# 55. Fleets on different stations correspond through a link the engineer confirms

Status: accepted, amended by [ADR 0056](0056-each-station-keeps-its-own-fleets-and-a-link-only-lets-ships-cross.md): linked fleets show as separate fleets, and a link only lets ships cross

## Context

Each station keeps its own fleets ([ADR 0053](0053-stations-are-peers-in-one-paired-group.md)), and a fleet holds that Mac's docks: the harness executable, configuration directory and environment, so its logins. A ship launched onto another station has to run in one of that station's fleets. The engineer's Work fleet on the Mac Studio is called Wise Tech on the MacBook Pro, so names can't say which fleet that is.

## Decision

**Fleets on different stations correspond only through linked fleets: a group-wide set, holding at most one fleet from each station, that the engineer confirms. Admiral never links fleets on its own.**

- **Made at the first launch.** When launch orders sends a fleet to a station where no fleet is linked to it, it asks which of that station's fleets to use, with the likely one preselected (the fleet whose owners hold the repo's owner, or the only one with a usable dock). The answer is saved as the link. The Stations page lists links and can link, change or unlink.
- **Identity only.** A link copies no configuration. Each fleet keeps its own docks, env, search roots, owners, limits, color and chat on its own station.
- **One per station.** A fleet belongs to at most one linked set, so "which fleet on that station?" always has one answer, and a third station can't make links that disagree.
- **Display.** The dashboard shows a linked set as one fleet, with the home station's fleet's name and color and a linked icon. A fleet linked to nothing shows as itself, with a station chip when it lives on another station. Unlinking never touches a running ship; its ships regroup under their own fleet.
- **The classic UI** shows only the station it's served from and knows nothing of links.

## Considered options

- **A link the engineer confirms** (chosen). One question, once, with the answer preselected.
- **Matching by name.** Fails on the engineer's own setup.
- **Matching by repos or owners, never asking.** Breaks when two fleets share an owner or neither has one, and the rule is hidden.
- **No correspondence**, picking the fleet at every launch. Correct but tedious, and the dashboard shows one fleet as two.
- **Links between pairs of stations.** With three stations the pairs can contradict each other.
