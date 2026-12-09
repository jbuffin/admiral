import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { CommodoreBadge } from './CommodoreBadge';

type Dock = { executable_found: boolean; fleet: string; fleet_name: string; harness: string; state: string; installed?: string; minimum?: string };

const dock = (fleet: string, harness: string, state: string, extra: Partial<Dock> = {}): Dock => ({ executable_found: true, fleet, fleet_name: fleet === 'work' ? 'Work' : 'Home', harness, state, ...extra });
const missing = dock('work', 'claude', 'missing');
const outdated = dock('work', 'codex', 'outdated', { installed: '3.1.0', minimum: '3.5.0' });
const loose = dock('home', 'claude', 'unknown-version');
const ok = (fleet = 'work', harness = 'claude') => dock(fleet, harness, 'ok');

let docks: Dock[];
let statusReply: () => Response | Promise<Response>;
let installReply: (body: Record<string, unknown>) => Response | Promise<Response>;
let posts: Record<string, unknown>[];
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
// The status answers whose bodies the component has been handed, so a test can wait for them to be read.
let parsing: Promise<unknown>[];
const tracked = (body: unknown) => {
  const res = json(body);
  const read = res.json.bind(res);
  res.json = () => {
    const p = read();
    parsing.push(p);
    return p;
  };
  return res;
};
const fetchMock = vi.fn(async (path: string, init?: RequestInit) => {
  if (String(path).endsWith('/launch-orders/commodore') && init?.method === 'POST') {
    const body = JSON.parse(init.body as string);
    posts.push(body);
    return installReply(body);
  }
  if (String(path).endsWith('/commodore/status')) return statusReply();
  throw new Error(`unexpected request ${init?.method ?? 'GET'} ${path}`);
});
const reads = () => fetchMock.mock.calls.filter(([p]) => String(p).endsWith('/commodore/status')).length;

beforeEach(() => {
  fetchMock.mockClear();
  posts = [];
  docks = [missing];
  parsing = [];
  statusReply = () => tracked({ docks });
  installReply = () => json({ state: 'ok' });
  vi.stubGlobal('fetch', fetchMock);
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

// A badge that is absent must have looked first, or a component that never asks would pass. The signal is every
// answer handed over and read; one turn of the event loop then lets the component act on it.
async function settled() {
  await waitFor(() => expect(reads()).toBeGreaterThan(0));
  await Promise.allSettled(fetchMock.mock.results.map((r) => r.value));
  await Promise.allSettled(parsing);
  await new Promise((r) => setTimeout(r, 0));
}

const notInstalled = () => screen.queryByRole('button', { name: /commodore not installed/i });
const update = () => screen.queryByRole('button', { name: /commodore update/i });
const install = () => screen.queryAllByRole('button', { name: 'Install Commodore' });
const updateButtons = () => screen.queryAllByRole('button', { name: 'Update Commodore' });

async function openSheet() {
  fireEvent.click(await screen.findByRole('button', { name: /commodore (not installed|update)/i }));
  return screen.findByRole('dialog');
}

test('says Commodore is not installed when a dock has none', async () => {
  render(<CommodoreBadge />);
  expect(await screen.findByRole('button', { name: /commodore not installed/i })).toBeTruthy();
});

test('the missing label wins over the update label', async () => {
  docks = [outdated, missing];
  render(<CommodoreBadge />);
  expect(await screen.findByRole('button', { name: /commodore not installed/i })).toBeTruthy();
  expect(update()).toBeNull();
});

test.each([
  ['outdated', outdated],
  ['unknown-version', loose],
])('offers a Commodore update for a dock that is %s', async (_name, d) => {
  docks = [ok(), d];
  render(<CommodoreBadge />);
  expect(await screen.findByRole('button', { name: /commodore update/i })).toBeTruthy();
  expect(notInstalled()).toBeNull();
});

test('shows nothing when every dock is ok', async () => {
  docks = [ok('work', 'claude'), ok('home', 'claude')];
  render(<CommodoreBadge />);
  await settled();
  expect(notInstalled()).toBeNull();
  expect(update()).toBeNull();
});

test.each([
  ['the server cannot answer', () => json({ error: 'no' }, 500)],
  ['the request fails', () => Promise.reject(new TypeError('offline'))],
])('shows nothing when %s', async (_name, reply) => {
  statusReply = reply;
  render(<CommodoreBadge />);
  await settled();
  expect(notInstalled()).toBeNull();
  expect(update()).toBeNull();
});

async function withClock(body: () => Promise<void>) {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
  try {
    await body();
  } finally {
    vi.useRealTimers();
  }
}

test('reads once, not every few seconds, and again within ten minutes', () =>
  withClock(async () => {
    render(<CommodoreBadge />);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(reads()).toBe(1);
    await vi.advanceTimersByTimeAsync(9 * 60_000);
    expect(reads()).toBeGreaterThan(1);
  }));

test('the badge shows without a click posting anything, and opening the sheet posts nothing either', async () => {
  docks = [missing, outdated];
  render(<CommodoreBadge />);
  await openSheet();
  await settled();
  expect(posts).toEqual([]);
});

test('clicking the badge opens a sheet that says what Commodore is and that Admiral works without it', async () => {
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  const text = dialog.textContent ?? '';
  expect(text).toContain('Hand to Commodore');
  expect(text).toMatch(/autopilot/i);
  expect(text).toMatch(/without (it|commodore)/i);
});

test('the sheet has one row per fleet and harness, with Install for a missing dock and Update for an outdated one, and no button for a loose copy', async () => {
  docks = [missing, outdated, loose];
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  expect(dialog.textContent).toContain('Work');
  expect(dialog.textContent).toContain('Home');
  expect(dialog.textContent).toMatch(/claude/i);
  expect(dialog.textContent).toMatch(/codex/i);
  expect(install()).toHaveLength(1);
  expect(updateButtons()).toHaveLength(1);
  expect(screen.queryAllByRole('button', { name: /^(install|update)/i })).toHaveLength(2);
  expect(dialog.textContent).toMatch(/remove the loose/i);
});

test('every missing dock gets its own Install button', async () => {
  docks = [missing, dock('work', 'codex', 'missing'), dock('home', 'claude', 'missing')];
  render(<CommodoreBadge />);
  await openSheet();
  expect(install()).toHaveLength(3);
});

test('clicking Install posts the fleet, harness and install action once', async () => {
  docks = [dock('home', 'claude', 'missing')];
  render(<CommodoreBadge />);
  await openSheet();
  fireEvent.click(install()[0]!);
  await waitFor(() => expect(posts).toEqual([{ fleet: 'home', harness: 'claude', action: 'install' }]));
});

test('clicking Update posts the update action', async () => {
  docks = [outdated];
  render(<CommodoreBadge />);
  await openSheet();
  fireEvent.click(updateButtons()[0]!);
  await waitFor(() => expect(posts).toEqual([{ fleet: 'work', harness: 'codex', action: 'update' }]));
});

test('a failed install shows the error, the output and the commands to run by hand, and Install can be pressed again', async () => {
  const commands = ['claude plugin marketplace add jbuffin/skills', 'claude plugin install jasonbuffin@jbuffinskills'];
  installReply = () => json({ error: 'claude plugin install failed', output: 'boom: no network', commands, state: { state: 'missing' } }, 502);
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  fireEvent.click(install()[0]!);
  expect(await within(dialog).findByText('claude plugin install failed')).toBeTruthy();
  expect(dialog.textContent).toContain('boom: no network');
  for (const c of commands) expect(dialog.textContent).toContain(c);
  expect(install()).toHaveLength(1);
});

test('a good run with a warning shows the warning', async () => {
  installReply = () => {
    docks = [ok()];
    return json({ state: 'ok', warning: 'Commodore is installed, but auto-update could not be turned on' });
  };
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  fireEvent.click(install()[0]!);
  await waitFor(() => expect(dialog.textContent).toContain('auto-update could not be turned on'));
});

test('after every dock is ok the sheet says Commodore is ready, and the badge is gone once the sheet closes', async () => {
  installReply = () => {
    docks = [ok()];
    return json({ state: 'ok' });
  };
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  fireEvent.click(install()[0]!);
  await waitFor(() => expect(dialog.textContent).toMatch(/commodore is ready/i));
  expect(install()).toHaveLength(0);
  fireEvent.keyDown(dialog, { key: 'Escape' });
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(notInstalled()).toBeNull();
  expect(update()).toBeNull();
});

test('after a run every row reads the status again, including a dock that shares the identity', async () => {
  docks = [missing, dock('home', 'claude', 'missing')];
  installReply = () => {
    docks = [ok(), ok('home', 'claude')];
    return json({ state: 'ok' });
  };
  render(<CommodoreBadge />);
  await openSheet();
  const before = reads();
  fireEvent.click(install()[0]!);
  await waitFor(() => expect(reads()).toBeGreaterThan(before));
  await waitFor(() => expect(install()).toHaveLength(0));
});

test('a dock whose executable is not on this machine gives no badge and no row', async () => {
  docks = [dock('home', 'codex', 'missing', { executable_found: false })];
  render(<CommodoreBadge />);
  await settled();
  expect(notInstalled()).toBeNull();
  expect(update()).toBeNull();
});

test('an unfound dock gets no row beside a dock that can be set up', async () => {
  docks = [missing, dock('home', 'codex', 'missing', { executable_found: false })];
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  expect(install()).toHaveLength(1);
  expect(dialog.textContent).not.toContain('Home');
});

test('opening the sheet reads the status again, so a fix made since the last poll shows', async () => {
  docks = [loose];
  render(<CommodoreBadge />);
  const badge = await screen.findByRole('button', { name: /commodore update/i });
  await settled();
  const before = reads();
  docks = [dock('home', 'claude', 'missing')];
  fireEvent.click(badge);
  const dialog = await screen.findByRole('dialog');
  await waitFor(() => expect(reads()).toBeGreaterThan(before));
  await waitFor(() => expect(within(dialog).getAllByRole('button', { name: 'Install Commodore' })).toHaveLength(1));
});

test('a good update says Commodore is updated to the new version and that no action is needed', async () => {
  docks = [outdated];
  installReply = () => {
    docks = [ok('work', 'codex')];
    return json({ state: 'ok', version: '3.6.0' });
  };
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  fireEvent.click(updateButtons()[0]!);
  expect(await within(dialog).findByText('Commodore is updated to 3.6.0.')).toBeTruthy();
  expect(within(dialog).getByText('Nothing to worry about.')).toBeTruthy();
  expect(dialog.textContent).toMatch(/No action needed\./);
});

test('a failed update says which command failed, that it is a real problem, and what to do, with the output and the command to run by hand', async () => {
  docks = [outdated];
  const commands = ['codex plugin marketplace upgrade jbuffinskills'];
  installReply = () => json({ error: `${commands[0]}: exit status 1`, code: 'command-failed', command: commands[0], output: 'fatal: could not read from remote', commands, state: { state: 'outdated', installed: '3.1.0', minimum: '3.5.0' } }, 502);
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  fireEvent.click(updateButtons()[0]!);
  expect(await within(dialog).findByText("codex plugin marketplace upgrade jbuffinskills failed, so Commodore wasn't updated.")).toBeTruthy();
  expect(within(dialog).getByText('This is a real problem: Commodore on this dock is unchanged.')).toBeTruthy();
  expect(within(dialog).getByText(/^Read the output below for the reason/)).toBeTruthy();
  expect(dialog.querySelector('pre')?.textContent).toBe('fatal: could not read from remote');
  expect(within(dialog).getByText(commands[0]!, { selector: 'code.commodore-command' })).toBeTruthy();
  expect(updateButtons()).toHaveLength(1);
});

test('an update refused because Commodore is already current says there is nothing to worry about', async () => {
  docks = [outdated];
  installReply = () => json({ error: 'Commodore is ok here, so there is nothing to update', code: 'nothing-to-update', state: { state: 'ok' } }, 409);
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  fireEvent.click(updateButtons()[0]!);
  expect(await within(dialog).findByText('Commodore is already up to date on this dock, so there was nothing to update.')).toBeTruthy();
  expect(within(dialog).getByText(/^Nothing to worry about/)).toBeTruthy();
  expect(dialog.querySelector('.commodore-outcome .warn')).toBeNull();
});

test('an update that cannot reach Admiral says so, and that it is not a Commodore problem', async () => {
  docks = [outdated];
  installReply = () => Promise.reject(new TypeError('Failed to fetch'));
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  fireEvent.click(updateButtons()[0]!);
  expect(await within(dialog).findByText("This page couldn't reach Admiral, so the update may not have started.")).toBeTruthy();
  expect(dialog.textContent).toContain('not a problem with Commodore');
});
