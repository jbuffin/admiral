import { computed, effect, signal, untracked } from '@preact/signals';
import { fetchFleetsView, type Fleet, type FleetsView } from './api';
import { chatTerminalOf, go, loc, pathAfterFleetSwitch, provideFleets } from './router';
import { onShipsMessage, onShipsOpen, remoteSources, sendShips, sources, sourcesLoaded } from './shipsLink';
import { fleetPaint } from './fleetPaint';
import { fleetAddress, fleetAddressOf, fleetRef, type FleetAddress } from './fleetAddress';
import { isLocal, thisStation } from './shipAddress';
import { needsUpdate, pairedStations, stationsSettled, type ListedStation } from './stations';
import type { Limits } from './limitsForm';

export { fleetPaint };
type ShownFleet = Fleet & { station?: string };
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
export function resolveFleet<F extends Fleet & { station?: string }>(list: F[], urlRef: string | null, storedRef: string | null): F | null {
  for (const ref of [urlRef, storedRef]) {
    const a = ref ? fleetAddressOf(ref) : null;
    const f = a && list.find((x) => fleetRef(fleetAddress(x)) === fleetRef(a));
    if (f) return f;
  }
  return list.find((f) => !f.station) ?? null;
}

const urlRef = () => new URLSearchParams(loc.value.search).get('fleet');

const NO_CEILING = { level: 'A0' } as const;
const NO_LIMITS: Limits = {
  ceilings: { t1: NO_CEILING, t2: NO_CEILING, t3: NO_CEILING, t4: NO_CEILING, fleet: NO_CEILING },
  sender_allowlist: [],
  rates: { launches_per_hour: 0, launches_per_sender_per_day: 0, concurrent: 0 },
  quiet_hours: [],
  repo_allowlist: [],
  wall_clock_minutes: 0,
  spend: { lookout_call_usd: 0, daily_worker_usd: 0, reviewer_call_usd: 0 },
  quota_hold_percent: 0,
  write_deny: [],
  skip: { labels: [], senders: [], dedupe_keys: [] },
};

/** A listed fleet before its station's config answers: enough to draw every surface, with nothing to launch. */
const summaryFleet = (station: string, f: ListedStation['fleets'][number], place: number): ShownFleet => ({
  station,
  key: f.key,
  name: f.name,
  color: f.color ?? '',
  ink: f.ink ?? '',
  color_index: f.color_index ?? (f.color ? undefined : place),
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
const remoteConfigs = signal<Record<string, Fleet[]>>({});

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
          return full ? { ...full, station: s.id } : summaryFleet(s.id, f, place);
        }),
    ),
);

/** Every station's fleets, as the switcher lists them. */
export const listedFleets = computed(() => [...fleets.value, ...remoteFleets.value]);
/** The listed fleets that can be shown. */
export const openableFleets = computed(() => listedFleets.value.filter((f) => !(f.station && needsUpdate(f.station))));

// A ref naming a station may be this station's own, or a fleet not listed yet, so nothing may replace it.
const undecided = (ref: string | null): ref is string => {
  const a = ref ? fleetAddressOf(ref) : null;
  if (!a?.station) return false;
  return thisStation.value === '' || (!stationsSettled.value && !openableFleets.value.some((f) => fleetRef(fleetAddress(f)) === fleetRef(a)));
};

/** Whether the shown fleet waits on the station list. */
export const fleetPending = computed(() => undecided(urlRef() ?? store.get()));

export const activeFleet = computed(() => (fleetPending.value ? null : resolveFleet(openableFleets.value, urlRef(), store.get())));

export const activeFleetAddress = computed<FleetAddress | null>(() => (activeFleet.value ? fleetAddress(activeFleet.value) : null));
export const activeFleetRef = computed(() => (activeFleetAddress.value ? fleetRef(activeFleetAddress.value) : null));

provideFleets(() => ({ active: activeFleetRef.value, keys: openableFleets.value.map((f) => fleetRef(fleetAddress(f))) }));

const activeStation = computed(() => {
  const station = activeFleetAddress.value?.station;
  return station && !isLocal({ station }) ? station : null;
});

let configSeq = 0;

async function loadRemoteConfig(station: string) {
  const mine = ++configSeq;
  let answered: Fleet[] | null = null;
  try {
    answered = (await fetchFleetsView(station)).fleets;
  } catch {
    /* offline or unreadable: the summary stands */
  }
  if (mine !== configSeq || activeStation.peek() !== station) return;
  const next = { ...remoteConfigs.peek() };
  if (answered) next[station] = answered;
  else delete next[station];
  remoteConfigs.value = next;
}

/** Loads another station's config as its fleet opens, and tells the socket which one fleet is open. */
function watchRemoteFleet() {
  let open: { station: string; fleet: string } | null = null;
  effect(() => {
    const station = activeStation.value;
    if (station) untracked(() => void loadRemoteConfig(station));
  });
  effect(() => {
    const station = activeStation.value;
    const key = station ? activeFleetAddress.value!.key : null;
    if ((open?.station ?? null) === station && (open?.fleet ?? null) === key) return;
    untracked(() => {
      if (open) {
        sendShips({ type: 'fleet_close', ...open });
        const { [open.station]: _closed, ...rest } = remoteSources.value;
        remoteSources.value = rest;
      }
      open = station && key ? { station, fleet: key } : null;
      if (open) sendShips({ type: 'fleet_open', ...open });
    });
  });
  onShipsOpen(() => {
    if (open) sendShips({ type: 'fleet_open', ...open });
    const station = activeStation.peek();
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
  go(pathAfterFleetSwitch(path, loc.value.search, ref, sources.value, sourcesLoaded.value), `?fleet=${encodeURIComponent(ref)}`);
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

