import { signal } from '@preact/signals';
import { call } from './api';
import { thisStation } from './shipAddress';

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

/** The other stations of these ships that the loaded list does not name, as one comparable string. */
export const unlistedStations = (ships: { station?: string }[]): string =>
  [...new Set(ships.flatMap((s) => (s.station && s.station !== thisStation.value && !known.value.names.has(s.station) ? [s.station] : [])))].sort().join(',');
