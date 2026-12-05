/** Fleet addresses: their string form, what reads as local, and what the types refuse. */
import { fleetAddress, fleetAddressOf, fleetApi, fleetRef, isLocalFleet, localFleet, type LocalFleet } from './fleetAddress';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fetchCampaign, fetchFleetHoldFire, fetchSources, getNotes, saveFleet, setCampaignAutoMerge, setFleetHoldFire, type Fleet } from './api';
import { thisStation } from './shipAddress';

const SELF = '0123456789abcdef0123456789abcdef';
const OTHER = 'fedcba9876543210fedcba9876543210';

beforeEach(() => {
  thisStation.value = SELF;
});
afterEach(() => {
  thisStation.value = '';
  vi.unstubAllGlobals();
});

describe('a fleet ref', () => {
  it("is a local fleet's bare key", () => {
    expect(fleetRef({ key: 'work' })).toBe('work');
    expect(fleetRef({ station: SELF, key: 'work' })).toBe('work');
    expect(fleetAddressOf('work')).toEqual({ key: 'work' });
  });

  it("names another station before the key, and parses back", () => {
    const ref = fleetRef({ station: OTHER, key: 'work' });
    expect(ref).toBe(`${OTHER}:work`);
    expect(fleetAddressOf(ref)).toEqual({ station: OTHER, key: 'work' });
  });

  it('reads as local when it names this station, and builds a bare path', async () => {
    const seen: string[] = [];
    vi.stubGlobal('fetch', async (url: string) => {
      seen.push(url);
      return new Response('{}', { status: 200 });
    });
    const a = fleetAddressOf(`${SELF}:work`)!;
    expect(a).toEqual({ key: 'work' });
    await getNotes(a);
    expect(seen).toEqual(['/api/v1/chat/work/notes']);
  });

  it.each(['abc:work', `${OTHER}:`, ':work', `${OTHER.toUpperCase()}:work`, '', '.', '..', 'a/b', 'a b', `${OTHER}:..`, `${OTHER}:a/b`])('"%s" is no address', (ref) => {
    expect(fleetAddressOf(ref)).toBeNull();
  });
});

describe('a local or remote fleet', () => {
  it('is local with no station or this one, and not with another', () => {
    expect(isLocalFleet({ key: 'work' })).toBe(true);
    expect(isLocalFleet({ station: SELF, key: 'work' })).toBe(true);
    expect(isLocalFleet({ station: OTHER, key: 'work' })).toBe(false);
  });

  it('narrows to a local fleet only when it is one', () => {
    expect(localFleet({ station: OTHER, key: 'work' })).toBeNull();
    expect(localFleet({ key: 'work' })).toStrictEqual({ key: 'work' });
    expect(localFleet({ station: SELF, key: 'work' })).toStrictEqual({ key: 'work' });
  });

  it("puts another station's prefix in front of a fleet route, and none in front of a local one", () => {
    expect(fleetApi({ station: OTHER, key: 'work' }, '/chat/work/notes')).toBe(`/stations/${OTHER}/chat/work/notes`);
    expect(fleetApi({ station: SELF, key: 'work' }, '/fleets/work/repos')).toBe('/fleets/work/repos');
  });

  it("takes its address from the config's fleet and the station it came from", () => {
    const fleet = { key: 'work' } as Fleet;
    expect(fleetRef(fleetAddress(fleet))).toBe('work');
    expect(fleetAddress({ ...fleet, station: OTHER })).toEqual({ station: OTHER, key: 'work' });
  });
});

describe('a station that is no station id', () => {
  const calls: [string, (station: string) => unknown][] = [
    ['a fleet read', (station) => fetchFleetHoldFire({ station, key: 'work' })],
    ['a fleet action', (station) => setFleetHoldFire({ station, key: 'work' }, true)],
    ['a campaign read', (station) => fetchCampaign({ station, id: 'c1' })],
    ['a source list', (station) => fetchSources(station)],
  ];

  describe.each(['..', '.', 'abc', OTHER.toUpperCase(), `${OTHER}/..`])('"%s"', (station) => {
    it.each(calls)('sends nothing for %s', async (_what, run) => {
      const seen: string[] = [];
      vi.stubGlobal('fetch', async (url: string) => {
        seen.push(url);
        return new Response('{}', { status: 200 });
      });
      // Refusing may throw or answer an error; either way nothing is sent.
      await Promise.resolve()
        .then(() => run(station))
        .catch(() => {});
      expect(seen).toEqual([]);
    });
  });
});

// Checked by `npm run typecheck`, never run.
export function types() {
  const local: LocalFleet = { key: 'work' };
  void saveFleet(local, { notify: true });
  void setCampaignAutoMerge(local, 'c1', true);
  // @ts-expect-error another station's address is no local fleet
  const remote: LocalFleet = { station: OTHER, key: 'work' };
  void remote;
  // @ts-expect-error a fleet's settings are saved only on this station
  void saveFleet({ station: OTHER, key: 'work' }, { notify: true });
  // @ts-expect-error a ref string is no local fleet
  void saveFleet(`${OTHER}:work`, { notify: true });
  // @ts-expect-error auto-merge is not relayed
  void setCampaignAutoMerge({ station: OTHER, key: 'work' }, 'c1', true);
}
