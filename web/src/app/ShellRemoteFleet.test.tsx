// Each surface of another station's fleet draws before, and without, that station's config.
import { fireEvent, render, screen, within } from '@testing-library/preact';
import { act } from 'preact/test-utils';
import { afterEach, expect, test, vi } from 'vitest';
import { AWAY, boot, dock, fleet, GONE, opens, socket, studio, STUDIO, stopAll, stubServer, urlRef } from './testRemoteFleets';
import { ship } from './testStations';

afterEach(stopAll);

const CONFIG = `/api/v1/stations/${STUDIO}/config`;
const switcher = () => document.querySelector('.switcher > button[aria-haspopup]') as HTMLElement;
const launch = () => screen.queryByRole('button', { name: 'Launch' });

async function show(path: string, setup: (server: ReturnType<typeof stubServer>) => void = () => {}) {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const server = stubServer();
  setup(server);
  const page = await boot(`${path}?fleet=${AWAY}`);
  const { Shell } = await import('./Shell');
  render(<Shell />);
  return { server, ...page };
}
const opened = async (server: ReturnType<typeof stubServer>) => {
  await vi.waitFor(() => expect(switcher().textContent).toContain('Far harbor'));
  await vi.waitFor(() => expect(server.count(`GET ${CONFIG}`)).toBeGreaterThan(0));
};

test.each([
  ['/app/ships', () => screen.getByRole('heading', { name: 'Ships' })],
  ['/app/chat', () => screen.getByRole('heading', { name: /AdmiralBot · Far harbor fleet/ })],
])('draws %s with no Launch when the config cannot be read', async (path, drawn) => {
  const page = await show(path);
  await opened(page.server);
  await vi.waitFor(() => expect(drawn()).toBeTruthy());
  expect(launch()).toBeNull();
});

test.each([
  ['/app/routines', () => screen.getByRole('heading', { name: 'Routines' })],
  ['/app/routines/standing-orders', () => screen.getByText(/Standing orders apply only to work/)],
  ['/app/crew', () => screen.getByRole('heading', { name: 'Crew' })],
])('draws %s before the config answers', async (path, drawn) => {
  const page = await show(path, (server) => void server.hold(CONFIG));
  await opened(page.server);
  await vi.waitFor(() => expect(drawn()).toBeTruthy());
  expect(page.router.loc.value.path).toBe(path);
});

test("offers Launch once the config answers with the fleet's docks", async () => {
  let answer = () => {};
  const page = await show('/app/ships', (server) => {
    server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
    answer = server.hold(CONFIG);
  });
  await opened(page.server);
  expect(launch()).toBeNull();
  answer();
  await vi.waitFor(() => expect(launch()).toBeTruthy());
});

const issue = { id: 'acme/api#1', title: 'Westwind order', url: 'https://github.com/acme/api/issues/1', repo: 'acme/api', author: 'zulu', hot: true };
const base = { fleet: 'zulu', icon_url: '', has_schema: false, state: 'running', error: null, warnings: [] };
const localSources = [
  { ...base, key: 'gh', name: 'GitHub', plugin: 'github', capabilities: [], views: [{ id: 'assigned-to-me', title: 'Assigned', orders: [issue] }] },
  { ...base, key: 'logbook', name: 'Logbook', plugin: 'logbook', capabilities: ['page'], page: { waiting: 0 }, views: [] },
];

const farSources = [
  { ...localSources[0], views: [{ id: 'assigned-to-me', title: 'Assigned', orders: [{ ...issue, title: 'Far order' }] }] },
  { ...localSources[1], name: 'Far logbook', icon_url: '/api/plugins/logbook/icon' },
];

test.each([
  ['desktop', false],
  ['phone', true],
])("shows another station's modules, never this station's, on its fleet of the same key (%s)", async (_, phone) => {
  vi.stubGlobal('matchMedia', () => ({ matches: phone, addEventListener() {}, removeEventListener() {} }));
  stubServer();
  const page = await boot('/app/orders?fleet=zulu');
  const { Shell } = await import('./Shell');
  render(<Shell />);
  await vi.waitFor(() => expect(switcher()).toBeTruthy());
  socket().receive({ type: 'sources', sources: localSources });
  const order = () => screen.queryByText('Westwind order');
  const module = () => screen.queryByText('Logbook');
  const badge = () => document.querySelector('.nav-count.needs');
  const openMore = () => {
    if (phone) fireEvent.click(screen.getByRole('button', { name: 'More' }));
  };
  await vi.waitFor(() => expect(order()).toBeTruthy());
  expect(badge()).toBeTruthy();
  openMore();
  await vi.waitFor(() => expect(module()).toBeTruthy());
  page.fleets.chooseFleet(AWAY);
  await vi.waitFor(() => expect(page.fleets.activeFleet.value?.name).toBe('Far harbor'));
  await vi.waitFor(() => expect(order()).toBeNull());
  expect(module()).toBeNull();
  expect(badge()).toBeNull();

  await vi.waitFor(() => expect(opens()).toContainEqual({ type: 'fleet_open', station: STUDIO, fleet: 'zulu' }));
  socket().receive({ type: 'sources', station: STUDIO, sources: farSources });
  socket().receive({ type: 'fleet_opened', station: STUDIO, fleet: 'zulu' });
  await vi.waitFor(() => expect(screen.queryByText('Far logbook')).toBeTruthy());
  expect(badge()).toBeTruthy();
  const icon = [...document.querySelectorAll('img')].map((i) => i.getAttribute('src'));
  expect(icon).toContain(`/api/v1/stations/${STUDIO}/plugins/logbook/icon`);
  expect(order()).toBeNull();
  expect(module()).toBeNull();
});

test('keeps the open fleet, with Send and Launch off, when its station needs an update', async () => {
  const reason = 'Studio needs an update for this';
  const page = await show('/app/chat', (server) => {
    server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
  });
  await opened(page.server);
  const send = () => screen.queryByRole('button', { name: 'Send' });
  await vi.waitFor(() => expect(send()).toBeTruthy());
  await vi.waitFor(() => expect(page.fleets.activeFleet.value?.docks).toHaveLength(1));

  page.server.stations = [studio({ missing: ['fleet-relay'] })];
  socket().onopen?.();
  await vi.waitFor(() => expect(screen.getByText(reason)).toBeTruthy());
  expect(send()).toBeNull();
  const settings = screen.getByRole('button', { name: 'AdmiralBot settings' });
  expect(settings.getAttribute('aria-disabled')).toBe('true');
  fireEvent.click(settings);
  await vi.waitFor(() => expect(screen.getByRole('tooltip').textContent).toBe('Only on Studio itself'));
  expect(page.router.loc.value.path).toBe('/app/chat');
  expect(switcher().textContent).toContain('Far harbor');
  expect(urlRef()).toBe(AWAY);

  page.server.stations = [studio({ name: 'Atelier', missing: ['fleet-relay'] })];
  socket().onopen?.();
  await vi.waitFor(() => expect(screen.getByText('Atelier needs an update for this')).toBeTruthy());
  expect(screen.queryByText(reason)).toBeNull();
  page.server.stations = [studio({ missing: ['fleet-relay'] })];
  socket().onopen?.();
  await vi.waitFor(() => expect(screen.getByText(reason)).toBeTruthy());

  page.router.go('/app/ships', page.fleets.fleetSearch.value);
  await vi.waitFor(() => expect(screen.getByRole('heading', { name: 'Ships' })).toBeTruthy());
  expect((launch() as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByText(reason)).toBeTruthy();
  expect(urlRef()).toBe(AWAY);
  expect(page.server.sent.filter((r) => /\/api\/v1\/(chat|fleets)\/zulu/.test(r))).toEqual([]);

  page.fleets.chooseFleet('alpha');
  await vi.waitFor(() => expect(switcher().textContent).toContain('Homeport'));
  expect(screen.queryByText(reason)).toBeNull();
});

test.each([
  ['a link', `/app/chat?fleet=${AWAY}`],
  ['the remembered fleet', '/app/chat'],
])('opens %s naming a fleet of a station that needs an update, not this station\'s of the same key', async (_, path) => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const server = stubServer();
  server.stations = [studio({ missing: ['fleet-relay'] })];
  localStorage.setItem('admiral.app.fleet', AWAY);
  const page = await boot(path);
  const { Shell } = await import('./Shell');
  render(<Shell />);

  await vi.waitFor(() => expect(screen.getByText('Studio needs an update for this')).toBeTruthy());
  expect(switcher().textContent).toContain('Far harbor');
  expect(screen.queryByRole('button', { name: 'Send' })).toBeNull();
  page.router.go('/app/ships', page.fleets.fleetSearch.value);
  await vi.waitFor(() => expect(screen.getByRole('heading', { name: 'Ships' })).toBeTruthy());
  expect((launch() as HTMLButtonElement).disabled).toBe(true);
  expect(urlRef()).toBe(AWAY);
  expect(server.sent.filter((r) => /\/api\/v1\/(chat|fleets)\/zulu/.test(r))).toEqual([]);
});

test("falls back to this station's fleet when the open fleet's station is removed", async () => {
  const page = await show('/app/chat', (server) => {
    server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
  });
  await opened(page.server);
  await vi.waitFor(() => expect(switcher().textContent).toContain('Far harbor'));

  page.server.stations = [];
  socket().receive({ type: 'ships', ships: [], paired: [] });
  await vi.waitFor(() => expect(switcher().textContent).toContain('Homeport'));
  expect(switcher().textContent).not.toContain('Far harbor');
  await vi.waitFor(() => expect(urlRef()).toBe('alpha'));
});

test("opens a ship launched in another station's fleet on that station", async () => {
  const page = await show('/app/ships', (server) => {
    server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
    const relay = `/api/v1/stations/${STUDIO}`;
    server.answers[`${relay}/fleet-launch/dirs`] = { entries: [{ path: '/p', name: 'p', kind: 'checkout', ships_here: 0 }], selected: '/p', clone: null };
    server.answers[`${relay}/launch-orders/skills`] = { mark: '/', commodore: { found: false, name: 'commodore', state: 'missing' }, skills: [] };
    server.answers[`${relay}/launch-orders/crew`] = { members: [], warnings: [], errors: [] };
    server.answers[`${relay}/fleet-launch`] = { ship: { session: 'zulu-1' } };
  });
  await opened(page.server);
  await vi.waitFor(() => expect(launch()).toBeTruthy());
  fireEvent.click(launch()!);
  const send = () => within(screen.getByRole('dialog')).getByRole('button', { name: 'Launch' }) as HTMLButtonElement;
  await vi.waitFor(() => expect(send().disabled).toBe(false));
  fireEvent.click(send());

  await vi.waitFor(() => expect(page.router.loc.value.path).toBe(`/app/stations/${STUDIO}/ships/zulu-1`));
});

test("shows an offline station's last-known ships dimmed on its fleet's ships page", async () => {
  const page = await show('/app/ships');
  await vi.waitFor(() => expect(socket()).toBeTruthy());
  socket().onopen?.();
  socket().receive({ type: 'ships', ships: [ship(STUDIO, 'r-1', 'Faraway'), ship(STUDIO, 'r-2', 'Farther', { fleet: 'yankee' })], offline: GONE });
  const away = await screen.findByRole('link', { name: 'Faraway' });
  expect(away.closest('li')!.classList.contains('offline')).toBe(true);
  expect(within(away.closest('li')!).getByText('offline')).toBeTruthy();
  expect(page.router.loc.value.path).toBe('/app/ships');
  expect(urlRef()).toBe(AWAY);
});

test("sends no fleet_open to a station that is offline when the socket reopens, and sends it again once it returns", async () => {
  const page = await show('/app/chat', (server) => {
    server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
  });
  await opened(page.server);
  await vi.waitFor(() => expect(opens()).toContainEqual({ type: 'fleet_open', station: STUDIO, fleet: 'zulu' }));
  const asked = () => opens().filter((m) => m.type === 'fleet_open' && m.station === STUDIO).length;
  await act(async () => {
    page.link.offline.value = GONE;
  });
  const before = asked();
  await act(async () => {
    socket().onopen?.();
  });
  expect(asked()).toBe(before);
  await act(async () => {
    page.link.offline.value = {};
  });
  await vi.waitFor(() => expect(asked()).toBe(before + 1));
});

const refreshes = (server: ReturnType<typeof stubServer>) => server.sent.filter((r) => r.endsWith('/moored/refresh'));

test("opening Ships on another station's fleet kicks that station's poller and not this station's", async () => {
  const page = await show('/app/ships');
  await opened(page.server);
  await vi.waitFor(() => expect(refreshes(page.server)).toContain(`POST /api/v1/stations/${STUDIO}/moored/refresh`));
  expect(refreshes(page.server)).not.toContain('POST /api/v1/moored/refresh');
});

test("switching from this station's fleet to another station's fleet of the same key kicks each station's poller", async () => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const server = stubServer();
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor')];
  const page = await boot('/app/ships?fleet=zulu');
  const { Shell } = await import('./Shell');
  render(<Shell />);
  await vi.waitFor(() => expect(server.count('POST /api/v1/moored/refresh')).toBe(1));
  expect(refreshes(server)).toEqual(['POST /api/v1/moored/refresh']);

  page.fleets.chooseFleet(AWAY);
  await vi.waitFor(() => expect(page.fleets.activeFleet.value?.name).toBe('Far harbor'));
  await vi.waitFor(() => expect(server.count(`POST /api/v1/stations/${STUDIO}/moored/refresh`)).toBe(1));
  expect(server.count('POST /api/v1/moored/refresh')).toBe(1);
});

test('a link to the Standing orders of a fleet on a station that needs an update says why and writes nothing', async () => {
  const { server } = await show('/app/routines/standing-orders', (s) => (s.stations = [studio({ missing: ['fleet-relay'] })]));

  await vi.waitFor(() => expect(screen.getAllByText('Studio needs an update for this').length).toBeGreaterThan(0));
  expect(urlRef()).toBe(AWAY);
  expect(server.sent.filter((s) => !s.startsWith('GET ') && s.includes('standing-orders'))).toEqual([]);
});

test('a link to the Orders of a fleet on a station that needs an update says why, with nothing to run', async () => {
  const { server } = await show('/app/orders', (s) => (s.stations = [studio({ missing: ['fleet-relay'] })]));

  await vi.waitFor(() => expect(screen.getByText('Studio needs an update for this')).toBeTruthy());
  expect(switcher().textContent).toContain('Far harbor');
  expect(screen.queryByRole('button', { name: 'Refresh now' })).toBeNull();
  expect(urlRef()).toBe(AWAY);
  expect(server.sent.filter((s) => !s.startsWith('GET '))).toEqual([]);
});
