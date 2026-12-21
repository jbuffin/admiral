# 75. A risk acceptance can be recorded from any station in the group

Status: accepted. Amends [ADR 0074](0074-a-fleet-can-accept-the-risks-of-a-harness.md) (who can record an acceptance).

## Context

[ADR 0074](0074-a-fleet-can-accept-the-risks-of-a-harness.md) let only the engineer record a risk acceptance, and refused a paired station, so another station's fleet could only be accepted on that station's own page. The engineer launches and wakes ships in another station's fleet from the station in front of them, and can already merge from there. A refusal they could read but not answer sent them to the other Mac.

## Decision

**The engineer's own action on the Accept screen of any station in the paired group records the acceptance on the station that owns the fleet.**

- **The record lives only on the owning station,** in its `risk-acceptance.json`, for its own platform. The station the engineer used keeps no copy.
- **The forwarding station applies its merge guard** (its own page's merge token and the origin check) before it forwards. The owning station lets a paired station past its own, as for Merge.
- **Accepting from there can launch the held launches,** as on the owning station's own page. The replay runs to the end there even when the forwarding call is cut off.
- **Withdrawing is relayed the same way.** Another station's fleet lists and withdraws that station's records through the relay on its Harness capabilities page, so the engineer withdraws from wherever they are.
- **AdmiralBot, a ship and an unattended launch still can't record, extend or re-accept one on any station.** They can only leave the Inbox item.

## Considered options

- **Let a paired station forward the engineer's acceptance** (chosen). It trusts what Merge already trusts.
- **Keep acceptance on the owning station's page only.** Nothing new to trust, but the engineer has to be at that Mac, or open its page, to answer a refusal they are looking at.
- **Copy each acceptance to every station.** Each fleet belongs to one station, and two records could disagree.

## Consequences

- The owning station can't tell the engineer's click from any other call with a paired station's token. It relies on the forwarding station's merge guard.
- A process running as the engineer on the forwarding Mac can read that station's page token, or its token for the other station, and record an acceptance with it. Merge rests on the same trust.
- A station from before this decision refuses the call, and the page says it may need an update.
