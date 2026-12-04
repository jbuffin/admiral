// The one place the shell spells a fleet's address.
import type { Fleet } from './api';

/** A fleet: a missing station, or one equal to `thisStation`, means this station. */
export interface FleetAddress {
  station?: string;
  key: string;
}
/** What a route that is not relayed takes. */
export interface LocalFleet {
  key: string;
  station?: string;
}
export interface SourceAddress {
  station?: string;
  key: string;
}
export interface CampaignAddress {
  station?: string;
  id: string;
}

export const fleetRef = (a: FleetAddress): string => a.key;

export const fleetAddressOf = (ref: string): FleetAddress | null => ({ key: ref });

export const isLocalFleet = (_a: FleetAddress): boolean => true;

export const localFleet = (a: FleetAddress): LocalFleet | null => ({ key: a.key });

export const fleetApi = (_a: FleetAddress, rest: string): string => rest;

export const fleetAddress = (f: Fleet & { station?: string }): FleetAddress => ({ key: f.key });
