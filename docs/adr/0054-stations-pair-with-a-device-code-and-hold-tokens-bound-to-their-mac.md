# 54. Stations pair with a device code and hold tokens bound to their Mac

Status: accepted, amended 2027-01-02 (Add a station warns about key expiry and doesn't refuse)

## Context

[ADR 0053](0053-stations-are-peers-in-one-paired-group.md) makes every Mac running Admiral a station in one paired group, with each station reaching the others for the browser. The research in [#1079](https://github.com/jbuffin/admiral/issues/1079) found that [ADR 0032](0032-devices-pair-for-their-own-tokens-and-the-api-is-versioned.md) pairing works between two Admirals as it is. But the token binds only to the Tailscale login, so it works from the engineer's phone too. The station would show as a Device, and Sign out all devices would unpair it. `GET /api/version` needs a token, so a mismatch shows only after the code is spent. And in LAN mode the token is the only factor. [#1081](https://github.com/jbuffin/admiral/issues/1081) decided how the engineer pairs stations.

## Decision

**A station pairs with the same one-time code a device uses, but redeems it at a station route for a station record: not a device, bound to the Tailscale login and to the Mac's tailnet node, and only over Tailscale. Pairing is two-way and joins the whole group. It is allowed when the two Macs share an API version; features check capabilities, and version strings are never compared.**

- **Where.** A new Settings → **Stations** page holds this Mac's row, the other stations and the home station. Remote access links to it.
- **Who starts it.** The Mac joining the group shows a code: its own Stations page (**Join stations**), the end of `admiral setup`, or `admiral pair`. On any station already in the group, **Add a station** lists the Macs on the tailnet that answer as Admiral, or takes a typed name, and asks for that code. The station the engineer is on redeems it, so a Mac can be added from the iPad.
- **One code.** It is ADR 0032's code, unchanged. Redeeming it at the station route makes a station record, and redeeming it at `/pair` makes a device.
- **The station record.** It is kept apart from devices. The Devices list doesn't show it, and Sign out all devices leaves it alone. Its token works only with the Tailscale login that paired it and from the tailnet node that paired it. The node is read from `X-Forwarded-For` through `tailscale whois`, so the same token sent from the phone fails.
- **Two-way, whole group.** When a pairing is redeemed, each station already in the group mints a token for the new Mac, and the new Mac mints one for each of them. Every station ends up holding a token for every other. A Mac already in another group is refused, never merged: it leaves that group first.
- **Tailscale only.** Every station runs in Tailscale mode and is logged in as the engineer, not tagged, with key expiry turned off on an always-on Mac. Add a station names whichever check fails. LAN mode can't pair stations. _Amended below._
- **Versions.** `GET /api/version` answers any allowed Tailscale login without a token, so Add a station checks before the code is spent. Pairing needs a shared API version and the `stations` capability. A Mac that fails is grayed out in the picker with the reason. After pairing, a feature that crosses stations checks the other station's capability list and, when it's missing, says that station must update. A source build (`dev`, a `git describe` string) and a Homebrew build (`0.42.0`) pair as long as they share an API version.
- **The Stations page.** One row per station, this Mac included and marked This Mac. Each row shows:
  - its short name, editable from any station and unique across the group
  - the Mac's tailnet name, muted
  - reachable, or unreachable with when it was last seen
  - the version as the Mac reports it
  - its ship count and its fleets, read-only
  - a Home marker

  Each row offers Rename, Make home station and Remove.
- **CLI.** `admiral stations` lists them, `admiral stations add <name>` asks for the code, and `admiral stations remove <name>` removes one. `admiral pair` is unchanged, and its code works for a station.

## Considered options

- **The device code and a separate station record** (chosen). It needs nothing new to show or type, and the record can't be signed out with phones or used from them.
- **A station as an ordinary device.** It needs no change, but the token works from any of the engineer's machines, and Sign out all devices quietly breaks the group.
- **A separate kind of station code.** It is a second code to show and explain, and it adds nothing the separate route doesn't already give.
- **Comparing version strings.** Rejected: a source build reports `dev` or a `git describe` string, and within v1 every change is additive, so the string says nothing about whether two stations can work together.
- **LAN pairing.** Rejected: the token would be the only factor, and switching either Mac's mode would break the pairing.

## Consequences

- This amends [ADR 0032](0032-devices-pair-for-their-own-tokens-and-the-api-is-versioned.md): one code makes either a device or a station, and `GET /api/version` answers an allowed Tailscale login without a token. It amends [ADR 0031](0031-remote-access-goes-through-tailscale-serve.md): Admiral calls `tailscale whois` to bind a station to its node.
- What Remove does to a station's ships, devices and pushes, and what the group shows while a station is offline or has drifted to another version, are still open.
- Whether fleets on different stations can be mapped as the same fleet is decided with how launch orders picks a station ([#1085](https://github.com/jbuffin/admiral/issues/1085)). If they can, the mapping lives on the Stations page.

Amended 2027-01-02 ([#1835](https://github.com/jbuffin/admiral/issues/1835)): Add a station warns about key expiry and doesn't refuse. Expiry off matters only on an always-on computer, and Admiral can't tell which computers are. The picker says when a listed computer's Tailscale key expires. After an add, the Stations page and `admiral stations add` say it for either of the two computers. The other checks in the "Tailscale only" bullet still refuse.
