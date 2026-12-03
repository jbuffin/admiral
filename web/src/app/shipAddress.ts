// The one place the shell spells a ship's routes, API paths and client-state keys.
import { signal } from '@preact/signals';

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
}

/** This station's ID, '' until known. */
export const thisStation = signal('');

export async function loadStation(): Promise<void> {}

export const shipPath = (_a: ShipAddress): string => '';

export const shipAddressOf = (_path: string): ShipAddress | null => null;

export const peekPath = (_t: PeekTarget): string => '';

export const peekOf = (_path: string): PeekTarget | null => null;

export const chatPeekPath = (_fleetKey: string, _a: ShipAddress, _id: string): string => '';

export const chatPeekOf = (_path: string): (PeekTarget & { item: string; fleet: string }) | null => null;

export const shipApi = (_a: ShipAddress, _rest = ''): string => '';

export const itemApi = (_a: ShipAddress, _id: string, _rest = ''): string => '';

export const bridgeSocketPath = (_a: ShipAddress, _crew?: string): string => '';

export const shipKey = (_a: ShipAddress): string => '';

export const addressOfKey = (_key: string): ShipAddress => ({ session: '' });
