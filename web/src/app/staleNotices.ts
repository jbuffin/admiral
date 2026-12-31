import type { Ship } from './api';
import { alertDestination } from './alerts';
import type { InboxItem } from './inbox';
import { pushTargetOfData } from './pushTarget';
import { canTellLocal, otherStation, shipAt, thisStation } from './shipAddress';

/** The shown notifications whose entry is gone, or whose ship stop is seen, by the payload each carries: an item's tag and a crew boat's have the same shape. */
export function staleNotices<N extends { data: unknown }>(shown: N[], now: {
  ships: Ship[];
  items: InboxItem[];
  paired?: string[] | null;
  complete?: { ships: string[]; items: string[] };
}): N[] {
  if (!canTellLocal([...now.ships, ...now.items])) return [];
  return shown.filter((n) => {
    const target = pushTargetOfData(n.data);
    if (target === null) return false;
    const station = otherStation(target);
    if (station) {
      // Until this station's ID is known, its own notices look like another's.
      if (!thisStation.value) return false;
      if (now.paired && !now.paired.includes(station)) return true;
      // An entry not listed is gone only if the list it would be on is whole; an empty one may not have arrived.
      if (!now.complete?.items.includes(station) || (target.item === undefined && !now.complete.ships.includes(station))) return false;
    }
    // An anchored ship and the ship a routine launched share a target; only the anchored one's notice ends while the ship is there.
    const tag = (n.data as { tag?: unknown }).tag;
    if (target.target === 'ship' && String(tag).endsWith(':anchored')) return shipAt(now.ships, { station, session: target.session! })?.status !== 'anchored';
    const shipStop = target.target === 'peek' && target.item === undefined && target.crew === undefined && !target.merge;
    const ship = shipStop ? shipAt(now.ships, { station, session: target.session! }) : undefined;
    if (ship && (ship.status === 'needs_you' || ship.status === 'standing_by') && ship.seen) return true;
    return alertDestination(target, now) === '/app/inbox';
  });
}
