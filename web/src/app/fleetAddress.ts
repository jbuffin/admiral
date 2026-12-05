// The one place the shell spells a fleet's address.
import type { Fleet } from './api';
import { isLocal, otherStation, STATION_ID, stationApi } from './shipAddress';

// shipAddress.ts, api.ts and this module import each other, so use those imports only inside functions.

/** A fleet: a missing station, or one equal to `thisStation`, means this station. */
export interface FleetAddress {
  station?: string;
  key: string;
}
/** What a route that is not relayed takes. */
export interface LocalFleet {
  key: string;
  station?: never;
}
/** An order source on a station. */
export interface SourceAddress {
  station?: string;
  key: string;
}
export interface CampaignAddress {
  station?: string;
  id: string;
}

/** An address's string form: the bare key on this station. */
export const fleetRef = (a: FleetAddress): string => {
  const station = otherStation(a);
  return station ? `${station}:${a.key}` : a.key;
};

/** The address a ref names, or null when it names none. */
export const fleetAddressOf = (ref: string): FleetAddress | null => {
  // The key is the server's rule: `.` or `..` would collapse in a path and reach another route.
  const m = new RegExp(`^(?:(${STATION_ID}):)?([A-Za-z0-9_-]+)$`).exec(ref);
  if (!m) return null;
  const [, station, key] = m;
  return otherStation({ station }) ? { station, key } : { key };
};

/** The ref of the fleet a ship or campaign belongs to. */
export const refIn = (x: { station?: string; fleet: string }): string => fleetRef({ station: x.station, key: x.fleet });

export const isLocalFleet = (a: FleetAddress): boolean => isLocal(a);

/** The fleet as a route that is not relayed takes it, or null on another station. */
export const localFleet = (a: FleetAddress): LocalFleet | null => (isLocal(a) ? { key: a.key } : null);

/** A path to follow /api/v1, behind the station's prefix when it is another's; `rest` starts with `/`. */
export const onStation = (station: string | undefined, rest: string): string => {
  // A station of `..` would collapse the relay prefix and land the call on this station.
  if (station && !new RegExp(`^${STATION_ID}$`).test(station)) throw new Error('not a station id');
  const other = otherStation({ station });
  return other ? stationApi(other, rest) : rest;
};

export const fleetApi = (a: FleetAddress, rest: string): string => onStation(a.station, rest);

export const fleetAddress = (f: Fleet): FleetAddress => (f.station ? { station: f.station, key: f.key } : { key: f.key });

/** A listed fleet's ref. */
export const refOf = (f: Fleet): string => fleetRef(fleetAddress(f));
