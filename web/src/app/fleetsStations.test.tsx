/** Other stations' fleets as the page holds them: listing, deep links, config, and what the socket is told. */
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ATTIC, AWAY, boot, dock, FakeSocket, fleet, GONE, listed, opens, socket, STUDIO, stopAll, studio, stubServer, urlRef } from './testRemoteFleets';

afterEach(stopAll);

const q = (ref: string) => `/app/ships?fleet=${encodeURIComponent(ref)}`;
const config = (station: string) => `GET /api/v1/stations/${station}/config`;
const attic = () => listed(ATTIC, 'Attic', [{ key: 'zulu', name: 'Loft', color: '#884400', ink: '#ffffff' }]);

/** Loaded with both the local config and the station list answered. */
async function ready(url = q('alpha'), setup: (server: ReturnType<typeof stubServer>) => void = () => {}) {
  const server = stubServer();
  setup(server);
  const page = await boot(url);
  await vi.waitFor(() => expect(page.fleets.loaded.value).toBe(true));
  await vi.waitFor(() => expect(server.count('GET /api/v1/stations')).toBeGreaterThan(0));
  await vi.waitFor(() => expect(page.address.thisStation.value).not.toBe(''));
  return { server, ...page };
}

const shows = (page: Awaited<ReturnType<typeof ready>>, name: string) => vi.waitFor(() => expect(page.fleets.activeFleet.value?.name).toBe(name));

describe("a deep link to another station's fleet", () => {
  it('shows no fleet until the station list answers, then opens that fleet', async () => {
    const server = stubServer();
    const answer = server.hold('/api/v1/stations');
    const page = await boot(q(AWAY));
    await vi.waitFor(() => expect(page.fleets.loaded.value).toBe(true));
    await vi.waitFor(() => expect(page.address.thisStation.value).not.toBe(''));
    expect(page.fleets.activeFleet.value).toBeNull();
    expect(urlRef()).toBe(AWAY);
    expect(page.fleets.fleetSearch.value).toBe(`?fleet=${encodeURIComponent(AWAY)}`);
    expect(localStorage.getItem('admiral.app.fleet')).toBeNull();
    answer();
    await vi.waitFor(() => expect(page.fleets.activeFleet.value?.name).toBe('Far harbor'));
    expect(urlRef()).toBe(AWAY);
  });

  it("settles on this station's fleet when the station list cannot be read", async () => {
    const server = stubServer();
    server.stationsFail = true;
    const answer = server.hold('/api/v1/stations');
    const page = await boot(q(AWAY));
    await vi.waitFor(() => expect(page.fleets.loaded.value).toBe(true));
    await vi.waitFor(() => expect(page.address.thisStation.value).not.toBe(''));
    expect(page.fleets.activeFleet.value).toBeNull();
    expect(urlRef()).toBe(AWAY);
    answer();
    await vi.waitFor(() => expect(urlRef()).toBe('alpha'));
    expect(page.fleets.activeFleet.value?.name).toBe('Homeport');
  });
});

describe('a link naming a station the answered list does not have', () => {
  it("settles on this station's fleet before this station's id is read", async () => {
    const server = stubServer();
    server.hold('/api/v1/version');
    const page = await boot(q(`${ATTIC}:zulu`));
    await vi.waitFor(() => expect(urlRef()).toBe('alpha'));
    expect(page.fleets.activeFleet.value?.name).toBe('Homeport');
    expect(page.address.thisStation.value).toBe('');
  });
});

describe("which of another station's fleets can be shown", () => {
  it('keeps showing it after this station saves its own fleets', async () => {
    const page = await ready(q(AWAY));
    await shows(page, 'Far harbor');
    page.fleets.setFleetsView({ fleets: [fleet('alpha', 'Renamed') as never], default_fleet: 'alpha', default_fleet_fallback: true, home_station: '' });
    expect(page.fleets.activeFleet.value?.name).toBe('Far harbor');
    expect(urlRef()).toBe(AWAY);
  });

  it('takes none listed under a malformed station id or fleet key', async () => {
    const page = await ready(q('alpha'), (server) => {
      server.stations = [
        listed('../..', 'Bad', [{ key: 'zulu', name: 'Bad id' }]),
        listed(STUDIO, 'Studio', [
          { key: '..', name: 'Bad key' },
          { key: 'a/b', name: 'Slash key' },
          { key: 'zulu', name: 'Far harbor' },
        ]),
      ];
    });
    page.fleets.chooseFleet(AWAY);
    await shows(page, 'Far harbor');
    for (const ref of ['../..:zulu', `${STUDIO}:..`, `${STUDIO}:a/b`]) {
      page.fleets.chooseFleet(ref);
      expect(page.fleets.activeFleet.value?.name, ref).toBe('Homeport');
    }
  });
});

describe("another station's fleet colors", () => {
  const unsafe = { color: 'url(//x)', ink: '#fff;x' };
  const shown = (page: Awaited<ReturnType<typeof ready>>) => {
    const f = page.fleets.activeFleet.value!;
    return [f.color, f.ink, f.color_index];
  };

  it.each([
    ['six hex digits, either case, are kept', { color: '#AbC123', ink: '#ffffff' }, ['#AbC123', '#ffffff', undefined]],
    ['anything else falls back to the position', unsafe, ['', '', 0]],
  ])('%s', async (_, colors, want) => {
    const page = await ready(q(AWAY), (server) => {
      server.stations = [listed(STUDIO, 'Studio', [{ key: 'zulu', name: 'Far harbor', ...colors }])];
    });
    await shows(page, 'Far harbor');
    expect(shown(page)).toEqual(want);
  });

  it("are checked in the station's full config too", async () => {
    const page = await ready(q(AWAY), (server) => {
      server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock], ...unsafe })];
    });
    await vi.waitFor(() => expect(page.fleets.activeFleet.value?.docks).toHaveLength(1));
    expect(shown(page)).toEqual(['', '', 0]);
  });
});

describe("another station's fleet config", () => {
  it("replaces the listed summary with the station's docks once it answers", async () => {
    const page = await ready(q(AWAY), (server) => {
      server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
    });
    await vi.waitFor(() => expect(page.fleets.activeFleet.value?.docks.map((d) => d.harness)).toEqual(['claude']));
    expect(page.fleets.activeFleetRef.value).toBe(AWAY);
  });

  it('is read again when the ships socket opens', async () => {
    const page = await ready(q(AWAY));
    await vi.waitFor(() => expect(page.server.count(config(STUDIO))).toBeGreaterThan(0));
    page.server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
    socket().onopen?.();
    await vi.waitFor(() => expect(page.fleets.activeFleet.value?.docks.map((d) => d.harness)).toEqual(['claude']));
  });

  it('is kept across a switch between two fleets of one station', async () => {
    const page = await ready(q(AWAY), (server) => {
      server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] }), fleet('yankee', 'Far reef', { clone_root: '/reef' })];
    });
    await vi.waitFor(() => expect(page.fleets.activeFleet.value?.docks).toHaveLength(1));
    page.fleets.chooseFleet(`${STUDIO}:yankee`);
    expect(page.fleets.activeFleet.value?.clone_root).toBe('/reef');
    expect(page.server.count(config(STUDIO))).toBe(1);
  });

  it('is not undone by an older read that fails after a newer one answered', async () => {
    const page = await ready(q('alpha'));
    const read = vi.spyOn(await import('./api'), 'fetchFleetsView');
    const path = `/api/v1/stations/${STUDIO}/config`;
    const release = page.server.hold(path);
    page.fleets.chooseFleet(AWAY);
    await vi.waitFor(() => expect(page.server.count(config(STUDIO))).toBe(1));
    delete page.server.holds[path];
    page.server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
    socket().onopen?.();
    await vi.waitFor(() => expect(page.fleets.activeFleet.value?.docks).toHaveLength(1));
    delete page.server.configs[STUDIO];
    release();
    await expect(read.mock.results[0].value).rejects.toThrow();
    expect(page.fleets.activeFleet.value?.docks).toHaveLength(1);
  });
});

describe('the station list', () => {
  it('is read again when the ships socket opens, listing a fleet added since', async () => {
    const page = await ready(q('alpha'), (server) => {
      server.stations = [];
    });
    page.server.stations = [attic()];
    socket().onopen?.();
    await vi.waitFor(() => {
      page.fleets.chooseFleet(`${ATTIC}:zulu`);
      expect(page.fleets.activeFleet.value?.name).toBe('Loft');
    });
  });
});

describe('what the ships socket is told', () => {
  const open = (type: string, station: string, name = 'zulu') => ({ type, station, fleet: name });

  it('opens a chosen remote fleet and closes it on switching away, one at a time', async () => {
    const page = await ready(q('alpha'), (server) => {
      server.stations = [...server.stations, attic()];
    });
    socket().onopen?.();
    page.fleets.chooseFleet(AWAY);
    await vi.waitFor(() => expect(opens()).toEqual([open('fleet_open', STUDIO)]));
    page.fleets.chooseFleet(`${ATTIC}:zulu`);
    await vi.waitFor(() => expect(opens().slice(1)).toEqual([open('fleet_close', STUDIO), open('fleet_open', ATTIC)]));
    page.fleets.chooseFleet('alpha');
    await vi.waitFor(() => expect(opens().slice(3)).toEqual([open('fleet_close', ATTIC)]));
  });

  it('opens the remote fleet again after a reconnect', async () => {
    await ready(q(AWAY));
    socket().onopen?.();
    await vi.waitFor(() => expect(opens()).toContainEqual(open('fleet_open', STUDIO)));
    const first = socket();
    first.drop();
    (await import('./shipsLink')).retryShips();
    await vi.waitFor(() => expect(FakeSocket.ships()).toHaveLength(2));
    socket().onopen?.();
    await vi.waitFor(() => expect(socket().sent.filter((m) => m.type === 'fleet_open')).toEqual([open('fleet_open', STUDIO)]));
  });

  it("drops that station's sources when its fleet is closed", async () => {
    const page = await ready(q('alpha'));
    socket().onopen?.();
    page.fleets.chooseFleet(AWAY);
    await shows(page, 'Far harbor');
    await vi.waitFor(() => expect(opens()).toContainEqual(open('fleet_open', STUDIO)));
    socket().receive({ type: 'sources', station: STUDIO, sources: [{ key: 'gh', fleet: 'zulu', name: 'Far issues' }] });
    socket().receive({ type: 'fleet_opened', station: STUDIO, fleet: 'zulu' });
    expect(Object.keys(page.link.remoteSources.value)).toEqual([STUDIO]);
    page.fleets.chooseFleet('alpha');
    await vi.waitFor(() => expect(page.link.remoteSources.value).toEqual({}));
  });
});

describe('with no paired station', () => {
  it('shows, writes and requests what it did before', async () => {
    const page = await ready('/app/ships?fleet=zulu', (server) => {
      server.stations = [];
    });
    await vi.waitFor(() => expect(page.stations.stationsSettled.value).toBe(true));
    socket().onopen?.();
    expect(page.fleets.activeFleet.value?.name).toBe('Westwind');
    page.fleets.chooseFleet('alpha');
    expect(location.search).toBe('?fleet=alpha');
    expect(localStorage.getItem('admiral.app.fleet')).toBe('alpha');
    expect(opens()).toEqual([]);
    expect(page.server.sent.filter((r) => /\/stations\/[0-9a-f]{32}/.test(r))).toEqual([]);
  });
});

describe("a fresh link to a fleet a paired station lists but cannot be used", () => {
  it("is that fleet with nothing to run when the station needs an update, never this station's of the same key", async () => {
    const page = await ready(q(AWAY), (server) => {
      server.stations = [studio({ missing: ['fleet-relay'] })];
    });
    await vi.waitFor(() => expect(page.fleets.activeFleet.value?.unavailable).toBe('Studio needs an update for this'));
    expect(page.fleets.activeFleet.value).toMatchObject({ name: 'Far harbor', station: STUDIO, can_launch: false, docks: [] });
    expect(urlRef()).toBe(AWAY);
  });

  it("is that fleet, marked gone, when the station is offline", async () => {
    const server = stubServer();
    server.stations = [studio({ online: false })];
    const page = await boot(q(AWAY), { offline: GONE });
    await vi.waitFor(() => expect(page.fleets.activeFleet.value?.name).toBe('Far harbor'));
    expect(page.fleets.fleetGone.value).toMatchObject({ station: STUDIO });
    expect(urlRef()).toBe(AWAY);
  });
});
