import type { Ship } from './api';
import { alertDestination } from './alerts';
import type { InboxItem } from './inbox';
import { pushTargetOfData } from './pushTarget';
import { canTellLocal, otherStation, shipAt } from './shipAddress';

/** The shown notifications whose entry is gone, or whose ship stop is seen, by the payload each carries: an item's tag and a crew boat's have the same shape. */
export function staleNotices<N extends { data: unknown }>(shown: N[], now: { ships: Ship[]; items: InboxItem[] }): N[] {
  if (!canTellLocal([...now.ships, ...now.items])) return [];
  return shown.filter((n) => {
    const target = pushTargetOfData(n.data);
    if (target === null) return false;
    const station = otherStation(target);
    // Its entries aren't known to be gone until that station has listed that kind of thing; ships can be listed before items.
    const listed: { station?: string }[] = target.item === undefined ? [...now.ships, ...now.items] : now.items;
    if (station && !listed.some((e) => otherStation(e) === station)) return false;
    // An anchored ship and the ship a routine launched share a target; only the anchored one's notice ends while the ship is there.
    const tag = (n.data as { tag?: unknown }).tag;
    if (target.target === 'ship' && String(tag).endsWith(':anchored')) return shipAt(now.ships, { station, session: target.session! })?.status !== 'anchored';
    const shipStop = target.target === 'peek' && target.item === undefined && target.crew === undefined && !target.merge;
    const ship = shipStop ? shipAt(now.ships, { station, session: target.session! }) : undefined;
    if (ship && (ship.status === 'needs_you' || ship.status === 'standing_by') && ship.seen) return true;
    return alertDestination(target, now) === '/app/inbox';
  });
}
