import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import * as api from './api';
import { SIGNED_OUT_LINE } from './remoteAccess';
import { Stations } from './StationsPage';

vi.mock('./api', async (orig) => ({
  ...(await orig<typeof import('./api')>()),
  fetchStations: vi.fn(),
  renameStation: vi.fn(),
  fetchDiscovered: vi.fn(),
  addStation: vi.fn(),
  fetchRemote: vi.fn(),
  mintPairingCode: vi.fn(),
}));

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
const view = (stations: api.PairedStation[], me = self) => ok({ self: me, stations });
const never = <T,>() => new Promise<T>(() => {});
const remote = (tailscale: boolean) =>
  ok({ tailscale, allowedLogins: [], url: tailscale ? 'https://studio.tailnet.ts.net:8443/' : '', serveOff: '', listenExplicit: false, checks: [] });
const mac = (shortName: string, over: Partial<api.DiscoveredMac> = {}): api.DiscoveredMac => ({
  dnsName: `${shortName}.tailnet.ts.net`,
  shortName,
  hostName: shortName,
  ok: true,
  reason: '',
  ...over,
});

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(NOW);
  vi.mocked(api.fetchStations).mockResolvedValue(view([station()]));
  vi.mocked(api.fetchRemote).mockResolvedValue(remote(true));
  vi.mocked(api.fetchDiscovered).mockResolvedValue(ok([]));
  // The load helpers stay real, so a test sees which route each row asked.
  loads = {};
  asked = [];
  vi.stubGlobal('fetch', async (url: string) => {
    const path = new URL(url, 'http://admiral.test').pathname.replace('/api/v1', '').replace(/^\/api/, '');
    asked.push(path);
    const [status, body] = loads[path] ?? [200, figures(1)];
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
  expect(within(dock).getByText('Offline · seen 3m ago')).toBeTruthy();
  expect(text(dock)).toContain('0.42.0');
  expect(text(dock)).toMatch(/3 ships/);
  expect(text(dock)).toContain('Work Fleet');
});

test.each(['', '0001-01-01T00:00:00Z'])('an offline station with the last-seen time "%s" shows never seen', async (lastSeen) => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([station({ online: false, lastSeen, version: '', ships: 0, fleets: [] })]));
  render(<Stations />);
  expect(within(await findRow('Dock')).getByText('Offline · never seen')).toBeTruthy();
});

test('a station missing a capability keeps its row and shows Needs update with what it lacks', async () => {
  vi.mocked(api.fetchStations).mockResolvedValue(view([station({ missing: ['station-status'] })]));
  render(<Stations />);
  const dock = await findRow('Dock');
  expect(text(dock)).toMatch(/Needs update: station-status/);
  expect(text(row('Studio'))).not.toContain('Needs update');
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

test('with Tailscale mode off, Add a station offers only the way to Remote access', async () => {
  vi.mocked(api.fetchRemote).mockResolvedValue(remote(false));
  vi.mocked(api.fetchDiscovered).mockResolvedValue({ ok: false, status: 400, error: 'Tailscale mode is off' });
  render(<Stations />);
  const panel = await openAdd();
  const link = await panel.findByRole('link', { name: /Remote access/ });
  expect(link.getAttribute('href')).toMatch(/^\/app\/preferences\/admiral\/remote/);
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
  vi.mocked(api.fetchDiscovered).mockResolvedValue({ ok: false, status: 400, error: 'Tailscale mode is off' });
  render(<Stations />);
  const panel = await openAdd();
  expect(await panel.findByRole('link', { name: /Remote access/ })).toBeTruthy();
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
