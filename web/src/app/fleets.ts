import { computed, effect, signal, untracked } from '@preact/signals';
import { fetchFleetsView, type Fleet, type FleetsView } from './api';
import { chatTerminalOf, go, loc, pathAfterFleetSwitch, provideFleets } from './router';
import { closeRemoteFleet, lastSources, offlineStation, onShipsMessage, onShipsOpen, openRemoteFleet, remoteSources, sources, sourcesLoaded } from './shipsLink';
import { fleetPaint, HEX } from './fleetPaint';
import { fleetAddress, fleetAddressOf, fleetRef, type FleetAddress, refIn, refOf } from './fleetAddress';
import { isLocal, thisStation } from './shipAddress';
import { needsUpdate, needsUpdateReason, offlineReason, onlyOn, pairedStations, stationName, stationsSettled, type ListedStation } from './stations';
import type { Limits } from './limitsForm';

export { fleetPaint };
export type ShownFleet = Fleet & { unavailable?: string };
/** This station's fleets only; settings pages replace the whole list. */
export const fleets = signal<ShownFleet[]>([]);
export const loaded = signal(false);
/** The default fleet the server resolved; `fallback` is true when none is picked or the picked one is gone. */
export const defaultFleet = signal({ key: '', fallback: true });

/** The group's home station id, '' when none is set. */
export const homeStation = signal('');

const STORE = 'admiral.app.fleet';
const store = {
  get() {
    try {
      return localStorage.getItem(STORE);
    } catch {
      return null;
    }
  },
  set(key: string) {
    try {
      localStorage.setItem(STORE, key);
    } catch {
      /* private window or blocked storage */
    }
  },
};

/** ?fleet=, else the last one chosen, else this station's first; an unknown or malformed ref falls through the same way. */
export function resolveFleet<F extends Fleet>(list: F[], urlRef: string | null, storedRef: string | null): F | null {
  for (const ref of [urlRef, storedRef]) {
    const a = ref ? fleetAddressOf(ref) : null;
    const f = a && list.find((x) => refOf(x) === fleetRef(a));
    if (f) return f;
  }
  return list.find((f) => !f.station) ?? null;
}

const urlRef = () => new URLSearchParams(loc.value.search).get('fleet');

const NO_CEILING = { level: 'A0' } as const;
const NO_LIMITS: Limits = {
  ceilings: { t1: NO_CEILING, t2: NO_CEILING, t3: NO_CEILING, fleet: NO_CEILING },
  sender_allowlist: [],
  rates: { launches_per_hour: 0, launches_per_sender_per_day: 0, concurrent: 0 },
  quiet_hours: [],
  repo_allowlist: [],
  wall_clock_minutes: 0,
  quota_hold_percent: 0,
  skip: { labels: [], senders: [], dedupe_keys: [] },
};

// Another station's colors reach this page's styles, so only plain hex passes; anything else paints by position.
function safePaint(f: { color?: string; ink?: string; color_index?: number }, place: number) {
  if (f.color_index == null && HEX.test(f.color ?? '') && HEX.test(f.ink ?? '')) return { color: f.color!, ink: f.ink!, color_index: undefined };
  return { color: '', ink: '', color_index: f.color_index ?? place };
}

/** A listed fleet before its station's config answers: enough to draw every surface, with nothing to launch. */
const summaryFleet = (station: string, f: ListedStation['fleets'][number], place: number): ShownFleet => ({
  station,
  key: f.key,
  name: f.name,
  ...safePaint(f, place),
  search_roots: [],
  owners: [],
  wake_reviewers: [],
  clone_root: '',
  can_launch: false,
  docks: [],
  chat: { harness: '', model: '', effort: '', context_threshold: 'never', on: false, off_reason: '', harnesses: [], harness_options: [], models: [], efforts: [] },
  notify: true,
  crew_sharing: { enabled: false, share_repo: '', sources: [] },
  preset: 'work',
  limits: NO_LIMITS,
  sentences: [],
  overridden: [],
});

// Each station's full fleet config, once its fleet has been opened.
export const remoteConfigs = signal<Record<string, Fleet[]>>({});
/** Each station's default fleet, as its config answered. */
export const remoteDefaults = signal<Record<string, { key: string; fallback: boolean }>>({});

/** Other stations' fleets, grouped by station name. */
export const remoteFleets = computed<ShownFleet[]>(() =>
  [...pairedStations.value]
    .filter((s) => !isLocal({ station: s.id }))
    .sort((a, b) => a.name.localeCompare(b.name))
    .flatMap((s) =>
      s.fleets
        .filter((f) => fleetAddressOf(`${s.id}:${f.key}`))
        .map((f, place) => {
          const full = remoteConfigs.value[s.id]?.find((x) => x.key === f.key);
          return full ? { ...full, ...safePaint(full, place), station: s.id } : summaryFleet(s.id, f, place);
        }),
    ),
);

/** Whether the fleet's Preferences can open: this station's, or another's that is online, paired and current. */
export function canOpenSettings(at: FleetAddress): boolean {
  if (isLocal(at)) return true;
  const station = at.station!;
  return !offlineStation(station) && !needsUpdate(station, 'openFleet') && pairedStations.value.some((s) => s.id === station);
}

/** Why the fleet's Preferences can't open, or undefined when they can. */
export function settingsReason(at: FleetAddress): string | undefined {
  if (canOpenSettings(at)) return undefined;
  const station = at.station!;
  return offlineStation(station) ? offlineReason(station) : needsUpdate(station, 'openFleet') ? needsUpdateReason(stationName(station)) : onlyOn(station);
}

/** Whether the fleet's station has sent its config, which AdmiralBot's own off screen needs before it links to settings. */
export const configRead = (at: FleetAddress): boolean => isLocal(at) || !!remoteConfigs.value[at.station!]?.some((f) => f.key === at.key);

/** Every station's fleets, as the switcher lists them. */
export const listedFleets = computed(() => [...fleets.value, ...remoteFleets.value]);
/** The listed fleets that can be shown. */
export const openableFleets = computed(() => listedFleets.value.filter((f) => !(f.station && needsUpdate(f.station, 'openFleet'))));

// A ref naming a station may be this station's own, or a fleet not listed yet, so nothing may replace it.
const undecided = (ref: string | null): ref is string => {
  const a = ref ? fleetAddressOf(ref) : null;
  if (!a?.station) return false;
  const listed = openableFleets.value.some((f) => refOf(f) === fleetRef(a));
  if (stationsSettled.value && !listed) return false;
  return thisStation.value === '' || !listed;
};

/** Whether the shown fleet waits on the station list. */
export const fleetPending = computed(() => undecided(urlRef() ?? store.get()));

// The other station's fleet last shown, for one its station stops listing while it needs an update.
let shown: { ref: string; fleet: ShownFleet } | null = null;

/** The wanted fleet with nothing to run, while its station needs an update to open it. */
function stranded(): ShownFleet | null {
  const listed = resolveFleet(listedFleets.value, urlRef(), store.get());
  const fleet = listed?.station ? listed : shown?.ref === (urlRef() ?? store.get()) ? shown.fleet : null;
  const id = fleet?.station;
  // A station removed from the group gives way to this station's fleet, as a reload would.
  if (!fleet || !id || !needsUpdate(id, 'openFleet')) return null;
  const reason = needsUpdateReason(stationName(id));
  return { ...fleet, unavailable: reason, can_launch: false, docks: [], chat: { ...fleet.chat, on: false, off_reason: reason } };
}

export const activeFleet = computed(() => {
  if (fleetPending.value) return null;
  const lost = stranded();
  if (lost) return lost;
  const found = resolveFleet(openableFleets.value, urlRef(), store.get());
  const station = found?.station;
  shown = station && !isLocal({ station }) ? { ref: refOf(found), fleet: found } : null;
  return found;
});

export const activeFleetAddress = computed<FleetAddress | null>(() => (activeFleet.value ? fleetAddress(activeFleet.value) : null));
export const activeFleetRef = computed(() => (activeFleetAddress.value ? fleetRef(activeFleetAddress.value) : null));

provideFleets(() => ({ active: activeFleetRef.value, keys: openableFleets.value.map((f) => refOf(f)), shown: shownSources.value }));

const shownStation = computed(() => {
  const station = activeFleetAddress.value?.station;
  return station && !isLocal({ station }) ? station : null;
});

/** The station to read and watch, if the shown fleet's can be. */
const activeStation = computed(() => (activeFleet.value?.unavailable ? null : shownStation.value));

/** The shown fleet's station while the relay says it is offline, with what is known of it. */
export const fleetGone = computed(() => {
  const station = shownStation.value;
  const gone = offlineStation(station ?? undefined);
  return station && gone ? { station, gone } : null;
});

// An offline station is neither read nor opened; its held config and sources stay for what the page still lists.
const reachableStation = computed(() => (fleetGone.value ? null : activeStation.value));

export function sourcesOn(there: FleetAddress | null) {
  const station = there?.station;
  if (!station || isLocal({ station })) return { list: sources.value, loaded: sourcesLoaded.value };
  // The live list is dropped on switching away and may be another fleet's, so offline reads what this fleet last sent.
  const list = offlineStation(station) ? lastSources.value[refIn({ station, fleet: there.key })] : remoteSources.value[station];
  return { list: list ?? [], loaded: !!list };
}

/** The sources the shown fleet may read, from its own station only, and whether that station has sent them. */
export const shownSources = computed(() => (fleetPending.value || (shownStation.value && !activeStation.value) ? { list: [], loaded: false } : sourcesOn(activeFleetAddress.value)));
export const fleetSources = computed(() => shownSources.value.list);

// One sequence per station, so a newer load drops only an older answer for the same station.
const configSeq: Record<string, number> = {};
const bumpConfigSeq = (station: string) => (configSeq[station] = (configSeq[station] ?? 0) + 1);

/** Reads another station's config again, after a change made through it; `any` reads a station that is not the shown fleet's, for a Preferences page. Answers why it could not read, or null. */
export async function loadRemoteConfig(station: string, any = false): Promise<string | null> {
  const mine = bumpConfigSeq(station);
  let answered: FleetsView | null = null;
  let failed: string | null = null;
  try {
    answered = await fetchFleetsView(station);
  } catch (e) {
    failed = e instanceof Error ? e.message : 'unreadable';
  }
  if (mine !== configSeq[station] || (!any && reachableStation.peek() !== station)) return null;
  // A page's own read keeps what is held on a failure and reports it; the shown fleet's load falls back to the summary.
  if (answered || !any) keepRemoteConfig(station, answered);
  return failed;
}

function keepRemoteConfig(station: string, view: { fleets: Fleet[]; default_fleet?: string; default_fleet_fallback?: boolean } | null) {
  const next = { ...remoteConfigs.peek() };
  const defaults = { ...remoteDefaults.peek() };
  if (view) {
    next[station] = view.fleets;
    // A save's answer without the default leaves the one held.
    if (view.default_fleet !== undefined) defaults[station] = { key: view.default_fleet, fallback: !!view.default_fleet_fallback };
  } else {
    delete next[station];
    delete defaults[station];
  }
  remoteConfigs.value = next;
  remoteDefaults.value = defaults;
}

/** The one writer for another station's config the page already holds, such as a save's answer; it also drops any older load still in flight. */
export function setRemoteConfig(station: string, view: { fleets: Fleet[]; default_fleet?: string; default_fleet_fallback?: boolean }) {
  bumpConfigSeq(station);
  keepRemoteConfig(station, view);
}

/** Writes a save's answer where the fleet lives: this station's list, or its own station's config. */
export function adoptFleets(at: FleetAddress, list: Fleet[]) {
  if (isLocal(at)) fleets.value = list;
  else setRemoteConfig(at.station!, { fleets: list });
}

/** Reads the fleet's station's config again and answers its fleets. */
export async function reloadFleets(at: FleetAddress): Promise<Fleet[]> {
  if (isLocal(at)) {
    await loadFleets();
    return fleets.value;
  }
  await loadRemoteConfig(at.station!, true);
  return remoteConfigs.peek()[at.station!] ?? [];
}

/** Loads another station's config as its fleet opens, and tells the socket which one fleet is open. */
function watchRemoteFleet() {
  let open: { station: string; fleet: string } | null = null;
  let paused = false;
  effect(() => {
    const station = reachableStation.value;
    if (station) untracked(() => void loadRemoteConfig(station));
  });
  effect(() => {
    // While the station is offline the open fleet is left as it is, so the sources already held still list.
    if (fleetGone.value) {
      paused = true;
      return;
    }
    const station = activeStation.value;
    const key = station ? activeFleetAddress.value!.key : null;
    const same = (open?.station ?? null) === station && (open?.fleet ?? null) === key;
    if (same && !paused) return;
    paused = false;
    untracked(() => {
      if (!same && open) closeRemoteFleet(open.station, open.fleet);
      open = station && key ? { station, fleet: key } : null;
      if (open) openRemoteFleet(open.station, open.fleet);
    });
  });
  onShipsOpen(() => {
    if (open && !fleetGone.peek()) openRemoteFleet(open.station, open.fleet);
    const station = reachableStation.peek();
    if (station) void loadRemoteConfig(station);
  });
}

export const fleetSearch = computed(() => {
  const url = urlRef();
  // Until a fleet resolves (config loading or failed), the URL's own ?fleet= passes through.
  const ref = undecided(url) ? url : (activeFleetRef.value ?? url);
  return ref ? `?fleet=${encodeURIComponent(ref)}` : '';
});

/** Remembers a fleet as the last one chosen, for a reload without ?fleet=. */
export const rememberFleet = (ref: string) => {
  if (!undecided(ref)) store.set(ref);
};

export function chooseFleet(ref: string) {
  rememberFleet(ref);
  // The terminal path names one fleet's chat session; another fleet opens on its conversation.
  const path = chatTerminalOf(loc.value.path) === null ? loc.value.path : '/app/chat';
  const there = sourcesOn(fleetAddressOf(ref));
  go(pathAfterFleetSwitch(path, loc.value.search, ref, there.list, there.loaded), `?fleet=${encodeURIComponent(ref)}`);
}

let loadSeq = 0;

const applyView = (view: FleetsView) => {
  fleets.value = view.fleets;
  defaultFleet.value = { key: view.default_fleet, fallback: view.default_fleet_fallback };
  homeStation.value = view.home_station;
};

/** The one writer for a config view the page already holds, such as a save's answer; it also drops any older load still in flight. */
export function setFleetsView(view: FleetsView) {
  loadSeq++;
  applyView(view);
}

export async function loadFleets() {
  const mine = ++loadSeq;
  try {
    const view = await fetchFleetsView();
    if (mine === loadSeq) applyView(view);
  } catch {
    /* keep the last list */
  }
  // A superseded load leaves the list empty; marking it loaded would send Preferences to Remote access.
  if (mine === loadSeq) loaded.value = true;
}

export function watchFleets() {
  // An unknown ?fleet= falls back to the resolved fleet; show its ref in the URL without a new history entry.
  effect(() => {
    const active = activeFleetRef.value;
    const url = urlRef();
    if (loaded.value && active && url !== null && url !== active && !undecided(url)) {
      const draft = new URLSearchParams(loc.value.search).get('draft');
      go(loc.value.path, `?fleet=${encodeURIComponent(active)}${draft ? `&draft=${encodeURIComponent(draft)}` : ''}`, true);
    }
  });
  watchRemoteFleet();
  void loadFleets();
  // The server sends config on every change, such as a dock's new model list; reloading takes the one parse of it.
  onShipsMessage((m) => {
    if (m.type === 'config') void loadFleets();
  });
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') void loadFleets();
  });
}

