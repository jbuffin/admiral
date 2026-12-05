// This station with fleets of its own and others listed beside it, behind a stubbed server, for the remote fleet tests.
import { effect } from '@preact/signals';
import { vi } from 'vitest';
import type { Dock } from './api';
import { FakeSocket, SELF, STUDIO } from './testStations';

export { FakeSocket, SELF, STUDIO };
export const ATTIC = 'c4c4c4c4c4c4c4c4c4c4c4c4c4c4c4c4';
export const AWAY = `${STUDIO}:zulu`;

export const fleet = (key: string, name: string, extra: Record<string, unknown> = {}) => ({
  key,
  name,
  color: '#336699',
  ink: '#ffffff',
  search_roots: [],
  owners: [],
  wake_reviewers: [],
  clone_root: '',
  can_launch: true,
  docks: [] as unknown[],
  chat: { on: true, off_reason: '', harnesses: [], harness_options: [], models: [], efforts: [] },
  notify: true,
  crew_sharing: { enabled: false, share_repo: '', sources: [] },
  preset: 'work',
  limits: {},
  sentences: [],
  overridden: [],
  ...extra,
});

export const dock: Dock = { harness: 'claude', executable: 'claude', executable_found: true, warnings: [], models: [], models_source: 'built_in' };

export const listed = (id: string, name: string, fleets: Record<string, unknown>[], extra: Record<string, unknown> = {}) => ({ id, name, online: true, version: 'v1', ships: 0, fleets, missing: [] as string[], ...extra });

export const studio = (extra: Record<string, unknown> = {}) =>
  listed(
    STUDIO,
    'Studio',
    [
      { key: 'zulu', name: 'Far harbor', color: '#aa3366', ink: '#ffffff' },
      { key: 'yankee', name: 'Far reef', color: '#2a9d8f', ink: '#ffffff' },
    ],
    extra,
  );

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

const deferred = () => {
  let release!: () => void;
  const promise = new Promise<void>((r) => (release = r));
  return { promise, release };
};

/** What the stubbed server answers; a test changes it between requests. `sent` records each as "METHOD /path". */
export function stubServer() {
  const server = {
    sent: [] as string[],
    local: [fleet('alpha', 'Homeport'), fleet('zulu', 'Westwind')],
    stations: [studio()] as ReturnType<typeof listed>[],
    stationsFail: false,
    /** Each station's relayed config; one not here answers 502, as an offline station's does. */
    configs: {} as Record<string, unknown[]>,
    holds: {} as Record<string, Promise<void>>,
    /** Bodies for paths the stub does not answer itself. */
    answers: {} as Record<string, unknown>,
    /** Keeps the answer for a path from arriving until the returned function is called. */
    hold(path: string) {
      const d = deferred();
      server.holds[path] = d.promise;
      return d.release;
    },
    count: (request: string) => server.sent.filter((r) => r === request).length,
  };
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const path = new URL(String(input), 'http://admiral.test').pathname;
    server.sent.push(`${init.method ?? 'GET'} ${path}`);
    await server.holds[path];
    if (path in server.answers) return json(server.answers[path]);
    if (path === '/api/v1/version') return json({ station: { id: SELF, name: 'MacBook Pro' } });
    if (path === '/api/v1/stations') return server.stationsFail ? json({}, 500) : json({ self: { id: SELF, name: 'MacBook Pro' }, stations: server.stations });
    if (path === '/api/v1/ships') return json([]);
    if (path === '/api/v1/config') return json({ fleets: server.local, default_fleet: 'alpha', default_fleet_fallback: true });
    const relayed = /^\/api\/v1\/stations\/([0-9a-f]{32})\/config$/.exec(path);
    if (relayed) return server.configs[relayed[1]] ? json({ fleets: server.configs[relayed[1]], default_fleet: '', default_fleet_fallback: true }) : json({}, 502);
    if (path.endsWith('/session')) return json({ fleet: 'zulu', running: true, state: 'idle', questions: [], messages: [] });
    return json({}, 404);
  });
  vi.stubGlobal('WebSocket', FakeSocket);
  return server;
}

const stops: (() => void)[] = [];
export const stopAll = () => {
  for (const stop of stops.splice(0)) stop();
  FakeSocket.all = [];
  localStorage.clear();
  vi.unstubAllGlobals();
};

/** A page loaded fresh at `url`, started as main.tsx and the shell start it, with its own module state. */
export async function boot(url: string) {
  vi.resetModules();
  history.replaceState(null, '', url);
  const router = await import('./router');
  const fleets = await import('./fleets');
  const link = await import('./shipsLink');
  const stations = await import('./stations');
  const address = await import('./shipAddress');
  router.startRouter();
  stops.push(effect(router.settleRoute));
  fleets.watchFleets();
  stops.push(link.watchShips(), stations.watchStation(), stations.watchStations());
  return { router, fleets, link, stations, address };
}

export const socket = () => FakeSocket.ships()[FakeSocket.ships().length - 1];
export const opens = () => FakeSocket.ships().flatMap((s) => s.sent).filter((m) => m.type === 'fleet_open' || m.type === 'fleet_close');
export const urlRef = () => new URLSearchParams(location.search).get('fleet');
