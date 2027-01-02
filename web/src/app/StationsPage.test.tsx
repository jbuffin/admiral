import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import * as api from './api';
import { setFleetsView } from './fleets';
import { SIGNED_OUT_LINE } from './remoteAccess';
import { setPlatform } from './platform';
import { Stations } from './StationsPage';

vi.mock('./api', async (orig) => ({
  ...(await orig<typeof import('./api')>()),
  fetchStations: vi.fn(),
  renameStation: vi.fn(),
  fetchDiscovered: vi.fn(),
  addStation: vi.fn(),
  fetchRemote: vi.fn(),
  mintPairingCode: vi.fn(),
  linkFleets: vi.fn(),
  changeLink: vi.fn(),
  unlink: vi.fn(),
  saveHomeStation: vi.fn(),
  fetchFleetsView: vi.fn(),
}));

const config = (home_station: string): api.FleetsView => ({ fleets: [], default_fleet: '', default_fleet_fallback: true, home_station });
const NOW = new Date('2026-12-03T12:00:00Z');
const ago = (minutes: number) => new Date(NOW.getTime() - minutes * 60_000).toISOString();

const self: api.StationStatus = {
  id: 's-self',
  name: 'Studio',
  online: true,
  version: '0.43.0',
  ships: 2,
  fleets: [{ key: 'home', name: 'Homeport' }],
  missing: [],
};
const station = (over: Partial<api.PairedStation> = {}): api.PairedStation => ({
  id: 's-dock',
  name: 'Dock',
  login: 'alice@example.com',
  node: 'dock.tailnet.ts.net',
  pairedAt: ago(600),
  lastSeen: ago(0),
  online: true,
  version: '0.42.0',
  ships: 3,
  fleets: [{ key: 'work', name: 'Work Fleet' }],
  missing: [],
  ...over,
});

const ok = <T,>(data: T) => ({ ok: true as const, data });
type Fleets = { station: string; fleet: string }[];
type Link = { id: string; fleets: Fleets };
const view = (stations: api.PairedStation[], me = self, links: Link[] = []) => ok({ self: me, stations, links, recent: [] });
const never = <T,>() => new Promise<T>(() => {});
const remote = (tailscale: boolean) =>
  ok({ tailscale, allowedLogins: [], url: tailscale ? 'https://studio.tailnet.ts.net:8443/' : '', serveOff: '', listenExplicit: false, lanOpen: false, checks: [] });
const mac = (shortName: string, over: Partial<api.DiscoveredMac> = {}): api.DiscoveredMac => ({
  dnsName: `${shortName}.tailnet.ts.net`,
  shortName,
  hostName: shortName,
  ok: true,
  reason: '',
  ...over,
});

beforeEach(() => {
  setFleetsView(config(''));
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(NOW);
  vi.mocked(api.fetchStations).mockResolvedValue(view([station()]));
  vi.mocked(api.fetchRemote).mockResolvedValue(remote(true));
  vi.mocked(api.fetchDiscovered).mockResolvedValue(ok([]));
  // The load helpers stay real, so a test sees which route each row asked.
  loads = {};
  asked = [];
  deleted = [];
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    const path = new URL(url, 'http://admiral.test').pathname.replace('/api/v1', '').replace(/^\/api/, '');
    if (init?.method === 'DELETE') {
      deleted.push(`DELETE ${path}`);
      const [status, body] = loads[`DELETE ${path}`] ?? [204, null];
      return new Response(status === 204 ? null : JSON.stringify(body), { status });
    }
    asked.push(path);
    // Every station is up to date here; StationUpdate.test.tsx covers the update part of a row.
    const quiet = path.endsWith('/upgrade') ? { state: 'idle' } : path.endsWith('/update') ? { current_version: '0.42.0', latest_version: '0.42.0', update_available: false, enabled: true, install_method: 'homebrew', upgrade_commands: [] } : figures(1);
    const [status, body] = loads[path] ?? [200, quiet];
    return new Response(JSON.stringify(body), { status });
  });
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.resetAllMocks();
  vi.unstubAllGlobals();
});

const OWN = '/station/load';
const DOCK = '/stations/s-dock/load';
let loads: Record<string, [number, unknown]>;
let asked: string[];
let deleted: string[];
const times = (path: string) => asked.filter((p) => p === path).length;
const figures = (cpu: number) => ({ cpuPercent: cpu, ramPercent: 50, memoryPressure: 1, ssdPercent: 40, load: [1, 1, 1], cores: 8 });

const row = (name: string) => screen.getByRole('listitem', { name });
const findRow = (name: string) => screen.findByRole('listitem', { name });
const text = (el: HTMLElement) => el.textContent ?? '';
const field = (name: string) => within(row(name)).getByRole('textbox', { name: 'Station name' }) as HTMLInputElement;
const rename = (name: string, to: string) => {
  fireEvent.input(field(name), { target: { value: to } });
  fireEvent.blur(field(name));
};
const renamed = (id: string, name: string) => vi.mocked(api.renameStation).mockResolvedValue(ok({ id, name }));
// useFakeTimers does nothing while the Date-only clock from beforeEach is installed.
const fakeClock = () => {
  vi.useRealTimers();
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
  vi.setSystemTime(NOW);
};
const tick = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));

test('This Mac comes first, marked, with its tailnet name, version, ship count and fleets', async () => {
  render(<Stations />);
  const me = await findRow('Studio');
  await waitFor(() => expect(text(me)).toContain('studio.tailnet.ts.net'));
  expect(text(me)).not.toContain('8443');
  expect(text(me)).toContain('This Mac');
  expect(text(me)).toContain('0.43.0');
  expect(text(me)).toMatch(/2 ships/);
  expect(text(me)).toContain('Homeport');
  expect(me.compareDocumentPosition(row('Dock')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(text(row('Dock'))).not.toContain('This Mac');
});

test('on a Windows PC its own row is This PC', async () => {
  setPlatform('windows');
  render(<Stations />);
  const me = await findRow('Studio');
  expect(text(me)).toContain('This PC');
  expect(text(me)).not.toContain('This Mac');
});

test('This Mac shows no tailnet name while Tailscale mode is off', async () => {
  vi.mocked(api.fetchRemote).mockResolvedValue(remote(false));
  render(<Stations />);
  expect(text(await findRow('Studio'))).not.toContain('ts.net');
});

test('an online station shows its tailnet name, Online, version, ship count and fleets', async () => {
  render(<Stations />);
  const dock = await findRow('Dock');
  expect(within(dock).getByText('Online')).toBeTruthy();
  expect(text(dock)).toContain('dock.tailnet.ts.net');
  expect(text(dock)).toContain('0.42.0');
  expect(text(dock)).toMatch(/3 ships/);
  expect(text(dock)).toContain('Work Fleet');
  expect(text(dock)).not.toContain('Needs update');
  expect(dock.classList.contains('offline')).toBe(false);
});

test.each(['dock\u200B.tailnet.ts.net', 'dock\u202E.tailnet.ts.net'])('a tailnet name holding invisible characters is not shown (%j)', async (node) => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([station({ node })]));
  render(<Stations />);
  expect(text(await findRow('Dock'))).not.toContain('tailnet.ts.net');
});

test('an offline station is a dimmed row with when it was seen and what it last gave', async () => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([station({ online: false, lastSeen: ago(3) })]));
  render(<Stations />);
  const dock = await findRow('Dock');
  expect(dock.classList.contains('offline')).toBe(true);
  expect(within(dock).getByText('Offline · seen 3 min ago')).toBeTruthy();
  expect(text(dock)).toContain('0.42.0');
  expect(text(dock)).toMatch(/3 ships/);
  expect(text(dock)).toContain('Work Fleet');
});

test('a station on another API version shows the reason as written in place of when it was seen', async () => {
  const reason = 'on a different API version · update **Dock**';
  vi.mocked(api.fetchStations).mockResolvedValue(view([station({ online: false, lastSeen: ago(3), reason })]));
  render(<Stations />);
  const dock = await findRow('Dock');
  expect(within(dock).getByText(`Offline · ${reason}`)).toBeTruthy();
  expect(text(dock)).not.toContain('seen 3 min ago');
});

test.each(['', '0001-01-01T00:00:00Z'])('an offline station with the last-seen time "%s" shows never seen', async (lastSeen) => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([station({ online: false, lastSeen, version: '', ships: 0, fleets: [] })]));
  render(<Stations />);
  expect(within(await findRow('Dock')).getByText('Offline · never seen')).toBeTruthy();
});

test('a station missing a capability keeps its row and shows Needs update with what it lacks, by name', async () => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([station({ missing: ['fleet-relay'] })]));
  render(<Stations />);
  const dock = await findRow('Dock');
  expect(dock.querySelector('.station-update')?.textContent).toBe('Needs update: Fleet relay');
  expect(text(dock)).not.toContain('fleet-relay');
  expect(text(row('Studio'))).not.toContain('Needs update');
});

test.each([
  ['fleet-chat-bridge', 'Needs update: AdmiralBot terminal'],
  ['station-update', 'Needs update: Station update'],
])('the Needs update badge names what a station missing %s lacks', async (capability, badge) => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([station({ missing: [capability] })]));
  render(<Stations />);
  expect((await findRow('Dock')).querySelector('.station-update')?.textContent).toBe(badge);
});

test('the Needs update badge leaves out station-load, which a build that reads no load lacks for good', async () => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([station({ missing: ['station-load', 'fleet-relay'] })]));
  render(<Stations />);
  const badge = (await findRow('Dock')).querySelector('.station-update')?.textContent;
  expect(badge).toBe('Needs update: Fleet relay');
});

test.each([['station-load'], ['bridge']])('a station lacking only %s shows no Needs update badge', async (name) => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([station({ missing: [name] })]));
  render(<Stations />);
  expect(text(await findRow('Dock'))).not.toContain('Needs update');
});

test('the list reloads every 30 seconds while the page is open', async () => {
  fakeClock();
  render(<Stations />);
  await tick(0);
  expect(api.fetchStations).toHaveBeenCalledTimes(1);
  await tick(29_000);
  expect(api.fetchStations).toHaveBeenCalledTimes(1);
  await tick(2_000);
  expect(api.fetchStations).toHaveBeenCalledTimes(2);
});

test('a failed reload keeps the rows and shows the error', async () => {
  fakeClock();
  render(<Stations />);
  await tick(0);
  vi.mocked(api.fetchStations).mockResolvedValue({ ok: false, error: 'Admiral did not answer' });
  await tick(31_000);
  expect(screen.getByText('Admiral did not answer')).toBeTruthy();
  expect(row('Studio')).toBeTruthy();
  expect(row('Dock')).toBeTruthy();
});

test('a signed-out answer says so and stops reloading', async () => {
  fakeClock();
  vi.mocked(api.fetchStations).mockResolvedValue({ ok: false, error: 'unauthorized', status: 401 });
  render(<Stations />);
  await tick(0);
  expect(screen.getByText(SIGNED_OUT_LINE)).toBeTruthy();
  const calls = vi.mocked(api.fetchStations).mock.calls.length;
  await tick(90_000);
  expect(api.fetchStations).toHaveBeenCalledTimes(calls);
});

test('an empty name is refused on the row and nothing is sent', async () => {
  render(<Stations />);
  await findRow('Dock');
  rename('Dock', '   ');
  const message = await within(row('Dock')).findByRole('alert');
  expect(message.textContent).toBe('Enter a name');
  expect(message.classList.contains('error-text')).toBe(true);
  expect(api.renameStation).not.toHaveBeenCalled();
});

test.each([
  ['Dock', 'STUDIO', 'Studio'],
  ['Studio', ' dock ', 'Dock'],
])('renaming %s to "%s" is refused naming the station that has it', async (from, to, holder) => {
  render(<Stations />);
  await findRow('Dock');
  rename(from, to);
  await waitFor(() => expect(row(from).querySelector('.error-text')?.textContent).toContain(holder));
  expect(api.renameStation).not.toHaveBeenCalled();
});

test('the same name sends nothing, and a case change of its own name is sent trimmed on Enter', async () => {
  renamed('s-dock', 'DOCK');
  render(<Stations />);
  await findRow('Dock');
  rename('Dock', ' Dock ');
  const input = field('Dock');
  fireEvent.input(input, { target: { value: ' DOCK ' } });
  input.focus();
  fireEvent.keyDown(input, { key: 'Enter' });
  await waitFor(() => expect(vi.mocked(api.renameStation).mock.calls).toEqual([['s-dock', 'DOCK']]));
});

test("a refused rename shows the server's error on the row and keeps what was typed", async () => {
  const error = 'another station in the group is already named Attic';
  vi.mocked(api.renameStation).mockResolvedValue({ ok: false, status: 409, error });
  render(<Stations />);
  await findRow('Dock');
  rename('Dock', 'Attic');
  expect(await within(row('Dock')).findByText(error)).toBeTruthy();
  expect(field('Dock').value).toBe('Attic');
});

test.each([
  ['Studio', 's-self'],
  ['Dock', 's-dock'],
])('renaming %s shows the new name before the reload answers', async (from, id) => {
  renamed(id, 'Attic');
  vi.mocked(api.fetchStations).mockResolvedValueOnce(view([station()])).mockImplementation(never);
  render(<Stations />);
  await findRow('Dock');
  rename(from, 'Attic');
  expect(await findRow('Attic')).toBeTruthy();
  expect(vi.mocked(api.renameStation).mock.calls).toEqual([[id, 'Attic']]);
  expect(api.fetchStations).toHaveBeenCalledTimes(2);
});

test('an answer that was on its way before a rename does not bring the old name back', async () => {
  fakeClock();
  renamed('s-dock', 'Attic');
  let answer!: (r: ReturnType<typeof view>) => void;
  vi.mocked(api.fetchStations)
    .mockResolvedValueOnce(view([station()]))
    .mockImplementationOnce(() => new Promise((resolve) => (answer = resolve)))
    .mockImplementation(never);
  render(<Stations />);
  await tick(0);
  await tick(31_000);
  rename('Dock', 'Attic');
  await tick(0);
  await act(async () => answer(view([station()])));
  expect(row('Attic')).toBeTruthy();
  expect(screen.queryByRole('listitem', { name: 'Dock' })).toBeNull();
});

test('Join stations is not offered once a station is paired', async () => {
  render(<Stations />);
  await findRow('Dock');
  expect(screen.queryByRole('button', { name: 'Join stations' })).toBeNull();
});

test('Join stations mints on press and shows the code and its countdown, never a pairing address or QR code', async () => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([]));
  vi.mocked(api.mintPairingCode).mockResolvedValue(ok({ code: 'abcdefgh', url: 'https://studio.tailnet.ts.net/pair?code=ABCD-EFGH', expires: ago(-5) }));
  render(<Stations />);
  const join = await screen.findByRole('button', { name: 'Join stations' });
  expect(api.mintPairingCode).not.toHaveBeenCalled();
  fireEvent.click(join);
  expect(await screen.findByText('ABCD-EFGH')).toBeTruthy();
  expect(text(document.body)).toContain('5:00');
  expect(screen.getByText('Enter it on a station already in the group: Settings → Stations → Add a station.')).toBeTruthy();
  expect(screen.getByRole('button', { name: 'New code' })).toBeTruthy();
  expect(text(document.body)).not.toContain('/pair');
  expect(screen.queryByRole('img', { name: /QR/ })).toBeNull();
});

test('an expired code is withdrawn and New code mints another', async () => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([]));
  vi.mocked(api.mintPairingCode)
    .mockResolvedValueOnce(ok({ code: 'ABCDEFGH', url: '', expires: ago(1) }))
    .mockResolvedValue(ok({ code: 'JKLMNPQR', url: '', expires: ago(-5) }));
  render(<Stations />);
  fireEvent.click(await screen.findByRole('button', { name: 'Join stations' }));
  await screen.findByRole('button', { name: 'New code' });
  expect(screen.queryByText('ABCD-EFGH')).toBeNull();
  await waitFor(() => expect(screen.getByRole('button', { name: 'New code' }).getAttribute('aria-busy')).not.toBe('true'));
  fireEvent.click(screen.getByRole('button', { name: 'New code' }));
  expect(await screen.findByText('JKLM-NPQR')).toBeTruthy();
});

const openAdd = async () => {
  fireEvent.click(await screen.findByRole('button', { name: 'Add a station' }));
  return within(await screen.findByRole('group', { name: 'Add a station' }));
};
type Panel = Awaited<ReturnType<typeof openAdd>>;
const input = (panel: Panel, name: string) => panel.getByRole('textbox', { name }) as HTMLInputElement;
const type = (panel: Panel, name: string, value: string) => fireEvent.input(input(panel, name), { target: { value } });
const submit = (panel: Panel) => fireEvent.click(panel.getByRole('button', { name: 'Add station' }));

test('the picker shows it is looking until the Macs arrive', async () => {
  vi.mocked(api.fetchDiscovered).mockImplementation(never);
  render(<Stations />);
  const panel = await openAdd();
  expect(panel.getByRole('status')).toBeTruthy();
});

test('picking a Mac fills its tailnet name, and a Mac that failed a check is disabled with its reason', async () => {
  const reason = 'Tailscale shows old-mini.tailnet.ts.net offline';
  vi.mocked(api.fetchDiscovered).mockResolvedValue(ok([mac('attic'), mac('old-mini', { ok: false, reason })]));
  render(<Stations />);
  const panel = await openAdd();
  const good = await panel.findByRole('button', { name: /attic/ });
  expect(text(good)).toContain('attic.tailnet.ts.net');
  expect((panel.getByRole('button', { name: /old-mini/ }) as HTMLButtonElement).disabled).toBe(true);
  expect(panel.getByText(reason)).toBeTruthy();
  fireEvent.click(good);
  await waitFor(() => expect(input(panel, 'Tailnet name').value).toBe('attic.tailnet.ts.net'));
});

test('with no Macs found the panel says so and a typed name with a code is sent, then it closes and reloads', async () => {
  vi.mocked(api.addStation).mockResolvedValue(ok({ station: { id: 's-attic', name: 'Attic' } }));
  render(<Stations />);
  const panel = await openAdd();
  expect(await panel.findByText(/no Macs/i)).toBeTruthy();
  const loads = vi.mocked(api.fetchStations).mock.calls.length;
  type(panel, 'Tailnet name', 'attic');
  type(panel, 'Code', 'ABCD-EFGH');
  submit(panel);
  await waitFor(() => expect(screen.queryByRole('group', { name: 'Add a station' })).toBeNull());
  expect(vi.mocked(api.addStation).mock.calls).toEqual([['attic', 'ABCD-EFGH']]);
  expect(vi.mocked(api.fetchStations).mock.calls.length).toBeGreaterThan(loads);
});

test('adding is busy while it runs, and its error stays in the panel with what was entered', async () => {
  let answer!: (r: api.Result<never>) => void;
  vi.mocked(api.addStation).mockImplementation(() => new Promise((resolve) => (answer = resolve)));
  render(<Stations />);
  const panel = await openAdd();
  type(panel, 'Tailnet name', 'attic');
  type(panel, 'Code', 'ABCD-EFGH');
  submit(panel);
  await waitFor(() => expect(panel.getByRole('button', { name: 'Add station' }).getAttribute('aria-busy')).toBe('true'));
  const error = 'attic.tailnet.ts.net refused: the code is wrong, used or expired';
  await act(async () => answer({ ok: false, status: 400, error }));
  expect(await panel.findByText(error)).toBeTruthy();
  expect(input(panel, 'Tailnet name').value).toBe('attic');
  expect(input(panel, 'Code').value).toBe('ABCD-EFGH');
});

const REASON = /Stations pair only over Tailscale\./;
const MISSING = 'A computer missing from this list may not be running Admiral with Tailscale mode on.';
const keyWarning = (name: string) => `The Tailscale key of ${name} expires on March 3, 2027.`;

test('a computer whose key will expire shows the warning and can still be picked', async () => {
  const warning = keyWarning('attic.tailnet.ts.net');
  vi.mocked(api.fetchDiscovered).mockResolvedValue(ok([mac('attic', { warning })]));
  render(<Stations />);
  const panel = await openAdd();
  expect(await panel.findByText(warning)).toBeTruthy();
  fireEvent.click(panel.getByRole('button', { name: /attic/ }));
  await waitFor(() => expect(input(panel, 'Tailnet name').value).toBe('attic.tailnet.ts.net'));
});

const addAttic = async (warnings?: string[]) => {
  vi.mocked(api.addStation).mockResolvedValue(ok({ station: { id: 's-attic', name: 'Attic' }, ...(warnings && { warnings }) }));
  const panel = await openAdd();
  type(panel, 'Tailnet name', 'attic');
  type(panel, 'Code', 'ABCD-EFGH');
  submit(panel);
  await waitFor(() => expect(screen.queryByRole('group', { name: 'Add a station' })).toBeNull());
};

test('the warnings of an add stay on the page after the panel closes, until Dismiss', async () => {
  const theirs = keyWarning('attic.tailnet.ts.net');
  const own = keyWarning('this Mac');
  render(<Stations />);
  await findRow('Dock');
  const loads = listLoads();
  await addAttic([theirs, own]);
  await waitFor(() => expect(listLoads()).toBeGreaterThan(loads));
  expect(screen.getByText(theirs)).toBeTruthy();
  expect(screen.getByText(own)).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
  await waitFor(() => expect(screen.queryByText(theirs)).toBeNull());
  expect(screen.queryByText(own)).toBeNull();
  expect(screen.queryByRole('button', { name: 'Dismiss' })).toBeNull();
});

test.each([
  ['with its own warning', [keyWarning('second')]],
  ['without warnings', undefined],
])('the next add, %s, replaces the warnings of the one before', async (_, next) => {
  const first = keyWarning('first');
  render(<Stations />);
  await addAttic([first]);
  await screen.findByText(first);
  await addAttic(next);
  await waitFor(() => expect(screen.queryByText(first)).toBeNull());
  if (next) expect(screen.getByText(next[0]!)).toBeTruthy();
  else expect(screen.queryByRole('button', { name: 'Dismiss' })).toBeNull();
});

test.each([
  ['some computers are found', [mac('attic')]],
  ['none are found', []],
])('Add a station says why a computer may be missing once %s', async (_, found) => {
  let answer!: (r: Awaited<ReturnType<typeof api.fetchDiscovered>>) => void;
  vi.mocked(api.fetchDiscovered).mockImplementation(() => new Promise((resolve) => (answer = resolve)));
  render(<Stations />);
  const panel = await openAdd();
  await waitFor(() => expect(api.fetchDiscovered).toHaveBeenCalled());
  expect(panel.queryByText(MISSING)).toBeNull();
  await act(async () => answer(ok(found)));
  expect(await panel.findByText(MISSING)).toBeTruthy();
});

test('with Tailscale mode off, Add a station offers only the way to Remote access', async () => {
  vi.mocked(api.fetchRemote).mockResolvedValue(remote(false));
  vi.mocked(api.fetchDiscovered).mockResolvedValue({ ok: false, status: 400, error: 'Tailscale mode is off' });
  render(<Stations />);
  const panel = await openAdd();
  const link = await panel.findByRole('link', { name: /Remote access/ });
  expect(link.getAttribute('href')).toMatch(/^\/app\/preferences\/admiral\/remote/);
  expect(panel.getByText(REASON)).toBeTruthy();
  expect(panel.queryByText('Tailscale mode is off')).toBeNull();
  expect(panel.queryByRole('textbox')).toBeNull();
  expect(panel.queryByRole('button', { name: 'Add station' })).toBeNull();
  fireEvent.click(panel.getByRole('button', { name: 'Cancel' }));
  expect(await screen.findByRole('button', { name: 'Add a station' })).toBeTruthy();
});

test('with Tailscale mode off, Join stations is replaced by the way to Remote access', async () => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([]));
  vi.mocked(api.fetchRemote).mockResolvedValue(remote(false));
  render(<Stations />);
  expect(await screen.findByRole('link', { name: /Remote access/ })).toBeTruthy();
  expect(screen.getByText(REASON)).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Join stations' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Add a station' })).toBeNull();
});

test('Join stations waits for Remote access to answer before offering anything', async () => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([]));
  let answer!: (r: ReturnType<typeof remote>) => void;
  vi.mocked(api.fetchRemote).mockImplementation(() => new Promise((resolve) => (answer = resolve)));
  render(<Stations />);
  await findRow('Studio');
  expect(screen.queryByRole('button', { name: 'Join stations' })).toBeNull();
  expect(screen.queryByRole('link', { name: /Remote access/ })).toBeNull();
  await act(async () => answer(remote(false)));
  expect(await screen.findByRole('link', { name: /Remote access/ })).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Join stations' })).toBeNull();
});

test('Join stations is offered when Remote access cannot be read', async () => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([]));
  vi.mocked(api.fetchRemote).mockResolvedValue({ ok: false, status: 500, error: 'boom' });
  render(<Stations />);
  expect(await screen.findByRole('button', { name: 'Join stations' })).toBeTruthy();
});

test('a refused discovery points to Remote access before the Tailscale mode is known', async () => {
  vi.mocked(api.fetchRemote).mockImplementation(never);
  const error = 'stations pair only over Tailscale; turn Tailscale mode on first';
  vi.mocked(api.fetchDiscovered).mockResolvedValue({ ok: false, status: 400, error });
  render(<Stations />);
  const panel = await openAdd();
  expect(await panel.findByRole('link', { name: /Remote access/ })).toBeTruthy();
  expect(document.body.textContent?.match(/stations pair only over Tailscale/gi)).toHaveLength(1);
  expect(panel.queryByText(MISSING)).toBeNull();
});

test('a discovery answer that arrives after the panel is closed is dropped', async () => {
  let answer!: (r: api.Result<never>) => void;
  vi.mocked(api.fetchDiscovered).mockImplementation(() => new Promise((resolve) => (answer = resolve)));
  render(<Stations />);
  const panel = await openAdd();
  await waitFor(() => expect(api.fetchDiscovered).toHaveBeenCalled());
  fireEvent.click(panel.getByRole('button', { name: 'Cancel' }));
  await screen.findByRole('button', { name: 'Add a station' });
  await act(async () => answer({ ok: false, status: 401, error: 'unauthorized' }));
  expect(screen.queryByText(SIGNED_OUT_LINE)).toBeNull();
});

const figure = (station: string, name: string) => within(row(station)).getByRole('group', { name });
const wantFigure = (station: string, name: string, value: string) => expect((figure(station, name).textContent ?? '').replace(name, '').trim()).toBe(value);
const wantDashes = (station: string) => {
  for (const name of ['CPU', 'RAM', 'SSD']) wantFigure(station, name, '—');
};

test("every row shows its station's figures, this Mac's from its own route and the others' by relay", async () => {
  loads = { [OWN]: [200, figures(11)], [DOCK]: [200, figures(22)] };
  render(<Stations />);
  await findRow('Dock');
  await waitFor(() => wantFigure('Studio', 'CPU', '11%'));
  await waitFor(() => wantFigure('Dock', 'CPU', '22%'));
  wantFigure('Dock', 'RAM', '50%');
  wantFigure('Dock', 'SSD', '40%');
  expect(asked).not.toContain('/stations/s-self/load');
});

test('the figures refresh every 5 seconds while the list keeps its 30 second reload', async () => {
  fakeClock();
  render(<Stations />);
  await tick(0);
  expect([times(OWN), times(DOCK)]).toEqual([1, 1]);
  loads = { [OWN]: [200, figures(33)], [DOCK]: [200, figures(44)] };
  await tick(4_900);
  expect([times(OWN), times(DOCK)]).toEqual([1, 1]);
  await tick(200);
  expect([times(OWN), times(DOCK)]).toEqual([2, 2]);
  wantFigure('Studio', 'CPU', '33%');
  wantFigure('Dock', 'CPU', '44%');
  expect(api.fetchStations).toHaveBeenCalledTimes(1);
});

test('a station listed without the load capability is asked for none until the list says otherwise', async () => {
  fakeClock();
  vi.mocked(api.fetchStations)
    .mockResolvedValueOnce(view([station({ missing: ['station-load'] })]))
    .mockResolvedValue(view([station()]));
  render(<Stations />);
  await tick(0);
  await tick(20_000);
  wantDashes('Dock');
  expect(within(row('Dock')).getByText('update to show load')).toBeTruthy();
  expect(times(DOCK)).toBe(0);
  await tick(11_000);
  await tick(5_000);
  expect(times(DOCK)).toBeGreaterThan(0);
  wantFigure('Dock', 'CPU', '1%');
});

test.each([
  ['Dock', DOCK],
  ['Studio', OWN],
])('%s answering 501 shows the update hint and is not asked again', async (name, path) => {
  fakeClock();
  loads = { [path]: [501, { error: 'no load here', missing: ['station-load'] }] };
  render(<Stations />);
  await tick(0);
  await tick(20_000);
  wantDashes(name);
  expect(within(row(name)).getByText('update to show load')).toBeTruthy();
  expect(times(path)).toBe(1);
});

test('an offline station shows dashes alone and is not asked', async () => {
  fakeClock();
  vi.mocked(api.fetchStations).mockResolvedValue(view([station({ online: false, lastSeen: ago(3) })]));
  render(<Stations />);
  await tick(0);
  await tick(11_000);
  wantDashes('Dock');
  expect(within(row('Dock')).queryByText('update to show load')).toBeNull();
  expect(times(DOCK)).toBe(0);
  expect(times(OWN)).toBeGreaterThan(1);
});

test.each([502, 503])('a relay answering %d shows dashes alone', async (status) => {
  loads = { [DOCK]: [status, { error: 'the station is unreachable' }] };
  render(<Stations />);
  await findRow('Dock');
  await waitFor(() => wantDashes('Dock'));
  expect(text(row('Dock'))).not.toMatch(/unreachable|update to show load/);
});

const HOME = { station: 's-self', fleet: 'home' };
const WORK = { station: 's-dock', fleet: 'work' };
const link = (fleets: Fleets = [HOME, WORK], id = 'l-1'): Link => ({ id, fleets });
const two = { ...self, fleets: [...self.fleets, { key: 'lab', name: 'Lab' }] };
const attic = station({ id: 's-attic', name: 'Attic', node: 'attic.tailnet.ts.net', fleets: [{ key: 'ops', name: 'Ops' }] });

const serve = (links: Link[], stations = [station()], me = self) => vi.mocked(api.fetchStations).mockResolvedValue(view(stations, me, links));
const linkList = () => screen.findByRole('list', { name: /linked fleets/i });
const linkRows = async () => {
  const list = await linkList();
  return within(list).getAllByRole('listitem').filter((li) => li.parentElement === list);
};
const linkRow = async () => (await linkRows())[0]!;
const button = (el: HTMLElement, name: RegExp) => within(el).getByRole('button', { name }) as HTMLButtonElement;
const press = (el: HTMLElement, name: RegExp) => fireEvent.click(button(el, name));
const openLink = async () => {
  fireEvent.click(await screen.findByRole('button', { name: 'Link fleets' }));
  return screen.findByRole('group', { name: /link fleets/i });
};
const openChange = async () => {
  press(await linkRow(), /^change/i);
  return screen.findByRole('group', { name: /link fleets|change link/i });
};
const panelGone = () => waitFor(() => expect(screen.queryByRole('group', { name: /link fleets|change link/i })).toBeNull());
const choices = (panel: HTMLElement, name: string) => within(panel).getByRole('group', { name });
const choice = (panel: HTMLElement, from: string, fleet: RegExp) => button(choices(panel, from), fleet);
const pick = (panel: HTMLElement, from: string, fleet: RegExp) => fireEvent.click(choice(panel, from, fleet));
const pressed = (panel: HTMLElement, from: string, fleet: RegExp) => choice(panel, from, fleet).getAttribute('aria-pressed');
const saveOffered = (panel: HTMLElement) => {
  const save = within(panel).queryByRole('button', { name: /^save/i }) as HTMLButtonElement | null;
  return save !== null && !save.disabled;
};
const pickTwo = (panel: HTMLElement) => {
  pick(panel, 'Studio', /^Homeport/);
  pick(panel, 'Dock', /^Work Fleet/);
};
const sent = (fleets: Fleets) => {
  expect(fleets).toHaveLength(2);
  expect(fleets).toEqual(expect.arrayContaining([HOME, WORK]));
};
const follows = (earlier: Node, later: Node) => !!(earlier.compareDocumentPosition(later) & Node.DOCUMENT_POSITION_FOLLOWING);
const listLoads = () => vi.mocked(api.fetchStations).mock.calls.length;

test('below the stations, each link is a row naming every fleet by station name and fleet name', async () => {
  serve([link(), link([{ station: 's-self', fleet: 'lab' }, { station: 's-attic', fleet: 'ops' }], 'l-2')], [station(), attic], two);
  render(<Stations />);
  const [first, second, ...rest] = await linkRows();
  expect(rest).toHaveLength(0);
  for (const part of ['Studio', 'Homeport', 'Dock', 'Work Fleet']) expect(text(first!)).toContain(part);
  for (const part of ['Studio', 'Lab', 'Attic', 'Ops']) expect(text(second!)).toContain(part);
  expect(text(first!)).not.toContain('This Mac');
  expect(follows(screen.getByRole('list', { name: 'Stations' }), await linkList())).toBe(true);
});

test.each([
  ['a fleet its station has not reported by its key', { station: 's-dock', fleet: 'k-old' }, ['Dock', 'k-old']],
  ['an unlisted station by its id and the fleet key', { station: 's-gone', fleet: 'k-ops' }, ['s-gone', 'k-ops']],
])('a link row names %s', async (_, other, parts) => {
  serve([link([HOME, other])]);
  render(<Stations />);
  const r = await linkRow();
  for (const part of parts) expect(text(r)).toContain(part);
});

test('with no links, the section says there are none and offers Link fleets', async () => {
  render(<Stations />);
  expect(await screen.findByRole('button', { name: 'Link fleets' })).toBeTruthy();
  expect(screen.getByText('Linked fleets')).toBeTruthy();
  expect(text(document.body)).toMatch(/no (fleets are linked|linked fleets|links)|nothing is linked/i);
});

test('with no paired station, the section says to pair one first and offers no Link fleets', async () => {
  serve([], []);
  render(<Stations />);
  await findRow('Studio');
  expect(await screen.findByText(/pair a station/i)).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Link fleets' })).toBeNull();
});

test('station and fleet names holding markup show as text in the list and the panel', async () => {
  const name = '<img src=x> Dock';
  const fleet = '**Ops** <img src=y>';
  serve([link()], [station({ name, fleets: [{ key: 'work', name: fleet }] })]);
  render(<Stations />);
  const r = await linkRow();
  expect(text(r)).toContain(name);
  expect(text(r)).toContain(fleet);
  expect(r.querySelector('img')).toBeNull();
  const panel = await openChange();
  expect(text(choices(panel, name))).toContain(fleet);
  expect(panel.querySelector('img')).toBeNull();
});

test('the panel holds one choice per station, and Save is offered only with two or more stations chosen', async () => {
  serve([], [station()], two);
  render(<Stations />);
  const panel = await openLink();
  expect(pressed(panel, 'Studio', /^none/i)).toBe('true');
  expect(saveOffered(panel)).toBe(false);
  pick(panel, 'Studio', /^Homeport/);
  pick(panel, 'Studio', /^Lab/);
  expect(pressed(panel, 'Studio', /^Homeport/)).toBe('false');
  expect(pressed(panel, 'Studio', /^Lab/)).toBe('true');
  expect(saveOffered(panel)).toBe(false);
  pick(panel, 'Dock', /^Work Fleet/);
  expect(saveOffered(panel)).toBe(true);
  pick(panel, 'Dock', /^none/i);
  expect(saveOffered(panel)).toBe(false);
});

test('a fleet already in another link is disabled and noted as linked', async () => {
  serve([link()], [station(), attic], two);
  render(<Stations />);
  const panel = await openLink();
  expect(choice(panel, 'Studio', /^Homeport/).disabled).toBe(true);
  expect(choice(panel, 'Dock', /^Work Fleet/).disabled).toBe(true);
  expect(text(choices(panel, 'Dock'))).toMatch(/linked/i);
  expect(choice(panel, 'Studio', /^Lab/).disabled).toBe(false);
  expect(text(choices(panel, 'Attic'))).not.toMatch(/linked/i);
});

test('a station that has reported no fleets offers none and says they are not known yet', async () => {
  serve([], [station({ fleets: [] })]);
  render(<Stations />);
  const dock = choices(await openLink(), 'Dock');
  expect(text(dock)).toMatch(/(n['’]t|not)( yet)? known|unknown/i);
  expect(within(dock).queryAllByRole('button').filter((b) => !/^none/i.test(text(b)))).toHaveLength(0);
});

test('Save links the chosen fleets, closes the panel and reloads the list', async () => {
  vi.mocked(api.linkFleets).mockResolvedValue(ok(link()));
  vi.mocked(api.fetchStations).mockResolvedValueOnce(view([station()])).mockResolvedValue(view([station()], self, [link()]));
  render(<Stations />);
  const panel = await openLink();
  pickTwo(panel);
  press(panel, /^save/i);
  await panelGone();
  expect(vi.mocked(api.linkFleets).mock.calls).toHaveLength(1);
  sent(vi.mocked(api.linkFleets).mock.calls[0]![0]);
  expect(text(await linkRow())).toContain('Work Fleet');
});

test.each([
  [400, 'a link needs at least two fleets'],
  [404, 'that station has no such fleet'],
  [409, 'a fleet is already in another link'],
  [undefined, 'Load failed'],
])('a link refused with status %s keeps the panel, its choices and the message', async (status, error) => {
  vi.mocked(api.linkFleets).mockResolvedValue({ ok: false, error, ...(status && { status }) });
  render(<Stations />);
  const panel = await openLink();
  pickTwo(panel);
  press(panel, /^save/i);
  expect(await within(panel).findByText(error)).toBeTruthy();
  const still = screen.getByRole('group', { name: /link fleets/i });
  expect(pressed(still, 'Studio', /^Homeport/)).toBe('true');
  expect(pressed(still, 'Dock', /^Work Fleet/)).toBe('true');
});

test.each(['link', 'change'])('a 500 on %s closes the panel, reloads and shows the message under Linked fleets', async (how) => {
  const error = 'saved here, but could not queue the news for the group';
  const refused = { ok: false as const, status: 500, error };
  vi.mocked(api.linkFleets).mockResolvedValue(refused);
  vi.mocked(api.changeLink).mockResolvedValue(refused);
  if (how === 'change') serve([link()]);
  render(<Stations />);
  const panel = how === 'link' ? await openLink() : await openChange();
  if (how === 'link') pickTwo(panel);
  const before = listLoads();
  serve([link()]);
  press(panel, /^save/i);
  await panelGone();
  const message = await screen.findByText(error);
  expect(follows(screen.getByText('Linked fleets'), message)).toBe(true);
  await waitFor(() => expect(listLoads()).toBeGreaterThan(before));
  expect(text(await linkRow())).toContain('Work Fleet');
});

test('Cancel closes the panel and sends nothing', async () => {
  render(<Stations />);
  const panel = await openLink();
  pickTwo(panel);
  press(panel, /^cancel$/i);
  await panelGone();
  expect(api.linkFleets).not.toHaveBeenCalled();
});

test('Change opens the panel with the link’s fleets, and Save sends the new ones and reloads', async () => {
  serve([link()], [station()], two);
  vi.mocked(api.changeLink).mockResolvedValue(ok(link()));
  render(<Stations />);
  const panel = await openChange();
  expect(pressed(panel, 'Studio', /^Homeport/)).toBe('true');
  expect(pressed(panel, 'Dock', /^Work Fleet/)).toBe('true');
  expect(choice(panel, 'Studio', /^Homeport/).disabled).toBe(false);
  expect(choice(panel, 'Dock', /^Work Fleet/).disabled).toBe(false);
  pick(panel, 'Studio', /^Lab/);
  const before = listLoads();
  press(panel, /^save/i);
  await panelGone();
  const [id, fleets] = vi.mocked(api.changeLink).mock.calls[0]!;
  expect(id).toBe('l-1');
  expect(fleets).toHaveLength(2);
  expect(fleets).toEqual(expect.arrayContaining([{ station: 's-self', fleet: 'lab' }, WORK]));
  expect(api.linkFleets).not.toHaveBeenCalled();
  await waitFor(() => expect(listLoads()).toBeGreaterThan(before));
});

test('Change shows an unlisted station’s fleet as fixed and sends it back unchanged', async () => {
  const gone = { station: 's-gone', fleet: 'k-ops' };
  serve([link([HOME, WORK, gone])]);
  vi.mocked(api.changeLink).mockResolvedValue(ok(link()));
  render(<Stations />);
  const panel = await openChange();
  expect(text(panel)).toContain('s-gone');
  expect(text(panel)).toContain('k-ops');
  const buttons = within(panel).getAllByRole('button') as HTMLButtonElement[];
  expect(buttons.filter((b) => !b.disabled && /k-ops/.test(text(b)))).toHaveLength(0);
  expect(buttons.filter((b) => !b.disabled && /^none/i.test(text(b)))).toHaveLength(2);
  press(panel, /^save/i);
  await panelGone();
  const [, fleets] = vi.mocked(api.changeLink).mock.calls[0]!;
  expect(fleets).toHaveLength(3);
  expect(fleets).toEqual(expect.arrayContaining([HOME, WORK, gone]));
});

test('a refused change keeps the panel open with the message', async () => {
  serve([link()]);
  const error = 'no link has that id';
  vi.mocked(api.changeLink).mockResolvedValue({ ok: false, status: 404, error });
  render(<Stations />);
  const panel = await openChange();
  press(panel, /^save/i);
  expect(await within(panel).findByText(error)).toBeTruthy();
  expect(pressed(panel, 'Dock', /^Work Fleet/)).toBe('true');
});

// The row's own Unlink may stay beside the confirming button, which then comes last.
const confirmUnlink = (r: HTMLElement) => fireEvent.click(within(r).queryByRole('button', { name: /confirm/i }) ?? within(r).getAllByRole('button', { name: /unlink/i }).at(-1)!);

test('Unlink asks on the row first, then sends and reloads', async () => {
  const native = vi.fn(() => true);
  vi.stubGlobal('confirm', native);
  vi.mocked(api.fetchStations).mockResolvedValueOnce(view([station()], self, [link()])).mockResolvedValue(view([station()]));
  vi.mocked(api.unlink).mockResolvedValue(ok(null as never));
  render(<Stations />);
  const r = await linkRow();
  press(r, /^unlink/i);
  await waitFor(() => expect(text(r)).toMatch(/new launch/i));
  expect(text(r)).toMatch(/already|running/i);
  expect(api.unlink).not.toHaveBeenCalled();
  confirmUnlink(r);
  await waitFor(() => expect(screen.queryAllByRole('button', { name: /unlink/i })).toHaveLength(0));
  expect(vi.mocked(api.unlink).mock.calls).toEqual([['l-1']]);
  expect(native).not.toHaveBeenCalled();
});

test('a refused unlink shows its message on the row', async () => {
  serve([link()]);
  const error = 'no link has that id';
  vi.mocked(api.unlink).mockResolvedValue({ ok: false, status: 404, error });
  render(<Stations />);
  const r = await linkRow();
  press(r, /^unlink/i);
  await waitFor(() => expect(text(r)).toMatch(/new launch/i));
  confirmUnlink(r);
  expect(await within(r).findByText(error)).toBeTruthy();
});

test('a rename keeps the linked fleets, under the new name, before the reload answers', async () => {
  renamed('s-dock', 'Cellar');
  vi.mocked(api.fetchStations).mockResolvedValueOnce(view([station()], self, [link()])).mockImplementation(never);
  render(<Stations />);
  await linkRow();
  rename('Dock', 'Cellar');
  await findRow('Cellar');
  expect(text(await linkRow())).toContain('Cellar');
});

test('linked fleets are never described as one fleet', async () => {
  serve([link()], [station()], two);
  render(<Stations />);
  const r = await linkRow();
  const forbidden = /same fleet|merg|shared fleet|alias/i;
  const panel = await openLink();
  expect(text(document.body)).not.toMatch(forbidden);
  press(panel, /^cancel$/i);
  await panelGone();
  press(r, /^unlink/i);
  await waitFor(() => expect(text(r)).toMatch(/new launch/i));
  expect(text(document.body)).not.toMatch(forbidden);
});

test('Change shows a listed station’s unreported fleet as a pressed choice that None takes out', async () => {
  const ops = { station: 's-attic', fleet: 'ops' };
  serve([link([HOME, { station: 's-dock', fleet: 'k-old' }, ops])], [station(), attic]);
  vi.mocked(api.changeLink).mockResolvedValue(ok(link()));
  render(<Stations />);
  const panel = await openChange();
  expect(pressed(panel, 'Dock', /^k-old/)).toBe('true');
  pick(panel, 'Dock', /^none/i);
  press(panel, /^save/i);
  await panelGone();
  const [, fleets] = vi.mocked(api.changeLink).mock.calls[0]!;
  expect(fleets).toHaveLength(2);
  expect(fleets).toEqual(expect.arrayContaining([HOME, ops]));
});

test('with no paired station, links left over can be unlinked but not made or changed', async () => {
  serve([link()], []);
  render(<Stations />);
  const r = await linkRow();
  expect(button(r, /^unlink/i)).toBeTruthy();
  expect(within(r).queryByRole('button', { name: /^change/i })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Link fleets' })).toBeNull();
  expect(screen.getByText(/pair a station/i)).toBeTruthy();
});

test('a 500 on unlink reloads and shows the message under Linked fleets', async () => {
  const error = 'saved here, but could not queue the news for the group';
  vi.mocked(api.fetchStations).mockResolvedValueOnce(view([station()], self, [link()])).mockResolvedValue(view([station()]));
  vi.mocked(api.unlink).mockResolvedValue({ ok: false, status: 500, error });
  render(<Stations />);
  const r = await linkRow();
  press(r, /^unlink/i);
  await waitFor(() => expect(text(r)).toMatch(/new launch/i));
  confirmUnlink(r);
  await waitFor(() => expect(screen.queryAllByRole('button', { name: /unlink/i })).toHaveLength(0));
  expect(follows(screen.getByText('Linked fleets'), screen.getByText(error))).toBe(true);
});

test('Change offers no fleet that another link holds, only its own', async () => {
  const ops = { station: 's-attic', fleet: 'ops' };
  const lab = { station: 's-self', fleet: 'lab' };
  serve([link(), link([lab, ops], 'l-2')], [station(), attic], two);
  render(<Stations />);
  const panel = await openChange();
  expect(choice(panel, 'Studio', /^Lab/).disabled).toBe(true);
  expect(choice(panel, 'Attic', /^Ops/).disabled).toBe(true);
  expect(text(choices(panel, 'Attic'))).toMatch(/linked/i);
  expect(choice(panel, 'Studio', /^Homeport/).disabled).toBe(false);
  expect(choice(panel, 'Dock', /^Work Fleet/).disabled).toBe(false);
});

test('a chosen fleet its station stops reporting stays pressed, named by its key', async () => {
  fakeClock();
  render(<Stations />);
  await tick(0);
  fireEvent.click(screen.getByRole('button', { name: 'Link fleets' }));
  await tick(0);
  const panel = screen.getByRole('group', { name: 'Link fleets' });
  pickTwo(panel);
  serve([], [station({ fleets: [] })]);
  await tick(31_000);
  expect(pressed(panel, 'Dock', /^work$/)).toBe('true');
});

test('a reload keeps what was picked in the open panel', async () => {
  fakeClock();
  render(<Stations />);
  await tick(0);
  fireEvent.click(screen.getByRole('button', { name: 'Link fleets' }));
  await tick(0);
  const panel = screen.getByRole('group', { name: 'Link fleets' });
  pickTwo(panel);
  const before = listLoads();
  await tick(31_000);
  expect(listLoads()).toBeGreaterThan(before);
  expect(pressed(panel, 'Studio', /^Homeport/)).toBe('true');
  expect(pressed(panel, 'Dock', /^Work Fleet/)).toBe('true');
});

const NO_HOME = "No home station is set, so each hand launch runs on the station it's opened on.";
const ALL = ['Studio', 'Dock', 'Attic'];
const seedHome = (id: string) => act(() => setFleetsView(config(id)));
const saved = (id: string) => ok(config(id));
const makeButton = (name: string) => within(row(name)).queryByRole('button', { name: 'Make home station' });
const homeSelect = () => screen.getByRole('combobox', { name: 'Home station' }) as HTMLSelectElement;
const findHomeSelect = () => screen.findByRole('combobox', { name: 'Home station' }) as Promise<HTMLSelectElement>;
const homeSetting = () => within(homeSelect().closest<HTMLElement>('.set')!);
const choose = (value: string) => fireEvent.change(homeSelect(), { target: { value } });
const options = () => Array.from(homeSelect().options).map((o) => [o.value, o.textContent]);

// The marker is on `name`'s row and nowhere else, and every other row offers the button instead.
const wantHome = (name: string | null) => {
  expect(screen.queryAllByText('Home')).toHaveLength(name ? 1 : 0);
  if (name) expect(within(row(name)).getByText('Home')).toBeTruthy();
  for (const n of ALL) expect([n, makeButton(n) !== null]).toEqual([n, n !== name]);
};

const renderHome = async (home: string, stations = [station(), attic]) => {
  seedHome(home);
  vi.mocked(api.fetchStations).mockResolvedValue(view(stations));
  render(<Stations />);
  await findRow('Studio');
};

test.each([
  ['s-dock', 'Dock'],
  ['s-self', 'Studio'],
  ['', null],
  ['s-gone', null],
])('with the home station "%s", the marker is on %s and every other row offers Make home station', async (id, name) => {
  await renderHome(id);
  wantHome(name);
});

test('the home row of this Mac is marked both This Mac and Home', async () => {
  await renderHome('s-self');
  expect(within(row('Studio')).getByText('This Mac')).toBeTruthy();
  expect(within(row('Studio')).getByText('Home')).toBeTruthy();
});

test('Make home station sends the row’s id once and moves the marker before the list reloads', async () => {
  vi.mocked(api.saveHomeStation).mockResolvedValue(saved('s-attic'));
  seedHome('s-dock');
  vi.mocked(api.fetchStations).mockResolvedValueOnce(view([station(), attic])).mockImplementation(never);
  render(<Stations />);
  await findRow('Attic');
  press(row('Attic'), /^make home station$/i);
  await waitFor(() => wantHome('Attic'));
  expect(homeSelect().value).toBe('s-attic');
  expect(vi.mocked(api.saveHomeStation).mock.calls).toEqual([['s-attic']]);
});

test('a second tap on Make home station while the save is on its way sends nothing', async () => {
  vi.mocked(api.saveHomeStation).mockImplementation(never);
  await renderHome('');
  press(row('Dock'), /^make home station$/i);
  press(row('Dock'), /^make home station$/i);
  expect(vi.mocked(api.saveHomeStation).mock.calls).toEqual([['s-dock']]);
});

test("a refused Make home station shows the server's error on the row and leaves the marker", async () => {
  const error = 'no such station';
  vi.mocked(api.saveHomeStation).mockResolvedValue({ ok: false, status: 422, error });
  await renderHome('s-self');
  press(row('Dock'), /^make home station$/i);
  const alert = await within(row('Dock')).findByRole('alert');
  expect(alert.textContent).toBe(error);
  expect(alert.classList.contains('error-text')).toBe(true);
  wantHome('Studio');
  expect(homeSelect().value).toBe('s-self');
});

test('an offline station can be made home', async () => {
  vi.mocked(api.saveHomeStation).mockResolvedValue(saved('s-dock'));
  await renderHome('', [station({ online: false, lastSeen: ago(3) }), attic]);
  press(row('Dock'), /^make home station$/i);
  await waitFor(() => wantHome('Dock'));
  expect(vi.mocked(api.saveHomeStation).mock.calls).toEqual([['s-dock']]);
});

test.each(['', 's-self', 's-attic'])('the Home station select lists None, This Mac and each paired station, on the stored value "%s"', async (id) => {
  await renderHome(id);
  expect(options()).toEqual([
    ['', 'None'],
    ['s-self', 'This Mac'],
    ['s-dock', 'Dock'],
    ['s-attic', 'Attic'],
  ]);
  expect(homeSelect().value).toBe(id);
});

test.each([
  ['', 's-dock', 'Dock'],
  ['s-dock', 's-self', 'Studio'],
  ['s-dock', '', null],
])('choosing in the select, from "%s" to "%s", saves at once and the marker follows', async (from, to, name) => {
  vi.mocked(api.saveHomeStation).mockResolvedValue(saved(to));
  await renderHome(from);
  choose(to);
  await waitFor(() => wantHome(name));
  expect(homeSelect().value).toBe(to);
  expect(screen.queryByText(NO_HOME) !== null).toBe(to === '');
  expect(vi.mocked(api.saveHomeStation).mock.calls).toEqual([[to]]);
});

test.each([
  ['Make home station', () => press(row('Dock'), /^make home station$/i), '', 's-attic', 'Attic'],
  ['the select', () => choose('s-dock'), '', 's-attic', 'Attic'],
  ['the select, answering the id already stored,', () => choose('s-attic'), 's-dock', 's-dock', 'Dock'],
])('after a save from %s the marker follows the answer, not the station chosen', async (_how, pick, from, answer, name) => {
  vi.mocked(api.saveHomeStation).mockResolvedValue(saved(answer));
  await renderHome(from);
  pick();
  await waitFor(() => {
    wantHome(name);
    expect(homeSelect().value).toBe(answer);
  });
});

test('the select is disabled while its save is on its way, and a second change sends nothing', async () => {
  vi.mocked(api.saveHomeStation).mockImplementation(never);
  await renderHome('');
  choose('s-dock');
  expect(homeSelect().disabled).toBe(true);
  choose('s-attic');
  expect(vi.mocked(api.saveHomeStation).mock.calls).toEqual([['s-dock']]);
});

test('a refused choice shows the error under the select, which returns to the stored value', async () => {
  const error = 'no such station';
  vi.mocked(api.saveHomeStation).mockResolvedValue({ ok: false, status: 422, error });
  await renderHome('s-dock');
  choose('s-attic');
  const alert = await homeSetting().findByRole('alert');
  expect(alert.textContent?.trim()).toBe(error);
  expect(homeSelect().value).toBe('s-dock');
  expect(homeSetting().queryByRole('button', { name: 'Reload' })).toBeNull();
  wantHome('Dock');
});

test('a 409 says nothing was saved, and Reload reads the config again', async () => {
  vi.mocked(api.saveHomeStation).mockResolvedValue({ ok: false, status: 409, error: 'config.json is invalid' });
  vi.mocked(api.fetchFleetsView).mockResolvedValue(config('s-attic'));
  await renderHome('s-dock');
  choose('s-self');
  const alert = await homeSetting().findByRole('alert');
  expect(alert.textContent).toContain('The config file changed or is invalid, so nothing was saved.');
  expect(homeSelect().value).toBe('s-dock');
  expect(api.fetchFleetsView).not.toHaveBeenCalled();
  fireEvent.click(homeSetting().getByRole('button', { name: 'Reload' }));
  await waitFor(() => wantHome('Attic'));
  expect(homeSelect().value).toBe('s-attic');
  expect(api.fetchFleetsView).toHaveBeenCalledTimes(1);
});

test('only an unset home station says where hand launches run', async () => {
  await renderHome('');
  expect(screen.getByText(NO_HOME)).toBeTruthy();
  seedHome('s-dock');
  expect(screen.queryByText(NO_HOME)).toBeNull();
});

test('a stored id no listed station has stays visible as the selected option', async () => {
  await renderHome('s-gone');
  expect(homeSelect().value).toBe('s-gone');
  expect(homeSelect().selectedOptions[0]!.textContent).toContain('s-gone');
  expect(screen.queryByText(NO_HOME)).toBeNull();
});

test('a home station changed from outside the page moves the marker and the select', async () => {
  await renderHome('s-dock');
  seedHome('s-attic');
  wantHome('Attic');
  expect(homeSelect().value).toBe('s-attic');
  expect(api.saveHomeStation).not.toHaveBeenCalled();
});

test('the Home station row waits for the stations list', async () => {
  let answer!: (r: ReturnType<typeof view>) => void;
  vi.mocked(api.fetchStations).mockImplementation(() => new Promise((resolve) => (answer = resolve)));
  render(<Stations />);
  expect(screen.queryByRole('combobox', { name: 'Home station' })).toBeNull();
  expect(screen.queryByText(NO_HOME)).toBeNull();
  await act(async () => answer(view([station()])));
  expect(await findHomeSelect()).toBeTruthy();
});

test('a failed stations list shows no Home station row until a reload succeeds', async () => {
  fakeClock();
  vi.mocked(api.fetchStations)
    .mockResolvedValueOnce({ ok: false, error: 'Admiral did not answer' })
    .mockResolvedValue(view([station()]));
  render(<Stations />);
  await tick(0);
  expect(screen.getByText('Admiral did not answer')).toBeTruthy();
  expect(screen.queryByRole('combobox', { name: 'Home station' })).toBeNull();
  expect(screen.queryByText(NO_HOME)).toBeNull();
  await tick(31_000);
  expect(homeSelect()).toBeTruthy();
});

test('a station name holding markup shows as text on its row and in the select', async () => {
  const name = '<img src=x> **Dock**';
  await renderHome('s-dock', [station({ name })]);
  expect(within(row(name)).getByText('Home')).toBeTruthy();
  expect((row(name).querySelector('input') as HTMLInputElement).value).toBe(name);
  expect(options()).toContainEqual(['s-dock', name]);
  expect(document.querySelector('img[src="x"]')).toBeNull();
});

test('on Linux the station is This computer, the add panel looks for computers and asks for a code from that computer', async () => {
  setPlatform('linux');
  vi.mocked(api.fetchDiscovered).mockResolvedValue(ok([]));
  render(<Stations />);
  const me = await findRow('Studio');
  expect(text(me)).toContain('This computer');
  expect(text(me)).not.toContain('Mac');
  const panel = await openAdd();
  await waitFor(() => expect(panel.getByText(/No computers were found/)).toBeTruthy());
  expect(input(panel, 'Code').getAttribute('placeholder')).toBe('Code from that computer');
  expect(document.body.textContent).not.toMatch(/Mac/);
});

test('on a Mac the add panel keeps its Mac words', async () => {
  vi.mocked(api.fetchDiscovered).mockResolvedValue(ok([]));
  render(<Stations />);
  const panel = await openAdd();
  await waitFor(() => expect(panel.getByText(/No Macs were found/)).toBeTruthy());
  expect(input(panel, 'Code').getAttribute('placeholder')).toBe('Code from that Mac');
});

const counts = (over: { name?: string; ships?: number; moored?: number; keeps_running_on?: string; known?: 'live' | 'last_known' | 'none' } = {}) => ({
  name: 'Dock',
  ships: 12,
  moored: 3,
  keeps_running_on: 'MacBook Pro',
  known: 'live',
  ...over,
});
const tapIn = (el: HTMLElement, name: string) => fireEvent.click(within(el).getByRole('button', { name }));
const confirmation = () => screen.getByRole('dialog');
// The one button beside Cancel, whatever it is called.
const confirm = () => {
  const others = within(confirmation())
    .getAllByRole('button')
    .filter((b) => text(b) !== 'Cancel');
  expect(others).toHaveLength(1);
  fireEvent.click(others[0]!);
};
const asks = (words: string) => waitFor(() => expect(text(confirmation())).toContain(words));

test('every other station has Remove, offline and home ones included, and this computer has Leave group instead', async () => {
  setFleetsView(config('s-mini'));
  vi.mocked(api.fetchStations).mockResolvedValue(view([station({ online: false }), station({ id: 's-mini', name: 'Mini' })]));
  render(<Stations />);
  await findRow('Dock');
  expect(within(row('Dock')).getByRole('button', { name: 'Remove' })).toBeTruthy();
  expect(within(row('Mini')).getByRole('button', { name: 'Remove' })).toBeTruthy();
  expect(within(row('Studio')).getByRole('button', { name: 'Leave group' })).toBeTruthy();
  expect(within(row('Studio')).queryByRole('button', { name: 'Remove' })).toBeNull();
  expect(within(row('Dock')).queryByRole('button', { name: 'Leave group' })).toBeNull();
  expect(screen.queryByText(/Removed from the group/)).toBeNull();
});

test('Leave group shows only while another station is paired', async () => {
  render(<Stations />);
  expect(within(await findRow('Studio')).getByRole('button', { name: 'Leave group' })).toBeTruthy();
  cleanup();
  vi.mocked(api.fetchStations).mockResolvedValue(view([]));
  render(<Stations />);
  expect(within(await findRow('Studio')).queryByRole('button', { name: 'Leave group' })).toBeNull();
});

test.each([
  [counts(), '12 ships, 3 moored, stop showing here; they keep running on MacBook Pro.'],
  [counts({ moored: 0, known: 'last_known' }), '12 ships stop showing here; they keep running on MacBook Pro.'],
  [counts({ ships: 1, moored: 0 }), '1 ship stops showing here; it keeps running on MacBook Pro.'],
  [counts({ ships: 1, moored: 1 }), '1 ship, 1 moored, stops showing here; it keeps running on MacBook Pro.'],
])('the Remove confirmation says what stops showing (%#)', async (removal, sentence) => {
  loads['/stations/s-dock/removal'] = [200, removal];
  render(<Stations />);
  tapIn(await findRow('Dock'), 'Remove');
  await asks(sentence);
  expect(text(confirmation())).toContain('Remove Dock from the group?');
  expect(deleted).toEqual([]);
});

test('the Remove confirmation gives no number for a station never heard from', async () => {
  loads['/stations/s-dock/removal'] = [200, counts({ ships: 0, moored: 0, known: 'none' })];
  render(<Stations />);
  tapIn(await findRow('Dock'), 'Remove');
  await asks('Its ships stop showing here; they keep running on MacBook Pro.');
  expect(text(confirmation())).not.toMatch(/\d/);
});

test.each([
  [counts({ keeps_running_on: '' }), '12 ships, 3 moored, stop showing here; they keep running on their own stations.'],
  [counts({ ships: 1, moored: 0, keeps_running_on: '' }), '1 ship stops showing here; it keeps running on its own station.'],
])('the Leave group confirmation says what stops showing (%#)', async (removal, sentence) => {
  loads['/stations/s-self/removal'] = [200, removal];
  render(<Stations />);
  tapIn(await findRow('Studio'), 'Leave group');
  await asks(sentence);
  expect(text(confirmation())).toContain('Leave the group?');
});

test('confirming Remove removes that station and its row goes', async () => {
  loads['/stations/s-dock/removal'] = [200, counts()];
  render(<Stations />);
  tapIn(await findRow('Dock'), 'Remove');
  await asks('12 ships');
  vi.mocked(api.fetchStations).mockResolvedValue(view([]));
  confirm();
  await waitFor(() => expect(screen.queryByRole('listitem', { name: 'Dock' })).toBeNull());
  expect(deleted).toEqual(['DELETE /stations/s-dock']);
  expect(row('Studio')).toBeTruthy();
  expect(screen.queryByRole('dialog')).toBeNull();
});

test('confirming Leave group removes this computer from the group and the other rows go', async () => {
  loads['/stations/s-self/removal'] = [200, counts({ keeps_running_on: '' })];
  render(<Stations />);
  tapIn(await findRow('Studio'), 'Leave group');
  await asks('12 ships');
  vi.mocked(api.fetchStations).mockResolvedValue(view([]));
  confirm();
  await waitFor(() => expect(screen.queryByRole('listitem', { name: 'Dock' })).toBeNull());
  expect(deleted).toEqual(['DELETE /stations/s-self']);
});

test('Cancel closes the confirmation and removes nothing', async () => {
  loads['/stations/s-dock/removal'] = [200, counts()];
  render(<Stations />);
  tapIn(await findRow('Dock'), 'Remove');
  await asks('12 ships');
  tapIn(confirmation(), 'Cancel');
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(deleted).toEqual([]);
  expect(row('Dock')).toBeTruthy();
});

test('a removal that cannot be counted shows why and leaves the row', async () => {
  loads['/stations/s-dock/removal'] = [500, { error: 'the ships could not be counted' }];
  render(<Stations />);
  tapIn(await findRow('Dock'), 'Remove');
  expect(await screen.findByText(/the ships could not be counted/)).toBeTruthy();
  expect(row('Dock')).toBeTruthy();
  expect(deleted).toEqual([]);
});

test('a refused removal shows why and leaves the row', async () => {
  loads['/stations/s-dock/removal'] = [200, counts()];
  loads['DELETE /stations/s-dock'] = [500, { error: 'the station record could not be saved' }];
  render(<Stations />);
  tapIn(await findRow('Dock'), 'Remove');
  await asks('12 ships');
  confirm();
  expect(await screen.findByText(/the station record could not be saved/)).toBeTruthy();
  expect(row('Dock')).toBeTruthy();
});

const removedBy = (by: string) => ({ ...self, removed: { by, at: NOW.toISOString() } });
const removedDay = NOW.toLocaleDateString([], { month: 'short', day: 'numeric' });

test('a removed computer says who removed it and when, with nothing to dismiss it', async () => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([], removedBy('Mac Studio')));
  render(<Stations />);
  const line = await screen.findByText(new RegExp(`^Removed from the group by Mac Studio on ${removedDay}\\.?$`));
  expect(within(line).queryByRole('button')).toBeNull();
  expect(screen.queryByRole('button', { name: /dismiss|close|got it|^ok$/i })).toBeNull();
});

test('a hostile station name shows as plain text in the confirmation', async () => {
  const name = '<img src=x> Dock';
  vi.mocked(api.fetchStations).mockResolvedValue(view([station({ name })]));
  loads['/stations/s-dock/removal'] = [200, counts({ name, keeps_running_on: '<img src=y> Mac' })];
  render(<Stations />);
  tapIn(await findRow(name), 'Remove');
  await asks('they keep running on <img src=y> Mac.');
  expect(text(confirmation())).toContain(`Remove ${name} from the group?`);
  expect(document.querySelector('img[src="x"], img[src="y"]')).toBeNull();
});

test('a hostile station name shows as plain text in the removal line', async () => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([], removedBy('<img src=x> Studio')));
  render(<Stations />);
  expect(await screen.findByText(/Removed from the group by <img src=x> Studio on/)).toBeTruthy();
  expect(document.querySelector('img[src="x"]')).toBeNull();
});

test('the Needs update badge names a station that cannot take a removal', async () => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([station({ missing: ['station-remove'] })]));
  render(<Stations />);
  const dock = await findRow('Dock');
  expect(dock.querySelector('.station-update')?.textContent ?? '').toMatch(/^Needs update: \S/);
  expect(text(dock)).not.toContain('station-remove');
});
