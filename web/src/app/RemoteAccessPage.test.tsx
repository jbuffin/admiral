import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/preact';
import { afterEach, beforeEach, describe, expect, onTestFinished, test, vi } from 'vitest';
import * as api from './api';
import { setPlatform } from './platform';
import { RemoteAccess } from './RemoteAccessPage';

vi.mock('./api', async (orig) => ({
  ...(await orig<typeof import('./api')>()),
  fetchDevices: vi.fn(),
  fetchRemote: vi.fn(),
  mintPairingCode: vi.fn(),
  runTailscaleSetup: vi.fn(),
  turnOffTailscale: vi.fn(),
}));

// The pending registry outlives a test, and would swallow the next page's first mint.
vi.mock('./busy', async (orig) => ({
  ...(await orig<typeof import('./busy')>()),
  runPending: (_key: readonly string[], fn: () => unknown) => fn(),
}));

const device = (over: Partial<api.Device>): api.Device => ({
  id: 'd-1',
  name: 'Phone',
  login: '',
  pairedAt: '2026-11-20T08:00:00Z',
  lastSeen: '2026-11-28T08:30:00Z',
  notifications: false,
  ...over,
});

const rowOf = async (d: api.Device) => {
  vi.mocked(api.fetchDevices).mockResolvedValue({ ok: true, data: [d] });
  render(<RemoteAccess />);
  return within(await screen.findByRole('listitem', { name: d.name }));
};

beforeEach(() => {
  vi.mocked(api.mintPairingCode).mockResolvedValue({ ok: false, error: 'no server', status: 0 });
  vi.mocked(api.fetchRemote).mockResolvedValue({ ok: true, data: { tailscale: false, allowedLogins: [], url: '', serveOff: '', listenExplicit: false, lanOpen: false, checks: [] } });
});
afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

test('a device that follows push events shows Notifications on · forwarded and keeps its subline', async () => {
  const row = await rowOf(device({ forwarding: 'on', lastFollowed: null }));
  expect(row.getByText('Notifications on · forwarded')).toBeTruthy();
  expect(row.getByText(/paired .* · last seen /)).toBeTruthy();
  expect(row.queryByText(/Forwarding stopped/)).toBeNull();
});

test('a device whose forwarding stopped shows when it last followed, in the warning tone', async () => {
  const row = await rowOf(device({ forwarding: 'stopped', lastFollowed: '2026-11-28T08:45:00Z' }));
  const line = row.getByText(/^Forwarding stopped · last followed /);
  expect(line.classList.contains('warn')).toBe(true);
  expect(line.textContent).toMatch(/last followed \S/);
  expect(row.queryByText(/Notifications on/)).toBeNull();
});

test('a plain device shows no forwarding line beside one that has it', async () => {
  vi.mocked(api.fetchDevices).mockResolvedValue({
    ok: true,
    data: [device({ id: 'd-1', name: 'Phone', forwarding: 'on' }), device({ id: 'd-2', name: 'Tablet', forwarding: null, lastFollowed: null })],
  });
  render(<RemoteAccess />);
  const phone = within(await screen.findByRole('listitem', { name: 'Phone' }));
  const tablet = within(screen.getByRole('listitem', { name: 'Tablet' }));
  expect(phone.getByText('Notifications on · forwarded')).toBeTruthy();
  expect(tablet.getByText(/paired .* · last seen /)).toBeTruthy();
  expect(tablet.queryByText(/forwarded|Forwarding stopped/)).toBeNull();
});

test('the address has a copy icon button, and a refused clipboard asks to select the address', async () => {
  const writeText = vi.fn(async (_text: string) => Promise.reject(new Error('denied')));
  Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
  vi.stubGlobal('fetch', async () => new Response('{}', { status: 404 }));
  onTestFinished(() => void vi.unstubAllGlobals());
  vi.mocked(api.fetchRemote).mockResolvedValue({ ok: true, data: { tailscale: true, allowedLogins: [], url: 'https://mac.example.ts.net/', serveOff: '', listenExplicit: false, lanOpen: false, checks: [] } });
  vi.mocked(api.fetchDevices).mockResolvedValue({ ok: true, data: [] });
  render(<RemoteAccess />);
  const copy = await screen.findByRole('button', { name: 'Copy' });
  expect(copy.querySelector('svg')).not.toBeNull();
  expect(copy.textContent).not.toContain('Copy');
  fireEvent.click(copy);
  expect(await screen.findByText('Select the address and copy it.')).toBeTruthy();
  expect(writeText.mock.calls).toEqual([['https://mac.example.ts.net/']]);
});

test.each([
  ['darwin', 'Admiral answers only on this Mac.'],
  ['linux', 'Admiral answers only on this computer.'],
])('before tailscale serve is set up the page says where Admiral answers on %s', async (goos, tail) => {
  setPlatform(goos);
  vi.mocked(api.fetchDevices).mockResolvedValue({ ok: true, data: [] });
  vi.mocked(api.fetchRemote).mockResolvedValue({ ok: true, data: { tailscale: true, allowedLogins: [], url: '', serveOff: '', listenExplicit: false, lanOpen: false, checks: [] } });
  render(<RemoteAccess />);
  expect((await screen.findByText(/Until tailscale serve is set up/)).textContent).toContain(tail);
});

test.each([
  ['windows', false],
  ['darwin', true],
  ['linux', true],
])('on %s the off mode and Turn off speak of the network only when Admiral listens there', async (goos, onNetwork) => {
  setPlatform(goos);
  vi.mocked(api.fetchDevices).mockResolvedValue({ ok: true, data: [] });
  vi.mocked(api.fetchRemote).mockResolvedValue({ ok: true, data: { tailscale: false, allowedLogins: [], url: '', serveOff: '', listenExplicit: false, lanOpen: false, checks: [] } });
  const off = render(<RemoteAccess />);
  const line = await screen.findByText(/Tailscale mode is off\./);
  expect.soft(line.textContent!.includes('this network')).toBe(onNetwork);
  off.unmount();

  vi.mocked(api.fetchRemote).mockResolvedValue({ ok: true, data: { tailscale: true, allowedLogins: [], url: 'https://pc.example.ts.net/', serveOff: '', listenExplicit: false, lanOpen: false, checks: [] } });
  render(<RemoteAccess />);
  fireEvent.click(await screen.findByRole('button', { name: 'Turn off' }));
  const confirm = screen.getByRole('group', { name: 'Turn off Tailscale mode' });
  expect(confirm.textContent).toContain('Turn off stops Admiral from answering tailnet devices');
  expect.soft(confirm.textContent!.includes('onto this network')).toBe(onNetwork);
});

test('on windows an address set by --listen is not called reachable or not', async () => {
  setPlatform('windows');
  vi.mocked(api.fetchDevices).mockResolvedValue({ ok: true, data: [] });
  vi.mocked(api.fetchRemote).mockResolvedValue({ ok: true, data: { tailscale: false, allowedLogins: [], url: '', serveOff: '', listenExplicit: true, lanOpen: false, checks: [] } });
  render(<RemoteAccess />);
  expect((await screen.findByText(/Tailscale mode is off\./)).textContent).toBe('Tailscale mode is off.');
});

test.each([
  ['windows', 'http://127.0.0.1:7420/pair?code=ABCD-EFGH', true],
  ['windows', 'https://pc.example.ts.net/pair?code=ABCD-EFGH', false],
  ['darwin', 'http://127.0.0.1:7420/pair?code=ABCD-EFGH', false],
])('on %s the pairing box for %s says whether another device can open it', async (goos, url, unreachable) => {
  setPlatform(goos);
  vi.mocked(api.fetchDevices).mockResolvedValue({ ok: true, data: [] });
  vi.mocked(api.mintPairingCode).mockResolvedValue({ ok: true, data: { code: 'ABCD-EFGH', url, expires: new Date(Date.now() + 300_000).toISOString() } });
  render(<RemoteAccess />);
  const box = await screen.findByRole('group', { name: 'Pairing code' });
  await within(box).findByText(url);
  expect(within(box).getByRole('img', { name: 'Pairing QR code' })).toBeTruthy();
  expect(box.textContent).toContain('The code works one time.');
  expect(box.textContent!.includes('No other device reaches Admiral yet: turn on Tailscale mode, or finish setting it up if it is already on.')).toBe(unreachable);
});

describe('a move to Tailscale mode', () => {
  const off: api.RemoteView = { tailscale: false, allowedLogins: [], url: '', serveOff: '', listenExplicit: false, lanOpen: false, checks: [] };
  const on: api.RemoteView = { ...off, tailscale: true };
  const moving: api.RemoteView = { ...on, lanOpen: true };
  const failed: api.RemoteView = { ...moving, checks: [{ id: 'listen', ok: false, detail: 'could not listen on 127.0.0.1:7420: address already in use' }] };
  const answer = (data: api.RemoteView) => vi.mocked(api.fetchRemote).mockResolvedValue({ ok: true, data });
  const settle = (ms = 0) =>
    act(async () => {
      await vi.advanceTimersByTimeAsync(ms);
    });
  const click = async (name: string) => {
    fireEvent.click(screen.getByRole('button', { name }));
    await settle();
  };
  const claimsOn = () => screen.queryByText('Tailscale mode is on.') ?? screen.queryByText(/answers only on this/);

  beforeEach(() => {
    vi.useFakeTimers();
    setPlatform('darwin');
    vi.mocked(api.fetchDevices).mockResolvedValue({ ok: true, data: [] });
    vi.mocked(api.mintPairingCode).mockResolvedValue({ ok: true, data: { code: 'ABCD-EFGH', url: 'http://192.0.2.7:7420/pair?code=ABCD-EFGH', expires: '2099-01-01T00:00:00Z' } });
    vi.mocked(api.runTailscaleSetup).mockResolvedValue({ ok: true, data: { ok: true, checks: [] } });
    vi.mocked(api.turnOffTailscale).mockResolvedValue({ ok: true, data: off });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  const setUp = async () => {
    answer(off);
    render(<RemoteAccess />);
    await settle();
    await click('Set up');
  };

  test('that fails after Set up answered warns that the LAN is open, with no reload', async () => {
    await setUp();
    answer(moving);
    await click('Turn on Tailscale mode');
    expect(claimsOn()).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();

    answer(failed);
    await settle(1000);
    expect(screen.getByRole('alert').textContent).toBe(
      "Tailscale mode didn't fully turn on. Devices on the local network can still reach Admiral. Why: could not listen on 127.0.0.1:7420: address already in use. " +
        'To fix it, free that port on the Mac that runs Admiral (quit whatever else is using it), then turn Tailscale mode off and on again.',
    );
    expect(claimsOn()).toBeNull();

    // A later move that succeeds, from any window, ends the warning.
    answer(on);
    await settle(5000);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByText(/answers only on this Mac/)).toBeTruthy();
  });

  test('that failed stops warning when the mode is turned off', async () => {
    answer(failed);
    render(<RemoteAccess />);
    await settle();
    expect(screen.getByRole('alert')).toBeTruthy();
    await click('Turn off');
    answer(off);
    await click('Turn off Tailscale mode');
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByText(/Tailscale mode is off/)).toBeTruthy();
  });

  test('that succeeds says the mode is on and reads the view no further', async () => {
    await setUp();
    answer(on);
    await click('Turn on Tailscale mode');
    expect(screen.getByText('Tailscale mode is on.')).toBeTruthy();
    expect(screen.getByText(/answers only on this Mac/)).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
    const reads = vi.mocked(api.fetchRemote).mock.calls.length;
    await settle(20000);
    expect(vi.mocked(api.fetchRemote).mock.calls.length).toBe(reads);
  });
});
