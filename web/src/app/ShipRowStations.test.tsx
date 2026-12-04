// Ship rows name each ship's station, and a remote ship's row has its own address and actions.
import { fireEvent, render, screen, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Ship } from './api';
import { collapsed } from './collapsedRepoGroups';
import { fleets } from './fleets';
import { OrdersPanel } from './OrdersScreen';
import { go, loc } from './router';
import { loadStation, thisStation } from './shipAddress';
import { ShipStatusGroup } from './ShipStatusGroup';
import { ships, sources } from './shipsLink';
import { loadStations } from './stations';
import { SELF, ship, STUDIO, stubStations, UNKNOWN } from './testStations';

beforeEach(() => {
  localStorage.clear();
  collapsed.value = new Set();
});
afterEach(() => {
  thisStation.value = '';
  ships.value = [];
  sources.value = [];
  fleets.value = [];
  loc.value = { path: '/app/inbox', search: '' };
  vi.unstubAllGlobals();
});

const load = async () => {
  await loadStation();
  await loadStations();
};
const rows = (list: Ship[], status: 'underway' | 'moored' = 'underway') => <ShipStatusGroup group={{ status, ships: list }} bar="#336699" now={Date.parse('2026-11-01T11:00:00Z')} byRepo={false} />;
const link = (name: string) => screen.getByRole('link', { name });
const row = (name: string) => link(name).closest('li')!;

test('each row names its own station, this one included, and two ships of one session keep their own addresses', async () => {
  stubStations();
  await load();
  render(rows([ship(STUDIO, 's-1', 'Faraway'), ship(SELF, 's-1', 'Nearby')]));
  expect(row('Faraway').textContent).toContain('Studio');
  expect(row('Faraway').textContent).not.toContain('MacBook Pro');
  expect(row('Nearby').textContent).toContain('MacBook Pro');
  expect(row('Nearby').textContent).not.toContain('Studio');
  expect(link('Faraway').getAttribute('href')).toBe(`/app/stations/${STUDIO}/ships/s-1`);
  expect(link('Nearby').getAttribute('href')).toBe('/app/ships/s-1');
});

test('a renamed station shows its new name and its ship keeps the same address', async () => {
  const server = stubStations();
  await load();
  ships.value = [ship(STUDIO, 's-1', 'Faraway')];
  const view = render(rows(ships.value));
  expect(row('Faraway').textContent).toContain('Studio');
  const before = link('Faraway').getAttribute('href');
  server.paired = { [STUDIO]: 'Attic' };
  await loadStations();
  view.rerender(rows(ships.value));
  await vi.waitFor(() => expect(row('Faraway').textContent).toContain('Attic'));
  expect(row('Faraway').textContent).not.toContain('Studio');
  expect(link('Faraway').getAttribute('href')).toBe(before);
  expect(before).toBe(`/app/stations/${STUDIO}/ships/s-1`);
});

test('a station name that looks like markup is shown as text', async () => {
  stubStations({ [STUDIO]: '<b>Studio</b>' });
  await load();
  render(rows([ship(STUDIO, 's-1', 'Faraway')]));
  expect(row('Faraway').textContent).toContain('<b>Studio</b>');
  expect(row('Faraway').querySelector('b')).toBeNull();
});

test('a station no list knows shows the first six characters of its ID', async () => {
  stubStations();
  await load();
  render(rows([ship(UNKNOWN, 's-1', 'Stray')]));
  expect(screen.getByText('c3d4e5')).toBeTruthy();
});

test('with no paired station no ship shows a station', async () => {
  stubStations({});
  await load();
  render(rows([ship(SELF, 's-1', 'Nearby')]));
  expect(screen.queryByText('MacBook Pro')).toBeNull();
  expect(screen.queryByText(SELF.slice(0, 6))).toBeNull();
});

test('a remote moored row offers the moored actions, and its Wake goes to its station', async () => {
  const path = `/api/v1/stations/${STUDIO}/ships/s-1/wake`;
  const server = stubStations(undefined, { [path]: {} });
  await load();
  const moored = { status: 'moored', stack_ready: true } as const;
  render(rows([ship(STUDIO, 's-1', 'Faraway', moored), ship(SELF, 's-2', 'Nearby', moored)], 'moored'));
  expect(row('Faraway').textContent).toContain('Ready to merge');
  fireEvent.click(within(row('Faraway')).getByRole('button', { name: 'Wake' }));
  await vi.waitFor(() => expect(server.sent).toContain(`POST ${path}`));
  expect(server.sent).not.toContain('POST /api/v1/ships/s-1/wake');
});

test('a moored ship’s PR link that is no web address is shown as text', async () => {
  stubStations();
  await load();
  const pr = (url: string) => ({ url, state: 'OPEN', review: '', checks: '', mergeable: '', conflicts: false, ready: false });
  const prs = [pr('javascript:alert(1)'), pr('https://github.com/acme/api/pull/7')];
  render(rows([ship(STUDIO, 's-1', 'Faraway', { status: 'moored', prs })], 'moored'));
  const hrefs = [...row('Faraway').querySelectorAll('a')].map((a) => a.getAttribute('href'));
  expect(hrefs.filter((h) => /^javascript:/i.test(h ?? ''))).toEqual([]);
  expect(hrefs).toContain('https://github.com/acme/api/pull/7');
  expect(screen.getByText('javascript:alert(1)')).toBeTruthy();
});

test('launch orders name no station, though the ship row beside them does', async () => {
  stubStations();
  await load();
  const url = 'https://github.com/acme/api/issues/1';
  fleets.value = [{ key: 'zulu', name: 'Zulu', docks: [{ harness: 'claude' }], limits: {}, sentences: [] } as never];
  go('/app/orders', '?fleet=zulu&tab=gh%2Fmine');
  sources.value = [{ key: 'gh', name: 'GitHub', plugin: 'github', fleet: 'zulu', icon_url: '', has_schema: false, state: 'running', error: null, warnings: [], capabilities: [], views: [{ id: 'mine', title: 'Mine', orders: [{ id: 'acme/api#1', title: 'Fix the parser', url, repo: 'acme/api', author: 'zulu' }] }] } as never];
  ships.value = [ship(SELF, 's-1', 'Nearby', { url })];
  const orders = render(<OrdersPanel phone={false} title={false} />);
  expect(screen.getByRole('button', { name: /Nearby.*Open ship/ })).toBeTruthy();
  render(rows(ships.value));
  expect(row('Nearby').textContent).toContain('MacBook Pro');
  expect(orders.container.textContent).not.toContain('MacBook Pro');
});
