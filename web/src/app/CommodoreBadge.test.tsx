import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { CommodoreBadge } from './CommodoreBadge';

type Fix = { state: 'running' | 'done' | 'failed'; action: 'update' | 'switch' | 'install' | 'none'; by: 'engineer' | 'AdmiralBot'; started: string; finished?: string; code?: string; message?: string; backup?: string; steps?: string[] };
type Dock = { executable_found: boolean; fleet: string; fleet_name: string; harness: string; state: string; installed?: string; minimum?: string; latest?: string; loose?: boolean; path?: string; fix?: Fix };

const FLEET_NAMES: Record<string, string> = { work: 'Work', home: 'Home', away: 'Away' };
const dock = (fleet: string, harness: string, state: string, extra: Partial<Dock> = {}): Dock => ({ executable_found: true, fleet, fleet_name: FLEET_NAMES[fleet]!, harness, state, ...extra });
const missing = dock('work', 'claude', 'missing');
const outdated = dock('work', 'codex', 'outdated', { installed: '3.1.0', minimum: '3.5.0' });
const looseDock = (fleet: string, harness: string) => dock(fleet, harness, 'unknown-version', { loose: true, path: `/home/fake-engineer/.${harness}/skills/commodore` });
const loose = looseDock('home', 'claude');
const ok = (fleet = 'work', harness = 'claude') => dock(fleet, harness, 'ok');
const behind = (fleet = 'work', harness = 'codex') => dock(fleet, harness, 'update-available', { installed: '3.8.0', latest: '3.8.1' });

let docks: Dock[];
let statusReply: () => Response | Promise<Response>;
let installReply: (body: Record<string, unknown>) => Response | Promise<Response>;
let fixReply: () => Response | Promise<Response>;
let posts: Record<string, unknown>[];
let fixes: { path: string; body: unknown }[];
let sent: { path: string; body: unknown }[];
let chat: Record<string, unknown>;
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
  const url = new URL(String(path), 'http://admiral.test').pathname;
  const posted = () => (init?.body ? JSON.parse(String(init.body)) : undefined);
  if (/\/fleets\/[a-z]+\/commodore\/fix$/.test(url) && init?.method === 'POST') {
    fixes.push({ path: url, body: posted() });
    return fixReply();
  }
  const fleet = /\/fleets\/([a-z]+)\/commodore$/.exec(url)?.[1];
  if (fleet) return tracked({ docks: docks.filter((d) => d.fleet === fleet) });
  if (/\/chat\/[a-z]+\/session$/.test(url)) return json(chat);
  if (/\/chat\/[a-z]+\/messages$/.test(url) && init?.method === 'POST') {
    sent.push({ path: url, body: posted() });
    return json({});
  }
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
  fixes = [];
  fixReply = () => json({ docks: [] }, 202);
  sent = [];
  chat = { running: true, state: 'idle', messages: [], questions: [] };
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
const install = () => screen.queryAllByRole('button', { name: 'Install' });
const updateButtons = () => screen.queryAllByRole('button', { name: 'Update' });
const switchButtons = () => screen.queryAllByRole('button', { name: 'Switch to plugin' });
const fleetReads = (fleet: string) => fetchMock.mock.calls.filter(([p]) => String(p).endsWith(`/fleets/${fleet}/commodore`)).length;
// Each fleet is a section named by the fleet's name.
const section = (dialog: HTMLElement, name: string) => within(dialog).findByRole('region', { name });
const paragraphs = (el: HTMLElement, ...all: RegExp[]) => [...el.querySelectorAll('p')].filter((p) => all.every((r) => r.test(p.textContent ?? '')));
const steps = (el: HTMLElement) => [...el.querySelectorAll('ol li')].map((li) => li.textContent);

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
  ['update-available', behind()],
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

test('the sheet lists only docks with an issue, grouped under their fleet', async () => {
  docks = [
    ok('work', 'claude'),
    outdated,
    ok('home', 'claude'),
    ok('home', 'codex'),
    dock('away', 'copilot', 'missing'),
    dock('away', 'codex', 'missing', { executable_found: false }),
  ];
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  const work = await section(dialog, 'Work');
  const away = await section(dialog, 'Away');
  expect(within(dialog).queryByRole('region', { name: 'Home' })).toBeNull();
  expect(work.querySelectorAll('.flag')).toHaveLength(1);
  expect(away.querySelectorAll('.flag')).toHaveLength(1);
  expect(work.textContent).not.toMatch(/claude/i);
  expect(within(work).getByText('Out of date: 3.1.0, needs 3.5.0')).toBeTruthy();
  expect(within(away).getByText('Not installed')).toBeTruthy();
  expect(within(work).getByRole('button', { name: 'Update' })).toBeTruthy();
  expect(within(away).getByRole('button', { name: 'Install' })).toBeTruthy();
});

const AVAILABLE = 'Update available: 3.8.0 → 3.8.1';
const KEEP = 'keep the Commodore they started with';
const LATER = 'woken or resumed';
const times = (el: HTMLElement, words: string) => (el.textContent ?? '').split(words).length - 1;

test('a dock behind the latest version has a row with both versions, Update, and a line that asks for no fix', async () => {
  docks = [behind()];
  render(<CommodoreBadge />);
  const work = await section(await openSheet(), 'Work');
  expect(within(work).getByText(AVAILABLE)).toBeTruthy();
  expect(within(work).getByRole('button', { name: 'Update' })).toBeTruthy();
  expect(switchButtons()).toHaveLength(0);
  expect(install()).toHaveLength(0);
  const explanation = paragraphs(work, /3\.8\.1/);
  expect(explanation).toHaveLength(1);
  expect(explanation[0]!.textContent).not.toMatch(/\bfix/i);
});

test('the sheet does not say Commodore is ready while a dock is behind the latest version', async () => {
  docks = [dock('home', 'claude', 'missing'), behind()];
  installReply = () => {
    docks = [ok('home', 'claude'), behind()];
    return json({ state: 'ok' });
  };
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  const home = await section(dialog, 'Home');
  fireEvent.click(within(home).getByRole('button', { name: 'Install' }));
  await waitFor(() => expect(within(home).getByText('Up to date')).toBeTruthy());
  expect(dialog.textContent).not.toContain('Commodore is ready.');
});

test('a missing dock and a dock behind the latest version each get their own explanation and button', async () => {
  docks = [dock('work', 'claude', 'missing'), behind()];
  render(<CommodoreBadge />);
  expect(await screen.findByRole('button', { name: /commodore not installed/i })).toBeTruthy();
  const work = await section(await openSheet(), 'Work');
  expect(paragraphs(work, /Claude Code/, /Install/)).toHaveLength(1);
  expect(paragraphs(work, /3\.8\.1/)).toHaveLength(1);
  expect(install()).toHaveLength(1);
  expect(updateButtons()).toHaveLength(1);
});

test('Update on a dock behind the latest version says once what running ships keep, then the dock is up to date and the badge goes', async () => {
  docks = [behind()];
  installReply = () => {
    docks = [ok('work', 'codex')];
    return json({ state: 'ok', version: '3.8.1' });
  };
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  fireEvent.click(await within(dialog).findByRole('button', { name: 'Update' }));
  await waitFor(() => expect(posts).toEqual([{ fleet: 'work', harness: 'codex', action: 'update' }]));
  await waitFor(() => expect(times(dialog, KEEP)).toBe(1));
  expect(times(dialog, LATER)).toBe(1);
  expect(within(dialog).getByText('Up to date')).toBeTruthy();
  expect(updateButtons()).toHaveLength(0);
  fireEvent.keyDown(dialog, { key: 'Escape' });
  await waitFor(() => expect(update()).toBeNull());
});

test('a loose copy gets Switch to plugin and no version arrow, even beside a dock that is behind the same latest version', async () => {
  docks = [{ ...looseDock('home', 'claude'), latest: '3.8.1' }, behind()];
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  const home = await section(dialog, 'Home');
  const work = await section(dialog, 'Work');
  expect(within(work).getByRole('button', { name: 'Update' })).toBeTruthy();
  expect(within(home).getByRole('button', { name: 'Switch to plugin' })).toBeTruthy();
  expect(within(home).queryByRole('button', { name: 'Update' })).toBeNull();
  expect(home.textContent).not.toMatch(/→|3\.8\.1/);
});

test('an Update that leaves the dock behind shows the commands to run by hand, and says nothing about running ships or being up to date', async () => {
  const command = 'codex plugin marketplace upgrade jbuffinskills';
  docks = [behind()];
  installReply = () => json({ state: 'update-available', installed: '3.8.0', latest: '3.8.1', commands: [command] });
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  fireEvent.click(await within(dialog).findByRole('button', { name: 'Update' }));
  expect(await within(dialog).findByText(command, { selector: 'code.commodore-command' })).toBeTruthy();
  expect(dialog.textContent).toContain('behind the latest version, 3.8.1');
  expect(dialog.textContent).not.toContain(KEEP);
  expect(within(dialog).queryByText('Up to date')).toBeNull();
  expect(updateButtons()).toHaveLength(1);
});

test('version strings with markup in them show as text', async () => {
  docks = [dock('work', 'codex', 'update-available', { installed: '3.8.0<b>old</b>', latest: '3.8.1<b>new</b>' })];
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  expect(await within(dialog).findByText('Update available: 3.8.0<b>old</b> → 3.8.1<b>new</b>')).toBeTruthy();
  expect(dialog.querySelector('b')).toBeNull();
});

test('the message to AdmiralBot names a dock that is behind the latest version', async () => {
  docks = [outdated, behind('work', 'claude')];
  render(<CommodoreBadge />);
  const { text } = await askTheBot();
  expect(text).toMatch(/^Fix Commodore on this fleet:/);
  expect(text).toContain('Claude Code');
});

test('loose docks are explained once per fleet, however many docks the explanation covers', async () => {
  docks = [looseDock('work', 'codex'), looseDock('work', 'copilot'), looseDock('home', 'claude')];
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  const work = await section(dialog, 'Work');
  const home = await section(dialog, 'Home');
  expect(within(work).getAllByText('Loose skills')).toHaveLength(2);
  expect(paragraphs(work, /\bloads?\b.*loose/i)).toHaveLength(1);
  expect(paragraphs(work, /\bloads?\b.*loose/i, /Codex/, /Copilot/)).toHaveLength(1);
  expect(paragraphs(home, /\bloads?\b.*loose/i)).toHaveLength(1);
});

test.each([
  ['outdated', { installed: '3.1.0', minimum: '3.5.0' }],
  ['missing', {}],
])('two %s docks of one fleet share one explanation that names both', async (state, extra) => {
  docks = [dock('work', 'claude', state, extra), dock('work', 'codex', state, extra)];
  render(<CommodoreBadge />);
  const work = await section(await openSheet(), 'Work');
  expect(paragraphs(work, /Claude Code/, /Codex/)).toHaveLength(1);
});

test('a loose dock has Switch to plugin, and nothing tells the engineer to delete or remove skills', async () => {
  docks = [loose];
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  expect(switchButtons()).toHaveLength(1);
  expect(install()).toHaveLength(0);
  expect(updateButtons()).toHaveLength(0);
  expect(dialog.textContent).not.toMatch(/delete|remove the loose/i);
});

test('a dock whose version is unknown but is not loose says so and has no button', async () => {
  docks = [dock('work', 'claude', 'unknown-version', { loose: false, path: '/home/fake-engineer/.claude/skills/jasonbuffin' })];
  render(<CommodoreBadge />);
  const work = await section(await openSheet(), 'Work');
  expect(within(work).getByText('Version unknown')).toBeTruthy();
  expect(switchButtons()).toHaveLength(0);
  expect(install()).toHaveLength(0);
  expect(updateButtons()).toHaveLength(0);
});

test('Switch to plugin starts the fix for that fleet and harness, then reads the status again', async () => {
  docks = [looseDock('work', 'codex'), loose];
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  const home = await section(dialog, 'Home');
  await settled();
  const before = reads();
  fireEvent.click(within(home).getByRole('button', { name: 'Switch to plugin' }));
  await waitFor(() => expect(fixes).toEqual([{ path: '/api/v1/fleets/home/commodore/fix', body: { harness: 'claude' } }]));
  await waitFor(() => expect(reads()).toBeGreaterThan(before));
  expect(posts).toEqual([]);
});

const askTheBot = async () => {
  const work = await section(await openSheet(), 'Work');
  fireEvent.click(within(work).getByRole('button', { name: 'Ask AdmiralBot to fix' }));
  const text = await screen.findByText(/^Fix Commodore on this fleet:/);
  const confirm = text.closest<HTMLElement>('[role="dialog"]')!;
  return { work, text: text.textContent, confirm };
};
const MESSAGE = 'Fix Commodore on this fleet: Claude Code is loose skills; Codex is out of date (3.4.0, needs 3.5.0).';
const botDocks = () => [looseDock('work', 'claude'), dock('work', 'codex', 'outdated', { installed: '3.4.0', minimum: '3.5.0' }), ok('work', 'copilot')];
const send = (confirm: HTMLElement) => fireEvent.click(within(confirm).getByRole('button', { name: /ask admiralbot|send/i }));

test('Ask AdmiralBot to fix shows the message, and sends exactly that to the fleet only when confirmed', async () => {
  docks = botDocks();
  render(<CommodoreBadge />);
  const { work, text, confirm } = await askTheBot();
  expect(text).toBe(MESSAGE);
  expect(sent).toEqual([]);
  send(confirm);
  await waitFor(() => expect(sent).toEqual([{ path: '/api/v1/chat/work/messages', body: { text: MESSAGE } }]));
  await waitFor(() => expect(work.textContent).toContain('Sent to AdmiralBot. Open the chat'));
  expect(within(work).getByRole('link', { name: 'Open the chat' }).getAttribute('href')).toBe('/app/chat?fleet=work');
  expect(fixes).toEqual([]);
});

test('cancelling the message sends nothing', async () => {
  docks = botDocks();
  render(<CommodoreBadge />);
  const { confirm } = await askTheBot();
  fireEvent.click(within(confirm).getByRole('button', { name: 'Cancel' }));
  await settled();
  expect(screen.queryByText(MESSAGE)).toBeNull();
  expect(sent).toEqual([]);
});

test('with the chat not running, nothing is sent, the sheet says so with a link, and the dock buttons stay', async () => {
  docks = botDocks();
  chat = { running: false };
  render(<CommodoreBadge />);
  const { work, confirm } = await askTheBot();
  send(confirm);
  await waitFor(() => expect(work.textContent).toContain("AdmiralBot's chat isn't ready yet. Open the chat to set it up."));
  expect(within(work).getByRole('link', { name: 'Open the chat' }).getAttribute('href')).toBe('/app/chat?fleet=work');
  expect(sent).toEqual([]);
  expect(within(work).getByRole<HTMLButtonElement>('button', { name: 'Switch to plugin' }).disabled).toBe(false);
  expect(within(work).getByRole<HTMLButtonElement>('button', { name: 'Update' }).disabled).toBe(false);
});

test("after sending, the fleet's status is read every few seconds until AdmiralBot's fix shows, and Send again appears after a minute", () =>
  withClock(async () => {
    docks = botDocks();
    render(<CommodoreBadge />);
    await vi.advanceTimersByTimeAsync(100);
    fireEvent.click(screen.getByRole('button', { name: /commodore update/i }));
    await vi.advanceTimersByTimeAsync(100);
    fireEvent.click(screen.getByRole('button', { name: 'Ask AdmiralBot to fix' }));
    await vi.advanceTimersByTimeAsync(100);
    const confirm = screen.getByText(MESSAGE).closest<HTMLElement>('[role="dialog"]')!;
    send(confirm);
    await vi.advanceTimersByTimeAsync(100);
    const before = fleetReads('work');
    await vi.advanceTimersByTimeAsync(30_000);
    expect(fleetReads('work')).toBeGreaterThan(before + 1);
    expect(screen.queryByRole('button', { name: 'Send again' })).toBeNull();
    await vi.advanceTimersByTimeAsync(31_000);
    fireEvent.click(screen.getByRole('button', { name: 'Send again' }));
    await vi.advanceTimersByTimeAsync(100);
    expect(sent.map((s) => s.body)).toEqual([{ text: MESSAGE }, { text: MESSAGE }]);
    const fix: Fix = { state: 'running', action: 'switch', by: 'AdmiralBot', started: '2026-12-09T23:00:00Z' };
    docks = botDocks().map((d, i) => (i === 0 ? { ...d, fix } : d));
    await vi.advanceTimersByTimeAsync(10_000);
    expect(screen.getByText('Fixing… (started by AdmiralBot)')).toBeTruthy();
  }));

const running = (by: Fix['by']): Fix => ({ state: 'running', action: 'update', by, started: '2026-12-09T23:00:00Z' });

test.each([
  ['AdmiralBot', 'Fixing… (started by AdmiralBot)'],
  ['engineer', 'Fixing…'],
] as const)('a fix started by %s shows as running with the buttons disabled', async (by, words) => {
  docks = [{ ...outdated, fix: running(by) }];
  render(<CommodoreBadge />);
  const work = await section(await openSheet(), 'Work');
  expect(within(work).getByText(words)).toBeTruthy();
  expect(within(work).getByRole<HTMLButtonElement>('button', { name: /^Updat/ }).disabled).toBe(true);
});

test('while a fix runs the status is read every few seconds, and the finished row stays until the sheet is closed', () =>
  withClock(async () => {
    const waiting = dock('home', 'claude', 'missing');
    docks = [{ ...outdated, fix: running('AdmiralBot') }, waiting];
    render(<CommodoreBadge />);
    await vi.advanceTimersByTimeAsync(100);
    fireEvent.click(screen.getByRole('button', { name: /commodore not installed/i }));
    await vi.advanceTimersByTimeAsync(100);
    const before = reads();
    await vi.advanceTimersByTimeAsync(30_000);
    expect(reads()).toBeGreaterThan(before + 1);
    docks = [{ ...ok('work', 'codex'), fix: { ...running('AdmiralBot'), state: 'done', finished: '2026-12-09T23:01:00Z' } }, waiting];
    await vi.advanceTimersByTimeAsync(30_000);
    const work = screen.getByRole('region', { name: 'Work' });
    expect(within(work).getByText('Fixed')).toBeTruthy();
    expect(work.textContent).toMatch(/Commodore is updated/);
    fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
    fireEvent.click(screen.getByRole('button', { name: /commodore not installed/i }));
    await vi.advanceTimersByTimeAsync(100);
    expect(screen.getByRole('region', { name: 'Home' })).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Work' })).toBeNull();
  }));

test("only AdmiralBot's clean Update says what running ships keep, not one with a warning and not an Install", () =>
  withClock(async () => {
    const started = '2026-12-09T23:00:00Z';
    const fix = (action: Fix['action'], extra: Partial<Fix> = {}): Fix => ({ state: 'running', action, by: 'AdmiralBot', started, ...extra });
    const done = (action: Fix['action'], extra: Partial<Fix> = {}) => fix(action, { state: 'done', finished: '2026-12-09T23:01:00Z', ...extra });
    docks = [
      { ...behind('work', 'codex'), fix: fix('update') },
      { ...outdated, harness: 'claude', fix: fix('update') },
      { ...dock('work', 'copilot', 'missing'), fix: fix('install') },
    ];
    render(<CommodoreBadge />);
    await vi.advanceTimersByTimeAsync(100);
    fireEvent.click(screen.getByRole('button', { name: /commodore not installed/i }));
    await vi.advanceTimersByTimeAsync(100);
    docks = [
      { ...ok('work', 'codex'), fix: done('update') },
      { ...ok('work', 'claude'), fix: done('update', { message: 'auto-update could not be turned on' }) },
      { ...ok('work', 'copilot'), fix: done('install') },
    ];
    await vi.advanceTimersByTimeAsync(10_000);
    const work = screen.getByRole('region', { name: 'Work' });
    expect(within(work).getAllByText('Fixed')).toHaveLength(3);
    expect(times(work, KEEP)).toBe(1);
    expect(times(work, LATER)).toBe(1);
  }));

test.each([
  ['done', 'install', 'Fixed'],
  ['failed', 'update', "AdmiralBot couldn't fix this"],
] as const)('a %s %s by AdmiralBot that leaves the dock behind still shows how it went', async (state, action, lead) => {
  const fix: Fix = { state, action, by: 'AdmiralBot', started: '2026-12-09T23:00:00Z', finished: '2026-12-09T23:01:00Z', code: state === 'failed' ? 'command-failed' : undefined, message: state === 'failed' ? 'codex plugin add: exit status 1' : undefined };
  docks = [{ ...behind(), fix }];
  render(<CommodoreBadge />);
  const work = await section(await openSheet(), 'Work');
  expect(within(work).getByText(lead)).toBeTruthy();
  expect(within(work).getByRole('button', { name: 'Update' })).toBeTruthy();
  expect(work.textContent).not.toContain(KEEP);
});

test('a done Update on a dock that a later release has left behind offers Update again, with no success to contradict it', async () => {
  docks = [dock('work', 'codex', 'update-available', { installed: '3.8.1', latest: '3.8.2', fix: { state: 'done', action: 'update', by: 'AdmiralBot', started: '2026-12-09T23:00:00Z', finished: '2026-12-09T23:01:00Z' } })];
  render(<CommodoreBadge />);
  const work = await section(await openSheet(), 'Work');
  expect(within(work).getByText('Update available: 3.8.1 → 3.8.2')).toBeTruthy();
  expect(within(work).getByRole('button', { name: 'Update' })).toBeTruthy();
  expect(within(work).queryByText('Fixed')).toBeNull();
  expect(work.textContent).not.toContain('Commodore is updated');
  expect(work.textContent).not.toContain(KEEP);
});

test('a finished switch on a dock that is behind still says where the loose copies are and how to undo it, beside Update', async () => {
  const backup = '/home/fake-engineer/.admiral/commodore-backup/work-codex/20261209T231500Z';
  const undo = `mv ${backup}/identity-skills/commodore /home/fake-engineer/.codex/skills/`;
  docks = [{ ...behind(), fix: { state: 'done', action: 'switch', by: 'engineer', started: '2026-12-09T23:00:00Z', finished: '2026-12-09T23:01:00Z', backup, steps: [undo] } }];
  render(<CommodoreBadge />);
  const work = await section(await openSheet(), 'Work');
  expect(within(work).getByText('Fixed')).toBeTruthy();
  expect(within(work).getByText(backup)).toBeTruthy();
  expect(within(work).getByText(undo)).toBeTruthy();
  expect(within(work).getByRole('button', { name: 'Update' })).toBeTruthy();
});

test('a finished switch says where the loose copies are and how to undo it', async () => {
  const backup = '/home/fake-engineer/.admiral/commodore-backup/home-claude/20261209T231500Z';
  const undo = [`mv ${backup}/identity-skills/commodore /home/fake-engineer/.claude/skills/`, 'claude plugin uninstall jasonbuffin@jbuffinskills'];
  const started = '2026-12-09T23:15:00Z';
  docks = [{ ...loose, fix: { state: 'running', action: 'switch', by: 'engineer', started } }];
  let answers = 0;
  statusReply = () => {
    const answer = tracked({ docks });
    // The fix finishes after the first answer, so the sheet sees it go from running to done.
    if (++answers === 1) docks = [{ ...ok('home', 'claude'), fix: { state: 'done', action: 'switch', by: 'engineer', started, backup, steps: undo } }];
    return answer;
  };
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  const home = await section(dialog, 'Home');
  await waitFor(() => expect(within(home).getByText('Fixed')).toBeTruthy());
  expect(home.textContent).toContain(`The loose copies are in ${backup}.`);
  for (const line of undo) expect(home.textContent).toContain(line);
});

const failed = (by: Fix['by'], extra: Partial<Fix>): Fix => ({ state: 'failed', action: 'update', by, started: '2026-12-09T23:00:00Z', finished: '2026-12-09T23:01:00Z', ...extra });

test.each([
  ['AdmiralBot', "AdmiralBot couldn't fix this", 'timed-out', "The update didn't finish in time, so Admiral stopped it and Commodore is unchanged."],
  ['engineer', "This didn't work", 'command-failed', "failed, so Commodore wasn't updated."],
] as const)('a failed fix by %s shows what went wrong, the numbered steps, and the button again', async (by, lead, code, words) => {
  const command = "CODEX_HOME='/home/fake-engineer/.codex-work' codex plugin marketplace upgrade jbuffinskills";
  const fixSteps = [`\`${command}\``, 'Then press **Update** again.'];
  docks = [{ ...outdated, fix: failed(by, { code, message: 'codex plugin marketplace upgrade jbuffinskills: exit status 1', steps: fixSteps }) }];
  render(<CommodoreBadge />);
  const work = await section(await openSheet(), 'Work');
  expect(within(work).getByText(lead)).toBeTruthy();
  expect(work.textContent).toContain(words);
  expect(steps(work)).toEqual([command, 'Then press Update again.']);
  expect([...work.querySelectorAll('ol li code')].map((c) => c.textContent)).toEqual([command]);
  expect(within(work).getByRole<HTMLButtonElement>('button', { name: 'Update' }).disabled).toBe(false);
});

test("a switch Admiral won't make renders the server's markdown, with any HTML in it left as text", async () => {
  const message = 'Commodore is loose in `/home/fake-engineer/<b>/.agents/skills`, which the fleet `Home` also reads, so Admiral won’t move it from here.';
  const fixSteps = [
    'In a terminal, move the package’s loose skills out of that folder: `mkdir -p /tmp/b && mv /home/fake-engineer/.agents/skills/commodore /tmp/b/`',
    'Close this sheet and open it again. Then press **Switch to plugin** on each of those fleets, or ask each fleet’s AdmiralBot.',
  ];
  docks = [{ ...looseDock('work', 'codex'), fix: failed('AdmiralBot', { action: 'switch', code: 'shared-copy', message, steps: fixSteps }) }];
  render(<CommodoreBadge />);
  const work = await section(await openSheet(), 'Work');
  expect(work.textContent).toContain('Commodore is loose in /home/fake-engineer/<b>/.agents/skills, which the fleet Home also read');
  expect(steps(work)).toEqual(fixSteps.map((t) => t.replace(/[`*]/g, '')));
  expect(work.textContent).not.toMatch(/`|\*\*/);
  expect([...work.querySelectorAll('code')].map((c) => c.textContent)).toContain('Home');
  expect([...work.querySelectorAll('ol strong')].map((c) => c.textContent)).toEqual(['Switch to plugin']);
  expect(work.querySelector('b')).toBeNull();
  expect(within(work).getByRole<HTMLButtonElement>('button', { name: 'Switch to plugin' }).disabled).toBe(false);
});

test('an update that fails after a switch says where the loose copies are and how to undo it, apart from the output', async () => {
  const backup = '/home/fake-engineer/.admiral/commodore-backup/work-codex/20261209T231500Z';
  const fixSteps = ['`codex plugin marketplace upgrade jbuffinskills`', `To undo the switch: \`mv ${backup}/agents-skills/commodore /home/fake-engineer/.agents/skills/\``];
  const message = 'codex plugin marketplace upgrade jbuffinskills: exit status 1\nboom';
  docks = [{ ...outdated, fix: failed('engineer', { action: 'switch', code: 'command-failed', message, backup, steps: fixSteps }) }];
  render(<CommodoreBadge />);
  const work = await section(await openSheet(), 'Work');
  expect(work.textContent).toContain(`The loose copies are in ${backup}.`);
  expect(steps(work)).toEqual(fixSteps.map((t) => t.replace(/`/g, '')));
  expect(work.querySelector('pre')?.textContent).toBe('boom');
});

const unreadable = (fleet: string, harness: string) => dock(fleet, harness, 'unknown-version', { loose: false, path: '/home/fake-engineer/skills/jasonbuffin' });

test("a fleet whose only trouble is a version Admiral can't read has no Ask AdmiralBot to fix", async () => {
  docks = [unreadable('work', 'claude'), dock('home', 'codex', 'missing')];
  render(<CommodoreBadge />);
  const dialog = await openSheet();
  expect(within(await section(dialog, 'Home')).getByRole('button', { name: 'Ask AdmiralBot to fix' })).toBeTruthy();
  expect(within(await section(dialog, 'Work')).queryByRole('button', { name: 'Ask AdmiralBot to fix' })).toBeNull();
});

test('the message to AdmiralBot names only the docks a fix would start', async () => {
  docks = [...botDocks(), unreadable('work', 'copilot')];
  render(<CommodoreBadge />);
  const { text } = await askTheBot();
  expect(text).toBe(MESSAGE);
});

test('Switch to plugin takes one press while it is being sent, and a busy answer goes once the fix shows', () =>
  withClock(async () => {
    docks = [loose];
    let answer!: (r: Response) => void;
    fixReply = () => new Promise<Response>((r) => (answer = r));
    render(<CommodoreBadge />);
    await vi.advanceTimersByTimeAsync(100);
    fireEvent.click(screen.getByRole('button', { name: /commodore update/i }));
    await vi.advanceTimersByTimeAsync(100);
    const press = () => screen.getByRole<HTMLButtonElement>('button', { name: /switch to plugin|switching/i });
    fireEvent.click(press());
    await vi.advanceTimersByTimeAsync(100);
    expect(press().disabled || press().getAttribute('aria-disabled') === 'true' || press().getAttribute('aria-busy') === 'true').toBe(true);
    fireEvent.click(press());
    await vi.advanceTimersByTimeAsync(100);
    expect(fixes).toHaveLength(1);
    answer(json({ code: 'busy', error: 'Commodore is already being fixed on this dock' }, 409));
    await vi.advanceTimersByTimeAsync(100);
    const dialog = screen.getByRole('dialog');
    expect(dialog.textContent).toMatch(/already running/);
    docks = [{ ...loose, fix: { ...running('AdmiralBot'), action: 'switch', state: 'done', finished: '2026-12-09T23:01:00Z' } }];
    await vi.advanceTimersByTimeAsync(6 * 60_000);
    expect(dialog.textContent).not.toMatch(/already running/);
  }));

test('a loose dock being fixed shows a spinner and a disabled Switch to plugin', async () => {
  docks = [{ ...loose, fix: { ...running('engineer'), action: 'switch' } }];
  render(<CommodoreBadge />);
  const home = await section(await openSheet(), 'Home');
  expect(home.querySelector('.spinner')).toBeTruthy();
  expect(within(home).getByRole<HTMLButtonElement>('button', { name: 'Switch to plugin' }).disabled).toBe(true);
});

test("once AdmiralBot's fix has finished, the fleet is no longer read every few seconds", () =>
  withClock(async () => {
    docks = botDocks();
    render(<CommodoreBadge />);
    await vi.advanceTimersByTimeAsync(100);
    fireEvent.click(screen.getByRole('button', { name: /commodore update/i }));
    await vi.advanceTimersByTimeAsync(100);
    fireEvent.click(screen.getByRole('button', { name: 'Ask AdmiralBot to fix' }));
    await vi.advanceTimersByTimeAsync(100);
    send(screen.getByText(MESSAGE).closest<HTMLElement>('[role="dialog"]')!);
    await vi.advanceTimersByTimeAsync(100);
    const fix: Fix = { state: 'done', action: 'switch', by: 'AdmiralBot', started: '2026-12-09T23:00:00Z', finished: '2026-12-09T23:01:00Z' };
    docks = botDocks().map((d, i) => (i === 0 ? { ...ok('work', 'claude'), fix } : d));
    await vi.advanceTimersByTimeAsync(10_000);
    const [fleet, all] = [fleetReads('work'), reads()];
    await vi.advanceTimersByTimeAsync(60_000);
    expect(fleetReads('work')).toBe(fleet);
    expect(reads()).toBe(all);
  }));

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
  await waitFor(() => expect(within(dialog).getAllByRole('button', { name: 'Install' })).toHaveLength(1));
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
