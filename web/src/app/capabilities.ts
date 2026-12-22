import { signal } from '@preact/signals';
import { checkHarness, fetchCapabilities, type CheckAnswer, type FleetCapabilities } from './api';
import type { FleetAddress } from './fleetAddress';
import { loadFleets, loadRemoteConfig } from './fleets';
import { otherStation } from './shipAddress';

// Each is keyed by the station that proved them, with `''` for this one, so a fleet of the same key elsewhere shares nothing.
export const capabilities = signal<Record<string, FleetCapabilities[]>>({});
export const capabilitiesLoaded = signal<Record<string, boolean>>({});
export const capabilitiesFailed = signal<Record<string, boolean>>({});

const stationKey = (a: { station?: string }) => otherStation(a) ?? '';
export const capabilitiesLoadedOf = (station?: string) => !!capabilitiesLoaded.value[stationKey({ station })];
export const capabilitiesFailedOf = (station?: string) => !!capabilitiesFailed.value[stationKey({ station })];

/** Harnesses being probed or whose last probe could not run, by station, fleet and harness. */
export const checking = signal<Record<string, boolean>>({});
export const checkErrors = signal<Record<string, string>>({});

export const checkKey = (fleet: FleetAddress, harness: string) => `${stationKey(fleet)}|${fleet.key}/${harness}`;

const set = <T,>(s: { value: Record<string, T> }, key: string, value: T | null) => {
  const next = { ...s.value };
  if (value === null) delete next[key];
  else next[key] = value;
  s.value = next;
};

// A check's answer is newer than any list of that station requested before it finished.
const epochs: Record<string, number> = {};

export async function loadCapabilities(station?: string) {
  const at = stationKey({ station });
  const started = epochs[at] ?? 0;
  try {
    const list = await fetchCapabilities(at || undefined);
    if (started === (epochs[at] ?? 0)) capabilities.value = { ...capabilities.value, [at]: list };
    capabilitiesFailed.value = { ...capabilitiesFailed.value, [at]: false };
  } catch {
    capabilitiesFailed.value = { ...capabilitiesFailed.value, [at]: true };
  }
  capabilitiesLoaded.value = { ...capabilitiesLoaded.value, [at]: true };
}

/** The list is the fleet's own station's, proven on that station's machine. */
export const capabilitiesOf = (fleet: FleetAddress): FleetCapabilities | undefined => capabilities.value[stationKey(fleet)]?.find((f) => f.key === fleet.key);

/** Runs the probes for one harness in one fleet and swaps its answer into that station's list. */
export async function recheck(fleet: FleetAddress, harness: string) {
  const key = checkKey(fleet, harness);
  const at = stationKey(fleet);
  if (checking.value[key]) return;
  set(checking, key, true);
  set(checkErrors, key, null);
  try {
    const { judge, ...answer }: CheckAnswer = await checkHarness(fleet, harness);
    epochs[at] = (epochs[at] ?? 0) + 1;
    capabilities.value = {
      ...capabilities.value,
      [at]: (capabilities.value[at] ?? []).map((f) =>
        f.key === fleet.key ? { ...f, judge: judge ?? f.judge, harnesses: f.harnesses.map((h) => (h.harness === harness ? { ...h, ...answer } : h)) } : f,
      ),
    };
  } catch (e) {
    set(checkErrors, key, e instanceof Error ? e.message : 'The check could not run.');
    // A failed check can still have changed what the station stores (a version that no longer answers clears every pass).
    epochs[at] = (epochs[at] ?? 0) + 1;
    await loadCapabilities(at || undefined);
  } finally {
    // What a fleet may choose (AdmiralBot's harness) follows its probes, so every check reads that station's fleets again.
    await (at ? loadRemoteConfig(at) : loadFleets());
    set(checking, key, null);
  }
}
