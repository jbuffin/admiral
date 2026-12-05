// What another station's fleet offers on Routines and Orders: it acts there, or says why it can't.
import { cleanup, fireEvent, render, screen, within } from '@testing-library/preact';
import { afterEach, expect, onTestFinished, test, vi } from 'vitest';
import { AWAY, boot, dock, fleet, opens, socket, STUDIO, stopAll, studio, stubServer } from './testRemoteFleets';

afterEach(() => {
  cleanup();
  stopAll();
});

const RELAY = `/api/v1/stations/${STUDIO}`;
const ONLY = 'Only on Studio itself';
const HOLD = { global: { on: false }, fleet: { on: false }, worker_ships: 2, all_worker_ships: 5 };
const STOP = /^Stop all worker-launched( \(\d+\))?$/;

type Server = ReturnType<typeof stubServer>;

async function show(url: string, setup: (server: Server) => void = () => {}) {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const server = stubServer();
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
  setup(server);
  const page = await boot(url);
  const { watchHoldFire } = await import('./holdFireLink');
  onTestFinished(watchHoldFire());
  const { Shell } = await import('./Shell');
  render(<Shell />);
  await vi.waitFor(() => expect(socket()).toBeTruthy());
  socket().onopen?.();
  return { server, ...page };
}

const isOff = (el: HTMLElement) => el.getAttribute('aria-disabled') === 'true' || el.hasAttribute('disabled');
const posts = (server: Server) => server.sent.filter((r) => r.startsWith('POST ') && !r.endsWith('/inbox/viewed'));
const toggles = () => document.querySelector('.holdfire-toggles') as HTMLElement;

test.each([
  ['online', true],
  ['offline', false],
])("shows the fleet's Stop worker-launched off on another station's fleet that is %s", async (_, online) => {
  const page = await show(`/app/routines?fleet=${AWAY}`, (server) => {
    server.stations = [studio({ online })];
    if (online) server.answers[`${RELAY}/fleets/zulu/hold-fire`] = HOLD;
    else delete server.configs[STUDIO];
  });
  await vi.waitFor(() => expect(within(toggles()).getByRole('button', { name: STOP })).toBeTruthy());
  const stop = () => within(toggles()).getByRole('button', { name: STOP });
  await vi.waitFor(() => expect(isOff(stop())).toBe(true));
  const before = within(toggles()).queryAllByText(ONLY).length;
  fireEvent.click(stop());
  await vi.waitFor(() => expect(within(toggles()).getAllByText(ONLY).length).toBeGreaterThan(before));
  expect(screen.queryByRole('group', { name: 'Stop all worker-launched' })).toBeNull();
  expect(posts(page.server)).toEqual([]);
});

test("offers no all-fleets Stop worker-launched on another station's fleet", async () => {
  await show(`/app/routines?fleet=${AWAY}`, (server) => {
    server.answers[`${RELAY}/fleets/zulu/hold-fire`] = HOLD;
  });
  await vi.waitFor(() => expect((screen.getByRole('switch', { name: 'Hold fire' }) as HTMLButtonElement).disabled).toBe(false));
  expect(screen.queryByRole('button', { name: /^Stop all worker-launched, all fleets/ })).toBeNull();
});

test("does not show a local fleet's stop result on another station's fleet of the same key", async () => {
  const page = await show('/app/routines?fleet=zulu', (server) => {
    server.answers['/api/v1/fleets/zulu/hold-fire'] = HOLD;
    server.answers['/api/v1/fleets/zulu/worker-ships/stop'] = { stopped: ['a', 'b'], failed: [] };
    server.answers[`${RELAY}/fleets/zulu/hold-fire`] = HOLD;
  });
  fireEvent.click(await screen.findByRole('button', { name: 'Stop all worker-launched (2)' }));
  fireEvent.click(screen.getByRole('button', { name: 'Confirm stop' }));
  await vi.waitFor(() => expect(screen.getByText('Stopped 2 ships')).toBeTruthy());

  page.fleets.chooseFleet(AWAY);
  await vi.waitFor(() => expect(screen.getByText(ONLY)).toBeTruthy());
  expect(screen.queryByText('Stopped 2 ships')).toBeNull();
});

test("New routine on another station's fleet offers its docks or says why not, and stops loading", async () => {
  const page = await show(`/app/routines/new?fleet=${AWAY}`, (server) => {
    server.answers[`${RELAY}/fleets/zulu/routines`] = { routines: [], zone: 'UTC' };
    server.answers[`${RELAY}/fleet-launch/dirs`] = { entries: [] };
  });
  const form = await screen.findByRole('form', { name: 'Routine' });
  await vi.waitFor(() => expect(page.server.count(`GET ${RELAY}/fleets/zulu/routines`)).toBeGreaterThan(0));
  await vi.waitFor(() => expect(within(form).queryByText('Loading docks…')).toBeNull());
  expect(within(form).queryAllByRole('radio', { name: /Claude/ }).length + within(form).queryAllByText(ONLY).length).toBeGreaterThan(0);
});

const pr = { state: 'OPEN', review: 'REVIEW_REQUIRED', checks: 'SUCCESS', mergeable: 'MERGEABLE', conflicts: false };
const BOTTOM = 'https://github.com/acme/api/pull/41';
const layer = (n: number, position: number) => ({
  id: `acme/api#${n}`,
  title: `Layer ${n}`,
  url: `https://github.com/acme/api/pull/${n}`,
  repo: 'acme/api',
  author: 'zulu',
  pr,
  chain: { id: BOTTOM, position, size: 2, head: `b${n}`, base: position === 1 ? 'main' : 'b41', mine: true },
});
const chained = { key: 'orders', name: 'Far board', plugin: 'github', fleet: 'zulu', icon_url: '', has_schema: false, state: 'running', error: null, warnings: [], capabilities: [], views: [{ id: 'mine', title: 'Far view', orders: [layer(41, 1), layer(42, 2)] }] };

test("shows Stack on GitHub off on another station's chained PRs, and sends nothing", async () => {
  const page = await show(`/app/orders?fleet=${AWAY}`);
  socket().receive({ type: 'sources', sources: [] });
  await vi.waitFor(() => expect(opens()).toContainEqual({ type: 'fleet_open', station: STUDIO, fleet: 'zulu' }));
  socket().receive({ type: 'sources', station: STUDIO, sources: [chained] });
  socket().receive({ type: 'fleet_opened', station: STUDIO, fleet: 'zulu' });
  fireEvent.click(await screen.findByRole('tab', { name: /Far view/ }));

  const stack = await screen.findByRole('button', { name: 'Stack on GitHub' });
  expect(isOff(stack)).toBe(true);
  fireEvent.click(stack);
  await vi.waitFor(() => expect(screen.getByText(ONLY)).toBeTruthy());
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(posts(page.server)).toEqual([]);
});

test("opens the ship's page on that station after launching an order of its fleet", async () => {
  const dir = '/Users/me/widget';
  const page = await show(`/app/orders?fleet=${AWAY}`, (server) => {
    server.answers[`${RELAY}/fleet-launch/dirs`] = { entries: [{ path: dir, name: 'widget', kind: 'checkout', ships_here: 0 }], selected: dir, clone: null };
    server.answers[`${RELAY}/launch-orders/skills`] = { mark: '/', commodore: { found: false, name: 'commodore', state: 'missing' }, skills: [] };
    server.answers[`${RELAY}/launch-orders/crew`] = { members: [], warnings: [], errors: [] };
    server.answers[`${RELAY}/fleet-launch`] = { ship: { session: 'far-1' } };
  });
  socket().receive({ type: 'sources', sources: [] });
  await vi.waitFor(() => expect(opens()).toContainEqual({ type: 'fleet_open', station: STUDIO, fleet: 'zulu' }));
  socket().receive({ type: 'sources', station: STUDIO, sources: [{ ...chained, views: [{ id: 'mine', title: 'Far view', orders: [{ ...layer(41, 1), chain: undefined }] }] }] });
  socket().receive({ type: 'fleet_opened', station: STUDIO, fleet: 'zulu' });
  fireEvent.click(await screen.findByRole('tab', { name: /Far view/ }));
  fireEvent.click(await screen.findByRole('button', { name: 'Launch Layer 41' }));

  const dialog = await screen.findByRole('dialog');
  const go = within(dialog).getByRole('button', { name: 'Launch' }) as HTMLButtonElement;
  await vi.waitFor(() => expect(go.disabled).toBe(false));
  fireEvent.click(go);
  await vi.waitFor(() => expect(page.server.count(`POST ${RELAY}/fleet-launch`)).toBe(1));
  await vi.waitFor(() => expect(page.router.loc.value.path).toBe(page.address.shipPath({ station: STUDIO, session: 'far-1' })));
});
