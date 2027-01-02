// An offline station's ships stay on screen as last known, and nothing in the page reaches that station for them.
import { cleanup, render, screen, waitFor, within } from '@testing-library/preact';
import { act } from 'preact/test-utils';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Order, Ship, Source } from './api';
import { collapsed } from './collapsedRepoGroups';
import { fleets, loaded } from './fleets';
import { OrderPane } from './OrderPane';
import { OrdersPanel } from './OrdersScreen';
import type { OrderRow } from './ordersView';
import { go, loc } from './router';
import { Shell } from './Shell';
import { loadStation, shipPath, thisStation } from './shipAddress';
import { ShipStatusGroup } from './ShipStatusGroup';
import { offline, ships, shipsLoaded, sources, watchShips } from './shipsLink';
import { loadStations, offlineDetail } from './stations';
import { FakeSocket, SELF, ship, STUDIO, stubStations } from './testStations';

const NOW = new Date('2026-12-05T12:00:00Z');
const SEEN = '2026-12-05T11:46:00Z';
const STOPPED = '2026-12-05T11:30:00Z';
const MISMATCH = 'on a different API version · update **Attic** [here](https://evil.example)';
const away = { [STUDIO]: { seen: SEEN } };
const pr = { url: 'https://github.com/acme/api/pull/7', state: 'OPEN', review: '', checks: '', mergeable: '', conflicts: false, ready: false };
const stop: Partial<Ship> = { status: 'needs_you', reason: 'permission:Bash', stop_since: STOPPED, title: 'Fix the parser', prs: [pr] };

let stopShips: (() => void) | undefined;

beforeEach(() => {
  // Only the clock is faked, so waiting on the page keeps real timers.
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(NOW);
  localStorage.clear();
  collapsed.value = new Set();
  FakeSocket.all = [];
  fleets.value = [{ key: 'zulu', name: 'Westwind', color: '#336699', ink: '#fff', docks: [{ harness: 'claude' }], limits: {}, sentences: [] } as never];
  loaded.value = true;
});
afterEach(async () => {
  // A bare unmount defers effect cleanups into the next test.
  await act(async () => cleanup());
  stopShips?.();
  stopShips = undefined;
  offline.value = {};
  thisStation.value = '';
  ships.value = [];
  sources.value = [];
  shipsLoaded.value = false;
  fleets.value = [];
  loaded.value = false;
  loc.value = { path: '/app/inbox', search: '' };
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

// Loads the stations, then opens the ships socket the test drives.
async function connect() {
  const server = stubStations({ [STUDIO]: { name: 'Studio', online: false, lastSeen: SEEN } });
  await loadStation();
  await loadStations();
  vi.stubGlobal('WebSocket', FakeSocket);
  stopShips = watchShips();
  const socket = FakeSocket.ships()[0];
  socket.onopen?.();
  const receive = (list: Ship[], gone?: Record<string, { seen?: string; reason?: string }>) => act(() => socket.receive({ type: 'ships', ships: list, offline: gone }));
  return { server, socket, receive };
}

const main = () => screen.getByRole('main');
const header = (name: string) => screen.getByRole('heading', { name: new RegExp(`^${name}`) }).parentElement!;
const pillIn = (el: Element) => el.querySelector('.station-pill')!;
const row = (name: string) => screen.getByRole('link', { name }).closest('li')!;
const naming = (sent: string[], session: string) => sent.filter((r) => new RegExp(`/api(/v1)?(/stations/[0-9a-f]{32})?/ships/${session}(/|$)`).test(r));
const actions = /^(Wake|Dismiss|Don't follow reviews)$/;
const rows = (list: Ship[], status: 'underway' | 'moored') => <ShipStatusGroup group={{ status, ships: list }} bar="#336699" now={NOW.getTime()} byRepo={false} />;

async function board(list: Ship[], gone: Record<string, { seen?: string; reason?: string }> = away) {
  const link = await connect();
  await link.receive([...list, ship(SELF, 's-2', 'Nearby')], gone);
  go(`/app/stations/${STUDIO}/ships/r-1`, '?fleet=zulu');
  const view = render(<Shell />);
  return { ...link, view };
}
const banner = (said: string) => waitFor(() => expect(main().textContent).toContain(`Studio is offline · ${said}`));

test('an offline station’s moored row is dimmed with an offline pill, no moored actions and no seen time, and still opens', async () => {
  const { receive } = await connect();
  const moored = { status: 'moored', stack_ready: true } as const;
  const list = [ship(STUDIO, 'r-1', 'Faraway', moored), ship(SELF, 's-2', 'Nearby', moored)];
  await receive(list, away);
  render(rows(ships.value, 'moored'));

  expect(row('Faraway').classList.contains('offline')).toBe(true);
  expect(pillIn(row('Faraway')).textContent).toContain('offline');
  expect(pillIn(row('Faraway')).getAttribute('title')).toBe('Studio · offline, seen 14 min ago');
  expect(within(row('Faraway')).queryAllByRole('button', { name: actions })).toEqual([]);
  expect(row('Faraway').textContent).not.toContain('14 min ago');
  expect(screen.getByRole('link', { name: 'Faraway' }).getAttribute('href')).toBe(`/app/stations/${STUDIO}/ships/r-1?fleet=zulu`);

  expect(row('Nearby').classList.contains('offline')).toBe(false);
  expect(row('Nearby').textContent).not.toContain('offline');
  expect(within(row('Nearby')).getAllByRole('button', { name: actions })).toHaveLength(3);
});

test('an offline station’s underway row is dimmed, and is a normal row again once the station returns', async () => {
  const { receive } = await connect();
  const list = [ship(STUDIO, 'r-1', 'Faraway')];
  await receive(list, away);
  render(rows(list, 'underway'));
  expect(row('Faraway').classList.contains('offline')).toBe(true);
  expect(pillIn(row('Faraway')).textContent).toContain('offline');

  await receive(list);
  await waitFor(() => expect(row('Faraway').classList.contains('offline')).toBe(false));
  expect(pillIn(row('Faraway')).textContent).not.toContain('offline');
});

test('the pill of a station on another API version gives the reason in place of a seen time', async () => {
  const { receive } = await connect();
  const list = [ship(STUDIO, 'r-1', 'Faraway')];
  await receive(list, { [STUDIO]: { seen: SEEN, reason: MISMATCH } });
  render(rows(list, 'underway'));
  const title = pillIn(row('Faraway')).getAttribute('title');
  expect(title).toContain(MISMATCH);
  expect(title).not.toContain('ago');
});

test('boarding an offline ship shows when its station was seen and what was last known', async () => {
  await board([ship(STUDIO, 'r-1', 'Faraway', stop)]);
  await banner('seen 14 min ago');
  expect(pillIn(header('Faraway')).textContent).toContain('offline');
  expect(main().textContent).toContain('Needs you');
  expect(main().textContent).toContain('Fix the parser');
  expect(main().querySelector(`a[href="${pr.url}"]`)).not.toBeNull();
  expect(main().textContent).toMatch(/wants to run Bash/i);
  expect(main().textContent).toContain('30m ago');
});

test('an offline ship that was not waiting shows no Needs you, and lists the open PR it reported', async () => {
  await board([ship(STUDIO, 'r-1', 'Faraway', { reason: 'permission:Bash', stop_since: STOPPED, open_prs: [pr.url] })]);
  await banner('seen 14 min ago');
  expect(main().textContent).toContain('Underway');
  expect(main().querySelector(`a[href="${pr.url}"]`)).not.toBeNull();
  expect(main().textContent).not.toMatch(/wants to run Bash|Needs you|30m ago/i);
});

test('an offline ship view opens no conversation, terminal or composer and sends nothing to the station', async () => {
  const { server, socket } = await board([ship(STUDIO, 'r-1', 'Faraway', stop)]);
  await banner('seen 14 min ago');
  expect(within(main()).queryAllByRole('tab', { name: /Conversation|Terminal|PR|Agents/ })).toEqual([]);
  expect(within(main()).queryByRole('textbox')).toBeNull();
  // The online ship's request shows that one for the offline ship would have by now.
  await act(() => go(shipPath(ships.value.find((s) => s.session === 's-2')!), '?fleet=zulu'));
  await waitFor(() => expect(naming(server.sent, 's-2')).not.toEqual([]));
  expect(naming(server.sent, 'r-1')).toEqual([]);
  expect(socket.sent.filter((m) => m.ship === 'r-1')).toEqual([]);
});

test('an offline moored ship is not told to be woken on its station', async () => {
  await board([ship(STUDIO, 'r-1', 'Faraway', { status: 'moored', prs: [pr] })]);
  await banner('seen 14 min ago');
  expect(main().textContent).toContain('Moored');
  expect(main().textContent).not.toContain('Wake');
});

test('boarding a ship of a station on another API version shows the reason as written', async () => {
  await board([ship(STUDIO, 'r-1', 'Faraway')], { [STUDIO]: { seen: SEEN, reason: MISMATCH } });
  await banner(MISMATCH);
  expect(main().textContent).not.toContain('14 min ago');
  expect(main().querySelector('a[href="https://evil.example"]')).toBeNull();
});

test.each([
  ['2026-12-05T12:00:00Z', 'seen just now'],
  ['2026-12-05T11:59:01Z', 'seen just now'],
  ['2026-12-05T11:59:00Z', 'seen 1 min ago'],
  ['2026-12-05T11:00:01Z', 'seen 59 min ago'],
  ['2026-12-05T11:00:00Z', 'seen 1 h ago'],
  ['2026-12-04T12:00:01Z', 'seen 23 h ago'],
  ['2026-12-04T12:00:00Z', 'seen 1 d ago'],
  ['2026-12-03T11:00:00Z', 'seen 2 d ago'],
  ['2026-12-05T12:05:00Z', 'seen just now'],
  ['not a time', 'never seen'],
  ['0001-01-01T00:00:00Z', 'never seen'],
])('a station last seen at %s reads "%s"', (seen, said) => {
  expect(offlineDetail({ seen })).toBe(said);
});

test('boarding a ship of a station never seen says so', async () => {
  await board([ship(STUDIO, 'r-1', 'Faraway')], { [STUDIO]: {} });
  await banner('never seen');
});

test('the normal ship view comes back when the station returns while its offline view is open', async () => {
  const list = [ship(STUDIO, 'r-1', 'Faraway')];
  const { receive } = await board(list);
  await banner('seen 14 min ago');
  await receive(list);
  const tabs = await screen.findByRole('tablist', { name: 'Faraway views' });
  expect(within(tabs).getByRole('tab', { name: 'Terminal' })).toBeTruthy();
  expect(within(main()).getByRole('textbox', { name: 'Message' })).toBeTruthy();
  expect(main().textContent).not.toContain('is offline');
});

test('an order worked by an offline station’s moored ship offers no Fix or Merge until the station returns', async () => {
  const { receive } = await connect();
  const order = { id: 'acme/api#5', title: 'Fix the limits', url: 'https://github.com/acme/api/issues/5', repo: 'acme/api' } as Order;
  sources.value = [{ key: 'gh', name: 'GitHub', plugin: 'github', fleet: 'zulu', state: 'running', warnings: [], capabilities: [], views: [{ id: 'assigned', title: 'Assigned', orders: [order] }] } as unknown as Source];
  const list = [ship(STUDIO, 'r-1', 'Faraway', { status: 'moored', stack_ready: true, merge_method: 'squash', order_station: SELF, url: order.url, prs: [pr], fix: { pr: pr.url } as Ship['fix'] })];
  await receive(list, away);
  go('/app/orders', '?fleet=zulu&tab=gh%2Fassigned');
  const row = { key: 'gh:acme/api#5', source: 'gh', order, reason: '', state: '', needsYou: false, inView: true, launchable: false } as OrderRow;
  render(
    <>
      <OrdersPanel phone={false} title={false} />
      <OrderPane row={row} sources={[]} now={NOW.getTime()} heading={false} onLaunch={() => undefined} />
    </>,
  );
  const offered = () => [document.querySelector('.orow-again'), screen.queryByRole('button', { name: /merge/i })].map(Boolean);
  expect(screen.getByRole('button', { name: /^Faraway, .*Open ship$/ })).toBeTruthy();
  expect(offered()).toEqual([false, false]);

  await receive(list);
  await waitFor(() => expect(offered()).toEqual([true, true]));
});

test('an order worked by an offline station’s own ship shows it dimmed as offline and offers no Launch', async () => {
  const { receive } = await connect();
  const order = { id: 'acme/api#5', title: 'Fix the limits', url: 'https://github.com/acme/api/issues/5', repo: 'acme/api' } as Order;
  sources.value = [{ key: 'gh', name: 'GitHub', plugin: 'github', fleet: 'zulu', state: 'running', warnings: [], capabilities: [], views: [{ id: 'assigned', title: 'Assigned', orders: [order] }] } as unknown as Source];
  const list = [ship(STUDIO, 'r-1', 'Faraway', { url: order.url })];
  await receive(list, away);
  go('/app/orders', '?fleet=zulu&tab=gh%2Fassigned');
  render(<OrdersPanel phone={false} title={false} />);
  const orderRow = () => screen.getByRole('button', { name: /Faraway.*Open ship$/ }).closest('li')!;
  expect(pillIn(orderRow()).textContent).toContain('offline');
  expect(orderRow().classList.contains('offline')).toBe(true);
  expect(screen.queryByRole('button', { name: 'Launch Fix the limits' })).toBeNull();

  await receive(list);
  await waitFor(() => expect(orderRow().classList.contains('offline')).toBe(false));
  expect(pillIn(orderRow()).textContent).not.toContain('offline');
});
