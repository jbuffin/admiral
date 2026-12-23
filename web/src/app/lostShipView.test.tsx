/** A lost ship's page: what it offers, what each action asks and posts, and what it never offers. */
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/preact';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { Ship } from './api';
import { loc } from './router';
import { Shell } from './Shell';
import { thisStation } from './shipAddress';
import { offline, ships, shipsLoaded, watchShips } from './shipsLink';
import { FakeSocket, SELF, ship, STUDIO } from './testStations';

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  ships.value = [];
  shipsLoaded.value = false;
  offline.value = {};
  thisStation.value = '';
  loc.value = { path: '/app/inbox', search: '' };
  vi.unstubAllGlobals();
});

// A session of its own per test: a finished action may keep its pending state a while.
let sessions = 0;
const lost = (extra: Partial<Ship> = {}, station = SELF) =>
  ship(station, `s-lost-${++sessions}`, 'Dory', { status: 'lost', lost_at: '2026-12-01T10:00:00Z', recover: 'resume', ...extra });

type Answer = (path: string, signal?: AbortSignal) => Response | Promise<Response>;
const ok: Answer = () => new Response('{}', { status: 201 });

function open(s: Ship, { phone = false, answer = ok } = {}) {
  const posts: string[] = [];
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: phone && q === '(max-width: 640px)', addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal('WebSocket', FakeSocket);
  vi.stubGlobal('fetch', async (url: string, init: RequestInit = {}) => {
    const path = new URL(url, 'http://admiral.test').pathname;
    if (init.method !== 'POST') return new Response('{}', { status: 404 });
    // Reading a page marks things seen; only the lost ship's own actions matter here.
    if (/\/(resume|relaunch|dismiss|moor|stop)$/.test(path)) posts.push(path);
    return answer(path, init.signal ?? undefined);
  });
  thisStation.value = SELF;
  ships.value = [s];
  shipsLoaded.value = true;
  const at = s.station === SELF ? '/app' : `/app/stations/${s.station}`;
  loc.value = { path: `${at}/ships/${s.session}`, search: '' };
  render(<Shell />);
  return posts;
}

const openMenu = () => {
  const more = screen.queryByRole('button', { name: 'More actions' });
  if (more && more.getAttribute('aria-expanded') !== 'true') fireEvent.click(more);
};
/** An action wherever the page puts it: a button on it, or an item of its More actions menu. */
const action = (name: string) => screen.queryByRole('button', { name }) ?? screen.queryByRole('menuitem', { name });
function need(name: string) {
  if (!action(name)) openMenu();
  const found = action(name);
  expect(found, `a lost ship offers ${name}`).toBeTruthy();
  return found!;
}
const offered = () => {
  openMenu();
  return ['Resume', 'Relaunch fresh', 'Dismiss'].filter((n) => action(n));
};
const text = () => document.body.textContent ?? '';

describe.each([
  ['tablet', false],
  ['phone', true],
])('on the %s', (_, phone) => {
  test.each([
    ['a ship the server says can resume', 'resume' as const, ['Resume', 'Dismiss']],
    ['a ship the server says can only start fresh', 'fresh' as const, ['Relaunch fresh', 'Dismiss']],
    ['a ship the server offers nothing for', undefined, ['Dismiss']],
  ])('%s: the page offers that and nothing that needs a session', (_, recover, want) => {
    open(lost({ recover }), { phone });
    expect(offered()).toEqual(want);
    for (const name of ['Stop ship', 'Hand to Commodore', 'Return to port', 'Wake']) expect(action(name), name).toBeNull();
    expect((screen.queryByRole('textbox', { name: 'Message' }) as HTMLTextAreaElement | null)?.disabled ?? true).toBe(true);
  });
});

test('a lost ship has no auto-merge switch, which the server would refuse', () => {
  open(lost());
  expect(screen.queryByRole('switch')).toBeNull();
});

test('a ship that can resume does not say its conversation is gone', async () => {
  FakeSocket.all = [];
  vi.stubGlobal('WebSocket', FakeSocket);
  const stop = watchShips();
  const socket = FakeSocket.ships()[0];
  socket.onopen?.();
  const s = lost();
  open(s);
  await waitFor(() => expect(socket.sent).toContainEqual({ type: 'conversation_open', ship: s.session }));
  // The server reads no conversation for a lost ship: the page read is a 404.
  act(() => socket.receive({ type: 'conversation_opened', ship: s.session }));
  expect(await screen.findByText('Resume to read this conversation')).toBeTruthy();
  expect(screen.queryByText('Conversation no longer available')).toBeNull();
  stop();
});

test('a lost ship is marked Lost on its page', () => {
  open(lost());
  expect(screen.getAllByText(/\bLost\b/).length).toBeGreaterThan(0);
});

test('a ship with no offer says in a line why it cannot come back', () => {
  open(lost({ recover: undefined }));
  expect(text()).toMatch(/resum|relaunch/i);
});

test('Resume posts on the first tap', async () => {
  const s = lost();
  const posts = open(s);
  fireEvent.click(need('Resume'));
  await waitFor(() => expect(posts).toEqual([`/api/v1/ships/${s.session}/resume`]));
});

test('Relaunch fresh says the conversation is not coming back before it posts', async () => {
  const s = lost({ recover: 'fresh' });
  const posts = open(s);
  fireEvent.click(need('Relaunch fresh'));
  const sheet = await screen.findByRole('dialog');
  expect(sheet.textContent).toMatch(/conversation/i);
  expect(posts).toEqual([]);
  fireEvent.click(within(sheet).getByRole('button', { name: 'Relaunch fresh' }));
  await waitFor(() => expect(posts).toEqual([`/api/v1/ships/${s.session}/relaunch`]));
});

test('Dismiss says the name is freed and PR following ends', async () => {
  const s = lost();
  const posts = open(s);
  fireEvent.click(need('Dismiss'));
  const sheet = await screen.findByRole('dialog');
  expect(sheet.textContent).toContain('Dory');
  expect(sheet.textContent).toMatch(/name/i);
  expect(sheet.textContent).toMatch(/PRs/);
  expect(posts).toEqual([]);
  fireEvent.click(within(sheet).getByRole('button', { name: 'Dismiss' }));
  await waitFor(() => expect(posts).toEqual([`/api/v1/ships/${s.session}/dismiss`]));
});

test('Dismiss never offers Moor, even for a ship that carries open PRs', async () => {
  open(lost({ open_prs: ['https://github.com/acme/widgets/pull/7'] }));
  fireEvent.click(need('Dismiss'));
  const sheet = await screen.findByRole('dialog');
  expect(within(sheet).getByRole('button', { name: 'Dismiss' })).toBeTruthy();
  expect(within(sheet).queryByRole('button', { name: /moor/i })).toBeNull();
});

test('a second tap while Resume is pending posts nothing more', async () => {
  let release = (_: Response) => {};
  const posts = open(lost(), { answer: () => new Promise<Response>((r) => (release = r)) });
  const button = need('Resume');
  fireEvent.click(button);
  await waitFor(() => expect(posts).toHaveLength(1));
  fireEvent.click(button);
  expect(posts).toHaveLength(1);
  await act(async () => release(new Response('{}', { status: 201 })));
});

test('a refused Resume shows the server’s own words and the ship stays', async () => {
  const words = 'Dory’s conversation file is gone';
  open(lost(), { answer: () => new Response(JSON.stringify({ error: words }), { status: 409 }) });
  fireEvent.click(need('Resume'));
  expect((await screen.findByRole('alert')).textContent).toContain(words);
  expect(offered()).toContain('Dismiss');
});

test.each([
  ['Resume', 'resume' as const, SELF, 170_000],
  ['Relaunch fresh', 'fresh' as const, SELF, 170_000],
  ['Resume', 'resume' as const, STUDIO, 200_000],
  ['Relaunch fresh', 'fresh' as const, STUDIO, 200_000],
])('%s of a ship (%s, station %s) is still awaited after %i ms', async (name, recover, station, ms) => {
  const hang: Answer = (_, signal) => new Promise((_, reject) => signal?.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError'))));
  vi.useFakeTimers();
  const posts = open(lost({ recover }, station), { answer: hang });
  fireEvent.click(need(name));
  const sheet = screen.queryByRole('dialog');
  if (sheet) fireEvent.click(within(sheet).getByRole('button', { name }));
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
  expect(posts).toHaveLength(1);
  expect(text()).not.toMatch(/didn't answer/);
});

test.each([
  ['Resume', 'resume' as const, 'resume'],
  ['Relaunch fresh', 'fresh' as const, 'relaunch'],
  ['Dismiss', undefined, 'dismiss'],
])('%s of another station’s ship posts to that station', async (name, recover, route) => {
  const s = lost({ recover }, STUDIO);
  const posts = open(s);
  fireEvent.click(need(name));
  const sheet = screen.queryByRole('dialog');
  if (sheet) fireEvent.click(within(sheet).getByRole('button', { name }));
  await waitFor(() => expect(posts).toEqual([`/api/v1/stations/${STUDIO}/ships/${s.session}/${route}`]));
});

test('an offline station’s lost ship offers nothing and says the station is offline', () => {
  offline.value = { [STUDIO]: {} };
  open(lost({}, STUDIO));
  expect(text()).toMatch(/offline/i);
  expect(text()).toMatch(/\bLost\b/);
  expect(offered()).toEqual([]);
});
