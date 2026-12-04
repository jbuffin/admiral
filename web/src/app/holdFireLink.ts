import { effect, signal } from '@preact/signals';
import { call, fetchFleetHoldFire, setFleetHoldFire } from './api';
import { activeFleet } from './fleets';
import type { HoldFireState } from './routines';
import type { FleetAddress, LocalFleet } from './fleetAddress';

export const holdFire = signal<{ fleet: string; state: HoldFireState } | null>(null);

let seq = 0;
export async function refreshHoldFire(address: FleetAddress | undefined): Promise<void> {
  const fleet = address?.key;
  if (!fleet) return void (holdFire.value = null);
  const mine = ++seq;
  const r = await fetchFleetHoldFire<HoldFireState>({ key: fleet });
  if (mine === seq && r.ok) holdFire.value = { fleet, state: r.data };
}

/** Turns this fleet's switch, or the all-fleets one, on or off, then reads the state back; the error text when refused. */
export async function setHoldFire(address: FleetAddress, scope: 'fleet' | 'all', on: boolean): Promise<string> {
  const fleet = address.key;
  const r = scope === 'all' ? await call('POST', `/hold-fire/${on ? 'on' : 'off'}`) : await setFleetHoldFire({ key: fleet }, on);
  await refreshHoldFire({ key: fleet });
  return r.ok ? '' : r.error;
}

/** Keeps the active fleet's Hold fire state fresh: on a fleet change, every 15 s and when the window regains focus. AdmiralBot can turn it on, and no socket message says so. */
export function watchHoldFire() {
  const stop = effect(() => void refreshHoldFire(activeFleet.value ? { key: activeFleet.value.key } : undefined));
  const again = () => {
    const f = activeFleet.peek();
    void refreshHoldFire(f ? { key: f.key } : undefined);
  };
  const timer = setInterval(again, 15_000);
  addEventListener('focus', again);
  return () => {
    stop();
    clearInterval(timer);
    removeEventListener('focus', again);
  };
}

/** What the last Stop all worker-launched stopped, as the page says it. */
export const stopResult = signal('');

/** Stops this fleet's live worker-launched ships, or every fleet's, then reads the state back; the error text when refused or a ship would not stop. */
export async function stopWorkerShips(address: LocalFleet, scope: 'fleet' | 'all'): Promise<string> {
  const fleet = address.key;
  const base = scope === 'all' ? '' : `/fleets/${encodeURIComponent(fleet)}`;
  const r = await call<{ stopped: string[]; failed: string[] }>('POST', `${base}/worker-ships/stop`);
  await refreshHoldFire({ key: fleet });
  if (!r.ok) return r.error;
  const n = r.data.stopped.length;
  stopResult.value = `Stopped ${n} ${n === 1 ? 'ship' : 'ships'}`;
  return r.data.failed.length ? `Could not stop ${r.data.failed.join(', ')}.` : '';
}
