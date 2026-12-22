import { computed, effect, signal, untracked } from '@preact/signals';
import { call, fetchFleetHoldFire, setFleetHoldFire } from './api';
import { activeFleetAddress } from './fleets';
import type { HoldFireState } from './routines';
import { offlineStation } from './shipsLink';
import { fleetApi, fleetRef, type FleetAddress } from './fleetAddress';

export const holdFire = signal<{ fleet: string; state: HoldFireState } | null>(null);

let seq = 0;
export async function refreshHoldFire(address: FleetAddress | undefined): Promise<void> {
  if (!address) return void (holdFire.value = null);
  const mine = ++seq;
  const r = await fetchFleetHoldFire<HoldFireState>(address);
  if (mine === seq && r.ok) holdFire.value = { fleet: fleetRef(address), state: r.data };
}

/** Turns this fleet's switch, or its station's all-fleets one, on or off, then reads the state back; the error text when refused. */
export async function setHoldFire(address: FleetAddress, scope: 'fleet' | 'all', on: boolean): Promise<string> {
  const r = scope === 'all' ? await call('POST', fleetApi(address, `/hold-fire/${on ? 'on' : 'off'}`)) : await setFleetHoldFire(address, on);
  await refreshHoldFire(address);
  return r.ok ? '' : r.error;
}

/** Keeps the active fleet's Hold fire state fresh: on a fleet change, every 15 s and when the window regains focus. AdmiralBot can turn it on, and no socket message says so. */
export function watchHoldFire() {
  // An offline station is not asked, and its return asks at once; a flag, as the relay sends a new map with every ships message.
  const away = computed(() => !!offlineStation(activeFleetAddress.value?.station));
  const read = (address: FleetAddress | null) => {
    if (!away.peek()) void refreshHoldFire(address ?? undefined);
  };
  const stop = effect(() => {
    const address = activeFleetAddress.value;
    void away.value;
    untracked(() => read(address));
  });
  const again = () => read(activeFleetAddress.peek());
  const timer = setInterval(again, 15_000);
  addEventListener('focus', again);
  return () => {
    stop();
    clearInterval(timer);
    removeEventListener('focus', again);
  };
}

/** What the last Stop all worker-launched stopped, as the page says it; a null fleet is an all-fleets stop, on `station` (this station when unset). */
export const stopResult = signal<{ fleet: string | null; station?: string; text: string } | null>(null);

/** Stops this fleet's live worker-launched ships, or every fleet's on its station, then reads the state back; the error text when refused or a ship would not stop. */
export async function stopWorkerShips(address: FleetAddress, scope: 'fleet' | 'all'): Promise<string> {
  const base = scope === 'all' ? '' : `/fleets/${encodeURIComponent(address.key)}`;
  const r = await call<{ stopped: string[]; failed: string[] }>('POST', fleetApi(address, `${base}/worker-ships/stop`));
  await refreshHoldFire(address);
  if (!r.ok) return r.error;
  const n = r.data.stopped.length;
  stopResult.value = { fleet: scope === 'all' ? null : fleetRef(address), station: address.station, text: `Stopped ${n} ${n === 1 ? 'ship' : 'ships'}` };
  return r.data.failed.length ? `Could not stop ${r.data.failed.join(', ')}.` : '';
}
