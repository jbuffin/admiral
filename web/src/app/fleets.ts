import { computed, effect, signal } from '@preact/signals';
import { fetchFleetsView, type Fleet, type FleetsView } from './api';
import { chatTerminalOf, go, loc, pathAfterFleetSwitch, provideFleets } from './router';
import { onShipsMessage, sources, sourcesLoaded } from './shipsLink';
import { fleetPaint } from './fleetPaint';
import { fleetAddress, fleetAddressOf, fleetRef, type FleetAddress } from './fleetAddress';
import { thisStation } from './shipAddress';

export { fleetPaint };
export const fleets = signal<(Fleet & { station?: string })[]>([]);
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

/** ?fleet=, else the last one chosen, else the first; an unknown or malformed ref falls through the same way. */
export function resolveFleet<F extends Fleet & { station?: string }>(list: F[], urlRef: string | null, storedRef: string | null): F | null {
  for (const ref of [urlRef, storedRef]) {
    const a = ref ? fleetAddressOf(ref) : null;
    const f = a && list.find((x) => fleetRef(fleetAddress(x)) === fleetRef(a));
    if (f) return f;
  }
  return list[0] ?? null;
}

const urlRef = () => new URLSearchParams(loc.value.search).get('fleet');

// Until this station's id is known, a ref naming a station may be this station's own, so nothing may replace it.
const undecided = (ref: string | null): ref is string => thisStation.value === '' && !!ref && !!fleetAddressOf(ref)?.station;

export const activeFleet = computed(() => resolveFleet(fleets.value, urlRef(), store.get()));

export const activeFleetAddress = computed<FleetAddress | null>(() => (activeFleet.value ? fleetAddress(activeFleet.value) : null));
export const activeFleetRef = computed(() => (activeFleetAddress.value ? fleetRef(activeFleetAddress.value) : null));

provideFleets(() => ({ active: activeFleetRef.value, keys: fleets.value.map((f) => fleetRef(fleetAddress(f))) }));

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
  void loadFleets();
  // The server sends config on every change, such as a dock's new model list; reloading takes the one parse of it.
  onShipsMessage((m) => {
    if (m.type === 'config') void loadFleets();
  });
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') void loadFleets();
  });
}

