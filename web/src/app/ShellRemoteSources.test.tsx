// Another station's fleet shows, reads and acts on that station's order sources, never this station's of the same key.
import { cleanup, fireEvent, render, screen, within } from '@testing-library/preact';
import { act } from 'preact/test-utils';
import { afterEach, expect, onTestFinished, test, vi } from 'vitest';
import { askedStudio, AWAY, boot, dock, fleet, GONE, OFFLINE_LINE, opens, reachedStudio, settled, socket, STUDIO, stopAll, stubServer, urlRef } from './testRemoteFleets';

const timers = vi.spyOn(globalThis, 'setInterval');
afterEach(() => {
  cleanup();
  for (const r of timers.mock.results) clearInterval(r.value as ReturnType<typeof setInterval>);
  timers.mockClear();
  stopAll();
});

// Compiled while the file is collected, so no test's time limit pays for the first import on a loaded machine.
await import('./Shell');

const RELAY = `/api/v1/stations/${STUDIO}`;
const ONLY = 'Only on Studio itself';

const base = { fleet: 'zulu', icon_url: '', has_schema: false, state: 'running', error: null, warnings: [] };
const module = (name: string) => ({ ...base, key: 'deploys', name, plugin: 'deploys', capabilities: ['page'], page: { state: 'ready', waiting: 0, version: 1 }, views: [] });
const board = (name: string, view: string, order: string, extra: Record<string, unknown> = {}) => ({
  ...base,
  key: 'orders',
  name,
  plugin: 'github',
  capabilities: [],
  views: [{ id: 'mine', title: view, orders: [{ id: 'acme/api#1', title: order, url: 'https://github.com/acme/api/issues/1', repo: 'acme/api', author: 'zulu' }] }],
  ...extra,
});
const localBoard = board('Local board', 'Local view', 'Local order', { events: [{ kind: 'review_requested', title: 'Local review' }] });
const farBoard = board('Far board', 'Far view', 'Far order', { events: [{ kind: 'review_requested', title: 'Far review' }], capabilities: ['refresh'] });
const localSources = [localBoard, module('Local deploys')];
const farSources = [farBoard, module('Far deploys')];

const ACTIONS = [
  { id: 'dock', label: 'Start ship', builtin: 'launch', url: 'https://github.com/acme/api/issues/7' },
  { id: 'tell', label: 'Message AdmiralBot', builtin: 'message' },
  { id: 'archive', label: 'Archive', confirm: 'click' },
  { id: 'snooze', label: 'Snooze', confirm: 'form' },
];
const pageOf = (title: string, extra: Record<string, unknown> = {}) => ({
  state: 'ready',
  waiting: 0,
  notices: [],
  groups: [{ id: 'g', title: 'Releases', rows: [{ id: 'r1', title, subtitle: '', chips: [], reason: '', actions: ACTIONS }] }],
  ...extra,
});

type Server = ReturnType<typeof stubServer>;

async function show(url: string, setup: (server: Server) => void = () => {}, offline?: Record<string, { seen?: string; reason?: string }>) {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const server = stubServer();
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
  server.answers['/api/v1/sources/deploys/page'] = pageOf('Local release');
  server.answers[`${RELAY}/sources/deploys/page`] = pageOf('Far release');
  setup(server);
  const page = await boot(url, { offline });
  const { Shell } = await import('./Shell');
  render(<Shell />);
  await vi.waitFor(() => expect(socket()).toBeTruthy());
  socket().onopen?.();
  return { server, ...page };
}

const local = (list: unknown[] = localSources) => socket().receive({ type: 'sources', sources: list });
const asked = () => vi.waitFor(() => expect(opens()).toContainEqual({ type: 'fleet_open', station: STUDIO, fleet: 'zulu' }));
/** The station sends a fleet's sources only once the page has opened that fleet. */
async function far(list: unknown[] = farSources) {
  await vi.waitFor(() => expect(opens()).toContainEqual({ type: 'fleet_open', station: STUDIO, fleet: 'zulu' }));
  socket().receive({ type: 'sources', station: STUDIO, sources: list });
  socket().receive({ type: 'fleet_opened', station: STUDIO, fleet: 'zulu' });
}
const remoteModule = async (setup?: (server: Server) => void) => {
  const page = await show(`/app/deploys?fleet=${AWAY}`, setup);
  local();
  await far();
  return page;
};
const loading = () => screen.queryByRole('status', { name: 'Loading' });
const text = (t: string) => screen.queryByText(t);
const row = async () => (await screen.findByRole('button', { name: 'Open Far release' })).closest('li') as HTMLElement;
const press = (scope: HTMLElement, name: string) => fireEvent.click(within(scope).getByRole('button', { name }));
/** Every module call that went to this station's own routes instead of the fleet's. */
const strays = (server: Server) => server.sent.filter((r) => / \/api\/v1\/sources\//.test(r));
const nav = () => within(screen.getByRole('navigation', { name: 'Main' }));
const fleetsOpened = () => askedStudio().filter((m) => m.type === 'fleet_open').length;

// Which station's module a path opens

test("a reload on another station's module waits for that station's sources, then reads its page from it", async () => {
  const page = await show(`/app/deploys?fleet=${AWAY}`);
  local();
  expect(page.link.sourcesLoaded.value).toBe(true);
  await asked();
  expect(page.router.loc.value.path).toBe('/app/deploys');
  expect(urlRef()).toBe(AWAY);
  await vi.waitFor(() => expect(loading()).toBeTruthy());
  expect(text('Local release')).toBeNull();

  await far();
  await vi.waitFor(() => expect(text('Far release')).toBeTruthy());
  expect(urlRef()).toBe(AWAY);
  expect(strays(page.server)).toEqual([]);
});

test("leaves for the Inbox only once the other station's sources show it has no such module", async () => {
  const page = await show(`/app/deploys?fleet=${AWAY}`);
  local([localBoard]);
  await asked();
  expect(page.router.loc.value.path).toBe('/app/deploys');

  await far([farBoard]);
  await vi.waitFor(() => expect(page.router.loc.value.path).toBe('/app/inbox'));
});

test("does not count the Inbox as viewed while another station's module is still loading", async () => {
  const page = await show(`/app/deploys?fleet=${AWAY}`);
  local([localBoard]);
  await asked();
  socket().receive({ type: 'attention', count: 1, badge: 1 });
  expect(page.server.count('POST /api/v1/inbox/viewed')).toBe(0);

  await far([farBoard]);
  await vi.waitFor(() => expect(page.server.count('POST /api/v1/inbox/viewed')).toBe(1));
});

test("switching to another station's fleet on a module both have shows that station's rows, though the page versions match", async () => {
  const page = await show('/app/deploys?fleet=zulu');
  local();
  await vi.waitFor(() => expect(text('Local release')).toBeTruthy());

  page.fleets.chooseFleet(AWAY);
  expect(page.router.loc.value.path).toBe('/app/deploys');
  await far();
  await vi.waitFor(() => expect(text('Far release')).toBeTruthy());
  expect(text('Local release')).toBeNull();
  expect(page.server.count(`GET ${RELAY}/sources/deploys/page`)).toBeGreaterThan(0);
});

test("ignores the sources of the fleet just closed when another fleet on the same station is opening", async () => {
  const page = await show(`/app/deploys?fleet=${AWAY}`, (server) => {
    server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] }), fleet('yankee', 'Far reef', { docks: [dock] })];
  });
  local();
  await asked();
  const REEF = `${STUDIO}:yankee`;
  page.fleets.chooseFleet(REEF);
  await vi.waitFor(() => expect(opens()).toContainEqual({ type: 'fleet_open', station: STUDIO, fleet: 'yankee' }));

  socket().receive({ type: 'sources', station: STUDIO, sources: farSources });
  expect(page.router.loc.value.path).toBe('/app/deploys');
  expect(urlRef()).toBe(REEF);
  expect(text('Far deploys')).toBeNull();
  expect(page.link.remoteSources.value[STUDIO]).toBeUndefined();

  page.server.answers[`${RELAY}/sources/deploys/page`] = pageOf('Reef release');
  socket().receive({ type: 'sources', station: STUDIO, sources: [{ ...module('Reef deploys'), fleet: 'yankee' }] });
  socket().receive({ type: 'fleet_opened', station: STUDIO, fleet: 'yankee' });
  await vi.waitFor(() => expect(text('Reef release')).toBeTruthy());
  expect(urlRef()).toBe(REEF);
  expect(text('Far deploys')).toBeNull();
});

test("keeps the module's path, loading, when the other station leaves the list", async () => {
  const page = await remoteModule();
  await vi.waitFor(() => expect(text('Far release')).toBeTruthy());

  page.server.stations = [];
  socket().onopen?.();
  await vi.waitFor(() => expect(page.fleets.activeFleet.value?.unavailable).toBeTruthy());
  await vi.waitFor(() => expect(loading()).toBeTruthy());
  expect(text('Far release')).toBeNull();
  expect(text('Local release')).toBeNull();
  expect(page.router.loc.value.path).toBe('/app/deploys');
  expect(urlRef()).toBe(AWAY);
});

// What a remote module page does

test("reads a row, refreshes and runs a module's actions on the fleet's station", async () => {
  const page = await remoteModule((server) => {
    server.answers[`${RELAY}/sources/deploys/rows/r1`] = { sections: [{ kind: 'links', title: 'Far links', links: [{ label: 'Far runbook', url: 'https://tracker.example/far' }] }] };
    server.answers[`${RELAY}/sources/deploys/rows/r1/actions/archive/run`] = { message: 'Archived far' };
    server.answers[`${RELAY}/sources/deploys/rows/r1/actions/snooze/form`] = { title: 'Snooze far', fields: [] };
  });
  const item = await row();

  press(item, 'Snooze');
  await vi.waitFor(() => expect(page.server.count(`POST ${RELAY}/sources/deploys/rows/r1/actions/snooze/form`)).toBe(1));
  fireEvent.click(await screen.findByRole('button', { name: 'Cancel' }));
  fireEvent.click(screen.getByRole('button', { name: 'Refresh now' }));
  await vi.waitFor(() => expect(page.server.count(`POST ${RELAY}/sources/deploys/page/refresh`)).toBe(1));
  press(item, 'Open Far release');
  await vi.waitFor(() => expect(text('Far runbook')).toBeTruthy());
  // Last: a row stays busy after a run until the page's version moves.
  press(item, 'Archive');
  await vi.waitFor(() => expect(text('Archived far')).toBeTruthy());
  expect(strays(page.server)).toEqual([]);
});

test("messages the fleet's station about a row and links to that fleet's chat", async () => {
  const message = `${RELAY}/sources/deploys/rows/r1/actions/tell/message`;
  const page = await remoteModule((server) => {
    server.answers[message] = { sent: true, text: 'Look at the far release', fleet: 'zulu', chat: '/app/chat?fleet=zulu' };
  });
  press(await row(), 'Message AdmiralBot');
  press(await screen.findByRole('dialog'), 'Message AdmiralBot');
  const link = await screen.findByRole('link', { name: 'Open the chat' });
  const to = new URL(link.getAttribute('href')!, 'http://admiral.test');
  expect([to.pathname, to.searchParams.get('fleet')]).toEqual(['/app/chat', AWAY]);
  expect(page.server.count(`POST ${message}`)).toBe(1);
  expect(strays(page.server)).toEqual([]);
});

test("launches from a row of another station's module through that station, and lands on its ship", async () => {
  const target = `${RELAY}/sources/deploys/rows/r1/actions/dock/launch`;
  const page = await remoteModule((server) => {
    server.answers[target] = { fleet: 'zulu', url: 'https://github.com/acme/api/issues/7' };
    server.answers[`${RELAY}/fleet-launch/dirs`] = { entries: [{ path: '/far/repo', name: 'repo' }], selected: '/far/repo' };
    server.answers[`${RELAY}/fleet-launch`] = { ship: { session: 'far-1' } };
  });
  const button = within(await row()).getByRole('button', { name: 'Start ship' }) as HTMLButtonElement;
  expect(button.disabled || button.getAttribute('aria-disabled') === 'true').toBe(false);
  fireEvent.click(button);
  const form = await screen.findByRole('dialog', { name: 'Launch' });
  expect(page.server.count(`GET ${target}`)).toBe(1);
  expect(screen.queryByText(ONLY)).toBeNull();
  const launch = within(form).getByRole('button', { name: 'Launch' }) as HTMLButtonElement;
  await vi.waitFor(() => expect(launch.disabled).toBe(false));
  fireEvent.click(launch);
  await vi.waitFor(() => expect(page.server.count(`POST ${RELAY}/fleet-launch`)).toBe(1));
  await vi.waitFor(() => expect(page.router.loc.value.path).toBe(`/app/stations/${STUDIO}/ships/far-1`));
  expect(strays(page.server)).toEqual([]);
  expect(page.server.sent.filter((r) => r.startsWith('POST /api/v1/ships'))).toEqual([]);
});

test("restarts a stopped module of another station on that station", async () => {
  const restart = `${RELAY}/sources/deploys/restart`;
  const page = await remoteModule((server) => {
    server.answers[`${RELAY}/sources/deploys/page`] = pageOf('Far release', { state: 'error', error: 'plugin crashed' });
    server.answers[restart] = {};
  });
  const button = (await screen.findByRole('button', { name: 'Restart' })) as HTMLButtonElement;
  expect(button.disabled || button.getAttribute('aria-disabled') === 'true').toBe(false);
  fireEvent.click(button);
  await vi.waitFor(() => expect(page.server.count(`POST ${restart}`)).toBe(1));
  expect(screen.queryByText(ONLY)).toBeNull();
  expect(page.server.sent.filter((r) => r.includes('/restart') && !r.includes(STUDIO))).toEqual([]);
});

// Lists that go by fleet key

test("lists only the fleet's station's views on Orders and asks that station to refresh", async () => {
  const page = await show(`/app/orders?fleet=${AWAY}`);
  local();
  await far();
  fireEvent.click(await screen.findByRole('tab', { name: /Far view/ }));
  expect(screen.queryByRole('tab', { name: /Local view/ })).toBeNull();
  await vi.waitFor(() => expect(text('Far order')).toBeTruthy());
  expect(text('Local order')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Refresh now' }));
  await vi.waitFor(() => expect(page.server.count(`POST ${RELAY}/sources/orders/refresh`)).toBe(1));
  expect(strays(page.server)).toEqual([]);
});

test("shows the shown station's ship first on its order's row, ahead of this station's newer ship", async () => {
  const page = await show(`/app/orders?fleet=${AWAY}`);
  local();
  await far();
  const ship = (name: string, extra: Record<string, unknown>) => ({ session: name, name, fleet: 'zulu', harness: 'claude', status: 'underway', url: 'https://github.com/acme/api/issues/1', launched: '2026-01-01T00:00:00Z', order_id: '', title: '', tail: '', ...extra });
  // This station's ship launched later, but only the shown station's ship can be acted on, so it comes first.
  socket().receive({ type: 'ships', ships: [ship('far-sloop', { station: STUDIO }), ship('home-sloop', { launched: '2026-02-01T00:00:00Z' })] });
  fireEvent.click(await screen.findByRole('tab', { name: /Far view/ }));
  await vi.waitFor(() => expect(screen.getByRole('button', { name: /sloop, .*Open ship/ }).getAttribute('aria-label')).toMatch(/^far-sloop,/));
});

const NO_SOURCE =/This fleet has no source that raises events/;
const routine = { id: 'r1', name: 'Far sweep', enabled: true, when: '', on: { source: 'orders', kind: 'review_requested' }, do: { launch: { harness: 'claude', dir: '/h/proj', text: 'go' } }, before_acting: 'act', notify: false };

async function newEventRoutine(list: unknown[]) {
  await show(`/app/routines/new?fleet=${AWAY}`, (server) => {
    server.answers[`${RELAY}/fleets/zulu/routines`] = { routines: [routine], zone: 'UTC' };
  });
  local();
  await far(list);
  const form = await screen.findByRole('form', { name: 'Routine' });
  fireEvent.click(within(form).getByRole('radio', { name: 'An event' }));
  return form;
}

test("offers and words routine events from the fleet's station, with no note that it has none", async () => {
  const form = await newEventRoutine(farSources);
  await vi.waitFor(() => expect(within(form).getByRole('option', { name: 'Far review' })).toBeTruthy());
  expect(within(form).queryByRole('option', { name: 'Local review' })).toBeNull();
  expect(text('On: Far review')).toBeTruthy();
  expect(text('On: Local review')).toBeNull();
  expect(screen.queryByText(NO_SOURCE)).toBeNull();
});

test("says a source of the fleet's station has not listed its events, not that the fleet has none", async () => {
  await newEventRoutine([board('Far board', 'Far view', 'Far order')]);
  await vi.waitFor(() => expect(text("This source hasn't listed its events yet. They show here once it has.")).toBeTruthy());
  expect(screen.queryByText(NO_SOURCE)).toBeNull();
});

test("says the fleet has no event source when its station has none, whatever this station has", async () => {
  const form = await newEventRoutine([]);
  await vi.waitFor(() => expect(screen.getByText(NO_SOURCE)).toBeTruthy());
  expect(within(form).queryByRole('option', { name: 'Local review' })).toBeNull();
});

test("shows nothing of another station's sources on a local fleet of the same key", async () => {
  const page = await show('/app/orders?fleet=zulu');
  local();
  page.link.remoteSources.value = { [STUDIO]: farSources.map((s) => ({ ...s, station: STUDIO })) as never };
  fireEvent.click(await screen.findByRole('tab', { name: /Local view/ }));
  await vi.waitFor(() => expect(text('Local order')).toBeTruthy());
  expect(screen.queryByRole('tab', { name: /Far view/ })).toBeNull();
  expect(text('Far deploys')).toBeNull();
});

// An offline station

test("a module's deep link reads that the station is offline instead of loading, and asks the station for nothing", async () => {
  const page = await show(`/app/deploys?fleet=${AWAY}`, undefined, GONE);
  local();
  await settled(page);
  expect(await screen.findByText(OFFLINE_LINE)).toBeTruthy();
  expect(loading()).toBeNull();
  expect(text('Local release')).toBeNull();
  expect(strays(page.server)).toEqual([]);
  expect(reachedStudio(page.server)).toEqual([]);
  expect(askedStudio()).toEqual([]);
  expect(page.router.loc.value.path).toBe('/app/deploys');
  expect(urlRef()).toBe(AWAY);
  // Nothing was ever received from it, so its nav has no module to list, not even this station's of the same fleet key.
  expect(nav().queryByRole('link', { name: /deploys/ })).toBeNull();
});

test("the Orders surface reads that the station is offline instead of loading, and asks the station for nothing", async () => {
  const page = await show(`/app/orders?fleet=${AWAY}`, undefined, GONE);
  local();
  await settled(page);
  expect(await screen.findByText(OFFLINE_LINE)).toBeTruthy();
  expect(loading()).toBeNull();
  expect(text('Far order')).toBeNull();
  expect(text('Local order')).toBeNull();
  expect(strays(page.server)).toEqual([]);
  expect(reachedStudio(page.server)).toEqual([]);
  expect(askedStudio()).toEqual([]);
});

test('a module page that was open when the station dropped gives way to the line, and its nav link stays listed and opens to it', async () => {
  const page = await remoteModule();
  await vi.waitFor(() => expect(text('Far release')).toBeTruthy());
  const before = reachedStudio(page.server).length;
  await act(async () => {
    page.link.offline.value = GONE;
  });
  expect(await screen.findByText(OFFLINE_LINE)).toBeTruthy();
  expect(text('Far release')).toBeNull();
  const nav = screen.getByRole('navigation', { name: 'Main' });
  const link = within(nav).getByRole('link', { name: /Far deploys/ });
  fireEvent.click(link);
  expect(await screen.findByText(OFFLINE_LINE)).toBeTruthy();
  expect(loading()).toBeNull();
  expect(page.router.loc.value.path).toBe('/app/deploys');
  expect(reachedStudio(page.server)).toHaveLength(before);
});

test('a module page loads again, with no reload, once the station returns', async () => {
  const page = await show(`/app/deploys?fleet=${AWAY}`, undefined, GONE);
  local();
  await settled(page);
  await screen.findByText(OFFLINE_LINE);
  await act(async () => {
    page.link.offline.value = {};
  });
  await far();
  await vi.waitFor(() => expect(text('Far release')).toBeTruthy());
  expect(text(OFFLINE_LINE)).toBeNull();
});

test('the Orders surface loads again, with no reload, once the station returns', async () => {
  const page = await show(`/app/orders?fleet=${AWAY}`, undefined, GONE);
  local();
  await settled(page);
  await screen.findByText(OFFLINE_LINE);
  await act(async () => {
    page.link.offline.value = {};
  });
  await far();
  fireEvent.click(await screen.findByRole('tab', { name: /Far view/ }));
  await vi.waitFor(() => expect(text('Far order')).toBeTruthy());
  expect(text(OFFLINE_LINE)).toBeNull();
  expect(text('Local order')).toBeNull();
});

// Switching back to an offline station's fleet

const choose = (page: Awaited<ReturnType<typeof show>>, ref: string) => act(async () => page.fleets.chooseFleet(ref));
const setOffline = (page: Awaited<ReturnType<typeof show>>, map: typeof GONE | Record<string, never>) =>
  act(async () => {
    page.link.offline.value = map;
  });

test('keeps the module links of a fleet left before its station dropped, until fresh sources replace them', async () => {
  const REEF = `${STUDIO}:yankee`;
  const page = await remoteModule((server) => {
    server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] }), fleet('yankee', 'Far reef', { docks: [dock] })];
  });
  await vi.waitFor(() => expect(text('Far release')).toBeTruthy());
  // Another fleet of the same station sends its own sources, which must not replace the first fleet's.
  await choose(page, REEF);
  socket().receive({ type: 'sources', station: STUDIO, sources: [{ ...module('Reef deploys'), fleet: 'yankee' }] });
  socket().receive({ type: 'fleet_opened', station: STUDIO, fleet: 'yankee' });
  await choose(page, 'alpha');
  await setOffline(page, GONE);
  const reached = reachedStudio(page.server).length;
  const opened = fleetsOpened();

  await choose(page, AWAY);
  fireEvent.click(await nav().findByRole('link', { name: /Far deploys/ }));
  expect(await screen.findByText(OFFLINE_LINE)).toBeTruthy();
  expect(loading()).toBeNull();
  expect(nav().queryByRole('link', { name: /Reef deploys/ })).toBeNull();
  expect(reachedStudio(page.server)).toHaveLength(reached);
  expect(fleetsOpened()).toBe(opened);

  await setOffline(page, {});
  await vi.waitFor(() => expect(fleetsOpened()).toBe(opened + 1));
  await far([farBoard, module('Newer deploys')]);
  await vi.waitFor(() => expect(nav().getByRole('link', { name: /Newer deploys/ })).toBeTruthy());
  expect(nav().queryByRole('link', { name: /Far deploys/ })).toBeNull();
});

test("an offline station's kept module link draws the fallback glyph instead of asking the station for its icon", async () => {
  const withIcon = [farBoard, { ...module('Far deploys'), icon_url: '/api/plugins/testplug/icon' }];
  const icon = `/api/v1/stations/${STUDIO}/plugins/testplug/icon`;
  const page = await show(`/app/deploys?fleet=${AWAY}`);
  local();
  await far(withIcon);
  const link = () => nav().getByRole('link', { name: /Far deploys/ });
  const img = () => link().querySelector('img');
  await vi.waitFor(() => expect(img()?.getAttribute('src')).toBe(icon));
  await choose(page, 'alpha');
  await setOffline(page, GONE);

  await choose(page, AWAY);
  await vi.waitFor(() => expect(link()).toBeTruthy());
  expect(img()).toBeNull();
  expect(link().querySelector('svg')).toBeTruthy();

  await setOffline(page, {});
  await far(withIcon);
  await vi.waitFor(() => expect(img()?.getAttribute('src')).toBe(icon));
});

const followed = (title: string) => ({
  id: 'camp-1',
  url: 'https://github.com/acme/api/issues/20',
  fleet: 'zulu',
  title,
  number: 20,
  repo: 'https://github.com/acme/api',
  work_repo: '',
  ended: false,
  last_read: '',
  read_error: '',
  progress: { closed: 0, total: 1 },
  counts: { ready: 1 },
  followed_at: '',
  ready_with_you: 0,
  ready_without_you: 0,
  reading: false,
});

test('keeps the campaign links of a fleet left before its station dropped, each opening to the line', async () => {
  const page = await show(`/app/campaigns?fleet=${AWAY}`, (server) => {
    server.answers['/api/v1/campaigns'] = { campaigns: [] };
    server.answers[`${RELAY}/campaigns`] = { campaigns: [followed('Far parser')] };
  });
  onTestFinished((await import('./campaignsLink')).watchCampaigns());
  await nav().findByRole('link', { name: /Far parser/ });
  await choose(page, 'alpha');
  expect(nav().queryByRole('link', { name: /Far parser/ })).toBeNull();
  await setOffline(page, GONE);
  const reached = reachedStudio(page.server).length;

  await choose(page, AWAY);
  fireEvent.click(await nav().findByRole('link', { name: /Far parser/ }));
  expect(page.router.loc.value.path).toBe('/app/campaigns/camp-1');
  expect(await screen.findByText(OFFLINE_LINE)).toBeTruthy();
  expect(reachedStudio(page.server)).toHaveLength(reached);

  page.server.answers[`${RELAY}/campaigns`] = { campaigns: [followed('Newer parser')] };
  await setOffline(page, {});
  await vi.waitFor(() => expect(nav().getByRole('link', { name: /Newer parser/ })).toBeTruthy());
  expect(nav().queryByRole('link', { name: /Far parser/ })).toBeNull();
});

// Hold fire

test('asks an offline station for no Hold fire state, and asks again once it returns', async () => {
  const page = await show(`/app/deploys?fleet=${AWAY}`, undefined, GONE);
  const { watchHoldFire } = await import('./holdFireLink');
  onTestFinished(watchHoldFire());
  local();
  await settled(page);
  fireEvent.focus(window);
  const hold = `GET ${RELAY}/fleets/zulu/hold-fire`;
  expect(page.server.count(hold)).toBe(0);

  await setOffline(page, {});
  await vi.waitFor(() => expect(page.server.count(hold)).toBe(1));
});
