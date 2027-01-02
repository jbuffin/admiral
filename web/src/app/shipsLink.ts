import { batch, signal } from '@preact/signals';
import { refIn } from './fleetAddress';
import { probeShips, probeShipList, shipsSocketUrl, type Resource, type SessionHost, type Ship, type Source } from './api';
import { signedOut } from './session';
import type { ChatSnapshot } from './chat';
import type { InboxItem } from './inbox';
import { markPaired } from './pairing';
import { moveTarget } from './remoteTailscale';
import { otherStation, type ShipAddress } from './shipAddress';

export const ships = signal<Ship[]>([]);
// False until the first ships message, so the empty state doesn't show before the list has arrived.
export const shipsLoaded = signal(false);
/** The paired stations' ids as the last list of ships gave them. */
export const paired = signal<string[] | null>(null);
/** The paired stations whose last list of ships, and of Inbox items, the server holds whole: what one lacks is gone. */
export const completeShips = signal<string[]>([]);
export const completeItems = signal<string[]>([]);
/** The offline stations by ID; one not listed is online. */
export const offline = signal<Record<string, { seen?: string; reason?: string }>>({});
/** What is known of a station while it is offline; undefined while it is online. */
export const offlineStation = (station: string | undefined) => (station && Object.hasOwn(offline.value, station) ? offline.value[station] : undefined);
// The items of the latest inbox message; each message replaces the last.
export const inboxItems = signal<InboxItem[]>([]);
// False until the first inbox message, so a Peek on a file item does not close before its item has arrived.
export const inboxLoaded = signal(false);
// Unlike the two flags above these reset with each connection: a resumed page holds the lists of before it was suspended until the new snapshots arrive.
export const shipsFresh = signal(false);
export const inboxFresh = signal(false);
export const sources = signal<Source[]>([]);
// False until the first sources message, so a module path isn't judged against an empty list.
export const sourcesLoaded = signal(false);
/** Other stations' sources by station id, of the one fleet open on each, once that fleet's have arrived. */
export const remoteSources = signal<Record<string, Source[]>>({});
/** What each of their fleets last sent, by fleet ref; only an offline station's nav still lists from it. */
export const lastSources = signal<Record<string, Source[]>>({});
export const resources = signal<Resource[]>([]);
/** The session host of a server that reaches it over a pipe; null on any other, and until reported. */
export const sessionHost = signal<SessionHost | null>(null);
// Each fleet's latest chat message, keyed by fleet; a message replaces only its own fleet's.
export const chats = signal<Record<string, ChatSnapshot>>({});
// The count the server last served on `attention`; null until one arrives, so "not yet known" is never read as zero.
export const servedAttention = signal<number | null>(null);
// The served count of entries not yet viewed; null when the server serves none.
export const servedBadge = signal<number | null>(null);
export const shipsLink = signal<'connecting' | 'open' | 'reconnecting' | 'signed-out' | 'unreachable'>('connecting');

type Listener = (msg: { type: string; ship?: string; station?: string; crew?: string; items?: unknown[]; reset?: boolean; stations_rev?: number }) => void;
const listeners = new Set<Listener>();
const openers = new Set<() => void>();
let current: WebSocket | undefined;
const OPEN = 1; // WebSocket.OPEN
const isCount = (n: unknown): n is number => Number.isInteger(n) && (n as number) >= 0;

// A throwing listener must not stop the ships list from updating.
const guard = (fn: () => void) => {
  try {
    fn();
  } catch (e) {
    console.error(e);
  }
};

/** Hears every message on the ships socket that the list itself does not own. */
export function onShipsMessage(fn: Listener): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

/** Runs each time the ships socket opens, a reconnect included. */
export function onShipsOpen(fn: () => void): () => void {
  openers.add(fn);
  return () => openers.delete(fn);
}

// A sources message names no fleet, so one is held back until the station says the fleet open here is the one it opened.
const openThere = new Map<string, { fleet: string; ready: boolean; held?: Source[] }>();

function showThere(station: string, list: Source[], fleet: string) {
  const mine = list.filter((s) => s.fleet === fleet).map((s) => ({ ...s, station }));
  remoteSources.value = { ...remoteSources.value, [station]: mine };
  lastSources.value = { ...lastSources.value, [refIn({ station, fleet })]: mine };
}

function hearThere(station: string, list: Source[]) {
  const open = openThere.get(station);
  if (!open) return;
  if (open.ready) showThere(station, list, open.fleet);
  else open.held = list;
}

function openedThere(station: string, fleet: unknown) {
  const open = openThere.get(station);
  if (!open) return;
  // Another fleet's answer means what follows it is still that fleet's.
  open.ready = fleet === open.fleet;
  if (open.ready && open.held) showThere(station, open.held, open.fleet);
  open.held = undefined;
}

/** Follows one fleet of another station; asking again after a reconnect keeps what is already shown. */
export function openRemoteFleet(station: string, fleet: string) {
  if (openThere.get(station)?.fleet !== fleet) openThere.set(station, { fleet, ready: false });
  sendShips({ type: 'fleet_open', station, fleet });
}

/** Stops following it and drops its sources, which nothing keeps current from here, sent or not. */
export function closeRemoteFleet(station: string, fleet: string) {
  openThere.delete(station);
  const { [station]: _closed, ...rest } = remoteSources.value;
  remoteSources.value = rest;
  sendShips({ type: 'fleet_close', station, fleet });
}

/** Sends a message when the socket is up; nothing is queued. Whether it went is returned. */
export function sendShips(msg: object): boolean {
  if (current?.readyState !== OPEN) return false;
  current.send(JSON.stringify(msg));
  return true;
}

/** A terminal's reconnect check for another station's ship or boat. */
export async function probeRemoteShip(a: ShipAddress, crew?: string): ReturnType<typeof probeShipList> {
  // The opened station's own list never holds the ship: it only says whether the server answers.
  const p = await probeShipList();
  if (p.kind !== 'ok') return p;
  if (!shipsFresh.value) return { kind: 'down' };
  const there = ships.value.some((s) => s.station === a.station && s.session === a.session && (crew === undefined || s.crew.some((c) => c.name === crew)));
  return { kind: 'ok', ships: there ? [{ session: a.session }] : [] };
}

let retryNow: (() => void) | undefined;

/** Probes at once instead of waiting out the backoff; the socket opens when the server answers. */
export function retryShips() {
  retryNow?.();
}

const RETRY_FIRST_MS = 1000;
const RETRY_MAX_MS = 10000;

/** Follows the ships over /ws/v1 until the returned function is called. */
export function watchShips(): () => void {
  let socket: WebSocket | undefined;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let delay = RETRY_FIRST_MS;
  let stopped = false;
  let probing = false;
  let connecting = false;

  const open = () => {
    // A second socket would deliver every message twice and leave its own retry chain behind.
    if (socket) {
      socket.onclose = null;
      socket.close();
    }
    const s = new WebSocket(shipsSocketUrl());
    socket = s;
    connecting = true;
    current = s;
    s.onopen = () => {
      connecting = false;
      shipsFresh.value = false;
      inboxFresh.value = false;
      shipsLink.value = 'open';
      markPaired();
      delay = RETRY_FIRST_MS;
      openers.forEach(guard);
    };
    s.onmessage = (e) => {
      const msg = JSON.parse(e.data);
      listeners.forEach((fn) => guard(() => fn(msg)));
      if (msg.type === 'ships') {
        // Together, so no view sees an offline station's ship as online and reaches for it.
        batch(() => {
          ships.value = msg.ships ?? [];
          offline.value = msg.offline ?? {};
          if (msg.paired) paired.value = msg.paired;
          completeShips.value = msg.complete_stations ?? [];
          shipsLoaded.value = true;
          shipsFresh.value = true;
        });
      } else if (msg.type === 'inbox') {
        // Together, so no view judges the new items by what was said of the old.
        batch(() => {
          completeItems.value = msg.complete_stations ?? [];
          inboxItems.value = msg.items ?? [];
          inboxLoaded.value = true;
          inboxFresh.value = true;
        });
      }
      else if (msg.type === 'move') {
        const to = moveTarget(msg, location.href);
        if (to) location.assign(to);
      } else if (msg.type === 'chat' && typeof msg.fleet === 'string') {
        const { type: _type, station, ...snap } = msg;
        chats.value = { ...chats.value, [refIn({ station: typeof station === 'string' ? station : undefined, fleet: msg.fleet })]: snap };
      } else if (msg.type === 'sources') {
        const from = otherStation(msg);
        if (from) hearThere(from, msg.sources ?? []);
        else {
          sources.value = msg.sources ?? [];
          sourcesLoaded.value = true;
        }
      }
      else if (msg.type === 'fleet_opened') {
        const from = otherStation(msg);
        if (from) openedThere(from, msg.fleet);
      }
      else if (msg.type === 'resources') resources.value = msg.resources ?? [];
      else if (msg.type === 'session_host') sessionHost.value = msg.host ?? null;
      else if (msg.type === 'attention' && isCount(msg.count)) {
        batch(() => {
          servedAttention.value = msg.count;
          servedBadge.value = isCount(msg.badge) ? msg.badge : null;
        });
      }
    };
    s.onclose = () => {
      connecting = false;
      shipsFresh.value = false;
      inboxFresh.value = false;
      shipsLink.value = 'reconnecting';
      schedule();
    };
  };

  const schedule = () => {
    const wait = delay;
    delay = Math.min(delay * 2, RETRY_MAX_MS);
    retry = setTimeout(probe, wait);
  };

  const probe = async () => {
    probing = true;
    const p = await probeShips();
    probing = false;
    if (stopped) return;
    if (p === 'signed-out') {
      shipsLink.value = 'signed-out';
      signedOut.value = true;
    } else if (p === 'unreachable') {
      shipsLink.value = 'unreachable';
      schedule();
    } else if (p === 'down') schedule();
    else open();
  };

  retryNow = () => {
    if (probing || connecting) return;
    clearTimeout(retry);
    delay = RETRY_FIRST_MS;
    void probe();
  };

  shipsLink.value = 'connecting';
  open();
  return () => {
    stopped = true;
    retryNow = undefined;
    clearTimeout(retry);
    if (socket) {
      if (current === socket) current = undefined;
      socket.onclose = null;
      socket.close();
    }
  };
}
