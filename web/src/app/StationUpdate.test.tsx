import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import * as api from './api';
import { setFleetsView } from './fleets';
import { setPlatform } from './platform';
import { Stations } from './StationsPage';

vi.mock('./api', async (orig) => ({
  ...(await orig<typeof import('./api')>()),
  fetchStations: vi.fn(),
  fetchRemote: vi.fn(),
}));

const NODE = 'dock.tailnet.ts.net';
const RESTART_COMMAND = 'launchctl kickstart -k gui/$UID/dev.jasonbuffin.admiral';
const commands = [
  { label: 'Upgrade with Homebrew', command: 'brew upgrade admiral' },
  { label: 'Restart the service', command: RESTART_COMMAND },
];
const upToDate: api.UpdateStatus = {
  current_version: '0.42.0',
  latest_version: '0.42.0',
  update_available: false,
  checked_at: '2026-12-03T11:00:00Z',
  enabled: true,
  install_method: 'homebrew',
  upgrade_commands: commands,
  restart_note: '',
  executable_path: '/opt/homebrew/Cellar/admiral/0.42.0/bin/admiral',
  release_url: 'https://github.com/jbuffin/admiral/releases/tag/v0.44.0',
};
const available = { ...upToDate, latest_version: '0.44.0', update_available: true };
// A restarted station answers before its first check has landed.
const restarted = { ...upToDate, current_version: '0.44.0', latest_version: null, checked_at: null };

const self: api.StationStatus = { id: 's-self', name: 'Studio', online: true, version: '0.42.0', ships: 2, fleets: [], missing: [] };
const station = (over: Partial<api.PairedStation> = {}): api.PairedStation => ({
  id: 's-dock',
  name: 'Dock',
  login: 'alice@example.com',
  node: NODE,
  pairedAt: '2026-12-03T02:00:00Z',
  lastSeen: '2026-12-03T12:00:00Z',
  online: true,
  version: '0.42.0',
  ships: 3,
  fleets: [],
  missing: [],
  ...over,
});

let listed: api.PairedStation;
const list = (over: Partial<api.PairedStation> = {}) => (listed = station(over));

// What the stubbed server answers by "METHOD /path"; a thunk that throws is a dropped connection.
type Answer = () => [number, unknown];
let routes: Record<string, Answer>;
let sent: { call: string; headers: Record<string, string> }[];
const UPDATE = '/stations/s-dock/update';
const UPGRADE = `${UPDATE}/upgrade`;
const RESTART = `${UPDATE}/restart`;
const calls = (call: string) => sent.filter((s) => s.call === call);
const posts = () => sent.filter((s) => s.call.startsWith('POST ')).map((s) => s.call);
const ok = (body: unknown, status = 200): Answer => () => [status, body];
const dropped: Answer = () => {
  throw new TypeError('Failed to fetch');
};
const info = (body: unknown, status = 200) => (routes[`GET ${UPDATE}`] = ok(body, status));
const job = (body: unknown) => (routes[`GET ${UPGRADE}`] = ok(body));

beforeEach(() => {
  setPlatform('darwin');
  setFleetsView({ fleets: [], default_fleet: '', default_fleet_fallback: true, home_station: '' });
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
  vi.setSystemTime(new Date('2026-12-03T12:00:00Z'));
  list();
  vi.mocked(api.fetchStations).mockImplementation(async () => ({ ok: true, data: { self, stations: [listed], links: [], recent: [] } }));
  vi.mocked(api.fetchRemote).mockResolvedValue({ ok: true, data: { tailscale: true, allowedLogins: [], url: 'https://studio.tailnet.ts.net/', serveOff: '', listenExplicit: false, checks: [] } });
  routes = {
    'GET /update': ok(upToDate),
    'GET /update/upgrade': ok({ state: 'idle' }),
    'GET /stations/s-self/update': ok(upToDate),
    'GET /stations/s-self/update/upgrade': ok({ state: 'idle' }),
    [`GET ${UPDATE}`]: ok(available),
    [`GET ${UPGRADE}`]: ok({ state: 'idle' }),
    // As the owning station does: an accepted upgrade is running from then on.
    [`POST ${UPGRADE}`]: () => {
      job({ state: 'running' });
      return [202, { state: 'running' }];
    },
    [`POST ${RESTART}`]: ok({ state: 'succeeded' }, 202),
  };
  sent = [];
  vi.stubGlobal('fetch', async (url: string, init: RequestInit = {}) => {
    const path = new URL(url, 'http://admiral.test').pathname.replace('/api/v1', '');
    const call = `${init.method ?? 'GET'} ${path}`;
    sent.push({ call, headers: (init.headers ?? {}) as Record<string, string> });
    const [status, body] = routes[call]?.() ?? [200, { cpuPercent: 1, ramPercent: 1, memoryPressure: 1, ssdPercent: 1, load: [1, 1, 1], cores: 8 }];
    return new Response(JSON.stringify(body), { status });
  });
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.resetAllMocks();
  vi.unstubAllGlobals();
  document.head.querySelectorAll('meta[name="admiral-merge-token"]').forEach((m) => m.remove());
});

const tick = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
const settle = async () => {
  for (let i = 0; i < 5; i++) await tick(1);
};
const open = async () => {
  render(<Stations />);
  await settle();
};
const row = (name = 'Dock') => screen.getByRole('listitem', { name });
const inRow = () => within(row());
const said = () => row().textContent ?? '';
const button = (name: string | RegExp) => inRow().queryByRole('button', { name });
const updateButton = () => button('Update');
const press = async (el: HTMLElement | null) => {
  if (!el) throw new Error(`no such button in: ${said()}`);
  fireEvent.click(el);
  await settle();
};
// The sheet's own button is named by the implementer; it starts with "Update".
const confirm = () => press(within(screen.getByRole('dialog')).getByRole('button', { name: /^Update/ }));
const startUpdate = async () => {
  await press(updateButton());
  await confirm();
};
// Steps fake time a second at a time, well short of the two minute wait.
const until = async (done: () => boolean) => {
  for (let i = 0; i < 40 && !done(); i++) await tick(1_000);
  expect(done(), said()).toBe(true);
};
const stationLinks = () => inRow().queryAllByRole('link').filter((a) => new URL(a.getAttribute('href') ?? '', 'http://admiral.test').hostname === NODE);
const command = (c: string) => inRow().queryByRole('group', { name: c });
const statuses = () => inRow().queryAllByRole('status').map((s) => s.textContent ?? '');
const alerts = () => inRow().queryAllByRole('alert').map((s) => s.textContent ?? '');

test('a station with no newer release says it is up to date and offers no update', async () => {
  info(upToDate);
  await open();
  expect(said()).toContain('Version 0.42.0');
  expect(inRow().getByText('Up to date')).toBeTruthy();
  expect(updateButton()).toBeNull();
});

test.each([
  ['no check has landed', { ...upToDate, latest_version: null, checked_at: null }, "Hasn't checked for updates yet"],
  ['checks are off', { ...upToDate, enabled: false, latest_version: null, checked_at: null }, 'Update checks are off on Dock'],
])('when %s the row says so', async (_, body, line) => {
  info(body);
  await open();
  expect(said()).toContain(line);
  expect(said()).not.toContain('Up to date');
  expect(updateButton()).toBeNull();
});

test('a station with a newer release says which and offers Update, sending nothing', async () => {
  await open();
  expect(said()).toContain('Admiral 0.44.0 is out');
  expect(said()).toContain('Version 0.42.0');
  expect(updateButton()).not.toBeNull();
  expect(posts()).toEqual([]);
});

test('each online station is asked about its update once per listing refresh', async () => {
  await open();
  await tick(20_000);
  expect(calls(`GET ${UPDATE}`)).toHaveLength(1);
  await tick(11_000);
  await settle();
  expect(calls(`GET ${UPDATE}`)).toHaveLength(2);
});

test('Update opens a sheet naming the station and versions, and what happens meanwhile; Cancel sends nothing', async () => {
  await open();
  await press(updateButton());
  const dialog = screen.getByRole('dialog');
  for (const part of ['Dock', '0.42.0', '0.44.0']) expect(dialog.textContent).toContain(part);
  expect(dialog.textContent).toMatch(/ships keep running/i);
  expect(dialog.textContent).toMatch(/offline/i);
  expect(dialog.textContent).toMatch(/reconnect/i);
  expect(posts()).toEqual([]);
  await press(within(dialog).getByRole('button', { name: 'Cancel' }));
  expect(screen.queryByRole('dialog')).toBeNull();
  await tick(60_000);
  expect(posts()).toEqual([]);
});

test('one press upgrades, restarts once, rides out the dropped connection and ends on the new version', async () => {
  const meta = document.createElement('meta');
  meta.name = 'admiral-merge-token';
  meta.content = 'fake-token-page';
  document.head.append(meta);
  await open();
  await startUpdate();
  expect(screen.queryByRole('dialog')).toBeNull();
  await until(() => statuses().some((s) => s.includes('Updating Dock with Homebrew…')));
  expect(updateButton()).toBeNull();
  expect(posts()).toEqual([`POST ${UPGRADE}`]);

  job({ state: 'succeeded' });
  await until(() => calls(`POST ${RESTART}`).length > 0);
  expect(said()).toContain('Restarting Admiral on Dock…');
  // The old Admiral may still answer for a moment.
  await tick(3_000);
  expect(said()).toContain('Restarting Admiral on Dock…');
  expect(said()).not.toContain('Updated to');
  expect(button('Restart Admiral')).toBeNull();

  for (const down of [dropped, ok({ error: 'unreachable' }, 502), ok({ error: 'timed out' }, 504)]) {
    routes[`GET ${UPDATE}`] = down;
    routes[`GET ${UPGRADE}`] = down;
    await tick(3_000);
    expect(said()).toContain('Restarting Admiral on Dock…');
    expect(alerts()).toEqual([]);
  }
  list({ online: false });
  await tick(31_000);
  expect(said()).toContain('Restarting Admiral on Dock…');
  expect(said()).not.toContain('update it when it is back online');
  expect(alerts()).toEqual([]);

  list({ version: '0.44.0' });
  info(restarted);
  job({ state: 'idle' });
  await until(() => said().includes('Updated to 0.44.0'));
  await tick(31_000);
  expect(said()).toContain('Updated to 0.44.0');
  expect(said()).not.toContain("Hasn't checked for updates yet");
  expect(posts()).toEqual([`POST ${UPGRADE}`, `POST ${RESTART}`]);
  for (const post of [...calls(`POST ${UPGRADE}`), ...calls(`POST ${RESTART}`)]) expect(post.headers['X-Admiral-Merge-Token']).toBe('fake-token-page');
});

const wantFailure = (reason: string) => {
  expect(alerts().join(' ')).toContain(reason);
  expect(button('Try again')).not.toBeNull();
  expect(stationLinks()).not.toHaveLength(0);
};
// Trying again may go through the sheet or not.
const tryAgain = async () => {
  await press(button('Try again'));
  if (screen.queryByRole('dialog')) await confirm();
};
const failedJob = { state: 'failed', kind: 'upgrade_failed', error: 'The upgrade failed.', output: 'Error: disk is full' };

test("a failed upgrade shows why, Homebrew's output and a way to that station, and Try again starts another", async () => {
  await open();
  await startUpdate();
  job(failedJob);
  await until(() => alerts().length > 0);
  wantFailure('The upgrade failed.');
  expect(said()).toContain('Error: disk is full');
  await tick(60_000);
  expect(posts()).toEqual([`POST ${UPGRADE}`]);
  await tryAgain();
  expect(posts()).toEqual([`POST ${UPGRADE}`, `POST ${UPGRADE}`]);
});

test('an upgrade that failed before the page opened shows the same, and sends nothing by itself', async () => {
  job(failedJob);
  await open();
  wantFailure('The upgrade failed.');
  expect(said()).toContain('Error: disk is full');
  expect(posts()).toEqual([]);
});

test('a failed restart shows why and is not retried by itself', async () => {
  const error = 'The new Admiral did not start, so this one is still running: exit 1';
  routes[`POST ${RESTART}`] = ok({ state: 'succeeded', kind: 'restart_failed', error, output: 'Error: broken keg' }, 500);
  await open();
  await startUpdate();
  job({ state: 'succeeded' });
  await until(() => calls(`POST ${RESTART}`).length > 0);
  // The job keeps the failure, so a later read of it says the same.
  job({ state: 'succeeded', kind: 'restart_failed', error, output: 'Error: broken keg' });
  await tick(60_000);
  wantFailure(error);
  expect(said()).toContain('Error: broken keg');
  expect(said()).not.toContain('Restarting Admiral on Dock…');
  expect(calls(`POST ${RESTART}`)).toHaveLength(1);
});

test('a restart that fails after its POST went unanswered shows why without the long wait', async () => {
  job({ state: 'succeeded' });
  routes[`POST ${RESTART}`] = () => {
    job({ state: 'succeeded', kind: 'restart_failed', error: 'The new Admiral did not start.', output: 'Error: broken keg' });
    return [504, { error: 'Dock did not answer' }];
  };
  await open();
  await press(button('Restart Admiral'));
  await tick(2_000);
  await settle();
  wantFailure('The new Admiral did not start.');
  expect(said()).toContain('Error: broken keg');
  expect(posts()).toEqual([`POST ${RESTART}`]);
});

test('Try again after a failed restart restarts, without upgrading again', async () => {
  job({ state: 'succeeded', kind: 'restart_failed', error: 'The new Admiral did not start.' });
  // The owning station clears the old failure as a restart starts.
  routes[`POST ${RESTART}`] = () => {
    job({ state: 'succeeded' });
    return [202, {}];
  };
  await open();
  await press(button('Try again'));
  expect(posts()).toEqual([`POST ${RESTART}`]);
  expect(said()).toContain('Restarting Admiral on Dock…');
});

test('a refused request shows the reason, Try again and a way to that station', async () => {
  routes[`POST ${UPGRADE}`] = ok({ error: 'Dock needs an update for this' }, 502);
  await open();
  await startUpdate();
  wantFailure('Dock needs an update for this');
  await tick(60_000);
  expect(posts()).toEqual([`POST ${UPGRADE}`]);
});

test("a station that doesn't come back is said so with the way there, and turns to Updated when it returns", async () => {
  await open();
  await startUpdate();
  job({ state: 'succeeded' });
  await until(() => calls(`POST ${RESTART}`).length > 0);
  routes[`GET ${UPDATE}`] = dropped;
  routes[`GET ${UPGRADE}`] = dropped;
  list({ online: false });
  await tick(60_000);
  expect(said()).not.toMatch(/hasn't come back/i);
  await tick(90_000);
  expect(said()).toMatch(/hasn't come back/i);
  expect(said()).toMatch(/ships are still running/i);
  expect(stationLinks()).not.toHaveLength(0);
  expect(command(RESTART_COMMAND)).not.toBeNull();

  list({ version: '0.44.0' });
  info(restarted);
  job({ state: 'idle' });
  await tick(31_000);
  await until(() => said().includes('Updated to 0.44.0'));
  expect(said()).not.toMatch(/hasn't come back/i);
  expect(posts()).toEqual([`POST ${UPGRADE}`, `POST ${RESTART}`]);
});

test('a page opened while an upgrade runs shows its progress, then offers Restart Admiral and waits for the press', async () => {
  job({ state: 'running' });
  await open();
  expect(statuses().join(' ')).toContain('Updating Dock with Homebrew…');
  expect(updateButton()).toBeNull();
  job({ state: 'succeeded' });
  await until(() => button('Restart Admiral') !== null);
  await tick(60_000);
  expect(posts()).toEqual([]);
});

test('a page opened after the upgrade finished offers Restart Admiral and sends nothing by itself', async () => {
  job({ state: 'succeeded' });
  await open();
  expect(said()).toMatch(/The upgrade finished\. Restart Admiral/);
  expect(updateButton()).toBeNull();
  await tick(60_000);
  expect(posts()).toEqual([]);
  await press(button('Restart Admiral'));
  expect(said()).toContain('Restarting Admiral on Dock…');
  expect(posts()).toEqual([`POST ${RESTART}`]);
});

test('an offline station says to update it when it is back, and is not asked', async () => {
  list({ online: false });
  await open();
  expect(said()).toContain('update it when it is back online');
  expect(updateButton()).toBeNull();
  await tick(31_000);
  expect(calls(`GET ${UPDATE}`)).toEqual([]);
});

// The reason's words are not fixed by the design.
const TOO_OLD = /too old|older|needs an update|by hand|on Dock itself/i;
// The reason must not be satisfied by a command's text.
const prose = () => commands.reduce((text, c) => text.split(c.command).join(''), said());
const wantByHand = (reason: RegExp) => {
  expect(prose()).toMatch(reason);
  expect(stationLinks()).not.toHaveLength(0);
  expect(inRow().queryAllByRole('button', { name: /^(Update$|Restart|Try again)/ })).toEqual([]);
};

test('a station too old to be updated from here says why once, with the way there and the commands', async () => {
  list({ missing: ['station-update'] });
  await open();
  wantByHand(TOO_OLD);
  for (const c of commands) expect(command(c.command)).not.toBeNull();
  expect(said()).not.toContain('Needs update');
  expect(said()).not.toContain('station-update');
});

test('a station too old to answer about updates still gets the reason and the way there', async () => {
  list({ missing: ['station-update'] });
  info({ error: 'not found' }, 404);
  await open();
  wantByHand(TOO_OLD);
  expect(said()).not.toContain('brew upgrade admiral');
});

test("a station that Homebrew didn't install says so, with its commands and the way there", async () => {
  const script = 'curl -fsSL https://example.test/install.sh | sh';
  info({ ...available, install_method: 'script', upgrade_commands: [{ label: 'Run the installer', command: script }] });
  await open();
  expect(said().split(script).join('')).toMatch(/Homebrew/);
  expect(command(script)).not.toBeNull();
  expect(stationLinks()).not.toHaveLength(0);
  expect(updateButton()).toBeNull();
});

test("a peer's markup in its name or commands stays text", async () => {
  const name = '<img src=x> [Dock](javascript:alert(1))';
  const hostile = '<a href="https://evil.test/">run me</a>';
  list({ name, missing: ['station-update'] });
  info({ ...available, upgrade_commands: [{ label: hostile, command: hostile }] });
  await open();
  const it = within(row(name));
  expect(it.getByRole('group', { name: hostile })).toBeTruthy();
  expect(row(name).querySelector('img')).toBeNull();
  const hosts = it.queryAllByRole('link').map((a) => new URL(a.getAttribute('href') ?? '', 'http://admiral.test').hostname);
  expect(hosts).not.toHaveLength(0);
  expect([...new Set(hosts)]).toEqual([NODE]);
});

test.each(['evil.test/x?', 'dock.tailnet.ts.net"><a href="https://evil.test">', 'alice@evil.test', 'dock\u202E.tailnet.ts.net'])('a tailnet name that is no host name makes no link (%j)', async (node) => {
  list({ node, missing: ['station-update'] });
  await open();
  expect(command('brew upgrade admiral')).not.toBeNull();
  expect(inRow().queryAllByRole('link')).toEqual([]);
});

test("the opened station's own row opens the app's update sheet", async () => {
  routes['GET /update'] = ok(available);
  routes['GET /stations/s-self/update'] = ok(available);
  await open();
  const own = within(row('Studio'));
  expect(row('Studio').textContent).toContain('Admiral 0.44.0 is out');
  await press(own.getByRole('button', { name: 'Update' }));
  const dialog = screen.getByRole('dialog', { name: 'Update available' });
  expect(within(dialog).getByRole('button', { name: 'Update' })).toBeTruthy();
  expect(posts()).toEqual([]);
});

test("the own row's sheet stays open when a later refresh says there is nothing newer", async () => {
  routes['GET /stations/s-self/update'] = ok(available);
  await open();
  await press(within(row('Studio')).getByRole('button', { name: 'Update' }));
  routes['GET /stations/s-self/update'] = ok(upToDate);
  await tick(31_000);
  await settle();
  expect(screen.getByRole('dialog', { name: 'Update available' })).toBeTruthy();
});
