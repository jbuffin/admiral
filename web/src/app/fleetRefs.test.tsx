/** The shown fleet by fleet ref: what the URL and localStorage pick, and what is written back. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Fleet } from './api';

const SELF = '0123456789abcdef0123456789abcdef';
const OTHER = 'fedcba9876543210fedcba9876543210';
const AWAY = `${OTHER}:zulu`;
const STORE = 'admiral.app.fleet';

const fleet = (key: string, name: string, station?: string) => ({ key, name, docks: [], station }) as unknown as Fleet & { station?: string };
const local = [fleet('alpha', 'Homeport'), fleet('zulu', 'Westwind')];
const all = [...local, fleet('zulu', 'Far harbor', OTHER)];

beforeEach(() => {
  localStorage.clear();
  vi.stubGlobal('fetch', async () => new Response(JSON.stringify({ fleets: all }), { status: 200 }));
  vi.stubGlobal('WebSocket', class extends EventTarget { close() {} });
});
afterEach(() => vi.unstubAllGlobals());

/** A page loaded fresh at `search`: its own module state, as a reload has. */
async function load(search: string, { stored, station = SELF, list = all }: { stored?: string; station?: string; list?: typeof all } = {}) {
  vi.resetModules();
  history.replaceState(null, '', `/app/ships${search}`);
  if (stored !== undefined) localStorage.setItem(STORE, stored);
  const f = await import('./fleets');
  const { thisStation } = await import('./shipAddress');
  thisStation.value = station;
  f.fleets.value = list;
  return { ...f, thisStation };
}

const q = (ref: string) => `?fleet=${encodeURIComponent(ref)}`;
const urlRef = () => new URLSearchParams(location.search).get('fleet');

describe('which fleet is shown', () => {
  it("takes another station's fleet from a ref in the URL", async () => {
    const f = await load(q(AWAY), { stored: 'alpha' });
    expect(f.activeFleet.value?.name).toBe('Far harbor');
    expect(f.activeFleetAddress.value).toEqual({ station: OTHER, key: 'zulu' });
    expect(f.activeFleetRef.value).toBe(AWAY);
  });

  it("takes another station's fleet from the stored ref when the URL names none", async () => {
    const f = await load('', { stored: AWAY });
    expect(f.activeFleet.value?.name).toBe('Far harbor');
  });

  it("reads a ref naming this station as this station's fleet", async () => {
    const f = await load(q(`${SELF}:zulu`));
    expect(f.activeFleet.value?.name).toBe('Westwind');
    expect(f.activeFleetRef.value).toBe('zulu');
    expect(f.activeFleetAddress.value).toEqual({ key: 'zulu' });
  });

  it.each(['..', `${OTHER}:..`, '', 'a/b', '..:zulu', 'abc:zulu', `${OTHER.toUpperCase()}:zulu`, 'nope'])('falls through to the stored fleet, then the first, for "%s"', async (ref) => {
    const stored = await load(q(ref), { stored: 'zulu' });
    expect(stored.activeFleet.value?.name).toBe('Westwind');
    expect(stored.activeFleetAddress.value).toEqual({ key: 'zulu' });
    localStorage.clear();
    const first = await load(q(ref));
    expect(first.activeFleet.value?.name).toBe('Homeport');
    expect(first.activeFleetAddress.value).toEqual({ key: 'alpha' });
  });
});

describe('what is written back', () => {
  it("writes another station's ref, encoded, to the search and to storage", async () => {
    const f = await load(q('alpha'));
    f.chooseFleet(AWAY);
    expect(location.search).toBe(`?fleet=${OTHER}%3Azulu`);
    expect(localStorage.getItem(STORE)).toBe(AWAY);
    expect(f.fleetSearch.value).toBe(`?fleet=${OTHER}%3Azulu`);
  });

  it("writes a local fleet's bare key to the search and to storage", async () => {
    const f = await load(q('alpha'));
    f.chooseFleet('zulu');
    expect(location.search).toBe('?fleet=zulu');
    expect(localStorage.getItem(STORE)).toBe('zulu');
    expect(f.fleetSearch.value).toBe('?fleet=zulu');
  });

  it('corrects an unknown ref in place', async () => {
    const far = { id: OTHER, name: 'Studio', online: true, fleets: [{ key: 'zulu', name: 'Far harbor' }], missing: [] };
    vi.stubGlobal('fetch', async (url: string) => new Response(JSON.stringify(String(url).endsWith('/stations') ? { stations: [far] } : { fleets: all }), { status: 200 }));
    const f = await load(q(`${OTHER}:nope`), { stored: AWAY });
    const entries = history.length;
    // A station ref is corrected only once the station list says it names nothing.
    await (await import('./stations')).loadStations();
    f.watchFleets();
    await vi.waitFor(() => expect(f.loaded.value).toBe(true));
    expect(urlRef()).toBe(AWAY);
    expect(history.length).toBe(entries);
  });

  it("leaves another station's ref in the URL once the fleets load", async () => {
    const f = await load(q(AWAY));
    f.watchFleets();
    await vi.waitFor(() => expect(f.loaded.value).toBe(true));
    expect(location.search).toBe(`?fleet=${OTHER}%3Azulu`);
  });
});

describe("a ref naming a station before this station's id is known", () => {
  it("keeps the URL and stores nothing, then settles on this station's bare key", async () => {
    const f = await load(q(`${SELF}:zulu`), { station: '', list: local });
    vi.stubGlobal('fetch', async () => new Response(JSON.stringify({ fleets: local }), { status: 200 }));
    f.watchFleets();
    await vi.waitFor(() => expect(f.loaded.value).toBe(true));
    expect(urlRef()).toBe(`${SELF}:zulu`);
    expect(f.fleetSearch.value).toBe(q(`${SELF}:zulu`));
    expect(localStorage.getItem(STORE)).toBeNull();

    f.thisStation.value = SELF;
    await vi.waitFor(() => expect(location.search).toBe('?fleet=zulu'));
    expect(f.activeFleet.value?.name).toBe('Westwind');
  });
});
