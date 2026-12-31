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
    // Its entries aren't known to be gone until that station has listed something.
    if (station && ![...now.ships, ...now.items].some((e) => otherStation(e) === station)) return false;
    const shipStop = target.target === 'peek' && target.item === undefined && target.crew === undefined && !target.merge;
    const ship = shipStop ? shipAt(now.ships, { station, session: target.session! }) : undefined;
    if (ship && (ship.status === 'needs_you' || ship.status === 'standing_by') && ship.seen) return true;
    return alertDestination(target, now) === '/app/inbox';
  });
}
