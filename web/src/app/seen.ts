import { useLayoutEffect, useRef } from 'preact/hooks';
import { call, type Ship } from './api';
import { readyToMerge, type Entry } from './inbox';
import { peekKey } from './peekLink';
import { loc } from './router';
import { ships } from './shipsLink';
import { chatPeekOf, peekOf, shipApi, shipKey, isLocal, localShip, type ShipAddress } from './shipAddress';

/** The start of the stop the ship needs you for itself and that nobody has looked at yet. */
export const unseenStop = (s: Ship | undefined): string | undefined =>
  s?.status === 'needs_you' && s.reason !== 'crew' && !s.seen ? s.stop_since : undefined;

/** Marks the ship's latest stop seen when the view showing it closes. */
export function useSeenOnLeave(ship: Ship | undefined): void {
  const last = useRef<{ session: string; since: string } | null>(null);
  const since = unseenStop(ship);
  if (ship && since && isLocal(ship)) last.current = { session: ship.session, since };
  const session = ship?.session;
  // A layout cleanup exists from the first commit; useEffect's is missing if the view closes before paint.
  useLayoutEffect(
    () => () => {
      const l = last.current;
      // A stop answered, or a ship gone, while the view was open has nothing left to mark.
      if (l && l.session === session && unseenStop(localShip(ships.value, l.session)) === l.since) void call('POST', shipApi(l, '/seen'), { stop_since: l.since });
    },
    [session],
  );
}

const unseenReady = (s: Ship | undefined): string | undefined => (s && readyToMerge(s) && !s.ready_seen ? s.moored_at : undefined);

/** Marks a Ready to merge entry seen when its Peek closes, for the mooring it first showed. */
export function useReadySeenOnLeave(entry: Entry, ship: Ship | undefined): void {
  const shown = useRef<{ key: string; address: ShipAddress; mooredAt: string } | null>(null);
  const key = entry.type === 'merge' ? entry.key : '';
  const mooredAt = unseenReady(ship);
  if (key && ship && mooredAt && shown.current?.key !== key) shown.current = { key, address: ship, mooredAt };
  // Layout, not passive, for the same reason as above.
  useLayoutEffect(
    () => () => {
      const l = shown.current;
      if (!l || l.key !== key) return;
      // A layout change remounts Peek with the path unchanged: the entry is still being looked at.
      const path = loc.value.path;
      const still = peekOf(path) ?? chatPeekOf(path);
      if (still && peekKey(still) === key) return;
      const now = ships.value.find((s) => shipKey(s) === shipKey(l.address));
      if (unseenReady(now) === l.mooredAt) void call('POST', shipApi(l.address, '/ready-seen'), { moored_at: l.mooredAt });
    },
    [key],
  );
}
