// Another station's fleet follows that station's harness capabilities, kept apart from this station's fleet of the same key.
import { cleanup, fireEvent, render, screen, within } from '@testing-library/preact';
import { afterEach, expect, onTestFinished, test, vi } from 'vitest';
import type { Capability, FleetCapabilities } from './api';
import { AWAY, boot, dock, fleet, socket, STUDIO, stopAll, stubServer } from './testRemoteFleets';

afterEach(() => {
  cleanup();
  stopAll();
});

const RELAY = `/api/v1/stations/${STUDIO}`;
const ONLY = 'Only on Studio itself';
const NO_JUDGE = { harness: null, reason: 'no harness is proven for judge calls' };
const ORDERS = { checks: [], guidance: '', preset: 'work', sentences: [], overridden: [] };

const cap = (id: string, status: Capability['status']): Capability => ({ id, label: id, status, checked_at: null, detail: '' });
/** zulu with the autopilot guard proven on claude, and a judge or none. */
const zulu = (judged: boolean): { fleets: FleetCapabilities[] } => ({
  fleets: [
    {
      key: 'zulu',
      name: 'zulu',
      judge: judged ? { harness: 'claude' } : NO_JUDGE,
      harnesses: [{ harness: 'claude', version: '', detected_at: null, features: [{ id: 'autopilot', label: 'Autopilot', capabilities: [cap('autopilot.guard_hook', judged ? 'passed' : 'failed')] }] }],
    },
  ],
});

type Server = ReturnType<typeof stubServer>;

/** This station's zulu and Studio's zulu each have one dock, so only the capabilities decide what a routine may launch on. */
function seed(local: unknown, far: unknown) {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const server = stubServer();
  server.local = [fleet('alpha', 'Homeport'), fleet('zulu', 'Westwind', { docks: [dock] })];
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { docks: [dock] })];
  server.answers[`${RELAY}/fleets/zulu/routines`] = { routines: [], zone: 'UTC' };
  server.answers['/api/v1/fleets/zulu/routines'] = { routines: [], zone: 'UTC' };
  server.answers[`${RELAY}/fleet-launch/dirs`] = { entries: [] };
  server.answers[`${RELAY}/fleets/zulu/hold-fire`] = { global: { on: false }, fleet: { on: false }, worker_ships: 0, all_worker_ships: 0 };
  server.answers['/api/v1/fleets/zulu/hold-fire'] = { global: { on: false }, fleet: { on: false }, worker_ships: 0, all_worker_ships: 0 };
  setCaps(server, local, far);
  return server;
}

function setCaps(server: Server, local: unknown, far: unknown) {
  for (const [path, answer] of [['/api/v1/harness-capabilities', local], [`${RELAY}/harness-capabilities`, far]] as const) {
    if (answer === 'fail') delete server.answers[path];
    else server.answers[path] = answer;
  }
}

async function shell(url: string, server: Server) {
  const page = await boot(url);
  const { watchHoldFire } = await import('./holdFireLink');
  onTestFinished(watchHoldFire());
  const { Shell } = await import('./Shell');
  render(<Shell />);
  await vi.waitFor(() => expect(socket()).toBeTruthy());
  socket().onopen?.();
  return { server, ...page };
}

const form = async () => await screen.findByRole('form', { name: 'Routine' });
const claudeDock = (el: HTMLElement) => within(el).queryByRole('radio', { name: /claude/i });

test("New routine on another station's fleet offers the docks that station has proven, whatever this station's fleet of that key lacks", async () => {
  const server = seed(zulu(false), zulu(true));
  await shell(`/app/routines/new?fleet=${AWAY}`, server);
  const f = await form();
  await vi.waitFor(() => expect(claudeDock(f)).toBeTruthy());
  expect(within(f).queryByText(ONLY)).toBeNull();
  expect(server.count(`GET ${RELAY}/harness-capabilities`)).toBeGreaterThan(0);
});

test("New routine on another station's fleet offers no dock this station has proven but that station has not", async () => {
  const server = seed(zulu(true), zulu(false));
  await shell(`/app/routines/new?fleet=${AWAY}`, server);
  const f = await form();
  await vi.waitFor(() => expect(within(f).getByText(/A routine needs the fleet's advisor/)).toBeTruthy());
  expect(claudeDock(f)).toBeNull();
});

test("shows why another station's capabilities could not be loaded, and not on this station's fleet of the same key", async () => {
  const server = seed(zulu(true), 'fail');
  await shell(`/app/routines/new?fleet=${AWAY}`, server);
  await form();
  await vi.waitFor(() => expect(screen.getByText("Could not load the fleet's capabilities.")).toBeTruthy());

  const page = (await import('./fleets')).chooseFleet;
  page('zulu');
  await vi.waitFor(() => expect(claudeDock(screen.getByRole('form', { name: 'Routine' }))).toBeTruthy());
  expect(screen.queryByText("Could not load the fleet's capabilities.")).toBeNull();
});

test("a fleet here and another station's fleet with the same key keep their own capabilities when the page switches between them", async () => {
  const server = seed(zulu(true), zulu(false));
  const page = await shell('/app/routines/new?fleet=zulu', server);
  await vi.waitFor(() => expect(claudeDock(screen.getByRole('form', { name: 'Routine' }))).toBeTruthy());
  const asked = server.sent.filter((r) => r.includes('harness-capabilities'));
  expect(asked).toEqual(['GET /api/v1/harness-capabilities']);

  page.fleets.chooseFleet(AWAY);
  await vi.waitFor(() => expect(within(screen.getByRole('form', { name: 'Routine' })).getByText(/A routine needs the fleet's advisor/)).toBeTruthy());
  expect(claudeDock(screen.getByRole('form', { name: 'Routine' }))).toBeNull();

  page.fleets.chooseFleet('zulu');
  await vi.waitFor(() => expect(claudeDock(screen.getByRole('form', { name: 'Routine' }))).toBeTruthy());
});

test("a failed load of this station's capabilities does not hide another station's fleet of the same key", async () => {
  const server = seed('fail', zulu(true));
  await shell(`/app/routines/new?fleet=${AWAY}`, server);
  const f = await form();
  await vi.waitFor(() => expect(claudeDock(f)).toBeTruthy());
  expect(screen.queryByText("Could not load the fleet's capabilities.")).toBeNull();
});

async function orders(far: unknown, local: unknown) {
  const server = stubServer();
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor')];
  server.answers[`${RELAY}/fleets/zulu/standing-orders`] = ORDERS;
  server.answers['/api/v1/fleets/zulu/standing-orders'] = ORDERS;
  setCaps(server, local, far);
  const page = await boot('/app/routines/standing-orders?fleet=zulu');
  const { StandingOrdersPage } = await import('./StandingOrdersPage');
  await vi.waitFor(() => expect(page.fleets.fleets.value.length).toBe(2));
  render(<StandingOrdersPage fleet={{ ...fleet('zulu', 'Far harbor'), station: STUDIO } as never} title />);
  return server;
}

test("Standing orders on another station's fleet say a judge is needed when that station has none, though this station's fleet has one", async () => {
  const server = await orders(zulu(false), zulu(true));
  await vi.waitFor(() => expect(screen.getByRole('region', { name: 'Needs the judge' })).toBeTruthy());
  expect(screen.getByText(/Drafting is off/)).toBeTruthy();
  expect(server.count(`GET ${RELAY}/harness-capabilities`)).toBeGreaterThan(0);
});

test("Standing orders on another station's fleet draft when that station has a judge, though this station's fleet has none", async () => {
  const server = await orders(zulu(true), zulu(false));
  // This station's list is loaded too, so reading it by mistake would show the judge as missing.
  const { capabilitiesLoadedOf, loadCapabilities } = await import('./capabilities');
  await loadCapabilities();
  await vi.waitFor(() => expect(capabilitiesLoadedOf(STUDIO)).toBe(true));
  await vi.waitFor(() => expect(screen.getByText('Standing orders apply only to work started by outside events', { exact: false })).toBeTruthy());
  expect(screen.queryByRole('region', { name: 'Needs the judge' })).toBeNull();
  expect(screen.queryByText(/Drafting is off/)).toBeNull();
});

test("Check again on another station's fleet says it is only there, and runs nothing here", async () => {
  const server = stubServer();
  const page = await boot('/app/routines');
  await vi.waitFor(() => expect(page.stations.stationName(STUDIO)).toBe('Studio'));
  const sent = server.sent.length;
  const { MissingCapability } = await import('./MissingCapability');
  render(<MissingCapability fleet={{ key: 'zulu', station: STUDIO }} harness="claude" reason="Codex has not been checked" />);
  expect(screen.queryByRole('button', { name: /Check again/ })).toBeNull();
  expect(screen.getByText(ONLY)).toBeTruthy();
  expect(server.sent.slice(sent)).toEqual([]);
});

test("Check again on this station's fleet still runs the probes here", async () => {
  const server = stubServer();
  server.answers['/api/v1/harness-capabilities/check'] = { harness: 'claude', version: '1', detected_at: null, features: [] };
  const page = await boot('/app/routines');
  await vi.waitFor(() => expect(page.stations.stationName(STUDIO)).toBe('Studio'));
  const { MissingCapability } = await import('./MissingCapability');
  render(<MissingCapability fleet={{ key: 'zulu' }} harness="claude" reason="Codex has not been checked" />);
  fireEvent.click(screen.getByRole('button', { name: /Check again/ }));
  await vi.waitFor(() => expect(server.count('POST /api/v1/harness-capabilities/check')).toBe(1));
  // The run ends by reading this station's fleets again, so wait for that before the stub goes.
  await vi.waitFor(() => expect(server.count('GET /api/v1/config')).toBeGreaterThan(0));
  expect(screen.queryByText(ONLY)).toBeNull();
});

test("a failed probe run here is not shown under another station's fleet of the same key", async () => {
  const closed = { harness: 'codex', offered: false, reason: 'Codex has not been checked', capability: 'chat.codex', models: [], efforts: [] };
  const chat = { harness: 'claude', model: '', effort: '', context_threshold: 150000, on: true, off_reason: '', harnesses: ['claude'], harness_options: [{ ...closed, harness: 'claude', offered: true, reason: '' }, closed], models: [], efforts: [] };
  const server = stubServer();
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor', { chat })];
  server.local = [fleet('alpha', 'Homeport'), fleet('zulu', 'Westwind', { chat })];
  server.answers['/api/v1/harness-capabilities/check'] = {};
  const page = await boot('/app/preferences/zulu/chat');
  await vi.waitFor(() => expect(page.fleets.loaded.value).toBe(true));
  const { ChatSettingsPage } = await import('./ChatSettingsPage');
  const here = { ...fleet('zulu', 'Westwind', { chat }) };
  const far = { ...fleet('zulu', 'Far harbor', { chat }), station: STUDIO };
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const path = new URL(String(input), 'http://admiral.test').pathname;
    if (path === '/api/v1/harness-capabilities/check') return new Response(JSON.stringify({ error: 'codex would not start' }), { status: 500 });
    const quiet = { fleets: [], text: '', notes: [], commitments: [] };
    return new Response(JSON.stringify(quiet), { status: 200 });
  });

  const here_ = render(<ChatSettingsPage fleet={here as never} />);
  fireEvent.click(await screen.findByRole('button', { name: 'Check again Codex' }));
  expect(await screen.findByText('codex would not start')).toBeTruthy();
  here_.unmount();
  render(<ChatSettingsPage fleet={far as never} />);
  await vi.waitFor(() => expect(screen.getAllByRole('note').length).toBeGreaterThan(0));
  expect(screen.queryByText('codex would not start')).toBeNull();
});

test("Check again on another station's fleet merges the answer into that station's list and reads that station's config, not this station's fleets", async () => {
  const server = stubServer();
  server.configs[STUDIO] = [fleet('zulu', 'Far harbor')];
  setCaps(server, zulu(true), zulu(false));
  const page = await boot('/app/routines');
  await vi.waitFor(() => expect(page.stations.stationName(STUDIO)).toBe('Studio'));
  const answer = { harness: 'claude', version: '2', detected_at: null, features: [{ id: 'autopilot', label: 'Autopilot', capabilities: [cap('autopilot.guard_hook', 'passed')] }], judge: { harness: 'claude' } };
  server.answers[`${RELAY}/harness-capabilities/check`] = answer;
  const { loadCapabilities, capabilitiesOf, recheck } = await import('./capabilities');
  await loadCapabilities();
  await loadCapabilities(STUDIO);
  const far = { key: 'zulu', station: STUDIO };
  expect(capabilitiesOf(far)?.judge?.harness).toBeNull();
  const reads = server.count('GET /api/v1/config');

  await recheck(far, 'claude');

  expect(server.sent.filter((r) => r.includes('check'))).toEqual([`POST ${RELAY}/harness-capabilities/check`]);
  expect(capabilitiesOf(far)?.judge?.harness).toBe('claude');
  expect(capabilitiesOf({ key: 'zulu' })?.harnesses[0].version).toBe('');
  expect(server.count(`GET ${RELAY}/config`)).toBeGreaterThan(0);
  expect(server.count('GET /api/v1/config')).toBe(reads);
});
