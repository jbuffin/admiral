import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
// fleets.ts pulls in the generated shell tokens, which a unit run has not built.
const shown = vi.hoisted(() => {
  const box = () => {
    const b = { value: null as unknown, peek: () => b.value };
    return b;
  };
  return { activeFleet: box(), activeFleetAddress: box(), activeFleetRef: box() };
});
vi.mock('./fleets', () => shown);

import { holdFire, refreshHoldFire, setHoldFire, stopResult, stopWorkerShips, watchHoldFire } from './holdFireLink';
import { thisStation } from './shipAddress';

const answer = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

afterEach(() => vi.unstubAllGlobals());

describe('stopWorkerShips', () => {
  it('posts to the fleet route for this fleet, then reads Hold fire back', async () => {
    const fetchMock = vi.fn(async () => answer(200, { stopped: ['a'], failed: [] }));
    vi.stubGlobal('fetch', fetchMock);
    expect(await stopWorkerShips({ key: 'work' }, 'fleet')).toBe('');
    const calls = fetchMock.mock.calls as unknown as [string, RequestInit][];
    expect(calls[0][0]).toMatch(/\/fleets\/work\/worker-ships\/stop$/);
    expect(calls[0][1].method).toBe('POST');
    expect(calls.some(([url, init]) => /\/fleets\/work\/hold-fire$/.test(url) && (init?.method ?? 'GET') === 'GET')).toBe(true);
  });

  it('posts to the all-fleets route for the global button', async () => {
    const fetchMock = vi.fn(async () => answer(200, { stopped: [], failed: [] }));
    vi.stubGlobal('fetch', fetchMock);
    await stopWorkerShips({ key: 'work' }, 'all');
    const calls = fetchMock.mock.calls as unknown as [string, RequestInit][];
    expect(calls[0][0]).toMatch(/\/worker-ships\/stop$/);
    expect(calls[0][0]).not.toMatch(/\/fleets\//);
  });

  it('answers the refusal text, and names a ship that would not stop', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => answer(403, { error: 'an actor may not stop ships' })));
    expect(await stopWorkerShips({ key: 'work' }, 'fleet')).toBe('an actor may not stop ships');
    vi.stubGlobal('fetch', vi.fn(async () => answer(200, { stopped: [], failed: ['calm-otter'] })));
    expect(await stopWorkerShips({ key: 'work' }, 'fleet')).toContain('calm-otter');
  });
});

describe('the all-fleets Hold fire switch', () => {
  it('turns on and off at the unprefixed route', async () => {
    const fetchMock = vi.fn(async () => answer(200, {}));
    vi.stubGlobal('fetch', fetchMock);
    await setHoldFire({ key: 'work' }, 'all', true);
    await setHoldFire({ key: 'work' }, 'all', false);
    const calls = fetchMock.mock.calls as unknown as [string, RequestInit][];
    expect(calls.filter(([, init]) => init.method === 'POST').map(([url]) => url)).toEqual(['/api/v1/hold-fire/on', '/api/v1/hold-fire/off']);
  });
});

describe('the result of Stop all worker-launched', () => {
  it('says how many ships it stopped, in the singular for one', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => answer(200, { stopped: ['a'], failed: [] })));
    await stopWorkerShips({ key: 'work' }, 'fleet');
    expect(stopResult.value?.text).toBe('Stopped 1 ship');
    vi.stubGlobal('fetch', vi.fn(async () => answer(200, { stopped: ['a', 'b'], failed: [] })));
    await stopWorkerShips({ key: 'work' }, 'fleet');
    expect(stopResult.value?.text).toBe('Stopped 2 ships');
  });

  it('lists the ships it could not stop beside the count of those it did', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => answer(200, { stopped: ['a'], failed: ['b', 'c'] })));
    expect(await stopWorkerShips({ key: 'work' }, 'fleet')).toBe('Could not stop b, c.');
    expect(stopResult.value?.text).toBe('Stopped 1 ship');
  });
});

describe("another station's fleet", () => {
  const OTHER = 'fedcba9876543210fedcba9876543210';
  const relayed = `/api/v1/stations/${OTHER}/fleets/work/hold-fire`;
  const record = () => {
    const seen: string[] = [];
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      seen.push(`${init?.method ?? 'GET'} ${url}`);
      return answer(200, { on: false });
    });
    return seen;
  };

  beforeEach(() => {
    thisStation.value = '0123456789abcdef0123456789abcdef';
  });
  afterEach(() => {
    thisStation.value = '';
    Object.values(shown).forEach((b) => (b.value = null));
  });

  it("watches the shown fleet over the relayed route", () => {
    const seen = record();
    shown.activeFleet.value = { key: 'work', station: OTHER };
    shown.activeFleetAddress.value = { station: OTHER, key: 'work' };
    shown.activeFleetRef.value = `${OTHER}:work`;
    vi.stubGlobal('addEventListener', () => {});
    vi.stubGlobal('removeEventListener', () => {});
    const stop = watchHoldFire();
    stop();
    expect(seen).toEqual([`GET ${relayed}`]);
  });

  it('reads Hold fire over the relayed route and holds it under the fleet ref', async () => {
    const seen = record();
    await refreshHoldFire({ station: OTHER, key: 'work' });
    expect(seen).toEqual([`GET ${relayed}`]);
    expect(holdFire.value?.fleet).toBe(`${OTHER}:work`);
  });

  it("turns that fleet's switch on there, not on the local fleet of the same key", async () => {
    const seen = record();
    await setHoldFire({ station: OTHER, key: 'work' }, 'fleet', true);
    expect(seen).toEqual([`POST ${relayed}/on`, `GET ${relayed}`]);
  });
});
