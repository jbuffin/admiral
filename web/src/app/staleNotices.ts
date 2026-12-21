import type { Ship } from './api';
import { alertDestination } from './alerts';
import type { InboxItem } from './inbox';
import { pushTargetOfData } from './pushTarget';
import { canTellLocal, isLocal } from './shipAddress';

/** The shown notifications whose entry is gone, or whose ship stop is seen, by the payload each carries: an item's tag and a crew boat's have the same shape. */
export function staleNotices<N extends { data: unknown }>(shown: N[], now: { ships: Ship[]; items: InboxItem[] }): N[] {
  if (!canTellLocal([...now.ships, ...now.items])) return [];
  return shown.filter((n) => {
    const target = pushTargetOfData(n.data);
    if (target === null) return false;
    const shipStop = target.target === 'peek' && target.item === undefined && target.crew === undefined && !target.merge;
    if (shipStop && now.ships.some((s) => isLocal(s) && s.session === target.session && (s.status === 'needs_you' || s.status === 'standing_by') && s.seen)) return true;
    return alertDestination(target, now) === '/app/inbox';
  });
}
