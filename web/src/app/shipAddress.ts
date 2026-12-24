// The one place the shell spells a ship's routes, API paths and client-state keys.
import { signal } from '@preact/signals';
import { call, type Ship } from './api';

/** A ship: a missing station, or one equal to `thisStation`, means this station. */
export interface ShipAddress {
  station?: string;
  session: string;
}

export interface PeekTarget extends ShipAddress {
  crew?: string;
  item?: string;
  /** The ship's ready-to-merge entry. */
  merge?: true;
  /** The ship's Re-review entry. */
  rereview?: true;
  /** The station's lost-ships entry, which names no ship. */
  lost?: true;
}

/** This station's ID, '' until known. */
export const thisStation = signal('');

export async function loadStation(): Promise<void> {
  const r = await call<{ station?: { id?: string } }>('GET', '/version');
  // Unknown reads every unprefixed address as this station, which is all of them today.
  if (r.ok && r.data.station?.id) thisStation.value = r.data.station.id;
}

const enc = encodeURIComponent;

/** The station to name for a ship that is not this station's. */
export const otherStation = (a: { station?: string }): string | undefined => (a.station && a.station !== thisStation.value ? a.station : undefined);

/** Whether a ship is this station's; one with no station is. */
export const isLocal = (a: { station?: string }): boolean => !a.station || a.station === thisStation.value;

/** Whether a ship works one of this station's orders. */
export const worksOwnOrder = (a: { station?: string; order_station?: string }): boolean => (a.order_station ? a.order_station === thisStation.value : isLocal(a));

/** Whether a ship works an order of the station a fleet is shown from; no station is this one. */
export const worksOrderOf = (a: { station?: string; order_station?: string }, station?: string): boolean => {
  const shown = otherStation({ station });
  return shown ? (a.order_station || a.station) === shown : worksOwnOrder(a);
};

const ON_ORDER: Ship['status'][] = ['underway', 'needs_you', 'standing_by', 'moored', 'lost'];
const urlKey = (u: string) => u.replace(/\/+$/, '').toLowerCase();

/** Whether a ship of any station is working one of these URLs. This only shows a ship; acting on it also takes `worksOrderOf`. */
export const worksUrl = (s: Ship, urls: readonly (string | undefined)[]): boolean => {
  const keys = new Set(urls.flatMap((u) => (u ? [urlKey(u)] : [])));
  return ON_ORDER.includes(s.status) && [s.url, s.link, ...(s.issues ?? []), ...(s.prs ?? []).map((p) => p.url)].some((u) => !!u && keys.has(urlKey(u)));
};

/** False while `isLocal` may still be wrong: hold anything that can't be undone. */
export const canTellLocal = (list: readonly { station?: string }[]): boolean => thisStation.value !== '' || !list.some((s) => s.station);

/** The ship list holds every station's ships, so a bare session names only this station's. */
export const localShip = <T extends ShipAddress>(list: readonly T[], session: string): T | undefined => list.find((s) => s.session === session && isLocal(s));

/** The ship at an address: the same session on the same station. */
export const shipAt = <T extends ShipAddress>(list: readonly T[], a: ShipAddress): T | undefined => list.find((s) => s.session === a.session && otherStation(s) === otherStation(a));

const under = (a: ShipAddress): string => {
  const station = otherStation(a);
  // A station of `..` would collapse the relay prefix and land the call on this station.
  if (station && !STATION.test(station)) throw new Error('not a station id');
  return station ? `/stations/${enc(station)}` : '';
};

const addressed = <T extends object>(station: string | undefined, rest: T): T & { station?: string } => (station && station !== thisStation.value ? { station, ...rest } : rest);

export const STATION_ID = '[0-9a-f]{32}';
const STATION = new RegExp(`^${STATION_ID}$`);

/** A route's segments below /app, with the station it sits under; throws on bad encoding or a station that is no ID. */
function route(path: string): { station?: string; parts: string[] } {
  const parts = path.replace(/^\/app\/?/, '').replace(/\/$/, '').split('/');
  if (parts[0] !== 'stations' || !parts[1]) return { parts };
  const station = decodeURIComponent(parts[1]);
  if (!STATION.test(station)) throw new Error('not a station ID');
  return { station, parts: parts.slice(2) };
}

export const shipPath = (a: ShipAddress): string => `/app${under(a)}/ships/${enc(a.session)}`;

/** The ship a ship view's path names, if any. */
export function shipAddressOf(path: string): ShipAddress | null {
  try {
    const { station, parts } = route(path);
    const [id, session, ...rest] = parts;
    if (id !== 'ships' || !session || rest.length > 0) return null;
    return addressed(station, { session: decodeURIComponent(session) });
  } catch {
    return null;
  }
}

export const peekPath = (t: PeekTarget): string => {
  // `-` holds the session's place, so the path can't be read as a ship named `lost`.
  if (t.lost) return `/app${under(t)}/inbox/-/lost`;
  const base = `/app${under(t)}/inbox/${enc(t.session)}`;
  if (t.merge) return `${base}/merge`;
  if (t.rereview) return `${base}/rereview`;
  return t.crew !== undefined ? `${base}/crew/${enc(t.crew)}` : t.item !== undefined ? `${base}/item/${enc(t.item)}` : base;
};

/** What a Peek path opens: a ship's stop, a crew boat's stop, a file item or a ship's merge or Re-review entry. Null for the list and for any other path. */
export function peekOf(path: string): PeekTarget | null {
  try {
    const { station, parts } = route(path);
    const [id, session, kind, name, ...rest] = parts;
    if (id !== 'inbox' || !session || rest.length > 0) return null;
    const decoded = decodeURIComponent(session);
    // A slash would let two paths map to one queue key.
    if (decoded.includes('/')) return null;
    const ship = addressed(station, { session: decoded });
    if (kind === 'lost' && decoded === '-' && name === undefined) return { ...ship, session: '', lost: true };
    if (kind === undefined) return ship;
    if (kind === 'merge' && name === undefined) return { ...ship, merge: true };
    if (kind === 'rereview' && name === undefined) return { ...ship, rereview: true };
    if (!name || (kind !== 'crew' && kind !== 'item')) return null;
    const n = decodeURIComponent(name);
    if (kind === 'crew' && n.includes('/')) return null;
    return { ...ship, [kind]: n };
  } catch {
    return null;
  }
}

/** Peek in place inside the Chat surface: an item of any session, opened beside the fleet's chat. */
export const chatPeekPath = (ref: string, a: ShipAddress, id: string): string => `/app${under(a)}/chat/${enc(ref)}/item/${enc(a.session)}/${enc(id)}`;

export function chatPeekOf(path: string): (PeekTarget & { item: string; fleet: string }) | null {
  try {
    const { station, parts } = route(path);
    const [id, fleet, kind, session, item, ...rest] = parts;
    if (id !== 'chat' || kind !== 'item' || !fleet || !session || !item || rest.length > 0) return null;
    const s = decodeURIComponent(session);
    if (s.includes('/')) return null;
    return addressed(station, { fleet: decodeURIComponent(fleet), session: s, item: decodeURIComponent(item) });
  } catch {
    return null;
  }
}

/** Another station's API path, to follow /api/v1; `rest` starts with `/`. */
export const stationApi = (station: string, rest: string): string => `/stations/${enc(station)}${rest}`;

/** A ship's API path, to follow /api/v1; `rest` starts with `/`. */
export const shipApi = (a: ShipAddress, rest = ''): string => `${under(a)}/ships/${enc(a.session)}${rest}`;

/** An Inbox item's API path, to follow /api/v1; `rest` starts with `/`. */
export const itemApi = (a: ShipAddress, id: string, rest = ''): string => `${under(a)}/inbox/${enc(a.session)}/${enc(id)}${rest}`;

export const bridgeSocketPath = (a: ShipAddress, crew?: string): string => `/ws/v1${under(a)}/bridge/${enc(a.session)}${crew !== undefined ? `/crew/${enc(crew)}` : ''}`;

/** AdmiralBot's terminal socket for a fleet; the local one is the fleet's `_chat-` bridge session. */
export const chatBridgeSocketPath = (station: string | undefined, fleet: string): string => {
  const other = otherStation({ station });
  return other ? `/ws/v1${under({ station: other, session: '' })}/chat/${enc(fleet)}/bridge` : bridgeSocketPath({ session: `_chat-${fleet}` });
};

/** A ship's client-state key: the bare session on this station. */
export const shipKey = (a: ShipAddress): string => {
  const station = otherStation(a);
  return station ? `${station}:${a.session}` : a.session;
};

// tmux allows `:` in a session name, so only a 32-hex prefix counts as a station.
const KEYED = new RegExp(`^(${STATION_ID}):([\\s\\S]*)$`);

export const addressOfKey = (key: string): ShipAddress => {
  const m = KEYED.exec(key);
  return m ? addressed(m[1], { session: m[2] }) : { session: key };
};
