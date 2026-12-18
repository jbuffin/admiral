import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Fleet, Source } from './api';
import { fleets } from './fleets';
import { OrdersPanel } from './OrdersScreen';
import { go } from './router';
import { thisStation } from './shipAddress';
import { ships, sources } from './shipsLink';
import { hasPairedStation, loadStations } from './stations';
import { SELF, ship, STUDIO, stubStations } from './testStations';

const zulu = { key: 'zulu', name: 'Zulu', docks: [{ harness: 'claude', models: [], models_source: 'listed' }], limits: {}, sentences: [] } as unknown as Fleet;
const gh = {
  key: 'gh',
  name: 'GitHub',
  plugin: 'github',
  fleet: 'zulu',
  icon_url: '',
  has_schema: false,
  state: 'running',
  error: null,
  warnings: [],
  capabilities: ['refresh'],
  views: [{ id: 'assigned', title: 'Assigned', orders: [{ id: 'acme/api#5', title: 'Fix the limits', url: 'https://github.com/acme/api/issues/5', repo: 'acme/api' }] }],
} as unknown as Source;

const station = { id: STUDIO, name: 'Studio', online: true, version: '1.0.0', ships: 0, fleets: [{ key: 'work', name: 'Work' }], missing: [], login: 'jb', node: 'studio', pairedAt: '2026-11-01T10:00:00Z', lastSeen: '2026-12-01T10:00:00Z' };
const stations = {
  self: { id: SELF, name: 'MacBook Pro', online: true, version: '1.0.0', ships: 0, fleets: [{ key: 'zulu', name: 'Zulu' }], missing: [] },
  stations: [station],
  links: [{ id: 'l1', fleets: [{ station: SELF, fleet: 'zulu' }, { station: STUDIO, fleet: 'work' }] }],
  recent: [],
};
const checkoutDirs = { entries: [{ path: '/home/jb/api', name: 'api', kind: 'checkout', ships_here: 0 }], selected: '/home/jb/api', clone: null };
const skills = { mark: '/', commodore: { found: false, name: 'commodore', state: 'missing' }, skills: [] };
const crew = { members: [], warnings: [], errors: [] };
const farStation = {
  fleets: [{ key: 'work', name: 'Work', color: '#123456', ink: '#ffffff', owners: [], can_launch: true, docks: [{ harness: 'claude', executable_found: true, models: [], models_source: 'listed', autopilot_ready: true }] }],
  resources: [],
};

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

beforeEach(() => {
  thisStation.value = SELF;
  fleets.value = [zulu];
  sources.value = [gh];
  go('/app/orders', '?fleet=zulu&tab=gh%2Fassigned', true);
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const path = new URL(url, 'http://admiral.test').pathname.replace('/api/v1', '');
      if (path === '/stations') return json(stations);
      if (path === `/stations/${STUDIO}/launch-orders/station`) return json(farStation);
      if (path.endsWith('/launch-orders/dirs')) return json(checkoutDirs);
      if (path.endsWith('/launch-orders/skills')) return json(skills);
      if (path.endsWith('/launch-orders/crew')) return json(crew);
      if (path === `/stations/${STUDIO}/ships` && init.method === 'POST') return json({ ship: { session: 'work-1' } }, 201);
      if (path === '/sources/gh/default-tab' && init.method === 'PUT') return json(JSON.parse(String(init.body)));
      return json({}, 404);
    }),
  );
});
afterEach(async () => {
  cleanup();
  thisStation.value = '';
  sources.value = [];
  fleets.value = [];
  ships.value = [];
  // The paired stations outlive a test, so unpair for the next one.
  stubStations({});
  await loadStations();
  vi.unstubAllGlobals();
});

test('an order launched on another station opens the ship on that station', async () => {
  render(<OrdersPanel phone={false} title={false} />);
  fireEvent.click(screen.getByRole('button', { name: 'Launch Fix the limits' }));
  const picker = await screen.findByRole('group', { name: 'Station' });
  fireEvent.click(within(picker).getByRole('radio', { name: /^Studio/ }));
  const launch = screen.getByRole('button', { name: 'Launch' }) as HTMLButtonElement;
  await waitFor(() => expect((screen.getByLabelText('Fleet on Studio') as HTMLSelectElement).value).toBe('work'));
  await waitFor(() => expect(launch.disabled).toBe(false));
  fireEvent.click(launch);

  await waitFor(() => expect(location.pathname).toBe(`/app/stations/${STUDIO}/ships/work-1`));
});

test('opens on the saved default tab when the URL names none, and offers Make default on another tab', async () => {
  sources.value = [{ ...gh, default_tab: 'assigned' } as Source];
  go('/app/orders', '?fleet=zulu', true);
  render(<OrdersPanel phone={false} title={false} />);
  expect(screen.getByRole('tab', { name: /^Assigned/ }).getAttribute('aria-selected')).toBe('true');
  expect(screen.queryByRole('button', { name: 'Make default' })).toBeNull();

  fireEvent.click(screen.getByRole('tab', { name: /^For you/ }));
  expect(new URLSearchParams(location.search).get('tab')).toBe('for-you');
  fireEvent.click(screen.getByRole('button', { name: 'Make default' }));

  await waitFor(() => expect(vi.mocked(fetch)).toHaveBeenCalledWith(expect.stringContaining('/sources/gh/default-tab'), expect.objectContaining({ method: 'PUT', body: JSON.stringify({ tab: 'for-you' }) })));
});

const ISSUE = 'https://github.com/acme/api/issues/5';
const rowPill = (...says: string[]) => screen.getByRole('button', { name: (name) => says.every((s) => name.includes(s)) && name.includes('Open ship') });
const launchArrow = () => screen.queryByRole('button', { name: 'Launch Fix the limits' });

async function paired(list: typeof ships.value) {
  await loadStations();
  expect(hasPairedStation()).toBe(true);
  ships.value = list;
  render(<OrdersPanel phone={false} title={false} />);
}

test("an order this station's ship works shows the ship with no station pill", async () => {
  await paired([ship(SELF, 's-1', 'Nearby', { url: ISSUE })]);
  expect(rowPill('Nearby').closest('li')!.querySelector('.station-pill')).toBeNull();
  expect(launchArrow()).toBeNull();
});

test.each([
  ["another station's own source", undefined],
  ["this station's order", SELF],
])('an order a ship on another station works, launched from %s, names that station and opens the ship there', async (_from, order_station) => {
  await paired([ship(STUDIO, 'r-1', 'Faraway', { url: ISSUE, order_station })]);
  const pill = rowPill('Faraway', 'Studio');
  expect(pill.closest('li')!.querySelector('.station-pill')!.textContent).toContain('Studio');
  expect(launchArrow()).toBeNull();

  fireEvent.click(pill);
  expect(location.pathname).toBe(`/app/stations/${STUDIO}/ships/r-1`);
});

test("another station's own moored ship offers no action on the order's row", async () => {
  const prs = [{ url: 'https://github.com/acme/api/pull/7', state: 'OPEN', review: '', checks: '', mergeable: '', conflicts: false, reviewing: true, responded: true }];
  await paired([ship(STUDIO, 'r-1', 'Faraway', { url: ISSUE, status: 'moored', stack_ready: true, prs })]);
  expect(rowPill('Faraway')).toBeTruthy();
  expect(screen.queryByRole('button', { name: /^(Wake|Re-review|Fix|Merge)/ })).toBeNull();
});

test.each([
  ['leaves the list', []],
  ['is anchored', [ship(STUDIO, 'r-1', 'Faraway', { url: ISSUE, status: 'anchored' })]],
])("an order offers Launch again once another station's ship %s", async (_how, after) => {
  await paired([ship(STUDIO, 'r-1', 'Faraway', { url: ISSUE })]);
  expect(rowPill('Faraway')).toBeTruthy();
  expect(launchArrow()).toBeNull();

  ships.value = after;
  await waitFor(() => expect(launchArrow()).toBeTruthy());
  expect(screen.queryByRole('button', { name: /Faraway/ })).toBeNull();
});
