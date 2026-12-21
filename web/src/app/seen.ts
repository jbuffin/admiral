import { useLayoutEffect, useRef } from 'preact/hooks';
import { call, type Ship } from './api';
import { readyToMerge, type Entry } from './inbox';
import { peekKey } from './peekLink';
import { loc } from './router';
import { offlineStation, ships } from './shipsLink';
import { chatPeekOf, peekOf, shipApi, shipKey, shipAt, isLocal, type ShipAddress } from './shipAddress';

/** The start of the stop the ship needs you for itself and that nobody has looked at yet. */
export const unseenStop = (s: Ship | undefined): string | undefined =>
  (s?.status === 'needs_you' || s?.status === 'standing_by') && s.reason !== 'crew' && !s.seen ? s.stop_since : undefined;

// Both hooks register in a layout effect: Preact drops a passive effect, cleanup and all, when the view leaves before it ran.
/** Marks the ship's latest stop seen when the view showing it closes. */
export function useSeenOnLeave(ship: Ship | undefined, { relayed = false } = {}): void {
  const last = useRef<{ address: ShipAddress; since: string } | null>(null);
  const since = unseenStop(ship);
  // Only a view that asks for it marks another station's stop; the ship view leaves it unseen.
  if (ship && since && (relayed || isLocal(ship))) last.current = { address: ship, since };
  const who = ship && shipKey(ship);
  useLayoutEffect(
    () => () => {
      const l = last.current;
      // A stop answered, or a ship gone, while the view was open has nothing left to mark.
      if (l && !offlineStation(l.address.station) && shipKey(l.address) === who && unseenStop(shipAt(ships.value, l.address)) === l.since) void call('POST', shipApi(l.address, '/seen'), { stop_since: l.since });
    },
    [who],
  );
}

const unseenReady = (s: Ship | undefined): string | undefined => (s && readyToMerge(s) && !s.ready_seen ? s.moored_at : undefined);

/** Marks a Ready to merge entry seen when its Peek closes, for the mooring it first showed. */
export function useReadySeenOnLeave(entry: Entry, ship: Ship | undefined): void {
  const shown = useRef<{ key: string; address: ShipAddress; mooredAt: string } | null>(null);
  const key = entry.type === 'merge' ? entry.key : '';
  const mooredAt = unseenReady(ship);
  if (key && ship && mooredAt && shown.current?.key !== key) shown.current = { key, address: ship, mooredAt };
  useLayoutEffect(
    () => () => {
      const l = shown.current;
      if (!l || l.key !== key) return;
      // A layout change remounts Peek with the path unchanged: the entry is still being looked at.
      const path = loc.value.path;
      const still = peekOf(path) ?? chatPeekOf(path);
      if (still && peekKey(still) === key) return;
      if (offlineStation(l.address.station)) return;
      const now = shipAt(ships.value, l.address);
      if (unseenReady(now) === l.mooredAt) void call('POST', shipApi(l.address, '/ready-seen'), { moored_at: l.mooredAt });
    },
    [key],
  );
}
