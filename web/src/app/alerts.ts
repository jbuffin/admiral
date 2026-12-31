import type { Ship } from './api';
import type { InboxItem } from './inbox';
import { bridgeSearch } from './peekLink';
import { fleetRef } from './fleetAddress';
import { chatMessagePath, routinePath } from './router';
import type { ToastAlert } from './toasts';
import { shipPath, peekPath, shipAt, otherStation, isLocal, canTellLocal, STATION_ID } from './shipAddress';

/** The alert message on /ws/v1: what the server decided is worth the engineer's eye, and where a tap lands. */
export interface Alert extends ToastAlert {
  type?: string;
  fleet?: string;
  fleet_name?: string;
  target?: string;
  session: string;
  item?: string;
  crew?: string;
  merge?: boolean;
  routine?: string;
  message?: string;
  /** The paired station the event happened on; absent for this one. */
  station?: string;
}

const INBOX = '/app/inbox';

/** Where a tap on the alert's toast goes: its Peek while the entry is still there, otherwise the Inbox alone. */
export function alertDestination(alert: Pick<Alert, 'target' | 'item' | 'crew' | 'merge' | 'routine' | 'fleet' | 'message' | 'station'> & { session?: string }, now: { ships: Ship[]; items: InboxItem[] }): string {
  const station = otherStation(alert);
  // Anything can be written in a tap's address, and a station that is no ID would collapse into another route.
  if (station && !new RegExp(`^${STATION_ID}$`).test(station)) return INBOX;
  if (alert.target === 'routine' && alert.routine) return routinePath(alert.routine);
  if (alert.target === 'chat') return alert.fleet && alert.message ? chatMessagePath(fleetRef({ station, key: alert.fleet }), alert.message) : INBOX;
  const session = alert.session ?? '';
  const ship = shipAt(now.ships, { station, session });
  if (alert.target === 'terminal') {
    const waits = alert.crew === undefined ? ship?.terminal : ship?.crew?.find((b) => b.name === alert.crew)?.terminal;
    return waits ? shipPath({ station, session }) : INBOX;
  }
  if (alert.target === 'ship') return ship?.status === 'anchored' ? shipPath({ station, session }) : INBOX;
  // This station's own items name a station too, so none is ruled out before this station's ID is known.
  const here = (i: InboxItem) => (station ? otherStation(i) === station : !canTellLocal([i]) || isLocal(i));
  if (alert.item !== undefined) return now.items.some((i) => here(i) && i.session === session && i.id === alert.item) ? peekPath({ station, session, item: alert.item }) : INBOX;
  if (alert.crew !== undefined) return ship?.crew?.some((b) => b.name === alert.crew && b.status === 'needs_you') ? peekPath({ station, session, crew: alert.crew }) : INBOX;
  if (alert.merge) return ship?.status === 'moored' && ship.stack_ready ? peekPath({ station, session, merge: true }) : INBOX;
  return ship?.status === 'needs_you' || ship?.status === 'standing_by' ? peekPath({ station, session }) : INBOX;
}

/** The query a tap carries: the alert's own fleet, as the Inbox does for a ship's row, and the tab a terminal prompt waits on. */
export const alertSearch = (alert: Pick<Alert, 'fleet' | 'target' | 'crew' | 'station'>) => {
  const fleet = alert.fleet && fleetRef({ station: alert.station, key: alert.fleet });
  return alert.target === 'terminal' ? bridgeSearch(fleet, 'terminal', alert.crew) : bridgeSearch(fleet);
};

/** Handles each message on the socket: an alert chimes (unless muted) and toasts, anything else is left alone. */
export function createAlertHandler({ toasts, chime, muted }: { toasts: { push: (a: Alert) => unknown }; chime: () => void; muted: () => boolean }) {
  return (msg: { type: string; [key: string]: unknown }) => {
    if (msg.type !== 'alert') return;
    toasts.push(msg as unknown as Alert);
    if (!muted()) chime();
  };
}
