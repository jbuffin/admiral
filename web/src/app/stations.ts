import { computed, effect, signal } from '@preact/signals';
import { call } from './api';
import { relativeTime } from './prSections';
import { loadStation, thisStation } from './shipAddress';
import { inboxItems, onShipsOpen, ships } from './shipsLink';

interface Station {
  id: string;
  name: string;
}

const known = signal<{ names: Map<string, string>; paired: boolean }>({ names: new Map(), paired: false });

/** Loads the names the station pill shows: the paired stations' and this station's own. */
export async function loadStations(): Promise<void> {
  const r = await call<{ self?: Station; stations?: Station[] }>('GET', '/stations');
  if (!r.ok) return;
  const paired = r.data.stations ?? [];
  const all = r.data.self ? [r.data.self, ...paired] : paired;
  known.value = { names: new Map(all.map((s) => [s.id, s.name])), paired: paired.length > 0 };
}

export const hasPairedStation = (): boolean => known.value.paired;

export const stationName = (id: string): string => known.value.names.get(id) ?? id.slice(0, 6);

/** What follows "offline": why, else when the station was last seen. */
export function offlineDetail({ seen, reason }: { seen?: string; reason?: string }): string {
  if (reason) return reason;
  // Go's zero time parses to before 1970.
  return seen && Date.parse(seen) > 0 ? `seen ${relativeTime(seen, Date.now())}` : 'never seen';
}

/** The other stations of these ships or items that the loaded list does not name, as one comparable string. */
const unlistedStations = (list: { station?: string }[]): string =>
  [...new Set(list.flatMap((s) => (s.station && s.station !== thisStation.value && !known.value.names.has(s.station) ? [s.station] : [])))].sort().join(',');

/** Reads this station's ID now, and on each socket open while it is still unknown. */
export function watchStation(onOpen: (fn: () => void) => () => void = onShipsOpen): () => void {
  void loadStation();
  return onOpen(() => {
    if (!thisStation.peek()) void loadStation();
  });
}

/** Loads the list now, and again when the ships or the Inbox items show a station it doesn't name. */
export function watchStations(): () => void {
  void loadStations();
  const unlisted = computed(() => unlistedStations([...ships.value, ...inboxItems.value]));
  // A computed notifies only on a new value, so a station that stays unlisted is asked for once.
  let seen = unlisted.peek();
  return effect(() => {
    const next = unlisted.value;
    if (next && next !== seen) void loadStations();
    seen = next;
  });
}
