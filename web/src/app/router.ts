import { signal } from '@preact/signals';
import { moduleOf, modulePath, resolveModule } from './modules';
import type { Source } from './api';
import { chatPeekOf, peekOf, shipAddressOf } from './shipAddress';
import { sources, sourcesLoaded } from './shipsLink';
import { SURFACES, type Surface } from './surfaces';

export { moduleOf, modulePath };

export const loc = signal({ path: location.pathname, search: location.search });

export const surfacePath = (s: Surface) => `/app/${s.id}`;

const segments = (path: string) => path.replace(/^\/app\/?/, '').replace(/\/$/, '').split('/');

export function surfaceOf(path: string): Surface | undefined {
  const [id, ...sub] = segments(path);
  // Below a station there are only a ship's own routes.
  if (id === 'stations') return SURFACES.find((x) => x.id === (shipAddressOf(path) ? 'ships' : peekOf(path) ? 'inbox' : chatPeekOf(path) ? 'chat' : undefined));
  const s = SURFACES.find((x) => x.id === id);
  if (s?.id === 'inbox' && sub.length > 0) return peekOf(path) ? s : undefined;
  if (s?.id === 'chat' && sub.length > 0) return chatPeekOf(path) || chatTerminalOf(path) || chatMessageOf(path) ? s : undefined;
  if (s?.id === 'ships' && sub.length === 1 && sub[0] !== '') return s;
  // Preferences alone has pages below it: /app/preferences/<fleet key>/<page>.
  // Campaigns has the Campaign page below it: /app/campaigns/<id>; Crew has a member: /app/crew/<name>, Missions a mission.
  const below =
    (s?.id === 'preferences' && sub.length === 2 && (PREFERENCES_PAGES as readonly string[]).includes(sub[1]) && (!GLOBAL_PAGES.includes(sub[1]) || sub[0] === 'admiral')) ||
    (s?.id === 'campaigns' && sub.length === 1) ||
    (s?.id === 'crew' && sub.length === 1) ||
    (s?.id === 'missions' && sub.length === 1) ||
    (s?.id === 'routines' && sub.length === 1);
  if (s && sub.length > 0 && !below) return undefined;
  return s;
}

/** The fleet's chat opened at one message. */
export const chatMessagePath = (ref: string, messageId: string) => `/app/chat/${encodeURIComponent(ref)}/message/${encodeURIComponent(messageId)}`;

export function chatMessageOf(path: string): { fleet: string; message: string } | null {
  const [id, fleet, kind, message, ...rest] = segments(path);
  if (id !== 'chat' || kind !== 'message' || !fleet || !message || rest.length > 0) return null;
  try {
    return { fleet: decodeURIComponent(fleet), message: decodeURIComponent(message) };
  } catch {
    return null;
  }
}

/** The fleet's chat session shown through the bridge, in place of the conversation. */
export const chatTerminalPath = (ref: string) => `/app/chat/${encodeURIComponent(ref)}/terminal`;

export function chatTerminalOf(path: string): string | null {
  const [id, fleet, kind, ...rest] = segments(path);
  if (id !== 'chat' || kind !== 'terminal' || !fleet || rest.length > 0) return null;
  try {
    return decodeURIComponent(fleet);
  } catch {
    return null;
  }
}

const PREFERENCES_PAGES = ['fleet', 'admiralbot', 'github', 'sources', 'capabilities', 'usage', 'limits', 'allow-rules', 'all-usage', 'ships', 'remote', 'stations', 'install', 'notifications'] as const;

const GLOBAL_PAGES: string[] = ['ships', 'remote', 'stations', 'all-usage', 'install', 'notifications'];

// The global pages live only under the reserved `admiral` segment; any other page there belongs to a fleet keyed `admiral`.
const globalPage = (path: string): 'ships' | 'remote' | 'stations' | 'all-usage' | 'install' | 'notifications' | null => {
  const [id, key, page] = segments(path);
  return id === 'preferences' && key === 'admiral' && GLOBAL_PAGES.includes(page) ? (page as 'ships' | 'remote' | 'stations' | 'all-usage' | 'install' | 'notifications') : null;
};

export const preferencesPath = '/app/preferences';
export const shipsSettingsPath = '/app/preferences/admiral/ships';
export const remotePath = '/app/preferences/admiral/remote';
export const stationsSettingsPath = '/app/preferences/admiral/stations';
export const notificationsPath = '/app/preferences/admiral/notifications';
export const usageAllPath = '/app/preferences/admiral/all-usage';
export const installPath = '/app/preferences/admiral/install';
export type PreferencesPage = (typeof PREFERENCES_PAGES)[number];

/** The Preferences paths of a fleet take its ref: the bare key on this station, `station:key` on another. */
export const githubPath = (ref: string) => `/app/preferences/${encodeURIComponent(ref)}/github`;

export const fleetPath = (ref: string) => `/app/preferences/${encodeURIComponent(ref)}/fleet`;

export const sourcesPath = (ref: string) => `/app/preferences/${encodeURIComponent(ref)}/sources`;

/** A fleet's Usage page; takes the fleet's ref. */
export const usagePath = (ref: string) => `/app/preferences/${encodeURIComponent(ref)}/usage`;

export const chatSettingsPath = (ref: string) => `/app/preferences/${encodeURIComponent(ref)}/admiralbot`;

export const capabilitiesPath = (fleetRef: string) => `/app/preferences/${encodeURIComponent(fleetRef)}/capabilities`;

/** True for the bare Preferences path, which a phone answers with the list of pages. */
export const preferencesBare = (path: string) => segments(path).join('/') === 'preferences';

/** The fleet ref a Preferences path names, if any. */
export function preferencesFleet(path: string): string | null {
  const [id, key] = segments(path);
  if (id !== 'preferences' || !key || globalPage(path)) return null;
  try {
    return decodeURIComponent(key);
  } catch {
    return null;
  }
}

/** The page below a fleet's Preferences group; sources when the path names none. */
export function preferencesPage(path: string): PreferencesPage {
  const global = globalPage(path);
  if (global) return global;
  const page = segments(path)[2];
  return (PREFERENCES_PAGES as readonly string[]).includes(page) && !GLOBAL_PAGES.includes(page) ? (page as PreferencesPage) : 'sources';
}

export const campaignPath = (id: string) => `/app/campaigns/${encodeURIComponent(id)}`;

/** The campaign id a Campaign page path names, if any. */
export function campaignOf(path: string): string | null {
  const [id, key, ...rest] = segments(path);
  if (id !== 'campaigns' || !key || rest.length > 0) return null;
  try {
    return decodeURIComponent(key);
  } catch {
    return null;
  }
}

export const crewPath = (name: string) => `/app/crew/${encodeURIComponent(name)}`;

/** The crew member a detail path names, if any. */
export function crewOf(path: string): string | null {
  const [id, key, ...rest] = segments(path);
  if (id !== 'crew' || !key || rest.length > 0) return null;
  try {
    return decodeURIComponent(key);
  } catch {
    return null;
  }
}

export const missionPath = (name: string) => `/app/missions/${encodeURIComponent(name)}`;

/** The mission a detail path names, if any. */
export function missionOf(path: string): string | null {
  const [id, name, ...rest] = segments(path);
  if (id !== 'missions' || !name || rest.length > 0) return null;
  try {
    return decodeURIComponent(name);
  } catch {
    return null;
  }
}

export const routinePath = (id: string) => `/app/routines/${encodeURIComponent(id)}`;

export const routineNewPath = '/app/routines/new';

export const routineCreating = (path: string) => routinePath('new') === path.replace(/\/$/, '');

const STANDING_ORDERS = 'standing-orders';

/** The routine a detail path names, if any; null for the list and for the new-routine path. */
export function routineOf(path: string): string | null {
  const [id, key, ...rest] = segments(path);
  if (id !== 'routines' || !key || key === 'new' || key === STANDING_ORDERS || rest.length > 0) return null;
  try {
    return decodeURIComponent(key);
  } catch {
    return null;
  }
}

export const standingOrdersPath = '/app/routines/standing-orders';

/** True for the Routines screen's Standing orders tab. */
export const standingOrdersTab = (path: string): boolean => path.replace(/\/$/, '') === standingOrdersPath;

/** A fleet's Limits page, landing on one field when named. */
export const limitsPath = (ref: string, field?: string): string => `/app/preferences/${encodeURIComponent(ref)}/limits${field ? `?field=${encodeURIComponent(field)}` : ''}`;

/** A Limits link's URL, built once for its href and its navigation; `fleetSearch` is empty for this station's fleet. */
export function limitsLink(ref: string, field: string | undefined, fleetSearch: string): { path: string; search: string; href: string } {
  if (!fleetSearch) {
    const path = limitsPath(ref, field);
    return { path, search: '', href: path };
  }
  const path = limitsPath(ref);
  const search = field ? `?field=${encodeURIComponent(field)}&${fleetSearch.slice(1)}` : fleetSearch;
  return { path, search, href: path + search };
}

/** A fleet's allow rules and skipped proposals. */
export const allowRulesPath = (ref: string): string => `/app/preferences/${encodeURIComponent(ref)}/allow-rules`;

/** The field a Limits page query names, if any. */
export const limitsFieldOf = (search: string): string | null => new URLSearchParams(search).get('field') || null;

function sync() {
  loc.value = { path: location.pathname, search: location.search };
}

export function go(path: string, search: string, replace = false) {
  history[replace ? 'replaceState' : 'pushState'](null, '', path + search);
  sync();
}

export interface FleetView {
  active: string | null;
  keys: string[];
  /** The shown fleet's station's sources; absent means this station's. */
  shown?: { list: Source[]; loaded: boolean };
}

// fleets.ts imports this file, so it hands its state over instead of being imported.
let fleetView = (): FleetView => ({ active: null, keys: [] });
export const provideFleets = (fn: () => FleetView) => {
  fleetView = fn;
};

const withFleet = (search: string, fleet: string) => {
  const q = new URLSearchParams(search);
  q.set('fleet', fleet);
  return `?${q}`;
};

/** Where a path that isn't a surface goes once its meaning is known: null keeps it, else the entry replacing it. */
export function settleTarget(path: string, search: string, list: Source[], loaded: boolean, fleet: FleetView): { path: string; search: string } | null {
  if (surfaceOf(path)) return null;
  const m = resolveModule(path, list, loaded);
  if (m?.state === 'pending') return null;
  if (m?.state === 'open') {
    // A module of another fleet opens that fleet, in place of the entry so Back doesn't return to the mismatch.
    return fleet.active && fleet.active !== m.fleet && fleet.keys.includes(m.fleet) ? { path, search: withFleet(search, m.fleet) } : null;
  }
  return { path: '/app/inbox', search };
}

/** The path a fleet switch lands on: a module page of another fleet is left for the inbox, so the switch sticks. */
export function pathAfterFleetSwitch(path: string, search: string, ref: string, list: Source[], loaded: boolean): string {
  if (surfaceOf(path)) return path;
  const m = resolveModule(path, list, loaded);
  return m?.state === 'open' && m.fleet !== ref ? '/app/inbox' : path;
}

function normalize() {
  // Reads every input before deciding, so an effect over it never goes idle.
  const view = fleetView();
  const here = { list: sources.value, loaded: sourcesLoaded.value };
  const { list, loaded } = view.shown ?? here;
  const t = settleTarget(location.pathname, location.search, list, loaded, view);
  const at = loc.value;
  if (t) history.replaceState(null, '', t.path + t.search);
  // An unchanged location isn't rewritten, or the effect over this would feed itself.
  if (at.path !== location.pathname || at.search !== location.search) sync();
}

/** Judges the path again, so /app, /app/ and unknown paths land on the inbox in place of the entry, for when the sources, the fleets or the path change. */
export const settleRoute = normalize;

export function startRouter() {
  addEventListener('popstate', normalize);
  normalize();
}
